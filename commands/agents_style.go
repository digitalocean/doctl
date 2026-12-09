/*
Copyright 2026 The Doctl Authors All rights reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
    15|See the License for the specific language governing permissions and
limitations under the License.
*/

package commands

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/viper"
)

// relativeTimeAgo renders t as a short relative duration ("just now", "5m
// ago", "3h ago", "2d ago"). Falls back to a plain date once it's more than
// 30 days old, where day-level relative times stop being a useful measure.
func relativeTimeAgo(t time.Time) string {
	d := time.Since(t)
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d/time.Hour))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d/(24*time.Hour)))
	default:
		return t.UTC().Format("2006-01-02")
	}
}

// formatCreatedAt renders a resource's creation time: a short relative
// duration by default ("5m ago"), or the full UTC timestamp with -v/--verbose.
func formatCreatedAt(t time.Time) string {
	if Verbose {
		return t.UTC().Format("2006-01-02 15:04")
	}
	return relativeTimeAgo(t)
}

// createdAgo renders "Created <formatCreatedAt(t)>" for inline meta lines
// that don't have their own "Created" row label.
func createdAgo(t time.Time) string {
	return "Created " + formatCreatedAt(t)
}

// printAgentSuccess prints a compact success line used by side-effect verbs.
func printAgentSuccess(w io.Writer, msg string) {
	fmt.Fprintf(w, "%s %s\n", colorize("✓", colSuccess), msg)
}

// printAgentPublicPreviewTermsNotice prints the Public Preview Terms link.
// Prefer maybePrintAgentPublicPreviewTermsNotice so it only appears once per user.
func printAgentPublicPreviewTermsNotice(w io.Writer) {
	if w == nil {
		return
	}
	fmt.Fprintf(w, "%s %s\n",
		colorize("Public preview", colMuted),
		colorize("· Public Preview Terms: "+agentPublicPreviewTermsURL, colMuted))
}

// agentPublicPreviewAccountUUID resolves the signed-in account UUID for
// once-per-user tracking. Tests replace this.
var agentPublicPreviewAccountUUID = defaultAgentPublicPreviewAccountUUID

// agentPublicPreviewHasExistingSessions reports whether the account already
// has at least one Harness session. ok is false when the list call fails.
// Tests replace this.
var agentPublicPreviewHasExistingSessions = defaultAgentPublicPreviewHasExistingSessions

func defaultAgentPublicPreviewAccountUUID(c *CmdConfig) string {
	if c == nil || c.Account == nil {
		return ""
	}
	acct, err := c.Account().Get()
	if err != nil || acct == nil || acct.Account == nil {
		return ""
	}
	return strings.TrimSpace(acct.UUID)
}

func defaultAgentPublicPreviewHasExistingSessions(c *CmdConfig) (hasSessions bool, ok bool) {
	if c == nil || c.HostedAgents == nil {
		return false, false
	}
	sessions, _, err := c.HostedAgents().ListSessions(&godo.HostedAgentSessionListOptions{PageSize: 1})
	if err != nil {
		return false, false
	}
	return len(sessions) > 0, true
}

// maybePrintAgentPublicPreviewTermsNotice shows the Public Preview Terms link
// when this looks like the account's first Harness session (ListSessions empty).
// After showing — or when sessions already exist — we persist a local
// user:<uuid> flag so the notice is not repeated (including after all sessions
// are deleted, or if list fails once and we fall back to show-once).
func maybePrintAgentPublicPreviewTermsNotice(c *CmdConfig) {
	if c == nil || c.Out == nil {
		return
	}
	key := agentPublicPreviewTermsUserKey(c)
	if hasSeenAgentPublicPreviewTerms(key) {
		return
	}

	hasSessions, listed := agentPublicPreviewHasExistingSessions(c)
	if listed && hasSessions {
		// Already using Harness — not a first-session user. Remember locally
		// so we do not keep listing on every create.
		markAgentPublicPreviewTermsSeen(key)
		return
	}

	// No sessions yet, or list failed: show once, then persist.
	printAgentPublicPreviewTermsNotice(c.Out)
	markAgentPublicPreviewTermsSeen(key)
}

func agentPublicPreviewTermsUserKey(c *CmdConfig) string {
	if uuid := strings.ToLower(strings.TrimSpace(agentPublicPreviewAccountUUID(c))); uuid != "" {
		return "user:" + uuid
	}
	ctx := strings.ToLower(strings.TrimSpace(viper.GetString("context")))
	if ctx == "" {
		ctx = "default"
	}
	return "context:" + ctx
}

func hasSeenAgentPublicPreviewTerms(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" {
		return false
	}
	for _, seen := range viper.GetStringSlice(agentPublicPreviewTermsSeenKey) {
		if strings.EqualFold(seen, key) {
			return true
		}
	}
	return false
}

func markAgentPublicPreviewTermsSeen(key string) {
	key = strings.TrimSpace(key)
	if key == "" || hasSeenAgentPublicPreviewTerms(key) {
		return
	}
	seen := append(viper.GetStringSlice(agentPublicPreviewTermsSeenKey), key)
	viper.Set(agentPublicPreviewTermsSeenKey, seen)
	// Best-effort: failing to persist should not block create/launch.
	cfg, err := loadConfigFile()
	if err != nil {
		return
	}
	cfg.set(agentPublicPreviewTermsSeenKey, seen)
	_ = cfg.write()
}

// printAgentNextPage prints a muted pagination hint when next is non-empty.
func printAgentNextPage(w io.Writer, next string) {
	if next == "" {
		return
	}
	fmt.Fprintf(w, "\n%s %s\n", colorize("Next page token:", colMuted), next)
}

// --- checkpoints ------------------------------------------------------------

func printCheckpointsList(w io.Writer, checkpoints []godo.HostedAgentCheckpoint) {
	if len(checkpoints) == 0 {
		fmt.Fprintln(w, colorize("No checkpoints", colMuted))
		return
	}
	noun := "checkpoints"
	if len(checkpoints) == 1 {
		noun = "checkpoint"
	}
	fmt.Fprintln(w, boldColor(fmt.Sprintf("%d %s", len(checkpoints), noun), colHighlight))
	fmt.Fprintln(w)

	for i, cp := range checkpoints {
		if i > 0 {
			fmt.Fprintln(w)
		}
		printCheckpointListItem(w, &cp)
	}
}

func printCheckpointListItem(w io.Writer, cp *godo.HostedAgentCheckpoint) {
	if cp == nil {
		return
	}
	title := strings.TrimSpace(cp.Label)
	if title == "" {
		title = cp.CheckpointID
	}
	fmt.Fprintf(w, "%s %s\n", checkpointStatusGlyph(cp.Status), boldColor(title, colHighlight))
	meta := []string{colorize(string(cp.Kind), colMuted), colorizeCheckpointStatus(cp.Status)}
	if cp.SizeBytes > 0 {
		meta = append(meta, colorize(humanBytes(cp.SizeBytes), colMuted))
	}
	if !cp.CreatedAt.Time.IsZero() {
		meta = append(meta, colorize(createdAgo(cp.CreatedAt.Time), colMuted))
	}
	fmt.Fprintf(w, "  %s\n", strings.Join(meta, colorize(" · ", colMuted)))
	if id := strings.TrimSpace(cp.CheckpointID); id != "" && id != title {
		fmt.Fprintf(w, "  %s\n", colorize(id, colMuted))
	}
}

func printCheckpointCard(w io.Writer, cp *godo.HostedAgentCheckpoint, created bool) {
	if cp == nil {
		fmt.Fprintln(w, colorize("No checkpoint", colMuted))
		return
	}
	var body strings.Builder
	if created {
		fmt.Fprintf(&body, "%s\n\n", boldColor("Checkpoint created", colSuccess))
	}
	title := strings.TrimSpace(cp.Label)
	if title == "" {
		title = cp.CheckpointID
	}
	body.WriteString(cardRow("Name", title))
	if id := strings.TrimSpace(cp.CheckpointID); id != "" && id != title {
		body.WriteString(cardRow("ID", colorize(id, colMuted)))
	}
	body.WriteString(cardRow("Status", checkpointStatusGlyph(cp.Status)+" "+colorizeCheckpointStatus(cp.Status)))
	if kind := strings.TrimSpace(string(cp.Kind)); kind != "" {
		body.WriteString(cardRow("Kind", colorize(kind, colMuted)))
	}
	if cp.SizeBytes > 0 {
		body.WriteString(cardRow("Size", colorize(humanBytes(cp.SizeBytes), colMuted)))
	}
	if !cp.CreatedAt.Time.IsZero() {
		body.WriteString(cardRow("Created", colorize(formatCreatedAt(cp.CreatedAt.Time), colMuted)))
	}
	if errMsg := strings.TrimSpace(cp.ErrorMessage); errMsg != "" {
		body.WriteString(cardRow("Error", colorize(errMsg, colError)))
	}
	if sess := strings.TrimSpace(cp.SessionID); sess != "" {
		fmt.Fprintln(&body)
		fmt.Fprintln(&body, colorize("Next step", colMuted))
		body.WriteString(cardRow("rollback", "doctl harness-runtime rollback "+sess+" "+cp.CheckpointID))
	}
	renderAgentCard(w, body.String())
}

func checkpointStatusGlyph(status godo.HostedAgentCheckpointStatus) string {
	switch status {
	case godo.HostedAgentCheckpointStatusReady:
		return colorize("●", colSuccess)
	case godo.HostedAgentCheckpointStatusPending:
		return colorize("…", colWarning)
	case godo.HostedAgentCheckpointStatusFailed:
		return colorize("✗", colError)
	default:
		return colorize("·", colMuted)
	}
}

func colorizeCheckpointStatus(status godo.HostedAgentCheckpointStatus) string {
	label := strings.ToLower(string(status))
	switch status {
	case godo.HostedAgentCheckpointStatusReady:
		return colorize(label, colSuccess)
	case godo.HostedAgentCheckpointStatusPending:
		return colorize(label, colWarning)
	case godo.HostedAgentCheckpointStatusFailed:
		return colorize(label, colError)
	default:
		return colorize(label, colMuted)
	}
}

// --- session upgrades -------------------------------------------------------

func printSessionUpgradeCard(w io.Writer, u *godo.HostedAgentSessionUpgrade, started bool) {
	if u == nil {
		fmt.Fprintln(w, colorize("No upgrade", colMuted))
		return
	}
	var body strings.Builder
	if started {
		heading, col := "Upgrade started", colSuccess
		switch u.State {
		case godo.HostedAgentSessionUpgradeStateSucceeded:
			heading = "Upgrade succeeded"
		case godo.HostedAgentSessionUpgradeStateFailed, godo.HostedAgentSessionUpgradeStateRolledBack:
			heading, col = "Upgrade "+strings.ToLower(strings.ReplaceAll(string(u.State), "_", " ")), colError
		case godo.HostedAgentSessionUpgradeStatePending, godo.HostedAgentSessionUpgradeStateRunning:
		}
		fmt.Fprintf(&body, "%s\n\n", boldColor(heading, col))
	}
	body.WriteString(cardRow("ID", u.UpgradeID))
	body.WriteString(cardRow("Session", u.SessionID))
	body.WriteString(cardRow("State", sessionUpgradeStateGlyph(u.State)+" "+colorizeSessionUpgradeState(u.State)))
	if when := strings.TrimSpace(string(u.When)); when != "" {
		body.WriteString(cardRow("When", colorize(when, colMuted)))
	}
	if u.FromConfigID != "" || u.ToConfigID != "" {
		body.WriteString(cardRow("Config", fmt.Sprintf("%s → %s", orDash(u.FromConfigID), orDash(u.ToConfigID))))
	}
	if u.FromTemplate != "" || u.ToTemplate != "" {
		body.WriteString(cardRow("Template", fmt.Sprintf("%s → %s", orDash(u.FromTemplate), orDash(u.ToTemplate))))
	}
	if u.SwapID != "" {
		body.WriteString(cardRow("Swap", colorize(u.SwapID, colMuted)))
	}
	if !u.CreatedAt.Time.IsZero() {
		body.WriteString(cardRow("Created", colorize(formatCreatedAt(u.CreatedAt.Time), colMuted)))
	}
	if u.StartedAt != nil && !u.StartedAt.Time.IsZero() {
		body.WriteString(cardRow("Started", colorize(formatCreatedAt(u.StartedAt.Time), colMuted)))
	}
	if u.FinishedAt != nil && !u.FinishedAt.Time.IsZero() {
		body.WriteString(cardRow("Finished", colorize(formatCreatedAt(u.FinishedAt.Time), colMuted)))
	}
	if errMsg := strings.TrimSpace(u.ErrorMessage); errMsg != "" {
		body.WriteString(cardRow("Error", colorize(errMsg, colError)))
	}
	if u.SessionID != "" && u.UpgradeID != "" && !isFinalSessionUpgradeState(u.State) {
		fmt.Fprintln(&body)
		fmt.Fprintln(&body, colorize("Next step", colMuted))
		body.WriteString(cardRow("check", agentCLI+" upgrade get "+u.SessionID+" "+u.UpgradeID))
	}
	renderAgentCard(w, body.String())
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func sessionUpgradeStateGlyph(state godo.HostedAgentSessionUpgradeState) string {
	switch state {
	case godo.HostedAgentSessionUpgradeStateSucceeded:
		return colorize("●", colSuccess)
	case godo.HostedAgentSessionUpgradeStatePending, godo.HostedAgentSessionUpgradeStateRunning:
		return colorize("…", colWarning)
	case godo.HostedAgentSessionUpgradeStateFailed, godo.HostedAgentSessionUpgradeStateRolledBack:
		return colorize("✗", colError)
	default:
		return colorize("·", colMuted)
	}
}

func colorizeSessionUpgradeState(state godo.HostedAgentSessionUpgradeState) string {
	label := strings.ToLower(strings.ReplaceAll(string(state), "_", " "))
	switch state {
	case godo.HostedAgentSessionUpgradeStateSucceeded:
		return colorize(label, colSuccess)
	case godo.HostedAgentSessionUpgradeStatePending, godo.HostedAgentSessionUpgradeStateRunning:
		return colorize(label, colWarning)
	case godo.HostedAgentSessionUpgradeStateFailed, godo.HostedAgentSessionUpgradeStateRolledBack:
		return colorize(label, colError)
	default:
		return colorize(label, colMuted)
	}
}

// --- workspaces -------------------------------------------------------------

func printWorkspacesList(w io.Writer, workspaces []godo.HostedAgentWorkspace) {
	if len(workspaces) == 0 {
		fmt.Fprintln(w, colorize("No workspaces", colMuted))
		return
	}
	noun := "workspaces"
	if len(workspaces) == 1 {
		noun = "workspace"
	}
	fmt.Fprintln(w, boldColor(fmt.Sprintf("%d %s", len(workspaces), noun), colHighlight))
	fmt.Fprintln(w)

	for i, ws := range workspaces {
		if i > 0 {
			fmt.Fprintln(w)
		}
		printWorkspaceListItem(w, &ws)
	}
}

func printWorkspaceListItem(w io.Writer, ws *godo.HostedAgentWorkspace) {
	if ws == nil {
		return
	}
	title := strings.TrimSpace(ws.Name)
	if title == "" {
		title = ws.WorkspaceID
	}
	fmt.Fprintf(w, "%s %s\n", workspaceStateGlyph(ws.State), boldColor(title, colHighlight))
	meta := []string{colorizeWorkspaceState(ws.State), colorize(fmt.Sprintf("%d GiB", ws.SizeLimitGiB), colMuted)}
	if ws.BytesUsed > 0 {
		meta = append(meta, colorize(humanBytes(uint64(ws.BytesUsed))+" used", colMuted))
	}
	if !ws.CreatedAt.Time.IsZero() {
		meta = append(meta, colorize(createdAgo(ws.CreatedAt.Time), colMuted))
	}
	fmt.Fprintf(w, "  %s\n", strings.Join(meta, colorize(" · ", colMuted)))
	if id := strings.TrimSpace(ws.WorkspaceID); id != "" && id != title {
		fmt.Fprintf(w, "  %s\n", colorize(id, colMuted))
	}
}

func printWorkspaceCard(w io.Writer, ws *godo.HostedAgentWorkspace, created bool) {
	if ws == nil {
		fmt.Fprintln(w, colorize("No workspace", colMuted))
		return
	}
	var body strings.Builder
	if created {
		fmt.Fprintf(&body, "%s\n\n", boldColor("Workspace created", colSuccess))
	}
	title := strings.TrimSpace(ws.Name)
	if title == "" {
		title = ws.WorkspaceID
	}
	body.WriteString(cardRow("Name", title))
	if id := strings.TrimSpace(ws.WorkspaceID); id != "" && id != title {
		body.WriteString(cardRow("ID", colorize(id, colMuted)))
	}
	body.WriteString(cardRow("State", workspaceStateGlyph(ws.State)+" "+colorizeWorkspaceState(ws.State)))
	body.WriteString(cardRow("Size limit", colorize(fmt.Sprintf("%d GiB", ws.SizeLimitGiB), colMuted)))
	if ws.BytesUsed > 0 {
		body.WriteString(cardRow("Used", colorize(humanBytes(uint64(ws.BytesUsed)), colMuted)))
	}
	if sess := strings.TrimSpace(ws.AttachedSessionID); sess != "" {
		body.WriteString(cardRow("Session", colorize(sess, colMuted)))
	}
	if ws.LastSavedAt != nil && !ws.LastSavedAt.Time.IsZero() {
		body.WriteString(cardRow("Last saved", colorize(formatCreatedAt(ws.LastSavedAt.Time), colMuted)))
	}
	if !ws.CreatedAt.Time.IsZero() {
		body.WriteString(cardRow("Created", colorize(formatCreatedAt(ws.CreatedAt.Time), colMuted)))
	}
	if created && strings.TrimSpace(ws.WorkspaceID) != "" {
		fmt.Fprintln(&body)
		fmt.Fprintln(&body, colorize("Next step", colMuted))
		body.WriteString(cardRow("create", agentCLI+" create --from-config <config> --workspace "+ws.WorkspaceID))
	}
	renderAgentCard(w, body.String())
}

func workspaceStateGlyph(state godo.HostedAgentWorkspaceState) string {
	switch state {
	case godo.HostedAgentWorkspaceStateAvailable, godo.HostedAgentWorkspaceStateAttached:
		return colorize("●", colSuccess)
	case godo.HostedAgentWorkspaceStateAttaching, godo.HostedAgentWorkspaceStateReleasing:
		return colorize("…", colWarning)
	case godo.HostedAgentWorkspaceStateFailed:
		return colorize("✗", colError)
	default:
		return colorize("·", colMuted)
	}
}

func colorizeWorkspaceState(state godo.HostedAgentWorkspaceState) string {
	label := strings.ToLower(string(state))
	switch state {
	case godo.HostedAgentWorkspaceStateAvailable, godo.HostedAgentWorkspaceStateAttached:
		return colorize(label, colSuccess)
	case godo.HostedAgentWorkspaceStateAttaching, godo.HostedAgentWorkspaceStateReleasing:
		return colorize(label, colWarning)
	case godo.HostedAgentWorkspaceStateFailed:
		return colorize(label, colError)
	default:
		return colorize(label, colMuted)
	}
}

// --- triggers ---------------------------------------------------------------

func printTriggersList(w io.Writer, triggers []do.HostedAgentTrigger) {
	if len(triggers) == 0 {
		fmt.Fprintln(w, colorize("No triggers", colMuted))
		return
	}
	noun := "triggers"
	if len(triggers) == 1 {
		noun = "trigger"
	}
	fmt.Fprintln(w, boldColor(fmt.Sprintf("%d %s", len(triggers), noun), colHighlight))
	fmt.Fprintln(w)

	for i, t := range triggers {
		if i > 0 {
			fmt.Fprintln(w)
		}
		printTriggerListItem(w, &t)
	}
}

func printTriggerListItem(w io.Writer, t *do.HostedAgentTrigger) {
	if t == nil || t.HostedAgentTrigger == nil {
		return
	}
	name := strings.TrimSpace(t.Name)
	if name == "" {
		name = t.TriggerID
	}
	fmt.Fprintf(w, "%s %s\n", triggerStatusGlyph(t.Status), boldColor(name, colHighlight))
	meta := []string{
		colorize(string(t.Kind), colMuted),
		colorize(string(t.SessionMode), colMuted),
		colorizeTriggerStatus(t.Status),
	}
	if agent := prettyAgentKind(t.AgentKind); agent != "" && agent != "agent" {
		meta = append(meta, colorize(agent, colMuted))
	}
	if !t.CreatedAt.Time.IsZero() {
		meta = append(meta, colorize(createdAgo(t.CreatedAt.Time), colMuted))
	}
	fmt.Fprintf(w, "  %s\n", strings.Join(meta, colorize(" · ", colMuted)))
	if id := strings.TrimSpace(t.TriggerID); id != "" && id != name {
		fmt.Fprintf(w, "  %s\n", colorize(id, colMuted))
	}
}

func printTriggerCard(w io.Writer, t *do.HostedAgentTrigger, created bool) {
	if t == nil || t.HostedAgentTrigger == nil {
		fmt.Fprintln(w, colorize("No trigger", colMuted))
		return
	}
	var body strings.Builder
	if created {
		fmt.Fprintf(&body, "%s\n\n", boldColor("Trigger created", colSuccess))
	}
	name := strings.TrimSpace(t.Name)
	if name == "" {
		name = t.TriggerID
	}
	body.WriteString(cardRow("Name", name))
	if id := strings.TrimSpace(t.TriggerID); id != "" && id != name {
		body.WriteString(cardRow("ID", colorize(id, colMuted)))
	}
	if kind := strings.TrimSpace(string(t.Kind)); kind != "" {
		body.WriteString(cardRow("Kind", colorize(kind, colMuted)))
	}
	if status := strings.TrimSpace(string(t.Status)); status != "" {
		body.WriteString(cardRow("Status", triggerStatusGlyph(t.Status)+" "+colorizeTriggerStatus(t.Status)))
	}
	if mode := strings.TrimSpace(string(t.SessionMode)); mode != "" {
		body.WriteString(cardRow("Mode", colorize(mode, colMuted)))
	}
	if agent := prettyAgentKind(t.AgentKind); agent != "" && agent != "agent" {
		body.WriteString(cardRow("Agent", agent))
	}
	if bound := strings.TrimSpace(t.BoundSessionID); bound != "" {
		body.WriteString(cardRow("Bound", colorize(bound, colMuted)))
	}
	if t.Webhook != nil {
		if provider := strings.TrimSpace(string(t.Webhook.Provider)); provider != "" {
			body.WriteString(cardRow("Provider", colorize(provider, colMuted)))
		}
		if url := strings.TrimSpace(t.Webhook.WebhookURL); url != "" {
			body.WriteString(cardRow("Webhook", colorize(truncateMiddle(url, 48), colMuted)))
		}
	}
	if t.Cron != nil {
		if expr := strings.TrimSpace(t.Cron.CronExpr); expr != "" {
			cron := expr
			if tz := strings.TrimSpace(t.Cron.Timezone); tz != "" {
				cron += " (" + tz + ")"
			}
			body.WriteString(cardRow("Cron", colorize(cron, colMuted)))
		}
		if !t.Cron.NextRunAt.Time.IsZero() {
			body.WriteString(cardRow("Next", colorize(t.Cron.NextRunAt.Time.UTC().Format("2006-01-02 15:04 UTC"), colMuted)))
		}
	}
	if !t.CreatedAt.Time.IsZero() {
		body.WriteString(cardRow("Created", colorize(formatCreatedAt(t.CreatedAt.Time), colMuted)))
	}
	renderAgentCard(w, body.String())
}

func printWebhookSecretCard(w io.Writer, secret, webhookURL string) {
	if strings.TrimSpace(secret) == "" {
		return
	}
	var body strings.Builder
	fmt.Fprintf(&body, "%s\n\n", boldColor("Webhook secret", colWarning))
	fmt.Fprintln(&body, colorize("Shown once — store it now", colMuted))
	fmt.Fprintln(&body)
	body.WriteString(cardRow("Secret", secret))
	if url := strings.TrimSpace(webhookURL); url != "" {
		body.WriteString(cardRow("URL", colorize(url, colMuted)))
	}
	renderAgentCard(w, body.String())
	fmt.Fprintln(w)
}

func triggerStatusGlyph(status godo.HostedAgentTriggerStatus) string {
	switch status {
	case godo.HostedAgentTriggerStatusActive:
		return colorize("●", colSuccess)
	case godo.HostedAgentTriggerStatusPaused:
		return colorize("○", colWarning)
	default:
		return colorize("·", colMuted)
	}
}

func colorizeTriggerStatus(status godo.HostedAgentTriggerStatus) string {
	label := strings.ToLower(string(status))
	switch status {
	case godo.HostedAgentTriggerStatusActive:
		return colorize(label, colSuccess)
	case godo.HostedAgentTriggerStatusPaused:
		return colorize(label, colWarning)
	default:
		return colorize(label, colMuted)
	}
}

// --- trigger executions -----------------------------------------------------

func printTriggerExecutionsList(w io.Writer, execs []do.HostedAgentTriggerExecution) {
	if len(execs) == 0 {
		fmt.Fprintln(w, colorize("No executions", colMuted))
		return
	}
	noun := "executions"
	if len(execs) == 1 {
		noun = "execution"
	}
	fmt.Fprintln(w, boldColor(fmt.Sprintf("%d %s", len(execs), noun), colHighlight))
	fmt.Fprintln(w)

	for i, e := range execs {
		if i > 0 {
			fmt.Fprintln(w)
		}
		printTriggerExecutionListItem(w, &e)
	}
}

func printTriggerExecutionListItem(w io.Writer, e *do.HostedAgentTriggerExecution) {
	if e == nil || e.HostedAgentTriggerExecution == nil {
		return
	}
	id := strings.TrimSpace(e.ExecutionID)
	if id == "" {
		id = "execution"
	}
	fmt.Fprintf(w, "%s %s\n", executionStatusGlyph(e.Status), boldColor(id, colHighlight))
	meta := []string{colorizeExecutionStatus(e.Status)}
	if sess := strings.TrimSpace(e.SessionID); sess != "" {
		meta = append(meta, colorize(sess, colMuted))
	}
	if !e.CreatedAt.Time.IsZero() {
		meta = append(meta, colorize(createdAgo(e.CreatedAt.Time), colMuted))
	}
	fmt.Fprintf(w, "  %s\n", strings.Join(meta, colorize(" · ", colMuted)))
	if reason := strings.TrimSpace(e.FailureReason); reason != "" {
		fmt.Fprintf(w, "  %s %s\n", colorize("fail", colError), colorize(reason, colMuted))
	}
}

func printTriggerExecutionCard(w io.Writer, e *do.HostedAgentTriggerExecution) {
	if e == nil || e.HostedAgentTriggerExecution == nil {
		fmt.Fprintln(w, colorize("No execution", colMuted))
		return
	}
	var body strings.Builder
	body.WriteString(cardRow("Execution", e.ExecutionID))
	if trig := strings.TrimSpace(e.TriggerID); trig != "" {
		body.WriteString(cardRow("Trigger", colorize(trig, colMuted)))
	}
	body.WriteString(cardRow("Status", executionStatusGlyph(e.Status)+" "+colorizeExecutionStatus(e.Status)))
	if sess := strings.TrimSpace(e.SessionID); sess != "" {
		body.WriteString(cardRow("Session", colorize(sess, colMuted)))
	}
	if run := strings.TrimSpace(e.RunID); run != "" {
		body.WriteString(cardRow("Run", colorize(run, colMuted)))
	}
	if reason := strings.TrimSpace(e.FailureReason); reason != "" {
		body.WriteString(cardRow("Failure", colorize(reason, colError)))
	}
	if !e.CreatedAt.Time.IsZero() {
		body.WriteString(cardRow("Created", colorize(formatCreatedAt(e.CreatedAt.Time), colMuted)))
	}
	renderAgentCard(w, body.String())

	if out := strings.TrimSpace(e.OutputText); out != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, boldColor("Output", colHighlight))
		fmt.Fprintln(w, out)
		if e.OutputTruncated {
			fmt.Fprintln(w, colorize("(output truncated)", colMuted))
		}
	}
}

func executionStatusGlyph(status godo.HostedAgentTriggerExecutionStatus) string {
	switch status {
	case godo.HostedAgentTriggerExecutionStatusSucceeded:
		return colorize("●", colSuccess)
	case godo.HostedAgentTriggerExecutionStatusRunning, godo.HostedAgentTriggerExecutionStatusPending:
		return colorize("…", colWarning)
	case godo.HostedAgentTriggerExecutionStatusFailed:
		return colorize("✗", colError)
	default:
		return colorize("·", colMuted)
	}
}

func colorizeExecutionStatus(status godo.HostedAgentTriggerExecutionStatus) string {
	label := strings.ToLower(string(status))
	switch status {
	case godo.HostedAgentTriggerExecutionStatusSucceeded:
		return colorize(label, colSuccess)
	case godo.HostedAgentTriggerExecutionStatusRunning, godo.HostedAgentTriggerExecutionStatusPending:
		return colorize(label, colWarning)
	case godo.HostedAgentTriggerExecutionStatusFailed:
		return colorize(label, colError)
	default:
		return colorize(label, colMuted)
	}
}

// --- reusable sessions / providers / upload --------------------------------

func printReusableSessionsList(w io.Writer, sessions []do.HostedAgentReusableSession) {
	if len(sessions) == 0 {
		fmt.Fprintln(w, colorize("No reusable sessions", colMuted))
		return
	}
	noun := "reusable sessions"
	if len(sessions) == 1 {
		noun = "reusable session"
	}
	fmt.Fprintln(w, boldColor(fmt.Sprintf("%d %s", len(sessions), noun), colHighlight))
	fmt.Fprintln(w)

	for i, s := range sessions {
		if i > 0 {
			fmt.Fprintln(w)
		}
		if s.HostedAgentReusableSession == nil {
			continue
		}
		ref := strings.TrimSpace(s.Name)
		if ref == "" {
			ref = s.SessionID
		}
		fmt.Fprintf(w, "%s %s\n", sessionStatusGlyph(s.Status), boldColor(ref, colHighlight))
		meta := []string{prettyAgentKind(s.AgentKind), colorizeSessionStatus(s.Status)}
		if !s.CreatedAt.Time.IsZero() {
			meta = append(meta, colorize(createdAgo(s.CreatedAt.Time), colMuted))
		}
		fmt.Fprintf(w, "  %s\n", strings.Join(meta, colorize(" · ", colMuted)))
		if Verbose {
			if id := strings.TrimSpace(s.SessionID); id != "" && id != ref {
				fmt.Fprintf(w, "  %s\n", colorize(id, colMuted))
			}
		}
	}
}

func printWebhookProvidersList(w io.Writer, providers []do.HostedAgentWebhookProvider) {
	if len(providers) == 0 {
		fmt.Fprintln(w, colorize("No providers", colMuted))
		return
	}
	noun := "providers"
	if len(providers) == 1 {
		noun = "provider"
	}
	fmt.Fprintln(w, boldColor(fmt.Sprintf("%d %s", len(providers), noun), colHighlight))
	fmt.Fprintln(w)

	for i, p := range providers {
		if i > 0 {
			fmt.Fprintln(w)
		}
		if p.HostedAgentWebhookProvider == nil {
			continue
		}
		name := strings.TrimSpace(p.DisplayName)
		if name == "" {
			name = string(p.Key)
		}
		fmt.Fprintf(w, "%s %s\n", colorize("●", colSuccess), boldColor(name, colHighlight))
		meta := []string{colorize(string(p.Key), colMuted)}
		if p.Signature != nil {
			if scheme := strings.TrimSpace(string(p.Signature.Scheme)); scheme != "" {
				meta = append(meta, colorize(scheme, colMuted))
			}
			if header := strings.TrimSpace(p.Signature.Header); header != "" {
				meta = append(meta, colorize(header, colMuted))
			}
		}
		fmt.Fprintf(w, "  %s\n", strings.Join(meta, colorize(" · ", colMuted)))
		if docs := strings.TrimSpace(p.DocsURL); docs != "" {
			fmt.Fprintf(w, "  %s\n", colorize(docs, colMuted))
		}
	}
}

func printWorkspaceUploadCard(w io.Writer, path string, bytesWritten int64) {
	var body strings.Builder
	fmt.Fprintf(&body, "%s\n\n", boldColor("Upload complete", colSuccess))
	body.WriteString(cardRow("Path", path))
	body.WriteString(cardRow("Bytes", colorize(fmt.Sprintf("%d", bytesWritten), colMuted)))
	renderAgentCard(w, body.String())
}

func humanBytes(n uint64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
	case n >= gb:
		return fmt.Sprintf("%.1f GB", float64(n)/float64(gb))
	case n >= mb:
		return fmt.Sprintf("%.1f MB", float64(n)/float64(mb))
	case n >= kb:
		return fmt.Sprintf("%.1f KB", float64(n)/float64(kb))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// printDetachNotice tells the user that Ctrl-C/Ctrl-D only closed the local
// connection — the hosted session keeps running until explicitly removed.
func printDetachNotice(w io.Writer, sessionRef string) {
	fmt.Fprintln(w)
	fmt.Fprintf(w, "%s\n", boldColor("✓ Disconnected from session locally", colSuccess))
	fmt.Fprintln(w, colorize("Your session is still active in the cloud.", colMuted))
}

// printSessionEndedNotice is shown when the remote run can no longer accept input.
func printSessionEndedNotice(w io.Writer, sessionRef string) {
	fmt.Fprintln(w)
	fmt.Fprintln(w, colorize("This session's run has ended and can't accept new input.", colWarning))
	ref := strings.TrimSpace(sessionRef)
	if ref == "" {
		ref = "<session>"
	}
	fmt.Fprintf(w, "  %s %s\n", colorize("remove", colMuted), "doctl harness-runtime remove "+ref)
	fmt.Fprintf(w, "  %s %s\n", colorize("create", colMuted), "doctl harness-runtime create --harness opencode --name new-session")
}

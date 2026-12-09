/*
Copyright 2026 The Doctl Authors All rights reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package displayers

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
)

// HostedAgentSession wraps one or more hosted-agent sessions for display. The
// same struct backs `doctl harness-runtime start`, `... show`, and `... list` — a slice
// of len 1 vs len N is the only difference between them.
// Set Single=true for get/create verbs so JSON output is a bare object;
// leave false (default) for list so JSON output is always an array.
type HostedAgentSession struct {
	Sessions []do.HostedAgentSession
	Single   bool
}

var _ Displayable = &HostedAgentSession{}

func (h *HostedAgentSession) JSON(out io.Writer) error {
	// Unwrap to the godo type so the JSON output stays flat (matches the
	// server wire format, not doctl's nested do.* wrapper).
	raw := make([]any, 0, len(h.Sessions))
	for _, s := range h.Sessions {
		raw = append(raw, s.HostedAgentSession)
	}
	if h.Single && len(raw) == 1 {
		return writeJSON(raw[0], out)
	}
	return writeJSON(raw, out)
}

func (h *HostedAgentSession) Cols() []string {
	cols := []string{"SessionID", "Name", "AgentKind", "Status", "ConfigID", "ParentSessionID", "ForkID", "RepoHint", "CreatedAt"}

	// A pause reason only exists on paused sessions, so the column is carried
	// only when some session has one — otherwise every list would grow a blank
	// column. It is also included when there is nothing to show, so the column
	// still appears in the --format help text and stays discoverable.
	if len(h.Sessions) == 0 || h.anyPauseReason() {
		cols = append(cols, "PauseReason")
	}
	// Same rule for the persistent workspace: most sessions have none.
	if len(h.Sessions) == 0 || h.anyWorkspace() {
		cols = append(cols, "WorkspaceID")
	}
	// Same rule for config drift: only sessions whose live config was changed
	// after create carry it.
	if len(h.Sessions) == 0 || h.anyConfigDrifted() {
		cols = append(cols, "ConfigDrifted")
	}
	return cols
}

func (h *HostedAgentSession) anyConfigDrifted() bool {
	for _, s := range h.Sessions {
		if s.HostedAgentSession != nil && s.ConfigDrifted {
			return true
		}
	}
	return false
}

func (h *HostedAgentSession) anyWorkspace() bool {
	for _, s := range h.Sessions {
		if s.HostedAgentSession != nil && s.WorkspaceID != "" {
			return true
		}
	}
	return false
}

func (h *HostedAgentSession) anyPauseReason() bool {
	for _, s := range h.Sessions {
		if s.PauseReason != "" {
			return true
		}
	}
	return false
}

func (h *HostedAgentSession) ColMap() map[string]string {
	return map[string]string{
		"SessionID":       "Session",
		"Name":            "Name",
		"AgentKind":       "Agent",
		"Status":          "Status",
		"ConfigID":        "Config",
		"ParentSessionID": "Parent",
		"ForkID":          "Fork",
		"RepoHint":        "Repo",
		"CreatedAt":       "Created",
		"PauseReason":     "Pause Reason",
		"WorkspaceID":     "Workspace",
		"ConfigDrifted":   "Drifted",
	}
}

func (h *HostedAgentSession) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Sessions))
	for _, s := range h.Sessions {
		if s.HostedAgentSession == nil {
			continue
		}
		out = append(out, map[string]any{
			"SessionID":       s.SessionID,
			"Name":            s.Name,
			"AgentKind":       s.AgentKind,
			"Status":          s.Status,
			"ConfigID":        s.ConfigID,
			"ParentSessionID": s.ParentSessionID,
			"ForkID":          s.ForkID,
			"RepoHint":        s.RepoHint,
			"CreatedAt":       s.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z"),
			// Passed through verbatim: the API reserves the right to add
			// reasons, so an unrecognized value is shown as-is rather than
			// flattened to "unknown".
			"PauseReason":   string(s.PauseReason),
			"WorkspaceID":   s.WorkspaceID,
			"ConfigDrifted": s.ConfigDrifted,
		})
	}
	return out
}

// HostedAgentCheckpoint wraps one or more session checkpoints for display.
type HostedAgentCheckpoint struct {
	Checkpoints []godo.HostedAgentCheckpoint
	Single      bool
}

var _ Displayable = &HostedAgentCheckpoint{}

func (h *HostedAgentCheckpoint) JSON(out io.Writer) error {
	if h.Single && len(h.Checkpoints) == 1 {
		return writeJSON(h.Checkpoints[0], out)
	}
	return writeJSON(h.Checkpoints, out)
}

func (h *HostedAgentCheckpoint) Cols() []string {
	return []string{"CheckpointID", "SessionID", "Status", "Kind", "Label", "SizeBytes", "CreatedAt"}
}

func (h *HostedAgentCheckpoint) ColMap() map[string]string {
	return map[string]string{
		"CheckpointID": "Checkpoint",
		"SessionID":    "Session",
		"Status":       "Status",
		"Kind":         "Kind",
		"Label":        "Label",
		"SizeBytes":    "SizeBytes",
		"CreatedAt":    "Created",
	}
}

func (h *HostedAgentCheckpoint) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Checkpoints))
	for _, cp := range h.Checkpoints {
		out = append(out, map[string]any{
			"CheckpointID": cp.CheckpointID,
			"SessionID":    cp.SessionID,
			"Status":       cp.Status,
			"Kind":         cp.Kind,
			"Label":        cp.Label,
			"SizeBytes":    cp.SizeBytes,
			"CreatedAt":    cp.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	return out
}

// HostedAgentSessionUpgrade wraps session upgrades for display.
type HostedAgentSessionUpgrade struct {
	Upgrades []godo.HostedAgentSessionUpgrade
	Single   bool
}

var _ Displayable = &HostedAgentSessionUpgrade{}

func (h *HostedAgentSessionUpgrade) JSON(out io.Writer) error {
	if h.Single && len(h.Upgrades) == 1 {
		return writeJSON(h.Upgrades[0], out)
	}
	if h.Upgrades == nil {
		return writeJSON([]godo.HostedAgentSessionUpgrade{}, out)
	}
	return writeJSON(h.Upgrades, out)
}

func (h *HostedAgentSessionUpgrade) Cols() []string {
	return []string{"UpgradeID", "SessionID", "State", "When", "FromConfigID", "ToConfigID", "FromTemplate", "ToTemplate", "SwapID", "Error", "CreatedAt", "StartedAt", "FinishedAt"}
}

func (h *HostedAgentSessionUpgrade) ColMap() map[string]string {
	return map[string]string{
		"UpgradeID":    "Upgrade",
		"SessionID":    "Session",
		"State":        "State",
		"When":         "When",
		"FromConfigID": "From Config",
		"ToConfigID":   "To Config",
		"FromTemplate": "From Template",
		"ToTemplate":   "To Template",
		"SwapID":       "Swap",
		"Error":        "Error",
		"CreatedAt":    "Created",
		"StartedAt":    "Started",
		"FinishedAt":   "Finished",
	}
}

func (h *HostedAgentSessionUpgrade) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Upgrades))
	for _, u := range h.Upgrades {
		started := ""
		if u.StartedAt != nil {
			started = u.StartedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		finished := ""
		if u.FinishedAt != nil {
			finished = u.FinishedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		out = append(out, map[string]any{
			"UpgradeID":    u.UpgradeID,
			"SessionID":    u.SessionID,
			"State":        u.State,
			"When":         u.When,
			"FromConfigID": u.FromConfigID,
			"ToConfigID":   u.ToConfigID,
			"FromTemplate": u.FromTemplate,
			"ToTemplate":   u.ToTemplate,
			"SwapID":       u.SwapID,
			"Error":        u.ErrorMessage,
			"CreatedAt":    u.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z"),
			"StartedAt":    started,
			"FinishedAt":   finished,
		})
	}
	return out
}

// HostedAgentWorkspace wraps one or more persistent workspaces for display.
type HostedAgentWorkspace struct {
	Workspaces []godo.HostedAgentWorkspace
	Single     bool
}

var _ Displayable = &HostedAgentWorkspace{}

func (h *HostedAgentWorkspace) JSON(out io.Writer) error {
	if h.Single && len(h.Workspaces) == 1 {
		return writeJSON(h.Workspaces[0], out)
	}
	if h.Workspaces == nil {
		// An empty list is [], not null.
		return writeJSON([]godo.HostedAgentWorkspace{}, out)
	}
	return writeJSON(h.Workspaces, out)
}

func (h *HostedAgentWorkspace) Cols() []string {
	return []string{"WorkspaceID", "Name", "State", "SizeLimitGiB", "BytesUsed", "AttachedSessionID", "LastSavedAt", "CreatedAt"}
}

func (h *HostedAgentWorkspace) ColMap() map[string]string {
	return map[string]string{
		"WorkspaceID":       "ID",
		"Name":              "Name",
		"State":             "State",
		"SizeLimitGiB":      "Size Limit (GiB)",
		"BytesUsed":         "Used",
		"AttachedSessionID": "Attached Session",
		"LastSavedAt":       "Last Saved",
		"CreatedAt":         "Created",
	}
}

func (h *HostedAgentWorkspace) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Workspaces))
	for _, w := range h.Workspaces {
		// Not saved yet is blank rather than a zero time.
		lastSaved := ""
		if w.LastSavedAt != nil && !w.LastSavedAt.Time.IsZero() {
			lastSaved = w.LastSavedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		used := uint64(0)
		if w.BytesUsed > 0 {
			used = uint64(w.BytesUsed)
		}
		out = append(out, map[string]any{
			"WorkspaceID":       w.WorkspaceID,
			"Name":              w.Name,
			"State":             string(w.State),
			"SizeLimitGiB":      w.SizeLimitGiB,
			"BytesUsed":         BytesToHumanReadableUnitBinary(used),
			"AttachedSessionID": w.AttachedSessionID,
			"LastSavedAt":       lastSaved,
			"CreatedAt":         w.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	return out
}

// HostedAgentWorkspaceUpload renders the result of `doctl harness-runtime upload`.
// Upload is single-file-only today (Uploads always has exactly one element),
// so JSON() defaults to list semantics (always an array) like every other
// list-shaped displayer; set Single=true if a future bare-object verb needs it
// (see MARSOHS-869/887 — a bare len==1 unwrap silently changes the container
// type based on row count, breaking callers that range or count the result).
type HostedAgentWorkspaceUpload struct {
	Uploads []*godo.HostedAgentWorkspaceUploadResponse
	Single  bool
}

var _ Displayable = &HostedAgentWorkspaceUpload{}

func (h *HostedAgentWorkspaceUpload) JSON(out io.Writer) error {
	if h.Single && len(h.Uploads) == 1 {
		return writeJSON(h.Uploads[0], out)
	}
	return writeJSON(h.Uploads, out)
}

func (h *HostedAgentWorkspaceUpload) Cols() []string {
	return []string{"Path", "BytesWritten"}
}

func (h *HostedAgentWorkspaceUpload) ColMap() map[string]string {
	return map[string]string{
		"Path":         "Path",
		"BytesWritten": "BytesWritten",
	}
}

func (h *HostedAgentWorkspaceUpload) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Uploads))
	for _, u := range h.Uploads {
		if u == nil {
			continue
		}
		out = append(out, map[string]any{
			"Path":         u.Path,
			"BytesWritten": u.BytesWritten,
		})
	}
	return out
}

// HostedAgentSandboxExec renders the result of `doctl harness-runtime exec`
// under `-o json`, or under `--format`. By default the command passes the
// guest's stdout and stderr straight through instead, so it composes in a
// pipeline; only a caller who asked for a document or for columns gets these.
//
// Single is always set by the exec verb (one command, one result), but the field
// is kept explicit rather than unwrapping on len==1, so the JSON container type
// never changes with the row count (MARSOHS-869/887).
type HostedAgentSandboxExec struct {
	Execs  []*godo.HostedAgentSandboxExecResponse
	Single bool
}

var _ Displayable = &HostedAgentSandboxExec{}

func (h *HostedAgentSandboxExec) JSON(out io.Writer) error {
	if h.Single && len(h.Execs) == 1 {
		return writeJSON(h.Execs[0], out)
	}
	return writeJSON(h.Execs, out)
}

func (h *HostedAgentSandboxExec) Cols() []string {
	return []string{"ExitCode", "Stdout", "Stderr"}
}

func (h *HostedAgentSandboxExec) ColMap() map[string]string {
	return map[string]string{
		"ExitCode": "ExitCode",
		"Stdout":   "Stdout",
		"Stderr":   "Stderr",
	}
}

func (h *HostedAgentSandboxExec) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Execs))
	for _, e := range h.Execs {
		if e == nil {
			continue
		}
		out = append(out, map[string]any{
			"ExitCode": e.ExitCode,
			"Stdout":   e.Stdout,
			"Stderr":   e.Stderr,
		})
	}
	return out
}

// HostedAgentPromptResult is one headless prompt run: the answer the agent
// produced, plus the accounting for the run that produced it. There is no godo
// type for this — it is assembled from the run's events rather than returned by
// a single call.
type HostedAgentPromptResult struct {
	SessionID      string `json:"session_id"`
	RunID          string `json:"run_id"`
	Text           string `json:"text"`
	Reasoning      string `json:"reasoning,omitempty"`
	Status         string `json:"status"`
	TotalTokensIn  int64  `json:"total_tokens_in,omitempty"`
	TotalTokensOut int64  `json:"total_tokens_out,omitempty"`
	RunCostMicros  int64  `json:"run_cost_micros,omitempty"`
	Error          string `json:"error,omitempty"`
}

// HostedAgentPrompt renders the result of `doctl harness-runtime prompt`. Set
// Single=true so the verb emits a bare JSON object rather than a one-element
// array, matching the sandbox exec displayer.
type HostedAgentPrompt struct {
	Prompts []*HostedAgentPromptResult
	Single  bool
}

var _ Displayable = &HostedAgentPrompt{}

func (h *HostedAgentPrompt) JSON(out io.Writer) error {
	if h.Single && len(h.Prompts) == 1 {
		return writeJSON(h.Prompts[0], out)
	}
	return writeJSON(h.Prompts, out)
}

func (h *HostedAgentPrompt) Cols() []string {
	return []string{"SessionID", "RunID", "Status", "Text"}
}

func (h *HostedAgentPrompt) ColMap() map[string]string {
	return map[string]string{
		"SessionID": "SessionID",
		"RunID":     "RunID",
		"Status":    "Status",
		"Text":      "Text",
	}
}

func (h *HostedAgentPrompt) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Prompts))
	for _, p := range h.Prompts {
		if p == nil {
			continue
		}
		out = append(out, map[string]any{
			"SessionID": p.SessionID,
			"RunID":     p.RunID,
			"Status":    p.Status,
			"Text":      p.Text,
		})
	}
	return out
}

// HostedAgentCancel renders the result of `doctl harness-runtime cancel`: the
// outcome and the turn it was aimed at, which the server resolves when no run
// id was given. RunID is empty when an unnamed cancel found nothing running.
type HostedAgentCancel struct {
	SessionID string `json:"session_id"`
	RunID     string `json:"run_id,omitempty"`
	Outcome   string `json:"outcome"`
}

var _ Displayable = &HostedAgentCancel{}

func (h *HostedAgentCancel) JSON(out io.Writer) error {
	return writeJSON(h, out)
}

func (h *HostedAgentCancel) Cols() []string {
	return []string{"SessionID", "RunID", "Outcome"}
}

func (h *HostedAgentCancel) ColMap() map[string]string {
	return map[string]string{
		"SessionID": "Session ID",
		"RunID":     "Run ID",
		"Outcome":   "Outcome",
	}
}

func (h *HostedAgentCancel) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	return []map[string]any{{
		"SessionID": h.SessionID,
		"RunID":     h.RunID,
		"Outcome":   h.Outcome,
	}}
}

// HostedAgentWorkspaceEntryItem is one directory entry in a workspace listing.
// The listing is assembled client-side from a sandbox exec, so there is no godo
// wire type to wrap.
type HostedAgentWorkspaceEntryItem struct {
	// Type is a friendly label for the entry kind: dir, file, symlink, and so on.
	Type string `json:"type"`
	// SizeBytes is the entry's apparent size, as reported by the guest.
	SizeBytes int64 `json:"size_bytes"`
	// ModifiedAt is the entry's mtime.
	ModifiedAt time.Time `json:"modified_at"`
	// Path is the entry's path as the guest resolved it, ready to be passed
	// back to `ls`, `cat`, `download`, or `exec --workdir`.
	Path string `json:"path"`
}

// HostedAgentWorkspaceEntry renders the listing produced by
// `doctl harness-runtime files ls`. Entries is the only field so an empty listing
// still emits `[]` under `-o json`.
type HostedAgentWorkspaceEntry struct {
	Entries []HostedAgentWorkspaceEntryItem
}

var _ Displayable = &HostedAgentWorkspaceEntry{}

func (h *HostedAgentWorkspaceEntry) JSON(out io.Writer) error {
	return writeJSON(h.Entries, out)
}

func (h *HostedAgentWorkspaceEntry) Cols() []string {
	return []string{"Type", "SizeBytes", "ModifiedAt", "Path"}
}

func (h *HostedAgentWorkspaceEntry) ColMap() map[string]string {
	return map[string]string{
		"Type":       "Type",
		"SizeBytes":  "Size",
		"ModifiedAt": "Modified",
		"Path":       "Path",
	}
}

func (h *HostedAgentWorkspaceEntry) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Entries))
	for _, e := range h.Entries {
		out = append(out, map[string]any{
			"Type":       e.Type,
			"SizeBytes":  e.SizeBytes,
			"ModifiedAt": e.ModifiedAt.UTC().Format("2006-01-02T15:04:05Z"),
			"Path":       e.Path,
		})
	}
	return out
}

// HostedAgentWorkspaceFile renders the result of `doctl harness-runtime files cat`
// under `-o json`, or under `--format`. By default the command writes the
// file's bytes straight through instead, so it composes in a pipeline.
type HostedAgentWorkspaceFile struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	SizeBytes int    `json:"size_bytes"`
}

var _ Displayable = &HostedAgentWorkspaceFile{}

func (h *HostedAgentWorkspaceFile) JSON(out io.Writer) error {
	return writeJSON(h, out)
}

func (h *HostedAgentWorkspaceFile) Cols() []string {
	return []string{"Path", "SizeBytes"}
}

func (h *HostedAgentWorkspaceFile) ColMap() map[string]string {
	return map[string]string{
		"Path":      "Path",
		"SizeBytes": "Size",
	}
}

func (h *HostedAgentWorkspaceFile) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	return []map[string]any{{
		"Path":      h.Path,
		"SizeBytes": h.SizeBytes,
	}}
}

// HostedAgentConfig renders full Agent Configs, backing `doctl harness-runtime config
// get` and `... create`. Set Single=true so those verbs emit a bare JSON
// object; the list verb uses HostedAgentConfigSummary instead.
type HostedAgentConfig struct {
	Configs []godo.HostedAgentConfig
	Single  bool
}

var _ Displayable = &HostedAgentConfig{}

func (h *HostedAgentConfig) JSON(out io.Writer) error {
	if h.Single && len(h.Configs) == 1 {
		return writeJSON(h.Configs[0], out)
	}
	return writeJSON(h.Configs, out)
}

func (h *HostedAgentConfig) Cols() []string {
	return []string{"ID", "Name", "SchemaVersion", "ContentHash", "CreatedBy", "CreatedAt"}
}

func (h *HostedAgentConfig) ColMap() map[string]string {
	return map[string]string{
		"ID":            "ID",
		"Name":          "Name",
		"SchemaVersion": "SchemaVersion",
		"ContentHash":   "ContentHash",
		"CreatedBy":     "CreatedBy",
		"CreatedAt":     "Created",
	}
}

func (h *HostedAgentConfig) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Configs))
	for _, c := range h.Configs {
		out = append(out, map[string]any{
			"ID":            c.ID,
			"Name":          c.Name,
			"SchemaVersion": c.AgentSpecSchemaVersion,
			"ContentHash":   c.ContentHash,
			"CreatedBy":     c.CreatedBy,
			"CreatedAt":     c.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	return out
}

// HostedAgentConfigSummary renders the list view of Agent Configs (no manifest
// or credential slots), backing `doctl harness-runtime config list`.
type HostedAgentConfigSummary struct {
	Configs []godo.HostedAgentConfigSummary
}

var _ Displayable = &HostedAgentConfigSummary{}

func (h *HostedAgentConfigSummary) JSON(out io.Writer) error {
	return writeJSON(h.Configs, out)
}

func (h *HostedAgentConfigSummary) Cols() []string {
	return []string{"ID", "Name", "SchemaVersion", "ContentHash", "CreatedBy", "CreatedAt"}
}

func (h *HostedAgentConfigSummary) ColMap() map[string]string {
	return map[string]string{
		"ID":            "ID",
		"Name":          "Name",
		"SchemaVersion": "SchemaVersion",
		"ContentHash":   "ContentHash",
		"CreatedBy":     "CreatedBy",
		"CreatedAt":     "Created",
	}
}

func (h *HostedAgentConfigSummary) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Configs))
	for _, c := range h.Configs {
		out = append(out, map[string]any{
			"ID":            c.ID,
			"Name":          c.Name,
			"SchemaVersion": c.AgentSpecSchemaVersion,
			"ContentHash":   c.ContentHash,
			"CreatedBy":     c.CreatedBy,
			"CreatedAt":     c.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}
	return out
}

// HostedAgentSandboxSize renders the sandbox size catalog for
// `doctl harness-runtime sizes list`.
type HostedAgentSandboxSize struct {
	Sizes []godo.HostedAgentSandboxSize
}

var _ Displayable = &HostedAgentSandboxSize{}

func (h *HostedAgentSandboxSize) JSON(out io.Writer) error {
	return writeJSON(h.Sizes, out)
}

func (h *HostedAgentSandboxSize) Cols() []string {
	return []string{"Slug", "VCPUs", "MemoryMB", "PricePerHourUSD", "PricePerMonthUSD"}
}

func (h *HostedAgentSandboxSize) ColMap() map[string]string {
	return map[string]string{
		"Slug":             "Slug",
		"VCPUs":            "VCPUs",
		"MemoryMB":         "Memory (MB)",
		"PricePerHourUSD":  "Price/Hour (USD)",
		"PricePerMonthUSD": "Price/Month (USD)",
	}
}

func (h *HostedAgentSandboxSize) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Sizes))
	for _, s := range h.Sizes {
		out = append(out, map[string]any{
			"Slug":             s.Slug,
			"VCPUs":            s.VCPUs,
			"MemoryMB":         s.MemoryMB,
			"PricePerHourUSD":  fmt.Sprintf("%0.5f", s.PricePerHourUSD),
			"PricePerMonthUSD": fmt.Sprintf("%0.3f", s.PricePerMonthUSD),
		})
	}
	return out
}

// HostedAgentRegion renders the per-team region catalog for
// `doctl harness-runtime regions list`.
type HostedAgentRegion struct {
	Regions []godo.HostedAgentRegion
}

var _ Displayable = &HostedAgentRegion{}

func (h *HostedAgentRegion) JSON(out io.Writer) error {
	return writeJSON(h.Regions, out)
}

func (h *HostedAgentRegion) Cols() []string {
	return []string{"Slug", "Default"}
}

func (h *HostedAgentRegion) ColMap() map[string]string {
	return map[string]string{
		"Slug":    "Slug",
		"Default": "Default",
	}
}

func (h *HostedAgentRegion) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Regions))
	for _, r := range h.Regions {
		// Marked rather than printed as a bare bool: the column answers "which
		// one do I get if I omit --region", and a column of true/false reads as
		// a property of each region instead of a choice among them.
		marker := ""
		if r.IsDefault {
			marker = "*"
		}
		out = append(out, map[string]any{
			"Slug":    r.Slug,
			"Default": marker,
		})
	}
	return out
}

// HostedAgentTemplate wraps team custom sandbox templates for display.
type HostedAgentTemplate struct {
	Templates []godo.HostedAgentTemplate
	Single    bool
}

var _ Displayable = &HostedAgentTemplate{}

func (h *HostedAgentTemplate) JSON(out io.Writer) error {
	if h.Single && len(h.Templates) == 1 {
		return writeJSON(h.Templates[0], out)
	}
	return writeJSON(h.Templates, out)
}

func (h *HostedAgentTemplate) Cols() []string {
	return []string{"TemplateID", "Name", "Status", "BaseTemplate", "CreatedAt"}
}

func (h *HostedAgentTemplate) ColMap() map[string]string {
	return map[string]string{
		"TemplateID":   "Template",
		"Name":         "Name",
		"Status":       "Status",
		"BaseTemplate": "Base",
		"CreatedAt":    "Created",
	}
}

func (h *HostedAgentTemplate) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Templates))
	for _, t := range h.Templates {
		base := ""
		if t.Spec != nil {
			base = t.Spec.BaseTemplate
		}
		created := ""
		if !t.CreatedAt.Time.IsZero() {
			created = t.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		out = append(out, map[string]any{
			"TemplateID":   t.TemplateID,
			"Name":         t.Name,
			"Status":       t.Status,
			"BaseTemplate": base,
			"CreatedAt":    created,
		})
	}
	return out
}

// HostedAgentTemplateBuild wraps template build history for display.
type HostedAgentTemplateBuild struct {
	Builds []godo.HostedAgentTemplateBuild
	Single bool
}

var _ Displayable = &HostedAgentTemplateBuild{}

func (h *HostedAgentTemplateBuild) JSON(out io.Writer) error {
	if h.Single && len(h.Builds) == 1 {
		return writeJSON(h.Builds[0], out)
	}
	return writeJSON(h.Builds, out)
}

func (h *HostedAgentTemplateBuild) Cols() []string {
	return []string{"BuildID", "TemplateID", "Name", "Status", "CreatedAt"}
}

func (h *HostedAgentTemplateBuild) ColMap() map[string]string {
	return map[string]string{
		"BuildID":    "Build",
		"TemplateID": "Template",
		"Name":       "Name",
		"Status":     "Status",
		"CreatedAt":  "Created",
	}
}

func (h *HostedAgentTemplateBuild) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Builds))
	for _, b := range h.Builds {
		created := ""
		if !b.CreatedAt.Time.IsZero() {
			created = b.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		out = append(out, map[string]any{
			"BuildID":    b.BuildID,
			"TemplateID": b.TemplateID,
			"Name":       b.Name,
			"Status":     b.Status,
			"CreatedAt":  created,
		})
	}
	return out
}

// HostedAgentConnection renders external-provider connections for
// `doctl harness-runtime connections`. Actor leads the table because the actor
// is what a manifest secret slot binds to; no token is ever shown. Protected
// (deletion_protected) is always a column, protected or not: it is the only
// signal that a revoke will be refused, and a column that came and went would
// leave "not protected" indistinguishable from "not reported".
type HostedAgentConnection struct {
	Connections []godo.HostedAgentConnection
	Single      bool
}

var _ Displayable = &HostedAgentConnection{}

func (h *HostedAgentConnection) JSON(out io.Writer) error {
	if h.Single && len(h.Connections) == 1 {
		return writeJSON(h.Connections[0], out)
	}
	return writeJSON(h.Connections, out)
}

func (h *HostedAgentConnection) Cols() []string {
	return []string{"Actor", "ID", "Provider", "Status", "Protected", "Scopes", "CreatedAt"}
}

func (h *HostedAgentConnection) ColMap() map[string]string {
	return map[string]string{
		"Actor":     "Actor",
		"ID":        "ID",
		"Provider":  "Provider",
		"Status":    "Status",
		"Protected": "Protected",
		"Scopes":    "Scopes",
		"CreatedAt": "Created",
	}
}

func (h *HostedAgentConnection) KV() []map[string]any {
	if h == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(h.Connections))
	for _, c := range h.Connections {
		created := ""
		if c.CreatedAt != nil && !c.CreatedAt.Time.IsZero() {
			created = c.CreatedAt.Time.UTC().Format("2006-01-02T15:04:05Z")
		}
		scopes := ""
		if c.OAuth != nil {
			scopes = strings.Join(c.OAuth.Scopes, ",")
		}
		out = append(out, map[string]any{
			"Actor":     c.ActorID,
			"ID":        c.ID,
			"Provider":  c.Provider,
			"Status":    c.Status,
			"Protected": c.DeletionProtected,
			"Scopes":    scopes,
			"CreatedAt": created,
		})
	}
	return out
}

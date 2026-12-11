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

package commands

import (
	"bytes"
	"strings"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/internal/agentproxy/opencode"
	"github.com/digitalocean/doctl/internal/ui"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRenderAgentsHelpLongColorizesCodeOnly(t *testing.T) {
	in := "Intro text.\n\n```bash\ndoctl agents run\n```\n\nMore text."
	out := renderAgentsHelpLong(in)
	assert.Contains(t, out, "Intro text.")
	assert.Contains(t, out, "More text.")
	assert.Contains(t, out, "doctl agents run")
	assert.NotContains(t, out, "```")
}

// MARSOHS-2591: Long must follow stylingEnabled (env.Style), not detectStyling().
// Otherwise -o json on a TTY leaves the header plain but boxes the code body.
func TestRenderAgentsHelpLong_FollowsStylingEnabled(t *testing.T) {
	prev := stylingEnabled
	t.Cleanup(func() { stylingEnabled = prev })

	in := "See:\n\n```bash\ndoctl agents run\n```\n"

	stylingEnabled = false
	plain := renderAgentsHelpLong(in)
	assert.Contains(t, plain, "doctl agents run")
	assert.NotContains(t, plain, "╭", "Style off must not border code blocks")
	assert.Contains(t, plain, "  doctl agents run")

	stylingEnabled = true
	styled := renderAgentsHelpLong(in)
	assert.Contains(t, styled, "doctl agents run")
	assert.Contains(t, styled, "╭", "Style on must border code blocks")
}

// MARSOHS-2591: root UsageFunc re-renders Short+Long. agentsStyledHelpFunc must
// not call UsageString(), or rotate-secret --help prints the description twice.
func TestAgentsStyledHelpFunc_LongAppearsOnceWithSharedUsageFunc(t *testing.T) {
	prevEnv := resolvedEnv
	prevStyle := stylingEnabled
	t.Cleanup(func() {
		resolvedEnv = prevEnv
		stylingEnabled = prevStyle
	})

	var buf bytes.Buffer
	env := ui.Detect(&buf, &buf, ui.WithASCII(true), ui.WithMachineOutput(true))
	resolvedEnv = &env

	long := strings.TrimSpace(agentsTriggersRotateSecretHelpMD)
	short := "Rotate a webhook trigger's secret"
	// Fence-free marker: renderAgentsHelpLong rewrites ``` blocks, so do not
	// count the raw Long string.
	marker := "Issue a new webhook secret (shown once). Webhook triggers only."
	cmd := &cobra.Command{
		Use:   "rotate-secret <trigger-id>",
		Short: short,
		Long:  long,
		Run:   func(*cobra.Command, []string) {},
	}
	cmd.Flags().Int("grace-period", 0, "Seconds the old secret keeps verifying")
	cmd.SetOut(&buf)
	cmd.SetErr(&buf)
	// Same stacking as installHelpRenderer: UsageFunc prints the full help.
	cmd.SetUsageFunc(func(c *cobra.Command) error {
		return renderStyledHelp(c, c.OutOrStderr(), env, true)
	})

	agentsStyledHelpFunc(cmd, nil)
	out := buf.String()

	assert.Equal(t, 1, strings.Count(out, marker), "Long must appear once; got:\n%s", out)
	assert.Equal(t, 1, strings.Count(out, "USAGE"), "USAGE must appear once; got:\n%s", out)
	assert.Contains(t, out, "--grace-period")
	usageIdx := strings.Index(out, "USAGE")
	require.Greater(t, usageIdx, -1)
	beforeUsage := out[:usageIdx]
	assert.Contains(t, beforeUsage, short, "non-TTY help must keep the Short summary")
	assert.Equal(t, 1, strings.Count(beforeUsage, short))
	assert.True(t, strings.HasSuffix(beforeUsage, "\n\n"), "need a blank line between description and USAGE; got:\n%q", beforeUsage)
	// Regression: pre-fix path reprinted Short via writeHelpHeader after Long.
	markerIdx := strings.Index(out, marker)
	require.Greater(t, markerIdx, -1)
	assert.NotContains(t, out[markerIdx+len(marker):usageIdx], short)
}

func TestRenderHelpCodeBlockStyled(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = true
	defer func() { stylingEnabled = prev }()

	out := renderHelpCodeBlock("doctl agents run --harness opencode", true)
	assert.Contains(t, out, "doctl agents run")
	assert.Contains(t, out, "╭", "code block should use a rounded border")
	assert.NotContains(t, out, "```")
	assert.NotContains(t, out, "                          ", "should not have glamour margin padding")
}

func TestRenderHelpCodeBlockPlain(t *testing.T) {
	out := renderHelpCodeBlock("harness: opencode", false)
	assert.Contains(t, out, "  harness: opencode")
	assert.NotContains(t, out, "```")
	assert.NotContains(t, out, "\x1b[")
}

func TestAgentsRootHelpHasNoStylingMeta(t *testing.T) {
	assert.Contains(t, agentsRootHelpMD, agentCLI+" launch")
	assert.Contains(t, agentsRootHelpMD, agentCLI+" create")
	assert.Contains(t, agentsRootHelpMD, "Managed Agents Runtime Services (M.A.R.S)")
	assert.Contains(t, agentsRootHelpMD, "public preview")
	assert.Contains(t, agentsRootHelpMD, agentPublicPreviewTermsURL)
	assert.Contains(t, agentsRootHelpMD, "open-harness-runtime")
	assert.Contains(t, agentsRootHelpMD, "start")
	assert.Contains(t, agentsRootHelpMD, "run")
	assert.Contains(t, agentsRootHelpMD, "both still work")
	assert.Contains(t, agentsRootHelpMD, "attach")
	assert.NotContains(t, agentsRootHelpMD, "What's new")
	assert.NotContains(t, agentsRootHelpMD, "whats new")
	assert.NotContains(t, agentsRootHelpMD, "singular")
	assert.NotContains(t, agentsRootHelpMD, "alias")
	assert.NotContains(t, agentsRootHelpMD, "Launch and manage")
}

func TestPrintAgentPublicPreviewTermsNotice(t *testing.T) {
	var buf strings.Builder
	printAgentPublicPreviewTermsNotice(&buf)
	got := buf.String()
	assert.Contains(t, got, "Public preview")
	assert.Contains(t, got, "Public Preview Terms:")
	assert.Contains(t, got, agentPublicPreviewTermsURL)
}

func TestMaybePrintAgentPublicPreviewTermsNoticeFirstSessionOnly(t *testing.T) {
	prevUUID := agentPublicPreviewAccountUUID
	prevSessions := agentPublicPreviewHasExistingSessions
	t.Cleanup(func() {
		agentPublicPreviewAccountUUID = prevUUID
		agentPublicPreviewHasExistingSessions = prevSessions
		viper.Set(agentPublicPreviewTermsSeenKey, nil)
		viper.Set("context", "")
	})
	withStubConfigFile(t, "")
	agentPublicPreviewAccountUUID = func(*CmdConfig) string { return "acct-uuid-123" }
	viper.Set(agentPublicPreviewTermsSeenKey, nil)

	cfg := &CmdConfig{}

	t.Run("shows when no sessions yet", func(t *testing.T) {
		viper.Set(agentPublicPreviewTermsSeenKey, nil)
		agentPublicPreviewHasExistingSessions = func(*CmdConfig) (bool, bool) { return false, true }

		var buf strings.Builder
		cfg.Out = &buf
		maybePrintAgentPublicPreviewTermsNotice(cfg)
		assert.Contains(t, buf.String(), agentPublicPreviewTermsURL)
		assert.True(t, hasSeenAgentPublicPreviewTerms("user:acct-uuid-123"))
	})

	t.Run("skips when sessions already exist and marks seen", func(t *testing.T) {
		viper.Set(agentPublicPreviewTermsSeenKey, nil)
		agentPublicPreviewHasExistingSessions = func(*CmdConfig) (bool, bool) { return true, true }

		var buf strings.Builder
		cfg.Out = &buf
		maybePrintAgentPublicPreviewTermsNotice(cfg)
		assert.Empty(t, buf.String())
		assert.True(t, hasSeenAgentPublicPreviewTerms("user:acct-uuid-123"))
	})

	t.Run("does not show again after local seen flag", func(t *testing.T) {
		viper.Set(agentPublicPreviewTermsSeenKey, []string{"user:acct-uuid-123"})
		agentPublicPreviewHasExistingSessions = func(*CmdConfig) (bool, bool) {
			t.Fatal("should not list sessions when already marked seen")
			return false, false
		}

		var buf strings.Builder
		cfg.Out = &buf
		maybePrintAgentPublicPreviewTermsNotice(cfg)
		assert.Empty(t, buf.String())
	})

	t.Run("list failure falls back to show once", func(t *testing.T) {
		viper.Set(agentPublicPreviewTermsSeenKey, nil)
		agentPublicPreviewHasExistingSessions = func(*CmdConfig) (bool, bool) { return false, false }

		var first strings.Builder
		cfg.Out = &first
		maybePrintAgentPublicPreviewTermsNotice(cfg)
		assert.Contains(t, first.String(), agentPublicPreviewTermsURL)

		var second strings.Builder
		cfg.Out = &second
		maybePrintAgentPublicPreviewTermsNotice(cfg)
		assert.Empty(t, second.String())
	})
}

func TestAgentPublicPreviewTermsUserKeyFallsBackToContext(t *testing.T) {
	prevUUID := agentPublicPreviewAccountUUID
	t.Cleanup(func() {
		agentPublicPreviewAccountUUID = prevUUID
		viper.Set("context", "")
	})
	agentPublicPreviewAccountUUID = func(*CmdConfig) string { return "" }
	viper.Set("context", "work")
	assert.Equal(t, "context:work", agentPublicPreviewTermsUserKey(&CmdConfig{}))
}

// Recording that the terms were seen runs inside agents create and launch,
// where viper also holds DIGITALOCEAN_ACCESS_TOKEN and every flag on the
// command line. Only the seen flag may reach the file (MARSOHS-1671).
func TestMarkAgentPublicPreviewTermsSeenPersistsOnlyTheSeenFlag(t *testing.T) {
	stub := withStubConfigFile(t, `access-token: saved-token
context: default
`)
	t.Cleanup(func() {
		viper.Set("agents.create.spec", "")
		viper.Set(agentPublicPreviewTermsSeenKey, nil)
	})

	defer withStubConfig(t, map[string]any{doctl.ArgAccessToken: "ambient-token"})()
	viper.Set("agents.create.spec", "simple.yaml")
	viper.Set(agentPublicPreviewTermsSeenKey, nil)

	markAgentPublicPreviewTermsSeen("user:acct")

	written := stub.settings(t)
	assert.Equal(t, []any{"user:acct"}, written[agentPublicPreviewTermsSeenKey])
	assert.Equal(t, "saved-token", written[doctl.ArgAccessToken])
	assert.NotContains(t, stub.String(), "ambient-token")
	assert.NotContains(t, written, "agents")
}

func TestAgentsCreateHelpDocumentsFlatName(t *testing.T) {
	assert.Contains(t, agentsCreateHelpMD, "name: my-session")
	assert.Contains(t, agentsCreateHelpMD, "harness: opencode")
	assert.Contains(t, agentsCreateHelpMD, "--name")
}

// The three new flags are the ones a reader cannot guess at, so each has to be
// discoverable from create's own help rather than only the flag listing.
func TestAgentsCreateHelpDocumentsNewFlags(t *testing.T) {
	for _, want := range []string{"--from-config", "--secret", "--dry-run", "--on-hitl"} {
		assert.Contains(t, agentsCreateHelpMD, want)
	}
	assert.Contains(t, agentsCreateHelpMD, "redacted", "--dry-run's secret handling must be stated")
	assert.Contains(t, agentsCreateHelpMD, "NAME=@path", "the @file form is the one worth reaching for in CI")
	assert.Contains(t, agentsCreateHelpMD, "--prompt", "json mode must document that --prompt is still delivered")
	assert.Contains(t, agentsCreateHelpMD, "Agent Config", "implicit configs from create --spec must be named")
}

// launch's positional argument is the only inference in the command surface, so
// the rule behind it belongs in the help, not just in the code.
func TestAgentsLaunchHelpDocumentsBothModes(t *testing.T) {
	assert.Contains(t, agentsLaunchHelpMD, "readable file")
	assert.Contains(t, agentsLaunchHelpMD, "paused session is resumed")
	assert.Contains(t, agentsLaunchHelpMD, agentCLI+" launch my-session")
	assert.Contains(t, agentsLaunchHelpMD, "--from-config")
	assert.Contains(t, agentsLaunchHelpMD, "attach", "the alias should be named for muscle memory")
}

func TestAgentsStartProxyHelpExplainsBridge(t *testing.T) {
	assert.Contains(t, agentsStartProxyHelpMD, "WebSocket")
	assert.Contains(t, agentsStartProxyHelpMD, "codex --remote")
	assert.Contains(t, agentsStartProxyHelpMD, "opencode attach")
	assert.Contains(t, agentsStartProxyHelpMD, "OPENCODE_SERVER_PASSWORD")
	assert.Contains(t, agentsStartProxyHelpMD, "$env:OPENCODE_SERVER_PASSWORD")
	assert.NotContains(t, agentsStartProxyHelpMD, "opencode attach http://127.0.0.1:1144 --password",
		"password must not be suggested on argv")
	assert.Contains(t, agentsStartProxyHelpMD, opencode.TestedVersion,
		"the help must state which opencode version the bridge was tested against")
	assert.Contains(t, agentsStartProxyHelpMD, "launch")
	assert.NotContains(t, agentsStartProxyHelpMD, "What's new")
}

func TestStartProxyCardBodyPrintsBarePassword(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })

	pass := "El04abcXYZ-_0123456789ABCDEFGHij"
	connect := "opencode attach http://127.0.0.1:1144"
	body := startProxyCardBody("my-session", "http://127.0.0.1:1144", connect, pass)

	assert.Contains(t, body, "Password "+pass+"\n")
	assert.NotContains(t, body, `"`+pass+`"`)
	assert.Contains(t, body, connect)
	assert.NotContains(t, body, "--password")
}

func TestHighlightInlineCode(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = true
	defer func() { stylingEnabled = prev }()

	out := highlightInlineCode("Use `--harness` with `opencode`.")
	assert.Contains(t, out, "--harness")
	assert.Contains(t, out, "opencode")
	assert.NotContains(t, out, "`")
}

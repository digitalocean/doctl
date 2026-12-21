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

// The `doctl harness-runtime` command (aliases: hr, agent, agents, ohr) wraps the
// godo HostedAgents service for Managed Agents Runtime Services (M.A.R.S).
// Wire types and the SSE iterator live in godo; this file handles CLI plumbing,
// argument parsing, and human-readable rendering of streamed events.
package commands

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/glamour/ansi"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"
	xansi "github.com/charmbracelet/x/ansi"
	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/charm"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/internal/agentproxy"
	"github.com/digitalocean/doctl/internal/agentproxy/codex"
	"github.com/digitalocean/doctl/internal/agentproxy/opencode"
	"github.com/digitalocean/godo"
	"github.com/muesli/termenv"
	"github.com/pkg/browser"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	"golang.org/x/term"
	yaml "gopkg.in/yaml.v2"
)

// stylingEnabled gates ANSI color and markdown rendering. It is flipped on by
// the interactive entrypoints (attach/logs) when stdout is a real terminal and
// NO_COLOR is unset; it stays false in unit tests and piped output so their
// results are plain and deterministic.
var stylingEnabled bool

// Agent chat palette, sourced from doctl's shared color scheme.
var (
	colSuccess   = charm.Colors.Success
	colError     = charm.Colors.Error
	colWarning   = charm.Colors.Warning
	colHighlight = charm.Colors.Highlight
	colMuted     = charm.Colors.Muted
)

// detectStyling reports whether ANSI styling should be emitted for the current
// process: stdout is a terminal and NO_COLOR is unset.
func detectStyling() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	return term.IsTerminal(int(os.Stdout.Fd()))
}

// colorize applies a foreground color when styling is enabled, else returns s.
func colorize(s string, c lipgloss.Color) string {
	if !stylingEnabled {
		return s
	}
	return lipgloss.NewStyle().Foreground(c).Render(s)
}

// boldColor applies a bold foreground color when styling is enabled.
func boldColor(s string, c lipgloss.Color) string {
	if !stylingEnabled {
		return s
	}
	return lipgloss.NewStyle().Foreground(c).Bold(true).Render(s)
}

// italicMuted renders text dim and italic when styling is enabled, used for
// the model's reasoning/"thinking" content so it reads as distinct from its
// final answer.
func italicMuted(s string) string {
	if !stylingEnabled {
		return s
	}
	return lipgloss.NewStyle().Foreground(colMuted).Italic(true).Render(s)
}

// renderMarkdown turns a markdown document into styled terminal text, with no
// blank first/last line and no trailing line padding — callers own the spacing
// around the block. With styling disabled (pipes, CI, unit tests) it returns
// the text unchanged so scripts keep clean, greppable output.
func renderMarkdown(text string) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	if !stylingEnabled {
		return text
	}
	r, err := glamour.NewTermRenderer(
		glamour.WithStyles(agentMarkdownStyle()),
		glamour.WithColorProfile(termenv.TrueColor),
		glamour.WithWordWrap(mdWrapWidth()),
		// Keep line breaks the agent emits. Without this, Markdown collapses
		// single newlines into spaces, so code the agent writes without a
		// well-formed fence (e.g. a ```lang tag mid-sentence) gets flattened
		// onto one line and becomes unreadable.
		glamour.WithPreservedNewLines(),
	)
	if err != nil {
		return text
	}
	out, err := r.Render(holdIntraWordHyphens(normalizeCodeFences(text)))
	if err != nil {
		return text
	}
	out = strings.ReplaceAll(out, string(heldHyphen), "-")
	return trimLinePadding(strings.Trim(out, "\n"))
}

// heldHyphen stands in for a hyphen inside a word while glamour wraps. It is
// one column wide like "-", but is not one of reflow's wrap breakpoints.
const heldHyphen = '\u2011' // non-breaking hyphen

// holdIntraWordHyphens swaps each hyphen between two letters or digits
// ("wind-powered") for heldHyphen; renderMarkdown swaps them back.
//
// reflow's wordwrap, which glamour wraps paragraphs with, breaks at "-" but
// writes the hyphen without counting it toward the line's length. Each one
// lets the line run a column past the limit, and glamour's own padding then
// cuts the overflowing word onto a line of its own: "...devices appeared"
// followed by a lone "in". Without the breakpoint the counts stay right.
//
// Fenced code is left alone: its hyphens are not wrapped, and chroma
// highlights the real characters.
func holdIntraWordHyphens(md string) string {
	if !strings.Contains(md, "-") {
		return md
	}
	lines := strings.SplitAfter(md, "\n")
	fence := ""
	for i, line := range lines {
		trimmed := strings.TrimLeft(line, " ")
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		rs := []rune(line)
		for j := 1; j+1 < len(rs); j++ {
			if rs[j] == '-' && isWordRune(rs[j-1]) && isWordRune(rs[j+1]) {
				rs[j] = heldHyphen
			}
		}
		lines[i] = string(rs)
	}
	return strings.Join(lines, "")
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// agentMarkdownStyle is glamour's dark style with the inline-code padding
// dropped. Stock "dark" gives `code` spans a literal leading and trailing
// space so the highlighted chip has breathing room, but they are real
// characters: with the color stripped — copy/paste, redirected output, a
// screen reader — prose reads "set up in  /workspace , and".
func agentMarkdownStyle() ansi.StyleConfig {
	s := styles.DarkStyleConfig
	s.Code.Prefix = ""
	s.Code.Suffix = ""
	return s
}

// trimLinePadding drops the spaces glamour pads each wrapped line out to the
// wrap column with. They are invisible on screen but real in the byte stream —
// glamour wraps each one in its own SGR pair, so a two-line answer carries
// hundreds of bytes of blanks that resurface on copy/paste and in redirected
// output. Escape sequences are preserved, so a line still ends in whatever
// color state glamour intended.
//
// A padding run that turns on a background color is left alone: that fill is
// what squares off a code block, and trimming it would leave a ragged edge.
func trimLinePadding(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		loc := padTailRE.FindStringIndex(line)
		if loc == nil || !strings.Contains(line[loc[0]:], " ") {
			continue
		}
		var b strings.Builder
		b.WriteString(line[:loc[0]])
		// Glamour wraps each padding space in its own SGR pair, so the state
		// governing a space run can change within the tail; fold the escapes
		// as they are copied across.
		bg := backgroundOpen(line[:loc[0]])
		for rest := line[loc[0]:]; rest != ""; {
			if m := sgrRE.FindStringIndex(rest); m != nil && m[0] == 0 {
				bg = applySGR(bg, rest[:m[1]])
				b.WriteString(rest[:m[1]])
				rest = rest[m[1]:]
				continue
			}
			spaces := 0
			for spaces < len(rest) && rest[spaces] == ' ' {
				spaces++
			}
			if bg {
				b.WriteString(rest[:spaces])
			}
			rest = rest[spaces:]
		}
		lines[i] = b.String()
	}
	return strings.Join(lines, "\n")
}

// backgroundOpen folds every SGR sequence in s to report whether a background
// color is still turned on at the end of it.
func backgroundOpen(s string) bool {
	open := false
	for _, esc := range sgrRE.FindAllString(s, -1) {
		open = applySGR(open, esc)
	}
	return open
}

// applySGR advances a "background color is on" flag across one SGR sequence.
// 0 (reset), 49 (default background), and a bare ESC[m clear it; 40-47,
// 100-107, and 48;… turn it on. The extended 38;… and 48;… payloads are
// skipped so a color component can't be misread as its own attribute.
func applySGR(open bool, esc string) bool {
	m := sgrRE.FindStringSubmatch(esc)
	if m == nil {
		return open
	}
	if m[1] == "" {
		return false
	}
	params := strings.Split(m[1], ";")
	for i := 0; i < len(params); i++ {
		n, err := strconv.Atoi(params[i])
		if err != nil {
			continue
		}
		switch {
		case n == 0 || n == 49:
			open = false
		case n == 38 || n == 48:
			open = open || n == 48
			if i+1 < len(params) {
				switch params[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				}
			}
		case (n >= 40 && n <= 47) || (n >= 100 && n <= 107):
			open = true
		}
	}
	return open
}

var (
	sgrRE = regexp.MustCompile(`\x1b\[([0-9;]*)m`)
	// padTailRE matches a line's trailing run of spaces and SGR sequences —
	// the wrap padding plus whatever color state glamour closed the line with.
	padTailRE = regexp.MustCompile(`(?:\x1b\[[0-9;]*m| )+$`)
)

// normalizeCodeFences rewrites the agent's Markdown so every ``` code-fence
// marker starts on its own line, and any opening fence with an info string
// (```python) is closed by a bare ``` before end-of-message.
//
// Streamed agent output routinely glues an opening fence to the end of a
// sentence ("...straightforward.```python") and/or never emits a closing
// fence. Either mistake stops the Markdown parser from recognizing the code
// block, so the code renders as flowed plain text with its indentation
// collapsed. Detaching the fences (and balancing an odd one) lets the renderer
// syntax-highlight the block and preserve indentation verbatim.
func normalizeCodeFences(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 16)
	atLineStart := true
	fences := 0
	i := 0
	for i < len(s) {
		if strings.HasPrefix(s[i:], "```") {
			if !atLineStart {
				b.WriteByte('\n')
			}
			b.WriteString("```")
			i += 3
			fences++
			// Copy the rest of the fence line (the info string, e.g. "python")
			// verbatim; the code body starts on the following line.
			for i < len(s) && s[i] != '\n' {
				b.WriteByte(s[i])
				i++
			}
			atLineStart = false
			continue
		}
		c := s[i]
		b.WriteByte(c)
		atLineStart = c == '\n'
		i++
	}
	// An odd fence count means a block was opened but never closed; add the
	// missing closing fence so the parser renders it as code rather than
	// swallowing the rest of the message.
	if fences%2 == 1 {
		if !atLineStart {
			b.WriteByte('\n')
		}
		b.WriteString("```\n")
	}
	return b.String()
}

// mdWrapWidth is the word-wrap column for markdown, clamped to a readable range.
func mdWrapWidth() int {
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w >= 40 {
		if w > 100 {
			return 100
		}
		return w
	}
	return 80
}

// msgAccumulator collects final-answer token deltas. On a real attach display
// (streamReplacer) tokens echo live so the reply is readable while streaming;
// flush then replaces that draft with a markdown-rendered block. On pipes and
// in tests (plain writers) it only buffers, and flush renders once.
type msgAccumulator struct {
	buf      strings.Builder
	tail     string // last previewTailMaxRunes for bounded previews
	streamed bool   // true after a live echo; flush replaces instead of appending
}

// previewTailMaxRunes caps how much recent text msgAccumulator keeps around
// for the live spinner preview — comfortably more than thinkingPreviewLabel
// ends up showing, so trimming there never runs out of material.
const previewTailMaxRunes = 200

func (m *msgAccumulator) add(s string) {
	m.buf.WriteString(s)
	m.tail = trimTailRunes(m.tail+s, previewTailMaxRunes)
}

// streamLive buffers s and, when out can later replace the draft with
// markdown, echoes it immediately. Returns whether it echoed live.
func (m *msgAccumulator) streamLive(out io.Writer, s string) bool {
	if s == "" {
		return false
	}
	m.add(s)
	if _, ok := out.(streamReplacer); ok && stylingEnabled {
		if d, ok := out.(draftStreamer); ok {
			// Not drawn (history replay runs before raw mode): flush prints
			// the render once instead of appending it under a raw copy.
			if !d.streamDraft(s) {
				return false
			}
		} else {
			fmt.Fprint(out, s)
		}
		m.streamed = true
		return true
	}
	return false
}

// draftStreamer takes a reply's live tokens as a draft it can later replace
// exactly: *promptDisplay counts the rows it draws for them. A plain Write
// cannot tell a token from an event line, and a chunk such as ".\n\n" read as
// an event got a separator newline the draft's text never had — so the
// replacement erased too few rows and the raw draft stayed above it.
// streamDraft reports whether it drew s; a display that cannot rewrite its
// output yet (not in raw mode) draws nothing.
type draftStreamer interface {
	streamDraft(s string) bool
}

// previewTail returns the most recently streamed text, for a live "thinking"
// preview while the message is still being buffered.
func (m *msgAccumulator) previewTail() string { return m.tail }

// flush writes the buffered message. If tokens were echoed live on a
// streamReplacer, the draft is erased and replaced with the markdown render;
// otherwise the render is printed fresh (pipes, logs, unit tests).
func (m *msgAccumulator) flush(out io.Writer) {
	m.tail = ""
	if m.buf.Len() == 0 {
		m.streamed = false
		return
	}
	text := m.buf.String()
	m.buf.Reset()
	streamed := m.streamed
	m.streamed = false

	rendered := renderMarkdown(text)
	if rendered == "" {
		// Whitespace-only buffer: there is nothing to show, and emitting the
		// newlines below would spend blank lines on it. A live draft of it is
		// still erased, which also ends the draft on the display.
		if d, ok := out.(draftStreamer); ok && streamed {
			if r, ok := d.(streamReplacer); ok {
				r.replaceStreamed(text, "")
			}
		}
		return
	}
	if !strings.HasSuffix(rendered, "\n") {
		rendered += "\n"
	}

	if streamed {
		if r, ok := out.(streamReplacer); ok {
			r.replaceStreamed(text, rendered)
			return
		}
		// Draft already printed and we can't rewrite it — just seal the line.
		if !strings.HasSuffix(text, "\n") {
			fmt.Fprintln(out)
		}
		return
	}

	// renderMarkdown returns a styled block with no blank edges, so own the
	// spacing here: one blank line separating the answer from the event line
	// above it. Every event line prints its own leading newline, which supplies
	// the blank line below. Plain mode stays byte-clean for pipes and scripts.
	if stylingEnabled {
		rendered = "\n" + rendered
	}
	fmt.Fprint(out, rendered)
}

// streamReplacer can erase a previously echoed raw answer draft and write the
// markdown-rendered final answer in its place. *promptDisplay implements this
// for interactive attach; plain writers (pipes, tests) do not.
type streamReplacer interface {
	replaceStreamed(raw, replacement string)
}

// trimTailRunes keeps only the last n runes of s, respecting UTF-8
// boundaries (a plain byte slice would risk cutting a multi-byte rune).
func trimTailRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// reasoningStreamer prints model reasoning/"thinking" content live, styled
// distinctly (dim italic) from the final answer, as it arrives — unlike
// msgAccumulator, it never buffers for a later markdown render. Reasoning is
// plain prose and the point is to show it as it streams in, not after the
// fact. Shared by the SPI drainStream loop (run.token_delta with
// is_reasoning=true) and the OpenAI sandbox attach renderer (its own
// reasoning delta/item events).
type reasoningStreamer struct {
	out      io.Writer
	thinking *thinkingState
	active   bool
}

// stream writes a reasoning chunk, printing a leading label the first time a
// block starts and pausing the thinking spinner while the block is live.
func (r *reasoningStreamer) stream(text string) {
	if text == "" {
		return
	}
	if !r.active {
		if r.thinking != nil {
			r.thinking.stop()
		}
		fmt.Fprint(r.out, italicMuted("reasoning  "))
		r.active = true
	}
	fmt.Fprint(r.out, italicMuted(text))
}

// end closes out a streamed reasoning block, if one is open, and resumes the
// thinking spinner for whatever comes next in the turn.
func (r *reasoningStreamer) end() {
	r.endWithLabel("")
}

// endNoResume closes the reasoning block without restarting the spinner
// (used when the final answer is about to stream live onto the display).
func (r *reasoningStreamer) endNoResume() {
	if !r.active {
		return
	}
	fmt.Fprintln(r.out)
	r.active = false
}

// endWithLabel is like end, but seeds the resumed spinner's label
// immediately — see thinkingState.startWithLabel. Callers that already know
// the next preview (the final answer's first chunk, right as a reasoning
// block closes) should use this instead of end()+setLabel so the spinner
// never visibly reverts to the generic caption in between.
func (r *reasoningStreamer) endWithLabel(label string) {
	if !r.active {
		return
	}
	fmt.Fprintln(r.out)
	r.active = false
	if r.thinking != nil {
		r.thinking.startWithLabel(label)
	}
}

// Agents creates the `doctl harness-runtime` command tree. `hr` is the short
// form of the current name, in the same shape as `lb` for load-balancer and
// `kb` for knowledge-base; agent, agents and ohr are kept for scripts written
// against the earlier names.
func Agents() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     agentCmdName,
			Aliases: []string{"hr", "agent", "agents", "ohr"},
			Short:   "Managed Agents Runtime Services (M.A.R.S)",
			Long:    agentsRootHelpMD,
			GroupID: hostedAgentsGroup,
		},
	}

	// Persistent, so every subcommand accepts it either side of the subcommand
	// name. See agents_region.go for what it selects.
	addAgentRegionFlag(cmd)

	// start/run are kept as aliases so scripts written against earlier betas
	// (and the partner guide that still says start) keep working; create is
	// the canonical verb.
	cmdCreate := CmdBuilder(cmd, RunAgentsCreate, "create [<manifest>]",
		"Create a session without attaching",
		agentsCreateHelpMD,
		Writer, agentsNS(aliasOpt("deploy", "start", "run"),
			displayerType(&displayers.HostedAgentSession{}))...)
	addAgentCreationFlags(cmdCreate)
	AddBoolFlag(cmdCreate, doctl.ArgAgentDryRun, "", false, "Print the fully-resolved manifest (secrets redacted) and exit without creating anything")
	AddStringFlag(cmdCreate, doctl.ArgAgentOnHITL, "", "", "Stay attached headlessly and resolve every approval request this way (approve|reject|defer), until the run finishes. For unattended automation; no TUI, no keyboard input.")
	markAgentCreationSourcesExclusive(cmdCreate)
	cmdCreate.Example = agentCLI + ` create; ` + agentCLI + ` create agent-spec.yaml --name my-session; ` + agentCLI + ` create --harness claude-code --gh-repo owner/repo --prompt "Review the README"; ` + agentCLI + ` create --harness openhands --model anthropic-claude-4.5-sonnet; ` + agentCLI + ` create --from-config my-config --name my-session; ` + agentCLI + ` create --from-config my-config --name my-session --workspace 018f6f2a-3c1e-7b6a-9d4e-5a7b8c9d0e1f; ` + agentCLI + ` create --harness opencode --dry-run`

	cmdValidate := CmdBuilder(cmd, RunAgentsValidate, "validate [<manifest>]",
		"Validate an agent manifest",
		agentsValidateHelpMD,
		Writer, agentsNS()...)
	AddStringFlag(cmdValidate, doctl.ArgAgentSpec, "f", "", `Path to an agent manifest in YAML or JSON (flat or legacy envelope), equivalently given as a positional argument or --file. Defaults to ./agents.yaml when present. Set to "-" to read from stdin.`)
	AddBoolFlag(cmdValidate, doctl.ArgAgentStrict, "", false, agentStrictFlagDesc)
	AddBoolFlag(cmdValidate, doctl.ArgAgentAllowUnknownFields, "", false, agentAllowUnknownFlagDesc)
	acceptFileAliasFor(cmdValidate)
	cmdValidate.Example = agentCLI + ` validate; ` + agentCLI + ` validate agent.yaml`

	// `attach` is an alias, not its own command: it and `launch <session>` were
	// the same operation described two ways, which is exactly the confusion
	// this split is meant to remove.
	cmdLaunch := CmdBuilder(cmd, RunAgentsLaunch, "launch [<session>|<manifest>]",
		"Open a session, creating it first if needed",
		agentsLaunchHelpMD,
		Writer, agentsNS(aliasOpt("up", "chat", "attach"))...)
	addAgentCreationFlags(cmdLaunch)
	// Registered but hidden so passing a create-only flag here produces a
	// pointer to `create` instead of cobra's bare "unknown flag".
	AddBoolFlag(cmdLaunch, doctl.ArgAgentDryRun, "", false, "Create-only; use "+agentCLI+" create --dry-run")
	AddStringFlag(cmdLaunch, doctl.ArgAgentOnHITL, "", "", "Create-only; use "+agentCLI+" create --on-hitl")
	cmdLaunch.Flags().MarkHidden(doctl.ArgAgentDryRun)
	cmdLaunch.Flags().MarkHidden(doctl.ArgAgentOnHITL)
	markAgentCreationSourcesExclusive(cmdLaunch)
	cmdLaunch.Example = agentCLI + ` launch my-session; ` + agentCLI + ` launch; ` + agentCLI + ` launch agent-spec.yaml; ` + agentCLI + ` launch --harness opencode --gh-repo owner/repo --prompt "Review the README"; ` + agentCLI + ` launch --from-config my-config --name my-session --workspace 018f6f2a-3c1e-7b6a-9d4e-5a7b8c9d0e1f`

	cmdStartProxy := CmdBuilder(cmd, RunAgentsStartProxy, "start-proxy",
		"Bridge the Codex CLI to a hosted session",
		agentsStartProxyHelpMD,
		Writer, agentsNS()...)
	AddStringFlag(cmdStartProxy, doctl.ArgAgentProxyType, "", "codex", "Coding-agent protocol to bridge (codex, opencode)")
	AddStringFlag(cmdStartProxy, doctl.ArgAgentProxySession, "", "", "Session ID or name to bridge to", requiredOpt())
	AddIntFlag(cmdStartProxy, doctl.ArgAgentProxyPort, "", 1144, "Local port to listen on")
	AddBoolFlag(cmdStartProxy, doctl.ArgAgentProxyReplay, "", false, "Replay the session's event history into the first thread on connect")
	cmdStartProxy.Example = agentCLI + ` start-proxy --type codex --session my-session --port 1144; ` + agentCLI + ` start-proxy --type opencode --session my-session`

	cmdList := CmdBuilder(cmd, RunAgentsList, "list",
		"List your sessions",
		agentsListHelpMD,
		Writer, agentsNS(aliasOpt("ls"),
			displayerType(&displayers.HostedAgentSession{}))...)
	AddIntFlag(cmdList, doctl.ArgAgentPageSize, "", 0, "Maximum number of sessions to return per page")
	AddStringFlag(cmdList, doctl.ArgAgentPageToken, "", "", "Pagination cursor from a previous list response")
	AddStringFlag(cmdList, doctl.ArgAgentStatus, "", "", "Filter by session status (e.g. SESSION_STATUS_READY, SESSION_STATUS_DESTROYED)")
	AddStringFlag(cmdList, doctl.ArgAgentName, "", "", "Filter by session name")
	AddStringFlag(cmdList, doctl.ArgAgentParentSessionID, "", "", "Filter to forked children of this parent session ID or name")
	AddStringFlag(cmdList, doctl.ArgAgentPausedBy, "", "", "Filter to paused sessions with this pause reason: zero-balance (paused by the prepayment gate), idle, or manual. Implies --status SESSION_STATUS_PAUSED. The API has no pause-reason filter, so this is applied to each returned page: a page can come back empty while later pages still hold matches.")
	cmdList.Example = agentCLI + ` list --page-size 10 --status SESSION_STATUS_READY; ` + agentCLI + ` list --name demo-agent; ` + agentCLI + ` list --parent-session-id sess_abc123; ` + agentCLI + ` list --paused-by zero-balance`

	CmdBuilder(cmd, RunAgentsShow, "show <session>",
		"Show one session",
		agentsShowHelpMD,
		Writer, agentsNS(aliasOpt("get"),
			displayerType(&displayers.HostedAgentSession{}))...)

	cmdLogs := CmdBuilder(cmd, RunAgentsLogs, "logs <session>",
		"Replay the event history for a session",
		agentsLogsHelpMD,
		Writer, agentsNS()...)
	AddBoolFlag(cmdLogs, doctl.ArgAgentPretty, "", false, "Indent each JSON event for reading. Implies -o json.")

	cmdApprove := CmdBuilder(cmd, RunAgentsApprove, "approve <session> <request-id> <approve|reject|defer>",
		"Resolve a pending HITL request out of band",
		agentsApproveHelpMD,
		Writer, agentsNS()...)
	AddStringFlag(cmdApprove, doctl.ArgAgentHITLContent, "", "", `A JSON object answering an MCP form elicitation's requestedSchema (e.g. '{"site_url":"https://acme.atlassian.net"}'). Required when the pending request is a data form, not a plain approval.`)
	cmdApprove.Example = agentCLI + ` approve sess_abc123 req_1 approve; ` + agentCLI + ` approve sess_abc123 req_1 approve --content '{"site_url":"https://acme.atlassian.net"}'`

	cmdRemove := CmdBuilder(cmd, RunAgentsDestroy, "remove <session>",
		"Remove a session",
		agentsRemoveHelpMD,
		Writer, agentsNS(aliasOpt("destroy", "rm"))...)
	cmdRemove.Example = `doctl harness-runtime remove sess_abc123; doctl harness-runtime remove my-session; doctl harness-runtime destroy my-session`

	cmdPause := CmdBuilder(cmd, RunAgentsPause, "pause <session>",
		"Pause a session",
		agentsPauseHelpMD,
		Writer, agentsNS()...)
	cmdPause.Example = `doctl harness-runtime pause sess_abc123`

	cmdCancel := CmdBuilder(cmd, RunAgentsCancel, "cancel <session>",
		"Stop the turn a session's agent is running",
		agentsCancelHelpMD,
		Writer, agentsNS(aliasOpt("stop"),
			displayerType(&displayers.HostedAgentCancel{}))...)
	AddStringFlag(cmdCancel, doctl.ArgAgentCancelRunID, "", "", "Cancel only this turn (the run id prompt or run.started reported); without it, whichever turn is running")
	cmdCancel.Example = `doctl harness-runtime cancel my-session; doctl harness-runtime cancel sess_abc123 --run-id 01a0f0a9-3b32-7694-a1c9-16c3af792b76`

	cmdResume := CmdBuilder(cmd, RunAgentsResume, "resume <session>",
		"Resume a paused session",
		agentsResumeHelpMD,
		Writer, agentsNS()...)
	cmdResume.Example = `doctl harness-runtime resume sess_abc123`

	cmdUpdate := CmdBuilder(cmd, RunAgentsUpdate, "update <session>",
		"Update settings or live config on an existing session",
		agentsUpdateHelpMD,
		Writer, agentsNS(
			displayerType(&displayers.HostedAgentSession{}))...)
	AddBoolFlag(cmdUpdate, doctl.ArgAgentResumeOnTopoff, "", false, agentResumeOnTopoffFlagDesc)
	AddStringFlag(cmdUpdate, doctl.ArgAgentName, "", "", agentRenameFlagDesc)
	AddBoolFlag(cmdUpdate, doctl.ArgAgentKeepWarm, "", false, agentKeepWarmFlagDesc)
	AddStringFlag(cmdUpdate, doctl.ArgAgentSpec, "f", "", `Path to a partial manifest (YAML) holding only the sections to change: tools, env, secrets, egress, permissions, skills. Absent sections are untouched; "tools" is the full replacement list, "env" and "secrets" are full sets (a key left out is removed), "egress" replaces allow_hosts and allow_ips (the VPC cannot change), "permissions" is the full policy (a rule left out is removed, {} removes the policy unless it holds a rule the agent can't change; what can change depends on the agent, see the command help), and "skills" is the full skill list ([] removes every skill; claude-code, codex and opencode only). Equivalently --file. Set to "-" to read from stdin. ${VAR} references are resolved from the local environment. Mutually exclusive with --resume-on-topoff, --name and --keep-warm.`)
	acceptFileAliasFor(cmdUpdate)
	AddIntFlag(cmdUpdate, doctl.ArgAgentWaitTimeout, "", 300, "Maximum seconds to wait for a config update to finish (0 uses the default). Only used with --spec. Ignored with -o json.")
	AddBoolFlag(cmdUpdate, doctl.ArgAgentNoWait, "", false, "With --spec, return once the config update is accepted instead of waiting for it to finish. Implied by -o json.")
	cmdUpdate.MarkFlagsMutuallyExclusive(doctl.ArgAgentSpec, doctl.ArgAgentResumeOnTopoff)
	cmdUpdate.MarkFlagsMutuallyExclusive(doctl.ArgAgentSpec, doctl.ArgAgentName)
	cmdUpdate.MarkFlagsMutuallyExclusive(doctl.ArgAgentSpec, doctl.ArgAgentKeepWarm)
	AddStringFlag(cmdUpdate, doctl.ArgAgentEffort, "", "", agentEffortFlagDesc)
	for _, other := range []string{doctl.ArgAgentSpec, doctl.ArgAgentResumeOnTopoff, doctl.ArgAgentName, doctl.ArgAgentKeepWarm} {
		cmdUpdate.MarkFlagsMutuallyExclusive(doctl.ArgAgentEffort, other)
	}
	cmdUpdate.Example = agentCLI + ` update my-session --resume-on-topoff; ` + agentCLI + ` update sess_abc123 --resume-on-topoff=false; ` + agentCLI + ` update my-session --name my-refactor-session; ` + agentCLI + ` update my-session --keep-warm=false; ` + agentCLI + ` update my-session --effort high; ` + agentCLI + ` update my-session --effort default; ` + agentCLI + ` update my-session --spec tools.yaml; ` + agentCLI + ` update my-session --file - < tools.yaml`

	cmdUpload := CmdBuilder(cmd, RunAgentsUpload, "upload <session>",
		"Upload a file into a session workspace",
		agentsUploadHelpMD,
		Writer, agentsNS(
			displayerType(&displayers.HostedAgentWorkspaceUpload{}))...)
	AddStringFlag(cmdUpload, doctl.ArgAgentWorkspacePath, "", "", "Destination path inside the workspace root (/workspace)", requiredOpt())
	AddStringFlag(cmdUpload, doctl.ArgAgentLocalFile, "", "", "Path to the local file to upload", requiredOpt())
	AddBoolFlag(cmdUpload, doctl.ArgAgentArchive, "", false, "Treat the local file as an uncompressed tar archive to extract at the destination (not .tgz / .tar.gz)")
	cmdUpload.Example = `doctl harness-runtime upload sess_abc123 --local-file ./main.go --workspace-path src/main.go`

	cmdDownload := CmdBuilder(cmd, RunAgentsDownload, "download <session>",
		"Download a file from a session workspace",
		agentsDownloadHelpMD,
		Writer, agentsNS()...)
	AddStringFlag(cmdDownload, doctl.ArgAgentWorkspacePath, "", "", "Source path inside the workspace root (/workspace)", requiredOpt())
	AddStringFlag(cmdDownload, doctl.ArgAgentSaveTo, "", "", "Local file path to write the download to", requiredOpt())
	AddBoolFlag(cmdDownload, doctl.ArgAgentArchive, "", false, "Tar-stream the directory at the source path")
	// upload names the local path --local-file; accept the same word here.
	acceptFlagAlias(cmdDownload, doctl.ArgAgentLocalFile, doctl.ArgAgentSaveTo)
	cmdDownload.Example = `doctl harness-runtime download sess_abc123 --workspace-path src/main.go --save-to ./main.go`

	cmdExec := CmdBuilder(cmd, RunAgentsExec, "exec <session> -- <command> [args...]",
		"Run a command in a session's sandbox",
		agentsExecHelpMD,
		Writer, agentsNS(
			displayerType(&displayers.HostedAgentSandboxExec{}))...)
	AddStringFlag(cmdExec, doctl.ArgAgentExecWorkdir, "", "", "Absolute guest directory to run in (defaults to the workspace root)")
	AddIntFlag(cmdExec, doctl.ArgAgentExecTimeout, "", 0, "Maximum seconds the command may run (0 uses the server default)")
	cmdExec.Example = `doctl harness-runtime exec sess_abc123 -- ls -la; doctl harness-runtime exec my-session --workdir /workspace/src -- go test ./...; doctl harness-runtime exec my-session --timeout 30 -- make build`

	cmdPrompt := CmdBuilder(cmd, RunAgentsPrompt, "prompt <session> <prompt>...",
		"Send one prompt to a session and print the answer",
		agentsPromptHelpMD,
		Writer, agentsNS(aliasOpt("ask"),
			displayerType(&displayers.HostedAgentPrompt{}))...)
	AddStringFlag(cmdPrompt, doctl.ArgAgentOnHITL, "", "", "Resolve every approval request this way (approve|reject|defer). Without it, an approval request stops the command, since nothing here can ask a human.")
	AddIntFlag(cmdPrompt, doctl.ArgAgentPromptTimeout, "", 0, "Maximum seconds for waking the session, sending the prompt and waiting for the run to finish, exiting 124 if it does not (0 waits indefinitely). A timeout does not stop the agent; Ctrl-C does.")
	AddBoolFlag(cmdPrompt, doctl.ArgAgentPromptIncludeReasoning, "", false, "Also print the model's reasoning to stderr, not just its answer")
	AddBoolFlag(cmdPrompt, doctl.ArgAgentPromptQuiet, "q", false, "Suppress progress on stderr; stdout still carries the answer")
	cmdPrompt.Example = agentCLI + ` prompt my-session What is the capital of France?; ` + agentCLI + ` prompt sess_abc123 "Summarize the README" --timeout 300; ` + agentCLI + ` prompt my-session "Fix the failing test" --on-hitl approve; cat task.md | ` + agentCLI + ` prompt my-session -`

	cmdAuth := CmdBuilder(cmd, RunAgentsAuth, "auth <provider>",
		"Connect an external provider (e.g. github) for agent git operations",
		agentsAuthHelpMD,
		Writer, agentsNS()...)
	AddBoolFlag(cmdAuth, doctl.ArgAgentAuthNoBrowser, "", false, "Print the authorization URL instead of opening a browser")
	AddBoolFlag(cmdAuth, doctl.ArgAgentAuthNoWait, "", false, "Print the authorization URL and exit without waiting for authorization to complete")
	cmdAuth.Example = `doctl harness-runtime auth github`

	cmdFork := CmdBuilder(cmd, RunAgentsFork, "fork <session>",
		"Fork a session into independent child sessions",
		agentsForkHelpMD,
		Writer, agentsNS(
			displayerType(&displayers.HostedAgentSession{}))...)
	AddStringFlag(cmdFork, doctl.ArgAgentFromCheckpoint, "", "", "Checkpoint ID to fork from (omit to checkpoint now first)")
	AddIntFlag(cmdFork, doctl.ArgAgentForkCount, "", 1, "Number of child sessions to create (1–4)")
	cmdFork.Example = `doctl harness-runtime fork sess_abc123 --from-checkpoint cp_9f2c1a4b --count 2`

	CmdBuilder(cmd, RunAgentsRollback, "rollback <session> <checkpoint-id>",
		"Roll a session back to a checkpoint in place",
		agentsRollbackHelpMD,
		Writer, agentsNS(
			displayerType(&displayers.HostedAgentSession{}))...)

	cmdPortForward := CmdBuilder(cmd, RunAgentsPortForward, "port-forward <session> [<local-port>:]<remote-port> [...]",
		"Forward local TCP ports into the session's sandbox",
		`Opens a local TCP tunnel to a port inside the session's sandbox, kubectl-style: connect to `+"`"+`localhost:<local-port>`+"`"+` and traffic flows over an authenticated connection to the sandbox port. Nothing inside the sandbox is exposed publicly.

A paused session is resumed automatically before the tunnel opens, same as `+"`"+agentCLI+` launch`+"`"+`. A bare port forwards the same port on both ends; `+"`"+`0:<remote-port>`+"`"+` lets the OS pick a free local port (printed on the ready line). Remote ports must be between 1024 and 65535. The process runs in the foreground; press Ctrl-C to stop.

For an openhands session, forwarding port 8000 serves Agent Canvas at `+"`"+`http://127.0.0.1:<local-port>/canvas`+"`"+`. That port is carried as HTTP: the chat and everything else cross the tunnel as before, and Canvas's Automate tab (`+"`"+`/api/automation`+"`"+`) is answered by doctl itself through the Hosted Agents triggers API, with your token. An automation made in the tab is a trigger bound to the session, the same one `+"`"+agentCLI+` triggers list`+"`"+` and the console show: a scheduled one is a cron trigger, an event one (GitHub or GitLab) is a webhook trigger filtered to the chosen events, and its payload URL and one-time secret are printed here for you to add in the provider. Because that page is served from the sandbox, which the agent can change, creating, enabling, editing (prompt, schedule, events) or running an automation is confirmed here in the terminal first, with the prompt that will run (`+"`"+`--automate=confirm`+"`"+`, the default); `+"`"+`--automate=allow`+"`"+` answers without asking and `+"`"+`--automate=off`+"`"+` does not serve the tab. The tab needs a loopback `+"`"+`--address`+"`"+`; with any other bind the port is tunnelled as is.`,
		Writer)
	AddStringFlag(cmdPortForward, doctl.ArgAgentForwardAddress, "", "127.0.0.1", "Local bind address")
	AddStringFlag(cmdPortForward, doctl.ArgAgentAutomate, "", "confirm", "Agent Canvas's Automate tab (openhands sessions, port 8000): confirm asks here in the terminal before an automation is created, enabled, edited or run; allow answers without asking; off does not serve the tab")
	cmdPortForward.Example = agentCLI + ` port-forward sess_abc123 3000 8080:8000`

	cmdCanvas := CmdBuilder(cmd, RunAgentsCanvas, "canvas <session>",
		"Serve the session's Agent Canvas UI through a local proxy",
		`Serves the session's Agent Canvas UI (openhands template) on a local port and prints the URL to open, `+"`"+`http://127.0.0.1:<port>/canvas`+"`"+`.

The session's public URL only accepts requests that carry your DigitalOcean token in a header, which a browser cannot add by itself. This command listens on localhost, adds the token to every request and WebSocket, and forwards to the public URL. The token never reaches the browser. A paused session is resumed first, same as `+"`"+agentCLI+` launch`+"`"+`.

Where sessions have no public URL yet (the command says so), `+"`"+agentCLI+` port-forward <session> 8000:8000`+"`"+` reaches the same Canvas at `+"`"+`http://127.0.0.1:8000/canvas`+"`"+`. The process runs in the foreground; press Ctrl-C to stop.`,
		Writer)
	AddStringFlag(cmdCanvas, doctl.ArgAgentForwardAddress, "", "127.0.0.1", "Local bind address (loopback only: 127.0.0.1, localhost or ::1)")
	AddIntFlag(cmdCanvas, doctl.ArgAgentCanvasPort, "", 0, "Local port to listen on (0 picks a free port, printed on the ready line)")
	AddBoolFlag(cmdCanvas, doctl.ArgAgentCanvasOpen, "", false, "Open the local Canvas URL in your browser")
	cmdCanvas.Example = agentCLI + ` canvas my-session --open`

	cmdBalance := CmdBuilder(cmd, RunAgentsBalance, "balance",
		"Show your team's prepayment balance, credit, and prepay-flow status",
		agentsBalanceHelpMD,
		Writer, agentsNS(
			displayerType(&displayers.HarnessPrepayBalance{}))...)
	cmdBalance.Example = `doctl harness-runtime balance; doctl harness-runtime balance -o json`

	cmd.AddCommand(AgentCheckpoints())
	cmd.AddCommand(AgentWorkspaces())
	cmd.AddCommand(AgentTriggers())
	cmd.AddCommand(AgentConfigs())
	cmd.AddCommand(AgentConnections())
	cmd.AddCommand(AgentSizes())
	cmd.AddCommand(AgentRegions())
	cmd.AddCommand(AgentTemplates())
	cmd.AddCommand(AgentFiles())
	cmd.AddCommand(AgentMarketplace())

	requireAgentSubcommand(cmd)
	cmd.Command.SetHelpFunc(agentsStyledHelpFunc)

	return cmd
}

// agentSecretFlagDesc is shared by every command that injects tenant secrets
// into a manifest, so the grammar is documented identically everywhere.
const agentSecretFlagDesc = "Tenant secret as NAME=VALUE, injected into the manifest's secret slots only; a ${NAME} reference outside its own slot is refused. " +
	"Repeatable. NAME=@path reads the value from a file and NAME=- reads it from stdin, so a credential need not appear in shell history or in checked-in YAML."

// addAgentCreationFlags registers the flags that describe *what session to
// create*. `create` and `launch` both take them, from one function, so the two
// commands cannot drift on spelling, defaults, or help text — the drift that
// made `start` and `run` indistinguishable in the first place.
func addAgentCreationFlags(cmd *Command) {
	// `none` is not listed because it is not accepted: it stays the manifest's
	// word for a session with no agent, and resolveAgentCreationSource refuses
	// it as a --harness value. There is one way in that we teach, and naming
	// the absence of an agent as if it were one of the agents taught two.
	AddStringFlag(cmd, doctl.ArgAgentHarness, "", "", "Coding-agent harness (opencode, claude-code, codex, codex-agentapi, openhands, hermes, minimax-code). Builds the manifest for you. codex is the Codex CLI run by DigitalOcean; codex-agentapi is OpenAI's sandbox-provider model, where OpenAI runs the agent loop. Omit it and pass --template sandbox for a sandbox with no agent in it, which you drive with exec, upload, download and port-forward. Mutually exclusive with --spec and --from-config.")
	AddStringFlag(cmd, doctl.ArgAgentSpec, "f", "", `Path to an agent manifest in YAML or JSON, equivalently given as a positional argument or --file. Defaults to ./agents.yaml when present. Prefer flat format (top-level name + harness), e.g. "name: my-session\nharness: opencode"; agent is the original name of harness and still works. Legacy apiVersion/kind/metadata/spec envelopes still work. Set to "-" to read from stdin. ${VAR} references are resolved from the local environment. Mutually exclusive with --harness and --from-config.`)
	acceptFileAliasFor(cmd)
	AddStringFlag(cmd, doctl.ArgAgentFromConfig, "", "", "Name or ID of an existing Agent Config to create the session from. Requires --name. Mutually exclusive with --harness and --spec.")
	AddStringFlag(cmd, doctl.ArgAgentRepo, "", "", "GitHub repository (https://github.com/org/repo or org/repo). Cloned into /workspace/<repo> once the session is ready, before --prompt is sent. Public repositories need nothing else. A private repository needs GitHub connected (doctl harness-runtime auth github) and "+githubTokenOptIn+", which gives the session, and so the agent, your GitHub token as GITHUB_TOKEN; the agent can also push with it. Only with --harness or --spec.")
	AddStringFlag(cmd, doctl.ArgAgentTriggerPrompt, "", "", "Initial prompt to send once the session is ready")
	AddStringFlag(cmd, doctl.ArgAgentName, "", "", "Name for the new session. On flat manifests sets top-level name; on legacy envelopes sets metadata.name. If omitted, the server auto-generates a name. Must be unique among your team's active sessions. Required with --from-config.")
	AddStringSliceFlag(cmd, doctl.ArgAgentSecret, "", nil, agentSecretFlagDesc)
	AddStringFlag(cmd, doctl.ArgAgentPermission, "", defaultHarnessPermission, agentPermissionFlagDesc)
	AddStringFlag(cmd, doctl.ArgAgentTemplate, "", "", agentTemplateFlagDesc)
	AddStringFlag(cmd, doctl.ArgInferenceModel, "", "", agentModelFlagDesc)
	AddIntFlag(cmd, doctl.ArgAgentWaitTimeout, "", 300, "Maximum seconds to wait for the session to become ready (0 uses the default). Ignored with -o json unless --prompt is also set.")
	AddBoolFlag(cmd, doctl.ArgAgentResumeOnTopoff, "", false, agentResumeOnTopoffFlagDesc)
	AddStringFlag(cmd, doctl.ArgAgentWorkspace, "", "", agentWorkspaceFlagDesc)
	AddBoolFlag(cmd, doctl.ArgAgentStrict, "", false, agentStrictFlagDesc)
	AddBoolFlag(cmd, doctl.ArgAgentAllowUnknownFields, "", false, agentAllowUnknownFlagDesc)
}

// agentStrictFlagDesc is the one description of --strict for every command that
// validates a manifest.
const agentAllowUnknownFlagDesc = "Report unknown manifest fields that look like a misspelling as warnings instead of errors, for a field newer than this doctl. Not valid with --strict or --from-config."

const agentStrictFlagDesc = "Treat manifest warnings (including unknown fields) as errors. Not valid with --from-config."

// defaultHarnessPermission is the tool-permission default written onto a
// --harness manifest, and the default of --permission. It is ask, which is
// what the manifest spec resolves an omitted permissions.default to, so the
// flag and a hand-written manifest agree. It used to be allow, chosen because
// with no policy block codex's own default asks on every shell command and
// file write. The policy the server will apply is printed at create time (see
// appliedPermissionLine).
const defaultHarnessPermission = "ask"

// agentTemplateFlagDesc names both halves of the template namespace on purpose.
// The two are not separate settings: a session's template resolves against the
// team's own templates first and the platform catalogue second, so a team
// template named coding-base shadows the platform one. `sandbox` is the
// exception, resolved client-side and reserved against exactly that shadowing —
// see platformTemplateAliases.
const agentTemplateFlagDesc = "Sandbox template the session runs on. Either a platform template (sandbox for a bare sandbox, " +
	// No backticks: cobra reads the first back-quoted word in a usage string as
	// the flag's value placeholder, which rendered as "--template doctl
	// harness-runtime template create" in help.
	"or the template that matches your --harness) or one of your team's own from '" + agentCLI + " template create' — " +
	"a team template of the same name takes precedence. Omit it to get the default for the chosen --harness. " +
	"Passed without --harness it asks for a sandbox with no agent in it. A --spec manifest sets its own top-level template."

// agentModelFlagDesc: the model is manifest env rather than a query
// parameter because it is agent configuration, shareable through an Agent
// Config, unlike the per-session spending consent --resume-on-topoff carries.
const agentModelFlagDesc = "DigitalOcean Inference model id for a --harness session, written as the manifest's env " +
	harnessInferenceModelEnv + " (for example " + defaultOpenHandsModel + " or anthropic-claude-4.5-sonnet). " +
	"--harness openhands and --harness hermes run on DigitalOcean Inference and default to " +
	defaultOpenHandsModel + " and " + defaultHermesModel + "; " +
	"for --harness claude-code and --harness codex, --model selects DigitalOcean Inference too, billed to your DigitalOcean team, and your own vendor key is used only if you pass it with --secret (ANTHROPIC_API_KEY or OPENAI_API_KEY); " +
	"the other harnesses use their own vendor key and leave it unset unless given. " +
	"Only valid with --harness; a --spec manifest declares its own."

const agentPermissionFlagDesc = "Tool-permission default for a --harness session: allow (run every tool without asking), " +
	"ask (hold each tool call for approval), or deny (refuse every tool call). Defaults to ask. " +
	// No backticks, for the same reason as agentTemplateFlagDesc.
	"With ask, a run waits until someone approves: with '" + agentCLI + " approve', in the chat, or automatically with --" + doctl.ArgAgentOnHITL + " on create. " +
	"The wait does not time out, and launch cannot auto-approve. For unattended runs use 'create --" + doctl.ArgAgentOnHITL + " approve' or --permission allow; " +
	"with no terminal, create --prompt refuses the default rather than leave the run waiting (pass --permission ask to keep it). " +
	"MCP tool calls that cannot request approval fail under ask instead of waiting. " +
	"Written as the manifest's permissions.default; the policy the server will apply is printed when the session is created. " +
	"Only valid with --harness; a --spec manifest declares its own."

// No backticks, for the same reason as agentTemplateFlagDesc.
const agentWorkspaceFlagDesc = "ID of a persistent workspace to keep this session's /workspace files in (see '" + agentCLI + " workspace create'). " +
	"Only valid with --from-config: save the manifest as an Agent Config first. " +
	"Per-session, so pass it on each create. A workspace is held by one session at a time."

// agentResumeOnTopoffFlagDesc documents the consent this flag grants once, in
// one place, because it is spending consent: every command that offers it —
// create, config start-session, launch, update — has to describe the same
// scope and the same way to revoke it.
const agentResumeOnTopoffFlagDesc = "Let DigitalOcean resume this session automatically once funds are added after the prepayment gate pauses it. " +
	"Off by default and per-session (never inherited from an Agent Config or by a fork). Revoke it with --resume-on-topoff=false. " +
	"Only a session paused by the prepayment gate whose last run was unfinished is resumed; one you paused yourself, or that idled out, stays paused."

// agentRenameFlagDesc documents --name on update, which is a rename rather
// than the create flag's "name the new session".
const agentRenameFlagDesc = "Rename the session. 1-64 letters, digits, '-', '.' and '_', starting and ending with a letter or digit, and never a UUID. " +
	"Must be unique among your team's live sessions, and the old name stops resolving at once. " +
	"The Agent Config the session came from keeps its own name."

// agentKeepWarmFlagDesc documents the idle auto-pause exemption, which is set
// in the manifest at create and changed here afterwards.
const agentKeepWarmFlagDesc = "Keep this session out of idle auto-pause, whatever its manifest or agent set at create. End the exemption with --keep-warm=false, " +
	"which starts a full idle timeout from now. Turning it on neither resumes a paused session (use '" + agentCLI + " resume') nor stops a pause already under way. " +
	"A session created with an idle timeout cannot be kept warm."

func markAgentCreationSourcesExclusive(cmd *Command) {
	cmd.MarkFlagsMutuallyExclusive(doctl.ArgAgentHarness, doctl.ArgAgentSpec)
	cmd.MarkFlagsMutuallyExclusive(doctl.ArgAgentHarness, doctl.ArgAgentFromConfig)
	cmd.MarkFlagsMutuallyExclusive(doctl.ArgAgentSpec, doctl.ArgAgentFromConfig)
	// --template writes a field into the manifest --harness generates, so it has
	// nothing to write onto either of the other two sources. Erroring rather than
	// silently ignoring it: with --spec the file's own `template` would win and
	// with --from-config the server-side config would, in both cases leaving the
	// session on a template the caller did not ask for and was not told about.
	cmd.MarkFlagsMutuallyExclusive(doctl.ArgAgentTemplate, doctl.ArgAgentSpec)
	cmd.MarkFlagsMutuallyExclusive(doctl.ArgAgentTemplate, doctl.ArgAgentFromConfig)
}

// --- runners ----------------------------------------------------------------

// agentCreationSource is the resolved answer to "which session should we
// create": exactly one source, with the manifest already read, named, and
// secret-injected. `create` and `launch`'s create-then-attach mode both go
// through it, so they cannot disagree about flag precedence or validation.
//
// manifest is nil when creating from an Agent Config: the manifest lives
// server-side and is never fetched, so there is nothing local to inject into.
type agentCreationSource struct {
	harness  string
	configID string
	repo     string
	prompt   string
	name     string
	manifest []byte
	// resumeOnTopoff travels beside the manifest rather than inside it: the
	// server takes it as a query parameter precisely so the immutable,
	// config-shareable agents.yaml cannot carry per-session spending consent.
	resumeOnTopoff bool
	// workspaceID is the persistent workspace to attach. Only valid with
	// --from-config, where it is sent in the create request body.
	workspaceID string
	// permission is the permissions.default doctl wrote into a generated
	// manifest; empty when the manifest is not doctl's (--spec) or declares no
	// agent, so there is nothing of ours to report back.
	permission string
}

// bareSandbox reports whether this source asks for a session with no agent,
// whether that came from the harness the --template implication sets or from a
// manifest declaring `harness: none` (or `sandbox`). Both have to be caught: a manifest is the
// more likely way a bare sandbox is created, since it is the only way to set
// egress or a size, and it is the one the flag checks never see.
//
// A --from-config source reports false. The agent lives server-side there, so
// answering would mean a lookup, and the only caller (launch) can afford to be
// told by the server instead.
func (s *agentCreationSource) bareSandbox() bool {
	if s == nil {
		return false
	}
	if isBareSandboxHarness(s.harness) {
		return true
	}
	return manifestAgentIs(s.manifest, bareSandboxAgent) ||
		manifestAgentIs(s.manifest, bareSandboxAgentAlt)
}

// manifestAgentIs reports whether the manifest's adapter equals want, reading
// the flat `harness` key (or `agent`, its original name) or the legacy
// `spec.runtime.adapter` path. Unparsable
// YAML and an absent adapter both report false: the server owns that error, and
// guessing here would turn a malformed manifest into a confusing local one.
func manifestAgentIs(manifest []byte, want string) bool {
	var doc map[string]any
	if err := yaml.Unmarshal(manifest, &doc); err != nil || doc == nil {
		return false
	}
	if hasYAMLKey(doc, "harness") || hasYAMLKey(doc, "agent") {
		adapter, _, _ := flatManifestAdapter(doc)
		return strings.EqualFold(adapter, want)
	}
	// yaml.v2 decodes nested mappings as map[any]any.
	spec, ok := doc["spec"].(map[any]any)
	if !ok {
		return false
	}
	runtime, ok := spec["runtime"].(map[any]any)
	if !ok {
		return false
	}
	adapter, ok := runtime["adapter"].(string)
	if !ok {
		return false
	}
	return strings.EqualFold(strings.TrimSpace(adapter), want)
}

// firstAgentOnlyFlag names the first flag in play that only an agent reads, or
// "" when none is. Ordered to match the switch that rejects them individually.
func firstAgentOnlyFlag(c *CmdConfig, prompt, repo string) string {
	switch {
	case strings.TrimSpace(prompt) != "":
		return doctl.ArgAgentTriggerPrompt
	case strings.TrimSpace(repo) != "":
		return doctl.ArgAgentRepo
	case c.Doit.IsSet(doctl.ArgAgentPermission):
		return doctl.ArgAgentPermission
	}
	return ""
}

// resolveAgentCreationSource reads and validates the creation flags, resolving
// the manifest bytes (or the Agent Config ID) the caller should create from.
func resolveAgentCreationSource(c *CmdConfig) (*agentCreationSource, error) {
	// Per-invocation inputs only: values remembered in config.yaml must not
	// act as if the user passed them again (MARSOHS-1671).
	harness, err := invocationString(c, doctl.ArgAgentHarness)
	if err != nil {
		return nil, err
	}
	name, err := invocationString(c, doctl.ArgAgentName)
	if err != nil {
		return nil, err
	}
	configRef, err := invocationString(c, doctl.ArgAgentFromConfig)
	if err != nil {
		return nil, err
	}
	repo, err := invocationString(c, doctl.ArgAgentRepo)
	if err != nil {
		return nil, err
	}
	prompt, err := invocationString(c, doctl.ArgAgentTriggerPrompt)
	if err != nil {
		return nil, err
	}
	secretPairs, err := invocationStringSlice(c, doctl.ArgAgentSecret)
	if err != nil {
		return nil, err
	}
	resumeOnTopoff, err := c.Doit.GetBool(c.NS, doctl.ArgAgentResumeOnTopoff)
	if err != nil {
		return nil, err
	}
	workspaceID, err := invocationString(c, doctl.ArgAgentWorkspace)
	if err != nil {
		return nil, err
	}
	permission, err := invocationString(c, doctl.ArgAgentPermission)
	if err != nil {
		return nil, err
	}
	template, err := invocationString(c, doctl.ArgAgentTemplate)
	if err != nil {
		return nil, err
	}
	model, err := invocationString(c, doctl.ArgInferenceModel)
	if err != nil {
		return nil, err
	}
	model = strings.TrimSpace(model)
	// Resolved here, before any check reads it and before it reaches the
	// manifest, so the agentless check and the wire agree. templateAsTyped is
	// kept only for errors: quoting the platform name back at someone who typed
	// the alias reads as doctl talking about a different template.
	templateAsTyped := strings.TrimSpace(template)
	template = resolvePlatformTemplateAlias(templateAsTyped)
	// Empty means "not supplied" rather than "invalid": the flag's cobra
	// default only exists on a command that registered it, and callers that
	// reach here without one still need a policy.
	permission = strings.TrimSpace(permission)
	if permission == "" {
		permission = defaultHarnessPermission
	}
	if _, ok := validPermissionDefaults[permission]; !ok {
		return nil, fmt.Errorf("unsupported --%s %q; supported values: allow, ask, deny",
			doctl.ArgAgentPermission, permission)
	}

	harness = strings.TrimSpace(harness)
	configRef = strings.TrimSpace(configRef)
	repo = strings.TrimSpace(repo)
	prompt = strings.TrimSpace(prompt)

	// `none` stays the manifest's word for a session with no agent — a --spec
	// file saying `harness: none` (or `sandbox`) is valid — but it is not a
	// --harness value. Naming the absence of an agent as if it were one of the
	// agents is the confusion --template already resolves, and two spellings
	// for one session is worse than either.
	if isBareSandboxHarness(harness) {
		return nil, fmt.Errorf("--%s %s is not a harness; ask for a sandbox with no agent with `--%s %s` and no --%s",
			doctl.ArgAgentHarness, harness, doctl.ArgAgentTemplate, templateAliasSandbox, doctl.ArgAgentHarness)
	}

	if len(c.Args) > 0 && (harness != "" || configRef != "") {
		return nil, fmt.Errorf("a manifest path cannot be combined with --%s or --%s", doctl.ArgAgentHarness, doctl.ArgAgentFromConfig)
	}
	// --model writes a field into the manifest --harness generates; every
	// other source declares its own env, and silently dropping the flag would
	// run the session on a different model than asked for.
	if model != "" && harness == "" {
		return nil, fmt.Errorf("--%s applies to the manifest --%s generates; set env.%s in the manifest instead",
			doctl.ArgInferenceModel, doctl.ArgAgentHarness, harnessInferenceModelEnv)
	}

	// `--template` names the image a generated manifest runs on, and the only
	// session that needs no agent to justify an image is a bare sandbox — so
	// `--template X` with no --harness is how one is asked for. The manifest
	// still says `harness: none`; that value is generated here, never typed.
	//
	// This has to resolve before source selection, because the harness IS a
	// source: left empty, a lone --template falls through to manifest discovery
	// and fails with "no manifest found", which names the wrong problem.
	//
	// It is only safe when nothing else supplies a manifest, since a manifest
	// declares its own template. --spec and --from-config are cobra-exclusive
	// with --template already; a positional path and a discovered ./agents.yaml
	// are not, and both still get the refusal below.
	if template != "" && harness == "" && configRef == "" && len(c.Args) == 0 &&
		!agentFlagChanged(c, doctl.ArgAgentSpec) && discoverManifestFile() == "" {
		harness = bareSandboxAgent
	}

	// Never call GetString(--spec) when another source is selected: a stale
	// required.agents.create.spec viper mark (or LiveConfig required check)
	// would fail --harness / --from-config even though --spec is optional.
	specPath := ""
	discoveredSpec := false
	switch {
	case configRef != "":
		if agentFlagChanged(c, doctl.ArgAgentSpec) || agentFlagChanged(c, doctl.ArgAgentHarness) {
			return nil, agentSourcesExclusiveErr()
		}
	case harness != "":
		if agentFlagChanged(c, doctl.ArgAgentSpec) {
			return nil, agentSourcesExclusiveErr()
		}
	default:
		specPath, err = namedManifestPath(c)
		if err != nil {
			return nil, err
		}
	}

	sources := 0
	for _, s := range []string{harness, specPath, configRef} {
		if s != "" {
			sources++
		}
	}
	if sources > 1 {
		return nil, agentSourcesExclusiveErr()
	}
	if sources == 0 {
		// Nothing named and no other source selected, so an agents.yaml sitting
		// in the working directory is unambiguously what the user meant.
		if found := discoverManifestFile(); found != "" {
			specPath, discoveredSpec = found, true
		} else {
			return nil, missingManifestErr()
		}
	}
	if err := rejectStdinSecretWithStdinManifest(specPath, secretPairs); err != nil {
		return nil, err
	}
	secrets, err := parseAgentSecretPairs(secretPairs)
	if err != nil {
		return nil, err
	}
	if configRef != "" && repo != "" {
		return nil, fmt.Errorf("--%s cannot be used with --%s; put the repo in the Agent Config instead", doctl.ArgAgentRepo, doctl.ArgAgentFromConfig)
	}
	// Validate before anything is created: the name ends up in a clone URL and
	// a path inside the sandbox.
	if repo != "" {
		if repo, err = normalizeHarnessRepoRef(repo); err != nil {
			return nil, err
		}
	}
	if configRef != "" && len(secrets) > 0 {
		return nil, fmt.Errorf("--%s cannot be used with --%s; an Agent Config already holds its secret values, captured when the config was created", doctl.ArgAgentSecret, doctl.ArgAgentFromConfig)
	}
	if name != "" {
		if err := validateHostedAgentIdentifier(name); err != nil {
			return nil, err
		}
	}
	// --permission writes a permissions block into a manifest doctl generates.
	// A manifest supplied by the user already declares its own, and an Agent
	// Config's lives server-side, so silently ignoring the flag there would
	// hide a policy the caller believes they set.
	if agentFlagChanged(c, doctl.ArgAgentPermission) && harness == "" {
		return nil, fmt.Errorf("--%s only applies with --%s; set the permissions block in the manifest instead",
			doctl.ArgAgentPermission, doctl.ArgAgentHarness)
	}
	// A bare sandbox has no agent, so the flags that only an agent reads are
	// refused rather than accepted and ignored: the prompt is never delivered,
	// the repos list reaches the guest as HARNESS_WORKSPACE_REPOS but nothing
	// materializes the skill that surfaces it, and a tool-permission policy is
	// enforced by the agent that is not there.
	if isBareSandboxHarness(harness) {
		// Only --template reaches here now that --harness none is refused
		// outright, so the error can speak in terms of the flags actually
		// typed. Each of the three would otherwise look like it worked.
		if flag := firstAgentOnlyFlag(c, prompt, repo); flag != "" {
			return nil, fmt.Errorf("--%s with no --%s creates a sandbox with no agent in it, and --%s needs one; name the agent with --%s <adapter>",
				doctl.ArgAgentTemplate, doctl.ArgAgentHarness, flag, doctl.ArgAgentHarness)
		}
		// Refusing the flag is only half of it: `permission` already carries the
		// cobra default, so leaving it set writes permissions.default into a
		// manifest that declares no agent — and `config create --spec -` would
		// carry that forward as if the customer had chosen it. There is no agent
		// here for a tool policy to apply to.
		permission = ""
	} else if harness != "" && isAgentlessTemplate(template) {
		// The inverse pairing, and the one that fails quietly: a managed harness
		// on a template with no agent in it provisions fine and reaches READY, so
		// nothing looks wrong until the first turn hangs — while the session row
		// claims an agent kind that billing and every per-kind metric believe.
		return nil, fmt.Errorf("--%s %s ships no agent, so it cannot run --%s %s; drop --%s for a sandbox you drive with `%s exec`, or name a template that carries the agent",
			doctl.ArgAgentTemplate, templateAsTyped, doctl.ArgAgentHarness, harness, doctl.ArgAgentHarness, agentCLI)
	}

	// What reaches here is a --template alongside a manifest that declares its
	// own: a positional path, or a ./agents.yaml discovered from the working
	// directory, which sets no flag for cobra to exclude. Silently dropping the
	// flag would put the session on a different template than asked for, and
	// silently implying a bare sandbox would ignore the manifest entirely.
	if template != "" && harness == "" {
		return nil, fmt.Errorf("--%s applies to the manifest --%s generates, and this create reads one that declares its own; set the top-level `template` there instead",
			doctl.ArgAgentTemplate, doctl.ArgAgentHarness)
	}

	// Only a session created from a saved Agent Config can attach a workspace.
	// Any other source would drop the flag, so fail before any API call.
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID != "" && configRef == "" {
		return nil, errWorkspaceNeedsConfig()
	}

	src := &agentCreationSource{
		harness:        harness,
		repo:           repo,
		prompt:         prompt,
		name:           name,
		resumeOnTopoff: resumeOnTopoff,
		workspaceID:    workspaceID,
	}

	if harness != "" {
		src.permission = permission
	}

	if configRef != "" {
		if err := rejectManifestFlagsWithFromConfig(c); err != nil {
			return nil, err
		}
		if name == "" {
			return nil, fmt.Errorf("--%s is required when creating from --%s", doctl.ArgAgentName, doctl.ArgAgentFromConfig)
		}
		src.configID, err = resolveConfigRef(c.HostedAgents(), configRef)
		if err != nil {
			return nil, err
		}
		return src, nil
	}

	noticeDiscoveredManifest(c, specPath, discoveredSpec)

	var raw []byte
	if harness != "" {
		raw, err = buildHarnessManifest(harnessManifestOpts{
			harness:    harness,
			repo:       repo,
			prompt:     prompt,
			name:       name,
			permission: permission,
			template:   template,
			model:      model,
			secrets:    secrets,
		})
		if err != nil {
			return nil, err
		}
		noteIgnoredVendorKey(harness, model, secrets)
	} else {
		raw, err = readManifestBytes(os.Stdin, specPath)
		if err != nil {
			return nil, err
		}
		if manifestUsesLegacyEnvelope(raw) {
			warn("this manifest uses the deprecated apiVersion/kind/metadata/spec envelope format; " +
				"switch to the flat format (top-level `agent:` key, no envelope — see `" + agentCLI + " create --help`). " +
				"The envelope is still accepted for now but will be rejected after the transition window")
		}
	}
	if raw, err = injectManifestName(raw, name); err != nil {
		return nil, err
	}
	if raw, err = injectManifestSecrets(raw, secrets); err != nil {
		return nil, err
	}
	raw = dropEnvKeysCoveredBySecrets(raw)
	src.manifest = raw

	// A manifest declares its own agent, so `harness: none` arrives here with
	// harness empty and the check above never sees it — and a manifest is the
	// likelier way a bare sandbox is created, since it is the only way to set
	// egress or a size. Left to the API, --prompt is delivered after the
	// session exists: SendInput 409s and the command reports an error having
	// already left a live, billable sandbox behind.
	if src.bareSandbox() {
		if flag := firstAgentOnlyFlag(c, prompt, repo); flag != "" {
			return nil, fmt.Errorf("this manifest declares a bare sandbox (`harness: %s`), so the session runs no agent and --%s needs one; drop --%s and drive the sandbox with `%s exec`, or name an agent in the manifest",
				bareSandboxAgent, flag, flag, agentCLI)
		}
	}

	// The one place unknown manifest fields are reported for dry-run, create and
	// launch. It runs on the raw manifest (before ${VAR} expansion) and before
	// any API call or side effect (GitHub connect, OpenAI environment setup),
	// and it is the only run: checkExpandedManifest, which runs the rest of the
	// validator after expansion, skips this pass so nothing is reported twice.
	strict, allowUnknown, err := agentManifestStrictness(c)
	if err != nil {
		return nil, err
	}
	earlyWarnings, err := earlyUnknownKeyCheck(raw, strict, allowUnknown)
	printAgentManifestWarnings(os.Stderr, earlyWarnings)
	if err != nil {
		return nil, err
	}
	return src, nil
}

// rejectManifestFlagsWithFromConfig fails when --strict or
// --allow-unknown-fields is given with --from-config. The config's stored
// manifest was validated when the config was created, and the user cannot edit
// it, so neither flag has anything to act on.
func rejectManifestFlagsWithFromConfig(c *CmdConfig) error {
	return rejectManifestFlags(c, fmt.Sprintf("cannot be used with --%s; an Agent Config's manifest was validated when the config was created", doctl.ArgAgentFromConfig))
}

// rejectManifestFlags fails when --strict or --allow-unknown-fields is given
// where there is no manifest for it to check, so the flag is never silently
// ignored. An explicit --flag=false asks for nothing and passes. why completes
// the message after "--<flag> ".
func rejectManifestFlags(c *CmdConfig, why string) error {
	for _, flag := range []string{doctl.ArgAgentStrict, doctl.ArgAgentAllowUnknownFields} {
		if on, _ := c.Doit.GetBool(c.NS, flag); on {
			return fmt.Errorf("--%s %s", flag, why)
		}
	}
	return nil
}

// noteIgnoredVendorKey says, once, that a vendor key exported in the shell is
// not used when --model selects DigitalOcean Inference on claude-code or
// codex. It goes to stderr so -o json stdout stays clean.
func noteIgnoredVendorKey(harness, model string, secrets map[string]string) {
	var keyEnv string
	var vendor string
	agent, _ := resolveHarnessAgent(harness)
	switch agent {
	case claudeCodeAgentName:
		keyEnv, vendor = anthropicAPIKeyEnv, "Anthropic"
	case codexAgentName:
		keyEnv, vendor = openAIAPIKeyEnv, "OpenAI"
	default:
		return
	}
	if strings.TrimSpace(model) == "" || vendorKeyPassed(secrets) {
		return
	}
	if strings.TrimSpace(os.Getenv(keyEnv)) == "" {
		return
	}
	env := uiEnv()
	fmt.Fprintf(env.ErrWriter(), "Using DigitalOcean Inference for %s; model usage is billed to your DigitalOcean team. %s in your environment is not used; to use and be billed on your own %s account, pass --%s %s=... (or =@file).\n",
		model, keyEnv, vendor, doctl.ArgAgentSecret, keyEnv)
}

// hasKeyPlaceholder reports whether an inference or vendor key's env or secret
// slot still holds a ${VAR} reference. A real create would fill or prompt for
// that value instead of asking for a DigitalOcean key.
func hasKeyPlaceholder(manifest []byte) bool {
	var doc map[string]any
	if err := yaml.Unmarshal(manifest, &doc); err != nil || doc == nil {
		return false
	}
	_, legacy := doc["apiVersion"]
	env, _, _, _ := extractManifestEnvAndSecrets(doc, legacy)
	secrets := manifestSecretValues(manifest)
	for _, name := range []string{harnessInferenceAPIKeyEnv, openAIAPIKeyEnv, anthropicAPIKeyEnv} {
		if isEnvPlaceholder(env[name]) || isEnvPlaceholder(secrets[name]) {
			return true
		}
	}
	return false
}

func agentSourcesExclusiveErr() error {
	return fmt.Errorf("--%s, --%s, and --%s are mutually exclusive; provide only one",
		doctl.ArgAgentHarness, doctl.ArgAgentSpec, doctl.ArgAgentFromConfig)
}

// createAgentSession creates the session src describes, having already been
// validated. It performs the API calls and nothing else, so `create` and
// `launch` differ only in what they do with the session afterwards.
func createAgentSession(c *CmdConfig, src *agentCreationSource, prog *creationProgress) (*do.HostedAgentSession, error) {
	if src.repo != "" {
		warnPromptBeforeClone(src)
		if manifestSecretValues(src.manifest)[githubTokenSecret] == githubOAuthRef {
			if err := ensureGitHubConnected(c); err != nil {
				return nil, err
			}
		}
	}
	sess, err := createAgentSessionIn(c, src, prog)
	if err != nil {
		return nil, err
	}
	// Both create paths converge here, so the region that answered is the
	// region every follow-up in this invocation must address.
	if err := useSessionLocationHost(c, sess); err != nil {
		return nil, err
	}
	reportSessionRegion(c, sess)
	return sess, nil
}

func createAgentSessionIn(c *CmdConfig, src *agentCreationSource, prog *creationProgress) (*do.HostedAgentSession, error) {
	if src.configID != "" {
		return createSessionFromConfig(c, src.configID, src.name, src.resumeOnTopoff, src.workspaceID, prog)
	}
	// Checked here rather than at resolution time so --dry-run, which stores
	// nothing, can still re-print a manifest it already redacted.
	if err := rejectRedactedSecrets(src.manifest); err != nil {
		return nil, err
	}
	return startSessionFromRawManifest(c, src.manifest, src.resumeOnTopoff, src.permission, prog)
}

// permissionCheckTimeout bounds the policy check; the client retries, so
// without it a slow endpoint would stall every --harness create past the
// create call it runs alongside. It matches prepayLookupTimeout, the other
// best-effort read made around a create.
const permissionCheckTimeout = 5 * time.Second

var errPolicyCheckNoDefault = errors.New("no default in the response")

// appliedPermissionLine describes the permissions.default the server will ship
// and enforce for a --harness manifest, asking the server rather than
// guessing: it can downgrade an allow it cannot verify, and the agent can
// enforce something other than what ships. The server resolves the policy from
// the manifest alone (create's query parameters do not feed it), so the answer
// matches create's. A failed check never blocks the create — the create itself
// is the authority, this is only the heads-up.
func appliedPermissionLine(ctx context.Context, c *CmdConfig, manifest []byte, requested string) string {
	res, err := c.HostedAgents().ValidatePolicy(ctx, manifest)
	if err == nil && (res == nil || res.DefaultAction == "") {
		err = errPolicyCheckNoDefault
	}
	var line string
	if err != nil {
		// Not the raw error: the client's carries the request URL and id.
		var reason string
		if msg, _, ok := agentAPIError(err); ok {
			reason = msg
			if reason == "" {
				reason = "request failed"
			}
		} else if errors.Is(err, context.DeadlineExceeded) {
			reason = "timed out"
		} else if errors.Is(err, errPolicyCheckNoDefault) {
			reason = err.Error()
		} else {
			// Not err.Error(): a transport error carries the request URL.
			reason = "request failed"
		}
		line = fmt.Sprintf("permissions.default: %s (requested; server check failed: %s)", requested, reason)
	} else {
		shipped := string(res.DefaultAction)
		line = fmt.Sprintf("permissions.default: %s (server will apply", shipped)
		if shipped != requested {
			line += "; requested " + requested
		}
		if enforced := string(res.DefaultActionRendered); enforced != "" && enforced != shipped {
			line += "; the agent enforces " + enforced
			if res.DefaultActionReason != "" {
				line += ": " + res.DefaultActionReason
			}
		}
		line += ")"
	}
	return line
}

// refuseUnattendedAsk stops a create with no terminal whose --prompt would
// start a run under the default ask with nothing to approve it: the run would
// wait at its first tool call, and that wait does not time out. A --permission
// passed explicitly, ask included, is the caller's choice and passes.
func refuseUnattendedAsk(c *CmdConfig, src *agentCreationSource, onHITL godo.HostedAgentHITLOutcome) error {
	if src.permission != "ask" || src.prompt == "" || onHITL != "" ||
		agentFlagChanged(c, doctl.ArgAgentPermission) || isInteractiveTerminal() {
		return nil
	}
	return fmt.Errorf("--%s defaults to ask, so this --%s would wait at its first tool call for an approval nothing here can give, and the wait does not time out. "+
		"Pass --%s approve (or reject) to resolve approvals from this command, --%s allow to run tools without asking, "+
		"or --%s ask to keep the wait and approve with `%s approve`",
		doctl.ArgAgentPermission, doctl.ArgAgentTriggerPrompt, doctl.ArgAgentOnHITL,
		doctl.ArgAgentPermission, doctl.ArgAgentPermission, agentCLI)
}

// readySummaryFor describes the created session for the ready card.
// AutoCreatedConfig is set when create/launch persisted a new Agent Config
// (manifest / --harness path), not when the session came from --from-config.
func readySummaryFor(src *agentCreationSource, sess *do.HostedAgentSession) runReadySummary {
	repoRef, _ := normalizeHarnessRepoRef(src.repo)
	autoCreated := src.configID == "" &&
		sess != nil && sess.HostedAgentSession != nil &&
		strings.TrimSpace(sess.ConfigID) != ""
	return runReadySummary{
		Session:           sess,
		Harness:           src.harness,
		Repo:              repoRef,
		Prompt:            src.prompt,
		AutoCreatedConfig: autoCreated,
	}
}

// RunAgentsCreate creates a hosted agent session from --harness / --spec /
// --from-config, waits until ready (text mode), optionally sends --prompt, and
// prints a ready summary. It never attaches — that is `launch`, which is the
// only difference between the two commands.
//
// For adapter codex-agentapi it first creates an OpenAI Agents session, resolves
// ${ENV_ID}, and passes openai_session_id to harness-api as a query parameter.
func RunAgentsCreate(c *CmdConfig) error {
	dryRun, err := c.Doit.GetBool(c.NS, doctl.ArgAgentDryRun)
	if err != nil {
		return err
	}
	onHITL, err := agentOnHITLOutcome(c)
	if err != nil {
		return err
	}
	if dryRun && onHITL != "" {
		return fmt.Errorf("--%s creates nothing, so there is no run for --%s to watch", doctl.ArgAgentDryRun, doctl.ArgAgentOnHITL)
	}

	if !agentStructuredOutput(c) {
		stylingEnabled = detectStyling()
	}

	src, err := resolveAgentCreationSource(c)
	if err != nil {
		return err
	}

	if dryRun {
		if src.repo != "" {
			_, dest := repoClonePaths(src.repo)
			fmt.Fprintf(execStderr, "Would clone %s into %s once the session is ready.\n", src.repo, dest)
		}
		return printResolvedManifest(c, src)
	}
	if err := refuseUnattendedAsk(c, src, onHITL); err != nil {
		return err
	}

	prog := (*creationProgress)(nil)
	if !agentStructuredOutput(c) {
		maybePrintAgentPublicPreviewTermsNotice(c)
		prog = newCreationProgress(c.Out)
		defer prog.stop()
		// The header prints before any session exists, so unlike the wait lines
		// it has to read the noun off the request rather than off the server.
		header := "Creating agent session"
		if src.bareSandbox() {
			header = "Creating sandbox session"
		}
		prog.header(header)
	}

	createdAt := creationClock()
	sess, err := createAgentSession(c, src, prog)
	if err != nil {
		return err
	}
	if sess == nil {
		return errors.New("session create returned no session")
	}
	timings := creationTimings{Create: creationClock().Sub(createdAt)}

	// Machine-readable output used to return the create response immediately,
	// which silently dropped --prompt (the session was READY, the prompt never
	// sent). Keep the no-wait shortcut when there is nothing to deliver;
	// otherwise wait and send, then print the row.
	if agentStructuredOutput(c) && src.prompt == "" && onHITL == "" && src.repo == "" {
		return c.Display(&displayers.HostedAgentSession{Sessions: []do.HostedAgentSession{*sess}, Single: true})
	}

	// Wait, clone --gh-repo, then send --prompt: the order is shared with launch.
	sess, started, err := finishSessionStart(c, sess, src, prog)
	if err != nil {
		return err
	}
	timings.Ready, timings.Clone, timings.Prompt = started.Ready, started.Clone, started.Prompt

	if onHITL != "" {
		return watchSessionHeadless(c, sess.SessionID, onHITL)
	}

	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentSession{Sessions: []do.HostedAgentSession{*sess}, Single: true})
	}

	sum := readySummaryFor(src, sess)
	sum.Timings = timings
	printRunReadySummary(c.Out, sum)
	return nil
}

// printResolvedManifest implements --dry-run: the manifest exactly as it would
// have been sent, with secret values redacted, and zero API calls. It closes
// the gap where a working --harness invocation could not be promoted into a
// config or a trigger without hand-writing the YAML it had built in memory.
func printResolvedManifest(c *CmdConfig, src *agentCreationSource) error {
	if src.manifest == nil {
		return fmt.Errorf("--%s has no manifest to print when creating from --%s; the manifest lives server-side (see `%s config get`)",
			doctl.ArgAgentDryRun, doctl.ArgAgentFromConfig, agentCLI)
	}

	// The real create path expands ${VAR} inside startSessionFromRawManifest;
	// do it here too so the output matches what the server would have received.
	//
	// Unset variables are the one deliberate difference. Creating for real needs
	// every value now, but --dry-run emits a template whose credentials are
	// meant to be bound further down the pipe:
	//
	//   create --harness claude-code --dry-run \
	//     | config create --spec - --name reviewer --secret ANTHROPIC_API_KEY=@key
	//
	// Erroring on ANTHROPIC_API_KEY here would demand the key locally purely to
	// print a manifest that exists to carry it somewhere else. So an unset
	// reference stays a ${VAR} placeholder and is reported on stderr, which
	// keeps a typo visible without corrupting the YAML on stdout.
	if err := rejectSecretRefsOutsideSlots(src.manifest); err != nil {
		return err
	}
	var unbound []string
	seen := map[string]bool{}
	secrets := resolvedManifestSecretValues(src.manifest)
	manifest, err := expandManifestEnvLookup(src.manifest, func(name string) (string, bool) {
		if serverProvidedEnvPlaceholders[name] {
			return "${" + name + "}", true
		}
		if _, ok := secrets[name]; ok {
			// Bound via --secret (already injected, then redacted below). Keep
			// the ${VAR} so the printed template stays pipeable.
			return "${" + name + "}", true
		}
		if val, ok := os.LookupEnv(name); ok {
			return val, true
		}
		if !seen[name] {
			seen[name] = true
			unbound = append(unbound, name)
		}
		return "${" + name + "}", true
	})
	if err != nil {
		return err
	}
	if needsManagedModelAccessKey(manifest) && !hasKeyPlaceholder(src.manifest) {
		fmt.Fprintln(uiEnv().ErrWriter(), "A DigitalOcean Inference key will be requested for this session when it is created; model usage is billed to your DigitalOcean team.")
	}
	if len(unbound) > 0 {
		notice("not set locally, so left as a placeholder: %s. "+
			"Supply the value where this manifest is used, e.g. `--%s %s=@path/to/value`",
			strings.Join(unbound, ", "), doctl.ArgAgentSecret, unbound[0])
	}

	// Top-off consent is a query parameter, not a manifest field, so it is
	// absent from the YAML on stdout by design — and therefore lost if that
	// YAML is piped into `config create`. Say so rather than let the user
	// assume the printed document carries it.
	if src.resumeOnTopoff {
		notice("--%s is sent as a request parameter, not written into the manifest, so it does not appear below and does not survive being piped elsewhere; pass it again on the command that creates the session",
			doctl.ArgAgentResumeOnTopoff)
	}

	if err := checkExpandedManifest(c, manifest); err != nil {
		return err
	}

	out := redactManifestSecrets(manifest)
	if !bytes.HasSuffix(out, []byte("\n")) {
		out = append(out, '\n')
	}
	_, err = c.Out.Write(out)
	return err
}

// waitForAgentSessionReady blocks until the session is ready, bounded by
// --wait-timeout.
func waitForAgentSessionReady(c *CmdConfig, sess *do.HostedAgentSession, prog *creationProgress) (*do.HostedAgentSession, error) {
	sessionID := sess.SessionID
	if sessionID == "" {
		return nil, errors.New("session create returned no session id")
	}

	wait := runWaitTimeout
	if waitSec, err := c.Doit.GetInt(c.NS, doctl.ArgAgentWaitTimeout); err == nil && waitSec > 0 {
		wait = time.Duration(waitSec) * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	if prog == nil && !agentStructuredOutput(c) {
		prog = newCreationProgress(c.Out)
		defer prog.stop()
	}
	return waitForSessionReady(ctx, c.HostedAgents(), sessionID, prog)
}

// sendInitialPrompt delivers --prompt once the session is ready, unless the
// manifest already carries it (--harness writes it in, and sending it twice
// would run the same instruction twice).
func sendInitialPrompt(c *CmdConfig, sessionID string, src *agentCreationSource) error {
	if src.prompt == "" || manifestIncludesPrompt(src.manifest, src.prompt) {
		return nil
	}
	if _, err := c.HostedAgents().SendInput(sessionID, &godo.HostedAgentSendInputRequest{Text: src.prompt}); err != nil {
		return fmt.Errorf("sending initial prompt: %w", err)
	}
	return nil
}

// createSessionFromConfig creates a session from an Agent Config ID. Shared by
// `create --from-config` and `launch --from-config`.
func createSessionFromConfig(c *CmdConfig, configID, name string, resumeOnTopoff bool, workspaceID string, prog *creationProgress) (*do.HostedAgentSession, error) {
	if name == "" {
		return nil, fmt.Errorf("--%s is required when creating from --%s", doctl.ArgAgentName, doctl.ArgAgentFromConfig)
	}
	if err := validateHostedAgentIdentifier(name); err != nil {
		return nil, err
	}
	if prog != nil {
		prog.wait("Creating hosted session from config…")
	}
	region, err := agentRegionFlag()
	if err != nil {
		return nil, err
	}
	sess, err := c.HostedAgents().CreateSessionFromConfig(&godo.HostedAgentSessionFromConfigRequest{
		Name:           name,
		ConfigID:       configID,
		ResumeOnTopoff: resumeOnTopoff,
		WorkspaceID:    workspaceID,
		// A placement check, not a routing instruction: the host already chose
		// the region, and the server rejects a body region that disagrees.
		Region: region,
	})
	if err != nil {
		if sessionLimitErr(err) {
			msg, _, _ := agentAPIError(err)
			return nil, fmt.Errorf("%s. Free a slot by removing one: run `%s list` to find a session ID, then `%s remove SESSION_ID`", strings.TrimRight(msg, "."), agentCLI, agentCLI)
		}
		return nil, err
	}
	if prog != nil {
		prog.ok(fmt.Sprintf("Session created · %s", displaySessionRef(sess)))
	}
	if sess != nil && sess.HostedAgentSession != nil {
		printSessionCreateWarnings(sess.Warnings)
	}
	return sess, nil
}

// printCodexProxyTip points Codex users at the native TUI, which doctl's chat
// does not replace.
func printCodexProxyTip(c *CmdConfig, sess *do.HostedAgentSession, harness string) {
	if !isOpenAISandboxSession(sess) && !strings.EqualFold(strings.TrimSpace(harness), "codex") {
		return
	}
	ref := displaySessionRef(sess)
	fmt.Fprintf(c.Out, "%s %s\n",
		colorize("Tip:", colMuted),
		colorize("For the native Codex TUI instead of doctl chat: doctl harness-runtime start-proxy --type codex --session "+ref+" --port 1144", colMuted))
}

// RunAgentsStartProxy runs a local WebSocket facade that impersonates a
// coding-agent's own app-server protocol, bridging an unmodified agent CLI to
// a hosted session.
func RunAgentsStartProxy(c *CmdConfig) error {
	proxyType, err := c.Doit.GetString(c.NS, doctl.ArgAgentProxyType)
	if err != nil {
		return err
	}
	if proxyType != "codex" && proxyType != "opencode" {
		return fmt.Errorf("unsupported --type %q; supported types are \"codex\" and \"opencode\"", proxyType)
	}

	sessionRef, err := c.Doit.GetString(c.NS, doctl.ArgAgentProxySession)
	if err != nil {
		return err
	}
	port, err := c.Doit.GetInt(c.NS, doctl.ArgAgentProxyPort)
	if err != nil {
		return err
	}
	replay, err := c.Doit.GetBool(c.NS, doctl.ArgAgentProxyReplay)
	if err != nil {
		return err
	}

	svc := c.HostedAgents()
	sessionID, err := resolveSessionRef(svc, sessionRef)
	if err != nil {
		return err
	}
	sess, err := svc.GetSession(sessionID)
	if err != nil {
		return fmt.Errorf("session %q not found: %w", sessionRef, err)
	}

	// Transports differ by type: Codex is WebSocket; OpenCode is HTTP+SSE.
	// --replay is codex-only (OpenCode fetches history itself).
	// OpenCode: mint a Basic Auth password and print it for
	// OPENCODE_SERVER_PASSWORD — not --password on argv (local users can
	// read cmdline).
	listenURL := fmt.Sprintf("ws://127.0.0.1:%d", port)
	connectCmd := fmt.Sprintf("codex --remote ws://127.0.0.1:%d", port)
	var proxyPassword string
	if proxyType == "opencode" {
		if replay {
			return fmt.Errorf("--replay is codex-only; opencode's own `attach` replays history itself")
		}
		var err error
		proxyPassword, err = agentproxy.NewProxyPassword()
		if err != nil {
			return fmt.Errorf("minting proxy password: %w", err)
		}
		listenURL = fmt.Sprintf("http://127.0.0.1:%d", port)
		connectCmd = fmt.Sprintf("opencode attach http://127.0.0.1:%d", port)
	}

	stylingEnabled = detectStyling()
	renderAgentCard(c.Out, startProxyCardBody(displaySessionRef(sess), listenURL, connectCmd, proxyPassword))

	// SIGTERM alongside SIGINT: under a process manager or plain `kill` (not
	// `-9`), only handling os.Interrupt meant the graceful-shutdown path in
	// ServeListener never triggered — the process just died abruptly instead.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// opencode's facade is an http.Handler over REST + SSE, not a JSON-RPC
	// Facade — one instance for the listener lifetime; the single-consumer
	// rule lives on its event stream instead of on a connection.
	if proxyType == "opencode" {
		dir, err := os.Getwd()
		if err != nil {
			dir = "/"
		}
		handler := agentproxy.ProtectLoopbackHTTP(&opencode.Facade{
			SessionID: sessionID,
			Sessions:  svc,
			Dir:       dir,
		}, proxyPassword)
		return agentproxy.ServeHTTP(ctx, port, handler)
	}

	// Fresh Facade per connection (see ServeListener): per-connection state
	// (notifier, in-flight turns, event loop, --replay gate) must not leak
	// across a disconnect/reconnect. A reconnecting client is a new TUI with
	// empty scrollback — --replay must run again for that connection.
	//
	// AgentKind gates raw passthrough: the facade forwards an event's native
	// source bytes only when the session's agent actually speaks this
	// facade's protocol — a codex TUI must never be handed raw OpenCode
	// frames just because they exist.
	return agentproxy.Serve(ctx, port, func() agentproxy.Facade {
		return &codex.Facade{
			SessionID: sessionID,
			Sessions:  svc,
			Replay:    replay,
			AgentKind: sess.AgentKind,
		}
	})
}

// readManifest returns the spec file as raw bytes with ${VAR} references
// resolved from the local environment (see expandManifestEnv). path "-" reads
// from stdin. Beyond env expansion, the only client-side validation is
// "non-empty after trim" so a stray `--spec /dev/null` fails fast instead of
// hitting the server.
func readManifest(stdin io.Reader, path string) ([]byte, error) {
	raw, err := readManifestBytes(stdin, path)
	if err != nil {
		return nil, err
	}
	return expandManifestEnv(raw)
}

// acceptFileAliasFor makes --file a second spelling of --spec on cmd. --spec
// stays canonical in help output because it is doctl's word for a declarative
// file (apps, dedicated-inference); --file and -f exist because kubectl,
// compose and planoai trained that muscle memory.
func acceptFileAliasFor(cmd *Command) {
	acceptFlagAlias(cmd, "file", doctl.ArgAgentSpec)
}

// acceptFlagAlias makes --alias a second spelling of --canonical on cmd. The
// alias is not registered, so help output and required-flag checks only ever
// see the canonical flag. A flag set has one normalize function, so each call
// wraps the previous one and a command can take several aliases.
func acceptFlagAlias(cmd *Command, alias, canonical string) {
	prev := cmd.Flags().GetNormalizeFunc()
	cmd.Flags().SetNormalizeFunc(func(f *pflag.FlagSet, name string) pflag.NormalizedName {
		if name == alias {
			name = canonical
		}
		return prev(f, name)
	})
}

// manifestFileNames are the files start/run/validate look for in the working
// directory when the manifest is not named explicitly. agents.yaml is the
// conventional name used throughout the docs.
var manifestFileNames = []string{"agents.yaml", "agents.yml"}

// manifestConfigString reads a command flag from viper without LiveConfig's
// required-flag enforcement. A stale required.agents.*.spec mark (from an
// older doctl or user config) must not block positional paths or discovery.
func manifestConfigString(ns, key string) string {
	if ns != "" {
		key = ns + "." + key
	}
	return viper.GetString(key)
}

// agentFlagChanged reports whether name was set on this invocation. Prefer
// cobra's Changed (covers -f / --file aliases) when a Command is attached;
// fall back to Doit.IsSet for unit tests that stub flags via TestConfig.Set.
// Values left in config.yaml by older writeConfig calls must not count
// (MARSOHS-1671).
func agentFlagChanged(c *CmdConfig, name string) bool {
	if c == nil {
		return false
	}
	if c.Command != nil {
		return c.Command.Flags().Changed(name)
	}
	return c.Doit != nil && c.Doit.IsSet(name)
}

// invocationString returns a string flag only when it was set on this
// invocation. Stale config.yaml values are ignored.
func invocationString(c *CmdConfig, key string) (string, error) {
	if !agentFlagChanged(c, key) {
		return "", nil
	}
	return configStringWithoutRequired(c, key)
}

// invocationStringSlice is the slice equivalent of invocationString.
func invocationStringSlice(c *CmdConfig, key string) ([]string, error) {
	if !agentFlagChanged(c, key) {
		return nil, nil
	}
	return c.Doit.GetStringSlice(c.NS, key)
}

// namedManifestPath returns the manifest the user named explicitly, either
// with --spec (also spelled -f / --file) or as a positional path. An empty
// result means they named none, which leaves the caller free to fall back to
// discoverManifestFile — but only once it knows no other source (--harness,
// --from-config) was selected.
func namedManifestPath(c *CmdConfig) (string, error) {
	spec, err := invocationString(c, doctl.ArgAgentSpec)
	if err != nil {
		return "", err
	}
	spec = strings.TrimSpace(spec)

	if len(c.Args) > 1 {
		return "", fmt.Errorf("expected at most one manifest path, got %d", len(c.Args))
	}
	arg := ""
	if len(c.Args) == 1 {
		arg = strings.TrimSpace(c.Args[0])
	}

	switch {
	case spec != "" && arg != "":
		return "", fmt.Errorf("manifest given twice, as --%s %s and as %s; pass it one way", doctl.ArgAgentSpec, spec, arg)
	case spec != "":
		return spec, nil
	default:
		return arg, nil
	}
}

// configStringWithoutRequired reads a flag value without LiveConfig's required
// enforcement. A stale required.agents.*.spec viper mark must not block
// positional paths or ./agents.yaml discovery when --spec was not provided.
func configStringWithoutRequired(c *CmdConfig, key string) (string, error) {
	if _, ok := c.Doit.(*doctl.TestConfig); ok {
		return c.Doit.GetString(c.NS, key)
	}
	return manifestConfigString(c.NS, key), nil
}

// discoverManifestFile returns the conventional manifest in the working
// directory, or "" when there is none.
func discoverManifestFile() string {
	for _, name := range manifestFileNames {
		if info, err := os.Stat(name); err == nil && info.Mode().IsRegular() {
			return name
		}
	}
	return ""
}

// noticeDiscoveredManifest names an implicitly chosen manifest, so a run never
// reads a file the user did not mention. It goes to stdout, so it is suppressed
// whenever stdout has to stay parseable: -o json, or a column table.
func noticeDiscoveredManifest(c *CmdConfig, path string, discovered bool) {
	if discovered && !agentStructuredOutput(c) {
		notice("using %s", path)
	}
}

// missingManifestErr is the "nothing to start from" message, listing every way
// to name a manifest rather than only the flag.
func missingManifestErr() error {
	return fmt.Errorf("no manifest given: pass a path (or --%s), add %s to this directory, or use --%s / --%s",
		doctl.ArgAgentSpec, manifestFileNames[0], doctl.ArgAgentHarness, doctl.ArgAgentFromConfig)
}

// isInteractiveTerminal reports whether both ends of the session TUI are wired
// to a real terminal. A var so tests can exercise the attach path, which is
// never reachable otherwise: `go test` hands the process pipes, not a tty.
var isInteractiveTerminal = func() bool {
	return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stdout.Fd()))
}

// readManifestBytes loads the spec file without env expansion. Used by start
// so OpenAI orchestration can mint ENV_ID before ${...} resolution.
func readManifestBytes(stdin io.Reader, path string) ([]byte, error) {
	var src io.Reader
	if path == "-" && stdin != nil {
		src = stdin
	} else {
		f, err := os.Open(path)
		if err != nil {
			if os.IsNotExist(err) {
				return nil, fmt.Errorf("opening manifest: %s does not exist", path)
			}
			return nil, fmt.Errorf("opening manifest: %w", err)
		}
		defer f.Close()
		src = f
	}

	raw, err := io.ReadAll(src)
	if err != nil {
		return nil, fmt.Errorf("reading manifest: %w", err)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil, fmt.Errorf("manifest is empty")
	}
	return raw, nil
}

// manifestEnvRef matches ${VAR} env references and their $${VAR} escape form.
// Only the strict braced form expands: bare $VAR is left alone so shell
// snippets embedded in manifests (skills instructions, prompts) survive.
var manifestEnvRef = regexp.MustCompile(`\$?\$\{[A-Za-z_][A-Za-z0-9_]*\}`)

// expandManifestEnv resolves ${VAR} references in the manifest against the
// local environment before the manifest is sent to the server. $${VAR}
// escapes to a literal ${VAR}. Missing variables are collected interactively
// when stdin/stdout are a TTY; otherwise they error with a clear instruction.
func expandManifestEnv(manifest []byte) ([]byte, error) {
	return expandManifestEnvCollect(manifest, manifestFromOperator, os.LookupEnv)
}

func envLookupWithOverlay(overlay map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		if overlay != nil {
			if v, ok := overlay[name]; ok {
				return v, true
			}
		}
		return os.LookupEnv(name)
	}
}

func withServerProvidedOverlay(base, overlay map[string]string) map[string]string {
	out := mergeStringMaps(base, overlay)
	for k, v := range overlay {
		if serverProvidedEnvPlaceholders[k] {
			out[k] = v
		}
	}
	return out
}

// mergeStringMaps copies maps in order; later entries win. Empty values are
// skipped so a blank overlay cannot hide a real secret.
func mergeStringMaps(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			if strings.TrimSpace(v) == "" {
				continue
			}
			out[k] = v
		}
	}
	return out
}

func expandManifestEnvLookup(manifest []byte, lookup func(string) (string, bool)) ([]byte, error) {
	var missing []string
	seen := map[string]bool{}
	out := manifestEnvRef.ReplaceAllFunc(manifest, func(m []byte) []byte {
		if bytes.HasPrefix(m, []byte("$$")) {
			return m[1:] // $${VAR} -> literal ${VAR}
		}
		name := string(m[2 : len(m)-1])
		val, ok := lookup(name)
		if !ok {
			if !seen[name] {
				seen[name] = true
				missing = append(missing, name)
			}
			return m
		}
		return []byte(val)
	})
	if len(missing) > 0 {
		return nil, fmt.Errorf("manifest references environment variable(s) not set locally: %s (escape a literal with $${...})", strings.Join(missing, ", "))
	}
	return out, nil
}

// manifestUsesLegacyEnvelope reports whether the manifest is written in the
// deprecated `agents.digitalocean.com/v1alpha1` envelope format. Detection
// matches the server's routing rule: a top-level `apiVersion` key selects the
// legacy parser; its absence selects the flat format. Unparsable YAML returns
// false — the server will produce the authoritative error.
func manifestUsesLegacyEnvelope(manifest []byte) bool {
	var doc map[string]any
	if err := yaml.Unmarshal(manifest, &doc); err != nil {
		return false
	}
	_, ok := doc["apiVersion"]
	return ok
}

// injectManifestName sets the session name on the manifest: top-level `name`
// for flat manifests, `metadata.name` for legacy envelope ones. An empty name
// returns the manifest unchanged so the server can auto-generate one. The
// server still owns full manifest validation (including name syntax); this only
// wires the --name convenience flag into the YAML the server parses.
func injectManifestName(manifest []byte, name string) ([]byte, error) {
	if name == "" {
		return manifest, nil
	}

	var doc map[string]any
	if err := yaml.Unmarshal(manifest, &doc); err != nil {
		return nil, fmt.Errorf("parsing manifest to apply --name: %w", err)
	}
	if doc == nil {
		doc = map[string]any{}
	}

	if _, legacy := doc["apiVersion"]; legacy {
		// yaml.v2 decodes nested mappings as map[any]any.
		meta, ok := doc["metadata"].(map[any]any)
		if !ok {
			meta = map[any]any{}
		}
		meta["name"] = name
		doc["metadata"] = meta
	} else {
		doc["name"] = name
	}

	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("applying --name to manifest: %w", err)
	}
	return out, nil
}

// RunAgentsList lists hosted agent sessions visible to the caller.
func RunAgentsList(c *CmdConfig) error {
	opt, err := agentsListOptions(c)
	if err != nil {
		return err
	}
	sessions, nextPageToken, err := c.HostedAgents().ListSessions(opt)
	if err != nil {
		return err
	}
	pausedBy, err := c.Doit.GetString(c.NS, doctl.ArgAgentPausedBy)
	if err != nil {
		return err
	}
	sessions = filterByPauseReason(sessions, pausedBy)
	if agentStructuredOutput(c) {
		if err := c.Display(&displayers.HostedAgentSession{Sessions: sessions}); err != nil {
			return err
		}
		if nextPageToken != "" {
			fmt.Fprintf(os.Stderr, "Next page token: %s\n", nextPageToken)
		}
		return nil
	}

	stylingEnabled = detectStyling()
	// A list is single-region: it shows the rows held by the region it was
	// addressed to, and never merges regions. Saying which one is the
	// difference between "no sessions" and "no sessions here".
	fmt.Fprintln(c.Out, colorize("Region: "+resolvedAgentRegion(), colMuted))
	printSessionsList(c.Out, sessions)
	if nextPageToken != "" {
		fmt.Fprintf(c.Out, "\n%s %s\n", colorize("Next page token:", colMuted), nextPageToken)
	}
	return nil
}

func agentsListOptions(c *CmdConfig) (*godo.HostedAgentSessionListOptions, error) {
	pageSize, err := c.Doit.GetInt(c.NS, doctl.ArgAgentPageSize)
	if err != nil {
		return nil, err
	}
	pageToken, err := c.Doit.GetString(c.NS, doctl.ArgAgentPageToken)
	if err != nil {
		return nil, err
	}
	status, err := c.Doit.GetString(c.NS, doctl.ArgAgentStatus)
	if err != nil {
		return nil, err
	}
	name, err := c.Doit.GetString(c.NS, doctl.ArgAgentName)
	if err != nil {
		return nil, err
	}
	parentRef, err := c.Doit.GetString(c.NS, doctl.ArgAgentParentSessionID)
	if err != nil {
		return nil, err
	}
	pausedBy, err := c.Doit.GetString(c.NS, doctl.ArgAgentPausedBy)
	if err != nil {
		return nil, err
	}
	if pausedBy != "" {
		// A pause reason only exists on paused sessions, so asking for one
		// alongside a different status can never match anything.
		pausedStatus := string(godo.HostedAgentSessionStatusPaused)
		if status != "" && !strings.EqualFold(status, pausedStatus) {
			return nil, fmt.Errorf("--%s only applies to paused sessions, so it cannot be combined with --%s %s",
				doctl.ArgAgentPausedBy, doctl.ArgAgentStatus, status)
		}
		status = pausedStatus
	}
	var parentSessionID string
	if parentRef != "" {
		parentSessionID, err = resolveSessionRef(c.HostedAgents(), parentRef)
		if err != nil {
			return nil, err
		}
	}
	if pageSize == 0 && pageToken == "" && status == "" && name == "" && parentSessionID == "" {
		return nil, nil
	}
	opt := &godo.HostedAgentSessionListOptions{}
	if pageSize > 0 {
		opt.PageSize = pageSize
	}
	if pageToken != "" {
		opt.PageToken = pageToken
	}
	if status != "" {
		opt.Status = godo.HostedAgentSessionStatus(status)
	}
	if name != "" {
		opt.Name = name
	}
	if parentSessionID != "" {
		opt.ParentSessionID = parentSessionID
	}
	return opt, nil
}

// sessionIDPrefix is a legacy/opaque session-ID prefix. Session IDs are
// canonically UUIDs, but we also accept this prefix defensively.
const sessionIDPrefix = "sess_"

// sessionUUIDRe matches the canonical hosted-agent session ID format (a UUID,
// e.g. 019f275e-96dc-7ea0-98bd-9ecf2a0834c3). It lets us tell an ID from a
// human-supplied session name without an API round-trip.
var sessionUUIDRe = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// looksLikeSessionID reports whether ref is already a session ID rather than a
// name, so it can be used directly without a name lookup.
func looksLikeSessionID(ref string) bool {
	return sessionUUIDRe.MatchString(ref) || strings.HasPrefix(ref, sessionIDPrefix)
}

// terminalSessionStatuses are the lifecycle states in which a session no longer
// owns its name (the name is freed for reuse). They're excluded from name
// resolution so a destroyed session can't shadow a live one that reused the name.
func isTerminalSessionStatus(s godo.HostedAgentSessionStatus) bool {
	switch s {
	case godo.HostedAgentSessionStatusDestroying,
		godo.HostedAgentSessionStatusDestroyed,
		godo.HostedAgentSessionStatusFailed:
		return true
	default:
		return false
	}
}

// humanSessionStatus renders a session status for display in plain-English
// messages, e.g. SESSION_STATUS_DESTROYED -> "destroyed". Table output
// (agents list/get) keeps the raw enum value; this is only for prose.
func humanSessionStatus(s godo.HostedAgentSessionStatus) string {
	return strings.ToLower(strings.TrimPrefix(string(s), "SESSION_STATUS_"))
}

// resolveSessionRef turns a user-supplied session reference into a session ID.
// References that already look like an ID (a UUID) are returned unchanged with
// no API call, so existing scripts keep working with no added latency.
func resolveSessionRef(svc do.HostedAgentsService, ref string) (string, error) {
	if ref == "" {
		return "", errors.New("a session ID or name is required")
	}
	if looksLikeSessionID(ref) {
		return ref, nil
	}

	sessions, _, err := svc.ListSessions(&godo.HostedAgentSessionListOptions{Name: ref})
	if err != nil {
		return "", fmt.Errorf("resolving session name %q: %w", ref, err)
	}

	// The name filter is case-insensitive server-side; mirror that here while
	// keeping only exact (not fuzzy/substring) matches, and drop terminal
	// sessions whose name has been freed for reuse.
	live := make([]do.HostedAgentSession, 0, len(sessions))
	for _, s := range sessions {
		if strings.EqualFold(s.Name, ref) && !isTerminalSessionStatus(s.Status) {
			live = append(live, s)
		}
	}

	switch len(live) {
	case 0:
		return "", fmt.Errorf("no agent session goes by the name %q; pass a session ID or run `doctl harness-runtime list` to see available sessions", ref)
	case 1:
		return live[0].SessionID, nil
	default:
		ids := make([]string, 0, len(live))
		for _, m := range live {
			ids = append(ids, m.SessionID)
		}
		return "", fmt.Errorf("many agent sessions go by the name %q, they have the following IDs: %s", ref, strings.Join(ids, ", "))
	}
}

// rejectBoolFlagValueAsArg catches `--flag false`, which pflag does not read as
// a value: boolean flags only take one attached with `=`, so the flag becomes
// true and the literal becomes a positional argument. Left alone that surfaces
// as "too many arguments" on `update`, and worse on `launch`, where the stray
// `false` is taken for a session name and doctl reports no such session.
//
// The check looks at os.Args (as IsSet already does) for the bare flag followed
// immediately by a boolean literal, which is precisely the misparse. Matching on
// c.Args instead would misfire on a session legitimately named "1" or "false".
func rejectBoolFlagValueAsArg(c *CmdConfig, flag string) error {
	if !c.Doit.IsSet(flag) {
		return nil
	}
	token := "--" + flag
	for i, arg := range os.Args {
		if arg != token || i+1 >= len(os.Args) {
			continue
		}
		next := os.Args[i+1]
		switch strings.ToLower(next) {
		case "true", "false", "1", "0":
			return fmt.Errorf("--%s is a boolean flag, so its value has to be attached with an equals sign: --%s=%s. Written as `--%s %s` it sets the flag to true and leaves %q behind as an argument",
				flag, flag, strings.ToLower(next), flag, next, next)
		}
	}
	return nil
}

// sessionIDArg validates that exactly one positional argument was supplied and
// resolves it (either a session ID or a session name) to a session ID.
func sessionIDArg(c *CmdConfig) (string, error) {
	if err := ensureOneArg(c); err != nil {
		return "", err
	}
	return resolveSessionRef(c.HostedAgents(), c.Args[0])
}

// agentBoundSessionWarnOut is stderr so a warning never mixes into json output.
var agentBoundSessionWarnOut io.Writer = os.Stderr

// lookupBoundTrigger is the by-session read warnBoundReuseSession uses.
// A miss is not a failure: the command the user asked for still runs.
var lookupBoundTrigger = func(c *CmdConfig, sessionID string) (*do.HostedAgentTrigger, error) {
	if c == nil || c.HostedAgentTriggers == nil {
		return nil, errors.New("triggers unavailable")
	}
	return c.HostedAgentTriggers().GetBySession(sessionID)
}

// warnBoundReuseSession tells the user this session is the one a reuse trigger
// fires into. A 404, a lookup error, a fresh trigger, or a different bound
// session prints nothing and never fails the command.
func warnBoundReuseSession(c *CmdConfig, sessionID string) {
	trig, err := lookupBoundTrigger(c, sessionID)
	if err != nil || trig == nil || trig.HostedAgentTrigger == nil {
		return
	}
	if trig.SessionMode != godo.HostedAgentTriggerSessionModeReuse {
		return
	}
	if strings.TrimSpace(trig.BoundSessionID) != sessionID {
		return
	}
	name := strings.TrimSpace(trig.Name)
	if name == "" {
		name = trig.TriggerID
	}
	fmt.Fprintf(agentBoundSessionWarnOut, "Warning: session %s is bound to reuse trigger %s. Resuming, stopping, or prompting it can interrupt a firing that is waiting for this session to pause.\n", sessionID, name)
}

// RunAgentsShow prints one session.
func RunAgentsShow(c *CmdConfig) error {
	sessionID, err := sessionIDArg(c)
	if err != nil {
		return err
	}
	sess, err := c.HostedAgents().GetSession(sessionID)
	if err != nil {
		return err
	}
	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentSession{Sessions: []do.HostedAgentSession{*sess}, Single: true})
	}
	stylingEnabled = detectStyling()
	printSessionShowCard(c.Out, sess)
	return nil
}

// RunAgentsDestroy tears down a session (CLI: `doctl harness-runtime remove`,
// with aliases `destroy` and `rm`).
func RunAgentsDestroy(c *CmdConfig) error {
	sessionID, err := sessionIDArg(c)
	if err != nil {
		return err
	}
	if err := c.HostedAgents().DestroySession(sessionID); err != nil {
		return err
	}
	stylingEnabled = detectStyling()
	printAgentSuccess(c.Out, fmt.Sprintf("Session %s removed", sessionID))
	return nil
}

// RunAgentsPause pauses a session.
func RunAgentsPause(c *CmdConfig) error {
	sessionID, err := sessionIDArg(c)
	if err != nil {
		return err
	}
	if err := c.HostedAgents().PauseSession(sessionID); err != nil {
		return err
	}
	stylingEnabled = detectStyling()
	printAgentSuccess(c.Out, fmt.Sprintf("Session %s paused", sessionID))
	return nil
}

// RunAgentsCancel stops the turn a session's agent is running, leaving the
// session up for the next prompt. Nothing running is an answer, not a
// failure, so a script can cancel unconditionally; an agent that cannot
// cancel is a failure, because the turn it was asked to stop keeps going.
func RunAgentsCancel(c *CmdConfig) error {
	sessionID, err := sessionIDArg(c)
	if err != nil {
		return err
	}
	warnBoundReuseSession(c, sessionID)
	runID, err := c.Doit.GetString(c.NS, doctl.ArgAgentCancelRunID)
	if err != nil {
		return err
	}
	runID = strings.TrimSpace(runID)
	res, err := c.HostedAgents().CancelTurn(sessionID, runID)
	if err != nil {
		return beautifyAgentError(err)
	}
	if agentStructuredOutput(c) {
		if err := c.Display(&displayers.HostedAgentCancel{
			SessionID: sessionID,
			RunID:     res.RunID,
			Outcome:   string(res.Outcome),
		}); err != nil {
			return err
		}
		if res.Outcome == do.HostedAgentCancelTurnUnsupported {
			return fmt.Errorf("this session's agent can't cancel a turn; it keeps running")
		}
		return nil
	}
	stylingEnabled = detectStyling()
	switch res.Outcome {
	case do.HostedAgentCancelTurnAcked:
		printAgentSuccess(c.Out, fmt.Sprintf("Cancelled run %s on session %s; the session is ready for the next prompt", res.RunID, sessionID))
		return nil
	case do.HostedAgentCancelTurnNoTurn:
		if runID != "" {
			fmt.Fprintf(c.Out, "Run %s is not running on session %s; nothing to cancel\n", runID, sessionID)
		} else {
			fmt.Fprintf(c.Out, "Nothing is running on session %s; nothing to cancel\n", sessionID)
		}
		return nil
	case do.HostedAgentCancelTurnUnsupported:
		return fmt.Errorf("this session's agent can't cancel a turn; it keeps running (`%s pause %s` stops the microVM instead)", agentCLI, sessionID)
	default:
		return fmt.Errorf("unexpected cancel outcome %q", res.Outcome)
	}
}

// RunAgentsResume resumes a paused session.
func RunAgentsResume(c *CmdConfig) error {
	sessionID, err := sessionIDArg(c)
	if err != nil {
		return err
	}
	warnBoundReuseSession(c, sessionID)
	svc := c.HostedAgents()
	sess, err := svc.GetSession(sessionID)
	if err != nil {
		return err
	}
	if sess.Status != godo.HostedAgentSessionStatusPaused {
		return fmt.Errorf("session %s is %s, not paused; there is nothing to resume", sessionID, humanSessionStatus(sess.Status))
	}
	stylingEnabled = detectStyling()
	prog := newStageProgress(wakeStderr)
	defer prog.stop()
	if _, err := wakeSessionWithProgress(context.Background(), svc, sessionID, prog); err != nil {
		return err
	}
	printAgentSuccess(c.Out, fmt.Sprintf("Session %s resumed", sessionID))
	return nil
}

// RunAgentsUpdate patches session-scoped settings on an existing session. Only
// flags the user actually passed are sent, so the command can grow alongside
// the server's patchable set without ever clobbering a field by omission.
func RunAgentsUpdate(c *CmdConfig) error {
	if err := rejectBoolFlagValueAsArg(c, doctl.ArgAgentResumeOnTopoff); err != nil {
		return err
	}
	if err := rejectBoolFlagValueAsArg(c, doctl.ArgAgentKeepWarm); err != nil {
		return err
	}
	sessionID, err := sessionIDArg(c)
	if err != nil {
		return err
	}

	if agentFlagChanged(c, doctl.ArgAgentEffort) {
		for _, other := range []string{doctl.ArgAgentSpec, doctl.ArgAgentResumeOnTopoff, doctl.ArgAgentName, doctl.ArgAgentKeepWarm} {
			if agentFlagChanged(c, other) {
				return fmt.Errorf("--%s and --%s cannot be combined; run them as two updates",
					doctl.ArgAgentEffort, other)
			}
		}
		level, err := c.Doit.GetString(c.NS, doctl.ArgAgentEffort)
		if err != nil {
			return err
		}
		effort, err := agentEffortValue(level)
		if err != nil {
			return err
		}
		return applyAgentsConfigUpdate(c, sessionID, &godo.HostedAgentSessionConfigUpdateRequest{ReasoningEffort: &effort})
	}

	if agentFlagChanged(c, doctl.ArgAgentSpec) {
		for _, setting := range []string{doctl.ArgAgentResumeOnTopoff, doctl.ArgAgentName, doctl.ArgAgentKeepWarm} {
			if agentFlagChanged(c, setting) {
				return fmt.Errorf("--%s and --%s cannot be combined; run them as two updates",
					doctl.ArgAgentSpec, setting)
			}
		}
		return runAgentsUpdateConfig(c, sessionID)
	}

	update, err := agentSessionUpdateRequest(c)
	if err != nil {
		return err
	}

	sess, err := c.HostedAgents().UpdateSession(sessionID, update)
	if err != nil {
		return err
	}
	if sess == nil || sess.HostedAgentSession == nil {
		return errors.New("session update returned no session")
	}
	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentSession{Sessions: []do.HostedAgentSession{*sess}, Single: true})
	}

	stylingEnabled = detectStyling()
	// State the resulting consent explicitly. The show card only renders its
	// top-off row when the consent is granted, so on a revoke the card alone
	// would confirm nothing at all.
	if update.ResumeOnTopoff != nil {
		if *update.ResumeOnTopoff {
			printAgentSuccess(c.Out, fmt.Sprintf("Session %s will resume automatically after a balance top-off", displaySessionRef(sess)))
		} else {
			printAgentSuccess(c.Out, fmt.Sprintf("Session %s will no longer resume automatically after a balance top-off", displaySessionRef(sess)))
		}
	}
	if update.Name != nil {
		printAgentSuccess(c.Out, fmt.Sprintf("Session renamed to %s", *update.Name))
	}
	// Same reason as the top-off line: the card says nothing about an
	// exemption that was just turned off.
	if update.KeepWarm != nil {
		if *update.KeepWarm {
			printAgentSuccess(c.Out, fmt.Sprintf("Session %s is exempt from idle auto-pause", displaySessionRef(sess)))
		} else {
			printAgentSuccess(c.Out, fmt.Sprintf("Session %s pauses again after its idle timeout", displaySessionRef(sess)))
		}
	}
	printSessionShowCard(c.Out, sess)
	return nil
}

// runAgentsUpdateConfig sends a partial manifest (tools, env, secrets, egress,
// permissions, skills) to the session and, unless told not to, waits for the
// server to finish applying it.
func runAgentsUpdateConfig(c *CmdConfig, sessionID string) error {
	path, err := c.Doit.GetString(c.NS, doctl.ArgAgentSpec)
	if err != nil {
		return err
	}
	manifest, err := readManifest(os.Stdin, path)
	if err != nil {
		return err
	}
	return applyAgentsConfigUpdate(c, sessionID, &godo.HostedAgentSessionConfigUpdateRequest{ManifestYAML: string(manifest)})
}

// agentEffortLevels are the reasoning effort levels `update --effort` takes.
var agentEffortLevels = []string{"low", "medium", "high", "xhigh", "max"}

// agentEffortFlagDesc is the help text of `update --effort`.
var agentEffortFlagDesc = "Reasoning effort of the session: one of " + strings.Join(agentEffortLevels, ", ") +
	`, or "default" to clear it so the agent runs its own default. Applied to the running agent as a live update, ` +
	"so it waits for an idle session and needs no restart. Only claude-code sessions take it for now, and it does not take none or minimal. Mutually exclusive with --spec, --resume-on-topoff, --name and --keep-warm."

// agentEffortValue maps the --effort flag to the value the API takes: a level
// as it is, "default" as the empty string that clears the effort.
func agentEffortValue(level string) (string, error) {
	level = strings.ToLower(strings.TrimSpace(level))
	if level == "default" {
		return "", nil
	}
	for _, l := range agentEffortLevels {
		if l == level {
			return level, nil
		}
	}
	return "", fmt.Errorf("--%s must be one of %s, or \"default\" to clear it", doctl.ArgAgentEffort, strings.Join(agentEffortLevels, ", "))
}

// applyAgentsConfigUpdate sends one config update to the session and, unless
// told not to, waits for the server to finish applying it.
func applyAgentsConfigUpdate(c *CmdConfig, sessionID string, req *godo.HostedAgentSessionConfigUpdateRequest) error {
	res, err := c.HostedAgents().UpdateSessionConfig(sessionID, req)
	if err != nil {
		return err
	}
	if res == nil || res.Session == nil {
		return errors.New("session config update returned no session")
	}
	sess := &do.HostedAgentSession{HostedAgentSession: res.Session}

	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentSession{Sessions: []do.HostedAgentSession{*sess}, Single: true})
	}

	stylingEnabled = detectStyling()
	for _, w := range res.Warnings {
		fmt.Fprintf(c.Out, "%s %s\n", colorize("!", colWarning), w)
	}

	if res.Outcome == godo.HostedAgentSessionConfigUpdateOutcomeUnchanged {
		fmt.Fprintf(c.Out, "%s Session %s: nothing to change\n", colorize("·", colMuted), displaySessionRef(sess))
		printSessionShowCard(c.Out, sess)
		return nil
	}

	noWait, err := c.Doit.GetBool(c.NS, doctl.ArgAgentNoWait)
	if err != nil {
		return err
	}
	if noWait {
		printAgentSuccess(c.Out, fmt.Sprintf("Config update accepted for session %s; it is applying (check with `%s show %s`)",
			displaySessionRef(sess), agentCLI, displaySessionRef(sess)))
		printSessionShowCard(c.Out, sess)
		return nil
	}

	wait := runWaitTimeout
	if waitSec, err := c.Doit.GetInt(c.NS, doctl.ArgAgentWaitTimeout); err == nil && waitSec > 0 {
		wait = time.Duration(waitSec) * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()

	prog := newCreationProgress(c.Out)
	defer prog.stop()
	final, err := waitForSessionConfigUpdate(ctx, c.HostedAgents(), sessionID, prog)
	if err != nil {
		return err
	}

	summary := configChangesSummary(res.Session.Update)
	if summary == "" {
		summary = configChangesSummary(final.Update)
	}
	msg := fmt.Sprintf("Session %s updated", displaySessionRef(final))
	if summary != "" {
		msg += ": " + summary
	}
	printAgentSuccess(c.Out, msg)
	printSessionShowCard(c.Out, final)
	return nil
}

// agentSessionUpdateRequest builds the PATCH body from the flags that were
// actually passed. Reading GetBool unconditionally would send resume_on_topoff
// on every call and silently revoke a consent the user never mentioned, so
// each field is gated on IsSet.
func agentSessionUpdateRequest(c *CmdConfig) (*godo.HostedAgentSessionUpdateRequest, error) {
	update := &godo.HostedAgentSessionUpdateRequest{}
	if c.Doit.IsSet(doctl.ArgAgentResumeOnTopoff) {
		resumeOnTopoff, err := c.Doit.GetBool(c.NS, doctl.ArgAgentResumeOnTopoff)
		if err != nil {
			return nil, err
		}
		update.ResumeOnTopoff = &resumeOnTopoff
	}
	if c.Doit.IsSet(doctl.ArgAgentName) {
		name, err := c.Doit.GetString(c.NS, doctl.ArgAgentName)
		if err != nil {
			return nil, err
		}
		update.Name = &name
	}
	if c.Doit.IsSet(doctl.ArgAgentKeepWarm) {
		keepWarm, err := c.Doit.GetBool(c.NS, doctl.ArgAgentKeepWarm)
		if err != nil {
			return nil, err
		}
		update.KeepWarm = &keepWarm
	}
	if update.ResumeOnTopoff == nil && update.Name == nil && update.KeepWarm == nil {
		// The server answers an empty body with a 400, so say what to pass
		// instead of forwarding a request that cannot succeed.
		return nil, fmt.Errorf("nothing to update: pass --%s (or --%s=false to revoke), --%s to rename the session, --%s (or --%s=false), or --%s to change tools, env, secrets, permissions or skills",
			doctl.ArgAgentResumeOnTopoff, doctl.ArgAgentResumeOnTopoff, doctl.ArgAgentName,
			doctl.ArgAgentKeepWarm, doctl.ArgAgentKeepWarm, doctl.ArgAgentSpec)
	}
	return update, nil
}

// agentProviderAuthStatusSuccess is the connect-flow status harness-api returns
// once the team's authorization handle is persisted (matches oauth_connect.go).
const agentProviderAuthStatusSuccess = "success"

// agentsAuthPollInterval is how often the connect poll endpoint is checked while
// waiting for the browser authorization to complete. A package var so tests can
// shorten it.
var agentsAuthPollInterval = 2 * time.Second

// agentsAuthExpiryGrace extends an authorization wait past the server's
// expires_at. It absorbs client/server clock skew and gives the poll after
// expiry the chance to report the server's own terminal status.
var agentsAuthExpiryGrace = 30 * time.Second

// agentsAuthMaxWait bounds an authorization wait when the server sent no
// expires_at.
var agentsAuthMaxWait = 15 * time.Minute

// authWaitDeadline bounds an authorization wait by the server's expires_at plus
// agentsAuthExpiryGrace, or by agentsAuthMaxWait when the server sent none. An
// expiry already in the past (e.g. a skewed client clock) still leaves the grace
// to poll in.
func authWaitDeadline(expiresAt *godo.Timestamp, now time.Time) time.Time {
	if expiresAt == nil || expiresAt.IsZero() {
		return now.Add(agentsAuthMaxWait)
	}
	end := expiresAt.Time
	if end.Before(now) {
		end = now
	}
	return end.Add(agentsAuthExpiryGrace)
}

// RunAgentsAuth connects an external provider (e.g. github) for the caller's
// team via the harness-api connect flow. It starts (or resumes) the flow, opens
// the browser authorization URL, then polls until the handle is authorized.
func RunAgentsAuth(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	provider := strings.ToLower(strings.TrimSpace(c.Args[0]))
	if provider == "" {
		return errors.New("a provider is required, e.g. `doctl harness-runtime auth github`")
	}
	noBrowser, err := c.Doit.GetBool(c.NS, doctl.ArgAgentAuthNoBrowser)
	if err != nil {
		return err
	}
	noWait, err := c.Doit.GetBool(c.NS, doctl.ArgAgentAuthNoWait)
	if err != nil {
		return err
	}

	svc := c.HostedAgents()
	start, err := svc.StartProviderAuth(provider)
	if err != nil {
		return err
	}
	return completeProviderAuth(c, svc, provider, start, noBrowser, noWait)
}

// completeProviderAuth finishes a StartProviderAuth response: success, browser
// connect card, and optional poll until authorized.
func completeProviderAuth(c *CmdConfig, svc do.HostedAgentsService, provider string, start *godo.HostedAgentProviderAuthStart, noBrowser, noWait bool) error {
	if start == nil {
		return fmt.Errorf("empty provider auth response for %s", provider)
	}
	if strings.EqualFold(start.Status, agentProviderAuthStatusSuccess) {
		stylingEnabled = detectStyling()
		printAgentSuccess(c.Out, fmt.Sprintf("%s is already connected for your team", provider))
		return nil
	}
	if start.ConnectURL == "" {
		return fmt.Errorf("harness-api returned status %q with no authorization URL", start.Status)
	}

	stylingEnabled = detectStyling()
	var body strings.Builder
	fmt.Fprintf(&body, "%s\n\n", boldColor("Connect "+provider, colHighlight))
	body.WriteString(cardRow("URL", start.ConnectURL))
	if start.VerificationCode != "" {
		body.WriteString(cardRow("Code", boldColor(start.VerificationCode, colHighlight)))
	}
	renderAgentCard(c.Out, body.String())
	if !noBrowser {
		if berr := browser.OpenURL(start.ConnectURL); berr != nil {
			warn("could not open a browser automatically; open the URL above manually: %v", berr)
		}
	}

	if noWait || start.PollURL == "" {
		printAgentSuccess(c.Out, fmt.Sprintf("Re-run `doctl harness-runtime auth %s` after authorizing to confirm the connection", provider))
		return nil
	}

	// SIGTERM alongside SIGINT so the wait loop exits cleanly under a process
	// manager or plain `kill`, not only on Ctrl-C.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	ctx, cancelDeadline := context.WithDeadline(ctx, authWaitDeadline(start.ExpiresAt, time.Now()))
	defer cancelDeadline()

	fmt.Fprintln(c.Out, "Waiting for authorization to complete... (Ctrl-C to stop)")
	for {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("authorization was not completed before it expired; re-run `doctl harness-runtime auth %s` to start again", provider)
			}
			return fmt.Errorf("stopped waiting; re-run `doctl harness-runtime auth %s` to check the connection later", provider)
		case <-time.After(agentsAuthPollInterval):
		}

		poll, err := svc.PollProviderAuth(provider, start.PollURL)
		if err != nil {
			return err
		}
		if strings.EqualFold(poll.Status, agentProviderAuthStatusSuccess) {
			printAgentSuccess(c.Out, fmt.Sprintf("%s connected successfully", provider))
			return nil
		}
	}
}

// maxWorkspaceTransferBytes is the hard cap for workspace transfers (OHS contract).
// Tests may lower this to avoid allocating a 50 GiB file on disk.
var maxWorkspaceTransferBytes int64 = 50 << 30 // 50 GiB

// workspaceObjectHTTPClient performs direct PUT/GET against presigned object
// URLs returned by the staged transfer APIs. No client timeout so large
// transfers are not cut off by an arbitrary deadline.
var workspaceObjectHTTPClient = &http.Client{}

// workspaceTransferPollInterval is how often GetTransfer is polled after commit
// (upload) or create (download). Tests may shorten this.
var workspaceTransferPollInterval = time.Second

// RunAgentsUpload sends a local file (or tar archive) into a session's
// workspace sandbox via the workspace transfer API. The SHA-256 of the payload
// is computed up front and forwarded so the guest can verify what it received.
func RunAgentsUpload(c *CmdConfig) error {
	sessionID, err := sessionIDArg(c)
	if err != nil {
		return err
	}

	workspacePath, err := c.Doit.GetString(c.NS, doctl.ArgAgentWorkspacePath)
	if err != nil {
		return err
	}
	localFile, err := c.Doit.GetString(c.NS, doctl.ArgAgentLocalFile)
	if err != nil {
		return err
	}
	isArchive, err := c.Doit.GetBool(c.NS, doctl.ArgAgentArchive)
	if err != nil {
		return err
	}

	return runWorkspaceUpload(c, sessionID, localFile, workspacePath, isArchive)
}

// runWorkspaceUpload validates and streams a local file (or tar archive) into
// a session's workspace sandbox. Shared by `doctl agents upload` and the
// interactive attach `/upload` command.
func runWorkspaceUpload(c *CmdConfig, sessionID, localFile, workspacePath string, isArchive bool) error {
	info, err := os.Stat(localFile)
	if err != nil {
		if os.IsNotExist(err) {
			return fmt.Errorf("opening upload file: %s does not exist", localFile)
		}
		return fmt.Errorf("opening upload file: %w", err)
	}
	if info.Size() > maxWorkspaceTransferBytes {
		return fmt.Errorf("upload file exceeds the workspace transfer limit of 50 GiB (%d bytes)", maxWorkspaceTransferBytes)
	}

	f, err := os.Open(localFile)
	if err != nil {
		return fmt.Errorf("opening upload file: %w", err)
	}
	defer f.Close()

	if isArchive {
		if err := validateArchiveUpload(f); err != nil {
			return err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			return fmt.Errorf("rewinding upload file: %w", err)
		}
	}

	// Hash the payload before sending so integrity can be verified end-to-end;
	// rewind afterward so the same bytes stream as the body / parts.
	sum, err := hashFile(f)
	if err != nil {
		return fmt.Errorf("hashing upload file: %w", err)
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return fmt.Errorf("rewinding upload file: %w", err)
	}

	return workspaceTransferUpload(c, sessionID, workspacePath, f, info.Size(), isArchive, sum)
}

// validateArchiveUpload checks that --archive payloads are an uncompressed tar
// the guest can extract. Gzip-wrapped archives (.tgz / .tar.gz) and other
// formats are rejected up front so users get a clear error instead of a late
// transfer failure.
func validateArchiveUpload(r io.Reader) error {
	br := bufio.NewReader(r)
	magic, err := br.Peek(2)
	if err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("reading archive: %w", err)
	}
	if len(magic) == 0 {
		return fmt.Errorf("--archive expects an uncompressed .tar file; file is empty")
	}
	if len(magic) >= 2 && magic[0] == 0x1f && magic[1] == 0x8b {
		return fmt.Errorf("--archive expects an uncompressed .tar file; got a gzip-compressed archive (.tgz / .tar.gz). Re-pack with `tar -cf archive.tar ...` (no -z) and retry")
	}
	if len(magic) >= 2 && magic[0] == 'P' && magic[1] == 'K' {
		return fmt.Errorf("--archive expects an uncompressed .tar file; got a zip archive. Re-pack with `tar -cf archive.tar ...` and retry")
	}

	tr := tar.NewReader(br)
	if _, err := tr.Next(); err != nil {
		if errors.Is(err, io.EOF) {
			// Two 512-byte zero blocks is a valid empty tar.
			return nil
		}
		return fmt.Errorf("--archive expects an uncompressed .tar file: %w", err)
	}
	return nil
}

// hashFile returns the hex-encoded SHA-256 of r, reading it to EOF.
func hashFile(r io.Reader) (string, error) {
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// workspacePartUploadURLBatchSize is how many part numbers doctl requests per
// CreatePartUploadURLs call. OHS supports batching; requesting one-by-one adds
// unnecessary round-trips for multi-GiB uploads.
const workspacePartUploadURLBatchSize = 32

// workspaceTransferUpload implements upload via /workspace/transfers:
// CreateTransfer → batched CreatePartUploadURLs + PUT → CommitTransfer → poll GetTransfer.
func workspaceTransferUpload(c *CmdConfig, sessionID, workspacePath string, f *os.File, size int64, isArchive bool, sha256hex string) error {
	svc := c.HostedAgents()
	create, err := svc.CreateWorkspaceTransfer(sessionID, &godo.HostedAgentWorkspaceTransferCreateRequest{
		Direction: godo.HostedAgentWorkspaceTransferDirectionUpload,
		Path:      workspacePath,
		IsArchive: isArchive,
		SizeBytes: size,
		SHA256:    sha256hex,
	})
	if err != nil {
		return err
	}
	if create.PartSize <= 0 {
		return fmt.Errorf("workspace transfer returned invalid part_size %d", create.PartSize)
	}

	transferID := create.TransferID
	cancel := func(reason string) {
		_, _ = svc.CancelWorkspaceTransfer(sessionID, transferID, &godo.HostedAgentWorkspaceTransferCancelRequest{Reason: reason})
	}

	totalParts := int((size + create.PartSize - 1) / create.PartSize)
	for startPart := 1; startPart <= totalParts; startPart += workspacePartUploadURLBatchSize {
		endPart := startPart + workspacePartUploadURLBatchSize - 1
		if endPart > totalParts {
			endPart = totalParts
		}
		partNumbers := make([]int, 0, endPart-startPart+1)
		for n := startPart; n <= endPart; n++ {
			partNumbers = append(partNumbers, n)
		}

		urlsByPart, err := workspacePartUploadURLs(svc, sessionID, transferID, partNumbers)
		if err != nil {
			cancel("failed to obtain part upload URLs")
			return fmt.Errorf("obtaining upload URLs for parts %d-%d: %w", startPart, endPart, err)
		}

		for partNumber := startPart; partNumber <= endPart; partNumber++ {
			offset := int64(partNumber-1) * create.PartSize
			partLen := create.PartSize
			if remaining := size - offset; remaining < partLen {
				partLen = remaining
			}
			section := io.NewSectionReader(f, offset, partLen)

			uploadURL := urlsByPart[partNumber]
			if uploadURL == "" {
				cancel("failed to obtain part upload URL")
				return fmt.Errorf("part upload URLs response missing part %d", partNumber)
			}
			if err := putWorkspaceObject(uploadURL, section, partLen); err != nil {
				// URL may have expired; refresh once and retry the same part.
				uploadURL, retryErr := workspacePartUploadURL(svc, sessionID, transferID, partNumber)
				if retryErr != nil {
					cancel("part upload failed")
					return fmt.Errorf("uploading part %d: %w (refresh URL: %v)", partNumber, err, retryErr)
				}
				if _, seekErr := section.Seek(0, io.SeekStart); seekErr != nil {
					cancel("part upload failed")
					return fmt.Errorf("rewinding part %d: %w", partNumber, seekErr)
				}
				if retryPut := putWorkspaceObject(uploadURL, section, partLen); retryPut != nil {
					cancel("part upload failed")
					return fmt.Errorf("uploading part %d: %w", partNumber, retryPut)
				}
			}
		}
	}

	if _, err := svc.CommitWorkspaceTransfer(sessionID, transferID, &godo.HostedAgentWorkspaceTransferCommitRequest{
		SHA256: sha256hex,
	}); err != nil {
		cancel("commit failed")
		return fmt.Errorf("committing workspace upload: %w", err)
	}

	xfer, err := pollWorkspaceTransfer(svc, sessionID, transferID)
	if err != nil {
		return err
	}

	written := xfer.BytesWritten
	if written == 0 {
		written = size
	}
	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentWorkspaceUpload{
			Uploads: []*godo.HostedAgentWorkspaceUploadResponse{{
				Path:         workspacePath,
				BytesWritten: written,
			}},
			Single: true,
		})
	}
	stylingEnabled = detectStyling()
	printWorkspaceUploadCard(c.Out, workspacePath, written)
	return nil
}

// workspacePartUploadURLs mints presigned PUT URLs for one or more 1-based parts.
func workspacePartUploadURLs(svc do.HostedAgentsService, sessionID, transferID string, partNumbers []int) (map[int]string, error) {
	if len(partNumbers) == 0 {
		return nil, fmt.Errorf("part_numbers must not be empty")
	}
	out, err := svc.CreateWorkspaceTransferPartUploadURLs(sessionID, transferID, &godo.HostedAgentWorkspaceTransferPartUploadURLsRequest{
		PartNumbers: partNumbers,
	})
	if err != nil {
		return nil, err
	}
	urlsByPart := make(map[int]string, len(partNumbers))
	for _, part := range out.PartURLs {
		if part.PartNumber > 0 && part.UploadURL != "" {
			urlsByPart[part.PartNumber] = part.UploadURL
		}
	}
	for _, n := range partNumbers {
		if urlsByPart[n] == "" {
			return nil, fmt.Errorf("part upload URLs response missing part %d", n)
		}
	}
	return urlsByPart, nil
}

// workspacePartUploadURL mints a presigned PUT URL for a single 1-based part.
func workspacePartUploadURL(svc do.HostedAgentsService, sessionID, transferID string, partNumber int) (string, error) {
	urls, err := workspacePartUploadURLs(svc, sessionID, transferID, []int{partNumber})
	if err != nil {
		return "", err
	}
	return urls[partNumber], nil
}

// putWorkspaceObject PUTs part bytes to a presigned object URL.
func putWorkspaceObject(uploadURL string, body io.Reader, contentLength int64) error {
	req, err := http.NewRequest(http.MethodPut, uploadURL, body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/octet-stream")
	req.ContentLength = contentLength

	resp, err := workspaceObjectHTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("presigned upload returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// pollWorkspaceTransfer waits until a staged transfer reaches a terminal status.
func pollWorkspaceTransfer(svc do.HostedAgentsService, sessionID, transferID string) (*godo.HostedAgentWorkspaceTransfer, error) {
	for {
		xfer, err := svc.GetWorkspaceTransfer(sessionID, transferID)
		if err != nil {
			return nil, err
		}
		switch xfer.Status {
		case godo.HostedAgentWorkspaceTransferStatusCompleted:
			return xfer, nil
		case godo.HostedAgentWorkspaceTransferStatusFailed:
			msg := xfer.ErrorMessage
			if msg == "" {
				msg = "unknown error"
			}
			return nil, fmt.Errorf("workspace transfer failed: %s", msg)
		default:
			time.Sleep(workspaceTransferPollInterval)
		}
	}
}

// RunAgentsDownload fetches a file (or tar archive) from a session workspace via
// the workspace transfer API: CreateTransfer → poll GetTransfer for download_url
// + sha256 → GET the presigned URL → verify digest. Bytes are written to a
// temporary file first and only moved into place once verification succeeds; a
// failed transfer is discarded.
func RunAgentsDownload(c *CmdConfig) error {
	sessionID, err := sessionIDArg(c)
	if err != nil {
		return err
	}

	workspacePath, err := c.Doit.GetString(c.NS, doctl.ArgAgentWorkspacePath)
	if err != nil {
		return err
	}
	saveTo, err := c.Doit.GetString(c.NS, doctl.ArgAgentSaveTo)
	if err != nil {
		return err
	}
	asArchive, err := c.Doit.GetBool(c.NS, doctl.ArgAgentArchive)
	if err != nil {
		return err
	}

	return runWorkspaceDownload(c, c.HostedAgents(), sessionID, workspacePath, saveTo, asArchive)
}

// runWorkspaceDownload fetches a file (or tar archive) from a session
// workspace sandbox. Shared by `doctl agents download` and the interactive
// attach `/download` command.
func runWorkspaceDownload(c *CmdConfig, svc do.HostedAgentsService, sessionID, workspacePath, saveTo string, asArchive bool) error {
	written, err := workspaceTransferDownload(svc, sessionID, workspacePath, saveTo, asArchive)
	if err != nil {
		return err
	}

	stylingEnabled = detectStyling()
	printAgentSuccess(c.Out, fmt.Sprintf("Downloaded %d bytes to %s", written, saveTo))
	return nil
}

// workspaceTransferDownload implements download via /workspace/transfers:
// CreateTransfer → poll GetTransfer → GET download_url → verify sha256.
func workspaceTransferDownload(svc do.HostedAgentsService, sessionID, workspacePath, saveTo string, asArchive bool) (int64, error) {
	create, err := svc.CreateWorkspaceTransfer(sessionID, &godo.HostedAgentWorkspaceTransferCreateRequest{
		Direction: godo.HostedAgentWorkspaceTransferDirectionDownload,
		Path:      workspacePath,
		AsArchive: asArchive,
	})
	if err != nil {
		return 0, err
	}

	xfer, err := pollWorkspaceTransfer(svc, sessionID, create.TransferID)
	if err != nil {
		return 0, err
	}
	if xfer.DownloadURL == "" {
		return 0, fmt.Errorf("workspace transfer completed without a download_url")
	}

	return downloadWorkspaceObject(xfer.DownloadURL, saveTo, xfer.SHA256)
}

// downloadWorkspaceObject GETs a presigned URL into saveTo and optionally
// verifies the SHA-256 digest from GetTransfer (no DOWSSHA1 body footer).
func downloadWorkspaceObject(downloadURL, saveTo, wantSHA256 string) (int64, error) {
	req, err := http.NewRequest(http.MethodGet, downloadURL, nil)
	if err != nil {
		return 0, err
	}
	resp, err := workspaceObjectHTTPClient.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		io.Copy(io.Discard, resp.Body)
		return 0, fmt.Errorf("presigned download returned HTTP %d", resp.StatusCode)
	}

	dir := filepath.Dir(saveTo)
	tmp, err := os.CreateTemp(dir, ".doctl-download-*")
	if err != nil {
		return 0, fmt.Errorf("creating temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		tmp.Close()
		os.Remove(tmpName)
	}

	h := sha256.New()
	written, copyErr := io.Copy(tmp, io.TeeReader(resp.Body, h))
	if copyErr != nil {
		cleanup()
		return 0, fmt.Errorf("downloading workspace file: %w", copyErr)
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return 0, fmt.Errorf("flushing download: %w", err)
	}

	if wantSHA256 != "" {
		got := hex.EncodeToString(h.Sum(nil))
		if !strings.EqualFold(got, wantSHA256) {
			os.Remove(tmpName)
			return 0, fmt.Errorf("workspace download checksum mismatch: got %s, want %s", got, wantSHA256)
		}
	}

	if err := os.Rename(tmpName, saveTo); err != nil {
		os.Remove(tmpName)
		return 0, fmt.Errorf("saving download to %s: %w", saveTo, err)
	}
	return written, nil
}

// RunAgentsApprove resolves a pending HITL request out of band.
func RunAgentsApprove(c *CmdConfig) error {
	if len(c.Args) < 3 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 3 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	warnBoundReuseSession(c, sessionID)
	requestID := c.Args[1]
	outcome, err := hitlOutcomeFor(c.Args[2])
	if err != nil {
		return err
	}

	// Content answers an MCP form elicitation's requestedSchema (e.g.
	// {"site_url": "..."}). There's no server-side way today to look up what a
	// pending request is asking for before resolving it, so this is blind: the
	// caller has to already know the shape (from having seen it in `attach` or
	// `logs`).
	rawContent, err := c.Doit.GetString(c.NS, doctl.ArgAgentHITLContent)
	if err != nil {
		return err
	}
	var content map[string]any
	if strings.TrimSpace(rawContent) != "" {
		if err := json.Unmarshal([]byte(rawContent), &content); err != nil {
			return fmt.Errorf("unable to parse --%s: %w", doctl.ArgAgentHITLContent, err)
		}
	}

	if err := c.HostedAgents().ResolveHITL(sessionID, requestID, &godo.HostedAgentResolveHITLRequest{
		Outcome: outcome,
		Source:  godo.HostedAgentResolutionSourceOutOfBand,
		Content: content,
	}); err != nil {
		return err
	}
	stylingEnabled = detectStyling()
	printAgentSuccess(c.Out, fmt.Sprintf("HITL request %s resolved as %s", requestID, outcome))
	return nil
}

func hitlOutcomeFor(s string) (godo.HostedAgentHITLOutcome, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "approve":
		return godo.HostedAgentHITLOutcomeApprove, nil
	case "reject":
		return godo.HostedAgentHITLOutcomeReject, nil
	case "defer":
		return godo.HostedAgentHITLOutcomeDefer, nil
	default:
		return "", fmt.Errorf("unknown outcome %q; expected approve, reject, or defer", s)
	}
}

// RunAgentsLogs replays the session's stored event history, then exits. The
// stream is finite: the server ends it after the last stored event, which is
// what terminates the loop below.
func RunAgentsLogs(c *CmdConfig) error {
	pretty, err := c.Doit.GetBool(c.NS, doctl.ArgAgentPretty)
	if err != nil {
		return err
	}
	// Decide the format before any request so a refusal prints nothing. The
	// global -o defaults to "text", so only an explicit -o text conflicts with
	// --pretty; the default merely gets upgraded to JSON. outputFormat also
	// sees a config file's output, as checkErr does.
	format := outputFormat()
	if format != "text" && format != "json" {
		return errors.New("logs supports -o text and -o json")
	}
	if pretty && format == "text" && agentFlagChanged(c, doctl.ArgOutput) {
		return errors.New("--pretty only applies to JSON output")
	}
	if format == "json" || pretty {
		// Before the first event, the runner's checkErr prints the standard
		// {"errors":[...]} envelope under -o json. After it, that envelope
		// would be a non-event line in the stream, so report on stderr and
		// exit non-zero silently instead.
		out := &reportingWriter{out: c.Out}
		c.Out = out
		err := runAgentsLogs(c, pretty, true)
		if err == nil || !out.wrote.Load() {
			return err
		}
		// Same rewrite the runner applies, so a 402 says "add funds" here too.
		err = beautifyAgentErrorFor(c, err)
		if !errors.Is(err, ErrExitSilently) {
			fmt.Fprint(uiEnv().ErrWriter(), formatStructuredError(uiEnv(), err))
		}
		return ErrExitSilently
	}
	return runAgentsLogs(c, pretty, false)
}

func runAgentsLogs(c *CmdConfig, pretty, asJSON bool) error {
	sessionID, err := sessionIDArg(c)
	if err != nil {
		return err
	}
	stylingEnabled = detectStyling()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stream, err := c.HostedAgents().StreamSession(ctx, sessionID, &godo.HostedAgentSessionStreamOptions{
		ReplayOnly: true,
	})
	if err != nil {
		return err
	}
	defer stream.Close()

	if asJSON {
		return writeEventsJSON(c.Out, stream, pretty)
	}

	// TOKEN_CHUNK events stream token-by-token; buffer them so the whole
	// assistant message renders as markdown at once. Other event kinds are
	// discrete: flush any buffered message first, then print with a header.
	acc := &msgAccumulator{}
	for stream.Next() {
		ev := stream.Current()
		// Connection health, not session activity — never part of the history.
		if ev.Kind == godo.HostedAgentEventKindStreamState {
			continue
		}
		if ev.Kind == godo.HostedAgentEventKindTokenChunk {
			var p tokenChunkPayload
			if err := json.Unmarshal(ev.Payload, &p); err == nil {
				acc.add(p.Text)
			}
			continue
		}
		acc.flush(c.Out)
		fmt.Fprintf(c.Out, "[%s] %s\n", ev.At.Time.UTC().Format("2006-01-02T15:04:05Z"), ev.Kind)
		// Show the full hitl_id so request ids are copyable for out-of-band approve.
		renderEvent(c.Out, ev)
	}
	acc.flush(c.Out)
	return stream.Err()
}

// logEventJSON is the subset of the server's event envelope that godo keeps,
// under the server's field names. godo's event type has no JSON tags and drops
// tenant_id, config_id and trace_parent while decoding, so those three cannot
// be reproduced here. agentsLogsHelpMD lists the fields for users.
type logEventJSON struct {
	EventID         string          `json:"event_id"`
	RunID           string          `json:"run_id"`
	SessionID       string          `json:"session_id,omitempty"`
	Timestamp       *string         `json:"timestamp"`
	Seq             uint64          `json:"seq"`
	SourceEventID   string          `json:"source_event_id,omitempty"`
	SourceEventType string          `json:"source_event_type,omitempty"`
	Type            string          `json:"type"`
	Data            json.RawMessage `json:"data"`
}

// writeEventsJSON prints one JSON object per event. Each event is encoded in
// full before it is written, so a mid-stream failure leaves only complete
// lines behind. Token chunks are kept as separate events: the consumer is a
// program that wants the history as recorded, not a merged message.
func writeEventsJSON(w io.Writer, stream *godo.HostedAgentSessionStream, pretty bool) error {
	for stream.Next() {
		ev := stream.Current()
		if ev.Kind == godo.HostedAgentEventKindStreamState {
			continue
		}
		out := logEventJSON{
			EventID:         ev.EventID,
			RunID:           ev.RunID,
			SessionID:       ev.SessionID,
			Seq:             ev.Seq,
			SourceEventID:   ev.SourceEventID,
			SourceEventType: ev.SourceEventType,
			Type:            string(ev.Kind),
			Data:            ev.Payload,
		}
		// godo leaves the time zero when the frame had none; null says so
		// instead of inventing year 1.
		if !ev.At.Time.IsZero() {
			ts := ev.At.Time.UTC().Format(time.RFC3339Nano)
			out.Timestamp = &ts
		}
		if len(out.Data) == 0 {
			out.Data = json.RawMessage("null")
		}
		var buf bytes.Buffer
		enc := json.NewEncoder(&buf)
		enc.SetEscapeHTML(false)
		if pretty {
			enc.SetIndent("", "  ")
		}
		if err := enc.Encode(out); err != nil {
			return err
		}
		if _, err := w.Write(buf.Bytes()); err != nil {
			return err
		}
	}
	return stream.Err()
}

// runAgentsAttachSession opens the interactive TUI: one goroutine drains the
// SSE stream (with auto-reconnect), the main goroutine reads stdin.
// For AGENT_KIND_OPENAI_CODEX sessions it bridges to the OpenAI Agents session
// instead of DO's event stream.
//
// Both of `launch`'s modes end here — that is the point of the command: create
// then attach, or attach directly, are the same destination reached two ways.
func runAgentsAttachSession(c *CmdConfig, sessionID string) error {
	sess, err := c.HostedAgents().GetSession(sessionID)
	if err != nil {
		return beautifyAgentError(err)
	}
	return attachToSession(c, sess)
}

// attachToSession is runAgentsAttachSession for a caller that already holds a
// current session, so `launch <session>` costs the same single GetSession the
// old standalone `attach` did.
func attachToSession(c *CmdConfig, sess *do.HostedAgentSession) error {
	svc := c.HostedAgents()
	sessionID := sess.SessionID

	stylingEnabled = detectStyling()

	if isTerminalSessionStatus(sess.Status) {
		return fmt.Errorf("session %s cannot be attached (status: %s)", sessionID, humanSessionStatus(sess.Status))
	}

	if isOpenAISandboxSession(sess) {
		return runOpenAIAgentsAttach(c, sess)
	}

	pending := &pendingHITL{}
	cursor := &eventCursor{}
	state := newAttachState(c.Out, pending)
	state.sessionRef = displaySessionRef(sess)

	printAttachBanner(c.Out, sess, "")

	// All writes flow through the display so events don't clobber the user's
	// in-progress input once raw mode is on. Pass-through until raw=true.
	originalOut := c.Out
	c.Out = state.display
	defer func() { c.Out = originalOut }()

	thinking := newThinkingState(c.Out)
	defer thinking.stop()
	state.display.setHint(thinking.followUpHint)
	// The run's closing line repaints the prompt while the turn still reads
	// open; repaint once more when it closes, or the hint outlives the turn.
	thinking.onOpenChange = state.display.redraw
	state.display.setQueued(thinking.queuedMessages)
	thinking.onQueueChange = state.display.redraw

	warmup := newWarmupState(c.Out, sess.CreatedAt.Time)
	warmup.enableStatusPoll(func() (*do.HostedAgentSession, error) {
		return svc.GetSession(sessionID)
	})
	defer warmup.clear()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Render stored history to completion, synchronously, before the live
	// stream opens or stdin is read — see replayHistoryBeforeAttach. cursor
	// comes out seeded at the last history event's id, so the live stream
	// below has nothing left in its own catching_up window to redo.
	replayHistoryBeforeAttach(ctx, svc, sessionID, c.Out, pending, cursor, thinking, warmup)

	go streamWithReconnect(ctx, svc, sessionID, c.Out, pending, cursor, thinking, warmup)

	return runAttach(c, svc, sessionID, os.Stdin, state, warmup, thinking)
}

// replayHistoryBeforeAttach reads a session's stored event history to
// completion and renders it, then returns — before the caller opens the live
// stream or starts reading stdin.
//
// This is doctl's counterpart to ui-aquarium's "backfill then live" model
// (useSessionHistoryPager gating useStreamSession on headLoaded, anchored at
// the pager's newestEventId): a finite history read first, a live attach
// anchored strictly after it second, rather than one connection whose
// catching_up phase and live phase share the wire and must be spliced apart.
// doctl previously only had the single-connection form — streamWithReconnect
// opens with ReplayFrom empty on first attach, and OHP decides how much
// recent history to replay before flipping that same connection to live.
//
// Splitting it like this, on the same goroutine that will call runAttach
// right after, is what actually closes MARSOHS-1026's user-visible symptom on
// doctl's side: stdin is never read until this function returns, so a
// resent/duplicate turn arriving as ordinary live traffic — the failure mode
// OHP's own ingest-side dedupe (MARSOHS-1026) now catches, but a defense doctl
// should not depend on alone — cannot render interleaved with something the
// user already typed. And because cursor is seeded to the last id this read
// renders (drainStream's cursor.set(ev.EventID) runs on every event, including
// stream.state's continue path), the live stream opens with ReplayFrom already
// past everything shown here, so there is no overlap window left to
// deduplicate at the splice — history and live meet at a clean seam.
//
// Best-effort: a terminal error (auth, missing session) is reported exactly
// like streamWithReconnect's own classifyStreamError handling and then this
// still returns, leaving the live stream to report the same failure again on
// its own connect. A transient error is not reported here at all — it
// silently falls through to the live stream's own catching_up window, which
// is the pre-existing behavior for that failure mode and no worse than before
// this function existed.
func replayHistoryBeforeAttach(
	ctx context.Context,
	svc do.HostedAgentsService,
	sessionID string,
	out io.Writer,
	pending *pendingHITL,
	cursor *eventCursor,
	thinking *thinkingState,
	warmup *warmupState,
) {
	stream, err := svc.StreamSession(ctx, sessionID, &godo.HostedAgentSessionStreamOptions{ReplayOnly: true})
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if msg, terminal := classifyStreamError(err); terminal {
			fmt.Fprintln(out, msg)
		}
		return
	}
	defer stream.Close()

	dedup := &tokenDeduper{}
	drainStream(stream, out, pending, cursor, thinking, warmup, dedup)

	if streamErr := stream.Err(); streamErr != nil && ctx.Err() == nil {
		if msg, terminal := classifyStreamError(streamErr); terminal {
			fmt.Fprintln(out, msg)
		}
	}
}

func isOpenAISandboxSession(sess *do.HostedAgentSession) bool {
	if sess == nil || sess.HostedAgentSession == nil {
		return false
	}
	return sess.AgentKind == godo.HostedAgentKindOpenAICodex || strings.TrimSpace(sess.OpenAISessionID) != ""
}

func runOpenAIAgentsAttach(c *CmdConfig, sess *do.HostedAgentSession) error {
	apiKey, err := ensureEnvVar(openAIAPIKeyEnv)
	if err != nil {
		return fmt.Errorf("%s is required to attach to an OpenAI Agents sandbox session: %w", openAIAPIKeyEnv, err)
	}
	openaiSessionID := strings.TrimSpace(sess.OpenAISessionID)
	if openaiSessionID == "" {
		return fmt.Errorf("session %s is missing openai_session_id; cannot bridge to OpenAI", sess.SessionID)
	}

	pending := &pendingHITL{}
	state := newAttachState(c.Out, pending)
	state.sessionRef = displaySessionRef(sess)

	printAttachBanner(c.Out, sess, fmt.Sprintf("OpenAI · %s", openaiSessionID))

	originalOut := c.Out
	c.Out = state.display
	defer func() { c.Out = originalOut }()

	thinking := newThinkingState(c.Out)
	defer thinking.stop()

	warmup := newWarmupState(c.Out, sess.CreatedAt.Time)
	defer warmup.clear()

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	client := newOpenAIAgentsAttachClient()
	renderer := &openAIAttachRenderer{out: c.Out, thinking: thinking, warmup: warmup}

	errCh := make(chan error, 1)
	go func() {
		errCh <- client.Stream(ctx, apiKey, openaiSessionID, renderer.handle)
	}()

	var inputErr error
	if term.IsTerminal(int(os.Stdin.Fd())) {
		inputErr = openaiAttachLoopTTY(c, ctx, client, apiKey, openaiSessionID, os.Stdin, state, thinking, warmup)
	} else {
		warmup.start()
		inputErr = openaiAttachLoop(c, ctx, client, apiKey, openaiSessionID, os.Stdin, state, thinking)
	}
	cancel()

	streamErr := <-errCh
	if inputErr != nil {
		return inputErr
	}
	if streamErr != nil && !errors.Is(streamErr, context.Canceled) && ctx.Err() == nil {
		return streamErr
	}
	return nil
}

// openAIAttachRenderer maps OpenAI Agents SSE events onto the same attach UX
// primitives used by the DO stream (spinner, tool lines, markdown replies).
type openAIAttachRenderer struct {
	out       io.Writer
	thinking  *thinkingState
	warmup    *warmupState
	acc       msgAccumulator
	reasoning reasoningStreamer
	// sawOutputDelta tracks whether we already buffered streamed assistant text
	// so output_text.done / item.done fallbacks do not duplicate it.
	sawOutputDelta bool
	// activeToolCmd is the in-flight command_execution command line.
	activeToolCmd string
	// sawReasoningDelta tracks whether this reasoning item already streamed
	// via delta events, so the item.done fallback (full summary text) does
	// not duplicate it — mirrors sawOutputDelta for output_text.
	sawReasoningDelta bool
}

// ensureReasoning lazily wires the shared reasoningStreamer to this
// renderer's out/thinking — needed because reasoning is a value field (so
// zero-value openAIAttachRenderer{} literals in tests still work) but must
// write to the same writer/spinner the rest of the renderer uses.
func (r *openAIAttachRenderer) ensureReasoning() *reasoningStreamer {
	r.reasoning.out = r.out
	r.reasoning.thinking = r.thinking
	return &r.reasoning
}

func (r *openAIAttachRenderer) clearWarmup() {
	if r.warmup != nil {
		r.warmup.clear()
	}
}

func normalizeOpenAISessionEventType(t string) string {
	return strings.TrimPrefix(strings.TrimSpace(t), "agent.")
}

func openAIEventUsage(evt map[string]any) (inTok, outTok float64) {
	if usage, ok := evt["usage"].(map[string]any); ok {
		inTok, _ = usage["input_tokens"].(float64)
		outTok, _ = usage["output_tokens"].(float64)
		return inTok, outTok
	}
	if turn, ok := evt["turn"].(map[string]any); ok {
		if usage, ok := turn["usage"].(map[string]any); ok {
			inTok, _ = usage["input_tokens"].(float64)
			outTok, _ = usage["output_tokens"].(float64)
		}
	}
	return inTok, outTok
}

func (r *openAIAttachRenderer) handle(evt map[string]any) {
	t, _ := evt["type"].(string)
	t = normalizeOpenAISessionEventType(t)
	switch t {
	case "session.in_progress", "session.turn.in_progress", "session.turn.created":
		r.clearWarmup()
		if r.thinking != nil {
			r.thinking.setTurnRunning(true)
			r.thinking.start()
		}
	case "session.environment.pending":
		r.clearWarmup()
		if r.thinking != nil {
			r.thinking.start()
		}
	case "session.environment.connected":
		r.clearWarmup()
		if r.thinking != nil {
			r.thinking.stop()
		}
		fmt.Fprintf(r.out, "\n%s\n", colorize("● environment connected", colSuccess))
	case "session.environment.failed":
		r.clearWarmup()
		if r.thinking != nil {
			r.thinking.stop()
		}
		msg := "environment failed — sandbox executor did not connect to OpenAI (check guest codex exec-server / egress)"
		if errObj, ok := evt["error"].(map[string]any); ok {
			if m, ok := errObj["message"].(string); ok && m != "" {
				msg = m
			}
		}
		if env, ok := evt["environment"].(map[string]any); ok {
			if m, ok := env["error"].(string); ok && m != "" {
				msg = m
			}
		}
		fmt.Fprintf(r.out, "\n%s %s\n", colorize("✗", colError), colorize(msg, colError))
		fmt.Fprintln(r.out, colorize("Tip: remove and start a fresh session; wait for ● environment connected before sending work.", colMuted))
	case "session.turn.output_text.delta":
		r.clearWarmup()
		if d, ok := evt["delta"].(string); ok && d != "" {
			// Echo live on attach displays; spinner preview when only buffering.
			if _, ok := r.out.(streamReplacer); ok && stylingEnabled {
				r.ensureReasoning().endNoResume()
				if r.thinking != nil {
					r.thinking.stop()
				}
				r.acc.streamLive(r.out, d)
			} else {
				r.acc.add(d)
				label := thinkingPreviewLabel(r.acc.previewTail())
				r.ensureReasoning().endWithLabel(label)
				if r.thinking != nil {
					r.thinking.setLabel(label)
				}
			}
			r.sawOutputDelta = true
		}
	case "session.turn.output_text.done":
		r.clearWarmup()
		if r.thinking != nil {
			r.thinking.stop()
		}
		if !r.sawOutputDelta {
			if text, ok := evt["text"].(string); ok && text != "" {
				r.acc.add(text)
			}
		}
	case "session.turn.reasoning_summary_text.delta", "session.turn.reasoning_text.delta":
		r.clearWarmup()
		if d, ok := evt["delta"].(string); ok && d != "" {
			r.ensureReasoning().stream(d)
			r.sawReasoningDelta = true
		}
	case "session.turn.reasoning_summary_text.done", "session.turn.reasoning_text.done":
		r.clearWarmup()
		if !r.sawReasoningDelta {
			if text, ok := evt["text"].(string); ok && text != "" {
				r.ensureReasoning().stream(text)
			}
		}
		r.ensureReasoning().end()
		r.sawReasoningDelta = false
	case "session.turn.item.added":
		r.clearWarmup()
		r.handleItemAdded(evt)
	case "session.turn.item.done":
		r.clearWarmup()
		r.handleItemDone(evt)
	case "session.turn.completed":
		r.clearWarmup()
		r.ensureReasoning().end()
		if r.thinking != nil {
			r.thinking.setTurnRunning(false)
			r.thinking.stop()
		}
		r.acc.flush(r.out)
		r.sawOutputDelta = false
		r.activeToolCmd = ""
		summary := "run complete"
		if inTok, outTok := openAIEventUsage(evt); inTok > 0 || outTok > 0 {
			summary = fmt.Sprintf("run complete · %d in / %d out tokens", int(inTok), int(outTok))
		}
		fmt.Fprintf(r.out, "\n%s %s\n", colorize("✓", colSuccess), colorize(summary, colMuted))
		fmt.Fprintln(r.out, colorize(runSeparator, colMuted))
	case "session.turn.failed":
		r.clearWarmup()
		r.ensureReasoning().end()
		if r.thinking != nil {
			r.thinking.setTurnRunning(false)
			r.thinking.stop()
		}
		r.acc.flush(r.out)
		r.sawOutputDelta = false
		r.activeToolCmd = ""
		msg := "run failed"
		if errObj, ok := evt["error"].(map[string]any); ok {
			if m, ok := errObj["message"].(string); ok && m != "" {
				msg = m
			}
		}
		fmt.Fprintf(r.out, "\n%s %s\n", colorize("✗", colError), colorize(msg, colError))
		fmt.Fprintln(r.out, colorize(runSeparator, colMuted))
	case "session.turn.cancelled":
		r.clearWarmup()
		r.ensureReasoning().end()
		if r.thinking != nil {
			r.thinking.setTurnRunning(false)
			r.thinking.stop()
		}
		r.acc.flush(r.out)
		r.sawOutputDelta = false
		r.activeToolCmd = ""
		fmt.Fprintf(r.out, "\n%s %s\n", colorize("✗", colError), colorize("run cancelled", colMuted))
		fmt.Fprintln(r.out, colorize(runSeparator, colMuted))
	case "session.idle":
		r.clearWarmup()
		r.ensureReasoning().end()
		if r.thinking != nil {
			r.thinking.setTurnRunning(false)
			r.thinking.stop()
		}
		r.acc.flush(r.out)
		r.sawOutputDelta = false
		r.activeToolCmd = ""
	case "session.failed":
		r.clearWarmup()
		r.ensureReasoning().end()
		if r.thinking != nil {
			r.thinking.setTurnRunning(false)
			r.thinking.stop()
		}
		r.acc.flush(r.out)
		r.activeToolCmd = ""
		fmt.Fprintf(r.out, "\n%s %s\n", colorize("✗", colError), colorize("session failed", colError))
	case "session.requires_action", "session.action_required":
		r.clearWarmup()
		if r.thinking != nil {
			r.thinking.start()
		}
		fmt.Fprintf(r.out, "\n%s %s\n", colorize("●", colMuted), colorize("waiting for environment connection", colMuted))
	case "error":
		r.clearWarmup()
		if r.thinking != nil {
			r.thinking.stop()
		}
		msg := "agent error"
		if errObj, ok := evt["error"].(map[string]any); ok {
			if m, ok := errObj["message"].(string); ok && m != "" {
				msg = m
			}
		}
		fmt.Fprintf(r.out, "\n%s %s\n", colorize("✗", colError), colorize(msg, colError))
	default:
		// Suppress noisy protocol events (item echoes, etc.). Reasoning
		// deltas/items are handled explicitly above.
	}
}

func (r *openAIAttachRenderer) handleItemAdded(evt map[string]any) {
	item, _ := evt["item"].(map[string]any)
	if item == nil {
		return
	}
	switch item["type"] {
	case "command_execution":
		r.ensureReasoning().end()
		if r.thinking != nil {
			r.thinking.stop()
		}
		r.acc.flush(r.out)
		r.sawOutputDelta = false
		cmd, _ := item["command"].(string)
		r.activeToolCmd = cmd
		renderToolStart(r.out, cmd)
		if r.thinking != nil {
			r.thinking.start()
		}
	case "reasoning":
		// item.added for a reasoning item typically carries no content yet —
		// the summary text lands on item.done (or via the delta events above).
		r.sawReasoningDelta = false
	}
}

func (r *openAIAttachRenderer) handleItemDone(evt map[string]any) {
	item, _ := evt["item"].(map[string]any)
	if item == nil {
		return
	}
	switch item["type"] {
	case "command_execution":
		if r.thinking != nil {
			r.thinking.stop()
		}
		status, _ := item["status"].(string)
		mark := colorize("✓", colSuccess)
		summary := "done"
		if status != "" && status != "completed" {
			mark = colorize("✗", colError)
			summary = status
		}
		if out, ok := item["output"].(string); ok {
			out = strings.TrimSpace(out)
			if out != "" {
				// Keep the tool completion line short; full output stays in the sandbox.
				if lines := strings.Split(out, "\n"); len(lines) > 0 && lines[0] != "" {
					summary = truncateRunes(lines[0], 80)
				}
			}
		}
		fmt.Fprintf(r.out, "  %s %s\n", mark, colorize(summary, colMuted))
		r.activeToolCmd = ""
		if r.thinking != nil {
			r.thinking.start()
		}
	case "message":
		// Final assistant message content is preferred via output_text deltas.
		if role, _ := item["role"].(string); role == "assistant" && !r.sawOutputDelta {
			if content, ok := item["content"].([]any); ok {
				for _, c := range content {
					part, _ := c.(map[string]any)
					if part == nil {
						continue
					}
					if typ, _ := part["type"].(string); typ == "output_text" {
						if text, ok := part["text"].(string); ok && text != "" {
							r.acc.add(text)
						}
					}
				}
			}
		}
	case "reasoning":
		// Reasoning is preferred via the delta events; this is the fallback
		// for reasoning that only ever arrives as a complete item, whose
		// content lands in a "summary" array of {type: summary_text, text}
		// parts (OpenAI's ResponseReasoningItem shape).
		if !r.sawReasoningDelta {
			if summary, ok := item["summary"].([]any); ok {
				parts := make([]string, 0, len(summary))
				for _, s := range summary {
					part, _ := s.(map[string]any)
					if part == nil {
						continue
					}
					if text, ok := part["text"].(string); ok && text != "" {
						parts = append(parts, text)
					}
				}
				// Each summary_text part is its own paragraph and carries no
				// trailing separator, so streaming them back to back glues the
				// last word of one onto the first word of the next.
				if len(parts) > 0 {
					r.ensureReasoning().stream(strings.Join(parts, "\n\n"))
				}
			}
		}
		r.ensureReasoning().end()
		r.sawReasoningDelta = false
	}
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

func openaiAttachLoop(c *CmdConfig, ctx context.Context, client openAIAgentsClient, apiKey, openaiSessionID string, in io.Reader, state *attachState, thinking *thinkingState) error {
	reader := bufio.NewReader(in)
	lines := startAttachLineReader(reader)
	var pendingLine *attachLineRead
	interactiveLineMode := false
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		interactiveLineMode = true
	}
	for {
		fmt.Fprint(c.Out, "\n", attachPrompt(state.pending))
		read := nextAttachLine(lines, &pendingLine)
		line, err := read.line, read.err
		if errors.Is(err, io.EOF) {
			fmt.Fprintln(c.Out)
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "/") {
			fmt.Fprintln(c.Out, colorize("slash commands are not available on OpenAI sandbox attach yet", colMuted))
			continue
		}
		if batched := collectAttachLines(line, lines, &pendingLine, true); len(batched) > 1 {
			line = strings.Join(batched, "\n")
			fmt.Fprintln(c.Out, colorize("Detected rapid multiline input; sending it as one message.", colMuted))
		}
		if n, ok := needsLargePasteConfirmation(line); ok && interactiveLineMode {
			decision, err := confirmLargePasteLineMode(c.Out, n, lines, &pendingLine)
			if errors.Is(err, io.EOF) {
				fmt.Fprintln(c.Out)
				return nil
			}
			if err != nil {
				return err
			}
			switch decision {
			case largePasteSendTogether:
			case largePasteSendSeparately:
				for _, part := range splitSubmittedLines(line) {
					if strings.HasPrefix(part, "/") {
						fmt.Fprintln(c.Out, colorize("slash commands are not available on OpenAI sandbox attach yet", colMuted))
						continue
					}
					if thinking != nil {
						thinking.start()
					}
					if err := client.SendInput(ctx, apiKey, openaiSessionID, part); err != nil {
						if thinking != nil {
							thinking.stop()
						}
						fmt.Fprintf(c.Out, "send failed: %v\n", err)
					}
				}
				continue
			case largePasteDiscard:
				fmt.Fprintln(c.Out, colorize("large paste discarded", colMuted))
				continue
			}
		}
		if thinking != nil {
			thinking.start()
		}
		if err := client.SendInput(ctx, apiKey, openaiSessionID, line); err != nil {
			if thinking != nil {
				thinking.stop()
			}
			fmt.Fprintf(c.Out, "send failed: %v\n", err)
			continue
		}
	}
}

func openaiAttachLoopTTY(c *CmdConfig, ctx context.Context, client openAIAgentsClient, apiKey, openaiSessionID string, f *os.File, state *attachState, thinking *thinkingState, warmup *warmupState) error {
	fd := int(f.Fd())
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		if warmup != nil {
			warmup.start()
		}
		return openaiAttachLoop(c, ctx, client, apiKey, openaiSessionID, f, state, thinking)
	}
	defer term.Restore(fd, oldState)
	setBracketedPasteMode(f, true)
	defer setBracketedPasteMode(f, false)

	state.display.setRaw(true)
	defer state.display.setRaw(false)
	state.display.redraw()
	if warmup != nil {
		warmup.start()
	}

	bytesCh := make(chan byte, 64)
	readErrCh := make(chan error, 1)
	go func() {
		var buf [1]byte
		for {
			n, err := f.Read(buf[:])
			if err != nil {
				readErrCh <- err
				return
			}
			if n == 1 {
				bytesCh <- buf[0]
			}
		}
	}()

	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			printDetachNotice(c.Out, state.sessionRef)
			return nil
		case b := <-bytesCh:
			stop, err := handleOpenAIAttachByte(c, ctx, client, apiKey, openaiSessionID, b, state, thinking, warmup)
			if err != nil {
				return err
			}
			if stop {
				printDetachNotice(c.Out, state.sessionRef)
				return nil
			}
		case <-ticker.C:
			state.handlePendingEscTimeout()
		case err := <-readErrCh:
			if errors.Is(err, io.EOF) {
				printDetachNotice(c.Out, state.sessionRef)
				return nil
			}
			return err
		}
	}
}

func startThinkingIfReady(thinking *thinkingState, warmup *warmupState) {
	if thinking != nil && (warmup == nil || !warmup.isActive()) {
		thinking.start()
	}
}

// printAttachSendAck acknowledges a successfully sent message. There's no
// server-side "queued" signal (a queued send returns the same 202 + run_id
// shape as one that starts immediately — see the OHR queueing research), so
// this infers it from local state: a still-warming-up session, or a prior
// turn's run that hasn't emitted RunCompleted/RunFailed yet. turnRunning must
// be read before the send: read after, it can already see the run this very
// message started, and the message is reported as queued behind itself.
func printAttachSendAck(out io.Writer, warmup *warmupState, turnRunning bool) {
	if warmup != nil && warmup.isActive() {
		// The warm-up banner already shows the queued notice in-place.
		if warmup.isBannerVisible() {
			return
		}
		fmt.Fprintln(out, colorize("Message queued — will send when agent is ready", colMuted))
		return
	}
	if turnRunning {
		fmt.Fprintln(out, colorize("Message queued — will send once the current run finishes", colMuted))
		return
	}
	fmt.Fprintln(out, colorize("… waiting for the agent", colMuted))
}

// echoAttachSubmitNewline commits the submitted line to scrollback. During
// warm-up it lands above the banner rather than being dropped: the buffer is
// already cleared by then, so skipping it erased every record of what the user
// queued while they waited.
func echoAttachSubmitNewline(display *promptDisplay, visual string) {
	display.finishInputLine(visual)
}

func handleOpenAIAttachByte(c *CmdConfig, ctx context.Context, client openAIAgentsClient, apiKey, openaiSessionID string, b byte, state *attachState, thinking *thinkingState, warmup *warmupState) (stop bool, err error) {
	if confirm := state.largePasteConfirmation(); confirm != nil {
		switch b {
		case 'y', 'Y':
			state.display.echo([]byte{b, '\r', '\n'})
			state.takeLargePasteConfirmation()
			startThinkingIfReady(thinking, warmup)
			if err := client.SendInput(ctx, apiKey, openaiSessionID, confirm.text); err != nil {
				if thinking != nil {
					thinking.stop()
				}
				fmt.Fprintf(c.Out, "send failed: %v\n", err)
			}
			state.display.redraw()
			return false, nil
		case 'n', 'N', 0x0d, 0x0a:
			state.display.echo([]byte("\r\n"))
			state.takeLargePasteConfirmation()
			for _, part := range splitSubmittedLines(confirm.text) {
				if strings.HasPrefix(part, "/") {
					fmt.Fprintln(c.Out, colorize("slash commands are not available on OpenAI sandbox attach yet", colMuted))
					continue
				}
				startThinkingIfReady(thinking, warmup)
				if err := client.SendInput(ctx, apiKey, openaiSessionID, part); err != nil {
					if thinking != nil {
						thinking.stop()
					}
					fmt.Fprintf(c.Out, "send failed: %v\n", err)
				}
			}
			state.display.redraw()
			return false, nil
		case 0x03, 0x04:
			state.display.echo([]byte("\r\n"))
			state.takeLargePasteConfirmation()
			fmt.Fprintln(c.Out, colorize("large paste discarded", colMuted))
			state.display.redraw()
			return false, nil
		default:
			return false, nil
		}
	}
	if state.pasting {
		// Mark queued at most once for the whole paste; per-byte noteQueued
		// used to repaint the warm-up block on every character (MARSOHS-1095).
		warmup.noteQueued()
		handlePastedByte(b, state)
		return false, nil
	}
	if b == 0x04 && state.pending.get() == "" && tryDetachAttachPrompt(state) {
		return true, nil
	}
	if handleAttachEscapeSequence(b, state) {
		return false, nil
	}
	if handleAttachEditingKey(b, state) {
		return false, nil
	}

	switch b {
	case 0x0d, 0x0a:
		state.mu.Lock()
		visual := displayInputBuffer(state.lineBuf)
		state.mu.Unlock()
		line := readSubmittedInput(state)
		echoAttachSubmitNewline(state.display, visual)
		if line != "" {
			if n, ok := needsLargePasteConfirmation(line); ok {
				state.setLargePasteConfirmation(line, n, false)
				state.display.redraw()
				return false, nil
			}
			if strings.HasPrefix(line, "/") {
				fmt.Fprintln(c.Out, colorize("slash commands are not available on OpenAI sandbox attach yet", colMuted))
			} else {
				startThinkingIfReady(thinking, warmup)
				if err := client.SendInput(ctx, apiKey, openaiSessionID, line); err != nil {
					if thinking != nil {
						thinking.stop()
					}
					fmt.Fprintf(c.Out, "send failed: %v\n", err)
					restoreInput(state, line)
				} else if warmup.isActive() {
					warmup.markInputQueued()
					printAttachSendAck(c.Out, warmup, thinking != nil && thinking.isTurnRunning())
				} else if thinking != nil && thinking.isTurnRunning() {
					printAttachSendAck(c.Out, warmup, thinking != nil && thinking.isTurnRunning())
				}
			}
		}
		state.display.redraw()
		return false, nil
	case 0x7f, 0x08:
		state.mu.Lock()
		atEnd := state.cursor == len(state.lineBuf)
		if state.cursor > 0 {
			state.exitHistoryBrowseOnEditLocked()
			i := state.cursor - 1
			state.lineBuf = append(state.lineBuf[:i], state.lineBuf[i+1:]...)
			state.cursor = i
			state.mu.Unlock()
			if warmup.isBannerVisible() {
				state.display.redraw()
			} else if atEnd {
				state.display.echo([]byte("\b \b"))
			} else {
				state.display.redraw()
			}
		} else {
			state.mu.Unlock()
		}
		return false, nil
	case 0x03:
		state.display.echo([]byte("\r\n"))
		return true, nil
	case 0x04: // empty prompt handled before escape parsing
		return false, nil
	default:
		if b >= 0x20 && b < 0x7f {
			state.mu.Lock()
			state.exitHistoryBrowseOnEditLocked()
			atEnd := state.cursor == len(state.lineBuf)
			if atEnd {
				state.lineBuf = append(state.lineBuf, b)
			} else {
				state.lineBuf = append(state.lineBuf[:state.cursor], append([]byte{b}, state.lineBuf[state.cursor:]...)...)
			}
			state.cursor++
			state.mu.Unlock()
			warmup.noteQueued()
			if warmup.isBannerVisible() {
				state.display.redraw()
			} else if atEnd {
				state.display.echo([]byte{b})
			} else {
				state.display.redraw()
			}
		}
		return false, nil
	}
}

// runAttach dispatches to the raw-mode TTY loop or the legacy bufio line-mode
// loop based on whether stdin is an interactive terminal.
func runAttach(c *CmdConfig, svc do.HostedAgentsService, sessionID string, in io.Reader, state *attachState, warmup *warmupState, thinking *thinkingState) error {
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return attachLoopTTY(c, svc, sessionID, f, state, warmup, thinking)
	}
	if warmup != nil {
		warmup.start()
	}
	return attachLoop(c, svc, sessionID, in, state, thinking)
}

// eventCursor holds the EventID of the latest event rendered. The stream
// goroutine writes; reconnect attempts read. Empty string means "no events
// rendered yet" and the server will start from the live tail.
type eventCursor struct {
	mu sync.Mutex
	id string
}

func (c *eventCursor) set(id string) {
	if id == "" {
		return
	}
	c.mu.Lock()
	c.id = id
	c.mu.Unlock()
}

func (c *eventCursor) get() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.id
}

// Backoff schedule for auto reconnects between attempts. maxAutoReconnectAttempts
// bounds CONSECUTIVE failed reconnects, not the lifetime total: a connection
// that stays healthy resets the budget (see healthyStreamDuration).
const (
	maxAutoReconnectAttempts = 5
	initialReconnectBackoff  = 1 * time.Second
	maxReconnectBackoff      = 30 * time.Second
	msgReconnecting          = "Reconnecting..."
	msgReconnectFailed       = "Failed to reconnect to agent activity stream."
	attachFollowUpHint       = "Add a follow-up"
	// attachPlainPrompt is the message prompt. An approval menu, a paste
	// confirmation or a form replaces it with its own question, where a key
	// is an answer rather than a message: the follow-up hint is not shown.
	attachPlainPrompt = "> "
	msgSuperseded     = "This session was attached from another window on this device. Stopping the stream here."

	// Shown when the server replayed the session's head instead of the point
	// this device left off at, so the events in between are missing from the
	// pane. Deliberately muted rather than a warning: the stream is healthy and
	// correctly bounded, and the only thing wrong would be reading what follows
	// as a continuous transcript.
	msgReplayTruncated = "… earlier activity not shown"

	// Shown when the stream goes quiet after the prepay gate paused the
	// session, in place of the reconnect chatter that would otherwise be the
	// only explanation on offer. The pause card above has already named the
	// cause; these say what doctl is doing about it.
	msgPausedStayingAttached = "Staying attached while the session is paused — add funds and send a message to pick up where it left off."
	msgPausedStoppedWatching = "Stopped watching the paused session. Your work is saved — add funds, then re-attach to continue."
)

// giveUpMessage explains an exhausted reconnect budget in terms of what the
// stream last reported. A session the gate stopped is not a session doctl
// failed to reach, and the generic wording sends the user off to debug a
// network that is working.
//
// It is a fixed string rather than the balance-enriched card: this runs on the
// stream goroutine, where a billing round-trip would stall the one message
// that explains the silence. `doctl harness-runtime balance` has the number.
func giveUpMessage(pausedBy string) string {
	if isZeroBalancePauseReason(pausedBy) {
		return msgPausedStoppedWatching
	}
	return msgReconnectFailed
}

// healthyStreamDuration is how long a stream must stay connected before a
// mid-stream drop is treated as a normal idle timeout (which resets the
// reconnect budget) rather than a failing connection. This lets a long, quiet
// attach survive an unbounded number of server idle drops while still giving up
// on a session that keeps dropping immediately. Overridable in tests.
var healthyStreamDuration = 30 * time.Second

// streamClock returns the current time; overridable in tests.
var streamClock = time.Now

// Warm-up notice (MARSOHS-796 / MARSOHS-972): freshly provisioned sessions can
// take up to ~90s before the in-guest agent is actually listening. Show a
// friendly status for young sessions so the CLI doesn't look frozen/silent
// while the backend retries, and make it explicit that typed input will be
// queued once the user starts entering a prompt. Overridable in tests.
const (
	msgAgentWarmup       = "Agent is warming up…"
	msgAgentWarmupQueued = "Input queued until agent is ready"
)

// warmupElapsedLabel renders how long the banner has been up. Empty for the
// first second so the row does not open on a meaningless "0s", and empty when
// the start time is unset (non-raw output has no spinner to hang it on).
func warmupElapsedLabel(startedAt time.Time) string {
	if startedAt.IsZero() {
		return ""
	}
	d := warmupClock().Sub(startedAt)
	if d < time.Second {
		return ""
	}
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
}

// warmupQueuedLabel replaces the generic queued notice once messages have
// actually been accepted, so the banner reflects how many are waiting rather
// than implying a single one.
func warmupQueuedLabel(n int) string {
	switch {
	case n < 1:
		return msgAgentWarmupQueued
	case n == 1:
		return "1 message queued until agent is ready"
	default:
		return fmt.Sprintf("%d messages queued until agent is ready", n)
	}
}

var (
	warmupDuration       = 60 * time.Second
	warmupEligibleAge    = 2 * time.Minute
	warmupClock          = time.Now
	warmupStatusInterval = 2 * time.Second
)

// thinkingState is the sticky "Run in progress" spinner above the prompt.
// turnRunning tracks whether a run is open (independent of whether the
// spinner is currently showing).
type thinkingState struct {
	mu          sync.Mutex
	out         io.Writer
	active      bool
	turnRunning bool
	// open mirrors turnRunning without the lock, for the prompt painter: it
	// runs under the display's lock, and this state writes to the display
	// while holding its own, so taking s.mu there could deadlock.
	open atomic.Bool
	// onOpenChange, when set, runs after open flips, outside s.mu: the
	// prompt repaints so its follow-up hint matches. Set before use.
	onOpenChange func()
	// turnRunID is the run_id of the open turn, taken from its RunStarted;
	// empty when no turn is open or the opening event carried none. It is
	// what an Esc cancel names, so it is only ever set from the stream: a
	// SendInput's run_id may belong to a turn queued behind the running one.
	turnRunID string
	// cancelRequested is the turnRunID an Esc has already been sent for, so a
	// repeated Esc does not send again and the spinner can say so.
	cancelRequested string
	// cancelUnsupported latches once the server says this session's agent
	// cannot cancel a turn, which retires the Esc hint for the attach.
	cancelUnsupported bool
	// steerDisabled latches once the server says steering can never work in
	// this attach (off for the team, or an agent that cannot take input
	// mid-turn): Enter mid-turn then queues, as it did before steering
	// existed, instead of asking again and being refused again.
	steerDisabled bool
	// queued holds the messages this window queued behind the open turn, in
	// order, so they stay on screen until each one's turn starts. Only this
	// window's: the server has no queue to list yet (MARSOHS-3816).
	queued []string
	// onQueueChange, when set, runs after queued changes, outside s.mu.
	onQueueChange func()
	cancel        context.CancelFunc
	done          chan struct{}
	label         string
}

var spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}

func newThinkingState(out io.Writer) *thinkingState {
	return &thinkingState{out: out}
}

// setTurnRunning records whether a run is currently open for the session
// (RunStarted seen, no RunCompleted/RunFailed yet).
func (s *thinkingState) setTurnRunning(v bool) {
	s.mu.Lock()
	s.turnRunning = v
	changed := s.open.Swap(v) != v
	defer s.openChanged(changed)
	if !v {
		s.turnRunID = ""
		s.cancelRequested = ""
	}
	s.mu.Unlock()
}

// startTurn records a RunStarted: a turn is open and runID names it.
func (s *thinkingState) startTurn(runID string) {
	s.mu.Lock()
	s.turnRunning = true
	changed := !s.open.Swap(true)
	defer s.openChanged(changed)
	s.turnRunID = runID
	s.cancelRequested = ""
	// The next turn is the oldest queued message's.
	popped := len(s.queued) > 0
	if popped {
		s.queued = s.queued[1:]
	}
	notify := s.onQueueChange
	s.mu.Unlock()
	if popped && notify != nil {
		notify()
	}
}

// addQueued records a message sent behind the open turn.
func (s *thinkingState) addQueued(text string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.queued = append(s.queued, text)
	notify := s.onQueueChange
	s.mu.Unlock()
	if notify != nil {
		notify()
	}
}

// queuedMessages returns a copy of this window's queued messages, oldest first.
func (s *thinkingState) queuedMessages() []string {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.queued...)
}

// claimTurnCancel returns the open turn's run_id and marks a cancel as sent
// for it, or "" when there is nothing to cancel: no open turn, no run_id to
// name it by, a cancel already sent for it, or an agent known not to support
// one.
func (s *thinkingState) claimTurnCancel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.turnRunning || s.turnRunID == "" || s.cancelUnsupported || s.cancelRequested == s.turnRunID {
		return ""
	}
	s.cancelRequested = s.turnRunID
	return s.turnRunID
}

// releaseTurnCancel undoes claimTurnCancel after a cancel that could not be
// delivered, so Esc can try again.
func (s *thinkingState) releaseTurnCancel(runID string) {
	s.mu.Lock()
	if s.cancelRequested == runID {
		s.cancelRequested = ""
	}
	s.mu.Unlock()
}

// markCancelUnsupported records that this session's agent has no turn-level
// cancel.
func (s *thinkingState) markCancelUnsupported() {
	s.mu.Lock()
	s.cancelUnsupported = true
	s.cancelRequested = ""
	s.mu.Unlock()
}

const (
	cancelTurnHint    = "ctrl-c to cancel"
	queueTurnHint     = "tab queues"
	cancellingTurnTag = "cancelling… ctrl-c again detaches"
)

// frameLabel is what the interactive spinner row shows: the caption plus how
// to cancel the turn, or that a cancel is on its way. Ctrl-C cancels only
// while a turn is open and detaches otherwise, so a key whose meaning depends
// on state the prompt does not show is at least announced where the user is
// looking.
func (s *thinkingState) frameLabel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	label := s.label
	if label == "" {
		label = defaultThinkingLabel
	}
	return s.decorateLocked(label)
}

func (s *thinkingState) decorateLocked(label string) string {
	if !s.turnRunning || s.turnRunID == "" {
		return label
	}
	switch {
	case s.cancelRequested == s.turnRunID:
		label += " · " + cancellingTurnTag
	case !s.cancelUnsupported:
		label += " · " + cancelTurnHint
	}
	if n := len(s.queued); n > 0 {
		label += fmt.Sprintf(" · %d queued", n)
	}
	if s.steerDisabled {
		// Enter queues too, so there is no other key to point at.
		return label
	}
	// Enter steers while a turn is open, so say how to queue instead.
	return label + " · " + queueTurnHint
}

// markSteerDisabled records that steering cannot work for the rest of the
// attach: the team's flag is off, or the agent cannot steer. Neither changes
// mid-session, and a reattach asks again.
func (s *thinkingState) markSteerDisabled() {
	s.mu.Lock()
	s.steerDisabled = true
	s.mu.Unlock()
}

// steerTarget returns the run_id of the open turn a typed message would steer,
// or "" when there is none (no open turn, or its RunStarted carried no id).
// Like claimTurnCancel it reads only what the stream set, never a SendInput's
// run_id, which may name a turn queued behind the running one.
func (s *thinkingState) steerTarget() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.turnRunning || s.steerDisabled {
		return ""
	}
	return s.turnRunID
}

// openChanged repaints the prompt after a turn opened or closed. Deferred by
// the setters, so it runs once s.mu is released (they unlock before return).
func (s *thinkingState) openChanged(changed bool) {
	if changed && s.onOpenChange != nil {
		s.onOpenChange()
	}
}

// followUpHint is the placeholder the empty prompt shows while a turn runs,
// so it is plain that a message can be sent now. Enter adds it to the running
// turn, Tab sends it once the turn is done.
func (s *thinkingState) followUpHint() string {
	if s == nil || !s.open.Load() {
		return ""
	}
	return attachFollowUpHint
}

// isTurnRunning reports whether a run is currently open — used by the input
// loop to tell a user their message will be queued behind it rather than
// started immediately.
func (s *thinkingState) isTurnRunning() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.turnRunning
}

// start begins the spinner fresh, with no live preview yet — used for a
// genuinely new turn (RunStarted), where defaultThinkingLabel ("Run in
// progress") is the only honest thing to show.
func (s *thinkingState) start() {
	s.startWithLabel("")
}

// startWithLabel is like start, but seeds the label the very first frame
// shows instead of leaving it blank (which falls back to
// defaultThinkingLabel for at least one frame). Used to resume the spinner
// mid-turn when the caller already has a preview ready — e.g. the final
// answer's first chunk, arriving in the same instant a reasoning block
// closes — so there's no visible flash back to the generic "Run in
// progress" caption before the next setLabel + animator tick catches up.
func (s *thinkingState) startWithLabel(label string) {
	s.mu.Lock()
	if s.active {
		s.mu.Unlock()
		return
	}
	s.active = true
	s.label = label
	frameLabel := label
	if frameLabel == "" {
		frameLabel = defaultThinkingLabel
	}

	display, ok := s.out.(*promptDisplay)
	if !ok {
		fmt.Fprintf(s.out, "(%s)\n", frameLabel)
		s.mu.Unlock()
		return
	}
	// Reserve the spinner line and draw its first frame atomically so no
	// redraw or token can slip in between and shift the line the animator
	// (and stop) expect one row above the prompt.
	display.spinnerInit(spinnerFrames[0], s.decorateLocked(frameLabel))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	s.cancel = cancel
	s.done = done
	s.mu.Unlock()
	go s.animate(ctx, display, done)
}

func (s *thinkingState) stop() {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return
	}
	s.active = false
	cancel, done := s.cancel, s.done
	s.cancel, s.done = nil, nil
	s.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	// Wait for the animator to exit before touching the line, so no stray
	// frame lands after we replace it.
	if done != nil {
		<-done
	}
	if display, ok := s.out.(*promptDisplay); ok {
		display.spinnerStop()
	}
}

func (s *thinkingState) animate(ctx context.Context, d *promptDisplay, done chan struct{}) {
	defer close(done)
	t := time.NewTicker(80 * time.Millisecond)
	defer t.Stop()
	ix := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ix = (ix + 1) % len(spinnerFrames)
			d.spinnerFrame(spinnerFrames[ix], s.frameLabel())
		}
	}
}

// isSticky reports whether this thinkingState can show a persistent,
// redrawing indicator (out is a *promptDisplay) rather than only the
// one-shot fallback print. Callers that restart the spinner after every
// discrete event (to keep "Run in progress" sticky for the whole run) should
// gate on this, or the non-interactive fallback would reprint its one-shot
// line after every single event instead of just once.
func (s *thinkingState) isSticky() bool {
	_, ok := s.out.(*promptDisplay)
	return ok
}

// setLabel updates the live preview shown next to the spinner. Safe to call
// whether or not the spinner is currently active/animating — the next tick
// (or the next start()) picks it up; there's nothing to redraw synchronously.
func (s *thinkingState) setLabel(text string) {
	s.mu.Lock()
	s.label = text
	s.mu.Unlock()
}

// defaultThinkingLabel is the spinner caption shown whenever no live preview
// is available — before the first token, and for stretches of a run (tool
// execution, lifecycle events) that produce no streamed text of their own.
const defaultThinkingLabel = "Run in progress"

// currentLabel returns the live preview, falling back to defaultThinkingLabel
// before any content has streamed in yet.
func (s *thinkingState) currentLabel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.label == "" {
		return defaultThinkingLabel
	}
	return s.label
}

// thinkingPreviewMaxRunes caps the live preview label so a long streamed
// line can't wrap and corrupt the single reserved spinner row.
const thinkingPreviewMaxRunes = 60

// thinkingPreviewLabel turns raw streamed text into a single-line, length
// capped label: whitespace (including embedded newlines) collapses to single
// spaces, and only the tail — the most recently streamed content — is kept,
// since that's what makes a "still working" indicator feel live.
func thinkingPreviewLabel(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return ""
	}
	r := []rune(text)
	if len(r) > thinkingPreviewMaxRunes {
		return "…" + string(r[len(r)-thinkingPreviewMaxRunes:])
	}
	return text
}

// warmupState shows "Agent is warming up…" on attach for sessions still in
// their initial boot window. Clears on the first meaningful agent event or
// after warmupDuration, whichever comes first. No-ops for older sessions.
// While active it can surface backend progress (session status / boot events)
// in the banner label so a long wait doesn't look frozen.
type warmupState struct {
	mu            sync.Mutex
	out           io.Writer
	eligible      bool
	active        bool
	dismissed     bool
	queued        bool
	queuedCount   int
	phase         string
	timeout       time.Duration // when > 0, overrides warmupDuration (tests)
	getSession    func() (*do.HostedAgentSession, error)
	timeoutCancel context.CancelFunc
	animCancel    context.CancelFunc
	animDone      chan struct{}
	pollCancel    context.CancelFunc
}

func newWarmupState(out io.Writer, createdAt time.Time) *warmupState {
	w := &warmupState{out: out}
	if !createdAt.IsZero() && warmupClock().Sub(createdAt) <= warmupEligibleAge {
		w.eligible = true
	}
	return w
}

// enableStatusPoll periodically refreshes the warm-up banner from GetSession
// so developers see sandbox/agent state while waiting.
func (w *warmupState) enableStatusPoll(getSession func() (*do.HostedAgentSession, error)) {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.getSession = getSession
	w.mu.Unlock()
}

func (w *warmupState) isActive() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.active && !w.dismissed
}

// queuedMessages is how many messages the backend has accepted while the
// session warms up.
func (w *warmupState) queuedMessages() int {
	if w == nil {
		return 0
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.queuedCount
}

// markInputQueued records another accepted message and updates the banner to
// show the running total.
//
// There is no cap here: a send only succeeds once the guest run accepts
// messages, and from that point OHR queues turns in order (it answers a full
// queue with a plain "agent is busy" error), so counting is honest and the
// backend stays the single authority on capacity.
func (w *warmupState) markInputQueued() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.queuedCount++
	w.queued = true
	n := w.queuedCount
	display, ok := w.out.(*promptDisplay)
	w.mu.Unlock()
	if ok {
		display.warmupSetQueued(warmupQueuedLabel(n))
	}
}

func (w *warmupState) isBannerVisible() bool {
	if w == nil || !w.isActive() {
		return false
	}
	display, ok := w.out.(*promptDisplay)
	if !ok {
		return false
	}
	return display.warmupBannerActive()
}

// start shows the warm-up notice immediately. Prefer the erasable prompt
// spinner when raw mode is on so clear() can remove it; fall back to a plain
// line for pipes/tests. Safe to call more than once; no-ops when the session
// is outside the warm-up window or already cleared.
func (w *warmupState) start() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if !w.eligible || w.active || w.dismissed {
		w.mu.Unlock()
		return
	}
	w.active = true
	d := warmupDuration
	if w.timeout > 0 {
		d = w.timeout
	}
	timeoutCtx, timeoutCancel := context.WithTimeout(context.Background(), d)
	w.timeoutCancel = timeoutCancel
	getSession := w.getSession

	display, ok := w.out.(*promptDisplay)
	if ok {
		display.warmupInit(spinnerFrames[0], msgAgentWarmup)
		animCtx, animCancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		w.animCancel = animCancel
		w.animDone = done
		w.mu.Unlock()
		go w.animate(animCtx, display, done)
	} else {
		w.mu.Unlock()
		fmt.Fprintf(w.out, "%s\n", colorize("⟳ "+msgAgentWarmup, colMuted))
	}
	go w.waitTimeout(timeoutCtx)
	if getSession != nil {
		pollCtx, pollCancel := context.WithCancel(context.Background())
		w.mu.Lock()
		w.pollCancel = pollCancel
		w.mu.Unlock()
		go w.pollStatus(pollCtx, getSession)
	}
}

// setPhase updates the warm-up banner with a short backend progress hint
// on its own grey line under the spinner.
func (w *warmupState) setPhase(phase string) {
	if w == nil {
		return
	}
	phase = strings.TrimSpace(phase)
	if phase == "" {
		return
	}
	w.mu.Lock()
	if !w.active || w.dismissed || w.phase == phase {
		w.mu.Unlock()
		return
	}
	w.phase = phase
	display, ok := w.out.(*promptDisplay)
	w.mu.Unlock()
	if ok {
		display.warmupSetPhase(phase)
		return
	}
	fmt.Fprintf(w.out, "%s\n", colorize(phase, colMuted))
}

// noteBackendEvent surfaces boot/lifecycle stream events on the warm-up banner
// instead of printing competing lines. Returns true when the event was
// consumed as warm-up progress (caller should skip normal render).
func (w *warmupState) noteBackendEvent(ev godo.HostedAgentEvent) bool {
	if w == nil || !w.isActive() {
		return false
	}
	phase := backendPhaseFromEvent(ev)
	if phase == "" {
		return false
	}
	w.setPhase(phase)
	return true
}

func backendPhaseFromEvent(ev godo.HostedAgentEvent) string {
	switch ev.Kind {
	case godo.HostedAgentEventKindSessionUpdated:
		if phase := sessionUpdatedPhase(ev.Payload); phase != "" {
			return phase
		}
		return "syncing session"
	case godo.HostedAgentEventKindRunSandboxAllocated:
		return "sandbox allocated"
	case godo.HostedAgentEventKindRunSandboxReleased:
		return "releasing sandbox"
	case godo.HostedAgentEventKindRunLog:
		if msg := runLogPhase(ev.Payload); msg != "" {
			return msg
		}
		return "runtime log"
	case godo.HostedAgentEventKindStreamState:
		var st godo.HostedAgentStreamState
		if err := json.Unmarshal(ev.Payload, &st); err == nil && st.State == godo.HostedAgentStreamStateCatchingUp {
			return "syncing event stream"
		}
	}
	return ""
}

func sessionUpdatedPhase(payload json.RawMessage) string {
	var p struct {
		Status  string `json:"status"`
		Message string `json:"message"`
		Phase   string `json:"phase"`
		State   string `json:"state"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return ""
	}
	if msg := strings.TrimSpace(p.Message); msg != "" {
		return truncateWarmupPhase(msg)
	}
	if phase := strings.TrimSpace(p.Phase); phase != "" {
		return truncateWarmupPhase(phase)
	}
	if state := strings.TrimSpace(p.State); state != "" {
		return truncateWarmupPhase(state)
	}
	if status := strings.TrimSpace(p.Status); status != "" {
		return backendPhaseFromStatus(godo.HostedAgentSessionStatus(status))
	}
	return ""
}

// run.log markers the runtime emits as machine-readable tokens rather than
// prose. godo does not export them; the producers are plano's
// agent_adapters::driver::emit::IDLE_MARKER_MESSAGE and hosted-agents'
// spi.RunLogMsgSessionIdleAwaitingUser, which pin the same two strings.
const (
	runLogMsgSessionIdleAwaitingUser = "session_idle_awaiting_user"
	runLogMsgInactivityTimeout       = "inactivity_timeout"
)

// isAgentIdleMarker reports whether a run.log payload is the runtime's
// agent-is-up-and-waiting marker.
func isAgentIdleMarker(payload json.RawMessage) bool {
	var p struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return false
	}
	return strings.TrimSpace(p.Message) == runLogMsgSessionIdleAwaitingUser
}

// humanRunLogMarker renders the known markers as prose. Without this the banner
// prints the token verbatim, since it captions itself with whatever run.log
// carries.
func humanRunLogMarker(msg string) string {
	switch msg {
	case runLogMsgSessionIdleAwaitingUser:
		return "agent ready"
	case runLogMsgInactivityTimeout:
		return "session idle"
	}
	return ""
}

// runLogMessage extracts the human-facing text from a run.log payload, with the
// machine-readable markers mapped to prose. Untruncated: the banner has one row
// to work with and truncates, the transcript does not.
func runLogMessage(payload json.RawMessage) string {
	var p struct {
		Message string `json:"message"`
		Text    string `json:"text"`
		Line    string `json:"line"`
	}
	if err := json.Unmarshal(payload, &p); err != nil {
		return ""
	}
	for _, s := range []string{p.Message, p.Text, p.Line} {
		msg := strings.TrimSpace(s)
		if msg == "" {
			continue
		}
		if human := humanRunLogMarker(msg); human != "" {
			return human
		}
		return msg
	}
	return ""
}

func runLogPhase(payload json.RawMessage) string {
	return truncateWarmupPhase(runLogMessage(payload))
}

func backendPhaseFromStatus(status godo.HostedAgentSessionStatus) string {
	switch status {
	case godo.HostedAgentSessionStatusProvisioning:
		return "provisioning sandbox"
	case godo.HostedAgentSessionStatusReady, godo.HostedAgentSessionStatusDetached:
		return "sandbox ready · starting agent"
	case godo.HostedAgentSessionStatusPaused:
		return "session paused"
	case godo.HostedAgentSessionStatusFailed:
		return "session failed"
	case godo.HostedAgentSessionStatusDestroying, godo.HostedAgentSessionStatusDestroyed:
		return "session tearing down"
	default:
		if s := humanSessionStatus(status); s != "" && s != "unspecified" {
			return s
		}
		return ""
	}
}

func truncateWarmupPhase(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 56 {
		return s[:53] + "…"
	}
	return s
}

func (w *warmupState) pollStatus(ctx context.Context, getSession func() (*do.HostedAgentSession, error)) {
	ticker := time.NewTicker(warmupStatusInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !w.isActive() {
				return
			}
			sess, err := getSession()
			if err != nil || sess == nil {
				continue
			}
			if phase := backendPhaseFromStatus(sess.Status); phase != "" {
				w.setPhase(phase)
			}
		}
	}
}

func (w *warmupState) animate(ctx context.Context, d *promptDisplay, done chan struct{}) {
	defer close(done)
	t := time.NewTicker(80 * time.Millisecond)
	defer t.Stop()
	ix := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ix = (ix + 1) % len(spinnerFrames)
			d.warmupSetFrame(spinnerFrames[ix])
		}
	}
}

// noteQueued reveals the queued-input notice once the user starts typing so
// attach makes it obvious their prompt is buffered until the agent is ready.
// Idempotent: subsequent calls are no-ops so a bracketed paste (which delivers
// hundreds of bytes) cannot force a full warm-up banner + prompt repaint on
// every byte — that left wrapping duplicates in the scrollback (MARSOHS-1095).
func (w *warmupState) noteQueued() {
	if w == nil {
		return
	}
	w.mu.Lock()
	if !w.active || w.dismissed || w.queued {
		w.mu.Unlock()
		return
	}
	w.queued = true
	display, ok := w.out.(*promptDisplay)
	w.mu.Unlock()
	if ok {
		display.warmupSetQueued(msgAgentWarmupQueued)
		return
	}
	fmt.Fprintf(w.out, "%s\n", colorize(msgAgentWarmupQueued, colMuted))
}

func (w *warmupState) waitTimeout(ctx context.Context) {
	<-ctx.Done()
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		w.clear()
	}
}

// clear dismisses the warm-up notice. Idempotent. When shown via the prompt
// banner, the spinner and queued rows are erased so they truly go away once
// the session is ready.
func (w *warmupState) clear() {
	if w == nil {
		return
	}
	w.mu.Lock()
	w.dismissed = true
	if !w.active {
		w.mu.Unlock()
		return
	}
	w.active = false
	w.queuedCount = 0
	w.queued = false
	timeoutCancel := w.timeoutCancel
	animCancel := w.animCancel
	animDone := w.animDone
	pollCancel := w.pollCancel
	w.timeoutCancel = nil
	w.animCancel = nil
	w.animDone = nil
	w.pollCancel = nil
	w.mu.Unlock()

	if timeoutCancel != nil {
		timeoutCancel()
	}
	if pollCancel != nil {
		pollCancel()
	}
	if animCancel != nil {
		animCancel()
	}
	if animDone != nil {
		<-animDone
	}
	if display, ok := w.out.(*promptDisplay); ok {
		display.warmupStop()
	}
}

// streamWithReconnect drains the SSE iterator and reconnects on transient
// errors. It shows Reconnecting... before each retry and gives up (printing
// msgReconnectFailed) only after maxAutoReconnectAttempts CONSECUTIVE failures.
// A connection that stays up for at least healthyStreamDuration before dropping
// is treated as a normal server idle timeout and resets the failure budget, so
// a long, quiet attach can recover from an unbounded number of idle drops.
func streamWithReconnect(
	ctx context.Context,
	svc do.HostedAgentsService,
	sessionID string,
	out io.Writer,
	pending *pendingHITL,
	cursor *eventCursor,
	thinking *thinkingState,
	warmup *warmupState,
) {
	dedup := &tokenDeduper{}
	backoff := initialReconnectBackoff
	failures := 0
	reconnecting := false
	// The pause in effect when the last connection ended, kept across attempts
	// so a connect that fails on the way back in is still explained by it.
	pausedBy := ""
	balanceExplained := false

	for {
		if ctx.Err() != nil {
			return
		}

		// Show the reconnect notice on every attempt after the first, whether
		// this is a retry after a failed connect or a fresh reconnect after a
		// healthy idle drop. The failure budget below governs when we give up;
		// it must not gate this message, since a healthy drop resets the budget
		// to zero and would otherwise silently suppress the notice.
		if reconnecting {
			fmt.Fprintf(out, "\n%s\n", msgReconnecting)
		}
		reconnecting = true

		opt := &godo.HostedAgentSessionStreamOptions{ReplayFrom: cursor.get()}
		stream, err := svc.StreamSession(ctx, sessionID, opt)
		if err != nil {
			thinking.stop()
			if msg, terminal := classifyStreamError(err); terminal {
				fmt.Fprintln(out, msg)
				return
			}
			failures++
			if failures >= maxAutoReconnectAttempts {
				fmt.Fprintf(out, "\n%s\n", giveUpMessage(pausedBy))
				return
			}
			if !reconnectSleepFn(ctx, backoff) {
				return
			}
			backoff = nextBackoff(backoff)
			continue
		}

		connectedAt := streamClock()
		superseded, pause := drainStream(stream, out, pending, cursor, thinking, warmup, dedup)
		// Only a connection that saw the session pause or resume has anything
		// to say about it. A connection that dropped before delivering an event
		// knows nothing, and must not report a paused session as running again.
		if pause.observed {
			pausedBy = pause.reason
			if !isZeroBalancePauseReason(pausedBy) {
				// Resumed, or paused for some other reason. Reopen the latch so
				// a balance pause later in this attach is explained again
				// rather than treated as the same episode.
				balanceExplained = false
			}
		}
		streamErr := stream.Err()
		stream.Close()

		if ctx.Err() != nil {
			return
		}

		thinking.stop()

		// Another connection from this device owns the session now. Reconnecting
		// would take it back and start an eviction loop between the two.
		if superseded {
			return
		}

		// A stream that ends right after a prepay pause was closed by the gate,
		// not dropped by the network. Reconnecting is still right — a top-off
		// in another window brings the session back and the stream with it —
		// but the "Reconnecting..." that follows reads as a connection fault
		// and leaves the one cause the user can actually fix unmentioned.
		if isZeroBalancePauseReason(pausedBy) && !balanceExplained {
			balanceExplained = true
			fmt.Fprintf(out, "\n%s\n", colorize(msgPausedStayingAttached, colMuted))
		}

		// An interactive attach ends only when the user detaches (ctx cancel,
		// handled above) or the session is gone (a terminal error). Any other
		// stream end is an unexpected drop we reconnect from — including a clean
		// EOF, which is how a server idle-timeout close looks (err == nil). A
		// genuinely finished session surfaces as a terminal error (404) on the
		// next connect, which stops the loop below.
		if streamErr != nil {
			if msg, terminal := classifyStreamError(streamErr); terminal {
				fmt.Fprintln(out, msg)
				return
			}
		}

		// A drop after a healthy, long-lived connection is a normal idle
		// timeout, not a failing session: reset the budget and backoff so the
		// attach keeps recovering. Only rapid, back-to-back drops accumulate
		// toward the give-up limit.
		if streamClock().Sub(connectedAt) >= healthyStreamDuration {
			failures = 0
			backoff = initialReconnectBackoff
		} else {
			failures++
		}
		if failures >= maxAutoReconnectAttempts {
			fmt.Fprintf(out, "\n%s\n", giveUpMessage(pausedBy))
			return
		}
		if !reconnectSleepFn(ctx, backoff) {
			return
		}
		backoff = nextBackoff(backoff)
	}
}

// reconnectSleepFn is the backoff wait between reconnect attempts. Tests may
// replace it to avoid real-time delays.
var reconnectSleepFn = sleepCtx

// classifyStreamError returns (user-facing message, terminal). Terminal
// errors stop the reconnect loop (auth, missing session, V0 single-connection
// rejection); status codes follow harness-api's apierr convention.
func classifyStreamError(err error) (string, bool) {
	msg, status, ok := agentAPIError(err)
	if !ok {
		return "", false
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound, http.StatusConflict:
		pretty := beautifyAgentError(err)
		var ape *agentPrettyError
		if errors.As(pretty, &ape) {
			if status == http.StatusConflict && ape.title == "Conflict" {
				// V0 single-connection rejection; prefer a clearer title.
				ape.title = "Session already attached elsewhere"
				ape.tips = []string{"Detach on the other device, then re-run doctl harness-runtime launch"}
			}
			if status == http.StatusNotFound {
				ape.title = "Session not found"
			}
			if reason := strings.TrimSpace(msg); reason != "" {
				ape.reason = reason
			}
			return "\n" + strings.TrimRight(formatStructuredError(uiEnv(), ape), "\n"), true
		}
		return "\n" + strings.TrimSpace(err.Error()), true
	}
	return "", false
}

// isRunTerminalErr reports the harness-api 409 returned when input is sent to
// a session whose run is already terminal; recovery is a fresh `agents start`.
func isRunTerminalErr(err error) bool {
	msg, status, ok := agentAPIError(err)
	return ok && status == http.StatusConflict &&
		strings.Contains(strings.ToLower(msg), "run is terminal")
}

// steerDisabledErr reports whether a steer was refused because steering is
// not enabled for the caller's team (open_harness_steer_turn off), as opposed
// to any other 403.
func steerDisabledErr(err error) bool {
	msg, status, ok := agentAPIError(err)
	return ok && status == http.StatusForbidden &&
		strings.Contains(strings.ToLower(msg), "steering is not enabled")
}

// agentAPIError unwraps err to a *godo.ErrorResponse and returns its effective
// message and HTTP status. The reason lives in NestedError.Message when the
// top-level Message is empty (harness-api's {"error":{...}} envelope).
func agentAPIError(err error) (message string, status int, ok bool) {
	var er *godo.ErrorResponse
	if !errors.As(err, &er) || er.Response == nil {
		return "", 0, false
	}
	msg := er.Message
	if msg == "" && er.NestedError != nil {
		msg = er.NestedError.Message
	}
	return msg, er.Response.StatusCode, true
}

// sessionLimitErr reports the 409 from `agents start` when the team has hit its
// active-session cap (e.g. "team is at the limit of 4 active sessions").
func sessionLimitErr(err error) bool {
	msg, status, ok := agentAPIError(err)
	if !ok || status != http.StatusConflict {
		return false
	}
	lower := strings.ToLower(msg)
	return strings.Contains(lower, "limit of") && strings.Contains(lower, "active sessions")
}

// drainStream consumes events until the iterator stops, rendering each one
// and updating the HITL pending map, the reconnect cursor, and the spinner.
//
// It returns superseded when the server reported that another connection from
// this device took over the session. That is the one stream end the caller must
// not reconnect from: re-attaching would supersede the connection that just
// superseded us, and the two would evict each other indefinitely.
//
// It also returns what this connection learned about the session being paused.
// renderReplayTruncated says that the replayed window is the session's head
// rather than this device's resume point, so the events in between are not in
// the pane. Without it the replay reads as a continuous transcript and a hole
// in the middle is indistinguishable from a session that was simply quiet —
// most often after another device drove the session past the replay window
// while this one was away.
//
// `logs` is the pointer rather than a fix because it replays the stored history
// from the start, so it has the part this window skipped. The session id comes
// off the control frame; the line degrades to the bare notice without it rather
// than printing a command that cannot be run.
func renderReplayTruncated(w io.Writer, sessionID string) {
	line := msgReplayTruncated
	if id := strings.TrimSpace(sessionID); id != "" {
		line = fmt.Sprintf("%s — run 'doctl %s logs %s' for the full transcript", line, agentCmdName, id)
	}
	fmt.Fprintf(w, "\n%s\n", colorize(line, colMuted))
}

// A stream that ends right after a pause did not drop — it was stopped, for a
// reason already known here — so the caller can explain the silence instead of
// reporting it as a connection failure.
func drainStream(stream *godo.HostedAgentSessionStream, out io.Writer, pending *pendingHITL, cursor *eventCursor, thinking *thinkingState, warmup *warmupState, dedup *tokenDeduper) (superseded bool, pause pauseOutcome) {
	acc := &msgAccumulator{}
	// Scoped to one connection: a reconnect resumes from the cursor set past
	// the pause event, so the pause is not replayed and cannot double-print.
	paused := &pauseTracker{}
	reasoning := &reasoningStreamer{out: out, thinking: thinking}
	// awaiting is a FIFO queue of HITL approvals whose lines haven't printed
	// yet: we hold each until a paired tool-call reveals the command being
	// approved, so the approval shows "● Approval required · <command>" on one
	// line. A queue (not a single slot) is required because the adapter can
	// enqueue several approvals before the matching tool calls arrive; pairing
	// them oldest-first keeps each line labelled instead of blanking the first.
	// The summary captured from the HITL payload is the fallback label when no
	// paired tool call arrives to name the command.
	var awaiting []awaitingApproval
	// hitlLabels remembers the label each approval line was rendered with, so
	// its resolution (run.human_input_received) can reprint the exact same
	// "<status>  ·  <label>  ·  <id>" line instead of a disconnected receipt —
	// entries are added wherever renderApprovalLine is called and removed once
	// the matching resolution renders.
	hitlLabels := map[string]string{}
	// tools holds each tool call between its start and its result so the pair
	// renders as one line — see toolLineTracker.
	tools := &toolLineTracker{}
	// announcePause settles the transcript and explains the pause once.
	//
	// A pause ends the turn, so unlike the other discrete events this one must
	// leave the spinner down: nothing further is coming until the user sends a
	// prompt or a top-off resumes the session, and a spinner left turning over
	// a stopped session is the "hung CLI" look the notice exists to prevent.
	announcePause := func(ev godo.HostedAgentEvent, subject, reason string) {
		warmup.clear()
		thinking.setTurnRunning(false)
		reasoning.end()
		thinking.stop()
		acc.flush(out)
		flushAwaitingApproval(out, &awaiting, hitlLabels)
		// A tool call caught in flight by the pause still gets its committed
		// line, rather than being dropped on the floor by the stream ending.
		tools.flush(out)
		dedup.reset()
		if paused.note(reason) {
			renderPauseNotice(out, subject, reason)
		}
		cursor.set(ev.EventID)
	}
	// A delivered steer can land while the reply it cut off is still arriving:
	// the agent switches as soon as it takes the steer, but the last words of
	// the old reply are already on their way and reach us after run.steered.
	// Printed as they come, those words land under the "↳ steered" line and
	// the new reply is glued onto them ("…interest inWindmills"). So the line
	// is held while tokens of the cut-off message (same source_event_id) keep
	// coming, and printed — after the old draft is closed — at the first event
	// that is anything else. Without a source id there is no telling the two
	// replies apart, and the line prints at once as before.
	var lastTokenSrc string
	var heldSteer *godo.HostedAgentEvent
	var heldSteerSrc string
	releaseSteer := func() {
		if heldSteer == nil {
			return
		}
		ev := *heldSteer
		heldSteer = nil
		reasoning.end()
		thinking.stop()
		acc.flush(out)
		dedup.reset()
		renderEvent(out, ev)
	}
	for stream.Next() {
		ev := stream.Current()

		if heldSteer != nil && ev.Kind != godo.HostedAgentEventKindStreamState &&
			ev.Kind != godo.HostedAgentEventKindRunLog && !continuesCutOffReply(ev, heldSteerSrc) {
			releaseSteer()
		}

		// stream.state reports the health of the connection, not session
		// activity, so it never renders as an event and never moves the cursor.
		// Two of its states still have something to say to the user.
		if ev.Kind == godo.HostedAgentEventKindStreamState {
			var st godo.HostedAgentStreamState
			if err := json.Unmarshal(ev.Payload, &st); err == nil {
				switch {
				case st.State == godo.HostedAgentStreamStateSuperseded:
					reasoning.end()
					thinking.stop()
					acc.flush(out)
					flushAwaitingApproval(out, &awaiting, hitlLabels)
					tools.flush(out)
					fmt.Fprintf(out, "\n%s\n", msgSuperseded)
					return true, paused.outcome()
				case st.State == godo.HostedAgentStreamStateCatchingUp && st.Truncated:
					// The frame precedes the replayed events, so the notice
					// lands where it belongs: above the window it describes.
					renderReplayTruncated(out, ev.SessionID)
				}
			}
			_ = warmup.noteBackendEvent(ev)
			continue
		}

		switch ev.Kind {
		case godo.HostedAgentEventKindHITLRequested:
			var p hitlRequestedPayload
			if err := json.Unmarshal(ev.Payload, &p); err == nil {
				pending.setElicitation(p.id(), p)
			}
		case godo.HostedAgentEventKindHITLResolved:
			var p hitlResolvedPayload
			if err := json.Unmarshal(ev.Payload, &p); err == nil {
				pending.clearIf(p.HitlID)
			}
		}

		switch ev.Kind {
		case godo.HostedAgentEventKindRunStarted, godo.HostedAgentEventKindRunResumed:
			warmup.clear()
			// The session is running again, so the pause on screen is history:
			// reopen the latch or a second pause later in this attach would be
			// suppressed as a duplicate of the first.
			paused.clear()
			if ev.Kind == godo.HostedAgentEventKindRunStarted {
				thinking.startTurn(ev.RunID)
			} else {
				thinking.setTurnRunning(true)
			}
			reasoning.end()
			thinking.stop()
			acc.flush(out)
			flushAwaitingApproval(out, &awaiting, hitlLabels)
			dedup.reset()
			renderEvent(out, ev)
			thinking.start()
		case godo.HostedAgentEventKindTokenChunk:
			warmup.clear()
			var p tokenChunkPayload
			if err := json.Unmarshal(ev.Payload, &p); err == nil && dedup.allow(p.Text) {
				if !p.IsReasoning {
					lastTokenSrc = ev.SourceEventID
				}
				if p.IsReasoning {
					// SPI TokenChunk.is_reasoning: stream live and separately
					// from the final answer, which starts at the first
					// is_reasoning=false chunk.
					reasoning.stream(p.Text)
				} else if _, ok := out.(streamReplacer); ok && stylingEnabled {
					// Live draft on the attach display; flush replaces it with
					// markdown once the turn completes.
					reasoning.endNoResume()
					thinking.stop()
					acc.streamLive(out, p.Text)
				} else {
					acc.add(p.Text)
					// Buffered (not streamed raw) because the whole point is a
					// clean markdown render once the message is complete; the
					// live preview keeps the spinner from looking dead in the
					// meantime.
					label := thinkingPreviewLabel(acc.previewTail())
					// endWithLabel (not end()+setLabel): if this chunk is the
					// one closing out a reasoning block, the spinner it
					// resumes should show this preview on its very first
					// frame — otherwise defaultThinkingLabel flashes before
					// setLabel catches up.
					reasoning.endWithLabel(label)
					thinking.setLabel(label)
				}
			}
		case godo.HostedAgentEventKindHITLRequested:
			warmup.clear()
			reasoning.end()
			thinking.stop()
			acc.flush(out)
			dedup.reset()
			var p hitlRequestedPayload
			if err := json.Unmarshal(ev.Payload, &p); err == nil {
				if p.isMCPElicitation() {
					// An MCP elicitation is self-contained — message, URL/schema,
					// tool context all ride this one payload — so it renders
					// immediately rather than waiting on a paired tool_call_started
					// the way a bash/GitHub approval does.
					hitlLabels[p.id()] = p.commandSummary()
					renderApprovalLine(out, p.id(), p.commandSummary())
					renderElicitationCard(out, p)
				} else {
					// Queue until a paired tool_call_started names the command; on
					// reattach the server re-injects only this frame, so summary
					// must come from the HITL payload itself (details.command).
					awaiting = append(awaiting, awaitingApproval{id: p.id(), summary: p.commandSummary()})
				}
			}
		case godo.HostedAgentEventKindToolCallStarted:
			warmup.clear()
			reasoning.end()
			thinking.stop()
			acc.flush(out)
			dedup.reset()
			var p toolCallStartedPayload
			_ = json.Unmarshal(ev.Payload, &p)
			cmd := p.commandLine()
			if len(awaiting) > 0 {
				// Pair with the oldest waiting approval. Prefer the tool call's
				// command; fall back to the label the HITL payload carried so
				// the line is never blank. An approval line is never deferred —
				// you can't be asked to approve a command you can't see.
				a := awaiting[0]
				awaiting = awaiting[1:]
				if cmd == "" {
					cmd = a.summary
				}
				hitlLabels[a.id] = cmd
				renderApprovalLine(out, a.id, cmd)
			} else if label := tools.start(out, p.ToolCallID, cmd, thinking.isSticky()); label != "" {
				// Deferred: the command becomes the spinner's caption for as
				// long as the call runs, and the committed line prints once,
				// with its result, on tool_call_completed. startWithLabel
				// rather than start + setLabel because start() blanks the
				// label, which would flash the generic caption first.
				thinking.startWithLabel(toolSpinnerLabel(label))
			}
		case godo.HostedAgentEventKindToolCallCompleted:
			warmup.clear()
			reasoning.end()
			thinking.stop()
			acc.flush(out)
			flushAwaitingApproval(out, &awaiting, hitlLabels)
			dedup.reset()
			var p toolCallCompletedPayload
			if err := json.Unmarshal(ev.Payload, &p); err == nil {
				tools.finish(out, p)
			}
		case godo.HostedAgentEventKindRunCompleted, godo.HostedAgentEventKindRunFailed:
			warmup.clear()
			reasoning.end()
			thinking.stop()
			acc.flush(out)
			flushAwaitingApproval(out, &awaiting, hitlLabels)
			dedup.reset()
			// Before the run's own summary, so a call that never reported a
			// result still reads as part of the run rather than trailing after
			// its closing line.
			tools.flush(out)
			renderEvent(out, ev)
		case godo.HostedAgentEventKindHITLResolved:
			warmup.clear()
			reasoning.end()
			thinking.stop()
			acc.flush(out)
			flushAwaitingApproval(out, &awaiting, hitlLabels)
			dedup.reset()
			var p hitlResolvedPayload
			if err := json.Unmarshal(ev.Payload, &p); err == nil {
				label := hitlLabels[p.HitlID]
				delete(hitlLabels, p.HitlID)
				if p.cancelled() {
					renderHITLStatusLine(out, boldColor("■ Cancelled", colMuted), label, "", p.HitlID)
				} else {
					renderApprovalResolvedLine(out, p.HitlID, label, p.Outcome)
				}
			}
		case hostedAgentEventKindRunSteered:
			if acc.buf.Len() > 0 && lastTokenSrc != "" && steerDelivered(ev) {
				held := ev
				heldSteer, heldSteerSrc = &held, lastTokenSrc
				break
			}
			warmup.clear()
			reasoning.end()
			thinking.stop()
			acc.flush(out)
			flushAwaitingApproval(out, &awaiting, hitlLabels)
			dedup.reset()
			renderEvent(out, ev)
		case godo.HostedAgentEventKindRunLog:
			// renderEvent prints nothing for run.log, and the runtime emits it
			// interleaved with token chunks. Flushing the accumulator on it cut
			// a streaming message into separately-rendered blocks — one sentence
			// arriving as three, with blank lines where the invisible event was.
			// Feed the warm-up banner, advance the cursor, disturb nothing else.
			//
			// The idle marker is the exception: it is the runtime saying the
			// agent process is up and parked waiting for a prompt, which is the
			// question the warm-up notice exists to answer. Every other dismissal
			// waits for output (run.started, a token) or the 60s timeout, so an
			// idle session used to sit under "warming up" for the full minute
			// after it was ready.
			if isAgentIdleMarker(ev.Payload) {
				warmup.clear()
			} else {
				warmup.noteBackendEvent(ev)
			}
			cursor.set(ev.EventID)
			continue
		case godo.HostedAgentEventKindRunPaused:
			var p runPausedPayload
			// Render even on a malformed payload: an unexplained pause is worse
			// than one with no reason attached.
			_ = json.Unmarshal(ev.Payload, &p)
			announcePause(ev, pauseSubjectRun, p.Reason)
			continue
		case godo.HostedAgentEventKindSessionUpdated:
			var p sessionUpdatedPayload
			_ = json.Unmarshal(ev.Payload, &p)
			if p.announcesPause() {
				// The one session.updated that is not boot noise. Folding a
				// pause into the warm-up banner hid it twice over: the banner
				// is a transient one-liner, and it is dismissed by the next
				// event — which, for a paused session, never comes.
				announcePause(ev, pauseSubjectSession, p.PauseReason)
				continue
			}
			fallthrough
		case godo.HostedAgentEventKindRunSandboxAllocated,
			godo.HostedAgentEventKindRunSandboxReleased:
			// Boot/lifecycle noise during warm-up — fold into the banner instead
			// of printing competing lines or dismissing the notice.
			if warmup.noteBackendEvent(ev) {
				continue
			}
			reasoning.end()
			thinking.stop()
			acc.flush(out)
			flushAwaitingApproval(out, &awaiting, hitlLabels)
			dedup.reset()
			renderEvent(out, ev)
		default:
			warmup.clear()
			reasoning.end()
			thinking.stop()
			acc.flush(out)
			flushAwaitingApproval(out, &awaiting, hitlLabels)
			dedup.reset()
			renderEvent(out, ev)
		}

		// A finished run means the server has cancelled any still-pending tool
		// calls, so flush the local queue rather than leave stale entries.
		if ev.Kind == godo.HostedAgentEventKindRunCompleted || ev.Kind == godo.HostedAgentEventKindRunFailed {
			thinking.setTurnRunning(false)
			if n := pending.reset(); n > 0 {
				fmt.Fprintf(out, "(%d pending approval(s) cancelled — run ended)\n", n)
			}
		}

		// Every other case above stops the spinner before printing its own
		// discrete line, so restart it here — once, after whatever just
		// rendered — for as long as the run is still open. This is what makes
		// "Run in progress" sticky across the whole run instead of just the
		// gap before the first token: a tool call that takes 7 seconds
		// otherwise looks identical to a hung session. Skip it while a HITL
		// approval is pending (that already has its own visible y/n/d
		// prompt); skip it for the non-interactive fallback (isSticky false)
		// so a piped/line-mode consumer doesn't get the one-shot notice
		// reprinted after every event; and skip it for TokenChunk, which
		// manages the spinner itself (reasoningStreamer stops it for exactly
		// one reasoning block and restarts it on end(), while the buffered
		// final-answer path never stops it at all) — restarting here too
		// would fight that pairing and reinit the spinner mid-line.
		if ev.Kind != godo.HostedAgentEventKindTokenChunk &&
			thinking.isTurnRunning() && pending.len() == 0 && thinking.isSticky() {
			thinking.start()
		}

		cursor.set(ev.EventID)
	}
	// Stream ended without a terminal run event (e.g. transient disconnect):
	// render whatever assistant text we have so it isn't lost.
	releaseSteer()
	reasoning.end()
	thinking.stop()
	acc.flush(out)
	flushAwaitingApproval(out, &awaiting, hitlLabels)
	tools.flush(out)
	return false, paused.outcome()
}

// awaitingApproval is a HITL approval whose line is deferred until a paired
// tool call names the command. summary is the fallback label extracted from the
// HITL payload itself, used when no paired tool call arrives.
type awaitingApproval struct {
	id      string
	summary string
}

// flushAwaitingApproval prints any still-unpaired approval lines (oldest
// first), using the label captured from each HITL payload when no tool call
// named the command, then clears the queue. Each printed label is recorded in
// hitlLabels (may be nil) so the eventual resolution can reprint the same
// label instead of a disconnected receipt.
func flushAwaitingApproval(out io.Writer, awaiting *[]awaitingApproval, hitlLabels map[string]string) {
	for _, a := range *awaiting {
		if hitlLabels != nil {
			hitlLabels[a.id] = a.summary
		}
		renderApprovalLine(out, a.id, a.summary)
	}
	*awaiting = nil
}

// minDedupeLen keeps short, legitimately-repeated output (e.g. "ok\n") from
// being swallowed; double-emitted reasoning blocks are always longer.
const minDedupeLen = 8

// tokenDeduper drops a run.token_delta that repeats the whole segment already
// printed in the current text run — some adapters stream the model's reasoning
// live and then re-send it as one consolidated delta.
type tokenDeduper struct {
	seg strings.Builder
}

func (d *tokenDeduper) allow(text string) bool {
	if text == "" {
		return true
	}
	if d.seg.Len() >= minDedupeLen && text == d.seg.String() {
		return false
	}
	d.seg.WriteString(text)
	return true
}

func (d *tokenDeduper) reset() {
	d.seg.Reset()
}

func nextBackoff(cur time.Duration) time.Duration {
	next := cur * 2
	if next > maxReconnectBackoff {
		return maxReconnectBackoff
	}
	return next
}

// sleepCtx waits for d or returns false immediately if ctx is cancelled.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// pendingEntry is one HITL approval waiting on the user.
type pendingEntry struct {
	id     string
	action string // tool / kind hint shown by /pending; "" if unknown
}

// pendingHITL is a FIFO queue of HITL approvals. The head (entries[0]) is
// what single-keystroke y/n/d resolves; the rest are surfaced by /pending and
// resolvable by explicit id via /a /r /d.
type pendingHITL struct {
	mu      sync.Mutex
	entries []pendingEntry
	// elicitations holds the full payload for any entry that's an MCP
	// elicitation, so handleAttachByte can tell a data form (needs its own
	// field-by-field prompt) from a plain approve/reject/defer verdict.
	// Absent (rather than embedded on pendingEntry) so every existing caller
	// that only ever had an action label keeps working unchanged.
	elicitations map[string]hitlRequestedPayload
}

// set enqueues id at the tail if not already queued. action is optional and
// used only for display; pass "" if unknown. Re-enqueueing the same id is a
// no-op so duplicate HITLRequested events (e.g. SSE replay) don't double-up.
func (p *pendingHITL) set(id string, action ...string) {
	if id == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, e := range p.entries {
		if e.id == id {
			return
		}
	}
	a := ""
	if len(action) > 0 {
		a = action[0]
	}
	p.entries = append(p.entries, pendingEntry{id: id, action: a})
}

// setElicitation is set plus recording the full payload, so a data-form
// elicitation can be told apart from a plain verdict once it reaches the head
// of the queue.
func (p *pendingHITL) setElicitation(id string, payload hitlRequestedPayload) {
	p.set(id, payload.actionLabel())
	if id == "" {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.elicitations == nil {
		p.elicitations = map[string]hitlRequestedPayload{}
	}
	p.elicitations[id] = payload
}

// elicitation returns the payload recorded by setElicitation for id, if any.
func (p *pendingHITL) elicitation(id string) (hitlRequestedPayload, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	payload, ok := p.elicitations[id]
	return payload, ok
}

// get returns the head (oldest) id, or "" if the queue is empty.
func (p *pendingHITL) get() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.entries) == 0 {
		return ""
	}
	return p.entries[0].id
}

// clearIf removes id from anywhere in the queue. Used by both the optimistic
// post-resolve clear and the server's HITLResolved event, which may target
// a non-head entry (resolved by another device or by /a <id>).
func (p *pendingHITL) clearIf(id string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i, e := range p.entries {
		if e.id == id {
			p.entries = append(p.entries[:i], p.entries[i+1:]...)
			delete(p.elicitations, id)
			return
		}
	}
}

// len returns the queue depth (used to flip the prompt to show "(N pending)").
func (p *pendingHITL) len() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.entries)
}

// list returns a snapshot of all pending entries in arrival order.
func (p *pendingHITL) list() []pendingEntry {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make([]pendingEntry, len(p.entries))
	copy(out, p.entries)
	return out
}

// reset drops every queued entry and returns how many were cleared.
func (p *pendingHITL) reset() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(p.entries)
	p.entries = nil
	p.elicitations = nil
	return n
}

func attachLoop(c *CmdConfig, svc do.HostedAgentsService, sessionID string, in io.Reader, state *attachState, thinking *thinkingState) error {
	pending := state.pending
	reader := bufio.NewReader(in)
	lines := startAttachLineReader(reader)
	var pendingLine *attachLineRead
	interactiveLineMode := false
	if f, ok := in.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		interactiveLineMode = true
	}
	for {
		fmt.Fprint(c.Out, "\n", attachPrompt(pending))

		// HITL pending + TTY: single keystroke decides. Non-TTY falls back to
		// the bufio line-mode branch below.
		if id := pending.get(); id != "" {
			outcome, key, action := readHITLKeystroke(in)
			switch action {
			case hitlKeyResolve:
				fmt.Fprintf(c.Out, "%c\n", key)
				if err := svc.ResolveHITL(sessionID, id, &godo.HostedAgentResolveHITLRequest{
					Outcome: outcome,
					Source:  godo.HostedAgentResolutionSourceInlineKeystroke,
				}); err != nil {
					reportHITLResolveErr(c, state, err)
				} else {
					// Clear client-side now; the server's HITLResolved event
					// will arrive over SSE and call clearIf again (idempotent).
					// Without this, the next loop iteration re-enters raw mode
					// and blocks on stdin until the SSE round-trip completes,
					// which the user sees as "had to press Enter after y".
					pending.clearIf(id)
				}
				continue
			case hitlKeyDetach:
				fmt.Fprintln(c.Out)
				printDetachNotice(c.Out, state.sessionRef)
				return nil
			case hitlKeyIgnore:
				fmt.Fprintln(c.Out, "(press y, n, or d to resolve the pending approval, or Ctrl-D to detach — session keeps running)")
				continue
			case hitlKeyFallback:
				// Non-TTY — fall through to line mode.
			}
		}

		read := nextAttachLine(lines, &pendingLine)
		line, err := read.line, read.err
		if errors.Is(err, io.EOF) {
			fmt.Fprintln(c.Out)
			printDetachNotice(c.Out, state.sessionRef)
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Line-mode HITL shortcut (piped input only).
		if outcome, ok := hitlLetterShortcut(line); ok {
			if id := pending.get(); id != "" {
				if err := svc.ResolveHITL(sessionID, id, &godo.HostedAgentResolveHITLRequest{
					Outcome: outcome,
					Source:  godo.HostedAgentResolutionSourceInlineKeystroke,
				}); err != nil {
					reportHITLResolveErr(c, state, err)
				} else {
					pending.clearIf(id)
				}
				continue
			}
		}
		if strings.HasPrefix(line, "/") {
			if isAttachExitCommand(line) {
				printDetachNotice(c.Out, state.sessionRef)
				return nil
			}
			if err := handleAttachCommand(c, svc, sessionID, line, pending); err != nil {
				fmt.Fprintf(c.Out, "error: %v\n", err)
			}
			continue
		}
		if batched := collectAttachLines(line, lines, &pendingLine, false); len(batched) > 1 {
			line = strings.Join(batched, "\n")
			fmt.Fprintln(c.Out, colorize("Detected rapid multiline input; sending it as one message.", colMuted))
		}
		if n, ok := needsLargePasteConfirmation(line); ok && interactiveLineMode {
			decision, err := confirmLargePasteLineMode(c.Out, n, lines, &pendingLine)
			if errors.Is(err, io.EOF) {
				fmt.Fprintln(c.Out)
				printDetachNotice(c.Out, state.sessionRef)
				return nil
			}
			if err != nil {
				return err
			}
			switch decision {
			case largePasteSendTogether:
			case largePasteSendSeparately:
				for _, part := range splitSubmittedLines(line) {
					if detach := processAttachLine(c, svc, sessionID, part, state, nil, thinking); detach {
						return nil
					}
				}
				continue
			case largePasteDiscard:
				fmt.Fprintln(c.Out, colorize("large paste discarded", colMuted))
				continue
			}
		}
		// Ack immediately; the first agent token can be tens of seconds away
		// and without this users re-submit, spawning a duplicate run.
		turnRunning := thinking != nil && thinking.isTurnRunning()
		if _, err := svc.SendInput(sessionID, &godo.HostedAgentSendInputRequest{Text: line}); err != nil {
			if isRunTerminalErr(err) {
				printSessionEndedNotice(c.Out, state.sessionRef)
				return nil
			}
			if prepayBlockedErr(err) {
				printPrepayBlocked(c, state, err)
				continue
			}
			fmt.Fprintf(c.Out, "send failed: %v\n", err)
			continue
		}
		state.clearPrepayBlocked()
		printAttachSendAck(c.Out, nil, turnRunning)
	}
}

type attachLineRead struct {
	line string
	err  error
}

var attachLineBatchWindow = 40 * time.Millisecond

const largePasteConfirmMinLines = 6

func startAttachLineReader(reader *bufio.Reader) <-chan attachLineRead {
	ch := make(chan attachLineRead, 1)
	go func() {
		defer close(ch)
		for {
			line, err := reader.ReadString('\n')
			ch <- attachLineRead{line: line, err: err}
			if err != nil {
				return
			}
		}
	}()
	return ch
}

func nextAttachLine(lines <-chan attachLineRead, pending **attachLineRead) attachLineRead {
	if *pending != nil {
		read := **pending
		*pending = nil
		return read
	}
	read, ok := <-lines
	if !ok {
		return attachLineRead{err: io.EOF}
	}
	return read
}

func collectAttachLines(first string, lines <-chan attachLineRead, pending **attachLineRead, openAI bool) []string {
	if strings.HasPrefix(first, "/") {
		return []string{first}
	}
	collected := []string{first}
	timer := time.NewTimer(attachLineBatchWindow)
	defer timer.Stop()
	for {
		select {
		case read, ok := <-lines:
			if !ok {
				return collected
			}
			if read.err != nil {
				*pending = &read
				return collected
			}
			line := strings.TrimSpace(read.line)
			if line == "" {
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(attachLineBatchWindow)
				continue
			}
			if strings.HasPrefix(line, "/") || (!openAI && hitlShortcutOnly(line)) {
				*pending = &attachLineRead{line: line}
				return collected
			}
			collected = append(collected, line)
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			timer.Reset(attachLineBatchWindow)
		case <-timer.C:
			return collected
		}
	}
}

func hitlShortcutOnly(line string) bool {
	_, ok := hitlLetterShortcut(line)
	return ok
}

func confirmLargePasteLineMode(out io.Writer, linesCount int, lines <-chan attachLineRead, pending **attachLineRead) (largePasteDecision, error) {
	fmt.Fprintf(out, "You pasted %d lines. Send them together as one message? [y/N] ", linesCount)
	read := nextAttachLine(lines, pending)
	if read.err != nil {
		return largePasteDiscard, read.err
	}
	answer := strings.ToLower(strings.TrimSpace(read.line))
	switch answer {
	case "y", "yes":
		return largePasteSendTogether, nil
	case "discard", "cancel":
		return largePasteDiscard, nil
	default:
		return largePasteSendSeparately, nil
	}
}

func largePasteLineCount(text string) int {
	if strings.TrimSpace(text) == "" {
		return 0
	}
	return strings.Count(text, "\n") + 1
}

func needsLargePasteConfirmation(text string) (int, bool) {
	n := largePasteLineCount(text)
	return n, n >= largePasteConfirmMinLines
}

func splitSubmittedLines(text string) []string {
	parts := strings.Split(text, "\n")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// attachPrompt reflects the HITL queue depth so the user knows when more than
// one approval is waiting. The single-keystroke shortcut always targets the
// head; the count nudges the user to use /pending if they want to see the rest.
func attachPrompt(pending *pendingHITL) string {
	n := pending.len()
	switch {
	case n == 0:
		return "> "
	case n == 1:
		return "[y/n/d] > "
	default:
		return fmt.Sprintf("[y/n/d] (%d pending) > ", n)
	}
}

const attachInputHistoryCap = 100

// attachState bundles the line buffer, pending HITL id, and the synchronized
// display that the SSE goroutine writes through.
type attachState struct {
	pending    *pendingHITL
	display    *promptDisplay
	sessionRef string     // name or id for detach messaging
	mu         sync.Mutex // guards lineBuf, cursor, and hitlSel
	lineBuf    []byte
	cursor     int // byte index into lineBuf (ASCII-only input today)
	hitlSel    int // highlighted HITL menu option: 0 approve, 1 reject, 2 defer
	escSeq     []byte
	escAt      time.Time // when escSeq's leading ESC arrived; see loneEscTimeout
	pasting    bool
	confirm    *largePasteConfirmation
	// form drives a schema-bearing MCP elicitation's field-by-field prompt.
	// Set once the head of pending is recognized as hitlShapeForm; cleared on
	// submit, resolve failure, or detach.
	form *elicitationForm
	// prepayNotified latches the add-funds card to once per gate episode, so
	// retrying in a tight loop does not wallpaper the terminal. Guarded by mu.
	prepayNotified bool
	// Input history for bash-style ↑/↓ recall within this attach session.
	history   []string
	histIndex int    // len(history) means draft/new line; 0..len-1 browses history
	histDraft []byte // saved draft when ↑ is first pressed
	// dispatch, when set, runs a blocking API request off the input loop; see
	// call. attachLoopTTY installs it. Set once before the loop starts.
	dispatch func(func() (detach bool))
	// cancelTurn, when set, is what Ctrl-C and a lone Esc on an empty prompt
	// do: ask the server to stop the open turn. It reports whether a cancel
	// was sent. attachLoopTTY installs it; without it Esc only ever clears the
	// line and Ctrl-C always detaches.
	cancelTurn func() bool
}

type largePasteConfirmation struct {
	text  string
	lines int
	// queue is set when the paste was submitted with Tab: it goes to the next
	// turn rather than steering the one running.
	queue bool
}

type largePasteDecision int

const (
	largePasteSendTogether largePasteDecision = iota
	largePasteSendSeparately
	largePasteDiscard
)

func newAttachState(out io.Writer, pending *pendingHITL) *attachState {
	s := &attachState{pending: pending}
	s.display = &promptDisplay{
		out:    out,
		prompt: s.promptString,
		lineBuf: func() string {
			s.mu.Lock()
			defer s.mu.Unlock()
			return displayInputBuffer(s.lineBuf)
		},
		cursorPos: func() int {
			s.mu.Lock()
			defer s.mu.Unlock()
			return s.cursor
		},
	}
	return s
}

// call runs fn, which performs a blocking API request.
//
// In raw mode Ctrl-C is a byte the input loop has to read, not a signal, so a
// request made from inside that loop makes the session uninterruptible for as
// long as the server takes to answer — and these requests carry no deadline.
// With a dispatcher installed, fn is handed to attachLoopTTY's worker and this
// returns immediately; fn's detach verdict reaches the loop by its own route.
// Without one (line mode, unit tests) fn runs inline and its result is passed
// straight back, so nothing about the synchronous paths changes.
func (s *attachState) call(fn func() (detach bool)) (detach bool) {
	if s.dispatch == nil {
		return fn()
	}
	s.dispatch(fn)
	return false
}

// promptString is the raw-mode prompt. With no pending approval it's the plain
// input prompt; while an approval is pending it becomes the arrow-navigable
// approve/reject/defer menu.
func (s *attachState) promptString() string {
	s.mu.Lock()
	confirm := s.confirm
	sel := s.hitlSel
	form := s.form
	s.mu.Unlock()
	if confirm != nil {
		return fmt.Sprintf("You pasted %d lines. Send them together as one message? [y/N] ", confirm.lines)
	}
	if form != nil {
		return form.promptString()
	}
	n := s.pending.len()
	if n == 0 {
		return attachPlainPrompt
	}
	return hitlMenuPrompt(sel, n)
}

// moveHITLSelection shifts the highlighted menu option, wrapping around.
func (s *attachState) moveHITLSelection(delta int) {
	s.mu.Lock()
	s.hitlSel = ((s.hitlSel+delta)%3 + 3) % 3
	s.mu.Unlock()
}

func (s *attachState) hitlSelection() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hitlSel
}

func (s *attachState) resetHITLSelection() {
	s.mu.Lock()
	s.hitlSel = 0
	s.mu.Unlock()
}

func (s *attachState) setLargePasteConfirmation(text string, lines int, queue bool) {
	s.mu.Lock()
	s.confirm = &largePasteConfirmation{text: text, lines: lines, queue: queue}
	s.mu.Unlock()
}

func (s *attachState) takeLargePasteConfirmation() *largePasteConfirmation {
	s.mu.Lock()
	defer s.mu.Unlock()
	confirm := s.confirm
	s.confirm = nil
	return confirm
}

func (s *attachState) largePasteConfirmation() *largePasteConfirmation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.confirm
}

func (s *attachState) setElicitationForm(f *elicitationForm) {
	s.mu.Lock()
	s.form = f
	s.mu.Unlock()
}

func (s *attachState) elicitationForm() *elicitationForm {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.form
}

func (s *attachState) clearElicitationForm() {
	s.mu.Lock()
	s.form = nil
	s.mu.Unlock()
}

// moveLineCursor shifts the text-input caret by delta bytes, clamped to the
// line buffer. Returns whether the caret actually moved.
func (s *attachState) moveLineCursor(delta int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := s.cursor + delta
	if next < 0 {
		next = 0
	}
	if next > len(s.lineBuf) {
		next = len(s.lineBuf)
	}
	if next == s.cursor {
		return false
	}
	s.cursor = next
	return true
}

// moveLineCursorToWord jumps the caret one word left (delta < 0) or right.
// Returns whether the caret actually moved.
func (s *attachState) moveLineCursorToWord(delta int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := wordEndAfter(s.lineBuf, s.cursor)
	if delta < 0 {
		next = wordStartBefore(s.lineBuf, s.cursor)
	}
	if next == s.cursor {
		return false
	}
	s.cursor = next
	return true
}

// moveLineCursorToEdge jumps the caret to the start (delta < 0) or the end of
// the line. Returns whether the caret actually moved.
func (s *attachState) moveLineCursorToEdge(delta int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := 0
	if delta > 0 {
		next = len(s.lineBuf)
	}
	if next == s.cursor {
		return false
	}
	s.cursor = next
	return true
}

// deleteWordBefore kills the word to the left of the caret. Ctrl-W passes
// spaceDelimited so it takes the whole whitespace-delimited token, matching
// bash; Meta+Backspace passes false for readline's alphanumeric word.
func (s *attachState) deleteWordBefore(spaceDelimited bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	from := wordStartBefore(s.lineBuf, s.cursor)
	if spaceDelimited {
		from = tokenStartBefore(s.lineBuf, s.cursor)
	}
	return s.deleteLineRangeLocked(from, s.cursor)
}

// deleteWordAfter kills the word to the right of the caret (Meta+D).
func (s *attachState) deleteWordAfter() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deleteLineRangeLocked(s.cursor, wordEndAfter(s.lineBuf, s.cursor))
}

// deleteToLineEdge kills from the caret to the start (delta < 0, Ctrl-U) or to
// the end of the line (delta > 0, Ctrl-K).
func (s *attachState) deleteToLineEdge(delta int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if delta < 0 {
		return s.deleteLineRangeLocked(0, s.cursor)
	}
	return s.deleteLineRangeLocked(s.cursor, len(s.lineBuf))
}

// deleteRuneAtCursor removes the rune under the caret, leaving the caret put —
// the Delete key, as opposed to Backspace.
func (s *attachState) deleteRuneAtCursor() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.cursor >= len(s.lineBuf) {
		return false
	}
	_, size := utf8.DecodeRune(s.lineBuf[s.cursor:])
	return s.deleteLineRangeLocked(s.cursor, s.cursor+size)
}

// deleteLineRangeLocked removes [from,to) and leaves the caret at from. Offsets
// come from the word scanners below, so they always land on a rune boundary.
func (s *attachState) deleteLineRangeLocked(from, to int) bool {
	if from < 0 {
		from = 0
	}
	if to > len(s.lineBuf) {
		to = len(s.lineBuf)
	}
	if from >= to {
		return false
	}
	s.lineBuf = append(s.lineBuf[:from], s.lineBuf[to:]...)
	s.cursor = from
	s.exitHistoryBrowseOnEditLocked()
	return true
}

// wordRune reports whether r counts as part of a word for Meta+B / Meta+F /
// Meta+D / Meta+Backspace, which move over runs of alphanumerics.
func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// wordStartBefore returns the offset of the start of the word preceding pos:
// skip any separators, then the word itself. Scans by rune so a pasted
// multibyte character can't be split down the middle.
func wordStartBefore(buf []byte, pos int) int {
	for pos > 0 {
		r, size := utf8.DecodeLastRune(buf[:pos])
		if wordRune(r) {
			break
		}
		pos -= size
	}
	for pos > 0 {
		r, size := utf8.DecodeLastRune(buf[:pos])
		if !wordRune(r) {
			break
		}
		pos -= size
	}
	return pos
}

// wordEndAfter returns the offset just past the word following pos.
func wordEndAfter(buf []byte, pos int) int {
	for pos < len(buf) {
		r, size := utf8.DecodeRune(buf[pos:])
		if wordRune(r) {
			break
		}
		pos += size
	}
	for pos < len(buf) {
		r, size := utf8.DecodeRune(buf[pos:])
		if !wordRune(r) {
			break
		}
		pos += size
	}
	return pos
}

// tokenStartBefore returns the offset of the start of the whitespace-delimited
// token preceding pos. This is Ctrl-W's unit, which is wider than a word: in
// "docs/agents.md" Ctrl-W kills the whole path where Meta+Backspace kills only
// "md".
func tokenStartBefore(buf []byte, pos int) int {
	for pos > 0 {
		r, size := utf8.DecodeLastRune(buf[:pos])
		if !unicode.IsSpace(r) {
			break
		}
		pos -= size
	}
	for pos > 0 {
		r, size := utf8.DecodeLastRune(buf[:pos])
		if unicode.IsSpace(r) {
			break
		}
		pos -= size
	}
	return pos
}

// insertNewlineAtCursor inserts a literal newline at the caret without
// submitting — used by Option/Alt+Enter to compose a multi-line message. The
// prompt still displays lineBuf flattened to one row (displayInputBuffer
// swaps '\n' for a space) but the real newline is preserved and restored by
// submittedInput when the message is finally sent.
func (s *attachState) insertNewlineAtCursor() {
	s.mu.Lock()
	if s.cursor >= len(s.lineBuf) {
		s.lineBuf = append(s.lineBuf, '\n')
	} else {
		s.lineBuf = append(s.lineBuf[:s.cursor], append([]byte{'\n'}, s.lineBuf[s.cursor:]...)...)
	}
	s.cursor++
	s.exitHistoryBrowseOnEditLocked()
	s.mu.Unlock()
}

// newlineMarker stands in for an embedded newline in the flattened
// single-row prompt display. Collapsing to a plain space (the original
// behavior) made Option/Alt+Enter look like it had done nothing until the
// message was actually sent — this makes the line break visible in place.
const newlineMarker = " ↵ "

func (s *attachState) cancelInputLine() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.lineBuf) == 0 && s.histIndex >= len(s.history) {
		return false
	}
	if s.histIndex < len(s.history) {
		s.histIndex = len(s.history)
		s.histDraft = nil
	}
	s.lineBuf = s.lineBuf[:0]
	s.cursor = 0
	return true
}

// loneEscTimeout is how long an ESC must wait with no follow-up byte before it
// counts as the Esc key rather than the start of an escape sequence. It is
// generous because a lone Esc on an empty prompt cancels the running turn:
// a bracketed paste opens with ESC [200~, and a terminal or a loaded machine
// can deliver that ESC on its own, a few tens of milliseconds ahead of the
// rest. Read as a keypress, the paste would cancel the turn it was meant to
// steer, and then go out as a new turn.
const loneEscTimeout = 250 * time.Millisecond

// escClock is the time source for loneEscTimeout; tests replace it.
var escClock = time.Now

// handlePendingEscTimeout treats a lone ESC (no follow-up within
// loneEscTimeout) as cancel-input, matching common terminal/readline behavior.
// With nothing to clear it cancels the open turn instead, so a draft is never
// lost to a cancel and a second Esc stops the turn. Not while an approval is
// pending: that prompt has its own reject, and a cancel would strand the
// request. Not during a bracketed paste either, whose own ESC bytes belong to
// the paste.
func (s *attachState) handlePendingEscTimeout() bool {
	if s.pasting || len(s.escSeq) != 1 || s.escSeq[0] != 0x1b {
		return false
	}
	if !s.escAt.IsZero() && escClock().Sub(s.escAt) < loneEscTimeout {
		return false
	}
	s.escSeq = nil
	if s.cancelInputLine() {
		s.display.redraw()
		return true
	}
	if s.cancelTurn != nil && s.pending.len() == 0 {
		return s.cancelTurn()
	}
	return false
}

// requestTurnCancel asks the server to stop the turn runID names. An acked
// cancel prints nothing here: the turn's own run.failed is the confirmation,
// and it renders from the stream like any other end of turn.
func requestTurnCancel(out io.Writer, svc do.HostedAgentsService, sessionID, runID string, thinking *thinkingState) {
	res, err := svc.CancelTurn(sessionID, runID)
	switch {
	case err != nil:
		thinking.releaseTurnCancel(runID)
		fmt.Fprintf(out, "cancel failed: %v\n", err)
	case res.Outcome == do.HostedAgentCancelTurnUnsupported:
		thinking.markCancelUnsupported()
		fmt.Fprintln(out, colorize("This agent can't cancel a turn; it keeps running. Ctrl-C or Ctrl-D detaches.", colMuted))
	}
}

// tryDetachAttachPrompt closes the local attach connection when the prompt is
// empty. Called on Ctrl-D before escape-sequence parsing so a pending ESC
// prefix cannot swallow the detach keystroke.
func tryDetachAttachPrompt(state *attachState) bool {
	if state.pasting || state.largePasteConfirmation() != nil {
		return false
	}
	state.mu.Lock()
	empty := len(state.lineBuf) == 0
	state.mu.Unlock()
	if !empty {
		return false
	}
	state.escSeq = nil
	state.display.echo([]byte("\r\n"))
	out := io.Discard
	if state.display != nil {
		out = state.display.out
	}
	printDetachNotice(out, state.sessionRef)
	return true
}

func (s *attachState) loadLineLocked(text string) {
	s.lineBuf = []byte(text)
	s.cursor = len(s.lineBuf)
}

func (s *attachState) resetHistoryBrowseLocked() {
	s.histIndex = len(s.history)
	s.histDraft = nil
}

func (s *attachState) pushHistory(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if n := len(s.history); n > 0 && s.history[n-1] == line {
		s.resetHistoryBrowseLocked()
		return
	}
	s.history = append(s.history, line)
	if len(s.history) > attachInputHistoryCap {
		s.history = s.history[len(s.history)-attachInputHistoryCap:]
	}
	s.resetHistoryBrowseLocked()
}

func (s *attachState) historyUp() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.history) == 0 {
		return false
	}
	if s.histIndex == len(s.history) {
		s.histDraft = append([]byte(nil), s.lineBuf...)
		s.histIndex = len(s.history) - 1
		s.loadLineLocked(s.history[s.histIndex])
		return true
	}
	if s.histIndex > 0 {
		s.histIndex--
		s.loadLineLocked(s.history[s.histIndex])
		return true
	}
	return false
}

func (s *attachState) historyDown() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.history) == 0 || s.histIndex >= len(s.history) {
		return false
	}
	if s.histIndex < len(s.history)-1 {
		s.histIndex++
		s.loadLineLocked(s.history[s.histIndex])
		return true
	}
	s.histIndex = len(s.history)
	s.loadLineLocked(string(s.histDraft))
	s.histDraft = nil
	return true
}

func (s *attachState) exitHistoryBrowseOnEditLocked() {
	if s.histIndex < len(s.history) {
		s.histIndex = len(s.history)
		s.histDraft = nil
	}
}

func displayInputBuffer(buf []byte) string {
	if len(buf) == 0 {
		return ""
	}
	line := string(buf)
	line = strings.ReplaceAll(line, "\r\n", newlineMarker)
	line = strings.ReplaceAll(line, "\n", newlineMarker)
	line = strings.ReplaceAll(line, "\r", newlineMarker)
	return line
}

func submittedInput(buf []byte) string {
	line := strings.ReplaceAll(string(buf), "\r\n", "\n")
	line = strings.ReplaceAll(line, "\r", "\n")
	return strings.TrimSpace(line)
}

var (
	bracketedPasteStart = []byte{0x1b, '[', '2', '0', '0', '~'}
	bracketedPasteEnd   = []byte{0x1b, '[', '2', '0', '1', '~'}
)

const (
	enableBracketedPaste  = "\x1b[?2004h"
	disableBracketedPaste = "\x1b[?2004l"
)

func setBracketedPasteMode(w io.Writer, enabled bool) {
	if enabled {
		_, _ = io.WriteString(w, enableBracketedPaste)
		return
	}
	_, _ = io.WriteString(w, disableBracketedPaste)
}

func isPrefix(seq, candidate []byte) bool {
	if len(seq) > len(candidate) {
		return false
	}
	for i := range seq {
		if seq[i] != candidate[i] {
			return false
		}
	}
	return true
}

func appendBufferedInput(state *attachState, chunk []byte) bool {
	if len(chunk) == 0 {
		return false
	}
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.cursor != len(state.lineBuf) {
		return false
	}
	for _, b := range chunk {
		switch b {
		case 0x0d, 0x0a:
			if n := len(state.lineBuf); n > 0 && state.lineBuf[n-1] == '\n' {
				continue
			}
			state.lineBuf = append(state.lineBuf, '\n')
			state.cursor++
		default:
			if b >= 0x20 && b < 0x7f {
				state.lineBuf = append(state.lineBuf, b)
				state.cursor++
			}
		}
	}
	return true
}

// restoreInput puts a submitted line back on the input line after a failed
// send, so the user can retry or edit it instead of losing what they typed.
// Anything typed in the meantime is kept ahead of the restored text.
func restoreInput(state *attachState, line string) {
	if line == "" {
		return
	}
	state.mu.Lock()
	state.lineBuf = append([]byte(line), state.lineBuf...)
	state.cursor = len(line)
	state.mu.Unlock()
	state.display.redraw()
}

func readSubmittedInput(state *attachState) string {
	state.mu.Lock()
	line := submittedInput(state.lineBuf)
	state.lineBuf = state.lineBuf[:0]
	state.cursor = 0
	state.mu.Unlock()
	if line != "" {
		state.pushHistory(line)
	}
	return line
}

func handleAttachEscapeSequence(b byte, state *attachState) bool {
	if len(state.escSeq) == 0 {
		if b != 0x1b {
			return false
		}
		state.escSeq = []byte{b}
		state.escAt = escClock()
		return true
	}

	state.escSeq = append(state.escSeq, b)
	seq := state.escSeq
	if bytes.Equal(seq, bracketedPasteStart) {
		state.escSeq = nil
		state.pasting = true
		state.display.setFreezeLine(true)
		return true
	}
	if len(seq) == 2 {
		if b == '[' || b == 'O' {
			// CSI / SS3 introducer; the key itself is still coming.
			return true
		}
		state.escSeq = nil
		applyMetaKey(b, state)
		return true
	}
	// Inside a CSI / SS3 sequence: parameter and intermediate bytes keep
	// buffering, and the first final byte (0x40-0x7e) completes it.
	if b < 0x40 || b > 0x7e {
		return true
	}
	state.escSeq = nil
	applyCSIKey(seq, state)
	return true
}

// applyMetaKey handles an ESC-prefixed chord. Terminals that send Option/Alt as
// "Esc+" — iTerm2 configured that way, Terminal.app's default — deliver these
// as ESC followed by the bare key; one sending an accented character instead is
// not producing a meta chord at all and never reaches this path.
func applyMetaKey(b byte, state *attachState) {
	if state.pending.get() != "" {
		// A HITL menu owns the keyboard; line editing is inert until it clears.
		return
	}
	changed := false
	switch b {
	case 'b', 'B':
		changed = state.moveLineCursorToWord(-1)
	case 'f', 'F':
		changed = state.moveLineCursorToWord(1)
	case 'd', 'D':
		changed = state.deleteWordAfter()
	case 0x7f, 0x08: // Meta+Backspace
		changed = state.deleteWordBefore(false)
	case 0x0d, 0x0a:
		// Option/Alt+Enter inserts a newline instead of submitting, so a
		// message can span multiple lines — mirroring how a pasted multi-line
		// block lands in lineBuf and is restored on submit (submittedInput).
		state.insertNewlineAtCursor()
		changed = true
	}
	if changed {
		state.display.redraw()
	}
}

// applyCSIKey handles a complete CSI (ESC [ …) or SS3 (ESC O …) sequence.
// Unbound sequences fall through as no-ops; the point is that they no longer
// leak their final byte into the text buffer.
//
// Arrow up/down recall attach input history when no HITL menu is open (bash-
// style ↑/↓). Word-wise motion uses the CSI modifier encoding (Ctrl/Alt+Left/
// Right); Home/End/Delete cover the common terminal variants.
func applyCSIKey(seq []byte, state *attachState) {
	final := seq[len(seq)-1]
	params := string(seq[2 : len(seq)-1])

	// Arrow keys drive the approval menu whenever one is open.
	if state.pending.get() != "" {
		switch final {
		case 'A', 'D':
			state.moveHITLSelection(-1)
			state.display.redraw()
		case 'B', 'C':
			state.moveHITLSelection(1)
			state.display.redraw()
		}
		return
	}

	changed := false
	switch final {
	case 'A': // Up — input history
		changed = state.historyUp()
	case 'B': // Down — input history
		changed = state.historyDown()
	case 'D': // Left
		if csiJumpsWord(params) {
			changed = state.moveLineCursorToWord(-1)
		} else {
			changed = state.moveLineCursor(-1)
		}
	case 'C': // Right
		if csiJumpsWord(params) {
			changed = state.moveLineCursorToWord(1)
		} else {
			changed = state.moveLineCursor(1)
		}
	case 'H': // Home
		changed = state.moveLineCursorToEdge(-1)
	case 'F': // End
		changed = state.moveLineCursorToEdge(1)
	case '~':
		switch csiParam(params, 0) {
		case 1, 7: // Home
			changed = state.moveLineCursorToEdge(-1)
		case 4, 8: // End
			changed = state.moveLineCursorToEdge(1)
		case 3: // Delete
			changed = state.deleteRuneAtCursor()
		}
	}
	if changed {
		state.display.redraw()
	}
}

// csiParam returns the nth semicolon-separated numeric parameter of a CSI
// sequence, or 0 when absent or unparsable.
func csiParam(params string, n int) int {
	fields := strings.Split(params, ";")
	if n >= len(fields) {
		return 0
	}
	v, err := strconv.Atoi(fields[n])
	if err != nil {
		return 0
	}
	return v
}

// csiJumpsWord reports whether a cursor-key sequence carries the Alt or Ctrl
// modifier, which every terminal binds to word-wise motion. xterm encodes the
// modifier as 1 + a bitmask of shift=1, alt=2, ctrl=4, meta=8 in the second
// parameter, so Ctrl+Right arrives as ESC [ 1 ; 5 C.
func csiJumpsWord(params string) bool {
	mod := csiParam(params, 1)
	if mod < 1 {
		return false
	}
	return (mod-1)&(2|4) != 0
}

// handleAttachEditingKey applies the readline / bash-style control chords,
// reporting whether it consumed the byte. Both attach loops call it so their
// key tables can't drift apart. Covers Ctrl-A/E/B/F/K/U/W and Ctrl-D as
// forward-delete on a non-empty line (empty Ctrl-D detaches via
// tryDetachAttachPrompt before this runs).
func handleAttachEditingKey(b byte, state *attachState) bool {
	var changed bool
	switch b {
	case 0x01: // Ctrl-A
		changed = state.moveLineCursorToEdge(-1)
	case 0x02: // Ctrl-B
		changed = state.moveLineCursor(-1)
	case 0x04: // Ctrl-D: forward delete; empty line already handled for detach
		state.mu.Lock()
		empty := len(state.lineBuf) == 0
		state.mu.Unlock()
		if empty {
			return false
		}
		changed = state.deleteRuneAtCursor()
	case 0x05: // Ctrl-E
		changed = state.moveLineCursorToEdge(1)
	case 0x06: // Ctrl-F
		changed = state.moveLineCursor(1)
	case 0x0b: // Ctrl-K
		changed = state.deleteToLineEdge(1)
	case 0x15: // Ctrl-U
		changed = state.deleteToLineEdge(-1)
	case 0x17: // Ctrl-W
		changed = state.deleteWordBefore(true)
	default:
		return false
	}
	if changed || b == 0x01 || b == 0x05 || b == 0x02 || b == 0x06 {
		state.display.redraw()
	}
	return true
}

// handleAttachLineEditByte is kept as an alias for older call sites / tests;
// prefer handleAttachEditingKey.
func handleAttachLineEditByte(b byte, state *attachState) bool {
	return handleAttachEditingKey(b, state)
}

// handlePastedByte buffers one byte of a bracketed paste into the line
// buffer. It deliberately does *not* redraw on every byte: paintPromptLocked
// only erases the terminal's current row (\x1b[K), so repainting a
// still-growing, terminal-width-wrapping line hundreds of times in a row — a
// large paste is exactly that — leaves every earlier, shorter wrapped block
// behind as stale duplicate lines instead of a single clean one. Buffering
// silently and painting once, when the paste actually ends, avoids that
// entirely and is far cheaper besides.
func handlePastedByte(b byte, state *attachState) {
	if len(state.escSeq) > 0 || b == 0x1b {
		if len(state.escSeq) == 0 {
			state.escSeq = []byte{b}
			return
		}
		state.escSeq = append(state.escSeq, b)
		seq := state.escSeq
		if bytes.Equal(seq, bracketedPasteEnd) {
			state.escSeq = nil
			state.pasting = false
			state.display.setFreezeLine(false)
			state.display.redraw()
			return
		}
		if isPrefix(seq, bracketedPasteEnd) {
			return
		}
		appendBufferedInput(state, seq)
		state.escSeq = nil
		return
	}
	appendBufferedInput(state, []byte{b})
}

// promptDisplay serializes terminal writes between the input loop and the
// SSE goroutine. In raw mode it tracks whether the cursor sits on the prompt
// line or mid-stream so that streaming tokens don't get wiped, events drop
// to a fresh line, and HITL prompt flips render instantly. Pass-through
// otherwise.
type promptDisplay struct {
	mu        sync.Mutex
	out       io.Writer
	prompt    func() string
	lineBuf   func() string
	cursorPos func() int // caret within lineBuf; nil / at-end leaves cursor at EOL
	// hint, when set and returning non-empty, is shown dimmed in an empty
	// prompt and never becomes input: the first keystroke replaces it.
	hint func() string
	// queued, when set, lists the messages waiting for a later turn. While a
	// reply streams they are pinned above the prompt, one row each.
	queued func() []string
	raw    bool
	// midLine: cursor is at the end of a previous tokenless write. Next
	// Write must not clear-line, next echo must not paint to that line.
	midLine bool
	// pinned: while midLine, the prompt and what the user is typing are painted
	// on the rows below the stream, with the cursor left at the stream's end.
	// Without it a reply that is still streaming hides every keystroke — which
	// is exactly when a user types a steer. See pinPromptLocked.
	pinned bool
	// warmupStatusLines reserves status rows above the prompt while the warm-up
	// banner is active (spinner + optional grey phase + optional queued notice).
	warmupStatusLines  int
	warmupSpinnerFrame string
	warmupSpinnerLabel string
	warmupPhaseLabel   string
	warmupQueuedLabel  string
	// warmupStartedAt drives the elapsed counter on the spinner row. Without it
	// the banner is a fixed string for its whole lifetime, which on a slow start
	// is indistinguishable from a hung client.
	warmupStartedAt time.Time
	// freezeLine suppresses painting lineBuf during a bracketed paste so the
	// warm-up spinner (and any other in-place repaint) cannot rewrite a
	// still-growing, wrapping prompt hundreds of times (MARSOHS-1095).
	freezeLine bool
	// promptRows is how many terminal rows the last paintPromptLocked occupied.
	// \r\x1b[K only clears the cursor's current row, so a wrapping prompt must
	// clear this many rows on the next replace — otherwise truncated copies of
	// the previous line pile up in scrollback (MARSOHS-1095).
	promptRows int
	// termCols overrides autodetection; tests set it so wrap math is stable.
	termCols int
	// termRows overrides the terminal height; tests set it.
	termRows int
	// draft is the reply streaming live (streamDraft), which replaceStreamed
	// swaps for its markdown render. draftRows and draftCol are where the
	// display left the cursor after drawing it: rows counted from the draft's
	// first row, and the column on the last one. draftSealed means the draft no
	// longer sits in one block directly above the cursor (something else was
	// printed inside it while it was too tall to redraw), so it is left as is.
	draftActive bool
	draft       strings.Builder
	draftRows   int
	draftCol    int
	draftSealed bool
	// draftEdgeWrapped: the last chunk ended in the last column and its row
	// was ended for it, so a newline that follows must not add another row.
	draftEdgeWrapped bool
	// held keeps notices ("\r\n" lines) printed while a draft too tall to
	// redraw streams. They show in the pinned rows under the draft and print
	// for good once it ends, instead of splitting the reply mid-sentence.
	held strings.Builder
	// spinnerRow is the run spinner's current text while its row is on
	// screen above the prompt (spinnerInit to spinnerStop), so a notice can be
	// written above it instead of onto the row the next frame repaints.
	spinnerRow string
}

func (p *promptDisplay) setRaw(on bool) {
	p.mu.Lock()
	p.raw = on
	p.mu.Unlock()
}

func (p *promptDisplay) setFreezeLine(on bool) {
	p.mu.Lock()
	p.freezeLine = on
	p.mu.Unlock()
}

func (p *promptDisplay) columnsLocked() int {
	if p.termCols > 0 {
		return p.termCols
	}
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		return w
	}
	return 80
}

func (p *promptDisplay) rowsLocked() int {
	if p.termRows > 0 {
		return p.termRows
	}
	if _, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil && h > 0 {
		return h
	}
	return 24
}

// writeDraftTextLocked draws s as part of the draft and advances draftRows /
// draftCol exactly as the terminal moves the cursor: a newline starts a row,
// and a character that would pass the last column wraps first. A newline
// right after the last column does not add a second row.
func (p *promptDisplay) writeDraftTextLocked(s string) {
	cols := p.columnsLocked()
	if p.draftEdgeWrapped {
		// The last chunk ended in the last column and the row was already
		// ended for it: a newline now is that same line break, not a new row.
		p.draftEdgeWrapped = false
		s = strings.TrimPrefix(s, "\n")
	}
	for _, r := range s {
		if r == '\n' {
			p.draftRows++
			p.draftCol = 0
			continue
		}
		w := lipgloss.Width(string(r))
		if p.draftCol+w > cols {
			p.draftRows++
			p.draftCol = 0
		}
		p.draftCol += w
	}
	out := strings.ReplaceAll(s, "\n", "\r\n")
	if cols > 0 && p.draftCol >= cols {
		// A chunk that ends exactly in the last column leaves the terminal
		// with a wrap pending, and the cursor save and restore of the pinned
		// prompt makes it forget that: the next chunk's first character
		// would overwrite this one ("thousands o years"). End the row here
		// instead, so the next chunk starts on a fresh row.
		out += "\r\n"
		p.draftRows++
		p.draftCol = 0
		p.draftEdgeWrapped = true
	}
	io.WriteString(p.out, out)
}

// eraseDraftLocked clears every row the draft occupies and leaves the cursor
// at the start of its first row.
func (p *promptDisplay) eraseDraftLocked() {
	var b strings.Builder
	b.WriteString("\r\x1b[K")
	for i := 1; i < p.draftRows; i++ {
		b.WriteString("\x1b[A\r\x1b[K")
	}
	io.WriteString(p.out, b.String())
}

// draftMovableLocked reports whether the draft can still be erased: it is one
// block directly above the cursor and fits on the screen (rows that have
// scrolled off the top cannot be reached).
func (p *promptDisplay) draftMovableLocked() bool {
	return p.draftActive && !p.draftSealed && p.draftRows < p.rowsLocked()
}

func (p *promptDisplay) endDraftLocked() {
	p.draftActive = false
	p.draft.Reset()
	p.draftRows = 0
	p.draftCol = 0
	p.draftSealed = false
	p.draftEdgeWrapped = false
}

// streamDraft draws a reply's live tokens. Unlike Write it adds nothing of
// its own — no separator, no prompt after a trailing newline — so the rows it
// counts are the rows on screen. Implements draftStreamer.
func (p *promptDisplay) streamDraft(s string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw || s == "" {
		return false
	}
	p.unpinPromptLocked()
	if p.warmupStatusLines > 0 {
		p.warmupStopLocked()
	}
	if !p.draftActive {
		if p.midLine {
			io.WriteString(p.out, "\r\n")
		} else {
			p.clearPromptRowsLocked()
		}
		p.promptRows = 0
		p.draftActive = true
		p.draftRows = 1
		p.draftCol = 0
	} else if !p.midLine {
		// A sealed draft continuing after a spinner row painted the prompt.
		p.clearPromptRowsLocked()
		p.promptRows = 0
	}
	p.draft.WriteString(s)
	p.writeDraftTextLocked(s)
	p.midLine = true
	p.pinPromptLocked()
	return true
}

func promptRowCount(prompt, line string, cols int) int {
	if cols <= 0 {
		cols = 80
	}
	width := lipgloss.Width(prompt) + lipgloss.Width(line)
	if width <= 0 {
		return 1
	}
	return (width + cols - 1) / cols
}

// visualRows counts how many terminal rows `s` occupies at the given column
// width, matching how a TTY wraps lines. A trailing newline does not add an
// extra content row — it only moves the cursor onto the line below.
func visualRows(s string, cols int) int {
	if s == "" {
		return 0
	}
	if cols < 1 {
		cols = 80
	}
	lines := strings.Split(s, "\n")
	if strings.HasSuffix(s, "\n") {
		lines = lines[:len(lines)-1]
	}
	total := 0
	for _, line := range lines {
		w := lipgloss.Width(line)
		if w <= 0 {
			total++
			continue
		}
		total += (w + cols - 1) / cols
	}
	return total
}

// replaceStreamed erases the raw answer draft that was echoed live and writes
// the markdown-rendered replacement in the same place. Implements streamReplacer.
func (p *promptDisplay) replaceStreamed(raw, replacement string) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if !p.raw {
		if p.midLine && !strings.HasSuffix(raw, "\n") {
			fmt.Fprint(p.out, "\n")
		}
		fmt.Fprint(p.out, replacement)
		p.midLine = !strings.HasSuffix(replacement, "\n")
		return
	}

	p.unpinPromptLocked()
	defer func() {
		if p.midLine {
			p.pinPromptLocked()
		}
	}()

	if p.draftActive {
		// The display drew the draft, so it knows its rows; raw is not needed.
		if p.draftMovableLocked() {
			p.eraseDraftLocked()
			io.WriteString(p.out, strings.ReplaceAll(replacement, "\n", "\r\n"))
		} else {
			// Part of the draft has scrolled off the screen, or it was sealed:
			// it cannot be erased cleanly, so keep it rather than print
			// the reply a second time under a half-erased copy.
			if p.draftCol > 0 {
				io.WriteString(p.out, "\r\n")
			}
			replacement = "\n"
		}
		p.endDraftLocked()
		if p.held.Len() > 0 {
			if replacement != "" && !strings.HasSuffix(replacement, "\n") {
				io.WriteString(p.out, "\r\n")
				replacement += "\n"
			}
			io.WriteString(p.out, p.held.String())
			p.held.Reset()
		}
		if replacement == "" || strings.HasSuffix(replacement, "\n") {
			p.paintPromptLocked(false)
			p.midLine = false
		} else {
			p.midLine = true
			p.promptRows = 0
		}
		return
	}

	cols := p.columnsLocked()

	// A newline inside the draft may have painted the prompt under the cursor;
	// clear it before walking back up through the content rows.
	if p.promptRows > 0 {
		var b strings.Builder
		p.appendClearPromptRows(&b)
		io.WriteString(p.out, b.String())
	}

	rows := visualRows(raw, cols)
	if rows > 0 {
		var b strings.Builder
		if strings.HasSuffix(raw, "\n") {
			// Cursor is on the blank line below the draft (where the prompt was).
			b.WriteString("\x1b[A")
		}
		b.WriteString("\r\x1b[K")
		for i := 1; i < rows; i++ {
			b.WriteString("\x1b[A\r\x1b[K")
		}
		io.WriteString(p.out, b.String())
	}

	io.WriteString(p.out, strings.ReplaceAll(replacement, "\n", "\r\n"))
	if strings.HasSuffix(replacement, "\n") {
		p.paintPromptLocked(false)
		p.midLine = false
	} else {
		p.midLine = true
		p.promptRows = 0
	}
}

// clearPromptRowsLocked erases every terminal row occupied by the last painted
// prompt, ending with the cursor on a blank row ready for a replacement paint.
func (p *promptDisplay) clearPromptRowsLocked() {
	var b strings.Builder
	p.appendClearPromptRows(&b)
	io.WriteString(p.out, b.String())
}

// appendClearPromptRows is clearPromptRowsLocked into a builder, so callers
// that repaint a multi-row block can emit the whole escape burst as one write.
// It leaves the cursor at column 0 of the topmost row the prompt occupied.
func (p *promptDisplay) appendClearPromptRows(b *strings.Builder) {
	rows := p.promptRows
	if rows < 1 {
		rows = 1
	}
	b.WriteString("\r\x1b[K")
	for i := 1; i < rows; i++ {
		b.WriteString("\x1b[A\r\x1b[K")
	}
	p.promptRows = 0
}

// pinPromptLocked paints the prompt and the typed line under an open stream
// line (midLine) and puts the cursor back at the stream's end, so the next
// token continues where the last one stopped. It paints only when there is
// something typed or a held notice: an empty prompt under every streaming
// reply would be noise. Held notices go above the prompt.
//
// Row by row: line feeds (raw mode, so no carriage return) make sure the rows
// exist, scrolling the screen if the stream is on the bottom row, and the
// cursor climbs back to the same column; DECSC saves that spot; the prompt
// goes on the next row with everything below it erased; DECRC returns.
func (p *promptDisplay) pinPromptLocked() {
	p.unpinPromptLocked()
	if !p.raw || !p.midLine || p.freezeLine {
		return
	}
	line := ""
	if p.lineBuf != nil {
		line = p.lineBuf()
	}
	held := strings.TrimSuffix(p.held.String(), "\r\n")
	hint := ""
	if line == "" {
		hint = p.hintLocked(p.prompt())
	}
	queued := p.queuedRowsLocked()
	if line == "" && held == "" && hint == "" && len(queued) == 0 {
		return
	}
	cols := p.columnsLocked()
	rows := 0
	var body strings.Builder
	if held != "" {
		for _, l := range strings.Split(held, "\r\n") {
			rows += promptRowCount("", l, cols)
		}
		body.WriteString(held)
	}
	for _, q := range queued {
		if body.Len() > 0 {
			body.WriteString("\r\n")
		}
		rows++
		body.WriteString(q)
	}
	if line != "" || hint != "" {
		if body.Len() > 0 {
			body.WriteString("\r\n")
		}
		prompt := p.prompt()
		rows += promptRowCount(prompt, line, cols)
		body.WriteString(prompt)
		body.WriteString(line)
		if hint != "" {
			body.WriteString("\x1b[2m" + hint + "\x1b[22m")
		}
	}
	var b strings.Builder
	b.WriteString(strings.Repeat("\n", rows))
	fmt.Fprintf(&b, "\x1b[%dA", rows)
	b.WriteString("\x1b7\r\n\x1b[J")
	b.WriteString(body.String())
	b.WriteString("\x1b8")
	io.WriteString(p.out, b.String())
	p.pinned = true
}

// unpinPromptLocked erases a pinned prompt, leaving the cursor at the stream's
// end as if it had never been painted. Every write that can happen mid-stream
// calls it first, so stream text never lands on top of the pinned rows.
func (p *promptDisplay) unpinPromptLocked() {
	if !p.pinned {
		return
	}
	p.pinned = false
	io.WriteString(p.out, "\x1b7\r\n\x1b[J\x1b8")
}

func (p *promptDisplay) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw {
		return p.out.Write(b)
	}
	if len(b) == 0 {
		return 0, nil
	}
	p.unpinPromptLocked()
	defer func() {
		if p.midLine {
			p.pinPromptLocked()
		}
	}()

	if p.draftActive {
		// Something printed while a reply streams — a queued-message notice, a
		// failed steer. Stream events never get here: each flushes the draft
		// first. Hold it: it is pinned under the draft while the reply streams
		// and printed below the reply when it ends. Printed above the draft
		// instead, it would be left at the top of the reply once the reply
		// grows, far from the prompt and easy to miss; printed into the draft,
		// it would split the reply mid-sentence.
		text := strings.ReplaceAll(string(b), "\n", "\r\n")
		if !strings.HasSuffix(text, "\r\n") {
			text += "\r\n"
		}
		p.held.WriteString(text)
		p.midLine = true
		return len(b), nil
	}

	startsWithNL := b[0] == '\n'
	endsWithNL := b[len(b)-1] == '\n'

	if p.spinnerRow != "" && !p.midLine && endsWithNL {
		// A notice while the run spinner shows (Tab before the reply starts).
		// Written on the prompt row it would sit where the next frame paints,
		// be overwritten, and then be deleted with the spinner's row, leaving
		// a stale frame behind. Commit it above the spinner and redraw both.
		var out strings.Builder
		p.appendClearPromptRows(&out)
		out.WriteString("\x1b[A\r\x1b[K")
		out.WriteString(strings.ReplaceAll(string(b), "\n", "\r\n"))
		out.WriteString(p.spinnerRow)
		out.WriteString("\r\n")
		io.WriteString(p.out, out.String())
		p.paintPromptLocked(false)
		return len(b), nil
	}

	if p.warmupStatusLines > 0 {
		if endsWithNL {
			p.writeAboveWarmupLocked(string(b))
			return len(b), nil
		}
		// A tokenless write means the agent is streaming: the wait is over, so
		// retire the banner instead of interleaving frames with the tokens.
		p.warmupStopLocked()
	}

	if p.midLine {
		// Inject a separator only for discrete events that don't already
		// start with \n — so "(thinking...)" doesn't glue onto a token stream.
		if !startsWithNL && endsWithNL {
			fmt.Fprint(p.out, "\r\n")
		}
	} else {
		// Replace the in-progress prompt (possibly multi-row) before the event.
		p.clearPromptRowsLocked()
	}

	if _, err := io.WriteString(p.out, strings.ReplaceAll(string(b), "\n", "\r\n")); err != nil {
		return 0, err
	}

	if endsWithNL {
		p.paintPromptLocked(false)
		p.midLine = false
	} else {
		p.midLine = true
	}
	return len(b), nil
}

// paintPromptLocked draws prompt + lineBuf and restores the caret. When clear
// is true it first erases every row the previous prompt occupied; when false
// it paints on the current (fresh) line after a newline-terminated write.
// setQueued installs the queued-messages provider. See promptDisplay.queued.
func (p *promptDisplay) setQueued(queued func() []string) {
	p.mu.Lock()
	p.queued = queued
	p.mu.Unlock()
}

// queuedRowsLocked renders each queued message as one dim row cut to the
// terminal's width.
func (p *promptDisplay) queuedRowsLocked() []string {
	if p.queued == nil || p.freezeLine {
		return nil
	}
	msgs := p.queued()
	if len(msgs) == 0 {
		return nil
	}
	const lead = "  ⧗ queued: "
	room := p.columnsLocked() - lipgloss.Width(lead) - 1
	if room < 8 {
		return nil
	}
	rows := make([]string, 0, len(msgs))
	for _, m := range msgs {
		m = strings.Join(strings.Fields(m), " ")
		if lipgloss.Width(m) > room {
			m = truncateRunes(m, room)
		}
		rows = append(rows, "\x1b[2m"+lead+m+"\x1b[22m")
	}
	return rows
}

// setHint installs the empty-prompt placeholder. See promptDisplay.hint.
func (p *promptDisplay) setHint(hint func() string) {
	p.mu.Lock()
	p.hint = hint
	p.mu.Unlock()
}

// hintLocked returns the placeholder to show after prompt, cut to fit on the
// prompt's row, or "" when there is none.
func (p *promptDisplay) hintLocked(prompt string) string {
	if p.hint == nil || p.freezeLine || prompt != attachPlainPrompt {
		return ""
	}
	h := p.hint()
	if h == "" {
		return ""
	}
	room := p.columnsLocked() - lipgloss.Width(prompt) - 1
	if room < 4 {
		return ""
	}
	if lipgloss.Width(h) > room {
		h = xansi.Truncate(h, room-1, "") + "…"
	}
	return h
}

// writeHintLocked paints h dimmed and puts the cursor back where typing starts.
func (p *promptDisplay) writeHintLocked(h string) {
	fmt.Fprintf(p.out, "\x1b[2m%s\x1b[22m\x1b[%dD", h, lipgloss.Width(h))
}

func (p *promptDisplay) paintPromptLocked(clear bool) {
	line := ""
	if p.lineBuf != nil && !p.freezeLine {
		line = p.lineBuf()
	}
	prompt := p.prompt()
	if clear {
		p.clearPromptRowsLocked()
	}
	fmt.Fprintf(p.out, "%s%s", prompt, line)
	p.promptRows = promptRowCount(prompt, line, p.columnsLocked())
	if line == "" {
		if h := p.hintLocked(prompt); h != "" {
			p.writeHintLocked(h)
		}
		return
	}
	if p.cursorPos == nil || p.freezeLine {
		return
	}
	cur := p.cursorPos()
	if cur < 0 {
		cur = 0
	}
	if cur > len(line) {
		cur = len(line)
	}
	if back := len(line) - cur; back > 0 {
		fmt.Fprintf(p.out, "\x1b[%dD", back)
	}
}

// echo writes a single keystroke for user feedback. Mid-stream the keystroke
// must not land on the agent's line, so the pinned prompt below the stream is
// repainted from lineBuf instead (it already holds the key).
func (p *promptDisplay) echo(b []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.raw && p.midLine {
		p.pinPromptLocked()
		return
	}
	p.out.Write(b)
	if p.raw && p.hint != nil {
		// The first character lands on the follow-up hint: clear what is
		// left of it. The caret is at the end of the line, so nothing typed
		// is lost.
		io.WriteString(p.out, "\x1b[K")
	}
}

// finishInputLine commits the in-progress (possibly multi-row) prompt to
// scrollback as a single write, then leaves the cursor on a fresh line for the
// next empty prompt paint. Clearing every wrapped row first prevents the
// truncated-duplicate scrollback bug when Enter is pressed on a long paste.
func (p *promptDisplay) finishInputLine(visual string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw {
		fmt.Fprint(p.out, "\r\n")
		return
	}
	if p.midLine {
		// Sent while a reply is still streaming (a steer, or Tab to queue):
		// drop the pinned prompt and leave the stream alone. Clearing the
		// cursor's row here would wipe the reply's current line, and
		// committing the text mid-reply would split it; run.steered or the
		// queued notice says where the message went.
		p.unpinPromptLocked()
		return
	}
	if p.warmupStatusLines > 0 {
		// Keep the banner pinned below the committed line so the user can still
		// see what they queued while the agent boots.
		p.writeAboveWarmupLocked(p.prompt() + visual + "\n")
		return
	}
	p.clearPromptRowsLocked()
	if visual != "" {
		fmt.Fprintf(p.out, "%s%s\r\n", p.prompt(), visual)
	} else {
		fmt.Fprint(p.out, "\r\n")
	}
	p.promptRows = 0
	p.midLine = false
}

// redraw re-renders prompt + lineBuf with the caret restored. Flips "> " <->
// HITL menu the moment HITL state changes, no Enter needed.
func (p *promptDisplay) redraw() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw {
		return
	}
	if p.midLine {
		// Under a reply that is still streaming, the prompt is repainted below
		// it (or erased, once the line is empty) rather than breaking the
		// reply's line: the next event line or the reply's own end brings the
		// regular prompt back.
		p.pinPromptLocked()
		return
	}
	if p.warmupStatusLines > 0 {
		p.warmupPaintLocked()
		return
	}
	p.paintPromptLocked(true)
}

// spinnerInit reserves the spinner's own line above the prompt and draws the
// first frame, then redraws the prompt below it — all in one locked write so
// the spinner row and the prompt row stay adjacent for spinnerFrame/spinnerStop.
func (p *promptDisplay) spinnerInit(frame, label string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw {
		return
	}
	if p.draftActive {
		// Stream events flush the draft before the spinner restarts, so this
		// should not happen; if it does, the spinner row splits the draft,
		// which can then no longer be erased as one block.
		p.draftSealed = true
	}
	p.unpinPromptLocked()
	if p.midLine {
		fmt.Fprint(p.out, "\r\n")
		p.midLine = false
		p.promptRows = 0
	} else {
		p.clearPromptRowsLocked()
	}
	p.spinnerRow = frame + " " + label
	fmt.Fprintf(p.out, "%s\r\n", p.spinnerRow)
	p.paintPromptLocked(false)
}

// spinnerFrame redraws the spinner line above the (possibly multi-row) prompt.
// DECSC/DECRC (\x1b7 / \x1b8) save+restore the cursor so the prompt below is
// preserved. No-op in non-raw or mid-stream state.
func (p *promptDisplay) spinnerFrame(frame, label string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw || p.midLine {
		return
	}
	up := p.promptRows
	if up < 1 {
		up = 1
	}
	p.spinnerRow = frame + " " + label
	fmt.Fprintf(p.out, "\x1b7\x1b[%dA\r\x1b[K%s\x1b8", up, p.spinnerRow)
}

// spinnerStop removes the spinner line entirely so neither status text nor an
// empty row is left behind in scrollback once the run produces output.
//
// Erasing the row's contents isn't enough: spinnerInit committed the row with a
// \r\n, so blanking the text leaves an empty line for every start/stop cycle —
// and the sticky spinner cycles once per event, which is what wedged dead rows
// between tool calls and messages. DL (\x1b[M) deletes the row itself and
// shifts the prompt row up into its place, then the prompt is repainted there
// so the caret doesn't sit at column 0 over its own text.
func (p *promptDisplay) spinnerStop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.spinnerRow = ""
	if !p.raw || p.midLine {
		return
	}
	fmt.Fprint(p.out, "\r\x1b[A\x1b[M")
	p.paintPromptLocked(true)
}

func (p *promptDisplay) warmupBannerActive() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.warmupStatusLines > 0
}

// warmupInit reserves a spinner row above the prompt. The queued-input row is
// added later via warmupSetQueued once the user starts typing.
func (p *promptDisplay) warmupInit(frame, label string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw {
		return
	}
	p.unpinPromptLocked()
	if p.midLine {
		fmt.Fprint(p.out, "\r\n")
		p.midLine = false
		p.promptRows = 0
	} else {
		p.clearPromptRowsLocked()
	}
	p.warmupStatusLines = 1
	p.warmupSpinnerFrame = frame
	p.warmupSpinnerLabel = label
	p.warmupPhaseLabel = ""
	p.warmupQueuedLabel = ""
	p.warmupStartedAt = warmupClock()
	fmt.Fprintf(p.out, "%s %s\r\n", frame, label)
	p.paintPromptLocked(false)
}

// warmupSetPhase shows a grey backend-progress line under the spinner.
func (p *promptDisplay) warmupSetPhase(phase string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw || p.warmupStatusLines == 0 {
		return
	}
	p.warmupPhaseLabel = phase
	p.warmupEnsureRowsLocked()
	p.warmupPaintLocked()
}

// warmupSetQueued shows the grey queued-input notice and redraws the whole block.
func (p *promptDisplay) warmupSetQueued(text string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw || p.warmupStatusLines == 0 {
		return
	}
	p.warmupQueuedLabel = text
	p.warmupEnsureRowsLocked()
	p.warmupPaintLocked()
}

// warmupEnsureRowsLocked grows reserved status rows to fit spinner + phase + queued.
// Each new row is claimed by pushing the prompt down one line; the block itself
// is painted afterwards by warmupPaintLocked, which clears every row it touches.
func (p *promptDisplay) warmupEnsureRowsLocked() {
	p.unpinPromptLocked()
	for p.warmupStatusLines < len(p.warmupBlockLinesLocked()) {
		if p.midLine {
			fmt.Fprint(p.out, "\r\n")
			p.midLine = false
		}
		p.clearPromptRowsLocked()
		fmt.Fprint(p.out, "\r\n")
		p.promptRows = 1
		p.warmupStatusLines++
	}
}

// warmupSetFrame updates the spinner frame and redraws the whole block.
func (p *promptDisplay) warmupSetFrame(frame string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.raw || p.midLine || p.warmupStatusLines == 0 {
		return
	}
	p.warmupSpinnerFrame = frame
	p.warmupPaintLocked()
}

// warmupBlockLinesLocked renders the banner's status rows top to bottom: the
// spinner, then the optional grey backend-phase and queued-input notices. Its
// length is the row count the block occupies above the prompt, so row
// accounting and painting can never disagree.
func (p *promptDisplay) warmupBlockLinesLocked() []string {
	frame := p.warmupSpinnerFrame
	if frame == "" {
		frame = spinnerFrames[0]
	}
	label := p.warmupSpinnerLabel
	if label == "" {
		label = msgAgentWarmup
	}
	if elapsed := warmupElapsedLabel(p.warmupStartedAt); elapsed != "" {
		label += " " + colorize(elapsed, colMuted)
	}
	lines := []string{fmt.Sprintf("%s %s", frame, label)}
	if p.warmupPhaseLabel != "" {
		lines = append(lines, colorize(p.warmupPhaseLabel, colMuted))
	}
	if p.warmupQueuedLabel != "" {
		lines = append(lines, colorize(p.warmupQueuedLabel, colMuted))
	}
	return lines
}

// appendWarmupBlock paints the status rows and the prompt+input row downward
// from the cursor's current row, clearing each row as it goes, and leaves the
// cursor on the prompt row at the input caret.
//
// It deliberately does not save/restore the cursor: DECRC would override the
// caret column computed here, which is the whole point of the repaint — during
// warm-up nothing echoes keystrokes, so this is the only thing that advances
// the caret as the user types.
func (p *promptDisplay) appendWarmupBlock(b *strings.Builder) {
	lines := p.warmupBlockLinesLocked()
	for _, l := range lines {
		b.WriteString("\r\x1b[K")
		b.WriteString(l)
		b.WriteString("\r\n")
	}
	b.WriteString("\r\x1b[K")

	prompt := p.prompt()
	line := ""
	if p.lineBuf != nil && !p.freezeLine {
		line = p.lineBuf()
	}
	b.WriteString(prompt)
	b.WriteString(line)
	if back := len(line) - p.caretLocked(line); back > 0 {
		fmt.Fprintf(b, "\x1b[%dD", back)
	}

	p.warmupStatusLines = len(lines)
	p.promptRows = promptRowCount(prompt, line, p.columnsLocked())
}

// caretLocked clamps the input caret to line, defaulting to end-of-line.
func (p *promptDisplay) caretLocked(line string) int {
	if p.cursorPos == nil || p.freezeLine {
		return len(line)
	}
	cur := p.cursorPos()
	if cur < 0 {
		return 0
	}
	if cur > len(line) {
		return len(line)
	}
	return cur
}

// warmupPaintLocked redraws the warm-up spinner, optional grey phase / queued
// lines, and prompt+input atomically. Caller must hold p.mu.
func (p *promptDisplay) warmupPaintLocked() {
	if p.warmupStatusLines < 1 {
		return
	}
	var b strings.Builder
	p.appendClearPromptRows(&b)
	fmt.Fprintf(&b, "\x1b[%dA", p.warmupStatusLines)
	p.appendWarmupBlock(&b)
	io.WriteString(p.out, b.String())
}

// writeAboveWarmupLocked commits newline-terminated output to scrollback above
// the pinned warm-up banner, then repaints the banner and prompt below it.
//
// Writing through the normal path instead would land the text on the prompt
// row and push the prompt down without the block knowing, so every later frame
// would repaint the spinner one row lower and leave a trail of stale spinner
// rows. Caller must hold p.mu.
func (p *promptDisplay) writeAboveWarmupLocked(text string) {
	var b strings.Builder
	p.appendClearPromptRows(&b)
	for i := 0; i < p.warmupStatusLines; i++ {
		b.WriteString("\x1b[A\r\x1b[K")
	}
	b.WriteString(strings.ReplaceAll(text, "\n", "\r\n"))
	p.appendWarmupBlock(&b)
	io.WriteString(p.out, b.String())
	p.midLine = false
}

// warmupStopLocked erases the warm-up banner rows entirely. Caller must hold p.mu.
func (p *promptDisplay) warmupStopLocked() {
	if !p.raw || p.warmupStatusLines == 0 {
		return
	}
	p.unpinPromptLocked()
	if p.midLine {
		fmt.Fprint(p.out, "\r\n")
		p.midLine = false
	}
	// Blanking the status rows in place would leave one empty line per row
	// wedged above the prompt, so delete the rows themselves (DL) and let the
	// prompt row shift up into their place before repainting it there.
	var b strings.Builder
	p.appendClearPromptRows(&b)
	fmt.Fprintf(&b, "\x1b[%dA\x1b[%dM", p.warmupStatusLines, p.warmupStatusLines)
	io.WriteString(p.out, b.String())

	p.warmupStatusLines = 0
	p.warmupSpinnerFrame = ""
	p.warmupSpinnerLabel = ""
	p.warmupPhaseLabel = ""
	p.warmupQueuedLabel = ""
	p.warmupStartedAt = time.Time{}
	p.paintPromptLocked(false)
}

// warmupStop erases the warm-up banner rows entirely.
func (p *promptDisplay) warmupStop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.warmupStopLocked()
}

// attachLoopTTY runs the raw-mode byte-by-byte input state machine. A 50ms
// ticker polls pending-HITL so a HITL event flips the prompt instantly,
// without needing the user to press Enter to "wake up" the loop.
func attachLoopTTY(c *CmdConfig, svc do.HostedAgentsService, sessionID string, f *os.File, state *attachState, warmup *warmupState, thinking *thinkingState) error {
	fd := int(f.Fd())
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		// Raw mode unavailable; fall back to bufio line mode.
		if warmup != nil {
			warmup.start()
		}
		return attachLoop(c, svc, sessionID, f, state, thinking)
	}
	defer term.Restore(fd, oldState)
	setBracketedPasteMode(f, true)
	defer setBracketedPasteMode(f, false)

	state.display.setRaw(true)
	defer state.display.setRaw(false)

	state.display.redraw()
	if warmup != nil {
		warmup.start()
	}

	bytesCh := make(chan byte, 64)
	readErrCh := make(chan error, 1)
	go func() {
		var buf [1]byte
		for {
			n, err := f.Read(buf[:])
			if err != nil {
				readErrCh <- err
				return
			}
			if n == 1 {
				bytesCh <- buf[0]
			}
		}
	}()

	// API requests run here rather than inline in the loop below, so the loop
	// keeps reading while one is in flight — raw mode turned Ctrl-C into a byte
	// only this loop can act on, and the requests have no deadline. A single
	// worker rather than a goroutine per call keeps sends in the order typed.
	work := make(chan func() (detach bool), 64)
	defer close(work)
	detachCh := make(chan struct{}, 1)
	go func() {
		for fn := range work {
			if fn() {
				select {
				case detachCh <- struct{}{}:
				default:
				}
			}
		}
	}()
	state.dispatch = func(fn func() (detach bool)) { work <- fn }
	state.cancelTurn = func() bool {
		runID := thinking.claimTurnCancel()
		if runID == "" {
			return false
		}
		state.call(func() bool {
			requestTurnCancel(c.Out, svc, sessionID, runID, thinking)
			state.display.redraw()
			return false
		})
		return true
	}

	// 50ms ticker so HITL arrival reflows the prompt even when the user idles.
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	lastPending := state.pending.get()
	for {
		if cur := state.pending.get(); cur != lastPending {
			state.display.redraw()
			lastPending = cur
		}
		select {
		case b := <-bytesCh:
			stop, err := handleAttachByte(c, svc, sessionID, b, state, warmup, thinking)
			if err != nil {
				return err
			}
			if stop {
				return nil
			}
		case <-detachCh:
			// A queued request found the session unable to take more input;
			// it has already printed why.
			return nil
		case <-ticker.C:
			state.handlePendingEscTimeout()
		case err := <-readErrCh:
			if errors.Is(err, io.EOF) {
				printDetachNotice(c.Out, state.sessionRef)
				return nil
			}
			return err
		}
	}
}

// handleAttachByte is the per-byte state machine. stop=true exits the loop
// (Ctrl-C, Ctrl-D on empty line).
func handleAttachByte(c *CmdConfig, svc do.HostedAgentsService, sessionID string, b byte, state *attachState, warmup *warmupState, thinking *thinkingState) (stop bool, err error) {
	if confirm := state.largePasteConfirmation(); confirm != nil {
		switch b {
		case 'y', 'Y':
			state.display.echo([]byte{b, '\r', '\n'})
			state.takeLargePasteConfirmation()
			if detach := state.call(func() bool {
				return dispatchAttachLine(c, svc, sessionID, confirm.text, state, nil, thinking, confirm.queue)
			}); detach {
				return true, nil
			}
			state.display.redraw()
			return false, nil
		case 'n', 'N', 0x0d, 0x0a:
			state.display.echo([]byte("\r\n"))
			state.takeLargePasteConfirmation()
			parts := splitSubmittedLines(confirm.text)
			// One unit of work, not one per part: the parts are separate sends
			// and have to reach the session in the pasted order.
			if detach := state.call(func() bool {
				for _, part := range parts {
					if dispatchAttachLine(c, svc, sessionID, part, state, nil, thinking, confirm.queue) {
						return true
					}
				}
				return false
			}); detach {
				return true, nil
			}
			state.display.redraw()
			return false, nil
		case 0x03, 0x04:
			state.display.echo([]byte("\r\n"))
			state.takeLargePasteConfirmation()
			fmt.Fprintln(c.Out, colorize("large paste discarded", colMuted))
			state.display.redraw()
			return false, nil
		default:
			return false, nil
		}
	}
	if state.pasting {
		// Mark queued at most once for the whole paste; per-byte noteQueued
		// used to repaint the warm-up block on every character (MARSOHS-1095).
		warmup.noteQueued()
		handlePastedByte(b, state)
		return false, nil
	}
	if b == 0x04 && state.pending.get() == "" && tryDetachAttachPrompt(state) {
		return true, nil
	}
	if handleAttachEscapeSequence(b, state) {
		return false, nil
	}

	if id := state.pending.get(); id != "" {
		if form := state.elicitationForm(); form != nil && form.hitlID == id {
			return handleElicitationFormByte(c, svc, sessionID, b, state)
		}
		if payload, ok := state.pending.elicitation(id); ok && payload.shape() == hitlShapeForm {
			fields := payload.schemaFields()
			if !isApproveBooleanOnly(fields) {
				state.setElicitationForm(&elicitationForm{hitlID: id, fields: fields, values: map[string]any{}})
				state.display.redraw()
				return handleElicitationFormByte(c, svc, sessionID, b, state)
			}
			return handleApproveBooleanByte(c, svc, sessionID, id, b, state)
		}

		var outcome godo.HostedAgentHITLOutcome
		var matched bool
		switch b {
		case 'y', 'Y', 'a', 'A':
			outcome, matched = godo.HostedAgentHITLOutcomeApprove, true
		case 'n', 'N', 'r', 'R':
			outcome, matched = godo.HostedAgentHITLOutcomeReject, true
		case 'd', 'D':
			outcome, matched = godo.HostedAgentHITLOutcomeDefer, true
		case 0x0d, 0x0a: // Enter confirms the highlighted menu option
			outcome, matched = hitlOutcomeForSelection(state.hitlSelection()), true
		case 0x03, 0x04: // Ctrl-C / Ctrl-D
			state.display.echo([]byte("\r\n"))
			printDetachNotice(c.Out, state.sessionRef)
			return true, nil
		}
		if !matched {
			// Ignore other bytes while HITL pending.
			return false, nil
		}
		if b == 0x0d || b == 0x0a {
			state.display.echo([]byte("\r\n"))
		} else {
			state.display.echo([]byte{b, '\r', '\n'})
		}
		// No redraw once the resolve lands: clearing the pending id is a change
		// attachLoopTTY notices on its next tick and redraws for.
		state.call(func() bool {
			if err := svc.ResolveHITL(sessionID, id, &godo.HostedAgentResolveHITLRequest{
				Outcome: outcome,
				Source:  godo.HostedAgentResolutionSourceInlineKeystroke,
			}); err != nil {
				reportHITLResolveErr(c, state, err)
			} else {
				state.pending.clearIf(id)
			}
			return false
		})
		state.resetHITLSelection()
		state.display.redraw()
		return false, nil
	}

	if handleAttachEditingKey(b, state) {
		return false, nil
	}

	switch b {
	case 0x0d, 0x0a: // Enter: steers the running turn, or starts the next one
		return submitAttachBuffer(c, svc, sessionID, state, warmup, thinking, false), nil
	case 0x7f, 0x08: // Backspace / DEL
		state.mu.Lock()
		atEnd := state.cursor == len(state.lineBuf)
		if state.cursor > 0 {
			state.exitHistoryBrowseOnEditLocked()
			i := state.cursor - 1
			state.lineBuf = append(state.lineBuf[:i], state.lineBuf[i+1:]...)
			state.cursor = i
			state.mu.Unlock()
			if warmup.isBannerVisible() {
				state.display.redraw()
			} else if atEnd {
				state.display.echo([]byte("\b \b"))
			} else {
				state.display.redraw()
			}
		} else {
			state.mu.Unlock()
		}
		return false, nil
	case 0x03: // Ctrl-C
		// Cancel the open turn first; the claim holds until the turn ends, so
		// a second Ctrl-C finds nothing to cancel and detaches.
		if state.cancelTurn != nil && state.cancelTurn() {
			return false, nil
		}
		state.display.echo([]byte("\r\n"))
		printDetachNotice(c.Out, state.sessionRef)
		return true, nil
	case 0x04: // Ctrl-D on non-empty line: forward delete handled above
		return false, nil
	case 0x09:
		// Tab queues a typed message for the next turn instead of steering
		// the running one. With no turn running, or on a "/" command, it
		// autocompletes the command verb (arguments aren't completed).
		if tabQueuesAttachInput(state, thinking) {
			return submitAttachBuffer(c, svc, sessionID, state, warmup, thinking, true), nil
		}
		completeAttachSlashCommand(c, state)
		return false, nil
	default:
		// Printable ASCII only; UTF-8 multibyte is still dropped in V0.
		if b >= 0x20 && b < 0x7f {
			state.mu.Lock()
			state.exitHistoryBrowseOnEditLocked()
			atEnd := state.cursor == len(state.lineBuf)
			if atEnd {
				state.lineBuf = append(state.lineBuf, b)
			} else {
				state.lineBuf = append(state.lineBuf[:state.cursor], append([]byte{b}, state.lineBuf[state.cursor:]...)...)
			}
			state.cursor++
			state.mu.Unlock()
			warmup.noteQueued()
			if warmup.isBannerVisible() {
				state.display.redraw()
			} else if atEnd {
				state.display.echo([]byte{b})
			} else {
				state.display.redraw()
			}
		}
		return false, nil
	}
}

// attachSlashCommands lists the first-word verbs the attach REPL recognizes,
// used to drive Tab-completion when a line starts with "/".
var attachSlashCommands = []string{
	"/help", "/pending", "/exit",
	"/a", "/approve", "/r", "/reject", "/d", "/defer",
	"/pause", "/resume", "/upload", "/download",
}

// isAttachExitCommand reports whether line is the /exit command, which
// detaches the same way Ctrl-D does — closing the local connection only;
// the hosted session keeps running.
func isAttachExitCommand(line string) bool {
	parts := strings.Fields(line)
	return len(parts) == 1 && parts[0] == "/exit"
}

// matchAttachSlashCommands returns every known verb that starts with prefix.
func matchAttachSlashCommands(prefix string) []string {
	var matches []string
	for _, cmd := range attachSlashCommands {
		if strings.HasPrefix(cmd, prefix) {
			matches = append(matches, cmd)
		}
	}
	return matches
}

// completeAttachSlashCommand handles Tab: only fires while the caret sits at
// the end of a single, space-free "/word" (i.e. the user is still typing the
// verb, not an argument). One match fills it in with a trailing space so the
// user can keep typing an argument; multiple matches are listed so the user
// can narrow it down, mirroring shell-style completion.
func completeAttachSlashCommand(c *CmdConfig, state *attachState) {
	state.mu.Lock()
	buf := string(state.lineBuf)
	atEnd := state.cursor == len(state.lineBuf)
	state.mu.Unlock()
	if !atEnd || !strings.HasPrefix(buf, "/") || strings.ContainsAny(buf, " \t") {
		return
	}

	matches := matchAttachSlashCommands(buf)
	switch len(matches) {
	case 0:
		return
	case 1:
		if matches[0] == buf {
			return
		}
		state.mu.Lock()
		state.lineBuf = []byte(matches[0] + " ")
		state.cursor = len(state.lineBuf)
		state.mu.Unlock()
		state.display.redraw()
	default:
		fmt.Fprintln(c.Out, strings.Join(matches, "  "))
		state.display.redraw()
	}
}

// submitAttachBuffer takes the typed line off the prompt and dispatches it:
// queue is true for Tab (next turn), false for Enter (steer the running turn
// if there is one). Returns true when the attach should end.
func submitAttachBuffer(c *CmdConfig, svc do.HostedAgentsService, sessionID string, state *attachState, warmup *warmupState, thinking *thinkingState, queue bool) (stop bool) {
	state.mu.Lock()
	visual := displayInputBuffer(state.lineBuf)
	state.mu.Unlock()
	line := readSubmittedInput(state)
	echoAttachSubmitNewline(state.display, visual)
	if line != "" {
		if n, ok := needsLargePasteConfirmation(line); ok {
			state.setLargePasteConfirmation(line, n, queue)
			state.display.redraw()
			return false
		}
		if detach := state.call(func() bool {
			return dispatchAttachLine(c, svc, sessionID, line, state, warmup, thinking, queue)
		}); detach {
			return true
		}
	}
	state.display.redraw()
	return false
}

// tabQueuesAttachInput reports whether Tab should queue the typed message
// rather than complete a slash command: a turn is running, so Enter would
// steer it, and there is a message (not a command) to send.
func tabQueuesAttachInput(state *attachState, thinking *thinkingState) bool {
	// isTurnRunning rather than steerTarget: with steering off for the team,
	// Tab still queues, as the earlier refusal told the user it would.
	if thinking == nil || !thinking.isTurnRunning() {
		return false
	}
	state.mu.Lock()
	line := strings.TrimSpace(string(state.lineBuf))
	state.mu.Unlock()
	return line != "" && !strings.HasPrefix(line, "/")
}

// processAttachLine dispatches an Enter-submitted line. See dispatchAttachLine.
func processAttachLine(c *CmdConfig, svc do.HostedAgentsService, sessionID, line string, state *attachState, warmup *warmupState, thinking *thinkingState) (detach bool) {
	return dispatchAttachLine(c, svc, sessionID, line, state, warmup, thinking, false)
}

// dispatchAttachLine dispatches a submitted line: HITL word shortcut, slash
// command, a steer of the running turn, or SendInput. A message goes to the
// running turn as a steer unless queue is set (Tab) or no turn is running, in
// which case it is sent as the next turn. Returns detach=true when the session
// can no longer accept input (terminal run) and the loop should exit.
func dispatchAttachLine(c *CmdConfig, svc do.HostedAgentsService, sessionID, line string, state *attachState, warmup *warmupState, thinking *thinkingState, queue bool) (detach bool) {
	if outcome, ok := hitlLetterShortcut(line); ok {
		if id := state.pending.get(); id != "" {
			if err := svc.ResolveHITL(sessionID, id, &godo.HostedAgentResolveHITLRequest{
				Outcome: outcome,
				Source:  godo.HostedAgentResolutionSourceInlineKeystroke,
			}); err != nil {
				reportHITLResolveErr(c, state, err)
			} else {
				state.clearPrepayBlocked()
				state.pending.clearIf(id)
			}
			return false
		}
	}
	if strings.HasPrefix(line, "/") {
		if isAttachExitCommand(line) {
			printDetachNotice(c.Out, state.sessionRef)
			return true
		}
		if err := handleAttachCommand(c, svc, sessionID, line, state.pending); err != nil {
			fmt.Fprintf(c.Out, "error: %v\n", err)
		}
		return false
	}
	if !queue && thinking != nil {
		if runID := thinking.steerTarget(); runID != "" {
			return steerAttachLine(c, svc, sessionID, runID, line, state, thinking)
		}
	}
	turnRunning := thinking != nil && thinking.isTurnRunning()
	if _, err := svc.SendInput(sessionID, &godo.HostedAgentSendInputRequest{Text: line}); err != nil {
		if isRunTerminalErr(err) {
			printSessionEndedNotice(c.Out, state.sessionRef)
			return true
		}
		if prepayBlockedErr(err) {
			printPrepayBlocked(c, state, err)
			// Give the message back: the send failed for a billing reason that
			// had nothing to do with what the user typed.
			restoreInput(state, line)
			return false
		}
		fmt.Fprintf(c.Out, "send failed: %v\n", err)
		restoreInput(state, line)
		return false
	}
	state.clearPrepayBlocked()
	if warmup != nil && warmup.isActive() {
		warmup.markInputQueued()
	}
	printAttachSendAck(c.Out, warmup, turnRunning)
	if turnRunning && (warmup == nil || !warmup.isActive()) {
		thinking.addQueued(line)
	}
	return false
}

// steerAttachLine sends line into the running turn runID. A steer that lands
// prints nothing here: where it landed arrives as run.steered and renders from
// the stream. A steer that was not sent gives the message back, so Enter sends
// it as the next turn (or Tab queues it) without retyping. NO_TURN is not
// resent automatically.
func steerAttachLine(c *CmdConfig, svc do.HostedAgentsService, sessionID, runID, line string, state *attachState, thinking *thinkingState) (detach bool) {
	res, err := svc.SteerTurn(sessionID, runID, line)
	if err != nil {
		if isRunTerminalErr(err) {
			printSessionEndedNotice(c.Out, state.sessionRef)
			return true
		}
		if prepayBlockedErr(err) {
			printPrepayBlocked(c, state, err)
			restoreInput(state, line)
			return false
		}
		if steerDisabledErr(err) {
			// Said once: later messages queue instead of being refused again,
			// so repeated Enters do not stack up identical refusals.
			thinking.markSteerDisabled()
			fmt.Fprintln(c.Out, colorize("Steering is off for this team, so from now on Enter queues messages for the next turn. This one was not sent: press Enter to queue it.", colMuted))
			restoreInput(state, line)
			return false
		}
		// One line: the reason and what to do next read together. As two
		// lines, the reason could scroll out of the pinned area under a long
		// reply and leave only the hint.
		fmt.Fprintf(c.Out, "Steer not sent: %v. Tab queues it for the next turn.\n", strings.TrimSuffix(beautifyAgentError(err).Error(), "."))
		restoreInput(state, line)
		return false
	}
	state.clearPrepayBlocked()
	switch res.Outcome {
	case do.HostedAgentSteerTurnSteered:
	case do.HostedAgentSteerTurnNoTurn:
		fmt.Fprintln(c.Out, colorize(fmt.Sprintf("Run %s had already ended, so your message was not sent. Press Enter to send it as a new prompt.", runID), colMuted))
		restoreInput(state, line)
	case do.HostedAgentSteerTurnUnsupported:
		// Like steering being off: the agent will never take a steer, so say
		// it once and queue from then on.
		thinking.markSteerDisabled()
		fmt.Fprintln(c.Out, colorize("This agent can't be steered mid-turn, so from now on Enter queues messages for the next turn. This one was not sent: press Enter to queue it.", colMuted))
		restoreInput(state, line)
	default:
		fmt.Fprintf(c.Out, "steer failed: unexpected outcome %q\n", res.Outcome)
		restoreInput(state, line)
	}
	return false
}

// hitlLetterShortcut is the line-mode (piped / non-TTY) HITL path. Interactive
// terminals go through readHITLKeystroke instead. Returns (_, false) for any
// input that should fall through to slash-command / SendInput handling.
func hitlLetterShortcut(line string) (godo.HostedAgentHITLOutcome, bool) {
	switch strings.ToLower(line) {
	case "y", "yes", "a":
		return godo.HostedAgentHITLOutcomeApprove, true
	case "n", "no", "r":
		return godo.HostedAgentHITLOutcomeReject, true
	case "d", "defer":
		return godo.HostedAgentHITLOutcomeDefer, true
	}
	return "", false
}

type hitlKeyAction int

const (
	hitlKeyFallback hitlKeyAction = iota // not a TTY; caller should use bufio line mode
	hitlKeyResolve                       // y/n/d pressed; outcome is set
	hitlKeyDetach                        // Ctrl-C / Ctrl-D
	hitlKeyIgnore                        // any other key; byte was consumed
)

// readHITLKeystroke captures one y/n/d keystroke from an interactive terminal
// with no Enter. Returns hitlKeyFallback on non-TTY input so tests and pipes
// can use the bufio line-mode path.
func readHITLKeystroke(in io.Reader) (godo.HostedAgentHITLOutcome, byte, hitlKeyAction) {
	f, ok := in.(*os.File)
	if !ok {
		return "", 0, hitlKeyFallback
	}
	fd := int(f.Fd())
	if !term.IsTerminal(fd) {
		return "", 0, hitlKeyFallback
	}
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return "", 0, hitlKeyFallback
	}
	defer term.Restore(fd, oldState)

	var buf [1]byte
	n, err := f.Read(buf[:])
	if err != nil || n != 1 {
		return "", 0, hitlKeyFallback
	}
	switch buf[0] {
	case 'y', 'Y', 'a', 'A':
		return godo.HostedAgentHITLOutcomeApprove, buf[0], hitlKeyResolve
	case 'n', 'N', 'r', 'R':
		return godo.HostedAgentHITLOutcomeReject, buf[0], hitlKeyResolve
	case 'd', 'D':
		return godo.HostedAgentHITLOutcomeDefer, buf[0], hitlKeyResolve
	case 0x03, 0x04: // Ctrl-C, Ctrl-D
		return "", buf[0], hitlKeyDetach
	}
	return "", buf[0], hitlKeyIgnore
}

// handleAttachCommand parses a slash command. `/a`, `/r`, `/d` accept either a
// bare request id or "implicit" (use the most recent pending one).
func handleAttachCommand(c *CmdConfig, svc do.HostedAgentsService, sessionID, line string, pending *pendingHITL) error {
	parts := strings.Fields(line)
	if len(parts) == 0 {
		return nil
	}
	verb := parts[0]
	switch verb {
	case "/help":
		printAttachHelp(c.Out)
		return nil
	case "/pending":
		return listPendingHITLs(c, pending)
	case "/a", "/approve":
		return resolveFromAttach(svc, sessionID, parts, pending, godo.HostedAgentHITLOutcomeApprove)
	case "/r", "/reject":
		return resolveFromAttach(svc, sessionID, parts, pending, godo.HostedAgentHITLOutcomeReject)
	case "/d", "/defer":
		return resolveFromAttach(svc, sessionID, parts, pending, godo.HostedAgentHITLOutcomeDefer)
	case "/pause":
		if err := svc.PauseSession(sessionID); err != nil {
			return err
		}
		printAgentSuccess(c.Out, "Session paused")
		return nil
	case "/resume":
		if err := svc.ResumeSession(sessionID); err != nil {
			return err
		}
		printAgentSuccess(c.Out, "Session resumed")
		return nil
	case "/upload":
		return attachUploadFromArgs(c, sessionID, parts[1:])
	case "/download":
		return attachDownloadFromArgs(c, svc, sessionID, parts[1:])
	case "/exit":
		// The caller (attachLoop / processAttachLine) intercepts /exit before
		// reaching here, prints the detach notice, and stops the loop.
		return nil
	default:
		return fmt.Errorf("unknown command %q (try /help)", verb)
	}
}

// splitAttachTransferArgs pulls the "--archive" flag out of a /upload or
// /download command's remaining tokens, leaving only positional arguments.
func splitAttachTransferArgs(args []string) (positional []string, archive bool) {
	for _, a := range args {
		if a == "--archive" {
			archive = true
			continue
		}
		positional = append(positional, a)
	}
	return positional, archive
}

// attachUploadFromArgs implements the interactive `/upload` command, mirroring
// `doctl agents upload` without requiring cobra flag parsing. workspace-path is
// optional — like `curl -O`, it defaults to the local file's basename at the
// workspace root, since retyping an identical filename twice is just noise.
func attachUploadFromArgs(c *CmdConfig, sessionID string, args []string) error {
	positional, archive := splitAttachTransferArgs(args)
	if len(positional) < 1 || len(positional) > 2 {
		return fmt.Errorf("usage: /upload <local-file> [workspace-path] [--archive]")
	}
	localFile := positional[0]
	workspacePath := ""
	if len(positional) == 2 {
		workspacePath = positional[1]
	} else {
		base := filepath.Base(localFile)
		if base == "" || base == "." || base == string(filepath.Separator) {
			return fmt.Errorf("usage: /upload <local-file> <workspace-path> [--archive]  (couldn't infer a workspace filename from %q)", localFile)
		}
		workspacePath = base
	}
	return runWorkspaceUpload(c, sessionID, localFile, workspacePath, archive)
}

// attachDownloadFromArgs implements the interactive `/download` command,
// mirroring `doctl agents download` without requiring cobra flag parsing.
// local-file is optional — like `curl -O`, it defaults to the workspace
// path's basename in the current directory.
func attachDownloadFromArgs(c *CmdConfig, svc do.HostedAgentsService, sessionID string, args []string) error {
	positional, archive := splitAttachTransferArgs(args)
	if len(positional) < 1 || len(positional) > 2 {
		return fmt.Errorf("usage: /download <workspace-path> [local-file] [--archive]")
	}
	workspacePath := positional[0]
	localFile := ""
	if len(positional) == 2 {
		localFile = positional[1]
	} else {
		name, err := inferLocalNameFromWorkspacePath(workspacePath)
		if err != nil {
			return fmt.Errorf("usage: /download <workspace-path> <local-file> [--archive]  (%v)", err)
		}
		localFile = name
	}
	return runWorkspaceDownload(c, svc, sessionID, workspacePath, localFile, archive)
}

// inferLocalNameFromWorkspacePath derives the `/download` default local name,
// rejecting anything that is not a single host-local filename.
func inferLocalNameFromWorkspacePath(workspacePath string) (string, error) {
	base := path.Base(strings.TrimSuffix(workspacePath, "/"))
	if base == "" || base == "." || base == ".." || base == "/" ||
		!filepath.IsLocal(base) || filepath.Base(base) != base {
		return "", fmt.Errorf("couldn't infer a safe local filename from %q", workspacePath)
	}
	return base, nil
}

// listPendingHITLs renders the current HITL queue. The head is marked with
// "*" because that's what a single keystroke will resolve next.
func listPendingHITLs(c *CmdConfig, pending *pendingHITL) error {
	list := pending.list()
	if len(list) == 0 {
		fmt.Fprintln(c.Out, "(no HITL approvals pending)")
		return nil
	}
	fmt.Fprintf(c.Out, "%d HITL approval(s) pending (oldest first; * is next for single-keystroke y/n/d):\n", len(list))
	for i, e := range list {
		marker := " "
		if i == 0 {
			marker = "*"
		}
		if e.action != "" {
			fmt.Fprintf(c.Out, "  %s %s  (%s)\n", marker, e.id, e.action)
		} else {
			fmt.Fprintf(c.Out, "  %s %s\n", marker, e.id)
		}
	}
	return nil
}

func resolveFromAttach(svc do.HostedAgentsService, sessionID string, parts []string, pending *pendingHITL, outcome godo.HostedAgentHITLOutcome) error {
	id := ""
	if len(parts) >= 2 {
		id = parts[1]
	} else {
		id = pending.get()
	}
	if id == "" {
		return errors.New("no pending HITL request; provide a request id explicitly")
	}
	if err := svc.ResolveHITL(sessionID, id, &godo.HostedAgentResolveHITLRequest{
		Outcome: outcome,
		Source:  godo.HostedAgentResolutionSourceInlineKeystroke,
	}); err != nil {
		return err
	}
	// Optimistic local clear so the queue / prompt reflects the resolution
	// immediately, before the server's HITLResolved event comes back over SSE.
	pending.clearIf(id)
	return nil
}

// runSeparator visually divides agent output from the next user prompt.
const runSeparator = "────────────────────────────────────────"

// Payload shapes mirror the SPI data structs (spi/events.go) for the kinds
// doctl renders. godo leaves HostedAgentEvent.Payload as json.RawMessage.

type tokenChunkPayload struct {
	Text string `json:"text"`
	// IsReasoning is true when this chunk is model reasoning/"thinking"
	// rather than the user-visible answer (SPI TokenChunk.is_reasoning). The
	// final answer begins at the first chunk where this is false.
	IsReasoning bool `json:"is_reasoning"`
}

type runStartedPayload struct {
	Agent string `json:"agent"`
	// Actor names who sent the turn. Absent when the server did not say, which
	// is every event from before the field existed and any turn whose sender
	// could not be identified.
	Actor *runActor `json:"actor,omitempty"`
}

// runActor is the sender of a turn, as carried on run.started's data.actor.
// Kind is "user", "trigger" or "system"; email and display_name appear only when
// the deployment includes them.
type runActor struct {
	Kind        string `json:"kind"`
	ID          string `json:"id"`
	Email       string `json:"email"`
	DisplayName string `json:"display_name"`
}

// label is the most human-readable name the event offers: a display name, then
// an email, then the id. A trigger or the platform itself reads as that, not as
// a person. It returns "" when the event names nobody, so the caller can leave
// the marker unchanged instead of printing a blank.
func (a *runActor) label() string {
	if a == nil {
		return ""
	}
	switch a.Kind {
	case "system":
		return "system"
	case "trigger":
		if a.ID != "" {
			return "trigger " + a.ID
		}
		return "trigger"
	}
	for _, s := range []string{a.DisplayName, a.Email, a.ID} {
		if s = strings.TrimSpace(s); s != "" {
			return s
		}
	}
	return ""
}

type toolCallStartedPayload struct {
	ToolCallID string          `json:"tool_call_id"`
	Name       string          `json:"name"`
	Arguments  json.RawMessage `json:"arguments"`
	Input      json.RawMessage `json:"input"`
}

// commandLine returns the most descriptive one-liner for a tool call: the
// actual command pulled from arguments/input when present, then the file the
// call acts on, otherwise the tool name (e.g. "bash").
func (p toolCallStartedPayload) commandLine() string {
	for _, raw := range []json.RawMessage{p.Arguments, p.Input} {
		if len(raw) == 0 {
			continue
		}
		var m map[string]any
		if json.Unmarshal(raw, &m) == nil {
			if cmd := searchCommand(m, 3); cmd != "" {
				return prettyCommandLabel(cmd)
			}
			if target := searchFileTarget(m, 3); target != "" {
				return prettyCommandLabel(p.Name + " " + target)
			}
			if subject := searchToolSubject(m, 3); subject != "" {
				return prettyCommandLabel(p.Name + " " + subject)
			}
		}
	}
	if p.Name == "" {
		// An adapter that names neither the tool nor its arguments still has to
		// leave a mark: a bare "▸" reads as a rendering fault, and silence would
		// hide that the agent did something.
		return "tool call"
	}
	return p.Name
}

var (
	// shellWrapperRE matches the shell invocation agents wrap commands in
	// ("/bin/bash -lc ", "sh -c ", "zsh -ic "). It's the same for every call,
	// so displaying it spends the label's first ~15 columns saying nothing and
	// pushes the part you're reading for off the right edge.
	shellWrapperRE = regexp.MustCompile(`^(?:/usr/bin/|/bin/)?(?:bash|zsh|ksh|dash|sh)\s+-[a-z]*c\s+`)
	// whitespaceRunRE collapses newlines and runs of spaces. A heredoc or a
	// multi-line script would otherwise break the one-line-per-call layout.
	whitespaceRunRE = regexp.MustCompile(`\s+`)
)

// workspaceRootPrefix is the sandbox working directory. Commands run there, so
// "/workspace/styles.css" and "styles.css" name the same file and the prefix is
// pure width in a label — the shortened form is still correct to copy into
// `doctl agents exec`, which also lands in /workspace.
const workspaceRootPrefix = "/workspace/"

// prettyCommandLabel reduces a raw tool command to what's worth reading: the
// command itself rather than the shell that wrapped it, workspace-relative
// paths, and a single line.
func prettyCommandLabel(cmd string) string {
	cmd = strings.TrimSpace(cmd)
	if wrapper := shellWrapperRE.FindString(cmd); wrapper != "" {
		if inner := strings.TrimSpace(cmd[len(wrapper):]); inner != "" {
			cmd = unquoteShellWord(inner)
		}
	}
	cmd = strings.ReplaceAll(cmd, workspaceRootPrefix, "")
	return strings.TrimSpace(whitespaceRunRE.ReplaceAllString(cmd, " "))
}

// unquoteShellWord strips one layer of surrounding shell quoting and unescapes
// the quote character inside it, so `"rg -n \"h1\" styles.css"` reads as
// `rg -n "h1" styles.css`. Returns s unchanged unless it is a single fully
// quoted word — several quoted words in a row ('a' 'b') are left alone, since
// removing the outer pair there would change what the command says.
func unquoteShellWord(s string) string {
	if len(s) < 2 {
		return s
	}
	quote := s[0]
	if quote != '\'' && quote != '"' {
		return s
	}
	if s[len(s)-1] != quote {
		return s
	}
	inner := s[1 : len(s)-1]
	for i := 0; i < len(inner); i++ {
		if quote == '"' && inner[i] == '\\' {
			i++
			continue
		}
		if inner[i] == quote {
			return s
		}
	}
	if quote == '"' {
		inner = strings.ReplaceAll(inner, `\"`, `"`)
	}
	return inner
}

type toolCallCompletedPayload struct {
	ToolCallID string `json:"tool_call_id"`
	OK         bool   `json:"ok"`
	DurationMS int64  `json:"duration_ms"`
	Summary    string `json:"summary,omitempty"`
}

// summaryLine renders Summary as a single line, falling back to "done" when the
// adapter reported nothing. Used where the result is its own line and so can't
// be left blank.
func (p toolCallCompletedPayload) summaryLine() string {
	if s := p.oneLineSummary(80); s != "" {
		return s
	}
	return "done"
}

// oneLineSummary renders Summary as a single line of at most max runes, or ""
// when the adapter reported nothing. Adapters put up to a few hundred
// characters of tool output in it, and a multi-line value would smear across
// the reserved spinner row. Mirrors the openAI attach renderer's treatment of
// item.output.
func (p toolCallCompletedPayload) oneLineSummary(max int) string {
	s := strings.TrimSpace(p.Summary)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	if s == "" {
		return ""
	}
	return truncateRunes(s, max)
}

// resultSuffix renders the completion half of a merged tool line: the outcome
// mark, then whatever the adapter actually reported. It also returns the
// suffix's printable width, since the styled string carries ANSI escapes that
// len() would count. Summary and duration are both optional — codex currently
// sends neither, and a bare ✓ is honest where "done (0ms)" would dress an
// absent result up as a measured one.
func (p toolCallCompletedPayload) resultSuffix() (string, int) {
	mark, markWidth := colorize("✓", colSuccess), 1
	if !p.OK {
		mark = colorize("✗", colError)
	}
	var parts []string
	if s := p.oneLineSummary(60); s != "" {
		parts = append(parts, s)
	}
	if p.DurationMS > 0 {
		parts = append(parts, fmt.Sprintf("%dms", p.DurationMS))
	}
	if len(parts) == 0 {
		return mark, markWidth
	}
	detail := strings.Join(parts, " · ")
	return mark + " " + colorize(detail, colMuted), markWidth + 1 + utf8.RuneCountInString(detail)
}

// hitlRequestedPayload is the data body of a run.human_input_requested event.
// Harness-api forwards the HITLRequest shape (action + details) at the top
// level; older / nested adapters also wrap fields under "payload". Both are
// accepted so reattach (which re-injects only this frame, not tool_call_started)
// can still surface the command being approved.
type hitlRequestedPayload struct {
	HitlID    string         `json:"hitl_id"`
	RequestID string         `json:"request_id"`
	Action    string         `json:"action"`
	Details   map[string]any `json:"details"`
	Payload   map[string]any `json:"payload"`
}

func (p hitlRequestedPayload) id() string {
	if p.HitlID != "" {
		return p.HitlID
	}
	return p.RequestID
}

// fields returns the map hitlCommandSummary / hitlActionLabel should search.
// Merges nested "payload" (legacy adapters) with top-level action+details
// (HITLRequest as forwarded by harness-api) so reattach can read details.command
// even when no tool_call_started event is replayed.
func (p hitlRequestedPayload) fields() map[string]any {
	m := map[string]any{}
	for k, v := range p.Payload {
		m[k] = v
	}
	if p.Action != "" {
		if _, exists := m["action"]; !exists {
			m["action"] = p.Action
		}
	}
	if len(p.Details) > 0 {
		if _, exists := m["details"]; !exists {
			m["details"] = p.Details
		}
		// Flatten details so command/cmd/argv are found without relying on
		// recursion depth (matches harness-trigger runrender).
		for k, v := range p.Details {
			if _, exists := m[k]; !exists {
				m[k] = v
			}
		}
	}
	if len(m) == 0 {
		return nil
	}
	return m
}

func (p hitlRequestedPayload) commandSummary() string {
	if p.isMCPElicitation() {
		return p.elicitationSummary()
	}
	return hitlCommandSummary(p.fields())
}

func (p hitlRequestedPayload) actionLabel() string {
	if p.isMCPElicitation() {
		return p.elicitationSummary()
	}
	return hitlActionLabel(p.fields())
}

type hitlResolvedPayload struct {
	HitlID  string `json:"hitl_id"`
	Outcome int32  `json:"outcome"`
	Actor   string `json:"actor,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

// hitlHarnessActor resolves an ask nobody answered: the harness closes each
// approval a turn leaves open when the turn ends (cancelled, failed or
// finished), as a reject with this actor and a reason.
const hitlHarnessActor = "system:harness"

// cancelled reports an ask the harness closed because its turn ended, rather
// than one a person rejected. Shown as "Rejected", a cancelled turn read as
// if someone had turned the command down.
func (p hitlResolvedPayload) cancelled() bool {
	return p.Actor == hitlHarnessActor && p.Outcome == 2
}

type runCompletedPayload struct {
	TotalTokensIn  int64 `json:"total_tokens_in"`
	TotalTokensOut int64 `json:"total_tokens_out"`
	RunCostMicros  int64 `json:"run_cost_micros"`
}

type runFailedPayload struct {
	Code    int32  `json:"code"`
	Message string `json:"message,omitempty"`
}

// runFailureCodeCancelled is RUN_FAILURE_CODE_CANCELLED: the turn was stopped
// on request (Esc, or another client's cancel), not by a fault.
const runFailureCodeCancelled = 7

// runPausedPayload carries why a run stopped. The server documents the reason
// as an open string, so it is rendered rather than switched on exhaustively.
type runPausedPayload struct {
	Reason string `json:"reason,omitempty"`
}

// sessionUpdatedPayload is the session.updated event body.
//
// A prepay pause arrives here as well as on run.paused, and often only here:
// run.paused needs a run to pause, so a session the gate stops between turns —
// or while it sits idle waiting for a prompt — announces itself solely through
// this event. That made the balance explanation unreachable on the path where
// the stream goes quiet and stays quiet.
type sessionUpdatedPayload struct {
	Status      string `json:"status"`
	PauseReason string `json:"pause_reason,omitempty"`
	// ChangedFields is the server's own statement of what this event changed.
	// Every session.updated after a pause still carries status=paused, so
	// without it a long-paused session would reprint its pause card on every
	// unrelated update (a rename, a sandbox field) for as long as it stayed
	// paused.
	ChangedFields []string `json:"changed_fields,omitempty"`
}

// isPaused reports whether this update describes a paused session. The event
// spells the status short ("paused") while the session model uses the enum
// ("SESSION_STATUS_PAUSED"); both reach this code, so both are accepted.
func (p sessionUpdatedPayload) isPaused() bool {
	return normalizeSessionStatus(p.Status) == humanSessionStatus(godo.HostedAgentSessionStatusPaused)
}

// announcesPause reports whether this is the update that paused the session,
// as opposed to a later one that merely still carries status=paused. Only the
// former is worth interrupting the transcript for.
func (p sessionUpdatedPayload) announcesPause() bool {
	if !p.isPaused() {
		return false
	}
	if len(p.ChangedFields) == 0 {
		// The field is optional, and a paused status is then all we have to go
		// on. Announcing is the safer default: a repeated card is noise, but a
		// silent pause is the bug this exists to fix.
		return true
	}
	for _, f := range p.ChangedFields {
		switch strings.ToLower(strings.TrimSpace(f)) {
		case "status", "pause_reason":
			return true
		}
	}
	return false
}

// normalizeSessionStatus folds a status to the bare form humanSessionStatus
// produces, so the stream's short spelling and the model's enum compare equal.
func normalizeSessionStatus(s string) string {
	return humanSessionStatus(godo.HostedAgentSessionStatus(strings.ToUpper(strings.TrimSpace(s))))
}

func renderEvent(w io.Writer, ev godo.HostedAgentEvent) {
	switch ev.Kind {
	case godo.HostedAgentEventKindTokenChunk:
		var p tokenChunkPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			fmt.Fprint(w, p.Text)
		}
	case godo.HostedAgentEventKindRunStarted:
		// The server sometimes echoes the prompt in `agent`, so don't render it;
		// keep the marker clean and let the spinner convey activity. The sender
		// is the exception: in a session several people share, who sent the turn
		// is the one thing the marker can usefully add.
		marker := "▶ run started"
		var p runStartedPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			if who := p.Actor.label(); who != "" {
				marker += " by " + who
			}
		}
		fmt.Fprintf(w, "\n%s\n", colorize(marker, colMuted))
	case godo.HostedAgentEventKindRunLog:
		// Only `agents logs` reaches this: the attach loop handles run.log in its
		// own arm and never falls through, because printing between token chunks
		// splits a streaming message. Replay has no such constraint, and without
		// this the transcript showed a bare timestamped "run.log" with the
		// message — the whole content of the event — dropped on the floor.
		if msg := runLogMessage(ev.Payload); msg != "" {
			fmt.Fprintf(w, "%s\n", colorize("  "+msg, colMuted))
		}
	case godo.HostedAgentEventKindToolCallStarted:
		var p toolCallStartedPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			renderToolStart(w, p.commandLine())
		}
	case godo.HostedAgentEventKindToolCallCompleted:
		var p toolCallCompletedPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			mark := colorize("✓", colSuccess)
			if !p.OK {
				mark = colorize("✗", colError)
			}
			line := fmt.Sprintf("  %s %s", mark, p.summaryLine())
			// A zero duration means the adapter never reported one; "(0ms)"
			// would read as a measured sub-millisecond command.
			if p.DurationMS > 0 {
				line += " " + colorize(fmt.Sprintf("(%dms)", p.DurationMS), colMuted)
			}
			fmt.Fprintln(w, line)
		}
	case godo.HostedAgentEventKindHITLRequested:
		var p hitlRequestedPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			renderApprovalLine(w, p.id(), p.commandSummary())
			if p.isMCPElicitation() {
				renderElicitationCard(w, p)
			}
		}
	case godo.HostedAgentEventKindHITLResolved:
		var p hitlResolvedPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			outcome := hitlOutcomeStyled(p.Outcome)
			if p.cancelled() {
				outcome = colorize("cancelled", colMuted)
			}
			fmt.Fprintf(w, "\n%s %s\n", colorize(p.HitlID, colMuted), outcome)
		}
	case godo.HostedAgentEventKindRunCompleted:
		var p runCompletedPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			// Gate the usage and cost segments separately, each on the field
			// it prints. Some adapters (e.g. opencode) send all zeros, and
			// codex reports tokens but no cost — a shared guard turned that
			// into a "$0.0000" price tag on a six-figure-token run.
			summary := "run complete"
			if p.TotalTokensIn > 0 || p.TotalTokensOut > 0 {
				summary = fmt.Sprintf("run complete · %d in / %d out tokens",
					p.TotalTokensIn, p.TotalTokensOut)
			}
			if p.RunCostMicros > 0 {
				summary += fmt.Sprintf(" · $%.4f", float64(p.RunCostMicros)/1_000_000)
			}
			fmt.Fprintf(w, "\n%s %s\n", colorize("✓", colSuccess), colorize(summary, colMuted))
			fmt.Fprintln(w, colorize(runSeparator, colMuted))
		}
	case godo.HostedAgentEventKindRunFailed:
		var p runFailedPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			if p.Code == runFailureCodeCancelled {
				// Asked for, not broken: muted rather than the error glyph.
				msg := p.Message
				if msg == "" {
					msg = "turn cancelled"
				}
				fmt.Fprintf(w, "\n%s %s\n", colorize("■", colMuted), colorize(msg, colMuted))
				fmt.Fprintln(w, colorize(runSeparator, colMuted))
				return
			}
			msg := fmt.Sprintf("run failed: code %d", p.Code)
			if p.Message != "" {
				msg = fmt.Sprintf("run failed: %s (code %d)", p.Message, p.Code)
			}
			fmt.Fprintf(w, "\n%s %s\n", colorize("✗", colError), colorize(msg, colError))
			fmt.Fprintln(w, colorize(runSeparator, colMuted))
		}
	case godo.HostedAgentEventKindRunPaused:
		var p runPausedPayload
		// Render even on a malformed payload: an unexplained pause is worse
		// than one with no reason attached.
		_ = json.Unmarshal(ev.Payload, &p)
		renderRunPaused(w, p.Reason)
	case godo.HostedAgentEventKindRunResumed:
		// The prepay top-off sweep resumes a session by forwarding a literal
		// "continue", so without this the agent looks like it started talking
		// on its own.
		fmt.Fprintf(w, "\n%s\n", colorize("▶ run resumed", colMuted))
	case godo.HostedAgentEventKindSessionUpdated:
		var p sessionUpdatedPayload
		// Render even on a malformed payload: "• session updated" is the right
		// fallback, and an unexplained pause is worse than none attached.
		_ = json.Unmarshal(ev.Payload, &p)
		if p.announcesPause() {
			renderPauseNotice(w, pauseSubjectSession, p.PauseReason)
			return
		}
		fmt.Fprintf(w, "\n%s\n", colorize("• session updated", colMuted))
	case godo.HostedAgentEventKindRunSandboxAllocated:
		fmt.Fprintf(w, "\n%s\n", colorize("• sandbox allocated", colMuted))
	case godo.HostedAgentEventKindRunSandboxReleased:
		fmt.Fprintf(w, "\n%s\n", colorize("• sandbox released", colMuted))
	case hostedAgentEventKindRunSteered:
		var p runSteeredPayload
		if err := json.Unmarshal(ev.Payload, &p); err == nil {
			fmt.Fprintf(w, "\n%s\n", colorize(p.line(ev.RunID), colMuted))
		}
	}
}

// hostedAgentEventKindRunSteered is run.steered, which godo does not name yet.
// The envelope's run_id is always the turn the steer was aimed at.
const hostedAgentEventKindRunSteered godo.HostedAgentEventKind = "run.steered"

// Values of run.steered's data.outcome (RunSteeredOutcome).
const (
	runSteeredDelivered = 1
	runSteeredNewTurn   = 2
	runSteeredDropped   = 3
)

// runSteeredPayload is run.steered's data. RunID is the turn that carries the
// steer: the aimed-at turn, the new turn, or empty for a drop.
type runSteeredPayload struct {
	Outcome int32     `json:"outcome"`
	RunID   string    `json:"run_id,omitempty"`
	Text    string    `json:"text"`
	Actor   *runActor `json:"actor,omitempty"`
}

// steerDelivered reports whether ev is a run.steered that joined the running
// turn, the only outcome that can cut a reply off mid-stream.
func steerDelivered(ev godo.HostedAgentEvent) bool {
	var p runSteeredPayload
	return json.Unmarshal(ev.Payload, &p) == nil && p.Outcome == runSteeredDelivered
}

// continuesCutOffReply reports whether ev is another answer token of the
// message a held steer cut off, which belongs above the "↳ steered" line.
func continuesCutOffReply(ev godo.HostedAgentEvent, src string) bool {
	if ev.Kind != godo.HostedAgentEventKindTokenChunk || ev.SourceEventID != src {
		return false
	}
	var p tokenChunkPayload
	return json.Unmarshal(ev.Payload, &p) == nil && !p.IsReasoning
}

// maxSteerEchoRunes caps the steer text echoed in the transcript, which only
// has to say which message this was: the user typed it, and it is above.
const maxSteerEchoRunes = 80

// line renders where a steer landed, for the turn aimedAt.
func (p runSteeredPayload) line(aimedAt string) string {
	text := strings.Join(strings.Fields(p.Text), " ")
	if r := []rune(text); len(r) > maxSteerEchoRunes {
		text = string(r[:maxSteerEchoRunes-1]) + "…"
	}
	by := ""
	if who := p.Actor.label(); who != "" {
		by = " by " + who
	}
	switch p.Outcome {
	case runSteeredDelivered:
		return fmt.Sprintf("↳ steered%s: %q", by, text)
	case runSteeredNewTurn:
		return fmt.Sprintf("↳ steer%s arrived after run %s ended; it runs as the next turn: %q", by, aimedAt, text)
	case runSteeredDropped:
		return fmt.Sprintf("↳ steer%s dropped: run %s was cancelled first: %q", by, aimedAt, text)
	default:
		return fmt.Sprintf("↳ steer%s: %q", by, text)
	}
}

// hitlOutcomeStatus returns the bold "<icon> <Verb>" status matching
// renderApprovalLine's "● Approval required" segment, so the resolved line
// reads as the same entry, just updated — approve green, reject red, defer
// yellow.
func hitlOutcomeStatus(code int32) string {
	switch code {
	case 1:
		return boldColor("✓ Approved", colSuccess)
	case 2:
		return boldColor("✗ Rejected", colError)
	case 3:
		return boldColor("⏸ Deferred", colWarning)
	default:
		return boldColor("• "+hitlOutcomeLabel(code), colMuted)
	}
}

// hitlOutcomeStyled renders a HITL outcome verb with a matching color:
// approve green, reject red, defer yellow.
func hitlOutcomeStyled(code int32) string {
	label := hitlOutcomeLabel(code)
	switch code {
	case 1:
		return colorize(label, colSuccess)
	case 2:
		return colorize(label, colError)
	case 3:
		return colorize(label, colWarning)
	default:
		return colorize(label, colMuted)
	}
}

// hitlOutcomeLabel maps the proto HITLOutcome int (on the SPI
// human_input_received event) to a human-readable verb.
func hitlOutcomeLabel(code int32) string {
	switch code {
	case 1:
		return "approve"
	case 2:
		return "reject"
	case 3:
		return "defer"
	default:
		return fmt.Sprintf("outcome %d", code)
	}
}

// cardRow formats a label/value line for agent summary cards. Labels are padded
// before color codes are applied so columns stay aligned in the terminal.
func cardRow(label, value string) string {
	return cardRowWidth(label, value, 8)
}

// startProxyCardBody is the start-proxy listening card (sans border).
// proxyPassword is printed bare for OPENCODE_SERVER_PASSWORD — never quoted
// and never embedded in Connect (argv exposure).
func startProxyCardBody(sessionRef, listenURL, connectCmd, proxyPassword string) string {
	var body strings.Builder
	fmt.Fprintf(&body, "%s\n\n", boldColor("Proxy listening", colSuccess))
	body.WriteString(cardRow("Session", sessionRef))
	body.WriteString(cardRow("Listen", listenURL))
	if proxyPassword != "" {
		body.WriteString(cardRow("Password", proxyPassword))
	}
	body.WriteString(cardRow("Connect", connectCmd))
	return body.String()
}

// cardRowWidth is cardRow with an explicit label column, for a card whose
// longest label does not fit the default 8 (e.g. "Protected"). Every row of
// such a card has to pass the same width or the values step out of line.
func cardRowWidth(label, value string, width int) string {
	padded := label
	if len(padded) < width {
		padded += strings.Repeat(" ", width-len(padded))
	}
	return fmt.Sprintf("  %s %s\n", boldColor(padded, colHighlight), value)
}

// renderAgentCard wraps body text in a rounded success border when styling is on.
func renderAgentCard(w io.Writer, body string) {
	out := body
	if stylingEnabled {
		out = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colSuccess).
			Padding(0, 2).
			MarginTop(1).
			Render(out)
	} else {
		out = "\n" + out
	}
	fmt.Fprintln(w, out)
}

// printAttachBanner renders the connection header shown when an interactive
// session is attached: what you're connected to, how to send, and the approval
// keys the agent will ask for mid-run.
//
// This deliberately isn't a bordered card. A drawn box is sized to its content
// once and then frozen in scrollback, so it can't reflow — resizing the
// terminal (or attaching in a pane narrower than the box) staircases the
// border, while prose just rewraps.
func printAttachBanner(w io.Writer, sess *do.HostedAgentSession, bridgeNote string) {
	ref := displaySessionRef(sess)
	agent := prettyAgentKind(sess.AgentKind)

	var body strings.Builder
	fmt.Fprintf(&body, "%s %s  %s %s\n",
		colorize("●", colSuccess),
		boldColor("Connected", colSuccess),
		boldColor(agent, colHighlight),
		colorize("· "+ref, colMuted))

	// Secondary identity lines only appear when they carry something the first
	// line doesn't, so the common case stays compact.
	if Verbose && sess != nil && strings.TrimSpace(sess.SessionID) != "" && sess.SessionID != ref {
		fmt.Fprintf(&body, "  %s %s\n", boldColor("ID", colHighlight), colorize(sess.SessionID, colMuted))
	}
	if note := strings.TrimSpace(bridgeNote); note != "" {
		fmt.Fprintf(&body, "  %s %s\n", boldColor("Bridge", colHighlight), colorize(note, colMuted))
	}

	// Indented to sit in the same left gutter as streamed agent output, which
	// leaves the ● as the only thing at column 0 for the eye to land on.
	fmt.Fprintf(&body, "  %s send · %s newline · %s detach · %s for more\n",
		colorize("Enter", colHighlight),
		colorize("Option/Alt + Enter", colHighlight),
		colorize("Ctrl + D", colHighlight),
		colorize("/help", colHighlight))

	// Worth repeating on every attach even though /help lists them: an approval
	// is the one input the agent blocks on mid-run, and its prompt is a single
	// line that scrolls out of sight in a busy transcript. Colored to match the
	// approval prompt itself, so the keys read as the same vocabulary there.
	fmt.Fprintf(&body, "  %s %s · %s %s · %s %s\n",
		colorize("y/a", colSuccess), colorize("approve", colMuted),
		colorize("n/r", colError), colorize("reject", colMuted),
		colorize("d", colWarning), colorize("defer", colMuted))

	fmt.Fprintf(w, "\n%s", body.String())
}

// helpRow is one entry in a printAttachHelp section: a command/key on the
// left, its description on the right.
type helpRow struct {
	key  string
	desc string
}

// printAttachHelp renders the /help output as plain, left-aligned text
// grouped into sections (no card/border — this is a reference list, not a
// status card). Each section's key column is aligned via tabwriter instead
// of hand-counted spaces — those drift out of alignment across terminals,
// fonts, and edits, which is what made the old /help output look broken.
func printAttachHelp(w io.Writer) {
	var body strings.Builder
	fmt.Fprintf(&body, "%s\n\n", boldColor("Attach help", colHighlight))

	writeHelpSection(&body, "Turn in progress", []helpRow{
		{"Enter", "steer the turn: add the message without stopping it"},
		{"Tab", "queue the message for the next turn"},
		{"Ctrl-C, Esc on an empty prompt", "cancel the turn; the session stays ready"},
	})
	fmt.Fprintln(&body)
	writeHelpSection(&body, "Detach (session keeps running)", []helpRow{
		{"Ctrl-D, /exit", "close the local connection"},
		{"Ctrl-C", "same, when no turn is running or a cancel is already sent"},
	})
	fmt.Fprintln(&body)
	writeHelpSection(&body, "Session controls", []helpRow{
		{"/pause", "pause the session"},
		{"/resume", "resume a paused session"},
		{"/upload <file> [dest] [--archive]", "upload into the workspace"},
		{"/download <src> [file] [--archive]", "download from the workspace"},
	})
	fmt.Fprintln(&body)
	writeHelpSection(&body, "Approvals pending (no Enter needed in a TTY)", []helpRow{
		{"↑/↓ then Enter", "move highlight, confirm the selected outcome"},
		{"y, a", "approve the oldest pending request"},
		{"n, r", "reject the oldest pending request"},
		{"d", "defer the oldest pending request"},
		{"/a, /r, /d [request-id]", "resolve a specific request (defaults to oldest)"},
		{"/pending", "list requests waiting on you"},
		{"(piped input)", "send `yes` / `no` / `defer` followed by a newline"},
	})
	fmt.Fprintln(&body)
	writeHelpSection(&body, "Line editing (TTY attach prompt)", []helpRow{
		{"Ctrl-A / Ctrl-E, Home / End", "beginning / end of line"},
		{"Ctrl-B / Ctrl-F", "character left / right"},
		{"Alt-B / Alt-F", "word left / right"},
		{"Ctrl-W, Alt-Backspace", "delete word backward"},
		{"Ctrl-U / Ctrl-K", "kill to start / end of line"},
		{"Ctrl-D / Delete", "delete character forward"},
		{"Esc", "clear current input"},
		{"↑ / ↓", "recall previous messages sent this session"},
	})
	fmt.Fprintln(&body)
	writeHelpSection(&body, "Other", []helpRow{
		{"Option/Alt + Enter", "insert a newline (compose a multi-line message)"},
		{"/ then Tab", "autocomplete a command"},
		{agentCLI + " attach <session>", "reattach after detaching"},
		{agentCLI + " remove <session>", "remove the session"},
	})

	fmt.Fprint(w, strings.TrimRight(body.String(), "\n")+"\n")
}

// writeHelpSection writes a muted section title followed by its rows, key
// and description columns aligned with tabwriter.
func writeHelpSection(b *strings.Builder, title string, rows []helpRow) {
	fmt.Fprintln(b, colorize(title, colMuted))
	tw := tabwriter.NewWriter(b, 0, 0, 3, ' ', 0)
	for _, row := range rows {
		fmt.Fprintf(tw, "  %s\t%s\n", boldColor(row.key, colHighlight), row.desc)
	}
	tw.Flush()
}

// agentKindDisplayNames maps hosted-agent kinds to their canonical,
// user-facing product names (e.g. AGENT_KIND_OPENCODE -> "OpenCode") so every
// agent surface — session cards, lists, triggers — uses consistent casing.
var agentKindDisplayNames = map[godo.HostedAgentKind]string{
	godo.HostedAgentKindClaudeCode:  "Claude Code",
	godo.HostedAgentKindOpenCode:    "OpenCode",
	godo.HostedAgentKindCodexCLI:    "Codex CLI",
	godo.HostedAgentKindCursorCLI:   "Cursor CLI",
	godo.HostedAgentKindOpenAICodex: "Codex",
	hostedAgentKindOpenHands:        "OpenHands",
	hostedAgentKindHermes:           "Hermes",
	hostedAgentKindLangGraph:        "LangGraph",
	hostedAgentKindCrewAI:           "CrewAI",
	hostedAgentKindMinimaxCode:      "MiniMax Code",
	godo.HostedAgentKindCustom:      "Custom",
	godo.HostedAgentKindNone:        "None",
	hostedAgentKindSandbox:          "None",
}

// The agent kinds harness-api reports for sessions that godo has no constant
// for yet: the OpenHands Agent Server (template `openhands`), the Hermes
// gateway (template `coding-hermes`), the LangGraph and CrewAI framework
// adapters, and MiniMax Code (template `coding-minimax-code`). Declared here
// until godo adds them; the wire values are the ones harness-api emits.
const (
	hostedAgentKindOpenHands   godo.HostedAgentKind = "AGENT_KIND_OPENHANDS"
	hostedAgentKindHermes      godo.HostedAgentKind = "AGENT_KIND_HERMES"
	hostedAgentKindLangGraph   godo.HostedAgentKind = "AGENT_KIND_LANGGRAPH"
	hostedAgentKindCrewAI      godo.HostedAgentKind = "AGENT_KIND_CREWAI"
	hostedAgentKindMinimaxCode godo.HostedAgentKind = "AGENT_KIND_MINIMAX_CODE"
)

// prettyAgentKind turns AGENT_KIND_OPENCODE into the friendly "OpenCode"
// label. Falls back to the sentinel "agent" for unspecified or unrecognized
// kinds; callers use that sentinel to fall back to a different display name.
func prettyAgentKind(k godo.HostedAgentKind) string {
	if name, ok := agentKindDisplayNames[k]; ok {
		return name
	}
	return "agent"
}

// renderHITLStatusLine prints the shared "<status>  ·  <label>  ·  <id>"
// structure behind both renderApprovalLine and renderApprovalResolvedLine, so
// a resolution reads as an update to the request's line rather than an
// unrelated one. fallback fills the label slot when label is empty; pass ""
// to omit that segment entirely.
func renderHITLStatusLine(w io.Writer, status, label, fallback, hitlID string) {
	parts := []string{status}
	switch {
	case label != "":
		parts = append(parts, boldColor(label, colHighlight))
	case fallback != "":
		parts = append(parts, colorize(fallback, colMuted))
	}
	parts = append(parts, colorize(hitlID, colMuted))
	fmt.Fprintf(w, "\n%s\n", strings.Join(parts, colorize("  ·  ", colMuted)))
}

// renderApprovalLine prints the one-line approval prompt with an optional
// command and the full HITL request id. The outcomes are shown by the
// interactive menu.
func renderApprovalLine(w io.Writer, hitlID, cmd string) {
	// The adapter didn't tell us what this approval is for (no command in
	// the HITL payload and no paired tool call). Label it rather than
	// leaving a bare id that reads as a glitch.
	renderHITLStatusLine(w, boldColor("● Approval required", colWarning), cmd, "action pending", hitlID)
}

// renderApprovalResolvedLine prints a HITL resolution using the exact same
// layout as renderApprovalLine (status  ·  label  ·  id) with label carried
// over from the original request, so it reads as that line updating in
// place rather than a disconnected "<id> approve" receipt.
func renderApprovalResolvedLine(w io.Writer, hitlID, label string, outcome int32) {
	renderHITLStatusLine(w, hitlOutcomeStatus(outcome), label, "", hitlID)
}

// renderToolStart prints the "running a tool" line on its own, for consumers
// that see a start without a paired completion (the logs renderer, and piped
// attach output where there's no spinner to carry the command).
func renderToolStart(w io.Writer, cmd string) {
	renderToolLine(w, cmd, "", 0)
}

// renderToolLine prints one tool call as a single line: "▸ <cmd>" plus an
// optional result suffix whose printable width is suffixWidth. The command is
// truncated to fit the terminal, because a wrapped label breaks the ▸/✓ column
// that makes a run's tool calls scannable.
func renderToolLine(w io.Writer, cmd, suffix string, suffixWidth int) {
	// "▸ " ahead of the label, two spaces before the suffix.
	budget := mdWrapWidth() - 2 - suffixWidth
	if suffixWidth > 0 {
		budget -= 2
	}
	if budget < minToolLabelWidth {
		budget = minToolLabelWidth
	}
	label := boldColor(truncateRunes(cmd, budget), colHighlight)
	if suffix == "" {
		fmt.Fprintf(w, "\n%s %s\n", colorize("▸", colHighlight), label)
		return
	}
	fmt.Fprintf(w, "\n%s %s  %s\n", colorize("▸", colHighlight), label, suffix)
}

// minToolLabelWidth keeps a long result suffix from squeezing the command out
// of its own line; better to let the line run slightly wide than to show three
// characters of the command.
const minToolLabelWidth = 24

// toolSpinnerLabel is the caption an in-flight tool call gives the spinner.
// Trimmed harder than a committed line: the spinner redraws in place one row
// above the prompt, so it has to fit without wrapping.
func toolSpinnerLabel(cmd string) string {
	return truncateRunes(cmd, mdWrapWidth()-12)
}

// toolLineTracker pairs a tool_call_started with its tool_call_completed so the
// two render as one committed line ("▸ cmd  ✓ 12ms") rather than a start line,
// a result line, and — because the sticky spinner reinits between them — a dead
// row in the middle. While a call is in flight its command rides the thinking
// spinner's label: the spinner is already the run's live indicator, so an
// unfinished call costs no committed rows at all.
//
// Deferring only makes sense when there IS a spinner. Without one (piped
// output, the logs renderer) the start prints immediately as before, and the
// completion falls back to its own line — losing the pairing but never the
// record of what ran.
type toolLineTracker struct {
	// labels maps tool_call_id to the command label of a call whose result
	// hasn't arrived. A map rather than one slot because an adapter may run
	// several calls concurrently.
	labels map[string]string
	// order preserves arrival order so an interrupted run flushes its
	// unfinished calls in the order they started.
	order []string
}

// start records an in-flight call and reports the label to hand the spinner.
// When deferrable is false it prints the start line immediately instead and
// returns "".
func (t *toolLineTracker) start(w io.Writer, id, cmd string, deferrable bool) string {
	if !deferrable || id == "" {
		renderToolStart(w, cmd)
		return ""
	}
	if t.labels == nil {
		t.labels = map[string]string{}
	}
	t.labels[id] = cmd
	t.order = append(t.order, id)
	return cmd
}

// finish prints the completed call as one line when its start was deferred,
// otherwise as a standalone result line (a reattach replays the completion
// without the start that named the command).
func (t *toolLineTracker) finish(w io.Writer, p toolCallCompletedPayload) {
	suffix, width := p.resultSuffix()
	cmd, ok := t.labels[p.ToolCallID]
	if !ok {
		fmt.Fprintf(w, "  %s\n", suffix)
		return
	}
	t.forget(p.ToolCallID)
	renderToolLine(w, cmd, suffix, width)
}

// flush prints any call still in flight, for a run that ended (or a stream that
// dropped) before its result arrived. Without this the command would vanish
// entirely, which reads as the agent never having run it.
func (t *toolLineTracker) flush(w io.Writer) {
	for _, id := range t.order {
		cmd, ok := t.labels[id]
		if !ok {
			continue
		}
		delete(t.labels, id)
		renderToolLine(w, cmd, colorize("… no result", colMuted), 11)
	}
	t.order = nil
}

func (t *toolLineTracker) forget(id string) {
	delete(t.labels, id)
	for i, open := range t.order {
		if open == id {
			t.order = append(t.order[:i], t.order[i+1:]...)
			break
		}
	}
}

// hitlCommandSummary extracts the best one-line command/action label from a
// HITLRequested payload. The wire shape is a generic JSON object, so search the
// common command keys (recursing one level into nested objects) and argv, then
// fall back to a friendly name for the action kind.
func hitlCommandSummary(payload map[string]any) string {
	if s := searchCommand(payload, 3); s != "" {
		return s
	}
	if lbl := hitlActionLabel(payload); lbl != "" {
		return prettyHITLAction(lbl)
	}
	return ""
}

// searchCommand looks for a command string (or argv array) at the top level of
// m, then recurses into nested maps up to depth levels deep.
func searchCommand(m map[string]any, depth int) string {
	if m == nil || depth < 0 {
		return ""
	}
	for _, key := range []string{"command", "cmd", "command_line", "commandline", "script"} {
		if v, ok := m[key].(string); ok && v != "" {
			return v
		}
	}
	if argv, ok := m["argv"].([]any); ok && len(argv) > 0 {
		parts := make([]string, 0, len(argv))
		for _, a := range argv {
			if s, ok := a.(string); ok {
				parts = append(parts, s)
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, " ")
		}
	}
	for _, v := range m {
		if sub, ok := v.(map[string]any); ok {
			if s := searchCommand(sub, depth-1); s != "" {
				return s
			}
		}
	}
	return ""
}

// searchFileTarget returns a "<path> (<operation>)" label for tool calls that
// act on a file instead of running a command — codex's file_change carries
// path+operation, and MCP tools often take a path. Without it those calls
// render as a bare tool name, so a transcript never names the file that changed.
func searchFileTarget(m map[string]any, depth int) string {
	if m == nil || depth < 0 {
		return ""
	}
	path := ""
	for _, key := range []string{"path", "file_path", "filepath", "file"} {
		if v, ok := m[key].(string); ok && v != "" {
			path = v
			break
		}
	}
	if path == "" {
		for _, v := range m {
			if sub, ok := v.(map[string]any); ok {
				if s := searchFileTarget(sub, depth-1); s != "" {
					return s
				}
			}
		}
		return ""
	}
	if op, ok := m["operation"].(string); ok && op != "" {
		return path + " (" + op + ")"
	}
	return path
}

// searchToolSubject finds the argument worth showing for a tool that runs
// neither a shell command nor a file edit — an MCP call's query, the URL it
// fetches, the pattern it looks for. Without it such a call renders as its bare
// name, which says something ran but not what it was asked to do.
//
// Deliberately separate from searchCommand: HITL approval lines use that one,
// and labelling a search query as the command awaiting approval would misstate
// what you're being asked to allow.
func searchToolSubject(m map[string]any, depth int) string {
	if m == nil || depth < 0 {
		return ""
	}
	for _, key := range []string{"query", "search_query", "q", "url", "uri", "pattern", "prompt"} {
		if v, ok := m[key].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	for _, v := range m {
		if sub, ok := v.(map[string]any); ok {
			if s := searchToolSubject(sub, depth-1); s != "" {
				return s
			}
		}
	}
	return ""
}

// prettyHITLAction maps a HITL action-kind constant to a human-readable verb;
// unknown values are returned as-is.
func prettyHITLAction(s string) string {
	switch godo.HostedAgentHITLActionKind(s) {
	case godo.HostedAgentHITLActionBash:
		return "run a shell command"
	case godo.HostedAgentHITLActionFileWriteOutsideWorkspace:
		return "write a file outside the workspace"
	case godo.HostedAgentHITLActionGitHubCommitPush:
		return "commit and push to GitHub"
	case godo.HostedAgentHITLActionGitHubCreatePR:
		return "create a pull request"
	case godo.HostedAgentHITLActionGitHubBranchDelete:
		return "delete a branch"
	case godo.HostedAgentHITLActionGitHubForcePush:
		return "force-push to GitHub"
	}
	return s
}

// hitlOutcomeForSelection maps the arrow-menu index (0/1/2) to an outcome.
func hitlOutcomeForSelection(sel int) godo.HostedAgentHITLOutcome {
	switch sel {
	case 1:
		return godo.HostedAgentHITLOutcomeReject
	case 2:
		return godo.HostedAgentHITLOutcomeDefer
	default:
		return godo.HostedAgentHITLOutcomeApprove
	}
}

// hitlMenuPrompt renders the single-line, arrow-navigable approve/reject/defer
// menu shown as the prompt while a HITL request is pending. sel is the
// highlighted option; n is the queue depth.
func hitlMenuPrompt(sel, n int) string {
	labels := [3]string{"Approve", "Reject", "Defer"}
	keys := [3]string{"y", "n", "d"}
	colors := [3]lipgloss.Color{colSuccess, colError, colWarning}
	parts := make([]string, 3)
	for i := 0; i < 3; i++ {
		// Pair each label with its shortcut key so the two input methods
		// (arrow-navigate vs. press-a-key) read as one thing, not two
		// unrelated groups.
		label := fmt.Sprintf("%s (%s)", labels[i], keys[i])
		if i == sel {
			parts[i] = hitlOptionSelected(label, colors[i])
		} else {
			parts[i] = colorize(label, colMuted)
		}
	}
	menu := strings.Join(parts, "   ")
	hint := colorize("↑/↓ + Enter, or press a key", colMuted)
	pendingNote := ""
	if n > 1 {
		pendingNote = colorize(fmt.Sprintf(" · %d pending", n), colMuted)
	}
	return fmt.Sprintf("%s   %s%s > ", menu, hint, pendingNote)
}

// hitlOptionSelected styles the highlighted menu option. Without styling it
// falls back to bracketing so the selection is still visible.
func hitlOptionSelected(label string, c lipgloss.Color) string {
	if !stylingEnabled {
		return "[" + label + "]"
	}
	return lipgloss.NewStyle().Foreground(c).Bold(true).Reverse(true).Render(" " + label + " ")
}

// hitlActionLabel pulls the best human-readable label out of a HITLRequested
// payload map. The harness-api wire shape isn't strongly typed in our event
// payload (it's a generic JSON object), so we try a couple of plausible keys.
// Returns "" if no label is present so the caller can decide how to render.
func hitlActionLabel(payload map[string]any) string {
	if payload == nil {
		return ""
	}
	for _, key := range []string{"action", "kind", "tool", "name"} {
		if v, ok := payload[key].(string); ok && v != "" {
			return v
		}
	}
	return ""
}

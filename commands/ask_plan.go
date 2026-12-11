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
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/internal/askhints"
	"github.com/digitalocean/doctl/internal/askhistory"
	"github.com/digitalocean/doctl/internal/ui"

	"github.com/charmbracelet/lipgloss"
)

// reviewedStep is a proposed step after doctl has checked it against its own
// command tree. Its risk is the service's, raised by doctl's own check on the
// command name when that is higher.
type reviewedStep struct {
	Command     string        `json:"command"`
	Description string        `json:"description,omitempty"`
	Rationale   string        `json:"rationale,omitempty"`
	Risk        askhints.Risk `json:"risk"`
	// RiskSource is how the service decided Risk ("catalog", "rule", or
	// "model"), or "doctl" when doctl raised it.
	RiskSource string `json:"risk_source,omitempty"`
	Idempotent *bool  `json:"idempotent,omitempty"`
	Warning    string `json:"warning,omitempty"`
	Runnable   bool   `json:"runnable"`
	// External marks a step that is not a doctl command, such as an API
	// request. doctl shows it as written without checking it.
	External bool     `json:"external,omitempty"`
	Problems []string `json:"problems,omitempty"`

	argv []string
}

// placeholderArg finds placeholders when the service did not list them.
var placeholderArg = regexp.MustCompile(`<[^<>]+>`)

// reviewPlan checks and classifies every step of plan. With allowExternal,
// steps that are not doctl commands are kept as external steps rather than
// marked as problems.
func reviewPlan(plan *do.AskPlan, allowExternal bool) []reviewedStep {
	out := make([]reviewedStep, 0, len(plan.Steps))
	for _, s := range plan.Steps {
		out = append(out, reviewStep(s, allowExternal))
	}
	return out
}

func reviewStep(s do.AskPlanStep, allowExternal bool) reviewedStep {
	risk := askhints.ParseRisk(s.Risk)
	r := reviewedStep{
		Command:     s.Command,
		Description: s.Description,
		Rationale:   s.Rationale,
		// A step doctl cannot check is at least mutating.
		Risk:       risk.Max(askhints.Mutating),
		RiskSource: s.RiskSource,
		Idempotent: s.Idempotent,
		Warning:    s.Warning,
	}
	problem := func(format string, args ...any) { r.Problems = append(r.Problems, fmt.Sprintf(format, args...)) }
	placeholders := s.Placeholders
	if placeholders == nil {
		placeholders = placeholderArg.FindAllString(s.Command, -1)
	}

	argv, err := splitCommandLine(s.Command)
	if err == nil && s.Argv != nil && !slices.Equal(argv, s.Argv) {
		problem("the command does not match its arguments")
		return r
	}
	if allowExternal && s.Kind == do.AskStepHTTP && err == nil && len(argv) > 0 && !strings.Contains(s.Command, "\n") {
		r.External, r.Risk = true, risk
		if len(placeholders) > 0 {
			problem("fill in %s first", strings.Join(placeholders, ", "))
		}
		return r
	}
	if err != nil || len(argv) == 0 || argv[0] != "doctl" {
		problem("not a single doctl command")
		return r
	}
	if len(placeholders) > 0 {
		problem("fill in %s first", strings.Join(placeholders, ", "))
	}

	found, rest, err := DoitCmd.Find(argv[1:])
	path := strings.TrimSpace(strings.TrimPrefix(found.CommandPath(), "doctl"))
	switch {
	case err != nil, found == DoitCmd.Command:
		problem("not a doctl command")
		return r
	case !found.Runnable():
		problem("%q needs a subcommand", found.CommandPath())
		return r
	case path == askCommandName || strings.HasPrefix(path, askCommandName+" "):
		problem("doctl %s cannot run itself", askCommandName)
		return r
	}

	for i := 0; i < len(rest); i++ {
		a := rest[i]
		if a == "--" {
			break
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			continue
		}
		name, shorthand, hasValue := a, "", false
		if strings.HasPrefix(a, "--") {
			name, _, hasValue = strings.Cut(a[2:], "=")
		} else {
			name, shorthand, hasValue = "", a[1:2], len(a) > 2
		}
		f := lookupFlag(found, name, shorthand)
		if f == nil {
			problem("%s has no flag %s", found.CommandPath(), strings.SplitN(a, "=", 2)[0])
			continue
		}
		if !hasValue && f.NoOptDefVal == "" {
			i++
		}
	}

	r.Risk = risk
	if floor := askhints.Floor(path); floor.Max(risk) != risk {
		r.Risk, r.RiskSource = floor, "doctl"
	}
	r.argv = argv
	r.Runnable = len(r.Problems) == 0
	return r
}

// askPainter styles doctl ask output in the v2 palette, on stdout or on
// stderr.
type askPainter struct {
	env ui.Env
	err bool
}

func outPainter() askPainter { return askPainter{env: uiEnv()} }

func errPainter(c *CmdConfig) askPainter { return askPainter{env: c.UI, err: true} }

func (p askPainter) paint(color lipgloss.TerminalColor, bold bool, s string) string {
	if p.err {
		st := p.env.NewErrStyle().Foreground(color)
		if bold {
			st = st.Bold(true)
		}
		return p.env.SprintErr(st, s)
	}
	st := p.env.NewStyle().Foreground(color)
	if bold {
		st = st.Bold(true)
	}
	return p.env.Sprint(st, s)
}

func (p askPainter) bold(s string) string {
	if p.err {
		return p.env.SprintErr(p.env.NewErrStyle().Bold(true), s)
	}
	return p.env.Sprint(p.env.NewStyle().Bold(true), s)
}

func (p askPainter) dim(s string) string   { return p.paint(ui.ColorMuted, false, s) }
func (p askPainter) label(s string) string { return p.paint(ui.ColorLabel, false, s) }
func (p askPainter) sep() string {
	return p.paint(ui.ColorFrame, false, " "+p.env.Glyphs().Separator+" ")
}

// heading is a section title, in the uppercase of doctl's help sections,
// with any details after it set off by separators.
func (p askPainter) heading(title string, details ...string) string {
	s := p.bold(strings.ToUpper(title))
	for _, d := range details {
		if d != "" {
			s += p.sep() + p.label(d)
		}
	}
	return s
}

func (p askPainter) risk(r askhints.Risk, s string) string {
	switch r {
	case askhints.ReadOnly:
		return p.paint(ui.ColorSuccess, false, s)
	case askhints.Destructive:
		return p.paint(ui.ColorError, true, s)
	}
	return p.paint(ui.ColorWarning, false, s)
}

func (p askPainter) command(s string) string { return p.paint(ui.ColorInfo, true, s) }

func (p askPainter) warning(s string) string {
	return p.paint(ui.ColorWarning, false, p.env.Glyphs().Warning+" "+s)
}

func (p askPainter) warningText(s string) string { return p.paint(ui.ColorWarning, false, s) }

// askLabel is a label on stderr, such as the one naming the failed command
// being explained.
func askLabel(c *CmdConfig, s string) string { return errPainter(c).label(s) }

// riskLabel describes a step's risk: its level, whether it is safe to run
// again, and whether doctl could check the step.
func riskLabel(p askPainter, s reviewedStep) string {
	parts := []string{p.risk(s.Risk, string(s.Risk))}
	if s.Idempotent != nil && *s.Idempotent && s.Risk != askhints.ReadOnly {
		parts = append(parts, p.label("safe to retry"))
	}
	if s.External {
		parts = append(parts, p.dim("not a doctl command"))
	}
	return strings.Join(parts, p.sep())
}

// stepsHeading names the steps section after what the mode returns.
var stepsHeading = map[do.AskMode]string{
	do.AskModeAsk:       "Commands",
	do.AskModeSuggest:   "Suggested commands",
	do.AskModePropose:   "Proposed steps",
	do.AskModeInference: "Setup steps",
}

// planPrinter prints a plan on stdout one part at a time, as the service
// streams it, and reviews each step as it arrives. Sections are opened by
// their first part, and the steps section ends with its count and risks.
type planPrinter struct {
	c             *CmdConfig
	p             askPainter
	mode          do.AskMode
	allowExternal bool

	section  string
	reviewed []reviewedStep
	started  bool
}

func newPlanPrinter(c *CmdConfig, mode do.AskMode) *planPrinter {
	return &planPrinter{c: c, p: outPainter(), mode: mode, allowExternal: mode == do.AskModeInference}
}

// open starts section name unless it is the current one, with a blank line
// between sections.
func (pp *planPrinter) open(name, heading string) {
	if pp.section == name {
		return
	}
	pp.closeSteps()
	if pp.started {
		fmt.Fprintln(pp.c.Out)
	}
	pp.section, pp.started = name, true
	if heading != "" {
		fmt.Fprintln(pp.c.Out, pp.p.heading(heading))
	}
}

func (pp *planPrinter) closeSteps() {
	if pp.section != "steps" {
		return
	}
	count := fmt.Sprintf("%d steps", len(pp.reviewed))
	if len(pp.reviewed) == 1 {
		count = "1 step"
	}
	fmt.Fprintf(pp.c.Out, "\n%s%s%s%s\n", planIndent, pp.p.label(count), pp.p.sep(), pp.p.label(riskSummary(pp.reviewed)))
	pp.section = "steps done"
}

// The plan's indentation levels: section content, the body of a step under
// its number, the command, and the continuation lines of a long command.
const (
	planIndent         = "  "
	planStepIndent     = "      "
	planCommandIndent  = "        "
	planContinueIndent = "          "
)

// planParamWidth is the column parameter values start at. Parameters stream
// one at a time, so names are padded to this rather than to the longest.
const planParamWidth = 14

// planWidth is the width plan output wraps to: the terminal's, capped so
// prose stays readable, or 80 columns when stdout is not a terminal.
func (pp *planPrinter) width() int {
	w := pp.p.env.DataWidth
	if w <= 0 {
		w = 80
	}
	return min(w, 100)
}

// hanging prints text wrapped to the plan width, with first before its first
// line and every later line indented to the same column. paint styles each
// line of text.
func (pp *planPrinter) hanging(first, indent, text string, paint func(string) string) {
	lines := wrapWords(text, max(pp.width()-len(indent), 20))
	if len(lines) == 0 {
		return
	}
	fmt.Fprintf(pp.c.Out, "%s%s\n", first, paint(lines[0]))
	for _, l := range lines[1:] {
		fmt.Fprintf(pp.c.Out, "%s%s\n", indent, paint(l))
	}
}

func plainText(s string) string { return s }

// wrapWords wraps text to width at spaces only, so names such as web-2 and
// flags such as --region are never split. A word longer than width keeps a
// line of its own.
func wrapWords(text string, width int) []string {
	var lines []string
	line := ""
	for _, w := range strings.Fields(text) {
		switch {
		case line == "":
			line = w
		case utf8.RuneCountInString(line)+1+utf8.RuneCountInString(w) <= width:
			line += " " + w
		default:
			lines = append(lines, line)
			line = w
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}

func (pp *planPrinter) answer(s string) {
	if s == "" {
		return
	}
	pp.open("answer", "")
	for _, para := range strings.Split(s, "\n") {
		if strings.TrimSpace(para) == "" || strings.HasPrefix(para, " ") || strings.HasPrefix(para, "\t") {
			fmt.Fprintln(pp.c.Out, strings.TrimRight(para, " \t"))
			continue
		}
		pp.hanging("", "", para, plainText)
	}
}

func (pp *planPrinter) parameter(prm do.AskPlanParameter) {
	pp.open("parameters", "Parameters")
	name := fmt.Sprintf("%-*s", planParamWidth-len(planIndent)-2, prm.Name)
	line := fmt.Sprintf("%s%s  %s", planIndent, pp.p.label(name), pp.p.bold(prm.Value))
	if prm.Source != "" {
		line += pp.p.sep() + pp.p.dim(prm.Source)
	}
	fmt.Fprintln(pp.c.Out, line)
}

// step prints one reviewed step: its number and description, its risk, the
// command on lines of its own so it can be copied whole, and then why it was
// proposed and anything to fix first.
func (pp *planPrinter) step(st do.AskPlanStep) {
	pp.open("steps", stepsHeading[pp.mode])
	s := reviewStep(st, pp.allowExternal)
	pp.reviewed = append(pp.reviewed, s)
	p, out := pp.p, pp.c.Out

	if len(pp.reviewed) > 1 {
		fmt.Fprintln(out)
	}
	number := fmt.Sprintf("%s%-*s", planIndent, len(planStepIndent)-len(planIndent), fmt.Sprintf("%d.", len(pp.reviewed)))
	if s.Description != "" {
		pp.hanging(p.dim(number), planStepIndent, s.Description, p.bold)
		fmt.Fprintf(out, "%s%s\n", planStepIndent, riskLabel(p, s))
	} else {
		fmt.Fprintf(out, "%s%s\n", p.dim(number), riskLabel(p, s))
	}
	warn := p.env.Glyphs().Warning + " "
	if s.Warning != "" {
		pp.hanging(planStepIndent+p.risk(s.Risk, warn), planStepIndent+strings.Repeat(" ", len([]rune(warn))), s.Warning, func(l string) string { return p.risk(s.Risk, l) })
	}

	fmt.Fprintln(out)
	for _, l := range commandLines(s.Command, pp.width()-len(planCommandIndent)) {
		fmt.Fprintf(out, "%s%s\n", planCommandIndent, p.command(l))
	}

	if s.Rationale == "" && len(s.Problems) == 0 {
		return
	}
	fmt.Fprintln(out)
	if s.Rationale != "" {
		pp.hanging(planStepIndent+p.label("why")+"  ", planStepIndent+"     ", s.Rationale, plainText)
	}
	for _, prob := range s.Problems {
		pp.hanging(planStepIndent+p.paint(ui.ColorWarning, false, warn), planStepIndent+strings.Repeat(" ", len([]rune(warn))), prob, p.warningText)
	}
}

func (pp *planPrinter) note(s string) {
	pp.open("notes", "Notes")
	bullet := pp.p.env.Glyphs().Bullet + " "
	pp.hanging(planIndent+pp.p.label(bullet), planIndent+strings.Repeat(" ", len([]rune(bullet))), s, plainText)
}

// commandLines lays out a command to fit width. A command that fits stays on
// one line. A longer one keeps its leading words on the first line and puts
// each flag, with its value, and each later argument on a line of its own,
// ending every line but the last with a shell continuation, so the lines
// still run when copied. Words are never split, including quoted ones, and a
// command doctl cannot split into words is left as it is.
func commandLines(cmd string, width int) []string {
	if len(cmd) <= width || strings.Contains(cmd, "\n") {
		return []string{cmd}
	}
	words, err := shellWords(cmd)
	if err != nil || len(words) < 2 {
		return []string{cmd}
	}

	head := 1
	for head < len(words) && !isFlagWord(words[head]) {
		head++
	}
	var groups []string
	for i := head; i < len(words); i++ {
		group := words[i]
		if isFlagWord(group) && !strings.Contains(group, "=") && i+1 < len(words) && !isFlagWord(words[i+1]) {
			group += " " + words[i+1]
			i++
		}
		groups = append(groups, group)
	}
	first := strings.Join(words[:head], " ")
	// A bare program name, such as curl, keeps its first flag: curl -X POST.
	if head == 1 && len(groups) > 0 {
		first += " " + groups[0]
		groups = groups[1:]
	}
	lines := append([]string{first}, groups...)
	if len(lines) == 1 {
		return lines
	}
	for i := range lines[:len(lines)-1] {
		lines[i] += ` \`
	}
	for i := 1; i < len(lines); i++ {
		lines[i] = strings.Repeat(" ", len(planContinueIndent)-len(planCommandIndent)) + lines[i]
	}
	return lines
}

func isFlagWord(w string) bool { return len(w) > 1 && w[0] == '-' }

// shellWords splits a command line at the spaces a POSIX shell would split
// it at, and returns each word exactly as written, quotes and escapes
// included.
func shellWords(s string) ([]string, error) {
	var (
		words   []string
		start   = -1
		quote   rune
		escaped bool
	)
	for i, r := range s {
		switch {
		case escaped:
			escaped = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			}
		case quote == '"':
			switch r {
			case '"':
				quote = 0
			case '\\':
				escaped = true
			}
		case r == ' ' || r == '\t':
			if start >= 0 {
				words = append(words, s[start:i])
				start = -1
			}
			continue
		case r == '\\':
			escaped = true
		case r == '\'' || r == '"':
			quote = r
		}
		if start < 0 {
			start = i
		}
	}
	if quote != 0 || escaped {
		return nil, fmt.Errorf("unterminated quote or escape")
	}
	if start >= 0 {
		words = append(words, s[start:])
	}
	return words, nil
}

// plan prints a plan that arrived whole.
func (pp *planPrinter) plan(plan *do.AskPlan) {
	pp.answer(plan.Answer)
	for _, prm := range plan.Parameters {
		pp.parameter(prm)
	}
	for _, s := range plan.Steps {
		pp.step(s)
	}
	for _, n := range plan.Notes {
		pp.note(n)
	}
}

// finish ends the last section.
func (pp *planPrinter) finish() { pp.closeSteps() }

func writePlanJSON(c *CmdConfig, plan *do.AskPlan, steps []reviewedStep) error {
	out := struct {
		Version    int                   `json:"version"`
		Answer     string                `json:"answer,omitempty"`
		Parameters []do.AskPlanParameter `json:"parameters,omitempty"`
		Steps      []reviewedStep        `json:"steps"`
		Notes      []string              `json:"notes,omitempty"`
	}{plan.Version, plan.Answer, plan.Parameters, steps, plan.Notes}
	enc := json.NewEncoder(c.Out)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func riskSummary(steps []reviewedStep) string {
	counts := map[askhints.Risk]int{}
	for _, s := range steps {
		counts[s.Risk]++
	}
	var parts []string
	for _, r := range []askhints.Risk{askhints.Destructive, askhints.Mutating, askhints.ReadOnly} {
		if n := counts[r]; n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, r))
		}
	}
	return strings.Join(parts, ", ")
}

// writePlanScript saves the plan as a script that stops at the first failure.
// Steps that cannot run as written, and steps doctl did not check, are left
// commented out.
func writePlanScript(c *CmdConfig, path string, mode do.AskMode, steps []reviewedStep) error {
	var b strings.Builder
	fmt.Fprintf(&b, "#!/bin/sh\n# Proposed by doctl %s %s. Review every step before running it.\nset -eu\n", askCommandName, mode)
	for i, s := range steps {
		fmt.Fprintf(&b, "\n# Step %d: %s\n", i+1, s.Risk)
		if s.Description != "" {
			fmt.Fprintf(&b, "# %s\n", strings.ReplaceAll(s.Description, "\n", " "))
		}
		switch {
		case s.External:
			fmt.Fprintf(&b, "# Not a doctl command, so doctl did not check it. Review it, then uncomment it.\n# %s\n", s.Command)
		case !s.Runnable:
			fmt.Fprintf(&b, "# Fix before running: %s\n# %s\n", strings.Join(s.Problems, "; "), s.Command)
		default:
			b.WriteString(joinCommandLine(s.argv) + "\n")
		}
	}
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		return err
	}
	notice("Saved the plan to %s. Run it with: sh %s", path, path)
	return nil
}

// printHistory lists the recorded commands, oldest first, with how each
// ended and what doctl suggested after a failure.
func printHistory(c *CmdConfig, h askhistory.History) {
	p := outPainter()
	g := p.env.Glyphs()
	if !h.Verified {
		warn("The doctl %s history was changed outside doctl. Commands that no longer verify are hidden and not sent. Run doctl %s history --clear to start over.", askCommandName, askCommandName)
	}
	if len(h.Entries) == 0 {
		notice("No doctl commands have been recorded yet.")
		return
	}

	status := p.paint(ui.ColorSuccess, false, "verified")
	if !h.Verified {
		status = p.paint(ui.ColorWarning, false, "not verified")
	}
	fmt.Fprintln(c.Out, p.heading("History", fmt.Sprintf("last %d, oldest first", len(h.Entries)))+p.sep()+status)

	const stamp = "Jan 02 15:04"
	indent := strings.Repeat(" ", 4+len(stamp)+2)
	for _, e := range h.Entries {
		mark := p.paint(ui.ColorSuccess, false, g.Success)
		if e.ExitCode != 0 {
			mark = p.paint(ui.ColorError, false, g.Failure)
		}
		fmt.Fprintf(c.Out, "  %s %s  %s\n", mark, p.dim(e.RanAt.Local().Format(stamp)), e.Command)
		if e.Error != "" {
			msg := e.Error
			if e.Status != 0 {
				msg = fmt.Sprintf("%d%s%s", e.Status, p.sep(), msg)
			}
			fmt.Fprintf(c.Out, "%s%s\n", indent, p.dim(msg))
		}
		if e.Hint != "" {
			fmt.Fprintf(c.Out, "%s%s\n", indent, p.dim(g.Hint+" "+e.Hint))
		}
	}
}

// answerLabels are the section labels of an explanation. They are styled as
// labels when a line starts with one.
var answerLabels = []string{"What happened:", "Evidence:", "Next step:", "Next steps:"}

// answerWriter prints streamed text on stdout as it arrives, holding back
// only the start of a line until it is known whether it opens with a label.
type answerWriter struct {
	c       *CmdConfig
	p       askPainter
	pending string
	midLine bool
}

func newAnswerWriter(c *CmdConfig) *answerWriter {
	return &answerWriter{c: c, p: outPainter()}
}

func (w *answerWriter) Write(text string) {
	for text != "" {
		if w.midLine {
			line, rest, nl := strings.Cut(text, "\n")
			fmt.Fprint(w.c.Out, line)
			if !nl {
				return
			}
			fmt.Fprintln(w.c.Out)
			w.midLine, text = false, rest
			continue
		}
		line, rest, nl := strings.Cut(w.pending+text, "\n")
		w.pending = ""
		if nl {
			fmt.Fprintln(w.c.Out, w.styleLine(line))
			text = rest
			continue
		}
		if mayStartWithLabel(line) {
			w.pending = line
			return
		}
		fmt.Fprint(w.c.Out, w.styleLine(line))
		w.midLine = true
		return
	}
}

// Close flushes what is held back and ends the last line.
func (w *answerWriter) Close() {
	if w.pending != "" {
		fmt.Fprint(w.c.Out, w.styleLine(w.pending))
		w.pending, w.midLine = "", true
	}
	if w.midLine {
		fmt.Fprintln(w.c.Out)
		w.midLine = false
	}
}

func (w *answerWriter) styleLine(line string) string {
	trimmed := strings.TrimLeft(line, " *#")
	for _, l := range answerLabels {
		if len(trimmed) >= len(l) && strings.EqualFold(trimmed[:len(l)], l) {
			rest := strings.TrimLeft(trimmed[len(l):], "* ")
			out := w.p.paint(ui.ColorLabel, true, trimmed[:len(l)])
			if rest != "" {
				out += " " + rest
			}
			return out
		}
	}
	return line
}

// mayStartWithLabel reports whether more text could still turn s into a line
// that opens with a label.
func mayStartWithLabel(s string) bool {
	trimmed := strings.TrimLeft(s, " *#")
	for _, l := range answerLabels {
		n := min(len(trimmed), len(l))
		if strings.EqualFold(trimmed[:n], l[:n]) {
			return true
		}
	}
	return false
}

// askLookupTimeout bounds gathering the slugs; a slow call only costs context.
const askLookupTimeout = 5 * time.Second

// gatherAskLookups lists the region, size, and image slugs available to the
// account, so the planner fills in valid values. Failures are skipped.
func gatherAskLookups(c *CmdConfig) map[string][]string {
	type result struct {
		kind  string
		slugs []string
	}
	fetch := map[string]func() ([]string, error){
		"regions": func() ([]string, error) {
			regions, err := c.Regions().List()
			var slugs []string
			for _, r := range regions {
				if r.Available {
					slugs = append(slugs, r.Slug)
				}
			}
			return slugs, err
		},
		"sizes": func() ([]string, error) {
			sizes, err := c.Sizes().List()
			var slugs []string
			for _, s := range sizes {
				if s.Available {
					slugs = append(slugs, s.Slug)
				}
			}
			return slugs, err
		},
		"images": func() ([]string, error) {
			images, err := c.Images().ListDistribution(true)
			var slugs []string
			for _, i := range images {
				if i.Slug != "" {
					slugs = append(slugs, i.Slug)
				}
			}
			return slugs, err
		},
	}

	results := make(chan result, len(fetch))
	var wg sync.WaitGroup
	for kind, f := range fetch {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if slugs, err := f(); err == nil && len(slugs) > 0 {
				results <- result{kind, slugs}
			}
		}()
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()

	select {
	case <-done:
	case <-time.After(askLookupTimeout):
	}
	lookups := map[string][]string{}
	for {
		select {
		case r := <-results:
			lookups[r.kind] = r.slugs
		default:
			if len(lookups) == 0 {
				return nil
			}
			return lookups
		}
	}
}

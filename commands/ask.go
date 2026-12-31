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
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/internal/askhistory"
)

// askCommandName is the top-level command. The `ask` alias of
// `harness-runtime prompt` is scoped to harness-runtime, so the two do not
// collide.
const askCommandName = "ask"

// askTimeout bounds one answer. The service stops streaming after 60
// seconds, so this only catches a connection that stalls.
const askTimeout = 2 * time.Minute

const (
	argAskHistory = "history"
	argAskFile    = "file"
	argAskSave    = "save"
	argAskClear   = "clear"
)

// maxAskQuestionRunes matches the service's MAX_INPUT_CHARS. A longer
// question gets a canned refusal there, so it is caught here first.
const maxAskQuestionRunes = 8000

// maxExplainOutputRunes matches the service's limit on output to explain.
// Longer output keeps its end, where the error usually is.
const maxExplainOutputRunes = 20000

// askStateMessages is what the spinner shows for each status the service
// reports before the answer starts.
var askStateMessages = map[string]string{
	"thinking":  "Thinking",
	"searching": "Searching the doctl documentation",
}

// askDisclaimer follows every answer, on stderr so JSON output stays one
// document.
const askDisclaimer = "This answer is AI-generated and may be wrong. Read it, and check every command, before you act on it."

func printAskDisclaimer(c *CmdConfig) {
	fmt.Fprintf(c.UI.ErrWriter(), "\n%s\n", errPainter(c).warning(askDisclaimer))
}

// askSendsLookups is what the planning modes send besides the question and
// the history.
const askSendsLookups = "the region, size, and image slugs available to your account"

// askPrivacyNote says what is sent with a question. extra is what the mode
// sends besides the question and the history.
func askPrivacyNote(extra string) string {
	sent := fmt.Sprintf("your account identity and your last %d doctl commands (with secrets redacted)", askhistory.Max)
	if extra != "" {
		sent = fmt.Sprintf("your account identity, your last %d doctl commands (with secrets redacted), and %s", askhistory.Max, extra)
	}
	return "Questions are sent to DigitalOcean along with " + sent + ". Do not include secrets such as API tokens or passwords. Use --history 0 to send no commands, or set DOCTL_ASK_HISTORY=off to stop recording them."
}

// Ask creates the ask command and its modes.
func Ask() *Command {
	cmd := CmdBuilder(nil, RunAsk, askCommandName+" <question>", "Ask doctl how to do something",
		`Ask a question about doctl in plain language. The answer is planned from the doctl documentation and can include doctl commands for you to run yourself; doctl never runs them.

Each question is sent on its own; nothing is kept on the service between questions. The commands you ran recently are sent as context, through the command history.

Every proposed command is checked against this doctl's commands and flags. Its risk (read-only, mutating, or destructive) comes from the doctl ask service, which classifies each step by the API operation it calls; doctl raises it when the command's name implies more.

`+askPrivacyNote(askSendsLookups),
		Writer)
	cmd.Hidden = true
	addAskHistoryFlag(cmd)
	cmd.Example = `doctl ask "how do I resize a droplet without growing the disk?"`

	explain := CmdBuilder(cmd, RunAskExplain, "explain [question]", "Explain an error message or output",
		`Explain an error message, a log, or command output that is hard to interpret. The answer says what happened, the evidence for it, and what to check next. Nothing is proposed or run.

The output to explain is read from --file, or from standard input when it is piped. Without either, doctl explains the most recent doctl command that failed, with the next step doctl suggested for it.

`+askPrivacyNote(""),
		Writer)
	addAskHistoryFlag(explain)
	AddStringFlag(explain, argAskFile, "f", "", "Read the output to explain from this file (- for standard input)")
	explain.Example = `doctl ask explain; doctl compute droplet create web --size s-99 2>&1 | doctl ask explain; doctl ask explain --file build.log "why did the deploy fail?"`

	suggest := CmdBuilder(cmd, RunAskSuggest, "suggest <goal>", "Suggest the doctl command for a goal",
		`Describe a goal, and get the doctl command for it, or a short plan of up to three commands, with arguments filled in and the reason for each. Region, size, and image values are taken from those available to your account. Nothing runs.

`+askPrivacyNote(askSendsLookups),
		Writer)
	addAskHistoryFlag(suggest)
	suggest.Example = `doctl ask suggest "a 2 GB ubuntu droplet in frankfurt"; doctl ask suggest "list my droplets tagged web" --output json`

	propose := CmdBuilder(cmd, RunAskPropose, "propose <change>", "Propose a multi-step plan for a change, with the risk of each step",
		`Describe a change, and get up to ten doctl commands that make it, with each step classified as read-only, mutating, or destructive, for you to run yourself. With --save, doctl also writes them to a script. Nothing runs.

`+askPrivacyNote(askSendsLookups),
		Writer)
	addAskHistoryFlag(propose)
	AddStringFlag(propose, argAskSave, "", "", "Write the proposed steps to this file as a shell script")
	propose.Example = `doctl ask propose "resize droplet web-1 to 4 GB with a snapshot first"; doctl ask propose "move my database to a larger size" --save plan.sh`

	inference := CmdBuilder(cmd, RunAskInference, "inference <goal>", "Plan the steps to start using serverless inference",
		`Describe what you want to do with serverless inference, and get the fixed sequence that sets it up: a workspace, a model, a model API key, and a first request. Values you name, such as the workspace or the model, are filled in and carried from step to step.

Each step is classified as read-only, mutating, or destructive, the same way doctl ask propose does, for you to run yourself. With --save, doctl also writes them to a script. Nothing runs.

`+askPrivacyNote(""),
		Writer)
	addAskHistoryFlag(inference)
	AddStringFlag(inference, argAskSave, "", "", "Write the steps to this file as a shell script")
	inference.Example = `doctl ask inference "chat with llama 3.3 70b from a new workspace called demo"; doctl ask inference "summarize text with the cheapest model" --save setup.sh`

	history := cmdBuilderWithInit(cmd, RunAskHistory, "history", "Show the doctl commands doctl ask sends as context",
		fmt.Sprintf(`Show the last %d doctl commands recorded for doctl ask, oldest first, exactly as they would be sent. Secrets are redacted before a command is recorded.

The history is signed with a key kept in your OS keychain, so commands edited, reordered, or removed outside doctl are detected. Those commands are not shown or sent, and DigitalOcean is told the history did not verify. Use --clear to delete the history and start over.`, askhistory.Max),
		Writer, false)
	AddBoolFlag(history, argAskClear, "", false, "Delete the recorded history")

	return cmd
}

func addAskHistoryFlag(cmd *Command) {
	AddIntFlag(cmd, argAskHistory, "", askhistory.Max,
		fmt.Sprintf("Number of recent doctl commands to send as context (0 to %d)", askhistory.Max))
}

// RunAsk answers one question with commands for the user to run. Nothing
// runs.
func RunAsk(c *CmdConfig) error {
	question := strings.TrimSpace(strings.Join(c.Args, " "))
	if question == "" {
		return doctl.NewMissingArgsErr(c.NS)
	}
	req, err := askRequestFor(c, question)
	if err != nil {
		return err
	}
	req.Lookups = askLookups(c)

	plan, reviewed, err := askForPlan(c, do.AskModeAsk, req, "Planning")
	if err != nil {
		return err
	}
	defer printAskDisclaimer(c)
	if plan != nil && outputFormat() == "json" {
		return writePlanJSON(c, plan, reviewed)
	}
	return nil
}

// RunAskExplain explains an error or output in prose.
func RunAskExplain(c *CmdConfig) error {
	question := strings.TrimSpace(strings.Join(c.Args, " "))
	req, err := askRequestFor(c, question)
	if err != nil {
		return err
	}

	output, err := explainOutput(c)
	if err != nil {
		return err
	}
	if output == "" && question == "" {
		last, ok := lastFailure(req.History)
		if !ok {
			return askFailure{
				msg:  "There is nothing to explain: no output was given and no recent doctl command failed.",
				next: "pipe the output to doctl ask explain, or pass --file",
			}
		}
		output = failureOutput(last)
		fmt.Fprintf(c.UI.ErrWriter(), "%s %s\n\n", askLabel(c, "Explaining:"), last.Command)
	}
	req.Output = output
	fitAskRequest(&req)

	if _, err = askStream(c, do.AskModeExplain, req, "Reading the output", true, nil); err != nil {
		return err
	}
	printAskDisclaimer(c)
	return nil
}

// failureOutput lays out a failed command for the explain mode: the command,
// its error, and what doctl suggested at the time.
func failureOutput(e do.AskHistoryEntry) string {
	var b strings.Builder
	fmt.Fprintf(&b, "$ %s\n%s", e.Command, e.Error)
	if e.Status != 0 {
		fmt.Fprintf(&b, "\nstatus: %d", e.Status)
	}
	if e.Hint != "" {
		fmt.Fprintf(&b, "\ndoctl suggested: %s", e.Hint)
	}
	return b.String()
}

// RunAskSuggest suggests the command, or a short plan, for a goal.
func RunAskSuggest(c *CmdConfig) error {
	plan, reviewed, err := askGoal(c, do.AskModeSuggest, true)
	if err != nil {
		return err
	}
	defer printAskDisclaimer(c)
	if plan == nil {
		return nil
	}
	if outputFormat() == "json" {
		return writePlanJSON(c, plan, reviewed)
	}
	return nil
}

// RunAskPropose proposes the steps for a change, with the risk of each. The
// user runs them themselves.
func RunAskPropose(c *CmdConfig) error {
	return askAndShowSteps(c, do.AskModePropose, true)
}

// RunAskInference fills in the scripted serverless inference setup. The user
// runs the steps themselves.
func RunAskInference(c *CmdConfig) error {
	return askAndShowSteps(c, do.AskModeInference, false)
}

// askAndShowSteps prints the steps a mode returns, and writes them to the
// --save script when one is given. Nothing runs and nothing is asked.
func askAndShowSteps(c *CmdConfig, mode do.AskMode, lookups bool) error {
	plan, reviewed, err := askGoal(c, mode, lookups)
	if err != nil {
		return err
	}
	defer printAskDisclaimer(c)
	if plan == nil {
		return nil
	}
	if outputFormat() == "json" {
		return writePlanJSON(c, plan, reviewed)
	}

	save, err := c.Doit.GetString(c.NS, argAskSave)
	if err != nil {
		return err
	}
	if save != "" && len(reviewed) > 0 {
		return writePlanScript(c, save, mode, reviewed)
	}
	return nil
}

// RunAskHistory shows or clears the recorded commands.
func RunAskHistory(c *CmdConfig) error {
	clear, err := c.Doit.GetBool(c.NS, argAskClear)
	if err != nil {
		return err
	}
	store := askHistory()
	if clear {
		if err := store.Clear(); err != nil {
			return err
		}
		notice("Cleared the doctl ask history.")
		return nil
	}

	h, err := store.Load()
	if err != nil {
		return fmt.Errorf("reading %s: %w", store.Path, err)
	}
	if outputFormat() == "json" {
		return writeHistoryJSON(c, h)
	}
	printHistory(c, h)
	return nil
}

// askGoal sends the goal in the args to a structured mode and reviews the
// plan that comes back. plan is nil when the answer was plain text.
func askGoal(c *CmdConfig, mode do.AskMode, lookups bool) (*do.AskPlan, []reviewedStep, error) {
	goal := strings.TrimSpace(strings.Join(c.Args, " "))
	if goal == "" {
		return nil, nil, doctl.NewMissingArgsErr(c.NS)
	}
	req, err := askRequestFor(c, goal)
	if err != nil {
		return nil, nil, err
	}
	if lookups {
		req.Lookups = askLookups(c)
	}

	return askForPlan(c, mode, req, "Planning")
}

// askRequestFor builds a request with the question and the recent history
// the --history flag allows.
func askRequestFor(c *CmdConfig, question string) (do.AskRequest, error) {
	if n := utf8.RuneCountInString(question); n > maxAskQuestionRunes {
		return do.AskRequest{}, askFailure{
			msg:  fmt.Sprintf("The question is %d characters; doctl ask takes at most %d.", n, maxAskQuestionRunes),
			next: "shorten the question, or pass long output to doctl ask explain with --file",
		}
	}
	n, err := c.Doit.GetInt(c.NS, argAskHistory)
	if err != nil {
		return do.AskRequest{}, err
	}
	if n < 0 || n > askhistory.Max {
		return do.AskRequest{}, fmt.Errorf("--%s must be between 0 and %d", argAskHistory, askhistory.Max)
	}

	req := do.AskRequest{Question: question}
	if n == 0 {
		return req, nil
	}
	h, err := askHistory().Load()
	if err != nil {
		// An unreadable history only costs context.
		return req, nil
	}
	if !h.Verified && !askHistoryWarned {
		askHistoryWarned = true
		warn("The doctl ask history was changed outside doctl. Commands that no longer verify are not sent. Run doctl ask history --clear to start over.")
	}
	req.HistoryVerified = &h.Verified
	for _, e := range askhistory.Last(h.Entries, n) {
		req.History = append(req.History, do.AskHistoryEntry{
			Command: e.Command, ExitCode: e.ExitCode, Error: e.Error, Status: e.Status, Hint: e.Hint, RanAt: e.RanAt,
		})
	}
	return req, nil
}

func lastFailure(history []do.AskHistoryEntry) (do.AskHistoryEntry, bool) {
	for i := len(history) - 1; i >= 0; i-- {
		if history[i].ExitCode != 0 {
			return history[i], true
		}
	}
	return do.AskHistoryEntry{}, false
}

// explainOutput reads the output to explain from --file, or from standard
// input when it is piped rather than a terminal.
func explainOutput(c *CmdConfig) (string, error) {
	file, err := c.Doit.GetString(c.NS, argAskFile)
	if err != nil {
		return "", err
	}

	var r io.Reader
	switch {
	case file == "-":
		r = askStdin
	case file != "":
		f, err := os.Open(file)
		if err != nil {
			return "", err
		}
		defer f.Close()
		r = f
	case askStdinPiped():
		r = askStdin
	default:
		return "", nil
	}

	b, err := io.ReadAll(io.LimitReader(r, 8<<20))
	if err != nil {
		return "", fmt.Errorf("reading the output to explain: %w", err)
	}
	out := strings.TrimSpace(string(b))
	if n := utf8.RuneCountInString(out); n > maxExplainOutputRunes {
		out = keepEnd(out, maxExplainOutputRunes)
		warn("The output is %d characters; only the last %d are sent.", n, maxExplainOutputRunes)
	}
	return out, nil
}

// askForPlan sends a structured request and returns the plan with its
// reviewed steps. The plan is printed as it streams, except with --output
// json, where nothing is printed. An answer that came back as text has
// already been printed, and plan is nil.
func askForPlan(c *CmdConfig, mode do.AskMode, req do.AskRequest, waiting string) (*do.AskPlan, []reviewedStep, error) {
	fitAskRequest(&req)
	if outputFormat() == "json" {
		plan, err := askStream(c, mode, req, waiting, false, nil)
		if err != nil || plan == nil {
			return nil, nil, err
		}
		return plan, reviewPlan(plan, mode == do.AskModeInference), nil
	}

	pp := newPlanPrinter(c, mode)
	plan, err := askStream(c, mode, req, waiting, true, pp)
	if err != nil || plan == nil {
		return nil, nil, err
	}
	if !pp.started {
		pp.plan(plan)
	}
	pp.finish()
	return plan, pp.reviewed, nil
}

// askStream sends req and reads the answer. Text is printed as it arrives
// when printText is set; with --output json it is wrapped into a plan
// instead, so stdout stays one JSON document. Streamed plan parts go to pp
// when it is set.
func askStream(c *CmdConfig, mode do.AskMode, req do.AskRequest, waiting string, printText bool, pp *planPrinter) (*do.AskPlan, error) {
	ctx, cancel := context.WithTimeout(context.Background(), askTimeout)
	defer cancel()

	spinner := c.UI.NewSpinner(waiting)
	spinner.Start()
	defer spinner.Stop()

	stream, err := c.Ask().Ask(ctx, mode, req)
	if err != nil {
		return nil, askRequestError(err)
	}
	defer stream.Close()

	var (
		answering bool
		text      strings.Builder
		plan      *do.AskPlan
		out       = newAnswerWriter(c)
	)

	for {
		ev, err := stream.Next()
		if err == io.EOF {
			out.Close()
			return nil, askFailure{msg: "The answer ended unexpectedly.", next: "try again"}
		}
		if err != nil {
			out.Close()
			if errors.Is(err, context.DeadlineExceeded) {
				return nil, askFailure{msg: "doctl ask took too long to respond.", next: "try again"}
			}
			return nil, fmt.Errorf("reading the answer: %w", err)
		}

		switch ev.Type {
		case do.AskEventStatus:
			if msg, ok := askStateMessages[ev.State]; ok && !answering {
				spinner.Message(msg)
			}
		case do.AskEventPlan:
			spinner.Stop()
			plan = ev.Plan
		case do.AskEventAnswer, do.AskEventParameter, do.AskEventStep, do.AskEventNote:
			if pp == nil {
				continue
			}
			if !answering {
				spinner.Stop()
				answering = true
			}
			switch {
			case ev.Type == do.AskEventAnswer:
				pp.answer(ev.Text)
			case ev.Type == do.AskEventNote && ev.Text != "":
				pp.note(ev.Text)
			case ev.Parameter != nil:
				pp.parameter(*ev.Parameter)
			case ev.Step != nil:
				pp.step(*ev.Step)
			}
		case do.AskEventDelta:
			if ev.Text == "" {
				continue
			}
			if !printText {
				text.WriteString(ev.Text)
				continue
			}
			if !answering {
				spinner.Stop()
				answering = true
			}
			out.Write(ev.Text)
		case do.AskEventDone:
			out.Close()
			if ev.FinishReason == "length" {
				warn("The answer was cut off because it reached the length limit. Try a narrower question.")
			}
			if plan == nil && text.Len() > 0 {
				plan = &do.AskPlan{Answer: strings.TrimSpace(text.String()), Steps: []do.AskPlanStep{}}
			}
			return plan, nil
		case do.AskEventError:
			out.Close()
			return nil, askStreamError(ev)
		}
	}
}

// These are replaced in tests.
var (
	askStdin      io.Reader = os.Stdin
	askStdinPiped           = func() bool {
		info, err := os.Stdin.Stat()
		if err != nil {
			return false
		}
		return info.Mode()&os.ModeNamedPipe != 0 || info.Mode().IsRegular()
	}
	askHistory = newAskHistoryStore
	askLookups = gatherAskLookups
	// askHistoryWarned keeps the unverified-history warning to once per run.
	askHistoryWarned bool
)

func writeHistoryJSON(c *CmdConfig, h askhistory.History) error {
	entries := h.Entries
	if entries == nil {
		entries = []askhistory.Entry{}
	}
	enc := json.NewEncoder(c.Out)
	enc.SetIndent("", "  ")
	return enc.Encode(struct {
		Verified bool               `json:"verified"`
		Entries  []askhistory.Entry `json:"entries"`
	}{h.Verified, entries})
}

// askFailure is a doctl ask error with its own suggested next step.
type askFailure struct {
	msg  string
	next string
}

func (e askFailure) Error() string    { return e.msg }
func (e askFailure) NextStep() string { return e.next }

func askRequestError(err error) error {
	var ae *do.AskError
	if !errors.As(err, &ae) {
		if errors.Is(err, context.DeadlineExceeded) {
			return askFailure{msg: "doctl ask took too long to respond.", next: "try again"}
		}
		return err
	}

	retry := "try again shortly"
	if ae.RetryAfter > 0 {
		retry = fmt.Sprintf("try again in %s", ae.RetryAfter)
	}

	switch ae.StatusCode {
	case http.StatusUnauthorized:
		return askFailure{msg: "doctl ask could not verify your access token.", next: "run doctl auth init"}
	case http.StatusForbidden:
		return askFailure{msg: "doctl ask is not available for your account yet."}
	case http.StatusNotFound:
		return askFailure{msg: "This doctl ask mode is not available yet.", next: "try doctl ask"}
	case http.StatusTooManyRequests:
		return askFailure{msg: "You have reached the limit for doctl ask questions.", next: retry}
	case http.StatusServiceUnavailable:
		return askFailure{msg: messageOr(ae.Message, "doctl ask is busy."), next: retry}
	case http.StatusGatewayTimeout:
		return askFailure{msg: messageOr(ae.Message, "doctl ask took too long to respond."), next: "try again"}
	case http.StatusBadRequest:
		return askFailure{msg: messageOr(ae.Message, "doctl ask could not read the question.")}
	case http.StatusRequestEntityTooLarge:
		return askFailure{msg: "The question and its context are too large for doctl ask.", next: "use --history 0, or explain a shorter part of the output"}
	}
	return askFailure{msg: messageOr(ae.Message, "doctl ask is unavailable right now."), next: "try again later"}
}

func askStreamError(ev do.AskEvent) error {
	msg := messageOr(ev.Message, "The answer was interrupted.")
	switch ev.Code {
	case "busy":
		return askFailure{msg: msg, next: "try again shortly"}
	case "timeout":
		return askFailure{msg: msg, next: "try a narrower question"}
	}
	return askFailure{msg: msg, next: "try again"}
}

func messageOr(msg, fallback string) string {
	if msg != "" {
		return msg
	}
	return fallback
}

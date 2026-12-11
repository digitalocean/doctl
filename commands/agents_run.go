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
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/charm/confirm"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"golang.org/x/term"
	yaml "gopkg.in/yaml.v2"
)

const agentGitHubProvider = "github"

// askConnectGitHub asks whether to start the GitHub OAuth connect flow when
// the GitHub token was asked for and the team is not connected. Tests replace this.
var askConnectGitHub = defaultAskConnectGitHub

func defaultAskConnectGitHub() (bool, error) {
	if !canPromptForEnv() {
		return false, nil
	}
	choice, err := confirm.New(
		// Keep this short: confirm prompts Truncate/WordWrap on one line with
		// "yes/no" (MARSOHS-1396).
		"GitHub is not connected. Connect now?",
		confirm.WithDefaultChoice(confirm.No),
	).Prompt()
	if err != nil {
		return false, err
	}
	return choice == confirm.Yes, nil
}

// ensureGitHubConnected runs before a --gh-repo create that asked for the
// GitHub token (--secret GITHUB_TOKEN=oauth/github), which resolves only on a
// team with GitHub connected. Already connected → continue. Otherwise offer
// `auth github` on a terminal; declining, or having no terminal, fails before
// a session is created instead of after a failed clone.
//
// Structured output never prompts, and its status lines go to stderr so stdout
// stays one JSON document.
func ensureGitHubConnected(c *CmdConfig) error {
	structured := agentStructuredOutput(c)
	var out io.Writer = c.Out
	if structured {
		out = execStderr
	}

	svc := c.HostedAgents()
	start, err := svc.StartProviderAuth(agentGitHubProvider)
	if err != nil {
		warn("could not check GitHub connection status: %v (continuing; "+githubTokenOptIn+" needs `doctl harness-runtime auth github`)", err)
		return nil
	}
	if start != nil && strings.EqualFold(start.Status, agentProviderAuthStatusSuccess) {
		fmt.Fprintf(out, "%s %s\n", colorize("✓", colSuccess), colorize("GitHub already connected", colMuted))
		return nil
	}

	connect := false
	if !structured {
		if connect, err = askConnectGitHub(); err != nil {
			return err
		}
	}
	if !connect {
		return fmt.Errorf("%s needs GitHub connected: run `doctl harness-runtime auth github`, then run the command again (a public repository needs neither)", githubTokenOptIn)
	}

	return completeProviderAuth(c, svc, agentGitHubProvider, start, false, false)
}

const (
	// defaultCodexAgentAPIModel is the model named in the OpenAI Agents
	// create-session body built for agent codex-agentapi. It has nothing to do
	// with agent codex, whose model is resolved inside the guest from that
	// guest's own inference env.
	defaultCodexAgentAPIModel = "gpt-5.6-sol"
	defaultRunWait            = 5 * time.Minute

	claudeCodeAgentName = "claude-code"
	codexAgentName      = "codex"
	// openHandsAgentName is the OpenHands Agent Server, run by OHR in the
	// `openhands` template (the agent is an always-on server there, not a CLI
	// spawned per run). Same agent Agent Canvas creates sessions with.
	openHandsAgentName = "openhands"
	// hermesAgentName is the Hermes gateway, run by OHR in the `coding-hermes`
	// template. Like OpenHands the agent is an always-on server rather than a
	// CLI spawned per run, and the gateway is reached over `port-forward` as
	// well as over OHR.
	hermesAgentName = "hermes"
	// minimaxCodeAgentName is MiniMax Code (`mcode`), a CLI spawned per run by
	// OHR's ACP adapter in the coding-minimax-code template. Same shape as
	// claude-code: the user's own vendor key, no server-minted credential.
	minimaxCodeAgentName = "minimax-code"
	anthropicAPIKeyEnv   = "ANTHROPIC_API_KEY"
	minimaxAPIKeyEnv     = "MINIMAX_API_KEY"
)

// sessionReadyReadRetries is how many failed session reads in a row a wait
// for READY rides out before giving up.
const sessionReadyReadRetries = 2

var (
	sessionReadyPollInterval = time.Second
	runWaitTimeout           = defaultRunWait
	creationHintInterval     = 5 * time.Second
	creationClock            = time.Now
)

// harnessAgentNames maps friendly --harness values to flat-manifest agent keys.
//
// codex and codex-agentapi are two different adapters, not two spellings of
// one: codex is the Codex CLI supervised by OHR in the coding-codex template,
// where DigitalOcean runs the agent loop; codex-agentapi is OpenAI's
// sandbox-provider model, where the loop and session state live at OpenAI and
// DigitalOcean supplies only the sandbox. Collapsing them silently hands
// --harness codex users the OpenAI-managed adapter, which also differs in what
// it supports (for example it is excluded from checkpoint/fork/rollback).
//
// none (and its equal spelling sandbox) is not a harness at all — it is the
// absence of one. It is listed here only so isBareSandboxHarness can refuse it
// with a pointer to `--template sandbox`.
var harnessAgentNames = map[string]string{
	"opencode":       "opencode",
	"open-code":      "opencode",
	"claude-code":    claudeCodeAgentName,
	"claude":         claudeCodeAgentName,
	"codex":          codexAgentName,
	"codex-agentapi": openAIAgentsAdapter,
	"openai-codex":   openAIAgentsAdapter,
	"openhands":      openHandsAgentName,
	"open-hands":     openHandsAgentName,
	"hermes":         hermesAgentName,
	"minimax-code":   minimaxCodeAgentName,
	"minimax":        minimaxCodeAgentName,
	"none":           bareSandboxAgent,
	"sandbox":        bareSandboxAgent,
}

// bareSandboxAgent is the flat-manifest agent value for a sandbox with no agent
// in it: the guest runs no agent CLI and no OHR, and the caller drives it over
// exec, workspace upload/download and port-forward. Sending it input is refused
// server-side, so every doctl path that would talk to an agent has to be closed
// off ahead of the call rather than left to fail at it.
const bareSandboxAgent = "none"

// bareSandboxAgentAlt is the API's equal spelling of bareSandboxAgent. doctl
// never generates it, but a manifest that says it is a bare sandbox too.
const bareSandboxAgentAlt = "sandbox"

// hostedAgentKindSandbox is the agent kind the API writes for a new bare
// sandbox, replacing godo.HostedAgentKindNone. godo does not declare it yet.
const hostedAgentKindSandbox godo.HostedAgentKind = "AGENT_KIND_SANDBOX"

// isBareSandboxKind reports whether a session's agent kind means no agent runs
// in it. Sessions created before AGENT_KIND_SANDBOX existed keep
// AGENT_KIND_NONE, so both count.
func isBareSandboxKind(k godo.HostedAgentKind) bool {
	return k == godo.HostedAgentKindNone || k == hostedAgentKindSandbox
}

// isBareSandboxHarness reports whether a raw --harness value asks for a sandbox
// with no agent. Takes the raw flag value (not the resolved agent) so callers
// can check before resolution.
func isBareSandboxHarness(harness string) bool {
	return harnessAgentNames[strings.ToLower(strings.TrimSpace(harness))] == bareSandboxAgent
}

// agentlessPlatformTemplates are the platform templates that ship no agent
// runtime. Pairing one with a managed --harness produces a session whose
// recorded agent kind is a lie: the kind drives billing attribution and every
// per-kind analytic, while the guest has no agent to drive — the shape an
// internal workaround used before `--template sandbox` existed, and the reason
// it has to stop being expressible now that it does.
//
// Only platform names are listed, and only the ones known to be agentless. A
// team's own template is built on some base and doctl cannot tell which without
// a round trip, so a custom name is passed through and left to the server.
var agentlessPlatformTemplates = map[string]bool{
	"coding-base": true,
}

// isAgentlessTemplate reports whether a --template value names a platform
// template with no agent in it.
func isAgentlessTemplate(template string) bool {
	return agentlessPlatformTemplates[strings.ToLower(strings.TrimSpace(template))]
}

// harnessDisplayNames maps canonical flat-manifest agent keys (the values of
// harnessAgentNames) to their proper display name, matching the casing used
// by prettyAgentKind (e.g. "opencode" -> "OpenCode").
var harnessDisplayNames = map[string]string{
	"opencode":           "OpenCode",
	claudeCodeAgentName:  "Claude Code",
	codexAgentName:       "Codex CLI",
	openAIAgentsAdapter:  "Codex",
	openHandsAgentName:   "OpenHands",
	hermesAgentName:      "Hermes",
	minimaxCodeAgentName: "MiniMax Code",
	bareSandboxAgent:     "Sandbox",
}

// prettyHarnessName returns the display name for a raw --harness value or
// alias (case-insensitive), matching agentKindDisplayNames' casing. Falls
// back to the trimmed input when the harness isn't recognized.
func prettyHarnessName(h string) string {
	h = strings.TrimSpace(h)
	if h == "" {
		return ""
	}
	canon, ok := harnessAgentNames[strings.ToLower(h)]
	if !ok {
		canon = strings.ToLower(h)
	}
	if name, ok := harnessDisplayNames[canon]; ok {
		return name
	}
	return h
}

// RunAgentsLaunch gets the caller looking at a session, whichever way that
// takes. Given creation flags or a manifest it creates one and attaches; given
// the name or ID of a session that already exists it attaches to that,
// resuming it first if it is paused.
//
// The two modes are one command because they are one intent — "put me in a
// session" — and splitting them is what made `run` and `attach` read as
// near-synonyms. `create` is the command for the other intent, "make a session
// and leave it alone".
func RunAgentsLaunch(c *CmdConfig) error {
	if err := rejectCreateOnlyLaunchFlags(c); err != nil {
		return err
	}

	stylingEnabled = detectStyling()

	ref := ""
	if len(c.Args) == 1 {
		ref = strings.TrimSpace(c.Args[0])
	}

	// Disambiguation, documented in agentsLaunchHelpMD: a positional argument
	// naming a readable file is a manifest; anything else is a session ref.
	// Creation flags settle it before we ever look at the filesystem.
	if !agentCreationFlagSet(c) && ref != "" && !isReadableFile(ref) {
		return launchExistingSession(c, ref)
	}
	return launchNewSession(c)
}

// launchNewSession is `launch`'s create-then-attach mode: byte-for-byte the
// same creation path as `create`, ending in the chat instead of a ready card.
func launchNewSession(c *CmdConfig) error {
	if !isInteractiveTerminal() {
		return fmt.Errorf("`%s launch` ends in an interactive chat, which needs a terminal; use `%s create` to create a session without attaching", agentCLI, agentCLI)
	}

	src, err := resolveAgentCreationSource(c)
	if err != nil {
		return err
	}
	// A bare sandbox has nothing to chat with, so `launch` has no ending. Refuse
	// before creating anything: creating the session and then failing to attach
	// would leave a live, billable sandbox behind on a command that reported an
	// error. `create` is the same creation path and prints the commands that do
	// drive it.
	if src.bareSandbox() {
		return fmt.Errorf("`%s launch` ends in an interactive chat with the agent, and this session runs none; use `%s create` and then drive it with `%s exec`, `%s upload`, `%s download` or `%s port-forward`",
			agentCLI, agentCLI, agentCLI, agentCLI, agentCLI, agentCLI)
	}

	maybePrintAgentPublicPreviewTermsNotice(c)
	prog := newCreationProgress(c.Out)
	defer prog.stop()
	prog.header("Launching agent session")

	sess, err := createAgentSession(c, src, prog)
	if err != nil {
		return err
	}
	if sess == nil {
		return errors.New("session create returned no session")
	}
	sess, _, err = finishSessionStart(c, sess, src, prog)
	if err != nil {
		return err
	}

	// One-shot create-then-attach persists an Agent Config; say so before
	// the TUI takes over, matching the ready-card notice on `create`.
	if src.configID == "" && sess.HostedAgentSession != nil && strings.TrimSpace(sess.ConfigID) != "" {
		printAutoCreatedConfigNotice(c.Out)
	}

	printCodexProxyTip(c, sess, src.harness)
	return runAgentsAttachSession(c, sess.SessionID)
}

// launchExistingSession is `launch`'s attach-only mode. A paused session is
// resumed on the way in, since "show me this session" and "it happens to be
// asleep" should not be two commands the user has to sequence themselves.
func launchExistingSession(c *CmdConfig, ref string) error {
	if err := rejectCreationFlagsForExistingSession(c); err != nil {
		return err
	}
	if err := rejectBoolFlagValueAsArg(c, doctl.ArgAgentResumeOnTopoff); err != nil {
		return err
	}

	svc := agentSessions(c)
	sessionID, err := resolveSessionRef(svc, ref)
	if err != nil {
		return launchUnresolvableRefErr(ref, err)
	}
	warnBoundReuseSession(c, sessionID)

	sess, err := svc.GetSession(sessionID)
	if err != nil {
		return beautifyAgentError(err)
	}
	// Patch after the fetch and before any resume: the API rejects a terminal
	// session with a 409, and attachToSession explains that far better, while a
	// session about to wake should already carry the consent when it does.
	if sess, err = applyLaunchSessionUpdates(c, sess); err != nil {
		return err
	}
	// A destroyed or failed session is not asleep, it is gone; attachToSession
	// reports that rather than this trying to resume it.
	if sess.Status == godo.HostedAgentSessionStatusPaused {
		fmt.Fprintf(c.Out, "%s\n", colorize(fmt.Sprintf("Session %s is paused — resuming…", displaySessionRef(sess)), colMuted))
		prog := newStageProgress(c.Out)
		defer prog.stop()
		if _, err := wakeSessionWithProgress(context.Background(), svc, sessionID, prog); err != nil {
			return beautifyAgentErrorFor(c, err)
		}
		// Re-read: the session we hold says "paused", which would banner and
		// stream as though the resume had not happened.
		return runAgentsAttachSession(c, sessionID)
	}

	return attachToSession(c, sess)
}

// applyLaunchSessionUpdates patches session settings named on a `launch
// <session>` invocation before the chat opens, so enrolling a session and
// looking at it stay a single command. Sessions in a terminal state are left
// alone: the API would answer 409, and attachToSession reports the real problem.
// Returns the session to carry forward, updated when a patch was sent.
func applyLaunchSessionUpdates(c *CmdConfig, sess *do.HostedAgentSession) (*do.HostedAgentSession, error) {
	if !c.Doit.IsSet(doctl.ArgAgentResumeOnTopoff) || isTerminalSessionStatus(sess.Status) {
		return sess, nil
	}
	resumeOnTopoff, err := c.Doit.GetBool(c.NS, doctl.ArgAgentResumeOnTopoff)
	if err != nil {
		return nil, err
	}
	updated, err := c.HostedAgents().UpdateSession(sess.SessionID, &godo.HostedAgentSessionUpdateRequest{
		ResumeOnTopoff: &resumeOnTopoff,
	})
	if err != nil {
		return nil, beautifyAgentError(err)
	}
	if resumeOnTopoff {
		printAgentSuccess(c.Out, "Session will resume automatically after a balance top-off")
	} else {
		printAgentSuccess(c.Out, "Session will no longer resume automatically after a balance top-off")
	}
	if updated != nil && updated.HostedAgentSession != nil {
		return updated, nil
	}
	return sess, nil
}

// launchUnresolvableRefErr explains both readings of a ref that matched
// neither a session nor a file, because from the user's side the failure is
// ambiguous: they may have fat-fingered a session name or a path.
func launchUnresolvableRefErr(ref string, cause error) error {
	if !agentRefNotFound(cause) {
		return cause
	}
	return fmt.Errorf(`%q isn't an existing session, and no readable file exists at that path either.
  %s launch %s    (if this is a session name)
  %s create --harness ...    (to start a new one)`, ref, agentCLI, ref, agentCLI)
}

// agentRefNotFound reports whether resolveSessionRef failed because nothing
// goes by that name, as opposed to an API or ambiguity error worth surfacing.
func agentRefNotFound(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no agent session goes by the name")
}

// agentCreationFlagSet reports whether the user named a creation source
// explicitly, which decides Mode A without consulting the filesystem.
func agentCreationFlagSet(c *CmdConfig) bool {
	return c.Doit.IsSet(doctl.ArgAgentHarness) ||
		c.Doit.IsSet(doctl.ArgAgentSpec) ||
		c.Doit.IsSet(doctl.ArgAgentFromConfig)
}

// isReadableFile reports whether path names a regular file doctl can open.
// This is the whole disambiguation rule for `launch`'s positional argument.
func isReadableFile(path string) bool {
	if path == "-" {
		return true
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	f.Close()
	return true
}

// rejectCreateOnlyLaunchFlags turns `launch --dry-run` / `--on-hitl` into a
// pointer at `create`, which is where those flags mean something.
func rejectCreateOnlyLaunchFlags(c *CmdConfig) error {
	for _, flag := range []string{doctl.ArgAgentDryRun, doctl.ArgAgentOnHITL} {
		if c.Doit.IsSet(flag) {
			return fmt.Errorf("--%s only applies when creating a session without attaching; use `%s create --%s`", flag, agentCLI, flag)
		}
	}
	if Output == "json" {
		return fmt.Errorf("`%s launch` opens an interactive chat and has no JSON form; use `%s create -o json`", agentCLI, agentCLI)
	}
	return nil
}

// rejectCreationFlagsForExistingSession guards Mode B: the session already
// exists, so a flag describing how to build one was either a typo or a
// misunderstanding, and silently ignoring it would hide that.
// The list has to cover every flag addAgentCreationFlags registers except the
// three creation sources — which agentCreationFlagSet routes to create mode
// instead — and --resume-on-topoff, which applyLaunchSessionUpdates applies to
// an existing session on purpose. --template and --permission were missing,
// so `launch <session> --template sandbox` attached and dropped the flag.
func rejectCreationFlagsForExistingSession(c *CmdConfig) error {
	for _, flag := range []string{
		doctl.ArgAgentSecret,
		doctl.ArgAgentName,
		doctl.ArgAgentRepo,
		doctl.ArgAgentTriggerPrompt,
		doctl.ArgAgentWaitTimeout,
		doctl.ArgAgentTemplate,
		doctl.ArgAgentPermission,
		doctl.ArgAgentWorkspace,
		doctl.ArgInferenceModel,
		doctl.ArgAgentStrict,
		doctl.ArgAgentAllowUnknownFields,
	} {
		if flag == doctl.ArgAgentWorkspace && c.Doit.IsSet(flag) {
			return fmt.Errorf("--%s only applies when creating a new session from a saved config: `%s create --%s <config> --%s <workspace-id>`",
				flag, agentCLI, doctl.ArgAgentFromConfig, doctl.ArgAgentWorkspace)
		}
		if c.Doit.IsSet(flag) {
			return fmt.Errorf("--%s only applies when creating a new session; did you mean `%s create --%s`?", flag, agentCLI, flag)
		}
	}
	return nil
}

func displaySessionRef(sess *do.HostedAgentSession) string {
	if sess != nil && strings.TrimSpace(sess.Name) != "" {
		return sess.Name
	}
	if sess != nil && strings.TrimSpace(sess.SessionID) != "" {
		return sess.SessionID
	}
	return "<session>"
}

func resolveHarnessAgent(harness string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(harness))
	if key == "" {
		return "", fmt.Errorf("--%s is required when --%s is not set", doctl.ArgAgentHarness, doctl.ArgAgentSpec)
	}
	agent, ok := harnessAgentNames[key]
	if !ok {
		// `none` is in harnessAgentNames but deliberately absent here: the
		// --template implication sets it internally, while a user who types it
		// is refused by resolveAgentCreationSource. Listing it would send them
		// to a value that answers with a second error.
		return "", fmt.Errorf("unsupported --%s %q; supported values: opencode, claude-code, codex, codex-agentapi, openhands, hermes, minimax-code",
			doctl.ArgAgentHarness, harness)
	}
	return agent, nil
}

type harnessManifest struct {
	Name        string              `yaml:"name,omitempty"`
	Harness     string              `yaml:"harness"`
	Template    string              `yaml:"template,omitempty"`
	Repos       []string            `yaml:"repos,omitempty"`
	Config      map[string]any      `yaml:"config,omitempty"`
	Env         map[string]string   `yaml:"env,omitempty"`
	Secrets     map[string]string   `yaml:"secrets,omitempty"`
	Permissions *harnessPermissions `yaml:"permissions,omitempty"`
	// KeepWarm is only ever written as false, and only for openhands: that
	// adapter's server-side default is keep_warm, which bills until the
	// session is destroyed and makes harness-api refuse every pause. Agent
	// Canvas writes the same field for the same reason.
	KeepWarm *bool `yaml:"keep_warm,omitempty"`
}

// harnessPermissions is the subset of the manifest permissions block --harness
// writes. Rules, filesystem and network scoping exist in the schema but belong
// to a hand-written manifest; the flag only sets the blanket default.
type harnessPermissions struct {
	Default string `yaml:"default"`
}

// harnessManifestOpts is everything --harness needs to synthesize a manifest.
// A struct rather than positional parameters because permission and inference
// are independent of each other and of the original four.
type harnessManifestOpts struct {
	harness    string
	repo       string
	prompt     string
	name       string
	permission string
	template   string
	// model is the DigitalOcean Inference model id written as the manifest's
	// env HARNESS_INFERENCE_MODEL. Empty leaves the key out, except for
	// openhands and hermes, which get defaultOpenHandsModel and
	// defaultHermesModel.
	model string
	// secrets holds the values from the secret flags, keyed by name. Only
	// presence is read, to tell whether a vendor key was supplied.
	secrets map[string]string
}

// vendorKeyPassed reports whether --secret supplied the Anthropic or OpenAI
// key. Either one means the user is bringing a vendor key, so the session is
// not on DigitalOcean Inference.
func vendorKeyPassed(secrets map[string]string) bool {
	for _, name := range []string{anthropicAPIKeyEnv, openAIAPIKeyEnv} {
		if strings.TrimSpace(secrets[name]) != "" {
			return true
		}
	}
	return false
}

// usesDOInferenceForModel reports whether --model on claude-code or codex
// selects DigitalOcean Inference: a non-empty model and no Anthropic or OpenAI
// key passed with --secret. A key exported in the shell does not count. A
// vendor key in the session would win over the DigitalOcean key and send the
// model name to the vendor.
func usesDOInferenceForModel(o harnessManifestOpts) bool {
	return strings.TrimSpace(o.model) != "" && !vendorKeyPassed(o.secrets)
}

// defaultOpenHandsModel is the DigitalOcean Inference model an openhands
// session runs on when --model is not given. It has to be a DO catalogue id:
// the adapter's own fallback is the agent-server's `gpt-5.5`, which the DO
// gateway does not serve, so a session created without a model answered its
// first turn with "model not found" (seen on the first preview smoke). The
// other harnesses read the user's own vendor key and need no default here.
const defaultOpenHandsModel = "openai-gpt-5.5"

// defaultHermesModel is the DigitalOcean Inference model a hermes session runs
// on when --model is not given. Hermes has no fallback model of its own: the
// gateway's render-config.sh renders an empty model into config.yaml and warns
// that the first turn will fail, so the flag has to name one. Kept separate
// from defaultOpenHandsModel rather than shared, because the two are
// independent product choices and either may move without the other.
const defaultHermesModel = "openai-gpt-5.5"

// harnessInferenceModelEnv is the guest env var the harness inference driver
// reads the model id from; one of the two HARNESS_INFERENCE_* keys harness-api
// still lets a manifest set.
const harnessInferenceModelEnv = "HARNESS_INFERENCE_MODEL"

// harnessInferenceAPIKeyEnv is the guest secret the DO Inference path delivers
// as. manage_model_access_key asks harness-api to mint it when the manifest
// names a harness model but supplies no inference or vendor API key.
const harnessInferenceAPIKeyEnv = "HARNESS_INFERENCE_API_KEY"

// needsManagedModelAccessKey reports whether create should ask harness-api to
// mint a DigitalOcean Inference key (manage_model_access_key). True only when
// the resolved manifest sets HARNESS_INFERENCE_MODEL and supplies no non-empty
// HARNESS_INFERENCE_API_KEY, OPENAI_API_KEY, or ANTHROPIC_API_KEY (env or
// secrets). Empty slots and ${VAR} placeholders do not count as provided.
func needsManagedModelAccessKey(manifest []byte) bool {
	var doc map[string]any
	if err := yaml.Unmarshal(manifest, &doc); err != nil || doc == nil {
		return false
	}
	_, legacy := doc["apiVersion"]
	env, _, _, _ := extractManifestEnvAndSecrets(doc, legacy)
	if strings.TrimSpace(env[harnessInferenceModelEnv]) == "" {
		return false
	}
	if hasProvidedCredential(manifest, env, harnessInferenceAPIKeyEnv) {
		return false
	}
	if hasProvidedCredential(manifest, env, openAIAPIKeyEnv) {
		return false
	}
	if hasProvidedCredential(manifest, env, anthropicAPIKeyEnv) {
		return false
	}
	return true
}

func hasProvidedCredential(manifest []byte, env map[string]string, name string) bool {
	if v := strings.TrimSpace(env[name]); v != "" && v != redactedSecretValue && !isEnvPlaceholder(v) {
		return true
	}
	if v := strings.TrimSpace(resolvedManifestSecretValues(manifest)[name]); v != "" {
		return true
	}
	return false
}

func buildHarnessManifest(o harnessManifestOpts) ([]byte, error) {
	agent, err := resolveHarnessAgent(o.harness)
	if err != nil {
		return nil, err
	}

	doc := harnessManifest{Harness: agent}
	if ref, err := normalizeHarnessRepoRef(o.repo); err != nil {
		return nil, err
	} else if ref != "" {
		doc.Repos = []string{ref}
	}
	if o.name != "" {
		doc.Name = o.name
	}
	// Written verbatim, unvalidated beyond the agentless check in
	// resolveAgentCreationSource. The name resolves server-side against the
	// team's own templates before the platform catalogue, so doctl cannot know
	// the valid set without a round trip — and a client-side allow-list would
	// reject a template the customer built ten seconds ago.
	if tmpl := strings.TrimSpace(o.template); tmpl != "" {
		doc.Template = tmpl
	}
	if perm := strings.TrimSpace(o.permission); perm != "" {
		doc.Permissions = &harnessPermissions{Default: perm}
	}

	prompt := o.prompt

	switch {
	case isOpenAISandboxAdapter(agent):
		doc.Env = map[string]string{
			"CODEX_ENVIRONMENT_ID": "${ENV_ID}",
			"CODEX_REMOTE_URL":     "${REMOTE_URL}",
		}
		// The adapter reads CODEX_API_KEY. When --secret OPENAI_API_KEY is
		// passed, fill that slot directly so we never write
		// CODEX_API_KEY: ${OPENAI_API_KEY} after OPENAI_API_KEY is also a
		// declared slot (refused by the secret-slot rule).
		if v := strings.TrimSpace(o.secrets[openAIAPIKeyEnv]); v != "" {
			doc.Secrets = map[string]string{"CODEX_API_KEY": v}
		} else {
			doc.Secrets = map[string]string{"CODEX_API_KEY": "${" + openAIAPIKeyEnv + "}"}
		}
		doc.Config = defaultCodexAgentAPIConfig(prompt)
	case agent == codexAgentName:
		// The Codex CLI in the coding-codex template resolves its credentials
		// from the guest env (brightstaff runs with `credentials: backend:
		// env`, and the adapter regenerates .codex/auth.json per run from it).
		// OPENAI_API_KEY is the slot that set takes first, so this asks for the
		// same thing claude-code asks for with its own key. A manifest may use
		// the HARNESS_INFERENCE_* set instead, but --harness writes the common
		// case rather than every case.
		//
		// No config block and no CODEX_* env: those belong to codex-agentapi
		// above, where OpenAI runs the loop. The prompt is not embedded here
		// either; it is sent post-ready by sendInitialPrompt, as for opencode
		// and claude-code.
		//
		// With --model and no vendor key passed via --secret, the slot is
		// left out so the session runs on DigitalOcean Inference (see
		// usesDOInferenceForModel).
		if !usesDOInferenceForModel(o) {
			doc.Secrets = map[string]string{
				"OPENAI_API_KEY": "${" + openAIAPIKeyEnv + "}",
			}
		}
	case agent == claudeCodeAgentName:
		// Claude Code needs its own inference key just like Codex needs
		// OPENAI_API_KEY. Referencing it here (rather than baking in a
		// literal) routes through expandManifestEnvCollect/ensureEnvVar so a
		// missing key is prompted for on a TTY.
		//
		// With --model and no vendor key passed via --secret, the slot
		// is left out so the session runs on DigitalOcean Inference (see
		// usesDOInferenceForModel).
		if !usesDOInferenceForModel(o) {
			doc.Secrets = map[string]string{
				"ANTHROPIC_API_KEY": "${" + anthropicAPIKeyEnv + "}",
			}
		}
	case agent == minimaxCodeAgentName:
		// Same as claude-code with MiniMax's key: mcode dials MiniMax's own
		// endpoint under a native MINIMAX_API_KEY and has a default model of
		// its own, so nothing else goes in the manifest. Like claude-code,
		// the slot is always written, so --harness is the vendor-key path
		// only: a session on DigitalOcean Inference (HARNESS_INFERENCE_API_KEY
		// and HARNESS_INFERENCE_MODEL, no MiniMax key) needs a hand-written
		// manifest. No template pin: harness-api resolves the kind to
		// coding-minimax-code itself.
		doc.Secrets = map[string]string{
			minimaxAPIKeyEnv: "${" + minimaxAPIKeyEnv + "}",
		}
	case agent == openHandsAgentName:
		// No key slot: OpenHands runs on DigitalOcean Inference. Setting
		// HARNESS_INFERENCE_MODEL below (with no vendor/harness API key)
		// makes needsManagedModelAccessKey ask harness-api to mint
		// HARNESS_INFERENCE_API_KEY. A user who wants their own key passes
		// --secret HARNESS_INFERENCE_API_KEY=..., which skips that opt-in.
		// Pin the template the agent lives in unless the user named one, and
		// opt out of keep_warm (see harnessManifest.KeepWarm).
		if doc.Template == "" {
			doc.Template = openHandsAgentName
		}
		keepWarm := false
		doc.KeepWarm = &keepWarm
		if strings.TrimSpace(o.model) == "" {
			o.model = defaultOpenHandsModel
		}
	case agent == hermesAgentName:
		// Same shape as openhands: no key slot; HARNESS_INFERENCE_MODEL below
		// triggers manage_model_access_key unless the user brings
		// HARNESS_INFERENCE_API_KEY or OPENAI_API_KEY (--secret). Hermes
		// prefers OPENAI_* when present (render-config.sh). The model is
		// written because hermes has none of its own (see defaultHermesModel).
		//
		// No template pin and no keep_warm, unlike openhands. templateForAgentKind
		// already resolves the kind to coding-hermes, and no flipper gates the
		// template per team; keep_warm defaults to true server-side for hermes
		// on purpose, because the gateway is driven over a port-forward tunnel
		// that idle-pause's activity tracking cannot see.
		if strings.TrimSpace(o.model) == "" {
			o.model = defaultHermesModel
		}
	}

	if model := strings.TrimSpace(o.model); model != "" {
		if doc.Env == nil {
			doc.Env = map[string]string{}
		}
		doc.Env[harnessInferenceModelEnv] = model
	}

	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("building harness manifest: %w", err)
	}
	return out, nil
}

// normalizeHarnessRepoRef maps --gh-repo input onto the flat agentspec repos[]
// entry as a GitHub OWNER/REPO reference (e.g. katanemo/plano).
func normalizeHarnessRepoRef(repo string) (string, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return "", nil
	}

	repo = strings.TrimSuffix(repo, "/")
	repo = strings.TrimSuffix(repo, ".git")

	if strings.HasPrefix(repo, "git@github.com:") {
		ref := strings.TrimPrefix(repo, "git@github.com:")
		return validateGitHubOwnerRepo(ref)
	}

	if strings.Contains(repo, "://") {
		u, err := url.Parse(repo)
		if err != nil {
			return "", fmt.Errorf("invalid --%s %q: %w", doctl.ArgAgentRepo, repo, err)
		}
		switch strings.ToLower(u.Host) {
		case "github.com", "www.github.com":
			return validateGitHubOwnerRepo(strings.Trim(u.Path, "/"))
		default:
			return "", fmt.Errorf("invalid --%s %q: only GitHub repositories are supported (use https://github.com/owner/repo or owner/repo)", doctl.ArgAgentRepo, repo)
		}
	}

	return validateGitHubOwnerRepo(repo)
}

var (
	// Underscores occur in managed-enterprise account names (user_short).
	githubOwnerRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)
	githubRepoRE  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func validateGitHubOwnerRepo(ref string) (string, error) {
	ref = strings.Trim(ref, "/")
	if ref == "" {
		return "", fmt.Errorf("invalid --%s: missing GitHub owner/repo", doctl.ArgAgentRepo)
	}
	if strings.Count(ref, "/") != 1 {
		return "", fmt.Errorf("invalid --%s %q: use https://github.com/owner/repo or owner/repo", doctl.ArgAgentRepo, ref)
	}
	owner, name, _ := strings.Cut(ref, "/")
	// The name becomes part of a clone URL and a directory inside the sandbox,
	// so only GitHub's own name characters get through.
	if !githubOwnerRE.MatchString(owner) || !githubRepoRE.MatchString(name) || name == "." || name == ".." {
		return "", fmt.Errorf("invalid --%s %q: the owner may use letters, digits, hyphens and underscores, and the repository letters, digits, '.', '_' and '-'", doctl.ArgAgentRepo, ref)
	}
	return ref, nil
}

// defaultCodexAgentAPIConfig builds the OpenAI Agents create-session body for
// agent codex-agentapi. The prompt rides in config.input because that adapter's
// first turn starts at OpenAI, before the DigitalOcean session is attachable.
func defaultCodexAgentAPIConfig(prompt string) map[string]any {
	cfg := map[string]any{
		"agent": map[string]any{
			"model": defaultCodexAgentAPIModel,
		},
		"environment": map[string]any{
			"type":                "self_hosted",
			"workspace_directory": "/workspace",
		},
	}
	prompt = strings.TrimSpace(prompt)
	if prompt != "" {
		cfg["input"] = []any{
			map[string]any{
				"role": "user",
				"content": []any{
					map[string]any{
						"type": "input_text",
						"text": prompt,
					},
				},
			},
		}
	}
	return cfg
}

func manifestIncludesPrompt(manifest []byte, prompt string) bool {
	prompt = strings.TrimSpace(prompt)
	if prompt == "" {
		return false
	}
	return strings.Contains(string(manifest), prompt)
}

// startSessionFromRawManifest uploads a manifest and creates a hosted session.
// When prog is non-nil it prints Plano-style lifecycle steps around each phase.
// permission is the permissions.default doctl generated, or empty when the
// manifest is the caller's own; when set, the server's resolution of it is printed.
func startSessionFromRawManifest(c *CmdConfig, raw []byte, resumeOnTopoff bool, permission string, prog *creationProgress) (*do.HostedAgentSession, error) {
	if prog != nil {
		prog.step("Validating configuration…")
	}

	// Refuse a manifest the sandbox create cannot take before anything is
	// created for it, such as an OpenAI Agents session.
	if useSandboxAgentCreate(raw) {
		early, err := dropKeepWarmForCreate(raw)
		if err != nil {
			return nil, err
		}
		if _, err := sandboxCreateFromManifest(early, ""); err != nil {
			return nil, err
		}
	}

	needsOpenAI, err := manifestNeedsOpenAIPrepare(raw)
	if err != nil {
		return nil, err
	}
	if needsOpenAI && prog != nil {
		prog.wait("Creating OpenAI Agents environment…")
	}

	openaiSessionID, envOverlay, err := prepareOpenAISandboxStart(context.Background(), raw)
	if err != nil {
		return nil, err
	}
	if openaiSessionID != "" {
		raw, err = stripSpecOpenAI(raw)
		if err != nil {
			return nil, err
		}
		if prog != nil {
			prog.ok("OpenAI Agents environment ready")
		}
	}

	raw = dropEnvKeysCoveredBySecrets(raw)

	// Expansion reads the environment only, never secret slot values (VULN-5937).
	lookup := envLookupWithOverlay(withServerProvidedOverlay(nil, envOverlay))
	manifest, err := expandManifestEnvCollect(raw, manifestFromOperator, lookup)
	if err != nil {
		return nil, err
	}
	if err := checkExpandedManifest(c, manifest); err != nil {
		return nil, err
	}

	// After local validation, so a manifest that fails it never reaches the
	// server, and on the expanded bytes create sends, secret values redacted:
	// the policy does not read them, so they cross the wire once. Run
	// alongside create so it adds no latency.
	var permissionLine chan string
	permissionCtx, cancelPermissionCheck := context.WithTimeout(context.Background(), permissionCheckTimeout)
	defer cancelPermissionCheck()
	if permission != "" {
		permissionLine = make(chan string, 1)
		go func() {
			permissionLine <- appliedPermissionLine(permissionCtx, c, redactManifestSecrets(manifest), permission)
		}()
	}

	// A session that runs an agent is a sandbox created with the `agent`
	// object. Two kinds stay on the harness create: a manifest that asks the
	// harness to mint the inference key (the sandbox create body has no such
	// option, so the agent would start without one), and a bare sandbox with no
	// agent in it, which the `agent` object cannot describe.
	if useSandboxAgentCreate(manifest) {
		if permissionLine != nil {
			cancelPermissionCheck()
			<-permissionLine
		}
		return createAgentSandbox(c, manifest, openaiSessionID, resumeOnTopoff, prog)
	}

	var createOpt *godo.HostedAgentManifestCreateOptions
	if openaiSessionID != "" || resumeOnTopoff {
		createOpt = &godo.HostedAgentManifestCreateOptions{
			OpenAISessionID: openaiSessionID,
			ResumeOnTopoff:  resumeOnTopoff,
		}
	}

	if prog != nil {
		prog.wait("Creating hosted session…")
	}
	var sess *do.HostedAgentSession
	if needsManagedModelAccessKey(manifest) {
		// Manifest asks for harness-routed inference (HARNESS_INFERENCE_MODEL)
		// without bringing HARNESS_INFERENCE_API_KEY / OPENAI_API_KEY /
		// ANTHROPIC_API_KEY, so harness-api mints the DO Inference key.
		sess, err = c.HostedAgents().CreateSessionFromManifestWithManagedKey(manifest, createOpt)
	} else {
		sess, err = c.HostedAgents().CreateSessionFromManifest(manifest, createOpt)
	}
	if err != nil && permissionLine != nil {
		// No session to describe; stop the check rather than wait on it.
		cancelPermissionCheck()
		<-permissionLine
	}
	if err != nil {
		if sessionLimitErr(err) {
			msg, _, _ := agentAPIError(err)
			return nil, fmt.Errorf("%s. Free a slot by removing one: run `doctl harness-runtime list` to find a session ID, then `doctl harness-runtime remove SESSION_ID`", strings.TrimRight(msg, "."))
		}
		return nil, err
	}
	if prog != nil {
		prog.ok(fmt.Sprintf("Session created · %s", displaySessionRef(sess)))
	}
	// After the progress line settles, so it does not land mid-spinner.
	if permissionLine != nil {
		fmt.Fprintln(uiEnv().ErrWriter(), <-permissionLine)
	}
	if sess != nil && sess.HostedAgentSession != nil {
		printSessionCreateWarnings(sess.Warnings)
	}
	return sess, nil
}

// useSandboxAgentCreate reports whether the expanded manifest is created with
// POST /v2/sandboxes. See startSessionFromRawManifest for what stays on the
// harness API.
func useSandboxAgentCreate(manifest []byte) bool {
	if manifestAgentIs(manifest, bareSandboxAgent) || manifestAgentIs(manifest, bareSandboxAgentAlt) {
		return false
	}
	return !needsManagedModelAccessKey(manifest)
}

// createAgentSandbox creates the agent's sandbox (POST /v2/sandboxes with
// `agent`). The sandbox ID is the session ID, so the session is read back from
// the harness API and every later call addresses it by that ID.
func createAgentSandbox(c *CmdConfig, manifest []byte, openaiSessionID string, resumeOnTopoff bool, prog *creationProgress) (*do.HostedAgentSession, error) {
	manifest, err := dropKeepWarmForCreate(manifest)
	if err != nil {
		return nil, err
	}
	req, err := sandboxCreateFromManifest(manifest, openaiSessionID)
	if err != nil {
		return nil, err
	}
	if prog != nil {
		prog.wait("Creating sandbox with agent…")
	}
	sb, err := c.Sandboxes().Create(req)
	if err != nil {
		if sessionLimitErr(err) {
			msg, _, _ := agentAPIError(err)
			return nil, fmt.Errorf("%s. Free a slot by removing one: run `doctl harness-runtime list` to find a session ID, then `doctl harness-runtime remove SESSION_ID`", strings.TrimRight(msg, "."))
		}
		return nil, err
	}
	sess := sessionForSandbox(c, sb.ID, sb.CreatedAt)
	if resumeOnTopoff {
		// Spending consent is a session setting, not a create field, and the
		// sandbox ID is the session ID.
		on := true
		if _, err := c.HostedAgents().UpdateSession(sb.ID, &godo.HostedAgentSessionUpdateRequest{ResumeOnTopoff: &on}); err != nil {
			return nil, fmt.Errorf("session %s was created but --%s could not be set: %w", sb.ID, doctl.ArgAgentResumeOnTopoff, err)
		}
	}
	if prog != nil {
		prog.ok(fmt.Sprintf("Session created · %s", displaySessionRef(sess)))
	}
	return sess, nil
}

// dropKeepWarmForCreate removes `keep_warm: false`, which --harness openhands
// writes for the harness create. The sandbox create has no such field and no
// keep-warm behaviour to turn off. A true value is not dropped: it is left for
// the manifest check to refuse by name.
func dropKeepWarmForCreate(manifest []byte) ([]byte, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(manifest, &doc); err != nil || doc == nil {
		return manifest, nil
	}
	if v, ok := doc["keep_warm"].(bool); !ok || v {
		return manifest, nil
	}
	delete(doc, "keep_warm")
	return yaml.Marshal(doc)
}

func manifestNeedsOpenAIPrepare(raw []byte) (bool, error) {
	doc, err := parseAgentManifest(raw)
	if err != nil {
		// Let prepareOpenAISandboxStart / expand own the parse error later.
		return false, nil
	}
	return isOpenAISandboxAdapter(doc.adapter()) || hasOpenAICreateBody(doc), nil
}

// creationSpinnerInterval controls how often the live spinner frame advances
// while creationProgress.wait animates a line on a real terminal.
var creationSpinnerInterval = 120 * time.Millisecond

// creationProgress prints Plano-style lifecycle lines during session create/wait.
// On a real terminal, wait() animates a single overwritten line (spinner +
// ticking elapsed time) instead of a static "…" line, so a slow blocking call
// (e.g. the initial create-session round trip) still looks alive. Piped or
// non-TTY output (including tests) keeps the old one-line-per-call behavior.
type creationProgress struct {
	out   io.Writer
	start time.Time
	spin  *lineSpinner
	// seeThrough looks past the reporting wrapper on c.Out when deciding
	// whether out is a terminal. Only the wake stages opt in; the other
	// commands keep their line-per-call output.
	seeThrough bool
}

// newStageProgress is newCreationProgress for the wake, poll and send stages,
// which animate in place on a terminal even when out is a command's c.Out.
func newStageProgress(out io.Writer) *creationProgress {
	p := newCreationProgress(out)
	p.seeThrough = true
	return p
}

func newCreationProgress(out io.Writer) *creationProgress {
	return &creationProgress{out: out, start: creationClock()}
}

func (p *creationProgress) stopSpin() {
	if p == nil || p.spin == nil {
		return
	}
	p.spin.stopAndClear()
	p.spin = nil
}

// stop ends any in-flight spinner animation, leaving the cursor on a clean
// line. Callers should defer this right after newCreationProgress so an
// early return (error path) never leaves a half-drawn spinner line behind.
func (p *creationProgress) stop() {
	p.stopSpin()
}

func (p *creationProgress) header(msg string) {
	if p == nil {
		return
	}
	p.stopSpin()
	fmt.Fprintln(p.out, boldColor(msg, colHighlight))
}

func (p *creationProgress) step(msg string) {
	if p == nil {
		return
	}
	p.stopSpin()
	fmt.Fprintf(p.out, "%s %s\n", colorize("•", colHighlight), colorize(msg, colHighlight))
}

// wait announces a step that involves waiting on a network call. On a TTY it
// animates in place; repeated calls while already animating just relabel the
// spinner (e.g. periodic provisioning hints) instead of printing new lines.
func (p *creationProgress) wait(msg string) {
	if p == nil {
		return
	}
	if p.spin != nil {
		p.spin.setLabel(msg)
		return
	}
	termOut := p.out
	if p.seeThrough {
		termOut = underlyingWriter(termOut)
	}
	if isTerminalWriter(termOut) {
		p.spin = newLineSpinner(p.out, msg, p.start)
		return
	}
	fmt.Fprintf(p.out, "%s %s %s\n", colorize("…", colWarning), colorize(msg, colWarning), colorize(fmt.Sprintf("(%s)", p.elapsed()), colMuted))
}

func (p *creationProgress) ok(msg string) {
	if p == nil {
		return
	}
	p.stopSpin()
	fmt.Fprintf(p.out, "%s %s\n", colorize("✓", colSuccess), boldColor(msg, colSuccess))
}

func (p *creationProgress) elapsed() time.Duration {
	if p == nil {
		return 0
	}
	d := creationClock().Sub(p.start)
	if d < 0 {
		return 0
	}
	return d.Truncate(time.Second)
}

// underlyingWriter unwraps the reporting wrapper every command's c.Out is
// given, which would otherwise hide the terminal behind it.
func underlyingWriter(w io.Writer) io.Writer {
	for {
		rw, ok := w.(*reportingWriter)
		if !ok {
			return w
		}
		w = rw.out
	}
}

// isTerminalWriter reports whether w is a real terminal doctl can safely
// animate a spinner on (as opposed to a pipe, file, or in-memory buffer).
func isTerminalWriter(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	return term.IsTerminal(int(f.Fd()))
}

// lineSpinner animates a single overwritten status line
// ("\r<frame> <label> (<elapsed>)") while a blocking call is in flight.
// Only meaningful when writing to a real terminal — isTerminalWriter gates
// construction so piped/non-TTY output (including tests) never sees ANSI
// cursor codes.
type lineSpinner struct {
	out   io.Writer
	start time.Time

	mu    sync.Mutex
	label string

	stop chan struct{}
	done chan struct{}
}

func newLineSpinner(out io.Writer, label string, start time.Time) *lineSpinner {
	s := &lineSpinner{
		out:   out,
		start: start,
		label: label,
		stop:  make(chan struct{}),
		done:  make(chan struct{}),
	}
	go s.run()
	return s
}

func (s *lineSpinner) setLabel(label string) {
	s.mu.Lock()
	s.label = label
	s.mu.Unlock()
}

func (s *lineSpinner) currentLabel() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.label
}

func (s *lineSpinner) run() {
	defer close(s.done)
	ticker := time.NewTicker(creationSpinnerInterval)
	defer ticker.Stop()

	frame := 0
	s.paint(frame)
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			frame = (frame + 1) % len(spinnerFrames)
			s.paint(frame)
		}
	}
}

func (s *lineSpinner) paint(frame int) {
	elapsed := time.Since(s.start).Truncate(time.Second)
	fmt.Fprintf(s.out, "\r\x1b[K%s %s %s",
		colorize(spinnerFrames[frame], colWarning),
		colorize(s.currentLabel(), colWarning),
		colorize(fmt.Sprintf("(%s)", elapsed), colMuted))
}

// stopAndClear halts the animation goroutine and clears the spinner line so
// the next print starts fresh at column 0.
func (s *lineSpinner) stopAndClear() {
	close(s.stop)
	<-s.done
	fmt.Fprint(s.out, "\r\x1b[K")
}

// startupWords are the lines a create/wait spinner prints for whatever is
// starting. A session with `harness: none` has no agent in it, so the agent
// wording there names a process that never runs — "Starting agent runtime…" in
// particular describes a step coding-base does not have, which reads as a stall
// rather than as a stage that does not apply.
type startupWords struct {
	waiting string
	ready   string
	// hints keep a long PROVISIONING wait feeling alive.
	hints []string
}

var agentStartupWords = startupWords{
	waiting: "Waiting for agent…",
	ready:   "Agent is ready",
	hints: []string{
		"Allocating sandbox…",
		"Starting workspace…",
		"Starting agent runtime…",
		// Calls out that workspace bits may exist while the agent still starts.
		"Workspace may be up; waiting for agent…",
	},
}

var bareSandboxStartupWords = startupWords{
	waiting: "Waiting for sandbox…",
	ready:   "Sandbox is ready",
	hints: []string{
		"Allocating sandbox…",
		"Starting workspace…",
		"Waiting for sandbox…",
	},
}

// startupWordsFor reads the noun off the server's own answer rather than off
// the flags this invocation was given, so it is also right for a session doctl
// did not create — `port-forward` into someone else's bare sandbox included.
func startupWordsFor(sess *do.HostedAgentSession) startupWords {
	if sess != nil && sess.HostedAgentSession != nil &&
		isBareSandboxKind(sess.AgentKind) {
		return bareSandboxStartupWords
	}
	return agentStartupWords
}

// sessionEndedError is a wait for READY that met a terminal status instead.
type sessionEndedError struct{ status godo.HostedAgentSessionStatus }

func (e *sessionEndedError) Error() string {
	return fmt.Sprintf("session entered %s before becoming ready", humanSessionStatus(e.status))
}

// transientReadErr reports a failure a later read can fix: a transport error
// or a 5xx. A 4xx (auth, not found) answers the same way every time.
func transientReadErr(err error) bool {
	_, status, ok := agentAPIError(err)
	return !ok || status >= http.StatusInternalServerError
}

func waitForSessionReady(ctx context.Context, svc do.HostedAgentsService, sessionID string, prog *creationProgress) (*do.HostedAgentSession, error) {
	ticker := time.NewTicker(sessionReadyPollInterval)
	defer ticker.Stop()

	var (
		lastStatus   godo.HostedAgentSessionStatus
		hintIdx      int
		nextHint     time.Time
		sawBitsReady bool
		announced    bool
		out          io.Writer
	)
	if prog != nil {
		out = prog.out
		nextHint = creationClock().Add(creationHintInterval)
	}
	tick := func() error {
		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return fmt.Errorf("timed out waiting for session %s to become ready (last status: %s)", sessionID, humanSessionStatus(lastStatus))
			}
			return ctx.Err()
		case <-ticker.C:
			return nil
		}
	}

	failedReads := 0
	for {
		sess, err := svc.GetSession(sessionID)
		if err != nil {
			if failedReads >= sessionReadyReadRetries || !transientReadErr(err) {
				return nil, err
			}
			failedReads++
			if err := tick(); err != nil {
				return nil, err
			}
			continue
		}
		failedReads = 0
		words := startupWordsFor(sess)

		if prog != nil && !sawBitsReady {
			if note := bitsReadyNote(sess); note != "" {
				sawBitsReady = true
				prog.ok(note)
			}
		}

		if sess.Status != lastStatus {
			switch sess.Status {
			case godo.HostedAgentSessionStatusProvisioning:
				if prog != nil && !announced {
					prog.wait(words.waiting)
					announced = true
					hintIdx = 0
					nextHint = creationClock().Add(creationHintInterval)
				} else if out != nil && prog == nil {
					fmt.Fprintf(out, "  %s %s\n", runStatusGlyph(sess.Status), colorize(runStatusLabel(sess.Status), colMuted))
				}
			case godo.HostedAgentSessionStatusReady, godo.HostedAgentSessionStatusDetached:
				if prog != nil {
					elapsed := prog.elapsed()
					if elapsed > 0 {
						prog.ok(fmt.Sprintf("%s (%s)", words.ready, elapsed))
					} else {
						prog.ok(words.ready)
					}
				} else if out != nil {
					fmt.Fprintf(out, "  %s %s\n", runStatusGlyph(sess.Status), colorize(runStatusLabel(sess.Status), colMuted))
				}
			default:
				if prog != nil {
					prog.wait(runStatusLabel(sess.Status))
				} else if out != nil {
					fmt.Fprintf(out, "  %s %s\n", runStatusGlyph(sess.Status), colorize(runStatusLabel(sess.Status), colMuted))
				}
			}
			lastStatus = sess.Status
		} else if prog != nil &&
			sess.Status == godo.HostedAgentSessionStatusProvisioning &&
			hintIdx < len(words.hints) &&
			!creationClock().Before(nextHint) {
			hint := words.hints[hintIdx]
			if sawBitsReady {
				hint = words.waiting
			}
			prog.wait(hint)
			hintIdx++
			nextHint = creationClock().Add(creationHintInterval)
		}

		switch sess.Status {
		case godo.HostedAgentSessionStatusReady, godo.HostedAgentSessionStatusDetached:
			return sess, nil
		case godo.HostedAgentSessionStatusFailed,
			godo.HostedAgentSessionStatusDestroyed,
			godo.HostedAgentSessionStatusDestroying:
			return nil, &sessionEndedError{status: sess.Status}
		}

		if err := tick(); err != nil {
			return nil, err
		}
	}
}

// waitForSessionConfigUpdate polls the session until a live config update has
// finished: the status has left SESSION_STATUS_UPDATING and the update is no
// longer APPLYING. It returns the settled session, or an error when the update
// FAILED (naming the server's detail and whether it reverted), the session
// ended, or ctx expired.
func waitForSessionConfigUpdate(ctx context.Context, svc do.HostedAgentsService, sessionID string, prog *creationProgress) (*do.HostedAgentSession, error) {
	ticker := time.NewTicker(sessionReadyPollInterval)
	defer ticker.Stop()

	announced := false
	var last godo.HostedAgentSessionStatus
	for {
		sess, err := svc.GetSession(sessionID)
		if err != nil {
			return nil, err
		}
		last = sess.Status

		applying := sess.Status == godo.HostedAgentSessionStatusUpdating ||
			(sess.Update != nil && sess.Update.State == godo.HostedAgentSessionConfigUpdateStateApplying)
		if applying {
			if prog != nil && !announced {
				prog.wait("Applying config update…")
				announced = true
			}
		} else {
			switch sess.Status {
			case godo.HostedAgentSessionStatusFailed,
				godo.HostedAgentSessionStatusDestroyed,
				godo.HostedAgentSessionStatusDestroying:
				return nil, fmt.Errorf("session entered %s during the config update", humanSessionStatus(sess.Status))
			}
			if u := sess.Update; u != nil && u.State == godo.HostedAgentSessionConfigUpdateStateFailed {
				return nil, configUpdateFailedError(u)
			}
			return sess, nil
		}

		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, fmt.Errorf("timed out waiting for the config update of session %s (last status: %s); it may still finish, check `%s show %s`",
					sessionID, humanSessionStatus(last), agentCLI, sessionID)
			}
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// configUpdateFailedError describes a FAILED config update, carrying the
// server's detail and whether the previous config was restored.
func configUpdateFailedError(u *godo.HostedAgentSessionConfigUpdate) error {
	msg := "config update failed"
	if u.Error != "" {
		msg += " (" + string(u.Error) + ")"
	}
	if d := strings.TrimSpace(u.Detail); d != "" {
		msg += ": " + d
	}
	if u.Reverted {
		msg += ". The session was reverted to its previous config"
	}
	return errors.New(msg)
}

// configChangesSummary renders an update's changes compactly, e.g.
// "tools +jira −docs; env ~MODE". Empty when nothing is recorded.
func configChangesSummary(u *godo.HostedAgentSessionConfigUpdate) string {
	if u == nil {
		return ""
	}
	return configDiffSummary(u.Changes)
}

func configDiffSummary(ch *godo.HostedAgentSessionConfigChanges) string {
	if ch == nil {
		return ""
	}
	var parts []string
	for _, sec := range []struct {
		name string
		c    *godo.HostedAgentSessionConfigSectionChanges
	}{{"tools", ch.Tools}, {"env", ch.Env}, {"secrets", ch.Secrets}} {
		if sec.c == nil {
			continue
		}
		var items []string
		for _, k := range sec.c.Added {
			items = append(items, "+"+k)
		}
		for _, k := range sec.c.Removed {
			items = append(items, "−"+k)
		}
		for _, k := range sec.c.Changed {
			items = append(items, "~"+k)
		}
		if len(items) > 0 {
			parts = append(parts, sec.name+" "+strings.Join(items, " "))
		}
	}
	return strings.Join(parts, "; ")
}

// bitsReadyNote returns a one-shot message when the session payload shows
// environment identifiers while status is still not READY.
func bitsReadyNote(sess *do.HostedAgentSession) string {
	if sess == nil || sess.HostedAgentSession == nil {
		return ""
	}
	switch sess.Status {
	case godo.HostedAgentSessionStatusReady, godo.HostedAgentSessionStatusDetached:
		return ""
	}
	switch {
	case strings.TrimSpace(sess.OpenAIEnvironmentID) != "":
		return "Environment ready · waiting for agent"
	case strings.TrimSpace(sess.OpenAISessionID) != "":
		return "Environment ready · waiting for agent"
	default:
		return ""
	}
}

func runStatusGlyph(status godo.HostedAgentSessionStatus) string {
	switch status {
	case godo.HostedAgentSessionStatusReady, godo.HostedAgentSessionStatusDetached:
		return colorize("✓", colSuccess)
	case godo.HostedAgentSessionStatusFailed,
		godo.HostedAgentSessionStatusDestroyed,
		godo.HostedAgentSessionStatusDestroying:
		return colorize("✗", colError)
	default:
		return colorize("⟳", colMuted)
	}
}

func runStatusLabel(status godo.HostedAgentSessionStatus) string {
	switch status {
	case godo.HostedAgentSessionStatusProvisioning:
		return "Waiting for agent…"
	case godo.HostedAgentSessionStatusReady:
		return "Agent ready"
	case godo.HostedAgentSessionStatusDetached:
		return "Agent ready (detached)"
	case godo.HostedAgentSessionStatusPaused:
		return "Agent paused"
	case godo.HostedAgentSessionStatusUpdating:
		return "Applying config update…"
	default:
		return humanSessionStatus(status)
	}
}

type creationTimings struct {
	Create time.Duration
	Ready  time.Duration
	Clone  time.Duration
	Prompt time.Duration
}

func (t creationTimings) total() time.Duration {
	return t.Create + t.Ready + t.Clone + t.Prompt
}

func (t creationTimings) visible() bool {
	return t.Create >= time.Second || t.Ready >= time.Second || t.Clone >= time.Second || t.Prompt >= time.Second
}

type runReadySummary struct {
	Session *do.HostedAgentSession
	Harness string
	Repo    string
	Prompt  string
	Timings creationTimings
	// AutoCreatedConfig is true when create/launch from a manifest or
	// --harness also persisted an Agent Config for later reuse. False when
	// the session was created from an existing --from-config.
	AutoCreatedConfig bool
}

// autoCreatedConfigNotice explains the durable Agent Config that one-shot
// create/launch persists alongside the session — the Cloud UI "Agent".
const autoCreatedConfigNotice = "An Agent Config was created for this session and can be reused later for new sessions."

// printAutoCreatedConfigNotice tells the user a durable Agent Config was
// persisted with the session (one-shot create/launch path only).
func printAutoCreatedConfigNotice(w io.Writer) {
	fmt.Fprintln(w, colorize(autoCreatedConfigNotice, colMuted))
}

// printRunReadySummary renders a compact session card after create/wait
// succeeds. The lifecycle line already printed "✓ Agent is ready", so
// the card focuses on identity and next steps without repeating that headline.
func printRunReadySummary(w io.Writer, sum runReadySummary) {
	ref := displaySessionRef(sum.Session)
	agent := prettyAgentKind(sum.Session.AgentKind)
	if agent == "agent" && strings.TrimSpace(sum.Harness) != "" {
		agent = prettyHarnessName(sum.Harness)
	}

	var body strings.Builder
	body.WriteString(cardRow("Session", ref))
	if Verbose && sum.Session != nil && sum.Session.SessionID != "" && sum.Session.SessionID != ref {
		body.WriteString(cardRow("ID", colorize(sum.Session.SessionID, colMuted)))
	}
	body.WriteString(cardRow("Agent", agent))
	if sum.Session != nil && sum.Session.HostedAgentSession != nil {
		if cfg := strings.TrimSpace(sum.Session.ConfigID); cfg != "" {
			body.WriteString(cardRow("Config", colorize(cfg, colMuted)))
		}
	}
	if sum.Repo != "" {
		_, dest := repoClonePaths(sum.Repo)
		body.WriteString(cardRow("Repo", sum.Repo+" → "+dest))
	}
	if prompt := strings.TrimSpace(sum.Prompt); prompt != "" {
		if len(prompt) > 72 {
			prompt = prompt[:69] + "…"
		}
		body.WriteString(cardRow("Prompt", colorize("\""+prompt+"\"", colMuted)))
	}
	if sum.AutoCreatedConfig {
		fmt.Fprintln(&body)
		fmt.Fprintln(&body, colorize(autoCreatedConfigNotice, colMuted))
	}
	if sum.Timings.visible() {
		fmt.Fprintln(&body)
		fmt.Fprintln(&body, colorize("Timing", colMuted))
		body.WriteString(cardRow("create", formatPhaseDuration(sum.Timings.Create)))
		body.WriteString(cardRow("ready", formatPhaseDuration(sum.Timings.Ready)))
		if sum.Timings.Clone > 0 {
			body.WriteString(cardRow("clone", formatPhaseDuration(sum.Timings.Clone)))
		}
		if sum.Timings.Prompt > 0 || strings.TrimSpace(sum.Prompt) != "" {
			body.WriteString(cardRow("prompt", formatPhaseDuration(sum.Timings.Prompt)))
		}
		body.WriteString(cardRow("total", formatPhaseDuration(sum.Timings.total())))
	}

	fmt.Fprintln(&body)
	fmt.Fprintln(&body, colorize("Next step", colMuted))
	// A bare sandbox has no chat to launch into, so the card has to carry the
	// commands that do drive it — this card is the only place a bare-sandbox
	// user is told what to do next.
	if sum.Session != nil && sum.Session.HostedAgentSession != nil && isBareSandboxKind(sum.Session.AgentKind) {
		body.WriteString(cardRow("exec", agentCLI+" exec "+ref+" -- <command>"))
		body.WriteString(cardRow("upload", agentCLI+" upload "+ref+" --local-file <path> --workspace-path <path>"))
		body.WriteString(cardRow("download", agentCLI+" download "+ref+" --workspace-path <path> --save-to <path>"))
		body.WriteString(cardRow("port-forward", agentCLI+" port-forward "+ref+" <port>"))
	} else {
		body.WriteString(cardRow("launch", agentCLI+" launch "+ref))
	}
	if sum.AutoCreatedConfig && sum.Session != nil && sum.Session.HostedAgentSession != nil {
		if cfg := strings.TrimSpace(sum.Session.ConfigID); cfg != "" {
			body.WriteString(cardRow("reuse", agentCLI+" create --from-config "+cfg+" --name <session>"))
		}
	}
	if isCodexReadyAgent(sum) {
		body.WriteString(cardRow("proxy", agentCLI+" start-proxy --type codex --session "+ref+" --port 1144"))
	}

	renderAgentCard(w, body.String())
}

func formatPhaseDuration(d time.Duration) string {
	if d < time.Second {
		return "<1s"
	}
	return d.Truncate(time.Second).String()
}

func isCodexReadyAgent(sum runReadySummary) bool {
	if sum.Session != nil && sum.Session.HostedAgentSession != nil {
		if sum.Session.AgentKind == godo.HostedAgentKindOpenAICodex {
			return true
		}
	}
	h := strings.ToLower(strings.TrimSpace(sum.Harness))
	return h == "codex" || h == "codex-agentapi" || h == "openai-codex"
}

// printSessionsList renders a styled text list of sessions (not used for -o json).
func printSessionsList(w io.Writer, sessions []do.HostedAgentSession) {
	if len(sessions) == 0 {
		fmt.Fprintln(w, colorize("No sessions", colMuted))
		return
	}

	noun := "sessions"
	if len(sessions) == 1 {
		noun = "session"
	}
	fmt.Fprintln(w, boldColor(fmt.Sprintf("%d %s", len(sessions), noun), colHighlight))
	fmt.Fprintln(w)

	for i, sess := range sessions {
		if i > 0 {
			fmt.Fprintln(w)
		}
		printSessionListItem(w, &sess)
	}
}

func printSessionListItem(w io.Writer, sess *do.HostedAgentSession) {
	if sess == nil || sess.HostedAgentSession == nil {
		return
	}
	ref := displaySessionRef(sess)
	agent := prettyAgentKind(sess.AgentKind)

	fmt.Fprintf(w, "%s %s\n", sessionStatusGlyph(sess.Status), boldColor(ref, colHighlight))
	meta := []string{agent, sessionStatusWithReason(sess)}
	if !sess.CreatedAt.Time.IsZero() {
		meta = append(meta, colorize(createdAgo(sess.CreatedAt.Time), colMuted))
	}
	fmt.Fprintf(w, "  %s\n", strings.Join(meta, colorize(" · ", colMuted)))
	// The full ID is always shown so it can be pasted into other commands. An
	// unnamed session already shows its ID as the title, so skip the repeat.
	if id := strings.TrimSpace(sess.SessionID); id != "" && id != ref {
		fmt.Fprintf(w, "  %s\n", colorize(id, colMuted))
	}
	// Shown without --verbose, so the list says which sessions hold a workspace.
	// Like the show card, a session without one gets no line.
	if ws := strings.TrimSpace(sess.WorkspaceID); ws != "" {
		fmt.Fprintf(w, "  %s %s\n", colorize("workspace", colMuted), ws)
	}
	if Verbose {
		if repo := strings.TrimSpace(sess.RepoHint); repo != "" {
			fmt.Fprintf(w, "  %s %s\n", colorize("repo", colMuted), repo)
		}
	}
}

// printSessionShowCard renders a single-session detail card for `agent show`.
func printSessionShowCard(w io.Writer, sess *do.HostedAgentSession) {
	if sess == nil || sess.HostedAgentSession == nil {
		fmt.Fprintln(w, colorize("No session", colMuted))
		return
	}
	ref := displaySessionRef(sess)
	agent := prettyAgentKind(sess.AgentKind)

	var body strings.Builder
	body.WriteString(cardRow("Session", ref))
	if id := strings.TrimSpace(sess.SessionID); id != "" && id != ref {
		body.WriteString(cardRow("ID", colorize(id, colMuted)))
	}
	body.WriteString(cardRow("Agent", agent))
	body.WriteString(cardRow("Status", sessionStatusGlyph(sess.Status)+" "+sessionStatusWithReason(sess)))
	if Verbose {
		if repo := strings.TrimSpace(sess.RepoHint); repo != "" {
			body.WriteString(cardRow("Repo", repo))
		}
	}
	if parent := strings.TrimSpace(sess.ParentSessionID); parent != "" {
		body.WriteString(cardRow("Parent", colorize(parent, colMuted)))
	}
	// Only shown when granted: the server omits the field when false, and a
	// "Resume on top-off: no" row on every session would be noise.
	if sess.ResumeOnTopoff {
		body.WriteString(cardRow("Resume on top-off", "enabled"))
	}
	if ws := strings.TrimSpace(sess.WorkspaceID); ws != "" {
		body.WriteString(cardRow("Workspace", colorize(ws, colMuted)))
	}
	// Only shown once the live config has moved away from the created manifest.
	if sess.ConfigDrifted {
		drift := "yes"
		if d := configDiffSummary(sess.ConfigDiff); d != "" {
			drift = d
		}
		body.WriteString(cardRow("Config drifted", drift))
	}
	if u := sess.Update; u != nil && u.State != "" {
		last := strings.ToLower(strings.ReplaceAll(string(u.State), "_", " "))
		if sum := configChangesSummary(u); sum != "" {
			last += " · " + sum
		}
		if !u.StartedAt.Time.IsZero() {
			last += " · " + formatCreatedAt(u.StartedAt.Time)
		}
		body.WriteString(cardRow("Last update", colorize(last, colMuted)))
	}
	if !sess.CreatedAt.Time.IsZero() {
		body.WriteString(cardRow("Created", colorize(formatCreatedAt(sess.CreatedAt.Time), colMuted)))
	}

	switch sess.Status {
	case godo.HostedAgentSessionStatusReady, godo.HostedAgentSessionStatusDetached, godo.HostedAgentSessionStatusPaused:
		fmt.Fprintln(&body)
		fmt.Fprintln(&body, colorize("Next step", colMuted))
		if isZeroBalancePauseReason(string(sess.PauseReason)) {
			// Pointing at launch first would just reproduce the 402: the gate
			// blocks the resume until the balance is restored.
			body.WriteString(cardRow("add funds", prepayTopUpURL))
			body.WriteString(cardRow("balance", prepayBalanceCmd))
		}
		// launch resumes a paused session on the way in, so the same line is
		// the right next step whether this one is awake or not.
		body.WriteString(cardRow("launch", agentCLI+" launch "+ref))
	}

	renderAgentCard(w, body.String())
}

func sessionStatusGlyph(status godo.HostedAgentSessionStatus) string {
	switch status {
	case godo.HostedAgentSessionStatusReady, godo.HostedAgentSessionStatusDetached:
		return colorize("●", colSuccess)
	case godo.HostedAgentSessionStatusProvisioning, godo.HostedAgentSessionStatusUpdating:
		return colorize("…", colWarning)
	case godo.HostedAgentSessionStatusPaused:
		return colorize("○", colWarning)
	case godo.HostedAgentSessionStatusFailed:
		return colorize("✗", colError)
	case godo.HostedAgentSessionStatusDestroying, godo.HostedAgentSessionStatusDestroyed:
		return colorize("✗", colMuted)
	default:
		return colorize("·", colMuted)
	}
}

func colorizeSessionStatus(status godo.HostedAgentSessionStatus) string {
	label := humanSessionStatus(status)
	switch status {
	case godo.HostedAgentSessionStatusReady, godo.HostedAgentSessionStatusDetached:
		return colorize(label, colSuccess)
	case godo.HostedAgentSessionStatusProvisioning, godo.HostedAgentSessionStatusPaused, godo.HostedAgentSessionStatusUpdating:
		return colorize(label, colWarning)
	case godo.HostedAgentSessionStatusFailed:
		return colorize(label, colError)
	default:
		return colorize(label, colMuted)
	}
}

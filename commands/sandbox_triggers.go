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
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

// sandboxTriggerRegion is the Harness API region that serves `doctl sandbox
// trigger`. It is fixed: the sandbox trigger commands have no --region flag and
// the harness-runtime group's --region does not reach them.
const sandboxTriggerRegion = "mem1"

// inSandboxTriggerTree reports whether cmd is `doctl sandbox trigger` or one of
// its subcommands.
func inSandboxTriggerTree(cmd *cobra.Command) bool {
	for ; cmd != nil; cmd = cmd.Parent() {
		if cmd.Name() == "trigger" && cmd.Parent() != nil && cmd.Parent().Name() == "sandbox" {
			return true
		}
	}
	return false
}

// sandboxTriggerBaseURL returns the API base URL trigger calls use. A custom
// --api-url / DIGITALOCEAN_API_URL is kept as is; only an unset or default
// URL maps to the mem1 regional host.
func sandboxTriggerBaseURL() string {
	raw := strings.TrimSpace(viper.GetString("api-url"))
	if raw == "" || strings.TrimRight(raw, "/") == strings.TrimRight(doctl.DefaultAPIURL, "/") {
		return godo.HostedAgentsRegionalBaseURL(sandboxTriggerRegion)
	}
	return raw
}

// sandboxTriggerGodoClient builds the godo client for trigger calls: same
// token and options as the main client, with the trigger base URL.
func sandboxTriggerGodoClient(c *CmdConfig, accessToken string) (*godo.Client, error) {
	client, err := c.Doit.GetGodoClient(Trace, true, accessToken)
	if err != nil {
		return nil, fmt.Errorf("Unable to initialize DigitalOcean API client: %w", err)
	}
	u, err := url.Parse(sandboxTriggerBaseURL())
	if err != nil {
		return nil, fmt.Errorf("invalid API URL: %w", err)
	}
	if !strings.HasSuffix(u.Path, "/") {
		u.Path += "/"
	}
	client.BaseURL = u
	return client, nil
}

var triggerUUIDRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// addSandboxTriggerCmds adds the `trigger` group to `doctl sandbox`.
//
// It is the same Hosted Agents triggers API that `doctl agent triggers` manages,
// with the short names of the Triggers spec: a trigger runs an agent on a
// schedule or when a webhook is called. Every command takes a trigger's ID or its name.
// Triggers are always served by the mem1 region and take no --region flag.
func addSandboxTriggerCmds(parent *Command) {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "trigger",
			Aliases: []string{"triggers"},
			Short:   "Run an agent on a schedule or from a webhook",
			Long: "The subcommands of `doctl sandbox trigger` run an agent on a schedule (cron) or when an outside system " +
				"calls a webhook, without starting it yourself. A trigger sends a prompt to the agent each time it fires. " +
				"A trigger either starts a fresh agent session for each firing (`--agent` or `--spec`) or wakes one paused " +
				"session that you bind to it (`--sandbox`). Every command takes the trigger's ID or its name.",
		},
	}

	cmdCreate := CmdBuilder(cmd, RunSandboxTriggerCreate, "create <name>",
		"Create a trigger",
		"Creates a trigger that runs an agent on a cron schedule (`--cron`) or when a webhook is called (`--webhook`). "+
			"A webhook trigger prints its URL and a secret that is shown only once. "+
			"A trigger runs a fresh session of `--agent` (or of the manifest in `--spec` or `--from-config`) each time, "+
			"or the paused session you pass as `--sandbox`. A fresh session has no person to ask, so its agent needs permissions that never ask. "+
			"Profiles, `--follow-latest` and the output options are not built yet.",
		Writer, agentPrettyErrors(), displayerType(&displayers.HostedAgentTrigger{}))
	AddStringFlag(cmdCreate, doctl.ArgSandboxTriggerCron, "", "", "Run on this cron schedule, such as \"0 2 * * *\"")
	AddStringFlag(cmdCreate, doctl.ArgAgentTriggerTimezone, "", "UTC", "The IANA time zone of --cron")
	AddStringFlag(cmdCreate, doctl.ArgSandboxTriggerWebhook, "", "", "Run when this kind of webhook is called: github, gitlab or custom (plain HMAC)")
	AddStringFlag(cmdCreate, doctl.ArgAgentTriggerPrompt, "", "", "The prompt to send on each firing. In a webhook trigger, {{payload}} embeds the body and {{.field}} one field", requiredOpt())
	AddStringFlag(cmdCreate, doctl.ArgSandboxTriggerAgent, "", "", "The agent harness to run in a fresh session each time, such as opencode")
	AddStringFlag(cmdCreate, doctl.ArgAgentSpec, "", "", "Path to an agents.yaml manifest to run in a fresh session (\"-\" reads stdin)")
	AddStringFlag(cmdCreate, doctl.ArgAgentFromConfig, "", "", "Name or ID of an Agent Config whose manifest runs in a fresh session")
	AddStringSliceFlag(cmdCreate, doctl.ArgAgentSecret, "", nil, agentSecretFlagDesc)
	AddStringFlag(cmdCreate, doctl.ArgSandboxTriggerSandbox, "", "", "Run this paused agent session each time instead of a fresh one")
	AddStringFlag(cmdCreate, doctl.ArgSandboxTriggerProfile, "", "", "Not built yet")
	AddBoolFlag(cmdCreate, doctl.ArgSandboxTriggerFollowLatest, "", false, "Not built yet")
	for _, name := range []string{doctl.ArgSandboxTriggerProfile, doctl.ArgSandboxTriggerFollowLatest} {
		_ = cmdCreate.Flags().MarkHidden(name)
	}
	cmdCreate.MarkFlagsMutuallyExclusive(doctl.ArgAgentSpec, doctl.ArgAgentFromConfig)
	cmdCreate.MarkFlagsMutuallyExclusive(doctl.ArgSandboxTriggerCron, doctl.ArgSandboxTriggerWebhook)
	cmdCreate.Example = "The following example runs an agent every night at 02:00 UTC: " +
		"doctl sandbox trigger create nightly-audit --cron \"0 2 * * *\" --agent opencode --prompt \"Audit the dependencies\" --secret MODEL_ACCESS_KEY=$KEY\n\n" +
		"The following example reviews a pull request when GitHub calls the trigger's URL: " +
		"doctl sandbox trigger create pr-reviewer --webhook github --spec ./agent.yaml --prompt \"Review this PR: {{payload}}\"\n\n" +
		"The following example wakes a paused session every hour: " +
		"doctl sandbox trigger create docs-sync --cron \"0 * * * *\" --sandbox <session-id> --prompt \"Sync the docs\""

	cmdList := CmdBuilder(cmd, RunAgentTriggersList, "ls",
		"List triggers",
		"Lists the triggers of your team. Use `--kind` and `--status` to filter.",
		Writer, agentPrettyErrors(), aliasOpt("list"), displayerType(&displayers.HostedAgentTrigger{}))
	AddIntFlag(cmdList, doctl.ArgAgentPageSize, "", 0, "Maximum number of triggers to return per page")
	AddStringFlag(cmdList, doctl.ArgAgentPageToken, "", "", "Pagination cursor from a previous list response")
	AddStringFlag(cmdList, doctl.ArgAgentTriggerKind, "", "", "Show only this kind (webhook or cron)")
	AddStringFlag(cmdList, doctl.ArgAgentStatus, "", "", "Show only this status (active or paused)")
	cmdList.Example = "The following example lists the active cron triggers: doctl sandbox trigger ls --kind cron --status active"

	CmdBuilder(cmd, RunAgentTriggersListProviders, "providers",
		"List the webhook providers",
		"Lists the webhook providers a trigger can verify: github, gitlab and custom.",
		Writer, agentPrettyErrors(), displayerType(&displayers.HostedAgentWebhookProvider{}))

	cmdExec := CmdBuilder(cmd, withTriggerRef(RunAgentTriggersListExecutions), "executions <trigger>",
		"List the firings of a trigger",
		"Lists the executions of a trigger, one per firing, with their status.",
		Writer, agentPrettyErrors(), displayerType(&displayers.HostedAgentTriggerExecution{}))
	AddIntFlag(cmdExec, doctl.ArgAgentPageSize, "", 0, "Maximum number of executions to return per page")
	AddStringFlag(cmdExec, doctl.ArgAgentPageToken, "", "", "Pagination cursor from a previous list response")
	AddStringFlag(cmdExec, doctl.ArgAgentStatus, "", "", "Show only this status (pending, running, succeeded or failed)")
	cmdExec.Example = "The following example lists the failed firings of a trigger: doctl sandbox trigger executions pr-reviewer --status failed"

	cmdCancel := CmdBuilder(cmd, withTriggerRef(RunAgentTriggersCancelExecution), "cancel <trigger> <execution-id>",
		"Cancel a firing",
		"Cancels a running execution. A fresh sandbox is deleted. A bound session is only paused, and its current turn can still finish.",
		Writer, agentPrettyErrors(), displayerType(&displayers.HostedAgentTriggerExecution{}))
	AddBoolFlag(cmdCancel, doctl.ArgForce, doctl.ArgShortForce, false, "Cancel even if the execution has not started a run yet")
	cmdCancel.Example = "The following example cancels one firing: doctl sandbox trigger cancel pr-reviewer exec_9"

	CmdBuilder(cmd, withTriggerRef(RunAgentTriggersPause), "pause <trigger>",
		"Pause a trigger",
		"Pauses a trigger so it does not fire. Resume it with `doctl sandbox trigger resume`.",
		Writer, agentPrettyErrors(), displayerType(&displayers.HostedAgentTrigger{}))

	CmdBuilder(cmd, withTriggerRef(RunAgentTriggersResume), "resume <trigger>",
		"Resume a paused trigger",
		"Resumes a paused trigger. It does not replay the firings it missed.",
		Writer, agentPrettyErrors(), displayerType(&displayers.HostedAgentTrigger{}))

	cmdDelete := CmdBuilder(cmd, withTriggerRef(RunAgentTriggersDelete), "delete <trigger>",
		"Delete a trigger",
		"Deletes a trigger. A trigger bound to a session only unbinds it: the session is not deleted.",
		Writer, agentPrettyErrors(), aliasOpt("rm"))
	AddBoolFlag(cmdDelete, doctl.ArgForce, doctl.ArgShortForce, false, "Delete the trigger without a confirmation prompt")
	cmdDelete.Example = "The following example deletes a trigger without asking: doctl sandbox trigger delete pr-reviewer --force"

	cmdRotate := CmdBuilder(cmd, withTriggerRef(RunAgentTriggersRotateSecret), "rotate-secret <trigger>",
		"Rotate the secret of a webhook trigger",
		"Issues a new secret for a webhook trigger and prints it once. The old secret keeps working for 5 minutes unless you set `--grace-period`.",
		Writer, agentPrettyErrors())
	AddIntFlag(cmdRotate, doctl.ArgAgentGracePeriod, "", 0, "Seconds the old secret keeps verifying (omit for 5 minutes; 0 revokes it now; at most 1 hour)")
	cmdRotate.Example = "The following example revokes the old secret now: doctl sandbox trigger rotate-secret pr-reviewer --grace-period 0"

	requireAgentSubcommand(cmd)
	parent.AddCommand(cmd)
}

// RunSandboxTriggerCreate creates a trigger from the short flags of the Triggers spec.
func RunSandboxTriggerCreate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	req, err := sandboxTriggerCreateRequest(c)
	if err != nil {
		return err
	}
	return createAgentTrigger(c, req)
}

func sandboxTriggerCreateRequest(c *CmdConfig) (*godo.HostedAgentTriggerCreateRequest, error) {
	name := c.Args[0]
	if err := validateHostedAgentIdentifier(name); err != nil {
		return nil, err
	}
	for _, flag := range []string{doctl.ArgSandboxTriggerProfile, doctl.ArgSandboxTriggerFollowLatest} {
		if c.Doit.IsSet(flag) {
			return nil, fmt.Errorf("--%s is not built yet: profiles are not available", flag)
		}
	}
	get := func(flag string) (string, error) {
		v, err := c.Doit.GetString(c.NS, flag)
		return strings.TrimSpace(v), err
	}
	cron, err := get(doctl.ArgSandboxTriggerCron)
	if err != nil {
		return nil, err
	}
	webhook, err := get(doctl.ArgSandboxTriggerWebhook)
	if err != nil {
		return nil, err
	}
	if (cron == "") == (webhook == "") {
		return nil, errors.New("set --cron (a schedule) or --webhook (github, gitlab or custom), not both or neither")
	}
	prompt, err := get(doctl.ArgAgentTriggerPrompt)
	if err != nil {
		return nil, err
	}
	if prompt == "" {
		return nil, errors.New("--prompt is required")
	}
	req := &godo.HostedAgentTriggerCreateRequest{
		Name:           name,
		PromptTemplate: prompt,
		Output:         godo.HostedAgentTriggerOutputWrite{Mode: godo.HostedAgentTriggerOutputModeNone},
	}

	if webhook != "" {
		provider := strings.ToLower(webhook)
		switch godo.HostedAgentWebhookProviderKey(provider) {
		case godo.HostedAgentWebhookProviderGitHub, godo.HostedAgentWebhookProviderGitLab, godo.HostedAgentWebhookProviderCustom:
		default:
			return nil, fmt.Errorf("invalid --%s %q; want github, gitlab or custom", doctl.ArgSandboxTriggerWebhook, webhook)
		}
		req.Kind = godo.HostedAgentTriggerKindWebhook
		req.Webhook = &godo.HostedAgentCreateWebhookConfig{Provider: godo.HostedAgentWebhookProviderKey(provider)}
	} else {
		tz, err := get(doctl.ArgAgentTriggerTimezone)
		if err != nil {
			return nil, err
		}
		if tz == "" {
			tz = "UTC"
		}
		req.Kind = godo.HostedAgentTriggerKindCron
		req.Cron = &godo.HostedAgentCreateCronConfig{CronExpr: cron, Timezone: tz}
	}

	bound, err := get(doctl.ArgSandboxTriggerSandbox)
	if err != nil {
		return nil, err
	}
	agent, err := get(doctl.ArgSandboxTriggerAgent)
	if err != nil {
		return nil, err
	}
	spec, err := get(doctl.ArgAgentSpec)
	if err != nil {
		return nil, err
	}
	fromConfig, err := get(doctl.ArgAgentFromConfig)
	if err != nil {
		return nil, err
	}
	fresh := 0
	for _, v := range []string{agent, spec, fromConfig} {
		if v != "" {
			fresh++
		}
	}
	switch {
	case bound != "" && fresh > 0:
		return nil, errors.New("pass --sandbox or one of --agent, --spec and --from-config, not both")
	case bound != "":
		req.SessionMode = godo.HostedAgentTriggerSessionModeReuse
		req.BoundSessionID = bound
	case fresh > 1:
		return nil, errors.New("pass one of --agent, --spec and --from-config")
	case agent != "":
		secrets, err := agentSecretFlags(c)
		if err != nil {
			return nil, err
		}
		manifest, err := finishTriggerManifest([]byte("harness: "+agent+"\n"), secrets)
		if err != nil {
			return nil, err
		}
		req.SessionMode = godo.HostedAgentTriggerSessionModeFresh
		req.SessionTemplate = string(manifest)
	case fresh == 1:
		manifest, err := agentTriggerSessionTemplate(c)
		if err != nil {
			return nil, err
		}
		req.SessionMode = godo.HostedAgentTriggerSessionModeFresh
		req.SessionTemplate = string(manifest)
	default:
		return nil, errors.New("say what the trigger runs: --agent, --spec or --from-config for a fresh session, or --sandbox for a paused one")
	}
	return req, nil
}

// withTriggerRef lets the first argument of a command be a trigger's name.
func withTriggerRef(run CmdRunner) CmdRunner {
	return func(c *CmdConfig) error {
		if len(c.Args) > 0 {
			id, err := resolveTriggerRef(c, c.Args[0])
			if err != nil {
				return err
			}
			c.Args[0] = id
		}
		return run(c)
	}
}

// resolveTriggerRef turns a trigger's name into its ID. A UUID is already an ID,
// and a reference that matches no name is passed on as an ID, so the API reports
// an unknown one.
func resolveTriggerRef(c *CmdConfig, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" || triggerUUIDRE.MatchString(ref) {
		return ref, nil
	}
	opt := &godo.HostedAgentTriggerListOptions{}
	for {
		triggers, next, err := c.HostedAgentTriggers().List(opt)
		if err != nil {
			return "", err
		}
		for _, t := range triggers {
			if t.HostedAgentTrigger != nil && t.Name == ref {
				return t.TriggerID, nil
			}
		}
		if next == "" {
			return ref, nil
		}
		opt = &godo.HostedAgentTriggerListOptions{PageToken: next}
	}
}

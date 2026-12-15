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
	"fmt"
	"os"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
)

const sandboxAgentCreateHelp = "With `--agent <harness>` (such as claude-code, opencode or codex) or `--agent-spec <file>` it creates an agent sandbox " +
	"(`POST /v2/sandboxes` with an `agent` object, the same request `doctl harness-runtime create` sends), and the template defaults to `coding-<harness>`. " +
	"The sandbox ID is also the agent's session ID, so `doctl harness-runtime prompt`, `logs` and the other session commands take it. " +
	"The API creates the agent's model key itself, so no key is needed. " +
	"`--agent-spec` takes the manifest `doctl harness-runtime create` takes, mapped in part: a key the create request has no field for is refused by name. " +
	"`--restore-from-snapshot` and `--mount` cannot be used with an agent. " +
	"An agent create shows the Agent and Model columns unless you pass `--format`."

// addSandboxAgentFlags registers the agent flags of `sandbox create`. Names
// and meaning follow `doctl harness-runtime create` where it has the same flag.
func addSandboxAgentFlags(cmd *Command) {
	AddStringFlag(cmd, doctl.ArgSandboxAgent, "", "",
		"Run this coding agent in the sandbox: opencode, claude-code, codex, codex-agentapi, openhands, hermes or minimax-code (same set as 'doctl harness-runtime create --harness'). For other agents such as crewai or langgraph, use --agent-spec. Mutually exclusive with --agent-spec")
	AddStringFlag(cmd, doctl.ArgSandboxAgentSpec, "f", "",
		`Path to an agent manifest in YAML or JSON, the same one 'doctl harness-runtime create' takes, or "-" for stdin. ${VAR} references are expanded from the environment. A key the sandbox create request has no field for is refused by name. Mutually exclusive with --agent`)
	AddStringFlag(cmd, doctl.ArgInferenceModel, "", "",
		"The agent's model id. Needs --agent")
	AddStringSliceFlag(cmd, doctl.ArgSandboxAgentSecret, "", nil,
		"A credential for the agent as NAME=VALUE, for example GITHUB_TOKEN=<token>. The model key is not one: the API creates it. "+
			"Repeatable. NAME=@path reads the value from a file and NAME=- from stdin. Needs --agent")
	AddStringFlag(cmd, doctl.ArgSandboxSystemPrompt, "", "",
		"Standing instructions for the agent. Needs --agent")
	AddStringFlag(cmd, doctl.ArgAgentPermission, "", "",
		"Tool-permission default for the agent: allow (run tools without asking), ask (raise an approval request per tool call, resolved with 'doctl harness-runtime approve'), or deny. Needs --agent")
}

// applySandboxAgent validates the agent flags and, when an agent is asked for,
// sets req.Agent and the fields that come with it. req holds the plain create
// flags on entry. It reports whether the sandbox gets an agent.
func applySandboxAgent(c *CmdConfig, req *godo.SandboxCreateRequest) (bool, error) {
	harness, err := invocationString(c, doctl.ArgSandboxAgent)
	if err != nil {
		return false, err
	}
	specPath, err := invocationString(c, doctl.ArgSandboxAgentSpec)
	if err != nil {
		return false, err
	}
	harness, specPath = strings.TrimSpace(harness), strings.TrimSpace(specPath)

	needAgent := []string{doctl.ArgInferenceModel, doctl.ArgSandboxAgentSecret, doctl.ArgSandboxSystemPrompt, doctl.ArgAgentPermission}
	if harness == "" && specPath == "" {
		for _, f := range needAgent {
			if agentFlagChanged(c, f) {
				return false, fmt.Errorf("--%s needs --%s", f, doctl.ArgSandboxAgent)
			}
		}
		return false, nil
	}
	if harness != "" && specPath != "" {
		return false, fmt.Errorf("--%s and --%s cannot be used together", doctl.ArgSandboxAgent, doctl.ArgSandboxAgentSpec)
	}
	if specPath != "" {
		for _, f := range needAgent {
			if agentFlagChanged(c, f) {
				return false, fmt.Errorf("--%s cannot be used with --%s: put it in the manifest", f, doctl.ArgSandboxAgentSpec)
			}
		}
	}
	if req.RestoreFromSnapshotID != "" {
		return false, fmt.Errorf("--%s cannot be used with an agent: the API refuses it", doctl.ArgSandboxRestoreFromSnapshot)
	}
	if len(req.Mounts) > 0 {
		return false, fmt.Errorf("--%s cannot be used with an agent: the API refuses it", doctl.ArgSandboxMount)
	}

	if specPath != "" {
		return true, applySandboxAgentSpec(c, req, specPath)
	}

	harness, err = resolveSandboxAgentHarness(harness)
	if err != nil {
		return false, err
	}

	agent := &godo.SandboxAgent{Harness: harness}
	if agent.Model, err = invocationString(c, doctl.ArgInferenceModel); err != nil {
		return false, err
	}
	agent.Model = strings.TrimSpace(agent.Model)
	if agent.SystemPrompt, err = invocationString(c, doctl.ArgSandboxSystemPrompt); err != nil {
		return false, err
	}
	perm, err := invocationString(c, doctl.ArgAgentPermission)
	if err != nil {
		return false, err
	}
	if perm = strings.TrimSpace(perm); perm != "" {
		if _, ok := validPermissionDefaults[perm]; !ok {
			return false, fmt.Errorf("unsupported --%s %q; supported values: allow, ask, deny", doctl.ArgAgentPermission, perm)
		}
		agent.Permissions = &godo.SandboxAgentPermissions{Default: perm}
	}
	pairs, err := invocationStringSlice(c, doctl.ArgSandboxAgentSecret)
	if err != nil {
		return false, err
	}
	secrets, err := parseAgentSecretPairs(pairs)
	if err != nil {
		return false, err
	}
	for name, v := range secrets {
		if _, dup := req.EnvVars[name]; dup {
			return false, fmt.Errorf("%s is in both --%s and --%s", name, doctl.ArgSandboxAgentSecret, doctl.ArgSandboxEnv)
		}
		if agent.Secrets == nil {
			agent.Secrets = map[string]godo.SandboxAgentSecret{}
		}
		agent.Secrets[name] = godo.SandboxAgentSecret{Value: v}
	}
	req.Agent = agent
	if !agentFlagChanged(c, doctl.ArgSandboxTemplate) {
		req.Template = sandboxAgentTemplatePrefix + harness
	}
	return true, nil
}

// resolveSandboxAgentHarness accepts the same harness names as
// `doctl harness-runtime create --harness`. Anything else (crewai, langgraph,
// cursor, …) needs a full manifest via --agent-spec.
func resolveSandboxAgentHarness(harness string) (string, error) {
	key := strings.ToLower(strings.TrimSpace(harness))
	agent, ok := harnessAgentNames[key]
	if !ok || agent == bareSandboxAgent {
		return "", fmt.Errorf("unsupported --%s %q; supported values: opencode, claude-code, codex, codex-agentapi, openhands, hermes, minimax-code. For other agents, use --%s",
			doctl.ArgSandboxAgent, harness, doctl.ArgSandboxAgentSpec)
	}
	return agent, nil
}

// applySandboxAgentSpec builds the request from a manifest, then lets the
// create flags that were given on the command line win over it.
func applySandboxAgentSpec(c *CmdConfig, req *godo.SandboxCreateRequest, path string) error {
	raw, err := readManifestBytes(os.Stdin, path)
	if err != nil {
		return err
	}
	if raw, err = expandManifestEnvLookup(raw, os.LookupEnv); err != nil {
		return err
	}
	if raw, err = dropKeepWarmForCreate(raw); err != nil {
		return err
	}
	m, err := sandboxCreateFromManifest(raw, "")
	if err != nil {
		return err
	}
	flags := *req
	*req = *m
	if agentFlagChanged(c, doctl.ArgSandboxTemplate) {
		req.Template = flags.Template
	}
	if agentFlagChanged(c, doctl.ArgSizeSlug) {
		req.SizeSlug = flags.SizeSlug
	}
	if agentFlagChanged(c, doctl.ArgSandboxAllowInternetAccess) {
		req.AllowInternetAccess = flags.AllowInternetAccess
		req.Network = nil
	}
	if flags.Network != nil {
		req.Network, req.AllowInternetAccess = flags.Network, nil
	}
	for k, v := range flags.EnvVars {
		if req.EnvVars == nil {
			req.EnvVars = map[string]string{}
		}
		req.EnvVars[k] = v
	}
	if flags.WorkspaceID != "" {
		req.WorkspaceID = flags.WorkspaceID
	}
	if len(flags.IngressPorts) > 0 {
		req.IngressPorts = flags.IngressPorts
	}
	req.IdempotencyKey = flags.IdempotencyKey
	for name := range req.Agent.Secrets {
		if _, dup := req.EnvVars[name]; dup {
			return fmt.Errorf("%s is in both the manifest's secrets and --%s", name, doctl.ArgSandboxEnv)
		}
	}
	return nil
}

// showSandboxAgentColumns makes the default output of an agent create include
// the Agent and Model columns, which the plain sandbox table leaves out. A
// --format the user gave is kept. The create response may not echo the agent,
// so the request's harness and model are shown.
func showSandboxAgentColumns(c *CmdConfig, sb *do.Sandbox, agent *godo.SandboxAgent) {
	if sb.Sandbox != nil && sb.Agent == nil && agent != nil {
		sb.Agent = &godo.SandboxAgent{Harness: agent.Harness, Model: agent.Model}
	}
	if f, err := c.Doit.GetString(c.NS, doctl.ArgFormat); err == nil && f == "" {
		c.Doit.Set(c.NS, doctl.ArgFormat, "ID,Template,State,Size,Created,Agent,Model")
	}
}

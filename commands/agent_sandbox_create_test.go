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
	"testing"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestSandboxCreateFromManifest(t *testing.T) {
	req, err := sandboxCreateFromManifest([]byte(`
harness: claude-code
env:
  HARNESS_INFERENCE_MODEL: anthropic-claude-4.5-sonnet
  LOG_LEVEL: debug
secrets:
  ANTHROPIC_API_KEY: sk-test
permissions:
  default: ask
  rules:
    - tool: bash
      match: {command: "rm *"}
      action: deny
egress: [api.github.com]
size_slug: mars-4vcpu-8gb
ingress_ports: [3000]
workspace_id: ws-1
system_prompt: be brief
`), "")
	require.NoError(t, err)
	assert.Equal(t, "coding-claude-code", req.Template, "the template that carries the agent")
	assert.Equal(t, "mars-4vcpu-8gb", req.SizeSlug)
	assert.Equal(t, map[string]string{"LOG_LEVEL": "debug"}, req.EnvVars, "the model moves out of env into the agent")
	assert.Equal(t, []int64{3000}, req.IngressPorts)
	assert.Equal(t, "ws-1", req.WorkspaceID)
	require.NotNil(t, req.Network)
	assert.Equal(t, []string{"api.github.com"}, req.Network.AllowHosts)
	require.NotNil(t, req.Agent)
	assert.Equal(t, "claude-code", req.Agent.Harness)
	assert.Equal(t, "anthropic-claude-4.5-sonnet", req.Agent.Model)
	assert.Equal(t, "be brief", req.Agent.SystemPrompt)
	assert.Equal(t, "sk-test", req.Agent.Secrets["ANTHROPIC_API_KEY"].Value)
	require.NotNil(t, req.Agent.Permissions)
	assert.Equal(t, "ask", req.Agent.Permissions.Default)
	require.Len(t, req.Agent.Permissions.Rules, 1)
	assert.Equal(t, "rm *", req.Agent.Permissions.Rules[0].Match["command"])
}

func TestSandboxCreateFromManifest_DefaultsAndAgentAlias(t *testing.T) {
	req, err := sandboxCreateFromManifest([]byte("agent: opencode\ntemplate: my-team-template\n"), "")
	require.NoError(t, err)
	assert.Equal(t, "opencode", req.Agent.Harness)
	assert.Equal(t, "my-team-template", req.Template)
	assert.NotEmpty(t, req.SizeSlug, "the API requires a size")
}

func TestSandboxCreateFromManifest_CodexAgentAPI(t *testing.T) {
	req, err := sandboxCreateFromManifest([]byte("harness: codex-agentapi\nconfig:\n  model: gpt-5\n"), "sess_abc")
	require.NoError(t, err)
	assert.Equal(t, "sess_abc", req.Agent.OpenAISessionID)
	assert.Equal(t, map[string]any{"model": "gpt-5"}, req.Agent.RuntimeConfig)
}

// A manifest key with no home in the create request is refused by name.
func TestSandboxCreateFromManifest_RefusesKeysWithNoHome(t *testing.T) {
	cases := map[string]string{
		"name":       "harness: opencode\nname: my-session\n",
		"repos":      "harness: opencode\nrepos: [owner/repo]\n",
		"keep_warm":  "harness: openhands\nkeep_warm: true\n",
		"apiVersion": "apiVersion: v1\nkind: Agent\nspec:\n  runtime:\n    adapter: opencode\n",
		"colour":     "harness: opencode\ncolour: red\n",
		"filesystem": "harness: opencode\npermissions:\n  default: allow\n  filesystem: {}\n",
	}
	for key, manifest := range cases {
		_, err := sandboxCreateFromManifest([]byte(manifest), "")
		require.Error(t, err, key)
		assert.Contains(t, err.Error(), `"`+key+`"`, "the error names the key")
	}
}

func TestSandboxCreateFromManifest_RefusesSecretAlsoInEnv(t *testing.T) {
	_, err := sandboxCreateFromManifest([]byte("harness: opencode\nenv: {K: a}\nsecrets: {K: b}\n"), "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "K")
}

func TestSandboxCreateFromManifest_NeedsAHarness(t *testing.T) {
	_, err := sandboxCreateFromManifest([]byte("template: x\n"), "")
	require.Error(t, err)
}

func TestUseSandboxAgentCreate(t *testing.T) {
	assert.True(t, useSandboxAgentCreate([]byte("harness: claude-code\nsecrets: {ANTHROPIC_API_KEY: k}\n")))
	assert.False(t, useSandboxAgentCreate([]byte("harness: none\n")), "a bare sandbox has no agent")
	assert.False(t, useSandboxAgentCreate([]byte("harness: hermes\nenv: {HARNESS_INFERENCE_MODEL: m}\n")),
		"the harness mints the inference key, which the sandbox create cannot ask for")
	assert.True(t, useSandboxAgentCreate([]byte("harness: hermes\nenv: {HARNESS_INFERENCE_MODEL: m}\nsecrets: {HARNESS_INFERENCE_API_KEY: k}\n")))
}

func TestDropKeepWarmForCreate(t *testing.T) {
	out, err := dropKeepWarmForCreate([]byte("harness: openhands\nkeep_warm: false\n"))
	require.NoError(t, err)
	assert.NotContains(t, string(out), "keep_warm")
	out, err = dropKeepWarmForCreate([]byte("harness: openhands\nkeep_warm: true\n"))
	require.NoError(t, err)
	assert.Contains(t, string(out), "keep_warm", "true is not dropped: it is refused by name")
}

// A manifest or --harness session is created with POST /v2/sandboxes and
// the agent object; the harness create is never called.
func TestStartSessionFromRawManifest_CreatesASandboxWithAnAgent(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		created := time.Now()
		tm.sandboxes.EXPECT().
			Create(gomock.Any()).
			DoAndReturn(func(req *godo.SandboxCreateRequest) (*do.Sandbox, error) {
				require.NotNil(t, req.Agent)
				assert.Equal(t, "claude-code", req.Agent.Harness)
				assert.Equal(t, "coding-claude-code", req.Template)
				assert.Equal(t, "sk-test", req.Agent.Secrets["ANTHROPIC_API_KEY"].Value)
				return &do.Sandbox{Sandbox: &godo.Sandbox{ID: "sbx-1", CreatedAt: godo.Timestamp{Time: created}}}, nil
			})
		tm.hostedAgents.EXPECT().GetSession("sbx-1").Return(&do.HostedAgentSession{
			HostedAgentSession: &godo.HostedAgentSession{SessionID: "sbx-1"},
		}, nil)

		sess, err := startSessionFromRawManifest(config, []byte("harness: claude-code\nsecrets:\n  ANTHROPIC_API_KEY: sk-test\n"), false, "", nil)
		require.NoError(t, err)
		assert.Equal(t, "sbx-1", sess.SessionID)
	})
}

// --resume-on-topoff is a session setting, set on the session after the
// sandbox exists (the sandbox ID is the session ID).
func TestStartSessionFromRawManifest_ResumeOnTopoffIsSetOnTheSession(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.sandboxes.EXPECT().Create(gomock.Any()).
			Return(&do.Sandbox{Sandbox: &godo.Sandbox{ID: "sbx-2"}}, nil)
		tm.hostedAgents.EXPECT().GetSession("sbx-2").Return(&do.HostedAgentSession{
			HostedAgentSession: &godo.HostedAgentSession{SessionID: "sbx-2"},
		}, nil)
		tm.hostedAgents.EXPECT().UpdateSession("sbx-2", gomock.Any()).
			DoAndReturn(func(_ string, u *godo.HostedAgentSessionUpdateRequest) (*do.HostedAgentSession, error) {
				require.NotNil(t, u.ResumeOnTopoff)
				assert.True(t, *u.ResumeOnTopoff)
				return &do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{SessionID: "sbx-2"}}, nil
			})

		_, err := startSessionFromRawManifest(config, []byte("harness: opencode\nsecrets: {OPENAI_API_KEY: k}\n"), true, "", nil)
		require.NoError(t, err)
	})
}

// A key with no home stops the create before anything is sent.
func TestStartSessionFromRawManifest_RefusedKeyCreatesNothing(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		_, err := startSessionFromRawManifest(config, []byte("harness: opencode\nname: demo\nsecrets: {OPENAI_API_KEY: k}\n"), false, "", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `"name"`)
	})
}

// A manifest that needs the harness to mint an inference key stays on the
// harness API, which is the only one that can.
func TestStartSessionFromRawManifest_ManagedKeyStaysOnTheHarness(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().CreateSessionFromManifestWithManagedKey(gomock.Any(), gomock.Any()).
			Return(&do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{SessionID: "sess_h"}}, nil)

		sess, err := startSessionFromRawManifest(config, []byte("harness: hermes\nenv:\n  HARNESS_INFERENCE_MODEL: m\n"), false, "", nil)
		require.NoError(t, err)
		assert.Equal(t, "sess_h", sess.SessionID)
	})
}

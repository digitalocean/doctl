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
	"os"
	"path/filepath"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func agentCreateBase(config *CmdConfig) {
	config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
	config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, true)
}

// Each refusal happens before anything is sent: the mock has no Create expectation.
func TestSandboxCreateAgentRefusals(t *testing.T) {
	cases := []struct {
		name string
		set  map[string]any
		want string
	}{
		{"model without agent", map[string]any{doctl.ArgInferenceModel: "m"}, "--model needs --agent"},
		{"agent-secret without agent", map[string]any{doctl.ArgSandboxAgentSecret: []string{"K=V"}}, "--agent-secret needs --agent"},
		{"system-prompt without agent", map[string]any{doctl.ArgSandboxSystemPrompt: "x"}, "--system-prompt needs --agent"},
		{"permission without agent", map[string]any{doctl.ArgAgentPermission: "ask"}, "--permission needs --agent"},
		{"agent and spec", map[string]any{doctl.ArgSandboxAgent: "opencode", doctl.ArgSandboxAgentSpec: "x.yaml"}, "cannot be used together"},
		{"model with spec", map[string]any{doctl.ArgSandboxAgentSpec: "x.yaml", doctl.ArgInferenceModel: "m"}, "--model cannot be used with --agent-spec"},
		{"restore", map[string]any{doctl.ArgSandboxAgent: "opencode", doctl.ArgSandboxRestoreFromSnapshot: "snap-1"}, "--restore-from-snapshot cannot be used with an agent"},
		{"mount", map[string]any{doctl.ArgSandboxAgent: "opencode", doctl.ArgSandboxMount: []string{"path=/workspace/d;bucket=b;endpoint=https://e;access-key=a;secret-key=s"}}, "--mount cannot be used with an agent"},
		{"bad permission", map[string]any{doctl.ArgSandboxAgent: "opencode", doctl.ArgAgentPermission: "maybe"}, "supported values: allow, ask, deny"},
		{"secret also env", map[string]any{doctl.ArgSandboxAgent: "opencode", doctl.ArgSandboxAgentSecret: []string{"K=V"}, doctl.ArgSandboxEnv: []string{"K=1"}}, "both"},
		{"crewai needs spec", map[string]any{doctl.ArgSandboxAgent: "crewai"}, "use --agent-spec"},
		{"langgraph needs spec", map[string]any{doctl.ArgSandboxAgent: "langgraph"}, "use --agent-spec"},
		{"cursor needs spec", map[string]any{doctl.ArgSandboxAgent: "cursor"}, "use --agent-spec"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				agentCreateBase(config)
				for k, v := range tc.set {
					config.Doit.Set(config.NS, k, v)
				}
				err := RunSandboxCreate(config)
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.want)
			})
		})
	}
}

func TestSandboxCreateAgentRequestBody(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		agentCreateBase(config)
		config.Doit.Set(config.NS, doctl.ArgSandboxAgent, "claude-code")
		config.Doit.Set(config.NS, doctl.ArgInferenceModel, "m")
		config.Doit.Set(config.NS, doctl.ArgSandboxAgentSecret, []string{"K=V"})
		config.Doit.Set(config.NS, doctl.ArgSandboxSystemPrompt, "be brief")
		config.Doit.Set(config.NS, doctl.ArgAgentPermission, "ask")

		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{
			Template: "coding-claude-code",
			SizeSlug: "mars-2vcpu-4gb",
			Agent: &godo.SandboxAgent{
				Harness:      "claude-code",
				Model:        "m",
				SystemPrompt: "be brief",
				Permissions:  &godo.SandboxAgentPermissions{Default: "ask"},
				Secrets:      map[string]godo.SandboxAgentSecret{"K": {Value: "V"}},
			},
		}).Return(&running, nil)

		require.NoError(t, RunSandboxCreate(config))
		assert.Contains(t, out.String(), "Agent")
		assert.Contains(t, out.String(), "claude-code")
		assert.Contains(t, out.String(), "Model")
	})
}

// An explicit --template wins over the coding-<harness> default, and the other
// create flags are sent with the agent.
func TestSandboxCreateAgentKeepsOtherFlags(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = &bytes.Buffer{}
		agentCreateBase(config)
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "my-template")
		config.Doit.Set(config.NS, doctl.ArgSandboxAgent, "opencode")
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{"A=1"})
		config.Doit.Set(config.NS, doctl.ArgSandboxWorkspaceID, "ws-1")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowHost, []string{"api.github.com"})

		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Create(gomock.Any()).DoAndReturn(func(r *godo.SandboxCreateRequest) (*do.Sandbox, error) {
			assert.Equal(t, "my-template", r.Template)
			assert.Equal(t, map[string]string{"A": "1"}, r.EnvVars)
			assert.Equal(t, "ws-1", r.WorkspaceID)
			require.NotNil(t, r.Network)
			assert.Equal(t, []string{"api.github.com"}, r.Network.AllowHosts)
			assert.Equal(t, "opencode", r.Agent.Harness)
			return &running, nil
		})
		require.NoError(t, RunSandboxCreate(config))
	})
}

func TestSandboxCreateAgentSpec(t *testing.T) {
	spec := filepath.Join(t.TempDir(), "agent.yaml")
	require.NoError(t, os.WriteFile(spec, []byte("harness: opencode\nmodel: mm\nsecrets:\n  K: V\nsize_slug: mars-4vcpu-8gb\n"), 0o600))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = &bytes.Buffer{}
		agentCreateBase(config)
		config.Doit.Set(config.NS, doctl.ArgSandboxAgentSpec, spec)

		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{
			Template: "coding-opencode",
			SizeSlug: "mars-2vcpu-4gb", // a --size given on the command line wins over the manifest
			Agent: &godo.SandboxAgent{
				Harness: "opencode",
				Model:   "mm",
				Secrets: map[string]godo.SandboxAgentSecret{"K": {Value: "V"}},
			},
		}).Return(&running, nil)
		require.NoError(t, RunSandboxCreate(config))
	})
}

func TestSandboxCreateAgentSpecRefusesKeyWithNoHome(t *testing.T) {
	spec := filepath.Join(t.TempDir(), "agent.yaml")
	require.NoError(t, os.WriteFile(spec, []byte("harness: opencode\nrepos: [a/b]\n"), 0o600))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		agentCreateBase(config)
		config.Doit.Set(config.NS, doctl.ArgSandboxAgentSpec, spec)
		err := RunSandboxCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), `"repos"`)
	})
}

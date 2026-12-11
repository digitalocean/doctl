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
	"bytes"
	"encoding/json"
	"testing"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
)

func agentTestSandboxes() do.Sandboxes {
	return do.Sandboxes{
		{Sandbox: &godo.Sandbox{ID: "sb-bare", State: godo.SandboxStateRunning}},
		{Sandbox: &godo.Sandbox{ID: "sb-agent", State: godo.SandboxStateRunning,
			Agent: &godo.SandboxAgent{Harness: "claude-code", Model: "claude-sonnet-4"}}},
	}
}

func TestSandboxDisplayerAgentColumns(t *testing.T) {
	d := &Sandbox{Sandboxes: agentTestSandboxes()}
	assert.Equal(t, []string{"ID", "Template", "State", "Size", "Created"}, d.Cols())
	assert.Equal(t, "Agent", d.ColMap()["Agent"])
	kv := d.KV()
	assert.Equal(t, "", kv[0]["Agent"])
	assert.Equal(t, "", kv[0]["Model"])
	assert.Equal(t, "claude-code", kv[1]["Agent"])
	assert.Equal(t, "claude-sonnet-4", kv[1]["Model"])
}

func TestSandboxDisplayerJSONIncludesAgent(t *testing.T) {
	var buf bytes.Buffer
	assert.NoError(t, (&Sandbox{Sandboxes: agentTestSandboxes()}).JSON(&buf))
	var got []map[string]any
	assert.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.NotContains(t, got[0], "agent")
	agent, ok := got[1]["agent"].(map[string]any)
	assert.True(t, ok)
	assert.Equal(t, "claude-code", agent["harness"])
	assert.Equal(t, "claude-sonnet-4", agent["model"])
	assert.NotContains(t, agent, "secrets")
}

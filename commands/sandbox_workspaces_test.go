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
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testSandboxWorkspaceID = "44444444-5555-4666-8777-888888888888"

func testSandboxWorkspace(state godo.SandboxWorkspaceState) do.SandboxWorkspace {
	return do.SandboxWorkspace{SandboxWorkspace: &godo.SandboxWorkspace{
		ID:                testSandboxWorkspaceID,
		Name:              "my-workspace",
		SizeLimitGiB:      10,
		State:             state,
		AttachedSandboxID: testSnapSboxID,
		CreatedAt:         godo.Timestamp{Time: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)},
	}}
}

func TestSandboxWorkspaceCommandNames(t *testing.T) {
	cmd := Sandbox()
	var ws *Command
	for _, sub := range cmd.Commands() {
		if sub.Name() == "workspace" {
			ws = &Command{Command: sub}
		}
	}
	require.NotNil(t, ws, "doctl sandbox workspace")
	assert.Equal(t, []string{"workspaces", "ws"}, ws.Aliases)
	assertCommandNames(t, ws, "create", "delete", "get", "list")
}

func TestSandboxWorkspaceCreate(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxWorkspaceSizeGiB, 10)
		config.Doit.Set(config.NS, doctl.ArgSandboxSnapshotName, "my-workspace")
		creating := testSandboxWorkspace(godo.SandboxWorkspaceStateCreating)
		tm.sandboxes.EXPECT().CreateWorkspace(&godo.SandboxWorkspaceCreateRequest{Name: "my-workspace", SizeLimitGiB: 10}).
			Return(&creating, nil)
		require.NoError(t, RunSandboxWorkspaceCreate(config))
	})
}

func TestSandboxWorkspaceCreateValidatesBeforeCalling(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxSnapshotName, "")
		for _, n := range []int{0, -1, 101} {
			config.Doit.Set(config.NS, doctl.ArgSandboxWorkspaceSizeGiB, n)
			assert.ErrorContains(t, RunSandboxWorkspaceCreate(config), "between 1 and 100", n)
		}
		config.Args = []string{"x"}
		assert.Error(t, RunSandboxWorkspaceCreate(config))
	})
}

func TestSandboxWorkspaceCreateBounds(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxSnapshotName, "")
		avail := testSandboxWorkspace(godo.SandboxWorkspaceStateCreating)
		for _, n := range []int{1, 100} {
			config.Doit.Set(config.NS, doctl.ArgSandboxWorkspaceSizeGiB, n)
			tm.sandboxes.EXPECT().CreateWorkspace(&godo.SandboxWorkspaceCreateRequest{SizeLimitGiB: n}).Return(&avail, nil)
			require.NoError(t, RunSandboxWorkspaceCreate(config))
		}
	})
}

func TestSandboxWorkspaceListGetAndDelete(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		avail := testSandboxWorkspace(godo.SandboxWorkspaceStateAvailable)

		config.Doit.Set(config.NS, doctl.ArgSandboxState, "")
		config.Doit.Set(config.NS, doctl.ArgSandboxWorkspacePageSize, 0)
		tm.sandboxes.EXPECT().ListWorkspaces(godo.SandboxWorkspaceState(""), 0).Return(do.SandboxWorkspaces{avail}, nil)
		require.NoError(t, RunSandboxWorkspaceList(config))

		config.Doit.Set(config.NS, doctl.ArgSandboxState, "available")
		config.Doit.Set(config.NS, doctl.ArgSandboxWorkspacePageSize, 5)
		tm.sandboxes.EXPECT().ListWorkspaces(godo.SandboxWorkspaceStateAvailable, 5).Return(do.SandboxWorkspaces{avail}, nil)
		require.NoError(t, RunSandboxWorkspaceList(config))

		config.Doit.Set(config.NS, doctl.ArgSandboxState, "bogus")
		assert.ErrorContains(t, RunSandboxWorkspaceList(config), "--state")
		config.Doit.Set(config.NS, doctl.ArgSandboxState, "")
		config.Doit.Set(config.NS, doctl.ArgSandboxWorkspacePageSize, -1)
		assert.ErrorContains(t, RunSandboxWorkspaceList(config), "--page-size")

		config.Args = []string{testSandboxWorkspaceID}
		tm.sandboxes.EXPECT().GetWorkspace(testSandboxWorkspaceID).Return(&avail, nil)
		require.NoError(t, RunSandboxWorkspaceGet(config))

		config.Args = nil
		assert.Error(t, RunSandboxWorkspaceGet(config))
		config.Args = []string{"x"}
		assert.Error(t, RunSandboxWorkspaceList(config))
	})
}

func TestSandboxWorkspaceDelete(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{"w-1", "w-2", "w-3"}
		config.Doit.Set(config.NS, doctl.ArgForce, true)
		tm.sandboxes.EXPECT().DeleteWorkspace("w-1").Return(nil)
		tm.sandboxes.EXPECT().DeleteWorkspace("w-2").Return(errors.New("boom"))

		err := RunSandboxWorkspaceDelete(config)
		assert.ErrorContains(t, err, "w-2")
		assert.ErrorContains(t, err, "boom")

		config.Args = nil
		assert.Error(t, RunSandboxWorkspaceDelete(config))
	})
}

func TestSandboxWorkspaceDisplay(t *testing.T) {
	d := displayers.SandboxWorkspace{Workspaces: do.SandboxWorkspaces{testSandboxWorkspace(godo.SandboxWorkspaceStateAttached)}}
	assert.Equal(t, []string{"ID", "Name", "SizeGiB", "State", "AttachedSandbox", "LastSaved", "Created"}, d.Cols())
	assert.Equal(t, []map[string]any{{
		"ID":              testSandboxWorkspaceID,
		"Name":            "my-workspace",
		"SizeGiB":         10,
		"State":           "attached",
		"AttachedSandbox": testSnapSboxID,
		"LastSaved":       "",
		"Created":         "2026-11-20T12:00:00Z",
	}}, d.KV())
}

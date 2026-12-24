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
	"errors"
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
)

const testSandboxID = "01a0ef1a-d873-793d-ae6a-5dd6239be62a"

func testSandbox(state godo.SandboxState) do.Sandbox {
	return do.Sandbox{Sandbox: &godo.Sandbox{
		ID:        testSandboxID,
		Template:  "coding-base",
		State:     state,
		SizeSlug:  "mars-2vcpu-4gb",
		CreatedAt: godo.Timestamp{Time: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)},
	}}
}

func TestSandboxCommands(t *testing.T) {
	cmd := Sandbox()
	assert.NotNil(t, cmd)
	assertCommandNames(t, cmd, "command", "create", "delete", "exec", "execs", "files", "fork", "get", "ingress", "list", "metrics", "pause", "resume", "rollback", "snapshot", "template", "trigger", "workspace")
	assert.Equal(t, "sandbox", cmd.Use)
	assert.Equal(t, []string{"sandboxes", "sb"}, cmd.Aliases)
}

func TestSandboxSubcommandAliases(t *testing.T) {
	want := map[string]string{
		"workspace": "ws",
		"snapshot":  "snap",
		"template":  "tpl",
		"command":   "cmd",
	}
	cmd := Sandbox().Command
	for name, alias := range want {
		found, _, err := cmd.Find([]string{alias})
		assert.NoError(t, err, alias)
		assert.Equal(t, name, found.Name(), "alias %q", alias)
	}
}

func TestSandboxCreateWithDefaults(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "coding-base")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, true)

		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{
			Template: "coding-base",
			SizeSlug: "mars-2vcpu-4gb",
		}).Return(&running, nil)

		assert.NoError(t, RunSandboxCreate(config))
	})
}

func TestSandboxCreateWithOptions(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		off := false
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "other")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "s-1vcpu-2gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, false)
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{"A=1", "B=x=y,z"})

		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{
			Template:            "other",
			SizeSlug:            "s-1vcpu-2gb",
			AllowInternetAccess: &off,
			EnvVars:             map[string]string{"A": "1", "B": "x=y,z"},
		}).Return(&running, nil)

		assert.NoError(t, RunSandboxCreate(config))
	})
}

func TestSandboxCreateRestoreAndNetwork(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "coding-base")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, true)
		config.Doit.Set(config.NS, doctl.ArgSandboxRestoreFromSnapshot, "snap-1")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowHost, []string{"api.github.com", "*.example.com"})
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowIP, []string{"203.0.113.10"})
		config.Doit.Set(config.NS, doctl.ArgSandboxVPCUUID, "vpc-1")
		config.Doit.Set(config.NS, doctl.ArgSandboxSubnetUUID, "subnet-1")

		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{
			Template:              "coding-base",
			SizeSlug:              "mars-2vcpu-4gb",
			RestoreFromSnapshotID: "snap-1",
			Network: &godo.SandboxNetwork{
				AllowHosts: []string{"api.github.com", "*.example.com"},
				AllowIPs:   []string{"203.0.113.10"},
				VPCUUID:    "vpc-1",
				SubnetUUID: "subnet-1",
			},
		}).Return(&running, nil)

		assert.NoError(t, RunSandboxCreate(config))
	})
}

func TestSandboxCreateWithWorkspace(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "coding-base")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, true)
		config.Doit.Set(config.NS, doctl.ArgSandboxWorkspaceID, "ws-1")

		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{
			Template:    "coding-base",
			SizeSlug:    "mars-2vcpu-4gb",
			WorkspaceID: "ws-1",
		}).Return(&running, nil)
		assert.NoError(t, RunSandboxCreate(config))

		config.Doit.Set(config.NS, doctl.ArgSandboxRestoreFromSnapshot, "snap-1")
		assert.ErrorContains(t, RunSandboxCreate(config), "--workspace-id cannot be used with --restore-from-snapshot")
		config.Doit.Set(config.NS, doctl.ArgSandboxRestoreFromSnapshot, "")
		config.Doit.Set(config.NS, doctl.ArgSandboxMount, []string{"path=/workspace/d;bucket=b;endpoint=https://x;access-key=a;secret-key=s"})
		assert.ErrorContains(t, RunSandboxCreate(config), "--workspace-id cannot be used with --mount")
	})
}

func TestSandboxCreateRejectsBadRestoreAndNetwork(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "coding-base")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, true)

		config.Doit.Set(config.NS, doctl.ArgSandboxRestoreFromSnapshot, "snap-1")
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{"A=1"})
		assert.ErrorContains(t, RunSandboxCreate(config), "--env cannot be used")
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{})
		config.Doit.Set(config.NS, doctl.ArgSandboxMount, []string{"path=/workspace/d;bucket=b;endpoint=https://x;access-key=a;secret-key=s"})
		assert.ErrorContains(t, RunSandboxCreate(config), "--mount cannot be used")
		config.Doit.Set(config.NS, doctl.ArgSandboxMount, []string{})
		config.Doit.Set(config.NS, doctl.ArgSandboxRestoreFromSnapshot, "")
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{})

		config.Doit.Set(config.NS, doctl.ArgSandboxSubnetUUID, "subnet-1")
		assert.ErrorContains(t, RunSandboxCreate(config), "--subnet-uuid")
		config.Doit.Set(config.NS, doctl.ArgSandboxSubnetUUID, "")

		config.Doit.Set(config.NS, doctl.ArgSandboxAllowHost, []string{"a.example.com"})
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, false)
		assert.ErrorContains(t, RunSandboxCreate(config), "cannot be combined")
	})
}

func TestSandboxCreateValidatesBeforeCalling(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, " ")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		assert.Error(t, RunSandboxCreate(config))

		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "coding-base")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "")
		assert.Error(t, RunSandboxCreate(config))

		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{"NOEQUALS"})
		assert.ErrorContains(t, RunSandboxCreate(config), "KEY=VALUE")

		config.Args = []string{"extra"}
		assert.Error(t, RunSandboxCreate(config))
	})
}

func TestSandboxCreateReturnsAPIErrors(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "nope")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, true)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{Template: "nope", SizeSlug: "mars-2vcpu-4gb"}).
			Return(nil, errors.New("Template not found."))

		assert.ErrorContains(t, RunSandboxCreate(config), "Template not found.")
	})
}

func TestSandboxList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		list := do.Sandboxes{testSandbox(godo.SandboxStateRunning), testSandbox(godo.SandboxStatePaused)}
		tm.sandboxes.EXPECT().List(godo.SandboxState("")).Return(list, nil)

		assert.NoError(t, RunSandboxList(config))
	})
}

func TestSandboxListFiltersByState(t *testing.T) {
	cases := map[string]godo.SandboxState{
		"running":               godo.SandboxStateRunning,
		"PAUSED":                godo.SandboxStatePaused,
		"creating":              godo.SandboxStateCreating,
		"SANDBOX_STATE_RUNNING": godo.SandboxStateRunning,
	}
	for flag, want := range cases {
		flag, want := flag, want
		t.Run(flag, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				config.Doit.Set(config.NS, doctl.ArgSandboxState, flag)
				tm.sandboxes.EXPECT().List(want).Return(do.Sandboxes{}, nil)

				assert.NoError(t, RunSandboxList(config))
			})
		})
	}
}

func TestSandboxListRejectsAnUnknownState(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxState, "deleted")

		assert.ErrorContains(t, RunSandboxList(config), "running, paused or creating")
	})
}

func TestSandboxGet(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Get(testSandboxID).Return(&running, nil)
		config.Args = []string{testSandboxID}

		assert.NoError(t, RunSandboxGet(config))
	})
}

func TestSandboxPauseAndResume(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		paused := testSandbox(godo.SandboxStatePaused)
		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Pause(testSandboxID).Return(&paused, nil)
		tm.sandboxes.EXPECT().Resume(testSandboxID).Return(&running, nil)
		config.Args = []string{testSandboxID}

		assert.NoError(t, RunSandboxPause(config))
		assert.NoError(t, RunSandboxResume(config))
	})
}

func TestSandboxRollbackAndFork(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Rollback(testSandboxID, "snap-1", "").Return(&running, nil)
		tm.sandboxes.EXPECT().Fork(testSandboxID, 2, "").Return(&godo.SandboxForkResponse{Forks: []godo.SandboxForkResult{
			{Sandbox: &godo.SandboxFork{ID: "sb-2", State: godo.SandboxStateRunning, SnapshotID: "snap-9"}},
			{Error: &godo.SandboxForkError{ID: "too_many_requests", Message: "The team is at its sandbox limit."}},
		}}, nil)
		config.Args = []string{testSandboxID}

		config.Doit.Set(config.NS, doctl.ArgSandboxRollbackSnapshot, "snap-1")
		assert.NoError(t, RunSandboxRollback(config))

		config.Doit.Set(config.NS, doctl.ArgSandboxForkCount, 2)
		assert.NoError(t, RunSandboxFork(config))
	})
}

func TestSandboxRollbackAndForkValidate(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID}
		config.Doit.Set(config.NS, doctl.ArgSandboxRollbackSnapshot, " ")
		assert.ErrorContains(t, RunSandboxRollback(config), "--snapshot-id")
		for _, n := range []int{0, 5} {
			config.Doit.Set(config.NS, doctl.ArgSandboxForkCount, n)
			assert.ErrorContains(t, RunSandboxFork(config), "--count")
		}
		config.Args = nil
		assert.Error(t, RunSandboxRollback(config))
		assert.Error(t, RunSandboxFork(config))
	})
}

func TestSandboxCreateWithMounts(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "coding-base")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, true)
		config.Doit.Set(config.NS, doctl.ArgSandboxMount, []string{
			"path=/workspace/data;bucket=my-bucket;prefix=data/2026;endpoint=https://nyc3.digitaloceanspaces.com;access-key=AK;secret-key=SK;read-only",
		})

		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{
			Template: "coding-base",
			SizeSlug: "mars-2vcpu-4gb",
			Mounts: []godo.SandboxMount{{
				Path: "/workspace/data", Bucket: "my-bucket", Prefix: "data/2026",
				Endpoint: "https://nyc3.digitaloceanspaces.com", ReadOnly: true, AccessKey: "AK", SecretKey: "SK",
			}},
		}).Return(&running, nil)
		assert.NoError(t, RunSandboxCreate(config))
	})
}

func TestParseSandboxMountsRejectsBadValues(t *testing.T) {
	ok := "path=/workspace/d;bucket=b;endpoint=https://x;access-key=a;secret-key=s"
	for name, v := range map[string]string{
		"unknown key":       ok + ";color=red",
		"missing bucket":    "path=/workspace/d;endpoint=https://x;access-key=a;secret-key=s",
		"outside workspace": "path=/data;bucket=b;endpoint=https://x;access-key=a;secret-key=s",
		"http endpoint":     "path=/workspace/d;bucket=b;endpoint=http://x;access-key=a;secret-key=s",
		"bucket with path":  "path=/workspace/d;bucket=b/p;endpoint=https://x;access-key=a;secret-key=s",
		"bad read-only":     ok + ";read-only=maybe",
	} {
		_, err := parseSandboxMounts([]string{v})
		assert.Error(t, err, name)
	}
	got, err := parseSandboxMounts([]string{ok + ";read-only=false"})
	assert.NoError(t, err)
	assert.False(t, got[0].ReadOnly)
	_, err = parseSandboxMounts(make([]string, 9))
	assert.Error(t, err)
}

func TestSandboxCommandsNeedExactlyOneID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		for _, run := range []CmdRunner{RunSandboxGet, RunSandboxPause, RunSandboxResume} {
			config.Args = nil
			assert.Error(t, run(config))
			config.Args = []string{"a", "b"}
			assert.Error(t, run(config))
		}
	})
}

func TestSandboxDeleteWithForce(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.sandboxes.EXPECT().Delete("sb-1").Return(nil)
		tm.sandboxes.EXPECT().Delete("sb-2").Return(nil)
		config.Args = []string{"sb-1", "sb-2"}
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		assert.NoError(t, RunSandboxDelete(config))
	})
}

func TestSandboxDeleteContinuesAfterFailureAndReportsIt(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.sandboxes.EXPECT().Delete("sb-1").Return(nil)
		tm.sandboxes.EXPECT().Delete("bogus").Return(errors.New("not found"))
		tm.sandboxes.EXPECT().Delete("sb-3").Return(nil)
		config.Args = []string{"sb-1", "bogus", "sb-3"}
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		err := RunSandboxDelete(config)
		assert.ErrorContains(t, err, "bogus")
		assert.ErrorContains(t, err, "not found")
	})
}

func TestSandboxDeleteNeedsAnID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		assert.Error(t, RunSandboxDelete(config))
	})
}

func TestSandboxDisplay(t *testing.T) {
	sb := displayers.Sandbox{Sandboxes: do.Sandboxes{testSandbox(godo.SandboxStatePaused)}}

	kv := sb.KV()
	assert.Equal(t, []map[string]any{{
		"ID":       testSandboxID,
		"Template": "coding-base",
		"State":    "paused",
		"Size":     "mars-2vcpu-4gb",
		"Created":  "2026-11-20T12:00:00Z",
		"Agent":    "",
		"Model":    "",
	}}, kv)
	assert.Equal(t, []string{"ID", "Template", "State", "Size", "Created"}, sb.Cols())
	assert.Equal(t, "Created At", sb.ColMap()["Created"])

	// JSON keeps the API values, so scripts do not depend on the table's wording.
	var buf bytes.Buffer
	assert.NoError(t, sb.JSON(&buf))
	assert.Contains(t, buf.String(), `"state": "SANDBOX_STATE_PAUSED"`)
	assert.Contains(t, buf.String(), `"sandbox_id": "`+testSandboxID+`"`)
}

func TestSandboxStateFormatting(t *testing.T) {
	assert.Equal(t, "running", displayers.FormatSandboxState(godo.SandboxStateRunning))
	assert.Equal(t, "creating", displayers.FormatSandboxState(godo.SandboxStateCreating))
	assert.Equal(t, "unspecified", displayers.FormatSandboxState(godo.SandboxStateUnspecified))
	assert.Equal(t, "", displayers.FormatSandboxState(""))
}

// `doctl sandbox` used to be an alias of `doctl serverless`. The Sandboxes
// command owns that name now, and serverless must not shadow it.
func TestSandboxNameIsOnlyOwnedBySandboxes(t *testing.T) {
	assert.NotContains(t, Serverless().Aliases, "sandbox")
	assert.NotContains(t, Serverless().Aliases, "sandboxes")
	assert.Equal(t, []string{"sbx", "sls"}, Serverless().Aliases)

	root := &cobra.Command{Use: "doctl"}
	root.AddCommand(Serverless().Command, Sandbox().Command)
	for _, name := range []string{"sandbox", "sandboxes"} {
		found, _, err := root.Find([]string{name})
		assert.NoError(t, err)
		assert.Equal(t, "sandbox", found.Name(), "doctl %s", name)
	}
	for _, name := range []string{"serverless", "sls", "sbx"} {
		found, _, err := root.Find([]string{name})
		assert.NoError(t, err)
		assert.Equal(t, "serverless", found.Name(), "doctl %s", name)
	}
}

func TestSandboxIdempotencyKeyFlags(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		running := testSandbox(godo.SandboxStateRunning)
		tm.sandboxes.EXPECT().Rollback(testSandboxID, "snap-1", "key-r").Return(&running, nil)
		tm.sandboxes.EXPECT().Fork(testSandboxID, 1, "key-f").Return(&godo.SandboxForkResponse{}, nil)
		tm.sandboxes.EXPECT().Create(&godo.SandboxCreateRequest{Template: "coding-base", SizeSlug: "mars-2vcpu-4gb", IdempotencyKey: "key-c"}).Return(&running, nil)
		avail := testSandboxWorkspace(godo.SandboxWorkspaceStateAvailable)
		tm.sandboxes.EXPECT().CreateWorkspace(&godo.SandboxWorkspaceCreateRequest{SizeLimitGiB: 1, IdempotencyKey: "key-w"}).Return(&avail, nil)

		config.Args = []string{testSandboxID}
		config.Doit.Set(config.NS, doctl.ArgSandboxIdempotencyKey, "key-r")
		config.Doit.Set(config.NS, doctl.ArgSandboxRollbackSnapshot, "snap-1")
		assert.NoError(t, RunSandboxRollback(config))
		config.Doit.Set(config.NS, doctl.ArgSandboxIdempotencyKey, "key-f")
		config.Doit.Set(config.NS, doctl.ArgSandboxForkCount, 1)
		assert.NoError(t, RunSandboxFork(config))

		config.Args = nil
		config.Doit.Set(config.NS, doctl.ArgSandboxIdempotencyKey, "key-c")
		config.Doit.Set(config.NS, doctl.ArgSandboxTemplate, "coding-base")
		config.Doit.Set(config.NS, doctl.ArgSizeSlug, "mars-2vcpu-4gb")
		config.Doit.Set(config.NS, doctl.ArgSandboxAllowInternetAccess, true)
		assert.NoError(t, RunSandboxCreate(config))
		config.Doit.Set(config.NS, doctl.ArgSandboxIdempotencyKey, "key-w")
		config.Doit.Set(config.NS, doctl.ArgSandboxWorkspaceSizeGiB, 1)
		assert.NoError(t, RunSandboxWorkspaceCreate(config))
	})
}

func TestSandboxGetAndListShowAgent(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		bare := testSandbox(godo.SandboxStateRunning)
		withAgent := testSandbox(godo.SandboxStateRunning)
		withAgent.Agent = &godo.SandboxAgent{Harness: "claude-code", Model: "claude-sonnet-4"}
		tm.sandboxes.EXPECT().Get(testSandboxID).Return(&withAgent, nil)
		tm.sandboxes.EXPECT().List(godo.SandboxState("")).Return(do.Sandboxes{bare, withAgent}, nil)
		config.Args = []string{testSandboxID}

		assert.NoError(t, RunSandboxGet(config))
		config.Args = nil
		assert.NoError(t, RunSandboxList(config))
	})
}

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
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const (
	testUpgradeSessionID = "sess_abc123"
	testUpgradeConfigID  = "cfg_new"
	testUpgradeID        = "upg_01"
)

func testSessionUpgrade(state godo.HostedAgentSessionUpgradeState) *godo.HostedAgentSessionUpgrade {
	return &godo.HostedAgentSessionUpgrade{
		UpgradeID:    testUpgradeID,
		SessionID:    testUpgradeSessionID,
		FromConfigID: "cfg_old",
		ToConfigID:   testUpgradeConfigID,
		FromTemplate: "claude-code",
		ToTemplate:   "claude-code-v2",
		When:         godo.HostedAgentSessionUpgradeWhenImmediate,
		State:        state,
	}
}

func TestAgentsUpgradeCommandTree(t *testing.T) {
	cmd := Agents()
	found, rest, err := cmd.Find([]string{"upgrade", "get"})
	require.NoError(t, err)
	assert.Equal(t, "get", found.Name())
	assert.Empty(t, rest)
	assert.NotNil(t, found.Flags().Lookup("format"))

	found, _, err = cmd.Find([]string{"upgrade"})
	require.NoError(t, err)
	for _, flag := range []string{doctl.ArgAgentToConfig, doctl.ArgAgentUpgradeWhen, doctl.ArgForce, doctl.ArgAgentUpgradeWait, doctl.ArgAgentWaitTimeout} {
		assert.NotNil(t, found.Flags().Lookup(flag), "upgrade --%s", flag)
	}
}

func TestRunAgentsUpgrade(t *testing.T) {
	textOutput(t)
	prev := sessionUpgradePollInterval
	sessionUpgradePollInterval = time.Millisecond
	t.Cleanup(func() { sessionUpgradePollInterval = prev })

	tests := []struct {
		name    string
		flags   map[string]any
		setup   func(tm *tcMocks)
		wantErr string
		wantOut []string
	}{
		{
			name: "starts an immediate upgrade without waiting",
			setup: func(tm *tcMocks) {
				tm.hostedAgents.EXPECT().
					UpgradeSession(testUpgradeSessionID, &godo.HostedAgentSessionUpgradeRequest{
						ToConfigID: testUpgradeConfigID,
						When:       godo.HostedAgentSessionUpgradeWhenImmediate,
					}).
					Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStatePending), nil)
			},
			wantOut: []string{"Upgrade started", testUpgradeID, "claude-code → claude-code-v2", "upgrade get"},
		},
		{
			name:  "sends next_resume and force",
			flags: map[string]any{doctl.ArgAgentUpgradeWhen: "next_resume", doctl.ArgForce: true},
			setup: func(tm *tcMocks) {
				tm.hostedAgents.EXPECT().
					UpgradeSession(testUpgradeSessionID, &godo.HostedAgentSessionUpgradeRequest{
						ToConfigID: testUpgradeConfigID,
						When:       godo.HostedAgentSessionUpgradeWhenNextResume,
						Force:      true,
					}).
					Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStatePending), nil)
			},
			wantOut: []string{"Upgrade started"},
		},
		{
			name:  "waits until the upgrade succeeds",
			flags: map[string]any{doctl.ArgAgentUpgradeWait: true},
			setup: func(tm *tcMocks) {
				tm.hostedAgents.EXPECT().UpgradeSession(testUpgradeSessionID, gomock.Any()).
					Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStatePending), nil)
				tm.hostedAgents.EXPECT().GetSessionUpgrade(testUpgradeSessionID, testUpgradeID).
					Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStateRunning), nil)
				tm.hostedAgents.EXPECT().GetSessionUpgrade(testUpgradeSessionID, testUpgradeID).
					Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStateSucceeded), nil)
			},
			wantOut: []string{"Upgrade succeeded"},
		},
		{
			name:  "wait reports a failed upgrade as an error",
			flags: map[string]any{doctl.ArgAgentUpgradeWait: true},
			setup: func(tm *tcMocks) {
				failed := testSessionUpgrade(godo.HostedAgentSessionUpgradeStateFailed)
				failed.ErrorMessage = "target WORKLOAD_CMD differs"
				tm.hostedAgents.EXPECT().UpgradeSession(testUpgradeSessionID, gomock.Any()).
					Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStateRunning), nil)
				tm.hostedAgents.EXPECT().GetSessionUpgrade(testUpgradeSessionID, testUpgradeID).Return(failed, nil)
			},
			wantErr: "failed: target WORKLOAD_CMD differs",
		},
		{
			name:  "wait reports a rolled back upgrade as an error",
			flags: map[string]any{doctl.ArgAgentUpgradeWait: true},
			setup: func(tm *tcMocks) {
				tm.hostedAgents.EXPECT().UpgradeSession(testUpgradeSessionID, gomock.Any()).
					Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStateRolledBack), nil)
			},
			wantErr: "rolled_back: no error message was returned",
		},
		{
			name:  "wait gives up at the timeout",
			flags: map[string]any{doctl.ArgAgentUpgradeWait: true, doctl.ArgAgentWaitTimeout: 1},
			setup: func(tm *tcMocks) {
				tm.hostedAgents.EXPECT().UpgradeSession(testUpgradeSessionID, gomock.Any()).
					Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStatePending), nil)
				tm.hostedAgents.EXPECT().GetSessionUpgrade(testUpgradeSessionID, testUpgradeID).
					Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStateRunning), nil).AnyTimes()
			},
			wantErr: "timed out waiting for upgrade",
		},
		{
			name:    "wait is refused with next_resume",
			flags:   map[string]any{doctl.ArgAgentUpgradeWait: true, doctl.ArgAgentUpgradeWhen: "next_resume"},
			wantErr: "cannot be used with --when next_resume",
		},
		{
			name:    "unknown when is refused before any request",
			flags:   map[string]any{doctl.ArgAgentUpgradeWhen: "tomorrow"},
			wantErr: `invalid --when "tomorrow"`,
		},
		{
			name: "server error is returned",
			setup: func(tm *tcMocks) {
				tm.hostedAgents.EXPECT().UpgradeSession(testUpgradeSessionID, gomock.Any()).
					Return(nil, assert.AnError)
			},
			wantErr: assert.AnError.Error(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				if tt.setup != nil {
					tt.setup(tm)
				}
				var buf bytes.Buffer
				config.Out = &buf
				config.Args = []string{testUpgradeSessionID}
				config.Doit.Set(config.NS, doctl.ArgAgentToConfig, testUpgradeConfigID)
				for k, v := range tt.flags {
					config.Doit.Set(config.NS, k, v)
				}

				err := RunAgentsUpgrade(config)
				if tt.wantErr != "" {
					require.Error(t, err)
					assert.Contains(t, err.Error(), tt.wantErr)
					return
				}
				require.NoError(t, err)
				for _, want := range tt.wantOut {
					assert.Contains(t, buf.String(), want)
				}
			})
		})
	}
}

func TestRunAgentsUpgrade_ResolvesConfigName(t *testing.T) {
	textOutput(t)
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().ListAgentConfigs(gomock.Any()).
			Return([]godo.HostedAgentConfigSummary{{ID: "cfg_by_name", Name: "my-config-v2"}}, "", nil)
		tm.hostedAgents.EXPECT().
			UpgradeSession(testUpgradeSessionID, &godo.HostedAgentSessionUpgradeRequest{
				ToConfigID: "cfg_by_name",
				When:       godo.HostedAgentSessionUpgradeWhenImmediate,
			}).
			Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStatePending), nil)

		var buf bytes.Buffer
		config.Out = &buf
		config.Args = []string{testUpgradeSessionID}
		config.Doit.Set(config.NS, doctl.ArgAgentToConfig, "my-config-v2")

		require.NoError(t, RunAgentsUpgrade(config))
	})
}

func TestRunAgentsUpgrade_Args(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{name: "missing session", args: nil},
		{name: "extra argument", args: []string{"a", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				config.Args = tt.args
				require.Error(t, RunAgentsUpgrade(config))
			})
		})
	}
}

func TestRunAgentsUpgradeGet(t *testing.T) {
	textOutput(t)

	t.Run("prints the upgrade card", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			failed := testSessionUpgrade(godo.HostedAgentSessionUpgradeStateFailed)
			failed.ErrorMessage = "boom"
			tm.hostedAgents.EXPECT().GetSessionUpgrade(testUpgradeSessionID, testUpgradeID).Return(failed, nil)

			var buf bytes.Buffer
			config.Out = &buf
			config.Args = []string{testUpgradeSessionID, testUpgradeID}

			require.NoError(t, RunAgentsUpgradeGet(config))
			out := buf.String()
			assert.Contains(t, out, testUpgradeID)
			assert.Contains(t, out, "failed")
			assert.Contains(t, out, "boom")
			assert.NotContains(t, out, "Upgrade started")
		})
	})

	t.Run("format selects columns", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.hostedAgents.EXPECT().GetSessionUpgrade(testUpgradeSessionID, testUpgradeID).
				Return(testSessionUpgrade(godo.HostedAgentSessionUpgradeStateSucceeded), nil)

			var buf bytes.Buffer
			config.Out = &buf
			config.Args = []string{testUpgradeSessionID, testUpgradeID}
			config.Doit.Set(config.NS, doctl.ArgFormat, "UpgradeID")
			config.Doit.Set(config.NS, doctl.ArgNoHeader, true)

			require.NoError(t, RunAgentsUpgradeGet(config))
			assert.Equal(t, "upg_01\n", buf.String())
		})
	})

	t.Run("missing arguments", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Args = []string{testUpgradeSessionID}
			require.Error(t, RunAgentsUpgradeGet(config))
		})
	})
}

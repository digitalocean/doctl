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

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const testTriggerUUID = "01a0ef1a-d873-793d-ae6a-5dd6239be62a"

func TestSandboxTriggerCommand(t *testing.T) {
	var trigger *cobra.Command
	for _, c := range Sandbox().Commands() {
		if c.Name() == "trigger" {
			trigger = c
		}
	}
	require.NotNil(t, trigger)
	assert.Equal(t, []string{"triggers"}, trigger.Aliases)
	assertCommandNames(t, &Command{Command: trigger}, "cancel", "create", "delete", "executions", "ls", "pause", "providers", "resume", "rotate-secret")
	for _, name := range []string{"profile", "follow-latest"} {
		create, _, err := trigger.Find([]string{"create"})
		require.NoError(t, err)
		f := create.Flags().Lookup(name)
		require.NotNil(t, f)
		assert.True(t, f.Hidden)
	}
}

func TestSandboxTriggerCreateCronAgent(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			Create(gomock.Any()).
			DoAndReturn(func(req *godo.HostedAgentTriggerCreateRequest) (*do.HostedAgentTriggerCreateResult, error) {
				assert.Equal(t, "nightly-audit", req.Name)
				assert.Equal(t, godo.HostedAgentTriggerKindCron, req.Kind)
				assert.Equal(t, godo.HostedAgentTriggerSessionModeFresh, req.SessionMode)
				assert.Equal(t, "Audit it", req.PromptTemplate)
				assert.Equal(t, godo.HostedAgentTriggerOutputModeNone, req.Output.Mode)
				assert.Contains(t, req.SessionTemplate, "harness: opencode")
				require.NotNil(t, req.Cron)
				assert.Equal(t, "0 2 * * *", req.Cron.CronExpr)
				assert.Equal(t, "UTC", req.Cron.Timezone)
				return &do.HostedAgentTriggerCreateResult{Trigger: &do.HostedAgentTrigger{
					HostedAgentTrigger: &godo.HostedAgentTrigger{TriggerID: "tr_new", Name: "nightly-audit", Kind: godo.HostedAgentTriggerKindCron},
				}}, nil
			})
		config.Args = []string{"nightly-audit"}
		config.Doit.Set(config.NS, doctl.ArgSandboxTriggerCron, "0 2 * * *")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerTimezone, "UTC")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "Audit it")
		config.Doit.Set(config.NS, doctl.ArgSandboxTriggerAgent, "opencode")
		var buf bytes.Buffer
		config.Out = &buf
		require.NoError(t, RunSandboxTriggerCreate(config))
		assert.Contains(t, buf.String(), "tr_new")
	})
}

func TestSandboxTriggerCreateWebhookPrintsSecretOnce(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			Create(gomock.Any()).
			DoAndReturn(func(req *godo.HostedAgentTriggerCreateRequest) (*do.HostedAgentTriggerCreateResult, error) {
				assert.Equal(t, godo.HostedAgentTriggerKindWebhook, req.Kind)
				require.NotNil(t, req.Webhook)
				assert.Equal(t, godo.HostedAgentWebhookProviderGitHub, req.Webhook.Provider)
				return &do.HostedAgentTriggerCreateResult{
					WebhookSecret: "sec_once",
					Trigger: &do.HostedAgentTrigger{HostedAgentTrigger: &godo.HostedAgentTrigger{
						TriggerID: "tr_hook", Name: "pr-reviewer", Kind: godo.HostedAgentTriggerKindWebhook,
						Webhook: &godo.HostedAgentWebhookConfig{Provider: godo.HostedAgentWebhookProviderGitHub, WebhookURL: "https://example.test/hook"},
					}},
				}, nil
			})
		config.Args = []string{"pr-reviewer"}
		config.Doit.Set(config.NS, doctl.ArgSandboxTriggerWebhook, "GitHub")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "Review {{payload}}")
		config.Doit.Set(config.NS, doctl.ArgSandboxTriggerAgent, "opencode")
		var buf bytes.Buffer
		config.Out = &buf
		require.NoError(t, RunSandboxTriggerCreate(config))
		assert.Contains(t, buf.String(), "sec_once")
		assert.Contains(t, buf.String(), "https://example.test/hook")
	})
}

func TestSandboxTriggerCreateBoundSandbox(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			Create(gomock.Any()).
			DoAndReturn(func(req *godo.HostedAgentTriggerCreateRequest) (*do.HostedAgentTriggerCreateResult, error) {
				assert.Equal(t, godo.HostedAgentTriggerSessionModeReuse, req.SessionMode)
				assert.Equal(t, "sess_1", req.BoundSessionID)
				assert.Empty(t, req.SessionTemplate)
				assert.Equal(t, "Europe/Paris", req.Cron.Timezone)
				return &do.HostedAgentTriggerCreateResult{Trigger: &do.HostedAgentTrigger{
					HostedAgentTrigger: &godo.HostedAgentTrigger{TriggerID: "tr_b", Name: "docs-sync", Kind: godo.HostedAgentTriggerKindCron},
				}}, nil
			})
		config.Args = []string{"docs-sync"}
		config.Doit.Set(config.NS, doctl.ArgSandboxTriggerCron, "0 * * * *")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerTimezone, "Europe/Paris")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "Sync")
		config.Doit.Set(config.NS, doctl.ArgSandboxTriggerSandbox, "sess_1")
		config.Out = &bytes.Buffer{}
		require.NoError(t, RunSandboxTriggerCreate(config))
	})
}

func TestSandboxTriggerCreateRefusals(t *testing.T) {
	cases := []struct {
		name string
		set  map[string]any
		want string
	}{
		{"neither schedule", map[string]any{doctl.ArgAgentTriggerPrompt: "p", doctl.ArgSandboxTriggerAgent: "opencode"}, "--cron"},
		{"both schedules", map[string]any{doctl.ArgSandboxTriggerCron: "* * * * *", doctl.ArgSandboxTriggerWebhook: "custom", doctl.ArgAgentTriggerPrompt: "p"}, "not both"},
		{"bad provider", map[string]any{doctl.ArgSandboxTriggerWebhook: "bitbucket", doctl.ArgAgentTriggerPrompt: "p", doctl.ArgSandboxTriggerAgent: "opencode"}, "github, gitlab or custom"},
		{"no prompt", map[string]any{doctl.ArgSandboxTriggerCron: "* * * * *", doctl.ArgSandboxTriggerAgent: "opencode"}, "--prompt"},
		{"nothing to run", map[string]any{doctl.ArgSandboxTriggerCron: "* * * * *", doctl.ArgAgentTriggerPrompt: "p"}, "say what the trigger runs"},
		{"sandbox and agent", map[string]any{doctl.ArgSandboxTriggerCron: "* * * * *", doctl.ArgAgentTriggerPrompt: "p", doctl.ArgSandboxTriggerSandbox: "s", doctl.ArgSandboxTriggerAgent: "opencode"}, "not both"},
		{"profile", map[string]any{doctl.ArgSandboxTriggerCron: "* * * * *", doctl.ArgAgentTriggerPrompt: "p", doctl.ArgSandboxTriggerProfile: "pr-fixer"}, "not built yet"},
		{"follow latest", map[string]any{doctl.ArgSandboxTriggerCron: "* * * * *", doctl.ArgAgentTriggerPrompt: "p", doctl.ArgSandboxTriggerFollowLatest: true}, "not built yet"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				config.Args = []string{"t1"}
				for k, v := range tc.set {
					config.Doit.Set(config.NS, k, v)
				}
				err := RunSandboxTriggerCreate(config)
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.want)
			})
		})
	}
}

func TestSandboxTriggerPauseResolvesName(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		gomock.InOrder(
			tm.hostedAgentTriggers.EXPECT().List(gomock.Any()).Return([]do.HostedAgentTrigger{
				{HostedAgentTrigger: &godo.HostedAgentTrigger{TriggerID: "tr_other", Name: "other"}},
			}, "page2", nil),
			tm.hostedAgentTriggers.EXPECT().List(&godo.HostedAgentTriggerListOptions{PageToken: "page2"}).Return([]do.HostedAgentTrigger{
				{HostedAgentTrigger: &godo.HostedAgentTrigger{TriggerID: "tr_42", Name: "pr-reviewer"}},
			}, "", nil),
			tm.hostedAgentTriggers.EXPECT().
				Update("tr_42", &godo.HostedAgentTriggerUpdateRequest{Status: godo.HostedAgentTriggerStatusPaused}).
				Return(&do.HostedAgentTrigger{HostedAgentTrigger: &godo.HostedAgentTrigger{TriggerID: "tr_42", Name: "pr-reviewer", Status: godo.HostedAgentTriggerStatusPaused}}, nil),
		)
		config.Args = []string{"pr-reviewer"}
		config.Out = &bytes.Buffer{}
		require.NoError(t, withTriggerRef(RunAgentTriggersPause)(config))
	})
}

func TestSandboxTriggerUUIDIsNotLookedUp(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			Update(testTriggerUUID, &godo.HostedAgentTriggerUpdateRequest{Status: godo.HostedAgentTriggerStatusActive}).
			Return(&do.HostedAgentTrigger{HostedAgentTrigger: &godo.HostedAgentTrigger{TriggerID: testTriggerUUID, Status: godo.HostedAgentTriggerStatusActive}}, nil)
		config.Args = []string{testTriggerUUID}
		config.Out = &bytes.Buffer{}
		require.NoError(t, withTriggerRef(RunAgentTriggersResume)(config))
	})
}

func TestSandboxTriggerUnknownNameIsPassedAsID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().List(gomock.Any()).Return(nil, "", nil)
		tm.hostedAgentTriggers.EXPECT().Delete("tr_raw").Return(nil)
		config.Args = []string{"tr_raw"}
		config.Doit.Set(config.NS, doctl.ArgForce, true)
		config.Out = &bytes.Buffer{}
		require.NoError(t, withTriggerRef(RunAgentTriggersDelete)(config))
	})
}

func TestSandboxTriggerExecutionsAndCancel(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			ListExecutions(testTriggerUUID, gomock.Any()).
			Return([]do.HostedAgentTriggerExecution{{HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{ExecutionID: "exec_9"}}}, "", nil)
		tm.hostedAgentTriggers.EXPECT().
			Cancel(testTriggerUUID, "exec_9", false).
			Return(&do.HostedAgentTriggerExecution{HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{ExecutionID: "exec_9"}}, nil)
		var buf bytes.Buffer
		config.Out = &buf
		config.Args = []string{testTriggerUUID}
		require.NoError(t, withTriggerRef(RunAgentTriggersListExecutions)(config))
		assert.Contains(t, buf.String(), "exec_9")
		config.Args = []string{testTriggerUUID, "exec_9"}
		require.NoError(t, withTriggerRef(RunAgentTriggersCancelExecution)(config))
	})
}

func TestSandboxTriggerRotateSecretAndProviders(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			RotateSecret(testTriggerUUID, nil).
			Return(&do.HostedAgentTriggerRotateSecretResult{Secret: "sec_new", PreviousExpiresAt: "2026-12-10T12:05:00Z"}, nil)
		tm.hostedAgentTriggers.EXPECT().
			ListWebhookProviders().
			Return([]do.HostedAgentWebhookProvider{{HostedAgentWebhookProvider: &godo.HostedAgentWebhookProvider{Key: "github"}}}, nil)
		var buf bytes.Buffer
		config.Out = &buf
		config.Args = []string{testTriggerUUID}
		require.NoError(t, withTriggerRef(RunAgentTriggersRotateSecret)(config))
		assert.Contains(t, buf.String(), "sec_new")
		buf.Reset()
		config.Args = nil
		require.NoError(t, RunAgentTriggersListProviders(config))
		assert.Contains(t, buf.String(), "github")
	})
}

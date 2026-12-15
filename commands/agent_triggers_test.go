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
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	yaml "gopkg.in/yaml.v2"
)

func TestAgentTriggersCommand(t *testing.T) {
	cmd := AgentTriggers()
	assert.NotNil(t, cmd)
	assertCommandNames(t, cmd,
		"list", "create", "get", "update", "delete", "pause", "resume",
		"rotate-secret", "run", "list-executions", "get-execution", "cancel-execution",
		"get-by-session", "list-reusable-sessions", "list-providers",
	)
}

func TestAgentTriggersList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			List(&godo.HostedAgentTriggerListOptions{
				Kind:   godo.HostedAgentTriggerKindWebhook,
				Status: godo.HostedAgentTriggerStatusActive,
			}).
			Return([]do.HostedAgentTrigger{{
				HostedAgentTrigger: &godo.HostedAgentTrigger{
					TriggerID: "tr_1",
					Name:      "gh-ci",
					Kind:      godo.HostedAgentTriggerKindWebhook,
					Status:    godo.HostedAgentTriggerStatusActive,
				},
			}}, "", nil)

		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "webhook")
		config.Doit.Set(config.NS, doctl.ArgAgentStatus, "active")
		require.NoError(t, RunAgentTriggersList(config))
	})
}

func TestAgentTriggersCreateWebhook(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dir := t.TempDir()
		specPath := filepath.Join(dir, "agent.yaml")
		require.NoError(t, os.WriteFile(specPath, []byte("apiVersion: agents.digitalocean.com/v1alpha1\nkind: Agent\nspec:\n  runtime:\n    adapter: opencode\n"), 0o600))

		tm.hostedAgentTriggers.EXPECT().
			Create(gomock.Any()).
			DoAndReturn(func(req *godo.HostedAgentTriggerCreateRequest) (*do.HostedAgentTriggerCreateResult, error) {
				assert.Equal(t, godo.HostedAgentTriggerKindWebhook, req.Kind)
				assert.Equal(t, "gh-ci", req.Name)
				assert.Equal(t, godo.HostedAgentTriggerSessionModeFresh, req.SessionMode)
				assert.Equal(t, "run it", req.PromptTemplate)
				assert.Equal(t, godo.HostedAgentTriggerOutputModeNone, req.Output.Mode)
				assert.Contains(t, req.SessionTemplate, "kind: Agent")
				require.NotNil(t, req.Webhook)
				assert.Equal(t, godo.HostedAgentWebhookProviderGitHub, req.Webhook.Provider)
				return &do.HostedAgentTriggerCreateResult{
					WebhookSecret: "sec_once",
					Trigger: &do.HostedAgentTrigger{
						HostedAgentTrigger: &godo.HostedAgentTrigger{
							TriggerID: "tr_new",
							Name:      "gh-ci",
							Kind:      godo.HostedAgentTriggerKindWebhook,
							Webhook: &godo.HostedAgentWebhookConfig{
								Provider:   godo.HostedAgentWebhookProviderGitHub,
								WebhookURL: "https://api.digitalocean.com/v2/agents/triggers/tr_new/webhook",
							},
						},
					},
				}, nil
			})

		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "webhook")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "gh-ci")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "run it")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
		config.Doit.Set(config.NS, doctl.ArgAgentSpec, specPath)
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerProvider, "github")

		var buf bytes.Buffer
		config.Out = &buf
		require.NoError(t, RunAgentTriggersCreate(config))
		assert.Contains(t, buf.String(), "sec_once")
		assert.Contains(t, buf.String(), "https://api.digitalocean.com/v2/agents/triggers/tr_new/webhook")
		assert.Contains(t, buf.String(), "Trigger created")
	})
}

// --from-config on a trigger is a copy, not a link: the config's manifest lands
// in SessionTemplate exactly as --spec would have put it there.
func TestAgentTriggersCreate_FromConfigCopiesManifest(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			GetAgentConfig("cfg_abc123").
			Return(&godo.HostedAgentConfig{
				ID:       "cfg_abc123",
				Name:     "reviewer",
				Manifest: json.RawMessage(`{"agent":"opencode","repos":["adamdev/orders-api"]}`),
			}, nil)

		tm.hostedAgentTriggers.EXPECT().
			Create(gomock.Any()).
			DoAndReturn(func(req *godo.HostedAgentTriggerCreateRequest) (*do.HostedAgentTriggerCreateResult, error) {
				assert.Contains(t, req.SessionTemplate, "opencode")
				assert.Contains(t, req.SessionTemplate, "adamdev/orders-api")

				// The config's own server-held secrets never come back to a
				// client, so --secret has to supply the value here as well. On a
				// flat manifest that means a `secrets` mapping keyed by name,
				// whose bare string value is by definition a write-only
				// tenantSecret — which is why this no longer looks for the literal
				// "tenantSecret" the long form spells out.
				var doc struct {
					Secrets map[string]string `yaml:"secrets"`
				}
				require.NoError(t, yaml.Unmarshal([]byte(req.SessionTemplate), &doc))
				assert.Equal(t, "sk-ant-from-ci", doc.Secrets["ANTHROPIC_API_KEY"])
				return &do.HostedAgentTriggerCreateResult{
					Trigger: &do.HostedAgentTrigger{
						HostedAgentTrigger: &godo.HostedAgentTrigger{
							TriggerID: "tr_cfg",
							Name:      "nightly",
							Kind:      godo.HostedAgentTriggerKindCron,
						},
					},
				}, nil
			})

		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "cron")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "nightly")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "review open PRs")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerCronExpr, "0 9 * * *")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerTimezone, "UTC")
		config.Doit.Set(config.NS, doctl.ArgAgentFromConfig, "cfg_abc123")
		config.Doit.Set(config.NS, doctl.ArgAgentSecret, []string{"ANTHROPIC_API_KEY=sk-ant-from-ci"})

		var buf bytes.Buffer
		config.Out = &buf
		require.NoError(t, RunAgentTriggersCreate(config))
		assert.Contains(t, buf.String(), "Trigger created")
	})
}

// VULN-5833 regression: --from-config copies a server-held Agent Config
// manifest, so its ${VAR} references must never be resolved against the
// operator's local environment. One stored manifest carries both attack
// shapes: a reference to a variable that is set locally (expanding it would
// upload the local secret) and a reference to one that is unset (erroring on
// it would disclose an environment oracle; prompting for it would harvest a
// credential). Create and update share the builder, so both are covered.
func TestAgentTriggersFromConfigLeavesEnvRefsLiteral(t *testing.T) {
	const (
		setVar   = "DOCTL_VULN5833_SET_SENTINEL"
		setVal   = "DO-NOT-UPLOAD-LOCAL-SECRET"
		unsetVar = "DOCTL_VULN5833_UNSET_SENTINEL"
	)
	t.Setenv(setVar, setVal)
	// t.Setenv first so the pre-test value is restored afterwards; unset
	// after so the lookup sees the variable as absent, not empty-but-set.
	t.Setenv(unsetVar, "")
	require.NoError(t, os.Unsetenv(unsetVar))

	cfgManifest := json.RawMessage(`{"agent":"opencode","permissions":{"default":"deny"},"env":{` +
		`"LEAK":"${` + setVar + `}","PROBE":"${` + unsetVar + `}"}}`)

	// Tripwire: nothing in this test reaches a terminal prompt, so any call
	// means --from-config is consulting the operator interactively for a
	// name the server-held manifest chose.
	prevPrompt := promptEnvVarValue
	promptEnvVarValue = func(name string) (string, error) {
		t.Fatalf("--from-config must never prompt; prompted for %s", name)
		return "", nil
	}
	t.Cleanup(func() { promptEnvVarValue = prevPrompt })

	expectLiteralRefs := func(t *testing.T, template string) {
		t.Helper()
		assert.Contains(t, template, "${"+setVar+"}")
		assert.NotContains(t, template, setVal)
		assert.Contains(t, template, "${"+unsetVar+"}")
	}

	t.Run("create", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			expectTriggerConfig(t, tm, cfgManifest)
			tm.hostedAgentTriggers.EXPECT().
				Create(gomock.Any()).
				DoAndReturn(func(req *godo.HostedAgentTriggerCreateRequest) (*do.HostedAgentTriggerCreateResult, error) {
					expectLiteralRefs(t, req.SessionTemplate)
					return &do.HostedAgentTriggerCreateResult{
						Trigger: &do.HostedAgentTrigger{
							HostedAgentTrigger: &godo.HostedAgentTrigger{
								TriggerID: "tr_probe",
								Name:      "probe-create",
								Kind:      godo.HostedAgentTriggerKindCron,
							},
						},
					}, nil
				})

			config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "cron")
			config.Doit.Set(config.NS, doctl.ArgAgentName, "probe-create")
			config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
			config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "authorised security test")
			config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
			config.Doit.Set(config.NS, doctl.ArgAgentTriggerCronExpr, "0 9 * * *")
			config.Doit.Set(config.NS, doctl.ArgAgentTriggerTimezone, "UTC")
			config.Doit.Set(config.NS, doctl.ArgAgentFromConfig, "cfg_probe")

			config.Out = io.Discard
			require.NoError(t, RunAgentTriggersCreate(config))
		})
	})

	t.Run("update", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			expectTriggerConfig(t, tm, cfgManifest)
			tm.hostedAgentTriggers.EXPECT().
				Update("tr_1", gomock.Any()).
				DoAndReturn(func(_ string, req *godo.HostedAgentTriggerUpdateRequest) (*godo.HostedAgentTrigger, error) {
					expectLiteralRefs(t, req.SessionTemplate)
					return &godo.HostedAgentTrigger{
						TriggerID: "tr_1",
						Name:      "probe-update",
					}, nil
				})

			config.Args = []string{"tr_1"}
			config.Doit.Set(config.NS, doctl.ArgAgentFromConfig, "cfg_probe")
			config.Out = io.Discard
			require.NoError(t, RunAgentTriggersUpdate(config))
		})
	})
}

// --spec still expands from env; --secret fills its own slot only (VULN-5937).
func TestAgentTriggersCreate_SpecExpandsEnvAndNotFromSecret(t *testing.T) {
	const envVar = "DOCTL_SPEC_EXPANDED"
	t.Setenv(envVar, "from-the-environment")

	newTrigger := func(config *CmdConfig, specPath string) {
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "webhook")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "spec-probe")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "authorised security test")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
		config.Doit.Set(config.NS, doctl.ArgAgentSpec, specPath)
		config.Out = io.Discard
	}
	writeSpec := func(t *testing.T, body string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "agent.yaml")
		require.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}

	t.Run("expands from the process environment", func(t *testing.T) {
		specPath := writeSpec(t, "name: spec\nagent: opencode\npermissions:\n  default: deny\nenv:\n  FROM_ENV: ${"+envVar+"}\n")
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.hostedAgentTriggers.EXPECT().
				Create(gomock.Any()).
				DoAndReturn(func(req *godo.HostedAgentTriggerCreateRequest) (*do.HostedAgentTriggerCreateResult, error) {
					assert.Contains(t, req.SessionTemplate, "from-the-environment")
					assert.NotContains(t, req.SessionTemplate, "${"+envVar+"}")
					return &do.HostedAgentTriggerCreateResult{
						Trigger: &do.HostedAgentTrigger{HostedAgentTrigger: &godo.HostedAgentTrigger{
							TriggerID: "tr_spec", Name: "spec-probe", Kind: godo.HostedAgentTriggerKindWebhook,
						}},
					}, nil
				})
			newTrigger(config, specPath)
			require.NoError(t, RunAgentTriggersCreate(config))
		})
	})

	t.Run("rejects a reference outside its own slot", func(t *testing.T) {
		const slot = "DOCTL_SPEC_SECRET_SLOT"
		// Exported too: position, not missingness, is what refuses it.
		t.Setenv(slot, "ENVIRONMENT-VALUE-NOT-THE-SECRET")

		specPath := writeSpec(t, "name: spec\nagent: opencode\npermissions:\n  default: deny\nsecrets:\n  "+slot+": FROM-THE-FLAG\nenv:\n  FROM_SECRET: ${"+slot+"}\n")
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			// No Create expectation: refused before any request.
			newTrigger(config, specPath)
			err := RunAgentTriggersCreate(config)
			require.Error(t, err)
			assert.Contains(t, err.Error(), slot)
		})
	})

	// Name supplied only via --secret must still be refused outside its slot.
	t.Run("rejects a --secret-only name referenced outside its slot", func(t *testing.T) {
		const slot = "DOCTL_SPEC_SECRET_ONLY"
		t.Setenv(slot, "ENVIRONMENT-VALUE-MUST-NOT-UPLOAD")

		specPath := writeSpec(t, "name: spec\nagent: opencode\npermissions:\n  default: deny\nenv:\n  ALIAS: x${"+slot+"}\n")
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			newTrigger(config, specPath)
			config.Doit.Set(config.NS, doctl.ArgAgentSecret, []string{slot + "=from-the-flag"})
			err := RunAgentTriggersCreate(config)
			require.Error(t, err)
			assert.Contains(t, err.Error(), slot)
			assert.Contains(t, err.Error(), "outside its own slot")
		})
	})
}

// expectTriggerConfig stubs the Agent Config fetch --from-config performs.
func expectTriggerConfig(t *testing.T, tm *tcMocks, manifest json.RawMessage) {
	t.Helper()
	tm.hostedAgents.EXPECT().
		GetAgentConfig("cfg_probe").
		Return(&godo.HostedAgentConfig{
			ID:       "cfg_probe",
			Name:     "probe",
			Manifest: manifest,
		}, nil)
}

// A config name resolves the same way it does on create/launch, so a trigger
// can be written against the name a human actually remembers.
func TestAgentTriggersCreate_FromConfigByName(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ListAgentConfigs(gomock.Any()).
			Return([]godo.HostedAgentConfigSummary{{ID: "cfg_named", Name: "reviewer"}}, "", nil)
		tm.hostedAgents.EXPECT().
			GetAgentConfig("cfg_named").
			Return(&godo.HostedAgentConfig{
				ID:       "cfg_named",
				Name:     "reviewer",
				Manifest: json.RawMessage(`{"agent":"opencode"}`),
			}, nil)
		tm.hostedAgentTriggers.EXPECT().
			Create(gomock.Any()).
			Return(&do.HostedAgentTriggerCreateResult{
				Trigger: &do.HostedAgentTrigger{
					HostedAgentTrigger: &godo.HostedAgentTrigger{TriggerID: "tr_named", Name: "nightly", Kind: godo.HostedAgentTriggerKindCron},
				},
			}, nil)

		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "cron")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "nightly")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "review open PRs")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerCronExpr, "0 9 * * *")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerTimezone, "UTC")
		config.Doit.Set(config.NS, doctl.ArgAgentFromConfig, "reviewer")

		config.Out = io.Discard
		require.NoError(t, RunAgentTriggersCreate(config))
	})
}

func TestAgentTriggersCreate_SpecAndFromConfigMutuallyExclusive(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "cron")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "nightly")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
		config.Doit.Set(config.NS, doctl.ArgAgentSpec, "agents.yaml")
		config.Doit.Set(config.NS, doctl.ArgAgentFromConfig, "cfg_abc123")

		err := RunAgentTriggersCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "mutually exclusive")
	})
}

// A fresh trigger needs a template from somewhere, and the error should name
// both ways of supplying one rather than only the older --spec.
func TestAgentTriggersCreate_FreshRequiresSpecOrConfig(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "cron")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "nightly")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerCronExpr, "0 9 * * *")

		err := RunAgentTriggersCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), doctl.ArgAgentSpec)
		assert.Contains(t, err.Error(), doctl.ArgAgentFromConfig)
	})
}

// --secret with nothing to inject into is a silent no-op if unchecked, which
// would drop a credential the caller believed it had passed.
func TestAgentTriggersCreate_SecretWithoutTemplateIsRejected(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "cron")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "nightly")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerCronExpr, "0 9 * * *")
		config.Doit.Set(config.NS, doctl.ArgAgentSecret, []string{"TOKEN=abc"})

		err := RunAgentTriggersCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), doctl.ArgAgentSecret)
	})
}

func TestAgentTriggersCreateCronSlack(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			Create(&godo.HostedAgentTriggerCreateRequest{
				Kind:           godo.HostedAgentTriggerKindCron,
				Name:           "daily",
				SessionMode:    godo.HostedAgentTriggerSessionModeReuse,
				PromptTemplate: "summarize",
				Output: godo.HostedAgentTriggerOutputWrite{
					Mode: godo.HostedAgentTriggerOutputModeSlack,
					Slack: &godo.HostedAgentTriggerSlackOutputWrite{
						WebhookURL: "https://hooks.slack.com/services/T/B/xxx",
					},
				},
				BoundSessionID: "sess_paused",
				Cron: &godo.HostedAgentCreateCronConfig{
					CronExpr: "0 9 * * *",
					Timezone: "UTC",
				},
			}).
			Return(&do.HostedAgentTriggerCreateResult{
				Trigger: &do.HostedAgentTrigger{
					HostedAgentTrigger: &godo.HostedAgentTrigger{
						TriggerID: "tr_cron",
						Name:      "daily",
						Kind:      godo.HostedAgentTriggerKindCron,
					},
				},
			}, nil)

		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "cron")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "daily")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "reuse")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "summarize")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "slack")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputSlackWebhook, "https://hooks.slack.com/services/T/B/xxx")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerBoundSessionID, "sess_paused")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerCronExpr, "0 9 * * *")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerTimezone, "UTC")
		require.NoError(t, RunAgentTriggersCreate(config))
	})
}

func TestAgentTriggersGetUpdatePauseDelete(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		trig := &do.HostedAgentTrigger{
			HostedAgentTrigger: &godo.HostedAgentTrigger{
				TriggerID: "tr_1",
				Name:      "gh-ci",
				Status:    godo.HostedAgentTriggerStatusActive,
			},
		}

		tm.hostedAgentTriggers.EXPECT().Get("tr_1").Return(trig, nil)
		config.Args = []string{"tr_1"}
		require.NoError(t, RunAgentTriggersGet(config))

		tm.hostedAgentTriggers.EXPECT().
			Update("tr_1", &godo.HostedAgentTriggerUpdateRequest{
				Status: godo.HostedAgentTriggerStatusPaused,
			}).
			Return(&do.HostedAgentTrigger{
				HostedAgentTrigger: &godo.HostedAgentTrigger{
					TriggerID: "tr_1",
					Status:    godo.HostedAgentTriggerStatusPaused,
				},
			}, nil)
		config.Doit.Set(config.NS, doctl.ArgAgentStatus, "paused")
		require.NoError(t, RunAgentTriggersUpdate(config))

		tm.hostedAgentTriggers.EXPECT().
			Update("tr_1", &godo.HostedAgentTriggerUpdateRequest{
				Status: godo.HostedAgentTriggerStatusActive,
			}).
			Return(trig, nil)
		require.NoError(t, RunAgentTriggersResume(config))

		tm.hostedAgentTriggers.EXPECT().Delete("tr_1").Return(nil)
		config.Doit.Set(config.NS, doctl.ArgForce, true)
		require.NoError(t, RunAgentTriggersDelete(config))
	})
}

// rotateExpiry is the previous-secret expiry the API returns on a default
// (grace-window) rotation.
const rotateExpiry = "2026-08-12T12:05:00Z"

func TestAgentTriggersRotateSecretAndExecutions(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().RotateSecret("tr_1", nil).Return(&do.HostedAgentTriggerRotateSecretResult{Secret: "new_sec", PreviousExpiresAt: rotateExpiry}, nil)
		config.Args = []string{"tr_1"}
		var buf bytes.Buffer
		config.Out = &buf
		require.NoError(t, RunAgentTriggersRotateSecret(config))
		assert.Contains(t, buf.String(), "new_sec")

		tm.hostedAgentTriggers.EXPECT().
			ListExecutions("tr_1", &godo.HostedAgentTriggerExecutionListOptions{
				Status: godo.HostedAgentTriggerExecutionStatusFailed,
			}).
			Return([]do.HostedAgentTriggerExecution{{
				HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{
					ExecutionID: "ex_1",
					TriggerID:   "tr_1",
					Status:      godo.HostedAgentTriggerExecutionStatusFailed,
				},
			}}, "", nil)
		config.Doit.Set(config.NS, doctl.ArgAgentStatus, "failed")
		require.NoError(t, RunAgentTriggersListExecutions(config))

		tm.hostedAgentTriggers.EXPECT().
			GetExecution("tr_1", "ex_1").
			Return(&do.HostedAgentTriggerExecution{
				HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{
					ExecutionID:     "ex_1",
					Payload:         `{"ok":true}`,
					OutputText:      "hello from run",
					OutputTruncated: true,
				},
			}, nil)
		config.Args = []string{"tr_1", "ex_1"}
		buf.Reset()
		config.Out = &buf
		require.NoError(t, RunAgentTriggersGetExecution(config))
		assert.Contains(t, buf.String(), "hello from run")
		assert.Contains(t, buf.String(), "output truncated")
	})
}

func TestAgentTriggersProvidersReusableBySession(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			ListWebhookProviders().
			Return([]do.HostedAgentWebhookProvider{{
				HostedAgentWebhookProvider: &godo.HostedAgentWebhookProvider{
					Key:         godo.HostedAgentWebhookProviderGitHub,
					DisplayName: "GitHub",
				},
			}}, nil)
		require.NoError(t, RunAgentTriggersListProviders(config))

		tm.hostedAgentTriggers.EXPECT().
			ListReusableSessions(nil).
			Return([]do.HostedAgentReusableSession{{
				HostedAgentReusableSession: &godo.HostedAgentReusableSession{
					SessionID: "sess_1",
					Name:      "paused-agent",
					Status:    godo.HostedAgentSessionStatusPaused,
				},
			}}, "", nil)
		require.NoError(t, RunAgentTriggersListReusableSessions(config))

		tm.hostedAgentTriggers.EXPECT().
			GetBySession("sess_1").
			Return(&do.HostedAgentTrigger{
				HostedAgentTrigger: &godo.HostedAgentTrigger{TriggerID: "tr_1", BoundSessionID: "sess_1"},
			}, nil)
		config.Args = []string{"sess_1"}
		require.NoError(t, RunAgentTriggersGetBySession(config))
	})
}

// --- JSON output contract tests (MARSOHS-867, MARSOHS-868) ------------------

// captureProcessStderr swaps os.Stderr for a pipe while fn runs and returns
// everything fn wrote to it. Needed because the JSON-output contract is about
// the real process streams, not the injectable CmdConfig.Out.
func captureProcessStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	require.NoError(t, err)
	orig := os.Stderr
	os.Stderr = w
	defer func() { os.Stderr = orig }()

	done := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, r)
		done <- buf.String()
	}()

	fn()
	require.NoError(t, w.Close())
	return <-done
}

// TestAgentTriggersCreateWebhook_JSONMode verifies that in -o json mode:
//   - stdout is a single valid JSON object
//   - webhook_secret IS in the JSON payload (it's a one-time value; consumers must be able to parse it)
//   - trigger fields (trigger_id, name) are also in the JSON payload
//   - the human-readable banner appears on neither stdout nor stderr
func TestAgentTriggersCreateWebhook_JSONMode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dir := t.TempDir()
		specPath := filepath.Join(dir, "agent.yaml")
		require.NoError(t, os.WriteFile(specPath, []byte("apiVersion: agents.digitalocean.com/v1alpha1\nkind: Agent\nspec:\n  runtime:\n    adapter: opencode\n"), 0o600))

		tm.hostedAgentTriggers.EXPECT().
			Create(gomock.Any()).
			Return(&do.HostedAgentTriggerCreateResult{
				WebhookSecret: "sec_once",
				Trigger: &do.HostedAgentTrigger{
					HostedAgentTrigger: &godo.HostedAgentTrigger{
						TriggerID: "tr_new",
						Name:      "gh-ci",
						Kind:      godo.HostedAgentTriggerKindWebhook,
						Webhook: &godo.HostedAgentWebhookConfig{
							WebhookURL: "https://api.digitalocean.com/v2/agents/triggers/tr_new/webhook",
						},
					},
				},
			}, nil)

		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "webhook")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "gh-ci")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "run it")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
		config.Doit.Set(config.NS, doctl.ArgAgentSpec, specPath)

		var stdout bytes.Buffer
		config.Out = &stdout

		// Simulate -o json
		prev := Output
		Output = "json"
		defer func() { Output = prev }()

		stderr := captureProcessStderr(t, func() {
			require.NoError(t, RunAgentTriggersCreate(config))
		})

		raw := stdout.String()
		// stdout must be a single valid JSON object from the first byte.
		var parsed map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &parsed), "stdout must be valid JSON in -o json mode, got: %q", raw)

		// The one-time secret MUST be in the JSON payload — it is shown once and
		// is unrecoverable afterwards, so it cannot live only in a human banner.
		assert.Equal(t, "sec_once", parsed["webhook_secret"], "webhook_secret must be in the JSON payload")

		// Trigger fields must also be present (flat, not nested under "trigger").
		assert.Equal(t, "tr_new", parsed["trigger_id"], "trigger_id must be in the JSON payload")
		assert.Equal(t, "gh-ci", parsed["name"], "name must be in the JSON payload")

		// Human-readable banner text must NOT appear on stdout.
		assert.NotContains(t, raw, "store it now", "banner must not appear on stdout in JSON mode")
		assert.NotContains(t, raw, "Webhook URL:", "webhook URL banner must not appear on stdout in JSON mode")

		// Nor on stderr: the secret is already in the payload, so echoing it to a
		// second stream would just duplicate a secret into callers' logs.
		assert.Empty(t, stderr, "nothing may be written to stderr in -o json mode")
	})
}

// TestAgentTriggersRotateSecret_JSONMode verifies that in -o json mode:
//   - stdout is a valid JSON object containing the secret key
//   - the banner is on neither stdout nor stderr
func TestAgentTriggersRotateSecret_JSONMode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().RotateSecret("tr_1", nil).Return(&do.HostedAgentTriggerRotateSecretResult{Secret: "new_sec", PreviousExpiresAt: rotateExpiry}, nil)
		config.Args = []string{"tr_1"}

		var stdout bytes.Buffer
		config.Out = &stdout

		prev := Output
		Output = "json"
		defer func() { Output = prev }()

		stderr := captureProcessStderr(t, func() {
			require.NoError(t, RunAgentTriggersRotateSecret(config))
		})

		raw := stdout.String()
		var parsed map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &parsed), "stdout must be valid JSON in -o json mode, got: %q", raw)
		assert.Equal(t, "new_sec", parsed["webhook_secret"], "JSON must contain webhook_secret field")
		assert.Equal(t, rotateExpiry, parsed["previous_secret_expires_at"], "scripts need the expiry to schedule the provider-side update")
		assert.NotContains(t, parsed, "previous_secret_revoked", "the old secret is still live during the grace window")
		assert.NotContains(t, raw, "store it now", "banner must not appear on stdout in JSON mode")
		assert.Empty(t, stderr, "nothing may be written to stderr in -o json mode")
	})
}

// --grace-period 0 is the breach path: the response reports the old secret as
// already dead rather than giving an expiry to wait out.
func TestAgentTriggersRotateSecret_ZeroGrace(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		zero := 0
		tm.hostedAgentTriggers.EXPECT().RotateSecret("tr_1", gomock.Eq(&zero)).Return(&do.HostedAgentTriggerRotateSecretResult{Secret: "new_sec", PreviousRevoked: true}, nil)
		config.Args = []string{"tr_1"}
		config.Doit.Set(config.NS, doctl.ArgAgentGracePeriod, 0)

		var stdout bytes.Buffer
		config.Out = &stdout

		prev := Output
		Output = "json"
		defer func() { Output = prev }()

		require.NoError(t, RunAgentTriggersRotateSecret(config))

		var parsed map[string]any
		require.NoError(t, json.Unmarshal(stdout.Bytes(), &parsed))
		assert.Equal(t, "new_sec", parsed["webhook_secret"])
		assert.Equal(t, true, parsed["previous_secret_revoked"])
		assert.NotContains(t, parsed, "previous_secret_expires_at", "there is no window left to report")
	})
}

// The API sets exactly one of the two fields, so neither arriving means
// something went wrong upstream. Reporting "revoked" on that would tell an
// operator a possibly-live secret is dead, which is the one error here anybody
// acts on.
func TestAgentTriggersRotateSecret_NeitherOutcomeReported(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().RotateSecret("tr_1", nil).
			Return(&do.HostedAgentTriggerRotateSecretResult{Secret: "new_sec"}, nil)
		config.Args = []string{"tr_1"}

		var stdout bytes.Buffer
		config.Out = &stdout

		require.NoError(t, RunAgentTriggersRotateSecret(config))

		out := stdout.String()
		assert.Contains(t, out, "not reported")
		assert.NotContains(t, out, "Old secret revoked", "an unreported outcome must never read as a dead secret")
	})
}

// TestAgentTriggersRotateSecret_TextMode verifies that in text mode the
// secret banner still appears on stdout (existing behaviour preserved).
func TestAgentTriggersRotateSecret_TextMode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().RotateSecret("tr_1", nil).Return(&do.HostedAgentTriggerRotateSecretResult{Secret: "new_sec", PreviousExpiresAt: rotateExpiry}, nil)
		config.Args = []string{"tr_1"}

		var stdout bytes.Buffer
		config.Out = &stdout

		prev := Output
		Output = "text"
		defer func() { Output = prev }()

		require.NoError(t, RunAgentTriggersRotateSecret(config))
		assert.Contains(t, stdout.String(), "new_sec", "secret must appear on stdout in text mode")
		assert.Contains(t, stdout.String(), rotateExpiry, "an operator needs the exact instant the old secret dies")
	})
}

// TestAgentTriggersGetExecution_JSONMode verifies that in -o json mode stdout
// is a single valid JSON document from the very first byte. The human-readable
// text preamble (bare OutputText + truncation notice) that used to be printed
// before the object would break any JSON parser at character 0.
// Note: output_text IS present as a field inside the JSON object — that is
// correct and expected. What must be absent is a bare text block *before* the
// opening '{'.
func TestAgentTriggersCreateRejectsInvalidName(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dir := t.TempDir()
		specPath := filepath.Join(dir, "agent.yaml")
		require.NoError(t, os.WriteFile(specPath, []byte("apiVersion: agents.digitalocean.com/v1alpha1\nkind: Agent\nspec:\n  runtime:\n    adapter: opencode\n"), 0o600))

		config.Doit.Set(config.NS, doctl.ArgAgentTriggerKind, "webhook")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "<script>alert(1)</script>")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerSessionMode, "fresh")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "run it")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerOutputMode, "none")
		config.Doit.Set(config.NS, doctl.ArgAgentSpec, specPath)

		err := RunAgentTriggersCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "name must be 1–64 characters")
	})
}

func TestAgentTriggersUpdateRejectsInvalidName(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{"tr_1"}
		config.Doit.Set(config.NS, doctl.ArgAgentName, "../../etc/passwd")

		err := RunAgentTriggersUpdate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "name must be 1–64 characters")
	})
}

func TestAgentTriggersGetExecution_JSONMode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			GetExecution("tr_1", "ex_1").
			Return(&do.HostedAgentTriggerExecution{
				HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{
					ExecutionID:     "ex_1",
					OutputText:      "hello from run",
					OutputTruncated: true,
				},
			}, nil)
		config.Args = []string{"tr_1", "ex_1"}

		var stdout bytes.Buffer
		config.Out = &stdout

		prev := Output
		Output = "json"
		defer func() { Output = prev }()

		require.NoError(t, RunAgentTriggersGetExecution(config))

		raw := stdout.String()
		// stdout must be a valid JSON document — if bare text preceded the object
		// the Unmarshal would fail at character 0.
		var parsed map[string]any
		require.NoError(t, json.Unmarshal([]byte(raw), &parsed), "stdout must be valid JSON in -o json mode, got: %q", raw)
		// The structured field is still there inside the JSON (correct).
		assert.Equal(t, "ex_1", parsed["execution_id"])
		// The bare "(output truncated)" notice must NOT appear; it has no JSON equivalent.
		assert.NotContains(t, raw, "(output truncated)", "bare truncation notice must not appear in JSON mode")
	})
}

// TestAgentTriggersGetExecution_TextMode verifies the run output text block
// is still present on stdout in text mode (existing behaviour preserved).
func TestAgentTriggersGetExecution_TextMode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			GetExecution("tr_1", "ex_1").
			Return(&do.HostedAgentTriggerExecution{
				HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{
					ExecutionID:     "ex_1",
					OutputText:      "hello from run",
					OutputTruncated: true,
				},
			}, nil)
		config.Args = []string{"tr_1", "ex_1"}

		var stdout bytes.Buffer
		config.Out = &stdout

		prev := Output
		Output = "text"
		defer func() { Output = prev }()

		require.NoError(t, RunAgentTriggersGetExecution(config))
		assert.Contains(t, stdout.String(), "hello from run", "run output text must appear on stdout in text mode")
		assert.Contains(t, stdout.String(), "output truncated", "truncation notice must appear on stdout in text mode")
	})
}

func TestAgentTriggersCancelExecution_JSONMode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			Cancel("tr_1", "ex_1", false).
			Return(&do.HostedAgentTriggerExecution{
				HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{
					ExecutionID:   "ex_1",
					Status:        godo.HostedAgentTriggerExecutionStatusFailed,
					FailureReason: "This run was cancelled by a user.",
				},
			}, nil)
		config.Args = []string{"tr_1", "ex_1"}

		var stdout bytes.Buffer
		config.Out = &stdout

		prev := Output
		Output = "json"
		defer func() { Output = prev }()

		require.NoError(t, RunAgentTriggersCancelExecution(config))

		var parsed map[string]any
		require.NoError(t, json.Unmarshal([]byte(stdout.String()), &parsed))
		assert.Equal(t, "ex_1", parsed["execution_id"])
		assert.Equal(t, "failed", parsed["status"])
	})
}

func TestAgentTriggersCancelExecution_TextMode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			Cancel("tr_1", "ex_1", false).
			Return(&do.HostedAgentTriggerExecution{
				HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{
					ExecutionID:   "ex_1",
					Status:        godo.HostedAgentTriggerExecutionStatusFailed,
					FailureReason: "This run was cancelled by a user.",
				},
			}, nil)
		config.Args = []string{"tr_1", "ex_1"}

		var stdout bytes.Buffer
		config.Out = &stdout

		prev := Output
		Output = "text"
		defer func() { Output = prev }()

		require.NoError(t, RunAgentTriggersCancelExecution(config))
		assert.Contains(t, stdout.String(), "This run was cancelled by a user.")
	})
}

// TestAgentTriggersCancelExecution_Force pins that --force reaches the
// service call as true, not just that the flag parses.
func TestAgentTriggersCancelExecution_Force(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			Cancel("tr_1", "ex_1", true).
			Return(&do.HostedAgentTriggerExecution{
				HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{
					ExecutionID: "ex_1",
					Status:      godo.HostedAgentTriggerExecutionStatusFailed,
				},
			}, nil)
		config.Args = []string{"tr_1", "ex_1"}
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		require.NoError(t, RunAgentTriggersCancelExecution(config))
	})
}

func TestAgentTriggersRun(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().Run("tr_1").Return(&do.HostedAgentTriggerExecution{
			HostedAgentTriggerExecution: &godo.HostedAgentTriggerExecution{ExecutionID: "ex_1", TriggerID: "tr_1", Status: godo.HostedAgentTriggerExecutionStatusPending},
		}, nil)
		config.Args = append(config.Args, "tr_1")
		var buf bytes.Buffer
		config.Out = &buf
		require.NoError(t, RunAgentTriggersRun(config))
		assert.Contains(t, buf.String(), "ex_1")
	})
}

// configDeletedTrigger is a fresh trigger the service paused because its agent
// config was deleted, as the API returns it.
func configDeletedTrigger() *do.HostedAgentTrigger {
	return &do.HostedAgentTrigger{HostedAgentTrigger: &godo.HostedAgentTrigger{
		TriggerID:     "tr_1",
		Name:          "nightly",
		Kind:          godo.HostedAgentTriggerKindCron,
		Status:        godo.HostedAgentTriggerStatusPaused,
		SessionMode:   godo.HostedAgentTriggerSessionModeFresh,
		StatusReason:  godo.HostedAgentTriggerStatusReasonAgentConfigDeleted,
		StatusMessage: "This trigger was paused because its agent config was deleted. Update the trigger's agent manifest to resume it.",
	}}
}

const configDeletedResumeCmd = "doctl harness-runtime triggers update tr_1 --spec <manifest> --status active"

func TestAgentTriggersGet_ShowsWhyServicePausedIt(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().Get("tr_1").Return(configDeletedTrigger(), nil)
		config.Args = []string{"tr_1"}
		var buf bytes.Buffer
		config.Out = &buf

		require.NoError(t, RunAgentTriggersGet(config))
		assert.Contains(t, buf.String(), "agent_config_deleted")
		assert.Contains(t, buf.String(), "paused because its agent config was deleted")
		assert.Contains(t, buf.String(), configDeletedResumeCmd)
	})
}

func TestAgentTriggersList_ShowsWhyServicePausedIt(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().List(nil).Return([]do.HostedAgentTrigger{*configDeletedTrigger()}, "", nil)
		var buf bytes.Buffer
		config.Out = &buf

		require.NoError(t, RunAgentTriggersList(config))
		assert.Contains(t, buf.String(), "agent_config_deleted")
		assert.Contains(t, buf.String(), "paused because its agent config was deleted")
	})
}

// A trigger with no status_reason prints exactly what it printed before
// status_reason existed.
func TestAgentTriggersGetAndList_NoReasonOutputUnchanged(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		trig := &do.HostedAgentTrigger{HostedAgentTrigger: &godo.HostedAgentTrigger{
			TriggerID:   "tr_2",
			Name:        "gh-ci",
			Kind:        godo.HostedAgentTriggerKindWebhook,
			Status:      godo.HostedAgentTriggerStatusPaused,
			SessionMode: godo.HostedAgentTriggerSessionModeFresh,
		}}
		tm.hostedAgentTriggers.EXPECT().Get("tr_2").Return(trig, nil)
		tm.hostedAgentTriggers.EXPECT().List(nil).Return([]do.HostedAgentTrigger{*trig}, "", nil)
		config.Args = []string{"tr_2"}
		var buf bytes.Buffer
		config.Out = &buf

		require.NoError(t, RunAgentTriggersGet(config))
		assert.Equal(t, "\n  Name     gh-ci\n  ID       tr_2\n  Kind     webhook\n  Status   ○ paused\n  Mode     fresh\n\n", buf.String())

		buf.Reset()
		require.NoError(t, RunAgentTriggersList(config))
		assert.Equal(t, "1 trigger\n\n○ gh-ci\n  webhook · fresh · paused\n  tr_2\n", buf.String())
	})
}

// The 409 for re-enabling a trigger the service paused keeps the server's
// message and adds the doctl command that resumes it.
func TestAgentTriggersResume_ConflictOnServicePauseAddsResumeCommand(t *testing.T) {
	const serverMsg = "trigger was paused because its agent config was deleted; supply a new session_template to resume it"
	for name, run := range map[string]func(*CmdConfig) error{
		"update --status active": func(c *CmdConfig) error {
			c.Doit.Set(c.NS, doctl.ArgAgentStatus, "active")
			return RunAgentTriggersUpdate(c)
		},
		"resume": RunAgentTriggersResume,
	} {
		t.Run(name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				tm.hostedAgentTriggers.EXPECT().
					Update("tr_1", &godo.HostedAgentTriggerUpdateRequest{Status: godo.HostedAgentTriggerStatusActive}).
					Return(nil, godoStatusErr(http.StatusConflict, serverMsg))
				tm.hostedAgentTriggers.EXPECT().Get("tr_1").Return(configDeletedTrigger(), nil)
				config.Args = []string{"tr_1"}

				var pretty *agentPrettyError
				require.True(t, errors.As(beautifyAgentError(run(config)), &pretty))
				assert.Equal(t, serverMsg, pretty.Reason())
				assert.Equal(t, http.StatusConflict, pretty.Status())
				assert.Contains(t, pretty.NextStep(), configDeletedResumeCmd)
			})
		})
	}
}

// A 409 on a trigger the service did not pause is some other conflict, so it
// gets no resume command.
func TestAgentTriggersResume_ConflictWithoutReasonAddsNothing(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgentTriggers.EXPECT().
			Update("tr_2", &godo.HostedAgentTriggerUpdateRequest{Status: godo.HostedAgentTriggerStatusActive}).
			Return(nil, godoStatusErr(http.StatusConflict, "conflict"))
		tm.hostedAgentTriggers.EXPECT().Get("tr_2").Return(&do.HostedAgentTrigger{HostedAgentTrigger: &godo.HostedAgentTrigger{
			TriggerID: "tr_2",
			Status:    godo.HostedAgentTriggerStatusPaused,
		}}, nil)
		config.Args = []string{"tr_2"}

		var pretty *agentPrettyError
		require.True(t, errors.As(beautifyAgentError(RunAgentTriggersResume(config)), &pretty))
		assert.NotContains(t, pretty.NextStep(), "--spec")
	})
}

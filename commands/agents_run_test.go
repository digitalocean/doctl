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
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/internal/ui"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
	yaml "gopkg.in/yaml.v2"
)

func TestResolveHarnessAgent(t *testing.T) {
	t.Run("opencode aliases", func(t *testing.T) {
		for _, in := range []string{"opencode", "open-code", "OPENCODE"} {
			got, err := resolveHarnessAgent(in)
			require.NoError(t, err)
			assert.Equal(t, "opencode", got)
		}
	})

	// codex is the Codex CLI supervised by DigitalOcean; codex-agentapi is
	// OpenAI's sandbox-provider adapter. Mapping codex onto codex-agentapi
	// silently hands the caller the wrong one, so pin both directions.
	t.Run("codex maps to the Codex CLI", func(t *testing.T) {
		got, err := resolveHarnessAgent("codex")
		require.NoError(t, err)
		assert.Equal(t, codexAgentName, got)
		assert.NotEqual(t, openAIAgentsAdapter, got)
	})

	t.Run("codex-agentapi aliases", func(t *testing.T) {
		for _, in := range []string{"codex-agentapi", "openai-codex", "CODEX-AGENTAPI"} {
			got, err := resolveHarnessAgent(in)
			require.NoError(t, err)
			assert.Equal(t, openAIAgentsAdapter, got)
		}
	})

	t.Run("openhands aliases", func(t *testing.T) {
		for _, in := range []string{"openhands", "open-hands", "OpenHands"} {
			got, err := resolveHarnessAgent(in)
			require.NoError(t, err)
			assert.Equal(t, openHandsAgentName, got)
		}
		assert.Equal(t, "OpenHands", prettyHarnessName("openhands"))
	})

	t.Run("hermes", func(t *testing.T) {
		for _, in := range []string{"hermes", "Hermes", " HERMES "} {
			got, err := resolveHarnessAgent(in)
			require.NoError(t, err)
			assert.Equal(t, hermesAgentName, got)
		}
		assert.Equal(t, "Hermes", prettyHarnessName("hermes"))
	})

	t.Run("minimax-code aliases", func(t *testing.T) {
		for _, in := range []string{"minimax-code", "minimax", "MiniMax-Code", " MINIMAX "} {
			got, err := resolveHarnessAgent(in)
			require.NoError(t, err)
			assert.Equal(t, minimaxCodeAgentName, got)
		}
		assert.Equal(t, "MiniMax Code", prettyHarnessName("minimax"))
	})

	t.Run("unknown harness", func(t *testing.T) {
		_, err := resolveHarnessAgent("not-a-harness")
		assert.Error(t, err)
		assert.Contains(t, err.Error(), "unsupported")
		assert.Contains(t, err.Error(), "codex-agentapi")
		assert.Contains(t, err.Error(), "openhands")
		assert.Contains(t, err.Error(), "hermes")
		assert.Contains(t, err.Error(), "minimax-code")
	})
}

func TestPrettyAgentKind_OpenHands(t *testing.T) {
	assert.Equal(t, "OpenHands", prettyAgentKind(hostedAgentKindOpenHands))
	assert.Equal(t, "OpenHands", prettyAgentKind(godo.HostedAgentKind("AGENT_KIND_OPENHANDS")))
}

func TestPrettyAgentKind_GatewayAndFrameworkKinds(t *testing.T) {
	assert.Equal(t, "Hermes", prettyAgentKind(godo.HostedAgentKind("AGENT_KIND_HERMES")))
	assert.Equal(t, "LangGraph", prettyAgentKind(godo.HostedAgentKind("AGENT_KIND_LANGGRAPH")))
	assert.Equal(t, "CrewAI", prettyAgentKind(godo.HostedAgentKind("AGENT_KIND_CREWAI")))
	assert.Equal(t, "MiniMax Code", prettyAgentKind(godo.HostedAgentKind("AGENT_KIND_MINIMAX_CODE")))
	assert.Equal(t, "agent", prettyAgentKind(godo.HostedAgentKind("AGENT_KIND_NOT_A_KIND")), "an unrecognized kind keeps the sentinel")
}

func TestBuildHarnessManifest(t *testing.T) {
	t.Run("opencode with repo and prompt", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{
			harness: "opencode",
			repo:    "https://github.com/katanemo/plano",
			prompt:  "Review README",
			name:    "demo",
		})
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.Equal(t, "opencode", doc["harness"])
		assert.Equal(t, "demo", doc["name"])
		repos, ok := doc["repos"].([]any)
		require.True(t, ok)
		require.Len(t, repos, 1)
		assert.Equal(t, "katanemo/plano", repos[0])
		assert.NotContains(t, doc, "config")
	})

	t.Run("owner/repo shorthand", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "opencode", repo: "katanemo/plano"})
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		repos, ok := doc["repos"].([]any)
		require.True(t, ok)
		assert.Equal(t, "katanemo/plano", repos[0])
	})

	t.Run("codex builds the Codex CLI manifest", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "codex", prompt: "hello world"})
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.Equal(t, codexAgentName, doc["harness"])
		secrets, ok := doc["secrets"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, "${OPENAI_API_KEY}", secrets["OPENAI_API_KEY"])

		// config is codex-agentapi's OpenAI create-session body and the
		// CODEX_* env is how that adapter finds the OpenAI-side environment.
		// Neither belongs here, and the prompt goes out post-ready via
		// sendInitialPrompt rather than riding in config.input.
		assert.NotContains(t, doc, "config")
		assert.NotContains(t, doc, "env")
		assert.NotContains(t, string(raw), "hello world")
	})

	t.Run("codex-agentapi includes openai config and env", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "codex-agentapi", prompt: "hello world"})
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.Equal(t, openAIAgentsAdapter, doc["harness"])
		env, ok := doc["env"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, "${ENV_ID}", env["CODEX_ENVIRONMENT_ID"])
		assert.Equal(t, "${REMOTE_URL}", env["CODEX_REMOTE_URL"])
		_, hasKeyInEnv := env["CODEX_API_KEY"]
		assert.False(t, hasKeyInEnv)
		secrets, ok := doc["secrets"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, "${OPENAI_API_KEY}", secrets["CODEX_API_KEY"])

		cfg, ok := doc["config"].(map[any]any)
		require.True(t, ok)
		input, ok := cfg["input"].([]any)
		require.True(t, ok)
		require.Len(t, input, 1)
	})

	t.Run("codex-agentapi fills CODEX_API_KEY when OPENAI_API_KEY is passed", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{
			harness: "codex-agentapi",
			prompt:  "hello world",
			secrets: map[string]string{openAIAPIKeyEnv: "sk-from-flag"},
		})
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		secrets, ok := doc["secrets"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, "sk-from-flag", secrets["CODEX_API_KEY"])
		assert.NotContains(t, string(raw), "${OPENAI_API_KEY}")

		// Injecting the same --secret must not trip the slot rule.
		out, err := injectManifestSecrets(raw, map[string]string{openAIAPIKeyEnv: "sk-from-flag"})
		require.NoError(t, err)
		out = dropEnvKeysCoveredBySecrets(out)
		require.NoError(t, rejectSecretRefsOutsideSlots(out))
	})

	t.Run("claude-code references ANTHROPIC_API_KEY", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "claude-code"})
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.Equal(t, "claude-code", doc["harness"])
		_, hasEnv := doc["env"]
		assert.False(t, hasEnv)
		secrets, ok := doc["secrets"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, "${ANTHROPIC_API_KEY}", secrets["ANTHROPIC_API_KEY"])
		assert.NotContains(t, doc, "config")
	})

	// minimax-code is the claude-code shape with MiniMax's key: the vendor
	// key slot and nothing else. No env (mcode has a default model), no
	// template pin (harness-api resolves the kind), no keep_warm, no config.
	t.Run("minimax-code references MINIMAX_API_KEY and nothing else", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "minimax"})
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.Equal(t, "minimax-code", doc["harness"])
		assert.NotContains(t, doc, "env")
		assert.NotContains(t, doc, "template")
		assert.NotContains(t, doc, "keep_warm")
		assert.NotContains(t, doc, "config")
		secrets, ok := doc["secrets"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, map[any]any{"MINIMAX_API_KEY": "${MINIMAX_API_KEY}"}, secrets)
	})

	// The slot is a ${MINIMAX_API_KEY} reference, so --harness minimax-code
	// is the vendor-key path only: with the variable set it expands, without
	// it the create stops before any API call, naming the variable. A
	// DigitalOcean Inference session (HARNESS_INFERENCE_API_KEY, no MiniMax
	// key) therefore needs a hand-written manifest, which is what the
	// buildHarnessManifest comment says.
	t.Run("minimax-code's generated manifest expands MINIMAX_API_KEY or stops naming it", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "minimax-code"})
		require.NoError(t, err)

		out, err := expandManifestEnvCollect(raw, manifestFromOperator, func(name string) (string, bool) {
			if name == minimaxAPIKeyEnv {
				return "mm-test-key", true
			}
			return "", false
		})
		require.NoError(t, err)
		assert.Contains(t, string(out), "MINIMAX_API_KEY: mm-test-key")
		assert.NotContains(t, string(out), "${")

		_, err = expandManifestEnvCollect(raw, manifestFromOperator, func(string) (string, bool) { return "", false })
		require.Error(t, err)
		assert.Contains(t, err.Error(), minimaxAPIKeyEnv)
	})

	t.Run("opencode has no injected key requirement", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "opencode"})
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.NotContains(t, doc, "env")
		assert.NotContains(t, doc, "keep_warm")
	})

	t.Run("openhands pins its template, opts out of keep_warm, needs no key, runs on a DO model", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "openhands", permission: "ask"})
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.Equal(t, "openhands", doc["harness"])
		assert.Equal(t, "openhands", doc["template"])
		assert.Equal(t, false, doc["keep_warm"])
		assert.NotContains(t, doc, "secrets", "the key is minted by harness-api, not asked of the user")
		// The adapter's own fallback model is not a DO catalogue id, so the
		// manifest has to name one.
		env, ok := doc["env"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, defaultOpenHandsModel, env[harnessInferenceModelEnv])
		perms, ok := doc["permissions"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, "ask", perms["default"])
	})

	t.Run("--model overrides the openhands default", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "openhands", model: " anthropic-claude-4.5-sonnet "})
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		env := doc["env"].(map[any]any)
		assert.Equal(t, "anthropic-claude-4.5-sonnet", env[harnessInferenceModelEnv])
	})

	t.Run("--model is written for any harness, and only when given", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "opencode", model: "openai-gpt-5.5"})
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		env := doc["env"].(map[any]any)
		assert.Equal(t, "openai-gpt-5.5", env[harnessInferenceModelEnv])

		raw, err = buildHarnessManifest(harnessManifestOpts{harness: "opencode"})
		require.NoError(t, err)
		doc = nil
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.NotContains(t, doc, "env")

		// codex-agentapi already carries env; the model joins it rather than
		// replacing it.
		raw, err = buildHarnessManifest(harnessManifestOpts{harness: "codex-agentapi", model: "openai-gpt-5.5"})
		require.NoError(t, err)
		doc = nil
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		env = doc["env"].(map[any]any)
		assert.Equal(t, "openai-gpt-5.5", env[harnessInferenceModelEnv])
		assert.Equal(t, "${ENV_ID}", env["CODEX_ENVIRONMENT_ID"])
	})

	// Hermes is openhands' shape minus the two fields openhands needs and it
	// does not: templateForAgentKind already resolves hermes to coding-hermes,
	// and keep_warm defaults to true server-side on purpose, because the
	// gateway is driven over a port-forward tunnel idle-pause cannot see.
	// Writing either one here would undo a deliberate server-side default.
	t.Run("hermes needs no key and runs on a DO model, with no template pin and no keep_warm", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "hermes", permission: "ask"})
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.Equal(t, "hermes", doc["harness"])
		assert.NotContains(t, doc, "template")
		assert.NotContains(t, doc, "keep_warm")
		assert.NotContains(t, doc, "secrets", "the key is minted by harness-api, not asked of the user")
		// render-config.sh renders an empty model and warns that the first turn
		// will fail, so the manifest has to name one.
		env, ok := doc["env"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, defaultHermesModel, env[harnessInferenceModelEnv])
		perms, ok := doc["permissions"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, "ask", perms["default"])
	})

	t.Run("--model overrides the hermes default", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "hermes", model: " anthropic-claude-4.5-sonnet "})
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		env := doc["env"].(map[any]any)
		assert.Equal(t, "anthropic-claude-4.5-sonnet", env[harnessInferenceModelEnv])
	})

	t.Run("hermes keeps a user-named template", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "hermes", template: "my-hermes"})
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.Equal(t, "my-hermes", doc["template"])
	})

	t.Run("openhands keeps a user-named template", func(t *testing.T) {
		raw, err := buildHarnessManifest(harnessManifestOpts{harness: "openhands", template: "my-openhands"})
		require.NoError(t, err)
		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(raw, &doc))
		assert.Equal(t, "my-openhands", doc["template"])
	})
}

func TestManifestIncludesPrompt(t *testing.T) {
	assert.False(t, manifestIncludesPrompt([]byte("agent: opencode\n"), "hello"))
	assert.True(t, manifestIncludesPrompt([]byte("text: hello\n"), "hello"))
}

func TestWaitForSessionReady(t *testing.T) {
	prev := sessionReadyPollInterval
	sessionReadyPollInterval = time.Millisecond
	t.Cleanup(func() { sessionReadyPollInterval = prev })

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			GetSession("sess_1").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_1",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)

		var out bytes.Buffer
		prog := newCreationProgress(&out)
		sess, err := waitForSessionReady(context.Background(), config.HostedAgents(), "sess_1", prog)
		require.NoError(t, err)
		require.NotNil(t, sess)
		got := out.String()
		assert.Contains(t, got, "Agent is ready")
		assert.NotContains(t, got, "SESSION_STATUS_")
		assert.NotContains(t, got, "session_id=")
	})
}

func TestWaitForSessionReady_ProvisioningHints(t *testing.T) {
	prevPoll := sessionReadyPollInterval
	prevHint := creationHintInterval
	prevClock := creationClock
	sessionReadyPollInterval = time.Millisecond
	creationHintInterval = time.Millisecond
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	creationClock = func() time.Time { return now }
	t.Cleanup(func() {
		sessionReadyPollInterval = prevPoll
		creationHintInterval = prevHint
		creationClock = prevClock
	})

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		calls := 0
		tm.hostedAgents.EXPECT().
			GetSession("sess_hint").
			DoAndReturn(func(id string) (*do.HostedAgentSession, error) {
				calls++
				now = now.Add(2 * time.Millisecond)
				status := godo.HostedAgentSessionStatusProvisioning
				if calls >= 3 {
					status = godo.HostedAgentSessionStatusReady
				}
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_hint",
						Status:    status,
					},
				}, nil
			}).AnyTimes()

		var out bytes.Buffer
		prog := newCreationProgress(&out)
		sess, err := waitForSessionReady(context.Background(), config.HostedAgents(), "sess_hint", prog)
		require.NoError(t, err)
		require.NotNil(t, sess)
		got := out.String()
		assert.Contains(t, got, "Waiting for agent")
		assert.Contains(t, got, "Agent is ready")
		assert.NotContains(t, got, "SESSION_STATUS_")
	})
}

// A bare sandbox runs no agent, so every line of the wait must stop naming one.
// "Starting agent runtime…" is the one that matters most: coding-base ships no
// runtime to start, so on a slow provision it reads as a stalled step rather
// than as a stage that does not apply here. The noun comes off the session's
// AgentKind, not off this invocation's flags, so it is also right when the
// caller never saw the create — `port-forward` into someone else's sandbox.
func TestWaitForSessionReady_BareSandboxSaysSandboxNotAgent(t *testing.T) {
	prevPoll := sessionReadyPollInterval
	prevHint := creationHintInterval
	prevClock := creationClock
	sessionReadyPollInterval = time.Millisecond
	creationHintInterval = time.Millisecond
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	creationClock = func() time.Time { return now }
	t.Cleanup(func() {
		sessionReadyPollInterval = prevPoll
		creationHintInterval = prevHint
		creationClock = prevClock
	})

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		calls := 0
		tm.hostedAgents.EXPECT().
			GetSession("sess_bare").
			DoAndReturn(func(id string) (*do.HostedAgentSession, error) {
				calls++
				now = now.Add(2 * time.Millisecond)
				status := godo.HostedAgentSessionStatusProvisioning
				if calls >= 4 {
					status = godo.HostedAgentSessionStatusReady
				}
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_bare",
						AgentKind: godo.HostedAgentKindNone,
						Status:    status,
					},
				}, nil
			}).AnyTimes()

		var out bytes.Buffer
		prog := newCreationProgress(&out)
		sess, err := waitForSessionReady(context.Background(), config.HostedAgents(), "sess_bare", prog)
		require.NoError(t, err)
		require.NotNil(t, sess)
		got := out.String()
		assert.Contains(t, got, "Sandbox is ready")
		assert.NotContains(t, strings.ToLower(got), "agent")
	})
}

func TestWaitForSessionReady_BitsReadyWhileProvisioning(t *testing.T) {
	prevPoll := sessionReadyPollInterval
	prevHint := creationHintInterval
	prevClock := creationClock
	sessionReadyPollInterval = time.Millisecond
	creationHintInterval = time.Millisecond
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	creationClock = func() time.Time { return now }
	t.Cleanup(func() {
		sessionReadyPollInterval = prevPoll
		creationHintInterval = prevHint
		creationClock = prevClock
	})

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		calls := 0
		tm.hostedAgents.EXPECT().
			GetSession("sess_bits").
			DoAndReturn(func(id string) (*do.HostedAgentSession, error) {
				calls++
				now = now.Add(2 * time.Millisecond)
				sess := &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_bits",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}
				if calls >= 2 {
					sess.OpenAIEnvironmentID = "env_abc"
				}
				if calls >= 4 {
					sess.Status = godo.HostedAgentSessionStatusReady
				}
				return sess, nil
			}).AnyTimes()

		var out bytes.Buffer
		prog := newCreationProgress(&out)
		sess, err := waitForSessionReady(context.Background(), config.HostedAgents(), "sess_bits", prog)
		require.NoError(t, err)
		require.NotNil(t, sess)
		got := out.String()
		assert.Contains(t, got, "Environment ready · waiting for agent")
		assert.Contains(t, got, "Agent is ready")
		assert.NotContains(t, got, "openai_environment_id=")
	})
}

// An openhands create goes out with the managed-key opt-in and a DO model in
// the manifest: without the first the agent-server has no inference key, and
// without the second it asks the DO gateway for a model it does not serve.
func TestRunAgentsCreate_OpenHandsAsksForAManagedKeyAndADOModel(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectValidatePolicy(t, tm, "ask")
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifestWithManagedKey(gomock.Any(), nil).
			DoAndReturn(func(manifest []byte, opt *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				assert.Contains(t, string(manifest), "harness: openhands")
				assert.Contains(t, string(manifest), "template: openhands")
				assert.Contains(t, string(manifest), "keep_warm: false")
				assert.Contains(t, string(manifest), harnessInferenceModelEnv+": "+defaultOpenHandsModel)
				assert.NotContains(t, string(manifest), "HARNESS_INFERENCE_API_KEY")
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_oh_1",
						Name:      "oh",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}, nil
			})
		tm.hostedAgents.EXPECT().
			GetSession("sess_oh_1").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_oh_1",
					Name:      "oh",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)

		prev := sessionReadyPollInterval
		sessionReadyPollInterval = time.Millisecond
		defer func() { sessionReadyPollInterval = prev }()

		var buf bytes.Buffer
		config.Out = &buf
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "openhands")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "oh")

		require.NoError(t, RunAgentsCreate(config))
		assert.Contains(t, buf.String(), "Session created")
	})
}

// A hermes create takes the same managed-key opt-in as openhands: hermes reads
// HARNESS_INFERENCE_API_KEY when no native OPENAI_API_KEY is set, and has no
// model of its own, so without both the gateway fails on its first turn.
func TestRunAgentsCreate_HermesAsksForAManagedKeyAndADOModel(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectValidatePolicy(t, tm, "ask")
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifestWithManagedKey(gomock.Any(), nil).
			DoAndReturn(func(manifest []byte, opt *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				assert.Contains(t, string(manifest), "harness: hermes")
				assert.Contains(t, string(manifest), harnessInferenceModelEnv+": "+defaultHermesModel)
				assert.NotContains(t, string(manifest), "HARNESS_INFERENCE_API_KEY")
				// Both are deliberate server-side defaults for hermes; see
				// buildHarnessManifest's hermes case.
				assert.NotContains(t, string(manifest), "template:")
				assert.NotContains(t, string(manifest), "keep_warm:")
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_hermes_1",
						Name:      "hm",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}, nil
			})
		tm.hostedAgents.EXPECT().
			GetSession("sess_hermes_1").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_hermes_1",
					Name:      "hm",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)

		prev := sessionReadyPollInterval
		sessionReadyPollInterval = time.Millisecond
		defer func() { sessionReadyPollInterval = prev }()

		var buf bytes.Buffer
		config.Out = &buf
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "hermes")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "hm")

		require.NoError(t, RunAgentsCreate(config))
		assert.Contains(t, buf.String(), "Session created")
	})
}

// A hermes create that brings OPENAI_API_KEY must not mint a DO Inference key:
// render-config prefers the vendor key, and an unused minted key would still
// be stored on the durable config.
func TestRunAgentsCreate_HermesWithOpenAIKeySkipsManagedKey(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectValidatePolicy(t, tm, "ask")
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), nil).
			DoAndReturn(func(manifest []byte, opt *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				assert.Contains(t, string(manifest), "harness: hermes")
				assert.Contains(t, string(manifest), "OPENAI_API_KEY")
				assert.Contains(t, string(manifest), "sk-openai")
				assert.False(t, needsManagedModelAccessKey(manifest))
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_hermes_oai",
						Name:      "hm",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}, nil
			})
		tm.hostedAgents.EXPECT().
			GetSession("sess_hermes_oai").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_hermes_oai",
					Name:      "hm",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)

		prev := sessionReadyPollInterval
		sessionReadyPollInterval = time.Millisecond
		defer func() { sessionReadyPollInterval = prev }()

		var buf bytes.Buffer
		config.Out = &buf
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "hermes")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "hm")
		config.Doit.Set(config.NS, doctl.ArgAgentSecret, []string{openAIAPIKeyEnv + "=sk-openai"})

		require.NoError(t, RunAgentsCreate(config))
		assert.Contains(t, buf.String(), "Session created")
	})
}

// A --spec manifest that says `agent: openhands` gets the same key: the
// decision is read off the manifest, not the --harness flag.
func TestRunAgentsCreate_OpenHandsSpecAlsoAsksForAManagedKey(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dir := t.TempDir()
		spec := filepath.Join(dir, "agents.yaml")
		require.NoError(t, os.WriteFile(spec, []byte("name: oh\nagent: openhands\ntemplate: openhands\nkeep_warm: false\nenv:\n  HARNESS_INFERENCE_MODEL: openai-gpt-5.5\n"), 0o600))

		tm.hostedAgents.EXPECT().
			CreateSessionFromManifestWithManagedKey(gomock.Any(), nil).
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_oh_2",
					Name:      "oh",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)
		tm.hostedAgents.EXPECT().
			GetSession("sess_oh_2").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_oh_2",
					Name:      "oh",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil).AnyTimes()

		prev := sessionReadyPollInterval
		sessionReadyPollInterval = time.Millisecond
		defer func() { sessionReadyPollInterval = prev }()

		var buf bytes.Buffer
		config.Out = &buf
		config.Doit.Set(config.NS, doctl.ArgAgentSpec, spec)

		require.NoError(t, RunAgentsCreate(config))
	})
}

// --model is a field of the manifest --harness writes; with any other source
// it has nowhere to go and must say so rather than be dropped.
func TestRunAgentsCreate_ModelRequiresHarness(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dir := t.TempDir()
		spec := filepath.Join(dir, "agents.yaml")
		require.NoError(t, os.WriteFile(spec, []byte("name: x\nagent: opencode\n"), 0o600))
		config.Doit.Set(config.NS, doctl.ArgAgentSpec, spec)
		config.Doit.Set(config.NS, doctl.ArgInferenceModel, "openai-gpt-5.5")

		err := RunAgentsCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--model applies to the manifest --harness generates")
	})
}

func TestRunAgentsCreate_Harness(t *testing.T) {
	stubInteractiveTerminal(t, true)
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectValidatePolicy(t, tm, "ask")
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), nil).
			DoAndReturn(func(manifest []byte, opt *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				assert.Contains(t, string(manifest), "harness: opencode")
				assert.Contains(t, string(manifest), "repos:")
				assert.Contains(t, string(manifest), "katanemo/plano")
				assert.Contains(t, string(manifest), "name: demo")
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_run_1",
						Name:      "demo",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}, nil
			})
		tm.hostedAgents.EXPECT().
			GetSession("sess_run_1").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_run_1",
					Name:      "demo",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)

		prev := sessionReadyPollInterval
		sessionReadyPollInterval = time.Millisecond
		defer func() { sessionReadyPollInterval = prev }()

		var buf bytes.Buffer
		config.Out = &buf
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "opencode")
		config.Doit.Set(config.NS, doctl.ArgAgentRepo, "https://github.com/katanemo/plano")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "Review README")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "demo")

		tm.hostedAgents.EXPECT().
			StartProviderAuth("github").
			Return(&godo.HostedAgentProviderAuthStart{Provider: "github", Status: "success"}, nil)

		// buildHarnessManifest embeds the prompt only for Codex, so an
		// opencode session has to be told once it is ready.
		tm.hostedAgents.EXPECT().
			SendInput("sess_run_1", &godo.HostedAgentSendInputRequest{Text: "Review README"}).
			Return(nil, nil)

		require.NoError(t, RunAgentsCreate(config))
		out := buf.String()
		assert.Contains(t, out, "Creating agent session")
		assert.Contains(t, out, "GitHub already connected")
		assert.Contains(t, out, "Validating configuration")
		assert.Contains(t, out, "Creating hosted session")
		assert.Contains(t, out, "Session created")
		assert.Contains(t, out, "Agent is ready")
		assert.NotContains(t, out, "SESSION_STATUS_")
		assert.Contains(t, out, "doctl harness-runtime launch demo")
		assert.NotContains(t, out, "katanemo/plano", "repo is hidden by default; only shown with -v/--verbose")
	})
}

// TestRunAgentsCreate_ClaudeCodeMissingAnthropicKey ensures a missing inference
// key is caught locally (no CreateSessionFromManifest/GetSession
// expectations set below — gomock fails the test if either is called) rather
// than letting the harness fail once it's already hosted.
func TestRunAgentsCreate_ClaudeCodeMissingAnthropicKey(t *testing.T) {
	_ = os.Unsetenv(anthropicAPIKeyEnv)
	prevInteractive := Interactive
	Interactive = false
	t.Cleanup(func() {
		Interactive = prevInteractive
		_ = os.Unsetenv(anthropicAPIKeyEnv)
	})

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var buf bytes.Buffer
		config.Out = &buf
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "claude-code")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "demo-claude")

		err := RunAgentsCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), anthropicAPIKeyEnv)
	})
}

// --secret ANTHROPIC_API_KEY=… must satisfy claude-code without the process
// environment. Design partners hit this with NAME=-: --dry-run passed (no
// key check) and the real create then demanded the env var.
func TestRunAgentsCreate_ClaudeCodeSecretSatisfiesKey(t *testing.T) {
	_ = os.Unsetenv(anthropicAPIKeyEnv)
	prevInteractive := Interactive
	Interactive = false
	t.Cleanup(func() {
		Interactive = prevInteractive
		_ = os.Unsetenv(anthropicAPIKeyEnv)
	})

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectValidatePolicy(t, tm, "ask")
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), nil).
			DoAndReturn(func(manifest []byte, _ *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				assert.Contains(t, string(manifest), "sk-ant-from-secret")
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_secret_key",
						Name:      "demo-claude",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}, nil
			})
		tm.hostedAgents.EXPECT().
			GetSession("sess_secret_key").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_secret_key",
					Name:      "demo-claude",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)

		prev := sessionReadyPollInterval
		sessionReadyPollInterval = time.Millisecond
		defer func() { sessionReadyPollInterval = prev }()

		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "claude-code")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "demo-claude")
		config.Doit.Set(config.NS, doctl.ArgAgentSecret, []string{"ANTHROPIC_API_KEY=sk-ant-from-secret"})

		require.NoError(t, RunAgentsCreate(config))
	})
}

// secrets: OPENAI_API_KEY: ${OPENAI_API_KEY} must expand from the environment
// on the real create path (not only when --secret supplies a concrete value).
func TestRunAgentsCreate_SecretPlaceholderExpandsFromEnv(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-from-env")
	prevInteractive := Interactive
	Interactive = false
	t.Cleanup(func() { Interactive = prevInteractive })

	spec := t.TempDir() + "/agents.yaml"
	require.NoError(t, os.WriteFile(spec, []byte(`name: syed-verify
agent: opencode
secrets:
  OPENAI_API_KEY: ${OPENAI_API_KEY}
`), 0o600))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), nil).
			DoAndReturn(func(manifest []byte, _ *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				assert.Contains(t, string(manifest), "sk-from-env")
				assert.NotContains(t, string(manifest), "${OPENAI_API_KEY}")
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_syed",
						Name:      "syed-verify",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}, nil
			})
		tm.hostedAgents.EXPECT().
			GetSession("sess_syed").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_syed",
					Name:      "syed-verify",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)

		prev := sessionReadyPollInterval
		sessionReadyPollInterval = time.Millisecond
		defer func() { sessionReadyPollInterval = prev }()

		config.Doit.Set(config.NS, doctl.ArgAgentSpec, spec)
		require.NoError(t, RunAgentsCreate(config))
	})
}

func TestRunAgentsCreate_HarnessVerboseShowsRepoAndID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectValidatePolicy(t, tm, "ask")
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), nil).
			DoAndReturn(func(manifest []byte, opt *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_run_2",
						Name:      "demo-verbose",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}, nil
			})
		tm.hostedAgents.EXPECT().
			GetSession("sess_run_2").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_run_2",
					Name:      "demo-verbose",
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)

		prev := sessionReadyPollInterval
		sessionReadyPollInterval = time.Millisecond
		defer func() { sessionReadyPollInterval = prev }()

		prevVerbose := Verbose
		Verbose = true
		defer func() { Verbose = prevVerbose }()

		var buf bytes.Buffer
		config.Out = &buf
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "opencode")
		config.Doit.Set(config.NS, doctl.ArgAgentRepo, "https://github.com/katanemo/plano")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "demo-verbose")

		tm.hostedAgents.EXPECT().
			StartProviderAuth("github").
			Return(&godo.HostedAgentProviderAuthStart{Provider: "github", Status: "success"}, nil)

		require.NoError(t, RunAgentsCreate(config))
		out := buf.String()
		assert.Contains(t, out, "katanemo/plano")
		assert.Contains(t, out, "sess_run_2")
	})
}

func TestPrintAttachBanner(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })

	var out bytes.Buffer
	printAttachBanner(&out, &do.HostedAgentSession{
		HostedAgentSession: &godo.HostedAgentSession{
			SessionID: "sess_attach_1",
			Name:      "smoke-test",
			AgentKind: godo.HostedAgentKindOpenCode,
		},
	}, "")

	assert.Equal(t, "\n● Connected  OpenCode · smoke-test\n"+
		"  Enter send · Option/Alt + Enter newline · Ctrl + D detach · /help for more\n"+
		"  y/a approve · n/r reject · d defer\n",
		out.String())
}

// TestPrintAttachBannerStaysCompact pins the banner's height. It used to be a
// 15-line bordered card; the whole point of the compact header is that
// attaching costs a few lines, so a regression that reintroduces a multi-line
// block should fail here rather than in review.
func TestPrintAttachBannerStaysCompact(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })

	var out bytes.Buffer
	printAttachBanner(&out, &do.HostedAgentSession{
		HostedAgentSession: &godo.HostedAgentSession{
			SessionID: "sess_attach_1",
			Name:      "smoke-test",
			AgentKind: godo.HostedAgentKindOpenCode,
		},
	}, "")

	body := strings.TrimPrefix(out.String(), "\n")
	assert.Len(t, strings.Split(strings.TrimRight(body, "\n"), "\n"), 3)
	assert.NotContains(t, out.String(), "╭", "the attach banner must not be a bordered card")
}

// The approval keys are the reason the banner is worth more than one line, so
// pin that all three outcomes are offered and that they carry their colors.
func TestPrintAttachBannerShowsColoredApprovalKeys(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = true
	t.Cleanup(func() { stylingEnabled = prev })

	var out bytes.Buffer
	printAttachBanner(&out, &do.HostedAgentSession{
		HostedAgentSession: &godo.HostedAgentSession{
			SessionID: "sess_attach_1",
			Name:      "smoke-test",
			AgentKind: godo.HostedAgentKindOpenCode,
		},
	}, "")

	got := out.String()
	for _, want := range []string{"y/a", "approve", "n/r", "reject", "d", "defer"} {
		assert.Contains(t, got, want)
	}
	assert.Contains(t, got, colorize("y/a", colSuccess), "approve reads green")
	assert.Contains(t, got, colorize("n/r", colError), "reject reads red")
	assert.Contains(t, got, colorize("d", colWarning), "defer reads amber")
}

// TestPrintAttachBannerBridgeNote pins that a bridge note earns its own
// indented line instead of being dropped with the old card.
func TestPrintAttachBannerBridgeNote(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })

	var out bytes.Buffer
	printAttachBanner(&out, &do.HostedAgentSession{
		HostedAgentSession: &godo.HostedAgentSession{
			SessionID: "sess_attach_1",
			Name:      "smoke-test",
			AgentKind: godo.HostedAgentKindOpenAICodex,
		},
	}, "OpenAI · conv_123")

	got := out.String()
	assert.Contains(t, got, "● Connected  Codex · smoke-test\n")
	assert.Contains(t, got, "  Bridge OpenAI · conv_123\n")
}

func TestPrintDetachNotice(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })

	var buf bytes.Buffer
	printDetachNotice(&buf, "my-session")
	out := buf.String()
	assert.Contains(t, out, "Disconnected from session locally")
	assert.Contains(t, out, "still active in the cloud")
}

func TestMaybeOfferGitHubAuth_AlreadyConnected(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			StartProviderAuth("github").
			Return(&godo.HostedAgentProviderAuthStart{Provider: "github", Status: "success"}, nil)

		var buf bytes.Buffer
		config.Out = &buf
		require.NoError(t, maybeOfferGitHubAuth(config))
		assert.Contains(t, buf.String(), "GitHub already connected")
	})
}

func TestMaybeOfferGitHubAuth_SkipWhenDeclined(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			StartProviderAuth("github").
			Return(&godo.HostedAgentProviderAuthStart{
				Provider:   "github",
				Status:     "pending",
				ConnectURL: "https://example.com/connect",
				PollURL:    "https://example.com/poll",
			}, nil)

		prevAsk := askConnectGitHub
		t.Cleanup(func() { askConnectGitHub = prevAsk })
		askConnectGitHub = func() (bool, error) { return false, nil }

		var buf bytes.Buffer
		config.Out = &buf
		require.NoError(t, maybeOfferGitHubAuth(config))
		assert.Contains(t, buf.String(), "Skipping GitHub connect")
	})
}

func TestMaybeOfferGitHubAuth_ConnectsWhenAccepted(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			StartProviderAuth("github").
			Return(&godo.HostedAgentProviderAuthStart{
				Provider:   "github",
				Status:     "pending",
				ConnectURL: "https://example.com/connect",
				PollURL:    "https://example.com/poll",
			}, nil)
		tm.hostedAgents.EXPECT().
			PollProviderAuth("github", "https://example.com/poll").
			Return(&godo.HostedAgentProviderAuthPoll{Provider: "github", Status: "success"}, nil)

		prevAsk := askConnectGitHub
		prevInterval := agentsAuthPollInterval
		t.Cleanup(func() {
			askConnectGitHub = prevAsk
			agentsAuthPollInterval = prevInterval
		})
		askConnectGitHub = func() (bool, error) { return true, nil }
		agentsAuthPollInterval = time.Millisecond

		var buf bytes.Buffer
		config.Out = &buf
		require.NoError(t, maybeOfferGitHubAuth(config))
		assert.Contains(t, buf.String(), "github connected successfully")
	})
}

func TestRunAgentsCreate_RequiresHarnessOrSpec(t *testing.T) {
	t.Chdir(t.TempDir()) // no agents.yaml to discover
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		err := RunAgentsCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "no manifest given")
	})
}

func TestRunAgentsCreate_RejectsHarnessAndSpecTogether(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "opencode")
		config.Doit.Set(config.NS, doctl.ArgAgentSpec, "agent.yaml")
		err := RunAgentsCreate(config)
		require.Error(t, err)
		assert.True(t, strings.Contains(err.Error(), "mutually exclusive"))
	})
}

func TestRunAgentsCreate_FromConfig(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			CreateSessionFromConfig(&godo.HostedAgentSessionFromConfigRequest{
				Name:     "demo",
				ConfigID: "cfg_abc123",
			}).
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_cfg_1",
					Name:      "demo",
					ConfigID:  "cfg_abc123",
					Status:    godo.HostedAgentSessionStatusProvisioning,
				},
			}, nil)
		tm.hostedAgents.EXPECT().
			GetSession("sess_cfg_1").
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_cfg_1",
					Name:      "demo",
					ConfigID:  "cfg_abc123",
					Status:    godo.HostedAgentSessionStatusReady,
					AgentKind: godo.HostedAgentKindOpenCode,
				},
			}, nil)

		prev := sessionReadyPollInterval
		sessionReadyPollInterval = time.Millisecond
		defer func() { sessionReadyPollInterval = prev }()

		var buf bytes.Buffer
		config.Out = &buf
		config.Doit.Set(config.NS, doctl.ArgAgentFromConfig, "cfg_abc123")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "demo")

		require.NoError(t, RunAgentsCreate(config))
		got := buf.String()
		assert.Contains(t, got, "Creating hosted session from config")
		assert.Contains(t, got, "Agent is ready")
		assert.Contains(t, got, "cfg_abc123", "the implicit/source config must be visible on the ready card")
		assert.Contains(t, got, "doctl harness-runtime launch demo")
		assert.NotContains(t, got, autoCreatedConfigNotice,
			"--from-config must not claim a new Agent Config was created")
		assert.NotContains(t, got, "create --from-config cfg_abc123 --name <session>",
			"--from-config ready card should not advertise reuse of a just-created config")
	})
}

func TestRunAgentsCreate_FromConfigID_RequiresName(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgAgentFromConfig, "cfg_abc123")
		err := RunAgentsCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--name is required")
	})
}

func TestRunAgentsCreate_FromConfigID_RejectsRepo(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgAgentFromConfig, "cfg_abc123")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "demo")
		config.Doit.Set(config.NS, doctl.ArgAgentRepo, "org/repo")
		err := RunAgentsCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--gh-repo cannot be used with --from-config")
	})
}

func TestPrintRunReadySummary_ShowsPerPhaseTiming(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })

	var buf bytes.Buffer
	printRunReadySummary(&buf, runReadySummary{
		Session: &do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{
			Name:      "demo",
			AgentKind: godo.HostedAgentKindOpenCode,
			ConfigID:  "cfg_from_spec",
		}},
		Prompt: "classify this",
		Timings: creationTimings{
			Create: time.Second,
			Ready:  24 * time.Second,
			Prompt: time.Second,
		},
		AutoCreatedConfig: true,
	})
	got := buf.String()
	assert.Contains(t, got, "Timing")
	assert.Contains(t, got, "1s")
	assert.Contains(t, got, "24s")
	assert.Contains(t, got, "26s")
	assert.Contains(t, got, "cfg_from_spec")
	assert.Contains(t, got, autoCreatedConfigNotice)
	assert.Contains(t, got, "doctl harness-runtime create --from-config cfg_from_spec --name <session>")
}

func TestPrintRunReadySummary_AutoCreatedConfigNotice(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })

	t.Run("shows notice and reuse step when config was auto-created", func(t *testing.T) {
		var buf bytes.Buffer
		printRunReadySummary(&buf, runReadySummary{
			Session: &do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{
				Name:      "demo",
				AgentKind: godo.HostedAgentKindOpenCode,
				ConfigID:  "cfg_auto",
			}},
			AutoCreatedConfig: true,
		})
		got := buf.String()
		assert.Contains(t, got, autoCreatedConfigNotice)
		assert.Contains(t, got, "reuse")
		assert.Contains(t, got, "create --from-config cfg_auto --name <session>")
	})

	t.Run("omits notice when session came from an existing config", func(t *testing.T) {
		var buf bytes.Buffer
		printRunReadySummary(&buf, runReadySummary{
			Session: &do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{
				Name:      "demo",
				AgentKind: godo.HostedAgentKindOpenCode,
				ConfigID:  "cfg_existing",
			}},
			AutoCreatedConfig: false,
		})
		got := buf.String()
		assert.Contains(t, got, "cfg_existing", "Config ID still shown as identity")
		assert.NotContains(t, got, autoCreatedConfigNotice)
		assert.NotContains(t, got, "reuse")
	})
}

func TestReadySummaryFor_AutoCreatedConfig(t *testing.T) {
	sess := &do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{
		Name:     "demo",
		ConfigID: "cfg_new",
	}}

	fromHarness := readySummaryFor(&agentCreationSource{harness: "opencode"}, sess)
	assert.True(t, fromHarness.AutoCreatedConfig)

	fromConfig := readySummaryFor(&agentCreationSource{configID: "cfg_existing"}, sess)
	assert.False(t, fromConfig.AutoCreatedConfig)

	noConfig := readySummaryFor(&agentCreationSource{harness: "opencode"},
		&do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{Name: "demo"}})
	assert.False(t, noConfig.AutoCreatedConfig)
}

func TestBuildHarnessManifestPermissions(t *testing.T) {
	t.Setenv(openAIAPIKeyEnv, "sk-test")

	raw, err := buildHarnessManifest(harnessManifestOpts{harness: "codex", permission: "ask"})
	require.NoError(t, err)
	assert.Contains(t, string(raw), "permissions:")
	assert.Contains(t, string(raw), "default: ask")

	raw, err = buildHarnessManifest(harnessManifestOpts{harness: "codex"})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "permissions:",
		"an unset permission must leave the block out rather than guess")
}

// A bare sandbox's manifest is just `agent: none`: no secrets slot (nothing in
// the guest reads a model key on its own), no config, no framework. The customer
// adds their own secrets and egress by writing a manifest.
func TestBuildHarnessManifestBareSandbox(t *testing.T) {
	raw, err := buildHarnessManifest(harnessManifestOpts{harness: bareSandboxAgent, name: "eval-runner"})
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	assert.Equal(t, "none", doc["harness"], "doctl generates the spelling the docs lead with")
	assert.NotContains(t, doc, "agent", "a generated manifest sets one key, never both")
	assert.Equal(t, "eval-runner", doc["name"])
	assert.NotContains(t, doc, "secrets")
	assert.NotContains(t, doc, "config")
	assert.NotContains(t, doc, "env")
	// No template either: the server defaults a bare sandbox to coding-base, and
	// naming it here would pin doctl to a server-side default it does not own.
	assert.NotContains(t, doc, "template")
}

// `none` (and its equal spelling `sandbox`) resolves but is not offered. The
// two halves are easy to mistake for a contradiction and are both
// load-bearing: the --template implication sets the harness to bareSandboxAgent
// internally, so resolution has to accept it, while a user who types
// `--harness none` is refused earlier by resolveAgentCreationSource — so
// advertising it here would route them into a second error.
func TestResolveHarnessAgentAcceptsNoneInternallyButNeverOffersIt(t *testing.T) {
	for _, typed := range []string{"none", "NONE", "sandbox", "SANDBOX"} {
		agent, err := resolveHarnessAgent(typed)
		require.NoErrorf(t, err, "%q", typed)
		assert.Equalf(t, bareSandboxAgent, agent, "%q resolves to the spelling doctl generates", typed)
	}

	_, err := resolveHarnessAgent("bogus")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "codex-agentapi", "the real adapters are still listed")
	assert.NotContains(t, err.Error(), "none", "offering a value that is refused sends the user into a second error")
	assert.NotContains(t, err.Error(), "sandbox", "offering a value that is refused sends the user into a second error")
}

func TestIsBareSandboxHarness(t *testing.T) {
	for _, h := range []string{"none", "None", " none ", "NONE", "sandbox", "Sandbox", " sandbox "} {
		assert.Truef(t, isBareSandboxHarness(h), "%q should be a bare sandbox", h)
	}
	for _, h := range []string{"", "opencode", "codex", "claude-code", "codex-agentapi", "custom"} {
		assert.Falsef(t, isBareSandboxHarness(h), "%q should not be a bare sandbox", h)
	}
}

// bareSandbox has to see through a manifest, not just the flag: a manifest is
// the only way to set egress or a size, so it is the likelier way a bare
// sandbox gets created — and it is the path where launch would otherwise drop
// the user into a chat with nothing on the other end.
func TestAgentCreationSourceBareSandbox(t *testing.T) {
	cases := []struct {
		name string
		src  agentCreationSource
		want bool
	}{
		{"harness flag", agentCreationSource{harness: "none"}, true},
		{"harness flag, sandbox spelling", agentCreationSource{harness: "sandbox"}, true},
		{"flat manifest", agentCreationSource{manifest: []byte("agent: none\n")}, true},
		{"flat manifest, mixed case", agentCreationSource{manifest: []byte("agent: None\n")}, true},
		{"flat manifest, sandbox spelling", agentCreationSource{manifest: []byte("agent: sandbox\n")}, true},
		{"flat manifest, sandbox spelling, mixed case", agentCreationSource{manifest: []byte("agent: Sandbox\n")}, true},
		{"legacy envelope", agentCreationSource{manifest: []byte(
			"apiVersion: agents.digitalocean.com/v1alpha1\nkind: Agent\nspec:\n  runtime:\n    adapter: none\n")}, true},
		{"legacy envelope, sandbox spelling", agentCreationSource{manifest: []byte(
			"apiVersion: agents.digitalocean.com/v1alpha1\nkind: Agent\nspec:\n  runtime:\n    adapter: sandbox\n")}, true},
		{"managed agent flag", agentCreationSource{harness: "opencode"}, false},
		{"managed agent manifest", agentCreationSource{manifest: []byte("agent: opencode\n")}, false},
		{"legacy envelope, managed agent", agentCreationSource{manifest: []byte(
			"apiVersion: agents.digitalocean.com/v1alpha1\nkind: Agent\nspec:\n  runtime:\n    adapter: codex\n")}, false},
		// An adapter that merely starts with the name is a different adapter.
		{"prefix is not a match", agentCreationSource{manifest: []byte("agent: sandboxed\n")}, false},
		{"prefix of none is not a match", agentCreationSource{manifest: []byte("agent: nonesuch\n")}, false},
		{"empty", agentCreationSource{}, false},
		// The server owns the error for a malformed manifest; guessing here
		// would turn it into a confusing local one.
		{"unparsable manifest", agentCreationSource{manifest: []byte("\tagent: sandbox")}, false},
		// A config's agent lives server-side, so this path reports false and
		// lets the server answer.
		{"from config", agentCreationSource{configID: "cfg-1"}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, tc.src.bareSandbox())
		})
	}

	var nilSrc *agentCreationSource
	assert.False(t, nilSrc.bareSandbox())
}

func TestIsBareSandboxKind(t *testing.T) {
	assert.True(t, isBareSandboxKind(godo.HostedAgentKindNone), "sessions created before AGENT_KIND_SANDBOX existed")
	assert.True(t, isBareSandboxKind(hostedAgentKindSandbox))
	for _, k := range []godo.HostedAgentKind{"", "AGENT_KIND_CODEX", "AGENT_KIND_OPENCODE", "AGENT_KIND_UNSPECIFIED"} {
		assert.Falsef(t, isBareSandboxKind(k), "%q", k)
	}
}

// The ready card is the only place a bare-sandbox user is told what to do
// next, so it must carry the commands that drive a sandbox and must NOT offer
// `launch`, which cannot work without an agent. Both wire kinds get the card:
// new sessions report SANDBOX, older ones NONE.
func TestPrintRunReadySummary_BareSandboxNextSteps(t *testing.T) {
	for _, kind := range []godo.HostedAgentKind{godo.HostedAgentKindNone, hostedAgentKindSandbox} {
		t.Run(string(kind), func(t *testing.T) {
			testPrintRunReadySummaryBareSandbox(t, kind)
		})
	}
}

func testPrintRunReadySummaryBareSandbox(t *testing.T, kind godo.HostedAgentKind) {
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })

	var buf bytes.Buffer
	printRunReadySummary(&buf, runReadySummary{
		Session: &do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{
			Name:      "eval-runner",
			AgentKind: kind,
		}},
	})
	got := buf.String()
	for _, want := range []string{
		"exec eval-runner -- <command>",
		"upload eval-runner",
		"download eval-runner",
		"port-forward eval-runner",
	} {
		assert.Containsf(t, got, want, "bare-sandbox card should offer %q", want)
	}
	// Asserted against the flag constants, not literal strings: the card is the
	// only place these commands are spelled out for a customer to copy, and an
	// invented flag name produces a card that reads correct and does not run.
	// The first draft of this card said `upload <ref> <file> --path /workspace`,
	// which is not the command's shape at all.
	for _, want := range []string{
		"--" + doctl.ArgAgentLocalFile,
		"--" + doctl.ArgAgentWorkspacePath,
		"--" + doctl.ArgAgentSaveTo,
	} {
		assert.Containsf(t, got, want, "bare-sandbox card should use the real flag %q", want)
	}
	assert.NotContains(t, got, "launch eval-runner",
		"launch ends in a chat with the agent, and a bare sandbox has none")
}

// The managed-agent card is unchanged: launch is still the next step, and none
// of the bare-sandbox rows appear.
func TestPrintRunReadySummary_ManagedAgentStillOffersLaunch(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })

	var buf bytes.Buffer
	printRunReadySummary(&buf, runReadySummary{
		Session: &do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{
			Name:      "demo",
			AgentKind: godo.HostedAgentKindOpenCode,
		}},
	})
	got := buf.String()
	assert.Contains(t, got, "launch demo")
	assert.NotContains(t, got, "port-forward demo")
}

// Each of these flags is read only by an agent, so on a bare sandbox they are
// refused rather than accepted and ignored. Accepting them silently is the bad
// outcome: --prompt would never be delivered, --gh-repo would set a guest env
// var with nothing to materialize it, and --permission would describe a policy
// enforced by an agent that is not running — all three looking like they worked.
func TestRunAgentsCreate_BareSandboxRejectsAgentOnlyFlags(t *testing.T) {
	cases := []struct {
		name    string
		flag    string
		value   any
		wantMsg string
	}{
		{"prompt", doctl.ArgAgentTriggerPrompt, "do the thing", "--prompt needs one"},
		{"repo", doctl.ArgAgentRepo, "org/repo", "--gh-repo needs one"},
		{"permission", doctl.ArgAgentPermission, "ask", "--permission needs one"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				t.Chdir(t.TempDir())
				config.Doit.Set(config.NS, doctl.ArgAgentTemplate, templateAliasSandbox)
				config.Doit.Set(config.NS, tc.flag, tc.value)
				err := RunAgentsCreate(config)
				require.Error(t, err)
				assert.Contains(t, err.Error(), tc.wantMsg)
			})
		})
	}
}

// The create header prints before a session exists, so it cannot read AgentKind
// off the server the way the wait lines do — it has to come off the request.
func TestRunAgentsCreate_BareSandboxHeaderSaysSandbox(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		t.Chdir(t.TempDir())
		config.Doit.Set(config.NS, doctl.ArgAgentTemplate, templateAliasSandbox)
		config.Doit.Set(config.NS, doctl.ArgAgentName, "eval-01")

		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), gomock.Any()).
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_bare",
					Name:      "eval-01",
					AgentKind: godo.HostedAgentKindNone,
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil).AnyTimes()
		tm.hostedAgents.EXPECT().
			GetSession(gomock.Any()).
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: "sess_bare",
					Name:      "eval-01",
					AgentKind: godo.HostedAgentKindNone,
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil).AnyTimes()

		require.NoError(t, RunAgentsCreate(config))
		got := out.String()
		assert.Contains(t, got, "Creating sandbox session")
		assert.NotContains(t, got, "Creating agent session")
	})
}

// Refusing an explicit --permission is not enough on its own: --permission
// carries a cobra default, so the create path resolves it to "allow" before the
// bare-sandbox check ever runs. Asserting through resolveAgentCreationSource
// rather than buildHarnessManifest is deliberate — the unit test passes
// permission:"" by construction and cannot see this.
func TestResolveAgentCreationSource_BareSandboxWritesNoPermissions(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		t.Chdir(t.TempDir())
		config.Doit.Set(config.NS, doctl.ArgAgentTemplate, templateAliasSandbox)

		src, err := resolveAgentCreationSource(config)
		require.NoError(t, err)
		require.NotNil(t, src.manifest)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(src.manifest, &doc))
		assert.Equal(t, bareSandboxAgent, doc["harness"])
		assert.NotContains(t, doc, "permissions",
			"a manifest declaring no agent must not carry an agent's tool policy")
	})
}

// The same default still lands for a managed agent: clearing it is scoped to the
// bare sandbox, not a change to what --harness codex writes.
func TestResolveAgentCreationSource_ManagedAgentKeepsPermissionDefault(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		t.Setenv(openAIAPIKeyEnv, "sk-test")
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "codex")

		src, err := resolveAgentCreationSource(config)
		require.NoError(t, err)
		require.NotNil(t, src.manifest)
		assert.Contains(t, string(src.manifest), "default: "+defaultHarnessPermission)
	})
}

// The same flags stay accepted for a managed agent — the rejection is scoped to
// the bare sandbox, not a new blanket restriction.
func TestRunAgentsCreate_ManagedAgentStillAcceptsPrompt(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "opencode")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "do the thing")
		config.Doit.Set(config.NS, doctl.ArgAgentDryRun, true)
		// --dry-run stops before any API call, so this asserts only that flag
		// resolution accepted the combination.
		require.NoError(t, RunAgentsCreate(config))
	})
}

func TestBuildHarnessManifestTemplate(t *testing.T) {
	raw, err := buildHarnessManifest(harnessManifestOpts{harness: bareSandboxAgent, template: "my-eval-image"})
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(raw, &doc))
	assert.Equal(t, "my-eval-image", doc["template"])

	// Omitted rather than emitted empty: the server derives the template from the
	// agent kind, and a blank `template` key is not the same as no key.
	raw, err = buildHarnessManifest(harnessManifestOpts{harness: bareSandboxAgent})
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "template")
}

func TestIsAgentlessTemplate(t *testing.T) {
	assert.True(t, isAgentlessTemplate("coding-base"))
	assert.True(t, isAgentlessTemplate("  Coding-Base  "),
		"the flag value is compared case-insensitively, like --harness")

	// Every template that carries an agent, and anything the team built itself:
	// doctl cannot know a custom template's base without a round trip, so it
	// passes through rather than guessing.
	for _, carriesAgent := range []string{
		"coding-codex", "coding-opencode", "coding-claude-code", "coding-hermes",
		"langgraph", "crewai", "my-own-template", "",
	} {
		assert.Falsef(t, isAgentlessTemplate(carriesAgent), "template %q", carriesAgent)
	}
}

// A managed harness on the one template known to ship no agent is refused. The
// pairing provisions and reaches READY, so nothing looks wrong until the first
// turn hangs — while the session row claims an agent kind that billing and every
// per-kind metric take at face value.
func TestRunAgentsCreate_ManagedHarnessRejectsAgentlessTemplate(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "codex")
		config.Doit.Set(config.NS, doctl.ArgAgentTemplate, "coding-base")

		err := RunAgentsCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "ships no agent")
		// The remedy is dropping --harness, not writing --harness none: a lone
		// --template already means the bare sandbox.
		assert.Contains(t, err.Error(), "drop --harness")
	})
}

func TestResolveAgentCreationSource_TemplateReachesTheManifest(t *testing.T) {
	cases := []struct {
		name     string
		harness  string
		template string
	}{
		// The bare sandbox on a team's own image: the case --template exists for.
		{"bare sandbox, custom template", "", "my-eval-image"},
		// coding-base is redundant here (it is already the default) but naming it
		// explicitly must not be an error — it is the honest way to write it down.
		{"bare sandbox, coding-base named explicitly", "", "coding-base"},
		// A managed agent on a custom template is BYOC: the customer's tooling on
		// top of an agent base, which is what `template create` produces.
		{"managed agent, custom template", "codex", "my-codex-plus-tools"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				t.Chdir(t.TempDir())
				t.Setenv(openAIAPIKeyEnv, "sk-test")
				if tc.harness != "" {
					config.Doit.Set(config.NS, doctl.ArgAgentHarness, tc.harness)
				}
				config.Doit.Set(config.NS, doctl.ArgAgentTemplate, tc.template)

				src, err := resolveAgentCreationSource(config)
				require.NoError(t, err)
				require.NotNil(t, src.manifest)

				var doc map[string]any
				require.NoError(t, yaml.Unmarshal(src.manifest, &doc))
				assert.Equal(t, tc.template, doc["template"])
			})
		})
	}
}

// A lone --template means --harness none, but not when a manifest is already in
// play: the discovered ./agents.yaml declares its own template, so implying a
// bare sandbox would silently ignore the file. cobra's mutual exclusion cannot
// catch this one — a discovered manifest sets no flag to be exclusive with.
func TestResolveAgentCreationSource_TemplateNeedsHarness(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "agents.yaml"),
			[]byte("agent: opencode\n"), 0o644))
		t.Chdir(dir)

		config.Doit.Set(config.NS, doctl.ArgAgentTemplate, "coding-base")

		_, err := resolveAgentCreationSource(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--template")
	})
}

// With nothing else supplying a manifest, --template is enough on its own: the
// only session that needs an image and no agent is a bare sandbox. The empty
// working directory is load-bearing — an agents.yaml here would be discovered
// and the case above would apply instead.
func TestResolveAgentCreationSource_TemplateAloneImpliesBareSandbox(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		t.Chdir(t.TempDir())
		config.Doit.Set(config.NS, doctl.ArgAgentTemplate, "coding-base")
		config.Doit.Set(config.NS, doctl.ArgAgentName, "eval-01")

		src, err := resolveAgentCreationSource(config)
		require.NoError(t, err)
		require.NotNil(t, src.manifest)
		assert.True(t, src.bareSandbox())

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(src.manifest, &doc))
		assert.Equal(t, bareSandboxAgent, doc["harness"])
		assert.Equal(t, "coding-base", doc["template"])
		assert.NotContains(t, doc, "permissions",
			"an implied bare sandbox must not carry an agent's tool policy either")
	})
}

// A manifest is the likelier way a bare sandbox is created, and it reaches
// resolveAgentCreationSource with the harness empty — so the --harness-side
// checks never see it. Refused here or not at all: by the time --prompt is
// delivered the sandbox exists and is billing, so the API's 409 arrives on a
// command that already cost money.
func TestResolveAgentCreationSource_BareSandboxManifestRejectsAgentOnlyFlags(t *testing.T) {
	for _, tc := range []struct {
		flag  string
		value string
	}{
		{doctl.ArgAgentTriggerPrompt, "summarize the repo"},
		{doctl.ArgAgentRepo, "owner/repo"},
	} {
		t.Run(tc.flag, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				dir := t.TempDir()
				t.Chdir(dir)
				path := filepath.Join(dir, "sandbox.yaml")
				require.NoError(t, os.WriteFile(path, []byte("agent: none\nname: eval-runner\n"), 0o644))

				config.Args = []string{path}
				config.Doit.Set(config.NS, tc.flag, tc.value)

				_, err := resolveAgentCreationSource(config)
				require.Error(t, err, "a manifest with no agent must refuse --%s before anything is created", tc.flag)
				assert.Contains(t, err.Error(), "runs no agent")
				assert.Contains(t, err.Error(), "--"+tc.flag)
			})
		})
	}
}

// The same manifest with no agent-only flag is a legitimate bare sandbox and
// has to keep working — the guard above must refuse the flag, not the manifest.
func TestResolveAgentCreationSource_BareSandboxManifestAloneIsAccepted(t *testing.T) {
	for _, agent := range []string{"sandbox", "none"} {
		t.Run(agent, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				dir := t.TempDir()
				t.Chdir(dir)
				path := filepath.Join(dir, "sandbox.yaml")
				require.NoError(t, os.WriteFile(path, []byte("agent: "+agent+"\nname: eval-runner\n"), 0o644))

				config.Args = []string{path}

				src, err := resolveAgentCreationSource(config)
				require.NoError(t, err)
				assert.True(t, src.bareSandbox())
			})
		})
	}
}

// The public spelling has to reach the manifest as the name the API knows, or
// a --dry-run promoted to a --spec file would create a session on a template
// the server has never heard of.
func TestResolveAgentCreationSource_SandboxAliasReachesManifestAsCodingBase(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		t.Chdir(t.TempDir())
		config.Doit.Set(config.NS, doctl.ArgAgentTemplate, "sandbox")

		src, err := resolveAgentCreationSource(config)
		require.NoError(t, err)
		assert.True(t, src.bareSandbox())

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(src.manifest, &doc))
		assert.Equal(t, baseTemplateCodingBase, doc["template"])
	})
}

// The alias resolves before the agentless check, so pairing it with a managed
// harness is refused the same way coding-base is — and the error quotes what
// the caller typed, not the platform name they have never seen.
func TestResolveAgentCreationSource_SandboxAliasIsStillAgentless(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		t.Chdir(t.TempDir())
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "codex")
		config.Doit.Set(config.NS, doctl.ArgAgentTemplate, "sandbox")

		_, err := resolveAgentCreationSource(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--template sandbox ships no agent")
		assert.NotContains(t, err.Error(), baseTemplateCodingBase)
	})
}

// A team template is passed through rather than matched against the platform
// catalogue, so the implication cannot be keyed on the name being coding-base.
func TestResolveAgentCreationSource_TeamTemplateAloneImpliesBareSandbox(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		t.Chdir(t.TempDir())
		config.Doit.Set(config.NS, doctl.ArgAgentTemplate, "my-team-image")

		src, err := resolveAgentCreationSource(config)
		require.NoError(t, err)
		assert.True(t, src.bareSandbox())
	})
}

// Naming a harness still wins over the implication: --template only means
// "no agent" when no agent was asked for.
func TestResolveAgentCreationSource_ExplicitHarnessBeatsTemplateImplication(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		t.Chdir(t.TempDir())
		t.Setenv(openAIAPIKeyEnv, "sk-test")
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "codex")
		config.Doit.Set(config.NS, doctl.ArgAgentTemplate, "coding-codex")

		src, err := resolveAgentCreationSource(config)
		require.NoError(t, err)
		assert.False(t, src.bareSandbox())
	})
}

// The manifest --harness none generates has to survive doctl's own client-side
// validation. It did not: `none` was missing from knownAgentAdapters, so create
// refused its own generated manifest with "not a known adapter" before any
// request left the machine. Neither buildHarnessManifest nor
// resolveAgentCreationSource can catch that — validation runs after both — so
// this asserts the generated bytes against the validator directly.
func TestValidateAgentManifest_BareSandboxGeneratedManifestIsValid(t *testing.T) {
	raw, err := buildHarnessManifest(harnessManifestOpts{harness: bareSandboxAgent, name: "eval-runner"})
	require.NoError(t, err)

	out := validateAgentManifest(raw)
	assert.Empty(t, out.Errors, "doctl must accept the manifest it generated itself")
	assert.Empty(t, out.Warnings, "doctl must not generate a spelling it then warns about")
}

// The two spellings are equal: neither is a deprecated alias, and neither is
// merely declared the way openai-agents is.
func TestValidateAdapter_BareSandbox(t *testing.T) {
	for _, adapter := range []string{"none", "sandbox"} {
		var out agentManifestValidation
		validateAdapter(adapter, "agent", &out)
		assert.Emptyf(t, out.Errors, "%q", adapter)
		assert.Emptyf(t, out.Warnings, "%q must not warn", adapter)
	}
}

// Every --harness shape has to survive --secret. The two manifest formats
// disagree about what a secrets block looks like — legacy spec.secrets is a list
// of slots, flat top-level secrets is a map keyed by name — and doctl generates
// flat, so appending the list form produced bytes the API refused with "cannot
// unmarshal array into Go struct field .secrets of type
// map[string]agentspec.flatSecret". It went unnoticed because it only bites when
// the generated manifest declares no secrets of its own, which is every harness
// except codex, claude-code and codex-agentapi.
func TestInjectManifestSecrets_GeneratedManifestsStayFlatShaped(t *testing.T) {
	for _, harness := range []string{"opencode", "codex", "claude-code", "none"} {
		t.Run(harness, func(t *testing.T) {
			t.Setenv(openAIAPIKeyEnv, "sk-test")
			t.Setenv(anthropicAPIKeyEnv, "sk-ant-test")

			raw, err := buildHarnessManifest(harnessManifestOpts{harness: harness})
			require.NoError(t, err)

			out, err := injectManifestSecrets(raw, map[string]string{"TOKEN": "abc"})
			require.NoError(t, err)

			var doc map[string]any
			require.NoError(t, yaml.Unmarshal(out, &doc))
			secrets, ok := yamlMap(doc["secrets"])
			require.Truef(t, ok, "secrets must be a mapping on a flat manifest, got %T:\n%s", doc["secrets"], out)
			assert.Equal(t, "abc", secrets["TOKEN"])
		})
	}
}

// The legacy envelope keeps the list form: it is a different grammar, not an
// older spelling of the same one, and rewriting it would change how the server
// parses the document.
func TestInjectManifestSecrets_LegacyEnvelopeKeepsTheListForm(t *testing.T) {
	in := []byte(`apiVersion: agents.digitalocean.com/v1alpha1
kind: Agent
metadata:
  name: demo
spec:
  runtime:
    adapter: opencode
`)
	out, err := injectManifestSecrets(in, map[string]string{"TOKEN": "abc"})
	require.NoError(t, err)

	var doc map[string]any
	require.NoError(t, yaml.Unmarshal(out, &doc))
	spec, ok := yamlMap(doc["spec"])
	require.True(t, ok)
	_, isList := yamlList(spec["secrets"])
	assert.Truef(t, isList, "legacy spec.secrets must stay a list, got %T:\n%s", spec["secrets"], out)
}

// expectValidatePolicy stubs the server's policy check for a --harness create
// with the shipped default it should report, and fails the test unless the
// resulting line reached stderr.
func expectValidatePolicy(t *testing.T, tm *tcMocks, shipped godo.HostedAgentPolicyAction) {
	t.Helper()
	var stderr bytes.Buffer
	withUIEnv(t, ui.Plain(io.Discard, &stderr))
	t.Cleanup(func() {
		assert.Contains(t, stderr.String(), "permissions.default: "+string(shipped)+" (server will apply")
	})
	tm.hostedAgents.EXPECT().
		ValidatePolicy(gomock.Any(), gomock.Any()).
		Return(&godo.HostedAgentPolicyValidationResult{DefaultAction: shipped, DefaultActionRendered: shipped}, nil)
}

// allowValidatePolicy stubs the policy check for a --harness create that is
// made to fail: the check may be cancelled before it is sent, and no line prints.
func allowValidatePolicy(tm *tcMocks) {
	tm.hostedAgents.EXPECT().
		ValidatePolicy(gomock.Any(), gomock.Any()).
		Return(&godo.HostedAgentPolicyValidationResult{DefaultAction: godo.HostedAgentPolicyActionAsk}, nil).
		AnyTimes()
}

// An env alias must not expand a declared secret into a returned field (VULN-5937).
func TestStartSessionFromRawManifest_SecretIsNotExpandedIntoEnvAlias(t *testing.T) {
	const slot = "DOCTL_TEST_SESSION_SLOT"
	// Exported too: position, not missingness, is what refuses it.
	t.Setenv(slot, "ENVIRONMENT-VALUE-NOT-THE-SECRET")

	raw := []byte("name: alias\nagent: opencode\npermissions:\n  default: deny\nenv:\n  OTHER_KEY: ${" + slot + "}\nsecrets:\n  " + slot + ": SCOPED-SECRET-DO-NOT-UPLOAD\n")

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		// No CreateSessionFromManifest expectation: refused before any request.
		config.Out = io.Discard
		_, err := startSessionFromRawManifest(config, raw, false, "", nil)
		require.Error(t, err)
		assert.Contains(t, err.Error(), slot)
	})
}

// The guard must not over-block: an exported ${VAR} still expands here.
func TestStartSessionFromRawManifest_ExpandsEnvFromProcessEnv(t *testing.T) {
	const name = "DOCTL_TEST_SESSION_ENV_OK"
	t.Setenv(name, "expanded-from-env")

	raw := []byte("name: ok\nagent: opencode\npermissions:\n  default: deny\nenv:\n  VALUE: ${" + name + "}\n")

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), gomock.Any()).
			DoAndReturn(func(manifest []byte, _ *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				assert.Contains(t, string(manifest), "expanded-from-env")
				assert.NotContains(t, string(manifest), "${"+name+"}")
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_env_ok",
						Name:      "ok",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}, nil
			})
		config.Out = io.Discard
		_, err := startSessionFromRawManifest(config, raw, false, "", nil)
		require.NoError(t, err)
	})
}

// Expansion reads the process environment, never values from secret slots.
func TestStartSessionFromRawManifest_DoesNotExpandFromSecretValues(t *testing.T) {
	const (
		slot   = "DOCTL_TEST_SESSION_MANIFEST_SLOT"
		envVar = "DOCTL_TEST_SESSION_MANIFEST_ENV"
	)
	t.Setenv(envVar, "FROM-THE-ENVIRONMENT")

	raw := []byte("name: own\nagent: opencode\npermissions:\n  default: deny\nsecrets:\n  " + slot + ": FROM-THE-MANIFEST\nenv:\n  LABEL: ${" + envVar + "}\n")

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), gomock.Any()).
			DoAndReturn(func(manifest []byte, _ *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				assert.Contains(t, string(manifest), "LABEL: FROM-THE-ENVIRONMENT")
				assert.NotContains(t, string(manifest), "LABEL: FROM-THE-MANIFEST")
				assert.Contains(t, string(manifest), slot+": FROM-THE-MANIFEST")
				return &do.HostedAgentSession{
					HostedAgentSession: &godo.HostedAgentSession{
						SessionID: "sess_secret_source",
						Name:      "own",
						Status:    godo.HostedAgentSessionStatusProvisioning,
					},
				}, nil
			})
		config.Out = io.Discard
		_, err := startSessionFromRawManifest(config, raw, false, "", nil)
		require.NoError(t, err)
	})
}

// The constant is what every other assertion reads, so a change to it would
// move the tests with it. This pins the spelled-out default through the flag
// resolver.
func TestResolveAgentCreationSource_DefaultPermissionIsAsk(t *testing.T) {
	assert.Equal(t, "ask", defaultHarnessPermission)

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "opencode")
		src, err := resolveAgentCreationSource(config)
		require.NoError(t, err)

		var doc map[string]any
		require.NoError(t, yaml.Unmarshal(src.manifest, &doc))
		perms, ok := doc["permissions"].(map[any]any)
		require.True(t, ok)
		assert.Equal(t, "ask", perms["default"])
	})
}

// createWithPermissionCheck runs a --harness create (-o json, so it returns
// once the session exists) with the given --permission, the policy check
// answering as given, and returns what reached stderr.
func createWithPermissionCheck(t *testing.T, permission string, check func(tm *tcMocks)) string {
	t.Helper()
	prev := Output
	Output = "json"
	t.Cleanup(func() { Output = prev })
	var stderr bytes.Buffer
	withUIEnv(t, ui.Plain(&bytes.Buffer{}, &stderr))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		check(tm)
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), nil).
			Return(&do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{SessionID: "sess_perm"}}, nil)

		config.Out = &bytes.Buffer{}
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "opencode")
		if permission != "" {
			config.Doit.Set(config.NS, doctl.ArgAgentPermission, permission)
		}
		require.NoError(t, RunAgentsCreate(config))
	})
	return stderr.String()
}

func TestRunAgentsCreate_PrintsDowngradedPermission(t *testing.T) {
	var sent []byte
	out := createWithPermissionCheck(t, "allow", func(tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ValidatePolicy(gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, m []byte) (*godo.HostedAgentPolicyValidationResult, error) {
				sent = m
				return &godo.HostedAgentPolicyValidationResult{
					DefaultAction:         godo.HostedAgentPolicyActionAsk,
					DefaultActionRendered: godo.HostedAgentPolicyActionAsk,
				}, nil
			})
	})
	assert.Contains(t, string(sent), "default: allow", "the check sees the manifest create sends")
	assert.Equal(t, "permissions.default: ask (server will apply; requested allow)\n", out)
}

func TestRunAgentsCreate_PrintsEnforcedPermissionWhenItDiffers(t *testing.T) {
	out := createWithPermissionCheck(t, "allow", func(tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ValidatePolicy(gomock.Any(), gomock.Any()).
			Return(&godo.HostedAgentPolicyValidationResult{
				DefaultAction:         godo.HostedAgentPolicyActionAllow,
				DefaultActionRendered: godo.HostedAgentPolicyActionAsk,
				DefaultActionReason:   "the agent cannot enforce allow",
			}, nil)
	})
	assert.Equal(t, "permissions.default: allow (server will apply; the agent enforces ask: the agent cannot enforce allow)\n", out)
}

func TestRunAgentsCreate_PermissionCheckFailureDoesNotBlockCreate(t *testing.T) {
	out := createWithPermissionCheck(t, "allow", func(tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ValidatePolicy(gomock.Any(), gomock.Any()).
			Return(nil, errors.New("boom"))
	})
	assert.Equal(t, "permissions.default: allow (requested; server check failed: request failed)\n", out)
}

func TestRunAgentsCreate_PermissionCheckFailureHidesRequestDetails(t *testing.T) {
	out := createWithPermissionCheck(t, "allow", func(tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ValidatePolicy(gomock.Any(), gomock.Any()).
			Return(nil, &godo.ErrorResponse{
				Response:  &http.Response{StatusCode: http.StatusServiceUnavailable},
				Message:   "try again later",
				RequestID: "req-123",
			})
	})
	assert.Equal(t, "permissions.default: allow (requested; server check failed: try again later)\n", out)
}

func TestRunAgentsCreate_PermissionCheckHasADeadline(t *testing.T) {
	var deadline time.Time
	var ok bool
	out := createWithPermissionCheck(t, "allow", func(tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ValidatePolicy(gomock.Any(), gomock.Any()).
			DoAndReturn(func(ctx context.Context, _ []byte) (*godo.HostedAgentPolicyValidationResult, error) {
				deadline, ok = ctx.Deadline()
				return nil, context.DeadlineExceeded
			})
	})
	require.True(t, ok, "a slow policy check must not stall create")
	assert.WithinDuration(t, time.Now().Add(permissionCheckTimeout), deadline, 2*time.Second)
	assert.Equal(t, "permissions.default: allow (requested; server check failed: timed out)\n", out)
}

func TestRunAgentsCreate_PermissionMatchingRequestIsPlain(t *testing.T) {
	out := createWithPermissionCheck(t, "", func(tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ValidatePolicy(gomock.Any(), gomock.Any()).
			Return(&godo.HostedAgentPolicyValidationResult{
				DefaultAction:         godo.HostedAgentPolicyActionAsk,
				DefaultActionRendered: godo.HostedAgentPolicyActionAsk,
			}, nil)
	})
	assert.Equal(t, "permissions.default: ask (server will apply)\n", out)
}

// A failed create has no session to describe the policy of.
func TestRunAgentsCreate_FailedCreatePrintsNoPermission(t *testing.T) {
	var stderr bytes.Buffer
	withUIEnv(t, ui.Plain(io.Discard, &stderr))
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ValidatePolicy(gomock.Any(), gomock.Any()).
			Return(&godo.HostedAgentPolicyValidationResult{DefaultAction: godo.HostedAgentPolicyActionAsk}, nil)
		tm.hostedAgents.EXPECT().CreateSessionFromManifest(gomock.Any(), nil).Return(nil, assertCalledErr)
		config.Out = &bytes.Buffer{}
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "opencode")
		require.ErrorIs(t, RunAgentsCreate(config), assertCalledErr)
	})
	assert.NotContains(t, stderr.String(), "permissions.default")
}

// The default ask with --prompt and nothing to approve it would leave the run
// waiting forever, so a create with no terminal refuses before any API call;
// gomock fails the test if one is made.
func TestRunAgentsCreate_UnattendedDefaultAskRefuses(t *testing.T) {
	stubInteractiveTerminal(t, false)
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = &bytes.Buffer{}
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "opencode")
		config.Doit.Set(config.NS, doctl.ArgAgentTriggerPrompt, "fix the tests")
		err := RunAgentsCreate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--on-hitl approve")
		assert.Contains(t, err.Error(), "--permission allow")
	})
}

func TestRefuseUnattendedAsk_PassesWhenSomethingCanApprove(t *testing.T) {
	ask := &agentCreationSource{permission: "ask", prompt: "go"}
	cases := []struct {
		name        string
		interactive bool
		explicit    bool
		onHITL      godo.HostedAgentHITLOutcome
		src         *agentCreationSource
	}{
		{name: "terminal", interactive: true, src: ask},
		{name: "explicit --permission ask", explicit: true, src: ask},
		{name: "--on-hitl", onHITL: "approve", src: ask},
		{name: "no prompt", src: &agentCreationSource{permission: "ask"}},
		{name: "allow", src: &agentCreationSource{permission: "allow", prompt: "go"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			stubInteractiveTerminal(t, tc.interactive)
			withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
				if tc.explicit {
					config.Doit.Set(config.NS, doctl.ArgAgentPermission, "ask")
				}
				assert.NoError(t, refuseUnattendedAsk(config, tc.src, tc.onHITL))
			})
		})
	}
}

func TestRunAgentsCreate_PermissionCheckWithNoDefaultCountsAsFailed(t *testing.T) {
	out := createWithPermissionCheck(t, "allow", func(tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ValidatePolicy(gomock.Any(), gomock.Any()).
			Return(&godo.HostedAgentPolicyValidationResult{}, nil)
	})
	assert.Equal(t, "permissions.default: allow (requested; server check failed: no default in the response)\n", out)
}

// What the policy check sees has to be what create sends, expansion included
// (ANTHROPIC_API_KEY is a ${VAR} reference until create resolves it), except
// for secret values, which only create needs.
func TestRunAgentsCreate_PermissionCheckSeesTheManifestCreateSendsWithoutSecrets(t *testing.T) {
	t.Setenv(anthropicAPIKeyEnv, "sk-ant-from-env")
	var validated, created []byte
	withUIEnv(t, ui.Plain(io.Discard, io.Discard))
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.hostedAgents.EXPECT().
			ValidatePolicy(gomock.Any(), gomock.Any()).
			DoAndReturn(func(_ context.Context, m []byte) (*godo.HostedAgentPolicyValidationResult, error) {
				validated = append([]byte(nil), m...)
				return &godo.HostedAgentPolicyValidationResult{DefaultAction: godo.HostedAgentPolicyActionAsk}, nil
			})
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), gomock.Any()).
			DoAndReturn(func(m []byte, _ *godo.HostedAgentManifestCreateOptions) (*do.HostedAgentSession, error) {
				created = append([]byte(nil), m...)
				return nil, assertCalledErr
			})
		config.Out = &bytes.Buffer{}
		config.Doit.Set(config.NS, doctl.ArgAgentHarness, "claude-code")
		require.ErrorIs(t, RunAgentsCreate(config), assertCalledErr)
	})
	require.NotEmpty(t, validated)
	assert.Contains(t, string(created), "sk-ant-from-env", "expansion must have changed the bytes")
	assert.NotContains(t, string(validated), "sk-ant-from-env")
	assert.Equal(t, string(redactManifestSecrets(created)), string(validated))
}

func TestRunAgentsCreate_SpecDoesNotValidatePolicy(t *testing.T) {
	var stderr bytes.Buffer
	withUIEnv(t, ui.Plain(&bytes.Buffer{}, &stderr))

	spec := t.TempDir() + "/agents.yaml"
	require.NoError(t, os.WriteFile(spec, []byte("name: demo\nagent: opencode\n"), 0o600))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		// No ValidatePolicy expectation: gomock fails the test if it is called.
		tm.hostedAgents.EXPECT().
			CreateSessionFromManifest(gomock.Any(), nil).
			Return(nil, assertCalledErr)

		config.Out = &bytes.Buffer{}
		config.Doit.Set(config.NS, doctl.ArgAgentSpec, spec)
		require.ErrorIs(t, RunAgentsCreate(config), assertCalledErr)
	})
	assert.NotContains(t, stderr.String(), "permissions.default")
}

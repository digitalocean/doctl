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
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/internal/askhints"
	"github.com/digitalocean/doctl/internal/askhistory"
	"github.com/digitalocean/doctl/internal/ui"
	"github.com/digitalocean/godo"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func sseStream(sse string) *do.AskStream {
	return do.NewAskStream(io.NopCloser(strings.NewReader(sse)))
}

func planStream(t *testing.T, p do.AskPlan) *do.AskStream {
	t.Helper()
	b, err := json.Marshal(p)
	require.NoError(t, err)
	return sseStream("event: plan\ndata: " + string(b) + "\n\nevent: done\ndata: {\"finish_reason\":\"stop\"}\n\n")
}

// sep is the field separator drawn between labels.
func sep() string { return " " + uiEnv().Glyphs().Separator + " " }

// askEnv stubs everything doctl ask reads from the machine. history is
// written to a temporary, signed history file; input is what the user types.
type askEnv struct {
	store askhistory.Store
}

func stubAsk(t *testing.T, input string, history ...askhistory.Entry) *askEnv {
	t.Helper()
	key := []byte("0123456789abcdef0123456789abcdef")
	env := &askEnv{store: askhistory.Store{
		Path: filepath.Join(t.TempDir(), askhistory.FileName),
		Key:  func() ([]byte, error) { return key, nil },
	}}
	for _, e := range history {
		require.NoError(t, env.store.Append(e))
	}

	prev := struct {
		stdin   io.Reader
		piped   func() bool
		history func() askhistory.Store
		lookups func(*CmdConfig) map[string][]string
	}{askStdin, askStdinPiped, askHistory, askLookups}
	t.Cleanup(func() {
		askStdin, askStdinPiped = prev.stdin, prev.piped
		askHistory, askLookups = prev.history, prev.lookups
		askHistoryWarned = false
		viper.Set("output", "")
	})

	askStdin = strings.NewReader(input)
	askHistoryWarned = false
	askStdinPiped = func() bool { return false }
	askHistory = func() askhistory.Store { return env.store }
	askLookups = func(*CmdConfig) map[string][]string { return map[string][]string{"regions": {"nyc3"}} }
	return env
}

func TestAskCommand(t *testing.T) {
	cmd := Ask()
	assert.Equal(t, "ask", cmd.Name())
	assert.True(t, cmd.Hidden)

	var names []string
	for _, sub := range cmd.Commands() {
		names = append(names, sub.Name())
	}
	assert.ElementsMatch(t, []string{"explain", "suggest", "propose", "inference", "history"}, names)

	f := cmd.Flags().Lookup(argAskHistory)
	require.NotNil(t, f)
	assert.Equal(t, "5", f.DefValue)
}

func TestRunAskExplainStreamsAnswer(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "", askhistory.Entry{Command: "doctl compute droplet list"})
		logFile := filepath.Join(t.TempDir(), "out.log")
		require.NoError(t, os.WriteFile(logFile, []byte("Error: 422 size is not available\n"), 0o600))

		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"why", "did", "this", "fail?"}
		config.Doit.Set(config.NS, argAskHistory, 5)
		config.Doit.Set(config.NS, argAskFile, logFile)

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeExplain, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ do.AskMode, req do.AskRequest) (*do.AskStream, error) {
				assert.Equal(t, "why did this fail?", req.Question)
				assert.Equal(t, "Error: 422 size is not available", req.Output)
				require.Len(t, req.History, 1)
				assert.Equal(t, "doctl compute droplet list", req.History[0].Command)
				require.NotNil(t, req.HistoryVerified)
				assert.True(t, *req.HistoryVerified)
				assert.Nil(t, req.Lookups, "explain sends no lookups")
				return sseStream(
					"event: delta\ndata: {\"text\":\"What hap\"}\n\n" +
						"event: delta\ndata: {\"text\":\"pened: the size is not offered.\\nEvidence: \"}\n\n" +
						"event: delta\ndata: {\"text\":\"the 422.\"}\n\n" +
						"event: done\ndata: {\"finish_reason\":\"stop\"}\n\n"), nil
			})

		require.NoError(t, RunAskExplain(config))
		assert.Equal(t, "What happened: the size is not offered.\nEvidence: the 422.\n", out.String())
	})
}

func TestRunAskExplainDefaultsToLastFailure(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "",
			askhistory.Entry{Command: "doctl compute droplet create web --size s-99", ExitCode: 1, Error: "422 size is not available", Status: 422, Hint: "run doctl compute size list"},
			askhistory.Entry{Command: "doctl account get"},
		)
		config.Out = io.Discard
		config.Doit.Set(config.NS, argAskHistory, 5)

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeExplain, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ do.AskMode, req do.AskRequest) (*do.AskStream, error) {
				assert.Equal(t, "$ doctl compute droplet create web --size s-99\n422 size is not available\nstatus: 422\ndoctl suggested: run doctl compute size list", req.Output)
				assert.Equal(t, 422, req.History[0].Status)
				assert.Equal(t, "run doctl compute size list", req.History[0].Hint)
				return sseStream("event: done\ndata: {}\n\n"), nil
			})
		require.NoError(t, RunAskExplain(config))
	})
}

func TestRunAskExplainNothingToExplain(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "", askhistory.Entry{Command: "doctl account get"})
		config.Doit.Set(config.NS, argAskHistory, 5)

		var af askFailure
		require.ErrorAs(t, RunAskExplain(config), &af)
		assert.Contains(t, af.Error(), "nothing to explain")
	})
}

func TestRunAskExplainKeepsTheEndOfLongOutput(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, strings.Repeat("x", maxExplainOutputRunes)+"THE ERROR")
		askStdinPiped = func() bool { return true }
		config.Out = io.Discard

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeExplain, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ do.AskMode, req do.AskRequest) (*do.AskStream, error) {
				assert.Len(t, []rune(req.Output), maxExplainOutputRunes)
				assert.True(t, strings.HasSuffix(req.Output, "THE ERROR"))
				return sseStream("event: done\ndata: {}\n\n"), nil
			})
		require.NoError(t, RunAskExplain(config))
	})
}

const testDestructiveWarning = "This permanently deletes or overwrites resources, or causes downtime. Check the IDs before you run it."

// suggestPlan is classified as the service would send it, except the last
// step, which the service under-labels so doctl's own floor raises it.
var suggestPlan = do.AskPlan{
	Version: 1,
	Answer:  "Create the droplet.",
	Steps: []do.AskPlanStep{
		{Index: 1, Kind: do.AskStepDoctl, Command: "doctl compute droplet create web-1 --region nyc3 --size s-1vcpu-1gb --image ubuntu-24-04-x64",
			Risk: "mutating", RiskSource: "catalog", Idempotent: boolPtr(false), Rationale: "nyc3 is available"},
		{Index: 2, Kind: do.AskStepDoctl, Command: "doctl compute droplet delete <droplet-id> --force", Placeholders: []string{"<droplet-id>"},
			Risk: "destructive", RiskSource: "catalog", Idempotent: boolPtr(true), Warning: testDestructiveWarning},
		{Index: 3, Kind: do.AskStepDoctl, Command: "doctl compute droplet list --not-a-flag", Risk: "read-only", RiskSource: "catalog", Idempotent: boolPtr(true)},
		{Index: 4, Kind: do.AskStepDoctl, Command: "doctl kubernetes cluster delete prod", Risk: "read-only", RiskSource: "model"},
	},
	Notes: []string{"Billing starts at creation."},
}

func TestRunAskSuggestPrintsReviewedPlan(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"a", "small", "droplet"}

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeSuggest, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ do.AskMode, req do.AskRequest) (*do.AskStream, error) {
				assert.Equal(t, []string{"nyc3"}, req.Lookups["regions"])
				assert.Empty(t, req.History, "--history 0 sends no commands")
				assert.Nil(t, req.HistoryVerified, "no history, no verification")
				return planStream(t, suggestPlan), nil
			})

		require.NoError(t, RunAskSuggest(config))
		got := out.String()
		g := uiEnv().Glyphs()
		assert.Contains(t, got, "Create the droplet.\n\nSUGGESTED COMMANDS\n")
		assert.Contains(t, got, "\n\n  4 steps"+sep()+"2 destructive, 1 mutating, 1 read-only\n")
		assert.Contains(t, got, "SUGGESTED COMMANDS\n  1.  mutating\n\n"+
			"        doctl compute droplet create web-1 \\\n"+
			"          --region nyc3 \\\n"+
			"          --size s-1vcpu-1gb \\\n"+
			"          --image ubuntu-24-04-x64\n\n"+
			"      why  nyc3 is available\n\n  2.  ")
		assert.Contains(t, got, "  2.  destructive"+sep()+"safe to retry\n"+
			"      "+g.Warning+" This permanently deletes or overwrites resources, or causes downtime.\n"+
			"        Check the IDs before you run it.\n\n"+
			"        doctl compute droplet delete <droplet-id> --force\n")
		assert.Contains(t, got, "\n      "+g.Warning+" fill in <droplet-id> first\n")
		assert.Contains(t, got, "\n      "+g.Warning+" doctl compute droplet list has no flag --not-a-flag\n")
		assert.Contains(t, got, "  4.  destructive\n\n        doctl kubernetes cluster delete prod\n")
		assert.True(t, strings.HasSuffix(got, "NOTES\n  "+g.Bullet+" Billing starts at creation.\n"), "the notes end the output:\n%s", got)
		assert.NotContains(t, got, "Action Gateway")
	})
}

func TestRunAskSuggestJSON(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		viper.Set("output", "json")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"goal"}

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeSuggest, gomock.Any()).Return(planStream(t, suggestPlan), nil)
		require.NoError(t, RunAskSuggest(config))

		var got struct {
			Version int `json:"version"`
			Steps   []struct {
				Risk       string   `json:"risk"`
				RiskSource string   `json:"risk_source"`
				Idempotent *bool    `json:"idempotent"`
				Warning    string   `json:"warning"`
				Runnable   bool     `json:"runnable"`
				Problems   []string `json:"problems"`
			} `json:"steps"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		assert.Equal(t, 1, got.Version)
		require.Len(t, got.Steps, 4)
		assert.Equal(t, "mutating", got.Steps[0].Risk)
		assert.Equal(t, "catalog", got.Steps[0].RiskSource)
		assert.True(t, got.Steps[0].Runnable)
		assert.False(t, got.Steps[1].Runnable)
		assert.Equal(t, testDestructiveWarning, got.Steps[1].Warning)
		assert.True(t, *got.Steps[1].Idempotent)
		assert.Equal(t, "destructive", got.Steps[3].Risk, "doctl raises a delete the service under-labeled")
		assert.Equal(t, "doctl", got.Steps[3].RiskSource)
		assert.NotContains(t, out.String(), "tool-registry-manifest")
		assert.NotContains(t, out.String(), `"tool`)
	})
}

func TestReviewStepUsesTheServiceClassification(t *testing.T) {
	r := reviewStep(do.AskPlanStep{
		Kind: do.AskStepDoctl, Command: "doctl compute droplet get 'web 1'", Argv: []string{"doctl", "compute", "droplet", "get", "web 1"},
		Risk: "read-only", RiskSource: "catalog",
	}, false)
	assert.True(t, r.Runnable, r.Problems)
	assert.Equal(t, askhints.ReadOnly, r.Risk)
	assert.Equal(t, "catalog", r.RiskSource)
	assert.Equal(t, []string{"doctl", "compute", "droplet", "get", "web 1"}, r.argv)

	r = reviewStep(do.AskPlanStep{Command: "doctl compute droplet get web-1", Argv: []string{"doctl", "compute", "droplet", "delete", "web-1"}}, false)
	assert.Equal(t, []string{"the command does not match its arguments"}, r.Problems)
	assert.Equal(t, askhints.Mutating, r.Risk, "a step doctl cannot check is at least mutating")

	r = reviewStep(do.AskPlanStep{Command: "doctl compute droplet-action power-off 1", Risk: "read-only", RiskSource: "rule"}, false)
	assert.Equal(t, askhints.Mutating, r.Risk)
	assert.Equal(t, "doctl", r.RiskSource)
}

func TestRunAskSuggestTextAnswer(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"goal"}

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeSuggest, gomock.Any()).Return(sseStream(
			"event: delta\ndata: {\"text\":\"doctl can't do that.\\n\"}\n\nevent: done\ndata: {\"finish_reason\":\"stop\"}\n\n"), nil)
		require.NoError(t, RunAskSuggest(config))
		assert.Equal(t, "doctl can't do that.\n", out.String())
	})
}

var proposePlan = do.AskPlan{
	Answer: "Snapshot, then resize.",
	Steps: []do.AskPlanStep{
		{Index: 1, Kind: do.AskStepDoctl, Command: "doctl compute droplet-action snapshot 123 --snapshot-name pre --wait", Risk: "mutating", RiskSource: "catalog"},
		{Index: 2, Kind: do.AskStepDoctl, Command: "doctl compute droplet-action rebuild 123 --image ubuntu-24-04-x64 --wait", Risk: "destructive", RiskSource: "catalog", Warning: testDestructiveWarning},
	},
}

func TestRunAskProposePrintsAndSaves(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		script := filepath.Join(t.TempDir(), "plan.sh")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"rebuild", "123"}
		config.Doit.Set(config.NS, argAskSave, script)

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModePropose, gomock.Any()).Return(planStream(t, proposePlan), nil)
		require.NoError(t, RunAskPropose(config), "a terminal is never asked anything")

		got := out.String()
		assert.Contains(t, got, "PROPOSED STEPS\n")
		assert.Contains(t, got, "\n  2 steps"+sep()+"1 destructive, 1 mutating\n")
		assert.NotContains(t, got, "RUN THESE YOURSELF")

		b, err := os.ReadFile(script)
		require.NoError(t, err)
		assert.Contains(t, string(b), "# Proposed by doctl ask propose.")
		assert.Contains(t, string(b), "# Step 2: destructive\ndoctl compute droplet-action rebuild 123 --image ubuntu-24-04-x64 --wait\n")
	})
}

var inferencePlan = do.AskPlan{
	Answer: "Set up serverless inference in workspace demo.",
	Parameters: []do.AskPlanParameter{
		{Name: "workspace", Value: "demo", Source: "from your question"},
		{Name: "model", Value: "llama3.3-70b-instruct"},
	},
	Steps: []do.AskPlanStep{
		{Kind: do.AskStepDoctl, Command: "doctl compute region list", Risk: "read-only", Description: "Check access."},
		{Kind: do.AskStepHTTP, Command: `curl -X POST https://api.digitalocean.com/v2/gen-ai/workspaces -d '{"name":"demo"}'`, Risk: "mutating", Description: "Create the workspace."},
		{Kind: do.AskStepHTTP, Command: `curl -X POST https://api.digitalocean.com/v2/gen-ai/models/api_keys -d '{"name":"demo-key"}'`, Risk: "mutating", Description: "Create a model API key."},
		{Kind: do.AskStepHTTP, Command: "curl https://inference.do-ai.run/v1/chat/completions", Risk: "read-only"},
	},
}

func TestRunAskInferencePrintsAndSavesEveryStep(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		script := filepath.Join(t.TempDir(), "setup.sh")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"chat", "with", "llama"}
		config.Doit.Set(config.NS, argAskSave, script)

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeInference, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ do.AskMode, req do.AskRequest) (*do.AskStream, error) {
				assert.Equal(t, "chat with llama", req.Question)
				assert.Nil(t, req.Lookups)
				return planStream(t, inferencePlan), nil
			})
		require.NoError(t, RunAskInference(config))

		got := out.String()
		assert.Contains(t, got, "PARAMETERS\n  workspace   demo"+sep()+"from your question\n  model       llama3.3-70b-instruct\n")
		assert.Contains(t, got, "SETUP STEPS\n")
		assert.Contains(t, got, "\n  4 steps"+sep()+"2 mutating, 2 read-only\n")
		assert.Contains(t, got, "mutating"+sep()+"not a doctl command")
		assert.NotContains(t, got, "not a single doctl command")
		assert.NotContains(t, got, "RUN THESE YOURSELF")

		b, err := os.ReadFile(script)
		require.NoError(t, err)
		assert.Contains(t, string(b), "# Proposed by doctl ask inference.")
		assert.Contains(t, string(b), "\ndoctl compute region list\n")
		assert.Contains(t, string(b), "# Not a doctl command, so doctl did not check it. Review it, then uncomment it.\n# curl -X POST")
		assert.Contains(t, string(b), "api_keys", "every step is saved")
		assert.NotContains(t, string(b), "\ncurl ")
	})
}

func TestRunAskInferenceWithoutATerminal(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		viper.Set("output", "json")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"goal"}

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeInference, gomock.Any()).Return(planStream(t, inferencePlan), nil)
		require.NoError(t, RunAskInference(config))

		var got struct {
			Parameters []do.AskPlanParameter `json:"parameters"`
			Steps      []struct {
				External bool `json:"external"`
			} `json:"steps"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		assert.Equal(t, inferencePlan.Parameters, got.Parameters)
		require.Len(t, got.Steps, 4)
		assert.False(t, got.Steps[0].External)
		assert.True(t, got.Steps[1].External)
	})
}

func TestReviewStepRejectsExternalOutsideInference(t *testing.T) {
	r := reviewStep(do.AskPlanStep{Kind: do.AskStepHTTP, Command: "curl https://example.com"}, false)
	assert.False(t, r.External)
	assert.Equal(t, []string{"not a single doctl command"}, r.Problems)

	r = reviewStep(do.AskPlanStep{Command: "curl https://example.com"}, true)
	assert.False(t, r.External, "only a step the service marked http is external")

	r = reviewStep(do.AskPlanStep{Command: "doctl ask history"}, true)
	assert.Equal(t, []string{"doctl ask cannot run itself"}, r.Problems)
}

func TestAskCommandRouting(t *testing.T) {
	for args, want := range map[string]string{
		"ask":                 "doctl ask",
		"ask explain":         "doctl ask explain",
		"ask inference":       "doctl ask inference",
		"harness-runtime ask": "doctl harness-runtime prompt",
	} {
		cmd, _, err := DoitCmd.Find(strings.Fields(args))
		require.NoError(t, err, args)
		assert.Equal(t, want, cmd.CommandPath(), args)
	}
}

const longCurl = `curl -X POST -H "Authorization: Bearer $DIGITALOCEAN_TOKEN" -H "Content-Type: application/json" https://api.digitalocean.com/v2/gen-ai/workspaces -d '{"name":"demo","description":"a b  c"}'`

// joinContinuations undoes commandLines: each continuation and the indent
// after it become the single space it replaced.
func joinContinuations(lines []string) string {
	return strings.ReplaceAll(strings.Join(lines, "\n"), " \\\n"+strings.Repeat(" ", len(planContinueIndent)-len(planCommandIndent)), " ")
}

func TestCommandLines(t *testing.T) {
	assert.Equal(t, []string{"doctl compute droplet list"}, commandLines("doctl compute droplet list", 72), "a command that fits stays on one line")

	lines := commandLines(longCurl, 72)
	assert.Equal(t, []string{
		`curl -X POST \`,
		`  -H "Authorization: Bearer $DIGITALOCEAN_TOKEN" \`,
		`  -H "Content-Type: application/json" \`,
		`  https://api.digitalocean.com/v2/gen-ai/workspaces \`,
		`  -d '{"name":"demo","description":"a b  c"}'`,
	}, lines)
	assert.Equal(t, longCurl, joinContinuations(lines))

	doctlCmd := "doctl compute droplet create web-2 --region nyc3 --size s-2vcpu-4gb --image=ubuntu-24-04-x64 --tag-names web,production --enable-monitoring --wait"
	lines = commandLines(doctlCmd, 72)
	assert.Equal(t, []string{
		`doctl compute droplet create web-2 \`,
		`  --region nyc3 \`,
		`  --size s-2vcpu-4gb \`,
		`  --image=ubuntu-24-04-x64 \`,
		`  --tag-names web,production \`,
		`  --enable-monitoring \`,
		`  --wait`,
	}, lines)
	assert.Equal(t, doctlCmd, joinContinuations(lines))

	unbalanced := `curl -X POST -H "Authorization: Bearer $DIGITALOCEAN_TOKEN -d '{"name":"demo"}' https://api.digitalocean.com/v2/gen-ai/workspaces`
	assert.Equal(t, []string{unbalanced}, commandLines(unbalanced, 40), "a command that cannot be split into words is left as it is")
}

func TestShellWordsKeepsQuotesIntact(t *testing.T) {
	words, err := shellWords(`curl -H "a \"b\" c" -d '{"x": "y z"}' a\ b`)
	require.NoError(t, err)
	assert.Equal(t, []string{`curl`, `-H`, `"a \"b\" c"`, `-d`, `'{"x": "y z"}'`, `a\ b`}, words)
}

func TestRunAskInferenceSplitsLongCommands(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"goal"}

		plan := do.AskPlan{
			Parameters: []do.AskPlanParameter{{Name: "workspace", Value: "demo"}, {Name: "a_much_longer_name", Value: "x"}},
			Steps: []do.AskPlanStep{{
				Kind:        do.AskStepHTTP,
				Command:     longCurl,
				Risk:        "mutating",
				Description: "Create the workspace demo, which holds the model access keys and the agents that use them.",
				Rationale:   "Every later step needs a workspace, and creating one is the only step here that cannot be undone from the API.",
			}},
			Notes: []string{"Billing starts with the first request, and serverless inference is billed per token for both input and output."},
		}
		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeInference, gomock.Any()).Return(planStream(t, plan), nil)
		require.NoError(t, RunAskInference(config))

		got := out.String()
		assert.Contains(t, got, "PARAMETERS\n  workspace   demo\n  a_much_longer_name  x\n", "names pad to a fixed column, and longer ones push past it")
		assert.Contains(t, got, "SETUP STEPS\n"+
			"  1.  Create the workspace demo, which holds the model access keys and the\n"+
			"      agents that use them.\n"+
			"      mutating"+sep()+"not a doctl command\n\n"+
			"        curl -X POST \\\n"+
			"          -H \"Authorization: Bearer $DIGITALOCEAN_TOKEN\" \\\n"+
			"          -H \"Content-Type: application/json\" \\\n"+
			"          https://api.digitalocean.com/v2/gen-ai/workspaces \\\n"+
			"          -d '{\"name\":\"demo\",\"description\":\"a b  c\"}'\n\n"+
			"      why  Every later step needs a workspace, and creating one is the only step\n"+
			"           here that cannot be undone from the API.\n\n"+
			"  1 step"+sep()+"1 mutating\n")
		assert.Contains(t, got, "NOTES\n  "+uiEnv().Glyphs().Bullet+" Billing starts with the first request, and serverless inference is billed\n    per token for both input and output.\n")
		for _, l := range strings.Split(got, "\n") {
			assert.LessOrEqual(t, len([]rune(l)), 80, "wrapped to 80 columns without a terminal: %q", l)
		}

		var cmdLines []string
		for _, l := range strings.Split(got, "\n") {
			if strings.HasPrefix(l, planCommandIndent+"curl ") || len(cmdLines) > 0 {
				cmdLines = append(cmdLines, strings.TrimPrefix(l, planCommandIndent))
				if !strings.HasSuffix(l, `\`) {
					break
				}
			}
		}
		assert.Equal(t, longCurl, joinContinuations(cmdLines), "the printed lines run as the original command")
	})
}

func TestRunAskAnswersOneQuestion(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "now delete it\n")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"list", "my", "droplets"}

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeAsk, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ do.AskMode, req do.AskRequest) (*do.AskStream, error) {
				assert.Equal(t, "list my droplets", req.Question)
				assert.Equal(t, []string{"nyc3"}, req.Lookups["regions"])
				return planStream(t, do.AskPlan{Steps: []do.AskPlanStep{{Command: "doctl compute droplet list", Risk: "read-only"}}}), nil
			})

		require.NoError(t, RunAsk(config), "standard input is never read for a follow-up")
		assert.Contains(t, out.String(), "COMMANDS\n")
		assert.Contains(t, out.String(), "\n  1 step"+sep()+"1 read-only\n")
	})
}

func TestRunAskPrintsStreamedPartsOnce(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"list", "my", "droplets"}

		step := `{"index":1,"kind":"doctl","command":"doctl compute droplet list","argv":["doctl","compute","droplet","list"],` +
			`"risk":"read-only","risk_source":"catalog","idempotent":true,"some_future_field":1}`
		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeAsk, gomock.Any()).Return(sseStream(
			"event: status\ndata: {\"state\":\"searching\"}\n\n"+
				"event: answer\ndata: {\"text\":\"List them.\"}\n\n"+
				"event: step\ndata: "+step+"\n\n"+
				"event: note\ndata: {\"text\":\"Needs a token.\"}\n\n"+
				"event: plan\ndata: {\"answer\":\"List them.\",\"steps\":["+step+"],\"notes\":[\"Needs a token.\"]}\n\n"+
				"event: done\ndata: {\"finish_reason\":\"stop\"}\n\n"), nil)

		require.NoError(t, RunAsk(config))
		assert.Equal(t, "List them.\n\nCOMMANDS\n"+
			"  1.  read-only\n\n        doctl compute droplet list\n\n"+
			"  1 step"+sep()+"1 read-only\n\nNOTES\n  "+uiEnv().Glyphs().Bullet+" Needs a token.\n", out.String())
	})
}

func TestRunAskWithoutATerminal(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"q"}

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeAsk, gomock.Any()).Return(planStream(t, do.AskPlan{
			Steps: []do.AskPlanStep{{Command: "doctl compute droplet list"}},
		}), nil)
		require.NoError(t, RunAsk(config))
		assert.Contains(t, out.String(), "doctl compute droplet list")
	})
}

func TestRunAskRequiresQuestion(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		config.Args = []string{"  "}
		assert.Error(t, RunAsk(config))
	})
}

func TestAskRejectsLongQuestions(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		config.Args = []string{strings.Repeat("é", maxAskQuestionRunes+1)}
		var af askFailure
		require.ErrorAs(t, RunAskSuggest(config), &af)
		assert.Contains(t, af.Error(), "8001 characters; doctl ask takes at most 8000")
	})
}

func TestAskHistoryFlagBounds(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		config.Args = []string{"q"}
		config.Doit.Set(config.NS, argAskHistory, askhistory.Max+1)
		assert.ErrorContains(t, RunAskSuggest(config), "--history must be between 0 and 5")
	})
}

func TestAskHistorySendsOnlyTheLastN(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var entries []askhistory.Entry
		for _, c := range []string{"a", "b", "c", "d", "e", "f"} {
			entries = append(entries, askhistory.Entry{Command: "doctl " + c})
		}
		stubAsk(t, "", entries...)
		config.Out = io.Discard
		config.Args = []string{"q"}
		config.Doit.Set(config.NS, argAskHistory, 3)

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeSuggest, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ do.AskMode, req do.AskRequest) (*do.AskStream, error) {
				require.Len(t, req.History, 3)
				assert.Equal(t, "doctl d", req.History[0].Command)
				assert.Equal(t, "doctl f", req.History[2].Command)
				return sseStream("event: done\ndata: {}\n\n"), nil
			})
		require.NoError(t, RunAskSuggest(config))
	})
}

func TestAskHistoryTamperingIsReported(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		env := stubAsk(t, "",
			askhistory.Entry{Command: "doctl account get"},
			askhistory.Entry{Command: "doctl compute droplet list"},
		)
		b, err := os.ReadFile(env.store.Path)
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(env.store.Path, bytes.Replace(b, []byte("doctl account get"), []byte("doctl account ratelimit"), 1), 0o600))

		config.Out = io.Discard
		config.Args = []string{"q"}
		config.Doit.Set(config.NS, argAskHistory, 5)

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeSuggest, gomock.Any()).DoAndReturn(
			func(_ context.Context, _ do.AskMode, req do.AskRequest) (*do.AskStream, error) {
				require.NotNil(t, req.HistoryVerified)
				assert.False(t, *req.HistoryVerified)
				for _, e := range req.History {
					assert.NotEqual(t, "doctl account ratelimit", e.Command, "an edited entry is never sent")
				}
				return sseStream("event: done\ndata: {}\n\n"), nil
			})
		require.NoError(t, RunAskSuggest(config))
		assert.True(t, askHistoryWarned)
	})
}

func TestRunAskHistoryShowsAndClears(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		ranAt := time.Date(2026, 10, 22, 10, 2, 0, 0, time.Local)
		env := stubAsk(t, "",
			askhistory.Entry{Command: "doctl compute region list", RanAt: ranAt},
			askhistory.Entry{Command: "doctl account get", ExitCode: 1, Error: "Unable to authenticate you", Status: 401, Hint: "run doctl auth init", RanAt: ranAt},
		)
		var out bytes.Buffer
		config.Out = &out

		require.NoError(t, RunAskHistory(config))
		g := uiEnv().Glyphs()
		got := out.String()
		assert.Contains(t, got, "HISTORY"+sep()+"last 2, oldest first"+sep()+"verified\n")
		assert.Contains(t, got, "  "+g.Success+" Oct 22 10:02  doctl compute region list\n")
		assert.Contains(t, got, "  "+g.Failure+" Oct 22 10:02  doctl account get\n")
		assert.Contains(t, got, "401"+sep()+"Unable to authenticate you\n")
		assert.Contains(t, got, g.Hint+" run doctl auth init\n")

		config.Doit.Set(config.NS, argAskClear, true)
		require.NoError(t, RunAskHistory(config))
		_, err := os.Stat(env.store.Path)
		assert.True(t, os.IsNotExist(err))
	})
}

func TestRunAskHistoryJSON(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "", askhistory.Entry{Command: "doctl account get"})
		viper.Set("output", "json")
		var out bytes.Buffer
		config.Out = &out

		require.NoError(t, RunAskHistory(config))
		var got struct {
			Verified bool               `json:"verified"`
			Entries  []askhistory.Entry `json:"entries"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &got))
		assert.True(t, got.Verified)
		require.Len(t, got.Entries, 1)
		assert.Equal(t, "doctl account get", got.Entries[0].Command)
	})
}

func TestFitAskRequest(t *testing.T) {
	big := strings.Repeat("a", askContextBudgetRunes)
	req := do.AskRequest{
		Question: "q",
		Output:   big + "THE ERROR",
		History:  []do.AskHistoryEntry{{Command: "doctl a"}, {Command: "doctl b"}},
		Lookups: map[string][]string{
			"regions": {"nyc3", "Bad Slug", strings.Repeat("x", maxLookupValueRunes+1)},
			"images":  {"ubuntu-24-04-x64"},
		},
	}
	fitAskRequest(&req)

	assert.Nil(t, req.Lookups, "the lookups go first")
	assert.True(t, strings.HasSuffix(req.Output, "THE ERROR"), "the output keeps its end")
	assert.LessOrEqual(t, askRequestRunes(&req), askContextBudgetRunes)
	assert.Len(t, req.History, 2, "history is kept once the rest fits")

	small := do.AskRequest{Question: "q", Lookups: map[string][]string{"regions": {"nyc3", "Bad Slug"}}}
	fitAskRequest(&small)
	assert.Equal(t, map[string][]string{"regions": {"nyc3"}}, small.Lookups, "invalid slugs are dropped")
}

func TestAnswerWriterLabels(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		w := newAnswerWriter(config)
		for _, chunk := range []string{"**Next", " step:** run ", "doctl auth init\nWhat", "ever else"} {
			w.Write(chunk)
		}
		w.Close()
		assert.Equal(t, "Next step: run doctl auth init\nWhatever else\n", out.String())
	})
}

func TestEveryAnswerEndsWithTheDisclaimer(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		var out, errOut bytes.Buffer
		config.Out = &out
		config.UI = ui.Detect(&out, &errOut)
		config.Args = []string{"goal"}

		text := sseStream("event: delta\ndata: {\"text\":\"An answer.\\n\"}\n\nevent: done\ndata: {}\n\n")
		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeSuggest, gomock.Any()).Return(planStream(t, suggestPlan), nil)
		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeExplain, gomock.Any()).Return(text, nil)
		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeInference, gomock.Any()).Return(planStream(t, inferencePlan), nil)
		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModePropose, gomock.Any()).Return(nil, &do.AskError{StatusCode: http.StatusBadGateway})

		require.NoError(t, RunAskSuggest(config))
		require.NoError(t, RunAskExplain(config))
		require.NoError(t, RunAskInference(config))
		require.Error(t, RunAskPropose(config))

		assert.Equal(t, 3, strings.Count(errOut.String(), askDisclaimer), "one per answer, none for a failed request")
		assert.NotContains(t, out.String(), askDisclaimer, "stdout carries only the answer")
	})
}

func TestRunAskStreamError(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{"hi"}

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeExplain, gomock.Any()).Return(sseStream(
			"event: delta\ndata: {\"text\":\"partial\"}\n\n"+
				"event: error\ndata: {\"code\":\"busy\",\"message\":\"doctl ask is busy. Try again shortly.\"}\n\n"), nil)

		err := RunAskExplain(config)
		var af askFailure
		require.ErrorAs(t, err, &af)
		assert.Equal(t, "doctl ask is busy. Try again shortly.", af.Error())
		assert.Equal(t, "try again shortly", af.NextStep())
		assert.Equal(t, "partial\n", out.String())
	})
}

func TestRunAskStreamEndsWithoutDone(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stubAsk(t, "")
		config.Out = io.Discard
		config.Args = []string{"hi"}

		tm.ask.EXPECT().Ask(gomock.Any(), do.AskModeExplain, gomock.Any()).Return(sseStream("event: delta\ndata: {\"text\":\"partial\"}\n\n"), nil)

		var af askFailure
		require.ErrorAs(t, RunAskExplain(config), &af)
	})
}

func TestGatherAskLookups(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.regions.EXPECT().List().Return(do.Regions{
			{Region: &godo.Region{Slug: "nyc3", Available: true}},
			{Region: &godo.Region{Slug: "old1", Available: false}},
		}, nil)
		tm.sizes.EXPECT().List().Return(do.Sizes{{Size: &godo.Size{Slug: "s-1vcpu-1gb", Available: true}}}, nil)
		tm.images.EXPECT().ListDistribution(true).Return(nil, assert.AnError)

		got := gatherAskLookups(config)
		assert.Equal(t, map[string][]string{"regions": {"nyc3"}, "sizes": {"s-1vcpu-1gb"}}, got)
	})
}

func TestAskRequestError(t *testing.T) {
	tests := []struct {
		name string
		err  *do.AskError
		msg  string
		next string
	}{
		{
			name: "unauthorized",
			err:  &do.AskError{StatusCode: http.StatusUnauthorized},
			msg:  "doctl ask could not verify your access token.",
			next: "run doctl auth init",
		},
		{
			name: "not enabled",
			err:  &do.AskError{StatusCode: http.StatusForbidden},
			msg:  "doctl ask is not available for your account yet.",
		},
		{
			name: "mode not deployed",
			err:  &do.AskError{StatusCode: http.StatusNotFound},
			msg:  "This doctl ask mode is not available yet.",
			next: "try doctl ask",
		},
		{
			name: "rate limited",
			err:  &do.AskError{StatusCode: http.StatusTooManyRequests, RetryAfter: 90 * time.Second},
			msg:  "You have reached the limit for doctl ask questions.",
			next: "try again in 1m30s",
		},
		{
			name: "busy",
			err:  &do.AskError{StatusCode: http.StatusServiceUnavailable, Message: "doctl ask is busy. Try again shortly."},
			msg:  "doctl ask is busy. Try again shortly.",
			next: "try again shortly",
		},
		{
			name: "too large",
			err:  &do.AskError{StatusCode: http.StatusRequestEntityTooLarge},
			msg:  "The question and its context are too large for doctl ask.",
			next: "use --history 0, or explain a shorter part of the output",
		},
		{
			name: "bad gateway",
			err:  &do.AskError{StatusCode: http.StatusBadGateway},
			msg:  "doctl ask is unavailable right now.",
			next: "try again later",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var af askFailure
			require.ErrorAs(t, askRequestError(tt.err), &af)
			assert.Equal(t, tt.msg, af.Error())
			assert.Equal(t, tt.next, af.NextStep())
		})
	}
}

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

package do_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// call is one request the fake API saw.
type call struct {
	method, path, query string
	body                map[string]any
}

// agentSessionsFor returns the sandbox-backed session service and the calls a
// fake API records. reply is the JSON answer for every request.
func agentSessionsFor(t *testing.T, status int, reply string) (do.HostedAgentsService, *[]call) {
	t.Helper()
	var calls []call
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c := call{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery}
		if raw, _ := io.ReadAll(r.Body); len(raw) > 0 {
			_ = json.Unmarshal(raw, &c.body)
		}
		calls = append(calls, c)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	}))
	t.Cleanup(srv.Close)
	client, err := godo.New(nil, godo.SetBaseURL(srv.URL+"/"))
	require.NoError(t, err)
	return do.NewSandboxAgentSessions(do.NewHostedAgentsService(client), do.NewSandboxesService(client)), &calls
}

func TestSandboxAgentSessions_SendInput(t *testing.T) {
	svc, calls := agentSessionsFor(t, 200, `{"run_id":"run-1"}`)
	res, err := svc.SendInput("sbx-1", &godo.HostedAgentSendInputRequest{Text: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "run-1", res.RunID)
	require.Len(t, *calls, 1)
	assert.Equal(t, http.MethodPost, (*calls)[0].method)
	assert.Equal(t, "/v2/sandboxes/sbx-1/agent/runs", (*calls)[0].path)
	assert.Equal(t, "hi", (*calls)[0].body["text"])
}

func TestSandboxAgentSessions_ResolveHITL(t *testing.T) {
	svc, calls := agentSessionsFor(t, 204, ``)
	err := svc.ResolveHITL("sbx-1", "req-9", &godo.HostedAgentResolveHITLRequest{Outcome: godo.HostedAgentHITLOutcomeApprove})
	require.NoError(t, err)
	require.Len(t, *calls, 1)
	assert.Equal(t, http.MethodPost, (*calls)[0].method)
	assert.Equal(t, "/v2/sandboxes/sbx-1/agent/approvals/req-9", (*calls)[0].path)
}

func TestSandboxAgentSessions_CancelTurn(t *testing.T) {
	svc, calls := agentSessionsFor(t, 200, `{"outcome":"acked"}`)
	res, err := svc.CancelTurn("sbx-1", "run-1")
	require.NoError(t, err)
	assert.Equal(t, do.HostedAgentCancelTurnResult{Outcome: do.HostedAgentCancelTurnAcked, RunID: "run-1"}, res,
		"a named cancel keeps its target when the server echoes none")
	require.Len(t, *calls, 1)
	assert.Equal(t, "/v2/sandboxes/sbx-1/agent/cancel", (*calls)[0].path)
	assert.Equal(t, "run-1", (*calls)[0].body["run_id"])

	svc, calls = agentSessionsFor(t, 200, `{"outcome":"no_turn"}`)
	res, err = svc.CancelTurn("sbx-1", "")
	require.NoError(t, err)
	assert.Equal(t, do.HostedAgentCancelTurnNoTurn, res.Outcome)
	assert.Empty(t, res.RunID)
	assert.NotContains(t, (*calls)[0].body, "run_id")
}

func TestSandboxAgentSessions_StreamSessionReplayOnly(t *testing.T) {
	svc, calls := agentSessionsFor(t, 200, ": keepalive\n\n")
	stream, err := svc.StreamSession(context.Background(), "sbx-1", &godo.HostedAgentSessionStreamOptions{ReplayOnly: true})
	require.NoError(t, err)
	defer stream.Close()
	require.Len(t, *calls, 1)
	assert.Equal(t, http.MethodGet, (*calls)[0].method)
	assert.Equal(t, "/v2/sandboxes/sbx-1/agent/events", (*calls)[0].path)
	assert.Contains(t, (*calls)[0].query, "replay_only=true")
}

// Options the events route has no field for are refused, not dropped.
func TestSandboxAgentSessions_StreamSessionRefusesUnsupportedOptions(t *testing.T) {
	svc, calls := agentSessionsFor(t, 200, ``)
	_, err := svc.StreamSession(context.Background(), "sbx-1", &godo.HostedAgentSessionStreamOptions{ReplayOnly: true, Before: "01H"})
	require.Error(t, err)
	assert.Empty(t, *calls)
}

func TestSandboxAgentSessions_PauseResumeDestroyUseTheSandboxRoutes(t *testing.T) {
	svc, calls := agentSessionsFor(t, 200, `{"sandbox":{"sandbox_id":"sbx-1","state":"SANDBOX_STATE_PAUSED"}}`)
	require.NoError(t, svc.PauseSession("sbx-1"))
	require.NoError(t, svc.ResumeSession("sbx-1"))
	require.NoError(t, svc.DestroySession("sbx-1"))
	require.Len(t, *calls, 3)
	assert.Equal(t, "/v2/sandboxes/sbx-1/pause", (*calls)[0].path)
	assert.Equal(t, "/v2/sandboxes/sbx-1/resume", (*calls)[1].path)
	assert.Equal(t, http.MethodDelete, (*calls)[2].method)
	assert.Equal(t, "/v2/sandboxes/sbx-1", (*calls)[2].path)
}

// Reads stay on the harness API.
func TestSandboxAgentSessions_GetSessionStaysOnTheHarnessAPI(t *testing.T) {
	svc, calls := agentSessionsFor(t, 200, `{"session":{"session_id":"sbx-1"}}`)
	_, err := svc.GetSession("sbx-1")
	require.NoError(t, err)
	require.Len(t, *calls, 1)
	assert.Contains(t, (*calls)[0].path, "sessions/sbx-1")
	assert.NotContains(t, (*calls)[0].path, "/v2/sandboxes")
}

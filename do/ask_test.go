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

package do

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// askSSE is what the doctl ask service streams for a short answer.
const askSSE = `event: status
data: {"state":"thinking"}

event: status
data: {"state":"searching"}

event: delta
data: {"text":"Run this:\n"}

event: delta
data: {"text":"` + "```" + `\ndoctl compute droplet-action resize 123 --size s-2vcpu-4gb\n` + "```" + `\n"}

event: done
data: {"finish_reason":"stop"}

`

func newAskTestService(t *testing.T, h http.HandlerFunc) AskService {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	client, err := godo.New(srv.Client(), godo.SetBaseURL(srv.URL))
	require.NoError(t, err)
	return NewAskService(client, "")
}

func TestAskStreamsEvents(t *testing.T) {
	svc := newAskTestService(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, http.MethodPost, r.Method)
		assert.Equal(t, "/v2/ask/explain", r.URL.Path)
		assert.Equal(t, "text/event-stream", r.Header.Get("Accept"))

		var body AskRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, "how do I resize?", body.Question)

		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, askSSE)
	})

	stream, err := svc.Ask(context.Background(), AskModeExplain, AskRequest{Question: "how do I resize?"})
	require.NoError(t, err)
	defer stream.Close()

	var got []AskEvent
	for {
		ev, err := stream.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		got = append(got, ev)
	}

	require.Len(t, got, 5)
	assert.Equal(t, AskEvent{Type: AskEventStatus, State: "thinking"}, got[0])
	assert.Equal(t, AskEvent{Type: AskEventStatus, State: "searching"}, got[1])
	assert.Equal(t, AskEvent{Type: AskEventDelta, Text: "Run this:\n"}, got[2])
	assert.Equal(t, "```\ndoctl compute droplet-action resize 123 --size s-2vcpu-4gb\n```\n", got[3].Text)
	assert.Equal(t, AskEvent{Type: AskEventDone, FinishReason: "stop"}, got[4])
}

func TestAskReturnsServiceError(t *testing.T) {
	svc := newAskTestService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"id":"busy","message":"doctl ask is busy. Try again shortly."}`)
	})

	_, err := svc.Ask(context.Background(), AskModeAsk, AskRequest{Question: "hi"})
	var ae *AskError
	require.ErrorAs(t, err, &ae)
	assert.Equal(t, http.StatusServiceUnavailable, ae.StatusCode)
	assert.Equal(t, "busy", ae.ID)
	assert.Equal(t, "doctl ask is busy. Try again shortly.", ae.Message)
	assert.Equal(t, 30*time.Second, ae.RetryAfter)
}

func TestAskStreamHandlesUnterminatedLastEvent(t *testing.T) {
	stream := NewAskStream(io.NopCloser(strings.NewReader("event: error\ndata: {\"code\":\"timeout\",\"message\":\"cut off\"}")))

	ev, err := stream.Next()
	require.NoError(t, err)
	assert.Equal(t, AskEvent{Type: AskEventError, Code: "timeout", Message: "cut off"}, ev)

	_, err = stream.Next()
	assert.Equal(t, io.EOF, err)
}

func TestAskStreamRejectsMalformedData(t *testing.T) {
	stream := NewAskStream(io.NopCloser(strings.NewReader("event: delta\ndata: not json\n\n")))

	_, err := stream.Next()
	assert.Error(t, err)
}

func TestAskModeEndpoints(t *testing.T) {
	tests := []struct {
		mode AskMode
		path string
	}{
		{AskModeAsk, "/v2/ask"},
		{AskModeExplain, "/v2/ask/explain"},
		{AskModeSuggest, "/v2/ask/suggest"},
		{AskModePropose, "/v2/ask/propose"},
	}
	for _, tt := range tests {
		t.Run(string(tt.mode), func(t *testing.T) {
			var path string
			var body AskRequest
			svc := newAskTestService(t, func(w http.ResponseWriter, r *http.Request) {
				path = r.URL.Path
				require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, "event: done\ndata: {}\n\n")
			})
			req := AskRequest{
				Question: "q",
				History:  []AskHistoryEntry{{Command: "doctl account get", ExitCode: 1, Error: "401"}},
				Lookups:  map[string][]string{"regions": {"nyc3"}},
			}
			stream, err := svc.Ask(context.Background(), tt.mode, req)
			require.NoError(t, err)
			stream.Close()
			assert.Equal(t, tt.path, path)
			assert.Equal(t, req.History[0].Command, body.History[0].Command)
			assert.Equal(t, []string{"nyc3"}, body.Lookups["regions"])
		})
	}
}

func TestAskURLOverrideAppliesToEveryMode(t *testing.T) {
	svc := NewAskService(nil, "http://127.0.0.1:8765/v2/ask/").(*askService)
	assert.Equal(t, "http://127.0.0.1:8765/v2/ask", svc.modeURL(AskModeAsk))
	assert.Equal(t, "http://127.0.0.1:8765/v2/ask/propose", svc.modeURL(AskModePropose))
}

func TestAskStreamParsesPlan(t *testing.T) {
	stream := NewAskStream(io.NopCloser(strings.NewReader(
		`event: plan` + "\n" +
			`data: {"answer":"List them.","steps":[{"command":"doctl compute droplet list","risk":"read-only"}],"notes":["n"]}` + "\n\n")))

	ev, err := stream.Next()
	require.NoError(t, err)
	require.NotNil(t, ev.Plan)
	assert.Equal(t, AskEventPlan, ev.Type)
	assert.Equal(t, "List them.", ev.Plan.Answer)
	assert.Equal(t, []AskPlanStep{{Command: "doctl compute droplet list", Risk: "read-only"}}, ev.Plan.Steps)
	assert.Equal(t, []string{"n"}, ev.Plan.Notes)
}

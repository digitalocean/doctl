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
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// typeAndPress puts line on the attach prompt and presses key (Enter or Tab).
func typeAndPress(t *testing.T, config *CmdConfig, svc do.HostedAgentsService, thinking *thinkingState, line string, key byte) *attachState {
	t.Helper()
	state := newAttachState(io.Discard, &pendingHITL{})
	state.display.setRaw(true)
	state.lineBuf = []byte(line)
	state.cursor = len(line)
	stop, err := handleAttachByte(config, svc, "sess", key, state, nil, thinking)
	require.NoError(t, err)
	require.False(t, stop)
	return state
}

func runningTurn(runID string) *thinkingState {
	thinking := newThinkingState(io.Discard)
	thinking.startTurn(runID)
	return thinking
}

// Enter while a turn is running steers that turn, named by the run_id its
// run.started carried, and does not send the text as a new turn. A steer that
// lands prints nothing: run.steered says where it went.
func TestHandleAttachByte_EnterSteersTheRunningTurn(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		tm.hostedAgents.EXPECT().SteerTurn("sess", "run-1", "use the v2 API").
			Return(do.HostedAgentSteerTurnResult{Outcome: do.HostedAgentSteerTurnSteered, RunID: "run-1"}, nil)
		tm.hostedAgents.EXPECT().SendInput(gomock.Any(), gomock.Any()).Times(0)

		state := typeAndPress(t, config, tm.hostedAgents, runningTurn("run-1"), "use the v2 API", 0x0d)

		assert.Empty(t, string(state.lineBuf))
		assert.Empty(t, out.String())
	})
}

// Tab while a turn is running queues the message for the next turn instead.
func TestHandleAttachByte_TabQueuesForTheNextTurn(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		tm.hostedAgents.EXPECT().SendInput("sess", &godo.HostedAgentSendInputRequest{Text: "then add tests"}).
			Return(&godo.HostedAgentSendInputResponse{RunID: "run-2"}, nil)
		tm.hostedAgents.EXPECT().SteerTurn(gomock.Any(), gomock.Any(), gomock.Any()).Times(0)

		state := typeAndPress(t, config, tm.hostedAgents, runningTurn("run-1"), "then add tests", 0x09)

		assert.Empty(t, string(state.lineBuf))
		assert.Contains(t, out.String(), "queued")
	})
}

// With no turn open there is nothing to steer: Enter sends a new turn, and Tab
// keeps completing slash commands rather than sending anything.
func TestHandleAttachByte_NoTurnOpen(t *testing.T) {
	t.Run("enter sends input", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Out = io.Discard
			tm.hostedAgents.EXPECT().SendInput("sess", &godo.HostedAgentSendInputRequest{Text: "hello"}).
				Return(&godo.HostedAgentSendInputResponse{RunID: "run-1"}, nil)
			typeAndPress(t, config, tm.hostedAgents, newThinkingState(io.Discard), "hello", 0x0d)
		})
	})
	t.Run("turn without a run id sends input", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Out = io.Discard
			tm.hostedAgents.EXPECT().SendInput("sess", &godo.HostedAgentSendInputRequest{Text: "hello"}).
				Return(&godo.HostedAgentSendInputResponse{RunID: "run-1"}, nil)
			typeAndPress(t, config, tm.hostedAgents, runningTurn(""), "hello", 0x0d)
		})
	})
	t.Run("tab sends nothing", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Out = io.Discard
			state := typeAndPress(t, config, tm.hostedAgents, newThinkingState(io.Discard), "hello", 0x09)
			assert.Equal(t, "hello", string(state.lineBuf))
		})
	})
	t.Run("tab on a slash command completes it even mid-turn", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Out = io.Discard
			state := typeAndPress(t, config, tm.hostedAgents, runningTurn("run-1"), "/ex", 0x09)
			assert.Equal(t, "/exit ", string(state.lineBuf))
		})
	})
}

// A steer that was not sent says why and gives the message back, so the next
// Enter (once the turn is over) or Tab sends it without retyping. NO_TURN is
// not resent automatically.
func TestHandleAttachByte_SteerNotSentRestoresTheMessage(t *testing.T) {
	cases := []struct {
		name    string
		res     do.HostedAgentSteerTurnResult
		err     error
		wantOut string
	}{
		{"no turn", do.HostedAgentSteerTurnResult{Outcome: do.HostedAgentSteerTurnNoTurn, RunID: "run-1"}, nil, "Run run-1 had already ended"},
		{"unsupported", do.HostedAgentSteerTurnResult{Outcome: do.HostedAgentSteerTurnUnsupported, RunID: "run-1"}, nil, "can't be steered"},
		{"error", do.HostedAgentSteerTurnResult{}, errors.New("POST /steer: 403 turn steering is not enabled for this team"), "Steer not sent: "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				var out bytes.Buffer
				config.Out = &out
				tm.hostedAgents.EXPECT().SteerTurn("sess", "run-1", "use v2").Return(tc.res, tc.err)
				tm.hostedAgents.EXPECT().SendInput(gomock.Any(), gomock.Any()).Times(0)

				state := typeAndPress(t, config, tm.hostedAgents, runningTurn("run-1"), "use v2", 0x0d)

				assert.Contains(t, out.String(), tc.wantOut)
				if tc.err != nil {
					assert.Equal(t, 1, strings.Count(strings.TrimSpace(out.String()), "\n")+1, "reason and hint on one line: %q", out.String())
					assert.Contains(t, out.String(), "Tab queues it for the next turn.")
				}
				assert.Equal(t, "use v2", string(state.lineBuf), "the message comes back to the prompt")
			})
		})
	}
}

func TestRenderEvent_RunSteered(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"delivered", `{"outcome":1,"run_id":"run-1","text":"use the staging db","actor":{"kind":"user","email":"a@example.com"}}`,
			`↳ steered by a@example.com: "use the staging db"`},
		{"new turn", `{"outcome":2,"run_id":"run-2","text":"use the staging db"}`,
			`↳ steer arrived after run run-1 ended; it runs as the next turn: "use the staging db"`},
		{"dropped", `{"outcome":3,"text":"use the staging db"}`,
			`↳ steer dropped: run run-1 was cancelled first: "use the staging db"`},
		{"long text is cut to one line", `{"outcome":1,"text":"` + string(bytes.Repeat([]byte("a "), 100)) + `"}`,
			`↳ steered: "` + string(bytes.Repeat([]byte("a "), 39)) + `a…"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			renderEvent(&out, godo.HostedAgentEvent{Kind: hostedAgentEventKindRunSteered, RunID: "run-1", Payload: []byte(tc.data)})
			assert.Contains(t, out.String(), tc.want)
		})
	}
}

// run.steered arrives on the attach stream mid-turn and renders without
// ending the turn: a delivered steer leaves it open to steer again.
func TestDrainStream_RendersRunSteered(t *testing.T) {
	srv := httptest.NewServer(hostedAgentSSEHandler(
		promptFrame("evt-1", "run-1", godo.HostedAgentEventKindRunStarted, `{}`)+
			promptFrame("evt-2", "run-1", hostedAgentEventKindRunSteered, `{"outcome":1,"run_id":"run-1","text":"use v2"}`),
		nil))
	t.Cleanup(srv.Close)
	client, err := godo.New(nil, godo.SetBaseURL(srv.URL+"/"))
	require.NoError(t, err)
	stream := openHostedAgentStream(t, client, nil)
	defer stream.Close()
	var out bytes.Buffer
	thinking := newThinkingState(io.Discard)

	drainStream(stream, &out, &pendingHITL{}, &eventCursor{}, thinking, nil, &tokenDeduper{})

	assert.Contains(t, out.String(), `↳ steered: "use v2"`)
	assert.Equal(t, "run-1", thinking.steerTarget())
}

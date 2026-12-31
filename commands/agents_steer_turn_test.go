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
	"fmt"
	"github.com/charmbracelet/lipgloss"
	"io"
	"net/http"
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

// srcTokenFrame is an answer token of the agent message src.
func srcTokenFrame(eventID, runID, src, text string) string {
	data, _ := json.Marshal(map[string]any{"text": text})
	return fmt.Sprintf(
		"id: %s\ndata: {\"event_id\":\"%s\",\"run_id\":\"%s\",\"source_event_id\":\"%s\",\"type\":\"%s\",\"data\":%s}\n\n",
		eventID, eventID, runID, src, godo.HostedAgentEventKindTokenChunk, data,
	)
}

func drainSteerFrames(t *testing.T, body string) string {
	t.Helper()
	srv := httptest.NewServer(hostedAgentSSEHandler(body, nil))
	t.Cleanup(srv.Close)
	client, err := godo.New(nil, godo.SetBaseURL(srv.URL+"/"))
	require.NoError(t, err)
	stream := openHostedAgentStream(t, client, nil)
	defer stream.Close()
	var out bytes.Buffer
	drainStream(stream, &out, &pendingHITL{}, &eventCursor{}, newThinkingState(io.Discard), nil, &tokenDeduper{})
	return out.String()
}

// The last words of a reply cut off by a steer arrive after run.steered. They
// belong to the old reply, above the steered line, and the new reply starts
// below it instead of being glued onto them.
func TestDrainStream_CutOffReplyTailPrintsAboveTheSteeredLine(t *testing.T) {
	out := drainSteerFrames(t,
		promptFrame("evt-1", "run-1", godo.HostedAgentEventKindRunStarted, `{}`)+
			srcTokenFrame("evt-2", "run-1", "msg-old", "The Renaissance")+
			promptFrame("evt-3", "run-1", hostedAgentEventKindRunSteered, `{"outcome":1,"run_id":"run-1","text":"windmills"}`)+
			srcTokenFrame("evt-4", "run-1", "msg-old", " brought renewed interest in")+
			srcTokenFrame("evt-5", "run-1", "msg-new", "Windmills have a long history.")+
			promptFrame("evt-6", "run-1", godo.HostedAgentEventKindRunCompleted, `{}`))

	tail := strings.Index(out, "renewed interest in")
	steer := strings.Index(out, `↳ steered: "windmills"`)
	reply := strings.Index(out, "Windmills have")
	require.True(t, tail >= 0 && steer >= 0 && reply >= 0, out)
	assert.Less(t, tail, steer, "the cut-off reply's tail prints above the steered line")
	assert.Less(t, steer, reply, "the new reply prints below the steered line")
	assert.NotContains(t, out, "inWindmills")
}

// A steer that is held for the cut-off reply still prints when the turn ends
// with no new reply after it.
func TestDrainStream_HeldSteerPrintsAtRunEnd(t *testing.T) {
	out := drainSteerFrames(t,
		promptFrame("evt-1", "run-1", godo.HostedAgentEventKindRunStarted, `{}`)+
			srcTokenFrame("evt-2", "run-1", "msg-old", "Partial")+
			promptFrame("evt-3", "run-1", hostedAgentEventKindRunSteered, `{"outcome":1,"run_id":"run-1","text":"stop"}`)+
			promptFrame("evt-4", "run-1", godo.HostedAgentEventKindRunCompleted, `{}`))

	steer := strings.Index(out, `↳ steered: "stop"`)
	done := strings.Index(out, "run complete")
	require.True(t, steer >= 0 && done >= 0, out)
	assert.Less(t, strings.Index(out, "Partial"), steer)
	assert.Less(t, steer, done)
}

// Tokens without a source id cannot be told apart, so the line prints at once.
func TestDrainStream_SteerWithoutSourceIDsPrintsImmediately(t *testing.T) {
	out := drainSteerFrames(t,
		promptFrame("evt-1", "run-1", godo.HostedAgentEventKindRunStarted, `{}`)+
			promptTokenFrame("evt-2", "run-1", "Old", false)+
			promptFrame("evt-3", "run-1", hostedAgentEventKindRunSteered, `{"outcome":1,"run_id":"run-1","text":"go"}`)+
			promptTokenFrame("evt-4", "run-1", "New", false)+
			promptFrame("evt-5", "run-1", godo.HostedAgentEventKindRunCompleted, `{}`))

	assert.Less(t, strings.Index(out, `↳ steered: "go"`), strings.Index(out, "New"), out)
}

// steerOffErr is harness-api's refusal when the team is not on
// open_harness_steer_turn.
func steerOffErr() error {
	return &godo.ErrorResponse{
		Response: &http.Response{StatusCode: http.StatusForbidden},
		Message:  "turn steering is not enabled for this team",
	}
}

// With steering off for the team, the first Enter explains once and gives the
// message back; from then on Enter queues instead of asking again, so repeated
// Enters cannot stack up identical refusals.
func TestHandleAttachByte_SteeringOffForTheTeamQueuesAfterOneNotice(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		thinking := runningTurn("run-1")
		gomock.InOrder(
			tm.hostedAgents.EXPECT().SteerTurn("sess", "run-1", "use v2").Return(do.HostedAgentSteerTurnResult{}, steerOffErr()),
			tm.hostedAgents.EXPECT().SendInput("sess", &godo.HostedAgentSendInputRequest{Text: "use v2"}).
				Return(&godo.HostedAgentSendInputResponse{RunID: "run-2"}, nil),
			tm.hostedAgents.EXPECT().SendInput("sess", &godo.HostedAgentSendInputRequest{Text: "and v3"}).
				Return(&godo.HostedAgentSendInputResponse{RunID: "run-3"}, nil),
		)

		state := typeAndPress(t, config, tm.hostedAgents, thinking, "use v2", 0x0d)
		assert.Equal(t, "use v2", string(state.lineBuf), "the refused message comes back to the prompt")
		assert.Equal(t, 1, strings.Count(out.String(), "Steering is off for this team"))
		assert.NotContains(t, out.String(), "Steer not sent")

		typeAndPress(t, config, tm.hostedAgents, thinking, "use v2", 0x0d)
		typeAndPress(t, config, tm.hostedAgents, thinking, "and v3", 0x0d)
		assert.Equal(t, 1, strings.Count(out.String(), "Steering is off for this team"), "explained once: %q", out.String())
		assert.Equal(t, 2, strings.Count(out.String(), "Message queued"), out.String())
	})
}

// Steering off retires the "tab queues" hint, since Enter queues too, while
// Tab still queues as the notice said.
func TestSteeringOff_HintAndTab(t *testing.T) {
	thinking := runningTurn("run-1")
	assert.Contains(t, thinking.frameLabel(), queueTurnHint)
	thinking.markSteerDisabled()
	assert.NotContains(t, thinking.frameLabel(), queueTurnHint)
	assert.Empty(t, thinking.steerTarget())

	state := newAttachState(io.Discard, &pendingHITL{})
	state.lineBuf = []byte("later")
	assert.True(t, tabQueuesAttachInput(state, thinking))
}

// Any other 403 (or error) is not taken as steering being off.
func TestSteerDisabledErr(t *testing.T) {
	assert.True(t, steerDisabledErr(steerOffErr()))
	assert.False(t, steerDisabledErr(&godo.ErrorResponse{Response: &http.Response{StatusCode: http.StatusForbidden}, Message: "forbidden"}))
	assert.False(t, steerDisabledErr(errors.New("403 turn steering is not enabled for this team")))
}

// An agent that cannot steer is treated like steering being off: one notice,
// the message back, then Enter queues for the rest of the attach.
func TestHandleAttachByte_UnsupportedAgentQueuesAfterOneNotice(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		thinking := runningTurn("run-1")
		gomock.InOrder(
			tm.hostedAgents.EXPECT().SteerTurn("sess", "run-1", "use v2").
				Return(do.HostedAgentSteerTurnResult{Outcome: do.HostedAgentSteerTurnUnsupported, RunID: "run-1"}, nil),
			tm.hostedAgents.EXPECT().SendInput("sess", &godo.HostedAgentSendInputRequest{Text: "use v2"}).
				Return(&godo.HostedAgentSendInputResponse{RunID: "run-2"}, nil),
		)

		state := typeAndPress(t, config, tm.hostedAgents, thinking, "use v2", 0x0d)
		assert.Equal(t, "use v2", string(state.lineBuf))
		typeAndPress(t, config, tm.hostedAgents, thinking, "use v2", 0x0d)

		assert.Equal(t, 1, strings.Count(out.String(), "can't be steered"), out.String())
		assert.Equal(t, 1, strings.Count(out.String(), "Message queued"), out.String())
		assert.NotContains(t, thinking.frameLabel(), queueTurnHint)
	})
}

// A message queued behind the open turn stays listed until a turn starts, then
// the oldest one goes first.
func TestThinkingState_QueuedMessagesPopInOrder(t *testing.T) {
	thinking := runningTurn("run-1")
	changes := 0
	thinking.onQueueChange = func() { changes++ }
	thinking.addQueued("cats")
	thinking.addQueued("dogs")
	assert.Equal(t, []string{"cats", "dogs"}, thinking.queuedMessages())
	assert.Contains(t, thinking.frameLabel(), "2 queued")

	thinking.startTurn("run-2")
	assert.Equal(t, []string{"dogs"}, thinking.queuedMessages())
	assert.Contains(t, thinking.frameLabel(), "1 queued")
	thinking.startTurn("run-3")
	assert.Empty(t, thinking.queuedMessages())
	assert.NotContains(t, thinking.frameLabel(), "queued")
	assert.Equal(t, 4, changes)
}

// Enter with steering off, and Tab, both add the message to the list; a steer
// does not.
func TestHandleAttachByte_QueuedSendIsListed(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard
		thinking := runningTurn("run-1")
		tm.hostedAgents.EXPECT().SteerTurn("sess", "run-1", "steer me").
			Return(do.HostedAgentSteerTurnResult{Outcome: do.HostedAgentSteerTurnSteered, RunID: "run-1"}, nil)
		tm.hostedAgents.EXPECT().SendInput("sess", &godo.HostedAgentSendInputRequest{Text: "later please"}).
			Return(&godo.HostedAgentSendInputResponse{RunID: "run-2"}, nil)

		typeAndPress(t, config, tm.hostedAgents, thinking, "steer me", 0x0d)
		assert.Empty(t, thinking.queuedMessages())
		typeAndPress(t, config, tm.hostedAgents, thinking, "later please", '\t')
		assert.Equal(t, []string{"later please"}, thinking.queuedMessages())
	})
}

// While a reply streams, each queued message is pinned on its own dim row
// above the prompt, cut to the terminal's width.
func TestAttachDisplay_QueuedMessagesPinnedAboveThePrompt(t *testing.T) {
	state, out := streamingAttachState(t)
	queued := []string{"Now write 3 short paragraphs about cats.", strings.Repeat("dogs ", 40)}
	state.display.setQueued(func() []string { return queued })

	state.display.redraw()

	got := out.String()
	assert.Contains(t, got, "\x1b7\r\n\x1b[J\x1b[2m  ⧗ queued: Now write 3 short paragraphs about cats.\x1b[22m\r\n\x1b[2m  ⧗ queued: dogs")
	assert.Contains(t, got, "…\x1b[22m\x1b8", "a long message is cut to one row")
	for _, row := range state.display.queuedRowsLocked() {
		assert.LessOrEqual(t, lipgloss.Width(row), 80)
	}
	assert.True(t, state.display.pinned)

	queued = nil
	out.Reset()
	state.display.redraw()
	assert.NotContains(t, out.String(), "queued:")
}

func TestPrintAttachHelpListsSteerAndQueue(t *testing.T) {
	var out bytes.Buffer
	printAttachHelp(&out)
	help := out.String()
	assert.Contains(t, help, "steer the turn")
	assert.Contains(t, help, "queue the message for the next turn")
}

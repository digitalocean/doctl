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
	"io"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withEscClock pins escClock for one test.
func withEscClock(t *testing.T, now *time.Time) {
	t.Helper()
	orig := escClock
	escClock = func() time.Time { return *now }
	t.Cleanup(func() { escClock = orig })
}

func feedAttachBytes(t *testing.T, state *attachState, bs []byte) {
	t.Helper()
	for _, b := range bs {
		_, err := handleAttachByte(nil, nil, "sess", b, state, nil, nil)
		require.NoError(t, err)
	}
}

// A bracketed paste whose ESC arrives ahead of the rest must not be read as
// the Esc key: on an empty prompt that cancels the turn the paste was meant
// to steer (seen live: every pasted steer went out as cancel + new turn).
func TestAttachEsc_SplitPasteDoesNotCancelTheTurn(t *testing.T) {
	now := time.Unix(1000, 0)
	withEscClock(t, &now)
	state := newAttachState(io.Discard, &pendingHITL{})
	state.display.setRaw(true)
	cancelled := false
	state.cancelTurn = func() bool { cancelled = true; return true }

	feedAttachBytes(t, state, []byte{0x1b})
	now = now.Add(120 * time.Millisecond) // a tick lands between ESC and "[200~"
	assert.False(t, state.handlePendingEscTimeout())
	feedAttachBytes(t, state, []byte("[200~windmills instead\x1b[201~"))

	assert.False(t, cancelled, "a split paste must not cancel the turn")
	assert.Equal(t, "windmills instead", string(state.lineBuf))
}

func TestAttachEsc_LoneEscStillCancelsAfterTheTimeout(t *testing.T) {
	now := time.Unix(1000, 0)
	withEscClock(t, &now)
	state := newAttachState(io.Discard, &pendingHITL{})
	state.display.setRaw(true)
	cancelled := false
	state.cancelTurn = func() bool { cancelled = true; return true }

	feedAttachBytes(t, state, []byte{0x1b})
	now = now.Add(loneEscTimeout - time.Millisecond)
	assert.False(t, state.handlePendingEscTimeout(), "too early to be the Esc key")
	assert.False(t, cancelled)

	now = now.Add(time.Millisecond)
	assert.True(t, state.handlePendingEscTimeout())
	assert.True(t, cancelled)
}

func TestAttachEsc_NeverFiresInsideAPaste(t *testing.T) {
	now := time.Unix(1000, 0)
	withEscClock(t, &now)
	state := newAttachState(io.Discard, &pendingHITL{})
	state.display.setRaw(true)
	cancelled := false
	state.cancelTurn = func() bool { cancelled = true; return true }

	feedAttachBytes(t, state, []byte("\x1b[200~abc\x1b"))
	now = now.Add(time.Second)
	assert.False(t, state.handlePendingEscTimeout())
	feedAttachBytes(t, state, []byte("[201~"))

	assert.False(t, cancelled)
	assert.Equal(t, "abc", string(state.lineBuf))
}

// streamingAttachState is an attach whose reply is mid-stream: tokens were
// written with no newline, so the cursor sits at the end of the reply.
func streamingAttachState(t *testing.T) (*attachState, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	state := newAttachState(&out, &pendingHITL{})
	state.display.setRaw(true)
	state.display.termCols = 80
	_, err := state.display.Write([]byte("Lighthouses have stood"))
	require.NoError(t, err)
	require.True(t, state.display.midLine)
	out.Reset()
	return state, &out
}

func TestAttachDisplay_TypingMidStreamIsShownBelowTheReply(t *testing.T) {
	state, out := streamingAttachState(t)

	feedAttachBytes(t, state, []byte("wind"))

	got := out.String()
	assert.Contains(t, got, "\x1b7\r\n\x1b[J"+state.promptString()+"wind\x1b8",
		"the typed line is painted on the row below and the cursor returns to the reply")
	assert.NotContains(t, got, "\r\x1b[K", "the reply's own line is never cleared")
	assert.True(t, state.display.pinned)
	assert.True(t, state.display.midLine)
}

func TestAttachDisplay_StreamTokensClearThePinnedPromptFirst(t *testing.T) {
	state, out := streamingAttachState(t)
	feedAttachBytes(t, state, []byte("wind"))
	out.Reset()

	_, err := state.display.Write([]byte(" for millennia"))
	require.NoError(t, err)

	got := out.String()
	unpin := strings.Index(got, "\x1b7\r\n\x1b[J\x1b8")
	tokens := strings.Index(got, " for millennia")
	require.GreaterOrEqual(t, unpin, 0, "pinned prompt erased")
	require.Greater(t, tokens, unpin, "erased before the tokens are written")
	assert.True(t, strings.HasSuffix(got, "wind\x1b8"), "and painted again under them")
}

func TestAttachDisplay_EnterMidStreamLeavesTheReplyLineAlone(t *testing.T) {
	state, out := streamingAttachState(t)
	feedAttachBytes(t, state, []byte("wind"))
	out.Reset()

	line := readSubmittedInput(state)
	state.display.finishInputLine(line)
	state.display.redraw()

	got := out.String()
	assert.Equal(t, "\x1b7\r\n\x1b[J\x1b8", got, "only the pinned prompt is erased")
	assert.False(t, state.display.pinned)
	assert.True(t, state.display.midLine, "the reply keeps streaming on its line")
}

func TestAttachDisplay_BackspaceToEmptyMidStreamErasesThePrompt(t *testing.T) {
	state, out := streamingAttachState(t)
	feedAttachBytes(t, state, []byte("w"))
	out.Reset()

	feedAttachBytes(t, state, []byte{0x7f})

	assert.Equal(t, "\x1b7\r\n\x1b[J\x1b8", out.String())
	assert.False(t, state.display.pinned)
}

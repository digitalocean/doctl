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
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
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

// screenAfter replays out on a small VT100 model and returns its rows: just
// enough terminal (CR, LF, wrap, EL, CUU, DECSC/DECRC, ED) to check what the
// user is left looking at, not only which bytes went out.
func screenAfter(out string, cols int) []string {
	var rows [][]rune
	y, x := 0, 0
	sy, sx := 0, 0
	ensure := func() {
		for len(rows) <= y {
			rows = append(rows, nil)
		}
	}
	// Like a real terminal (xterm, iTerm2, Terminal.app), a character in the
	// last column leaves the cursor there with a wrap pending, and anything
	// that moves or restores the cursor forgets the pending wrap: the cursor
	// stays on the last column, and the next character overwrites it.
	forgetWrap := func() {
		if x >= cols {
			x = cols - 1
		}
	}
	put := func(r rune) {
		if x >= cols {
			y, x = y+1, 0
		}
		ensure()
		for len(rows[y]) <= x {
			rows[y] = append(rows[y], ' ')
		}
		rows[y][x] = r
		x++
	}
	s := []rune(out)
	for i := 0; i < len(s); i++ {
		switch r := s[i]; r {
		case '\r':
			x = 0
		case '\n':
			forgetWrap()
			y++
			ensure()
		case 0x1b:
			if i+1 < len(s) && s[i+1] == '7' {
				sy, sx = y, x
				i++
				continue
			}
			if i+1 < len(s) && s[i+1] == '8' {
				y, x = sy, sx
				forgetWrap()
				i++
				continue
			}
			j := i + 2
			n := 0
			for j < len(s) && s[j] >= '0' && s[j] <= '9' {
				n = n*10 + int(s[j]-'0')
				j++
			}
			if n == 0 {
				n = 1
			}
			switch s[j] {
			case 'A':
				forgetWrap()
				y -= n
				if y < 0 {
					y = 0
				}
			case 'D':
				x -= n
				if x < 0 {
					x = 0
				}
			case 'K':
				ensure()
				if x < len(rows[y]) {
					rows[y] = rows[y][:x]
				}
			case 'M':
				ensure()
				for k := 0; k < n && y < len(rows); k++ {
					rows = append(rows[:y], rows[y+1:]...)
				}
				x = 0
			case 'J':
				ensure()
				if x < len(rows[y]) {
					rows[y] = rows[y][:x]
				}
				rows = rows[:y+1]
			}
			i = j
		default:
			put(r)
		}
	}
	lines := make([]string, len(rows))
	for i, r := range rows {
		lines[i] = strings.TrimRight(string(r), " ")
	}
	for len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func draftDisplay(t *testing.T, cols, rows int) (*attachState, *bytes.Buffer) {
	t.Helper()
	var out bytes.Buffer
	state := newAttachState(&out, &pendingHITL{})
	state.display.setRaw(true)
	state.display.termCols = cols
	state.display.termRows = rows
	fmt.Fprint(state.display, "↳ steered: \"windmills instead\"\n")
	return state, &out
}

// The reply after a steer streamed in chunks like ".\n\n". Write read those
// as event lines and added a newline the draft's text did not have, so the
// replacement erased too few rows and left the raw draft above the render.
func TestAttachDisplay_ReplyDraftIsReplacedExactly(t *testing.T) {
	state, out := draftDisplay(t, 40, 50)
	for _, c := range []string{"Windmills began as", " practical machines that turned wind into power", ".\n\n", "In the Netherlands", ".\n\n", "Today they are symbols."} {
		state.display.streamDraft(c)
	}
	state.display.replaceStreamed("ignored", "RENDERED ONE\nRENDERED TWO\n")

	screen := screenAfter(out.String(), 40)
	assert.Equal(t, []string{`↳ steered: "windmills instead"`, "RENDERED ONE", "RENDERED TWO", strings.TrimSpace(state.promptString())}, screen)
}

// A notice while a short reply streams (Tab mid-reply) waits for the reply to
// end and prints below it. Put above the draft, it was left at the top of the
// reply once the reply grew, far from the prompt.
func TestAttachDisplay_NoticeMidReplyPrintsBelowTheReply(t *testing.T) {
	state, out := draftDisplay(t, 40, 50)
	state.display.streamDraft("Windmills began as practical machines.\n\nIn the")
	fmt.Fprintln(state.display, "Message queued")
	pinned := screenAfter(out.String(), 40)
	assert.Equal(t, []string{`↳ steered: "windmills instead"`, "Windmills began as practical machines.", "", "In the", "Message queued"}, pinned,
		"shown under the reply, next to the prompt, while it streams")
	state.display.streamDraft(" Netherlands.")
	state.display.replaceStreamed("ignored", "RENDERED\n")

	screen := screenAfter(out.String(), 40)
	assert.Equal(t, []string{`↳ steered: "windmills instead"`, "RENDERED", "Message queued", strings.TrimSpace(state.promptString())}, screen)
}

func TestAttachDisplay_DraftTallerThanTheScreenIsKept(t *testing.T) {
	state, out := draftDisplay(t, 40, 4)
	state.display.streamDraft("one\ntwo\nthree\nfour\nfive")
	state.display.replaceStreamed("ignored", "RENDERED\n")

	screen := screenAfter(out.String(), 40)
	assert.Equal(t, []string{`↳ steered: "windmills instead"`, "one", "two", "three", "four", "five", strings.TrimSpace(state.promptString())}, screen,
		"rows above the screen cannot be erased, so the raw reply stays and is not printed twice")
}

func TestAttachDisplay_WhitespaceDraftIsErasedAndEnded(t *testing.T) {
	state, out := draftDisplay(t, 40, 50)
	acc := &msgAccumulator{}
	prev := stylingEnabled
	stylingEnabled = false
	t.Cleanup(func() { stylingEnabled = prev })
	acc.streamLive(state.display, "\n\n")
	acc.flush(state.display)
	assert.False(t, state.display.draftActive)
	screen := screenAfter(out.String(), 40)
	assert.Equal(t, `↳ steered: "windmills instead"`, screen[0])
	assert.Equal(t, strings.TrimSpace(state.promptString()), screen[len(screen)-1])
}

// History replays before the terminal goes raw, where nothing can be redrawn:
// the reply must print once, rendered, not as a raw copy with the render below.
func TestAttachDisplay_ReplayBeforeRawPrintsTheReplyOnce(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = true
	t.Cleanup(func() { stylingEnabled = prev })

	var out bytes.Buffer
	state := newAttachState(&out, &pendingHITL{})
	acc := &msgAccumulator{}
	for _, c := range []string{"Windmills began", " as machines", ".\n\n", "Today they are symbols."} {
		assert.False(t, acc.streamLive(state.display, c))
	}
	acc.flush(state.display)
	assert.Equal(t, 1, strings.Count(out.String(), "Windmills"), out.String())
}

// From a live reply: reflow broke at "wind-" without counting the hyphen, the
// line ran past the limit, and "in" ended up alone on the next line.
func TestRenderMarkdown_HyphenDoesNotOrphanAWord(t *testing.T) {
	prev := stylingEnabled
	stylingEnabled = true
	t.Cleanup(func() { stylingEnabled = prev })

	text := "Windmills have a long history as practical machines that helped people harness natural forces for daily work. Early wind-powered devices appeared in Persia many centuries ago, where they were used to grind grain and pump water.\n\n- a self-contained list item\n\n```sh\nls --long a-b\n```\n"
	out := ansi.Strip(renderMarkdown(text))

	for _, line := range strings.Split(out, "\n") {
		assert.LessOrEqual(t, lipgloss.Width(line), mdWrapWidth(), "line %q", line)
		assert.NotEqual(t, "in", strings.TrimSpace(line), "a word was left on a line of its own")
	}
	assert.Contains(t, out, "wind-powered")
	assert.Contains(t, out, "• a self-contained list item")
	assert.Contains(t, out, "ls --long a-b")
	assert.NotContains(t, out, string(heldHyphen))
}

func TestHoldIntraWordHyphens(t *testing.T) {
	h := string(heldHyphen)
	assert.Equal(t, "- self"+h+"made\n---\n| a | b |\n|---|---|\nx - y", holdIntraWordHyphens("- self-made\n---\n| a | b |\n|---|---|\nx - y"))
	assert.Equal(t, "```\na-b\n```\nc"+h+"d", holdIntraWordHyphens("```\na-b\n```\nc-d"))
}

// A notice during a reply too tall to redraw used to print into it, and the
// rest of the reply streamed on under it mid-sentence. It is held: pinned
// under the reply while it streams, printed once below it when it ends.
func TestAttachDisplay_NoticeDuringTallReplyWaitsForTheEnd(t *testing.T) {
	state, out := draftDisplay(t, 40, 4)
	state.display.streamDraft("one\ntwo\nthree\nfour\nfive and")
	fmt.Fprintln(state.display, "Message queued")

	pinned := screenAfter(out.String(), 40)
	assert.Equal(t, []string{`↳ steered: "windmills instead"`, "one", "two", "three", "four", "five and", "Message queued"}, pinned,
		"shown under the reply while it streams")

	state.display.streamDraft(" six")
	state.display.replaceStreamed("ignored", "RENDERED\n")

	screen := screenAfter(out.String(), 40)
	assert.Equal(t, []string{`↳ steered: "windmills instead"`, "one", "two", "three", "four", "five and six", "Message queued", strings.TrimSpace(state.promptString())}, screen)
	assert.Equal(t, 0, state.display.held.Len())
}

// Tab before the reply starts: the notice used to land on the row the spinner
// repaints, so the next frame overwrote it and stopping the spinner deleted
// it, leaving a stale frame in scrollback instead.
func TestAttachDisplay_NoticeWhileSpinnerShowsStaysAboveIt(t *testing.T) {
	state, out := draftDisplay(t, 60, 50)
	d := state.display
	d.spinnerInit("⠋", "Run in progress")
	fmt.Fprintln(d, "Message queued")
	d.spinnerFrame("⠙", "Run in progress")

	assert.Equal(t, []string{`↳ steered: "windmills instead"`, "Message queued", "⠙ Run in progress", strings.TrimSpace(state.promptString())},
		screenAfter(out.String(), 60))

	d.spinnerStop()
	d.streamDraft("Windmills.")
	d.replaceStreamed("ignored", "RENDERED\n")
	assert.Equal(t, []string{`↳ steered: "windmills instead"`, "Message queued", "RENDERED", strings.TrimSpace(state.promptString())},
		screenAfter(out.String(), 60))
}

// hintDisplay is draftDisplay with the follow-up hint wired to thinking.
func hintDisplay(t *testing.T, cols, rows int) (*attachState, *thinkingState, *bytes.Buffer) {
	t.Helper()
	state, out := draftDisplay(t, cols, rows)
	thinking := newThinkingState(io.Discard)
	state.display.setHint(thinking.followUpHint)
	return state, thinking, out
}

// While a turn runs, the empty prompt says a message can be sent now, as
// Cursor's "Add a follow-up" does. It is a placeholder, not input.
func TestAttachDisplay_EmptyPromptShowsFollowUpHintWhileTurnRuns(t *testing.T) {
	state, thinking, out := hintDisplay(t, 60, 50)
	prompt := strings.TrimSpace(state.promptString())

	state.display.redraw()
	assert.Equal(t, prompt, last(screenAfter(out.String(), 60)), "no turn running: plain prompt")

	thinking.startTurn("run-1")
	state.display.redraw()
	assert.Equal(t, prompt+" Add a follow-up", last(screenAfter(out.String(), 60)))
	assert.Empty(t, string(state.lineBuf), "the hint is never input")

	state.mu.Lock()
	state.lineBuf, state.cursor = []byte("hi"), 2
	state.mu.Unlock()
	state.display.redraw()
	assert.Equal(t, prompt+" hi", last(screenAfter(out.String(), 60)), "typing replaces the hint")

	state.mu.Lock()
	state.lineBuf, state.cursor = nil, 0
	state.mu.Unlock()
	thinking.setTurnRunning(false)
	state.display.redraw()
	assert.Equal(t, prompt, last(screenAfter(out.String(), 60)), "gone once the turn ends")
}

// Under a reply that is streaming, the pinned prompt carries the hint too.
func TestAttachDisplay_FollowUpHintUnderAStreamingReply(t *testing.T) {
	state, thinking, out := hintDisplay(t, 60, 50)
	thinking.startTurn("run-1")
	state.display.streamDraft("Tides rise and")
	state.display.streamDraft(" fall.")

	prompt := strings.TrimSpace(state.promptString())
	assert.Equal(t, []string{`↳ steered: "windmills instead"`, "Tides rise and fall.", prompt + " Add a follow-up"},
		screenAfter(out.String(), 60))
}

// A narrow window cuts the hint rather than letting it wrap onto a new row.
func TestAttachDisplay_FollowUpHintFitsANarrowWindow(t *testing.T) {
	state, thinking, out := hintDisplay(t, 14, 50)
	thinking.startTurn("run-1")
	state.display.redraw()
	got := last(screenAfter(out.String(), 14))
	assert.LessOrEqual(t, len([]rune(got)), 13)
	assert.True(t, strings.HasSuffix(got, "…"), got)
}

func last(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

// The first keystroke goes through echo, which writes just the byte: the rest
// of the hint must not stay on the row behind it.
func TestAttachDisplay_TypingOverTheHintClearsIt(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		state, thinking, out := hintDisplay(t, 60, 50)
		thinking.startTurn("run-1")
		state.display.redraw()
		for _, b := range []byte("hi") {
			_, err := handleAttachByte(config, tm.hostedAgents, "sess", b, state, nil, thinking)
			require.NoError(t, err)
		}
		assert.Equal(t, strings.TrimSpace(state.promptString())+" hi", last(screenAfter(out.String(), 60)))
	})
}

// The run's closing line repaints the prompt while the turn still reads open,
// so the hint was painted again; closing the turn must take it away without
// waiting for a keystroke to repaint.
func TestAttachDisplay_FollowUpHintGoesWhenTheTurnCloses(t *testing.T) {
	state, thinking, out := hintDisplay(t, 60, 50)
	thinking.onOpenChange = state.display.redraw
	thinking.startTurn("run-1")
	prompt := strings.TrimSpace(state.promptString())
	assert.Equal(t, prompt+" Add a follow-up", last(screenAfter(out.String(), 60)), "shown as the turn opens")

	fmt.Fprintln(state.display, "✓ run complete")
	assert.Equal(t, prompt+" Add a follow-up", last(screenAfter(out.String(), 60)))

	thinking.setTurnRunning(false)
	assert.Equal(t, []string{"✓ run complete", prompt}, screenAfter(out.String(), 60)[1:])
}

// An approval menu replaces the message prompt; a key there answers it, so
// the follow-up hint must not sit after the menu (a "y" landed on its first
// letter and left "dd a follow-up" behind).
func TestAttachDisplay_NoFollowUpHintOnTheApprovalMenu(t *testing.T) {
	state, thinking, out := hintDisplay(t, 120, 50)
	thinking.startTurn("run-1")
	state.pending.set("hitl-1", "ls -la /var")
	state.display.redraw()
	got := last(screenAfter(out.String(), 120))
	assert.NotContains(t, got, attachFollowUpHint)
	assert.Contains(t, got, "Approve (y)")

	state.pending.reset()
	state.display.redraw()
	assert.Equal(t, strings.TrimSpace(attachPlainPrompt)+" "+attachFollowUpHint, last(screenAfter(out.String(), 120)),
		"back once the approval is answered and the turn is still running")
}

// A chunk of a long reply that ends exactly in the last column, while a
// prompt is pinned under the reply (text typed mid-reply, a held notice).
// Pinning saves and restores the cursor, which makes a real terminal forget
// the pending wrap, so the next chunk's first character overwrote the last
// one: "thousands of years" showed as "thousands o years".
func TestAttachDisplay_ChunkEndingAtTheRightEdgeKeepsItsLastCharacter(t *testing.T) {
	state, out := draftDisplay(t, 20, 50)
	state.display.lineBuf = func() string { return "make it" }
	state.display.streamDraft("for thousands of") // 16 columns
	state.display.streamDraft(" ye")              // ends on column 19
	state.display.streamDraft("a")                // column 20: the last one
	state.display.streamDraft("rs ago.")

	// The steered header takes the first two 20-column rows.
	screen := screenAfter(out.String(), 20)
	assert.Equal(t, []string{"for thousands of yea", "rs ago."}, screen[2:4])

	// A newline right after the edge is the wrap itself, not an extra row.
	state2, out2 := draftDisplay(t, 20, 50)
	state2.display.lineBuf = func() string { return "make it" }
	state2.display.streamDraft("exactly twenty chars")
	state2.display.streamDraft("\nnext line")
	screen2 := screenAfter(out2.String(), 20)
	assert.Equal(t, []string{"exactly twenty chars", "next line"}, screen2[2:4])
	assert.Equal(t, 2, state2.display.draftRows)
}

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
	"net/url"
	"strings"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

type fakeExecStream struct {
	events []*godo.SandboxExecEvent
	closed bool
	err    error // returned once the events run out; io.EOF if nil
}

func (f *fakeExecStream) Next() (*godo.SandboxExecEvent, error) {
	if len(f.events) == 0 {
		if f.err != nil {
			return nil, f.err
		}
		return nil, io.EOF
	}
	ev := f.events[0]
	f.events = f.events[1:]
	return ev, nil
}

func (f *fakeExecStream) Close() error { f.closed = true; return nil }

func execOut(s string) *godo.SandboxExecEvent { return &godo.SandboxExecEvent{Stdout: []byte(s)} }
func execErr(s string) *godo.SandboxExecEvent { return &godo.SandboxExecEvent{Stderr: []byte(s)} }
func execExitEv(code int32) *godo.SandboxExecEvent {
	return &godo.SandboxExecEvent{Exit: &godo.SandboxExecExit{ExitCode: code, Status: "exited"}}
}
func execStarted(id string) *godo.SandboxExecEvent {
	return &godo.SandboxExecEvent{Started: &godo.SandboxExecStarted{ExecID: id}}
}

func TestSandboxExecStreamsOutputAndReportsSuccess(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{testSandboxID, "bash", "-lc", "echo hi"}
		config.Doit.Set(config.NS, doctl.ArgSandboxCwd, "/workspace")
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{"A=1", "B=x=y,z"})
		config.Doit.Set(config.NS, doctl.ArgSandboxTimeout, 30)
		config.Doit.Set(config.NS, doctl.ArgSandboxStdin, false)
		config.Doit.Set(config.NS, doctl.ArgSandboxTTY, false)
		config.Doit.Set(config.NS, doctl.ArgSandboxKeepAlive, false)

		stream := &fakeExecStream{events: []*godo.SandboxExecEvent{
			{Keepalive: &struct{}{}},
			execOut("hi\n"),
			execExitEv(0),
		}}
		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, &godo.SandboxExecStartRequest{
			Argv:           []string{"bash", "-lc", "echo hi"},
			Workdir:        "/workspace",
			EnvVars:        map[string]string{"A": "1", "B": "x=y,z"},
			TimeoutSeconds: 30,
		}).Return(stream, nil)

		require.NoError(t, RunSandboxExec(config))
		assert.Equal(t, "hi\n", out.String())
		assert.True(t, stream.closed)
	})
}

func TestSandboxExecReturnsAnErrorForANonZeroExitCode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID, "false"}
		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, &godo.SandboxExecStartRequest{Argv: []string{"false"}}).
			Return(&fakeExecStream{events: []*godo.SandboxExecEvent{execErr("boom\n"), execExitEv(3)}}, nil)

		assert.EqualError(t, RunSandboxExec(config), "command exited with code 3")
	})
}

func TestSandboxExecTreatsAMissingExitCodeAsZero(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID, "true"}
		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, gomock.Any()).
			Return(&fakeExecStream{events: []*godo.SandboxExecEvent{{Exit: &godo.SandboxExecExit{}}}}, nil)

		assert.NoError(t, RunSandboxExec(config))
	})
}

func TestSandboxExecFailsWhenTheStreamEndsWithoutAnExit(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID, "sleep", "9"}
		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, gomock.Any()).
			Return(&fakeExecStream{events: []*godo.SandboxExecEvent{execOut("partial")}}, nil)

		assert.ErrorContains(t, RunSandboxExec(config), "outcome is unknown")
	})
}

func TestSandboxExecReturnsPreStreamAPIErrors(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID, "ls"}
		apiErr := &godo.ErrorResponse{
			Response: &http.Response{StatusCode: http.StatusBadRequest, Request: &http.Request{Method: "POST", URL: &url.URL{Path: "/exec"}}},
			Message:  "this sandbox's template image does not support interactive stdin or PTY exec; create a new sandbox",
		}
		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, gomock.Any()).Return(nil, apiErr)

		err := RunSandboxExec(config)
		assert.ErrorIs(t, err, apiErr)
		assert.ErrorContains(t, err, "does not support interactive stdin")
	})
}

func TestSandboxExecValidatesBeforeStarting(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID}
		assert.ErrorContains(t, RunSandboxExec(config), "command is required")

		config.Args = []string{testSandboxID, "ls"}
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{"NOEQUALS"})
		assert.ErrorContains(t, RunSandboxExec(config), "KEY=VALUE")

		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{})
		config.Doit.Set(config.NS, doctl.ArgSandboxTimeout, -1)
		assert.ErrorContains(t, RunSandboxExec(config), "negative")
	})
}

func TestSandboxExecKeepAliveRequiresTTY(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID, "bash"}
		config.Doit.Set(config.NS, doctl.ArgSandboxKeepAlive, true)
		assert.EqualError(t, RunSandboxExec(config), "--keep-alive requires --tty")
	})
}

func TestSandboxExecKeepAliveSetsTheAPIFlag(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		env, out, _ := testExecEnv("")
		env.isTerminal = func() bool { return true }

		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, &godo.SandboxExecStartRequest{
			KeepStdinOpen: true,
			PTY:           &godo.SandboxExecPTY{},
			KeepAlive:     true,
		}).Return(&fakeExecStream{events: []*godo.SandboxExecEvent{execExitEv(0)}}, nil)
		tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), gomock.Any(), true).
			Return(int64(0), nil).AnyTimes()

		require.NoError(t, runSandboxExec(context.Background(), config.Sandboxes(), testSandboxID,
			sandboxExecOptions{tty: true, keepAlive: true}, env))
		assert.Empty(t, out.String())
	})
}

func TestSandboxExecTTYNeedsATerminal(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID, "bash"}
		config.Doit.Set(config.NS, doctl.ArgSandboxTTY, true)
		// The test process's stdin is not a terminal; no StartExec is expected.
		assert.EqualError(t, RunSandboxExec(config), "--tty needs a terminal on stdin")
	})
}

func testExecEnv(stdin string) (*execEnv, *bytes.Buffer, *bytes.Buffer) {
	var out, errb bytes.Buffer
	return &execEnv{
		stdin:       strings.NewReader(stdin),
		stdout:      &out,
		stderr:      &errb,
		isTerminal:  func() bool { return false },
		size:        func() (int, int, bool) { return 0, 0, false },
		makeRaw:     func() (func(), error) { return func() {}, nil },
		watchResize: func(func()) func() { return func() {} },
	}, &out, &errb
}

func TestSandboxExecStdinForwardsChunksWithOffsetsThenEOF(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		env, out, _ := testExecEnv("hello\n")
		done := make(chan struct{})
		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, &godo.SandboxExecStartRequest{
			Argv: []string{"cat"}, KeepStdinOpen: true,
		}).Return(&fakeExecStream{events: []*godo.SandboxExecEvent{
			execStarted("e1"), execOut("hello\n"), execExitEv(0),
		}}, nil)
		gomock.InOrder(
			tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "e1", []byte("hello\n"), int64(0), false).Return(int64(6), nil),
			tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "e1", []byte(nil), int64(6), true).
				DoAndReturn(func(context.Context, string, string, []byte, int64, bool) (int64, error) {
					close(done)
					return 6, nil
				}),
		)

		require.NoError(t, runSandboxExec(context.Background(), config.Sandboxes(), testSandboxID,
			sandboxExecOptions{argv: []string{"cat"}, stdin: true}, env))
		<-done
		assert.Equal(t, "hello\n", out.String())
	})
}

func TestForwardExecStdinWarnsWhenAWriteFails(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "e1", []byte("x"), int64(0), false).
			Return(int64(0), errors.New("nope"))
		var errb bytes.Buffer
		forwardExecStdin(context.Background(), config.Sandboxes(), testSandboxID, "e1", strings.NewReader("x"), &errb)
		assert.Contains(t, errb.String(), "warning: writing to the command's stdin failed: nope")
	})
}

func TestSandboxExecTTYRequestsAPTYAndResizes(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		env, out, _ := testExecEnv("")
		env.isTerminal = func() bool { return true }
		env.size = func() (int, int, bool) { return 40, 120, true }
		raw, restored := false, false
		env.makeRaw = func() (func(), error) { raw = true; return func() { restored = true }, nil }
		var resize func()
		env.watchResize = func(fn func()) func() { resize = fn; return func() {} }

		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, &godo.SandboxExecStartRequest{
			KeepStdinOpen: true,
			PTY:           &godo.SandboxExecPTY{Rows: 40, Cols: 120},
		}).Return(&fakeExecStream{events: []*godo.SandboxExecEvent{
			execStarted("e1"), execOut("$ "), execExitEv(0),
		}}, nil)
		tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "e1", gomock.Any(), gomock.Any(), true).
			Return(int64(0), nil).AnyTimes()
		tm.sandboxes.EXPECT().ResizeExec(gomock.Any(), testSandboxID, "e1", int64(40), int64(120)).Return(nil).AnyTimes()

		require.NoError(t, runSandboxExec(context.Background(), config.Sandboxes(), testSandboxID, sandboxExecOptions{tty: true}, env))
		assert.True(t, raw)
		assert.True(t, restored)
		assert.NotNil(t, resize)
		assert.Equal(t, "$ ", out.String())
	})
}

func TestSandboxExecExits124WhenTheSandboxGoesSilentPastTheTimeout(t *testing.T) {
	timeoutErr := &godo.SandboxExecTimeoutError{TimeoutSeconds: 5}
	cases := map[string]func(tm *tcMocks){
		"on start": func(tm *tcMocks) {
			tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, gomock.Any()).Return(nil, timeoutErr)
		},
		"mid stream": func(tm *tcMocks) {
			tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, gomock.Any()).
				Return(&fakeExecStream{events: []*godo.SandboxExecEvent{execOut("a")}, err: timeoutErr}, nil)
		},
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				config.Args = []string{testSandboxID, "sleep", "30"}
				setup(tm)
				err := RunSandboxExec(config)
				var ec *ExitCodeError
				require.ErrorAs(t, err, &ec)
				assert.Equal(t, 124, ec.Code)
			})
		})
	}
}

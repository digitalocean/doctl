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
	"testing"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestSandboxExecListShowsSessions(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID}
		started := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
		want := do.SandboxExecs{{SandboxExecSession: &godo.SandboxExecSession{
			ExecID: "ex-1", StartedAt: started, Argv: []string{"bash"}, Workdir: "/w",
		}}}
		tm.sandboxes.EXPECT().ListExecs(testSandboxID).Return(want, nil)

		require.NoError(t, RunSandboxExecList(config))
	})
}

func TestSandboxExecKillEndsASession(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID, "ex-1"}
		tm.sandboxes.EXPECT().KillExec(testSandboxID, "ex-1").Return(nil)

		require.NoError(t, RunSandboxExecKill(config))
	})
}

func TestSandboxExecAttachNeedsATerminal(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID, "ex-1"}
		assert.EqualError(t, RunSandboxExecAttach(config), "attach needs a terminal on stdin")
	})
}

func TestSandboxExecAttachStreamsPTYOutput(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{testSandboxID, "ex-1"}

		env, _, _ := testExecEnv("")
		env.isTerminal = func() bool { return true }
		env.stdout = &out

		stream := &fakeExecStream{events: []*godo.SandboxExecEvent{
			execStarted("ex-1"), execOut("hi\n"), execExitEv(0),
		}}
		tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "ex-1", gomock.Any(), gomock.Any(), true).
			Return(int64(0), nil).AnyTimes()

		ctx := context.Background()
		require.NoError(t, streamSandboxExec(ctx, config.Sandboxes(), testSandboxID,
			sandboxExecStreamOpts{tty: true, stdin: true}, env, stream))
		assert.Equal(t, "hi\n", out.String())
	})
}

func TestSandboxExecAttachDetachMessageIncludesExecID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		env, _, _ := testExecEnv("")
		env.isTerminal = func() bool { return true }

		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		stream := &fakeExecStream{
			events: []*godo.SandboxExecEvent{execStarted("ex-9")},
			err:    context.Canceled,
		}
		tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "ex-9", gomock.Any(), gomock.Any(), true).
			Return(int64(0), nil).AnyTimes()

		err := streamSandboxExec(ctx, config.Sandboxes(), testSandboxID,
			sandboxExecStreamOpts{tty: true, stdin: true, detachOnInterrupt: true}, env, stream)
		assert.EqualError(t, err, "detached; exec ex-9 is still running")
	})
}
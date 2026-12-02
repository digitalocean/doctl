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
	"context"
	"strings"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestSandboxShellIsRegistered(t *testing.T) {
	var shell *Command
	for _, child := range Sandbox().ChildCommands() {
		if strings.HasPrefix(child.Use, "shell") {
			shell = child
		}
	}
	require.NotNil(t, shell, "expected shell subcommand")
	assert.Contains(t, shell.Short, "interactive shell")
	assert.NotNil(t, shell.Flags().Lookup(doctl.ArgSandboxCwd))
	assert.NotNil(t, shell.Flags().Lookup(doctl.ArgSandboxEnv))
}

func TestSandboxShellArgCount(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = nil
		err := RunSandboxShell(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sandbox-id")

		config.Args = []string{testSandboxID, "extra"}
		err = RunSandboxShell(config)
		require.Error(t, err)
		assert.Contains(t, strings.ToLower(err.Error()), "unsupported arguments")
	})
}

func TestSandboxShellNeedsATerminal(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = []string{testSandboxID}
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{})
		// The test stdin is not a terminal; no StartExec is expected.
		assert.EqualError(t, RunSandboxShell(config), "--tty needs a terminal on stdin")
	})
}

func TestSandboxShellRejectsABadEnv(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = []string{testSandboxID}
		config.Doit.Set(config.NS, doctl.ArgSandboxEnv, []string{"nope"})
		assert.Error(t, RunSandboxShell(config))
	})
}

// The shell is exec with a PTY, no argv, and the cwd and env it was given.
func TestSandboxShellStartsAPTYWithNoArgv(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		env, out, _ := testExecEnv("")
		env.isTerminal = func() bool { return true }
		env.size = func() (int, int, bool) { return 30, 100, true }
		env.makeRaw = func() (func(), error) { return func() {}, nil }
		env.watchResize = func(func()) func() { return func() {} }

		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, &godo.SandboxExecStartRequest{
			Workdir:       "/workspace",
			EnvVars:       map[string]string{"A": "b"},
			KeepStdinOpen: true,
			PTY:           &godo.SandboxExecPTY{Rows: 30, Cols: 100},
		}).Return(&fakeExecStream{events: []*godo.SandboxExecEvent{
			execStarted("e1"), execOut("$ "), execExitEv(3),
		}}, nil)
		tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "e1", gomock.Any(), gomock.Any(), true).
			Return(int64(0), nil).AnyTimes()

		err := runSandboxExec(context.Background(), config.Sandboxes(), testSandboxID,
			sandboxExecOptions{tty: true, cwd: "/workspace", env: map[string]string{"A": "b"}}, env)
		assert.EqualError(t, err, "command exited with code 3")
		assert.Equal(t, "$ ", out.String())
	})
}

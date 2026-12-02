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
	"strings"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestSandboxRunCodeCommandTree(t *testing.T) {
	cmd := Sandbox()
	var runCode *Command
	for _, child := range cmd.ChildCommands() {
		if strings.HasPrefix(child.Use, "run-code") {
			runCode = child
			break
		}
	}
	require.NotNil(t, runCode, "expected run-code subcommand")
	assert.Contains(t, runCode.Short, "Python")
}

func TestRunSandboxRunCodeMissingArgs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = nil
		config.Doit.Set(config.NS, doctl.ArgSandboxCode, []string{"print(1)"})
		err := RunSandboxRunCode(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing")
	})
}

func TestRunSandboxRunCodeRequiresCode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = []string{"sb-1"}
		err := RunSandboxRunCode(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "--code")
	})
}

func TestRunSandboxRunCodeRejectsBlankCode(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = []string{"sb-1"}
		config.Doit.Set(config.NS, doctl.ArgSandboxCode, []string{"   "})
		err := RunSandboxRunCode(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "empty")
	})
}

func TestRunSandboxRunCodePersistsStateAcrossSnippets(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{testSandboxID}
		config.Doit.Set(config.NS, doctl.ArgSandboxCode, []string{"x = 5", "print(x * 2)"})

		stream := &fakeExecStream{events: []*godo.SandboxExecEvent{
			execStarted("e1"),
			execOut("10\n" + sandboxCodeDone + "\n"),
			execOut(sandboxCodeDone + "\n"),
			execExitEv(0),
		}}
		tm.sandboxes.EXPECT().StartExec(gomock.Any(), testSandboxID, gomock.Any()).
			DoAndReturn(func(_ any, _ string, req *godo.SandboxExecStartRequest) (any, error) {
				require.True(t, req.KeepStdinOpen)
				require.Equal(t, []string{"python3", "-u", "-c", sandboxCodeBootstrap}, req.Argv)
				return stream, nil
			})
		tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "e1", []byte("5\nx = 5"), int64(0), false).
			Return(int64(5), nil)
		tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "e1", []byte("12\nprint(x * 2)"), int64(5), false).
			Return(int64(17), nil)
		tm.sandboxes.EXPECT().WriteExecStdin(gomock.Any(), testSandboxID, "e1", nil, int64(17), true).
			Return(int64(17), nil)

		require.NoError(t, RunSandboxRunCode(config))
		assert.Equal(t, "10\n", out.String())
		assert.True(t, stream.closed)
	})
}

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

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSandboxShellCommandTree(t *testing.T) {
	cmd := Sandbox()
	require.NotNil(t, cmd)

	var shell *Command
	for _, child := range cmd.ChildCommands() {
		if strings.HasPrefix(child.Use, "shell") {
			shell = child
			break
		}
	}
	require.NotNil(t, shell, "expected shell subcommand")
	assert.Contains(t, shell.Short, "interactive shell")
}

func TestRunSandboxShellMissingArgs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = nil
		err := RunSandboxShell(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "missing")
	})
}

func TestRunSandboxShellTooManyArgs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = []string{"sb-1", "extra"}
		err := RunSandboxShell(config)
		require.Error(t, err)
		assert.Contains(t, strings.ToLower(err.Error()), "unsupported arguments")
	})
}

func TestRunSandboxShellRequiresTTY(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = []string{testSandboxID}
		config.Out = &bytes.Buffer{}
		err := RunSandboxShell(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "terminal")
	})
}

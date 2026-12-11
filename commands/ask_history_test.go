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
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Built at runtime so secret scanners don't flag a token-shaped literal.
var testDOToken = "dop_v1_" + strings.Repeat("0123456789abcdef", 4)

func findCommand(t *testing.T, args ...string) *cobra.Command {
	t.Helper()
	cmd, _, err := DoitCmd.Find(args)
	require.NoError(t, err)
	return cmd
}

func TestAskHistoryEntryRedacts(t *testing.T) {
	tests := []struct {
		name string
		path []string
		argv []string
		want string
	}{
		{
			name: "access token flag",
			path: []string{"compute", "droplet", "list"},
			argv: []string{"compute", "droplet", "list", "-t", testDOToken, "--format", "ID,Name"},
			want: "doctl compute droplet list -t '<redacted>' --format ID,Name",
		},
		{
			name: "access token with equals",
			path: []string{"account", "get"},
			argv: []string{"account", "get", "--access-token=" + testDOToken},
			want: "doctl account get '--access-token=<redacted>'",
		},
		{
			name: "user data",
			path: []string{"compute", "droplet", "create"},
			argv: []string{"compute", "droplet", "create", "web", "--user-data", "#!/bin/sh\nexport PASSWORD=x", "--region", "nyc3"},
			want: "doctl compute droplet create web --user-data '<redacted>' --region nyc3",
		},
		{
			name: "secret values",
			path: []string{"secrets", "set"},
			argv: []string{"secrets", "set", "app", "--value", "DB_PASSWORD=hunter2"},
			want: "doctl secrets set app --value '<redacted>'",
		},
		{
			name: "secret-shaped positional argument",
			path: []string{"compute", "droplet", "list"},
			argv: []string{"compute", "droplet", "list", "API_TOKEN=abc", "--", "--token", testDOToken},
			want: "doctl compute droplet list 'API_TOKEN=<redacted>' -- --token '<redacted>'",
		},
		{
			name: "harmless names are kept",
			path: []string{"compute", "droplet", "create"},
			argv: []string{"compute", "droplet", "create", "web", "--user-data-file", "init.sh", "--ssh-keys", "12:34"},
			want: "doctl compute droplet create web --user-data-file init.sh --ssh-keys 12:34",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			e, ok := askHistoryEntry(findCommand(t, tt.path...), tt.argv, nil, time.Unix(0, 0))
			require.True(t, ok)
			assert.Equal(t, tt.want, e.Command)
			assert.NotContains(t, e.Command, testDOToken)
			assert.Equal(t, 0, e.ExitCode)
		})
	}
}

func TestAskHistoryEntryRecordsFailures(t *testing.T) {
	cmd := findCommand(t, "account", "get")
	e, ok := askHistoryEntry(cmd, []string{"account", "get"}, errors.New("GET https://api.digitalocean.com/v2/account: 401 token "+testDOToken+" is invalid"), time.Now())
	require.True(t, ok)
	assert.Equal(t, exitGeneralError, e.ExitCode)
	assert.Contains(t, e.Error, "401")
	assert.NotContains(t, e.Error, testDOToken)

	e, _ = askHistoryEntry(cmd, []string{"account", "get"}, errors.New(strings.Repeat("x", 2000)), time.Now())
	assert.Len(t, []rune(e.Error), maxHistoryErrorRunes)

	e, _ = askHistoryEntry(cmd, []string{"account", "get"}, ErrExitSilently, time.Now())
	assert.Equal(t, exitGeneralError, e.ExitCode)
	assert.Empty(t, e.Error)
	assert.Empty(t, e.Hint)

	long := append([]string{"account", "get"}, strings.Fields(strings.Repeat("x ", maxHistoryCommandRunes))...)
	e, _ = askHistoryEntry(cmd, long, nil, time.Now())
	assert.Len(t, []rune(e.Command), maxHistoryCommandRunes)
}

func TestAskHistoryEntryRecordsStatusAndHint(t *testing.T) {
	cmd := findCommand(t, "account", "get")
	e, ok := askHistoryEntry(cmd, []string{"account", "get"}, askFailure{msg: "doctl ask could not verify your access token.", next: "run doctl auth init"}, time.Now())
	require.True(t, ok)
	assert.Equal(t, "run doctl auth init", e.Hint)
	assert.Zero(t, e.Status)
}

func TestAskHistorySkipsDoctlAsk(t *testing.T) {
	for _, path := range [][]string{{"ask"}, {"ask", "explain"}, {"ask", "inference"}} {
		_, ok := askHistoryEntry(findCommand(t, path...), path, nil, time.Now())
		assert.False(t, ok, strings.Join(path, " "))
	}
}

func TestCommandLineRoundTrip(t *testing.T) {
	for _, argv := range [][]string{
		{"doctl", "compute", "droplet", "list"},
		{"doctl", "x", "it's quoted", "", "a\"b", "<redacted>", "--format=ID,Name"},
	} {
		got, err := splitCommandLine(joinCommandLine(argv))
		require.NoError(t, err)
		assert.Equal(t, argv, got)
	}

	got, err := splitCommandLine(`doctl compute droplet create "web 1" --tag-names a\ b`)
	require.NoError(t, err)
	assert.Equal(t, []string{"doctl", "compute", "droplet", "create", "web 1", "--tag-names", "a b"}, got)

	_, err = splitCommandLine(`doctl "unterminated`)
	assert.Error(t, err)
}

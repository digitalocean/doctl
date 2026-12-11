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
	"io"
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/digitalocean/godo/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// withTextOutput pins the global output format, which is otherwise only set as
// a side effect of registering the root flags.
func withTextOutput(t *testing.T) {
	t.Helper()
	prev := Output
	Output = "text"
	t.Cleanup(func() { Output = prev })
}

func TestAgentFilesCommand(t *testing.T) {
	cmd := AgentFiles()
	require.NotNil(t, cmd)
	assertCommandNames(t, cmd, "ls", "cat")
}

// `ls` lives under `files` because the flat tree already spells `list` as `ls`
// (sessions), and one name cannot mean both.
func TestAgentFilesLsDoesNotShadowSessionList(t *testing.T) {
	cmd := Agents()

	found, _, err := cmd.Find([]string{"ls"})
	require.NoError(t, err)
	assert.Equal(t, "list", found.Name(), "the flat `ls` must still list sessions")

	found, _, err = cmd.Find([]string{"files", "ls"})
	require.NoError(t, err)
	assert.Equal(t, "ls", found.Name())
}

func testListing() do.SandboxFileEntries {
	return do.SandboxFileEntries{
		{SandboxFileEntry: &godo.SandboxFileEntry{
			Name: "src", Type: godo.SandboxFileEntryTypeDirectory, Path: "/workspace/src", Size: 4096,
			ModifiedTime: godo.Timestamp{Time: time.Unix(1756500000, 0).UTC()},
		}},
		{SandboxFileEntry: &godo.SandboxFileEntry{
			Name: "go.mod", Type: godo.SandboxFileEntryTypeFile, Path: "/workspace/go.mod", Size: 1240,
			ModifiedTime: godo.Timestamp{Time: time.Unix(1756586400, 0).UTC()},
		}},
	}
}

func TestAgentFilesLs(t *testing.T) {
	withTextOutput(t)

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out

		tm.sandboxes.EXPECT().ListFiles(testExecSessionID, "/workspace", 1).Return(testListing(), nil)

		config.Args = []string{testExecSessionID}
		require.NoError(t, RunAgentsFilesLs(config))

		body := out.String()
		assert.Contains(t, body, "Type")
		assert.Contains(t, body, "Modified")
		// Paths are shown relative to the workspace, ready for the next command.
		assert.NotContains(t, body, "/workspace/")
		// Sorted by path.
		assert.Less(t, indexOf(body, "go.mod"), indexOf(body, "src"))
		assert.Contains(t, body, "dir")
		assert.Contains(t, body, "file")
		assert.Contains(t, body, "4096")
		assert.Contains(t, body, time.Unix(1756500000, 0).UTC().Format("2006-01-02T15:04:05Z"))
	})
}

// A relative path is resolved against the workspace root, an absolute one is
// used as it is.
func TestAgentFilesLsListsAGivenDirectory(t *testing.T) {
	withTextOutput(t)

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard

		tm.sandboxes.EXPECT().ListFiles(testExecSessionID, "/workspace/src", 1).Return(nil, nil)
		config.Args = []string{testExecSessionID, "src"}
		require.NoError(t, RunAgentsFilesLs(config))

		tm.sandboxes.EXPECT().ListFiles(testExecSessionID, "/etc", 1).Return(nil, nil)
		config.Args = []string{testExecSessionID, "/etc"}
		require.NoError(t, RunAgentsFilesLs(config))
	})
}

func TestAgentFilesLsRecursive(t *testing.T) {
	withTextOutput(t)

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard

		tm.sandboxes.EXPECT().ListFiles(testExecSessionID, "/workspace/src", agentRecursiveDepth).Return(nil, nil)

		config.Args = []string{testExecSessionID, "src"}
		config.Doit.Set(config.NS, doctl.ArgAgentLsRecursive, true)
		require.NoError(t, RunAgentsFilesLs(config))
	})
}

func TestAgentFilesLsSurfacesFailure(t *testing.T) {
	withTextOutput(t)

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard

		tm.sandboxes.EXPECT().ListFiles(testExecSessionID, "/workspace/nope", 1).
			Return(nil, errors.New("no such file or directory"))

		config.Args = []string{testExecSessionID, "nope"}
		err := RunAgentsFilesLs(config)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "/workspace/nope")
		assert.Contains(t, err.Error(), "no such file or directory")
	})
}

func TestAgentFilesLsJSONOutput(t *testing.T) {
	prev := Output
	Output = "json"
	t.Cleanup(func() { Output = prev })

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out

		tm.sandboxes.EXPECT().ListFiles(testExecSessionID, "/workspace", 1).Return(testListing(), nil)

		config.Args = []string{testExecSessionID}
		require.NoError(t, RunAgentsFilesLs(config))

		var got []struct {
			Type       string    `json:"type"`
			SizeBytes  int64     `json:"size_bytes"`
			ModifiedAt time.Time `json:"modified_at"`
			Path       string    `json:"path"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &got), "body: %q", out.String())
		require.Len(t, got, 2)
		assert.Equal(t, "file", got[0].Type)
		assert.Equal(t, "go.mod", got[0].Path)
		assert.Equal(t, int64(1240), got[0].SizeBytes)
		assert.Equal(t, "dir", got[1].Type)
		assert.Equal(t, "src", got[1].Path)
		assert.Equal(t, time.Unix(1756500000, 0).UTC(), got[1].ModifiedAt.UTC())
	})
}

func TestAgentFilesLsValidatesArgs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard

		// No session to list, and more paths than one directory: neither can
		// be run, so the API is never called.
		config.Args = []string{}
		assert.Error(t, RunAgentsFilesLs(config))

		config.Args = []string{testExecSessionID, "src", "extra"}
		assert.Error(t, RunAgentsFilesLs(config))
	})
}

// downloadsFile makes the mock write content as the downloaded file.
func downloadsFile(t *testing.T, content, wantPath string) func(string, string, io.Writer, bool) (*sandbox.TransferResult, error) {
	return func(_, path string, dst io.Writer, archive bool) (*sandbox.TransferResult, error) {
		assert.Equal(t, wantPath, path)
		assert.False(t, archive)
		_, err := io.WriteString(dst, content)
		return &sandbox.TransferResult{}, err
	}
}

func TestAgentFilesCat(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stdout, stderr, exitCode := captureExec(t, config)

		tm.sandboxes.EXPECT().
			DownloadFile(testExecSessionID, "/workspace/src/main.go", gomock.Any(), false).
			DoAndReturn(downloadsFile(t, "package main\n", "/workspace/src/main.go"))

		config.Args = []string{testExecSessionID, "src/main.go"}
		require.NoError(t, RunAgentsFilesCat(config))

		assert.Equal(t, "package main\n", stdout.String())
		assert.Empty(t, stderr.String())
		assert.Equal(t, noExit, *exitCode)
	})
}

// The file's bytes are the contract: they arrive verbatim, with no newline
// added by doctl, so `cat` composes in a pipeline.
func TestAgentFilesCatPassesContentThroughVerbatim(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stdout, _, _ := captureExec(t, config)

		tm.sandboxes.EXPECT().
			DownloadFile(testExecSessionID, "/workspace/notes.txt", gomock.Any(), false).
			DoAndReturn(downloadsFile(t, "no trailing newline", "/workspace/notes.txt"))

		config.Args = []string{testExecSessionID, "notes.txt"}
		require.NoError(t, RunAgentsFilesCat(config))

		assert.Equal(t, "no trailing newline", stdout.String())
	})
}

// A missing file is a doctl error that names the path, and nothing is printed.
func TestAgentFilesCatSurfacesFailure(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		stdout, _, _ := captureExec(t, config)

		tm.sandboxes.EXPECT().
			DownloadFile(testExecSessionID, "/workspace/nope.txt", gomock.Any(), false).
			Return(nil, errors.New("not found"))

		config.Args = []string{testExecSessionID, "nope.txt"}
		err := RunAgentsFilesCat(config)

		require.Error(t, err)
		assert.Contains(t, err.Error(), "/workspace/nope.txt")
		assert.Contains(t, err.Error(), "not found")
		assert.Empty(t, stdout.String())
	})
}

func TestAgentFilesCatJSONOutput(t *testing.T) {
	prev := Output
	Output = "json"
	t.Cleanup(func() { Output = prev })

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out

		tm.sandboxes.EXPECT().
			DownloadFile(testExecSessionID, "/workspace/a.txt", gomock.Any(), false).
			DoAndReturn(downloadsFile(t, "hello", "/workspace/a.txt"))

		config.Args = []string{testExecSessionID, "a.txt"}
		require.NoError(t, RunAgentsFilesCat(config))

		var got struct {
			Path      string `json:"path"`
			Content   string `json:"content"`
			SizeBytes int    `json:"size_bytes"`
		}
		require.NoError(t, json.Unmarshal(out.Bytes(), &got), "body: %q", out.String())
		assert.Equal(t, "a.txt", got.Path)
		assert.Equal(t, "hello", got.Content)
		assert.Equal(t, 5, got.SizeBytes)
	})
}

func TestAgentFilesCatRequiresAPath(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard
		config.Args = []string{testExecSessionID}
		assert.Error(t, RunAgentsFilesCat(config))
	})
}

func TestWorkspaceEntryType(t *testing.T) {
	assert.Equal(t, "file", workspaceEntryType(godo.SandboxFileEntryTypeFile))
	assert.Equal(t, "dir", workspaceEntryType(godo.SandboxFileEntryTypeDirectory))
	assert.Equal(t, "symlink", workspaceEntryType(godo.SandboxFileEntryTypeSymlink))
	assert.Equal(t, "other", workspaceEntryType("FILE_ENTRY_TYPE_OTHER"), "an unknown type is passed through")
}

func TestWorkspacePaths(t *testing.T) {
	assert.Equal(t, "/workspace/src/a.go", workspaceAbsPath("src/a.go"))
	assert.Equal(t, "/workspace/b", workspaceAbsPath("./b"))
	assert.Equal(t, "/etc/hosts", workspaceAbsPath("/etc/hosts"))
	assert.Equal(t, "src/a.go", workspaceRelPath("/workspace/src/a.go"))
	assert.Equal(t, "/etc/hosts", workspaceRelPath("/etc/hosts"))
}

func indexOf(haystack, needle string) int {
	return bytes.Index([]byte(haystack), []byte(needle))
}

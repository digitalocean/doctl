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
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// Upload and download run on the sandbox files API (the sandbox ID is the
// session ID). A relative workspace path is resolved against /workspace.

// expectSandboxUpload expects one upload of wantBytes to wantPath.
func expectSandboxUpload(t *testing.T, tm *tcMocks, sessionID, wantPath string, wantBytes []byte, isArchive bool) {
	t.Helper()
	tm.sandboxes.EXPECT().
		UploadFile(sessionID, wantPath, gomock.Any(), isArchive).
		DoAndReturn(func(_, path string, src sandbox.ReaderAtSeeker, _ bool) (*do.SandboxFileUpload, error) {
			size, err := src.Seek(0, io.SeekEnd)
			assert.NoError(t, err)
			got := make([]byte, size)
			_, err = src.ReadAt(got, 0)
			assert.NoError(t, err)
			assert.Equal(t, wantBytes, got)
			return &do.SandboxFileUpload{Path: path, BytesWritten: int64(len(got))}, nil
		})
}

// expectSandboxDownload expects one download of wantPath that writes contents.
func expectSandboxDownload(t *testing.T, tm *tcMocks, sessionID, wantPath string, contents []byte, asArchive bool) {
	t.Helper()
	tm.sandboxes.EXPECT().
		DownloadFile(sessionID, wantPath, gomock.Any(), asArchive).
		DoAndReturn(func(_, _ string, dst io.Writer, _ bool) (*sandbox.TransferResult, error) {
			_, err := dst.Write(contents)
			return &sandbox.TransferResult{}, err
		})
}

func TestRunAgentsUpload(t *testing.T) {
	dir := t.TempDir()
	localPath := filepath.Join(dir, "main.go")
	contents := []byte("package main\n\nfunc main() {}\n")
	require.NoError(t, os.WriteFile(localPath, contents, 0o644))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		expectSandboxUpload(t, tm, "sess_test", "/workspace/src/main.go", contents, false)

		config.Args = []string{"sess_test"}
		config.Doit.Set(config.NS, doctl.ArgAgentWorkspacePath, "src/main.go")
		config.Doit.Set(config.NS, doctl.ArgAgentLocalFile, localPath)
		assert.NoError(t, RunAgentsUpload(config))
		assert.Contains(t, out.String(), "Upload complete")
	})
}

func TestRunAgentsUpload_Archive(t *testing.T) {
	dir := t.TempDir()
	localPath := filepath.Join(dir, "bundle.tar")
	contents := mustTarBytes(t, "hello.txt", []byte("hello"))
	require.NoError(t, os.WriteFile(localPath, contents, 0o644))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard
		expectSandboxUpload(t, tm, "sess_test", "/workspace/src", contents, true)

		config.Args = []string{"sess_test"}
		config.Doit.Set(config.NS, doctl.ArgAgentWorkspacePath, "src")
		config.Doit.Set(config.NS, doctl.ArgAgentLocalFile, localPath)
		config.Doit.Set(config.NS, doctl.ArgAgentArchive, true)
		assert.NoError(t, RunAgentsUpload(config))
	})
}

func TestRunAgentsUpload_AbsolutePathIsKept(t *testing.T) {
	dir := t.TempDir()
	localPath := filepath.Join(dir, "a.txt")
	require.NoError(t, os.WriteFile(localPath, []byte("a"), 0o644))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard
		expectSandboxUpload(t, tm, "sess_test", "/tmp/a.txt", []byte("a"), false)

		config.Args = []string{"sess_test"}
		config.Doit.Set(config.NS, doctl.ArgAgentWorkspacePath, "/tmp/a.txt")
		config.Doit.Set(config.NS, doctl.ArgAgentLocalFile, localPath)
		assert.NoError(t, RunAgentsUpload(config))
	})
}

func TestRunAgentsUpload_SurfacesFailure(t *testing.T) {
	dir := t.TempDir()
	localPath := filepath.Join(dir, "a.txt")
	require.NoError(t, os.WriteFile(localPath, []byte("a"), 0o644))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard
		tm.sandboxes.EXPECT().UploadFile("sess_test", "/workspace/a.txt", gomock.Any(), false).
			Return(nil, errors.New("sandbox is paused"))

		config.Args = []string{"sess_test"}
		config.Doit.Set(config.NS, doctl.ArgAgentWorkspacePath, "a.txt")
		config.Doit.Set(config.NS, doctl.ArgAgentLocalFile, localPath)
		err := RunAgentsUpload(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "sandbox is paused")
	})
}

func TestRunAgentsDownload(t *testing.T) {
	saveTo := filepath.Join(t.TempDir(), "out.go")
	contents := []byte("package main\n\nfunc main() {}\n")

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard
		expectSandboxDownload(t, tm, "sess_test", "/workspace/src/main.go", contents, false)

		config.Args = []string{"sess_test"}
		config.Doit.Set(config.NS, doctl.ArgAgentWorkspacePath, "src/main.go")
		config.Doit.Set(config.NS, doctl.ArgAgentSaveTo, saveTo)
		assert.NoError(t, RunAgentsDownload(config))

		got, err := os.ReadFile(saveTo)
		assert.NoError(t, err)
		assert.Equal(t, contents, got)
	})
}

func TestRunAgentsDownload_Archive(t *testing.T) {
	saveTo := filepath.Join(t.TempDir(), "src.tar")

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard
		expectSandboxDownload(t, tm, "sess_test", "/workspace/src", []byte("tar bytes"), true)

		config.Args = []string{"sess_test"}
		config.Doit.Set(config.NS, doctl.ArgAgentWorkspacePath, "src")
		config.Doit.Set(config.NS, doctl.ArgAgentSaveTo, saveTo)
		config.Doit.Set(config.NS, doctl.ArgAgentArchive, true)
		assert.NoError(t, RunAgentsDownload(config))
	})
}

// A failed transfer leaves nothing at the destination, and no temp file.
func TestRunAgentsDownload_DiscardOnFailure(t *testing.T) {
	dir := t.TempDir()
	saveTo := filepath.Join(dir, "out.go")

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Out = io.Discard
		tm.sandboxes.EXPECT().DownloadFile("sess_test", "/workspace/src/main.go", gomock.Any(), false).
			DoAndReturn(func(_, _ string, dst io.Writer, _ bool) (*sandbox.TransferResult, error) {
				_, _ = dst.Write([]byte("partial"))
				return nil, errors.New("checksum mismatch")
			})

		config.Args = []string{"sess_test"}
		config.Doit.Set(config.NS, doctl.ArgAgentWorkspacePath, "src/main.go")
		config.Doit.Set(config.NS, doctl.ArgAgentSaveTo, saveTo)
		err := RunAgentsDownload(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "checksum mismatch")

		entries, rerr := os.ReadDir(dir)
		require.NoError(t, rerr)
		assert.Empty(t, entries, "destination and temp file must not exist after a failed transfer")
	})
}

// The attach REPL's /upload and /download use the same sandbox routes.
func TestHandleAttachCommandUpload(t *testing.T) {
	dir := t.TempDir()
	localPath := filepath.Join(dir, "main.go")
	contents := []byte("package main\n")
	require.NoError(t, os.WriteFile(localPath, contents, 0o644))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectSandboxUpload(t, tm, "sess_x", "/workspace/src/main.go", contents, false)

		var buf bytes.Buffer
		config.Out = &buf
		line := fmt.Sprintf("/upload %s src/main.go", localPath)
		assert.NoError(t, handleAttachCommand(config, config.HostedAgents(), "sess_x", line, &pendingHITL{}))
		assert.Contains(t, buf.String(), "Upload complete")
	})
}

// Omitting workspace-path uploads to the local file's basename at the
// workspace root.
func TestHandleAttachCommandUpload_DefaultsWorkspacePath(t *testing.T) {
	dir := t.TempDir()
	localPath := filepath.Join(dir, "main.go")
	contents := []byte("package main\n")
	require.NoError(t, os.WriteFile(localPath, contents, 0o644))

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectSandboxUpload(t, tm, "sess_x", "/workspace/main.go", contents, false)

		var buf bytes.Buffer
		config.Out = &buf
		line := fmt.Sprintf("/upload %s", localPath)
		assert.NoError(t, handleAttachCommand(config, config.HostedAgents(), "sess_x", line, &pendingHITL{}))
		assert.Contains(t, buf.String(), "Upload complete")
	})
}

func TestHandleAttachCommandDownload(t *testing.T) {
	saveTo := filepath.Join(t.TempDir(), "out.go")
	contents := []byte("package main\n")

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectSandboxDownload(t, tm, "sess_x", "/workspace/src/main.go", contents, false)

		var buf bytes.Buffer
		config.Out = &buf
		line := fmt.Sprintf("/download src/main.go %s", saveTo)
		assert.NoError(t, handleAttachCommand(config, config.HostedAgents(), "sess_x", line, &pendingHITL{}))
		assert.Contains(t, buf.String(), "Downloaded")

		got, err := os.ReadFile(saveTo)
		assert.NoError(t, err)
		assert.Equal(t, contents, got)
	})
}

// Omitting local-file saves under the workspace path's basename in the current
// directory, like `curl -O`.
func TestHandleAttachCommandDownload_DefaultsLocalFile(t *testing.T) {
	t.Chdir(t.TempDir())
	contents := []byte("%PDF-1.4 fake one-pager\n")

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		expectSandboxDownload(t, tm, "sess_x", "/workspace/Plano-One-Pager.pdf", contents, false)

		var buf bytes.Buffer
		config.Out = &buf
		err := handleAttachCommand(config, config.HostedAgents(), "sess_x", "/download /workspace/Plano-One-Pager.pdf", &pendingHITL{})
		assert.NoError(t, err)
		assert.Contains(t, buf.String(), "Downloaded")

		got, err := os.ReadFile("Plano-One-Pager.pdf")
		assert.NoError(t, err)
		assert.Equal(t, contents, got)
	})
}

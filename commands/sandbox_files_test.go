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
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/digitalocean/godo/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

const testFilesSboxID = "01a0ef1a-d873-793d-ae6a-5dd6239be62a"

func testSandboxFileEntry(path string, typ godo.SandboxFileEntryType) do.SandboxFileEntry {
	return do.SandboxFileEntry{SandboxFileEntry: &godo.SandboxFileEntry{
		Name:         filepath.Base(path),
		Type:         typ,
		Path:         path,
		Size:         12,
		Mode:         0o644,
		Permissions:  "-rw-r--r--",
		Owner:        "sandbox",
		Group:        "sandbox",
		ModifiedTime: godo.Timestamp{Time: time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)},
	}}
}

func hexSHA256(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// uploadCapture records what an UploadFile call was given: the path, whether
// it is an archive, and the bytes the source holds.
type uploadCapture struct {
	path      string
	isArchive bool
	body      []byte
}

// capture returns a DoAndReturn function that fills u.
func (u *uploadCapture) capture() func(string, string, sandbox.ReaderAtSeeker, bool) (*do.SandboxFileUpload, error) {
	return func(_, path string, src sandbox.ReaderAtSeeker, isArchive bool) (*do.SandboxFileUpload, error) {
		b, err := io.ReadAll(io.NewSectionReader(src, 0, 1<<40))
		if err != nil {
			return nil, err
		}
		u.path, u.isArchive, u.body = path, isArchive, b
		return &do.SandboxFileUpload{Path: path, BytesWritten: int64(len(b)), TransferID: "tr-1"}, nil
	}
}

// serve returns a DoAndReturn function that writes payload to the download's
// destination, as the real transfer does.
func serve(payload string) func(string, string, io.Writer, bool) (*sandbox.TransferResult, error) {
	return func(_, _ string, dst io.Writer, _ bool) (*sandbox.TransferResult, error) {
		if _, err := io.WriteString(dst, payload); err != nil {
			return nil, err
		}
		return &sandbox.TransferResult{TransferID: "tr-1", BytesWritten: int64(len(payload)), SHA256: hexSHA256([]byte(payload))}, nil
	}
}

func withSandboxFilesOutput(t *testing.T, format string) {
	prev := Output
	Output = format
	t.Cleanup(func() { Output = prev })
}

func TestSandboxFilesCommandNames(t *testing.T) {
	var files *Command
	for _, sub := range Sandbox().Commands() {
		if sub.Name() == "files" {
			files = &Command{Command: sub}
		}
	}
	require.NotNil(t, files, "doctl sandbox files")
	assert.Equal(t, []string{"file", "fs"}, files.Aliases)
	assertCommandNames(t, files, "download", "exists", "info", "list", "mkdir", "move", "remove", "upload")

	aliases := map[string][]string{}
	for _, sub := range files.Commands() {
		aliases[sub.Name()] = sub.Aliases
	}
	assert.Equal(t, []string{"ls"}, aliases["list"])
	assert.Equal(t, []string{"mv"}, aliases["move"])
	assert.Equal(t, []string{"rm"}, aliases["remove"])
}

func TestSandboxFilesUploadFile(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		local := filepath.Join(t.TempDir(), "main.go")
		content := []byte("package main\n")
		require.NoError(t, os.WriteFile(local, content, 0o644))
		config.Args = []string{testFilesSboxID, local, "/workspace/main.go"}

		var up uploadCapture
		tm.sandboxes.EXPECT().UploadFile(testFilesSboxID, "/workspace/main.go", gomock.Any(), false).DoAndReturn(up.capture())
		require.NoError(t, RunSandboxFilesUpload(config))

		assert.Equal(t, content, up.body)
	})
}

func TestSandboxFilesUploadStdin(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		prev := sandboxFilesStdin
		sandboxFilesStdin = strings.NewReader("hello\n")
		t.Cleanup(func() { sandboxFilesStdin = prev })
		config.Args = []string{testFilesSboxID, "-", "hello.txt"}

		var up uploadCapture
		tm.sandboxes.EXPECT().UploadFile(testFilesSboxID, "hello.txt", gomock.Any(), false).DoAndReturn(up.capture())
		require.NoError(t, RunSandboxFilesUpload(config))

		assert.Equal(t, "hello\n", string(up.body))
	})
}

func TestSandboxFilesUploadDirectoryAsTar(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("aaa"), 0o644))
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "sub", "empty"), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "sub", "b.sh"), []byte("#!/bin/sh\n"), 0o755))
		require.NoError(t, os.Symlink("a.txt", filepath.Join(dir, "link")))
		config.Args = []string{testFilesSboxID, dir, "/workspace/src"}

		var up uploadCapture
		tm.sandboxes.EXPECT().UploadFile(testFilesSboxID, "/workspace/src", gomock.Any(), true).DoAndReturn(up.capture())
		require.NoError(t, RunSandboxFilesUpload(config))
		body := up.body

		type ent struct {
			typ     byte
			content string
			link    string
			mode    int64
		}
		got := map[string]ent{}
		tr := tar.NewReader(bytes.NewReader(body))
		for {
			hdr, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			require.NoError(t, err)
			b, err := io.ReadAll(tr)
			require.NoError(t, err)
			assert.Empty(t, hdr.Uname, hdr.Name)
			assert.Zero(t, hdr.Uid, hdr.Name)
			got[hdr.Name] = ent{typ: hdr.Typeflag, content: string(b), link: hdr.Linkname, mode: hdr.Mode & 0o777}
		}
		names := make([]string, 0, len(got))
		for n := range got {
			names = append(names, n)
		}
		sort.Strings(names)
		assert.Equal(t, []string{"a.txt", "link", "sub/", "sub/b.sh", "sub/empty/"}, names)
		assert.Equal(t, byte(tar.TypeReg), got["a.txt"].typ)
		assert.Equal(t, "aaa", got["a.txt"].content)
		assert.Equal(t, byte(tar.TypeReg), got["sub/b.sh"].typ)
		assert.Equal(t, "#!/bin/sh\n", got["sub/b.sh"].content)
		if runtime.GOOS != "windows" {
			// Windows filesystem permissions do not preserve Unix modes.
			assert.Equal(t, int64(0o644), got["a.txt"].mode)
			assert.Equal(t, int64(0o755), got["sub/b.sh"].mode)
		}
		assert.Equal(t, byte(tar.TypeSymlink), got["link"].typ)
		assert.Equal(t, "a.txt", got["link"].link)
		assert.Equal(t, byte(tar.TypeDir), got["sub/"].typ)
	})
}

func TestSandboxFilesUploadValidatesBeforeCalling(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testFilesSboxID, "local"}
		assert.Error(t, RunSandboxFilesUpload(config))
		config.Args = []string{testFilesSboxID, "a", "b", "c"}
		assert.Error(t, RunSandboxFilesUpload(config))
		config.Args = []string{testFilesSboxID, filepath.Join(t.TempDir(), "missing"), "/workspace/x"}
		assert.Error(t, RunSandboxFilesUpload(config))
	})
}

func TestSandboxFilesDownloadToStdout(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{testFilesSboxID, "/workspace/out.log", "-"}
		tm.sandboxes.EXPECT().DownloadFile(testFilesSboxID, "/workspace/out.log", gomock.Any(), false).
			DoAndReturn(serve("log line\n"))
		require.NoError(t, RunSandboxFilesDownload(config))
		assert.Equal(t, "log line\n", out.String())
	})
}

func TestSandboxFilesDownloadDefaultsToTheRemoteName(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		t.Chdir(t.TempDir())
		config.Args = []string{testFilesSboxID, "/workspace/main.go"}
		tm.sandboxes.EXPECT().DownloadFile(testFilesSboxID, "/workspace/main.go", gomock.Any(), false).
			DoAndReturn(serve("package main\n"))
		require.NoError(t, RunSandboxFilesDownload(config))
		b, err := os.ReadFile("main.go")
		require.NoError(t, err)
		assert.Equal(t, "package main\n", string(b))
	})
}

func TestSandboxFilesDownloadIntoADirectory(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dir := t.TempDir()
		config.Args = []string{testFilesSboxID, "/workspace/src", dir}
		config.Doit.Set(config.NS, doctl.ArgSandboxFilesArchive, true)
		tm.sandboxes.EXPECT().DownloadFile(testFilesSboxID, "/workspace/src", gomock.Any(), true).
			DoAndReturn(serve("tar bytes"))
		require.NoError(t, RunSandboxFilesDownload(config))
		b, err := os.ReadFile(filepath.Join(dir, "src.tar"))
		require.NoError(t, err)
		assert.Equal(t, "tar bytes", string(b))
	})
}

func TestSandboxFilesDownloadRefusesToOverwrite(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		local := filepath.Join(t.TempDir(), "main.go")
		require.NoError(t, os.WriteFile(local, []byte("old"), 0o644))
		config.Args = []string{testFilesSboxID, "/workspace/main.go", local}

		// Refused before any transfer: no DownloadFile expectation.
		config.Doit.Set(config.NS, doctl.ArgForce, false)
		assert.ErrorContains(t, RunSandboxFilesDownload(config), "--force")

		config.Doit.Set(config.NS, doctl.ArgForce, true)
		tm.sandboxes.EXPECT().DownloadFile(testFilesSboxID, "/workspace/main.go", gomock.Any(), false).DoAndReturn(serve("new"))
		require.NoError(t, RunSandboxFilesDownload(config))
		b, err := os.ReadFile(local)
		require.NoError(t, err)
		assert.Equal(t, "new", string(b))
	})
}

func TestSandboxFilesDownloadFailureLeavesNoPartialFile(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dir := t.TempDir()
		local := filepath.Join(dir, "main.go")
		require.NoError(t, os.WriteFile(local, []byte("old"), 0o644))
		config.Args = []string{testFilesSboxID, "/workspace/main.go", local}
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		tm.sandboxes.EXPECT().DownloadFile(testFilesSboxID, "/workspace/main.go", gomock.Any(), false).
			DoAndReturn(func(_, _ string, dst io.Writer, _ bool) (*sandbox.TransferResult, error) {
				_, _ = io.WriteString(dst, "par") // the connection then breaks
				return nil, errors.New("the download broke off")
			})
		file := testSandboxFileEntry("/workspace/main.go", godo.SandboxFileEntryTypeFile)
		tm.sandboxes.EXPECT().GetFileInfo(testFilesSboxID, "/workspace/main.go").Return(&file, nil)
		assert.EqualError(t, RunSandboxFilesDownload(config), "the download broke off")

		b, err := os.ReadFile(local)
		require.NoError(t, err)
		assert.Equal(t, "old", string(b), "a failed download must not touch the existing file")
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		assert.Len(t, entries, 1, "no partial file is left behind")
	})
}

func TestSandboxFilesUploadRemovesItsStagingFile(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tmp := t.TempDir()
		t.Setenv("TMPDIR", tmp)
		prev := sandboxFilesStdin
		sandboxFilesStdin = strings.NewReader("hello\n")
		t.Cleanup(func() { sandboxFilesStdin = prev })
		config.Args = []string{testFilesSboxID, "-", "hello.txt"}

		var up uploadCapture
		tm.sandboxes.EXPECT().UploadFile(testFilesSboxID, "hello.txt", gomock.Any(), false).DoAndReturn(up.capture())
		require.NoError(t, RunSandboxFilesUpload(config))

		entries, err := os.ReadDir(tmp)
		require.NoError(t, err)
		assert.Empty(t, entries, "the staged copy of standard input is removed")
	})
}

func TestSandboxFilesDownloadDirectoryWithoutArchive(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testFilesSboxID, "/workspace/src", "-"}
		dir := testSandboxFileEntry("/workspace/src", godo.SandboxFileEntryTypeDirectory)
		tm.sandboxes.EXPECT().DownloadFile(testFilesSboxID, "/workspace/src", gomock.Any(), false).Return(nil, errors.New("400 bad request"))
		tm.sandboxes.EXPECT().GetFileInfo(testFilesSboxID, "/workspace/src").Return(&dir, nil)
		assert.ErrorContains(t, RunSandboxFilesDownload(config), "add --archive")

		// Another failure is returned as is.
		file := testSandboxFileEntry("/workspace/a.txt", godo.SandboxFileEntryTypeFile)
		config.Args = []string{testFilesSboxID, "/workspace/a.txt", "-"}
		tm.sandboxes.EXPECT().DownloadFile(testFilesSboxID, "/workspace/a.txt", gomock.Any(), false).Return(nil, errors.New("boom"))
		tm.sandboxes.EXPECT().GetFileInfo(testFilesSboxID, "/workspace/a.txt").Return(&file, nil)
		assert.EqualError(t, RunSandboxFilesDownload(config), "boom")
	})
}

func testTar(t *testing.T, entries ...tar.Header) []byte {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, h := range entries {
		hdr := h
		body := hdr.Linkname
		if hdr.Typeflag == tar.TypeReg {
			hdr.Size = int64(len(body))
			hdr.Linkname = ""
		}
		require.NoError(t, tw.WriteHeader(&hdr))
		if hdr.Typeflag == tar.TypeReg {
			_, err := tw.Write([]byte(body))
			require.NoError(t, err)
		}
	}
	require.NoError(t, tw.Close())
	return buf.Bytes()
}

func TestSandboxFilesDownloadExtract(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		dest := filepath.Join(t.TempDir(), "src")
		// For a regular file, testTar takes the content from Linkname.
		archive := testTar(t,
			tar.Header{Name: "./", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "a.txt", Typeflag: tar.TypeReg, Mode: 0o644, Linkname: "aaa"},
			tar.Header{Name: "sub/", Typeflag: tar.TypeDir, Mode: 0o755},
			tar.Header{Name: "sub/b.txt", Typeflag: tar.TypeReg, Mode: 0o600, Linkname: "bbb"},
			tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "a.txt"},
		)
		config.Args = []string{testFilesSboxID, "/workspace/src", dest}
		config.Doit.Set(config.NS, doctl.ArgSandboxFilesArchive, true)
		config.Doit.Set(config.NS, doctl.ArgSandboxFilesExtract, true)
		tm.sandboxes.EXPECT().DownloadFile(testFilesSboxID, "/workspace/src", gomock.Any(), true).
			DoAndReturn(serve(string(archive))).Times(2)
		require.NoError(t, RunSandboxFilesDownload(config))

		b, err := os.ReadFile(filepath.Join(dest, "sub", "b.txt"))
		require.NoError(t, err)
		assert.Equal(t, "bbb", string(b))
		link, err := os.Readlink(filepath.Join(dest, "link"))
		require.NoError(t, err)
		assert.Equal(t, "a.txt", link)

		// A second extract would replace the files: refused, unchanged.
		require.NoError(t, os.WriteFile(filepath.Join(dest, "a.txt"), []byte("mine"), 0o644))
		assert.ErrorContains(t, RunSandboxFilesDownload(config), "--force")
		b, err = os.ReadFile(filepath.Join(dest, "a.txt"))
		require.NoError(t, err)
		assert.Equal(t, "mine", string(b))
	})
}

func TestExtractSandboxTarRejectsUnsafeEntries(t *testing.T) {
	dest := t.TempDir()
	for _, name := range []string{"../escape", "/etc/passwd", "a/../../escape"} {
		archive := testTar(t, tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: 0o644, Linkname: "x"})
		_, err := extractSandboxTar(bytes.NewReader(archive), dest, true)
		assert.ErrorContains(t, err, "outside", name)
	}

	// A file written through a symlink the archive made is refused.
	archive := testTar(t,
		tar.Header{Name: "out", Typeflag: tar.TypeSymlink, Linkname: t.TempDir()},
		tar.Header{Name: "out/x", Typeflag: tar.TypeReg, Mode: 0o644, Linkname: "x"},
	)
	_, err := extractSandboxTar(bytes.NewReader(archive), dest, true)
	assert.ErrorContains(t, err, "symlink")
}

func TestSandboxFilesDownloadValidatesBeforeCalling(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testFilesSboxID}
		assert.Error(t, RunSandboxFilesDownload(config))
		config.Args = []string{testFilesSboxID, "a", "b", "c"}
		assert.Error(t, RunSandboxFilesDownload(config))

		config.Args = []string{testFilesSboxID, "/"}
		assert.Error(t, RunSandboxFilesDownload(config))

		config.Args = []string{testFilesSboxID, "/workspace/src"}
		config.Doit.Set(config.NS, doctl.ArgSandboxFilesExtract, true)
		assert.ErrorContains(t, RunSandboxFilesDownload(config), "--extract requires --archive")
		config.Doit.Set(config.NS, doctl.ArgSandboxFilesArchive, true)
		config.Args = []string{testFilesSboxID, "/workspace/src", "-"}
		assert.ErrorContains(t, RunSandboxFilesDownload(config), "standard output")
	})
}

func TestSandboxFilesList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		list := do.SandboxFileEntries{testSandboxFileEntry("/workspace/a.txt", godo.SandboxFileEntryTypeFile)}

		config.Args = []string{testFilesSboxID}
		tm.sandboxes.EXPECT().ListFiles(testFilesSboxID, ".", 0).Return(list, nil)
		require.NoError(t, RunSandboxFilesList(config))

		config.Args = []string{testFilesSboxID, "/workspace/src"}
		config.Doit.Set(config.NS, doctl.ArgSandboxFilesDepth, 2)
		tm.sandboxes.EXPECT().ListFiles(testFilesSboxID, "/workspace/src", 2).Return(list, nil)
		require.NoError(t, RunSandboxFilesList(config))

		config.Doit.Set(config.NS, doctl.ArgSandboxFilesDepth, -1)
		assert.ErrorContains(t, RunSandboxFilesList(config), "negative")
		config.Args = nil
		assert.Error(t, RunSandboxFilesList(config))
		config.Args = []string{testFilesSboxID, "a", "b"}
		assert.Error(t, RunSandboxFilesList(config))
	})
}

func TestSandboxFilesInfoMoveAndMkdir(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		file := testSandboxFileEntry("/workspace/a.txt", godo.SandboxFileEntryTypeFile)

		config.Args = []string{testFilesSboxID, "a.txt"}
		tm.sandboxes.EXPECT().GetFileInfo(testFilesSboxID, "a.txt").Return(&file, nil)
		require.NoError(t, RunSandboxFilesInfo(config))
		assert.Contains(t, out.String(), "/workspace/a.txt")

		moved := testSandboxFileEntry("/workspace/b.txt", godo.SandboxFileEntryTypeFile)
		config.Args = []string{testFilesSboxID, "/workspace/a.txt", "/workspace/b.txt"}
		tm.sandboxes.EXPECT().MoveFile(testFilesSboxID, "/workspace/a.txt", "/workspace/b.txt").Return(&moved, nil)
		require.NoError(t, RunSandboxFilesMove(config))

		out.Reset()
		dir := testSandboxFileEntry("/workspace/out", godo.SandboxFileEntryTypeDirectory)
		config.Args = []string{testFilesSboxID, "/workspace/out"}
		tm.sandboxes.EXPECT().MakeDirectory(testFilesSboxID, "/workspace/out").
			Return(&do.SandboxDirectoryCreated{SandboxDirectoryCreated: &godo.SandboxDirectoryCreated{Created: true, Entry: *dir.SandboxFileEntry}}, nil)
		require.NoError(t, RunSandboxFilesMkdir(config))
		assert.Contains(t, out.String(), "true")

		config.Args = []string{testFilesSboxID}
		assert.Error(t, RunSandboxFilesInfo(config))
		assert.Error(t, RunSandboxFilesMkdir(config))
		assert.Error(t, RunSandboxFilesMove(config))
	})
}

func TestSandboxFilesExists(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{testFilesSboxID, "/workspace/a.txt"}

		withSandboxFilesOutput(t, "text")
		tm.sandboxes.EXPECT().FileExists(testFilesSboxID, "/workspace/a.txt").Return(true, nil)
		require.NoError(t, RunSandboxFilesExists(config))
		assert.Equal(t, "true\n", out.String())

		out.Reset()
		tm.sandboxes.EXPECT().FileExists(testFilesSboxID, "/workspace/a.txt").Return(false, nil)
		require.NoError(t, RunSandboxFilesExists(config), "a missing path is not an error")
		assert.Equal(t, "false\n", out.String())

		out.Reset()
		withSandboxFilesOutput(t, "json")
		tm.sandboxes.EXPECT().FileExists(testFilesSboxID, "/workspace/a.txt").Return(false, nil)
		require.NoError(t, RunSandboxFilesExists(config))
		assert.JSONEq(t, `{"path":"/workspace/a.txt","exists":false}`, out.String())

		tm.sandboxes.EXPECT().FileExists(testFilesSboxID, "/workspace/a.txt").Return(false, errors.New("sandbox not found"))
		assert.ErrorContains(t, RunSandboxFilesExists(config), "sandbox not found")
	})
}

func TestSandboxFilesRemove(t *testing.T) {
	prevInteractive := Interactive
	Interactive = false
	t.Cleanup(func() { Interactive = prevInteractive })

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testFilesSboxID, "/workspace/a", "/workspace/b", "/workspace/c"}

		// Without --force and without a terminal to ask at, nothing is removed.
		config.Doit.Set(config.NS, doctl.ArgForce, false)
		assert.ErrorIs(t, RunSandboxFilesRemove(config), errConfirmationRequired)

		config.Doit.Set(config.NS, doctl.ArgForce, true)
		tm.sandboxes.EXPECT().RemoveFile(testFilesSboxID, "/workspace/a").Return(nil)
		tm.sandboxes.EXPECT().RemoveFile(testFilesSboxID, "/workspace/b").Return(errors.New("boom"))
		err := RunSandboxFilesRemove(config)
		assert.ErrorContains(t, err, "/workspace/b")
		assert.ErrorContains(t, err, "boom")

		config.Args = []string{testFilesSboxID}
		assert.Error(t, RunSandboxFilesRemove(config))
	})
}

func TestSandboxFileDisplay(t *testing.T) {
	link := testSandboxFileEntry("/workspace/link", godo.SandboxFileEntryTypeSymlink)
	link.SymlinkTarget = "a.txt"
	d := displayers.SandboxFile{Entries: do.SandboxFileEntries{link}}
	assert.Equal(t, []map[string]any{{
		"Name":          "link",
		"Type":          "symlink",
		"Size":          int64(12),
		"Permissions":   "-rw-r--r--",
		"Owner":         "sandbox",
		"Group":         "sandbox",
		"Modified":      "2026-11-20T12:00:00Z",
		"Path":          "/workspace/link",
		"SymlinkTarget": "a.txt",
	}}, d.KV())
	assert.Equal(t, []string{"Name", "Type", "Size", "Permissions", "Owner", "Modified", "Path"}, d.Cols())

	var out bytes.Buffer
	require.NoError(t, d.JSON(&out))
	assert.Contains(t, out.String(), `"type": "FILE_ENTRY_TYPE_SYMLINK"`)

	for in, want := range map[godo.SandboxFileEntryType]string{
		godo.SandboxFileEntryTypeFile:      "file",
		godo.SandboxFileEntryTypeDirectory: "directory",
		godo.SandboxFileEntryTypeSymlink:   "symlink",
	} {
		assert.Equal(t, want, displayers.FormatSandboxFileEntryType(in))
	}

	up := displayers.SandboxFileUpload{Upload: do.SandboxFileUpload{Path: "/workspace/a", BytesWritten: 3}}
	assert.Equal(t, []map[string]any{{"Path": "/workspace/a", "BytesWritten": int64(3)}}, up.KV())
}

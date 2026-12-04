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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

// sandboxFilesStdin is where `sandbox files upload` reads a `-` local path
// from. A var so tests can supply one.
var sandboxFilesStdin io.Reader = os.Stdin

// sandboxFilesStderr receives the warnings of `sandbox files` commands, such
// as a local entry that cannot be archived. A var so tests can capture it.
var sandboxFilesStderr io.Writer = os.Stderr

// sandboxFilesStdio is the local path that means standard input or output.
const sandboxFilesStdio = "-"

// sandboxFilesDefaultListPath is the directory `sandbox files list` lists
// without a path: relative paths resolve from the workspace root.
const sandboxFilesDefaultListPath = "."

// addSandboxFilesCmds adds the `files` group to `doctl sandbox`.
func addSandboxFilesCmds(parent *Command) {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "files",
			Aliases: []string{"file", "fs"},
			Short:   "Manage the files in a sandbox",
			Long: "The subcommands of `doctl sandbox files` copy files to and from a sandbox and list, inspect, create, move and remove its files and directories. " +
				"Relative sandbox paths are resolved from the workspace root.",
		},
	}
	parent.AddCommand(cmd)

	limit := "A file or archive can be at most 50 GiB. Every transfer is verified with SHA-256."

	cmdUpload := CmdBuilder(cmd, RunSandboxFilesUpload, "upload <sandbox-id> <local-path> <remote-path>",
		"Copy a local file or directory to a sandbox",
		"Copies a local file to `<remote-path>` in a sandbox, creating any missing parent directories and replacing a file already there. "+
			"When `<local-path>` is a directory, doctl packs it as a tar archive (regular files, directories and symlinks, with paths relative to the directory) "+
			"and the sandbox extracts it into the directory `<remote-path>`. Use `-` as `<local-path>` to upload standard input. "+limit,
		Writer, displayerType(&displayers.SandboxFileUpload{}))
	cmdUpload.Example = "The following example uploads a file: doctl sandbox files upload 01a0ef1a-d873-793d-ae6a-5dd6239be62a ./main.go /workspace/main.go\n\n" +
		"The following example uploads the contents of a local directory into /workspace/src: " +
		"doctl sandbox files upload 01a0ef1a-d873-793d-ae6a-5dd6239be62a ./src /workspace/src\n\n" +
		"The following example uploads standard input: echo hello | doctl sandbox files upload 01a0ef1a-d873-793d-ae6a-5dd6239be62a - /workspace/hello.txt"

	cmdDownload := CmdBuilder(cmd, RunSandboxFilesDownload, "download <sandbox-id> <remote-path> [local-path]",
		"Copy a file or directory from a sandbox",
		"Copies a file from a sandbox to `[local-path]`. Without `[local-path]` the file is written to the current directory with the remote file's name; "+
			"when `[local-path]` is a directory the file is written into it. Use `-` as `[local-path]` to write to standard output. "+
			"doctl does not replace an existing local file unless you add `--force`.\n\n"+
			"A directory can only be downloaded as a tar archive: add `--archive` to write `<name>.tar`, or `--archive --extract` to unpack it into `[local-path]` "+
			"(by default, a directory named after the remote directory). "+limit,
		Writer)
	AddBoolFlag(cmdDownload, doctl.ArgSandboxFilesArchive, "", false,
		"Download the path as a tar archive. Required for a directory")
	AddBoolFlag(cmdDownload, doctl.ArgSandboxFilesExtract, "", false,
		"With --archive, extract the archive into the local path instead of writing the .tar file")
	AddBoolFlag(cmdDownload, doctl.ArgForce, doctl.ArgShortForce, false,
		"Replace existing local files")
	cmdDownload.Example = "The following example downloads a file to the current directory: " +
		"doctl sandbox files download 01a0ef1a-d873-793d-ae6a-5dd6239be62a /workspace/main.go\n\n" +
		"The following example prints a file: doctl sandbox files download 01a0ef1a-d873-793d-ae6a-5dd6239be62a /workspace/out.log -\n\n" +
		"The following example downloads a directory and extracts it into ./src: " +
		"doctl sandbox files download 01a0ef1a-d873-793d-ae6a-5dd6239be62a /workspace/src ./src --archive --extract"

	cmdList := CmdBuilder(cmd, RunSandboxFilesList, "list <sandbox-id> [path]",
		"List the entries of a sandbox directory",
		"Lists the files, directories and symlinks in a sandbox directory: their name, type, size in bytes, permissions, owner, modification time and path. "+
			"Without `[path]` it lists the workspace root. Symlinks are listed, not followed. Use `--depth` to list subdirectories too.",
		Writer, aliasOpt("ls"), displayerType(&displayers.SandboxFile{}))
	AddIntFlag(cmdList, doctl.ArgSandboxFilesDepth, "", 0,
		"How many levels to list: 0 or 1 lists the directory's own entries, 2 also lists its subdirectories' entries, and so on")
	cmdList.Example = "The following example lists /workspace/src and its subdirectories: " +
		"doctl sandbox files list 01a0ef1a-d873-793d-ae6a-5dd6239be62a /workspace/src --depth 2"

	cmdInfo := CmdBuilder(cmd, RunSandboxFilesInfo, "info <sandbox-id> <path>",
		"Show a file, directory or symlink in a sandbox",
		"Shows a file, directory or symlink in a sandbox: its type, size in bytes, permissions, owner, modification time and path. "+
			"Add `--format Name,Type,SymlinkTarget` to show where a symlink points.",
		Writer, displayerType(&displayers.SandboxFile{}))
	cmdInfo.Example = "The following example shows a file: doctl sandbox files info 01a0ef1a-d873-793d-ae6a-5dd6239be62a /workspace/main.go"

	cmdExists := CmdBuilder(cmd, RunSandboxFilesExists, "exists <sandbox-id> <path>",
		"Check whether a path exists in a sandbox",
		"Prints `true` when a file, directory or symlink exists at `<path>` in a sandbox, and `false` when nothing does. "+
			"The exit status is zero in both cases; it is non-zero only when the check itself fails, such as for an unknown sandbox. "+
			"With `--output json` it prints the path and the result.",
		Writer, displayerType(&displayers.SandboxFileExists{}))
	cmdExists.Example = "The following example checks for a file: doctl sandbox files exists 01a0ef1a-d873-793d-ae6a-5dd6239be62a /workspace/main.go"

	cmdMkdir := CmdBuilder(cmd, RunSandboxFilesMkdir, "mkdir <sandbox-id> <path>",
		"Create a directory in a sandbox",
		"Creates a directory in a sandbox, with any missing parent directories. "+
			"When the directory already exists nothing changes, and the `Created` column is `false`.",
		Writer, displayerType(&displayers.SandboxDirectoryCreated{}))
	cmdMkdir.Example = "The following example creates a directory: doctl sandbox files mkdir 01a0ef1a-d873-793d-ae6a-5dd6239be62a /workspace/out/logs"

	cmdMove := CmdBuilder(cmd, RunSandboxFilesMove, "move <sandbox-id> <source> <destination>",
		"Move or rename a file or directory in a sandbox",
		"Moves or renames a file, directory or symlink in a sandbox and shows it at its new path. "+
			"Missing parent directories of `<destination>` are created, and a file already at `<destination>` is replaced.",
		Writer, aliasOpt("mv"), displayerType(&displayers.SandboxFile{}))
	cmdMove.Example = "The following example renames a file: doctl sandbox files move 01a0ef1a-d873-793d-ae6a-5dd6239be62a /workspace/a.txt /workspace/b.txt"

	cmdRemove := CmdBuilder(cmd, RunSandboxFilesRemove, "remove <sandbox-id> <path>...",
		"Permanently remove files or directories from a sandbox",
		"Permanently removes the files you name from a sandbox. A directory is removed with everything in it. "+
			"Removing a path that does not exist succeeds. This is irreversible.",
		Writer, aliasOpt("rm"))
	AddBoolFlag(cmdRemove, doctl.ArgForce, doctl.ArgShortForce, false,
		"Remove the path(s) without a confirmation prompt")
	cmdRemove.Example = "The following example removes a directory without asking: " +
		"doctl sandbox files remove 01a0ef1a-d873-793d-ae6a-5dd6239be62a /workspace/build --force"
}

// RunSandboxFilesUpload copies a local file or directory to a sandbox.
func RunSandboxFilesUpload(c *CmdConfig) error {
	if len(c.Args) < 3 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 3 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	id, local, remote := c.Args[0], c.Args[1], c.Args[2]
	if strings.TrimSpace(remote) == "" {
		return errors.New("the remote path must not be empty")
	}

	src, isArchive, cleanup, err := openSandboxUpload(local)
	if err != nil {
		return err
	}
	defer cleanup()
	up, err := c.Sandboxes().UploadFile(id, remote, src, isArchive)
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxFileUpload{Upload: *up})
}

// openSandboxUpload opens what to upload: a file, a tar archive of a
// directory, or standard input. Standard input and directories are written to
// a temporary file first, since the upload needs the size and checksum before
// it sends anything and reads the file in parts; cleanup removes it.
// isArchive is true for a directory.
func openSandboxUpload(local string) (src *os.File, isArchive bool, cleanup func(), err error) {
	if local == sandboxFilesStdio {
		f, cleanup, err := newSandboxSpool()
		if err != nil {
			return nil, false, nil, err
		}
		if _, err := io.Copy(f, sandboxFilesStdin); err != nil {
			cleanup()
			return nil, false, nil, fmt.Errorf("reading standard input: %w", err)
		}
		return rewound(f, cleanup, false)
	}
	info, err := os.Stat(local)
	if err != nil {
		return nil, false, nil, err
	}
	switch {
	case info.IsDir():
		f, cleanup, err := newSandboxSpool()
		if err != nil {
			return nil, false, nil, err
		}
		if err := tarDirectory(local, f); err != nil {
			cleanup()
			return nil, false, nil, err
		}
		return rewound(f, cleanup, true)
	case info.Mode().IsRegular():
		f, err := os.Open(local)
		if err != nil {
			return nil, false, nil, err
		}
		return f, false, func() { f.Close() }, nil
	}
	return nil, false, nil, fmt.Errorf("%s is not a regular file or a directory", local)
}

func rewound(f *os.File, cleanup func(), isArchive bool) (*os.File, bool, func(), error) {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		cleanup()
		return nil, false, nil, err
	}
	return f, isArchive, cleanup, nil
}

// newSandboxSpool makes the temporary file a transfer is staged in.
func newSandboxSpool() (*os.File, func(), error) {
	f, err := os.CreateTemp("", "doctl-sandbox-*")
	if err != nil {
		return nil, nil, err
	}
	return f, func() { f.Close(); os.Remove(f.Name()) }, nil
}

// tarDirectory writes the contents of root to w as a tar archive: its regular
// files, directories and symlinks, named relative to root. Local owners are
// left out, so the sandbox applies its own. Other entries, such as sockets,
// are skipped with a warning.
func tarDirectory(root string, w io.Writer) error {
	tw := tar.NewWriter(w)
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == root {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		info, err := d.Info()
		if err != nil {
			return err
		}

		var link string
		switch mode := info.Mode(); {
		case mode.IsDir():
			name += "/"
		case mode&fs.ModeSymlink != 0:
			if link, err = os.Readlink(p); err != nil {
				return err
			}
		case mode.IsRegular():
		default:
			fmt.Fprintf(sandboxFilesStderr, "warning: skipping %s: not a regular file, directory or symlink\n", p)
			return nil
		}

		hdr, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		hdr.Name = name
		hdr.Uid, hdr.Gid, hdr.Uname, hdr.Gname = 0, 0, "", ""
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			f, err := os.Open(p)
			if err != nil {
				return err
			}
			_, err = io.Copy(tw, f)
			f.Close()
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	return tw.Close()
}

// RunSandboxFilesDownload copies a file, or a directory as a tar archive,
// from a sandbox.
func RunSandboxFilesDownload(c *CmdConfig) error {
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 3 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	id, remote := c.Args[0], c.Args[1]
	local := ""
	if len(c.Args) == 3 {
		local = c.Args[2]
	}
	archive, err := c.Doit.GetBool(c.NS, doctl.ArgSandboxFilesArchive)
	if err != nil {
		return err
	}
	extract, err := c.Doit.GetBool(c.NS, doctl.ArgSandboxFilesExtract)
	if err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if extract && !archive {
		return fmt.Errorf("--%s requires --%s", doctl.ArgSandboxFilesExtract, doctl.ArgSandboxFilesArchive)
	}
	if extract && local == sandboxFilesStdio {
		return fmt.Errorf("--%s cannot write to standard output", doctl.ArgSandboxFilesExtract)
	}

	// Work out where the download goes before transferring it, so a refused
	// overwrite costs nothing.
	target := local
	if local != sandboxFilesStdio {
		if target, err = sandboxDownloadTarget(remote, local, archive, extract); err != nil {
			return err
		}
		if !extract && !force {
			if _, serr := os.Lstat(target); serr == nil {
				return fmt.Errorf("%s already exists: add --%s to replace it", target, doctl.ArgForce)
			}
		}
	}

	svc := c.Sandboxes()
	download := func(dst io.Writer) error {
		_, err := svc.DownloadFile(id, remote, dst, archive)
		if err != nil && !archive {
			if e, ierr := svc.GetFileInfo(id, remote); ierr == nil && e.Type == godo.SandboxFileEntryTypeDirectory {
				return fmt.Errorf("%s is a directory: add --%s to download it as a tar archive", remote, doctl.ArgSandboxFilesArchive)
			}
		}
		return err
	}

	switch {
	case local == sandboxFilesStdio:
		return download(c.Out)
	case extract:
		f, cleanup, err := newSandboxSpool()
		if err != nil {
			return err
		}
		defer cleanup()
		if err := download(f); err != nil {
			return err
		}
		n, err := extractSandboxTar(f, target, force)
		if err != nil {
			return err
		}
		fmt.Fprintf(c.Out, "Extracted %d entries from %s to %s\n", n, remote, target)
		return nil
	}

	// Download beside the target and rename when it is complete, so a failed
	// or interrupted download never leaves half a file, or a replaced one.
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), ".doctl-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := download(tmp); err != nil {
		tmp.Close()
		return err
	}
	size, err := tmp.Seek(0, io.SeekCurrent)
	if err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := placeLocalFile(tmp.Name(), target, force); err != nil {
		return err
	}
	fmt.Fprintf(c.Out, "Downloaded %s to %s (%d bytes)\n", remote, target, size)
	return nil
}

// sandboxDownloadTarget is the local path a download is written to, or with
// extract, the directory it is extracted into. An empty local path or a local
// directory takes the name of the remote path, plus .tar for an archive that
// is not extracted.
func sandboxDownloadTarget(remote, local string, archive, extract bool) (string, error) {
	if extract {
		if local != "" {
			return local, nil
		}
		return sandboxDownloadName(remote, false)
	}
	if local != "" {
		if st, err := os.Stat(local); err != nil || !st.IsDir() {
			return local, nil
		}
	}
	name, err := sandboxDownloadName(remote, archive)
	if err != nil {
		return "", err
	}
	return filepath.Join(local, name), nil
}

// sandboxDownloadName is the local name of a download without a local path:
// the base name of the remote path, plus .tar for an archive.
func sandboxDownloadName(remote string, asTar bool) (string, error) {
	base := path.Base(strings.TrimRight(remote, "/"))
	if base == "." || base == "/" || base == ".." || base == "" {
		return "", fmt.Errorf("cannot name a local file after %q: give a local path", remote)
	}
	if asTar {
		base += ".tar"
	}
	return base, nil
}

// placeLocalFile moves the finished download tmp to name. Without force it
// fails when name exists; with force it replaces a file or symlink, never a
// directory.
func placeLocalFile(tmp, name string, force bool) error {
	if st, err := os.Lstat(name); err == nil {
		if st.IsDir() {
			return fmt.Errorf("%s is a directory", name)
		}
		if !force {
			return fmt.Errorf("%s already exists: add --%s to replace it", name, doctl.ArgForce)
		}
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, name)
}

// extractSandboxTar unpacks a tar archive into dest and returns how many
// entries it wrote. It rejects entries that would land outside dest, and
// without force it writes nothing when any file in the archive already
// exists locally. Entry types other than regular files, directories and
// symlinks are skipped with a warning.
func extractSandboxTar(data io.ReadSeeker, dest string, force bool) (int, error) {
	// The first pass checks every entry, so nothing is written when the
	// archive is unsafe or would replace a local file without force.
	if err := walkSandboxTar(data, dest, func(hdr *tar.Header, target string, _ io.Reader) error {
		if !force && hdr.Typeflag != tar.TypeDir {
			if _, err := os.Lstat(target); err == nil {
				return fmt.Errorf("%s already exists: add --%s to replace it", target, doctl.ArgForce)
			}
		}
		return nil
	}); err != nil {
		return 0, err
	}

	if err := os.MkdirAll(dest, 0o755); err != nil {
		return 0, err
	}
	n := 0
	err := walkSandboxTar(data, dest, func(hdr *tar.Header, target string, r io.Reader) error {
		if err := ensureNoSymlinkParent(dest, target); err != nil {
			return err
		}
		mode := hdr.FileInfo().Mode().Perm()
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, mode|0o700); err != nil {
				return err
			}
		case tar.TypeReg:
			if err := prepareExtractTarget(target, force); err != nil {
				return err
			}
			f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
			if err != nil {
				return err
			}
			_, err = io.Copy(f, r)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := prepareExtractTarget(target, force); err != nil {
				return err
			}
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		default:
			fmt.Fprintf(sandboxFilesStderr, "warning: skipping %s: not a regular file, directory or symlink\n", hdr.Name)
			return nil
		}
		n++
		return nil
	})
	return n, err
}

// walkSandboxTar calls fn for each entry of a tar archive with the local path
// it extracts to under dest. It fails on an entry that would land outside
// dest, and skips the entry for dest itself.
func walkSandboxTar(data io.ReadSeeker, dest string, fn func(hdr *tar.Header, target string, r io.Reader) error) error {
	if _, err := data.Seek(0, io.SeekStart); err != nil {
		return err
	}
	tr := tar.NewReader(data)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the archive: %w", err)
		}
		name := path.Clean(hdr.Name)
		if path.IsAbs(name) || name == ".." || strings.HasPrefix(name, "../") {
			return fmt.Errorf("the archive entry %q is outside the target directory", hdr.Name)
		}
		if name == "." {
			continue
		}
		if err := fn(hdr, filepath.Join(dest, filepath.FromSlash(name)), tr); err != nil {
			return err
		}
	}
}

// prepareExtractTarget creates the parent of target and removes a file or
// symlink already at target when force is set. It never removes a directory.
func prepareExtractTarget(target string, force bool) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	return removeForReplace(target, force)
}

// removeForReplace removes a file or symlink at name so it can be written
// again. It never removes a directory.
func removeForReplace(name string, force bool) error {
	st, err := os.Lstat(name)
	if err != nil {
		return nil
	}
	if st.IsDir() {
		return fmt.Errorf("%s is a directory", name)
	}
	if !force {
		return fmt.Errorf("%s already exists: add --%s to replace it", name, doctl.ArgForce)
	}
	return os.Remove(name)
}

// ensureNoSymlinkParent fails when a directory between dest and target is a
// symlink, so an archive cannot write outside dest through a link it made.
func ensureNoSymlinkParent(dest, target string) error {
	rel, err := filepath.Rel(dest, filepath.Dir(target))
	if err != nil || rel == "." {
		return err
	}
	cur := dest
	for _, part := range strings.Split(rel, string(filepath.Separator)) {
		cur = filepath.Join(cur, part)
		st, err := os.Lstat(cur)
		if err != nil {
			return nil
		}
		if st.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("the archive writes through the symlink %s", cur)
		}
	}
	return nil
}

// RunSandboxFilesList lists the entries of a sandbox directory.
func RunSandboxFilesList(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 2 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	p := sandboxFilesDefaultListPath
	if len(c.Args) == 2 {
		p = c.Args[1]
	}
	depth, err := c.Doit.GetInt(c.NS, doctl.ArgSandboxFilesDepth)
	if err != nil {
		return err
	}
	if depth < 0 {
		return fmt.Errorf("--%s must not be negative", doctl.ArgSandboxFilesDepth)
	}
	list, err := c.Sandboxes().ListFiles(c.Args[0], p, depth)
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxFile{Entries: list})
}

// RunSandboxFilesInfo shows one file, directory or symlink.
func RunSandboxFilesInfo(c *CmdConfig) error {
	id, p, err := sandboxFilesPathArgs(c)
	if err != nil {
		return err
	}
	e, err := c.Sandboxes().GetFileInfo(id, p)
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxFile{Entries: do.SandboxFileEntries{*e}})
}

// RunSandboxFilesExists prints whether a path exists. It exits zero either way.
func RunSandboxFilesExists(c *CmdConfig) error {
	id, p, err := sandboxFilesPathArgs(c)
	if err != nil {
		return err
	}
	ok, err := c.Sandboxes().FileExists(id, p)
	if err != nil {
		return err
	}
	if Output == "json" {
		return c.Display(&displayers.SandboxFileExists{Path: p, Exists: ok})
	}
	_, err = fmt.Fprintln(c.Out, ok)
	return err
}

// RunSandboxFilesMkdir creates a directory.
func RunSandboxFilesMkdir(c *CmdConfig) error {
	id, p, err := sandboxFilesPathArgs(c)
	if err != nil {
		return err
	}
	d, err := c.Sandboxes().MakeDirectory(id, p)
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxDirectoryCreated{Directory: *d})
}

// RunSandboxFilesMove moves or renames a path.
func RunSandboxFilesMove(c *CmdConfig) error {
	if len(c.Args) < 3 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 3 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	e, err := c.Sandboxes().MoveFile(c.Args[0], c.Args[1], c.Args[2])
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxFile{Entries: do.SandboxFileEntries{*e}})
}

// RunSandboxFilesRemove removes one or more paths.
func RunSandboxFilesRemove(c *CmdConfig) error {
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	id, paths := c.Args[0], c.Args[1:]
	what := paths[0]
	if len(paths) > 1 {
		what = fmt.Sprintf("%d paths", len(paths))
	}
	if err := confirmAction(force, fmt.Sprintf("remove %s from sandbox %s?", what, id)); err != nil {
		return err
	}
	svc := c.Sandboxes()
	for _, p := range paths {
		if err := svc.RemoveFile(id, p); err != nil {
			return fmt.Errorf("removing %s: %w", p, err)
		}
	}
	return nil
}

// sandboxFilesPathArgs reads the <sandbox-id> <path> arguments.
func sandboxFilesPathArgs(c *CmdConfig) (string, string, error) {
	if len(c.Args) < 2 {
		return "", "", doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 2 {
		return "", "", doctl.NewTooManyArgsErr(c.NS)
	}
	return c.Args[0], c.Args[1], nil
}

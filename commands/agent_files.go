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
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

// `ls` and `cat` read the workspace through the sandbox files API
// (files/list, files/download), the same routes `doctl sandbox files` uses.
// They are commands of their own, and not folded into `download`, because
// browsing and reading are the two things every caller needs: a script says
// what it wants rather than how it is fetched.

// AgentFiles generates the `doctl harness-runtime files` subtree for browsing
// and reading a session's workspace. It is a group rather than two flat verbs
// because `ls` is already how the flat tree spells `list` (sessions), and one
// name cannot mean both.
func AgentFiles() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "files",
			Aliases: []string{"file", "fs"},
			Short:   "Browse and read a session workspace",
			Long:    agentsFilesRootHelpMD,
		},
	}

	ns := agentSubNS("agents.files")

	cmdLs := CmdBuilder(cmd, RunAgentsFilesLs, "ls <session> [path]",
		"List files in a session workspace",
		agentsFilesLsHelpMD,
		Writer, append(ns, aliasOpt("list"),
			displayerType(&displayers.HostedAgentWorkspaceEntry{}))...)
	AddBoolFlag(cmdLs, doctl.ArgAgentLsRecursive, "R", false, "List nested entries, not just the immediate children")
	AddIntFlag(cmdLs, doctl.ArgAgentExecTimeout, "", 0, "Deprecated and ignored: the files API has no per-call timeout")
	cmdLs.Flags().MarkDeprecated(doctl.ArgAgentExecTimeout, "the sandbox files API has no per-call timeout, so this does nothing")
	cmdLs.Example = `doctl harness-runtime files ls sess_abc123; doctl harness-runtime files ls my-session src; doctl harness-runtime files ls my-session src --recursive`

	cmdCat := CmdBuilder(cmd, RunAgentsFilesCat, "cat <session> <path>",
		"Print a file from a session workspace",
		agentsFilesCatHelpMD,
		Writer, append(ns,
			displayerType(&displayers.HostedAgentWorkspaceFile{}))...)
	AddIntFlag(cmdCat, doctl.ArgAgentExecTimeout, "", 0, "Deprecated and ignored: the files API has no per-call timeout")
	cmdCat.Flags().MarkDeprecated(doctl.ArgAgentExecTimeout, "the sandbox files API has no per-call timeout, so this does nothing")
	cmdCat.Example = `doctl harness-runtime files cat sess_abc123 src/main.go`

	requireAgentSubcommand(cmd)
	return cmd
}

// agentWorkspaceRoot is the workspace root of an agent sandbox. The files API
// takes absolute paths, so a relative path is resolved against it, matching
// `--workspace-path` on upload and download.
const agentWorkspaceRoot = "/workspace"

// agentRecursiveDepth is the depth `ls --recursive` asks for: the files API
// has no "all levels", so this is deep enough for any real tree.
const agentRecursiveDepth = 64

// workspaceEntryTypeDir labels a directory.
const workspaceEntryTypeDir = "dir"

// workspaceAbsPath resolves a path given to files ls/cat against the workspace
// root. An absolute path is used as it is.
func workspaceAbsPath(p string) string {
	if path.IsAbs(p) {
		return path.Clean(p)
	}
	return path.Join(agentWorkspaceRoot, p)
}

// workspaceRelPath is the form of an absolute path that is handed back to the
// other commands: relative to the workspace root when it is inside it.
func workspaceRelPath(abs string) string {
	if rel, ok := strings.CutPrefix(abs, agentWorkspaceRoot+"/"); ok {
		return rel
	}
	return abs
}

// workspaceEntryType maps a files API entry type to a label worth reading in
// a table. An unknown type is passed through rather than dropped, so a listing
// never hides an entry doctl did not recognize.
func workspaceEntryType(t godo.SandboxFileEntryType) string {
	switch t {
	case godo.SandboxFileEntryTypeFile:
		return "file"
	case godo.SandboxFileEntryTypeDirectory:
		return workspaceEntryTypeDir
	case godo.SandboxFileEntryTypeSymlink:
		return "symlink"
	default:
		return strings.ToLower(strings.TrimPrefix(string(t), "FILE_ENTRY_TYPE_"))
	}
}

// RunAgentsFilesLs lists the entries of one directory in the session's
// workspace. The result is rendered as a table: the paths in the Path column
// are the ones to hand to a follow-up `ls`, `cat`, `download`, or
// `exec --workdir`.
func RunAgentsFilesLs(c *CmdConfig) error {
	// args[0] is the session; args[1], when given, is the directory to list.
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 2 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	target := agentWorkspaceRoot
	if len(c.Args) == 2 && c.Args[1] != "" {
		target = workspaceAbsPath(c.Args[1])
	}
	recursive, err := c.Doit.GetBool(c.NS, doctl.ArgAgentLsRecursive)
	if err != nil {
		return err
	}
	depth := 1
	if recursive {
		depth = agentRecursiveDepth
	}

	list, err := c.Sandboxes().ListFiles(sessionID, target, depth)
	if err != nil {
		return fmt.Errorf("listing %s: %w", target, err)
	}
	entries := make([]displayers.HostedAgentWorkspaceEntryItem, 0, len(list))
	for _, e := range list {
		entries = append(entries, displayers.HostedAgentWorkspaceEntryItem{
			Type:       workspaceEntryType(e.Type),
			SizeBytes:  e.Size,
			ModifiedAt: e.ModifiedTime.Time,
			Path:       workspaceRelPath(e.Path),
		})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Path < entries[j].Path })
	return c.Display(&displayers.HostedAgentWorkspaceEntry{Entries: entries})
}

// RunAgentsFilesCat prints one file from the session's workspace. The bytes
// are reproduced verbatim, so `cat` composes in a pipeline.
func RunAgentsFilesCat(c *CmdConfig) error {
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 2 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	path := c.Args[1]
	abs := workspaceAbsPath(path)

	var buf bytes.Buffer
	if _, err := c.Sandboxes().DownloadFile(sessionID, abs, &buf, false); err != nil {
		return fmt.Errorf("reading %s: %w", abs, err)
	}

	// As with exec, the file's bytes are the default output, and a caller who
	// asked for a document or for columns gets those instead.
	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentWorkspaceFile{
			Path:      path,
			Content:   buf.String(),
			SizeBytes: buf.Len(),
		})
	}
	// Verbatim, and with no added newline: the file's bytes are the output
	// contract, so anything appended here would corrupt a piped payload.
	_, err = c.Out.Write(buf.Bytes())
	return err
}

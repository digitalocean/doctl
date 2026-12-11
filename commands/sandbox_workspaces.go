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
	"fmt"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

const (
	minSandboxWorkspaceSizeGiB = 1
	maxSandboxWorkspaceSizeGiB = 100
)

// addSandboxWorkspaceCmds adds the `workspace` group to `doctl sandbox`.
func addSandboxWorkspaceCmds(parent *Command) {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "workspace",
			Aliases: []string{"workspaces", "ws"},
			Short:   "Manage sandbox workspaces",
			Long: "The subcommands of `doctl sandbox workspace` manage persistent workspaces. " +
				"A workspace is a volume that you attach to a new sandbox with `doctl sandbox create --workspace-id`. " +
				"Its files appear under /workspace and survive the sandbox. A new workspace is ready when its state is available.",
		},
	}
	parent.AddCommand(cmd)

	cmdCreate := CmdBuilder(cmd, RunSandboxWorkspaceCreate, "create",
		"Create a workspace",
		"Creates a persistent workspace. It starts in the creating state and is ready to attach when its state is available.",
		Writer, aliasOpt("c"), displayerType(&displayers.SandboxWorkspace{}))
	AddIntFlag(cmdCreate, doctl.ArgSandboxWorkspaceSizeGiB, "", 0,
		fmt.Sprintf("The size limit of the workspace in GiB, %d to %d", minSandboxWorkspaceSizeGiB, maxSandboxWorkspaceSizeGiB), requiredOpt())
	AddStringFlag(cmdCreate, doctl.ArgSandboxSnapshotName, "", "", "An optional name for the workspace")
	AddStringFlag(cmdCreate, doctl.ArgSandboxIdempotencyKey, "", "",
		"An optional key that makes a retried workspace create safe: within 24 hours the same key and options return the first result, and the same key with different options fails with 422"+". Without a key, doctl sends a new random one")
	cmdCreate.Example = "The following example creates a named 10 GiB workspace: doctl sandbox workspace create --size-gib 10 --name my-workspace"

	cmdList := CmdBuilder(cmd, RunSandboxWorkspaceList, "list",
		"List your workspaces",
		"Lists your team's workspaces. Use `--state` to show only workspaces in one state, such as `available` or `attached`.",
		Writer, aliasOpt("ls"), displayerType(&displayers.SandboxWorkspace{}))
	AddStringFlag(cmdList, doctl.ArgSandboxState, "", "",
		"Show only workspaces in this state: creating, available, attaching, attached, releasing, deleting or failed")
	AddIntFlag(cmdList, doctl.ArgSandboxWorkspacePageSize, "", 0, "How many workspaces to request per page. All pages are listed")
	cmdList.Example = "The following example lists the available workspaces: doctl sandbox workspace list --state available"

	cmdGet := CmdBuilder(cmd, RunSandboxWorkspaceGet, "get <workspace-id>",
		"Retrieve a workspace",
		"Retrieves a workspace: its size limit, state, the sandbox it is attached to, and when it was last saved.",
		Writer, aliasOpt("g"), displayerType(&displayers.SandboxWorkspace{}))
	cmdGet.Example = "The following example shows only the state of a workspace: " +
		"doctl sandbox workspace get 33333333-4444-4555-8666-777777777777 --format State"

	cmdDelete := CmdBuilder(cmd, RunSandboxWorkspaceDelete, "delete <workspace-id>...",
		"Permanently delete one or more workspaces",
		"Permanently deletes the workspaces you name, with their files. A workspace attached to a sandbox cannot be deleted. This is irreversible.",
		Writer, aliasOpt("d", "rm"))
	AddBoolFlag(cmdDelete, doctl.ArgForce, doctl.ArgShortForce, false, "Delete the workspace(s) without a confirmation prompt")
	cmdDelete.Example = "The following example deletes a workspace without asking: " +
		"doctl sandbox workspace delete 33333333-4444-4555-8666-777777777777 --force"
}

// RunSandboxWorkspaceCreate creates a workspace.
func RunSandboxWorkspaceCreate(c *CmdConfig) error {
	if len(c.Args) != 0 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	size, err := c.Doit.GetInt(c.NS, doctl.ArgSandboxWorkspaceSizeGiB)
	if err != nil {
		return err
	}
	if size < minSandboxWorkspaceSizeGiB || size > maxSandboxWorkspaceSizeGiB {
		return fmt.Errorf("--%s %d must be between %d and %d", doctl.ArgSandboxWorkspaceSizeGiB, size,
			minSandboxWorkspaceSizeGiB, maxSandboxWorkspaceSizeGiB)
	}
	name, err := c.Doit.GetString(c.NS, doctl.ArgSandboxSnapshotName)
	if err != nil {
		return err
	}
	key, err := c.Doit.GetString(c.NS, doctl.ArgSandboxIdempotencyKey)
	if err != nil {
		return err
	}
	ws, err := c.Sandboxes().CreateWorkspace(&godo.SandboxWorkspaceCreateRequest{Name: name, SizeLimitGiB: size, IdempotencyKey: key})
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxWorkspace{Workspaces: do.SandboxWorkspaces{*ws}})
}

// RunSandboxWorkspaceList lists workspaces.
func RunSandboxWorkspaceList(c *CmdConfig) error {
	if len(c.Args) != 0 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	flag, err := c.Doit.GetString(c.NS, doctl.ArgSandboxState)
	if err != nil {
		return err
	}
	state, err := parseSandboxWorkspaceState(flag)
	if err != nil {
		return err
	}
	pageSize, err := c.Doit.GetInt(c.NS, doctl.ArgSandboxWorkspacePageSize)
	if err != nil {
		return err
	}
	if pageSize < 0 {
		return fmt.Errorf("--%s must not be negative", doctl.ArgSandboxWorkspacePageSize)
	}
	list, err := c.Sandboxes().ListWorkspaces(state, pageSize)
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxWorkspace{Workspaces: list})
}

// RunSandboxWorkspaceGet retrieves a workspace.
func RunSandboxWorkspaceGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	ws, err := c.Sandboxes().GetWorkspace(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxWorkspace{Workspaces: do.SandboxWorkspaces{*ws}})
}

// RunSandboxWorkspaceDelete deletes one or more workspaces.
func RunSandboxWorkspaceDelete(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "sandbox workspace", len(c.Args)); err != nil {
		return err
	}
	svc := c.Sandboxes()
	for _, id := range c.Args {
		if err := svc.DeleteWorkspace(id); err != nil {
			return fmt.Errorf("deleting workspace %s: %w", id, err)
		}
	}
	return nil
}

// parseSandboxWorkspaceState turns a --state value such as available into an
// API state. An empty value means any state.
func parseSandboxWorkspaceState(flag string) (godo.SandboxWorkspaceState, error) {
	f := strings.ToLower(strings.TrimSpace(flag))
	if f == "" {
		return "", nil
	}
	switch s := godo.SandboxWorkspaceState("WORKSPACE_STATE_" + strings.ToUpper(f)); s {
	case godo.SandboxWorkspaceStateCreating, godo.SandboxWorkspaceStateAvailable, godo.SandboxWorkspaceStateAttaching,
		godo.SandboxWorkspaceStateAttached, godo.SandboxWorkspaceStateReleasing, godo.SandboxWorkspaceStateDeleting,
		godo.SandboxWorkspaceStateFailed:
		return s, nil
	}
	return "", fmt.Errorf("--%s %q must be one of creating, available, attaching, attached, releasing, deleting or failed", doctl.ArgSandboxState, flag)
}

/*
Copyright 2025 The Doctl Authors All rights reserved.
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
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/pkg/terminal"
	"github.com/digitalocean/godo"
	"github.com/gorilla/websocket"
	"github.com/spf13/cobra"
	"golang.org/x/sync/errgroup"
	"golang.org/x/term"
)

// MicroVM creates the microvm command tree.
func MicroVM() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:   "microvm",
			Short: "Manage MicroVMs",
			Long: `The subcommands under ` + "`" + `doctl compute microvm` + "`" + ` manage MicroVMs — lightweight ` +
				`microVM sandboxes that pause when idle and resume on demand. Use these commands to ` +
				`create, inspect, pause, resume, delete, exec into, and console into MicroVMs, and to manage their checkpoints.`,
		},
	}

	cmdMicroVMList := CmdBuilder(cmd, RunMicroVMList, "list",
		"List MicroVMs on your account",
		"Retrieves a list of MicroVMs on your account. Filters combine with logical AND: `--region`, `--name`, `--tag-name`, `--fork-id`, and `--forked-from`.",
		Writer, aliasOpt("ls"), displayerType(&displayers.MicroVM{}))
	AddStringFlag(cmdMicroVMList, doctl.ArgRegionSlug, "", "",
		"Filter MicroVMs by region slug, such as `nyc1`")
	AddStringFlag(cmdMicroVMList, "name", "", "",
		"Filter MicroVMs by exact name")
	AddStringFlag(cmdMicroVMList, doctl.ArgTagName, "", "",
		"Filter MicroVMs by resource tag name. A tag that matches nothing returns an empty list")
	AddStringFlag(cmdMicroVMList, "fork-id", "", "",
		"Filter to the copies one fork created, by the fork ID the fork command reported")
	AddStringFlag(cmdMicroVMList, "forked-from", "", "",
		"Filter to the MicroVMs forked from this MicroVM ID, across all of its forks")

	CmdBuilder(cmd, RunMicroVMGet, "get <microvm-id>",
		"Retrieve information about a MicroVM",
		"Retrieves information about a MicroVM by its UUID.",
		Writer, aliasOpt("g"), displayerType(&displayers.MicroVM{}))

	cmdMicroVMCreate := CmdBuilder(cmd, RunMicroVMCreate, "create <microvm-name>",
		"Create a new MicroVM",
		"Creates a new MicroVM. Provide exactly one of `--oci-ref` or `--checkpoint-id`. "+
			"When creating from an OCI ref, `--region`, `--cpu`, and `--memory` are required. "+
			"When restoring from a checkpoint, region/size/environment may be omitted to inherit from the checkpoint.",
		Writer, aliasOpt("c"), displayerType(&displayers.MicroVM{}))
	AddStringFlag(cmdMicroVMCreate, doctl.ArgRegionSlug, "", "",
		"A `slug` specifying the region to create the MicroVM in, such as `nyc1` (required for `--oci-ref`; optional for `--checkpoint-id`)")
	AddIntFlag(cmdMicroVMCreate, "cpu", "", 0,
		"Number of vCPUs (required for `--oci-ref`; optional for `--checkpoint-id`)")
	AddIntFlag(cmdMicroVMCreate, "memory", "", 0,
		"Memory in MiB (required for `--oci-ref`; optional for `--checkpoint-id`)")
	AddStringFlag(cmdMicroVMCreate, "oci-ref", "", "",
		"OCI reference for the workload container (mutually exclusive with `--checkpoint-id`)")
	AddStringFlag(cmdMicroVMCreate, "registry-credential", "", "",
		"The login for a private `--oci-ref` image in a registry other than DigitalOcean Container Registry, in `USERNAME=PASSWORD` form. "+
			"`USERNAME=-` reads the password from stdin and `USERNAME=@path` reads it from a file, so the password stays out of shell history "+
			"(e.g. `aws ecr get-login-password | doctl compute microvm create ... --registry-credential AWS=-`). "+
			"The login is used for the one image pull during create and is not stored after it. Only valid with `--oci-ref`.")
	AddStringFlag(cmdMicroVMCreate, "checkpoint-id", "", "",
		"Checkpoint UUID to restore (mutually exclusive with `--oci-ref`)")
	AddStringFlag(cmdMicroVMCreate, "networking", "", "",
		"Networking mode for the MicroVM: `public` or `vpc`")
	AddStringFlag(cmdMicroVMCreate, doctl.ArgVPCUUID, "", "",
		"The UUID of a non-default VPC to place the MicroVM in (only valid when `--networking=vpc`)")
	AddBoolFlag(cmdMicroVMCreate, "auto-pause", "", false,
		"Whether the MicroVM auto-pauses after the idle timeout. Omit to keep the product default (enabled). Pass `--auto-pause=false` to disable")
	AddStringFlag(cmdMicroVMCreate, "auto-pause-idle-timeout", "", "",
		"Idle duration before auto-pause (e.g. `5m`, `30s`). Can be set without `--auto-pause`")
	AddBoolFlag(cmdMicroVMCreate, "auto-resume", "", false,
		"Whether the MicroVM auto-resumes on incoming HTTP traffic. Omit to keep the default (enabled). Pass `--auto-resume=false` to require an explicit resume")
	AddIntFlag(cmdMicroVMCreate, "http-port", "", 0,
		"HTTP port exposed by the MicroVM workload")
	AddStringFlag(cmdMicroVMCreate, "http-protocol", "", "",
		"HTTP protocol served by the MicroVM: `http` or `http2`")
	AddStringSliceFlag(cmdMicroVMCreate, "ports", "", []string{},
		"Guest ports to open for ingress. Repeatable. Defaults to just `--http-port` when omitted.")
	AddStringSliceFlag(cmdMicroVMCreate, "env", "", []string{},
		"Environment variables to inject, in `KEY=VALUE` form. Repeatable.")
	AddStringSliceFlag(cmdMicroVMCreate, doctl.ArgTag, "", []string{},
		"Tags to apply to the MicroVM. Repeatable.")
	AddStringSliceFlag(cmdMicroVMCreate, "egress-allow", "", []string{},
		"A destination the MicroVM may connect to: an exact domain (`api.example.com`), a wildcard (`*.example.com`), or an exact IP address. Repeatable. "+
			"Setting an egress flag restricts outbound traffic to HTTP and HTTPS through the platform proxy, only to the allowed destinations. "+
			"Public networking only; the policy cannot be changed after create.")
	AddStringFlag(cmdMicroVMCreate, "egress-default-action", "", "",
		"What to do with a destination no `--egress-allow` rule matches: `deny` or `allow`. Defaults to `deny` when an egress policy is set")
	AddBoolFlag(cmdMicroVMCreate, "ingress", "", true,
		"Whether to create the MicroVM with a default public URL. Pass `--ingress=false` to create it without one; URLs can be added later with `doctl compute microvm url add`.")
	AddStringArrayFlag(cmdMicroVMCreate, "entrypoint", "", []string{},
		"Replace the image ENTRYPOINT, one argv element per flag (e.g. `--entrypoint /bin/sh --entrypoint=-c`). Commas are kept. "+
			"Without `--command`, the image CMD is also dropped. Only valid with `--oci-ref`; fixed at create. Not for secrets: use `--env`.")
	AddStringArrayFlag(cmdMicroVMCreate, "command", "", []string{},
		"Replace the image CMD, the arguments passed to the entrypoint, one argv element per flag. Commas are kept. "+
			"Only valid with `--oci-ref`; fixed at create. Not for secrets: use `--env`.")
	AddBoolFlag(cmdMicroVMCreate, "privileged", "", false,
		"Whether the workload runs under the privileged profile, which an image that runs its own container engine (Docker) needs. "+
			"Omit to use your team's default (privileged when Docker workloads are enabled for the team). "+
			"Pass `--privileged=false` to create an unprivileged MicroVM on such a team. Only valid with `--oci-ref`; fixed at create.")
	AddStringArrayFlag(cmdMicroVMCreate, "image-mount", "", []string{},
		"Mount a read-only OCI image into the workload before start, as `oci_ref=<ref>,target=<absolute-path>`. Repeatable, at most two. Commas in the value are kept. "+
			"The image is public, or in your team's DigitalOcean Container Registry. Only valid with `--oci-ref`; a checkpoint restore keeps the origin's mounts. "+
			"Requires the `image_mounts` feature (`doctl compute microvm options`). When an egress policy is set, the registries needed to pull these images are allowed automatically.")

	cmdMicroVMUpdate := CmdBuilder(cmd, RunMicroVMUpdate, "update <microvm-id>",
		"Update a MicroVM's name, tags, or auto-pause idle timeout",
		"Updates a running or paused MicroVM in place. Set at least one flag; settings you omit keep their current value. "+
			"Every other MicroVM setting is fixed at create, and changing one requires a new MicroVM.",
		Writer, aliasOpt("u"), displayerType(&displayers.MicroVM{}))
	AddStringFlag(cmdMicroVMUpdate, "name", "", "",
		"The new name for the MicroVM")
	AddStringSliceFlag(cmdMicroVMUpdate, doctl.ArgTag, "", []string{},
		"The complete set of tags for the MicroVM. Replaces the current tags. Repeatable.")
	AddBoolFlag(cmdMicroVMUpdate, "clear-tags", "", false,
		"Remove every tag from the MicroVM (mutually exclusive with `--tag`)")
	AddStringFlag(cmdMicroVMUpdate, "auto-pause-idle-timeout", "", "",
		"Idle duration before auto-pause (e.g. `5m`, `30s`)")

	cmdMicroVMFork := CmdBuilder(cmd, RunMicroVMFork, "fork <microvm-id>",
		"Fork a MicroVM into one or more copies",
		"Creates copies of a running or paused MicroVM from its current memory and disk state. "+
			"Each copy takes the source's size, region, networking, configuration, and tags. "+
			"A running source keeps running and a paused source stays paused.\n\n"+
			"The fork captures a checkpoint first and keeps it afterwards; each copy shows it as its source. "+
			"Without `--wait` the copies are returned in `creating`; list them later with `--fork-id` on `doctl compute microvm list`. "+
			"Copies settle independently, so some can fail while others run.\n\n"+
			"Forking is not idempotent: running the command again forks again, so doctl does not retry it. "+
			"If the command fails without a clear answer, check `doctl compute microvm list --forked-from <microvm-id>` before running it again.",
		Writer, displayerType(&displayers.MicroVM{}))
	AddIntFlag(cmdMicroVMFork, "count", "", 1,
		"The number of copies to create. The platform sets the maximum")
	AddStringFlag(cmdMicroVMFork, "name", "", "",
		"The base name of the copies. One copy takes the name as given; several take <name>-1 to <name>-N. Generated from the source's name when omitted")
	AddStringSliceFlag(cmdMicroVMFork, doctl.ArgTag, "", []string{},
		"Tags to add to every copy, on top of the source's tags. Repeatable.")
	AddWaitFlags(cmdMicroVMFork, false,
		"Wait until every copy is running or has failed before returning")

	CmdBuilder(cmd, RunMicroVMPause, "pause <microvm-id>",
		"Pause a running MicroVM",
		"Requests that the MicroVM transition to the `paused` state. Returns the mutated MicroVM.",
		Writer, displayerType(&displayers.MicroVM{}))

	CmdBuilder(cmd, RunMicroVMResume, "resume <microvm-id>",
		"Resume a paused MicroVM",
		"Requests that the MicroVM transition to the `running` state. Returns the mutated MicroVM.",
		Writer, displayerType(&displayers.MicroVM{}))

	cmdMicroVMDelete := CmdBuilder(cmd, RunMicroVMDelete, "delete <microvm-id>...",
		"Permanently delete one or more MicroVMs",
		"Permanently deletes the specified MicroVMs. This is irreversible.",
		Writer, aliasOpt("d", "rm"))
	AddBoolFlag(cmdMicroVMDelete, doctl.ArgForce, doctl.ArgShortForce, false,
		"Delete the MicroVM(s) without a confirmation prompt")

	CmdBuilder(cmd, RunMicroVMOptions, "options",
		"List MicroVM create options",
		"Retrieves the sizes (with available regions), features, and account limits available when creating a MicroVM.",
		Writer, displayerType(&displayers.MicroVMCreateOptions{}))

	cmdMicroVMExec := CmdBuilder(cmd, RunMicroVMExec, "exec <microvm-id> -- <command> [args...]",
		"Run a one-shot command in a MicroVM",
		"Runs a one-shot, non-PTY command in the MicroVM's workload container and prints stdout/stderr. "+
			"Requires the `exec_pty` feature (see `doctl compute microvm options`). A paused MicroVM is auto-resumed. "+
			"A non-zero guest exit code makes doctl exit non-zero.",
		Writer)
	AddStringFlag(cmdMicroVMExec, "cwd", "", "",
		"Working directory inside the workload container")

	CmdBuilder(cmd, RunMicroVMConsole, "console <microvm-id>",
		"Open an interactive console to a MicroVM",
		"Opens an interactive PTY console to the MicroVM's workload container over WebSocket. "+
			"Requires the `exec_pty` feature (see `doctl compute microvm options`). A paused MicroVM is auto-resumed.",
		Writer)

	cmdMicroVMPortForward := CmdBuilder(cmd, RunMicroVMPortForward, "port-forward <microvm-id> [<local-port>:]<remote-port> [...]",
		"Forward local TCP ports to a MicroVM",
		"Opens a local TCP listener for each port pair. Each connection to `localhost:<local-port>` is carried over an "+
			"authenticated WebSocket to `127.0.0.1:<remote-port>` inside the MicroVM, so the port does not need a public URL. "+
			"A bare port forwards the same port on both ends; `0:<remote-port>` lets the OS pick a free local port, which is printed. "+
			"Remote ports must be between 1 and 65535; port 50051 is reserved. A paused MicroVM is resumed first. "+
			"Requires the `port_forward` feature (see `doctl compute microvm options`). "+
			"The process runs in the foreground; press Ctrl-C to stop.",
		Writer)
	AddStringFlag(cmdMicroVMPortForward, doctl.ArgAgentForwardAddress, "", "127.0.0.1", "Local bind address")
	cmdMicroVMPortForward.Example = `The following example forwards local port 8080 to port 80 inside a MicroVM: doctl compute microvm port-forward 01a0ef1a-d873-793d-ae6a-5dd6239be62a 8080:80`

	cmdMicroVMUpload := CmdBuilder(cmd, RunMicroVMUpload, "upload <microvm-id>",
		"Upload a file into a MicroVM",
		"Uploads a single local file (at most 64 MiB) into the MicroVM's workload container at `--path`, "+
			"replacing any existing file. The parent directory must already exist. "+
			"Requires the `file_transfer` feature (see `doctl compute microvm options`). A paused MicroVM is auto-resumed.",
		Writer, displayerType(&displayers.MicroVMFile{}))
	AddStringFlag(cmdMicroVMUpload, "local-file", "", "",
		"Path of the local file to upload", requiredOpt())
	AddStringFlag(cmdMicroVMUpload, "path", "", "",
		"Absolute destination path inside the workload container, such as `/app/config.json`", requiredOpt())
	AddStringFlag(cmdMicroVMUpload, "mode", "", "",
		"Octal permission `mode` for the file, such as 0600 (defaults to 0644)")
	AddIntFlag(cmdMicroVMUpload, "uid", "", 0,
		"Owner user `id` for the file, set together with --gid (defaults to the container's user)")
	AddIntFlag(cmdMicroVMUpload, "gid", "", 0,
		"Owner group `id` for the file, set together with --uid (defaults to the container's group)")

	cmdMicroVMDownload := CmdBuilder(cmd, RunMicroVMDownload, "download <microvm-id>",
		"Download a file from a MicroVM",
		"Downloads a single regular file (at most 64 MiB) from the MicroVM's workload container and saves it locally. "+
			"The content is verified against the server's SHA-256 digest. "+
			"Requires the `file_transfer` feature (see `doctl compute microvm options`). A paused MicroVM is auto-resumed.",
		Writer)
	AddStringFlag(cmdMicroVMDownload, "path", "", "",
		"Absolute path of the file inside the workload container", requiredOpt())
	AddStringFlag(cmdMicroVMDownload, "save-to", "", "",
		"Local path to write the file to. An existing file is overwritten", requiredOpt())

	cmd.AddCommand(microVMCheckpoints())
	cmd.AddCommand(microVMURLs())
	cmd.AddCommand(microVMAccessTokens())

	return cmd
}

func microVMAccessTokens() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "access-token",
			Aliases: []string{"access-tokens"},
			Short:   "Manage MicroVM access tokens",
			Long: `The subcommands under ` + "`" + `doctl compute microvm access-token` + "`" + ` manage ` +
				`API tokens that grant access to the public endpoint of one MicroVM only. ` +
				`A MicroVM can have at most 10 live access tokens. Deleting the MicroVM revokes them.`,
		},
	}

	cmdCreate := CmdBuilder(cmd, RunMicroVMAccessTokenCreate, "create <microvm-id>",
		"Create an access token for a MicroVM",
		"Creates an API token that grants access to the public endpoint of the MicroVM only. "+
			"The token value is shown once, in this output. Save it: `list` never returns it. "+
			"To recover a lost token, revoke it and create a new one. "+
			"The token works on the default URL of the MicroVM. Extra URLs accept team tokens only for now.",
		Writer, aliasOpt("c"), displayerType(&displayers.MicroVMAccessToken{}))
	AddStringFlag(cmdCreate, "name", "", "",
		"A name for the token, unique among the live access tokens of the MicroVM (1 to 64 characters)", requiredOpt())
	AddIntFlag(cmdCreate, "expires-in-seconds", "", 0,
		"The lifetime of the token in seconds. Omit for a token that does not expire")

	CmdBuilder(cmd, RunMicroVMAccessTokenList, "list <microvm-id>",
		"List the access tokens of a MicroVM",
		"Lists the live access tokens of the MicroVM, oldest first. Token values are never shown.",
		Writer, aliasOpt("ls"), displayerType(&displayers.MicroVMAccessToken{}))

	cmdRevoke := CmdBuilder(cmd, RunMicroVMAccessTokenRevoke, "revoke <microvm-id> <token-id>",
		"Revoke an access token of a MicroVM",
		"Revokes an access token. The token stops working right away. Revoke is permanent.",
		Writer, aliasOpt("rm", "delete"))
	AddBoolFlag(cmdRevoke, doctl.ArgForce, doctl.ArgShortForce, false,
		"Revoke the access token without a confirmation prompt")

	return cmd
}

func microVMURLs() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "url",
			Aliases: []string{"urls"},
			Short:   "Manage MicroVM ingress URLs",
			Long: `The subcommands under ` + "`" + `doctl compute microvm url` + "`" + ` manage a ` +
				`MicroVM's public ingress URLs — the system default URL and any you add. ` +
				`A MicroVM can have at most 10 URLs.`,
		},
	}

	CmdBuilder(cmd, RunMicroVMURLList, "list <microvm-id>",
		"List a MicroVM's ingress URLs",
		"Lists the public ingress URLs attached to a MicroVM, the system default URL included.",
		Writer, aliasOpt("ls"), displayerType(&displayers.MicroVMURL{}))

	cmdAdd := CmdBuilder(cmd, RunMicroVMURLAdd, "add <microvm-id>",
		"Add an ingress URL to a MicroVM",
		"Adds a public ingress URL to a running or paused MicroVM. The URL routes to `--port`, "+
			"which must be one of the MicroVM's ports; when omitted it defaults to the MicroVM's HTTP port. "+
			"A MicroVM can have at most 10 URLs.",
		Writer, aliasOpt("a"), displayerType(&displayers.MicroVMURL{}))
	AddIntFlag(cmdAdd, "port", "", 0,
		"Guest port the URL routes to. Must be one of the MicroVM's ports. Defaults to the MicroVM's HTTP port when omitted.")

	cmdRemove := CmdBuilder(cmd, RunMicroVMURLRemove, "remove <microvm-id> <url-id>",
		"Remove an ingress URL from a MicroVM",
		"Removes a public ingress URL from a running or paused MicroVM, the system default URL included. "+
			"The hostname stops resolving and is not reused.",
		Writer, aliasOpt("rm"))
	AddBoolFlag(cmdRemove, doctl.ArgForce, doctl.ArgShortForce, false,
		"Remove the URL without a confirmation prompt")

	return cmd
}

func microVMCheckpoints() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "checkpoint",
			Aliases: []string{"checkpoints", "cp"},
			Short:   "Manage MicroVM checkpoints",
			Long: `The subcommands under ` + "`" + `doctl compute microvm checkpoint` + "`" + ` manage ` +
				`checkpoints — persisted memory and disk state captured from a MicroVM, or prepared from a container image.`,
		},
	}

	cmdList := CmdBuilder(cmd, RunMicroVMCheckpointList, "list",
		"List MicroVM checkpoints",
		"Retrieves checkpoints for your account. Optionally filter by the MicroVM they were captured from.",
		Writer, aliasOpt("ls"), displayerType(&displayers.MicroVMCheckpoint{}))
	AddStringFlag(cmdList, "microvm-id", "", "",
		"Filter checkpoints captured from this MicroVM UUID")

	CmdBuilder(cmd, RunMicroVMCheckpointGet, "get <checkpoint-id>",
		"Retrieve a MicroVM checkpoint",
		"Retrieves information about a checkpoint by its UUID.",
		Writer, aliasOpt("g"), displayerType(&displayers.MicroVMCheckpoint{}))

	cmdCreate := CmdBuilder(cmd, RunMicroVMCheckpointCreate, "create <microvm-id>",
		"Create a checkpoint of a MicroVM",
		"Starts an asynchronous checkpoint of a running MicroVM.",
		Writer, aliasOpt("c"), displayerType(&displayers.MicroVMCheckpoint{}))
	AddStringFlag(cmdCreate, "name", "", "",
		"Optional human-readable name for the checkpoint")

	cmdFromImage := CmdBuilder(cmd, RunMicroVMCheckpointCreateFromImage, "create-from-image",
		"Prepare a checkpoint from a container image",
		"Pulls and unpacks an OCI image into a checkpoint without starting it. "+
			"The image, region, and size are fixed by the checkpoint. "+
			"Each MicroVM created from it with `doctl compute microvm create --checkpoint-id` starts the container with no image pull, "+
			"and sets its own environment, entrypoint, command, and ports. "+
			"Without `--wait` the checkpoint is returned in `CHECKPOINT_CREATING`; check on it with `doctl compute microvm checkpoint get`.",
		Writer, displayerType(&displayers.MicroVMCheckpoint{}))
	AddStringFlag(cmdFromImage, "oci-ref", "", "",
		"OCI reference of the container image to prepare", requiredOpt())
	AddStringFlag(cmdFromImage, doctl.ArgRegionSlug, "", "",
		"A `slug` specifying the region to prepare the checkpoint in, such as `nyc1`", requiredOpt())
	AddIntFlag(cmdFromImage, "cpu", "", 0,
		"Number of vCPUs that MicroVMs created from the checkpoint get", requiredOpt())
	AddIntFlag(cmdFromImage, "memory", "", 0,
		"Memory in MiB that MicroVMs created from the checkpoint get", requiredOpt())
	AddStringFlag(cmdFromImage, "name", "", "",
		"Optional human-readable name for the checkpoint")
	AddStringFlag(cmdFromImage, "registry-credential", "", "",
		"The login for a private `--oci-ref` image in a registry other than DigitalOcean Container Registry, in `USERNAME=PASSWORD` form. "+
			"`USERNAME=-` reads the password from stdin and `USERNAME=@path` reads it from a file, so the password stays out of shell history "+
			"(e.g. `aws ecr get-login-password | doctl compute microvm checkpoint create-from-image ... --registry-credential AWS=-`). "+
			"The login is used for the one image pull and is not stored after it.")
	AddWaitFlags(cmdFromImage, false,
		"Wait until the checkpoint is available or has failed before returning")

	cmdDelete := CmdBuilder(cmd, RunMicroVMCheckpointDelete, "delete <checkpoint-id>...",
		"Delete one or more MicroVM checkpoints",
		"Releases the state stored by the specified checkpoints. This is irreversible.",
		Writer, aliasOpt("d", "rm"))
	AddBoolFlag(cmdDelete, doctl.ArgForce, doctl.ArgShortForce, false,
		"Delete the checkpoint(s) without a confirmation prompt")

	return cmd
}

// RunMicroVMList lists MicroVMs, optionally filtered by region, name, and tag.
func RunMicroVMList(c *CmdConfig) error {
	region, err := c.Doit.GetString(c.NS, doctl.ArgRegionSlug)
	if err != nil {
		return err
	}
	name, err := c.Doit.GetString(c.NS, "name")
	if err != nil {
		return err
	}
	tagName, err := c.Doit.GetString(c.NS, doctl.ArgTagName)
	if err != nil {
		return err
	}
	forkID, err := c.Doit.GetString(c.NS, "fork-id")
	if err != nil {
		return err
	}
	forkedFrom, err := c.Doit.GetString(c.NS, "forked-from")
	if err != nil {
		return err
	}

	list, err := c.MicroVMs().List(do.MicroVMListFilter{
		Region:     region,
		Name:       name,
		TagName:    tagName,
		ForkID:     forkID,
		ForkedFrom: forkedFrom,
	})
	if err != nil {
		return err
	}

	return c.Display(&displayers.MicroVM{MicroVMs: list})
}

// RunMicroVMGet retrieves a MicroVM by its UUID.
func RunMicroVMGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	md, err := c.MicroVMs().Get(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVM{MicroVMs: do.MicroVMs{*md}})
}

// RunMicroVMCreate creates a MicroVM with the provided configuration.
func RunMicroVMCreate(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	name := c.Args[0]

	ociRef, err := c.Doit.GetString(c.NS, "oci-ref")
	if err != nil {
		return err
	}
	checkpointID, err := c.Doit.GetString(c.NS, "checkpoint-id")
	if err != nil {
		return err
	}
	if (ociRef == "") == (checkpointID == "") {
		return fmt.Errorf("exactly one of --oci-ref or --checkpoint-id is required")
	}
	registryCredential, err := c.Doit.GetString(c.NS, "registry-credential")
	if err != nil {
		return err
	}
	if registryCredential != "" && ociRef == "" {
		return fmt.Errorf("--registry-credential is only valid with --oci-ref; a checkpoint restore does not pull the image")
	}

	region, err := c.Doit.GetString(c.NS, doctl.ArgRegionSlug)
	if err != nil {
		return err
	}
	cpu, err := c.Doit.GetInt(c.NS, "cpu")
	if err != nil {
		return err
	}
	memory, err := c.Doit.GetInt(c.NS, "memory")
	if err != nil {
		return err
	}
	networking, err := c.Doit.GetString(c.NS, "networking")
	if err != nil {
		return err
	}
	vpcUUID, err := c.Doit.GetString(c.NS, doctl.ArgVPCUUID)
	if err != nil {
		return err
	}
	autoPause, err := c.Doit.GetBoolPtr(c.NS, "auto-pause")
	if err != nil {
		return err
	}
	autoPauseIdle, err := c.Doit.GetString(c.NS, "auto-pause-idle-timeout")
	if err != nil {
		return err
	}
	autoResume, err := c.Doit.GetBoolPtr(c.NS, "auto-resume")
	if err != nil {
		return err
	}
	httpPort, err := c.Doit.GetInt(c.NS, "http-port")
	if err != nil {
		return err
	}
	httpProtocol, err := c.Doit.GetString(c.NS, "http-protocol")
	if err != nil {
		return err
	}
	portStrs, err := c.Doit.GetStringSlice(c.NS, "ports")
	if err != nil {
		return err
	}
	envPairs, err := c.Doit.GetStringSlice(c.NS, "env")
	if err != nil {
		return err
	}
	tags, err := c.Doit.GetStringSlice(c.NS, doctl.ArgTag)
	if err != nil {
		return err
	}
	egressAllow, err := c.Doit.GetStringSlice(c.NS, "egress-allow")
	if err != nil {
		return err
	}
	egressDefaultAction, err := c.Doit.GetString(c.NS, "egress-default-action")
	if err != nil {
		return err
	}
	ingress, err := c.Doit.GetBoolPtr(c.NS, "ingress")
	if err != nil {
		return err
	}
	entrypoint, err := getInsightsStringArray(c, "entrypoint")
	if err != nil {
		return err
	}
	command, err := getInsightsStringArray(c, "command")
	if err != nil {
		return err
	}
	if ociRef == "" && (len(entrypoint) > 0 || len(command) > 0) {
		return fmt.Errorf("--entrypoint and --command are only valid with --oci-ref; a checkpoint restore keeps the origin's")
	}
	privileged, err := c.Doit.GetBoolPtr(c.NS, "privileged")
	if err != nil {
		return err
	}
	if ociRef == "" && privileged != nil {
		return fmt.Errorf("--privileged is only valid with --oci-ref; a checkpoint decides the profile itself")
	}
	imageMountsRaw, err := getInsightsStringArray(c, "image-mount")
	if err != nil {
		return err
	}
	if ociRef == "" && len(imageMountsRaw) > 0 {
		return fmt.Errorf("--image-mount is only valid with --oci-ref; a checkpoint restore keeps the origin's mounts")
	}

	req := &godo.MicroVMCreateRequest{Name: name}
	if len(entrypoint) > 0 {
		req.Entrypoint = entrypoint
	}
	if len(command) > 0 {
		req.Command = command
	}
	if len(imageMountsRaw) > 0 {
		mounts, err := parseImageMounts(imageMountsRaw)
		if err != nil {
			return err
		}
		req.ImageMounts = mounts
	}
	if ociRef != "" {
		if region == "" {
			return fmt.Errorf("--region is required when creating from --oci-ref")
		}
		if cpu <= 0 || memory <= 0 {
			return fmt.Errorf("--cpu and --memory are required when creating from --oci-ref")
		}
		req.Region = region
		req.Size = &godo.MicroVMSizeRequest{CPU: uint32(cpu), Memory: uint32(memory)}
		req.Source = &godo.MicroVMSource{OCIRef: ociRef}
		if registryCredential != "" {
			cred, err := parseRegistryCredential(registryCredential)
			if err != nil {
				return err
			}
			req.Source.RegistryCredential = cred
		}
	} else {
		// Checkpoint restore: leave region/size/environment unset so the API
		// inherits them (api-v2 C6), unless the caller overrides.
		req.Source = &godo.MicroVMSource{CheckpointID: checkpointID}
		if region != "" {
			req.Region = region
		}
		if cpu > 0 || memory > 0 {
			if cpu <= 0 || memory <= 0 {
				return fmt.Errorf("--cpu and --memory must both be set when overriding size")
			}
			req.Size = &godo.MicroVMSizeRequest{CPU: uint32(cpu), Memory: uint32(memory)}
		}
	}

	if networking != "" {
		req.Networking = godo.MicroVMNetworking(networking)
	}
	if vpcUUID != "" {
		req.VPCUUID = vpcUUID
	}
	// Omit auto_pause entirely unless the caller set enabled or a timeout.
	// An explicit false disables auto-pause; a timeout alone leaves the
	// product default (enabled) in place.
	if autoPause != nil || autoPauseIdle != "" {
		req.AutoPause = &godo.AutoPauseConfig{
			Enabled:     autoPause,
			IdleTimeout: autoPauseIdle,
		}
	}
	if autoResume != nil {
		req.AutoResume = autoResume
	}
	if httpPort > 0 {
		req.HTTPPort = uint32(httpPort)
	}
	if httpProtocol != "" {
		req.HTTPProtocol = godo.MicroVMHTTPProtocol(httpProtocol)
	}
	if len(portStrs) > 0 {
		ports, err := parsePorts(portStrs)
		if err != nil {
			return err
		}
		req.Ports = ports
	}
	if len(envPairs) > 0 {
		env, err := parseEnvPairs(envPairs)
		if err != nil {
			return err
		}
		req.Environment = env
	}
	if len(tags) > 0 {
		req.Tags = tags
	}
	// Leave EgressPolicy nil unless an egress flag was set: nil keeps egress
	// unrestricted (or inherits a checkpoint's policy).
	if len(egressAllow) > 0 || egressDefaultAction != "" {
		policy, err := buildEgressPolicy(egressAllow, egressDefaultAction)
		if err != nil {
			return err
		}
		req.EgressPolicy = policy
	}
	// Omit ingress unless the caller set it: nil keeps the API default (a
	// default URL is created). --ingress=false opts out.
	if ingress != nil {
		req.Ingress = ingress
	}
	// Omit privileged unless the caller set it: nil takes the team's default,
	// and an explicit false is how a team with Docker workloads opts out.
	if privileged != nil {
		req.Privileged = privileged
	}

	md, err := c.MicroVMs().Create(req)
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVM{MicroVMs: do.MicroVMs{*md}})
}

// RunMicroVMUpdate changes the name, tags, or auto-pause idle timeout of a MicroVM.
func RunMicroVMUpdate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	name, err := c.Doit.GetString(c.NS, "name")
	if err != nil {
		return err
	}
	tags, err := c.Doit.GetStringSlice(c.NS, doctl.ArgTag)
	if err != nil {
		return err
	}
	clearTags, err := c.Doit.GetBool(c.NS, "clear-tags")
	if err != nil {
		return err
	}
	idleTimeout, err := c.Doit.GetString(c.NS, "auto-pause-idle-timeout")
	if err != nil {
		return err
	}

	if clearTags && len(tags) > 0 {
		return fmt.Errorf("--tag and --clear-tags are mutually exclusive")
	}
	req := &godo.MicroVMUpdateRequest{Name: name}
	switch {
	case clearTags:
		req.Tags = &[]string{}
	case len(tags) > 0:
		req.Tags = &tags
	}
	if idleTimeout != "" {
		req.AutoPause = &godo.AutoPauseConfig{IdleTimeout: idleTimeout}
	}
	if req.Name == "" && req.Tags == nil && req.AutoPause == nil {
		return fmt.Errorf("set at least one of --name, --tag, --clear-tags, or --auto-pause-idle-timeout")
	}

	md, err := c.MicroVMs().Update(c.Args[0], req)
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVM{MicroVMs: do.MicroVMs{*md}})
}

// RunMicroVMFork forks a MicroVM into copies and, with --wait, waits for every
// copy to settle.
func RunMicroVMFork(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	count, err := c.Doit.GetInt(c.NS, "count")
	if err != nil {
		return err
	}
	name, err := c.Doit.GetString(c.NS, "name")
	if err != nil {
		return err
	}
	tags, err := c.Doit.GetStringSlice(c.NS, doctl.ArgTag)
	if err != nil {
		return err
	}
	wait, err := c.Doit.GetBool(c.NS, doctl.ArgCommandWait)
	if err != nil {
		return err
	}
	if count < 1 {
		return fmt.Errorf("--count must be at least 1")
	}

	// Only the fork goes through the client without retries; the polls below
	// are plain reads and keep the shared one.
	forker, err := microVMsWithoutRetries(c)
	if err != nil {
		return err
	}
	fork, err := forker.Fork(c.Args[0], &godo.MicroVMForkRequest{Count: count, Name: name, Tags: tags})
	if err != nil {
		return forkOutcomeUnknown(err, c.Args[0])
	}
	copies := fork.MicroVMs
	if !wait {
		notice("Fork %s accepted%s; the copies are creating", fork.ForkID, fromCheckpoint(fork.CheckpointID))
		return c.Display(&displayers.MicroVM{MicroVMs: copies})
	}

	w, err := newWaiter(c)
	if err != nil {
		return err
	}
	if err := waitForMicroVMCopies(w, c.MicroVMs(), fork.ForkID, copies); err != nil {
		return err
	}
	if err := c.Display(&displayers.MicroVM{MicroVMs: copies}); err != nil {
		return err
	}
	if failed := countMicroVMsInState(copies, godo.MicroVMStateFailed); failed > 0 {
		return fmt.Errorf("%d of %d copies failed; see the Failure Reason column", failed, len(copies))
	}
	notice("Fork %s made %d copies%s", fork.ForkID, len(copies), fromCheckpoint(fork.CheckpointID))
	return nil
}

func fromCheckpoint(id string) string {
	if id == "" {
		return ""
	}
	return " from checkpoint " + id
}

// microVMsWithoutRetries returns a MicroVMs service that sends each request
// once. doctl retries 429s and 5xx up to --http-retry-max, and a retried fork
// whose first attempt was accepted would fork twice. Same pattern as
// disableRetriesForExec.
func microVMsWithoutRetries(c *CmdConfig) (do.MicroVMsService, error) {
	if RetryMax <= 0 {
		return c.MicroVMs(), nil
	}
	godoClient, err := c.Doit.GetGodoClient(Trace, false, c.getContextAccessToken())
	if err != nil {
		return nil, fmt.Errorf("unable to initialize DigitalOcean API client: %s", err)
	}
	return do.NewMicroVMsService(godoClient), nil
}

// forkOutcomeUnknown marks a fork error that does not say whether the fork
// was accepted: anything but a 4xx answer. The default next step for a 5xx
// is to run the command again, which could fork twice.
func forkOutcomeUnknown(err error, id string) error {
	var errResp *godo.ErrorResponse
	if errors.As(err, &errResp) && errResp.Response != nil && errResp.Response.StatusCode < http.StatusInternalServerError {
		return err
	}
	return forkOutcomeUnknownError{err: err, id: id}
}

type forkOutcomeUnknownError struct {
	err error
	id  string
}

func (e forkOutcomeUnknownError) Error() string { return e.err.Error() }
func (e forkOutcomeUnknownError) Unwrap() error { return e.err }
func (e forkOutcomeUnknownError) NextStep() string {
	return fmt.Sprintf("the fork may still have been accepted; run doctl compute microvm list --forked-from %s before forking again", e.id)
}

// forkWaitInterval is how often `fork --wait` re-reads the copies. With the
// shared 5 s default the wait returned up to 5 s after the last copy settled.
const forkWaitInterval = time.Second

// waitForMicroVMCopies polls the fork's copies until none is still creating.
// It updates copies in place. Each round is one list call filtered by
// forkID, so the wait costs the same for 1 copy or 10. A copy the list does
// not return is read on its own: one that no longer exists was deleted and
// is reported terminated. With no forkID every copy is read on its own.
func waitForMicroVMCopies(w waiter, svc do.MicroVMsService, forkID string, copies do.MicroVMs) error {
	op := waitOp{
		Activity: fmt.Sprintf("Forking into %d copies", len(copies)),
		Subject:  "the fork's copies to start",
		Success:  "Every copy has settled",
		Interval: forkWaitInterval,
	}
	return w.wait(op, func() (bool, string, error) {
		latest := map[string]do.MicroVM{}
		if forkID != "" {
			listed, err := svc.List(do.MicroVMListFilter{ForkID: forkID})
			if err != nil {
				return false, "", err
			}
			for _, md := range listed {
				latest[md.ID] = md
			}
		}
		for i := range copies {
			if copies[i].State != godo.MicroVMStateCreating {
				continue
			}
			if md, ok := latest[copies[i].ID]; ok {
				copies[i] = md
				continue
			}
			md, err := svc.Get(copies[i].ID)
			var errResp *godo.ErrorResponse
			switch {
			case errors.As(err, &errResp) && errResp.Response != nil && errResp.Response.StatusCode == http.StatusNotFound:
				copies[i].State = godo.MicroVMStateTerminated
			case err != nil:
				return false, "", err
			default:
				copies[i] = *md
			}
		}
		creating := countMicroVMsInState(copies, godo.MicroVMStateCreating)
		return creating == 0, fmt.Sprintf("%d of %d still creating", creating, len(copies)), nil
	})
}

func countMicroVMsInState(mvs do.MicroVMs, state godo.MicroVMState) int {
	n := 0
	for _, mv := range mvs {
		if mv.State == state {
			n++
		}
	}
	return n
}

// RunMicroVMPause transitions a MicroVM to the paused state.
func RunMicroVMPause(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	md, err := c.MicroVMs().Pause(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVM{MicroVMs: do.MicroVMs{*md}})
}

// RunMicroVMResume transitions a MicroVM to the running state.
func RunMicroVMResume(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	md, err := c.MicroVMs().Resume(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVM{MicroVMs: do.MicroVMs{*md}})
}

// RunMicroVMURLList lists a MicroVM's ingress URLs.
func RunMicroVMURLList(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	md, err := c.MicroVMs().Get(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVMURL{URLs: md.URLs})
}

// RunMicroVMURLAdd adds an ingress URL to a MicroVM.
func RunMicroVMURLAdd(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	port, err := c.Doit.GetInt(c.NS, "port")
	if err != nil {
		return err
	}
	req := &godo.MicroVMURLCreateRequest{}
	if port != 0 {
		if port < 1 || port > 65535 {
			return fmt.Errorf("invalid --port %d: expected an integer 1-65535", port)
		}
		req.Port = port
	}

	u, err := c.MicroVMs().AddURL(c.Args[0], req)
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVMURL{URLs: []godo.MicroVMURL{*u}})
}

// RunMicroVMURLRemove removes an ingress URL from a MicroVM.
func RunMicroVMURLRemove(c *CmdConfig) error {
	if len(c.Args) != 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if !(force || AskForConfirmDelete("MicroVM URL", 1) == nil) {
		return errOperationAborted
	}
	return c.MicroVMs().RemoveURL(c.Args[0], c.Args[1])
}

// RunMicroVMAccessTokenCreate creates an access token scoped to one MicroVM.
func RunMicroVMAccessTokenCreate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	name, err := c.Doit.GetString(c.NS, "name")
	if err != nil {
		return err
	}
	if name == "" || len(name) > 64 {
		return fmt.Errorf("--name must be between 1 and 64 characters")
	}
	expiresIn, err := c.Doit.GetInt(c.NS, "expires-in-seconds")
	if err != nil {
		return err
	}
	if expiresIn < 0 {
		return fmt.Errorf("invalid --expires-in-seconds %d: expected a positive integer", expiresIn)
	}

	tok, err := c.MicroVMs().CreateAccessToken(c.Args[0], &godo.MicroVMAccessTokenCreateRequest{
		Name:             name,
		ExpiresInSeconds: expiresIn,
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVMAccessToken{Created: tok})
}

// RunMicroVMAccessTokenList lists the live access tokens of a MicroVM.
func RunMicroVMAccessTokenList(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	list, err := c.MicroVMs().ListAccessTokens(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVMAccessToken{AccessTokens: list})
}

// RunMicroVMAccessTokenRevoke revokes an access token of a MicroVM.
func RunMicroVMAccessTokenRevoke(c *CmdConfig) error {
	if len(c.Args) != 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if !(force || AskForConfirmDelete("MicroVM access token", 1) == nil) {
		return errOperationAborted
	}
	return c.MicroVMs().RevokeAccessToken(c.Args[0], c.Args[1])
}

// RunMicroVMDelete deletes one or more MicroVMs by UUID.
func RunMicroVMDelete(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if !(force || AskForConfirmDelete("MicroVM", len(c.Args)) == nil) {
		return errOperationAborted
	}

	svc := c.MicroVMs()
	for _, id := range c.Args {
		if err := svc.Delete(id); err != nil {
			return fmt.Errorf("Unable to delete MicroVM %s: %v", id, err)
		}
	}
	return nil
}

// RunMicroVMOptions retrieves create options for MicroVMs.
func RunMicroVMOptions(c *CmdConfig) error {
	opts, err := c.MicroVMs().GetCreateOptions()
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVMCreateOptions{Options: opts})
}

// RunMicroVMCheckpointList lists checkpoints, optionally filtered by MicroVM.
func RunMicroVMCheckpointList(c *CmdConfig) error {
	microVMID, err := c.Doit.GetString(c.NS, "microvm-id")
	if err != nil {
		return err
	}
	checkpoints, err := c.MicroVMs().ListCheckpoints(microVMID)
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVMCheckpoint{Checkpoints: checkpoints})
}

// RunMicroVMCheckpointGet retrieves a checkpoint by UUID.
func RunMicroVMCheckpointGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	cp, err := c.MicroVMs().GetCheckpoint(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVMCheckpoint{Checkpoints: do.MicroVMCheckpoints{*cp}})
}

// RunMicroVMCheckpointCreate starts a checkpoint of a MicroVM.
func RunMicroVMCheckpointCreate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	name, err := c.Doit.GetString(c.NS, "name")
	if err != nil {
		return err
	}
	req := &godo.MicroVMCheckpointCreateRequest{}
	if name != "" {
		req.Name = name
	}
	cp, err := c.MicroVMs().CreateCheckpoint(c.Args[0], req)
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVMCheckpoint{Checkpoints: do.MicroVMCheckpoints{*cp}})
}

// RunMicroVMCheckpointCreateFromImage prepares a checkpoint from an OCI image
// and, with --wait, waits for it to settle.
func RunMicroVMCheckpointCreateFromImage(c *CmdConfig) error {
	ociRef, err := c.Doit.GetString(c.NS, "oci-ref")
	if err != nil {
		return err
	}
	region, err := c.Doit.GetString(c.NS, doctl.ArgRegionSlug)
	if err != nil {
		return err
	}
	cpu, err := c.Doit.GetInt(c.NS, "cpu")
	if err != nil {
		return err
	}
	memory, err := c.Doit.GetInt(c.NS, "memory")
	if err != nil {
		return err
	}
	name, err := c.Doit.GetString(c.NS, "name")
	if err != nil {
		return err
	}
	registryCredential, err := c.Doit.GetString(c.NS, "registry-credential")
	if err != nil {
		return err
	}
	wait, err := c.Doit.GetBool(c.NS, doctl.ArgCommandWait)
	if err != nil {
		return err
	}
	if ociRef == "" || region == "" {
		return fmt.Errorf("--oci-ref and --region are required")
	}
	if cpu <= 0 || memory <= 0 {
		return fmt.Errorf("--cpu and --memory are required")
	}

	req := &godo.MicroVMCheckpointFromImageCreateRequest{
		Name:   name,
		Source: &godo.MicroVMCheckpointImageSource{OCIRef: ociRef},
		Region: region,
		Size:   &godo.MicroVMSizeRequest{CPU: uint32(cpu), Memory: uint32(memory)},
	}
	if registryCredential != "" {
		cred, err := parseRegistryCredential(registryCredential)
		if err != nil {
			return err
		}
		req.Source.RegistryCredential = cred
	}

	// A retried create whose first attempt was accepted would prepare two
	// checkpoints; see microVMsWithoutRetries.
	creator, err := microVMsWithoutRetries(c)
	if err != nil {
		return err
	}
	cp, err := creator.CreateCheckpointFromImage(req)
	if err != nil {
		return err
	}
	if !wait {
		return c.Display(&displayers.MicroVMCheckpoint{Checkpoints: do.MicroVMCheckpoints{*cp}})
	}

	w, err := newWaiter(c)
	if err != nil {
		return err
	}
	if err := waitForMicroVMCheckpoint(w, c.MicroVMs(), cp); err != nil {
		return err
	}
	if err := c.Display(&displayers.MicroVMCheckpoint{Checkpoints: do.MicroVMCheckpoints{*cp}}); err != nil {
		return err
	}
	if cp.Status == godo.MicroVMCheckpointStatusFailed {
		return fmt.Errorf("checkpoint %s failed: %s", cp.ID, cp.FailureReason)
	}
	return nil
}

// waitForMicroVMCheckpoint polls a checkpoint until it is no longer creating.
// It updates cp in place.
func waitForMicroVMCheckpoint(w waiter, svc do.MicroVMsService, cp *do.MicroVMCheckpoint) error {
	op := waitOp{
		Activity: fmt.Sprintf("Preparing checkpoint %s from %s", cp.ID, cp.OCIRef),
		Subject:  fmt.Sprintf("checkpoint %s to be prepared", cp.ID),
		Success:  fmt.Sprintf("Checkpoint %s has settled", cp.ID),
	}
	return w.wait(op, func() (bool, string, error) {
		got, err := svc.GetCheckpoint(cp.ID)
		if err != nil {
			return false, "", err
		}
		*cp = *got
		return cp.Status != godo.MicroVMCheckpointStatusCreating, "", nil
	})
}

// RunMicroVMCheckpointDelete deletes one or more checkpoints.
func RunMicroVMCheckpointDelete(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if !(force || AskForConfirmDelete("MicroVM checkpoint", len(c.Args)) == nil) {
		return errOperationAborted
	}

	svc := c.MicroVMs()
	for _, id := range c.Args {
		if err := svc.DeleteCheckpoint(id); err != nil {
			return fmt.Errorf("Unable to delete checkpoint %s: %v", id, err)
		}
	}
	return nil
}

// RunMicroVMExec runs a one-shot command in a MicroVM workload container.
func RunMicroVMExec(c *CmdConfig) error {
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	id := c.Args[0]
	argv := c.Args[1:]

	cwd, err := c.Doit.GetString(c.NS, "cwd")
	if err != nil {
		return err
	}

	result, err := c.MicroVMs().Exec(id, &godo.MicroVMExecRequest{Argv: argv, Cwd: cwd})
	if err != nil {
		return err
	}

	if result.Stdout != "" {
		fmt.Fprint(c.Out, result.Stdout)
	}
	if result.Stderr != "" {
		fmt.Fprint(os.Stderr, result.Stderr)
	}
	if result.Truncated {
		fmt.Fprintln(os.Stderr, "warning: exec output was truncated by the server")
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("command exited with code %d", result.ExitCode)
	}
	return nil
}

// RunMicroVMUpload uploads a local file into a MicroVM workload container.
func RunMicroVMUpload(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	id := c.Args[0]

	localFile, err := c.Doit.GetString(c.NS, "local-file")
	if err != nil {
		return err
	}
	remotePath, err := c.Doit.GetString(c.NS, "path")
	if err != nil {
		return err
	}
	mode, err := c.Doit.GetString(c.NS, "mode")
	if err != nil {
		return err
	}
	uid, err := c.Doit.GetIntPtr(c.NS, "uid")
	if err != nil {
		return err
	}
	gid, err := c.Doit.GetIntPtr(c.NS, "gid")
	if err != nil {
		return err
	}
	if (uid == nil) != (gid == nil) {
		return errors.New("--uid and --gid must be set together")
	}
	if uid != nil && (*uid < 0 || *gid < 0) {
		return errors.New("--uid and --gid must not be negative")
	}

	f, err := os.Open(localFile)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file", localFile)
	}
	// Send the digest so the API verifies the body before replacing the target.
	sum, err := hashFile(f)
	if err != nil {
		return err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}

	req := &godo.MicroVMFileUploadRequest{
		Path:   remotePath,
		Body:   f,
		Size:   st.Size(),
		Mode:   mode,
		SHA256: sum,
	}
	if uid != nil {
		u, g := uint32(*uid), uint32(*gid)
		req.UID, req.GID = &u, &g
	}

	info, err := c.MicroVMs().UploadFile(id, req)
	if err != nil {
		return err
	}
	return c.Display(&displayers.MicroVMFile{Info: info})
}

// RunMicroVMDownload downloads a file from a MicroVM workload container to a local path.
func RunMicroVMDownload(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	id := c.Args[0]

	remotePath, err := c.Doit.GetString(c.NS, "path")
	if err != nil {
		return err
	}
	saveTo, err := c.Doit.GetString(c.NS, "save-to")
	if err != nil {
		return err
	}

	dl, err := c.MicroVMs().DownloadFile(id, remotePath)
	if err != nil {
		return err
	}
	defer dl.Body.Close()

	// Write to a temp file in the destination directory and rename at the
	// end so a failed or checksum-mismatched download never leaves a partial
	// file at saveTo. dl.Body returns godo.ErrMicroVMFileChecksum at EOF on
	// mismatch.
	tmp, err := os.CreateTemp(filepath.Dir(saveTo), ".doctl-download-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	n, err := io.Copy(tmp, dl.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), saveTo); err != nil {
		return err
	}

	fmt.Fprintf(c.Out, "Downloaded %d bytes to %s\n", n, saveTo)
	return nil
}

// RunMicroVMConsole opens an interactive PTY console to a MicroVM.
func RunMicroVMConsole(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	id := c.Args[0]

	opt := &godo.MicroVMConsoleOptions{}
	if size := terminalSize(); size != nil {
		opt.Rows = uint32(size.Height)
		opt.Cols = uint32(size.Width)
	}

	wsURL, err := c.MicroVMs().ConsoleURL(id, opt)
	if err != nil {
		return err
	}
	u, err := url.Parse(wsURL)
	if err != nil {
		return err
	}

	token := c.getContextAccessToken()
	if token == "" {
		return fmt.Errorf("access token is required for MicroVM console")
	}

	header := http.Header{}
	header.Set("Authorization", "Bearer "+token)

	conn, _, err := websocket.DefaultDialer.Dial(u.String(), header)
	if err != nil {
		return fmt.Errorf("error creating websocket connection: %w", err)
	}
	defer conn.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	term := c.Doit.Terminal()
	stdinCh := make(chan string)
	restoreTerminal, err := term.ReadRawStdin(ctx, stdinCh)
	if err != nil {
		return err
	}
	defer restoreTerminal()

	resizeEvents := make(chan terminal.TerminalSize)
	grp, ctx := errgroup.WithContext(ctx)

	grp.Go(func() error {
		return term.MonitorResizeEvents(ctx, resizeEvents)
	})

	grp.Go(func() error {
		for {
			select {
			case <-ctx.Done():
				return nil
			case in := <-stdinCh:
				if err := conn.WriteMessage(websocket.BinaryMessage, []byte(in)); err != nil {
					return fmt.Errorf("error writing stdin: %w", err)
				}
			case ev := <-resizeEvents:
				payload, err := godo.MarshalMicroVMConsoleResize(uint32(ev.Height), uint32(ev.Width))
				if err != nil {
					return fmt.Errorf("error encoding resize: %w", err)
				}
				if err := conn.WriteMessage(websocket.TextMessage, payload); err != nil {
					return fmt.Errorf("error writing resize: %w", err)
				}
			}
		}
	})

	grp.Go(func() error {
		defer cancel()
		for {
			msgType, message, err := conn.ReadMessage()
			if err != nil {
				if websocket.IsCloseError(err, websocket.CloseNormalClosure) {
					return nil
				}
				return fmt.Errorf("error reading from websocket: %w", err)
			}
			switch msgType {
			case websocket.BinaryMessage:
				if _, err := c.Out.Write(message); err != nil {
					return err
				}
			case websocket.TextMessage:
				ctrl, err := godo.ParseMicroVMConsoleControl(message)
				if err != nil {
					// ignore unrecognized control frames
					continue
				}
				if ctrl.Error != nil {
					return fmt.Errorf("console error (%s): %s", ctrl.Error.Code, ctrl.Error.Message)
				}
				if ctrl.Exit != nil {
					if ctrl.Exit.Code != 0 {
						return fmt.Errorf("console exited with code %d", ctrl.Exit.Code)
					}
					return nil
				}
				// status frames (e.g. resuming) are informational; keep the session open
			}
		}
	})

	return grp.Wait()
}

func terminalSize() *terminal.TerminalSize {
	// Best-effort initial size for ConsoleURL ?rows=&cols=. Resize events
	// update the PTY after connect; failing here just uses server defaults.
	w, h, err := term.GetSize(int(os.Stdin.Fd()))
	if err != nil || w <= 0 || h <= 0 {
		return nil
	}
	return &terminal.TerminalSize{Width: w, Height: h}
}

// parseImageMounts turns repeatable --image-mount values into create-time
// mounts. Each value is oci_ref=<ref>,target=<absolute-path>, in either order.
func parseImageMounts(raw []string) ([]godo.MicroVMImageMount, error) {
	if len(raw) > 2 {
		return nil, fmt.Errorf("at most 2 --image-mount values are allowed")
	}
	out := make([]godo.MicroVMImageMount, 0, len(raw))
	for _, item := range raw {
		mount, err := parseImageMount(item)
		if err != nil {
			return nil, err
		}
		out = append(out, mount)
	}
	return out, nil
}

func parseImageMount(raw string) (godo.MicroVMImageMount, error) {
	s := strings.TrimSpace(raw)
	ociRef, target, ok := splitImageMount(s)
	if !ok || ociRef == "" || target == "" || !strings.HasPrefix(target, "/") || target == "/" {
		return godo.MicroVMImageMount{}, fmt.Errorf("invalid --image-mount %q: expected oci_ref=<ref>,target=<absolute-path>", raw)
	}
	return godo.MicroVMImageMount{OCIRef: ociRef, Target: target}, nil
}

// splitImageMount accepts oci_ref then target, or target then oci_ref. The
// separator is the comma before the second key, so a ref may contain commas.
func splitImageMount(s string) (ociRef, target string, ok bool) {
	switch {
	case strings.HasPrefix(s, "oci_ref="):
		rest := strings.TrimPrefix(s, "oci_ref=")
		idx := strings.LastIndex(rest, ",target=")
		if idx < 0 {
			return "", "", false
		}
		return rest[:idx], rest[idx+len(",target="):], true
	case strings.HasPrefix(s, "target="):
		rest := strings.TrimPrefix(s, "target=")
		idx := strings.LastIndex(rest, ",oci_ref=")
		if idx < 0 {
			return "", "", false
		}
		return rest[idx+len(",oci_ref="):], rest[:idx], true
	default:
		return "", "", false
	}
}

// parseEnvPairs turns "KEY=VALUE" pairs into a map, returning an error on
// malformed entries.
func parseEnvPairs(pairs []string) (map[string]string, error) {
	out := make(map[string]string, len(pairs))
	for _, p := range pairs {
		key, value, ok := strings.Cut(p, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("invalid --env value %q: expected KEY=VALUE", p)
		}
		out[key] = value
	}
	return out, nil
}

// parseRegistryCredential turns --registry-credential USERNAME=PASSWORD into a
// registry login. The password can be "-" (stdin) or "@path" (a file). The
// errors never include the flag value, because it holds the password.
func parseRegistryCredential(s string) (*godo.MicroVMRegistryCredential, error) {
	username, password, ok := strings.Cut(s, "=")
	if !ok || username == "" {
		return nil, fmt.Errorf("invalid --registry-credential value: expected USERNAME=PASSWORD")
	}
	password, err := resolveKeyValueInput(password)
	if err != nil {
		return nil, fmt.Errorf("--registry-credential: could not read the password: %w", err)
	}
	if password == "" {
		return nil, fmt.Errorf("invalid --registry-credential value: the password is empty")
	}
	return &godo.MicroVMRegistryCredential{Username: username, Password: password}, nil
}

// buildEgressPolicy turns --egress-allow and --egress-default-action into an
// egress policy. A value that parses as an IP becomes an ip rule; anything
// else is a domain rule. CIDR ranges and host:port values are rejected here
// because the platform matches the host only.
func buildEgressPolicy(allow []string, defaultAction string) (*godo.MicroVMEgressPolicy, error) {
	policy := &godo.MicroVMEgressPolicy{}
	switch defaultAction {
	case "":
	case string(godo.MicroVMEgressActionDeny), string(godo.MicroVMEgressActionAllow):
		policy.DefaultAction = godo.MicroVMEgressAction(defaultAction)
	default:
		return nil, fmt.Errorf("invalid --egress-default-action %q: expected deny or allow", defaultAction)
	}

	for _, s := range allow {
		switch {
		case s == "":
			return nil, fmt.Errorf("invalid --egress-allow value: must not be empty")
		case strings.Contains(s, "/"):
			return nil, fmt.Errorf("invalid --egress-allow value %q: CIDR ranges and paths are not supported", s)
		case net.ParseIP(s) != nil:
			policy.Rules = append(policy.Rules, godo.MicroVMEgressRule{IP: s})
		case strings.Contains(s, ":"):
			return nil, fmt.Errorf("invalid --egress-allow value %q: ports are not supported", s)
		default:
			policy.Rules = append(policy.Rules, godo.MicroVMEgressRule{Domain: s})
		}
	}
	return policy, nil
}

func parsePorts(portStrs []string) ([]uint32, error) {
	ports := make([]uint32, 0, len(portStrs))
	for _, s := range portStrs {
		n, err := strconv.ParseUint(s, 10, 32)
		if err != nil || n == 0 || n > 65535 {
			return nil, fmt.Errorf("invalid --ports value %q: expected an integer 1-65535", s)
		}
		ports = append(ports, uint32(n))
	}
	return ports, nil
}

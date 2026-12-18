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
	"fmt"
	"strconv"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/digitalocean/godo/sandbox"
	"github.com/spf13/cobra"
)

const (
	// defaultSandboxTemplate is the template `sandbox create` uses without --template.
	defaultSandboxTemplate = "coding-base"
	// defaultSandboxSize is the size slug `sandbox create` uses without --size.
	defaultSandboxSize = "mars-2vcpu-4gb"

	// sandboxIfExistsError and sandboxIfExistsGet are the --if-exists values.
	sandboxIfExistsError = "error"
	sandboxIfExistsGet   = "get"
)

// Sandbox creates the sandbox command hierarchy.
func Sandbox() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "sandbox",
			Aliases: []string{"sandboxes", "sb"},
			Short:   "Manage Sandboxes",
			Long: "The subcommands of `doctl sandbox` manage DigitalOcean Sandboxes: isolated environments " +
				"created from a template. Use them to create, list, inspect, pause, resume and delete sandboxes.",
			GroupID: manageResourcesGroup,
		},
	}

	cmdSandboxCreate := CmdBuilder(cmd, RunSandboxCreate, "create",
		"Create a sandbox",
		"Creates a sandbox from a template and returns once it is running. "+
			"Without flags it uses the `"+defaultSandboxTemplate+"` template and the `"+defaultSandboxSize+"` size.",
		Writer, aliasOpt("c"), displayerType(&displayers.Sandbox{}))
	AddStringFlag(cmdSandboxCreate, doctl.ArgSandboxTemplate, "", defaultSandboxTemplate,
		"The template to create the sandbox from")
	AddStringFlag(cmdSandboxCreate, doctl.ArgSizeSlug, "", defaultSandboxSize,
		"The size slug of the sandbox. It must be an enabled size")
	AddBoolFlag(cmdSandboxCreate, doctl.ArgSandboxAllowInternetAccess, "", true,
		"Let the sandbox reach the internet. Pass --allow-internet-access=false to limit it to the platform file-transfer host")
	AddStringArrayFlag(cmdSandboxCreate, doctl.ArgSandboxEnv, "", nil,
		"An environment variable for the sandbox, in `KEY=VALUE` form. Repeatable. The values are secrets and are never shown")
	AddStringArrayFlag(cmdSandboxCreate, doctl.ArgSandboxMount, "", nil,
		"Attach a Spaces or S3 bucket with FUSE, as semicolon-separated key=value pairs: path, bucket, endpoint, access-key, secret-key, and optionally prefix and read-only. "+
			"Repeatable, up to 8. path is below /workspace. The keys are used for the mount only and are never shown. Cannot be used with --restore-from-snapshot")
	AddStringFlag(cmdSandboxCreate, doctl.ArgSandboxRestoreFromSnapshot, "", "",
		"Start from a COMPLETE snapshot of your team. --size must match the snapshot's source sandbox and --env cannot be used")
	AddStringFlag(cmdSandboxCreate, doctl.ArgSandboxWorkspaceID, "", "",
		"Attach this persistent workspace, which must be available. Its files appear under /workspace and outlive the sandbox. "+
			"Create one with doctl sandbox workspace create. Cannot be used with --restore-from-snapshot or --mount")
	AddStringSliceFlag(cmdSandboxCreate, doctl.ArgSandboxIngressPort, "", nil,
		"A sandbox port to publish as an HTTPS preview URL, 1024 to 65535. Repeatable or comma-separated, up to 5. "+
			"Without it the sandbox publishes the default ports 8642, 8080, 9090, 8000 and 9000; a list replaces them. "+
			"Fixed for the life of the sandbox. Get the URL with doctl sandbox ingress get")
	AddStringArrayFlag(cmdSandboxCreate, doctl.ArgSandboxAllowHost, "", nil,
		"A host the sandbox may reach, such as api.github.com or *.example.com. Repeatable. Turns on a default-deny proxy. Set at create time only")
	AddStringArrayFlag(cmdSandboxCreate, doctl.ArgSandboxAllowIP, "", nil,
		"An exact IPv4 or IPv6 address the sandbox may reach. Repeatable. Set at create time only")
	AddStringFlag(cmdSandboxCreate, doctl.ArgSandboxVPCUUID, "", "",
		"Route the sandbox's egress through this VPC, which must be in the sandbox's region")
	AddStringFlag(cmdSandboxCreate, doctl.ArgSandboxSubnetUUID, "", "",
		"The subnet of --vpc-uuid. The VPC's default subnet is used when empty")
	AddStringFlag(cmdSandboxCreate, doctl.ArgSandboxName, "", "",
		"A name for the sandbox, unique among your team's creating, running and paused sandboxes, ignoring case. "+
			"1 to 64 letters, digits, -, . or _, starting and ending with a letter or digit, and not in UUID form. "+
			"Use it with doctl sandbox get and doctl sandbox list --name")
	AddStringArrayFlag(cmdSandboxCreate, doctl.ArgSandboxLabel, "", nil,
		"A label for the sandbox, in `KEY=VALUE` form. Repeatable, up to 50. Find sandboxes by label with doctl sandbox list --label")
	AddStringFlag(cmdSandboxCreate, doctl.ArgSandboxIfExists, "", sandboxIfExistsError,
		"What to do when another sandbox already has --name: error fails, get returns that sandbox once it is running or paused, "+
			"even if its template, size or labels differ")
	cmdSandboxCreate.Example = "The following example creates a sandbox from the default template and size: doctl sandbox create\n\n" +
		"The following example creates a sandbox named launch-7f3a, or returns the one that already has that name: " +
		"doctl sandbox create --name launch-7f3a --label launch=launch-7f3a --if-exists=get\n\n" +
		"The following example mounts a Spaces bucket read-only: doctl sandbox create " +
		"--mount \"path=/workspace/data;bucket=my-bucket;endpoint=https://nyc3.digitaloceanspaces.com;access-key=$KEY;secret-key=$SECRET;read-only=true\"\n\n" +
		"The following example publishes ports 3000 and 5173 as preview URLs: doctl sandbox create --ingress-port 3000 --ingress-port 5173\n\n" +
		"The following example attaches a persistent workspace: doctl sandbox create --workspace-id <workspace-id>\n\n" +
		"The following example restores a sandbox from a snapshot: doctl sandbox create --restore-from-snapshot <snapshot-id>\n\n" +
		"The following example lets a sandbox reach only two hosts: " +
		"doctl sandbox create --allow-host api.github.com --allow-host '*.example.com'\n\n" +
		"The following example creates a sandbox with no internet access and one environment variable: " +
		"doctl sandbox create --template coding-base --size mars-2vcpu-4gb --allow-internet-access=false --env API_KEY=secret"

	cmdSandboxList := CmdBuilder(cmd, RunSandboxList, "list",
		"List the sandboxes on your account",
		"Lists the sandboxes on your account, newest first. Use `--state`, `--name`, `--label` and `--template` to show only the sandboxes that match all of them.",
		Writer, aliasOpt("ls"), displayerType(&displayers.Sandbox{}))
	AddStringFlag(cmdSandboxList, doctl.ArgSandboxState, "", "",
		"Show only sandboxes in this state: running, paused or creating")
	AddStringFlag(cmdSandboxList, doctl.ArgSandboxName, "", "",
		"Show only the sandbox with this name, ignoring case")
	AddStringArrayFlag(cmdSandboxList, doctl.ArgSandboxLabel, "", nil,
		"Show only sandboxes with this label, in `KEY=VALUE` form, matched exactly. Repeatable: a sandbox must have every label")
	AddStringFlag(cmdSandboxList, doctl.ArgSandboxTemplate, "", "",
		"Show only sandboxes created from this template")
	cmdSandboxList.Example = "The following example lists the running sandboxes: doctl sandbox list --state running\n\n" +
		"The following example lists the running sandboxes of one rollout: doctl sandbox list --label rollout=r-2026-12-17 --state running"

	cmdSandboxGet := CmdBuilder(cmd, RunSandboxGet, "get <name-or-id>",
		"Retrieve a sandbox",
		"Retrieves the details of a sandbox by its ID or its name: its ID, name, template, state, size, labels and creation time.",
		Writer, aliasOpt("g"), displayerType(&displayers.Sandbox{}))
	cmdSandboxGet.Example = "The following example retrieves a sandbox, showing only its ID and state: " +
		"doctl sandbox get 01a0ef1a-d873-793d-ae6a-5dd6239be62a --format ID,State\n\n" +
		"The following example retrieves a sandbox by name: doctl sandbox get launch-7f3a"

	cmdSandboxRollback := CmdBuilder(cmd, RunSandboxRollback, "rollback <sandbox-id>",
		"Roll a sandbox back to a snapshot",
		"Restores a running or paused sandbox to one of its own COMPLETE snapshots. The sandbox keeps its ID and is running when the command returns. "+
			"Running commands end and in-flight file transfers are cancelled. A sandbox with a workspace cannot be rolled back.",
		Writer, displayerType(&displayers.Sandbox{}))
	AddStringFlag(cmdSandboxRollback, doctl.ArgSandboxRollbackSnapshot, "", "",
		"The ID of a COMPLETE snapshot taken from this sandbox", requiredOpt())
	cmdSandboxRollback.Example = "The following example rolls a sandbox back to a snapshot: " +
		"doctl sandbox rollback 01a0ef1a-d873-793d-ae6a-5dd6239be62a --snapshot-id 01a0ef1a-0000-793d-ae6a-5dd6239be62a"

	cmdSandboxFork := CmdBuilder(cmd, RunSandboxFork, "fork <sandbox-id>",
		"Start copies of a sandbox",
		"Starts 1 to 4 new sandboxes from the current state of a running or paused sandbox. Every fork starts from one snapshot, which you own: "+
			"it counts against your snapshot quota until you delete it. A fork that fails to start is shown with its error and does not stop the others.",
		Writer, displayerType(&displayers.SandboxFork{}))
	AddIntFlag(cmdSandboxFork, doctl.ArgSandboxForkCount, "", 1, "How many forks to start, 1 to 4")
	cmdSandboxFork.Example = "The following example starts two forks of a sandbox: doctl sandbox fork 01a0ef1a-d873-793d-ae6a-5dd6239be62a --count 2"

	cmdSandboxPause := CmdBuilder(cmd, RunSandboxPause, "pause <sandbox-id>",
		"Pause a sandbox",
		"Pauses a running sandbox. Resume it with `doctl sandbox resume`. An ephemeral sandbox cannot be paused.",
		Writer, displayerType(&displayers.Sandbox{}))
	cmdSandboxPause.Example = "The following example pauses a sandbox: doctl sandbox pause 01a0ef1a-d873-793d-ae6a-5dd6239be62a"

	cmdSandboxResume := CmdBuilder(cmd, RunSandboxResume, "resume <sandbox-id>",
		"Resume a paused sandbox",
		"Resumes a paused sandbox.",
		Writer, displayerType(&displayers.Sandbox{}))
	cmdSandboxResume.Example = "The following example resumes a sandbox: doctl sandbox resume 01a0ef1a-d873-793d-ae6a-5dd6239be62a"

	cmdSandboxDelete := CmdBuilder(cmd, RunSandboxDelete, "delete <sandbox-id>...",
		"Permanently delete one or more sandboxes",
		"Permanently deletes the sandboxes you name. This is irreversible.",
		Writer, aliasOpt("d", "rm"))
	AddBoolFlag(cmdSandboxDelete, doctl.ArgForce, doctl.ArgShortForce, false,
		"Delete the sandbox(es) without a confirmation prompt")
	cmdSandboxDelete.Example = "The following example deletes two sandboxes without asking: " +
		"doctl sandbox delete 01a0ef1a-d873-793d-ae6a-5dd6239be62a 01a0ef1b-0000-7000-8000-000000000001 --force"

	addSandboxMetricsCmd(cmd)
	addSandboxCommandCmds(cmd)
	addSandboxTemplateCmds(cmd)
	addSandboxSnapshotCmds(cmd)
	addSandboxWorkspaceCmds(cmd)
	addSandboxIngressCmds(cmd)
	addSandboxFilesCmds(cmd)

	return cmd
}

// RunSandboxCreate creates a sandbox.
func RunSandboxCreate(c *CmdConfig) error {
	if len(c.Args) != 0 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	template, err := c.Doit.GetString(c.NS, doctl.ArgSandboxTemplate)
	if err != nil {
		return err
	}
	if strings.TrimSpace(template) == "" {
		return errors.New("--template must not be empty")
	}
	size, err := c.Doit.GetString(c.NS, doctl.ArgSizeSlug)
	if err != nil {
		return err
	}
	if strings.TrimSpace(size) == "" {
		return errors.New("--size must not be empty")
	}
	allowInternet, err := c.Doit.GetBool(c.NS, doctl.ArgSandboxAllowInternetAccess)
	if err != nil {
		return err
	}
	pairs, err := c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxEnv)
	if err != nil {
		return err
	}
	env, err := parseEnvPairs(pairs)
	if err != nil {
		return err
	}

	restore, err := c.Doit.GetString(c.NS, doctl.ArgSandboxRestoreFromSnapshot)
	if err != nil {
		return err
	}
	workspaceID, err := c.Doit.GetString(c.NS, doctl.ArgSandboxWorkspaceID)
	if err != nil {
		return err
	}
	portFlags, err := c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxIngressPort)
	if err != nil {
		return err
	}
	ingressPorts, err := parseSandboxIngressPorts(portFlags)
	if err != nil {
		return err
	}
	hosts, err := c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxAllowHost)
	if err != nil {
		return err
	}
	ips, err := c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxAllowIP)
	if err != nil {
		return err
	}
	vpc, err := c.Doit.GetString(c.NS, doctl.ArgSandboxVPCUUID)
	if err != nil {
		return err
	}
	subnet, err := c.Doit.GetString(c.NS, doctl.ArgSandboxSubnetUUID)
	if err != nil {
		return err
	}
	mountFlags, err := c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxMount)
	if err != nil {
		return err
	}
	mounts, err := parseSandboxMounts(mountFlags)
	if err != nil {
		return err
	}
	name, err := c.Doit.GetString(c.NS, doctl.ArgSandboxName)
	if err != nil {
		return err
	}
	labelFlags, err := c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxLabel)
	if err != nil {
		return err
	}
	labels, err := parseSandboxLabels(labelFlags)
	if err != nil {
		return err
	}
	ifExists, err := c.Doit.GetString(c.NS, doctl.ArgSandboxIfExists)
	if err != nil {
		return err
	}
	switch ifExists {
	case "", sandboxIfExistsError:
	case sandboxIfExistsGet:
		if name == "" {
			return errors.New("--if-exists=get needs --name")
		}
	default:
		return fmt.Errorf("invalid --if-exists %q: expected get or error", ifExists)
	}
	if workspaceID != "" && restore != "" {
		return errors.New("--workspace-id cannot be used with --restore-from-snapshot")
	}
	if workspaceID != "" && len(mounts) > 0 {
		return errors.New("--workspace-id cannot be used with --mount")
	}
	if restore != "" && len(mounts) > 0 {
		return errors.New("--mount cannot be used with --restore-from-snapshot")
	}
	if restore != "" && len(env) > 0 {
		return errors.New("--env cannot be used with --restore-from-snapshot: the snapshot keeps its environment")
	}
	var network *godo.SandboxNetwork
	if len(hosts) > 0 || len(ips) > 0 || vpc != "" || subnet != "" {
		if len(hosts) == 0 && len(ips) == 0 && vpc == "" {
			return errors.New("--subnet-uuid needs --vpc-uuid, or give at least one of --allow-host, --allow-ip or --vpc-uuid")
		}
		if subnet != "" && vpc == "" {
			return errors.New("--subnet-uuid needs --vpc-uuid")
		}
		if !allowInternet {
			return errors.New("--allow-internet-access=false cannot be combined with --allow-host, --allow-ip or --vpc-uuid")
		}
		network = &godo.SandboxNetwork{AllowHosts: hosts, AllowIPs: ips, VPCUUID: vpc, SubnetUUID: subnet}
	}

	req := &godo.SandboxCreateRequest{Template: template, SizeSlug: size, RestoreFromSnapshotID: restore, WorkspaceID: workspaceID, Mounts: mounts, Network: network, IngressPorts: ingressPorts, Name: name}
	if !allowInternet {
		// Unset means unrestricted, so only the restricted case is sent.
		req.AllowInternetAccess = &allowInternet
	}
	if len(env) > 0 {
		req.EnvVars = env
	}
	if len(labels) > 0 {
		req.Labels = labels
	}

	if ifExists == sandboxIfExistsGet {
		sb, created, err := c.Sandboxes().GetOrCreate(req)
		if err != nil {
			return err
		}
		if !created {
			notice("Sandbox %s already has the name %q, so it was returned and no sandbox was created", sb.ID, name)
		}
		return c.Display(&displayers.Sandbox{Sandboxes: do.Sandboxes{*sb}})
	}
	sb, err := c.Sandboxes().Create(req)
	if err != nil {
		if holder, ok := sandbox.IsNameConflict(err); ok {
			return fmt.Errorf("sandbox %s already has the name %q; pass --if-exists=get to use it: %w", holder, name, err)
		}
		return err
	}
	return c.Display(&displayers.Sandbox{Sandboxes: do.Sandboxes{*sb}})
}

// parseSandboxLabels turns --label KEY=VALUE values into labels. The value
// may be empty or contain '='. The API checks the rest.
func parseSandboxLabels(values []string) (map[string]string, error) {
	out := make(map[string]string, len(values))
	for _, v := range values {
		key, value, ok := strings.Cut(v, "=")
		if !ok || key == "" {
			return nil, fmt.Errorf("invalid --label value %q: expected KEY=VALUE", v)
		}
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("--label %q is given more than once", key)
		}
		out[key] = value
	}
	return out, nil
}

// RunSandboxList lists sandboxes.
func RunSandboxList(c *CmdConfig) error {
	if len(c.Args) != 0 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	flag, err := c.Doit.GetString(c.NS, doctl.ArgSandboxState)
	if err != nil {
		return err
	}
	state, err := parseSandboxState(flag)
	if err != nil {
		return err
	}
	name, err := c.Doit.GetString(c.NS, doctl.ArgSandboxName)
	if err != nil {
		return err
	}
	labelFlags, err := c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxLabel)
	if err != nil {
		return err
	}
	labels, err := parseSandboxLabels(labelFlags)
	if err != nil {
		return err
	}
	template, err := c.Doit.GetString(c.NS, doctl.ArgSandboxTemplate)
	if err != nil {
		return err
	}
	opt := &godo.SandboxListOptions{State: state, Name: name, Template: template}
	if len(labels) > 0 {
		opt.Labels = labels
	}
	list, err := c.Sandboxes().List(opt)
	if err != nil {
		return err
	}
	return c.Display(&displayers.Sandbox{Sandboxes: list})
}

// RunSandboxGet retrieves a sandbox by ID or name.
func RunSandboxGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	sb, err := c.Sandboxes().GetByNameOrID(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.Sandbox{Sandboxes: do.Sandboxes{*sb}})
}

// RunSandboxRollback rolls a sandbox back to one of its snapshots.
func RunSandboxRollback(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	snapshotID, err := c.Doit.GetString(c.NS, doctl.ArgSandboxRollbackSnapshot)
	if err != nil {
		return err
	}
	if strings.TrimSpace(snapshotID) == "" {
		return errors.New("--snapshot-id must not be empty")
	}
	sb, err := c.Sandboxes().Rollback(c.Args[0], snapshotID)
	if err != nil {
		return err
	}
	return c.Display(&displayers.Sandbox{Sandboxes: do.Sandboxes{*sb}})
}

// RunSandboxFork starts copies of a sandbox.
func RunSandboxFork(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	count, err := c.Doit.GetInt(c.NS, doctl.ArgSandboxForkCount)
	if err != nil {
		return err
	}
	if count < 1 || count > 4 {
		return errors.New("--count must be between 1 and 4")
	}
	res, err := c.Sandboxes().Fork(c.Args[0], count)
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxFork{Forks: res.Forks})
}

// parseSandboxMounts turns --mount values into mounts. Each value is
// semicolon-separated key=value pairs: doctl splits flag values on commas.
func parseSandboxMounts(values []string) ([]godo.SandboxMount, error) {
	var out []godo.SandboxMount
	for _, v := range values {
		var m godo.SandboxMount
		for _, pair := range strings.Split(v, ";") {
			key, val, hasVal := strings.Cut(strings.TrimSpace(pair), "=")
			switch key {
			case "path":
				m.Path = val
			case "bucket":
				m.Bucket = val
			case "prefix":
				m.Prefix = val
			case "endpoint":
				m.Endpoint = val
			case "access-key":
				m.AccessKey = val
			case "secret-key":
				m.SecretKey = val
			case "read-only":
				ro := true
				if hasVal {
					b, err := strconv.ParseBool(val)
					if err != nil {
						return nil, fmt.Errorf("invalid --mount read-only value %q: expected true or false", val)
					}
					ro = b
				}
				m.ReadOnly = ro
			default:
				return nil, fmt.Errorf("invalid --mount key %q: use path, bucket, endpoint, access-key, secret-key, prefix or read-only", key)
			}
		}
		for name, val := range map[string]string{"path": m.Path, "bucket": m.Bucket, "endpoint": m.Endpoint, "access-key": m.AccessKey, "secret-key": m.SecretKey} {
			if val == "" {
				return nil, fmt.Errorf("--mount needs %s", name)
			}
		}
		if !strings.HasPrefix(m.Path, "/workspace/") || strings.Contains(m.Path, "..") {
			return nil, fmt.Errorf("--mount path %q must be a plain absolute path below /workspace", m.Path)
		}
		if strings.Contains(m.Bucket, "/") {
			return nil, fmt.Errorf("--mount bucket %q must be a bucket name only", m.Bucket)
		}
		if !strings.HasPrefix(m.Endpoint, "https://") {
			return nil, fmt.Errorf("--mount endpoint %q must be an https:// URL", m.Endpoint)
		}
		out = append(out, m)
	}
	if len(out) > 8 {
		return nil, errors.New("at most 8 --mount flags")
	}
	return out, nil
}

// RunSandboxPause pauses a sandbox.
func RunSandboxPause(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	sb, err := c.Sandboxes().Pause(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.Sandbox{Sandboxes: do.Sandboxes{*sb}})
}

// RunSandboxResume resumes a sandbox.
func RunSandboxResume(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	sb, err := c.Sandboxes().Resume(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.Sandbox{Sandboxes: do.Sandboxes{*sb}})
}

// RunSandboxDelete deletes one or more sandboxes.
func RunSandboxDelete(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "sandbox", len(c.Args)); err != nil {
		return err
	}
	svc := c.Sandboxes()
	for _, id := range c.Args {
		if err := svc.Delete(id); err != nil {
			return fmt.Errorf("deleting sandbox %s: %w", id, err)
		}
	}
	return nil
}

// parseSandboxState turns the --state flag into an API state. It accepts the
// short form (running) or the API value (SANDBOX_STATE_RUNNING), in any case.
// An empty value means any state.
//
// TODO(MSANDBOX-934): the list filter may move to the short form on the wire
// (state=running). Until that is settled this sends the API enum value.
func parseSandboxState(value string) (godo.SandboxState, error) {
	v := strings.ToUpper(strings.TrimSpace(value))
	if v == "" {
		return "", nil
	}
	v = strings.TrimPrefix(v, "SANDBOX_STATE_")
	switch v {
	case "RUNNING":
		return godo.SandboxStateRunning, nil
	case "PAUSED":
		return godo.SandboxStatePaused, nil
	case "CREATING":
		return godo.SandboxStateCreating, nil
	}
	return "", fmt.Errorf("invalid --state %q: expected running, paused or creating", value)
}

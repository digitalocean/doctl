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
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

// addSandboxCommandCmds adds `exec` and the `command` group to `doctl sandbox`.
func addSandboxCommandCmds(parent *Command) {
	addSandboxExecCmd(parent)

	cmd := &Command{
		Command: &cobra.Command{
			Use:     "command",
			Aliases: []string{"commands", "cmd"},
			Short:   "Manage the commands running in a sandbox",
			Long: "The subcommands of `doctl sandbox command` run, list, attach to and stop the commands in a sandbox. " +
				"`run` starts a command, waits for it to exit in a single request and returns its output and exit code. " +
				"For interactive or long-running commands, use `doctl sandbox exec`.",
		},
	}
	parent.AddCommand(cmd)

	cmdRun := CmdBuilder(cmd, RunSandboxCommandRun, "run <sandbox-id> -- <cmd> [args...]",
		"Run a command and wait for its output",
		"Runs a command in a sandbox, waits for it to exit in a single request, then prints its standard output to standard output and its standard error to standard error. "+
			"Exits with a non-zero status when the command does. The output is buffered, so it appears when the command exits; the API may truncate very large output. "+
			"The command is an executable, not a shell string: use `-- bash -lc \"...\"` for a shell. "+
			"This needs a sandbox image that supports waiting; otherwise use `doctl sandbox exec`.",
		Writer, aliasOpt("r"))
	AddStringFlag(cmdRun, doctl.ArgSandboxCwd, "", "", "The working directory of the command")
	AddStringArrayFlag(cmdRun, doctl.ArgSandboxEnv, "", nil,
		"An environment variable for the command, as KEY=VALUE. Repeat the flag for more than one")
	AddIntFlag(cmdRun, doctl.ArgSandboxTimeout, "", 0,
		"Kill the command after this many seconds, from 1 to 900. Zero uses the API default of 60 seconds")
	cmdRun.Example = "The following example runs ls in /workspace: doctl sandbox command run 01a0ef1a-d873-793d-ae6a-5dd6239be62a --cwd /workspace -- ls -la"

	cmdList := CmdBuilder(cmd, RunSandboxCommandList, "list <sandbox-id>",
		"List the commands running in a sandbox",
		"Lists the commands that are running in a sandbox: their process ID, executable and working directory.",
		Writer, aliasOpt("ls"), displayerType(&displayers.SandboxCommand{}))
	cmdList.Example = "The following example lists the running commands: doctl sandbox command list 01a0ef1a-d873-793d-ae6a-5dd6239be62a"

	cmdAttach := CmdBuilder(cmd, RunSandboxCommandAttach, "attach <sandbox-id> <pid>",
		"Stream the output of a running command",
		"Attaches to a running command and streams its output until it exits. Exits with a non-zero status when the command does.",
		Writer)
	cmdAttach.Example = "The following example attaches to process 42: doctl sandbox command attach 01a0ef1a-d873-793d-ae6a-5dd6239be62a 42"

	cmdKill := CmdBuilder(cmd, RunSandboxCommandKill, "kill <sandbox-id> <pid>",
		"Stop a running command",
		"Sends a signal to a running command. The default is `term` (SIGTERM); use `--signal kill` for SIGKILL.",
		Writer)
	AddStringFlag(cmdKill, doctl.ArgSandboxSignal, "", "term", "The signal to send: term or kill")
	cmdKill.Example = "The following example force-stops process 42: doctl sandbox command kill 01a0ef1a-d873-793d-ae6a-5dd6239be62a 42 --signal kill"
}

// RunSandboxCommandList lists the commands running in a sandbox.
func RunSandboxCommandList(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	list, err := c.Sandboxes().ListCommands(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxCommand{Commands: list})
}

// RunSandboxCommandAttach streams the output of a running command.
func RunSandboxCommandAttach(c *CmdConfig) error {
	id, pid, err := sandboxAndPID(c)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	code, err := streamSandboxCommand(ctx, c.Sandboxes(), id, pid, c.Out, os.Stderr)
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("detached; the command is still running")
		}
		return err
	}
	if code != 0 {
		return fmt.Errorf("command exited with code %d", code)
	}
	return nil
}

// RunSandboxCommandKill signals a running command.
func RunSandboxCommandKill(c *CmdConfig) error {
	id, pid, err := sandboxAndPID(c)
	if err != nil {
		return err
	}
	flag, err := c.Doit.GetString(c.NS, doctl.ArgSandboxSignal)
	if err != nil {
		return err
	}
	sig, err := parseSandboxSignal(flag)
	if err != nil {
		return err
	}
	return c.Sandboxes().SignalCommand(id, pid, sig)
}

func sandboxAndPID(c *CmdConfig) (string, int64, error) {
	if len(c.Args) < 2 {
		return "", 0, doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 2 {
		return "", 0, doctl.NewTooManyArgsErr(c.NS)
	}
	pid, err := strconv.ParseInt(c.Args[1], 10, 64)
	if err != nil || pid < 0 {
		return "", 0, fmt.Errorf("invalid process ID %q: expected a number", c.Args[1])
	}
	return c.Args[0], pid, nil
}

// parseSandboxSignal turns the --signal flag into an API signal. It accepts
// term or kill, optionally prefixed with SIG, in any case. Empty means term.
func parseSandboxSignal(value string) (godo.SandboxCommandSignal, error) {
	v := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(value)), "SIG")
	switch v {
	case "", "TERM":
		return godo.SandboxCommandSignalTerm, nil
	case "KILL":
		return godo.SandboxCommandSignalKill, nil
	}
	return "", fmt.Errorf("invalid --signal %q: expected term or kill", value)
}

// streamSandboxCommand copies a command's output to stdout and stderr until it
// exits, and returns its exit code. A stream that ends without an exit event is
// an error: the outcome is unknown.
func streamSandboxCommand(ctx context.Context, svc do.SandboxesService, id string, pid int64, stdout, stderr io.Writer) (int32, error) {
	stream, err := svc.StreamCommand(ctx, id, pid)
	if err != nil {
		var apiErr *godo.ErrorResponse
		if errors.As(err, &apiErr) && apiErr.Response != nil && apiErr.Response.StatusCode == 404 {
			return 0, fmt.Errorf("command %d not found or already exited: output can only be read while it runs: %w", pid, err)
		}
		return 0, err
	}
	defer stream.Close()

	for {
		ev, err := stream.Next()
		if err == io.EOF {
			return 0, fmt.Errorf("the stream for command %d ended before the command exited; its outcome is unknown", pid)
		}
		if err != nil {
			return 0, err
		}
		switch {
		case len(ev.Stdout) > 0:
			if _, err := stdout.Write(ev.Stdout); err != nil {
				return 0, err
			}
		case len(ev.Stderr) > 0:
			if _, err := stderr.Write(ev.Stderr); err != nil {
				return 0, err
			}
		case ev.Exit != nil:
			if ev.Exit.Error != "" {
				fmt.Fprintf(stderr, "error: %s\n", ev.Exit.Error)
			}
			return ev.Exit.ExitCode, nil
		}
	}
}

// sandboxWaitUnsupportedText is part of the 400 the API returns when a sandbox
// cannot serve wait=true.
const sandboxWaitUnsupportedText = "wait=true is unavailable for this sandbox"

// RunSandboxCommandRun starts a command with wait=true, prints its output and
// returns an error carrying its exit code when it is non-zero.
func RunSandboxCommandRun(c *CmdConfig) error {
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	cwd, err := c.Doit.GetString(c.NS, doctl.ArgSandboxCwd)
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
	timeout, err := c.Doit.GetInt(c.NS, doctl.ArgSandboxTimeout)
	if err != nil {
		return err
	}
	if timeout < 0 || timeout > godo.SandboxCommandWaitMaxTimeoutSeconds {
		return fmt.Errorf("invalid --timeout %d: expected 0 to %d seconds (0 uses the API default of %d)",
			timeout, godo.SandboxCommandWaitMaxTimeoutSeconds, godo.SandboxCommandWaitDefaultTimeoutSeconds)
	}

	req := &godo.SandboxCommandStartRequest{
		Cmd:            c.Args[1],
		Args:           c.Args[2:],
		Cwd:            cwd,
		TimeoutSeconds: int64(timeout),
	}
	if len(env) > 0 {
		req.EnvVars = env
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	res, err := c.Sandboxes().StartCommandWait(ctx, c.Args[0], req)
	if err != nil {
		if strings.Contains(err.Error(), sandboxWaitUnsupportedText) {
			return errors.New("this sandbox does not support wait=true yet; use `doctl sandbox exec` instead")
		}
		return err
	}
	return writeSandboxCommandResult(res, c.Out, os.Stderr)
}

func writeSandboxCommandResult(res *godo.SandboxCommandResult, stdout, stderr io.Writer) error {
	if _, err := stdout.Write(res.Stdout); err != nil {
		return err
	}
	if _, err := stderr.Write(res.Stderr); err != nil {
		return err
	}
	if res.TimedOut {
		fmt.Fprintln(stderr, "note: the command timed out and was killed")
	}
	if res.StdoutTruncated {
		fmt.Fprintln(stderr, "note: standard output was truncated")
	}
	if res.StderrTruncated {
		fmt.Fprintln(stderr, "note: standard error was truncated")
	}
	if res.ExitCode != 0 {
		return fmt.Errorf("command exited with code %d", res.ExitCode)
	}
	return nil
}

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

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/spf13/cobra"
)

// addSandboxExecsCmds adds `execs` to `doctl sandbox` for background and
// keep-alive exec management.
func addSandboxExecsCmds(parent *Command) {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "execs",
			Aliases: []string{"exec-session", "exec-sessions"},
			Short:   "Manage background and keep-alive sandbox execs",
			Long: "The subcommands of `doctl sandbox execs` list, get, attach to and kill " +
				"background execs (started with `doctl sandbox exec --background`) and " +
				"keep-alive PTY execs. Prefer these over `doctl sandbox command`, which is deprecated.",
		},
	}
	parent.AddCommand(cmd)

	cmdList := CmdBuilder(cmd, RunSandboxExecsList, "list <sandbox-id>",
		"List background and keep-alive execs",
		"Lists background execs (running, or exited within the last 5 minutes) and running keep-alive PTY execs.",
		Writer, aliasOpt("ls"), displayerType(&displayers.SandboxExecSession{}))
	cmdList.Example = "The following example lists execs: doctl sandbox execs list 01a0ef1a-d873-793d-ae6a-5dd6239be62a"

	cmdGet := CmdBuilder(cmd, RunSandboxExecsGet, "get <sandbox-id> <exec-id>",
		"Get a background or keep-alive exec",
		"Shows the state of one exec, including its exit code once it has exited.",
		Writer, displayerType(&displayers.SandboxExecSession{}))
	cmdGet.Example = "The following example gets an exec: doctl sandbox execs get 01a0ef1a-d873-793d-ae6a-5dd6239be62a 01a0ef1a-d873-793d-ae6a-5dd6239be62a"

	cmdAttach := CmdBuilder(cmd, RunSandboxExecsAttach, "attach <sandbox-id> <exec-id>",
		"Attach to a background or keep-alive exec",
		"Streams the output of an exec. For a background exec, retained output is replayed first. Exits with a non-zero status when the command does.",
		Writer)
	cmdAttach.Example = "The following example attaches to an exec: doctl sandbox execs attach 01a0ef1a-d873-793d-ae6a-5dd6239be62a 01a0ef1a-d873-793d-ae6a-5dd6239be62a"

	cmdKill := CmdBuilder(cmd, RunSandboxExecsKill, "kill <sandbox-id> <exec-id>",
		"Kill a background or keep-alive exec",
		"Sends SIGKILL to the exec and frees its slot.",
		Writer)
	cmdKill.Example = "The following example kills an exec: doctl sandbox execs kill 01a0ef1a-d873-793d-ae6a-5dd6239be62a 01a0ef1a-d873-793d-ae6a-5dd6239be62a"
}

// RunSandboxExecsList lists background and keep-alive execs.
func RunSandboxExecsList(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	list, err := c.Sandboxes().ListExecs(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxExecSession{Execs: list})
}

// RunSandboxExecsGet returns one exec by ID.
func RunSandboxExecsGet(c *CmdConfig) error {
	id, execID, err := sandboxAndExecID(c)
	if err != nil {
		return err
	}
	got, err := c.Sandboxes().GetExec(id, execID)
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxExecSession{Execs: do.SandboxExecSessions{*got}})
}

// RunSandboxExecsAttach streams an exec's output.
func RunSandboxExecsAttach(c *CmdConfig) error {
	id, execID, err := sandboxAndExecID(c)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	code, err := streamSandboxExec(ctx, c.Sandboxes(), id, execID, c.Out, os.Stderr)
	if err != nil {
		if ctx.Err() != nil {
			return errors.New("detached; the exec may still be running")
		}
		return err
	}
	if code != 0 {
		return &ExitCodeError{Code: int(code)}
	}
	return nil
}

// RunSandboxExecsKill kills an exec.
func RunSandboxExecsKill(c *CmdConfig) error {
	id, execID, err := sandboxAndExecID(c)
	if err != nil {
		return err
	}
	return c.Sandboxes().KillExec(id, execID)
}

func sandboxAndExecID(c *CmdConfig) (string, string, error) {
	if len(c.Args) < 2 {
		return "", "", doctl.NewMissingArgsErr(c.NS)
	}
	return c.Args[0], c.Args[1], nil
}

func streamSandboxExec(ctx context.Context, svc do.SandboxesService, sandboxID, execID string, stdout, stderr io.Writer) (int32, error) {
	stream, err := svc.StreamExec(ctx, sandboxID, execID)
	if err != nil {
		return 0, err
	}
	defer stream.Close()

	for {
		ev, err := stream.Next()
		if err == io.EOF {
			return 0, errors.New("the exec stream ended before the command exited; its outcome is unknown")
		}
		if err != nil {
			return 0, err
		}
		switch {
		case ev.Truncated != nil:
			fmt.Fprintf(stderr, "warning: dropped %d bytes of retained output before this attach\n", ev.Truncated.DroppedBytes)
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

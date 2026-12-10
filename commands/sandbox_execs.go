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

// addSandboxExecsCmd adds the `execs` group to `doctl sandbox`.
func addSandboxExecsCmd(parent *Command) {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "execs",
			Aliases: []string{"exec-sessions"},
			Short:   "Manage keep-alive PTY exec sessions in a sandbox",
			Long: "The subcommands of `doctl sandbox execs` list, attach to and stop PTY exec sessions " +
				"started with `doctl sandbox exec --tty --keep-alive`. Closing doctl or pressing Ctrl-C while attached " +
				"detaches without ending the session; use `attach` to reconnect or `kill` to end it.",
		},
	}
	parent.AddCommand(cmd)

	cmdList := CmdBuilder(cmd, RunSandboxExecList, "list <sandbox-id>",
		"List keep-alive PTY exec sessions in a sandbox",
		"Lists the exec sessions in a sandbox, including detached keep-alive PTYs: their exec ID, start time, command and working directory.",
		Writer, aliasOpt("ls"), displayerType(&displayers.SandboxExec{}))
	cmdList.Example = "The following example lists exec sessions: doctl sandbox execs list 01a0ef1a-d873-793d-ae6a-5dd6239be62a"

	cmdAttach := CmdBuilder(cmd, RunSandboxExecAttach, "attach <sandbox-id> <exec-id>",
		"Attach to a keep-alive PTY exec session",
		"Attaches to an exec session on a pseudo-terminal: your keystrokes are forwarded in raw mode and the "+
			"terminal size follows your window. Press Ctrl-C to detach without ending the session.",
		Writer)
	cmdAttach.Example = "The following example attaches to an exec session: doctl sandbox execs attach 01a0ef1a-d873-793d-ae6a-5dd6239be62a ex-1"

	cmdKill := CmdBuilder(cmd, RunSandboxExecKill, "kill <sandbox-id> <exec-id>",
		"End a keep-alive PTY exec session",
		"Ends an exec session and its PTY. Use this on detached sessions you no longer need.",
		Writer)
	cmdKill.Example = "The following example ends an exec session: doctl sandbox execs kill 01a0ef1a-d873-793d-ae6a-5dd6239be62a ex-1"
}

// RunSandboxExecList lists exec sessions in a sandbox.
func RunSandboxExecList(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	list, err := c.Sandboxes().ListExecs(c.Args[0])
	if err != nil {
		return err
	}
	return c.Display(&displayers.SandboxExec{Sessions: list})
}

// RunSandboxExecAttach streams a keep-alive PTY exec session.
func RunSandboxExecAttach(c *CmdConfig) error {
	id, execID, err := sandboxAndExecID(c)
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	env := defaultExecEnv(c.Out)
	if !env.isTerminal() {
		return errors.New("attach needs a terminal on stdin")
	}
	opts := sandboxExecStreamOpts{tty: true, stdin: true, detachOnInterrupt: true}

	stream, err := c.Sandboxes().AttachExec(ctx, id, execID)
	if err != nil {
		return err
	}
	defer stream.Close()

	return streamSandboxExec(ctx, c.Sandboxes(), id, opts, env, stream)
}

// RunSandboxExecKill ends a keep-alive exec session.
func RunSandboxExecKill(c *CmdConfig) error {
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
	if len(c.Args) > 2 {
		return "", "", doctl.NewTooManyArgsErr(c.NS)
	}
	if c.Args[1] == "" {
		return "", "", fmt.Errorf("invalid exec ID %q: expected a non-empty string", c.Args[1])
	}
	return c.Args[0], c.Args[1], nil
}

// sandboxExecStreamOpts controls how an exec event stream is forwarded locally.
type sandboxExecStreamOpts struct {
	tty               bool
	stdin             bool
	keepAlive         bool
	detachOnInterrupt bool
}

func streamSandboxExec(ctx context.Context, svc do.SandboxesService, sandboxID string, opts sandboxExecStreamOpts, env *execEnv, stream do.SandboxExecStream) error {
	forward := opts.stdin || opts.tty

	fwdCtx, cancelFwd := context.WithCancel(ctx)
	defer cancelFwd()
	var cleanup []func()
	defer func() {
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}()
	started := false
	var execID string

	for {
		ev, err := stream.Next()
		if err == io.EOF {
			if opts.detachOnInterrupt && ctx.Err() != nil && execID != "" {
				return errExecDetached(execID)
			}
			return errors.New("the exec stream ended before the command exited; its outcome is unknown")
		}
		if err != nil {
			if ctx.Err() != nil {
				if opts.keepAlive && execID != "" {
					return errExecDetached(execID)
				}
				if opts.detachOnInterrupt {
					if execID != "" {
						return errExecDetached(execID)
					}
					return errExecStillRunning
				}
				return errInterrupted
			}
			return execTimeoutExit(env, err)
		}
		switch {
		case ev.Started != nil:
			execID = ev.Started.ExecID
			if !forward || started {
				continue
			}
			started = true
			if opts.tty {
				restore, err := env.makeRaw()
				if err != nil {
					return fmt.Errorf("could not put the terminal in raw mode: %w", err)
				}
				cleanup = append(cleanup, restore)
				stopWatch := env.watchResize(func() {
					if rows, cols, ok := env.size(); ok {
						_ = svc.ResizeExec(fwdCtx, sandboxID, execID, int64(rows), int64(cols))
					}
				})
				cleanup = append(cleanup, stopWatch)
			}
			go forwardExecStdin(fwdCtx, svc, sandboxID, execID, env.stdin, env.stderr)
		case len(ev.Stdout) > 0:
			if _, err := env.stdout.Write(ev.Stdout); err != nil {
				return err
			}
		case len(ev.Stderr) > 0:
			if _, err := env.stderr.Write(ev.Stderr); err != nil {
				return err
			}
		case ev.Exit != nil:
			if ev.Exit.Error != "" {
				fmt.Fprintf(env.stderr, "error: %s\n", ev.Exit.Error)
			}
			if ev.Exit.ExitCode != 0 {
				return &ExitCodeError{Code: int(ev.Exit.ExitCode)}
			}
			return nil
		}
	}
}

var errExecStillRunning = errors.New("detached; the exec is still running")

func errExecDetached(execID string) error {
	return fmt.Errorf("detached; exec %s is still running", execID)
}
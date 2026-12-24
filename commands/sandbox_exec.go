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
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"golang.org/x/term"
)

// addSandboxExecCmd adds `exec` to `doctl sandbox`.
func addSandboxExecCmd(parent *Command) {
	cmdExec := CmdBuilder(parent, RunSandboxExec, "exec <sandbox-id> [--] <command> [args...]",
		"Run a command in a sandbox",
		"Runs an executable in a sandbox, streams its output and exits with a non-zero status when the command does. "+
			"The command is an executable and its arguments, not a shell string: use `-- bash -lc '...'` for a shell. "+
			"The output streams on the same request that starts the command, so no output is lost and fast commands such as `echo` are safe. "+
			"Use `--stdin` to send this terminal's standard input to the command. "+
			"Use `--tty` for an interactive session on a pseudo-terminal sized to your terminal: your keystrokes are forwarded in raw mode, "+
			"the terminal size follows your window, and the command is optional (the sandbox's default shell starts). "+
			"Output of a `--tty` command is merged on one stream. "+
			"Without `--tty`, Ctrl-C stops doctl only: the command may keep running (see `doctl sandbox command list`).",
		Writer)
	AddStringFlag(cmdExec, doctl.ArgSandboxCwd, "", "", "The working directory of the command")
	AddStringArrayFlag(cmdExec, doctl.ArgSandboxEnv, "", nil,
		"An environment variable for the command, in `KEY=VALUE` form. Repeatable")
	AddIntFlag(cmdExec, doctl.ArgSandboxTimeout, "", 0, "Kill the command after this many seconds. Zero means no timeout")
	AddBoolFlag(cmdExec, doctl.ArgSandboxStdin, "", false, "Send this terminal's standard input to the command")
	AddBoolFlag(cmdExec, doctl.ArgSandboxTTY, "", false, "Run the command on a pseudo-terminal and forward this terminal in raw mode. Implies --stdin")
	AddBoolFlag(cmdExec, doctl.ArgSandboxBackground, "", false,
		"Leave the command running after doctl returns; print its exec ID. Cannot be combined with --tty or --stdin. Manage with `doctl sandbox execs`")
	cmdExec.Example = "The following example runs a shell command: doctl sandbox exec 01a0ef1a-d873-793d-ae6a-5dd6239be62a -- bash -lc 'echo hello'\n\n" +
		"The following example pipes a file to a command: cat data.txt | doctl sandbox exec 01a0ef1a-d873-793d-ae6a-5dd6239be62a --stdin -- wc -l\n\n" +
		"The following example opens an interactive shell: doctl sandbox exec 01a0ef1a-d873-793d-ae6a-5dd6239be62a --tty\n\n" +
		"The following example starts a background exec and prints its exec ID: doctl sandbox exec 01a0ef1a-d873-793d-ae6a-5dd6239be62a --background -- bash -lc 'make test'\n\n" +
		"Then manage it with: doctl sandbox execs list 01a0ef1a-d873-793d-ae6a-5dd6239be62a\n" +
		"doctl sandbox execs get 01a0ef1a-d873-793d-ae6a-5dd6239be62a <exec-id>\n" +
		"doctl sandbox execs attach 01a0ef1a-d873-793d-ae6a-5dd6239be62a <exec-id>\n" +
		"doctl sandbox execs kill 01a0ef1a-d873-793d-ae6a-5dd6239be62a <exec-id>"

	addSandboxExecsCmds(parent)
}

// execEnv is how RunSandboxExec reaches the local terminal. Tests replace it.
type execEnv struct {
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	// isTerminal reports whether stdin is a terminal.
	isTerminal func() bool
	// size returns the terminal size; ok is false when unknown.
	size func() (rows, cols int, ok bool)
	// makeRaw puts the terminal in raw mode and returns the restore function.
	makeRaw func() (restore func(), err error)
	// watchResize calls fn on each window size change until stop is called.
	watchResize func(fn func()) (stop func())
}

func defaultExecEnv(stdout io.Writer) *execEnv {
	fd := int(os.Stdin.Fd())
	return &execEnv{
		stdin:      os.Stdin,
		stdout:     stdout,
		stderr:     os.Stderr,
		isTerminal: func() bool { return term.IsTerminal(fd) },
		size: func() (int, int, bool) {
			w, h, err := term.GetSize(fd)
			if err != nil || w <= 0 || h <= 0 {
				return 0, 0, false
			}
			return h, w, true
		},
		makeRaw: func() (func(), error) {
			old, err := term.MakeRaw(fd)
			if err != nil {
				return nil, err
			}
			return func() { _ = term.Restore(fd, old) }, nil
		},
		watchResize: watchWindowResize,
	}
}

// sandboxExecOptions are the flags of `sandbox exec`.
type sandboxExecOptions struct {
	argv       []string
	cwd        string
	env        map[string]string
	timeout    int
	stdin      bool
	tty        bool
	background bool
}

// RunSandboxExec runs a command and streams its output.
func RunSandboxExec(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	id := c.Args[0]
	opts := sandboxExecOptions{argv: c.Args[1:]}

	var err error
	if opts.cwd, err = c.Doit.GetString(c.NS, doctl.ArgSandboxCwd); err != nil {
		return err
	}
	pairs, err := c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxEnv)
	if err != nil {
		return err
	}
	if opts.env, err = parseEnvPairs(pairs); err != nil {
		return err
	}
	if opts.timeout, err = c.Doit.GetInt(c.NS, doctl.ArgSandboxTimeout); err != nil {
		return err
	}
	if opts.stdin, err = c.Doit.GetBool(c.NS, doctl.ArgSandboxStdin); err != nil {
		return err
	}
	if opts.tty, err = c.Doit.GetBool(c.NS, doctl.ArgSandboxTTY); err != nil {
		return err
	}
	if opts.background, err = c.Doit.GetBool(c.NS, doctl.ArgSandboxBackground); err != nil {
		return err
	}

	ctx := context.Background()
	if !opts.tty {
		// With a tty, Ctrl-C is a byte for the remote command.
		var stop context.CancelFunc
		ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
		defer stop()
	}
	return runSandboxExec(ctx, c.Sandboxes(), id, opts, defaultExecEnv(c.Out))
}

// execTimeoutExit turns the client-side exec deadline into the exit status of
// timeout(1), 124, after saying what happened. Any other error is returned as is.
func execTimeoutExit(env *execEnv, err error) error {
	var te *godo.SandboxExecTimeoutError
	if !errors.As(err, &te) {
		return err
	}
	fmt.Fprintf(env.stderr, "error: the command did not finish within --timeout %d, and the sandbox did not answer. It may still be running in the sandbox.\n", te.TimeoutSeconds)
	return &ExitCodeError{Code: 124}
}

func runSandboxExec(ctx context.Context, svc do.SandboxesService, id string, opts sandboxExecOptions, env *execEnv) error {
	if opts.timeout < 0 {
		return errors.New("--timeout must not be negative")
	}
	if len(opts.argv) == 0 && !opts.tty {
		return errors.New("a command is required: doctl sandbox exec <sandbox-id> -- <command> [args...]")
	}
	if opts.tty && !env.isTerminal() {
		return errors.New("--tty needs a terminal on stdin")
	}
	if opts.background && (opts.tty || opts.stdin) {
		return errors.New("--background cannot be combined with --tty or --stdin")
	}
	forward := !opts.background && (opts.stdin || opts.tty)

	req := &godo.SandboxExecStartRequest{
		Argv:           opts.argv,
		Workdir:        opts.cwd,
		TimeoutSeconds: int64(opts.timeout),
		KeepStdinOpen:  forward,
		Background:     opts.background,
	}
	if len(opts.env) > 0 {
		req.EnvVars = opts.env
	}
	if opts.tty {
		req.PTY = &godo.SandboxExecPTY{}
		if rows, cols, ok := env.size(); ok {
			req.PTY.Rows, req.PTY.Cols = int64(rows), int64(cols)
		}
	}

	stream, err := svc.StartExec(ctx, id, req)
	if err != nil {
		if ctx.Err() != nil {
			return errInterrupted
		}
		return execTimeoutExit(env, err)
	}
	defer stream.Close()

	if opts.background {
		return runSandboxBackgroundExec(ctx, stream, env)
	}

	fwdCtx, cancelFwd := context.WithCancel(ctx)
	defer cancelFwd()
	var cleanup []func()
	defer func() {
		for i := len(cleanup) - 1; i >= 0; i-- {
			cleanup[i]()
		}
	}()
	started := false

	for {
		ev, err := stream.Next()
		if err == io.EOF {
			return errors.New("the exec stream ended before the command exited; its outcome is unknown")
		}
		if err != nil {
			if ctx.Err() != nil {
				return errInterrupted
			}
			return execTimeoutExit(env, err)
		}
		switch {
		case ev.Started != nil:
			if !forward || started {
				continue
			}
			started = true
			execID := ev.Started.ExecID
			if opts.tty {
				restore, err := env.makeRaw()
				if err != nil {
					return fmt.Errorf("could not put the terminal in raw mode: %w", err)
				}
				cleanup = append(cleanup, restore)
				stopWatch := env.watchResize(func() {
					if rows, cols, ok := env.size(); ok {
						_ = svc.ResizeExec(fwdCtx, id, execID, int64(rows), int64(cols))
					}
				})
				cleanup = append(cleanup, stopWatch)
			}
			go forwardExecStdin(fwdCtx, svc, id, execID, env.stdin, env.stderr)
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

// runSandboxBackgroundExec reads until the started event, prints the exec ID,
// then disconnects so the process keeps running.
func runSandboxBackgroundExec(ctx context.Context, stream do.SandboxExecStream, env *execEnv) error {
	for {
		ev, err := stream.Next()
		if err == io.EOF {
			return errors.New("the exec stream ended before the process started")
		}
		if err != nil {
			if ctx.Err() != nil {
				return errInterrupted
			}
			return execTimeoutExit(env, err)
		}
		if ev.Started != nil {
			fmt.Fprintln(env.stdout, ev.Started.ExecID)
			return nil
		}
	}
}

var errInterrupted = errors.New("interrupted; the command may still be running")

// forwardExecStdin sends r to the exec's stdin in chunks, tracking the offset
// the API returns, then closes stdin.
func forwardExecStdin(ctx context.Context, svc do.SandboxesService, id, execID string, r io.Reader, stderr io.Writer) {
	buf := make([]byte, 32*1024)
	var offset int64
	for {
		n, err := r.Read(buf)
		if n > 0 {
			next, werr := svc.WriteExecStdin(ctx, id, execID, append([]byte(nil), buf[:n]...), offset, false)
			if werr != nil {
				if ctx.Err() == nil {
					fmt.Fprintf(stderr, "warning: writing to the command's stdin failed: %v\n", werr)
				}
				return
			}
			offset = next
		}
		if err != nil {
			_, _ = svc.WriteExecStdin(ctx, id, execID, nil, offset, true)
			return
		}
	}
}

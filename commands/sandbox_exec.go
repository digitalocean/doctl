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
			"Without `--tty`, Ctrl-C stops doctl only: the command may keep running (see `doctl sandbox command list`). "+
			"With `--tty --keep-alive`, Ctrl-C detaches and leaves the PTY running (see `doctl sandbox execs list`).",
		Writer)
	AddStringFlag(cmdExec, doctl.ArgSandboxCwd, "", "", "The working directory of the command")
	AddStringArrayFlag(cmdExec, doctl.ArgSandboxEnv, "", nil,
		"An environment variable for the command, in `KEY=VALUE` form. Repeatable")
	AddIntFlag(cmdExec, doctl.ArgSandboxTimeout, "", 0, "Kill the command after this many seconds. Zero means no timeout")
	AddBoolFlag(cmdExec, doctl.ArgSandboxStdin, "", false, "Send this terminal's standard input to the command")
	AddBoolFlag(cmdExec, doctl.ArgSandboxTTY, "", false, "Run the command on a pseudo-terminal and forward this terminal in raw mode. Implies --stdin")
	AddBoolFlag(cmdExec, doctl.ArgSandboxKeepAlive, "", false,
		"Keep the PTY running when doctl disconnects. Requires --tty; reattach with `doctl sandbox execs attach`")
	cmdExec.Example = "The following example runs a shell command: doctl sandbox exec 01a0ef1a-d873-793d-ae6a-5dd6239be62a -- bash -lc 'echo hello'\n\n" +
		"The following example pipes a file to a command: cat data.txt | doctl sandbox exec 01a0ef1a-d873-793d-ae6a-5dd6239be62a --stdin -- wc -l\n\n" +
		"The following example opens an interactive shell: doctl sandbox exec 01a0ef1a-d873-793d-ae6a-5dd6239be62a --tty"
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
	argv      []string
	cwd       string
	env       map[string]string
	timeout   int
	stdin     bool
	tty       bool
	keepAlive bool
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
	if opts.keepAlive, err = c.Doit.GetBool(c.NS, doctl.ArgSandboxKeepAlive); err != nil {
		return err
	}

	ctx := context.Background()
	if !opts.tty || opts.keepAlive {
		// With a tty alone, Ctrl-C is a byte for the remote command. keep-alive
		// uses Ctrl-C to detach instead.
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
	if opts.keepAlive && !opts.tty {
		return errors.New("--keep-alive requires --tty")
	}
	forward := opts.stdin || opts.tty

	req := &godo.SandboxExecStartRequest{
		Argv:           opts.argv,
		Workdir:        opts.cwd,
		TimeoutSeconds: int64(opts.timeout),
		KeepStdinOpen:  forward,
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
	if opts.keepAlive {
		req.KeepAlive = true
	}

	stream, err := svc.StartExec(ctx, id, req)
	if err != nil {
		if ctx.Err() != nil {
			return errInterrupted
		}
		return execTimeoutExit(env, err)
	}
	defer stream.Close()

	streamOpts := sandboxExecStreamOpts{
		tty:       opts.tty,
		stdin:     forward,
		keepAlive: opts.keepAlive,
	}
	return streamSandboxExec(ctx, svc, id, streamOpts, env, stream)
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

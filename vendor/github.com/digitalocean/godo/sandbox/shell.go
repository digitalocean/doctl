package sandbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"

	"golang.org/x/term"
)

// ShellOptions are the options for Sandbox.Shell and Exec.Shell. Every field is
// optional.
type ShellOptions struct {
	// Argv is the command to run. Nil or empty starts the guest's default shell.
	Argv []string
	// Cwd is the working directory.
	Cwd string
	// EnvVars are environment variables for the process.
	EnvVars map[string]string
	// TimeoutSeconds bounds the shell. Zero means the service default.
	TimeoutSeconds int64
	// Rows and Cols override the initial terminal size. Zero uses the local
	// terminal size, or 24x80 when it is unknown.
	Rows int
	Cols int
	// Term overrides the terminal type. Empty uses $TERM, or
	// xterm-256color.
	Term string
}

// Shell opens an interactive shell in the sandbox on the local terminal and
// returns the remote exit code when it ends. A non-zero code is not an error.
// Stdin must be a TTY. See Exec.Shell.
func (s *Sandbox) Shell(ctx context.Context, opts *ShellOptions) (int, error) {
	return s.Exec.Shell(ctx, opts)
}

// Shell attaches the local terminal to a PTY exec in the sandbox and blocks
// until the remote process exits or ctx ends. It puts the terminal in raw mode
// and restores it before returning. It returns the remote exit code; a
// non-zero code is not an error. Stdin must be a TTY.
//
// Shell returns as soon as the remote process exits. The goroutine reading
// os.Stdin can stay blocked in Read until the next keypress, and that key is
// then lost.
func (e *Exec) Shell(ctx context.Context, opts *ShellOptions) (int, error) {
	return e.shellWith(ctx, opts, localShellIO{})
}

// shellIO is the local side of an interactive shell. Tests inject a fake.
type shellIO interface {
	IsTerminal() bool
	MakeRaw() (restore func() error, err error)
	Size() (rows, cols int, err error)
	Stdin() io.Reader
	Stdout() io.Writer
	// NotifyResize reports local window resizes until stop is called.
	NotifyResize() (ch <-chan struct{}, stop func())
}

type localShellIO struct{}

func (localShellIO) IsTerminal() bool {
	return term.IsTerminal(int(os.Stdin.Fd()))
}

func (localShellIO) MakeRaw() (func() error, error) {
	fd := int(os.Stdin.Fd())
	state, err := term.MakeRaw(fd)
	if err != nil {
		return nil, err
	}
	return func() error { return term.Restore(fd, state) }, nil
}

func (localShellIO) Size() (int, int, error) {
	cols, rows, err := term.GetSize(int(os.Stdout.Fd()))
	return rows, cols, err
}

func (localShellIO) Stdin() io.Reader  { return os.Stdin }
func (localShellIO) Stdout() io.Writer { return os.Stdout }

func (e *Exec) shellWith(ctx context.Context, opts *ShellOptions, local shellIO) (int, error) {
	if opts == nil {
		opts = &ShellOptions{}
	}
	if !local.IsTerminal() {
		return 0, errors.New("sandbox: shell requires a local TTY (run from a terminal, not a pipe)")
	}

	rows, cols := opts.Rows, opts.Cols
	if rows == 0 || cols == 0 {
		r, c, err := local.Size()
		if err != nil || r < 1 || c < 1 {
			r, c = 24, 80
		}
		if rows == 0 {
			rows = r
		}
		if cols == 0 {
			cols = c
		}
	}
	termName := opts.Term
	if termName == "" {
		termName = os.Getenv("TERM")
	}
	if termName == "" {
		termName = "xterm-256color"
	}

	sess, err := e.Start(ctx, opts.Argv, &ExecStartOptions{
		Cwd:            opts.Cwd,
		EnvVars:        opts.EnvVars,
		TimeoutSeconds: opts.TimeoutSeconds,
		PTY:            &PTYOptions{Rows: rows, Cols: cols, Term: termName},
	})
	if err != nil {
		return 0, err
	}
	defer sess.Close()

	restore, err := local.MakeRaw()
	if err != nil {
		return 0, fmt.Errorf("sandbox: put terminal in raw mode: %w", err)
	}
	defer func() { _ = restore() }()

	return attachShell(ctx, sess, local)
}

// attachShell wires a started PTY exec to the local terminal until the process
// exits. It does not wait for the stdin reader, which can be blocked in Read.
func attachShell(ctx context.Context, sess *ExecSession, local shellIO) (int, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	resizeCh, stopResize := local.NotifyResize()
	defer stopResize()

	type outcome struct {
		code int
		err  error
	}
	exitCh := make(chan outcome, 1)
	errCh := make(chan error, 2)

	// Output: pass the guest bytes through as they are.
	go func() {
		out := local.Stdout()
		for ev, err := range sess.Events(ctx) {
			if err != nil {
				exitCh <- outcome{err: err}
				return
			}
			switch ev.Type {
			case EventStdout, EventStderr:
				_, _ = out.Write(ev.Data)
			case EventExit:
				exitCh <- outcome{code: int(ev.ExitCode)}
				return
			}
		}
		exitCh <- outcome{err: errors.New("sandbox: stopped reading the shell before it exited")}
	}()

	// Input: not waited for; it can stay blocked in Read after we return.
	go func() {
		buf := make([]byte, 32*1024)
		in := local.Stdin()
		for {
			n, err := in.Read(buf)
			if n > 0 {
				if werr := sess.WriteStdin(ctx, append([]byte(nil), buf[:n]...), false); werr != nil {
					if ctx.Err() == nil {
						errCh <- werr
					}
					return
				}
			}
			if err != nil {
				if err == io.EOF && ctx.Err() == nil {
					_ = sess.CloseStdin(ctx)
				} else if err != io.EOF && ctx.Err() == nil {
					errCh <- err
				}
				return
			}
			if ctx.Err() != nil {
				return
			}
		}
	}()

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-ctx.Done():
				return
			case <-resizeCh:
				rows, cols, err := local.Size()
				if err != nil || rows < 1 || cols < 1 {
					continue
				}
				if err := sess.Resize(ctx, rows, cols); err != nil && ctx.Err() == nil {
					errCh <- err
					return
				}
			}
		}
	}()

	var res outcome
	select {
	case res = <-exitCh:
	case err := <-errCh:
		res = outcome{err: err}
	}
	cancel()
	wg.Wait()
	return res.code, res.err
}

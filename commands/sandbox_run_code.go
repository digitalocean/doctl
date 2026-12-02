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
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
)

const sandboxCodeDone = "__DO_SBX_CODE_DONE__"

// Tiny Python worker that keeps globals across snippets. Lifetime matches the
// exec stream: disconnect drops state (MSANDBOX-775 MVP).
const sandboxCodeBootstrap = `
import sys, traceback
G = {}
DONE = "` + sandboxCodeDone + `"
while True:
    header = sys.stdin.readline()
    if not header:
        break
    header = header.strip()
    if not header:
        continue
    try:
        n = int(header)
    except ValueError:
        sys.stderr.write("invalid length header\n")
        sys.stderr.flush()
        sys.stdout.write(DONE + "\n")
        sys.stdout.flush()
        continue
    code = sys.stdin.read(n)
    try:
        exec(compile(code, "<sandbox>", "exec"), G, G)
    except SystemExit:
        raise
    except BaseException:
        traceback.print_exc(file=sys.stderr)
        sys.stderr.flush()
    sys.stdout.write(DONE + "\n")
    sys.stdout.flush()
`

// addSandboxRunCodeCmd adds `run-code` to `doctl sandbox`.
func addSandboxRunCodeCmd(parent *Command) {
	cmdRunCode := CmdBuilder(parent, RunSandboxRunCode, "run-code <sandbox-id>",
		"Run Python snippets with persistent interpreter state",
		"Starts one keep-alive Python interpreter in the sandbox and runs each `--code` snippet in order. "+
			"Globals persist across `--code` values for this invocation. State is dropped when the command exits "+
			"(disconnect closes the exec stream). This is an MVP; a durable reconnectable code session is a follow-up.",
		Writer)
	AddStringArrayFlag(cmdRunCode, doctl.ArgSandboxCode, "", nil,
		"Python snippet to run (repeatable; state persists across values for this invocation)", requiredOpt())
	cmdRunCode.Example = "The following example runs two snippets that share state: " +
		`doctl sandbox run-code 01a0ef1a-d873-793d-ae6a-5dd6239be62a --code "x = 5" --code "print(x * 2)"`
}

func getSandboxCodeSnippets(c *CmdConfig) ([]string, error) {
	if cfg, ok := c.Doit.(stringArrayConfig); ok {
		return cfg.GetStringArray(c.NS, doctl.ArgSandboxCode)
	}
	return c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxCode)
}

// RunSandboxRunCode runs one or more Python snippets with shared interpreter state.
func RunSandboxRunCode(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 1 {
		return doctl.NewTooManyArgsErr(c.NS)
	}

	snippets, err := getSandboxCodeSnippets(c)
	if err != nil {
		return err
	}
	var cleaned []string
	for _, s := range snippets {
		if strings.TrimSpace(s) == "" {
			return fmt.Errorf("sandbox run-code: --code must not be empty")
		}
		cleaned = append(cleaned, s)
	}
	if len(cleaned) == 0 {
		return fmt.Errorf("sandbox run-code: at least one --code is required")
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()

	return runSandboxCode(ctx, c.Sandboxes(), c.Args[0], cleaned, c.Out, os.Stderr)
}

type sandboxCodeChunk struct {
	kind   string // started|stdout|stderr|exit|err
	text   string
	err    error
}

func runSandboxCode(ctx context.Context, svc do.SandboxesService, sandboxID string, snippets []string, out, errOut io.Writer) error {
	req := &godo.SandboxExecStartRequest{
		Argv:          []string{"python3", "-u", "-c", sandboxCodeBootstrap},
		KeepStdinOpen: true,
	}
	stream, err := svc.StartExec(ctx, sandboxID, req)
	if err != nil {
		if ctx.Err() != nil {
			return errInterrupted
		}
		return err
	}
	defer stream.Close()

	ch := make(chan sandboxCodeChunk, 32)
	var execID string
	var offset int64

	go func() {
		defer close(ch)
		for {
			ev, err := stream.Next()
			if err == io.EOF {
				ch <- sandboxCodeChunk{kind: "exit"}
				return
			}
			if err != nil {
				if ctx.Err() != nil {
					ch <- sandboxCodeChunk{kind: "exit"}
					return
				}
				ch <- sandboxCodeChunk{kind: "err", err: err}
				return
			}
			switch {
			case ev.Started != nil:
				execID = ev.Started.ExecID
				ch <- sandboxCodeChunk{kind: "started"}
			case len(ev.Stdout) > 0:
				ch <- sandboxCodeChunk{kind: "stdout", text: string(ev.Stdout)}
			case len(ev.Stderr) > 0:
				ch <- sandboxCodeChunk{kind: "stderr", text: string(ev.Stderr)}
			case ev.Exit != nil:
				ch <- sandboxCodeChunk{kind: "exit"}
				return
			}
		}
	}()

waitStarted:
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case c, ok := <-ch:
			if !ok {
				return fmt.Errorf("sandbox exec stream ended before start")
			}
			switch c.kind {
			case "started":
				break waitStarted
			case "err":
				return c.err
			case "exit":
				return fmt.Errorf("sandbox exec exited before start")
			}
		}
	}

	writeStdin := func(data []byte, eof bool) error {
		next, err := svc.WriteExecStdin(ctx, sandboxID, execID, data, offset, eof)
		if err != nil {
			return err
		}
		offset = next
		return nil
	}

	for _, code := range snippets {
		payload := fmt.Sprintf("%d\n%s", len(code), code)
		if err := writeStdin([]byte(payload), false); err != nil {
			return err
		}

		var stdout strings.Builder
		var stderr strings.Builder
		done := false
		for !done {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case c, ok := <-ch:
				if !ok {
					return fmt.Errorf("sandbox code interpreter stream ended")
				}
				switch c.kind {
				case "err":
					return c.err
				case "exit":
					return fmt.Errorf("sandbox code interpreter process exited")
				case "stdout":
					stdout.WriteString(c.text)
					if strings.Contains(stdout.String(), sandboxCodeDone) {
						outText := strings.SplitN(stdout.String(), sandboxCodeDone, 2)[0]
						if _, err := io.WriteString(out, outText); err != nil {
							return err
						}
						if stderr.Len() > 0 {
							if _, err := fmt.Fprint(errOut, stderr.String()); err != nil {
								return err
							}
						}
						done = true
					}
				case "stderr":
					stderr.WriteString(c.text)
				}
			}
		}
	}

	_ = writeStdin(nil, true)
	return nil
}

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
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
)

// execStderr is where a guest command's stderr is mirrored. c.Out only covers
// stdout, and the two streams must stay separate for redirection to behave; a
// var so tests can capture it.
var execStderr io.Writer = os.Stderr

// execExit ends doctl with the guest command's status. Exiting here rather than
// returning an error is deliberate: doctl's shared checkErr can only ever exit
// 1, and teaching it a second status would change behaviour for every other
// command. A var so tests can observe the code instead of ending the test
// binary.
var execExit = os.Exit

// RunAgentsExec runs one command in the session's sandbox and reproduces its
// result locally: guest stdout and stderr are passed through unchanged and the
// guest's exit code becomes doctl's, so the command composes in a pipeline or an
// `&&` chain.
//
// It runs on the sandbox exec API, so --env sets variables for the command and
// --stdin sends this terminal's standard input to it. Default (text) output
// streams as the guest produces it. `-o json` collects the whole run and prints
// one document, so scripts that parse it stay stable.
func RunAgentsExec(c *CmdConfig) error {
	// args[0] is the session; everything after it is the guest command. Callers
	// separate the two with `--`, without which cobra would try to parse the
	// guest command's own flags (`ls -la`) as doctl flags.
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	argv := c.Args[1:]

	// Resolution above is a plain GET and keeps the shared retrying client; the
	// exec itself must not.
	if err := disableRetriesForExec(c); err != nil {
		return err
	}

	opts := sandboxExecOptions{argv: argv}
	if opts.cwd, err = c.Doit.GetString(c.NS, doctl.ArgAgentExecWorkdir); err != nil {
		return err
	}
	if opts.cwd == "" {
		// The sandbox exec route starts in /; the command runs in the workspace.
		opts.cwd = agentWorkspaceRoot
	}
	if opts.timeout, err = c.Doit.GetInt(c.NS, doctl.ArgAgentExecTimeout); err != nil {
		return err
	}
	pairs, err := c.Doit.GetStringSlice(c.NS, doctl.ArgSandboxEnv)
	if err != nil {
		return err
	}
	if opts.env, err = parseEnvPairs(pairs); err != nil {
		return err
	}
	if opts.stdin, err = c.Doit.GetBool(c.NS, doctl.ArgSandboxStdin); err != nil {
		return err
	}

	// SIGTERM alongside SIGINT so Ctrl-C or a plain `kill` stops the wait
	// instead of hanging until the server's own timeout. Giving up locally does
	// NOT stop the guest process.
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	// Structured output needs the full document, so collect the run.
	if agentStructuredOutput(c) {
		resp, err := collectSandboxExec(ctx, c.Sandboxes(), sessionID, opts)
		if err != nil {
			return err
		}
		if err := c.Display(&displayers.HostedAgentSandboxExec{
			Execs:  []*godo.HostedAgentSandboxExecResponse{resp},
			Single: true,
		}); err != nil {
			return err
		}
		return exitWithGuestStatus(resp.ExitCode)
	}

	env := defaultExecEnv(c.Out)
	env.stderr = execStderr
	err = runSandboxExec(ctx, c.Sandboxes(), sessionID, opts, env)
	var exitErr *ExitCodeError
	if errors.As(err, &exitErr) {
		return exitWithGuestStatus(exitErr.Code)
	}
	return err
}

// collectSandboxExec runs a command to the end and returns its output and exit
// status.
func collectSandboxExec(ctx context.Context, svc do.SandboxesService, id string, opts sandboxExecOptions) (*godo.HostedAgentSandboxExecResponse, error) {
	var stdout, stderr bytes.Buffer
	env := defaultExecEnv(&stdout)
	env.stderr = &stderr
	err := runSandboxExec(ctx, svc, id, opts, env)
	resp := &godo.HostedAgentSandboxExecResponse{}
	var exitErr *ExitCodeError
	if errors.As(err, &exitErr) {
		resp.ExitCode = exitErr.Code
		err = nil
	}
	if err != nil {
		return nil, err
	}
	resp.Stdout, resp.Stderr = stdout.String(), stderr.String()
	return resp, nil
}

// disableRetriesForExec swaps in a client that does not retry, following the
// same pattern as `doctl account ratelimit`.
//
// doctl retries 429s and 5xx up to --http-retry-max (5 by default). That is
// right for the idempotent calls it was written for and wrong for exec: a retry
// runs the guest command a second time, so a `make install` answered with a 5xx
// would be replayed up to six times. Losing the retry costs little here, since
// the caller sees the failure and can re-run deliberately.
func disableRetriesForExec(c *CmdConfig) error {
	if RetryMax <= 0 {
		return nil
	}
	// The rebuilt client must keep the host the command was already using, or a
	// regional session's exec would go to the default host and 404.
	// hostedAgentsHostOpts falls back to the --region host when no session
	// location host was adopted.
	hostOpts, err := hostedAgentsHostOpts(c)
	if err != nil {
		return err
	}
	godoClient, err := c.Doit.GetGodoClient(Trace, false, c.getContextAccessToken(), hostOpts...)
	if err != nil {
		return fmt.Errorf("unable to initialize DigitalOcean API client: %s", err)
	}
	c.HostedAgents = func() do.HostedAgentsService { return do.NewHostedAgentsService(godoClient) }
	c.Sandboxes = func() do.SandboxesService { return do.NewSandboxesService(godoClient) }
	return nil
}

// exitWithGuestStatus reproduces the guest's exit code as doctl's own, so the
// command composes in `&&` chains and `if` tests. A command that ran and failed
// is not a doctl error, so nothing is printed on top of the output the guest
// already produced.
//
// The guest's stdout and stderr have been written to file descriptors by this
// point, so os.Exit cannot truncate them.
func exitWithGuestStatus(code int) error {
	if code == 0 {
		return nil
	}
	execExit(code)
	// Unreachable in a real run — os.Exit does not return. Under test the stub
	// does, and the sentinel keeps the runner honest about having failed
	// without printing a second error on top of the guest's.
	return ErrExitSilently
}

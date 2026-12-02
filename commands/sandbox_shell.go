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

	"github.com/digitalocean/doctl"
)

// addSandboxShellCmd adds `shell` to `doctl sandbox`.
func addSandboxShellCmd(parent *Command) {
	cmdShell := CmdBuilder(parent, RunSandboxShell, "shell <sandbox-id>",
		"Open an interactive shell in a sandbox",
		"Opens the sandbox's default shell on a pseudo-terminal sized to your terminal. "+
			"Your keystrokes are forwarded in raw mode and the size follows your window. "+
			"It needs a real terminal on stdin (run it from a terminal, not a pipe). "+
			"When the shell exits, doctl exits with the same status. "+
			"This is the same as `doctl sandbox exec <sandbox-id> --tty`.",
		Writer)
	AddStringFlag(cmdShell, doctl.ArgSandboxCwd, "", "", "The working directory of the shell")
	AddStringArrayFlag(cmdShell, doctl.ArgSandboxEnv, "", nil,
		"An environment variable for the shell, in `KEY=VALUE` form. Repeatable")
	cmdShell.Example = "The following example opens a shell in a sandbox: doctl sandbox shell 01a0ef1a-d873-793d-ae6a-5dd6239be62a\n\n" +
		"The following example starts the shell in /workspace with a variable set: " +
		"doctl sandbox shell 01a0ef1a-d873-793d-ae6a-5dd6239be62a --cwd /workspace --env DEBUG=1"
}

// RunSandboxShell opens an interactive shell in a sandbox.
func RunSandboxShell(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return fmt.Errorf("%w: the <sandbox-id> argument is required", doctl.NewMissingArgsErr(c.NS))
	}
	if len(c.Args) > 1 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	opts := sandboxExecOptions{tty: true}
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
	// Empty argv with a tty starts the guest's default shell. As in exec --tty,
	// Ctrl-C is a byte for the remote shell, so no signal context.
	return runSandboxExec(context.Background(), c.Sandboxes(), c.Args[0], opts, defaultExecEnv(c.Out))
}

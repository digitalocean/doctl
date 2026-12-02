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

	"github.com/digitalocean/doctl"
)

// addSandboxShellCmd adds `shell` to `doctl sandbox`.
func addSandboxShellCmd(parent *Command) {
	cmdShell := CmdBuilder(parent, RunSandboxShell, "shell <sandbox-id>",
		"Open an interactive shell in a sandbox",
		"Attaches your local terminal to a PTY in the sandbox so you can inspect files and run commands interactively. "+
			"Requires a real TTY (run from a terminal, not a pipe). Resize events are forwarded to the guest. "+
			"This is a convenience wrapper for `doctl sandbox exec <sandbox-id> --tty`.",
		Writer)
	cmdShell.Example = "The following example opens a shell in a sandbox: " +
		"doctl sandbox shell 01a0ef1a-d873-793d-ae6a-5dd6239be62a"
}

// RunSandboxShell opens an interactive PTY shell in the given sandbox.
func RunSandboxShell(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 1 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	// Empty argv + tty starts the guest's default shell (same as exec --tty).
	return runSandboxExec(context.Background(), c.Sandboxes(), c.Args[0],
		sandboxExecOptions{tty: true}, defaultExecEnv(c.Out))
}

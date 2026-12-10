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
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

const (
	maxSandboxIngressPorts = 5
	minSandboxIngressPort  = 1024
	maxSandboxIngressPort  = 65535

	// sandboxIngressWaitTimeout bounds `ingress get --wait`.
	sandboxIngressWaitTimeout = 2 * time.Minute
)

// sandboxIngressPollInterval is how often `ingress get --wait` asks again; tests shorten it.
var sandboxIngressPollInterval = 2 * time.Second

// addSandboxIngressCmds adds the `ingress` group to `doctl sandbox`.
func addSandboxIngressCmds(parent *Command) {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "ingress",
			Aliases: []string{"preview"},
			Short:   "Get the preview URLs of a sandbox",
			Long: "The subcommands of `doctl sandbox ingress` return the HTTPS preview URLs of a sandbox. " +
				"A sandbox can publish up to 5 of its ports, chosen at create time with `doctl sandbox create --ingress-port`.",
		},
	}
	cmd.Example = "The following example publishes port 3000 when a sandbox is created: doctl sandbox create --ingress-port 3000\n\n" +
		"The following example waits for the preview URL of that port: doctl sandbox ingress get <sandbox-id> --port 3000 --wait"
	parent.AddCommand(cmd)

	cmdGet := CmdBuilder(cmd, RunSandboxIngressGet, "get <sandbox-id>",
		"Retrieve the preview URL of a sandbox port",
		"Retrieves the HTTPS preview URL for one port of a running sandbox, and publishes it on the first call. "+
			"The port must be one of the sandbox's ingress ports. The same port always returns the same URL. "+
			"A new URL starts in the pending state and serves requests once it is ready; use `--wait` to wait for that.",
		Writer, aliasOpt("g"), displayerType(&displayers.SandboxIngress{}))
	AddIntFlag(cmdGet, doctl.ArgSandboxPort, "", 0,
		fmt.Sprintf("The sandbox port, %d to %d. It must be one of the sandbox's ingress ports", minSandboxIngressPort, maxSandboxIngressPort), requiredOpt())
	AddWaitFlagsWithTimeout(cmdGet, false, "Wait until the URL is ready", sandboxIngressWaitTimeout)
	cmdGet.Example = "The following example waits for the preview URL of port 8080 and shows only the URL: " +
		"doctl sandbox ingress get 01a0ef1a-d873-793d-ae6a-5dd6239be62a --port 8080 --wait --format URL --no-header"
}

// RunSandboxIngressGet shows the preview URL of one sandbox port.
func RunSandboxIngressGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	port, err := c.Doit.GetInt(c.NS, doctl.ArgSandboxPort)
	if err != nil {
		return err
	}
	if err := checkSandboxIngressPort(int64(port), "--port"); err != nil {
		return err
	}
	wait, err := c.Doit.GetBool(c.NS, doctl.ArgSandboxIngressWait)
	if err != nil {
		return err
	}

	svc := c.Sandboxes()
	u, err := svc.GetIngress(c.Args[0], int64(port))
	if err != nil {
		return err
	}
	timeout, err := c.Doit.GetDuration(c.NS, doctl.ArgWaitTimeout)
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for wait && u.State != godo.SandboxIngressURLStateReady {
		if time.Now().After(deadline) {
			return fmt.Errorf("the preview URL for port %d was not ready after %s; it is still %s. Run the command again to keep waiting",
				port, timeout, displayers.FormatSandboxIngressState(u.State))
		}
		time.Sleep(sandboxIngressPollInterval)
		if u, err = svc.GetIngress(c.Args[0], int64(port)); err != nil {
			return err
		}
	}
	return c.Display(&displayers.SandboxIngress{URLs: []godo.SandboxIngressURL{*u}})
}

func checkSandboxIngressPort(port int64, name string) error {
	if port < minSandboxIngressPort || port > maxSandboxIngressPort {
		return fmt.Errorf("%s must be between %d and %d, got %d", name, minSandboxIngressPort, maxSandboxIngressPort, port)
	}
	return nil
}

// parseSandboxIngressPorts turns the --ingress-port values into ports. It
// returns nil for no flag, so the API picks its default ports.
func parseSandboxIngressPorts(values []string) ([]int64, error) {
	var ports []int64
	seen := map[int64]bool{}
	for _, v := range values {
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			return nil, fmt.Errorf("--ingress-port %q is not a port number", v)
		}
		if err := checkSandboxIngressPort(n, "--ingress-port"); err != nil {
			return nil, err
		}
		if seen[n] {
			return nil, fmt.Errorf("--ingress-port %d is given twice", n)
		}
		seen[n] = true
		ports = append(ports, n)
	}
	if len(ports) > maxSandboxIngressPorts {
		return nil, fmt.Errorf("at most %d --ingress-port values are allowed, got %d", maxSandboxIngressPorts, len(ports))
	}
	return ports, nil
}

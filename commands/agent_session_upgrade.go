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
	"strings"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
)

// sessionUpgradePollInterval is how often --wait re-reads the upgrade. A
// package var so tests can shorten it.
var sessionUpgradePollInterval = 2 * time.Second

// AgentUpgrade adds `doctl harness-runtime upgrade` to parent. It starts an
// upgrade when given a session and has one subcommand, `get`, to read an
// upgrade back. It takes the parent because a flag's viper key is built from
// the parent's name when the flag is added, so the command must be attached
// first, as the other top-level verbs are.
func AgentUpgrade(parent *Command) *Command {
	cmd := CmdBuilder(parent, RunAgentsUpgrade, "upgrade <session>",
		"Upgrade a session to another Agent Config's template",
		agentsUpgradeHelpMD,
		Writer, agentsNS(displayerType(&displayers.HostedAgentSessionUpgrade{}))...)
	AddStringFlag(cmd, doctl.ArgAgentToConfig, "", "", "Agent Config ID or name to upgrade the session to", requiredOpt())
	AddStringFlag(cmd, doctl.ArgAgentUpgradeWhen, "", string(godo.HostedAgentSessionUpgradeWhenImmediate), "When to apply the upgrade: immediate or next_resume")
	AddBoolFlag(cmd, doctl.ArgForce, "", false, "Skip the server's compatibility checks and upgrade anyway")
	AddBoolFlag(cmd, doctl.ArgAgentUpgradeWait, "", false, "Wait for the upgrade to reach a final state (only with --when immediate)")
	AddIntFlag(cmd, doctl.ArgAgentWaitTimeout, "", 300, "Maximum seconds to wait with --wait (0 uses the default)")
	cmd.Example = `doctl harness-runtime upgrade sess_abc123 --to-config cfg_new --wait; doctl harness-runtime upgrade my-session --to-config my-config-v2 --when next_resume`

	cmdGet := CmdBuilder(cmd, RunAgentsUpgradeGet, "get <session> <upgrade-id>",
		"Get a session upgrade",
		agentsUpgradeGetHelpMD,
		Writer, agentPrettyErrors(), aliasOpt("show"),
		displayerType(&displayers.HostedAgentSessionUpgrade{}))
	cmdGet.Example = `doctl harness-runtime upgrade get sess_abc123 upg_01`
	return cmd
}

// RunAgentsUpgrade starts a session upgrade and, with --wait, follows it to a
// final state.
func RunAgentsUpgrade(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 1 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	toConfig, err := c.Doit.GetString(c.NS, doctl.ArgAgentToConfig)
	if err != nil {
		return err
	}
	whenFlag, err := c.Doit.GetString(c.NS, doctl.ArgAgentUpgradeWhen)
	if err != nil {
		return err
	}
	when, err := parseSessionUpgradeWhen(whenFlag)
	if err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	wait, err := c.Doit.GetBool(c.NS, doctl.ArgAgentUpgradeWait)
	if err != nil {
		return err
	}
	if wait && when == godo.HostedAgentSessionUpgradeWhenNextResume {
		return fmt.Errorf("--%s cannot be used with --%s %s: that upgrade stays pending until the session resumes; check it with `%s upgrade get`",
			doctl.ArgAgentUpgradeWait, doctl.ArgAgentUpgradeWhen, when, agentCLI)
	}

	svc := c.HostedAgents()
	sessionID, err := resolveSessionRef(svc, c.Args[0])
	if err != nil {
		return err
	}
	configID, err := resolveConfigRef(svc, toConfig)
	if err != nil {
		return err
	}

	upgrade, err := svc.UpgradeSession(sessionID, &godo.HostedAgentSessionUpgradeRequest{
		ToConfigID: configID,
		When:       when,
		Force:      force,
	})
	if err != nil {
		return err
	}

	if wait {
		timeout := runWaitTimeout
		if sec, err := c.Doit.GetInt(c.NS, doctl.ArgAgentWaitTimeout); err == nil && sec > 0 {
			timeout = time.Duration(sec) * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()

		var prog *creationProgress
		if !agentStructuredOutput(c) {
			stylingEnabled = detectStyling()
			prog = newCreationProgress(c.Out)
			defer prog.stop()
		}
		upgrade, err = waitForSessionUpgrade(ctx, svc, sessionID, upgrade, prog)
		if err != nil {
			return err
		}
	}

	return displaySessionUpgrade(c, upgrade, true)
}

// RunAgentsUpgradeGet fetches one session upgrade.
func RunAgentsUpgradeGet(c *CmdConfig) error {
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 2 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	upgrade, err := c.HostedAgents().GetSessionUpgrade(sessionID, c.Args[1])
	if err != nil {
		return err
	}
	return displaySessionUpgrade(c, upgrade, false)
}

func displaySessionUpgrade(c *CmdConfig, upgrade *godo.HostedAgentSessionUpgrade, started bool) error {
	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentSessionUpgrade{Upgrades: []godo.HostedAgentSessionUpgrade{*upgrade}, Single: true})
	}
	stylingEnabled = detectStyling()
	printSessionUpgradeCard(c.Out, upgrade, started)
	return nil
}

// parseSessionUpgradeWhen validates --when before any request is sent. An empty
// value means the default, immediate.
func parseSessionUpgradeWhen(v string) (godo.HostedAgentSessionUpgradeWhen, error) {
	switch when := godo.HostedAgentSessionUpgradeWhen(strings.TrimSpace(v)); when {
	case "", godo.HostedAgentSessionUpgradeWhenImmediate:
		return godo.HostedAgentSessionUpgradeWhenImmediate, nil
	case godo.HostedAgentSessionUpgradeWhenNextResume:
		return when, nil
	default:
		return "", fmt.Errorf("invalid --%s %q: use %s or %s", doctl.ArgAgentUpgradeWhen, v,
			godo.HostedAgentSessionUpgradeWhenImmediate, godo.HostedAgentSessionUpgradeWhenNextResume)
	}
}

func isFinalSessionUpgradeState(state godo.HostedAgentSessionUpgradeState) bool {
	switch state {
	case godo.HostedAgentSessionUpgradeStateSucceeded,
		godo.HostedAgentSessionUpgradeStateFailed,
		godo.HostedAgentSessionUpgradeStateRolledBack:
		return true
	case godo.HostedAgentSessionUpgradeStatePending, godo.HostedAgentSessionUpgradeStateRunning:
		return false
	default:
		// An unknown state is not one the server will move out of by itself.
		return false
	}
}

// waitForSessionUpgrade polls the upgrade until it is SUCCEEDED, FAILED or
// ROLLED_BACK. A FAILED or ROLLED_BACK upgrade is returned as an error, since
// the session did not move to the new template.
func waitForSessionUpgrade(ctx context.Context, svc do.HostedAgentsService, sessionID string, upgrade *godo.HostedAgentSessionUpgrade, prog *creationProgress) (*godo.HostedAgentSessionUpgrade, error) {
	ticker := time.NewTicker(sessionUpgradePollInterval)
	defer ticker.Stop()

	announced := false
	for {
		if isFinalSessionUpgradeState(upgrade.State) {
			return upgrade, sessionUpgradeOutcomeError(upgrade)
		}
		if prog != nil && !announced {
			prog.wait("Upgrading session…")
			announced = true
		}

		select {
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, fmt.Errorf("timed out waiting for upgrade %s of session %s (last state: %s); it may still finish, check `%s upgrade get %s %s`",
					upgrade.UpgradeID, sessionID, upgrade.State, agentCLI, sessionID, upgrade.UpgradeID)
			}
			return nil, ctx.Err()
		case <-ticker.C:
		}

		next, err := svc.GetSessionUpgrade(sessionID, upgrade.UpgradeID)
		if err != nil {
			return nil, err
		}
		upgrade = next
	}
}

// sessionUpgradeOutcomeError is nil for a SUCCEEDED upgrade and otherwise says
// why the session is not on the new template.
func sessionUpgradeOutcomeError(upgrade *godo.HostedAgentSessionUpgrade) error {
	if upgrade.State == godo.HostedAgentSessionUpgradeStateSucceeded {
		return nil
	}
	msg := strings.TrimSpace(upgrade.ErrorMessage)
	if msg == "" {
		msg = "no error message was returned"
	}
	return fmt.Errorf("upgrade %s %s: %s", upgrade.UpgradeID, strings.ToLower(string(upgrade.State)), msg)
}

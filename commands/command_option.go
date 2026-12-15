/*
Copyright 2018 The Doctl Authors All rights reserved.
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

import "github.com/digitalocean/doctl/commands/displayers"

// cmdOption allow configuration of a command.
type cmdOption func(*Command)

// aliasOpt adds aliases for a command.
func aliasOpt(aliases ...string) cmdOption {
	return func(c *Command) {
		if c.Aliases == nil {
			c.Aliases = []string{}
		}

		c.Aliases = append(c.Aliases, aliases...)
	}
}

// displayerType sets the columns for display for a command.
func displayerType(d displayers.Displayable) cmdOption {
	return func(c *Command) {
		c.fmtCols = d.Cols()
	}
}

// hiddenCmd make a command hidden.
func hiddenCmd() cmdOption {
	return func(c *Command) {
		c.Hidden = true
	}
}

// overrideCmdNS specifies a namespace to use in config overriding the
// normal usage of the parent command's name. This is useful in cases
// where deeply nested subcommands have conflicting names. See uptime_alerts.go
// for example usage.
func overrideCmdNS(ns string) cmdOption {
	return func(c *Command) {
		c.overrideNS = ns
	}
}

// noDefaultSuccess suppresses the closing line a command gets when it reports
// nothing of its own. It is for commands whose output does not pass through
// doctl: one that hands the terminal to another program, streams until
// interrupted, or writes a file.
func noDefaultSuccess() cmdOption {
	return func(c *Command) {
		c.noDefaultSuccess = true
	}
}

// agentPrettyErrors opts a command into agentPrettyError enrichment before
// the shared checkErr formatter runs.
func agentPrettyErrors() cmdOption {
	return func(c *Command) {
		c.prettyAgentErrors = true
	}
}

// sandboxPrettyErrors opts a command into sandboxPrettyError enrichment
// before checkErr, so 401/403 policy errors do not suggest doctl auth.
// Commands under `doctl sandbox` also get this automatically via CmdBuilder.
func sandboxPrettyErrors() cmdOption {
	return func(c *Command) {
		c.prettySandboxErrors = true
	}
}

// agentsNS keeps viper keys under agents.* after the primary command became
// `doctl harness-runtime` (with agent/agents/ohr aliases). Spread into CmdBuilder options.
func agentsNS(opts ...cmdOption) []cmdOption {
	return append([]cmdOption{agentPrettyErrors(), overrideCmdNS("agents")}, opts...)
}

// agentSubNS is for nested agent groups (config / triggers / checkpoint) that
// need agent error enrichment and a custom viper namespace.
func agentSubNS(ns string, opts ...cmdOption) []cmdOption {
	return append([]cmdOption{agentPrettyErrors(), overrideCmdNS(ns)}, opts...)
}

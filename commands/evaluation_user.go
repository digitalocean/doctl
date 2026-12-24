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

import (
	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/spf13/cobra"
	"github.com/spf13/viper"
)

const simulatedUserNS = "evaluation.user"

// simulatedUserPreviewFlagKey is the viper key for the evaluation user
// --preview flag.
const simulatedUserPreviewFlagKey = simulatedUserNS + "." + doctl.ArgHarborPreview

// UserCmd handles operations on simulated users.
func UserCmd() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "user",
			Aliases: []string{"users"},
			Short:   "Display commands that manage evaluation simulated users.",
			Long:    "The subcommands of `doctl evaluation user` manage reusable simulated users: a persona plus the model that plays it in agent simulations.",
		},
	}

	// Hidden until launch: the preview lane is gated by feature flags and is
	// only for testing before the production routes open.
	cmd.PersistentFlags().Bool(doctl.ArgHarborPreview, false, "Send requests to the preview deployment of the Simulated User API")
	cmd.PersistentFlags().MarkHidden(doctl.ArgHarborPreview)
	viper.BindPFlag(simulatedUserPreviewFlagKey, cmd.PersistentFlags().Lookup(doctl.ArgHarborPreview))

	simulatedUserDetails := `
		- The simulated user UUID
		- The simulated user name
		- The simulator model name and UUID
		- The simulated user creation and last-updated timestamps
	`

	cmdUserCreate := CmdBuilder(
		cmd,
		RunUserCreate,
		"create",
		"Create a simulated user",
		"Creates a simulated user from a name, persona, and simulator model and returns:"+simulatedUserDetails,
		Writer, aliasOpt("c"),
		displayerType(&displayers.SimulatedUser{}),
		overrideCmdNS(simulatedUserNS),
	)
	AddStringFlag(cmdUserCreate, doctl.ArgGenAIName, "", "", "The name of the simulated user.", requiredOpt())
	AddStringFlag(cmdUserCreate, doctl.ArgSimulatedUserPersona, "", "", "The persona text the simulator model plays.", requiredOpt())
	AddStringFlag(cmdUserCreate, doctl.ArgSimulatedUserSimulatorModelUUID, "", "", "The UUID of the model that plays the simulated user.", requiredOpt())
	cmdUserCreate.Example = "The following example creates a simulated user: " +
		"`doctl evaluation user create --name frustrated-customer --persona \"A frustrated customer asking for a refund\" --simulator-model-uuid f81d4fae-7dec-11d0-a765-00a0c91e6bf6`"

	cmdUserList := CmdBuilder(
		cmd,
		RunUserList,
		"list",
		"List all simulated users",
		"Retrieves a list of simulated users, where each simulated user contains:"+simulatedUserDetails,
		Writer, aliasOpt("ls"),
		displayerType(&displayers.SimulatedUser{}),
		overrideCmdNS(simulatedUserNS),
	)
	addGenAIListFlags(cmdUserList, "`created_at`, `name`")
	cmdUserList.Example = "The following example lists every simulated user: " +
		"`doctl evaluation user list`"

	cmdUserGet := CmdBuilder(
		cmd,
		RunUserGet,
		"get <simulated-user-uuid>",
		"Retrieve a simulated user",
		"Retrieves information about a simulated user, including:"+simulatedUserDetails,
		Writer, aliasOpt("g"),
		displayerType(&displayers.SimulatedUser{}),
		overrideCmdNS(simulatedUserNS),
	)
	cmdUserGet.Example = "The following example retrieves a simulated user: " +
		"`doctl evaluation user get f81d4fae-7dec-11d0-a765-00a0c91e6bf6`"

	cmdUserDelete := CmdBuilder(
		cmd,
		RunUserDelete,
		"delete <simulated-user-uuid>",
		"Delete a simulated user",
		"Deletes a simulated user by its UUID.",
		Writer, aliasOpt("del", "rm"),
		overrideCmdNS(simulatedUserNS),
	)
	AddBoolFlag(cmdUserDelete, doctl.ArgForce, doctl.ArgShortForce, false, "Deletes the simulated user without a confirmation prompt")
	cmdUserDelete.Example = "The following example deletes a simulated user: " +
		"`doctl evaluation user delete f81d4fae-7dec-11d0-a765-00a0c91e6bf6`"

	return cmd
}

// RunUserCreate creates a simulated user.
func RunUserCreate(c *CmdConfig) error {
	name, err := c.Doit.GetString(c.NS, doctl.ArgGenAIName)
	if err != nil {
		return err
	}

	persona, err := c.Doit.GetString(c.NS, doctl.ArgSimulatedUserPersona)
	if err != nil {
		return err
	}

	simulatorModelUUID, err := c.Doit.GetString(c.NS, doctl.ArgSimulatedUserSimulatorModelUUID)
	if err != nil {
		return err
	}

	user, err := c.SimulatedUsers().Create(&do.SimulatedUserCreateRequest{
		Name:               name,
		Persona:            persona,
		SimulatorModelUUID: simulatorModelUUID,
	})
	if err != nil {
		return err
	}

	return c.Display(&displayers.SimulatedUser{SimulatedUsers: []do.SimulatedUser{*user}})
}

// RunUserList lists simulated users.
func RunUserList(c *CmdConfig) error {
	search, err := c.Doit.GetString(c.NS, doctl.ArgGenAISearch)
	if err != nil {
		return err
	}

	sortBy, err := c.Doit.GetString(c.NS, doctl.ArgGenAISortBy)
	if err != nil {
		return err
	}

	sortDirection, err := c.Doit.GetString(c.NS, doctl.ArgGenAISortDirection)
	if err != nil {
		return err
	}

	users, err := c.SimulatedUsers().List(do.SimulatedUserListOptions{
		Search:        search,
		SortBy:        sortBy,
		SortDirection: sortDirection,
	})
	if err != nil {
		return err
	}

	return c.Display(&displayers.SimulatedUser{SimulatedUsers: users})
}

// RunUserGet retrieves a simulated user by its UUID.
func RunUserGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}

	user, err := c.SimulatedUsers().Get(c.Args[0])
	if err != nil {
		return err
	}

	return c.Display(&displayers.SimulatedUser{SimulatedUsers: []do.SimulatedUser{*user}})
}

// RunUserDelete deletes a simulated user by its UUID.
func RunUserDelete(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}

	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}

	if err := confirmDelete(force, "simulated user", 1); err != nil {
		return err
	}

	if err := c.SimulatedUsers().Delete(c.Args[0]); err != nil {
		return err
	}

	notice("Simulated user deleted successfully")
	return nil
}

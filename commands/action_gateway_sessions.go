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

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

func addActionGatewaySessionsCommands(parent *Command) {
	sessCmd := &Command{
		Command: &cobra.Command{
			Use:     "sessions",
			Aliases: []string{"session"},
			Short:   "Manage Action Gateway sessions",
			Long:    `Create, list, search, and delete Action Gateway sessions.`,
		},
	}
	parent.AddCommand(sessCmd)

	listCmd := CmdBuilder(sessCmd, RunActionGatewaySessionsList, "list",
		"List Action Gateway sessions",
		`List Action Gateway control-plane sessions, optionally filtered by end user ID.`,
		Writer,
		actionGatewaySubNS("sessions", aliasOpt("ls"), displayerType(&displayers.ActionGatewaySessions{}))...,
	)
	AddStringFlag(listCmd, doctl.ArgActionGatewayEndUserID, "", "", "Filter sessions by end user (actor) ID")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPage, "", 1, "Page number for pagination")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPerPage, "", 50, "Items per page for pagination")
	listCmd.Example = `doctl action-gateway sessions list
doctl action-gateway sessions list --end-user-id alice@example.com`

	searchCmd := CmdBuilder(sessCmd, RunActionGatewaySessionsSearch, "search <query>",
		"Search Action Gateway sessions",
		`Search Action Gateway sessions using cursor pagination.`,
		Writer,
		actionGatewaySubNS("sessions", displayerType(&displayers.ActionGatewaySessions{}))...,
	)
	AddStringFlag(searchCmd, doctl.ArgActionGatewayEndUserID, "", "", "Filter sessions by end user (actor) ID")
	AddIntFlag(searchCmd, doctl.ArgActionGatewayPageSize, "", 50, "Maximum number of sessions per page")
	AddStringFlag(searchCmd, doctl.ArgActionGatewayPageToken, "", "", "Cursor pagination token")
	searchCmd.Example = `doctl action-gateway sessions search research`

	createCmd := CmdBuilder(sessCmd, RunActionGatewaySessionsCreate, "create <name>",
		"Create an Action Gateway session",
		`Create a new Action Gateway session with optional actor binding, pinned tools, policy, config, VPC, and Insights consent.`,
		Writer,
		actionGatewaySubNS("sessions", displayerType(&displayers.ActionGatewaySessions{}))...,
	)
	addActionGatewayVersionSpecFlags(createCmd)
	addActionGatewayInsightsFlags(createCmd)
	createCmd.Example = `doctl action-gateway sessions create my-session --actor-id alice@example.com --tools exa_web_search`

	deleteCmd := CmdBuilder(sessCmd, RunActionGatewaySessionsDelete, "delete <session-urn>",
		"Delete an Action Gateway session",
		`Delete an Action Gateway session by session URN.`,
		Writer,
		actionGatewaySubNS("sessions", aliasOpt("rm"))...,
	)
	AddBoolFlag(deleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete session without confirmation prompt")
	deleteCmd.Example = `doctl action-gateway sessions delete do:action-gateway:session:1234 --force`
}

// RunActionGatewaySessionsList executes `doctl action-gateway sessions list`.
func RunActionGatewaySessionsList(c *CmdConfig) error {
	endUserID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayEndUserID)
	if err != nil {
		return err
	}
	page, err := c.Doit.GetInt(c.NS, doctl.ArgActionGatewayPage)
	if err != nil {
		return err
	}
	perPage, err := c.Doit.GetInt(c.NS, doctl.ArgActionGatewayPerPage)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().ListSessions(context.Background(), &godo.ActionGatewaySessionListOptions{
		EndUserID: strings.TrimSpace(endUserID),
		Page:      page,
		PerPage:   perPage,
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewaySessions{Sessions: resp.Sessions, RawValue: resp})
}

// RunActionGatewaySessionsSearch executes `doctl action-gateway sessions search <query>`.
func RunActionGatewaySessionsSearch(c *CmdConfig) error {
	if len(c.Args) == 0 {
		return errors.New("provide a search query")
	}
	endUserID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayEndUserID)
	if err != nil {
		return err
	}
	pageSize, err := c.Doit.GetInt(c.NS, doctl.ArgActionGatewayPageSize)
	if err != nil {
		return err
	}
	pageToken, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayPageToken)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().SearchSessions(context.Background(), &godo.ActionGatewaySessionSearchOptions{
		Query:     strings.TrimSpace(strings.Join(c.Args, " ")),
		EndUserID: strings.TrimSpace(endUserID),
		PageSize:  pageSize,
		PageToken: strings.TrimSpace(pageToken),
	})
	if err != nil {
		return err
	}
	if err := c.Display(&displayers.ActionGatewaySessions{Sessions: resp.Sessions, RawValue: resp}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.NextPageToken != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
	}
	return nil
}

// RunActionGatewaySessionsCreate executes `doctl action-gateway sessions create <name>`.
func RunActionGatewaySessionsCreate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	spec, err := readActionGatewayVersionSpec(c)
	if err != nil {
		return err
	}
	insights, err := readActionGatewayInsightsFlags(c)
	if err != nil {
		return err
	}
	req := &godo.ActionGatewaySessionCreateRequest{
		Name:     strings.TrimSpace(c.Args[0]),
		ActorID:  spec.ActorID,
		Policy:   spec.Policy,
		Tools:    spec.Tools,
		Config:   spec.Config,
		Insights: insights,
	}
	if spec.Network != nil {
		req.Network = &godo.ActionGatewaySessionNetwork{VPCUUID: spec.Network.VPCUUID}
	}

	resp, err := c.ActionGateway().CreateSession(context.Background(), req)
	if err != nil {
		return err
	}
	var sessions []godo.ActionGatewaySessionRecord
	if resp.Session != nil {
		sessions = append(sessions, *resp.Session)
	}
	if err := c.Display(&displayers.ActionGatewaySessions{Sessions: sessions, MCPURL: resp.MCPURL, RawValue: resp}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.MCPURL != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nMCP URL: %s\n", resp.MCPURL)
	}
	return nil
}

// RunActionGatewaySessionsDelete executes `doctl action-gateway sessions delete <session-urn>`.
func RunActionGatewaySessionsDelete(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Action Gateway session", 1); err != nil {
		return err
	}
	return c.ActionGateway().DeleteSession(context.Background(), strings.TrimSpace(c.Args[0]))
}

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

func addActionGatewayUsersAndLimitsCommands(parent *Command) {
	// users
	usersCmd := &Command{
		Command: &cobra.Command{
			Use:     "users",
			Aliases: []string{"user"},
			Short:   "Inspect Action Gateway end-user summaries",
			Long:    `List end users (actors) with Action Gateway activity and inspect their sessions and connections.`,
		},
	}
	parent.AddCommand(usersCmd)

	listCmd := CmdBuilder(usersCmd, RunActionGatewayUsersList, "list",
		"List Action Gateway end users",
		`List end-user IDs with Action Gateway sessions or connections.`,
		Writer,
		actionGatewaySubNS("users", aliasOpt("ls"), displayerType(&displayers.ActionGatewayUsers{}))...,
	)
	AddStringFlag(listCmd, doctl.ArgActionGatewayUserID, "", "", "Filter by end-user ID")
	AddStringFlag(listCmd, doctl.ArgActionGatewaySort, "", "", "Sort field")
	AddStringFlag(listCmd, doctl.ArgActionGatewaySortDirection, "", "", "Sort direction: asc or desc")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPage, "", 1, "Page number for pagination")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPerPage, "", 50, "Items per page for pagination")
	listCmd.Example = `doctl action-gateway users list`

	getCmd := CmdBuilder(usersCmd, RunActionGatewayUsersGet, "get <user-id>",
		"Get an Action Gateway end-user summary",
		`Retrieve an end user's sessions and provider connections.`,
		Writer,
		actionGatewaySubNS("users", displayerType(&displayers.ActionGatewayUserDetail{}))...,
	)
	getCmd.Example = `doctl action-gateway users get alice@example.com`

	// actor-limits
	limitsCmd := &Command{
		Command: &cobra.Command{
			Use:     "actor-limits",
			Aliases: []string{"limits"},
			Short:   "Manage per-actor Action Gateway rate-limit overrides",
			Long:    `Inspect, set, or clear per-actor rate-limit overrides for Action Gateway quota categories.`,
		},
	}
	parent.AddCommand(limitsCmd)

	limitsGetCmd := CmdBuilder(limitsCmd, RunActionGatewayActorLimitsGet, "get <actor-id>",
		"Get an actor's configured and effective Action Gateway rate limits",
		`Retrieve configured per-category overrides and effective requests-per-minute limits for an actor.`,
		Writer,
		actionGatewaySubNS("actor-limits", displayerType(&displayers.ActionGatewayActorLimits{}))...,
	)
	limitsGetCmd.Example = `doctl action-gateway actor-limits get alice@example.com`

	limitsSetCmd := CmdBuilder(limitsCmd, RunActionGatewayActorLimitsSet, "set <actor-id>",
		"Set per-category rate-limit overrides for an actor",
		`Set one or more requests-per-minute overrides using repeatable --override category=rpm flags.`,
		Writer,
		actionGatewaySubNS("actor-limits")...,
	)
	AddStringArrayFlag(limitsSetCmd, doctl.ArgActionGatewayOverride, "", nil, "Rate-limit override in category=requests_per_minute format (repeatable)", requiredOpt())
	limitsSetCmd.Example = `doctl action-gateway actor-limits set alice@example.com --override web_search=60 --override native_tool_calls=120`

	limitsClearCmd := CmdBuilder(limitsCmd, RunActionGatewayActorLimitsClear, "clear <actor-id>",
		"Clear per-category rate-limit overrides for an actor",
		`Remove one or more category overrides for an actor so team defaults apply again.`,
		Writer,
		actionGatewaySubNS("actor-limits")...,
	)
	AddStringSliceFlag(limitsClearCmd, doctl.ArgActionGatewayCategory, "", nil, "Quota category to clear (comma-separated or repeatable)", requiredOpt())
	limitsClearCmd.Example = `doctl action-gateway actor-limits clear alice@example.com --category web_search`
}

// RunActionGatewayUsersList executes `doctl action-gateway users list`.
func RunActionGatewayUsersList(c *CmdConfig) error {
	userID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayUserID)
	if err != nil {
		return err
	}
	sortField, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewaySort)
	if err != nil {
		return err
	}
	sortDir, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewaySortDirection)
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
	resp, err := c.ActionGateway().ListUsers(context.Background(), &godo.ActionGatewayUsersListOptions{
		UserID:        strings.TrimSpace(userID),
		Sort:          strings.TrimSpace(sortField),
		SortDirection: strings.TrimSpace(sortDir),
		Page:          page,
		PerPage:       perPage,
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayUsers{UserIDs: resp.UserIDs, RawValue: resp})
}

// RunActionGatewayUsersGet executes `doctl action-gateway users get <user-id>`.
func RunActionGatewayUsersGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	resp, err := c.ActionGateway().GetUser(context.Background(), strings.TrimSpace(c.Args[0]))
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayUserDetail{User: resp.User, RawValue: resp})
}

// RunActionGatewayActorLimitsGet executes `doctl action-gateway actor-limits get <actor-id>`.
func RunActionGatewayActorLimitsGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	actorID := strings.TrimSpace(c.Args[0])
	resp, err := c.ActionGateway().GetActorLimits(context.Background(), actorID)
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayActorLimits{ActorID: actorID, Response: resp})
}

// RunActionGatewayActorLimitsSet executes `doctl action-gateway actor-limits set <actor-id>`.
func RunActionGatewayActorLimitsSet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	rawOverrides, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayOverride)
	if err != nil {
		return err
	}
	if len(rawOverrides) == 0 {
		return errors.New("--override requires at least one category=rpm entry")
	}
	overrides := make([]godo.ActionGatewayLimitOverride, 0, len(rawOverrides))
	for _, entry := range rawOverrides {
		cat, rpm, ok := strings.Cut(entry, "=")
		cat = strings.TrimSpace(cat)
		rpm = strings.TrimSpace(rpm)
		if !ok || cat == "" || rpm == "" {
			return fmt.Errorf("invalid --override %q: expected category=requests_per_minute", entry)
		}
		overrides = append(overrides, godo.ActionGatewayLimitOverride{
			Category:          cat,
			RequestsPerMinute: rpm,
		})
	}
	return c.ActionGateway().SetActorLimits(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewaySetLimitsRequest{
		Overrides: overrides,
	})
}

// RunActionGatewayActorLimitsClear executes `doctl action-gateway actor-limits clear <actor-id>`.
func RunActionGatewayActorLimitsClear(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	categories, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayCategory)
	if err != nil {
		return err
	}
	if len(categories) == 0 {
		return errors.New("--category requires at least one category name")
	}
	return c.ActionGateway().ClearActorLimits(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayClearLimitsRequest{
		Categories: categories,
	})
}

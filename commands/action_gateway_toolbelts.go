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

func addActionGatewayToolbeltsCommands(parent *Command) {
	tbCmd := &Command{
		Command: &cobra.Command{
			Use:     "toolbelts",
			Aliases: []string{"toolbelt"},
			Short:   "Manage versioned Action Gateway toolbelts",
			Long:    `Create, list, search, inspect, update, and delete versioned Action Gateway toolbelts. Toolbelts group curated tool references that can be pinned to endpoints or sessions.`,
		},
	}
	parent.AddCommand(tbCmd)

	listCmd := CmdBuilder(tbCmd, RunActionGatewayToolbeltsList, "list",
		"List Action Gateway toolbelts",
		`List versioned Action Gateway toolbelts.`,
		Writer,
		actionGatewaySubNS("toolbelts", aliasOpt("ls"), displayerType(&displayers.ActionGatewayToolbeltSummaries{}))...,
	)
	AddStringFlag(listCmd, doctl.ArgActionGatewayStatus, "", "", "Filter toolbelts by status")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPage, "", 1, "Page number for pagination")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPerPage, "", 50, "Items per page for pagination")
	listCmd.Example = `doctl action-gateway toolbelts list`

	searchCmd := CmdBuilder(tbCmd, RunActionGatewayToolbeltsSearch, "search <query>",
		"Search Action Gateway toolbelts",
		`Search versioned Action Gateway toolbelts using cursor pagination.`,
		Writer,
		actionGatewaySubNS("toolbelts", displayerType(&displayers.ActionGatewayToolbeltSummaries{}))...,
	)
	AddStringFlag(searchCmd, doctl.ArgActionGatewayStatus, "", "", "Filter toolbelts by status")
	AddIntFlag(searchCmd, doctl.ArgActionGatewayPageSize, "", 50, "Maximum number of toolbelts per page")
	AddStringFlag(searchCmd, doctl.ArgActionGatewayPageToken, "", "", "Cursor pagination token")
	searchCmd.Example = `doctl action-gateway toolbelts search research`

	getCmd := CmdBuilder(tbCmd, RunActionGatewayToolbeltsGet, "get <name>",
		"Get an Action Gateway toolbelt and its member tools",
		`Retrieve an Action Gateway toolbelt and its member tool details.`,
		Writer,
		actionGatewaySubNS("toolbelts", displayerType(&displayers.ActionGatewayToolbelts{}))...,
	)
	AddStringFlag(getCmd, doctl.ArgActionGatewayVersion, "", "", "Select a specific toolbelt version")
	AddStringFlag(getCmd, doctl.ArgActionGatewaySearch, "", "", "Filter member tools by search text")
	AddIntFlag(getCmd, doctl.ArgActionGatewayPageSize, "", 50, "Maximum number of member tools per page")
	AddStringFlag(getCmd, doctl.ArgActionGatewayPageToken, "", "", "Cursor pagination token for member tools")
	getCmd.Example = `doctl action-gateway toolbelts get research
doctl action-gateway toolbelts get research --version 1`

	createCmd := CmdBuilder(tbCmd, RunActionGatewayToolbeltsCreate, "create <name>",
		"Create an Action Gateway toolbelt",
		`Create a versioned Action Gateway toolbelt.`,
		Writer,
		actionGatewaySubNS("toolbelts", displayerType(&displayers.ActionGatewayToolbelts{}))...,
	)
	AddStringFlag(createCmd, doctl.ArgActionGatewayDisplayName, "", "", "Human-readable display name")
	AddStringFlag(createCmd, doctl.ArgActionGatewayDescription, "", "", "Toolbelt description")
	AddStringFlag(createCmd, doctl.ArgActionGatewayVersion, "", "", "Initial version identifier")
	AddStringSliceFlag(createCmd, doctl.ArgActionGatewayTools, "", nil, "Tool slugs to include in the toolbelt (comma-separated or repeatable)")
	createCmd.Example = `doctl action-gateway toolbelts create research --display-name "Research Tools" --tools exa_web_search,exa_get_contents`

	deleteCmd := CmdBuilder(tbCmd, RunActionGatewayToolbeltsDelete, "delete <name>",
		"Delete an Action Gateway toolbelt",
		`Delete an Action Gateway toolbelt by name.`,
		Writer,
		actionGatewaySubNS("toolbelts", aliasOpt("rm"))...,
	)
	AddBoolFlag(deleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete toolbelt without confirmation prompt")
	deleteCmd.Example = `doctl action-gateway toolbelts delete research --force`

	addToolsCmd := CmdBuilder(tbCmd, RunActionGatewayToolbeltsAddTools, "add-tools <name>",
		"Add tools to an Action Gateway toolbelt (creates a new version)",
		`Create a new toolbelt version containing the specified additional tools.`,
		Writer,
		actionGatewaySubNS("toolbelts", displayerType(&displayers.ActionGatewayToolbelts{}))...,
	)
	AddStringSliceFlag(addToolsCmd, doctl.ArgActionGatewayTools, "", nil, "Tool slugs to add (comma-separated or repeatable)", requiredOpt())
	addToolsCmd.Example = `doctl action-gateway toolbelts add-tools research --tools github_list_issues`

	removeToolsCmd := CmdBuilder(tbCmd, RunActionGatewayToolbeltsRemoveTools, "remove-tools <name>",
		"Remove tools from an Action Gateway toolbelt (creates a new version)",
		`Create a new toolbelt version excluding the specified tools.`,
		Writer,
		actionGatewaySubNS("toolbelts", displayerType(&displayers.ActionGatewayToolbelts{}))...,
	)
	AddStringSliceFlag(removeToolsCmd, doctl.ArgActionGatewayTools, "", nil, "Tool slugs to remove (comma-separated or repeatable)", requiredOpt())
	removeToolsCmd.Example = `doctl action-gateway toolbelts remove-tools research --tools github_list_issues`

	providersCmd := CmdBuilder(tbCmd, RunActionGatewayToolbeltsProviders, "providers <name>",
		"List providers represented in an Action Gateway toolbelt",
		`List providers present in an Action Gateway toolbelt.`,
		Writer,
		actionGatewaySubNS("toolbelts", displayerType(&displayers.ActionGatewayToolbeltProviders{}))...,
	)
	AddStringFlag(providersCmd, doctl.ArgActionGatewayVersion, "", "", "Select a specific toolbelt version")
	AddStringFlag(providersCmd, doctl.ArgActionGatewaySearch, "", "", "Filter providers by search text")
	AddIntFlag(providersCmd, doctl.ArgActionGatewayPage, "", 1, "Page number for pagination")
	AddIntFlag(providersCmd, doctl.ArgActionGatewayPerPage, "", 50, "Items per page for pagination")
	providersCmd.Example = `doctl action-gateway toolbelts providers research`

	providerToolsCmd := CmdBuilder(tbCmd, RunActionGatewayToolbeltsProviderTools, "provider-tools <name> <provider>",
		"List a provider's tools inside an Action Gateway toolbelt",
		`List tools belonging to a specific provider within an Action Gateway toolbelt.`,
		Writer,
		actionGatewaySubNS("toolbelts", displayerType(&displayers.ActionGatewayToolbeltTools{}))...,
	)
	AddStringFlag(providerToolsCmd, doctl.ArgActionGatewayVersion, "", "", "Select a specific toolbelt version")
	AddStringFlag(providerToolsCmd, doctl.ArgActionGatewaySearch, "", "", "Filter tools by search text")
	AddIntFlag(providerToolsCmd, doctl.ArgActionGatewayPage, "", 1, "Page number for pagination")
	AddIntFlag(providerToolsCmd, doctl.ArgActionGatewayPerPage, "", 50, "Items per page for pagination")
	providerToolsCmd.Example = `doctl action-gateway toolbelts provider-tools research exa`
}

// RunActionGatewayToolbeltsList executes `doctl action-gateway toolbelts list`.
func RunActionGatewayToolbeltsList(c *CmdConfig) error {
	status, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayStatus)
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
	resp, err := c.ActionGateway().ListToolbelts(context.Background(), &godo.ActionGatewayToolbeltsListOptions{
		Status:  strings.TrimSpace(status),
		Page:    page,
		PerPage: perPage,
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayToolbeltSummaries{Toolbelts: resp.Toolbelts, RawValue: resp})
}

// RunActionGatewayToolbeltsSearch executes `doctl action-gateway toolbelts search <query>`.
func RunActionGatewayToolbeltsSearch(c *CmdConfig) error {
	if len(c.Args) == 0 {
		return errors.New("provide a search query")
	}
	status, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayStatus)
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
	resp, err := c.ActionGateway().SearchToolbelts(context.Background(), &godo.ActionGatewayToolbeltsSearchOptions{
		Query:     strings.TrimSpace(strings.Join(c.Args, " ")),
		Status:    strings.TrimSpace(status),
		PageSize:  pageSize,
		PageToken: strings.TrimSpace(pageToken),
	})
	if err != nil {
		return err
	}
	if err := c.Display(&displayers.ActionGatewayToolbeltSummaries{Toolbelts: resp.Toolbelts, RawValue: resp}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.NextPageToken != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
	}
	return nil
}

// RunActionGatewayToolbeltsGet executes `doctl action-gateway toolbelts get <name>`.
func RunActionGatewayToolbeltsGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	version, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayVersion)
	if err != nil {
		return err
	}
	search, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewaySearch)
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
	resp, err := c.ActionGateway().GetToolbelt(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayGetToolbeltOptions{
		Version:   strings.TrimSpace(version),
		Search:    strings.TrimSpace(search),
		PageSize:  pageSize,
		PageToken: strings.TrimSpace(pageToken),
	})
	if err != nil {
		return err
	}
	var tbs []godo.ActionGatewayToolbelt
	if resp.Toolbelt != nil {
		tbs = append(tbs, *resp.Toolbelt)
	}
	if err := c.Display(&displayers.ActionGatewayToolbelts{Toolbelts: tbs, RawValue: resp}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.NextPageToken != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
	}
	return nil
}

// RunActionGatewayToolbeltsCreate executes `doctl action-gateway toolbelts create <name>`.
func RunActionGatewayToolbeltsCreate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	displayName, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDisplayName)
	if err != nil {
		return err
	}
	description, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDescription)
	if err != nil {
		return err
	}
	version, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayVersion)
	if err != nil {
		return err
	}
	tools, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayTools)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().CreateToolbelt(context.Background(), &godo.ActionGatewayToolbeltCreateRequest{
		Name:        strings.TrimSpace(c.Args[0]),
		DisplayName: strings.TrimSpace(displayName),
		Description: strings.TrimSpace(description),
		Version:     strings.TrimSpace(version),
		Tools:       tools,
	})
	if err != nil {
		return err
	}
	var tbs []godo.ActionGatewayToolbelt
	if resp.Toolbelt != nil {
		tbs = append(tbs, *resp.Toolbelt)
	}
	return c.Display(&displayers.ActionGatewayToolbelts{Toolbelts: tbs, RawValue: resp})
}

// RunActionGatewayToolbeltsDelete executes `doctl action-gateway toolbelts delete <name>`.
func RunActionGatewayToolbeltsDelete(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Action Gateway toolbelt", 1); err != nil {
		return err
	}
	_, err = c.ActionGateway().DeleteToolbelt(context.Background(), strings.TrimSpace(c.Args[0]))
	return err
}

// RunActionGatewayToolbeltsAddTools executes `doctl action-gateway toolbelts add-tools <name>`.
func RunActionGatewayToolbeltsAddTools(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	tools, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayTools)
	if err != nil {
		return err
	}
	if len(tools) == 0 {
		return errors.New("--tools requires at least one tool slug")
	}
	resp, err := c.ActionGateway().AddToolbeltTools(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayToolbeltToolsRequest{
		Tools: tools,
	})
	if err != nil {
		return err
	}
	var tbs []godo.ActionGatewayToolbelt
	if resp.Toolbelt != nil {
		tbs = append(tbs, *resp.Toolbelt)
	}
	return c.Display(&displayers.ActionGatewayToolbelts{Toolbelts: tbs, RawValue: resp})
}

// RunActionGatewayToolbeltsRemoveTools executes `doctl action-gateway toolbelts remove-tools <name>`.
func RunActionGatewayToolbeltsRemoveTools(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	tools, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayTools)
	if err != nil {
		return err
	}
	if len(tools) == 0 {
		return errors.New("--tools requires at least one tool slug")
	}
	resp, err := c.ActionGateway().RemoveToolbeltTools(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayToolbeltToolsRequest{
		Tools: tools,
	})
	if err != nil {
		return err
	}
	var tbs []godo.ActionGatewayToolbelt
	if resp.Toolbelt != nil {
		tbs = append(tbs, *resp.Toolbelt)
	}
	return c.Display(&displayers.ActionGatewayToolbelts{Toolbelts: tbs, RawValue: resp})
}

// RunActionGatewayToolbeltsProviders executes `doctl action-gateway toolbelts providers <name>`.
func RunActionGatewayToolbeltsProviders(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	version, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayVersion)
	if err != nil {
		return err
	}
	search, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewaySearch)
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
	resp, err := c.ActionGateway().ListToolbeltProviders(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayToolbeltProviderOptions{
		Version: strings.TrimSpace(version),
		Search:  strings.TrimSpace(search),
		Page:    page,
		PerPage: perPage,
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayToolbeltProviders{Providers: resp.Providers, RawValue: resp})
}

// RunActionGatewayToolbeltsProviderTools executes `doctl action-gateway toolbelts provider-tools <name> <provider>`.
func RunActionGatewayToolbeltsProviderTools(c *CmdConfig) error {
	if len(c.Args) != 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	version, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayVersion)
	if err != nil {
		return err
	}
	search, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewaySearch)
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
	resp, err := c.ActionGateway().ListToolbeltProviderTools(context.Background(), strings.TrimSpace(c.Args[0]), strings.TrimSpace(c.Args[1]), &godo.ActionGatewayToolbeltProviderOptions{
		Version: strings.TrimSpace(version),
		Search:  strings.TrimSpace(search),
		Page:    page,
		PerPage: perPage,
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayToolbeltTools{Tools: resp.Tools, RawValue: resp})
}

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

func addActionGatewayEndpointsCommands(parent *Command) {
	endpointsCmd := &Command{
		Command: &cobra.Command{
			Use:     "endpoints",
			Aliases: []string{"endpoint"},
			Short:   "Manage Action Gateway endpoints and immutable endpoint versions",
			Long:    `Create, list, search, update, delete, and version Action Gateway endpoints. Named endpoints provide stable MCP URLs whose head version can be updated or promoted without changing client configuration.`,
		},
	}
	parent.AddCommand(endpointsCmd)

	// endpoints list (ls)
	listCmd := CmdBuilder(endpointsCmd, RunActionGatewayEndpointsList, "list",
		"List Action Gateway endpoints",
		`List Action Gateway endpoints with optional filtering by name, actor ID, or owning user ID.`,
		Writer,
		actionGatewaySubNS("endpoints", aliasOpt("ls"), displayerType(&displayers.ActionGatewayEndpoints{}))...,
	)
	AddStringFlag(listCmd, doctl.ArgActionGatewayName, "", "", "Filter endpoints by exact name")
	AddStringFlag(listCmd, doctl.ArgActionGatewayActorID, "", "", "Filter endpoints by actor ID")
	AddStringFlag(listCmd, doctl.ArgActionGatewayOwningUserID, "", "", "Filter endpoints by owning user UUID")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPageSize, "", 50, "Maximum number of endpoints per page")
	AddStringFlag(listCmd, doctl.ArgActionGatewayPageToken, "", "", "Cursor pagination token")
	listCmd.Example = `doctl action-gateway endpoints list
doctl action-gateway endpoints list --actor-id alice@example.com`

	// endpoints search
	searchCmd := CmdBuilder(endpointsCmd, RunActionGatewayEndpointsSearch, "search <query>",
		"Search Action Gateway endpoints",
		`Search Action Gateway endpoints by name, endpoint ID, actor ID, or agent name.`,
		Writer,
		actionGatewaySubNS("endpoints", displayerType(&displayers.ActionGatewayEndpoints{}))...,
	)
	AddStringFlag(searchCmd, doctl.ArgActionGatewayActorID, "", "", "Filter endpoints by actor ID")
	AddStringFlag(searchCmd, doctl.ArgActionGatewayOwningUserID, "", "", "Filter endpoints by owning user UUID")
	AddIntFlag(searchCmd, doctl.ArgActionGatewayPageSize, "", 50, "Maximum number of endpoints per page")
	AddStringFlag(searchCmd, doctl.ArgActionGatewayPageToken, "", "", "Cursor pagination token")
	searchCmd.Example = `  doctl action-gateway endpoints search support-bot`

	// endpoints get
	getCmd := CmdBuilder(endpointsCmd, RunActionGatewayEndpointsGet, "get <endpoint-id>",
		"Get an Action Gateway endpoint",
		`Retrieve an Action Gateway endpoint and its live head version.`,
		Writer,
		actionGatewaySubNS("endpoints", displayerType(&displayers.ActionGatewayEndpoints{}))...,
	)
	getCmd.Example = `  doctl action-gateway endpoints get 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b`

	// endpoints create
	createCmd := CmdBuilder(endpointsCmd, RunActionGatewayEndpointsCreate, "create <name>",
		"Create an Action Gateway endpoint and its initial version",
		`Create a named Action Gateway endpoint and publish its first immutable version atomically.

Omit --tools to enable all catalog tools; pass --empty-tools to enable none, or pass comma-separated/repeatable --tools references (for example exa_web_search or toolbelt:research@1).`,
		Writer,
		actionGatewaySubNS("endpoints", displayerType(&displayers.ActionGatewayEndpoints{}))...,
	)
	addActionGatewayVersionSpecFlags(createCmd)
	AddBoolFlag(createCmd, doctl.ArgActionGatewayDefault, "", false, "Mark this endpoint as the default endpoint")
	AddStringFlag(createCmd, doctl.ArgActionGatewayOwningUserID, "", "", "Assign owning user UUID for the endpoint")
	addActionGatewayInsightsFlags(createCmd)
	createCmd.Example = `doctl action-gateway endpoints create research-bot --actor-id bot@example.com --tools exa_web_search
doctl action-gateway endpoints create locked-bot --actor-id bot@example.com --policy '{"defaultAction":"ask"}'`

	// endpoints update
	updateCmd := CmdBuilder(endpointsCmd, RunActionGatewayEndpointsUpdate, "update <endpoint-id>",
		"Update an Action Gateway endpoint's name or Insights consent",
		`Rename an Action Gateway endpoint, update its Insights telemetry consent flags, or both.`,
		Writer,
		actionGatewaySubNS("endpoints", displayerType(&displayers.ActionGatewayEndpoints{}))...,
	)
	AddStringFlag(updateCmd, doctl.ArgActionGatewayName, "", "", "New endpoint name")
	addActionGatewayInsightsFlags(updateCmd)
	updateCmd.Example = `  doctl action-gateway endpoints update 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b --name research-bot-v2`

	// endpoints delete (rm)
	deleteCmd := CmdBuilder(endpointsCmd, RunActionGatewayEndpointsDelete, "delete <endpoint-id>",
		"Delete an Action Gateway endpoint and all its versions",
		`Delete an Action Gateway endpoint and every immutable version belonging to it.`,
		Writer,
		actionGatewaySubNS("endpoints", aliasOpt("rm"))...,
	)
	AddBoolFlag(deleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete endpoint without confirmation prompt")
	deleteCmd.Example = `  doctl action-gateway endpoints delete 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b --force`

	// endpoints versions subcommand group
	versionsCmd := &Command{
		Command: &cobra.Command{
			Use:     "versions",
			Aliases: []string{"version"},
			Short:   "Manage immutable versions of an Action Gateway endpoint",
			Long:    `List, inspect, publish, promote, or delete immutable Action Gateway endpoint versions.`,
		},
	}
	endpointsCmd.AddCommand(versionsCmd)

	vListCmd := CmdBuilder(versionsCmd, RunActionGatewayEndpointVersionsList, "list <endpoint-id>",
		"List live versions of an Action Gateway endpoint",
		`List an endpoint's live immutable versions ordered by version number descending.`,
		Writer,
		actionGatewaySubNS("endpoints.versions", aliasOpt("ls"), displayerType(&displayers.ActionGatewayEndpointVersions{}))...,
	)
	AddIntFlag(vListCmd, doctl.ArgActionGatewayPageSize, "", 50, "Maximum number of versions per page")
	AddStringFlag(vListCmd, doctl.ArgActionGatewayPageToken, "", "", "Cursor pagination token")
	vListCmd.Example = `  doctl action-gateway endpoints versions list 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b`

	vGetCmd := CmdBuilder(versionsCmd, RunActionGatewayEndpointVersionsGet, "get <version-id>",
		"Get an immutable endpoint version by ID",
		`Retrieve a live endpoint version by its composite public version ID (for example <endpoint-uuid>.v1).`,
		Writer,
		actionGatewaySubNS("endpoints.versions", displayerType(&displayers.ActionGatewayEndpointVersions{}))...,
	)
	vGetCmd.Example = `  doctl action-gateway endpoints versions get 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b.v1`

	vCreateCmd := CmdBuilder(versionsCmd, RunActionGatewayEndpointVersionsCreate, "create <endpoint-id>",
		"Publish a new head version for an Action Gateway endpoint",
		`Publish a new immutable version as the head of an existing Action Gateway endpoint.`,
		Writer,
		actionGatewaySubNS("endpoints.versions", displayerType(&displayers.ActionGatewayEndpointVersions{}))...,
	)
	addActionGatewayVersionSpecFlags(vCreateCmd)
	vCreateCmd.Example = `  doctl action-gateway endpoints versions create 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b --tools exa_web_search,github_list_issues`

	vPromoteCmd := CmdBuilder(versionsCmd, RunActionGatewayEndpointVersionsPromote, "promote <endpoint-id> <version-id>",
		"Promote a prior live version to become the new head version",
		`Copy a live endpoint version's configuration into a new, higher-numbered head version.`,
		Writer,
		actionGatewaySubNS("endpoints.versions", displayerType(&displayers.ActionGatewayEndpointVersions{}))...,
	)
	vPromoteCmd.Example = `  doctl action-gateway endpoints versions promote 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b.v1`

	vDeleteCmd := CmdBuilder(versionsCmd, RunActionGatewayEndpointVersionsDelete, "delete <version-id>",
		"Delete a live immutable endpoint version",
		`Delete a live endpoint version by its composite public version ID.`,
		Writer,
		actionGatewaySubNS("endpoints.versions", aliasOpt("rm"))...,
	)
	AddBoolFlag(vDeleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete endpoint version without confirmation prompt")
	vDeleteCmd.Example = `  doctl action-gateway endpoints versions delete 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b.v1 --force`
}

func addActionGatewayVersionSpecFlags(cmd *Command) {
	AddStringFlag(cmd, doctl.ArgActionGatewayActorID, "", "", "Actor ID bound to this endpoint version")
	AddStringSliceFlag(cmd, doctl.ArgActionGatewayTools, "", nil, "Pinned tool or toolbelt references (omit to allow all tools)")
	AddBoolFlag(cmd, doctl.ArgActionGatewayEmptyTools, "", false, "Explicitly enable zero tools (empty tools list)")
	AddStringFlag(cmd, doctl.ArgActionGatewayPolicy, "", "", "Session policy as inline JSON, @file.json, or - for stdin")
	AddStringFlag(cmd, doctl.ArgActionGatewayPolicyFile, "", "", "Path to a JSON file defining the session policy")
	AddStringFlag(cmd, doctl.ArgActionGatewayConfig, "", "", "Session configuration as inline JSON, @file.json, or - for stdin")
	AddStringFlag(cmd, doctl.ArgActionGatewayConfigFile, "", "", "Path to a JSON file defining session configuration")
	AddStringFlag(cmd, doctl.ArgActionGatewayVPCUUID, "", "", "Bind this endpoint version to a team VPC UUID")
}

func addActionGatewayInsightsFlags(cmd *Command) {
	AddBoolFlag(cmd, doctl.ArgActionGatewayInsightsMetrics, "", false, "Enable or disable Insights metrics telemetry")
	AddBoolFlag(cmd, doctl.ArgActionGatewayInsightsLogs, "", false, "Enable or disable Insights logs telemetry")
	AddBoolFlag(cmd, doctl.ArgActionGatewayInsightsTraces, "", false, "Enable or disable Insights traces telemetry")
}

func readActionGatewayVersionSpec(c *CmdConfig) (*godo.ActionGatewayEndpointVersionSpec, error) {
	actorID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayActorID)
	if err != nil {
		return nil, err
	}
	tools, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayTools)
	if err != nil {
		return nil, err
	}
	emptyTools, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayEmptyTools)
	if err != nil {
		return nil, err
	}
	if emptyTools && len(tools) > 0 {
		return nil, errors.New("cannot specify both --tools and --empty-tools")
	}

	policyInline, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayPolicy)
	if err != nil {
		return nil, err
	}
	policyFile, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayPolicyFile)
	if err != nil {
		return nil, err
	}
	policy, err := loadActionGatewayPolicy(policyInline, policyFile, actionGatewayInReader(c))
	if err != nil {
		return nil, err
	}

	configInline, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayConfig)
	if err != nil {
		return nil, err
	}
	configFile, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayConfigFile)
	if err != nil {
		return nil, err
	}
	cfg, err := loadActionGatewayRawJSON(configInline, configFile, "config", actionGatewayInReader(c))
	if err != nil {
		return nil, err
	}

	vpcUUID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayVPCUUID)
	if err != nil {
		return nil, err
	}

	spec := &godo.ActionGatewayEndpointVersionSpec{
		ActorID: strings.TrimSpace(actorID),
		Policy:  policy,
		Config:  cfg,
	}
	if emptyTools {
		spec.Tools = []string{}
	} else if len(tools) > 0 {
		spec.Tools = tools
	}
	if strings.TrimSpace(vpcUUID) != "" {
		spec.Network = &godo.ActionGatewayEndpointNetwork{VPCUUID: strings.TrimSpace(vpcUUID)}
	}
	return spec, nil
}

// RunActionGatewayEndpointsList executes `doctl action-gateway endpoints list`.
func RunActionGatewayEndpointsList(c *CmdConfig) error {
	name, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayName)
	if err != nil {
		return err
	}
	actorID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayActorID)
	if err != nil {
		return err
	}
	owningUserID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayOwningUserID)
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

	resp, err := c.ActionGateway().ListEndpoints(context.Background(), &godo.ActionGatewayEndpointListOptions{
		Name:         strings.TrimSpace(name),
		ActorID:      strings.TrimSpace(actorID),
		OwningUserID: strings.TrimSpace(owningUserID),
		PageSize:     pageSize,
		PageToken:    strings.TrimSpace(pageToken),
	})
	if err != nil {
		return err
	}
	if err := c.Display(&displayers.ActionGatewayEndpoints{
		Endpoints:     resp.Endpoints,
		NextPageToken: resp.NextPageToken,
		RawValue:      resp,
	}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.NextPageToken != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
	}
	return nil
}

// RunActionGatewayEndpointsSearch executes `doctl action-gateway endpoints search <query>`.
func RunActionGatewayEndpointsSearch(c *CmdConfig) error {
	if len(c.Args) == 0 {
		return errors.New("provide a search query")
	}
	actorID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayActorID)
	if err != nil {
		return err
	}
	owningUserID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayOwningUserID)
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

	resp, err := c.ActionGateway().SearchEndpoints(context.Background(), &godo.ActionGatewayEndpointSearchOptions{
		Query:        strings.TrimSpace(strings.Join(c.Args, " ")),
		ActorID:      strings.TrimSpace(actorID),
		OwningUserID: strings.TrimSpace(owningUserID),
		PageSize:     pageSize,
		PageToken:    strings.TrimSpace(pageToken),
	})
	if err != nil {
		return err
	}
	if err := c.Display(&displayers.ActionGatewayEndpoints{
		Endpoints:     resp.Endpoints,
		NextPageToken: resp.NextPageToken,
		RawValue:      resp,
	}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.NextPageToken != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
	}
	return nil
}

// RunActionGatewayEndpointsGet executes `doctl action-gateway endpoints get <endpoint-id>`.
func RunActionGatewayEndpointsGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	resp, err := c.ActionGateway().GetEndpoint(context.Background(), strings.TrimSpace(c.Args[0]))
	if err != nil {
		return err
	}
	var eps []godo.ActionGatewayEndpoint
	if resp.Endpoint != nil {
		eps = append(eps, *resp.Endpoint)
	}
	return c.Display(&displayers.ActionGatewayEndpoints{Endpoints: eps, RawValue: resp})
}

// RunActionGatewayEndpointsCreate executes `doctl action-gateway endpoints create <name>`.
func RunActionGatewayEndpointsCreate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	spec, err := readActionGatewayVersionSpec(c)
	if err != nil {
		return err
	}
	isDefault, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayDefault)
	if err != nil {
		return err
	}
	owningUserID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayOwningUserID)
	if err != nil {
		return err
	}
	insights, err := readActionGatewayInsightsFlags(c)
	if err != nil {
		return err
	}

	resp, err := c.ActionGateway().CreateEndpoint(context.Background(), &godo.ActionGatewayEndpointCreateRequest{
		Name:         strings.TrimSpace(c.Args[0]),
		Version:      spec,
		Insights:     insights,
		OwningUserID: strings.TrimSpace(owningUserID),
		IsDefault:    isDefault,
	})
	if err != nil {
		return err
	}
	var eps []godo.ActionGatewayEndpoint
	if resp.Endpoint != nil {
		ep := *resp.Endpoint
		if ep.MCPURL == "" {
			ep.MCPURL = resp.MCPURL
		}
		if ep.HeadVersion == nil && resp.Version != nil {
			ep.HeadVersion = resp.Version
		}
		eps = append(eps, ep)
	}
	return c.Display(&displayers.ActionGatewayEndpoints{Endpoints: eps, RawValue: resp})
}

// RunActionGatewayEndpointsUpdate executes `doctl action-gateway endpoints update <endpoint-id>`.
func RunActionGatewayEndpointsUpdate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	name, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayName)
	if err != nil {
		return err
	}
	insights, err := readActionGatewayInsightsFlags(c)
	if err != nil {
		return err
	}
	name = strings.TrimSpace(name)
	if name == "" && insights == nil {
		return errors.New("specify --name and/or at least one --insights-* flag to update")
	}

	resp, err := c.ActionGateway().UpdateEndpoint(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayEndpointUpdateRequest{
		Name:     name,
		Insights: insights,
	})
	if err != nil {
		return err
	}
	var eps []godo.ActionGatewayEndpoint
	if resp.Endpoint != nil {
		eps = append(eps, *resp.Endpoint)
	}
	return c.Display(&displayers.ActionGatewayEndpoints{Endpoints: eps, RawValue: resp})
}

// RunActionGatewayEndpointsDelete executes `doctl action-gateway endpoints delete <endpoint-id>`.
func RunActionGatewayEndpointsDelete(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Action Gateway endpoint", 1); err != nil {
		return err
	}
	return c.ActionGateway().DeleteEndpoint(context.Background(), strings.TrimSpace(c.Args[0]))
}

// RunActionGatewayEndpointVersionsList executes `doctl action-gateway endpoints versions list <endpoint-id>`.
func RunActionGatewayEndpointVersionsList(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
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
	resp, err := c.ActionGateway().ListEndpointVersions(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayCursorOptions{
		PageSize:  pageSize,
		PageToken: strings.TrimSpace(pageToken),
	})
	if err != nil {
		return err
	}
	if err := c.Display(&displayers.ActionGatewayEndpointVersions{Versions: resp.Versions, RawValue: resp}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.NextPageToken != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
	}
	return nil
}

// RunActionGatewayEndpointVersionsGet executes `doctl action-gateway endpoints versions get <version-id>`.
func RunActionGatewayEndpointVersionsGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	resp, err := c.ActionGateway().GetEndpointVersion(context.Background(), strings.TrimSpace(c.Args[0]))
	if err != nil {
		return err
	}
	var versions []godo.ActionGatewayEndpointVersion
	if resp.Version != nil {
		versions = append(versions, *resp.Version)
	}
	return c.Display(&displayers.ActionGatewayEndpointVersions{Versions: versions, RawValue: resp})
}

// RunActionGatewayEndpointVersionsCreate executes `doctl action-gateway endpoints versions create <endpoint-id>`.
func RunActionGatewayEndpointVersionsCreate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	spec, err := readActionGatewayVersionSpec(c)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().CreateEndpointVersion(context.Background(), strings.TrimSpace(c.Args[0]), spec)
	if err != nil {
		return err
	}
	var versions []godo.ActionGatewayEndpointVersion
	if resp.Version != nil {
		v := *resp.Version
		if v.MCPURL == "" {
			v.MCPURL = resp.VersionMCPURL
		}
		versions = append(versions, v)
	}
	return c.Display(&displayers.ActionGatewayEndpointVersions{Versions: versions, RawValue: resp})
}

// RunActionGatewayEndpointVersionsPromote executes `doctl action-gateway endpoints versions promote <endpoint-id> <version-id>`.
func RunActionGatewayEndpointVersionsPromote(c *CmdConfig) error {
	if len(c.Args) != 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	resp, err := c.ActionGateway().PromoteEndpointVersion(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayEndpointPromotionRequest{
		VersionID: strings.TrimSpace(c.Args[1]),
	})
	if err != nil {
		return err
	}
	var versions []godo.ActionGatewayEndpointVersion
	if resp.Version != nil {
		v := *resp.Version
		if v.MCPURL == "" {
			v.MCPURL = resp.VersionMCPURL
		}
		versions = append(versions, v)
	}
	return c.Display(&displayers.ActionGatewayEndpointVersions{Versions: versions, RawValue: resp})
}

// RunActionGatewayEndpointVersionsDelete executes `doctl action-gateway endpoints versions delete <version-id>`.
func RunActionGatewayEndpointVersionsDelete(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Action Gateway endpoint version", 1); err != nil {
		return err
	}
	return c.ActionGateway().DeleteEndpointVersion(context.Background(), strings.TrimSpace(c.Args[0]))
}

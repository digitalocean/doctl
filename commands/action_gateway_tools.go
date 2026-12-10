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
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

func addActionGatewayToolsCommands(parent *Command) {
	toolsCmd := &Command{
		Command: &cobra.Command{
			Use:     "tools",
			Aliases: []string{"tool"},
			Short:   "Browse and inspect Action Gateway catalog tools, providers, versions, and health",
			Long:    `Browse the Action Gateway tool catalog, inspect tool input/output JSON Schemas, list toolkits and providers, inspect released tool versions, and view provider or tool health metrics.`,
		},
	}
	parent.AddCommand(toolsCmd)

	// tools list (ls)
	listCmd := CmdBuilder(toolsCmd, RunActionGatewayToolsList, "list",
		"List catalog tools or tools available on an endpoint or session",
		`List tools from the Action Gateway catalog (GET /v2/action-gateway/tools).

Pass --default-endpoint, --endpoint-id, or --session-id to instead list callable tools from the data plane (GET /tools) for that target.`,
		Writer,
		actionGatewaySubNS("tools", aliasOpt("ls"), displayerType(&displayers.ActionGatewayTools{}))...,
	)
	AddStringFlag(listCmd, doctl.ArgActionGatewayToolkitID, "", "", "Filter catalog tools by toolkit ID")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPage, "", 1, "Page number for catalog pagination")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPerPage, "", 50, "Items per page for catalog pagination")
	AddBoolFlag(listCmd, doctl.ArgActionGatewayDefaultEndpoint, "", false, "List callable tools from your default data-plane endpoint (GET /tools)")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPageSize, "", 0, "Page size for data-plane cursor pagination")
	AddStringFlag(listCmd, doctl.ArgActionGatewayPageToken, "", "", "Cursor token for data-plane pagination")
	addActionGatewayTargetFlags(listCmd, false)
	listCmd.Example = `doctl action-gateway tools list
doctl action-gateway tools list --toolkit-id exa
doctl action-gateway tools list --default-endpoint`

	// tools inspect (get, schema)
	inspectCmd := CmdBuilder(toolsCmd, RunActionGatewayToolsInspect, "inspect <tool-slug>",
		"Inspect a tool's schema, auth requirements, and metadata",
		`Inspect a tool's input and output JSON Schemas, version, auth requirements, risk classification, and annotations.

By default this looks up the tool in the Action Gateway catalog. Pass --default-endpoint, --endpoint-id, or --session-id to inspect the exact tool schema bound to a data-plane target (including any configured output view).`,
		Writer,
		actionGatewaySubNS("tools", aliasOpt("get", "schema"))...,
	)
	AddStringFlag(inspectCmd, doctl.ArgActionGatewayToolkitID, "", "", "Narrow catalog lookup to a specific toolkit ID")
	AddBoolFlag(inspectCmd, doctl.ArgActionGatewayDefaultEndpoint, "", false, "Inspect the tool schema from your default data-plane endpoint")
	addActionGatewayTargetFlags(inspectCmd, false)
	inspectCmd.Example = `doctl action-gateway tools inspect exa_web_search
doctl action-gateway tools inspect exa_web_search --default-endpoint
doctl action-gateway tools inspect exa_web_search -o json`

	// tools search (catalog keyword search)
	searchCmd := CmdBuilder(toolsCmd, RunActionGatewayToolsSearch, "search [query...]",
		"Search the Action Gateway tool catalog by keyword",
		`Search the Action Gateway tool catalog (GET /v2/action-gateway/tools/search) by keyword, provider, or toolbelt.

For natural-language semantic search against your live endpoint, use `+"`doctl action-gateway search`"+`.`,
		Writer,
		actionGatewaySubNS("tools", displayerType(&displayers.ActionGatewayToolSearchResults{}))...,
	)
	AddStringSliceFlag(searchCmd, doctl.ArgActionGatewayProvider, "", nil, "Filter results by provider (comma-separated or repeatable)")
	AddStringFlag(searchCmd, doctl.ArgActionGatewayToolbelt, "", "", "Filter results to tools belonging to a toolbelt")
	AddIntFlag(searchCmd, doctl.ArgActionGatewayPageSize, "", 25, "Maximum number of results per page")
	AddStringFlag(searchCmd, doctl.ArgActionGatewayPageToken, "", "", "Pagination cursor token from a previous search")
	searchCmd.Example = `doctl action-gateway tools search web search
doctl action-gateway tools search issue --provider github --page-size 10`

	// tools versions
	versionsCmd := CmdBuilder(toolsCmd, RunActionGatewayToolsVersions, "versions <tool-slug>",
		"List released versions and breaking changes for a catalog tool",
		`List released versions of a catalog tool, newest first, along with breaking-change metadata (GET /v2/action-gateway/tools/<slug>/versions).`,
		Writer,
		actionGatewaySubNS("tools", displayerType(&displayers.ActionGatewayToolVersions{}))...,
	)
	AddIntFlag(versionsCmd, doctl.ArgActionGatewayPageSize, "", 25, "Maximum number of versions per page")
	AddStringFlag(versionsCmd, doctl.ArgActionGatewayPageToken, "", "", "Pagination cursor token")
	versionsCmd.Example = `  doctl action-gateway tools versions exa_web_search`

	// tools toolkits
	toolkitsCmd := CmdBuilder(toolsCmd, RunActionGatewayToolsToolkits, "toolkits",
		"List Action Gateway catalog toolkits",
		`List all toolkits in the Action Gateway tool catalog (GET /v2/action-gateway/tools/toolkits).`,
		Writer,
		actionGatewaySubNS("tools", displayerType(&displayers.ActionGatewayToolkits{}))...,
	)
	toolkitsCmd.Example = `  doctl action-gateway tools toolkits`

	// tools providers
	providersCmd := CmdBuilder(toolsCmd, RunActionGatewayToolsProviders, "providers",
		"List or search Action Gateway tool providers",
		`List available Action Gateway tool providers, their supported authentication types, and required connection parameters. Pass --query to search providers.`,
		Writer,
		actionGatewaySubNS("tools", displayerType(&displayers.ActionGatewayProviders{}))...,
	)
	AddStringFlag(providersCmd, doctl.ArgActionGatewayQuery, "", "", "Filter providers by search query")
	AddIntFlag(providersCmd, doctl.ArgActionGatewayPageSize, "", 50, "Maximum number of providers per page (when using --query)")
	AddStringFlag(providersCmd, doctl.ArgActionGatewayPageToken, "", "", "Pagination cursor token (when using --query)")
	providersCmd.Example = `doctl action-gateway tools providers
doctl action-gateway tools providers --query github`

	// tools health
	healthCmd := CmdBuilder(toolsCmd, RunActionGatewayToolsHealth, "health [tool-slug]",
		"Inspect Action Gateway provider or tool health metrics",
		`Inspect measured uptime and latency metrics for Action Gateway tools or providers.

Pass a <tool-slug> argument to inspect one tool's health (with optional --include-history), pass --providers to list provider-level health, or omit both to list tool-level health.`,
		Writer,
		actionGatewaySubNS("tools", displayerType(&displayers.ActionGatewayToolHealth{}))...,
	)
	AddBoolFlag(healthCmd, doctl.ArgActionGatewayProviders, "", false, "List provider-level health snapshots instead of tool-level health")
	AddStringFlag(healthCmd, doctl.ArgActionGatewayProvider, "", "", "Filter health snapshots by provider")
	AddStringFlag(healthCmd, doctl.ArgActionGatewayWindow, "", "", "Sampling window (for example: 1h, 24h, 7d)")
	AddBoolFlag(healthCmd, doctl.ArgActionGatewayIncludeHistory, "", false, "Include historical buckets when querying a single tool")
	AddIntFlag(healthCmd, doctl.ArgActionGatewayPage, "", 1, "Page number for pagination")
	AddIntFlag(healthCmd, doctl.ArgActionGatewayPerPage, "", 50, "Items per page for pagination")
	healthCmd.Example = `doctl action-gateway tools health
doctl action-gateway tools health --providers
doctl action-gateway tools health exa_web_search --window 24h --include-history`
}

// RunActionGatewayToolsList executes `doctl action-gateway tools list`.
func RunActionGatewayToolsList(c *CmdConfig) error {
	useDefault, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayDefaultEndpoint)
	if err != nil {
		return err
	}
	target, err := readActionGatewayTarget(c, false)
	if err != nil {
		return err
	}

	if useDefault || target.EndpointID != "" || target.SessionID != "" || target.ActorID != "" || target.BaseURL != "" {
		pageSize, err := c.Doit.GetInt(c.NS, doctl.ArgActionGatewayPageSize)
		if err != nil {
			return err
		}
		pageToken, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayPageToken)
		if err != nil {
			return err
		}
		resp, err := c.ActionGateway().ListDataPlaneTools(context.Background(), target, &do.ActionGatewayDataPlaneListToolsOptions{
			PageSize:  pageSize,
			PageToken: strings.TrimSpace(pageToken),
		})
		if err != nil {
			return formatActionGatewayDataPlaneErr(err)
		}
		if err := c.Display(&displayers.ActionGatewayDataPlaneTools{Response: resp}); err != nil {
			return err
		}
		if !actionGatewayIsJSON() && resp.NextPageToken != "" {
			fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
		}
		return nil
	}

	toolkitID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayToolkitID)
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
	resp, err := c.ActionGateway().ListTools(context.Background(), &godo.ActionGatewayToolListOptions{
		ToolkitID: strings.TrimSpace(toolkitID),
		Page:      page,
		PerPage:   perPage,
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayTools{Response: resp})
}

// RunActionGatewayToolsInspect executes `doctl action-gateway tools inspect <tool-slug>`.
func RunActionGatewayToolsInspect(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	slug := strings.TrimSpace(c.Args[0])
	if slug == "" {
		return errors.New("tool slug cannot be empty")
	}

	useDefault, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayDefaultEndpoint)
	if err != nil {
		return err
	}
	target, err := readActionGatewayTarget(c, false)
	if err != nil {
		return err
	}

	if useDefault || target.EndpointID != "" || target.SessionID != "" || target.ActorID != "" || target.BaseURL != "" {
		return runActionGatewayInspectTool(c, slug, target)
	}

	toolkitID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayToolkitID)
	if err != nil {
		return err
	}

	return inspectCatalogTool(c, slug, strings.TrimSpace(toolkitID))
}

func inspectCatalogTool(c *CmdConfig, slug, toolkitID string) error {
	svc := c.ActionGateway()

	if toolkitID != "" {
		found, err := findCatalogToolInToolkit(c, svc, slug, toolkitID, 20)
		if err != nil {
			return err
		}
		if found {
			return nil
		}
		return fmt.Errorf("tool %q not found in toolkit %q", slug, toolkitID)
	}

	// Fast path: catalog tool slugs are prefixed with "<toolkit>_" (for example
	// "exa_web_search", "github_github_get_user", "tinyfish-mcp_search").
	// Scoping ListTools by that prefix avoids paging through 36,000+ tools.
	triedToolkits := map[string]bool{}
	if idx := strings.IndexByte(slug, '_'); idx > 0 {
		prefix := slug[:idx]
		triedToolkits[prefix] = true
		found, err := findCatalogToolInToolkit(c, svc, slug, prefix, 10)
		if err != nil {
			return err
		}
		if found {
			return nil
		}
	}

	// Second path: use catalog search to resolve the tool's provider/toolkit,
	// then fetch its full definition (with schemas) from that toolkit.
	searchResp, err := svc.SearchTools(context.Background(), &godo.ActionGatewayToolSearchOptions{
		Query:    slug,
		PageSize: 25,
	})
	if err == nil && searchResp != nil {
		var matchedSummary *godo.ActionGatewayToolSearchResult
		for i := range searchResp.Tools {
			hit := &searchResp.Tools[i]
			if strings.EqualFold(hit.ToolSlug, slug) {
				matchedSummary = hit
				break
			}
		}
		if matchedSummary != nil {
			if prov := strings.TrimSpace(matchedSummary.Provider); prov != "" && !triedToolkits[prov] {
				triedToolkits[prov] = true
				found, findErr := findCatalogToolInToolkit(c, svc, slug, prov, 10)
				if findErr != nil {
					return findErr
				}
				if found {
					return nil
				}
			}
			versionStr := ""
			if matchedSummary.Version > 0 {
				versionStr = fmt.Sprintf("v%d", matchedSummary.Version)
			}
			return printCatalogToolSummary(c, &godo.ActionGatewayTool{
				Name:        matchedSummary.Name,
				ToolSlug:    matchedSummary.ToolSlug,
				ToolkitID:   matchedSummary.Provider,
				Version:     versionStr,
				Title:       matchedSummary.Title,
				Description: matchedSummary.Description,
			})
		}
	}

	// Final fallback: scan unscoped catalog pages.
	found, err := findCatalogToolInToolkit(c, svc, slug, "", 20)
	if err != nil {
		return err
	}
	if found {
		return nil
	}

	return fmt.Errorf("tool %q not found in catalog", slug)
}

func findCatalogToolInToolkit(c *CmdConfig, svc do.ActionGatewayService, slug, toolkitID string, maxPages int) (bool, error) {
	const perPage = 100
	for page := 1; page <= maxPages; page++ {
		resp, err := svc.ListTools(context.Background(), &godo.ActionGatewayToolListOptions{
			ToolkitID: toolkitID,
			Page:      page,
			PerPage:   perPage,
		})
		if err != nil {
			return false, err
		}
		for i := range resp.Definitions {
			def := resp.Definitions[i]
			if strings.EqualFold(def.ToolSlug, slug) || strings.EqualFold(def.Name, slug) {
				return true, printCatalogToolDefinition(c, &def)
			}
		}
		for i := range resp.Tools {
			tool := resp.Tools[i]
			if strings.EqualFold(tool.ToolSlug, slug) || strings.EqualFold(tool.Name, slug) {
				return true, printCatalogToolSummary(c, &tool)
			}
		}
		if resp.Pagination == nil || page*perPage >= resp.Pagination.Total || (len(resp.Tools) == 0 && len(resp.Definitions) == 0) {
			break
		}
	}
	return false, nil
}

// runActionGatewayInspectTool inspects a tool from the data plane (used by both
// `tools inspect --default-endpoint/--endpoint-id/--session-id` and `invoke --get-schema`).
func runActionGatewayInspectTool(c *CmdConfig, slug string, target do.ActionGatewayDataPlaneTarget) error {
	svc := c.ActionGateway()
	pageToken := ""
	const maxPages = 20
	for page := 0; page < maxPages; page++ {
		resp, err := svc.ListDataPlaneTools(context.Background(), target, &do.ActionGatewayDataPlaneListToolsOptions{
			PageSize:  100,
			PageToken: pageToken,
		})
		if err != nil {
			return formatActionGatewayDataPlaneErr(err)
		}
		for i := range resp.Tools {
			if strings.EqualFold(resp.Tools[i].Name, slug) {
				return printDataPlaneTool(c, &resp.Tools[i])
			}
		}
		if resp.NextPageToken == "" || resp.NextPageToken == pageToken {
			break
		}
		pageToken = resp.NextPageToken
	}

	// Default and meta-tool endpoints only expose action_search/action_invoke/action_code
	// in GET /tools while allowing any catalog tool to be invoked by slug. Fall back to
	// the catalog definition when the tool is not preloaded on the endpoint.
	if err := inspectCatalogTool(c, slug, ""); err == nil {
		return nil
	}

	return fmt.Errorf("tool %q not found on the targeted Action Gateway endpoint or catalog", slug)
}

func printDataPlaneTool(c *CmdConfig, tool *do.ActionGatewayDataPlaneTool) error {
	if actionGatewayIsJSON() {
		return writeActionGatewayJSON(c.Out, tool)
	}
	fmt.Fprintf(c.Out, "Name:           %s\n", tool.Name)
	if tool.Title != "" {
		fmt.Fprintf(c.Out, "Title:          %s\n", tool.Title)
	}
	if tool.Version != "" {
		fmt.Fprintf(c.Out, "Version:        %s\n", tool.Version)
	}
	fmt.Fprintf(c.Out, "Parallelizable: %t\n", tool.Parallelizable)
	if tool.Description != "" {
		fmt.Fprintf(c.Out, "Description:    %s\n", tool.Description)
	}
	if tool.Annotations != nil {
		fmt.Fprintf(c.Out, "Annotations:    read_only=%t destructive=%t idempotent=%t open_world=%t\n",
			tool.Annotations.ReadOnlyHint,
			tool.Annotations.DestructiveHint,
			tool.Annotations.IdempotentHint,
			tool.Annotations.OpenWorldHint,
		)
	}
	if len(tool.InputSchema) > 0 {
		fmt.Fprintf(c.Out, "\nInput Schema:\n%s\n", formatPrettyJSON(tool.InputSchema))
	}
	if len(tool.OutputSchema) > 0 {
		fmt.Fprintf(c.Out, "\nOutput Schema:\n%s\n", formatPrettyJSON(tool.OutputSchema))
	}
	return nil
}

func printCatalogToolDefinition(c *CmdConfig, def *godo.ActionGatewayToolDefinition) error {
	if actionGatewayIsJSON() {
		return writeActionGatewayJSON(c.Out, def)
	}
	slug := def.ToolSlug
	if slug == "" {
		slug = def.Name
	}
	fmt.Fprintf(c.Out, "Slug:           %s\n", slug)
	if def.Title != "" {
		fmt.Fprintf(c.Out, "Title:          %s\n", def.Title)
	}
	if def.ToolkitID != "" {
		fmt.Fprintf(c.Out, "Toolkit:        %s\n", def.ToolkitID)
	}
	if def.Version != "" {
		fmt.Fprintf(c.Out, "Version:        %s\n", def.Version)
	}
	if def.Status != "" {
		fmt.Fprintf(c.Out, "Status:         %s\n", def.Status)
	}
	fmt.Fprintf(c.Out, "Parallelizable: %t\n", def.Parallelizable)
	if def.Auth != nil {
		if def.Auth.Provider != "" {
			fmt.Fprintf(c.Out, "Provider:       %s\n", def.Auth.Provider)
		}
		if len(def.Auth.Modes) > 0 {
			fmt.Fprintf(c.Out, "Auth Modes:     %s\n", strings.Join(def.Auth.Modes, ", "))
		}
		if len(def.Auth.Scopes) > 0 {
			fmt.Fprintf(c.Out, "Scopes:         %s\n", strings.Join(def.Auth.Scopes, ", "))
		}
	}
	if def.Classification != nil {
		fmt.Fprintf(c.Out, "Classification: operation=%s risk=%s\n", def.Classification.Operation, def.Classification.Risk)
	}
	if def.Description != "" {
		fmt.Fprintf(c.Out, "Description:    %s\n", def.Description)
	}
	if len(def.InputSchema) > 0 {
		fmt.Fprintf(c.Out, "\nInput Schema:\n%s\n", formatPrettyJSON(def.InputSchema))
	}
	if len(def.OutputSchema) > 0 {
		fmt.Fprintf(c.Out, "\nOutput Schema:\n%s\n", formatPrettyJSON(def.OutputSchema))
	}
	return nil
}

func printCatalogToolSummary(c *CmdConfig, tool *godo.ActionGatewayTool) error {
	if actionGatewayIsJSON() {
		return writeActionGatewayJSON(c.Out, tool)
	}
	slug := tool.ToolSlug
	if slug == "" {
		slug = tool.Name
	}
	fmt.Fprintf(c.Out, "Slug:           %s\n", slug)
	if tool.Title != "" {
		fmt.Fprintf(c.Out, "Title:          %s\n", tool.Title)
	}
	if tool.ToolkitID != "" {
		fmt.Fprintf(c.Out, "Toolkit:        %s\n", tool.ToolkitID)
	}
	if tool.Version != "" {
		fmt.Fprintf(c.Out, "Version:        %s\n", tool.Version)
	}
	fmt.Fprintf(c.Out, "Parallelizable: %t\n", tool.Parallelizable)
	if tool.Description != "" {
		fmt.Fprintf(c.Out, "Description:    %s\n", tool.Description)
	}
	if len(tool.InputSchema) > 0 {
		fmt.Fprintf(c.Out, "\nInput Schema:\n%s\n", formatPrettyJSON(tool.InputSchema))
	}
	if len(tool.OutputSchema) > 0 {
		fmt.Fprintf(c.Out, "\nOutput Schema:\n%s\n", formatPrettyJSON(tool.OutputSchema))
	}
	return nil
}

// RunActionGatewayToolsSearch executes `doctl action-gateway tools search`.
func RunActionGatewayToolsSearch(c *CmdConfig) error {
	providers, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayProvider)
	if err != nil {
		return err
	}
	toolbelt, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayToolbelt)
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

	query := strings.TrimSpace(strings.Join(c.Args, " "))
	resp, err := c.ActionGateway().SearchTools(context.Background(), &godo.ActionGatewayToolSearchOptions{
		Query:     query,
		Providers: providers,
		Toolbelt:  strings.TrimSpace(toolbelt),
		PageSize:  pageSize,
		PageToken: strings.TrimSpace(pageToken),
	})
	if err != nil {
		return err
	}
	if err := c.Display(&displayers.ActionGatewayToolSearchResults{Response: resp}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.NextPageToken != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
	}
	return nil
}

// RunActionGatewayToolsVersions executes `doctl action-gateway tools versions <tool-slug>`.
func RunActionGatewayToolsVersions(c *CmdConfig) error {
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
	resp, err := c.ActionGateway().ListToolVersions(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayCursorOptions{
		PageSize:  pageSize,
		PageToken: strings.TrimSpace(pageToken),
	})
	if err != nil {
		return err
	}
	if err := c.Display(&displayers.ActionGatewayToolVersions{Response: resp}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.NextPageToken != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
	}
	return nil
}

// RunActionGatewayToolsToolkits executes `doctl action-gateway tools toolkits`.
func RunActionGatewayToolsToolkits(c *CmdConfig) error {
	resp, err := c.ActionGateway().ListToolkits(context.Background())
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayToolkits{Response: resp})
}

// RunActionGatewayToolsProviders executes `doctl action-gateway tools providers`.
func RunActionGatewayToolsProviders(c *CmdConfig) error {
	query, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayQuery)
	if err != nil {
		return err
	}
	query = strings.TrimSpace(query)
	if query != "" {
		pageSize, err := c.Doit.GetInt(c.NS, doctl.ArgActionGatewayPageSize)
		if err != nil {
			return err
		}
		pageToken, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayPageToken)
		if err != nil {
			return err
		}
		resp, err := c.ActionGateway().SearchProviders(context.Background(), &godo.ActionGatewayProviderSearchOptions{
			Query:     query,
			PageSize:  pageSize,
			PageToken: strings.TrimSpace(pageToken),
		})
		if err != nil {
			return err
		}
		if err := c.Display(&displayers.ActionGatewayProviders{
			Providers:     resp.Providers,
			NextPageToken: resp.NextPageToken,
		}); err != nil {
			return err
		}
		if !actionGatewayIsJSON() && resp.NextPageToken != "" {
			fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
		}
		return nil
	}

	resp, err := c.ActionGateway().ListProviders(context.Background())
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayProviders{Providers: resp.Providers})
}

// RunActionGatewayToolsHealth executes `doctl action-gateway tools health [tool-slug]`.
func RunActionGatewayToolsHealth(c *CmdConfig) error {
	byProviders, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayProviders)
	if err != nil {
		return err
	}
	provider, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayProvider)
	if err != nil {
		return err
	}
	window, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayWindow)
	if err != nil {
		return err
	}
	includeHistory, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayIncludeHistory)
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

	if len(c.Args) > 1 {
		return errors.New("expected at most one <tool-slug> argument")
	}

	if len(c.Args) == 1 {
		if byProviders {
			return errors.New("cannot combine --providers with a <tool-slug> argument")
		}
		resp, err := c.ActionGateway().GetToolHealth(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayToolHealthOptions{
			Window:         strings.TrimSpace(window),
			IncludeHistory: includeHistory,
		})
		if err != nil {
			return err
		}
		var tools []godo.ActionGatewayToolHealth
		if resp.Tool != nil {
			tools = append(tools, *resp.Tool)
		}
		if err := c.Display(&displayers.ActionGatewayToolHealth{Tools: tools, RawValue: resp}); err != nil {
			return err
		}
		if !actionGatewayIsJSON() && includeHistory && resp.History != nil && len(resp.History.Points) > 0 {
			b, err := json.MarshalIndent(resp.History, "", "  ")
			if err == nil {
				fmt.Fprintf(c.Out, "\nHistory (%s):\n%s\n", resp.History.Resolution, string(b))
			}
		}
		return nil
	}

	opts := &godo.ActionGatewayHealthOptions{
		Provider: strings.TrimSpace(provider),
		Window:   strings.TrimSpace(window),
		Page:     page,
		PerPage:  perPage,
	}

	if byProviders {
		resp, err := c.ActionGateway().ListProviderHealth(context.Background(), opts)
		if err != nil {
			return err
		}
		return c.Display(&displayers.ActionGatewayProviderHealth{Response: resp})
	}

	resp, err := c.ActionGateway().ListToolHealth(context.Background(), opts)
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayToolHealth{Tools: resp.Tools, RawValue: resp})
}

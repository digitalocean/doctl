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
	"io"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

func addActionGatewayMCPServersCommands(parent *Command) {
	srvCmd := &Command{
		Command: &cobra.Command{
			Use:     "mcp-servers",
			Aliases: []string{"mcp-server"},
			Short:   "Manage custom MCP servers registered with Action Gateway",
			Long:    `Register, list, inspect, update, resync, and delete custom MCP servers and choose which discovered tools are enabled in your team's catalog.`,
		},
	}
	parent.AddCommand(srvCmd)

	listCmd := CmdBuilder(srvCmd, RunActionGatewayMCPServersList, "list",
		"List registered Action Gateway MCP servers",
		`List all custom MCP servers registered with Action Gateway.`,
		Writer,
		actionGatewaySubNS("mcp-servers", aliasOpt("ls"), displayerType(&displayers.ActionGatewayMCPServers{}))...,
	)
	listCmd.Example = `doctl action-gateway mcp-servers list`

	getCmd := CmdBuilder(srvCmd, RunActionGatewayMCPServersGet, "get <server-ref>",
		"Get a registered Action Gateway MCP server",
		`Retrieve metadata and sync status for a registered MCP server.`,
		Writer,
		actionGatewaySubNS("mcp-servers", displayerType(&displayers.ActionGatewayMCPServers{}))...,
	)
	getCmd.Example = `doctl action-gateway mcp-servers get team-docs`

	createCmd := CmdBuilder(srvCmd, RunActionGatewayMCPServersCreate, "create <server-ref>",
		"Register a custom MCP server with Action Gateway",
		`Register an external or VPC-hosted MCP server so its tools can be discovered and called through Action Gateway.`,
		Writer,
		actionGatewaySubNS("mcp-servers", displayerType(&displayers.ActionGatewayMCPServers{}))...,
	)
	AddStringFlag(createCmd, doctl.ArgActionGatewayEndpoint, "", "", "MCP server endpoint URL", requiredOpt())
	AddStringFlag(createCmd, doctl.ArgActionGatewayTransport, "", "", "MCP transport protocol (for example: streamable_http, sse)")
	AddStringFlag(createCmd, doctl.ArgActionGatewayDescription, "", "", "Human-readable description of the MCP server")
	AddStringFlag(createCmd, doctl.ArgActionGatewayCredentialSource, "", "", "Credential source mode (for example: none, team_secret, connection)")
	AddStringFlag(createCmd, doctl.ArgActionGatewayCredentialRef, "", "", "Credential reference identifier")
	AddStringFlag(createCmd, doctl.ArgActionGatewayAPIKey, "", "", "API key for authenticating to the MCP server (prefer --api-key-stdin to avoid shell history)")
	AddBoolFlag(createCmd, doctl.ArgActionGatewayAPIKeyStdin, "", false, "Read the API key from stdin")
	AddStringFlag(createCmd, doctl.ArgActionGatewayOAuthClientID, "", "", "OAuth client ID")
	AddStringFlag(createCmd, doctl.ArgActionGatewayOAuthClientSecret, "", "", "OAuth client secret")
	AddStringFlag(createCmd, doctl.ArgActionGatewayOAuthAuthorizeURL, "", "", "OAuth authorize URL")
	AddStringFlag(createCmd, doctl.ArgActionGatewayOAuthTokenURL, "", "", "OAuth token URL")
	AddStringSliceFlag(createCmd, doctl.ArgActionGatewayOAuthScopes, "", nil, "OAuth scopes (comma-separated or repeatable)")
	AddStringFlag(createCmd, doctl.ArgActionGatewayOAuthTTL, "", "", "OAuth authorization TTL in seconds")
	createCmd.Example = `doctl action-gateway mcp-servers create team-docs --endpoint https://mcp.example.com/mcp --transport streamable_http`

	updateCmd := CmdBuilder(srvCmd, RunActionGatewayMCPServersUpdate, "update <server-ref>",
		"Update a registered MCP server's description",
		`Update the description of a registered Action Gateway MCP server.`,
		Writer,
		actionGatewaySubNS("mcp-servers", displayerType(&displayers.ActionGatewayMCPServers{}))...,
	)
	AddStringFlag(updateCmd, doctl.ArgActionGatewayDescription, "", "", "Updated server description", requiredOpt())
	updateCmd.Example = `doctl action-gateway mcp-servers update team-docs --description "Team documentation MCP"`

	deleteCmd := CmdBuilder(srvCmd, RunActionGatewayMCPServersDelete, "delete <server-ref>",
		"Unregister an Action Gateway MCP server",
		`Unregister an MCP server from Action Gateway.`,
		Writer,
		actionGatewaySubNS("mcp-servers", aliasOpt("rm"))...,
	)
	AddBoolFlag(deleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete MCP server without confirmation prompt")
	deleteCmd.Example = `doctl action-gateway mcp-servers delete team-docs --force`

	resyncCmd := CmdBuilder(srvCmd, RunActionGatewayMCPServersResync, "resync <server-ref>",
		"Resync tools discovered from a registered MCP server",
		`Refresh the discovered tool list for a registered MCP server. If OAuth consent is required, prints the authorization URL and verification code.`,
		Writer,
		actionGatewaySubNS("mcp-servers", displayerType(&displayers.ActionGatewayMCPServerTools{}))...,
	)
	AddStringFlag(resyncCmd, doctl.ArgActionGatewayUserID, "", "", "Optional end-user ID context for resync")
	resyncCmd.Example = `doctl action-gateway mcp-servers resync team-docs`

	toolsCmd := CmdBuilder(srvCmd, RunActionGatewayMCPServersTools, "tools <server-ref>",
		"List tools discovered on a registered MCP server",
		`List discovered tools and their enabled/quarantined state for a registered MCP server.`,
		Writer,
		actionGatewaySubNS("mcp-servers", displayerType(&displayers.ActionGatewayMCPServerTools{}))...,
	)
	toolsCmd.Example = `doctl action-gateway mcp-servers tools team-docs`

	setToolsCmd := CmdBuilder(srvCmd, RunActionGatewayMCPServersSetTools, "set-tools <server-ref>",
		"Select which discovered tools are enabled for a registered MCP server",
		`Replace the set of enabled discovered tools for a registered MCP server.`,
		Writer,
		actionGatewaySubNS("mcp-servers", displayerType(&displayers.ActionGatewayMCPServerTools{}))...,
	)
	AddStringSliceFlag(setToolsCmd, doctl.ArgActionGatewayEnabledTools, "", nil, "Enabled discovered tool slugs (comma-separated or repeatable)")
	AddStringFlag(setToolsCmd, doctl.ArgActionGatewayUserID, "", "", "Optional end-user ID context")
	setToolsCmd.Example = `doctl action-gateway mcp-servers set-tools team-docs --enabled-tools search_docs,get_page`
}

// RunActionGatewayMCPServersList executes `doctl action-gateway mcp-servers list`.
func RunActionGatewayMCPServersList(c *CmdConfig) error {
	resp, err := c.ActionGateway().ListMCPServers(context.Background())
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayMCPServers{Servers: resp.MCPServers, RawValue: resp})
}

// RunActionGatewayMCPServersGet executes `doctl action-gateway mcp-servers get <server-ref>`.
func RunActionGatewayMCPServersGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	resp, err := c.ActionGateway().GetMCPServer(context.Background(), strings.TrimSpace(c.Args[0]))
	if err != nil {
		return err
	}
	var servers []godo.ActionGatewayMCPServer
	if resp.MCPServer != nil {
		servers = append(servers, *resp.MCPServer)
	}
	return c.Display(&displayers.ActionGatewayMCPServers{Servers: servers, RawValue: resp})
}

// RunActionGatewayMCPServersCreate executes `doctl action-gateway mcp-servers create <server-ref>`.
func RunActionGatewayMCPServersCreate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	endpoint, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayEndpoint)
	if err != nil {
		return err
	}
	if strings.TrimSpace(endpoint) == "" {
		return errors.New("--endpoint is required")
	}
	transport, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayTransport)
	if err != nil {
		return err
	}
	description, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDescription)
	if err != nil {
		return err
	}
	credSource, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayCredentialSource)
	if err != nil {
		return err
	}
	credRef, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayCredentialRef)
	if err != nil {
		return err
	}
	apiKey, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayAPIKey)
	if err != nil {
		return err
	}
	apiKeyStdin, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayAPIKeyStdin)
	if err != nil {
		return err
	}
	if apiKeyStdin {
		if strings.TrimSpace(apiKey) != "" {
			return errors.New("specify either --api-key or --api-key-stdin, not both")
		}
		raw, err := io.ReadAll(actionGatewayInReader(c))
		if err != nil {
			return fmt.Errorf("reading API key from stdin: %w", err)
		}
		apiKey = strings.TrimSpace(string(raw))
	}
	oauthClientID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayOAuthClientID)
	if err != nil {
		return err
	}
	oauthClientSecret, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayOAuthClientSecret)
	if err != nil {
		return err
	}
	oauthAuthorizeURL, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayOAuthAuthorizeURL)
	if err != nil {
		return err
	}
	oauthTokenURL, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayOAuthTokenURL)
	if err != nil {
		return err
	}
	oauthScopes, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayOAuthScopes)
	if err != nil {
		return err
	}
	oauthTTL, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayOAuthTTL)
	if err != nil {
		return err
	}

	resp, err := c.ActionGateway().CreateMCPServer(context.Background(), &godo.ActionGatewayMCPServerCreateRequest{
		ServerRef:                    strings.TrimSpace(c.Args[0]),
		Endpoint:                     strings.TrimSpace(endpoint),
		Transport:                    strings.TrimSpace(transport),
		Description:                  strings.TrimSpace(description),
		CredentialRefSource:          strings.TrimSpace(credSource),
		CredentialRef:                strings.TrimSpace(credRef),
		APIKey:                       strings.TrimSpace(apiKey),
		OAuthClientID:                strings.TrimSpace(oauthClientID),
		OAuthClientSecret:            strings.TrimSpace(oauthClientSecret),
		OAuthAuthorizeURL:            strings.TrimSpace(oauthAuthorizeURL),
		OAuthTokenURL:                strings.TrimSpace(oauthTokenURL),
		OAuthScopes:                  oauthScopes,
		OAuthAuthorizationTTLSeconds: strings.TrimSpace(oauthTTL),
	})
	if err != nil {
		return err
	}
	var servers []godo.ActionGatewayMCPServer
	if resp.MCPServer != nil {
		servers = append(servers, *resp.MCPServer)
	}
	return c.Display(&displayers.ActionGatewayMCPServers{Servers: servers, RawValue: resp})
}

// RunActionGatewayMCPServersUpdate executes `doctl action-gateway mcp-servers update <server-ref>`.
func RunActionGatewayMCPServersUpdate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	description, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDescription)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().UpdateMCPServer(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayMCPServerUpdateRequest{
		Description: strings.TrimSpace(description),
	})
	if err != nil {
		return err
	}
	var servers []godo.ActionGatewayMCPServer
	if resp.MCPServer != nil {
		servers = append(servers, *resp.MCPServer)
	}
	return c.Display(&displayers.ActionGatewayMCPServers{Servers: servers, RawValue: resp})
}

// RunActionGatewayMCPServersDelete executes `doctl action-gateway mcp-servers delete <server-ref>`.
func RunActionGatewayMCPServersDelete(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Action Gateway MCP server", 1); err != nil {
		return err
	}
	_, err = c.ActionGateway().DeleteMCPServer(context.Background(), strings.TrimSpace(c.Args[0]))
	return err
}

// RunActionGatewayMCPServersResync executes `doctl action-gateway mcp-servers resync <server-ref>`.
func RunActionGatewayMCPServersResync(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	userID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayUserID)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().ResyncMCPServer(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayMCPServerResyncRequest{
		UserID: strings.TrimSpace(userID),
	})
	if err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.Pending && resp.Authorization != nil {
		errW := actionGatewayErrWriter(c)
		fmt.Fprintln(errW, "MCP server resync is pending authorization.")
		if resp.Authorization.ConnectURL != "" {
			fmt.Fprintf(errW, "Authorize at: %s\n", resp.Authorization.ConnectURL)
		}
		if resp.Authorization.VerificationCode != "" {
			fmt.Fprintf(errW, "Verification code: %s\n", resp.Authorization.VerificationCode)
		}
	}
	return c.Display(&displayers.ActionGatewayMCPServerTools{Tools: resp.Tools, RawValue: resp})
}

// RunActionGatewayMCPServersTools executes `doctl action-gateway mcp-servers tools <server-ref>`.
func RunActionGatewayMCPServersTools(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	resp, err := c.ActionGateway().ListMCPServerTools(context.Background(), strings.TrimSpace(c.Args[0]))
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayMCPServerTools{Tools: resp.Tools, RawValue: resp})
}

// RunActionGatewayMCPServersSetTools executes `doctl action-gateway mcp-servers set-tools <server-ref>`.
func RunActionGatewayMCPServersSetTools(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	enabledTools, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayEnabledTools)
	if err != nil {
		return err
	}
	if enabledTools == nil {
		enabledTools = []string{}
	}
	userID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayUserID)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().UpdateMCPServerTools(context.Background(), strings.TrimSpace(c.Args[0]), &godo.ActionGatewayMCPServerToolsUpdateRequest{
		EnabledToolSlugs: enabledTools,
		UserID:           strings.TrimSpace(userID),
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayMCPServerTools{Tools: resp.Tools, RawValue: resp})
}

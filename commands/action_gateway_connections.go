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
	"net"
	"net/url"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/pkg/browser"
	"github.com/spf13/cobra"
)

// Injectable hooks for unit tests.
var (
	agOpenBrowser          = browser.OpenURL
	agConnectionPollDelay  = 2 * time.Second
	agConnectionPollMaxAge = 5 * time.Minute
)

func addActionGatewayConnectionsCommands(parent *Command) {
	// Top-level convenience shortcut: `doctl action-gateway connect [provider]` (alias `link`)
	connectCmd := CmdBuilder(parent, RunActionGatewayConnectionsCreate, "connect [provider]",
		"Connect a provider account for Action Gateway (shortcut for connections create)",
		`Create and authorize a provider connection for an end user (actor).

Pass the provider name as a positional argument (for example: `+"`doctl action-gateway connect github --user-id alice@example.com`"+`) or via --provider.

For OAuth providers, doctl opens the authorization URL in your browser (unless --no-browser is set), prints the verification code if present, and polls until the connection becomes active (unless --no-wait or -o json is set).

For BYOK/API-key or custom-OAuth providers, pass --credential-id referencing a registered provider credential from `+"`doctl action-gateway credentials list`"+`.`,
		Writer,
		actionGatewaySubNS("connect", aliasOpt("link"), displayerType(&displayers.ActionGatewayConnections{}))...,
	)
	addActionGatewayConnectionCreateFlags(connectCmd, false)
	connectCmd.Example = `doctl action-gateway connect github --user-id alice@example.com
doctl action-gateway connect linear --user-id alice@example.com --no-browser --no-wait
doctl action-gateway connect --provider exa --user-id alice@example.com --credential-id cred-123`

	connectionsCmd := &Command{
		Command: &cobra.Command{
			Use:     "connections",
			Aliases: []string{"connection"},
			Short:   "Manage Action Gateway provider connections for end users",
			Long:    `Create, list, inspect, and revoke Action Gateway provider connections (OAuth, team API key, or credential-free/VPC connections).`,
		},
	}
	parent.AddCommand(connectionsCmd)

	listCmd := CmdBuilder(connectionsCmd, RunActionGatewayConnectionsList, "list",
		"List Action Gateway provider connections",
		`List active and pending Action Gateway provider connections. Revoked connections are omitted by the API.`,
		Writer,
		actionGatewaySubNS("connections", aliasOpt("ls"), displayerType(&displayers.ActionGatewayConnections{}))...,
	)
	AddStringFlag(listCmd, doctl.ArgActionGatewayProvider, "", "", "Filter connections by provider name")
	AddStringFlag(listCmd, doctl.ArgActionGatewayUserID, "", "", "Filter connections by end user (actor) ID")
	AddStringFlag(listCmd, doctl.ArgActionGatewayStatus, "", "", "Filter connections by status (for example: active, pending)")
	AddStringFlag(listCmd, doctl.ArgActionGatewaySort, "", "", "Sort field (for example: created_at, updated_at)")
	AddStringFlag(listCmd, doctl.ArgActionGatewaySortDirection, "", "", "Sort direction: asc or desc")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPage, "", 1, "Page number for pagination")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPerPage, "", 50, "Items per page for pagination")
	listCmd.Example = `doctl action-gateway connections list
doctl action-gateway connections list --provider github --user-id alice@example.com`

	getCmd := CmdBuilder(connectionsCmd, RunActionGatewayConnectionsGet, "get <connection-id>",
		"Get an Action Gateway connection",
		`Retrieve details for a single Action Gateway provider connection.`,
		Writer,
		actionGatewaySubNS("connections", displayerType(&displayers.ActionGatewayConnections{}))...,
	)
	getCmd.Example = `  doctl action-gateway connections get conn-123456`

	createCmd := CmdBuilder(connectionsCmd, RunActionGatewayConnectionsCreate, "create",
		"Create and authorize an Action Gateway provider connection",
		`Create a provider connection for an end user (actor). For OAuth providers, opens the authorization URL in your browser and waits until the connection becomes active unless --no-wait is passed.`,
		Writer,
		actionGatewaySubNS("connections", displayerType(&displayers.ActionGatewayConnections{}))...,
	)
	addActionGatewayConnectionCreateFlags(createCmd, true)
	createCmd.Example = `doctl action-gateway connections create --provider github --user-id alice@example.com
doctl action-gateway connections create --provider exa --user-id alice@example.com --credential-id cred-123`

	deleteCmd := CmdBuilder(connectionsCmd, RunActionGatewayConnectionsDelete, "delete <connection-id>",
		"Revoke and delete an Action Gateway connection",
		`Revoke and delete a provider connection by ID.`,
		Writer,
		actionGatewaySubNS("connections", aliasOpt("rm"))...,
	)
	AddBoolFlag(deleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete connection without confirmation prompt")
	deleteCmd.Example = `  doctl action-gateway connections delete conn-123456 --force`
}

func addActionGatewayConnectionCreateFlags(cmd *Command, requireProviderFlag bool) {
	if requireProviderFlag {
		AddStringFlag(cmd, doctl.ArgActionGatewayProvider, "", "", "Provider name (for example: github, slack, linear, exa)", requiredOpt())
	} else {
		AddStringFlag(cmd, doctl.ArgActionGatewayProvider, "", "", "Provider name (optional when passed as a positional argument)")
	}
	AddStringFlag(cmd, doctl.ArgActionGatewayUserID, "", "", "End user (actor) ID that owns this connection", requiredOpt())
	AddStringSliceFlag(cmd, doctl.ArgActionGatewayScopes, "", nil, "Requested OAuth scopes (comma-separated or repeatable)")
	AddStringArrayFlag(cmd, doctl.ArgActionGatewayParam, "", nil, "Provider connection parameter as key=value (repeatable)")
	AddStringFlag(cmd, doctl.ArgActionGatewayCredentialID, "", "", "Attach to a registered team provider credential ID")
	AddBoolFlag(cmd, doctl.ArgActionGatewayDOOAuth, "", false, "Explicitly use DigitalOcean-managed shared OAuth credentials")
	AddStringFlag(cmd, doctl.ArgActionGatewayVPCUUID, "", "", "Bind this connection to a team VPC UUID")
	AddBoolFlag(cmd, doctl.ArgActionGatewayNoBrowser, "", false, "Do not automatically open the authorization URL in a browser")
	AddBoolFlag(cmd, doctl.ArgActionGatewayNoWait, "", false, "Return immediately after creating a pending OAuth connection instead of polling")
}

// RunActionGatewayConnectionsList executes `doctl action-gateway connections list`.
func RunActionGatewayConnectionsList(c *CmdConfig) error {
	provider, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayProvider)
	if err != nil {
		return err
	}
	userID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayUserID)
	if err != nil {
		return err
	}
	status, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayStatus)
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

	resp, err := c.ActionGateway().ListConnections(context.Background(), &godo.ActionGatewayConnectionListOptions{
		Provider:      strings.TrimSpace(provider),
		UserID:        strings.TrimSpace(userID),
		Status:        strings.TrimSpace(status),
		Sort:          strings.TrimSpace(sortField),
		SortDirection: strings.TrimSpace(sortDir),
		Page:          page,
		PerPage:       perPage,
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayConnections{Connections: resp.Connections, RawValue: resp})
}

// RunActionGatewayConnectionsGet executes `doctl action-gateway connections get <connection-id>`.
func RunActionGatewayConnectionsGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	resp, err := c.ActionGateway().GetConnection(context.Background(), strings.TrimSpace(c.Args[0]))
	if err != nil {
		return err
	}
	var conns []godo.ActionGatewayConnection
	if resp.Connection != nil {
		conns = append(conns, *resp.Connection)
	}
	return c.Display(&displayers.ActionGatewayConnections{Connections: conns, RawValue: resp})
}

// RunActionGatewayConnectionsCreate executes `doctl action-gateway connections create` and `connect`.
func RunActionGatewayConnectionsCreate(c *CmdConfig) error {
	provider, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayProvider)
	if err != nil {
		return err
	}
	userID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayUserID)
	if err != nil {
		return err
	}
	scopes, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayScopes)
	if err != nil {
		return err
	}
	paramPairs, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayParam)
	if err != nil {
		return err
	}
	credentialID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayCredentialID)
	if err != nil {
		return err
	}
	useDOOAuth, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayDOOAuth)
	if err != nil {
		return err
	}
	vpcUUID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayVPCUUID)
	if err != nil {
		return err
	}
	noBrowser, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayNoBrowser)
	if err != nil {
		return err
	}
	noWait, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayNoWait)
	if err != nil {
		return err
	}

	provider = strings.TrimSpace(provider)
	if len(c.Args) > 1 {
		return errors.New("expected at most one positional <provider> argument")
	}
	if len(c.Args) == 1 {
		posProvider := strings.TrimSpace(c.Args[0])
		if provider != "" && !strings.EqualFold(provider, posProvider) {
			return fmt.Errorf("conflicting provider values: positional %q and --provider %q", posProvider, provider)
		}
		if provider == "" {
			provider = posProvider
		}
	}
	userID = strings.TrimSpace(userID)
	credentialID = strings.TrimSpace(credentialID)
	vpcUUID = strings.TrimSpace(vpcUUID)

	if provider == "" {
		return errors.New("provide a <provider> argument or pass --provider")
	}
	if userID == "" {
		return errors.New("--user-id is required")
	}
	if credentialID != "" && useDOOAuth {
		return errors.New("cannot specify both --credential-id and --do-oauth")
	}

	connParams, err := parseActionGatewayKeyValuePairs(paramPairs, false)
	if err != nil {
		return err
	}

	req := &godo.ActionGatewayConnectionCreateRequest{
		Provider:             provider,
		UserID:               userID,
		Scopes:               scopes,
		ConnectionParameters: connParams,
	}
	if credentialID != "" {
		req.Credential = &godo.ActionGatewayConnectionCredential{
			TeamCredential: &godo.ActionGatewayTeamCredential{CredentialID: credentialID},
		}
	} else if useDOOAuth {
		req.Credential = &godo.ActionGatewayConnectionCredential{
			DigitalOceanOAuth: &struct{}{},
		}
	}
	if vpcUUID != "" {
		req.Network = &godo.ActionGatewayConnectionCreateNetwork{
			VPC: &godo.ActionGatewayConnectionCreateVPC{VPCUUID: vpcUUID},
		}
	}

	svc := c.ActionGateway()
	resp, err := svc.CreateConnection(context.Background(), req)
	if err != nil {
		return err
	}

	// If JSON output or --no-wait or no pending browser authorization, return immediately.
	if actionGatewayIsJSON() || resp.Authorization == nil || strings.TrimSpace(resp.Authorization.ConnectURL) == "" {
		var conns []godo.ActionGatewayConnection
		if resp.Connection != nil {
			conns = append(conns, *resp.Connection)
		}
		return c.Display(&displayers.ActionGatewayConnections{Connections: conns, RawValue: resp})
	}

	errW := actionGatewayErrWriter(c)
	auth := resp.Authorization
	fmt.Fprintf(errW, "Authorize %s in your browser:\n  %s\n", provider, auth.ConnectURL)
	if auth.VerificationCode != "" {
		fmt.Fprintf(errW, "Verification code: %s\n", auth.VerificationCode)
	}
	if auth.ExpiresAt != nil && !auth.ExpiresAt.Time.IsZero() {
		fmt.Fprintf(errW, "Expires at: %s\n", auth.ExpiresAt.UTC().Format(time.RFC3339))
	}

	if !noBrowser {
		if err := validateActionGatewayBrowserURL(auth.ConnectURL); err != nil {
			fmt.Fprintf(errW, "Refusing to open unsafe authorization URL automatically (%v); inspect the URL above before opening.\n", err)
		} else if bErr := agOpenBrowser(auth.ConnectURL); bErr != nil {
			fmt.Fprintf(errW, "Could not open browser automatically (%v); open the URL above manually.\n", bErr)
		}
	}

	if noWait || resp.Connection == nil || resp.Connection.ID == "" {
		var conns []godo.ActionGatewayConnection
		if resp.Connection != nil {
			conns = append(conns, *resp.Connection)
		}
		return c.Display(&displayers.ActionGatewayConnections{Connections: conns, RawValue: resp})
	}

	finalResp, err := waitForActionGatewayConnection(svc, resp.Connection.ID, auth.ExpiresAt, errW)
	if err != nil {
		return err
	}
	var conns []godo.ActionGatewayConnection
	if finalResp.Connection != nil {
		conns = append(conns, *finalResp.Connection)
	}
	return c.Display(&displayers.ActionGatewayConnections{Connections: conns, RawValue: finalResp})
}

func waitForActionGatewayConnection(
	svc do.ActionGatewayService,
	connectionID string,
	expiresAt *godo.Timestamp,
	errW interface{ Write([]byte) (int, error) },
) (*godo.ActionGatewayConnectionResponse, error) {
	deadline := time.Now().Add(agConnectionPollMaxAge)
	if expiresAt != nil && !expiresAt.Time.IsZero() && expiresAt.Time.After(time.Now()) {
		deadline = expiresAt.Time
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	fmt.Fprintln(errW, "Waiting for authorization to complete (press Ctrl+C to stop waiting)...")

	ticker := time.NewTicker(agConnectionPollDelay)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("stopped waiting for connection %s; check status with `doctl action-gateway connections get %s`", connectionID, connectionID)
		case <-ticker.C:
			res, err := svc.GetConnection(ctx, connectionID)
			if err != nil {
				return nil, err
			}
			if res.Connection != nil {
				switch strings.ToLower(res.Connection.Status) {
				case "active":
					fmt.Fprintf(errW, "Connection %s is active.\n", connectionID)
					return res, nil
				case "expired", "revoked", "failed":
					return nil, fmt.Errorf("connection %s ended in status %q", connectionID, res.Connection.Status)
				}
			}
			if time.Now().After(deadline) {
				return nil, fmt.Errorf("timed out waiting for connection %s; check status with `doctl action-gateway connections get %s`", connectionID, connectionID)
			}
		}
	}
}

// RunActionGatewayConnectionsDelete executes `doctl action-gateway connections delete <connection-id>`.
func RunActionGatewayConnectionsDelete(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Action Gateway connection", 1); err != nil {
		return err
	}
	_, err = c.ActionGateway().DeleteConnection(context.Background(), strings.TrimSpace(c.Args[0]))
	return err
}

func validateActionGatewayBrowserURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" || u.User != nil {
		return errors.New("invalid URL")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if host == "localhost" || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback()) {
			return nil
		}
	}
	return fmt.Errorf("unsupported URL scheme %q", u.Scheme)
}

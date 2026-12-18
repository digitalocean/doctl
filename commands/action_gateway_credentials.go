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

func addActionGatewayCredentialsCommands(parent *Command) {
	credsCmd := &Command{
		Command: &cobra.Command{
			Use:     "credentials",
			Aliases: []string{"credential", "provider-credentials"},
			Short:   "Manage team provider credentials for Action Gateway (API keys, BYOK OAuth clients)",
			Long:    `Register, list, inspect, update, and delete team provider credentials (API keys, custom OAuth clients, or credential-free registrations) used by Action Gateway connections. The API never echoes secret values back.`,
		},
	}
	parent.AddCommand(credsCmd)

	listCmd := CmdBuilder(credsCmd, RunActionGatewayCredentialsList, "list",
		"List registered Action Gateway provider credentials",
		`List provider credentials visible to your account, optionally filtered by provider.`,
		Writer,
		actionGatewaySubNS("credentials", aliasOpt("ls"), displayerType(&displayers.ActionGatewayProviderCredentials{}))...,
	)
	AddStringFlag(listCmd, doctl.ArgActionGatewayProvider, "", "", "Filter credentials by provider name")
	listCmd.Example = `doctl action-gateway credentials list
doctl action-gateway credentials list --provider exa`

	getCmd := CmdBuilder(credsCmd, RunActionGatewayCredentialsGet, "get <credential-id>",
		"Get an Action Gateway provider credential",
		`Retrieve metadata for a registered Action Gateway provider credential (secret values are never returned).`,
		Writer,
		actionGatewaySubNS("credentials", displayerType(&displayers.ActionGatewayProviderCredentials{}))...,
	)
	getCmd.Example = `  doctl action-gateway credentials get cred-123456`

	createCmd := CmdBuilder(credsCmd, RunActionGatewayCredentialsCreate, "create",
		"Register an Action Gateway provider credential",
		`Register a provider credential (API key, OAuth client, or credential-free registration) for use with Action Gateway connections.

Use --api-key-stdin to pipe an API key from stdin without placing it in shell history.`,
		Writer,
		actionGatewaySubNS("credentials", displayerType(&displayers.ActionGatewayProviderCredentials{}))...,
	)
	AddStringFlag(createCmd, doctl.ArgActionGatewayProvider, "", "", "Provider name (for example: exa, github, custom-mcp)", requiredOpt())
	AddStringFlag(createCmd, doctl.ArgActionGatewayDisplayName, "", "", "Human-readable display name for this credential", requiredOpt())
	AddStringFlag(createCmd, doctl.ArgActionGatewayKind, "", "api-key", "Credential kind: api-key, oauth-client, or none")
	AddStringFlag(createCmd, doctl.ArgActionGatewayAPIKey, "", "", "Provider API key (prefer --api-key-stdin to avoid shell history; required when --kind is api-key)")
	AddBoolFlag(createCmd, doctl.ArgActionGatewayAPIKeyStdin, "", false, "Read the provider API key from stdin")
	AddStringFlag(createCmd, doctl.ArgActionGatewayClientID, "", "", "OAuth client ID (required when --kind is oauth-client)")
	AddStringFlag(createCmd, doctl.ArgActionGatewayClientSecret, "", "", "OAuth client secret (required when --kind is oauth-client)")
	AddStringFlag(createCmd, doctl.ArgActionGatewayBaseURL, "", "", "Optional custom base URL for self-hosted or tenant-scoped providers")
	AddStringArrayFlag(createCmd, doctl.ArgActionGatewayParam, "", nil, "Provider credential parameter as key=value (repeatable)")
	AddBoolFlag(createCmd, doctl.ArgActionGatewayReusableByTeam, "", false, "Allow other team members to reuse this credential")
	AddStringFlag(createCmd, doctl.ArgActionGatewayRedirectURL, "", "", "Optional OAuth redirect URL override")
	createCmd.Example = `doctl action-gateway credentials create --provider exa --display-name "Prod Exa Key" --kind api-key --api-key-stdin < key.txt
doctl action-gateway credentials create --provider github --display-name "Team GitHub App" --kind oauth-client --client-id <client-id> --client-secret <client-secret> --reusable-by-team`

	updateCmd := CmdBuilder(credsCmd, RunActionGatewayCredentialsUpdate, "update <credential-id>",
		"Update an Action Gateway provider credential in place",
		`Update metadata or rotate secrets on a registered Action Gateway provider credential. Existing connections keep using the same credential ID.`,
		Writer,
		actionGatewaySubNS("credentials", displayerType(&displayers.ActionGatewayProviderCredentials{}))...,
	)
	AddStringFlag(updateCmd, doctl.ArgActionGatewayDisplayName, "", "", "Updated display name")
	AddStringFlag(updateCmd, doctl.ArgActionGatewayAPIKey, "", "", "Rotated API key value (prefer --api-key-stdin to avoid shell history)")
	AddBoolFlag(updateCmd, doctl.ArgActionGatewayAPIKeyStdin, "", false, "Read the rotated API key from stdin")
	AddStringFlag(updateCmd, doctl.ArgActionGatewayClientID, "", "", "OAuth client ID (required when rotating client secret or base URL on an OAuth client)")
	AddStringFlag(updateCmd, doctl.ArgActionGatewayClientSecret, "", "", "Rotated OAuth client secret")
	AddStringFlag(updateCmd, doctl.ArgActionGatewayBaseURL, "", "", "Updated custom base URL")
	AddBoolFlag(updateCmd, doctl.ArgActionGatewayClearBaseURL, "", false, "Clear the configured custom base URL")
	AddStringArrayFlag(updateCmd, doctl.ArgActionGatewayParam, "", nil, "Updated provider credential parameter as key=value (repeatable)")
	AddBoolFlag(updateCmd, doctl.ArgActionGatewayReusableByTeam, "", false, "Enable team reuse for this credential")
	updateCmd.Example = `  doctl action-gateway credentials update cred-123456 --display-name "Rotated Exa Key" --api-key-stdin < new-key.txt`

	deleteCmd := CmdBuilder(credsCmd, RunActionGatewayCredentialsDelete, "delete <credential-id>",
		"Delete an Action Gateway provider credential and its connections",
		`Delete a registered provider credential and revoke every connection that uses it.`,
		Writer,
		actionGatewaySubNS("credentials", aliasOpt("rm"))...,
	)
	AddBoolFlag(deleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete credential without confirmation prompt")
	deleteCmd.Example = `  doctl action-gateway credentials delete cred-123456 --force`
}

func normalizeActionGatewayCredentialKind(raw string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "api-key", "api_key", "apikey", strings.ToLower(godo.ActionGatewayProviderCredentialKindAPIKey):
		return godo.ActionGatewayProviderCredentialKindAPIKey, nil
	case "oauth-client", "oauth_client", "oauth", strings.ToLower(godo.ActionGatewayProviderCredentialKindOAuthClient):
		return godo.ActionGatewayProviderCredentialKindOAuthClient, nil
	case "none", strings.ToLower(godo.ActionGatewayProviderCredentialKindNone):
		return godo.ActionGatewayProviderCredentialKindNone, nil
	default:
		return "", fmt.Errorf("invalid --kind %q: expected api-key, oauth-client, or none", raw)
	}
}

// RunActionGatewayCredentialsList executes `doctl action-gateway credentials list`.
func RunActionGatewayCredentialsList(c *CmdConfig) error {
	provider, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayProvider)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().ListProviderCredentials(context.Background(), &godo.ActionGatewayProviderCredentialListOptions{
		Provider: strings.TrimSpace(provider),
	})
	if err != nil {
		return err
	}
	return c.Display(&displayers.ActionGatewayProviderCredentials{Credentials: resp.Credentials, RawValue: resp})
}

// RunActionGatewayCredentialsGet executes `doctl action-gateway credentials get <credential-id>`.
func RunActionGatewayCredentialsGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	resp, err := c.ActionGateway().GetProviderCredential(context.Background(), strings.TrimSpace(c.Args[0]))
	if err != nil {
		return err
	}
	var creds []godo.ActionGatewayProviderCredential
	if resp.Credential != nil {
		creds = append(creds, *resp.Credential)
	}
	return c.Display(&displayers.ActionGatewayProviderCredentials{Credentials: creds, RawValue: resp})
}

// RunActionGatewayCredentialsCreate executes `doctl action-gateway credentials create`.
func RunActionGatewayCredentialsCreate(c *CmdConfig) error {
	provider, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayProvider)
	if err != nil {
		return err
	}
	displayName, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDisplayName)
	if err != nil {
		return err
	}
	kindRaw, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayKind)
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
	clientID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayClientID)
	if err != nil {
		return err
	}
	clientSecret, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayClientSecret)
	if err != nil {
		return err
	}
	baseURL, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayBaseURL)
	if err != nil {
		return err
	}
	paramPairs, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayParam)
	if err != nil {
		return err
	}
	reusable, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayReusableByTeam)
	if err != nil {
		return err
	}
	redirectURL, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayRedirectURL)
	if err != nil {
		return err
	}

	provider = strings.TrimSpace(provider)
	displayName = strings.TrimSpace(displayName)
	if provider == "" {
		return errors.New("--provider is required")
	}
	if displayName == "" {
		return errors.New("--display-name is required")
	}

	kind, err := normalizeActionGatewayCredentialKind(kindRaw)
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

	switch kind {
	case godo.ActionGatewayProviderCredentialKindAPIKey:
		if strings.TrimSpace(apiKey) == "" {
			return errors.New("--api-key (or --api-key-stdin) is required for api-key credentials")
		}
	case godo.ActionGatewayProviderCredentialKindOAuthClient:
		if strings.TrimSpace(clientID) == "" || strings.TrimSpace(clientSecret) == "" {
			return errors.New("--client-id and --client-secret are required for oauth-client credentials")
		}
	}

	params, err := parseActionGatewayKeyValuePairs(paramPairs, false)
	if err != nil {
		return err
	}

	resp, err := c.ActionGateway().CreateProviderCredential(context.Background(), &godo.ActionGatewayProviderCredentialCreateRequest{
		Provider:             provider,
		Kind:                 kind,
		DisplayName:          displayName,
		APIKey:               strings.TrimSpace(apiKey),
		ClientID:             strings.TrimSpace(clientID),
		ClientSecret:         strings.TrimSpace(clientSecret),
		BaseURL:              strings.TrimSpace(baseURL),
		CredentialParameters: params,
		ReusableByTeam:       reusable,
		RedirectURL:          strings.TrimSpace(redirectURL),
	})
	if err != nil {
		return err
	}

	var creds []godo.ActionGatewayProviderCredential
	if resp.Credential != nil {
		creds = append(creds, *resp.Credential)
	}
	return c.Display(&displayers.ActionGatewayProviderCredentials{Credentials: creds, RawValue: resp})
}

// RunActionGatewayCredentialsUpdate executes `doctl action-gateway credentials update <credential-id>`.
func RunActionGatewayCredentialsUpdate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	displayName, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDisplayName)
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
	clientID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayClientID)
	if err != nil {
		return err
	}
	clientSecret, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayClientSecret)
	if err != nil {
		return err
	}
	baseURL, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayBaseURL)
	if err != nil {
		return err
	}
	clearBaseURL, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayClearBaseURL)
	if err != nil {
		return err
	}
	paramPairs, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayParam)
	if err != nil {
		return err
	}
	reusable, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayReusableByTeam)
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

	if clearBaseURL && strings.TrimSpace(baseURL) != "" {
		return errors.New("cannot specify both --base-url and --clear-base-url")
	}

	params, err := parseActionGatewayKeyValuePairs(paramPairs, false)
	if err != nil {
		return err
	}

	req := &godo.ActionGatewayProviderCredentialUpdateRequest{
		DisplayName:          strings.TrimSpace(displayName),
		APIKey:               strings.TrimSpace(apiKey),
		ClientID:             strings.TrimSpace(clientID),
		ClientSecret:         strings.TrimSpace(clientSecret),
		CredentialParameters: params,
		ReusableByTeam:       reusable,
	}
	if clearBaseURL {
		empty := ""
		req.BaseURL = &empty
	} else if strings.TrimSpace(baseURL) != "" {
		trimmed := strings.TrimSpace(baseURL)
		req.BaseURL = &trimmed
	}

	if req.DisplayName == "" && req.APIKey == "" && req.ClientID == "" && req.ClientSecret == "" && req.BaseURL == nil && len(req.CredentialParameters) == 0 && !req.ReusableByTeam {
		return errors.New("specify at least one field to update")
	}

	resp, err := c.ActionGateway().UpdateProviderCredential(context.Background(), strings.TrimSpace(c.Args[0]), req)
	if err != nil {
		return err
	}

	var creds []godo.ActionGatewayProviderCredential
	if resp.Credential != nil {
		creds = append(creds, *resp.Credential)
	}
	return c.Display(&displayers.ActionGatewayProviderCredentials{Credentials: creds, RawValue: resp})
}

// RunActionGatewayCredentialsDelete executes `doctl action-gateway credentials delete <credential-id>`.
func RunActionGatewayCredentialsDelete(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Action Gateway provider credential", 1); err != nil {
		return err
	}
	resp, err := c.ActionGateway().DeleteProviderCredential(context.Background(), strings.TrimSpace(c.Args[0]))
	if err != nil {
		return err
	}
	if actionGatewayIsJSON() {
		return writeActionGatewayJSON(c.Out, resp)
	}
	if resp != nil && resp.RevokedConnections > 0 {
		fmt.Fprintf(actionGatewayErrWriter(c), "Deleted credential and revoked %d associated connection(s).\n", resp.RevokedConnections)
	}
	return nil
}

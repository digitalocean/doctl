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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

const (
	actionGatewayNS = "action-gateway"
)

func actionGatewaySubNS(sub string, opts ...cmdOption) []cmdOption {
	return append([]cmdOption{overrideCmdNS(actionGatewayNS + "." + sub)}, opts...)
}

// ActionGateway creates the top-level `doctl action-gateway` command tree.
func ActionGateway() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "action-gateway",
			Aliases: []string{"ag"},
			Short:   "Discover, invoke, and manage Action Gateway tools, endpoints, and connections",
			Long: `Use the subcommands of ` + "`doctl action-gateway`" + ` to search and invoke tools on DigitalOcean Action Gateway, run code in the ephemeral sandbox, approve gated tool calls, configure MCP clients, and manage endpoints, connections, provider credentials, toolbelts, custom MCP servers, output views, sessions, users, actor rate limits, and the tool catalog.

Data-plane commands (` + "`search`" + `, ` + "`invoke`" + `, ` + "`code`" + `, ` + "`approve`" + `, ` + "`deny`" + `) work out of the box against your default Action Gateway endpoint at ` + do.DefaultActionGatewayDataPlaneURL + ` (MCP: ` + do.DefaultActionGatewayMCPURL + `). Pass ` + "`--endpoint-id`" + ` or ` + "`--session-id`" + ` to target a specific endpoint or session instead.`,
			GroupID: hostedAgentsGroup,
		},
	}

	addActionGatewayDataPlaneCommands(cmd)
	addActionGatewayToolsCommands(cmd)
	addActionGatewayEndpointsCommands(cmd)
	addActionGatewayConnectionsCommands(cmd)
	addActionGatewayCredentialsCommands(cmd)
	addActionGatewayToolbeltsCommands(cmd)
	addActionGatewayMCPServersCommands(cmd)
	addActionGatewayOutputViewsCommands(cmd)
	addActionGatewaySessionsCommands(cmd)
	addActionGatewayUsersAndLimitsCommands(cmd)

	return cmd
}

func addActionGatewayTargetFlags(cmd *Command, includeVersionID bool) {
	AddStringFlag(cmd, doctl.ArgActionGatewayEndpointID, "", "", "Target a specific Action Gateway endpoint UUID (sends X-Endpoint-Id; omit to use your default endpoint)")
	if includeVersionID {
		AddStringFlag(cmd, doctl.ArgActionGatewayVersionID, "", "", "Target a specific endpoint version ID (requires --endpoint-id)")
	}
	AddStringFlag(cmd, doctl.ArgActionGatewaySessionID, "", "", "Target a specific Action Gateway session UUID (sends X-Session-Id; mutually exclusive with --endpoint-id)")
	AddStringFlag(cmd, doctl.ArgActionGatewayActorID, "", "", "Assert the expected actor ID binding for the request (sends X-Actor-Id)")
	AddStringFlag(cmd, doctl.ArgActionGatewayDataPlaneURL, "", "", fmt.Sprintf("Override the Action Gateway data-plane URL (default: $%s or %s)", do.EnvActionGatewayDataPlaneURL, do.DefaultActionGatewayDataPlaneURL))
}

func readActionGatewayTarget(c *CmdConfig, includeVersionID bool) (do.ActionGatewayDataPlaneTarget, error) {
	endpointID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayEndpointID)
	if err != nil {
		return do.ActionGatewayDataPlaneTarget{}, err
	}
	sessionID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewaySessionID)
	if err != nil {
		return do.ActionGatewayDataPlaneTarget{}, err
	}
	actorID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayActorID)
	if err != nil {
		return do.ActionGatewayDataPlaneTarget{}, err
	}
	baseURL, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDataPlaneURL)
	if err != nil {
		return do.ActionGatewayDataPlaneTarget{}, err
	}
	var versionID string
	if includeVersionID {
		versionID, err = c.Doit.GetString(c.NS, doctl.ArgActionGatewayVersionID)
		if err != nil {
			return do.ActionGatewayDataPlaneTarget{}, err
		}
	}
	target := do.ActionGatewayDataPlaneTarget{
		BaseURL:    strings.TrimSpace(baseURL),
		EndpointID: strings.TrimSpace(endpointID),
		VersionID:  strings.TrimSpace(versionID),
		SessionID:  strings.TrimSpace(sessionID),
		ActorID:    strings.TrimSpace(actorID),
	}
	if err := target.Validate(); err != nil {
		return do.ActionGatewayDataPlaneTarget{}, err
	}
	return target, nil
}

func actionGatewayErrWriter(c *CmdConfig) io.Writer {
	if c != nil && c.Command != nil {
		return c.Command.ErrOrStderr()
	}
	return os.Stderr
}

func actionGatewayInReader(c *CmdConfig) io.Reader {
	if c != nil && c.Command != nil {
		return c.Command.InOrStdin()
	}
	return os.Stdin
}

func actionGatewayIsJSON() bool {
	return strings.EqualFold(strings.TrimSpace(Output), "json")
}

func writeActionGatewayJSON(out io.Writer, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, string(b))
	return err
}

// loadActionGatewayPayload reads raw bytes from inline text, @path, or "-" (stdin).
func loadActionGatewayPayload(val string, stdin io.Reader) ([]byte, error) {
	trimmed := strings.TrimSpace(val)
	if trimmed == "" {
		return nil, nil
	}
	if trimmed == "-" {
		if stdin == nil {
			stdin = os.Stdin
		}
		b, err := io.ReadAll(stdin)
		if err != nil {
			return nil, fmt.Errorf("reading payload from stdin: %w", err)
		}
		return b, nil
	}
	if strings.HasPrefix(trimmed, "@") {
		path := strings.TrimSpace(strings.TrimPrefix(trimmed, "@"))
		if path == "" {
			return nil, errors.New("file path after @ cannot be empty")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("reading payload file %q: %w", path, err)
		}
		return b, nil
	}
	return []byte(val), nil
}

// parseActionGatewayKeyValuePairs parses repeatable "key=value" arguments.
// When parseJSONValues is true, values that are valid JSON scalars/collections
// (numbers, booleans, null, arrays, objects, quoted strings) are decoded as JSON;
// otherwise the raw string is preserved.
func parseActionGatewayKeyValuePairs(pairs []string, parseJSONValues bool) (map[string]any, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	out := make(map[string]any, len(pairs))
	for _, raw := range pairs {
		key, val, ok := strings.Cut(raw, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			return nil, fmt.Errorf("expected key=value pair, got %q", raw)
		}
		if parseJSONValues {
			var decoded any
			dec := json.NewDecoder(strings.NewReader(val))
			dec.UseNumber()
			if err := dec.Decode(&decoded); err == nil {
				// Ensure the entire value was consumed as one JSON token.
				var trailing any
				if errors.Is(dec.Decode(&trailing), io.EOF) {
					out[key] = decoded
					continue
				}
			}
		}
		out[key] = val
	}
	return out, nil
}

func loadActionGatewayPolicy(inline, filePath string, stdin io.Reader) (*godo.ActionGatewaySessionPolicy, error) {
	inline = strings.TrimSpace(inline)
	filePath = strings.TrimSpace(filePath)
	if inline != "" && filePath != "" {
		return nil, errors.New("specify either --policy or --policy-file, not both")
	}
	var raw []byte
	var err error
	switch {
	case inline != "":
		raw, err = loadActionGatewayPayload(inline, stdin)
	case filePath != "":
		if filePath == "-" {
			raw, err = loadActionGatewayPayload("-", stdin)
		} else {
			raw, err = os.ReadFile(filePath)
		}
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var policy godo.ActionGatewaySessionPolicy
	if err := json.Unmarshal(raw, &policy); err != nil {
		return nil, fmt.Errorf("parsing policy JSON: %w", err)
	}
	return &policy, nil
}

func loadActionGatewayRawJSON(inline, filePath, flagLabel string, stdin io.Reader) (json.RawMessage, error) {
	inline = strings.TrimSpace(inline)
	filePath = strings.TrimSpace(filePath)
	if inline != "" && filePath != "" {
		return nil, fmt.Errorf("specify either --%s or --%s-file, not both", flagLabel, flagLabel)
	}
	var raw []byte
	var err error
	switch {
	case inline != "":
		raw, err = loadActionGatewayPayload(inline, stdin)
	case filePath != "":
		if filePath == "-" {
			raw, err = loadActionGatewayPayload("-", stdin)
		} else {
			raw, err = os.ReadFile(filePath)
		}
	default:
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	if !json.Valid(trimmed) {
		return nil, fmt.Errorf("invalid JSON for --%s", flagLabel)
	}
	return json.RawMessage(trimmed), nil
}

func readActionGatewayInsightsFlags(c *CmdConfig) (*godo.ActionGatewaySessionInsights, error) {
	var insights godo.ActionGatewaySessionInsights
	var set bool

	checkBool := func(flagName string, dst **bool) error {
		if !c.Doit.IsSet(flagName) {
			return nil
		}
		v, err := c.Doit.GetBool(c.NS, flagName)
		if err != nil {
			return err
		}
		*dst = &v
		set = true
		return nil
	}

	if err := checkBool(doctl.ArgActionGatewayInsightsMetrics, &insights.Metrics); err != nil {
		return nil, err
	}
	if err := checkBool(doctl.ArgActionGatewayInsightsLogs, &insights.Logs); err != nil {
		return nil, err
	}
	if err := checkBool(doctl.ArgActionGatewayInsightsTraces, &insights.Traces); err != nil {
		return nil, err
	}
	if !set {
		return nil, nil
	}
	return &insights, nil
}

func formatActionGatewayTargetFlags(target do.ActionGatewayDataPlaneTarget) string {
	var parts []string
	if target.EndpointID != "" {
		parts = append(parts, "--endpoint-id "+target.EndpointID)
	}
	if target.VersionID != "" {
		parts = append(parts, "--version-id "+target.VersionID)
	}
	if target.SessionID != "" {
		parts = append(parts, "--session-id "+target.SessionID)
	}
	if target.ActorID != "" {
		parts = append(parts, "--actor-id "+target.ActorID)
	}
	if target.BaseURL != "" {
		parts = append(parts, "--data-plane-url "+target.BaseURL)
	}
	return strings.Join(parts, " ")
}

// writeActionGatewayInterstitialHint prints actionable recovery instructions
// when a data-plane result stopped with requires_approval,
// requires_authorization, or requires_connection_configuration.
func writeActionGatewayInterstitialHint(w io.Writer, res *do.ActionGatewayToolResult, target do.ActionGatewayDataPlaneTarget) {
	if res == nil || len(res.Meta) == 0 {
		return
	}
	status := res.MetaStatus()
	switch status {
	case "requires_approval":
		prompt := res.ApprovalPrompt()
		if prompt == nil {
			return
		}
		toolLabel := prompt.ToolName
		if toolLabel == "" {
			toolLabel = "this tool call"
		}
		fmt.Fprintf(w, "\nApproval required for %s (approval_id: %s).\n", toolLabel, prompt.ApprovalID)
		if prompt.ExpiresAt != "" {
			fmt.Fprintf(w, "Expires at: %s\n", prompt.ExpiresAt)
		}
		approveCmd := fmt.Sprintf("doctl action-gateway approve %s", prompt.ApprovalID)
		if flags := formatActionGatewayTargetFlags(target); flags != "" {
			approveCmd += " " + flags
		}
		fmt.Fprintf(w, "Approve with: %s\n", approveCmd)
		fmt.Fprintln(w, "Then re-run the same command with identical arguments.")

	case "requires_authorization":
		provider, _ := res.Meta["provider"].(string)
		connectURL, _ := res.Meta["connect_url"].(string)
		teamCredURL, _ := res.Meta["team_credential_url"].(string)
		verificationCode, _ := res.Meta["verification_code"].(string)
		fmt.Fprintln(w)
		if provider != "" {
			fmt.Fprintf(w, "Authorization required for provider %q.\n", provider)
		} else {
			fmt.Fprintln(w, "Provider authorization required.")
		}
		if connectURL != "" {
			fmt.Fprintf(w, "Connect URL: %s\n", connectURL)
		}
		if verificationCode != "" {
			fmt.Fprintf(w, "Verification code: %s\n", verificationCode)
		}
		if teamCredURL != "" {
			fmt.Fprintf(w, "Team credential URL: %s\n", teamCredURL)
		}
		if provider != "" {
			fmt.Fprintf(w, "Or connect via CLI: doctl action-gateway connect --provider %s --user-id <actor-id>\n", provider)
		}

	case "requires_connection_configuration":
		remedy, _ := res.Meta["remedy"].(string)
		provider, _ := res.Meta["provider"].(string)
		connectionsURL, _ := res.Meta["connections_url"].(string)
		teamCredURL, _ := res.Meta["team_credential_url"].(string)
		fmt.Fprintln(w)
		if remedy != "" {
			fmt.Fprintf(w, "Connection configuration required (remedy: %s).\n", remedy)
		} else {
			fmt.Fprintln(w, "Connection configuration required.")
		}
		if connectionsURL != "" {
			fmt.Fprintf(w, "Connections URL: %s\n", connectionsURL)
		}
		if teamCredURL != "" {
			fmt.Fprintf(w, "Team credentials URL: %s\n", teamCredURL)
		}
		switch remedy {
		case "register_team_api_key":
			if provider != "" {
				fmt.Fprintf(w, "Register a team credential with: doctl action-gateway credentials create --provider %s --kind api-key --display-name <name>\n", provider)
			} else {
				fmt.Fprintln(w, "Register a team credential with: doctl action-gateway credentials create --provider <provider> --kind api-key --display-name <name>")
			}
		case "connection_required":
			if provider != "" {
				fmt.Fprintf(w, "Create a connection with: doctl action-gateway connect --provider %s --user-id <actor-id>\n", provider)
			} else {
				fmt.Fprintln(w, "Create a connection with: doctl action-gateway connect --provider <provider> --user-id <actor-id>")
			}
		}
	}
}

func formatPrettyJSON(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return ""
	}
	var buf bytes.Buffer
	if err := json.Indent(&buf, trimmed, "", "  "); err != nil {
		return string(trimmed)
	}
	return buf.String()
}

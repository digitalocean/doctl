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
	"io"
	"os"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// agConfirmApproval prompts the user interactively to approve a gated tool call.
// Overridden in tests so approval flows can be tested without a TTY.
var agConfirmApproval = func(prompt *do.ActionGatewayApprovalPrompt) (bool, error) {
	if !Interactive || !term.IsTerminal(int(os.Stdin.Fd())) {
		return false, nil
	}
	toolLabel := prompt.ToolName
	if toolLabel == "" {
		toolLabel = "this tool call"
	}
	err := AskForConfirm(fmt.Sprintf("approve %s (approval_id: %s) and re-run?", toolLabel, prompt.ApprovalID))
	if err != nil {
		if errors.Is(err, errOperationAborted) || errors.Is(err, errConfirmationRequired) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func addActionGatewayDataPlaneCommands(parent *Command) {
	// search (semantic tool search via POST /tools/search)
	searchCmd := CmdBuilder(parent, RunActionGatewaySearch, "search [query...]",
		"Semantically search Action Gateway tools",
		`Semantically search Action Gateway tools using natural-language use-case queries via the data plane (POST /tools/search).

By default this uses your default Action Gateway endpoint at `+do.DefaultActionGatewayDataPlaneURL+` with zero setup. Pass --endpoint-id or --session-id to search tools scoped to a specific endpoint or session.

Provide a natural-language query as positional arguments or pass up to 5 independent queries via repeatable --query flags.`,
		Writer,
		actionGatewaySubNS("search", aliasOpt("discover"), displayerType(&displayers.ActionGatewaySearchResults{}))...,
	)
	AddStringArrayFlag(searchCmd, doctl.ArgActionGatewayQuery, "", nil, "Independent natural-language use-case query (repeatable, up to 5)")
	AddStringSliceFlag(searchCmd, doctl.ArgActionGatewayProvider, "", nil, "Restrict results to one or more providers (comma-separated or repeatable)")
	AddStringSliceFlag(searchCmd, doctl.ArgActionGatewayTag, "", nil, "Restrict results to tools with one or more tags")
	AddStringFlag(searchCmd, doctl.ArgActionGatewayKnownFields, "", "", "Known workflow inputs as comma-separated key:value pairs (context only)")
	AddStringFlag(searchCmd, doctl.ArgActionGatewayConnectionID, "", "", "Scope search to a specific connection ID")
	AddIntFlag(searchCmd, doctl.ArgActionGatewayLimit, "", 10, "Maximum number of tools returned per query (1-50)")
	AddBoolFlag(searchCmd, doctl.ArgActionGatewaySchemas, "", false, "Print each matched tool's input JSON Schema in text output")
	addActionGatewayTargetFlags(searchCmd, false)
	searchCmd.Example = `doctl action-gateway search "search the public web for news"
doctl action-gateway search "create a github pull request" --provider github --limit 5
doctl action-gateway search --query "send a slack message" --query "create a linear issue" --schemas`

	// invoke (execute 1..10 tools via POST /tools/invoke)
	invokeCmd := CmdBuilder(parent, RunActionGatewayInvoke, "invoke [tool-name]",
		"Invoke one or more Action Gateway tools",
		`Invoke a single Action Gateway tool or a parallel batch of up to 10 tools via the data plane (POST /tools/invoke).

By default this runs against your default Action Gateway endpoint at `+do.DefaultActionGatewayDataPlaneURL+`. If a tool call requires approval, interactive terminals prompt to approve and automatically re-run the call; non-interactive and JSON invocations print actionable recovery instructions without auto-approving.

Pass tool arguments as inline JSON, @file.json, or - (stdin) with -d/--data, or as repeatable --arg key=value pairs. Use --request to send a full multi-tool invoke payload. Use --get-schema to inspect the tool's input schema before executing.`,
		Writer,
		actionGatewaySubNS("invoke", aliasOpt("run", "exec", "execute"))...,
	)
	AddStringFlag(invokeCmd, doctl.ArgActionGatewayData, "d", "", "Tool arguments as a JSON object, @path/to/file.json, or - for stdin")
	AddStringArrayFlag(invokeCmd, doctl.ArgActionGatewayArg, "", nil, "Tool argument as key=value (repeatable; valid JSON values are decoded, others stay strings)")
	AddStringFlag(invokeCmd, doctl.ArgActionGatewayVersion, "", "", "Pin an immutable tool version (omit to use the released version)")
	AddStringFlag(invokeCmd, doctl.ArgActionGatewayConnectionID, "", "", "Use a specific connection ID for this tool call")
	AddStringFlag(invokeCmd, doctl.ArgActionGatewayRationale, "", "", "Short explanation for why the tool is being called (up to 512 chars)")
	AddStringFlag(invokeCmd, doctl.ArgActionGatewayCacheMode, "", "", "Per-call cache mode: auto or bypass")
	AddIntFlag(invokeCmd, doctl.ArgActionGatewayCacheMaxAge, "", 0, "Maximum accepted cached result age in seconds (0-300)")
	AddStringFlag(invokeCmd, doctl.ArgActionGatewayRequest, "", "", "Full POST /tools/invoke JSON payload (for batching 1-10 calls), @path/to/file.json, or - for stdin")
	AddBoolFlag(invokeCmd, doctl.ArgActionGatewayGetSchema, "", false, "Inspect the tool's input schema instead of invoking it")
	addActionGatewayTargetFlags(invokeCmd, false)
	invokeCmd.Example = `doctl action-gateway invoke exa_web_search -d '{"query":"DigitalOcean droplets","max_results":3}'
doctl action-gateway invoke exa_web_search --arg query="DigitalOcean" --arg max_results=3
doctl action-gateway invoke exa_web_search --get-schema
doctl action-gateway invoke --request @batch-invoke.json`

	// code (ephemeral Python sandbox via POST /code/execute)
	codeCmd := CmdBuilder(parent, RunActionGatewayCode, "code [python-code]",
		"Execute Python code in the Action Gateway sandbox",
		`Execute Python code in the Action Gateway ephemeral sandbox (POST /code/execute).

The sandbox preloads invoke_digitalocean_tool(name, arguments, *, connection_id=None) so scripts can compose multiple Action Gateway tools in a single run. Provide inline code as an argument, pass -f/--file <path>, or pass -f - to read Python source from stdin.`,
		Writer,
		actionGatewaySubNS("code")...,
	)
	AddStringFlag(codeCmd, doctl.ArgActionGatewayFile, "f", "", "Path to a Python script file, or - to read from stdin")
	addActionGatewayTargetFlags(codeCmd, false)
	codeCmd.Example = `doctl action-gateway code 'print("hello from Action Gateway")'
doctl action-gateway code -f script.py
cat script.py | doctl action-gateway code -f -`

	// approve & deny (POST /approvals/...)
	approveCmd := CmdBuilder(parent, RunActionGatewayApprove, "approve <approval-id>",
		"Approve a pending Action Gateway tool call",
		`Approve a pending Action Gateway tool call that returned requires_approval.

By default this targets your default endpoint (POST /approvals/<approval-id>). Pass --endpoint-id (and optionally --version-id) or --session-id to match the target that originated the approval.`,
		Writer,
		actionGatewaySubNS("approve", displayerType(&displayers.ActionGatewayApprovalDecision{}))...,
	)
	addActionGatewayTargetFlags(approveCmd, true)
	approveCmd.Example = `doctl action-gateway approve 7d3c2b1a-9e8f-4a6b-8c5d-4e3f2a1b0c9d
doctl action-gateway approve 7d3c2b1a-9e8f-4a6b-8c5d-4e3f2a1b0c9d --endpoint-id 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b`

	denyCmd := CmdBuilder(parent, RunActionGatewayDeny, "deny <approval-id>",
		"Deny a pending Action Gateway tool call",
		`Deny a pending Action Gateway tool call that returned requires_approval.`,
		Writer,
		actionGatewaySubNS("deny", displayerType(&displayers.ActionGatewayApprovalDecision{}))...,
	)
	addActionGatewayTargetFlags(denyCmd, true)
	denyCmd.Example = `doctl action-gateway deny 7d3c2b1a-9e8f-4a6b-8c5d-4e3f2a1b0c9d`

	// mcp (URL resolution and client configuration snippets)
	mcpCmd := &Command{
		Command: &cobra.Command{
			Use:   "mcp",
			Short: "Print Action Gateway MCP URLs and client setup snippets",
			Long:  `Inspect the default Action Gateway MCP endpoint (` + do.DefaultActionGatewayMCPURL + `) or a named endpoint's MCP URL, and generate ready-to-use client setup commands for Claude Code, Codex, Cursor, OpenCode, or generic MCP JSON.`,
		},
	}
	parent.AddCommand(mcpCmd)

	mcpURLCmd := CmdBuilder(mcpCmd, RunActionGatewayMCPURL, "url",
		"Print the MCP URL for your default endpoint or a specific endpoint",
		`Print the Streamable HTTP MCP URL for Action Gateway. Without flags, prints the default endpoint URL (`+do.DefaultActionGatewayMCPURL+`). Pass --endpoint-id or --version-id to look up a specific endpoint or version MCP URL.`,
		Writer,
		actionGatewaySubNS("mcp")...,
	)
	AddStringFlag(mcpURLCmd, doctl.ArgActionGatewayEndpointID, "", "", "Resolve the MCP URL of a specific Action Gateway endpoint UUID")
	AddStringFlag(mcpURLCmd, doctl.ArgActionGatewayVersionID, "", "", "Resolve the pinned MCP URL of a specific endpoint version ID")
	AddStringFlag(mcpURLCmd, doctl.ArgActionGatewayDataPlaneURL, "", "", fmt.Sprintf("Override the default data-plane host (default: $%s or %s)", do.EnvActionGatewayDataPlaneURL, do.DefaultActionGatewayDataPlaneURL))
	mcpURLCmd.Example = `doctl action-gateway mcp url
doctl action-gateway mcp url --endpoint-id 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b`

	mcpConfigCmd := CmdBuilder(mcpCmd, RunActionGatewayMCPConfig, "config",
		"Generate MCP client configuration for Action Gateway",
		`Print a ready-to-use MCP configuration snippet or CLI command for connecting an AI client (claude-code, codex, cursor, opencode, or json) to Action Gateway.`,
		Writer,
		actionGatewaySubNS("mcp")...,
	)
	AddStringFlag(mcpConfigCmd, doctl.ArgActionGatewayClient, "", "json", "Target client format: json, claude-code, codex, cursor, or opencode")
	AddStringFlag(mcpConfigCmd, doctl.ArgActionGatewayName, "", "do-action-gateway", "Server name in the generated MCP client configuration")
	AddStringFlag(mcpConfigCmd, doctl.ArgActionGatewayEndpointID, "", "", "Use a specific Action Gateway endpoint UUID instead of the default endpoint")
	AddStringFlag(mcpConfigCmd, doctl.ArgActionGatewayVersionID, "", "", "Use a specific endpoint version ID instead of the default endpoint")
	AddStringFlag(mcpConfigCmd, doctl.ArgActionGatewayDataPlaneURL, "", "", fmt.Sprintf("Override the default data-plane host (default: $%s or %s)", do.EnvActionGatewayDataPlaneURL, do.DefaultActionGatewayDataPlaneURL))
	mcpConfigCmd.Example = `doctl action-gateway mcp config --client claude-code
doctl action-gateway mcp config --client cursor --endpoint-id 2b3c9f0e-1a4d-4e5f-8a7b-6c5d4e3f2a1b
doctl action-gateway mcp config --client json`
}

// RunActionGatewaySearch executes `doctl action-gateway search`.
func RunActionGatewaySearch(c *CmdConfig) error {
	target, err := readActionGatewayTarget(c, false)
	if err != nil {
		return err
	}

	rawQueries, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayQuery)
	if err != nil {
		return err
	}
	knownFields, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayKnownFields)
	if err != nil {
		return err
	}
	connectionID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayConnectionID)
	if err != nil {
		return err
	}
	providers, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayProvider)
	if err != nil {
		return err
	}
	tags, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayTag)
	if err != nil {
		return err
	}
	limit, err := c.Doit.GetInt(c.NS, doctl.ArgActionGatewayLimit)
	if err != nil {
		return err
	}
	showSchemas, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewaySchemas)
	if err != nil {
		return err
	}

	var queries []do.ActionGatewayDataPlaneSearchQuery
	for _, q := range rawQueries {
		if trimmed := strings.TrimSpace(q); trimmed != "" {
			queries = append(queries, do.ActionGatewayDataPlaneSearchQuery{
				UseCase:      trimmed,
				KnownFields:  strings.TrimSpace(knownFields),
				ConnectionID: strings.TrimSpace(connectionID),
			})
		}
	}
	if len(c.Args) > 0 {
		positional := strings.TrimSpace(strings.Join(c.Args, " "))
		if positional != "" {
			queries = append(queries, do.ActionGatewayDataPlaneSearchQuery{
				UseCase:      positional,
				KnownFields:  strings.TrimSpace(knownFields),
				ConnectionID: strings.TrimSpace(connectionID),
			})
		}
	}
	if len(queries) == 0 {
		return errors.New("provide a search query as an argument or via --query")
	}
	if len(queries) > 5 {
		return fmt.Errorf("at most 5 queries can be searched in one request, got %d", len(queries))
	}
	if !c.Doit.IsSet(doctl.ArgActionGatewayLimit) && limit == 0 {
		limit = 10
	}
	if limit < 1 || limit > 50 {
		return fmt.Errorf("--limit must be between 1 and 50, got %d", limit)
	}

	req := &do.ActionGatewayDataPlaneSearchRequest{
		Queries:   queries,
		Providers: providers,
		Tags:      tags,
		Limit:     limit,
	}

	svc := c.ActionGateway()
	resp, err := svc.SearchDataPlaneTools(context.Background(), target, req)
	if err != nil {
		return formatActionGatewayDataPlaneErr(err)
	}

	// If search itself was gated by policy, support interactive approval + retry.
	if resp.Status != "succeeded" {
		if prompt := resp.ToolResult().ApprovalPrompt(); prompt != nil && !actionGatewayIsJSON() {
			approved, confirmErr := agConfirmApproval(prompt)
			if confirmErr != nil {
				return confirmErr
			}
			if approved {
				if _, err := svc.DecideApproval(context.Background(), target, &do.ActionGatewayApprovalRequest{
					ApprovalID: prompt.ApprovalID,
					DecidePath: prompt.DecidePath,
					Decision:   "approve",
				}); err != nil {
					return formatActionGatewayDataPlaneErr(err)
				}
				resp, err = svc.SearchDataPlaneTools(context.Background(), target, req)
				if err != nil {
					return formatActionGatewayDataPlaneErr(err)
				}
			}
		}
	}

	if actionGatewayIsJSON() {
		if err := writeActionGatewayJSON(c.Out, resp); err != nil {
			return err
		}
		if resp.Status != "succeeded" {
			return ErrExitSilently
		}
		return nil
	}

	if resp.Status != "succeeded" {
		writeActionGatewayToolFailure(actionGatewayErrWriter(c), "action_search", resp.ToolResult(), target)
		return ErrExitSilently
	}

	if err := c.Display(&displayers.ActionGatewaySearchResults{Response: resp}); err != nil {
		return err
	}

	if resp.Output != nil {
		for _, group := range resp.Output.Results {
			if group.Guidance != "" {
				fmt.Fprintf(actionGatewayErrWriter(c), "\nQuery %d (%s): %s\n", group.Index, group.UseCase, group.Guidance)
			}
			if showSchemas {
				for _, hit := range group.Results {
					if len(hit.InputSchema) == 0 {
						continue
					}
					fmt.Fprintf(c.Out, "\n# %s (v%s) inputSchema\n%s\n", hit.Name, hit.Version, formatPrettyJSON(hit.InputSchema))
				}
			}
		}
	}
	return nil
}

// RunActionGatewayInvoke executes `doctl action-gateway invoke`.
func RunActionGatewayInvoke(c *CmdConfig) error {
	target, err := readActionGatewayTarget(c, false)
	if err != nil {
		return err
	}

	requestFlag, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayRequest)
	if err != nil {
		return err
	}
	dataFlag, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayData)
	if err != nil {
		return err
	}
	argPairs, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayArg)
	if err != nil {
		return err
	}
	version, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayVersion)
	if err != nil {
		return err
	}
	connectionID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayConnectionID)
	if err != nil {
		return err
	}
	rationale, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayRationale)
	if err != nil {
		return err
	}
	cacheMode, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayCacheMode)
	if err != nil {
		return err
	}
	cacheMaxAge, err := c.Doit.GetInt(c.NS, doctl.ArgActionGatewayCacheMaxAge)
	if err != nil {
		return err
	}
	getSchema, err := c.Doit.GetBool(c.NS, doctl.ArgActionGatewayGetSchema)
	if err != nil {
		return err
	}

	if getSchema {
		if len(c.Args) != 1 || strings.TrimSpace(c.Args[0]) == "" {
			return errors.New("--get-schema requires a single <tool-name> argument")
		}
		return runActionGatewayInspectTool(c, strings.TrimSpace(c.Args[0]), target)
	}

	var req *do.ActionGatewayInvokeRequest
	if strings.TrimSpace(requestFlag) != "" {
		if len(c.Args) > 0 || strings.TrimSpace(dataFlag) != "" || len(argPairs) > 0 {
			return errors.New("--request cannot be combined with a positional tool name, --data, or --arg")
		}
		raw, err := loadActionGatewayPayload(requestFlag, actionGatewayInReader(c))
		if err != nil {
			return err
		}
		var parsed do.ActionGatewayInvokeRequest
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return fmt.Errorf("parsing --request JSON: %w", err)
		}
		if len(parsed.Tools) == 0 || len(parsed.Tools) > 10 {
			return fmt.Errorf("--request must contain between 1 and 10 tool calls, got %d", len(parsed.Tools))
		}
		if strings.TrimSpace(rationale) != "" && parsed.Rationale == "" {
			parsed.Rationale = strings.TrimSpace(rationale)
		}
		req = &parsed
	} else {
		if len(c.Args) != 1 || strings.TrimSpace(c.Args[0]) == "" {
			return errors.New("provide a <tool-name> argument or pass --request <json|@file|->")
		}
		toolName := strings.TrimSpace(c.Args[0])
		argsMap := map[string]any{}

		if strings.TrimSpace(dataFlag) != "" {
			raw, err := loadActionGatewayPayload(dataFlag, actionGatewayInReader(c))
			if err != nil {
				return err
			}
			dec := json.NewDecoder(strings.NewReader(string(raw)))
			dec.UseNumber()
			if err := dec.Decode(&argsMap); err != nil {
				return fmt.Errorf("parsing --data JSON object: %w", err)
			}
			if argsMap == nil {
				argsMap = map[string]any{}
			}
		}

		kvArgs, err := parseActionGatewayKeyValuePairs(argPairs, true)
		if err != nil {
			return err
		}
		for k, v := range kvArgs {
			argsMap[k] = v
		}

		var cacheControls *do.ActionGatewayCacheControls
		cacheMode = strings.ToLower(strings.TrimSpace(cacheMode))
		if cacheMode != "" && cacheMode != "auto" && cacheMode != "bypass" {
			return fmt.Errorf("--cache-mode must be \"auto\" or \"bypass\", got %q", cacheMode)
		}
		if c.Doit.IsSet(doctl.ArgActionGatewayCacheMaxAge) {
			if cacheMaxAge < 0 || cacheMaxAge > 300 {
				return fmt.Errorf("--cache-max-age must be between 0 and 300, got %d", cacheMaxAge)
			}
			age := cacheMaxAge
			cacheControls = &do.ActionGatewayCacheControls{
				Mode:          cacheMode,
				MaxAgeSeconds: &age,
			}
		} else if cacheMode != "" {
			cacheControls = &do.ActionGatewayCacheControls{Mode: cacheMode}
		}

		call := do.ActionGatewayInvokeCall{
			Tool:         toolName,
			Version:      strings.TrimSpace(version),
			ConnectionID: strings.TrimSpace(connectionID),
			Cache:        cacheControls,
		}
		if len(argsMap) > 0 {
			call.Arguments = argsMap
		}
		req = &do.ActionGatewayInvokeRequest{
			Rationale: strings.TrimSpace(rationale),
			Tools:     []do.ActionGatewayInvokeCall{call},
		}
	}

	svc := c.ActionGateway()
	resp, err := svc.InvokeTools(context.Background(), target, req)
	if err != nil {
		return formatActionGatewayDataPlaneErr(err)
	}

	// Interactive approval flow (text mode only): if the outer call or any item
	// requires approval, let the user approve interactively and automatically retry once.
	if !actionGatewayIsJSON() {
		retried, retryResp, retryErr := maybeApproveAndRetryInvoke(svc, target, req, resp)
		if retryErr != nil {
			return formatActionGatewayDataPlaneErr(retryErr)
		}
		if retried {
			resp = retryResp
		}
	}

	if actionGatewayIsJSON() {
		if resp.GatedResult != nil {
			if err := writeActionGatewayJSON(c.Out, resp.GatedResult); err != nil {
				return err
			}
			return ErrExitSilently
		}
		if err := writeActionGatewayJSON(c.Out, resp); err != nil {
			return err
		}
		if resp.ErrorCount > 0 {
			return ErrExitSilently
		}
		return nil
	}

	if resp.GatedResult != nil {
		writeActionGatewayToolFailure(actionGatewayErrWriter(c), "action_invoke", resp.GatedResult, target)
		return ErrExitSilently
	}

	failed := 0
	for i, item := range resp.Results {
		if len(resp.Results) > 1 {
			if i > 0 {
				fmt.Fprintln(c.Out)
			}
			header := fmt.Sprintf("=== [%d] %s", item.Index, item.Tool)
			if item.Version != "" {
				header += "@" + item.Version
			}
			header += fmt.Sprintf(" (%s) ===", item.Result.Status)
			fmt.Fprintln(c.Out, header)
		}

		if item.Result.Status == "succeeded" {
			if formatted := formatPrettyJSON(item.Result.Output); formatted != "" {
				fmt.Fprintln(c.Out, formatted)
			} else {
				fmt.Fprintln(c.Out, "{}")
			}
		} else {
			failed++
			writeActionGatewayToolFailure(actionGatewayErrWriter(c), item.Tool, &item.Result, target)
		}
	}

	if failed > 0 || resp.ErrorCount > 0 {
		return ErrExitSilently
	}
	return nil
}

func maybeApproveAndRetryInvoke(
	svc do.ActionGatewayService,
	target do.ActionGatewayDataPlaneTarget,
	req *do.ActionGatewayInvokeRequest,
	resp *do.ActionGatewayInvokeResponse,
) (bool, *do.ActionGatewayInvokeResponse, error) {
	var prompts []*do.ActionGatewayApprovalPrompt
	if resp.GatedResult != nil {
		if p := resp.GatedResult.ApprovalPrompt(); p != nil && p.ApprovalID != "" {
			prompts = append(prompts, p)
		}
	}
	for i := range resp.Results {
		if p := resp.Results[i].Result.ApprovalPrompt(); p != nil && p.ApprovalID != "" {
			prompts = append(prompts, p)
		}
	}
	if len(prompts) == 0 {
		return false, resp, nil
	}

	approvedAny := false
	for _, p := range prompts {
		ok, err := agConfirmApproval(p)
		if err != nil {
			return false, nil, err
		}
		if !ok {
			continue
		}
		if _, err := svc.DecideApproval(context.Background(), target, &do.ActionGatewayApprovalRequest{
			ApprovalID: p.ApprovalID,
			DecidePath: p.DecidePath,
			Decision:   "approve",
		}); err != nil {
			return false, nil, err
		}
		approvedAny = true
	}
	if !approvedAny {
		return false, resp, nil
	}

	retryResp, err := svc.InvokeTools(context.Background(), target, req)
	if err != nil {
		return false, nil, err
	}
	return true, retryResp, nil
}

func writeActionGatewayToolFailure(w io.Writer, toolName string, res *do.ActionGatewayToolResult, target do.ActionGatewayDataPlaneTarget) {
	if res == nil {
		fmt.Fprintf(w, "Tool %q failed.\n", toolName)
		return
	}
	// Structured interstitial states (requires_approval, requires_authorization,
	// requires_connection_configuration) carry raw MCP/curl prose in Error.Message;
	// render clean doctl-native guidance instead of duplicating those instructions.
	if writeActionGatewayInterstitialHint(w, toolName, res, target) {
		return
	}
	if res.Error != nil && res.Error.Message != "" {
		if res.Error.Class != "" {
			fmt.Fprintf(w, "Tool %q failed (%s): %s\n", toolName, res.Error.Class, res.Error.Message)
		} else {
			fmt.Fprintf(w, "Tool %q failed: %s\n", toolName, res.Error.Message)
		}
		if res.Error.RecoveryHint != "" {
			fmt.Fprintf(w, "Recovery hint: %s\n", res.Error.RecoveryHint)
		}
	} else {
		fmt.Fprintf(w, "Tool %q returned status %q.\n", toolName, res.Status)
	}
	if res.CallID != "" {
		fmt.Fprintf(w, "Call ID: %s\n", res.CallID)
	}
}

// RunActionGatewayCode executes `doctl action-gateway code`.
func RunActionGatewayCode(c *CmdConfig) error {
	target, err := readActionGatewayTarget(c, false)
	if err != nil {
		return err
	}
	filePath, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayFile)
	if err != nil {
		return err
	}
	filePath = strings.TrimSpace(filePath)

	var code string
	switch {
	case filePath != "" && len(c.Args) > 0:
		return errors.New("provide Python code either as an argument or via --file, not both")
	case filePath == "-":
		raw, err := io.ReadAll(actionGatewayInReader(c))
		if err != nil {
			return fmt.Errorf("reading Python code from stdin: %w", err)
		}
		code = string(raw)
	case filePath != "":
		raw, err := os.ReadFile(filePath)
		if err != nil {
			return fmt.Errorf("reading Python file %q: %w", filePath, err)
		}
		code = string(raw)
	case len(c.Args) > 0:
		code = strings.Join(c.Args, " ")
	default:
		return errors.New("provide Python code as an argument or pass --file <path|->")
	}
	if strings.TrimSpace(code) == "" {
		return errors.New("Python code cannot be empty")
	}

	req := &do.ActionGatewayCodeRequest{Code: code}
	svc := c.ActionGateway()
	resp, err := svc.ExecuteCode(context.Background(), target, req)
	if err != nil {
		return formatActionGatewayDataPlaneErr(err)
	}

	if resp.Status != "succeeded" && !actionGatewayIsJSON() {
		if prompt := resp.ToolResult().ApprovalPrompt(); prompt != nil && prompt.ApprovalID != "" {
			approved, confirmErr := agConfirmApproval(prompt)
			if confirmErr != nil {
				return confirmErr
			}
			if approved {
				if _, err := svc.DecideApproval(context.Background(), target, &do.ActionGatewayApprovalRequest{
					ApprovalID: prompt.ApprovalID,
					DecidePath: prompt.DecidePath,
					Decision:   "approve",
				}); err != nil {
					return formatActionGatewayDataPlaneErr(err)
				}
				resp, err = svc.ExecuteCode(context.Background(), target, req)
				if err != nil {
					return formatActionGatewayDataPlaneErr(err)
				}
			}
		}
	}

	if actionGatewayIsJSON() {
		if err := writeActionGatewayJSON(c.Out, resp); err != nil {
			return err
		}
		if resp.Status != "succeeded" || (resp.Output != nil && resp.Output.ExitCode != 0) {
			return ErrExitSilently
		}
		return nil
	}

	if resp.Status != "succeeded" {
		writeActionGatewayToolFailure(actionGatewayErrWriter(c), "action_code", resp.ToolResult(), target)
		return ErrExitSilently
	}

	if resp.Output != nil {
		if resp.Output.Stdout != "" {
			fmt.Fprint(c.Out, resp.Output.Stdout)
			if !strings.HasSuffix(resp.Output.Stdout, "\n") {
				fmt.Fprintln(c.Out)
			}
		}
		if resp.Output.Stderr != "" {
			fmt.Fprint(actionGatewayErrWriter(c), resp.Output.Stderr)
			if !strings.HasSuffix(resp.Output.Stderr, "\n") {
				fmt.Fprintln(actionGatewayErrWriter(c))
			}
		}
		if resp.Output.ExitCode != 0 {
			return fmt.Errorf("sandbox exited with code %d", resp.Output.ExitCode)
		}
	}
	return nil
}

// RunActionGatewayApprove executes `doctl action-gateway approve <approval-id>`.
func RunActionGatewayApprove(c *CmdConfig) error {
	return runActionGatewayDecideApproval(c, "approve")
}

// RunActionGatewayDeny executes `doctl action-gateway deny <approval-id>`.
func RunActionGatewayDeny(c *CmdConfig) error {
	return runActionGatewayDecideApproval(c, "deny")
}

func runActionGatewayDecideApproval(c *CmdConfig, decision string) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	target, err := readActionGatewayTarget(c, true)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().DecideApproval(context.Background(), target, &do.ActionGatewayApprovalRequest{
		ApprovalID: strings.TrimSpace(c.Args[0]),
		Decision:   decision,
	})
	if err != nil {
		return formatActionGatewayDataPlaneErr(err)
	}
	return c.Display(&displayers.ActionGatewayApprovalDecision{Decision: resp})
}

func resolveActionGatewayMCPURL(c *CmdConfig) (string, string, error) {
	endpointID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayEndpointID)
	if err != nil {
		return "", "", err
	}
	versionID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayVersionID)
	if err != nil {
		return "", "", err
	}
	baseOverride, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDataPlaneURL)
	if err != nil {
		return "", "", err
	}
	endpointID = strings.TrimSpace(endpointID)
	versionID = strings.TrimSpace(versionID)

	if versionID != "" {
		resp, err := c.ActionGateway().GetEndpointVersion(context.Background(), versionID)
		if err != nil {
			return "", "", err
		}
		if resp == nil || resp.Version == nil || strings.TrimSpace(resp.Version.MCPURL) == "" {
			return "", "", fmt.Errorf("endpoint version %q did not return an MCP URL", versionID)
		}
		if endpointID != "" && resp.Version.EndpointID != "" && resp.Version.EndpointID != endpointID {
			return "", "", fmt.Errorf("endpoint version %q belongs to endpoint %q, not %q", versionID, resp.Version.EndpointID, endpointID)
		}
		return resp.Version.MCPURL, "endpoint-version", nil
	}

	if endpointID != "" {
		resp, err := c.ActionGateway().GetEndpoint(context.Background(), endpointID)
		if err != nil {
			return "", "", err
		}
		if resp == nil || resp.Endpoint == nil || strings.TrimSpace(resp.Endpoint.MCPURL) == "" {
			return "", "", fmt.Errorf("endpoint %q did not return an MCP URL", endpointID)
		}
		return resp.Endpoint.MCPURL, "endpoint", nil
	}

	baseURL, err := do.ResolveActionGatewayDataPlaneURL(baseOverride)
	if err != nil {
		return "", "", err
	}
	return baseURL + "/mcp", "default", nil
}

// RunActionGatewayMCPURL executes `doctl action-gateway mcp url`.
func RunActionGatewayMCPURL(c *CmdConfig) error {
	mcpURL, scope, err := resolveActionGatewayMCPURL(c)
	if err != nil {
		return err
	}
	if actionGatewayIsJSON() {
		return writeActionGatewayJSON(c.Out, map[string]string{
			"mcp_url": mcpURL,
			"target":  scope,
		})
	}
	fmt.Fprintln(c.Out, mcpURL)
	return nil
}

// RunActionGatewayMCPConfig executes `doctl action-gateway mcp config`.
func RunActionGatewayMCPConfig(c *CmdConfig) error {
	clientName, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayClient)
	if err != nil {
		return err
	}
	serverName, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayName)
	if err != nil {
		return err
	}
	clientName = strings.ToLower(strings.TrimSpace(clientName))
	if clientName == "" {
		clientName = "json"
	}
	serverName = strings.TrimSpace(serverName)
	if serverName == "" {
		serverName = "do-action-gateway"
	}
	if !isValidActionGatewayMCPServerName(serverName) {
		return fmt.Errorf("invalid --name %q: use letters, digits, '.', '_', or '-'", serverName)
	}

	mcpURL, scope, err := resolveActionGatewayMCPURL(c)
	if err != nil {
		return err
	}

	var snippet string
	var cfgObj any
	switch clientName {
	case "claude-code", "claude":
		snippet = fmt.Sprintf("claude mcp add --transport http %s %s --header \"Authorization: Bearer $DIGITALOCEAN_ACCESS_TOKEN\"", serverName, mcpURL)
	case "codex":
		snippet = fmt.Sprintf("codex mcp add %s --url %s --bearer-token-env-var DIGITALOCEAN_ACCESS_TOKEN", serverName, mcpURL)
	case "cursor", "json":
		cfgObj = map[string]any{
			"mcpServers": map[string]any{
				serverName: map[string]any{
					"url": mcpURL,
					"headers": map[string]string{
						"Authorization": "Bearer ${DIGITALOCEAN_ACCESS_TOKEN}",
					},
				},
			},
		}
		b, err := json.MarshalIndent(cfgObj, "", "  ")
		if err != nil {
			return err
		}
		snippet = string(b)
	case "opencode":
		cfgObj = map[string]any{
			"mcp": map[string]any{
				serverName: map[string]any{
					"type": "remote",
					"url":  mcpURL,
					"headers": map[string]string{
						"Authorization": "Bearer {env:DIGITALOCEAN_ACCESS_TOKEN}",
					},
				},
			},
		}
		b, err := json.MarshalIndent(cfgObj, "", "  ")
		if err != nil {
			return err
		}
		snippet = string(b)
	default:
		return fmt.Errorf("unsupported --client %q: expected json, claude-code, codex, cursor, or opencode", clientName)
	}

	if actionGatewayIsJSON() {
		payload := map[string]any{
			"client":  clientName,
			"name":    serverName,
			"target":  scope,
			"mcp_url": mcpURL,
			"snippet": snippet,
		}
		if cfgObj != nil {
			payload["config"] = cfgObj
		}
		return writeActionGatewayJSON(c.Out, payload)
	}

	fmt.Fprintln(c.Out, snippet)
	return nil
}

func isValidActionGatewayMCPServerName(name string) bool {
	if name == "" {
		return false
	}
	for _, r := range name {
		isLetter := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z')
		isDigit := r >= '0' && r <= '9'
		if !isLetter && !isDigit && r != '-' && r != '_' && r != '.' {
			return false
		}
	}
	return true
}

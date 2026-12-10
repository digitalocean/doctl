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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func attachTestCobraIO(c *CmdConfig, stdin string) (*bytes.Buffer, *bytes.Buffer) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	cmd := &cobra.Command{Use: "test"}
	cmd.SetOut(stdout)
	cmd.SetErr(stderr)
	cmd.SetIn(strings.NewReader(stdin))
	c.Command = cmd
	c.Out = stdout
	return stdout, stderr
}

func TestActionGatewayCommandTree(t *testing.T) {
	cmd := ActionGateway()
	assert.NotNil(t, cmd)
	assert.Contains(t, cmd.Aliases, "ag")
	assert.Equal(t, hostedAgentsGroup, cmd.GroupID)
	assertCommandNames(t, cmd,
		"search",
		"invoke",
		"code",
		"approve",
		"deny",
		"mcp",
		"connect",
		"tools",
		"endpoints",
		"connections",
		"credentials",
		"toolbelts",
		"mcp-servers",
		"output-views",
		"sessions",
		"users",
		"actor-limits",
	)

	var mcpCmd *Command
	for _, sub := range cmd.Commands() {
		if sub.Name() == "mcp" {
			mcpCmd = &Command{Command: sub}
		}
	}
	require.NotNil(t, mcpCmd)
	assertCommandNames(t, mcpCmd, "url", "config")
}

func TestActionGatewaySearch(t *testing.T) {
	t.Run("default endpoint positional query with filters and schemas", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, stderr := attachTestCobraIO(c, "")
			c.Args = []string{"search", "the", "web"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, []string{"exa"})
			c.Doit.Set(c.NS, doctl.ArgActionGatewayTag, []string{"web-search"})
			c.Doit.Set(c.NS, doctl.ArgActionGatewayKnownFields, "region:nyc1")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayLimit, 3)
			c.Doit.Set(c.NS, doctl.ArgActionGatewaySchemas, true)

			tm.actionGateway.EXPECT().SearchDataPlaneTools(
				gomock.Any(),
				do.ActionGatewayDataPlaneTarget{},
				&do.ActionGatewayDataPlaneSearchRequest{
					Queries: []do.ActionGatewayDataPlaneSearchQuery{{
						UseCase:     "search the web",
						KnownFields: "region:nyc1",
					}},
					Providers: []string{"exa"},
					Tags:      []string{"web-search"},
					Limit:     3,
				},
			).Return(&do.ActionGatewayDataPlaneSearchResponse{
				Status: "succeeded",
				CallID: "call_1",
				Output: &do.ActionGatewayDataPlaneSearchOutput{
					Results: []do.ActionGatewayDataPlaneSearchGroup{{
						Index:   1,
						UseCase: "search the web",
						Results: []do.ActionGatewayDataPlaneSearchHit{{
							Name:        "exa_web_search",
							Version:     "1",
							Title:       "Web Search",
							Description: "Search the public web",
							Score:       0.94,
							InputSchema: json.RawMessage(`{"type":"object","required":["query"]}`),
						}},
					}},
				},
			}, nil)

			err := RunActionGatewaySearch(c)
			require.NoError(t, err)
			assert.Contains(t, stdout.String(), "exa_web_search")
			assert.Contains(t, stdout.String(), `"required"`)
			assert.Empty(t, stderr.String())
		})
	})

	t.Run("rejects missing query and >5 queries", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			err := RunActionGatewaySearch(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "provide a search query")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Doit.Set(c.NS, doctl.ArgActionGatewayQuery, []string{"q1", "q2", "q3", "q4", "q5", "q6"})
			err := RunActionGatewaySearch(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "at most 5")
		})
	})

	t.Run("gated search approves interactively and retries", func(t *testing.T) {
		prevConfirm := agConfirmApproval
		agConfirmApproval = func(prompt *do.ActionGatewayApprovalPrompt) (bool, error) {
			assert.Equal(t, "appr-search-1", prompt.ApprovalID)
			return true, nil
		}
		t.Cleanup(func() { agConfirmApproval = prevConfirm })

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"find github tools"}

			gomock.InOrder(
				tm.actionGateway.EXPECT().SearchDataPlaneTools(gomock.Any(), gomock.Any(), gomock.Any()).Return(&do.ActionGatewayDataPlaneSearchResponse{
					Status: "failed",
					CallID: "call_gate",
					Error:  &do.ActionGatewayErrorEnvelope{Class: "forbidden", Message: "Approval required"},
					Meta: map[string]any{
						"status":      "requires_approval",
						"approval_id": "appr-search-1",
						"tool_name":   "action_search",
						"decide":      map[string]any{"path": "/approvals/appr-search-1"},
					},
				}, nil),
				tm.actionGateway.EXPECT().DecideApproval(gomock.Any(), gomock.Any(), &do.ActionGatewayApprovalRequest{
					ApprovalID: "appr-search-1",
					DecidePath: "/approvals/appr-search-1",
					Decision:   "approve",
				}).Return(&do.ActionGatewayApprovalResponse{ID: "appr-search-1", Status: "approved"}, nil),
				tm.actionGateway.EXPECT().SearchDataPlaneTools(gomock.Any(), gomock.Any(), gomock.Any()).Return(&do.ActionGatewayDataPlaneSearchResponse{
					Status: "succeeded",
					Output: &do.ActionGatewayDataPlaneSearchOutput{
						Results: []do.ActionGatewayDataPlaneSearchGroup{{
							Index:   1,
							UseCase: "find github tools",
							Results: []do.ActionGatewayDataPlaneSearchHit{{Name: "github_list_issues", Version: "1", Score: 0.9}},
						}},
					},
				}, nil),
			)

			err := RunActionGatewaySearch(c)
			require.NoError(t, err)
			assert.Contains(t, stdout.String(), "github_list_issues")
		})
	})
}

func TestActionGatewayInvoke(t *testing.T) {
	t.Run("single tool with -d JSON, --arg overrides, cache, and version", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayData, `{"query":"initial","max_results":2}`)
			c.Doit.Set(c.NS, doctl.ArgActionGatewayArg, []string{"query=DigitalOcean", "max_results=5", "fresh=true"})
			c.Doit.Set(c.NS, doctl.ArgActionGatewayVersion, "2")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayConnectionID, "conn-1")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayRationale, "Research DO pricing")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayCacheMode, "auto")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayCacheMaxAge, 60)

			maxAge := 60
			tm.actionGateway.EXPECT().InvokeTools(
				gomock.Any(),
				do.ActionGatewayDataPlaneTarget{},
				&do.ActionGatewayInvokeRequest{
					Rationale: "Research DO pricing",
					Tools: []do.ActionGatewayInvokeCall{{
						Tool:         "exa_web_search",
						Version:      "2",
						ConnectionID: "conn-1",
						Arguments: map[string]any{
							"query":       "DigitalOcean",
							"max_results": json.Number("5"),
							"fresh":       true,
						},
						Cache: &do.ActionGatewayCacheControls{
							Mode:          "auto",
							MaxAgeSeconds: &maxAge,
						},
					}},
				},
			).Return(&do.ActionGatewayInvokeResponse{
				TotalCount:   1,
				SuccessCount: 1,
				Results: []do.ActionGatewayInvokeItem{{
					Index:   0,
					Tool:    "exa_web_search",
					Version: "2",
					Result: do.ActionGatewayToolResult{
						Status: "succeeded",
						CallID: "call_ok",
						Output: json.RawMessage(`{"results":[{"title":"DigitalOcean"}]}`),
					},
				}},
			}, nil)

			err := RunActionGatewayInvoke(c)
			require.NoError(t, err)
			assert.Contains(t, stdout.String(), `"DigitalOcean"`)
		})
	})

	t.Run("reads -d from @file and stdin", func(t *testing.T) {
		tmp := filepath.Join(t.TempDir(), "args.json")
		require.NoError(t, os.WriteFile(tmp, []byte(`{"query":"from-file"}`), 0600))

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayData, "@"+tmp)

			tm.actionGateway.EXPECT().InvokeTools(gomock.Any(), gomock.Any(), &do.ActionGatewayInvokeRequest{
				Tools: []do.ActionGatewayInvokeCall{{
					Tool:      "exa_web_search",
					Arguments: map[string]any{"query": "from-file"},
				}},
			}).Return(&do.ActionGatewayInvokeResponse{
				TotalCount:   1,
				SuccessCount: 1,
				Results: []do.ActionGatewayInvokeItem{{
					Tool:   "exa_web_search",
					Result: do.ActionGatewayToolResult{Status: "succeeded", Output: json.RawMessage(`{"ok":true}`)},
				}},
			}, nil)

			require.NoError(t, RunActionGatewayInvoke(c))
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			attachTestCobraIO(c, `{"query":"from-stdin"}`)
			c.Args = []string{"exa_web_search"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayData, "-")

			tm.actionGateway.EXPECT().InvokeTools(gomock.Any(), gomock.Any(), &do.ActionGatewayInvokeRequest{
				Tools: []do.ActionGatewayInvokeCall{{
					Tool:      "exa_web_search",
					Arguments: map[string]any{"query": "from-stdin"},
				}},
			}).Return(&do.ActionGatewayInvokeResponse{
				TotalCount:   1,
				SuccessCount: 1,
				Results: []do.ActionGatewayInvokeItem{{
					Tool:   "exa_web_search",
					Result: do.ActionGatewayToolResult{Status: "succeeded", Output: json.RawMessage(`{"ok":true}`)},
				}},
			}, nil)

			require.NoError(t, RunActionGatewayInvoke(c))
		})
	})

	t.Run("batch --request with multiple tools", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayRequest, `{"rationale":"batch","tools":[{"tool":"t1"},{"tool":"t2"}]}`)

			tm.actionGateway.EXPECT().InvokeTools(gomock.Any(), gomock.Any(), &do.ActionGatewayInvokeRequest{
				Rationale: "batch",
				Tools:     []do.ActionGatewayInvokeCall{{Tool: "t1"}, {Tool: "t2"}},
			}).Return(&do.ActionGatewayInvokeResponse{
				TotalCount:   2,
				SuccessCount: 2,
				Results: []do.ActionGatewayInvokeItem{
					{Index: 0, Tool: "t1", Version: "1", Result: do.ActionGatewayToolResult{Status: "succeeded", Output: json.RawMessage(`{"a":1}`)}},
					{Index: 1, Tool: "t2", Version: "1", Result: do.ActionGatewayToolResult{Status: "succeeded", Output: json.RawMessage(`{"b":2}`)}},
				},
			}, nil)

			require.NoError(t, RunActionGatewayInvoke(c))
			assert.Contains(t, stdout.String(), "=== [0] t1@1 (succeeded) ===")
			assert.Contains(t, stdout.String(), "=== [1] t2@1 (succeeded) ===")
		})
	})

	t.Run("requires_approval non-interactive prints approve command and exits silently", func(t *testing.T) {
		prevConfirm := agConfirmApproval
		agConfirmApproval = func(*do.ActionGatewayApprovalPrompt) (bool, error) { return false, nil }
		t.Cleanup(func() { agConfirmApproval = prevConfirm })

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			_, stderr := attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayEndpointID, "ep-1")

			tm.actionGateway.EXPECT().InvokeTools(gomock.Any(), do.ActionGatewayDataPlaneTarget{EndpointID: "ep-1"}, gomock.Any()).Return(&do.ActionGatewayInvokeResponse{
				TotalCount: 1,
				ErrorCount: 1,
				Results: []do.ActionGatewayInvokeItem{{
					Tool: "exa_web_search",
					Result: do.ActionGatewayToolResult{
						Status: "failed",
						CallID: "call_approval",
						Error:  &do.ActionGatewayErrorEnvelope{Class: "forbidden", Message: "Tool call requires approval"},
						Meta: map[string]any{
							"status":      "requires_approval",
							"approval_id": "appr-42",
							"tool_name":   "exa_web_search",
							"expires_at":  "2026-12-10T21:00:00Z",
						},
					},
				}},
			}, nil)

			err := RunActionGatewayInvoke(c)
			assert.ErrorIs(t, err, ErrExitSilently)
			assert.Contains(t, stderr.String(), "doctl action-gateway approve appr-42 --endpoint-id ep-1")
		})
	})

	t.Run("requires_approval interactive approves and retries", func(t *testing.T) {
		prevConfirm := agConfirmApproval
		agConfirmApproval = func(p *do.ActionGatewayApprovalPrompt) (bool, error) {
			assert.Equal(t, "appr-99", p.ApprovalID)
			return true, nil
		}
		t.Cleanup(func() { agConfirmApproval = prevConfirm })

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}

			gomock.InOrder(
				tm.actionGateway.EXPECT().InvokeTools(gomock.Any(), gomock.Any(), gomock.Any()).Return(&do.ActionGatewayInvokeResponse{
					TotalCount: 1,
					ErrorCount: 1,
					Results: []do.ActionGatewayInvokeItem{{
						Tool: "exa_web_search",
						Result: do.ActionGatewayToolResult{
							Status: "failed",
							Meta: map[string]any{
								"status":      "requires_approval",
								"approval_id": "appr-99",
								"tool_name":   "exa_web_search",
								"decide":      map[string]any{"path": "/approvals/session/s1/appr-99"},
							},
						},
					}},
				}, nil),
				tm.actionGateway.EXPECT().DecideApproval(gomock.Any(), gomock.Any(), &do.ActionGatewayApprovalRequest{
					ApprovalID: "appr-99",
					DecidePath: "/approvals/session/s1/appr-99",
					Decision:   "approve",
				}).Return(&do.ActionGatewayApprovalResponse{ID: "appr-99", Status: "approved"}, nil),
				tm.actionGateway.EXPECT().InvokeTools(gomock.Any(), gomock.Any(), gomock.Any()).Return(&do.ActionGatewayInvokeResponse{
					TotalCount:   1,
					SuccessCount: 1,
					Results: []do.ActionGatewayInvokeItem{{
						Tool:   "exa_web_search",
						Result: do.ActionGatewayToolResult{Status: "succeeded", Output: json.RawMessage(`{"done":true}`)},
					}},
				}, nil),
			)

			require.NoError(t, RunActionGatewayInvoke(c))
			assert.Contains(t, stdout.String(), `"done": true`)
		})
	})

	t.Run("json output on failure emits single valid JSON envelope and ErrExitSilently", func(t *testing.T) {
		prevOut := Output
		Output = "json"
		t.Cleanup(func() { Output = prevOut })

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"github_create_issue"}

			tm.actionGateway.EXPECT().InvokeTools(gomock.Any(), gomock.Any(), gomock.Any()).Return(&do.ActionGatewayInvokeResponse{
				TotalCount: 1,
				ErrorCount: 1,
				Results: []do.ActionGatewayInvokeItem{{
					Tool: "github_create_issue",
					Result: do.ActionGatewayToolResult{
						Status: "failed",
						CallID: "call_auth",
						Meta: map[string]any{
							"status":      "requires_authorization",
							"provider":    "github",
							"connect_url": "https://cloud.digitalocean.com/connect/123",
						},
					},
				}},
			}, nil)

			err := RunActionGatewayInvoke(c)
			assert.ErrorIs(t, err, ErrExitSilently)
			var parsed map[string]any
			require.NoError(t, json.Unmarshal(stdout.Bytes(), &parsed), "stdout must be valid single JSON object")
			assert.Equal(t, float64(1), parsed["error_count"])
		})
	})

	t.Run("requires_authorization and requires_connection_configuration print recovery hints", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			_, stderr := attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}

			tm.actionGateway.EXPECT().InvokeTools(gomock.Any(), gomock.Any(), gomock.Any()).Return(&do.ActionGatewayInvokeResponse{
				TotalCount: 1,
				ErrorCount: 1,
				Results: []do.ActionGatewayInvokeItem{{
					Tool: "exa_web_search",
					Result: do.ActionGatewayToolResult{
						Status: "failed",
						Meta: map[string]any{
							"status":   "requires_connection_configuration",
							"remedy":   "register_team_api_key",
							"provider": "exa",
						},
					},
				}},
			}, nil)

			err := RunActionGatewayInvoke(c)
			assert.ErrorIs(t, err, ErrExitSilently)
			assert.Contains(t, stderr.String(), "doctl action-gateway credentials create --provider exa")
		})
	})

	t.Run("--get-schema inspects data-plane tool schema", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayGetSchema, true)

			tm.actionGateway.EXPECT().ListDataPlaneTools(gomock.Any(), do.ActionGatewayDataPlaneTarget{}, &do.ActionGatewayDataPlaneListToolsOptions{
				PageSize: 100,
			}).Return(&do.ActionGatewayDataPlaneToolsResponse{
				Tools: []do.ActionGatewayDataPlaneTool{{
					Name:        "exa_web_search",
					Version:     "1",
					Title:       "Web Search",
					InputSchema: json.RawMessage(`{"type":"object","required":["query"]}`),
				}},
			}, nil)

			require.NoError(t, RunActionGatewayInvoke(c))
			assert.Contains(t, stdout.String(), "exa_web_search")
			assert.Contains(t, stdout.String(), `"query"`)
		})
	})
}

func TestActionGatewayCode(t *testing.T) {
	t.Run("inline python prints stdout and stderr", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, stderr := attachTestCobraIO(c, "")
			c.Args = []string{`print("hello")`}

			tm.actionGateway.EXPECT().ExecuteCode(gomock.Any(), do.ActionGatewayDataPlaneTarget{}, &do.ActionGatewayCodeRequest{
				Code: `print("hello")`,
			}).Return(&do.ActionGatewayCodeResponse{
				Status: "succeeded",
				CallID: "call_code",
				Output: &do.ActionGatewayCodeOutput{Stdout: "hello\n", Stderr: "warn\n", ExitCode: 0},
			}, nil)

			require.NoError(t, RunActionGatewayCode(c))
			assert.Equal(t, "hello\n", stdout.String())
			assert.Equal(t, "warn\n", stderr.String())
		})
	})

	t.Run("stdin python and nonzero exit code returns error", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			attachTestCobraIO(c, "import sys; sys.exit(2)")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayFile, "-")

			tm.actionGateway.EXPECT().ExecuteCode(gomock.Any(), gomock.Any(), &do.ActionGatewayCodeRequest{
				Code: "import sys; sys.exit(2)",
			}).Return(&do.ActionGatewayCodeResponse{
				Status: "succeeded",
				Output: &do.ActionGatewayCodeOutput{ExitCode: 2},
			}, nil)

			err := RunActionGatewayCode(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "exited with code 2")
		})
	})
}

func TestActionGatewayApproveAndDeny(t *testing.T) {
	withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
		stdout, _ := attachTestCobraIO(c, "")
		c.Args = []string{"appr-1"}
		c.Doit.Set(c.NS, doctl.ArgActionGatewayEndpointID, "ep-1")
		c.Doit.Set(c.NS, doctl.ArgActionGatewayVersionID, "ep-1.v2")

		tm.actionGateway.EXPECT().DecideApproval(gomock.Any(), do.ActionGatewayDataPlaneTarget{
			EndpointID: "ep-1",
			VersionID:  "ep-1.v2",
		}, &do.ActionGatewayApprovalRequest{
			ApprovalID: "appr-1",
			Decision:   "approve",
		}).Return(&do.ActionGatewayApprovalResponse{
			ID:        "appr-1",
			Status:    "approved",
			ExpiresAt: "2026-12-10T22:00:00Z",
		}, nil)

		require.NoError(t, RunActionGatewayApprove(c))
		assert.Contains(t, stdout.String(), "appr-1")
		assert.Contains(t, stdout.String(), "approved")
	})

	withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
		stdout, _ := attachTestCobraIO(c, "")
		c.Args = []string{"appr-2"}
		c.Doit.Set(c.NS, doctl.ArgActionGatewaySessionID, "sess-1")

		tm.actionGateway.EXPECT().DecideApproval(gomock.Any(), do.ActionGatewayDataPlaneTarget{
			SessionID: "sess-1",
		}, &do.ActionGatewayApprovalRequest{
			ApprovalID: "appr-2",
			Decision:   "deny",
		}).Return(&do.ActionGatewayApprovalResponse{
			ID:     "appr-2",
			Status: "denied",
		}, nil)

		require.NoError(t, RunActionGatewayDeny(c))
		assert.Contains(t, stdout.String(), "denied")
	})
}

func TestActionGatewayMCP(t *testing.T) {
	t.Run("default mcp url", func(t *testing.T) {
		t.Setenv(do.EnvActionGatewayDataPlaneURL, "")
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			require.NoError(t, RunActionGatewayMCPURL(c))
			assert.Equal(t, do.DefaultActionGatewayMCPURL+"\n", stdout.String())
		})
	})

	t.Run("endpoint mcp url resolves from control plane", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayEndpointID, "ep-123")

			tm.actionGateway.EXPECT().GetEndpoint(gomock.Any(), "ep-123").Return(&godo.ActionGatewayEndpointResponse{
				Endpoint: &godo.ActionGatewayEndpoint{
					ID:     "ep-123",
					MCPURL: "https://actions.do-ai.run/mcp/endpoint/ep-123",
				},
			}, nil)

			require.NoError(t, RunActionGatewayMCPURL(c))
			assert.Equal(t, "https://actions.do-ai.run/mcp/endpoint/ep-123\n", stdout.String())
		})
	})

	t.Run("endpoint-id and version-id together validate match", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayEndpointID, "ep-123")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayVersionID, "ep-123.v1")

			tm.actionGateway.EXPECT().GetEndpointVersion(gomock.Any(), "ep-123.v1").Return(&godo.ActionGatewayEndpointVersionResponse{
				Version: &godo.ActionGatewayEndpointVersion{
					ID:         "ep-123.v1",
					EndpointID: "ep-123",
					MCPURL:     "https://actions.do-ai.run/mcp/endpoint/ep-123/version/ver-uuid",
				},
			}, nil)

			require.NoError(t, RunActionGatewayMCPURL(c))
			assert.Equal(t, "https://actions.do-ai.run/mcp/endpoint/ep-123/version/ver-uuid\n", stdout.String())
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Doit.Set(c.NS, doctl.ArgActionGatewayEndpointID, "ep-other")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayVersionID, "ep-123.v1")

			tm.actionGateway.EXPECT().GetEndpointVersion(gomock.Any(), "ep-123.v1").Return(&godo.ActionGatewayEndpointVersionResponse{
				Version: &godo.ActionGatewayEndpointVersion{
					ID:         "ep-123.v1",
					EndpointID: "ep-123",
					MCPURL:     "https://actions.do-ai.run/mcp/endpoint/ep-123/version/ver-uuid",
				},
			}, nil)

			err := RunActionGatewayMCPURL(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "belongs to endpoint")
		})
	})

	t.Run("mcp config clients", func(t *testing.T) {
		t.Setenv(do.EnvActionGatewayDataPlaneURL, "")
		clients := []struct {
			name     string
			contains string
		}{
			{"claude-code", "claude mcp add --transport http do-action-gateway " + do.DefaultActionGatewayMCPURL},
			{"codex", "codex mcp add do-action-gateway --url " + do.DefaultActionGatewayMCPURL},
			{"cursor", `"mcpServers"`},
			{"opencode", `"type": "remote"`},
			{"json", `"Authorization": "Bearer ${DIGITALOCEAN_ACCESS_TOKEN}"`},
		}
		for _, tc := range clients {
			t.Run(tc.name, func(t *testing.T) {
				withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
					stdout, _ := attachTestCobraIO(c, "")
					c.Doit.Set(c.NS, doctl.ArgActionGatewayClient, tc.name)
					require.NoError(t, RunActionGatewayMCPConfig(c))
					assert.Contains(t, stdout.String(), tc.contains)
				})
			})
		}

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Doit.Set(c.NS, doctl.ArgActionGatewayClient, "unknown-client")
			err := RunActionGatewayMCPConfig(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "unsupported --client")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Doit.Set(c.NS, doctl.ArgActionGatewayClient, "claude-code")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayName, "bad name; rm -rf /")
			err := RunActionGatewayMCPConfig(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "invalid --name")
		})
	})
}

func TestActionGatewayDataPlaneErrorAndInterstitialFormatting(t *testing.T) {
	t.Run("401 data-plane error resolves to doctl auth login next step", func(t *testing.T) {
		dpErr := &do.ActionGatewayDataPlaneError{
			StatusCode: 401,
			RequestID:  "req-401",
			Envelope:   &do.ActionGatewayErrorEnvelope{Class: "Unauthorized", Message: "Unable to authenticate you"},
		}
		se := resolveStructured(formatActionGatewayDataPlaneErr(dpErr))
		assert.Equal(t, "Unauthorized", se.Title())
		assert.Equal(t, "Unable to authenticate you", se.Reason())
		assert.Equal(t, 401, se.Status())
		assert.Equal(t, "req-401", se.RequestID())
		assert.Equal(t, "run doctl auth login", se.NextStep())
	})

	t.Run("requires_approval suppresses raw curl prose and prints approve and deny commands", func(t *testing.T) {
		var buf bytes.Buffer
		writeActionGatewayToolFailure(&buf, "exa_web_search", &do.ActionGatewayToolResult{
			Status: "failed",
			CallID: "call-1",
			Error: &do.ActionGatewayErrorEnvelope{
				Class:   "execution_failed",
				Message: "Tool requires approval. Run curl -sS -X POST ...",
			},
			Meta: map[string]any{
				"status":      "requires_approval",
				"approval_id": "appr-xyz",
				"tool_name":   "exa_web_search",
				"expires_at":  "2026-12-10T22:00:00Z",
			},
		}, do.ActionGatewayDataPlaneTarget{})

		out := buf.String()
		assert.NotContains(t, out, "curl -sS")
		assert.Contains(t, out, "doctl action-gateway approve appr-xyz")
		assert.Contains(t, out, "doctl action-gateway deny appr-xyz")
		assert.Contains(t, out, "Call ID: call-1")
	})

	t.Run("requires_authorization uses meta user_id and required_scopes", func(t *testing.T) {
		var buf bytes.Buffer
		writeActionGatewayToolFailure(&buf, "github_github_get_user", &do.ActionGatewayToolResult{
			Status: "failed",
			CallID: "call-2",
			Error: &do.ActionGatewayErrorEnvelope{
				Class:   "unauthorized",
				Message: "Open https://cloud.digitalocean.com/... raw gateway message",
			},
			Meta: map[string]any{
				"status":            "requires_authorization",
				"provider":          "github",
				"user_id":           "alice@example.com",
				"connect_url":       "https://cloud.digitalocean.com/security/connectlinks/confirm?token=abc",
				"verification_code": "ABCD-1234",
				"required_scopes":   []any{"read:user", "repo"},
			},
		}, do.ActionGatewayDataPlaneTarget{})

		out := buf.String()
		assert.NotContains(t, out, "raw gateway message")
		assert.Contains(t, out, "Verification code: ABCD-1234")
		assert.Contains(t, out, "doctl action-gateway connect github --user-id alice@example.com --scopes read:user,repo")
	})
}

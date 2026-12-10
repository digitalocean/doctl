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
	"encoding/json"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func findActionGatewaySubcommand(t *testing.T, name string) *Command {
	t.Helper()
	for _, sub := range ActionGateway().Commands() {
		if sub.Name() == name {
			return &Command{Command: sub}
		}
	}
	t.Fatalf("subcommand %q not found under action-gateway", name)
	return nil
}

func TestActionGatewayManagementCommandTrees(t *testing.T) {
	assertCommandNames(t, findActionGatewaySubcommand(t, "toolbelts"),
		"list", "search", "get", "create", "delete", "add-tools", "remove-tools", "providers", "provider-tools")
	assertCommandNames(t, findActionGatewaySubcommand(t, "mcp-servers"),
		"list", "get", "create", "update", "delete", "resync", "tools", "set-tools")
	assertCommandNames(t, findActionGatewaySubcommand(t, "output-views"),
		"list", "get", "create", "preview", "delete")
	assertCommandNames(t, findActionGatewaySubcommand(t, "sessions"),
		"list", "search", "create", "delete")
	assertCommandNames(t, findActionGatewaySubcommand(t, "users"),
		"list", "get")
	assertCommandNames(t, findActionGatewaySubcommand(t, "actor-limits"),
		"get", "set", "clear")
}

func TestActionGatewayToolbelts(t *testing.T) {
	t.Run("list, create, add-tools, remove-tools, providers, delete", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			tm.actionGateway.EXPECT().ListToolbelts(gomock.Any(), &godo.ActionGatewayToolbeltsListOptions{}).Return(&godo.ActionGatewayToolbeltsResponse{
				Toolbelts: []godo.ActionGatewayToolbeltSummary{{Name: "research", LatestVersion: "1", ToolCount: 2, Status: "active"}},
			}, nil)
			require.NoError(t, RunActionGatewayToolbeltsList(c))
			assert.Contains(t, stdout.String(), "research")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"research"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayDisplayName, "Research")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayTools, []string{"exa_web_search"})
			tm.actionGateway.EXPECT().CreateToolbelt(gomock.Any(), &godo.ActionGatewayToolbeltCreateRequest{
				Name:        "research",
				DisplayName: "Research",
				Tools:       []string{"exa_web_search"},
			}).Return(&godo.ActionGatewayToolbeltResponse{
				Toolbelt: &godo.ActionGatewayToolbelt{Name: "research", Version: "1", ToolCount: 1},
			}, nil)
			require.NoError(t, RunActionGatewayToolbeltsCreate(c))
			assert.Contains(t, stdout.String(), "research")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"research"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayTools, []string{"github_list_issues"})
			tm.actionGateway.EXPECT().AddToolbeltTools(gomock.Any(), "research", &godo.ActionGatewayToolbeltToolsRequest{
				Tools: []string{"github_list_issues"},
			}).Return(&godo.ActionGatewayToolbeltResponse{
				Toolbelt: &godo.ActionGatewayToolbelt{Name: "research", Version: "2", ToolCount: 2},
			}, nil)
			require.NoError(t, RunActionGatewayToolbeltsAddTools(c))
			assert.Contains(t, stdout.String(), "2")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"research", "exa"}
			tm.actionGateway.EXPECT().ListToolbeltProviderTools(gomock.Any(), "research", "exa", &godo.ActionGatewayToolbeltProviderOptions{}).Return(&godo.ActionGatewayToolbeltProviderToolsResponse{
				Tools: []godo.ActionGatewayToolbeltTool{{ToolSlug: "exa_web_search", Provider: "exa", Version: 1}},
			}, nil)
			require.NoError(t, RunActionGatewayToolbeltsProviderTools(c))
			assert.Contains(t, stdout.String(), "exa_web_search")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"research"}
			c.Doit.Set(c.NS, doctl.ArgForce, true)
			tm.actionGateway.EXPECT().DeleteToolbelt(gomock.Any(), "research").Return(&godo.ActionGatewayToolbeltResponse{}, nil)
			require.NoError(t, RunActionGatewayToolbeltsDelete(c))
		})
	})
}

func TestActionGatewayMCPServers(t *testing.T) {
	t.Run("create with --api-key-stdin, resync pending auth, set-tools, delete", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "mcp-secret\n")
			c.Args = []string{"internal-docs"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayEndpoint, "https://mcp.internal.example/mcp")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayTransport, "streamable_http")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayAPIKeyStdin, true)

			tm.actionGateway.EXPECT().CreateMCPServer(gomock.Any(), &godo.ActionGatewayMCPServerCreateRequest{
				ServerRef: "internal-docs",
				Endpoint:  "https://mcp.internal.example/mcp",
				Transport: "streamable_http",
				APIKey:    "mcp-secret",
			}).Return(&godo.ActionGatewayMCPServerResponse{
				MCPServer: &godo.ActionGatewayMCPServer{ServerRef: "internal-docs", SyncStatus: "synced", ToolCount: 3},
			}, nil)

			require.NoError(t, RunActionGatewayMCPServersCreate(c))
			assert.Contains(t, stdout.String(), "internal-docs")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			_, stderr := attachTestCobraIO(c, "")
			c.Args = []string{"internal-docs"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayUserID, "alice@example.com")

			tm.actionGateway.EXPECT().ResyncMCPServer(gomock.Any(), "internal-docs", &godo.ActionGatewayMCPServerResyncRequest{
				UserID: "alice@example.com",
			}).Return(&godo.ActionGatewayMCPServerResyncResponse{
				Pending: true,
				Authorization: &godo.ActionGatewayConnectionAuthorization{
					ConnectURL:       "https://cloud.digitalocean.com/mcp-auth",
					VerificationCode: "MCP-99",
				},
			}, nil)

			require.NoError(t, RunActionGatewayMCPServersResync(c))
			assert.Contains(t, stderr.String(), "https://cloud.digitalocean.com/mcp-auth")
			assert.Contains(t, stderr.String(), "MCP-99")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"internal-docs"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayEnabledTools, []string{"search_docs"})
			tm.actionGateway.EXPECT().UpdateMCPServerTools(gomock.Any(), "internal-docs", &godo.ActionGatewayMCPServerToolsUpdateRequest{
				EnabledToolSlugs: []string{"search_docs"},
			}).Return(&godo.ActionGatewayMCPServerToolsResponse{
				Tools: []godo.ActionGatewayMCPServerTool{{ToolSlug: "search_docs", Enabled: true}},
			}, nil)
			require.NoError(t, RunActionGatewayMCPServersSetTools(c))
			assert.Contains(t, stdout.String(), "search_docs")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"internal-docs"}
			c.Doit.Set(c.NS, doctl.ArgForce, true)
			tm.actionGateway.EXPECT().DeleteMCPServer(gomock.Any(), "internal-docs").Return(&godo.ActionGatewayMCPServerResponse{}, nil)
			require.NoError(t, RunActionGatewayMCPServersDelete(c))
		})
	})
}

func TestActionGatewayOutputViews(t *testing.T) {
	t.Run("create, preview with projected schema, validation, delete", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayName, "compact")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayTool, "exa_web_search")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayFields, []string{"results[].title", "results[].url"})

			tm.actionGateway.EXPECT().CreateOutputView(gomock.Any(), &godo.ActionGatewayOutputViewCreateRequest{
				Name:   "compact",
				Tool:   "exa_web_search",
				Fields: []string{"results[].title", "results[].url"},
			}).Return(&godo.ActionGatewayOutputViewResponse{
				View: &godo.ActionGatewayOutputView{ViewID: "view-1", Name: "compact", Tool: "exa_web_search", Fields: []string{"results[].title", "results[].url"}},
			}, nil)

			require.NoError(t, RunActionGatewayOutputViewsCreate(c))
			assert.Contains(t, stdout.String(), "view-1")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayTool, "exa_web_search")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayFields, []string{"results[].title"})

			tm.actionGateway.EXPECT().PreviewOutputView(gomock.Any(), gomock.Any()).Return(&godo.ActionGatewayOutputViewResponse{
				View: &godo.ActionGatewayOutputView{
					Tool:         "exa_web_search",
					Fields:       []string{"results[].title"},
					OutputSchema: json.RawMessage(`{"type":"object","properties":{"results":{"type":"array"}}}`),
				},
			}, nil)

			require.NoError(t, RunActionGatewayOutputViewsPreview(c))
			assert.Contains(t, stdout.String(), "Projected Output Schema:")
			assert.Contains(t, stdout.String(), `"results"`)
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Doit.Set(c.NS, doctl.ArgActionGatewayName, "missing-tool")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayFields, []string{"a"})
			err := RunActionGatewayOutputViewsCreate(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "--tool or --tool-id")
		})
	})
}

func TestActionGatewaySessionsUsersAndLimits(t *testing.T) {
	t.Run("sessions create, list, delete", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, stderr := attachTestCobraIO(c, "")
			c.Args = []string{"demo-session"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayActorID, "alice@example.com")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayTools, []string{"exa_web_search"})

			tm.actionGateway.EXPECT().CreateSession(gomock.Any(), &godo.ActionGatewaySessionCreateRequest{
				Name:    "demo-session",
				ActorID: "alice@example.com",
				Tools:   []string{"exa_web_search"},
			}).Return(&godo.ActionGatewaySessionCreateResponse{
				Session: &godo.ActionGatewaySessionRecord{SessionURN: "do:ag:sess:1", Name: "demo-session", ActorID: "alice@example.com"},
				MCPURL:  "https://actions.do-ai.run/sessions/sess-1/mcp",
			}, nil)

			require.NoError(t, RunActionGatewaySessionsCreate(c))
			assert.Contains(t, stdout.String(), "do:ag:sess:1")
			assert.Contains(t, stderr.String(), "https://actions.do-ai.run/sessions/sess-1/mcp")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"do:ag:sess:1"}
			c.Doit.Set(c.NS, doctl.ArgForce, true)
			tm.actionGateway.EXPECT().DeleteSession(gomock.Any(), "do:ag:sess:1").Return(nil)
			require.NoError(t, RunActionGatewaySessionsDelete(c))
		})
	})

	t.Run("users list and get", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			tm.actionGateway.EXPECT().ListUsers(gomock.Any(), &godo.ActionGatewayUsersListOptions{}).Return(&godo.ActionGatewayUsersResponse{
				UserIDs: []string{"alice@example.com", "bob@example.com"},
			}, nil)
			require.NoError(t, RunActionGatewayUsersList(c))
			assert.Contains(t, stdout.String(), "alice@example.com")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"alice@example.com"}
			tm.actionGateway.EXPECT().GetUser(gomock.Any(), "alice@example.com").Return(&godo.ActionGatewayUserResponse{
				User: &godo.ActionGatewayUser{
					UserID:      "alice@example.com",
					Sessions:    []godo.ActionGatewayUserSession{{SessionURN: "s1"}},
					Connections: []godo.ActionGatewayUserConnection{{ID: "c1", Provider: "github"}},
				},
			}, nil)
			require.NoError(t, RunActionGatewayUsersGet(c))
			assert.Contains(t, stdout.String(), "github")
		})
	})

	t.Run("actor-limits get, set, clear", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"alice@example.com"}
			tm.actionGateway.EXPECT().GetActorLimits(gomock.Any(), "alice@example.com").Return(&godo.ActionGatewayActorLimitsResponse{
				ConfiguredLimits: []godo.ActionGatewayLimitOverride{{Category: "web_search", RequestsPerMinute: "60"}},
				EffectiveLimits: &godo.ActionGatewayToolQuotas{
					WebSearchRequestsPerMinute: "60",
					WebFetchRequestsPerMinute:  "30",
				},
			}, nil)
			require.NoError(t, RunActionGatewayActorLimitsGet(c))
			assert.Contains(t, stdout.String(), "web_search")
			assert.Contains(t, stdout.String(), "60")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"alice@example.com"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayOverride, []string{"web_search=60", "native_tool_calls=120"})
			tm.actionGateway.EXPECT().SetActorLimits(gomock.Any(), "alice@example.com", &godo.ActionGatewaySetLimitsRequest{
				Overrides: []godo.ActionGatewayLimitOverride{
					{Category: "web_search", RequestsPerMinute: "60"},
					{Category: "native_tool_calls", RequestsPerMinute: "120"},
				},
			}).Return(nil)
			require.NoError(t, RunActionGatewayActorLimitsSet(c))
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"alice@example.com"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayOverride, []string{"badformat"})
			err := RunActionGatewayActorLimitsSet(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "category=requests_per_minute")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"alice@example.com"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayCategory, []string{"web_search"})
			tm.actionGateway.EXPECT().ClearActorLimits(gomock.Any(), "alice@example.com", &godo.ActionGatewayClearLimitsRequest{
				Categories: []string{"web_search"},
			}).Return(nil)
			require.NoError(t, RunActionGatewayActorLimitsClear(c))
		})
	})
}

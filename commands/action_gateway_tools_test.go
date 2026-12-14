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
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestActionGatewayToolsCommands(t *testing.T) {
	cmd := ActionGateway()
	var toolsCmd *Command
	for _, sub := range cmd.Commands() {
		if sub.Name() == "tools" {
			toolsCmd = &Command{Command: sub}
		}
	}
	require.NotNil(t, toolsCmd)
	assertCommandNames(t, toolsCmd, "list", "inspect", "search", "versions", "toolkits", "providers", "health")
}

func TestActionGatewayToolsList(t *testing.T) {
	t.Run("catalog list", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayToolkitID, "exa")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayPage, 1)
			c.Doit.Set(c.NS, doctl.ArgActionGatewayPerPage, 20)

			tm.actionGateway.EXPECT().ListTools(gomock.Any(), &godo.ActionGatewayToolListOptions{
				ToolkitID: "exa",
				Page:      1,
				PerPage:   20,
			}).Return(&godo.ActionGatewayToolsResponse{
				Tools: []godo.ActionGatewayTool{{
					ToolSlug:    "exa_web_search",
					ToolkitID:   "exa",
					Version:     "1",
					Title:       "Web Search",
					Description: "Search the web",
				}},
			}, nil)

			require.NoError(t, RunActionGatewayToolsList(c))
			assert.Contains(t, stdout.String(), "exa_web_search")
		})
	})

	t.Run("data-plane list via --default-endpoint", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, stderr := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayDefaultEndpoint, true)
			c.Doit.Set(c.NS, doctl.ArgActionGatewayPageSize, 10)

			tm.actionGateway.EXPECT().ListDataPlaneTools(gomock.Any(), do.ActionGatewayDataPlaneTarget{}, &do.ActionGatewayDataPlaneListToolsOptions{
				PageSize: 10,
			}).Return(&do.ActionGatewayDataPlaneToolsResponse{
				Tools:         []do.ActionGatewayDataPlaneTool{{Name: "exa_web_search", Version: "1", Parallelizable: true}},
				NextPageToken: "next-tok",
			}, nil)

			require.NoError(t, RunActionGatewayToolsList(c))
			assert.Contains(t, stdout.String(), "exa_web_search")
			assert.Contains(t, stderr.String(), "next-tok")
		})
	})
}

func TestActionGatewayToolsInspect(t *testing.T) {
	t.Run("catalog definition inspect uses prefix toolkit fast path", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}

			tm.actionGateway.EXPECT().ListTools(gomock.Any(), &godo.ActionGatewayToolListOptions{
				ToolkitID: "exa",
				Page:      1,
				PerPage:   100,
			}).Return(&godo.ActionGatewayToolsResponse{
				Definitions: []godo.ActionGatewayToolDefinition{{
					ToolSlug:       "exa_web_search",
					ToolkitID:      "exa",
					Version:        "1",
					Title:          "Web Search",
					Description:    "Search public web",
					Parallelizable: true,
					Auth:           &godo.ActionGatewayToolAuth{Provider: "exa", Modes: []string{"team_api_key", "shared_key"}},
					Classification: &godo.ActionGatewayToolClassification{Operation: "read", Risk: "low"},
					InputSchema:    json.RawMessage(`{"type":"object","required":["query"]}`),
				}},
				Pagination: &godo.ActionGatewayPagination{Page: 1, PerPage: 100, Total: 1},
			}, nil)

			require.NoError(t, RunActionGatewayToolsInspect(c))
			assert.Contains(t, stdout.String(), "exa_web_search")
			assert.Contains(t, stdout.String(), "team_api_key, shared_key")
			assert.Contains(t, stdout.String(), `"query"`)
		})
	})

	t.Run("data-plane inspect falls back to catalog when endpoint only exposes meta-tools", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayDefaultEndpoint, true)

			tm.actionGateway.EXPECT().ListDataPlaneTools(gomock.Any(), do.ActionGatewayDataPlaneTarget{}, &do.ActionGatewayDataPlaneListToolsOptions{
				PageSize: 100,
			}).Return(&do.ActionGatewayDataPlaneToolsResponse{
				Tools: []do.ActionGatewayDataPlaneTool{{Name: "action_search"}, {Name: "action_invoke"}, {Name: "action_code"}},
			}, nil)

			tm.actionGateway.EXPECT().ListTools(gomock.Any(), &godo.ActionGatewayToolListOptions{
				ToolkitID: "exa",
				Page:      1,
				PerPage:   100,
			}).Return(&godo.ActionGatewayToolsResponse{
				Definitions: []godo.ActionGatewayToolDefinition{{
					ToolSlug:    "exa_web_search",
					ToolkitID:   "exa",
					Version:     "v14",
					Title:       "Web Search",
					InputSchema: json.RawMessage(`{"type":"object","required":["query"]}`),
				}},
				Pagination: &godo.ActionGatewayPagination{Page: 1, PerPage: 100, Total: 1},
			}, nil)

			require.NoError(t, RunActionGatewayToolsInspect(c))
			assert.Contains(t, stdout.String(), "exa_web_search")
			assert.Contains(t, stdout.String(), `"query"`)
		})
	})

	t.Run("not found returns descriptive error", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"nonexistent_tool"}
			tm.actionGateway.EXPECT().ListTools(gomock.Any(), &godo.ActionGatewayToolListOptions{
				ToolkitID: "nonexistent",
				Page:      1,
				PerPage:   100,
			}).Return(&godo.ActionGatewayToolsResponse{
				Pagination: &godo.ActionGatewayPagination{Page: 1, PerPage: 100, Total: 0},
			}, nil)
			tm.actionGateway.EXPECT().SearchTools(gomock.Any(), &godo.ActionGatewayToolSearchOptions{
				Query:    "nonexistent_tool",
				PageSize: 25,
			}).Return(&godo.ActionGatewaySearchToolsResponse{}, nil)
			tm.actionGateway.EXPECT().ListTools(gomock.Any(), &godo.ActionGatewayToolListOptions{
				Page:    1,
				PerPage: 100,
			}).Return(&godo.ActionGatewayToolsResponse{
				Pagination: &godo.ActionGatewayPagination{Page: 1, PerPage: 100, Total: 0},
			}, nil)

			err := RunActionGatewayToolsInspect(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "not found")
		})
	})
}

func TestActionGatewayToolsSearchVersionsToolkitsProvidersHealth(t *testing.T) {
	t.Run("catalog search", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"issue"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, []string{"github"})
			c.Doit.Set(c.NS, doctl.ArgActionGatewayPageSize, 10)

			tm.actionGateway.EXPECT().SearchTools(gomock.Any(), &godo.ActionGatewayToolSearchOptions{
				Query:     "issue",
				Providers: []string{"github"},
				PageSize:  10,
			}).Return(&godo.ActionGatewaySearchToolsResponse{
				Tools: []godo.ActionGatewayToolSearchResult{{ToolSlug: "github_create_issue", Provider: "github", Version: 1}},
			}, nil)

			require.NoError(t, RunActionGatewayToolsSearch(c))
			assert.Contains(t, stdout.String(), "github_create_issue")
		})
	})

	t.Run("versions", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}

			tm.actionGateway.EXPECT().ListToolVersions(gomock.Any(), "exa_web_search", &godo.ActionGatewayCursorOptions{}).Return(&godo.ActionGatewayToolVersionsResponse{
				Versions: []godo.ActionGatewayToolVersionRelease{{
					ToolSlug: "exa_web_search",
					Version:  "2",
					Latest:   true,
					Breaking: false,
					Changes:  []godo.ActionGatewayToolVersionChange{{Type: "inputPropertyAdded", Path: "fresh"}},
				}},
			}, nil)

			require.NoError(t, RunActionGatewayToolsVersions(c))
			assert.Contains(t, stdout.String(), "inputPropertyAdded:fresh")
		})
	})

	t.Run("toolkits", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			tm.actionGateway.EXPECT().ListToolkits(gomock.Any()).Return(&godo.ActionGatewayToolkitsResponse{
				Toolkits: []godo.ActionGatewayToolkit{{ID: "exa", Name: "Exa", Categories: []string{"search"}}},
			}, nil)

			require.NoError(t, RunActionGatewayToolsToolkits(c))
			assert.Contains(t, stdout.String(), "Exa")
		})
	})

	t.Run("providers list and search", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			tm.actionGateway.EXPECT().ListProviders(gomock.Any()).Return(&godo.ActionGatewayProvidersResponse{
				Providers: []godo.ActionGatewayProvider{{Name: "github", DisplayName: "GitHub", AuthTypes: []string{"oauth2"}}},
			}, nil)
			require.NoError(t, RunActionGatewayToolsProviders(c))
			assert.Contains(t, stdout.String(), "GitHub")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayQuery, "git")
			tm.actionGateway.EXPECT().SearchProviders(gomock.Any(), &godo.ActionGatewayProviderSearchOptions{Query: "git"}).Return(&godo.ActionGatewaySearchProvidersResponse{
				Providers: []godo.ActionGatewayProvider{{Name: "github", DisplayName: "GitHub"}},
			}, nil)
			require.NoError(t, RunActionGatewayToolsProviders(c))
			assert.Contains(t, stdout.String(), "github")
		})
	})

	t.Run("health modes", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProviders, true)
			tm.actionGateway.EXPECT().ListProviderHealth(gomock.Any(), &godo.ActionGatewayHealthOptions{}).Return(&godo.ActionGatewayProviderHealthResponse{
				Providers: []godo.ActionGatewayProviderHealth{{
					Provider: "exa",
					Health:   &godo.ActionGatewayHealthMetrics{DataStatus: "ok", UptimePercentage: 99.9, LatencyP50MS: 120.5},
				}},
			}, nil)
			require.NoError(t, RunActionGatewayToolsHealth(c))
			assert.Contains(t, stdout.String(), "99.90%")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"exa_web_search"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayWindow, "24h")
			tm.actionGateway.EXPECT().GetToolHealth(gomock.Any(), "exa_web_search", &godo.ActionGatewayToolHealthOptions{
				Window: "24h",
			}).Return(&godo.ActionGatewayGetToolHealthResponse{
				Tool: &godo.ActionGatewayToolHealth{
					ToolSlug: "exa_web_search",
					Provider: "exa",
					Health:   &godo.ActionGatewayHealthMetrics{DataStatus: "ok", UptimePercentage: 100.0},
				},
			}, nil)
			require.NoError(t, RunActionGatewayToolsHealth(c))
			assert.Contains(t, stdout.String(), "exa_web_search")
		})
	})
}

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

func TestActionGatewayEndpointsCommandTree(t *testing.T) {
	cmd := ActionGateway()
	var epCmd *Command
	for _, sub := range cmd.Commands() {
		if sub.Name() == "endpoints" {
			epCmd = &Command{Command: sub}
		}
	}
	require.NotNil(t, epCmd)
	assertCommandNames(t, epCmd, "list", "search", "get", "create", "update", "delete", "versions")

	var vCmd *Command
	for _, sub := range epCmd.Commands() {
		if sub.Name() == "versions" {
			vCmd = &Command{Command: sub}
		}
	}
	require.NotNil(t, vCmd)
	assertCommandNames(t, vCmd, "list", "get", "create", "promote", "delete")
}

func TestActionGatewayEndpointsCRUD(t *testing.T) {
	t.Run("list endpoints", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayActorID, "alice@example.com")

			tm.actionGateway.EXPECT().ListEndpoints(gomock.Any(), &godo.ActionGatewayEndpointListOptions{
				ActorID: "alice@example.com",
			}).Return(&godo.ActionGatewayEndpointsResponse{
				Endpoints: []godo.ActionGatewayEndpoint{{
					ID:            "ep-1",
					Name:          "default",
					ActorID:       "alice@example.com",
					IsUserDefault: true,
					MCPURL:        "https://actions.do-ai.run/endpoints/ep-1/mcp",
					HeadVersion:   &godo.ActionGatewayEndpointVersion{ID: "ep-1.v1", VersionNumber: 1},
				}},
			}, nil)

			require.NoError(t, RunActionGatewayEndpointsList(c))
			assert.Contains(t, stdout.String(), "ep-1")
			assert.Contains(t, stdout.String(), "user")
		})
	})

	t.Run("create endpoint with policy, tools, vpc, and insights", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"research-bot"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayActorID, "bot@example.com")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayTools, []string{"exa_web_search"})
			c.Doit.Set(c.NS, doctl.ArgActionGatewayPolicy, `{"defaultAction":"ask"}`)
			c.Doit.Set(c.NS, doctl.ArgActionGatewayConfig, `{"mode":"strict"}`)
			c.Doit.Set(c.NS, doctl.ArgActionGatewayVPCUUID, "vpc-123")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayInsightsLogs, true)

			trueVal := true
			tm.actionGateway.EXPECT().CreateEndpoint(gomock.Any(), &godo.ActionGatewayEndpointCreateRequest{
				Name: "research-bot",
				Version: &godo.ActionGatewayEndpointVersionSpec{
					ActorID: "bot@example.com",
					Tools:   []string{"exa_web_search"},
					Policy:  &godo.ActionGatewaySessionPolicy{DefaultAction: "ask"},
					Config:  json.RawMessage(`{"mode":"strict"}`),
					Network: &godo.ActionGatewayEndpointNetwork{VPCUUID: "vpc-123"},
				},
				Insights: &godo.ActionGatewaySessionInsights{Logs: &trueVal},
			}).Return(&godo.ActionGatewayEndpointPublishResponse{
				Endpoint: &godo.ActionGatewayEndpoint{ID: "ep-2", Name: "research-bot"},
				Version:  &godo.ActionGatewayEndpointVersion{ID: "ep-2.v1", VersionNumber: 1},
				MCPURL:   "https://actions.do-ai.run/endpoints/ep-2/mcp",
			}, nil)

			require.NoError(t, RunActionGatewayEndpointsCreate(c))
			assert.Contains(t, stdout.String(), "ep-2")
			assert.Contains(t, stdout.String(), "ep-2.v1")
		})
	})

	t.Run("create rejects --tools and --empty-tools together", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"bot"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayTools, []string{"exa_web_search"})
			c.Doit.Set(c.NS, doctl.ArgActionGatewayEmptyTools, true)

			err := RunActionGatewayEndpointsCreate(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "--empty-tools")
		})
	})

	t.Run("update requires at least one field", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"ep-1"}
			err := RunActionGatewayEndpointsUpdate(c)
			require.Error(t, err)
		})
	})

	t.Run("update renames endpoint", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"ep-1"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayName, "renamed")

			tm.actionGateway.EXPECT().UpdateEndpoint(gomock.Any(), "ep-1", &godo.ActionGatewayEndpointUpdateRequest{
				Name: "renamed",
			}).Return(&godo.ActionGatewayEndpointResponse{
				Endpoint: &godo.ActionGatewayEndpoint{ID: "ep-1", Name: "renamed"},
			}, nil)

			require.NoError(t, RunActionGatewayEndpointsUpdate(c))
			assert.Contains(t, stdout.String(), "renamed")
		})
	})

	t.Run("delete requires --force when non-interactive", func(t *testing.T) {
		prevInteractive := Interactive
		Interactive = false
		t.Cleanup(func() { Interactive = prevInteractive })

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"ep-1"}
			err := RunActionGatewayEndpointsDelete(c)
			assert.ErrorIs(t, err, errConfirmationRequired)
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"ep-1"}
			c.Doit.Set(c.NS, doctl.ArgForce, true)
			tm.actionGateway.EXPECT().DeleteEndpoint(gomock.Any(), "ep-1").Return(nil)
			require.NoError(t, RunActionGatewayEndpointsDelete(c))
		})
	})
}

func TestActionGatewayEndpointVersions(t *testing.T) {
	t.Run("list, get, create, promote, delete versions", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"ep-1"}
			tm.actionGateway.EXPECT().ListEndpointVersions(gomock.Any(), "ep-1", &godo.ActionGatewayCursorOptions{}).Return(&godo.ActionGatewayEndpointVersionsResponse{
				Versions: []godo.ActionGatewayEndpointVersion{{ID: "ep-1.v2", EndpointID: "ep-1", VersionNumber: 2}},
			}, nil)
			require.NoError(t, RunActionGatewayEndpointVersionsList(c))
			assert.Contains(t, stdout.String(), "ep-1.v2")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"ep-1.v2"}
			tm.actionGateway.EXPECT().GetEndpointVersion(gomock.Any(), "ep-1.v2").Return(&godo.ActionGatewayEndpointVersionResponse{
				Version: &godo.ActionGatewayEndpointVersion{ID: "ep-1.v2", EndpointID: "ep-1", VersionNumber: 2},
			}, nil)
			require.NoError(t, RunActionGatewayEndpointVersionsGet(c))
			assert.Contains(t, stdout.String(), "ep-1.v2")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"ep-1"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayEmptyTools, true)
			tm.actionGateway.EXPECT().CreateEndpointVersion(gomock.Any(), "ep-1", &godo.ActionGatewayEndpointVersionSpec{
				Tools: []string{},
			}).Return(&godo.ActionGatewayEndpointPublishResponse{
				Version:       &godo.ActionGatewayEndpointVersion{ID: "ep-1.v3", EndpointID: "ep-1", VersionNumber: 3},
				VersionMCPURL: "https://actions.do-ai.run/endpoints/ep-1/versions/ep-1.v3/mcp",
			}, nil)
			require.NoError(t, RunActionGatewayEndpointVersionsCreate(c))
			assert.Contains(t, stdout.String(), "ep-1.v3")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"ep-1", "ep-1.v1"}
			tm.actionGateway.EXPECT().PromoteEndpointVersion(gomock.Any(), "ep-1", &godo.ActionGatewayEndpointPromotionRequest{
				VersionID: "ep-1.v1",
			}).Return(&godo.ActionGatewayEndpointPublishResponse{
				Version: &godo.ActionGatewayEndpointVersion{ID: "ep-1.v4", EndpointID: "ep-1", VersionNumber: 4},
			}, nil)
			require.NoError(t, RunActionGatewayEndpointVersionsPromote(c))
			assert.Contains(t, stdout.String(), "ep-1.v4")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"ep-1.v1"}
			c.Doit.Set(c.NS, doctl.ArgForce, true)
			tm.actionGateway.EXPECT().DeleteEndpointVersion(gomock.Any(), "ep-1.v1").Return(nil)
			require.NoError(t, RunActionGatewayEndpointVersionsDelete(c))
		})
	})
}

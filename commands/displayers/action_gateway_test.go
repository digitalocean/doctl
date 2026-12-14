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

package displayers

import (
	"bytes"
	"testing"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestActionGatewayDisplayers_NilSafeAndColsMatch(t *testing.T) {
	items := []Displayable{
		&ActionGatewaySearchResults{},
		&ActionGatewayApprovalDecision{},
		&ActionGatewayDataPlaneTools{},
		&ActionGatewayTools{},
		&ActionGatewayToolSearchResults{},
		&ActionGatewayToolVersions{},
		&ActionGatewayToolkits{},
		&ActionGatewayProviders{},
		&ActionGatewayProviderHealth{},
		&ActionGatewayToolHealth{},
		&ActionGatewayEndpoints{},
		&ActionGatewayEndpointVersions{},
		&ActionGatewayConnections{},
		&ActionGatewayProviderCredentials{},
	}

	for _, item := range items {
		cols := item.Cols()
		colMap := item.ColMap()
		assert.NotEmpty(t, cols)
		for _, col := range cols {
			_, ok := colMap[col]
			assert.True(t, ok, "missing ColMap entry for column %q", col)
		}
		assert.NotPanics(t, func() { _ = item.KV() })
		var buf bytes.Buffer
		require.NoError(t, item.JSON(&buf))
	}
}

func TestActionGatewayDisplayers_PopulatedValues(t *testing.T) {
	now := &godo.Timestamp{Time: time.Date(2026, 12, 10, 15, 0, 0, 0, time.UTC)}

	t.Run("search results", func(t *testing.T) {
		d := &ActionGatewaySearchResults{
			Response: &do.ActionGatewayDataPlaneSearchResponse{
				Status: "succeeded",
				Output: &do.ActionGatewayDataPlaneSearchOutput{
					Results: []do.ActionGatewayDataPlaneSearchGroup{{
						Index:   1,
						UseCase: "search the web",
						Results: []do.ActionGatewayDataPlaneSearchHit{{
							Name:        "exa_web_search",
							Version:     "1",
							Title:       "Web Search",
							Description: "Search public web",
							Score:       0.92,
						}},
					}},
				},
			},
		}
		kv := d.KV()
		require.Len(t, kv, 1)
		assert.Equal(t, "exa_web_search", kv[0]["Tool"])
		assert.Equal(t, "0.92", kv[0]["Score"])
	})

	t.Run("endpoints and versions", func(t *testing.T) {
		ep := &ActionGatewayEndpoints{
			Endpoints: []godo.ActionGatewayEndpoint{{
				ID:            "ep-1",
				Name:          "my-ep",
				ActorID:       "alice",
				IsUserDefault: true,
				HeadVersion:   &godo.ActionGatewayEndpointVersion{ID: "ep-1.v2", VersionNumber: 2},
				MCPURL:        "https://actions.do-ai.run/mcp/endpoint/ep-1",
				UpdatedAt:     now,
			}},
		}
		kv := ep.KV()
		require.Len(t, kv, 1)
		assert.Equal(t, "user", kv[0]["Default"])
		assert.Equal(t, "ep-1.v2", kv[0]["HeadVersion"])
		assert.Equal(t, "2026-12-10T15:00:00Z", kv[0]["UpdatedAt"])

		v := &ActionGatewayEndpointVersions{
			Versions: []godo.ActionGatewayEndpointVersion{
				{
					ID:            "ep-1.v2",
					EndpointID:    "ep-1",
					VersionNumber: 2,
					Policy:        &godo.ActionGatewaySessionPolicy{DefaultAction: "ask"},
					Tools: &godo.ActionGatewayEndpointVersionToolSet{
						References: []godo.ActionGatewaySessionToolReference{{Kind: "tool", Name: "exa_web_search"}},
					},
					CreatedAt: now,
				},
				{
					ID:            "ep-1.v1",
					EndpointID:    "ep-1",
					VersionNumber: 1,
					Policy:        &godo.ActionGatewaySessionPolicy{DefaultAction: "SESSION_POLICY_ACTION_UNSPECIFIED"},
					CreatedAt:     now,
				},
			},
		}
		vkv := v.KV()
		require.Len(t, vkv, 2)
		assert.Equal(t, "ask", vkv[0]["DefaultAction"])
		assert.Equal(t, "1 pinned", vkv[0]["Tools"])
		assert.Equal(t, "ask (default)", vkv[1]["DefaultAction"])
		assert.Equal(t, "all", vkv[1]["Tools"])
	})

	t.Run("health status normalization", func(t *testing.T) {
		h := &ActionGatewayToolHealth{
			Tools: []godo.ActionGatewayToolHealth{{
				ToolSlug: "exa_web_search",
				Provider: "exa",
				Health:   &godo.ActionGatewayHealthMetrics{DataStatus: "HEALTH_DATA_STATUS_NO_DATA"},
			}},
		}
		hkv := h.KV()
		require.Len(t, hkv, 1)
		assert.Equal(t, "no_data", hkv[0]["Status"])
	})

	t.Run("credentials and connections", func(t *testing.T) {
		creds := &ActionGatewayProviderCredentials{
			Credentials: []godo.ActionGatewayProviderCredential{{
				ID:          "cred-1",
				Provider:    "exa",
				DisplayName: "Prod",
				Kind:        godo.ActionGatewayProviderCredentialKindAPIKey,
				Status:      godo.ActionGatewayProviderCredentialStatusActive,
				CreatedAt:   now,
			}},
		}
		ckv := creds.KV()
		require.Len(t, ckv, 1)
		assert.Equal(t, "api_key", ckv[0]["Kind"])
		assert.Equal(t, "active", ckv[0]["Status"])
	})
}

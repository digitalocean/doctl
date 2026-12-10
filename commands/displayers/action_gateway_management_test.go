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

	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestActionGatewayManagementDisplayers_NilSafeAndColsMatch(t *testing.T) {
	items := []Displayable{
		&ActionGatewayToolbeltSummaries{},
		&ActionGatewayToolbelts{},
		&ActionGatewayToolbeltProviders{},
		&ActionGatewayToolbeltTools{},
		&ActionGatewayMCPServers{},
		&ActionGatewayMCPServerTools{},
		&ActionGatewayOutputViews{},
		&ActionGatewaySessions{},
		&ActionGatewayUsers{},
		&ActionGatewayUserDetail{},
		&ActionGatewayActorLimits{},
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

func TestActionGatewayActorLimitsDisplayer(t *testing.T) {
	d := &ActionGatewayActorLimits{
		ActorID: "alice",
		Response: &godo.ActionGatewayActorLimitsResponse{
			ConfiguredLimits: []godo.ActionGatewayLimitOverride{
				{Category: "web_search", RequestsPerMinute: "75"},
				{Category: "custom_cat", RequestsPerMinute: "10"},
			},
			EffectiveLimits: &godo.ActionGatewayToolQuotas{
				WebSearchRequestsPerMinute:          "75",
				WebFetchRequestsPerMinute:           "30",
				NativeToolCallsRequestsPerMinute:    "100",
				NonNativeToolCallsRequestsPerMinute: "50",
			},
		},
	}
	kv := d.KV()
	require.Len(t, kv, 5)
	assert.Equal(t, "web_search", kv[0]["Category"])
	assert.Equal(t, "75", kv[0]["EffectiveRPM"])
	assert.Equal(t, "75", kv[0]["OverrideRPM"])
	assert.Equal(t, "custom_cat", kv[4]["Category"])
}

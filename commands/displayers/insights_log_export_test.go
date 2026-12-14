/*
Copyright 2018 The Doctl Authors All rights reserved.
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

	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestInsightsLogExportDestinationDisplayer(t *testing.T) {
	updatedAt := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	displayer := &InsightsLogExportDestination{Destination: &godo.InsightsLogExportDestination{
		UUID:     "dest-uuid",
		Name:     "Grafana Cloud",
		Endpoint: "https://otlp.example.com/otlp",
		Enabled:  true,
		Headers: []godo.InsightsLogExportDestinationHeader{
			{Name: "X-Scope-OrgID", Value: "tenant-1"},
			{Name: "Authorization", Secret: true, SecretConfigured: true},
		},
		Status:    &godo.InsightsLogExportDestinationStatus{DeliveryStatus: godo.InsightsLogExportDeliveryStatusActive},
		UpdatedAt: updatedAt,
	}}

	require.Len(t, displayer.KV(), 1)
	assert.Equal(t, "X-Scope-OrgID=tenant-1,Authorization=<secret>", displayer.KV()[0]["Headers"])
	assert.Equal(t, godo.InsightsLogExportDeliveryStatusActive, displayer.KV()[0]["DeliveryStatus"])
	assert.Equal(t, updatedAt.Format(time.RFC3339), displayer.KV()[0]["UpdatedAt"])

	var output bytes.Buffer
	require.NoError(t, displayer.JSON(&output))
	assert.Contains(t, output.String(), `"uuid": "dest-uuid"`)
	assert.NotContains(t, output.String(), "Bearer")
}

func TestInsightsLogExportPolicyDisplayer(t *testing.T) {
	displayer := &InsightsLogExportPolicy{Policy: &godo.InsightsLogExportPolicy{
		UUID:            "policy-uuid",
		Name:            "nyc3 droplets",
		DestinationUUID: "dest-uuid",
		Region:          "nyc3",
		Enabled:         true,
		ResourceURNs:    []string{"do:droplet:12345", "do:droplet:67890"},
	}}

	require.Len(t, displayer.KV(), 1)
	assert.Equal(t, "do:droplet:12345,do:droplet:67890", displayer.KV()[0]["ResourceURNs"])
	assert.Equal(t, "nyc3", displayer.KV()[0]["Region"])
}

func TestInsightsLogExportTestResultDisplayer(t *testing.T) {
	displayer := &InsightsLogExportTestResult{Result: &godo.InsightsLogExportTestResult{
		Success: false,
		Error: &godo.InsightsLogExportDeliveryError{
			Code:       godo.InsightsLogExportErrorCodeTimeout,
			HTTPStatus: 504,
			Message:    "timed out",
		},
	}}

	require.Len(t, displayer.KV(), 1)
	assert.Equal(t, false, displayer.KV()[0]["Success"])
	assert.Equal(t, godo.InsightsLogExportErrorCodeTimeout, displayer.KV()[0]["ErrorCode"])
	assert.Equal(t, 504, displayer.KV()[0]["HTTPStatus"])
	assert.Equal(t, "timed out", displayer.KV()[0]["Message"])
}

func TestFormatInsightsLogExportHeaders(t *testing.T) {
	assert.Equal(t, "", formatInsightsLogExportHeaders(nil))
	assert.Equal(t, "Authorization=<secret unset>", formatInsightsLogExportHeaders([]godo.InsightsLogExportDestinationHeader{
		{Name: "Authorization", Secret: true},
	}))
}

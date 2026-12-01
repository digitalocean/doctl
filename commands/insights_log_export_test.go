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

package commands

import (
	"bytes"
	"errors"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var testInsightsLogExportDestination = godo.InsightsLogExportDestination{
	UUID:     "dest-uuid",
	Name:     "Grafana Cloud",
	Endpoint: "https://otlp.example.com/otlp",
	Enabled:  true,
	Headers: []godo.InsightsLogExportDestinationHeader{
		{Name: "X-Scope-OrgID", Value: "tenant-1"},
		{Name: "Authorization", Secret: true, SecretConfigured: true},
	},
	Status: &godo.InsightsLogExportDestinationStatus{
		DeliveryStatus: godo.InsightsLogExportDeliveryStatusActive,
	},
}

var testInsightsLogExportPolicy = godo.InsightsLogExportPolicy{
	UUID:            "policy-uuid",
	Name:            "nyc3 droplets",
	DestinationUUID: "dest-uuid",
	Region:          "nyc3",
	Enabled:         true,
	ResourceURNs:    []string{"do:droplet:12345"},
}

func TestInsightsLogExportCommand(t *testing.T) {
	cmd := InsightsLogExport()
	assertCommandNames(t, cmd, "destination", "policy")
}

func TestInsightsLogExportDestinationCommand(t *testing.T) {
	cmd := InsightsLogExportDestination()
	assertCommandNames(t, cmd, "create", "get", "list", "update", "delete", "test")

	deleteCommand, _, err := cmd.Find([]string{"delete"})
	require.NoError(t, err)
	forceFlag := deleteCommand.Flags().Lookup(doctl.ArgForce)
	require.NotNil(t, forceFlag)
	assert.Equal(t, doctl.ArgShortForce, forceFlag.Shorthand)
}

func TestInsightsLogExportPolicyCommand(t *testing.T) {
	cmd := InsightsLogExportPolicy()
	assertCommandNames(t, cmd, "create", "get", "list", "update", "delete")
}

func TestRunInsightsLogExportDestinationCreate(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		request := &godo.InsightsLogExportDestinationCreateRequest{
			Name:     "Grafana Cloud",
			Endpoint: "https://otlp.example.com/otlp",
			Headers: []godo.InsightsLogExportHeader{
				{Name: "X-Scope-OrgID", Value: "tenant-1"},
				{Name: "Authorization", Value: "Bearer secret", Secret: true},
			},
			Enabled: godo.PtrTo(true),
		}
		tm.insights.EXPECT().CreateLogExportDestination(request).Return(&testInsightsLogExportDestination, nil)

		config.Doit.Set(config.NS, doctl.ArgInsightsName, "Grafana Cloud")
		config.Doit.Set(config.NS, doctl.ArgInsightsEndpoint, "https://otlp.example.com/otlp")
		config.Doit.Set(config.NS, doctl.ArgInsightsHeader, map[string]string{"X-Scope-OrgID": "tenant-1"})
		config.Doit.Set(config.NS, doctl.ArgInsightsHeaderSecret, map[string]string{"Authorization": "Bearer secret"})
		config.Doit.Set(config.NS, doctl.ArgInsightsEnabled, true)

		require.NoError(t, RunInsightsLogExportDestinationCreate(config))
	})
}

func TestRunInsightsLogExportDestinationCreateRequiresHTTPS(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgInsightsName, "Bad")
		config.Doit.Set(config.NS, doctl.ArgInsightsEndpoint, "http://example.com")

		err := RunInsightsLogExportDestinationCreate(config)
		require.EqualError(t, err, "endpoint must be a valid HTTPS URL")
	})
}

func TestRunInsightsLogExportDestinationGet(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.insights.EXPECT().GetLogExportDestination("dest-uuid").Return(&testInsightsLogExportDestination, nil)
		config.Args = []string{"dest-uuid"}

		require.NoError(t, RunInsightsLogExportDestinationGet(config))
	})
}

func TestRunInsightsLogExportDestinationList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		options := &godo.InsightsLogExportDestinationListOptions{
			Page:          2,
			PerPage:       25,
			Sort:          godo.InsightsLogExportDestinationSortName,
			SortDirection: godo.InsightsLogExportSortDescending,
			Name:          "graf",
			Enabled:       godo.PtrTo(false),
		}
		tm.insights.EXPECT().ListLogExportDestinations(options).Return(&godo.InsightsLogExportDestinationList{
			Destinations: []godo.InsightsLogExportDestination{testInsightsLogExportDestination},
			Pagination:   &godo.InsightsLogExportPagination{Page: 2, Pages: 3, PerPage: 25, Total: 60},
		}, nil)

		config.Doit.Set(config.NS, doctl.ArgInsightsPage, 2)
		config.Doit.Set(config.NS, doctl.ArgInsightsPerPage, 25)
		config.Doit.Set(config.NS, doctl.ArgInsightsSort, "name")
		config.Doit.Set(config.NS, doctl.ArgInsightsSortDirection, "desc")
		config.Doit.Set(config.NS, doctl.ArgInsightsName, "graf")
		config.Doit.Set(config.NS, doctl.ArgInsightsEnabled, false)

		require.NoError(t, RunInsightsLogExportDestinationList(config))
	})
}

func TestRunInsightsLogExportDestinationUpdateOverlaysWritableHeaders(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		updated := testInsightsLogExportDestination
		updated.Name = "Grafana Cloud Prod"
		request := &godo.InsightsLogExportDestinationUpdateRequest{
			Name: godo.PtrTo("Grafana Cloud Prod"),
			Headers: []godo.InsightsLogExportHeader{
				{Name: "X-Scope-OrgID", Value: "tenant-2"},
				{Name: "Authorization", Secret: true},
			},
		}
		tm.insights.EXPECT().GetLogExportDestination("dest-uuid").Return(&testInsightsLogExportDestination, nil)
		tm.insights.EXPECT().UpdateLogExportDestination("dest-uuid", request).Return(&updated, nil)

		config.Args = []string{"dest-uuid"}
		config.Doit.Set(config.NS, doctl.ArgInsightsName, "Grafana Cloud Prod")
		config.Doit.Set(config.NS, doctl.ArgInsightsHeader, map[string]string{"X-Scope-OrgID": "tenant-2"})

		require.NoError(t, RunInsightsLogExportDestinationUpdate(config))
	})
}

func TestRunInsightsLogExportDestinationUpdateEnabledOnlyUsesWritableHeaders(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		updated := testInsightsLogExportDestination
		updated.Enabled = false
		request := &godo.InsightsLogExportDestinationUpdateRequest{
			Enabled: godo.PtrTo(false),
			Headers: []godo.InsightsLogExportHeader{
				{Name: "X-Scope-OrgID", Value: "tenant-1"},
				{Name: "Authorization", Secret: true},
			},
		}
		tm.insights.EXPECT().GetLogExportDestination("dest-uuid").Return(&testInsightsLogExportDestination, nil)
		tm.insights.EXPECT().UpdateLogExportDestination("dest-uuid", request).Return(&updated, nil)

		config.Args = []string{"dest-uuid"}
		config.Doit.Set(config.NS, doctl.ArgInsightsEnabled, false)

		require.NoError(t, RunInsightsLogExportDestinationUpdate(config))
	})
}

func TestRunInsightsLogExportDestinationUpdateRequestFileOmitsHeadersKeepsSecrets(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		updated := testInsightsLogExportDestination
		updated.Name = "renamed"
		request := &godo.InsightsLogExportDestinationUpdateRequest{
			Name: godo.PtrTo("renamed"),
			Headers: []godo.InsightsLogExportHeader{
				{Name: "X-Scope-OrgID", Value: "tenant-1"},
				{Name: "Authorization", Secret: true},
			},
		}
		tm.insights.EXPECT().GetLogExportDestination("dest-uuid").Return(&testInsightsLogExportDestination, nil)
		tm.insights.EXPECT().UpdateLogExportDestination("dest-uuid", request).Return(&updated, nil)

		config.Args = []string{"dest-uuid"}
		config.Doit.Set(config.NS, doctl.ArgInsightsRequestFile, writeInsightsTestFile(t, `{"name":"renamed"}`))

		require.NoError(t, RunInsightsLogExportDestinationUpdate(config))
	})
}

func TestRunInsightsLogExportDestinationUpdateRequestFileEmptyHeadersClears(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		updated := testInsightsLogExportDestination
		updated.Headers = nil
		request := &godo.InsightsLogExportDestinationUpdateRequest{
			Name:    godo.PtrTo("cleared"),
			Headers: []godo.InsightsLogExportHeader{},
		}
		tm.insights.EXPECT().GetLogExportDestination("dest-uuid").Return(&testInsightsLogExportDestination, nil)
		tm.insights.EXPECT().UpdateLogExportDestination("dest-uuid", request).Return(&updated, nil)

		config.Args = []string{"dest-uuid"}
		config.Doit.Set(config.NS, doctl.ArgInsightsRequestFile, writeInsightsTestFile(t, `{"name":"cleared","headers":[]}`))

		require.NoError(t, RunInsightsLogExportDestinationUpdate(config))
	})
}

func TestRunInsightsLogExportPolicyUpdateRequestFileOmitsResourceURNsKeepsCurrent(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		updated := testInsightsLogExportPolicy
		updated.Enabled = false
		request := &godo.InsightsLogExportPolicyUpdateRequest{
			Enabled:      godo.PtrTo(false),
			ResourceURNs: []string{"do:droplet:12345"},
		}
		tm.insights.EXPECT().GetLogExportPolicy("policy-uuid").Return(&testInsightsLogExportPolicy, nil)
		tm.insights.EXPECT().UpdateLogExportPolicy("policy-uuid", request).Return(&updated, nil)

		config.Args = []string{"policy-uuid"}
		config.Doit.Set(config.NS, doctl.ArgInsightsRequestFile, writeInsightsTestFile(t, `{"enabled":false}`))

		require.NoError(t, RunInsightsLogExportPolicyUpdate(config))
	})
}

func TestRunInsightsLogExportDestinationDelete(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.insights.EXPECT().DeleteLogExportDestination("dest-uuid").Return(nil)
		config.Args = []string{"dest-uuid"}
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		require.NoError(t, RunInsightsLogExportDestinationDelete(config))
	})
}

func TestRunInsightsLogExportDestinationDeleteRequiresConfirmation(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, _ *tcMocks) {
		config.Args = []string{"dest-uuid"}
		require.ErrorIs(t, RunInsightsLogExportDestinationDelete(config), errConfirmationRequired)
	})
}

func TestRunInsightsLogExportDestinationTestByUUID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		result := &godo.InsightsLogExportTestResult{
			Success: false,
			Error: &godo.InsightsLogExportDeliveryError{
				Code:       godo.InsightsLogExportErrorCodeAuthenticationFailed,
				HTTPStatus: 401,
				Message:    "unauthorized",
			},
		}
		tm.insights.EXPECT().TestLogExportDestination("dest-uuid").Return(result, nil)
		config.Args = []string{"dest-uuid"}
		var out bytes.Buffer
		config.Out = &out

		require.ErrorIs(t, RunInsightsLogExportDestinationTest(config), errInsightsLogExportDeliveryTestFailed)
		assert.Contains(t, out.String(), "Delivery test failed")
		assert.Contains(t, out.String(), "ERROR_CODE_AUTHENTICATION_FAILED")
		assert.Contains(t, out.String(), "unauthorized")
	})
}

func TestRunInsightsLogExportDestinationTestConfig(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		request := &godo.InsightsLogExportDestinationConfig{
			Endpoint: "https://otlp.example.com/otlp",
			Headers: []godo.InsightsLogExportHeader{
				{Name: "Authorization", Value: "Bearer x", Secret: true},
			},
		}
		tm.insights.EXPECT().TestLogExportDestinationConfig(request).Return(&godo.InsightsLogExportTestResult{Success: true}, nil)
		config.Doit.Set(config.NS, doctl.ArgInsightsEndpoint, "https://otlp.example.com/otlp")
		config.Doit.Set(config.NS, doctl.ArgInsightsHeaderSecret, map[string]string{"Authorization": "Bearer x"})
		var out bytes.Buffer
		config.Out = &out

		require.NoError(t, RunInsightsLogExportDestinationTest(config))
		assert.Contains(t, out.String(), "Delivery test succeeded")
	})
}

func TestRunInsightsLogExportDestinationTestConfigAPIError(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		request := &godo.InsightsLogExportDestinationConfig{
			Endpoint: "https://otlp.example.com/otlp",
			Headers:  []godo.InsightsLogExportHeader{},
		}
		apiErr := errors.New("rate limited")
		tm.insights.EXPECT().TestLogExportDestinationConfig(request).Return(nil, apiErr)
		config.Doit.Set(config.NS, doctl.ArgInsightsEndpoint, "https://otlp.example.com/otlp")

		err := RunInsightsLogExportDestinationTest(config)
		require.ErrorIs(t, err, apiErr)
		assert.NotErrorIs(t, err, errInsightsLogExportDeliveryTestFailed)
	})
}

func TestRunInsightsLogExportDestinationTestJSONSkipsStatusLine(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		prev := Output
		Output = "json"
		t.Cleanup(func() { Output = prev })

		tm.insights.EXPECT().TestLogExportDestination("dest-uuid").Return(&godo.InsightsLogExportTestResult{Success: true}, nil)
		config.Args = []string{"dest-uuid"}
		var out bytes.Buffer
		config.Out = &out

		require.NoError(t, RunInsightsLogExportDestinationTest(config))
		assert.NotContains(t, out.String(), "Delivery test succeeded")
		assert.Contains(t, out.String(), `"success"`)
	})
}

func TestValidateInsightsLogExportEndpoint(t *testing.T) {
	require.NoError(t, validateInsightsLogExportEndpoint("https://otlp.example.com/otlp"))
	require.Error(t, validateInsightsLogExportEndpoint("http://otlp.example.com/otlp"))
	require.Error(t, validateInsightsLogExportEndpoint("https://user:pass@otlp.example.com/otlp"))
	require.Error(t, validateInsightsLogExportEndpoint("https://otlp.example.com/v1/logs"))
	require.Error(t, validateInsightsLogExportEndpoint(""))
}

func TestRunInsightsLogExportPolicyCreate(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		request := &godo.InsightsLogExportPolicyCreateRequest{
			Name:            "nyc3 droplets",
			DestinationUUID: "dest-uuid",
			Region:          "nyc3",
			ResourceURNs:    []string{"do:droplet:12345"},
			Enabled:         godo.PtrTo(true),
		}
		tm.insights.EXPECT().CreateLogExportPolicy(request).Return(&testInsightsLogExportPolicy, nil)

		config.Doit.Set(config.NS, doctl.ArgInsightsName, "nyc3 droplets")
		config.Doit.Set(config.NS, doctl.ArgInsightsDestinationUUID, "dest-uuid")
		config.Doit.Set(config.NS, doctl.ArgInsightsResourceRegion, "nyc3")
		config.Doit.Set(config.NS, doctl.ArgInsightsResourceURN, []string{"do:droplet:12345"})
		config.Doit.Set(config.NS, doctl.ArgInsightsEnabled, true)

		require.NoError(t, RunInsightsLogExportPolicyCreate(config))
	})
}

func TestRunInsightsLogExportPolicyGet(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.insights.EXPECT().GetLogExportPolicy("policy-uuid").Return(&testInsightsLogExportPolicy, nil)
		config.Args = []string{"policy-uuid"}

		require.NoError(t, RunInsightsLogExportPolicyGet(config))
	})
}

func TestRunInsightsLogExportPolicyList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		options := &godo.InsightsLogExportPolicyListOptions{
			Page:            1,
			PerPage:         10,
			Sort:            godo.InsightsLogExportPolicySortRegion,
			SortDirection:   godo.InsightsLogExportSortAscending,
			Name:            "nyc",
			DestinationUUID: "dest-uuid",
			Region:          "nyc3",
			Enabled:         godo.PtrTo(true),
		}
		tm.insights.EXPECT().ListLogExportPolicies(options).Return(&godo.InsightsLogExportPolicyList{
			Policies:   []godo.InsightsLogExportPolicy{testInsightsLogExportPolicy},
			Pagination: &godo.InsightsLogExportPagination{Page: 1, Pages: 1, PerPage: 10, Total: 1},
		}, nil)

		config.Doit.Set(config.NS, doctl.ArgInsightsPage, 1)
		config.Doit.Set(config.NS, doctl.ArgInsightsPerPage, 10)
		config.Doit.Set(config.NS, doctl.ArgInsightsSort, "region")
		config.Doit.Set(config.NS, doctl.ArgInsightsSortDirection, "asc")
		config.Doit.Set(config.NS, doctl.ArgInsightsName, "nyc")
		config.Doit.Set(config.NS, doctl.ArgInsightsDestinationUUID, "dest-uuid")
		config.Doit.Set(config.NS, doctl.ArgInsightsResourceRegion, "nyc3")
		config.Doit.Set(config.NS, doctl.ArgInsightsEnabled, true)

		require.NoError(t, RunInsightsLogExportPolicyList(config))
	})
}

func TestRunInsightsLogExportPolicyUpdatePreservesResourceURNs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		updated := testInsightsLogExportPolicy
		updated.Enabled = false
		request := &godo.InsightsLogExportPolicyUpdateRequest{
			Enabled:      godo.PtrTo(false),
			ResourceURNs: []string{"do:droplet:12345"},
		}
		tm.insights.EXPECT().GetLogExportPolicy("policy-uuid").Return(&testInsightsLogExportPolicy, nil)
		tm.insights.EXPECT().UpdateLogExportPolicy("policy-uuid", request).Return(&updated, nil)

		config.Args = []string{"policy-uuid"}
		config.Doit.Set(config.NS, doctl.ArgInsightsEnabled, false)

		require.NoError(t, RunInsightsLogExportPolicyUpdate(config))
	})
}

func TestRunInsightsLogExportPolicyUpdateClearsResourceURNs(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		updated := testInsightsLogExportPolicy
		updated.ResourceURNs = nil
		request := &godo.InsightsLogExportPolicyUpdateRequest{
			ResourceURNs: []string{},
		}
		tm.insights.EXPECT().GetLogExportPolicy("policy-uuid").Return(&testInsightsLogExportPolicy, nil)
		tm.insights.EXPECT().UpdateLogExportPolicy("policy-uuid", request).Return(&updated, nil)

		config.Args = []string{"policy-uuid"}
		config.Doit.Set(config.NS, doctl.ArgInsightsResourceURN, []string{})

		require.NoError(t, RunInsightsLogExportPolicyUpdate(config))
	})
}

func TestRunInsightsLogExportPolicyDelete(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.insights.EXPECT().DeleteLogExportPolicy("policy-uuid").Return(nil)
		config.Args = []string{"policy-uuid"}
		config.Doit.Set(config.NS, doctl.ArgForce, true)

		require.NoError(t, RunInsightsLogExportPolicyDelete(config))
	})
}

func TestOverlayInsightsLogExportHeaders(t *testing.T) {
	base := []godo.InsightsLogExportHeader{
		{Name: "X-Scope-OrgID", Value: "tenant-1"},
		{Name: "Authorization", Secret: true},
	}

	got, err := overlayInsightsLogExportHeaders(base,
		map[string]string{"X-Scope-OrgID": "tenant-2"},
		map[string]string{"Authorization": ""},
	)
	require.NoError(t, err)
	assert.Equal(t, []godo.InsightsLogExportHeader{
		{Name: "X-Scope-OrgID", Value: "tenant-2"},
		{Name: "Authorization", Secret: true},
	}, got)

	_, err = overlayInsightsLogExportHeaders(nil,
		map[string]string{"Authorization": "plain"},
		map[string]string{"authorization": "secret"},
	)
	require.EqualError(t, err, `header "authorization" cannot be both --header and --header-secret`)
}

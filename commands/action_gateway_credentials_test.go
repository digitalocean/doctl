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
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestActionGatewayCredentialsCommandTree(t *testing.T) {
	cmd := ActionGateway()
	var credsCmd *Command
	for _, sub := range cmd.Commands() {
		if sub.Name() == "credentials" {
			credsCmd = &Command{Command: sub}
		}
	}
	require.NotNil(t, credsCmd)
	assert.Contains(t, credsCmd.Aliases, "provider-credentials")
	assertCommandNames(t, credsCmd, "list", "get", "create", "update", "delete")
}

func TestActionGatewayCredentialsCRUD(t *testing.T) {
	t.Run("list and get", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "exa")

			tm.actionGateway.EXPECT().ListProviderCredentials(gomock.Any(), &godo.ActionGatewayProviderCredentialListOptions{
				Provider: "exa",
			}).Return(&godo.ActionGatewayProviderCredentialsResponse{
				Credentials: []godo.ActionGatewayProviderCredential{{
					ID:          "cred-1",
					Provider:    "exa",
					DisplayName: "Prod Exa",
					Kind:        godo.ActionGatewayProviderCredentialKindAPIKey,
					Status:      godo.ActionGatewayProviderCredentialStatusActive,
				}},
			}, nil)

			require.NoError(t, RunActionGatewayCredentialsList(c))
			assert.Contains(t, stdout.String(), "cred-1")
			assert.Contains(t, stdout.String(), "api_key")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"cred-1"}
			tm.actionGateway.EXPECT().GetProviderCredential(gomock.Any(), "cred-1").Return(&godo.ActionGatewayProviderCredentialResponse{
				Credential: &godo.ActionGatewayProviderCredential{ID: "cred-1", Provider: "exa", DisplayName: "Prod Exa"},
			}, nil)
			require.NoError(t, RunActionGatewayCredentialsGet(c))
			assert.Contains(t, stdout.String(), "Prod Exa")
		})
	})

	t.Run("create api-key via --api-key-stdin", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "secret-key-from-stdin\n")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "exa")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayDisplayName, "Prod Exa")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayKind, "api-key")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayAPIKeyStdin, true)
			c.Doit.Set(c.NS, doctl.ArgActionGatewayReusableByTeam, true)

			tm.actionGateway.EXPECT().CreateProviderCredential(gomock.Any(), &godo.ActionGatewayProviderCredentialCreateRequest{
				Provider:       "exa",
				Kind:           godo.ActionGatewayProviderCredentialKindAPIKey,
				DisplayName:    "Prod Exa",
				APIKey:         "secret-key-from-stdin",
				ReusableByTeam: true,
			}).Return(&godo.ActionGatewayProviderCredentialResponse{
				Credential: &godo.ActionGatewayProviderCredential{
					ID:             "cred-new",
					Provider:       "exa",
					DisplayName:    "Prod Exa",
					Kind:           godo.ActionGatewayProviderCredentialKindAPIKey,
					Status:         godo.ActionGatewayProviderCredentialStatusActive,
					ReusableByTeam: true,
				},
			}, nil)

			require.NoError(t, RunActionGatewayCredentialsCreate(c))
			assert.Contains(t, stdout.String(), "cred-new")
		})
	})

	t.Run("create oauth-client validates required fields", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "github")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayDisplayName, "GH")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayKind, "oauth-client")
			err := RunActionGatewayCredentialsCreate(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "--client-id and --client-secret")
		})
	})

	t.Run("update with --clear-base-url", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"cred-1"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayDisplayName, "Updated")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayClearBaseURL, true)

			empty := ""
			tm.actionGateway.EXPECT().UpdateProviderCredential(gomock.Any(), "cred-1", &godo.ActionGatewayProviderCredentialUpdateRequest{
				DisplayName: "Updated",
				BaseURL:     &empty,
			}).Return(&godo.ActionGatewayProviderCredentialResponse{
				Credential: &godo.ActionGatewayProviderCredential{ID: "cred-1", DisplayName: "Updated"},
			}, nil)

			require.NoError(t, RunActionGatewayCredentialsUpdate(c))
			assert.Contains(t, stdout.String(), "Updated")
		})
	})

	t.Run("delete reports revoked connections", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			_, stderr := attachTestCobraIO(c, "")
			c.Args = []string{"cred-1"}
			c.Doit.Set(c.NS, doctl.ArgForce, true)

			tm.actionGateway.EXPECT().DeleteProviderCredential(gomock.Any(), "cred-1").Return(&godo.ActionGatewayProviderCredentialResponse{
				RevokedConnections: 3,
			}, nil)

			require.NoError(t, RunActionGatewayCredentialsDelete(c))
			assert.Contains(t, stderr.String(), "revoked 3 associated connection(s)")
		})
	})
}

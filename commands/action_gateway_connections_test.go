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
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestActionGatewayConnectionsCommandTree(t *testing.T) {
	cmd := ActionGateway()
	var connsCmd *Command
	for _, sub := range cmd.Commands() {
		if sub.Name() == "connections" {
			connsCmd = &Command{Command: sub}
		}
	}
	require.NotNil(t, connsCmd)
	assertCommandNames(t, connsCmd, "list", "get", "create", "delete")
}

func TestActionGatewayConnectionsCRUDAndOAuthFlow(t *testing.T) {
	t.Run("list and get connections", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "github")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayUserID, "alice@example.com")

			tm.actionGateway.EXPECT().ListConnections(gomock.Any(), &godo.ActionGatewayConnectionListOptions{
				Provider: "github",
				UserID:   "alice@example.com",
			}).Return(&godo.ActionGatewayConnectionsResponse{
				Connections: []godo.ActionGatewayConnection{{
					ID:       "conn-1",
					Provider: "github",
					UserID:   "alice@example.com",
					Status:   "active",
					Scopes:   []string{"repo"},
				}},
			}, nil)

			require.NoError(t, RunActionGatewayConnectionsList(c))
			assert.Contains(t, stdout.String(), "conn-1")
			assert.Contains(t, stdout.String(), "active")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"conn-1"}
			tm.actionGateway.EXPECT().GetConnection(gomock.Any(), "conn-1").Return(&godo.ActionGatewayConnectionResponse{
				Connection: &godo.ActionGatewayConnection{ID: "conn-1", Provider: "github", Status: "active"},
			}, nil)
			require.NoError(t, RunActionGatewayConnectionsGet(c))
			assert.Contains(t, stdout.String(), "conn-1")
		})
	})

	t.Run("oauth create opens browser and polls until active", func(t *testing.T) {
		var openedURL string
		prevOpen := agOpenBrowser
		prevDelay := agConnectionPollDelay
		agOpenBrowser = func(u string) error {
			openedURL = u
			return nil
		}
		agConnectionPollDelay = time.Millisecond
		t.Cleanup(func() {
			agOpenBrowser = prevOpen
			agConnectionPollDelay = prevDelay
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, stderr := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "github")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayUserID, "alice@example.com")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayScopes, []string{"repo", "read:user"})
			c.Doit.Set(c.NS, doctl.ArgActionGatewayParam, []string{"org=digitalocean"})

			gomock.InOrder(
				tm.actionGateway.EXPECT().CreateConnection(gomock.Any(), &godo.ActionGatewayConnectionCreateRequest{
					Provider:             "github",
					UserID:               "alice@example.com",
					Scopes:               []string{"repo", "read:user"},
					ConnectionParameters: map[string]any{"org": "digitalocean"},
				}).Return(&godo.ActionGatewayConnectionResponse{
					Connection: &godo.ActionGatewayConnection{ID: "conn-oauth", Provider: "github", UserID: "alice@example.com", Status: "pending"},
					Authorization: &godo.ActionGatewayConnectionAuthorization{
						Status:           "pending",
						ConnectURL:       "https://cloud.digitalocean.com/oauth/start/conn-oauth",
						VerificationCode: "ABCD-1234",
					},
				}, nil),
				tm.actionGateway.EXPECT().GetConnection(gomock.Any(), "conn-oauth").Return(&godo.ActionGatewayConnectionResponse{
					Connection: &godo.ActionGatewayConnection{ID: "conn-oauth", Provider: "github", UserID: "alice@example.com", Status: "pending"},
				}, nil),
				tm.actionGateway.EXPECT().GetConnection(gomock.Any(), "conn-oauth").Return(&godo.ActionGatewayConnectionResponse{
					Connection: &godo.ActionGatewayConnection{ID: "conn-oauth", Provider: "github", UserID: "alice@example.com", Status: "active"},
				}, nil),
			)

			require.NoError(t, RunActionGatewayConnectionsCreate(c))
			assert.Equal(t, "https://cloud.digitalocean.com/oauth/start/conn-oauth", openedURL)
			assert.Contains(t, stderr.String(), "ABCD-1234")
			assert.Contains(t, stderr.String(), "is active")
			assert.Contains(t, stdout.String(), "conn-oauth")
		})
	})

	t.Run("create with --no-browser and --no-wait skips browser and polling", func(t *testing.T) {
		browserCalled := false
		prevOpen := agOpenBrowser
		agOpenBrowser = func(string) error {
			browserCalled = true
			return nil
		}
		t.Cleanup(func() { agOpenBrowser = prevOpen })

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, stderr := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "linear")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayUserID, "alice@example.com")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayNoBrowser, true)
			c.Doit.Set(c.NS, doctl.ArgActionGatewayNoWait, true)

			tm.actionGateway.EXPECT().CreateConnection(gomock.Any(), gomock.Any()).Return(&godo.ActionGatewayConnectionResponse{
				Connection:    &godo.ActionGatewayConnection{ID: "conn-2", Provider: "linear", Status: "pending"},
				Authorization: &godo.ActionGatewayConnectionAuthorization{ConnectURL: "https://cloud.digitalocean.com/oauth/linear"},
			}, nil)

			require.NoError(t, RunActionGatewayConnectionsCreate(c))
			assert.False(t, browserCalled)
			assert.Contains(t, stderr.String(), "https://cloud.digitalocean.com/oauth/linear")
			assert.Contains(t, stdout.String(), "conn-2")
		})
	})

	t.Run("create refuses unsafe URL scheme in browser opener", func(t *testing.T) {
		browserCalled := false
		prevOpen := agOpenBrowser
		agOpenBrowser = func(string) error {
			browserCalled = true
			return nil
		}
		t.Cleanup(func() { agOpenBrowser = prevOpen })

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, stderr := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "linear")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayUserID, "alice@example.com")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayNoWait, true)

			tm.actionGateway.EXPECT().CreateConnection(gomock.Any(), gomock.Any()).Return(&godo.ActionGatewayConnectionResponse{
				Connection:    &godo.ActionGatewayConnection{ID: "conn-bad", Provider: "linear", Status: "pending"},
				Authorization: &godo.ActionGatewayConnectionAuthorization{ConnectURL: "file:///etc/passwd"},
			}, nil)

			require.NoError(t, RunActionGatewayConnectionsCreate(c))
			assert.False(t, browserCalled)
			assert.Contains(t, stderr.String(), "Refusing to open unsafe authorization URL")
			assert.Contains(t, stdout.String(), "conn-bad")
		})
	})

	t.Run("create with team credential and VPC", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "exa")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayUserID, "bot@example.com")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayCredentialID, "cred-1")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayVPCUUID, "vpc-9")

			tm.actionGateway.EXPECT().CreateConnection(gomock.Any(), &godo.ActionGatewayConnectionCreateRequest{
				Provider: "exa",
				UserID:   "bot@example.com",
				Credential: &godo.ActionGatewayConnectionCredential{
					TeamCredential: &godo.ActionGatewayTeamCredential{CredentialID: "cred-1"},
				},
				Network: &godo.ActionGatewayConnectionCreateNetwork{
					VPC: &godo.ActionGatewayConnectionCreateVPC{VPCUUID: "vpc-9"},
				},
			}).Return(&godo.ActionGatewayConnectionResponse{
				Connection: &godo.ActionGatewayConnection{ID: "conn-key", Provider: "exa", Status: "active"},
			}, nil)

			require.NoError(t, RunActionGatewayConnectionsCreate(c))
			assert.Contains(t, stdout.String(), "conn-key")
		})
	})

	t.Run("create accepts positional provider argument on connect shortcut", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			stdout, _ := attachTestCobraIO(c, "")
			c.Args = []string{"github"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayUserID, "alice@example.com")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayNoBrowser, true)
			c.Doit.Set(c.NS, doctl.ArgActionGatewayNoWait, true)

			tm.actionGateway.EXPECT().CreateConnection(gomock.Any(), &godo.ActionGatewayConnectionCreateRequest{
				Provider: "github",
				UserID:   "alice@example.com",
			}).Return(&godo.ActionGatewayConnectionResponse{
				Connection: &godo.ActionGatewayConnection{ID: "conn-pos", Provider: "github", Status: "active"},
			}, nil)

			require.NoError(t, RunActionGatewayConnectionsCreate(c))
			assert.Contains(t, stdout.String(), "conn-pos")
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"github"}
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "linear")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayUserID, "alice@example.com")
			err := RunActionGatewayConnectionsCreate(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "conflicting provider")
		})
	})

	t.Run("create rejects conflicting --credential-id and --do-oauth", func(t *testing.T) {
		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Doit.Set(c.NS, doctl.ArgActionGatewayProvider, "github")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayUserID, "alice@example.com")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayCredentialID, "cred-1")
			c.Doit.Set(c.NS, doctl.ArgActionGatewayDOOAuth, true)
			err := RunActionGatewayConnectionsCreate(c)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "both --credential-id and --do-oauth")
		})
	})

	t.Run("delete requires --force when non-interactive", func(t *testing.T) {
		prevInteractive := Interactive
		Interactive = false
		t.Cleanup(func() { Interactive = prevInteractive })

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"conn-1"}
			assert.ErrorIs(t, RunActionGatewayConnectionsDelete(c), errConfirmationRequired)
		})

		withTestClient(t, func(c *CmdConfig, tm *tcMocks) {
			c.Args = []string{"conn-1"}
			c.Doit.Set(c.NS, doctl.ArgForce, true)
			tm.actionGateway.EXPECT().DeleteConnection(gomock.Any(), "conn-1").Return(&godo.ActionGatewayConnectionResponse{}, nil)
			require.NoError(t, RunActionGatewayConnectionsDelete(c))
		})
	})
}

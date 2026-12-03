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
	"context"
	"net/url"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/internal/oauth"
	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSignupCommand(t *testing.T) {
	cmd := Signup()
	assert.NotNil(t, cmd)
	assert.Equal(t, "signup", cmd.Name())
	assert.Equal(t, configureDoctlGroup, cmd.GroupID)
	assert.Contains(t, cmd.Long, "doctl auth login")
	assert.Contains(t, cmd.Long, "10 minutes")
	assert.Contains(t, cmd.Long, "--context")
	assert.Contains(t, cmd.Long, "--no-browser")
	assert.Contains(t, cmd.Example, "doctl signup")
	assert.Contains(t, cmd.Example, "doctl signup --context your-team")
}

func TestDigitalOceanSignupURLRedirectsToAuthorize(t *testing.T) {
	authURL := "https://cloud.digitalocean.com/v1/oauth/authorize?client_id=abc&state=xyz"
	parsed, err := url.Parse(digitalOceanSignupURL(authURL))
	require.NoError(t, err)

	assert.Equal(t, "/registrations/new", parsed.Path)
	assert.Empty(t, parsed.Query().Get("onboarding_origin"))
	assert.Equal(t, authURL, parsed.Query().Get("redirect_url"))
}

func TestRunSignupWaitsForOAuthAndSavesToken(t *testing.T) {
	config, token := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
	var out bytes.Buffer
	config.Out = &out

	var capturedOpts oauth.LoginOptions
	stubOAuthLogin(t, func(_ context.Context, opts oauth.LoginOptions) (*oauth.Token, error) {
		capturedOpts = opts
		require.NotNil(t, opts.BrowserURL)
		wrapped := opts.BrowserURL("https://cloud.digitalocean.com/v1/oauth/authorize?client_id=test")
		assert.Contains(t, wrapped, digitalOceanSignupBaseURL)
		assert.NotContains(t, wrapped, "onboarding_origin=")
		assert.Contains(t, wrapped, url.QueryEscape("https://cloud.digitalocean.com/v1/oauth/authorize?client_id=test"))
		if opts.OnAuthorizationURL != nil {
			opts.OnAuthorizationURL(wrapped)
		}
		return &oauth.Token{
			AccessToken:  "doo_v1_access",
			RefreshToken: "dor_v1_refresh",
			Info:         oauth.TokenInfo{Email: "sammy@example.com", TeamName: "My Team"},
		}, nil
	})

	require.NoError(t, RunSignup(config))

	assert.Equal(t, oauth.DefaultSignupTimeout, capturedOpts.Timeout)
	assert.Equal(t, oauth.DefaultClientID, capturedOpts.ClientID)
	assert.Equal(t, "doo_v1_access", *token)
	assert.Equal(t, "dor_v1_refresh", loadOAuthTokenState(doctl.ArgDefaultContext).RefreshToken)
	assert.Contains(t, out.String(), "Initiating account signup.")
	assert.Contains(t, out.String(), "Creating an account and signing in to the default context")
	assert.Contains(t, out.String(), "No --context was passed")
	assert.Contains(t, out.String(), "OAuth token exchange")
	assert.Contains(t, out.String(), "Waiting for authorization and token exchange")
	assert.Contains(t, out.String(), "Successful onboarding.")
	assert.Contains(t, out.String(), "sammy@example.com")
	assert.Contains(t, out.String(), oauth.AgentSetupPrompt)
}

func TestRunSignupNoBrowserSkipsOpen(t *testing.T) {
	config, _ := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
	config.Doit.Set(config.NS, doctl.ArgOAuthNoBrowser, true)

	var capturedOpts oauth.LoginOptions
	stubOAuthLogin(t, func(_ context.Context, opts oauth.LoginOptions) (*oauth.Token, error) {
		capturedOpts = opts
		return &oauth.Token{AccessToken: "doo_v1_access", RefreshToken: "dor_v1_refresh"}, nil
	})

	require.NoError(t, RunSignup(config))
	assert.True(t, capturedOpts.NoBrowser)
}

func TestRunSignupSwitchesToTheNamedContext(t *testing.T) {
	config, _ := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
	var out bytes.Buffer
	config.Out = &out
	Context = "deka"

	stubOAuthLogin(t, func(_ context.Context, _ oauth.LoginOptions) (*oauth.Token, error) {
		return &oauth.Token{AccessToken: "doo_v1_access", RefreshToken: "dor_v1_refresh"}, nil
	})

	require.NoError(t, RunSignup(config))

	assert.Contains(t, out.String(), "Initiating account signup.")
	assert.Contains(t, out.String(), "Creating an account and signing in to the deka context")
	assert.NotContains(t, out.String(), "No --context was passed")
	assert.Equal(t, "deka", viper.GetString(doctl.ArgContext))
	require.NotNil(t, loadOAuthTokenState("deka"))
	assert.Equal(t, "dor_v1_refresh", loadOAuthTokenState("deka").RefreshToken)
	assert.Nil(t, loadOAuthTokenState(doctl.ArgDefaultContext))
}

func TestRunSignupRefusesWhenAlreadySignedIn(t *testing.T) {
	tests := []struct {
		name     string
		config   string
		contexts string
	}{
		{name: "default context", config: "access-token: doo_v1_default\n", contexts: "default"},
		{name: "named context", config: "auth-contexts:\n  work: doo_v1_work\n", contexts: "work"},
		{
			name:     "several contexts",
			config:   "access-token: doo_v1_default\nauth-contexts:\n  work: doo_v1_work\n  blank: \"\"\n",
			contexts: "default, work",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config, token := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
			stub := withStubConfigFile(t, test.config)

			stubOAuthLogin(t, func(_ context.Context, _ oauth.LoginOptions) (*oauth.Token, error) {
				t.Fatal("signup must not start the OAuth flow when already signed in")
				return nil, nil
			})

			err := RunSignup(config)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "already signed in to doctl (contexts: "+test.contexts+")")
			assert.Contains(t, err.Error(), "doctl auth login")
			assert.Contains(t, err.Error(), "log out of the DigitalOcean control panel")
			assert.Empty(t, *token)
			assert.Equal(t, test.config, stub.String(), "the config file must be left as it was")
		})
	}
}

func TestRunSignupAllowedAfterDefaultTokenRemoved(t *testing.T) {
	config, token := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
	withStubConfigFile(t, "access-token: \"\"\n")

	stubOAuthLogin(t, func(_ context.Context, _ oauth.LoginOptions) (*oauth.Token, error) {
		return &oauth.Token{AccessToken: "doo_v1_access", RefreshToken: "dor_v1_refresh"}, nil
	})

	require.NoError(t, RunSignup(config))
	assert.Equal(t, "doo_v1_access", *token)
}

func TestRunSignupFailureDoesNotStoreToken(t *testing.T) {
	config, token := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
	stubOAuthLogin(t, func(_ context.Context, _ oauth.LoginOptions) (*oauth.Token, error) {
		return nil, &oauth.AuthorizationError{Code: "access_denied"}
	})

	err := RunSignup(config)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "access_denied")
	assert.Empty(t, *token)
	assert.Nil(t, loadOAuthTokenState(doctl.ArgDefaultContext))
}

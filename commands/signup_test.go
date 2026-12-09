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
	"strings"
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
	assert.Contains(t, cmd.Long, "log out there before running this command")
	assert.Contains(t, cmd.Example, "doctl signup")
	assert.Contains(t, cmd.Example, "doctl signup --context your-team")
}

func TestDigitalOceanSignupURLRedirectsToAuthorize(t *testing.T) {
	authURL := "https://cloud.digitalocean.com/v1/oauth/authorize?client_id=abc&state=xyz&onboarding_origin=doctl"
	got := digitalOceanSignupURL(authURL)
	parsed, err := url.Parse(got)
	require.NoError(t, err)

	assert.Equal(t, "/registrations/new", parsed.Path)
	assert.Equal(t, oauth.OnboardingOrigin, parsed.Query().Get("onboarding_origin"))
	assert.Equal(t, "https://cloud.digitalocean.com/v1/oauth/authorize?client_id=abc&state=xyz", parsed.Query().Get("redirect_url"))
	assert.NotContains(t, parsed.Query().Get("redirect_url"), "onboarding_origin=")
	assert.True(t, strings.HasSuffix(got, "&onboarding_origin="+oauth.OnboardingOrigin))
}

func TestRunSignupWaitsForOAuthAndSavesToken(t *testing.T) {
	config, token := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
	var out bytes.Buffer
	config.Out = &out

	var capturedOpts oauth.LoginOptions
	stubOAuthLogin(t, func(_ context.Context, opts oauth.LoginOptions) (*oauth.Token, error) {
		capturedOpts = opts
		require.NotNil(t, opts.BrowserURL)
		authURL := "https://cloud.digitalocean.com/v1/oauth/authorize?client_id=test&onboarding_origin=doctl"
		wrapped := opts.BrowserURL(authURL)
		assert.Contains(t, wrapped, digitalOceanSignupBaseURL)
		assert.True(t, strings.HasSuffix(wrapped, "&onboarding_origin="+oauth.OnboardingOrigin))
		redirectURL, err := url.Parse(wrapped)
		require.NoError(t, err)
		assert.Equal(t, oauth.OnboardingOrigin, redirectURL.Query().Get("onboarding_origin"))
		assert.Equal(t, "https://cloud.digitalocean.com/v1/oauth/authorize?client_id=test", redirectURL.Query().Get("redirect_url"))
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
	assert.Contains(t, out.String(), "Checking the default doctl context...")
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

func TestRunSignupRefusesWhenCurrentContextIsSignedIn(t *testing.T) {
	tests := []struct {
		name         string
		config       string
		viperContext string
		flagContext  string
		current      string
	}{
		{name: "default context", config: "access-token: doo_v1_default\n", current: "default"},
		{
			name:         "context selected in the config",
			config:       "context: work\nauth-contexts:\n  work: doo_v1_work\n",
			viperContext: "work",
			current:      "work",
		},
		{
			name:        "context passed with --context",
			config:      "auth-contexts:\n  work: doo_v1_work\n",
			flagContext: "work",
			current:     "work",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			config, token := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
			var out bytes.Buffer
			config.Out = &out
			stub := withStubConfigFile(t, test.config)
			if test.viperContext != "" {
				viper.Set(doctl.ArgContext, test.viperContext)
			}
			Context = test.flagContext

			stubOAuthLogin(t, func(_ context.Context, _ oauth.LoginOptions) (*oauth.Token, error) {
				t.Fatal("signup must not start the OAuth flow when the current context is signed in")
				return nil, nil
			})

			err := RunSignup(config)
			require.Error(t, err)
			assert.Contains(t, out.String(), "Checking the "+test.current+" doctl context...")
			assert.NotContains(t, out.String(), "Initiating account signup.")
			assert.Contains(t, err.Error(), "already signed in to doctl in the "+test.current+" context")
			assert.Contains(t, err.Error(), "doctl auth login")
			assert.Contains(t, err.Error(), "log out of the DigitalOcean control panel")
			assert.Contains(t, err.Error(), "doctl signup --context <new-name>")
			assert.Empty(t, *token)
			assert.Equal(t, test.config, stub.String(), "the config file must be left as it was")
		})
	}
}

func TestRunSignupIntoANewContextWhileSignedInElsewhere(t *testing.T) {
	config, token := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
	var out bytes.Buffer
	config.Out = &out
	withStubConfigFile(t, "access-token: doo_v1_default\n")
	Context = "new-team"

	stubOAuthLogin(t, func(_ context.Context, _ oauth.LoginOptions) (*oauth.Token, error) {
		return &oauth.Token{AccessToken: "doo_v1_access", RefreshToken: "dor_v1_refresh"}, nil
	})

	require.NoError(t, RunSignup(config))
	assert.Equal(t, "doo_v1_access", *token)
	assert.NotContains(t, out.String(), "Credentials saved there will be replaced")
	require.NotNil(t, loadOAuthTokenState("new-team"))
}

func TestRunSignupWarnsWhenTheDefaultContextWillBeReplaced(t *testing.T) {
	config, _ := newOAuthTestCmdConfig(t, oauth.DefaultIssuer)
	var out bytes.Buffer
	config.Out = &out
	withStubConfigFile(t, "context: work\naccess-token: doo_v1_default\n")
	viper.Set(doctl.ArgContext, "work")

	stubOAuthLogin(t, func(_ context.Context, _ oauth.LoginOptions) (*oauth.Token, error) {
		return &oauth.Token{AccessToken: "doo_v1_access", RefreshToken: "dor_v1_refresh"}, nil
	})

	require.NoError(t, RunSignup(config))
	assert.Contains(t, out.String(), "Creating an account and signing in to the default context. Credentials saved there will be replaced.")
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

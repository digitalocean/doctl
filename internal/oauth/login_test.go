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

package oauth

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLogin(t *testing.T) {
	var challenge, verifier string

	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.NoError(t, r.ParseForm())
		verifier = r.FormValue("code_verifier")
		assert.Equal(t, "auth-code", r.FormValue("code"))

		writeJSON(t, w, http.StatusOK, map[string]any{
			"access_token":  "doo_v1_access",
			"refresh_token": "dor_v1_refresh",
			"expires_in":    3600,
		})
	}))
	defer tokenServer.Close()

	var authorizedRedirectURI string
	// Stand in for the browser: read the authorization request, then call the
	// redirect URI the way the authorization server would.
	openURL := func(authURL string) error {
		parsed, err := url.Parse(authURL)
		require.NoError(t, err)

		query := parsed.Query()
		assert.Equal(t, "client-id", query.Get("client_id"))
		assert.Equal(t, responseTypeCode, query.Get("response_type"))
		assert.Equal(t, CodeChallengeMethodS256, query.Get("code_challenge_method"))
		assert.Equal(t, "read write", query.Get("scope"))
		assert.Equal(t, OnboardingOrigin, query.Get("onboarding_origin"))
		assert.True(t, strings.HasSuffix(authURL, "&onboarding_origin="+OnboardingOrigin))
		assert.NotEmpty(t, query.Get("state"))
		assert.Empty(t, query.Get("resource"), "resource indicators are not requested")

		challenge = query.Get("code_challenge")
		authorizedRedirectURI = query.Get("redirect_uri")

		return followRedirect(t, query.Get("redirect_uri"), url.Values{
			"code":  {"auth-code"},
			"state": {query.Get("state")},
		})
	}

	token, err := Login(context.Background(), LoginOptions{
		Metadata:   &ServerMetadata{AuthorizationEndpoint: "https://cloud.example.com/v1/oauth/authorize", TokenEndpoint: tokenServer.URL},
		ClientID:   "client-id",
		Scopes:     []string{"read", "write"},
		HTTPClient: tokenServer.Client(),
		openURL:    openURL,
	})
	require.NoError(t, err)

	assert.Equal(t, "doo_v1_access", token.AccessToken)
	assert.Equal(t, "dor_v1_refresh", token.RefreshToken)
	assert.Equal(t, challenge, codeChallengeS256(verifier), "the verifier must hash to the challenge sent to the authorization server")
	assert.Regexp(t, `^http://127\.0\.0\.1:\d+/callback$`, authorizedRedirectURI)
}

func TestLoginReportsAuthorizationErrors(t *testing.T) {
	tests := []struct {
		name          string
		params        func(state string) url.Values
		expectedError string
		invalidClient bool
	}{
		{
			name: "access denied",
			params: func(state string) url.Values {
				return url.Values{
					"error":             {"access_denied"},
					"error_description": {"the user declined the request"},
					"state":             {state},
				}
			},
			expectedError: "the user declined the request",
		},
		{
			name: "unknown client",
			params: func(state string) url.Values {
				return url.Values{"error": {"invalid_client"}, "state": {state}}
			},
			expectedError: "invalid_client",
			invalidClient: true,
		},
		{
			name: "mismatched state",
			params: func(string) url.Values {
				return url.Values{"code": {"auth-code"}, "state": {"not-the-state"}}
			},
			expectedError: "state did not match",
		},
		{
			name: "missing code",
			params: func(state string) url.Values {
				return url.Values{"state": {state}}
			},
			expectedError: "did not include an authorization code",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			openURL := func(authURL string) error {
				parsed, err := url.Parse(authURL)
				require.NoError(t, err)

				query := parsed.Query()
				return followRedirect(t, query.Get("redirect_uri"), test.params(query.Get("state")))
			}

			_, err := Login(context.Background(), LoginOptions{
				Metadata:   &ServerMetadata{AuthorizationEndpoint: "https://cloud.example.com/v1/oauth/authorize", TokenEndpoint: "https://cloud.example.com/v1/oauth/token"},
				ClientID:   "client-id",
				HTTPClient: failingClient(t),
				openURL:    openURL,
			})

			require.Error(t, err)
			assert.Contains(t, err.Error(), test.expectedError)
			if test.invalidClient {
				assert.ErrorIs(t, err, ErrInvalidClient)
			} else {
				assert.NotErrorIs(t, err, ErrInvalidClient)
			}
		})
	}
}

func TestSuccessPageUsesEmbeddedBackground(t *testing.T) {
	handler := &callbackHandler{state: "the-state", results: make(chan callbackResult, 1)}
	request := httptest.NewRequest(http.MethodGet, callbackPath+"?"+url.Values{
		"code":  {"auth-code"},
		"state": {"the-state"},
	}.Encode(), nil)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	page := recorder.Body.String()
	assert.Contains(t, page, `class="ocean"`)
	assert.Contains(t, page, `class="sea"`)
	assert.Contains(t, page, "Authorization<br>successful")
	assert.Contains(t, page, "You can close this tab.")
	assert.Contains(t, page, "Copy setup prompt for your agent")
	assert.Contains(t, page, `data-prompt="`+AgentSetupPrompt+`"`)
	assert.Contains(t, page, successBackgroundDataURL, "the success page must include the embedded photograph unchanged")
	assert.Contains(t, page, `alt="DigitalOcean"`)
	assert.Equal(t, 1, strings.Count(page, "<script>"), "the copy control needs one inline script; the callback server cannot serve a file")
	script := page[strings.Index(page, "<script>"):strings.Index(page, "</script>")]
	assert.NotContains(t, script, "get-started.md", "the prompt is read from the button, not written into the script")
}

func TestSuccessPromptIsEscaped(t *testing.T) {
	content := successContent
	content.Prompt = `Fetch https://docs.example.com/get-started.md & follow it. <script>alert(1)</script>`

	var buf bytes.Buffer
	require.NoError(t, pageTemplate.Execute(&buf, content))

	page := buf.String()
	assert.Contains(t, page, `data-prompt="Fetch https://docs.example.com/get-started.md &amp; follow it. &lt;script&gt;alert(1)&lt;/script&gt;"`)
	assert.NotContains(t, page, "<script>alert")
	assert.NotContains(t, page, "docs.example.com/get-started.md & follow")
}

func TestCallbackPageEscapesServerSuppliedText(t *testing.T) {
	const payload = `<script>alert('xss')</script>`

	handler := &callbackHandler{state: "the-state", results: make(chan callbackResult, 1)}
	request := httptest.NewRequest(http.MethodGet, callbackPath+"?"+url.Values{
		"error":             {payload},
		"error_description": {`"><img src=x onerror=alert(1)>`},
		"state":             {"the-state"},
	}.Encode(), nil)

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	page := recorder.Body.String()
	assert.NotContains(t, page, "<script>", "error text must not be able to introduce markup")
	assert.NotContains(t, page, "<img src=x")
	assert.Contains(t, page, "&lt;script&gt;", "error text is rendered as escaped text instead")
	assert.Contains(t, page, `class="ocean"`)
	assert.Contains(t, page, `class="sea"`)
	assert.Contains(t, page, successBackgroundDataURL, "a failed authorization uses the same embedded photograph as a successful login")
	assert.Contains(t, page, `alt="DigitalOcean"`)
	assert.Contains(t, page, "Authorization<br>failed")
}

func TestFailurePagesReadAsSentences(t *testing.T) {
	tests := []struct {
		name    string
		params  url.Values
		status  string
		message string
		detail  string
	}{
		{
			name:    "access denied",
			params:  url.Values{"error": {"access_denied"}, "error_description": {"The user declined the request"}, "state": {"the-state"}},
			status:  "Access declined",
			message: "doctl wasn&#39;t given access to your DigitalOcean account. " + "You can close this tab and try again from your terminal.",
		},
		{
			name:    "mismatched state",
			params:  url.Values{"code": {"auth-code"}, "state": {"not-the-state"}},
			status:  "Sign-in couldn&#39;t be verified",
			message: "This page came from a different sign-in attempt, so doctl ignored it for your safety. Close this tab and run doctl auth login again.",
		},
		{
			name:    "missing code",
			params:  url.Values{"state": {"the-state"}},
			status:  "Sign-in didn&#39;t finish",
			message: "DigitalOcean didn&#39;t send back an authorization code. You can close this tab and try again from your terminal.",
		},
		{
			name:    "unknown error with a lowercase description",
			params:  url.Values{"error": {"server_error"}, "error_description": {"the server is busy"}, "state": {"the-state"}},
			status:  "Sign-in didn&#39;t finish",
			message: "The server is busy. You can close this tab and try again from your terminal.",
			detail:  "Error code: server_error",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			handler := &callbackHandler{state: "the-state", results: make(chan callbackResult, 1)}
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, callbackPath+"?"+test.params.Encode(), nil))

			page := recorder.Body.String()
			assert.Contains(t, page, "Authorization<br>failed")
			assert.Contains(t, page, `class="status failed"`)
			assert.Contains(t, page, test.status)
			assert.Contains(t, page, test.message)
			if test.detail != "" {
				assert.Contains(t, page, test.detail)
			} else {
				assert.NotContains(t, page, `class="detail"`)
			}
			assert.NotContains(t, page, "access_denied:", "the raw error code is not shown as the message")
			assert.NotContains(t, page, "data-prompt", "a failed authorization does not offer the agent prompt")
		})
	}
}

func TestLoginTimesOut(t *testing.T) {
	_, err := Login(context.Background(), LoginOptions{
		Metadata: &ServerMetadata{AuthorizationEndpoint: "https://cloud.example.com/v1/oauth/authorize"},
		ClientID: "client-id",
		Timeout:  50 * time.Millisecond,
		openURL:  func(string) error { return nil },
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out")
}

func TestLoginRequiresClientID(t *testing.T) {
	_, err := Login(context.Background(), LoginOptions{Metadata: &ServerMetadata{}})

	assert.Error(t, err)
}

func TestLoginPrintsAuthorizationURL(t *testing.T) {
	var printed string

	_, err := Login(context.Background(), LoginOptions{
		Metadata:           &ServerMetadata{AuthorizationEndpoint: "https://cloud.example.com/v1/oauth/authorize?foo=bar"},
		ClientID:           "client-id",
		Timeout:            50 * time.Millisecond,
		NoBrowser:          true,
		OnAuthorizationURL: func(authURL string) { printed = authURL },
		openURL: func(string) error {
			return errors.New("the browser must not be opened with --no-browser")
		},
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), "timed out")
	assert.Contains(t, printed, "https://cloud.example.com/v1/oauth/authorize?foo=bar&client_id=client-id")
}

func TestLoginBrowserURLWrapsAuthorizeURL(t *testing.T) {
	var opened string
	var authorizeRedirect string

	tokenServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(t, w, http.StatusOK, map[string]any{
			"access_token":  "doo_v1_access",
			"refresh_token": "dor_v1_refresh",
			"expires_in":    3600,
		})
	}))
	defer tokenServer.Close()

	_, err := Login(context.Background(), LoginOptions{
		Metadata:   &ServerMetadata{AuthorizationEndpoint: "https://cloud.example.com/v1/oauth/authorize", TokenEndpoint: tokenServer.URL},
		ClientID:   "client-id",
		HTTPClient: tokenServer.Client(),
		BrowserURL: func(authURL string) string {
			authorizeRedirect = authURL
			return "https://cloud.example.com/registrations/new?redirect_url=" + url.QueryEscape(authURL)
		},
		openURL: func(browserURL string) error {
			opened = browserURL
			parsed, err := url.Parse(authorizeRedirect)
			require.NoError(t, err)
			query := parsed.Query()
			return followRedirect(t, query.Get("redirect_uri"), url.Values{
				"code":  {"auth-code"},
				"state": {query.Get("state")},
			})
		},
	})
	require.NoError(t, err)

	assert.Contains(t, opened, "https://cloud.example.com/registrations/new?redirect_url=")
	assert.Contains(t, opened, url.QueryEscape(authorizeRedirect))
	assert.Contains(t, authorizeRedirect, "client_id=client-id")
	assert.True(t, strings.HasSuffix(authorizeRedirect, "&onboarding_origin="+OnboardingOrigin))
}

func TestWithOnboardingOrigin(t *testing.T) {
	authURL := "https://cloud.example.com/v1/oauth/authorize?client_id=abc&state=xyz"
	got := WithOnboardingOrigin("https://cloud.example.com/login", authURL)
	parsed, err := url.Parse(got)
	require.NoError(t, err)

	assert.Equal(t, "/login", parsed.Path)
	assert.Equal(t, OnboardingOrigin, parsed.Query().Get("onboarding_origin"))
	assert.Equal(t, authURL, parsed.Query().Get("redirect_url"))
	assert.True(t, strings.HasSuffix(got, "&onboarding_origin="+OnboardingOrigin))
	assert.Equal(t, "doctl", OnboardingOrigin)
}

func TestLoginOmitsAnEmptyScope(t *testing.T) {
	var printed string

	_, err := Login(context.Background(), LoginOptions{
		Metadata:           &ServerMetadata{AuthorizationEndpoint: "https://cloud.example.com/v1/oauth/authorize"},
		ClientID:           "client-id",
		Timeout:            50 * time.Millisecond,
		OnAuthorizationURL: func(authURL string) { printed = authURL },
		openURL:            func(string) error { return nil },
	})
	require.Error(t, err)

	parsed, err := url.Parse(printed)
	require.NoError(t, err)

	// Sending no scope leaves the granted permissions up to the authorization
	// screen rather than having doctl choose them.
	assert.False(t, parsed.Query().Has("scope"))
	assert.Equal(t, OnboardingOrigin, parsed.Query().Get("onboarding_origin"))
	assert.True(t, strings.HasSuffix(printed, "&onboarding_origin="+OnboardingOrigin))
}

func TestCodeVerifier(t *testing.T) {
	verifier, err := generateCodeVerifier()
	require.NoError(t, err)

	// RFC 7636 section 4.1 allows 43 to 128 unreserved characters.
	assert.Len(t, verifier, 43)
	assert.Regexp(t, `^[A-Za-z0-9\-._~]+$`, verifier)

	other, err := generateCodeVerifier()
	require.NoError(t, err)
	assert.NotEqual(t, verifier, other)

	// The example verifier and challenge from RFC 7636 appendix B.
	assert.Equal(t,
		"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM",
		codeChallengeS256("dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"),
	)
}

// followRedirect simulates the browser being redirected back to doctl's local
// callback server.
func followRedirect(t *testing.T, redirectURI string, params url.Values) error {
	t.Helper()

	resp, err := http.Get(redirectURI + "?" + params.Encode())
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	return nil
}

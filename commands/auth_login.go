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
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/viper"
	yaml "gopkg.in/yaml.v2"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/charm/template"
	"github.com/digitalocean/doctl/internal/oauth"
)

const (
	// oauthTokensConfigKey holds the per-context OAuth session state used to
	// refresh access tokens.
	oauthTokensConfigKey = "oauth-tokens"
	// oauthDefaultScopesConfigKey holds the optional default scopes reused on
	// later logins when the user passed --save-scope.
	oauthDefaultScopesConfigKey = "oauth-default-scopes"

	// defaultOAuthScopes is empty on purpose: when doctl sends no scope, the
	// authorization screen decides what the token is granted, which lets the
	// user pick the permissions they want rather than the CLI assuming them.
	defaultOAuthScopes = ""

	// oauthRefreshSkew refreshes an access token slightly before it expires so
	// a command that takes a moment to reach the API is not rejected.
	oauthRefreshSkew = 2 * time.Minute

	// oauthHTTPTimeout bounds each individual call to the authorization
	// server. It does not bound the wait for the user's browser.
	oauthHTTPTimeout = 30 * time.Second

	// digitalOceanLoginPath is the control-panel login page opened with
	// onboarding_origin and redirect_url so new accounts can be tagged when
	// the user signs up from the login flow.
	digitalOceanLoginPath = "/login"
)

// oauthTokenState is the per-context OAuth session persisted in the config
// file. The access token itself lives with the rest of the context's
// credentials; only what is needed to renew it is kept here.
type oauthTokenState struct {
	Issuer        string
	ClientID      string
	TokenEndpoint string
	RefreshToken  string
	Scope         string
	ExpiresAt     time.Time
}

func (s *oauthTokenState) needsRefresh(now time.Time) bool {
	if s == nil || s.RefreshToken == "" {
		return false
	}
	// An unknown expiry means the token was issued by a server that does not
	// report one; leave it alone and let the API reject it if it is stale.
	if s.ExpiresAt.IsZero() {
		return false
	}

	return !now.Add(oauthRefreshSkew).Before(s.ExpiresAt)
}

// RunAuthLogin authenticates doctl using the OAuth 2.1 authorization code flow
// with PKCE. Without --context, the access token replaces the one in the
// default context and later commands use that context.
func RunAuthLogin(c *CmdConfig) error {
	namedContext := strings.TrimSpace(Context) != ""
	authContext := doctl.ArgDefaultContext
	if namedContext {
		authContext = currentAuthContext()
	} else {
		// setContextAccessToken follows the global --context flag, then the
		// selected context. Pin the flag to default so this login does not
		// replace the context the user is working in.
		Context = doctl.ArgDefaultContext
	}

	issuer, err := oauthServer(c)
	if err != nil {
		return err
	}
	clientID, err := oauthClientID(c)
	if err != nil {
		return err
	}
	scopes, err := oauthScopes(c)
	if err != nil {
		return err
	}
	saveScope, err := oauthSaveScope(c)
	if err != nil {
		return err
	}
	if saveScope && !c.Doit.IsSet(doctl.ArgOAuthScopes) {
		return errors.New("--save-scope requires --scopes")
	}
	port, err := oauthCallbackPort(c)
	if err != nil {
		return err
	}
	noBrowser, err := oauthNoBrowser(c)
	if err != nil {
		return err
	}
	timeout, err := oauthTimeout(c)
	if err != nil {
		return err
	}

	ctx := context.Background()
	httpClient := &http.Client{Timeout: oauthHTTPTimeout}
	metadata := oauth.ServerMetadataFor(issuer)

	// --context names the context to update. Without it, login replaces the
	// credentials in the default context and switches to it.
	if !namedContext {
		template.Render(c.Out, `{{nl}}Signing in to the {{highlight .}} context. Credentials saved there will be replaced.{{nl}}`, authContext)
		template.Render(c.Out, `{{muted "Later commands will use it. To sign in to another context, cancel and run"}} {{highlight "doctl auth login --context <name>"}}{{nl}}{{nl}}`, nil)
	}

	loginPage := strings.TrimSuffix(metadata.Issuer, "/") + digitalOceanLoginPath
	token, err := oauth.Login(ctx, oauth.LoginOptions{
		Metadata:   metadata,
		ClientID:   clientID,
		Scopes:     strings.Fields(scopes),
		Port:       port,
		Timeout:    timeout,
		HTTPClient: httpClient,
		NoBrowser:  noBrowser,
		BrowserURL: func(authURL string) string {
			return oauth.WithOnboardingOrigin(loginPage, authURL)
		},
		OnAuthorizationURL: authorizationURLPrinter(c, noBrowser, timeout),
	})
	if errors.Is(err, oauth.ErrInvalidClient) {
		template.Render(c.Out, `{{error crossmark}}{{nl}}{{nl}}`, nil)
		return fmt.Errorf("%s rejected the doctl application (client ID %s): %s", metadata.Issuer, clientID, err)
	}
	if err != nil {
		template.Render(c.Out, `{{error crossmark}}{{nl}}{{nl}}`, nil)
		return fmt.Errorf("Unable to authenticate with DigitalOcean: %s", err)
	}

	template.Render(c.Out, `{{success checkmark}}{{nl}}{{nl}}`, nil)

	if err := persistOAuthLoginResult(c, authContext, metadata, clientID, token, saveScope, scopes); err != nil {
		return err
	}

	displayOAuthLoginSummary(c, authContext, token)
	if saveScope {
		displayOAuthDefaultScopesSaved(c, scopes)
	}
	displayAgentSetupHint(c)

	return nil
}

// persistOAuthLoginResult writes the access token and OAuth session for
// authContext, switches to that context, and flushes the config file.
func persistOAuthLoginResult(c *CmdConfig, authContext string, metadata *oauth.ServerMetadata, clientID string, token *oauth.Token, saveScope bool, scopes string) error {
	cfg, err := loadConfigFile()
	if err != nil {
		return err
	}

	c.setContextAccessToken(token.AccessToken)
	cfg.setToken(authContext, token.AccessToken)
	if token.RefreshToken == "" {
		// Without a refresh token there is nothing to renew later, so make
		// sure an earlier session is not left behind to be refreshed over the
		// top of this one.
		removeOAuthTokenState(authContext)
		cfg.removeOAuthSession(authContext)
	} else {
		state := &oauthTokenState{
			Issuer:        metadata.Issuer,
			ClientID:      clientID,
			TokenEndpoint: metadata.TokenEndpoint,
			RefreshToken:  token.RefreshToken,
			Scope:         token.Scope,
			ExpiresAt:     token.Expiry,
		}
		storeOAuthTokenState(authContext, state)
		cfg.setOAuthSession(authContext, state.configValues())
	}
	if saveScope {
		storeOAuthDefaultScopes(scopes)
		var saved any
		if scopes != "" {
			saved = scopes
		}
		cfg.set(oauthDefaultScopesConfigKey, saved)
	}

	// The context just signed in to is the one later commands should use,
	// including a named context passed with --context.
	viper.Set(doctl.ArgContext, authContext)
	cfg.setCurrentContext(authContext)

	return cfg.write()
}

// oauthServer returns the authorization server for this invocation.
// A value left in the config file from an earlier login is ignored.
func oauthServer(c *CmdConfig) (string, error) {
	if !c.Doit.IsSet(doctl.ArgOAuthServer) {
		return oauth.DefaultIssuer, nil
	}
	return c.Doit.GetString(c.NS, doctl.ArgOAuthServer)
}

// oauthClientID returns the OAuth application doctl signs in as. It is the
// application DigitalOcean registered for doctl unless --client-id names
// another one, which is what a non-production authorization server needs.
func oauthClientID(c *CmdConfig) (string, error) {
	if !c.Doit.IsSet(doctl.ArgOAuthClientID) {
		return oauth.DefaultClientID, nil
	}

	clientID, err := c.Doit.GetString(c.NS, doctl.ArgOAuthClientID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(clientID) == "" {
		return "", errors.New("--client-id cannot be empty")
	}

	return clientID, nil
}

// oauthScopes returns the scopes requested for this invocation. An explicit
// --scopes wins; otherwise any default saved with --save-scope is used. A bare
// --scopes value left in the config file from an earlier login is ignored.
func oauthScopes(c *CmdConfig) (string, error) {
	if c.Doit.IsSet(doctl.ArgOAuthScopes) {
		return c.Doit.GetString(c.NS, doctl.ArgOAuthScopes)
	}
	if saved := loadOAuthDefaultScopes(); saved != "" {
		return saved, nil
	}
	return defaultOAuthScopes, nil
}

// oauthSaveScope reports whether this invocation passed --save-scope.
// A value left in the config file from an earlier login is ignored.
func oauthSaveScope(c *CmdConfig) (bool, error) {
	if !c.Doit.IsSet(doctl.ArgOAuthSaveScope) {
		return false, nil
	}
	return c.Doit.GetBool(c.NS, doctl.ArgOAuthSaveScope)
}

// oauthCallbackPort returns the local callback port for this invocation.
// A value left in the config file from an earlier login is ignored.
func oauthCallbackPort(c *CmdConfig) (int, error) {
	if !c.Doit.IsSet(doctl.ArgOAuthCallbackPort) {
		return 0, nil
	}
	return c.Doit.GetInt(c.NS, doctl.ArgOAuthCallbackPort)
}

// oauthNoBrowser reports whether this invocation passed --no-browser.
// A value left in the config file from an earlier login is ignored.
func oauthNoBrowser(c *CmdConfig) (bool, error) {
	if !c.Doit.IsSet(doctl.ArgOAuthNoBrowser) {
		return false, nil
	}
	return c.Doit.GetBool(c.NS, doctl.ArgOAuthNoBrowser)
}

// oauthTimeout returns how long to wait for browser authorization.
// A value left in the config file from an earlier login is ignored.
func oauthTimeout(c *CmdConfig) (time.Duration, error) {
	if !c.Doit.IsSet(doctl.ArgOAuthTimeout) {
		return oauth.DefaultLoginTimeout, nil
	}
	return c.Doit.GetDuration(c.NS, doctl.ArgOAuthTimeout)
}

// loadOAuthDefaultScopes returns the scopes saved with --save-scope, if any.
func loadOAuthDefaultScopes() string {
	return viper.GetString(oauthDefaultScopesConfigKey)
}

// storeOAuthDefaultScopes persists the default scopes for later logins. An
// empty value clears any previously saved default.
func storeOAuthDefaultScopes(scopes string) {
	if scopes == "" {
		viper.Set(oauthDefaultScopesConfigKey, nil)
		return
	}
	viper.Set(oauthDefaultScopesConfigKey, scopes)
}

func authorizationURLPrinter(c *CmdConfig, noBrowser bool, timeout time.Duration) func(string) {
	return func(authURL string) {
		prompt := authorizationPrompt{URL: authURL, Timeout: formatLoginTimeout(timeout)}
		if noBrowser {
			template.Render(c.Out, `{{nl}}Visit the link below to authorize doctl.{{nl}}{{nl}}The link below expires after {{highlight .Timeout}}.{{nl}}{{nl}}  {{underline .URL}}{{nl}}{{nl}}Waiting for authorization... `, prompt)
			return
		}

		template.Render(c.Out,
			`{{nl}}Opening your browser to authorize doctl. If it does not open, visit the link below.{{nl}}{{nl}}The link below expires after {{highlight .Timeout}}.{{nl}}{{nl}}  {{underline .URL}}{{nl}}{{nl}}Waiting for authorization... `,
			prompt,
		)
	}
}

type authorizationPrompt struct {
	URL     string
	Timeout string
}

// formatLoginTimeout renders a wait as words, such as "5 minutes".
func formatLoginTimeout(d time.Duration) string {
	d = d.Truncate(time.Second)
	if d > 0 && d%time.Minute == 0 {
		minutes := int(d / time.Minute)
		if minutes == 1 {
			return "1 minute"
		}
		return fmt.Sprintf("%d minutes", minutes)
	}

	seconds := int(d / time.Second)
	if seconds == 1 {
		return "1 second"
	}
	return fmt.Sprintf("%d seconds", seconds)
}

func displayOAuthLoginSummary(c *CmdConfig, authContext string, token *oauth.Token) {
	who := token.Info.Email
	if who == "" {
		who = token.Info.Name
	}
	if who != "" {
		template.Render(c.Out, `Signed in as {{highlight .}}{{nl}}`, who)
	}
	if token.Info.TeamName != "" {
		template.Render(c.Out, `Team: {{highlight .}}{{nl}}`, token.Info.TeamName)
	}

	template.Render(c.Out, `Saved to the {{highlight .}} context. Later commands will use it.{{nl}}`, authContext)

	if token.RefreshToken != "" {
		template.Render(c.Out, `{{nl}}{{muted "This token renews automatically."}}{{nl}}`, nil)
		template.Render(c.Out, `{{muted "Run"}} {{highlight "doctl auth login"}} {{muted "again to change its scopes, or if the session is revoked."}}{{nl}}`, nil)
	}
}

func displayAgentSetupHint(c *CmdConfig) {
	template.Render(c.Out, `{{nl}}{{muted "Paste this setup prompt into your agent:"}}{{nl}}  {{highlight .}}{{nl}}`, oauth.AgentSetupPrompt)
}

func displayOAuthDefaultScopesSaved(c *CmdConfig, scopes string) {
	if scopes == "" {
		template.Render(c.Out, `{{muted "Cleared the saved default scopes."}}{{nl}}`, nil)
		return
	}
	template.Render(c.Out, `{{muted "Saved default scopes for later logins:"}} {{highlight .}}{{nl}}`, scopes)
}

// refreshExpiredOAuthToken renews the current context's access token when it
// was obtained with doctl auth login and has expired. It is a no-op for
// contexts authenticated with a personal access token.
func refreshExpiredOAuthToken(c *CmdConfig) error {
	if accessTokenOverridden() {
		return nil
	}

	authContext := currentAuthContext()
	state := loadOAuthTokenState(authContext)
	if !state.needsRefresh(time.Now()) {
		return nil
	}

	endpoint := state.TokenEndpoint
	if endpoint == "" {
		endpoint = oauth.ServerMetadataFor(state.Issuer).TokenEndpoint
	}

	httpClient := &http.Client{Timeout: oauthHTTPTimeout}
	token, err := oauth.RefreshToken(context.Background(), httpClient, endpoint, state.ClientID, state.RefreshToken)
	if err != nil {
		return fmt.Errorf("Your DigitalOcean session has expired and could not be renewed: %s\n\nRun `doctl auth login` to sign in again.", err)
	}

	c.setContextAccessToken(token.AccessToken)
	state.RefreshToken = token.RefreshToken
	state.ExpiresAt = token.Expiry
	if token.Scope != "" {
		state.Scope = token.Scope
	}
	storeOAuthTokenState(authContext, state)

	return writeRefreshedCredentials()
}

// refreshedCredentialKeys are the only config keys a refresh can change: the
// renewed access token for the active context, and the rotated refresh token
// with its new expiry.
var refreshedCredentialKeys = []string{
	doctl.ArgAccessToken,
	doctl.ArgAuthContexts,
	oauthTokensConfigKey,
}

// writeRefreshedCredentials saves the renewed session and nothing else.
// viper.AllSettings() holds every flag in the CLI because each one is bound
// with BindPFlag at init. A refresh runs inside whatever command the user
// happened to type, so writing all of that would turn that command's flags
// into defaults for every later run.
func writeRefreshedCredentials() error {
	settings, err := configFileSettings()
	if err != nil {
		return err
	}

	for _, key := range refreshedCredentialKeys {
		if value := viper.Get(key); value != nil {
			settings[key] = value
		}
	}

	b, err := yaml.Marshal(settings)
	if err != nil {
		return errors.New("Unable to encode configuration to YAML format.")
	}

	f, err := cfgFileWriter()
	if err != nil {
		return err
	}
	defer f.Close()

	if _, err := f.Write(b); err != nil {
		return errors.New("Unable to write configuration.")
	}

	return nil
}

// configFileSettings reads config.yaml as it is on disk so a refresh can
// rewrite the credentials and leave every other setting the user put there
// untouched.
func configFileSettings() (map[string]any, error) {
	path := viper.GetString("config")
	if path == "" {
		return map[string]any{}, nil
	}

	contents, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]any{}, nil
	}
	if err != nil {
		return nil, err
	}

	settings := map[string]any{}
	if err := yaml.Unmarshal(contents, &settings); err != nil {
		return nil, errors.New("Unable to read the existing configuration.")
	}
	if settings == nil {
		settings = map[string]any{}
	}

	return settings, nil
}

// accessTokenOverridden reports whether the user supplied a token for this
// invocation, in which case it takes precedence over any stored OAuth session.
func accessTokenOverridden() bool {
	return Token != "" || os.Getenv("DIGITALOCEAN_ACCESS_TOKEN") != ""
}

// currentAuthContext returns the name of the authentication context the
// command is running against.
func currentAuthContext() string {
	authContext := strings.ToLower(Context)
	if authContext == "" {
		authContext = strings.ToLower(viper.GetString(doctl.ArgContext))
	}
	if authContext == "" {
		authContext = doctl.ArgDefaultContext
	}

	return authContext
}

func loadOAuthTokenState(authContext string) *oauthTokenState {
	values, ok := oauthTokenStates()[strings.ToLower(authContext)].(map[string]any)
	if !ok || len(values) == 0 {
		return nil
	}

	state := &oauthTokenState{
		Issuer:        configMapString(values, "issuer"),
		ClientID:      configMapString(values, "client-id"),
		TokenEndpoint: configMapString(values, "token-endpoint"),
		RefreshToken:  configMapString(values, "refresh-token"),
		Scope:         configMapString(values, "scope"),
	}
	if expiresAt := configMapString(values, "expires-at"); expiresAt != "" {
		if parsed, err := time.Parse(time.RFC3339, expiresAt); err == nil {
			state.ExpiresAt = parsed
		}
	}
	if state.RefreshToken == "" {
		return nil
	}

	return state
}

func storeOAuthTokenState(authContext string, state *oauthTokenState) {
	states := oauthTokenStates()
	states[strings.ToLower(authContext)] = state.configValues()

	viper.Set(oauthTokensConfigKey, states)
}

// configValues returns the session as it is stored in the config file.
func (s *oauthTokenState) configValues() map[string]any {
	var expiresAt string
	if !s.ExpiresAt.IsZero() {
		expiresAt = s.ExpiresAt.UTC().Format(time.RFC3339)
	}

	return map[string]any{
		"issuer":         s.Issuer,
		"client-id":      s.ClientID,
		"token-endpoint": s.TokenEndpoint,
		"refresh-token":  s.RefreshToken,
		"scope":          s.Scope,
		"expires-at":     expiresAt,
	}
}

// removeOAuthTokenState drops the stored OAuth session for a context. It is
// called whenever the context's credentials are replaced or removed so a stale
// refresh token cannot overwrite them later.
func removeOAuthTokenState(authContext string) {
	states := oauthTokenStates()
	if len(states) == 0 {
		return
	}

	delete(states, strings.ToLower(authContext))
	viper.Set(oauthTokensConfigKey, states)
}

// oauthTokenStates returns a mutable copy of the stored per-context sessions,
// normalizing the values viper hands back from YAML.
func oauthTokenStates() map[string]any {
	states := map[string]any{}
	for name, value := range viper.GetStringMap(oauthTokensConfigKey) {
		switch typed := value.(type) {
		case map[string]any:
			states[name] = typed
		case map[string]string:
			converted := make(map[string]any, len(typed))
			for k, v := range typed {
				converted[k] = v
			}
			states[name] = converted
		case map[any]any:
			converted := make(map[string]any, len(typed))
			for k, v := range typed {
				converted[fmt.Sprintf("%v", k)] = v
			}
			states[name] = converted
		}
	}

	return states
}

func configMapString(values map[string]any, key string) string {
	value, ok := values[key]
	if !ok {
		return ""
	}
	if s, ok := value.(string); ok {
		return s
	}

	return ""
}

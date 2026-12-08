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
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/charm/template"
	"github.com/digitalocean/doctl/internal/oauth"
)

const (
	// digitalOceanSignupBaseURL is the control-panel page that creates a new
	// DigitalOcean account. doctl opens it with a live OAuth authorize URL as
	// redirect_url, then waits for the local callback.
	digitalOceanSignupBaseURL = "https://cloud.digitalocean.com/registrations/new"
)

// Signup creates the top-level signup command under Configure doctl.
func Signup() *Command {
	cmd := cmdBuilderWithInit(nil, RunSignup, "signup", "Create a DigitalOcean account and authorize doctl", `This command opens the DigitalOcean signup page, then completes doctl authorization in the same browser flow.

Account creation happens in the browser. After you create the account, the control panel continues to the doctl OAuth consent page. doctl listens locally for the authorization redirect, exchanges the code for a token, and saves it — the same outcome as `+"`"+`doctl auth login`+"`"+`.

Without `+"`"+`--context`+"`"+`, the token is saved to the `+"`"+`default`+"`"+` authentication context and later commands use it. `+"`"+`--context <name>`+"`"+` signs up into that context instead, creating it when needed.

The signup and authorization link stays valid for 10 minutes while doctl waits. Use `+"`"+`--no-browser`+"`"+` to print the signup URL instead of opening it.

If you are already logged in to the DigitalOcean control panel in your browser, log out there before running this command. Otherwise the browser skips account creation and goes straight to the OAuth consent page, authorizing doctl for the account you are logged in to.

Signup is refused when the current context already has saved credentials. If you already have an account, run `+"`"+`doctl auth login`+"`"+` instead; it is also how you change the scopes of an existing token. To create a different account, run `+"`"+`doctl signup --context <new-name>`+"`"+`. Prefer an API token? Run `+"`"+`doctl auth init`+"`"+`.`, Writer, false)
	cmd.GroupID = configureDoctlGroup
	AddBoolFlag(cmd, doctl.ArgOAuthNoBrowser, "", false, "Print the signup URL instead of opening a browser")
	cmd.Example = `The following example opens the DigitalOcean signup page and waits for authorization: doctl signup
The following example signs up into a named context: doctl signup --context your-team
The following example prints the signup URL without opening a browser: doctl signup --no-browser`
	return cmd
}

// RunSignup starts the OAuth listener, opens the signup page with redirect_url
// set to the live authorize URL, waits for the callback, and saves the token.
func RunSignup(c *CmdConfig) error {
	cfg, err := loadConfigFile()
	if err != nil {
		return err
	}
	currentContext := currentAuthContext()
	template.Render(c.Out, `{{nl}}Checking the {{highlight .}} doctl context... `, currentContext)
	if err := ensureNotSignedIn(cfg, currentContext); err != nil {
		template.Render(c.Out, `{{error crossmark}}{{nl}}{{nl}}`, nil)
		return err
	}
	template.Render(c.Out, `{{success checkmark}}{{nl}}`, nil)

	noBrowser, err := c.Doit.GetBool(c.NS, doctl.ArgOAuthNoBrowser)
	if err != nil {
		return err
	}

	namedContext := strings.TrimSpace(Context) != ""
	authContext := doctl.ArgDefaultContext
	if namedContext {
		authContext = currentAuthContext()
	} else {
		// setContextAccessToken follows the global --context flag, then the
		// selected context. Pin the flag to default so this signup does not
		// replace the context the user is working in.
		Context = doctl.ArgDefaultContext
	}

	timeout := oauth.DefaultSignupTimeout
	httpClient := &http.Client{Timeout: oauthHTTPTimeout}
	metadata := oauth.ServerMetadataFor(oauth.DefaultIssuer)
	clientID := oauth.DefaultClientID

	template.Render(c.Out, `{{nl}}Initiating account signup.{{nl}}`, nil)
	// --context names the context to create. Without it, signup saves the
	// credentials to the default context and switches to it.
	template.Render(c.Out, `Creating an account and signing in to the {{highlight .}} context.`, authContext)
	if cfg.token(authContext) != "" {
		template.Render(c.Out, ` Credentials saved there will be replaced.`, nil)
	}
	template.Render(c.Out, `{{nl}}`, nil)
	if !namedContext {
		template.Render(c.Out, `{{muted "No"}} {{highlight "--context"}} {{muted "was passed, so the OAuth token exchange uses the default context. Later commands will use it. To save the token to another context instead, cancel and run"}} {{highlight "doctl signup --context <name>"}}{{nl}}{{nl}}`, nil)
	} else {
		template.Render(c.Out, `{{nl}}`, nil)
	}

	token, err := oauth.Login(context.Background(), oauth.LoginOptions{
		Metadata:   metadata,
		ClientID:   clientID,
		Timeout:    timeout,
		HTTPClient: httpClient,
		NoBrowser:  noBrowser,
		BrowserURL: func(authURL string) string {
			return digitalOceanSignupURL(authURL)
		},
		OnAuthorizationURL: signupURLPrinter(c, noBrowser, timeout),
	})
	if errors.Is(err, oauth.ErrInvalidClient) {
		template.Render(c.Out, `{{error crossmark}}{{nl}}{{nl}}`, nil)
		return fmt.Errorf("%s rejected the doctl application (client ID %s): %s", metadata.Issuer, clientID, err)
	}
	if err != nil {
		template.Render(c.Out, `{{error crossmark}}{{nl}}{{nl}}`, nil)
		return fmt.Errorf("Unable to create an account and authenticate with DigitalOcean: %s", err)
	}

	template.Render(c.Out, `{{success checkmark}}{{nl}}{{nl}}`, nil)

	if err := persistOAuthLoginResult(c, authContext, metadata, clientID, token, false, ""); err != nil {
		return err
	}

	template.Render(c.Out, `{{success "Successful onboarding."}}{{nl}}`, nil)
	displayOAuthLoginSummary(c, authContext, token)
	displayAgentSetupHint(c)
	return nil
}

// ensureNotSignedIn refuses signup when the current context already holds a
// saved token. Signing up again would only replace working credentials, and a
// browser still signed in to the control panel would authorize the existing
// account rather than a new one.
func ensureNotSignedIn(cfg *configFile, currentContext string) error {
	if cfg.token(currentContext) == "" {
		return nil
	}

	return fmt.Errorf(`You are already signed in to doctl in the %s context.

To change the scopes or permissions of its token, run `+"`doctl auth login`"+`.

To create a different DigitalOcean account, first log out of the DigitalOcean control panel in your browser, then run `+"`doctl signup --context <new-name>`"+` to save it in a new context.`, currentContext)
}

// digitalOceanSignupURL returns the registration page with redirect_url set to
// the live OAuth authorize URL and a top-level &onboarding_origin=doctl. The
// origin is stripped from redirect_url so it is not duplicated and percent-
// encoded inside that value.
func digitalOceanSignupURL(authURL string) string {
	u, err := url.Parse(digitalOceanSignupBaseURL)
	if err != nil {
		return digitalOceanSignupBaseURL
	}

	redirect := authURL
	if parsedAuth, err := url.Parse(authURL); err == nil {
		authQuery := parsedAuth.Query()
		authQuery.Del("onboarding_origin")
		parsedAuth.RawQuery = authQuery.Encode()
		redirect = parsedAuth.String()
	}

	query := u.Query()
	query.Set("redirect_url", redirect)
	u.RawQuery = query.Encode() + "&onboarding_origin=" + url.QueryEscape(oauth.OnboardingOrigin)
	return u.String()
}

func signupURLPrinter(c *CmdConfig, noBrowser bool, timeout time.Duration) func(string) {
	return func(signupURL string) {
		prompt := authorizationPrompt{URL: signupURL, Timeout: formatLoginTimeout(timeout)}
		if noBrowser {
			template.Render(c.Out, `{{nl}}Visit the link below to create a DigitalOcean account. After signup you will authorize doctl, then doctl exchanges the code for a token.{{nl}}{{nl}}The link below expires after {{highlight .Timeout}}.{{nl}}{{nl}}  {{underline .URL}}{{nl}}{{nl}}Waiting for authorization and token exchange... `, prompt)
			return
		}

		template.Render(c.Out,
			`{{nl}}Opening your browser to create a DigitalOcean account. After signup you will authorize doctl, then doctl exchanges the code for a token. If the browser does not open, visit the link below.{{nl}}{{nl}}The link below expires after {{highlight .Timeout}}.{{nl}}{{nl}}  {{underline .URL}}{{nl}}{{nl}}Waiting for authorization and token exchange... `,
			prompt,
		)
	}
}

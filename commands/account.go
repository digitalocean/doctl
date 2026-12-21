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
	"fmt"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/spf13/cobra"
)

// Account creates the account commands hierarchy.
func Account() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:   "account",
			Short: "Display commands that retrieve account details",
			Long: `The subcommands of ` + "`" + `doctl account` + "`" + ` retrieve information about DigitalOcean accounts.

For example, ` + "`" + `doctl account get` + "`" + ` retrieves account profile details, and ` + "`" + `doctl account ratelimit` + "`" + ` retrieves API usage details.`,
			GroupID: manageResourcesGroup,
		},
	}

	cmdAccountGet := CmdBuilder(cmd, RunAccountGet, "get", "Retrieve account profile details", `Retrieve the following details from your account profile:

- Email address
- Team 
- Account Droplet limit
- Email verification status
- UUID for the account
- Account status (active or disabled).`, Writer,
		aliasOpt("g"), displayerType(&displayers.Account{}))
	cmdAccountGet.Example = `The following example retrieves email addresses associated with the account: doctl account get --format Email`

	cmdAccountRateLimit := CmdBuilder(cmd, RunAccountRateLimit, "ratelimit", "Retrieve your API usage and the remaining quota", `Retrieve the following details about your account's API usage:

- The current limit on your account for API calls (default is 5,000 per hour per OAuth token)
- The number of API calls you have made in the last hour
- When the API call count resets to zero, which happens hourly

Note that these details are per OAuth token and are bound to the token you used when calling `+"`"+`doctl auth init`+"`"+` at setup time.`, Writer,
		aliasOpt("rl"), displayerType(&displayers.RateLimit{}))
	cmdAccountRateLimit.Example = `The following example retrieves the number of API calls you have left for the hour: doctl account ratelimit --format Remaining`

	cmdAccountResourceLimits := CmdBuilder(cmd, RunAccountResourceLimits, "resource-limits", "Retrieve resource limits for your account", `Retrieve the resource limits for the team associated with your API token, including the product, resource name, effective limit, and unit.

By default, all publicly exposed resource limits are returned. Use the `+"`"+`--resources`+"`"+` flag to filter by specific resource names.`, Writer,
		displayerType(&displayers.ResourceLimit{}))
	AddStringSliceFlag(cmdAccountResourceLimits, doctl.ArgResources, "", []string{}, "Filter by resource name(s), for example, `--resources droplet_count,volume_count`")
	cmdAccountResourceLimits.Example = `The following example retrieves all resource limits for your account: doctl account resource-limits`

	return cmd
}

// RunAccountGet runs account get.
func RunAccountGet(c *CmdConfig) error {
	a, err := c.Account().Get()
	if err != nil {
		return err
	}

	return c.Display(&displayers.Account{Account: a})
}

// RunAccountRateLimit retrieves API rate limits for the account.
func RunAccountRateLimit(c *CmdConfig) error {
	// We disable reties by replacing the HTTPClient as we only want the
	// rate-limit headers regardless of response status. Without doing so,
	// we would retry until retries were exhausted if rate-limited delaying a
	// response for no purpose.
	if RetryMax > 0 {
		accessToken := c.getContextAccessToken()
		godoClient, err := c.Doit.GetGodoClient(Trace, false, accessToken)
		if err != nil {
			return fmt.Errorf("Unable to initialize DigitalOcean API client: %w", err)
		}

		c.Account = func() do.AccountService { return do.NewAccountService(godoClient) }
	}

	rl, err := c.Account().RateLimit()
	if err != nil {
		return err
	}

	return c.Display(&displayers.RateLimit{RateLimit: rl})
}

// RunAccountResourceLimits retrieves resource limits for the account.
func RunAccountResourceLimits(c *CmdConfig) error {
	resources, err := c.Doit.GetStringSlice(c.NS, doctl.ArgResources)
	if err != nil {
		return err
	}

	rl, err := c.Account().ResourceLimits(resources)
	if err != nil {
		return err
	}

	return c.Display(&displayers.ResourceLimit{ResourceLimits: rl})
}

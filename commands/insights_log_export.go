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
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

const insightsLogExportMaxPerPage = 200

// errInsightsLogExportDeliveryTestFailed is returned after a delivery test
// response is displayed when Success is false, so scripts can rely on a
// non-zero exit code.
var errInsightsLogExportDeliveryTestFailed = errors.New("delivery test failed")

var logExportDestinationRequestFlags = []string{
	doctl.ArgInsightsName,
	doctl.ArgInsightsEndpoint,
	doctl.ArgInsightsEnabled,
	doctl.ArgInsightsHeader,
	doctl.ArgInsightsHeaderSecret,
}

var logExportPolicyRequestFlags = []string{
	doctl.ArgInsightsName,
	doctl.ArgInsightsDestinationUUID,
	doctl.ArgInsightsResourceRegion,
	doctl.ArgInsightsResourceURN,
	doctl.ArgInsightsEnabled,
}

// InsightsLogExport creates the Insights log-export command group.
func InsightsLogExport() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:   "log-export",
			Short: "Manage Insights log export destinations and policies",
			Long:  "Create and manage OTLP/HTTP log export destinations and the policies that select which logs are sent.",
		},
	}

	cmd.AddCommand(InsightsLogExportDestination())
	cmd.AddCommand(InsightsLogExportPolicy())
	return cmd
}

// InsightsLogExportDestination creates the destination subcommand group.
func InsightsLogExportDestination() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "destination",
			Aliases: []string{"destinations"},
			Short:   "Manage Insights log export destinations",
			Long:    "Create and manage OTLP/HTTP endpoints that receive exported logs.",
		},
	}

	create := CmdBuilder(cmd, RunInsightsLogExportDestinationCreate, "create", "Create a log export destination",
		"Creates an Insights log export destination. Secret header values are write-only and never returned by the API.",
		Writer, aliasOpt("c"), displayerType(&displayers.InsightsLogExportDestination{}))
	create.Args = cobra.NoArgs
	addInsightsLogExportDestinationRequestFlags(create)

	get := CmdBuilder(cmd, RunInsightsLogExportDestinationGet, "get <destination-uuid>", "Get a log export destination",
		"Retrieves an Insights log export destination. Secret header values are never shown.",
		Writer, aliasOpt("g"), displayerType(&displayers.InsightsLogExportDestination{}))
	get.Args = cobra.ExactArgs(1)

	list := CmdBuilder(cmd, RunInsightsLogExportDestinationList, "list", "List log export destinations",
		"Lists Insights log export destinations.",
		Writer, aliasOpt("ls"), displayerType(&displayers.InsightsLogExportDestinations{}))
	list.Args = cobra.NoArgs
	AddStringFlag(list, doctl.ArgInsightsName, "", "", "Filter by destinations whose name contains this value")
	AddBoolFlag(list, doctl.ArgInsightsEnabled, "", false, "Filter by enabled state; use --enabled=true or --enabled=false")
	AddIntFlag(list, doctl.ArgInsightsPage, "", 0, "Page number to retrieve. The server defaults to 1")
	AddIntFlag(list, doctl.ArgInsightsPerPage, "", 0, fmt.Sprintf("Number of destinations per page, from 1 to %d. The server defaults to 20", insightsLogExportMaxPerPage))
	AddStringFlag(list, doctl.ArgInsightsSort, "", "", "Sort field. Possible values: name, created_at, or updated_at")
	AddStringFlag(list, doctl.ArgInsightsSortDirection, "", "", "Sort direction. Possible values: asc or desc")

	update := CmdBuilder(cmd, RunInsightsLogExportDestinationUpdate, "update <destination-uuid>", "Update a log export destination",
		"Updates an Insights log export destination. Omitted flags preserve their current values. Headers always replace the stored list: doctl starts from the current headers and overlays --header / --header-secret changes. An empty --header-secret value keeps the stored secret. With --request-file, omitted or null headers keep the stored list; set headers to [] to clear every header including secrets. Pause or resume a destination with --enabled=false or --enabled=true.",
		Writer, aliasOpt("u"), displayerType(&displayers.InsightsLogExportDestination{}))
	update.Args = cobra.ExactArgs(1)
	addInsightsLogExportDestinationRequestFlags(update)

	deleteCmd := CmdBuilder(cmd, RunInsightsLogExportDestinationDelete, "delete <destination-uuid>", "Delete a log export destination",
		"Deletes an Insights log export destination. Destinations still referenced by a policy cannot be deleted.",
		Writer, aliasOpt("d", "del", "rm"))
	deleteCmd.Args = cobra.ExactArgs(1)
	AddBoolFlag(deleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete the destination without a confirmation prompt")

	test := CmdBuilder(cmd, RunInsightsLogExportDestinationTest, "test [destination-uuid]", "Test log export destination delivery",
		"Sends one test payload to a saved destination UUID, or to an unsaved endpoint with --endpoint and optional headers. A failed delivery returns HTTP 200 with Success false and an Error; doctl prints the result and exits non-zero on failure. This does not change destination delivery status.",
		Writer, aliasOpt("t"), displayerType(&displayers.InsightsLogExportTestResult{}))
	test.Args = cobra.MaximumNArgs(1)
	AddStringFlag(test, doctl.ArgInsightsEndpoint, "", "", "HTTPS OTLP/HTTP base URL to test without saving a destination")
	AddStringArrayFlag(test, doctl.ArgInsightsHeader, "", nil, "Non-secret header in name=value form; repeat for multiple headers. Commas in values are kept")
	AddStringArrayFlag(test, doctl.ArgInsightsHeaderSecret, "", nil, "Secret header in name=value form; repeat for multiple headers. Commas in values are kept. Note: this value may be stored in shell history")

	return cmd
}

func addInsightsLogExportDestinationRequestFlags(cmd *Command) {
	AddStringFlag(cmd, doctl.ArgInsightsName, "", "", "Destination name")
	AddStringFlag(cmd, doctl.ArgInsightsEndpoint, "", "", "HTTPS OTLP/HTTP base URL; do not include /v1/logs or credentials")
	AddBoolFlag(cmd, doctl.ArgInsightsEnabled, "", false, "Whether the destination is enabled; use --enabled=true or --enabled=false")
	AddStringArrayFlag(cmd, doctl.ArgInsightsHeader, "", nil, "Non-secret header in name=value form; repeat for multiple headers. Commas in values are kept")
	AddStringArrayFlag(cmd, doctl.ArgInsightsHeaderSecret, "", nil, "Secret header in name=value form; repeat for multiple headers. Commas in values are kept. On update, an empty value keeps the stored secret. Prefer --request-file - so the secret is not stored in shell history")
	AddStringFlag(cmd, doctl.ArgInsightsRequestFile, "", "", "Path to a complete JSON or YAML request; use - for stdin (preferred for secrets)")
}

// InsightsLogExportPolicy creates the policy subcommand group.
func InsightsLogExportPolicy() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "policy",
			Aliases: []string{"policies"},
			Short:   "Manage Insights log export policies",
			Long:    "Create and manage policies that select which logs are exported to a destination.",
		},
	}

	create := CmdBuilder(cmd, RunInsightsLogExportPolicyCreate, "create", "Create a log export policy",
		"Creates an Insights log export policy for one region. An empty resource URN list selects all team logs in that region. Pause or resume later with --enabled.",
		Writer, aliasOpt("c"), displayerType(&displayers.InsightsLogExportPolicy{}))
	create.Args = cobra.NoArgs
	addInsightsLogExportPolicyRequestFlags(create, true)

	get := CmdBuilder(cmd, RunInsightsLogExportPolicyGet, "get <policy-uuid>", "Get a log export policy",
		"Retrieves an Insights log export policy.",
		Writer, aliasOpt("g"), displayerType(&displayers.InsightsLogExportPolicy{}))
	get.Args = cobra.ExactArgs(1)

	list := CmdBuilder(cmd, RunInsightsLogExportPolicyList, "list", "List log export policies",
		"Lists Insights log export policies.",
		Writer, aliasOpt("ls"), displayerType(&displayers.InsightsLogExportPolicies{}))
	list.Args = cobra.NoArgs
	AddStringFlag(list, doctl.ArgInsightsName, "", "", "Filter by policies whose name contains this value")
	AddStringFlag(list, doctl.ArgInsightsDestinationUUID, "", "", "Filter by destination UUID")
	AddStringFlag(list, doctl.ArgInsightsResourceRegion, "", "", "Filter by region")
	AddBoolFlag(list, doctl.ArgInsightsEnabled, "", false, "Filter by enabled state; use --enabled=true or --enabled=false")
	AddIntFlag(list, doctl.ArgInsightsPage, "", 0, "Page number to retrieve. The server defaults to 1")
	AddIntFlag(list, doctl.ArgInsightsPerPage, "", 0, fmt.Sprintf("Number of policies per page, from 1 to %d. The server defaults to 20", insightsLogExportMaxPerPage))
	AddStringFlag(list, doctl.ArgInsightsSort, "", "", "Sort field. Possible values: name, region, created_at, or updated_at")
	AddStringFlag(list, doctl.ArgInsightsSortDirection, "", "", "Sort direction. Possible values: asc or desc")

	update := CmdBuilder(cmd, RunInsightsLogExportPolicyUpdate, "update <policy-uuid>", "Update a log export policy",
		"Updates an Insights log export policy. The region cannot be changed. Resource URNs always replace the stored list: omit --resource-urn to keep the current selection, or pass an empty --resource-urn to export all team logs in the region. Pause or resume with --enabled=false or --enabled=true.",
		Writer, aliasOpt("u"), displayerType(&displayers.InsightsLogExportPolicy{}))
	update.Args = cobra.ExactArgs(1)
	addInsightsLogExportPolicyRequestFlags(update, false)

	deleteCmd := CmdBuilder(cmd, RunInsightsLogExportPolicyDelete, "delete <policy-uuid>", "Delete a log export policy",
		"Deletes an Insights log export policy.",
		Writer, aliasOpt("d", "del", "rm"))
	deleteCmd.Args = cobra.ExactArgs(1)
	AddBoolFlag(deleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete the policy without a confirmation prompt")

	return cmd
}

func addInsightsLogExportPolicyRequestFlags(cmd *Command, includeRegion bool) {
	AddStringFlag(cmd, doctl.ArgInsightsName, "", "", "Policy name")
	AddStringFlag(cmd, doctl.ArgInsightsDestinationUUID, "", "", "Destination UUID that receives the exported logs")
	if includeRegion {
		AddStringFlag(cmd, doctl.ArgInsightsResourceRegion, "", "", "Region whose logs are exported; immutable after create")
	}
	AddStringSliceFlag(cmd, doctl.ArgInsightsResourceURN, "", nil, "Resource URN whose logs are exported; repeat for multiple. Empty selects all team logs in the region")
	AddBoolFlag(cmd, doctl.ArgInsightsEnabled, "", false, "Whether the policy is enabled; use --enabled=true or --enabled=false")
	AddStringFlag(cmd, doctl.ArgInsightsRequestFile, "", "", "Path to a complete JSON or YAML request; use - for stdin")
}

// RunInsightsLogExportDestinationCreate creates a destination.
func RunInsightsLogExportDestinationCreate(c *CmdConfig) error {
	request, err := insightsLogExportDestinationCreateRequest(c)
	if err != nil {
		return err
	}
	destination, err := c.Insights().CreateLogExportDestination(request)
	if err != nil {
		return err
	}
	return c.Display(&displayers.InsightsLogExportDestination{Destination: destination})
}

// RunInsightsLogExportDestinationGet retrieves a destination.
func RunInsightsLogExportDestinationGet(c *CmdConfig) error {
	uuid, err := insightsLogExportUUID(c, "destination")
	if err != nil {
		return err
	}
	destination, err := c.Insights().GetLogExportDestination(uuid)
	if err != nil {
		return err
	}
	return c.Display(&displayers.InsightsLogExportDestination{Destination: destination})
}

// RunInsightsLogExportDestinationList lists destinations.
func RunInsightsLogExportDestinationList(c *CmdConfig) error {
	opts, err := insightsLogExportDestinationListOptions(c)
	if err != nil {
		return err
	}
	response, err := c.Insights().ListLogExportDestinations(opts)
	if err != nil {
		return err
	}
	return c.Display(&displayers.InsightsLogExportDestinations{Response: response})
}

// RunInsightsLogExportDestinationUpdate updates a destination.
func RunInsightsLogExportDestinationUpdate(c *CmdConfig) error {
	uuid, err := insightsLogExportUUID(c, "destination")
	if err != nil {
		return err
	}
	requestFile, err := c.Doit.GetString(c.NS, doctl.ArgInsightsRequestFile)
	if err != nil {
		return err
	}

	if requestFile == "" && !anyInsightsFlagSet(c, logExportDestinationRequestFlags...) {
		return fmt.Errorf("nothing to update")
	}
	// Always fetch the current destination so --request-file can seed omitted
	// headers from WritableHeaders instead of wiping secrets.
	current, err := c.Insights().GetLogExportDestination(uuid)
	if err != nil {
		return err
	}

	request, err := insightsLogExportDestinationUpdateRequest(c, current)
	if err != nil {
		return err
	}
	destination, err := c.Insights().UpdateLogExportDestination(uuid, request)
	if err != nil {
		return err
	}
	return c.Display(&displayers.InsightsLogExportDestination{Destination: destination})
}

// RunInsightsLogExportDestinationDelete deletes a destination.
func RunInsightsLogExportDestinationDelete(c *CmdConfig) error {
	uuid, err := insightsLogExportUUID(c, "destination")
	if err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Insights log export destination", 1); err != nil {
		return err
	}
	return c.Insights().DeleteLogExportDestination(uuid)
}

// RunInsightsLogExportDestinationTest tests delivery to a destination.
func RunInsightsLogExportDestinationTest(c *CmdConfig) error {
	endpoint, err := insightsTrimmedString(c, doctl.ArgInsightsEndpoint)
	if err != nil {
		return err
	}
	headersSet := anyInsightsFlagSet(c, doctl.ArgInsightsHeader, doctl.ArgInsightsHeaderSecret)

	var (
		result  *godo.InsightsLogExportTestResult
		headers []godo.InsightsLogExportHeader
	)
	switch {
	case len(c.Args) == 1:
		if endpoint != "" || headersSet {
			return fmt.Errorf("destination UUID cannot be combined with --endpoint or header flags")
		}
		uuid := strings.TrimSpace(c.Args[0])
		if uuid == "" {
			return fmt.Errorf("a destination UUID is required")
		}
		result, err = c.Insights().TestLogExportDestination(uuid)
	case endpoint != "":
		if err := validateInsightsLogExportEndpoint(endpoint); err != nil {
			return err
		}
		headers, err = insightsLogExportHeadersFromFlags(c, nil)
		if err != nil {
			return err
		}
		result, err = c.Insights().TestLogExportDestinationConfig(&godo.InsightsLogExportDestinationConfig{
			Endpoint: endpoint,
			Headers:  headers,
		})
	default:
		return fmt.Errorf("provide a destination UUID, or --endpoint to test an unsaved configuration")
	}
	if err != nil {
		return err
	}
	if err := printInsightsLogExportTestResult(c, result); err != nil {
		return err
	}
	// In text mode the status line already carries Success/Error; skip the
	// table so a failure is not printed three times (line + table + Error:).
	if Output != "text" {
		if err := c.Display(&displayers.InsightsLogExportTestResult{Result: result}); err != nil {
			return err
		}
	}
	if result == nil || !result.Success {
		return errInsightsLogExportDeliveryTestFailed
	}
	return nil
}

// RunInsightsLogExportPolicyCreate creates a policy.
func RunInsightsLogExportPolicyCreate(c *CmdConfig) error {
	request, err := insightsLogExportPolicyCreateRequest(c)
	if err != nil {
		return err
	}
	policy, err := c.Insights().CreateLogExportPolicy(request)
	if err != nil {
		return err
	}
	return c.Display(&displayers.InsightsLogExportPolicy{Policy: policy})
}

// RunInsightsLogExportPolicyGet retrieves a policy.
func RunInsightsLogExportPolicyGet(c *CmdConfig) error {
	uuid, err := insightsLogExportUUID(c, "policy")
	if err != nil {
		return err
	}
	policy, err := c.Insights().GetLogExportPolicy(uuid)
	if err != nil {
		return err
	}
	return c.Display(&displayers.InsightsLogExportPolicy{Policy: policy})
}

// RunInsightsLogExportPolicyList lists policies.
func RunInsightsLogExportPolicyList(c *CmdConfig) error {
	opts, err := insightsLogExportPolicyListOptions(c)
	if err != nil {
		return err
	}
	response, err := c.Insights().ListLogExportPolicies(opts)
	if err != nil {
		return err
	}
	return c.Display(&displayers.InsightsLogExportPolicies{Response: response})
}

// RunInsightsLogExportPolicyUpdate updates a policy.
func RunInsightsLogExportPolicyUpdate(c *CmdConfig) error {
	uuid, err := insightsLogExportUUID(c, "policy")
	if err != nil {
		return err
	}
	requestFile, err := c.Doit.GetString(c.NS, doctl.ArgInsightsRequestFile)
	if err != nil {
		return err
	}

	if requestFile == "" && !anyInsightsFlagSet(c, doctl.ArgInsightsName, doctl.ArgInsightsDestinationUUID, doctl.ArgInsightsResourceURN, doctl.ArgInsightsEnabled) {
		return fmt.Errorf("nothing to update")
	}
	// Always fetch so --request-file can keep omitted resource_urns.
	current, err := c.Insights().GetLogExportPolicy(uuid)
	if err != nil {
		return err
	}

	request, err := insightsLogExportPolicyUpdateRequest(c, current)
	if err != nil {
		return err
	}
	policy, err := c.Insights().UpdateLogExportPolicy(uuid, request)
	if err != nil {
		return err
	}
	return c.Display(&displayers.InsightsLogExportPolicy{Policy: policy})
}

// RunInsightsLogExportPolicyDelete deletes a policy.
func RunInsightsLogExportPolicyDelete(c *CmdConfig) error {
	uuid, err := insightsLogExportUUID(c, "policy")
	if err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Insights log export policy", 1); err != nil {
		return err
	}
	return c.Insights().DeleteLogExportPolicy(uuid)
}

func insightsLogExportUUID(c *CmdConfig, kind string) (string, error) {
	if err := ensureOneArg(c); err != nil {
		return "", err
	}
	uuid := strings.TrimSpace(c.Args[0])
	if uuid == "" {
		return "", fmt.Errorf("a %s UUID is required", kind)
	}
	return uuid, nil
}

func insightsLogExportDestinationCreateRequest(c *CmdConfig) (*godo.InsightsLogExportDestinationCreateRequest, error) {
	requestFile, err := c.Doit.GetString(c.NS, doctl.ArgInsightsRequestFile)
	if err != nil {
		return nil, err
	}
	if requestFile != "" {
		if err := rejectRequestFileFlagMix(c, requestFile, logExportDestinationRequestFlags...); err != nil {
			return nil, err
		}
		request, err := readInsightsRequest[godo.InsightsLogExportDestinationCreateRequest](os.Stdin, requestFile)
		if err != nil {
			return nil, err
		}
		if err := validateLogExportDestinationCreateRequest(request); err != nil {
			return nil, err
		}
		return request, nil
	}

	name, err := insightsTrimmedString(c, doctl.ArgInsightsName)
	if err != nil {
		return nil, err
	}
	endpoint, err := insightsTrimmedString(c, doctl.ArgInsightsEndpoint)
	if err != nil {
		return nil, err
	}
	headers, err := insightsLogExportHeadersFromFlags(c, nil)
	if err != nil {
		return nil, err
	}
	enabled, err := c.Doit.GetBoolPtr(c.NS, doctl.ArgInsightsEnabled)
	if err != nil {
		return nil, err
	}

	request := &godo.InsightsLogExportDestinationCreateRequest{
		Name:     name,
		Endpoint: endpoint,
		Headers:  headers,
		Enabled:  enabled,
	}
	if err := validateLogExportDestinationCreateRequest(request); err != nil {
		return nil, err
	}
	return request, nil
}

func insightsLogExportDestinationUpdateRequest(c *CmdConfig, current *godo.InsightsLogExportDestination) (*godo.InsightsLogExportDestinationUpdateRequest, error) {
	requestFile, err := c.Doit.GetString(c.NS, doctl.ArgInsightsRequestFile)
	if err != nil {
		return nil, err
	}
	if requestFile != "" {
		if err := rejectRequestFileFlagMix(c, requestFile, logExportDestinationRequestFlags...); err != nil {
			return nil, err
		}
		request, err := readInsightsRequest[godo.InsightsLogExportDestinationUpdateRequest](os.Stdin, requestFile)
		if err != nil {
			return nil, err
		}
		// Omitted or null headers would encode as null and wipe secrets.
		// Seed from WritableHeaders unless the file sets an explicit list
		// (including [] to clear every header).
		if request.Headers == nil {
			request.Headers = current.WritableHeaders()
		}
		if request.Endpoint != nil {
			if err := validateInsightsLogExportEndpoint(*request.Endpoint); err != nil {
				return nil, err
			}
		}
		if err := validateLogExportWriteHeaders(request.Headers, true); err != nil {
			return nil, err
		}
		return request, nil
	}

	request := &godo.InsightsLogExportDestinationUpdateRequest{
		Headers: current.WritableHeaders(),
	}
	if c.Doit.IsSet(doctl.ArgInsightsName) {
		name, err := insightsTrimmedString(c, doctl.ArgInsightsName)
		if err != nil {
			return nil, err
		}
		request.Name = godo.PtrTo(name)
	}
	if c.Doit.IsSet(doctl.ArgInsightsEndpoint) {
		endpoint, err := insightsTrimmedString(c, doctl.ArgInsightsEndpoint)
		if err != nil {
			return nil, err
		}
		if err := validateInsightsLogExportEndpoint(endpoint); err != nil {
			return nil, err
		}
		request.Endpoint = godo.PtrTo(endpoint)
	}
	if c.Doit.IsSet(doctl.ArgInsightsEnabled) {
		enabled, err := c.Doit.GetBoolPtr(c.NS, doctl.ArgInsightsEnabled)
		if err != nil {
			return nil, err
		}
		request.Enabled = enabled
	}
	if anyInsightsFlagSet(c, doctl.ArgInsightsHeader, doctl.ArgInsightsHeaderSecret) {
		headers, err := insightsLogExportHeadersFromFlags(c, request.Headers)
		if err != nil {
			return nil, err
		}
		request.Headers = headers
	}
	return request, nil
}

func insightsLogExportPolicyCreateRequest(c *CmdConfig) (*godo.InsightsLogExportPolicyCreateRequest, error) {
	requestFile, err := c.Doit.GetString(c.NS, doctl.ArgInsightsRequestFile)
	if err != nil {
		return nil, err
	}
	if requestFile != "" {
		if err := rejectRequestFileFlagMix(c, requestFile, logExportPolicyRequestFlags...); err != nil {
			return nil, err
		}
		request, err := readInsightsRequest[godo.InsightsLogExportPolicyCreateRequest](os.Stdin, requestFile)
		if err != nil {
			return nil, err
		}
		if err := validateLogExportPolicyCreateRequest(request); err != nil {
			return nil, err
		}
		return request, nil
	}

	name, err := insightsTrimmedString(c, doctl.ArgInsightsName)
	if err != nil {
		return nil, err
	}
	destinationUUID, err := insightsTrimmedString(c, doctl.ArgInsightsDestinationUUID)
	if err != nil {
		return nil, err
	}
	region, err := insightsTrimmedString(c, doctl.ArgInsightsResourceRegion)
	if err != nil {
		return nil, err
	}
	resourceURNs, err := c.Doit.GetStringSlice(c.NS, doctl.ArgInsightsResourceURN)
	if err != nil {
		return nil, err
	}
	enabled, err := c.Doit.GetBoolPtr(c.NS, doctl.ArgInsightsEnabled)
	if err != nil {
		return nil, err
	}

	request := &godo.InsightsLogExportPolicyCreateRequest{
		Name:            name,
		DestinationUUID: destinationUUID,
		Region:          region,
		ResourceURNs:    resourceURNs,
		Enabled:         enabled,
	}
	if err := validateLogExportPolicyCreateRequest(request); err != nil {
		return nil, err
	}
	return request, nil
}

func insightsLogExportPolicyUpdateRequest(c *CmdConfig, current *godo.InsightsLogExportPolicy) (*godo.InsightsLogExportPolicyUpdateRequest, error) {
	requestFile, err := c.Doit.GetString(c.NS, doctl.ArgInsightsRequestFile)
	if err != nil {
		return nil, err
	}
	if requestFile != "" {
		if err := rejectRequestFileFlagMix(c, requestFile, doctl.ArgInsightsName, doctl.ArgInsightsDestinationUUID, doctl.ArgInsightsResourceURN, doctl.ArgInsightsEnabled); err != nil {
			return nil, err
		}
		request, err := readInsightsRequest[godo.InsightsLogExportPolicyUpdateRequest](os.Stdin, requestFile)
		if err != nil {
			return nil, err
		}
		// Omitted or null resource_urns would clear the list. Keep the
		// current URNs unless the file sets an explicit list (including []).
		if request.ResourceURNs == nil && current != nil {
			if current.ResourceURNs == nil {
				request.ResourceURNs = []string{}
			} else {
				request.ResourceURNs = append([]string{}, current.ResourceURNs...)
			}
		}
		return request, nil
	}

	resourceURNs := []string{}
	if current != nil && current.ResourceURNs != nil {
		resourceURNs = append([]string{}, current.ResourceURNs...)
	}
	if c.Doit.IsSet(doctl.ArgInsightsResourceURN) {
		resourceURNs, err = c.Doit.GetStringSlice(c.NS, doctl.ArgInsightsResourceURN)
		if err != nil {
			return nil, err
		}
		if resourceURNs == nil {
			resourceURNs = []string{}
		}
	}

	request := &godo.InsightsLogExportPolicyUpdateRequest{
		ResourceURNs: resourceURNs,
	}
	if c.Doit.IsSet(doctl.ArgInsightsName) {
		name, err := insightsTrimmedString(c, doctl.ArgInsightsName)
		if err != nil {
			return nil, err
		}
		request.Name = godo.PtrTo(name)
	}
	if c.Doit.IsSet(doctl.ArgInsightsDestinationUUID) {
		destinationUUID, err := insightsTrimmedString(c, doctl.ArgInsightsDestinationUUID)
		if err != nil {
			return nil, err
		}
		request.DestinationUUID = godo.PtrTo(destinationUUID)
	}
	if c.Doit.IsSet(doctl.ArgInsightsEnabled) {
		enabled, err := c.Doit.GetBoolPtr(c.NS, doctl.ArgInsightsEnabled)
		if err != nil {
			return nil, err
		}
		request.Enabled = enabled
	}
	return request, nil
}

func insightsLogExportDestinationListOptions(c *CmdConfig) (*godo.InsightsLogExportDestinationListOptions, error) {
	page, perPage, err := insightsPageOptions(c, insightsLogExportMaxPerPage)
	if err != nil {
		return nil, err
	}
	name, err := insightsTrimmedString(c, doctl.ArgInsightsName)
	if err != nil {
		return nil, err
	}
	enabled, err := c.Doit.GetBoolPtr(c.NS, doctl.ArgInsightsEnabled)
	if err != nil {
		return nil, err
	}
	sortField, err := insightsTrimmedString(c, doctl.ArgInsightsSort)
	if err != nil {
		return nil, err
	}
	sortField = strings.ToLower(sortField)
	if sortField != "" &&
		sortField != godo.InsightsLogExportDestinationSortName &&
		sortField != godo.InsightsLogExportDestinationSortCreatedAt &&
		sortField != godo.InsightsLogExportDestinationSortUpdatedAt {
		return nil, fmt.Errorf("invalid --%s %q: must be %q, %q, or %q", doctl.ArgInsightsSort, sortField,
			godo.InsightsLogExportDestinationSortName, godo.InsightsLogExportDestinationSortCreatedAt, godo.InsightsLogExportDestinationSortUpdatedAt)
	}
	sortDirection, err := insightsLogExportSortDirection(c)
	if err != nil {
		return nil, err
	}
	return &godo.InsightsLogExportDestinationListOptions{
		Page:          page,
		PerPage:       perPage,
		Sort:          sortField,
		SortDirection: sortDirection,
		Name:          name,
		Enabled:       enabled,
	}, nil
}

func insightsLogExportPolicyListOptions(c *CmdConfig) (*godo.InsightsLogExportPolicyListOptions, error) {
	page, perPage, err := insightsPageOptions(c, insightsLogExportMaxPerPage)
	if err != nil {
		return nil, err
	}
	name, err := insightsTrimmedString(c, doctl.ArgInsightsName)
	if err != nil {
		return nil, err
	}
	destinationUUID, err := insightsTrimmedString(c, doctl.ArgInsightsDestinationUUID)
	if err != nil {
		return nil, err
	}
	region, err := insightsTrimmedString(c, doctl.ArgInsightsResourceRegion)
	if err != nil {
		return nil, err
	}
	enabled, err := c.Doit.GetBoolPtr(c.NS, doctl.ArgInsightsEnabled)
	if err != nil {
		return nil, err
	}
	sortField, err := insightsTrimmedString(c, doctl.ArgInsightsSort)
	if err != nil {
		return nil, err
	}
	sortField = strings.ToLower(sortField)
	if sortField != "" &&
		sortField != godo.InsightsLogExportPolicySortName &&
		sortField != godo.InsightsLogExportPolicySortRegion &&
		sortField != godo.InsightsLogExportPolicySortCreatedAt &&
		sortField != godo.InsightsLogExportPolicySortUpdatedAt {
		return nil, fmt.Errorf("invalid --%s %q: must be %q, %q, %q, or %q", doctl.ArgInsightsSort, sortField,
			godo.InsightsLogExportPolicySortName, godo.InsightsLogExportPolicySortRegion,
			godo.InsightsLogExportPolicySortCreatedAt, godo.InsightsLogExportPolicySortUpdatedAt)
	}
	sortDirection, err := insightsLogExportSortDirection(c)
	if err != nil {
		return nil, err
	}
	return &godo.InsightsLogExportPolicyListOptions{
		Page:            page,
		PerPage:         perPage,
		Sort:            sortField,
		SortDirection:   sortDirection,
		Name:            name,
		DestinationUUID: destinationUUID,
		Region:          region,
		Enabled:         enabled,
	}, nil
}

func insightsLogExportSortDirection(c *CmdConfig) (string, error) {
	sortDirection, err := insightsTrimmedString(c, doctl.ArgInsightsSortDirection)
	if err != nil {
		return "", err
	}
	sortDirection = strings.ToLower(sortDirection)
	if sortDirection != "" &&
		sortDirection != godo.InsightsLogExportSortAscending &&
		sortDirection != godo.InsightsLogExportSortDescending {
		return "", fmt.Errorf("invalid --%s %q: must be %q or %q", doctl.ArgInsightsSortDirection, sortDirection,
			godo.InsightsLogExportSortAscending, godo.InsightsLogExportSortDescending)
	}
	return sortDirection, nil
}

func insightsLogExportHeadersFromFlags(c *CmdConfig, base []godo.InsightsLogExportHeader) ([]godo.InsightsLogExportHeader, error) {
	headers := append([]godo.InsightsLogExportHeader{}, base...)

	// Use StringArray flags (not StringToString): LiveConfig.GetStringMapString
	// reads StringToString via viper.GetStringSlice and silently returns empty
	// maps in the real CLI, so --header / --header-secret were dropped.
	var plain, secret map[string]string
	if c.Doit.IsSet(doctl.ArgInsightsHeader) {
		raw, err := getInsightsStringArray(c, doctl.ArgInsightsHeader)
		if err != nil {
			return nil, err
		}
		plain, err = insightsHeaderPairsToMap(raw, "--header")
		if err != nil {
			return nil, err
		}
	}
	if c.Doit.IsSet(doctl.ArgInsightsHeaderSecret) {
		raw, err := getInsightsStringArray(c, doctl.ArgInsightsHeaderSecret)
		if err != nil {
			return nil, err
		}
		secret, err = insightsHeaderPairsToMap(raw, "--header-secret")
		if err != nil {
			return nil, err
		}
	}
	return overlayInsightsLogExportHeaders(headers, plain, secret)
}

func insightsHeaderPairsToMap(pairs []string, flag string) (map[string]string, error) {
	out := map[string]string{}
	for _, pair := range pairs {
		name, value, err := parseKeyValueLine(pair)
		if err != nil {
			return nil, fmt.Errorf("invalid %s %q: expected name=value", flag, pair)
		}
		name = strings.TrimSpace(name)
		if name == "" {
			return nil, fmt.Errorf("invalid %s %q: header name cannot be empty", flag, pair)
		}
		key := strings.ToLower(name)
		for existing := range out {
			if strings.ToLower(existing) == key {
				return nil, fmt.Errorf("duplicate %s name %q", flag, name)
			}
		}
		out[name] = value
	}
	return out, nil
}

func overlayInsightsLogExportHeaders(base []godo.InsightsLogExportHeader, plain, secret map[string]string) ([]godo.InsightsLogExportHeader, error) {
	indexByName := map[string]int{}
	for i, header := range base {
		key := strings.ToLower(header.Name)
		if _, exists := indexByName[key]; exists {
			return nil, fmt.Errorf("duplicate header name %q", header.Name)
		}
		indexByName[key] = i
	}

	for secretName := range secret {
		for plainName := range plain {
			if strings.EqualFold(secretName, plainName) {
				return nil, fmt.Errorf("header %q cannot be both --header and --header-secret", secretName)
			}
		}
	}

	upsert := func(name, value string, isSecret bool) error {
		name = strings.TrimSpace(name)
		if name == "" {
			return fmt.Errorf("header name cannot be empty")
		}
		key := strings.ToLower(name)
		header := godo.InsightsLogExportHeader{Name: name, Value: value, Secret: isSecret}
		if i, ok := indexByName[key]; ok {
			base[i] = header
			return nil
		}
		indexByName[key] = len(base)
		base = append(base, header)
		return nil
	}

	for _, name := range sortedMapKeys(plain) {
		if err := upsert(name, plain[name], false); err != nil {
			return nil, err
		}
	}
	for _, name := range sortedMapKeys(secret) {
		if err := upsert(name, secret[name], true); err != nil {
			return nil, err
		}
	}
	if base == nil {
		return []godo.InsightsLogExportHeader{}, nil
	}
	return base, nil
}

func validateLogExportDestinationCreateRequest(request *godo.InsightsLogExportDestinationCreateRequest) error {
	if request == nil {
		return fmt.Errorf("destination request is required")
	}
	if strings.TrimSpace(request.Name) == "" {
		return fmt.Errorf("--name is required")
	}
	if err := validateInsightsLogExportEndpoint(request.Endpoint); err != nil {
		return err
	}
	return validateLogExportWriteHeaders(request.Headers, false)
}

func validateInsightsLogExportEndpoint(rawURL string) error {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return fmt.Errorf("--endpoint is required")
	}
	parsed, err := url.ParseRequestURI(rawURL)
	if err != nil || parsed.Scheme != "https" || parsed.Host == "" {
		return fmt.Errorf("endpoint must be a valid HTTPS URL")
	}
	if parsed.User != nil {
		return fmt.Errorf("endpoint must not include credentials; use headers instead")
	}
	path := strings.TrimSuffix(parsed.EscapedPath(), "/")
	if strings.HasSuffix(strings.ToLower(path), "/v1/logs") {
		return fmt.Errorf("endpoint must not include the /v1/logs path suffix")
	}
	return nil
}

func validateLogExportWriteHeaders(headers []godo.InsightsLogExportHeader, update bool) error {
	seen := map[string]struct{}{}
	for _, header := range headers {
		name := strings.TrimSpace(header.Name)
		if name == "" {
			return fmt.Errorf("header name cannot be empty")
		}
		key := strings.ToLower(name)
		if _, ok := seen[key]; ok {
			return fmt.Errorf("duplicate header name %q", name)
		}
		seen[key] = struct{}{}
		if header.Secret && header.Value == "" && !update {
			return fmt.Errorf("secret header %q requires a value on create", name)
		}
	}
	return nil
}

func validateLogExportPolicyCreateRequest(request *godo.InsightsLogExportPolicyCreateRequest) error {
	if request == nil {
		return fmt.Errorf("policy request is required")
	}
	if strings.TrimSpace(request.Name) == "" {
		return fmt.Errorf("--name is required")
	}
	if strings.TrimSpace(request.DestinationUUID) == "" {
		return fmt.Errorf("--destination-uuid is required")
	}
	if strings.TrimSpace(request.Region) == "" {
		return fmt.Errorf("--region is required")
	}
	return nil
}

func sortedMapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

func printInsightsLogExportTestResult(c *CmdConfig, result *godo.InsightsLogExportTestResult) error {
	if result == nil {
		return fmt.Errorf("empty test result")
	}
	// Keep -o json / -o yaml parseable; the structured displayers already carry Success/Error.
	if Output != "text" {
		return nil
	}
	if result.Success {
		_, err := fmt.Fprintln(c.Out, "Delivery test succeeded.")
		return err
	}
	if result.Error == nil {
		_, err := fmt.Fprintln(c.Out, "Delivery test failed.")
		return err
	}
	msg := fmt.Sprintf("Delivery test failed: code=%s", result.Error.Code)
	if result.Error.HTTPStatus != 0 {
		msg = fmt.Sprintf("%s http_status=%d", msg, result.Error.HTTPStatus)
	}
	if result.Error.Message != "" {
		msg = fmt.Sprintf("%s message=%s", msg, result.Error.Message)
	}
	_, err := fmt.Fprintln(c.Out, msg)
	return err
}

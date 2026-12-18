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

package displayers

import (
	"fmt"
	"io"
	"strings"

	"github.com/digitalocean/godo"
)

var insightsLogExportDestinationColumns = []string{
	"UUID", "Name", "Endpoint", "Enabled", "DeliveryStatus", "Headers", "CreatedAt", "UpdatedAt",
}

var insightsLogExportDestinationColumnMap = map[string]string{
	"UUID":           "UUID",
	"Name":           "Name",
	"Endpoint":       "Endpoint",
	"Enabled":        "Enabled",
	"DeliveryStatus": "Delivery Status",
	"Headers":        "Headers",
	"CreatedAt":      "Created At",
	"UpdatedAt":      "Updated At",
}

// InsightsLogExportDestinations displays a page of log export destinations.
type InsightsLogExportDestinations struct {
	Response *godo.InsightsLogExportDestinationList
}

var _ Displayable = &InsightsLogExportDestinations{}

func (d *InsightsLogExportDestinations) JSON(out io.Writer) error {
	response := struct {
		Destinations []godo.InsightsLogExportDestination `json:"destinations,omitempty"`
		Pagination   *insightsLogExportPaginationJSON    `json:"pagination,omitempty"`
	}{}
	if d.Response != nil {
		response.Destinations = d.Response.Destinations
		if d.Response.Pagination != nil {
			response.Pagination = insightsLogExportPaginationForJSON(d.Response.Pagination)
		}
	}
	return writeJSON(response, out)
}

func (d *InsightsLogExportDestinations) Cols() []string {
	return insightsLogExportDestinationColumns
}

func (d *InsightsLogExportDestinations) ColMap() map[string]string {
	return insightsLogExportDestinationColumnMap
}

func (d *InsightsLogExportDestinations) KV() []map[string]any {
	if d.Response == nil {
		return []map[string]any{}
	}
	return insightsLogExportDestinationRows(d.Response.Destinations)
}

// InsightsLogExportDestination displays one log export destination.
type InsightsLogExportDestination struct {
	Destination *godo.InsightsLogExportDestination
}

var _ Displayable = &InsightsLogExportDestination{}

func (d *InsightsLogExportDestination) JSON(out io.Writer) error {
	response := struct {
		Destination *godo.InsightsLogExportDestination `json:"destination"`
	}{Destination: d.Destination}
	return writeJSON(response, out)
}

func (d *InsightsLogExportDestination) Cols() []string {
	return insightsLogExportDestinationColumns
}

func (d *InsightsLogExportDestination) ColMap() map[string]string {
	return insightsLogExportDestinationColumnMap
}

func (d *InsightsLogExportDestination) KV() []map[string]any {
	if d.Destination == nil {
		return []map[string]any{}
	}
	return insightsLogExportDestinationRows([]godo.InsightsLogExportDestination{*d.Destination})
}

var insightsLogExportPolicyColumns = []string{
	"UUID", "Name", "DestinationUUID", "Region", "Enabled", "ResourceURNs", "CreatedAt", "UpdatedAt",
}

var insightsLogExportPolicyColumnMap = map[string]string{
	"UUID":            "UUID",
	"Name":            "Name",
	"DestinationUUID": "Destination UUID",
	"Region":          "Region",
	"Enabled":         "Enabled",
	"ResourceURNs":    "Resource URNs",
	"CreatedAt":       "Created At",
	"UpdatedAt":       "Updated At",
}

// InsightsLogExportPolicies displays a page of log export policies.
type InsightsLogExportPolicies struct {
	Response *godo.InsightsLogExportPolicyList
}

var _ Displayable = &InsightsLogExportPolicies{}

func (d *InsightsLogExportPolicies) JSON(out io.Writer) error {
	response := struct {
		Policies   []godo.InsightsLogExportPolicy   `json:"policies,omitempty"`
		Pagination *insightsLogExportPaginationJSON `json:"pagination,omitempty"`
	}{}
	if d.Response != nil {
		response.Policies = d.Response.Policies
		if d.Response.Pagination != nil {
			response.Pagination = insightsLogExportPaginationForJSON(d.Response.Pagination)
		}
	}
	return writeJSON(response, out)
}

func (d *InsightsLogExportPolicies) Cols() []string {
	return insightsLogExportPolicyColumns
}

func (d *InsightsLogExportPolicies) ColMap() map[string]string {
	return insightsLogExportPolicyColumnMap
}

func (d *InsightsLogExportPolicies) KV() []map[string]any {
	if d.Response == nil {
		return []map[string]any{}
	}
	return insightsLogExportPolicyRows(d.Response.Policies)
}

// InsightsLogExportPolicy displays one log export policy.
type InsightsLogExportPolicy struct {
	Policy *godo.InsightsLogExportPolicy
}

var _ Displayable = &InsightsLogExportPolicy{}

func (d *InsightsLogExportPolicy) JSON(out io.Writer) error {
	response := struct {
		Policy *godo.InsightsLogExportPolicy `json:"policy"`
	}{Policy: d.Policy}
	return writeJSON(response, out)
}

func (d *InsightsLogExportPolicy) Cols() []string {
	return insightsLogExportPolicyColumns
}

func (d *InsightsLogExportPolicy) ColMap() map[string]string {
	return insightsLogExportPolicyColumnMap
}

func (d *InsightsLogExportPolicy) KV() []map[string]any {
	if d.Policy == nil {
		return []map[string]any{}
	}
	return insightsLogExportPolicyRows([]godo.InsightsLogExportPolicy{*d.Policy})
}

// InsightsLogExportTestResult displays a destination delivery test result.
type InsightsLogExportTestResult struct {
	Result *godo.InsightsLogExportTestResult
}

var _ Displayable = &InsightsLogExportTestResult{}

func (d *InsightsLogExportTestResult) JSON(out io.Writer) error {
	return writeJSON(d.Result, out)
}

func (d *InsightsLogExportTestResult) Cols() []string {
	return []string{"Success", "ErrorCode", "HTTPStatus", "Message"}
}

func (d *InsightsLogExportTestResult) ColMap() map[string]string {
	return map[string]string{
		"Success":    "Success",
		"ErrorCode":  "Error Code",
		"HTTPStatus": "HTTP Status",
		"Message":    "Message",
	}
}

func (d *InsightsLogExportTestResult) KV() []map[string]any {
	if d.Result == nil {
		return []map[string]any{}
	}
	row := map[string]any{
		"Success":    d.Result.Success,
		"ErrorCode":  "",
		"HTTPStatus": "",
		"Message":    "",
	}
	if d.Result.Error != nil {
		row["ErrorCode"] = d.Result.Error.Code
		if d.Result.Error.HTTPStatus != 0 {
			row["HTTPStatus"] = d.Result.Error.HTTPStatus
		}
		row["Message"] = d.Result.Error.Message
	}
	return []map[string]any{row}
}

func insightsLogExportDestinationRows(destinations []godo.InsightsLogExportDestination) []map[string]any {
	rows := make([]map[string]any, 0, len(destinations))
	for _, destination := range destinations {
		deliveryStatus := ""
		if destination.Status != nil {
			deliveryStatus = destination.Status.DeliveryStatus
		}
		rows = append(rows, map[string]any{
			"UUID":           destination.UUID,
			"Name":           destination.Name,
			"Endpoint":       destination.Endpoint,
			"Enabled":        destination.Enabled,
			"DeliveryStatus": deliveryStatus,
			"Headers":        formatInsightsLogExportHeaders(destination.Headers),
			"CreatedAt":      formatInsightsTime(destination.CreatedAt),
			"UpdatedAt":      formatInsightsTime(destination.UpdatedAt),
		})
	}
	return rows
}

func insightsLogExportPolicyRows(policies []godo.InsightsLogExportPolicy) []map[string]any {
	rows := make([]map[string]any, 0, len(policies))
	for _, policy := range policies {
		rows = append(rows, map[string]any{
			"UUID":            policy.UUID,
			"Name":            policy.Name,
			"DestinationUUID": policy.DestinationUUID,
			"Region":          policy.Region,
			"Enabled":         policy.Enabled,
			"ResourceURNs":    strings.Join(policy.ResourceURNs, ","),
			"CreatedAt":       formatInsightsTime(policy.CreatedAt),
			"UpdatedAt":       formatInsightsTime(policy.UpdatedAt),
		})
	}
	return rows
}

// formatInsightsLogExportHeaders formats headers for text output without
// printing secret values.
func formatInsightsLogExportHeaders(headers []godo.InsightsLogExportDestinationHeader) string {
	if len(headers) == 0 {
		return ""
	}
	parts := make([]string, 0, len(headers))
	for _, header := range headers {
		switch {
		case header.Secret && header.SecretConfigured:
			parts = append(parts, fmt.Sprintf("%s=<secret>", header.Name))
		case header.Secret:
			parts = append(parts, fmt.Sprintf("%s=<secret unset>", header.Name))
		default:
			parts = append(parts, fmt.Sprintf("%s=%s", header.Name, header.Value))
		}
	}
	return strings.Join(parts, ",")
}

type insightsLogExportPaginationJSON struct {
	Page    int  `json:"page"`
	Pages   *int `json:"pages,omitempty"`
	PerPage int  `json:"per_page"`
	Total   *int `json:"total,omitempty"`
}

func insightsLogExportPaginationForJSON(pagination *godo.InsightsLogExportPagination) *insightsLogExportPaginationJSON {
	result := &insightsLogExportPaginationJSON{
		Page:    pagination.Page,
		PerPage: pagination.PerPage,
	}
	if pagination.Pages > 0 {
		result.Pages = &pagination.Pages
	}
	if pagination.Total > 0 {
		result.Total = &pagination.Total
	}
	return result
}

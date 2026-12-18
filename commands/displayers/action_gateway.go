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

package displayers

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
)

func formatAGTimestamp(ts *godo.Timestamp) string {
	if ts == nil || ts.Time.IsZero() {
		return ""
	}
	return ts.UTC().Format(time.RFC3339)
}

func truncateAGText(s string, maxLen int) string {
	s = strings.Join(strings.Fields(s), " ")
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}

func shortCredentialKind(kind string) string {
	switch kind {
	case godo.ActionGatewayProviderCredentialKindAPIKey:
		return "api_key"
	case godo.ActionGatewayProviderCredentialKindOAuthClient:
		return "oauth_client"
	case godo.ActionGatewayProviderCredentialKindNone:
		return "none"
	default:
		return kind
	}
}

func shortCredentialStatus(status string) string {
	switch status {
	case godo.ActionGatewayProviderCredentialStatusActive:
		return "active"
	case godo.ActionGatewayProviderCredentialStatusDisabled:
		return "disabled"
	case godo.ActionGatewayProviderCredentialStatusDeleted:
		return "deleted"
	default:
		return status
	}
}

// ShortPolicyAction normalizes raw protobuf policy action enum strings for
// readable text-table display while keeping -o json payloads untouched.
func ShortPolicyAction(action string) string {
	switch strings.ToUpper(strings.TrimSpace(action)) {
	case "", "SESSION_POLICY_ACTION_UNSPECIFIED", "UNSPECIFIED":
		return "ask (default)"
	case "SESSION_POLICY_ACTION_ALLOW", "ALLOW":
		return "allow"
	case "SESSION_POLICY_ACTION_ASK", "ASK":
		return "ask"
	case "SESSION_POLICY_ACTION_DENY", "DENY":
		return "deny"
	default:
		return action
	}
}

func shortHealthStatus(status string) string {
	s := strings.TrimSpace(status)
	if strings.HasPrefix(s, "HEALTH_DATA_STATUS_") {
		return strings.ToLower(strings.TrimPrefix(s, "HEALTH_DATA_STATUS_"))
	}
	return s
}

// ActionGatewaySearchResults displays data-plane semantic tool search hits.
type ActionGatewaySearchResults struct {
	Response *do.ActionGatewayDataPlaneSearchResponse
}

var _ Displayable = &ActionGatewaySearchResults{}

func (d *ActionGatewaySearchResults) JSON(out io.Writer) error {
	return writeJSON(d.Response, out)
}

func (d *ActionGatewaySearchResults) Cols() []string {
	return []string{"Query", "Tool", "Version", "Score", "Title", "Description"}
}

func (d *ActionGatewaySearchResults) ColMap() map[string]string {
	return map[string]string{
		"Query":       "Query",
		"Tool":        "Tool",
		"Version":     "Version",
		"Score":       "Score",
		"Title":       "Title",
		"Description": "Description",
	}
}

func (d *ActionGatewaySearchResults) KV() []map[string]any {
	if d.Response == nil || d.Response.Output == nil {
		return nil
	}
	var out []map[string]any
	for _, group := range d.Response.Output.Results {
		for _, hit := range group.Results {
			out = append(out, map[string]any{
				"Query":       truncateAGText(group.UseCase, 40),
				"Tool":        hit.Name,
				"Version":     hit.Version,
				"Score":       fmt.Sprintf("%.2f", hit.Score),
				"Title":       hit.Title,
				"Description": truncateAGText(hit.Description, 72),
			})
		}
	}
	return out
}

// ActionGatewayApprovalDecision displays the result of approving or denying a pending tool call.
type ActionGatewayApprovalDecision struct {
	Decision *do.ActionGatewayApprovalResponse
}

var _ Displayable = &ActionGatewayApprovalDecision{}

func (d *ActionGatewayApprovalDecision) JSON(out io.Writer) error {
	return writeJSON(d.Decision, out)
}

func (d *ActionGatewayApprovalDecision) Cols() []string {
	return []string{"ID", "Status", "ExpiresAt"}
}

func (d *ActionGatewayApprovalDecision) ColMap() map[string]string {
	return map[string]string{
		"ID":        "ID",
		"Status":    "Status",
		"ExpiresAt": "Expires At",
	}
}

func (d *ActionGatewayApprovalDecision) KV() []map[string]any {
	if d.Decision == nil {
		return nil
	}
	return []map[string]any{{
		"ID":        d.Decision.ID,
		"Status":    d.Decision.Status,
		"ExpiresAt": d.Decision.ExpiresAt,
	}}
}

// ActionGatewayDataPlaneTools displays callable tools from GET /tools.
type ActionGatewayDataPlaneTools struct {
	Response *do.ActionGatewayDataPlaneToolsResponse
}

var _ Displayable = &ActionGatewayDataPlaneTools{}

func (d *ActionGatewayDataPlaneTools) JSON(out io.Writer) error {
	return writeJSON(d.Response, out)
}

func (d *ActionGatewayDataPlaneTools) Cols() []string {
	return []string{"Name", "Version", "Title", "Parallelizable", "Description"}
}

func (d *ActionGatewayDataPlaneTools) ColMap() map[string]string {
	return map[string]string{
		"Name":           "Name",
		"Version":        "Version",
		"Title":          "Title",
		"Parallelizable": "Parallelizable",
		"Description":    "Description",
	}
}

func (d *ActionGatewayDataPlaneTools) KV() []map[string]any {
	if d.Response == nil {
		return nil
	}
	out := make([]map[string]any, 0, len(d.Response.Tools))
	for _, tool := range d.Response.Tools {
		out = append(out, map[string]any{
			"Name":           tool.Name,
			"Version":        tool.Version,
			"Title":          tool.Title,
			"Parallelizable": tool.Parallelizable,
			"Description":    truncateAGText(tool.Description, 72),
		})
	}
	return out
}

// ActionGatewayTools displays catalog tools from GET /v2/action-gateway/tools.
type ActionGatewayTools struct {
	Response *godo.ActionGatewayToolsResponse
}

var _ Displayable = &ActionGatewayTools{}

func (d *ActionGatewayTools) JSON(out io.Writer) error {
	return writeJSON(d.Response, out)
}

func (d *ActionGatewayTools) Cols() []string {
	return []string{"Slug", "Toolkit", "Version", "Title", "Description"}
}

func (d *ActionGatewayTools) ColMap() map[string]string {
	return map[string]string{
		"Slug":        "Slug",
		"Toolkit":     "Toolkit",
		"Version":     "Version",
		"Title":       "Title",
		"Description": "Description",
	}
}

func (d *ActionGatewayTools) KV() []map[string]any {
	if d.Response == nil {
		return nil
	}
	out := make([]map[string]any, 0, len(d.Response.Tools))
	for _, tool := range d.Response.Tools {
		slug := tool.ToolSlug
		if slug == "" {
			slug = tool.Name
		}
		out = append(out, map[string]any{
			"Slug":        slug,
			"Toolkit":     tool.ToolkitID,
			"Version":     tool.Version,
			"Title":       tool.Title,
			"Description": truncateAGText(tool.Description, 72),
		})
	}
	return out
}

// ActionGatewayToolSearchResults displays control-plane catalog search hits.
type ActionGatewayToolSearchResults struct {
	Response *godo.ActionGatewaySearchToolsResponse
}

var _ Displayable = &ActionGatewayToolSearchResults{}

func (d *ActionGatewayToolSearchResults) JSON(out io.Writer) error {
	return writeJSON(d.Response, out)
}

func (d *ActionGatewayToolSearchResults) Cols() []string {
	return []string{"Slug", "Provider", "Category", "Version", "Title", "Description"}
}

func (d *ActionGatewayToolSearchResults) ColMap() map[string]string {
	return map[string]string{
		"Slug":        "Slug",
		"Provider":    "Provider",
		"Category":    "Category",
		"Version":     "Version",
		"Title":       "Title",
		"Description": "Description",
	}
}

func (d *ActionGatewayToolSearchResults) KV() []map[string]any {
	if d.Response == nil {
		return nil
	}
	out := make([]map[string]any, 0, len(d.Response.Tools))
	for _, tool := range d.Response.Tools {
		slug := tool.ToolSlug
		if slug == "" {
			slug = tool.Name
		}
		out = append(out, map[string]any{
			"Slug":        slug,
			"Provider":    tool.Provider,
			"Category":    tool.Category,
			"Version":     tool.Version,
			"Title":       tool.Title,
			"Description": truncateAGText(tool.Description, 72),
		})
	}
	return out
}

// ActionGatewayToolVersions displays released versions for a catalog tool.
type ActionGatewayToolVersions struct {
	Response *godo.ActionGatewayToolVersionsResponse
}

var _ Displayable = &ActionGatewayToolVersions{}

func (d *ActionGatewayToolVersions) JSON(out io.Writer) error {
	return writeJSON(d.Response, out)
}

func (d *ActionGatewayToolVersions) Cols() []string {
	return []string{"ToolSlug", "Version", "Latest", "Breaking", "PreviousVersion", "ReleasedAt", "Changes"}
}

func (d *ActionGatewayToolVersions) ColMap() map[string]string {
	return map[string]string{
		"ToolSlug":        "Tool",
		"Version":         "Version",
		"Latest":          "Latest",
		"Breaking":        "Breaking",
		"PreviousVersion": "Previous",
		"ReleasedAt":      "Released At",
		"Changes":         "Changes",
	}
}

func (d *ActionGatewayToolVersions) KV() []map[string]any {
	if d.Response == nil {
		return nil
	}
	out := make([]map[string]any, 0, len(d.Response.Versions))
	for _, v := range d.Response.Versions {
		changes := make([]string, 0, len(v.Changes))
		for _, ch := range v.Changes {
			if ch.Path != "" {
				changes = append(changes, ch.Type+":"+ch.Path)
			} else {
				changes = append(changes, ch.Type)
			}
		}
		out = append(out, map[string]any{
			"ToolSlug":        v.ToolSlug,
			"Version":         v.Version,
			"Latest":          v.Latest,
			"Breaking":        v.Breaking,
			"PreviousVersion": v.PreviousVersion,
			"ReleasedAt":      formatAGTimestamp(v.ReleasedAt),
			"Changes":         strings.Join(changes, ", "),
		})
	}
	return out
}

// ActionGatewayToolkits displays catalog toolkits.
type ActionGatewayToolkits struct {
	Response *godo.ActionGatewayToolkitsResponse
}

var _ Displayable = &ActionGatewayToolkits{}

func (d *ActionGatewayToolkits) JSON(out io.Writer) error {
	return writeJSON(d.Response, out)
}

func (d *ActionGatewayToolkits) Cols() []string {
	return []string{"ID", "Name", "Categories", "Description"}
}

func (d *ActionGatewayToolkits) ColMap() map[string]string {
	return map[string]string{
		"ID":          "ID",
		"Name":        "Name",
		"Categories":  "Categories",
		"Description": "Description",
	}
}

func (d *ActionGatewayToolkits) KV() []map[string]any {
	if d.Response == nil {
		return nil
	}
	out := make([]map[string]any, 0, len(d.Response.Toolkits))
	for _, tk := range d.Response.Toolkits {
		out = append(out, map[string]any{
			"ID":          tk.ID,
			"Name":        tk.Name,
			"Categories":  strings.Join(tk.Categories, ", "),
			"Description": truncateAGText(tk.Description, 72),
		})
	}
	return out
}

// ActionGatewayProviders displays Action Gateway tool providers.
type ActionGatewayProviders struct {
	Providers     []godo.ActionGatewayProvider
	NextPageToken string
}

var _ Displayable = &ActionGatewayProviders{}

func (d *ActionGatewayProviders) JSON(out io.Writer) error {
	payload := struct {
		Providers     []godo.ActionGatewayProvider `json:"providers"`
		NextPageToken string                       `json:"next_page_token,omitempty"`
	}{
		Providers:     d.Providers,
		NextPageToken: d.NextPageToken,
	}
	return writeJSON(payload, out)
}

func (d *ActionGatewayProviders) Cols() []string {
	return []string{"Name", "DisplayName", "AuthTypes", "RequiredParams", "Description"}
}

func (d *ActionGatewayProviders) ColMap() map[string]string {
	return map[string]string{
		"Name":           "Name",
		"DisplayName":    "Display Name",
		"AuthTypes":      "Auth Types",
		"RequiredParams": "Required Params",
		"Description":    "Description",
	}
}

func (d *ActionGatewayProviders) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Providers))
	for _, p := range d.Providers {
		authTypes := p.AuthTypes
		if len(authTypes) == 0 && p.AuthType != "" {
			authTypes = []string{p.AuthType}
		}
		var reqParams []string
		for _, param := range p.ConnectionParameters {
			if param.Required {
				reqParams = append(reqParams, param.Key)
			}
		}
		out = append(out, map[string]any{
			"Name":           p.Name,
			"DisplayName":    p.DisplayName,
			"AuthTypes":      strings.Join(authTypes, ", "),
			"RequiredParams": strings.Join(reqParams, ", "),
			"Description":    truncateAGText(p.Description, 64),
		})
	}
	return out
}

// ActionGatewayProviderHealth displays provider health snapshots.
type ActionGatewayProviderHealth struct {
	Response *godo.ActionGatewayProviderHealthResponse
}

var _ Displayable = &ActionGatewayProviderHealth{}

func (d *ActionGatewayProviderHealth) JSON(out io.Writer) error {
	return writeJSON(d.Response, out)
}

func (d *ActionGatewayProviderHealth) Cols() []string {
	return []string{"Provider", "Status", "Uptime", "P50MS", "P95MS"}
}

func (d *ActionGatewayProviderHealth) ColMap() map[string]string {
	return map[string]string{
		"Provider": "Provider",
		"Status":   "Status",
		"Uptime":   "Uptime %",
		"P50MS":    "P50 (ms)",
		"P95MS":    "P95 (ms)",
	}
}

func (d *ActionGatewayProviderHealth) KV() []map[string]any {
	if d.Response == nil {
		return nil
	}
	out := make([]map[string]any, 0, len(d.Response.Providers))
	for _, item := range d.Response.Providers {
		row := map[string]any{
			"Provider": item.Provider,
			"Status":   "",
			"Uptime":   "",
			"P50MS":    "",
			"P95MS":    "",
		}
		if item.Health != nil {
			row["Status"] = shortHealthStatus(item.Health.DataStatus)
			row["Uptime"] = fmt.Sprintf("%.2f%%", item.Health.UptimePercentage)
			row["P50MS"] = fmt.Sprintf("%.1f", item.Health.LatencyP50MS)
			row["P95MS"] = fmt.Sprintf("%.1f", item.Health.LatencyP95MS)
		}
		out = append(out, row)
	}
	return out
}

// ActionGatewayToolHealth displays tool health snapshots.
type ActionGatewayToolHealth struct {
	Tools    []godo.ActionGatewayToolHealth
	RawValue any
}

var _ Displayable = &ActionGatewayToolHealth{}

func (d *ActionGatewayToolHealth) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Tools, out)
}

func (d *ActionGatewayToolHealth) Cols() []string {
	return []string{"ToolSlug", "Provider", "Status", "Uptime", "P50MS", "P95MS"}
}

func (d *ActionGatewayToolHealth) ColMap() map[string]string {
	return map[string]string{
		"ToolSlug": "Tool",
		"Provider": "Provider",
		"Status":   "Status",
		"Uptime":   "Uptime %",
		"P50MS":    "P50 (ms)",
		"P95MS":    "P95 (ms)",
	}
}

func (d *ActionGatewayToolHealth) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Tools))
	for _, item := range d.Tools {
		row := map[string]any{
			"ToolSlug": item.ToolSlug,
			"Provider": item.Provider,
			"Status":   "",
			"Uptime":   "",
			"P50MS":    "",
			"P95MS":    "",
		}
		if item.Health != nil {
			row["Status"] = shortHealthStatus(item.Health.DataStatus)
			row["Uptime"] = fmt.Sprintf("%.2f%%", item.Health.UptimePercentage)
			row["P50MS"] = fmt.Sprintf("%.1f", item.Health.LatencyP50MS)
			row["P95MS"] = fmt.Sprintf("%.1f", item.Health.LatencyP95MS)
		}
		out = append(out, row)
	}
	return out
}

// ActionGatewayEndpoints displays Action Gateway endpoints.
type ActionGatewayEndpoints struct {
	Endpoints     []godo.ActionGatewayEndpoint
	NextPageToken string
	RawValue      any
}

var _ Displayable = &ActionGatewayEndpoints{}

func (d *ActionGatewayEndpoints) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Endpoints, out)
}

func (d *ActionGatewayEndpoints) Cols() []string {
	return []string{"ID", "Name", "ActorID", "HeadVersion", "Default", "MCPURL", "UpdatedAt"}
}

func (d *ActionGatewayEndpoints) ColMap() map[string]string {
	return map[string]string{
		"ID":          "ID",
		"Name":        "Name",
		"ActorID":     "Actor ID",
		"HeadVersion": "Head Version",
		"Default":     "Default",
		"MCPURL":      "MCP URL",
		"UpdatedAt":   "Updated At",
	}
}

func (d *ActionGatewayEndpoints) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Endpoints))
	for _, ep := range d.Endpoints {
		head := ""
		if ep.HeadVersion != nil {
			head = ep.HeadVersion.ID
			if head == "" && ep.HeadVersion.VersionNumber > 0 {
				head = fmt.Sprintf("v%d", ep.HeadVersion.VersionNumber)
			}
		}
		defLabel := ""
		switch {
		case ep.IsUserDefault:
			defLabel = "user"
		case ep.IsDefault:
			defLabel = "team"
		}
		out = append(out, map[string]any{
			"ID":          ep.ID,
			"Name":        ep.Name,
			"ActorID":     ep.ActorID,
			"HeadVersion": head,
			"Default":     defLabel,
			"MCPURL":      ep.MCPURL,
			"UpdatedAt":   formatAGTimestamp(ep.UpdatedAt),
		})
	}
	return out
}

// ActionGatewayEndpointVersions displays immutable endpoint versions.
type ActionGatewayEndpointVersions struct {
	Versions []godo.ActionGatewayEndpointVersion
	RawValue any
}

var _ Displayable = &ActionGatewayEndpointVersions{}

func (d *ActionGatewayEndpointVersions) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Versions, out)
}

func (d *ActionGatewayEndpointVersions) Cols() []string {
	return []string{"ID", "EndpointID", "VersionNumber", "ActorID", "DefaultAction", "Tools", "MCPURL", "CreatedAt"}
}

func (d *ActionGatewayEndpointVersions) ColMap() map[string]string {
	return map[string]string{
		"ID":            "ID",
		"EndpointID":    "Endpoint ID",
		"VersionNumber": "Version",
		"ActorID":       "Actor ID",
		"DefaultAction": "Default Action",
		"Tools":         "Tools",
		"MCPURL":        "MCP URL",
		"CreatedAt":     "Created At",
	}
}

func (d *ActionGatewayEndpointVersions) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Versions))
	for _, v := range d.Versions {
		defaultAction := ""
		if v.Policy != nil {
			defaultAction = ShortPolicyAction(v.Policy.DefaultAction)
		}
		toolsSummary := "all"
		if v.Tools != nil {
			if len(v.Tools.References) == 0 {
				toolsSummary = "none"
			} else {
				toolsSummary = fmt.Sprintf("%d pinned", len(v.Tools.References))
			}
		}
		out = append(out, map[string]any{
			"ID":            v.ID,
			"EndpointID":    v.EndpointID,
			"VersionNumber": v.VersionNumber,
			"ActorID":       v.ActorID,
			"DefaultAction": defaultAction,
			"Tools":         toolsSummary,
			"MCPURL":        v.MCPURL,
			"CreatedAt":     formatAGTimestamp(v.CreatedAt),
		})
	}
	return out
}

// ActionGatewayConnections displays Action Gateway provider connections.
type ActionGatewayConnections struct {
	Connections []godo.ActionGatewayConnection
	RawValue    any
}

var _ Displayable = &ActionGatewayConnections{}

func (d *ActionGatewayConnections) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Connections, out)
}

func (d *ActionGatewayConnections) Cols() []string {
	return []string{"ID", "Provider", "UserID", "Status", "CredentialKind", "Scopes", "CreatedAt"}
}

func (d *ActionGatewayConnections) ColMap() map[string]string {
	return map[string]string{
		"ID":             "ID",
		"Provider":       "Provider",
		"UserID":         "User ID",
		"Status":         "Status",
		"CredentialKind": "Credential Kind",
		"Scopes":         "Scopes",
		"CreatedAt":      "Created At",
	}
}

func (d *ActionGatewayConnections) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Connections))
	for _, conn := range d.Connections {
		scopes := conn.Scopes
		if len(scopes) == 0 && conn.OAuth != nil {
			scopes = conn.OAuth.Scopes
		}
		out = append(out, map[string]any{
			"ID":             conn.ID,
			"Provider":       conn.Provider,
			"UserID":         conn.UserID,
			"Status":         conn.Status,
			"CredentialKind": shortCredentialKind(conn.CredentialKind),
			"Scopes":         strings.Join(scopes, ", "),
			"CreatedAt":      formatAGTimestamp(conn.CreatedAt),
		})
	}
	return out
}

// ActionGatewayProviderCredentials displays registered team provider credentials.
type ActionGatewayProviderCredentials struct {
	Credentials []godo.ActionGatewayProviderCredential
	RawValue    any
}

var _ Displayable = &ActionGatewayProviderCredentials{}

func (d *ActionGatewayProviderCredentials) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Credentials, out)
}

func (d *ActionGatewayProviderCredentials) Cols() []string {
	return []string{"ID", "Provider", "DisplayName", "Kind", "Status", "ReusableByTeam", "BaseURL", "CreatedAt"}
}

func (d *ActionGatewayProviderCredentials) ColMap() map[string]string {
	return map[string]string{
		"ID":             "ID",
		"Provider":       "Provider",
		"DisplayName":    "Display Name",
		"Kind":           "Kind",
		"Status":         "Status",
		"ReusableByTeam": "Team Reusable",
		"BaseURL":        "Base URL",
		"CreatedAt":      "Created At",
	}
}

func (d *ActionGatewayProviderCredentials) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Credentials))
	for _, cred := range d.Credentials {
		out = append(out, map[string]any{
			"ID":             cred.ID,
			"Provider":       cred.Provider,
			"DisplayName":    cred.DisplayName,
			"Kind":           shortCredentialKind(cred.Kind),
			"Status":         shortCredentialStatus(cred.Status),
			"ReusableByTeam": cred.ReusableByTeam,
			"BaseURL":        cred.BaseURL,
			"CreatedAt":      formatAGTimestamp(cred.CreatedAt),
		})
	}
	return out
}

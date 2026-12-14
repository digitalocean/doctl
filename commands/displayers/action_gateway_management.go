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

	"github.com/digitalocean/godo"
)

// ActionGatewayToolbeltSummaries displays listed or searched toolbelts.
type ActionGatewayToolbeltSummaries struct {
	Toolbelts []godo.ActionGatewayToolbeltSummary
	RawValue  any
}

var _ Displayable = &ActionGatewayToolbeltSummaries{}

func (d *ActionGatewayToolbeltSummaries) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Toolbelts, out)
}

func (d *ActionGatewayToolbeltSummaries) Cols() []string {
	return []string{"Name", "DisplayName", "LatestVersion", "ToolCount", "Status", "Reference", "UpdatedAt"}
}

func (d *ActionGatewayToolbeltSummaries) ColMap() map[string]string {
	return map[string]string{
		"Name":          "Name",
		"DisplayName":   "Display Name",
		"LatestVersion": "Latest Version",
		"ToolCount":     "Tools",
		"Status":        "Status",
		"Reference":     "Reference",
		"UpdatedAt":     "Updated At",
	}
}

func (d *ActionGatewayToolbeltSummaries) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Toolbelts))
	for _, tb := range d.Toolbelts {
		out = append(out, map[string]any{
			"Name":          tb.Name,
			"DisplayName":   tb.DisplayName,
			"LatestVersion": tb.LatestVersion,
			"ToolCount":     tb.ToolCount,
			"Status":        tb.Status,
			"Reference":     tb.ReferenceLatest,
			"UpdatedAt":     formatAGTimestamp(tb.UpdatedAt),
		})
	}
	return out
}

// ActionGatewayToolbelts displays full toolbelt versions.
type ActionGatewayToolbelts struct {
	Toolbelts []godo.ActionGatewayToolbelt
	RawValue  any
}

var _ Displayable = &ActionGatewayToolbelts{}

func (d *ActionGatewayToolbelts) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Toolbelts, out)
}

func (d *ActionGatewayToolbelts) Cols() []string {
	return []string{"Name", "Version", "DisplayName", "ToolCount", "Status", "Reference", "UpdatedAt"}
}

func (d *ActionGatewayToolbelts) ColMap() map[string]string {
	return map[string]string{
		"Name":        "Name",
		"Version":     "Version",
		"DisplayName": "Display Name",
		"ToolCount":   "Tools",
		"Status":      "Status",
		"Reference":   "Reference",
		"UpdatedAt":   "Updated At",
	}
}

func (d *ActionGatewayToolbelts) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Toolbelts))
	for _, tb := range d.Toolbelts {
		out = append(out, map[string]any{
			"Name":        tb.Name,
			"Version":     tb.Version,
			"DisplayName": tb.DisplayName,
			"ToolCount":   tb.ToolCount,
			"Status":      tb.Status,
			"Reference":   tb.Reference,
			"UpdatedAt":   formatAGTimestamp(tb.UpdatedAt),
		})
	}
	return out
}

// ActionGatewayToolbeltProviders displays providers belonging to a toolbelt.
type ActionGatewayToolbeltProviders struct {
	Providers []godo.ActionGatewayToolbeltProvider
	RawValue  any
}

var _ Displayable = &ActionGatewayToolbeltProviders{}

func (d *ActionGatewayToolbeltProviders) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Providers, out)
}

func (d *ActionGatewayToolbeltProviders) Cols() []string {
	return []string{"Provider", "Name", "ToolCount", "Categories", "Description"}
}

func (d *ActionGatewayToolbeltProviders) ColMap() map[string]string {
	return map[string]string{
		"Provider":    "Provider",
		"Name":        "Name",
		"ToolCount":   "Tools",
		"Categories":  "Categories",
		"Description": "Description",
	}
}

func (d *ActionGatewayToolbeltProviders) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Providers))
	for _, p := range d.Providers {
		out = append(out, map[string]any{
			"Provider":    p.Provider,
			"Name":        p.Name,
			"ToolCount":   p.ToolCount,
			"Categories":  strings.Join(p.Categories, ", "),
			"Description": truncateAGText(p.Description, 64),
		})
	}
	return out
}

// ActionGatewayToolbeltTools displays tools belonging to a toolbelt provider.
type ActionGatewayToolbeltTools struct {
	Tools    []godo.ActionGatewayToolbeltTool
	RawValue any
}

var _ Displayable = &ActionGatewayToolbeltTools{}

func (d *ActionGatewayToolbeltTools) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Tools, out)
}

func (d *ActionGatewayToolbeltTools) Cols() []string {
	return []string{"Slug", "Provider", "Category", "Version", "Title", "Description"}
}

func (d *ActionGatewayToolbeltTools) ColMap() map[string]string {
	return map[string]string{
		"Slug":        "Slug",
		"Provider":    "Provider",
		"Category":    "Category",
		"Version":     "Version",
		"Title":       "Title",
		"Description": "Description",
	}
}

func (d *ActionGatewayToolbeltTools) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Tools))
	for _, tool := range d.Tools {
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
			"Description": truncateAGText(tool.Description, 64),
		})
	}
	return out
}

// ActionGatewayMCPServers displays registered custom MCP servers.
type ActionGatewayMCPServers struct {
	Servers  []godo.ActionGatewayMCPServer
	RawValue any
}

var _ Displayable = &ActionGatewayMCPServers{}

func (d *ActionGatewayMCPServers) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Servers, out)
}

func (d *ActionGatewayMCPServers) Cols() []string {
	return []string{"ServerRef", "Endpoint", "Transport", "SyncStatus", "ToolCount", "LastSyncedAt"}
}

func (d *ActionGatewayMCPServers) ColMap() map[string]string {
	return map[string]string{
		"ServerRef":    "Server Ref",
		"Endpoint":     "Endpoint",
		"Transport":    "Transport",
		"SyncStatus":   "Sync Status",
		"ToolCount":    "Tools",
		"LastSyncedAt": "Last Synced At",
	}
}

func (d *ActionGatewayMCPServers) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Servers))
	for _, srv := range d.Servers {
		out = append(out, map[string]any{
			"ServerRef":    srv.ServerRef,
			"Endpoint":     srv.Endpoint,
			"Transport":    srv.Transport,
			"SyncStatus":   srv.SyncStatus,
			"ToolCount":    srv.ToolCount,
			"LastSyncedAt": srv.LastSyncedAt,
		})
	}
	return out
}

// ActionGatewayMCPServerTools displays tools discovered on a custom MCP server.
type ActionGatewayMCPServerTools struct {
	Tools    []godo.ActionGatewayMCPServerTool
	RawValue any
}

var _ Displayable = &ActionGatewayMCPServerTools{}

func (d *ActionGatewayMCPServerTools) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Tools, out)
}

func (d *ActionGatewayMCPServerTools) Cols() []string {
	return []string{"ToolSlug", "CatalogSlug", "Enabled", "Quarantined", "Description"}
}

func (d *ActionGatewayMCPServerTools) ColMap() map[string]string {
	return map[string]string{
		"ToolSlug":    "Tool Slug",
		"CatalogSlug": "Catalog Slug",
		"Enabled":     "Enabled",
		"Quarantined": "Quarantined",
		"Description": "Description",
	}
}

func (d *ActionGatewayMCPServerTools) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Tools))
	for _, tool := range d.Tools {
		out = append(out, map[string]any{
			"ToolSlug":    tool.ToolSlug,
			"CatalogSlug": tool.CatalogSlug,
			"Enabled":     tool.Enabled,
			"Quarantined": tool.Quarantined,
			"Description": truncateAGText(tool.Description, 64),
		})
	}
	return out
}

// ActionGatewayOutputViews displays saved or previewed output views.
type ActionGatewayOutputViews struct {
	Views    []godo.ActionGatewayOutputView
	RawValue any
}

var _ Displayable = &ActionGatewayOutputViews{}

func (d *ActionGatewayOutputViews) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Views, out)
}

func (d *ActionGatewayOutputViews) Cols() []string {
	return []string{"ViewID", "Name", "Tool", "Version", "Kind", "Fields"}
}

func (d *ActionGatewayOutputViews) ColMap() map[string]string {
	return map[string]string{
		"ViewID":  "View ID",
		"Name":    "Name",
		"Tool":    "Tool",
		"Version": "Version",
		"Kind":    "Kind",
		"Fields":  "Fields",
	}
}

func (d *ActionGatewayOutputViews) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Views))
	for _, v := range d.Views {
		tool := v.Tool
		if tool == "" {
			tool = v.ToolID
		}
		out = append(out, map[string]any{
			"ViewID":  v.ViewID,
			"Name":    v.Name,
			"Tool":    tool,
			"Version": v.Version,
			"Kind":    v.Kind,
			"Fields":  strings.Join(v.Fields, ", "),
		})
	}
	return out
}

// ActionGatewaySessions displays Action Gateway control-plane session records.
type ActionGatewaySessions struct {
	Sessions []godo.ActionGatewaySessionRecord
	MCPURL   string
	RawValue any
}

var _ Displayable = &ActionGatewaySessions{}

func (d *ActionGatewaySessions) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.Sessions, out)
}

func (d *ActionGatewaySessions) Cols() []string {
	return []string{"SessionURN", "Name", "ActorID", "DefaultAction", "EndpointID", "UpdatedAt"}
}

func (d *ActionGatewaySessions) ColMap() map[string]string {
	return map[string]string{
		"SessionURN":    "Session URN",
		"Name":          "Name",
		"ActorID":       "Actor ID",
		"DefaultAction": "Default Action",
		"EndpointID":    "Endpoint ID",
		"UpdatedAt":     "Updated At",
	}
}

func (d *ActionGatewaySessions) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.Sessions))
	for _, sess := range d.Sessions {
		defaultAction := ""
		if sess.Policy != nil {
			defaultAction = ShortPolicyAction(sess.Policy.DefaultAction)
		}
		out = append(out, map[string]any{
			"SessionURN":    sess.SessionURN,
			"Name":          sess.Name,
			"ActorID":       sess.ActorID,
			"DefaultAction": defaultAction,
			"EndpointID":    sess.EndpointID,
			"UpdatedAt":     formatAGTimestamp(sess.UpdatedAt),
		})
	}
	return out
}

// ActionGatewayUsers displays listed end-user IDs.
type ActionGatewayUsers struct {
	UserIDs  []string
	RawValue any
}

var _ Displayable = &ActionGatewayUsers{}

func (d *ActionGatewayUsers) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.UserIDs, out)
}

func (d *ActionGatewayUsers) Cols() []string {
	return []string{"UserID"}
}

func (d *ActionGatewayUsers) ColMap() map[string]string {
	return map[string]string{
		"UserID": "User ID",
	}
}

func (d *ActionGatewayUsers) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.UserIDs))
	for _, id := range d.UserIDs {
		out = append(out, map[string]any{"UserID": id})
	}
	return out
}

// ActionGatewayUserDetail displays a single end-user summary.
type ActionGatewayUserDetail struct {
	User     *godo.ActionGatewayUser
	RawValue any
}

var _ Displayable = &ActionGatewayUserDetail{}

func (d *ActionGatewayUserDetail) JSON(out io.Writer) error {
	if d.RawValue != nil {
		return writeJSON(d.RawValue, out)
	}
	return writeJSON(d.User, out)
}

func (d *ActionGatewayUserDetail) Cols() []string {
	return []string{"UserID", "Sessions", "Connections", "Providers"}
}

func (d *ActionGatewayUserDetail) ColMap() map[string]string {
	return map[string]string{
		"UserID":      "User ID",
		"Sessions":    "Sessions",
		"Connections": "Connections",
		"Providers":   "Providers",
	}
}

func (d *ActionGatewayUserDetail) KV() []map[string]any {
	if d.User == nil {
		return nil
	}
	seen := map[string]bool{}
	var providers []string
	for _, c := range d.User.Connections {
		if c.Provider != "" && !seen[c.Provider] {
			seen[c.Provider] = true
			providers = append(providers, c.Provider)
		}
	}
	return []map[string]any{{
		"UserID":      d.User.UserID,
		"Sessions":    len(d.User.Sessions),
		"Connections": len(d.User.Connections),
		"Providers":   strings.Join(providers, ", "),
	}}
}

// ActionGatewayActorLimits displays an actor's configured and effective rate limits.
type ActionGatewayActorLimits struct {
	ActorID  string
	Response *godo.ActionGatewayActorLimitsResponse
}

var _ Displayable = &ActionGatewayActorLimits{}

func (d *ActionGatewayActorLimits) JSON(out io.Writer) error {
	return writeJSON(d.Response, out)
}

func (d *ActionGatewayActorLimits) Cols() []string {
	return []string{"Category", "EffectiveRPM", "OverrideRPM"}
}

func (d *ActionGatewayActorLimits) ColMap() map[string]string {
	return map[string]string{
		"Category":     "Category",
		"EffectiveRPM": "Effective (req/min)",
		"OverrideRPM":  "Override (req/min)",
	}
}

func (d *ActionGatewayActorLimits) KV() []map[string]any {
	if d.Response == nil {
		return nil
	}
	overrides := make(map[string]string, len(d.Response.ConfiguredLimits))
	for _, ov := range d.Response.ConfiguredLimits {
		overrides[ov.Category] = ov.RequestsPerMinute
	}

	categories := []struct {
		key       string
		effective func(*godo.ActionGatewayToolQuotas) string
	}{
		{"web_search", func(q *godo.ActionGatewayToolQuotas) string { return q.WebSearchRequestsPerMinute }},
		{"web_fetch", func(q *godo.ActionGatewayToolQuotas) string { return q.WebFetchRequestsPerMinute }},
		{"native_tool_calls", func(q *godo.ActionGatewayToolQuotas) string { return q.NativeToolCallsRequestsPerMinute }},
		{"non_native_tool_calls", func(q *godo.ActionGatewayToolQuotas) string { return q.NonNativeToolCallsRequestsPerMinute }},
	}

	seen := map[string]bool{}
	var out []map[string]any
	for _, cat := range categories {
		eff := ""
		if d.Response.EffectiveLimits != nil {
			eff = cat.effective(d.Response.EffectiveLimits)
		}
		ov := overrides[cat.key]
		seen[cat.key] = true
		out = append(out, map[string]any{
			"Category":     cat.key,
			"EffectiveRPM": eff,
			"OverrideRPM":  ov,
		})
	}
	for _, ov := range d.Response.ConfiguredLimits {
		if seen[ov.Category] {
			continue
		}
		out = append(out, map[string]any{
			"Category":     ov.Category,
			"EffectiveRPM": fmt.Sprintf("%s", ov.RequestsPerMinute),
			"OverrideRPM":  ov.RequestsPerMinute,
		})
	}
	return out
}

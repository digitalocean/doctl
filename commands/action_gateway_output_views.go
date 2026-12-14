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
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

func addActionGatewayOutputViewsCommands(parent *Command) {
	viewsCmd := &Command{
		Command: &cobra.Command{
			Use:     "output-views",
			Aliases: []string{"output-view"},
			Short:   "Manage Action Gateway tool output views (projections)",
			Long:    `Create, preview, list, inspect, and delete Action Gateway output views that project tool outputs to selected fields.`,
		},
	}
	parent.AddCommand(viewsCmd)

	listCmd := CmdBuilder(viewsCmd, RunActionGatewayOutputViewsList, "list",
		"List Action Gateway output views",
		`List saved Action Gateway output views, optionally filtered by tool name or tool ID.`,
		Writer,
		actionGatewaySubNS("output-views", aliasOpt("ls"), displayerType(&displayers.ActionGatewayOutputViews{}))...,
	)
	AddStringFlag(listCmd, doctl.ArgActionGatewayTool, "", "", "Filter output views by tool slug")
	AddStringFlag(listCmd, doctl.ArgActionGatewayToolID, "", "", "Filter output views by tool ID")
	AddIntFlag(listCmd, doctl.ArgActionGatewayPageSize, "", 50, "Maximum number of views per page")
	AddStringFlag(listCmd, doctl.ArgActionGatewayPageToken, "", "", "Cursor pagination token")
	listCmd.Example = `doctl action-gateway output-views list
doctl action-gateway output-views list --tool exa_web_search`

	getCmd := CmdBuilder(viewsCmd, RunActionGatewayOutputViewsGet, "get <view-id>",
		"Get an Action Gateway output view",
		`Retrieve a saved Action Gateway output view by ID.`,
		Writer,
		actionGatewaySubNS("output-views", displayerType(&displayers.ActionGatewayOutputViews{}))...,
	)
	getCmd.Example = `doctl action-gateway output-views get view-123`

	createCmd := CmdBuilder(viewsCmd, RunActionGatewayOutputViewsCreate, "create",
		"Create an Action Gateway output view",
		`Create and save a tool output projection specifying the fields to keep.`,
		Writer,
		actionGatewaySubNS("output-views", displayerType(&displayers.ActionGatewayOutputViews{}))...,
	)
	AddStringFlag(createCmd, doctl.ArgActionGatewayName, "", "", "Name of the output view", requiredOpt())
	AddStringFlag(createCmd, doctl.ArgActionGatewayTool, "", "", "Tool slug (required unless --tool-id is set)")
	AddStringFlag(createCmd, doctl.ArgActionGatewayToolID, "", "", "Tool ID (required unless --tool is set)")
	AddStringFlag(createCmd, doctl.ArgActionGatewayDescription, "", "", "Description of the output view")
	AddStringSliceFlag(createCmd, doctl.ArgActionGatewayFields, "", nil, "Field paths to retain in the projected output (comma-separated or repeatable)", requiredOpt())
	createCmd.Example = `doctl action-gateway output-views create --name compact-search --tool exa_web_search --fields results[].title,results[].url`

	previewCmd := CmdBuilder(viewsCmd, RunActionGatewayOutputViewsPreview, "preview",
		"Preview and validate an Action Gateway output view without saving it",
		`Validate an output view's field paths and inspect the resulting output schema without saving.`,
		Writer,
		actionGatewaySubNS("output-views", displayerType(&displayers.ActionGatewayOutputViews{}))...,
	)
	AddStringFlag(previewCmd, doctl.ArgActionGatewayTool, "", "", "Tool slug (required unless --tool-id is set)")
	AddStringFlag(previewCmd, doctl.ArgActionGatewayToolID, "", "", "Tool ID (required unless --tool is set)")
	AddStringFlag(previewCmd, doctl.ArgActionGatewayName, "", "", "Optional name for the previewed output view")
	AddStringFlag(previewCmd, doctl.ArgActionGatewayDescription, "", "", "Optional description")
	AddStringSliceFlag(previewCmd, doctl.ArgActionGatewayFields, "", nil, "Field paths to retain in the projected output (comma-separated or repeatable)", requiredOpt())
	previewCmd.Example = `doctl action-gateway output-views preview --tool exa_web_search --fields results[].title,results[].url`

	deleteCmd := CmdBuilder(viewsCmd, RunActionGatewayOutputViewsDelete, "delete <view-id>",
		"Delete an Action Gateway output view",
		`Delete a saved Action Gateway output view by ID.`,
		Writer,
		actionGatewaySubNS("output-views", aliasOpt("rm"))...,
	)
	AddBoolFlag(deleteCmd, doctl.ArgForce, doctl.ArgShortForce, false, "Delete output view without confirmation prompt")
	deleteCmd.Example = `doctl action-gateway output-views delete view-123 --force`
}

// RunActionGatewayOutputViewsList executes `doctl action-gateway output-views list`.
func RunActionGatewayOutputViewsList(c *CmdConfig) error {
	tool, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayTool)
	if err != nil {
		return err
	}
	toolID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayToolID)
	if err != nil {
		return err
	}
	pageSize, err := c.Doit.GetInt(c.NS, doctl.ArgActionGatewayPageSize)
	if err != nil {
		return err
	}
	pageToken, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayPageToken)
	if err != nil {
		return err
	}
	resp, err := c.ActionGateway().ListOutputViews(context.Background(), &godo.ActionGatewayOutputViewListOptions{
		Tool:      strings.TrimSpace(tool),
		ToolID:    strings.TrimSpace(toolID),
		PageSize:  pageSize,
		PageToken: strings.TrimSpace(pageToken),
	})
	if err != nil {
		return err
	}
	if err := c.Display(&displayers.ActionGatewayOutputViews{Views: resp.Views, RawValue: resp}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.NextPageToken != "" {
		fmt.Fprintf(actionGatewayErrWriter(c), "\nNext page token: %s\n", resp.NextPageToken)
	}
	return nil
}

// RunActionGatewayOutputViewsGet executes `doctl action-gateway output-views get <view-id>`.
func RunActionGatewayOutputViewsGet(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	resp, err := c.ActionGateway().GetOutputView(context.Background(), strings.TrimSpace(c.Args[0]))
	if err != nil {
		return err
	}
	var views []godo.ActionGatewayOutputView
	if resp.View != nil {
		views = append(views, *resp.View)
	}
	return c.Display(&displayers.ActionGatewayOutputViews{Views: views, RawValue: resp})
}

// RunActionGatewayOutputViewsCreate executes `doctl action-gateway output-views create`.
func RunActionGatewayOutputViewsCreate(c *CmdConfig) error {
	name, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayName)
	if err != nil {
		return err
	}
	tool, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayTool)
	if err != nil {
		return err
	}
	toolID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayToolID)
	if err != nil {
		return err
	}
	description, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDescription)
	if err != nil {
		return err
	}
	fields, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayFields)
	if err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("--name is required")
	}
	if strings.TrimSpace(tool) == "" && strings.TrimSpace(toolID) == "" {
		return errors.New("specify either --tool or --tool-id")
	}
	if len(fields) == 0 {
		return errors.New("--fields requires at least one field path")
	}

	resp, err := c.ActionGateway().CreateOutputView(context.Background(), &godo.ActionGatewayOutputViewCreateRequest{
		Name:        strings.TrimSpace(name),
		Tool:        strings.TrimSpace(tool),
		ToolID:      strings.TrimSpace(toolID),
		Description: strings.TrimSpace(description),
		Fields:      fields,
	})
	if err != nil {
		return err
	}
	var views []godo.ActionGatewayOutputView
	if resp.View != nil {
		views = append(views, *resp.View)
	}
	return c.Display(&displayers.ActionGatewayOutputViews{Views: views, RawValue: resp})
}

// RunActionGatewayOutputViewsPreview executes `doctl action-gateway output-views preview`.
func RunActionGatewayOutputViewsPreview(c *CmdConfig) error {
	name, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayName)
	if err != nil {
		return err
	}
	tool, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayTool)
	if err != nil {
		return err
	}
	toolID, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayToolID)
	if err != nil {
		return err
	}
	description, err := c.Doit.GetString(c.NS, doctl.ArgActionGatewayDescription)
	if err != nil {
		return err
	}
	fields, err := c.Doit.GetStringSlice(c.NS, doctl.ArgActionGatewayFields)
	if err != nil {
		return err
	}
	if strings.TrimSpace(tool) == "" && strings.TrimSpace(toolID) == "" {
		return errors.New("specify either --tool or --tool-id")
	}
	if len(fields) == 0 {
		return errors.New("--fields requires at least one field path")
	}

	resp, err := c.ActionGateway().PreviewOutputView(context.Background(), &godo.ActionGatewayOutputViewPreviewRequest{
		Name:        strings.TrimSpace(name),
		Tool:        strings.TrimSpace(tool),
		ToolID:      strings.TrimSpace(toolID),
		Description: strings.TrimSpace(description),
		Fields:      fields,
	})
	if err != nil {
		return err
	}
	var views []godo.ActionGatewayOutputView
	if resp.View != nil {
		views = append(views, *resp.View)
	}
	if err := c.Display(&displayers.ActionGatewayOutputViews{Views: views, RawValue: resp}); err != nil {
		return err
	}
	if !actionGatewayIsJSON() && resp.View != nil && len(resp.View.OutputSchema) > 0 {
		fmt.Fprintf(c.Out, "\nProjected Output Schema:\n%s\n", formatPrettyJSON(resp.View.OutputSchema))
	}
	return nil
}

// RunActionGatewayOutputViewsDelete executes `doctl action-gateway output-views delete <view-id>`.
func RunActionGatewayOutputViewsDelete(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}
	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "Action Gateway output view", 1); err != nil {
		return err
	}
	_, err = c.ActionGateway().DeleteOutputView(context.Background(), strings.TrimSpace(c.Args[0]))
	return err
}

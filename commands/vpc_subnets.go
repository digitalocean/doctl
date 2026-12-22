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
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

const vpcSubnetResourceTypes = "droplet, loadbalancer, dbaas, or kubernetes"

// VPCSubnets creates the vpc subnets command.
func VPCSubnets() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:   "subnets",
			Short: "Display commands that manage VPC subnets",
			Long: `The commands under ` + "`" + `doctl vpcs subnets` + "`" + ` manage subnets in a VPC network.

A subnet is a range of private IP addresses inside a VPC. You can list, create, retrieve, update, and delete subnets, and list the resources attached to a subnet.`,
		},
	}

	subnetDetail := `

- The subnet's ID
- The uniform resource name (URN) for the subnet
- The subnet's name
- The range of IP addresses in the subnet, in CIDR notation
- The datacenter region slug where the subnet is located
- The subnet's type
- Whether the subnet is the default subnet in its VPC
- The number of member resources attached to the subnet
- A count of those members by resource type
- The subnet's creation date, in ISO8601 combined date and time format
`

	cmdSubnetGet := CmdBuilder(cmd, RunVPCSubnetGet, "get <vpc-id> <subnet-id>",
		"Retrieve a VPC subnet", "Retrieve information about a subnet in a VPC, including:"+subnetDetail, Writer,
		aliasOpt("g"), displayerType(&displayers.VPCSubnet{}))
	cmdSubnetGet.Example = `The following example retrieves the subnet ` + "`" + `4de7ac8b-495b-4884-9a69-1050c6793cd6` + "`" + ` in the VPC ` + "`" + `f81d4fae-7dec-11d0-a765-00a0c91e6bf6` + "`" + `: doctl vpcs subnets get f81d4fae-7dec-11d0-a765-00a0c91e6bf6 4de7ac8b-495b-4884-9a69-1050c6793cd6`

	cmdSubnetList := CmdBuilder(cmd, RunVPCSubnetList, "list <vpc-id>",
		"List VPC subnets", "Retrieves a list of the subnets in a VPC, including the following information for each:"+subnetDetail, Writer,
		aliasOpt("ls"), displayerType(&displayers.VPCSubnet{}))
	cmdSubnetList.Example = `The following example lists the subnets in a VPC and uses the ` + "`" + `--format` + "`" + ` flag to return only the name, IP range, and region of each: doctl vpcs subnets list f81d4fae-7dec-11d0-a765-00a0c91e6bf6 --format Name,IPRange,Region`

	cmdSubnetCreate := CmdBuilder(cmd, RunVPCSubnetCreate, "create <vpc-id>",
		"Create a VPC subnet", `Creates a subnet in a VPC. The name may contain letters, numbers, hyphens, and underscores, and must be 255 characters or fewer.

The IP range, when set, must be an RFC1918 CIDR with a prefix between /16 and /24, and must not overlap another subnet in the team or VPC.`, Writer,
		aliasOpt("c"), displayerType(&displayers.VPCSubnet{}))
	AddStringFlag(cmdSubnetCreate, doctl.ArgVPCSubnetName, "", "",
		"The subnet's name. Names may contain letters, numbers, hyphens, and underscores.", requiredOpt())
	AddStringFlag(cmdSubnetCreate, doctl.ArgVPCSubnetIPRange, "", "",
		"The subnet's IP range, in CIDR notation, such as `10.20.0.0/16`. Must be an RFC1918 range with a prefix between /16 and /24.")
	cmdSubnetCreate.Example = `The following example creates a subnet named ` + "`" + `new-subnet` + "`" + ` with the IP range ` + "`" + `10.20.0.0/16` + "`" + `: doctl vpcs subnets create f81d4fae-7dec-11d0-a765-00a0c91e6bf6 --name new-subnet --ip-range 10.20.0.0/16`

	cmdSubnetUpdate := CmdBuilder(cmd, RunVPCSubnetUpdate, "update <vpc-id> <subnet-id>",
		"Rename a VPC subnet", "Updates a subnet's name. Names may contain letters, numbers, hyphens, and underscores, and must be 255 characters or fewer.", Writer,
		aliasOpt("u"), displayerType(&displayers.VPCSubnet{}))
	AddStringFlag(cmdSubnetUpdate, doctl.ArgVPCSubnetName, "", "",
		"The subnet's new name. Names may contain letters, numbers, hyphens, and underscores.", requiredOpt())
	cmdSubnetUpdate.Example = `The following example renames a subnet to ` + "`" + `renamed-subnet` + "`" + `: doctl vpcs subnets update f81d4fae-7dec-11d0-a765-00a0c91e6bf6 4de7ac8b-495b-4884-9a69-1050c6793cd6 --name renamed-subnet`

	cmdSubnetDelete := CmdBuilder(cmd, RunVPCSubnetDelete, "delete <vpc-id> <subnet-id>",
		"Permanently delete a VPC subnet", "Permanently deletes a subnet from a VPC. This is irreversible.", Writer, aliasOpt("d", "rm"))
	AddBoolFlag(cmdSubnetDelete, doctl.ArgForce, doctl.ArgShortForce, false,
		"Delete the subnet without a confirmation prompt")
	cmdSubnetDelete.Example = `The following example deletes a subnet without a confirmation prompt: doctl vpcs subnets delete f81d4fae-7dec-11d0-a765-00a0c91e6bf6 4de7ac8b-495b-4884-9a69-1050c6793cd6 --force`

	cmd.AddCommand(vpcSubnetMembers())

	return cmd
}

func vpcSubnetMembers() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:   "members",
			Short: "Display commands that list VPC subnet members",
			Long: `The commands under ` + "`" + `doctl vpcs subnets members` + "`" + ` list the resources attached to a VPC subnet.

Member counts omit resources the caller is not permitted to read.`,
		},
	}

	memberDetail := `

- The member resource's uniform resource name (URN)
- The member resource's name
- The date the member was created, in ISO8601 combined date and time format
`

	cmdMembersList := CmdBuilder(cmd, RunVPCSubnetMembersList, "list <vpc-id> <subnet-id>",
		"List VPC subnet members", "Lists the resources attached to a VPC subnet, including:"+memberDetail+`

Results can be filtered with `+"`"+`--resource-type`+"`"+`. Valid types are `+vpcSubnetResourceTypes+`.`, Writer,
		aliasOpt("ls"), displayerType(&displayers.VPCSubnetMember{}))
	AddStringFlag(cmdMembersList, doctl.ArgVPCSubnetResourceType, "", "",
		"Filter members by resource type. Possible values: `droplet`, `loadbalancer`, `dbaas`, and `kubernetes`.",
		flagHint("one of "+vpcSubnetResourceTypes))
	cmdMembersList.Example = `The following example lists the Droplets attached to a subnet: doctl vpcs subnets members list f81d4fae-7dec-11d0-a765-00a0c91e6bf6 4de7ac8b-495b-4884-9a69-1050c6793cd6 --resource-type droplet`

	return cmd
}

// RunVPCSubnetGet retrieves a subnet in a VPC.
func RunVPCSubnetGet(c *CmdConfig) error {
	vpcID, subnetID, err := vpcAndSubnetIDs(c)
	if err != nil {
		return err
	}

	subnet, err := c.VPCs().GetSubnet(vpcID, subnetID)
	if err != nil {
		return err
	}

	return c.Display(&displayers.VPCSubnet{VPCSubnets: do.VPCSubnets{*subnet}})
}

// RunVPCSubnetList lists the subnets in a VPC.
func RunVPCSubnetList(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}

	list, err := c.VPCs().ListSubnets(c.Args[0])
	if err != nil {
		return err
	}

	return c.Display(&displayers.VPCSubnet{VPCSubnets: list})
}

// RunVPCSubnetCreate creates a subnet in a VPC.
func RunVPCSubnetCreate(c *CmdConfig) error {
	if err := ensureOneArg(c); err != nil {
		return err
	}

	name, err := c.Doit.GetString(c.NS, doctl.ArgVPCSubnetName)
	if err != nil {
		return err
	}
	ipRange, err := c.Doit.GetString(c.NS, doctl.ArgVPCSubnetIPRange)
	if err != nil {
		return err
	}

	req := &godo.VPCSubnetCreateRequest{
		Name:    name,
		IPRange: ipRange,
	}
	subnet, err := c.VPCs().CreateSubnet(c.Args[0], req)
	if err != nil {
		return err
	}

	return c.Display(&displayers.VPCSubnet{VPCSubnets: do.VPCSubnets{*subnet}})
}

// RunVPCSubnetUpdate renames a subnet.
func RunVPCSubnetUpdate(c *CmdConfig) error {
	vpcID, subnetID, err := vpcAndSubnetIDs(c)
	if err != nil {
		return err
	}

	name, err := c.Doit.GetString(c.NS, doctl.ArgVPCSubnetName)
	if err != nil {
		return err
	}

	subnet, err := c.VPCs().UpdateSubnet(vpcID, subnetID, &godo.VPCSubnetUpdateRequest{Name: name})
	if err != nil {
		return err
	}

	return c.Display(&displayers.VPCSubnet{VPCSubnets: do.VPCSubnets{*subnet}})
}

// RunVPCSubnetDelete deletes a subnet from a VPC.
func RunVPCSubnetDelete(c *CmdConfig) error {
	vpcID, subnetID, err := vpcAndSubnetIDs(c)
	if err != nil {
		return err
	}

	force, err := c.Doit.GetBool(c.NS, doctl.ArgForce)
	if err != nil {
		return err
	}
	if err := confirmDelete(force, "VPC subnet", 1); err != nil {
		return err
	}

	return c.VPCs().DeleteSubnet(vpcID, subnetID)
}

// RunVPCSubnetMembersList lists resources attached to a subnet.
func RunVPCSubnetMembersList(c *CmdConfig) error {
	vpcID, subnetID, err := vpcAndSubnetIDs(c)
	if err != nil {
		return err
	}

	resourceType, err := c.Doit.GetString(c.NS, doctl.ArgVPCSubnetResourceType)
	if err != nil {
		return err
	}
	resourceType = strings.TrimSpace(resourceType)
	if resourceType != "" && !validVPCSubnetResourceType(resourceType) {
		return fmt.Errorf("invalid resource type %q: must be one of %s", resourceType, vpcSubnetResourceTypes)
	}

	list, err := c.VPCs().ListSubnetMembers(vpcID, subnetID, resourceType)
	if err != nil {
		return err
	}

	return c.Display(&displayers.VPCSubnetMember{Members: list})
}

func vpcAndSubnetIDs(c *CmdConfig) (string, string, error) {
	switch count := len(c.Args); {
	case count < 2:
		return "", "", doctl.NewMissingArgsErr(c.NS)
	case count > 2:
		return "", "", doctl.NewTooManyArgsErr(c.NS)
	default:
		return c.Args[0], c.Args[1], nil
	}
}

func validVPCSubnetResourceType(resourceType string) bool {
	switch resourceType {
	case "droplet", "loadbalancer", "dbaas", "kubernetes":
		return true
	default:
		return false
	}
}

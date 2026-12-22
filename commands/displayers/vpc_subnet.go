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
	"sort"
	"strings"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
)

// VPCSubnet displays VPC subnets.
type VPCSubnet struct {
	VPCSubnets do.VPCSubnets
}

var _ Displayable = &VPCSubnet{}

func (v *VPCSubnet) JSON(out io.Writer) error {
	return writeJSON(v.VPCSubnets, out)
}

func (v *VPCSubnet) Cols() []string {
	return []string{
		"ID",
		"URN",
		"Name",
		"IPRange",
		"Region",
		"Type",
		"Default",
		"Members",
		"Resources",
		"Created",
	}
}

func (v *VPCSubnet) ColMap() map[string]string {
	return map[string]string{
		"ID":        "ID",
		"URN":       "URN",
		"Name":      "Name",
		"IPRange":   "IP Range",
		"Region":    "Region",
		"Type":      "Type",
		"Default":   "Default",
		"Members":   "Members",
		"Resources": "Resources",
		"Created":   "Created At",
	}
}

func (v *VPCSubnet) KV() []map[string]any {
	out := make([]map[string]any, 0, len(v.VPCSubnets))

	for _, subnet := range v.VPCSubnets {
		members, resources := subnetMemberStats(subnet.VPCSubnet)
		out = append(out, map[string]any{
			"ID":        subnet.ID,
			"URN":       subnet.URN,
			"Name":      subnet.Name,
			"IPRange":   subnet.IPRange,
			"Region":    subnet.Region,
			"Type":      subnet.Type,
			"Default":   subnet.Default,
			"Members":   members,
			"Resources": resources,
			"Created":   subnet.CreatedAt,
		})
	}

	return out
}

func subnetMemberStats(subnet *godo.VPCSubnet) (int, string) {
	if subnet == nil || subnet.Meta == nil || subnet.Meta.Stats == nil {
		return 0, ""
	}

	return subnet.Meta.Stats.Members, formatSubnetResources(subnet.Meta.Stats.Resources)
}

func formatSubnetResources(resources map[string]int) string {
	if len(resources) == 0 {
		return ""
	}

	keys := make([]string, 0, len(resources))
	for key := range resources {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	parts := make([]string, len(keys))
	for i, key := range keys {
		parts[i] = fmt.Sprintf("%s:%d", key, resources[key])
	}

	return strings.Join(parts, ", ")
}

// VPCSubnetMember displays resources attached to a VPC subnet.
type VPCSubnetMember struct {
	Members do.VPCMembers
}

var _ Displayable = &VPCSubnetMember{}

func (m *VPCSubnetMember) JSON(out io.Writer) error {
	return writeJSON(m.Members, out)
}

func (m *VPCSubnetMember) Cols() []string {
	return []string{
		"URN",
		"Name",
		"Created",
	}
}

func (m *VPCSubnetMember) ColMap() map[string]string {
	return map[string]string{
		"URN":     "URN",
		"Name":    "Name",
		"Created": "Created At",
	}
}

func (m *VPCSubnetMember) KV() []map[string]any {
	out := make([]map[string]any, 0, len(m.Members))

	for _, member := range m.Members {
		out = append(out, map[string]any{
			"URN":     member.URN,
			"Name":    member.Name,
			"Created": member.CreatedAt,
		})
	}

	return out
}

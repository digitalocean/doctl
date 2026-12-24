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
	"io"

	"github.com/digitalocean/doctl/do"
)

// SimulatedUser displays evaluation simulated users.
type SimulatedUser struct {
	SimulatedUsers []do.SimulatedUser
}

var _ Displayable = &SimulatedUser{}

func (v *SimulatedUser) JSON(out io.Writer) error {
	return writeJSON(v.SimulatedUsers, out)
}

func (v *SimulatedUser) Cols() []string {
	return []string{
		"UUID",
		"Name",
		"SimulatorModel",
		"SimulatorModelUUID",
		"CreatedAt",
		"UpdatedAt",
	}
}

func (v *SimulatedUser) ColMap() map[string]string {
	return map[string]string{
		"UUID":               "UUID",
		"Name":               "Name",
		"Persona":            "Persona",
		"SimulatorModel":     "Simulator Model",
		"SimulatorModelUUID": "Simulator Model UUID",
		"CreatedAt":          "Created At",
		"UpdatedAt":          "Updated At",
	}
}

func (v *SimulatedUser) KV() []map[string]any {
	if v == nil || v.SimulatedUsers == nil {
		return []map[string]any{}
	}
	out := make([]map[string]any, 0, len(v.SimulatedUsers))
	for _, user := range v.SimulatedUsers {
		out = append(out, map[string]any{
			"UUID":               user.UUID,
			"Name":               user.Name,
			"Persona":            user.Persona,
			"SimulatorModel":     user.SimulatorModelName,
			"SimulatorModelUUID": user.SimulatorModelUUID,
			"CreatedAt":          user.CreatedAt,
			"UpdatedAt":          user.UpdatedAt,
		})
	}
	return out
}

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

package askhints

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestFloor(t *testing.T) {
	tests := map[string]Risk{
		"kubernetes cluster list":               ReadOnly,
		"apps list-deployments":                 ReadOnly,
		"kubernetes options sizes":              ReadOnly,
		"kubernetes cluster delete":             Destructive,
		"kubernetes cluster delete-selective":   Destructive,
		"registry garbage-collection":           Destructive,
		"compute firewall add-rules":            Mutating,
		"kubernetes cluster node-pool update":   Mutating,
		"compute droplet-action power-off":      Mutating,
		"compute droplet-action enable-backups": Mutating,
		"":                                      ReadOnly,
	}
	for path, want := range tests {
		assert.Equal(t, want, Floor(path), path)
	}
}

func TestRisk(t *testing.T) {
	assert.Equal(t, ReadOnly, ParseRisk(" Read-Only "))
	assert.Equal(t, Destructive, ParseRisk("destructive"))
	assert.Equal(t, Mutating, ParseRisk("unknown"))
	assert.Equal(t, Destructive, ReadOnly.Max(Destructive))
	assert.Equal(t, Mutating, Mutating.Max(ReadOnly))
}

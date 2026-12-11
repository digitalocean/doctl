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

// Package askhints holds the risk levels of the commands doctl ask proposes.
// The doctl ask service classifies every step; Floor is a local check on a
// command's name that can only raise the service's label, never lower it.
package askhints

import "strings"

// Risk is how much running a command can change.
type Risk string

// Risk levels, in increasing order.
const (
	ReadOnly    Risk = "read-only"
	Mutating    Risk = "mutating"
	Destructive Risk = "destructive"
)

// ParseRisk reads a risk label as the doctl ask service writes it. Anything
// unrecognized is Mutating.
func ParseRisk(s string) Risk {
	switch Risk(strings.ToLower(strings.TrimSpace(s))) {
	case ReadOnly:
		return ReadOnly
	case Destructive:
		return Destructive
	}
	return Mutating
}

func (r Risk) rank() int {
	switch r {
	case ReadOnly:
		return 0
	case Destructive:
		return 2
	}
	return 1
}

// Max returns the riskier of r and o.
func (r Risk) Max(o Risk) Risk {
	if o.rank() > r.rank() {
		return o
	}
	return r
}

var (
	destructiveVerbs = map[string]bool{
		"delete": true, "rm": true, "remove": true, "destroy": true, "purge": true,
		"rebuild": true, "restore": true, "revoke": true, "garbage-collection": true,
	}
	mutatingVerbs = map[string]bool{
		"create": true, "update": true, "set": true, "add": true, "apply": true, "attach": true,
		"detach": true, "resize": true, "rename": true, "reset": true, "reboot": true,
		"shutdown": true, "snapshot": true, "tag": true, "untag": true, "install": true,
		"upgrade": true, "deploy": true, "import": true, "assign": true, "unassign": true,
	}
	mutatingPrefixes = []string{"create-", "update-", "add-", "set-", "enable-", "disable-", "power-", "remove-"}
)

// Floor is the least risk a command's name implies. path is the canonical
// command path without the leading "doctl", for example "compute droplet
// delete". It is Destructive for verbs that delete or overwrite, Mutating for
// verbs that create or change something, and ReadOnly, which raises nothing,
// for any other name.
func Floor(path string) Risk {
	fields := strings.Fields(path)
	if len(fields) == 0 {
		return ReadOnly
	}
	verb := fields[len(fields)-1]
	switch {
	case destructiveVerbs[verb], strings.HasPrefix(verb, "delete-"):
		return Destructive
	case mutatingVerbs[verb]:
		return Mutating
	}
	for _, p := range mutatingPrefixes {
		if strings.HasPrefix(verb, p) {
			return Mutating
		}
	}
	return ReadOnly
}

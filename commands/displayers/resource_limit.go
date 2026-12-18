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
	"io"

	"github.com/digitalocean/doctl/do"
)

type ResourceLimit struct {
	do.ResourceLimits
}

var _ Displayable = &ResourceLimit{}

func (r *ResourceLimit) JSON(out io.Writer) error {
	return writeJSON(r.ResourceLimits, out)
}

func (r *ResourceLimit) Cols() []string {
	return []string{
		"Product", "Resource", "Limit", "Unit",
	}
}

func (r *ResourceLimit) ColMap() map[string]string {
	return map[string]string{
		"Product":  "Product",
		"Resource": "Resource",
		"Limit":    "Limit",
		"Unit":     "Unit",
	}
}

func (r *ResourceLimit) KV() []map[string]any {
	out := make([]map[string]any, 0, len(r.ResourceLimits))

	for _, rl := range r.ResourceLimits {
		o := map[string]any{
			"Product":  rl.Product,
			"Resource": rl.Resource,
			"Limit":    rl.Limit,
			"Unit":     rl.Unit,
		}
		out = append(out, o)
	}

	return out
}

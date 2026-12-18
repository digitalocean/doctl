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
	"time"

	"github.com/digitalocean/doctl/do"
)

type DropletPendingReclaim struct {
	DropletPendingReclaims do.DropletPendingReclaims
}

var _ Displayable = &DropletPendingReclaim{}

func (d *DropletPendingReclaim) JSON(out io.Writer) error {
	return writeJSON(d.DropletPendingReclaims, out)
}

func (d *DropletPendingReclaim) Cols() []string {
	return []string{
		"DropletID", "EstimatedReclaimAt",
	}
}

func (d *DropletPendingReclaim) ColMap() map[string]string {
	return map[string]string{
		"DropletID": "Droplet ID", "EstimatedReclaimAt": "Estimated Reclaim At",
	}
}

func (d *DropletPendingReclaim) KV() []map[string]any {
	out := make([]map[string]any, 0, len(d.DropletPendingReclaims))

	for _, r := range d.DropletPendingReclaims {
		o := map[string]any{
			"DropletID":          r.DropletID,
			"EstimatedReclaimAt": r.EstimatedReclaimAt.Format(time.RFC3339),
		}

		out = append(out, o)
	}

	return out
}

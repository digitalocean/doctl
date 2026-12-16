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
	"testing"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
)

func TestNfsMountInfoColumns(t *testing.T) {
	share := do.Nfs{Nfs: &godo.Nfs{ID: "share-id", Host: "10.0.0.5", MountPath: "/123/share-id"}}

	list := &Nfs{NfsShares: []do.Nfs{share}, Short: true}
	assert.NotContains(t, list.Cols(), "Host")
	assert.NotContains(t, list.Cols(), "MountPath")
	assert.Contains(t, list.ColMap(), "Host")
	assert.Contains(t, list.ColMap(), "MountPath")

	get := &Nfs{NfsShares: []do.Nfs{share}}
	assert.Equal(t, []string{"Host", "MountPath"}, get.Cols()[len(get.Cols())-2:])

	row := get.KV()[0]
	assert.Equal(t, "10.0.0.5", row["Host"])
	assert.Equal(t, "/123/share-id", row["MountPath"])
	assert.Equal(t, "Mount Path", get.ColMap()["MountPath"])
}

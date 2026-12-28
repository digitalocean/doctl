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
	"bytes"
	"encoding/json"
	"testing"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDatabasesDisplayer_MySQLReplicationType(t *testing.T) {
	d := &Databases{
		Databases: do.Databases{
			{
				Database: &godo.Database{
					ID:                   "db-async",
					Name:                 "async-cluster",
					EngineSlug:           "advanced_mysql",
					VersionSlug:          "8",
					NumNodes:             2,
					RegionSlug:           "nyc3",
					Status:               "online",
					SizeSlug:             "db-s-2vcpu-4gb",
					Connection:           &godo.DatabaseConnection{URI: "mysql://example"},
					MySQLReplicationType: "async",
				},
			},
			{
				Database: &godo.Database{
					ID:         "db-pg",
					Name:       "pg-cluster",
					EngineSlug: "pg",
					Connection: &godo.DatabaseConnection{URI: "postgres://example"},
				},
			},
		},
	}

	// Default columns stay unchanged so unflipped / non-advanced_mysql users don't get an empty column.
	assert.NotContains(t, d.Cols(), "MySQLReplicationType")

	// Available via --format MySQLReplicationType.
	assert.Equal(t, "MySQL Replication Type", d.ColMap()["MySQLReplicationType"])

	kv := d.KV()
	require.Len(t, kv, 2)
	assert.Equal(t, "async", kv[0]["MySQLReplicationType"])
	assert.Equal(t, "", kv[1]["MySQLReplicationType"])

	// JSON output includes mysql_replication_type when set and omits it when empty.
	var buf bytes.Buffer
	require.NoError(t, d.JSON(&buf))

	var out []map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &out))
	require.Len(t, out, 2)
	assert.Equal(t, "async", out[0]["mysql_replication_type"])
	_, exists := out[1]["mysql_replication_type"]
	assert.False(t, exists, "mysql_replication_type should be omitted in JSON when empty")
}

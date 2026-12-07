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
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHarborDatasetTaskCount(t *testing.T) {
	rows := (&HarborDatasets{Datasets: []do.HarborDataset{
		{Name: "ready", Tasks: []do.HarborDatasetTask{{Name: "a"}, {Name: "b"}}},
		{Name: "empty", Tasks: []do.HarborDatasetTask{}},
		{Name: "unknown"},
	}}).KV()

	assert.Equal(t, 2, rows[0]["TaskCount"])
	assert.Equal(t, 0, rows[1]["TaskCount"])
	assert.Equal(t, "-", rows[2]["TaskCount"])
}

func TestHarborDatasetErrorColumn(t *testing.T) {
	updated := time.Date(2026, 12, 2, 8, 22, 20, 0, time.UTC)
	item := &HarborDatasets{Datasets: []do.HarborDataset{
		{
			Name: "broken", Status: do.HarborDatasetFailed, Digest: "sha256:bad",
			Error:     "dataset.toml: name is required\nsee dataset.toml:1",
			UpdatedAt: &updated,
		},
		{
			Name: "ready", Status: do.HarborDatasetReady, Digest: "sha256:ok",
			Tasks:     []do.HarborDatasetTask{{Name: "fix-login"}},
			Error:     "not shown on a ready dataset",
			UpdatedAt: &updated,
		},
	}}

	assert.Equal(t, []string{"Name", "Status", "Tasks", "UUID", "CreatedAt", "Error"}, item.Cols())
	assert.Equal(t, "Error", item.ColMap()["Error"])

	rows := item.KV()
	assert.Equal(t, "dataset.toml: name is required see dataset.toml:1", rows[0]["Error"])
	assert.Empty(t, rows[1]["Error"])

	var out bytes.Buffer
	require.NoError(t, DisplayText(item, &out, false, nil, ui.Env{}))
	text := out.String()
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	require.Len(t, lines, 3)
	assert.Equal(t, []string{"Name", "Status", "Tasks", "UUID", "Created", "At", "Error"}, strings.Fields(lines[0]))
	assert.Contains(t, lines[1], "broken")
	assert.Contains(t, lines[1], "dataset.toml: name is required see dataset.toml:1")
	assert.Contains(t, lines[2], "ready")
	assert.NotContains(t, lines[2], "not shown on a ready dataset")
	assert.NotContains(t, text, "not shown on a ready dataset")

	item.Single = true
	assert.Equal(t, []string{"UUID", "Name", "Status", "CreatedAt", "Updated", "Error"}, item.Cols())
}

func TestHarborDatasetJSONIncludesErrorAndFindings(t *testing.T) {
	item := &HarborDatasets{Single: true, Datasets: []do.HarborDataset{{
		Name: "broken", Status: do.HarborDatasetFailed, Error: "boom",
		Findings: []do.HarborLintFinding{{Rule: "dataset-name", Message: "name is required"}},
	}}}

	var buf bytes.Buffer
	require.NoError(t, item.JSON(&buf))
	assert.Contains(t, buf.String(), `"error": "boom"`)
	assert.Contains(t, buf.String(), `"rule": "dataset-name"`)

	buf.Reset()
	ready := &HarborDatasets{Single: true, Datasets: []do.HarborDataset{{
		Name: "ready", Status: do.HarborDatasetReady,
	}}}
	require.NoError(t, ready.JSON(&buf))
	assert.NotContains(t, buf.String(), `"error"`)
	assert.NotContains(t, buf.String(), `"findings"`)
}

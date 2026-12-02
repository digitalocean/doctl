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
	"testing"

	"github.com/digitalocean/doctl/do"
	"github.com/stretchr/testify/assert"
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

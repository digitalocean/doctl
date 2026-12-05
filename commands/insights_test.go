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

package commands

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestInsightsCommand(t *testing.T) {
	cmd := Insights()

	assert.Equal(t, "insights", cmd.Name())
	assert.Equal(t, manageResourcesGroup, cmd.GroupID)
	assertCommandNames(t, cmd, "notification-channel", "alert-rule", "alert-instance", "metrics", "logs", "spans", "traces", "resource", "dashboard", "log-export")
}

func TestInsightsCommandRegistered(t *testing.T) {
	cmd, _, err := DoitCmd.Find([]string{"insights"})

	assert.NoError(t, err)
	assert.Equal(t, "insights", cmd.Name())
}

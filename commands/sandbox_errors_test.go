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

package commands

import (
	"bytes"
	"errors"
	"net/http"
	"testing"

	"github.com/digitalocean/doctl/internal/ui"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBeautifySandboxError_PathOutsideWorkspace(t *testing.T) {
	err := apiErr(http.StatusForbidden, 0, "path is outside the workspace")
	out := beautifySandboxError(err)

	var pretty *sandboxPrettyError
	require.True(t, errors.As(out, &pretty))
	assert.Equal(t, "Forbidden", pretty.title)
	assert.Equal(t, "path is outside the workspace", pretty.reason)
	assert.Equal(t, http.StatusForbidden, pretty.status)
	assert.Equal(t, "use a path under /workspace", pretty.NextStep())
	assert.NotContains(t, pretty.NextStep(), "auth")

	display := formatStructuredError(ui.Plain(&bytes.Buffer{}, &bytes.Buffer{}), pretty)
	assert.Contains(t, display, "path is outside the workspace")
	assert.Contains(t, display, "use a path under /workspace")
	assert.NotContains(t, display, "doctl auth")
}

func TestBeautifySandboxError_TrustedRequestorIP(t *testing.T) {
	err := apiErr(http.StatusUnauthorized, 0, "trusted requestor IP is required")
	out := beautifySandboxError(err)

	var pretty *sandboxPrettyError
	require.True(t, errors.As(out, &pretty))
	assert.Equal(t, "your client IP is not on the trusted list for this action", pretty.NextStep())
	assert.NotContains(t, pretty.NextStep(), "auth")
}

func TestBeautifySandboxError_NonAuthForbiddenDropsAuthHint(t *testing.T) {
	err := apiErr(http.StatusForbidden, 0, "vpc networking is not available for this size")
	out := beautifySandboxError(err)

	var pretty *sandboxPrettyError
	require.True(t, errors.As(out, &pretty))
	assert.Empty(t, pretty.NextStep())
	assert.Equal(t, "vpc networking is not available for this size", pretty.reason)
}

func TestBeautifySandboxError_RealAuthKeepsHint(t *testing.T) {
	t.Run("401", func(t *testing.T) {
		out := beautifySandboxError(apiErr(http.StatusUnauthorized, 0, "bad token"))
		var pretty *sandboxPrettyError
		require.True(t, errors.As(out, &pretty))
		assert.Contains(t, pretty.NextStep(), "doctl auth login")
	})
	t.Run("403 scope", func(t *testing.T) {
		out := beautifySandboxError(apiErr(http.StatusForbidden, 0, "missing required scope"))
		var pretty *sandboxPrettyError
		require.True(t, errors.As(out, &pretty))
		assert.Contains(t, pretty.NextStep(), "doctl auth list")
	})
}

func TestBeautifySandboxError_LeavesOtherStatusesAlone(t *testing.T) {
	err := apiErr(http.StatusNotFound, 0, "sandbox not found")
	assert.Same(t, err, beautifySandboxError(err))
}

func TestUnderSandboxCommand(t *testing.T) {
	root := Sandbox()
	require.NotNil(t, root)
	var filesInfo *Command
	for _, child := range root.ChildCommands() {
		if child.Name() == "files" {
			for _, sub := range child.ChildCommands() {
				if sub.Name() == "info" {
					filesInfo = sub
				}
			}
		}
	}
	require.NotNil(t, filesInfo)
	assert.True(t, filesInfo.prettySandboxErrors)
	assert.True(t, underSandboxCommand(filesInfo))
}

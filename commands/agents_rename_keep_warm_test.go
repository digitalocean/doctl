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
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const renameSessionID = "11111111-1111-1111-1111-111111111111"

func TestRunAgentsUpdate_RenamesAndEndsKeepWarm(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		name := "my-refactor-session"
		keepWarm := false
		tm.hostedAgents.EXPECT().
			UpdateSession(renameSessionID,
				&godo.HostedAgentSessionUpdateRequest{Name: &name, KeepWarm: &keepWarm}).
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: renameSessionID,
					Name:      name,
					Status:    godo.HostedAgentSessionStatusReady,
				},
			}, nil)

		var buf bytes.Buffer
		config.Out = &buf
		config.Args = []string{renameSessionID}
		config.Doit.Set(config.NS, doctl.ArgAgentName, name)
		config.Doit.Set(config.NS, doctl.ArgAgentKeepWarm, false)

		require.NoError(t, RunAgentsUpdate(config))
		assert.Contains(t, buf.String(), "renamed to my-refactor-session")
		assert.Contains(t, buf.String(), "pauses again after its idle timeout")
	})
}

// An exemption that is turned on is not on the show card either, so the
// command says so itself.
func TestRunAgentsUpdate_KeepsWarm(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		keepWarm := true
		tm.hostedAgents.EXPECT().
			UpdateSession(renameSessionID,
				&godo.HostedAgentSessionUpdateRequest{KeepWarm: &keepWarm}).
			Return(&do.HostedAgentSession{
				HostedAgentSession: &godo.HostedAgentSession{
					SessionID: renameSessionID,
					Name:      "demo",
					Status:    godo.HostedAgentSessionStatusReady,
					KeepWarm:  true,
				},
			}, nil)

		var buf bytes.Buffer
		config.Out = &buf
		config.Args = []string{renameSessionID}
		config.Doit.Set(config.NS, doctl.ArgAgentKeepWarm, true)

		require.NoError(t, RunAgentsUpdate(config))
		assert.Contains(t, buf.String(), "exempt from idle auto-pause")
	})
}

// A settings patch and a config update are two different calls on the server,
// so the command refuses the mix instead of dropping one half of it.
func TestRunAgentsUpdate_ConfigRejectsSettingsAlongside(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(config *CmdConfig)
	}{
		{doctl.ArgAgentName, func(config *CmdConfig) {
			config.Doit.Set(config.NS, doctl.ArgAgentName, "renamed")
		}},
		{doctl.ArgAgentKeepWarm, func(config *CmdConfig) {
			config.Doit.Set(config.NS, doctl.ArgAgentKeepWarm, true)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				config.Args = []string{renameSessionID}
				config.Doit.Set(config.NS, doctl.ArgAgentSpec, writeUpdateSpec(t, updateConfigManifest))
				tc.set(config)

				err := RunAgentsUpdate(config)
				require.Error(t, err)
				assert.Contains(t, err.Error(), "cannot be combined")
			})
		})
	}
}

func TestRunAgentsUpdate_NothingToUpdateNamesRenameAndKeepWarm(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{renameSessionID}

		err := RunAgentsUpdate(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), doctl.ArgAgentName)
		assert.Contains(t, err.Error(), doctl.ArgAgentKeepWarm)
	})
}

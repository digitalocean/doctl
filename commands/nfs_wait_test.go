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
	"errors"
	"testing"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/require"
)

func nfsActionWithStatus(status string) *do.NfsAction {
	return &do.NfsAction{NfsAction: &godo.NfsAction{
		ID:     testNfsActionID,
		Status: status,
		Type:   "attach",
	}}
}

func TestWaitForNfsAction(t *testing.T) {
	t.Run("polls the UUID until the action completes", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			gomockInOrder := []*do.NfsAction{
				nfsActionWithStatus(godo.NfsActionStatusInProgress),
				nfsActionWithStatus(godo.NfsActionStatusInProgress),
				nfsActionWithStatus(godo.NfsActionStatusCompleted),
			}
			for _, a := range gomockInOrder {
				tm.nfsActions.EXPECT().Get(testNfsActionID).Return(a, nil)
			}

			got, err := waitForNfsAction(newTestWaiter(), tm.nfsActions, nfsActionWithStatus(godo.NfsActionStatusInProgress), time.Millisecond)
			require.NoError(t, err)
			require.Equal(t, godo.NfsActionStatusCompleted, got.Status)
		})
	})

	t.Run("a failed action is an error and carries the last action", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.nfsActions.EXPECT().Get(testNfsActionID).Return(nfsActionWithStatus(godo.NfsActionStatusFailed), nil)

			got, err := waitForNfsAction(newTestWaiter(), tm.nfsActions, nfsActionWithStatus(godo.NfsActionStatusInProgress), time.Millisecond)
			require.Error(t, err)
			require.Contains(t, err.Error(), testNfsActionID)
			require.Equal(t, godo.NfsActionStatusFailed, got.Status)
		})
	})

	t.Run("a poll error abandons the wait", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			boom := errors.New("boom")
			tm.nfsActions.EXPECT().Get(testNfsActionID).Return(nil, boom)

			_, err := waitForNfsAction(newTestWaiter(), tm.nfsActions, nfsActionWithStatus(godo.NfsActionStatusInProgress), time.Millisecond)
			require.ErrorIs(t, err, boom)
		})
	})

	t.Run("times out while the action stays in progress", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.nfsActions.EXPECT().Get(testNfsActionID).Return(nfsActionWithStatus(godo.NfsActionStatusInProgress), nil).MinTimes(1)

			w := newTestWaiter()
			w.timeout = 30 * time.Millisecond

			got, err := waitForNfsAction(w, tm.nfsActions, nfsActionWithStatus(godo.NfsActionStatusInProgress), time.Millisecond)
			require.Error(t, err)
			require.Equal(t, godo.NfsActionStatusInProgress, got.Status)
		})
	})

	t.Run("an action without an ID is rejected without polling", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			noID := &do.NfsAction{NfsAction: &godo.NfsAction{}}

			_, err := waitForNfsAction(newTestWaiter(), tm.nfsActions, noID, time.Millisecond)
			require.Error(t, err)
		})
	})
}

// A wait only reads the action. The operation is submitted exactly once, even
// when the wait fails, so a retry by the user is the only way it runs twice.
func TestNfsAttachWaitDoesNotResubmit(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.nfsActions.EXPECT().Attach(testId, "vpc-1", "atl1").Return(&testNfsAction, nil).Times(1)
		tm.nfsActions.EXPECT().Get(testNfsActionID).Return(nfsActionWithStatus(godo.NfsActionStatusFailed), nil).Times(1)

		config.Doit.Set(config.NS, "id", testId)
		config.Doit.Set(config.NS, "vpc-id", "vpc-1")
		config.Doit.Set(config.NS, "region", "atl1")
		config.Doit.Set(config.NS, "wait", true)

		err := nfsAttach(config)
		require.Error(t, err)
		require.Contains(t, err.Error(), testNfsActionID)
	})
}

// Without --wait the action is shown as returned and nothing is parsed or
// polled, so a UUID action ID can never fail the command.
func TestNfsSnapshotCreateWithoutWaitAcceptsUUID(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.nfsActions.EXPECT().Snapshot(testId, "snap", "atl1").Return(&testNfsAction, nil)

		config.Doit.Set(config.NS, "name", "snap")
		config.Doit.Set(config.NS, "share-id", testId)
		config.Doit.Set(config.NS, "region", "atl1")
		config.Doit.Set(config.NS, "wait", false)

		require.NoError(t, nfsSnapshotCreate(config))
	})
}

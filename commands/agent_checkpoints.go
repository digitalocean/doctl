/*
Copyright 2026 The Doctl Authors All rights reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
    15|See the License for the specific language governing permissions and
limitations under the License.
*/

package commands

import (
	"fmt"
	"sort"
	"strings"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/spf13/cobra"
)

// AgentCheckpoints generates the `doctl harness-runtime checkpoint` subtree.
func AgentCheckpoints() *Command {
	cmd := &Command{
		Command: &cobra.Command{
			Use:     "checkpoint",
			Aliases: []string{"checkpoints", "cp"},
			Short:   "Manage session checkpoints (save points)",
			Long:    agentsCheckpointRootHelpMD,
		},
	}

	cmdCreate := CmdBuilder(cmd, RunAgentsCheckpointCreate, "create <session>",
		"Create a checkpoint for a session",
		agentsCheckpointCreateHelpMD,
		Writer, agentPrettyErrors(), aliasOpt("save"),
		displayerType(&displayers.HostedAgentCheckpoint{}))
	AddStringFlag(cmdCreate, doctl.ArgAgentCheckpointLabel, "", "", "Optional label for the checkpoint")
	cmdCreate.Example = `doctl harness-runtime checkpoint create sess_abc123 --label before-refactor`

	cmdList := CmdBuilder(cmd, RunAgentsCheckpointList, "list <session>",
		"List checkpoints for a session",
		agentsCheckpointListHelpMD,
		Writer, agentPrettyErrors(), aliasOpt("ls"),
		displayerType(&displayers.HostedAgentCheckpoint{}))
	AddIntFlag(cmdList, doctl.ArgAgentPageSize, "", 0, "Deprecated and ignored: every checkpoint is listed")
	AddStringFlag(cmdList, doctl.ArgAgentPageToken, "", "", "Deprecated and ignored: every checkpoint is listed")
	cmdList.Flags().MarkDeprecated(doctl.ArgAgentPageSize, "checkpoints are sandbox snapshots and are always listed in full")
	cmdList.Flags().MarkDeprecated(doctl.ArgAgentPageToken, "checkpoints are sandbox snapshots and are always listed in full")
	cmdList.Example = `doctl harness-runtime checkpoint list sess_abc123`

	CmdBuilder(cmd, RunAgentsCheckpointGet, "get <session> <checkpoint-id>",
		"Get a checkpoint",
		agentsCheckpointGetHelpMD,
		Writer, agentPrettyErrors(), aliasOpt("show"),
		displayerType(&displayers.HostedAgentCheckpoint{}))

	CmdBuilder(cmd, RunAgentsCheckpointDelete, "delete <session> <checkpoint-id>",
		"Delete a checkpoint",
		agentsCheckpointDeleteHelpMD,
		Writer, agentPrettyErrors(), aliasOpt("rm"))

	requireAgentSubcommand(cmd)
	return cmd
}

// A checkpoint is a sandbox snapshot. Checkpoints use the sandbox snapshot
// routes of the agent's sandbox (its ID is the session ID), fork and rollback
// use the sandbox fork and rollback routes, and the names are the same as
// before. A snapshot of an agent sandbox can only be used for rollback: it
// cannot be restored into a new sandbox.

// checkpointFromSnapshot shows a sandbox snapshot as a checkpoint.
func checkpointFromSnapshot(s *godo.SandboxSnapshot) godo.HostedAgentCheckpoint {
	cp := godo.HostedAgentCheckpoint{
		CheckpointID: s.ID,
		SessionID:    s.SandboxID,
		Kind:         godo.HostedAgentCheckpointKindExplicit,
		Label:        s.Name,
		SizeBytes:    s.Size(),
		CreatedAt:    s.CreatedAt,
		ErrorMessage: s.ErrorMessage,
	}
	switch s.State {
	case godo.SandboxSnapshotStateComplete:
		cp.Status = godo.HostedAgentCheckpointStatusReady
	case godo.SandboxSnapshotStateFailed:
		cp.Status = godo.HostedAgentCheckpointStatusFailed
	default:
		cp.Status = godo.HostedAgentCheckpointStatusPending
	}
	return cp
}

// sessionForSandbox reads the session of an agent sandbox. The harness API
// may not have it yet, so a failed read gives a session that holds only the ID.
func sessionForSandbox(c *CmdConfig, id string, createdAt godo.Timestamp) *do.HostedAgentSession {
	if sess, err := c.HostedAgents().GetSession(id); err == nil && sess != nil {
		return sess
	}
	return &do.HostedAgentSession{HostedAgentSession: &godo.HostedAgentSession{SessionID: id, CreatedAt: createdAt}}
}

// RunAgentsCheckpointCreate creates an explicit checkpoint (a sandbox snapshot).
func RunAgentsCheckpointCreate(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	label, err := c.Doit.GetString(c.NS, doctl.ArgAgentCheckpointLabel)
	if err != nil {
		return err
	}
	snap, err := c.Sandboxes().CreateSnapshot(sessionID, &godo.SandboxSnapshotCreateRequest{Name: label})
	if err != nil {
		return err
	}
	cp := checkpointFromSnapshot(snap.SandboxSnapshot)
	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentCheckpoint{Checkpoints: []godo.HostedAgentCheckpoint{cp}, Single: true})
	}
	stylingEnabled = detectStyling()
	printCheckpointCard(c.Out, &cp, true)
	return nil
}

// RunAgentsCheckpointList lists the checkpoints (snapshots) of a session,
// newest first.
func RunAgentsCheckpointList(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	snaps, err := c.Sandboxes().ListSnapshots(sessionID)
	if err != nil {
		return err
	}
	checkpoints := make([]godo.HostedAgentCheckpoint, 0, len(snaps))
	for _, s := range snaps {
		checkpoints = append(checkpoints, checkpointFromSnapshot(s.SandboxSnapshot))
	}
	sort.SliceStable(checkpoints, func(i, j int) bool {
		return checkpoints[i].CreatedAt.Time.After(checkpoints[j].CreatedAt.Time)
	})
	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentCheckpoint{Checkpoints: checkpoints})
	}
	stylingEnabled = detectStyling()
	printCheckpointsList(c.Out, checkpoints)
	return nil
}

// agentSnapshot reads one snapshot and checks that it belongs to the session.
func agentSnapshot(c *CmdConfig, sessionID, snapshotID string) (*do.SandboxSnapshot, error) {
	snap, err := c.Sandboxes().GetSnapshot(snapshotID)
	if err != nil {
		return nil, err
	}
	if snap.SandboxID != sessionID {
		return nil, fmt.Errorf("checkpoint %s belongs to session %s, not %s", snapshotID, snap.SandboxID, sessionID)
	}
	return snap, nil
}

// RunAgentsCheckpointGet fetches one checkpoint.
func RunAgentsCheckpointGet(c *CmdConfig) error {
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	snap, err := agentSnapshot(c, sessionID, c.Args[1])
	if err != nil {
		return err
	}
	cp := checkpointFromSnapshot(snap.SandboxSnapshot)
	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentCheckpoint{Checkpoints: []godo.HostedAgentCheckpoint{cp}, Single: true})
	}
	stylingEnabled = detectStyling()
	printCheckpointCard(c.Out, &cp, false)
	return nil
}

// RunAgentsCheckpointDelete deletes a checkpoint.
func RunAgentsCheckpointDelete(c *CmdConfig) error {
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	snap, err := agentSnapshot(c, sessionID, c.Args[1])
	if err != nil {
		return err
	}
	if err := c.Sandboxes().DeleteSnapshot(snap.ID); err != nil {
		return err
	}
	stylingEnabled = detectStyling()
	printAgentSuccess(c.Out, fmt.Sprintf("Deleted checkpoint %s", snap.ID))
	return nil
}

// RunAgentsFork forks a session into N independent children, each a new
// sandbox started from the current state of the session. The sandbox fork
// route cannot start from an earlier checkpoint, so --from-checkpoint is
// refused.
func RunAgentsFork(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	fromCP, err := c.Doit.GetString(c.NS, doctl.ArgAgentFromCheckpoint)
	if err != nil {
		return err
	}
	if fromCP != "" {
		return fmt.Errorf("--%s is not supported: a fork starts from the current state of the session. Roll the session back with `%s rollback` first, or fork now", doctl.ArgAgentFromCheckpoint, agentCLI)
	}
	count, err := c.Doit.GetInt(c.NS, doctl.ArgAgentForkCount)
	if err != nil {
		return err
	}
	if count < 0 || count > godo.HostedAgentForkMaxCount {
		return fmt.Errorf("--count must be between 1 and %d (got %d); omit or use 0 for server default of 1", godo.HostedAgentForkMaxCount, count)
	}
	if count == 0 {
		count = 1
	}
	res, err := c.Sandboxes().Fork(sessionID, count, "")
	if err != nil {
		return err
	}
	sessions := make([]do.HostedAgentSession, 0, len(res.Forks))
	var failed []string
	for i, f := range res.Forks {
		if f.Sandbox == nil {
			msg := "no sandbox returned"
			if f.Error != nil {
				msg = f.Error.Message
			}
			failed = append(failed, fmt.Sprintf("fork %d: %s", i+1, msg))
			continue
		}
		sessions = append(sessions, *sessionForSandbox(c, f.Sandbox.ID, f.Sandbox.CreatedAt))
	}
	if agentStructuredOutput(c) {
		if err := c.Display(&displayers.HostedAgentSession{Sessions: sessions}); err != nil {
			return err
		}
	} else {
		stylingEnabled = detectStyling()
		printSessionsList(c.Out, sessions)
	}
	if len(failed) > 0 {
		return fmt.Errorf("some forks did not start: %s", strings.Join(failed, "; "))
	}
	return nil
}

// RunAgentsRollback rolls a session back to a checkpoint in place.
func RunAgentsRollback(c *CmdConfig) error {
	if len(c.Args) < 2 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	sessionID, err := resolveSessionRef(c.HostedAgents(), c.Args[0])
	if err != nil {
		return err
	}
	sb, err := c.Sandboxes().Rollback(sessionID, c.Args[1], "")
	if err != nil {
		return err
	}
	sess := sessionForSandbox(c, sb.ID, sb.CreatedAt)
	if agentStructuredOutput(c) {
		return c.Display(&displayers.HostedAgentSession{Sessions: []do.HostedAgentSession{*sess}, Single: true})
	}
	stylingEnabled = detectStyling()
	printSessionShowCard(c.Out, sess)
	return nil
}

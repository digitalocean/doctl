package sandbox

import (
	"context"

	"github.com/digitalocean/godo"
)

// AgentSandbox is a sandbox created from an agent manifest: a harness session
// with an agent in it. Get one from Client.CreateAgent, GetSession or
// ListSessions.
//
// The sandbox API does not serve a session's sandbox, so an AgentSandbox runs
// everything through the harness API:
//
//   - Exec runs a command in the session's sandbox (Agent.Exec, with an
//     ExecResult back), and Pause and Resume pause and resume the session.
//   - Agent is the harness API: the agent (Run, Send, Events) and every other
//     session call (checkpoints, forks, config updates).
//   - Commands, Files, SandboxInfo, IsRunning and CreateSnapshot are sandbox
//     API calls. They return an *UnsupportedError and make no request.
//
// Kill and Delete destroy the session, with its sandbox.
type AgentSandbox struct {
	client *Client

	// Info is the session record as last returned by the API. Agent.Refresh
	// updates it.
	Info godo.HostedAgentSession

	// Agent is the harness API for this session.
	Agent *AgentHandle

	// Exec runs commands in this sandbox through the harness session.
	Exec *AgentExec

	// ownsConfig is set for a session created from a manifest: the API saved
	// a config for it, which Kill deletes (and so revokes the managed key).
	ownsConfig bool
}

func newAgentSandbox(c *Client, info godo.HostedAgentSession) *AgentSandbox {
	box := &AgentSandbox{client: c, Info: info}
	box.Agent = &AgentHandle{box: box}
	box.Exec = &AgentExec{box: box}
	return box
}

// SessionID is the harness session ID.
func (b *AgentSandbox) SessionID() string { return b.Info.SessionID }

// SandboxID is the ID of the session's sandbox. It is empty until the session
// has one: call Agent.WaitUntilReady.
func (b *AgentSandbox) SandboxID() string { return b.Info.SandboxID }

// Status is the session status as last returned by the API.
func (b *AgentSandbox) Status() godo.HostedAgentSessionStatus { return b.Info.Status }

// refused is the error for a sandbox API member. name is the member, and use
// the harness call to use instead, when there is one.
func refused(name, use string) error {
	if use != "" {
		return unsupported(`an agent sandbox (kind "session") has no box.%s: use %s`, name, use)
	}
	return unsupported(`an agent sandbox (kind "session") has no box.%s: it is not supported on an agent sandbox`, name)
}

// Commands is not supported on an agent sandbox.
func (b *AgentSandbox) Commands() error { return refused("Commands", "") }

// Files is not supported on an agent sandbox.
func (b *AgentSandbox) Files() error { return refused("Files", "") }

// SandboxInfo is not supported on an agent sandbox. Use Agent.Refresh, then Info.
func (b *AgentSandbox) SandboxInfo(ctx context.Context) (*godo.Sandbox, error) {
	return nil, refused("SandboxInfo", "box.Agent.Refresh")
}

// IsRunning is not supported on an agent sandbox. Use Agent.Refresh, then Status.
func (b *AgentSandbox) IsRunning(ctx context.Context) (bool, error) {
	return false, refused("IsRunning", "box.Agent.Refresh and box.Status")
}

// CreateSnapshot is not supported on an agent sandbox.
func (b *AgentSandbox) CreateSnapshot(ctx context.Context, params *SnapshotParams) (*Snapshot, error) {
	return nil, refused("CreateSnapshot", "")
}

// Pause pauses the session, as Agent.Pause does.
func (b *AgentSandbox) Pause(ctx context.Context) error { return b.Agent.Pause(ctx) }

// Resume resumes the session, as Agent.Resume does.
func (b *AgentSandbox) Resume(ctx context.Context) error { return b.Agent.Resume(ctx) }

// Kill deletes the agent sandbox for good. It is the one call that goes to
// the harness API instead of the sandbox API: it destroys the session, which
// deletes its sandbox and the config saved for its manifest, and revokes the
// managed key. Deleting only the sandbox would leave the session and the key
// behind. It reports false, with no error, when the session is already gone.
func (b *AgentSandbox) Kill(ctx context.Context) (bool, error) {
	err := b.Agent.Destroy(ctx)
	if err == nil {
		return true, nil
	}
	if !IsNotFound(err) {
		return false, err
	}
	// Already gone. Still remove the saved config, so the managed key is revoked.
	return false, b.Agent.deleteOwnConfig(ctx)
}

// DeleteOptions are the options for Delete.
type DeleteOptions struct {
	// PurgeHistory is refused: no API purges a session's records yet.
	PurgeHistory bool
}

// Delete is Kill with the spec's options.
func (b *AgentSandbox) Delete(ctx context.Context, opts *DeleteOptions) (bool, error) {
	if opts != nil && opts.PurgeHistory {
		return false, unsupported("Delete: PurgeHistory is not supported: no API purges a session's records yet")
	}
	return b.Kill(ctx)
}

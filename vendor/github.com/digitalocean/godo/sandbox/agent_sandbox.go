package sandbox

import (
	"context"

	"github.com/digitalocean/godo"
)

// AgentSandbox is a sandbox with a managed agent in it. Get one from
// Client.CreateAgent, or Sandbox.AsAgent on a sandbox from Get, List
// or Connect whose record has an agent.
//
// It is a bare Sandbox, so every sandbox call works on it: Commands, Files,
// Exec, Pause, Resume, CreateSnapshot, Fork, Rollback, GetPreviewURL, Refresh,
// IsRunning, WaitUntilRunning, Kill and Delete go to the sandbox API on the
// sandbox ID. The sandbox ID is also the agent's session ID.
//
// Agent adds the agent: Run, Send, Events, History, the approvals and Cancel go
// to the sandbox API's agent routes. Only triggers (Trigger, BoundTrigger) use
// the harness API.
type AgentSandbox struct {
	*Sandbox

	// Agent is the agent of this sandbox. It shadows the bare Sandbox's
	// stand-in.
	Agent *AgentHandle
}

func newAgentSandbox(c *Client, info godo.Sandbox) *AgentSandbox {
	return wrapAgentSandbox(newSandbox(c, info))
}

// wrapAgentSandbox puts the agent on a bare Sandbox. It sends no request.
func wrapAgentSandbox(sb *Sandbox) *AgentSandbox {
	box := &AgentSandbox{Sandbox: sb}
	box.Agent = &AgentHandle{box: box}
	return box
}

// SessionID is the agent's session ID, which is the sandbox ID.
func (b *AgentSandbox) SessionID() string { return b.Info.ID }

// SandboxID is the sandbox ID.
func (b *AgentSandbox) SandboxID() string { return b.Info.ID }

// SandboxInfo reads the sandbox record again and returns it.
func (b *AgentSandbox) SandboxInfo(ctx context.Context) (*godo.Sandbox, error) {
	if err := b.Refresh(ctx); err != nil {
		return nil, err
	}
	info := b.Info
	return &info, nil
}

// Delete is Kill with the spec's options.
func (b *AgentSandbox) Delete(ctx context.Context, opts *DeleteOptions) (bool, error) {
	if opts != nil && opts.PurgeHistory {
		return false, unsupported("Delete: PurgeHistory is not supported: no API purges an agent's records yet")
	}
	return b.Kill(ctx)
}

// DeleteOptions are the options for Delete.
type DeleteOptions struct {
	// PurgeHistory is refused: no API purges a sandbox's records yet.
	PurgeHistory bool
}

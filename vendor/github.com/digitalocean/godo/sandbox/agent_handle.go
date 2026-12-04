package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/digitalocean/godo"
)

// Harness is the harness API of a session: the agent and every other session
// call. AgentSandbox.Agent is an *AgentHandle. Sandbox.Agent is a stand-in
// whose every call fails with an *UnsupportedError, because a bare sandbox
// has no agent.
type Harness interface {
	Run(ctx context.Context, text string, opts *AgentRunOptions) (*AgentRunResult, error)
	Send(ctx context.Context, text string) (string, error)
	Events(ctx context.Context, opts *godo.HostedAgentSessionStreamOptions) (*godo.HostedAgentSessionStream, error)
	History(ctx context.Context, from string) ([]godo.HostedAgentEvent, error)
	ResolveApproval(ctx context.Context, requestID string, outcome godo.HostedAgentHITLOutcome, reason string) error
	Approve(ctx context.Context, requestID, reason string) error
	Reject(ctx context.Context, requestID, reason string) error
	Defer(ctx context.Context, requestID, reason string) error
	Detach() error
	Checkpoint(ctx context.Context, label string) (*godo.HostedAgentCheckpoint, error)
	Fork(ctx context.Context, fromCheckpointID string, count int) ([]*AgentSandbox, error)
	Rollback(ctx context.Context, checkpointID string) error
	Pause(ctx context.Context) error
	Resume(ctx context.Context) error
	Refresh(ctx context.Context) error
	WaitUntilReady(ctx context.Context, opts *WaitOptions) error
	Destroy(ctx context.Context) error
	UpdateConfig(ctx context.Context, manifestYAML string) (*godo.HostedAgentSessionConfigUpdateResponse, error)
	Exec(ctx context.Context, argv []string, opts *godo.HostedAgentSandboxExecRequest) (*godo.HostedAgentSandboxExecResponse, error)
}

var _ Harness = (*AgentHandle)(nil)

// AgentHandle is the harness API of one session, from AgentSandbox.Agent. It
// talks to the agent and the session, never to the sandbox API. A call needs
// the session to be ready.
type AgentHandle struct {
	box *AgentSandbox

	// OnApproval answers the agent's approval requests during Run, when
	// AgentRunOptions.OnApproval is nil.
	OnApproval ApprovalHandler
}

// ApprovalHandler decides an ApprovalRequest by calling its Approve, Reject or
// Defer. Without a handler a request stays pending until something else
// resolves it.
type ApprovalHandler func(ctx context.Context, req *ApprovalRequest) error

// ApprovalRequest is a request from the agent for a human decision.
type ApprovalRequest struct {
	// ID is the request ID.
	ID    string
	RunID string
	// Category is "permission", "question" or "plan_approval", when the agent
	// classified it.
	Category string
	// Tool is the tool the agent wants to use, for agent kinds that report it.
	Tool string
	// Details is the agent's full request.
	Details map[string]any

	handle *AgentHandle
}

// Approve lets the call go ahead.
func (r *ApprovalRequest) Approve(ctx context.Context, reason string) error {
	return r.handle.Approve(ctx, r.ID, reason)
}

// Reject refuses the call.
func (r *ApprovalRequest) Reject(ctx context.Context, reason string) error {
	return r.handle.Reject(ctx, r.ID, reason)
}

// Defer leaves the request for a person: it stays pending.
func (r *ApprovalRequest) Defer(ctx context.Context, reason string) error {
	return r.handle.Defer(ctx, r.ID, reason)
}

func (h *AgentHandle) api() godo.HostedAgentsService { return h.box.client.API.HostedAgents }
func (h *AgentHandle) id() string                    { return h.box.Info.SessionID }

// SessionID is the harness session ID.
func (h *AgentHandle) SessionID() string { return h.id() }

// API is the underlying harness service, for the session calls this handle
// does not wrap, such as workspace transfers. Pass SessionID to them.
func (h *AgentHandle) API() godo.HostedAgentsService { return h.api() }

// Send sends a prompt without waiting and returns the run ID.
func (h *AgentHandle) Send(ctx context.Context, text string) (string, error) {
	out, _, err := h.api().SendInput(ctx, h.id(), &godo.HostedAgentSendInputRequest{Text: text})
	if err != nil {
		return "", err
	}
	return out.RunID, nil
}

// Events opens the live event stream, with the options of StreamSession. It
// does not reconnect: the caller must Close it. A nil opts reads live events.
func (h *AgentHandle) Events(ctx context.Context, opts *godo.HostedAgentSessionStreamOptions) (*godo.HostedAgentSessionStream, error) {
	stream, _, err := h.api().StreamSession(ctx, h.id(), opts)
	return stream, err
}

// History returns a finished replay of recent events, oldest first. Pass the
// ID of an event as from to resume after it.
func (h *AgentHandle) History(ctx context.Context, from string) ([]godo.HostedAgentEvent, error) {
	stream, err := h.Events(ctx, &godo.HostedAgentSessionStreamOptions{ReplayOnly: true, ReplayFrom: from})
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	var events []godo.HostedAgentEvent
	for stream.Next() {
		events = append(events, stream.Current())
	}
	return events, stream.Err()
}

// ResolveApproval answers an approval request by its ID, from any process
// that can read the session.
func (h *AgentHandle) ResolveApproval(ctx context.Context, requestID string, outcome godo.HostedAgentHITLOutcome, reason string) error {
	_, err := h.api().ResolveHITL(ctx, h.id(), requestID, &godo.HostedAgentResolveHITLRequest{
		Outcome: outcome,
		Reason:  reason,
		Source:  godo.HostedAgentResolutionSourceOutOfBand,
	})
	return err
}

// Approve approves a request by its ID.
func (h *AgentHandle) Approve(ctx context.Context, requestID, reason string) error {
	return h.ResolveApproval(ctx, requestID, godo.HostedAgentHITLOutcomeApprove, reason)
}

// Reject rejects a request by its ID.
func (h *AgentHandle) Reject(ctx context.Context, requestID, reason string) error {
	return h.ResolveApproval(ctx, requestID, godo.HostedAgentHITLOutcomeReject, reason)
}

// Defer leaves a request for a person: it stays pending.
func (h *AgentHandle) Defer(ctx context.Context, requestID, reason string) error {
	return h.ResolveApproval(ctx, requestID, godo.HostedAgentHITLOutcomeDefer, reason)
}

// Detach is not supported: the agent is fixed when the session is created.
func (h *AgentHandle) Detach() error {
	return unsupported("Agent.Detach is not supported: the agent is fixed when the session is created")
}

// Checkpoint saves the session, between turns, and returns once it is ready.
func (h *AgentHandle) Checkpoint(ctx context.Context, label string) (*godo.HostedAgentCheckpoint, error) {
	cp, _, err := h.api().CreateCheckpoint(ctx, h.id(), &godo.HostedAgentCheckpointCreateRequest{Label: label})
	return cp, err
}

// Fork copies the session, from a checkpoint or from its current state when
// fromCheckpointID is empty, into count new sessions (zero means one). The new
// sessions are not waited for: call Agent.WaitUntilReady on them.
func (h *AgentHandle) Fork(ctx context.Context, fromCheckpointID string, count int) ([]*AgentSandbox, error) {
	out, _, err := h.api().ForkSession(ctx, h.id(), &godo.HostedAgentForkSessionRequest{FromCheckpointID: fromCheckpointID, Count: count})
	if err != nil {
		return nil, err
	}
	boxes := make([]*AgentSandbox, len(out.Sessions))
	for i := range out.Sessions {
		boxes[i] = newAgentSandbox(h.box.client, out.Sessions[i])
	}
	return boxes, nil
}

// Rollback restores the session to a checkpoint. That replaces the sandbox,
// and the AgentSandbox follows it.
func (h *AgentHandle) Rollback(ctx context.Context, checkpointID string) error {
	info, _, err := h.api().RollbackToCheckpoint(ctx, h.id(), checkpointID)
	if err != nil {
		return err
	}
	h.setInfo(*info)
	return nil
}

// Pause pauses the session. AgentSandbox.Pause is the same call.
func (h *AgentHandle) Pause(ctx context.Context) error {
	if _, err := h.api().PauseSession(ctx, h.id()); err != nil {
		return err
	}
	return h.Refresh(ctx)
}

// Resume resumes a paused session.
func (h *AgentHandle) Resume(ctx context.Context) error {
	if _, err := h.api().ResumeSession(ctx, h.id()); err != nil {
		return err
	}
	return h.Refresh(ctx)
}

// Refresh reads the session record again.
func (h *AgentHandle) Refresh(ctx context.Context) error {
	info, _, err := h.api().GetSession(ctx, h.id())
	if err != nil {
		return err
	}
	h.setInfo(*info)
	return nil
}

func (h *AgentHandle) setInfo(info godo.HostedAgentSession) {
	h.box.Info = info
}

// WaitUntilReady polls until the session is ready, which also gives it a
// sandbox. It fails if the session failed or was destroyed, and when the wait
// runs out. Timeout defaults to 10 minutes and PollInterval to 1 second; a
// shorter ctx deadline wins.
func (h *AgentHandle) WaitUntilReady(ctx context.Context, opts *WaitOptions) error {
	timeout, interval := 10*time.Minute, time.Second
	if opts != nil {
		if opts.Timeout > 0 {
			timeout = opts.Timeout
		}
		if opts.PollInterval > 0 {
			interval = opts.PollInterval
		}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	for {
		switch h.box.Info.Status {
		case godo.HostedAgentSessionStatusReady, godo.HostedAgentSessionStatusDetached:
			return nil
		case godo.HostedAgentSessionStatusFailed, godo.HostedAgentSessionStatusDestroying, godo.HostedAgentSessionStatusDestroyed:
			return fmt.Errorf("sandbox: session %s will not become ready: %s", h.id(), h.box.Info.Status)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("sandbox: session %s was not ready in time (last status %s): %w", h.id(), h.box.Info.Status, ctx.Err())
		case <-time.After(interval):
		}
		if err := h.Refresh(ctx); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("sandbox: session %s was not ready in time (last status %s): %w", h.id(), h.box.Info.Status, ctx.Err())
			}
			return err
		}
	}
}

// Destroy destroys the session and its sandbox. A persistent workspace
// survives. For a session created by CreateAgent it also deletes the config the
// API saved for it, which revokes its managed key. A session that is already
// gone is an error here: Kill reports it as false instead.
func (h *AgentHandle) Destroy(ctx context.Context) error {
	if _, err := h.api().DestroySession(ctx, h.id()); err != nil {
		return err
	}
	return h.deleteOwnConfig(ctx)
}

func (h *AgentHandle) deleteOwnConfig(ctx context.Context) error {
	id := h.box.Info.ConfigID
	if !h.box.ownsConfig || id == "" {
		return nil
	}
	h.box.ownsConfig = false
	// 409: a fork still uses it, and deletes it when it is destroyed. 404: already gone.
	if _, err := h.api().DeleteAgentConfig(ctx, id); err != nil && !IsConflict(err) && !IsNotFound(err) {
		return err
	}
	return nil
}

// UpdateConfig changes the live config of the session from a manifest. See
// HostedAgentsService.UpdateSessionConfig for what it can change.
func (h *AgentHandle) UpdateConfig(ctx context.Context, manifestYAML string) (*godo.HostedAgentSessionConfigUpdateResponse, error) {
	out, _, err := h.api().UpdateSessionConfig(ctx, h.id(), &godo.HostedAgentSessionConfigUpdateRequest{ManifestYAML: manifestYAML})
	if err != nil {
		return nil, err
	}
	if out.Session != nil {
		h.setInfo(*out.Session)
	}
	return out, nil
}

// Exec runs a command in the session's sandbox through the harness API. For
// a mapped *ExecResult use AgentSandbox.Exec.
func (h *AgentHandle) Exec(ctx context.Context, argv []string, opts *godo.HostedAgentSandboxExecRequest) (*godo.HostedAgentSandboxExecResponse, error) {
	if len(argv) == 0 {
		return nil, errors.New("sandbox: argv must not be empty")
	}
	req := godo.HostedAgentSandboxExecRequest{}
	if opts != nil {
		req = *opts
	}
	req.Argv = argv
	out, _, err := h.api().ExecInSandbox(ctx, h.id(), &req)
	return out, err
}

package sandbox

import (
	"context"
	"errors"

	"github.com/digitalocean/godo"
)

// Harness is the agent of a sandbox. AgentSandbox.Agent is an *AgentHandle.
// Sandbox.Agent is a stand-in whose every call fails with an
// *UnsupportedError, because a bare sandbox has no agent.
type Harness interface {
	Run(ctx context.Context, text string, opts *AgentRunOptions) (*AgentRunResult, error)
	Send(ctx context.Context, text string) (string, error)
	Events(ctx context.Context, opts *godo.SandboxAgentEventsOptions) (*godo.HostedAgentSessionStream, error)
	History(ctx context.Context, from string) ([]godo.HostedAgentEvent, error)
	ResolveApproval(ctx context.Context, requestID string, outcome godo.HostedAgentHITLOutcome, reason string) error
	Approve(ctx context.Context, requestID, reason string) error
	Reject(ctx context.Context, requestID, reason string) error
	Defer(ctx context.Context, requestID, reason string) error
	Cancel(ctx context.Context, runID string) (*godo.SandboxAgentCancelResponse, error)
	Detach() error
	Checkpoint(ctx context.Context, label string) (*Snapshot, error)
	Fork(ctx context.Context, fromCheckpointID string, count int) ([]*AgentSandbox, error)
	Rollback(ctx context.Context, checkpointID string) error
	Pause(ctx context.Context) error
	Resume(ctx context.Context) error
	Refresh(ctx context.Context) error
	WaitUntilReady(ctx context.Context, opts *WaitOptions) error
	Destroy(ctx context.Context) error
	Exec(ctx context.Context, argv []string, opts *godo.HostedAgentSandboxExecRequest) (*godo.HostedAgentSandboxExecResponse, error)
}

var _ Harness = (*AgentHandle)(nil)

// AgentHandle is the agent of one sandbox, from AgentSandbox.Agent. Run, Send,
// Events, History, the approvals and Cancel call the sandbox API's agent routes
// (/v2/sandboxes/{id}/agent/...). The lifecycle calls are the sandbox's own.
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

func (h *AgentHandle) api() godo.SandboxesService { return h.box.client.API.Sandboxes }
func (h *AgentHandle) id() string                 { return h.box.Info.ID }

// SessionID is the agent's session ID, which is the sandbox ID.
func (h *AgentHandle) SessionID() string { return h.id() }

// Send sends a prompt without waiting and returns the run ID.
func (h *AgentHandle) Send(ctx context.Context, text string) (string, error) {
	out, _, err := h.api().StartAgentRun(ctx, h.id(), &godo.HostedAgentSendInputRequest{Text: text})
	if err != nil {
		return "", err
	}
	return out.RunID, nil
}

// Events opens the live event stream. It does not reconnect: the caller must
// Close it. A nil opts reads live events. The stream drops an event whose ID it
// already returned; compare events by EventID, never by Seq.
func (h *AgentHandle) Events(ctx context.Context, opts *godo.SandboxAgentEventsOptions) (*godo.HostedAgentSessionStream, error) {
	stream, _, err := h.api().StreamAgentEvents(ctx, h.id(), opts)
	return stream, err
}

// History returns a finished replay of recent events, oldest first. Pass the
// ID of an event as from to resume after it.
func (h *AgentHandle) History(ctx context.Context, from string) ([]godo.HostedAgentEvent, error) {
	stream, err := h.Events(ctx, &godo.SandboxAgentEventsOptions{ReplayOnly: true, ReplayFrom: from})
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
// that can read the sandbox. The API also accepts an ID it does not know.
func (h *AgentHandle) ResolveApproval(ctx context.Context, requestID string, outcome godo.HostedAgentHITLOutcome, reason string) error {
	_, err := h.api().ResolveAgentApproval(ctx, h.id(), requestID, &godo.HostedAgentResolveHITLRequest{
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

// Cancel stops the turn in flight. A non-empty runID names the turn; an empty
// one cancels whichever turn is running. The Outcome of the result says what
// the agent did: acked, no_turn or unsupported.
func (h *AgentHandle) Cancel(ctx context.Context, runID string) (*godo.SandboxAgentCancelResponse, error) {
	out, _, err := h.api().CancelAgentRun(ctx, h.id(), &godo.SandboxAgentCancelRequest{RunID: runID})
	return out, err
}

// Detach is not supported: the agent is fixed when the sandbox is created.
func (h *AgentHandle) Detach() error {
	return unsupported("Agent.Detach is not supported: the agent is fixed when the sandbox is created")
}

// Checkpoint takes a snapshot of the sandbox, as AgentSandbox.CreateSnapshot
// does, with label as its name (1 to 63 characters: lowercase letters, digits
// and hyphens; empty for none). It returns as soon as the capture starts. A
// snapshot of an agent sandbox cannot start a new sandbox: use it with
// Rollback.
func (h *AgentHandle) Checkpoint(ctx context.Context, label string) (*Snapshot, error) {
	return h.box.CreateSnapshot(ctx, &SnapshotParams{Name: label})
}

// Fork copies the sandbox, in its current state, into count new agent
// sandboxes (zero means one), as Fork does. A fork from a checkpoint is not
// supported, so fromCheckpointID must be empty. A fork that did not start is
// reported in the error, with the ones that did.
func (h *AgentHandle) Fork(ctx context.Context, fromCheckpointID string, count int) ([]*AgentSandbox, error) {
	if fromCheckpointID != "" {
		return nil, unsupported("Agent.Fork from a checkpoint is not supported: fork the sandbox as it is, or Rollback to the snapshot first")
	}
	results, err := h.box.Fork(ctx, count)
	if err != nil {
		return nil, err
	}
	var boxes []*AgentSandbox
	var errs []error
	for _, r := range results {
		if r.Err != nil {
			errs = append(errs, r.Err)
			continue
		}
		boxes = append(boxes, newAgentSandbox(h.box.client, r.Sandbox.Info))
	}
	return boxes, errors.Join(errs...)
}

// Rollback restores the sandbox to one of its own snapshots, as Rollback does.
func (h *AgentHandle) Rollback(ctx context.Context, snapshotID string) error {
	return h.box.Rollback(ctx, snapshotID)
}

// Pause pauses the sandbox. AgentSandbox.Pause is the same call.
func (h *AgentHandle) Pause(ctx context.Context) error { return h.box.Pause(ctx) }

// Resume resumes a paused sandbox.
func (h *AgentHandle) Resume(ctx context.Context) error { return h.box.Resume(ctx) }

// Refresh reads the sandbox record again.
func (h *AgentHandle) Refresh(ctx context.Context) error { return h.box.Refresh(ctx) }

// WaitUntilReady polls until the sandbox is running. It fails if the sandbox
// is paused or the wait runs out. Timeout defaults to 2 minutes and
// PollInterval to 1 second; a shorter ctx deadline wins.
func (h *AgentHandle) WaitUntilReady(ctx context.Context, opts *WaitOptions) error {
	return h.box.WaitUntilRunning(ctx, opts)
}

// Destroy deletes the sandbox. A persistent workspace survives. A sandbox that
// is already gone is an error here: Kill reports it as false instead.
func (h *AgentHandle) Destroy(ctx context.Context) error {
	_, err := h.api().Delete(ctx, h.id())
	return err
}

// Exec runs a command in the sandbox and waits for it, as Exec.Run does. For
// the full options use AgentSandbox.Exec.
func (h *AgentHandle) Exec(ctx context.Context, argv []string, opts *godo.HostedAgentSandboxExecRequest) (*godo.HostedAgentSandboxExecResponse, error) {
	if len(argv) == 0 {
		return nil, errors.New("sandbox: argv must not be empty")
	}
	o := &ExecOptions{}
	if opts != nil {
		o.Cwd, o.TimeoutSeconds = opts.Workdir, opts.TimeoutSeconds
	}
	res, err := h.box.Exec.Run(ctx, argv, o)
	if err != nil {
		return nil, err
	}
	return &godo.HostedAgentSandboxExecResponse{ExitCode: int(res.ExitCode), Stdout: res.Stdout, Stderr: res.Stderr}, nil
}

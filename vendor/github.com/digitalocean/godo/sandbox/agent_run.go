package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/digitalocean/godo"
)

// defaultRunTimeout is how long Run waits for a run to end.
const defaultRunTimeout = 30 * time.Minute

// AgentRunOptions are the options for Run. Every field is optional.
type AgentRunOptions struct {
	// OnText is called with each piece of text as the agent streams it.
	OnText func(text string)
	// OnEvent is called with every event of this run.
	OnEvent func(event godo.HostedAgentEvent)
	// OnApproval is called when the agent asks for approval. Decide by calling
	// Approve, Reject or Defer on the request. Without it the handler on
	// AgentHandle.OnApproval is used.
	OnApproval ApprovalHandler
	// Timeout is how long to wait for the run to end. It defaults to 30
	// minutes. Negative waits without limit. Like ctx, it stops the wait, not
	// the run.
	Timeout time.Duration
}

// AgentRunResult is what a finished run produced.
type AgentRunResult struct {
	RunID string
	// Completed is false when the run failed: see Error.
	Completed bool
	// Text is the agent's streamed text, joined.
	Text string
	// Usage is the token and cost totals, from run.completed.
	Usage *AgentRunUsage
	// Error is why the run failed, from run.failed.
	Error *AgentRunError
}

// AgentRunUsage is the usage of a completed run.
type AgentRunUsage struct {
	TokensIn   int64
	TokensOut  int64
	CostMicros int64
}

// AgentRunError is why a run failed.
type AgentRunError struct {
	Code    int64
	Message string
}

func (e *AgentRunError) Error() string {
	return fmt.Sprintf("sandbox: run failed (code %d): %s", e.Code, e.Message)
}

// Run sends a prompt and returns when the turn ends. A run that fails is a
// result with Completed false, not an error.
func (h *AgentHandle) Run(ctx context.Context, text string, opts *AgentRunOptions) (*AgentRunResult, error) {
	if opts == nil {
		opts = &AgentRunOptions{}
	}
	timeout := opts.Timeout
	if timeout == 0 {
		timeout = defaultRunTimeout
	}
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	onApproval := opts.OnApproval
	if onApproval == nil {
		onApproval = h.OnApproval
	}

	// Attach first, so no event of the run is missed.
	stream, err := h.Events(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer stream.Close()
	runID, err := h.Send(ctx, text)
	if err != nil {
		return nil, err
	}

	res := &AgentRunResult{RunID: runID}
	for stream.Next() {
		ev := stream.Current()
		if ev.RunID != runID {
			continue
		}
		if opts.OnEvent != nil {
			opts.OnEvent(ev)
		}
		var p map[string]any
		_ = json.Unmarshal(ev.Payload, &p)
		switch ev.Kind {
		case godo.HostedAgentEventKindTokenChunk:
			if t, ok := p["text"].(string); ok {
				res.Text += t
				if opts.OnText != nil {
					opts.OnText(t)
				}
			}
		case godo.HostedAgentEventKindHITLRequested:
			if onApproval != nil {
				if err := onApproval(ctx, h.approvalRequest(ev, p)); err != nil {
					return nil, err
				}
			}
		case godo.HostedAgentEventKindRunCompleted:
			res.Completed = true
			res.Usage = &AgentRunUsage{TokensIn: asInt(p["total_tokens_in"]), TokensOut: asInt(p["total_tokens_out"]), CostMicros: asInt(p["run_cost_micros"])}
			return res, nil
		case godo.HostedAgentEventKindRunFailed:
			msg, _ := p["message"].(string)
			res.Error = &AgentRunError{Code: asInt(p["code"]), Message: msg}
			return res, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("sandbox: run %s on session %s did not end in time; it may still be running: %w", runID, h.id(), err)
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("sandbox: the event stream ended before run " + runID + " finished")
}

func (h *AgentHandle) approvalRequest(ev godo.HostedAgentEvent, p map[string]any) *ApprovalRequest {
	id, _ := p["hitl_id"].(string)
	details, _ := p["payload"].(map[string]any)
	category, _ := details["category"].(string)
	tool, _ := details["tool_name"].(string)
	return &ApprovalRequest{ID: id, RunID: ev.RunID, Category: category, Tool: tool, Details: details, handle: h}
}

func asInt(v any) int64 {
	f, _ := v.(float64)
	return int64(f)
}

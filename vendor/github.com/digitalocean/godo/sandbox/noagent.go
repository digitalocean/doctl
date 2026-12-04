package sandbox

import (
	"context"

	"github.com/digitalocean/godo"
)

// noAgent is Sandbox.Agent: a bare sandbox has no agent. Every call fails with
// an *UnsupportedError and makes no request.
type noAgent struct{}

var _ Harness = noAgent{}

func noAgentErr() error {
	return unsupported(`a bare sandbox (kind "sandbox") has no agent. Create one with ` +
		"Client.CreateAgent to use `sbx.Agent`")
}

func (noAgent) Run(context.Context, string, *AgentRunOptions) (*AgentRunResult, error) {
	return nil, noAgentErr()
}
func (noAgent) Send(context.Context, string) (string, error) { return "", noAgentErr() }
func (noAgent) Events(context.Context, *godo.HostedAgentSessionStreamOptions) (*godo.HostedAgentSessionStream, error) {
	return nil, noAgentErr()
}
func (noAgent) History(context.Context, string) ([]godo.HostedAgentEvent, error) {
	return nil, noAgentErr()
}
func (noAgent) ResolveApproval(context.Context, string, godo.HostedAgentHITLOutcome, string) error {
	return noAgentErr()
}
func (noAgent) Approve(context.Context, string, string) error { return noAgentErr() }
func (noAgent) Reject(context.Context, string, string) error  { return noAgentErr() }
func (noAgent) Defer(context.Context, string, string) error   { return noAgentErr() }
func (noAgent) Detach() error                                 { return noAgentErr() }
func (noAgent) Checkpoint(context.Context, string) (*godo.HostedAgentCheckpoint, error) {
	return nil, noAgentErr()
}
func (noAgent) Fork(context.Context, string, int) ([]*AgentSandbox, error) {
	return nil, noAgentErr()
}
func (noAgent) Rollback(context.Context, string) error             { return noAgentErr() }
func (noAgent) Pause(context.Context) error                        { return noAgentErr() }
func (noAgent) Resume(context.Context) error                       { return noAgentErr() }
func (noAgent) Refresh(context.Context) error                      { return noAgentErr() }
func (noAgent) WaitUntilReady(context.Context, *WaitOptions) error { return noAgentErr() }
func (noAgent) Destroy(context.Context) error                      { return noAgentErr() }
func (noAgent) UpdateConfig(context.Context, string) (*godo.HostedAgentSessionConfigUpdateResponse, error) {
	return nil, noAgentErr()
}
func (noAgent) Exec(context.Context, []string, *godo.HostedAgentSandboxExecRequest) (*godo.HostedAgentSandboxExecResponse, error) {
	return nil, noAgentErr()
}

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

package do

import (
	"context"
	"errors"

	"github.com/digitalocean/godo"
)

// sandboxAgentSessions is a HostedAgentsService whose session actions run on
// the sandbox API. A sandbox created with an agent is also a harness-runtime
// session with the same ID, so the commands that act on one session keep their
// code and only the transport changes: prompt, event stream, approvals and
// cancel go to /v2/sandboxes/{id}/agent/*, and pause, resume and remove go to
// the bare sandbox routes. Everything else (reading a session, configs,
// triggers, templates, workspaces, connections) stays on the harness API.
type sandboxAgentSessions struct {
	HostedAgentsService
	sandboxes SandboxesService
}

// NewSandboxAgentSessions wraps a HostedAgentsService so that the actions on
// one agent sandbox use the sandbox API.
func NewSandboxAgentSessions(base HostedAgentsService, sandboxes SandboxesService) HostedAgentsService {
	return &sandboxAgentSessions{HostedAgentsService: base, sandboxes: sandboxes}
}

func (s *sandboxAgentSessions) SendInput(sessionID string, input *godo.HostedAgentSendInputRequest) (*godo.HostedAgentSendInputResponse, error) {
	return s.sandboxes.StartAgentRun(sessionID, input)
}

// StreamSession opens agent/events. Only ReplayOnly and ReplayFrom exist on
// that route; the options it has no field for are refused rather than dropped.
func (s *sandboxAgentSessions) StreamSession(ctx context.Context, sessionID string, opt *godo.HostedAgentSessionStreamOptions) (*godo.HostedAgentSessionStream, error) {
	ev := &godo.SandboxAgentEventsOptions{}
	if opt != nil {
		if opt.Before != "" || opt.Limit != 0 || opt.IncludeRaw {
			return nil, errors.New("agent events: Before, Limit and IncludeRaw are not supported by the sandbox agent route")
		}
		ev.ReplayOnly = opt.ReplayOnly
		ev.ReplayFrom = opt.ReplayFrom
	}
	return s.sandboxes.StreamAgentEvents(ctx, sessionID, ev)
}

func (s *sandboxAgentSessions) ResolveHITL(sessionID, requestID string, body *godo.HostedAgentResolveHITLRequest) error {
	return s.sandboxes.ResolveAgentApproval(sessionID, requestID, body)
}

func (s *sandboxAgentSessions) CancelTurn(sessionID, runID string) (HostedAgentCancelTurnResult, error) {
	res, err := s.sandboxes.CancelAgentRun(sessionID, runID)
	if err != nil {
		return HostedAgentCancelTurnResult{}, err
	}
	out := HostedAgentCancelTurnResult{Outcome: HostedAgentCancelTurnOutcome(res.Outcome), RunID: res.RunID}
	if out.RunID == "" {
		out.RunID = runID
	}
	return out, nil
}

func (s *sandboxAgentSessions) PauseSession(sessionID string) error {
	_, err := s.sandboxes.Pause(sessionID)
	return err
}

func (s *sandboxAgentSessions) ResumeSession(sessionID string) error {
	_, err := s.sandboxes.Resume(sessionID)
	return err
}

func (s *sandboxAgentSessions) DestroySession(sessionID string) error {
	return s.sandboxes.Delete(sessionID)
}

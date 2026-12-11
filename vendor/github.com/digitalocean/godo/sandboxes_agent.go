package godo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

const (
	sandboxAgentRunsPath      = sandboxesBasePath + "/%s/agent/runs"
	sandboxAgentEventsPath    = sandboxesBasePath + "/%s/agent/events"
	sandboxAgentApprovalsPath = sandboxesBasePath + "/%s/agent/approvals/%s"
	sandboxAgentCancelPath    = sandboxesBasePath + "/%s/agent/cancel"
)

// SandboxAgent is the managed coding agent of a sandbox, set on
// SandboxCreateRequest.Agent.
type SandboxAgent struct {
	// Harness is the agent to run: "claude-code", "opencode", "codex",
	// "cursor", "hermes", "openhands", "crewai", "langgraph" or
	// "codex-agentapi". Required.
	Harness string `json:"harness"`
	// Model is a model id from the inference catalog. Empty uses the agent's
	// default.
	Model string `json:"model,omitempty"`
	// Permissions says which tools the agent may use without asking. Nil keeps
	// the agent's default policy.
	Permissions *SandboxAgentPermissions `json:"permissions,omitempty"`
	// Secrets are credentials for the agent, keyed by the environment variable
	// that holds each one. A name cannot also be in SandboxCreateRequest.EnvVars.
	// They are never returned.
	Secrets map[string]SandboxAgentSecret `json:"secrets,omitempty"`
	// Framework is required for harness "crewai" and "langgraph", refused for
	// any other: the repository that holds the agent's code.
	Framework *SandboxAgentFramework `json:"framework,omitempty"`
	// Inputs is for harness "crewai" only: how a turn maps onto the Crew's
	// kickoff inputs.
	Inputs *SandboxAgentInputs `json:"inputs,omitempty"`
	// RuntimeConfig is for harness "codex-agentapi" only: the OpenAI Agents API
	// create-session body, passed on unchanged.
	RuntimeConfig map[string]any `json:"runtime_config,omitempty"`
	// OpenAISessionID is for harness "codex-agentapi" only: the id (sess_...)
	// of the OpenAI Agents API session created for this sandbox.
	OpenAISessionID string `json:"openai_session_id,omitempty"`
	// SystemPrompt is standing instructions given to the agent at session start.
	SystemPrompt string `json:"system_prompt,omitempty"`
	// Skills are inline skills installed into the agent's workspace at boot.
	Skills []SandboxAgentSkill `json:"skills,omitempty"`
	// Tools are MCP servers and DigitalOcean tool catalogs for the agent.
	Tools []SandboxAgentTool `json:"tools,omitempty"`
}

// SandboxAgentPermissions is the agent's tool-permission policy.
type SandboxAgentPermissions struct {
	// Default is what the agent does for a tool no rule matches: "allow", "ask"
	// or "deny".
	Default string `json:"default,omitempty"`
	// Rules are rules for specific tools. The first rule that matches applies.
	Rules []SandboxAgentPermissionRule `json:"rules,omitempty"`
}

// SandboxAgentPermissionRule is one rule of the tool-permission policy.
type SandboxAgentPermissionRule struct {
	// Tool is the tool, for example "bash" or "file.read".
	Tool string `json:"tool"`
	// Match maps an argument name to a glob of its value.
	Match map[string]string `json:"match,omitempty"`
	// Action is "allow", "ask" or "deny".
	Action string `json:"action"`
	// Enforcement is "strict" or "best-effort". Empty means strict.
	Enforcement string `json:"enforcement,omitempty"`
}

// SandboxAgentSecret is one credential of the agent. Set exactly one of Value
// or OAuth.
type SandboxAgentSecret struct {
	// Value is the credential itself.
	Value string `json:"value,omitempty"`
	// OAuth fills the credential from your team's connection to an OAuth provider.
	OAuth *SandboxAgentOAuth `json:"oauth,omitempty"`
	// URL is with Value only: the agent gets a placeholder, and the sandbox's
	// egress proxy sends the real credential only on requests to this https://
	// URL (its host, and its path as a prefix).
	URL string `json:"url,omitempty"`
	// Scheme is with URL only: "bearer" (the default) or "raw".
	Scheme string `json:"scheme,omitempty"`
}

// SandboxAgentOAuth is the OAuth connection a credential comes from.
type SandboxAgentOAuth struct {
	// Provider is the provider, for example "github". Your team must have
	// connected it.
	Provider string `json:"provider"`
	// Actor is the label of a specific connection of that provider. Empty uses
	// your team's default connection.
	Actor string `json:"actor,omitempty"`
}

// SandboxAgentFramework is the repository a "crewai" or "langgraph" agent runs.
type SandboxAgentFramework struct {
	// Repo is the full https://github.com/ clone URL.
	Repo string `json:"repo"`
	// RepoSHA is the exact 40-character commit to check out.
	RepoSHA string `json:"repo_sha"`
	// Subdir is the repository directory that holds the agent.
	Subdir string `json:"subdir,omitempty"`
	// Object is for "crewai" only: the module:attr naming the Crew, when the
	// checkout has no crewai.json.
	Object string `json:"object,omitempty"`
}

// SandboxAgentInputs is the kickoff inputs of a "crewai" agent.
type SandboxAgentInputs struct {
	// PromptKey is the input a turn's text fills. Required with Schema.
	PromptKey string `json:"prompt_key,omitempty"`
	// Defaults are inputs merged under every turn.
	Defaults map[string]any `json:"defaults,omitempty"`
	// Schema declares the inputs the Crew reads, by name.
	Schema map[string]SandboxAgentInputField `json:"schema,omitempty"`
}

// SandboxAgentInputField is one kickoff input declaration of a "crewai" agent.
type SandboxAgentInputField struct {
	// Type is "string", "integer", "number" or "boolean".
	Type string `json:"type"`
	// Required refuses a turn that leaves the input unset.
	Required bool `json:"required,omitempty"`
}

// SandboxAgentSkill is an inline skill installed for the agent.
type SandboxAgentSkill struct {
	// Name is lowercase letters, digits and hyphens.
	Name string `json:"name"`
	// Description says when the agent should use the skill.
	Description string `json:"description"`
	// Instructions is the full markdown instructions of the skill.
	Instructions string `json:"instructions"`
	// License is an optional SPDX identifier.
	License string `json:"license,omitempty"`
	// Metadata is optional key-value metadata.
	Metadata map[string]string `json:"metadata,omitempty"`
	// AllowedTools is an optional list of tool names the skill may invoke.
	AllowedTools []string `json:"allowed_tools,omitempty"`
}

// SandboxAgentTool is either a DigitalOcean catalog ref (URL empty, for example
// Name "do.actions") or an inline MCP server (URL set).
type SandboxAgentTool struct {
	// Name is the name of an inline MCP server, or a catalog ref.
	Name string `json:"name"`
	// URL is the HTTPS URL of an inline MCP server. Empty for a catalog ref.
	URL string `json:"url,omitempty"`
	// Tools are tool names or toolbelt refs to expose. Empty exposes all.
	Tools []string `json:"tools,omitempty"`
	// PreloadTools is for catalog refs only: tool names to preload.
	PreloadTools []string `json:"preload_tools,omitempty"`
	// Auth is for inline MCP servers only: the header sent to URL.
	Auth *SandboxAgentToolAuth `json:"auth,omitempty"`
}

// SandboxAgentToolAuth is the authentication header for an inline MCP server.
type SandboxAgentToolAuth struct {
	// Header is the HTTP header name, for example "Authorization".
	Header string `json:"header"`
	// Secret is the name of a secret declared in SandboxAgent.Secrets or
	// SandboxCreateRequest.EnvVars.
	Secret string `json:"secret"`
}

// SandboxAgentEventsOptions configures StreamAgentEvents.
type SandboxAgentEventsOptions struct {
	// ReplayOnly writes the stored transcript and closes the stream instead of
	// going live.
	ReplayOnly bool
	// ReplayFrom is the resume cursor: the id of the last event the caller
	// already has. With ReplayOnly it is sent as the replay_from query
	// parameter; on a live stream it is sent as Last-Event-ID.
	ReplayFrom string
	// DeviceID identifies one client install on the stream (device_id).
	DeviceID string
}

// SandboxAgentCancelRequest is the body of CancelAgentRun.
type SandboxAgentCancelRequest struct {
	// RunID names the turn to cancel. Empty cancels whichever turn is in flight.
	RunID string `json:"run_id,omitempty"`
}

// SandboxAgentCancelOutcome is what the agent did with a cancel.
type SandboxAgentCancelOutcome string

const (
	// SandboxAgentCancelAcked means the agent accepted the interrupt.
	SandboxAgentCancelAcked SandboxAgentCancelOutcome = "acked"
	// SandboxAgentCancelNoTurn means nothing addressable was running.
	SandboxAgentCancelNoTurn SandboxAgentCancelOutcome = "no_turn"
	// SandboxAgentCancelUnsupported means this agent cannot be interrupted.
	SandboxAgentCancelUnsupported SandboxAgentCancelOutcome = "unsupported"
)

// SandboxAgentCancelResponse is the reply of CancelAgentRun.
type SandboxAgentCancelResponse struct {
	Outcome SandboxAgentCancelOutcome `json:"outcome"`
	// RunID is the turn the cancel was aimed at. Empty when an unnamed cancel
	// found no turn.
	RunID string `json:"run_id,omitempty"`
}

// StartAgentRun sends a prompt to the agent of a sandbox created with an agent
// and returns the ID of the run it starts. Watch the run on StreamAgentEvents.
// A sandbox without an agent answers 404 "session not found". No idempotency
// key is sent: a retry sends the prompt again.
func (s *SandboxesServiceOp) StartAgentRun(ctx context.Context, sandboxID string, input *HostedAgentSendInputRequest) (*HostedAgentSendInputResponse, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if input == nil || input.Text == "" {
		return nil, nil, errors.New("sandboxes: text is required")
	}
	req, err := s.client.NewRequest(ctx, http.MethodPost, fmt.Sprintf(sandboxAgentRunsPath, sandboxID), input)
	if err != nil {
		return nil, nil, err
	}
	root := new(HostedAgentSendInputResponse)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root, resp, nil
}

// StreamAgentEvents opens the agent's SSE event stream. Callers MUST Close the
// stream. Delivery is at-least-once, so the stream drops an event whose
// event_id it already returned; order and compare events by EventID (a ULID),
// never by Seq. Keepalive comments are ignored.
//
// With ReplayOnly the server writes a bounded transcript and closes the stream.
// Otherwise the stream is live and ReplayFrom is sent as Last-Event-ID.
func (s *SandboxesServiceOp) StreamAgentEvents(ctx context.Context, sandboxID string, opt *SandboxAgentEventsOptions) (*HostedAgentSessionStream, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if opt == nil {
		opt = &SandboxAgentEventsOptions{}
	}
	path := fmt.Sprintf(sandboxAgentEventsPath, sandboxID)
	q := url.Values{}
	if opt.ReplayOnly {
		q.Set("replay_only", "true")
		if opt.ReplayFrom != "" {
			q.Set("replay_from", opt.ReplayFrom)
		}
	}
	if opt.DeviceID != "" {
		q.Set("device_id", opt.DeviceID)
	}
	if encoded := q.Encode(); encoded != "" {
		path += "?" + encoded
	}
	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Cache-Control", "no-cache")
	req.Header.Set("Connection", "keep-alive")
	if !opt.ReplayOnly && opt.ReplayFrom != "" {
		req.Header.Set(sseLastEventIDHeader, opt.ReplayFrom)
	}
	resp, err := s.client.DoStream(ctx, req)
	if err != nil {
		return nil, resp, err
	}
	stream := &HostedAgentSessionStream{
		raw:   NewSSEReader(resp.Body),
		body:  resp.Body,
		dedup: newEventIDSet(),
	}
	stream.raw.OnComment = stream.observeComment
	return stream, resp, nil
}

// ResolveAgentApproval records a decision on a pending approval request of the
// agent. The API answers 204, also for a request ID it does not know.
func (s *SandboxesServiceOp) ResolveAgentApproval(ctx context.Context, sandboxID, requestID string, body *HostedAgentResolveHITLRequest) (*Response, error) {
	if sandboxID == "" {
		return nil, errors.New("sandboxes: sandbox id is required")
	}
	if requestID == "" {
		return nil, errors.New("sandboxes: request id is required")
	}
	if body == nil {
		return nil, errors.New("sandboxes: resolve request is required")
	}
	if body.Outcome == "" || body.Outcome == HostedAgentHITLOutcomeUnspecified {
		return nil, errors.New("sandboxes: outcome is required")
	}
	req, err := s.client.NewRequest(ctx, http.MethodPost, fmt.Sprintf(sandboxAgentApprovalsPath, sandboxID, url.PathEscape(requestID)), body)
	if err != nil {
		return nil, err
	}
	return s.client.Do(ctx, req, nil)
}

// CancelAgentRun stops the agent turn in flight. A nil cancel, or an empty
// RunID, cancels whichever turn is running. The Outcome says what the agent
// did with it.
func (s *SandboxesServiceOp) CancelAgentRun(ctx context.Context, sandboxID string, cancel *SandboxAgentCancelRequest) (*SandboxAgentCancelResponse, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if cancel == nil {
		cancel = &SandboxAgentCancelRequest{}
	}
	req, err := s.client.NewRequest(ctx, http.MethodPost, fmt.Sprintf(sandboxAgentCancelPath, sandboxID), cancel)
	if err != nil {
		return nil, nil, err
	}
	root := new(SandboxAgentCancelResponse)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root, resp, nil
}

// maxSeenEventIDs bounds the event ids a stream remembers for de-duplication.
const maxSeenEventIDs = 8192

// eventIDSet remembers the last maxSeenEventIDs event ids.
type eventIDSet struct {
	seen map[string]struct{}
	ring []string
	next int
}

func newEventIDSet() *eventIDSet {
	return &eventIDSet{seen: map[string]struct{}{}}
}

// add records id and reports whether it is new.
func (s *eventIDSet) add(id string) bool {
	if _, dup := s.seen[id]; dup {
		return false
	}
	if len(s.ring) < maxSeenEventIDs {
		s.ring = append(s.ring, id)
	} else {
		delete(s.seen, s.ring[s.next])
		s.ring[s.next] = id
		s.next = (s.next + 1) % maxSeenEventIDs
	}
	s.seen[id] = struct{}{}
	return true
}

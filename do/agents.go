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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/digitalocean/godo"
)

// HostedAgentSession wraps godo.HostedAgentSession.
type HostedAgentSession struct {
	*godo.HostedAgentSession
}

// HostedAgentsService is the doctl-facing wrapper around godo.HostedAgentsService.
// It folds (response, err) into err and uses context.TODO() so command runners
// stay terse, matching the pattern used by every other do/* service.
type HostedAgentsService interface {
	// CreateSessionFromManifest POSTs the manifest bytes verbatim with
	// Content-Type: application/x-yaml. Server owns schema validation.
	// For OpenAI sandbox-provider sessions (adapter codex-agentapi), pass
	// OpenAISessionID in opt so harness-api persists openai_session_id
	// (?openai_session_id=). opt may be nil.
	CreateSessionFromManifest(manifest []byte, opt *godo.HostedAgentManifestCreateOptions) (*HostedAgentSession, error)
	// CreateSessionFromManifestWithManagedKey is CreateSessionFromManifest
	// with ?manage_model_access_key=true: harness-api mints a DigitalOcean
	// Inference key for the new session and delivers it to the guest as
	// HARNESS_INFERENCE_API_KEY. A manifest that already supplies that secret
	// keeps its own key; the server skips the mint. Only the agents.yaml form
	// takes the parameter, which is why it is not on CreateSessionFromConfig.
	// godo (through v1.229.0) has no field for it, so the request is built
	// here; fold it into opt once it does.
	CreateSessionFromManifestWithManagedKey(manifest []byte, opt *godo.HostedAgentManifestCreateOptions) (*HostedAgentSession, error)
	// ValidatePolicy asks the server how it would resolve the manifest's
	// tool-permission policy, without creating a session. It takes a context
	// because the client retries, so a caller must bound it.
	ValidatePolicy(ctx context.Context, manifest []byte) (*godo.HostedAgentPolicyValidationResult, error)
	ListSessions(*godo.HostedAgentSessionListOptions) ([]HostedAgentSession, string, error)
	GetSession(sessionID string) (*HostedAgentSession, error)
	// GetSessionIngress reads the session's public ingress URL
	// (GET /v2/agents/sessions/{id}/ingress): the hostname the platform
	// publishes for the sandbox's ingress port, gated by the team's token.
	// Not in godo yet, so decoded here.
	GetSessionIngress(sessionID string) (*HostedAgentSessionIngress, error)
	// UpdateSession patches session-scoped settings (never the agent manifest
	// or config) and returns the updated session.
	UpdateSession(sessionID string, update *godo.HostedAgentSessionUpdateRequest) (*HostedAgentSession, error)
	// UpdateSessionConfig patches the live config (tools, env, secrets,
	// permissions, skills) of a session from a partial manifest. The result carries the outcome
	// (ACCEPTED or UNCHANGED); on ACCEPTED the caller polls GetSession.
	UpdateSessionConfig(sessionID string, update *godo.HostedAgentSessionConfigUpdateRequest) (*godo.HostedAgentSessionConfigUpdateResponse, error)
	DestroySession(sessionID string) error
	PauseSession(sessionID string) error
	ResumeSession(sessionID string) error
	SendInput(sessionID string, input *godo.HostedAgentSendInputRequest) (*godo.HostedAgentSendInputResponse, error)
	// CancelTurn stops the in-flight turn named by runID (the run_id SendInput
	// returned) without ending the session; an empty runID stops whichever
	// turn is in flight, and the result names it. The outcome is an answer,
	// not an error: NoTurn means that turn had already finished (or nothing
	// was running), Unsupported that the session's agent has no turn-level
	// interrupt.
	CancelTurn(sessionID, runID string) (HostedAgentCancelTurnResult, error)
	// SteerTurn adds text to the in-flight turn named by runID without
	// stopping it. runID is required: a steer is typed against one turn. The
	// outcome is an answer, not an error: NoTurn means that turn is no longer
	// running (nothing was sent), Unsupported that the session's agent cannot
	// take a message mid-turn (nothing was sent). Where a steered message
	// landed follows on the event stream as run.steered.
	SteerTurn(sessionID, runID, text string) (HostedAgentSteerTurnResult, error)
	// ExecInSandbox runs one command inside the session's sandbox and returns
	// the buffered result. It takes its own context rather
	// than the package-wide context.TODO(): the call blocks for as long as the
	// guest command runs, so the caller needs to be able to give up. A non-zero
	// ExitCode is a successful call — only transport failure is an error.
	ExecInSandbox(ctx context.Context, sessionID string, body *godo.HostedAgentSandboxExecRequest) (*godo.HostedAgentSandboxExecResponse, error)
	// StreamExecInSandbox runs the same guest command as ExecInSandbox but
	// delivers stdout/stderr as they arrive (SSE). emit is called for each
	// frame; a terminal exit frame carries ExitCode. Against a server that
	// does not yet speak SSE, the call falls back to the buffered JSON body
	// and synthesizes the same frames so callers stay compatible.
	StreamExecInSandbox(ctx context.Context, sessionID string, body *godo.HostedAgentSandboxExecRequest, emit func(SandboxExecEvent) error) error
	// ListSandboxSizes returns the customer-selectable sandbox size catalog.
	// Every slug is accepted by CreateSession as spec.sandbox.sizeSlug. Ordered
	// smallest-to-largest; no pagination.
	ListSandboxSizes() ([]godo.HostedAgentSandboxSize, error)
	// ListRegions returns the regions this team may create sessions and
	// environments in. The default region is always listed and marked
	// IsDefault; every other open region appears only when the team holds its
	// grant, so the catalog matches what a create admits. Sorted by slug; no
	// pagination. The catalog is team-scoped, so one call enumerates the
	// regions whichever regional host --region selects.
	ListRegions() ([]godo.HostedAgentRegion, error)
	ResolveHITL(sessionID, requestID string, body *godo.HostedAgentResolveHITLRequest) error
	// StartProviderAuth begins (or resumes) the team-scoped connect flow for an
	// external provider (e.g. "github"). The team is taken from the
	// authenticated principal server-side; there is no request body.
	StartProviderAuth(provider string) (*godo.HostedAgentProviderAuthStart, error)
	// PollProviderAuth checks whether a pending connect link has been authorized.
	// pollURL is the poll_url returned by StartProviderAuth.
	PollProviderAuth(provider, pollURL string) (*godo.HostedAgentProviderAuthPoll, error)
	// ListConnections lists the team's external-provider connections. The whole
	// response is returned so callers can render pagination (page/per_page/total).
	ListConnections(provider string, opt *godo.HostedAgentConnectionListOptions) (*godo.HostedAgentConnectionsListResponse, error)
	// CreateConnection creates a connection binding an actor to the provider. A
	// pending connection comes back with an Authorization to complete. The API
	// answers 409 when a non-revoked connection already exists for the actor;
	// ReconnectConnection resumes that one.
	CreateConnection(provider string, body *godo.HostedAgentConnectionCreateRequest) (*godo.HostedAgentConnectionEnvelope, error)
	// GetConnection reads one connection by id, used to poll a pending authorization.
	GetConnection(provider, id string) (*godo.HostedAgentConnectionEnvelope, error)
	// DeleteConnection revokes one connection by id and returns its final state.
	DeleteConnection(provider, id string) (*godo.HostedAgentConnectionEnvelope, error)
	// ReconnectConnection resumes a pending connection's authorization, or
	// restarts an expired or revoked one, keeping its actor and scopes. A
	// connection that needs authorizing comes back with an Authorization.
	ReconnectConnection(provider, id string) (*godo.HostedAgentConnectionEnvelope, error)
	StreamSession(ctx context.Context, sessionID string, opt *godo.HostedAgentSessionStreamOptions) (*godo.HostedAgentSessionStream, error)
	// Workspace file transfer APIs (/workspace/transfers). Used for all upload/download sizes.
	CreateWorkspaceTransfer(sessionID string, create *godo.HostedAgentWorkspaceTransferCreateRequest) (*godo.HostedAgentWorkspaceTransfer, error)
	CreateWorkspaceTransferPartUploadURLs(sessionID, transferID string, input *godo.HostedAgentWorkspaceTransferPartUploadURLsRequest) (*godo.HostedAgentWorkspaceTransferPartUploadURLs, error)
	CommitWorkspaceTransfer(sessionID, transferID string, input *godo.HostedAgentWorkspaceTransferCommitRequest) (*godo.HostedAgentWorkspaceTransfer, error)
	GetWorkspaceTransfer(sessionID, transferID string) (*godo.HostedAgentWorkspaceTransfer, error)
	CancelWorkspaceTransfer(sessionID, transferID string, input *godo.HostedAgentWorkspaceTransferCancelRequest) (*godo.HostedAgentWorkspaceTransferCancelResponse, error)

	// Checkpoint / fork / rollback.
	CreateCheckpoint(sessionID string, create *godo.HostedAgentCheckpointCreateRequest) (*godo.HostedAgentCheckpoint, error)
	ListCheckpoints(sessionID string, opt *godo.HostedAgentCheckpointListOptions) ([]godo.HostedAgentCheckpoint, string, error)
	GetCheckpoint(sessionID, checkpointID string) (*godo.HostedAgentCheckpoint, error)
	DeleteCheckpoint(sessionID, checkpointID string) (*godo.HostedAgentCheckpointDeleteResponse, error)
	ForkSession(sessionID string, fork *godo.HostedAgentForkSessionRequest) ([]HostedAgentSession, error)
	RollbackToCheckpoint(sessionID, checkpointID string) (*HostedAgentSession, error)

	// Persistent workspaces (/v2/harness-runtime/workspaces): saved files that outlive
	// sessions and attach to one session at a time. Not the session
	// /workspace transfer APIs above.
	CreateWorkspace(create *godo.HostedAgentWorkspaceCreateRequest) (*godo.HostedAgentWorkspace, error)
	ListWorkspaces(opt *godo.HostedAgentWorkspaceListOptions) ([]godo.HostedAgentWorkspace, string, error)
	GetWorkspace(workspaceID string) (*godo.HostedAgentWorkspace, error)
	DeleteWorkspace(workspaceID string) error

	// Agent Configs: immutable, team-scoped agent manifests plus config-backed
	// session creation.
	CreateSessionFromConfig(create *godo.HostedAgentSessionFromConfigRequest) (*HostedAgentSession, error)
	ListAgentConfigs(opt *godo.HostedAgentConfigListOptions) ([]godo.HostedAgentConfigSummary, string, error)
	GetAgentConfig(configID string) (*godo.HostedAgentConfig, error)
	// CreateAgentConfig creates an Environment from name + manifest_yaml.
	// When manageModelAccessKey is true, the request also sends
	// manage_model_access_key=true so harness-api can mint
	// HARNESS_INFERENCE_API_KEY for the config. godo has no field for that
	// yet, so true takes a hand-built body (same pattern as
	// CreateSessionFromManifestWithManagedKey).
	CreateAgentConfig(create *godo.HostedAgentConfigCreateRequest, manageModelAccessKey bool) (*godo.HostedAgentConfig, error)
	DeleteAgentConfig(configID string) error
	ListAgentConfigSessions(configID string, opt *godo.HostedAgentSessionListOptions) ([]HostedAgentSession, string, error)

	// Team custom sandbox templates (/v2/agents/templates).
	ListTemplates(opt *godo.HostedAgentTemplateListOptions) ([]godo.HostedAgentTemplate, string, error)
	CreateTemplate(create *godo.HostedAgentTemplateCreateRequest) (*godo.HostedAgentTemplate, error)
	GetTemplate(templateID string) (*godo.HostedAgentTemplate, error)
	UpdateTemplate(templateID string, update *godo.HostedAgentTemplateUpdateRequest) (*godo.HostedAgentTemplate, error)
	DeleteTemplate(templateID string) (*godo.HostedAgentTemplateDeleteResponse, error)
	ListTemplateBuilds(templateID string, opt *godo.HostedAgentTemplateBuildListOptions) ([]godo.HostedAgentTemplateBuild, string, error)
	GetTemplateBuild(templateID, buildID string) (*godo.HostedAgentTemplateBuild, error)
}

type hostedAgentsService struct {
	client *godo.Client
}

var _ HostedAgentsService = &hostedAgentsService{}

// NewHostedAgentsService builds a HostedAgentsService bound to the given godo client.
func NewHostedAgentsService(client *godo.Client) HostedAgentsService {
	return &hostedAgentsService{client: client}
}

func (s *hostedAgentsService) CreateSessionFromManifest(manifest []byte, opt *godo.HostedAgentManifestCreateOptions) (*HostedAgentSession, error) {
	sess, _, err := s.client.HostedAgents.CreateSessionFromManifest(context.TODO(), manifest, opt)
	if err != nil {
		return nil, err
	}
	return &HostedAgentSession{HostedAgentSession: sess}, nil
}

func (s *hostedAgentsService) ValidatePolicy(ctx context.Context, manifest []byte) (*godo.HostedAgentPolicyValidationResult, error) {
	res, _, err := s.client.HostedAgents.ValidatePolicy(ctx, manifest)
	return res, err
}

// manageModelAccessKeyParam is harness-api's opt-in to mint the session's
// DigitalOcean Inference key. See CreateSessionFromManifestWithManagedKey.
const manageModelAccessKeyParam = "manage_model_access_key"

func (s *hostedAgentsService) CreateSessionFromManifestWithManagedKey(manifest []byte, opt *godo.HostedAgentManifestCreateOptions) (*HostedAgentSession, error) {
	if len(bytes.TrimSpace(manifest)) == 0 {
		return nil, errors.New("hosted agents: manifest is required")
	}
	// The same query godo would have sent for opt, plus the one parameter it
	// has no field for.
	q := url.Values{}
	if opt != nil {
		if opt.OpenAISessionID != "" {
			q.Set("openai_session_id", opt.OpenAISessionID)
		}
		if opt.ResumeOnTopoff {
			q.Set("resume_on_topoff", "true")
		}
	}
	q.Set(manageModelAccessKeyParam, "true")
	u, err := s.client.BaseURL.Parse("v2/agents/sessions?" + q.Encode())
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(context.TODO(), http.MethodPost, u.String(), bytes.NewReader(manifest))
	if err != nil {
		return nil, err
	}
	// What godo's own manifest create sends: the YAML media type the server
	// keys the agents.yaml form on, and JSON back.
	req.Header.Set("Content-Type", "application/x-yaml")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", s.client.UserAgent)
	var root struct {
		Session *godo.HostedAgentSession `json:"session"`
	}
	if _, err := s.client.Do(context.TODO(), req, &root); err != nil {
		return nil, err
	}
	if root.Session == nil {
		return nil, errors.New("hosted agents: create session returned no session")
	}
	return &HostedAgentSession{HostedAgentSession: root.Session}, nil
}

func (s *hostedAgentsService) ListSessions(opt *godo.HostedAgentSessionListOptions) ([]HostedAgentSession, string, error) {
	resp, _, err := s.client.HostedAgents.ListSessions(context.TODO(), opt)
	if err != nil {
		return nil, "", err
	}
	out := make([]HostedAgentSession, len(resp.Sessions))
	for i := range resp.Sessions {
		sess := resp.Sessions[i]
		out[i] = HostedAgentSession{HostedAgentSession: &sess}
	}
	return out, resp.NextPageToken, nil
}

func (s *hostedAgentsService) GetSession(sessionID string) (*HostedAgentSession, error) {
	sess, _, err := s.client.HostedAgents.GetSession(context.TODO(), sessionID)
	if err != nil {
		return nil, err
	}
	return &HostedAgentSession{HostedAgentSession: sess}, nil
}

// HostedAgentSessionIngress is the `ingress_url` object harness-api returns
// for a session: one public hostname for the sandbox's published port
// (8000 for the openhands template, where Agent Canvas is served).
type HostedAgentSessionIngress struct {
	IngressURLID string `json:"ingress_url_id"`
	SessionID    string `json:"session_id"`
	Port         int    `json:"port"`
	URL          string `json:"url"`
	// State is INGRESS_URL_STATE_READY once the hostname answers.
	State     string `json:"state"`
	CreatedAt string `json:"created_at"`
}

// IngressReady is the state in which the public URL accepts requests.
const IngressReady = "INGRESS_URL_STATE_READY"

// sessionIngressPath is the harness-api route for a session's public URL.
const sessionIngressPath = "/v2/agents/sessions/%s/ingress"

func (s *hostedAgentsService) GetSessionIngress(sessionID string) (*HostedAgentSessionIngress, error) {
	if sessionID == "" {
		return nil, errors.New("hosted agents: session id is required")
	}
	ctx := context.TODO()
	req, err := s.client.NewRequest(ctx, http.MethodGet, fmt.Sprintf(sessionIngressPath, url.PathEscape(sessionID)), nil)
	if err != nil {
		return nil, err
	}
	var out struct {
		IngressURL *HostedAgentSessionIngress `json:"ingress_url"`
	}
	if _, err := s.client.Do(ctx, req, &out); err != nil {
		return nil, err
	}
	if out.IngressURL == nil {
		return nil, errors.New("hosted agents: ingress response carried no ingress_url")
	}
	return out.IngressURL, nil
}

func (s *hostedAgentsService) UpdateSession(sessionID string, update *godo.HostedAgentSessionUpdateRequest) (*HostedAgentSession, error) {
	sess, _, err := s.client.HostedAgents.UpdateSession(context.TODO(), sessionID, update)
	if err != nil {
		return nil, err
	}
	return &HostedAgentSession{HostedAgentSession: sess}, nil
}

func (s *hostedAgentsService) UpdateSessionConfig(sessionID string, update *godo.HostedAgentSessionConfigUpdateRequest) (*godo.HostedAgentSessionConfigUpdateResponse, error) {
	res, _, err := s.client.HostedAgents.UpdateSessionConfig(context.TODO(), sessionID, update)
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (s *hostedAgentsService) DestroySession(sessionID string) error {
	_, err := s.client.HostedAgents.DestroySession(context.TODO(), sessionID)
	return err
}

func (s *hostedAgentsService) PauseSession(sessionID string) error {
	_, err := s.client.HostedAgents.PauseSession(context.TODO(), sessionID)
	return err
}

func (s *hostedAgentsService) ResumeSession(sessionID string) error {
	_, err := s.client.HostedAgents.ResumeSession(context.TODO(), sessionID)
	return err
}

func (s *hostedAgentsService) SendInput(sessionID string, input *godo.HostedAgentSendInputRequest) (*godo.HostedAgentSendInputResponse, error) {
	resp, _, err := s.client.HostedAgents.SendInput(context.TODO(), sessionID, input)
	return resp, err
}

// HostedAgentCancelTurnOutcome is the answer to a CancelTurn.
type HostedAgentCancelTurnOutcome string

const (
	HostedAgentCancelTurnAcked       HostedAgentCancelTurnOutcome = "acked"
	HostedAgentCancelTurnNoTurn      HostedAgentCancelTurnOutcome = "no_turn"
	HostedAgentCancelTurnUnsupported HostedAgentCancelTurnOutcome = "unsupported"
)

// HostedAgentCancelTurnResult is what a CancelTurn came back as, and which
// turn it was aimed at: the runID passed in, or the turn the server found in
// flight when none was. RunID is empty when an unnamed cancel found nothing
// running.
type HostedAgentCancelTurnResult struct {
	Outcome HostedAgentCancelTurnOutcome `json:"outcome"`
	RunID   string                       `json:"run_id,omitempty"`
}

// CancelTurn goes through the godo client's generic request path because godo
// has no method for POST .../cancel yet; auth, retries and error decoding are
// the same as every typed call.
func (s *hostedAgentsService) CancelTurn(sessionID, runID string) (HostedAgentCancelTurnResult, error) {
	if sessionID == "" {
		return HostedAgentCancelTurnResult{}, errors.New("hosted agents: session id is required")
	}
	ctx := context.TODO()
	path := fmt.Sprintf("/v2/agents/sessions/%s/cancel", url.PathEscape(sessionID))
	reqBody := struct {
		RunID string `json:"run_id,omitempty"`
	}{RunID: runID}
	req, err := s.client.NewRequest(ctx, http.MethodPost, path, reqBody)
	if err != nil {
		return HostedAgentCancelTurnResult{}, err
	}
	var res HostedAgentCancelTurnResult
	if _, err := s.client.Do(ctx, req, &res); err != nil {
		return HostedAgentCancelTurnResult{}, err
	}
	if res.RunID == "" {
		// A server that predates the response field echoes nothing; a named
		// cancel still knows its own target.
		res.RunID = runID
	}
	return res, nil
}

// HostedAgentSteerTurnOutcome is the answer to a SteerTurn.
type HostedAgentSteerTurnOutcome string

const (
	HostedAgentSteerTurnSteered     HostedAgentSteerTurnOutcome = "steered"
	HostedAgentSteerTurnNoTurn      HostedAgentSteerTurnOutcome = "no_turn"
	HostedAgentSteerTurnUnsupported HostedAgentSteerTurnOutcome = "unsupported"
)

// HostedAgentSteerTurnResult is what a SteerTurn came back as, and the turn it
// was aimed at (always the runID passed in).
type HostedAgentSteerTurnResult struct {
	Outcome HostedAgentSteerTurnOutcome `json:"outcome"`
	RunID   string                      `json:"run_id,omitempty"`
}

// SteerTurn goes through the godo client's generic request path because godo
// has no method for POST .../steer yet, the same way CancelTurn started.
func (s *hostedAgentsService) SteerTurn(sessionID, runID, text string) (HostedAgentSteerTurnResult, error) {
	if sessionID == "" {
		return HostedAgentSteerTurnResult{}, errors.New("hosted agents: session id is required")
	}
	if runID == "" {
		return HostedAgentSteerTurnResult{}, errors.New("hosted agents: run id is required to steer a turn")
	}
	ctx := context.TODO()
	path := fmt.Sprintf("/v2/agents/sessions/%s/steer", url.PathEscape(sessionID))
	reqBody := struct {
		RunID string `json:"run_id"`
		Text  string `json:"text"`
	}{RunID: runID, Text: text}
	req, err := s.client.NewRequest(ctx, http.MethodPost, path, reqBody)
	if err != nil {
		return HostedAgentSteerTurnResult{}, err
	}
	var res HostedAgentSteerTurnResult
	if _, err := s.client.Do(ctx, req, &res); err != nil {
		return HostedAgentSteerTurnResult{}, err
	}
	if res.RunID == "" {
		res.RunID = runID
	}
	return res, nil
}

func (s *hostedAgentsService) ExecInSandbox(ctx context.Context, sessionID string, body *godo.HostedAgentSandboxExecRequest) (*godo.HostedAgentSandboxExecResponse, error) {
	resp, _, err := s.client.HostedAgents.ExecInSandbox(ctx, sessionID, body)
	return resp, err
}

func (s *hostedAgentsService) ListSandboxSizes() ([]godo.HostedAgentSandboxSize, error) {
	resp, _, err := s.client.HostedAgents.ListSandboxSizes(context.TODO())
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, nil
	}
	return resp.Sizes, nil
}

func (s *hostedAgentsService) ListRegions() ([]godo.HostedAgentRegion, error) {
	resp, _, err := s.client.HostedAgents.ListRegions(context.TODO())
	if err != nil {
		return nil, err
	}
	if resp == nil {
		return nil, nil
	}
	return resp.Regions, nil
}

func (s *hostedAgentsService) ResolveHITL(sessionID, requestID string, body *godo.HostedAgentResolveHITLRequest) error {
	_, err := s.client.HostedAgents.ResolveHITL(context.TODO(), sessionID, requestID, body)
	return err
}

func (s *hostedAgentsService) StartProviderAuth(provider string) (*godo.HostedAgentProviderAuthStart, error) {
	start, _, err := s.client.HostedAgents.StartProviderAuth(context.TODO(), provider)
	return start, err
}

func (s *hostedAgentsService) PollProviderAuth(provider, pollURL string) (*godo.HostedAgentProviderAuthPoll, error) {
	poll, _, err := s.client.HostedAgents.PollProviderAuth(context.TODO(), provider, pollURL)
	return poll, err
}

func (s *hostedAgentsService) ListConnections(provider string, opt *godo.HostedAgentConnectionListOptions) (*godo.HostedAgentConnectionsListResponse, error) {
	list, _, err := s.client.HostedAgents.ListConnections(context.TODO(), provider, opt)
	return list, err
}

func (s *hostedAgentsService) CreateConnection(provider string, body *godo.HostedAgentConnectionCreateRequest) (*godo.HostedAgentConnectionEnvelope, error) {
	env, _, err := s.client.HostedAgents.CreateConnection(context.TODO(), provider, body)
	return env, err
}

func (s *hostedAgentsService) GetConnection(provider, id string) (*godo.HostedAgentConnectionEnvelope, error) {
	env, _, err := s.client.HostedAgents.GetConnection(context.TODO(), provider, id)
	return env, err
}

func (s *hostedAgentsService) DeleteConnection(provider, id string) (*godo.HostedAgentConnectionEnvelope, error) {
	env, _, err := s.client.HostedAgents.DeleteConnection(context.TODO(), provider, id)
	return env, err
}

func (s *hostedAgentsService) ReconnectConnection(provider, id string) (*godo.HostedAgentConnectionEnvelope, error) {
	env, _, err := s.client.HostedAgents.ReconnectConnection(context.TODO(), provider, id)
	return env, err
}

// StreamSession opens the SSE stream and returns the typed godo iterator. The
// caller MUST Close the returned stream. ctx is passed straight through so
// cancellation terminates the stream.
func (s *hostedAgentsService) StreamSession(ctx context.Context, sessionID string, opt *godo.HostedAgentSessionStreamOptions) (*godo.HostedAgentSessionStream, error) {
	stream, _, err := s.client.HostedAgents.StreamSession(ctx, sessionID, opt)
	return stream, err
}

func (s *hostedAgentsService) CreateWorkspaceTransfer(sessionID string, create *godo.HostedAgentWorkspaceTransferCreateRequest) (*godo.HostedAgentWorkspaceTransfer, error) {
	xfer, _, err := s.client.HostedAgents.CreateWorkspaceTransfer(context.TODO(), sessionID, create)
	return xfer, err
}

func (s *hostedAgentsService) CreateWorkspaceTransferPartUploadURLs(sessionID, transferID string, input *godo.HostedAgentWorkspaceTransferPartUploadURLsRequest) (*godo.HostedAgentWorkspaceTransferPartUploadURLs, error) {
	part, _, err := s.client.HostedAgents.CreateWorkspaceTransferPartUploadURLs(context.TODO(), sessionID, transferID, input)
	return part, err
}

func (s *hostedAgentsService) CommitWorkspaceTransfer(sessionID, transferID string, input *godo.HostedAgentWorkspaceTransferCommitRequest) (*godo.HostedAgentWorkspaceTransfer, error) {
	xfer, _, err := s.client.HostedAgents.CommitWorkspaceTransfer(context.TODO(), sessionID, transferID, input)
	return xfer, err
}

func (s *hostedAgentsService) GetWorkspaceTransfer(sessionID, transferID string) (*godo.HostedAgentWorkspaceTransfer, error) {
	xfer, _, err := s.client.HostedAgents.GetWorkspaceTransfer(context.TODO(), sessionID, transferID)
	return xfer, err
}

func (s *hostedAgentsService) CancelWorkspaceTransfer(sessionID, transferID string, input *godo.HostedAgentWorkspaceTransferCancelRequest) (*godo.HostedAgentWorkspaceTransferCancelResponse, error) {
	resp, _, err := s.client.HostedAgents.CancelWorkspaceTransfer(context.TODO(), sessionID, transferID, input)
	return resp, err
}

func (s *hostedAgentsService) CreateCheckpoint(sessionID string, create *godo.HostedAgentCheckpointCreateRequest) (*godo.HostedAgentCheckpoint, error) {
	cp, _, err := s.client.HostedAgents.CreateCheckpoint(context.TODO(), sessionID, create)
	return cp, err
}

func (s *hostedAgentsService) ListCheckpoints(sessionID string, opt *godo.HostedAgentCheckpointListOptions) ([]godo.HostedAgentCheckpoint, string, error) {
	resp, _, err := s.client.HostedAgents.ListCheckpoints(context.TODO(), sessionID, opt)
	if err != nil {
		return nil, "", err
	}
	return resp.Checkpoints, resp.NextPageToken, nil
}

func (s *hostedAgentsService) GetCheckpoint(sessionID, checkpointID string) (*godo.HostedAgentCheckpoint, error) {
	cp, _, err := s.client.HostedAgents.GetCheckpoint(context.TODO(), sessionID, checkpointID)
	return cp, err
}

func (s *hostedAgentsService) DeleteCheckpoint(sessionID, checkpointID string) (*godo.HostedAgentCheckpointDeleteResponse, error) {
	resp, _, err := s.client.HostedAgents.DeleteCheckpoint(context.TODO(), sessionID, checkpointID)
	return resp, err
}

func (s *hostedAgentsService) ForkSession(sessionID string, fork *godo.HostedAgentForkSessionRequest) ([]HostedAgentSession, error) {
	resp, _, err := s.client.HostedAgents.ForkSession(context.TODO(), sessionID, fork)
	if err != nil {
		return nil, err
	}
	out := make([]HostedAgentSession, len(resp.Sessions))
	for i := range resp.Sessions {
		sess := resp.Sessions[i]
		out[i] = HostedAgentSession{HostedAgentSession: &sess}
	}
	return out, nil
}

func (s *hostedAgentsService) RollbackToCheckpoint(sessionID, checkpointID string) (*HostedAgentSession, error) {
	sess, _, err := s.client.HostedAgents.RollbackToCheckpoint(context.TODO(), sessionID, checkpointID)
	if err != nil {
		return nil, err
	}
	return &HostedAgentSession{HostedAgentSession: sess}, nil
}

func (s *hostedAgentsService) CreateWorkspace(create *godo.HostedAgentWorkspaceCreateRequest) (*godo.HostedAgentWorkspace, error) {
	ws, _, err := s.client.HostedAgents.CreateWorkspace(context.TODO(), create)
	return ws, err
}

func (s *hostedAgentsService) ListWorkspaces(opt *godo.HostedAgentWorkspaceListOptions) ([]godo.HostedAgentWorkspace, string, error) {
	resp, _, err := s.client.HostedAgents.ListWorkspaces(context.TODO(), opt)
	if err != nil {
		return nil, "", err
	}
	return resp.Workspaces, resp.NextPageToken, nil
}

func (s *hostedAgentsService) GetWorkspace(workspaceID string) (*godo.HostedAgentWorkspace, error) {
	ws, _, err := s.client.HostedAgents.GetWorkspace(context.TODO(), workspaceID)
	return ws, err
}

func (s *hostedAgentsService) DeleteWorkspace(workspaceID string) error {
	_, err := s.client.HostedAgents.DeleteWorkspace(context.TODO(), workspaceID)
	return err
}

func (s *hostedAgentsService) CreateSessionFromConfig(create *godo.HostedAgentSessionFromConfigRequest) (*HostedAgentSession, error) {
	sess, _, err := s.client.HostedAgents.CreateSessionFromConfig(context.TODO(), create)
	if err != nil {
		return nil, err
	}
	return &HostedAgentSession{HostedAgentSession: sess}, nil
}

func (s *hostedAgentsService) ListAgentConfigs(opt *godo.HostedAgentConfigListOptions) ([]godo.HostedAgentConfigSummary, string, error) {
	resp, _, err := s.client.HostedAgents.ListAgentConfigs(context.TODO(), opt)
	if err != nil {
		return nil, "", err
	}
	return resp.Configs, resp.NextPageToken, nil
}

func (s *hostedAgentsService) GetAgentConfig(configID string) (*godo.HostedAgentConfig, error) {
	cfg, _, err := s.client.HostedAgents.GetAgentConfig(context.TODO(), configID)
	return cfg, err
}

func (s *hostedAgentsService) CreateAgentConfig(create *godo.HostedAgentConfigCreateRequest, manageModelAccessKey bool) (*godo.HostedAgentConfig, error) {
	if create == nil {
		return nil, errors.New("hosted agents: create request is required")
	}
	if !manageModelAccessKey {
		cfg, _, err := s.client.HostedAgents.CreateAgentConfig(context.TODO(), create)
		return cfg, err
	}

	// godo's HostedAgentConfigCreateRequest has no manage_model_access_key
	// field yet; build the body that harness-api accepts.
	body, err := json.Marshal(struct {
		Name                 string `json:"name"`
		ManifestYAML         string `json:"manifest_yaml"`
		ManageModelAccessKey bool   `json:"manage_model_access_key"`
	}{
		Name:                 create.Name,
		ManifestYAML:         create.ManifestYAML,
		ManageModelAccessKey: true,
	})
	if err != nil {
		return nil, err
	}
	u, err := s.client.BaseURL.Parse("v2/harness-runtime/configs")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(context.TODO(), http.MethodPost, u.String(), bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", s.client.UserAgent)
	var root struct {
		Config *godo.HostedAgentConfig `json:"config"`
	}
	resp, err := s.client.Do(context.TODO(), req, &root)
	if err != nil {
		return nil, err
	}
	if root.Config == nil {
		return nil, errors.New("hosted agents: create config returned no config")
	}
	if resp != nil {
		root.Config.Location = resp.Header.Get("Location")
	}
	return root.Config, nil
}

func (s *hostedAgentsService) DeleteAgentConfig(configID string) error {
	_, err := s.client.HostedAgents.DeleteAgentConfig(context.TODO(), configID)
	return err
}

func (s *hostedAgentsService) ListAgentConfigSessions(configID string, opt *godo.HostedAgentSessionListOptions) ([]HostedAgentSession, string, error) {
	resp, _, err := s.client.HostedAgents.ListAgentConfigSessions(context.TODO(), configID, opt)
	if err != nil {
		return nil, "", err
	}
	out := make([]HostedAgentSession, len(resp.Sessions))
	for i := range resp.Sessions {
		sess := resp.Sessions[i]
		out[i] = HostedAgentSession{HostedAgentSession: &sess}
	}
	return out, resp.NextPageToken, nil
}

func (s *hostedAgentsService) ListTemplates(opt *godo.HostedAgentTemplateListOptions) ([]godo.HostedAgentTemplate, string, error) {
	resp, _, err := s.client.HostedAgents.ListTemplates(context.TODO(), opt)
	if err != nil {
		return nil, "", err
	}
	return resp.Templates, resp.NextPageToken, nil
}

func (s *hostedAgentsService) CreateTemplate(create *godo.HostedAgentTemplateCreateRequest) (*godo.HostedAgentTemplate, error) {
	tpl, _, err := s.client.HostedAgents.CreateTemplate(context.TODO(), create)
	return tpl, err
}

func (s *hostedAgentsService) GetTemplate(templateID string) (*godo.HostedAgentTemplate, error) {
	tpl, _, err := s.client.HostedAgents.GetTemplate(context.TODO(), templateID)
	return tpl, err
}

func (s *hostedAgentsService) UpdateTemplate(templateID string, update *godo.HostedAgentTemplateUpdateRequest) (*godo.HostedAgentTemplate, error) {
	tpl, _, err := s.client.HostedAgents.UpdateTemplate(context.TODO(), templateID, update)
	return tpl, err
}

func (s *hostedAgentsService) DeleteTemplate(templateID string) (*godo.HostedAgentTemplateDeleteResponse, error) {
	resp, _, err := s.client.HostedAgents.DeleteTemplate(context.TODO(), templateID)
	return resp, err
}

func (s *hostedAgentsService) ListTemplateBuilds(templateID string, opt *godo.HostedAgentTemplateBuildListOptions) ([]godo.HostedAgentTemplateBuild, string, error) {
	resp, _, err := s.client.HostedAgents.ListTemplateBuilds(context.TODO(), templateID, opt)
	if err != nil {
		return nil, "", err
	}
	return resp.Builds, resp.NextPageToken, nil
}

func (s *hostedAgentsService) GetTemplateBuild(templateID, buildID string) (*godo.HostedAgentTemplateBuild, error) {
	build, _, err := s.client.HostedAgents.GetTemplateBuild(context.TODO(), templateID, buildID)
	return build, err
}

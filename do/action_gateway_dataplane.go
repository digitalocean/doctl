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
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/digitalocean/godo"
)

const (
	// DefaultActionGatewayDataPlaneURL is the public Action Gateway data-plane host.
	DefaultActionGatewayDataPlaneURL = "https://actions.do-ai.run"

	// DefaultActionGatewayMCPURL is the default MCP Streamable HTTP endpoint.
	DefaultActionGatewayMCPURL = DefaultActionGatewayDataPlaneURL + "/mcp"

	// EnvActionGatewayDataPlaneURL overrides DefaultActionGatewayDataPlaneURL when set.
	EnvActionGatewayDataPlaneURL = "DIGITALOCEAN_ACTION_GATEWAY_URL"

	headerActionGatewayEndpointID      = "X-Endpoint-Id"
	headerActionGatewaySessionID       = "X-Session-Id"
	headerActionGatewayActorID         = "X-Actor-Id"
	headerActionGatewayEndpointVersion = "X-Action-Gateway-Endpoint-Version"

	// maxActionGatewayDataPlaneResponseBytes bounds response body reads (matching godo).
	maxActionGatewayDataPlaneResponseBytes = 32 << 20
	maxActionGatewayErrorRawBodyLen        = 256
)

// ResolveActionGatewayDataPlaneURL resolves the data-plane base URL using the
// precedence: explicit override > DIGITALOCEAN_ACTION_GATEWAY_URL > default.
// HTTPS is required for non-loopback hosts so DigitalOcean Bearer tokens are
// never transmitted over plaintext HTTP.
func ResolveActionGatewayDataPlaneURL(override string) (string, error) {
	raw := strings.TrimSpace(override)
	if raw == "" {
		raw = strings.TrimSpace(os.Getenv(EnvActionGatewayDataPlaneURL))
	}
	if raw == "" {
		raw = DefaultActionGatewayDataPlaneURL
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("invalid Action Gateway data-plane URL %q: %w", raw, err)
	}
	if u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" {
		return "", fmt.Errorf("invalid Action Gateway data-plane URL %q: must be an origin URL without credentials, query, or fragment", raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		host := u.Hostname()
		if host != "localhost" && (net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback()) {
			return "", fmt.Errorf("invalid Action Gateway data-plane URL %q: non-loopback endpoints must use HTTPS", raw)
		}
	default:
		return "", fmt.Errorf("invalid Action Gateway data-plane URL %q: scheme must be https (or http for localhost/loopback)", raw)
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// ActionGatewayDataPlaneTarget selects which Action Gateway endpoint or session
// handles a data-plane call. Leaving EndpointID and SessionID empty targets the
// caller's default endpoint.
type ActionGatewayDataPlaneTarget struct {
	BaseURL    string
	EndpointID string
	VersionID  string
	SessionID  string
	ActorID    string
}

// Validate rejects mutually exclusive or malformed target options.
func (t ActionGatewayDataPlaneTarget) Validate() error {
	if strings.TrimSpace(t.EndpointID) != "" && strings.TrimSpace(t.SessionID) != "" {
		return errors.New("cannot specify both --endpoint-id and --session-id")
	}
	if strings.TrimSpace(t.VersionID) != "" && strings.TrimSpace(t.EndpointID) == "" {
		return errors.New("--version-id requires --endpoint-id")
	}
	return nil
}

// ActionGatewayDataPlaneHeaders captures endpoint routing headers returned by the gateway.
type ActionGatewayDataPlaneHeaders struct {
	EndpointID      string `json:"endpoint_id,omitempty"`
	EndpointVersion string `json:"endpoint_version,omitempty"`
}

// ActionGatewayErrorEnvelope mirrors the data-plane structured error object.
type ActionGatewayErrorEnvelope struct {
	Class        string `json:"class"`
	Message      string `json:"message"`
	Retriable    bool   `json:"retriable"`
	RecoveryHint string `json:"recovery_hint,omitempty"`
}

// ActionGatewayDataPlaneError represents a non-2xx HTTP response from the data plane.
type ActionGatewayDataPlaneError struct {
	StatusCode int
	Status     string
	CallID     string
	RequestID  string
	Envelope   *ActionGatewayErrorEnvelope
	RawBody    string
}

func (e *ActionGatewayDataPlaneError) Error() string {
	if e.Envelope != nil && strings.TrimSpace(e.Envelope.Message) != "" {
		var parts []string
		if e.Envelope.Class != "" {
			parts = append(parts, e.Envelope.Class)
		}
		parts = append(parts, e.Envelope.Message)
		msg := strings.Join(parts, ": ")
		if e.Envelope.RecoveryHint != "" {
			msg += fmt.Sprintf(" (recovery: %s)", e.Envelope.RecoveryHint)
		}
		if e.CallID != "" {
			msg += fmt.Sprintf(" [call_id=%s]", e.CallID)
		}
		return fmt.Sprintf("action gateway data plane (%d): %s", e.StatusCode, msg)
	}
	if body := strings.Join(strings.Fields(e.RawBody), " "); body != "" {
		if len(body) > maxActionGatewayErrorRawBodyLen {
			body = body[:maxActionGatewayErrorRawBodyLen-3] + "..."
		}
		return fmt.Sprintf("action gateway data plane (%d): %s", e.StatusCode, body)
	}
	return fmt.Sprintf("action gateway data plane returned HTTP %d", e.StatusCode)
}

// ActionGatewayCacheControls configures per-call caching on invoke requests.
type ActionGatewayCacheControls struct {
	Mode          string `json:"mode,omitempty"`
	MaxAgeSeconds *int   `json:"max_age_seconds,omitempty"`
}

// ActionGatewayCacheAdvertisement indicates session caching support on search hits.
type ActionGatewayCacheAdvertisement struct {
	MaxAgeSeconds int `json:"maxAgeSeconds"`
}

// ActionGatewayToolResult is the uniform result envelope for tool, search, and code calls.
type ActionGatewayToolResult struct {
	Status string                      `json:"status"`
	Output json.RawMessage             `json:"output,omitempty"`
	Error  *ActionGatewayErrorEnvelope `json:"error,omitempty"`
	CallID string                      `json:"call_id,omitempty"`
	Meta   map[string]any              `json:"_meta,omitempty"`
}

// MetaStatus returns _meta.status when present.
func (r *ActionGatewayToolResult) MetaStatus() string {
	if r == nil || r.Meta == nil {
		return ""
	}
	s, _ := r.Meta["status"].(string)
	return s
}

// ApprovalPrompt extracts approval metadata when _meta.status == "requires_approval".
type ActionGatewayApprovalPrompt struct {
	ApprovalID string
	ToolName   string
	ExpiresAt  string
	DecidePath string
}

// ApprovalPrompt returns parsed approval metadata if the tool result requires approval.
func (r *ActionGatewayToolResult) ApprovalPrompt() *ActionGatewayApprovalPrompt {
	if r == nil || r.MetaStatus() != "requires_approval" {
		return nil
	}
	p := &ActionGatewayApprovalPrompt{}
	p.ApprovalID, _ = r.Meta["approval_id"].(string)
	p.ToolName, _ = r.Meta["tool_name"].(string)
	p.ExpiresAt, _ = r.Meta["expires_at"].(string)
	if decide, ok := r.Meta["decide"].(map[string]any); ok {
		p.DecidePath, _ = decide["path"].(string)
	}
	return p
}

// ActionGatewayDataPlaneTool is one callable tool returned by GET /tools.
type ActionGatewayDataPlaneTool struct {
	Name           string                             `json:"name"`
	Title          string                             `json:"title,omitempty"`
	Description    string                             `json:"description,omitempty"`
	Version        string                             `json:"version,omitempty"`
	InputSchema    json.RawMessage                    `json:"inputSchema,omitempty"`
	OutputSchema   json.RawMessage                    `json:"outputSchema,omitempty"`
	Annotations    *godo.ActionGatewayToolAnnotations `json:"annotations,omitempty"`
	Parallelizable bool                               `json:"parallelizable,omitempty"`
	StreamingSafe  bool                               `json:"streamingSafe,omitempty"`
	Meta           map[string]any                     `json:"_meta,omitempty"`
}

// ActionGatewayDataPlaneListToolsOptions paginates GET /tools.
type ActionGatewayDataPlaneListToolsOptions struct {
	PageSize  int
	PageToken string
}

// ActionGatewayDataPlaneToolsResponse is the response of GET /tools.
type ActionGatewayDataPlaneToolsResponse struct {
	Version       string                        `json:"version,omitempty"`
	Tools         []ActionGatewayDataPlaneTool  `json:"tools"`
	NextPageToken string                        `json:"next_page_token,omitempty"`
	Headers       ActionGatewayDataPlaneHeaders `json:"-"`
}

// ActionGatewayDataPlaneSearchQuery is one independent search query.
type ActionGatewayDataPlaneSearchQuery struct {
	UseCase      string `json:"use_case"`
	KnownFields  string `json:"known_fields,omitempty"`
	ConnectionID string `json:"connection_id,omitempty"`
}

// ActionGatewayDataPlaneSearchRequest is the body of POST /tools/search.
type ActionGatewayDataPlaneSearchRequest struct {
	Queries   []ActionGatewayDataPlaneSearchQuery `json:"queries"`
	Providers []string                            `json:"providers,omitempty"`
	Tags      []string                            `json:"tags,omitempty"`
	Limit     int                                 `json:"limit,omitempty"`
}

// ActionGatewayDataPlaneSearchHit is one matched tool from semantic search.
type ActionGatewayDataPlaneSearchHit struct {
	Name        string                           `json:"name"`
	Version     string                           `json:"version,omitempty"`
	Title       string                           `json:"title,omitempty"`
	Description string                           `json:"description,omitempty"`
	InputSchema json.RawMessage                  `json:"inputSchema,omitempty"`
	Score       float64                          `json:"score"`
	Cache       *ActionGatewayCacheAdvertisement `json:"cache,omitempty"`
}

// ActionGatewayDataPlaneSearchGroup holds results for one query in request order.
type ActionGatewayDataPlaneSearchGroup struct {
	Index    int                               `json:"index"`
	UseCase  string                            `json:"use_case"`
	Results  []ActionGatewayDataPlaneSearchHit `json:"results"`
	Guidance string                            `json:"guidance,omitempty"`
}

// ActionGatewayDataPlaneSearchOutput is the decoded output field of POST /tools/search.
type ActionGatewayDataPlaneSearchOutput struct {
	Results []ActionGatewayDataPlaneSearchGroup `json:"results"`
}

// ActionGatewayDataPlaneSearchResponse wraps the ToolResult and decoded search groups.
type ActionGatewayDataPlaneSearchResponse struct {
	Status  string                              `json:"status"`
	Output  *ActionGatewayDataPlaneSearchOutput `json:"output,omitempty"`
	Error   *ActionGatewayErrorEnvelope         `json:"error,omitempty"`
	CallID  string                              `json:"call_id,omitempty"`
	Meta    map[string]any                      `json:"_meta,omitempty"`
	Headers ActionGatewayDataPlaneHeaders       `json:"-"`
}

// ToolResult views the search response as a generic ActionGatewayToolResult.
func (r *ActionGatewayDataPlaneSearchResponse) ToolResult() *ActionGatewayToolResult {
	if r == nil {
		return nil
	}
	return &ActionGatewayToolResult{
		Status: r.Status,
		Error:  r.Error,
		CallID: r.CallID,
		Meta:   r.Meta,
	}
}

// ActionGatewayInvokeCall is one entry in POST /tools/invoke.
type ActionGatewayInvokeCall struct {
	Tool         string                      `json:"tool"`
	Version      string                      `json:"version,omitempty"`
	Arguments    map[string]any              `json:"arguments,omitempty"`
	ConnectionID string                      `json:"connection_id,omitempty"`
	Cache        *ActionGatewayCacheControls `json:"cache,omitempty"`
}

// ActionGatewayInvokeRequest is the body of POST /tools/invoke.
type ActionGatewayInvokeRequest struct {
	Rationale string                    `json:"rationale,omitempty"`
	Tools     []ActionGatewayInvokeCall `json:"tools"`
}

// ActionGatewayInvokeItem is one result entry from POST /tools/invoke.
type ActionGatewayInvokeItem struct {
	Index   int                     `json:"index"`
	Tool    string                  `json:"tool"`
	Version string                  `json:"version,omitempty"`
	Result  ActionGatewayToolResult `json:"result"`
}

// ActionGatewayInvokeResponse represents the response of POST /tools/invoke.
// If the outer action_invoke meta-tool itself was gated (for example by an
// approval rule), GatedResult is populated instead of Results.
type ActionGatewayInvokeResponse struct {
	TotalCount   int                           `json:"total_count"`
	SuccessCount int                           `json:"success_count"`
	ErrorCount   int                           `json:"error_count"`
	Results      []ActionGatewayInvokeItem     `json:"results,omitempty"`
	GatedResult  *ActionGatewayToolResult      `json:"gated_result,omitempty"`
	Headers      ActionGatewayDataPlaneHeaders `json:"-"`
}

// ActionGatewayCodeRequest is the body of POST /code/execute.
type ActionGatewayCodeRequest struct {
	Code string `json:"code"`
}

// ActionGatewayCodeOutput is the decoded output field of POST /code/execute.
type ActionGatewayCodeOutput struct {
	Stdout   string `json:"stdout"`
	Stderr   string `json:"stderr,omitempty"`
	ExitCode int    `json:"exit_code"`
}

// ActionGatewayCodeResponse is the response of POST /code/execute.
type ActionGatewayCodeResponse struct {
	Status  string                        `json:"status"`
	Output  *ActionGatewayCodeOutput      `json:"output,omitempty"`
	Error   *ActionGatewayErrorEnvelope   `json:"error,omitempty"`
	CallID  string                        `json:"call_id,omitempty"`
	Meta    map[string]any                `json:"_meta,omitempty"`
	Headers ActionGatewayDataPlaneHeaders `json:"-"`
}

// ToolResult views the code response as a generic ActionGatewayToolResult.
func (r *ActionGatewayCodeResponse) ToolResult() *ActionGatewayToolResult {
	if r == nil {
		return nil
	}
	return &ActionGatewayToolResult{
		Status: r.Status,
		Error:  r.Error,
		CallID: r.CallID,
		Meta:   r.Meta,
	}
}

// ActionGatewayApprovalRequest submits a decision for a pending approval.
type ActionGatewayApprovalRequest struct {
	ApprovalID string
	Decision   string
	// DecidePath optionally overrides the path with a server-returned _meta.decide.path
	// (must begin with "/approvals/").
	DecidePath string
}

// ActionGatewayApprovalResponse is the response of POST /approvals/...
type ActionGatewayApprovalResponse struct {
	ID        string                        `json:"id"`
	Status    string                        `json:"status"`
	ExpiresAt string                        `json:"expires_at,omitempty"`
	Headers   ActionGatewayDataPlaneHeaders `json:"-"`
}

func (s *actionGatewayService) doDataPlane(
	ctx context.Context,
	target ActionGatewayDataPlaneTarget,
	method string,
	path string,
	query url.Values,
	body any,
) ([]byte, ActionGatewayDataPlaneHeaders, error) {
	if err := target.Validate(); err != nil {
		return nil, ActionGatewayDataPlaneHeaders{}, err
	}
	baseURL, err := ResolveActionGatewayDataPlaneURL(target.BaseURL)
	if err != nil {
		return nil, ActionGatewayDataPlaneHeaders{}, err
	}

	endpointURL := baseURL + path
	if len(query) > 0 {
		endpointURL += "?" + query.Encode()
	}

	var reqBody io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, ActionGatewayDataPlaneHeaders{}, fmt.Errorf("encoding request body: %w", err)
		}
		reqBody = bytes.NewReader(encoded)
	}

	req, err := http.NewRequestWithContext(ctx, method, endpointURL, reqBody)
	if err != nil {
		return nil, ActionGatewayDataPlaneHeaders{}, err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if s.client != nil && s.client.UserAgent != "" {
		req.Header.Set("User-Agent", s.client.UserAgent)
	}
	if id := strings.TrimSpace(target.EndpointID); id != "" {
		req.Header.Set(headerActionGatewayEndpointID, id)
	}
	if id := strings.TrimSpace(target.SessionID); id != "" {
		req.Header.Set(headerActionGatewaySessionID, id)
	}
	if actor := strings.TrimSpace(target.ActorID); actor != "" {
		req.Header.Set(headerActionGatewayActorID, actor)
	}

	baseClient := http.DefaultClient
	if s.client != nil && s.client.HTTPClient != nil {
		baseClient = s.client.HTTPClient
	}
	// Clone the HTTP client to refuse cross-origin redirects so the caller's
	// DigitalOcean Bearer token is never forwarded to a third-party host.
	clientCopy := *baseClient
	prevRedirect := clientCopy.CheckRedirect
	clientCopy.CheckRedirect = func(redirect *http.Request, via []*http.Request) error {
		if redirect.URL.Scheme != req.URL.Scheme || !strings.EqualFold(redirect.URL.Host, req.URL.Host) {
			return errors.New("action gateway: cross-origin redirect refused")
		}
		if prevRedirect != nil {
			return prevRedirect(redirect, via)
		}
		if len(via) >= 10 {
			return errors.New("action gateway: too many redirects")
		}
		return nil
	}

	resp, err := clientCopy.Do(req)
	if err != nil {
		return nil, ActionGatewayDataPlaneHeaders{}, err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxActionGatewayDataPlaneResponseBytes+1))
	if err != nil {
		return nil, ActionGatewayDataPlaneHeaders{}, fmt.Errorf("reading response body: %w", err)
	}
	if len(raw) > maxActionGatewayDataPlaneResponseBytes {
		return nil, ActionGatewayDataPlaneHeaders{}, errors.New("action gateway data plane response exceeds maximum size limit")
	}

	headers := ActionGatewayDataPlaneHeaders{
		EndpointID:      resp.Header.Get(headerActionGatewayEndpointID),
		EndpointVersion: resp.Header.Get(headerActionGatewayEndpointVersion),
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		dpErr := &ActionGatewayDataPlaneError{
			StatusCode: resp.StatusCode,
			RequestID:  resp.Header.Get("X-Request-Id"),
			RawBody:    string(raw),
		}
		var errBody struct {
			Status string                      `json:"status"`
			Error  *ActionGatewayErrorEnvelope `json:"error"`
			CallID string                      `json:"call_id"`
			// Fallback for DigitalOcean gateway/edge error bodies {"id": ..., "message": ...}
			ID      string `json:"id"`
			Message string `json:"message"`
		}
		if json.Unmarshal(raw, &errBody) == nil {
			dpErr.Status = errBody.Status
			dpErr.CallID = errBody.CallID
			if errBody.Error != nil {
				dpErr.Envelope = errBody.Error
			} else if errBody.Message != "" {
				dpErr.Envelope = &ActionGatewayErrorEnvelope{
					Class:   errBody.ID,
					Message: errBody.Message,
				}
			}
		}
		return nil, headers, dpErr
	}

	return raw, headers, nil
}

func (s *actionGatewayService) ListDataPlaneTools(
	ctx context.Context,
	target ActionGatewayDataPlaneTarget,
	opt *ActionGatewayDataPlaneListToolsOptions,
) (*ActionGatewayDataPlaneToolsResponse, error) {
	query := url.Values{}
	if opt != nil {
		if opt.PageSize > 0 {
			query.Set("page_size", strconv.Itoa(opt.PageSize))
		}
		if strings.TrimSpace(opt.PageToken) != "" {
			query.Set("page_token", opt.PageToken)
		}
	}
	raw, headers, err := s.doDataPlane(ctx, target, http.MethodGet, "/tools", query, nil)
	if err != nil {
		return nil, err
	}
	out := &ActionGatewayDataPlaneToolsResponse{Headers: headers}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("decoding GET /tools response: %w", err)
	}
	return out, nil
}

func (s *actionGatewayService) SearchDataPlaneTools(
	ctx context.Context,
	target ActionGatewayDataPlaneTarget,
	req *ActionGatewayDataPlaneSearchRequest,
) (*ActionGatewayDataPlaneSearchResponse, error) {
	if req == nil || len(req.Queries) == 0 {
		return nil, errors.New("at least one search query is required")
	}
	raw, headers, err := s.doDataPlane(ctx, target, http.MethodPost, "/tools/search", nil, req)
	if err != nil {
		return nil, err
	}
	out := &ActionGatewayDataPlaneSearchResponse{Headers: headers}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("decoding POST /tools/search response: %w", err)
	}
	return out, nil
}

func (s *actionGatewayService) InvokeTools(
	ctx context.Context,
	target ActionGatewayDataPlaneTarget,
	req *ActionGatewayInvokeRequest,
) (*ActionGatewayInvokeResponse, error) {
	if req == nil || len(req.Tools) == 0 {
		return nil, errors.New("at least one tool call is required")
	}
	raw, headers, err := s.doDataPlane(ctx, target, http.MethodPost, "/tools/invoke", nil, req)
	if err != nil {
		return nil, err
	}

	// Detect outer-gated ToolResult (status: "failed", _meta.status: "requires_approval", etc.)
	// versus the standard parallel invoke envelope ({total_count, success_count, error_count, results}).
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, fmt.Errorf("decoding POST /tools/invoke response: %w", err)
	}
	_, hasResults := probe["results"]
	_, hasTotalCount := probe["total_count"]
	_, hasStatus := probe["status"]
	if !hasResults && !hasTotalCount && hasStatus {
		var gated ActionGatewayToolResult
		if err := json.Unmarshal(raw, &gated); err != nil {
			return nil, fmt.Errorf("decoding gated POST /tools/invoke response: %w", err)
		}
		errCount := 0
		if gated.Status != "succeeded" {
			errCount = 1
		}
		return &ActionGatewayInvokeResponse{
			TotalCount:  1,
			ErrorCount:  errCount,
			GatedResult: &gated,
			Headers:     headers,
		}, nil
	}

	out := &ActionGatewayInvokeResponse{Headers: headers}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("decoding POST /tools/invoke response: %w", err)
	}
	return out, nil
}

func (s *actionGatewayService) ExecuteCode(
	ctx context.Context,
	target ActionGatewayDataPlaneTarget,
	req *ActionGatewayCodeRequest,
) (*ActionGatewayCodeResponse, error) {
	if req == nil || strings.TrimSpace(req.Code) == "" {
		return nil, errors.New("code cannot be empty")
	}
	raw, headers, err := s.doDataPlane(ctx, target, http.MethodPost, "/code/execute", nil, req)
	if err != nil {
		return nil, err
	}
	out := &ActionGatewayCodeResponse{Headers: headers}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("decoding POST /code/execute response: %w", err)
	}
	return out, nil
}

func (s *actionGatewayService) DecideApproval(
	ctx context.Context,
	target ActionGatewayDataPlaneTarget,
	req *ActionGatewayApprovalRequest,
) (*ActionGatewayApprovalResponse, error) {
	if req == nil {
		return nil, errors.New("approval request cannot be nil")
	}
	decision := strings.ToLower(strings.TrimSpace(req.Decision))
	if decision != "approve" && decision != "deny" {
		return nil, fmt.Errorf("decision must be \"approve\" or \"deny\", got %q", req.Decision)
	}

	var path string
	reqTarget := target
	if dp := strings.TrimSpace(req.DecidePath); dp != "" {
		if err := validateActionGatewayDecidePath(dp); err != nil {
			return nil, err
		}
		path = dp
		// Path-routed approval URLs embed the session or endpoint directly; clear
		// conflicting target headers so the gateway doesn't reject dual targeting.
		if strings.HasPrefix(dp, "/approvals/session/") || strings.HasPrefix(dp, "/approvals/endpoint/") {
			reqTarget.EndpointID = ""
			reqTarget.VersionID = ""
			reqTarget.SessionID = ""
		}
	} else {
		approvalID := strings.TrimSpace(req.ApprovalID)
		if approvalID == "" {
			return nil, errors.New("approval ID cannot be empty")
		}
		if err := target.Validate(); err != nil {
			return nil, err
		}
		escapedApproval := url.PathEscape(approvalID)
		switch {
		case strings.TrimSpace(target.EndpointID) != "" && strings.TrimSpace(target.VersionID) != "":
			path = fmt.Sprintf("/approvals/endpoint/%s/version/%s/%s",
				url.PathEscape(strings.TrimSpace(target.EndpointID)),
				url.PathEscape(strings.TrimSpace(target.VersionID)),
				escapedApproval,
			)
			reqTarget.EndpointID = ""
			reqTarget.VersionID = ""
		case strings.TrimSpace(target.EndpointID) != "":
			path = fmt.Sprintf("/approvals/endpoint/%s/%s",
				url.PathEscape(strings.TrimSpace(target.EndpointID)),
				escapedApproval,
			)
			reqTarget.EndpointID = ""
		case strings.TrimSpace(target.SessionID) != "":
			path = fmt.Sprintf("/approvals/session/%s/%s",
				url.PathEscape(strings.TrimSpace(target.SessionID)),
				escapedApproval,
			)
			reqTarget.SessionID = ""
		default:
			// Header-targeted route resolves the caller's default endpoint.
			path = "/approvals/" + escapedApproval
		}
	}

	body := map[string]string{"decision": decision}
	raw, headers, err := s.doDataPlane(ctx, reqTarget, http.MethodPost, path, nil, body)
	if err != nil {
		return nil, err
	}
	out := &ActionGatewayApprovalResponse{Headers: headers}
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("decoding POST %s response: %w", path, err)
	}
	return out, nil
}

func validateActionGatewayDecidePath(dp string) error {
	if !strings.HasPrefix(dp, "/approvals/") || len(dp) <= len("/approvals/") {
		return fmt.Errorf("invalid approval decide path %q", dp)
	}
	if strings.Contains(dp, "..") || strings.Contains(dp, "//") || strings.Contains(dp, "\\") {
		return fmt.Errorf("invalid approval decide path %q", dp)
	}
	for _, r := range dp {
		if r <= 0x20 || r == 0x7f {
			return fmt.Errorf("invalid approval decide path %q", dp)
		}
	}
	parsed, err := url.Parse(dp)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Opaque != "" {
		return fmt.Errorf("invalid approval decide path %q", dp)
	}
	return nil
}

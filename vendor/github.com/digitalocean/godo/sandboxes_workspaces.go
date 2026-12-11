package godo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

const sandboxWorkspacesBasePath = sandboxesBasePath + "/workspaces"

// SandboxWorkspaceState is where a workspace is in its life.
type SandboxWorkspaceState string

const (
	// SandboxWorkspaceStateCreating means the workspace is being provisioned.
	SandboxWorkspaceStateCreating SandboxWorkspaceState = "WORKSPACE_STATE_CREATING"
	// SandboxWorkspaceStateAvailable means the workspace is ready to attach to
	// a sandbox, or to delete.
	SandboxWorkspaceStateAvailable SandboxWorkspaceState = "WORKSPACE_STATE_AVAILABLE"
	// SandboxWorkspaceStateAttaching means a sandbox is being started with the
	// workspace.
	SandboxWorkspaceStateAttaching SandboxWorkspaceState = "WORKSPACE_STATE_ATTACHING"
	// SandboxWorkspaceStateAttached means a sandbox is using the workspace.
	SandboxWorkspaceStateAttached SandboxWorkspaceState = "WORKSPACE_STATE_ATTACHED"
	// SandboxWorkspaceStateReleasing means the sandbox is gone and the
	// workspace is being saved. It becomes available again soon.
	SandboxWorkspaceStateReleasing SandboxWorkspaceState = "WORKSPACE_STATE_RELEASING"
	// SandboxWorkspaceStateDeleting means the workspace is being deleted.
	SandboxWorkspaceStateDeleting SandboxWorkspaceState = "WORKSPACE_STATE_DELETING"
	// SandboxWorkspaceStateFailed means the workspace failed.
	SandboxWorkspaceStateFailed SandboxWorkspaceState = "WORKSPACE_STATE_FAILED"
)

// SandboxWorkspace is a persistent workspace volume. Attach it to a sandbox
// with SandboxCreateRequest.WorkspaceID: its files appear under /workspace and
// survive the sandbox.
type SandboxWorkspace struct {
	ID   string `json:"workspace_id"`
	Name string `json:"name,omitempty"`
	// SizeLimitGiB is the size limit of the workspace in GiB.
	SizeLimitGiB int                   `json:"size_limit_gib"`
	State        SandboxWorkspaceState `json:"state"`
	// AttachedSandboxID is the sandbox using the workspace, if any.
	AttachedSandboxID string `json:"attached_sandbox_id,omitempty"`
	// LastSavedAt is when the workspace contents were last saved. It is the
	// zero time until the first save.
	LastSavedAt Timestamp `json:"last_saved_at"`
	CreatedAt   Timestamp `json:"created_at"`
}

// SandboxWorkspaceCreateRequest is the body of CreateWorkspace.
type SandboxWorkspaceCreateRequest struct {
	// Name is optional.
	Name string `json:"name,omitempty"`
	// SizeLimitGiB is the size limit in GiB, 1 to 100. It is required.
	SizeLimitGiB int `json:"size_limit_gib"`
	// IdempotencyKey makes a retried create safe. It is sent as the
	// Idempotency-Key header, not in the body. Within 24 hours the same key and
	// body returns the first workspace; the same key with a different body fails
	// with 422 idempotency_key_reused. When empty, CreateWorkspace sends a new
	// random key, the same one on every retry of that call.
	IdempotencyKey string `json:"-"`
}

// SandboxWorkspaceListOptions are the options of ListWorkspaces.
type SandboxWorkspaceListOptions struct {
	// State returns only workspaces in this state. Empty returns any state.
	State SandboxWorkspaceState `url:"state,omitempty"`
	// PageSize is the maximum number of workspaces to return.
	PageSize int `url:"page_size,omitempty"`
	// PageToken is the NextPageToken of the previous page. Empty starts from
	// the beginning.
	PageToken string `url:"page_token,omitempty"`
}

// SandboxWorkspaceList is one page of workspaces.
type SandboxWorkspaceList struct {
	Workspaces []SandboxWorkspace `json:"workspaces"`
	// NextPageToken is empty on the last page.
	NextPageToken string `json:"next_page_token"`
}

type sandboxWorkspaceRoot struct {
	Workspace *SandboxWorkspace `json:"workspace"`
}

// CreateWorkspace creates a persistent workspace. It starts in the creating
// state: poll GetWorkspace until it is available.
func (s *SandboxesServiceOp) CreateWorkspace(ctx context.Context, create *SandboxWorkspaceCreateRequest) (*SandboxWorkspace, *Response, error) {
	if create == nil {
		return nil, nil, errors.New("sandboxes: workspace create request is required")
	}
	return s.workspaceRequestKeyed(ctx, http.MethodPost, sandboxWorkspacesBasePath, create, createIdempotencyKey(ctx, create.IdempotencyKey))
}

// GetWorkspace retrieves a workspace by ID.
func (s *SandboxesServiceOp) GetWorkspace(ctx context.Context, workspaceID string) (*SandboxWorkspace, *Response, error) {
	if workspaceID == "" {
		return nil, nil, errors.New("sandboxes: workspace id is required")
	}
	return s.workspaceRequest(ctx, http.MethodGet, sandboxWorkspacePath(workspaceID), nil)
}

// ListWorkspaces lists your team's workspaces.
func (s *SandboxesServiceOp) ListWorkspaces(ctx context.Context, opt *SandboxWorkspaceListOptions) (*SandboxWorkspaceList, *Response, error) {
	path, err := addOptions(sandboxWorkspacesBasePath, opt)
	if err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	list := new(SandboxWorkspaceList)
	resp, err := s.client.Do(ctx, req, list)
	if err != nil {
		return nil, resp, err
	}
	return list, resp, nil
}

// DeleteWorkspace deletes a workspace and its files. The API answers 409 while
// a sandbox is attached to it.
func (s *SandboxesServiceOp) DeleteWorkspace(ctx context.Context, workspaceID string) (*Response, error) {
	if workspaceID == "" {
		return nil, errors.New("sandboxes: workspace id is required")
	}
	req, err := s.client.NewRequest(ctx, http.MethodDelete, sandboxWorkspacePath(workspaceID), nil)
	if err != nil {
		return nil, err
	}
	return s.client.Do(ctx, req, nil)
}

func (s *SandboxesServiceOp) workspaceRequest(ctx context.Context, method, path string, body interface{}) (*SandboxWorkspace, *Response, error) {
	return s.workspaceRequestKeyed(ctx, method, path, body, "")
}

func (s *SandboxesServiceOp) workspaceRequestKeyed(ctx context.Context, method, path string, body interface{}, key string) (*SandboxWorkspace, *Response, error) {
	req, err := s.client.NewRequest(ctx, method, path, body)
	if err != nil {
		return nil, nil, err
	}
	if key != "" {
		req.Header.Set(sandboxIdempotencyKeyHeader, key)
	}
	root := new(sandboxWorkspaceRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	if root.Workspace == nil {
		return nil, resp, errors.New("sandboxes: the response did not include the workspace")
	}
	return root.Workspace, resp, nil
}

func sandboxWorkspacePath(workspaceID string) string {
	return fmt.Sprintf("%s/%s", sandboxWorkspacesBasePath, workspaceID)
}

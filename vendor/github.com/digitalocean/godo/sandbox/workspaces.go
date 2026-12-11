package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/digitalocean/godo"
)

// CreateWorkspaceParams are the options for CreateWorkspace.
type CreateWorkspaceParams struct {
	// SizeLimitGiB is the size limit in GiB, 1 to 100. Required.
	SizeLimitGiB int
	// Name is optional.
	Name string
	// IdempotencyKey makes a retried CreateWorkspace safe: within 24 hours the
	// same key and params return the first workspace. When empty, a new random
	// key is sent, the same one on every retry of that call.
	IdempotencyKey string
}

// ListWorkspacesParams are the options for ListWorkspaces. Every field is
// optional.
type ListWorkspacesParams struct {
	// State lists only workspaces in this state. When empty, any state.
	State godo.SandboxWorkspaceState
	// Limit is the page size.
	Limit int
	// NextToken resumes after the NextToken of an earlier Pages.
	NextToken string
}

// Workspace is a persistent volume. Pass its ID as CreateParams.WorkspaceID to
// mount it at /workspace: the files outlive the sandbox. Create one with
// CreateWorkspace and wait for it with WaitUntilAvailable.
type Workspace struct {
	client *Client

	// Info is the record as last returned by the API. Refresh updates it.
	Info godo.SandboxWorkspace
}

// ID is the workspace ID.
func (w *Workspace) ID() string { return w.Info.ID }

// Name is the name given at creation, or empty.
func (w *Workspace) Name() string { return w.Info.Name }

// State is the state as last returned by the API. It can be stale: Refresh
// reads it again.
func (w *Workspace) State() godo.SandboxWorkspaceState { return w.Info.State }

// AttachedSandboxID is the sandbox using the workspace, or empty.
func (w *Workspace) AttachedSandboxID() string { return w.Info.AttachedSandboxID }

// CreateWorkspace creates a persistent workspace. It returns as soon as the
// request is accepted: call WaitUntilAvailable before using it.
func (c *Client) CreateWorkspace(ctx context.Context, params CreateWorkspaceParams) (*Workspace, error) {
	if params.SizeLimitGiB < 1 || params.SizeLimitGiB > 100 {
		return nil, fmt.Errorf("sandbox: workspace SizeLimitGiB %d must be between 1 and 100", params.SizeLimitGiB)
	}
	info, _, err := c.API.Sandboxes.CreateWorkspace(ctx, &godo.SandboxWorkspaceCreateRequest{
		Name: params.Name, SizeLimitGiB: params.SizeLimitGiB, IdempotencyKey: params.IdempotencyKey,
	})
	if err != nil {
		return nil, err
	}
	return &Workspace{client: c, Info: *info}, nil
}

// GetWorkspace fetches a workspace by ID.
func (c *Client) GetWorkspace(ctx context.Context, id string) (*Workspace, error) {
	info, _, err := c.API.Sandboxes.GetWorkspace(ctx, id)
	if err != nil {
		return nil, err
	}
	return &Workspace{client: c, Info: *info}, nil
}

// DeleteWorkspace deletes a workspace and its files by ID. It reports false,
// with no error, when the workspace does not exist. It fails with a conflict
// (see IsConflict) while a sandbox is attached.
func (c *Client) DeleteWorkspace(ctx context.Context, id string) (bool, error) {
	if _, err := c.API.Sandboxes.DeleteWorkspace(ctx, id); err != nil {
		if IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// ListWorkspaces lists your team's workspaces. Nothing is fetched until you
// read a page.
func (c *Client) ListWorkspaces(params *ListWorkspacesParams) *Pages[*Workspace] {
	if params == nil {
		params = &ListWorkspacesParams{}
	}
	p := *params
	return &Pages[*Workspace]{
		token: p.NextToken,
		fetch: func(ctx context.Context, token string) ([]*Workspace, string, error) {
			list, _, err := c.API.Sandboxes.ListWorkspaces(ctx, &godo.SandboxWorkspaceListOptions{
				State: p.State, PageSize: p.Limit, PageToken: token,
			})
			if err != nil {
				return nil, "", err
			}
			out := make([]*Workspace, len(list.Workspaces))
			for i := range list.Workspaces {
				out[i] = &Workspace{client: c, Info: list.Workspaces[i]}
			}
			return out, list.NextPageToken, nil
		},
	}
}

// Refresh reads the workspace again.
func (w *Workspace) Refresh(ctx context.Context) error {
	info, _, err := w.client.API.Sandboxes.GetWorkspace(ctx, w.Info.ID)
	if err != nil {
		return err
	}
	w.Info = *info
	return nil
}

// Delete deletes the workspace and its files. It reports false, with no error,
// when it is already gone. It fails with a conflict while a sandbox is
// attached.
func (w *Workspace) Delete(ctx context.Context) (bool, error) {
	return w.client.DeleteWorkspace(ctx, w.Info.ID)
}

// WaitUntilAvailable polls until the workspace is available: ready to attach
// to a sandbox or to delete. Call it after CreateWorkspace, and after you
// delete the sandbox that used it, because the workspace is releasing for a
// moment. It always reads the state first, so a stale state does not end the
// wait early. It fails if the workspace failed, and when the wait runs out.
// Timeout defaults to 5 minutes and PollInterval to 2 seconds; a shorter ctx
// deadline wins.
func (w *Workspace) WaitUntilAvailable(ctx context.Context, opts *WaitOptions) error {
	timeout, interval := 5*time.Minute, 2*time.Second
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
	// The state held here can be stale, as when the sandbox was just deleted:
	// read it before the first check.
	first := true
	for {
		if first {
			first = false
			if err := w.Refresh(ctx); err != nil {
				return err
			}
		}
		switch w.Info.State {
		case godo.SandboxWorkspaceStateAvailable:
			return nil
		case godo.SandboxWorkspaceStateFailed, godo.SandboxWorkspaceStateDeleting:
			return errors.New("sandbox: workspace " + w.Info.ID + " is " + string(w.Info.State))
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("sandbox: workspace %s was not available in time (last state %s): %w", w.Info.ID, w.Info.State, ctx.Err())
		case <-time.After(interval):
		}
		if err := w.Refresh(ctx); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("sandbox: workspace %s was not available in time (last state %s): %w", w.Info.ID, w.Info.State, ctx.Err())
			}
			return err
		}
	}
}

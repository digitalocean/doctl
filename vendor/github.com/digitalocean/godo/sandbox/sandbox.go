package sandbox

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/digitalocean/godo"
)

// Sandbox is a DigitalOcean Sandbox. Get one from Client.Create, Get,
// Connect or List.
type Sandbox struct {
	client *Client

	// Info is the record as last returned by the API. Refresh updates it.
	Info godo.Sandbox

	// Commands starts, lists and streams the commands running in this sandbox.
	Commands *Commands

	// Files reads, writes and lists the files in this sandbox.
	Files *Files

	// Exec runs processes in this sandbox and streams their output, stdin and
	// terminal.
	Exec *Exec
}

func newSandbox(c *Client, info godo.Sandbox) *Sandbox {
	sb := &Sandbox{client: c, Info: info}
	sb.Commands = &Commands{client: c, sandboxID: info.ID}
	sb.Files = &Files{client: c, sandboxID: info.ID}
	sb.Exec = &Exec{client: c, sandboxID: info.ID}
	return sb
}

// ID is the sandbox ID.
func (s *Sandbox) ID() string { return s.Info.ID }

// State is the state as last returned by the API. It can be stale: Refresh
// reads it again.
func (s *Sandbox) State() godo.SandboxState { return s.Info.State }

// Template is the name of the template the sandbox was created from.
func (s *Sandbox) Template() string { return s.Info.Template }

// Name is the name given at create, or empty.
func (s *Sandbox) Name() string { return s.Info.Name }

// Labels are the labels given at create, or nil.
func (s *Sandbox) Labels() map[string]string { return s.Info.Labels }

// WorkspaceID is the ID of the persistent workspace attached to the sandbox,
// or empty.
func (s *Sandbox) WorkspaceID() string { return s.Info.WorkspaceID }

// Refresh reads the sandbox again.
func (s *Sandbox) Refresh(ctx context.Context) error {
	info, _, err := s.client.API.Sandboxes.Get(ctx, s.Info.ID)
	if err != nil {
		return err
	}
	s.Info = *info
	return nil
}

// IsRunning reports whether the sandbox is running right now. It reads the API.
func (s *Sandbox) IsRunning(ctx context.Context) (bool, error) {
	if err := s.Refresh(ctx); err != nil {
		return false, err
	}
	return s.Info.State == godo.SandboxStateRunning, nil
}

// Pause pauses the sandbox. Resume it to use it again.
func (s *Sandbox) Pause(ctx context.Context) error {
	info, _, err := s.client.API.Sandboxes.Pause(ctx, s.Info.ID)
	if err != nil {
		return err
	}
	s.Info = *info
	return nil
}

// Rollback restores the sandbox to one of its own COMPLETE snapshots. It keeps
// its ID and is running when this returns. Running commands end and in-flight
// file transfers are cancelled. A sandbox with a workspace cannot be rolled back.
func (s *Sandbox) Rollback(ctx context.Context, snapshotID string) error {
	info, _, err := s.client.API.Sandboxes.Rollback(ctx, s.Info.ID, snapshotID)
	if err != nil {
		return err
	}
	s.Info = *info
	return nil
}

// ForkResult is the outcome of one fork: a running Sandbox, or the Err that
// stopped it from starting.
type ForkResult struct {
	Sandbox *Sandbox
	Err     error
	// SnapshotID is the snapshot the fork started from. You own it: delete it
	// when you no longer need it, it counts against your snapshot quota.
	SnapshotID string
}

// ForkError is the Err of a fork that did not start.
type ForkError struct {
	ID      string
	Message string
}

func (e *ForkError) Error() string { return "sandbox: fork failed: " + e.Message + " (" + e.ID + ")" }

// Fork starts count (1 to 4; 0 means 1) new sandboxes from the current state of
// this one, which must be running or paused. The results come back in order; check each
// Err, because a fork can fail while the others start. Retrying creates new
// forks.
func (s *Sandbox) Fork(ctx context.Context, count int) ([]ForkResult, error) {
	if count == 0 {
		count = 1
	}
	res, _, err := s.client.API.Sandboxes.Fork(ctx, s.Info.ID, count)
	if err != nil {
		return nil, err
	}
	out := make([]ForkResult, 0, len(res.Forks))
	for _, f := range res.Forks {
		switch {
		case f.Sandbox != nil:
			info := godo.Sandbox{
				ID:                     f.Sandbox.ID,
				Template:               s.Info.Template,
				State:                  f.Sandbox.State,
				SizeSlug:               f.Sandbox.SizeSlug,
				CreatedAt:              f.Sandbox.CreatedAt,
				RestoredFromSnapshotID: f.Sandbox.SnapshotID,
			}
			out = append(out, ForkResult{Sandbox: newSandbox(s.client, info), SnapshotID: f.Sandbox.SnapshotID})
		case f.Error != nil:
			out = append(out, ForkResult{Err: &ForkError{ID: f.Error.ID, Message: f.Error.Message}})
		default:
			out = append(out, ForkResult{Err: errors.New("sandbox: fork result has neither a sandbox nor an error")})
		}
	}
	return out, nil
}

// Resume resumes a paused sandbox.
func (s *Sandbox) Resume(ctx context.Context) error {
	info, _, err := s.client.API.Sandboxes.Resume(ctx, s.Info.ID)
	if err != nil {
		return err
	}
	s.Info = *info
	return nil
}

// Kill deletes the sandbox. It reports false, with no error, when the sandbox
// is already gone.
func (s *Sandbox) Kill(ctx context.Context) (bool, error) {
	return s.client.Kill(ctx, s.Info.ID)
}

// WaitOptions are the options for WaitUntilRunning.
type WaitOptions struct {
	// Timeout defaults to 2 minutes. A shorter ctx deadline wins.
	Timeout time.Duration
	// PollInterval defaults to 1 second.
	PollInterval time.Duration
}

// WaitUntilRunning polls until the sandbox is running. It fails if the sandbox
// is paused or the wait runs out.
func (s *Sandbox) WaitUntilRunning(ctx context.Context, opts *WaitOptions) error {
	return s.waitUntil(ctx, opts, "running", godo.SandboxStateRunning)
}

// stateError is returned by a wait when the sandbox left CREATING for a state
// the wait does not accept.
type stateError struct {
	id    string
	want  string
	state godo.SandboxState
}

func (e *stateError) Error() string {
	return fmt.Sprintf("sandbox: %s will not become %s: %s", e.id, e.want, e.state)
}

// waitUntil polls while the sandbox is creating, until it is in one of done.
// want names the done states in errors.
func (s *Sandbox) waitUntil(ctx context.Context, opts *WaitOptions, want string, done ...godo.SandboxState) error {
	timeout, interval := 2*time.Minute, time.Second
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
		if slices.Contains(done, s.Info.State) {
			return nil
		}
		if s.Info.State != godo.SandboxStateCreating {
			return &stateError{id: s.Info.ID, want: want, state: s.Info.State}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("sandbox: %s was not %s in time (last state %s): %w", s.Info.ID, want, s.Info.State, ctx.Err())
		case <-time.After(interval):
		}
		if err := s.Refresh(ctx); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("sandbox: %s was not %s in time (last state %s): %w", s.Info.ID, want, s.Info.State, ctx.Err())
			}
			return err
		}
	}
}

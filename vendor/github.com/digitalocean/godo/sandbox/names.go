package sandbox

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/digitalocean/godo"
)

// getOrCreateAttempts is how many creates GetOrCreate sends at most.
const getOrCreateAttempts = 3

// GetByNameOrID fetches a sandbox by ID when nameOrID is in UUID form, and by
// name otherwise. A name no sandbox of the team has returns a
// *NameNotFoundError, which IsNotFound matches.
func (c *Client) GetByNameOrID(ctx context.Context, nameOrID string) (*Sandbox, error) {
	if strings.TrimSpace(nameOrID) == "" {
		return nil, errors.New("sandbox: a name or ID is required")
	}
	if isUUID(nameOrID) {
		return c.Get(ctx, nameOrID)
	}
	page, err := c.List(&ListParams{Name: nameOrID}).NextItems(ctx)
	if err != nil {
		return nil, err
	}
	var found []*Sandbox
	for _, sb := range page {
		if strings.EqualFold(sb.Name(), nameOrID) {
			found = append(found, sb)
		}
	}
	switch len(found) {
	case 0:
		return nil, &NameNotFoundError{Name: nameOrID}
	case 1:
		return found[0], nil
	}
	return nil, fmt.Errorf("sandbox: %d sandboxes are named %q", len(found), nameOrID)
}

// GetOrCreate creates a sandbox named params.Name, or returns the sandbox that
// already has that name. created reports whether this call created it.
//
// When the name is taken, GetOrCreate waits on the sandbox that holds it until
// it is running or paused, and returns it even if its template, size or labels
// differ from params. A nil wait uses the WaitOptions defaults. If that
// sandbox is deleted or fails first, GetOrCreate creates again, at most three
// creates in all. It never returns a sandbox that is still creating.
func (c *Client) GetOrCreate(ctx context.Context, params *CreateParams, wait *WaitOptions) (sb *Sandbox, created bool, err error) {
	if params == nil || params.Name == "" {
		return nil, false, errors.New("sandbox: GetOrCreate needs CreateParams.Name")
	}
	var last error
	for range getOrCreateAttempts {
		made, createErr := c.Create(ctx, params)
		if createErr == nil {
			return made, true, nil
		}
		holderID, ok := IsNameConflict(createErr)
		if !ok || holderID == "" {
			return nil, false, createErr
		}
		holder, waitErr := c.waitForHolder(ctx, holderID, wait)
		if waitErr == nil {
			return holder, false, nil
		}
		var se *stateError
		if !IsNotFound(waitErr) && !errors.As(waitErr, &se) {
			return nil, false, waitErr
		}
		last = waitErr
	}
	return nil, false, fmt.Errorf("sandbox: the name %q was still taken after %d creates: %w", params.Name, getOrCreateAttempts, last)
}

// waitForHolder fetches the sandbox that holds a name and waits until it is
// running or paused.
func (c *Client) waitForHolder(ctx context.Context, id string, wait *WaitOptions) (*Sandbox, error) {
	sb, err := c.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := sb.waitUntil(ctx, wait, "running or paused", godo.SandboxStateRunning, godo.SandboxStatePaused); err != nil {
		return nil, err
	}
	return sb, nil
}

// checkName rejects a name the API would refuse, before any request is sent.
func checkName(name string) error {
	if len(name) > 64 || !isToken(name) {
		return fmt.Errorf("sandbox: Name %q must be 1 to 64 letters, digits, '-', '.' or '_', starting and ending with a letter or digit", name)
	}
	if isUUID(name) {
		return fmt.Errorf("sandbox: Name %q must not be in UUID form", name)
	}
	return nil
}

// checkLabels rejects labels the API would refuse, before any request is sent.
//
// TODO(MSANDBOX-934): the API reserves a key prefix for the platform, "do."
// in the plan and "do:" in the ticket. It is not checked here until settled;
// the API rejects it either way.
func checkLabels(labels map[string]string) error {
	if len(labels) > 50 {
		return errors.New("sandbox: at most 50 Labels")
	}
	for k, v := range labels {
		if len(k) > 63 || !isToken(k) {
			return fmt.Errorf("sandbox: label key %q must be 1 to 63 letters, digits, '-', '.' or '_', starting and ending with a letter or digit", k)
		}
		if utf8.RuneCountInString(v) > 255 {
			return fmt.Errorf("sandbox: the value of label %q is longer than 255 characters", k)
		}
		if strings.IndexFunc(v, unicode.IsControl) >= 0 {
			return fmt.Errorf("sandbox: the value of label %q has a control character", k)
		}
	}
	return nil
}

// isToken reports whether s is non-empty ASCII letters, digits, '-', '.' and
// '_', starting and ending with a letter or digit.
func isToken(s string) bool {
	if s == "" || !isAlnum(s[0]) || !isAlnum(s[len(s)-1]) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !isAlnum(c) && c != '-' && c != '.' && c != '_' {
			return false
		}
	}
	return true
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// isUUID reports whether s has the 8-4-4-4-12 hex form of a sandbox ID.
func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch i {
		case 8, 13, 18, 23:
			if c != '-' {
				return false
			}
		default:
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
				return false
			}
		}
	}
	return true
}

package sandbox

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/digitalocean/godo"
)

// ErrNoToken is returned by NewClient when no token is given or set in
// DIGITALOCEAN_ACCESS_TOKEN.
var ErrNoToken = errors.New("sandbox: no API token: set Config.Token or DIGITALOCEAN_ACCESS_TOKEN")

// Failed API calls return a *godo.ErrorResponse, which carries the message, the
// request ID and the HTTP response. These helpers test its status.

// IsNotFound reports whether err is a 404: the sandbox or template does not
// exist, or belongs to another team. It also matches a *NameNotFoundError.
func IsNotFound(err error) bool {
	var nf *NameNotFoundError
	return errors.As(err, &nf) || hasStatus(err, http.StatusNotFound)
}

// NameNotFoundError is returned by GetByNameOrID when no sandbox of the team
// has the name.
type NameNotFoundError struct {
	Name string
}

func (e *NameNotFoundError) Error() string {
	return fmt.Sprintf("sandbox: no sandbox named %q", e.Name)
}

// IsNameConflict reports whether err is the 409 Create returns when a sandbox
// that is creating, running or paused already has the name, and returns that
// sandbox's ID.
func IsNameConflict(err error) (sandboxID string, ok bool) {
	var apiErr *godo.ErrorResponse
	if !errors.As(err, &apiErr) || apiErr.Response == nil ||
		apiErr.Response.StatusCode != http.StatusConflict || apiErr.ID != godo.SandboxErrorNameConflict {
		return "", false
	}
	return apiErr.SandboxID, true
}

// IsUnauthorized reports whether err is a 401.
func IsUnauthorized(err error) bool { return hasStatus(err, http.StatusUnauthorized) }

// IsPermissionDenied reports whether err is a 403: the token lacks the
// sandbox scope, or the feature is not enabled for the team.
func IsPermissionDenied(err error) bool { return hasStatus(err, http.StatusForbidden) }

// IsInvalidRequest reports whether err is a 400 or 422: a malformed request,
// or a sandbox that cannot take it in its current state.
func IsInvalidRequest(err error) bool {
	return hasStatus(err, http.StatusBadRequest) || hasStatus(err, http.StatusUnprocessableEntity)
}

// IsConflict reports whether err is a 409.
func IsConflict(err error) bool { return hasStatus(err, http.StatusConflict) }

// IsRateLimited reports whether err is a 429.
func IsRateLimited(err error) bool { return hasStatus(err, http.StatusTooManyRequests) }

// ExecGrace is how long past an exec's own timeout the client waits for the
// sandbox to answer before it gives up with a *TimeoutError. The server is
// expected to end the stream at the command's timeout; the grace covers its
// own lag. An exec without a timeout has no client deadline.
const ExecGrace = 15 * time.Second

// execGrace is ExecGrace; tests shorten it.
var execGrace = ExecGrace

// TimeoutError is returned when the sandbox sent nothing for longer than an
// exec's timeout plus ExecGrace. The command may still be running. It is not
// returned when the caller's own ctx ends: that returns ctx.Err().
type TimeoutError struct{}

func (*TimeoutError) Error() string {
	return "sandbox: the sandbox sent nothing after the command's timeout, so the call gave up; the command may still be running"
}

// Timeout reports true, so the error satisfies net.Error style checks.
func (*TimeoutError) Timeout() bool { return true }

// IsTimeout reports whether err is a *TimeoutError.
func IsTimeout(err error) bool {
	var t *TimeoutError
	return errors.As(err, &t)
}

func hasStatus(err error, status int) bool {
	var te *TransferError
	if errors.As(err, &te) && te.Status == status {
		return true
	}
	var apiErr *godo.ErrorResponse
	return errors.As(err, &apiErr) && apiErr.Response != nil && apiErr.Response.StatusCode == status
}

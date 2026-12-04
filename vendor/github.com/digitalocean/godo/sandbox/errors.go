package sandbox

import (
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/digitalocean/godo"
)

// ErrNoToken is returned by NewClient when no token is given or set in
// DIGITALOCEAN_ACCESS_TOKEN or DIGITALOCEAN_TOKEN.
var ErrNoToken = errors.New("sandbox: no API token: set Config.Token, DIGITALOCEAN_ACCESS_TOKEN or DIGITALOCEAN_TOKEN")

// Failed API calls return a *godo.ErrorResponse, which carries the message, the
// request ID and the HTTP response. These helpers test its status.

// IsNotFound reports whether err is a 404: the sandbox or template does not
// exist, or belongs to another team.
func IsNotFound(err error) bool { return hasStatus(err, http.StatusNotFound) }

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

// IsAuthError is IsUnauthorized under the Agent Sandbox spec's name.
func IsAuthError(err error) bool { return IsUnauthorized(err) }

// IsStateError is IsConflict under the Agent Sandbox spec's name.
func IsStateError(err error) bool { return IsConflict(err) }

// The harness API answers with the same *godo.ErrorResponse as the sandbox
// API, so the helpers above cover errors from both. Nothing maps them.

// UnsupportedError reports a feature of the Agent Sandbox spec that no API
// honors yet. It is returned before any request is made.
type UnsupportedError struct {
	Message string
}

// NotSupportedError is another name for UnsupportedError.
type NotSupportedError = UnsupportedError

func (e *UnsupportedError) Error() string { return "sandbox: " + e.Message }

func unsupported(format string, args ...any) error {
	return &UnsupportedError{Message: fmt.Sprintf(format, args...)}
}

// IsUnsupported reports whether err is an *UnsupportedError.
func IsUnsupported(err error) bool {
	var u *UnsupportedError
	return errors.As(err, &u)
}

// BuildError is returned by Template.WaitUntilReady when the template build
// failed.
type BuildError struct {
	TemplateID string
	// Log is the failed build's error text, when the API gives one.
	Log string
}

func (e *BuildError) Error() string {
	msg := fmt.Sprintf("sandbox: template %s failed to build", e.TemplateID)
	if e.Log != "" {
		return msg + ": " + e.Log
	}
	return msg
}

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

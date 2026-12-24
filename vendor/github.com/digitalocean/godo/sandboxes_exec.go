package godo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync/atomic"
	"time"
)

// SandboxExecGrace is how long past an exec's own timeout the client waits for
// the sandbox to send anything before it gives up with a
// *SandboxExecTimeoutError. The API is expected to end the stream at the
// timeout; the grace covers its own lag. An exec without a timeout has no
// client deadline.
const SandboxExecGrace = 15 * time.Second

// sandboxExecGrace is SandboxExecGrace; tests shorten it.
var sandboxExecGrace = SandboxExecGrace

// SandboxExecTimeoutError is returned when an exec with TimeoutSeconds set got
// nothing from the sandbox for TimeoutSeconds plus SandboxExecGrace. The
// command may still be running in the sandbox.
type SandboxExecTimeoutError struct {
	TimeoutSeconds int64
}

func (e *SandboxExecTimeoutError) Error() string {
	return fmt.Sprintf("sandboxes: the sandbox sent nothing %s after the command's %d s timeout, so the call gave up; the command may still be running",
		SandboxExecGrace, e.TimeoutSeconds)
}

// Timeout reports true so the error satisfies net.Error-style checks.
func (*SandboxExecTimeoutError) Timeout() bool { return true }

// execWatchdog cancels the exec request when nothing has arrived for the
// timeout plus the grace. Each event, keepalives included, restarts the wait.
// It also ends the retries of a request the gateway keeps answering with 5xx.
type execWatchdog struct {
	seconds int64
	d       time.Duration
	timer   *time.Timer
	cancel  context.CancelFunc
	fired   atomic.Bool
}

func newExecWatchdog(ctx context.Context, seconds int64) (context.Context, *execWatchdog) {
	ctx, cancel := context.WithCancel(ctx)
	w := &execWatchdog{seconds: seconds, d: time.Duration(seconds)*time.Second + sandboxExecGrace, cancel: cancel}
	w.timer = time.AfterFunc(w.d, func() {
		w.fired.Store(true)
		cancel()
	})
	return ctx, w
}

// err returns the timeout error when the watchdog fired, else err.
func (w *execWatchdog) err(err error) error {
	if w != nil && w.fired.Load() {
		return &SandboxExecTimeoutError{TimeoutSeconds: w.seconds}
	}
	return err
}

func (w *execWatchdog) reset() {
	if w != nil {
		w.timer.Reset(w.d)
	}
}

// stop ends the watchdog and releases the request context.
func (w *execWatchdog) stop() {
	if w != nil {
		w.timer.Stop()
		w.cancel()
	}
}

// SandboxExecPTY turns a PTY on for an exec. Zero fields use the defaults:
// 24 rows, 80 columns and xterm-256color.
type SandboxExecPTY struct {
	Rows int64  `json:"rows,omitempty"`
	Cols int64  `json:"cols,omitempty"`
	Term string `json:"term,omitempty"`
}

// SandboxExecStartRequest is the body of StartExec.
type SandboxExecStartRequest struct {
	// Argv is the executable and its arguments; Argv[0] is the executable.
	// Use {"bash", "-lc", "..."} for a shell. It can be empty only when PTY is
	// set, which starts the guest's default shell.
	Argv []string `json:"argv,omitempty"`
	// Workdir is the working directory.
	Workdir string `json:"workdir,omitempty"`
	// EnvVars are environment variables for the process.
	EnvVars map[string]string `json:"env_vars,omitempty"`
	// TimeoutSeconds bounds the stream. Zero means the service default. The API
	// encodes it as a string. With Background or KeepAlive, it is the command's
	// lifetime (at most 4 hours); zero then means 4 hours.
	TimeoutSeconds int64 `json:"timeout_seconds,string,omitempty"`
	// KeepStdinOpen keeps stdin open for WriteExecStdin calls. The stream then
	// starts with a Started event that carries the exec ID.
	KeepStdinOpen bool `json:"keep_stdin_open,omitempty"`
	// PTY allocates a terminal when set.
	PTY *SandboxExecPTY `json:"pty,omitempty"`
	// KeepAlive, with PTY, detaches when the stream closes instead of ending the
	// PTY. Reattach with StreamExec; end it with KillExec.
	KeepAlive bool `json:"keep_alive,omitempty"`
	// Background leaves the command running when the stream closes. The stream
	// begins with a Started event. List with ListExecs, read with GetExec,
	// reattach with StreamExec, end with KillExec. Cannot be combined with PTY,
	// KeepAlive, KeepStdinOpen or Stdin.
	Background bool `json:"background,omitempty"`
	// Stdin is a first stdin chunk sent with the start request. It is
	// base64-encoded on the wire.
	Stdin []byte `json:"stdin,omitempty"`
}

// SandboxExecState is whether an exec is still running.
type SandboxExecState string

const (
	SandboxExecStateRunning SandboxExecState = "running"
	SandboxExecStateExited  SandboxExecState = "exited"
)

// SandboxExecSession is a background exec, or a running PTY exec started with
// KeepAlive.
type SandboxExecSession struct {
	ExecID    string           `json:"exec_id"`
	StartedAt time.Time        `json:"started_at,omitempty"`
	Argv      []string         `json:"argv,omitempty"`
	Workdir   string           `json:"workdir,omitempty"`
	State     SandboxExecState `json:"state,omitempty"`
	// EndedAt is set once the exec has exited.
	EndedAt *time.Time `json:"ended_at,omitempty"`
	// ExitCode is set once the exec has exited (so 0 differs from still running).
	ExitCode *int32 `json:"exit_code,omitempty"`
	// TimedOut is true when a background exec was killed by its timeout.
	TimedOut bool `json:"timed_out,omitempty"`
	// PTY is true when the exec runs on a PTY.
	PTY bool `json:"pty,omitempty"`
	// Background is true for an exec started with Background.
	Background bool `json:"background,omitempty"`
}

// SandboxExecList is returned by ListExecs.
type SandboxExecList struct {
	Execs []SandboxExecSession `json:"execs"`
}

// SandboxExecStdinRequest is the body of WriteExecStdin.
type SandboxExecStdinRequest struct {
	// Data is written to stdin. It is base64-encoded on the wire.
	Data []byte `json:"data,omitempty"`
	// Offset is the number of bytes the guest has already accepted: zero for
	// the first write, then the offset the previous write returned. The API
	// encodes it as a string.
	Offset int64 `json:"offset,string"`
	// EOF closes stdin after writing (on a PTY it sends VEOF).
	EOF bool `json:"eof,omitempty"`
}

// SandboxExecStarted is the first event of an exec started with KeepStdinOpen
// or PTY. A plain exec does not send it.
type SandboxExecStarted struct {
	ExecID string `json:"exec_id"`
}

// SandboxExecExit is the last event of an exec's stream. A missing exit code
// is zero.
type SandboxExecExit struct {
	ExitCode   int32  `json:"exit_code"`
	DurationMS int64  `json:"duration_ms,string,omitempty"`
	Status     string `json:"status,omitempty"`
	Error      string `json:"error,omitempty"`
	// TimedOut is true when a background exec was killed by its timeout.
	TimedOut bool `json:"timed_out,omitempty"`
}

// SandboxExecTruncated is sent first on a background attach when retained
// output was dropped (the last 1 MiB is kept). DroppedBytes is encoded as a
// string per protobuf JSON.
type SandboxExecTruncated struct {
	DroppedBytes int64 `json:"dropped_bytes,string,omitempty"`
}

// SandboxExecEvent is one event on an exec's stream. Exactly one field is set.
// Stdout and Stderr are raw bytes (base64 on the wire).
type SandboxExecEvent struct {
	Started   *SandboxExecStarted   `json:"started,omitempty"`
	Stdout    []byte                `json:"stdout,omitempty"`
	Stderr    []byte                `json:"stderr,omitempty"`
	Exit      *SandboxExecExit      `json:"exit,omitempty"`
	Keepalive *struct{}             `json:"keepalive,omitempty"`
	Truncated *SandboxExecTruncated `json:"truncated,omitempty"`
}

// SandboxExecStream reads the events of an exec. Close it when done.
type SandboxExecStream struct {
	body io.ReadCloser
	dec  *json.Decoder
	wd   *execWatchdog
}

// Next returns the next event, or io.EOF when the stream ends. A stream error
// is returned as *SandboxCommandStreamError. When the exec has a timeout and
// the sandbox sends nothing for that long plus SandboxExecGrace, it returns a
// *SandboxExecTimeoutError.
func (s *SandboxExecStream) Next() (*SandboxExecEvent, error) {
	ev, err := nextSandboxStreamEvent[SandboxExecEvent](s.dec)
	if err != nil {
		return nil, s.wd.err(err)
	}
	s.wd.reset()
	return ev, nil
}

// Close closes the stream. The process may keep running.
func (s *SandboxExecStream) Close() error {
	s.wd.stop()
	return s.body.Close()
}

func sandboxExecPath(sandboxID string) string {
	return fmt.Sprintf("%s/%s/exec", sandboxesBasePath, sandboxID)
}

func sandboxExecActionPath(sandboxID, execID, action string) string {
	return fmt.Sprintf("%s/%s/%s", sandboxExecPath(sandboxID), execID, action)
}

// StartExec runs a process and streams its events on the same request, so no
// output is missed. The stream stays open until the process exits or ctx ends.
// A failing executable is not an error: it is an Exit event with its exit code.
// A request the API rejects returns an *ErrorResponse before streaming.
func (s *SandboxesServiceOp) StartExec(ctx context.Context, sandboxID string, start *SandboxExecStartRequest) (*SandboxExecStream, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if start == nil || (len(start.Argv) == 0 && start.PTY == nil) {
		return nil, nil, errors.New("sandboxes: argv is required unless pty is set")
	}
	var wd *execWatchdog
	if start.TimeoutSeconds > 0 {
		ctx, wd = newExecWatchdog(ctx, start.TimeoutSeconds)
	}
	req, err := s.client.NewRequest(ctx, http.MethodPost, sandboxExecPath(sandboxID), start)
	if err != nil {
		wd.stop()
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.client.DoStream(ctx, req)
	if err != nil {
		wd.stop()
		return nil, resp, wd.err(err)
	}
	wd.reset()
	return &SandboxExecStream{body: resp.Body, dec: json.NewDecoder(resp.Body), wd: wd}, resp, nil
}

// WriteExecStdin writes to the stdin of an exec started with KeepStdinOpen or
// PTY, and returns the number of bytes the guest has accepted after this
// write. Pass that as the Offset of the next write.
func (s *SandboxesServiceOp) WriteExecStdin(ctx context.Context, sandboxID, execID string, in *SandboxExecStdinRequest) (int64, *Response, error) {
	if sandboxID == "" {
		return 0, nil, errors.New("sandboxes: sandbox id is required")
	}
	if execID == "" {
		return 0, nil, errors.New("sandboxes: exec id is required")
	}
	if in == nil {
		return 0, nil, errors.New("sandboxes: stdin request is required")
	}
	req, err := s.client.NewRequest(ctx, http.MethodPost, sandboxExecActionPath(sandboxID, execID, "stdin"), in)
	if err != nil {
		return 0, nil, err
	}
	root := new(struct {
		Offset int64 `json:"offset,string,omitempty"`
	})
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return 0, resp, err
	}
	return root.Offset, resp, nil
}

// ResizeExec resizes the terminal of an exec started with PTY. Rows and cols
// must be between 1 and 1000.
func (s *SandboxesServiceOp) ResizeExec(ctx context.Context, sandboxID, execID string, rows, cols int64) (*Response, error) {
	if sandboxID == "" {
		return nil, errors.New("sandboxes: sandbox id is required")
	}
	if execID == "" {
		return nil, errors.New("sandboxes: exec id is required")
	}
	req, err := s.client.NewRequest(ctx, http.MethodPost, sandboxExecActionPath(sandboxID, execID, "resize"),
		map[string]int64{"rows": rows, "cols": cols})
	if err != nil {
		return nil, err
	}
	return s.client.Do(ctx, req, nil)
}

// ListExecs lists background execs (running, or exited within the last 5
// minutes) and keep-alive PTY execs that are still running.
func (s *SandboxesServiceOp) ListExecs(ctx context.Context, sandboxID string) (*SandboxExecList, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	req, err := s.client.NewRequest(ctx, http.MethodGet, sandboxExecPath(sandboxID), nil)
	if err != nil {
		return nil, nil, err
	}
	root := new(SandboxExecList)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root, resp, nil
}

// GetExec returns a background exec or a keep-alive PTY exec by exec ID.
func (s *SandboxesServiceOp) GetExec(ctx context.Context, sandboxID, execID string) (*SandboxExecSession, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if execID == "" {
		return nil, nil, errors.New("sandboxes: exec id is required")
	}
	path := fmt.Sprintf("%s/%s", sandboxExecPath(sandboxID), execID)
	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	root := new(SandboxExecSession)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root, resp, nil
}

// StreamExec attaches to an exec and streams its events. For a background exec
// it replays retained output then follows live; for a keep-alive PTY it
// carries output from now on.
func (s *SandboxesServiceOp) StreamExec(ctx context.Context, sandboxID, execID string) (*SandboxExecStream, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if execID == "" {
		return nil, nil, errors.New("sandboxes: exec id is required")
	}
	req, err := s.client.NewRequest(ctx, http.MethodGet, sandboxExecActionPath(sandboxID, execID, "stream"), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.client.DoStream(ctx, req)
	if err != nil {
		return nil, resp, err
	}
	return &SandboxExecStream{body: resp.Body, dec: json.NewDecoder(resp.Body)}, resp, nil
}

// KillExec sends SIGKILL to a background exec or a keep-alive PTY exec.
func (s *SandboxesServiceOp) KillExec(ctx context.Context, sandboxID, execID string) (*Response, error) {
	if sandboxID == "" {
		return nil, errors.New("sandboxes: sandbox id is required")
	}
	if execID == "" {
		return nil, errors.New("sandboxes: exec id is required")
	}
	req, err := s.client.NewRequest(ctx, http.MethodPost, sandboxExecActionPath(sandboxID, execID, "kill"), nil)
	if err != nil {
		return nil, err
	}
	return s.client.Do(ctx, req, nil)
}

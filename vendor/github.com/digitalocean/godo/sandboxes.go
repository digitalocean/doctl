package godo

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
)

const sandboxesBasePath = "/v2/sandboxes"

// sandboxIdempotencyKeyHeader carries the optional client-chosen key that makes
// a retried create, fork, rollback or workspace create safe.
const sandboxIdempotencyKeyHeader = "Idempotency-Key"

type sandboxIdempotencyKeyCtx struct{}

// WithIdempotencyKey returns a context that makes SandboxesService.Fork and
// SandboxesService.Rollback send key as the Idempotency-Key header. Within 24
// hours a retry with the same key and body returns the first result instead of
// running again; the same key with a different body fails with 422
// idempotency_key_reused. Use one key per logical call and reuse it on every
// retry of that call. Create and CreateWorkspace take the key from their
// request's IdempotencyKey field and send a generated one when it is empty;
// they also honor this context key. Fork and Rollback send none unless you set
// one, because a replayed fork returns the earlier forks instead of starting
// new ones.
func WithIdempotencyKey(ctx context.Context, key string) context.Context {
	return context.WithValue(ctx, sandboxIdempotencyKeyCtx{}, key)
}

func idempotencyKeyFromContext(ctx context.Context) string {
	key, _ := ctx.Value(sandboxIdempotencyKeyCtx{}).(string)
	return key
}

// newSandboxIdempotencyKey returns a random UUID (version 4).
func newSandboxIdempotencyKey() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// createIdempotencyKey picks the key of a create: the request's, then the
// context's, then a new one. The same value goes on every retry of the call.
func createIdempotencyKey(ctx context.Context, requestKey string) string {
	if requestKey != "" {
		return requestKey
	}
	if key := idempotencyKeyFromContext(ctx); key != "" {
		return key
	}
	return newSandboxIdempotencyKey()
}

// SandboxesService is an interface for interacting with the Sandboxes
// endpoints of the DigitalOcean API.
//
// For a higher-level client with defaults, waiting and a paginator, see the
// github.com/digitalocean/godo/sandbox package.
type SandboxesService interface {
	List(context.Context, *SandboxListOptions) (*SandboxList, *Response, error)
	Get(context.Context, string) (*Sandbox, *Response, error)
	Create(context.Context, *SandboxCreateRequest) (*Sandbox, *Response, error)
	Update(context.Context, string, *SandboxUpdateRequest) (*Sandbox, *Response, error)
	Delete(context.Context, string) (*Response, error)
	Pause(context.Context, string) (*Sandbox, *Response, error)
	Resume(context.Context, string) (*Sandbox, *Response, error)
	Rollback(context.Context, string, string) (*Sandbox, *Response, error)
	Fork(context.Context, string, int) (*SandboxForkResponse, *Response, error)
	GetIngress(context.Context, string, int64) (*SandboxIngressURL, *Response, error)

	StartAgentRun(context.Context, string, *HostedAgentSendInputRequest) (*HostedAgentSendInputResponse, *Response, error)
	StreamAgentEvents(context.Context, string, *SandboxAgentEventsOptions) (*HostedAgentSessionStream, *Response, error)
	ResolveAgentApproval(context.Context, string, string, *HostedAgentResolveHITLRequest) (*Response, error)
	CancelAgentRun(context.Context, string, *SandboxAgentCancelRequest) (*SandboxAgentCancelResponse, *Response, error)

	ListCommands(context.Context, string) ([]SandboxCommand, *Response, error)
	StartCommand(context.Context, string, *SandboxCommandStartRequest) (int64, *Response, error)
	StartCommandWait(context.Context, string, *SandboxCommandStartRequest) (*SandboxCommandResult, *Response, error)
	StreamCommand(context.Context, string, int64) (*SandboxCommandStream, *Response, error)
	SignalCommand(context.Context, string, int64, SandboxCommandSignal) (*Response, error)
	WriteCommandStdin(context.Context, string, int64, *SandboxCommandStdinRequest) (*Response, error)

	StartExec(context.Context, string, *SandboxExecStartRequest) (*SandboxExecStream, *Response, error)
	ListExecs(context.Context, string) (*SandboxExecList, *Response, error)
	GetExec(context.Context, string, string) (*SandboxExecSession, *Response, error)
	StreamExec(context.Context, string, string) (*SandboxExecStream, *Response, error)
	KillExec(context.Context, string, string) (*Response, error)
	WriteExecStdin(context.Context, string, string, *SandboxExecStdinRequest) (int64, *Response, error)
	ResizeExec(context.Context, string, string, int64, int64) (*Response, error)

	ListTemplates(context.Context, *SandboxTemplateListOptions) (*SandboxTemplateList, *Response, error)
	CreateTemplate(context.Context, *SandboxTemplateCreateRequest) (*SandboxTemplate, *Response, error)
	GetTemplate(context.Context, string) (*SandboxTemplate, *Response, error)
	UpdateTemplate(context.Context, string, *SandboxTemplateUpdateRequest) (*SandboxTemplate, *Response, error)
	DeleteTemplate(context.Context, string) (*Response, error)
	ListTemplateBuilds(context.Context, string, *SandboxTemplateListOptions) (*SandboxTemplateBuildList, *Response, error)
	GetTemplateBuild(context.Context, string, string) (*SandboxTemplateBuild, *Response, error)
	CreateSnapshot(context.Context, string, *SandboxSnapshotCreateRequest) (*SandboxSnapshot, *Response, error)
	GetSnapshot(context.Context, string) (*SandboxSnapshot, *Response, error)
	ListSnapshots(context.Context, *SandboxSnapshotListOptions) (*SandboxSnapshotList, *Response, error)
	DeleteSnapshot(context.Context, string) (*Response, error)

	CreateWorkspace(context.Context, *SandboxWorkspaceCreateRequest) (*SandboxWorkspace, *Response, error)
	GetWorkspace(context.Context, string) (*SandboxWorkspace, *Response, error)
	ListWorkspaces(context.Context, *SandboxWorkspaceListOptions) (*SandboxWorkspaceList, *Response, error)
	DeleteWorkspace(context.Context, string) (*Response, error)

	StartFileUpload(context.Context, string, *SandboxFileUploadStartRequest) (*SandboxFileUploadStarted, *Response, error)
	CreateFileUploadPartURLs(context.Context, string, string, []int32) (*SandboxFilePartURLs, *Response, error)
	CommitFileUpload(context.Context, string, string, string) (*SandboxFileUploadCommitted, *Response, error)
	GetFileUpload(context.Context, string, string) (*SandboxFileUploadStatus, *Response, error)
	CancelFileUpload(context.Context, string, string, string) (*SandboxFileTransferCancel, *Response, error)
	StartFileDownload(context.Context, string, *SandboxFileDownloadStartRequest) (*SandboxFileDownloadStarted, *Response, error)
	GetFileDownload(context.Context, string, string) (*SandboxFileDownloadStatus, *Response, error)
	CancelFileDownload(context.Context, string, string, string) (*SandboxFileTransferCancel, *Response, error)
	ListFiles(context.Context, string, string, int) ([]SandboxFileEntry, *Response, error)
	GetFileInfo(context.Context, string, string) (*SandboxFileEntry, *Response, error)
	FileExists(context.Context, string, string) (bool, *Response, error)
	MakeDirectory(context.Context, string, string) (*SandboxDirectoryCreated, *Response, error)
	MoveFile(context.Context, string, string, string) (*SandboxFileEntry, *Response, error)
	RemoveFile(context.Context, string, string) (*Response, error)
}

// SandboxesServiceOp handles communication with the sandbox related methods of
// the DigitalOcean API.
type SandboxesServiceOp struct {
	client *Client
}

var _ SandboxesService = (*SandboxesServiceOp)(nil)

// SandboxState is the state of a sandbox.
type SandboxState string

const (
	// SandboxStateUnspecified is the zero state.
	SandboxStateUnspecified SandboxState = "SANDBOX_STATE_UNSPECIFIED"
	// SandboxStateRunning means the sandbox is ready to use.
	SandboxStateRunning SandboxState = "SANDBOX_STATE_RUNNING"
	// SandboxStatePaused means the sandbox is paused.
	SandboxStatePaused SandboxState = "SANDBOX_STATE_PAUSED"
	// SandboxStateCreating means the sandbox is still being created and cannot
	// be used yet. Create answers only after the sandbox is running, so only a
	// concurrent Get or List sees this state.
	SandboxStateCreating SandboxState = "SANDBOX_STATE_CREATING"
)

// Sandbox represents a DigitalOcean Sandbox.
type Sandbox struct {
	ID        string       `json:"sandbox_id"`
	Template  string       `json:"template"`
	State     SandboxState `json:"state"`
	SizeSlug  string       `json:"size_slug,omitempty"`
	CreatedAt Timestamp    `json:"created_at"`
	// RestoredFromSnapshotID is the snapshot the sandbox was started from, if any.
	RestoredFromSnapshotID string `json:"restored_from_snapshot_id,omitempty"`
	// WorkspaceID is the persistent workspace attached to the sandbox, if any.
	WorkspaceID string `json:"workspace_id,omitempty"`
	// MaxTimeoutSeconds is how long the sandbox may live, in seconds, before it
	// is deleted. Present only when a lifetime was set at creation or by Update.
	MaxTimeoutSeconds int32 `json:"max_timeout_seconds,omitempty"`
	// ExpiresAt is when the sandbox will be deleted, running or paused. Present
	// only while running or paused and MaxTimeoutSeconds is set.
	ExpiresAt *Timestamp `json:"expires_at,omitempty"`
	// Agent is the managed coding agent, set when the sandbox was created with
	// one and nil for a bare sandbox. It is read-only. Secrets and RuntimeConfig
	// are never returned, so they are always empty here.
	Agent *SandboxAgent `json:"agent,omitempty"`
}

// SandboxCreateRequest represents a request to create a sandbox.
type SandboxCreateRequest struct {
	// Template is the name of the template to create the sandbox from. The API
	// wants one even when RestoreFromSnapshotID is set.
	Template string `json:"template"`
	// SizeSlug is the size of the sandbox. It must be an enabled size. When
	// restoring from a snapshot it must match the snapshot's source sandbox.
	SizeSlug string `json:"size_slug"`
	// AllowInternetAccess lets the sandbox reach the internet. When nil, egress
	// is unrestricted. When false, the sandbox can reach only the platform
	// file-transfer host.
	AllowInternetAccess *bool `json:"allow_internet_access,omitempty"`
	// EnvVars are environment variables for the sandbox. The values are secrets.
	EnvVars map[string]string `json:"env_vars,omitempty"`
	// RestoreFromSnapshotID starts the sandbox from a COMPLETE snapshot of your
	// team. EnvVars must be empty: the snapshot keeps its environment.
	RestoreFromSnapshotID string `json:"restore_from_snapshot_id,omitempty"`
	// Mounts are Spaces/S3 FUSE mounts attached after the sandbox boots and
	// before create returns. At most 8. They cannot be combined with
	// RestoreFromSnapshotID. The credentials are used only for the mount and
	// are never returned.
	Mounts []SandboxMount `json:"mounts,omitempty"`
	// Network sets create-time egress allow lists and an optional customer VPC.
	// It cannot be changed afterward and is not returned.
	Network *SandboxNetwork `json:"network,omitempty"`
	// WorkspaceID attaches a persistent workspace that is available. Its files
	// appear under /workspace. It cannot be combined with
	// RestoreFromSnapshotID or Mounts.
	WorkspaceID string `json:"workspace_id,omitempty"`
	// IdempotencyKey makes a retried create safe. It is sent as the
	// Idempotency-Key header, not in the body. Within 24 hours the same key and
	// body returns the first sandbox; the same key with a different body fails
	// with 422 idempotency_key_reused. Up to 255 printable ASCII characters.
	// When empty, Create sends a new random key, the same one on every retry of
	// that call.
	IdempotencyKey string `json:"-"`
	// IngressPorts are guest ports the sandbox may publish as preview URLs
	// (see GetIngress). Empty or omitted takes the default preview ports
	// (8642, 8080, 9090, 8000, 9000); a non-empty list replaces them. At most
	// 5, each 1024–65535, no duplicates. Ports the platform uses inside the
	// sandbox are refused. Fixed for the life of the sandbox. The openhands
	// template publishes none.
	IngressPorts []int64 `json:"ingress_ports,omitempty"`
	// Agent runs a managed coding agent in the sandbox. The template must
	// carry that agent (for example "coding-claude-code" for harness
	// "claude-code"). The sandbox ID is also the agent's session ID. It can be
	// combined with WorkspaceID, but not with RestoreFromSnapshotID or Mounts.
	// Use the StartAgentRun, StreamAgentEvents, ResolveAgentApproval and
	// CancelAgentRun calls with the sandbox's ID.
	Agent *SandboxAgent `json:"agent,omitempty"`
	// MaxTimeoutSeconds is the optional lifetime of the sandbox in whole
	// seconds (60 to 86400), counted from when it becomes ready. When the
	// deadline passes, the sandbox is deleted, whether running or paused.
	MaxTimeoutSeconds *int32 `json:"max_timeout_seconds,omitempty"`
}

// SandboxUpdateRequest represents a request to update mutable settings on a
// running or paused durable sandbox. Every field is optional, but at least one
// must be set.
type SandboxUpdateRequest struct {
	// MaxTimeoutSeconds sets a new lifetime in whole seconds (60 to 86400) and
	// resets ExpiresAt to now + MaxTimeoutSeconds.
	MaxTimeoutSeconds *int32 `json:"max_timeout_seconds,omitempty"`
}

// SandboxMount is one Spaces/S3 FUSE mount attached during create.
type SandboxMount struct {
	// Path is the absolute guest path the mount appears at, such as
	// "/workspace/data". It must be below /workspace, not /workspace itself.
	Path string `json:"path"`
	// Bucket is the bucket name only, not a path or prefix.
	Bucket string `json:"bucket"`
	// Prefix is an optional folder inside the bucket, such as "data/2026".
	Prefix string `json:"prefix,omitempty"`
	// Endpoint is the storage endpoint as an https:// URL, such as
	// "https://nyc3.digitaloceanspaces.com".
	Endpoint string `json:"endpoint"`
	// ReadOnly makes the mount read-only.
	ReadOnly bool `json:"read_only,omitempty"`
	// AccessKey is the bucket access key. It is never returned.
	AccessKey string `json:"access_key"`
	// SecretKey is the bucket secret key. It is never returned.
	SecretKey string `json:"secret_key"`
}

// SandboxNetwork is the create-time egress for a sandbox. At least one of
// AllowHosts, AllowIPs or VPCUUID is required, and AllowInternetAccess must
// not be false.
type SandboxNetwork struct {
	// AllowHosts are domains allowed through the forward proxy, such as
	// "api.github.com" or "*.example.com". No IP literals, URLs or ports.
	AllowHosts []string `json:"allow_hosts,omitempty"`
	// AllowIPs are exact IPv4 or IPv6 addresses. No CIDRs or hostnames.
	AllowIPs []string `json:"allow_ips,omitempty"`
	// VPCUUID is a customer VPC in the sandbox's region to route egress through.
	VPCUUID string `json:"vpc_uuid,omitempty"`
	// SubnetUUID is a subnet of VPCUUID. The VPC's default subnet is used when
	// empty.
	SubnetUUID string `json:"subnet_uuid,omitempty"`
}

// SandboxListOptions specifies the optional parameters to List.
type SandboxListOptions struct {
	// State returns only sandboxes in this state. Empty returns any state.
	State SandboxState `url:"state,omitempty"`
	// PageSize is the maximum number of sandboxes to return.
	PageSize int `url:"page_size,omitempty"`
	// PageToken is the NextPageToken of the previous page. Empty starts from
	// the beginning.
	PageToken string `url:"page_token,omitempty"`
}

// SandboxList is one page of sandboxes.
type SandboxList struct {
	Sandboxes []Sandbox `json:"sandboxes"`
	// NextPageToken is empty on the last page.
	NextPageToken string `json:"next_page_token"`
}

type sandboxRoot struct {
	Sandbox *Sandbox `json:"sandbox"`
}

// List lists the sandboxes of the team. When more results exist, the response
// carries a NextPageToken.
func (s *SandboxesServiceOp) List(ctx context.Context, opt *SandboxListOptions) (*SandboxList, *Response, error) {
	path, err := addOptions(sandboxesBasePath, opt)
	if err != nil {
		return nil, nil, err
	}
	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	list := new(SandboxList)
	resp, err := s.client.Do(ctx, req, list)
	if err != nil {
		return nil, resp, err
	}
	return list, resp, nil
}

// Get retrieves a sandbox by ID.
func (s *SandboxesServiceOp) Get(ctx context.Context, sandboxID string) (*Sandbox, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	return s.do(ctx, http.MethodGet, fmt.Sprintf("%s/%s", sandboxesBasePath, sandboxID), nil)
}

// Create creates a sandbox. It returns once the sandbox is running.
func (s *SandboxesServiceOp) Create(ctx context.Context, create *SandboxCreateRequest) (*Sandbox, *Response, error) {
	if create == nil {
		return nil, nil, errors.New("sandboxes: create request is required")
	}
	return s.doKeyed(ctx, http.MethodPost, sandboxesBasePath, create, createIdempotencyKey(ctx, create.IdempotencyKey))
}

// Update updates mutable settings on a running or paused durable sandbox.
func (s *SandboxesServiceOp) Update(ctx context.Context, sandboxID string, update *SandboxUpdateRequest) (*Sandbox, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if update == nil {
		return nil, nil, errors.New("sandboxes: update request is required")
	}
	return s.do(ctx, http.MethodPatch, fmt.Sprintf("%s/%s", sandboxesBasePath, sandboxID), update)
}

// Delete deletes a sandbox.
func (s *SandboxesServiceOp) Delete(ctx context.Context, sandboxID string) (*Response, error) {
	if sandboxID == "" {
		return nil, errors.New("sandboxes: sandbox id is required")
	}
	req, err := s.client.NewRequest(ctx, http.MethodDelete, fmt.Sprintf("%s/%s", sandboxesBasePath, sandboxID), nil)
	if err != nil {
		return nil, err
	}
	return s.client.Do(ctx, req, nil)
}

// Pause pauses a running sandbox. Resume it to use it again. An ephemeral
// sandbox cannot be paused.
func (s *SandboxesServiceOp) Pause(ctx context.Context, sandboxID string) (*Sandbox, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	return s.do(ctx, http.MethodPost, fmt.Sprintf("%s/%s/pause", sandboxesBasePath, sandboxID), nil)
}

// Resume resumes a paused sandbox.
func (s *SandboxesServiceOp) Resume(ctx context.Context, sandboxID string) (*Sandbox, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	return s.do(ctx, http.MethodPost, fmt.Sprintf("%s/%s/resume", sandboxesBasePath, sandboxID), nil)
}

// Rollback restores a ready or paused sandbox to one of its own COMPLETE
// snapshots. The sandbox keeps its ID and is running when the call returns.
// Running commands end and in-flight file transfers are cancelled. To make a
// retry safe, send an Idempotency-Key with WithIdempotencyKey.
func (s *SandboxesServiceOp) Rollback(ctx context.Context, sandboxID, snapshotID string) (*Sandbox, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if snapshotID == "" {
		return nil, nil, errors.New("sandboxes: snapshot id is required")
	}
	body := struct {
		SnapshotID string `json:"snapshot_id"`
	}{snapshotID}
	return s.doKeyed(ctx, http.MethodPost, fmt.Sprintf("%s/%s/rollback", sandboxesBasePath, sandboxID), body, idempotencyKeyFromContext(ctx))
}

// SandboxFork is a sandbox that a fork started.
type SandboxFork struct {
	ID        string       `json:"sandbox_id"`
	State     SandboxState `json:"state"`
	SizeSlug  string       `json:"size_slug,omitempty"`
	CreatedAt Timestamp    `json:"created_at"`
	// SnapshotID is the snapshot every fork of the request started from. You
	// own it: it counts against your snapshot quota until you delete it.
	SnapshotID string `json:"snapshot_id"`
}

// SandboxForkError says why one fork did not start.
type SandboxForkError struct {
	ID      string `json:"id"`
	Message string `json:"message"`
}

// SandboxForkResult is the outcome of one fork: exactly one of Sandbox and
// Error is set.
type SandboxForkResult struct {
	Sandbox *SandboxFork      `json:"sandbox,omitempty"`
	Error   *SandboxForkError `json:"error,omitempty"`
}

// SandboxForkResponse holds one result per requested fork, in order.
type SandboxForkResponse struct {
	Forks []SandboxForkResult `json:"forks"`
}

// Fork starts count (1 to 4) new sandboxes from the current state of a ready
// or paused sandbox. A fork that failed to start is an Error entry in its
// position in Forks. A retry creates new forks, unless you send an
// Idempotency-Key with WithIdempotencyKey: then a retry with the same key and
// count returns the first forks.
func (s *SandboxesServiceOp) Fork(ctx context.Context, sandboxID string, count int) (*SandboxForkResponse, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if count < 1 || count > 4 {
		return nil, nil, errors.New("sandboxes: fork count must be between 1 and 4")
	}
	body := struct {
		Count int `json:"count"`
	}{count}
	req, err := s.client.NewRequest(ctx, http.MethodPost, fmt.Sprintf("%s/%s/fork", sandboxesBasePath, sandboxID), body)
	if err != nil {
		return nil, nil, err
	}
	if key := idempotencyKeyFromContext(ctx); key != "" {
		req.Header.Set(sandboxIdempotencyKeyHeader, key)
	}
	root := new(SandboxForkResponse)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root, resp, nil
}

func (s *SandboxesServiceOp) do(ctx context.Context, method, path string, body interface{}) (*Sandbox, *Response, error) {
	return s.doKeyed(ctx, method, path, body, "")
}

// doKeyed is do with an Idempotency-Key header when key is not empty.
func (s *SandboxesServiceOp) doKeyed(ctx context.Context, method, path string, body interface{}, key string) (*Sandbox, *Response, error) {
	req, err := s.client.NewRequest(ctx, method, path, body)
	if err != nil {
		return nil, nil, err
	}
	if key != "" {
		req.Header.Set(sandboxIdempotencyKeyHeader, key)
	}
	root := new(sandboxRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	if root.Sandbox == nil {
		return nil, resp, errors.New("sandboxes: the response did not include the sandbox")
	}
	return root.Sandbox, resp, nil
}

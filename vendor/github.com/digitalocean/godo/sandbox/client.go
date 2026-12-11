package sandbox

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"net/url"
	"os"
	"strings"

	"github.com/digitalocean/godo"
)

const (
	// DefaultTemplate is the template used when CreateParams.Template is empty.
	DefaultTemplate = "coding-base"
	// DefaultSize is the size slug used when CreateParams.Size is empty. It
	// must be an enabled size.
	DefaultSize = "mars-2vcpu-4gb"

	defaultAPIURL = "https://api.digitalocean.com"

	// triggerAPIURL is the Harness API host every trigger call goes to when
	// the API URL is the default. Triggers are the only calls that use the
	// Harness API, and they run in the mem1 region. The region is fixed: it
	// is not a Config field, a parameter or an option of any trigger call.
	triggerAPIURL = "https://api-mem1.digitalocean.com"
)

// Config configures a Client. The zero value reads everything from the
// environment.
type Config struct {
	// Token is a DigitalOcean API token. Defaults to DIGITALOCEAN_ACCESS_TOKEN,
	// then DIGITALOCEAN_TOKEN.
	Token string
	// APIURL is the API origin. Defaults to DIGITALOCEAN_API_URL, then
	// https://api.digitalocean.com. With the default, trigger calls go to the
	// mem1 Harness host https://api-mem1.digitalocean.com and everything else
	// to the default host. A custom URL serves every call, triggers included.
	// There is no region option: sandbox triggers always run in mem1.
	APIURL string
}

// Client creates and finds sandboxes.
type Client struct {
	// API is the underlying godo client, for anything this package does not cover.
	API *godo.Client

	// triggers serves the trigger calls. NewClient sets it to a client for the
	// mem1 Harness host when the API URL is the default. When nil (a custom API
	// URL, or a Client built by hand) trigger calls use API.
	triggers *godo.Client
}

// triggerAPI is the godo client for trigger calls.
func (c *Client) triggerAPI() *godo.Client {
	if c.triggers != nil {
		return c.triggers
	}
	return c.API
}

// NewClient returns a Client. A nil cfg reads the environment.
func NewClient(cfg *Config) (*Client, error) {
	if cfg == nil {
		cfg = &Config{}
	}
	token := strings.TrimSpace(cfg.Token)
	if token == "" {
		token = strings.TrimSpace(os.Getenv("DIGITALOCEAN_ACCESS_TOKEN"))
	}
	if token == "" {
		token = strings.TrimSpace(os.Getenv("DIGITALOCEAN_TOKEN"))
	}
	if token == "" {
		return nil, ErrNoToken
	}
	apiURL := cfg.APIURL
	if apiURL == "" {
		apiURL = os.Getenv("DIGITALOCEAN_API_URL")
	}
	api := godo.NewFromToken(token)
	var triggers *godo.Client
	if apiURL == "" || strings.TrimRight(apiURL, "/") == defaultAPIURL {
		// Default API URL: sandbox calls keep it, trigger calls use mem1.
		triggers = godo.NewFromToken(token)
		u, err := url.Parse(triggerAPIURL + "/")
		if err != nil {
			return nil, fmt.Errorf("sandbox: invalid trigger API URL: %w", err)
		}
		triggers.BaseURL = u
		triggers.UserAgent = "godo-sandbox " + triggers.UserAgent
	} else {
		u, err := url.Parse(strings.TrimRight(apiURL, "/") + "/")
		if err != nil {
			return nil, fmt.Errorf("sandbox: invalid API URL: %w", err)
		}
		api.BaseURL = u
	}
	api.UserAgent = "godo-sandbox " + api.UserAgent
	return &Client{API: api, triggers: triggers}, nil
}

// CreateParams are the options for Create. Every field is optional.
type CreateParams struct {
	// Template to create the sandbox from. Defaults to DefaultTemplate.
	Template string
	// Size slug. Defaults to DefaultSize.
	Size string
	// AllowInternetAccess false limits egress to the platform file-transfer
	// host. Nil leaves it unrestricted.
	AllowInternetAccess *bool
	// EnvVars are environment variables for the sandbox. The values are secrets.
	EnvVars map[string]string
	// Image is what to boot from: Coding or Named. The same as Template, which
	// it cannot be combined with.
	Image *Image
	// Egress is none, unrestricted or an empty host list: a bare sandbox has no
	// host allowlist. It cannot be combined with AllowInternetAccess.
	Egress Egress
	// Secrets are credentials as environment variables, like EnvVars. A Secret
	// bound to hosts is refused.
	Secrets map[string]Secret
	// RestoreFromSnapshotID starts the sandbox from a COMPLETE snapshot of your
	// team. Size must match the snapshot's source sandbox (set it if the source
	// did not use the default) and EnvVars must be empty.
	RestoreFromSnapshotID string
	// Mounts are Spaces/S3 FUSE mounts attached before Create returns. At most
	// 8, and they cannot be combined with RestoreFromSnapshotID. Each Path must
	// be a plain absolute path below /workspace. The keys are never returned.
	Mounts []godo.SandboxMount
	// Network sets egress allow lists and an optional customer VPC at create
	// time. It needs at least one of AllowHosts, AllowIPs or VPCUUID, and it
	// cannot be combined with AllowInternetAccess false.
	Network *godo.SandboxNetwork
	// WorkspaceID attaches a persistent workspace (see CreateWorkspace) that
	// is available: its files appear under /workspace and outlive the sandbox.
	// It cannot be combined with RestoreFromSnapshotID or Mounts.
	WorkspaceID string
	// IngressPorts are guest ports the sandbox may publish as preview URLs
	// (see GetPreviewURL). Empty or omitted takes DefaultPreviewPorts; a
	// non-empty list replaces them. At most 5, each 1024–65535, no
	// duplicates. Platform ports are refused. Fixed for the life of the
	// sandbox.
	IngressPorts []int64
	// IdempotencyKey makes a retried Create safe: within 24 hours the same key
	// and params return the first sandbox, and the same key with different params
	// fails with 422 idempotency_key_reused. Up to 255 printable ASCII
	// characters. When empty, Create sends a new random key, the same one on
	// every retry of that call. To retry across calls or processes, set your own.
	IdempotencyKey string
	// MaxTimeoutSeconds is the optional lifetime of the sandbox in whole
	// seconds (60 to 86400), counted from when it becomes ready. When the
	// deadline passes, the sandbox is deleted, whether running or paused.
	MaxTimeoutSeconds *int32
}

// Create creates a sandbox. It returns once the sandbox is running. A nil
// params uses the defaults.
func (c *Client) Create(ctx context.Context, params *CreateParams) (*Sandbox, error) {
	if params == nil {
		params = &CreateParams{}
	}
	template, size := params.Template, params.Size
	allowInternet, envVars := params.AllowInternetAccess, params.EnvVars
	if params.Image != nil {
		name, err := params.Image.resolve()
		if err != nil {
			return nil, err
		}
		if template != "" {
			return nil, errors.New("sandbox: set Image or Template, not both")
		}
		template = name
	}
	if params.Egress.isSet() {
		if allowInternet != nil {
			return nil, errors.New("sandbox: set Egress or AllowInternetAccess, not both")
		}
		open, err := params.Egress.internetAccess()
		if err != nil {
			return nil, err
		}
		allowInternet = &open
	}
	if len(params.Secrets) > 0 {
		plain, err := secretsToEnv(params.Secrets)
		if err != nil {
			return nil, err
		}
		envVars = make(map[string]string, len(params.EnvVars)+len(plain))
		for k, v := range params.EnvVars {
			envVars[k] = v
		}
		for k, v := range plain {
			if _, dup := envVars[k]; dup {
				return nil, fmt.Errorf("sandbox: %s is in both Secrets and EnvVars", k)
			}
			envVars[k] = v
		}
	}
	restore := params.RestoreFromSnapshotID != ""
	if restore && len(envVars) > 0 {
		return nil, errors.New("sandbox: EnvVars must be empty when restoring: the snapshot keeps its environment")
	}
	// The API still wants a template when restoring.
	if template == "" {
		template = DefaultTemplate
	}
	if strings.TrimSpace(template) == "" {
		return nil, errors.New("sandbox: Template must not be blank")
	}
	if size == "" {
		size = DefaultSize
	}
	if params.WorkspaceID != "" {
		if restore {
			return nil, errors.New("sandbox: WorkspaceID cannot be combined with RestoreFromSnapshotID")
		}
		if len(params.Mounts) > 0 {
			return nil, errors.New("sandbox: WorkspaceID cannot be combined with Mounts")
		}
	}
	if len(params.Mounts) > 0 {
		if restore {
			return nil, errors.New("sandbox: Mounts cannot be combined with RestoreFromSnapshotID")
		}
		if err := checkMounts(params.Mounts); err != nil {
			return nil, err
		}
	}
	if n := params.Network; n != nil {
		if len(n.AllowHosts) == 0 && len(n.AllowIPs) == 0 && n.VPCUUID == "" {
			return nil, errors.New("sandbox: Network needs at least one of AllowHosts, AllowIPs or VPCUUID")
		}
		if allowInternet != nil && !*allowInternet {
			return nil, errors.New("sandbox: no internet access (AllowInternetAccess false or Egress none) cannot be combined with Network")
		}
	}
	if len(params.IngressPorts) > 0 {
		if err := checkIngressPorts(params.IngressPorts); err != nil {
			return nil, err
		}
	}
	info, _, err := c.API.Sandboxes.Create(ctx, &godo.SandboxCreateRequest{
		Template:              template,
		SizeSlug:              size,
		AllowInternetAccess:   allowInternet,
		EnvVars:               envVars,
		RestoreFromSnapshotID: params.RestoreFromSnapshotID,
		Mounts:                params.Mounts,
		Network:               params.Network,
		WorkspaceID:           params.WorkspaceID,
		IngressPorts:          params.IngressPorts,
		IdempotencyKey:        params.IdempotencyKey,
		MaxTimeoutSeconds:     params.MaxTimeoutSeconds,
	})
	if err != nil {
		return nil, err
	}
	return newSandbox(c, *info), nil
}

// Get fetches a sandbox by ID. When sb.HasAgent() is true, sb.AsAgent() gives
// the AgentSandbox, built from the same response with no further request.
func (c *Client) Get(ctx context.Context, id string) (*Sandbox, error) {
	info, _, err := c.API.Sandboxes.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return newSandbox(c, *info), nil
}

// Files returns the Files of the sandbox with the given ID, without fetching
// the sandbox. Use it when you already have the ID and only move files.
func (c *Client) Files(sandboxID string) *Files {
	return &Files{client: c, sandboxID: sandboxID}
}

// Connect fetches a sandbox by ID and resumes it if it is paused. Like Get, it
// returns a *Sandbox: use AsAgent when HasAgent is true.
func (c *Client) Connect(ctx context.Context, id string) (*Sandbox, error) {
	sb, err := c.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if sb.Info.State == godo.SandboxStatePaused {
		if err := sb.Resume(ctx); err != nil {
			return nil, err
		}
	}
	return sb, nil
}

// Kill deletes a sandbox by ID. It reports false, with no error, when the
// sandbox does not exist.
func (c *Client) Kill(ctx context.Context, id string) (bool, error) {
	if _, err := c.API.Sandboxes.Delete(ctx, id); err != nil {
		if IsNotFound(err) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Pause pauses a sandbox by ID.
func (c *Client) Pause(ctx context.Context, id string) (*Sandbox, error) {
	info, _, err := c.API.Sandboxes.Pause(ctx, id)
	if err != nil {
		return nil, err
	}
	return newSandbox(c, *info), nil
}

// ListParams are the options for List. Every field is optional.
type ListParams struct {
	// State returns only sandboxes in this state.
	State godo.SandboxState
	// Limit is the page size.
	Limit int
	// NextToken resumes after the NextToken of an earlier Paginator.
	NextToken string
}

// List lists the team's sandboxes. Nothing is fetched until you read a page.
func (c *Client) List(params *ListParams) *Paginator {
	if params == nil {
		params = &ListParams{}
	}
	return &Paginator{client: c, params: *params, token: params.NextToken}
}

// Paginator reads sandboxes one page at a time with NextItems, or all of them
// with All.
type Paginator struct {
	client  *Client
	params  ListParams
	token   string
	started bool
}

// HasNext reports whether another page may exist: true until a page came back
// without a next-page token.
func (p *Paginator) HasNext() bool { return !p.started || p.token != "" }

// NextToken is the token that resumes after the last page read. Empty on the
// last page.
func (p *Paginator) NextToken() string { return p.token }

// NextItems reads the next page.
func (p *Paginator) NextItems(ctx context.Context) ([]*Sandbox, error) {
	if !p.HasNext() {
		return nil, errors.New("sandbox: no more sandboxes to list")
	}
	list, _, err := p.client.API.Sandboxes.List(ctx, &godo.SandboxListOptions{
		State:     p.params.State,
		PageSize:  p.params.Limit,
		PageToken: p.token,
	})
	if err != nil {
		return nil, err
	}
	p.started = true
	p.token = list.NextPageToken
	out := make([]*Sandbox, len(list.Sandboxes))
	for i := range list.Sandboxes {
		out[i] = newSandbox(p.client, list.Sandboxes[i])
	}
	return out, nil
}

// All yields every remaining sandbox, fetching pages as it goes. A failed page
// is yielded as the error, and the sequence ends.
//
//	for sb, err := range c.List(nil).All(ctx) { ... }
func (p *Paginator) All(ctx context.Context) iter.Seq2[*Sandbox, error] {
	return func(yield func(*Sandbox, error) bool) {
		for p.HasNext() {
			page, err := p.NextItems(ctx)
			if err != nil {
				yield(nil, err)
				return
			}
			for _, sb := range page {
				if !yield(sb, nil) {
					return
				}
			}
		}
	}
}

// checkMounts rejects a mount the API would refuse, before any request is sent.
func checkMounts(mounts []godo.SandboxMount) error {
	if len(mounts) > 8 {
		return errors.New("sandbox: at most 8 Mounts")
	}
	for i, m := range mounts {
		where := fmt.Sprintf("sandbox: Mounts[%d]", i)
		if !strings.HasPrefix(m.Path, "/workspace/") || strings.Contains(m.Path, "..") {
			return fmt.Errorf("%s: Path must be a plain absolute path below /workspace", where)
		}
		if strings.TrimSpace(m.Bucket) == "" || strings.Contains(m.Bucket, "/") {
			return fmt.Errorf("%s: Bucket must be a bucket name only", where)
		}
		if !strings.HasPrefix(m.Endpoint, "https://") {
			return fmt.Errorf("%s: Endpoint must be an https:// URL", where)
		}
		if m.AccessKey == "" || m.SecretKey == "" {
			return fmt.Errorf("%s: AccessKey and SecretKey are required", where)
		}
	}
	return nil
}

// WithIdempotencyKey returns a context that makes Sandbox.Fork and
// Sandbox.Rollback send key as the Idempotency-Key header. Use one key per
// logical call and reuse it on every retry of that call. See
// godo.WithIdempotencyKey.
func WithIdempotencyKey(ctx context.Context, key string) context.Context {
	return godo.WithIdempotencyKey(ctx, key)
}

package sandbox

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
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
)

// Config configures a Client. The zero value reads everything from the
// environment.
type Config struct {
	// Token is a DigitalOcean API token. Defaults to DIGITALOCEAN_ACCESS_TOKEN.
	Token string
	// APIURL is the API origin. Defaults to DIGITALOCEAN_API_URL, then
	// https://api.digitalocean.com.
	APIURL string
}

// Client creates and finds sandboxes.
type Client struct {
	// API is the underlying godo client, for anything this package does not cover.
	API *godo.Client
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
		return nil, ErrNoToken
	}
	apiURL := cfg.APIURL
	if apiURL == "" {
		apiURL = os.Getenv("DIGITALOCEAN_API_URL")
	}
	api := godo.NewFromToken(token)
	if apiURL != "" && apiURL != defaultAPIURL {
		u, err := url.Parse(strings.TrimRight(apiURL, "/") + "/")
		if err != nil {
			return nil, fmt.Errorf("sandbox: invalid API URL: %w", err)
		}
		api.BaseURL = u
	}
	api.UserAgent = "godo-sandbox " + api.UserAgent
	return &Client{API: api}, nil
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
	// Name is unique per team among sandboxes that are creating, running or
	// paused, ignoring case: 1 to 64 letters, digits, '-', '.' or '_',
	// starting and ending with a letter or digit, never in UUID form. A taken
	// name fails with an error IsNameConflict matches; GetOrCreate returns the
	// holder instead.
	Name string
	// Labels are key-value labels to find the sandbox by (see ListParams). At
	// most 50; keys are 1 to 63 letters, digits, '-', '.' or '_', starting and
	// ending with a letter or digit; values are up to 255 characters with no
	// control characters.
	Labels map[string]string
}

// Create creates a sandbox. It returns once the sandbox is running. A nil
// params uses the defaults.
func (c *Client) Create(ctx context.Context, params *CreateParams) (*Sandbox, error) {
	if params == nil {
		params = &CreateParams{}
	}
	template, size := params.Template, params.Size
	restore := params.RestoreFromSnapshotID != ""
	if restore && len(params.EnvVars) > 0 {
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
		if params.AllowInternetAccess != nil && !*params.AllowInternetAccess {
			return nil, errors.New("sandbox: AllowInternetAccess false cannot be combined with Network")
		}
	}
	if len(params.IngressPorts) > 0 {
		if err := checkIngressPorts(params.IngressPorts); err != nil {
			return nil, err
		}
	}
	if params.Name != "" {
		if err := checkName(params.Name); err != nil {
			return nil, err
		}
	}
	if err := checkLabels(params.Labels); err != nil {
		return nil, err
	}
	info, _, err := c.API.Sandboxes.Create(ctx, &godo.SandboxCreateRequest{
		Template:              template,
		SizeSlug:              size,
		AllowInternetAccess:   params.AllowInternetAccess,
		EnvVars:               params.EnvVars,
		RestoreFromSnapshotID: params.RestoreFromSnapshotID,
		Mounts:                params.Mounts,
		Network:               params.Network,
		WorkspaceID:           params.WorkspaceID,
		IngressPorts:          params.IngressPorts,
		Name:                  params.Name,
		Labels:                params.Labels,
	})
	if err != nil {
		return nil, err
	}
	return newSandbox(c, *info), nil
}

// Get fetches a sandbox by ID.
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

// Connect fetches a sandbox by ID and resumes it if it is paused.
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
	// Name returns only the sandbox with this name, ignoring case.
	Name string
	// Labels returns only sandboxes that have every one of these labels,
	// matched exactly and case-sensitively.
	Labels map[string]string
	// Template returns only sandboxes created from this template.
	Template string
	// Limit is the page size.
	Limit int
	// NextToken resumes after the NextToken of an earlier Paginator.
	NextToken string
}

// List lists the team's sandboxes, newest first. Nothing is fetched until you
// read a page. Every page is read with the same filters.
func (c *Client) List(params *ListParams) *Paginator {
	if params == nil {
		params = &ListParams{}
	}
	p := *params
	p.Labels = maps.Clone(params.Labels)
	return &Paginator{client: c, params: p, token: params.NextToken}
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
		Name:      p.params.Name,
		Labels:    p.params.Labels,
		Template:  p.params.Template,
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

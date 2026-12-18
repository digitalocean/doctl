package godo

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
)

// AccountService is an interface for interfacing with the Account
// endpoints of the DigitalOcean API
// See: https://docs.digitalocean.com/reference/api/api-reference/#tag/Account
type AccountService interface {
	Get(context.Context) (*Account, *Response, error)
	ResourceLimits(context.Context, *ResourceLimitsListOptions) ([]ResourceLimit, *Response, error)
}

// AccountServiceOp handles communication with the Account related methods of
// the DigitalOcean API.
type AccountServiceOp struct {
	client *Client
}

var _ AccountService = &AccountServiceOp{}

// Account represents a DigitalOcean Account
type Account struct {
	DropletLimit    int       `json:"droplet_limit,omitempty"`
	FloatingIPLimit int       `json:"floating_ip_limit,omitempty"`
	ReservedIPLimit int       `json:"reserved_ip_limit,omitempty"`
	VolumeLimit     int       `json:"volume_limit,omitempty"`
	Email           string    `json:"email,omitempty"`
	Name            string    `json:"name,omitempty"`
	UUID            string    `json:"uuid,omitempty"`
	EmailVerified   bool      `json:"email_verified,omitempty"`
	Status          string    `json:"status,omitempty"`
	StatusMessage   string    `json:"status_message,omitempty"`
	IsTrial         bool      `json:"is_trial,omitempty"`
	Team            *TeamInfo `json:"team,omitempty"`
}

// TeamInfo contains information about the currently team context.
type TeamInfo struct {
	Name string `json:"name,omitempty"`
	UUID string `json:"uuid,omitempty"`
}

type accountRoot struct {
	Account *Account `json:"account"`
}

func (r Account) String() string {
	return Stringify(r)
}

// Get DigitalOcean account info
func (s *AccountServiceOp) Get(ctx context.Context) (*Account, *Response, error) {

	path := "v2/account"

	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}

	root := new(accountRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}

	return root.Account, resp, err
}

// ResourceLimit represents a single resource limit for a DigitalOcean account.
type ResourceLimit struct {
	Product  string `json:"product,omitempty"`
	Resource string `json:"resource,omitempty"`
	Limit    uint64 `json:"limit,omitempty"`
	Unit     string `json:"unit,omitempty"`
}

func (r ResourceLimit) String() string {
	return Stringify(r)
}

// UnmarshalJSON decodes a ResourceLimit, accepting limit as either a JSON
// number or a JSON string (as emitted by protojson for uint64 fields).
func (r *ResourceLimit) UnmarshalJSON(data []byte) error {
	type alias struct {
		Product  string          `json:"product"`
		Resource string          `json:"resource"`
		Limit    json.RawMessage `json:"limit"`
		Unit     string          `json:"unit"`
	}
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	r.Product = raw.Product
	r.Resource = raw.Resource
	r.Unit = raw.Unit

	if len(raw.Limit) == 0 || string(raw.Limit) == "null" {
		r.Limit = 0
		return nil
	}

	var limit uint64
	if err := json.Unmarshal(raw.Limit, &limit); err == nil {
		r.Limit = limit
		return nil
	}

	var limitStr string
	if err := json.Unmarshal(raw.Limit, &limitStr); err != nil {
		return fmt.Errorf("decoding resource limit: %w", err)
	}
	parsed, err := strconv.ParseUint(limitStr, 10, 64)
	if err != nil {
		return fmt.Errorf("parsing resource limit %q: %w", limitStr, err)
	}
	r.Limit = parsed
	return nil
}

// ResourceLimitsListOptions specifies optional parameters for AccountService.ResourceLimits.
type ResourceLimitsListOptions struct {
	Resources []string `url:"resources,omitempty"`
	ListOptions
}

type resourceLimitsRoot struct {
	ResourceLimits []ResourceLimit `json:"resource_limits"`
	Links          *Links          `json:"links"`
	Meta           *Meta           `json:"meta"`
}

// ResourceLimits lists the resource limits for the authenticated DigitalOcean account.
func (s *AccountServiceOp) ResourceLimits(ctx context.Context, opt *ResourceLimitsListOptions) ([]ResourceLimit, *Response, error) {
	path := "v2/account/resource_limits"
	path, err := addOptions(path, opt)
	if err != nil {
		return nil, nil, err
	}

	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}

	root := new(resourceLimitsRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	if root.Links != nil {
		resp.Links = root.Links
	}
	if root.Meta != nil {
		resp.Meta = root.Meta
	}

	return root.ResourceLimits, resp, nil
}

package godo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// SandboxIngressURLState is the publish state of a sandbox preview URL.
type SandboxIngressURLState string

const (
	// SandboxIngressURLStateUnspecified is the zero state.
	SandboxIngressURLStateUnspecified SandboxIngressURLState = "INGRESS_URL_STATE_UNSPECIFIED"
	// SandboxIngressURLStatePending means the URL is being published and does
	// not serve requests yet.
	SandboxIngressURLStatePending SandboxIngressURLState = "INGRESS_URL_STATE_PENDING"
	// SandboxIngressURLStateReady means the URL serves requests.
	SandboxIngressURLStateReady SandboxIngressURLState = "INGRESS_URL_STATE_READY"
)

// SandboxIngressURL is an HTTPS preview URL for one port of a sandbox.
type SandboxIngressURL struct {
	ID        string                 `json:"ingress_url_id"`
	SandboxID string                 `json:"sandbox_id"`
	Port      int64                  `json:"port"`
	URL       string                 `json:"url"`
	State     SandboxIngressURLState `json:"state"`
	CreatedAt Timestamp              `json:"created_at"`
}

type sandboxIngressURLRoot struct {
	IngressURL *SandboxIngressURL `json:"ingress_url"`
}

// GetIngress retrieves the HTTPS preview URL for one port of a running
// sandbox, publishing it on the first call. The port must be one of the
// sandbox's ingress_ports. Every call for the same port returns the same URL.
// Poll until State is SandboxIngressURLStateReady; there is no failed state.
func (s *SandboxesServiceOp) GetIngress(ctx context.Context, sandboxID string, port int64) (*SandboxIngressURL, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if port < 1024 || port > 65535 {
		return nil, nil, errors.New("sandboxes: port must be between 1024 and 65535")
	}

	q := url.Values{}
	q.Set("port", fmt.Sprintf("%d", port))
	path := fmt.Sprintf("%s/%s/ingress?%s", sandboxesBasePath, sandboxID, q.Encode())

	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	root := new(sandboxIngressURLRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	if root.IngressURL == nil {
		return nil, resp, errors.New("sandboxes: the response did not include the ingress URL")
	}
	return root.IngressURL, resp, nil
}

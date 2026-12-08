package sandbox

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/digitalocean/godo"
)

const (
	maxIngressPorts = 5
	minIngressPort  = 1024
	maxIngressPort  = 65535
)

// DefaultPreviewPorts are the guest ports used when CreateParams.IngressPorts
// is empty or omitted.
var DefaultPreviewPorts = []int64{8642, 8080, 9090, 8000, 9000}

// platformPorts are ports the platform uses inside the sandbox; they are
// refused as preview ports.
var platformPorts = map[int64]struct{}{
	4317: {}, 4318: {}, 8443: {}, 9100: {}, 9101: {}, 9119: {},
	18000: {}, 49983: {}, 50051: {},
}

// PreviewURL is an HTTPS preview URL for one port of a sandbox. Get one with
// Sandbox.GetPreviewURL or Client.GetPreviewURL, then call WaitUntilReady
// before relying on it.
type PreviewURL struct {
	client *Client

	// Info is the record as last returned by the API. Refresh updates it.
	Info godo.SandboxIngressURL
}

// ID is the preview URL ID.
func (p *PreviewURL) ID() string { return p.Info.ID }

// SandboxID is the ID of the sandbox the URL routes to.
func (p *PreviewURL) SandboxID() string { return p.Info.SandboxID }

// Port is the guest port the URL routes to.
func (p *PreviewURL) Port() int64 { return p.Info.Port }

// URL is the HTTPS preview URL.
func (p *PreviewURL) URL() string { return p.Info.URL }

// State is the publish state as last returned by the API. It can be stale:
// Refresh reads it again.
func (p *PreviewURL) State() godo.SandboxIngressURLState { return p.Info.State }

// Ready reports whether the URL serves requests, based on the last Info.
func (p *PreviewURL) Ready() bool {
	return p.Info.State == godo.SandboxIngressURLStateReady
}

// GetPreviewURL publishes (on the first call) and returns the HTTPS preview
// URL for port. The port must be one of the sandbox's ingress ports: the ones
// Create named, or DefaultPreviewPorts when it named none. Every call for the
// same port returns the same URL. Call WaitUntilReady before relying on it;
// there is no failed state.
func (s *Sandbox) GetPreviewURL(ctx context.Context, port int64) (*PreviewURL, error) {
	if err := checkIngressPort(port, "GetPreviewURL"); err != nil {
		return nil, err
	}
	return s.client.GetPreviewURL(ctx, s.Info.ID, port)
}

// GetPreviewURL publishes (on the first call) and returns the HTTPS preview
// URL for port of the sandbox with the given ID. Call WaitUntilReady before
// relying on it.
func (c *Client) GetPreviewURL(ctx context.Context, sandboxID string, port int64) (*PreviewURL, error) {
	if sandboxID == "" {
		return nil, errors.New("sandbox: sandbox id is required")
	}
	if err := checkIngressPort(port, "GetPreviewURL"); err != nil {
		return nil, err
	}
	info, _, err := c.API.Sandboxes.GetIngress(ctx, sandboxID, port)
	if err != nil {
		return nil, err
	}
	return &PreviewURL{client: c, Info: *info}, nil
}

// Refresh reads the preview URL again.
func (p *PreviewURL) Refresh(ctx context.Context) error {
	info, _, err := p.client.API.Sandboxes.GetIngress(ctx, p.Info.SandboxID, p.Info.Port)
	if err != nil {
		return err
	}
	p.Info = *info
	return nil
}

// WaitUntilReady polls until the preview URL is ready. There is no failed
// state: the platform retries until it is ready. Timeout defaults to 1 minute
// and PollInterval to 1 second; a shorter ctx deadline wins.
func (p *PreviewURL) WaitUntilReady(ctx context.Context, opts *WaitOptions) error {
	timeout, interval := time.Minute, time.Second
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
		if p.Ready() {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("sandbox: preview URL for port %d was not ready in time (last state %s): %w", p.Info.Port, p.Info.State, ctx.Err())
		case <-time.After(interval):
		}
		if err := p.Refresh(ctx); err != nil {
			if ctx.Err() != nil {
				return fmt.Errorf("sandbox: preview URL for port %d was not ready in time (last state %s): %w", p.Info.Port, p.Info.State, ctx.Err())
			}
			return err
		}
	}
}

func checkIngressPort(port int64, where string) error {
	if port < minIngressPort || port > maxIngressPort {
		return fmt.Errorf("sandbox: %s: port must be between %d and %d", where, minIngressPort, maxIngressPort)
	}
	if _, ok := platformPorts[port]; ok {
		return fmt.Errorf("sandbox: %s: port %d is reserved by the platform", where, port)
	}
	return nil
}

func checkIngressPorts(ports []int64) error {
	if len(ports) > maxIngressPorts {
		return fmt.Errorf("sandbox: at most %d IngressPorts", maxIngressPorts)
	}
	seen := make(map[int64]struct{}, len(ports))
	for i, port := range ports {
		where := fmt.Sprintf("IngressPorts[%d]", i)
		if err := checkIngressPort(port, where); err != nil {
			return err
		}
		if _, ok := seen[port]; ok {
			return fmt.Errorf("sandbox: %s: duplicate port %d", where, port)
		}
		seen[port] = struct{}{}
	}
	return nil
}

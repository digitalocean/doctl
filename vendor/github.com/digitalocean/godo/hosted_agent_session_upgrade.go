package godo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

const (
	hostedAgentSessionUpgradePath     = hostedAgentSessionByIDPath + "/upgrade"
	hostedAgentSessionUpgradeByIDPath = hostedAgentSessionByIDPath + "/upgrades/%s"
)

// HostedAgentSessionUpgradeWhen says when an upgrade is applied.
type HostedAgentSessionUpgradeWhen string

const (
	// HostedAgentSessionUpgradeWhenImmediate swaps the session's workload now.
	HostedAgentSessionUpgradeWhenImmediate HostedAgentSessionUpgradeWhen = "immediate"
	// HostedAgentSessionUpgradeWhenNextResume swaps on the session's next resume.
	HostedAgentSessionUpgradeWhenNextResume HostedAgentSessionUpgradeWhen = "next_resume"
)

// HostedAgentSessionUpgradeState is the lifecycle state of a session upgrade.
type HostedAgentSessionUpgradeState string

const (
	HostedAgentSessionUpgradeStatePending    HostedAgentSessionUpgradeState = "PENDING"
	HostedAgentSessionUpgradeStateRunning    HostedAgentSessionUpgradeState = "RUNNING"
	HostedAgentSessionUpgradeStateSucceeded  HostedAgentSessionUpgradeState = "SUCCEEDED"
	HostedAgentSessionUpgradeStateFailed     HostedAgentSessionUpgradeState = "FAILED"
	HostedAgentSessionUpgradeStateRolledBack HostedAgentSessionUpgradeState = "ROLLED_BACK"
)

// HostedAgentSessionUpgradeRequest is the body for UpgradeSession.
type HostedAgentSessionUpgradeRequest struct {
	ToConfigID string                        `json:"to_config_id"`
	When       HostedAgentSessionUpgradeWhen `json:"when,omitempty"`
	Force      bool                          `json:"force,omitempty"`
}

// HostedAgentSessionUpgrade describes one session upgrade (nest swap).
type HostedAgentSessionUpgrade struct {
	UpgradeID    string                         `json:"upgrade_id"`
	SessionID    string                         `json:"session_id"`
	TeamID       uint64                         `json:"team_id,omitempty"`
	FromConfigID string                         `json:"from_config_id,omitempty"`
	ToConfigID   string                         `json:"to_config_id,omitempty"`
	FromTemplate string                         `json:"from_template,omitempty"`
	ToTemplate   string                         `json:"to_template,omitempty"`
	SwapID       string                         `json:"swap_id,omitempty"`
	When         HostedAgentSessionUpgradeWhen  `json:"when,omitempty"`
	State        HostedAgentSessionUpgradeState `json:"state"`
	ErrorMessage string                         `json:"error_message,omitempty"`
	Force        bool                           `json:"force,omitempty"`
	CreatedAt    Timestamp                      `json:"created_at"`
	StartedAt    *Timestamp                     `json:"started_at,omitempty"`
	FinishedAt   *Timestamp                     `json:"finished_at,omitempty"`
}

type hostedAgentSessionUpgradeRoot struct {
	Upgrade *HostedAgentSessionUpgrade `json:"upgrade"`
}

// UpgradeSession starts an upgrade of the session's workload to the template of
// another config (a nest swap). When is empty the server applies its default
// (immediate). The returned upgrade can be polled with GetSessionUpgrade.
func (s *HostedAgentsServiceOp) UpgradeSession(ctx context.Context, sessionID string, upgrade *HostedAgentSessionUpgradeRequest) (*HostedAgentSessionUpgrade, *Response, error) {
	if sessionID == "" {
		return nil, nil, errors.New("hosted agents: session id is required")
	}
	if upgrade == nil || upgrade.ToConfigID == "" {
		return nil, nil, errors.New("hosted agents: to_config_id is required")
	}
	path := fmt.Sprintf(hostedAgentSessionUpgradePath, url.PathEscape(sessionID))
	req, err := s.client.NewRequest(ctx, http.MethodPost, path, upgrade)
	if err != nil {
		return nil, nil, err
	}
	root := new(hostedAgentSessionUpgradeRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	if root.Upgrade == nil {
		return nil, resp, errors.New("hosted agents: upgrade session returned no upgrade")
	}
	return root.Upgrade, resp, nil
}

// GetSessionUpgrade returns the status of a session upgrade.
func (s *HostedAgentsServiceOp) GetSessionUpgrade(ctx context.Context, sessionID, upgradeID string) (*HostedAgentSessionUpgrade, *Response, error) {
	if sessionID == "" {
		return nil, nil, errors.New("hosted agents: session id is required")
	}
	if upgradeID == "" {
		return nil, nil, errors.New("hosted agents: upgrade id is required")
	}
	path := fmt.Sprintf(hostedAgentSessionUpgradeByIDPath, url.PathEscape(sessionID), url.PathEscape(upgradeID))
	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}
	root := new(hostedAgentSessionUpgradeRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	if root.Upgrade == nil {
		return nil, resp, errors.New("hosted agents: get session upgrade returned no upgrade")
	}
	return root.Upgrade, resp, nil
}

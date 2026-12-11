package sandbox

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/digitalocean/godo"
)

// PermissionAction is what a tool call that matches a rule gets.
type PermissionAction string

// The actions a rule or a default can take.
const (
	Allow PermissionAction = "allow"
	Ask   PermissionAction = "ask"
	Deny  PermissionAction = "deny"
)

// ToolRule matches a tool call: a tool name such as "file.read", or a tool
// with a pattern such as Bash("git *").
type ToolRule struct {
	Tool  string
	Match map[string]string
}

// Tool is a rule that matches every call of the named tool.
func Tool(name string) ToolRule { return ToolRule{Tool: name} }

// Bash is a rule for the bash tool that matches the command against a glob.
func Bash(pattern string) ToolRule {
	return ToolRule{Tool: "bash", Match: map[string]string{"command": pattern}}
}

// Permissions says what an agent may do: a default, and rules that allow, ask
// or deny a tool. The platform takes the last matching rule, so rules go out
// as allow, then ask, then deny: a deny always beats an allow.
type Permissions struct {
	// Default is what a call that matches no rule gets. The platform
	// defaults to Ask.
	Default PermissionAction
	Allow   []ToolRule
	Ask     []ToolRule
	Deny    []ToolRule
}

// manifest returns the manifest "permissions" block, for the harness manifest
// of a trigger. That platform takes the last matching rule, so rules go out as
// allow, then ask, then deny.
func (p *Permissions) manifest() (map[string]any, error) {
	rules, err := p.rules(Allow, Ask, Deny)
	if err != nil {
		return nil, err
	}
	out := map[string]any{}
	if p.Default != "" {
		out["default"] = string(p.Default)
	}
	if len(rules) > 0 {
		list := make([]map[string]any, len(rules))
		for i, r := range rules {
			list[i] = map[string]any{"tool": r.Tool, "action": r.Action}
			if len(r.Match) > 0 {
				list[i]["match"] = r.Match
			}
		}
		out["rules"] = list
	}
	return out, nil
}

// agent returns the permissions of a sandbox's agent. The sandbox API applies
// the first rule that matches, so rules go out as deny, then ask, then allow:
// a deny always beats an allow.
func (p *Permissions) agent() (*godo.SandboxAgentPermissions, error) {
	rules, err := p.rules(Deny, Ask, Allow)
	if err != nil {
		return nil, err
	}
	return &godo.SandboxAgentPermissions{Default: string(p.Default), Rules: rules}, nil
}

// rules validates the permissions and returns the rules, the groups in the
// given order.
func (p *Permissions) rules(order ...PermissionAction) ([]godo.SandboxAgentPermissionRule, error) {
	switch p.Default {
	case "", Allow, Ask, Deny:
	default:
		return nil, fmt.Errorf("sandbox: Permissions.Default must be %q, %q or %q", Allow, Ask, Deny)
	}
	groups := map[PermissionAction][]ToolRule{Allow: p.Allow, Ask: p.Ask, Deny: p.Deny}
	var rules []godo.SandboxAgentPermissionRule
	for _, action := range order {
		for _, r := range groups[action] {
			if strings.TrimSpace(r.Tool) == "" {
				return nil, fmt.Errorf("sandbox: a %s rule needs a tool name", action)
			}
			for k, v := range r.Match {
				if strings.TrimSpace(v) == "" {
					return nil, fmt.Errorf("sandbox: the %s pattern of a %s rule must not be empty", k, action)
				}
			}
			rules = append(rules, godo.SandboxAgentPermissionRule{Tool: r.Tool, Match: r.Match, Action: string(action)})
		}
	}
	return rules, nil
}

// Secret is a credential. A plain Secret{Value: v} becomes an environment
// variable in the sandbox. With URL, CreateAgent gives the agent a placeholder
// and the sandbox's egress proxy sends the real value only on requests to that
// https:// URL. URL works on an agent only: a bare sandbox refuses it. Hosts
// has no home in either API and is refused with an *UnsupportedError.
type Secret struct {
	Value string
	Hosts []string
	URL   string
}

// secretsToEnv returns the secrets as plain name and value pairs.
func secretsToEnv(secrets map[string]Secret) (map[string]string, error) {
	out := make(map[string]string, len(secrets))
	for name, s := range secrets {
		if s.Value == "" {
			return nil, fmt.Errorf("sandbox: secret %q has no value", name)
		}
		if len(s.Hosts) > 0 || s.URL != "" {
			return nil, unsupported("a secret bound to hosts (%s) is not supported yet: pass its value as a plain secret", name)
		}
		out[name] = s.Value
	}
	return out, nil
}

// Egress says where a sandbox may connect. The zero value leaves the platform
// default. Build one with EgressNone, EgressUnrestricted, EgressHosts or
// EgressAllow.
type Egress struct {
	mode  string // "", "none", "unrestricted" or "allow"
	hosts []string
	ips   []string
}

// EgressNone blocks every connection.
func EgressNone() Egress { return Egress{mode: "none"} }

// EgressUnrestricted blocks nothing.
func EgressUnrestricted() Egress { return Egress{mode: "unrestricted"} }

// EgressHosts allows only the given hosts. No hosts blocks everything.
func EgressHosts(hosts ...string) Egress { return Egress{mode: "allow", hosts: hosts} }

// EgressAllow allows the given hosts and exact IP addresses.
func EgressAllow(hosts, ips []string) Egress { return Egress{mode: "allow", hosts: hosts, ips: ips} }

func (e Egress) isSet() bool { return e.mode != "" }

// manifest returns the manifest "egress" value.
func (e Egress) manifest() (any, error) {
	for _, h := range append(append([]string{}, e.hosts...), e.ips...) {
		if strings.TrimSpace(h) == "" {
			return nil, errors.New("sandbox: egress hosts and IPs must not be empty")
		}
	}
	switch {
	case e.mode == "none" || e.mode == "unrestricted":
		return e.mode, nil
	case len(e.ips) == 0:
		return append([]string{}, e.hosts...), nil
	default:
		return map[string]any{"allow_hosts": append([]string{}, e.hosts...), "allow_ips": e.ips}, nil
	}
}

// create returns the create-time form of the egress: the all-or-nothing
// switch, or an allow list.
func (e Egress) create() (allowInternet *bool, network *godo.SandboxNetwork, err error) {
	if _, err := e.manifest(); err != nil {
		return nil, nil, err
	}
	yes, no := true, false
	switch {
	case e.mode == "unrestricted":
		return &yes, nil, nil
	case e.mode == "none", e.mode == "allow" && len(e.hosts) == 0 && len(e.ips) == 0:
		return &no, nil, nil
	case e.mode == "allow":
		return nil, &godo.SandboxNetwork{AllowHosts: append([]string{}, e.hosts...), AllowIPs: append([]string{}, e.ips...)}, nil
	}
	return nil, nil, nil
}

// internetAccess returns the all-or-nothing form a bare sandbox takes.
func (e Egress) internetAccess() (bool, error) {
	switch {
	case e.mode == "none", e.mode == "allow" && len(e.hosts) == 0 && len(e.ips) == 0:
		return false, nil
	case e.mode == "unrestricted":
		return true, nil
	}
	return false, unsupported("a bare sandbox supports egress none, unrestricted or no hosts only, because the sandbox API has no host allowlist: create it with an agent for host allowlists")
}

// TriggerOutput says where a trigger's result goes when a run finishes.
type TriggerOutput = godo.HostedAgentTriggerOutputWrite

// Email delivers a trigger's result by email.
func Email(address string) TriggerOutput {
	return TriggerOutput{Mode: godo.HostedAgentTriggerOutputModeEmail, Email: address}
}

// Slack delivers a trigger's result to a Slack incoming webhook URL.
func Slack(webhookURL string) TriggerOutput {
	return TriggerOutput{
		Mode:  godo.HostedAgentTriggerOutputModeSlack,
		Slack: &godo.HostedAgentTriggerSlackOutputWrite{WebhookURL: webhookURL},
	}
}

func checkOutput(o TriggerOutput) error {
	switch {
	case o.Mode == godo.HostedAgentTriggerOutputModeEmail && strings.TrimSpace(o.Email) == "":
		return errors.New("sandbox: Email: the address must not be empty")
	case o.Mode == godo.HostedAgentTriggerOutputModeSlack && (o.Slack == nil || strings.TrimSpace(o.Slack.WebhookURL) == ""):
		return errors.New("sandbox: Slack: the webhook URL must not be empty")
	}
	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

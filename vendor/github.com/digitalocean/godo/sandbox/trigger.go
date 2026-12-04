package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/digitalocean/godo"
)

// TriggerParams are the options for Client.Trigger, Client.CronTrigger and
// AgentSandbox.Trigger. Set Cron (a schedule) or Webhook, not both.
type TriggerParams struct {
	// Name is team-unique.
	Name string
	// Prompt is sent on each run.
	Prompt string
	// Output delivers each run's result: Email(...) or Slack(...). The zero
	// value delivers nothing.
	Output TriggerOutput

	// Cron is a cron expression, read in Timezone, such as "0 9 * * 1-5".
	Cron string
	// Timezone is an IANA time zone. Defaults to "UTC".
	Timezone string
	// Webhook runs the agent when an external system posts to the trigger's
	// URL: "github", "gitlab" or "custom". The signing secret is in the
	// response's WebhookSecret, and is shown only once.
	Webhook godo.HostedAgentWebhookProviderKey

	// Agent is the agent each run starts, in a fresh session. Client.Trigger
	// only: set Agent or Manifest. AgentSandbox.Trigger binds its own session.
	Agent *Agent
	// Manifest is a whole agent manifest, as YAML or JSON, for the fresh
	// session of each run. Client.Trigger only.
	Manifest []byte

	// Pause pauses the session before binding the trigger to it. A bound
	// session must be paused when a run fires. AgentSandbox.Trigger only.
	Pause bool
}

// Trigger runs an agent on a schedule or from a webhook, in a fresh session
// for each run. Describe the agent with Agent or a full Manifest.
//
// A trigger's sessions get no managed inference key, so the agent must bring
// its own: put it in Agent.Secrets (or the manifest's secrets). To run an
// existing session on a schedule instead, use AgentSandbox.Trigger.
func (c *Client) Trigger(ctx context.Context, p *TriggerParams) (*godo.HostedAgentTriggerCreateResponse, error) {
	if p == nil {
		return nil, errors.New("sandbox: TriggerParams is required")
	}
	if p.Pause {
		return nil, errors.New("sandbox: Trigger: Pause only applies to a trigger bound to a session")
	}
	if err := p.check(); err != nil {
		return nil, err
	}
	if (p.Agent == nil) == (len(p.Manifest) == 0) {
		return nil, errors.New("sandbox: Trigger: set Agent or Manifest, the agent each run starts. To use an existing session, call AgentSandbox.Trigger")
	}
	ap := AgentParams{Agent: p.Agent, Manifest: p.Manifest}
	manifest, err := ap.manifest()
	if err != nil {
		return nil, err
	}
	req := p.request()
	req.SessionMode = godo.HostedAgentTriggerSessionModeFresh
	req.SessionTemplate = string(manifest)
	return c.createTrigger(ctx, req)
}

// CronTrigger is Trigger with a schedule: the expression is read in
// p.Timezone. An empty p.Name gets a generated one, because the API needs a
// unique name.
func (c *Client) CronTrigger(ctx context.Context, expr string, p *TriggerParams) (*godo.HostedAgentTriggerCreateResponse, error) {
	if p == nil {
		return nil, errors.New("sandbox: TriggerParams is required")
	}
	q := *p
	q.Cron = expr
	if q.Name == "" {
		var b [4]byte
		_, _ = rand.Read(b[:])
		q.Name = "cron-" + hex.EncodeToString(b[:])
	}
	return c.Trigger(ctx, &q)
}

// Trigger runs this session's agent on a schedule or from a webhook. The
// trigger is bound to this session: each run resumes it, so the agent keeps
// its files and history. A bound session must be paused when a run fires and
// is best treated as dedicated to the trigger, because messaging it or any call
// that resumes it wakes it. Set Pause to pause the session first. The harness
// API: the sandbox API has no triggers.
func (b *AgentSandbox) Trigger(ctx context.Context, p *TriggerParams) (*godo.HostedAgentTriggerCreateResponse, error) {
	if p == nil {
		return nil, errors.New("sandbox: TriggerParams is required")
	}
	if p.Agent != nil || len(p.Manifest) > 0 {
		return nil, errors.New("sandbox: AgentSandbox.Trigger runs this session: leave Agent and Manifest unset")
	}
	if err := p.check(); err != nil {
		return nil, err
	}
	if p.Pause {
		if err := b.Agent.Pause(ctx); err != nil { // the trigger needs the session paused, not just its sandbox
			return nil, err
		}
	}
	req := p.request()
	req.SessionMode = godo.HostedAgentTriggerSessionModeReuse
	req.BoundSessionID = b.Info.SessionID
	return b.client.createTrigger(ctx, req)
}

// check validates a trigger request before anything is sent.
func (p *TriggerParams) check() error {
	if strings.TrimSpace(p.Name) == "" {
		return errors.New("sandbox: Trigger: Name is required")
	}
	if strings.TrimSpace(p.Prompt) == "" {
		return errors.New("sandbox: Trigger: Prompt is required")
	}
	if (p.Cron == "") == (p.Webhook == "") {
		return errors.New("sandbox: Trigger: set Cron (a schedule) or Webhook (github, gitlab or custom), not both or neither")
	}
	if p.Cron != "" && strings.TrimSpace(p.Cron) == "" {
		return errors.New("sandbox: Trigger: Cron must not be blank")
	}
	switch p.Webhook {
	case "", godo.HostedAgentWebhookProviderGitHub, godo.HostedAgentWebhookProviderGitLab, godo.HostedAgentWebhookProviderCustom:
	default:
		return errors.New(`sandbox: Trigger: Webhook must be "github", "gitlab" or "custom"`)
	}
	return checkOutput(p.Output)
}

// request builds the part of the create request both entry points share.
func (p *TriggerParams) request() *godo.HostedAgentTriggerCreateRequest {
	req := &godo.HostedAgentTriggerCreateRequest{Name: p.Name, PromptTemplate: p.Prompt, Output: p.Output}
	if req.Output.Mode == "" {
		req.Output.Mode = godo.HostedAgentTriggerOutputModeNone
	}
	if p.Webhook != "" {
		req.Kind = godo.HostedAgentTriggerKindWebhook
		req.Webhook = &godo.HostedAgentCreateWebhookConfig{Provider: p.Webhook}
		return req
	}
	req.Kind = godo.HostedAgentTriggerKindCron
	tz := p.Timezone
	if tz == "" {
		tz = "UTC"
	}
	req.Cron = &godo.HostedAgentCreateCronConfig{CronExpr: p.Cron, Timezone: tz}
	return req
}

func (c *Client) createTrigger(ctx context.Context, req *godo.HostedAgentTriggerCreateRequest) (*godo.HostedAgentTriggerCreateResponse, error) {
	out, _, err := c.API.HostedAgentTriggers.Create(ctx, req)
	return out, err
}

package sandbox

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"

	"github.com/digitalocean/godo"
)

// Trigger is a created trigger: a schedule or a webhook that runs an agent.
// Client.Trigger, Client.CronTrigger and AgentSandbox.Trigger return it, and
// Client.GetTrigger and Client.TriggerForSandbox look one up. Its methods call
// the harness triggers API.
type Trigger struct {
	// ID is the trigger id.
	ID string
	// Name is the team-unique name.
	Name string
	// Kind is "cron" or "webhook".
	Kind godo.HostedAgentTriggerKind
	// Status is "active" or "paused".
	Status godo.HostedAgentTriggerStatus
	// URL is the webhook URL a sender posts to. Empty for a cron trigger.
	URL string
	// Secret is the webhook signing secret. It is shown only when the trigger
	// is created and when RotateSecret issues a new one: a trigger you look up
	// has none. Empty for a cron trigger.
	Secret string
	// Info is the latest record the API returned.
	Info *godo.HostedAgentTrigger

	client *Client
}

// TriggerUpdate is a partial update: only the fields you set change. The kind
// and the webhook provider cannot change.
type TriggerUpdate struct {
	Name string
	// Prompt replaces the prompt sent on each run.
	Prompt string
	// Cron replaces the schedule of a cron trigger. Timezone defaults to the
	// trigger's current one.
	Cron     string
	Timezone string
}

// TriggerExecutionsParams filters Trigger.Executions.
type TriggerExecutionsParams struct {
	// Status keeps only executions in this state.
	Status godo.HostedAgentTriggerExecutionStatus
	// PageSize is the page size. 0 uses the API default.
	PageSize int
}

// RotateOptions are the options for Trigger.RotateSecret. GracePeriodSeconds
// nil keeps the old secret valid for the API default (5 minutes); a pointer to
// 0 retires it now.
type RotateOptions = godo.HostedAgentTriggerRotateSecretOptions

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
	// returned Trigger's Secret, and is shown only once.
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
func (c *Client) Trigger(ctx context.Context, p *TriggerParams) (*Trigger, error) {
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
func (c *Client) CronTrigger(ctx context.Context, expr string, p *TriggerParams) (*Trigger, error) {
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
func (b *AgentSandbox) Trigger(ctx context.Context, p *TriggerParams) (*Trigger, error) {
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
	req.BoundSessionID = b.Info.ID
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

func (c *Client) createTrigger(ctx context.Context, req *godo.HostedAgentTriggerCreateRequest) (*Trigger, error) {
	out, _, err := c.triggerAPI().HostedAgentTriggers.Create(ctx, req)
	if err != nil {
		return nil, err
	}
	if out == nil || out.Trigger == nil {
		return nil, errors.New("sandbox: the API response did not include the trigger")
	}
	t := &Trigger{client: c, Secret: out.WebhookSecret}
	t.apply(out.Trigger)
	if t.Kind == godo.HostedAgentTriggerKindWebhook && (t.URL == "" || t.Secret == "") {
		return t, errors.New("sandbox: the API response did not include the webhook URL and secret")
	}
	return t, nil
}

// apply copies a record the API returned into the handle. The webhook secret
// is kept: the API returns it only once.
func (t *Trigger) apply(info *godo.HostedAgentTrigger) {
	t.Info = info
	t.ID, t.Name, t.Kind, t.Status = info.TriggerID, info.Name, info.Kind, info.Status
	t.URL = ""
	if info.Webhook != nil {
		t.URL = info.Webhook.WebhookURL
	}
}

// Setup is the text to configure the sender: the payload URL and the secret.
// Empty for a cron trigger, or for a trigger that no longer has its secret.
func (t *Trigger) Setup() string {
	if t.URL == "" || t.Secret == "" {
		return ""
	}
	provider := "webhook"
	if t.Info != nil && t.Info.Webhook != nil && t.Info.Webhook.Provider != "" {
		provider = string(t.Info.Webhook.Provider) + " webhook"
	}
	return "Configure a " + provider + ":\n  Payload URL: " + t.URL + "\n  Secret:      " + t.Secret + "   (shown only now; rotate it if lost)"
}

// GetTrigger returns a trigger by id. It has no Secret.
func (c *Client) GetTrigger(ctx context.Context, id string) (*Trigger, error) {
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("sandbox: GetTrigger: id is required")
	}
	info, _, err := c.triggerAPI().HostedAgentTriggers.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	t := &Trigger{client: c}
	t.apply(info)
	return t, nil
}

// TriggerForSandbox returns the trigger bound to an agent session, or one
// whose runs created it. sessionID is the session id (AgentSandbox.Info.SessionID).
// It is a not-found error (sandbox.IsNotFound) when the session has none.
func (c *Client) TriggerForSandbox(ctx context.Context, sessionID string) (*Trigger, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("sandbox: TriggerForSandbox: session id is required")
	}
	info, _, err := c.triggerAPI().HostedAgentTriggers.GetBySession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	t := &Trigger{client: c}
	t.apply(info)
	return t, nil
}

// BoundTrigger returns the trigger bound to this session. See TriggerForSandbox.
func (b *AgentSandbox) BoundTrigger(ctx context.Context) (*Trigger, error) {
	return b.client.TriggerForSandbox(ctx, b.Info.ID)
}

// Refresh reloads the record. The Secret is kept.
func (t *Trigger) Refresh(ctx context.Context) error {
	info, _, err := t.client.triggerAPI().HostedAgentTriggers.Get(ctx, t.ID)
	if err != nil {
		return err
	}
	t.apply(info)
	return nil
}

// Update changes the fields you set.
func (t *Trigger) Update(ctx context.Context, u *TriggerUpdate) error {
	if u == nil {
		return errors.New("sandbox: Trigger.Update: TriggerUpdate is required")
	}
	req := &godo.HostedAgentTriggerUpdateRequest{Name: u.Name, PromptTemplate: u.Prompt}
	if u.Cron != "" || u.Timezone != "" {
		if t.Kind != godo.HostedAgentTriggerKindCron {
			return errors.New("sandbox: Trigger.Update: Cron and Timezone apply to a cron trigger only")
		}
		cron := &godo.HostedAgentCreateCronConfig{CronExpr: u.Cron, Timezone: u.Timezone}
		if t.Info != nil && t.Info.Cron != nil {
			if cron.CronExpr == "" {
				cron.CronExpr = t.Info.Cron.CronExpr
			}
			if cron.Timezone == "" {
				cron.Timezone = t.Info.Cron.Timezone
			}
		}
		if cron.Timezone == "" {
			cron.Timezone = "UTC"
		}
		req.Cron = cron
	}
	if *req == (godo.HostedAgentTriggerUpdateRequest{}) {
		return errors.New("sandbox: Trigger.Update: set at least one field")
	}
	return t.update(ctx, req)
}

// Pause stops the trigger firing. A paused trigger does not replay what it missed.
func (t *Trigger) Pause(ctx context.Context) error {
	return t.update(ctx, &godo.HostedAgentTriggerUpdateRequest{Status: godo.HostedAgentTriggerStatusPaused})
}

// Resume starts a paused trigger again.
func (t *Trigger) Resume(ctx context.Context) error {
	return t.update(ctx, &godo.HostedAgentTriggerUpdateRequest{Status: godo.HostedAgentTriggerStatusActive})
}

func (t *Trigger) update(ctx context.Context, req *godo.HostedAgentTriggerUpdateRequest) error {
	info, _, err := t.client.triggerAPI().HostedAgentTriggers.Update(ctx, t.ID, req)
	if err != nil {
		return err
	}
	t.apply(info)
	return nil
}

// RotateSecret issues a new webhook secret, stores it in t.Secret and returns
// the response (which says when the old secret stops working). A cron trigger
// is a conflict error from the API.
func (t *Trigger) RotateSecret(ctx context.Context, opt *RotateOptions) (*godo.HostedAgentTriggerRotateSecretResponse, error) {
	out, _, err := t.client.triggerAPI().HostedAgentTriggers.RotateSecret(ctx, t.ID, opt)
	if err != nil {
		return nil, err
	}
	t.Secret = out.WebhookSecret
	return out, nil
}

// Delete deletes the trigger. A trigger bound to a session only unbinds it: the
// session stays.
func (t *Trigger) Delete(ctx context.Context) error {
	_, err := t.client.triggerAPI().HostedAgentTriggers.Delete(ctx, t.ID)
	return err
}

// Executions lists the trigger's executions, one per firing. Nothing is
// fetched until you read a page.
func (t *Trigger) Executions(p *TriggerExecutionsParams) *Pages[godo.HostedAgentTriggerExecution] {
	if p == nil {
		p = &TriggerExecutionsParams{}
	}
	return &Pages[godo.HostedAgentTriggerExecution]{fetch: func(ctx context.Context, token string) ([]godo.HostedAgentTriggerExecution, string, error) {
		out, _, err := t.client.triggerAPI().HostedAgentTriggers.ListExecutions(ctx, t.ID, &godo.HostedAgentTriggerExecutionListOptions{
			PageSize: p.PageSize, PageToken: token, Status: p.Status,
		})
		if err != nil {
			return nil, "", err
		}
		return out.Executions, out.NextPageToken, nil
	}}
}

// Execution returns one execution: its status, failure reason, payload, output and session id.
func (t *Trigger) Execution(ctx context.Context, id string) (*godo.HostedAgentTriggerExecution, error) {
	out, _, err := t.client.triggerAPI().HostedAgentTriggers.GetExecution(ctx, t.ID, id)
	return out, err
}

// CancelExecution cancels an execution. A fresh session is deleted; a bound
// session is only paused, and its current turn may still finish. Do not cancel
// a turn the trigger started: that fails the execution.
func (t *Trigger) CancelExecution(ctx context.Context, id string) (*godo.HostedAgentTriggerExecution, error) {
	out, _, err := t.client.triggerAPI().HostedAgentTriggers.Cancel(ctx, t.ID, id, nil)
	return out, err
}

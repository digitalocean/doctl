package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/digitalocean/godo"
)

// modelEnvVar is the agent environment variable that holds the model.
const modelEnvVar = "HARNESS_INFERENCE_MODEL"

// Agent describes the agent to run in a session: the harness, its model and
// its environment. It is the options form of a manifest.
type Agent struct {
	// Harness is the agent: "opencode", "claude-code", "codex" and so on.
	// "sandbox" and "none" run no agent and are refused.
	Harness string
	// Model is set as HARNESS_INFERENCE_MODEL in the agent's environment.
	Model string
	// Env are environment variables for the agent and its sandbox.
	Env map[string]string
	// Secrets are credentials for the agent, such as a model key. They are
	// not logged and not in the saved config.
	Secrets map[string]string
	// Permissions are the tool rules.
	Permissions *Permissions
}

// AgentParams are the options for Client.CreateAgent. Set Agent or Manifest,
// not both.
type AgentParams struct {
	// Agent is the agent to run.
	Agent *Agent
	// Manifest is a whole agent manifest, as YAML or JSON. It must name an
	// agent (harness: opencode and so on). Image, Egress and Secrets belong in
	// it, so they cannot be set alongside it.
	Manifest []byte

	// Name is the session name, unique among the team's live sessions.
	Name string
	// NoWait returns as soon as the session is allocated, without waiting for
	// it to be ready.
	NoWait bool
	// Wait sets how long to wait for the session to be ready (Timeout defaults
	// to 10 minutes) and how often to poll it.
	Wait *WaitOptions
	// ManageModelAccessKey mints the agent's DigitalOcean inference key. Nil
	// means true: set it to false to bring your own.
	ManageModelAccessKey *bool

	// Image is what the agent's sandbox boots from. Only Coding and Named work.
	Image *Image
	// Egress is where the sandbox may connect.
	Egress Egress
	// Secrets are credentials for the sandbox and agent, added to Agent.Secrets.
	// A Secret bound to hosts is refused.
	Secrets map[string]Secret
}

// CreateAgent creates an agent session and returns once it is ready. It
// calls the harness API (POST /v2/harness-runtime/sessions) and returns an
// AgentSandbox. A session that fails or is not ready in time is destroyed
// before the error returns.
func (c *Client) CreateAgent(ctx context.Context, params *AgentParams) (*AgentSandbox, error) {
	if params == nil {
		return nil, errors.New("sandbox: AgentParams is required")
	}
	manifest, err := params.manifest()
	if err != nil {
		return nil, err
	}
	managed := params.ManageModelAccessKey == nil || *params.ManageModelAccessKey
	info, _, err := c.API.HostedAgents.CreateSessionFromManifest(ctx, manifest, &godo.HostedAgentManifestCreateOptions{
		Name:                 params.Name,
		ManageModelAccessKey: managed,
	})
	if err != nil {
		return nil, err
	}
	box := newAgentSandbox(c, *info)
	box.ownsConfig = true
	if !params.NoWait {
		if err := box.Agent.WaitUntilReady(ctx, params.Wait); err != nil {
			// The caller never gets the box, so clean up here.
			_ = box.Agent.Destroy(context.WithoutCancel(ctx))
			return nil, err
		}
	}
	return box, nil
}

// GetSession fetches an agent session by session ID through the harness API.
func (c *Client) GetSession(ctx context.Context, sessionID string) (*AgentSandbox, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("sandbox: session ID is required")
	}
	info, _, err := c.API.HostedAgents.GetSession(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return newAgentSandbox(c, *info), nil
}

// ListSessionsParams are the options for ListSessions. Every field is optional.
type ListSessionsParams struct {
	// Status returns only sessions in this status.
	Status godo.HostedAgentSessionStatus
	// Name returns only sessions whose name matches.
	Name string
	// Limit is the page size.
	Limit int
	// NextToken resumes after the NextToken of an earlier Pages.
	NextToken string
}

// ListSessions lists the team's agent sessions through the harness API.
// Nothing is fetched until you read a page.
func (c *Client) ListSessions(params *ListSessionsParams) *Pages[*AgentSandbox] {
	if params == nil {
		params = &ListSessionsParams{}
	}
	p := *params
	return &Pages[*AgentSandbox]{
		token: p.NextToken,
		fetch: func(ctx context.Context, token string) ([]*AgentSandbox, string, error) {
			list, _, err := c.API.HostedAgents.ListSessions(ctx, &godo.HostedAgentSessionListOptions{
				Status: p.Status, Name: p.Name, PageSize: p.Limit, PageToken: token,
			})
			if err != nil {
				return nil, "", err
			}
			out := make([]*AgentSandbox, len(list.Sessions))
			for i := range list.Sessions {
				out[i] = newAgentSandbox(c, list.Sessions[i])
			}
			return out, list.NextPageToken, nil
		},
	}
}

// manifest builds the YAML (JSON is YAML) the session is created from. It
// sends nothing: every check runs before the request.
func (p *AgentParams) manifest() ([]byte, error) {
	if (p.Agent == nil) == (len(p.Manifest) == 0) {
		return nil, errors.New("sandbox: set Agent or Manifest, not both or neither")
	}
	if p.Agent == nil {
		if p.Image != nil || p.Egress.isSet() || len(p.Secrets) > 0 {
			return nil, errors.New("sandbox: a Manifest holds the whole spec, so put Image, Egress and Secrets in it, or use Agent")
		}
		if err := checkManifest(p.Manifest); err != nil {
			return nil, err
		}
		return p.Manifest, nil
	}
	m, err := p.Agent.manifest()
	if err != nil {
		return nil, err
	}
	if p.Image != nil {
		name, err := p.Image.resolve()
		if err != nil {
			return nil, err
		}
		if name != "" {
			m["template"] = name
		}
	}
	if p.Egress.isSet() {
		if m["egress"], err = p.Egress.manifest(); err != nil {
			return nil, err
		}
	}
	if len(p.Secrets) > 0 {
		plain, err := secretsToEnv(p.Secrets)
		if err != nil {
			return nil, err
		}
		merged, _ := m["secrets"].(map[string]string)
		if merged == nil {
			merged = map[string]string{}
		}
		for _, name := range sortedKeys(plain) {
			if _, dup := merged[name]; dup {
				return nil, fmt.Errorf("sandbox: %s is in both Secrets and Agent.Secrets", name)
			}
			merged[name] = plain[name]
		}
		m["secrets"] = merged
	}
	return json.Marshal(m)
}

func (a *Agent) manifest() (map[string]any, error) {
	if strings.TrimSpace(a.Harness) == "" {
		return nil, errors.New("sandbox: Agent.Harness is required, such as \"opencode\"")
	}
	if err := requireAgent(a.Harness); err != nil {
		return nil, err
	}
	env := map[string]string{}
	for k, v := range a.Env {
		env[k] = v
	}
	if a.Model != "" {
		if _, dup := env[modelEnvVar]; dup {
			return nil, fmt.Errorf("sandbox: set Agent.Model or Agent.Env[%s], not both", modelEnvVar)
		}
		env[modelEnvVar] = a.Model
	}
	m := map[string]any{"harness": a.Harness}
	if len(env) > 0 {
		m["env"] = env
	}
	if len(a.Secrets) > 0 {
		m["secrets"] = copyStrings(a.Secrets)
	}
	if a.Permissions != nil {
		perms, err := a.Permissions.manifest()
		if err != nil {
			return nil, err
		}
		m["permissions"] = perms
	}
	return m, nil
}

func copyStrings(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

var (
	harnessLineRE = regexp.MustCompile(`(?m)^harness:\s*["']?([\w-]+)`)
	envelopeRE    = regexp.MustCompile(`(?m)^apiVersion:`)
)

// checkManifest refuses a manifest that names no agent, before any request.
func checkManifest(raw []byte) error {
	if envelopeRE.Match(raw) {
		return nil // the legacy envelope: the API reads the agent
	}
	var name string
	if trimmed := bytes.TrimSpace(raw); bytes.HasPrefix(trimmed, []byte("{")) {
		var obj struct {
			Harness string `json:"harness"`
		}
		if err := json.Unmarshal(trimmed, &obj); err != nil {
			return fmt.Errorf("sandbox: Manifest is not valid JSON or YAML: %w", err)
		}
		name = obj.Harness
	} else if m := harnessLineRE.FindSubmatch(raw); m != nil {
		name = string(m[1])
	}
	return requireAgent(name)
}

// requireAgent refuses the harness kinds that run no agent: those are a bare
// sandbox, which Create makes.
func requireAgent(harness string) error {
	if harness == "" || harness == "sandbox" || harness == "none" {
		return errors.New("sandbox: CreateAgent creates an agent session, so the manifest must name an agent, " +
			"such as `harness: opencode`. For a bare sandbox call Create")
	}
	return nil
}

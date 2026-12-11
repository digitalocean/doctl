package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// modelEnvVar is the agent environment variable that holds the model.
const modelEnvVar = "HARNESS_INFERENCE_MODEL"

// Agent describes the agent to run in a sandbox: the harness, its model and
// its environment. It is the options form of a manifest.
type Agent struct {
	// Harness is the agent: "opencode", "claude-code", "codex" and so on.
	// "sandbox" and "none" run no agent and are refused.
	Harness string
	// Model is a model id from the inference catalog. Empty uses the agent's
	// default.
	Model string
	// Env are environment variables for the sandbox. The API gives them to the
	// agent as secrets, so they are secret too.
	Env map[string]string
	// Secrets are credentials for the agent, such as a model key. A name cannot
	// also be in Env.
	Secrets map[string]string
	// Permissions are the tool rules.
	Permissions *Permissions
}

// AgentParams are the options for Client.CreateAgent. Set Agent or Manifest,
// not both.
type AgentParams struct {
	// Agent is the agent to run.
	Agent *Agent
	// Manifest is a whole flat agent manifest, as YAML or JSON. It must name an
	// agent (harness: claude-code and so on). It is split into the agent object
	// and the create fields; a key with no place there returns an
	// *UnsupportedError. Image, Egress and Secrets belong in it, so they cannot
	// be set alongside it.
	Manifest []byte

	// Name is refused: a sandbox has no name.
	Name string
	// NoWait returns as soon as the sandbox is created, without waiting for it
	// to be running. Create answers once the sandbox runs, so this rarely
	// matters.
	NoWait bool
	// Wait sets how long to wait for the sandbox to be running (Timeout
	// defaults to 2 minutes) and how often to poll it.
	Wait *WaitOptions
	// ManageModelAccessKey false is refused: the sandbox API has no managed
	// key to turn off. Bring your own with Agent.Secrets.
	ManageModelAccessKey *bool

	// Image is what the agent's sandbox boots from. Only Coding (the default,
	// "coding-" and the harness) and Named work. The template must carry the
	// agent.
	Image *Image
	// Egress is where the sandbox may connect: none, unrestricted, or a host
	// and IP allow list.
	Egress Egress
	// Secrets are credentials for the agent, added to Agent.Secrets. A Secret
	// with a URL is sent only to that URL. A Secret bound to hosts is refused.
	Secrets map[string]Secret
}

// CreateAgent creates a sandbox with an agent in it and returns once the
// sandbox is running. It calls the sandbox create route (POST /v2/sandboxes)
// with an agent object and returns an AgentSandbox. The sandbox ID is also the
// agent's session ID. The template defaults to "coding-" and the harness
// ("coding-claude-code"); set Image to use another one that carries the agent.
// A sandbox that is not running in time is deleted before the error returns.
//
// A Manifest is split into the agent object and the create fields (template,
// size_slug, env_vars, network, workspace_id, ingress_ports). A manifest key
// that has no place in the create request returns an *UnsupportedError that
// names it.
func (c *Client) CreateAgent(ctx context.Context, params *AgentParams) (*AgentSandbox, error) {
	if params == nil {
		return nil, errors.New("sandbox: AgentParams is required")
	}
	req, err := params.createRequest()
	if err != nil {
		return nil, err
	}
	info, _, err := c.API.Sandboxes.Create(ctx, req)
	if err != nil {
		return nil, err
	}
	box := newAgentSandbox(c, *info)
	if !params.NoWait {
		if err := box.WaitUntilRunning(ctx, params.Wait); err != nil {
			// The caller never gets the box, so clean up here.
			_, _ = c.API.Sandboxes.Delete(context.WithoutCancel(ctx), box.ID())
			return nil, err
		}
	}
	return box, nil
}

// GetSession fetches an agent sandbox by its ID, which is also its session ID,
// through the sandbox API. The sandbox may not have an agent: then the agent
// calls fail with a not-found error.
func (c *Client) GetSession(ctx context.Context, sessionID string) (*AgentSandbox, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("sandbox: session ID is required")
	}
	info, _, err := c.API.Sandboxes.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return newAgentSandbox(c, *info), nil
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

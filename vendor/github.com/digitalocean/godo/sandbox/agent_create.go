package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/digitalocean/godo"
	"gopkg.in/yaml.v3"
)

// agentTemplatePrefix starts the name of the template that carries an agent:
// "coding-claude-code" for harness "claude-code".
const agentTemplatePrefix = "coding-"

// createRequest builds the sandbox create request of CreateAgent. It
// sends nothing: every check runs before the request.
func (p *AgentParams) createRequest() (*godo.SandboxCreateRequest, error) {
	if (p.Agent == nil) == (len(p.Manifest) == 0) {
		return nil, errors.New("sandbox: set Agent or Manifest, not both or neither")
	}
	if p.Name != "" {
		return nil, unsupported("AgentParams.Name is not supported: a sandbox has no name")
	}
	if p.ManageModelAccessKey != nil && !*p.ManageModelAccessKey {
		return nil, unsupported("AgentParams.ManageModelAccessKey false is not supported: a sandbox agent has no managed key to turn off. Bring your own key with Agent.Secrets")
	}
	var req *godo.SandboxCreateRequest
	if p.Agent == nil {
		if p.Image != nil || p.Egress.isSet() || len(p.Secrets) > 0 {
			return nil, errors.New("sandbox: a Manifest holds the whole spec, so put Image, Egress and Secrets in it, or use Agent")
		}
		var err error
		if req, err = createFromManifest(p.Manifest); err != nil {
			return nil, err
		}
	} else {
		var err error
		if req, err = p.fromAgent(); err != nil {
			return nil, err
		}
	}
	if req.Template == "" {
		req.Template = agentTemplatePrefix + req.Agent.Harness
	}
	if req.SizeSlug == "" {
		req.SizeSlug = DefaultSize
	}
	for name := range req.Agent.Secrets {
		if _, dup := req.EnvVars[name]; dup {
			return nil, fmt.Errorf("sandbox: %s is in both the agent's secrets and its environment", name)
		}
	}
	return req, nil
}

func (p *AgentParams) fromAgent() (*godo.SandboxCreateRequest, error) {
	a := p.Agent
	if strings.TrimSpace(a.Harness) == "" {
		return nil, errors.New("sandbox: Agent.Harness is required, such as \"claude-code\"")
	}
	if err := requireAgent(a.Harness); err != nil {
		return nil, err
	}
	agent := &godo.SandboxAgent{Harness: a.Harness, Model: a.Model}
	req := &godo.SandboxCreateRequest{Agent: agent}
	if len(a.Env) > 0 {
		req.EnvVars = copyStrings(a.Env)
	}
	if len(a.Secrets) > 0 {
		agent.Secrets = map[string]godo.SandboxAgentSecret{}
		for name, v := range a.Secrets {
			agent.Secrets[name] = godo.SandboxAgentSecret{Value: v}
		}
	}
	if a.Permissions != nil {
		perms, err := a.Permissions.agent()
		if err != nil {
			return nil, err
		}
		agent.Permissions = perms
	}
	if p.Image != nil {
		name, err := p.Image.resolve()
		if err != nil {
			return nil, err
		}
		req.Template = name
	}
	if p.Egress.isSet() {
		var err error
		if req.AllowInternetAccess, req.Network, err = p.Egress.create(); err != nil {
			return nil, err
		}
	}
	for _, name := range sortedKeys(p.Secrets) {
		s := p.Secrets[name]
		switch {
		case s.Value == "":
			return nil, fmt.Errorf("sandbox: secret %q has no value", name)
		case len(s.Hosts) > 0:
			return nil, unsupported("a secret bound to hosts (%s) is not supported: bind it to one https:// URL instead", name)
		}
		if _, dup := agent.Secrets[name]; dup {
			return nil, fmt.Errorf("sandbox: %s is in both Secrets and Agent.Secrets", name)
		}
		if agent.Secrets == nil {
			agent.Secrets = map[string]godo.SandboxAgentSecret{}
		}
		agent.Secrets[name] = godo.SandboxAgentSecret{Value: s.Value, URL: s.URL}
	}
	return req, nil
}

// manifestKeyError is the error for a manifest key that has no home in the
// sandbox create request.
func manifestKeyError(key, why string) error {
	return unsupported("Manifest key %q is not supported: %s", key, why)
}

// manifestAgentKeys are the manifest keys that fill the create request's
// agent object. They keep their names.
var manifestAgentKeys = map[string]bool{
	"model": true, "permissions": true, "secrets": true, "framework": true, "inputs": true,
	"runtime_config": true, "openai_session_id": true, "system_prompt": true, "skills": true, "tools": true,
}

// manifestCreateKeys are the manifest keys that fill the other fields of the
// create request, with the field they fill.
var manifestCreateKeys = map[string]bool{
	"template": true, "size_slug": true, "env_vars": true, "env": true, "network": true,
	"workspace_id": true, "ingress_ports": true, "allow_internet_access": true, "egress": true,
}

// createFromManifest splits a flat agent manifest (YAML or JSON) into the
// create request: the agent object and the template, size_slug, env_vars,
// network, workspace_id and ingress_ports fields. "agent" is a name for
// "harness"; "env" is a name for "env_vars"; "egress" (none, unrestricted, a
// host list, or allow_hosts, allow_ips, vpc_uuid and subnet_uuid) fills
// allow_internet_access or network. A key with no home in the create request,
// and the legacy apiVersion envelope, return an *UnsupportedError naming it.
func createFromManifest(raw []byte) (*godo.SandboxCreateRequest, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("sandbox: Manifest is not valid JSON or YAML: %w", err)
	}
	if _, legacy := doc["apiVersion"]; legacy {
		return nil, manifestKeyError("apiVersion", "the legacy envelope manifest has no flat form here: write it flat, with harness, env, secrets and permissions at the top")
	}
	harness, err := manifestHarness(doc)
	if err != nil {
		return nil, err
	}
	agent := &godo.SandboxAgent{Harness: harness}
	req := &godo.SandboxCreateRequest{Agent: agent}

	keys := make([]string, 0, len(doc))
	for k := range doc {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch {
		case k == "harness" || k == "agent":
		case manifestAgentKeys[k] || manifestCreateKeys[k]:
		case k == "name":
			return nil, manifestKeyError(k, "a sandbox has no name")
		default:
			return nil, manifestKeyError(k, "the sandbox create request has no such field")
		}
	}
	// An agent key is decoded into the agent object, strictly.
	agentDoc := map[string]any{}
	for k := range manifestAgentKeys {
		if v, ok := doc[k]; ok && k != "secrets" {
			agentDoc[k] = v
		}
	}
	if len(agentDoc) > 0 {
		if err := decodeStrict(agentDoc, agent, ""); err != nil {
			return nil, err
		}
	}
	if sec, ok := doc["secrets"]; ok {
		if agent.Secrets, err = manifestSecrets(sec); err != nil {
			return nil, err
		}
	}
	createDoc := map[string]any{}
	for _, k := range []string{"template", "size_slug", "network", "workspace_id", "ingress_ports", "allow_internet_access"} {
		if v, ok := doc[k]; ok {
			createDoc[k] = v
		}
	}
	if len(createDoc) > 0 {
		if err := decodeStrict(createDoc, req, ""); err != nil {
			return nil, err
		}
	}
	_, hasEnv := doc["env"]
	_, hasEnvVars := doc["env_vars"]
	switch {
	case hasEnv && hasEnvVars:
		return nil, errors.New(`sandbox: Manifest: set "env" or "env_vars", not both`)
	case hasEnv:
		req.EnvVars, err = stringMap(doc["env"], "env")
	case hasEnvVars:
		req.EnvVars, err = stringMap(doc["env_vars"], "env_vars")
	}
	if err != nil {
		return nil, err
	}
	// The agent's model used to be an environment variable.
	if m, ok := req.EnvVars[modelEnvVar]; ok {
		if agent.Model != "" {
			return nil, fmt.Errorf("sandbox: Manifest: set model or env.%s, not both", modelEnvVar)
		}
		agent.Model = m
		delete(req.EnvVars, modelEnvVar)
		if len(req.EnvVars) == 0 {
			req.EnvVars = nil
		}
	}
	if eg, ok := doc["egress"]; ok {
		if req.AllowInternetAccess != nil || req.Network != nil {
			return nil, errors.New(`sandbox: Manifest: set "egress" or "network" and "allow_internet_access", not both`)
		}
		if err := manifestEgress(eg, req); err != nil {
			return nil, err
		}
	}
	return req, nil
}

func manifestHarness(doc map[string]any) (string, error) {
	h, hasH := doc["harness"]
	a, hasA := doc["agent"]
	if hasH && hasA {
		return "", errors.New(`sandbox: Manifest: set "harness" or "agent", not both; they are the same key`)
	}
	v := h
	if hasA {
		v = a
	}
	name, ok := v.(string)
	if !ok && v != nil {
		return "", errors.New(`sandbox: Manifest: "harness" must be the name of an agent, such as "claude-code"`)
	}
	if err := requireAgent(strings.TrimSpace(name)); err != nil {
		return "", err
	}
	return strings.TrimSpace(name), nil
}

// manifestSecrets reads the secrets of a manifest: a map of name to value, a
// map of name to an object (value, url, scheme, oauth), or a list of objects
// that carry a name.
func manifestSecrets(raw any) (map[string]godo.SandboxAgentSecret, error) {
	out := map[string]godo.SandboxAgentSecret{}
	add := func(name string, v any) error {
		if name == "" {
			return errors.New("sandbox: Manifest: a secret needs a name")
		}
		var s godo.SandboxAgentSecret
		switch t := v.(type) {
		case string:
			s.Value = t
		case map[string]any:
			if err := decodeStrict(t, &s, "secrets."+name); err != nil {
				return err
			}
		default:
			return fmt.Errorf("sandbox: Manifest: secrets.%s must be a value or an object", name)
		}
		out[name] = s
		return nil
	}
	switch t := raw.(type) {
	case nil:
	case map[string]any:
		for _, name := range sortedKeys(t) {
			if err := add(name, t[name]); err != nil {
				return nil, err
			}
		}
	case []any:
		for i, item := range t {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("sandbox: Manifest: secrets[%d] must be an object", i)
			}
			name, _ := m["name"].(string)
			rest := map[string]any{}
			for k, v := range m {
				if k != "name" {
					rest[k] = v
				}
			}
			if err := add(name, rest); err != nil {
				return nil, err
			}
		}
	default:
		return nil, errors.New("sandbox: Manifest: secrets must be a map or a list")
	}
	return out, nil
}

func manifestEgress(raw any, req *godo.SandboxCreateRequest) error {
	yes, no := true, false
	switch t := raw.(type) {
	case string:
		switch t {
		case "unrestricted":
			req.AllowInternetAccess = &yes
		case "none":
			req.AllowInternetAccess = &no
		default:
			return fmt.Errorf(`sandbox: Manifest: egress must be "none", "unrestricted", a host list or an object (got %q)`, t)
		}
	case []any:
		hosts, err := stringList(t, "egress")
		if err != nil {
			return err
		}
		if len(hosts) == 0 {
			req.AllowInternetAccess = &no
		} else {
			req.Network = &godo.SandboxNetwork{AllowHosts: hosts}
		}
	case map[string]any:
		var n godo.SandboxNetwork
		if err := decodeStrict(t, &n, "egress"); err != nil {
			return err
		}
		if len(n.AllowHosts) == 0 && len(n.AllowIPs) == 0 && n.VPCUUID == "" {
			req.AllowInternetAccess = &no
		} else {
			req.Network = &n
		}
	default:
		return errors.New(`sandbox: Manifest: egress must be "none", "unrestricted", a host list or an object`)
	}
	return nil
}

// decodeStrict decodes a parsed YAML value into out and refuses a key that out
// has no field for, as an *UnsupportedError naming the key.
func decodeStrict(doc map[string]any, out any, path string) error {
	b, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("sandbox: Manifest: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		if key, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			key = strings.Trim(key, `"`)
			if path != "" {
				key = path + "." + key
			}
			return manifestKeyError(key, "the sandbox create request has no such field")
		}
		return fmt.Errorf("sandbox: Manifest: %w", err)
	}
	return nil
}

func stringMap(raw any, name string) (map[string]string, error) {
	switch t := raw.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		out := make(map[string]string, len(t))
		for k, v := range t {
			s, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("sandbox: Manifest: %s.%s must be a string", name, k)
			}
			out[k] = s
		}
		return out, nil
	}
	return nil, fmt.Errorf("sandbox: Manifest: %s must be a map of strings", name)
}

func stringList(items []any, name string) ([]string, error) {
	out := make([]string, 0, len(items))
	for i, v := range items {
		s, ok := v.(string)
		if !ok || strings.TrimSpace(s) == "" {
			return nil, fmt.Errorf("sandbox: Manifest: %s[%d] must be a non-empty string", name, i)
		}
		out = append(out, s)
	}
	return out, nil
}

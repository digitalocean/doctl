/*
Copyright 2026 The Doctl Authors All rights reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/digitalocean/godo"
	"github.com/digitalocean/godo/sandbox"
	"sigs.k8s.io/yaml"
)

// A session that runs an agent is created with POST /v2/sandboxes and the
// `agent` object. The manifest is split into that object and the other create
// fields. A manifest key with no home in the create body is an error that names
// the key: nothing is dropped silently.

// sandboxAgentTemplatePrefix starts the name of the template that carries an
// agent: "coding-claude-code" for harness "claude-code".
const sandboxAgentTemplatePrefix = "coding-"

// manifestAgentKeys fill the create body's agent object under the same name.
var manifestAgentKeys = map[string]bool{
	"model": true, "permissions": true, "framework": true, "inputs": true,
	"runtime_config": true, "openai_session_id": true, "system_prompt": true, "skills": true, "tools": true,
}

// manifestCreateKeys fill the other fields of the create body.
var manifestCreateKeys = map[string]bool{
	"template": true, "size_slug": true, "network": true, "workspace_id": true,
	"ingress_ports": true, "allow_internet_access": true,
}

// manifestKeyHome says why a manifest key that the create body has no field
// for cannot be sent.
var manifestKeyHome = map[string]string{
	"name":      "a sandbox has no name; it is addressed by its ID. Drop `name` (or --name)",
	"repos":     "the sandbox create body has no repository list, so --gh-repo and `repos` cannot clone for you. Clone from the session with `" + agentCLI + " exec`, or ask the agent to",
	"keep_warm": "the sandbox create body has no keep_warm field",
}

func manifestKeyErr(key, why string) error {
	return fmt.Errorf("manifest key %q is not supported on a sandbox agent: %s", key, why)
}

// sandboxCreateFromManifest builds the POST /v2/sandboxes body for a flat
// agent manifest (JSON or YAML, ${VAR} already expanded). openAISessionID is
// the id of the OpenAI Agents session doctl made for harness codex-agentapi.
func sandboxCreateFromManifest(raw []byte, openAISessionID string) (*godo.SandboxCreateRequest, error) {
	j, err := yaml.YAMLToJSON(raw)
	if err != nil {
		return nil, fmt.Errorf("manifest is not valid YAML or JSON: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(j, &doc); err != nil || doc == nil {
		return nil, errors.New("manifest must be a mapping")
	}
	if _, legacy := doc["apiVersion"]; legacy {
		return nil, manifestKeyErr("apiVersion", "the legacy apiVersion/kind/metadata/spec envelope has no sandbox form. Write the manifest flat, with harness, env, secrets and permissions at the top")
	}
	harness, err := manifestHarnessName(doc)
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
		case k == "harness" || k == "agent" || k == "secrets" || k == "env" || k == "env_vars" || k == "egress":
		case k == "config":
			// codex-agentapi's create-session body is the agent's runtime_config.
			if _, dup := doc["runtime_config"]; dup {
				return nil, errors.New(`manifest: set "config" or "runtime_config", not both`)
			}
		case manifestAgentKeys[k] || manifestCreateKeys[k]:
		default:
			why, ok := manifestKeyHome[k]
			if !ok {
				why = "the sandbox create request has no such field"
			}
			return nil, manifestKeyErr(k, why)
		}
	}

	agentDoc := map[string]any{}
	for k := range manifestAgentKeys {
		if v, ok := doc[k]; ok {
			agentDoc[k] = v
		}
	}
	if v, ok := doc["config"]; ok {
		agentDoc["runtime_config"] = v
	}
	if len(agentDoc) > 0 {
		if err := decodeManifestStrict(agentDoc, agent, ""); err != nil {
			return nil, err
		}
	}
	if sec, ok := doc["secrets"]; ok {
		if agent.Secrets, err = manifestAgentSecrets(sec); err != nil {
			return nil, err
		}
	}
	createDoc := map[string]any{}
	for k := range manifestCreateKeys {
		if v, ok := doc[k]; ok {
			createDoc[k] = v
		}
	}
	if len(createDoc) > 0 {
		if err := decodeManifestStrict(createDoc, req, ""); err != nil {
			return nil, err
		}
	}

	_, hasEnv := doc["env"]
	_, hasEnvVars := doc["env_vars"]
	switch {
	case hasEnv && hasEnvVars:
		return nil, errors.New(`manifest: set "env" or "env_vars", not both`)
	case hasEnv:
		req.EnvVars, err = manifestStringMap(doc["env"], "env")
	case hasEnvVars:
		req.EnvVars, err = manifestStringMap(doc["env_vars"], "env_vars")
	}
	if err != nil {
		return nil, err
	}
	// The agent's model used to be an environment variable.
	if m, ok := req.EnvVars[harnessInferenceModelEnv]; ok {
		if agent.Model != "" {
			return nil, fmt.Errorf("manifest: set model or env.%s, not both", harnessInferenceModelEnv)
		}
		agent.Model = m
		delete(req.EnvVars, harnessInferenceModelEnv)
		if len(req.EnvVars) == 0 {
			req.EnvVars = nil
		}
	}
	if eg, ok := doc["egress"]; ok {
		if req.AllowInternetAccess != nil || req.Network != nil {
			return nil, errors.New(`manifest: set "egress" or "network" and "allow_internet_access", not both`)
		}
		if err := manifestEgressToRequest(eg, req); err != nil {
			return nil, err
		}
	}
	if openAISessionID != "" {
		agent.OpenAISessionID = openAISessionID
	}

	if req.Template == "" {
		req.Template = sandboxAgentTemplatePrefix + agent.Harness
	}
	if req.SizeSlug == "" {
		req.SizeSlug = sandbox.DefaultSize
	}
	for name := range agent.Secrets {
		if _, dup := req.EnvVars[name]; dup {
			return nil, fmt.Errorf("manifest: %s is in both secrets and env", name)
		}
	}
	return req, nil
}

func manifestHarnessName(doc map[string]any) (string, error) {
	h, hasH := doc["harness"]
	a, hasA := doc["agent"]
	if hasH && hasA {
		return "", errors.New(`manifest: set "harness" or "agent", not both; they are the same key`)
	}
	v := h
	if hasA {
		v = a
	}
	name, ok := v.(string)
	if !ok || strings.TrimSpace(name) == "" {
		return "", errors.New(`manifest: "harness" must be the name of an agent, such as "claude-code"`)
	}
	return strings.TrimSpace(name), nil
}

// manifestAgentSecrets reads the secrets of a manifest: a map of name to
// value, a map of name to an object (value, url, scheme, oauth), or a list of
// objects that carry a name.
func manifestAgentSecrets(raw any) (map[string]godo.SandboxAgentSecret, error) {
	out := map[string]godo.SandboxAgentSecret{}
	add := func(name string, v any) error {
		if name == "" {
			return errors.New("manifest: a secret needs a name")
		}
		var s godo.SandboxAgentSecret
		switch t := v.(type) {
		case string:
			s.Value = t
		case map[string]any:
			if err := decodeManifestStrict(t, &s, "secrets."+name); err != nil {
				return err
			}
		default:
			return fmt.Errorf("manifest: secrets.%s must be a value or an object", name)
		}
		out[name] = s
		return nil
	}
	switch t := raw.(type) {
	case nil:
	case map[string]any:
		names := make([]string, 0, len(t))
		for n := range t {
			names = append(names, n)
		}
		sort.Strings(names)
		for _, name := range names {
			if err := add(name, t[name]); err != nil {
				return nil, err
			}
		}
	case []any:
		for i, item := range t {
			m, ok := item.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("manifest: secrets[%d] must be an object", i)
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
		return nil, errors.New("manifest: secrets must be a map or a list")
	}
	return out, nil
}

// manifestEgressToRequest maps `egress` (none, unrestricted, a host list, or an
// object) onto allow_internet_access or network.
func manifestEgressToRequest(raw any, req *godo.SandboxCreateRequest) error {
	yes, no := true, false
	switch t := raw.(type) {
	case string:
		switch t {
		case "unrestricted":
			req.AllowInternetAccess = &yes
		case "none":
			req.AllowInternetAccess = &no
		default:
			return fmt.Errorf(`manifest: egress must be "none", "unrestricted", a host list or an object (got %q)`, t)
		}
	case []any:
		hosts := make([]string, 0, len(t))
		for i, v := range t {
			s, ok := v.(string)
			if !ok || strings.TrimSpace(s) == "" {
				return fmt.Errorf("manifest: egress[%d] must be a non-empty string", i)
			}
			hosts = append(hosts, s)
		}
		if len(hosts) == 0 {
			req.AllowInternetAccess = &no
		} else {
			req.Network = &godo.SandboxNetwork{AllowHosts: hosts}
		}
	case map[string]any:
		var n godo.SandboxNetwork
		if err := decodeManifestStrict(t, &n, "egress"); err != nil {
			return err
		}
		if len(n.AllowHosts) == 0 && len(n.AllowIPs) == 0 && n.VPCUUID == "" {
			req.AllowInternetAccess = &no
		} else {
			req.Network = &n
		}
	default:
		return errors.New(`manifest: egress must be "none", "unrestricted", a host list or an object`)
	}
	return nil
}

// decodeManifestStrict decodes a parsed manifest value into out and refuses a
// key that out has no field for, naming the key.
func decodeManifestStrict(doc map[string]any, out any, path string) error {
	b, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("manifest: %w", err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(out); err != nil {
		if key, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
			key = strings.Trim(key, `"`)
			if path != "" {
				key = path + "." + key
			}
			return manifestKeyErr(key, "the sandbox create request has no such field")
		}
		return fmt.Errorf("manifest: %w", err)
	}
	return nil
}

func manifestStringMap(raw any, name string) (map[string]string, error) {
	switch t := raw.(type) {
	case nil:
		return nil, nil
	case map[string]any:
		out := make(map[string]string, len(t))
		for k, v := range t {
			s, ok := v.(string)
			if !ok {
				return nil, fmt.Errorf("manifest: %s.%s must be a string", name, k)
			}
			out[k] = s
		}
		return out, nil
	}
	return nil, fmt.Errorf("manifest: %s must be a map of strings", name)
}

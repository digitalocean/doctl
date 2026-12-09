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
	"fmt"
	"sort"
	"strings"

	"github.com/digitalocean/doctl"
	yaml "gopkg.in/yaml.v2"
)

// A tenant secret has no standalone API: its value only ever exists as a
// write-only `value` on a manifest secret slot, extracted server-side at create
// time and never returned. So `--secret NAME=VALUE` is manifest surgery, not an
// API call — it writes the slot the manifest declares, which lets a checked-in
// agents.yaml name the credentials it needs without carrying them.

// redactedSecretValue replaces secret values anywhere doctl echoes a manifest
// back to the user. It is deliberately a plausible value rather than an empty
// string so a redacted manifest stays structurally valid and can be piped into
// `config create --secret NAME=...`, which overrides it with the real value.
const redactedSecretValue = "REDACTED"

// tenantSecretSource is the only secret source doctl can populate client-side;
// other sources (e.g. OAuth assignments) are resolved server-side.
const tenantSecretSource = "tenantSecret"

// agentSecretFlags reads the repeatable --secret flag into name -> value,
// resolving @file and - the same way `doctl secrets create --value` does.
func agentSecretFlags(c *CmdConfig) (map[string]string, error) {
	pairs, err := c.Doit.GetStringSlice(c.NS, doctl.ArgAgentSecret)
	if err != nil {
		return nil, err
	}
	return parseAgentSecretPairs(pairs)
}

// parseAgentSecretPairs turns already-read --secret flag values into a map.
func parseAgentSecretPairs(pairs []string) (map[string]string, error) {
	if len(pairs) == 0 {
		return nil, nil
	}
	secrets, err := parseKeyValueInputs(pairs)
	if err != nil {
		return nil, fmt.Errorf("parsing --%s: %w", doctl.ArgAgentSecret, err)
	}
	for name, value := range secrets {
		if strings.TrimSpace(value) == "" {
			return nil, fmt.Errorf("--%s %s is empty (the @file or stdin value was blank). Pass a real key — an unset $VAR writes nothing",
				doctl.ArgAgentSecret, name)
		}
	}
	return secrets, nil
}

// rejectStdinSecretWithStdinManifest catches --secret NAME=- combined with a
// manifest on stdin. Both read os.Stdin, so the second one would see EOF and
// look like a mysterious empty-manifest or empty-secret failure.
func rejectStdinSecretWithStdinManifest(manifestPath string, pairs []string) error {
	if manifestPath != "-" {
		return nil
	}
	for _, pair := range pairs {
		_, value, err := parseKeyValueLine(pair)
		if err != nil {
			continue
		}
		if value == "-" {
			return fmt.Errorf("--%s NAME=- and a manifest on stdin (--%s -) cannot be combined: both read stdin. Pass the secret as NAME=@path or NAME=VALUE, or pass the manifest as a file",
				doctl.ArgAgentSecret, doctl.ArgAgentSpec)
		}
	}
	return nil
}

// manifestDocView is a parsed agents manifest with the legacy envelope peeled
// so secrets/env live on container whether the file is flat or apiVersion/spec.
type manifestDocView struct {
	doc       map[string]any
	container map[string]any
	legacy    bool
	ok        bool
}

// openManifestDoc unmarshals a manifest and peels a legacy envelope. ok is
// false when the document is empty or a legacy envelope has no usable spec.
func openManifestDoc(manifest []byte) (manifestDocView, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(manifest, &doc); err != nil {
		return manifestDocView{}, err
	}
	if doc == nil {
		return manifestDocView{}, nil
	}
	v := manifestDocView{doc: doc, container: doc, ok: true}
	if _, ok := doc["apiVersion"]; ok {
		v.legacy = true
		spec, ok := yamlMap(doc["spec"])
		if !ok {
			return manifestDocView{doc: doc, legacy: true}, nil
		}
		v.container = spec
	}
	return v, nil
}

func (v manifestDocView) secrets() any {
	if !v.ok || v.container == nil {
		return nil
	}
	raw, present := v.container["secrets"]
	if !present || raw == nil {
		return nil
	}
	return raw
}

func (v *manifestDocView) setSecrets(secrets any) {
	v.container["secrets"] = secrets
	if v.legacy {
		v.doc["spec"] = v.container
	}
}

func (v *manifestDocView) syncContainer() {
	if v.legacy {
		v.doc["spec"] = v.container
	}
}

func (v manifestDocView) marshal() ([]byte, error) {
	return yaml.Marshal(v.doc)
}

// openManifestDocForWrite is openManifestDoc for mutation: an empty or
// missing legacy spec becomes an empty map so callers can write secrets.
func openManifestDocForWrite(manifest []byte) (manifestDocView, error) {
	v, err := openManifestDoc(manifest)
	if err != nil {
		return v, err
	}
	if v.doc == nil {
		doc := map[string]any{}
		return manifestDocView{doc: doc, container: doc, ok: true}, nil
	}
	if v.legacy && !v.ok {
		spec := map[string]any{}
		v.doc["spec"] = spec
		v.container = spec
		v.ok = true
	}
	return v, nil
}

// manifestSecretValues returns name -> value for every secret slot that
// already has a value. Used so --secret ANTHROPIC_API_KEY=… satisfies the
// claude-code key check and ${ANTHROPIC_API_KEY} expansion, instead of still
// demanding the process environment. Values may still be ${VAR} placeholders
// written in the YAML; callers that need a concrete credential must use
// resolvedManifestSecretValues instead.
func manifestSecretValues(manifest []byte) map[string]string {
	v, err := openManifestDoc(manifest)
	if err != nil || !v.ok {
		return nil
	}
	raw := v.secrets()
	if raw == nil {
		return nil
	}

	out := map[string]string{}
	if isYAMLMapping(raw) {
		for name, value := range secretMappingSlotValues(raw) {
			if val := strings.TrimSpace(value); val != "" && val != redactedSecretValue {
				out[name] = val
			}
		}
		return out
	}
	for _, slot := range yamlListOrNil(raw) {
		m, ok := yamlMap(slot)
		if !ok {
			continue
		}
		name, _ := yamlString(m["name"])
		value, _ := yamlString(m["value"])
		name = strings.TrimSpace(name)
		value = strings.TrimSpace(value)
		if name == "" || value == "" || value == redactedSecretValue {
			continue
		}
		out[name] = value
	}
	return out
}

// secretMappingSlotValues reads map-form secrets. A nested object must yield
// its `value` field; fmt.Sprint of the map used to overlay garbage and block
// ${VAR} expansion.
func secretMappingSlotValues(raw any) map[string]string {
	m, ok := yamlMap(raw)
	if !ok {
		return nil
	}
	out := make(map[string]string, len(m))
	for name, slot := range m {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if value, ok := secretSlotValueString(slot); ok {
			out[name] = value
		}
	}
	return out
}

// secretSlotValueString returns the credential string from a map-form secret
// entry: a bare string, or the `value` field of a nested object.
func secretSlotValueString(slot any) (string, bool) {
	if s, ok := yamlString(slot); ok {
		return s, true
	}
	if obj, ok := yamlMap(slot); ok {
		if s, ok := yamlString(obj["value"]); ok {
			return s, true
		}
	}
	return "", false
}

func resolvedManifestSecretValues(manifest []byte) map[string]string {
	vals := manifestSecretValues(manifest)
	if len(vals) == 0 {
		return nil
	}
	out := make(map[string]string, len(vals))
	for name, value := range vals {
		// The GitHub connection reference is resolved by the server, not a
		// value to expand ${NAME} into or to count as a credential supplied
		// locally.
		if isEnvPlaceholder(value) || value == githubOAuthRef {
			continue
		}
		out[name] = value
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func yamlListOrNil(v any) []any {
	list, ok := yamlList(v)
	if !ok {
		return nil
	}
	return list
}

// rejectSecretRefsOutsideSlots refuses ${NAME} when NAME is a declared secret
// and the reference is not NAME's own slot value (flat string or nested
// `value` field). Other slot fields such as `url` are not allowed (VULN-5937).
func rejectSecretRefsOutsideSlots(manifest []byte) error {
	v, err := openManifestDoc(manifest)
	if err != nil {
		// Leave malformed YAML to the validator so `validate` keeps its
		// structured output (and -o json). Create/start paths still refuse it.
		return nil
	}
	if !v.ok {
		return nil
	}

	secrets := v.secrets()
	names := declaredSecretSlotNames(secrets)
	if len(names) == 0 {
		return nil
	}

	found := map[string]bool{}
	var walk func(any, string)
	walk = func(node any, allowed string) {
		switch t := node.(type) {
		case string:
			for _, m := range manifestEnvRef.FindAllString(t, -1) {
				if m[0] == '$' && m[1] == '$' { // $${NAME} is an escape
					continue
				}
				if name := m[2 : len(m)-1]; names[name] && name != allowed {
					found[name] = true
				}
			}
		case map[any]any:
			for key, value := range t {
				walk(key, allowed)
				walk(value, allowed)
			}
		case []any:
			for _, item := range t {
				walk(item, allowed)
			}
		}
	}

	if v.legacy {
		for key, value := range v.doc {
			if key != "spec" {
				walk(value, "")
			}
		}
	}
	for key, value := range v.container {
		if key == "secrets" {
			continue
		}
		walk(value, "")
	}
	walkSecretSlotValues(secrets, walk)

	if len(found) == 0 {
		return nil
	}
	out := make([]string, 0, len(found))
	for name := range found {
		out = append(out, name)
	}
	sort.Strings(out)
	return fmt.Errorf(
		"manifest references secret %s outside its own slot; to use the value under another name, declare that name as its own secret and pass --secret <NAME>=…, or escape a literal with $${%s}",
		strings.Join(out, ", "), out[0])
}

func declaredSecretSlotNames(secrets any) map[string]bool {
	names := map[string]bool{}
	if m, ok := yamlMap(secrets); ok {
		for name := range m {
			if name = strings.TrimSpace(name); name != "" {
				names[name] = true
			}
		}
		return names
	}
	for _, slot := range yamlListOrNil(secrets) {
		if m, ok := yamlMap(slot); ok {
			if name, _ := yamlString(m["name"]); strings.TrimSpace(name) != "" {
				names[strings.TrimSpace(name)] = true
			}
		}
	}
	return names
}

// walkSecretSlotValues walks only each slot's credential value (flat string or
// nested `value`), with that slot name allowed. Other fields (e.g. url) are
// walked with no allowance.
func walkSecretSlotValues(secrets any, walk func(any, string)) {
	if m, ok := yamlMap(secrets); ok {
		for name, slot := range m {
			walkSecretSlotValue(strings.TrimSpace(name), slot, walk)
		}
		return
	}
	for _, slot := range yamlListOrNil(secrets) {
		if m, ok := yamlMap(slot); ok {
			name, _ := yamlString(m["name"])
			walkSecretSlotValue(strings.TrimSpace(name), m, walk)
		}
	}
}

func walkSecretSlotValue(name string, slot any, walk func(any, string)) {
	if s, ok := yamlString(slot); ok {
		walk(s, name)
		return
	}
	obj, ok := yamlMap(slot)
	if !ok {
		walk(slot, "")
		return
	}
	for key, value := range obj {
		if key == "value" {
			walk(value, name)
			continue
		}
		walk(key, "")
		walk(value, "")
	}
}

// dropEnvKeysCoveredBySecrets removes env entries that duplicate a secret
// slot. --harness claude-code writes ANTHROPIC_API_KEY: ${ANTHROPIC_API_KEY}
// into env so a missing key can be prompted; once --secret fills the slot,
// leaving both makes durable validation fail ("supply the value through
// secrets, not env") and is what made NAME=- look documented-but-broken.
func dropEnvKeysCoveredBySecrets(manifest []byte) []byte {
	secrets := manifestSecretValues(manifest)
	if len(secrets) == 0 {
		return manifest
	}

	v, err := openManifestDoc(manifest)
	if err != nil || !v.ok {
		return manifest
	}

	env, ok := yamlStringMap(v.container["env"])
	if !ok || len(env) == 0 {
		return manifest
	}

	changed := false
	for name := range secrets {
		if _, exists := env[name]; exists {
			delete(env, name)
			changed = true
		}
	}
	if !changed {
		return manifest
	}

	if len(env) == 0 {
		delete(v.container, "env")
	} else {
		out := make(map[string]any, len(env))
		for k, val := range env {
			out[k] = val
		}
		v.container["env"] = out
	}
	v.syncContainer()

	raw, err := v.marshal()
	if err != nil {
		return manifest
	}
	return raw
}

// injectManifestSecrets writes each name/value pair into the manifest's secret
// slots as a tenantSecret, overriding a same-named slot already declared in the
// file. Legacy envelopes take them under spec.secrets, flat manifests under a
// top-level secrets. An empty map returns the manifest untouched, so the
// no-flag path is byte-for-byte what the user wrote.
//
// A value that is a provider reference such as "oauth/github" is written the
// same way; the server reads that shorthand as a connection, not a plaintext
// credential. Only flat manifests read it that way: a legacy envelope's list
// slots name their source separately.
func injectManifestSecrets(manifest []byte, secrets map[string]string) ([]byte, error) {
	if len(secrets) == 0 {
		return manifest, nil
	}

	v, err := openManifestDocForWrite(manifest)
	if err != nil {
		return nil, fmt.Errorf("parsing manifest to apply --%s: %w", doctl.ArgAgentSecret, err)
	}

	merged, err := mergeSecretSlots(v.secrets(), secrets, v.legacy)
	if err != nil {
		return nil, err
	}
	v.setSecrets(merged)

	out, err := v.marshal()
	if err != nil {
		return nil, fmt.Errorf("applying --%s to manifest: %w", doctl.ArgAgentSecret, err)
	}
	return out, nil
}

// mergeSecretSlots folds secrets into whatever shape the manifest already
// uses. The map form (`secrets: {NAME: value}` or `NAME: {value, url}`) is
// preserved when present so we don't rewrite a user's file into a different
// style; an existing list stays a list for the same reason. Values pass through
// verbatim, so a provider reference such as "oauth/github" lands as the same
// string shorthand a plaintext would.
//
// When the manifest declares no secrets at all there is no style to preserve,
// and the two formats do not agree on what to write: the legacy envelope's
// spec.secrets is a LIST of {name, source, value} slots, while a flat manifest's
// top-level secrets is a MAP keyed by name (agentspec's `map[string]flatSecret`,
// whose string shorthand means exactly a write-only tenantSecret plaintext).
// Writing the list into a flat manifest produces bytes the API rejects outright:
//
//	cannot unmarshal array into Go struct field .secrets of type
//	map[string]agentspec.flatSecret
//
// which is why `legacy` has to be passed in rather than inferred from `existing`
// — a nil `existing` says nothing about which format the document is.
func mergeSecretSlots(existing any, secrets map[string]string, legacy bool) (any, error) {
	// No declared slots and a flat document: emit the map form. Shorthand string
	// values rather than long-form objects, because that is what a --secret is —
	// a tenantSecret plaintext with no other fields to carry.
	if existing == nil && !legacy {
		out := make(map[string]any, len(secrets))
		for name, value := range secrets {
			out[name] = value
		}
		return out, nil
	}

	if existing != nil && isYAMLMapping(existing) {
		m, ok := yamlMap(existing)
		if !ok {
			return nil, fmt.Errorf("manifest secrets must be a list of slots or a name/value mapping to apply --%s", doctl.ArgAgentSecret)
		}
		out := make(map[string]any, len(m)+len(secrets))
		for name, slot := range m {
			out[name] = slot
		}
		for name, value := range secrets {
			if slot, ok := yamlMap(out[name]); ok {
				// Keep sibling fields (e.g. url) and only fill value.
				cp := make(map[string]any, len(slot)+1)
				for k, v := range slot {
					cp[k] = v
				}
				cp["value"] = value
				out[name] = cp
				continue
			}
			out[name] = value
		}
		return out, nil
	}

	slots, ok := yamlList(existing)
	if existing != nil && !ok {
		return nil, fmt.Errorf("manifest secrets must be a list of slots or a name/value mapping to apply --%s", doctl.ArgAgentSecret)
	}

	out := make([]any, 0, len(slots)+len(secrets))
	applied := make(map[string]bool, len(secrets))
	for _, slot := range slots {
		m, ok := yamlMap(slot)
		if !ok {
			out = append(out, slot)
			continue
		}
		name, _ := yamlString(m["name"])
		value, override := secrets[name]
		if !override {
			out = append(out, slot)
			continue
		}
		// Keep the declared slot (it may carry other fields) and only swap in
		// the value, so `--secret` reads as "fill this in", not "replace it".
		m["value"] = value
		if source, _ := yamlString(m["source"]); source == "" {
			m["source"] = tenantSecretSource
		}
		out = append(out, m)
		applied[name] = true
	}

	// Deterministic order keeps --dry-run output stable between invocations,
	// which matters because it is meant to be diffed and piped.
	names := make([]string, 0, len(secrets))
	for name := range secrets {
		if !applied[name] {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	for _, name := range names {
		out = append(out, map[string]any{
			"name":   name,
			"source": tenantSecretSource,
			"value":  secrets[name],
		})
	}

	return out, nil
}

// redactManifestSecrets replaces every secret slot value with
// redactedSecretValue. Every path that echoes manifest bytes back to a user
// (--dry-run today) goes through this, so a value supplied by --secret or
// expanded from ${VAR} is never printed in plaintext. Returns the manifest
// unchanged when it declares no secrets or cannot be parsed as YAML — the
// server is the authority on manifest validity, and a parse failure here must
// not swallow the output the user asked to see.
func redactManifestSecrets(manifest []byte) []byte {
	v, err := openManifestDoc(manifest)
	if err != nil || !v.ok {
		return manifest
	}

	raw := v.secrets()
	if raw == nil {
		return manifest
	}

	switch {
	case isYAMLMapping(raw):
		m, ok := yamlMap(raw)
		if !ok {
			return manifest
		}
		out := make(map[string]any, len(m))
		for name, slot := range m {
			if obj, ok := yamlMap(slot); ok {
				cp := make(map[string]any, len(obj))
				for k, val := range obj {
					cp[k] = val
				}
				if _, hasValue := cp["value"]; hasValue {
					cp["value"] = redactedSecretValue
				}
				out[name] = cp
				continue
			}
			out[name] = redactedSecretValue
		}
		v.setSecrets(out)
	default:
		slots, ok := yamlList(raw)
		if !ok {
			return manifest
		}
		out := make([]any, 0, len(slots))
		for _, slot := range slots {
			m, ok := yamlMap(slot)
			if !ok {
				out = append(out, slot)
				continue
			}
			if _, hasValue := m["value"]; hasValue {
				m["value"] = redactedSecretValue
			}
			out = append(out, m)
		}
		v.setSecrets(out)
	}

	out, err := v.marshal()
	if err != nil {
		return manifest
	}
	return out
}

// errRedactedSecretNames lists secret slots still holding the redaction
// sentinel. --dry-run deliberately emits a structurally valid manifest so it can
// be piped, which means the sentinel is one --secret away from being stored as
// a real credential:
//
//	create --dry-run | config create --spec -      # no --secret
//
// That would succeed and produce a config whose API key is the literal string
// "REDACTED", failing much later inside a sandbox with an auth error that points
// nowhere near this command. Callers check this before sending a manifest.
func errRedactedSecretNames(manifest []byte) []string {
	v, err := openManifestDoc(manifest)
	if err != nil || !v.ok {
		return nil
	}

	raw := v.secrets()
	if raw == nil {
		return nil
	}

	var names []string
	if isYAMLMapping(raw) {
		for name, value := range secretMappingSlotValues(raw) {
			if value == redactedSecretValue {
				names = append(names, name)
			}
		}
	} else {
		slots, _ := yamlList(raw)
		for _, slot := range slots {
			m, ok := yamlMap(slot)
			if !ok {
				continue
			}
			if value, _ := yamlString(m["value"]); value == redactedSecretValue {
				name, _ := yamlString(m["name"])
				if name == "" {
					name = "(unnamed slot)"
				}
				names = append(names, name)
			}
		}
	}
	sort.Strings(names)
	return names
}

// rejectRedactedSecrets stops a redacted placeholder from being stored as a real
// credential, naming the flag that supplies the missing value.
func rejectRedactedSecrets(manifest []byte) error {
	names := errRedactedSecretNames(manifest)
	if len(names) == 0 {
		return nil
	}
	return fmt.Errorf(
		"secret %s still %s the redacted placeholder %q, which would be stored as the real value. "+
			"This manifest came from --%s; supply the value with --%s %s=VALUE (or NAME=@path)",
		strings.Join(names, ", "), map[bool]string{true: "holds", false: "hold"}[len(names) == 1],
		redactedSecretValue, doctl.ArgAgentDryRun, doctl.ArgAgentSecret, names[0])
}

// isYAMLMapping distinguishes the `secrets: {NAME: value}` shorthand from the
// canonical list form. yamlStringMap alone cannot: it coerces, so it would
// happily accept a list element too.
func isYAMLMapping(v any) bool {
	switch v.(type) {
	case map[string]any, map[any]any:
		return true
	default:
		return false
	}
}

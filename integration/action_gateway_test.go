package integration

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/sclevine/spec"
	"github.com/stretchr/testify/require"
)

var _ = suite("action-gateway/core", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect       *require.Assertions
		controlPlane *httptest.Server
		dataPlane    *httptest.Server
	)

	it.Before(func() {
		expect = require.New(t)

		controlPlane = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer some-magic-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")

			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/endpoints":
				_, _ = w.Write([]byte(`{
					"endpoints": [{
						"id": "ep-111",
						"name": "research-bot",
						"actor_id": "alice@example.com",
						"is_user_default": true,
						"mcp_url": "https://actions.do-ai.run/endpoints/ep-111/mcp",
						"head_version": {"id": "ep-111.v1", "version_number": 1}
					}]
				}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/endpoints/ep-111":
				_, _ = w.Write([]byte(`{
					"endpoint": {
						"id": "ep-111",
						"name": "research-bot",
						"actor_id": "alice@example.com",
						"mcp_url": "https://actions.do-ai.run/endpoints/ep-111/mcp"
					}
				}`))
			case r.Method == http.MethodDelete && r.URL.Path == "/v2/action-gateway/endpoints/ep-111":
				w.WriteHeader(http.StatusNoContent)
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/tools/toolkits":
				_, _ = w.Write([]byte(`{
					"version": "v1",
					"toolkits": [{"id": "exa", "name": "Exa", "categories": ["search"], "description": "Web search"}]
				}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/connections":
				_, _ = w.Write([]byte(`{
					"connections": [{
						"id": "conn-1",
						"provider": "github",
						"user_id": "alice@example.com",
						"status": "active",
						"scopes": ["repo"]
					}]
				}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/provider-credentials":
				_, _ = w.Write([]byte(`{
					"credentials": [{
						"id": "cred-1",
						"provider": "exa",
						"display_name": "Prod Exa",
						"kind": "PROVIDER_CREDENTIAL_KIND_API_KEY",
						"status": "PROVIDER_CREDENTIAL_STATUS_ACTIVE"
					}]
				}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))

		dataPlane = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer some-magic-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Endpoint-Id", "ep-default")
			w.Header().Set("X-Action-Gateway-Endpoint-Version", "ep-default.v1")

			switch {
			case r.Method == http.MethodPost && r.URL.Path == "/tools/search":
				expect.Empty(r.Header.Get("X-Endpoint-Id"))
				_, _ = w.Write([]byte(`{
					"status": "succeeded",
					"call_id": "call_search_1",
					"output": {
						"results": [{
							"index": 1,
							"use_case": "search the web",
							"results": [{
								"name": "exa_web_search",
								"version": "1",
								"title": "Web Search",
								"description": "Search the public web",
								"score": 0.96
							}]
						}]
					}
				}`))
			case r.Method == http.MethodPost && r.URL.Path == "/tools/invoke":
				var body struct {
					Tools []struct {
						Tool      string         `json:"tool"`
						Arguments map[string]any `json:"arguments"`
					} `json:"tools"`
				}
				expect.NoError(json.NewDecoder(r.Body).Decode(&body))
				if len(body.Tools) > 0 && body.Tools[0].Tool == "needs_approval_tool" {
					_, _ = w.Write([]byte(`{
						"total_count": 1,
						"success_count": 0,
						"error_count": 1,
						"results": [{
							"index": 0,
							"tool": "needs_approval_tool",
							"result": {
								"status": "failed",
								"call_id": "call_appr_1",
								"error": {"class": "forbidden", "message": "Tool requires approval"},
								"_meta": {
									"status": "requires_approval",
									"approval_id": "appr-abc",
									"tool_name": "needs_approval_tool",
									"expires_at": "2026-12-10T23:00:00Z"
								}
							}
						}]
					}`))
					return
				}
				_, _ = w.Write([]byte(`{
					"total_count": 1,
					"success_count": 1,
					"error_count": 0,
					"results": [{
						"index": 0,
						"tool": "exa_web_search",
						"version": "1",
						"result": {
							"status": "succeeded",
							"call_id": "call_inv_1",
							"output": {"results": [{"title": "DigitalOcean"}]}
						}
					}]
				}`))
			case r.Method == http.MethodPost && r.URL.Path == "/approvals/appr-abc":
				_, _ = w.Write([]byte(`{"id":"appr-abc","status":"approved","expires_at":"2026-12-10T23:00:00Z"}`))
			case r.Method == http.MethodPost && r.URL.Path == "/code/execute":
				_, _ = w.Write([]byte(`{
					"status": "succeeded",
					"call_id": "call_code_1",
					"output": {"stdout": "42\n", "exit_code": 0}
				}`))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
	})

	it.After(func() {
		controlPlane.Close()
		dataPlane.Close()
	})

	runDoctl := func(extraEnv []string, args ...string) ([]byte, error) {
		fullArgs := append([]string{"-t", "some-magic-token", "-u", controlPlane.URL}, args...)
		cmd := exec.Command(builtBinaryPath, fullArgs...)
		cmd.Env = append(os.Environ(), extraEnv...)
		return cmd.CombinedOutput()
	}

	when("running data-plane commands against the default endpoint", func() {
		it("searches tools via POST /tools/search", func() {
			out, err := runDoctl(
				[]string{"DIGITALOCEAN_ACTION_GATEWAY_URL=" + dataPlane.URL},
				"action-gateway", "search", "search the web",
			)
			expect.NoError(err, string(out))
			expect.Contains(string(out), "exa_web_search")
			expect.Contains(string(out), "0.96")
		})

		it("invokes tools with -d JSON and --arg", func() {
			out, err := runDoctl(
				nil,
				"ag", "invoke", "exa_web_search",
				"--data-plane-url", dataPlane.URL,
				"-d", `{"query":"DigitalOcean"}`,
				"--arg", "max_results=1",
			)
			expect.NoError(err, string(out))
			expect.Contains(string(out), `"DigitalOcean"`)
		})

		it("reports actionable approve instructions on requires_approval and approves cleanly", func() {
			out, err := runDoctl(
				[]string{"DIGITALOCEAN_ACTION_GATEWAY_URL=" + dataPlane.URL},
				"action-gateway", "invoke", "needs_approval_tool",
			)
			expect.Error(err)
			expect.Contains(string(out), "doctl action-gateway approve appr-abc")

			approveOut, err := runDoctl(
				[]string{"DIGITALOCEAN_ACTION_GATEWAY_URL=" + dataPlane.URL},
				"action-gateway", "approve", "appr-abc",
			)
			expect.NoError(err, string(approveOut))
			expect.Contains(string(approveOut), "appr-abc")
			expect.Contains(string(approveOut), "approved")
		})

		it("executes Python code in the sandbox", func() {
			out, err := runDoctl(
				[]string{"DIGITALOCEAN_ACTION_GATEWAY_URL=" + dataPlane.URL},
				"action-gateway", "code", "print(42)",
			)
			expect.NoError(err, string(out))
			expect.Equal("42", strings.TrimSpace(string(out)))
		})

		it("prints default and endpoint MCP URLs and client config", func() {
			out, err := runDoctl(nil, "action-gateway", "mcp", "url")
			expect.NoError(err, string(out))
			expect.Equal("https://actions.do-ai.run/mcp", strings.TrimSpace(string(out)))

			epOut, err := runDoctl(nil, "action-gateway", "mcp", "url", "--endpoint-id", "ep-111")
			expect.NoError(err, string(epOut))
			expect.Equal("https://actions.do-ai.run/endpoints/ep-111/mcp", strings.TrimSpace(string(epOut)))

			cfgOut, err := runDoctl(nil, "action-gateway", "mcp", "config", "--client", "claude-code")
			expect.NoError(err, string(cfgOut))
			expect.Contains(string(cfgOut), "claude mcp add --transport http do-action-gateway https://actions.do-ai.run/mcp")
		})
	})

	when("running control-plane commands", func() {
		it("lists endpoints, toolkits, connections, and credentials", func() {
			epOut, err := runDoctl(nil, "action-gateway", "endpoints", "list")
			expect.NoError(err, string(epOut))
			expect.Contains(string(epOut), "ep-111")
			expect.Contains(string(epOut), "research-bot")

			tkOut, err := runDoctl(nil, "action-gateway", "tools", "toolkits")
			expect.NoError(err, string(tkOut))
			expect.Contains(string(tkOut), "Exa")

			connOut, err := runDoctl(nil, "action-gateway", "connections", "ls")
			expect.NoError(err, string(connOut))
			expect.Contains(string(connOut), "conn-1")

			credOut, err := runDoctl(nil, "action-gateway", "credentials", "ls")
			expect.NoError(err, string(credOut))
			expect.Contains(string(credOut), "cred-1")
			expect.Contains(string(credOut), "api_key")
		})

		it("enforces --force confirmation on non-interactive endpoint delete", func() {
			out, err := runDoctl(nil, "action-gateway", "endpoints", "delete", "ep-111")
			expect.Error(err)
			expect.Contains(string(out), confirmNonInteractiveOutput)

			okOut, err := runDoctl(nil, "action-gateway", "endpoints", "rm", "ep-111", "--force")
			expect.NoError(err, string(okOut))
		})
	})
})

package integration

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"testing"

	"github.com/sclevine/spec"
	"github.com/stretchr/testify/require"
)

var _ = suite("action-gateway/management", func(t *testing.T, when spec.G, it spec.S) {
	var (
		expect *require.Assertions
		server *httptest.Server
	)

	it.Before(func() {
		expect = require.New(t)
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "Bearer some-magic-token" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")

			switch {
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/toolbelts":
				_, _ = w.Write([]byte(`{
					"toolbelts": [{
						"name": "research",
						"display_name": "Research",
						"latest_version": "2",
						"tool_count": 3,
						"status": "active",
						"reference_latest": "toolbelt:research@2"
					}]
				}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/mcp-servers":
				_, _ = w.Write([]byte(`{
					"mcpServers": [{
						"serverRef": "internal-docs",
						"endpoint": "https://mcp.internal.example/mcp",
						"transport": "streamable_http",
						"syncStatus": "synced",
						"toolCount": 4
					}]
				}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/output-views":
				_, _ = w.Write([]byte(`{
					"views": [{
						"view_id": "view-1",
						"name": "compact",
						"tool": "exa_web_search",
						"version": "1",
						"kind": "projection",
						"fields": ["results[].title", "results[].url"]
					}]
				}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/sessions":
				_, _ = w.Write([]byte(`{
					"sessions": [{
						"sessionUrn": "do:action-gateway:session:1",
						"name": "demo",
						"actorId": "alice@example.com",
						"policy": {"defaultAction": "ask"}
					}]
				}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/users":
				_, _ = w.Write([]byte(`{"user_ids": ["alice@example.com"]}`))
			case r.Method == http.MethodGet && r.URL.Path == "/v2/action-gateway/actors/alice@example.com/limits":
				_, _ = w.Write([]byte(`{
					"configured_limits": [{"category": "web_search", "requests_per_minute": "60"}],
					"effective_limits": {
						"web_search_requests_per_minute": "60",
						"web_fetch_requests_per_minute": "30",
						"native_tool_calls_requests_per_minute": "100",
						"non_native_tool_calls_requests_per_minute": "50"
					}
				}`))
			case r.Method == http.MethodPost && r.URL.Path == "/v2/action-gateway/actors/alice@example.com/limits:set":
				w.WriteHeader(http.StatusNoContent)
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
	})

	it.After(func() {
		server.Close()
	})

	runDoctl := func(args ...string) ([]byte, error) {
		fullArgs := append([]string{"-t", "some-magic-token", "-u", server.URL}, args...)
		cmd := exec.Command(builtBinaryPath, fullArgs...)
		return cmd.CombinedOutput()
	}

	when("managing toolbelts, mcp-servers, output-views, sessions, users, and actor-limits", func() {
		it("lists all management resources and sets actor limits", func() {
			out, err := runDoctl("action-gateway", "toolbelts", "ls")
			expect.NoError(err, string(out))
			expect.Contains(string(out), "research")

			out, err = runDoctl("action-gateway", "mcp-servers", "list")
			expect.NoError(err, string(out))
			expect.Contains(string(out), "internal-docs")

			out, err = runDoctl("action-gateway", "output-views", "ls")
			expect.NoError(err, string(out))
			expect.Contains(string(out), "view-1")

			out, err = runDoctl("action-gateway", "sessions", "ls")
			expect.NoError(err, string(out))
			expect.Contains(string(out), "do:action-gateway:session:1")

			out, err = runDoctl("action-gateway", "users", "list")
			expect.NoError(err, string(out))
			expect.Contains(string(out), "alice@example.com")

			out, err = runDoctl("action-gateway", "actor-limits", "get", "alice@example.com")
			expect.NoError(err, string(out))
			expect.Contains(string(out), "web_search")
			expect.Contains(string(out), "60")

			out, err = runDoctl("action-gateway", "limits", "set", "alice@example.com", "--override", "web_search=60")
			expect.NoError(err, string(out))
		})
	})
})

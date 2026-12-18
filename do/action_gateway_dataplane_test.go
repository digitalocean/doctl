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

package do

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestResolveActionGatewayDataPlaneURL(t *testing.T) {
	t.Run("default when empty", func(t *testing.T) {
		t.Setenv(EnvActionGatewayDataPlaneURL, "")
		got, err := ResolveActionGatewayDataPlaneURL("")
		require.NoError(t, err)
		assert.Equal(t, DefaultActionGatewayDataPlaneURL, got)
	})

	t.Run("env var overrides default", func(t *testing.T) {
		t.Setenv(EnvActionGatewayDataPlaneURL, "https://actions.example.com/")
		got, err := ResolveActionGatewayDataPlaneURL("")
		require.NoError(t, err)
		assert.Equal(t, "https://actions.example.com", got)
	})

	t.Run("explicit override wins over env", func(t *testing.T) {
		t.Setenv(EnvActionGatewayDataPlaneURL, "https://actions.example.com")
		got, err := ResolveActionGatewayDataPlaneURL("http://127.0.0.1:8080/")
		require.NoError(t, err)
		assert.Equal(t, "http://127.0.0.1:8080", got)
	})

	t.Run("allows localhost over http", func(t *testing.T) {
		got, err := ResolveActionGatewayDataPlaneURL("http://localhost:9090/")
		require.NoError(t, err)
		assert.Equal(t, "http://localhost:9090", got)
	})

	t.Run("rejects non-loopback http", func(t *testing.T) {
		_, err := ResolveActionGatewayDataPlaneURL("http://actions.example.com")
		require.Error(t, err)
		assert.Contains(t, err.Error(), "HTTPS")
	})

	t.Run("rejects credentials, query, fragment, or invalid scheme", func(t *testing.T) {
		for _, bad := range []string{
			"ftp://actions.do-ai.run",
			"https://user:pass@actions.example.com",
			"https://actions.example.com?foo=bar",
			"https://actions.example.com#frag",
		} {
			_, err := ResolveActionGatewayDataPlaneURL(bad)
			require.Error(t, err, bad)
		}
	})
}

func TestActionGatewayDataPlaneTargetValidate(t *testing.T) {
	assert.NoError(t, ActionGatewayDataPlaneTarget{}.Validate())
	assert.NoError(t, ActionGatewayDataPlaneTarget{EndpointID: "ep-1"}.Validate())
	assert.NoError(t, ActionGatewayDataPlaneTarget{EndpointID: "ep-1", VersionID: "ep-1.v1"}.Validate())
	assert.NoError(t, ActionGatewayDataPlaneTarget{SessionID: "sess-1"}.Validate())

	err := ActionGatewayDataPlaneTarget{EndpointID: "ep-1", SessionID: "sess-1"}.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "both --endpoint-id and --session-id")

	err = ActionGatewayDataPlaneTarget{VersionID: "ep-1.v1"}.Validate()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "--version-id requires --endpoint-id")
}

func TestActionGatewayDataPlane_DefaultEndpointAndHeaders(t *testing.T) {
	var gotMethod, gotPath, gotEndpointHdr, gotSessionHdr, gotActorHdr string
	var gotBody ActionGatewayDataPlaneSearchRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotEndpointHdr = r.Header.Get(headerActionGatewayEndpointID)
		gotSessionHdr = r.Header.Get(headerActionGatewaySessionID)
		gotActorHdr = r.Header.Get(headerActionGatewayActorID)
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(headerActionGatewayEndpointID, "ep-default-123")
		w.Header().Set(headerActionGatewayEndpointVersion, "ep-default-123.v1")
		_, _ = w.Write([]byte(`{
			"status": "succeeded",
			"call_id": "call_123",
			"output": {
				"results": [{
					"index": 1,
					"use_case": "search the web",
					"results": [{
						"name": "exa_web_search",
						"version": "1",
						"title": "Web Search",
						"description": "Search the public web",
						"score": 0.95,
						"inputSchema": {"type": "object", "required": ["query"]}
					}]
				}]
			}
		}`))
	}))
	defer srv.Close()

	svc := NewActionGatewayService(godo.NewClient(srv.Client()))
	resp, err := svc.SearchDataPlaneTools(context.Background(), ActionGatewayDataPlaneTarget{
		BaseURL: srv.URL,
		ActorID: "alice@example.com",
	}, &ActionGatewayDataPlaneSearchRequest{
		Queries:   []ActionGatewayDataPlaneSearchQuery{{UseCase: "search the web"}},
		Providers: []string{"exa"},
		Limit:     5,
	})
	require.NoError(t, err)

	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/tools/search", gotPath)
	assert.Empty(t, gotEndpointHdr, "default endpoint should omit X-Endpoint-Id")
	assert.Empty(t, gotSessionHdr, "default endpoint should omit X-Session-Id")
	assert.Equal(t, "alice@example.com", gotActorHdr)
	assert.Equal(t, []string{"exa"}, gotBody.Providers)
	assert.Equal(t, 5, gotBody.Limit)

	assert.Equal(t, "succeeded", resp.Status)
	assert.Equal(t, "call_123", resp.CallID)
	assert.Equal(t, "ep-default-123", resp.Headers.EndpointID)
	assert.Equal(t, "ep-default-123.v1", resp.Headers.EndpointVersion)
	require.NotNil(t, resp.Output)
	require.Len(t, resp.Output.Results, 1)
	require.Len(t, resp.Output.Results[0].Results, 1)
	assert.Equal(t, "exa_web_search", resp.Output.Results[0].Results[0].Name)
}

func TestActionGatewayDataPlane_ListTools(t *testing.T) {
	var gotQuery, gotEndpointHdr string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		gotEndpointHdr = r.Header.Get(headerActionGatewayEndpointID)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"version": "v1",
			"tools": [{"name": "exa_web_search", "version": "1", "title": "Web Search", "parallelizable": true}],
			"next_page_token": "tok-2"
		}`))
	}))
	defer srv.Close()

	svc := NewActionGatewayService(godo.NewClient(srv.Client()))
	resp, err := svc.ListDataPlaneTools(context.Background(), ActionGatewayDataPlaneTarget{
		BaseURL:    srv.URL,
		EndpointID: "ep-99",
	}, &ActionGatewayDataPlaneListToolsOptions{
		PageSize:  25,
		PageToken: "tok-1",
	})
	require.NoError(t, err)
	assert.Equal(t, "ep-99", gotEndpointHdr)
	assert.Contains(t, gotQuery, "page_size=25")
	assert.Contains(t, gotQuery, "page_token=tok-1")
	require.Len(t, resp.Tools, 1)
	assert.Equal(t, "exa_web_search", resp.Tools[0].Name)
	assert.Equal(t, "tok-2", resp.NextPageToken)
}

func TestActionGatewayDataPlane_InvokeTools_NormalAndGated(t *testing.T) {
	t.Run("parallel invoke response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/tools/invoke", r.URL.Path)
			assert.Equal(t, "sess-1", r.Header.Get(headerActionGatewaySessionID))
			w.Header().Set("Content-Type", "application/json")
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
						"call_id": "call_1",
						"output": {"results": [{"title": "DO"}]}
					}
				}]
			}`))
		}))
		defer srv.Close()

		svc := NewActionGatewayService(godo.NewClient(srv.Client()))
		resp, err := svc.InvokeTools(context.Background(), ActionGatewayDataPlaneTarget{
			BaseURL:   srv.URL,
			SessionID: "sess-1",
		}, &ActionGatewayInvokeRequest{
			Tools: []ActionGatewayInvokeCall{{Tool: "exa_web_search", Arguments: map[string]any{"query": "DO"}}},
		})
		require.NoError(t, err)
		assert.Nil(t, resp.GatedResult)
		assert.Equal(t, 1, resp.TotalCount)
		assert.Equal(t, 1, resp.SuccessCount)
		require.Len(t, resp.Results, 1)
		assert.Equal(t, "succeeded", resp.Results[0].Result.Status)
	})

	t.Run("outer gated action_invoke response", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{
				"status": "failed",
				"call_id": "call_gate",
				"error": {"class": "forbidden", "message": "Approval required"},
				"_meta": {
					"status": "requires_approval",
					"approval_id": "appr-777",
					"tool_name": "action_invoke",
					"expires_at": "2026-12-10T20:00:00Z",
					"decide": {"method": "POST", "path": "/approvals/appr-777", "body": "{\"decision\":\"approve\"}"}
				}
			}`))
		}))
		defer srv.Close()

		svc := NewActionGatewayService(godo.NewClient(srv.Client()))
		resp, err := svc.InvokeTools(context.Background(), ActionGatewayDataPlaneTarget{BaseURL: srv.URL}, &ActionGatewayInvokeRequest{
			Tools: []ActionGatewayInvokeCall{{Tool: "exa_web_search"}},
		})
		require.NoError(t, err)
		require.NotNil(t, resp.GatedResult)
		assert.Equal(t, 1, resp.ErrorCount)
		prompt := resp.GatedResult.ApprovalPrompt()
		require.NotNil(t, prompt)
		assert.Equal(t, "appr-777", prompt.ApprovalID)
		assert.Equal(t, "/approvals/appr-777", prompt.DecidePath)
	})
}

func TestActionGatewayDataPlane_ExecuteCode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/code/execute", r.URL.Path)
		var req ActionGatewayCodeRequest
		require.NoError(t, json.NewDecoder(r.Body).Decode(&req))
		assert.Equal(t, "print('hi')", req.Code)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"status": "succeeded",
			"call_id": "call_code",
			"output": {"stdout": "hi\n", "exit_code": 0}
		}`))
	}))
	defer srv.Close()

	svc := NewActionGatewayService(godo.NewClient(srv.Client()))
	resp, err := svc.ExecuteCode(context.Background(), ActionGatewayDataPlaneTarget{BaseURL: srv.URL}, &ActionGatewayCodeRequest{
		Code: "print('hi')",
	})
	require.NoError(t, err)
	assert.Equal(t, "succeeded", resp.Status)
	require.NotNil(t, resp.Output)
	assert.Equal(t, "hi\n", resp.Output.Stdout)
	assert.Equal(t, 0, resp.Output.ExitCode)
}

func TestActionGatewayDataPlane_DecideApprovalRoutes(t *testing.T) {
	cases := []struct {
		name           string
		target         ActionGatewayDataPlaneTarget
		req            ActionGatewayApprovalRequest
		wantPath       string
		wantEndpointHd string
		wantSessionHd  string
		wantDecision   string
	}{
		{
			name:         "default endpoint header-targeted route",
			target:       ActionGatewayDataPlaneTarget{},
			req:          ActionGatewayApprovalRequest{ApprovalID: "appr-1", Decision: "approve"},
			wantPath:     "/approvals/appr-1",
			wantDecision: "approve",
		},
		{
			name:         "session route",
			target:       ActionGatewayDataPlaneTarget{SessionID: "sess-1"},
			req:          ActionGatewayApprovalRequest{ApprovalID: "appr-2", Decision: "deny"},
			wantPath:     "/approvals/session/sess-1/appr-2",
			wantDecision: "deny",
		},
		{
			name:         "endpoint route",
			target:       ActionGatewayDataPlaneTarget{EndpointID: "ep-1"},
			req:          ActionGatewayApprovalRequest{ApprovalID: "appr-3", Decision: "approve"},
			wantPath:     "/approvals/endpoint/ep-1/appr-3",
			wantDecision: "approve",
		},
		{
			name:         "endpoint version route",
			target:       ActionGatewayDataPlaneTarget{EndpointID: "ep-1", VersionID: "ep-1.v2"},
			req:          ActionGatewayApprovalRequest{ApprovalID: "appr-4", Decision: "approve"},
			wantPath:     "/approvals/endpoint/ep-1/version/ep-1.v2/appr-4",
			wantDecision: "approve",
		},
		{
			name:         "explicit decide path clears conflicting headers",
			target:       ActionGatewayDataPlaneTarget{SessionID: "sess-1"},
			req:          ActionGatewayApprovalRequest{DecidePath: "/approvals/session/sess-1/appr-5", Decision: "approve"},
			wantPath:     "/approvals/session/sess-1/appr-5",
			wantDecision: "approve",
		},
		{
			name:           "header-targeted decide path preserves endpoint header",
			target:         ActionGatewayDataPlaneTarget{EndpointID: "ep-9"},
			req:            ActionGatewayApprovalRequest{DecidePath: "/approvals/appr-6", Decision: "approve"},
			wantPath:       "/approvals/appr-6",
			wantEndpointHd: "ep-9",
			wantDecision:   "approve",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotPath, gotEp, gotSess string
			var gotBody map[string]string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPath = r.URL.Path
				gotEp = r.Header.Get(headerActionGatewayEndpointID)
				gotSess = r.Header.Get(headerActionGatewaySessionID)
				require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"appr","status":"approved","expires_at":"2026-12-10T21:00:00Z"}`))
			}))
			defer srv.Close()

			tc.target.BaseURL = srv.URL
			svc := NewActionGatewayService(godo.NewClient(srv.Client()))
			resp, err := svc.DecideApproval(context.Background(), tc.target, &tc.req)
			require.NoError(t, err)
			assert.Equal(t, tc.wantPath, gotPath)
			assert.Equal(t, tc.wantEndpointHd, gotEp)
			assert.Equal(t, tc.wantSessionHd, gotSess)
			assert.Equal(t, tc.wantDecision, gotBody["decision"])
			assert.Equal(t, "approved", resp.Status)
		})
	}

	t.Run("rejects invalid decide path", func(t *testing.T) {
		svc := NewActionGatewayService(godo.NewClient(nil))
		for _, bad := range []string{
			"https://evil.example/approvals/1",
			"/approvals/",
			"/approvals/../secrets",
			"/approvals//double",
			"/approvals/id?extra=1",
			"/approvals/id#frag",
			"/approvals/id\\evil",
			"/approvals/id with space",
		} {
			_, err := svc.DecideApproval(context.Background(), ActionGatewayDataPlaneTarget{}, &ActionGatewayApprovalRequest{
				DecidePath: bad,
				Decision:   "approve",
			})
			require.Error(t, err, bad)
		}
	})
}

func TestActionGatewayDataPlane_RefusesCrossOriginRedirect(t *testing.T) {
	otherHit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer origin.Close()

	svc := NewActionGatewayService(godo.NewClient(origin.Client()))
	_, err := svc.ListDataPlaneTools(context.Background(), ActionGatewayDataPlaneTarget{BaseURL: origin.URL}, nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "cross-origin redirect refused")
	assert.False(t, otherHit)
}

func TestActionGatewayDataPlaneError_TruncatesLargeRawBody(t *testing.T) {
	huge := make([]byte, 512)
	for i := range huge {
		huge[i] = 'x'
	}
	err := &ActionGatewayDataPlaneError{StatusCode: http.StatusBadGateway, RawBody: string(huge)}
	msg := err.Error()
	assert.Less(t, len(msg), 320)
	assert.Contains(t, msg, "...")
}

func TestActionGatewayDataPlane_StructuredErrorEnvelope(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{
			"status": "failed",
			"call_id": "call_bad",
			"error": {
				"class": "invalid_argument",
				"message": "Field queries[0].use_case is required.",
				"retriable": false,
				"recovery_hint": "fix_args"
			}
		}`))
	}))
	defer srv.Close()

	svc := NewActionGatewayService(godo.NewClient(srv.Client()))
	_, err := svc.SearchDataPlaneTools(context.Background(), ActionGatewayDataPlaneTarget{BaseURL: srv.URL}, &ActionGatewayDataPlaneSearchRequest{
		Queries: []ActionGatewayDataPlaneSearchQuery{{UseCase: "x"}},
	})
	require.Error(t, err)

	var dpErr *ActionGatewayDataPlaneError
	require.True(t, errors.As(err, &dpErr))
	assert.Equal(t, http.StatusBadRequest, dpErr.StatusCode)
	assert.Equal(t, "call_bad", dpErr.CallID)
	require.NotNil(t, dpErr.Envelope)
	assert.Equal(t, "invalid_argument", dpErr.Envelope.Class)
	assert.Contains(t, err.Error(), "invalid_argument")
	assert.Contains(t, err.Error(), "fix_args")
	assert.Contains(t, err.Error(), "call_bad")
}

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

package do_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const testHolderID = "01a0ef1a-d873-793d-ae6a-5dd6239be62a"

// sandboxTestService serves handler on a throwaway server and returns a
// service bound to it.
func sandboxTestService(t *testing.T, handler http.HandlerFunc) do.SandboxesService {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client, err := godo.New(nil, godo.SetBaseURL(srv.URL+"/"))
	require.NoError(t, err)
	return do.NewSandboxesService(client)
}

func sandboxJSON(id, name string, state godo.SandboxState) string {
	return fmt.Sprintf(`{"sandbox_id":%q,"template":"coding-base","state":%q,"name":%q}`, id, state, name)
}

func TestSandboxesService_ListResendsFiltersOnEveryPage(t *testing.T) {
	var queries []url.Values
	svc := sandboxTestService(t, func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query())
		if r.URL.Query().Get("page_token") == "" {
			fmt.Fprint(w, `{"sandboxes":[`+sandboxJSON("a", "", godo.SandboxStateRunning)+`],"next_page_token":"t2"}`)
			return
		}
		fmt.Fprint(w, `{"sandboxes":[`+sandboxJSON("b", "", godo.SandboxStateRunning)+`]}`)
	})

	list, err := svc.List(&godo.SandboxListOptions{
		State:    godo.SandboxStateRunning,
		Name:     "n",
		Labels:   map[string]string{"rollout": "r-1", "launch": "l-1"},
		Template: "coding-base",
	})
	require.NoError(t, err)
	assert.Len(t, list, 2)
	require.Len(t, queries, 2)
	for i, q := range queries {
		assert.Equal(t, []string{"launch:l-1", "rollout:r-1"}, q["label"], "page %d", i)
		assert.Equal(t, "n", q.Get("name"), "page %d", i)
		assert.Equal(t, "coding-base", q.Get("template"), "page %d", i)
		assert.Equal(t, "SANDBOX_STATE_RUNNING", q.Get("state"), "page %d", i)
	}
	assert.Equal(t, "t2", queries[1].Get("page_token"))
}

func TestSandboxesService_GetByNameOrID(t *testing.T) {
	var paths []string
	svc := sandboxTestService(t, func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path+"?"+r.URL.RawQuery)
		if r.URL.Path == "/v2/sandboxes/"+testHolderID {
			fmt.Fprint(w, `{"sandbox":`+sandboxJSON(testHolderID, "", godo.SandboxStateRunning)+`}`)
			return
		}
		fmt.Fprint(w, `{"sandboxes":[`+sandboxJSON("sb-1", "launch-7f3a", godo.SandboxStateRunning)+`]}`)
	})

	sb, err := svc.GetByNameOrID(testHolderID)
	require.NoError(t, err)
	assert.Equal(t, testHolderID, sb.ID)

	sb, err = svc.GetByNameOrID("launch-7f3a")
	require.NoError(t, err)
	assert.Equal(t, "sb-1", sb.ID)
	assert.Equal(t, []string{"/v2/sandboxes/" + testHolderID + "?", "/v2/sandboxes?name=launch-7f3a"}, paths)
}

func TestSandboxesService_GetOrCreate(t *testing.T) {
	var bodies []map[string]any
	svc := sandboxTestService(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /v2/sandboxes":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			bodies = append(bodies, body)
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"id":"name_conflict","message":"name taken","sandbox_id":"`+testHolderID+`"}`)
		case "GET /v2/sandboxes/" + testHolderID:
			fmt.Fprint(w, `{"sandbox":`+sandboxJSON(testHolderID, "launch-7f3a", godo.SandboxStatePaused)+`}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusInternalServerError)
		}
	})

	off := false
	sb, created, err := svc.GetOrCreate(&godo.SandboxCreateRequest{
		Template:            "other",
		SizeSlug:            "s-1vcpu-2gb",
		AllowInternetAccess: &off,
		EnvVars:             map[string]string{"A": "1"},
		IngressPorts:        []int64{3000},
		Name:                "launch-7f3a",
		Labels:              map[string]string{"launch": "launch-7f3a"},
	})
	require.NoError(t, err)
	assert.False(t, created)
	assert.Equal(t, testHolderID, sb.ID)
	assert.Equal(t, godo.SandboxStatePaused, sb.State)
	require.Len(t, bodies, 1)
	assert.Equal(t, map[string]any{
		"template":              "other",
		"size_slug":             "s-1vcpu-2gb",
		"allow_internet_access": false,
		"env_vars":              map[string]any{"A": "1"},
		"ingress_ports":         []any{float64(3000)},
		"name":                  "launch-7f3a",
		"labels":                map[string]any{"launch": "launch-7f3a"},
	}, bodies[0], "every create field reaches the API")
}

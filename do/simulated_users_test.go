/*
Copyright 2018 The Doctl Authors All rights reserved.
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
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newSimulatedUserTestService(t *testing.T, handler http.HandlerFunc) SimulatedUserService {
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	client, err := godo.New(http.DefaultClient, godo.SetBaseURL(server.URL+"/"))
	require.NoError(t, err)
	return NewSimulatedUserService(client, false)
}

func TestSimulatedUserServiceRequests(t *testing.T) {
	var got []string
	svc := newSimulatedUserTestService(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, fmt.Sprintf("%s %s %s", r.Method, r.URL.RequestURI(), body))
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/eval-harness/simulation_users":
			w.WriteHeader(http.StatusCreated)
			fmt.Fprint(w, `{"uuid":"user-1","name":"alice","persona":"curious","simulator_model_uuid":"model-1","simulator_model_name":"sim-v1"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/eval-harness/simulation_users/user-1":
			fmt.Fprint(w, `{"uuid":"user-1","name":"alice","persona":"curious","simulator_model_uuid":"model-1","simulator_model_name":"sim-v1"}`)
		case r.Method == http.MethodDelete && r.URL.EscapedPath() == "/v1/eval-harness/simulation_users/user%2F1":
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.EscapedPath())
		}
	})

	created, err := svc.Create(&SimulatedUserCreateRequest{
		Name:               "alice",
		Persona:            "curious",
		SimulatorModelUUID: "model-1",
	})
	require.NoError(t, err)
	assert.Equal(t, "user-1", created.UUID)
	assert.Equal(t, "alice", created.Name)
	assert.Equal(t, "curious", created.Persona)
	assert.Equal(t, "model-1", created.SimulatorModelUUID)

	gotUser, err := svc.Get("user-1")
	require.NoError(t, err)
	assert.Equal(t, "user-1", gotUser.UUID)
	assert.Equal(t, "sim-v1", gotUser.SimulatorModelName)

	require.NoError(t, svc.Delete("user/1"))

	assert.Equal(t, []string{
		`POST /v1/eval-harness/simulation_users {"name":"alice","persona":"curious","simulator_model_uuid":"model-1"}` + "\n",
		`GET /v1/eval-harness/simulation_users/user-1 `,
		`DELETE /v1/eval-harness/simulation_users/user%2F1 `,
	}, got)
}

func TestSimulatedUserServiceListPaginates(t *testing.T) {
	var uris []string
	svc := newSimulatedUserTestService(t, func(w http.ResponseWriter, r *http.Request) {
		uris = append(uris, r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page_token") {
		case "":
			fmt.Fprint(w, `{"simulation_users":[{"uuid":"u-a","name":"alice"}],"next_page_token":"next"}`)
		case "next":
			fmt.Fprint(w, `{"simulation_users":[{"uuid":"u-b","name":"bob"}]}`)
		default:
			t.Errorf("unexpected page_token %q", r.URL.Query().Get("page_token"))
		}
		assert.Equal(t, "100", r.URL.Query().Get("limit"))
		assert.Equal(t, "ali", r.URL.Query().Get("q"))
		assert.Equal(t, "name", r.URL.Query().Get("sort_by"))
		assert.Equal(t, "asc", r.URL.Query().Get("sort_direction"))
		assert.Empty(t, r.URL.Query().Get("page"))
		assert.Empty(t, r.URL.Query().Get("per_page"))
	})

	users, err := svc.List(SimulatedUserListOptions{
		Search:        "ali",
		SortBy:        "name",
		SortDirection: "asc",
	})
	require.NoError(t, err)
	require.Len(t, users, 2)
	assert.Equal(t, "u-a", users[0].UUID)
	assert.Equal(t, "u-b", users[1].UUID)
	assert.Equal(t, []string{
		"/v1/eval-harness/simulation_users?limit=100&q=ali&sort_by=name&sort_direction=asc",
		"/v1/eval-harness/simulation_users?limit=100&page_token=next&q=ali&sort_by=name&sort_direction=asc",
	}, uris)
}

func TestSimulatedUserServiceListOmitsEmptyQuery(t *testing.T) {
	var uri string
	svc := newSimulatedUserTestService(t, func(w http.ResponseWriter, r *http.Request) {
		uri = r.URL.RequestURI()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"simulation_users":[]}`)
	})

	_, err := svc.List(SimulatedUserListOptions{})
	require.NoError(t, err)
	assert.Equal(t, "/v1/eval-harness/simulation_users?limit=100", uri)
}

func TestSimulatedUserServicePreview(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"simulation_users":[]}`)
	}))
	t.Cleanup(server.Close)
	client, err := godo.New(http.DefaultClient, godo.SetBaseURL(server.URL+"/"))
	require.NoError(t, err)

	_, err = NewSimulatedUserService(client, true).List(SimulatedUserListOptions{})
	require.NoError(t, err)
	assert.Equal(t, "/v1/eval-harness/preview/simulation_users", gotPath)
}

func TestSimulatedUserServiceErrors(t *testing.T) {
	svc := newSimulatedUserTestService(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusConflict)
		fmt.Fprint(w, `{"error":{"code":"conflict","message":"name already exists"}}`)
	})
	_, err := svc.Create(&SimulatedUserCreateRequest{Name: "alice", Persona: "p", SimulatorModelUUID: "m"})
	var apiErr *godo.ErrorResponse
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, http.StatusConflict, apiErr.Response.StatusCode)
	assert.Contains(t, err.Error(), "name already exists")
}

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
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/digitalocean/godo"
)

// SimulatedUser is a reusable persona plus simulator model.
type SimulatedUser struct {
	UUID               string    `json:"uuid"`
	Name               string    `json:"name"`
	Persona            string    `json:"persona"`
	SimulatorModelUUID string    `json:"simulator_model_uuid"`
	SimulatorModelName string    `json:"simulator_model_name"`
	CreatedAt          time.Time `json:"created_at"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// SimulatedUserCreateRequest creates a simulated user.
type SimulatedUserCreateRequest struct {
	Name               string `json:"name"`
	Persona            string `json:"persona"`
	SimulatorModelUUID string `json:"simulator_model_uuid"`
}

// SimulatedUserListOptions filters and sorts a simulated user list.
type SimulatedUserListOptions struct {
	Search        string
	SortBy        string
	SortDirection string
}

// SimulatedUserService is the Simulated User API.
type SimulatedUserService interface {
	Create(req *SimulatedUserCreateRequest) (*SimulatedUser, error)
	Get(uuid string) (*SimulatedUser, error)
	List(opts SimulatedUserListOptions) ([]SimulatedUser, error)
	Delete(uuid string) error
}

type simulatedUserService struct {
	client   *godo.Client
	basePath string
}

var _ SimulatedUserService = &simulatedUserService{}

// NewSimulatedUserService builds a SimulatedUserService on the shared API
// client, so it uses the same token, base URL, and retry policy as every other
// command. preview sends requests to the preview lane instead of production.
func NewSimulatedUserService(client *godo.Client, preview bool) SimulatedUserService {
	basePath := harborBasePath
	if preview {
		basePath = harborPreviewBasePath
	}
	return &simulatedUserService{client: client, basePath: basePath}
}

func (s *simulatedUserService) do(method, path string, body any, out any) (*godo.Response, error) {
	ctx := context.TODO()
	req, err := s.client.NewRequest(ctx, method, s.basePath+path, body)
	if err != nil {
		return nil, err
	}
	var raw json.RawMessage
	resp, err := s.client.Do(ctx, req, &raw)
	if err != nil {
		return resp, err
	}
	if out != nil && len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, out); err != nil {
			return resp, fmt.Errorf("decoding the %s %s response: %w", method, path, err)
		}
	}
	return resp, nil
}

const simulatedUsersPath = "/simulation_users"

func simulatedUserPath(uuid string) string {
	return simulatedUsersPath + "/" + url.PathEscape(uuid)
}

func (s *simulatedUserService) Create(req *SimulatedUserCreateRequest) (*SimulatedUser, error) {
	var out SimulatedUser
	if _, err := s.do(http.MethodPost, simulatedUsersPath, req, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (s *simulatedUserService) Get(uuid string) (*SimulatedUser, error) {
	var out SimulatedUser
	if _, err := s.do(http.MethodGet, simulatedUserPath(uuid), nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// simulatedUserListLimit is the largest page GET /simulation_users accepts.
// List asks for that many and follows next_page_token until the last page.
const simulatedUserListLimit = 100

func (s *simulatedUserService) List(opts SimulatedUserListOptions) ([]SimulatedUser, error) {
	users := []SimulatedUser{}
	token := ""
	for {
		q := url.Values{}
		q.Set("limit", strconv.Itoa(simulatedUserListLimit))
		if opts.Search != "" {
			q.Set("q", opts.Search)
		}
		if opts.SortBy != "" {
			q.Set("sort_by", opts.SortBy)
		}
		if opts.SortDirection != "" {
			q.Set("sort_direction", opts.SortDirection)
		}
		if token != "" {
			q.Set("page_token", token)
		}
		var page struct {
			SimulationUsers []SimulatedUser `json:"simulation_users"`
			NextPageToken   string          `json:"next_page_token"`
		}
		if _, err := s.do(http.MethodGet, simulatedUsersPath+"?"+q.Encode(), nil, &page); err != nil {
			return nil, err
		}
		if len(page.SimulationUsers) > 0 {
			users = append(users, page.SimulationUsers...)
		}
		if page.NextPageToken == "" || page.NextPageToken == token {
			return users, nil
		}
		token = page.NextPageToken
	}
}

func (s *simulatedUserService) Delete(uuid string) error {
	_, err := s.do(http.MethodDelete, simulatedUserPath(uuid), nil, nil)
	return err
}

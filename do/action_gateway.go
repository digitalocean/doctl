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

	"github.com/digitalocean/godo"
)

//go:generate go run go.uber.org/mock/mockgen -source action_gateway.go -package=mocks -destination mocks/ActionGatewayService.go ActionGatewayService

// ActionGatewayService interacts with DigitalOcean's Action Gateway control
// plane (/v2/action-gateway/*) and data plane (https://actions.do-ai.run).
type ActionGatewayService interface {
	// Data plane (https://actions.do-ai.run)
	ListDataPlaneTools(ctx context.Context, target ActionGatewayDataPlaneTarget, opt *ActionGatewayDataPlaneListToolsOptions) (*ActionGatewayDataPlaneToolsResponse, error)
	SearchDataPlaneTools(ctx context.Context, target ActionGatewayDataPlaneTarget, req *ActionGatewayDataPlaneSearchRequest) (*ActionGatewayDataPlaneSearchResponse, error)
	InvokeTools(ctx context.Context, target ActionGatewayDataPlaneTarget, req *ActionGatewayInvokeRequest) (*ActionGatewayInvokeResponse, error)
	ExecuteCode(ctx context.Context, target ActionGatewayDataPlaneTarget, req *ActionGatewayCodeRequest) (*ActionGatewayCodeResponse, error)
	DecideApproval(ctx context.Context, target ActionGatewayDataPlaneTarget, req *ActionGatewayApprovalRequest) (*ActionGatewayApprovalResponse, error)

	// Tools & catalog
	ListTools(ctx context.Context, opt *godo.ActionGatewayToolListOptions) (*godo.ActionGatewayToolsResponse, error)
	ListToolkits(ctx context.Context) (*godo.ActionGatewayToolkitsResponse, error)
	ListProviders(ctx context.Context) (*godo.ActionGatewayProvidersResponse, error)
	SearchTools(ctx context.Context, opt *godo.ActionGatewayToolSearchOptions) (*godo.ActionGatewaySearchToolsResponse, error)
	SearchProviders(ctx context.Context, opt *godo.ActionGatewayProviderSearchOptions) (*godo.ActionGatewaySearchProvidersResponse, error)
	ListProviderHealth(ctx context.Context, opt *godo.ActionGatewayHealthOptions) (*godo.ActionGatewayProviderHealthResponse, error)
	ListToolHealth(ctx context.Context, opt *godo.ActionGatewayHealthOptions) (*godo.ActionGatewayToolHealthResponse, error)
	GetToolHealth(ctx context.Context, slug string, opt *godo.ActionGatewayToolHealthOptions) (*godo.ActionGatewayGetToolHealthResponse, error)
	ListToolVersions(ctx context.Context, slug string, opt *godo.ActionGatewayCursorOptions) (*godo.ActionGatewayToolVersionsResponse, error)

	// Endpoints
	CreateEndpoint(ctx context.Context, req *godo.ActionGatewayEndpointCreateRequest) (*godo.ActionGatewayEndpointPublishResponse, error)
	ListEndpoints(ctx context.Context, opt *godo.ActionGatewayEndpointListOptions) (*godo.ActionGatewayEndpointsResponse, error)
	SearchEndpoints(ctx context.Context, opt *godo.ActionGatewayEndpointSearchOptions) (*godo.ActionGatewayEndpointsResponse, error)
	GetEndpoint(ctx context.Context, endpointID string) (*godo.ActionGatewayEndpointResponse, error)
	UpdateEndpoint(ctx context.Context, endpointID string, req *godo.ActionGatewayEndpointUpdateRequest) (*godo.ActionGatewayEndpointResponse, error)
	DeleteEndpoint(ctx context.Context, endpointID string) error
	ListEndpointVersions(ctx context.Context, endpointID string, opt *godo.ActionGatewayCursorOptions) (*godo.ActionGatewayEndpointVersionsResponse, error)
	CreateEndpointVersion(ctx context.Context, endpointID string, req *godo.ActionGatewayEndpointVersionSpec) (*godo.ActionGatewayEndpointPublishResponse, error)
	PromoteEndpointVersion(ctx context.Context, endpointID string, req *godo.ActionGatewayEndpointPromotionRequest) (*godo.ActionGatewayEndpointPublishResponse, error)
	GetEndpointVersion(ctx context.Context, versionID string) (*godo.ActionGatewayEndpointVersionResponse, error)
	DeleteEndpointVersion(ctx context.Context, versionID string) error

	// Connections
	CreateConnection(ctx context.Context, req *godo.ActionGatewayConnectionCreateRequest) (*godo.ActionGatewayConnectionResponse, error)
	ListConnections(ctx context.Context, opt *godo.ActionGatewayConnectionListOptions) (*godo.ActionGatewayConnectionsResponse, error)
	GetConnection(ctx context.Context, id string) (*godo.ActionGatewayConnectionResponse, error)
	DeleteConnection(ctx context.Context, id string) (*godo.ActionGatewayConnectionResponse, error)

	// Provider credentials
	CreateProviderCredential(ctx context.Context, req *godo.ActionGatewayProviderCredentialCreateRequest) (*godo.ActionGatewayProviderCredentialResponse, error)
	ListProviderCredentials(ctx context.Context, opt *godo.ActionGatewayProviderCredentialListOptions) (*godo.ActionGatewayProviderCredentialsResponse, error)
	GetProviderCredential(ctx context.Context, id string) (*godo.ActionGatewayProviderCredentialResponse, error)
	UpdateProviderCredential(ctx context.Context, id string, req *godo.ActionGatewayProviderCredentialUpdateRequest) (*godo.ActionGatewayProviderCredentialResponse, error)
	DeleteProviderCredential(ctx context.Context, id string) (*godo.ActionGatewayProviderCredentialResponse, error)
}

type actionGatewayService struct {
	client *godo.Client
}

var _ ActionGatewayService = (*actionGatewayService)(nil)

// NewActionGatewayService creates an ActionGatewayService backed by godoClient.
func NewActionGatewayService(godoClient *godo.Client) ActionGatewayService {
	return &actionGatewayService{client: godoClient}
}

func (s *actionGatewayService) ListTools(ctx context.Context, opt *godo.ActionGatewayToolListOptions) (*godo.ActionGatewayToolsResponse, error) {
	resp, _, err := s.client.ActionGateway.Tools.List(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) ListToolkits(ctx context.Context) (*godo.ActionGatewayToolkitsResponse, error) {
	resp, _, err := s.client.ActionGateway.Tools.ListToolkits(ctx)
	return resp, err
}

func (s *actionGatewayService) ListProviders(ctx context.Context) (*godo.ActionGatewayProvidersResponse, error) {
	resp, _, err := s.client.ActionGateway.Tools.ListProviders(ctx)
	return resp, err
}

func (s *actionGatewayService) SearchTools(ctx context.Context, opt *godo.ActionGatewayToolSearchOptions) (*godo.ActionGatewaySearchToolsResponse, error) {
	resp, _, err := s.client.ActionGateway.Tools.Search(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) SearchProviders(ctx context.Context, opt *godo.ActionGatewayProviderSearchOptions) (*godo.ActionGatewaySearchProvidersResponse, error) {
	resp, _, err := s.client.ActionGateway.Tools.SearchProviders(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) ListProviderHealth(ctx context.Context, opt *godo.ActionGatewayHealthOptions) (*godo.ActionGatewayProviderHealthResponse, error) {
	resp, _, err := s.client.ActionGateway.Tools.ListProviderHealth(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) ListToolHealth(ctx context.Context, opt *godo.ActionGatewayHealthOptions) (*godo.ActionGatewayToolHealthResponse, error) {
	resp, _, err := s.client.ActionGateway.Tools.ListHealth(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) GetToolHealth(ctx context.Context, slug string, opt *godo.ActionGatewayToolHealthOptions) (*godo.ActionGatewayGetToolHealthResponse, error) {
	resp, _, err := s.client.ActionGateway.Tools.GetHealth(ctx, slug, opt)
	return resp, err
}

func (s *actionGatewayService) ListToolVersions(ctx context.Context, slug string, opt *godo.ActionGatewayCursorOptions) (*godo.ActionGatewayToolVersionsResponse, error) {
	resp, _, err := s.client.ActionGateway.Tools.ListVersions(ctx, slug, opt)
	return resp, err
}

func (s *actionGatewayService) CreateEndpoint(ctx context.Context, req *godo.ActionGatewayEndpointCreateRequest) (*godo.ActionGatewayEndpointPublishResponse, error) {
	resp, _, err := s.client.ActionGateway.Endpoints.Create(ctx, req)
	return resp, err
}

func (s *actionGatewayService) ListEndpoints(ctx context.Context, opt *godo.ActionGatewayEndpointListOptions) (*godo.ActionGatewayEndpointsResponse, error) {
	resp, _, err := s.client.ActionGateway.Endpoints.List(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) SearchEndpoints(ctx context.Context, opt *godo.ActionGatewayEndpointSearchOptions) (*godo.ActionGatewayEndpointsResponse, error) {
	resp, _, err := s.client.ActionGateway.Endpoints.Search(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) GetEndpoint(ctx context.Context, endpointID string) (*godo.ActionGatewayEndpointResponse, error) {
	resp, _, err := s.client.ActionGateway.Endpoints.Get(ctx, endpointID)
	return resp, err
}

func (s *actionGatewayService) UpdateEndpoint(ctx context.Context, endpointID string, req *godo.ActionGatewayEndpointUpdateRequest) (*godo.ActionGatewayEndpointResponse, error) {
	resp, _, err := s.client.ActionGateway.Endpoints.Update(ctx, endpointID, req)
	return resp, err
}

func (s *actionGatewayService) DeleteEndpoint(ctx context.Context, endpointID string) error {
	_, err := s.client.ActionGateway.Endpoints.Delete(ctx, endpointID)
	return err
}

func (s *actionGatewayService) ListEndpointVersions(ctx context.Context, endpointID string, opt *godo.ActionGatewayCursorOptions) (*godo.ActionGatewayEndpointVersionsResponse, error) {
	resp, _, err := s.client.ActionGateway.Endpoints.ListVersions(ctx, endpointID, opt)
	return resp, err
}

func (s *actionGatewayService) CreateEndpointVersion(ctx context.Context, endpointID string, req *godo.ActionGatewayEndpointVersionSpec) (*godo.ActionGatewayEndpointPublishResponse, error) {
	resp, _, err := s.client.ActionGateway.Endpoints.CreateVersion(ctx, endpointID, req)
	return resp, err
}

func (s *actionGatewayService) PromoteEndpointVersion(ctx context.Context, endpointID string, req *godo.ActionGatewayEndpointPromotionRequest) (*godo.ActionGatewayEndpointPublishResponse, error) {
	resp, _, err := s.client.ActionGateway.Endpoints.PromoteVersion(ctx, endpointID, req)
	return resp, err
}

func (s *actionGatewayService) GetEndpointVersion(ctx context.Context, versionID string) (*godo.ActionGatewayEndpointVersionResponse, error) {
	resp, _, err := s.client.ActionGateway.Endpoints.GetVersion(ctx, versionID)
	return resp, err
}

func (s *actionGatewayService) DeleteEndpointVersion(ctx context.Context, versionID string) error {
	_, err := s.client.ActionGateway.Endpoints.DeleteVersion(ctx, versionID)
	return err
}

func (s *actionGatewayService) CreateConnection(ctx context.Context, req *godo.ActionGatewayConnectionCreateRequest) (*godo.ActionGatewayConnectionResponse, error) {
	resp, _, err := s.client.ActionGateway.Connections.Create(ctx, req)
	return resp, err
}

func (s *actionGatewayService) ListConnections(ctx context.Context, opt *godo.ActionGatewayConnectionListOptions) (*godo.ActionGatewayConnectionsResponse, error) {
	resp, _, err := s.client.ActionGateway.Connections.List(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) GetConnection(ctx context.Context, id string) (*godo.ActionGatewayConnectionResponse, error) {
	resp, _, err := s.client.ActionGateway.Connections.Get(ctx, id)
	return resp, err
}

func (s *actionGatewayService) DeleteConnection(ctx context.Context, id string) (*godo.ActionGatewayConnectionResponse, error) {
	resp, _, err := s.client.ActionGateway.Connections.Delete(ctx, id)
	return resp, err
}

func (s *actionGatewayService) CreateProviderCredential(ctx context.Context, req *godo.ActionGatewayProviderCredentialCreateRequest) (*godo.ActionGatewayProviderCredentialResponse, error) {
	resp, _, err := s.client.ActionGateway.ProviderCredentials.Create(ctx, req)
	return resp, err
}

func (s *actionGatewayService) ListProviderCredentials(ctx context.Context, opt *godo.ActionGatewayProviderCredentialListOptions) (*godo.ActionGatewayProviderCredentialsResponse, error) {
	resp, _, err := s.client.ActionGateway.ProviderCredentials.List(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) GetProviderCredential(ctx context.Context, id string) (*godo.ActionGatewayProviderCredentialResponse, error) {
	resp, _, err := s.client.ActionGateway.ProviderCredentials.Get(ctx, id)
	return resp, err
}

func (s *actionGatewayService) UpdateProviderCredential(ctx context.Context, id string, req *godo.ActionGatewayProviderCredentialUpdateRequest) (*godo.ActionGatewayProviderCredentialResponse, error) {
	resp, _, err := s.client.ActionGateway.ProviderCredentials.Update(ctx, id, req)
	return resp, err
}

func (s *actionGatewayService) DeleteProviderCredential(ctx context.Context, id string) (*godo.ActionGatewayProviderCredentialResponse, error) {
	resp, _, err := s.client.ActionGateway.ProviderCredentials.Delete(ctx, id)
	return resp, err
}

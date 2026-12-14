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

	// Toolbelts
	CreateToolbelt(ctx context.Context, req *godo.ActionGatewayToolbeltCreateRequest) (*godo.ActionGatewayToolbeltResponse, error)
	ListToolbelts(ctx context.Context, opt *godo.ActionGatewayToolbeltsListOptions) (*godo.ActionGatewayToolbeltsResponse, error)
	SearchToolbelts(ctx context.Context, opt *godo.ActionGatewayToolbeltsSearchOptions) (*godo.ActionGatewaySearchToolbeltsResponse, error)
	GetToolbelt(ctx context.Context, name string, opt *godo.ActionGatewayGetToolbeltOptions) (*godo.ActionGatewayGetToolbeltResponse, error)
	DeleteToolbelt(ctx context.Context, name string) (*godo.ActionGatewayToolbeltResponse, error)
	AddToolbeltTools(ctx context.Context, name string, req *godo.ActionGatewayToolbeltToolsRequest) (*godo.ActionGatewayToolbeltResponse, error)
	RemoveToolbeltTools(ctx context.Context, name string, req *godo.ActionGatewayToolbeltToolsRequest) (*godo.ActionGatewayToolbeltResponse, error)
	ListToolbeltProviders(ctx context.Context, name string, opt *godo.ActionGatewayToolbeltProviderOptions) (*godo.ActionGatewayToolbeltProvidersResponse, error)
	ListToolbeltProviderTools(ctx context.Context, name, provider string, opt *godo.ActionGatewayToolbeltProviderOptions) (*godo.ActionGatewayToolbeltProviderToolsResponse, error)

	// MCP servers
	CreateMCPServer(ctx context.Context, req *godo.ActionGatewayMCPServerCreateRequest) (*godo.ActionGatewayMCPServerResponse, error)
	ListMCPServers(ctx context.Context) (*godo.ActionGatewayMCPServersResponse, error)
	GetMCPServer(ctx context.Context, ref string) (*godo.ActionGatewayMCPServerResponse, error)
	UpdateMCPServer(ctx context.Context, ref string, req *godo.ActionGatewayMCPServerUpdateRequest) (*godo.ActionGatewayMCPServerResponse, error)
	DeleteMCPServer(ctx context.Context, ref string) (*godo.ActionGatewayMCPServerResponse, error)
	ResyncMCPServer(ctx context.Context, ref string, req *godo.ActionGatewayMCPServerResyncRequest) (*godo.ActionGatewayMCPServerResyncResponse, error)
	ListMCPServerTools(ctx context.Context, ref string) (*godo.ActionGatewayMCPServerToolsResponse, error)
	UpdateMCPServerTools(ctx context.Context, ref string, req *godo.ActionGatewayMCPServerToolsUpdateRequest) (*godo.ActionGatewayMCPServerToolsResponse, error)

	// Output views
	CreateOutputView(ctx context.Context, req *godo.ActionGatewayOutputViewCreateRequest) (*godo.ActionGatewayOutputViewResponse, error)
	PreviewOutputView(ctx context.Context, req *godo.ActionGatewayOutputViewPreviewRequest) (*godo.ActionGatewayOutputViewResponse, error)
	ListOutputViews(ctx context.Context, opt *godo.ActionGatewayOutputViewListOptions) (*godo.ActionGatewayOutputViewsResponse, error)
	GetOutputView(ctx context.Context, viewID string) (*godo.ActionGatewayOutputViewResponse, error)
	DeleteOutputView(ctx context.Context, viewID string) (*godo.ActionGatewayOutputViewResponse, error)

	// Sessions
	CreateSession(ctx context.Context, req *godo.ActionGatewaySessionCreateRequest) (*godo.ActionGatewaySessionCreateResponse, error)
	ListSessions(ctx context.Context, opt *godo.ActionGatewaySessionListOptions) (*godo.ActionGatewaySessionsResponse, error)
	SearchSessions(ctx context.Context, opt *godo.ActionGatewaySessionSearchOptions) (*godo.ActionGatewaySearchSessionsResponse, error)
	DeleteSession(ctx context.Context, urn string) error

	// Users & actor limits
	ListUsers(ctx context.Context, opt *godo.ActionGatewayUsersListOptions) (*godo.ActionGatewayUsersResponse, error)
	GetUser(ctx context.Context, userID string) (*godo.ActionGatewayUserResponse, error)
	GetActorLimits(ctx context.Context, actorID string) (*godo.ActionGatewayActorLimitsResponse, error)
	SetActorLimits(ctx context.Context, actorID string, req *godo.ActionGatewaySetLimitsRequest) error
	ClearActorLimits(ctx context.Context, actorID string, req *godo.ActionGatewayClearLimitsRequest) error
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

func (s *actionGatewayService) CreateToolbelt(ctx context.Context, req *godo.ActionGatewayToolbeltCreateRequest) (*godo.ActionGatewayToolbeltResponse, error) {
	resp, _, err := s.client.ActionGateway.Toolbelts.Create(ctx, req)
	return resp, err
}

func (s *actionGatewayService) ListToolbelts(ctx context.Context, opt *godo.ActionGatewayToolbeltsListOptions) (*godo.ActionGatewayToolbeltsResponse, error) {
	resp, _, err := s.client.ActionGateway.Toolbelts.List(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) SearchToolbelts(ctx context.Context, opt *godo.ActionGatewayToolbeltsSearchOptions) (*godo.ActionGatewaySearchToolbeltsResponse, error) {
	resp, _, err := s.client.ActionGateway.Toolbelts.Search(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) GetToolbelt(ctx context.Context, name string, opt *godo.ActionGatewayGetToolbeltOptions) (*godo.ActionGatewayGetToolbeltResponse, error) {
	resp, _, err := s.client.ActionGateway.Toolbelts.Get(ctx, name, opt)
	return resp, err
}

func (s *actionGatewayService) DeleteToolbelt(ctx context.Context, name string) (*godo.ActionGatewayToolbeltResponse, error) {
	resp, _, err := s.client.ActionGateway.Toolbelts.Delete(ctx, name)
	return resp, err
}

func (s *actionGatewayService) AddToolbeltTools(ctx context.Context, name string, req *godo.ActionGatewayToolbeltToolsRequest) (*godo.ActionGatewayToolbeltResponse, error) {
	resp, _, err := s.client.ActionGateway.Toolbelts.AddTools(ctx, name, req)
	return resp, err
}

func (s *actionGatewayService) RemoveToolbeltTools(ctx context.Context, name string, req *godo.ActionGatewayToolbeltToolsRequest) (*godo.ActionGatewayToolbeltResponse, error) {
	resp, _, err := s.client.ActionGateway.Toolbelts.RemoveTools(ctx, name, req)
	return resp, err
}

func (s *actionGatewayService) ListToolbeltProviders(ctx context.Context, name string, opt *godo.ActionGatewayToolbeltProviderOptions) (*godo.ActionGatewayToolbeltProvidersResponse, error) {
	resp, _, err := s.client.ActionGateway.Toolbelts.ListProviders(ctx, name, opt)
	return resp, err
}

func (s *actionGatewayService) ListToolbeltProviderTools(ctx context.Context, name, provider string, opt *godo.ActionGatewayToolbeltProviderOptions) (*godo.ActionGatewayToolbeltProviderToolsResponse, error) {
	resp, _, err := s.client.ActionGateway.Toolbelts.ListProviderTools(ctx, name, provider, opt)
	return resp, err
}

func (s *actionGatewayService) CreateMCPServer(ctx context.Context, req *godo.ActionGatewayMCPServerCreateRequest) (*godo.ActionGatewayMCPServerResponse, error) {
	resp, _, err := s.client.ActionGateway.MCPServers.Create(ctx, req)
	return resp, err
}

func (s *actionGatewayService) ListMCPServers(ctx context.Context) (*godo.ActionGatewayMCPServersResponse, error) {
	resp, _, err := s.client.ActionGateway.MCPServers.List(ctx)
	return resp, err
}

func (s *actionGatewayService) GetMCPServer(ctx context.Context, ref string) (*godo.ActionGatewayMCPServerResponse, error) {
	resp, _, err := s.client.ActionGateway.MCPServers.Get(ctx, ref)
	return resp, err
}

func (s *actionGatewayService) UpdateMCPServer(ctx context.Context, ref string, req *godo.ActionGatewayMCPServerUpdateRequest) (*godo.ActionGatewayMCPServerResponse, error) {
	resp, _, err := s.client.ActionGateway.MCPServers.Update(ctx, ref, req)
	return resp, err
}

func (s *actionGatewayService) DeleteMCPServer(ctx context.Context, ref string) (*godo.ActionGatewayMCPServerResponse, error) {
	resp, _, err := s.client.ActionGateway.MCPServers.Delete(ctx, ref)
	return resp, err
}

func (s *actionGatewayService) ResyncMCPServer(ctx context.Context, ref string, req *godo.ActionGatewayMCPServerResyncRequest) (*godo.ActionGatewayMCPServerResyncResponse, error) {
	resp, _, err := s.client.ActionGateway.MCPServers.Resync(ctx, ref, req)
	return resp, err
}

func (s *actionGatewayService) ListMCPServerTools(ctx context.Context, ref string) (*godo.ActionGatewayMCPServerToolsResponse, error) {
	resp, _, err := s.client.ActionGateway.MCPServers.ListTools(ctx, ref)
	return resp, err
}

func (s *actionGatewayService) UpdateMCPServerTools(ctx context.Context, ref string, req *godo.ActionGatewayMCPServerToolsUpdateRequest) (*godo.ActionGatewayMCPServerToolsResponse, error) {
	resp, _, err := s.client.ActionGateway.MCPServers.UpdateTools(ctx, ref, req)
	return resp, err
}

func (s *actionGatewayService) CreateOutputView(ctx context.Context, req *godo.ActionGatewayOutputViewCreateRequest) (*godo.ActionGatewayOutputViewResponse, error) {
	resp, _, err := s.client.ActionGateway.OutputViews.Create(ctx, req)
	return resp, err
}

func (s *actionGatewayService) PreviewOutputView(ctx context.Context, req *godo.ActionGatewayOutputViewPreviewRequest) (*godo.ActionGatewayOutputViewResponse, error) {
	resp, _, err := s.client.ActionGateway.OutputViews.Preview(ctx, req)
	return resp, err
}

func (s *actionGatewayService) ListOutputViews(ctx context.Context, opt *godo.ActionGatewayOutputViewListOptions) (*godo.ActionGatewayOutputViewsResponse, error) {
	resp, _, err := s.client.ActionGateway.OutputViews.List(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) GetOutputView(ctx context.Context, viewID string) (*godo.ActionGatewayOutputViewResponse, error) {
	resp, _, err := s.client.ActionGateway.OutputViews.Get(ctx, viewID)
	return resp, err
}

func (s *actionGatewayService) DeleteOutputView(ctx context.Context, viewID string) (*godo.ActionGatewayOutputViewResponse, error) {
	resp, _, err := s.client.ActionGateway.OutputViews.Delete(ctx, viewID)
	return resp, err
}

func (s *actionGatewayService) CreateSession(ctx context.Context, req *godo.ActionGatewaySessionCreateRequest) (*godo.ActionGatewaySessionCreateResponse, error) {
	resp, _, err := s.client.ActionGateway.Sessions.Create(ctx, req)
	return resp, err
}

func (s *actionGatewayService) ListSessions(ctx context.Context, opt *godo.ActionGatewaySessionListOptions) (*godo.ActionGatewaySessionsResponse, error) {
	resp, _, err := s.client.ActionGateway.Sessions.List(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) SearchSessions(ctx context.Context, opt *godo.ActionGatewaySessionSearchOptions) (*godo.ActionGatewaySearchSessionsResponse, error) {
	resp, _, err := s.client.ActionGateway.Sessions.Search(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) DeleteSession(ctx context.Context, urn string) error {
	_, err := s.client.ActionGateway.Sessions.Delete(ctx, urn)
	return err
}

func (s *actionGatewayService) ListUsers(ctx context.Context, opt *godo.ActionGatewayUsersListOptions) (*godo.ActionGatewayUsersResponse, error) {
	resp, _, err := s.client.ActionGateway.Users.List(ctx, opt)
	return resp, err
}

func (s *actionGatewayService) GetUser(ctx context.Context, userID string) (*godo.ActionGatewayUserResponse, error) {
	resp, _, err := s.client.ActionGateway.Users.Get(ctx, userID)
	return resp, err
}

func (s *actionGatewayService) GetActorLimits(ctx context.Context, actorID string) (*godo.ActionGatewayActorLimitsResponse, error) {
	resp, _, err := s.client.ActionGateway.ActorLimits.Get(ctx, actorID)
	return resp, err
}

func (s *actionGatewayService) SetActorLimits(ctx context.Context, actorID string, req *godo.ActionGatewaySetLimitsRequest) error {
	_, err := s.client.ActionGateway.ActorLimits.Set(ctx, actorID, req)
	return err
}

func (s *actionGatewayService) ClearActorLimits(ctx context.Context, actorID string, req *godo.ActionGatewayClearLimitsRequest) error {
	_, err := s.client.ActionGateway.ActorLimits.Clear(ctx, actorID, req)
	return err
}

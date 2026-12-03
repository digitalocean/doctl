package godo

import (
	"context"
	"net/http"
	"time"
)

const (
	insightsLogExportDestinationsPath = "/v2/insights/log-export/destinations"
	insightsLogExportPoliciesPath     = "/v2/insights/log-export/policies"
	insightsLogExportTestPath         = insightsLogExportDestinationsPath + "/test"
)

// Insights log export delivery statuses. These are the DeliveryStatus enum
// values of the log export API.
const (
	InsightsLogExportDeliveryStatusUnspecified = "DELIVERY_STATUS_UNSPECIFIED"
	// InsightsLogExportDeliveryStatusActive means the last delivery succeeded.
	InsightsLogExportDeliveryStatusActive = "DELIVERY_STATUS_ACTIVE"
	// InsightsLogExportDeliveryStatusError means delivery is failing; see the
	// error for the reason.
	InsightsLogExportDeliveryStatusError = "DELIVERY_STATUS_ERROR"
	// InsightsLogExportDeliveryStatusPending means no delivery has been
	// attempted in the region yet.
	InsightsLogExportDeliveryStatusPending = "DELIVERY_STATUS_PENDING"
	// InsightsLogExportDeliveryStatusStale means the region has not reported
	// for the destination within the staleness cutoff.
	InsightsLogExportDeliveryStatusStale = "DELIVERY_STATUS_STALE"
	// InsightsLogExportDeliveryStatusDisabled means the destination is disabled
	// or no region has an enabled policy for it. It is only ever an overall
	// destination status, never a region status.
	InsightsLogExportDeliveryStatusDisabled = "DELIVERY_STATUS_DISABLED"
)

// Insights log export delivery and test error codes. These are the ErrorCode
// enum values of the log export API.
const (
	InsightsLogExportErrorCodeUnspecified          = "ERROR_CODE_UNSPECIFIED"
	InsightsLogExportErrorCodeAuthenticationFailed = "ERROR_CODE_AUTHENTICATION_FAILED"
	InsightsLogExportErrorCodeForbidden            = "ERROR_CODE_FORBIDDEN"
	InsightsLogExportErrorCodeTimeout              = "ERROR_CODE_TIMEOUT"
	InsightsLogExportErrorCodeDestinationError     = "ERROR_CODE_DESTINATION_ERROR"
	InsightsLogExportErrorCodeTLSError             = "ERROR_CODE_TLS_ERROR"
	InsightsLogExportErrorCodeDNSError             = "ERROR_CODE_DNS_ERROR"
	InsightsLogExportErrorCodeConnectionFailed     = "ERROR_CODE_CONNECTION_FAILED"
)

// Insights log export destination list sort fields.
const (
	InsightsLogExportDestinationSortName      = "name"
	InsightsLogExportDestinationSortCreatedAt = "created_at"
	InsightsLogExportDestinationSortUpdatedAt = "updated_at"
)

// Insights log export policy list sort fields.
const (
	InsightsLogExportPolicySortName      = "name"
	InsightsLogExportPolicySortRegion    = "region"
	InsightsLogExportPolicySortCreatedAt = "created_at"
	InsightsLogExportPolicySortUpdatedAt = "updated_at"
)

// Insights log export list sort directions.
const (
	InsightsLogExportSortAscending  = "asc"
	InsightsLogExportSortDescending = "desc"
)

// InsightsLogExportHeader is a header written with a create, update, or test
// request. Names and values must not contain CR or LF, and names are unique
// within a request, compared case-insensitively.
//
// A non-secret header is stored and later returned in plaintext. A secret
// header (Secret true) is a credential: it is never returned, only reported as
// SecretConfigured on read. On update, an empty Value for a secret keeps the
// stored secret of the same name, so a header list read back from the API can
// be edited and sent again without wiping credentials. On create, or for a new
// name, a secret needs a non-empty Value. The mask literal "********" is
// rejected.
type InsightsLogExportHeader struct {
	Name   string `json:"name"`
	Value  string `json:"value,omitempty"`
	Secret bool   `json:"secret,omitempty"`
	// SecretConfigured is accepted and ignored on write, so the headers of a
	// read response can be echoed into an update.
	SecretConfigured bool `json:"secret_configured,omitempty"`
}

// InsightsLogExportDestinationHeader is a stored header as returned on a
// destination. Value is empty when Secret is true; SecretConfigured then
// reports whether a secret is stored. The gateway may omit false booleans;
// treat a missing value as false.
type InsightsLogExportDestinationHeader struct {
	Name             string `json:"name"`
	Value            string `json:"value,omitempty"`
	Secret           bool   `json:"secret"`
	SecretConfigured bool   `json:"secret_configured"`
}

// WritableHeaders converts the destination's read headers into write headers
// suitable for InsightsLogExportDestinationUpdateRequest. Secret values are
// omitted so an update keeps the stored credential; non-secret values are
// copied. Never pass a nil Headers on update unless you intend to clear every
// header.
func (d *InsightsLogExportDestination) WritableHeaders() []InsightsLogExportHeader {
	if d == nil || len(d.Headers) == 0 {
		return []InsightsLogExportHeader{}
	}
	out := make([]InsightsLogExportHeader, 0, len(d.Headers))
	for _, h := range d.Headers {
		wh := InsightsLogExportHeader{Name: h.Name, Secret: h.Secret}
		if !h.Secret {
			wh.Value = h.Value
		}
		out = append(out, wh)
	}
	return out
}

// InsightsLogExportDeliveryError describes why a delivery or test failed.
type InsightsLogExportDeliveryError struct {
	// Code is one of the InsightsLogExportErrorCode* constants.
	Code string `json:"code"`
	// HTTPStatus is the status the destination returned, 0 when no response arrived.
	HTTPStatus int    `json:"http_status,omitempty"`
	Message    string `json:"message,omitempty"`
}

// InsightsLogExportRegionStatus is the delivery status of a destination in one region.
type InsightsLogExportRegionStatus struct {
	Region string `json:"region"`
	// DeliveryStatus is one of the InsightsLogExportDeliveryStatus* constants.
	DeliveryStatus string `json:"delivery_status"`
	// Error is set only when DeliveryStatus is DELIVERY_STATUS_ERROR.
	Error         *InsightsLogExportDeliveryError `json:"error,omitempty"`
	LastSuccessAt *time.Time                      `json:"last_success_at,omitempty"`
	LastReportAt  *time.Time                      `json:"last_report_at,omitempty"`
}

// InsightsLogExportDestinationStatus is the delivery status of a destination
// across regions.
type InsightsLogExportDestinationStatus struct {
	// DeliveryStatus is the worst status across Regions, or DELIVERY_STATUS_DISABLED.
	DeliveryStatus string                          `json:"delivery_status"`
	Regions        []InsightsLogExportRegionStatus `json:"regions,omitempty"`
}

// InsightsLogExportDestination is an OTLP/HTTP endpoint that receives exported logs.
type InsightsLogExportDestination struct {
	UUID     string `json:"uuid"`
	Name     string `json:"name"`
	Endpoint string `json:"endpoint"`
	// Headers hold the headers sent with each export request. Secret values are omitted.
	Headers   []InsightsLogExportDestinationHeader `json:"headers,omitempty"`
	Enabled   bool                                 `json:"enabled"`
	Status    *InsightsLogExportDestinationStatus  `json:"status,omitempty"`
	CreatedAt time.Time                            `json:"created_at"`
	UpdatedAt time.Time                            `json:"updated_at"`
}

// InsightsLogExportDestinationCreateRequest is the body for creating a log export destination.
type InsightsLogExportDestinationCreateRequest struct {
	Name string `json:"name"`
	// Endpoint is the HTTPS OTLP/HTTP base URL. The exporter appends /v1/logs,
	// so do not include it. Do not put credentials in the URL; use Headers.
	Endpoint string `json:"endpoint"`
	// Headers are sent with each export request. At most 20 headers.
	Headers []InsightsLogExportHeader `json:"headers,omitempty"`
	// Enabled defaults to true when nil (use godo.Bool).
	Enabled *bool `json:"enabled,omitempty"`
}

// InsightsLogExportDestinationUpdateRequest is the body for updating a log export destination.
//
// Nil Name, Endpoint, and Enabled keep their stored values. Headers always
// replaces the stored list and is always encoded (a nil slice as null). Never
// leave Headers nil unless you intend to wipe every header, including secrets
// that cannot be recovered from a later read. To keep headers after a Get, use
// InsightsLogExportDestination.WritableHeaders. For a secret you intend to
// keep, leave Value empty.
type InsightsLogExportDestinationUpdateRequest struct {
	Name     *string                   `json:"name,omitempty"`
	Endpoint *string                   `json:"endpoint,omitempty"`
	Enabled  *bool                     `json:"enabled,omitempty"`
	Headers  []InsightsLogExportHeader `json:"headers"`
}

// InsightsLogExportDestinationConfig is a destination configuration to test
// before the destination is created. Only Endpoint and Headers are used; Name
// and Enabled are accepted and ignored.
type InsightsLogExportDestinationConfig struct {
	Name     string                    `json:"name,omitempty"`
	Endpoint string                    `json:"endpoint"`
	Headers  []InsightsLogExportHeader `json:"headers,omitempty"`
	Enabled  *bool                     `json:"enabled,omitempty"`
}

// InsightsLogExportTestResult is the result of sending a test payload to a destination.
//
// A failed delivery returns HTTP 200 with Err nil. Check Success (absent in
// JSON means false) and Error. The endpoint is rate limited per team and may
// return 429.
type InsightsLogExportTestResult struct {
	// Success reports whether the destination accepted the test payload.
	// The gateway may omit false; treat a missing value as false.
	Success bool `json:"success"`
	// Error is set only when Success is false.
	Error *InsightsLogExportDeliveryError `json:"error,omitempty"`
}

// InsightsLogExportPagination is page-based pagination metadata for a log export list.
type InsightsLogExportPagination struct {
	Page    int `json:"page"`
	Pages   int `json:"pages"`
	PerPage int `json:"per_page"`
	Total   int `json:"total"`
}

// InsightsLogExportDestinationList is a page of log export destinations.
type InsightsLogExportDestinationList struct {
	Destinations []InsightsLogExportDestination `json:"destinations,omitempty"`
	Pagination   *InsightsLogExportPagination   `json:"pagination,omitempty"`
}

// InsightsLogExportDestinationListOptions are the pagination and filters for
// listing log export destinations. Pagination is sent as nested
// pagination.* query parameters.
type InsightsLogExportDestinationListOptions struct {
	Page    int `url:"pagination.page,omitempty"`
	PerPage int `url:"pagination.per_page,omitempty"`
	// Sort is one of the InsightsLogExportDestinationSort* constants.
	Sort string `url:"pagination.sort,omitempty"`
	// SortDirection is InsightsLogExportSortAscending or InsightsLogExportSortDescending.
	SortDirection string `url:"pagination.sort_direction,omitempty"`
	// Name matches destinations whose name contains this value.
	Name string `url:"name,omitempty"`
	// Enabled matches destinations with this enabled state (use godo.Bool).
	Enabled *bool `url:"enabled,omitempty"`
}

// InsightsLogExportPolicy selects a team's logs in one region and sends them
// to a destination. A policy has no status of its own; see its destination's status.
type InsightsLogExportPolicy struct {
	UUID            string `json:"uuid"`
	Name            string `json:"name"`
	DestinationUUID string `json:"destination_uuid"`
	// ResourceURNs are the resources whose logs are exported, e.g.
	// do:droplet:12345. Empty selects all logs of the team in the region.
	ResourceURNs []string `json:"resource_urns,omitempty"`
	// Region is immutable.
	Region    string    `json:"region"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// InsightsLogExportPolicyCreateRequest is the body for creating a log export policy.
type InsightsLogExportPolicyCreateRequest struct {
	Name            string   `json:"name"`
	DestinationUUID string   `json:"destination_uuid"`
	ResourceURNs    []string `json:"resource_urns,omitempty"`
	Region          string   `json:"region"`
	// Enabled defaults to true when nil (use godo.Bool).
	Enabled *bool `json:"enabled,omitempty"`
}

// InsightsLogExportPolicyUpdateRequest is the body for updating a log export policy.
//
// Nil Name, DestinationUUID, and Enabled keep their stored values. The region
// cannot be changed. ResourceURNs always replaces the stored list: a nil or
// empty ResourceURNs clears it and selects all logs of the team in the region.
// It is always encoded, a nil slice as null.
type InsightsLogExportPolicyUpdateRequest struct {
	Name            *string  `json:"name,omitempty"`
	DestinationUUID *string  `json:"destination_uuid,omitempty"`
	Enabled         *bool    `json:"enabled,omitempty"`
	ResourceURNs    []string `json:"resource_urns"`
}

// InsightsLogExportPolicyList is a page of log export policies.
type InsightsLogExportPolicyList struct {
	Policies   []InsightsLogExportPolicy    `json:"policies,omitempty"`
	Pagination *InsightsLogExportPagination `json:"pagination,omitempty"`
}

// InsightsLogExportPolicyListOptions are the pagination and filters for
// listing log export policies. Pagination is sent as nested pagination.*
// query parameters.
type InsightsLogExportPolicyListOptions struct {
	Page    int `url:"pagination.page,omitempty"`
	PerPage int `url:"pagination.per_page,omitempty"`
	// Sort is one of the InsightsLogExportPolicySort* constants.
	Sort string `url:"pagination.sort,omitempty"`
	// SortDirection is InsightsLogExportSortAscending or InsightsLogExportSortDescending.
	SortDirection string `url:"pagination.sort_direction,omitempty"`
	// Name matches policies whose name contains this value.
	Name string `url:"name,omitempty"`
	// DestinationUUID matches policies that send to this destination.
	DestinationUUID string `url:"destination_uuid,omitempty"`
	// Region matches policies of this region.
	Region string `url:"region,omitempty"`
	// Enabled matches policies with this enabled state (use godo.Bool).
	Enabled *bool `url:"enabled,omitempty"`
}

type insightsLogExportDestinationRoot struct {
	Destination *InsightsLogExportDestination `json:"destination"`
}

type insightsLogExportPolicyRoot struct {
	Policy *InsightsLogExportPolicy `json:"policy"`
}

type insightsLogExportTestConfigRequest struct {
	DestinationConfig *InsightsLogExportDestinationConfig `json:"destination_config"`
}

// ListLogExportDestinations lists the team's log export destinations.
//
// Response.Meta is filled from the nested pagination object. Links are not
// set; page by advancing while Pagination.Page < Pagination.Pages.
func (s *InsightsServiceOp) ListLogExportDestinations(ctx context.Context, opt *InsightsLogExportDestinationListOptions) (*InsightsLogExportDestinationList, *Response, error) {
	path, err := addOptions(insightsLogExportDestinationsPath, opt)
	if err != nil {
		return nil, nil, err
	}

	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}

	list := new(InsightsLogExportDestinationList)
	resp, err := s.client.Do(ctx, req, list)
	if err != nil {
		return nil, resp, err
	}
	setLogExportListMeta(resp, list.Pagination)
	return list, resp, nil
}

// GetLogExportDestination retrieves a log export destination. Secret header
// values are never returned; see InsightsLogExportDestinationHeader.
func (s *InsightsServiceOp) GetLogExportDestination(ctx context.Context, uuid string) (*InsightsLogExportDestination, *Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodGet, insightsResourcePath(insightsLogExportDestinationsPath, uuid), nil)
	if err != nil {
		return nil, nil, err
	}

	root := new(insightsLogExportDestinationRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root.Destination, resp, nil
}

// CreateLogExportDestination creates a log export destination. The API returns
// 409 when the team already has a destination with the same name or endpoint.
func (s *InsightsServiceOp) CreateLogExportDestination(ctx context.Context, create *InsightsLogExportDestinationCreateRequest) (*InsightsLogExportDestination, *Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodPost, insightsLogExportDestinationsPath, create)
	if err != nil {
		return nil, nil, err
	}

	root := new(insightsLogExportDestinationRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root.Destination, resp, nil
}

// UpdateLogExportDestination updates a log export destination. Headers always
// replaces the stored list; see InsightsLogExportDestinationUpdateRequest.
func (s *InsightsServiceOp) UpdateLogExportDestination(ctx context.Context, uuid string, update *InsightsLogExportDestinationUpdateRequest) (*InsightsLogExportDestination, *Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodPut, insightsResourcePath(insightsLogExportDestinationsPath, uuid), update)
	if err != nil {
		return nil, nil, err
	}

	root := new(insightsLogExportDestinationRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root.Destination, resp, nil
}

// DeleteLogExportDestination deletes a log export destination. The API
// returns a failed-precondition error while any policy still references it.
func (s *InsightsServiceOp) DeleteLogExportDestination(ctx context.Context, uuid string) (*Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodDelete, insightsResourcePath(insightsLogExportDestinationsPath, uuid), nil)
	if err != nil {
		return nil, err
	}
	return s.client.Do(ctx, req, nil)
}

// TestLogExportDestination sends one test payload to a saved destination using
// its stored endpoint and headers, including secrets. It needs the
// insights:update permission and never changes the destination's delivery
// status. A failed delivery returns HTTP 200 with Err nil; check
// InsightsLogExportTestResult.Success. The call is rate limited per team (429).
func (s *InsightsServiceOp) TestLogExportDestination(ctx context.Context, uuid string) (*InsightsLogExportTestResult, *Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodPost, insightsResourcePath(insightsLogExportDestinationsPath, uuid)+"/test", nil)
	if err != nil {
		return nil, nil, err
	}

	result := new(InsightsLogExportTestResult)
	resp, err := s.client.Do(ctx, req, result)
	if err != nil {
		return nil, resp, err
	}
	return result, resp, nil
}

// TestLogExportDestinationConfig sends one test payload to a destination that
// has not been created yet, using the endpoint and headers in config without
// storing them. A successful test does not guarantee CreateLogExportDestination
// will succeed: the name, the destination limit, and endpoint uniqueness are
// not checked. A failed delivery returns HTTP 200 with Err nil; check
// InsightsLogExportTestResult.Success. The call is rate limited per team (429).
func (s *InsightsServiceOp) TestLogExportDestinationConfig(ctx context.Context, config *InsightsLogExportDestinationConfig) (*InsightsLogExportTestResult, *Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodPost, insightsLogExportTestPath, &insightsLogExportTestConfigRequest{DestinationConfig: config})
	if err != nil {
		return nil, nil, err
	}

	result := new(InsightsLogExportTestResult)
	resp, err := s.client.Do(ctx, req, result)
	if err != nil {
		return nil, resp, err
	}
	return result, resp, nil
}

// ListLogExportPolicies lists the team's log export policies.
//
// Response.Meta is filled from the nested pagination object. Links are not
// set; page by advancing while Pagination.Page < Pagination.Pages.
func (s *InsightsServiceOp) ListLogExportPolicies(ctx context.Context, opt *InsightsLogExportPolicyListOptions) (*InsightsLogExportPolicyList, *Response, error) {
	path, err := addOptions(insightsLogExportPoliciesPath, opt)
	if err != nil {
		return nil, nil, err
	}

	req, err := s.client.NewRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, nil, err
	}

	list := new(InsightsLogExportPolicyList)
	resp, err := s.client.Do(ctx, req, list)
	if err != nil {
		return nil, resp, err
	}
	setLogExportListMeta(resp, list.Pagination)
	return list, resp, nil
}

// GetLogExportPolicy retrieves a log export policy.
func (s *InsightsServiceOp) GetLogExportPolicy(ctx context.Context, uuid string) (*InsightsLogExportPolicy, *Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodGet, insightsResourcePath(insightsLogExportPoliciesPath, uuid), nil)
	if err != nil {
		return nil, nil, err
	}

	root := new(insightsLogExportPolicyRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root.Policy, resp, nil
}

// CreateLogExportPolicy creates a log export policy. The API returns 409 when
// the team already has a policy with the same name.
func (s *InsightsServiceOp) CreateLogExportPolicy(ctx context.Context, create *InsightsLogExportPolicyCreateRequest) (*InsightsLogExportPolicy, *Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodPost, insightsLogExportPoliciesPath, create)
	if err != nil {
		return nil, nil, err
	}

	root := new(insightsLogExportPolicyRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root.Policy, resp, nil
}

// UpdateLogExportPolicy updates a log export policy. ResourceURNs always
// replaces the stored list; see InsightsLogExportPolicyUpdateRequest.
func (s *InsightsServiceOp) UpdateLogExportPolicy(ctx context.Context, uuid string, update *InsightsLogExportPolicyUpdateRequest) (*InsightsLogExportPolicy, *Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodPut, insightsResourcePath(insightsLogExportPoliciesPath, uuid), update)
	if err != nil {
		return nil, nil, err
	}

	root := new(insightsLogExportPolicyRoot)
	resp, err := s.client.Do(ctx, req, root)
	if err != nil {
		return nil, resp, err
	}
	return root.Policy, resp, nil
}

// DeleteLogExportPolicy deletes a log export policy.
func (s *InsightsServiceOp) DeleteLogExportPolicy(ctx context.Context, uuid string) (*Response, error) {
	req, err := s.client.NewRequest(ctx, http.MethodDelete, insightsResourcePath(insightsLogExportPoliciesPath, uuid), nil)
	if err != nil {
		return nil, err
	}
	return s.client.Do(ctx, req, nil)
}

// setLogExportListMeta copies nested pagination totals onto Response.Meta so
// callers that only read Meta.Total still see the list size. Links are not set;
// page through Pagination.Page < Pagination.Pages on the list result.
func setLogExportListMeta(resp *Response, p *InsightsLogExportPagination) {
	if resp == nil || p == nil {
		return
	}
	resp.Meta = &Meta{Total: p.Total, Page: p.Page, Pages: p.Pages}
}

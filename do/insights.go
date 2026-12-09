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
	"context"
	"encoding/json"

	"github.com/digitalocean/godo"
)

// InsightsService is an interface for interacting with the Insights API.
type InsightsService interface {
	ListNotificationChannels(*godo.ListOptions) ([]godo.NotificationChannel, *godo.Response, error)
	GetNotificationChannel(string) (*godo.NotificationChannel, error)
	CreateNotificationChannel(*godo.NotificationChannelRequest) (*godo.NotificationChannel, error)
	UpdateNotificationChannel(string, *godo.NotificationChannelRequest) (*godo.NotificationChannel, error)
	DeleteNotificationChannel(string) error

	ListAlertRules(*godo.AlertRuleListOptions) ([]godo.AlertRule, *godo.Response, error)
	GetAlertRule(string) (*godo.AlertRule, error)
	CreateAlertRule(*godo.AlertRuleRequest) (*godo.AlertRule, error)
	UpdateAlertRule(string, *godo.AlertRuleRequest) (*godo.AlertRule, error)
	DeleteAlertRule(string) error

	ListAlertInstances(*godo.AlertInstanceListOptions) ([]godo.AlertInstance, *godo.Response, error)
	GetAlertInstance(string) (*godo.AlertInstance, error)

	Query(string, *godo.PromQueryOptions) (*godo.PromQueryResponse, error)
	PostQuery(string, *godo.PromQueryOptions) (*godo.PromQueryResponse, error)
	QueryRange(string, *godo.PromQueryRangeOptions) (*godo.PromQueryRangeResponse, error)
	PostQueryRange(string, *godo.PromQueryRangeOptions) (*godo.PromQueryRangeResponse, error)
	Series(string, *godo.PromSelectorOptions) (*godo.PromSeriesResponse, error)
	PostSeries(string, *godo.PromSelectorOptions) (*godo.PromSeriesResponse, error)
	Labels(string, *godo.PromSelectorOptions) (*godo.PromLabelsResponse, error)
	PostLabels(string, *godo.PromSelectorOptions) (*godo.PromLabelsResponse, error)
	LabelValues(string, string, *godo.PromSelectorOptions) (*godo.PromLabelsResponse, error)

	SearchLogs(string, *godo.LogsSearchRequest) (*godo.LogsSearchResponse, error)
	SearchSpans(string, *godo.SpansSearchRequest) (*godo.SpansSearchResponse, error)
	SearchTraces(string, *godo.TracesSearchRequest) (*godo.TracesSearchResponse, error)
	GetTrace(string, string, *godo.TraceGetOptions) (*godo.Trace, error)

	ListResources(*godo.InsightsResourceListOptions) (*godo.InsightsResourceList, error)
	GetResource(string) (*godo.InsightsResource, error)
	UpdateResourceSignals(string, *godo.InsightsResourceSignalsRequest) (*godo.InsightsResource, error)

	ListDashboards(*godo.DashboardListOptions) (*godo.DashboardList, error)
	GetDashboard(string) (*godo.Dashboard, error)
	CreateDashboard(*godo.DashboardRequest) (*godo.Dashboard, error)
	UpdateDashboard(string, *godo.DashboardRequest) (*godo.Dashboard, error)
	DeleteDashboard(string) error
	GetDashboardSchema() (json.RawMessage, error)

	ListLogExportDestinations(*godo.InsightsLogExportDestinationListOptions) (*godo.InsightsLogExportDestinationList, error)
	GetLogExportDestination(string) (*godo.InsightsLogExportDestination, error)
	CreateLogExportDestination(*godo.InsightsLogExportDestinationCreateRequest) (*godo.InsightsLogExportDestination, error)
	UpdateLogExportDestination(string, *godo.InsightsLogExportDestinationUpdateRequest) (*godo.InsightsLogExportDestination, error)
	DeleteLogExportDestination(string) error
	TestLogExportDestination(string) (*godo.InsightsLogExportTestResult, error)
	TestLogExportDestinationConfig(*godo.InsightsLogExportDestinationConfig) (*godo.InsightsLogExportTestResult, error)

	ListLogExportPolicies(*godo.InsightsLogExportPolicyListOptions) (*godo.InsightsLogExportPolicyList, error)
	GetLogExportPolicy(string) (*godo.InsightsLogExportPolicy, error)
	CreateLogExportPolicy(*godo.InsightsLogExportPolicyCreateRequest) (*godo.InsightsLogExportPolicy, error)
	UpdateLogExportPolicy(string, *godo.InsightsLogExportPolicyUpdateRequest) (*godo.InsightsLogExportPolicy, error)
	DeleteLogExportPolicy(string) error
}

type insightsService struct {
	client *godo.Client
}

var _ InsightsService = &insightsService{}

// NewInsightsService builds an InsightsService instance.
func NewInsightsService(client *godo.Client) InsightsService {
	return &insightsService{client: client}
}

func (s *insightsService) ListNotificationChannels(opt *godo.ListOptions) ([]godo.NotificationChannel, *godo.Response, error) {
	return s.client.Insights.ListNotificationChannels(context.TODO(), opt)
}

func (s *insightsService) GetNotificationChannel(id string) (*godo.NotificationChannel, error) {
	channel, _, err := s.client.Insights.GetNotificationChannel(context.TODO(), id)
	return channel, err
}

func (s *insightsService) CreateNotificationChannel(req *godo.NotificationChannelRequest) (*godo.NotificationChannel, error) {
	channel, _, err := s.client.Insights.CreateNotificationChannel(context.TODO(), req)
	return channel, err
}

func (s *insightsService) UpdateNotificationChannel(id string, req *godo.NotificationChannelRequest) (*godo.NotificationChannel, error) {
	channel, _, err := s.client.Insights.UpdateNotificationChannel(context.TODO(), id, req)
	return channel, err
}

func (s *insightsService) DeleteNotificationChannel(id string) error {
	_, err := s.client.Insights.DeleteNotificationChannel(context.TODO(), id)
	return err
}

func (s *insightsService) ListAlertRules(opt *godo.AlertRuleListOptions) ([]godo.AlertRule, *godo.Response, error) {
	return s.client.Insights.ListAlertRules(context.TODO(), opt)
}

func (s *insightsService) GetAlertRule(id string) (*godo.AlertRule, error) {
	rule, _, err := s.client.Insights.GetAlertRule(context.TODO(), id)
	return rule, err
}

func (s *insightsService) CreateAlertRule(req *godo.AlertRuleRequest) (*godo.AlertRule, error) {
	rule, _, err := s.client.Insights.CreateAlertRule(context.TODO(), req)
	return rule, err
}

func (s *insightsService) UpdateAlertRule(id string, req *godo.AlertRuleRequest) (*godo.AlertRule, error) {
	rule, _, err := s.client.Insights.UpdateAlertRule(context.TODO(), id, req)
	return rule, err
}

func (s *insightsService) DeleteAlertRule(id string) error {
	_, err := s.client.Insights.DeleteAlertRule(context.TODO(), id)
	return err
}

func (s *insightsService) ListAlertInstances(opt *godo.AlertInstanceListOptions) ([]godo.AlertInstance, *godo.Response, error) {
	return s.client.Insights.ListAlertInstances(context.TODO(), opt)
}

func (s *insightsService) GetAlertInstance(id string) (*godo.AlertInstance, error) {
	instance, _, err := s.client.Insights.GetAlertInstance(context.TODO(), id)
	return instance, err
}

func (s *insightsService) Query(region string, opt *godo.PromQueryOptions) (*godo.PromQueryResponse, error) {
	result, _, err := s.client.Insights.Query(context.TODO(), region, opt)
	return result, err
}

func (s *insightsService) PostQuery(region string, opt *godo.PromQueryOptions) (*godo.PromQueryResponse, error) {
	result, _, err := s.client.Insights.PostQuery(context.TODO(), region, opt)
	return result, err
}

func (s *insightsService) QueryRange(region string, opt *godo.PromQueryRangeOptions) (*godo.PromQueryRangeResponse, error) {
	result, _, err := s.client.Insights.QueryRange(context.TODO(), region, opt)
	return result, err
}

func (s *insightsService) PostQueryRange(region string, opt *godo.PromQueryRangeOptions) (*godo.PromQueryRangeResponse, error) {
	result, _, err := s.client.Insights.PostQueryRange(context.TODO(), region, opt)
	return result, err
}

func (s *insightsService) Series(region string, opt *godo.PromSelectorOptions) (*godo.PromSeriesResponse, error) {
	result, _, err := s.client.Insights.Series(context.TODO(), region, opt)
	return result, err
}

func (s *insightsService) PostSeries(region string, opt *godo.PromSelectorOptions) (*godo.PromSeriesResponse, error) {
	result, _, err := s.client.Insights.PostSeries(context.TODO(), region, opt)
	return result, err
}

func (s *insightsService) Labels(region string, opt *godo.PromSelectorOptions) (*godo.PromLabelsResponse, error) {
	result, _, err := s.client.Insights.Labels(context.TODO(), region, opt)
	return result, err
}

func (s *insightsService) PostLabels(region string, opt *godo.PromSelectorOptions) (*godo.PromLabelsResponse, error) {
	result, _, err := s.client.Insights.PostLabels(context.TODO(), region, opt)
	return result, err
}

func (s *insightsService) LabelValues(region, name string, opt *godo.PromSelectorOptions) (*godo.PromLabelsResponse, error) {
	result, _, err := s.client.Insights.LabelValues(context.TODO(), region, name, opt)
	return result, err
}

func (s *insightsService) SearchLogs(region string, req *godo.LogsSearchRequest) (*godo.LogsSearchResponse, error) {
	result, _, err := s.client.Insights.SearchLogs(context.TODO(), region, req)
	return result, err
}

func (s *insightsService) SearchSpans(region string, req *godo.SpansSearchRequest) (*godo.SpansSearchResponse, error) {
	result, _, err := s.client.Insights.SearchSpans(context.TODO(), region, req)
	return result, err
}

func (s *insightsService) SearchTraces(region string, req *godo.TracesSearchRequest) (*godo.TracesSearchResponse, error) {
	result, _, err := s.client.Insights.SearchTraces(context.TODO(), region, req)
	return result, err
}

func (s *insightsService) GetTrace(region, traceID string, opt *godo.TraceGetOptions) (*godo.Trace, error) {
	result, _, err := s.client.Insights.GetTrace(context.TODO(), region, traceID, opt)
	return result, err
}

func (s *insightsService) ListResources(opt *godo.InsightsResourceListOptions) (*godo.InsightsResourceList, error) {
	result, _, err := s.client.Insights.ListResources(context.TODO(), opt)
	return result, err
}

func (s *insightsService) GetResource(resourceURN string) (*godo.InsightsResource, error) {
	result, _, err := s.client.Insights.GetResource(context.TODO(), resourceURN)
	return result, err
}

func (s *insightsService) UpdateResourceSignals(resourceURN string, request *godo.InsightsResourceSignalsRequest) (*godo.InsightsResource, error) {
	result, _, err := s.client.Insights.UpdateResourceSignals(context.TODO(), resourceURN, request)
	return result, err
}

func (s *insightsService) ListDashboards(opt *godo.DashboardListOptions) (*godo.DashboardList, error) {
	result, _, err := s.client.Insights.ListDashboards(context.TODO(), opt)
	return result, err
}

func (s *insightsService) GetDashboard(uuid string) (*godo.Dashboard, error) {
	result, _, err := s.client.Insights.GetDashboard(context.TODO(), uuid)
	return result, err
}

func (s *insightsService) CreateDashboard(request *godo.DashboardRequest) (*godo.Dashboard, error) {
	result, _, err := s.client.Insights.CreateDashboard(context.TODO(), request)
	return result, err
}

func (s *insightsService) UpdateDashboard(uuid string, request *godo.DashboardRequest) (*godo.Dashboard, error) {
	result, _, err := s.client.Insights.UpdateDashboard(context.TODO(), uuid, request)
	return result, err
}

func (s *insightsService) DeleteDashboard(uuid string) error {
	_, err := s.client.Insights.DeleteDashboard(context.TODO(), uuid)
	return err
}

func (s *insightsService) GetDashboardSchema() (json.RawMessage, error) {
	result, _, err := s.client.Insights.GetDashboardSchema(context.TODO())
	return result, err
}

func (s *insightsService) ListLogExportDestinations(opt *godo.InsightsLogExportDestinationListOptions) (*godo.InsightsLogExportDestinationList, error) {
	result, _, err := s.client.Insights.ListLogExportDestinations(context.TODO(), opt)
	return result, err
}

func (s *insightsService) GetLogExportDestination(uuid string) (*godo.InsightsLogExportDestination, error) {
	result, _, err := s.client.Insights.GetLogExportDestination(context.TODO(), uuid)
	return result, err
}

func (s *insightsService) CreateLogExportDestination(req *godo.InsightsLogExportDestinationCreateRequest) (*godo.InsightsLogExportDestination, error) {
	result, _, err := s.client.Insights.CreateLogExportDestination(context.TODO(), req)
	return result, err
}

func (s *insightsService) UpdateLogExportDestination(uuid string, req *godo.InsightsLogExportDestinationUpdateRequest) (*godo.InsightsLogExportDestination, error) {
	result, _, err := s.client.Insights.UpdateLogExportDestination(context.TODO(), uuid, req)
	return result, err
}

func (s *insightsService) DeleteLogExportDestination(uuid string) error {
	_, err := s.client.Insights.DeleteLogExportDestination(context.TODO(), uuid)
	return err
}

func (s *insightsService) TestLogExportDestination(uuid string) (*godo.InsightsLogExportTestResult, error) {
	result, _, err := s.client.Insights.TestLogExportDestination(context.TODO(), uuid)
	return result, err
}

func (s *insightsService) TestLogExportDestinationConfig(config *godo.InsightsLogExportDestinationConfig) (*godo.InsightsLogExportTestResult, error) {
	result, _, err := s.client.Insights.TestLogExportDestinationConfig(context.TODO(), config)
	return result, err
}

func (s *insightsService) ListLogExportPolicies(opt *godo.InsightsLogExportPolicyListOptions) (*godo.InsightsLogExportPolicyList, error) {
	result, _, err := s.client.Insights.ListLogExportPolicies(context.TODO(), opt)
	return result, err
}

func (s *insightsService) GetLogExportPolicy(uuid string) (*godo.InsightsLogExportPolicy, error) {
	result, _, err := s.client.Insights.GetLogExportPolicy(context.TODO(), uuid)
	return result, err
}

func (s *insightsService) CreateLogExportPolicy(req *godo.InsightsLogExportPolicyCreateRequest) (*godo.InsightsLogExportPolicy, error) {
	result, _, err := s.client.Insights.CreateLogExportPolicy(context.TODO(), req)
	return result, err
}

func (s *insightsService) UpdateLogExportPolicy(uuid string, req *godo.InsightsLogExportPolicyUpdateRequest) (*godo.InsightsLogExportPolicy, error) {
	result, _, err := s.client.Insights.UpdateLogExportPolicy(context.TODO(), uuid, req)
	return result, err
}

func (s *insightsService) DeleteLogExportPolicy(uuid string) error {
	_, err := s.client.Insights.DeleteLogExportPolicy(context.TODO(), uuid)
	return err
}

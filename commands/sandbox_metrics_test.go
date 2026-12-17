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

package commands

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/godo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

func TestSandboxMetricsEmpty(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var out bytes.Buffer
		config.Out = &out
		config.Args = []string{testSandboxID}
		config.Doit.Set(config.NS, doctl.ArgSandboxMetricsStart, "1700000000")
		config.Doit.Set(config.NS, doctl.ArgSandboxMetricsEnd, "1700000030")
		empty := &godo.PromQueryRangeResponse{
			Status: "success",
			Data:   godo.PromMatrixResult{ResultType: "matrix"},
		}
		tm.insights.EXPECT().QueryRange(sandboxInsightsRegion, gomock.Any()).Return(empty, nil).Times(5)

		require.NoError(t, RunSandboxMetrics(config))
	})
}

func TestSandboxMetricsHTMLInsights404(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{testSandboxID}
		config.Doit.Set(config.NS, doctl.ArgSandboxMetricsStart, "1700000000")
		config.Doit.Set(config.NS, doctl.ArgSandboxMetricsEnd, "1700000030")
		htmlErr := &godo.ErrorResponse{
			Response: &http.Response{StatusCode: 404},
			Message:  "<!DOCTYPE html><html><title>DigitalOcean - Maintenance</title></html>",
		}
		tm.insights.EXPECT().QueryRange(sandboxInsightsRegion, gomock.Any()).Return(nil, htmlErr).MinTimes(1)

		err := RunSandboxMetrics(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), sandboxInsightsUnavailable)
	})
}

func TestWrapSandboxInsightsErr(t *testing.T) {
	htmlErr := &godo.ErrorResponse{
		Response: &http.Response{StatusCode: 404},
		Message:  "<!DOCTYPE html><html></html>",
	}
	wrapped := wrapSandboxInsightsErr(htmlErr)
	assert.Contains(t, wrapped.Error(), sandboxInsightsUnavailable)
	assert.True(t, errors.Is(wrapped, htmlErr) || errors.As(wrapped, new(*godo.ErrorResponse)))

	syn := &json.SyntaxError{}
	assert.Contains(t, wrapSandboxInsightsErr(syn).Error(), sandboxInsightsUnavailable)

	plain := errors.New("boom")
	assert.Equal(t, plain, wrapSandboxInsightsErr(plain))
}

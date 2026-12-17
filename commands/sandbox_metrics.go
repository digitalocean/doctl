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
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/godo"
)

// sandboxInsightsRegion matches godo/sandbox.DefaultInsightsRegion. Guest
// hostmetrics for this fleet are stored in mem1; not overridable.
const sandboxInsightsRegion = "mem1"

// sandboxInsightsUnavailable matches godo/sandbox.InsightsUnavailableMsg.
const sandboxInsightsUnavailable = "host metrics require the Insights API on https://api.digitalocean.com " +
	"(token scopes insights:read or monitoring:read); " +
	"this API URL returned a non-JSON Insights response"

func addSandboxMetricsCmd(parent *Command) {
	cmd := CmdBuilder(parent, RunSandboxMetrics, "metrics <sandbox-id>",
		"Get sandbox host metrics",
		"Returns E2B-shaped host metrics (CPU, memory, disk) for a sandbox from Insights PromQL. "+
			"Requires https://api.digitalocean.com (Insights is not on the sandbox preview host) and a token with insights:read or monitoring:read.",
		Writer, displayerType(&displayers.SandboxMetric{}))
	AddStringFlag(cmd, doctl.ArgSandboxMetricsStart, "", "",
		"Unix timestamp (seconds) for the start of the window", requiredOpt())
	AddStringFlag(cmd, doctl.ArgSandboxMetricsEnd, "", "",
		"Unix timestamp (seconds) for the end of the window", requiredOpt())
	AddStringFlag(cmd, doctl.ArgSandboxMetricsStep, "", "30s",
		"PromQL step (for example 30s)")
	cmd.Example = "The following example fetches the last hour of metrics: " +
		`doctl sandbox metrics 01a0ef1a-d873-793d-ae6a-5dd6239be62a --start $(date -u -v-1H +%s) --end $(date -u +%s)`
}

// RunSandboxMetrics fetches E2B-shaped metrics from Insights.
func RunSandboxMetrics(c *CmdConfig) error {
	if len(c.Args) < 1 {
		return doctl.NewMissingArgsErr(c.NS)
	}
	if len(c.Args) > 1 {
		return doctl.NewTooManyArgsErr(c.NS)
	}
	id := c.Args[0]

	startStr, err := c.Doit.GetString(c.NS, doctl.ArgSandboxMetricsStart)
	if err != nil {
		return err
	}
	endStr, err := c.Doit.GetString(c.NS, doctl.ArgSandboxMetricsEnd)
	if err != nil {
		return err
	}
	start, err := strconv.ParseInt(strings.TrimSpace(startStr), 10, 64)
	if err != nil {
		return fmt.Errorf("--start must be a unix timestamp: %w", err)
	}
	end, err := strconv.ParseInt(strings.TrimSpace(endStr), 10, 64)
	if err != nil {
		return fmt.Errorf("--end must be a unix timestamp: %w", err)
	}
	if end <= start {
		return errors.New("--end must be after --start")
	}
	step, err := c.Doit.GetString(c.NS, doctl.ArgSandboxMetricsStep)
	if err != nil {
		return err
	}
	if strings.TrimSpace(step) == "" {
		step = "30s"
	}

	queries := []struct {
		key string
		q   string
	}{
		{"cpu_count", fmt.Sprintf(`{__name__="do.mars.system.cpu.logical.count",sandbox_id=%q}`, id)},
		{"cpu_util", fmt.Sprintf(`{__name__="do.mars.system.cpu.utilization",sandbox_id=%q}`, id)},
		{"mem_usage", fmt.Sprintf(`{__name__="do.mars.system.memory.usage",sandbox_id=%q}`, id)},
		{"mem_util", fmt.Sprintf(`{__name__="do.mars.system.memory.utilization",sandbox_id=%q}`, id)},
		{"fs_usage", fmt.Sprintf(`{__name__="do.mars.system.filesystem.usage",sandbox_id=%q}`, id)},
	}

	results := make(map[string]*godo.PromQueryRangeResponse, len(queries))
	errs := make([]error, len(queries))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, nq := range queries {
		wg.Add(1)
		go func(i int, nq struct{ key, q string }) {
			defer wg.Done()
			out, err := c.Insights().QueryRange(sandboxInsightsRegion, &godo.PromQueryRangeOptions{
				Query: nq.q,
				Start: strconv.FormatInt(start, 10),
				End:   strconv.FormatInt(end, 10),
				Step:  step,
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", nq.key, wrapSandboxInsightsErr(err))
				return
			}
			results[nq.key] = out
		}(i, nq)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}

	metrics := assembleSandboxMetrics(results)
	return c.Display(&displayers.SandboxMetric{Metrics: metrics})
}

func wrapSandboxInsightsErr(err error) error {
	if err == nil {
		return nil
	}
	if sandboxInsightsResponseNotJSON(err) {
		return fmt.Errorf("%s: %w", sandboxInsightsUnavailable, err)
	}
	return err
}

func sandboxInsightsResponseNotJSON(err error) bool {
	var syn *json.SyntaxError
	if errors.As(err, &syn) {
		return true
	}
	var er *godo.ErrorResponse
	if !errors.As(err, &er) {
		return false
	}
	msg := strings.TrimSpace(er.Message)
	if msg == "" {
		return false
	}
	lower := strings.ToLower(msg)
	return strings.HasPrefix(msg, "<!") ||
		strings.HasPrefix(msg, "<html") ||
		strings.Contains(lower, "<!doctype") ||
		strings.Contains(lower, "<html")
}

func assembleSandboxMetrics(results map[string]*godo.PromQueryRangeResponse) []displayers.SandboxMetricRow {
	byTS := map[int64]*displayers.SandboxMetricRow{}
	ensure := func(ts int64) *displayers.SandboxMetricRow {
		m, ok := byTS[ts]
		if !ok {
			m = &displayers.SandboxMetricRow{TimestampUnix: ts, Timestamp: time.Unix(ts, 0).UTC()}
			byTS[ts] = m
		}
		return m
	}

	forEachPromSample(results["cpu_count"], func(_ map[string]string, ts int64, v float64) {
		m := ensure(ts)
		if m.CPUCount == 0 {
			m.CPUCount = int32(math.Round(v))
		}
	})

	type cpuAcc struct {
		idleSum, idleN, allSum, allN float64
		hasState                     bool
	}
	cpuByTS := map[int64]*cpuAcc{}
	forEachPromSample(results["cpu_util"], func(metric map[string]string, ts int64, v float64) {
		acc := cpuByTS[ts]
		if acc == nil {
			acc = &cpuAcc{}
			cpuByTS[ts] = acc
		}
		state := promLabel(metric, "system_state", "state")
		if state != "" {
			acc.hasState = true
			if state == "idle" {
				acc.idleSum += v
				acc.idleN++
			}
		}
		acc.allSum += v
		acc.allN++
	})
	for ts, acc := range cpuByTS {
		m := ensure(ts)
		switch {
		case acc.hasState && acc.idleN > 0:
			m.CPUUsedPct = clampPct((1 - acc.idleSum/acc.idleN) * 100)
		case acc.allN > 0:
			m.CPUUsedPct = clampPct((acc.allSum / acc.allN) * 100)
		}
	}

	type memAcc struct {
		used, cached, total, any float64
		hasState                 bool
	}
	memByTS := map[int64]*memAcc{}
	forEachPromSample(results["mem_usage"], func(metric map[string]string, ts int64, v float64) {
		acc := memByTS[ts]
		if acc == nil {
			acc = &memAcc{}
			memByTS[ts] = acc
		}
		state := promLabel(metric, "system_state", "state")
		if state != "" {
			acc.hasState = true
			acc.total += v
			switch state {
			case "used":
				acc.used = v
			case "cached", "buff_cache", "slab_reclaimable":
				acc.cached += v
			}
			return
		}
		acc.any = v
	})
	memUtil := map[int64]float64{}
	forEachPromSample(results["mem_util"], func(metric map[string]string, ts int64, v float64) {
		state := promLabel(metric, "system_state", "state")
		if state == "" || state == "used" {
			memUtil[ts] = v
		}
	})
	for ts, acc := range memByTS {
		m := ensure(ts)
		if acc.hasState {
			m.MemUsed = int64(math.Round(acc.used))
			m.MemCache = int64(math.Round(acc.cached))
			m.MemTotal = int64(math.Round(acc.total))
			continue
		}
		m.MemUsed = int64(math.Round(acc.any))
		if u := memUtil[ts]; u > 0 {
			m.MemTotal = int64(math.Round(acc.any / u))
		}
	}

	type diskAcc struct{ used, free float64 }
	rootDisk := map[int64]*diskAcc{}
	otherDisk := map[int64]*diskAcc{}
	forEachPromSample(results["fs_usage"], func(metric map[string]string, ts int64, v float64) {
		mount := promLabel(metric, "filesystem_mountpoint", "mountpoint")
		state := promLabel(metric, "system_state", "state")
		dest := otherDisk
		if mount == "/" || mount == "" {
			dest = rootDisk
		}
		acc := dest[ts]
		if acc == nil {
			acc = &diskAcc{}
			dest[ts] = acc
		}
		switch state {
		case "used":
			acc.used = v
		case "free":
			acc.free = v
		case "":
			if acc.used == 0 {
				acc.used = v
			}
		}
	})
	apply := func(src map[int64]*diskAcc) {
		for ts, acc := range src {
			m := ensure(ts)
			if m.DiskUsed != 0 || m.DiskTotal != 0 {
				continue
			}
			m.DiskUsed = int64(math.Round(acc.used))
			if acc.used+acc.free > 0 {
				m.DiskTotal = int64(math.Round(acc.used + acc.free))
			}
		}
	}
	apply(rootDisk)
	apply(otherDisk)

	out := make([]displayers.SandboxMetricRow, 0, len(byTS))
	for _, m := range byTS {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TimestampUnix < out[j].TimestampUnix })
	return out
}

func forEachPromSample(resp *godo.PromQueryRangeResponse, fn func(map[string]string, int64, float64)) {
	if resp == nil {
		return
	}
	for _, series := range resp.Data.Result {
		for _, sample := range series.Values {
			v, err := strconv.ParseFloat(sample.Value, 64)
			if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
				continue
			}
			fn(series.Metric, int64(math.Round(sample.Timestamp)), v)
		}
	}
}

func promLabel(metric map[string]string, keys ...string) string {
	for _, k := range keys {
		if v := metric[k]; v != "" {
			return v
		}
	}
	return ""
}

func clampPct(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

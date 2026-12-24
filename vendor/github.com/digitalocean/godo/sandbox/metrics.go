package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/digitalocean/godo"
)

// DefaultInsightsRegion is the Insights cell GetMetrics queries.
// Guest hostmetrics for this fleet are stored in mem1.
const DefaultInsightsRegion = "mem1"

// InsightsUnavailableMsg is returned when Insights answers with a non-JSON
// body (typical of the sandbox preview host). Point the client at
// https://api.digitalocean.com with insights:read or monitoring:read.
const InsightsUnavailableMsg = "host metrics require the Insights API on https://api.digitalocean.com " +
	"(token scopes insights:read or monitoring:read); " +
	"this API URL returned a non-JSON Insights response"

// Metric is one E2B-shaped sandbox metrics sample.
type Metric struct {
	// TimestampUnix is seconds since epoch.
	TimestampUnix int64 `json:"timestampUnix"`
	// Timestamp is RFC3339 UTC. Deprecated in the E2B schema; kept for callers.
	Timestamp  time.Time `json:"timestamp"`
	CPUCount   int32     `json:"cpuCount"`
	CPUUsedPct float64   `json:"cpuUsedPct"`
	MemUsed    int64     `json:"memUsed"`
	MemTotal   int64     `json:"memTotal"`
	MemCache   int64     `json:"memCache"`
	DiskUsed   int64     `json:"diskUsed"`
	DiskTotal  int64     `json:"diskTotal"`
}

// GetMetricsParams are the options for GetMetrics.
type GetMetricsParams struct {
	// Start is the inclusive start of the window. Required.
	Start time.Time
	// End is the inclusive end of the window. Required; must be after Start.
	End time.Time
	// Step is the PromQL step. Defaults to 30s (guest hostmetrics interval).
	Step time.Duration
}

// GetMetrics returns E2B-shaped host metrics for this sandbox from Insights
// PromQL. The token needs insights:read or monitoring:read. Insights is served
// on https://api.digitalocean.com; a non-JSON answer from another API URL
// (such as the sandbox preview host) is returned as an error containing
// InsightsUnavailableMsg. An empty window returns an empty slice.
//
// Also available as Client.GetMetrics(ctx, sandboxID, params) without fetching
// the sandbox first (same dual shape as Pause/Kill).
func (s *Sandbox) GetMetrics(ctx context.Context, params GetMetricsParams) ([]Metric, error) {
	if s == nil || s.Info.ID == "" {
		return nil, fmt.Errorf("sandbox: sandbox id is required")
	}
	return s.client.GetMetrics(ctx, s.Info.ID, params)
}

// GetMetrics returns E2B-shaped host metrics for sandboxID from Insights
// PromQL without fetching the sandbox. The token needs insights:read or
// monitoring:read. An empty window returns an empty slice.
func (c *Client) GetMetrics(ctx context.Context, sandboxID string, params GetMetricsParams) ([]Metric, error) {
	if params.Start.IsZero() || params.End.IsZero() {
		return nil, fmt.Errorf("sandbox: GetMetrics requires Start and End")
	}
	if !params.End.After(params.Start) {
		return nil, fmt.Errorf("sandbox: GetMetrics End must be after Start")
	}
	if sandboxID == "" {
		return nil, fmt.Errorf("sandbox: sandbox id is required")
	}
	step := params.Step
	if step <= 0 {
		step = 30 * time.Second
	}
	start := formatPromTime(params.Start)
	end := formatPromTime(params.End)
	stepStr := formatPromDuration(step)

	type namedQuery struct {
		key string
		q   string
	}
	queries := []namedQuery{
		{"cpu_count", metricSelector("do.mars.system.cpu.logical.count", sandboxID)},
		{"cpu_util", metricSelector("do.mars.system.cpu.utilization", sandboxID)},
		{"mem_usage", metricSelector("do.mars.system.memory.usage", sandboxID)},
		{"mem_util", metricSelector("do.mars.system.memory.utilization", sandboxID)},
		{"fs_usage", metricSelector("do.mars.system.filesystem.usage", sandboxID)},
	}

	results := make(map[string]*godo.PromQueryRangeResponse, len(queries))
	errs := make([]error, len(queries))
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, nq := range queries {
		wg.Add(1)
		go func(i int, nq namedQuery) {
			defer wg.Done()
			out, _, err := c.API.Insights.QueryRange(ctx, DefaultInsightsRegion, &godo.PromQueryRangeOptions{
				Query: nq.q,
				Start: start,
				End:   end,
				Step:  stepStr,
			})
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errs[i] = fmt.Errorf("%s: %w", nq.key, wrapInsightsErr(err))
				return
			}
			results[nq.key] = out
		}(i, nq)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, fmt.Errorf("sandbox: insights query: %w", err)
		}
	}

	return assembleMetrics(results), nil
}

// wrapInsightsErr rewrites HTML / JSON-decode Insights failures into
// InsightsUnavailableMsg while leaving other API errors unchanged.
func wrapInsightsErr(err error) error {
	if err == nil {
		return nil
	}
	if insightsResponseNotJSON(err) {
		return fmt.Errorf("%s: %w", InsightsUnavailableMsg, err)
	}
	return err
}

func insightsResponseNotJSON(err error) bool {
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

func formatPromTime(t time.Time) string {
	return strconv.FormatInt(t.UTC().Unix(), 10)
}

func formatPromDuration(d time.Duration) string {
	sec := int64(math.Round(d.Seconds()))
	if sec < 1 {
		sec = 1
	}
	return strconv.FormatInt(sec, 10) + "s"
}

func metricSelector(name, sandboxID string) string {
	return fmt.Sprintf(`{__name__=%q,sandbox_id=%q}`, name, sandboxID)
}

func assembleMetrics(results map[string]*godo.PromQueryRangeResponse) []Metric {
	byTS := map[int64]*Metric{}
	ensure := func(ts int64) *Metric {
		m, ok := byTS[ts]
		if !ok {
			m = &Metric{
				TimestampUnix: ts,
				Timestamp:     time.Unix(ts, 0).UTC(),
			}
			byTS[ts] = m
		}
		return m
	}

	forEachSample(results["cpu_count"], func(_ map[string]string, ts int64, v float64) {
		m := ensure(ts)
		if m.CPUCount == 0 {
			m.CPUCount = int32(math.Round(v))
		}
	})

	type cpuAcc struct {
		idleSum, idleN float64
		allSum, allN   float64
		hasState       bool
	}
	cpuByTS := map[int64]*cpuAcc{}
	forEachSample(results["cpu_util"], func(metric map[string]string, ts int64, v float64) {
		acc := cpuByTS[ts]
		if acc == nil {
			acc = &cpuAcc{}
			cpuByTS[ts] = acc
		}
		state := label(metric, "system_state", "state")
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
		used, cached, total float64
		hasState            bool
		any                 float64
	}
	memByTS := map[int64]*memAcc{}
	forEachSample(results["mem_usage"], func(metric map[string]string, ts int64, v float64) {
		acc := memByTS[ts]
		if acc == nil {
			acc = &memAcc{}
			memByTS[ts] = acc
		}
		state := label(metric, "system_state", "state")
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
	memUtilByTS := map[int64]float64{}
	forEachSample(results["mem_util"], func(metric map[string]string, ts int64, v float64) {
		state := label(metric, "system_state", "state")
		if state == "" || state == "used" {
			memUtilByTS[ts] = v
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
		if u, ok := memUtilByTS[ts]; ok && u > 0 {
			m.MemTotal = int64(math.Round(acc.any / u))
		}
	}

	type diskAcc struct {
		used, free float64
	}
	rootDisk := map[int64]*diskAcc{}
	otherDisk := map[int64]*diskAcc{}
	forEachSample(results["fs_usage"], func(metric map[string]string, ts int64, v float64) {
		mount := label(metric, "filesystem_mountpoint", "mountpoint")
		state := label(metric, "system_state", "state")
		dest := otherDisk
		switch mount {
		case "/", "":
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
	applyDisk := func(src map[int64]*diskAcc) {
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
	applyDisk(rootDisk)
	applyDisk(otherDisk)

	out := make([]Metric, 0, len(byTS))
	for _, m := range byTS {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TimestampUnix < out[j].TimestampUnix })
	return out
}

func forEachSample(resp *godo.PromQueryRangeResponse, fn func(metric map[string]string, ts int64, v float64)) {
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

func label(metric map[string]string, keys ...string) string {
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

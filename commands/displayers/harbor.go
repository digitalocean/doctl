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

package displayers

import (
	"bytes"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/internal/ui"
)

func harborTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// harborTaskCount is the Tasks column. A nil task list means the count is
// unknown (the list endpoint omits tasks, and failed datasets have none),
// which is not the same as a dataset that is known to contain zero tasks.
func harborTaskCount(tasks []do.HarborDatasetTask) any {
	if tasks == nil {
		return "-"
	}
	return len(tasks)
}

// harborErrorColumnWidth is the widest a long error may be in the terminal
// table. A longer message continues on the next line of the same row. A
// shorter message keeps its own width.
const harborErrorColumnWidth = 56

// harborDatasetError is the Error column. Only a failed dataset has one.
// Newlines are flattened. The terminal table wraps a long message inside the
// column. JSON still carries the error the server sent.
func harborDatasetError(d do.HarborDataset) string {
	if d.Status != do.HarborDatasetFailed {
		return ""
	}
	return strings.Join(strings.Fields(d.Error), " ")
}

// harborJSON writes one object when single is set and there is exactly one
// item, so commands about one resource print an object rather than an array.
func harborJSON[T any](items []T, single bool, out io.Writer) error {
	if single && len(items) == 1 {
		return writeJSON(items[0], out)
	}
	if items == nil {
		items = []T{}
	}
	return writeJSON(items, out)
}

func harborSize(n int64) string {
	if n <= 0 {
		return ""
	}
	return BytesToHumanReadableUnitBinary(uint64(n))
}

func harborLintSummary(r *do.HarborLintReport) string {
	if r == nil {
		return ""
	}
	counts := map[string]int{}
	for _, f := range r.Findings {
		sev := strings.ToLower(f.Severity)
		if sev == "" {
			sev = "finding"
		}
		counts[sev]++
	}
	var parts []string
	if r.Passed != nil {
		if *r.Passed {
			parts = append(parts, "passed")
		} else {
			parts = append(parts, "failed")
		}
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%d %s", counts[k], k))
	}
	return strings.Join(parts, ", ")
}

// HarborLintFindings displays lint findings.
type HarborLintFindings struct {
	Findings []do.HarborLintFinding
}

var _ Displayable = &HarborLintFindings{}

func (v *HarborLintFindings) JSON(out io.Writer) error {
	return harborJSON(v.Findings, false, out)
}

func (v *HarborLintFindings) Cols() []string {
	return []string{"Severity", "Rule", "Path", "Message"}
}

func (v *HarborLintFindings) ColMap() map[string]string {
	return map[string]string{"Severity": "Severity", "Rule": "Rule", "Path": "Path", "Message": "Message"}
}

func (v *HarborLintFindings) KV() []map[string]any {
	out := make([]map[string]any, 0, len(v.Findings))
	for _, f := range v.Findings {
		file := f.Path
		if file == "" {
			file = f.File
		}
		if f.Task != "" {
			file = f.Task + ": " + file
		}
		out = append(out, map[string]any{"Severity": f.Severity, "Rule": f.Rule, "Path": file, "Message": f.Message})
	}
	return out
}

// HarborDatasetDownload displays a downloaded dataset.
type HarborDatasetDownload struct {
	Result *do.HarborDatasetDownloadResult
}

var _ Displayable = &HarborDatasetDownload{}

func (v *HarborDatasetDownload) JSON(out io.Writer) error { return writeJSON(v.Result, out) }

func (v *HarborDatasetDownload) Cols() []string { return []string{"Name", "Digest", "Files", "Path"} }

func (v *HarborDatasetDownload) ColMap() map[string]string {
	return map[string]string{"Name": "Name", "Digest": "Digest", "Files": "Files", "Path": "Path"}
}

func (v *HarborDatasetDownload) KV() []map[string]any {
	if v.Result == nil {
		return nil
	}
	r := v.Result
	return []map[string]any{{"Name": r.Name, "Digest": r.Digest, "Files": r.Files, "Path": r.Path}}
}

// HarborDatasets displays datasets.
type HarborDatasets struct {
	Datasets []do.HarborDataset
	Single   bool
}

var _ Displayable = &HarborDatasets{}

func (v *HarborDatasets) JSON(out io.Writer) error {
	return harborJSON(v.Datasets, v.Single, out)
}

func (v *HarborDatasets) Cols() []string {
	// Both views show the task count, not the task names: a dataset can hold
	// thousands of tasks. Names are opt-in with --format Tasks on a list. The
	// digest is left for --format Digest because it is wider than a terminal.
	if v.Single {
		return []string{"UUID", "Name", "Status", "TaskCount", "CreatedAt", "Updated", "Error"}
	}
	return []string{"Name", "Status", "TaskCount", "UUID", "CreatedAt", "Error"}
}

func (v *HarborDatasets) ColMap() map[string]string {
	return map[string]string{
		"UUID":        "UUID",
		"Name":        "Name",
		"Status":      "Status",
		"Digest":      "Digest",
		"Description": "Description",
		"Tasks":       "Tasks",
		"TaskCount":   "Task Count",
		"CreatedAt":   "Created At",
		"Updated":     "Updated",
		"Error":       "Error",
	}
}

// WriteHarborDatasetTable draws the dataset list. On a terminal a rule
// separates datasets, and a Tasks column (only when --format asks for it)
// lists each task on its own line. A pipe stays one dataset to a line, so a
// script can read a row at a time.
func WriteHarborDatasetTable(out io.Writer, datasets []do.HarborDataset, noHeader bool, format string, env ui.Env) error {
	item := &HarborDatasets{Datasets: datasets}
	cols, err := harborListColumns(format, item)
	if err != nil {
		return err
	}
	if !env.DataTTY {
		var include []string
		if strings.TrimSpace(format) != "" {
			include = cols
		}
		return DisplayText(item, out, noHeader, include, env)
	}

	kv := item.KV()
	var headers []string
	if !noHeader {
		headers = make([]string, len(cols))
		for i, col := range cols {
			headers[i] = item.ColMap()[col]
		}
	}
	blocks := make([][][]string, len(datasets))
	widths := make([]int, len(cols))
	for i, header := range headers {
		widths[i] = ansi.StringWidth(header)
	}
	for i := range datasets {
		blocks[i] = harborDatasetLines(datasets[i], kv[i], cols, true)
		for col, lines := range blocks[i] {
			for _, line := range lines {
				if w := ansi.StringWidth(line); w > widths[col] {
					widths[col] = w
				}
			}
		}
	}
	wrapHarborErrorColumn(blocks, widths, cols, headers, env.DataWidth)

	var buf bytes.Buffer
	r := newRenderer(&buf, env)
	frame := frameStyle(env)
	vertical := r.vertical()
	pad := strings.Repeat(" ", cellPad)
	rule := func(left, join, right string) {
		segments := make([]string, len(widths))
		for i, w := range widths {
			segments[i] = strings.Repeat(r.border.Top, w+2*cellPad)
		}
		buf.WriteString(env.Sprint(frame, left+strings.Join(segments, join)+right))
		buf.WriteString("\n")
	}
	statusCol := -1
	for i, col := range cols {
		if col == "Status" {
			statusCol = i
		}
	}
	writeLine := func(lines [][]string, n int, paintStatus bool) {
		buf.WriteString(vertical)
		for col, width := range widths {
			cell := ""
			if n < len(lines[col]) {
				cell = lines[col][n]
			}
			// Width is the plain text. Color is applied after, so the rules stay aligned.
			fill := strings.Repeat(" ", width-ansi.StringWidth(cell))
			shown := cell
			if paintStatus && col == statusCol && cell != "" {
				if tone, ok := ui.ToneFor(cell); ok {
					shown = env.SprintTone(tone, cell)
				}
			}
			buf.WriteString(pad + shown + fill + pad + vertical)
		}
		buf.WriteString("\n")
	}

	if len(widths) == 0 {
		return nil
	}
	rule(r.border.TopLeft, r.border.MiddleTop, r.border.TopRight)
	if headers != nil {
		head := make([][]string, len(headers))
		for i, header := range headers {
			head[i] = []string{header}
		}
		writeLine(head, 0, false)
		rule(r.border.MiddleLeft, r.border.Middle, r.border.MiddleRight)
	}
	for i, block := range blocks {
		height := 1
		for _, lines := range block {
			if len(lines) > height {
				height = len(lines)
			}
		}
		for n := 0; n < height; n++ {
			writeLine(block, n, true)
		}
		if i < len(blocks)-1 {
			rule(r.border.MiddleLeft, r.border.Middle, r.border.MiddleRight)
		}
	}
	rule(r.border.BottomLeft, r.border.MiddleBottom, r.border.BottomRight)
	_, err = buf.WriteTo(out)
	return err
}

func harborListColumns(format string, item *HarborDatasets) ([]string, error) {
	format = strings.TrimSpace(format)
	if format == "" {
		return item.Cols(), nil
	}
	var cols []string
	for _, col := range strings.Split(strings.Join(strings.Fields(format), ""), ",") {
		if col == "" {
			continue
		}
		if item.ColMap()[col] == "" {
			return nil, fmt.Errorf("unknown column %q", col)
		}
		cols = append(cols, col)
	}
	if len(cols) == 0 {
		return item.Cols(), nil
	}
	return cols, nil
}

// wrapHarborErrorColumn folds a long error into the width left in the
// terminal, and never wider than harborErrorColumnWidth. Other columns keep
// the width of their text. A message that already fits is left on one line.
func wrapHarborErrorColumn(blocks [][][]string, widths []int, cols, headers []string, maxWidth int) {
	errCol := -1
	for i, col := range cols {
		if col == "Error" {
			errCol = i
			break
		}
	}
	if errCol < 0 || errCol >= len(widths) {
		return
	}

	limit := harborErrorColumnWidth
	if maxWidth > 0 {
		others := 0
		for i, w := range widths {
			if i != errCol {
				others += w
			}
		}
		if room := contentBudget(maxWidth, len(cols), true) - others; room < limit {
			limit = room
		}
	}
	floor := 1
	if errCol < len(headers) {
		floor = ansi.StringWidth(headers[errCol])
	}
	if limit < floor {
		limit = floor
	}
	if widths[errCol] <= limit {
		return
	}
	widths[errCol] = limit
	for i := range blocks {
		if errCol >= len(blocks[i]) {
			continue
		}
		text := strings.TrimSpace(strings.Join(blocks[i][errCol], " "))
		if text == "" {
			blocks[i][errCol] = []string{""}
			continue
		}
		blocks[i][errCol] = wrapValue(text, limit)
	}
}

func harborDatasetLines(d do.HarborDataset, row map[string]any, cols []string, human bool) [][]string {
	lines := make([][]string, len(cols))
	for i, col := range cols {
		if col == "Tasks" {
			names := make([]string, 0, len(d.Tasks))
			for _, task := range d.Tasks {
				if task.Name != "" {
					names = append(names, task.Name)
				}
			}
			if len(names) == 0 {
				names = []string{""}
			}
			lines[i] = names
			continue
		}
		lines[i] = []string{formatCell(row[col], human)}
	}
	return lines
}

func (v *HarborDatasets) KV() []map[string]any {
	out := make([]map[string]any, 0, len(v.Datasets))
	for _, d := range v.Datasets {
		names := make([]string, len(d.Tasks))
		for i, t := range d.Tasks {
			names[i] = t.Name
		}
		updated := d.UpdatedAt
		if updated == nil {
			updated = d.PublishedAt
		}
		taskCount := harborTaskCount(d.Tasks)
		if v.Single {
			// get returns every task, so no tasks means zero, not an unknown count.
			taskCount = len(d.Tasks)
		}
		out = append(out, map[string]any{
			"UUID":        d.UUID,
			"Name":        d.Name,
			"Status":      d.Status,
			"Digest":      d.Digest,
			"Description": d.Description,
			"Tasks":       strings.Join(names, ", "),
			"TaskCount":   taskCount,
			"CreatedAt":   harborTime(d.CreatedAt),
			"Updated":     harborTime(updated),
			"Error":       harborDatasetError(d),
		})
	}
	return out
}

// HarborJobs displays jobs.
type HarborJobs struct {
	Jobs   []do.HarborJob
	Single bool
}

var _ Displayable = &HarborJobs{}

func (v *HarborJobs) JSON(out io.Writer) error {
	return harborJSON(v.Jobs, v.Single, out)
}

func (v *HarborJobs) Cols() []string {
	if v.Single {
		cols := []string{"UUID", "Name", "Status", "Progress", "Errored", "Agents", "CreatedAt", "CompletedAt"}
		// The error is shown only when the job has one.
		if len(v.Jobs) > 0 && v.Jobs[0].ErrorDescription != "" {
			cols = append(cols, "Error")
		}
		return cols
	}
	return []string{"UUID", "Name", "Status", "Progress", "Errored", "CreatedAt"}
}

func (v *HarborJobs) ColMap() map[string]string {
	return map[string]string{
		"UUID":        "UUID",
		"Name":        "Name",
		"Status":      "Status",
		"Progress":    "Trial Progress",
		"Errored":     "Errored",
		"Agents":      "Agents",
		"CreatedAt":   "Created At",
		"CompletedAt": "Completed At",
		"Error":       "Error",
	}
}

func (v *HarborJobs) KV() []map[string]any {
	out := make([]map[string]any, 0, len(v.Jobs))
	for _, j := range v.Jobs {
		agents := make([]string, len(j.Agents))
		for i, a := range j.Agents {
			agents[i] = a.Name + "/" + a.ModelName
		}
		out = append(out, map[string]any{
			"UUID":        j.JobUUID,
			"Name":        j.Name,
			"Status":      j.Status,
			"Progress":    fmt.Sprintf("%d/%d", j.NCompleted, j.NTrials),
			"Errored":     j.NErrored,
			"Agents":      strings.Join(agents, ","),
			"CreatedAt":   harborTime(j.CreatedAt),
			"CompletedAt": harborTime(j.CompletedAt),
			"Error":       j.ErrorDescription,
		})
	}
	return out
}

// HarborJobSummary displays a job's run summary, one row per candidate.
type HarborJobSummary struct {
	Summary do.HarborJobSummary
}

var _ Displayable = &HarborJobSummary{}

func (v *HarborJobSummary) JSON(out io.Writer) error {
	return writeJSON(v.Summary, out)
}

func (v *HarborJobSummary) Cols() []string {
	return []string{
		"Candidate", "PassRate", "PassAtK", "MeanReward",
		"Trials", "Scored", "Errored", "Cancelled", "Unscored", "Unfinished",
		"Status", "RewardKey", "Threshold",
	}
}

func (v *HarborJobSummary) ColMap() map[string]string {
	return map[string]string{
		"Candidate":  "Candidate",
		"PassRate":   "Pass Rate",
		"PassAtK":    "pass@k",
		"MeanReward": "Mean Reward",
		"Trials":     "Trials",
		"Scored":     "Scored",
		"Errored":    "Errored",
		"Cancelled":  "Cancelled",
		"Unscored":   "Unscored",
		"Unfinished": "Unfinished",
		"Status":     "Status",
		"RewardKey":  "Reward Key",
		"Threshold":  "Pass Threshold",
	}
}

func (v *HarborJobSummary) KV() []map[string]any {
	out := make([]map[string]any, 0, len(v.Summary.Candidates))
	for _, c := range v.Summary.Candidates {
		out = append(out, map[string]any{
			"Candidate":  harborCandidateName(c),
			"PassRate":   harborRate(c.PassRate),
			"PassAtK":    harborPassAtK(c.PassAtK),
			"MeanReward": harborRate(c.MeanReward),
			"Trials":     c.NTrials,
			"Scored":     c.NScored,
			"Errored":    c.NErrored,
			"Cancelled":  c.NCancelled,
			"Unscored":   c.NUnscored,
			"Unfinished": c.NUnfinished,
			"Status":     v.Summary.Status,
			"RewardKey":  harborRewardKey(v.Summary.PrimaryRewardKey),
			"Threshold":  harborThreshold(v.Summary.PassThreshold),
		})
	}
	return out
}

// harborCandidateName joins the parts of a candidate that are set.
func harborCandidateName(c do.HarborCandidateSummary) string {
	parts := make([]string, 0, 3)
	for _, part := range []string{c.AgentName, c.AgentVersion, c.ModelName} {
		if part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, "/")
}

// harborRate renders a nullable rate, with "-" when nothing has finished.
func harborRate(v *float64) string {
	if v == nil {
		return "-"
	}
	return fmt.Sprintf("%.3f", *v)
}

// harborRewardKey renders the primary reward, with "-" when no trial reported one.
func harborRewardKey(key string) string {
	if key == "" {
		return "-"
	}
	return key
}

// harborThreshold renders the pass threshold without trailing zeros.
func harborThreshold(v float64) string {
	return strconv.FormatFloat(v, 'g', -1, 64)
}

// harborPassAtK renders the curve as "1:0.60 2:0.65 3:0.70", ordered by k.
func harborPassAtK(curve map[string]float64) string {
	type point struct {
		k   int
		key string
	}
	points := make([]point, 0, len(curve))
	for key := range curve {
		n, err := strconv.Atoi(key)
		if err != nil {
			continue
		}
		points = append(points, point{k: n, key: key})
	}
	sort.Slice(points, func(i, j int) bool { return points[i].k < points[j].k })
	parts := make([]string, len(points))
	for i, p := range points {
		parts[i] = fmt.Sprintf("%d:%.2f", p.k, curve[p.key])
	}
	return strings.Join(parts, " ")
}

// HarborDatasetUploads displays dataset uploads, including one that is still validating.
type HarborDatasetUploads struct {
	Uploads []do.HarborDatasetUpload
}

var _ Displayable = &HarborDatasetUploads{}

func (v *HarborDatasetUploads) JSON(out io.Writer) error {
	return harborJSON(v.Uploads, true, out)
}

func (v *HarborDatasetUploads) Cols() []string {
	return []string{"UUID", "Dataset", "Status", "Error", "Updated"}
}

func (v *HarborDatasetUploads) ColMap() map[string]string {
	return map[string]string{
		"UUID":    "Upload UUID",
		"Dataset": "Dataset",
		"Status":  "Status",
		"Error":   "Error",
		"Updated": "Updated",
	}
}

func (v *HarborDatasetUploads) KV() []map[string]any {
	out := make([]map[string]any, 0, len(v.Uploads))
	for _, u := range v.Uploads {
		out = append(out, map[string]any{
			"UUID":    u.UUID,
			"Dataset": u.Dataset,
			"Status":  u.Status,
			"Error":   u.Error,
			"Updated": harborTime(u.UpdatedAt),
		})
	}
	return out
}

// HarborDownload displays a downloaded job.
type HarborDownload struct {
	Result *do.HarborDownloadResult
}

var _ Displayable = &HarborDownload{}

func (v *HarborDownload) JSON(out io.Writer) error { return writeJSON(v.Result, out) }

func (v *HarborDownload) Cols() []string {
	return []string{"JobUUID", "Downloaded", "Skipped", "Size", "Path"}
}

func (v *HarborDownload) ColMap() map[string]string {
	return map[string]string{"JobUUID": "Job UUID", "Downloaded": "Downloaded", "Skipped": "Skipped", "Size": "Size", "Path": "Path"}
}

func (v *HarborDownload) KV() []map[string]any {
	if v.Result == nil {
		return nil
	}
	r := v.Result
	return []map[string]any{{"JobUUID": r.JobUUID, "Downloaded": r.Downloaded, "Skipped": r.Skipped, "Size": harborSize(r.Bytes), "Path": r.Path}}
}

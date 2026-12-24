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

package displayers

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/godo"
)

// Sandbox displays sandboxes.
type Sandbox struct {
	Sandboxes do.Sandboxes
}

var _ Displayable = &Sandbox{}

func (s *Sandbox) JSON(out io.Writer) error {
	return writeJSON(s.Sandboxes, out)
}

// Cols keeps the original five columns: Agent and Model are available through
// --format only, so existing table consumers do not change.
func (s *Sandbox) Cols() []string {
	return []string{"ID", "Template", "State", "Size", "Created"}
}

func (s *Sandbox) ColMap() map[string]string {
	return map[string]string{
		"ID":       "ID",
		"Template": "Template",
		"State":    "State",
		"Size":     "Size",
		"Created":  "Created At",
		"Agent":    "Agent",
		"Model":    "Model",
	}
}

func (s *Sandbox) KV() []map[string]any {
	out := make([]map[string]any, 0, len(s.Sandboxes))
	for _, sb := range s.Sandboxes {
		// Both stay empty for a bare sandbox, which has no agent.
		var agentHarness, agentModel string
		if sb.Agent != nil {
			agentHarness, agentModel = sb.Agent.Harness, sb.Agent.Model
		}
		out = append(out, map[string]any{
			"ID":       sb.ID,
			"Template": sb.Template,
			"State":    FormatSandboxState(sb.State),
			"Size":     sb.SizeSlug,
			"Created":  sb.CreatedAt.UTC().Format(time.RFC3339),
			"Agent":    agentHarness,
			"Model":    agentModel,
		})
	}
	return out
}

// FormatSandboxState turns an API state such as SANDBOX_STATE_RUNNING into
// the short form shown in tables: running. JSON output keeps the API value.
func FormatSandboxState(state godo.SandboxState) string {
	return strings.ToLower(strings.TrimPrefix(string(state), "SANDBOX_STATE_"))
}

// SandboxExecSession displays background and keep-alive sandbox execs.
type SandboxExecSession struct {
	Execs do.SandboxExecSessions
}

var _ Displayable = &SandboxExecSession{}

func (s *SandboxExecSession) JSON(out io.Writer) error {
	return writeJSON(s.Execs, out)
}

func (s *SandboxExecSession) Cols() []string {
	return []string{"ExecID", "State", "Background", "PTY", "Argv", "ExitCode"}
}

func (s *SandboxExecSession) ColMap() map[string]string {
	return map[string]string{
		"ExecID":     "Exec ID",
		"State":      "State",
		"Background": "Background",
		"PTY":        "PTY",
		"Argv":       "Argv",
		"ExitCode":   "Exit Code",
	}
}

func (s *SandboxExecSession) KV() []map[string]any {
	out := make([]map[string]any, 0, len(s.Execs))
	for _, e := range s.Execs {
		var exit any
		if e.ExitCode != nil {
			exit = *e.ExitCode
		}
		out = append(out, map[string]any{
			"ExecID":     e.ExecID,
			"State":      e.State,
			"Background": e.Background,
			"PTY":        e.PTY,
			"Argv":       strings.Join(e.Argv, " "),
			"ExitCode":   exit,
		})
	}
	return out
}

// SandboxCommand displays the commands running in a sandbox.
type SandboxCommand struct {
	Commands do.SandboxCommands
}

var _ Displayable = &SandboxCommand{}

func (s *SandboxCommand) JSON(out io.Writer) error {
	return writeJSON(s.Commands, out)
}

func (s *SandboxCommand) Cols() []string {
	return []string{"PID", "Command", "Cwd"}
}

func (s *SandboxCommand) ColMap() map[string]string {
	return map[string]string{
		"PID":     "PID",
		"Command": "Command",
		"Cwd":     "Working Directory",
	}
}

func (s *SandboxCommand) KV() []map[string]any {
	out := make([]map[string]any, 0, len(s.Commands))
	for _, c := range s.Commands {
		out = append(out, map[string]any{
			"PID":     c.PID,
			"Command": c.Cmd,
			"Cwd":     c.Cwd,
		})
	}
	return out
}

// SandboxTemplate displays sandbox templates.
type SandboxTemplate struct {
	Templates do.SandboxTemplates
}

var _ Displayable = &SandboxTemplate{}

func (s *SandboxTemplate) JSON(out io.Writer) error {
	return writeJSON(s.Templates, out)
}

func (s *SandboxTemplate) Cols() []string {
	return []string{"ID", "Name", "Status", "BaseTemplate", "Image", "Created", "Updated"}
}

func (s *SandboxTemplate) ColMap() map[string]string {
	return map[string]string{
		"ID":           "ID",
		"Name":         "Name",
		"Status":       "Status",
		"BaseTemplate": "Base Template",
		"Image":        "Image",
		"Created":      "Created At",
		"Updated":      "Updated At",
	}
}

func (s *SandboxTemplate) KV() []map[string]any {
	out := make([]map[string]any, 0, len(s.Templates))
	for _, t := range s.Templates {
		out = append(out, map[string]any{
			"ID":           t.ID,
			"Name":         t.Name,
			"Status":       formatSandboxStatus(string(t.Status), "TEMPLATE_STATUS_"),
			"BaseTemplate": baseTemplateOf(t.Spec),
			"Image":        FormatSandboxImage(imageOf(t.Spec)),
			"Created":      t.CreatedAt.UTC().Format(time.RFC3339),
			"Updated":      t.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}
	return out
}

// SandboxTemplateBuild displays the builds of a sandbox template.
type SandboxTemplateBuild struct {
	Builds do.SandboxTemplateBuilds
}

var _ Displayable = &SandboxTemplateBuild{}

func (s *SandboxTemplateBuild) JSON(out io.Writer) error {
	return writeJSON(s.Builds, out)
}

func (s *SandboxTemplateBuild) Cols() []string {
	return []string{"ID", "TemplateID", "Status", "Error", "Created", "Updated"}
}

func (s *SandboxTemplateBuild) ColMap() map[string]string {
	return map[string]string{
		"ID":         "ID",
		"TemplateID": "Template ID",
		"Status":     "Status",
		"Error":      "Error",
		"Created":    "Created At",
		"Updated":    "Updated At",
	}
}

func (s *SandboxTemplateBuild) KV() []map[string]any {
	out := make([]map[string]any, 0, len(s.Builds))
	for _, b := range s.Builds {
		out = append(out, map[string]any{
			"ID":         b.ID,
			"TemplateID": b.TemplateID,
			"Status":     formatSandboxStatus(string(b.Status), "TEMPLATE_BUILD_STATUS_"),
			"Error":      b.Error,
			"Created":    b.CreatedAt.UTC().Format(time.RFC3339),
			"Updated":    b.UpdatedAt.UTC().Format(time.RFC3339),
		})
	}
	return out
}

// FormatSandboxImage writes an image as registry/repository:tag or
// registry/repository@digest. An empty or missing image is an empty string.
func FormatSandboxImage(img *godo.SandboxImageSource) string {
	if img == nil {
		return ""
	}
	ref := img.Repository
	if img.Registry != "" {
		ref = img.Registry + "/" + ref
	}
	switch {
	case img.Digest != "":
		return ref + "@" + img.Digest
	case img.Tag != "":
		return fmt.Sprintf("%s:%s", ref, img.Tag)
	}
	return ref
}

func imageOf(spec *godo.SandboxTemplateSpec) *godo.SandboxImageSource {
	if spec == nil {
		return nil
	}
	return spec.Image
}

func baseTemplateOf(spec *godo.SandboxTemplateSpec) string {
	if spec == nil {
		return ""
	}
	return spec.BaseTemplate
}

func formatSandboxStatus(status, prefix string) string {
	return strings.ToLower(strings.TrimPrefix(status, prefix))
}

// FormatSandboxTemplateStatus shortens an API status such as
// TEMPLATE_STATUS_READY to ready.
func FormatSandboxTemplateStatus(status godo.SandboxTemplateStatus) string {
	return formatSandboxStatus(string(status), "TEMPLATE_STATUS_")
}

// SandboxSnapshot displays sandbox snapshots.
type SandboxSnapshot struct {
	Snapshots do.SandboxSnapshots
}

var _ Displayable = &SandboxSnapshot{}

func (s *SandboxSnapshot) JSON(out io.Writer) error {
	return writeJSON(s.Snapshots, out)
}

func (s *SandboxSnapshot) Cols() []string {
	return []string{"ID", "SandboxID", "Name", "State", "Size", "Created", "TTL"}
}

func (s *SandboxSnapshot) ColMap() map[string]string {
	return map[string]string{
		"ID":        "ID",
		"SandboxID": "Sandbox ID",
		"Name":      "Name",
		"State":     "State",
		"Size":      "Size",
		"Created":   "Created At",
		"TTL":       "TTL",
		"Error":     "Error",
	}
}

func (s *SandboxSnapshot) KV() []map[string]any {
	out := make([]map[string]any, 0, len(s.Snapshots))
	for _, snap := range s.Snapshots {
		out = append(out, map[string]any{
			"ID":        snap.ID,
			"SandboxID": snap.SandboxID,
			"Name":      snap.Name,
			"State":     FormatSandboxSnapshotState(snap.State),
			"Size":      FormatSandboxSnapshotSize(snap.Size()),
			"Created":   snap.CreatedAt.UTC().Format(time.RFC3339),
			"TTL":       snap.TTL,
			"Error":     snap.ErrorMessage,
		})
	}
	return out
}

// FormatSandboxSnapshotState shortens an API state such as
// SNAPSHOT_STATE_COMPLETE to complete.
func FormatSandboxSnapshotState(state godo.SandboxSnapshotState) string {
	return formatSandboxStatus(string(state), "SNAPSHOT_STATE_")
}

// FormatSandboxSnapshotSize writes a size in bytes in binary units, such as
// 1.0 GiB. An unset size (0) is an empty string.
func FormatSandboxSnapshotSize(bytes uint64) string {
	if bytes == 0 {
		return ""
	}
	const unit = 1024
	if bytes < unit {
		return fmt.Sprintf("%d B", bytes)
	}
	div, exp := uint64(unit), 0
	for n := bytes / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(bytes)/float64(div), "KMGTPE"[exp])
}

// SandboxFile displays the files, directories and symlinks of a sandbox.
type SandboxFile struct {
	Entries do.SandboxFileEntries
}

var _ Displayable = &SandboxFile{}

func (s *SandboxFile) JSON(out io.Writer) error {
	return writeJSON(s.Entries, out)
}

func (s *SandboxFile) Cols() []string {
	return []string{"Name", "Type", "Size", "Permissions", "Owner", "Modified", "Path"}
}

func (s *SandboxFile) ColMap() map[string]string {
	return map[string]string{
		"Name":          "Name",
		"Type":          "Type",
		"Size":          "Size",
		"Permissions":   "Permissions",
		"Owner":         "Owner",
		"Group":         "Group",
		"Modified":      "Modified At",
		"Path":          "Path",
		"SymlinkTarget": "Symlink Target",
	}
}

func (s *SandboxFile) KV() []map[string]any {
	out := make([]map[string]any, 0, len(s.Entries))
	for _, e := range s.Entries {
		out = append(out, sandboxFileEntryKV(e.SandboxFileEntry))
	}
	return out
}

func sandboxFileEntryKV(e *godo.SandboxFileEntry) map[string]any {
	return map[string]any{
		"Name":          e.Name,
		"Type":          FormatSandboxFileEntryType(e.Type),
		"Size":          e.Size,
		"Permissions":   e.Permissions,
		"Owner":         e.Owner,
		"Group":         e.Group,
		"Modified":      formatSandboxFileTime(e.ModifiedTime),
		"Path":          e.Path,
		"SymlinkTarget": e.SymlinkTarget,
	}
}

func formatSandboxFileTime(t godo.Timestamp) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// FormatSandboxFileEntryType shortens an API type such as
// FILE_ENTRY_TYPE_DIRECTORY to directory. JSON output keeps the API value.
func FormatSandboxFileEntryType(t godo.SandboxFileEntryType) string {
	return formatSandboxStatus(string(t), "FILE_ENTRY_TYPE_")
}

// SandboxDirectoryCreated displays the result of `sandbox files mkdir`.
type SandboxDirectoryCreated struct {
	Directory do.SandboxDirectoryCreated
}

var _ Displayable = &SandboxDirectoryCreated{}

func (s *SandboxDirectoryCreated) JSON(out io.Writer) error {
	return writeJSON(s.Directory, out)
}

func (s *SandboxDirectoryCreated) Cols() []string {
	return []string{"Path", "Created", "Permissions", "Owner", "Modified"}
}

func (s *SandboxDirectoryCreated) ColMap() map[string]string {
	m := (&SandboxFile{}).ColMap()
	m["Created"] = "Created"
	return m
}

func (s *SandboxDirectoryCreated) KV() []map[string]any {
	if s.Directory.SandboxDirectoryCreated == nil {
		return nil
	}
	kv := sandboxFileEntryKV(&s.Directory.Entry)
	kv["Created"] = s.Directory.Created
	return []map[string]any{kv}
}

// SandboxFileUpload displays the result of `sandbox files upload`.
type SandboxFileUpload struct {
	Upload do.SandboxFileUpload
}

var _ Displayable = &SandboxFileUpload{}

func (s *SandboxFileUpload) JSON(out io.Writer) error {
	return writeJSON(s.Upload, out)
}

func (s *SandboxFileUpload) Cols() []string {
	return []string{"Path", "BytesWritten"}
}

func (s *SandboxFileUpload) ColMap() map[string]string {
	return map[string]string{
		"Path":         "Path",
		"BytesWritten": "Bytes Written",
	}
}

func (s *SandboxFileUpload) KV() []map[string]any {
	return []map[string]any{{
		"Path":         s.Upload.Path,
		"BytesWritten": s.Upload.BytesWritten,
	}}
}

// SandboxFileExists displays the result of `sandbox files exists` as JSON.
// Text output is the bare true or false, printed by the command.
type SandboxFileExists struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists"`
}

var _ Displayable = &SandboxFileExists{}

func (s *SandboxFileExists) JSON(out io.Writer) error {
	return writeJSON(s, out)
}

func (s *SandboxFileExists) Cols() []string {
	return []string{"Exists"}
}

func (s *SandboxFileExists) ColMap() map[string]string {
	return map[string]string{"Path": "Path", "Exists": "Exists"}
}

func (s *SandboxFileExists) KV() []map[string]any {
	return []map[string]any{{"Path": s.Path, "Exists": s.Exists}}
}

// SandboxFork displays the results of a fork.
type SandboxFork struct {
	Forks []godo.SandboxForkResult
}

var _ Displayable = &SandboxFork{}

func (s *SandboxFork) JSON(out io.Writer) error {
	return writeJSON(s.Forks, out)
}

func (s *SandboxFork) Cols() []string {
	return []string{"ID", "State", "Size", "Snapshot", "Error"}
}

func (s *SandboxFork) ColMap() map[string]string {
	return map[string]string{
		"ID":       "ID",
		"State":    "State",
		"Size":     "Size",
		"Snapshot": "Snapshot ID",
		"Error":    "Error",
	}
}

func (s *SandboxFork) KV() []map[string]any {
	out := make([]map[string]any, 0, len(s.Forks))
	for _, f := range s.Forks {
		row := map[string]any{"ID": "", "State": "", "Size": "", "Snapshot": "", "Error": ""}
		switch {
		case f.Sandbox != nil:
			row["ID"] = f.Sandbox.ID
			row["State"] = FormatSandboxState(f.Sandbox.State)
			row["Size"] = f.Sandbox.SizeSlug
			row["Snapshot"] = f.Sandbox.SnapshotID
		case f.Error != nil:
			row["Error"] = f.Error.Message
		}
		out = append(out, row)
	}
	return out
}

// SandboxWorkspace displays sandbox workspaces.
type SandboxWorkspace struct {
	Workspaces do.SandboxWorkspaces
}

var _ Displayable = &SandboxWorkspace{}

func (w *SandboxWorkspace) JSON(out io.Writer) error {
	return writeJSON(w.Workspaces, out)
}

func (w *SandboxWorkspace) Cols() []string {
	return []string{"ID", "Name", "SizeGiB", "State", "AttachedSandbox", "LastSaved", "Created"}
}

func (w *SandboxWorkspace) ColMap() map[string]string {
	return map[string]string{
		"ID":              "ID",
		"Name":            "Name",
		"SizeGiB":         "Size (GiB)",
		"State":           "State",
		"AttachedSandbox": "Attached Sandbox",
		"LastSaved":       "Last Saved At",
		"Created":         "Created At",
	}
}

func (w *SandboxWorkspace) KV() []map[string]any {
	out := make([]map[string]any, 0, len(w.Workspaces))
	for _, ws := range w.Workspaces {
		out = append(out, map[string]any{
			"ID":              ws.ID,
			"Name":            ws.Name,
			"SizeGiB":         ws.SizeLimitGiB,
			"State":           FormatSandboxWorkspaceState(ws.State),
			"AttachedSandbox": ws.AttachedSandboxID,
			"LastSaved":       formatSandboxFileTime(ws.LastSavedAt),
			"Created":         formatSandboxFileTime(ws.CreatedAt),
		})
	}
	return out
}

// FormatSandboxWorkspaceState shortens an API state such as
// WORKSPACE_STATE_AVAILABLE to available.
func FormatSandboxWorkspaceState(state godo.SandboxWorkspaceState) string {
	return formatSandboxStatus(string(state), "WORKSPACE_STATE_")
}

// SandboxIngress displays sandbox preview URLs.
type SandboxIngress struct {
	URLs []godo.SandboxIngressURL
}

var _ Displayable = &SandboxIngress{}

func (i *SandboxIngress) JSON(out io.Writer) error {
	return writeJSON(i.URLs, out)
}

func (i *SandboxIngress) Cols() []string {
	return []string{"ID", "SandboxID", "Port", "State", "URL", "Created"}
}

func (i *SandboxIngress) ColMap() map[string]string {
	return map[string]string{
		"ID":        "ID",
		"SandboxID": "Sandbox ID",
		"Port":      "Port",
		"State":     "State",
		"URL":       "URL",
		"Created":   "Created At",
	}
}

func (i *SandboxIngress) KV() []map[string]any {
	out := make([]map[string]any, 0, len(i.URLs))
	for _, u := range i.URLs {
		out = append(out, map[string]any{
			"ID":        u.ID,
			"SandboxID": u.SandboxID,
			"Port":      u.Port,
			"State":     FormatSandboxIngressState(u.State),
			"URL":       u.URL,
			"Created":   formatSandboxFileTime(u.CreatedAt),
		})
	}
	return out
}

// FormatSandboxIngressState shortens an API state such as
// INGRESS_URL_STATE_READY to ready.
func FormatSandboxIngressState(state godo.SandboxIngressURLState) string {
	return formatSandboxStatus(string(state), "INGRESS_URL_STATE_")
}

// SandboxMetricRow is one E2B-shaped sandbox metrics sample.
type SandboxMetricRow struct {
	TimestampUnix int64     `json:"timestampUnix"`
	Timestamp     time.Time `json:"timestamp"`
	CPUCount      int32     `json:"cpuCount"`
	CPUUsedPct    float64   `json:"cpuUsedPct"`
	MemUsed       int64     `json:"memUsed"`
	MemTotal      int64     `json:"memTotal"`
	MemCache      int64     `json:"memCache"`
	DiskUsed      int64     `json:"diskUsed"`
	DiskTotal     int64     `json:"diskTotal"`
}

// SandboxMetric displays sandbox host metrics.
type SandboxMetric struct {
	Metrics []SandboxMetricRow
}

var _ Displayable = &SandboxMetric{}

func (s *SandboxMetric) JSON(out io.Writer) error {
	return writeJSON(s.Metrics, out)
}

func (s *SandboxMetric) Cols() []string {
	return []string{"Timestamp", "CPUCount", "CPUUsedPct", "MemUsed", "MemTotal", "MemCache", "DiskUsed", "DiskTotal"}
}

func (s *SandboxMetric) ColMap() map[string]string {
	return map[string]string{
		"Timestamp":  "Timestamp",
		"CPUCount":   "CPU",
		"CPUUsedPct": "CPU %",
		"MemUsed":    "Mem Used",
		"MemTotal":   "Mem Total",
		"MemCache":   "Mem Cache",
		"DiskUsed":   "Disk Used",
		"DiskTotal":  "Disk Total",
	}
}

func (s *SandboxMetric) KV() []map[string]any {
	out := make([]map[string]any, 0, len(s.Metrics))
	for _, m := range s.Metrics {
		out = append(out, map[string]any{
			"Timestamp":  m.Timestamp.UTC().Format(time.RFC3339),
			"CPUCount":   m.CPUCount,
			"CPUUsedPct": fmt.Sprintf("%.1f", m.CPUUsedPct),
			"MemUsed":    m.MemUsed,
			"MemTotal":   m.MemTotal,
			"MemCache":   m.MemCache,
			"DiskUsed":   m.DiskUsed,
			"DiskTotal":  m.DiskTotal,
		})
	}
	return out
}

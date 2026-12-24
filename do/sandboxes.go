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
	"io"
	"os"
	"os/signal"

	"github.com/digitalocean/godo"
	"github.com/digitalocean/godo/sandbox"
)

// Sandbox wraps a godo Sandbox.
type Sandbox struct {
	*godo.Sandbox
}

// Sandboxes is a slice of Sandbox.
type Sandboxes []Sandbox

// SandboxesService is an interface for interacting with DigitalOcean's
// sandbox API.
type SandboxesService interface {
	List(state godo.SandboxState) (Sandboxes, error)
	Get(sandboxID string) (*Sandbox, error)
	Create(req *godo.SandboxCreateRequest) (*Sandbox, error)
	Delete(sandboxID string) error
	Pause(sandboxID string) (*Sandbox, error)
	Resume(sandboxID string) (*Sandbox, error)
	Rollback(sandboxID, snapshotID, idempotencyKey string) (*Sandbox, error)
	Fork(sandboxID string, count int, idempotencyKey string) (*godo.SandboxForkResponse, error)

	ListCommands(sandboxID string) (SandboxCommands, error)
	StartCommand(sandboxID string, req *godo.SandboxCommandStartRequest) (int64, error)
	StartCommandWait(ctx context.Context, sandboxID string, req *godo.SandboxCommandStartRequest) (*godo.SandboxCommandResult, error)
	StreamCommand(ctx context.Context, sandboxID string, pid int64) (SandboxCommandStream, error)
	SignalCommand(sandboxID string, pid int64, signal godo.SandboxCommandSignal) error
	WriteCommandStdin(sandboxID string, pid int64, data []byte, eof bool) error

	StartExec(ctx context.Context, sandboxID string, req *godo.SandboxExecStartRequest) (SandboxExecStream, error)
	ListExecs(sandboxID string) (SandboxExecSessions, error)
	GetExec(sandboxID, execID string) (*SandboxExecSession, error)
	StreamExec(ctx context.Context, sandboxID, execID string) (SandboxExecStream, error)
	KillExec(sandboxID, execID string) error
	WriteExecStdin(ctx context.Context, sandboxID, execID string, data []byte, offset int64, eof bool) (int64, error)
	ResizeExec(ctx context.Context, sandboxID, execID string, rows, cols int64) error

	ListTemplates() (SandboxTemplates, error)
	GetTemplate(templateID string) (*SandboxTemplate, error)
	CreateTemplate(req *godo.SandboxTemplateCreateRequest) (*SandboxTemplate, error)
	UpdateTemplate(templateID string, req *godo.SandboxTemplateUpdateRequest) (*SandboxTemplate, error)
	DeleteTemplate(templateID string) error
	ListTemplateBuilds(templateID string) (SandboxTemplateBuilds, error)
	GetTemplateBuild(templateID, buildID string) (*SandboxTemplateBuild, error)

	ListSnapshots(sandboxID string) (SandboxSnapshots, error)
	GetSnapshot(snapshotID string) (*SandboxSnapshot, error)
	CreateSnapshot(sandboxID string, req *godo.SandboxSnapshotCreateRequest) (*SandboxSnapshot, error)
	DeleteSnapshot(snapshotID string) error

	// GetIngress returns the HTTPS preview URL of one of the sandbox's ingress ports, publishing it on the first call.
	GetIngress(sandboxID string, port int64) (*godo.SandboxIngressURL, error)

	ListWorkspaces(state godo.SandboxWorkspaceState, pageSize int) (SandboxWorkspaces, error)
	GetWorkspace(workspaceID string) (*SandboxWorkspace, error)
	CreateWorkspace(req *godo.SandboxWorkspaceCreateRequest) (*SandboxWorkspace, error)
	DeleteWorkspace(workspaceID string) error

	// UploadFile and DownloadFile move a file of up to 50 GiB through Spaces.
	// Ctrl-C cancels the transfer, and the sandbox side is canceled with it.
	UploadFile(sandboxID, path string, src sandbox.ReaderAtSeeker, isArchive bool) (*SandboxFileUpload, error)
	DownloadFile(sandboxID, path string, dst io.Writer, asArchive bool) (*sandbox.TransferResult, error)
	ListFiles(sandboxID, path string, depth int) (SandboxFileEntries, error)
	GetFileInfo(sandboxID, path string) (*SandboxFileEntry, error)
	FileExists(sandboxID, path string) (bool, error)
	MakeDirectory(sandboxID, path string) (*SandboxDirectoryCreated, error)
	MoveFile(sandboxID, source, destination string) (*SandboxFileEntry, error)
	RemoveFile(sandboxID, path string) error

	// The agent of a sandbox created with SandboxCreateRequest.Agent. Its
	// sandbox ID is also its harness-runtime session ID. None of these sends
	// an idempotency key, so a retry repeats the call.

	// StartAgentRun sends a prompt (POST agent/runs) and returns the run it started.
	StartAgentRun(sandboxID string, input *godo.HostedAgentSendInputRequest) (*godo.HostedAgentSendInputResponse, error)
	// StreamAgentEvents opens the agent's event stream (GET agent/events). The caller closes it.
	StreamAgentEvents(ctx context.Context, sandboxID string, opt *godo.SandboxAgentEventsOptions) (*godo.HostedAgentSessionStream, error)
	// ResolveAgentApproval answers a pending approval (POST agent/approvals/{id}).
	ResolveAgentApproval(sandboxID, requestID string, body *godo.HostedAgentResolveHITLRequest) error
	// CancelAgentRun stops the turn in flight (POST agent/cancel). An empty runID stops whichever turn runs.
	CancelAgentRun(sandboxID, runID string) (*godo.SandboxAgentCancelResponse, error)
}

// SandboxFileEntry wraps a godo SandboxFileEntry.
type SandboxFileEntry struct {
	*godo.SandboxFileEntry
}

// SandboxFileEntries is a slice of SandboxFileEntry.
type SandboxFileEntries []SandboxFileEntry

// SandboxFileUpload is the result of an upload.
type SandboxFileUpload struct {
	// Path is the path the file was uploaded to.
	Path string `json:"path"`
	// BytesWritten is the size of the file. The API encodes int64 as a string.
	BytesWritten int64 `json:"bytes_written,omitempty,string"`
	// TransferID identifies the transfer, for support.
	TransferID string `json:"transfer_id,omitempty"`
}

// SandboxDirectoryCreated wraps a godo SandboxDirectoryCreated.
type SandboxDirectoryCreated struct {
	*godo.SandboxDirectoryCreated
}

// SandboxWorkspace wraps a godo SandboxWorkspace.
type SandboxWorkspace struct {
	*godo.SandboxWorkspace
}

// SandboxWorkspaces is a slice of SandboxWorkspace.
type SandboxWorkspaces []SandboxWorkspace

// SandboxSnapshot wraps a godo SandboxSnapshot.
type SandboxSnapshot struct {
	*godo.SandboxSnapshot
}

// SandboxSnapshots is a slice of SandboxSnapshot.
type SandboxSnapshots []SandboxSnapshot

// SandboxTemplate wraps a godo SandboxTemplate.
type SandboxTemplate struct {
	*godo.SandboxTemplate
}

// SandboxTemplates is a slice of SandboxTemplate.
type SandboxTemplates []SandboxTemplate

// SandboxTemplateBuild wraps a godo SandboxTemplateBuild.
type SandboxTemplateBuild struct {
	*godo.SandboxTemplateBuild
}

// SandboxTemplateBuilds is a slice of SandboxTemplateBuild.
type SandboxTemplateBuilds []SandboxTemplateBuild

// SandboxCommand wraps a godo SandboxCommand.
type SandboxCommand struct {
	*godo.SandboxCommand
}

// SandboxCommands is a slice of SandboxCommand.
type SandboxCommands []SandboxCommand

// SandboxCommandStream reads the events of a running command. Next returns
// io.EOF when the stream ends. Close it when done.
type SandboxCommandStream interface {
	Next() (*godo.SandboxCommandEvent, error)
	Close() error
}

// SandboxExecStream reads the events of an exec. Next returns io.EOF when the
// stream ends. Close it when done.
type SandboxExecStream interface {
	Next() (*godo.SandboxExecEvent, error)
	Close() error
}

// SandboxExecSession wraps a godo SandboxExecSession.
type SandboxExecSession struct {
	*godo.SandboxExecSession
}

// SandboxExecSessions is a slice of SandboxExecSession.
type SandboxExecSessions []SandboxExecSession

type sandboxesService struct {
	client *godo.Client
}

var _ SandboxesService = &sandboxesService{}

// NewSandboxesService builds an instance of SandboxesService.
func NewSandboxesService(client *godo.Client) SandboxesService {
	return &sandboxesService{client: client}
}

// List returns every sandbox of the team, following the next-page token, or
// only those in state when it is set.
func (s *sandboxesService) List(state godo.SandboxState) (Sandboxes, error) {
	var out Sandboxes
	opt := &godo.SandboxListOptions{State: state}
	for {
		page, _, err := s.client.Sandboxes.List(context.TODO(), opt)
		if err != nil {
			return nil, err
		}
		for i := range page.Sandboxes {
			out = append(out, Sandbox{Sandbox: &page.Sandboxes[i]})
		}
		if page.NextPageToken == "" {
			return out, nil
		}
		opt.PageToken = page.NextPageToken
	}
}

func (s *sandboxesService) Get(sandboxID string) (*Sandbox, error) {
	sb, _, err := s.client.Sandboxes.Get(context.TODO(), sandboxID)
	if err != nil {
		return nil, err
	}
	return &Sandbox{Sandbox: sb}, nil
}

func (s *sandboxesService) Create(req *godo.SandboxCreateRequest) (*Sandbox, error) {
	sb, _, err := s.client.Sandboxes.Create(context.TODO(), req)
	if err != nil {
		return nil, err
	}
	return &Sandbox{Sandbox: sb}, nil
}

func (s *sandboxesService) Delete(sandboxID string) error {
	_, err := s.client.Sandboxes.Delete(context.TODO(), sandboxID)
	return err
}

func (s *sandboxesService) Pause(sandboxID string) (*Sandbox, error) {
	sb, _, err := s.client.Sandboxes.Pause(context.TODO(), sandboxID)
	if err != nil {
		return nil, err
	}
	return &Sandbox{Sandbox: sb}, nil
}

func (s *sandboxesService) Resume(sandboxID string) (*Sandbox, error) {
	sb, _, err := s.client.Sandboxes.Resume(context.TODO(), sandboxID)
	if err != nil {
		return nil, err
	}
	return &Sandbox{Sandbox: sb}, nil
}

func (s *sandboxesService) Rollback(sandboxID, snapshotID, idempotencyKey string) (*Sandbox, error) {
	sb, _, err := s.client.Sandboxes.Rollback(idempotentContext(idempotencyKey), sandboxID, snapshotID)
	if err != nil {
		return nil, err
	}
	return &Sandbox{Sandbox: sb}, nil
}

func (s *sandboxesService) Fork(sandboxID string, count int, idempotencyKey string) (*godo.SandboxForkResponse, error) {
	res, _, err := s.client.Sandboxes.Fork(idempotentContext(idempotencyKey), sandboxID, count)
	return res, err
}

func (s *sandboxesService) StartAgentRun(sandboxID string, input *godo.HostedAgentSendInputRequest) (*godo.HostedAgentSendInputResponse, error) {
	res, _, err := s.client.Sandboxes.StartAgentRun(context.TODO(), sandboxID, input)
	return res, err
}

func (s *sandboxesService) StreamAgentEvents(ctx context.Context, sandboxID string, opt *godo.SandboxAgentEventsOptions) (*godo.HostedAgentSessionStream, error) {
	stream, _, err := s.client.Sandboxes.StreamAgentEvents(ctx, sandboxID, opt)
	return stream, err
}

func (s *sandboxesService) ResolveAgentApproval(sandboxID, requestID string, body *godo.HostedAgentResolveHITLRequest) error {
	_, err := s.client.Sandboxes.ResolveAgentApproval(context.TODO(), sandboxID, requestID, body)
	return err
}

func (s *sandboxesService) CancelAgentRun(sandboxID, runID string) (*godo.SandboxAgentCancelResponse, error) {
	res, _, err := s.client.Sandboxes.CancelAgentRun(context.TODO(), sandboxID, &godo.SandboxAgentCancelRequest{RunID: runID})
	return res, err
}

func (s *sandboxesService) ListCommands(sandboxID string) (SandboxCommands, error) {
	list, _, err := s.client.Sandboxes.ListCommands(context.TODO(), sandboxID)
	if err != nil {
		return nil, err
	}
	out := make(SandboxCommands, len(list))
	for i := range list {
		out[i] = SandboxCommand{SandboxCommand: &list[i]}
	}
	return out, nil
}

func (s *sandboxesService) StartCommand(sandboxID string, req *godo.SandboxCommandStartRequest) (int64, error) {
	pid, _, err := s.client.Sandboxes.StartCommand(context.TODO(), sandboxID, req)
	return pid, err
}

func (s *sandboxesService) StartCommandWait(ctx context.Context, sandboxID string, req *godo.SandboxCommandStartRequest) (*godo.SandboxCommandResult, error) {
	res, _, err := s.client.Sandboxes.StartCommandWait(ctx, sandboxID, req)
	return res, err
}

func (s *sandboxesService) StreamCommand(ctx context.Context, sandboxID string, pid int64) (SandboxCommandStream, error) {
	stream, _, err := s.client.Sandboxes.StreamCommand(ctx, sandboxID, pid)
	if err != nil {
		return nil, err
	}
	return stream, nil
}

func (s *sandboxesService) SignalCommand(sandboxID string, pid int64, signal godo.SandboxCommandSignal) error {
	_, err := s.client.Sandboxes.SignalCommand(context.TODO(), sandboxID, pid, signal)
	return err
}

func (s *sandboxesService) WriteCommandStdin(sandboxID string, pid int64, data []byte, eof bool) error {
	_, err := s.client.Sandboxes.WriteCommandStdin(context.TODO(), sandboxID, pid,
		&godo.SandboxCommandStdinRequest{Data: data, EOF: eof})
	return err
}

func (s *sandboxesService) StartExec(ctx context.Context, sandboxID string, req *godo.SandboxExecStartRequest) (SandboxExecStream, error) {
	stream, _, err := s.client.Sandboxes.StartExec(ctx, sandboxID, req)
	if err != nil {
		return nil, err
	}
	return stream, nil
}

func (s *sandboxesService) ListExecs(sandboxID string) (SandboxExecSessions, error) {
	out, _, err := s.client.Sandboxes.ListExecs(context.TODO(), sandboxID)
	if err != nil {
		return nil, err
	}
	var list SandboxExecSessions
	if out != nil {
		for i := range out.Execs {
			list = append(list, SandboxExecSession{SandboxExecSession: &out.Execs[i]})
		}
	}
	return list, nil
}

func (s *sandboxesService) GetExec(sandboxID, execID string) (*SandboxExecSession, error) {
	got, _, err := s.client.Sandboxes.GetExec(context.TODO(), sandboxID, execID)
	if err != nil {
		return nil, err
	}
	return &SandboxExecSession{SandboxExecSession: got}, nil
}

func (s *sandboxesService) StreamExec(ctx context.Context, sandboxID, execID string) (SandboxExecStream, error) {
	stream, _, err := s.client.Sandboxes.StreamExec(ctx, sandboxID, execID)
	if err != nil {
		return nil, err
	}
	return stream, nil
}

func (s *sandboxesService) KillExec(sandboxID, execID string) error {
	_, err := s.client.Sandboxes.KillExec(context.TODO(), sandboxID, execID)
	return err
}

func (s *sandboxesService) WriteExecStdin(ctx context.Context, sandboxID, execID string, data []byte, offset int64, eof bool) (int64, error) {
	n, _, err := s.client.Sandboxes.WriteExecStdin(ctx, sandboxID, execID,
		&godo.SandboxExecStdinRequest{Data: data, Offset: offset, EOF: eof})
	return n, err
}

func (s *sandboxesService) ResizeExec(ctx context.Context, sandboxID, execID string, rows, cols int64) error {
	_, err := s.client.Sandboxes.ResizeExec(ctx, sandboxID, execID, rows, cols)
	return err
}

// ListTemplates returns every custom template of the team, following the
// next-page token.
func (s *sandboxesService) ListTemplates() (SandboxTemplates, error) {
	var out SandboxTemplates
	opt := &godo.SandboxTemplateListOptions{}
	for {
		page, _, err := s.client.Sandboxes.ListTemplates(context.TODO(), opt)
		if err != nil {
			return nil, err
		}
		for i := range page.Templates {
			out = append(out, SandboxTemplate{SandboxTemplate: &page.Templates[i]})
		}
		if page.NextPageToken == "" {
			return out, nil
		}
		opt.PageToken = page.NextPageToken
	}
}

func (s *sandboxesService) GetTemplate(templateID string) (*SandboxTemplate, error) {
	t, _, err := s.client.Sandboxes.GetTemplate(context.TODO(), templateID)
	if err != nil {
		return nil, err
	}
	return &SandboxTemplate{SandboxTemplate: t}, nil
}

func (s *sandboxesService) CreateTemplate(req *godo.SandboxTemplateCreateRequest) (*SandboxTemplate, error) {
	t, _, err := s.client.Sandboxes.CreateTemplate(context.TODO(), req)
	if err != nil {
		return nil, err
	}
	return &SandboxTemplate{SandboxTemplate: t}, nil
}

func (s *sandboxesService) UpdateTemplate(templateID string, req *godo.SandboxTemplateUpdateRequest) (*SandboxTemplate, error) {
	t, _, err := s.client.Sandboxes.UpdateTemplate(context.TODO(), templateID, req)
	if err != nil {
		return nil, err
	}
	return &SandboxTemplate{SandboxTemplate: t}, nil
}

func (s *sandboxesService) DeleteTemplate(templateID string) error {
	_, err := s.client.Sandboxes.DeleteTemplate(context.TODO(), templateID)
	return err
}

// ListTemplateBuilds returns every build of a template, following the
// next-page token.
func (s *sandboxesService) ListTemplateBuilds(templateID string) (SandboxTemplateBuilds, error) {
	var out SandboxTemplateBuilds
	opt := &godo.SandboxTemplateListOptions{}
	for {
		page, _, err := s.client.Sandboxes.ListTemplateBuilds(context.TODO(), templateID, opt)
		if err != nil {
			return nil, err
		}
		for i := range page.Builds {
			out = append(out, SandboxTemplateBuild{SandboxTemplateBuild: &page.Builds[i]})
		}
		if page.NextPageToken == "" {
			return out, nil
		}
		opt.PageToken = page.NextPageToken
	}
}

func (s *sandboxesService) GetTemplateBuild(templateID, buildID string) (*SandboxTemplateBuild, error) {
	b, _, err := s.client.Sandboxes.GetTemplateBuild(context.TODO(), templateID, buildID)
	if err != nil {
		return nil, err
	}
	return &SandboxTemplateBuild{SandboxTemplateBuild: b}, nil
}

// ListSnapshots returns every snapshot of the team, newest first, or only the
// snapshots of sandboxID when it is not empty. It follows the next-page token.
func (s *sandboxesService) ListSnapshots(sandboxID string) (SandboxSnapshots, error) {
	var out SandboxSnapshots
	opt := &godo.SandboxSnapshotListOptions{SandboxID: sandboxID}
	for {
		page, _, err := s.client.Sandboxes.ListSnapshots(context.TODO(), opt)
		if err != nil {
			return nil, err
		}
		for i := range page.Snapshots {
			out = append(out, SandboxSnapshot{SandboxSnapshot: &page.Snapshots[i]})
		}
		if page.NextPageToken == "" {
			return out, nil
		}
		opt.PageToken = page.NextPageToken
	}
}

func (s *sandboxesService) GetSnapshot(snapshotID string) (*SandboxSnapshot, error) {
	snap, _, err := s.client.Sandboxes.GetSnapshot(context.TODO(), snapshotID)
	if err != nil {
		return nil, err
	}
	return &SandboxSnapshot{SandboxSnapshot: snap}, nil
}

func (s *sandboxesService) CreateSnapshot(sandboxID string, req *godo.SandboxSnapshotCreateRequest) (*SandboxSnapshot, error) {
	snap, _, err := s.client.Sandboxes.CreateSnapshot(context.TODO(), sandboxID, req)
	if err != nil {
		return nil, err
	}
	return &SandboxSnapshot{SandboxSnapshot: snap}, nil
}

func (s *sandboxesService) DeleteSnapshot(snapshotID string) error {
	_, err := s.client.Sandboxes.DeleteSnapshot(context.TODO(), snapshotID)
	return err
}

// ListWorkspaces returns every workspace of the team, or only those in state
// when it is not empty. pageSize is the size of each request when positive.
// It follows the next-page token.
func (s *sandboxesService) ListWorkspaces(state godo.SandboxWorkspaceState, pageSize int) (SandboxWorkspaces, error) {
	var out SandboxWorkspaces
	opt := &godo.SandboxWorkspaceListOptions{State: state, PageSize: pageSize}
	for {
		page, _, err := s.client.Sandboxes.ListWorkspaces(context.TODO(), opt)
		if err != nil {
			return nil, err
		}
		for i := range page.Workspaces {
			out = append(out, SandboxWorkspace{SandboxWorkspace: &page.Workspaces[i]})
		}
		if page.NextPageToken == "" {
			return out, nil
		}
		opt.PageToken = page.NextPageToken
	}
}

func (s *sandboxesService) GetIngress(sandboxID string, port int64) (*godo.SandboxIngressURL, error) {
	u, _, err := s.client.Sandboxes.GetIngress(context.TODO(), sandboxID, port)
	return u, err
}

func (s *sandboxesService) GetWorkspace(workspaceID string) (*SandboxWorkspace, error) {
	ws, _, err := s.client.Sandboxes.GetWorkspace(context.TODO(), workspaceID)
	if err != nil {
		return nil, err
	}
	return &SandboxWorkspace{SandboxWorkspace: ws}, nil
}

func (s *sandboxesService) CreateWorkspace(req *godo.SandboxWorkspaceCreateRequest) (*SandboxWorkspace, error) {
	ws, _, err := s.client.Sandboxes.CreateWorkspace(context.TODO(), req)
	if err != nil {
		return nil, err
	}
	return &SandboxWorkspace{SandboxWorkspace: ws}, nil
}

func (s *sandboxesService) DeleteWorkspace(workspaceID string) error {
	_, err := s.client.Sandboxes.DeleteWorkspace(context.TODO(), workspaceID)
	return err
}

// transferContext ends when the user presses Ctrl-C, so a transfer in
// progress is canceled, and its sandbox-side transfer with it, instead of
// the process dying with the transfer still running.
func transferContext() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt)
}

func (s *sandboxesService) files(sandboxID string) *sandbox.Files {
	return (&sandbox.Client{API: s.client}).Files(sandboxID)
}

func (s *sandboxesService) UploadFile(sandboxID, path string, src sandbox.ReaderAtSeeker, isArchive bool) (*SandboxFileUpload, error) {
	ctx, stop := transferContext()
	defer stop()
	res, err := s.files(sandboxID).Upload(ctx, path, src, &sandbox.UploadOptions{IsArchive: isArchive})
	if err != nil {
		return nil, err
	}
	return &SandboxFileUpload{Path: path, BytesWritten: res.BytesWritten, TransferID: res.TransferID}, nil
}

// DownloadFile streams a download into dst. godo checks its SHA-256 and size.
func (s *sandboxesService) DownloadFile(sandboxID, path string, dst io.Writer, asArchive bool) (*sandbox.TransferResult, error) {
	ctx, stop := transferContext()
	defer stop()
	return s.files(sandboxID).Download(ctx, path, dst, &sandbox.DownloadOptions{AsArchive: asArchive})
}

func (s *sandboxesService) ListFiles(sandboxID, path string, depth int) (SandboxFileEntries, error) {
	list, _, err := s.client.Sandboxes.ListFiles(context.TODO(), sandboxID, path, depth)
	if err != nil {
		return nil, err
	}
	out := make(SandboxFileEntries, len(list))
	for i := range list {
		out[i] = SandboxFileEntry{SandboxFileEntry: &list[i]}
	}
	return out, nil
}

func (s *sandboxesService) GetFileInfo(sandboxID, path string) (*SandboxFileEntry, error) {
	e, _, err := s.client.Sandboxes.GetFileInfo(context.TODO(), sandboxID, path)
	if err != nil {
		return nil, err
	}
	return &SandboxFileEntry{SandboxFileEntry: e}, nil
}

func (s *sandboxesService) FileExists(sandboxID, path string) (bool, error) {
	ok, _, err := s.client.Sandboxes.FileExists(context.TODO(), sandboxID, path)
	return ok, err
}

func (s *sandboxesService) MakeDirectory(sandboxID, path string) (*SandboxDirectoryCreated, error) {
	d, _, err := s.client.Sandboxes.MakeDirectory(context.TODO(), sandboxID, path)
	if err != nil {
		return nil, err
	}
	return &SandboxDirectoryCreated{SandboxDirectoryCreated: d}, nil
}

func (s *sandboxesService) MoveFile(sandboxID, source, destination string) (*SandboxFileEntry, error) {
	e, _, err := s.client.Sandboxes.MoveFile(context.TODO(), sandboxID, source, destination)
	if err != nil {
		return nil, err
	}
	return &SandboxFileEntry{SandboxFileEntry: e}, nil
}

func (s *sandboxesService) RemoveFile(sandboxID, path string) error {
	_, err := s.client.Sandboxes.RemoveFile(context.TODO(), sandboxID, path)
	return err
}

// idempotentContext returns a context that sends key as the Idempotency-Key
// header on a fork or rollback. An empty key sends none.
func idempotentContext(key string) context.Context {
	if key == "" {
		return context.TODO()
	}
	return godo.WithIdempotencyKey(context.TODO(), key)
}

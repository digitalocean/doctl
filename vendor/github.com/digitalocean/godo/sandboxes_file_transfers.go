package godo

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
)

// The methods in this file are the staged file transfer API of a sandbox. A
// transfer moves a file or tar archive of up to 50 GiB between the caller and
// the sandbox through DigitalOcean Spaces, so no file bytes pass through the
// API:
//
//   - Upload: StartFileUpload, send each part to its presigned URL with an HTTP
//     PUT, CommitFileUpload, then poll GetFileUpload until the status is
//     SandboxFileTransferCompleted or SandboxFileTransferFailed.
//   - Download: StartFileDownload, poll GetFileDownload until the status is
//     SandboxFileTransferCompleted, then fetch DownloadURL with an HTTP GET.
//
// These are the route-level calls. The presigned URLs are not DigitalOcean API
// endpoints and must be requested without the API token.

// SandboxFileTransferStatus is the state of an upload or download.
type SandboxFileTransferStatus string

const (
	// SandboxFileTransferPending is a transfer that was created and has not
	// started moving bytes.
	SandboxFileTransferPending SandboxFileTransferStatus = "pending"
	// SandboxFileTransferInProgress is a transfer that is being copied.
	SandboxFileTransferInProgress SandboxFileTransferStatus = "in_progress"
	// SandboxFileTransferCompleted is a transfer that finished.
	SandboxFileTransferCompleted SandboxFileTransferStatus = "completed"
	// SandboxFileTransferFailed is a transfer that ended with an error. See
	// ErrorMessage.
	SandboxFileTransferFailed SandboxFileTransferStatus = "failed"
	// SandboxFileTransferAborted is a transfer that was canceled.
	SandboxFileTransferAborted SandboxFileTransferStatus = "aborted"
)

// Done reports whether the status is final: completed, failed or aborted.
func (s SandboxFileTransferStatus) Done() bool {
	switch s {
	case SandboxFileTransferCompleted, SandboxFileTransferFailed, SandboxFileTransferAborted:
		return true
	}
	return false
}

// SandboxFileUploadStartRequest is the request of StartFileUpload.
type SandboxFileUploadStartRequest struct {
	// Path is where to write the file or, when IsArchive is set, the directory
	// to extract the archive into. It is required.
	Path string `json:"path"`
	// IsArchive means the uploaded bytes are a tar archive to extract at Path.
	IsArchive bool `json:"is_archive,omitempty"`
	// SizeBytes is the size of the file in bytes. When it is set, the sandbox
	// checks it on commit, and PartURLs in the result is filled for files of up
	// to 1000 parts.
	SizeBytes int64 `json:"size_bytes,omitempty"`
	// SHA256 is the lowercase hex SHA-256 of the file. When it is set, the
	// sandbox checks it on commit.
	SHA256 string `json:"sha256,omitempty"`
}

// SandboxFilePartURL is a presigned URL for one part of an upload.
type SandboxFilePartURL struct {
	// PartNumber is the 1-based number of the part.
	PartNumber int32 `json:"part_number"`
	// UploadURL accepts an HTTP PUT of the part's bytes. Send it without the
	// API token.
	UploadURL string `json:"upload_url"`
}

// SandboxFileUploadStarted is the result of StartFileUpload.
type SandboxFileUploadStarted struct {
	// TransferID identifies the upload in the later calls.
	TransferID string `json:"transfer_id"`
	// Status is SandboxFileTransferPending at creation.
	Status SandboxFileTransferStatus `json:"status"`
	// PartSize is the size to send every part with, except the last, which may
	// be smaller.
	PartSize int64 `json:"part_size,omitempty,string"`
	// PartURLs are the presigned URLs of the parts, when the file needs at most
	// 1000 parts. It is empty otherwise: call CreateFileUploadPartURLs.
	PartURLs []SandboxFilePartURL `json:"part_urls,omitempty"`
	// ExpiresAt is when the URLs in PartURLs expire.
	ExpiresAt *Timestamp `json:"expires_at,omitempty"`
}

// SandboxFilePartURLs is the result of CreateFileUploadPartURLs.
type SandboxFilePartURLs struct {
	// TransferID identifies the upload.
	TransferID string `json:"transfer_id"`
	// PartURLs has one URL for each requested part.
	PartURLs []SandboxFilePartURL `json:"part_urls"`
	// ExpiresAt is when every URL in PartURLs expires.
	ExpiresAt *Timestamp `json:"expires_at,omitempty"`
}

// SandboxFileUploadCommitted is the result of CommitFileUpload.
type SandboxFileUploadCommitted struct {
	// TransferID identifies the upload.
	TransferID string `json:"transfer_id"`
	// Status is SandboxFileTransferInProgress while the file is copied into the
	// sandbox. Poll GetFileUpload for the outcome.
	Status SandboxFileTransferStatus `json:"status"`
	// SizeBytes is the size of the joined file in bytes.
	SizeBytes int64 `json:"size_bytes,omitempty,string"`
}

// SandboxFileUploadStatus is the result of GetFileUpload.
type SandboxFileUploadStatus struct {
	// TransferID identifies the upload.
	TransferID string `json:"transfer_id"`
	// Status is the state of the upload.
	Status SandboxFileTransferStatus `json:"status"`
	// BytesWritten is the size of the file in bytes, once known.
	BytesWritten int64 `json:"bytes_written,omitempty,string"`
	// SHA256 is the lowercase hex SHA-256 of the file, once known.
	SHA256 string `json:"sha256,omitempty"`
	// ErrorMessage says why a failed or canceled upload ended.
	ErrorMessage string `json:"error_message,omitempty"`
}

// SandboxFileDownloadStartRequest is the request of StartFileDownload.
type SandboxFileDownloadStartRequest struct {
	// Path is the file or directory to download. It is required.
	Path string `json:"path"`
	// AsArchive downloads Path as a tar archive. It is required to download a
	// directory.
	AsArchive bool `json:"as_archive,omitempty"`
}

// SandboxFileDownloadStarted is the result of StartFileDownload.
type SandboxFileDownloadStarted struct {
	// TransferID identifies the download in the later calls.
	TransferID string `json:"transfer_id"`
	// Status is SandboxFileTransferPending at creation.
	Status SandboxFileTransferStatus `json:"status"`
}

// SandboxFileDownloadStatus is the result of GetFileDownload.
type SandboxFileDownloadStatus struct {
	// TransferID identifies the download.
	TransferID string `json:"transfer_id"`
	// Status is the state of the download.
	Status SandboxFileTransferStatus `json:"status"`
	// BytesWritten is the size of the exported file or archive in bytes, once
	// known.
	BytesWritten int64 `json:"bytes_written,omitempty,string"`
	// SHA256 is the lowercase hex SHA-256 of the exported payload, once known.
	SHA256 string `json:"sha256,omitempty"`
	// DownloadURL is set on a completed download only. It accepts an HTTP GET
	// of the bytes. Fetch it without the API token.
	DownloadURL string `json:"download_url,omitempty"`
	// ExpiresAt is when DownloadURL expires.
	ExpiresAt *Timestamp `json:"expires_at,omitempty"`
	// ErrorMessage says why a failed or canceled download ended.
	ErrorMessage string `json:"error_message,omitempty"`
}

// SandboxFileTransferCancel is the result of CancelFileUpload and
// CancelFileDownload.
type SandboxFileTransferCancel struct {
	// TransferID identifies the transfer.
	TransferID string `json:"transfer_id"`
	// Aborted is false when the transfer had already finished.
	Aborted bool `json:"aborted"`
	// Status is the state of the transfer after the call.
	Status SandboxFileTransferStatus `json:"status"`
}

type sandboxFileTransferCancelRequest struct {
	Reason string `json:"reason,omitempty"`
}

type sandboxFilePartURLsRequest struct {
	PartNumbers []int32 `json:"part_numbers"`
}

type sandboxFileUploadCommitRequest struct {
	SHA256 string `json:"sha256,omitempty"`
}

func sandboxTransferPath(sandboxID, direction, transferID, action string) string {
	p := direction
	if transferID != "" {
		p += "/" + url.PathEscape(transferID)
	}
	if action != "" {
		p += "/" + action
	}
	return sandboxFilesPath(sandboxID, p, nil)
}

func checkSandboxTransfer(sandboxID, transferID string) error {
	if sandboxID == "" {
		return errors.New("sandboxes: sandbox id is required")
	}
	if transferID == "" {
		return errors.New("sandboxes: transfer id is required")
	}
	return nil
}

// transferCall sends a transfer request and decodes the JSON answer into out.
// With retry set it retries a 503 (too many concurrent transfers), which the
// sandbox answers before it does any work, so repeating the call is safe.
func (s *SandboxesServiceOp) transferCall(ctx context.Context, method, path string, in, out interface{}, retry bool) (*Response, error) {
	do := func() (*Response, error) {
		req, err := s.client.NewRequest(ctx, method, path, in)
		if err != nil {
			return nil, err
		}
		return s.client.Do(ctx, req, out)
	}
	if !retry {
		return do()
	}
	return s.transferWithRetry(ctx, do)
}

// StartFileUpload starts a staged upload of a file, or of a tar archive when
// IsArchive is set, up to 50 GiB. Missing parent directories are created when
// the upload is committed. A 503 (too many concurrent transfers) is retried up
// to 3 times unless the client was built with RetryConfig; a 429 is returned.
func (s *SandboxesServiceOp) StartFileUpload(ctx context.Context, sandboxID string, upload *SandboxFileUploadStartRequest) (*SandboxFileUploadStarted, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if upload == nil || upload.Path == "" {
		return nil, nil, errors.New("sandboxes: path is required")
	}
	if upload.SizeBytes < 0 {
		return nil, nil, errors.New("sandboxes: size must not be negative")
	}
	out := new(SandboxFileUploadStarted)
	resp, err := s.transferCall(ctx, http.MethodPost, sandboxFilesPath(sandboxID, "upload", nil), upload, out, true)
	if err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

// CreateFileUploadPartURLs returns presigned URLs for the given parts of an
// upload. Use it for files that need more than 1000 parts, and to refresh URLs
// that expired. Part numbers start at 1.
func (s *SandboxesServiceOp) CreateFileUploadPartURLs(ctx context.Context, sandboxID, transferID string, partNumbers []int32) (*SandboxFilePartURLs, *Response, error) {
	if err := checkSandboxTransfer(sandboxID, transferID); err != nil {
		return nil, nil, err
	}
	if len(partNumbers) == 0 {
		return nil, nil, errors.New("sandboxes: at least one part number is required")
	}
	for _, n := range partNumbers {
		if n < 1 {
			return nil, nil, fmt.Errorf("sandboxes: part numbers start at 1, got %d", n)
		}
	}
	out := new(SandboxFilePartURLs)
	resp, err := s.transferCall(ctx, http.MethodPost, sandboxTransferPath(sandboxID, "upload", transferID, "part-upload-urls"),
		&sandboxFilePartURLsRequest{PartNumbers: partNumbers}, out, true)
	if err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

// CommitFileUpload joins the uploaded parts and starts copying the file into
// the sandbox. The call returns when the copy has started: poll GetFileUpload
// until the status is final. sha256, the lowercase hex SHA-256 of the file, is
// optional; when set, the sandbox checks it.
func (s *SandboxesServiceOp) CommitFileUpload(ctx context.Context, sandboxID, transferID, sha256 string) (*SandboxFileUploadCommitted, *Response, error) {
	if err := checkSandboxTransfer(sandboxID, transferID); err != nil {
		return nil, nil, err
	}
	out := new(SandboxFileUploadCommitted)
	resp, err := s.transferCall(ctx, http.MethodPost, sandboxTransferPath(sandboxID, "upload", transferID, "commit"),
		&sandboxFileUploadCommitRequest{SHA256: sha256}, out, true)
	if err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

// GetFileUpload retrieves the state of an upload.
func (s *SandboxesServiceOp) GetFileUpload(ctx context.Context, sandboxID, transferID string) (*SandboxFileUploadStatus, *Response, error) {
	if err := checkSandboxTransfer(sandboxID, transferID); err != nil {
		return nil, nil, err
	}
	out := new(SandboxFileUploadStatus)
	resp, err := s.transferCall(ctx, http.MethodGet, sandboxTransferPath(sandboxID, "upload", transferID, ""), nil, out, false)
	if err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

// CancelFileUpload cancels an upload and discards the parts sent so far. An
// upload that already finished is not changed: Aborted is false. reason is
// optional.
func (s *SandboxesServiceOp) CancelFileUpload(ctx context.Context, sandboxID, transferID, reason string) (*SandboxFileTransferCancel, *Response, error) {
	if err := checkSandboxTransfer(sandboxID, transferID); err != nil {
		return nil, nil, err
	}
	out := new(SandboxFileTransferCancel)
	resp, err := s.transferCall(ctx, http.MethodPost, sandboxTransferPath(sandboxID, "upload", transferID, "cancel"),
		&sandboxFileTransferCancelRequest{Reason: reason}, out, false)
	if err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

// StartFileDownload starts a staged download of a file, or of a directory as a
// tar archive when AsArchive is set, up to 50 GiB. A paused sandbox is woken.
// The call returns when the export has started: poll GetFileDownload until the
// status is final. A 503 (too many concurrent transfers) is retried up to 3
// times unless the client was built with RetryConfig.
func (s *SandboxesServiceOp) StartFileDownload(ctx context.Context, sandboxID string, download *SandboxFileDownloadStartRequest) (*SandboxFileDownloadStarted, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if download == nil || download.Path == "" {
		return nil, nil, errors.New("sandboxes: path is required")
	}
	out := new(SandboxFileDownloadStarted)
	resp, err := s.transferCall(ctx, http.MethodPost, sandboxFilesPath(sandboxID, "download", nil), download, out, true)
	if err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

// GetFileDownload retrieves the state of a download. A completed download has
// a DownloadURL to fetch with an HTTP GET.
func (s *SandboxesServiceOp) GetFileDownload(ctx context.Context, sandboxID, transferID string) (*SandboxFileDownloadStatus, *Response, error) {
	if err := checkSandboxTransfer(sandboxID, transferID); err != nil {
		return nil, nil, err
	}
	out := new(SandboxFileDownloadStatus)
	resp, err := s.transferCall(ctx, http.MethodGet, sandboxTransferPath(sandboxID, "download", transferID, ""), nil, out, false)
	if err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

// CancelFileDownload cancels a download. A download that already finished is
// not changed: Aborted is false. reason is optional.
func (s *SandboxesServiceOp) CancelFileDownload(ctx context.Context, sandboxID, transferID, reason string) (*SandboxFileTransferCancel, *Response, error) {
	if err := checkSandboxTransfer(sandboxID, transferID); err != nil {
		return nil, nil, err
	}
	out := new(SandboxFileTransferCancel)
	resp, err := s.transferCall(ctx, http.MethodPost, sandboxTransferPath(sandboxID, "download", transferID, "cancel"),
		&sandboxFileTransferCancelRequest{Reason: reason}, out, false)
	if err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

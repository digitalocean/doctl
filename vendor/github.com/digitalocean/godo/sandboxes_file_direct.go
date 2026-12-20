package godo

import (
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// SandboxFileWriteRequest is the input for WriteFile.
type SandboxFileWriteRequest struct {
	// Path is where to write the file or, when IsArchive is set, the directory
	// to extract the archive into. It is required.
	Path string
	// IsArchive indicates Body is a tar archive to extract at Path.
	IsArchive bool
	// ContentSHA256 is an optional hex SHA-256 digest of Body.
	ContentSHA256 string
	// Body is the raw file or tar bytes to upload. Required.
	Body io.Reader
}

// SandboxFileWriteResponse is returned by WriteFile.
type SandboxFileWriteResponse struct {
	Path         string `json:"path"`
	BytesWritten int64  `json:"bytes_written,string"`
}

// SandboxFileReadRequest is the input for ReadFile.
type SandboxFileReadRequest struct {
	// Path is the file to read or, when AsArchive is set, the path to archive.
	// It is required.
	Path string
	// AsArchive downloads Path as a tar archive.
	AsArchive bool
}

// SandboxFileRead is the streaming result of ReadFile.
type SandboxFileRead struct {
	// Body strips the trailing integrity footer and verifies SHA-256 of the
	// payload: read it to EOF and then Close it. A missing, invalid, or
	// mismatched footer is an error.
	Body io.ReadCloser
	// IsArchive is true when the payload is a tar stream.
	IsArchive bool
	// SizeBytes is the payload size hint (0 when unknown), excluding the
	// integrity footer.
	SizeBytes int64
}

// WriteFile streams a file or tar archive directly into a sandbox. It is the
// raw small-file route; StartFileUpload is the staged large-file route.
func (s *SandboxesServiceOp) WriteFile(ctx context.Context, sandboxID string, input *SandboxFileWriteRequest) (*SandboxFileWriteResponse, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if input == nil || input.Path == "" {
		return nil, nil, errors.New("sandboxes: path is required")
	}
	if input.Body == nil {
		return nil, nil, errors.New("sandboxes: body is required")
	}

	path := sandboxFilesPath(sandboxID, "write", nil)
	u, err := s.client.BaseURL.Parse(path)
	if err != nil {
		return nil, nil, err
	}
	q := url.Values{}
	q.Set("path", input.Path)
	if input.IsArchive {
		q.Set("is_archive", "true")
	}
	u.RawQuery = q.Encode()

	body := input.Body
	if source, ok := body.(interface {
		io.ReaderAt
		io.Seeker
	}); ok {
		// retryablehttp rewinds a bare ReadSeeker, such as *os.File, to offset
		// zero on every attempt. A section keeps the caller's current position
		// while remaining replayable and streaming through net/http.
		start, seekErr := source.Seek(0, io.SeekCurrent)
		if seekErr != nil {
			return nil, nil, seekErr
		}
		end, endErr := source.Seek(0, io.SeekEnd)
		_, restoreErr := source.Seek(start, io.SeekStart)
		if endErr != nil {
			return nil, nil, endErr
		}
		if restoreErr != nil {
			return nil, nil, restoreErr
		}
		if end < start {
			return nil, nil, errors.New("sandboxes: body position is past the end")
		}
		body = io.NewSectionReader(source, start, end-start)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), body)
	if err != nil {
		return nil, nil, err
	}
	knownLength := false
	if sized, ok := body.(interface{ Len() int }); ok {
		// Len, unlike Size on a bytes or strings reader, is the remaining body.
		req.ContentLength = int64(sized.Len())
		knownLength = true
	}
	if section, ok := body.(*io.SectionReader); ok {
		at, seekErr := section.Seek(0, io.SeekCurrent)
		if seekErr != nil {
			return nil, nil, seekErr
		}
		req.ContentLength = section.Size() - at
		knownLength = true
	}
	if knownLength && req.ContentLength == 0 {
		req.Body = http.NoBody
		req.GetBody = func() (io.ReadCloser, error) { return http.NoBody, nil }
	}
	for k, v := range s.client.headers {
		req.Header.Add(k, v)
	}
	req.Header.Set("Content-Type", hostedAgentWorkspaceMediaType)
	req.Header.Set("Accept", mediaType)
	req.Header.Set("User-Agent", s.client.UserAgent)
	if input.ContentSHA256 != "" {
		req.Header.Set(workspaceContentSHA256Header, input.ContentSHA256)
	}

	out := new(SandboxFileWriteResponse)
	resp, err := s.client.Do(ctx, req, out)
	if err != nil {
		return nil, resp, err
	}
	return out, resp, nil
}

// ReadFile streams a file or tar archive directly out of a sandbox. Callers
// MUST read the returned Body to EOF and then Close it so its trailing
// integrity footer is verified. A 413 means the payload requires the staged
// StartFileDownload route.
func (s *SandboxesServiceOp) ReadFile(ctx context.Context, sandboxID string, input *SandboxFileReadRequest) (*SandboxFileRead, *Response, error) {
	if sandboxID == "" {
		return nil, nil, errors.New("sandboxes: sandbox id is required")
	}
	if input == nil || input.Path == "" {
		return nil, nil, errors.New("sandboxes: path is required")
	}
	q := url.Values{}
	q.Set("path", input.Path)
	if input.AsArchive {
		q.Set("as_archive", "true")
	}
	req, err := s.client.NewRequest(ctx, http.MethodGet, sandboxFilesPath(sandboxID, "read", q), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Accept", hostedAgentWorkspaceMediaType)
	resp, err := s.client.DoStream(ctx, req)
	if err != nil {
		return nil, resp, err
	}

	out := &SandboxFileRead{Body: &workspaceDownloadBody{body: resp.Body, hasher: sha256.New()}}
	if archive, perr := strconv.ParseBool(strings.TrimSpace(resp.Header.Get(workspaceIsArchiveHeader))); perr == nil {
		out.IsArchive = archive
	}
	if hint := strings.TrimSpace(resp.Header.Get(workspaceSizeBytesHeader)); hint != "" {
		if n, perr := strconv.ParseInt(hint, 10, 64); perr == nil {
			out.SizeBytes = n
		}
	}
	return out, resp, nil
}

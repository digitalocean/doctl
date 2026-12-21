package sandbox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/digitalocean/godo"
)

// This file is Files.Upload and Files.Download. Uploads of at most 50 MiB and
// downloads that fit the sandbox API use the direct routes. Larger transfers
// are staged through DigitalOcean Spaces with presigned URLs, so a file of up
// to 50 GiB is streamed, never held in memory, and the API token is never sent
// to Spaces (the storage requests use their own http.Client and no credentials).
//
// Retries live in two places that do not overlap. The route-level calls of
// godo.SandboxesService already retry a 503 on the calls that create work;
// this file adds the 429 retry on those, and both on the status polls.

const (
	// DefaultConcurrency is how many parts Upload sends at once.
	DefaultConcurrency = 4

	maxParts        = 10_000
	partRetries     = 3
	pollFirst       = time.Second
	pollMax         = 5 * time.Second
	pollFactor      = 1.5
	chunkSize       = 1 << 20
	urlExpiryMargin = 30 * time.Second
	maxURLRefreshes = 3
	maxRetryAfter   = 30 * time.Second
	partTimeout     = 10 * time.Minute
	idleTimeout     = 2 * time.Minute
	cancelTimeout   = 30 * time.Second
)

// partURLBatch is the most part URLs one CreateFileUploadPartURLs call asks
// for, and so the most parts one window sends. Tests lower it.
var partURLBatch = 1000

// directFileLimit is the size at and below which Upload writes in one request.
// Unknown-size sources do not implement ReaderAtSeeker, so every accepted
// source has a known remaining size. Tests lower the limit to exercise both
// transports without allocating 50 MiB.
var directFileLimit int64 = 50 * 1024 * 1024

// retryDelays are the waits before each retry of a 429 or 503, and of a part.
var retryDelays = []time.Duration{500 * time.Millisecond, time.Second, 2 * time.Second}

// sleep waits d or until ctx ends. Tests replace it with a recorder.
var sleep = func(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// now is the clock the part URL expiry reads.
var now = time.Now

// retryableStorage are the statuses from Spaces worth sending the same request again.
var retryableStorage = map[int]bool{408: true, 429: true, 500: true, 502: true, 503: true, 504: true}

// ReaderAtSeeker is what Upload reads: a file or buffer of known size that
// several parts can read at once. *os.File, *bytes.Reader and *strings.Reader
// implement it. Upload reads from the current position to the end and leaves
// the source open.
type ReaderAtSeeker interface {
	io.ReaderAt
	io.Seeker
}

// TransferResult is the outcome of Upload and Download.
type TransferResult struct {
	// TransferID is the staged transfer's ID. Quote it to support. It is empty
	// when the direct transport was used.
	TransferID string
	// BytesWritten is the size of the file: copied into the sandbox, or
	// written to the destination.
	BytesWritten int64
	// SHA256 is the lowercase hex SHA-256 of those bytes.
	SHA256 string
}

// UploadOptions are the options for Upload. Every field is optional.
type UploadOptions struct {
	// IsArchive means the source is a tar archive to extract at the path. It is
	// passed through, not built here.
	IsArchive bool
	// Concurrency is how many parts are sent at once. 0 means
	// DefaultConcurrency. Each one holds a part in memory while it is sent.
	Concurrency int
	// OnProgress is called as OnProgress(sentBytes, totalBytes) each time a
	// part is stored. It is called from one goroutine at a time.
	OnProgress func(done, total int64)
}

// DownloadOptions are the options for Download. Every field is optional.
type DownloadOptions struct {
	// AsArchive downloads the path as a tar archive, which a directory
	// requires. The archive is written as is, not unpacked. Archives always
	// use the staged Spaces workflow because their final size is unknown.
	AsArchive bool
	// OnProgress is called as OnProgress(receivedBytes, totalBytes) as the
	// bytes arrive.
	OnProgress func(done, total int64)
}

// TransferError is returned by Upload and Download for a failure after the
// transfer started. It carries the transfer's ID, and wraps the cause, so
// errors.As finds a *godo.ErrorResponse and IsRateLimited and the like still
// work.
type TransferError struct {
	// TransferID is the transfer's ID. Quote it to support.
	TransferID string
	// Status is an HTTP status the failure stands for, or 0. It is 404 when
	// the sandbox reported that the path does not exist.
	Status int
	// Err is the cause.
	Err error
}

func (e *TransferError) Error() string { return e.Err.Error() }
func (e *TransferError) Unwrap() error { return e.Err }

// IsTooLarge reports whether err is a 413: a transfer over the 50 GiB limit.
func IsTooLarge(err error) bool { return hasStatus(err, http.StatusRequestEntityTooLarge) }

// stamp records the transfer on err, for support.
func stamp(err error, transferID string) error {
	if err == nil {
		return nil
	}
	var te *TransferError
	if errors.As(err, &te) {
		if te.TransferID == "" {
			te.TransferID = transferID
		}
		return err
	}
	return &TransferError{TransferID: transferID, Err: err}
}

// -- retries and waiting -----------------------------------------------------

// apiStatus reads the HTTP status and Retry-After of a failed API call.
func apiStatus(err error) (status int, retryAfter time.Duration, hasAfter bool) {
	var e *godo.ErrorResponse
	if !errors.As(err, &e) || e.Response == nil {
		return 0, 0, false
	}
	if secs, perr := strconv.ParseInt(strings.TrimSpace(e.Response.Header.Get("Retry-After")), 10, 64); perr == nil && secs >= 0 {
		retryAfter = time.Duration(secs) * time.Second
		if retryAfter > maxRetryAfter {
			retryAfter = maxRetryAfter
		}
		hasAfter = true
	}
	return e.Response.StatusCode, retryAfter, hasAfter
}

// call runs one route, and retries a 429, and a 503 when also503 is set, with
// backoff. Nothing is retried when the client was built with RetryConfig,
// which already retries both.
func call[T any](ctx context.Context, c *Client, also503 bool, do func() (*T, error)) (*T, error) {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out, err := do()
		if err == nil {
			return out, nil
		}
		status, after, hasAfter := apiStatus(err)
		busy := status == http.StatusTooManyRequests || (also503 && status == http.StatusServiceUnavailable)
		if !busy || c.API.RetryConfig.RetryMax > 0 || attempt >= len(retryDelays) {
			return nil, err
		}
		wait := retryDelays[attempt]
		if hasAfter {
			wait = after
		}
		if err := sleep(ctx, wait); err != nil {
			return nil, err
		}
	}
}

// cancelTransfer cancels a transfer once, best effort. It runs even when ctx
// ended, since that is often why the transfer failed.
func cancelTransfer(ctx context.Context, cancel func(context.Context) error) {
	ctx, stop := context.WithTimeout(context.WithoutCancel(ctx), cancelTimeout)
	defer stop()
	_ = cancel(ctx)
}

func partDelay(attempt int) time.Duration {
	return retryDelays[min(attempt, len(retryDelays)-1)]
}

func pollDelay(attempt int) time.Duration {
	d := float64(pollFirst)
	for i := 0; i < attempt; i++ {
		d *= pollFactor
		if d >= float64(pollMax) {
			return pollMax
		}
	}
	return time.Duration(d)
}

// completed reads a transfer's status: true when completed, false while it
// runs. It fails for a transfer that failed or was canceled, with the API's
// own error message. A download whose path does not exist is a 404.
func completed(status godo.SandboxFileTransferStatus, message, kind string) (bool, error) {
	switch status {
	case godo.SandboxFileTransferCompleted:
		return true, nil
	case godo.SandboxFileTransferFailed, godo.SandboxFileTransferAborted:
		if message == "" {
			message = "the " + kind + " failed"
			if status == godo.SandboxFileTransferAborted {
				message = "the " + kind + " was canceled"
			}
		}
		err := &TransferError{Err: errors.New(message)}
		if strings.Contains(strings.ToLower(message), "file not found") {
			err.Status = http.StatusNotFound
		}
		return false, err
	}
	return false, nil
}

// -- Spaces ------------------------------------------------------------------

// storageClient is the http.Client for Spaces: no credentials, no cookie jar,
// and no transparent decompression, so the bytes are the file as stored.
func storageClient(conns int) *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableCompression = true
	tr.MaxIdleConnsPerHost = conns
	tr.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return &http.Client{Transport: tr}
}

func short(err error) string {
	s := strings.Join(strings.Fields(err.Error()), " ")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// -- parts -------------------------------------------------------------------

func partCount(size, partSize int64) int64 {
	if size <= 0 {
		return 1
	}
	return (size + partSize - 1) / partSize
}

func partRange(number int32, size, partSize int64) (offset, length int64) {
	offset = int64(number-1) * partSize
	return offset, max(0, min(partSize, size-offset))
}

func checkPartSize(partSize, size int64) error {
	if partSize <= 0 {
		return errors.New("the API response did not include a part size")
	}
	if partCount(size, partSize) > maxParts {
		return fmt.Errorf("the file needs more than %d parts at the part size of %d bytes", maxParts, partSize)
	}
	return nil
}

// partURLs are the presigned part URLs received so far, with when they expire.
type partURLs struct {
	mu   sync.Mutex
	urls map[int32]partURL
}

type partURL struct {
	url     string
	expires time.Time
}

func newPartURLs() *partURLs { return &partURLs{urls: map[int32]partURL{}} }

func (p *partURLs) add(items []godo.SandboxFilePartURL, expires *godo.Timestamp) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var at time.Time
	if expires != nil {
		at = expires.Time
	}
	for _, it := range items {
		if it.PartNumber > 0 && it.UploadURL != "" {
			p.urls[it.PartNumber] = partURL{it.UploadURL, at}
		}
	}
}

// get returns the URL for a part, or "" when there is none or it is about to expire.
func (p *partURLs) get(number int32, at time.Time) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	u, ok := p.urls[number]
	if !ok || (!u.expires.IsZero() && u.expires.Sub(at) < urlExpiryMargin) {
		return ""
	}
	return u.url
}

func (p *partURLs) drop(number int32) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.urls, number)
}

func (p *partURLs) missing(numbers []int32, at time.Time) []int32 {
	var out []int32
	for _, n := range numbers {
		if p.get(n, at) == "" {
			out = append(out, n)
		}
	}
	return out
}

// -- local source ------------------------------------------------------------

type source struct {
	r    io.ReaderAt
	base int64
	size int64
}

func openSource(src ReaderAtSeeker) (*source, error) {
	if src == nil {
		return nil, errors.New("sandbox: src must not be nil")
	}
	base, err := src.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, fmt.Errorf("sandbox: reading the source: %w", err)
	}
	end, err := src.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, fmt.Errorf("sandbox: reading the source: %w", err)
	}
	if _, err := src.Seek(base, io.SeekStart); err != nil {
		return nil, fmt.Errorf("sandbox: reading the source: %w", err)
	}
	return &source{r: src, base: base, size: end - base}, nil
}

// readAt fills buf from offset bytes into the source, or fails when the file
// got shorter than it was when the upload started.
func (s *source) readAt(buf []byte, offset int64) error {
	n, err := s.r.ReadAt(buf, s.base+offset)
	if n == len(buf) {
		return nil
	}
	if err != nil && err != io.EOF {
		return fmt.Errorf("sandbox: reading the source: %w", err)
	}
	return fmt.Errorf("sandbox: the file changed while it was being uploaded: expected %d bytes at offset %d, read %d", len(buf), offset, n)
}

func (s *source) sha256() (string, error) {
	h := sha256.New()
	buf := make([]byte, chunkSize)
	for offset := int64(0); offset < s.size; {
		b := buf[:min(int64(chunkSize), s.size-offset)]
		if err := s.readAt(b, offset); err != nil {
			return "", err
		}
		h.Write(b)
		offset += int64(len(b))
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// -- upload ------------------------------------------------------------------

// Upload uploads a file of up to 50 GiB into the sandbox at path, replacing
// any file there and creating missing parent directories. Files of at most
// 50 MiB are written directly; larger files are staged through Spaces in parts.
// If anything fails after a staged transfer starts, the transfer is canceled
// and the error is a *TransferError with its ID. With opts.IsArchive, src is a
// tar archive and path is the directory it is extracted into.
//
// src is read from its current position to its end and is left open. Cancel
// ctx to abort.
func (f *Files) Upload(ctx context.Context, path string, src ReaderAtSeeker, opts *UploadOptions) (*TransferResult, error) {
	if err := checkPath("path", path); err != nil {
		return nil, err
	}
	var o UploadOptions
	if opts != nil {
		o = *opts
	}
	workers := o.Concurrency
	if workers == 0 {
		workers = DefaultConcurrency
	}
	if workers < 0 {
		return nil, errors.New("sandbox: Concurrency must be positive")
	}
	in, err := openSource(src)
	if err != nil {
		return nil, err
	}
	digest, err := in.sha256()
	if err != nil {
		return nil, err
	}
	if in.size <= directFileLimit {
		return f.uploadDirect(ctx, path, in, digest, &o)
	}

	c, sb := f.client, f.sandboxID
	api := c.API.Sandboxes
	started, err := call(ctx, c, false, func() (*godo.SandboxFileUploadStarted, error) {
		out, _, err := api.StartFileUpload(ctx, sb, &godo.SandboxFileUploadStartRequest{
			Path: path, IsArchive: o.IsArchive, SizeBytes: in.size, SHA256: digest,
		})
		return out, err
	})
	if err != nil {
		return nil, err
	}
	if started.TransferID == "" {
		return nil, errors.New("sandbox: the API response did not include a transfer ID")
	}
	id := started.TransferID

	result, err := func() (*TransferResult, error) {
		if err := f.sendParts(ctx, id, started, in, workers, o.OnProgress); err != nil {
			return nil, err
		}
		if _, err := call(ctx, c, false, func() (*godo.SandboxFileUploadCommitted, error) {
			out, _, err := api.CommitFileUpload(ctx, sb, id, digest)
			return out, err
		}); err != nil {
			return nil, err
		}
		for attempt := 0; ; attempt++ {
			st, err := call(ctx, c, true, func() (*godo.SandboxFileUploadStatus, error) {
				out, _, err := api.GetFileUpload(ctx, sb, id)
				return out, err
			})
			if err != nil {
				return nil, err
			}
			done, err := completed(st.Status, st.ErrorMessage, "upload")
			if err != nil {
				return nil, err
			}
			if done {
				if st.SHA256 != "" && st.SHA256 != digest {
					return nil, fmt.Errorf("the upload failed its integrity check: SHA-256 %s sent, sandbox has %s", digest, st.SHA256)
				}
				written := st.BytesWritten
				if written == 0 {
					written = in.size
				}
				return &TransferResult{TransferID: id, BytesWritten: written, SHA256: digest}, nil
			}
			if err := sleep(ctx, pollDelay(attempt)); err != nil {
				return nil, err
			}
		}
	}()
	if err != nil {
		cancelTransfer(ctx, func(ctx context.Context) error {
			_, _, err := api.CancelFileUpload(ctx, sb, id, "")
			return err
		})
		return nil, stamp(err, id)
	}
	return result, nil
}

func (f *Files) uploadDirect(ctx context.Context, path string, in *source, digest string, opts *UploadOptions) (*TransferResult, error) {
	c := f.client
	written, err := call(ctx, c, true, func() (*godo.SandboxFileWriteResponse, error) {
		out, _, err := c.API.Sandboxes.WriteFile(ctx, f.sandboxID, &godo.SandboxFileWriteRequest{
			Path: path, IsArchive: opts.IsArchive, ContentSHA256: digest,
			Body: io.NewSectionReader(in.r, in.base, in.size),
		})
		return out, err
	})
	if err != nil {
		return nil, err
	}
	if opts.OnProgress != nil {
		opts.OnProgress(in.size, in.size)
	}
	bytesWritten := written.BytesWritten
	if bytesWritten == 0 {
		bytesWritten = in.size
	}
	return &TransferResult{BytesWritten: bytesWritten, SHA256: digest}, nil
}

type partResult struct {
	number  int32
	length  int64
	expired bool
	err     error
}

var errStopped = errors.New("stopped")

// sendParts sends every part, workers at a time, in windows of at most
// partURLBatch parts. Part URLs come inline from the start call for up to 1000
// parts and from CreateFileUploadPartURLs after that. A part whose URL storage
// refuses (it expired) goes back for a fresh one.
func (f *Files) sendParts(ctx context.Context, id string, started *godo.SandboxFileUploadStarted, in *source, workers int, onProgress func(done, total int64)) error {
	if err := checkPartSize(started.PartSize, in.size); err != nil {
		return err
	}
	partSize := started.PartSize
	urls := newPartURLs()
	urls.add(started.PartURLs, started.ExpiresAt)
	count := partCount(in.size, partSize)
	pending := make([]int32, count)
	for i := range pending {
		pending[i] = int32(i + 1)
	}
	hc := storageClient(workers)
	defer hc.CloseIdleConnections()

	var sent int64
	stalled := 0
	c, sb := f.client, f.sandboxID
	for len(pending) > 0 {
		window := pending[:min(len(pending), partURLBatch)]
		if missing := urls.missing(window, now()); len(missing) > 0 {
			got, err := call(ctx, c, false, func() (*godo.SandboxFilePartURLs, error) {
				out, _, err := c.API.Sandboxes.CreateFileUploadPartURLs(ctx, sb, id, missing)
				return out, err
			})
			if err != nil {
				return err
			}
			urls.add(got.PartURLs, got.ExpiresAt)
		}

		wctx, stop := context.WithCancel(ctx)
		jobs := make(chan int32)
		results := make(chan partResult)
		var wg sync.WaitGroup
		for i := 0; i < min(workers, len(window)); i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				var buf []byte
				for number := range jobs {
					r := partResult{number: number}
					r.length, r.expired, r.err = f.sendPart(wctx, hc, urls, in, number, partSize, &buf)
					if r.err != nil && wctx.Err() != nil && ctx.Err() == nil {
						r.err = errStopped
					}
					results <- r
				}
			}()
		}
		go func() {
			defer close(jobs)
			for _, n := range window {
				select {
				case jobs <- n:
				case <-wctx.Done():
					return
				}
			}
		}()
		go func() { wg.Wait(); close(results) }()

		var firstErr error
		var expired []int32
		for r := range results {
			switch {
			case r.err != nil:
				if firstErr == nil && !errors.Is(r.err, errStopped) {
					firstErr = r.err
					stop()
				}
			case r.expired:
				urls.drop(r.number)
				expired = append(expired, r.number)
			default:
				sent += r.length
				if onProgress != nil {
					onProgress(sent, in.size)
				}
			}
		}
		stop()
		if firstErr != nil {
			return firstErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(expired) == len(window) {
			stalled++
		} else {
			stalled = 0
		}
		if stalled >= maxURLRefreshes {
			return errors.New("storage keeps refusing the upload URLs; try the upload again")
		}
		sort.Slice(expired, func(i, j int) bool { return expired[i] < expired[j] })
		rest := append([]int32(nil), pending[len(window):]...)
		pending = append(expired, rest...)
	}
	return nil
}

// sendPart sends one part to its presigned URL. It reports expired when Spaces
// refused the URL and a fresh one is needed, and retries what is worth
// retrying.
func (f *Files) sendPart(ctx context.Context, hc *http.Client, urls *partURLs, in *source, number int32, partSize int64, buf *[]byte) (length int64, expired bool, err error) {
	url := urls.get(number, now())
	if url == "" {
		return 0, false, fmt.Errorf("the API did not return an upload URL for part %d", number)
	}
	offset, length := partRange(number, in.size, partSize)
	if int64(cap(*buf)) < length {
		*buf = make([]byte, length)
	}
	data := (*buf)[:length]
	if err := in.readAt(data, offset); err != nil {
		return 0, false, err
	}
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		var failure error
		status, perr := putOnce(ctx, hc, url, data)
		switch {
		case perr != nil:
			if err := ctx.Err(); err != nil {
				return 0, false, err
			}
			failure = fmt.Errorf("could not send a part to storage: %s", short(perr))
		case status >= 200 && status < 300:
			return length, false, nil
		case status == http.StatusForbidden:
			return length, true, nil
		default:
			failure = fmt.Errorf("storage refused a part (HTTP %d)", status)
			if !retryableStorage[status] {
				return 0, false, failure
			}
		}
		if attempt >= partRetries {
			return 0, false, failure
		}
		if err := sleep(ctx, partDelay(attempt)); err != nil {
			return 0, false, err
		}
	}
}

func putOnce(ctx context.Context, hc *http.Client, url string, data []byte) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, partTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, url, bytes.NewReader(data))
	if err != nil {
		return 0, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	resp.Body.Close()
	return resp.StatusCode, nil
}

// -- download ----------------------------------------------------------------

// Download downloads a file of up to 50 GiB from the sandbox into dst. For a
// regular file it first tries the direct, verified streaming route. A 413
// before any payload selects the staged Spaces transfer automatically. Archive
// downloads always use Spaces because the archive size is not known before
// streaming. If anything fails after a staged transfer starts, the transfer is
// canceled and the error is a *TransferError with its ID. A path that does not
// exist is an error for which IsNotFound is true. With opts.AsArchive the path
// is downloaded as a tar archive, which a directory requires.
//
// dst is written as is and left open, so a failed download can leave a partial
// file in it: write to a temporary file and rename it when Download returns
// nil. A download that breaks part way starts over when dst can be rewound (an
// *os.File, or a *bytes.Buffer); into any other io.Writer it fails instead.
// Cancel ctx to abort.
func (f *Files) Download(ctx context.Context, path string, dst io.Writer, opts *DownloadOptions) (*TransferResult, error) {
	if err := checkPath("path", path); err != nil {
		return nil, err
	}
	if dst == nil {
		return nil, errors.New("sandbox: dst must not be nil")
	}
	var o DownloadOptions
	if opts != nil {
		o = *opts
	}
	if directFileLimit < 0 || o.AsArchive {
		return f.downloadStaged(ctx, path, dst, &o)
	}
	result, err := f.downloadDirect(ctx, path, dst, &o)
	if status, _, _ := apiStatus(err); status == http.StatusRequestEntityTooLarge {
		return f.downloadStaged(ctx, path, dst, &o)
	}
	return result, err
}

func (f *Files) downloadStaged(ctx context.Context, path string, dst io.Writer, o *DownloadOptions) (*TransferResult, error) {
	c, sb := f.client, f.sandboxID
	api := c.API.Sandboxes
	started, err := call(ctx, c, false, func() (*godo.SandboxFileDownloadStarted, error) {
		out, _, err := api.StartFileDownload(ctx, sb, &godo.SandboxFileDownloadStartRequest{Path: path, AsArchive: o.AsArchive})
		return out, err
	})
	if err != nil {
		return nil, err
	}
	if started.TransferID == "" {
		return nil, errors.New("sandbox: the API response did not include a transfer ID")
	}
	id := started.TransferID

	waitStaged := func() (*godo.SandboxFileDownloadStatus, error) {
		for attempt := 0; ; attempt++ {
			st, err := call(ctx, c, true, func() (*godo.SandboxFileDownloadStatus, error) {
				out, _, err := api.GetFileDownload(ctx, sb, id)
				return out, err
			})
			if err != nil {
				return nil, err
			}
			done, err := completed(st.Status, st.ErrorMessage, "download")
			if err != nil {
				return nil, err
			}
			if done {
				return st, nil
			}
			if err := sleep(ctx, pollDelay(attempt)); err != nil {
				return nil, err
			}
		}
	}

	result, err := func() (*TransferResult, error) {
		st, err := waitStaged()
		if err != nil {
			return nil, err
		}
		return fetch(ctx, id, st, newSink(dst), o.OnProgress, waitStaged)
	}()
	if err != nil {
		cancelTransfer(ctx, func(ctx context.Context) error {
			_, _, err := api.CancelFileDownload(ctx, sb, id, "")
			return err
		})
		return nil, stamp(err, id)
	}
	return result, nil
}

// downloadDirect reads a regular file's verified stream. Only a broken network
// stream is retried; footer and checksum errors are final. A transient retry
// first rewinds the sink so no destination can receive duplicate bytes.
func (f *Files) downloadDirect(ctx context.Context, path string, dst io.Writer, opts *DownloadOptions) (*TransferResult, error) {
	out := newSink(dst)
	for retries := 0; ; {
		download, err := call(ctx, f.client, true, func() (*godo.SandboxFileRead, error) {
			out, _, err := f.client.API.Sandboxes.ReadFile(ctx, f.sandboxID, &godo.SandboxFileReadRequest{
				Path: path, AsArchive: opts.AsArchive,
			})
			return out, err
		})
		if err == nil {
			var result *TransferResult
			result, err = copyDirectDownload(ctx, download, out, opts.OnProgress)
			if err == nil {
				return result, nil
			}
		}
		var rt *retryable
		if !errors.As(err, &rt) {
			var apiErr *godo.ErrorResponse
			if errors.As(err, &apiErr) {
				return nil, err
			}
			var netErr net.Error
			if f.client.API.RetryConfig.RetryMax > 0 || !errors.As(err, &netErr) {
				return nil, err
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			rt = &retryable{err}
		}
		if retries >= partRetries {
			return nil, rt.err
		}
		if err := sleep(ctx, partDelay(retries)); err != nil {
			return nil, err
		}
		retries++
		if err := out.reset(); err != nil {
			return nil, err
		}
	}
}

func copyDirectDownload(ctx context.Context, download *godo.SandboxFileRead, out *sink, onProgress func(done, total int64)) (*TransferResult, error) {
	closed := false
	defer func() {
		if !closed {
			_ = download.Body.Close()
		}
	}()

	h := sha256.New()
	buf := make([]byte, chunkSize)
	var received int64
	for {
		n, rerr := download.Body.Read(buf)
		if n > 0 {
			_, _ = h.Write(buf[:n])
			if werr := out.write(buf[:n]); werr != nil {
				return nil, fmt.Errorf("writing the download: %w", werr)
			}
			received += int64(n)
			if onProgress != nil {
				onProgress(received, download.SizeBytes)
			}
		}
		if rerr == io.EOF {
			if err := download.Body.Close(); err != nil {
				closed = true
				return nil, err
			}
			closed = true
			if download.SizeBytes != 0 && download.SizeBytes != received {
				return nil, fmt.Errorf("the download is incomplete: %d bytes received, expected %d", received, download.SizeBytes)
			}
			return &TransferResult{BytesWritten: received, SHA256: hex.EncodeToString(h.Sum(nil))}, nil
		}
		if rerr != nil {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			var netErr net.Error
			if errors.Is(rerr, io.ErrUnexpectedEOF) || errors.As(rerr, &netErr) {
				return nil, &retryable{fmt.Errorf("the direct download broke off: %s", short(rerr))}
			}
			return nil, rerr
		}
	}
}

// sink is where a download is written, and how a failed fetch starts over.
type sink struct {
	w        io.Writer
	start    int64
	buf      *bytes.Buffer
	startLen int
	seek     io.Seeker
	trunc    interface{ Truncate(int64) error }
	written  int64
}

func newSink(w io.Writer) *sink {
	s := &sink{w: w}
	if b, ok := w.(*bytes.Buffer); ok {
		s.buf, s.startLen = b, b.Len()
		return s
	}
	sk, seekable := w.(io.Seeker)
	tr, truncatable := w.(interface{ Truncate(int64) error })
	if seekable && truncatable {
		if at, err := sk.Seek(0, io.SeekCurrent); err == nil {
			s.seek, s.trunc, s.start = sk, tr, at
		}
	}
	return s
}

func (s *sink) write(p []byte) error {
	n, err := s.w.Write(p)
	s.written += int64(n)
	return err
}

// reset throws away what was written, so a failed fetch can start over.
func (s *sink) reset() error {
	if s.written == 0 {
		return nil
	}
	switch {
	case s.buf != nil:
		s.buf.Truncate(s.startLen)
	case s.seek != nil:
		if _, err := s.seek.Seek(s.start, io.SeekStart); err != nil {
			return fmt.Errorf("the download failed part way and its destination could not be rewound: %w", err)
		}
		if err := s.trunc.Truncate(s.start); err != nil {
			return fmt.Errorf("the download failed part way and its destination could not be rewound: %w", err)
		}
	default:
		return errors.New("the download failed part way and its destination cannot be rewound to start over; pass an *os.File or a *bytes.Buffer")
	}
	s.written = 0
	return nil
}

var errExpired = errors.New("download URL expired")

type retryable struct{ err error }

func (r *retryable) Error() string { return r.err.Error() }

// getOnce fetches the file once, hashing as it writes.
func getOnce(ctx context.Context, hc *http.Client, url string, out *sink, total int64, onProgress func(done, total int64)) (digest string, received int64, err error) {
	rctx, cancel := context.WithCancel(ctx)
	defer cancel()
	idle := time.AfterFunc(idleTimeout, cancel)
	defer idle.Stop()

	req, err := http.NewRequestWithContext(rctx, http.MethodGet, url, nil)
	if err != nil {
		return "", 0, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return "", 0, cerr
		}
		return "", 0, &retryable{fmt.Errorf("could not fetch the file from storage: %s", short(err))}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		return "", 0, errExpired
	}
	if resp.StatusCode >= 400 {
		e := fmt.Errorf("storage refused the download (HTTP %d)", resp.StatusCode)
		if retryableStorage[resp.StatusCode] {
			return "", 0, &retryable{e}
		}
		return "", 0, e
	}
	h := sha256.New()
	buf := make([]byte, chunkSize)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			idle.Reset(idleTimeout)
			h.Write(buf[:n])
			if werr := out.write(buf[:n]); werr != nil {
				return "", 0, fmt.Errorf("writing the download: %w", werr)
			}
			received += int64(n)
			if onProgress != nil {
				onProgress(received, total)
			}
		}
		if rerr == io.EOF {
			return hex.EncodeToString(h.Sum(nil)), received, nil
		}
		if rerr != nil {
			if cerr := ctx.Err(); cerr != nil {
				return "", 0, cerr
			}
			return "", 0, &retryable{fmt.Errorf("the download from storage broke off: %s", short(rerr))}
		}
	}
}

// fetch streams the download URL into out and checks the result. A URL that
// expired gets a fresh one from the status route. A broken connection starts
// the fetch over.
func fetch(ctx context.Context, id string, st *godo.SandboxFileDownloadStatus, out *sink, onProgress func(done, total int64), refresh func() (*godo.SandboxFileDownloadStatus, error)) (*TransferResult, error) {
	hc := storageClient(1)
	defer hc.CloseIdleConnections()
	retries, refreshes := 0, 0
	for {
		if st.DownloadURL == "" {
			return nil, errors.New("the API response did not include a download URL")
		}
		digest, received, err := getOnce(ctx, hc, st.DownloadURL, out, st.BytesWritten, onProgress)
		var rt *retryable
		switch {
		case err == nil:
			if st.BytesWritten != 0 && st.BytesWritten != received {
				return nil, fmt.Errorf("the download is incomplete: %d bytes received, expected %d", received, st.BytesWritten)
			}
			if st.SHA256 != "" && st.SHA256 != digest {
				return nil, fmt.Errorf("the download failed its integrity check: SHA-256 %s, expected %s", digest, st.SHA256)
			}
			return &TransferResult{TransferID: id, BytesWritten: received, SHA256: digest}, nil
		case errors.Is(err, errExpired):
			if refreshes >= maxURLRefreshes {
				return nil, errors.New("storage keeps refusing the download URL; try the download again")
			}
			refreshes++
			if err := out.reset(); err != nil {
				return nil, err
			}
			if st, err = refresh(); err != nil {
				return nil, err
			}
		case errors.As(err, &rt):
			if retries >= partRetries {
				return nil, rt.err
			}
			if err := sleep(ctx, partDelay(retries)); err != nil {
				return nil, err
			}
			retries++
			if err := out.reset(); err != nil {
				return nil, err
			}
		default:
			return nil, err
		}
	}
}

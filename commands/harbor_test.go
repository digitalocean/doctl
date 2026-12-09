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

package commands

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/digitalocean/doctl"
	"github.com/digitalocean/doctl/commands/displayers"
	"github.com/digitalocean/doctl/do"
	"github.com/digitalocean/doctl/internal/ui"
	"github.com/muesli/termenv"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"
)

// fakeHarborStorage stands in for presigned Spaces URLs.
type fakeHarborStorage struct {
	server *httptest.Server
	mu     sync.Mutex
	puts   map[string][]byte
	files  map[string][]byte
	fail   map[string]int
	gets   map[string]int
}

func newFakeHarborStorage(t *testing.T) *fakeHarborStorage {
	s := &fakeHarborStorage{puts: map[string][]byte{}, files: map[string][]byte{}, fail: map[string]int{}, gets: map[string]int{}}
	s.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if n := s.fail[r.URL.Path]; n != 0 {
			if n > 0 {
				s.fail[r.URL.Path] = n - 1
				w.WriteHeader(http.StatusInternalServerError)
			} else {
				w.WriteHeader(http.StatusForbidden)
			}
			return
		}
		switch r.Method {
		case http.MethodPut:
			b, _ := io.ReadAll(r.Body)
			s.puts[r.URL.Path] = b
		case http.MethodGet:
			s.gets[r.URL.Path]++
			b, ok := s.files[r.URL.Path]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Write(b)
		}
	}))
	t.Cleanup(s.server.Close)
	return s
}

func (s *fakeHarborStorage) url(path string) string {
	return s.server.URL + path + "?X-Amz-Signature=supersecret"
}

func noHarborWaiting(t *testing.T) {
	prevSleep, prevBackoff := harborSleep, harborRetryBackoff
	harborSleep = func(time.Duration) {}
	harborRetryBackoff = 0
	t.Cleanup(func() { harborSleep, harborRetryBackoff = prevSleep, prevBackoff })
}

func withHarborOutput(t *testing.T, format string) {
	prev := Output
	Output = format
	t.Cleanup(func() { Output = prev })
}

func basicHarborDataset(t *testing.T) string {
	dir := filepath.Join(t.TempDir(), "backend-bugs")
	writeHarborFixture(t, dir, map[string]string{
		"dataset.toml":                               "[dataset]\nname = \"backend-bugs\"\n\n[[tasks]]\nname = \"fix-login-bug\"\n",
		"tasks/fix-login-bug/task.toml":              "[task]\nname = \"fix-login-bug\"\n",
		"tasks/fix-login-bug/instruction.md":         "Fix it.",
		"tasks/fix-login-bug/environment/Dockerfile": "FROM alpine\n",
		"tasks/fix-login-bug/tests/test.sh":          "#!/bin/sh\nexit 0\n",
		"tasks/fix-login-bug/notes.txt":              "not part of the task\n",
	})
	return dir
}

func tarNames(t *testing.T, blob []byte) []string {
	t.Helper()
	gz, err := gzip.NewReader(bytes.NewReader(blob))
	require.NoError(t, err)
	tr := tar.NewReader(gz)
	var names []string
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		names = append(names, hdr.Name)
	}
	return names
}

func TestHarborCommandTree(t *testing.T) {
	root := GenAI()
	for path, want := range map[string][]string{
		"harbor":                {"dataset", "job", "run"},
		"harbor dataset":        {"delete", "download", "get", "list", "publish", "pull", "upload"},
		"harbor dataset upload": {"get"},
		"harbor job":            {"cancel", "delete", "download", "get", "list", "summary"},
	} {
		cmd, _, err := root.Find(strings.Fields(path))
		require.NoError(t, err, path)
		var names []string
		for _, c := range cmd.Commands() {
			names = append(names, c.Name())
		}
		sort.Strings(names)
		assert.Equal(t, want, names, path)
	}

	harbor, _, err := root.Find([]string{"harbor"})
	require.NoError(t, err)
	preview := harbor.PersistentFlags().Lookup(doctl.ArgHarborPreview)
	require.NotNil(t, preview)
	assert.True(t, preview.Hidden, "--preview stays hidden from customer help")

	pull, _, err := root.Find([]string{"harbor", "dataset", "pull"})
	require.NoError(t, err)
	assert.NotEmpty(t, pull.Deprecated, "pull is kept only for scripts written against v2.13.0")
	assert.Equal(t, "use download instead", pull.Deprecated)
	download, _, err := root.Find([]string{"harbor", "dataset", "download"})
	require.NoError(t, err)
	assert.Equal(t, "dl", download.Aliases[0])

	run, _, err := root.Find([]string{"harbor", "run"})
	require.NoError(t, err)
	assert.Equal(t, "T", run.Flags().Lookup(doctl.ArgHarborTask).Shorthand, "-t is the global --access-token")
	assert.Equal(t, "d", run.Flags().Lookup(doctl.ArgHarborDataset).Shorthand)
	assert.Equal(t, "a", run.Flags().Lookup(doctl.ArgHarborAgent).Shorthand)
	assert.Equal(t, "m", run.Flags().Lookup(doctl.ArgHarborModel).Shorthand)

	for _, path := range [][]string{
		{"harbor"},
		{"harbor", "dataset"},
		{"harbor", "job"},
		{"harbor", "run"},
	} {
		cmd, _, err := root.Find(path)
		require.NoError(t, err, path)
		assert.Contains(t, cmd.Long, "Other Harbor commands ignore the flag", path)
		if len(path) == 1 {
			assert.Contains(t, cmd.Long, "DIGITALOCEAN_ACCESS_TOKEN")
			assert.Contains(t, cmd.Long, "--context default")
		}
	}
	for _, path := range [][]string{
		{"harbor", "dataset", "delete"},
		{"harbor", "job", "cancel"},
		{"harbor", "job", "delete"},
	} {
		cmd, _, err := root.Find(path)
		require.NoError(t, err, path)
		assert.Contains(t, cmd.Long, "asks for confirmation when `--interactive` is true", path)
		assert.Contains(t, cmd.Long, "--force", path)
	}

	list, _, err := root.Find([]string{"harbor", "dataset", "list"})
	require.NoError(t, err)
	assert.Contains(t, list.Long, "slower than the other list commands")
	assert.Contains(t, list.Long, "--format Name,Status,TaskCount,UUID,Digest,Updated")
	assert.Contains(t, list.Example, "--format Name,Status,TaskCount,UUID,Digest,Updated")

	_, _, err = root.Find([]string{"knowledge-base"})
	assert.NoError(t, err, "the deprecated genai knowledge-base forwarder still resolves")
	assert.NotContains(t, GradientAI().Aliases, "genai")
}

func TestRunHarborDatasetUpload(t *testing.T) {
	noHarborWaiting(t)

	t.Run("uploads one archive and reports ready", func(t *testing.T) {
		storage := newFakeHarborStorage(t)
		dir := basicHarborDataset(t)
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			var announced *do.HarborDatasetUploadRequest
			tm.harbor.EXPECT().StartDatasetUpload("backend-bugs", gomock.Any()).DoAndReturn(
				func(_ string, req *do.HarborDatasetUploadRequest) (*do.HarborDatasetUploadStart, error) {
					announced = req
					return &do.HarborDatasetUploadStart{
						Upload:    &do.HarborDatasetUpload{UUID: "up-1", Status: do.HarborDatasetUploading},
						UploadURL: &do.HarborDatasetUploadURL{URL: storage.url("/blob")},
					}, nil
				})
			tm.harbor.EXPECT().CompleteDatasetUpload("backend-bugs", "up-1").Return(&do.HarborDatasetUpload{
				UUID: "up-1", Status: do.HarborDatasetValidating,
			}, nil)
			tm.harbor.EXPECT().GetDatasetUpload("backend-bugs", "up-1").Return(&do.HarborDatasetUpload{
				UUID: "up-1", Status: do.HarborDatasetReady, Digest: "sha256:ready",
				Findings: []do.HarborLintFinding{{Task: "fix-login-bug", File: "environment/Dockerfile", Rule: "unpinned-image", Severity: "warning", Message: "pin it"}},
			}, nil)
			tm.harbor.EXPECT().GetDataset("backend-bugs").Return(&do.HarborDataset{
				Name: "backend-bugs", Status: do.HarborDatasetReady, Digest: "sha256:ready",
				Tasks: []do.HarborDatasetTask{{Name: "fix-login-bug"}},
			}, nil)

			config.Out = &bytes.Buffer{}
			config.Args = []string{dir}
			config.Doit.Set(config.NS, doctl.ArgWaitTimeout, time.Minute)
			config.Doit.Set(config.NS, doctl.ArgHarborPollInterval, time.Millisecond)
			require.NoError(t, RunHarborDatasetPublish(config))

			require.NotNil(t, announced)
			assert.Regexp(t, `^sha256:[0-9a-f]{64}$`, announced.Digest)
			assert.Equal(t, int64(len(storage.puts["/blob"])), announced.SizeBytes)
			sum := sha256.Sum256(storage.puts["/blob"])
			assert.Equal(t, "sha256:"+hex.EncodeToString(sum[:]), announced.Digest)
			names := tarNames(t, storage.puts["/blob"])
			assert.Contains(t, names, "dataset.toml")
			assert.Contains(t, names, "tasks/fix-login-bug/task.toml")
			assert.NotContains(t, names, "tasks/fix-login-bug/notes.txt")
		})
	})

	t.Run("a failed upload fails the command", func(t *testing.T) {
		storage := newFakeHarborStorage(t)
		dir := basicHarborDataset(t)
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().StartDatasetUpload(gomock.Any(), gomock.Any()).Return(&do.HarborDatasetUploadStart{
				Upload:    &do.HarborDatasetUpload{UUID: "up-2", Status: do.HarborDatasetUploading},
				UploadURL: &do.HarborDatasetUploadURL{URL: storage.url("/blob")},
			}, nil)
			tm.harbor.EXPECT().CompleteDatasetUpload("backend-bugs", "up-2").Return(&do.HarborDatasetUpload{
				UUID: "up-2", Status: do.HarborDatasetFailed, Error: "dataset.toml: dataset.name is required",
			}, nil)
			config.Args = []string{dir}
			config.Doit.Set(config.NS, doctl.ArgWaitTimeout, time.Minute)
			config.Doit.Set(config.NS, doctl.ArgHarborPollInterval, time.Millisecond)
			err := RunHarborDatasetPublish(config)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "dataset.name is required")
		})
	})
}

func writeTemp(t *testing.T, b []byte) string {
	p := filepath.Join(t.TempDir(), "blob")
	require.NoError(t, os.WriteFile(p, b, 0o644))
	return p
}

func TestPutHarborArchiveRetries(t *testing.T) {
	noHarborWaiting(t)
	storage := newFakeHarborStorage(t)
	storage.fail["/blob"] = 2
	archive := writeTemp(t, []byte("archive bytes"))

	require.NoError(t, putHarborArchive(storage.url("/blob"), archive, 13))
	assert.Equal(t, []byte("archive bytes"), storage.puts["/blob"])

	storage.fail["/blob"] = 3
	err := putHarborArchive(storage.url("/blob"), archive, 13)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "after 3 attempts")

	err = putHarborArchive("http://127.0.0.1:1/blob?X-Amz-Signature=supersecret", archive, 13)
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "supersecret")
}

func TestBuildHarborJobRequest(t *testing.T) {
	tests := []struct {
		name         string
		set          map[string]any
		want         []do.HarborJobAgent
		wantDatasets []do.HarborJobDataset
		errMsg       string
	}{
		{name: "pairs by position", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborAgent: []string{"claude-code", "codex"}, doctl.ArgHarborModel: []string{"m1", "m2"}},
			want: []do.HarborJobAgent{{Name: "claude-code", ModelName: "m1"}, {Name: "codex", ModelName: "m2"}}},
		{name: "one model for every agent", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborAgent: []string{"claude-code", "aider"}, doctl.ArgHarborModel: []string{"m1"}},
			want: []do.HarborJobAgent{{Name: "claude-code", ModelName: "m1"}, {Name: "aider", ModelName: "m1"}}},
		{name: "one agent for every model", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborAgent: []string{"codex"}, doctl.ArgHarborModel: []string{"m1", "dedicated:my-di:llama"}},
			want: []do.HarborJobAgent{{Name: "codex", ModelName: "m1"}, {Name: "codex", ModelName: "dedicated:my-di:llama"}}},
		{name: "tasks narrow the dataset", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborTask: []string{"a", "b"}, doctl.ArgHarborAgent: []string{"codex"}, doctl.ArgHarborModel: []string{"m1"}},
			want: []do.HarborJobAgent{{Name: "codex", ModelName: "m1"}}, wantDatasets: []do.HarborJobDataset{{Name: "ds", TaskNames: []string{"a", "b"}}}},
		{name: "mismatched counts", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborAgent: []string{"a1", "a2"}, doctl.ArgHarborModel: []string{"m1", "m2", "m3"}}, errMsg: "one model per agent"},
		{name: "no dataset", set: map[string]any{doctl.ArgHarborAgent: []string{"a1"}, doctl.ArgHarborModel: []string{"m1"}}, errMsg: "choose the dataset to run"},
		{name: "tasks without a dataset", set: map[string]any{doctl.ArgHarborTask: []string{"a"}, doctl.ArgHarborAgent: []string{"a1"}, doctl.ArgHarborModel: []string{"m1"}}, errMsg: "name the dataset"},
		{name: "invalid dataset name", set: map[string]any{doctl.ArgHarborDataset: "My Set", doctl.ArgHarborAgent: []string{"a1"}, doctl.ArgHarborModel: []string{"m1"}}, errMsg: "not a valid dataset name"},
		{name: "no agent", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborModel: []string{"m1"}}, errMsg: "at least one agent"},
		{name: "no model", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborAgent: []string{"a1"}}, errMsg: "--model"},
		{name: "attempts limit", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborAgent: []string{"a1"}, doctl.ArgHarborModel: []string{"m1"}, doctl.ArgHarborAttempts: 11}, errMsg: "between 1 and 10"},
		{name: "concurrency limit", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborAgent: []string{"a1"}, doctl.ArgHarborModel: []string{"m1"}, doctl.ArgHarborConcurrency: 51}, errMsg: "between 1 and 50"},
		{name: "invalid task name", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborTask: []string{"My Task"}, doctl.ArgHarborAgent: []string{"a1"}, doctl.ArgHarborModel: []string{"m1"}}, errMsg: "not a valid task name"},
		{name: "duplicate pair", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborAgent: []string{"a1", "a1"}, doctl.ArgHarborModel: []string{"m1"}}, errMsg: "more than once"},
		{name: "too many pairs", set: map[string]any{doctl.ArgHarborDataset: "ds", doctl.ArgHarborAgent: []string{"codex"}, doctl.ArgHarborModel: manyHarborModels(21)}, errMsg: "at most 20"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
				config.Doit.Set(config.NS, doctl.ArgHarborAttempts, 1)
				config.Doit.Set(config.NS, doctl.ArgHarborConcurrency, 4)
				config.Doit.Set(config.NS, doctl.ArgHarborMaxRetries, 1)
				for k, v := range tt.set {
					config.Doit.Set(config.NS, k, v)
				}
				req, key, err := buildHarborJobRequest(config)
				if tt.errMsg != "" {
					require.Error(t, err)
					assert.Contains(t, err.Error(), tt.errMsg)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, tt.want, req.Agents)
				assert.NotEmpty(t, key)
				wantDatasets := tt.wantDatasets
				if wantDatasets == nil {
					wantDatasets = []do.HarborJobDataset{{Name: "ds"}}
				}
				assert.Equal(t, wantDatasets, req.Datasets)
			})
		})
	}
}

func TestBuildHarborJobRequestFromFile(t *testing.T) {
	writeJob := func(t *testing.T, body string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), "job.yaml")
		require.NoError(t, os.WriteFile(p, []byte(body), 0o644))
		return p
	}

	t.Run("a job file supplies the request", func(t *testing.T) {
		path := writeJob(t, `
job_name: nightly
n_attempts: 3
n_concurrent_trials: 2
retry:
  max_retries: 0
datasets:
  - name: bug-fixes
    task_names: [fix-login-bug]
    exclude_task_names: [skip-me]
    n_tasks: 5
agents:
  - name: claude-code
    model_name: anthropic-claude-sonnet-4
    kwargs:
      temperature: 0
`)
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Doit.Set(config.NS, doctl.ArgHarborJobConfig, path)
			req, key, err := buildHarborJobRequest(config)
			require.NoError(t, err)
			assert.NotEmpty(t, key)
			assert.Equal(t, &do.HarborJobRequest{
				JobName:           "nightly",
				Datasets:          []do.HarborJobDataset{{Name: "bug-fixes", TaskNames: []string{"fix-login-bug"}, ExcludeTaskNames: []string{"skip-me"}, NTasks: 5}},
				Agents:            []do.HarborJobAgent{{Name: "claude-code", ModelName: "anthropic-claude-sonnet-4", Kwargs: map[string]any{"temperature": 0}}},
				NAttempts:         3,
				NConcurrentTrials: 2,
			}, req)
		})
	})

	t.Run("dry_run in the job file is rejected, not submitted", func(t *testing.T) {
		path := writeJob(t, `
dry_run: true
datasets:
  - name: bug-fixes
agents:
  - name: claude-code
    model_name: anthropic-claude-sonnet-4
`)
		_, err := loadHarborJobFile(path)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "dry_run is no longer supported")

		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Doit.Set(config.NS, doctl.ArgHarborJobConfig, path)
			_, _, err := buildHarborJobRequest(config)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "dry_run is no longer supported")
		})
	})

	t.Run("flags replace the matching fields", func(t *testing.T) {
		path := writeJob(t, `
job_name: from-file
datasets:
  - name: from-file
agents:
  - name: codex
    model_name: from-file
`)
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Doit.Set(config.NS, doctl.ArgHarborJobConfig, path)
			config.Doit.Set(config.NS, doctl.ArgHarborDataset, "from-flag")
			config.Doit.Set(config.NS, doctl.ArgHarborAgent, []string{"claude-code"})
			config.Doit.Set(config.NS, doctl.ArgHarborModel, []string{"from-flag"})
			config.Doit.Set(config.NS, doctl.ArgHarborName, "from-flag")
			req, _, err := buildHarborJobRequest(config)
			require.NoError(t, err)
			assert.Equal(t, "from-flag", req.JobName)
			assert.Equal(t, []do.HarborJobDataset{{Name: "from-flag"}}, req.Datasets)
			assert.Equal(t, []do.HarborJobAgent{{Name: "claude-code", ModelName: "from-flag"}}, req.Agents)
			assert.Equal(t, 1, req.NAttempts)
			assert.Equal(t, 4, req.NConcurrentTrials)
		})
	})

	t.Run("a local task path is rejected", func(t *testing.T) {
		path := writeJob(t, `
tasks:
  - path: ssh-key-pair
agents:
  - name: oracle
environment:
  type: docker
`)
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Doit.Set(config.NS, doctl.ArgHarborJobConfig, path)
			_, _, err := buildHarborJobRequest(config)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "datasets[].name")
			assert.Contains(t, err.Error(), "environment")
		})
	})

	t.Run("json is accepted", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "job.json")
		require.NoError(t, os.WriteFile(path, []byte(`{"datasets":[{"name":"bug-fixes"}],"agents":[{"name":"codex","model_name":"m1"}]}`), 0o644))
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			config.Doit.Set(config.NS, doctl.ArgHarborJobConfig, path)
			req, _, err := buildHarborJobRequest(config)
			require.NoError(t, err)
			assert.Equal(t, "bug-fixes", req.Datasets[0].Name)
			assert.Equal(t, "codex", req.Agents[0].Name)
		})
	})
}

func manyHarborModels(n int) []string {
	models := make([]string, n)
	for i := range models {
		models[i] = fmt.Sprintf("model-%d", i)
	}
	return models
}

func TestRunHarborRun(t *testing.T) {
	noHarborWaiting(t)

	setRun := func(config *CmdConfig) {
		config.Doit.Set(config.NS, doctl.ArgHarborDataset, "bug-fixes")
		config.Doit.Set(config.NS, doctl.ArgHarborTask, []string{"fix-login-bug"})
		config.Doit.Set(config.NS, doctl.ArgHarborAgent, []string{"claude-code"})
		config.Doit.Set(config.NS, doctl.ArgHarborModel, []string{"anthropic-claude-sonnet-4"})
		config.Doit.Set(config.NS, doctl.ArgHarborAttempts, 3)
		config.Doit.Set(config.NS, doctl.ArgHarborConcurrency, 4)
		config.Doit.Set(config.NS, doctl.ArgHarborMaxRetries, 1)
	}

	t.Run("submits the RFC request with the idempotency key", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			want := &do.HarborJobRequest{
				Datasets:          []do.HarborJobDataset{{Name: "bug-fixes", TaskNames: []string{"fix-login-bug"}}},
				Agents:            []do.HarborJobAgent{{Name: "claude-code", ModelName: "anthropic-claude-sonnet-4"}},
				NAttempts:         3,
				NConcurrentTrials: 4,
				Retry:             do.HarborJobRetry{MaxRetries: 1},
			}
			tm.harbor.EXPECT().CreateJob(want, "ci-run-42").Return(&do.HarborJob{JobUUID: "job-1", Status: do.HarborJobQueued, NTrials: 3}, nil)
			setRun(config)
			config.Doit.Set(config.NS, doctl.ArgHarborIdempotencyKey, "ci-run-42")
			require.NoError(t, RunHarborRun(config))
		})
	})

	t.Run("fills created at when the submit response omits it", func(t *testing.T) {
		withHarborOutput(t, "json")
		var buf bytes.Buffer
		before := time.Now().Add(-time.Second)
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().CreateJob(gomock.Any(), gomock.Any()).Return(&do.HarborJob{
				JobUUID: "job-1", Name: "test1", Status: do.HarborJobQueued, NTrials: 1,
			}, nil)
			setRun(config)
			config.Out = &buf
			require.NoError(t, RunHarborRun(config))
		})
		var got do.HarborJob
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		require.NotNil(t, got.CreatedAt)
		assert.False(t, got.CreatedAt.Before(before))
	})

	t.Run("keeps created at from the submit response", func(t *testing.T) {
		withHarborOutput(t, "json")
		var buf bytes.Buffer
		created := time.Date(2026, 12, 4, 15, 11, 20, 0, time.UTC)
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().CreateJob(gomock.Any(), gomock.Any()).Return(&do.HarborJob{
				JobUUID: "job-1", Status: do.HarborJobQueued, CreatedAt: &created,
			}, nil)
			setRun(config)
			config.Out = &buf
			require.NoError(t, RunHarborRun(config))
		})
		var got do.HarborJob
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		require.NotNil(t, got.CreatedAt)
		assert.True(t, got.CreatedAt.Equal(created))
	})

}

func TestRunHarborJobGet(t *testing.T) {
	const uuid = "3f2a5c1e-9b7d-4c6a-8e1f-2d4b6a8c0e12"
	withHarborOutput(t, "text")
	var buf bytes.Buffer
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.harbor.EXPECT().GetJob(uuid).Return(&do.HarborJob{
			JobUUID: uuid, Status: "running", NTrials: 10, NCompleted: 4, NErrored: 1,
		}, nil)
		config.Out = &buf
		config.Args = []string{uuid}
		require.NoError(t, RunHarborJobGet(config))
	})
	text := buf.String()
	assert.Contains(t, text, uuid)
	assert.Contains(t, text, "running")
	assert.Regexp(t, `4\s+of\s+10|4/10`, text)
	assert.Contains(t, text, "Trial Progress")
	assert.NotRegexp(t, `\bError\b`, text, "a job without an error shows no Error field")
}

func TestRunHarborJobGetShowsErrorOnlyWhenPresent(t *testing.T) {
	const uuid = "85fb28d8-79b6-484a-88fd-2e7e77bb0fab"
	withHarborOutput(t, "text")
	var buf bytes.Buffer
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.harbor.EXPECT().GetJob(uuid).Return(&do.HarborJob{
			JobUUID: uuid, Status: "failed", NTrials: 1, NErrored: 1,
			ErrorDescription: "agent exceeded the 30 minute deadline",
		}, nil)
		config.Out = &buf
		config.Args = []string{uuid}
		require.NoError(t, RunHarborJobGet(config))
	})
	text := buf.String()
	assert.Regexp(t, `\bError\b`, text)
	assert.Contains(t, text, "agent exceeded the 30 minute deadline")
}

func TestRunHarborJobGetRequiresOneArg(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{}
		assert.Error(t, RunHarborJobGet(config))
	})
}

func TestRunHarborJobDownload(t *testing.T) {
	noHarborWaiting(t)
	storage := newFakeHarborStorage(t)
	archive := harborTestZip(t, map[string]string{
		"result.json": `{"reward":1}`,
		"fix-login-bug__a1b2/agent/trajectory.json": `{"steps":[]}`,
	})
	storage.files["/job.zip"] = archive
	link := &do.HarborPresignedURL{URL: storage.url("/job.zip"), SizeBytes: int64(len(archive))}
	out := t.TempDir()

	for round := 0; round < 2; round++ {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().GetJobArtifacts("job-1").Return(link, nil)
			config.Args = []string{"job-1"}
			config.Doit.Set(config.NS, doctl.ArgHarborOut, out)
			require.NoError(t, RunHarborJobDownload(config))
		})
	}
	b, err := os.ReadFile(filepath.Join(out, "job-1", "fix-login-bug__a1b2", "agent", "trajectory.json"))
	require.NoError(t, err)
	assert.Equal(t, `{"steps":[]}`, string(b))
	assert.Equal(t, 2, storage.gets["/job.zip"], "each run downloads the one results archive")

	bad := harborTestZip(t, map[string]string{"../../escape": "nope"})
	storage.files["/bad.zip"] = bad
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.harbor.EXPECT().GetJobArtifacts("job-1").Return(&do.HarborPresignedURL{URL: storage.url("/bad.zip"), SizeBytes: int64(len(bad))}, nil)
		config.Args = []string{"job-1"}
		config.Doit.Set(config.NS, doctl.ArgHarborOut, out)
		err := RunHarborJobDownload(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unsafe path")
	})
	_, err = os.Stat(filepath.Join(filepath.Dir(out), "escape"))
	assert.ErrorIs(t, err, os.ErrNotExist)
}

func harborTestZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		require.NoError(t, err)
		_, err = io.WriteString(w, body)
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestRunHarborDatasetPublish(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "backend-bugs")
	writeHarborFixture(t, dir, map[string]string{
		"dataset.toml": `[dataset]
name = "my-org/backend-bugs"
description = "Backend bugs"

[[tasks]]
name = "my-org/fix-login-bug"
digest = "sha256:` + strings.Repeat("a", 64) + `"

[[tasks]]
name = "already-published"

[[files]]
path = "metric.py"
`,
		"metric.py":                             "def metric(): pass\n",
		"tasks/fix-login-bug/task.toml":         "[task]\nname = \"my-org/fix-login-bug\"\n",
		"tasks/fix-login-bug/instruction.md":    "Fix it.",
		"tasks/fix-login-bug/tests/test.sh":     "#!/bin/sh\n",
		"tasks/unlisted/task.toml":              "[task]\nname = \"unlisted\"\n",
		"tasks/unlisted/environment/Dockerfile": "FROM alpine\n",
	})

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{dir}
		err := RunHarborDatasetPublish(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "already-published")
	})

	plan, err := planHarborDataset(dir, "")
	require.NoError(t, err)
	assert.Len(t, plan.Warnings, 4, "org prefix of the dataset, of a task, ignored digests, and dataset files")
}

func TestRunHarborDatasetUploadGet(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		updated := time.Date(2026, 11, 23, 7, 33, 4, 0, time.UTC)
		tm.harbor.EXPECT().GetDatasetUpload("checkout-ops", "e163bfe3-eef1-435a-b1bd-59e18927a97c").Return(&do.HarborDatasetUpload{
			UUID: "e163bfe3-eef1-435a-b1bd-59e18927a97c", Status: do.HarborDatasetValidating, UpdatedAt: &updated,
		}, nil)
		config.Args = []string{"checkout-ops", "e163bfe3-eef1-435a-b1bd-59e18927a97c"}
		require.NoError(t, RunHarborDatasetUploadGet(config))
	})
}

func TestHarborDatasetWaitText(t *testing.T) {
	text := harborDatasetWaitText("checkout-ops", &do.HarborDatasetUpload{
		UUID: "e163bfe3-eef1-435a-b1bd-59e18927a97c", Status: do.HarborDatasetValidating,
	}, 4*time.Minute+12*time.Second)
	assert.Equal(t, "Validating checkout-ops  [------------=====---]  4m12s", text)
}

func TestHarborDatasetUploadTable(t *testing.T) {
	started := time.Date(2026, 12, 4, 5, 20, 11, 0, time.UTC)
	text := harborDatasetUploadTable("demo-game-launch-shahid", "d3f14470-654d-42ce-81a4-860dbf29dda8", started, ui.Env{})
	assert.Equal(t, strings.Join([]string{
		"Name                     UUID                                  Time",
		"demo-game-launch-shahid  d3f14470-654d-42ce-81a4-860dbf29dda8  2026-12-04T05:20:11Z",
		"",
	}, "\n"), text)

	boxed := harborDatasetUploadTable("game-launch-cli-check", "c1d78031-1f55-4b41-a12a-b8c96e427fc9", started, ui.Env{DataTTY: true})
	assert.Contains(t, boxed, "╭")
	assert.Contains(t, boxed, "│ Name")
	assert.Contains(t, boxed, "│ game-launch-cli-check │ c1d78031-1f55-4b41-a12a-b8c96e427fc9 │")
	assert.Contains(t, boxed, "╰")
}

func TestHarborDownloadText(t *testing.T) {
	assert.Equal(t, "Downloading game-launch  [=====---------------]  0s",
		harborDownloadText("game-launch", 0))
	assert.Equal(t, "Downloading game-launch  [----------=====-----]  10s",
		harborDownloadText("game-launch", 10*time.Second))
}

func TestHarborProgressBar(t *testing.T) {
	assert.Equal(t, "[=====---------------]", harborProgressBar(0))
	assert.Equal(t, "[=====---------------]", harborProgressBar(20*time.Second))
	assert.Equal(t, "[----------=====-----]", harborProgressBar(10*time.Second))
}

func TestRunHarborDatasetGet(t *testing.T) {
	created := time.Date(2026, 12, 1, 19, 18, 59, 0, time.UTC)
	updated := created.Add(time.Hour)

	t.Run("text shows the task count, not the task names", func(t *testing.T) {
		withHarborOutput(t, "text")
		var buf bytes.Buffer
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().GetDataset("uat-basic").Return(&do.HarborDataset{
				UUID: "ds-1", Name: "uat-basic", Status: do.HarborDatasetReady, Digest: "sha256:abc",
				CreatedAt: &created, UpdatedAt: &updated,
				Tasks: []do.HarborDatasetTask{
					{Name: "fix-login-bug", Digest: "sha256:one", SizeBytes: 1200},
					{Name: "add-pagination", Digest: "sha256:two", SizeBytes: 800},
				},
			}, nil)
			config.Out = &buf
			config.Args = []string{"uat-basic"}
			require.NoError(t, RunHarborDatasetGet(config))
		})
		text := buf.String()
		assert.Contains(t, text, "uat-basic")
		assert.Contains(t, text, "2026-12-01T19:18:59Z")
		assert.Contains(t, text, "ds-1")
		assert.Contains(t, text, "Task Count")
		assert.Regexp(t, `(?m)uat-basic\s+ready\s+2\s`, text)
		assert.NotContains(t, text, "fix-login-bug")
		assert.NotContains(t, text, "add-pagination")
		assert.NotContains(t, text, "sha256:one")
	})

	t.Run("a large dataset shows one count, not one line per task", func(t *testing.T) {
		withHarborOutput(t, "text")
		var buf bytes.Buffer
		tasks := make([]do.HarborDatasetTask, 100)
		for i := range tasks {
			tasks[i] = do.HarborDatasetTask{Name: fmt.Sprintf("bench-task-%03d", i)}
		}
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().GetDataset("benchmark").Return(&do.HarborDataset{
				Name: "benchmark", Status: do.HarborDatasetReady, Tasks: tasks,
			}, nil)
			config.Out = &buf
			config.Args = []string{"benchmark"}
			require.NoError(t, RunHarborDatasetGet(config))
		})
		text := buf.String()
		assert.Contains(t, text, "Task Count")
		assert.Regexp(t, `(?m)benchmark\s+ready\s+100\s`, text)
		assert.NotContains(t, text, "bench-task-000")
		assert.NotContains(t, text, "bench-task-099")
		assert.Less(t, strings.Count(text, "\n"), 15, "the summary card stays short")
	})

	t.Run("text with no tasks shows a count of zero", func(t *testing.T) {
		withHarborOutput(t, "text")
		var buf bytes.Buffer
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().GetDataset("empty").Return(&do.HarborDataset{
				Name: "empty", Status: do.HarborDatasetReady,
			}, nil)
			config.Out = &buf
			config.Args = []string{"empty"}
			require.NoError(t, RunHarborDatasetGet(config))
		})
		text := buf.String()
		assert.Contains(t, text, "empty")
		assert.Contains(t, text, "Task Count")
		assert.Regexp(t, `(?m)empty\s+ready\s+0\s`, text)
		assert.NotContains(t, text, "sha256:")
	})

	t.Run("json stays the dataset object", func(t *testing.T) {
		withHarborOutput(t, "json")
		var buf bytes.Buffer
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().GetDataset("uat-basic").Return(&do.HarborDataset{
				Name: "uat-basic",
				Tasks: []do.HarborDatasetTask{
					{Name: "fix-login-bug"},
					{Name: "add-pagination"},
				},
			}, nil)
			config.Out = &buf
			config.Args = []string{"uat-basic"}
			require.NoError(t, RunHarborDatasetGet(config))
		})
		var got do.HarborDataset
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		assert.Equal(t, "uat-basic", got.Name)
		require.Len(t, got.Tasks, 2)
		assert.Equal(t, "fix-login-bug", got.Tasks[0].Name)
		assert.Equal(t, "add-pagination", got.Tasks[1].Name)
	})

	t.Run("format selects summary columns", func(t *testing.T) {
		withHarborOutput(t, "text")
		var buf bytes.Buffer
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().GetDataset("uat-basic").Return(&do.HarborDataset{
				Name:  "uat-basic",
				Tasks: []do.HarborDatasetTask{{Name: "fix-login-bug"}},
			}, nil)
			config.Out = &buf
			config.Args = []string{"uat-basic"}
			config.Doit.Set(config.NS, doctl.ArgFormat, "Name")
			config.Doit.Set(config.NS, doctl.ArgNoHeader, true)
			require.NoError(t, RunHarborDatasetGet(config))
		})
		assert.Equal(t, "uat-basic\n", buf.String())
	})
}

func TestRunHarborDatasetList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.harbor.EXPECT().ListDatasets("bugs").Return([]do.HarborDataset{{Name: "backend-bugs"}}, nil)
		config.Doit.Set(config.NS, doctl.ArgHarborQuery, " bugs ")
		require.NoError(t, RunHarborDatasetList(config))
	})

	t.Run("ready datasets show the task count and leave names and digest out", func(t *testing.T) {
		withHarborOutput(t, "text")
		var buf bytes.Buffer
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().ListDatasets("").Return([]do.HarborDataset{{
				UUID: "ds-1", Name: "game-launch", Status: do.HarborDatasetReady,
				Digest: "sha256:" + strings.Repeat("ab", 32),
			}}, nil)
			tm.harbor.EXPECT().GetDataset("game-launch").Return(&do.HarborDataset{
				Name: "game-launch",
				Tasks: []do.HarborDatasetTask{
					{Name: "demo/gta6-players"},
					{Name: "demo/launch-day"},
				},
			}, nil)
			config.Out = &buf
			require.NoError(t, RunHarborDatasetList(config))
		})
		text := buf.String()
		assert.Contains(t, text, "Task Count")
		assert.Regexp(t, `game-launch\s+ready\s+2\s`, text)
		assert.NotContains(t, text, "demo/gta6-players")
		assert.NotContains(t, text, "sha256:")
	})

	t.Run("a terminal shows names one per line only when --format asks for Tasks", func(t *testing.T) {
		withHarborOutput(t, "text")
		var buf bytes.Buffer
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().ListDatasets("").Return([]do.HarborDataset{
				{Name: "game-launch", Status: do.HarborDatasetReady},
				{Name: "other", Status: do.HarborDatasetReady},
			}, nil)
			tm.harbor.EXPECT().GetDataset("game-launch").Return(&do.HarborDataset{
				Name: "game-launch",
				Tasks: []do.HarborDatasetTask{
					{Name: "demo/gta6-players"},
					{Name: "demo/launch-day"},
				},
			}, nil)
			tm.harbor.EXPECT().GetDataset("other").Return(&do.HarborDataset{
				Name:  "other",
				Tasks: []do.HarborDatasetTask{{Name: "solo"}},
			}, nil)
			config.Out = &buf
			config.UI.DataTTY = true
			config.Doit.Set(config.NS, doctl.ArgFormat, "Name,Status,Tasks")
			require.NoError(t, RunHarborDatasetList(config))
		})
		text := buf.String()
		assert.Contains(t, text, "│ demo/gta6-players")
		assert.Contains(t, text, "│ demo/launch-day")
		assert.Contains(t, text, "├")
		assert.NotContains(t, text, "demo/gta6-players, demo/launch-day")
	})
}

func TestWriteHarborDatasetTable(t *testing.T) {
	var buf bytes.Buffer
	err := displayers.WriteHarborDatasetTable(&buf, []do.HarborDataset{
		{Name: "game-launch", Tasks: []do.HarborDatasetTask{{Name: "demo/gta6-players"}, {Name: "demo/launch-day"}}},
		{Name: "other", Tasks: []do.HarborDatasetTask{{Name: "solo"}}},
	}, false, "Name,Tasks", ui.Env{DataTTY: true})
	require.NoError(t, err)
	assert.Equal(t, strings.Join([]string{
		"╭─────────────┬───────────────────╮",
		"│ Name        │ Tasks             │",
		"├─────────────┼───────────────────┤",
		"│ game-launch │ demo/gta6-players │",
		"│             │ demo/launch-day   │",
		"├─────────────┼───────────────────┤",
		"│ other       │ solo              │",
		"╰─────────────┴───────────────────╯",
		"",
	}, "\n"), buf.String())
}

func TestWriteHarborDatasetTableWrapsError(t *testing.T) {
	long := "tasks/task-scaleai-check/task.toml: verifier.env.EVAL_API_KEY looks like a credential; tasks must not carry secrets, the platform supplies credentials at run time (and 1 more error)"
	var buf bytes.Buffer
	err := displayers.WriteHarborDatasetTable(&buf, []do.HarborDataset{
		{Name: "fso785-scaleai-badkey", Status: "failed", Error: long},
		{Name: "fso785-scaleai", Status: "ready", Tasks: []do.HarborDatasetTask{{Name: "task-scaleai-check"}}},
	}, false, "Name,Status,Error", ui.Env{DataTTY: true, DataWidth: 120})
	require.NoError(t, err)
	text := buf.String()
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	require.GreaterOrEqual(t, len(lines), 6)
	width := ansi.StringWidth(lines[0])
	for _, line := range lines {
		assert.Equal(t, width, ansi.StringWidth(line), line)
		assert.LessOrEqual(t, ansi.StringWidth(line), 120)
	}
	assert.NotContains(t, text, long, "the error continues on the next line instead of widening the row")
	assert.Contains(t, text, "EVAL_API_KEY")
	assert.Contains(t, text, "and 1 more error")
	assert.Contains(t, text, "fso785-scaleai-badkey")
	assert.Contains(t, text, "│ ready")
}

func TestHarborDatasetStatusColor(t *testing.T) {
	var buf bytes.Buffer
	env := ui.Detect(io.Discard, io.Discard, ui.WithProfile(termenv.TrueColor))
	env.DataTTY = true
	err := displayers.WriteHarborDatasetTable(&buf, []do.HarborDataset{
		{Name: "ok", Status: "ready"},
		{Name: "bad", Status: "failed"},
		{Name: "mid", Status: "partially_successful"},
	}, false, "Name,Status", env)
	require.NoError(t, err)
	text := buf.String()
	assert.Contains(t, text, env.SprintTone(ui.ToneSuccess, "ready"))
	assert.Contains(t, text, env.SprintTone(ui.ToneError, "failed"))
	assert.Contains(t, text, env.SprintTone(ui.TonePending, "partially_successful"))
}

func TestRunHarborDatasetListAndGetShowFailedError(t *testing.T) {
	findings := []do.HarborLintFinding{{
		Severity: "error",
		Rule:     "dataset-name",
		File:     "dataset.toml",
		Message:  "name is required",
	}}
	failed := do.HarborDataset{
		Name:     "broken",
		Status:   do.HarborDatasetFailed,
		Digest:   "sha256:bad",
		Error:    "dataset.toml: name is required",
		Findings: findings,
	}
	ready := do.HarborDataset{
		Name:   "ready-one",
		Status: do.HarborDatasetReady,
		Digest: "sha256:ok",
		Tasks:  []do.HarborDatasetTask{{Name: "fix-login"}},
		Error:  "not shown on a ready dataset",
	}

	t.Run("list", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			var buf bytes.Buffer
			config.Out = &buf
			tm.harbor.EXPECT().ListDatasets("").Return([]do.HarborDataset{failed, ready}, nil)

			require.NoError(t, RunHarborDatasetList(config))

			out := buf.String()
			assert.Contains(t, out, "dataset.toml: name is required")
			assert.NotContains(t, out, "not shown on a ready dataset")
			assert.NotContains(t, out, "Findings for", "list text does not print findings")
		})
	})

	t.Run("get", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			var buf bytes.Buffer
			config.Out = &buf
			config.Args = []string{"broken"}
			got := failed
			tm.harbor.EXPECT().GetDataset("broken").Return(&got, nil)

			require.NoError(t, RunHarborDatasetGet(config))

			out := buf.String()
			assert.Contains(t, out, "dataset.toml: name is required")
			assert.Contains(t, out, "Findings for broken:")
			assert.Contains(t, out, "dataset-name")
			assert.Contains(t, out, "dataset.toml")
			assert.Contains(t, out, "name is required")
		})
	})

	t.Run("get json includes error and findings without the findings table", func(t *testing.T) {
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			var buf bytes.Buffer
			config.Out = &buf
			withHarborOutput(t, "json")
			config.Args = []string{"broken"}
			got := failed
			tm.harbor.EXPECT().GetDataset("broken").Return(&got, nil)

			require.NoError(t, RunHarborDatasetGet(config))

			assert.NotContains(t, buf.String(), "Findings for")
			var decoded do.HarborDataset
			require.NoError(t, json.Unmarshal(buf.Bytes(), &decoded))
			assert.Equal(t, "dataset.toml: name is required", decoded.Error)
			require.Len(t, decoded.Findings, 1)
			assert.Equal(t, "dataset-name", decoded.Findings[0].Rule)
		})
	})
}

func TestSortHarborDatasetsNewestFirst(t *testing.T) {
	createdOld := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	createdNew := time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)
	updated := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	published := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	datasets := []do.HarborDataset{
		{Name: "b", CreatedAt: &createdOld},
		{Name: "a", CreatedAt: &createdOld},
		{Name: "new", CreatedAt: &createdNew},
		{Name: "fallback-updated", UpdatedAt: &updated},
		{Name: "fallback-published", PublishedAt: &published},
		{Name: "undated"},
	}

	sortHarborDatasetsNewestFirst(datasets)

	names := make([]string, len(datasets))
	for i, d := range datasets {
		names[i] = d.Name
	}
	assert.Equal(t, []string{"new", "fallback-updated", "a", "b", "fallback-published", "undated"}, names)
}

func TestRunHarborDatasetListFillsReadyTasksAndSorts(t *testing.T) {
	older := time.Date(2026, 11, 23, 11, 22, 52, 0, time.UTC)
	newer := time.Date(2026, 12, 2, 8, 22, 20, 0, time.UTC)
	mid := time.Date(2026, 12, 1, 16, 2, 45, 0, time.UTC)

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var buf bytes.Buffer
		config.Out = &buf
		prev := Output
		Output = "json"
		t.Cleanup(func() { Output = prev })

		tm.harbor.EXPECT().ListDatasets("").Return([]do.HarborDataset{
			{UUID: "old", Name: "broken-count", Status: do.HarborDatasetFailed, CreatedAt: &older},
			{UUID: "mid", Name: "fso847", Status: do.HarborDatasetReady, CreatedAt: &mid},
			{UUID: "new", Name: "spaces-key", Status: do.HarborDatasetReady, CreatedAt: &newer},
		}, nil)
		tm.harbor.EXPECT().GetDataset("fso847").Return(&do.HarborDataset{
			UUID: "mid", Name: "fso847", Status: do.HarborDatasetReady,
			Tasks: []do.HarborDatasetTask{{Name: "a"}, {Name: "b"}, {Name: "c"}, {Name: "d"}, {Name: "e"}},
		}, nil)
		tm.harbor.EXPECT().GetDataset("spaces-key").Return(&do.HarborDataset{
			UUID: "new", Name: "spaces-key", Status: do.HarborDatasetReady,
			Tasks: []do.HarborDatasetTask{{Name: "only"}},
		}, nil)

		require.NoError(t, RunHarborDatasetList(config))

		var got []do.HarborDataset
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		require.Len(t, got, 3)
		assert.Equal(t, []string{"spaces-key", "fso847", "broken-count"}, []string{got[0].Name, got[1].Name, got[2].Name})
		assert.Len(t, got[0].Tasks, 1)
		assert.Len(t, got[1].Tasks, 5)
		assert.Empty(t, got[2].Tasks)
	})
}

func TestFillHarborDatasetTasks(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.harbor.EXPECT().GetDataset("ready").Return(&do.HarborDataset{
			UUID: "ready-1", Tasks: []do.HarborDatasetTask{{Name: "one"}},
		}, nil)
		tm.harbor.EXPECT().GetDataset("again").Return(nil, errors.New("boom"))
		tm.harbor.EXPECT().GetDataset("other-version").Return(&do.HarborDataset{
			UUID: "server", Tasks: []do.HarborDatasetTask{{Name: "nope"}},
		}, nil)
		tm.harbor.EXPECT().GetDataset("empty").Return(&do.HarborDataset{UUID: "empty-1"}, nil)

		datasets := []do.HarborDataset{
			{Name: "failed", Status: do.HarborDatasetFailed},
			{UUID: "ready-1", Name: "ready", Status: do.HarborDatasetReady},
			{UUID: "ready-1", Name: "ready", Status: do.HarborDatasetReady},
			{Name: "again", Status: do.HarborDatasetReady},
			{UUID: "row", Name: "other-version", Status: do.HarborDatasetReady},
			{UUID: "empty-1", Name: "empty", Status: do.HarborDatasetReady},
		}
		fillHarborDatasetTasks(config, datasets)

		assert.Nil(t, datasets[0].Tasks, "failed rows are not looked up")
		assert.Len(t, datasets[1].Tasks, 1)
		assert.Len(t, datasets[2].Tasks, 1, "a second row of the same version reuses the lookup")
		assert.Nil(t, datasets[3].Tasks, "a failed lookup stays unknown")
		assert.Nil(t, datasets[4].Tasks, "a different version stays unknown")
		assert.NotNil(t, datasets[5].Tasks, "a successful lookup with no tasks is a known zero")
		assert.Empty(t, datasets[5].Tasks)
	})
}

func TestRunHarborDatasetListContinuesWhenTaskLookupFails(t *testing.T) {
	created := time.Date(2026, 12, 2, 8, 22, 20, 0, time.UTC)
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		var buf bytes.Buffer
		config.Out = &buf
		prev := Output
		Output = "json"
		t.Cleanup(func() { Output = prev })

		tm.harbor.EXPECT().ListDatasets("").Return([]do.HarborDataset{
			{UUID: "ready", Name: "ready-one", Status: do.HarborDatasetReady, CreatedAt: &created},
		}, nil)
		tm.harbor.EXPECT().GetDataset("ready-one").Return(nil, errors.New("boom"))

		require.NoError(t, RunHarborDatasetList(config))

		var got []do.HarborDataset
		require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
		require.Len(t, got, 1)
		assert.Equal(t, "ready-one", got[0].Name)
		assert.Empty(t, got[0].Tasks)
	})
}

func TestRunHarborDatasetDownload(t *testing.T) {
	plan, err := planHarborDataset(basicHarborDataset(t), "")
	require.NoError(t, err)
	arch, err := packHarborDataset(plan)
	require.NoError(t, err)
	t.Cleanup(arch.Close)
	blob, err := os.ReadFile(arch.Path)
	require.NoError(t, err)

	storage := newFakeHarborStorage(t)
	storage.files["/archive"] = blob

	t.Run("unpacks and checks the archive digest", func(t *testing.T) {
		out := t.TempDir()
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().GetDataset("backend-bugs").Return(&do.HarborDataset{Name: "backend-bugs", Digest: arch.Digest, SizeBytes: arch.Size}, nil)
			tm.harbor.EXPECT().GetDatasetArchive("backend-bugs").Return(&do.HarborPresignedURL{URL: storage.url("/archive")}, nil)
			config.Args = []string{"backend-bugs"}
			config.Doit.Set(config.NS, doctl.ArgHarborOut, out)
			require.NoError(t, RunHarborDatasetDownload(config))
		})
		b, err := os.ReadFile(filepath.Join(out, "backend-bugs", "dataset.toml"))
		require.NoError(t, err)
		assert.Contains(t, string(b), `name = "backend-bugs"`)
		_, err = os.Stat(filepath.Join(out, "backend-bugs", "tasks", "fix-login-bug", "task.toml"))
		require.NoError(t, err)
	})

	t.Run("refuses an archive that does not match the digest", func(t *testing.T) {
		out := t.TempDir()
		withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
			tm.harbor.EXPECT().GetDataset("backend-bugs").Return(&do.HarborDataset{Name: "backend-bugs", Digest: "sha256:" + strings.Repeat("0", 64), SizeBytes: arch.Size}, nil)
			tm.harbor.EXPECT().GetDatasetArchive("backend-bugs").Return(&do.HarborPresignedURL{URL: storage.url("/archive")}, nil)
			config.Args = []string{"backend-bugs"}
			config.Doit.Set(config.NS, doctl.ArgHarborOut, out)
			err := RunHarborDatasetDownload(config)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "checksum mismatch")
		})
		_, err := os.Stat(filepath.Join(out, "backend-bugs"))
		assert.True(t, os.IsNotExist(err))
	})
}

func TestRunHarborJobList(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.harbor.EXPECT().ListJobs("running").Return([]do.HarborJob{{JobUUID: "job-1", Name: "nightly", Status: do.HarborJobRunning, NTrials: 2, NCompleted: 1}}, nil)
		config.Doit.Set(config.NS, doctl.ArgHarborStatus, " running ")
		require.NoError(t, RunHarborJobList(config))
	})

	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Doit.Set(config.NS, doctl.ArgHarborStatus, "done")
		err := RunHarborJobList(config)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "unknown job status")
	})
}

func TestRunHarborJobDelete(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.harbor.EXPECT().DeleteJob("job-1").Return(nil)
		config.Args = []string{"job-1"}
		config.Doit.Set(config.NS, doctl.ArgForce, true)
		require.NoError(t, RunHarborJobDelete(config))
	})
}

func TestRunHarborJobSummary(t *testing.T) {
	const uuid = "3f2a5c1e-9b7d-4c6a-8e1f-2d4b6a8c0e12"
	withHarborOutput(t, "text")
	var buf bytes.Buffer
	passRate, meanReward := 0.6, 0.6
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.harbor.EXPECT().GetJobSummary(uuid, "", 1.0).Return(&do.HarborJobSummary{
			JobUUID: uuid, Status: "running",
			Candidates: []do.HarborCandidateSummary{{
				AgentName: "codex", AgentVersion: "1.0.0", ModelName: "model-a",
				NTrials: 3, NScored: 3, PassRate: &passRate,
				PassAtK:    map[string]float64{"1": 0.6, "3": 0.7},
				MeanReward: &meanReward,
			}},
		}, nil)
		config.Doit.Set(config.NS, doctl.ArgHarborPassThreshold, 1.0)
		config.Out = &buf
		config.Args = []string{uuid}
		require.NoError(t, RunHarborJobSummary(config))
	})
	text := buf.String()
	assert.Contains(t, text, "codex/1.0.0/model-a")
	assert.Contains(t, text, "0.600")
	assert.Contains(t, text, "1:0.60 3:0.70")
	assert.Contains(t, text, "Mean Reward")
}

func TestRunHarborJobSummaryPassesFlags(t *testing.T) {
	const uuid = "3f2a5c1e-9b7d-4c6a-8e1f-2d4b6a8c0e12"
	withHarborOutput(t, "json")
	var buf bytes.Buffer
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		tm.harbor.EXPECT().GetJobSummary(uuid, "accuracy", 0.5).Return(&do.HarborJobSummary{
			JobUUID: uuid, Status: "successful", PrimaryRewardKey: "accuracy",
		}, nil)
		config.Doit.Set(config.NS, doctl.ArgHarborRewardKey, "accuracy")
		config.Doit.Set(config.NS, doctl.ArgHarborPassThreshold, 0.5)
		config.Out = &buf
		config.Args = []string{uuid}
		require.NoError(t, RunHarborJobSummary(config))
	})
	var got do.HarborJobSummary
	require.NoError(t, json.Unmarshal(buf.Bytes(), &got))
	assert.Equal(t, "accuracy", got.PrimaryRewardKey)
}

func TestRunHarborJobSummaryRequiresOneArg(t *testing.T) {
	withTestClient(t, func(config *CmdConfig, tm *tcMocks) {
		config.Args = []string{}
		assert.Error(t, RunHarborJobSummary(config))
	})
}

func TestHarborSafePath(t *testing.T) {
	dir := t.TempDir()
	for _, bad := range []string{"", ".", "..", "../x", "/etc/passwd", "a/../../x"} {
		_, err := harborSafePath(dir, bad)
		assert.Error(t, err, bad)
	}
	got, err := harborSafePath(dir, "a/b/../c")
	require.NoError(t, err)
	assert.Equal(t, filepath.Join(dir, "a", "c"), filepath.Clean(got))
}

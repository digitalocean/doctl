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
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/digitalocean/godo"
)

//go:generate go run go.uber.org/mock/mockgen -source ask.go -package=mocks -destination mocks/AskService.go AskService

// AskPath is the doctl-ask endpoint, relative to the API base URL. The other
// modes are served below it.
const AskPath = "v2/ask"

// AskMode selects the endpoint, and with it the service's prompt and the
// shape of the answer.
type AskMode string

// Modes of the doctl-ask service. Explain streams prose; the others answer
// with one plan event.
const (
	AskModeAsk     AskMode = "ask"
	AskModeExplain AskMode = "explain"
	AskModeSuggest AskMode = "suggest"
	AskModePropose AskMode = "propose"
	// AskModeInference plans the scripted serverless inference setup:
	// workspace, model, API key, then a first request.
	AskModeInference AskMode = "inference"
)

// Event types sent by the doctl ask service.
const (
	AskEventStatus = "status"
	AskEventDelta  = "delta"
	AskEventPlan   = "plan"
	AskEventDone   = "done"
	AskEventError  = "error"

	// A structured answer streams its parts as the service checks them, then
	// sends the whole plan in a plan event.
	AskEventAnswer    = "answer"
	AskEventParameter = "parameter"
	AskEventStep      = "step"
	AskEventNote      = "note"
)

// AskRequest is everything sent with one question. The service keeps nothing
// between requests, so each one carries its own context.
type AskRequest struct {
	Question string `json:"question"`
	// Output is the error or log to explain. Only the explain mode reads it.
	Output string `json:"output,omitempty"`
	// History is the user's most recent doctl commands, oldest first.
	History []AskHistoryEntry `json:"history,omitempty"`
	// HistoryVerified is set whenever History is sent. It is false when the
	// local history file was changed outside doctl.
	HistoryVerified *bool `json:"history_verified,omitempty"`
	// Lookups are slugs valid for the user's account, keyed by "regions",
	// "sizes", and "images".
	Lookups map[string][]string `json:"lookups,omitempty"`
}

// AskHistoryEntry is one recorded doctl command, already redacted.
type AskHistoryEntry struct {
	Command  string `json:"command"`
	ExitCode int    `json:"exit_code"`
	Error    string `json:"error,omitempty"`
	// Status is the API status code of the failure, and Hint the next step
	// doctl suggested for it.
	Status int       `json:"status,omitempty"`
	Hint   string    `json:"hint,omitempty"`
	RanAt  time.Time `json:"ran_at"`
}

// AskPlan is the structured answer of the ask, suggest, propose, and
// inference modes. Fields are only added within a Version, so unknown ones
// are ignored.
type AskPlan struct {
	Version int           `json:"version"`
	Answer  string        `json:"answer,omitempty"`
	Steps   []AskPlanStep `json:"steps"`
	Notes   []string      `json:"notes,omitempty"`
	// Parameters are the values the inference mode filled in and carries
	// from step to step, such as the workspace and the model.
	Parameters []AskPlanParameter `json:"parameters,omitempty"`
	Summary    AskPlanSummary     `json:"summary"`
}

// AskPlanSummary counts a plan's steps by the risk the service gave them.
type AskPlanSummary struct {
	Steps   int            `json:"steps"`
	MaxRisk string         `json:"max_risk,omitempty"`
	Counts  map[string]int `json:"counts,omitempty"`
}

// AskPlanParameter is one value a plan carries between its steps.
type AskPlanParameter struct {
	Name  string `json:"name"`
	Value string `json:"value"`
	// Source says where the value came from, for example "from your
	// question" or "the default".
	Source string `json:"source,omitempty"`
}

// Kinds of plan step.
const (
	AskStepDoctl = "doctl"
	// AskStepHTTP is a request to a DigitalOcean API, for a step doctl has no
	// command for.
	AskStepHTTP = "http"
)

// AskPlanStep is one invocation the service proposes, classified by the
// service.
type AskPlanStep struct {
	// Index is the step's 1-based position in the plan.
	Index   int    `json:"index,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Command string `json:"command"`
	// Argv is Command split into words, with quotes removed and nothing
	// expanded.
	Argv        []string `json:"argv,omitempty"`
	Description string   `json:"description,omitempty"`
	Rationale   string   `json:"rationale,omitempty"`
	// Placeholders are values such as <droplet-id> to fill in first.
	Placeholders []string `json:"placeholders,omitempty"`
	// Risk is "read-only", "mutating", or "destructive".
	Risk string `json:"risk"`
	// RiskSource says how the service decided Risk: "catalog" (the API
	// operation's tool annotations), "rule" (the command's name or the
	// request's method), or "model".
	RiskSource string `json:"risk_source,omitempty"`
	// Idempotent is set when Risk came from the catalog.
	Idempotent *bool `json:"idempotent,omitempty"`
	// Warning is shown with the step, for example before a destructive one.
	Warning string `json:"warning,omitempty"`
}

// AskService sends a request to one mode of the doctl-ask service and streams
// the answer.
type AskService interface {
	Ask(ctx context.Context, mode AskMode, req AskRequest) (*AskStream, error)
}

type askService struct {
	client *godo.Client
	url    string
}

var _ AskService = &askService{}

// NewAskService builds an AskService. url overrides the ask endpoint, and the
// other modes are resolved below it; when empty, AskPath is resolved against
// the client's base URL.
func NewAskService(client *godo.Client, url string) AskService {
	if url == "" {
		url = AskPath
	}
	return &askService{client: client, url: strings.TrimRight(url, "/")}
}

func (s *askService) modeURL(mode AskMode) string {
	if mode == AskModeAsk || mode == "" {
		return s.url
	}
	return s.url + "/" + string(mode)
}

// AskError is a request the service refused before streaming began.
type AskError struct {
	StatusCode int
	// ID is the service's error code, for example "busy" or "timeout".
	ID      string
	Message string
	// RetryAfter is zero when the service did not suggest a wait.
	RetryAfter time.Duration
}

func (e *AskError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("doctl ask returned %d", e.StatusCode)
}

func (s *askService) Ask(ctx context.Context, mode AskMode, body AskRequest) (*AskStream, error) {
	req, err := s.client.NewRequest(ctx, http.MethodPost, s.modeURL(mode), body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "text/event-stream")

	resp, err := s.client.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, newAskError(resp)
	}
	return NewAskStream(resp.Body), nil
}

func newAskError(resp *http.Response) *AskError {
	e := &AskError{StatusCode: resp.StatusCode}
	if secs, err := strconv.Atoi(strings.TrimSpace(resp.Header.Get("Retry-After"))); err == nil && secs > 0 {
		e.RetryAfter = time.Duration(secs) * time.Second
	}

	var body struct {
		ID      string `json:"id"`
		Message string `json:"message"`
	}
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if json.Unmarshal(data, &body) == nil {
		e.ID, e.Message = body.ID, body.Message
	}
	return e
}

// AskEvent is one event of a streamed answer. Which fields are set depends on
// Type.
type AskEvent struct {
	Type string `json:"-"`
	// State is set on status events: "thinking" or "searching".
	State string `json:"state,omitempty"`
	// Text is set on delta, answer, and note events.
	Text string `json:"text,omitempty"`
	// FinishReason is set on done events: "stop", "length", or "refused".
	FinishReason string `json:"finish_reason,omitempty"`
	// Code and Message are set on error events.
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	// Plan is set on plan events.
	Plan *AskPlan `json:"-"`
	// Step is set on step events.
	Step *AskPlanStep `json:"-"`
	// Parameter is set on parameter events.
	Parameter *AskPlanParameter `json:"-"`
}

// AskStream reads the Server-Sent Events of a streamed answer.
type AskStream struct {
	body    io.ReadCloser
	scanner *bufio.Scanner
}

// NewAskStream reads events from body, which the stream closes.
func NewAskStream(body io.ReadCloser) *AskStream {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	return &AskStream{body: body, scanner: sc}
}

// Next returns the next event, or io.EOF when the stream ends.
func (s *AskStream) Next() (AskEvent, error) {
	var (
		name string
		data strings.Builder
	)
	for s.scanner.Scan() {
		line := s.scanner.Text()
		switch {
		case line == "":
			if name == "" && data.Len() == 0 {
				continue
			}
			return parseAskEvent(name, data.String())
		case strings.HasPrefix(line, ":"):
		case strings.HasPrefix(line, "event:"):
			name = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		}
	}
	if err := s.scanner.Err(); err != nil {
		return AskEvent{}, err
	}
	if name != "" || data.Len() > 0 {
		return parseAskEvent(name, data.String())
	}
	return AskEvent{}, io.EOF
}

func parseAskEvent(name, data string) (AskEvent, error) {
	ev := AskEvent{}
	var into any
	switch name {
	case AskEventPlan:
		ev.Plan = &AskPlan{}
		into = ev.Plan
	case AskEventStep:
		ev.Step = &AskPlanStep{}
		into = ev.Step
	case AskEventParameter:
		ev.Parameter = &AskPlanParameter{}
		into = ev.Parameter
	}
	if into != nil {
		if err := json.Unmarshal([]byte(data), into); err != nil {
			return AskEvent{}, fmt.Errorf("decoding %q event: %w", name, err)
		}
		ev.Type = name
		return ev, nil
	}
	if data != "" {
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			return AskEvent{}, fmt.Errorf("decoding %q event: %w", name, err)
		}
	}
	ev.Type = name
	if ev.Type == "" {
		return AskEvent{}, errors.New("received an event without a type")
	}
	return ev, nil
}

// Close releases the connection.
func (s *AskStream) Close() error {
	return s.body.Close()
}

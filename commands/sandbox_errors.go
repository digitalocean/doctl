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
	"errors"
	"net/http"
	"strings"

	"github.com/digitalocean/godo"
)

// sandboxPrettyError is a user-facing sandbox CLI error. It implements
// StructuredError so checkErr renders Title/Reason/status/next-step like
// agentPrettyError, and so 401/403 policy failures do not inherit the global
// "run doctl auth …" hints from errorCodeTable.
type sandboxPrettyError struct {
	title  string
	reason string
	status int
	tips   []string
	cause  error
}

func (e *sandboxPrettyError) Error() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.reason) != "" {
		return e.reason
	}
	if e.cause != nil {
		return e.cause.Error()
	}
	return e.title
}

func (e *sandboxPrettyError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.cause
}

func (e *sandboxPrettyError) Title() string {
	if e == nil {
		return ""
	}
	if title := strings.TrimSpace(e.title); title != "" {
		return title
	}
	return "Something went wrong"
}

func (e *sandboxPrettyError) Reason() string {
	if e == nil {
		return ""
	}
	reason := strings.TrimSpace(e.reason)
	if reason == "" && e.cause != nil {
		reason = strings.TrimSpace(e.cause.Error())
	}
	if reason == "" || strings.EqualFold(reason, e.Title()) {
		return ""
	}
	return reason
}

func (e *sandboxPrettyError) Status() int {
	if e == nil {
		return 0
	}
	return e.status
}

func (e *sandboxPrettyError) RequestID() string {
	if e == nil {
		return ""
	}
	return genericStructuredError{err: e.cause}.RequestID()
}

func (e *sandboxPrettyError) NextStep() string {
	if e == nil {
		return ""
	}
	parts := make([]string, 0, len(e.tips))
	for _, tip := range e.tips {
		if tip = strings.TrimSpace(tip); tip != "" {
			parts = append(parts, tip)
		}
	}
	return strings.Join(parts, "; ")
}

// beautifySandboxError rewrites sandbox API 401/403 responses whose body is a
// policy check (path, trusted IP, VPC, …) into sandboxPrettyError so checkErr
// does not suggest doctl auth login/list. Other errors pass through unchanged.
func beautifySandboxError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrExitSilently) {
		return err
	}
	var already *sandboxPrettyError
	if errors.As(err, &already) {
		return err
	}

	gerr, ok := apiError(err)
	if !ok {
		return err
	}
	status := statusFor(err)
	if status != http.StatusUnauthorized && status != http.StatusForbidden {
		return err
	}

	reason := sandboxAPIErrorMessage(gerr)
	if reason == "" {
		reason = strings.TrimSpace(err.Error())
	}
	title, tips := sandboxAuthTitleAndTips(reason, status)
	return &sandboxPrettyError{
		title:  title,
		reason: reason,
		status: status,
		tips:   tips,
		cause:  err,
	}
}

func sandboxAPIErrorMessage(gerr *godo.ErrorResponse) string {
	if gerr == nil {
		return ""
	}
	if m := strings.TrimSpace(gerr.Message); m != "" {
		return m
	}
	if gerr.NestedError != nil {
		return strings.TrimSpace(gerr.NestedError.Message)
	}
	return ""
}

// sandboxAuthTitleAndTips picks the card for a sandbox 401/403. Auth hints
// stay only when the body looks like bad credentials or missing scopes.
func sandboxAuthTitleAndTips(msg string, status int) (title string, tips []string) {
	lower := strings.ToLower(strings.TrimSpace(msg))
	switch {
	case strings.Contains(lower, "outside the workspace"):
		return "Forbidden", []string{"use a path under /workspace"}
	case strings.Contains(lower, "trusted requestor ip"):
		return http.StatusText(status), []string{"your client IP is not on the trusted list for this action"}
	case strings.Contains(lower, "workspaces are not enabled"):
		return "Limited availability", []string{"request access at https://cloudsupport.digitalocean.com"}
	case sandboxLooksLikeAuthFailure(lower):
		if status == http.StatusUnauthorized {
			return "Authentication failed", []string{"run doctl auth login"}
		}
		return "Access denied", []string{"run doctl auth list"}
	case lower != "":
		// Concrete policy text with a valid token: keep the API reason, no auth tip.
		return http.StatusText(status), nil
	default:
		if status == http.StatusUnauthorized {
			return "Authentication failed", []string{"run doctl auth login"}
		}
		return "Access denied", []string{"run doctl auth list"}
	}
}

func sandboxLooksLikeAuthFailure(lower string) bool {
	if lower == "" {
		return false
	}
	for _, p := range []string{
		"token",
		"unauthorized",
		"unauthenticated",
		"authentication",
		"authenticate",
		"credentials",
		"expired",
		"scope",
		"scopes",
		"permission",
		"permissions",
		"access denied",
		"not allowed to",
		"does not have access",
		"do not have access",
	} {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

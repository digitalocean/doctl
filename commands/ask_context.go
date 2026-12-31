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
	"regexp"
	"unicode/utf8"

	"github.com/digitalocean/doctl/do"
)

// The context sent with a question is bounded so that it, the service's
// system prompt (about 1k tokens), its documentation searches (up to about
// 43k tokens), and the answer (2k tokens for explain, 4k for the plan modes)
// fit the model's 128k-token window with room to spare. At roughly 4 characters a token, the budget is about
// 12k tokens.
const askContextBudgetRunes = 48000

// Limits the service enforces on lookups, and that doctl applies first so a
// request is never rejected for them.
const (
	maxLookupValues     = 300
	maxLookupValueRunes = 64
)

var lookupSlug = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]*$`)

// minExplainOutputRunes is as far as the budget trims the output to explain,
// so the error at its end is always sent.
const minExplainOutputRunes = 2000

// fitAskRequest applies the service's limits to req, then trims it to the
// context budget: first the lookups (images, sizes, regions), then the start
// of the output to explain, and last the oldest commands of the history.
func fitAskRequest(req *do.AskRequest) {
	for kind, values := range req.Lookups {
		kept := make([]string, 0, min(len(values), maxLookupValues))
		for _, v := range values {
			if len(kept) == maxLookupValues {
				break
			}
			if utf8.RuneCountInString(v) <= maxLookupValueRunes && lookupSlug.MatchString(v) {
				kept = append(kept, v)
			}
		}
		if len(kept) == 0 {
			delete(req.Lookups, kind)
			continue
		}
		req.Lookups[kind] = kept
	}
	over := func() int { return askRequestRunes(req) - askContextBudgetRunes }
	for _, kind := range []string{"images", "sizes", "regions"} {
		if over() <= 0 {
			break
		}
		delete(req.Lookups, kind)
	}
	if len(req.Lookups) == 0 {
		req.Lookups = nil
	}
	if n := over(); n > 0 && req.Output != "" {
		keep := max(minExplainOutputRunes, utf8.RuneCountInString(req.Output)-n)
		req.Output = keepEnd(req.Output, keep)
	}
	for over() > 0 && len(req.History) > 0 {
		req.History = req.History[1:]
	}
}

// askRequestRunes estimates the size of what req adds to the model's context.
func askRequestRunes(req *do.AskRequest) int {
	n := utf8.RuneCountInString(req.Question) + utf8.RuneCountInString(req.Output)
	for _, e := range req.History {
		n += utf8.RuneCountInString(e.Command) + utf8.RuneCountInString(e.Error) + utf8.RuneCountInString(e.Hint) + 40
	}
	for _, values := range req.Lookups {
		for _, v := range values {
			n += len(v) + 3
		}
	}
	return n
}

// keepEnd returns the last n runes of s.
func keepEnd(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

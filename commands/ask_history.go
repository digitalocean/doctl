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
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/digitalocean/doctl/internal/askhistory"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

// askHistoryEnv turns recording off when set to 0, off, false, or no.
const askHistoryEnv = "DOCTL_ASK_HISTORY"

const (
	redactedArg = "<redacted>"
	// The doctl-ask service keeps at most 1,000 characters of a command and
	// of its error.
	maxHistoryCommandRunes = 1000
	maxHistoryErrorRunes   = 500
	maxHistoryHintRunes    = 200
)

// askHistoryEnabled reports whether commands are recorded for doctl ask. Never
// under go test, where commands run against the developer's own config
// directory.
func askHistoryEnabled() bool {
	if testing.Testing() {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(os.Getenv(askHistoryEnv))) {
	case "0", "off", "false", "no":
		return false
	}
	return true
}

// askHistoryPath is the history file next to the config file in use, so a
// custom --config keeps its own history.
func askHistoryPath() string {
	cfg := viper.GetString("config")
	if cfg == "" {
		cfg = filepath.Join(defaultConfigHome(), defaultConfigName)
	}
	return filepath.Join(filepath.Dir(cfg), askhistory.FileName)
}

// newAskHistoryStore signs the history with a key from the OS keychain, or
// from a key file next to the history when there is no keychain.
func newAskHistoryStore() askhistory.Store {
	path := askHistoryPath()
	return askhistory.Store{
		Path: path,
		Key:  askhistory.KeychainKey(filepath.Join(filepath.Dir(path), askhistory.KeyFileName)),
	}
}

// recordAskHistory records the command that just ran. It never fails the
// command: the history is context for doctl ask, not a log anyone relies on.
func recordAskHistory(cmd *cobra.Command, err error) {
	if !askHistoryEnabled() {
		return
	}
	e, ok := askHistoryEntry(cmd, os.Args[1:], err, time.Now())
	if !ok {
		return
	}
	_ = askHistory().Append(e)
}

// askHistoryEntry builds the redacted record of one invocation. ok is false
// for commands that are not worth recording, such as doctl ask itself.
func askHistoryEntry(cmd *cobra.Command, argv []string, err error, now time.Time) (askhistory.Entry, bool) {
	path := cmd.CommandPath()
	if path == "doctl "+askCommandName || strings.HasPrefix(path, "doctl "+askCommandName+" ") || strings.HasPrefix(path, "doctl completion") {
		return askhistory.Entry{}, false
	}

	e := askhistory.Entry{
		Command: truncateRunes(joinCommandLine(append([]string{"doctl"}, redactArgs(cmd, argv)...)), maxHistoryCommandRunes),
		RanAt:   now.UTC().Truncate(time.Second),
	}
	if err != nil {
		e.ExitCode = exitGeneralError
		if !errors.Is(err, ErrExitSilently) {
			se := resolveStructured(err)
			e.Error = truncateRunes(redactHistorySecrets(strings.TrimSpace(err.Error())), maxHistoryErrorRunes)
			e.Status = se.Status()
			e.Hint = truncateRunes(redactHistorySecrets(strings.TrimSpace(se.NextStep())), maxHistoryHintRunes)
		}
	}
	return e, true
}

// redactArgs replaces the values of flags that carry secrets, and secrets
// anywhere else in the arguments.
func redactArgs(cmd *cobra.Command, argv []string) []string {
	out := make([]string, 0, len(argv))
	for i := 0; i < len(argv); i++ {
		a := argv[i]
		switch {
		case a == "--":
			for _, rest := range argv[i:] {
				out = append(out, redactHistorySecrets(rest))
			}
			return out
		case strings.HasPrefix(a, "--"):
			name, _, hasValue := strings.Cut(a[2:], "=")
			if !sensitiveFlag(name) {
				out = append(out, redactHistorySecrets(a))
				continue
			}
			if hasValue {
				out = append(out, "--"+name+"="+redactedArg)
				continue
			}
			out = append(out, a)
			if takesValue(lookupFlag(cmd, name, "")) && i+1 < len(argv) {
				out = append(out, redactedArg)
				i++
			}
		case strings.HasPrefix(a, "-") && len(a) > 1:
			f := lookupFlag(cmd, "", a[1:2])
			if f == nil || !sensitiveFlag(f.Name) {
				out = append(out, redactHistorySecrets(a))
				continue
			}
			if len(a) > 2 {
				out = append(out, a[:2]+redactedArg)
				continue
			}
			out = append(out, a)
			if takesValue(f) && i+1 < len(argv) {
				out = append(out, redactedArg)
				i++
			}
		default:
			out = append(out, redactHistorySecrets(a))
		}
	}
	return out
}

func lookupFlag(cmd *cobra.Command, name, shorthand string) *pflag.Flag {
	for _, fs := range []*pflag.FlagSet{cmd.Flags(), cmd.InheritedFlags()} {
		if name != "" {
			if f := fs.Lookup(name); f != nil {
				return f
			}
		} else if f := fs.ShorthandLookup(shorthand); f != nil {
			return f
		}
	}
	return nil
}

// takesValue assumes an unknown flag takes a value, so its value is redacted
// rather than kept.
func takesValue(f *pflag.Flag) bool {
	return f == nil || f.NoOptDefVal == ""
}

var (
	sensitiveFlagNames = map[string]bool{
		"value": true, "env": true, "header": true, "user-data": true, "key": true,
		"api-key": true, "bgp-auth-key": true, "access-key": true, "secret-key": true,
	}
	// harmlessFlagNames contain a sensitive word but carry no secret.
	harmlessFlagNames = map[string]bool{
		"max-tokens": true, "token-name": true, "page-token": true, "token-validation-server": true,
		"from-env-file": true, "env-file": true, "user-data-file": true, "private-key-path": true,
		"secret-name": true, "secret-ref": true,
	}
	sensitiveFlagWords = []string{"token", "password", "passwd", "secret", "credential"}
)

func sensitiveFlag(name string) bool {
	name = strings.ToLower(name)
	if harmlessFlagNames[name] {
		return false
	}
	if sensitiveFlagNames[name] {
		return true
	}
	for _, w := range sensitiveFlagWords {
		if strings.Contains(name, w) {
			return true
		}
	}
	return false
}

var (
	doTokenPattern    = regexp.MustCompile(`\bdo[por]_v1_[a-f0-9]{64}\b`)
	secretAssignment  = regexp.MustCompile(`(?i)\b([a-z0-9_]*(?:password|passwd|secret|token|api_?key|access_?key)[a-z0-9_]*=)[^\s,;]+`)
	bearerCredentials = regexp.MustCompile(`(?i)(\bbearer\s+)[^\s"']+`)
)

func redactHistorySecrets(s string) string {
	s = doTokenPattern.ReplaceAllString(s, redactedArg)
	s = secretAssignment.ReplaceAllString(s, "${1}"+redactedArg)
	return bearerCredentials.ReplaceAllString(s, "${1}"+redactedArg)
}

// safeArg is what joinCommandLine leaves unquoted.
var safeArg = regexp.MustCompile(`^[A-Za-z0-9_@%+=:,./-]+$`)

// joinCommandLine renders argv as one line that splitCommandLine reads back
// to the same arguments, quoting like a POSIX shell.
func joinCommandLine(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		if safeArg.MatchString(a) {
			parts[i] = a
		} else {
			parts[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(parts, " ")
}

// splitCommandLine splits a command line into arguments the way a POSIX
// shell would, without expanding anything: single and double quotes and
// backslash escapes only.
func splitCommandLine(s string) ([]string, error) {
	var (
		args    []string
		cur     strings.Builder
		inArg   bool
		quote   rune
		escaped bool
	)
	for _, r := range s {
		switch {
		case escaped:
			cur.WriteRune(r)
			escaped = false
		case quote == '\'':
			if r == '\'' {
				quote = 0
			} else {
				cur.WriteRune(r)
			}
		case quote == '"':
			switch r {
			case '"':
				quote = 0
			case '\\':
				escaped = true
			default:
				cur.WriteRune(r)
			}
		case r == '\\':
			escaped, inArg = true, true
		case r == '\'' || r == '"':
			quote, inArg = r, true
		case r == ' ' || r == '\t' || r == '\n':
			if inArg {
				args = append(args, cur.String())
				cur.Reset()
				inArg = false
			}
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if quote != 0 || escaped {
		return nil, fmt.Errorf("unterminated quote in %q", s)
	}
	if inArg {
		args = append(args, cur.String())
	}
	return args, nil
}

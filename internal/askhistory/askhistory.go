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

// Package askhistory keeps the user's most recent doctl commands on disk, so
// doctl ask can send them as context. Entries are redacted before they are
// written; nothing leaves the machine except through doctl ask.
//
// Every entry carries an HMAC chained to the entry before it, and the file
// carries an HMAC over the whole chain. The key is kept outside the file, in
// the OS keychain when there is one. Editing, reordering, inserting, or
// removing entries by hand is detected: entries that no longer verify are
// dropped, and the history is marked unverified until it is cleared. This
// stops casual edits, not someone who can read the key.
package askhistory

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// FileName is the history file, kept next to the doctl config file.
const FileName = "ask_history.json"

// Max is how many commands are kept.
const Max = 5

const fileVersion = 1

// Entry is one recorded command.
type Entry struct {
	Command  string `json:"command"`
	ExitCode int    `json:"exit_code"`
	Error    string `json:"error,omitempty"`
	// Status is the API status code of the failure, or 0.
	Status int `json:"status,omitempty"`
	// Hint is the next step doctl suggested for the failure.
	Hint  string    `json:"hint,omitempty"`
	RanAt time.Time `json:"ran_at"`
}

// History is the result of loading the file.
type History struct {
	// Entries are the commands that verified, oldest first.
	Entries []Entry
	// Verified is false when the file was changed outside doctl since it was
	// last cleared.
	Verified bool
}

// KeySource returns the HMAC key.
type KeySource func() ([]byte, error)

// Store reads and writes the history file at Path.
type Store struct {
	Path string
	Key  KeySource
}

type record struct {
	Entry
	MAC string `json:"mac"`
}

type file struct {
	Version  int      `json:"version"`
	Tampered bool     `json:"tampered,omitempty"`
	Entries  []record `json:"entries"`
	MAC      string   `json:"mac"`
}

// Load returns the recorded commands. A missing file is an empty, verified
// history.
func (s Store) Load() (History, error) {
	h, _, err := s.load()
	return h, err
}

// load also reports whether the file existed.
func (s Store) load() (History, bool, error) {
	b, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return History{Verified: true}, false, nil
	}
	if err != nil {
		return History{}, true, err
	}

	var f file
	if err := json.Unmarshal(b, &f); err != nil || f.Version != fileVersion {
		return History{}, true, nil
	}
	key, err := s.Key()
	if err != nil {
		return History{}, true, err
	}

	// Keep the entries whose link to the one before still holds. The file MAC
	// covers the chain as a whole, so removing the newest entries or the
	// tampered mark is caught too.
	h := History{Verified: !f.Tampered && hmac.Equal([]byte(f.MAC), []byte(fileMAC(key, f)))}
	prev := ""
	for _, r := range f.Entries {
		if hmac.Equal([]byte(r.MAC), []byte(entryMAC(key, prev, r.Entry))) {
			h.Entries = append(h.Entries, r.Entry)
		} else {
			h.Verified = false
		}
		prev = r.MAC
	}
	return h, true, nil
}

// Last returns at most n of the most recent entries, oldest first.
func Last(entries []Entry, n int) []Entry {
	if n <= 0 {
		return nil
	}
	if len(entries) > n {
		return entries[len(entries)-n:]
	}
	return entries
}

// Append records e, keeping the newest Max entries. The file is replaced
// atomically so a concurrent doctl never reads half of it; when two record at
// once, one entry may be lost, which is acceptable for context.
func (s Store) Append(e Entry) error {
	key, err := s.Key()
	if err != nil {
		return err
	}
	h, existed, err := s.load()
	if err != nil {
		// An unreadable history is replaced rather than blocking every
		// command from recording.
		h = History{}
	}

	e.RanAt = e.RanAt.UTC().Truncate(time.Second)
	f := file{Version: fileVersion, Tampered: existed && !h.Verified}
	prev := ""
	for _, entry := range Last(append(h.Entries, e), Max) {
		r := record{Entry: entry, MAC: entryMAC(key, prev, entry)}
		f.Entries = append(f.Entries, r)
		prev = r.MAC
	}
	f.MAC = fileMAC(key, f)

	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(s.Path, b)
}

// Clear removes the history file, which also clears an unverified mark.
func (s Store) Clear() error {
	err := os.Remove(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

func entryMAC(key []byte, prev string, e Entry) string {
	b, _ := json.Marshal(e)
	m := hmac.New(sha256.New, key)
	m.Write([]byte("doctl-ask-history/entry/v1\x00"))
	m.Write([]byte(prev))
	m.Write([]byte{0})
	m.Write(b)
	return hex.EncodeToString(m.Sum(nil))
}

func fileMAC(key []byte, f file) string {
	macs := make([]string, len(f.Entries))
	for i, r := range f.Entries {
		macs[i] = r.MAC
	}
	m := hmac.New(sha256.New, key)
	m.Write([]byte("doctl-ask-history/file/v1\x00"))
	m.Write([]byte(strconv.Itoa(f.Version) + "\x00" + strconv.FormatBool(f.Tampered) + "\x00"))
	m.Write([]byte(strings.Join(macs, ",")))
	return hex.EncodeToString(m.Sum(nil))
}

// writeFile replaces path atomically with a file only the user can read.
func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

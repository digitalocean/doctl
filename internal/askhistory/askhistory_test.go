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

package askhistory

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func testStore(t *testing.T) Store {
	key := []byte("0123456789abcdef0123456789abcdef")
	return Store{
		Path: filepath.Join(t.TempDir(), "doctl", FileName),
		Key:  func() ([]byte, error) { return key, nil },
	}
}

func appendN(t *testing.T, s Store, n int) {
	for i := 0; i < n; i++ {
		require.NoError(t, s.Append(Entry{Command: fmt.Sprintf("doctl cmd-%d", i)}))
	}
}

func commands(entries []Entry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.Command)
	}
	return out
}

// edit rewrites the history file through f, as a user with an editor would.
func edit(t *testing.T, s Store, f func(raw map[string]any)) {
	b, err := os.ReadFile(s.Path)
	require.NoError(t, err)
	var raw map[string]any
	require.NoError(t, json.Unmarshal(b, &raw))
	f(raw)
	b, err = json.Marshal(raw)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(s.Path, b, 0o600))
}

func entriesOf(raw map[string]any) []any { return raw["entries"].([]any) }

func TestAppendKeepsNewestEntries(t *testing.T) {
	s := testStore(t)
	appendN(t, s, Max+3)

	h, err := s.Load()
	require.NoError(t, err)
	assert.True(t, h.Verified)
	require.Len(t, h.Entries, Max)
	assert.Equal(t, "doctl cmd-3", h.Entries[0].Command)
	assert.Equal(t, fmt.Sprintf("doctl cmd-%d", Max+2), h.Entries[Max-1].Command)

	info, err := os.Stat(s.Path)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

func TestLoadMissingFile(t *testing.T) {
	h, err := testStore(t).Load()
	require.NoError(t, err)
	assert.Empty(t, h.Entries)
	assert.True(t, h.Verified)
}

func TestTampering(t *testing.T) {
	tests := []struct {
		name string
		edit func(raw map[string]any)
		want []string
	}{
		{
			name: "edited command",
			edit: func(raw map[string]any) {
				entriesOf(raw)[1].(map[string]any)["command"] = "doctl compute droplet delete prod --force"
			},
			want: []string{"doctl cmd-0", "doctl cmd-2"},
		},
		{
			name: "edited exit code",
			edit: func(raw map[string]any) { entriesOf(raw)[2].(map[string]any)["exit_code"] = 1 },
			want: []string{"doctl cmd-0", "doctl cmd-1"},
		},
		{
			name: "reordered",
			edit: func(raw map[string]any) {
				e := entriesOf(raw)
				e[0], e[1] = e[1], e[0]
			},
			want: nil,
		},
		{
			name: "middle entry removed",
			edit: func(raw map[string]any) {
				e := entriesOf(raw)
				raw["entries"] = []any{e[0], e[2]}
			},
			want: []string{"doctl cmd-0"},
		},
		{
			name: "newest entry removed",
			edit: func(raw map[string]any) { raw["entries"] = entriesOf(raw)[:2] },
			want: []string{"doctl cmd-0", "doctl cmd-1"},
		},
		{
			name: "entry inserted",
			edit: func(raw map[string]any) {
				forged := map[string]any{"command": "doctl account get", "exit_code": 0, "ran_at": "2026-01-01T00:00:00Z", "mac": "00"}
				raw["entries"] = append(entriesOf(raw), forged)
			},
			want: []string{"doctl cmd-0", "doctl cmd-1", "doctl cmd-2"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore(t)
			appendN(t, s, 3)
			edit(t, s, tt.edit)

			h, err := s.Load()
			require.NoError(t, err)
			assert.False(t, h.Verified)
			assert.Equal(t, tt.want, commands(h.Entries))
		})
	}
}

func TestTamperedMarkSurvivesAppendUntilClear(t *testing.T) {
	s := testStore(t)
	appendN(t, s, 2)
	edit(t, s, func(raw map[string]any) { entriesOf(raw)[0].(map[string]any)["command"] = "doctl x" })

	require.NoError(t, s.Append(Entry{Command: "doctl account get"}))
	h, err := s.Load()
	require.NoError(t, err)
	assert.False(t, h.Verified, "a new entry does not launder an edited history")
	assert.Equal(t, []string{"doctl cmd-1", "doctl account get"}, commands(h.Entries))

	edit(t, s, func(raw map[string]any) { delete(raw, "tampered") })
	h, err = s.Load()
	require.NoError(t, err)
	assert.False(t, h.Verified, "removing the mark breaks the file MAC")

	require.NoError(t, s.Clear())
	require.NoError(t, s.Clear())
	require.NoError(t, s.Append(Entry{Command: "doctl account get"}))
	h, err = s.Load()
	require.NoError(t, err)
	assert.True(t, h.Verified)
}

func TestDifferentKeyDoesNotVerify(t *testing.T) {
	s := testStore(t)
	appendN(t, s, 2)
	s.Key = func() ([]byte, error) { return []byte("another key, another key, abcdef"), nil }

	h, err := s.Load()
	require.NoError(t, err)
	assert.False(t, h.Verified)
	assert.Empty(t, h.Entries)
}

func TestCorruptFile(t *testing.T) {
	s := testStore(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(s.Path), 0o755))
	require.NoError(t, os.WriteFile(s.Path, []byte("not json"), 0o600))

	h, err := s.Load()
	require.NoError(t, err)
	assert.False(t, h.Verified)

	require.NoError(t, s.Append(Entry{Command: "doctl account get"}))
	h, err = s.Load()
	require.NoError(t, err)
	assert.Equal(t, []string{"doctl account get"}, commands(h.Entries))
}

func TestLast(t *testing.T) {
	entries := []Entry{{Command: "a"}, {Command: "b"}, {Command: "c"}}
	assert.Equal(t, entries[1:], Last(entries, 2))
	assert.Equal(t, entries, Last(entries, 5))
	assert.Nil(t, Last(entries, 0))
}

func TestKeychainKey(t *testing.T) {
	keyring.MockInit()
	fallback := filepath.Join(t.TempDir(), KeyFileName)

	key, err := KeychainKey(fallback)()
	require.NoError(t, err)
	assert.Len(t, key, keyBytes)
	again, err := KeychainKey(fallback)()
	require.NoError(t, err)
	assert.Equal(t, key, again)
	assert.NoFileExists(t, fallback, "the keychain holds the key")
}

func TestKeychainKeyMigratesFileKey(t *testing.T) {
	keyring.MockInit()
	fallback := filepath.Join(t.TempDir(), KeyFileName)
	fileKey, err := fileKey(fallback)
	require.NoError(t, err)

	key, err := KeychainKey(fallback)()
	require.NoError(t, err)
	assert.Equal(t, fileKey, key)
	assert.NoFileExists(t, fallback)
}

func TestKeychainKeyFallsBackToFile(t *testing.T) {
	keyring.MockInitWithError(fmt.Errorf("no keychain"))
	fallback := filepath.Join(t.TempDir(), KeyFileName)

	key, err := KeychainKey(fallback)()
	require.NoError(t, err)
	again, err := KeychainKey(fallback)()
	require.NoError(t, err)
	assert.Equal(t, key, again)

	info, err := os.Stat(fallback)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
}

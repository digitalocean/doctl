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
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/zalando/go-keyring"
)

const (
	keyringService = "doctl"
	keyringUser    = "ask-history-hmac-key"
	keyBytes       = 32
)

// KeyFileName is where the key is kept when there is no OS keychain, next to
// the history file.
const KeyFileName = "ask_history.key"

// KeychainKey keeps the key in the OS keychain: the macOS Keychain, the
// Secret Service on Linux, or the Windows Credential Manager. Without one,
// the key is kept in fallbackPath, readable only by the user. A key found in
// fallbackPath is moved into the keychain once one is available, so the
// existing history stays verifiable.
func KeychainKey(fallbackPath string) KeySource {
	return func() ([]byte, error) {
		stored, err := keyring.Get(keyringService, keyringUser)
		if err == nil {
			return decodeKey(stored)
		}
		if !errors.Is(err, keyring.ErrNotFound) {
			return fileKey(fallbackPath)
		}

		key, fromFile, err := readKeyFile(fallbackPath)
		if err != nil {
			return nil, err
		}
		if !fromFile {
			if key, err = newKey(); err != nil {
				return nil, err
			}
		}
		if err := keyring.Set(keyringService, keyringUser, base64.StdEncoding.EncodeToString(key)); err != nil {
			if fromFile {
				return key, nil
			}
			return fileKey(fallbackPath)
		}
		if fromFile {
			_ = os.Remove(fallbackPath)
		}
		return key, nil
	}
}

// fileKey reads the key from path, creating it if it does not exist.
func fileKey(path string) ([]byte, error) {
	key, ok, err := readKeyFile(path)
	if err != nil || ok {
		return key, err
	}
	if key, err = newKey(); err != nil {
		return nil, err
	}
	if err := writeFile(path, []byte(base64.StdEncoding.EncodeToString(key)+"\n")); err != nil {
		return nil, err
	}
	return key, nil
}

func readKeyFile(path string) ([]byte, bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	key, err := decodeKey(string(b))
	return key, err == nil, err
}

func decodeKey(s string) ([]byte, error) {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(key) != keyBytes {
		return nil, fmt.Errorf("the doctl ask history key is malformed")
	}
	return key, nil
}

func newKey() ([]byte, error) {
	key := make([]byte, keyBytes)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	return key, nil
}

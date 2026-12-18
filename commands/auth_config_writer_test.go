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
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/spf13/viper"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// useConfigPath points defaultConfigFileWriter at path for one test.
func useConfigPath(t *testing.T, path string) {
	t.Helper()
	old := viper.GetString("config")
	t.Cleanup(func() { viper.Set("config", old) })
	viper.Set("config", path)
}

func TestDefaultConfigFileWriterReplacesOnClose(t *testing.T) {
	dir := t.TempDir()
	cfgFile := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(cfgFile, []byte("access-token: old\n"), 0600))
	useConfigPath(t, cfgFile)

	w, err := defaultConfigFileWriter()
	require.NoError(t, err)
	_, err = w.Write([]byte("access-token: new\n"))
	require.NoError(t, err)

	// Another doctl process that reads now must still see the whole old file.
	b, err := os.ReadFile(cfgFile)
	require.NoError(t, err)
	assert.Equal(t, "access-token: old\n", string(b))

	require.NoError(t, w.Close())

	b, err = os.ReadFile(cfgFile)
	require.NoError(t, err)
	assert.Equal(t, "access-token: new\n", string(b))

	// Windows has no permission bits; Go reports 0666 for any writable file there.
	if runtime.GOOS != "windows" {
		info, err := os.Stat(cfgFile)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0600), info.Mode().Perm())
	}

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the temporary file must not stay behind")
}

func TestDefaultConfigFileWriterKeepsSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real.yaml")
	link := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(target, []byte("access-token: old\n"), 0600))
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks not supported: %v", err)
	}
	useConfigPath(t, link)

	w, err := defaultConfigFileWriter()
	require.NoError(t, err)
	_, err = w.Write([]byte("access-token: new\n"))
	require.NoError(t, err)
	require.NoError(t, w.Close())

	info, err := os.Lstat(link)
	require.NoError(t, err)
	assert.NotZero(t, info.Mode()&os.ModeSymlink, "the config path must still be a symlink")

	b, err := os.ReadFile(target)
	require.NoError(t, err)
	assert.Equal(t, "access-token: new\n", string(b))
}

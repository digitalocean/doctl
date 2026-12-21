package workspace

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestClearCacheDir_rejectsTraversingComponentName(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	victim := filepath.Join(base, "victim")
	require.NoError(t, os.MkdirAll(filepath.Join(project, ".do"), 0o755))
	require.NoError(t, os.MkdirAll(victim, 0o755))
	marker := filepath.Join(victim, "marker")
	require.NoError(t, os.WriteFile(marker, []byte("keep"), 0o644))

	ws := &AppDev{contextDir: project}
	err := ws.ClearCacheDir(context.Background(), "../../../victim")
	require.Error(t, err)

	_, err = os.Stat(marker)
	require.NoError(t, err, "adjacent marker must remain untouched")
}

func TestLoadEnvFile_rejectsTraversal(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	require.NoError(t, os.MkdirAll(project, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(base, "secret.env"), []byte("TOKEN=leaked\n"), 0o644))

	cc := &AppDevConfigComponent{}
	err := cc.LoadEnvFile(project, "../secret.env")
	require.Error(t, err)
	require.Contains(t, err.Error(), "env_file")
	require.Nil(t, cc.Envs)
}

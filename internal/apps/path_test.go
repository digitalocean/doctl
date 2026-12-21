package apps

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResolveWithinRoot(t *testing.T) {
	root := t.TempDir()

	t.Run("allows paths inside root", func(t *testing.T) {
		got, err := ResolveWithinRoot(root, "subdir/file")
		require.NoError(t, err)
		require.Equal(t, filepath.Join(root, "subdir", "file"), got)
	})

	t.Run("allows empty path as root", func(t *testing.T) {
		got, err := ResolveWithinRoot(root, "")
		require.NoError(t, err)
		require.Equal(t, root, got)
	})

	t.Run("rejects parent traversal", func(t *testing.T) {
		_, err := ResolveWithinRoot(root, "../../../victim")
		require.Error(t, err)
		require.Contains(t, err.Error(), "escapes workspace root")
	})

	t.Run("rejects absolute path outside root", func(t *testing.T) {
		outside := filepath.Join(filepath.Dir(root), "outside")
		_, err := ResolveWithinRoot(root, outside)
		require.Error(t, err)
		require.Contains(t, err.Error(), "escapes workspace root")
	})
}

func TestValidateComponentName(t *testing.T) {
	require.NoError(t, ValidateComponentName("web"))

	for _, name := range []string{"", "../../../victim", "foo/bar", "..", "/abs"} {
		require.Error(t, ValidateComponentName(name), "name=%q", name)
	}
}

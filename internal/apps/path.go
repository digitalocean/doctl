package apps

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResolveWithinRoot joins path against root when relative, cleans the result,
// and requires the absolute path to stay within root.
func ResolveWithinRoot(root, path string) (string, error) {
	if path == "" {
		path = "."
	}

	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolving workspace root: %w", err)
	}
	rootAbs = filepath.Clean(rootAbs)

	var candidate string
	if filepath.IsAbs(path) {
		candidate = path
	} else {
		candidate = filepath.Join(rootAbs, path)
	}

	candidate, err = filepath.Abs(candidate)
	if err != nil {
		return "", fmt.Errorf("resolving path %q: %w", path, err)
	}
	candidate = filepath.Clean(candidate)

	sep := string(os.PathSeparator)
	if candidate != rootAbs && !strings.HasPrefix(candidate, rootAbs+sep) {
		return "", fmt.Errorf("path %q escapes workspace root %q", path, rootAbs)
	}
	return candidate, nil
}

// ValidateComponentName rejects component names that are unsafe to use as a
// single filesystem path segment under the local build cache.
func ValidateComponentName(name string) error {
	if name == "" {
		return fmt.Errorf("component name is empty")
	}
	if filepath.IsAbs(name) || strings.HasPrefix(name, "/") {
		return fmt.Errorf("component name %q must not be an absolute path", name)
	}
	if strings.Contains(name, "/") || strings.Contains(name, `\`) {
		return fmt.Errorf("component name %q must not contain path separators", name)
	}
	if name == "." || name == ".." {
		return fmt.Errorf("component name %q must not be a relative path segment", name)
	}
	if cleaned := filepath.Clean(name); cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("component name %q must not contain parent directory references", name)
	}
	return nil
}

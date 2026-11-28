//go:build !windows

package clientmodulepolicy

import (
	"os"
	"path/filepath"
)

func resolveRoot(path string) (string, error) { return filepath.EvalSymlinks(path) }

func isReparse(info os.FileInfo) bool              { return info.Mode()&os.ModeSymlink != 0 }
func openReadLocked(path string) (*os.File, error) { return os.Open(path) }

// Non-Windows checks retain the same root confinement. Windows additionally
// enforces the original native-file writer exclusion in its implementation.
func openInspectionFile(scope *inspectionScope, relative string, locked bool) (*os.File, error) {
	return scope.tree.Open(filepath.FromSlash(relative))
}

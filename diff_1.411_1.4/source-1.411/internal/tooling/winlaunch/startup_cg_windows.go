package winlaunch

import (
	"fmt"
	"os"
	"path/filepath"
)

// QQTTempDll checks this relative path before opening its first-run CG player.
func ensureStartupCGMarker(workingDir string) error {
	path := filepath.Join(workingDir, "playCG")
	// Windows adds write access for O_CREATE, even with O_RDONLY. Read an
	// existing marker without requesting write access, then create exclusively
	// if missing. Another launch may create it before our exclusive open.
	marker, err := os.Open(path)
	if os.IsNotExist(err) {
		marker, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o644)
		if os.IsExist(err) {
			marker, err = os.Open(path)
		}
	}
	if err != nil {
		return fmt.Errorf("prepare startup CG marker %q: %w", path, err)
	}
	info, statErr := marker.Stat()
	closeErr := marker.Close()
	if statErr != nil {
		return fmt.Errorf("inspect startup CG marker %q: %w", path, statErr)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("startup CG marker %q must be a readable regular file", path)
	}
	if closeErr != nil {
		return fmt.Errorf("close startup CG marker %q: %w", path, closeErr)
	}
	return nil
}

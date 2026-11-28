//go:build !windows

package configupgrade

import (
	"fmt"
	"os"
)

func checkSafeConfigPath(string) error { return fmt.Errorf("config upgrade is Windows-only") }
func openPinnedConfig(string) (*os.File, error) {
	return nil, fmt.Errorf("config upgrade is Windows-only")
}
func atomicReplaceConfig(string, string) error { return fmt.Errorf("config upgrade is Windows-only") }

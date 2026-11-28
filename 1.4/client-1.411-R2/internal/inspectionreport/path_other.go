//go:build !windows

package inspectionreport

import "os"

func isReparsePoint(info os.FileInfo) bool {
	return info.Mode()&os.ModeSymlink != 0
}

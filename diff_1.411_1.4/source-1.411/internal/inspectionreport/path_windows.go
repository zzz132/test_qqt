//go:build windows

package inspectionreport

import (
	"os"
	"syscall"
)

// fileAttributeReparsePoint is FILE_ATTRIBUTE_REPARSE_POINT.
const fileAttributeReparsePoint = 0x400

func isReparsePoint(info os.FileInfo) bool {
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	data, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok {
		return false
	}
	return data.FileAttributes&fileAttributeReparsePoint != 0
}

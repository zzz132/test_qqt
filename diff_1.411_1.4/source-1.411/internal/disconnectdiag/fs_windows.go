//go:build windows

package disconnectdiag

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procGetFinalPathNameByHandle = kernel32.NewProc("GetFinalPathNameByHandleW")
	procGetFileAttributes        = kernel32.NewProc("GetFileAttributesW")
)

var (
	errPathMismatch  = errors.New("process executable path does not match the install root")
	errHandleInvalid = errors.New("process handle is no longer valid")
)

func platformReady() error { return nil }

// finalPathOfFile returns the canonical DOS path that an open handle refers to.
// It is defense in depth next to os.Root: a reparse point that somehow escaped
// the install root is rejected even after the file was opened.
func finalPathOfFile(file *os.File) (string, bool) {
	if file == nil {
		return "", false
	}
	size := 512
	for attempt := 0; attempt < 4; attempt++ {
		buf := make([]uint16, size)
		n, _, _ := procGetFinalPathNameByHandle.Call(
			file.Fd(),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			0,
		)
		if n == 0 {
			return "", false
		}
		if int(n) < len(buf) {
			return stripLongPathPrefix(syscall.UTF16ToString(buf[:n])), true
		}
		size = int(n) + 1
		if size > 32768 {
			return "", false
		}
	}
	return "", false
}

func stripLongPathPrefix(path string) string {
	if strings.HasPrefix(path, `\\?\UNC\`) {
		return `\\` + strings.TrimPrefix(path, `\\?\UNC\`)
	}
	return strings.TrimPrefix(path, `\\?\`)
}

// reparsePoint reports Windows FILE_ATTRIBUTE_REPARSE_POINT. Go's os.Lstat does
// not mark junctions as ModeSymlink on Windows, so the attribute is checked
// explicitly. The path is always an already-validated absolute path.
func reparsePoint(path string) (bool, error) {
	ptr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	attrs, _, callErr := procGetFileAttributes.Call(uintptr(unsafe.Pointer(ptr)))
	if attrs == 0xFFFFFFFF {
		if callErr != syscall.Errno(0) {
			return false, callErr
		}
		return false, syscall.ERROR_FILE_NOT_FOUND
	}
	const fileAttributeReparsePoint = 0x400
	return attrs&fileAttributeReparsePoint != 0, nil
}

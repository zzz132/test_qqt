//go:build windows

package clientmodulepolicy

import (
	"errors"
	"golang.org/x/sys/windows"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

func resolveRoot(path string) (string, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(name, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, 32768)
	n, err := windows.GetFinalPathNameByHandle(h, &b[0], uint32(len(b)), 0)
	if err != nil {
		return "", err
	}
	if n == 0 || n >= uint32(len(b)) {
		return "", errors.New("root path length")
	}
	final := windows.UTF16ToString(b[:n])
	if strings.HasPrefix(final, `\\?\UNC\`) {
		return `\\` + final[8:], nil
	}
	return strings.TrimPrefix(final, `\\?\`), nil
}

func isReparse(info os.FileInfo) bool {
	if info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	return ok && attrs.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func openReadLocked(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(h), path), nil
}

// openInspectionFile never reopens an absolute job.path. The root directory
// handle is shared read-only by workers and owned by checkWithInspector.
// NT name parsing refuses reparses before following an ancestor or leaf.
func openInspectionFile(scope *inspectionScope, relative string, locked bool) (*os.File, error) {
	if scope == nil || scope.directory == nil || !fs.ValidPath(relative) ||
		strings.ContainsAny(relative, `\:`) {
		return nil, errors.New("invalid installation-relative image path")
	}
	for _, part := range strings.Split(relative, "/") {
		if part == "." || part == ".." || part == "" || strings.TrimRight(part, ". ") != part {
			return nil, errors.New("invalid installation-relative image component")
		}
	}
	name, err := windows.NewNTUnicodeString(filepath.FromSlash(relative))
	if err != nil {
		return nil, err
	}
	oa := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(scope.directory.Fd()),
		ObjectName:    name,
		Attributes:    windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	oa.Length = uint32(unsafe.Sizeof(oa))
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)
	if locked {
		// Preserve the original accepting lease: no writers or renames.
		share = windows.FILE_SHARE_READ
	}
	var handle windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	if err := windows.NtCreateFile(&handle, windows.FILE_GENERIC_READ, &oa, &iosb, nil, 0,
		share, windows.FILE_OPEN,
		windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT,
		0, 0); err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		windows.CloseHandle(handle)
		return nil, err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		windows.CloseHandle(handle)
		return nil, errors.New("installation reparse image refused")
	}
	return os.NewFile(uintptr(handle), "installation-module"), nil
}

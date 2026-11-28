//go:build windows

package configupgrade

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func checkSafeConfigPath(path string) error {
	volume := filepath.VolumeName(path)
	if len(volume) != 2 || volume[1] != ':' {
		return fmt.Errorf("only local drive paths are supported")
	}
	current := volume + string(filepath.Separator)
	drive, err := windows.UTF16PtrFromString(current)
	if err != nil || windows.GetDriveType(drive) == windows.DRIVE_REMOTE || windows.GetDriveType(drive) == windows.DRIVE_NO_ROOT_DIR {
		return fmt.Errorf("config upgrade requires an accessible local drive")
	}
	parts := strings.Split(strings.TrimPrefix(path, current), string(filepath.Separator))
	for index, part := range parts {
		current = filepath.Join(current, part)
		wide, err := windows.UTF16PtrFromString(current)
		if err != nil {
			return fmt.Errorf("invalid fixed config path")
		}
		attributes, err := windows.GetFileAttributes(wide)
		if err != nil || attributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return fmt.Errorf("config path is missing, inaccessible or a reparse point")
		}
		if (index < len(parts)-1) != (attributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) {
			return fmt.Errorf("config parent must be a directory and config leaf a regular file")
		}
	}
	return nil
}

func openPinnedConfig(path string) (*os.File, error) {
	wide, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	handle, err := windows.CreateFile(wide, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, err
	}
	var information windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(handle, &information); err != nil ||
		information.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY) != 0 {
		_ = windows.CloseHandle(handle)
		return nil, fmt.Errorf("config leaf must be an accessible non-reparse regular file")
	}
	return os.NewFile(uintptr(handle), path), nil
}

func atomicReplaceConfig(temporary, target string) error {
	from, err := windows.UTF16PtrFromString(temporary)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}

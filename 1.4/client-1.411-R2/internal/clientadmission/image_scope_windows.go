//go:build windows

package clientadmission

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// imageDirectory is a held capability for the explicitly verified executable
// directory. Loader paths never expand this capability.
type imageDirectory struct {
	path   string
	alias  string
	handle windows.Handle
}

// localImagePath is a lexical operation only. It never queries a device map,
// follows a link, probes another drive or opens the named file.
func localImagePath(path string) (string, bool) {
	path = strings.ReplaceAll(path, "/", `\`)
	if (strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\??\`)) &&
		len(path) >= 7 && path[5] == ':' && path[6] == '\\' {
		path = path[4:]
	}
	if len(path) < 3 || path[1] != ':' || path[2] != '\\' ||
		!((path[0] >= 'A' && path[0] <= 'Z') || (path[0] >= 'a' && path[0] <= 'z')) ||
		strings.ContainsRune(path, 0) {
		return "", false
	}
	return filepath.Clean(path), true
}

func newImageDirectory(root string) (*imageDirectory, error) {
	root, ok := localImagePath(root)
	if !ok || strings.EqualFold(root, filepath.VolumeName(root)+`\`) {
		return nil, errors.New("installation directory unavailable")
	}
	name, err := windows.UTF16PtrFromString(root)
	if err != nil {
		return nil, err
	}
	// Open only this known installation directory. OS lookup of that one
	// configured path is unavoidable; do not walk its parents or any disks.
	// A known compatibility junction is resolved once here, then the returned
	// directory object defines the scope, not a later mutable path string.
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES|windows.FILE_TRAVERSE|windows.SYNCHRONIZE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*imageDirectory, error) {
		windows.CloseHandle(h)
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return fail(err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return fail(errors.New("installation root is not a directory"))
	}
	var final [32768]uint16
	n, err := windows.GetFinalPathNameByHandle(h, &final[0], uint32(len(final)), 0)
	if err != nil || n == 0 || n >= uint32(len(final)) {
		if err == nil {
			err = errors.New("installation directory path unavailable")
		}
		return fail(err)
	}
	canonical, ok := localImagePath(windows.UTF16ToString(final[:n]))
	if !ok || strings.EqualFold(canonical, filepath.VolumeName(canonical)+`\`) {
		return fail(errors.New("nonlocal installation directory"))
	}
	return &imageDirectory{path: canonical, alias: root, handle: h}, nil
}

func (d *imageDirectory) close() {
	if d != nil && d.handle != 0 {
		windows.CloseHandle(d.handle)
		d.handle = 0
	}
}

// relative has three results: inside, external/unknown (neutral omission),
// or malformed inside (strict failure). No filesystem operation occurs here.
func (d *imageDirectory) relative(path string) (string, bool, error) {
	if d == nil {
		return "", false, errors.New("installation directory unavailable")
	}
	path, local := localImagePath(path)
	if !local {
		return "", false, nil
	}
	for _, root := range []string{d.path, d.alias} {
		if root == "" {
			continue
		}
		prefix := strings.TrimRight(root, `\`) + `\`
		if len(path) <= len(prefix) || !strings.EqualFold(path[:len(prefix)], prefix) {
			continue
		}
		relative := path[len(prefix):]
		parts := strings.Split(relative, `\`)
		if len(parts) > 128 {
			return "", true, errors.New("installation image path depth")
		}
		for _, part := range parts {
			if part == "" || part == "." || part == ".." ||
				strings.ContainsAny(part, ":/\x00") || strings.TrimRight(part, ". ") != part {
				return "", true, errors.New("invalid installation image component")
			}
		}
		return relative, true, nil
	}
	return "", false, nil
}

// openChild accepts one relative component only. The parent object is held;
// no absolute/UNC/NT path can reach NtCreateFile. Reparse traversal is refused,
// and attributes are checked even if a nonredirecting reparse handle is returned.
func openImageChild(parent windows.Handle, name string, directory bool) (windows.Handle, error) {
	if parent == 0 || name == "" || name == "." || name == ".." ||
		strings.ContainsAny(name, "\\/:\x00") || strings.TrimRight(name, ". ") != name {
		return 0, errors.New("invalid installation image component")
	}
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	oa := windows.OBJECT_ATTRIBUTES{
		RootDirectory: parent, ObjectName: objectName,
		Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	oa.Length = uint32(unsafe.Sizeof(oa))
	access := uint32(windows.FILE_GENERIC_READ)
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_DELETE)
	options := uint32(windows.FILE_OPEN_REPARSE_POINT | windows.FILE_SYNCHRONOUS_IO_NONALERT)
	if directory {
		access = windows.FILE_READ_ATTRIBUTES | windows.FILE_TRAVERSE | windows.SYNCHRONIZE
		share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE
	} else {
		options |= windows.FILE_NON_DIRECTORY_FILE
	}
	var handle windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	if err := windows.NtCreateFile(&handle, access, &oa, &iosb, nil, 0,
		share, windows.FILE_OPEN, options, 0, 0); err != nil {
		return 0, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		windows.CloseHandle(handle)
		return 0, err
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		windows.CloseHandle(handle)
		return 0, errors.New("installation reparse or object type refused")
	}
	return handle, nil
}

// The release function owns only the returned file and temporary subdirectories.
// The borrowed root remains held by ScanProcess until the full inspection ends.
func (d *imageDirectory) open(path string) (*os.File, func(), error) {
	relative, inside, err := d.relative(path)
	if err != nil {
		return nil, nil, err
	}
	if !inside || d.handle == 0 {
		return nil, nil, errors.New("image outside installation scope")
	}
	parts := strings.Split(relative, `\`)
	parent := d.handle
	var parents []windows.Handle
	closeParents := func() {
		for i := len(parents) - 1; i >= 0; i-- {
			windows.CloseHandle(parents[i])
		}
	}
	for i, part := range parts {
		last := i == len(parts)-1
		handle, err := openImageChild(parent, part, !last)
		if err != nil {
			closeParents()
			return nil, nil, err
		}
		if last {
			file := os.NewFile(uintptr(handle), "installation-runtime-image")
			released := false
			return file, func() {
				if !released {
					released = true
					file.Close()
					closeParents()
				}
			}, nil
		}
		parents = append(parents, handle)
		parent = handle
	}
	closeParents()
	return nil, nil, errors.New("installation image unavailable")
}

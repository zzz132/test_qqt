package netdiag

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var (
	kernel32                     = syscall.NewLazyDLL("kernel32.dll")
	procGetFinalPathNameByHandle = kernel32.NewProc("GetFinalPathNameByHandleW")
)

// finalPathOfFile returns the canonical DOS path that an open handle refers to.
// It is used as defense in depth next to os.Root: even if a directory junction
// or symbolic link were followed, a handle outside the install root is rejected.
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
			path := syscall.UTF16ToString(buf[:n])
			return stripLongPathPrefix(path), true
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

// canonicalLocalPath resolves an existing path to its final form.
func canonicalLocalPath(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	return filepath.Clean(resolved), nil
}

// pathWithinRoot reports whether path is the root itself or lies below it.
func pathWithinRoot(root, path string) bool {
	root = strings.TrimRight(filepath.Clean(root), `\/`)
	path = filepath.Clean(path)
	if strings.EqualFold(root, path) {
		return true
	}
	prefix := root + string(filepath.Separator)
	return len(path) > len(prefix) && strings.EqualFold(path[:len(prefix)], prefix)
}

// processPathWithinRoot is a case-insensitive containment check used only to
// correlate OS process metadata with the selected install root.
func processPathWithinRoot(root, exePath string) bool {
	exePath = strings.TrimPrefix(exePath, `\\?\`)
	if !strings.ContainsRune(exePath, filepath.Separator) {
		return false
	}
	return pathWithinRoot(root, exePath)
}

// canonicalEqual compares a real file path with an expected path, resolving
// links and finally falling back to file identity.
func canonicalEqual(actual, expected string) bool {
	actual = stripLongPathPrefix(actual)
	if strings.EqualFold(filepath.Clean(actual), filepath.Clean(expected)) {
		return true
	}
	if resolved, err := filepath.EvalSymlinks(actual); err == nil {
		if strings.EqualFold(filepath.Clean(resolved), filepath.Clean(expected)) {
			return true
		}
	}
	actualInfo, err := os.Stat(actual)
	if err != nil {
		return false
	}
	expectedInfo, err := os.Stat(expected)
	if err != nil {
		return false
	}
	return os.SameFile(actualInfo, expectedInfo)
}

// clientImageAllowed accepts only the two fixed game client locations under the
// selected root. Arbitrary same-named copies in other subdirectories are not
// associated with this install.
func clientImageAllowed(rootFinal, exePath string) bool {
	if strings.TrimSpace(exePath) == "" {
		return false
	}
	candidates := []string{
		filepath.Join(rootFinal, "Client.exe"),
		filepath.Join(rootFinal, "runtime", "client-patched", "Client.exe"),
	}
	for _, candidate := range candidates {
		if canonicalEqual(exePath, candidate) {
			return true
		}
	}
	return false
}

func launcherImageAllowed(rootFinal, exePath string) bool {
	if strings.TrimSpace(exePath) == "" {
		return false
	}
	return canonicalEqual(exePath, filepath.Join(rootFinal, "QQTang-Client.exe"))
}

func processFromInstall(rootFinal string, process rawProcess) bool {
	switch {
	case strings.EqualFold(process.Name, "Client.exe"):
		return clientImageAllowed(rootFinal, process.ExePath)
	case strings.EqualFold(process.Name, "QQTang-Client.exe"):
		return launcherImageAllowed(rootFinal, process.ExePath)
	default:
		return false
	}
}

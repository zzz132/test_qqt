//go:build !windows

package launcherapp

// startInspectionFlushProcess is a no-op outside Windows. The launcher itself
// is a Windows-only product; this stub keeps cross-platform source builds and
// static analysis working without changing the Windows artifact.
func startInspectionFlushProcess(string) {}

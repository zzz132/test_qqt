//go:build windows

package playerdiagnostics

import "testing"

func TestAutomaticExportUsesFatalExceptionStatuses(t *testing.T) {
	for _, code := range []uint32{0, 1, 2, 259, 0x40010004} {
		if fatalDiagnosticExit(code) {
			t.Errorf("normal/cancel status %x treated as crash", code)
		}
	}
	for _, code := range []uint32{0xc0000005, 0xc0000409, 0xc00000fd, 0x40000015} {
		if !fatalDiagnosticExit(code) {
			t.Errorf("fatal exception %x ignored", code)
		}
	}
}

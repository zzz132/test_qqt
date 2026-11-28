package winlaunch

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestLauncherLoginScriptQuotesPasswordAsBytes(t *testing.T) {
	password := []byte{'\'', '\\', '"', '(', ')', ';', '#', '%'}
	script := buildLauncherLoginScript(1000001, password)
	expected := "sys.qqtLauncherLoginResult = fn(1000001, '\\x27\\x5c\\x22\\x28\\x29\\x3b\\x23\\x25')\n"
	if !bytes.Contains(script, []byte(expected)) || bytes.Contains(script, password) {
		t.Fatal("password was not encoded as a single Python byte string")
	}
}

func TestBuildGUIThreadLoginStub(t *testing.T) {
	const page = uintptr(0x18000000)
	const module = uintptr(0x00400000)
	wndProc := module + clientWindowProcedureRVA
	stub := buildGUIThreadLoginStub(page, wndProc, 0x1E001000, nil)
	if len(stub) < 60 {
		t.Fatalf("stub is unexpectedly short: %d", len(stub))
	}
	if got := binary.LittleEndian.Uint32(stub[4:8]); got != uint32(directLoginWindowMessage) {
		t.Fatalf("window message = 0x%08X", got)
	}
	if got := binary.LittleEndian.Uint32(stub[14:18]); got != uint32(directLoginWindowMagic) {
		t.Fatalf("window magic = 0x%08X", got)
	}
	if !containsLoginBytes(stub, clientWindowProcedureSignature) {
		t.Fatalf("original window procedure prologue is missing: %X", stub)
	}
	if got := binary.LittleEndian.Uint32(stub[len(stub)-4:]); got == 0 {
		t.Fatalf("final relative jump was not encoded: %X", stub)
	}
}

func containsLoginBytes(haystack, needle []byte) bool {
	for index := 0; index+len(needle) <= len(haystack); index++ {
		matched := true
		for offset := range needle {
			if haystack[index+offset] != needle[offset] {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

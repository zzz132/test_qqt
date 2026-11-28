package clientpatch

import (
	"syscall"
	"testing"
	"unsafe"
)

// Execute the actual x86 throttle instructions, with a small stdcall wrapper
// that returns the computed delay instead of sleeping or starting a client.
// The production caller sleeps only when this signed delay is greater than 0.
func nativeThrottleDelay(t *testing.T, context []byte) func(uint32) uint32 {
	t.Helper()
	code := []byte{
		0x55, 0x8B, 0xEC, // push ebp; mov ebp, esp
		0x81, 0xEC, 0xE0, 0x01, 0x00, 0x00, // sub esp, 0x1e0
		0x8B, 0x45, 0x08, 0x89, 0x45, 0xF8, // elapsed argument -> [ebp-8]
	}
	code = append(code, context...)
	code = append(code,
		0x8B, 0x85, 0x20, 0xFE, 0xFF, 0xFF, // mov eax, [ebp-0x1e0]
		0xC9, 0xC2, 0x04, 0x00, // leave; ret 4
	)
	kernel := syscall.NewLazyDLL("kernel32.dll")
	address, _, err := kernel.NewProc("VirtualAlloc").Call(0, uintptr(len(code)), 0x3000, 0x04)
	if address == 0 {
		t.Fatalf("allocate x86 probe: %v", err)
	}
	t.Cleanup(func() { kernel.NewProc("VirtualFree").Call(address, 0, 0x8000) })
	copy(unsafe.Slice((*byte)(unsafe.Pointer(address)), len(code)), code)
	var oldProtection uint32
	if ok, _, err := kernel.NewProc("VirtualProtect").Call(address, uintptr(len(code)), 0x20, uintptr(unsafe.Pointer(&oldProtection))); ok == 0 {
		t.Fatalf("protect x86 probe: %v", err)
	}
	if ok, _, err := kernel.NewProc("FlushInstructionCache").Call(^uintptr(0), address, uintptr(len(code))); ok == 0 {
		t.Fatalf("flush x86 probe: %v", err)
	}
	return func(elapsed uint32) uint32 {
		result, _, _ := syscall.SyscallN(address, uintptr(elapsed))
		if int32(result) <= 0 {
			return 0
		}
		return uint32(result)
	}
}

func TestNativeFrameThrottleLongUptime(t *testing.T) {
	// Feedback qqt-scale.log records 19,694,482,296 ms of uptime. The
	// zero-initialized last-render tick makes the first DWORD delta negative
	// under the former signed JL, producing a 20.6-day Sleep on the GUI thread.
	const feedbackTick64 uint64 = 19694482296
	const feedbackTick32 = uint32(feedbackTick64 & 0xffffffff)
	previous := append([]byte(nil), legacyRenderThrottleContext...)
	previous[legacyRenderThrottleCompareRVA-legacyRenderThrottleContextRVA] = 0
	previous[legacyRenderThrottleTargetRVA-legacyRenderThrottleContextRVA] = 0
	oldDelay := nativeThrottleDelay(t, previous)
	if got, want := oldDelay(feedbackTick32), uint32(1780354184); got != want {
		t.Fatalf("feedback reproduction Sleep = %d ms, want %d ms", got, want)
	}
	t.Logf("old instructions request Sleep(%d) for feedback uptime", oldDelay(feedbackTick32))

	delay := nativeThrottleDelay(t, patchedFrameRateContext())
	for _, elapsed := range []uint32{0, 1, 19, 20, 21, 0x7fffffff, 0x80000000, 0x80000001, feedbackTick32, 0xffffffff} {
		if got := delay(elapsed); got != 0 {
			t.Errorf("patched instructions request Sleep(%d) for delta 0x%08X", got, elapsed)
		}
	}
	// Unsigned tick subtraction also remains valid across the DWORD rollover.
	for _, ticks := range [][2]uint32{{0x10, 0xfffffff0}, {0, 0xffffffff}, {feedbackTick32, feedbackTick32 - 17}} {
		if got := delay(ticks[0] - ticks[1]); got != 0 {
			t.Errorf("patched rollover instructions request Sleep(%d)", got)
		}
	}
}

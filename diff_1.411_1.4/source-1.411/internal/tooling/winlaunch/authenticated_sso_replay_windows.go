package winlaunch

import (
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"syscall"
	"time"
	"unsafe"
)

const (
	authenticatedSSOWindowMessage = 0xB7A2
	ssoReplayWaiting              = 0
	ssoReplayProcessing           = 1
	ssoReplayApplied              = 2
	ssoReplayRejected             = 3
)

// AuthenticatedSSOReplay owns one synthetic result for one Client process.
// The target window claims the request before dispatching the original 0x1980
// handler and publishes completion after the original handler returns.
type AuthenticatedSSOReplay struct {
	override *LoginCallbackOverride
	wndProc  uintptr
	record   uintptr
	token    uint32
}

func (override *LoginCallbackOverride) ArmReplay(copyDataID uint32, payload []byte) (*AuthenticatedSSOReplay, error) {
	if copyDataID != 0x1980 || len(payload) == 0 || len(payload) > ssoMessagePayloadLimit {
		return nil, fmt.Errorf("invalid authenticated 0x1980 replay payload")
	}
	var nonce [4]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	token := binary.LittleEndian.Uint32(nonce[:])
	wndProc := override.patchAddress - clientLoginCallbackRVA + clientWindowProcedureRVA
	original, ok := readRemote(override.process, wndProc, len(clientWindowProcedureSignature))
	if !ok || !equalBytes(original, clientWindowProcedureSignature) {
		return nil, fmt.Errorf("Client window procedure signature changed before SSO replay")
	}
	page, _, allocErr := procVirtualAllocEx.Call(uintptr(override.process), 0, 0x1000+uintptr(len(payload)), memReserve|memCommit, pageExecuteReadWrite)
	if page == 0 || page > 0xFFFFFFFF {
		return nil, fmt.Errorf("allocate authenticated SSO replay: %v", allocErr)
	}
	replay := &AuthenticatedSSOReplay{override: override, wndProc: wndProc, record: page + 0x200, token: token}
	copyData := page + 0x210
	packet := page + 0x220
	data := make([]byte, 0x220+len(payload))
	copy(data, buildAuthenticatedSSOReplayStub(page, wndProc, replay.record, copyData, override.record, token))
	binary.LittleEndian.PutUint32(data[0x210:], copyDataID)
	binary.LittleEndian.PutUint32(data[0x214:], uint32(len(payload)))
	binary.LittleEndian.PutUint32(data[0x218:], uint32(packet))
	copy(data[0x220:], payload)
	if err := writeRemote(override.process, page, data); err != nil {
		procVirtualFreeEx.Call(uintptr(override.process), page, 0, memRelease)
		return nil, err
	}
	// The callback override recognizes this exact in-process COPYDATA address.
	address := binary.LittleEndian.AppendUint32(nil, uint32(copyData))
	if err := writeRemote(override.process, override.record+16, address); err != nil {
		procVirtualFreeEx.Call(uintptr(override.process), page, 0, memRelease)
		return nil, err
	}
	procFlushInstruction.Call(uintptr(override.process), page, 0x200)
	patch := []byte{0xE9, 0, 0, 0, 0, 0x90, 0x90, 0x90, 0x90}
	binary.LittleEndian.PutUint32(patch[1:], uint32(page-(wndProc+5)))
	if !ensureRemoteBytes(override.process, wndProc, patch, pageExecuteReadWrite) {
		_ = replay.Close()
		return nil, fmt.Errorf("install authenticated SSO replay window gate")
	}
	procFlushInstruction.Call(uintptr(override.process), wndProc, uintptr(len(patch)))
	return replay, nil
}

func buildAuthenticatedSSOReplayStub(page, wndProc, record, copyData, callbackRecord uintptr, token uint32) []byte {
	stub := []byte{0x81, 0x7C, 0x24, 0x08} // cmp [esp+8], message
	stub = binary.LittleEndian.AppendUint32(stub, authenticatedSSOWindowMessage)
	stub = append(stub, 0x75, 0)
	wrongMessage := len(stub) - 1
	stub = append(stub, 0x81, 0x7C, 0x24, 0x0C) // cmp [esp+12], token
	stub = binary.LittleEndian.AppendUint32(stub, token)
	stub = append(stub, 0x75, 0)
	wrongToken := len(stub) - 1
	stub = append(stub, 0x83, 0x3D) // cmp [state], Waiting
	stub = binary.LittleEndian.AppendUint32(stub, uint32(record))
	stub = append(stub, ssoReplayWaiting, 0x75, 0)
	claimed := len(stub) - 1
	stub = append(stub, 0xC7, 0x05) // mov [state], Processing
	stub = binary.LittleEndian.AppendUint32(stub, uint32(record))
	stub = binary.LittleEndian.AppendUint32(stub, ssoReplayProcessing)
	stub = append(stub, 0x8B, 0x44, 0x24, 0x04, 0x68) // mov eax,[esp+4]; push copyData
	stub = binary.LittleEndian.AppendUint32(stub, uint32(copyData))
	stub = append(stub, 0x6A, 0, 0x6A, wmCopyData, 0x50, 0xE8, 0, 0, 0, 0) // invoke original WndProc
	call := len(stub) - 4
	stub = append(stub, 0x83, 0x3D)
	stub = binary.LittleEndian.AppendUint32(stub, uint32(callbackRecord))
	stub = append(stub, 1, 0xB8, ssoReplayApplied, 0, 0, 0, 0x74, 0x01, 0x40) // eax=Applied iff override ran once
	stub = append(stub, 0xA3)
	stub = binary.LittleEndian.AppendUint32(stub, uint32(record))
	done := len(stub)
	stub = append(stub, 0x31, 0xC0, 0xC2, 0x10, 0) // handled; ret 16
	original := len(stub)
	stub[wrongMessage] = byte(original - wrongMessage - 1)
	stub[wrongToken] = byte(original - wrongToken - 1)
	stub[claimed] = byte(done - claimed - 1)
	binary.LittleEndian.PutUint32(stub[call:], uint32(original-(call+4)))
	stub = append(stub, clientWindowProcedureSignature...)
	return appendRelativeJump(stub, page+uintptr(len(stub)), wndProc+uintptr(len(clientWindowProcedureSignature)))
}

func (replay *AuthenticatedSSOReplay) status() (uint32, error) {
	raw, ok := readRemote(replay.override.process, replay.record, 4)
	if !ok || len(raw) != 4 {
		return 0, fmt.Errorf("cannot read authenticated SSO replay state")
	}
	state := binary.LittleEndian.Uint32(raw)
	if state > ssoReplayRejected {
		return 0, fmt.Errorf("invalid authenticated SSO replay state %d", state)
	}
	return state, nil
}

type AuthenticatedSSOAttempt struct {
	Window    string `json:"window"`
	ElapsedMS int64  `json:"elapsed_ms"`
	Delivered bool   `json:"delivered"`
	ErrorCode uint32 `json:"error_code,omitempty"`
	State     uint32 `json:"client_state"`
}

func (replay *AuthenticatedSSOReplay) Deliver(timeout, sendTimeout time.Duration) (LoginCallbackOverrideCapture, []AuthenticatedSSOAttempt, error) {
	return replay.deliver(timeout, sendTimeout, replay.send)
}

func (replay *AuthenticatedSSOReplay) send(hwnd uintptr, timeout time.Duration) (bool, uint32) {
	var reply uintptr
	success, _, err := procReplaySendMessageTimeout.Call(hwnd, authenticatedSSOWindowMessage,
		uintptr(replay.token), 0, smtoBlock, uintptr((timeout+time.Millisecond-1)/time.Millisecond), uintptr(unsafe.Pointer(&reply)))
	if success == 0 {
		if code, ok := err.(syscall.Errno); ok {
			return false, uint32(code)
		}
	}
	return success != 0, 0
}

func (replay *AuthenticatedSSOReplay) deliver(timeout, sendTimeout time.Duration, send func(uintptr, time.Duration) (bool, uint32)) (LoginCallbackOverrideCapture, []AuthenticatedSSOAttempt, error) {
	if sendTimeout <= 0 {
		sendTimeout = 2 * time.Second
	}
	deadline := time.Now().Add(timeout)
	var attempts []AuthenticatedSSOAttempt
	for time.Now().Before(deadline) {
		state, err := replay.status()
		if err != nil {
			return LoginCallbackOverrideCapture{}, attempts, err
		}
		switch state {
		case ssoReplayApplied:
			return replay.override.CaptureUntilFirst(0), attempts, nil
		case ssoReplayRejected:
			return replay.override.CaptureUntilFirst(0), attempts, fmt.Errorf("client returned without applying authenticated SSO replay")
		case ssoReplayWaiting:
			hwnd := replayClientWindow(replay.override.pid)
			if hwnd != 0 {
				started := time.Now()
				remaining := time.Until(deadline)
				if remaining <= 0 {
					break
				}
				delivered, code := send(hwnd, min(sendTimeout, remaining))
				state, err = replay.status()
				attempts = append(attempts, AuthenticatedSSOAttempt{
					Window: fmt.Sprintf("0x%08X", hwnd), ElapsedMS: time.Since(started).Milliseconds(),
					Delivered: delivered, ErrorCode: code, State: state,
				})
				if err != nil {
					return LoginCallbackOverrideCapture{}, attempts, err
				}
				if state >= ssoReplayApplied {
					continue
				}
			}
		}
		time.Sleep(min(100*time.Millisecond, max(0, time.Until(deadline))))
	}
	// The receiving thread can finish at the deadline, even after Windows
	// returned a timeout. Read the durable state one last time.
	state, err := replay.status()
	if err == nil && state == ssoReplayApplied {
		return replay.override.CaptureUntilFirst(0), attempts, nil
	}
	if err != nil {
		return LoginCallbackOverrideCapture{}, attempts, err
	}
	return replay.override.CaptureUntilFirst(0), attempts, fmt.Errorf("authenticated SSO replay timed out at client state %d", state)
}

func (replay *AuthenticatedSSOReplay) Close() error {
	if !ensureRemoteBytes(replay.override.process, replay.wndProc, clientWindowProcedureSignature, pageExecuteReadWrite) {
		return fmt.Errorf("restore Client window procedure after SSO replay")
	}
	procFlushInstruction.Call(uintptr(replay.override.process), replay.wndProc, uintptr(len(clientWindowProcedureSignature)))
	// An uncertain send can still be executing. Retain the one-shot gate page
	// until process exit, even when the original entry has been restored.
	return nil
}

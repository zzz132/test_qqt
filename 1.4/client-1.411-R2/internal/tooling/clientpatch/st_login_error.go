package clientpatch

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"

	"golang.org/x/text/encoding/simplifiedchinese"
)

const (
	stLoginBaselineSHA256 = "7c82f5cb8eccc19451b91a525a4a6e4fe8e8eb22616b6510978caca90c27483a"
	stLoginMessageRVA     = 0x2e05b
	stLoginFallbackRVA    = 0x2e073
	stLoginResumeRVA      = 0x2e089
	stLoginCopyRVA        = 0x2200b0
	stLoginFirstError     = 7
	stLoginLastError      = 10
	stLoginMessageBytes   = 128
)

var originalSTLoginMessage = []byte{
	0x6a, 0x21, // push original GBK message length
	0x68, 0xbc, 0x7b, 0x79, 0x00, // push original GBK message address
	0x8d, 0x85, 0xb0, 0xf7, 0xff, 0xff, // lea eax,[ebp-0x850]
	0x50,                         // push eax
	0xe8, 0x42, 0x20, 0x1f, 0x00, // call original bounded copy helper
	0x83, 0xc4, 0x0c, // add esp,12
	0xeb, 0x16, // jump to original string length calculation and UI dispatch
}

// BuildSTLoginErrorDetails replaces the generic text for four native ST errors.
// Only the message buffer changes. The native status, callback and retry flow
// continue through the original code.
func BuildSTLoginErrorDetails(original []byte) ([]byte, error) {
	if hash := sha256Hex(original); hash != stLoginBaselineSHA256 {
		return nil, fmt.Errorf("unsupported ST login message baseline: %s", hash)
	}
	module, err := pe.NewFile(bytes.NewReader(original))
	if err != nil {
		return nil, err
	}
	defer module.Close()
	if module.Machine != pe.IMAGE_FILE_MACHINE_I386 {
		return nil, fmt.Errorf("ST login message requires the reviewed x86 client")
	}
	hook, err := peRVAFileOffset(module, "Client.exe", stLoginMessageRVA, uint32(len(originalSTLoginMessage)))
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(original[hook:hook+uint32(len(originalSTLoginMessage))], originalSTLoginMessage) {
		return nil, fmt.Errorf("native ST login message site changed")
	}

	// The already-reviewed exit guard owns the first 20 bytes of .qqexit.
	// Place the ST records in its pinned, zero-filled raw tail, retaining the
	// real existing image extent and every previous exit byte.
	var tail *pe.Section
	for _, section := range module.Sections {
		if section.Name == ".qqexit" {
			tail = section
		}
	}
	if tail == nil || tail.VirtualAddress != 0xd63000 || tail.VirtualSize != 0x14 || tail.Size != 0x1000 || tail.Characteristics != 0x60000020 {
		return nil, fmt.Errorf("reviewed exit section layout changed")
	}
	const offset uint32 = 0x100
	rva := tail.VirtualAddress + offset
	payload, err := buildSTLoginMessageSection(rva)
	if err != nil {
		return nil, err
	}
	raw := tail.Offset + offset
	if uint64(raw)+uint64(len(payload)) > uint64(len(original)) || offset+uint32(len(payload)) > tail.Size || !allZero(original[raw:raw+uint32(len(payload))]) {
		return nil, fmt.Errorf("reviewed exit section tail unavailable")
	}
	layout, err := parseFrameRatePELayout(original)
	if err != nil {
		return nil, err
	}
	out := append([]byte(nil), original...)
	copy(out[raw:], payload)
	copy(out[hook:], relativeJump(stLoginMessageRVA, rva, len(originalSTLoginMessage)))
	for i, section := range module.Sections {
		if section == tail {
			binary.LittleEndian.PutUint32(out[layout.sectionTable+uint32(i)*40+8:], offset+uint32(len(payload)))
		}
	}
	binary.LittleEndian.PutUint32(out[layout.optionalOffset+64:], 0)
	return out, nil
}

func buildSTLoginMessageSection(rva uint32) ([]byte, error) {
	b := newX86Builder(rva)
	b.emit(0x8b, 0x85, 0x7c, 0xf7, 0xff, 0xff) // mov eax,[ebp-0x884], SSO_Result_ErrorType
	b.emit(0x83, 0xe8, stLoginFirstError)      // sub eax,7
	b.emit(0x83, 0xf8, stLoginLastError-stLoginFirstError)
	b.short(0x76, "message") // unsigned jbe, catches wrapped values below 7
	b.near(0xe9, stLoginFallbackRVA)
	b.mark("message")
	b.emit(0xc1, 0xe0, 7) // shl eax,7; 128-byte message records

	// Compute the selected message address relative to the instruction pointer.
	b.emit(0xe8, 0, 0, 0, 0) // call next instruction
	baseOffset := len(b.code)
	b.emit(0x59)             // pop ecx
	b.emit(0x8d, 0x8c, 0x01) // lea ecx,[ecx+eax+disp32]
	messageOffset := len(b.code)
	b.emit(0, 0, 0, 0)
	b.emit(0x68, 0x80, 0, 0, 0, 0x51)          // push 128; push ecx
	b.emit(0x8d, 0x85, 0xb0, 0xf7, 0xff, 0xff) // lea eax,[ebp-0x850]
	b.emit(0x50)
	b.near(0xe8, stLoginCopyRVA)
	b.emit(0x83, 0xc4, 0x0c)
	b.near(0xe9, stLoginResumeRVA)
	payload := b.finish()
	binary.LittleEndian.PutUint32(payload[messageOffset:], uint32(len(payload)-baseOffset))
	for errorType := stLoginFirstError; errorType <= stLoginLastError; errorType++ {
		message := fmt.Sprintf("登录组件取凭证失败（ST-%02d）。\n请退出QQ堂重试，若仍失败请反馈此错误码。", errorType)
		encoded, err := simplifiedchinese.GBK.NewEncoder().Bytes([]byte(message))
		if err != nil {
			return nil, err
		}
		if len(encoded) >= stLoginMessageBytes {
			return nil, fmt.Errorf("ST-%02d message does not fit its native buffer", errorType)
		}
		record := make([]byte, stLoginMessageBytes)
		copy(record, encoded)
		payload = append(payload, record...)
	}
	return payload, nil
}

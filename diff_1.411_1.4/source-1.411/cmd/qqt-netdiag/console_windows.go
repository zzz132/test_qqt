package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	consoleKernel32        = syscall.NewLazyDLL("kernel32.dll")
	procGetConsoleCP       = consoleKernel32.NewProc("GetConsoleCP")
	procSetConsoleCP       = consoleKernel32.NewProc("SetConsoleCP")
	procGetConsoleOutputCP = consoleKernel32.NewProc("GetConsoleOutputCP")
	procSetConsoleOutputCP = consoleKernel32.NewProc("SetConsoleOutputCP")
	procPeekConsoleInputW  = consoleKernel32.NewProc("PeekConsoleInputW")
	procReadConsoleInputW  = consoleKernel32.NewProc("ReadConsoleInputW")
)

type inputRecord struct {
	EventType uint16
	_         uint16
	Event     [16]byte
}

type keyEventRecord struct {
	KeyDown         int32
	RepeatCount     uint16
	VirtualKeyCode  uint16
	VirtualScanCode uint16
	UnicodeChar     uint16
	ControlKeyState uint32
}

// setupConsoleUTF8 switches the attached console to UTF-8 for our own output and
// input, and restores the previous code pages on exit.
func setupConsoleUTF8() func() {
	inputCP, _, _ := procGetConsoleCP.Call()
	outputCP, _, _ := procGetConsoleOutputCP.Call()
	changedInput, changedOutput := false, false
	if inputCP != 0 && inputCP != 65001 {
		procSetConsoleCP.Call(65001)
		changedInput = true
	}
	if outputCP != 0 && outputCP != 65001 {
		procSetConsoleOutputCP.Call(65001)
		changedOutput = true
	}
	return func() {
		if changedInput {
			procSetConsoleCP.Call(inputCP)
		}
		if changedOutput {
			procSetConsoleOutputCP.Call(outputCP)
		}
	}
}

func stdinIsConsole() bool {
	var mode uint32
	return syscall.GetConsoleMode(syscall.Stdin, &mode) == nil
}

// readConsoleLine reads exactly one line byte by byte so that no read-ahead
// steals key events from the sampling phase.
func readConsoleLine() (string, error) {
	var buffer []byte
	one := make([]byte, 1)
	for {
		n, err := os.Stdin.Read(one)
		if n > 0 {
			switch one[0] {
			case '\n':
				return strings.TrimSpace(string(buffer)), nil
			case '\r':
				// ignore CR; LF follows
			default:
				buffer = append(buffer, one[0])
				if len(buffer) > 4096 {
					return strings.TrimSpace(string(buffer)), nil
				}
			}
		}
		if err != nil {
			return strings.TrimSpace(string(buffer)), err
		}
	}
}

// pollEnterKey consumes pending console input and reports whether Enter was
// pressed. It never takes focus and does not read screen contents.
func pollEnterKey() bool {
	for i := 0; i < 32; i++ {
		var record inputRecord
		var read uint32
		ok, _, _ := procPeekConsoleInputW.Call(
			uintptr(syscall.Stdin),
			uintptr(unsafe.Pointer(&record)),
			1,
			uintptr(unsafe.Pointer(&read)),
		)
		if ok == 0 || read == 0 {
			return false
		}
		enter := false
		if record.EventType == 0x0001 {
			key := (*keyEventRecord)(unsafe.Pointer(&record.Event[0]))
			if key.KeyDown != 0 && (key.VirtualKeyCode == 0x0D || key.UnicodeChar == '\r') {
				enter = true
			}
		}
		var consumed uint32
		procReadConsoleInputW.Call(
			uintptr(syscall.Stdin),
			uintptr(unsafe.Pointer(&record)),
			1,
			uintptr(unsafe.Pointer(&consumed)),
		)
		if enter {
			return true
		}
	}
	return false
}

func flushConsoleInput() {
	for i := 0; i < 64; i++ {
		var record inputRecord
		var read uint32
		ok, _, _ := procPeekConsoleInputW.Call(
			uintptr(syscall.Stdin),
			uintptr(unsafe.Pointer(&record)),
			1,
			uintptr(unsafe.Pointer(&read)),
		)
		if ok == 0 || read == 0 {
			return
		}
		var consumed uint32
		procReadConsoleInputW.Call(
			uintptr(syscall.Stdin),
			uintptr(unsafe.Pointer(&record)),
			1,
			uintptr(unsafe.Pointer(&consumed)),
		)
	}
}

func countdown(seconds int, message string) {
	fmt.Print(message)
	for remaining := seconds; remaining > 0; remaining-- {
		fmt.Printf(" %d", remaining)
		time.Sleep(time.Second)
	}
	fmt.Println()
}

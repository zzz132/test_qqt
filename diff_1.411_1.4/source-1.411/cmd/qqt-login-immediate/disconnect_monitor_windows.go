//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"golang.org/x/sys/windows"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"qqtang/internal/accountauth"
	"qqtang/internal/disconnectconfirm"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"
)

// This mailbox contains no credential. Its contents are untrusted until the
// challenge, password identity, generation, expiry and server MAC all match.
type disconnectMailbox struct {
	Challenge             [16]byte
	UIN, Pending, Section uint32
	Arm                   string
}

func readDisconnectMailbox(pid uint32) (out disconnectMailbox, ok bool) {
	name, _ := windows.UTF16PtrFromString(fmt.Sprintf("Local\\QQTang.Disconnect.v1.%d", pid))
	h, _, _ := dcKernel.NewProc("OpenFileMappingW").Call(4, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return
	}
	defer windows.CloseHandle(windows.Handle(h))
	p, _, _ := dcKernel.NewProc("MapViewOfFile").Call(h, 4, 0, 0, 560)
	if p == 0 {
		return
	}
	defer dcKernel.NewProc("UnmapViewOfFile").Call(p)
	live := unsafe.Slice((*byte)(unsafe.Pointer(p)), 560)
	first := atomic.LoadUint32((*uint32)(unsafe.Pointer(p + 8)))
	if first&1 != 0 {
		return
	}
	b := append([]byte(nil), live...)
	if first != atomic.LoadUint32((*uint32)(unsafe.Pointer(p+8))) || binary.LittleEndian.Uint32(b[8:]) != first || binary.LittleEndian.Uint32(b) != 0x31434451 || binary.LittleEndian.Uint32(b[4:]) != 1 {
		return
	}
	n := binary.LittleEndian.Uint32(b[32:])
	if n > 500 {
		return
	}
	out.UIN = binary.LittleEndian.Uint32(b[12:])
	copy(out.Challenge[:], b[16:32])
	out.Arm = string(b[36 : 36+n])
	out.Pending = binary.LittleEndian.Uint32(b[548:])
	out.Section = binary.LittleEndian.Uint32(b[552:])
	return out, true
}
func queryDisconnect(ctx context.Context, address string, key []byte, a disconnectconfirm.Arm) (byte, error) {
	r := disconnectconfirm.Request{UIN: a.UIN, Identity: a.Identity, Generation: a.Generation}
	if _, err := rand.Read(r.Nonce[:]); err != nil {
		return 0, err
	}
	packet, err := disconnectconfirm.EncodeRequest(key, r)
	if err != nil {
		return 0, err
	}
	c, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", address)
	if err != nil {
		return 0, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(4 * time.Second))
	if _, err = c.Write(packet); err != nil {
		return 0, err
	}
	reply := make([]byte, disconnectconfirm.ResponseSize)
	if _, err = io.ReadFull(c, reply); err != nil {
		return 0, err
	}
	response, err := disconnectconfirm.DecodeResponse(key, reply, r)
	if err != nil {
		return 0, err
	}
	if response.ServerTime <= 0 || time.Now().Unix() >= a.Expires {
		return 0, fmt.Errorf("expired confirmation")
	}
	return response.State, nil
}

var dcUser = windows.NewLazySystemDLL("user32.dll")
var dcKernel = windows.NewLazySystemDLL("kernel32.dll")

type dcPoint struct{ X, Y int32 }
type dcMessage struct {
	Window         uintptr
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          dcPoint
	Private        uint32
}
type dcClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClassExtra, WindowExtra            int32
	Instance, Icon, Cursor, Background uintptr
	Menu, Name                         *uint16
	SmallIcon                          uintptr
}
type dcUI struct {
	mu           sync.Mutex
	hwnd, label  uintptr
	text         string
	retry        chan struct{}
	closeGame    func(bool)
	callback     uintptr
	showOnCreate bool
}

func dcString(s string) *uint16 { p, _ := windows.UTF16PtrFromString(s); return p }
func (a *dcUI) setStatus(text string) {
	a.mu.Lock()
	a.text = text
	hwnd := a.hwnd
	a.mu.Unlock()
	if hwnd != 0 {
		dcUser.NewProc("PostMessageW").Call(hwnd, 0x8001, 0, 0)
	}
}
func (a *dcUI) showConfirmed(text string) {
	a.setStatus(text)
	a.mu.Lock()
	a.showOnCreate = true
	hwnd := a.hwnd
	a.mu.Unlock()
	if hwnd != 0 {
		dcUser.NewProc("ShowWindow").Call(hwnd, 4)
	}
}
func (a *dcUI) clearStatus() {
	a.setStatus("")
	a.mu.Lock()
	a.showOnCreate = false
	hwnd := a.hwnd
	a.mu.Unlock()
	if hwnd != 0 {
		dcUser.NewProc("ShowWindow").Call(hwnd, 0)
	}
}
func (a *dcUI) run(ctx context.Context) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	a.callback = windows.NewCallback(func(hwnd uintptr, msg uint32, w, l uintptr) uintptr {
		switch msg {
		case 0x8001:
			a.mu.Lock()
			text := a.text
			label := a.label
			a.mu.Unlock()
			if label != 0 {
				dcUser.NewProc("SetWindowTextW").Call(label, uintptr(unsafe.Pointer(dcString(text))))
			}
			return 0
		case 0x8003:
			if l == 0x202 || l == 0x205 {
				dcUser.NewProc("ShowWindow").Call(hwnd, 5)
			}
			return 0
		case 0x111:
			switch w & 0xffff {
			case 1:
				select {
				case a.retry <- struct{}{}:
				default:
				}
			case 2:
				go a.closeGame(true)
			case 3:
				go a.closeGame(false)
			}
			return 0
		case 0x10:
			dcUser.NewProc("ShowWindow").Call(hwnd, 0)
			return 0
		case 0x8002:
			dcUser.NewProc("DestroyWindow").Call(hwnd)
			return 0
		case 2:
			dcTray(hwnd, false)
			dcUser.NewProc("PostQuitMessage").Call(0)
			return 0
		}
		r, _, _ := dcUser.NewProc("DefWindowProcW").Call(hwnd, uintptr(msg), w, l)
		return r
	})
	instance, _, _ := dcKernel.NewProc("GetModuleHandleW").Call(0)
	className := dcString(fmt.Sprintf("QQTangDisconnectConfirmation%d", os.Getpid()))
	cls := dcClass{Size: uint32(unsafe.Sizeof(dcClass{})), Proc: a.callback, Instance: instance, Background: 6, Name: className}
	atom, _, _ := dcUser.NewProc("RegisterClassExW").Call(uintptr(unsafe.Pointer(&cls)))
	if atom == 0 {
		return
	}
	hwnd, _, _ := dcUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(dcString("QQ堂启动器 · 连接确认"))), 0x00ca0000, 100, 100, 560, 205, 0, 0, instance, 0)
	if hwnd == 0 {
		return
	}
	create := func(class, text string, x, y, w, h, id uintptr) uintptr {
		r, _, _ := dcUser.NewProc("CreateWindowExW").Call(0, uintptr(unsafe.Pointer(dcString(class))), uintptr(unsafe.Pointer(dcString(text))), 0x50000000, x, y, w, h, hwnd, id, instance, 0)
		return r
	}
	label := create("STATIC", "", 20, 18, 510, 65, 0)
	create("BUTTON", "再次确认", 20, 105, 130, 32, 1)
	create("BUTTON", "重新登录", 175, 105, 130, 32, 2)
	create("BUTTON", "退出游戏", 330, 105, 130, 32, 3)
	a.mu.Lock()
	a.hwnd = hwnd
	a.label = label
	initialText := a.text
	show := a.showOnCreate
	a.mu.Unlock()
	a.setStatus(initialText)
	dcTray(hwnd, true)
	if show {
		dcUser.NewProc("ShowWindow").Call(hwnd, 4)
	}
	go func() { <-ctx.Done(); dcUser.NewProc("PostMessageW").Call(hwnd, 0x8002, 0, 0) }()
	var m dcMessage
	for {
		r, _, _ := dcUser.NewProc("GetMessageW").Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		dcUser.NewProc("TranslateMessage").Call(uintptr(unsafe.Pointer(&m)))
		dcUser.NewProc("DispatchMessageW").Call(uintptr(unsafe.Pointer(&m)))
	}
	a.mu.Lock()
	a.hwnd = 0
	a.label = 0
	a.mu.Unlock()
}

// Only a handle to the launcher-owned Client.exe is used. Reconnect never
// authenticates again silently: it closes normally, waits, and opens login.
func startDisconnectMonitor(ctx context.Context, pid, uin uint32, address string, master []byte) error {
	key, err := disconnectconfirm.DeriveKey(master)
	if err != nil {
		return err
	}
	identity, err := accountauth.AdventureSessionID(master)
	if err != nil {
		clear(key)
		return err
	}
	process, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		clear(key)
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		windows.CloseHandle(process)
		clear(key)
		return err
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(exe)))
	var image [32768]uint16
	n := uint32(len(image))
	if windows.QueryFullProcessImageName(process, 0, &image[0], &n) != nil || !strings.EqualFold(filepath.Clean(windows.UTF16ToString(image[:n])), filepath.Join(root, "runtime", "client-patched", "Client.exe")) {
		windows.CloseHandle(process)
		clear(key)
		return fmt.Errorf("confirmation target is not this installed client")
	}
	var closeMu sync.Mutex
	processClosed := false
	ui := &dcUI{retry: make(chan struct{}, 1)}
	ui.closeGame = func(reconnect bool) {
		closeMu.Lock()
		defer closeMu.Unlock()
		if processClosed {
			return
		}
		if state, _ := windows.WaitForSingleObject(process, 0); state != uint32(windows.WAIT_TIMEOUT) {
			return
		}
		callback := windows.NewCallback(func(hwnd, l uintptr) uintptr {
			var owner uint32
			dcUser.NewProc("GetWindowThreadProcessId").Call(hwnd, uintptr(unsafe.Pointer(&owner)))
			if owner == pid {
				dcUser.NewProc("PostMessageW").Call(hwnd, 0x10, 0, 0)
			}
			return 1
		})
		dcUser.NewProc("EnumWindows").Call(callback, 0)
		if state, _ := windows.WaitForSingleObject(process, 10000); state != windows.WAIT_OBJECT_0 {
			ui.setStatus("游戏尚未完成退出，请先在游戏中主动退出。")
			return
		}
		if reconnect {
			_ = exec.Command(filepath.Join(root, "QQTang-Client.exe")).Start()
		}
	}
	monitorContext, stopMonitor := context.WithCancel(ctx)
	go ui.run(monitorContext)
	go func() {
		defer clear(key)
		defer stopMonitor()
		defer func() { closeMu.Lock(); processClosed = true; windows.CloseHandle(process); closeMu.Unlock() }()
		decision := disconnectDecision{}
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			manual := false
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			case <-ui.retry:
				manual = true
			}
			if state, _ := windows.WaitForSingleObject(process, 0); state != uint32(windows.WAIT_TIMEOUT) {
				return
			}
			m, ok := readDisconnectMailbox(pid)
			if ok && (m.UIN != uin || m.Pending == 0) {
				ui.clearStatus()
			}
			if !ok || m.UIN != uin || m.Pending == 0 {
				continue
			}
			decision.refresh(m.Challenge, m.Pending)
			if !decision.due(time.Now(), manual) {
				continue
			}
			// A replacement arm/challenge arriving during I/O invalidates that result.
			arm, err := disconnectconfirm.ParseArm(key, m.Arm)
			state := byte(disconnectconfirm.Unknown)
			if err == nil && arm.UIN == uin && arm.Identity == identity && arm.Challenge == m.Challenge && arm.Expires > time.Now().Unix() && arm.Expires <= time.Now().Unix()+86400 {
				state, _ = queryDisconnect(ctx, address, key, arm)
			}
			latest, ok := readDisconnectMailbox(pid)
			if !ok || !sameDisconnectScope(m, latest) {
				continue
			}
			autoShow := decision.accept(state, time.Now())
			switch state {
			case disconnectconfirm.Alive:
				ui.clearStatus()
			case disconnectconfirm.Closed:
				if autoShow {
					ui.showConfirmed("服务器已确认本次小区连接结束。\r\n可以重新登录，或退出游戏。")
				}
			default:
				ui.setStatus("正在等待服务器确认连接状态，尚未判定掉线。\r\n可以继续等待、再次确认，或主动重新登录/退出。")
			}
		}
	}()
	return nil
}

type dcTrayData struct {
	Size               uint32
	Window             uintptr
	ID, Flags, Message uint32
	Icon               uintptr
	Tip                [128]uint16
	State, Mask        uint32
	Info               [256]uint16
	Version            uint32
	Title              [64]uint16
	InfoFlags          uint32
	Guid               [16]byte
	BalloonIcon        uintptr
}

func dcTray(hwnd uintptr, add bool) {
	d := dcTrayData{Size: uint32(unsafe.Sizeof(dcTrayData{})), Window: hwnd, ID: 1}
	op := uintptr(2)
	if add {
		op = 0
		d.Flags = 7
		d.Message = 0x8003
		d.Icon, _, _ = dcUser.NewProc("LoadIconW").Call(0, 32512)
		tip, _ := windows.UTF16FromString("QQ堂连接确认（点击查看）")
		copy(d.Tip[:], tip)
	}
	windows.NewLazySystemDLL("shell32.dll").NewProc("Shell_NotifyIconW").Call(op, uintptr(unsafe.Pointer(&d)))
}

//go:build windows

package main

import (
	"context"
	"fmt"
	"runtime"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"qqtang/internal/disconnectdiag"
)

const (
	guiStatusMessage = 0x8001
	guiDoneMessage   = 0x8002

	wmCreate            = 0x0001
	wmDestroy           = 0x0002
	wmClose             = 0x0010
	wmCommand           = 0x0111
	wmSetFont           = 0x0030
	wmKeyDown           = 0x0100
	wmApp               = 0x8000
	vkTab               = 0x09
	swShow              = 5
	swShowNoActivate    = 4
	swShowMinNoActivate = 7
	swShowNormal        = 1
	wsChild             = 0x40000000
	wsVisible           = 0x10000000
	wsTabStop           = 0x00010000
	wsCaption           = 0x00C00000
	wsSysMenu           = 0x00080000
	wsMinimize          = 0x00020000
	wsOverlapped        = 0x00000000
	wsExControlParent   = 0x00010000
	wsExAppWindow       = 0x00040000
	bsPushButton        = 0x00000000
	ssLeft              = 0x00000000
	colorWindow         = 5
	defaultGUIFont      = 17
	idiApplication      = 32512
	swpNoActivate       = 0x0010
	swpNoZOrder         = 0x0004

	commandMark = 1
	commandOpen = 2
	commandStop = 3
)

var (
	user32   = windows.NewLazySystemDLL("user32.dll")
	gdi32    = windows.NewLazySystemDLL("gdi32.dll")
	kernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassEx    = user32.NewProc("RegisterClassExW")
	procCreateWindowEx     = user32.NewProc("CreateWindowExW")
	procDefWindowProc      = user32.NewProc("DefWindowProcW")
	procDestroyWindow      = user32.NewProc("DestroyWindow")
	procShowWindow         = user32.NewProc("ShowWindow")
	procUpdateWindow       = user32.NewProc("UpdateWindow")
	procGetMessage         = user32.NewProc("GetMessageW")
	procTranslateMessage   = user32.NewProc("TranslateMessage")
	procDispatchMessage    = user32.NewProc("DispatchMessageW")
	procIsDialogMessage    = user32.NewProc("IsDialogMessageW")
	procPostMessage        = user32.NewProc("PostMessageW")
	procPostQuitMessage    = user32.NewProc("PostQuitMessage")
	procSendMessage        = user32.NewProc("SendMessageW")
	procSetWindowText      = user32.NewProc("SetWindowTextW")
	procIsWindowEnabled    = user32.NewProc("IsWindowEnabled")
	procEnableWindow       = user32.NewProc("EnableWindow")
	procSetFocus           = user32.NewProc("SetFocus")
	procGetFocus           = user32.NewProc("GetFocus")
	procSetWindowPos       = user32.NewProc("SetWindowPos")
	procGetSystemMetrics   = user32.NewProc("GetSystemMetrics")
	procGetSysColorBrush   = user32.NewProc("GetSysColorBrush")
	procLoadIcon           = user32.NewProc("LoadIconW")
	procLoadCursor         = user32.NewProc("LoadCursorW")
	procMessageBox         = user32.NewProc("MessageBoxW")
	procSetProcessDPIAware = user32.NewProc("SetProcessDPIAware")
	procSetDpiAwareness    = user32.NewProc("SetProcessDpiAwarenessContext")
	procGetDpiForSystem    = user32.NewProc("GetDpiForSystem")
	procGetStockObject     = gdi32.NewProc("GetStockObject")
	procGetModuleHandle    = kernel32.NewProc("GetModuleHandleW")
)

type wndClassEx struct {
	Size       uint32
	Style      uint32
	WndProc    uintptr
	ClsExtra   int32
	WndExtra   int32
	Instance   windows.Handle
	Icon       windows.Handle
	Cursor     windows.Handle
	Background windows.Handle
	MenuName   *uint16
	ClassName  *uint16
	IconSm     windows.Handle
}

type point struct{ X, Y int32 }

type msg struct {
	Hwnd    windows.Handle
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      point
}

type application struct {
	mu            sync.Mutex
	status        disconnectdiag.Status
	done          bool
	finalErr      error
	marked        time.Time
	stopRequested bool
	closing       bool

	hwnd        windows.Handle
	statusText  windows.Handle
	auxText     windows.Handle
	sessionText windows.Handle
	hintText    windows.Handle
	markButton  windows.Handle
	openButton  windows.Handle
	stopButton  windows.Handle
	font        windows.Handle

	cancel     context.CancelFunc
	markCh     chan struct{}
	sessionDir string
	dpi        int32
}

var currentApp *application

func runGUI(ctx context.Context, cancel context.CancelFunc, cfg *disconnectdiag.Config, deps disconnectdiag.Deps) int {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	enableDPIAwareness()
	markCh := make(chan struct{}, 4)
	deps.Mark = markCh
	app := &application{cancel: cancel, markCh: markCh, sessionDir: cfg.Output, dpi: dpi()}
	currentApp = app
	if err := app.createWindow(cfg.Background); err != nil {
		messageBox("QQ堂掉线诊断", "无法创建窗口：\r\n"+err.Error())
		return 1
	}
	go func() {
		err := disconnectdiag.Run(ctx, cfg, deps, app.setStatus)
		app.finish(err)
		app.post(guiDoneMessage)
	}()
	if !cfg.Background {
		app.focusFirst()
	}
	app.messageLoop()
	currentApp = nil
	return 0
}

func (a *application) scaled(v int32) int32 {
	if a.dpi <= 0 {
		return v
	}
	return v * a.dpi / 96
}

func (a *application) createWindow(background bool) error {
	instance, _, _ := procGetModuleHandle.Call(0)
	className, _ := windows.UTF16PtrFromString("QQTangDisconnectWatch")
	title, _ := windows.UTF16PtrFromString("QQ堂掉线诊断")
	icon, _, _ := procLoadIcon.Call(0, uintptr(idiApplication))
	cursor, _, _ := procLoadCursor.Call(0, 32512)
	brush, _, _ := procGetSysColorBrush.Call(colorWindow)
	wc := wndClassEx{
		Style:      0x0001 | 0x0002,
		WndProc:    windows.NewCallback(wndProc),
		Instance:   windows.Handle(instance),
		Icon:       windows.Handle(icon),
		Cursor:     windows.Handle(cursor),
		Background: windows.Handle(brush),
		ClassName:  className,
		IconSm:     windows.Handle(icon),
	}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if atom, _, err := procRegisterClassEx.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return err
	}
	width := a.scaled(600)
	height := a.scaled(316)
	screenW, _, _ := procGetSystemMetrics.Call(0)
	screenH, _, _ := procGetSystemMetrics.Call(1)
	x := (int32(screenW) - width) / 2
	y := (int32(screenH) - height) / 2
	hwnd, _, err := procCreateWindowEx.Call(
		wsExControlParent|wsExAppWindow,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(title)),
		wsOverlapped|wsCaption|wsSysMenu|wsMinimize,
		uintptr(x), uintptr(y), uintptr(width), uintptr(height),
		0, 0, instance, 0,
	)
	if hwnd == 0 {
		return err
	}
	a.hwnd = windows.Handle(hwnd)
	a.font = a.makeFont()
	a.statusText = a.makeStatic("状态：正在启动…", 14, 12, 560, 56)
	a.auxText = a.makeStatic("辅机优化观测：尚无有效辅机样本（等待只读计数；不判失效）", 14, 74, 560, 80)
	a.sessionText = a.makeStatic("记录：正在创建会话目录…", 14, 160, 560, 18)
	a.hintText = a.makeStatic("只观察确切 Client.exe 与本机网络摘要；不读账号、聊天或包载荷。", 14, 180, 560, 18)
	a.markButton = a.makeButton("标记刚刚掉线", commandMark, 14, 210, 170, 36)
	a.openButton = a.makeButton("打开记录", commandOpen, 198, 210, 140, 36)
	a.stopButton = a.makeButton("停止并退出", commandStop, 352, 210, 150, 36)
	if background {
		// Minimized, taskbar-visible, never activated. The user can restore it
		// with a normal taskbar click and stop the tool there. Call ShowWindow
		// twice because Start-Process -WindowStyle Hidden may override the
		// first call through STARTUPINFO; the second call restores the
		// minimized taskbar entry without activating it.
		procShowWindow.Call(hwnd, swShowMinNoActivate)
		procShowWindow.Call(hwnd, swShowMinNoActivate)
		procSetWindowPos.Call(hwnd, 0, uintptr(x), uintptr(y), uintptr(width), uintptr(height), swpNoActivate|swpNoZOrder)
	} else {
		procShowWindow.Call(hwnd, swShow)
	}
	procUpdateWindow.Call(hwnd)
	return nil
}

func (a *application) makeFont() windows.Handle {
	font, _, _ := procGetStockObject.Call(defaultGUIFont)
	return windows.Handle(font)
}

func (a *application) makeStatic(text string, x, y, w, h int32) windows.Handle {
	className, _ := windows.UTF16PtrFromString("STATIC")
	value, _ := windows.UTF16PtrFromString(text)
	instance, _, _ := procGetModuleHandle.Call(0)
	hwnd, _, _ := procCreateWindowEx.Call(
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(value)),
		wsChild|wsVisible|ssLeft,
		uintptr(a.scaled(x)), uintptr(a.scaled(y)), uintptr(a.scaled(w)), uintptr(a.scaled(h)),
		uintptr(a.hwnd), 0, instance, 0,
	)
	handle := windows.Handle(hwnd)
	procSendMessage.Call(hwnd, wmSetFont, uintptr(a.font), 1)
	return handle
}

func (a *application) makeButton(text string, id int32, x, y, w, h int32) windows.Handle {
	className, _ := windows.UTF16PtrFromString("BUTTON")
	value, _ := windows.UTF16PtrFromString(text)
	instance, _, _ := procGetModuleHandle.Call(0)
	hwnd, _, _ := procCreateWindowEx.Call(
		0, uintptr(unsafe.Pointer(className)), uintptr(unsafe.Pointer(value)),
		wsChild|wsVisible|wsTabStop|bsPushButton,
		uintptr(a.scaled(x)), uintptr(a.scaled(y)), uintptr(a.scaled(w)), uintptr(a.scaled(h)),
		uintptr(a.hwnd), uintptr(id), instance, 0,
	)
	procSendMessage.Call(hwnd, wmSetFont, uintptr(a.font), 1)
	return windows.Handle(hwnd)
}

func (a *application) messageLoop() {
	var m msg
	for {
		r, _, _ := procGetMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) == -1 || r == 0 {
			return
		}
		if handled, _, _ := procIsDialogMessage.Call(uintptr(a.hwnd), uintptr(unsafe.Pointer(&m))); handled != 0 {
			continue
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessage.Call(uintptr(unsafe.Pointer(&m)))
	}
}

func (a *application) setStatus(s disconnectdiag.Status) {
	a.mu.Lock()
	a.status = s
	a.mu.Unlock()
	a.post(guiStatusMessage)
}

func (a *application) finish(err error) {
	a.mu.Lock()
	a.done = true
	a.finalErr = err
	a.mu.Unlock()
}

func (a *application) post(message uint32) {
	if a.hwnd != 0 {
		procPostMessage.Call(uintptr(a.hwnd), uintptr(message), 0, 0)
	}
}

func (a *application) refreshLabels() {
	a.mu.Lock()
	status := a.status
	marked := a.marked
	done := a.done
	finalErr := a.finalErr
	a.mu.Unlock()
	state := "等待游戏"
	switch status.State {
	case disconnectdiag.StateMonitoring:
		state = "正在监测"
	case disconnectdiag.StateQueryFailed:
		state = "查询失败"
	case disconnectdiag.StateEnded:
		state = "已结束"
	}
	text := "状态：" + state
	if status.Detail != "" {
		text += "\r\n" + status.Detail
	}
	if done && finalErr != nil {
		text += "\r\n摘要写入错误：" + finalErr.Error()
	}
	if !marked.IsZero() {
		text += "\r\n最近手动标记：" + marked.Format("15:04:05")
	}
	setText(a.statusText, text)
	setText(a.auxText, auxLabel(status.Aux))
	dir := status.SessionDir
	if dir == "" {
		dir = a.sessionDir
	}
	if dir != "" {
		setText(a.sessionText, "记录："+dir)
	}
	if done {
		setText(a.stopButton, "关闭")
		procEnableWindow.Call(uintptr(a.markButton), 0)
		procEnableWindow.Call(uintptr(a.stopButton), 1)
		procEnableWindow.Call(uintptr(a.openButton), 1)
	}
}

func auxLabel(aux disconnectdiag.AuxObservation) string {
	state := "尚无有效辅机样本"
	switch aux.State {
	case disconnectdiag.AuxCountersMoving:
		state = "有分支计数增长（各环节独立观察）"
	case disconnectdiag.AuxCountersNoMove:
		state = "计数已取得，窗口内未见增长（不判失效）"
	case disconnectdiag.AuxHookIncomplete:
		state = "辅机钩子未安装/已变化（事实）"
	case disconnectdiag.AuxNonValidSample:
		state = "当前非有效辅机样本（不判失效）"
	case disconnectdiag.AuxHostMode:
		state = "主机模式（辅机优化不适用）"
	case disconnectdiag.AuxUnknownVersion:
		state = "版本/hash/模块头未知（未读内存）"
	case disconnectdiag.AuxReadUnknown:
		state = "只读计数读取失败（unknown）"
	}
	text := "辅机优化观测：" + state
	if n := aux.Native; n != nil {
		text += fmt.Sprintf("\r\naccepted %d · autonomyTicks %d · autonomyDraws %d",
			n.Counters.Accepted, n.Autonomy.Ticks, n.Autonomy.Draws)
		text += fmt.Sprintf("\r\n钩子 %d/5（移动 %d/4 · 绘制 %d/1）· 代 %d",
			n.MovementHooks+n.DrawHooks, n.MovementHooks, n.DrawHooks, n.Generation)
		if r := n.Records; r.Valid > 0 {
			if r.Kind1 == 0 {
				text += fmt.Sprintf("\r\n记录%d（尚无绘制样本）· 最多记录 %s", r.Valid, r.MainReason())
			} else {
				text += fmt.Sprintf("\r\n记录%d（绘制%d）· 偏移零%d/非零%d · 最大%d/%dpx · 最多记录 %s",
					r.Valid, r.Kind1, r.Kind1ZeroOffset, r.Kind1NonZeroOffset, r.MaxAbsDX, r.MaxAbsDY, r.MainReason())
			}
		} else if r.Examined > 0 && r.Unknown > 0 {
			text += fmt.Sprintf("\r\n记录 %d 条 unknown（未用旧场景）", r.Unknown)
		}
	} else if aux.Detail != "" {
		text += "\r\n" + truncateRunes(aux.Detail, 180)
	}
	return text
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func setText(h windows.Handle, text string) {
	value, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	procSetWindowText.Call(uintptr(h), uintptr(unsafe.Pointer(value)))
}

func (a *application) focusFirst() {
	procSetFocus.Call(uintptr(a.markButton))
}

func (a *application) focusNext() {
	focus, _, _ := procGetFocus.Call()
	order := []windows.Handle{a.markButton, a.openButton, a.stopButton}
	index := 0
	for i, h := range order {
		if uintptr(h) == focus {
			index = (i + 1) % len(order)
			break
		}
	}
	for i := 0; i < len(order); i++ {
		candidate := order[(index+i)%len(order)]
		if enabled, _, _ := procIsWindowEnabled.Call(uintptr(candidate)); enabled != 0 {
			procSetFocus.Call(uintptr(candidate))
			return
		}
	}
}

func (a *application) onCommand(id int32) {
	switch id {
	case commandMark:
		a.mu.Lock()
		done := a.done
		a.mu.Unlock()
		if done {
			return
		}
		select {
		case a.markCh <- struct{}{}:
			a.mu.Lock()
			a.marked = time.Now()
			a.mu.Unlock()
			a.refreshLabels()
		default:
		}
	case commandOpen:
		a.mu.Lock()
		dir := a.sessionDir
		a.mu.Unlock()
		if dir == "" {
			return
		}
		if err := windows.ShellExecute(a.hwnd, windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(dir), nil, nil, swShowNormal); err != nil {
			messageBox("QQ堂掉线诊断", "无法打开记录目录：\r\n"+err.Error())
		}
	case commandStop:
		a.mu.Lock()
		done := a.done
		if done {
			a.mu.Unlock()
			procDestroyWindow.Call(uintptr(a.hwnd))
			return
		}
		a.stopRequested = true
		a.mu.Unlock()
		procEnableWindow.Call(uintptr(a.markButton), 0)
		procEnableWindow.Call(uintptr(a.stopButton), 0)
		setText(a.statusText, "状态：正在停止并保存摘要…")
		a.cancel()
	}
}

func (a *application) onClose() {
	a.mu.Lock()
	done := a.done
	a.mu.Unlock()
	if done {
		procDestroyWindow.Call(uintptr(a.hwnd))
		return
	}
	a.mu.Lock()
	a.closing = true
	a.mu.Unlock()
	procEnableWindow.Call(uintptr(a.markButton), 0)
	procEnableWindow.Call(uintptr(a.stopButton), 0)
	setText(a.statusText, "状态：正在停止并保存摘要…")
	a.cancel()
}

func (a *application) onDone() {
	a.refreshLabels()
	a.mu.Lock()
	stop := a.stopRequested
	closing := a.closing
	a.mu.Unlock()
	if stop || closing {
		procDestroyWindow.Call(uintptr(a.hwnd))
	}
}

func wndProc(hwnd, message, wparam, lparam uintptr) uintptr {
	app := currentApp
	switch uint32(message) {
	case wmCommand:
		if app != nil {
			app.onCommand(int32(wparam & 0xffff))
		}
		return 0
	case uint32(guiStatusMessage):
		if app != nil {
			app.refreshLabels()
		}
		return 0
	case uint32(guiDoneMessage):
		if app != nil {
			app.onDone()
		}
		return 0
	case wmKeyDown:
		if wparam == vkTab && app != nil {
			app.focusNext()
			return 0
		}
	case wmClose:
		if app != nil {
			app.onClose()
		}
		return 0
	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}
	result, _, _ := procDefWindowProc.Call(hwnd, message, wparam, lparam)
	return result
}

func enableDPIAwareness() {
	// DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2 = -4. Failure is harmless.
	if procSetDpiAwareness.Find() == nil {
		procSetDpiAwareness.Call(^uintptr(3))
		return
	}
	if procSetProcessDPIAware.Find() == nil {
		procSetProcessDPIAware.Call()
	}
}

func dpi() int32 {
	if procGetDpiForSystem.Find() == nil {
		if value, _, _ := procGetDpiForSystem.Call(); value != 0 {
			return int32(value)
		}
	}
	return 96
}

func messageBox(title, text string) error {
	titlePtr, err := windows.UTF16PtrFromString(title)
	if err != nil {
		return err
	}
	textPtr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return err
	}
	procMessageBox.Call(0, uintptr(unsafe.Pointer(textPtr)), uintptr(unsafe.Pointer(titlePtr)), 0x10)
	return nil
}

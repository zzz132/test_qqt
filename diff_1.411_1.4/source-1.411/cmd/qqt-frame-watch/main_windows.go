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
	"qqtang/internal/framewatch"
)

const (
	wmCommand = 0x111
	wmClose   = 0x10
	wmDestroy = 2
	wmStatus  = 0x8001
	wmDone    = 0x8002
	idRefresh = 101
	idStart   = 102
	idMark    = 103
	idStop    = 104
	idOpen    = 105
	idTarget  = 106
)

var (
	u            = windows.NewLazySystemDLL("user32.dll")
	g            = windows.NewLazySystemDLL("gdi32.dll")
	k            = windows.NewLazySystemDLL("kernel32.dll")
	register     = u.NewProc("RegisterClassExW")
	create       = u.NewProc("CreateWindowExW")
	defProc      = u.NewProc("DefWindowProcW")
	destroy      = u.NewProc("DestroyWindow")
	show         = u.NewProc("ShowWindow")
	getMessage   = u.NewProc("GetMessageW")
	translate    = u.NewProc("TranslateMessage")
	dispatch     = u.NewProc("DispatchMessageW")
	isDialog     = u.NewProc("IsDialogMessageW")
	post         = u.NewProc("PostMessageW")
	quit         = u.NewProc("PostQuitMessage")
	send         = u.NewProc("SendMessageW")
	setLabel     = u.NewProc("SetWindowTextW")
	enable       = u.NewProc("EnableWindow")
	loadIcon     = u.NewProc("LoadIconW")
	loadCursor   = u.NewProc("LoadCursorW")
	brush        = u.NewProc("GetSysColorBrush")
	moduleHandle = k.NewProc("GetModuleHandleW")
	screen       = u.NewProc("GetSystemMetrics")
	dpiContext   = u.NewProc("SetProcessDpiAwarenessContext")
	systemDPI    = u.NewProc("GetDpiForSystem")
	makeFont     = g.NewProc("CreateFontW")
	deleteObject = g.NewProc("DeleteObject")
	messageBox   = u.NewProc("MessageBoxW")
	setFocus     = u.NewProc("SetFocus")
)

type wndClass struct {
	Size, Style                        uint32
	Proc                               uintptr
	ClsExtra, WndExtra                 int32
	Instance, Icon, Cursor, Background windows.Handle
	Menu, Name                         *uint16
	SmallIcon                          windows.Handle
}
type point struct{ X, Y int32 }
type message struct {
	Window         windows.Handle
	Message        uint32
	WParam, LParam uintptr
	Time           uint32
	Point          point
	Private        uint32
}
type app struct {
	hwnd, combo, status, metrics, hint, font windows.Handle
	start, refresh, mark, stop, open         windows.Handle
	parent                                   string
	candidates                               []framewatch.Candidate
	scale                                    int32
	mu                                       sync.Mutex
	latest                                   framewatch.Status
	result                                   framewatch.Result
	finalErr                                 error
	running, closing                         bool
	cancel                                   context.CancelFunc
	marks                                    chan struct{}
	lastMark                                 time.Time
}

var current *app

func setText(h windows.Handle, s string) {
	value := windows.StringToUTF16Ptr(s)
	setLabel.Call(uintptr(h), uintptr(unsafe.Pointer(value)))
}
func enabled(h windows.Handle, v bool) {
	x := uintptr(0)
	if v {
		x = 1
	}
	enable.Call(uintptr(h), x)
}
func alert(s string) {
	value, title := windows.StringToUTF16Ptr(s), windows.StringToUTF16Ptr("QQ堂掉帧诊断")
	messageBox.Call(0, uintptr(unsafe.Pointer(value)), uintptr(unsafe.Pointer(title)), 0x10)
}

func main() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	mutex, e := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(`Local\QQTangFrameWatch-0.1`))
	if e == windows.ERROR_ALREADY_EXISTS {
		if mutex != 0 {
			windows.CloseHandle(mutex)
		}
		alert("诊断工具已经运行，请从任务栏打开已有窗口。")
		return
	}
	if e != nil {
		alert("无法启动：" + e.Error())
		return
	}
	defer windows.CloseHandle(mutex)
	parent, e := framewatch.ReportParent()
	if e != nil {
		alert("无法创建报告目录：" + e.Error())
		return
	}
	if dpiContext.Find() == nil {
		dpiContext.Call(^uintptr(3))
	}
	a := &app{parent: parent, scale: 96}
	current = a
	if systemDPI.Find() == nil {
		if v, _, _ := systemDPI.Call(); v != 0 {
			a.scale = int32(v)
		}
	}
	if e = a.createWindow(); e != nil {
		alert("无法创建窗口：" + e.Error())
		return
	}
	a.reload()
	show.Call(uintptr(a.hwnd), 5)
	setFocus.Call(uintptr(a.start))
	var m message
	for {
		v, _, _ := getMessage.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(v) <= 0 {
			break
		}
		if v, _, _ := isDialog.Call(uintptr(a.hwnd), uintptr(unsafe.Pointer(&m))); v != 0 {
			continue
		}
		translate.Call(uintptr(unsafe.Pointer(&m)))
		dispatch.Call(uintptr(unsafe.Pointer(&m)))
	}
	if a.font != 0 {
		deleteObject.Call(uintptr(a.font))
	}
	current = nil
}
func (a *app) px(n int32) uintptr { return uintptr(n * a.scale / 96) }
func (a *app) child(class, text string, id int, style uintptr, x, y, w, h int32) windows.Handle {
	inst, _, _ := moduleHandle.Call(0)
	classPtr, textValue := windows.StringToUTF16Ptr(class), windows.StringToUTF16Ptr(text)
	hwnd, _, _ := create.Call(0, uintptr(unsafe.Pointer(classPtr)), uintptr(unsafe.Pointer(textValue)), 0x40000000|0x10000000|style, a.px(x), a.px(y), a.px(w), a.px(h), uintptr(a.hwnd), uintptr(id), inst, 0)
	if hwnd != 0 {
		send.Call(hwnd, 0x30, uintptr(a.font), 1)
	}
	return windows.Handle(hwnd)
}
func (a *app) createWindow() error {
	inst, _, _ := moduleHandle.Call(0)
	icon, _, _ := loadIcon.Call(0, 32512)
	cursor, _, _ := loadCursor.Call(0, 32512)
	bg, _, _ := brush.Call(15)
	wc := wndClass{Style: 3, Proc: windows.NewCallback(windowProc), Instance: windows.Handle(inst), Icon: windows.Handle(icon), Cursor: windows.Handle(cursor), Background: windows.Handle(bg), Name: windows.StringToUTF16Ptr("QQTangFrameWatch"), SmallIcon: windows.Handle(icon)}
	wc.Size = uint32(unsafe.Sizeof(wc))
	if atom, _, e := register.Call(uintptr(unsafe.Pointer(&wc))); atom == 0 {
		return e
	}
	w, h := int32(a.px(742)), int32(a.px(488))
	sw, _, _ := screen.Call(0)
	sh, _, _ := screen.Call(1)
	x, y := (int32(sw)-w)/2, (int32(sh)-h)/2
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	title := windows.StringToUTF16Ptr("QQ堂掉帧诊断 0.2")
	hwnd, _, e := create.Call(0x10000|0x40000, uintptr(unsafe.Pointer(wc.Name)), uintptr(unsafe.Pointer(title)), 0x00c00000|0x00080000|0x00020000, uintptr(x), uintptr(y), uintptr(w), uintptr(h), 0, 0, inst, 0)
	if hwnd == 0 {
		return e
	}
	a.hwnd = windows.Handle(hwnd)
	// System font family, point size follows DPI. No downloaded fonts.
	face := windows.StringToUTF16Ptr("Microsoft YaHei UI")
	font, _, _ := makeFont.Call(uintptr(int32(-16*a.scale/96)), 0, 0, 0, 400, 0, 0, 0, 1, 0, 0, 5, 0, uintptr(unsafe.Pointer(face)))
	a.font = windows.Handle(font)
	a.child("STATIC", "1  开游戏并选进程     2  开始采集并复现卡顿     3  生成报告发回", 0, 0, 20, 18, 690, 28)
	a.combo = a.child("COMBOBOX", "", idTarget, 0x00200000|0x00010000|3, 20, 55, 562, 240)
	a.refresh = a.child("BUTTON", "刷新", idRefresh, 0x10000, 596, 54, 108, 34)
	a.status = a.child("STATIC", "准备就绪", 0, 0, 20, 108, 684, 52)
	a.metrics = a.child("STATIC", "主循环：等待采集    本人更新：等待采集\r\n世界更新：等待采集    游戏CPU：等待采集", 0, 0, 20, 174, 684, 78)
	a.hint = a.child("STATIC", "以管理员身份运行工具可采集逐帧提交与显示间隔。\r\n单次最长10分钟；开始后切回游戏，可最小化工具。\r\n只在本地生成报告，不读取账号、聊天或按键内容。", 0, 0, 20, 264, 684, 78)
	a.start = a.child("BUTTON", "开始采集", idStart, 0x10000|1, 20, 358, 152, 44)
	a.mark = a.child("BUTTON", "标记刚刚卡顿", idMark, 0x10000, 190, 358, 164, 44)
	a.stop = a.child("BUTTON", "生成报告", idStop, 0x10000, 372, 358, 152, 44)
	a.open = a.child("BUTTON", "打开报告目录", idOpen, 0x10000, 542, 358, 162, 44)
	a.child("STATIC", "主循环≠显示帧率；逐帧提交另行采集。支持辅机优化5。", 0, 0, 20, 416, 684, 22)
	for _, v := range []windows.Handle{a.combo, a.status, a.metrics, a.hint, a.start, a.refresh, a.mark, a.stop, a.open} {
		if v == 0 {
			return fmt.Errorf("原生控件创建失败")
		}
	}
	enabled(a.mark, false)
	enabled(a.stop, false)
	return nil
}
func (a *app) reload() {
	cs, e := framewatch.Discover()
	a.candidates = cs
	send.Call(uintptr(a.combo), 0x14b, 0, 0)
	for _, c := range cs {
		value := windows.StringToUTF16Ptr(fmt.Sprintf("PID %d  %s", c.PID, c.Path))
		send.Call(uintptr(a.combo), 0x143, 0, uintptr(unsafe.Pointer(value)))
	}
	if len(cs) > 0 {
		send.Call(uintptr(a.combo), 0x14e, 0, 0)
		setText(a.status, "已找到游戏，请点击“开始采集”。")
		enabled(a.start, true)
	} else {
		setText(a.status, "尚未找到游戏。请正常打开QQ堂，再点击“刷新”。")
		enabled(a.start, false)
	}
	if e != nil {
		setText(a.status, "进程列表读取失败："+e.Error())
	}
}
func (a *app) begin() {
	if a.running {
		return
	}
	index, _, _ := send.Call(uintptr(a.combo), 0x147, 0, 0)
	if int(index) < 0 || index >= uintptr(len(a.candidates)) {
		setText(a.status, "请先选择游戏进程。")
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	a.cancel = cancel
	a.marks = make(chan struct{}, 4)
	a.running = true
	a.lastMark = time.Time{}
	a.mu.Lock()
	a.result = framewatch.Result{}
	a.finalErr = nil
	a.latest = framewatch.Status{}
	a.mu.Unlock()
	enabled(a.start, false)
	enabled(a.refresh, false)
	enabled(a.combo, false)
	enabled(a.mark, true)
	enabled(a.stop, true)
	setText(a.status, "正在核对游戏版本…")
	setText(a.metrics, "读取引擎与功能模块身份，请稍候。")
	c := a.candidates[index]
	go func() {
		result, e := framewatch.Run(ctx, c, a.parent, framewatch.MaxDuration, a.marks, func(s framewatch.Status) {
			a.mu.Lock()
			a.latest = s
			a.mu.Unlock()
			post.Call(uintptr(a.hwnd), wmStatus, 0, 0)
		})
		a.mu.Lock()
		a.result = result
		a.finalErr = e
		a.mu.Unlock()
		post.Call(uintptr(a.hwnd), wmDone, 0, 0)
	}()
}
func rate(v *float64) string {
	if v == nil {
		return "未取得"
	}
	return fmt.Sprintf("%.1f", *v)
}
func (a *app) refreshStatus() {
	a.mu.Lock()
	s := a.latest
	a.mu.Unlock()
	text := fmt.Sprintf("%s · %.0f秒 · %d样本\r\n%s", s.State, s.Second, s.Samples, s.Detail)
	if s.LastMark >= 0 && s.Samples > 0 {
		text += fmt.Sprintf(" · 最近标记 %.0f秒", s.LastMark)
	}
	setText(a.status, text)
	if s.Presentation != "" {
		setText(a.hint, "画面提交："+s.Presentation+"\r\n采集中可最小化工具。复现后点击“生成报告”。")
	}
	if r := s.Rates; r != nil {
		own := rate(r.OwnUpdates)
		world := rate(r.World)
		if s.Sample.Player != nil && !s.Sample.OwnCounterSupported {
			own = "未接入计数"
		}
		if s.Sample.Player != nil && !s.Sample.WorldCounterSupported {
			world = "未启用此计数"
		}
		setText(a.metrics, fmt.Sprintf("主循环：%s Hz    本人更新：%s\r\n世界更新：%s    游戏CPU：%s%%（单核）\r\n游戏内FPS显示：%d    工具CPU：%s%%", rate(r.MainLoop), withHz(own, r.OwnUpdates), withHz(world, r.World), rate(r.CPUOneCore), s.Sample.HUDFPS, rate(r.ToolCPUOneCore)))
	}
}
func withHz(text string, v *float64) string {
	if v != nil {
		return text + " Hz"
	}
	return text
}
func (a *app) finished() {
	a.running = false
	enabled(a.start, true)
	enabled(a.refresh, true)
	enabled(a.combo, true)
	enabled(a.mark, false)
	enabled(a.stop, false)
	a.mu.Lock()
	r, e := a.result, a.finalErr
	a.mu.Unlock()
	if e != nil {
		setText(a.status, "采集已结束："+e.Error())
		if r.Directory != "" {
			setText(a.hint, "已保留采集目录，请打开报告目录查看。")
		}
	} else {
		setText(a.status, fmt.Sprintf("报告已生成 · %.0f秒 · %d样本\r\n请把报告目录中最新的ZIP发回。", r.Summary.Elapsed, r.Summary.Samples))
		setText(a.hint, "报告位置：\r\n"+r.Zip)
	}
	if a.closing {
		destroy.Call(uintptr(a.hwnd))
	}
}
func (a *app) command(id uint16) {
	switch id {
	case idRefresh:
		if !a.running {
			a.reload()
		}
	case idStart:
		a.begin()
	case idMark:
		if a.running && time.Since(a.lastMark) > time.Second {
			select {
			case a.marks <- struct{}{}:
				a.lastMark = time.Now()
				setText(a.hint, "已标记刚刚的卡顿。复现后点击“生成报告”。")
			default:
			}
		}
	case idStop:
		if a.running {
			enabled(a.stop, false)
			enabled(a.mark, false)
			setText(a.status, "正在整理报告，请稍候…")
			a.cancel()
		}
	case idOpen:
		if e := windows.ShellExecute(a.hwnd, windows.StringToUTF16Ptr("open"), windows.StringToUTF16Ptr(a.parent), nil, nil, 1); e != nil {
			setText(a.hint, "打开目录失败："+e.Error())
		}
	}
}
func windowProc(h, m, w, l uintptr) uintptr {
	a := current
	if a != nil {
		switch m {
		case wmCommand:
			a.command(uint16(w))
			return 0
		case wmStatus:
			a.refreshStatus()
			return 0
		case wmDone:
			a.finished()
			return 0
		case wmClose:
			if a.running {
				a.closing = true
				setText(a.status, "正在保存报告后关闭…")
				a.cancel()
			} else {
				destroy.Call(h)
			}
			return 0
		case wmDestroy:
			quit.Call(0)
			return 0
		}
	}
	x, _, _ := defProc.Call(h, m, w, l)
	return x
}

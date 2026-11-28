//go:build windows

package framewatch

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var performanceCounter = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryPerformanceCounter")
var performanceFrequency = windows.NewLazySystemDLL("kernel32.dll").NewProc("QueryPerformanceFrequency")

func presentationOrigin() (int64, int64) {
	var counter, frequency int64
	a, _, _ := performanceCounter.Call(uintptr(unsafe.Pointer(&counter)))
	b, _, _ := performanceFrequency.Call(uintptr(unsafe.Pointer(&frequency)))
	if a == 0 || b == 0 {
		return 0, 0
	}
	return counter, frequency
}

// Keep a read handle denying replacement, deletion and writing for the complete
// lifetime of both owned subprocesses. The only executable is this pinned file.
func openPresentationCollector(path string) (*os.File, error) {
	p, e := windows.UTF16PtrFromString(path)
	if e != nil {
		return nil, e
	}
	h, e := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if e != nil {
		return nil, e
	}
	f := os.NewFile(uintptr(h), path)
	info, e := f.Stat()
	if e != nil || info.Size() != 421312 {
		f.Close()
		return nil, errors.New("collector size mismatch")
	}
	digest := sha256.New()
	if _, e = io.Copy(digest, io.LimitReader(f, 421313)); e != nil || hex.EncodeToString(digest.Sum(nil)) != presentMonSHA {
		f.Close()
		return nil, errors.New("collector identity mismatch")
	}
	return f, nil
}

type presentationCapture struct {
	mu           sync.Mutex
	summary      PresentationSummary
	done         chan struct{}
	cmd          *exec.Cmd
	exe, session string
	file         *os.File
	finished     bool
	diagnostics  collectorDiagnostics
}

// Retain only warning flags, never the helper's paths or free-form output.
type collectorDiagnostics struct {
	tail    string
	warning bool
}

func (d *collectorDiagnostics) Write(b []byte) (int, error) {
	s := d.tail + strings.ToLower(string(b))
	for _, word := range []string{"warning", "error", "failed", "lost"} {
		if strings.Contains(s, word) {
			d.warning = true
		}
	}
	if len(s) > 32 {
		d.tail = s[len(s)-32:]
	} else {
		d.tail = s
	}
	return len(b), nil
}

func presentationCommand(exe string, args ...string) *exec.Cmd {
	c := exec.Command(exe, args...)
	c.Dir = filepath.Dir(exe)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
	// Nothing is written to the game directory or inherited console. Do not
	// retain arbitrary stderr text in reports (it can contain machine paths).
	c.Stderr = io.Discard
	return c
}

func startPresentation(pid uint32, dir string, duration time.Duration, qpcStart, frequency int64) *presentationCapture {
	exe, e := os.Executable()
	if e != nil {
		exe = ""
	} else {
		exe = filepath.Join(filepath.Dir(exe), "PresentMon-2.3.1-x64.exe")
	}
	return startPresentationAt(exe, pid, dir, duration, qpcStart, frequency)
}

func startPresentationAt(exe string, pid uint32, dir string, duration time.Duration, qpcStart, frequency int64) *presentationCapture {
	p := &presentationCapture{summary: newPresentationSummary(), done: make(chan struct{})}
	var e error
	if exe == "" || pid == 0 || qpcStart <= 0 || frequency <= 0 || duration <= 0 || duration > MaxDuration {
		e = errors.New("invalid collector configuration")
	} else {
		p.file, e = openPresentationCollector(exe)
	}
	if e != nil {
		p.summary.Detail = "配套PresentMon缺失或校验未通过，未启动提交采集。"
		close(p.done)
		return p
	}
	p.exe = exe
	p.session = fmt.Sprintf("QQTangFrameWatch-%d-%d", os.Getpid(), time.Now().UnixNano())
	f, e := os.OpenFile(filepath.Join(dir, "画面提交.jsonl"), os.O_WRONLY|os.O_TRUNC, 0600)
	if e != nil {
		p.file.Close()
		p.file = nil
		p.summary.Detail = "无法创建画面提交报告。"
		close(p.done)
		return p
	}
	p.cmd = presentationCommand(exe, "--process_id", strconv.FormatUint(uint64(pid), 10), "--output_stdout", "--v1_metrics", "--qpc_time", "--no_console_stats", "--no_track_input", "--session_name", p.session, "--timed", strconv.Itoa(int(duration.Seconds())+1), "--terminate_after_timed", "--terminate_on_proc_exit")
	p.cmd.Stderr = &p.diagnostics
	stdout, e := p.cmd.StdoutPipe()
	if e == nil {
		e = p.cmd.Start()
	}
	if e != nil {
		f.Close()
		p.file.Close()
		p.file = nil
		p.cmd = nil
		p.summary.Detail = "无法启动画面提交采集器。"
		close(p.done)
		return p
	}
	p.summary.Status = "正在采集提交事件"
	go func() {
		writer := bufio.NewWriterSize(f, 64<<10)
		s, readErr := parsePresentation(stdout, writer, pid, qpcStart, frequency)
		// A malformed or bounded stream must not leave the producer blocked on
		// a full pipe. This kills only the subprocess we just created.
		if readErr != nil || s.LimitReached {
			p.cmd.Process.Kill()
		}
		flushErr := writer.Flush()
		ferr := f.Close()
		waitErr := p.cmd.Wait()
		if readErr != nil || ferr != nil || flushErr != nil {
			s.ReadError = true
			s.Detail = "逐帧流未完整读写，已保留有效部分。"
		}
		s.ExitError = waitErr != nil
		s.CollectorWarning = p.diagnostics.warning
		if s.CollectorWarning {
			s.Notes = append(s.Notes, "采集器报告警告/错误或事件丢失提示，逐帧数据可能不完整；没有保存自由文本。")
		}
		if s.Frames == 0 {
			s.Detail = "未取得选定进程的帧事件。请以管理员身份运行工具；旧API或GDI路径也可能无法跟踪。"
		}
		p.mu.Lock()
		p.summary = s
		p.mu.Unlock()
		close(p.done)
	}()
	return p
}

func (p *presentationCapture) snapshot() PresentationSummary {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.summary
}

func (p *presentationCapture) stopSession() bool {
	if p.exe == "" || p.session == "" {
		return true
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c := presentationCommand(p.exe, "--session_name", p.session, "--terminate_existing_session", "--no_console_stats", "--no_csv")
	// This exact, random capture-owned session only. Never stop the default
	// PresentMon session or any other profiler/service on the player's machine.
	c.Stdout = io.Discard
	if e := c.Start(); e != nil {
		return false
	}
	done := make(chan error, 1)
	go func() { done <- c.Wait() }()
	select {
	case e := <-done:
		return e == nil
	case <-ctx.Done():
		c.Process.Kill()
		<-done
		return false
	}
}

func (p *presentationCapture) finish() PresentationSummary {
	if p.finished {
		return p.snapshot()
	}
	p.finished = true
	defer func() {
		if p.file != nil {
			p.file.Close()
		}
	}()
	if p.cmd != nil {
		select {
		case <-p.done:
			if !p.snapshot().ExitError {
				return p.snapshot()
			}
		default:
		}
		clean := p.stopSession()
		select {
		case <-p.done:
		case <-time.After(3 * time.Second):
			p.cmd.Process.Kill()
			<-p.done
			clean = p.stopSession() && clean
		}
		p.mu.Lock()
		p.summary.CleanupError = !clean
		p.mu.Unlock()
	}
	return p.snapshot()
}

// Only these numeric render switches are read, never whole config files.
func renderConfig(root string) map[string]int32 {
	get := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPrivateProfileIntW")
	result := make(map[string]int32)
	for _, key := range []struct {
		file, section, key, label string
		fallback                  uintptr
	}{
		{"HDUI.ini", "Renderer", "gdi", "gdi_config", 0xffffffff},
		{"GFX.ini", "public", "dirtyRect", "dirty_rect_config", 0xffffffff},
		{"HDUI.ini", "HDUI", "enabled", "hd_ui_config", 0xffffffff},
	} {
		p := filepath.Join(root, "config", key.file)
		v, _, _ := get.Call(uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(key.section))), uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(key.key))), key.fallback, uintptr(unsafe.Pointer(windows.StringToUTF16Ptr(p))))
		value := int32(v)
		if value != 0 && value != 1 {
			value = -1
		}
		result[key.label] = value
	}
	return result
}

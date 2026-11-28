//go:build windows

package launcherapp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"qqtang/internal/clientadmission"
	"qqtang/internal/inspectionreport"
)

func (manager *Manager) checkClientAdmission() error {
	started := time.Now()
	check := manager.admissionCheck
	if check == nil {
		check = clientadmission.NewScanner().Scan
	}
	r := clientadmission.CheckStartup(manager.startupCtx(), check, func(attempt int, previous clientadmission.Report) {
		manager.startupProgress("environment", fmt.Sprintf("正在检查QQ堂文件和模块（第 %d/%d 次）", attempt, clientadmission.StartupAttempts))
		if attempt > 1 {
			manager.RecordDiagnostic("运行环境复查：attempt=%d reason=%s processes=%d images=%d failures=%v process_details=%s", attempt, previous.Reason, previous.Processes, previous.Images, previous.Failures, previous.ProcessIssueSummary())
		}
	})
	if !r.Allowed() {
		manager.RecordDiagnostic("运行环境检查：verdict=%s reason=%s processes=%d images=%d failures=%v process_details=%s", r.Verdict, r.Reason, r.Processes, r.Images, r.Failures, r.ProcessIssueSummary())
		manager.reportAdmissionFailure(inspectionreport.StageStartupEnvironment, started, r)
		return errors.New(r.Message())
	}
	return nil
}

type admissionGame struct {
	handle   windows.Handle
	created  uint64
	pid      uint32
	expected string
}

func processCreated(handle windows.Handle) (uint64, error) {
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), nil
}

// Hold one verified process object throughout monitoring. Reusing its numeric
// PID for another process cannot redirect enforcement to that process.
func openAdmissionGame(pid int, expected string, created uint64) (*admissionGame, error) {
	if pid <= 0 || uint64(pid) > 0xffffffff {
		return nil, errors.New("invalid game PID")
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_INFORMATION|windows.PROCESS_VM_READ|windows.PROCESS_TERMINATE|windows.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			windows.CloseHandle(h)
		}
	}()
	b := make([]uint16, 32768)
	n := uint32(len(b))
	if err := windows.QueryFullProcessImageName(h, 0, &b[0], &n); err != nil {
		return nil, err
	}
	actualPath := windows.UTF16ToString(b[:n])
	if !strings.EqualFold(filepath.Clean(actualPath), filepath.Clean(expected)) {
		actualInfo, actualErr := os.Stat(actualPath)
		expectedInfo, expectedErr := os.Stat(expected)
		if actualErr != nil || expectedErr != nil || !os.SameFile(actualInfo, expectedInfo) {
			return nil, errors.New("game path mismatch")
		}
	}
	actual, err := processCreated(h)
	if err != nil || actual == 0 || (created != 0 && actual != created) {
		return nil, errors.New("game creation identity mismatch")
	}
	ok = true
	return &admissionGame{handle: h, created: actual, pid: uint32(pid), expected: expected}, nil
}

func (g *admissionGame) alive() bool {
	result, err := windows.WaitForSingleObject(g.handle, 0)
	return err == nil && result == uint32(windows.WAIT_TIMEOUT)
}

func (manager *Manager) startAdmissionGuard(client ProcessEntry, instance int) (entry ProcessEntry, err error) {
	started := time.Now()
	guardReason := "admission_guard_failed"
	readyFailureReported := false
	defer func() {
		if err != nil && !readyFailureReported {
			manager.reportGuardFailure(inspectionreport.StageStartupEnvironment, started, guardReason, err)
		}
	}()
	paths := manager.paths()
	core := filepath.Join(manager.root, "runtime", "bin", "qqt-launcher-core.exe")
	game, err := openAdmissionGame(client.PID, paths.client, 0)
	if err != nil {
		guardReason = "admission_guard_process_unavailable"
		return ProcessEntry{}, err
	}
	created := game.created
	windows.CloseHandle(game.handle)
	readyPath := instanceFile(paths.logs, "local-admission.ready.json", instance)
	if err := os.Remove(readyPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		guardReason = "admission_guard_ready_cleanup_failed"
		return ProcessEntry{}, err
	}
	args := []string{"-root", manager.root, "-action", "watch-client-admission", "-admission-pid", strconv.Itoa(client.PID), "-admission-created", strconv.FormatUint(created, 10), "-admission-ready", readyPath}
	pid, err := startHiddenCommand(manager.root, core, args,
		instanceFile(paths.logs, "local-admission.stdout.log", instance), instanceFile(paths.logs, "local-admission.stderr.log", instance))
	if err != nil {
		guardReason = "admission_guard_start_failed"
		return ProcessEntry{}, err
	}
	entry = ProcessEntry{PID: pid, Path: core, Instance: instance, ClientPID: client.PID}
	manager.startupProgress("environment", "正在完成本次QQ堂已加载模块复核")
	ctx, cancel := context.WithTimeout(manager.startupCtx(), clientadmission.StartupTimeout+5*time.Second)
	defer cancel()
	err = waitForFile(ctx, readyPath, func(data []byte) (bool, error) {
		ready, readyErr := manager.admissionReadyResult(started, data)
		if readyErr != nil {
			readyFailureReported = true
		}
		return ready, readyErr
	})
	if err != nil {
		guardReason = "admission_guard_ready_failed"
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			guardReason = "inspection_deadline"
		}
		_ = terminateExactProcess(pid, core)
		return ProcessEntry{}, err
	}
	if !processMatches(pid, core) {
		guardReason = "admission_guard_exited"
		return ProcessEntry{}, errors.New("运行环境检查进程提前退出")
	}
	return entry, nil
}

func (manager *Manager) admissionReadyResult(started time.Time, data []byte) (bool, error) {
	var report clientadmission.Report
	if json.Unmarshal(data, &report) != nil {
		return false, nil
	}
	if !report.Allowed() {
		// Record the actual verdict before the parent can stop the failed guard.
		manager.reportAdmissionFailure(inspectionreport.StageStartupEnvironment, started, report)
		return false, errors.New(report.Message())
	}
	return true, nil
}

// WatchClientAdmission is called only for the newly launched instance. It
// never terminates a detected third-party application or changes its memory.
func (manager *Manager) WatchClientAdmission(pid int, created uint64, readyPath string) (reported error) {
	watchStarted := time.Now()
	guardReason := "watch_scope_rejected"
	defer func() {
		if reported != nil {
			manager.reportGuardFailure(inspectionreport.StageWatchAdmission, watchStarted, guardReason, reported)
		}
	}()
	if created == 0 || filepath.Clean(filepath.Dir(readyPath)) != filepath.Clean(manager.paths().logs) {
		return errors.New("invalid admission launch identity")
	}
	game, err := openAdmissionGame(pid, manager.paths().client, created)
	if err != nil {
		guardReason = "watch_process_unavailable"
		return err
	}
	defer windows.CloseHandle(game.handle)
	scanner := clientadmission.NewScanner()
	var readyErr error
	watchContext, stopWatch := context.WithCancel(context.Background())
	defer stopWatch()
	var lastScanStarted time.Time
	report, enforce := clientadmission.StartupThenSupervise(watchContext, game.alive, func(ctx context.Context) clientadmission.Report {
		lastScanStarted = time.Now()
		return scanner.ScanProcess(ctx, game.handle, game.pid, game.created, game.expected)
	}, func(r clientadmission.Report) {
		b, err := json.Marshal(r)
		if err == nil {
			err = atomicWrite(readyPath, b)
		}
		readyErr = err
		if err != nil {
			stopWatch()
		}
	})
	if readyErr != nil {
		guardReason = "watch_ready_write_failed"
		return readyErr
	}
	if !enforce {
		return nil
	}
	manager.RecordDiagnostic("本地运行环境限制：verdict=%s reason=%s process_details=%s", report.Verdict, report.Reason, report.ProcessIssueSummary())
	// Report the real inspection cost: from the last scan start (fallback:
	// watch start), never a synthetic 0 ms.
	scanStarted := lastScanStarted
	if scanStarted.IsZero() {
		scanStarted = watchStarted
	}
	manager.reportAdmissionFailure(inspectionreport.StageWatchAdmission, scanStarted, report)
	// The retained handle targets exactly this owned game instance, even if
	// another instance uses the same executable path or a PID gets recycled.
	if err := windows.TerminateProcess(game.handle, 0x51515401); err != nil {
		guardReason = "watch_stop_failed"
		return fmt.Errorf("停止本次受限游戏实例：%w", err)
	}
	message, _ := windows.UTF16PtrFromString(report.Message())
	title, _ := windows.UTF16PtrFromString("QQ堂 · 运行环境限制")
	windows.NewLazySystemDLL("user32.dll").NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(message)), uintptr(unsafe.Pointer(title)), 0x30)
	return nil
}

// InspectClientAdmission checks only an explicitly bound game instance. The
// expected executable is fixed by this installation, never by a CLI path.
func (manager *Manager) InspectClientAdmission(ctx context.Context, pid int, created uint64) clientadmission.Report {
	started := time.Now()
	if created == 0 {
		return manager.inspectAdmissionResult(started, clientadmission.Report{Verdict: clientadmission.Incomplete, Reason: "owned_process_scope_required"})
	}
	game, err := openAdmissionGame(pid, manager.paths().client, created)
	if err != nil {
		return manager.inspectAdmissionResult(started, clientadmission.Report{Verdict: clientadmission.Incomplete, Reason: "owned_process_identity_unavailable"})
	}
	defer windows.CloseHandle(game.handle)
	return manager.inspectAdmissionResult(started, clientadmission.NewScanner().ScanProcess(ctx, game.handle, game.pid, game.created, game.expected))
}

package launcherapp

import (
	"context"
	"errors"
	"io/fs"
	"sort"
	"strconv"
	"syscall"
	"time"

	"qqtang/internal/clientadmission"
	"qqtang/internal/clientmodulepolicy"
	"qqtang/internal/inspectionreport"
)

// inspectionFailure is the sanitized subset of a local check failure that may
// be queued. Callers build it from typed report structures only; raw error
// strings, paths, accounts and process tables never enter this type.
type inspectionFailure struct {
	Stage    string
	Reason   string
	Verdict  string
	Counts   inspectionreport.Counts
	Failures []inspectionreport.FailureCode
	Modules  []inspectionreport.Module
	File     string
}

// reportInspectionFailure records a small local event synchronously, then asks
// for an asynchronous upload. It never returns an error and never influences
// the caller's admission verdict, dialog or exit code.
func (manager *Manager) reportInspectionFailure(started time.Time, failure inspectionFailure) {
	if manager == nil {
		return
	}
	event := inspectionreport.Event{
		Stage:     failure.Stage,
		Reason:    failure.Reason,
		Verdict:   failure.Verdict,
		Counts:    failure.Counts,
		Failures:  failure.Failures,
		Modules:   failure.Modules,
		File:      failure.File,
		ElapsedMS: time.Since(started).Milliseconds(),
	}
	manager.recordInspectionEvent(event)
}

func (manager *Manager) recordInspectionEvent(event inspectionreport.Event) {
	store, err := inspectionreport.Open(manager.root)
	if err != nil {
		return
	}
	installationID, err := store.InstallationID()
	if err != nil {
		return
	}
	event.InstallationID = installationID
	queued, err := store.Record(event)
	if err != nil || !queued {
		return
	}
	manager.scheduleInspectionFlush()
}

// inspectionFlushHook lets tests observe scheduling without launching a
// process. Production leaves it nil and uses the detached hidden core action.
var inspectionFlushHook func(root string)

// scheduleInspectionFlush starts a detached hidden self-process that uploads
// the queue. The parent never waits, so a closing launcher cannot drop the
// report; failures simply leave it queued for the next start.
func (manager *Manager) scheduleInspectionFlush() {
	if inspectionFlushHook != nil {
		inspectionFlushHook(manager.root)
		return
	}
	startInspectionFlushProcess(manager.root)
}

// RetryPendingInspectionReports sends any report left from an earlier failure.
// It is called only after a successful start and ignores all errors.
func (manager *Manager) RetryPendingInspectionReports() {
	if manager == nil {
		return
	}
	store, err := inspectionreport.Open(manager.root)
	if err != nil {
		return
	}
	pending, err := store.Pending()
	if err != nil || len(pending) == 0 {
		return
	}
	manager.scheduleInspectionFlush()
}

// inspectionFailureFromModuleError maps a file-inspection failure to bounded
// codes. Only the typed reason and the file basename survive.
func inspectionFailureFromModuleError(err error) inspectionFailure {
	failure := inspectionFailure{Stage: inspectionreport.StageStartupFiles, Reason: "other_error", Verdict: inspectionreport.VerdictError}
	var typed *clientmodulepolicy.Failure
	if errors.As(err, &typed) {
		failure.Reason = inspectionreport.SanitizeCode(typed.Reason, "other_error")
		failure.File = inspectionreport.SanitizeBasename(typed.Path)
	} else if err != nil {
		failure.Reason = inspectionreport.SanitizeCode(classifyInspectionError(err), "other_error")
	}
	if inspectionreport.CategoryOf(failure.Reason) == inspectionreport.CategoryTimeout {
		failure.Verdict = inspectionreport.VerdictIncomplete
	}
	return failure
}

// inspectionReasonFromError turns a local failure into a bounded reason token.
// Only an errno number or a fixed category escapes; no raw error text does.
func inspectionReasonFromError(err error) string {
	if err == nil {
		return "other_error"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "inspection_deadline"
	}
	if errors.Is(err, context.Canceled) {
		return "inspection_cancelled"
	}
	var errno syscall.Errno
	if errors.As(err, &errno) {
		if errno == syscall.Errno(5) {
			return "access_denied"
		}
		return "os_error_" + strconv.Itoa(int(uint32(errno)))
	}
	if errors.Is(err, fs.ErrPermission) {
		return "access_denied"
	}
	if errors.Is(err, fs.ErrNotExist) {
		return "file_missing"
	}
	return "other_error"
}

// inspectionGuardReason prefers a concrete errno/context code over the fixed
// per-step reason, so a permission denial is visible in the backend.
func inspectionGuardReason(fixed string, err error) string {
	reason := inspectionReasonFromError(err)
	switch reason {
	case "other_error":
		return inspectionreport.SanitizeCode(fixed, "other_error")
	}
	return reason
}

// reportGuardFailure records a failure from the admission guard itself. A
// timeout stays "incomplete"; a permission or read failure never becomes a
// cheating verdict.
func (manager *Manager) reportGuardFailure(stage string, started time.Time, fixed string, err error) {
	reason := inspectionGuardReason(fixed, err)
	verdict := inspectionreport.VerdictError
	if inspectionreport.CategoryOf(reason) == inspectionreport.CategoryTimeout {
		verdict = inspectionreport.VerdictIncomplete
	}
	manager.reportInspectionFailure(started, inspectionFailure{Stage: stage, Reason: reason, Verdict: verdict})
}

func classifyInspectionError(err error) string {
	return inspectionReasonFromError(err)
}

// inspectionFailureFromReport maps a clientadmission report. Process issues
// become at most eight module read stages with numeric RVA/read size; process
// names, PIDs, SIDs and paths are dropped.
func inspectionFailureFromReport(stage string, report clientadmission.Report) inspectionFailure {
	failure := inspectionFailure{
		Stage:   stage,
		Reason:  inspectionreport.SanitizeCode(report.Reason, "other_error"),
		Verdict: string(report.Verdict),
		Counts: inspectionreport.Counts{
			Processes: report.Processes,
			Images:    report.Images,
			CacheHits: report.CacheHits,
		},
	}
	if failure.Verdict == "" {
		failure.Verdict = inspectionreport.VerdictError
	}
	type counted struct {
		code  string
		count int
	}
	rows := make([]counted, 0, len(report.Failures))
	total := 0
	for code, count := range report.Failures {
		if count <= 0 {
			continue
		}
		rows = append(rows, counted{inspectionreport.SanitizeCode(code, "other_error"), count})
		total += count
	}
	failure.Counts.Failures = total
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].count != rows[j].count {
			return rows[i].count > rows[j].count
		}
		return rows[i].code < rows[j].code
	})
	for index, row := range rows {
		if index == inspectionreport.MaxFailures {
			break
		}
		failure.Failures = append(failure.Failures, inspectionreport.FailureCode{Code: row.code, Count: row.count})
	}
	for _, issue := range report.ProcessIssues {
		if len(failure.Modules) == inspectionreport.MaxModules {
			break
		}
		stageName := issue.ImageStage
		if stageName == "" {
			stageName = issue.Stage
		}
		module := inspectionreport.Module{
			Stage:     inspectionreport.SanitizeCode(stageName, "other_error"),
			ErrorCode: inspectionreport.SanitizeCode(issue.Error, "other_error"),
			ReadSize:  issue.ImageReadSize,
		}
		if issue.ImageRVA != nil {
			value := *issue.ImageRVA
			module.RVA = &value
		}
		failure.Modules = append(failure.Modules, module)
	}
	return failure
}

// reportModuleInspectionError records a typed file-inspection failure; a
// successful module lease needs no event.
func (manager *Manager) reportModuleInspectionError(started time.Time, err error) {
	if err == nil {
		return
	}
	manager.reportInspectionFailure(started, inspectionFailureFromModuleError(err))
}

func (manager *Manager) reportAdmissionFailure(stage string, started time.Time, report clientadmission.Report) {
	if report.Allowed() {
		return
	}
	manager.reportInspectionFailure(started, inspectionFailureFromReport(stage, report))
}

// inspectAdmissionResult records a non-allowed helper result and returns the
// report unchanged, so probe exit codes and messages keep their old values.
func (manager *Manager) inspectAdmissionResult(started time.Time, report clientadmission.Report) clientadmission.Report {
	manager.reportAdmissionFailure(inspectionreport.StageHelperAdmission, started, report)
	return report
}

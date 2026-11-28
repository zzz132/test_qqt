//go:build windows

package clientadmission

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Only this test thread receives a copy of its own token with privileges
// disabled. No privilege is enabled, no other process token is changed, and
// the original thread identity is restored before returning to the runtime.
func openOwnedFixtureWithoutDebugPrivilege(pid uint32) (windows.Handle, error) {
	runtime.LockOSThread()
	if err := windows.ImpersonateSelf(windows.SecurityImpersonation); err != nil {
		runtime.UnlockOSThread()
		return 0, err
	}
	defer func() {
		if err := windows.RevertToSelf(); err != nil {
			panic(err)
		}
		runtime.UnlockOSThread()
	}()
	var token windows.Token
	if err := windows.OpenThreadToken(windows.CurrentThread(), windows.TOKEN_QUERY|windows.TOKEN_ADJUST_PRIVILEGES, true, &token); err != nil {
		return 0, err
	}
	defer token.Close()
	if err := windows.AdjustTokenPrivileges(token, true, nil, 0, nil, nil); err != nil {
		return 0, err
	}
	return windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
}

func TestAdmissionProcessDetailsOwnedRestrictedChild(t *testing.T) {
	if os.Getenv("QQT_OWNED_PROCESS_DETAIL_CHILD") != "1" {
		return
	}
	input := bufio.NewReader(os.Stdin)
	fmt.Fprintln(os.Stdout, "WAIT")
	if _, err := input.ReadString('\n'); err != nil {
		os.Exit(21)
	}
	sd, err := windows.SecurityDescriptorFromString("D:(D;;0x00101000;;;WD)")
	if err != nil {
		os.Exit(22)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		os.Exit(23)
	}
	if err = windows.SetSecurityInfo(windows.CurrentProcess(), windows.SE_KERNEL_OBJECT, windows.DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		os.Exit(24)
	}
	fmt.Fprintln(os.Stdout, "RESTRICTED")
	if _, err = input.ReadString('\n'); err != nil {
		os.Exit(25)
	}
	os.Exit(0)
}

func TestAdmissionProcessDetailsRealAccessDeniedRemainsBlocked(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, exe, "-test.run=^TestAdmissionProcessDetailsOwnedRestrictedChild$")
	child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	child.Env = append(os.Environ(), "QQT_OWNED_PROCESS_DETAIL_CHILD=1")
	in, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	finished := false
	t.Cleanup(func() {
		in.Close()
		if !finished {
			cancel()
			_ = child.Wait()
		}
	})
	reader := bufio.NewReader(out)
	if line, e := reader.ReadString('\n'); e != nil || strings.TrimSpace(line) != "WAIT" {
		t.Fatalf("child startup: %q %v", line, e)
	}
	pid := uint32(child.Process.Pid)
	held, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, pid)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(held)
	buf := make([]uint16, 32768)
	count := uint32(len(buf))
	if err = windows.QueryFullProcessImageName(held, 0, &buf[0], &count); err != nil {
		t.Fatal(err)
	}
	identity := processIdentity{pid, filepath.Base(windows.UTF16ToString(buf[:count]))}
	if !strings.EqualFold(identity.name, filepath.Base(exe)) {
		t.Fatal("owned process identity mismatch")
	}
	if _, err = fmt.Fprintln(in, "restrict"); err != nil {
		t.Fatal(err)
	}
	if line, e := reader.ReadString('\n'); e != nil || strings.TrimSpace(line) != "RESTRICTED" {
		t.Fatalf("child restriction: %q %v", line, e)
	}
	denied, openErr := openOwnedFixtureWithoutDebugPrivilege(pid)
	if denied != 0 {
		windows.CloseHandle(denied)
	}
	if !errors.Is(openErr, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("real expected access denial missing: %v", openErr)
	}
	// Exercise the unchanged original scanner's error-to-verdict path. Do not
	// enumerate any user process table or inspect another existing process.
	original := NewScanner().scan(context.Background(), nil, openErr)
	if original.Verdict != Incomplete || original.Allowed() || original.Failures["snapshot_os_error_5"] != 1 {
		t.Fatalf("original verdict changed: %+v", original)
	}
	issues := newProcessIssueCollector()
	issues.add(ProcessIssue{PID: pid, Name: identity.name, Stage: "process_open", Error: inspectionFailure(openErr)})
	report := NewScanner().scanReported(context.Background(), nil, openErr, nil, issues)
	if report.Verdict != original.Verdict || report.Reason != original.Reason || report.Allowed() {
		t.Fatalf("permission denial policy weakened: %+v", report)
	}
	if len(report.ProcessIssues) != 1 || report.ProcessIssues[0].PID != pid || !strings.Contains(report.Message(), identity.name) || !strings.Contains(report.Message(), fmt.Sprintf("PID %d", pid)) || !strings.Contains(report.Message(), "权限不足") {
		t.Fatal(report.Message())
	}
	t.Logf("owned-child only: OpenProcess errno5; original=%s candidate=%s detail_count=%d", original.Verdict, report.Verdict, len(report.ProcessIssues))
	if _, err = fmt.Fprintln(in, "finish"); err != nil {
		t.Fatal(err)
	}
	if err = child.Wait(); err != nil {
		t.Fatal(err)
	}
	finished = true
}

func TestAdmissionProcessDetailsKnownMatchAndFileFailure(t *testing.T) {
	path := imageFile(t, "ordinary.exe", fixtureCoreExports())
	targets := []processImages{{[]string{path}, func() bool { return true }}}
	prior := newProcessIssueCollector()
	prior.add(ProcessIssue{PID: 11, Name: "unreadable.exe", Stage: "process_open", Error: "os_error_5"})
	r := NewScanner().scanReported(context.Background(), targets, windows.ERROR_ACCESS_DENIED, []processIdentity{{22, "known.exe"}}, prior)
	if r.Verdict != Denied || r.Allowed() || len(r.ProcessIssues) != 1 || r.ProcessIssues[0].PID != 22 || strings.Contains(r.Message(), "unreadable.exe") {
		t.Fatalf("known match confused with an unreadable peer: %+v", r)
	}
	missing := filepath.Join(t.TempDir(), "absent.exe")
	r = NewScanner().scanReported(context.Background(), []processImages{{[]string{missing}, func() bool { return true }}}, nil, []processIdentity{{33, ""}}, nil)
	if r.Verdict != Incomplete || len(r.ProcessIssues) != 1 || r.ProcessIssues[0].Stage != "image_read" || !strings.Contains(r.Message(), "名称无法读取（PID 33）") {
		t.Fatal(r)
	}
	if r.ProcessIssues[0].Image != "absent.exe" || !strings.Contains(r.Message(), "文件 absent.exe") {
		t.Fatal("failed image basename missing")
	}
	r = NewScanner().scanReported(context.Background(), []processImages{{[]string{path}, func() bool { return false }}}, nil, []processIdentity{{44, "exited.exe"}}, nil)
	if !r.Allowed() || len(r.ProcessIssues) != 0 {
		t.Fatal("exited process listed as a blocker")
	}
}

func TestAdmissionImageFailureDiagnosticKeepsRVAAndBlockingVerdict(t *testing.T) {
	image := fixtureCoreImport(false, false)
	const missingRVA = uint32(0x12345000)
	binary.LittleEndian.PutUint32(image[0x40c:], missingRVA)
	_, parseErr := RecognizeImage(bytes.NewReader(image), int64(len(image)))
	if parseErr == nil || inspectionFailure(parseErr) != "image_RVA_unavailable" {
		t.Fatalf("expected exact failure: %v", parseErr)
	}
	path := imageFile(t, "ordinary.dll", image)
	r := NewScanner().scanReported(context.Background(), []processImages{{[]string{path}, func() bool { return true }}}, nil, []processIdentity{{91, "host.exe"}}, nil)
	if r.Allowed() || r.Verdict != Incomplete || r.Reason != "image_inspection_unavailable" || r.Failures["image_RVA_unavailable"] != 1 || len(r.ProcessIssues) != 1 {
		t.Fatalf("image failure policy changed: %+v", r)
	}
	issue := r.ProcessIssues[0]
	if issue.Image != "ordinary.dll" || issue.ImageStage != "imports" || issue.ImageRVA == nil || *issue.ImageRVA != missingRVA || issue.ImageReadSize != 1 {
		t.Fatalf("specific parse location missing: %+v", issue)
	}
	text := r.Message()
	for _, want := range []string{"host.exe", "PID 91", "ordinary.dll", "导入表", "RVA 0x12345000", "读取 1 字节"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q: %s", want, text)
		}
	}
	if strings.Contains(text, filepath.Dir(path)) {
		t.Fatal("private absolute path leaked")
	}
}

func TestAdmissionVerifiedResourceSkipDoesNotWaiveExecutableOrUnreadableFiles(t *testing.T) {
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	path := imageFile(t, "ordinary.png", encoded.Bytes())
	s := NewScanner()
	targets := []processImages{{[]string{path}, func() bool { return true }}}
	first := s.scanReported(context.Background(), targets, nil, []processIdentity{{93, "host.exe"}}, nil)
	second := s.scanReported(context.Background(), targets, nil, []processIdentity{{93, "host.exe"}}, nil)
	if !first.Allowed() || len(first.ProcessIssues) != 0 || !second.Allowed() || second.CacheHits != 1 {
		t.Fatalf("verified resource not skipped/cached: %+v %+v", first, second)
	}
	if err := os.WriteFile(path, fixtureCoreExports(), 0600); err != nil {
		t.Fatal(err)
	}
	renamed := s.scanReported(context.Background(), targets, nil, []processIdentity{{93, "host.exe"}}, nil)
	if renamed.Allowed() || renamed.Verdict != Denied || renamed.Reason != "epl_core_exports" || renamed.CacheHits != 0 {
		t.Fatalf("renamed PE passed as a picture: %+v", renamed)
	}
	for _, name := range []string{"ordinary.ttf", "ordinary.otf", "ordinary.jpg", "ordinary.gif"} {
		fake := imageFile(t, name, fixtureCoreImport(false, false))
		r := NewScanner().scan(context.Background(), []processImages{{[]string{fake}, func() bool { return true }}}, nil)
		if r.Allowed() || r.Verdict != Denied || r.Reason != "epl_core_import" {
			t.Fatalf("extension waived PE: %s %+v", name, r)
		}
	}
	truncated := imageFile(t, "truncated.png", encoded.Bytes()[:16])
	r := NewScanner().scanReported(context.Background(), []processImages{{[]string{truncated}, func() bool { return true }}}, nil, []processIdentity{{94, "host.exe"}}, nil)
	if r.Allowed() || r.Verdict != Incomplete || len(r.ProcessIssues) != 1 || r.ProcessIssues[0].ImageStage != "resource" {
		t.Fatalf("truncated resource silently cleared: %+v", r)
	}
	if err := os.Remove(truncated); err != nil {
		t.Fatal(err)
	}
	r = NewScanner().scan(context.Background(), []processImages{{[]string{truncated}, func() bool { return true }}}, nil)
	if r.Allowed() || r.Verdict != Incomplete {
		t.Fatal("unreadable picture waived")
	}
}

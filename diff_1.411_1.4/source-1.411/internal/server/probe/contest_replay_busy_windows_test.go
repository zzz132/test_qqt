//go:build windows

package probe

import (
	"errors"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"qqtang/internal/game/contests"
)

func TestContestReplayBusyOriginalDoesNotBecomeSchematic(t *testing.T) {
	server, _, result, _ := bothCompleteReplay(t)
	root := server.playerStore.ContestArchiveRoot()
	path, err := syscall.UTF16PtrFromString(filepath.Join(root, result.ID+".qcr"))
	if err != nil {
		t.Fatal(err)
	}
	// An intact original held by another process is temporarily unreadable.
	// Its valid sidecar must not hide this failure by replacing the picture.
	handle, err := syscall.CreateFile(path, syscall.GENERIC_READ, 0, nil,
		syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(handle)
	selected, err := contests.SelectReplayContext(t.Context(), root, result)
	if err == nil {
		defer selected.Replay.Close()
		t.Fatalf("busy original silently selected %q", selected.Source)
	}
	var failure *contests.ReplayFailure
	if !errors.As(err, &failure) || failure.Reason != contests.ReplayFailureUnavailable {
		t.Fatalf("busy original must be reported unavailable, got %v", err)
	}
	viewer := replayViewer(7, "127.0.0.1:9050")
	reply := server.createContestReplay(viewer, result)
	if !strings.Contains(reply, eventText("录像文件暂时无法读取，请稍后重试")) {
		t.Fatalf("viewer did not receive the retryable failure: %s", reply)
	}
	server.screenMu.Lock()
	defer server.screenMu.Unlock()
	for _, grant := range server.screenGrants {
		if grant.owner == viewer {
			t.Fatal("busy original unexpectedly created a replay grant")
		}
	}
}

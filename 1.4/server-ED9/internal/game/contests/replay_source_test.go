package contests

import (
	"context"
	"errors"
	"io/fs"
	"strings"
	"testing"
)

func TestUnfinishedServerDataReplayIsIncomplete(t *testing.T) {
	result := Result{ServerDataComplete: true, ServerDataSHA256: strings.Repeat("b", 64), InformationComplete: false}
	_, err := OpenReplaySourceContext(context.Background(), t.TempDir(), result, ReplaySourceServerData)
	var failure *ReplayFailure
	if !errors.As(err, &failure) || failure.Reason != ReplayFailureIncomplete {
		t.Fatalf("unfinished audit was not classified as incomplete: %v", err)
	}
}

func TestReplayCandidatesPreferOriginalAndKeepLegacyFallback(t *testing.T) {
	archive := strings.Repeat("a", 64)
	data := strings.Repeat("b", 64)
	for _, tc := range []struct {
		name   string
		result Result
		want   []ReplaySource
	}{
		{"both_complete", Result{VideoComplete: true, ArchiveSHA256: archive, ServerDataComplete: true, ServerDataSHA256: data}, []ReplaySource{ReplaySourceArchive, ReplaySourceServerData}},
		{"archive_only", Result{VideoComplete: true, ArchiveSHA256: archive}, []ReplaySource{ReplaySourceArchive}},
		{"server_only", Result{ServerDataComplete: true, ServerDataSHA256: data}, []ReplaySource{ReplaySourceServerData}},
		{"legacy_partial_archive", Result{ArchiveSHA256: archive}, []ReplaySource{ReplaySourceArchive}},
		{"nothing", Result{}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := ReplayCandidates(tc.result)
			if len(got) != len(tc.want) {
				t.Fatalf("candidates=%v want=%v", got, tc.want)
			}
			for index := range got {
				if got[index] != tc.want[index] {
					t.Fatalf("candidates=%v want=%v", got, tc.want)
				}
			}
		})
	}
}

func TestReplayFailureClassifiesPermissionSeparately(t *testing.T) {
	failure := classifyReplayFailure(ReplaySourceArchive, &fs.PathError{Op: "open", Path: "x.qcr", Err: fs.ErrPermission})
	if failure.Reason != ReplayFailurePermission {
		t.Fatalf("permission classified as %s", failure.Reason)
	}
	if failure := classifyReplayFailure(ReplaySourceArchive, &fs.PathError{Op: "open", Path: "x.qcr", Err: fs.ErrNotExist}); failure.Reason != ReplayFailureMissing {
		t.Fatalf("missing classified as %s", failure.Reason)
	}
}

//go:build windows

package launcherapp

import (
	"encoding/json"
	"testing"
	"time"

	"qqtang/internal/clientadmission"
	"qqtang/internal/inspectionreport"
)

func TestAdmissionReadyPreservesActualFailure(t *testing.T) {
	manager, _ := newInspectionTestManager(t)
	started := time.Now().Add(-time.Second)
	if ready, err := manager.admissionReadyResult(started, []byte("incomplete JSON")); ready || err != nil {
		t.Fatal("unfinished readiness file must remain pending")
	}
	clear, _ := json.Marshal(clientadmission.Report{Verdict: clientadmission.Clear})
	if ready, err := manager.admissionReadyResult(started, clear); !ready || err != nil {
		t.Fatal("clear guard result changed")
	}
	failure := clientadmission.Report{Verdict: clientadmission.Incomplete,
		Reason: "image_inspection_unavailable", Failures: map[string]int{"os_error_5": 1}}
	data, _ := json.Marshal(failure)
	if ready, err := manager.admissionReadyResult(started, data); ready || err == nil || err.Error() != failure.Message() {
		t.Fatal("failed guard result changed")
	}
	events := pendingEvents(t, manager)
	if len(events) != 1 || events[0].Stage != inspectionreport.StageStartupEnvironment ||
		events[0].Reason != failure.Reason || events[0].Category != inspectionreport.CategoryPermission ||
		events[0].Verdict != string(clientadmission.Incomplete) {
		t.Fatal("ready failure lost its actual cause or verdict")
	}
}

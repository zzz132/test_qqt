//go:build windows

package main

import (
	"strings"
	"testing"

	"qqtang/internal/disconnectdiag"
)

func TestNoDrawSamplesCannotDisplayZeroOffsetEvidence(t *testing.T) {
	label := auxLabel(disconnectdiag.AuxObservation{Native: &disconnectdiag.NativeSample{
		Records: disconnectdiag.AutonomyRecordSample{Valid: 32, Kind0: 32},
	}})
	if !strings.Contains(label, "尚无绘制样本") || strings.Contains(label, "偏移零") || strings.Contains(label, "最大0") {
		t.Fatalf("missing draws were presented as measured zero offset: %s", label)
	}
}

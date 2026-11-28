package game

import "testing"

func TestPlayerIDRanges(t *testing.T) {
	if IsHumanPlayerID(0) || IsHumanPlayerID(VirtualPlayerIDMinimum) || !IsHumanPlayerID(HumanPlayerIDMaximum) {
		t.Fatal("human and virtual PlayerID boundaries are incorrect")
	}
	if got := NormalizeHumanPlayerID(21_688); got != 1_689 {
		t.Fatalf("NormalizeHumanPlayerID(21688) = %d, want 1689", got)
	}
	if NormalizeHumanPlayerID(0) != 0 {
		t.Fatal("zero PlayerID was normalized to a nonzero value")
	}
}

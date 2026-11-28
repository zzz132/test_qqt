package game

import "testing"

func TestPatternLevelForPointsFollowsShippedThresholds(t *testing.T) {
	cases := []struct {
		points uint32
		level  uint16
	}{
		{0, 1}, {499, 1}, {500, 2}, {1999, 2}, {2000, 3}, {9999, 3},
		{10000, 4}, {49999, 4}, {50000, 5}, {99999, 5}, {100000, 6},
		{199999, 6}, {200000, 7}, {1_000_000, 7},
	}
	for _, entry := range cases {
		if got := PatternLevelForPoints(entry.points); got != entry.level {
			t.Fatalf("PatternLevelForPoints(%d) = %d, want %d", entry.points, got, entry.level)
		}
	}
}

func TestPatternLevelRequirementReportsNextBadgeTotal(t *testing.T) {
	if got := PatternLevelRequirement(1); got != 500 {
		t.Fatalf("level 1 requirement = %d, want 500", got)
	}
	if got := PatternLevelRequirement(2); got != 2000 {
		t.Fatalf("level 2 requirement = %d, want 2000", got)
	}
	if got := PatternLevelRequirement(7); got != 200000 {
		t.Fatalf("level 7 requirement = %d, want 200000", got)
	}
}

func TestApplyPatternProgressAccumulatesRunningScore(t *testing.T) {
	profile := DefaultPlayerProfile()
	ApplyPatternProgress(&profile, PatternGameModeSculpture, 300)
	record := profile.PatternPoints[0]
	if record.PatternLevel != 1 || record.PatternPoint != 300 || record.LevelValue != 500 {
		t.Fatalf("first round record = %+v", record)
	}
	// A second 300-point round crosses into level 2; the score keeps running,
	// so the page shows 600/2000 = 30.00%.
	ApplyPatternProgress(&profile, PatternGameModeSculpture, 300)
	record = profile.PatternPoints[0]
	if record.PatternLevel != 2 || record.PatternPoint != 600 || record.LevelValue != 2000 {
		t.Fatalf("second round record = %+v", record)
	}
}

func TestApplyPatternProgressLevelsUpAtExactThreshold(t *testing.T) {
	profile := DefaultPlayerProfile()
	ApplyPatternProgress(&profile, PatternGameModeBun, 500)
	record := profile.PatternPoints[0]
	if record.PatternLevel != 2 || record.PatternPoint != 500 || record.LevelValue != 2000 {
		t.Fatalf("threshold record = %+v", record)
	}
}

func TestApplyPatternProgressKeepsModesIndependent(t *testing.T) {
	profile := DefaultPlayerProfile()
	ApplyPatternProgress(&profile, PatternGameModeBun, 0)
	if len(profile.PatternPoints) != 0 {
		t.Fatalf("zero award created records: %+v", profile.PatternPoints)
	}
	ApplyPatternProgress(&profile, PatternGameModeBun, 200)
	ApplyPatternProgress(&profile, PatternGameModeMatch, 900)
	if len(profile.PatternPoints) != 2 {
		t.Fatalf("pattern records = %d, want 2", len(profile.PatternPoints))
	}
	if profile.PatternPoints[0].GameMode != PatternGameModeBun || profile.PatternPoints[0].PatternLevel != 1 {
		t.Fatalf("bun record = %+v", profile.PatternPoints[0])
	}
	if profile.PatternPoints[1].GameMode != PatternGameModeMatch || profile.PatternPoints[1].PatternLevel != 2 {
		t.Fatalf("match record = %+v", profile.PatternPoints[1])
	}
}

func TestSetPatternScoreDerivesBadgeFromAbsoluteScore(t *testing.T) {
	profile := DefaultPlayerProfile()
	SetPatternScore(&profile, PatternGameModeSculpture, 600)
	if len(profile.PatternPoints) != 1 {
		t.Fatalf("pattern records = %d, want 1", len(profile.PatternPoints))
	}
	record := profile.PatternPoints[0]
	if record.GameMode != PatternGameModeSculpture || record.PatternLevel != 2 || record.PatternPoint != 600 || record.LevelValue != 2000 {
		t.Fatalf("set record = %+v", record)
	}
	// A GM edit past the last badge saturates so the page shows a full bar.
	SetPatternScore(&profile, PatternGameModeSculpture, 999_999)
	record = profile.PatternPoints[0]
	if record.PatternLevel != PatternLevelMaximum || record.PatternPoint != 200000 || record.LevelValue != 200000 {
		t.Fatalf("saturated set record = %+v", record)
	}
	if len(profile.PatternPoints) != 1 {
		t.Fatalf("duplicate records after re-set: %+v", profile.PatternPoints)
	}
}

func TestApplyPatternProgressSaturatesAtMaximumLevel(t *testing.T) {
	profile := DefaultPlayerProfile()
	ApplyPatternProgress(&profile, PatternGameModeMatch, 250_000)
	record := profile.PatternPoints[0]
	if record.PatternLevel != PatternLevelMaximum {
		t.Fatalf("level = %d, want %d", record.PatternLevel, PatternLevelMaximum)
	}
	if record.PatternPoint != 200000 || record.LevelValue != 200000 {
		t.Fatalf("saturated record = %+v", record)
	}
}

// The client renders the mode-rank rows by record position, so the stored
// records must stay ordered by GameMode even when the first participation is
// a later mode (e.g. 比武 before any 包子 round).
func TestApplyPatternProgressKeepsStoredRecordsSorted(t *testing.T) {
	profile := DefaultPlayerProfile()
	ApplyPatternProgress(&profile, PatternGameModeMatch, 900)
	ApplyPatternProgress(&profile, PatternGameModeSculpture, 300)
	ApplyPatternProgress(&profile, PatternGameModeBun, 200)
	if len(profile.PatternPoints) != 3 {
		t.Fatalf("pattern records = %d, want 3", len(profile.PatternPoints))
	}
	for index, want := range []PatternGameMode{PatternGameModeBun, PatternGameModeMatch, PatternGameModeSculpture} {
		if profile.PatternPoints[index].GameMode != want {
			t.Fatalf("record %d mode = %d, want %d", index, profile.PatternPoints[index].GameMode, want)
		}
	}
}

func TestMigrateLegacyPatternModesShiftsOnce(t *testing.T) {
	profile := DefaultPlayerProfile()
	profile.PatternPoints = []PatternPoint{
		{GameMode: 0, PatternPoint: 200, PatternLevel: 1, LevelValue: 500},
		{GameMode: 1, PatternPoint: 900, PatternLevel: 2, LevelValue: 2000},
		{GameMode: 2, PatternPoint: 300, PatternLevel: 2, LevelValue: 2000},
	}
	if !profile.MigrateLegacyPatternModes() {
		t.Fatal("migration reported no work for a legacy profile")
	}
	for index, want := range []PatternGameMode{PatternGameModeBun, PatternGameModeMatch, PatternGameModeSculpture} {
		if profile.PatternPoints[index].GameMode != want {
			t.Fatalf("migrated record %d mode = %d, want %d", index, profile.PatternPoints[index].GameMode, want)
		}
	}
	// A second run is a no-op: the version stamp guards the shift.
	if profile.MigrateLegacyPatternModes() {
		t.Fatal("migration re-ran on an already current profile")
	}
	if profile.PatternPoints[0].GameMode != PatternGameModeBun {
		t.Fatalf("second migration moved records: %+v", profile.PatternPoints)
	}
	if err := profile.Validate(); err != nil {
		t.Fatalf("migrated profile rejected: %v", err)
	}
}

// A player who has only played 比武 ships a single record, which the client
// would otherwise drop onto the 包子 row. The padded set keeps every mode in
// its own slot and stays idempotent.
func TestEnsurePatternModeRecordsPadsUnplayedModes(t *testing.T) {
	profile := DefaultPlayerProfile()
	ApplyPatternProgress(&profile, PatternGameModeMatch, 900)
	profile.EnsurePatternModeRecords()
	if len(profile.PatternPoints) != 3 {
		t.Fatalf("pattern records = %d, want 3", len(profile.PatternPoints))
	}
	for index, want := range []PatternGameMode{PatternGameModeBun, PatternGameModeMatch, PatternGameModeSculpture} {
		if profile.PatternPoints[index].GameMode != want {
			t.Fatalf("record %d mode = %d, want %d", index, profile.PatternPoints[index].GameMode, want)
		}
	}
	if profile.PatternPoints[1].PatternPoint != 900 || profile.PatternPoints[1].PatternLevel != 2 {
		t.Fatalf("earned match record = %+v", profile.PatternPoints[1])
	}
	if profile.PatternPoints[0].PatternPoint != 0 || profile.PatternPoints[2].PatternPoint != 0 {
		t.Fatalf("padded records = %+v", profile.PatternPoints)
	}
	profile.EnsurePatternModeRecords()
	if len(profile.PatternPoints) != 3 {
		t.Fatalf("padding is not idempotent: %+v", profile.PatternPoints)
	}
	if err := profile.Validate(); err != nil {
		t.Fatalf("padded profile rejected: %v", err)
	}
}

func TestAppendPatternPointsOrdersRecordsByGameMode(t *testing.T) {
	payload, err := appendPatternPoints(nil, []PatternPoint{
		{GameMode: PatternGameModeSculpture, PatternPoint: 300, PatternLevel: 2, LevelValue: 2000},
		{GameMode: PatternGameModeMatch, PatternPoint: 900, PatternLevel: 2, LevelValue: 2000},
		{GameMode: PatternGameModeBun, PatternPoint: 200, PatternLevel: 1, LevelValue: 500},
	})
	if err != nil {
		t.Fatal(err)
	}
	if payload[0] != 3 {
		t.Fatalf("pattern count = %d, want 3", payload[0])
	}
	for index, want := range []byte{byte(PatternGameModeBun), byte(PatternGameModeMatch), byte(PatternGameModeSculpture)} {
		offset := 1 + index*patternPointNetworkSize
		if payload[offset] != want {
			t.Fatalf("record %d mode byte = %d, want %d", index, payload[offset], want)
		}
	}
}

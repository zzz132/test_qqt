package contests

import (
	"encoding/hex"
	"fmt"
	"time"
)

// HistoricalScoreKey compares one mode/map in ascending byte order. Fixed
// decimal widths avoid SQLite's signed-integer and JSON floating-point limits;
// damage is complemented as uint64, never converted through int64 or float64.
// A fixed-width UTC timestamp also preserves sub-second ties (RFC3339Nano's
// optional fractional part does not have chronological lexical ordering).
func HistoricalScoreKey(result Result) (string, bool) {
	if result.Validate() != nil || !result.Finished() || result.FinishedAt.Before(result.StartedAt) {
		return "", false
	}
	switch result.Status {
	case "cleared", "failed", "quit", "timeout", "interrupted":
	default:
		return "", false
	}
	var score string
	switch result.Kind {
	case Speedrun:
		if result.Status != "cleared" {
			return "", false
		}
		score = fmt.Sprintf("%010d", result.ElapsedMS)
	case LowTier:
		if result.Status != "cleared" {
			return "", false
		}
		score = fmt.Sprintf("%010d/%010d", result.CombatHP, result.ElapsedMS)
	case Damage:
		if result.ElapsedMS > uint32(DamageDuration/time.Millisecond) || result.Damage == 0 {
			return "", false
		}
		score = fmt.Sprintf("%020d", ^result.Damage)
	default:
		return "", false
	}
	return fmt.Sprintf("%s/%s/%010d/%s", score,
		result.FinishedAt.UTC().Format("2006-01-02T15:04:05.000000000Z"), result.UIN, result.ID), true
}

// HistoricalState explains why a raw record cannot supply a formal result.
// Incomplete evidence is retained as a candidate, not promoted to a score.
// Unknown legacy rule versions remain unknown and do not discard valid runs.
func HistoricalState(result Result) string {
	if result.ID == "" {
		return "no_result"
	}
	if !result.Finished() {
		if result.Status == "running" {
			return "running"
		}
		return "unranked"
	}
	if (result.Kind == Speedrun || result.Kind == LowTier) && result.Status != "cleared" {
		return "not_cleared"
	}
	if result.Kind == LowTier && (result.CombatTier == nil || *result.CombatTier > 40 || result.CombatHP == 0) {
		return "unknown_combat"
	}
	if result.Kind == Damage {
		if result.ElapsedMS > uint32(DamageDuration/time.Millisecond) {
			return "invalid_clock"
		}
		if result.Damage == 0 {
			return "no_damage"
		}
	}
	if _, ok := HistoricalScoreKey(result); !ok {
		return "unranked"
	}
	if !result.InformationComplete {
		return "incomplete"
	}
	switch result.ReplayState {
	case "missing":
		return "missing_recording"
	case "corrupt":
		return "corrupt_recording"
	}
	if result.ServerDataComplete && validReplaySHA(result.ServerDataSHA256) {
		return "ranked"
	}
	if result.ServerDataStatus != "" && result.ServerDataStatus != "legacy" && !result.VideoComplete {
		return "incomplete"
	}
	if !result.VideoComplete || len(result.ArchiveSHA256) != 64 {
		return "pending_video"
	}
	if _, err := hex.DecodeString(result.ArchiveSHA256); err != nil {
		return "pending_video"
	}
	return "ranked"
}

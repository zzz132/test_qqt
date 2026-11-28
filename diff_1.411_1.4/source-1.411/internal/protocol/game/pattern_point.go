package game

import "sort"

const (
	patternPointNetworkSize = 11
	patternPointMaxCount    = 15

	// PatternLevelMaximum is the last rank badge of one mode. The shipped
	// progression shows seven badges per mode (包子1..7 / 比武1..7 / 英雄1..7).
	PatternLevelMaximum uint16 = 7
)

// patternLevelThresholds are the cumulative mode-score totals that open the
// next badge. Level 1 runs to 500, level 2 to 2000 and so on; reaching 200000
// opens level 7, which is the last one. The score is a running total, so the
// badge and the percentage both read from it: 500 points is level 2 at
// 500/2000 = 25.00%.
var patternLevelThresholds = [...]uint32{500, 2000, 10000, 50000, 100000, 200000}

// PatternGameMode discriminates the three modes on the client's mode-rank
// page. The values are the client's own 1-based mode numbering: a record
// whose GameMode byte is 1 renders on the bunModeDlg row, 2 on matchModeDlg
// and 3 on sculptureModeDlg. This was proven live: with the earlier 0/1/2
// guess a 比武 record carrying 1 displayed under 包子模式. The uiMain.pyc
// page itself only iterates GetPlayerModeInfoByModeIndex(uin, index, count)
// by record position; the numbering lives in the native record store.
const (
	PatternGameModeBun       PatternGameMode = 1 // 包子模式
	PatternGameModeMatch     PatternGameMode = 2 // 比武模式
	PatternGameModeSculpture PatternGameMode = 3 // 英雄模式
)

// patternGameModeVersion is the persisted epoch of the GameMode numbering.
// Profiles stored without it (version 0) hold the retired 0/1/2 numbering.
const patternGameModeVersion = 1

// MigrateLegacyPatternModes shifts mode-rank records persisted before the
// client's 1-based numbering was proven (0/1/2 → 1/2/3). It is idempotent,
// guarded by the profile's PatternModeVersion stamp; persistence call sites
// run it whenever a profile leaves storage.
func (profile *PlayerProfile) MigrateLegacyPatternModes() bool {
	if profile == nil || profile.PatternModeVersion >= patternGameModeVersion {
		return false
	}
	for index := range profile.PatternPoints {
		if profile.PatternPoints[index].GameMode < PatternGameModeSculpture {
			profile.PatternPoints[index].GameMode++
		}
	}
	profile.PatternModeVersion = patternGameModeVersion
	return true
}

// PatternPoint is the shared per-mode progress record embedded in player
// profiles and login projections. PatternPoint is the running mode score,
// PatternLevel the badge, and LevelValue the total that opens the next badge.
type PatternPoint struct {
	GameMode     PatternGameMode `json:"game_mode"`
	PatternPoint uint32          `json:"points"`
	PatternLevel uint16          `json:"level"`
	LevelValue   uint32          `json:"level_value"`
}

// PatternLevelForPoints resolves the badge of a running mode score.
func PatternLevelForPoints(points uint32) uint16 {
	level := uint16(1)
	for _, threshold := range patternLevelThresholds {
		if points < threshold {
			break
		}
		level++
	}
	if level > PatternLevelMaximum {
		level = PatternLevelMaximum
	}
	return level
}

// PatternLevelRequirement returns the total that opens the next badge for
// level. Level 7 has no further badge and reports its own entry total, so the
// page renders a full bar at the maximum.
func PatternLevelRequirement(level uint16) uint32 {
	if level < 1 {
		level = 1
	}
	if level >= PatternLevelMaximum {
		return patternLevelThresholds[len(patternLevelThresholds)-1]
	}
	return patternLevelThresholds[level-1]
}

// sortPatternPointsInPlace orders records by GameMode. The client's
// mode-rank page renders rows [包子/比武/英雄] by record position
// (GetPlayerModeInfoByModeIndex over the record count), not by the GameMode
// byte, so an out-of-order list shows a mode's score on the wrong row.
func sortPatternPointsInPlace(points []PatternPoint) {
	sort.Slice(points, func(i, j int) bool { return points[i].GameMode < points[j].GameMode })
}

// patternPointAllModes is the fixed row order the client's mode-rank page
// renders: 包子 → 比武 → 英雄.
var patternPointAllModes = []PatternGameMode{
	PatternGameModeBun, PatternGameModeMatch, PatternGameModeSculpture,
}

// EnsurePatternModeRecords guarantees the mode-rank record set holds one entry
// per displayed mode in ascending GameMode order. The client fills its rows by
// record position, so a player who has only participated in, say, 比武 would
// otherwise ship a single record that the client drops onto the 包子 row.
// Padding the unplayed modes with a zero record keeps every mode in its slot;
// the GameMode bytes still travel in mode order, so a value-based client lines
// up identically. It is idempotent: already-complete sets are left untouched.
func (profile *PlayerProfile) EnsurePatternModeRecords() {
	if profile == nil {
		return
	}
	seen := make(map[PatternGameMode]struct{}, len(profile.PatternPoints))
	for _, record := range profile.PatternPoints {
		seen[record.GameMode] = struct{}{}
	}
	for _, mode := range patternPointAllModes {
		if _, ok := seen[mode]; ok {
			continue
		}
		level := PatternLevelForPoints(0)
		profile.PatternPoints = append(profile.PatternPoints, PatternPoint{
			GameMode: mode, PatternLevel: level, LevelValue: PatternLevelRequirement(level),
		})
	}
	sortPatternPointsInPlace(profile.PatternPoints)
}

// ApplyPatternProgress credits the score one round earned to the per-mode
// record, creating it on first participation. The score accumulates as a
// running total; the badge and its requirement are recomputed from that
// total, which is exactly what the mode-rank page formats as '%.2f%%'.
// A level 7 record saturates at the entry total so the bar never exceeds
// 100% even after far more than 200000 points.
func ApplyPatternProgress(profile *PlayerProfile, mode PatternGameMode, earned uint32) {
	if profile == nil || earned == 0 {
		return
	}
	index := -1
	for candidate := range profile.PatternPoints {
		if profile.PatternPoints[candidate].GameMode == mode {
			index = candidate
			break
		}
	}
	if index < 0 {
		if len(profile.PatternPoints) >= patternPointMaxCount {
			return
		}
		profile.PatternPoints = append(profile.PatternPoints, PatternPoint{
			GameMode: mode, PatternLevel: 1, LevelValue: PatternLevelRequirement(1),
		})
		sortPatternPointsInPlace(profile.PatternPoints)
		for candidate := range profile.PatternPoints {
			if profile.PatternPoints[candidate].GameMode == mode {
				index = candidate
				break
			}
		}
	}
	record := &profile.PatternPoints[index]
	if record.PatternPoint > ^uint32(0)-earned {
		record.PatternPoint = ^uint32(0)
	} else {
		record.PatternPoint += earned
	}
	record.PatternLevel = PatternLevelForPoints(record.PatternPoint)
	record.LevelValue = PatternLevelRequirement(record.PatternLevel)
	if record.PatternPoint > record.LevelValue {
		record.PatternPoint = record.LevelValue
	}
}

// SetPatternScore stores an absolute mode score, which is how the GM console
// edits a mode rank. The badge and its requirement follow the same table the
// client renders, so an operator only sets the score and the page shows the
// matching badge and percentage. A score past the last badge saturates.
func SetPatternScore(profile *PlayerProfile, mode PatternGameMode, points uint32) {
	if profile == nil {
		return
	}
	level := PatternLevelForPoints(points)
	requirement := PatternLevelRequirement(level)
	if points > requirement {
		points = requirement
	}
	record := PatternPoint{GameMode: mode, PatternPoint: points, PatternLevel: level, LevelValue: requirement}
	for index := range profile.PatternPoints {
		if profile.PatternPoints[index].GameMode == mode {
			profile.PatternPoints[index] = record
			return
		}
	}
	if len(profile.PatternPoints) >= patternPointMaxCount {
		return
	}
	profile.PatternPoints = append(profile.PatternPoints, record)
	sortPatternPointsInPlace(profile.PatternPoints)
}

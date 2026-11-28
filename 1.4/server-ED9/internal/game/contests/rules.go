// Package contests defines the public event rules independently of the retail
// scene and the account store. Match clocks and results are supplied by the
// server, rather than by the leaderboard UI.
package contests

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

type Kind string

const (
	Speedrun              Kind = "speedrun"
	Damage                Kind = "damage"
	LowTier               Kind = "lowtier"
	DailySpeedrunAttempts      = 3
	DamageMapID                = uint32(1650)
	DamageClientMapID          = uint32(1900)
	DamageDuration             = 5 * time.Minute
	// Empty on historical records whose original rules were not versioned.
	CurrentRuleVersion = "contests-20261010-v1"
)

func (kind Kind) Valid() bool { return kind == Speedrun || kind == Damage || kind == LowTier }

// Attempts are independent per event. Damage retains its existing unlimited admission.
func (kind Kind) DailyAttempts() int {
	if kind == Speedrun || kind == LowTier {
		return DailySpeedrunAttempts
	}
	return 0
}

func ValidID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

// Result contains only information intended for a public challenge record.
// Account passwords, IP addresses, wallet balances and transport keys never
// form part of the replay metadata.
type Result struct {
	RuleVersion string `json:"rule_version,omitempty"`
	// ReplayRequirement is frozen by the server at run creation; empty is historical legacy.
	ReplayRequirement ReplayEvidenceRequirement `json:"replay_requirement,omitempty"`
	// ReplayState is a read-time projection, never a replacement for the
	// immutable recording flags/checksum saved at settlement.
	ReplayState         string    `json:"-"`
	CombatTier          *byte     `json:"combat_tier,omitempty"`
	CombatHP            uint32    `json:"combat_hp,omitempty"`
	CombatPoints        uint32    `json:"combat_points,omitempty"`
	CombatRole          byte      `json:"combat_role,omitempty"`
	ID                  string    `json:"id"`
	UIN                 uint32    `json:"uin"`
	Nickname            string    `json:"nickname"`
	Kind                Kind      `json:"kind"`
	MapID               uint32    `json:"map_id"`
	AttemptDay          string    `json:"attempt_day"`
	ResultDay           string    `json:"result_day,omitempty"`
	StartedAt           time.Time `json:"started_at"`
	FinishedAt          time.Time `json:"finished_at,omitempty"`
	Status              string    `json:"status"`
	ElapsedMS           uint32    `json:"elapsed_ms"`
	RecordingMS         uint32    `json:"recording_ms"`
	ClearedStages       uint16    `json:"cleared_stages"`
	CurrentMapID        uint32    `json:"current_map_id"`
	Damage              uint64    `json:"damage"`
	InformationComplete bool      `json:"information_complete"`
	VideoComplete       bool      `json:"video_complete"`
	ServerDataComplete  bool      `json:"server_data_complete,omitempty"`
	ServerDataSHA256    string    `json:"server_data_sha256,omitempty"`
	ServerDataStatus    string    `json:"server_data_status,omitempty"`
	ArchiveSHA256       string    `json:"archive_sha256,omitempty"`
	Metadata            []byte    `json:"-"`
}

func (result Result) Finished() bool {
	return result.Status != "running" && !result.FinishedAt.IsZero()
}

func (result Result) Validate() error {
	if !ValidID(result.ID) || result.UIN == 0 || !result.Kind.Valid() || result.MapID == 0 || result.StartedAt.IsZero() {
		return fmt.Errorf("invalid challenge identity")
	}
	if result.Kind == Damage && result.MapID != DamageMapID {
		return fmt.Errorf("damage challenge must use map %d", DamageMapID)
	}
	if result.Kind == LowTier && (result.CombatTier == nil || *result.CombatTier > 40 || result.CombatHP == 0) {
		return fmt.Errorf("low-tier challenge requires server-locked combat attributes")
	}
	return nil
}

type Entry struct {
	Rank              int    `json:"rank"`
	Result            Result `json:"result"`
	PendingFirstPlace bool   `json:"pending_first_place,omitempty"`
}

// Rank uses one selected result per player. A failed speedrun remains in the
// public history, but is not a completed route. An unrecorded prospective
// leader in either event is displayed as pending and cannot displace a recorded first.
func Rank(kind Kind, results []Result) []Entry {
	rows := make([]Result, 0, len(results))
	for _, result := range results {
		if result.Kind != kind || !result.Finished() || !result.InformationComplete {
			continue
		}
		if (kind == Speedrun || kind == LowTier) && result.Status != "cleared" {
			continue
		}
		if kind == Damage && (result.ElapsedMS > uint32(DamageDuration/time.Millisecond) || result.Damage == 0) {
			continue
		}
		if kind == LowTier && result.Validate() != nil {
			continue
		}
		rows = append(rows, result)
	}
	sort.Slice(rows, func(i, j int) bool {
		if kind == Damage && rows[i].Damage != rows[j].Damage {
			return rows[i].Damage > rows[j].Damage
		}
		if kind == LowTier && rows[i].CombatHP != rows[j].CombatHP {
			return rows[i].CombatHP < rows[j].CombatHP
		}
		if (kind == Speedrun || kind == LowTier) && rows[i].ElapsedMS != rows[j].ElapsedMS {
			return rows[i].ElapsedMS < rows[j].ElapsedMS
		}
		if !rows[i].FinishedAt.Equal(rows[j].FinishedAt) {
			return rows[i].FinishedAt.Before(rows[j].FinishedAt)
		}
		if rows[i].UIN != rows[j].UIN {
			return rows[i].UIN < rows[j].UIN
		}
		return rows[i].ID < rows[j].ID
	})
	entries := make([]Entry, 0, len(rows))
	rank := 0
	for _, result := range rows {
		entry := Entry{Result: result}
		if rank == 0 && !result.HasReplayEvidence() {
			entry.PendingFirstPlace = true
		} else {
			rank++
			entry.Rank = rank
		}
		entries = append(entries, entry)
	}
	return entries
}

func CouragePercent(kind Kind, rank int) uint32 {
	if rank < 1 {
		return 0
	}
	if kind == Speedrun || kind == LowTier {
		switch {
		case rank <= 3:
			return 30
		case rank <= 6:
			return 25
		case rank <= 10:
			return 20
		}
	} else if kind == Damage {
		switch {
		case rank <= 10:
			return 30
		case rank <= 20:
			return 25
		case rank <= 30:
			return 20
		case rank <= 40:
			return 15
		case rank <= 50:
			return 10
		}
	}
	return 0
}

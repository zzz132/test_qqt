package persistence

import (
	"path/filepath"
	"strings"
	"testing"

	"qqtang/internal/protocol/game"
)

func TestAdventureTeamMoneyColumnMigrationAndStrictSnapshot(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.Exec(`ALTER TABLE adventure_reward_ledger DROP COLUMN team_money_award_json`); err != nil {
		t.Fatal(err)
	}
	store.Close()
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const nonce = "0123456789abcdef0123456789abcdef"
	legacy := AdventureReward{UIN: 1, GameID: 77}
	if err = store.InitializeAdventureRewards(t.Context(), nonce, []AdventureReward{legacy}); err != nil {
		t.Fatal(err)
	}
	pending, err := store.PendingAdventureRewards(t.Context(), nonce, 77)
	if err != nil || len(pending) != 1 || pending[0].MoneyAward != nil {
		t.Fatal(pending, err)
	}
	for _, raw := range []string{`{"bucket":"competitive","day":"2026-11-24"}`, `{"bucket":"adventure","day":"bad"}`, `{"bucket":"adventure","day":"2026-11-24","requested":100001}`, `{} {}`, `{"version":1}`} {
		if _, err := decodeAdventureTeamMoneyAward(raw); err == nil {
			t.Fatal("accepted invalid snapshot", raw)
		}
	}
	if _, err := decodeAdventureTeamMoneyAward(`null`); err != nil {
		t.Fatal(err)
	}
}

func TestAdventureTeamMoneyRequiresFinalCreditAndCannotReviveVoided(t *testing.T) {
	s := newRankingTestStore(t)
	saveRankingTestProfile(t, s, 1, 0, 0)
	p, err := s.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	award := MoneyAward{Bucket: "adventure", Day: "2026-11-24", DailyLimit: 50000, Requested: 1200}
	reward := AdventureReward{UIN: 1, GameID: 88, Final: true, MoneyAward: &award}
	nonce := strings.Repeat("e", 32)
	profiles := map[uint32]game.PlayerProfile{1: p}
	if err = s.InitializeAdventureRewards(t.Context(), nonce, []AdventureReward{{UIN: 1, GameID: 88, MoneyAward: &award}}); err == nil {
		t.Fatal("registration authorized currency")
	}
	if err = s.SaveAdventureMatchProfilesWithPetGrowth(t.Context(), profiles, nil, nil, nonce, []AdventureReward{reward}); err == nil {
		t.Fatal("final ledger without atomic credit")
	}
	if _, _, err = s.SaveMoneyMatchProfilesWithPetGrowth(t.Context(), profiles, nil, map[uint32]uint32{1: 88}, nonce, nil, nil, nil, nil, map[uint32]MoneyAward{1: award}); err == nil {
		t.Fatal("credit without final authorization")
	}
	if err = s.InitializeAdventureRewards(t.Context(), nonce, []AdventureReward{{UIN: 1, GameID: 88}}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.VoidUnpaidAdventureRewards(t.Context(), nonce, 88); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.SaveMoneyMatchProfilesWithPetGrowth(t.Context(), profiles, nil, map[uint32]uint32{1: 88}, nonce, []AdventureReward{reward}, nil, nil, nil, map[uint32]MoneyAward{1: award}); err == nil {
		t.Fatal("voided ledger revived")
	}
}

package persistence

import (
	"path/filepath"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

func TestSignedCourageOldJSONDebtRestartAndRankings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "players.sqlite")
	store, err := OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for index, points := range []int64{4_500_097_925, -12345, 0} {
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.ExtPoint = points
		if err := store.Save(t.Context(), uint32(1000001+index), profile); err != nil {
			t.Fatal(err)
		}
	}
	// Same JSON member and SQLite number as the old positive-only format.
	var raw string
	if err := store.db.QueryRowContext(t.Context(), `SELECT profile_json FROM local_players WHERE uin=1000002`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	for index, points := range []int64{4_500_097_925, -12345, 0} {
		profile, err := store.Load(t.Context(), uint32(1000001+index))
		if err != nil || profile.GameInfo.ExtPoint != points {
			t.Fatalf("restart courage %d: %+v, %v", points, profile.GameInfo, err)
		}
	}
	list, err := store.ListAccountsPaginated(t.Context(), AccountListFilter{Page: 1, PageSize: 10})
	if err != nil || len(list.Accounts) != 3 || list.Accounts[1].AdventurePoints != -12345 {
		t.Fatalf("GM account list lost negative courage: %+v, %v", list, err)
	}
	board, err := store.PlayerRankings(t.Context(), time.Now().Add(time.Second), 10)
	if err != nil || len(board.Adventure) != 3 || board.Adventure[2].UIN != 1000002 ||
		board.Adventure[2].AdventurePoints != -12345 || board.Adventure[2].AdventureLevel != 0 {
		t.Fatalf("rankings wrapped or reordered negative courage: %+v, %v", board.Adventure, err)
	}
	before, err := store.Load(t.Context(), 1000002)
	if err != nil {
		t.Fatal(err)
	}
	before.GameInfo, _ = game.ApplyAdventureExperience(before.GameInfo, 2345)
	if err := store.SaveProfilesWithPetGrowth(t.Context(), map[uint32]game.PlayerProfile{1000002: before}, nil,
		map[uint32]BaseRankingChange{1000002: {Courage: 2345}}); err != nil {
		t.Fatal(err)
	}
	board, err = store.PlayerRankings(t.Context(), time.Now().Add(time.Second), 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, hour := range board.Hourly {
		for _, row := range hour.Courage {
			if row.UIN == 1000002 {
				found = true
				if row.Change != 2345 || row.AdventurePoints != -10000 {
					t.Fatalf("debt repayment ranking: %+v", row)
				}
			}
		}
	}
	if !found {
		t.Fatal("repayment was omitted from hourly courage increase")
	}
}

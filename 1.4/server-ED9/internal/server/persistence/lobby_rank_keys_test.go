package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"qqtang/internal/protocol/game"
)

func rankKeyFixture(t *testing.T, count int) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "only-rank-columns.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	// This deliberately has no inventory/kin/equipment/identity tables. Rank
	// projection must not touch them or hydrate a full public profile.
	if _, err = db.Exec(`CREATE TABLE local_players(uin INTEGER PRIMARY KEY,profile_json TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for index := 1; index <= count; index++ {
		if _, err = tx.Exec(`INSERT INTO local_players VALUES(?,?)`, index, fmt.Sprintf(`{"game_info":{"points":%d,"degree":%d}}`, index*10, index%181)); err != nil {
			t.Fatal(err)
		}
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestLobbyRankKeysBatchBoundaryAndFreshness(t *testing.T) {
	db := rankKeyFixture(t, 1030)
	uins := make([]uint32, 1030)
	for i := range uins {
		uins[i] = uint32(i + 1)
	}
	ctx := context.Background()
	keys, err := loadLobbyRankKeys(ctx, db, append(uins, 1, 512, 1030))
	if err != nil || len(keys) != len(uins) {
		t.Fatalf("batch result count %d: %v", len(keys), err)
	}
	for _, uin := range uins {
		if want := (LobbyRankKey{Point: uin * 10, Degree: uint16(uin % 181)}); keys[uin] != want {
			t.Fatalf("rank %d = %+v want %+v", uin, keys[uin], want)
		}
	}
	if _, err = db.Exec(`UPDATE local_players SET profile_json='{"game_info":{"points":123456,"degree":77}}' WHERE uin=512`); err != nil {
		t.Fatal(err)
	}
	changed, err := loadLobbyRankKeys(ctx, db, []uint32{512})
	if err != nil || changed[512] != (LobbyRankKey{Point: 123456, Degree: 77}) {
		t.Fatalf("completed update hidden by stale rank/cache: %+v / %v", changed, err)
	}
	if _, err = loadLobbyRankKeys(ctx, db, []uint32{0}); err == nil {
		t.Fatal("zero UIN accepted")
	}
	if _, err = loadLobbyRankKeys(ctx, db, []uint32{1031}); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing row = %v", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err = loadLobbyRankKeys(cancelled, db, []uint32{1}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request = %v", err)
	}
	if _, err = loadLobbyRankKeys(ctx, db, nil); err != nil {
		t.Fatal(err)
	}
}

func TestLobbyRankKeysStrictJSONAndNoErrorCache(t *testing.T) {
	db := rankKeyFixture(t, 1)
	for _, raw := range []string{
		`{"game_info":{"points":-1}}`, `{"game_info":{"points":1631150001}}`,
		`{"game_info":{"degree":181}}`, `{"game_info":{"degree":-1}}`,
		`{"game_info":{"points":"12"}}`, `{"game_info":{"points":true}}`,
		`{"game_info":{"points":12.0}}`, `{"game_info":{"degree":1.5}}`,
		`{"game_info":[]}`, `{"game_info":"bad"}`, `[]`, `null`, `{invalid`,
	} {
		t.Run(raw, func(t *testing.T) {
			if _, err := db.Exec(`UPDATE local_players SET profile_json=?`, raw); err != nil {
				t.Fatal(err)
			}
			if _, err := loadLobbyRankKeys(t.Context(), db, []uint32{1}); err == nil {
				t.Fatalf("invalid rank accepted: %s", raw)
			}
			if _, err := db.Exec(`UPDATE local_players SET profile_json='{"game_info":{"points":7,"degree":3}}'`); err != nil {
				t.Fatal(err)
			}
			keys, err := loadLobbyRankKeys(t.Context(), db, []uint32{1})
			if err != nil || keys[1] != (LobbyRankKey{Point: 7, Degree: 3}) {
				t.Fatalf("repaired rank still failed: %+v / %v", keys, err)
			}
		})
	}
	for _, raw := range []string{`{}`, `{"game_info":null}`, `{"game_info":{}}`, `{"game_info":{"points":null,"degree":null}}`} {
		if _, err := db.Exec(`UPDATE local_players SET profile_json=?`, raw); err != nil {
			t.Fatal(err)
		}
		keys, err := loadLobbyRankKeys(t.Context(), db, []uint32{1})
		if err != nil || !reflect.DeepEqual(keys[1], LobbyRankKey{}) {
			t.Fatalf("Go-compatible missing/null rank = %+v / %v", keys, err)
		}
	}
}

func TestLobbyRankKeysReadPoolSeesCompletedWrite(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "rank-ro.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	profile := game.DefaultPlayerProfile()
	profile.GameInfo.Point, profile.GameInfo.Degree = 9, 2
	if err = store.Save(t.Context(), 1, profile); err != nil {
		t.Fatal(err)
	}
	if err = store.EnableLobbyReadPool(t.Context(), 4); err != nil {
		t.Fatal(err)
	}
	for _, points := range []int{9, 11} {
		if _, err = store.db.Exec(`UPDATE local_players SET profile_json=json_set(profile_json,'$.game_info.points',?) WHERE uin=1`, points); err != nil {
			t.Fatal(err)
		}
		keys, err := store.LobbyReadView().LoadLobbyRankKeys(t.Context(), []uint32{1})
		if err != nil || keys[1].Point != uint32(points) {
			t.Fatalf("readonly pool stale after committed write: %+v / %v", keys, err)
		}
	}
}

func TestLobbyRankKeysConcurrentCommittedUpdates(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "rank-concurrent.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	uins := make([]uint32, 30)
	for index := range uins {
		uins[index] = uint32(index + 1)
		profile := game.DefaultPlayerProfile()
		profile.GameInfo.Point = 1
		if err := store.Save(t.Context(), uins[index], profile); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.EnableLobbyReadPool(t.Context(), 4); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errors := make(chan error, 5)
	for worker := 0; worker < 4; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for repeat := 0; repeat < 40; repeat++ {
				keys, err := store.LobbyReadView().LoadLobbyRankKeys(t.Context(), uins)
				if err != nil {
					errors <- err
					return
				}
				point := keys[1].Point
				for _, uin := range uins {
					if (point != 1 && point != 2) || keys[uin].Point != point {
						errors <- fmt.Errorf("one ranking batch crossed committed versions: %+v", keys)
						return
					}
				}
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for repeat := 0; repeat < 40; repeat++ {
			if _, err := store.db.ExecContext(t.Context(), `UPDATE local_players SET profile_json=json_set(profile_json,'$.game_info.points',?)`, 1+repeat%2); err != nil {
				errors <- err
				return
			}
		}
	}()
	wg.Wait()
	close(errors)
	for err := range errors {
		t.Error(err)
	}
}

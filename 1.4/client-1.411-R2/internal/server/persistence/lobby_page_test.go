package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/protocol/game"
)

type countingLobbyQueries struct {
	db    *sql.DB
	calls int
}

func (q *countingLobbyQueries) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	q.calls++
	return q.db.QueryContext(ctx, query, args...)
}

func TestLobbyPageBatchQueriesAndProjectionEquivalence(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "page.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	now := time.Now()
	uins := make([]uint32, 300)
	for i := range uins {
		uins[i] = uint32(i + 1)
		p := game.DefaultPlayerProfile()
		p.Identity = uint32(game.IdentityQQMember)
		p.GameInfo.Point = uint32(i * 10)
		p.KinIndex, p.KinName, p.SpouseUIN = 99, "old", 99
		p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(1000, 1), game.NewPermanentItemInfo(1001, 1)}
		if err := store.Save(t.Context(), uins[i], p); err != nil {
			t.Fatal(err)
		}
	}
	for _, stmt := range []string{
		`INSERT INTO kin_families(kin_index,owner_uin,name,created_unix,updated_utc) VALUES(1,2,'fixture',1,'fixture')`,
		`INSERT INTO kin_members(kin_index,uin,joined_unix) VALUES(1,2,1),(1,3,1)`,
		`INSERT INTO marriages(marriage_id,married_unix) VALUES(1,1)`,
		`INSERT INTO marriage_members(marriage_id,uin,position) VALUES(1,2,1),(1,3,2)`,
		`INSERT INTO player_staff_roles(uin,identity) VALUES(2,0),(3,1)`,
		`INSERT INTO player_newbie_roles(uin,role,week_start) VALUES(2,1,'2026-11-23'),(3,2,'2026-11-23')`,
		`INSERT INTO player_loadouts(uin,role_id,slot,item_id) VALUES(2,7,'head_front',1000),(2,8,'head_back',1001),(3,7,'head_front',1000)`,
	} {
		if _, err := store.db.Exec(stmt); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := store.db.Exec(`INSERT INTO player_timed_purple_diamond(uin,expires_unix) VALUES(2,?),(3,?)`, now.Add(time.Hour).Unix(), now.Unix()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE player_inventory SET buy_time=?,available_period=1 WHERE uin=3 AND item_id=1000`, now.Add(-time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if err := store.EnableLobbyReadPool(t.Context(), 4); err != nil {
		t.Fatal(err)
	}
	own := game.DefaultPlayerProfile()
	own.Nickname, own.KinIndex, own.KinName, own.SpouseUIN = "session", 7, "session-kin", 88
	for _, db := range []*sql.DB{store.db, store.LobbyReadView().db} {
		q := &countingLobbyQueries{db: db}
		if _, err := loadLobbyRankKeys(t.Context(), q, uins[1:]); err != nil {
			t.Fatal(err)
		}
		if q.calls != 1 {
			t.Fatalf("299 sort keys SELECTs=%d want1", q.calls)
		}
		for _, size := range []int{1, 7, 30, 100} {
			q.calls = 0
			got, err := loadLobbyPageFrom(t.Context(), q, uins[:size], 1, own, true, now)
			if err != nil {
				t.Fatal(err)
			}
			wantQueries := 7
			if size == 1 {
				wantQueries = 4
			}
			if q.calls != wantQueries {
				t.Fatalf("page%d SELECTs=%d want%d", size, q.calls, wantQueries)
			}
			for _, uin := range uins[:size] {
				want := own
				if uin != 1 {
					want, err = store.LoadPublicProfile(t.Context(), uin)
					if err != nil {
						t.Fatal(err)
					}
				}
				want.Identity, err = store.EffectiveIdentity(t.Context(), uin, want.Identity, now)
				if err != nil {
					t.Fatal(err)
				}
				assignments, err := store.LoadEquipment(t.Context(), uin)
				if err != nil {
					t.Fatal(err)
				}
				if !reflect.DeepEqual(got[uin].Profile, want) || !reflect.DeepEqual(got[uin].Equipment, assignments) {
					t.Fatalf("batched projection differs for fixture%d: %+v / %+v", uin, got[uin], LobbyPageProfile{Profile: want, Equipment: assignments})
				}
			}
		}
		q.calls = 0
		if _, err := loadLobbyPageFrom(t.Context(), q, nil, 1, own, true, now); err != nil || q.calls != 0 {
			t.Fatalf("empty page queried: %d/%v", q.calls, err)
		}
		q.calls = 0
		if _, err := loadLobbyPageFrom(t.Context(), q, []uint32{1, 2, 2}, 1, own, false, now); err != nil || q.calls != 6 {
			t.Fatalf("deduplicated/no-equipment page: %d/%v", q.calls, err)
		}
	}
	t.Log("synthetic_accounts=300 sort_keys=299 sort_selects=1 page_sizes=7/30/100 page_selects=7 each; main/read-only pools equivalent")
	// The exclusive end boundary must remove only the temporary bit, while a
	// permanent staff override and weekly colour keep their original semantics.
	page, err := store.LoadLobbyPage(t.Context(), []uint32{2, 3}, 1, own, true, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, uin := range []uint32{2, 3} {
		p, err := store.LoadPublicProfile(t.Context(), uin)
		if err != nil {
			t.Fatal(err)
		}
		identity, err := store.EffectiveIdentity(t.Context(), uin, p.Identity, now.Add(time.Hour))
		if err != nil || page[uin].Profile.Identity != identity {
			t.Fatalf("expiry mismatch: %v", err)
		}
	}
}

func TestLobbyPageErrorsAreNotCached(t *testing.T) {
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "page-errors.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	p := game.DefaultPlayerProfile()
	if err := store.Save(t.Context(), 1, p); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, uins := range [][]uint32{{0}, make([]uint32, 101)} {
		if _, err := store.LoadLobbyPage(t.Context(), uins, 0, p, true, now); err == nil {
			t.Fatal("invalid page accepted")
		}
	}
	if _, err := store.LoadLobbyPage(t.Context(), []uint32{2}, 0, p, true, now); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing row=%v", err)
	}
	if _, err := store.db.Exec(`UPDATE local_players SET profile_json=json_set(profile_json,'$.game_info.points',1631150001) WHERE uin=1`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadLobbyPage(t.Context(), []uint32{1}, 0, p, true, now); err == nil {
		t.Fatal("out-of-range public profile accepted")
	}
	encoded, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.Exec(`UPDATE local_players SET profile_json=? WHERE uin=1`, string(encoded)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.LoadLobbyPage(t.Context(), []uint32{1}, 0, p, true, now); err != nil {
		t.Fatalf("repair not visible: %v", err)
	}
}

package persistence

import (
	"context"
	"path/filepath"
	"qqtang/internal/protocol/game"
	"reflect"
	"testing"
)

func TestLoadPublicProfileBoundary(t *testing.T) {
	ctx := context.Background()
	s, e := OpenPlayerStore(filepath.Join(t.TempDir(), "fictional.sqlite"))
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	p := game.DefaultPlayerProfile()
	p.Nickname = "public"
	p.IconID = 7
	p.Honor = 123
	p.TutorialCompleted = true
	p.Inventory = []game.ItemInfo{game.NewPermanentItemInfo(1000, 3)}
	if e = s.Save(ctx, 9900001, p); e != nil {
		t.Fatal(e)
	}
	full, e := s.Load(ctx, 9900001)
	if e != nil {
		t.Fatal(e)
	}
	public, e := s.LoadPublicProfile(ctx, 9900001)
	if e != nil {
		t.Fatal(e)
	}
	full.Inventory = nil
	if !reflect.DeepEqual(full, public) {
		t.Fatal("public fields differ")
	}
	if _, e = s.db.Exec("UPDATE player_inventory SET quantity=0 WHERE uin=?", 9900001); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Load(ctx, 9900001); e == nil {
		t.Fatal("full Load accepted corrupt quantity")
	}
	if _, e = s.LoadPublicProfile(ctx, 9900001); e != nil {
		t.Fatal("unshown inventory suppressed public profile", e)
	}
	// Inventory type/row count intentionally belongs to full Load, not a public listing.
	if _, e = s.db.Exec("PRAGMA ignore_check_constraints=ON"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("INSERT INTO player_inventory SELECT uin,item_id+65536,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period FROM player_inventory WHERE uin=?", 9900001); e != nil {
		t.Fatal(e)
	}
	if _, e = s.LoadPublicProfile(ctx, 9900001); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE player_inventory SET quantity=3 WHERE uin=?", 9900001); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("WITH RECURSIVE ids(n) AS (VALUES(2000) UNION ALL SELECT n+1 FROM ids WHERE n<3100) INSERT INTO player_inventory(uin,item_id,quantity,item_status,item_role_id,item_effect,item_color,buy_time,available_period) SELECT 9900001,n,1,0,0,0,0,0,4294967295 FROM ids"); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Load(ctx, 9900001); e == nil {
		t.Fatal("full Load accepted overcapacity inventory")
	}
	if _, e = s.LoadPublicProfile(ctx, 9900001); e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE local_players SET profile_json='{}' WHERE uin=?", 9900001); e != nil {
		t.Fatal(e)
	}
	if _, e = s.LoadPublicProfile(ctx, 9900001); e == nil {
		t.Fatal("invalid public profile accepted")
	}
	if _, e = s.LoadPublicProfile(ctx, 0); e == nil {
		t.Fatal("zero UIN accepted")
	}
	if _, e = s.LoadPublicProfile(ctx, 9999999); e == nil {
		t.Fatal("missing profile accepted")
	}
}

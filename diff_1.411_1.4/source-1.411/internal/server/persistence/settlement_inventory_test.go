package persistence

import (
	"path/filepath"
	"qqtang/internal/protocol/game"
	"testing"
	"time"
)

func TestSettlementInventoryWritesOnlyChangedRows(t *testing.T) {
	s := newRankingTestStore(t)
	p := game.DefaultPlayerProfile()
	p.Inventory = nil
	for id := uint16(1000); id < 1256; id++ {
		p.Inventory = append(p.Inventory, game.NewPermanentItemInfo(id, 1))
	}
	if err := s.Save(t.Context(), 1, p); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{
		`CREATE TABLE inventory_writes(kind TEXT,item_id INTEGER)`,
		`CREATE TRIGGER inventory_write_i AFTER INSERT ON player_inventory BEGIN INSERT INTO inventory_writes VALUES('insert',NEW.item_id); END`,
		`CREATE TRIGGER inventory_write_u AFTER UPDATE ON player_inventory BEGIN INSERT INTO inventory_writes VALUES('update',NEW.item_id); END`,
		`CREATE TRIGGER inventory_write_d AFTER DELETE ON player_inventory BEGIN INSERT INTO inventory_writes VALUES('delete',OLD.item_id); END`,
	} {
		if _, err := s.db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	save := func(p game.PlayerProfile) {
		t.Helper()
		tx, err := s.db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		if err = saveProfileTxAtMode(t.Context(), tx, 1, p, time.Time{}, true); err != nil {
			t.Fatal(err)
		}
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	p.GameInfo.Point++
	save(p)
	var writes int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM inventory_writes`).Scan(&writes); err != nil || writes != 0 {
		t.Fatalf("unchanged backpack rewritten: %d %v", writes, err)
	}
	p.Inventory[0].NumOfItem = 2
	p.Inventory = p.Inventory[:len(p.Inventory)-1]
	p.Inventory = append(p.Inventory, game.NewPermanentItemInfo(2000, 3))
	save(p)
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM inventory_writes`).Scan(&writes); err != nil || writes != 3 {
		t.Fatalf("expected exactly insert/update/delete: %d %v", writes, err)
	}
	stored, err := s.Load(t.Context(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(stored.Inventory) != 256 {
		t.Fatal("inventory size changed", len(stored.Inventory))
	}
	var updated, added bool
	for _, item := range stored.Inventory {
		if item.ItemID == 1000 {
			updated = item.NumOfItem == 2
		}
		if item.ItemID == 2000 {
			added = item.NumOfItem == 3
		}
		if item.ItemID == 1255 {
			t.Fatal("deleted item survived")
		}
	}
	if !updated || !added {
		t.Fatal("changed items not saved")
	}
}

func BenchmarkSettlementBackpackSave(b *testing.B) {
	for _, incremental := range []bool{false, true} {
		name := "full"
		if incremental {
			name = "incremental"
		}
		b.Run(name, func(b *testing.B) {
			s, err := OpenPlayerStore(filepath.Join(b.TempDir(), "benchmark.sqlite"))
			if err != nil {
				b.Fatal(err)
			}
			defer s.Close()
			p := game.DefaultPlayerProfile()
			p.Inventory = nil
			for id := uint16(1000); id < 1256; id++ {
				p.Inventory = append(p.Inventory, game.NewPermanentItemInfo(id, 1))
			}
			if err = s.Save(b.Context(), 1, p); err != nil {
				b.Fatal(err)
			}
			b.ResetTimer()
			for n := 0; n < b.N; n++ {
				p.GameInfo.Point++
				tx, err := s.db.BeginTx(b.Context(), nil)
				if err != nil {
					b.Fatal(err)
				}
				if err = saveProfileTxAtMode(b.Context(), tx, 1, p, time.Time{}, incremental); err != nil {
					tx.Rollback()
					b.Fatal(err)
				}
				if err = tx.Commit(); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

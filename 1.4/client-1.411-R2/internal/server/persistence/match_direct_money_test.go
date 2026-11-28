package persistence

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestMatchDirectMoneyMigrationKeepsHistoricalRowsUnattributed(t *testing.T) {
	for _, drop := range [][]string{{"direct_requested", "direct_awarded"}, {"direct_requested"}, {"direct_awarded"}} {
		path := filepath.Join(t.TempDir(), "old.sqlite")
		s, err := OpenPlayerStore(path)
		if err != nil {
			t.Fatal(err)
		}
		const nonce = "0123456789abcdef0123456789abcdef"
		if _, err = s.db.Exec(`INSERT INTO match_money_receipts(run_nonce,stage_game_id,uin,bucket,day,requested,awarded,daily_limit,daily_total) VALUES(?,77,1,'competitive','2026-11-24',125,125,50000,125)`, nonce); err != nil {
			t.Fatal(err)
		}
		for _, column := range drop {
			if _, err = s.db.Exec(`ALTER TABLE match_money_receipts DROP COLUMN ` + column); err != nil {
				t.Fatal(err)
			}
		}
		s.Close()
		s, err = OpenPlayerStore(path)
		if err != nil {
			t.Fatal(err)
		}
		receipt, found, err := s.MatchDirectMoneyReceipt(t.Context(), nonce, 77, 1)
		if err != nil || !found || receipt != (DirectMoneyReceipt{}) {
			t.Fatal("old total misattributed", receipt, found, err)
		}
		s.Close()
	}
}

func TestMatchDirectMoneyRejectsImpossibleSplit(t *testing.T) {
	award := MoneyAward{Bucket: "competitive", Day: "2026-11-24", DailyLimit: 50000, Requested: 40, DirectRequested: 75}
	if err := award.validate(); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatal(err)
	}
}

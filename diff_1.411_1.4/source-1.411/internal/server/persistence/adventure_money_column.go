package persistence

import "context"

func (s *PlayerStore) normalizeAdventureMoneyColumn(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(adventure_reward_ledger)`)
	if err != nil {
		return err
	}
	found, teamFound := false, false
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var def any
		if err = rows.Scan(&cid, &name, &kind, &notnull, &def, &pk); err != nil {
			rows.Close()
			return err
		}
		if name == "money_policy_json" {
			found = true
		}
		teamFound = teamFound || name == "team_money_award_json"
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	if !found {
		_, err = s.db.ExecContext(ctx, `ALTER TABLE adventure_reward_ledger ADD COLUMN money_policy_json TEXT NOT NULL DEFAULT 'null'`)
		if err != nil {
			return err
		}
	}
	if !teamFound {
		_, err = s.db.ExecContext(ctx, `ALTER TABLE adventure_reward_ledger ADD COLUMN team_money_award_json TEXT NOT NULL DEFAULT 'null'`)
	}
	return err
}

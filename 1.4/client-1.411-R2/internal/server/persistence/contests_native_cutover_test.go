package persistence

import (
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"qqtang/internal/game/contests"
)

// Inspect only our disposable fixture's replay schema and rows. A refused
// restart must not silently CREATE missing tables or mutate any raw run.
func nativeReplaySchemaSnapshot(t *testing.T, db *sql.DB) map[string]string {
	t.Helper()
	rows, err := db.Query(`SELECT type,name,tbl_name,sql FROM sqlite_master
	 WHERE name GLOB 'contest_replay_*' OR name IN ('contest_native_evidence','contest_native_evidence_immutable')
	 OR (type='trigger' AND tbl_name IN ('contest_replay_contracts','contest_native_evidence','contest_replay_legacy_runs','contest_replay_cutover')) ORDER BY type,name`)
	if err != nil {
		t.Fatal(err)
	}
	var schema [][]any
	for rows.Next() {
		var kind, name, table string
		var statement sql.NullString
		if err = rows.Scan(&kind, &name, &table, &statement); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		schema = append(schema, []any{kind, name, table, statement})
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(schema)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{"schema": contestNativeSHA(string(encoded))}
	for _, table := range []string{"contest_runs", "contest_replay_contracts", "contest_native_evidence", "contest_replay_legacy_runs", "contest_replay_cutover"} {
		var exists int
		if err = db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, table).Scan(&exists); err != nil {
			t.Fatal(err)
		}
		if exists == 0 {
			continue
		}
		rows, err = db.Query(`SELECT * FROM ` + table + ` ORDER BY rowid`)
		if err != nil {
			t.Fatal(err)
		}
		columns, err := rows.Columns()
		if err != nil {
			rows.Close()
			t.Fatal(err)
		}
		var all [][]any
		for rows.Next() {
			values := make([]any, len(columns))
			pointers := make([]any, len(columns))
			for i := range values {
				pointers[i] = &values[i]
			}
			if err = rows.Scan(pointers...); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			all = append(all, values)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			t.Fatal(err)
		}
		encoded, err = json.Marshal(all)
		if err != nil {
			t.Fatal(err)
		}
		out[table] = contestNativeSHA(string(encoded))
	}
	return out
}

func TestContestNativePersistenceExistingSchemaCannotRepeatCutover(t *testing.T) {
	cases := []struct{ name, damage string }{
		{"empty_marker", `DELETE FROM contest_replay_cutover`},
		{"wrong_version", `PRAGMA ignore_check_constraints=ON; UPDATE contest_replay_cutover SET version=2`},
		{"wrong_id", `PRAGMA ignore_check_constraints=ON; UPDATE contest_replay_cutover SET id=2`},
		{"extra_marker", `PRAGMA ignore_check_constraints=ON; INSERT INTO contest_replay_cutover VALUES(2,1)`},
		{"null_version", `DROP TABLE contest_replay_cutover; CREATE TABLE contest_replay_cutover(id INTEGER PRIMARY KEY,version INTEGER); INSERT INTO contest_replay_cutover VALUES(1,NULL)`},
		{"wrong_table_contract", `DROP TABLE contest_replay_cutover; CREATE TABLE contest_replay_cutover(id INTEGER PRIMARY KEY,version INTEGER); INSERT INTO contest_replay_cutover VALUES(1,1)`},
		{"partial_contract_only", `DROP TABLE contest_native_evidence; DROP TABLE contest_replay_legacy_runs; DROP TABLE contest_replay_cutover`},
		{"missing_contract_table", `DROP TABLE contest_native_evidence; DROP TABLE contest_replay_contracts`},
		{"missing_evidence_table", `DROP TABLE contest_native_evidence`},
		{"missing_legacy_table", `DROP TABLE contest_replay_legacy_runs`},
		{"missing_marker_table", `DROP TABLE contest_replay_cutover`},
		{"missing_identity_trigger", `DROP TRIGGER contest_replay_contract_identity_immutable`},
		{"missing_manifest_trigger", `DROP TRIGGER contest_replay_contract_manifest_immutable`},
		{"missing_evidence_trigger", `DROP TRIGGER contest_native_evidence_immutable`},
		{"missing_legacy_trigger", `DROP TRIGGER contest_replay_legacy_identity_immutable`},
		{"unknown_related_trigger", `CREATE TRIGGER fixture_unrecognized_replay_trigger AFTER INSERT ON contest_replay_cutover BEGIN SELECT 1; END`},
		{"unknown_related_table", `CREATE TABLE contest_replay_unknown_version(x INTEGER)`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "cutover-corruption.sqlite")
			store, err := OpenPlayerStore(path)
			if err != nil {
				t.Fatal(err)
			}
			saveRankingTestProfile(t, store, 2, 0, 0)
			run := contestFixture(61, 2, contests.Speedrun, time.Date(2026, 10, 24, 1, 0, 0, 0, time.UTC))
			if _, err = store.StartContest(t.Context(), run); err != nil {
				store.Close()
				t.Fatal(err)
			}
			nativeMustExec(t, store, tc.damage)
			before := nativeReplaySchemaSnapshot(t, store.db)
			if err = store.Close(); err != nil {
				t.Fatal(err)
			}
			reopened, err := OpenPlayerStore(path)
			if err == nil {
				reopened.Close()
				t.Fatal("existing damaged schema was repaired or resnapshotted")
			}
			if !errors.Is(err, ErrContestReplaySchemaInvalid) {
				t.Fatalf("expected explicit schema/cutover refusal, got %v", err)
			}
			readOnly, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro")
			if err != nil {
				t.Fatal(err)
			}
			defer readOnly.Close()
			if _, err = readOnly.Exec(`PRAGMA query_only=ON`); err != nil {
				t.Fatal(err)
			}
			if after := nativeReplaySchemaSnapshot(t, readOnly); !reflect.DeepEqual(before, after) {
				t.Fatalf("refused restart changed schema, frozen identities or original run: before %v after %v", before, after)
			}
		})
	}
}

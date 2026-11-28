package persistence

// Independent proposed counterexamples. NOT RUN by D. Overlay this one file
// onto the same 34-file S01 fixture; every database comes from t.TempDir().
import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestDS01WindowDuplicateMustValidateFullStoredProof(t *testing.T) {
	mutations := []struct {
		name  string
		apply func(*MemoryWindowObservationAudit)
	}{
		{"proof_uin", func(p *MemoryWindowObservationAudit) { p.UIN++ }},
		{"proof_room_id", func(p *MemoryWindowObservationAudit) { p.RoomID++ }},
		{"proof_game_id", func(p *MemoryWindowObservationAudit) { p.GameID++ }},
		{"proof_stage_id", func(p *MemoryWindowObservationAudit) { p.StageID++ }},
		// A producer restart may retain the first *different but valid* binding.
		// An absent/noncanonical digest is not a valid first binding.
		{"noncanonical_first_binding", func(p *MemoryWindowObservationAudit) { p.FirstBindingSHA256 = "not-a-digest" }},
		{"missing_windows", func(p *MemoryWindowObservationAudit) { p.Windows = nil }},
		{"wrong_window_rva", func(p *MemoryWindowObservationAudit) { p.Windows[0].RVA++ }},
		{"wrong_window_width", func(p *MemoryWindowObservationAudit) { p.Windows[0].Width++ }},
		{"duplicate_window_id", func(p *MemoryWindowObservationAudit) { p.Windows[1].ID = p.Windows[0].ID }},
		{"wrong_expected_bytes", func(p *MemoryWindowObservationAudit) { p.Windows[0].ExpectedHex = "000000000000" }},
		{"wrong_observed_bytes", func(p *MemoryWindowObservationAudit) { p.Windows[0].ObservedHex = "ffffffffffff" }},
		{"wrong_readability", func(p *MemoryWindowObservationAudit) { p.Windows[0].StableReadable = false }},
	}
	for _, mutation := range mutations {
		t.Run(mutation.name, func(t *testing.T) {
			store, request := windowObservationFixture(t)
			request.Sample.Values[0] ^= 1
			before, err := store.Load(t.Context(), request.UIN)
			if err != nil {
				t.Fatal(err)
			}
			first, err := store.RecordMemoryWindowObservation(t.Context(), request)
			if err != nil || !first.Created || len(first.EventID) != 64 {
				t.Fatal(first, err)
			}
			var raw string
			if err = store.db.QueryRow(`SELECT evidence_json FROM enforcement_evidence WHERE event_id=?`, first.EventID).Scan(&raw); err != nil {
				t.Fatal(err)
			}
			var proof MemoryWindowObservationAudit
			if err = json.Unmarshal([]byte(raw), &proof); err != nil {
				t.Fatal(err)
			}
			mutation.apply(&proof)
			corrupt, err := json.Marshal(proof)
			if err != nil {
				t.Fatal(err)
			}
			// Leave every indexed row field and all event-ID inputs untouched.
			if _, err = store.db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`, string(corrupt), first.EventID); err != nil {
				t.Fatal(err)
			}
			got, err := store.RecordMemoryWindowObservation(t.Context(), request)
			t.Logf("mutation=%s error=%v receipt=%+v", mutation.name, err, got)
			if err == nil || got.EventID != "" || got.Status != "" || got.Created {
				t.Errorf("invalid stored proof was acknowledged: error=%v receipt=%+v; want error plus empty event_id/status and created=false", err, got)
			}
			after, loadErr := store.Load(t.Context(), request.UIN)
			if loadErr != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("fixture account changed", loadErr)
			}
			var rows int
			if err = store.db.QueryRow(`SELECT count(*) FROM enforcement_evidence`).Scan(&rows); err != nil || rows != 1 {
				t.Fatal("duplicate created another row", rows, err)
			}
		})
	}
}

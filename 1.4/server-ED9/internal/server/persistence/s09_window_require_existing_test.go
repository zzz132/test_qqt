package persistence

// Authored A09 contract tests, using the existing owned TempDir store fixture.
// Go/SQLite/race execution by this worker is NOT_RUN. Root's original wire
// counterexamples remain unchanged and are separate mandatory acceptance tests.
import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"qqtang/internal/game/memorywindow"
	"qqtang/internal/game/memorywindowv2"
)

type s09WindowCase struct {
	store *PlayerStore
	v2 bool
	v1Request MemoryWindowObservationRequest
	v2Request MemoryWindowV2ObservationRequest
	status string
}

func s09WindowFixture(t *testing.T, v2 bool, mode string) s09WindowCase {
	t.Helper()
	store, previous := windowObservationFixture(t)
	sample, err := memorywindowv2.ParseSample("ok", "1ffff", memorywindowv2.BaselineHex)
	if err != nil { t.Fatal(err) }
	current := MemoryWindowV2ObservationRequest{
		UIN: previous.UIN, RoomID: previous.RoomID, GameID: previous.GameID, StageID: previous.StageID,
		ScopeSHA256: previous.ScopeSHA256, BindingSHA256: previous.BindingSHA256,
		ManifestSHA256: memorywindowv2.ManifestSHA256(), ProfileSHA256: memorywindowv2.ProfileSHA256(),
		QualificationSHA256: strings.Repeat("d", 64), Sample: sample, BoundOnline: true,
	}
	status := "no_change"
	switch mode {
	case "changed":
		previous.Sample.Values[0] ^= 1
		current.Sample.Values[0] ^= 1
		status = "monitor_recorded"
	case "health":
		previous.Sample = memorywindow.Sample{Status: memorywindow.StatusProfileUnverified}
		previous.HealthOrdinal = 1
		current.Sample = memorywindowv2.Sample{Status: memorywindowv2.StatusProfileUnverified}
		current.QualificationSHA256 = memorywindowv2.ZeroDigest
		current.HealthOrdinal = 1
		status = "monitor_health"
	case "no_change":
	default:
		t.Fatalf("invalid fixture mode %q", mode)
	}
	return s09WindowCase{store: store, v2: v2, v1Request: previous, v2Request: current, status: status}
}

func (f s09WindowCase) record(ctx context.Context, requireExisting bool, binding string, beforeCommit func() error) (MemoryWindowObservationReceipt, error) {
	if f.v2 {
		r := f.v2Request
		r.RequireExisting, r.BindingSHA256, r.BeforeCommit = requireExisting, binding, beforeCommit
		return f.store.RecordMemoryWindowV2Observation(ctx, r)
	}
	r := f.v1Request
	r.RequireExisting, r.BindingSHA256, r.BeforeCommit = requireExisting, binding, beforeCommit
	return f.store.RecordMemoryWindowObservation(ctx, r)
}

func s09Proof(t *testing.T, store *PlayerStore, id string) []byte {
	t.Helper()
	var raw []byte
	if err := store.db.QueryRow(`SELECT evidence_json FROM enforcement_evidence WHERE event_id=?`, id).Scan(&raw); err != nil { t.Fatal(err) }
	return raw
}

func s09Rows(t *testing.T, store *PlayerStore, want int) {
	t.Helper()
	var rows int
	if err := store.db.QueryRow(`SELECT count(*) FROM enforcement_evidence`).Scan(&rows); err != nil || rows != want { t.Fatalf("evidence rows=%d want=%d err=%v", rows, want, err) }
}

func s09NoReceipt(t *testing.T, got MemoryWindowObservationReceipt, err error) {
	t.Helper()
	if err == nil || got != (MemoryWindowObservationReceipt{}) { t.Fatalf("expected error and completely empty receipt: %+v err=%v", got, err) }
}

func s09ForbidEvidenceWrites(t *testing.T, store *PlayerStore) {
	t.Helper()
	// A BEFORE INSERT trigger runs even for an existing ID under INSERT OR
	// IGNORE. Success with this trigger proves the existing-only path performs
	// a read, instead of trying an ignored insert or an automatic repair.
	if _, err := store.db.Exec(`CREATE TRIGGER s09_no_insert BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'A09 forbidden evidence INSERT'); END`); err != nil { t.Fatal(err) }
	if _, err := store.db.Exec(`CREATE TRIGGER s09_no_update BEFORE UPDATE ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'A09 forbidden evidence UPDATE'); END`); err != nil { t.Fatal(err) }
}

func TestS09WindowRequireExistingReadsOriginalReceiptAndRejectsMissing(t *testing.T) {
	for _, v2 := range []bool{false, true} {
		for _, mode := range []string{"changed", "health"} {
			t.Run(fmt.Sprintf("v2=%t/%s", v2, mode), func(t *testing.T) {
				f := s09WindowFixture(t, v2, mode)
				ownerBefore, err := f.store.Load(t.Context(), f.v1Request.UIN)
				if err != nil { t.Fatal(err) }
				peerBefore, err := f.store.Load(t.Context(), 2)
				if err != nil { t.Fatal(err) }
				first, err := f.record(t.Context(), false, strings.Repeat("b", 64), nil)
				if err != nil || !first.Created || first.Status != f.status || first.EventID == "" { t.Fatal(first, err) }
				original := s09Proof(t, f.store, first.EventID)
				s09ForbidEvidenceWrites(t, f.store)
				calls := 0
				acceptedGuard := func() error { calls++; return nil }
				second, err := f.record(t.Context(), true, strings.Repeat("c", 64), acceptedGuard)
				if err != nil || second.Created || second.EventID != first.EventID || second.Status != f.status || calls != 1 { t.Fatal("canonical new binding must reuse original receipt read-only", second, err, calls) }
				if !bytes.Equal(original, s09Proof(t, f.store, first.EventID)) { t.Fatal("legal retry rewrote first binding or proof bytes") }
				denied := errors.New("synthetic current-owner recheck denied")
				got, err := f.record(t.Context(), true, strings.Repeat("d", 64), func() error { calls++; return denied })
				s09NoReceipt(t, got, err)
				if !errors.Is(err, denied) || calls != 2 || !bytes.Equal(original, s09Proof(t, f.store, first.EventID)) { t.Fatal("existing-only guard was bypassed or record changed", err, calls) }
				deleted, err := f.store.db.Exec(`DELETE FROM enforcement_evidence WHERE event_id=?`, first.EventID)
				if err != nil { t.Fatal(err) }
				if n, err := deleted.RowsAffected(); err != nil || n != 1 { t.Fatal("exact owned row deletion prerequisite", n, err) }
				got, err = f.record(t.Context(), true, strings.Repeat("e", 64), acceptedGuard)
				s09NoReceipt(t, got, err)
				if !errors.Is(err, sql.ErrNoRows) || calls != 2 { t.Fatal("missing receipt attempted a write, reached guard or hid missing-row error", err, calls) }
				s09Rows(t, f.store, 0)
				ownerAfter, err := f.store.Load(t.Context(), f.v1Request.UIN)
				peerAfter, peerErr := f.store.Load(t.Context(), 2)
				if err != nil || peerErr != nil || !reflect.DeepEqual(ownerBefore, ownerAfter) || !reflect.DeepEqual(peerBefore, peerAfter) { t.Fatal("read-only retry changed an account", err, peerErr) }
				var actions int
				if err = f.store.db.QueryRow(`SELECT count(*) FROM adventure_guard_actions`).Scan(&actions); err != nil || actions != 0 { t.Fatal("window retry created an old direct action", actions, err) }
			})
		}
	}
}

func TestS09WindowRequireExistingStillRechecksCanonicalProof(t *testing.T) {
	for _, v2 := range []bool{false, true} {
		for _, field := range []string{"first_binding", "window_width"} {
			t.Run(fmt.Sprintf("v2=%t/%s", v2, field), func(t *testing.T) {
				f := s09WindowFixture(t, v2, "health")
				first, err := f.record(t.Context(), false, strings.Repeat("b", 64), nil)
				if err != nil || !first.Created { t.Fatal(first, err) }
				var proof map[string]json.RawMessage
				if err = json.Unmarshal(s09Proof(t, f.store, first.EventID), &proof); err != nil { t.Fatal(err) }
				if field == "first_binding" {
					proof["first_binding_sha256"], err = json.Marshal(strings.Repeat("B", 64))
				} else {
					var windows []map[string]json.RawMessage
					if err = json.Unmarshal(proof["windows"], &windows); err != nil || len(windows) == 0 { t.Fatal(err) }
					windows[0]["width"] = json.RawMessage("0")
					proof["windows"], err = json.Marshal(windows)
				}
				if err != nil { t.Fatal(err) }
				corrupt, err := json.Marshal(proof)
				if err != nil { t.Fatal(err) }
				if _, err = f.store.db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`, string(corrupt), first.EventID); err != nil { t.Fatal(err) }
				s09ForbidEvidenceWrites(t, f.store)
				calls := 0
				got, err := f.record(t.Context(), true, strings.Repeat("c", 64), func() error { calls++; return nil })
				s09NoReceipt(t, got, err)
				if calls != 0 || !bytes.Equal(corrupt, s09Proof(t, f.store, first.EventID)) { t.Fatal("invalid original proof reached guard or was repaired", calls) }
				s09Rows(t, f.store, 1)
			})
		}
	}
}

func TestS09WindowFirstAttemptFailureKeepsInsertionRetryAvailable(t *testing.T) {
	for _, v2 := range []bool{false, true} {
		for _, mode := range []string{"changed", "health"} {
			t.Run(fmt.Sprintf("v2=%t/%s", v2, mode), func(t *testing.T) {
				f := s09WindowFixture(t, v2, mode)
				if _, err := f.store.db.Exec(`CREATE TRIGGER s09_first_insert_failure BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'synthetic first insert failure'); END`); err != nil { t.Fatal(err) }
				got, err := f.record(t.Context(), false, strings.Repeat("b", 64), nil)
				s09NoReceipt(t, got, err)
				s09Rows(t, f.store, 0)
				if _, err = f.store.db.Exec(`DROP TRIGGER s09_first_insert_failure`); err != nil { t.Fatal(err) }
				denied := errors.New("synthetic precommit rollback")
				got, err = f.record(t.Context(), false, strings.Repeat("b", 64), func() error { return denied })
				s09NoReceipt(t, got, err)
				if !errors.Is(err, denied) { t.Fatal(err) }
				s09Rows(t, f.store, 0)
				first, err := f.record(t.Context(), false, strings.Repeat("b", 64), nil)
				if err != nil || !first.Created || first.EventID == "" || first.Status != f.status { t.Fatal("unconsumed first attempt cannot insert after rollback", first, err) }
				s09Rows(t, f.store, 1)
			})
		}
	}
}

func TestS09WindowEventlessNoChangeIgnoresHistoricalRowRequirement(t *testing.T) {
	for _, v2 := range []bool{false, true} {
		t.Run(fmt.Sprintf("v2=%t", v2), func(t *testing.T) {
			f := s09WindowFixture(t, v2, "no_change")
			s09ForbidEvidenceWrites(t, f.store)
			for _, existing := range []bool{false, true} {
				got, err := f.record(t.Context(), existing, strings.Repeat("b", 64), nil)
				if err != nil || got.Status != "no_change" || got.EventID != "" || got.Created { t.Fatal("legitimate eventless no-change rejected", existing, got, err) }
				s09Rows(t, f.store, 0)
			}
		})
	}
}

func TestS09WindowRequireExistingConcurrentCanonicalReadOnlyRetries(t *testing.T) {
	for _, v2 := range []bool{false, true} {
		for _, mode := range []string{"changed", "health"} {
			t.Run(fmt.Sprintf("v2=%t/%s", v2, mode), func(t *testing.T) {
				f := s09WindowFixture(t, v2, mode)
				first, err := f.record(t.Context(), false, strings.Repeat("b", 64), nil)
				if err != nil || !first.Created { t.Fatal(first, err) }
				original := s09Proof(t, f.store, first.EventID)
				s09ForbidEvidenceWrites(t, f.store)
				type result struct { receipt MemoryWindowObservationReceipt; err error }
				results := make(chan result, 8)
				start := make(chan struct{})
				var group sync.WaitGroup
				for i := 0; i < 8; i++ {
					group.Add(1)
					go func(index int) {
						defer group.Done()
						<-start
						got, err := f.record(t.Context(), true, fmt.Sprintf("%064x", index+1), nil)
						results <- result{got, err}
					}(i)
				}
				close(start)
				group.Wait()
				close(results)
				for item := range results {
					if item.err != nil || item.receipt.Created || item.receipt.EventID != first.EventID || item.receipt.Status != f.status { t.Fatal(item) }
				}
				s09Rows(t, f.store, 1)
				if !bytes.Equal(original, s09Proof(t, f.store, first.EventID)) { t.Fatal("concurrent existing-only retry changed first proof") }
			})
		}
	}
}

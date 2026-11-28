package persistence

import (
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"qqtang/internal/game/clientintegrity15"
	"qqtang/internal/protocol/game"
)

func integrity15Store(t *testing.T) (*PlayerStore, Integrity15BanRequest) {
	t.Helper()
	store, err := OpenPlayerStore(filepath.Join(t.TempDir(), "integrity15-synthetic.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	for _, uin := range []uint32{1, 2} {
		if err = store.Save(t.Context(), uin, game.DefaultPlayerProfile()); err != nil {
			t.Fatal(err)
		}
	}
	request := Integrity15BanRequest{UIN: 1, RoomID: 7, GameID: 77, StageID: 88, BindingSHA256: strings.Repeat("a", 64),
		ManifestSHA256: clientintegrity15.ManifestSHA256(), BoundOnline: true}
	for _, m := range clientintegrity15.Baseline().Modules {
		request.Modules = append(request.Modules, clientintegrity15.ModuleIdentity{ID: m.ID, SHA256: m.SHA256, Timestamp: m.Timestamp, ImageSize: m.ImageSize})
	}
	for _, p := range clientintegrity15.Baseline().Points {
		b, _ := hex.DecodeString(p.Expected)
		request.Readings = append(request.Readings, clientintegrity15.Observation{PointID: p.ID, Actual: b[0], Readable: true})
	}
	return store, request
}

func TestIntegrity15BanAndGMReceiptAreAtomicSelfOnlyAndNotExperiencePenalty(t *testing.T) {
	store, request := integrity15Store(t)
	before, _ := store.Load(t.Context(), 1)
	request.Readings[0].Actual ^= 1
	receipt, err := store.ApplyIntegrity15Ban(t.Context(), request)
	if err != nil || !receipt.Applied || receipt.Confirmed != 1 {
		t.Fatal(receipt, err)
	}
	target, _ := store.Load(t.Context(), 1)
	peer, _ := store.Load(t.Context(), 2)
	if !target.BanPermanent() || peer.BanActive(time.Now()) || target.GameInfo != before.GameInfo {
		t.Fatal("wrong target or unintended balance penalty", target, peer)
	}
	events, err := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 1 || events[0].ID != receipt.EventID || events[0].Action != "ban_matching_account" {
		t.Fatal("matching durable GM notice absent", events, err)
	}
	var audit Integrity15BanAudit
	if err = json.Unmarshal(events[0].Evidence, &audit); err != nil || audit.ExperienceDebit != 0 || audit.UIN != 1 ||
		audit.ManifestSHA256 != request.ManifestSHA256 || audit.Points[0].Actual == audit.Points[0].Expected {
		t.Fatal("specific bytes/module/account proof missing", audit, err)
	}
	if err = store.Save(t.Context(), 1, before); err != nil {
		t.Fatal(err)
	}
	target, _ = store.Load(t.Context(), 1)
	if !target.BanPermanent() {
		t.Fatal("stale ordinary profile save removed the confirmed ban")
	}
	if err = store.OverrideAdventureGuardBan(t.Context(), 1, 0, ""); err != nil {
		t.Fatal(err)
	}
	duplicate, err := store.ApplyIntegrity15Ban(t.Context(), request)
	target, _ = store.Load(t.Context(), 1)
	events, _ = store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || duplicate.Applied || duplicate.EventID != receipt.EventID || target.BanActive(time.Now()) || len(events) != 1 {
		t.Fatal("duplicate revived ban after GM unban or notified twice", duplicate, err)
	}
}

func TestIntegrity15UnchangedReadFailureUnknownVersionWritableDataAndReplayDoNotBan(t *testing.T) {
	for _, kind := range []string{"unchanged", "unreadable", "unknown_version", "unbound_replay", "writable_data_unproven"} {
		t.Run(kind, func(t *testing.T) {
			store, request := integrity15Store(t)
			if kind == "unreadable" {
				request.Readings[0].Actual ^= 1
				request.Readings[0].Readable = false
			}
			if kind == "unknown_version" {
				request.Modules[0].SHA256 = strings.Repeat("b", 64)
				request.Readings[0].Actual ^= 1
			}
			if kind == "unbound_replay" {
				request.BoundOnline = false
				request.Readings[0].Actual ^= 1
			}
			if kind == "writable_data_unproven" {
				request.Readings[7].Actual ^= 1
			}
			receipt, err := store.ApplyIntegrity15Ban(t.Context(), request)
			profile, _ := store.Load(t.Context(), 1)
			events, _ := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || receipt.Applied || profile.BanActive(time.Now()) || len(events) != 0 {
				t.Fatal("non-proof became an account action/GM ban notice", receipt, err)
			}
		})
	}
}

func TestIntegrity15EvidenceFailureRollsBackAndConcurrentRetryCommitsOnce(t *testing.T) {
	store, request := integrity15Store(t)
	request.Readings[0].Actual ^= 1
	if _, err := store.db.Exec(`CREATE TRIGGER fail_integrity15_receipt BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	if _, err := store.ApplyIntegrity15Ban(t.Context(), request); err == nil {
		t.Fatal("audit write failure hidden")
	}
	profile, _ := store.Load(t.Context(), 1)
	if profile.BanActive(time.Now()) {
		t.Fatal("ban committed without the exact evidence")
	}
	var actions int
	if err := store.db.QueryRow(`SELECT count(*) FROM adventure_guard_actions`).Scan(&actions); err != nil || actions != 0 {
		t.Fatal("failed evidence left a sealed action", actions, err)
	}
	if _, err := store.db.Exec(`DROP TRIGGER fail_integrity15_receipt`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var applied atomic.Int32
	errors := make(chan error, 16)
	for n := 0; n < 16; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			receipt, err := store.ApplyIntegrity15Ban(t.Context(), request)
			if receipt.Applied {
				applied.Add(1)
			}
			errors <- err
		}()
	}
	wg.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	events, _ := store.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if applied.Load() != 1 || len(events) != 1 {
		t.Fatal("concurrent reports repeated action or GM notice", applied.Load(), len(events))
	}
}

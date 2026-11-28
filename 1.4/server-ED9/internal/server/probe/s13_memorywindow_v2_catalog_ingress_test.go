package probe

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func s13CatalogFixture(t *testing.T) (matchStartDeliveryFixture, string) {
	t.Helper()
	f, path := windowV2Fixture(t) // Existing actual dispatcher, own TempDir SQLite/net.Pipes.
	f.server.config.MemoryWindowV2ApprovedCatalogSHA256 = ""
	f.server.config.MemoryWindowV2ApprovedCatalogs = s13CatalogTable()
	return f, path
}

func s13PrivateNotices(t *testing.T, packets []game.LocalPacketInspection) [][]string {
	t.Helper()
	var notices [][]string
	for _, packet := range packets {
		if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 {
			continue
		}
		n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
		if n > len(packet.Payload)-6 {
			t.Fatal("truncated own private notice")
		}
		text := string(packet.Payload[6 : 6+n])
		if strings.HasPrefix(text, "QQT_MW2|") {
			notices = append(notices, strings.Split(text, "|"))
		}
	}
	return notices
}

func TestS13MemoryWindowV2TwoApprovedVariantsActualIngressAndZeroHealth(t *testing.T) {
	f, _ := s13CatalogFixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	peerWire := recordMatchStartDelivery(t, f.server, f.peer)
	windowV2PreparePeerDeliveryTemplate(t, f)
	var previousChallenge string
	for index, entry := range s13CatalogTable() {
		producer := fmt.Sprintf("%032x", index+1)
		request, ready := windowV2Dispatch(t, f, f.owner, windowV2ReadyText(f.owner, producer, entry.CatalogSHA256))
		if ready.result != "qqt_memorywindow_v2_ready" || ready.postResponse == nil || f.owner.memoryWindowV2 == nil {
			t.Fatal("approved complete variant rejected at real READY", index, ready.result)
		}
		binding := f.owner.memoryWindowV2
		if binding.Challenge == previousChallenge || binding.QualificationSHA256 != entry.CatalogSHA256 || binding.CatalogApproval == nil {
			t.Fatal("variant switch reused challenge or lost approved snapshot")
		}
		previousChallenge = binding.Challenge
		deliverReadyReentry(t, f, f.owner, request, ready) // Outside session.mu, with actual nonempty request.
		_ = matchStartDeliveredPackets(t, f.server, f.owner, wire) // Client observes READY before advancing its sequence.
		request, report := windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, 1, "ok", "1ffff", memorywindowv2.BaselineHex))
		if report.result != "qqt_memorywindow_v2_no_change" || binding.LastSequence != 1 || binding.LastEvent != "" {
			t.Fatal("approved 17-window/58-byte baseline lost eventless ACK", index, report.result)
		}
		deliverReadyReentry(t, f, f.owner, request, report)
		_ = matchStartDeliveredPackets(t, f.server, f.owner, wire) // Drain ACK before switching producer/catalog.
	}
	notices := s13PrivateNotices(t, matchStartDeliveredPackets(t, f.server, f.owner, wire))
	readyDigests := make(map[string]bool)
	acks := 0
	for _, fields := range notices {
		if len(fields) < 3 {
			t.Fatal(fields)
		}
		tag, err := game.MemoryWindowV2NoticeMAC(bytes.Repeat([]byte{0x51}, 32), f.owner.adventureSecurity.Load().identity, strings.Join(fields[:len(fields)-1], "|"))
		if err != nil || tag != fields[len(fields)-1] {
			t.Fatal("actual catalog control has invalid login MAC", fields, err)
		}
		switch fields[2] {
		case "READY":
			if len(fields) != 12 || fields[6] != memorywindowv2.ManifestSHA256() || fields[7] != memorywindowv2.ProfileSHA256() {
				t.Fatal("READY wire schema changed", fields)
			}
			readyDigests[fields[8]] = true
		case "ACK":
			if len(fields) != 8 || fields[4] != "1" || fields[5] != "no_change" || fields[6] != "" {
				t.Fatal("no_change ACK gained an event or altered its schema", fields)
			}
			acks++
		default:
			t.Fatal("unexpected private monitoring notice", fields)
		}
	}
	if len(readyDigests) != 2 || !readyDigests[strings.Repeat("c", 64)] || !readyDigests[strings.Repeat("d", 64)] || acks != 2 {
		t.Fatal("both approved variants did not traverse the actual private TCP path", readyDigests, acks)
	}
	if peer := s13PrivateNotices(t, matchStartDeliveredPackets(t, f.server, f.peer, peerWire)); len(peer) != 0 {
		t.Fatal("catalog or monitor notice leaked to another player", peer)
	}
	rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(rows) != 0 {
		t.Fatal("eventless no_change fabricated durable evidence", rows, err)
	}
	_, unknown := windowV2Dispatch(t, f, f.owner, windowV2ReadyText(f.owner, strings.Repeat("e", 32), strings.Repeat("e", 64)))
	if unknown.result != "qqt_memorywindow_v2_catalog_unapproved" || unknown.postResponse != nil || f.owner.memoryWindowV2 != nil {
		t.Fatal("unapproved digest retained a qualified binding", unknown.result)
	}
	windowV2Ready(t, f, memorywindowv2.ZeroDigest)
	_, invalid := windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, 1, "ok", "1ffff", memorywindowv2.BaselineHex))
	if invalid.postResponse != nil || f.owner.memoryWindowV2.LastSequence != 0 {
		t.Fatal("zero health declaration admitted an OK snapshot", invalid.result)
	}
	_, health := windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, 1, "module_unknown", "00000", strings.Repeat("0", 116)))
	if health.result != "qqt_memorywindow_v2_monitor_health" || f.owner.memoryWindowV2.LastSequence != 1 {
		t.Fatal("unapproved catalog suppressed independent authenticated zero health", health.result)
	}
	assertMonitorAccountsUntouched(t, f)
}

func TestS13MemoryWindowV2DisabledRevokedAndEmptyTableStayNonpunitive(t *testing.T) {
	for _, mode := range []string{"disabled", "revoked", "empty"} {
		t.Run(mode, func(t *testing.T) {
			f, _ := s13CatalogFixture(t)
			table := s13CatalogTable()
			if mode == "empty" {
				table = MemoryWindowV2CatalogApprovals{}
			} else {
				table[0].Enabled, table[0].Revoked = false, mode == "revoked"
			}
			if err := f.server.ReplaceMemoryWindowV2ApprovedCatalogs(table); err != nil {
				t.Fatal(err)
			}
			_, rejected := windowV2Dispatch(t, f, f.owner, windowV2ReadyText(f.owner, strings.Repeat("a", 32), strings.Repeat("c", 64)))
			if rejected.result != "qqt_memorywindow_v2_catalog_unapproved" || rejected.postResponse != nil {
				t.Fatal("inactive approval admitted qualified READY", mode, rejected.result)
			}
			windowV2Ready(t, f, memorywindowv2.ZeroDigest)
			_, health := windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, 1, "profile_unverified", "00000", strings.Repeat("0", 116)))
			if health.result != "qqt_memorywindow_v2_monitor_health" || f.owner.adventureSecurity.Load() == nil || f.owner.transportClosed.Load() {
				t.Fatal("catalog rejection altered login/transport or independent health", health.result)
			}
			if mode == "empty" && f.server.memoryWindowV2CatalogApproved(strings.Repeat("c", 64)) {
				t.Fatal("empty table fell back to legacy config")
			}
			if err := f.server.ReplaceMemoryWindowV2ApprovedCatalogs(s13CatalogTable()); err != nil {
				t.Fatal(err)
			}
			windowV2Ready(t, f, strings.Repeat("c", 64))
			_, changed := windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, 1, "ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:]))
			if changed.result != "qqt_memorywindow_v2_monitor_recorded" {
				t.Fatal("first changed sample was swallowed by prior health budget", changed.result)
			}
			assertMonitorAccountsUntouched(t, f)
		})
	}
}

// Only this fixture's existing net.Pipe is wrapped. The first real write waits
// at a channel so a real following queued READY/ACK predicate can be revoked.
// This is a deliberate sender scheduling seam, not a replacement sender.
type s13FirstWriteGate struct {
	net.Conn
	entered, release chan struct{}
	first, released sync.Once
}

func (gate *s13FirstWriteGate) unblock() { gate.released.Do(func() { close(gate.release) }) }

func (gate *s13FirstWriteGate) Write(data []byte) (int, error) {
	timedOut := false
	gate.first.Do(func() {
		close(gate.entered)
		select {
		case <-gate.release:
		case <-time.After(5 * time.Second):
			timedOut = true
		}
	})
	if timedOut {
		return 0, fmt.Errorf("own S13 first-write gate timeout")
	}
	return gate.Conn.Write(data)
}

func TestS13MemoryWindowV2RevocationRechecksActualQueuedReadyAndACK(t *testing.T) {
	for _, noticeKind := range []string{"READY", "ACK"} {
		t.Run(noticeKind, func(t *testing.T) {
			f, _ := s13CatalogFixture(t)
			gate := &s13FirstWriteGate{Conn: f.owner.connection, entered: make(chan struct{}), release: make(chan struct{})}
			t.Cleanup(gate.unblock)
			f.server.liveMu.Lock()
			delete(f.server.liveSessions, f.owner.connection)
			f.owner.connection = gate
			f.server.liveSessions[gate] = f.owner
			f.server.liveMu.Unlock()
			wire := recordMatchStartDelivery(t, f.server, f.owner) // Recorder remains the registered outer connection.
			_, result := windowV2Dispatch(t, f, f.owner, windowV2ReadyText(f.owner, strings.Repeat("a", 32), strings.Repeat("c", 64)))
			if result.result != "qqt_memorywindow_v2_ready" || result.postResponse == nil {
				t.Fatal("READY precondition", result.result)
			}
			if noticeKind == "ACK" {
				_, result = windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, 1, "ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:]))
				if result.result != "qqt_memorywindow_v2_monitor_recorded" || result.postResponse == nil {
					t.Fatal("committed ACK precondition", result.result)
				}
			}
			oldBinding := f.owner.memoryWindowV2
			oldEvent := oldBinding.LastEvent
			blocker, err := game.BuildLocalRoomChatNotification(f.owner.packetTemplate(), game.RoomChatNotification{
				SourcePlayerID: game.RoomChatSystemSourcePlayerID, DestinationPlayerID: f.owner.Profile.PlayerID, Content: "own S13 FIFO blocker",
			})
			if err != nil || !f.server.enqueueTCP(f.owner.connection, "s13-blocker", "local", "synthetic", blocker, "s13-blocker") {
				t.Fatal("nonempty real FIFO blocker prerequisite failed", err)
			}
			select {
			case <-gate.entered:
			case <-time.After(2 * time.Second):
				t.Fatal("own blocker never reached real socket Write")
			}
			// Invoke the real dispatch-created callback outside session.mu. The
			// prior response is deliberately omitted only in this queue seam;
			// the separate two-variant test uses full ordered delivery.
			result.postResponse()
			sender := f.server.tcpSenderFor(f.owner.connection, "s13-monitor", "local", "synthetic")
			if sender == nil {
				t.Fatal("real sender missing")
			}
			var queuedGuard func() bool
			guarded := 0
			sender.mu.Lock()
			for _, packet := range sender.queue {
				if packet.result == "qqt_memorywindow_v2_control" && packet.current != nil {
					queuedGuard, guarded = packet.current, guarded+1
				}
			}
			sender.mu.Unlock()
			if guarded != 1 || queuedGuard == nil {
				t.Fatal("READY/ACK was not actually queued behind own blocked write", guarded)
			}
			security := f.owner.adventureSecurity.Load()
			f.owner.mu.Lock()
			security.memoryMonitorMu.Lock()
			f.server.authMu.Lock()
			replaced := make(chan error, 1)
			go func() { replaced <- f.server.ReplaceMemoryWindowV2ApprovedCatalogs(nil) }()
			var replaceErr error
			completed := false
			select {
			case replaceErr = <-replaced:
				completed = true
			case <-time.After(time.Second):
			}
			f.server.authMu.Unlock()
			security.memoryMonitorMu.Unlock()
			f.owner.mu.Unlock()
			if !completed {
				select {
				case <-replaced:
				case <-time.After(time.Second):
					t.Fatal("approval replacement did not finish after releasing own locks")
				}
				t.Fatal("approval replacement waited for auth, session or grant mutex")
			}
			if replaceErr != nil || queuedGuard() {
				t.Fatal("queued notice retained withdrawn approval", replaceErr)
			}
			gate.unblock()
			if notices := s13PrivateNotices(t, matchStartDeliveredPackets(t, f.server, f.owner, wire)); len(notices) != 0 {
				t.Fatal("withdrawn queued private notice reached own wire", notices)
			}
			if err := f.server.ReplaceMemoryWindowV2ApprovedCatalogs(s13CatalogTable()); err != nil {
				t.Fatal(err)
			}
			if f.server.memoryWindowV2ApprovalCurrent(oldBinding.CatalogApproval, oldBinding.QualificationSHA256) {
				t.Fatal("re-added digest revived old binding")
			}
			_, stale := windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, oldBinding.LastSequence+1, "ok", "1ffff", memorywindowv2.BaselineHex))
			if stale.result != "qqt_memorywindow_v2_catalog_unapproved" || stale.postResponse != nil {
				t.Fatal("report accepted the previous approval epoch", stale.result)
			}
			request, ready := windowV2Dispatch(t, f, f.owner, windowV2ReadyText(f.owner, strings.Repeat("b", 32), strings.Repeat("c", 64)))
			if ready.result != "qqt_memorywindow_v2_ready" || f.owner.memoryWindowV2.Challenge == oldBinding.Challenge {
				t.Fatal("fresh approval failed to require a fresh binding", ready.result)
			}
			deliverReadyReentry(t, f, f.owner, request, ready)
			_ = matchStartDeliveredPackets(t, f.server, f.owner, wire)
			request, baseline := windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, 1, "ok", "1ffff", memorywindowv2.BaselineHex))
			if baseline.result != "qqt_memorywindow_v2_no_change" {
				t.Fatal("new READY did not restore independent baseline reporting", baseline.result)
			}
			deliverReadyReentry(t, f, f.owner, request, baseline)
			rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			want := 0
			if noticeKind == "ACK" {
				want = 1
			}
			if err != nil || len(rows) != want || (want == 1 && rows[0].ID != oldEvent) {
				t.Fatal("revocation erased committed proof or fabricated a replacement", rows, err)
			}
			assertMonitorAccountsUntouched(t, f)
		})
	}
}

func TestS13MemoryWindowV2ApprovalBeforeCommitActualStoreRollback(t *testing.T) {
	f, _ := s13CatalogFixture(t)
	windowV2Ready(t, f, strings.Repeat("c", 64))
	binding := f.owner.memoryWindowV2
	sample, err := memorywindowv2.ParseSample("ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:])
	if err != nil {
		t.Fatal(err)
	}
	denied := errors.New("own S13 catalog removed at actual BeforeCommit")
	calls := 0
	request := persistence.MemoryWindowV2ObservationRequest{
		UIN: binding.Scope.UIN, RoomID: binding.Scope.RoomID, GameID: binding.Scope.GameID, StageID: binding.Scope.StageID,
		ScopeSHA256: binding.ScopeSHA256, BindingSHA256: binding.BindingSHA256,
		ManifestSHA256: memorywindowv2.ManifestSHA256(), ProfileSHA256: memorywindowv2.ProfileSHA256(), QualificationSHA256: binding.QualificationSHA256,
		Sample: sample, BoundOnline: true,
		BeforeCommit: func() error {
			calls++
			if err := f.server.ReplaceMemoryWindowV2ApprovedCatalogs(nil); err != nil {
				return err
			}
			if !f.server.memoryWindowV2ApprovalCurrent(binding.CatalogApproval, binding.QualificationSHA256) {
				return denied
			}
			return nil
		},
	}
	// Controlled lower-layer seam: the actual store invokes the same production
	// approval predicate after INSERT and before Commit. This does not claim a
	// timed full-handler race or hold any auth mutex around database execution.
	receipt, err := f.server.playerStore.RecordMemoryWindowV2Observation(t.Context(), request)
	if !errors.Is(err, denied) || calls != 1 || receipt.EventID != "" || receipt.Status != "" || receipt.Created {
		t.Fatal("commit guard failure leaked a receipt", receipt, err, calls)
	}
	rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(rows) != 0 {
		t.Fatal("withdrawn approval transaction did not roll back", rows, err)
	}
	if err := f.server.ReplaceMemoryWindowV2ApprovedCatalogs(s13CatalogTable()); err != nil {
		t.Fatal(err)
	}
	windowV2Ready(t, f, strings.Repeat("c", 64))
	_, retry := windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, 1, "ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:]))
	if retry.result != "qqt_memorywindow_v2_monitor_recorded" || f.owner.memoryWindowV2.LastSequence != 1 {
		t.Fatal("fresh seq1 retry after failed transaction was marked RequireExisting or consumed", retry.result)
	}
	assertMonitorAccountsUntouched(t, f)
}

func TestS13MemoryWindowV2ApprovedTablePreservesA09ExistingProof(t *testing.T) {
	for _, mode := range []string{"changed-duplicate", "known-health-reuse"} {
		t.Run(mode, func(t *testing.T) {
			f, path := s13CatalogFixture(t)
			windowV2Ready(t, f, strings.Repeat("c", 64))
			status, mask, values := "ok", "1ffff", "00"+memorywindowv2.BaselineHex[2:]
			want := "qqt_memorywindow_v2_monitor_recorded"
			if mode == "known-health-reuse" {
				status, mask, values = "window_unreadable", "00000", strings.Repeat("0", 116)
				want = "qqt_memorywindow_v2_monitor_health"
			}
			pending := windowV2ReportText(f.owner, 1, status, mask, values)
			_, first := windowV2Dispatch(t, f, f.owner, pending)
			if first.result != want {
				t.Fatal("initial proof prerequisite", first.result)
			}
			id := f.owner.memoryWindowV2.LastEvent
			if mode == "known-health-reuse" {
				_, ready := windowV2Dispatch(t, f, f.owner, windowV2ReadyText(f.owner, strings.Repeat("b", 32), strings.Repeat("c", 64)))
				if ready.result != "qqt_memorywindow_v2_ready" {
					t.Fatal(ready.result)
				}
				_, reused := windowV2Dispatch(t, f, f.owner, windowV2ReportText(f.owner, 1, status, mask, values))
				if reused.result != want || f.owner.memoryWindowV2.LastEvent != id || f.owner.memoryWindowV2.LastHealthOrdinal != 1 {
					t.Fatal("canonical old FirstBinding or same-login health reuse rejected", reused.result)
				}
				_, ready = windowV2Dispatch(t, f, f.owner, windowV2ReadyText(f.owner, strings.Repeat("e", 32), strings.Repeat("c", 64)))
				if ready.result != "qqt_memorywindow_v2_ready" {
					t.Fatal(ready.result)
				}
				pending = windowV2ReportText(f.owner, 1, status, mask, values)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			deleted, err := db.Exec(`DELETE FROM enforcement_evidence WHERE event_id=?`, id)
			if err != nil {
				t.Fatal(err)
			}
			count, err := deleted.RowsAffected()
			if err != nil || count != 1 {
				t.Fatal("own deletion prerequisite", count, err)
			}
			sequence := f.owner.memoryWindowV2.LastSequence
			_, rejected := windowV2Dispatch(t, f, f.owner, pending)
			if rejected.result != "qqt_memorywindow_v2_persist_failed" || rejected.postResponse != nil || f.owner.memoryWindowV2.LastSequence != sequence {
				t.Fatal("approved table allowed A09 proof recreation or ACK", rejected.result)
			}
			rows, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
			if err != nil || len(rows) != 0 {
				t.Fatal("trusted duplicate/reuse recreated deleted original proof", rows, err)
			}
			assertMonitorAccountsUntouched(t, f)
		})
	}
}

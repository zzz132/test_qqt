package probe

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/clientintegrity15"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func integrity15MonitorFixture(t *testing.T) (matchStartDeliveryFixture, string) {
	t.Helper()
	f, path := integrity15IngressFixture(t) // Existing actual dispatch + net.Pipe, own SQLite only.
	f.server.config.EnableIntegrity15DirectBan = false
	f.server.config.EnableIntegrity15Monitor = true
	return f, path
}

func assertMonitorAccountsUntouched(t *testing.T, f matchStartDeliveryFixture) {
	t.Helper()
	for _, actor := range []*connectionSession{f.owner, f.peer} {
		profile, err := f.server.playerStore.Load(t.Context(), actor.UIN)
		if err != nil || profile.BanActive(time.Now()) || profile.GameInfo.Point != 100000 || profile.GameInfo.ExtPoint != 100000 || actor.moderationKicked.Load() {
			t.Fatal("monitor changed account, balances or transport moderation", actor.UIN, err)
		}
	}
}

func TestIntegrity15MonitorFlagsAreExplicitMutuallyExclusiveAndLegacyDefaultUnchanged(t *testing.T) {
	var old Config
	if err := json.Unmarshal([]byte(`{"enable_integrity15_direct_ban":true}`), &old); err != nil || old.EnableIntegrity15Monitor || !old.EnableIntegrity15DirectBan {
		t.Fatal("missing monitor field changed existing configuration", old, err)
	}
	for _, pair := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		t.Run(fmt.Sprint(pair), func(t *testing.T) {
			config := Config{EnableIntegrity15Monitor: pair[0], EnableIntegrity15DirectBan: pair[1]}
			if err := config.validateIntegrity15Mode(); (err != nil) != (pair[0] && pair[1]) {
				t.Fatal("incorrect mode conflict", pair, err)
			}
			if pair[0] && pair[1] {
				// New rejects before reading resources, configs or opening a DB.
				if server, err := New(config); err == nil || server != nil {
					t.Fatal("conflicting mode reached construction", err)
				}
			}
			f, _ := integrity15IngressFixture(t)
			f.server.config.EnableIntegrity15Monitor, f.server.config.EnableIntegrity15DirectBan = pair[0], pair[1]
			_, got := integrity15Dispatch(t, f, f.owner, integrity15ReadyCommand(f.owner, strings.Repeat("a", 32)))
			want := "qqt_integrity15_ready"
			if !pair[0] && !pair[1] {
				want = "qqt_integrity15_disabled"
			}
			if pair[0] && pair[1] {
				want = "qqt_integrity15_config_conflict"
			}
			if got.result != want {
				t.Fatal(pair, got.result, want)
			}
			integrity15NoBan(t, f)
		})
	}
}

func TestIntegrity15MonitorActualIngressCommitsAndSignsOnlyMonitorACK(t *testing.T) {
	f, path := integrity15MonitorFixture(t)
	wire := recordMatchStartDelivery(t, f.server, f.owner)
	peerWire := recordMatchStartDelivery(t, f.server, f.peer)
	f.peer.notePacket(ownerButtonPacket(t, f.peer, "/qqt integrity15 ready"))
	integrity15Ready(t, f, f.owner)
	values := integrity15OriginalBytes()
	values[0] ^= 1
	text := integrity15ReportCommand(f.owner, 1, 0x7fff, values)
	request, result := integrity15Dispatch(t, f, f.owner, text)
	if result.result != "qqt_integrity15_monitor_recorded" {
		t.Fatal("record-only ingress is still gated by direct-ban", result.result)
	}
	deliverReadyReentry(t, f, f.owner, request, result)
	_, duplicate := integrity15Dispatch(t, f, f.owner, text)
	if duplicate.result != "qqt_integrity15_duplicate" || f.owner.integrity15.LastSequence != 1 {
		t.Fatal("same pending retry did not use the committed receipt", duplicate.result)
	}
	events, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 1 || events[0].Action != "record_only" || events[0].UIN != f.owner.UIN {
		t.Fatal(events, err)
	}
	found := false
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, wire) {
		if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 {
			continue
		}
		n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
		if n > len(packet.Payload)-6 {
			t.Fatal("truncated private notification")
		}
		content := string(packet.Payload[6 : 6+n])
		fields := strings.Split(content, "|")
		if len(fields) != 8 || fields[0] != "QQT_I15" || fields[2] != "ACK" {
			continue
		}
		if fields[5] != "monitor_recorded" || fields[6] != events[0].ID || len(fields[6]) != 64 {
			t.Fatal("monitor ACK mislabels or loses its durable action", content)
		}
		want, err := game.Integrity15NoticeMAC(bytes.Repeat([]byte{0x51}, 32), f.owner.adventureSecurity.Load().identity, strings.Join(fields[:7], "|"))
		if err != nil || want != fields[7] {
			t.Fatal("actual ACK lacks the existing current-login signature", err)
		}
		found = true
	}
	if !found {
		t.Fatal("no actual signed monitor ACK in the net.Pipe delivery")
	}
	for _, packet := range matchStartDeliveredPackets(t, f.server, f.peer, peerWire) {
		if bytes.Contains(packet.Payload, []byte("QQT_I15|")) {
			t.Fatal("monitor evidence/control escaped to another player")
		}
	}
	assertMonitorAccountsUntouched(t, f)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var actions int
	if err = db.QueryRow(`SELECT count(*) FROM adventure_guard_actions`).Scan(&actions); err != nil || actions != 0 {
		t.Fatal("monitor touched legacy action/tombstone table", actions, err)
	}
}

func TestIntegrity15MonitorFailedPersistenceRetainsPendingAndBudget(t *testing.T) {
	f, path := integrity15MonitorFixture(t)
	integrity15Ready(t, f, f.owner)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER fail_monitor_ingress BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'synthetic'); END`); err != nil {
		t.Fatal(err)
	}
	values := integrity15OriginalBytes()
	values[0] ^= 1
	command := integrity15ReportCommand(f.owner, 1, 0x7fff, values)
	_, failed := integrity15Dispatch(t, f, f.owner, command)
	if failed.result != "qqt_integrity15_persistence_failed" || failed.postResponse != nil || f.owner.integrity15.LastSequence != 0 ||
		f.owner.integrity15.LastPayload != "" || !f.owner.integrity15MonitorLastWrite.IsZero() {
		t.Fatal("failed observation consumed pending sequence, ACK or write budget", failed.result)
	}
	integrity15NoBan(t, f)
	if _, err = db.Exec(`DROP TRIGGER fail_monitor_ingress`); err != nil {
		t.Fatal(err)
	}
	_, recovered := integrity15Dispatch(t, f, f.owner, command)
	if recovered.result != "qqt_integrity15_monitor_recorded" || f.owner.integrity15.LastSequence != 1 || f.owner.integrity15MonitorLastWrite.IsZero() {
		t.Fatal("same pending report cannot recover", recovered.result)
	}
	assertMonitorAccountsUntouched(t, f)
}

func TestIntegrity15MonitorWriteBudgetSurvivesREADYAndInvalidProducer(t *testing.T) {
	for _, reset := range []string{"new_producer", "invalid_then_new"} {
		t.Run(reset, func(t *testing.T) {
			f, _ := integrity15MonitorFixture(t)
			integrity15Ready(t, f, f.owner)
			values := integrity15OriginalBytes()
			values[0] ^= 1
			firstText := integrity15ReportCommand(f.owner, 1, 0x7fff, values)
			_, first := integrity15Dispatch(t, f, f.owner, firstText)
			if first.result != "qqt_integrity15_monitor_recorded" {
				t.Fatal(first.result)
			}
			_, duplicate := integrity15Dispatch(t, f, f.owner, firstText)
			if duplicate.result != "qqt_integrity15_duplicate" {
				t.Fatal("rate limit swallowed exact committed retry", duplicate.result)
			}
			last := f.owner.integrity15MonitorLastWrite
			if reset == "invalid_then_new" {
				bad := strings.Replace(integrity15ReadyCommand(f.owner, strings.Repeat("c", 32)), clientintegrity15.ManifestSHA256(), strings.Repeat("f", 64), 1)
				_, rejected := integrity15Dispatch(t, f, f.owner, bad)
				if rejected.result != "qqt_integrity15_unsupported_or_unbound" || f.owner.integrity15 != nil {
					t.Fatal(rejected.result)
				}
			}
			_, ready := integrity15Dispatch(t, f, f.owner, integrity15ReadyCommand(f.owner, strings.Repeat("b", 32)))
			if ready.result != "qqt_integrity15_ready" || !f.owner.integrity15MonitorLastWrite.Equal(last) {
				t.Fatal("READY reset owning-session budget", ready.result)
			}
			values[0] ^= 2
			pending := integrity15ReportCommand(f.owner, 1, 0x7fff, values)
			_, limited := integrity15Dispatch(t, f, f.owner, pending)
			if limited.result != "qqt_integrity15_monitor_rate_limited" || limited.postResponse != nil || f.owner.integrity15.LastSequence != 0 {
				t.Fatal("new producer bypassed write bound or consumed pending", limited.result)
			}
			// Deterministic injected owning-session time; no sleeps or live clocks waited on.
			f.owner.integrity15MonitorLastWrite = time.Now().Add(-3 * time.Second)
			_, recovered := integrity15Dispatch(t, f, f.owner, pending)
			if recovered.result != "qqt_integrity15_monitor_recorded" {
				t.Fatal("same report did not recover when budget became available", recovered.result)
			}
			assertMonitorAccountsUntouched(t, f)
		})
	}
}

func TestIntegrity15MonitorActualIngressRejectsForeignAndStaleScope(t *testing.T) {
	for _, kind := range []string{"wrong_nonce", "wrong_uin", "wrong_game", "wrong_stage", "wrong_room", "sequence_gap", "new_login", "auxiliary", "closed", "unregistered", "no_security", "left_room", "spectator"} {
		t.Run(kind, func(t *testing.T) {
			f, _ := integrity15MonitorFixture(t)
			integrity15Ready(t, f, f.owner)
			values := integrity15OriginalBytes()
			values[0] ^= 1
			fields := strings.Fields(integrity15ReportCommand(f.owner, 1, 0x7fff, values))
			switch kind {
			case "wrong_nonce": fields[3] = strings.Repeat("0", 32)
			case "wrong_uin": fields[4] = fmt.Sprint(f.peer.UIN)
			case "wrong_game": fields[5] = "77"
			case "wrong_stage": fields[6] = "77"
			case "wrong_room": f.owner.RoomID++
			case "sequence_gap": fields[7] = "2"
			case "new_login":
				if err := f.server.grantSecureAccountAuth(f.owner, f.owner.remoteAddress, f.owner.UIN, bytes.Repeat([]byte{0x61}, 32)); err != nil { t.Fatal(err) }
			case "auxiliary": f.owner.auxiliary = true
			case "closed": f.owner.transportClosed.Store(true)
			case "unregistered":
				f.server.liveMu.Lock();delete(f.server.liveSessions, f.owner.connection);f.server.liveMu.Unlock()
			case "no_security": f.owner.adventureSecurity.Store(nil)
			case "left_room":
				if _, err := f.server.worldState().LeaveRoom(f.owner.UIN, roomstate.LeaveVoluntary); err != nil { t.Fatal(err) }
			case "spectator": f.owner.spectatingRoomID.Store(77)
			}
			_, got := integrity15Dispatch(t, f, f.owner, strings.Join(fields, " "))
			if (got.result != "qqt_integrity15_rejected" && !(kind == "auxiliary" && got.result == "preset")) || got.postResponse != nil {
				t.Fatal("foreign/stale/observing source created monitor evidence", kind, got.result)
			}
			integrity15NoBan(t, f)
		})
	}
}

func TestIntegrity15MonitorUnsignedChatPoint8AndUnreadableAreNotChanges(t *testing.T) {
	for _, kind := range []string{"unsigned", "wrong_mac", "point8", "unreadable", "unchanged"} {
		t.Run(kind, func(t *testing.T) {
			f, _ := integrity15MonitorFixture(t)
			integrity15Ready(t, f, f.owner)
			values, mask := integrity15OriginalBytes(), uint16(0x7fff)
			if kind == "point8" { values[7] ^= 0xff }
			if kind == "unreadable" { values[0] ^= 1;mask &^= 1 }
			if kind == "unsigned" || kind == "wrong_mac" {
				values[0] ^= 1
				command := integrity15ReportCommand(f.owner, 1, mask, values)
				if kind == "wrong_mac" { command += " " + strings.Repeat("0", 64) }
				got := dispatchReadyReentry(t, f, f.owner, ownerButtonPacket(t, f.owner, command))
				if got.result != "qqt_integrity15_rejected" || got.postResponse != nil { t.Fatal(got.result) }
			} else {
				_, got := integrity15Dispatch(t, f, f.owner, integrity15ReportCommand(f.owner, 1, mask, values))
				if got.result != "qqt_integrity15_no_confirmed_change" || f.owner.integrity15.LastEvent != "" { t.Fatal(got.result) }
			}
			integrity15NoBan(t, f)
		})
	}
}

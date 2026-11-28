package probe

import (
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qqtang/internal/game/clientintegrity15"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
	"qqtang/internal/server/persistence"
)

func integrity15IngressFixture(t *testing.T) (matchStartDeliveryFixture, string) {
	t.Helper()
	f := newMatchStartDeliveryFixture(t)
	f.server.config.EnableIntegrity15DirectBan = true
	f.server.authenticationState = newAuthenticationState()
	f.server.adventureSecurity = make(map[accountAuthGrant]*adventureLoginSecurity)
	t.Cleanup(f.server.closeAdventureSecurity)
	path := filepath.Join(t.TempDir(), "synthetic-integrity-ingress.sqlite")
	var err error
	f.server.playerStore, err = persistence.OpenPlayerStore(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.server.playerStore.Close() })
	for i, actor := range []*connectionSession{f.owner, f.peer} {
		actor.connectionID = fmt.Sprintf("synthetic-integrity-%d", i)
		actor.Profile.Nickname = fmt.Sprintf("synthetic-%d", i)
		actor.Profile.GameInfo.Point, actor.Profile.GameInfo.ExtPoint = 100000, 100000
		if err = f.server.playerStore.Save(t.Context(), actor.UIN, actor.Profile); err != nil {
			t.Fatal(err)
		}
		key := bytes.Repeat([]byte{byte(0x51 + i)}, 32)
		if err = f.server.grantSecureAccountAuth(actor, actor.remoteAddress, actor.UIN, key); err != nil ||
			!f.server.bindAdventureSecurity(actor, actor.remoteAddress, actor.UIN, nil) {
			t.Fatal("actual synthetic password-grant binding failed", err)
		}
	}
	return f, path
}

func integrity15ReadyCommand(actor *connectionSession, producer string) string {
	text := fmt.Sprintf("/qqt integrity15 ready %s %s %d %d %d", clientintegrity15.ManifestSHA256(), producer,
		actor.UIN, actor.CurrentGameID, actor.CurrentStageGameID)
	for _, module := range clientintegrity15.Baseline().Modules {
		text += fmt.Sprintf(" %s %x %x", module.SHA256, module.Timestamp, module.ImageSize)
	}
	return text
}

func integrity15OriginalBytes() []byte {
	var values []byte
	for _, point := range clientintegrity15.Baseline().Points {
		value, _ := hex.DecodeString(point.Expected)
		values = append(values, value[0])
	}
	return values
}

func integrity15ReportCommand(actor *connectionSession, sequence uint32, mask uint16, values []byte) string {
	return fmt.Sprintf("/qqt integrity15 report %s %d %d %d %d %x %x", actor.integrity15.Challenge,
		actor.UIN, actor.CurrentGameID, actor.CurrentStageGameID, sequence, mask, values)
}

func integrity15Dispatch(t *testing.T, f matchStartDeliveryFixture, actor *connectionSession, text string) ([]byte, tcpDispatchOutcome) {
	t.Helper()
	var identity [16]byte
	if security := actor.adventureSecurity.Load(); security != nil {
		identity = security.identity
	} else {
		identity[0] = 1 // Malformed/absent-login cases must still fail closed.
	}
	keyByte := byte(0x51)
	if actor == f.peer {
		keyByte++
	}
	tag, err := game.Integrity15CommandMAC(bytes.Repeat([]byte{keyByte}, 32), identity, strings.TrimPrefix(text, "/qqt "))
	if err != nil {
		t.Fatal(err)
	}
	text += " " + tag
	request := ownerButtonPacket(t, actor, text)
	if actor.RoomID == 0 {
		body := make([]byte, game.SectionChatRequestSize)
		binary.BigEndian.PutUint32(body, actor.UIN)
		binary.BigEndian.PutUint16(body[8:], game.SectionChatBroadcastPlayerID)
		binary.BigEndian.PutUint16(body[14:], uint16(len(text)))
		copy(body[game.SectionChatHeaderSize:], text)
		request = testLocalRoutedPacketWithPayload(t, game.SectionChatCommand, 3, 0xffff, actor.Profile.SectionID, actor.UIN, body)
	}
	return request, dispatchReadyReentry(t, f, actor, request)
}

func integrity15Ready(t *testing.T, f matchStartDeliveryFixture, actor *connectionSession) {
	t.Helper()
	request, result := integrity15Dispatch(t, f, actor, integrity15ReadyCommand(actor, strings.Repeat("a", 32)))
	if result.result != "qqt_integrity15_ready" || actor.integrity15 == nil {
		t.Fatal("authenticated actual feature ingress did not bind", result.result)
	}
	deliverReadyReentry(t, f, actor, request, result)
}

func integrity15NoBan(t *testing.T, f matchStartDeliveryFixture) {
	t.Helper()
	events, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 0 {
		t.Fatal("non-proof notified GM", events, err)
	}
	for _, actor := range []*connectionSession{f.owner, f.peer} {
		profile, err := f.server.playerStore.Load(t.Context(), actor.UIN)
		if err != nil || profile.BanActive(time.Now()) || profile.GameInfo.ExtPoint != 100000 || profile.GameInfo.Point != 100000 {
			t.Fatal("non-proof changed an account", actor.UIN, profile, err)
		}
	}
}

func TestIntegrity15ActualIngressKnownChangeBansOnlyAuthenticatedAccount(t *testing.T) {
	f, _ := integrity15IngressFixture(t)
	ownerWire := recordMatchStartDelivery(t, f.server, f.owner)
	peerWire := recordMatchStartDelivery(t, f.server, f.peer)
	integrity15Ready(t, f, f.owner)
	f.peer.notePacket(ownerButtonPacket(t, f.peer, "/qqt integrity15 ready"))
	ownerPackets := matchStartDeliveredPackets(t, f.server, f.owner, ownerWire)
	peerPackets := matchStartDeliveredPackets(t, f.server, f.peer, peerWire)
	found := false
	for _, packet := range ownerPackets {
		if packet.Command == game.SectionChatNotifyCommand && bytes.Contains(packet.Payload, []byte("QQT_I15|")) {
			n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
			if len(packet.Payload) < 6+n+8 || binary.BigEndian.Uint32(packet.Payload[6+n:]) != 0 ||
				binary.BigEndian.Uint32(packet.Payload[6+n+4:]) != game.SectionChatSmallBugleIdentity {
				t.Fatal("control is not an original server-only raw envelope")
			}
			found = true
		}
	}
	for _, packet := range peerPackets {
		if bytes.Contains(packet.Payload, []byte("QQT_I15|")) || bytes.Contains(packet.Payload, []byte("/qqt integrity15")) {
			t.Fatal("private challenge/report leaked to another player")
		}
	}
	if !found {
		t.Fatal("no actual private READY wire notification was delivered")
	}
	values := integrity15OriginalBytes()
	values[0] ^= 1
	request, result := integrity15Dispatch(t, f, f.owner, integrity15ReportCommand(f.owner, 1, 0x7fff, values))
	if result.result != "qqt_integrity15_ban_recorded" {
		t.Fatal("confirmed exact-point report not atomically committed", result.result)
	}
	deliverReadyReentry(t, f, f.owner, request, result)
	target, err := f.server.playerStore.Load(t.Context(), f.owner.UIN)
	peer, peerErr := f.server.playerStore.Load(t.Context(), f.peer.UIN)
	events, eventErr := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || peerErr != nil || eventErr != nil || !target.BanPermanent() || peer.BanActive(time.Now()) ||
		target.GameInfo.ExtPoint != 100000 || target.GameInfo.Point != 100000 || len(events) != 1 || events[0].UIN != f.owner.UIN ||
		!f.owner.moderationKicked.Load() || f.peer.moderationKicked.Load() {
		t.Fatal("wrong action/account/evidence/session", target, peer, events, err, peerErr, eventErr)
	}
}

func TestIntegrity15ActualIngressBenignUnknownAndReadFailureNeverPunish(t *testing.T) {
	for _, kind := range []string{"unchanged", "unreadable", "unverified_writable", "disabled", "unknown_module", "unknown_manifest"} {
		t.Run(kind, func(t *testing.T) {
			f, _ := integrity15IngressFixture(t)
			if kind == "disabled" {
				f.server.config.EnableIntegrity15DirectBan = false
			}
			command := integrity15ReadyCommand(f.owner, strings.Repeat("a", 32))
			if kind == "unknown_module" {
				command = strings.Replace(command, clientintegrity15.Baseline().Modules[0].SHA256, strings.Repeat("b", 64), 1)
			}
			if kind == "unknown_manifest" {
				command = strings.Replace(command, clientintegrity15.ManifestSHA256(), strings.Repeat("b", 64), 1)
			}
			_, ready := integrity15Dispatch(t, f, f.owner, command)
			if kind == "disabled" || strings.HasPrefix(kind, "unknown_") {
				if f.owner.integrity15 != nil || ready.postResponse != nil {
					t.Fatal("unsupported/disabled producer was armed", ready.result)
				}
				integrity15NoBan(t, f)
				return
			}
			values, mask := integrity15OriginalBytes(), uint16(0x7fff)
			if kind == "unreadable" {
				values[0] ^= 1
				mask &^= 1
			}
			if kind == "unverified_writable" {
				values[7] ^= 1
			}
			text := integrity15ReportCommand(f.owner, 1, mask, values)
			request, result := integrity15Dispatch(t, f, f.owner, text)
			if result.result != "qqt_integrity15_no_confirmed_change" {
				t.Fatal(result.result)
			}
			deliverReadyReentry(t, f, f.owner, request, result)
			_, duplicate := integrity15Dispatch(t, f, f.owner, text)
			if duplicate.result != "qqt_integrity15_duplicate" || f.owner.integrity15.LastSequence != 1 {
				t.Fatal("identical retry was not acknowledged without a second action", duplicate.result)
			}
			integrity15NoBan(t, f)
		})
	}
}

func TestIntegrity15ActualIngressRejectsStaleOrForeignProducer(t *testing.T) {
	for _, kind := range []string{"wrong_nonce", "wrong_uin", "wrong_game", "wrong_stage", "sequence_gap", "bad_mask", "short_points",
		"new_producer", "new_login", "auxiliary", "closed", "unregistered", "no_security", "left_room", "conflicting_retry"} {
		t.Run(kind, func(t *testing.T) {
			f, _ := integrity15IngressFixture(t)
			integrity15Ready(t, f, f.owner)
			values := integrity15OriginalBytes()
			values[0] ^= 1
			command := integrity15ReportCommand(f.owner, 1, 0x7fff, values)
			fields := strings.Fields(command)
			switch kind {
			case "wrong_nonce":
				fields[3] = strings.Repeat("0", 32)
			case "wrong_uin":
				fields[4] = fmt.Sprint(f.peer.UIN)
			case "wrong_game":
				fields[5] = "77"
			case "wrong_stage":
				fields[6] = "77"
			case "sequence_gap":
				fields[7] = "2"
			case "bad_mask":
				fields[8] = "ffff"
			case "short_points":
				fields[9] = fields[9][2:]
			case "new_producer":
				_, ready := integrity15Dispatch(t, f, f.owner, integrity15ReadyCommand(f.owner, strings.Repeat("b", 32)))
				if ready.result != "qqt_integrity15_ready" {
					t.Fatal(ready.result)
				}
			case "new_login":
				if err := f.server.grantSecureAccountAuth(f.owner, f.owner.remoteAddress, f.owner.UIN, bytes.Repeat([]byte{0x61}, 32)); err != nil {
					t.Fatal(err)
				}
			case "auxiliary":
				f.owner.auxiliary = true
			case "closed":
				f.owner.transportClosed.Store(true)
			case "unregistered":
				f.server.liveMu.Lock()
				delete(f.server.liveSessions, f.owner.connection)
				f.server.liveMu.Unlock()
			case "no_security":
				f.owner.adventureSecurity.Store(nil)
			case "left_room":
				if _, err := f.server.worldState().LeaveRoom(f.owner.UIN, roomstate.LeaveVoluntary); err != nil {
					t.Fatal(err)
				}
			case "conflicting_retry":
				_, valid := integrity15Dispatch(t, f, f.owner, integrity15ReportCommand(f.owner, 1, 0x7fff, integrity15OriginalBytes()))
				if valid.result != "qqt_integrity15_no_confirmed_change" {
					t.Fatal(valid.result)
				}
			}
			_, result := integrity15Dispatch(t, f, f.owner, strings.Join(fields, " "))
			if (result.result != "qqt_integrity15_rejected" && !(kind == "auxiliary" && result.result == "preset")) || result.postResponse != nil {
				t.Fatal("stale/foreign report accepted", result.result)
			}
			integrity15NoBan(t, f)
		})
	}
}

func TestIntegrity15ActualIngressFailedReceiptRetriesSameSequence(t *testing.T) {
	f, path := integrity15IngressFixture(t)
	integrity15Ready(t, f, f.owner)
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(`CREATE TRIGGER fail_ingress_evidence BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'injected'); END`); err != nil {
		t.Fatal(err)
	}
	values := integrity15OriginalBytes()
	values[0] ^= 1
	text := integrity15ReportCommand(f.owner, 1, 0x7fff, values)
	_, failed := integrity15Dispatch(t, f, f.owner, text)
	if failed.result != "qqt_integrity15_persistence_failed" || failed.postResponse != nil || f.owner.integrity15.LastSequence != 0 {
		t.Fatal("failed account/evidence transaction consumed ACK sequence", failed.result)
	}
	integrity15NoBan(t, f)
	if _, err = db.Exec(`DROP TRIGGER fail_ingress_evidence`); err != nil {
		t.Fatal(err)
	}
	_, retry := integrity15Dispatch(t, f, f.owner, text)
	if retry.result != "qqt_integrity15_ban_recorded" || f.owner.integrity15.LastSequence != 1 {
		t.Fatal("same sequence did not recover after a rolled back evidence write", retry.result)
	}
	_, duplicate := integrity15Dispatch(t, f, f.owner, text)
	if duplicate.result != "qqt_integrity15_duplicate" {
		t.Fatal("committed evidence retry did not deduplicate", duplicate.result)
	}
	events, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || len(events) != 1 {
		t.Fatal("duplicate GM alert", events, err)
	}
}

func TestIntegrity15ActualIngressUnsignedOrModifiedChatCannotCauseBan(t *testing.T) {
	f, _ := integrity15IngressFixture(t)
	integrity15Ready(t, f, f.owner)
	values := integrity15OriginalBytes()
	values[0] ^= 1
	text := integrity15ReportCommand(f.owner, 1, 0x7fff, values)
	for _, suffix := range []string{"", " " + strings.Repeat("0", 64)} {
		request := ownerButtonPacket(t, f.owner, text+suffix)
		result := dispatchReadyReentry(t, f, f.owner, request)
		if result.result != "qqt_integrity15_rejected" || result.postResponse != nil {
			t.Fatal("unsigned/modified ordinary chat became modification evidence", result.result)
		}
	}
	integrity15NoBan(t, f)
}

func TestIntegrity15ActualLobbySectionIngressRemainsPrivateAndSelfBound(t *testing.T) {
	f, _ := integrity15IngressFixture(t)
	if _, err := f.server.leaveSessionRoom(f.owner, roomstate.LeaveVoluntary); err != nil {
		t.Fatal(err)
	}
	if f.owner.RoomID != 0 {
		t.Fatal("actual room departure did not enter the lobby")
	}
	integrity15Ready(t, f, f.owner)
	values := integrity15OriginalBytes()
	values[0] ^= 1
	_, result := integrity15Dispatch(t, f, f.owner, integrity15ReportCommand(f.owner, 1, 0x7fff, values))
	if result.result != "qqt_integrity15_ban_recorded" {
		t.Fatal("lobby path did not bind the actual authenticated presence", result.result)
	}
	profile, _ := f.server.playerStore.Load(t.Context(), f.owner.UIN)
	peer, _ := f.server.playerStore.Load(t.Context(), f.peer.UIN)
	events, err := f.server.playerStore.EnforcementEvidenceAfter(t.Context(), 0, 100)
	if err != nil || !profile.BanPermanent() || peer.BanActive(time.Now()) || len(events) != 1 || events[0].GameID != 0 || events[0].UIN != f.owner.UIN {
		t.Fatal("lobby report targeted another account or fabricated a game", profile, peer, events, err)
	}
}

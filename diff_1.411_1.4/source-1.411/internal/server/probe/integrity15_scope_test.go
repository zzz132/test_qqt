package probe

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	"time"

	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func TestMemoryScopeLeaseUsesAuthoritativePhaseAndNeverResetsProducer(t *testing.T) {
	for _, phase := range []string{"lobby", "room", "playing"} {
		t.Run(phase, func(t *testing.T) {
			f, _ := integrity15MonitorFixture(t)
			if phase == "lobby" {
				if _, err := f.server.leaveSessionRoom(f.owner, roomstate.LeaveVoluntary); err != nil { t.Fatal(err) }
			}
			if phase == "playing" {
				f.deliver(t, f.start(t, f.peer))
			}
			wire := recordMatchStartDelivery(t, f.server, f.owner)
			integrity15Ready(t, f, f.owner)
			_, unchanged := integrity15Dispatch(t, f, f.owner, integrity15ReportCommand(f.owner, 1, 0x7fff, integrity15OriginalBytes()))
			if unchanged.result != "qqt_integrity15_no_confirmed_change" { t.Fatal(unchanged.result) }
			binding, payload := f.owner.integrity15, f.owner.integrity15.LastPayload
			f.owner.integrity15MonitorLastWrite = time.Now()
			budget := f.owner.integrity15MonitorLastWrite
			nonce := strings.Repeat("a1", 16)
			text := fmt.Sprintf("/qqt integrity15 scope %d %s", f.owner.UIN, nonce)
			request, result := integrity15Dispatch(t, f, f.owner, text)
			if result.result != "qqt_integrity15_scope" { t.Fatal(result.result) }
			deliverReadyReentry(t, f, f.owner, request, result)
			if f.owner.integrity15 != binding || binding.LastSequence != 1 || binding.LastPayload != payload ||
				!f.owner.integrity15MonitorLastWrite.Equal(budget) {
				t.Fatal("scope query reset a producer/counter or write budget")
			}
			scope, valid := f.server.currentIntegrity15Scope(f.owner)
			if !valid { t.Fatal("synthetic current authority disappeared") }
			wantPrefix := fmt.Sprintf("QQT_I15|%d|SCOPE|%s|%d|%d|%d|1500|%s|1", f.owner.UIN, nonce, scope.RoomID, scope.GameID, scope.StageID, phase)
			found := false
			for _, packet := range matchStartDeliveredPackets(t, f.server, f.owner, wire) {
				if packet.Command != game.SectionChatNotifyCommand || len(packet.Payload) < 6 { continue }
				n := int(binary.BigEndian.Uint16(packet.Payload[4:6]))
				if n > len(packet.Payload)-6 { t.Fatal("truncated scope control") }
				content := string(packet.Payload[6:6+n])
				if !strings.HasPrefix(content, wantPrefix+"|") { continue }
				mac, err := game.Integrity15NoticeMAC(bytes.Repeat([]byte{0x51}, 32), scope.Security.identity, wantPrefix)
				if err != nil || content != wantPrefix+"|"+mac { t.Fatal("scope uses wrong key/domain or fields", err) }
				found = true
			}
			if !found { t.Fatal("missing authoritative signed scope on actual net.Pipe") }
			integrity15NoBan(t, f)
		})
	}
}

func TestMemoryScopeLeaseRejectsUnauthenticatedStaleAndSpectatingRequests(t *testing.T) {
	for _, kind := range []string{"wrong_uin", "short_nonce", "nonhex_nonce", "spectator", "left_world", "old_login", "closed", "unsigned", "bad_mac"} {
		t.Run(kind, func(t *testing.T) {
			f, _ := integrity15MonitorFixture(t)
			text := fmt.Sprintf("/qqt integrity15 scope %d %s", f.owner.UIN, strings.Repeat("a1", 16))
			switch kind {
			case "wrong_uin": text = fmt.Sprintf("/qqt integrity15 scope %d %s", f.peer.UIN, strings.Repeat("a1", 16))
			case "short_nonce": text = fmt.Sprintf("/qqt integrity15 scope %d aa", f.owner.UIN)
			case "nonhex_nonce": text = fmt.Sprintf("/qqt integrity15 scope %d %s", f.owner.UIN, strings.Repeat("g", 32))
			case "spectator": f.owner.spectatingRoomID.Store(77)
			case "left_world":
				if _, err := f.server.worldState().LeaveRoom(f.owner.UIN, roomstate.LeaveVoluntary); err != nil { t.Fatal(err) }
			case "old_login":
				if err := f.server.grantSecureAccountAuth(f.owner, f.owner.remoteAddress, f.owner.UIN, bytes.Repeat([]byte{0x61}, 32)); err != nil { t.Fatal(err) }
			case "closed": f.owner.transportClosed.Store(true)
			}
			var result tcpDispatchOutcome
			if kind == "unsigned" || kind == "bad_mac" {
				if kind == "bad_mac" { text += " " + strings.Repeat("0", 64) }
				result = dispatchReadyReentry(t, f, f.owner, ownerButtonPacket(t, f.owner, text))
			} else {
				_, result = integrity15Dispatch(t, f, f.owner, text)
			}
			if result.result != "qqt_integrity15_rejected" || result.postResponse != nil || f.owner.integrity15 != nil {
				t.Fatal("invalid scope was converted to lobby/online or armed READY", kind, result.result)
			}
			integrity15NoBan(t, f)
		})
	}
}

func TestMemoryScopeCapabilitiesAllConfiguredModesWithoutDatabase(t *testing.T) {
 for _, bits := range []uint8{0,1,2,4,5,6} {
  t.Run(fmt.Sprint(bits),func(t *testing.T) {
   f,_:=integrity15MonitorFixture(t)
   f.server.config.EnableIntegrity15Monitor=bits&1!=0
   f.server.config.EnableIntegrity15DirectBan=bits&2!=0
   f.server.config.EnableMemoryWindowMonitor=bits&4!=0
   savedStore:=f.server.playerStore;defer func(){f.server.playerStore=savedStore}()
   f.server.playerStore=nil // A scope signature has no database dependency.
   wire:=recordMatchStartDelivery(t,f.server,f.owner)
   nonce:=strings.Repeat("a1",16)
   req,r:=integrity15Dispatch(t,f,f.owner,fmt.Sprintf("/qqt integrity15 scope %d %s",f.owner.UIN,nonce))
   if r.result!="qqt_integrity15_scope" {t.Fatal(bits,r.result)}
   deliverReadyReentry(t,f,f.owner,req,r)
   want:=fmt.Sprintf("|1500|room|%d|",bits);found:=false
   for _,p:=range matchStartDeliveredPackets(t,f.server,f.owner,wire) {
    if p.Command!=game.SectionChatNotifyCommand||len(p.Payload)<6 {continue}
    n:=int(binary.BigEndian.Uint16(p.Payload[4:6]));if n>len(p.Payload)-6 {t.Fatal("short control")}
    if strings.Contains(string(p.Payload[6:6+n]),want) {found=true}
   }
   if !found||f.owner.integrity15!=nil {t.Fatal("capability signature missing or mutated binding",bits)}
  })
 }
}

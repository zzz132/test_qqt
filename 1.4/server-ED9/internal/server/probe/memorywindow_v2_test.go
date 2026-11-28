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
	"qqtang/internal/game/memorywindowv2"
	"qqtang/internal/protocol/game"
)

func windowV2Fixture(t *testing.T)(matchStartDeliveryFixture,string){
	t.Helper();f,path:=integrity15MonitorFixture(t);f.server.config.EnableIntegrity15Monitor=false;f.server.config.EnableIntegrity15DirectBan=false;f.server.config.EnableMemoryWindowMonitor=false
	f.server.config.EnableMemoryWindowV2Monitor=true;f.server.config.MemoryWindowV2ApprovedCatalogSHA256=strings.Repeat("c",64);return f,path
}
func windowV2ReadyText(actor *connectionSession,producer,catalog string)string{return fmt.Sprintf("/qqt memorywindow v2 ready %s %s %s %s %d %d %d",memorywindowv2.ManifestSHA256(),memorywindowv2.ProfileSHA256(),catalog,producer,actor.UIN,actor.CurrentGameID,actor.CurrentStageGameID)}
func windowV2ReportText(actor *connectionSession,seq uint32,status,mask,values string)string{return fmt.Sprintf("/qqt memorywindow v2 report %s %d %d %d %d %s %s %s",actor.memoryWindowV2.Challenge,actor.UIN,actor.CurrentGameID,actor.CurrentStageGameID,seq,status,mask,values)}
func windowV2Dispatch(t *testing.T,f matchStartDeliveryFixture,actor *connectionSession,text string)([]byte,tcpDispatchOutcome){
	t.Helper();identity:=actor.adventureSecurity.Load().identity;key:=byte(0x51);if actor==f.peer{key++};tag,e:=game.MemoryWindowV2CommandMAC(bytes.Repeat([]byte{key},32),identity,strings.TrimPrefix(text,"/qqt "));if e!=nil{t.Fatal(e)}
	text+=" "+tag;request:=ownerButtonPacket(t,actor,text);return request,dispatchReadyReentry(t,f,actor,request)
}
func windowV2Ready(t *testing.T,f matchStartDeliveryFixture,catalog string){
	t.Helper();_,r:=windowV2Dispatch(t,f,f.owner,windowV2ReadyText(f.owner,strings.Repeat("a",32),catalog));if r.result!="qqt_memorywindow_v2_ready"||f.owner.memoryWindowV2==nil{t.Fatal(r.result)}
}

// matchStartDeliveredPackets constructs its FIFO barrier from packetTemplate.
// A peer that has sent no request has no template; recording its net.Pipe alone
// does not create one. Seed only this fixture's ordinary room-chat envelope,
// without dispatching a command or producing any peer notification.
func windowV2PreparePeerDeliveryTemplate(t *testing.T, f matchStartDeliveryFixture) {
	t.Helper()
	const content = "synthetic peer delivery template"
	f.peer.notePacket(ownerButtonPacket(t, f.peer, content))
	template := f.peer.packetTemplate()
	if len(template) == 0 {
		t.Fatal("peer FIFO barrier requires a nonempty packet template")
	}
	packet, err := game.InspectLocalPacket(template)
	if err != nil {
		t.Fatal("invalid peer delivery template", err)
	}
	if packet.Command != game.RoomChatCommand || packet.Route != 3 || packet.Marker != 0xffff ||
		packet.SectionID != f.peer.RoomID || packet.EnvelopeUIN != f.peer.UIN {
		t.Fatalf("peer delivery template has wrong command or route: %+v", packet)
	}
	if len(packet.Payload) != game.RoomChatRequestSize {
		t.Fatalf("peer delivery template body length %d, want %d", len(packet.Payload), game.RoomChatRequestSize)
	}
	if binary.BigEndian.Uint32(packet.Payload[:4]) != f.peer.UIN ||
		binary.BigEndian.Uint16(packet.Payload[8:10]) != 0xffff ||
		int(binary.BigEndian.Uint16(packet.Payload[10:12])) != len(content) ||
		string(packet.Payload[game.RoomChatHeaderSize:game.RoomChatHeaderSize+len(content)]) != content {
		t.Fatal("peer delivery template is not the fixture's canonical room-chat request")
	}
}

func TestS05WindowV2PeerBarrierTemplatePrecondition(t *testing.T) {
	f, _ := windowV2Fixture(t)
	if len(f.peer.packetTemplate()) != 0 {
		t.Fatal("fresh fixture unexpectedly already has a peer packet template")
	}
	notice := game.RoomChatNotification{
		SourcePlayerID: game.RoomChatSystemSourcePlayerID,
		DestinationPlayerID: f.peer.Profile.PlayerID,
		Content: "delivery barrier",
	}
	if packet, err := game.BuildLocalRoomChatNotification(f.peer.packetTemplate(), notice);
		err == nil || len(packet) != 0 || !strings.Contains(err.Error(), "local game packet length 0 is too short") {
		t.Fatal("missing template did not reproduce the original barrier-constructor failure", len(packet), err)
	}
	windowV2PreparePeerDeliveryTemplate(t, f)
	barrier, err := game.BuildLocalRoomChatNotification(f.peer.packetTemplate(), notice)
	if err != nil {
		t.Fatal("valid peer request did not satisfy the unchanged FIFO barrier constructor", err)
	}
	packet, err := game.InspectLocalPacket(barrier)
	if err != nil || packet.Route != 3 || packet.Marker != 0xffff ||
		packet.SectionID != f.peer.RoomID || packet.EnvelopeUIN != f.peer.UIN {
		t.Fatal("constructed peer barrier lost the request route", packet, err)
	}
}

func TestMemoryWindowV2IndependentDefaultFlagsAndQualification(t *testing.T){
	var defaults Config;if e:=json.Unmarshal([]byte(`{"enable_integrity15_direct_ban":true,"enable_memorywindow_monitor":true}`),&defaults);e!=nil||defaults.EnableMemoryWindowV2Monitor||defaults.MemoryWindowV2ApprovedCatalogSHA256!=""{t.Fatal(defaults,e)}
	f,_:=windowV2Fixture(t);f.server.config.EnableMemoryWindowV2Monitor=false
	_,r:=windowV2Dispatch(t,f,f.owner,windowV2ReadyText(f.owner,strings.Repeat("a",32),memorywindowv2.ZeroDigest));if r.result!="qqt_memorywindow_v2_disabled"||f.owner.memoryWindowV2!=nil{t.Fatal(r.result)}
	f.server.config.EnableMemoryWindowV2Monitor=true;windowV2Ready(t,f,memorywindowv2.ZeroDigest)
	_,r=windowV2Dispatch(t,f,f.owner,windowV2ReportText(f.owner,1,"ok","1ffff","00"+memorywindowv2.BaselineHex[2:]));if r.postResponse!=nil||f.owner.memoryWindowV2.LastSequence!=0{t.Fatal("unknown qualification became change evidence",r.result)}
	_,r=windowV2Dispatch(t,f,f.owner,windowV2ReportText(f.owner,1,"profile_unverified","00000",strings.Repeat("0",116)));if r.result!="qqt_memorywindow_v2_monitor_health"{t.Fatal(r.result)}
	windowV2Ready(t,f,strings.Repeat("c",64))
	_,r=windowV2Dispatch(t,f,f.owner,windowV2ReportText(f.owner,1,"ok","1ffff","00"+memorywindowv2.BaselineHex[2:]));if r.result!="qqt_memorywindow_v2_monitor_recorded"{t.Fatal("first real change was swallowed by health budget",r.result)}
	assertMonitorAccountsUntouched(t,f)
}
func TestMemoryWindowV2UsesSameLoginHealthBudgetAsV1(t *testing.T){
	f,_:=windowV2Fixture(t);f.server.config.EnableMemoryWindowMonitor=true
	windowReady(t,f,f.owner,strings.Repeat("a",32));_,first:=windowDispatch(t,f,f.owner,windowReportText(f.owner,1,"module_unknown","0",strings.Repeat("0",32)));if first.result!="qqt_memorywindow_monitor_health"{t.Fatal(first.result)}
	windowV2Ready(t,f,memorywindowv2.ZeroDigest);pending:=windowV2ReportText(f.owner,1,"module_unknown","00000",strings.Repeat("0",116))
	_,r:=windowV2Dispatch(t,f,f.owner,pending);if r.result!="qqt_memorywindow_v2_health_rate_limited"||r.postResponse!=nil||f.owner.memoryWindowV2.LastSequence!=0{t.Fatal("new protocol reset trusted login budget",r.result)}
	security:=f.owner.adventureSecurity.Load();security.memoryMonitorMu.Lock();security.memoryMonitor.healthLastWrite=time.Now().Add(-31*time.Second);security.memoryMonitorMu.Unlock()
	_,r=windowV2Dispatch(t,f,f.owner,pending);if r.result!="qqt_memorywindow_v2_monitor_health"{t.Fatal(r.result)}
	rows,e:=f.server.playerStore.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=2{t.Fatal(rows,e)};assertMonitorAccountsUntouched(t,f)
}
func TestMemoryWindowV2FailedCommitRetryAndCorruptDuplicateNoACK(t *testing.T){
	f,path:=windowV2Fixture(t);windowV2Ready(t,f,strings.Repeat("c",64));db,e:=sql.Open("sqlite",path);if e!=nil{t.Fatal(e)};defer db.Close()
	if _,e=db.Exec(`CREATE TRIGGER fail_v2 BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'synthetic-v2'); END`);e!=nil{t.Fatal(e)}
	pending:=windowV2ReportText(f.owner,1,"ok","1ffff","00"+memorywindowv2.BaselineHex[2:]);_,r:=windowV2Dispatch(t,f,f.owner,pending)
	if r.result!="qqt_memorywindow_v2_persist_failed"||r.postResponse!=nil||f.owner.memoryWindowV2.LastSequence!=0{t.Fatal(r.result)}
	if _,e=db.Exec(`DROP TRIGGER fail_v2`);e!=nil{t.Fatal(e)};_,r=windowV2Dispatch(t,f,f.owner,pending);if r.result!="qqt_memorywindow_v2_monitor_recorded"{t.Fatal(r.result)}
	id:=f.owner.memoryWindowV2.LastEvent;_,r=windowV2Dispatch(t,f,f.owner,pending);if r.result!="qqt_memorywindow_v2_duplicate"{t.Fatal(r.result)}
	if _,e=db.Exec(`UPDATE enforcement_evidence SET evidence_json='{}' WHERE event_id=?`,id);e!=nil{t.Fatal(e)}
	_,r=windowV2Dispatch(t,f,f.owner,pending);if r.result!="qqt_memorywindow_v2_persist_failed"||r.postResponse!=nil||f.owner.memoryWindowV2.LastSequence!=1{t.Fatal("cached sequence bypassed persisted proof",r.result)}
	assertMonitorAccountsUntouched(t,f)
}
func TestMemoryWindowV2ActualPipeSignedACKAndPrivateRoute(t *testing.T){
	f,_:=windowV2Fixture(t);wire:=recordMatchStartDelivery(t,f.server,f.owner);peerWire:=recordMatchStartDelivery(t,f.server,f.peer)
	windowV2PreparePeerDeliveryTemplate(t, f)
	req,ready:=windowV2Dispatch(t,f,f.owner,windowV2ReadyText(f.owner,strings.Repeat("a",32),strings.Repeat("c",64)));if ready.result!="qqt_memorywindow_v2_ready"{t.Fatal(ready.result)};deliverReadyReentry(t,f,f.owner,req,ready)
	req,r:=windowV2Dispatch(t,f,f.owner,windowV2ReportText(f.owner,1,"ok","1ffff","00"+memorywindowv2.BaselineHex[2:]));if r.result!="qqt_memorywindow_v2_monitor_recorded"{t.Fatal(r.result)};deliverReadyReentry(t,f,f.owner,req,r)
	found:=false
	for _,packet:=range matchStartDeliveredPackets(t,f.server,f.owner,wire){if packet.Command!=game.SectionChatNotifyCommand||len(packet.Payload)<6{continue};n:=int(binary.BigEndian.Uint16(packet.Payload[4:6]));if n>len(packet.Payload)-6{t.Fatal("short v2 notice")};text:=string(packet.Payload[6:6+n]);fields:=strings.Split(text,"|");if len(fields)!=8||fields[0]!="QQT_MW2"||fields[2]!="ACK"{continue};tag,e:=game.MemoryWindowV2NoticeMAC(bytes.Repeat([]byte{0x51},32),f.owner.adventureSecurity.Load().identity,strings.Join(fields[:7],"|"));if e!=nil||tag!=fields[7]||fields[5]!="monitor_recorded"{t.Fatal(text,e)};found=true}
	if !found{t.Fatal("no actual self-owned pipe v2 ACK")}
	for _,packet:=range matchStartDeliveredPackets(t,f.server,f.peer,peerWire){if bytes.Contains(packet.Payload,[]byte("QQT_MW2|"))||bytes.Contains(packet.Payload,[]byte("memorywindow v2")){t.Fatal("private evidence leaked to peer")}}
	assertMonitorAccountsUntouched(t,f)
}

package probe

import(
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
	"testing"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

// Force the native bootstrap's section-control route even while the owning
// session is in a room or match; never route by the not-yet-known lease room.
func memoryScopeSectionPacket(t *testing.T,actor *connectionSession,nonce string)[]byte{
	t.Helper();text:=fmt.Sprintf("/qqt integrity15 scope %d %s",actor.UIN,nonce)
	tag,e:=game.Integrity15CommandMAC(bytes.Repeat([]byte{0x51},32),actor.adventureSecurity.Load().identity,strings.TrimPrefix(text,"/qqt "));if e!=nil{t.Fatal(e)}
	text+=" "+tag;body:=make([]byte,game.SectionChatRequestSize)
	binary.BigEndian.PutUint32(body,actor.UIN)
	binary.BigEndian.PutUint32(body[4:],game.SectionChatPublicUIN)
	binary.BigEndian.PutUint16(body[8:],game.SectionChatBroadcastPlayerID)
	binary.BigEndian.PutUint16(body[14:],uint16(len(text)));copy(body[game.SectionChatHeaderSize:],text)
	return testLocalRoutedPacketWithPayload(t,game.SectionChatCommand,3,0xffff,actor.Profile.SectionID,actor.UIN,body)
}

func TestMemoryScopeSectionBootstrapWorksForLobbyRoomAndPlaying(t *testing.T){
	for _,phase:=range []string{"lobby","room","playing"}{for _,caps:=range []uint8{0,4}{t.Run(fmt.Sprintf("%s_caps%d",phase,caps),func(t *testing.T){
		f,_:=integrity15MonitorFixture(t)
		if phase=="lobby"{if _,e:=f.server.leaveSessionRoom(f.owner,roomstate.LeaveVoluntary);e!=nil{t.Fatal(e)}}
		if phase=="playing"{f.deliver(t,f.start(t,f.peer))}
		f.server.config.EnableIntegrity15Monitor=false;f.server.config.EnableIntegrity15DirectBan=false;f.server.config.EnableMemoryWindowMonitor=caps&4!=0
		presence,e:=f.server.worldState().LobbyPresence(f.owner.UIN,f.owner.Profile.SectionID)
		if e!=nil||presence.Nickname==""||presence.RoomID!=f.owner.RoomID{t.Fatal("normal lifecycle lost section online identity",presence,e)}
		wire:=recordMatchStartDelivery(t,f.server,f.owner);nonce:=strings.Repeat("6d",16)
		request:=memoryScopeSectionPacket(t,f.owner,nonce);result:=dispatchReadyReentry(t,f,f.owner,request)
		if result.result!="qqt_integrity15_scope"{t.Fatal("unknown-lease section route cannot bootstrap current scope",phase,result.result)}
		deliverReadyReentry(t,f,f.owner,request,result)
		scope,ok:=f.server.currentIntegrity15Scope(f.owner);if !ok{t.Fatal("authoritative scope disappeared")}
		want:=fmt.Sprintf("QQT_I15|%d|SCOPE|%s|%d|%d|%d|1500|%s|%d",f.owner.UIN,nonce,scope.RoomID,scope.GameID,scope.StageID,phase,caps)
		found:=false
		for _,packet:=range matchStartDeliveredPackets(t,f.server,f.owner,wire){
			if packet.Command!=game.SectionChatNotifyCommand||len(packet.Payload)<6{continue};n:=int(binary.BigEndian.Uint16(packet.Payload[4:6]));if n>len(packet.Payload)-6{t.Fatal("short control")}
			content:=string(packet.Payload[6:6+n]);if !strings.HasPrefix(content,want+"|"){continue}
			mac,e:=game.Integrity15NoticeMAC(bytes.Repeat([]byte{0x51},32),scope.Security.identity,want);if e!=nil||content!=want+"|"+mac||len(strings.Split(content,"|"))!=11{t.Fatal("wrong scope/caps/identity signature",content,e)};found=true
		}
		if !found||f.owner.integrity15!=nil||f.owner.memoryWindow!=nil{t.Fatal("scope response missing or silently armed report binding")}
		integrity15NoBan(t,f)
	})}}
}

func TestMemoryScopeSectionMissingPresenceNeverManufacturesLobbyLease(t *testing.T){
	f,_:=integrity15MonitorFixture(t)
	// Synthetic inconsistency: current room membership remains but section
	// presence vanished. Keep the existing section gate, do not bypass it.
	f.server.worldState().LeaveLobby(f.owner.UIN,f.owner.Profile.SectionID)
	request:=memoryScopeSectionPacket(t,f.owner,strings.Repeat("6d",16));result:=dispatchReadyReentry(t,f,f.owner,request)
	if result.result=="qqt_integrity15_scope"||f.owner.integrity15!=nil{t.Fatal("missing section identity forged an online/lobby lease",result.result)}
	integrity15NoBan(t,f)
}

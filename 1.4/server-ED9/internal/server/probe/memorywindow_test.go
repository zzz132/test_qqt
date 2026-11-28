package probe

import(
	"bytes"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
	"qqtang/internal/game/memorywindow"
	roomstate "qqtang/internal/game/room"
	"qqtang/internal/protocol/game"
)

func windowFixture(t *testing.T)(matchStartDeliveryFixture,string){t.Helper();f,p:=integrity15MonitorFixture(t);f.server.config.EnableMemoryWindowMonitor=true;return f,p}
func windowReadyText(actor *connectionSession,producer string)string{
	return fmt.Sprintf("/qqt memorywindow v1 ready %s %s %s %d %d %d %s %x %x",memorywindow.ManifestSHA256(),memorywindow.ProfileSHA256(),producer,actor.UIN,actor.CurrentGameID,actor.CurrentStageGameID,memorywindow.ClientSHA256,memorywindow.ClientTimestamp,memorywindow.ClientImageSize)
}
func windowReportText(actor *connectionSession,seq uint32,status,mask,values string)string{
	return fmt.Sprintf("/qqt memorywindow v1 report %s %d %d %d %d %s %s %s",actor.memoryWindow.Challenge,actor.UIN,actor.CurrentGameID,actor.CurrentStageGameID,seq,status,mask,values)
}
func windowDispatch(t *testing.T,f matchStartDeliveryFixture,actor *connectionSession,text string)([]byte,tcpDispatchOutcome){
	t.Helper();var identity [16]byte;if s:=actor.adventureSecurity.Load();s!=nil{identity=s.identity}else{identity[0]=1}
	key:=byte(0x51);if actor==f.peer{key++};tag,e:=game.MemoryWindowCommandMAC(bytes.Repeat([]byte{key},32),identity,strings.TrimPrefix(text,"/qqt "));if e!=nil{t.Fatal(e)}
	text+=" "+tag;request:=ownerButtonPacket(t,actor,text)
	if actor.RoomID==0{
		body:=make([]byte,game.SectionChatRequestSize);binary.BigEndian.PutUint32(body,actor.UIN);binary.BigEndian.PutUint16(body[8:],game.SectionChatBroadcastPlayerID);binary.BigEndian.PutUint16(body[14:],uint16(len(text)));copy(body[game.SectionChatHeaderSize:],text)
		request=testLocalRoutedPacketWithPayload(t,game.SectionChatCommand,3,0xffff,actor.Profile.SectionID,actor.UIN,body)
	}
	return request,dispatchReadyReentry(t,f,actor,request)
}
func windowReady(t *testing.T,f matchStartDeliveryFixture,actor *connectionSession,producer string){
	t.Helper();req,r:=windowDispatch(t,f,actor,windowReadyText(actor,producer));if r.result!="qqt_memorywindow_ready"||actor.memoryWindow==nil{t.Fatal(r.result)};deliverReadyReentry(t,f,actor,req,r)
}

func TestMemoryWindowExplicitIndependentFlagsAndCounter(t *testing.T){
	var defaults Config;if e:=json.Unmarshal([]byte(`{"enable_integrity15_direct_ban":true}`),&defaults);e!=nil||defaults.EnableMemoryWindowMonitor||defaults.EnableIntegrity15Monitor{t.Fatal(defaults,e)}
	for _,mode:=range []string{"window_only","with_monitor","with_legacy_direct","disabled"}{t.Run(mode,func(t *testing.T){
		f,_:=windowFixture(t);f.server.config.EnableIntegrity15Monitor=mode=="with_monitor";f.server.config.EnableIntegrity15DirectBan=mode=="with_legacy_direct";f.server.config.EnableMemoryWindowMonitor=mode!="disabled"
		_,r:=windowDispatch(t,f,f.owner,windowReadyText(f.owner,strings.Repeat("a",32)))
		if mode=="disabled"{if r.result!="qqt_memorywindow_disabled"||f.owner.memoryWindow!=nil{t.Fatal(r.result)};return}
		if r.result!="qqt_memorywindow_ready"{t.Fatal(r.result)}
		if mode=="with_monitor"{integrity15Ready(t,f,f.owner);_,r=integrity15Dispatch(t,f,f.owner,integrity15ReportCommand(f.owner,1,0x7fff,integrity15OriginalBytes()));if r.result!="qqt_integrity15_no_confirmed_change"{t.Fatal(r.result)}}
		changed:="00"+memorywindow.BaselineHex[2:]
		_,r=windowDispatch(t,f,f.owner,windowReportText(f.owner,1,"ok","f",changed));if r.result!="qqt_memorywindow_monitor_recorded"||f.owner.memoryWindow.LastSequence!=1{t.Fatal(r.result)}
		if mode=="with_monitor"&&f.owner.integrity15.LastSequence!=1{t.Fatal("window consumed old I15 counter")}
		assertMonitorAccountsUntouched(t,f)
	})}
}

func TestMemoryWindowActualPipeSignedACKIdempotencyAndNoPeerLeak(t *testing.T){
	f,_:=windowFixture(t);wire:=recordMatchStartDelivery(t,f.server,f.owner);peerWire:=recordMatchStartDelivery(t,f.server,f.peer);f.peer.notePacket(ownerButtonPacket(t,f.peer,"/qqt memorywindow v1 ready"))
	windowReady(t,f,f.owner,strings.Repeat("a",32));text:=windowReportText(f.owner,1,"ok","f","00"+memorywindow.BaselineHex[2:])
	req,r:=windowDispatch(t,f,f.owner,text);if r.result!="qqt_memorywindow_monitor_recorded"{t.Fatal(r.result)};deliverReadyReentry(t,f,f.owner,req,r)
	_,dup:=windowDispatch(t,f,f.owner,text);if dup.result!="qqt_memorywindow_duplicate"||dup.postResponse==nil{t.Fatal("lost ACK cannot retry",dup.result)}
	rows,e:=f.server.playerStore.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=1||rows[0].Action!="record_only"{t.Fatal(rows,e)}
	found:=false
	for _,packet:=range matchStartDeliveredPackets(t,f.server,f.owner,wire){
		if packet.Command!=game.SectionChatNotifyCommand||len(packet.Payload)<6{continue};n:=int(binary.BigEndian.Uint16(packet.Payload[4:6]));if n>len(packet.Payload)-6{t.Fatal("short notification")}
		content:=string(packet.Payload[6:6+n]);fields:=strings.Split(content,"|");if len(fields)!=8||fields[0]!="QQT_MW1"||fields[2]!="ACK"{continue}
		if fields[5]!="monitor_recorded"||fields[6]!=rows[0].ID{t.Fatal(content)}
		mac,e:=game.MemoryWindowNoticeMAC(bytes.Repeat([]byte{0x51},32),f.owner.adventureSecurity.Load().identity,strings.Join(fields[:7],"|"));if e!=nil||mac!=fields[7]{t.Fatal("wrong ACK domain/key",e)};found=true
	}
	if !found{t.Fatal("no actual pipe ACK")}
	for _,p:=range matchStartDeliveredPackets(t,f.server,f.peer,peerWire){if bytes.Contains(p.Payload,[]byte("QQT_MW1|"))||bytes.Contains(p.Payload,[]byte("/qqt memorywindow")){t.Fatal("private evidence/control leaked")}}
	assertMonitorAccountsUntouched(t,f)
}

func TestMemoryWindowHealthFirstChangeBudgetRecoveryAndREADYDoesNotReset(t *testing.T){
	f,_:=windowFixture(t);windowReady(t,f,f.owner,strings.Repeat("a",32));zero:=strings.Repeat("0",32)
	_,r:=windowDispatch(t,f,f.owner,windowReportText(f.owner,1,"module_unknown","0",zero));if r.result!="qqt_memorywindow_monitor_health"{t.Fatal(r.result)}
	id:=f.owner.memoryWindow.LastEvent;budget:=f.owner.memoryWindowHealthLastWrite
	if len(id)!=64||f.owner.memoryWindowHealthOrdinal!=1{t.Fatal("health was ACKed without committed identity")}
	windowReady(t,f,f.owner,strings.Repeat("b",32))
	_,r=windowDispatch(t,f,f.owner,windowReportText(f.owner,1,"module_unknown","0",zero));if r.result!="qqt_memorywindow_monitor_health"||f.owner.memoryWindow.LastEvent!=id||!f.owner.memoryWindowHealthLastWrite.Equal(budget){t.Fatal("same state/READY produced spam or reset budget",r.result)}
	pending:=windowReportText(f.owner,2,"profile_unverified","0",zero);_,r=windowDispatch(t,f,f.owner,pending)
	if r.result!="qqt_memorywindow_health_rate_limited"||r.postResponse!=nil||f.owner.memoryWindow.LastSequence!=1{t.Fatal("health change bypassed budget/consumed pending",r.result)}
	f.owner.adventureSecurity.Load().memoryMonitor.healthLastWrite=time.Now().Add(-31*time.Second)
	_,r=windowDispatch(t,f,f.owner,pending);if r.result!="qqt_memorywindow_monitor_health"||f.owner.memoryWindow.LastEvent==id||f.owner.memoryWindowHealthOrdinal!=2{t.Fatal("same pending did not recover",r.result)}
	_,r=windowDispatch(t,f,f.owner,windowReportText(f.owner,3,"ok","f",memorywindow.BaselineHex));if r.result!="qqt_memorywindow_no_change"||f.owner.memoryWindow.LastEvent!=""||f.owner.memoryWindowHealth!=nil{t.Fatal("healthy baseline did not recover without DB spam",r.result)}
	_,r=windowDispatch(t,f,f.owner,windowReportText(f.owner,4,"profile_unverified","0",zero));if r.result!="qqt_memorywindow_health_rate_limited"||f.owner.memoryWindowHealthOrdinal!=2{t.Fatal("recovery reset 30s budget",r.result)}
	f.owner.adventureSecurity.Load().memoryMonitor.healthLastWrite=time.Now().Add(-31*time.Second)
	_,r=windowDispatch(t,f,f.owner,windowReportText(f.owner,4,"profile_unverified","0",zero));if r.result!="qqt_memorywindow_monitor_health"||f.owner.memoryWindowHealthOrdinal!=3{t.Fatal(r.result)}
	rows,e:=f.server.playerStore.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=3{t.Fatal("unexpected health feed cardinality",rows,e)}
	assertMonitorAccountsUntouched(t,f)
}

func TestMemoryWindowFailedCommitNeverACKsConsumesOrChangesBudget(t *testing.T){
	for _,health:=range []bool{false,true}{t.Run(fmt.Sprint(health),func(t *testing.T){
		f,path:=windowFixture(t);windowReady(t,f,f.owner,strings.Repeat("a",32));db,e:=sql.Open("sqlite",path);if e!=nil{t.Fatal(e)};defer db.Close()
		if _,e=db.Exec(`CREATE TRIGGER fail_window_ingress BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'synthetic'); END`);e!=nil{t.Fatal(e)}
		text:=windowReportText(f.owner,1,"ok","f","00"+memorywindow.BaselineHex[2:]);want:="qqt_memorywindow_monitor_recorded"
		if health{text=windowReportText(f.owner,1,"window_unreadable","0",strings.Repeat("0",32));want="qqt_memorywindow_monitor_health"}
		_,r:=windowDispatch(t,f,f.owner,text);if r.result!="qqt_memorywindow_persist_failed"||r.postResponse!=nil||f.owner.memoryWindow.LastSequence!=0||f.owner.memoryWindowHealthOrdinal!=0||!f.owner.memoryWindowHealthLastWrite.IsZero()||!f.owner.memoryWindowChangeLastWrite.IsZero(){t.Fatal("failed transaction leaked receipt/state",r.result)}
		integrity15NoBan(t,f)
		if _,e=db.Exec(`DROP TRIGGER fail_window_ingress`);e!=nil{t.Fatal(e)}
		_,r=windowDispatch(t,f,f.owner,text);if r.result!=want||f.owner.memoryWindow.LastSequence!=1{t.Fatal("same pending did not recover",r.result)}
		assertMonitorAccountsUntouched(t,f)
	})}
}

func TestMemoryWindowMalformedStaleForeignAndUnsignedNeverPersist(t *testing.T){
	for _,kind:=range []string{"unsigned","bad_mac","old_domain","ordinary_chat","foreign_socket","wrong_uin","old_stage","old_challenge","gap","max_wrap","duplicate_different","old_login","detached","spectator","left_world","new_game","closed","wrong_profile","bad_mask","nonzero_unknown"}{t.Run(kind,func(t *testing.T){
		f,_:=windowFixture(t);windowReady(t,f,f.owner,strings.Repeat("a",32));actor:=f.owner;text:=windowReportText(actor,1,"ok","f","00"+memorywindow.BaselineHex[2:])
		switch kind{
		case "foreign_socket":actor=f.peer
		case "wrong_uin":parts:=strings.Fields(text);parts[5]=fmt.Sprint(f.peer.UIN);text=strings.Join(parts," ")
		case "old_stage":parts:=strings.Fields(text);parts[7]="999";text=strings.Join(parts," ")
		case "old_challenge":text=strings.Replace(text,f.owner.memoryWindow.Challenge,strings.Repeat("f",32),1)
		case "gap":text=windowReportText(actor,2,"ok","f",memorywindow.BaselineHex)
		case "max_wrap":f.owner.memoryWindow.LastSequence=^uint32(0)
		case "duplicate_different":f.owner.memoryWindow.LastSequence=1;f.owner.memoryWindow.LastPayload="different"
		case "old_login":if e:=f.server.grantSecureAccountAuth(actor,actor.remoteAddress,actor.UIN,bytes.Repeat([]byte{0x61},32));e!=nil{t.Fatal(e)}
		case "detached":f.server.detachAdventureSecurity(actor)
		case "spectator":actor.spectatingRoomID.Store(77)
		case "left_world":if _,e:=f.server.worldState().LeaveRoom(actor.UIN,roomstate.LeaveVoluntary);e!=nil{t.Fatal(e)}
		case "new_game":f.deliver(t,f.start(t,f.peer))
		case "closed":actor.transportClosed.Store(true)
		case "wrong_profile":text=strings.Replace(windowReadyText(actor,strings.Repeat("b",32)),memorywindow.ProfileSHA256(),strings.Repeat("f",64),1)
		case "bad_mask":text=windowReportText(actor,1,"ok","e",memorywindow.BaselineHex)
		case "nonzero_unknown":text=windowReportText(actor,1,"module_unknown","0",memorywindow.BaselineHex)
		}
		var r tcpDispatchOutcome
		if kind=="unsigned"||kind=="bad_mac"||kind=="old_domain"||kind=="ordinary_chat"{
			if kind=="bad_mac"{text+=" "+strings.Repeat("0",64)}
			if kind=="old_domain"{tag,e:=game.Integrity15CommandMAC(bytes.Repeat([]byte{0x51},32),actor.adventureSecurity.Load().identity,strings.TrimPrefix(text,"/qqt "));if e!=nil{t.Fatal(e)};text+=" "+tag}
			if kind=="ordinary_chat"{text=strings.TrimPrefix(text,"/qqt ")}
			r=dispatchReadyReentry(t,f,actor,ownerButtonPacket(t,actor,text))
		}else{_,r=windowDispatch(t,f,actor,text)}
		if strings.HasPrefix(r.result,"qqt_memorywindow_monitor_"){t.Fatal("invalid input accepted",kind,r.result)}
		integrity15NoBan(t,f)
	})}
}

func TestMemoryWindowPartialReadIsHealthAndChangeBudgetSurvivesREADY(t *testing.T){
	f,_:=windowFixture(t);windowReady(t,f,f.owner,strings.Repeat("a",32))
	_,r:=windowDispatch(t,f,f.owner,windowReportText(f.owner,1,"window_unreadable","1","00"+memorywindow.BaselineHex[2:12]+strings.Repeat("0",20)))
	if r.result!="qqt_memorywindow_monitor_health"{t.Fatal("partial changed subset promoted/rejected",r.result)}
	_,r=windowDispatch(t,f,f.owner,windowReportText(f.owner,2,"ok","f","00"+memorywindow.BaselineHex[2:]));if r.result!="qqt_memorywindow_monitor_recorded"{t.Fatal(r.result)}
	last:=f.owner.memoryWindowChangeLastWrite;windowReady(t,f,f.owner,strings.Repeat("b",32))
	pending:=windowReportText(f.owner,1,"ok","f","01"+memorywindow.BaselineHex[2:]);_,r=windowDispatch(t,f,f.owner,pending)
	if r.result!="qqt_memorywindow_change_rate_limited"||r.postResponse!=nil||f.owner.memoryWindow.LastSequence!=0||!f.owner.memoryWindowChangeLastWrite.Equal(last){t.Fatal("READY reset write budget",r.result)}
	f.owner.adventureSecurity.Load().memoryMonitor.changeLastWrite["memorywindow/v1"]=time.Now().Add(-4*time.Second);_,r=windowDispatch(t,f,f.owner,pending);if r.result!="qqt_memorywindow_monitor_recorded"{t.Fatal(r.result)}
	assertMonitorAccountsUntouched(t,f)
}

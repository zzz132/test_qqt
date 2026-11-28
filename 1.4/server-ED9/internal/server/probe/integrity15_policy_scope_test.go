package probe

import("encoding/json";"strings";"testing";"time";"qqtang/internal/server/persistence")

func TestIntegrity15MonitorPendingCannotUpgradeAcrossPolicyChange(t *testing.T){
	for _,kind:=range []string{"uncommitted","committed_retry","committed_next","through_disabled"}{t.Run(kind,func(t *testing.T){
		f,_:=integrity15MonitorFixture(t);integrity15Ready(t,f,f.owner);values:=integrity15OriginalBytes();values[0]^=1
		pending:=integrity15ReportCommand(f.owner,1,0x7fff,values);eventsBefore:=0
		if strings.HasPrefix(kind,"committed"){
			_,first:=integrity15Dispatch(t,f,f.owner,pending);if first.result!="qqt_integrity15_monitor_recorded"{t.Fatal(first.result)};eventsBefore=1
			if kind=="committed_next"{values[1]^=1;pending=integrity15ReportCommand(f.owner,2,0x7fff,values)}
		}
		oldChallenge:=f.owner.integrity15.Challenge
		f.server.config.EnableIntegrity15Monitor=false
		if kind=="through_disabled"{_,disabled:=integrity15Dispatch(t,f,f.owner,pending);if disabled.result!="qqt_integrity15_disabled"{t.Fatal(disabled.result)}}
		f.server.config.EnableIntegrity15DirectBan=true
		_,result:=integrity15Dispatch(t,f,f.owner,pending)
		if result.result!="qqt_integrity15_policy_changed"||result.postResponse!=nil||f.owner.integrity15!=nil{t.Fatal("old monitor pending was promoted/re-ACKed",kind,result.result)}
		assertMonitorAccountsUntouched(t,f)
		rows,e:=f.server.playerStore.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=eventsBefore{t.Fatal(rows,e)};for _,row:=range rows{if row.Action!="record_only"{t.Fatal("monitor pending produced punishment",row)}}
		// A new READY is mandatory. The old pending remains invalid afterwards.
		_,ready:=integrity15Dispatch(t,f,f.owner,integrity15ReadyCommand(f.owner,strings.Repeat("a",32)))
		if ready.result!="qqt_integrity15_ready"||f.owner.integrity15.MonitorPolicy||f.owner.integrity15.Challenge==oldChallenge{t.Fatal("policy change did not rotate challenge",ready.result)}
		_,again:=integrity15Dispatch(t,f,f.owner,pending);if again.result!="qqt_integrity15_rejected"||again.postResponse!=nil{t.Fatal("old challenge survived re-READY",again.result)}
		assertMonitorAccountsUntouched(t,f)
	})}
}

func TestIntegrity15MonitorREADYRotatesPolicyWithoutChangingLegacyIdentity(t *testing.T){
	for _,monitorFirst:=range []bool{false,true}{t.Run(map[bool]string{false:"direct_to_monitor",true:"monitor_to_direct"}[monitorFirst],func(t *testing.T){
		f,_:=integrity15MonitorFixture(t);f.server.config.EnableIntegrity15Monitor=monitorFirst;f.server.config.EnableIntegrity15DirectBan=!monitorFirst
		integrity15Ready(t,f,f.owner);old:=f.owner.integrity15;values:=integrity15OriginalBytes();values[0]^=1;oldPending:=integrity15ReportCommand(f.owner,1,0x7fff,values)
		f.server.config.EnableIntegrity15Monitor=!monitorFirst;f.server.config.EnableIntegrity15DirectBan=monitorFirst
		_,ready:=integrity15Dispatch(t,f,f.owner,integrity15ReadyCommand(f.owner,strings.Repeat("a",32)));binding:=f.owner.integrity15
		if ready.result!="qqt_integrity15_ready"||binding==old||binding.Challenge==old.Challenge||binding.MonitorPolicy==old.MonitorPolicy||binding.BindingSHA256!=old.BindingSHA256{t.Fatal("policy READY failed to isolate old challenge or changed legacy identity",ready.result)}
		if binding.MonitorPolicy&&len(binding.MonitorScopeSHA256)!=64||!binding.MonitorPolicy&&binding.MonitorScopeSHA256!=""{t.Fatal("monitor scope leaked into direct identity")}
		_,rejected:=integrity15Dispatch(t,f,f.owner,oldPending);if rejected.result!="qqt_integrity15_rejected"{t.Fatal(rejected.result)}
		_,fresh:=integrity15Dispatch(t,f,f.owner,integrity15ReportCommand(f.owner,1,0x7fff,values))
		if binding.MonitorPolicy{if fresh.result!="qqt_integrity15_monitor_recorded"{t.Fatal(fresh.result)};assertMonitorAccountsUntouched(t,f)}else{
			if fresh.result!="qqt_integrity15_ban_recorded"{t.Fatal("explicit fresh legacy direct report changed behavior",fresh.result)}
			owner,e:=f.server.playerStore.Load(t.Context(),f.owner.UIN);peer,e2:=f.server.playerStore.Load(t.Context(),f.peer.UIN);if e!=nil||e2!=nil||!owner.BanPermanent()||peer.BanActive(time.Now()){t.Fatal("legacy target/transaction changed",e,e2)}
		}
	})}
}

func TestIntegrity15MonitorProducerRestartDoesNotCreateDuplicateGMRows(t *testing.T){
	f,_:=integrity15MonitorFixture(t);integrity15Ready(t,f,f.owner);values:=integrity15OriginalBytes();values[0]^=1
	_,r:=integrity15Dispatch(t,f,f.owner,integrity15ReportCommand(f.owner,1,0x7fff,values));if r.result!="qqt_integrity15_monitor_recorded"{t.Fatal(r.result)}
	firstID,firstBinding,scope:=f.owner.integrity15.LastEvent,f.owner.integrity15.BindingSHA256,f.owner.integrity15.MonitorScopeSHA256
	for _,producer:=range []string{strings.Repeat("b",32),strings.Repeat("c",32)}{
		f.owner.integrity15MonitorLastWrite=time.Now().Add(-4*time.Second)
		_,ready:=integrity15Dispatch(t,f,f.owner,integrity15ReadyCommand(f.owner,producer));if ready.result!="qqt_integrity15_ready"||f.owner.integrity15.MonitorScopeSHA256!=scope||f.owner.integrity15.BindingSHA256==firstBinding{t.Fatal("scope includes producer or first binding never changed",ready.result)}
		_,r=integrity15Dispatch(t,f,f.owner,integrity15ReportCommand(f.owner,1,0x7fff,values));if r.result!="qqt_integrity15_monitor_recorded"||f.owner.integrity15.LastEvent!=firstID{t.Fatal("same scope/bytes repeated the GM event",r.result)}
	}
	rows,e:=f.server.playerStore.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=1{t.Fatal(rows,e)}
	var proof persistence.Integrity15ObservationAudit;if e=json.Unmarshal(rows[0].Evidence,&proof);e!=nil||proof.BindingSHA256!=firstBinding||proof.ScopeSHA256!=scope{t.Fatal("first evidence/binding overwritten",proof,e)}
	values[0]^=2;_,r=integrity15Dispatch(t,f,f.owner,integrity15ReportCommand(f.owner,2,0x7fff,values));if r.result!="qqt_integrity15_monitor_recorded"||f.owner.integrity15.LastEvent==firstID{t.Fatal("different observed byte lost",r.result)}
	rows,e=f.server.playerStore.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=2{t.Fatal(rows,e)}
	assertMonitorAccountsUntouched(t,f)
}

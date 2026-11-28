package probe

import("strings";"testing";"time")

// This file intentionally uses only pre-C05 APIs/fields. Copy it alone into a
// C01-C04 isolated tree for the original red control, then rerun unchanged on
// C05. Both executions remain NOT_RUN in the MCP worker.
func TestIntegrity15MonitorRegressionPendingPolicyUpgrade(t *testing.T){
	f,_:=integrity15MonitorFixture(t);integrity15Ready(t,f,f.owner)
	values:=integrity15OriginalBytes();values[0]^=1;pending:=integrity15ReportCommand(f.owner,1,0x7fff,values)
	f.server.config.EnableIntegrity15Monitor=false;f.server.config.EnableIntegrity15DirectBan=true
	_,r:=integrity15Dispatch(t,f,f.owner,pending)
	profile,e:=f.server.playerStore.Load(t.Context(),f.owner.UIN)
	if e!=nil||profile.BanActive(time.Now())||r.result!="qqt_integrity15_policy_changed"||r.postResponse!=nil{t.Fatal("pre-policy monitor pending was promoted into punishment",r.result,e)}
}

func TestIntegrity15MonitorRegressionProducerDuplicate(t *testing.T){
	f,_:=integrity15MonitorFixture(t);integrity15Ready(t,f,f.owner);values:=integrity15OriginalBytes();values[0]^=1
	_,first:=integrity15Dispatch(t,f,f.owner,integrity15ReportCommand(f.owner,1,0x7fff,values));if first.result!="qqt_integrity15_monitor_recorded"{t.Fatal(first.result)}
	id:=f.owner.integrity15.LastEvent;f.owner.integrity15MonitorLastWrite=time.Now().Add(-4*time.Second)
	_,ready:=integrity15Dispatch(t,f,f.owner,integrity15ReadyCommand(f.owner,strings.Repeat("b",32)));if ready.result!="qqt_integrity15_ready"{t.Fatal(ready.result)}
	_,repeat:=integrity15Dispatch(t,f,f.owner,integrity15ReportCommand(f.owner,1,0x7fff,values));if repeat.result!="qqt_integrity15_monitor_recorded"{t.Fatal(repeat.result)}
	rows,e:=f.server.playerStore.EnforcementEvidenceAfter(t.Context(),0,100)
	if e!=nil||len(rows)!=1||f.owner.integrity15.LastEvent!=id{t.Fatal("producer restart duplicated identical monitoring evidence",len(rows),e)}
}

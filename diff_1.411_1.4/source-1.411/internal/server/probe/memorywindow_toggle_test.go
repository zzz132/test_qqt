package probe

import("strings";"testing";"qqtang/internal/game/memorywindow")

func TestMemoryWindowDisabledBetweenREADYAndReportDoesNotConsumePending(t *testing.T){
	f,_:=windowFixture(t);windowReady(t,f,f.owner,strings.Repeat("a",32))
	pending:=windowReportText(f.owner,1,"ok","f","00"+memorywindow.BaselineHex[2:])
	f.server.config.EnableMemoryWindowMonitor=false
	_,r:=windowDispatch(t,f,f.owner,pending)
	if r.result!="qqt_memorywindow_disabled"||r.postResponse!=nil||f.owner.memoryWindow.LastSequence!=0{t.Fatal("disabled monitor consumed or acknowledged report",r.result)}
	integrity15NoBan(t,f)
	f.server.config.EnableMemoryWindowMonitor=true
	_,r=windowDispatch(t,f,f.owner,pending);if r.result!="qqt_memorywindow_monitor_recorded"||f.owner.memoryWindow.LastSequence!=1{t.Fatal("same pending cannot resume after explicit enable",r.result)}
	assertMonitorAccountsUntouched(t,f)
}

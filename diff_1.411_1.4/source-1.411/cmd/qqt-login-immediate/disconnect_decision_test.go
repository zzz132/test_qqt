//go:build windows
package main
import("testing";"time";"qqtang/internal/disconnectconfirm")
func TestDisconnectAutomaticWindowRequiresCurrentConfirmedClosed(t *testing.T){
 now:=time.Now();challenge:=[16]byte{1};d:=disconnectDecision{};d.refresh(challenge,1)
 shown:=0;render:=func(state byte){if d.accept(state,now){shown++}}
 render(disconnectconfirm.Unknown);render(disconnectconfirm.Unknown)
 if shown!=0{t.Fatal("unknown opened window")}
 if d.due(now.Add(time.Second),false){t.Fatal("unknown was not backed off")}
 if !d.due(now,true){t.Fatal("manual retry unavailable")}
 render(disconnectconfirm.Alive)
 if shown!=0||d.due(now.Add(time.Hour),false){t.Fatal("alive opened/repolled resolved notification")}
 d.refresh(challenge,2);render(disconnectconfirm.Closed)
 if shown!=1{t.Fatal("confirmed closed did not open exactly once")}
 render(disconnectconfirm.Closed);d.refresh(challenge,3);render(disconnectconfirm.Closed)
 if shown!=1{t.Fatal("duplicate closed reopened window")}
 old:=disconnectMailbox{UIN:10001,Challenge:challenge,Pending:3,Arm:"old signed arm"}
 current:=old;current.Challenge=[16]byte{2}
 if sameDisconnectScope(old,current){t.Fatal("old query survived new entry")}
 current=old;current.Arm="new signed arm";if sameDisconnectScope(old,current){t.Fatal("old query survived arm replacement")}
 current=old;current.Pending++;if sameDisconnectScope(old,current){t.Fatal("old query survived pending replacement")}
 current=old;current.UIN=0;if sameDisconnectScope(old,current){t.Fatal("old query survived explicit logout")}
 if shown!=1{t.Fatal("stale replies opened window")}
 d.refresh([16]byte{2},1);render(disconnectconfirm.Closed)
 if shown!=2{t.Fatal("new confirmed generation could not show")}
}

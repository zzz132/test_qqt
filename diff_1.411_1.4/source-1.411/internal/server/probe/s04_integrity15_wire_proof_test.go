package probe

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestS04I15IdenticalWireRetryRequiresExistingCanonicalReceipt(t *testing.T) {
	for _,direct:=range []bool{false,true}{for _,damage:=range []string{"rva","missing"}{t.Run(fmt.Sprintf("direct_%v_%s",direct,damage),func(t *testing.T){
		f,path:=windowFixture(t)
		if direct { f.server.config.EnableIntegrity15Monitor=false;f.server.config.EnableIntegrity15DirectBan=true }
		o:=dS03Observe(t,f);ready:=o.ready(t,dS03I15,strings.Repeat("a",32))
		values:=integrity15OriginalBytes();values[0]^=1;text:=dS03I15Report(ready,1,values)
		var firstID string
		if direct {
			// Deliberately hold the first postResponse: the real transaction has
			// committed, but its moderation callback has not run. This exercises
			// an in-flight direct retry on a live owned net.Pipe, not a production
			// account or a manufactured new password grant.
			_,pending:=integrity15Dispatch(t,f,f.owner,text)
			if pending.result!="qqt_integrity15_ban_recorded"||pending.postResponse==nil{t.Fatal(pending.result)}
			rows,err:=f.server.playerStore.EnforcementEvidenceAfter(t.Context(),0,100);if err!=nil||len(rows)!=1{t.Fatal(rows,err)};firstID=rows[0].ID
			if err=f.server.playerStore.OverrideAdventureGuardBan(t.Context(),f.owner.UIN,0,"");err!=nil{t.Fatal(err)}
			if id:=dS03RequireACK(t,o.send(t,dS03I15,text),ready,1,"ban_recorded");id!=firstID{t.Fatal("valid direct tombstone retry changed ID")}
			if f.owner.moderationKicked.Load(){t.Fatal("read-only duplicate ran direct moderation callback")}
		}else{
			firstID=dS03RequireACK(t,o.send(t,dS03I15,text),ready,1,"monitor_recorded")
			if id:=dS03RequireACK(t,o.send(t,dS03I15,text),ready,1,"monitor_recorded");id!=firstID{t.Fatal("valid monitor retry changed ID")}
		}
		before,err:=f.server.playerStore.Load(t.Context(),f.owner.UIN);if err!=nil{t.Fatal(err)}
		db,err:=sql.Open("sqlite",path);if err!=nil{t.Fatal(err)};defer db.Close()
		if damage=="missing"{
			if _,err=db.Exec(`DELETE FROM enforcement_evidence WHERE event_id=?`,firstID);err!=nil{t.Fatal(err)}
		}else{
			var raw string;if err=db.QueryRow(`SELECT evidence_json FROM enforcement_evidence WHERE event_id=?`,firstID).Scan(&raw);err!=nil{t.Fatal(err)}
			var proof map[string]any;if err=json.Unmarshal([]byte(raw),&proof);err!=nil{t.Fatal(err)}
			point:=proof["points"].([]any)[0].(map[string]any);point["rva"]=point["rva"].(float64)+1
			corrupt,err:=json.Marshal(proof);if err!=nil{t.Fatal(err)}
			if _,err=db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`,string(corrupt),firstID);err!=nil{t.Fatal(err)}
		}
		retry:=o.send(t,dS03I15,text);dS03RequireNoACK(t,retry)
		if retry.result!="qqt_integrity15_persistence_failed"{t.Fatal("did not reach durable proof rejection",retry.result)}
		rows,err:=f.server.playerStore.EnforcementEvidenceAfter(t.Context(),0,100);if err!=nil{t.Fatal(err)}
		want:=1;if damage=="missing"{want=0};if len(rows)!=want{t.Fatal("duplicate recreated or added evidence",len(rows))}
		after,err:=f.server.playerStore.Load(t.Context(),f.owner.UIN);if err!=nil||!reflect.DeepEqual(before,after){t.Fatal("failed duplicate changed current account",err)}
	})}}
}

func TestS04I15MonitorFailedCommitDoesNotConsumeSequenceOrWriteClock(t *testing.T) {
	f,path:=windowFixture(t);o:=dS03Observe(t,f);ready:=o.ready(t,dS03I15,strings.Repeat("a",32))
	values:=integrity15OriginalBytes();values[0]^=1;text:=dS03I15Report(ready,1,values)
	db,err:=sql.Open("sqlite",path);if err!=nil{t.Fatal(err)};defer db.Close()
	if _,err=db.Exec(`CREATE TRIGGER s04_fail_i15 BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'owned_s04_failure'); END`);err!=nil{t.Fatal(err)}
	for i:=0;i<2;i++{
		r:=o.send(t,dS03I15,text);if r.result!="qqt_integrity15_persistence_failed"{t.Fatal(r.result)};dS03RequireNoACK(t,r)
		if f.owner.integrity15.LastSequence!=0||!f.owner.integrity15MonitorLastWrite.IsZero(){t.Fatal("failed monitor write consumed sequence/rate clock")}
	}
	if _,err=db.Exec(`DROP TRIGGER s04_fail_i15`);err!=nil{t.Fatal(err)}
	id:=dS03RequireACK(t,o.send(t,dS03I15,text),ready,1,"monitor_recorded")
	if got:=dS03RequireACK(t,o.send(t,dS03I15,text),ready,1,"monitor_recorded");got!=id{t.Fatal("successful retry changed ID")}
	assertMonitorAccountsUntouched(t,f)
}

func TestS04I15MonitorDelayedPostResponseCannotACKSupersededBinding(t *testing.T) {
	f,_:=windowFixture(t);o:=dS03Observe(t,f);ready:=o.ready(t,dS03I15,strings.Repeat("a",32))
	values:=integrity15OriginalBytes();values[0]^=1;text:=dS03I15Report(ready,1,values)
	request,pending:=integrity15Dispatch(t,f,f.owner,text)
	if pending.result!="qqt_integrity15_monitor_recorded"||pending.postResponse==nil{t.Fatal(pending.result)}
	o.ready(t,dS03I15,strings.Repeat("b",32))
	deliverReadyReentry(t,f,f.owner,request,pending)
	dS03RequireNoACK(t,dS03WireReply{result:pending.result,notices:o.notices(t)})
	assertMonitorAccountsUntouched(t,f)
}

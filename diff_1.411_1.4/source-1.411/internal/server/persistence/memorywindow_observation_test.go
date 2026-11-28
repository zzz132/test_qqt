package persistence

import("encoding/json";"reflect";"strings";"sync";"sync/atomic";"testing";"qqtang/internal/game/memorywindow")

func windowObservationFixture(t *testing.T)(*PlayerStore,MemoryWindowObservationRequest){
	t.Helper();store,r:=integrity15Store(t);sample,err:=memorywindow.ParseSample("ok","f",memorywindow.BaselineHex);if err!=nil{t.Fatal(err)}
	return store,MemoryWindowObservationRequest{UIN:r.UIN,RoomID:r.RoomID,GameID:r.GameID,StageID:r.StageID,ScopeSHA256:strings.Repeat("a",64),BindingSHA256:strings.Repeat("b",64),
		ManifestSHA256:memorywindow.ManifestSHA256(),ProfileSHA256:memorywindow.ProfileSHA256(),Sample:sample,BoundOnline:true}
}
func TestMemoryWindowSQLiteRecordAndHealthNeverMutateAccount(t *testing.T){
	for _,status:=range []string{"ok","module_unknown","profile_unverified","window_unreadable"}{t.Run(status,func(t *testing.T){
		store,r:=windowObservationFixture(t);before,e:=store.Load(t.Context(),r.UIN);if e!=nil{t.Fatal(e)};peerBefore,e:=store.Load(t.Context(),2);if e!=nil{t.Fatal(e)}
		wantAction,wantStatus:="record_only","monitor_recorded"
		if status=="ok"{r.Sample.Values[0]^=1}else{r.Sample=memorywindow.Sample{Status:status};r.HealthOrdinal=1;wantAction,wantStatus="health_only","monitor_health"}
		first,e:=store.RecordMemoryWindowObservation(t.Context(),r);if e!=nil||!first.Created||first.Status!=wantStatus||len(first.EventID)!=64{t.Fatal(first,e)}
		r.BindingSHA256=strings.Repeat("c",64) // READY producer restart cannot create another row.
		dup,e:=store.RecordMemoryWindowObservation(t.Context(),r);if e!=nil||dup.Created||dup.EventID!=first.EventID{t.Fatal(dup,e)}
		rows,e:=store.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=1||rows[0].Kind!="memory_window_v1"||rows[0].Action!=wantAction{t.Fatal(rows,e)}
		var audit MemoryWindowObservationAudit
		if e=json.Unmarshal(rows[0].Evidence,&audit);e!=nil||audit.Action!=wantAction||audit.ActualAction!="none"||audit.ExperienceDebit!=0||len(audit.Windows)!=4||audit.Status!=status||audit.FirstBindingSHA256!=strings.Repeat("b",64){t.Fatal(audit,e)}
		after,e:=store.Load(t.Context(),r.UIN);peerAfter,e2:=store.Load(t.Context(),2);if e!=nil||e2!=nil||!reflect.DeepEqual(before,after)||!reflect.DeepEqual(peerBefore,peerAfter){t.Fatal("account mutation",e,e2)}
		var count int;if e=store.db.QueryRow(`SELECT count(*) FROM adventure_guard_actions`).Scan(&count);e!=nil||count!=0{t.Fatal("legacy penalty action created",count,e)}
	})}
}
func TestMemoryWindowSQLiteFailureConcurrentRetryAndStoredProofMismatch(t *testing.T){
	store,r:=windowObservationFixture(t);r.Sample.Values[1]^=1
	if _,e:=store.db.Exec(`CREATE TRIGGER fail_window BEFORE INSERT ON enforcement_evidence BEGIN SELECT RAISE(ABORT,'synthetic'); END`);e!=nil{t.Fatal(e)}
	if got,e:=store.RecordMemoryWindowObservation(t.Context(),r);e==nil||got.EventID!=""{t.Fatal("false durable ACK",got,e)}
	if rows,e:=store.EnforcementEvidenceAfter(t.Context(),0,100);e!=nil||len(rows)!=0{t.Fatal(rows,e)}
	if _,e:=store.db.Exec(`DROP TRIGGER fail_window`);e!=nil{t.Fatal(e)}
	var wg sync.WaitGroup;var created atomic.Int32;failures:=make(chan error,12)
	for i:=0;i<12;i++{wg.Add(1);go func(){defer wg.Done();r,e:=store.RecordMemoryWindowObservation(t.Context(),r);if r.Created{created.Add(1)};failures<-e}()};wg.Wait();close(failures)
	for e:=range failures{if e!=nil{t.Fatal(e)}};rows,e:=store.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=1||created.Load()!=1{t.Fatal(rows,created.Load(),e)}
	if _,e=store.db.Exec(`UPDATE enforcement_evidence SET action='ban_matching_account' WHERE event_id=?`,rows[0].ID);e!=nil{t.Fatal(e)}
	if got,e:=store.RecordMemoryWindowObservation(t.Context(),r);e==nil||got.EventID!=""{t.Fatal("corrupt ban title treated as committed monitor",got,e)}
}
func TestMemoryWindowSQLiteInvalidOfflineAndBaseline(t *testing.T){
	for _,kind:=range []string{"baseline","offline","wrong_manifest","wrong_profile","bad_scope","zero_uin","bad_stage","unread_nonzero","ok_health_ordinal","health_no_ordinal"}{t.Run(kind,func(t *testing.T){
		store,r:=windowObservationFixture(t);switch kind{
		case "offline":r.BoundOnline=false
		case "wrong_manifest":r.ManifestSHA256=strings.Repeat("f",64)
		case "wrong_profile":r.ProfileSHA256=strings.Repeat("f",64)
		case "bad_scope":r.ScopeSHA256="not-a-hash"
		case "zero_uin":r.UIN=0
		case "bad_stage":r.StageID=0
		case "unread_nonzero":r.Sample.Status="window_unreadable";r.Sample.Mask=0;r.HealthOrdinal=1
		case "ok_health_ordinal":r.HealthOrdinal=1
		case "health_no_ordinal":r.Sample=memorywindow.Sample{Status:"module_unknown"}
		}
		got,e:=store.RecordMemoryWindowObservation(t.Context(),r);if (e==nil)!=(kind=="baseline")||got.EventID!=""||got.Created{t.Fatal(kind,got,e)}
		if rows,e:=store.EnforcementEvidenceAfter(t.Context(),0,100);e!=nil||len(rows)!=0{t.Fatal(kind,rows,e)}
	})}
}

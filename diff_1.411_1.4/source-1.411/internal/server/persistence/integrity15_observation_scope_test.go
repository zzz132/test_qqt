package persistence

import("encoding/hex";"encoding/json";"reflect";"strings";"testing";"qqtang/internal/game/clientintegrity15")

func TestIntegrity15MonitorScopeDeduplicatesNewProducerKeepsFirstEvidence(t *testing.T){
	store,original:=integrity15Store(t);r:=observationRequest(original);r.Readings[0].Actual^=1
	first,e:=store.RecordIntegrity15Observation(t.Context(),r);if e!=nil||!first.Created{t.Fatal(first,e)}
	firstBinding:=r.BindingSHA256;r.BindingSHA256=strings.Repeat("d",64)
	r.Readings[7].Actual^=0xff // unverified writable point8 is background.
	r.Readings[1].Readable=false // a later unrelated read failure is background.
	dup,e:=store.RecordIntegrity15Observation(t.Context(),r);if e!=nil||dup.Created||dup.EventID!=first.EventID{t.Fatal("new producer/background changed durable identity",dup,e)}
	rows,e:=store.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=1{t.Fatal(rows,e)}
	var audit Integrity15ObservationAudit;if e=json.Unmarshal(rows[0].Evidence,&audit);e!=nil||audit.BindingSHA256!=firstBinding||audit.ScopeSHA256!=r.ScopeSHA256||audit.Points[1].Verdict!=clientintegrity15.Unchanged{t.Fatal("first evidence was rewritten",audit,e)}
	r.ScopeSHA256=strings.Repeat("e",64)
	separate,e:=store.RecordIntegrity15Observation(t.Context(),r);if e!=nil||!separate.Created||separate.EventID==first.EventID{t.Fatal("new authenticated scope collapsed into old one",separate,e)}
	r.ScopeSHA256=""
	if bad,e:=store.RecordIntegrity15Observation(t.Context(),r);e==nil||bad.EventID!=""{t.Fatal("missing scope silently fell back to producer binding",bad,e)}
}

func TestIntegrity15MonitorDuplicateRejectsCorruptStoredProofWithoutRepairingIt(t *testing.T){
	for _,kind:=range []string{"invalid_json","action","debit","uin","room","game","stage","scope","manifest","module","binding_format","missing_point","duplicate_point","actual_format","expected","rva","width","verdict","coherent_other_byte","point8_promoted"}{t.Run(kind,func(t *testing.T){
		store,original:=integrity15Store(t);r:=observationRequest(original);r.Readings[0].Actual^=1
		before,e:=store.Load(t.Context(),r.UIN);if e!=nil{t.Fatal(e)}
		first,e:=store.RecordIntegrity15Observation(t.Context(),r);if e!=nil||!first.Created{t.Fatal(first,e)}
		rows,e:=store.EnforcementEvidenceAfter(t.Context(),0,100);if e!=nil||len(rows)!=1{t.Fatal(rows,e)}
		var proof Integrity15ObservationAudit;if e=json.Unmarshal(rows[0].Evidence,&proof);e!=nil{t.Fatal(e)}
		switch kind{
		case "action":proof.Action="ban_matching_account"
		case "debit":proof.ExperienceDebit=1
		case "uin":proof.UIN++
		case "room":proof.RoomID++
		case "game":proof.GameID++
		case "stage":proof.StageID++
		case "scope":proof.ScopeSHA256=strings.Repeat("f",64)
		case "manifest":proof.ManifestSHA256=strings.Repeat("f",64)
		case "module":proof.Modules[0].SHA256=strings.Repeat("f",64)
		case "binding_format":proof.BindingSHA256=strings.Repeat("z",64)
		case "missing_point":proof.Points=proof.Points[:14]
		case "duplicate_point":proof.Points[14].PointID=proof.Points[0].PointID
		case "actual_format":proof.Points[0].Actual="gg"
		case "expected":proof.Points[0].Expected="ff"
		case "rva":proof.Points[0].RVA++
		case "width":proof.Points[0].Width=2
		case "verdict":proof.Points[0].Verdict=clientintegrity15.Unchanged
		case "coherent_other_byte":proof.Points[0].Actual=hex.EncodeToString([]byte{r.Readings[0].Actual^2})
		case "point8_promoted":proof.Points[7].Verdict=clientintegrity15.ConfirmedByteChange
		}
		corrupt,e:=json.Marshal(proof);if e!=nil{t.Fatal(e)};if kind=="invalid_json"{corrupt=[]byte("{broken")}
		if _,e=store.db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`,string(corrupt),first.EventID);e!=nil{t.Fatal(e)}
		if dup,e:=store.RecordIntegrity15Observation(t.Context(),r);e==nil||dup.Created||dup.EventID!=""{t.Fatal("corrupt same-id proof accepted as monitor receipt",kind,dup,e)}
		var kept string;if e=store.db.QueryRow(`SELECT evidence_json FROM enforcement_evidence WHERE event_id=?`,first.EventID).Scan(&kept);e!=nil||kept!=string(corrupt){t.Fatal("red evidence silently repaired/overwritten",e)}
		after,e:=store.Load(t.Context(),r.UIN);if e!=nil||!reflect.DeepEqual(before,after){t.Fatal("proof mismatch changed account",e)}
		var actions int;if e=store.db.QueryRow(`SELECT count(*) FROM adventure_guard_actions`).Scan(&actions);e!=nil||actions!=0{t.Fatal("monitor proof failure touched old penalty path",actions,e)}
	})}
}

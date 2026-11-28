package persistence

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type s04I15Receipt struct { EventID string; Changed bool; Confirmed int }

func s04I15Record(store *PlayerStore, request Integrity15BanRequest, direct, existing bool, t *testing.T) (s04I15Receipt, error) {
	if direct {
		request.RequireExisting = existing
		r, err := store.ApplyIntegrity15Ban(t.Context(), request)
		return s04I15Receipt{r.EventID, r.Applied, r.Confirmed}, err
	}
	r := observationRequest(request)
	r.RequireExisting = existing
	receipt, err := store.RecordIntegrity15Observation(t.Context(), r)
	return s04I15Receipt{receipt.EventID, receipt.Created, receipt.Confirmed}, err
}

func s04I15Rows(t *testing.T, store *PlayerStore, table string) int {
	t.Helper(); var count int
	if err := store.db.QueryRow(`SELECT count(*) FROM ` + table).Scan(&count); err != nil { t.Fatal(err) }
	return count
}

func TestS04I15RequireExistingMissingRecordsNeverRecreateOrApply(t *testing.T) {
	for _, direct := range []bool{false, true} {
		for _, missing := range []string{"never_created", "evidence", "all", "action", "target", "wrong_target", "extra_target"} {
			if !direct && missing != "never_created" && missing != "evidence" { continue }
			t.Run(fmt.Sprintf("direct_%v_%s", direct, missing), func(t *testing.T) {
				store, request := integrity15Store(t); request.Readings[0].Actual ^= 1
				var first s04I15Receipt
				if missing != "never_created" {
					var err error
					first, err = s04I15Record(store, request, direct, false, t)
					if err != nil || !first.Changed { t.Fatal(first, err) }
					if direct { if err = store.OverrideAdventureGuardBan(t.Context(), request.UIN, 0, ""); err != nil { t.Fatal(err) } }
					if missing == "evidence" || missing == "all" { if _, err = store.db.Exec(`DELETE FROM enforcement_evidence WHERE event_id=?`, first.EventID); err != nil { t.Fatal(err) } }
					if missing == "target" || missing == "action" || missing == "all" { if _, err = store.db.Exec(`DELETE FROM adventure_guard_targets WHERE action_key=?`, "integrity15/"+first.EventID); err != nil { t.Fatal(err) } }
					if missing == "action" || missing == "all" { if _, err = store.db.Exec(`DELETE FROM adventure_guard_actions WHERE action_key=?`, "integrity15/"+first.EventID); err != nil { t.Fatal(err) } }
					if missing == "wrong_target" { if _, err = store.db.Exec(`UPDATE adventure_guard_targets SET uin=2 WHERE action_key=?`, "integrity15/"+first.EventID); err != nil { t.Fatal(err) } }
					if missing == "extra_target" { if _, err = store.db.Exec(`INSERT INTO adventure_guard_targets VALUES(?,2)`, "integrity15/"+first.EventID); err != nil { t.Fatal(err) } }
				}
				before, err := store.Load(t.Context(), request.UIN); if err != nil { t.Fatal(err) }
				counts := []int{s04I15Rows(t,store,"enforcement_evidence"),s04I15Rows(t,store,"adventure_guard_actions"),s04I15Rows(t,store,"moderation_actions")}
				got, err := s04I15Record(store, request, direct, true, t)
				if err == nil || got != (s04I15Receipt{}) { t.Fatal("missing durable receipt accepted or recreated", got, err) }
				after, err := store.Load(t.Context(), request.UIN)
				if err != nil || !reflect.DeepEqual(before,after) { t.Fatal("read-only retry changed current account",err) }
				if !reflect.DeepEqual(counts,[]int{s04I15Rows(t,store,"enforcement_evidence"),s04I15Rows(t,store,"adventure_guard_actions"),s04I15Rows(t,store,"moderation_actions")}) { t.Fatal("missing proof was repaired or action repeated") }
			})
		}
	}
}

func TestS04I15FullCanonicalProofAndStrictShapeRejectCorruption(t *testing.T) {
	cases := []string{"uin","room","game","stage","binding","manifest","scope","indexed_kind","indexed_action","indexed_uin","indexed_game","module","point_rva","point_expected","point_width","point_verdict","point_actual","point8_promoted","function","action","experience","missing_zero","null_zero","unknown_top","unknown_point","duplicate_top","escaped_duplicate","duplicate_module","null_module","trailing"}
	for _, direct := range []bool{false,true} { for _, name := range cases { t.Run(fmt.Sprintf("direct_%v_%s",direct,name),func(t *testing.T){
		store, request := integrity15Store(t); request.Readings[0].Actual ^= 1
		first, err := s04I15Record(store,request,direct,false,t); if err != nil || !first.Changed { t.Fatal(first,err) }
		if direct { if err=store.OverrideAdventureGuardBan(t.Context(),request.UIN,0,"");err!=nil{t.Fatal(err)} }
		var original string; if err=store.db.QueryRow(`SELECT evidence_json FROM enforcement_evidence WHERE event_id=?`,first.EventID).Scan(&original);err!=nil{t.Fatal(err)}
		var proof map[string]any; if err=json.Unmarshal([]byte(original),&proof);err!=nil{t.Fatal(err)}
		points:=proof["points"].([]any); firstPoint:=points[0].(map[string]any)
		switch name {
		case "uin":proof["uin"]=float64(2)
		case "room":proof["room_id"]=float64(8)
		case "game":proof["game_id"]=float64(78)
		case "stage":proof["stage_id"]=float64(89)
		case "binding":proof["binding_sha256"]="bad"
		case "manifest":proof["manifest_sha256"]=strings.Repeat("f",64)
		case "scope":proof["scope_sha256"]=strings.Repeat("f",64)
		case "module":proof["modules"].([]any)[0].(map[string]any)["SHA256"]=strings.Repeat("f",64)
		case "point_rva":firstPoint["rva"]=firstPoint["rva"].(float64)+1
		case "point_expected":firstPoint["expected"]="ff"
		case "point_width":firstPoint["width"]=float64(2)
		case "point_verdict":firstPoint["verdict"]="unchanged"
		case "point_actual":firstPoint["actual"]=fmt.Sprintf("%02x",request.Readings[0].Actual^2)
		case "point8_promoted":points[7].(map[string]any)["verdict"]="confirmed_byte_change"
		case "function":proof["function"]="specific cheat proven"
		case "action":proof["action"]="other_action"
		case "experience":proof["experience_debit"]=float64(1)
		case "missing_zero":delete(proof,"experience_debit")
		case "null_zero":proof["experience_debit"]=nil
		case "unknown_top":proof["ignored_sanction"]=true
		case "unknown_point":firstPoint["ignored_claim"]=true
		case "null_module":proof["modules"].([]any)[0]=nil
		}
		corrupt,err:=json.Marshal(proof);if err!=nil{t.Fatal(err)}
		switch name {
		case "duplicate_top":corrupt=[]byte(`{"uin":999,`+string(corrupt[1:]))
		case "escaped_duplicate":corrupt=[]byte(`{"\u0075in":999,`+string(corrupt[1:]))
		case "duplicate_module":corrupt=[]byte(strings.Replace(string(corrupt),`"ID":1`,`"ID":2,"ID":1`,1))
		case "trailing":corrupt=append(corrupt,[]byte(` {}`)...)
		}
		if _,err=store.db.Exec(`UPDATE enforcement_evidence SET evidence_json=? WHERE event_id=?`,string(corrupt),first.EventID);err!=nil{t.Fatal(err)}
		switch name {
		case "indexed_kind":_,err=store.db.Exec(`UPDATE enforcement_evidence SET kind='minimum_victory' WHERE event_id=?`,first.EventID)
		case "indexed_action":_,err=store.db.Exec(`UPDATE enforcement_evidence SET action='none' WHERE event_id=?`,first.EventID)
		case "indexed_uin":_,err=store.db.Exec(`UPDATE enforcement_evidence SET uin=2 WHERE event_id=?`,first.EventID)
		case "indexed_game":_,err=store.db.Exec(`UPDATE enforcement_evidence SET game_id=79 WHERE event_id=?`,first.EventID)
		}
		if err!=nil{t.Fatal(err)}
		before,err:=store.Load(t.Context(),request.UIN);if err!=nil{t.Fatal(err)}
		// The ordinary direct !applied path must validate too, not only socket
		// RequireExisting retries. Both preserve GM-cleared current ban state.
		for _,existing:=range []bool{false,true}{
			got,err:=s04I15Record(store,request,direct,existing,t)
			if err==nil||got!=(s04I15Receipt{}){t.Fatal("corrupt durable proof accepted",existing,got,err)}
		}
		var kept string;if err=store.db.QueryRow(`SELECT evidence_json FROM enforcement_evidence WHERE event_id=?`,first.EventID).Scan(&kept);err!=nil||!bytes.Equal([]byte(kept),corrupt){t.Fatal("proof silently repaired",err)}
		after,err:=store.Load(t.Context(),request.UIN);if err!=nil||!reflect.DeepEqual(before,after){t.Fatal("failed proof changed account",err)}
	})} }
}

func TestS04I15CanonicalBackgroundBindingAndGMClearRemainIdempotent(t *testing.T) {
	for _,direct:=range []bool{false,true}{t.Run(fmt.Sprint(direct),func(t *testing.T){
		store,request:=integrity15Store(t);request.Readings[0].Actual^=1
		first,err:=s04I15Record(store,request,direct,false,t);if err!=nil||!first.Changed{t.Fatal(first,err)}
		var original string;if err=store.db.QueryRow(`SELECT evidence_json FROM enforcement_evidence WHERE event_id=?`,first.EventID).Scan(&original);err!=nil{t.Fatal(err)}
		if direct{if err=store.OverrideAdventureGuardBan(t.Context(),request.UIN,0,"GM cleared synthetic receipt");err!=nil{t.Fatal(err)}}
		before,err:=store.Load(t.Context(),request.UIN);if err!=nil{t.Fatal(err)}
		request.Readings[7].Actual^=0xff;request.Readings[1].Readable=false
		request.Modules[0],request.Modules[1]=request.Modules[1],request.Modules[0]
		if !direct{request.BindingSHA256=strings.Repeat("d",64)}
		for _,existing:=range []bool{true,false}{
			got,err:=s04I15Record(store,request,direct,existing,t)
			if err!=nil||got.Changed||got.EventID!=first.EventID||got.Confirmed!=1{t.Fatal("valid original proof/background was rejected",got,err)}
		}
		var kept string;if err=store.db.QueryRow(`SELECT evidence_json FROM enforcement_evidence WHERE event_id=?`,first.EventID).Scan(&kept);err!=nil||kept!=original{t.Fatal("first canonical proof changed",err)}
		after,err:=store.Load(t.Context(),request.UIN);if err!=nil||!reflect.DeepEqual(before,after){t.Fatal("valid retry re-applied a ban or changed balances",err)}
	})}
}

func TestS04I15ConcurrentExistingReceiptReadsDoNotRepeatActions(t *testing.T) {
	for _,direct:=range []bool{false,true}{t.Run(fmt.Sprint(direct),func(t *testing.T){
		store,request:=integrity15Store(t);request.Readings[0].Actual^=1
		first,err:=s04I15Record(store,request,direct,false,t);if err!=nil||!first.Changed{t.Fatal(first,err)}
		if direct{if err=store.OverrideAdventureGuardBan(t.Context(),request.UIN,0,"");err!=nil{t.Fatal(err)}}
		before,err:=store.Load(t.Context(),request.UIN);if err!=nil{t.Fatal(err)}
		var wg sync.WaitGroup;start:=make(chan struct{});results:=make(chan error,12)
		for i:=0;i<12;i++{wg.Add(1);go func(index int){defer wg.Done();r:=request;if !direct{r.BindingSHA256=fmt.Sprintf("%064x",index+1)};<-start
			got,err:=s04I15Record(store,r,direct,true,t);if err==nil&&(got.Changed||got.EventID!=first.EventID||got.Confirmed!=1){err=fmt.Errorf("wrong duplicate receipt: %+v",got)};results<-err
		}(i)}
		close(start);wg.Wait();close(results);for err:=range results{if err!=nil{t.Fatal(err)}}
		if s04I15Rows(t,store,"enforcement_evidence")!=1{t.Fatal("concurrent read duplicated evidence")}
		want:=0;if direct{want=1};if s04I15Rows(t,store,"adventure_guard_actions")!=want||s04I15Rows(t,store,"moderation_actions")!=want{t.Fatal("concurrent read repeated an action")}
		after,err:=store.Load(t.Context(),request.UIN);if err!=nil||!reflect.DeepEqual(before,after){t.Fatal("concurrent read changed account",err)}
	})}
}

func TestS04I15MonitorCommitGuardRollsBackAndAlsoGuardsExistingProof(t *testing.T) {
	store,original:=integrity15Store(t);request:=observationRequest(original);request.Readings[0].Actual^=1
	denied:=errors.New("synthetic authority revoked before commit")
	request.BeforeCommit=func()error{return denied}
	got,err:=store.RecordIntegrity15Observation(t.Context(),request)
	if !errors.Is(err,denied)||got!=(Integrity15ObservationReceipt{})||s04I15Rows(t,store,"enforcement_evidence")!=0{t.Fatal("guard failure committed evidence",got,err)}
	request.BeforeCommit=nil;first,err:=store.RecordIntegrity15Observation(t.Context(),request);if err!=nil||!first.Created{t.Fatal(first,err)}
	request.RequireExisting=true;request.BeforeCommit=func()error{return denied}
	got,err=store.RecordIntegrity15Observation(t.Context(),request)
	if !errors.Is(err,denied)||got!=(Integrity15ObservationReceipt{})||s04I15Rows(t,store,"enforcement_evidence")!=1{t.Fatal("existing receipt bypassed authority guard",got,err)}
}

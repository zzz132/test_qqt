package gm

import("encoding/json";"net/http";"net/http/httptest";"reflect";"strings";"testing";"qqtang/internal/game/memorywindow";"qqtang/internal/server/persistence")

func TestWindowEvidenceUsesExistingAuthenticatedCursorAndActualAction(t *testing.T){
	server,store:=enforcementGM(t,true);before,e:=store.Load(t.Context(),1);if e!=nil{t.Fatal(e)}
	sample,e:=memorywindow.ParseSample("ok","f","00"+memorywindow.BaselineHex[2:]);if e!=nil{t.Fatal(e)}
	r:=persistence.MemoryWindowObservationRequest{UIN:1,RoomID:7,GameID:77,StageID:88,ScopeSHA256:strings.Repeat("a",64),BindingSHA256:strings.Repeat("b",64),
		ManifestSHA256:memorywindow.ManifestSHA256(),ProfileSHA256:memorywindow.ProfileSHA256(),Sample:sample,BoundOnline:true}
	change,e:=store.RecordMemoryWindowObservation(t.Context(),r);if e!=nil||!change.Created{t.Fatal(change,e)}
	r.Sample=memorywindow.Sample{Status:"module_unknown"};r.HealthOrdinal=1
	health,e:=store.RecordMemoryWindowObservation(t.Context(),r);if e!=nil||!health.Created{t.Fatal(health,e)}
	if dup,e:=store.RecordMemoryWindowObservation(t.Context(),r);e!=nil||dup.Created||dup.EventID!=health.EventID{t.Fatal(dup,e)}
	call:=func(suffix,user,pass string)*httptest.ResponseRecorder{
		req:=httptest.NewRequest(http.MethodGet,"/gm/api/enforcement-notifications"+suffix,nil);if user!=""{req.SetBasicAuth(user,pass)};w:=httptest.NewRecorder();server.Handler().ServeHTTP(w,req);return w
	}
	for _,credentials:=range [][2]string{{"",""},{"ordinary-player","test-secret"},{"synthetic-evidence-admin","wrong"}}{
		w:=call("",credentials[0],credentials[1]);if w.Code!=http.StatusUnauthorized||strings.Contains(w.Body.String(),change.EventID)||strings.Contains(w.Body.String(),health.EventID){t.Fatal("unauthorized evidence exposure",w.Code)}
	}
	w:=call("","synthetic-evidence-admin","test-secret");if w.Code!=http.StatusOK||w.Header().Get("Cache-Control")!="no-store"{t.Fatal(w.Code)}
	var feed struct{Principal string `json:"principal"`;Stream string `json:"stream_id"`;Next int64 `json:"next_cursor"`;Events []persistence.EnforcementEvidence `json:"events"`}
	if e=json.Unmarshal(w.Body.Bytes(),&feed);e!=nil||feed.Principal!="synthetic-evidence-admin"||len(feed.Stream)!=64||len(feed.Events)!=2{t.Fatal(feed,e)}
	for i,row:=range feed.Events{var p persistence.MemoryWindowObservationAudit;if e=json.Unmarshal(row.Evidence,&p);e!=nil||row.Kind!="memory_window_v1"||p.ActualAction!="none"||p.ExperienceDebit!=0||row.Action!=p.Action{t.Fatal(row,p,e)};if i==0&&row.Action!="record_only"||i==1&&row.Action!="health_only"{t.Fatal("health presented as ban/change",row)}}
	if retry:=call("","synthetic-evidence-admin","test-secret");retry.Body.String()!=w.Body.String(){t.Fatal("GET changed durable identity")}
	if after:=call("?after="+jsonNumber(feed.Next),"synthetic-evidence-admin","test-secret");!strings.Contains(after.Body.String(),`"events":[]`){t.Fatal("duplicate cursor notification",after.Body.String())}
	after,e:=store.Load(t.Context(),1);if e!=nil||!reflect.DeepEqual(before,after){t.Fatal("record-only feed changed account",e)}
	none,_:=enforcementGM(t,false);denied:=httptest.NewRecorder();none.Handler().ServeHTTP(denied,httptest.NewRequest(http.MethodGet,"/gm/api/enforcement-notifications",nil));if denied.Code!=http.StatusServiceUnavailable{t.Fatal("missing admin config did not fail closed")}
}

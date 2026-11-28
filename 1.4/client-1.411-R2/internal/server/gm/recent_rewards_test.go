package gm

import (
 "net/http"
 "net/http/httptest"
 "strings"
 "testing"
 "time"

 "qqtang/internal/protocol/game"
)

func TestGMRecentSevenDayRewardsOnlyActuallyLoggedIn(t *testing.T) {
 users:=[]OnlineUser{}
 server,store,_:=onlineTestServer(t,&users)
 now:=time.Now()
 for _,uin:=range []uint32{1000001,1000002,1000003}{
   p:=game.DefaultPlayerProfile();p.GameInfo.Money=100;p.Inventory=nil
   if err:=store.Save(t.Context(),uin,p);err!=nil{t.Fatal(err)}
 }
 if err:=store.MarkSuccessfulLogin(t.Context(),1000001,now.Add(-6*24*time.Hour));err!=nil{t.Fatal(err)}
 if err:=store.MarkSuccessfulLogin(t.Context(),1000002,now.Add(-8*24*time.Hour));err!=nil{t.Fatal(err)}
 reply:=httptest.NewRecorder()
 server.Handler().ServeHTTP(reply,httptest.NewRequest(http.MethodPost,"/gm/api/rewards",
    strings.NewReader(`{"all_recent_7d":true,"money":51}`)))
 if reply.Code!=http.StatusOK{t.Fatalf("grant: %d %s",reply.Code,reply.Body.String())}
 for _,test:=range []struct{uin,want uint32}{{1000001,151},{1000002,100},{1000003,100}}{
   p,err:=store.Load(t.Context(),test.uin)
   if err!=nil || p.GameInfo.Money!=test.want{t.Fatalf("uin %d money %d: %v",test.uin,p.GameInfo.Money,err)}
 }
 for _,body:=range []string{
    `{"all_recent_7d":true,"all_online":true,"money":1}`,
    `{"all_recent_7d":true,"uins":[1000001],"money":1}`,
    `{"all_recent_7d":true,"all_accounts":true,"money":1}`,
 }{
    r:=httptest.NewRecorder()
    server.Handler().ServeHTTP(r,httptest.NewRequest(http.MethodPost,"/gm/api/rewards",strings.NewReader(body)))
    if r.Code!=http.StatusBadRequest{t.Fatalf("invalid scope %s got %d: %s",body,r.Code,r.Body.String())}
 }
}

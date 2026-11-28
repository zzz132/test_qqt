package persistence

import (
  "path/filepath"
  "reflect"
  "testing"
  "time"

  "qqtang/internal/protocol/game"
)

func TestRecentSuccessfulLoginIsDistinctFromProfileModification(t *testing.T) {
  store,err:=OpenPlayerStore(filepath.Join(t.TempDir(),"recent.sqlite"));if err!=nil{t.Fatal(err)}
  defer store.Close()
  ctx:=t.Context()
  for _,id:=range []uint32{1000001,1000002,1000003} {
    p:=game.DefaultPlayerProfile()
    p.GameInfo.Money=100
    if err:=store.Save(ctx,id,p);err!=nil{t.Fatal(err)}
  }
  now:=time.Date(2026,11,2,12,0,0,0,time.UTC)
  if err:=store.MarkSuccessfulLogin(ctx,1000001,now.Add(-6*24*time.Hour));err!=nil{t.Fatal(err)}
  if err:=store.MarkSuccessfulLogin(ctx,1000002,now.Add(-8*24*time.Hour));err!=nil{t.Fatal(err)}
  if err:=store.MarkSuccessfulLogin(ctx,1000001,now.Add(-7*24*time.Hour));err!=nil{t.Fatal(err)} // cannot move backwards
  got,err:=store.ListLoggedInSince(ctx,now.Add(-7*24*time.Hour))
  if err!=nil||!reflect.DeepEqual(got,[]uint32{1000001}){t.Fatalf("recent=%v %v",got,err)}
  // Record of login is separate from unrelated profile edits.
  p,err:=store.Load(ctx,1000003);if err!=nil{t.Fatal(err)}
  p.GameInfo.Money++
  if err:=store.Save(ctx,1000003,p);err!=nil{t.Fatal(err)}
  got,err=store.ListLoggedInSince(ctx,now.Add(-7*24*time.Hour))
  if err!=nil||!reflect.DeepEqual(got,[]uint32{1000001}){t.Fatalf("profile edit counted as login: %v %v",got,err)}
  if err:=store.MarkSuccessfulLogin(ctx,9999999,now);err==nil{t.Fatal("nonexistent account recorded")}
}

package persistence

import(
  "errors"
  "path/filepath"
  "testing"
  "time"
  "qqtang/internal/protocol/game"
)

func TestPurpleSubscriptionAtomicReplayAndSevenThirtyDayPrices(t *testing.T) {
    path:=filepath.Join(t.TempDir(),"purple.sqlite")
    store,err:=OpenPlayerStore(path)
    if err!=nil{t.Fatal(err)}
    ctx:=t.Context()
    p:=game.DefaultPlayerProfile();p.GameInfo.Money=500000
    const uin uint32=1000001
    if err:=store.Save(ctx,uin,p);err!=nil{t.Fatal(err)}
    now:=time.Date(2026,11,2,10,0,0,0,time.UTC)
    tokenA:="00000000000000000000000000000001"
    tokenB:="00000000000000000000000000000002"
    r,err:=store.PurchasePurpleSubscription(ctx,uin,7,tokenA,now)
    if err!=nil || r.Price!=30000 || r.Balance!=470000 || r.ExpiresUnix!=now.Add(7*24*time.Hour).Unix() {
        t.Fatalf("first=%+v %v",r,err)
    }
    again,err:=store.PurchasePurpleSubscription(ctx,uin,7,tokenA,now.Add(2*time.Hour))
    if err!=nil || !again.Replayed || again.Balance!=470000 || again.ExpiresUnix!=r.ExpiresUnix {
        t.Fatalf("replay=%+v %v",again,err)
    }
    if _,err=store.PurchasePurpleSubscription(ctx,uin,30,tokenA,now); !errors.Is(err,ErrPurplePurchaseInvalid){t.Fatalf("alter replay=%v",err)}
    r2,err:=store.PurchasePurpleSubscription(ctx,uin,30,tokenB,now.Add(time.Hour))
    if err!=nil || r2.Balance!=370000 || r2.ExpiresUnix!=r.ExpiresUnix+30*24*3600 {t.Fatalf("extension=%+v %v",r2,err)}
    if err:=store.Close();err!=nil{t.Fatal(err)}
    store,err=OpenPlayerStore(path);if err!=nil{t.Fatal(err)}
    defer store.Close()
    r3,err:=store.PurchasePurpleSubscription(ctx,uin,30,tokenB,now.Add(2*time.Hour))
    if err!=nil || !r3.Replayed || r3.Balance!=370000 {t.Fatalf("reopen=%+v %v",r3,err)}
    ident,err:=store.EffectiveIdentity(ctx,uin,0,now.Add(3*time.Hour))
    if err!=nil || ident&uint32(game.IdentityPurpleDiamond)==0 {t.Fatalf("timed identity=%d %v",ident,err)}
}

func TestPurpleSubscriptionFailuresRollbackAllBalancesAndClaims(t *testing.T) {
    store,err:=OpenPlayerStore(filepath.Join(t.TempDir(),"purple.sqlite"))
    if err!=nil{t.Fatal(err)}
    defer store.Close()
    ctx:=t.Context()
    const uin uint32=1000001
    p:=game.DefaultPlayerProfile();p.GameInfo.Money=29999
    if err:=store.Save(ctx,uin,p);err!=nil{t.Fatal(err)}
    now:=time.Date(2026,11,2,10,0,0,0,time.UTC)
    if _,err:=store.PurchasePurpleSubscription(ctx,uin,7,"00000000000000000000000000000003",now);!errors.Is(err,ErrPurplePurchaseFunds){t.Fatal(err)}
    for _,days:=range []uint32{0,1,31}{
        if _,err:=store.PurchasePurpleSubscription(ctx,uin,days,"00000000000000000000000000000004",now);!errors.Is(err,ErrPurplePurchaseInvalid){t.Fatal(days,err)}
    }
    if _,err:=store.db.Exec(`CREATE TRIGGER reject_purple_receipt BEFORE INSERT ON purple_purchase_receipts BEGIN SELECT RAISE(ABORT, 'test'); END`);err!=nil{t.Fatal(err)}
    p.GameInfo.Money=30000
    if err:=store.Save(ctx,uin,p);err!=nil{t.Fatal(err)}
    if _,err:=store.PurchasePurpleSubscription(ctx,uin,7,"00000000000000000000000000000005",now);err==nil{t.Fatal("receipt fail accepted")}
    current,err:=store.Load(ctx,uin)
    if err!=nil || current.GameInfo.Money!=30000{t.Fatalf("debit despite rollback %d %v",current.GameInfo.Money,err)}
    var n int
    if err:=store.db.QueryRow(`SELECT COUNT(*) FROM player_timed_purple_diamond WHERE uin=?`,uin).Scan(&n);err!=nil || n!=0{t.Fatal("timed entitlement changed",n,err)}
}

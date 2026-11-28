package persistence

import (
    "context"
    "database/sql"
    "encoding/hex"
    "errors"
    "fmt"
    "time"

    "qqtang/internal/protocol/game"
)

const PurpleSevenDayPrice uint32 = 30000
const PurpleThirtyDayPrice uint32 = 100000

const (
	PurpleSevenDayStockItemID  uint16 = 30124
	PurpleThirtyDayStockItemID uint16 = 30125
)

const purpleCardUseSchema = `CREATE TABLE IF NOT EXISTS purple_card_use_receipts (
    uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
    item_id INTEGER NOT NULL CHECK(item_id > 0 AND item_id <= 65535),
    token TEXT NOT NULL CHECK(length(token) > 0 AND length(token) <= 64),
    expires_unix INTEGER NOT NULL CHECK(expires_unix > 0),
    created_unix INTEGER NOT NULL CHECK(created_unix > 0),
    PRIMARY KEY(uin, item_id, token)
)`

const purplePurchaseSchema = `CREATE TABLE IF NOT EXISTS purple_purchase_receipts (
    uin INTEGER NOT NULL REFERENCES local_players(uin) ON DELETE CASCADE,
    request_id TEXT NOT NULL CHECK(length(request_id)=32),
    days INTEGER NOT NULL CHECK(days IN (7,30)),
    price INTEGER NOT NULL,
    expires_unix INTEGER NOT NULL,
    created_unix INTEGER NOT NULL,
    PRIMARY KEY(uin,request_id)
)`

var (
    ErrPurplePurchaseInvalid = errors.New("invalid purple diamond purchase request")
    ErrPurplePurchaseFunds = errors.New("insufficient sugar for purple diamond")
    ErrPurpleCardInvalid = errors.New("invalid purple diamond stock card")
)

type PurplePurchaseResult struct {
    Days uint32
    Price uint32
    Balance uint32
    ExpiresUnix int64
    Replayed bool
}

// PurpleCardUseResult is the committed outcome of one warehouse card use.
// Remaining is the number of identical cards left after consumption; Replayed
// means the same client operation token had already committed and nothing was
// consumed a second time.
type PurpleCardUseResult struct {
    ItemID uint16
    Days uint32
    ExpiresUnix int64
    Remaining uint32
    Replayed bool
}

func PurpleStockDays(stockID uint16) (uint32, bool) {
    switch stockID {
    case PurpleSevenDayStockItemID:
        return 7, true
    case PurpleThirtyDayStockItemID:
        return 30, true
    default:
        return 0, false
    }
}

func purpleOffer(days uint32) (uint32,bool) {
    switch days { case 7: return PurpleSevenDayPrice,true; case 30: return PurpleThirtyDayPrice,true }
    return 0,false
}

// PurchasePurpleSubscription owns the wallet debit, timed-identity extension
// and durable idempotency receipt in ONE SQLite transaction.
func (store *PlayerStore) PurchasePurpleSubscription(ctx context.Context, uin uint32, days uint32, requestID string, now time.Time) (PurplePurchaseResult,error) {
    price,ok:=purpleOffer(days)
    if store==nil || store.db==nil || uin==0 || !ok || len(requestID)!=32 || now.IsZero() || now.Unix()<0 {
        return PurplePurchaseResult{},ErrPurplePurchaseInvalid
    }
    if _,err:=hex.DecodeString(requestID);err!=nil{return PurplePurchaseResult{},ErrPurplePurchaseInvalid}
    tx,err:=store.db.BeginTx(ctx,nil);if err!=nil{return PurplePurchaseResult{},err}
    defer tx.Rollback()
    // A replay must compare all immutable parameters and then obtain the
    // CURRENT wallet, not an old balance which might overwrite other earnings.
    var replayDays,replayPrice uint32
    var firstExpiry int64
    err=tx.QueryRowContext(ctx,`SELECT days,price,expires_unix FROM purple_purchase_receipts WHERE uin=? AND request_id=?`,uin,requestID).Scan(&replayDays,&replayPrice,&firstExpiry)
    if err!=nil && !errors.Is(err,sql.ErrNoRows){return PurplePurchaseResult{},err}
    if err==nil && (replayDays!=days || replayPrice!=price){return PurplePurchaseResult{},ErrPurplePurchaseInvalid}
    profile,err:=readProfileRecordTx(ctx,tx,uin);if err!=nil{return PurplePurchaseResult{},err}
    if replayDays!=0 {
        var expiry int64
        err=tx.QueryRowContext(ctx,`SELECT expires_unix FROM player_timed_purple_diamond WHERE uin=?`,uin).Scan(&expiry)
        if err!=nil {return PurplePurchaseResult{},err}
        return PurplePurchaseResult{Days:days,Price:price,Balance:profile.GameInfo.Money,ExpiresUnix:expiry,Replayed:true},nil
    }
    if profile.GameInfo.Money<price{return PurplePurchaseResult{},ErrPurplePurchaseFunds}
    var expiry int64
    err=tx.QueryRowContext(ctx,`SELECT expires_unix FROM player_timed_purple_diamond WHERE uin=?`,uin).Scan(&expiry)
    if err!=nil && !errors.Is(err,sql.ErrNoRows){return PurplePurchaseResult{},err}
    base:=now.Unix()
    if expiry>base {base=expiry}
    finalExpiry:=base+int64(days)*86400
    // Reject an expiry that cannot be represented by the legacy native time.
    if finalExpiry<=base || finalExpiry>int64(^uint32(0)){return PurplePurchaseResult{},ErrPurplePurchaseInvalid}
    profile.GameInfo.Money-=price
    if err:=writeProfileRecordTxAt(ctx,tx,uin,profile,now);err!=nil{return PurplePurchaseResult{},err}
    if _,err:=tx.ExecContext(ctx,`INSERT INTO player_timed_purple_diamond(uin,expires_unix)
        VALUES(?,?) ON CONFLICT(uin) DO UPDATE SET expires_unix=excluded.expires_unix`,uin,finalExpiry);err!=nil{return PurplePurchaseResult{},err}
    if _,err:=tx.ExecContext(ctx,`INSERT INTO purple_purchase_receipts
        (uin,request_id,days,price,expires_unix,created_unix) VALUES(?,?,?,?,?,?)`,
        uin,requestID,days,price,finalExpiry,now.Unix());err!=nil{return PurplePurchaseResult{},err}
    if err:=tx.Commit();err!=nil{return PurplePurchaseResult{},fmt.Errorf("commit purple purchase: %w",err)}
    return PurplePurchaseResult{Days:days,Price:price,Balance:profile.GameInfo.Money,ExpiresUnix:finalExpiry},nil
}

func purpleInventoryQuantityTx(ctx context.Context, tx *sql.Tx, uin uint32, itemID uint16) (uint32,error) {
    var quantity uint32
    err:=tx.QueryRowContext(ctx,`SELECT quantity FROM player_inventory WHERE uin=? AND item_id=?`,uin,itemID).Scan(&quantity)
    if errors.Is(err,sql.ErrNoRows){return 0,nil}
    if err!=nil{return 0,err}
    return quantity,nil
}

// ActivatePurpleDiamondCard consumes exactly one purchased stock card and
// extends the timed identity in the SAME transaction. The card remains an
// inert warehouse row until this call. token identifies the client operation:
// replaying the same item/token returns the first committed expiry without
// consuming another card, while a different product has its own receipt.
func (store *PlayerStore) ActivatePurpleDiamondCard(ctx context.Context, uin uint32, stockID uint16, token string, now time.Time) (PurpleCardUseResult, []game.ItemInfo, error) {
    days,ok:=PurpleStockDays(stockID)
    if store==nil || store.db==nil || uin==0 || !ok || token=="" || len(token)>64 || now.IsZero() || now.Unix()<=0 {
        return PurpleCardUseResult{},nil,ErrPurpleCardInvalid
    }
    tx,err:=store.db.BeginTx(ctx,nil);if err!=nil{return PurpleCardUseResult{},nil,err}
    defer tx.Rollback()
    var receiptExpiry int64
    err=tx.QueryRowContext(ctx,`SELECT expires_unix FROM purple_card_use_receipts WHERE uin=? AND item_id=? AND token=?`,uin,stockID,token).Scan(&receiptExpiry)
    if err==nil {
        remaining,remainingErr:=purpleInventoryQuantityTx(ctx,tx,uin,stockID)
        if remainingErr!=nil{return PurpleCardUseResult{},nil,remainingErr}
        changed:=[]game.ItemInfo{game.NewPermanentItemInfo(stockID,remaining)}
        return PurpleCardUseResult{ItemID:stockID,Days:days,ExpiresUnix:receiptExpiry,Remaining:remaining,Replayed:true},changed,nil
    }
    if !errors.Is(err,sql.ErrNoRows){return PurpleCardUseResult{},nil,err}
    // Require an existing account before mutating inventory or identity state.
    if _,err=readProfileRecordTx(ctx,tx,uin);err!=nil{return PurpleCardUseResult{},nil,err}
    remaining,err:=consumeInventoryItemTx(ctx,tx,uin,stockID)
    if err!=nil{return PurpleCardUseResult{},nil,err}
    var expiry int64
    err=tx.QueryRowContext(ctx,`SELECT expires_unix FROM player_timed_purple_diamond WHERE uin=?`,uin).Scan(&expiry)
    if err!=nil && !errors.Is(err,sql.ErrNoRows){return PurpleCardUseResult{},nil,err}
    base:=now.Unix()
    if expiry>base {base=expiry}
    finalExpiry:=base+int64(days)*86400
    // Match the legacy native time range used by the existing receipt path.
    if finalExpiry<=base || finalExpiry>int64(^uint32(0)){return PurpleCardUseResult{},nil,ErrPurpleCardInvalid}
    if _,err=tx.ExecContext(ctx,`INSERT INTO player_timed_purple_diamond(uin,expires_unix)
        VALUES(?,?) ON CONFLICT(uin) DO UPDATE SET expires_unix=excluded.expires_unix`,uin,finalExpiry);err!=nil{
        return PurpleCardUseResult{},nil,err
    }
    if _,err=tx.ExecContext(ctx,`INSERT INTO purple_card_use_receipts
        (uin,item_id,token,expires_unix,created_unix) VALUES(?,?,?,?,?)`,uin,stockID,token,finalExpiry,now.Unix());err!=nil{
        return PurpleCardUseResult{},nil,err
    }
    if err=tx.Commit();err!=nil{return PurpleCardUseResult{},nil,fmt.Errorf("commit purple card use: %w",err)}
    changed:=[]game.ItemInfo{game.NewPermanentItemInfo(stockID,remaining)}
    return PurpleCardUseResult{ItemID:stockID,Days:days,ExpiresUnix:finalExpiry,Remaining:remaining},changed,nil
}

package application

import (
    "context"
    "fmt"
    "time"

    "qqtang/internal/protocol/game"
    "qqtang/internal/server/persistence"
)

type purpleSubscriptionRepository interface {
    PurchasePurpleSubscription(context.Context,uint32,uint32,string,time.Time)(persistence.PurplePurchaseResult,error)
}

// Uses the same account mutex as normal shop purchases, allowing a deterministic
// absolute-wallet projection after a durable receipt has committed.
func (service *PlayerService) PurchasePurpleSubscription(ctx context.Context,uin,days uint32,requestID string,now time.Time)(persistence.PurplePurchaseResult,game.PlayerProfile,error){
    if service==nil || service.repository==nil || uin==0{return persistence.PurplePurchaseResult{},game.PlayerProfile{},fmt.Errorf("player service unavailable")}
    repo,ok:=service.repository.(purpleSubscriptionRepository)
    if !ok{return persistence.PurplePurchaseResult{},game.PlayerProfile{},fmt.Errorf("purple subscription repository unavailable")}
    unlock:=service.lockPlayer(uin)
    defer unlock()
    receipt,err:=repo.PurchasePurpleSubscription(ctx,uin,days,requestID,now)
    if err!=nil{return persistence.PurplePurchaseResult{},game.PlayerProfile{},err}
    profile,err:=service.loadLocked(ctx,uin)
    return receipt,profile,err
}

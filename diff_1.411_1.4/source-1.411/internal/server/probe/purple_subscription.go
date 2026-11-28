package probe

import (
    "context"
    "errors"
    "fmt"
    "strconv"
    "time"

    "qqtang/internal/protocol/game"
    "qqtang/internal/server/persistence"
)

// /qqt purple buy {7|30} {32-hex request-id}. The authenticated session, not
// the client-provided text, owns the account. Only the lobby/shop route accepts
// purchases; game, room and active-contest sessions fail closed.
func (server *Server) handlePurplePurchaseCommand(session *connectionSession,packet,response []byte,args []string,inRoom bool) protocolMessageResult {
    result:=protocolMessageResult{handled:true,response:response,result:"qqt_purple_invalid"}
    if session==nil || session.UIN==0 || len(args)!=4 || args[1]!="buy" || inRoom ||
        session.RoomID!=0 || session.CurrentGameID!=0 || server.accountContestActive(session.UIN) {
        return result
    }
    decoded,err:=game.DecodeLocalSectionChatRequest(packet)
    if err!=nil || decoded.UIN!=session.UIN {return result}
    d,err:=strconv.ParseUint(args[2],10,32)
    if err!=nil || (d!=7 && d!=30) || len(args[3])!=32 {return result}
    uin,days,token:=session.UIN,uint32(d),args[3]
    status:="retry"
    var balance uint32
    var expires int64
    players,err:=server.players()
    if err==nil {
        var receipt persistence.PurplePurchaseResult
        var profile game.PlayerProfile
        receipt,profile,err=players.PurchasePurpleSubscription(context.Background(),uin,days,token,time.Now())
        if err==nil {
            status="ok";balance=receipt.Balance;expires=receipt.ExpiresUnix
            session.replaceProfile(profile)
            server.syncPrimarySessionProfile(session,uin,profile)
        }else if errors.Is(err,persistence.ErrPurplePurchaseFunds) {status="funds"
        }else if errors.Is(err,persistence.ErrPurplePurchaseInvalid) {status="invalid"}
    }
    record:=fmt.Sprintf("QQT_PURPLE|%d|%s|%s|%d|%d|%d",uin,token,status,days,balance,expires)
    result.followUp,err=game.BuildLocalRawSectionChatNotification(packet,record)
    if err!=nil {
        // Unknown transport failure after commit. Client must query/retry its
        // original operation ID; do not fabricate an uncommitted rejection.
        result.result="qqt_purple_receipt_build_failed"
        return result
    }
    result.followUpResult="qqt_purple_receipt"
    result.result="qqt_purple_"+status
    if status=="ok" {
        result.postResponse=func(){
            // Existing 0x009B absolute-wallet refresh is used by real client.
            // A replay of the same operation sends the current wallet again.
            server.scheduleCommittedCurrencyRefresh(uin)
        }
    }
    return result
}

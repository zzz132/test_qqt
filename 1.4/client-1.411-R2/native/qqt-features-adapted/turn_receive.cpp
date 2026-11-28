#include "turn_state.h"
using Move=void(QQT_ROUTE_CALL *)(uintptr_t,uintptr_t,int);
using Advance=void(QQT_ROUTE_CALL *)(uintptr_t,int);
__declspec(noinline)
void receiveTurn(uintptr_t ctl,uintptr_t event,int dt) {
    uintptr_t entity=ctl?field<uintptr_t>(ctl,4):0;
    uintptr_t game=field<uintptr_t>(0x80724c);
    // The 0x7A1D2C competitive Boss shares the secondary controller packet
    // path but has no PVE +0x8F8 finder.  Keep its native commit/advance and
    // use only a short residual from the received turn; never enter PVE
    // prediction or the Unknown-source catch-up integrator.
    const bool boss=competitiveBossEntity(entity);
    // This callback is the patched 0x5d0a54 target, i.e. the normal
    // serial+1/moving branch after the native explicit scan returned false.
    // Copy its prefix now and leave only scalars in the owner tick window.
    const bool normalReceive=!boss && eligible() && entity && game && event &&
        field<unsigned short>(entity,0x328)>=20000 && field<int>(event,8)==1 &&
        !field<int>(event,0xc) && field<unsigned>(event,4)==field<unsigned>(ctl,0x3c)+1 &&
        field<unsigned char>(event,0x10)<4;
    const unsigned receiveSerial=normalReceive?field<unsigned>(event,4):0;
    const unsigned char receiveDirection=normalReceive?field<unsigned char>(event,0x10):0;
    if(normalReceive) noteNormalReceiveSource(ctl,event,dt);
    bool accept=eligible() && entity && game && event && dt>=0 && dt<=100
        && field<unsigned short>(entity,0x328)>=20000
        && field<int>(ctl,0x1c)==1 && field<int>(event,8)==1
        && !field<int>(event,0xc) && !field<int>(ctl,0x44)
        && field<unsigned>(event,4)==field<unsigned>(ctl,0x3c)+1
        && field<unsigned char>(ctl,0x20)<4 && field<unsigned char>(event,0x10)<4
        && field<unsigned char>(ctl,0x20)!=field<unsigned char>(event,0x10);
    int deltaX=0,deltaY=0,commitShiftX=0,commitShiftY=0;
    Track* t=nullptr;
    if(accept) {
        float fx=field<float>(entity,0x338),fy=field<float>(entity,0x33c);
        int tx=field<int>(event,0x14),ty=field<int>(event,0x18);
        accept=fx>=-4096 && fx<=4096 && fy>=-4096 && fy<=4096
            && tx>=-4096 && tx<=4096 && ty>=-4096 && ty<=4096;
        if(accept) {
            deltaX=tx-static_cast<int>(fx);deltaY=ty-static_cast<int>(fy);
            commitShiftX=tx*Q-static_cast<int>(fx*Q);
            commitShiftY=ty*Q-static_cast<int>(fy*Q);
            accept=absint(deltaX)<=30 && absint(deltaY)<=30
                && deltaX*deltaX+deltaY*deltaY<=900;
        }
        uintptr_t sprite=field<uintptr_t>(entity,0x31c);
        if(accept && sprite) t=track(game,entity,sprite,field<unsigned short>(entity,0x328),field<uint32_t>(game,0x4b48));
        if(!t) accept=false;
    }
    if(!accept) {
        // Observe same-direction native commits for serial continuity only.
        // The independent display direction is deliberately not consulted.
        // Save all packet fields before that call may remove its queue item.
        Track* continuation=nullptr;
        TurnPoint point={};
        uintptr_t observedSprite=0;int continuationShiftX=0,continuationShiftY=0;
        if(eligible() && entity && game && event && dt>=0 && dt<=100 &&
           field<unsigned short>(entity,0x328)>=20000 &&
           field<int>(ctl,0x1c)==1 && field<int>(event,8)==1 &&
           !field<int>(event,0xc) && !field<int>(ctl,0x44) &&
           field<unsigned>(event,4)==field<unsigned>(ctl,0x3c)+1 &&
           field<unsigned char>(ctl,0x20)<4 &&
           field<unsigned char>(ctl,0x20)==field<unsigned char>(event,0x10)) {
            const float fx=field<float>(entity,0x338),fy=field<float>(entity,0x33c);
            const int x=field<int>(event,0x14),y=field<int>(event,0x18);
            if(fx>=-4096 && fx<=4096 && fy>=-4096 && fy<=4096 &&
               x>=0 && x<1600 && y>=0 && y<1600) {
                const int dx=x-static_cast<int>(fx),dy=y-static_cast<int>(fy);
                if(absint(dx)<=30 && absint(dy)<=30 && dx*dx+dy*dy<=900) {
                    observedSprite=field<uintptr_t>(entity,0x31c);
                    const unsigned id=field<unsigned short>(entity,0x328);
                    const uint32_t now=field<uint32_t>(game,0x4b48);
                    for(auto& observed:state().tracks) {
                        const unsigned char direction=field<unsigned char>(event,0x10);
                        if(observed.game==game && observed.entity==entity && observed.sprite==observedSprite &&
                           observed.id==id && (observed.predicting || observed.hasPresentation) &&
                           !observed.resuming && !observed.nativeAdjusting &&
                           static_cast<uint32_t>(now-observed.tick)<=250 &&
                           direction==field<unsigned char>(event,0x10)) {
                            continuation=&observed;
                            continuationShiftX=x*Q-static_cast<int>(fx*Q);
                            continuationShiftY=y*Q-static_cast<int>(fy*Q);
                            point={x*Q,y*Q,field<unsigned>(event,4),direction,direction};break;
                        }
                    }
                }
            }
        }
        // Preserve the native explicit-event boundary for the hold/resume
        // presenter. This observes the flag, never rewrites or consumes it.
        if(eligible() && game && entity && event &&
           field<unsigned short>(entity,0x328)>=20000 && field<int>(event,0xc)) {
            uintptr_t sprite=field<uintptr_t>(entity,0x31c);
            if(sprite) {
                Track* observed=track(game,entity,sprite,field<unsigned short>(entity,0x328),
                                      field<uint32_t>(game,0x4b48));
                if(observed) {observed->discontinuitySerial=field<unsigned>(event,4);
                              observed->discontinuitySet=1;}
            }
        }
        // Only the trace-proved zero along/perpendicular-error direct commit
        // subdomain is observed through oldMove. Same-direction ahead positive
        // dt (advance -> optional alignment -> commit) deliberately stays UNKNOWN.
        // Every event field is copied before the native call; oldMove is still
        // invoked exactly once, with its original arguments and return behavior.
        const uintptr_t bossSprite=boss?field<uintptr_t>(entity,0x31c):0;
        const unsigned bossId=boss?field<unsigned short>(entity,0x328):0;
        const uint32_t bossNow=boss&&game?field<uint32_t>(game,0x4b48):0;
        unsigned expectedSerial=0;
        bool bossWarp=false;
        // Unsupported calls keep the original tolerance: never read ctl/event
        // here unless both are present and this is the confirmed Boss class.
        if(boss && ctl && event) {
            expectedSerial=field<unsigned>(ctl,0x3c)+1;
            bossWarp=field<int>(event,0xc)||field<int>(ctl,0x44)||
                field<unsigned>(event,4)!=expectedSerial;
        }
        CommitObservationCut fallbackCut={};
        if(state().commitWindow && state().commitWindow->active && entity && game && event &&
           dt>=0 && dt<=100 && field<int>(ctl,0x1c)==1 && field<int>(event,8)==1 &&
           !field<int>(ctl,0x44) && !field<int>(event,0xc) &&
           field<unsigned>(event,4)==field<unsigned>(ctl,0x3c)+1 &&
           field<unsigned char>(ctl,0x20)<4 &&
           field<unsigned char>(ctl,0x20)==field<unsigned char>(event,0x10)) {
            const float x=field<float>(entity,0x338),y=field<float>(entity,0x33c);
            if(x>=0 && x<1600 && y>=0 && y<1600 &&
               field<int>(event,0x14)==static_cast<int>(x) && field<int>(event,0x18)==static_cast<int>(y))
                fallbackCut=beginCommitObservation(ctl,field<unsigned>(event,4),field<unsigned char>(event,0x10));
        }
        ++state().bypassed;
        reinterpret_cast<Move>(nativeAddress(0x5d0b55))(ctl,event,dt);
        if(normalReceive) finishNormalReceiveSource(ctl,receiveSerial,receiveDirection);
        finishCommitObservation(fallbackCut,true);
        if(bossWarp && bossSprite && game) {
            ++bossDiag.receiveBypassed;
            bossDiag.lastId=bossId;
            Track* bossTrack=track(game,entity,bossSprite,bossId,bossNow);
            if(bossTrack) {resetBossPresentation(*bossTrack,bossNow);
                bossTrack->serial=field<unsigned>(ctl,0x3c);
                bossTrack->moving=field<int>(ctl,0x1c)!=0;}
        }
        if(continuation && continuation->game==game && continuation->entity==entity &&
           continuation->sprite==observedSprite &&
           field<unsigned>(ctl,0x3c)==point.serial &&
           field<unsigned char>(ctl,0x20)==point.direction &&
           field<int>(ctl,0x1c)==1 && !field<int>(ctl,0x44)) {
            preserveCommittedHostJump(*continuation,continuationShiftX,continuationShiftY);
            if(continuation->turnOverflow || continuation->turnCount==4) {
                continuation->turns[0]=point;continuation->turnCount=1;
                continuation->turnSegment=0;continuation->turnOverflow=1;
            } else continuation->turns[continuation->turnCount++]=point;
        }
        return;
    }
    const unsigned char incoming=field<unsigned char>(ctl,0x20);
    const unsigned serial=field<unsigned>(event,4);
    const int turnX=field<int>(event,0x14)*Q,turnY=field<int>(event,0x18)*Q;
    const unsigned char direction=field<unsigned char>(event,0x10);
    // The boss receives a real turn, so its existing displayed point is the
    // only source of the short residual.  It is not a path preview and it is
    // never derived from event target minus native position.
    const uint32_t bossNow=boss&&game?field<uint32_t>(game,0x4b48):0;
    // Consume the verified next turn through the original controller's own
    // state/queue update. The old branch first advanced in the stale direction
    // (5d0b81 -> 5d0e7f -> 5d13c2), which is deliberately avoided here.
    if(!boss) {t->offsetX-=deltaX*Q;t->offsetY-=deltaY*Q;}
    CommitObservationCut commitCut={};
    if(!boss) commitCut=beginCommitObservation(ctl,serial,direction);
    reinterpret_cast<Move>(nativeAddress(0x5d1179))(ctl,event,dt);
    // Exact original commit-return / advance-entry cut, not a packet estimate.
    if(!boss) finishCommitObservation(commitCut,false);
    reinterpret_cast<Advance>(nativeAddress(0x5d13c2))(ctl,dt);
    if(normalReceive) finishNormalReceiveSource(ctl,receiveSerial,receiveDirection);
    if(boss) {
        ++bossDiag.receiveAccepted;
        bossDiag.lastId=field<unsigned short>(entity,0x328);
        if(field<unsigned>(ctl,0x3c)==serial && field<unsigned char>(ctl,0x20)==direction &&
           field<int>(ctl,0x1c)==1 && !field<int>(ctl,0x44)) {
            // offset is already relative to native.  Compensate only this
            // call's commit D; the native advance remains visible:
            // newOffset = oldOffset - D; draw = postNative + newOffset
            //           = (pre + D + advance) - D + oldOffset
            //           = previousVisible + advance.
            setBossPresentation(*t,entity,bossNow,
                t->offsetX-commitShiftX,t->offsetY-commitShiftY);
            t->serial=serial;t->moving=1;
        } else {
            resetBossPresentation(*t,bossNow);
            t->serial=field<unsigned>(ctl,0x3c);t->moving=field<int>(ctl,0x1c)!=0;
        }
        ++state().accepted;
        return;
    }
    // Bind the point to a native commit that actually took effect. Merely
    // seeing a packet, a duplicate or an unconsumed queue item is insufficient.
    if(field<unsigned>(ctl,0x3c)==serial && field<unsigned char>(ctl,0x20)==direction &&
       field<int>(ctl,0x1c)==1 && !field<int>(ctl,0x44) &&
       turnX>=0 && turnY>=0 && turnX<1600*Q && turnY<1600*Q) {
        preserveCommittedHostJump(*t,commitShiftX,commitShiftY);
        const TurnPoint point={turnX,turnY,serial,incoming,direction};
        if(t->turnOverflow || t->turnCount==4) {
            t->turns[0]=point;t->turnCount=1;t->turnSegment=0;t->turnOverflow=1;
        } else t->turns[t->turnCount++]=point;
    }
    ++state().accepted;
}

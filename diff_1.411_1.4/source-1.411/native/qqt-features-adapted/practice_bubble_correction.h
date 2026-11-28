#pragma once
#include <cstdint>
namespace qqt_practice_bubble_correction {
constexpr uint32_t DoubleTapMs=111, ActiveMs=390, ExtraPressMs=30;
class State {
    bool synced_=false, held_=false, hasPress_=false, active_=false, pending_=false;
    uint32_t lastPress_=0, activeUntil_=0, dueAt_=0;
public:
    void reset(){*this=State{};}
    bool active(uint32_t now) const {return active_ && int32_t(activeUntil_-now)>0;}
    unsigned remaining(uint32_t now)const{return active(now)?activeUntil_-now:0;}
    unsigned pendingMs(uint32_t now)const{return pending_ && int32_t(dueAt_-now)>0?dueAt_-now:0;}
    bool pending()const{return pending_;}
    bool held()const{return held_;}
    // physicalCount is real DirectInput transitions, or UINT32_MAX for the
    // ordinary snapshot edge fallback. Synthesized presses never enter here.
    bool poll(uint32_t now,bool down,uint32_t physicalCount){
        if(!synced_){synced_=true;held_=down;if(physicalCount==0xffffffffu)physicalCount=0;}
        if(physicalCount==0xffffffffu)physicalCount=down&&!held_?1u:0u;
        held_=down;
        if(physicalCount>8)physicalCount=0;
        if(!active(now))active_=false;
        if(physicalCount){
            // Latest manual intent supersedes an older not-yet-delivered
            // extra press. Never emit a due extra on the same poll as a tap.
            pending_=false;
            for(uint32_t i=0;i<physicalCount;++i){
                const bool wasActive=active(now);
                if(hasPress_ && uint32_t(now-lastPress_)<=DoubleTapMs){active_=true;activeUntil_=now+ActiveMs;}
                hasPress_=true;lastPress_=now;
                if(wasActive){pending_=true;dueAt_=now+ExtraPressMs;}
            }
            return false;
        }
        if(pending_ && int32_t(now-dueAt_)>=0){
            pending_=false;
            // A stalled frame must not replay a very old intent in a new
            // location. Normal 64 Hz quantization can be at most 16 ms late.
            return uint32_t(now-dueAt_)<=50;
        }
        return false;
    }
};
}

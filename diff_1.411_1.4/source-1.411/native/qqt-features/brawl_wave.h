#pragma once
#include <algorithm>
#include <array>
#include <cstdint>
#include "overflow_supply.h"

namespace qqt_brawl {
constexpr uint32_t Policy=0x80000000U, Mask=0x23c9U;
constexpr unsigned MaxPending=128;
inline uint32_t pendingDue(uint32_t& seed) {
    const uint32_t a=seed*0x41c64e6dU+0x3039U,b=a*0x41c64e6dU+0x3039U;
    seed=b*0x41c64e6dU+0x3039U;
    const uint32_t draw=((((a>>16)%0x800)<<10)^((b>>16)%0x400))<<10^((seed>>16)%0x400);
    return (6+draw%10)*10000;
}
inline int group(uint32_t id) {
    if(id>=101 && id<=115 && (Mask&(1U<<(id-101))))return 0;
    switch(id) {case 23:case 25:case 27:return 1;case 4:case 5:return 2;case 1:case 2:case 3:return 3;default:return -1;}
}
inline uint32_t choice(uint32_t seed,uint32_t wave,int g) {
    uint32_t x=seed^wave*0x9e3779b9U^uint32_t(g)*0x85ebca6bU;
    x^=x>>16;x*=0x7feb352dU;x^=x>>15;x*=0x846ca68bU;x^=x>>16;
    const uint32_t bound=g==2?2:3;
    const uint64_t limit=(uint64_t(1)<<32)/bound*bound;
    while(uint64_t(x)>=limit)x=x*1664525U+1013904223U;
    constexpr uint32_t action[]={27,23,25},special[]={5,4},stat[]={1,2,3};
    return g==1?action[x%3]:g==2?special[x%2]:g==3?stat[x%3]:0;
}
// Mirror itemdelivery.BrawlWave. Only admitted targets and explicit landing
// results advance state. No timer/host switch manufactures a landing.
struct Wave {
    bool enabled=false,fixed=false;
    uint32_t seed=0,wave=1,extraBucket=0,finishedAt=0;
    unsigned held=0,done=0,extraUsed=0;
    uint32_t lastTripMS=0;
    std::array<uint32_t,4> choiceSlots{0,1,1,1};
    void configure(uint32_t s,bool fixedTrips) { *this={};enabled=true;fixed=fixedTrips;seed=s; }
    bool tripReady(uint32_t now)const { return now>=lastTripMS && now-lastTripMS>=30000; }
    uint32_t choiceFor(int g)const { return choice(seed,fixed?choiceSlots[g]:wave,g); }
    bool available(int g,uint32_t now)const {
        return enabled && g>=0 && g<4 && (!fixed || g!=0) &&
            uint64_t(now)>=uint64_t(wave)*30000 && !((held|done)&(1U<<g));
    }
    unsigned extra(uint32_t now)const {
        const unsigned used=extraBucket==now/30000?extraUsed:0;
        const unsigned limit=qqt_overflow_supply::perPass(seed,now/30000*30000);
        return limit-std::min(limit,used);
    }
    bool admit(uint32_t scene,uint32_t ordinal,uint32_t now) {
        if(ordinal) {
            if(!extra(now))return false;
            if(extraBucket!=now/30000){extraBucket=now/30000;extraUsed=0;}
            ++extraUsed;return true;
        }
        const int g=group(scene);
        if(!available(g,now) || (g>0 && scene!=choiceFor(g)))return false;
        held|=1U<<g;return true;
    }
    void result(uint32_t scene,uint32_t ordinal,uint32_t now,bool created) {
        if(ordinal)return;
        const int g=group(scene);if(g<0)return;
        held&=~(1U<<g);
        if(fixed) {
            if(created)choiceSlots[g]=lastTripMS/30000+1;
            return;
        }
        if(created){done|=1U<<g;finishedAt=std::max(finishedAt,now);}
        if(done==15){wave=std::max(wave+1,finishedAt/30000+1);held=done=0;finishedAt=0;}
    }
};
}

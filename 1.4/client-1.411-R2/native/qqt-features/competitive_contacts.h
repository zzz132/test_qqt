#pragma once
#include "golden_prince_native.h"
#include "pickup_retry_policy.h"
#include <cmath>

// Scene-level liveness for the existing native contact listeners. Native
// eligibility, FAC/FAD authority and kill/rescue transport remain unchanged.
namespace QqtCompetitiveContacts {
using QqtJiePrinceNative::read;
using Walk = void (__fastcall*)(void*, void*, void*);
template<class T> inline T native(uintptr_t address) {
#ifdef QQT_GAMEPLAY_TEST
    address=::gameplayTestAddress(address);
#endif
    return reinterpret_cast<T>(address);
}
struct PickupState {
    void* game = nullptr;
    void* player = nullptr;
    uint32_t wire = 0, at = 0;
    int row = -1, col = -1;
    bool checked = false;
};
struct Encounter {
    void* game = nullptr;
    uint32_t wire = 0, contactAt = 0;
    unsigned role = 0;
    bool checked = false;
};
inline PickupState pickup;
inline Encounter encounter;
inline unsigned contactChecks = 0, pickupChecks = 0;
inline bool bossModel(unsigned role) {
    switch(role) {
    case 24: case 28: case 29: case 30: case 31: case 32:
    case 33: case 34: case 35: case 36: case 202: case 203: return true;
    default: return false;
    }
}
inline bool bossActor(void* actor) {
    return actor && read<uint16_t>(actor,0x328)==30001 && bossModel(read<uint8_t>(actor,0x394));
}
inline void rotateReady(void** begin, void** end) {
    auto** ready=std::find_if(begin,end,[](void* item){return item&&read<uint8_t>(item,0x18)==1;});
    if(ready!=end)std::rotate(begin,ready,ready+1);
}
inline void yieldHead(void* manager,int row,int col,void* attempted) {
    using Lookup=void* (__thiscall*)(void*,int,int);
    void* cell=native<Lookup>(0x5d9b59)(manager,row,col);
    if(!cell)return;
    auto** begin=read<void**>(cell,4);auto** end=read<void**>(cell,8);
    if(begin&&end&&end>begin&&end-begin<=64&&*begin==attempted)std::rotate(begin,begin+1,end);
}
inline void observeWalk(void* game,void* actor) {
    if(!game||!actor||actor!=read<void*>(game,0x4b34))return;
    const float x=read<float>(actor,0x338),y=read<float>(actor,0x33c);
    if(!std::isfinite(x)||!std::isfinite(y)||x<0||y<0||x>=10240||y>=10240)return;
    pickup={game,actor,read<uint32_t>(game,0x14),read<uint32_t>(game,0x4b48),int(y)/40,int(x)/40,true};
}
inline bool retryKind(uint32_t id) {
    return QqtPickupRetryPolicy::nativePickup(id)||qqt_activity_pickups::material(id);
}
inline bool retryItem(void* game,void* object) {
    const auto id=read<uint32_t>(object,0xc);
    namespace G=QqtGoldenPrinceNative;
    // Blood bags and negative questions deliberately use a native slow-field
    // object. Resolve their logical identity in this encounter, not just 43.
    if(id==43&&G::round.game==game&&G::round.id==read<uint32_t>(game,0x14))
        if(const auto* item=G::ground(object))
            if(!item->consumed&&(item->kind==G::Blood||item->kind==G::Question))return true;
    return retryKind(id)||QqtPrinceEquipmentNative::allowed(read<unsigned>(game,0x18),id);
}
// Both the scene-item and map-element listeners run inside the retail walk.
// Scope the map filter to this one synthetic call; real movement is untouched.
inline void* retryGame=nullptr;
inline bool allowMapPickup(void* game,uint32_t id) {
    return retryGame!=game||retryKind(id);
}
struct WalkPosition {
    void* game=nullptr;
    void* actor=nullptr;
    uint32_t wire=0;
    float x=0,y=0;
};
inline WalkPosition walkPosition;
// Retail rule dispatch (0x5f44aa) also calls OnWalk every frame without a
// position change. Those calls are stationary retries too. Keep this within
// the registered Boss encounter, just like the existing common retry tick.
inline bool stationaryNativeWalk(void* game,void* actor) {
    if(retryGame==game||actor!=read<void*>(game,0x4b34))return false;
    const auto wire=read<uint32_t>(game,0x14);
    if(encounter.game!=game||encounter.wire!=wire||!encounter.role)return false;
    const float x=read<float>(actor,0x338),y=read<float>(actor,0x33c);
    const bool same=walkPosition.game==game&&walkPosition.actor==actor&&walkPosition.wire==wire&&
        walkPosition.x==x&&walkPosition.y==y;
    walkPosition={game,actor,wire,x,y};
    return same;
}
struct PickupRetryFilter {
    void* hidden[64]{};
    unsigned count=0;
    void* previous=retryGame;
    bool eligible=false;
    PickupRetryFilter(void* game,void* actor) {
        retryGame=game;
        const float x=read<float>(actor,0x338),y=read<float>(actor,0x33c);
        if(!std::isfinite(x)||!std::isfinite(y)||x<0||y<0||x>=10240||y>=10240)return;
        using Lookup=void* (__thiscall*)(void*,int,int);
        void* cell=native<Lookup>(0x5d9b59)(static_cast<unsigned char*>(game)+0x2220,int(y)/40,int(x)/40);
        auto** begin=cell?read<void**>(cell,4):nullptr;auto** end=cell?read<void**>(cell,8):nullptr;
        if(begin&&end&&end>=begin&&end-begin<=64)
            for(auto** at=begin;at!=end;++at)if(*at&&read<uint8_t>(*at,0x18)==1) {
                if(retryItem(game,*at)){eligible=true;continue;}
                hidden[count++]=*at;
                QqtJiePrinceNative::write(*at,0x18,uint8_t(0));
        }
        void* element=native<Lookup>(0x5dbd54)(static_cast<unsigned char*>(game)+0x4e30,int(y)/40,int(x)/40);
        eligible=eligible||(element&&retryKind(read<uint32_t>(element,4)));
    }
    ~PickupRetryFilter() {
        for(unsigned i=0;i<count;++i)if(read<uint8_t>(hidden[i],0x18)==0)
            QqtJiePrinceNative::write(hidden[i],0x18,uint8_t(1));
        retryGame=previous;
    }
    PickupRetryFilter(const PickupRetryFilter&)=delete;
    PickupRetryFilter& operator=(const PickupRetryFilter&)=delete;
};
inline bool retryPickup(void* game,void* actor,Walk walk) {
    if(!game||!actor||!walk)return false;
    PickupRetryFilter filter(game,actor);
    if(!filter.eligible)return false;
    void* listener[]={nullptr,game};
    walk(listener,nullptr,actor);
    return true;
}
inline bool standingPickup(void* game,void* actor,Walk walk) {
    if(!game||!actor||!walk)return false;
    const float x=read<float>(actor,0x338),y=read<float>(actor,0x33c);
    if(!std::isfinite(x)||!std::isfinite(y)||x<0||y<0||x>=10240||y>=10240)return false;
    const int row=int(y)/40,col=int(x)/40;
    const auto wire=read<uint32_t>(game,0x14),now=read<uint32_t>(game,0x4b48);
    if(pickup.game==game&&pickup.player==actor&&pickup.wire==wire&&pickup.row==row&&pickup.col==col&&
       pickup.checked&&uint32_t(now-pickup.at)<100)return false;
    observeWalk(game,actor);
    if(!retryPickup(game,actor,walk))return false;
    ++pickupChecks;
    return true;
}
inline void tick(void* layer,void* game,bool enabled,Walk walk,bool runContact=true) {
    if(!enabled||!game||read<void*>(layer,0x7d4)!=game||read<int>(game,8)!=1) {
        encounter={};pickup={};return;
    }
    void* rule=read<void*>(game,0x4ea4);
    if(!rule||(read<int>(rule,8)!=1&&read<int>(rule,8)!=2)){encounter={};return;}
    const auto wire=read<uint32_t>(game,0x14);
    if(encounter.game!=game||encounter.wire!=wire)encounter={game,wire};
    void* boss=QqtJiePrinceNative::actor(game,30001);
    const bool known=bossActor(boss);
    if(known)encounter.role=read<uint8_t>(boss,0x394);
    if(!encounter.role)return; // Ordinary PvP has no registered Boss actor.
    void* local=read<void*>(game,0x4b34);
    if(local)standingPickup(game,local,walk); // Victory drops outlive the Boss.
    if(!runContact||!known||!local||local!=read<void*>(game,0x4b40)||QqtJiePrinceNative::hp(boss)<=0)return;
    bool contact=false;
    auto** begin=read<void**>(game,0x264c);auto** end=read<void**>(game,0x2650);
    if(begin&&end&&end>=begin&&end-begin<=256) {
        const float x=read<float>(boss,0x338),y=read<float>(boss,0x33c);
        for(auto** at=begin;at!=end;++at) {
            void* player=*at;
            if(player&&read<uint16_t>(player,0x328)<20000&&
               std::fabs(x-read<float>(player,0x338))<41&&std::fabs(y-read<float>(player,0x33c))<41&&
               QqtJiePrinceNative::actorStatus(player)==5){contact=true;break;}
        }
    }
    if(!contact){encounter.checked=false;return;}
    const auto now=read<uint32_t>(game,0x4b48);
    if(encounter.checked&&uint32_t(now-encounter.contactAt)<100)return;
    encounter.checked=true;encounter.contactAt=now;++contactChecks;
    void* listener[]={nullptr,game};
    native<void (__thiscall*)(void*,void*)>(0x60c148)(listener,boss);
}
} // namespace QqtCompetitiveContacts

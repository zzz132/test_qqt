#pragma once
#include "petrification.h"

namespace QqtPetrificationNative {
template<class T> inline T& Field(void* p,unsigned offset) {return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+offset);}
using NoArgs=void (__thiscall*)(void*);
using Action=void (__thiscall*)(void*,int,int);
using Direction=void (__thiscall*)(void*,int);
using StateID=int (__thiscall*)(void*);
inline NoArgs enter=reinterpret_cast<NoArgs>(0x5c0a9f),recover=reinterpret_cast<NoArgs>(0x5acc39);
inline Action setAction=reinterpret_cast<Action>(0x424a60);
inline Direction setDirection=reinterpret_cast<Direction>(0x424eb0);
inline Direction startSlide=reinterpret_cast<Direction>(0x5c07fe);
inline int Status(void* player) {
    void* control=Field<void*>(player,0x36c);
    void* current=control?Field<void*>(control,4):nullptr;
    if(!current)return -1;
    void** table=Field<void**>(current,0);
    return table&&table[13]?reinterpret_cast<StateID>(table[13])(current):-1;
}
inline bool StoneEligible(int status) {
    // Native 2/3/4 are ordinary stand/move transitions. Bubble/death,
    // rescue/revival and other special states must win over petrification.
    return (status>=2&&status<=4)||status==11;
}
struct Runtime {
    void* actor=nullptr;void* sprite=nullptr;
    uint16_t player=0;uint32_t sequence=0,skippedSequence=0;int direction=0;bool applied=false;
    int x=0,y=0,renderOffsetX=0,renderOffsetY=0;
    bool nativeSlide=false,wasTrapped=false,suppressed=false;
    unsigned char facing=0;int phase=0;uint16_t sample=0;
};
inline std::array<Runtime,QqtPetrification::MaxPlayers> runtime{};
inline uint32_t appliedCount=0,skippedCount=0;
inline void* scene=nullptr;
inline std::string sceneNonce;
inline void* Find(void* game,uint16_t id) {
    auto** begin=Field<void**>(game,0x264c);auto** end=Field<void**>(game,0x2650);
    if(!begin||end<begin||end-begin>256)return nullptr;
    for(auto at=begin;at!=end;++at)if(*at&&Field<uint16_t>(*at,0x328)==id)return *at;
    return nullptr;
}
inline void Release(Runtime& r) {
    // 5C0B08 is a different native state transition, NOT stone recovery.
    // 5ACC39 restores the normal controller and the stand action. Never call
    // it over a death/trap state and thereby revive an eliminated actor.
    if(r.nativeSlide&&r.actor)Field<int>(r.actor,0x3d0)=-5001;
    if(r.applied&&r.actor) {
        const int status=Status(r.actor);
        // Normal control may have been restored before its movement flags and
        // visual action. Complete the native recovery in that case as well.
        const bool ordinary=status==11||status==2||(r.nativeSlide&&StoneEligible(status));
        if(ordinary)recover(r.actor);
        if(ordinary&&r.sprite)setDirection(r.sprite,r.direction);
    }
    r={};
}
inline bool Current(void* layer,void* game) {
    return layer&&game&&Field<void*>(layer,0x7d4)==game && !Field<unsigned char>(layer,0x56f04) &&
        QqtPetrification::Armed(Field<uint32_t>(game,0x14),Field<uint32_t>(game,0x18));
}
inline const Runtime* FrozenRuntime(void* sprite) {
    if(!sprite)return nullptr;
    uint64_t now=0;const auto s=QqtPetrification::Get(now);
    if(s.nonce!=sceneNonce)return nullptr;
    for(const auto& r:runtime)if(r.applied&&r.actor&&r.sprite&&!r.suppressed) {
        // The transform wrapper owns a second drawable, while the original
        // actor and its base sprite still own the petrification state.
        if(r.sprite!=sprite) {
            void* avatar=Field<void*>(r.actor,0x404);
            if(!avatar||Field<void*>(avatar,4)!=sprite)continue;
        }
        const int status=Status(r.actor);
        if(!StoneEligible(status)&&!(r.nativeSlide&&status==5))return nullptr;
        for(const auto& c:s.casts)if(c.player==r.player&&c.sequence==r.sequence&&QqtPetrification::Phase(c,now)>=2)return &r;
        return nullptr;
    }
    return nullptr;
}
inline bool Frozen(void* sprite) {return FrozenRuntime(sprite)!=nullptr;}
inline std::array<void*,201> stoneSprites{};
using Constructor=void (__thiscall*)(void*,unsigned,unsigned);
using Position=void (__thiscall*)(void*,int,int);
inline Constructor stoneConstructor=reinterpret_cast<Constructor>(0x424460);
inline Position stonePosition=reinterpret_cast<Position>(0x424990);
inline bool DrawRoleStone(unsigned role,void* sprite) {
    // Use the role's default cloth, independent of the equipped body.
    void*& copy=stoneSprites[role];
    if(!copy) {
        copy=HeapAlloc(GetProcessHeap(),HEAP_ZERO_MEMORY,0x330);
        if(!copy)return false;
        stoneConstructor(copy,role,0);
        setAction(copy,3,-1);
        setDirection(copy,270);
    }
    void* part=Field<void*>(copy,0x278+13*4);
    void** methods=part?Field<void**>(part,0):nullptr;
    void* clip=part?Field<void*>(part,0x3c+3*4):nullptr;
    if(!methods||!methods[8]||!clip||!Field<void*>(clip,0x10))return false;
    stonePosition(copy,Field<int>(sprite,0x260),Field<int>(sprite,0x264));
    reinterpret_cast<NoArgs>(methods[8])(part);
    return true;
}
inline void DrawStone(void* sprite) {
    const auto* frozen=FrozenRuntime(sprite);
    const unsigned role=Field<unsigned>(frozen?frozen->sprite:sprite,0x258);
    const bool hasStatue=(role>=1&&role<=22&&role!=12&&role!=17)||role==200;
    if(hasStatue&&DrawRoleStone(role,sprite))return;
    if(role!=1)DrawRoleStone(1,sprite);
}
inline bool BlockBubble(void* game,const void* body) {
    if(!game||!body)return false;
    uint16_t id=0;std::memcpy(&id,body,2);
    void* actor=Find(game,id);
    return actor&&Frozen(Field<void*>(actor,0x31c));
}
inline void Tick(void* layer,void* game,bool enabled) {
    if(!enabled||!Current(layer,game)) {
        // Scene pointers may already have been freed. Do not dereference the
        // old runtime after navigation, even if an old snapshot arrives late.
        runtime={};scene=nullptr;sceneNonce.clear();return;
    }
    if(Field<int>(game,8)==2) {
        QqtPetrification::Cancel();
        for(auto& r:runtime) {
            if(r.actor&&Find(game,r.player)==r.actor)Release(r);
            else r={};
        }
        return;
    }
    uint64_t now=0;const auto s=QqtPetrification::Get(now);
    // The native scene RNG changes during play. The server nonce identifies
    // each battle even when the client reuses the same scene address.
    if(scene!=game||sceneNonce!=s.nonce) {
        runtime={};scene=game;sceneNonce=s.nonce;appliedCount=skippedCount=0;
    }
    // Release expired/departed actors before reusing a bounded slot. Snapshot
    // row order can change, so a slot is never an actor identity or seat number.
    for(auto& r:runtime)if(r.player) {
        void* actor=Find(game,r.player);
        if(!actor||(r.actor&&r.actor!=actor)){r={};continue;}
        bool active=false;
        for(const auto& c:s.casts)if(c.player==r.player&&QqtPetrification::Phase(c,now)>=2)active=true;
        if(!active)Release(r);
    }
    for(const auto& item:s.casts) {
        if(!QqtPetrification::HumanPlayer(item.player)||QqtPetrification::Phase(item,now)<2)continue;
        const auto* c=&item;void* actor=Find(game,c->player);
        if(!actor)continue;
        Runtime* slot=nullptr;
        for(auto& r:runtime)if(r.player==c->player){slot=&r;break;}
        if(!slot)for(auto& r:runtime)if(!r.player){r.player=c->player;slot=&r;break;}
        if(!slot)continue;
        auto& r=*slot;
        void* sprite=Field<void*>(actor,0x31c);void* control=Field<void*>(actor,0x36c);
        if(!sprite||!control)continue;
        const int status=Status(actor);
        // A rejected/rescued cast stays suppressed for its entire sequence.
        if(c->nativeSlide&&r.sequence==c->sequence&&r.suppressed)continue;
        if(c->nativeSlide&&status==5&&((r.sequence==c->sequence&&r.applied)||c->trapped)) {
            // Keep the native jelly controller, collision, rescue and death
            // timers intact. Stone is a rendering overlay, not a second life.
            if(r.sequence!=c->sequence) {
                Release(r);r.player=c->player;r.sequence=c->sequence;r.actor=actor;r.sprite=sprite;r.nativeSlide=true;
                r.direction=Field<int>(sprite,0x26c);++appliedCount;
            }
            r.applied=true;r.wasTrapped=true;continue;
        }
        if(c->nativeSlide&&r.sequence==c->sequence&&r.wasTrapped) {
            if(status!=5){r.suppressed=true;r.applied=false;}
            continue; // Native rescue wins even before the next server snapshot.
        }
        if(!StoneEligible(status)){
            const auto skipped=r.skippedSequence;
            r={};r.player=c->player;r.skippedSequence=c->sequence;
            if(c->nativeSlide){r.sequence=c->sequence;r.suppressed=true;}
            if(skipped!=c->sequence)++skippedCount;
            continue;
        }
        if(r.sequence!=c->sequence) {
            const auto skipped=r.skippedSequence;
            Release(r);r.player=c->player;r.skippedSequence=skipped;r.actor=actor;r.sprite=sprite;r.sequence=c->sequence;r.direction=Field<int>(sprite,0x26c);++appliedCount;
            // Latch before enter() mutates the actor. Unconfirmed server
            // coordinates are a spawn/trajectory origin, not a freeze point.
            // Freeze reports use simulation coordinates, like GAME_BEGIN
            // and native movement. The sprite carries a draw offset (retail
            // characters normally +10,+30); feeding that back into the actor
            // shifts the collision position and can strand it below the map.
            r.x=int(Field<float>(actor,0x338));r.y=int(Field<float>(actor,0x33c));
            r.renderOffsetX=Field<int>(sprite,0x260)-r.x;
            r.renderOffsetY=Field<int>(sprite,0x264)-r.y;
            r.nativeSlide=c->nativeSlide;r.facing=Field<unsigned char>(actor,0x3b4);
        }
        if(c->nativeSlide&&c->trapped)continue; // Trap notification may lead its native event.
        if(c->positionConfirmed) {r.x=c->x;r.y=c->y;}
        if(c->nativeSlide&&c->directionConfirmed)r.facing=c->direction;
        const int phase=QqtPetrification::Phase(*c,now);
        if(c->nativeSlide&&phase==3) {
            if(r.phase!=3) {
                if(!r.phase&&c->positionConfirmed) {
                    // Rehydrate a late/reconnected target or observer from
                    // the last confirmed simulation sample, not its new spawn.
                    const int x=c->slideElapsed?c->slideX:c->x,y=c->slideElapsed?c->slideY:c->y;
                    Field<float>(actor,0x338)=float(x);Field<float>(actor,0x33c)=float(y);
                    Field<int>(sprite,0x260)=x+r.renderOffsetX;Field<int>(sprite,0x264)=y+r.renderOffsetY;
                    r.sample=c->slideElapsed;
                }
                // Only this authenticated phase transition may initialize
                // movement. Ordinary direction inputs see the stone action
                // guard (0x3b7=10) and cannot steer it.
                Field<unsigned char>(actor,0x3b7)=1;
                Field<unsigned char>(actor,0x3b4)=r.facing;
                startSlide(control,r.facing);
                r.phase=3;
            }
            r.applied=true;
            Field<unsigned char>(actor,0x3b4)=r.facing;
            Field<unsigned char>(actor,0x3b5)=r.facing;Field<unsigned char>(actor,0x3b6)=r.facing;
            Field<unsigned char>(actor,0x3b7)=10;
            Field<uint32_t>(actor,0x3d0)=uint32_t(c->end-now);
            Field<uint32_t>(control,8)=uint32_t(now-c->start-10000);
            // Apply each authoritative sample once, only to observers. Never
            // rewind the target with its own round-trip or reset a wall stop.
            void* local=Field<void*>(game,0x4b38);if(!local)local=Field<void*>(game,0x4b34);
            if(actor!=local&&c->slideElapsed>r.sample) {
                Field<float>(actor,0x338)=float(c->slideX);Field<float>(actor,0x33c)=float(c->slideY);
                Field<int>(sprite,0x260)=c->slideX+r.renderOffsetX;Field<int>(sprite,0x264)=c->slideY+r.renderOffsetY;
                r.sample=c->slideElapsed;
            }
            if(Field<int>(sprite,0x268)!=3)setAction(sprite,3,-1);
            continue;
        }
        if(Status(actor)!=11)enter(control);
        r.phase=2;
        r.applied=true;
        // Hold both simulation and visible position; no peer interpolation
        // may turn a frozen statue into a sliding crying character.
        Field<float>(actor,0x338)=float(r.x);Field<float>(actor,0x33c)=float(r.y);
        Field<int>(sprite,0x260)=r.x+r.renderOffsetX;Field<int>(sprite,0x264)=r.y+r.renderOffsetY;
        Field<uint32_t>(control,8)=0;
        Field<uint32_t>(actor,0x3d0)=uint32_t(c->end-now);
        if(Field<int>(sprite,0x268)!=3)setAction(sprite,3,-1);
    }
}
inline std::string FreezeReport(void* layer,void* game,bool enabled) {
    if(!enabled||!Current(layer,game)||Field<int>(game,8)!=1)return {};
    void* local=Field<void*>(game,0x4b38);if(!local)local=Field<void*>(game,0x4b34);
    if(!local)return {};
    const uint16_t id=Field<uint16_t>(local,0x328);
    if(!QqtPetrification::HumanPlayer(id))return {};
    uint64_t now=0;const auto s=QqtPetrification::Get(now);
    for(const auto& r:runtime)if(r.player==id&&r.actor==local&&r.applied&&!r.wasTrapped&&!r.suppressed) {
        for(const auto& c:s.casts)if(c.player==id&&!c.positionConfirmed&&c.sequence==r.sequence&&QqtPetrification::Phase(c,now)==2&&now<c.start+1400) {
            return "/qqt petrify freeze "+s.nonce+" "+std::to_string(s.game)+" "+std::to_string(s.map)+" "+std::to_string(c.sequence)+" "+std::to_string(r.x)+" "+std::to_string(r.y)+(c.nativeSlide?" "+std::to_string(r.facing):"");
        }
    }
    return {};
}
inline std::string SlideReport(void* layer,void* game,bool enabled) {
    if(!enabled||!Current(layer,game)||Field<int>(game,8)!=1)return {};
    void* local=Field<void*>(game,0x4b38);if(!local)local=Field<void*>(game,0x4b34);
    uint64_t now=0;const auto s=QqtPetrification::Get(now);
    for(const auto& r:runtime)if(r.actor==local&&r.applied&&!r.wasTrapped&&!r.suppressed&&StoneEligible(Status(local))) {
        for(const auto& c:s.casts)if(c.nativeSlide&&c.sequence==r.sequence&&c.player==r.player&&QqtPetrification::Phase(c,now)==3) {
            return "/qqt petrify slide "+s.nonce+" "+std::to_string(s.game)+" "+std::to_string(s.map)+" "+std::to_string(c.sequence)+" "+std::to_string(now-c.start-10000)+" "+std::to_string(int(Field<float>(local,0x338)))+" "+std::to_string(int(Field<float>(local,0x33c)));
        }
    }
    return {};
}
inline void Cancel(void* layer,void* game,bool enabled) {
    if(enabled&&Current(layer,game)) {
        QqtPetrification::Cancel();
        for(auto& r:runtime) {
            if(r.actor&&Find(game,r.player)==r.actor)Release(r);
            else r={};
        }
    }
}
inline std::string View(void* layer,void* game,bool enabled) {
    if(!enabled||!Current(layer,game)||Field<int>(game,8)==2)return {};
    uint64_t now=0;auto s=QqtPetrification::Get(now);std::string text;
    for(const auto& c:s.casts) {
        const int phase=QqtPetrification::Phase(c,now);if(!phase)continue;
        void* p=Find(game,c.player);void* sprite=p?Field<void*>(p,0x31c):nullptr;
        if(!sprite)continue;
        const uint64_t remaining=(phase==1?c.start:c.end)-now;
        if(!text.empty())text+='|';
        text+=std::to_string(c.player)+","+std::to_string(phase)+","+std::to_string((remaining+999)/1000)+","+
            std::to_string(Field<int>(sprite,0x260))+","+std::to_string(Field<int>(sprite,0x264));
    }
    return text;
}
} // namespace QqtPetrificationNative

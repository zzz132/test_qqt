#pragma once
#include "team_steps.h"

// Shared ordinary adapters used by BOTH module variants. No renderer, reward
// hook, new native detour or socket is involved. Caller supplies the supported
// layer/scene and the original scene object lookup's x86 ABI.
namespace QqtTeamStepsNative {
template<class T> inline T Read(const void* p,unsigned offset) {
    T value{};std::memcpy(&value,static_cast<const unsigned char*>(p)+offset,sizeof(value));return value;
}
using Lookup=void* (__thiscall*)(void*,uint16_t);
inline bool Current(void* layer,void* game,bool enabled) {
    return enabled && layer && game && QqtTeamSteps::Armed() &&
        Read<void*>(layer,0x7d4)==game && !Read<unsigned char>(layer,0x56f04);
}
inline void Sample(void* layer,void* game,bool enabled) {
    if (!Current(layer,game,enabled)) return;
    // CGame ctor 5C8253 copies GAME_BEGIN to +14; +10 is GetTickCount.
    // +4b38 is the native sender actor; +4b34 can be a view/host actor.
    void* player=Read<void*>(game,0x4b38);
    const uint32_t wire=Read<uint32_t>(game,0x14),map=Read<uint32_t>(game,0x18),tick=Read<uint32_t>(game,0x4b48);
    if (!player) {QqtTeamSteps::Sample(reinterpret_cast<uintptr_t>(game),0,wire,map,0,tick,0,0);return;}
    QqtTeamSteps::Sample(reinterpret_cast<uintptr_t>(game),reinterpret_cast<uintptr_t>(player),wire,map,
        Read<uint16_t>(player,0x328),tick,Read<float>(player,0x338),Read<float>(player,0x33c));
}
inline void Death(void* layer,void* scene,bool enabled,int schema,const void* body,Lookup lookup) {
    if (schema!=0x0fa7 || !body || !lookup || !Current(layer,scene,enabled)) return;
    // Original 60663E reads object +0; 60669A reads ClientTime +2. These are
    // already decoded TDR host-order fields, not the network-endian body.
    const uint16_t boss=Read<uint16_t>(body,0);const uint32_t at=Read<uint32_t>(body,2);
    if (boss<20000) return;
    void* object=lookup(static_cast<unsigned char*>(scene)+0x1310,boss);
    if (!object || Read<uint16_t>(object,0x328)!=boss) return; // absent is Unknown
    Sample(layer,scene,enabled);
    QqtTeamSteps::DeathAt(Read<uint32_t>(scene,0x14),Read<uint32_t>(scene,0x18),boss,at);
}
}

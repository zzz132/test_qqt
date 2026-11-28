#pragma once
#include <windows.h>
#include <cstdint>
#include <cstring>
#include <cstdio>
#include <string>
#include <vector>
#include "feature_commands.h"

namespace QqtAdventureRegions {
// Withdrawn by the user on 2026-10-23. Keep legacy callers/notice filtering
// compatible, but no runtime entry may send, accept or apply region repair.
inline constexpr bool synchronizationEnabled = false;
constexpr uint32_t maximumRegions = 64;
// Whole ordinary Client.exe function, including both map-bound getter calls.
// A changed function is unsupported; this never relaxes QQTPPP admission.
inline constexpr unsigned char advanceSignature[]={
    0x57,0x8b,0xf9,0x33,0xd2,0x8b,0x4f,0x0c,0x3b,0xca,0x75,0x04,0x33,0xc0,0xeb,0x08,
    0x8b,0x47,0x10,0x2b,0xc1,0xc1,0xf8,0x04,0x8b,0x4f,0x04,0x48,0x3b,0xc8,0x73,0x21,
    0x3b,0xca,0x7c,0x1d,0x56,0x8d,0x71,0x01,0x89,0x77,0x04,0x88,0x97,0xa4,0x00,0x00,
    0x00,0xc1,0xe6,0x04,0x03,0x77,0x0c,0x83,0xc7,0x20,0xa5,0xa5,0xa5,0xa5,0x5e,0x5f,
    0xc3,0xc6,0x87,0xa4,0x00,0x00,0x00,0x01,0x89,0x57,0x20,0x89,0x57,0x24,0xe8,0x21,
    0xb7,0xfd,0xff,0x89,0x47,0x28,0xe8,0x1f,0xb7,0xfd,0xff,0x89,0x47,0x2c,0x5f,0xc3,
};
struct State {
    uint32_t stable=0, wire=0, map=0, host=0, player=0, count=0, cleared=0;
};
inline SRWLOCK stateLock=SRWLOCK_INIT;
inline State state;
inline bool installed=false;
inline bool Number(const std::string& text,uint32_t& value) {
    if(text.empty() || text.size()>10) return false;
    uint64_t n=0;
    for(char c:text) {if(c<'0'||c>'9')return false;n=n*10+unsigned(c-'0');if(n>UINT32_MAX)return false;}
    value=uint32_t(n);return true;
}
// Called exclusively from the authenticated source=0, identity=0x4000
// notice receiver. No player chat, Python evaluation or raw peer packet path.
inline bool Control(const std::string& text) {
    if(!synchronizationEnabled)return false;
    std::vector<std::string> fields;size_t from=0;
    do {auto end=text.find('|',from);fields.push_back(text.substr(from,end-from));if(end==std::string::npos)break;from=end+1;}while(fields.size()<10);
    State next;
    uint32_t* values[]={&next.stable,&next.wire,&next.map,&next.host,&next.player,&next.count,&next.cleared};
    if(fields.size()!=9 || fields[0]!="QQT_REGION" || fields[1]!="1")return false;
    for(size_t i=0;i<7;++i)if(!Number(fields[i+2],*values[i]))return false;
    if(!next.stable || !next.wire || !next.map || !next.host || next.host>8 ||
       !next.player || next.player>8 || !next.count || next.count>maximumRegions || next.cleared>next.count)return false;
    AcquireSRWLockExclusive(&stateLock);
    // TCP preserves server notice order, but retain a monotone cursor even
    // if a delayed producer queued an older snapshot of this same stage.
    if(state.stable==next.stable && state.wire==next.wire && state.map==next.map && state.count==next.count && state.cleared>next.cleared)
        next.cleared=state.cleared;
    state=next;ReleaseSRWLockExclusive(&stateLock);return true;
}
inline State Get() {AcquireSRWLockShared(&stateLock);auto s=state;ReleaseSRWLockShared(&stateLock);return s;}

inline bool Readable(const void* p,size_t size) {
    const uintptr_t start=reinterpret_cast<uintptr_t>(p);
    if(!start || size>UINTPTR_MAX-start)return false;
    for(uintptr_t at=start;at<start+size;) {
        MEMORY_BASIC_INFORMATION info{};
        if(!VirtualQuery(reinterpret_cast<void*>(at),&info,sizeof(info)) || info.State!=MEM_COMMIT ||
           (info.Protect&(PAGE_GUARD|PAGE_NOACCESS)))return false;
        const DWORD access=info.Protect&0xff;
        if(access!=PAGE_READONLY && access!=PAGE_READWRITE && access!=PAGE_WRITECOPY &&
           access!=PAGE_EXECUTE_READ && access!=PAGE_EXECUTE_READWRITE && access!=PAGE_EXECUTE_WRITECOPY)return false;
        const uintptr_t next=reinterpret_cast<uintptr_t>(info.BaseAddress)+info.RegionSize;
        if(next<=at)return false;
        at=next;
    }
    return true;
}
template<class T> inline T Read(const void* object,size_t offset) {
    T value{};std::memcpy(&value,static_cast<const unsigned char*>(object)+offset,sizeof(value));return value;
}
struct Cursor {uint32_t count=0,cleared=0;};
inline bool Inspect(const void* manager,Cursor& cursor) {
    if(!Readable(manager,0xa8))return false;
    const uintptr_t begin=Read<uintptr_t>(manager,0x0c),end=Read<uintptr_t>(manager,0x10);
    const int index=Read<int>(manager,4);
    const unsigned all=Read<unsigned char>(manager,0xa4);
    if(!begin || end<=begin || (end-begin)%16 || (end-begin)/16>maximumRegions ||
       index<0 || uint32_t(index)>=(end-begin)/16 || all>1 || !Readable(reinterpret_cast<void*>(begin),end-begin))return false;
    cursor.count=uint32_t((end-begin)/16);
    if(all && uint32_t(index)!=cursor.count-1)return false;
    cursor.cleared=all?cursor.count:uint32_t(index);return true;
}
using NativeAdvance=void (__thiscall*)(void*);
using Advance=void (*)(void*);
inline void AdvanceNative(void* manager) {reinterpret_cast<NativeAdvance>(0x5e801b)(manager);}
// Run on the UI/scene thread only. The original 5E801B increments the cursor,
// copies the next field rectangle, and on the last field opens the map bounds.
// It does not kill NPCs, modify HP, grant drops or complete NEXT_MAP.
inline bool Reconcile(void* manager,uint32_t count,uint32_t target,Advance advance) {
    Cursor cursor;
    if(!advance || !Inspect(manager,cursor) || cursor.count!=count || target>count)return false;
    for(uint32_t steps=0;cursor.cleared<target && steps<maximumRegions;++steps) {
        const auto before=cursor.cleared;
        advance(manager);
        if(!Inspect(manager,cursor) || cursor.count!=count || cursor.cleared!=before+1)return false;
    }
    return cursor.cleared>=target;
}

struct Runtime {
    uintptr_t game=0,manager=0;
    uint32_t epoch=0,wire=0,map=0,lastSync=0,lastUnlock=0,lastApplied=0,ackStable=0,ackCleared=0;
    bool syncSent=false,unlockSent=false,appliedSent=false;
};
inline Runtime runtime;
using Send=bool (*)(int,const char*);
inline void Tick(void* layer,void* game,bool enabled,uint32_t now,Send send=QqtFeatureCommands::Send,
                 Advance advance=AdvanceNative) {
    if(!synchronizationEnabled) {runtime={};return;}
    if(!enabled || !send || !Readable(layer,0x56f05) || !Readable(game,0x4ea8) ||
       Read<void*>(layer,0x7d4)!=game || Read<unsigned char>(layer,0x56f04) || Read<int>(game,8)!=1) {runtime={};return;}
    void* rule=Read<void*>(game,0x4ea4);
    void* world=static_cast<unsigned char*>(game)+0x1310;
    if(!Readable(rule,12) || Read<uintptr_t>(rule,0)!=0x7a429c || Read<void*>(rule,4)!=game || Read<int>(rule,8)!=12 ||
       !Readable(world,0x3b84)) {runtime={};return;}
    void* manager=Read<void*>(world,0x3b80);
    void* player=Read<void*>(game,0x4b38);
    Cursor cursor;
    if(!Readable(player,0x32a) || !Inspect(manager,cursor) || Read<void*>(manager,0x1c)!=world) {runtime={};return;}
    const uint32_t wire=Read<uint32_t>(game,0x14),map=Read<uint32_t>(game,0x18),epoch=Read<uint32_t>(game,0x10);
    const unsigned mine=Read<uint16_t>(player,0x328);
    if(!wire || !map || !mine || mine>8) {runtime={};return;}
    if(runtime.game!=reinterpret_cast<uintptr_t>(game) || runtime.manager!=reinterpret_cast<uintptr_t>(manager) ||
       runtime.epoch!=epoch || runtime.wire!=wire || runtime.map!=map) {
        runtime={};runtime.game=reinterpret_cast<uintptr_t>(game);runtime.manager=reinterpret_cast<uintptr_t>(manager);
        runtime.epoch=epoch;runtime.wire=wire;runtime.map=map;
    }
    char command[180]{};
    if(!runtime.syncSent || uint32_t(now-runtime.lastSync)>=2000) {
        std::snprintf(command,sizeof(command),"/qqt pve-region sync 1 %u %u",wire,map);
        send(1,command);runtime.syncSent=true;runtime.lastSync=now;
    }
    const auto s=Get();
    if(s.wire!=wire || s.map!=map || s.player!=mine || s.count!=cursor.count)return;
    // The elected replacement may itself have missed the former host's
    // notice. Repair the server-confirmed cursor before taking over reports.
    if(!Reconcile(manager,s.count,s.cleared,advance) || !Inspect(manager,cursor))return;
    if(s.host==mine && cursor.cleared>s.cleared) {
        // A transport return only schedules a retry; only a server snapshot
        // acknowledging the cursor stops retransmission.
        if(!runtime.unlockSent || uint32_t(now-runtime.lastUnlock)>=1000) {
            std::snprintf(command,sizeof(command),"/qqt pve-region unlock %u %u %u %u %u %u",s.stable,wire,map,s.host,s.count,cursor.cleared);
            send(1,command);runtime.unlockSent=true;runtime.lastUnlock=now;
        }
        return;
    }
    // Report application only after re-reading the native cursor. A stale,
    // duplicate or already-ahead notification never repeats native effects.
    if(s.cleared && (runtime.ackStable!=s.stable || runtime.ackCleared<s.cleared) &&
       (!runtime.appliedSent || uint32_t(now-runtime.lastApplied)>=1000)) {
        std::snprintf(command,sizeof(command),"/qqt pve-region applied %u %u %u %u %u %u",s.stable,wire,map,s.host,s.count,s.cleared);
        if(send(1,command)) {runtime.ackStable=s.stable;runtime.ackCleared=s.cleared;}
        runtime.appliedSent=true;runtime.lastApplied=now;
    }
}

inline bool Install() {
    if(!synchronizationEnabled)return false;
    if(installed)return true;
    constexpr unsigned char getters[]={0xa1,0x38,0x49,0x7f,0,0xc3,0xa1,0x3c,0x49,0x7f,0,0xc3};
    if(!Readable(reinterpret_cast<void*>(0x5e801b),sizeof(advanceSignature)) ||
       !Readable(reinterpret_cast<void*>(0x5c378f),sizeof(getters)) ||
       std::memcmp(reinterpret_cast<void*>(0x5e801b),advanceSignature,sizeof(advanceSignature)) ||
       std::memcmp(reinterpret_cast<void*>(0x5c378f),getters,sizeof(getters)))return false;
    installed=true;return true;
}
} // namespace QqtAdventureRegions

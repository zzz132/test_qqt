#pragma once
#include "team_steps.h"

namespace QqtMatchStart {
inline SRWLOCK lock=SRWLOCK_INIT;
struct State {std::string nonce;uint32_t game=0,map=0;char phase=0;};
inline State state;
inline bool installed=false;
inline bool Control(const std::string& text) {
    if(text.compare(0,11,"QQT_START1|")!=0)return false;
    const auto f=QqtTeamSteps::Split(text,'|');uint32_t game=0,map=0;
    if(f.size()!=5||f[1].size()!=1||f[2].size()!=32||!QqtTeamSteps::Number(f[3],game)||!game||!QqtTeamSteps::Number(f[4],map)||!map)return true;
    for(char c:f[2])if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')))return true;
    const char kind=f[1][0];
    if(kind!='A'&&kind!='K'&&kind!='R'&&kind!='C')return true;
    AcquireSRWLockExclusive(&lock);
    if(kind=='A'&&state.nonce!=f[2])state={f[2],game,map,'A'};
    else if(state.nonce==f[2]&&state.game==game&&state.map==map&&state.phase!='R'&&state.phase!='C'&&kind!='A')state.phase=kind;
    ReleaseSRWLockExclusive(&lock);return true;
}
inline State Get(){AcquireSRWLockShared(&lock);const auto s=state;ReleaseSRWLockShared(&lock);return s;}
inline void Reset(){AcquireSRWLockExclusive(&lock);state={};ReleaseSRWLockExclusive(&lock);}
template<class T> inline T& Field(void* p,unsigned o){return *reinterpret_cast<T*>(static_cast<unsigned char*>(p)+o);}
inline bool Matches(const State& s,void* game){return game&&s.game&&Field<uint32_t>(game,0x14)==s.game&&Field<uint32_t>(game,0x18)==s.map;}
inline bool Hold(void* game,DWORD now=GetTickCount()) {
    static void* held=nullptr;static DWORD last=0;
    const auto s=Get();
    if(!Matches(s,game)||Field<int>(game,8)!=1||!Field<void*>(game,0x4b34)||(s.phase!='A'&&s.phase!='K')){held=nullptr;last=0;return false;}
    if(held==game)Field<DWORD>(game,0x10)+=now-last;
    held=game;last=now;return true;
}
using BeginHandler=int (__thiscall*)(void*,const void*);
inline BeginHandler originalBegin=reinterpret_cast<BeginHandler>(0x5a2089);
inline bool AcceptBegin(void* layer,const void* data) {
    if(!layer||!data)return true;
    const auto s=Get();
    const auto* bytes=static_cast<const unsigned char*>(data);uint32_t game=0,map=0;
    std::memcpy(&game,bytes,4);std::memcpy(&map,bytes+4,4);
    if(s.game!=game||s.map!=map||s.nonce.empty())return true;
    // CMessageLayer::NotifyGameBegin (verified vtable slot 7A1A80) receives
    // decoded GAME_BEGIN_DATA. A delayed 'waiting' report may race the first
    // successful constructor: never execute that constructor twice.
    return s.phase!='C'&&!Matches(s,Field<void*>(layer,0x7d4));
}
inline int __fastcall Begin(void* layer,void*,const void* data) {
    return AcceptBegin(layer,data)?originalBegin(layer,data):0;
}
inline std::string Poll(void* game,bool inGame) {
    const auto s=Get();
    if(!s.game||s.phase=='R')return {};
    if(s.phase=='C')return "cancel "+s.nonce;
    std::string kind;
    if(Matches(s,game)) {
        // Never ask to replay GAME_BEGIN while the native constructor has
        // already run, even if Python's screen switch is still in flight.
        if(!inGame||Field<int>(game,8)!=1||!Field<void*>(game,0x4b34))return {};
        kind=s.phase=='K'?"commit":"loaded";
    } else {if(inGame)return {};kind="waiting";}
    return "/qqt match-start "+kind+" "+s.nonce+" "+std::to_string(s.game)+" "+std::to_string(s.map);
}
}

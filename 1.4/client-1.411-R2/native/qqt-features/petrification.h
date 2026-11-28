#pragma once
#include "team_steps.h"

// Only the authenticated SourceUIN=0/Identity=0x4000 receiver may call
// Control. Network callbacks copy data; all actor changes happen on Tick.
namespace QqtPetrification {
// Actor identities are allocated across online sessions, independently of
// the eight seats in one room. Keep the human boundary in sync with player_id.go.
constexpr size_t MaxPlayers=8;
inline bool HumanPlayer(uint32_t id) {return id>0&&id<20000;}
struct Cast {
    uint32_t sequence=0; uint16_t player=0,boss=0,x=0,y=0;
    uint64_t start=0,end=0;
    bool positionConfirmed=false;
    bool nativeSlide=false,directionConfirmed=false,trapped=false;
    uint16_t slideElapsed=0,slideX=0,slideY=0;unsigned char direction=0;
};
struct State {
    std::string nonce; uint32_t game=0,map=0;
    uint64_t snapshot=0; uint32_t snapshots=0; bool cancelled=false;std::array<Cast,MaxPlayers> casts{};
};
inline SRWLOCK lock=SRWLOCK_INIT;
inline State state;
inline uint64_t serverClock=0;
inline DWORD localClock=0,bestRTT=UINT32_MAX,syncEcho=0;
inline bool syncPending=false,clockReady=false;
inline bool Number64(const std::string& text,uint64_t& n) {
    if(text.empty() || text.size()>15)return false;
    n=0;for(char c:text){if(c<'0'||c>'9')return false;n=n*10+unsigned(c-'0');}
    return true;
}
inline uint64_t NowLocked(DWORD tick) {
    const int32_t delta=static_cast<int32_t>(tick-localClock);
    return delta>=0?serverClock+uint32_t(delta):serverClock-uint32_t(-int64_t(delta));
}
inline State Get(uint64_t& now,DWORD tick=GetTickCount()) {
    AcquireSRWLockShared(&lock);auto copy=state;
    now=serverClock?NowLocked(tick):state.snapshot;
    ReleaseSRWLockShared(&lock);return copy;
}
inline std::string Sync(DWORD tick=GetTickCount()) {
    AcquireSRWLockExclusive(&lock);syncEcho=tick;syncPending=true;
    ReleaseSRWLockExclusive(&lock);
    return "/qqt petrify sync "+std::to_string(tick)+" 3";
}
inline bool Control(const std::string& text,DWORD tick=GetTickCount()) {
    if(text.compare(0,12,"QQT_PETRIFY|")!=0)return false;
    if(text.size()>900)return true;
    const auto f=QqtTeamSteps::Split(text,'|');
    if(f.size()==4 && f[1]=="S") {
        uint32_t echo=0;uint64_t server=0;
        if(!QqtTeamSteps::Number(f[2],echo)||!Number64(f[3],server))return true;
        AcquireSRWLockExclusive(&lock);
        const DWORD rtt=tick-echo;
        if(syncPending && echo==syncEcho && rtt<=5000) {
            syncPending=false;
            if(!clockReady || rtt<=bestRTT) {
                const uint64_t estimate=server+rtt/2;
                const uint64_t previous=serverClock?NowLocked(tick):0;
                clockReady=true;bestRTT=rtt;serverClock=std::max(previous,estimate);localClock=tick;
            }
        }
        ReleaseSRWLockExclusive(&lock);return true;
    }
    if(f.size()<5 || (f[1]!="A" && f[1]!="F" && f[1]!="F2" && f[1]!="F3"))return true;
    uint32_t wire=0,map=0;
    if(f[2].size()!=32 || !QqtTeamSteps::Number(f[3],wire)||!wire || !QqtTeamSteps::Number(f[4],map)||!map)return true;
    for(char c:f[2])if(!((c>='0'&&c<='9')||(c>='a'&&c<='f')))return true;
    if(f[1]=="A") {
        if(f.size()!=5)return true;
        AcquireSRWLockExclusive(&lock);
        if(state.nonce!=f[2]) { state={};state.nonce=f[2];state.game=wire;state.map=map; }
        ReleaseSRWLockExclusive(&lock);return true;
    }
    if(f.size()<6 || f.size()>14)return true;
    State next;next.nonce=f[2];next.game=wire;next.map=map;
    if(!Number64(f[5],next.snapshot))return true;
    for(size_t i=6;i<f.size();++i) {
        auto row=QqtTeamSteps::Split(f[i],',');
        uint32_t seq=0,id=0,boss=0,x=0,y=0;Cast c;
        const bool v3=f[1]=="F3",v2=f[1]=="F2"||v3;
        if(v3 ? row.size()!=11 : v2 ? row.size()!=7 : (row.size()!=6 && row.size()!=7))return true;
        if(!Number64(row[3],c.start))return true;
        c.nativeSlide=v3;c.end=c.start+(v3?20000:5000);
        const unsigned xy=v2||row.size()==6?4:5;
        uint32_t confirmed=0;
        if(!QqtTeamSteps::Number(row[0],seq)||!seq ||
           !QqtTeamSteps::Number(row[1],id)||!HumanPlayer(id) ||
           !QqtTeamSteps::Number(row[2],boss)||boss<20000||boss>65535 ||
           (!v2&&row.size()==7&&(!Number64(row[4],c.end)||c.end<c.start||c.end-c.start!=5000)) ||
           (v2&&(!QqtTeamSteps::Number(row[6],confirmed)||confirmed>(v3?7u:1u))) ||
           !QqtTeamSteps::Number(row[xy],x)||x>=1600||!QqtTeamSteps::Number(row[xy+1],y)||y>=1600)return true;
        for(const auto& old:next.casts)if(old.player==id || old.sequence==seq)return true;
        c.sequence=seq;c.player=uint16_t(id);c.boss=uint16_t(boss);c.x=uint16_t(x);c.y=uint16_t(y);
        c.positionConfirmed=(confirmed&1)!=0;
        if(v3) {
            uint32_t direction=0,elapsed=0,sx=0,sy=0;
            if(!QqtTeamSteps::Number(row[7],direction)||direction>3 ||
               !QqtTeamSteps::Number(row[8],elapsed)||elapsed>10000 ||
               !QqtTeamSteps::Number(row[9],sx)||sx>=1600 || !QqtTeamSteps::Number(row[10],sy)||sy>=1600 ||
               ((confirmed&2)&&!c.positionConfirmed) || (elapsed&&(!(confirmed&2)||next.snapshot<c.start+10000||next.snapshot+250<c.start+10000+elapsed)))return true;
            c.direction=static_cast<unsigned char>(direction);c.directionConfirmed=(confirmed&2)!=0;c.trapped=(confirmed&4)!=0;
            c.slideElapsed=uint16_t(elapsed);c.slideX=uint16_t(sx);c.slideY=uint16_t(sy);
        }
        next.casts[i-6]=c;
    }
    AcquireSRWLockExclusive(&lock);
    if(!state.cancelled && state.nonce==next.nonce && state.game==wire && state.map==map && next.snapshot>state.snapshot) {
        next.snapshots=state.snapshots+1;state=next;
        // A fresh connection may receive ARM before its clock round-trip.
        // Seed once; the next measured synchronization replaces this anchor.
        if(!clockReady){
            const uint64_t previous=serverClock?NowLocked(tick):0;
            serverClock=std::max(previous,next.snapshot);localClock=tick;
        }
    }
    ReleaseSRWLockExclusive(&lock);return true;
}
inline bool Armed(uint32_t game,uint32_t map) {
    AcquireSRWLockShared(&lock);const bool yes=state.game==game && state.map==map && !state.nonce.empty();ReleaseSRWLockShared(&lock);return yes;
}
inline void Cancel() {AcquireSRWLockExclusive(&lock);state.casts={};state.cancelled=true;ReleaseSRWLockExclusive(&lock);}
inline void Reset() {
    AcquireSRWLockExclusive(&lock);state={};serverClock=0;localClock=bestRTT=syncEcho=0;
    bestRTT=UINT32_MAX;clockReady=syncPending=false;ReleaseSRWLockExclusive(&lock);
}
inline int Phase(const Cast& c,uint64_t now) {
    return !c.sequence || now>=c.end?0:now<c.start?1:c.nativeSlide&&now>=c.start+10000?3:2;
}
} // namespace QqtPetrification

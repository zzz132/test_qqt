#pragma once
#include <windows.h>
#include <algorithm>
#include <array>
#include <cmath>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

// Local simulation coordinates, not sprite/prediction coordinates or intended
// movement endpoints. One logical cell is 40 pixels, independently of HD scale.
// This is a gameplay-policy measurement, NOT a proof of an untampered client.
namespace QqtTeamSteps {
constexpr uint32_t CellQ = 40 * 1024, ThresholdQ = 5 * CellQ;
struct Cut {
    bool used=false, valid=false;
    uint16_t boss=0, player=0;
    uint32_t death=0, distance=0, samples=0, first=0, last=0;
};
struct Counter {
    std::string nonce;
    uint32_t stable=0, stage=0, map=0;
    std::vector<uint16_t> bosses;
    uintptr_t game=0, actor=0;
    uint16_t player=0;
    bool started=false, valid=true;
    uint32_t samples=0, first=0, last=0;
    double x=0,y=0,distance=0;
    std::array<Cut,32> cuts{};
    bool Arm(const std::string& n,uint32_t g,uint32_t s,uint32_t m,const std::vector<uint16_t>& ids) {
        if(n.size()!=32 || !g || !s || !m || ids.empty() || ids.size()>16) return false;
        for(char c:n) if(!((c>='0'&&c<='9')||(c>='a'&&c<='f'))) return false;
        for(auto id:ids) if(id<20000) return false;
        if(nonce==n) return stable==g && stage==s && map==m && bosses==ids;
        *this=Counter{};nonce=n;stable=g;stage=s;map=m;bosses=ids;return true;
    }
    void Sample(uintptr_t owner,uintptr_t human,uint32_t wire,uint32_t mapID,
                uint16_t id,uint32_t tick,double px,double py) {
        if(nonce.empty() || wire!=stage || mapID!=map) return;
        if(!human && !started) return; // scene is still creating the local player
        if(!owner || !human || !id || id>=20000 || !std::isfinite(px) || !std::isfinite(py) ||
           px<0 || py<0 || px>4096 || py>4096) {valid=false;return;}
        if(!started) {
            // Arming or first seeing the player after simulation began cannot
            // establish a zero prefix. Retain an Unknown result for this stage.
            started=true;game=owner;actor=human;player=id;first=last=tick;x=px;y=py;samples=1;
            if(tick!=0) valid=false;
            return;
        }
        if(game!=owner || actor!=human || player!=id || tick<last || tick-last>100) valid=false;
        // Grid travel counts both legs of a turn/return; never use net offset.
        // Saturating once this player alone reached five cells cannot create a
        // below-threshold result and bounds both arithmetic and report size.
        distance=std::min<double>(200.0,distance+std::abs(px-x)+std::abs(py-y));
        x=px;y=py;last=tick;if(samples!=UINT32_MAX) ++samples;
    }
    void Death(uint16_t boss,uint32_t death) {
        if(nonce.empty() || std::find(bosses.begin(),bosses.end(),boss)==bosses.end()) return;
        for(const auto& c:cuts) if(c.used && c.boss==boss && c.death==death) return;
        for(auto& c:cuts) if(!c.used) {
            // Round UP only at the cut: fractional player paths are summed by
            // the server before comparing; exactly five cells must pass.
            c={true,valid&&started&&samples>0,boss,player,death,
               static_cast<uint32_t>(std::ceil(distance*1024.0)),samples,first,last};return;
        }
        valid=false; // no eviction/reuse of an old cut as a new zero counter
    }
    std::string Report(const std::string& n,uint16_t boss,uint32_t death) const {
        if(n!=nonce) return {};
        for(const auto& c:cuts) if(c.used && c.boss==boss && c.death==death) {
            char out[256];
            std::snprintf(out,sizeof(out),"/qqt team-steps report %s %u %u %u %u %u %u %u %u",
                nonce.c_str(),unsigned(c.boss),c.death,unsigned(c.player),unsigned(c.valid),c.distance,c.samples,c.first,c.last);
            return out;
        }
        return {}; // death not observed is Unknown/pending, never zero
    }
};
inline SRWLOCK mutex=SRWLOCK_INIT;
inline Counter counter;
inline bool installed=false;
inline bool Number(const std::string& text,uint32_t& result) {
    if(text.empty() || text.size()>10) return false;
    uint64_t value=0;for(char c:text) {if(c<'0'||c>'9') return false;value=value*10+unsigned(c-'0');if(value>UINT32_MAX)return false;}
    result=static_cast<uint32_t>(value);return true;
}
inline std::vector<std::string> Split(const std::string& text,char separator) {
    std::vector<std::string> out;size_t from=0;
    do {auto end=text.find(separator,from);out.push_back(text.substr(from,end-from));if(end==std::string::npos)break;from=end+1;}while(out.size()<32);
    return out;
}
inline void Control(const std::string& text) {
    const auto fields=Split(text,'|');
    if(fields.size()!=7 || fields[0]!="QQT_TEAM_STEPS" || fields[1]!="ARM") return;
    uint32_t g=0,s=0,m=0;
    if(!Number(fields[3],g)||!Number(fields[4],s)||!Number(fields[5],m)) return;
    std::vector<uint16_t> ids;
    for(const auto& item:Split(fields[6],',')) {uint32_t id=0;if(!Number(item,id)||id<20000||id>65535)return;ids.push_back(uint16_t(id));}
    AcquireSRWLockExclusive(&mutex);counter.Arm(fields[2],g,s,m,ids);ReleaseSRWLockExclusive(&mutex);
}
inline bool Armed() {AcquireSRWLockShared(&mutex);bool active=!counter.nonce.empty();ReleaseSRWLockShared(&mutex);return active;}
inline void Sample(uintptr_t g,uintptr_t a,uint32_t wire,uint32_t map,uint16_t p,uint32_t t,double x,double y) {
    AcquireSRWLockExclusive(&mutex);counter.Sample(g,a,wire,map,p,t,x,y);ReleaseSRWLockExclusive(&mutex);
}
inline void Death(uint16_t boss,uint32_t at) {
    AcquireSRWLockExclusive(&mutex);counter.Death(boss,at);ReleaseSRWLockExclusive(&mutex);
}
inline void DeathAt(uint32_t wire,uint32_t map,uint16_t boss,uint32_t at) {
    AcquireSRWLockExclusive(&mutex);if(counter.stage==wire && counter.map==map)counter.Death(boss,at);ReleaseSRWLockExclusive(&mutex);
}
inline std::string Report(const std::string& n,uint16_t boss,uint32_t at) {
    AcquireSRWLockShared(&mutex);auto result=counter.Report(n,boss,at);ReleaseSRWLockShared(&mutex);return result;
}
inline void Reset() {AcquireSRWLockExclusive(&mutex);counter=Counter{};ReleaseSRWLockExclusive(&mutex);}
}

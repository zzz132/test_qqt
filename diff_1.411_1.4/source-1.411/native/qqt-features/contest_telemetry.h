#pragma once
#include <windows.h>
#include <atomic>
#include <deque>
#include <string>
#include <cstdint>
#include <cstring>

// Only the server-armed damage challenge writes this queue. Individual hits
// are acknowledged on the existing authenticated viewport ticket; no totals
// supplied by a text box are used as score. Render/health hooks never do I/O.
namespace QqtContest {
struct Hit { uint32_t sequence, tick, damage; };
struct State {
    SRWLOCK lock=SRWLOCK_INIT;
    std::atomic<int> mode{0};
    std::string run;
    std::deque<Hit> hits;
    uint32_t sequence=0;
    uint64_t total=0;
    bool overflow=false;
};
inline State& Get() {static auto* state=new State;return *state;}
inline bool ValidID(const char* run) {
    if (!run || std::strlen(run)!=32) return false;
    for(unsigned i=0;i<32;++i) if(!((run[i]>='0'&&run[i]<='9')||(run[i]>='a'&&run[i]<='f')))return false;
    return true;
}
inline void Set(const char* run,int mode) {
    auto& s=Get();AcquireSRWLockExclusive(&s.lock);
    if (s.run!=run) {s.run=run;s.hits.clear();s.sequence=0;s.total=0;s.overflow=false;}
    s.mode=mode;ReleaseSRWLockExclusive(&s.lock);
}
inline void Record(uint32_t tick,uint32_t damage) {
    if(Get().mode!=2 || !damage)return;
    auto& s=Get();AcquireSRWLockExclusive(&s.lock);
    if(s.mode==2) {
        if(s.hits.size()<8192) {s.hits.push_back({++s.sequence,tick,damage});s.total+=damage;}
        else s.overflow=true;
    }
    ReleaseSRWLockExclusive(&s.lock);
}
inline bool Peek(Hit& hit) {
    auto& s=Get();AcquireSRWLockShared(&s.lock);
    const bool found=!s.hits.empty();if(found)hit=s.hits.front();
    ReleaseSRWLockShared(&s.lock);return found;
}
inline void Ack(uint32_t sequence) {
    auto& s=Get();AcquireSRWLockExclusive(&s.lock);
    if(!s.hits.empty() && s.hits.front().sequence==sequence)s.hits.pop_front();
    ReleaseSRWLockExclusive(&s.lock);
}
inline PyObject* Configure(PyObject*,PyObject* args) {
    const char* run=nullptr;int mode=0;
    if(!parse(args,"si",&run,&mode))return nullptr;
    if(mode<0 || mode>2 || (mode && !ValidID(run)))return integer(0);
    Set(run,mode);return integer(1);
}
inline PyObject* Status(PyObject*,PyObject*) {
    auto& s=Get();AcquireSRWLockShared(&s.lock);
    auto* result=buildValue("(iiiiii)",s.mode.load(),int(s.sequence),int(s.total&0x7fffffff),int(s.total>>31),int(s.hits.size()),int(s.overflow));
    ReleaseSRWLockShared(&s.lock);return result;
}
}

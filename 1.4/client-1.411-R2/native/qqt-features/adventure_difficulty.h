#pragma once
#include <windows.h>
#include <algorithm>
#include <cstdint>
#include <climits>
#include <string>
#include <vector>

namespace QqtDifficulty {
struct Context {
    uint32_t stable=0, wire=0, map=0, level=0;
    bool active(uint32_t game, uint32_t stageMap) const {
        return stable && wire==game && map==stageMap && level>0 && level<=9;
    }
};
inline SRWLOCK mutex=SRWLOCK_INIT;
inline Context context;
inline bool installed=false;
inline bool number(const std::string& text,uint32_t& value) {
    if(text.empty() || text.size()>10) return false;
    uint64_t n=0;
    for(char c:text) { if(c<'0'||c>'9')return false; n=n*10+unsigned(c-'0');if(n>UINT32_MAX)return false; }
    value=uint32_t(n);return true;
}
inline bool Control(const std::string& message) {
    std::vector<std::string> fields;size_t from=0;
    do {auto end=message.find('|',from);fields.push_back(message.substr(from,end-from));if(end==std::string::npos)break;from=end+1;}while(fields.size()<8);
    Context next;
    if(fields.size()!=7 || fields[0]!="QQT_DIFFICULTY" || fields[1]!="ARM" || fields[2]!="1" ||
       !number(fields[3],next.stable)||!number(fields[4],next.wire)||!number(fields[5],next.map)||!number(fields[6],next.level)||
       !next.stable || !next.wire || !next.map || next.level>9) return false;
    AcquireSRWLockExclusive(&mutex);context=next;ReleaseSRWLockExclusive(&mutex);return true;
}
inline Context Get() {AcquireSRWLockShared(&mutex);auto c=context;ReleaseSRWLockShared(&mutex);return c;}
inline int Defense(int original,unsigned level) {
    if(level>9 || !level) return original;
    return int(std::min<int64_t>(INT_MAX,int64_t(original)+500*level));
}
inline int Taken(int damage,unsigned level,bool npc) {
    if(damage<=0 || !level || level>9) return damage;
    const int64_t factor=npc ? 100-10*level : 100+20*level;
    // Integer HP: a positive post-defence hit retains a minimum of one HP.
    return int(std::min<int64_t>(INT_MAX,std::max<int64_t>(1,int64_t(damage)*factor/100)));
}
inline int Recovery(int amount,unsigned level) {
    if(amount<=0 || !level || level>9) return amount;
    // Level 0 is retail adventure. Levels 1..9 lose (10*level+5) percent
    // of positive HP gains, before the native maximum-HP clamp. Unlike
    // damage, a fractional gain may round down to zero; do not force 1 HP.
    return int(int64_t(amount)*(95-10*level)/100);
}
// Native blast/trap code subtracts defence after this input. Fold the taken
// multiplier back into that input so it applies once, after defence, before
// HP clamping and before the same absolute-HP record goes to every peer.
inline int BeforeDefense(int raw,int effectiveDefense,unsigned level,bool npc) {
    if(!npc) return Taken(raw,level,false);
    if(raw<=0 || raw<=effectiveDefense || !level || level>9) return raw;
    const int64_t net=int64_t(raw)-effectiveDefense;
    const int64_t scaled=std::max<int64_t>(1,net*(100-10*level)/100);
    return int(std::max<int64_t>(INT_MIN,std::min<int64_t>(INT_MAX,int64_t(effectiveDefense)+scaled)));
}
}

#pragma once
#include <algorithm>
#include <cstdint>
#include <vector>

namespace qqt_box_pickups {
constexpr unsigned LiveLimit=7;
inline bool map(uint32_t id) { return id>=1401 && id<=1409; }
inline bool scene(uint32_t id) { return id==1 || id==2 || id==23 || id==25 || id==27 || id==115; }
struct Item { uint32_t scene,due; };
// Keep identical to itemdelivery.ExpandBoxPending. Art 801/802 are native
// rule-8 variants of scene 1/2, never account inventory IDs in GAME_BEGIN.
inline std::vector<Item> expand(uint32_t seed,std::vector<uint32_t> pool) {
    std::sort(pool.begin(),pool.end());
    uint32_t state=seed^0xb08b1e55U; if(!state) state=0x6d2b79f5;
    for(unsigned n=unsigned(pool.size()); n>1; --n) {
        state^=state<<13; state^=state>>17; state^=state<<5;
        std::swap(pool[n-1],pool[state%n]);
    }
    const unsigned count=unsigned(pool.size()),opening=count>14?3:2,early=std::max(count/4,opening+1);
    std::vector<Item> out;
    for(unsigned i=0;i<count;++i) {
        uint32_t due=0;
        if(i>=opening && i<early) due=(30+(i-opening)*80/std::max(1U,early-opening-1))*1000;
        if(i>=early) due=(120+(i-early)*100/std::max(1U,count-early-1))*1000;
        out.push_back({pool[i],due});
    }
    return out;
}
inline uint32_t interval(uint32_t now) { (void)now; return 30000; }
inline bool maySupply(uint32_t now,uint32_t last,unsigned live) {
    return now<240000 && now>=last && live<LiveLimit && now-last>=interval(now);
}
}

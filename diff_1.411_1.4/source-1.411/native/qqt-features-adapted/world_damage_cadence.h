#pragma once
#include <stdint.h>
namespace qqt_world_damage_cadence {
inline uint64_t ordinal(uint32_t ms) { return ((uint64_t(ms)+1)*64-1)/1000; }
class Gate {
    uintptr_t scene_=0;
    uint64_t generation_=0;
    uint32_t previous_=0, key_=0;
    unsigned used_=0;
    bool bound_=false, keyValid_=false, pass_=false, full_=false;
public:
    // full is the authoritative NPC plan decision for this exact game tick.
    void begin(uintptr_t scene, uint64_t generation, uint32_t before,
               int elapsed, bool full, bool legacy=false) {
        const bool changed=!bound_ || scene_!=scene || generation_!=generation;
        const bool rewind=!changed && int32_t(before-previous_)<0;
        if(changed || rewind) { used_=0; keyValid_=false; }
        scene_=scene; generation_=generation; bound_=true;
        pass_=legacy || elapsed<0 || elapsed>150 ||
            uint64_t(before)+uint32_t(elapsed)>0xffffffffull;
        full_=scene && (elapsed>0) && full;
        const uint32_t after=before+uint32_t(elapsed);
        previous_=before;
        // A repeated begin for the same authoritative endpoint must not renew
        // listener tokens. Clock discontinuities above explicitly clear them.
        if(!keyValid_ || key_!=after) { used_=0; key_=after; keyValid_=true; }
    }
    bool allow(unsigned listener) {
        if(pass_) return true;
        if(!full_ || listener>=8) return false;
        const unsigned bit=1u<<listener;
        if(used_&bit) return false;
        used_|=bit; return true;
    }
};
}

#pragma once
#include <vector>
#include <cstdint>

namespace qqt_boss_supply {
inline bool transformation(uint32_t id) {
    return id==101 || id==104 || id==107 || id==108 || id==109 || id==110 || id==114 || id==115;
}
enum class State { Hidden, Ground, Destroyed, Eaten, Flight };
struct Slot { State state=State::Hidden; uint32_t scene=0,generation=0; void* object=nullptr; };
// Slots identify object lifetimes. Periodic supply can add a new slot even
// while all original wall/ground objects remain alive. Old replay policies
// retain the finite pool. Generations reject stale retirement callbacks.
struct Pool {
    uint32_t mask=0,seed=0,draw=0; unsigned count=0;
    bool periodic=false;
    std::vector<Slot> slots;
    bool allows(uint32_t id) const { return id>=101 && id<=115 && (mask&(1U<<(id-101))); }
    void configure(uint32_t m,unsigned n,uint32_t s,bool repeat=false) { *this={};mask=m;count=n;seed=s;periodic=repeat;slots.resize(n); }
    uint32_t recycled() const {for(const auto& s:slots)if(s.state==State::Destroyed)return s.scene;return 0;}
    uint32_t next() const {
        if(!mask) return 0;
        for(unsigned i=0;i<count;++i) if(slots[i].state==State::Destroyed) return slots[i].scene;
        bool eaten=false;for(unsigned i=0;i<count;++i) eaten|=slots[i].state==State::Eaten;
        if(!eaten && !periodic) return 0;
        uint32_t x=seed^(draw*0x9e3779b9U)^0x62737331U;x^=x>>16;x*=0x7feb352dU;x^=x>>15;
        unsigned n=0;for(unsigned id=101;id<=115;++id) if(allows(id)) ++n;
        if(!n)return 0;
        unsigned choice=x%n;
        for(unsigned id=101;id<=115;++id) if(allows(id) && !choice--) return id;
        return 0;
    }
    int reserve(uint32_t scene,bool initial=false) {
        if(!allows(scene))return -1;
        if(initial) {for(unsigned i=0;i<count;++i)if(slots[i].state==State::Hidden){auto& s=slots[i];++s.generation;s.state=State::Flight;s.scene=scene;return int(i);}return -1;}
        for(unsigned pass=0;pass<2;++pass) for(unsigned i=0;i<count;++i) {
            auto& s=slots[i];
            if((!pass && s.state==State::Destroyed && s.scene==scene) || (pass && s.state==State::Eaten)) {
                if(pass || periodic)++draw;++s.generation;s.state=State::Flight;s.scene=scene;s.object=nullptr;return int(i);
            }
        }
        if(periodic && count<65536) {
            Slot s;s.state=State::Flight;s.scene=scene;s.generation=1;
            slots.push_back(s);++draw;return int(count++);
        }
        return -1;
    }
    void returnInitial(int i,uint32_t g) {
        if(i>=0 && unsigned(i)<count && slots[unsigned(i)].generation==g) {auto& s=slots[unsigned(i)];s.object=nullptr;s.state=State::Hidden;s.scene=0;}
    }
    bool birth(void* object,uint32_t scene,bool bird) {
        if(!object || !allows(scene))return false;
        for(unsigned i=0;i<count;++i) {
            auto& s=slots[i];
            if((bird && s.state==State::Flight && s.scene==scene && !s.object) || (!bird && s.state==State::Hidden)) {
                s.object=object;s.scene=scene;if(!bird)s.state=State::Ground;return true;
            }
        }
        return false;
    }
    void landed(void* object) { if(!object)return;for(auto& s:slots)if(s.object==object)s.state=State::Ground; }
    void retire(void* object,bool eaten) {
        if(!object)return;
        for(auto& s:slots)if(s.object==object) {
            s.object=nullptr;
            if(s.state==State::Ground)s.state=eaten?State::Eaten:State::Destroyed;
            return;
        }
    }
    uint32_t generation(int i) const { return i>=0 && unsigned(i)<count?slots[unsigned(i)].generation:0; }
    void retireFlight(int i,bool eaten,uint32_t g=UINT32_MAX) {
        if(i>=0 && unsigned(i)<count && (g==UINT32_MAX || slots[unsigned(i)].generation==g) && slots[unsigned(i)].state==State::Flight) {
            auto& s=slots[unsigned(i)];s.object=nullptr;s.state=eaten?State::Eaten:State::Destroyed;
        }
    }
    void returned(int i,uint32_t g=UINT32_MAX) { if(i>=0 && unsigned(i)<count && (g==UINT32_MAX || slots[unsigned(i)].generation==g)) { auto& s=slots[unsigned(i)];s.object=nullptr;s.state=State::Destroyed; } }
};
}

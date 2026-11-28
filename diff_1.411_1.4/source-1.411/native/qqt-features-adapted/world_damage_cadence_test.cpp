#include "world_damage_cadence.h"
#include <cassert>
#include <initializer_list>
#include <cstdio>
using qqt_world_damage_cadence::Gate;
using qqt_world_damage_cadence::ordinal;
int main() {
    Gate g;
    g.begin(1,1,0,1,false); assert(!g.allow(0));
    g.begin(1,1,1,14,true); assert(g.allow(0)); assert(!g.allow(0));
    for(unsigned t=1;t<8;++t) { assert(g.allow(t)); assert(!g.allow(t)); }
    assert(!g.allow(8));
    g.begin(1,1,1,14,true); assert(!g.allow(0));
    g.begin(1,2,1,14,true); assert(g.allow(0));
    g.begin(2,2,1,14,true); assert(g.allow(0));
    g.begin(2,2,0,0,true); assert(!g.allow(0));
    g.begin(2,2,0,15,true); assert(g.allow(0));
    for(int dt : {-1,151}) { g.begin(2,2,10,dt,false); assert(g.allow(0)); assert(g.allow(0)); }
    g.begin(2,2,0xfffffff8u,16,false); assert(g.allow(0)); assert(g.allow(0));
    g.begin(2,2,0,0,false,true); assert(g.allow(0)); assert(g.allow(0));
    for(unsigned hz : {32u,64u,128u,256u,1024u}) {
        Gate load; unsigned count=0; uint32_t before=0;
        for(unsigned i=1;i<=hz*10;++i) {
            const uint32_t after=uint64_t(i)*1000/hz;
            const bool full=ordinal(before)!=ordinal(after);
            load.begin(1,1,before,int(after-before),full);
            for(unsigned actor=0;actor<96;++actor) if(load.allow(0)) ++count;
            before=after;
        }
        assert(count==(hz<64?hz*10:640));
        printf("%u Hz / 10 seconds / 96 callbacks per step: %u scans\n",hz,count);
    }
    puts("PASS world damage cadence boundaries and callback counts");
}

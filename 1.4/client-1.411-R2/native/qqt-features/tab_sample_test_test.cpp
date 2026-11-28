#include "tab_sample_test.h"
#include <cassert>
#include <cstdio>
using namespace QqtTabSampleTest;
int main() {
    const Bytes normal;
    Bytes a=normal, aw=normal, b=normal,bw=normal;
    a.shoot={0xeb,4,0x90,0x90,0x90,0x90};aw.wall={0x2c,2};aw.branch={0x75,0x4e};
    b.shoot[1]=0x85;b.gate[0]=0;bw.wall[1]=0xc1;
    unsigned cases=0;
    for(unsigned sample=1;sample<=2;++sample) {
        const auto first=sample==1?a:b, second=sample==1?aw:bw;
        Detector d;
        // Both 30ms/130ms and 50ms/150ms source sequences are sampled at 60Hz.
        unsigned hits=0;
        for(uint32_t ms=0;ms<500;ms+=16) {
            const uint32_t split=sample==1?30:50,end=sample==1?160:200;
            unsigned hit=d.Observe(ms<split?first:(ms<end?second:normal),77,2,ms,true);
            if(hit) {assert(hit==sample);++hits;}
        }
        assert(hits==1);++cases;
        assert(!d.Observe(first,77,2,1000,true));assert(!d.Observe(second,77,2,1050,true));++cases;
        assert(!d.Observe(first,77,2,16000,true));assert(d.Observe(second,77,2,16050,true)==sample);++cases;
        d={};assert(!d.Observe(second,77,2,0,true));++cases; // wall alone is not TAB
        d={};d.Observe(first,77,2,1,true);assert(!d.Observe(second,78,2,31,true));++cases;
        d={};d.Observe(first,77,2,1,true);assert(!d.Observe(second,77,3,31,true));++cases;
        d={};d.Observe(first,77,2,1,true);assert(!d.Observe(second,77,2,751+1,true));++cases;
        d={};d.Observe(first,77,2,1,true);assert(!d.Observe(second,77,2,31,false));++cases;
        d={};d.Observe(first,77,2,1,true);Bytes unknown=normal;unknown.shoot[2]=0xcc;d.Observe(unknown,77,2,2,true);
        assert(!d.Observe(second,77,2,31,true));++cases;
        d={};d.Observe(first,77,2,0xfffffff0,true);assert(d.Observe(second,77,2,32,true)==sample);++cases;
    }
    Detector clean;
    for(unsigned i=0;i<100000;++i)assert(!clean.Observe(normal,1,1,i*16,true));++cases;
    // No key or location is accepted by this classifier. Legitimate climbing
    // and auto-repeat with unchanged code have no positive signal.
    std::printf("PASS %u signature/identity/cadence cases; 100000 clean frames\n",cases);
}

#include "bird_flight_progress.h"
#include <cassert>
#include <cstdio>
#include <cstring>

static void rate(unsigned fps, uint32_t start) {
    int position=0;
    unsigned previous=0;
    for (unsigned i=1; i<=fps*4; ++i) {
        const unsigned now=i*1000/fps, elapsed=now-previous;
        previous=now;
        unsigned remaining=elapsed;
        while (remaining) {
            const unsigned step=std::min(remaining,100u);
            const int next=qqt_bird_flight::progress(start+now,start,
                static_cast<int>(step),position,position);
            assert(next>=position);
            assert(next-position<=static_cast<int>((step+4)/5));
            assert(next/40-position/40<=1); // one native drop column per call
            position=next;remaining-=step;
        }
        assert(position==static_cast<int>(now/5));
    }
    assert(position==800);
}

int main() {
    for (unsigned fps : {10u,64u,128u,256u,1000u}) {
        rate(fps,1000);rate(fps,0xfffffff0u);
    }
    using qqt_bird_flight::progress;
    // Flight initialization's immediate 1 ms call has zero scene age.
    assert(progress(900,900,1,0,0)==0);
    assert(progress(905,900,1,0,0)==1);
    assert(progress(905,900,1,1,1)==1); // unchanged clock cannot double advance
    // Two native calls share one final world clock in a long frame.
    assert(progress(1150,1000,100,0,19)==20);
    assert(progress(1150,1000,50,20,29)==30);
    // Restore/repeat uses native fields alone, without pointer-keyed history.
    assert(progress(1321,1000,4,63,63)==64);
    assert(progress(1321,1000,4,63,63)==64);
    // Unsupported native states keep the actual CRT result.
    assert(progress(10,11,4,0,77)==77);
    assert(progress(20,0,4,100,77)==77);
    assert(progress(20,0,4,-1,77)==77);
    assert(progress(20,0,0,0,77)==77);
    assert(progress(20,0,-4,0,77)==77);
    assert(progress(1000,0,151,0,77)==77);
    const auto code=qqt_bird_flight::conversionStub(0x12340000,0x45670000);
    assert(code[0]==0xe8 && code[5]==0x9c && code[6]==0x60 && code[7]==0x54);
    uint32_t target=0,callback=0;
    std::memcpy(&target,code.data()+1,4);std::memcpy(&callback,code.data()+9,4);
    assert(0x12340005u+target==qqt_bird_flight::kConversion);
    assert(callback==0x45670000 && code[15]==0x61 && code[16]==0x9d && code[17]==0xc3);
    std::puts("PASS: bird progress across FPS, wrap, split frames, restore, unsupported states and x86 stub layout (offline)");
}

#include "turn_state.h"
__declspec(noinline)
bool displayLegacyTurn(uintptr_t sprite,int* x,int* y) {
    if(!eligible() || !sprite || !x || !y) return false;
    uintptr_t game=field<uintptr_t>(0x80724c);
    if(!game) return false;
    uintptr_t begin=field<uintptr_t>(game,0x264c),end=field<uintptr_t>(game,0x2650);
    if(!begin || end<begin || end-begin>256*4 || (end-begin)%4) return false;
    for(auto& t:state().tracks) {
        if(t.game!=game || t.sprite!=sprite || !t.entity) continue;
        bool valid=false;
        for(uintptr_t i=begin;i!=end;i+=4) {
            uintptr_t e=field<uintptr_t>(i);
            if(e==t.entity && field<unsigned short>(e,0x328)==t.id && field<uintptr_t>(e,0x31c)==sprite) {valid=true;break;}
        }
        if(!valid) {t={};continue;}
        decay(t,field<uint32_t>(game,0x4b48));
        if(!t.offsetX && !t.offsetY) return false;
        *x+=pixel(t.offsetX);*y+=pixel(t.offsetY);
        ++state().draws;
        return true;
    }
    return false;
}

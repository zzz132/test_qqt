// Pure deterministic arithmetic checks for the new presentation-only helper.
// No foreign process, file, native function, window, socket, or game is read.
#include <cstdio>
#include <cstdint>
#include <climits>
#define QQT_TURN_STATE_INTERNAL
#define QQT_TURN_TEST_GLOBALS
namespace real_turn {
#include "turn_state.h"
}
static unsigned checks=0,failures=0;
static void need(bool value,const char* text) {
    ++checks;if(!value){++failures;std::fprintf(stderr,"FAIL vector: %s\n",text);}
}
static int64_t magnitude(int value) {return value<0?-int64_t(value):int64_t(value);}
int main() {
    static_assert(sizeof(void*)==4,"owned x86 arithmetic fixture");
    static_assert(sizeof(real_turn::State)<=0x10000,"unchanged State budget");
    const int q=real_turn::Q;
    const int vectors[][2]={{0,0},{1,0},{1,1},{-1,1},{31*q,31*q},
        {-31*q,31*q},{1600*q,-1600*q},{INT_MAX,INT_MIN},{INT_MIN,INT_MIN}};
    const unsigned cadence[]={0,1,8,16,33,50,100,250,251};
    for(const auto& v:vectors) for(unsigned dt:cadence) {
        int x=v[0],y=v[1];real_turn::fadePresentationOffset(x,y,dt);
        if(!dt || dt>250) {
            need(x==v[0]&&y==v[1],"unobserved or zero interval erased/moved offset");
            continue;
        }
        const int64_t dx=int64_t(x)-v[0],dy=int64_t(y)-v[1];
        const long double applied=static_cast<long double>(dx)*dx+static_cast<long double>(dy)*dy;
        const long double limit=static_cast<long double>(dt)*100*q/1000;
        need(applied<=limit*limit,"actual two-axis applied norm exceeds100px/s");
        need(magnitude(x)<=magnitude(v[0])&&magnitude(y)<=magnitude(v[1]),"offset moved away from native base");
        need((!x||!v[0]||((x>0)==(v[0]>0)))&&(!y||!v[1]||((y>0)==(v[1]>0))),
             "small residual crossed to the other side");
        need((!v[0]&&!v[1]) || x!=v[0] || y!=v[1],"stable nonzero offset was stranded");
    }
    int x=31*q,y=-31*q;unsigned iterations=0;
    while((x||y)&&iterations<1000) {real_turn::fadePresentationOffset(x,y,1);++iterations;}
    need(!x&&!y,"normal diagonal residual did not reach representable zero at1ms cadence");
    std::printf("VECTOR_BUDGET checks=%u failures=%u cadence_count=9 vectors=9 diag_arrival_1ms=%u State=%u Track=%u\n",
        checks,failures,iterations,unsigned(sizeof(real_turn::State)),unsigned(sizeof(real_turn::Track)));
    return failures?52:0;
}

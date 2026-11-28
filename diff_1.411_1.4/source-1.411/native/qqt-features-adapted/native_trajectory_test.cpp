#include <cstdio>
#include <cstdlib>
#include <cmath>
#include <initializer_list>
#include "native_trajectory.h"
using namespace trajectory;
static unsigned checks,failures;
static void check(bool value,const char* name) {
    ++checks;if(!value) {++failures;if(failures<20) std::fprintf(stderr,"FAIL %s\n",name);}
}
static Input input(uint32_t tick,int x,int y,bool moving=true) {
    Input i={};i.tick=tick;i.position={x,y};i.moving=moving;
    i.speedQPerSecond=140*Unit;i.direction=i.previousDirection=0;return i;
}
static void straight(unsigned nativeRate,unsigned renderRate,uint32_t start) {
    Cursor c={};unsigned nextInput=0,nextDraw=0,inputIndex=0,drawIndex=0;Point previous={};unsigned previousMs=0;
    for(unsigned ms=0;ms<=3000;++ms) {
        if(ms>=nextInput) {
            auto i=input(start+ms,100*Unit+140*Unit*ms/1000,100*Unit);
            i.canExtrapolate=1;c.push(i);
            nextInput=(++inputIndex)*1000/nativeRate;
        }
        if(ms>=nextDraw) {
            auto r=c.draw(start+ms);auto again=c.draw(start+ms);
            check(same(r.position,again.position),"same-tick draw changed cursor");
            check(r.position.y==100*Unit,"straight path changed axis");
            check(r.delayMs<=16,"buffer exceeds16ms");
            if(ms>100) {
                check(r.position.x>=previous.x,"straight reference moved backwards");
                check(r.position.x>previous.x,"straight motion froze after warmup");
                check(distance(r.position,previous)<=static_cast<int>(240*Unit*(ms-previousMs)/1000+2),
                      "ordinary speed exceeded native+100px/s");
                const int trueX=100*Unit+140*Unit*ms/1000;
                check(magnitude(r.position.x-trueX)<=6*Unit,"short buffer grew visual separation");
            }
            previous=r.position;previousMs=ms;
            nextDraw=(++drawIndex)*1000/renderRate;
        }
    }
    check(c.cuts==0 && c.overflows==0,"normal straight stream reset");
}
static void cornerAndStop() {
    Cursor c={};c.push(input(1000,100*Unit,100*Unit));c.draw(1000);
    c.push(input(1016,102*Unit,100*Unit));c.draw(1016);
    auto turn=input(1032,104*Unit,102*Unit);turn.corner={104*Unit,100*Unit};
    turn.hasCorner=1;turn.direction=3;c.push(turn);
    bool movedDown=false;
    for(unsigned ms=1032;ms<=1060;ms+=4) {
        if(ms==1048) {auto i=input(ms,104*Unit,104*Unit,false);i.direction=3;c.push(i);}
        const auto r=c.draw(ms);
        check(r.position.y==100*Unit || r.position.x==104*Unit,"L-corner cut diagonally through wall");
        movedDown|=r.position.y>100*Unit;
    }
    check(movedDown,"confirmed corner never entered second leg");
    for(unsigned ms=1064;ms<=1200;ms+=4) c.draw(ms);
    check(same(c.visible,{104*Unit,104*Unit}),"stop extrapolated or froze before endpoint");
    auto warp=input(1204,200*Unit,300*Unit);warp.cut=Cut::Explicit;c.push(warp);
    check(same(c.draw(1204).position,warp.position),"explicit warp retained old trajectory");
}
static void missingCornerAndLimits() {
    Cursor c={};c.push(input(1000,100*Unit,100*Unit));c.draw(1000);
    c.push(input(1016,102*Unit,102*Unit));
    for(unsigned ms=1016;ms<=1032;ms+=4) {
        auto r=c.draw(ms);
        check(same(r.position,{100*Unit,100*Unit}) || same(r.position,{102*Unit,102*Unit}),
              "unknown corner invented a route");
    }
    check(c.unknownCorners==1 && c.cuts==1,"missing corner not diagnosed");
    auto i=input(1040,102*Unit,102*Unit);i.canExtrapolate=1;c.push(i);
    i=input(1044,103*Unit,102*Unit);i.canExtrapolate=1;c.push(i);
    for(unsigned ms=1044;ms<1080;ms+=4) {
        auto r=c.draw(ms);check(distance(r.position,i.position)<=2*Unit,"sample gap grew error");
        check(!r.extrapolated && r.position.x<=i.position.x,"unproved endpoint extrapolated");
    }
    c.push(input(1080,103*Unit,102*Unit,false));
    for(unsigned ms=1080;ms<1110;ms+=4) c.draw(ms);
    check(same(c.visible,{103*Unit,102*Unit}),"stop did not revoke extrapolation");
    for(unsigned ms=1110;ms<2000;ms+=4) c.push(input(ms,ms*Unit,102*Unit));
    check(c.overflows>0 && c.next-c.first<=Capacity,"bounded history overflow not cut");
    auto reset=input(10,100*Unit,100*Unit);c.push(reset);
    check(same(c.draw(10).position,reset.position),"clock reset kept previous scene pose");
}
static void reverseAndPublishedCorner() {
    Cursor c={};c.push(input(1000,100*Unit,100*Unit));c.draw(1000);
    auto reverse=input(1100,105*Unit,100*Unit);reverse.hasCorner=1;
    reverse.corner={110*Unit,100*Unit};reverse.direction=2;
    c.push(reverse);bool sawCorner=false,reversed=false;int previous=100*Unit;
    for(unsigned now=1100;now<=1300;now+=4) {
        auto r=c.draw(now);
        if(r.position.x==110*Unit) sawCorner=true;
        if(r.position.x<previous) {reversed=true;check(sawCorner,"180degree turn skipped displayed corner");}
        previous=r.position.x;
    }
    check(sawCorner && reversed && c.visible.x==105*Unit,"180degree turn collapsed into a straight segment");
    // Ordinary native samples on separate axes must publish their junction.
    Cursor l={};l.push(input(1000,100*Unit,100*Unit));l.draw(1000);
    l.push(input(1016,102*Unit,100*Unit));l.push(input(1032,102*Unit,102*Unit));
    auto p=l.draw(1100);
    check(same(p.position,{102*Unit,100*Unit}),"long draw skipped sample junction");
    p=l.draw(1116);check(same(p.position,{102*Unit,102*Unit}),"junction stopped permanently");
    Cursor r={};r.push(input(1000,100*Unit,100*Unit));r.draw(1000);
    r.push(input(1016,110*Unit,100*Unit));r.push(input(1032,108*Unit,100*Unit));
    p=r.draw(1100);check(same(p.position,{110*Unit,100*Unit}),"cross-sample reversal skipped its farthest point");
    p=r.draw(1116);check(same(p.position,{108*Unit,100*Unit}),"cross-sample reversal never returned");
}
static void longRun() {
    Cursor c={};int x=100*Unit;
    for(unsigned n=0;n<180*256;++n) {
        const unsigned ms=n*1000/256;
        x=100*Unit+int(ms%5000)*100*Unit/1000;
        auto i=input(ms,x,100*Unit);
        if(n && ms%5000<4) i.cut=Cut::Explicit;
        c.push(i);c.draw(ms);
        check(c.next-c.first<=Capacity,"long run history grew");
        check(magnitude(c.visible.x-x)<=8*Unit,"long run stopped progressing");
    }
}
int main() {
    for(unsigned rate:{64u,128u,256u}) {
        straight(rate,rate,1000);straight(rate,256,0xfffff800u);
    }
    cornerAndStop();missingCornerAndLimits();reverseAndPublishedCorner();longRun();
    std::printf("checks=%u failures=%u\n",checks,failures);return failures?1:0;
}

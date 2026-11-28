// Causal replay of already captured native poses. A sparse60Hz recording
// omits intra-tick commit/corner witnesses: this is an arithmetic comparison,
// never a claim about actual256Hz rendering, network latency or collision.
#include <cstdio>
#include <cstdint>
#include "../native/qqt-features-adapted/native_trajectory.h"
int main() {
    trajectory::Cursor cursor={};unsigned tick,moving,direction;
    double x,y;unsigned count=0;
    while(std::scanf("%u %lf %lf %u %u",&tick,&x,&y,&moving,&direction)==5) {
        trajectory::Input in={};in.tick=tick;
        in.position={static_cast<int>(x*1024),static_cast<int>(y*1024)};
        in.speedQPerSecond=140*1024;in.moving=static_cast<unsigned char>(moving);
        in.direction=static_cast<unsigned char>(direction);
        cursor.push(in);const auto r=cursor.draw(tick);
        std::printf("%u %d %d %u %u %u %u\n",tick,r.position.x,r.position.y,
            r.delayMs,r.queued,unsigned(r.cut),unsigned(r.limited));++count;
    }
    return count?0:1;
}

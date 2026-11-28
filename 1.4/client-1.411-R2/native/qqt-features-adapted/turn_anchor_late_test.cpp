#define main FrozenDAuthorCasesNotInvoked
#include "turn_anchor_fixture.h"
#undef main
int main() {
    static_assert(sizeof(void*)==4,"native scalar fixture is x86");
    scenario="late_legitimate_anchor_already_behind_visible_pose";
    setup();warm();
    frame(1064);const Pose prior=frame(1080);
    need(prior.x>=140 && prior.x<=141,"fixture not positioned just beyond the upcoming native turn");
    enqueue(1,140,100,1);const Pose first=frame(1096,0);
    need(first.x<=prior.x,"new valid turn packet advanced farther in old heading after its anchor");
    for(unsigned now=1112;now<=1192;now+=16) {
        const Pose p=frame(now);
        need(p.x<=prior.x,"late received anchor kept overshooting the obsolete heading");
        if(now>=1128) need(p.y<100,"late valid anchor failed to enter received new direction");
        need(std::hypot(p.x-f<float>(npc,0x338),p.y-f<float>(npc,0x33c))<=6,
             "late anchor introduced extra presentation lag");
    }
    need(real_turn::localState.accepted==1 && nativeCommits==1 && nativeOld==0,
         "late-but-contiguous valid turn not committed once");
    std::fprintf(stderr,"late_anchor_checks=%u failures=%u\n",checks,failures);
    return failures?25:0;
}

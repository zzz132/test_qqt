#define main FrozenDAuthorCasesNotInvoked
#include "turn_anchor_fixture.h"
#undef main
int main() {
    scenario="observational_contiguous_same_direction_after_accepted_turn";
    setup();warm();enqueue(1,140,100,1);frame(1064,0);
    for(unsigned now=1080;now<=1112;now+=16) frame(now);
    // This is the next native serial with the same direction. The original
    // receiveTurn intentionally delegates it rather than special turn-commit.
    enqueue(2,140,92,1);frame(1128,0);
    for(unsigned now=1144;now<=1272;now+=16) frame(now);
    real_turn::Track* track=nullptr;
    for(auto& item:real_turn::localState.tracks) if(item.entity==reinterpret_cast<uintptr_t>(npc)) track=&item;
    need(track && track->direction==1,"committed same-direction next serial discarded already witnessed native heading");
    if(track) {
        need(std::abs(real_turn::pixel(track->presentedX)-140)<=1,"same-direction native commit resumed obsolete horizontal route");
        need(std::hypot(real_turn::pixel(track->presentedX)-f<float>(npc,0x338),real_turn::pixel(track->presentedY)-f<float>(npc,0x33c))<=6,"same-direction commit added large display lag");
    }
    std::fprintf(stderr,"observational_checks=%u failures=%u accepted=%u original_calls=%u commits=%u\n",
                 checks,failures,real_turn::localState.accepted,nativeOld,nativeCommits);
    return failures?27:0;
}

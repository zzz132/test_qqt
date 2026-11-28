#include <algorithm>
#define main EarlierAnchorPolicyMainNotInvoked
#include "turn_anchor_fixture.h"
#undef main

static real_turn::Track* activeTrack() {
    for(auto& t:real_turn::localState.tracks)
        if(t.entity==reinterpret_cast<uintptr_t>(npc) && t.id==f<unsigned short>(npc,0x328))return &t;
    return nullptr;
}
static unsigned long long nativeBytes() {
    unsigned long long hash=1469598103934665603ULL;
    const auto add=[&](const void* data,size_t size) {
        const auto* p=static_cast<const unsigned char*>(data);
        for(size_t i=0;i<size;++i){hash^=p[i];hash*=1099511628211ULL;}
    };
    add(game,sizeof game);add(npc,sizeof npc);add(player,sizeof player);
    add(sprite,sizeof sprite);add(stats,sizeof stats);add(ctl,sizeof ctl);
    add(roster,sizeof roster);return hash;
}
static void identities(bool legacy,bool oldFirst,bool haveValid) {
    scenario="display_current_identity_after_retired_slots";
    setup(220,220);frame(1000,0);
    auto* original=activeTrack();need(original!=nullptr,"owned current identity absent");if(!original)return;
    auto valid=*original;
    valid.predictedX+=7*real_turn::Q;valid.renderOffsetX=valid.renderOffsetY=0;
    valid.offsetX=legacy?7*real_turn::Q:0;valid.offsetY=0;
    real_turn::localState={};real_turn::localState.scene=reinterpret_cast<uintptr_t>(game);
    real_turn::localState.sceneTick=1000;
    const unsigned old=oldFirst?0:200,fresh=oldFirst?200:0;
    auto& slots=real_turn::localState.tracks;
    slots[old]=valid;slots[old].entity=0;
    slots[old+1]=valid;--slots[old+1].id;
    slots[old+2]=valid;slots[old+2].id-=2;
    if(haveValid)slots[fresh]=valid;
    const auto before=nativeBytes();int x=220,y=220;
    const bool ok=legacy?real_turn::displayLegacyTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y):
        real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y);
    need(ok==haveValid,"retired record masks or invents a valid current record");
    need(x==220+(haveValid?7:0) && y==220,"retired identity leaked its presentation offset");
    need(before==nativeBytes(),"identity traversal wrote native actor/controller/roster bytes");
}
static void nonRosterTail() {
    scenario="nonroster_tail_never_dereferenced";
    setup(220,220);frame(1000,0);
    auto* first=activeTrack();need(first!=nullptr,"tail fixture current record absent");if(!first)return;
    auto valid=*first;
    real_turn::localState.tracks[0]=valid;
    auto& current=real_turn::localState.tracks[0];current.offsetX=7*real_turn::Q;
    f<int>(stats,0xe0)=0^0x1234; // current dead NPC legitimately falls back to legacy
    auto& retired=real_turn::localState.tracks[255];retired=current;
    retired.entity=1;retired.id=30000;retired.offsetX=123*real_turn::Q;
    // The inaccessible value is owned synthetic cache data, never a real
    // process pointer. A cache tail must validate membership before reading it.
    const auto before=nativeBytes();int x=220,y=220;
    need(real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y),"dead current identity lost legacy fallback");
    need(x==227 && y==220,"unrostered tail changed the current legacy pose");
    need(before==nativeBytes(),"tail validation wrote native state");
}
static void isolation(bool practice) {
    scenario="display_host_and_practice_isolation";setup(220,220);frame(1000,0);
    if(practice)real_turn::testPractice=1;else real_turn::testHost=1;
    const auto stateBefore=real_turn::localState;const auto nativeBefore=nativeBytes();
    int x=220,y=220;
    need(!real_turn::displayTurn(reinterpret_cast<uintptr_t>(sprite),&x,&y),"host/practice entered remote display predictor");
    need(x==220 && y==220,"host/practice changed display output");
    need(nativeBefore==nativeBytes() && !std::memcmp(&stateBefore,&real_turn::localState,sizeof stateBefore),"host/practice mutated native or display state");
}
int main() {
    static_assert(sizeof(void*)==4,"actual x86 scalar ABI fixture");
    std::freopen("NUL","w",stdout);
    for(unsigned legacy=0;legacy<2;++legacy)for(unsigned front=0;front<2;++front)
        for(unsigned valid=0;valid<2;++valid)identities(legacy!=0,front!=0,valid!=0);
    nonRosterTail();isolation(false);isolation(true);
    std::fprintf(stderr,"DISPLAY_LIFECYCLE checks=%u failures=%u scope=identity_and_tail_only\n",checks,failures);
    return failures?47:0;
}

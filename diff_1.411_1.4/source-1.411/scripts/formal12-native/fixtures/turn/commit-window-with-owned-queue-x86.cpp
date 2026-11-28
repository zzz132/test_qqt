// Root-only actual x86 production receive/tick/display with the unchanged
// faithful caller helper prefix. AUTHOR: NOT_COMPILED / NOT_RUN.
// Own objects/stand-ins only, no original PE or live engine collision.
#include <stdexcept>
#include "faithful-with-owned-queue-functions.inc"

static unsigned observedWindowActive=0,observedWindowRecorded=0,observedWindowInvalid=0;
static int observedCommitX=0,observedCommitY=0;
static unsigned nestedRestored=0,nestedInvalidated=0;
static unsigned invalidInnerNativeCalls=0,invalidOuterRevoked=0,invalidOuterRecorded=0;
static void QQT_ROUTE_CALL inspectAfterFaithful(uintptr_t controller,int dt) {
    faithfulTick(controller,dt);
    const auto* window=real_turn::state().commitWindow;
    observedWindowActive=window?window->active:0;
    observedWindowRecorded=window?window->recorded:0;
    observedWindowInvalid=window?window->invalidated:0;
    observedCommitX=window?window->commitX:0;observedCommitY=window?window->commitY:0;
}
static void actualCommitCut() {
    scenario="current_tick_actual_commit_before_advance";beginFreshFallback();
    auto* t=ownTrack();need(t!=nullptr,"fresh fallback track prerequisite");if(!t)return;
    const int visibleX=t->presentedX,visibleY=t->presentedY;
    const int beforeX=int(f<float>(npc,0x338)*real_turn::Q),beforeY=int(f<float>(npc,0x33c)*real_turn::Q);
    const int beforeIntegerX=int(f<float>(npc,0x338))*real_turn::Q;
    const int beforeIntegerY=int(f<float>(npc,0x33c))*real_turn::Q;
    const unsigned commits=nativeCommits,advances=nativeAdvances,old=nativeOld;
    observedWindowActive=observedWindowRecorded=observedWindowInvalid=0;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&inspectAfterFaithful);
    enqueue(3,int(f<float>(npc,0x338)),int(f<float>(npc,0x33c)),1);
    continuousX=continuousY=0;step(1496,16);
    need(observedWindowActive&&observedWindowRecorded&&!observedWindowInvalid,"real current-tick commit cut recorded");
    need(nativeCommits==commits+1&&nativeAdvances==advances+1&&nativeOld==old,"original accepted commit and advance each once");
    const int afterX=int(f<float>(npc,0x338)*real_turn::Q),afterY=int(f<float>(npc,0x33c)*real_turn::Q);
    need(afterX-beforeX-observedCommitX==continuousX&&afterY-beforeY-observedCommitY==continuousY,
         "measured total minus actual commit equals stand-in observed noncommit motion");
    const double extraX=double(t->presentedX-visibleX-continuousX)/real_turn::Q;
    const double extraY=double(t->presentedY-visibleY-continuousY)/real_turn::Q;
    need(std::hypot(extraX,extraY)<=1.6+2.0/real_turn::Q,"actual advance retained with unchanged100px/s extra bound");
    const int offsetAfterFadeX=t->renderOffsetX-(beforeIntegerX+continuousX-int(f<float>(npc,0x338))*real_turn::Q);
    const int offsetAfterFadeY=t->renderOffsetY-(beforeIntegerY+continuousY-int(f<float>(npc,0x33c))*real_turn::Q);
    need(beforeIntegerX+offsetAfterFadeX+continuousX==t->presentedX&&
         beforeIntegerY+offsetAfterFadeY+continuousY==t->presentedY,"integer sprite base and Q10 motion are separate observations");
    need(real_turn::state().commitWindow==nullptr,"tick stack pointer cleared before draw");
}
static void unknownAhead() {
    scenario="same_direction_ahead_positive_dt_UNKNOWN";beginFreshFallback();
    auto* t=ownTrack();need(t!=nullptr,"unknown fallback track prerequisite");if(!t)return;
    const int visibleX=t->presentedX,visibleY=t->presentedY;
    const int targetX=int(f<float>(npc,0x338))+16,targetY=int(f<float>(npc,0x33c));
    const unsigned old=nativeOld,commits=nativeCommits,advances=nativeAdvances;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&inspectAfterFaithful);
    enqueue(3,targetX,targetY,0);continuousX=continuousY=0;step(1496,16);
    need(faithfulAdvanceAlign==1&&nativeOld==old+1&&nativeCommits==commits+1&&nativeAdvances==advances+1,
         "actual faithful advance/alignment/commit ordering still runs exactly once");
    need(f<float>(npc,0x338)==targetX&&f<float>(npc,0x33c)==targetY&&f<unsigned>(ctl,0x3c)==3,
         "unknown presentation case does not alter native final commit or serial");
    need(observedWindowActive&&!observedWindowRecorded,"advance-before-commit is explicitly not a proven cut");
    // Deliberately do NOT subtract continuousX/Y here. UNKNOWN must not claim
    // preserved native advance that the available cut could not separate.
    need(std::hypot(double(t->presentedX-visibleX),double(t->presentedY-visibleY))/real_turn::Q<=1.6+2.0/real_turn::Q,
         "UNKNOWN preserves previous visible base with bounded fade only");
    need(t->resuming&&!t->hostChasing,"unknown fresh fallback does not enable ordinary host chase");
    need(real_turn::state().commitWindow==nullptr,"UNKNOWN leaves no event/window pointer");
    std::printf("UNKNOWN,ahead=16,dt=16,visible_delta=%d:%d,actual_native_advance=%d:%d,not_claimed_preserved=1\n",
        t->presentedX-visibleX,t->presentedY-visibleY,continuousX,continuousY);
}
static void QQT_ROUTE_CALL throwTick(uintptr_t,int) {throw std::runtime_error("owned native stand-in exception");}
static void QQT_ROUTE_CALL resetTick(uintptr_t controller,int dt) {
    real_turn::state()={};faithfulTick(controller,dt);
}
static void QQT_ROUTE_CALL nestedTick(uintptr_t controller,int dt) {
    auto* outer=real_turn::state().commitWindow;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&faithfulTick);
    real_turn::tickRemote(controller,dt);
    nestedRestored=real_turn::state().commitWindow==outer;
    nestedInvalidated=outer&&outer->invalidated;
}
static void QQT_ROUTE_CALL inertInvalidIdentityNative(uintptr_t,int dt) {
    ++invalidInnerNativeCalls;
    // Owned stand-in intentionally does not dereference the invalid controller
    // argument. Its callback reaches the actual production receive on our own
    // valid controller; this must not lend a commit to the outer tick window.
    faithfulTick(reinterpret_cast<uintptr_t>(ctl),dt);
}
static void QQT_ROUTE_CALL invalidIdentityNestedTick(uintptr_t,int dt) {
    auto* outer=real_turn::state().commitWindow;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&inertInvalidIdentityNative);
    real_turn::tickRemote(0,dt);
    invalidOuterRevoked=outer&&outer->invalidated;
    invalidOuterRecorded=outer&&outer->recorded;
}
static void scopeLifetimes() {
    scenario="exception_scope_release";beginFreshFallback();
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&throwTick);bool thrown=false;
    try {real_turn::tickRemote(reinterpret_cast<uintptr_t>(ctl),0);}catch(const std::runtime_error&) {thrown=true;}
    need(thrown&&real_turn::state().commitWindow==nullptr,"exception propagates and removes stack proof");

    scenario="nested_scope_no_cross_tick_evidence";beginFreshFallback();
    enqueue(3,int(f<float>(npc,0x338)),int(f<float>(npc,0x33c)),1);
    const unsigned committed=nativeCommits;nestedRestored=nestedInvalidated=0;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&nestedTick);step(1480,0);
    need(nestedRestored&&nestedInvalidated,"nested scope restores only invalidated live outer address");
    need(nativeCommits==committed+1,"nested stand-in still consumes original event once");
    need(real_turn::state().commitWindow==nullptr,"outer scope then clears pointer");

    scenario="invalid_identity_nested_tick_still_revokes_outer";beginFreshFallback();
    enqueue(3,int(f<float>(npc,0x338)),int(f<float>(npc,0x33c)),1);
    const unsigned beforeInvalidCommit=nativeCommits;
    invalidInnerNativeCalls=invalidOuterRevoked=invalidOuterRecorded=0;
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&invalidIdentityNestedTick);step(1480,0);
    need(invalidInnerNativeCalls==1&&nativeCommits==beforeInvalidCommit+1,"invalid-observation tick retains one original owned native call and one consume");
    need(invalidOuterRevoked&&!invalidOuterRecorded,"invalid-identity nested call cannot lend commit proof to outer window");
    need(real_turn::state().commitWindow==nullptr,"invalid nested scope leaves no stack pointer");

    scenario="state_reset_does_not_restore_old_window";beginFreshFallback();
    enqueue(3,int(f<float>(npc,0x338)),int(f<float>(npc,0x33c)),1);
    real_turn::testRemoteTick=reinterpret_cast<uintptr_t>(&resetTick);step(1480,0);
    need(real_turn::state().commitWindow==nullptr,"State reset cannot resurrect former stack proof");
    need(ownTrack()&&!ownTrack()->resuming,"reset presentation does not inherit stale fresh resume");

    scenario="serial_zero_without_existing_identity_is_no_evidence";ownSetup();
    real_turn::TickObservationIdentity identity={};
    need(real_turn::tickObservationIdentity(reinterpret_cast<uintptr_t>(ctl),identity)&&identity.serial==0,
         "owned current serial zero prerequisite");
    real_turn::CommitObservationWindow window={};
    {
        real_turn::CommitObservationScope scope(window,identity,true);
        need(!window.active&&!window.recorded,"default serial0 cannot create a fresh presentation proof");
    }
    need(real_turn::state().commitWindow==nullptr,"inactive scope also leaves no pointer");
}
int main(int argc,char** argv) {
    static_assert(sizeof(void*)==4,"requires native x86 ABI");
    static_assert(sizeof(real_turn::State)<=65536,"real State must remain bounded");
    if(argc!=2)return 99;
    if(!std::strcmp(argv[1],"cut"))actualCommitCut();
    else if(!std::strcmp(argv[1],"unknown"))unknownAhead();
    else if(!std::strcmp(argv[1],"scope"))scopeLifetimes();
    else return 98;
    std::printf("M03_A_STATE_BYTES=%u TRACK_BYTES=%u\n",unsigned(sizeof(real_turn::State)),unsigned(sizeof(real_turn::Track)));
    std::fprintf(stderr,"M03_A_OWNED checks=%u failures=%u\n",checks,failures);
    return failures?57:0;
}

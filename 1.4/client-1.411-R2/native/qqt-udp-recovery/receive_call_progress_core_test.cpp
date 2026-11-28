#define QQT_RECEIVE_PROGRESS_TEST 1
#include "receive_call_progress_core.h"
#include <cstdio>
#include <thread>
namespace p=QqtReceiveProgress;
namespace QqtReceiveProgress {
struct TestAccess {
    static bool Hold(Core& c) { return !c.gate_.test_and_set(std::memory_order_acquire); }
    static void Release(Core& c) { c.gate_.clear(std::memory_order_release); }
    static void Reconcile(Core& c) { c.ReconcileAll(); }
    static Row RowAt(Core& c,Token t) { return c.rows_[t.slot]; }
    static uint64_t State(Core& c,Token t) { return c.completion_[t.slot].load(); }
};
}
static unsigned assertions=0;
#define R(v) do { ++assertions; if (!(v)) {std::printf("FAIL line%d %s\n",__LINE__,#v);return 1;} } while(false)
static p::Parameters Params(uint64_t s=1) {return {s,1,1,20,0};}
int main() {
    {
        p::Core c; R(c.SetEnabled(true,1)); auto outer=c.Begin(Params(),2),inner=c.Begin(Params(2),3);
        R(outer.id && inner.id && outer.id!=inner.id);
        R(c.Step(inner,p::Phase::BeforeNative,4)); R(c.NativeReturned(inner,{9,5,7,1},5)); R(c.Exit(inner,{9,5,7,1},6));
        R(c.Exit(outer,{0,0,0,1},7)); p::Snapshot s{}; R(c.TrySnapshot(s,8)); R(p::Validate(s));
        R(s.header.normalExitBoundaries==2 && !s.header.lossBits && !s.header.activeObserved);
        R(s.rows[inner.slot].finalResult.result==9 && s.rows[inner.slot].finalResult.winsock==5);
    }
    {
        p::Core c; R(c.SetEnabled(true,1));
        for (uint32_t i=0;i<p::kSlots;++i) R(bool(c.Begin(Params(i),2)));
        p::Snapshot s{}; R(c.TrySnapshot(s,3)); R(s.header.activeObserved==24); R(!c.Begin(Params(30),4));
        R(c.TrySnapshot(s,5)); R(s.header.activeObserved==24 && s.header.normalExitBoundaries==0);
    }
    {
        p::Core c; R(c.SetEnabled(true,1)); auto old=c.Begin(Params(),2); R(c.Reset(3)); auto fresh=c.Begin(Params(),4);
        R(old.id!=fresh.id && old.scope!=fresh.scope && old.slot==fresh.slot);
        R(p::TestAccess::Hold(c)); R(!c.Exit(old,{1,0,0,1},5)); R(p::TestAccess::State(c,fresh)==fresh.id); p::TestAccess::Release(c);
        p::Snapshot s{}; R(c.TrySnapshot(s,6)); R(s.rows[fresh.slot].active && !s.rows[fresh.slot].finalResult.known);
        auto wrong=fresh; ++wrong.scope;
        R(p::TestAccess::Hold(c)); R(!c.Exit(wrong,{1,0,0,1},7)); R(p::TestAccess::State(c,fresh)==fresh.id);
        wrong=fresh; wrong.slot=p::kSlots; R(!c.Exit(wrong,{1,0,0,1},7));
        wrong=fresh; wrong.id=0; R(!c.Exit(wrong,{1,0,0,1},7)); R(p::TestAccess::State(c,fresh)==fresh.id);
        p::TestAccess::Release(c);
        R(c.Exit(fresh,{1,0,0,1},7));
    }
    {
        p::Core c; R(c.SetEnabled(true,1)); auto old=c.Begin(Params(),2); R(c.Exit(old,{1,0,0,1},3));
        for (uint32_t i=1;i<p::kSlots;++i) R(bool(c.Begin(Params(i),4)));
        auto fresh=c.Begin(Params(33),5); R(fresh.slot==old.slot && fresh.id!=old.id);
        R(p::TestAccess::Hold(c)); R(!c.Unwind(old,6)); R(p::TestAccess::State(c,fresh)==fresh.id); p::TestAccess::Release(c);
        p::Snapshot s{}; R(c.TrySnapshot(s,7)); R(s.rows[fresh.slot].active && s.header.normalExitBoundaries==1 && !(s.header.lossBits&p::EndDetailsLost));
    }
    {
        p::Core c; R(c.SetEnabled(true,1)); auto t=c.Begin(Params(),2);
        // Model the exact gate-held interval AFTER Snapshot's reconcile. No hook
        // or callback is injected into Core; production Core has no test waits.
        R(p::TestAccess::Hold(c)); p::TestAccess::Reconcile(c);
        bool detailed=true; std::thread terminal([&]{ detailed=c.Exit(t,{9,0,0,1},3); }); terminal.join();
        R(!detailed); auto prior=p::TestAccess::RowAt(c,t); R(prior.active && p::TestAccess::State(c,t)==0);
        p::TestAccess::Release(c);
        p::Snapshot s{}; R(c.TrySnapshot(s,4)); R(p::Validate(s)); const auto& r=s.rows[t.slot];
        R(!r.active && r.phase==18 && r.outcome==3 && !r.phaseTick && !r.exitTick && !r.finalResult.known);
        R(s.header.normalExitBoundaries==0 && (s.header.lossBits&p::EndDetailsLost));
        R(bool(c.Begin(Params(2),5)));
    }
    {
        p::Core c; R(c.SetEnabled(true,1)); auto t=c.Begin(Params(),2); R(c.Exit(t,{20,6,8,1},3));
        R(p::TestAccess::Hold(c)); R(!c.Exit(t,{-1,9,9,1},4)); p::TestAccess::Release(c);
        p::Snapshot s{}; R(c.TrySnapshot(s,5)); R(s.rows[t.slot].finalResult.result==20 && !(s.header.lossBits&p::EndDetailsLost));
    }
    std::printf("{\"status\":\"PASS\",\"cases\":6,\"assertions\":%u,\"skip\":0,\"snapshotWindowModel\":\"terminalAfterReconcileVisibleByNextSnapshot\"}\n",assertions);
    return 0;
}

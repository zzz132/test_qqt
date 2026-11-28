#define QQT_RECEIVE_PROGRESS_TEST 1
#include "receive_call_progress_core.h"
#include <cstdio>
namespace p=QqtReceiveProgress;
namespace QqtReceiveProgress {
struct TestAccess {
    static bool Hold(Core& c) { return !c.gate_.test_and_set(std::memory_order_acquire); }
    static void Release(Core& c) { c.gate_.clear(std::memory_order_release); }
};
}
#define REQUIRE(v) do { if (!(v)) { std::printf("FAIL line%d: %s\n",__LINE__,#v); return 1; } } while(false)
int main() {
    p::Core core; REQUIRE(core.SetEnabled(true,1)); std::array<p::Token,p::kSlots> tokens{};
    for (uint32_t i=0;i<p::kSlots;++i) { tokens[i]=core.Begin({i+1,1,1,20,0},i+2); REQUIRE(bool(tokens[i])); }
    REQUIRE(p::TestAccess::Hold(core));
    for (auto token:tokens) REQUIRE(!core.Exit(token,{20,0,0,1},100));
    p::TestAccess::Release(core);
    p::Snapshot after{}; REQUIRE(core.TrySnapshot(after,101));
    auto next=core.Begin({777,1,1,20,0},102);
    std::printf("{\"endedCalls\":24,\"activeAfterSnapshot\":%u,\"lossBits\":%u,\"normalExitDetails\":%llu,\"newBeginAccepted\":%s}\n",
        after.header.activeObserved,after.header.lossBits,static_cast<unsigned long long>(after.header.normalExitBoundaries),next ? "true" : "false");
    // Same assertion before/after the proposed fix: every original call ended,
    // so a positive terminal fact should permit Unknown-detail reclamation.
    REQUIRE(bool(next));
    REQUIRE(after.header.normalExitBoundaries==0); // never fabricate normal result details
    REQUIRE(after.header.activeObserved==0);
    std::puts("PASS terminal contention recovery"); return 0;
}

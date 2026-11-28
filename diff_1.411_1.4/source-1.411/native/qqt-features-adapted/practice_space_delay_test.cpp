#include "practice_space_delay.h"
#include <cassert>
#include <cstdio>
int main() {
    qqt_practice_peer::DelayedSpace q;
    std::array<unsigned char,15> request{}, output{};
    request[10]=4; request[11]=7;
    assert(q.newPress(true));
    assert(q.submit(100,200,true,request));
    assert(!q.takeDue(299,output));
    assert(!q.newPress(false));
    assert(q.newPress(true)); // another cell is allowed in this window
    assert(!q.submit(199,200,true,request));
    auto other = request;
    other[11] = 8;
    assert(q.submit(199,200,true,other));
    assert(q.count == 2 && q.pendingAt(4,7) && q.pendingAt(4,8));
    assert(q.takeDue(300,output));
    assert(output[10]==4 && output[11]==7); // fixed press cell, not later position
    assert(!q.takeDue(398,output));
    assert(q.takeDue(399,output));
    assert(output[11]==8 && q.count==0);
    q.newPress(false);
    assert(q.newPress(true));
    assert(!q.submit(310,200,false,request)); // occupied at press: no deferred retry
    assert(!q.takeDue(900,output));
    q.reset();
    assert(q.newPress(true));
    assert(q.submit(0xfffffff0u,32,true,request));
    assert(!q.takeDue(0x0fu,output));
    assert(q.takeDue(0x10u,output));
    q.reset();
    assert(!q.count && !q.held);
    assert(q.newPress(true));
    for (int held = 0; held < 40; ++held) assert(!q.newPress(true)); // holding is one press, no synthetic repeat
    assert(!q.newPress(false) && q.newPress(true));
    std::puts("PASS per-cell latency, cross-cell independence, occupied-cell rejection, fixed cells, wrap, reset and held input without a synthetic repeat");
}

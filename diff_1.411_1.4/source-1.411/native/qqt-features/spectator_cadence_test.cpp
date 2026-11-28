#include "spectator_cadence.h"
#include <cassert>
int main() {
    using QqtScreenCadence::Clock;
    assert(QqtScreenCadence::FrameFresh(1000,999));
    assert(QqtScreenCadence::FrameFresh(1000,751));
    assert(!QqtScreenCadence::FrameFresh(1000,750));
    assert(!QqtScreenCadence::FrameFresh(1000,0));
    assert(!QqtScreenCadence::FrameFresh(1000,1001));
    Clock clock;
    unsigned count = 0;
    for (uint64_t now=0; now<10000000; now+=1000) if (clock.Ready(now)) ++count;
    assert(count == 100);
    assert(clock.WaitMilliseconds(9999999) <= 1);
    assert(clock.Ready(30000000));
    assert(!clock.Ready(30000000));
    // A 60 Hz render loop still produces 10 captures per second.
    Clock rendered; count=0;
    for (unsigned frame=0;frame<600;++frame) if(rendered.Ready(uint64_t(frame)*1000000/60))++count;
    assert(count == 100);
}

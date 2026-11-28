// Optional own-only runtime address prerequisite; originalAB11 modes remain mandatory.
#define main HistoricalAnchorMainNotInvoked
#include "turn_anchor_fixture.h"
#undef main
int main() {
    static_assert(sizeof(void*)==4,"owned native event ABI must remain x86");
    const uintptr_t address=reinterpret_cast<uintptr_t>(events);
    std::printf("OWNED_EVENT_BUFFER address=%p mod4=%u stride=%u\n",static_cast<void*>(events),unsigned(address&3),unsigned(sizeof events[0]));
    return (address&3)?91:0;
}

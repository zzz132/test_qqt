#include <cassert>
#include <cstdio>
#define QQT_NPC_PREDICTION_TEST
#define QQT_GAMEPLAY_TEST
#include "features.cpp"

static unsigned forwarded = 0;
static void __thiscall originalEvent(void*, int schema, void*, unsigned char*) {
    assert(schema == 0x1389); ++forwarded;
}
static uintptr_t gameplayTestAddress(uintptr_t address) {
    if (address == 0x5c874f) return reinterpret_cast<uintptr_t>(&originalEvent);
    return address;
}
int main() {
    using namespace qqt_workbook_dispatch;
    unsigned char game[0x5000]{};
    uint32_t stack[4]{0,0,0x1389,0xdeadbeef};
    Registers r{};
    r.esp = uint32_t(uintptr_t(stack));
    r.ecx = uint32_t(uintptr_t(game));
    r.ebx = 0x1389; r.ebp = 0xdeadbeef;
    installed = true; qqt_workbook_dispatch::round.game = game; qqt_workbook_dispatch::round.managed = true;
    field<void*>(clientLayer(),0x7d4) = game;
    incoming.valid = true; incomingBody = game;
    peerContext(&r);
    assert(!incoming.valid && incomingBody == nullptr);
    // All four Boss event schemas use the generic native route. No packet or
    // index-frame memory may be interpreted before rejecting other schemas.
    for (uint32_t schema : {0x1389U,0x138aU,0x138bU,0x138cU,0x138dU,1U}) {
        stack[2] = schema; r.ebx = schema; peerContext(&r);
        assert(!incoming.valid);
    }
    stack[2] = 0xfae; r.ebx = 0xfae;
    peerContext(&r); assert(!incoming.valid); // schema is never a low pointer
    auto* denied = VirtualAlloc(nullptr,4096,MEM_COMMIT|MEM_RESERVE,PAGE_NOACCESS);
    assert(denied); r.ebx = uint32_t(uintptr_t(denied));
    peerContext(&r); assert(!incoming.valid);
    VirtualFree(denied,0,MEM_RELEASE);

    unsigned char packet[0x500]{};
    uint32_t frame[3]{};
    packet[0xa] = 2;
    field<uint16_t>(packet,0) = 2;
    field<uint32_t>(packet,6) = 77;
    field<uint32_t>(packet,0xf) = 91;
    field<uint32_t>(packet,0x10f+0x336) = 0xfae;
    frame[0] = uint32_t(uintptr_t(packet+0xf));
    r.ebp = uint32_t(uintptr_t(frame+2));
    r.ebx = uint32_t(uintptr_t(packet));
    qqt_workbook_dispatch::round.generation = 123;
    peerContext(&r);
    assert(incoming.valid && incoming.game == 77 && incoming.sequence == 91 && incoming.player == 2);
    assert(incoming.generation == 123 && incoming.source == Source::Network);
    assert(incomingBody == reinterpret_cast<void*>(0xdeadbeef));
    frame[0]++; peerContext(&r); assert(!incoming.valid);
    frame[0]--; packet[0xa] = 65; peerContext(&r); assert(!incoming.valid);
    r.esp = 0x1389; peerContext(&r); assert(!incoming.valid);

    // The rejecting context probe must not suppress the original Boss event.
    installed = false;
    unsigned char handled = 0;
    scopedEvent(game,nullptr,0x1389,packet,&handled);
    assert(forwarded == 1);
    std::puts("PASS: exact 0x1389 crash input, all Boss schemas, invalid pointers, valid peer metadata, and native Boss forwarding");
}

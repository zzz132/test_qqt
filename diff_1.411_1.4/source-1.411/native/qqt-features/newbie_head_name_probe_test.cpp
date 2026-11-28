#define QQT_NEWBIE_HEAD_PROBE 1
#include "newbie_head_name_probe.h"

#include <cassert>
#include <cstdint>
#include <cstdio>
#include <cstring>
#include <iostream>

namespace Probe = QqtNewbieHeadNameProbe;

static void* __cdecl FakeGetPlayerInfo(void* output, std::uint32_t playerID) {
    assert(playerID == 42 || playerID == 0x12345678u);
    auto* bytes = static_cast<std::uint8_t*>(output);
    for (std::size_t i = 0; i < Probe::InfoSize; ++i) bytes[i] = static_cast<std::uint8_t>(0xA0 + i);
    return output;
}

int main() {
    // Signature/ABI evidence from Client.exe 0x54EF60 and 0x54F012.
    const unsigned char prologue[] = {0x55, 0x8b, 0xec, 0x81, 0xec, 0x34, 0x01, 0x00, 0x00, 0x53, 0x56, 0x57};
    assert(Probe::SignatureBytesValid(prologue, sizeof(prologue)));
    unsigned char bad[sizeof(prologue)];
    std::memcpy(bad, prologue, sizeof(bad));
    bad[0] = 0;
    assert(!Probe::SignatureBytesValid(bad, sizeof(bad)));
    const unsigned char outputCopy[] = {0xb9, 0x3b, 0x00, 0x00, 0x00, 0x8d, 0xb5, 0x14, 0xff, 0xff, 0xff};
    assert(Probe::OutputSignatureBytesValid(outputCopy, sizeof(outputCopy)));
    bad[0] = outputCopy[0];
    assert(!Probe::OutputSignatureBytesValid(bad, sizeof(outputCopy)));

    std::uint8_t actor[0x400]{};
    std::uint8_t object[0x10]{};
    for (std::size_t i = 0; i < sizeof(actor); ++i) actor[i] = static_cast<std::uint8_t>(i & 0xFF);
    for (std::size_t i = 0; i < sizeof(object); ++i) object[i] = static_cast<std::uint8_t>(0xC0 + i);
    *reinterpret_cast<void**>(object + 4) = actor;
    *reinterpret_cast<std::uint16_t*>(actor + 0x328) = 42;
    *reinterpret_cast<std::uint32_t*>(actor + 0x37c) = 0x12345678u;
    const char* name = "Probe";
    std::memcpy(actor + 0x380, name, 6);
    *reinterpret_cast<float*>(actor + 0x338) = 120.0f;
    *reinterpret_cast<float*>(actor + 0x33c) = 240.0f;

    std::uint8_t actorBefore[sizeof(actor)], objectBefore[sizeof(object)];
    std::memcpy(actorBefore, actor, sizeof(actor));
    std::memcpy(objectBefore, object, sizeof(object));

    Probe::lookup = &FakeGetPlayerInfo;
    Probe::signatureChecked = true;
    Probe::signaturesValid = true;
    Probe::Capture capture;
    assert(Probe::ReadCapture(object, capture, true));
    assert(capture.playerID == 42);
    assert(std::strcmp(capture.name.data(), name) == 0);
    assert(capture.x == 120.0f && capture.y == 240.0f);
    assert(capture.actor == actor && capture.object == object);
    assert(capture.lookupCalled);
    assert(capture.info[0] == 0xA0 && capture.info[Probe::InfoSize - 1] == static_cast<std::uint8_t>(0xA0 + Probe::InfoSize - 1));
    assert(capture.actorWindow[0] == actor[Probe::ActorWindowOffset]);
    assert(capture.actorWindow[Probe::ActorWindowSize - 1] == actor[Probe::ActorWindowOffset + Probe::ActorWindowSize - 1]);
    assert(capture.objectWindow[0] == objectBefore[0] && capture.objectWindow[4] == objectBefore[4]);
    assert(std::memcmp(actorBefore, actor, sizeof(actor)) == 0);
    assert(std::memcmp(objectBefore, object, sizeof(object)) == 0);

    // Unknown object/actor/id is rejected without calling the lookup.
    assert(!Probe::ReadCapture(nullptr, capture, true));
    *reinterpret_cast<void**>(object + 4) = nullptr;
    assert(!Probe::ReadCapture(object, capture, true));
    *reinterpret_cast<void**>(object + 4) = actor;
    *reinterpret_cast<std::uint16_t*>(actor + 0x328) = 20000;
    assert(!Probe::ReadCapture(object, capture, true));
    assert(Probe::RoleColorForIdentity(0) == Probe::RoleColor::None);
    assert(Probe::RoleColorForIdentity(0x200000) == Probe::RoleColor::Green);
    assert(Probe::RoleColorForIdentity(0x400000) == Probe::RoleColor::Blue);
    assert(Probe::RoleColorForIdentity(0x800000) == Probe::RoleColor::Purple);
    assert(Probe::RoleColorForIdentity(0x800000 | 0x20000) == Probe::RoleColor::None);
    assert(Probe::RoleColorForIdentity(0x800000 | 0x40000) == Probe::RoleColor::None);
    assert(Probe::RoleColorForIdentity(0x100000 | 0x20000 | 0x80000) == Probe::RoleColor::Purple);
    assert(Probe::RoleColorForIdentity(0x100000 | 0x40000) == Probe::RoleColor::None);
    assert(Probe::RoleColorForIdentity(0x20000) == Probe::RoleColor::None);
    assert(Probe::RoleColorForIdentity(0x2000) == Probe::RoleColor::None);
    assert(Probe::RoleColorForIdentity(0x2000 | 0x400000) == Probe::RoleColor::Blue);
    std::cout << "PASS newbie head-name probe ABI, bounded actor/name reads, GetPlayerInfo call, staff-first role priority; color-code patch is covered by the i686 stub fixture\n";
    return 0;
}

// Owned x86 policy/transaction fixture. Full native-handler execution lives
// in adventure_peer_hit_native_test.cpp. No game is started.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST
#include "adventure_peer_hit_position.h"
#include <array>
#include <cstdio>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <vector>
namespace P = QqtAdventurePeerHitPosition;
static unsigned checks = 0;
static void need(bool ok, const char* name) {
    ++checks;
    if (!ok) { std::fprintf(stderr, "FAIL %s\n", name); std::exit(1); }
}
template<class T> static T& field(void* p, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(p) + offset);
}
static std::array<unsigned char, 0x4f00> game{}, nextGame{};
static std::array<unsigned char, 0x480> actor{}, host{}, nextActor{}, nextHost{};
static std::array<unsigned char, 16> state{}, hostState{}, rule{}, body{},
    nextState{}, nextHostState{}, nextRule{}, nextBody{};
static void* scopeGame = nullptr;
static bool sceneAllowed = true;
static bool scope(void* p) { return p == scopeGame && sceneAllowed; }
// One match is one game object plus both its players. Matches are rebuilt at a
// fresh address so repeated room creation and its reused ids stay observable.
static void setupMatch(void* g, void* a, void* h, void* s, void* hs, void* r, void* b,
                       unsigned short id, unsigned short hostId) {
    std::memset(g, 0, 0x4f00);
    std::memset(a, 0, 0x480); std::memset(h, 0, 0x480);
    std::memset(s, 0, 16); std::memset(hs, 0, 16);
    std::memset(r, 0, 16); std::memset(b, 0, 16);
    void* world = P::WorldAddress(g);
    field<void*>(a, P::ActorScene) = world;
    field<void*>(a, P::ActorState) = s;
    field<void*>(s, P::StateOwner) = a;
    field<void*>(h, P::ActorScene) = world;
    field<void*>(h, P::ActorState) = hs;
    field<void*>(hs, P::StateOwner) = h;
    field<void*>(world, P::SceneGame) = g;
    field<void*>(world, P::LocalPlayer) = a;
    field<void*>(world, P::HostPlayer) = h;
    field<void*>(g, P::RulePointer) = r;
    field<unsigned>(r, 8) = 12;
    field<unsigned short>(a, P::ActorId) = field<unsigned short>(b, 0) = id;
    field<unsigned short>(h, P::ActorId) = hostId;
}
static void reset() {
    setupMatch(game.data(), actor.data(), host.data(), state.data(), hostState.data(),
               rule.data(), body.data(), 3, 264);
    scopeGame = game.data();
    sceneAllowed = true;
    P::scopeQuery = &scope;
}
int wmain(int argc, wchar_t** argv) {
    static_assert(sizeof(void*) == 4, "retail x86 ABI");
    need(argc == 2, "reviewed Client path");
    reset(); need(P::KeepWith(actor.data(), body.data()), "aux own actor keeps its position");
    body[0x0a] = 1;
    need(P::KeepWith(actor.data(), body.data()), "FA5 state flag is not a movement command");
    field<short>(body.data(), 6) = -1000;
    need(P::KeepWith(actor.data(), body.data()), "distant FA5 pixels do not move the auxiliary");
    need(!P::KeepWith(nullptr, body.data()) && !P::KeepWith(actor.data(), nullptr), "null arguments fall through");
    field<unsigned short>(body.data(), 0) = 4;
    need(!P::KeepWith(actor.data(), body.data()), "mismatched packet target falls through");
    for (unsigned mode = 0; mode < 4; ++mode) {
        reset();
        if (mode == 0) field<void*>(P::WorldAddress(game.data()), P::LocalPlayer) = host.data();
        if (mode == 1) field<void*>(P::WorldAddress(game.data()), P::HostPlayer) = nullptr;
        if (mode == 2) P::scopeQuery = nullptr;
        if (mode == 3) sceneAllowed = false; // practice/other scene scope
        need(!P::KeepWith(actor.data(), body.data()), "host/missing host/unbound or practice scope keeps native placement");
    }
    reset(); field<void*>(state.data(), P::StateOwner) = host.data();
    need(!P::KeepWith(actor.data(), body.data()), "foreign state owner keeps native placement");
    reset(); field<unsigned short>(actor.data(), P::ActorId) = field<unsigned short>(body.data(), 0) = 30300;
    need(!P::KeepWith(actor.data(), body.data()), "monster is outside player-only policy");
    // The live read-only snapshot reports auxiliary 300 and host actor 264.
    // 0x328 is the session-wide identity read by the native 0x606E85 lookup,
    // not one of the eight room seats; petrification.h records that actor
    // identities are allocated across online sessions.
    reset(); field<unsigned short>(actor.data(), P::ActorId) = field<unsigned short>(body.data(), 0) = 300;
    need(P::KeepWith(actor.data(), body.data()), "live auxiliary id 300 keeps its position");
    reset(); field<unsigned short>(actor.data(), P::ActorId) = field<unsigned short>(body.data(), 0) = 264;
    need(P::KeepWith(actor.data(), body.data()), "the host's live id 264 is a player identity too");
    reset(); field<unsigned short>(actor.data(), P::ActorId) = field<unsigned short>(body.data(), 0) = 8;
    need(P::KeepWith(actor.data(), body.data()), "seat-addressable ids remain accepted");
    for (unsigned short id : {9, 12, 255, 1000, 4096, 19999}) {
        reset(); field<unsigned short>(actor.data(), P::ActorId) = field<unsigned short>(body.data(), 0) = id;
        need(P::KeepWith(actor.data(), body.data()), "player id above the seat limit keeps its position");
    }
    for (unsigned short id : {20000, 30300, 65535}) {
        reset(); field<unsigned short>(actor.data(), P::ActorId) = field<unsigned short>(body.data(), 0) = id;
        need(!P::KeepWith(actor.data(), body.data()), "monster identity domain keeps native placement");
    }
    reset(); field<unsigned short>(actor.data(), P::ActorId) = field<unsigned short>(body.data(), 0) = 0;
    need(!P::KeepWith(actor.data(), body.data()), "zero is not a player identity");
    reset(); field<unsigned short>(actor.data(), P::ActorId) = 300;
    field<unsigned short>(body.data(), 0) = 264;
    need(!P::KeepWith(actor.data(), body.data()), "body target 264 does not match actor 300");
    reset(); field<unsigned short>(actor.data(), P::ActorId) = 300;
    need(!P::KeepWith(actor.data(), body.data()), "missing body target falls through");
    for (unsigned round = 0; round < 2; ++round)
        for (unsigned map : {1601u, 1607u, 2101u})
            for (unsigned short id : {300, 1000, 19999}) {
                reset();
                field<unsigned>(game.data(), 0x18) = map; // scene map marker in this fixture
                field<unsigned short>(actor.data(), P::ActorId) = field<unsigned short>(body.data(), 0) = id;
                need(P::KeepWith(actor.data(), body.data()), "repeated match/level keeps its position");
            }
    reset(); field<unsigned short>(actor.data(), P::ActorId) = field<unsigned short>(body.data(), 0) = 300;
    setupMatch(nextGame.data(), nextActor.data(), nextHost.data(), nextState.data(),
               nextHostState.data(), nextRule.data(), nextBody.data(), 300, 264);
    field<unsigned>(nextGame.data(), 0x18) = 1608;
    scopeGame = nextGame.data();
    need(P::KeepWith(nextActor.data(), nextBody.data()), "a newly created match with the same id 300 keeps");
    need(!P::KeepWith(actor.data(), body.data()), "the previous match's actor is stale");
    field<void*>(P::WorldAddress(nextGame.data()), P::LocalPlayer) = nextHost.data();
    need(!P::KeepWith(nextActor.data(), nextBody.data()), "the host keeps native placement for the remote auxiliary");
    field<unsigned short>(nextHost.data(), P::ActorId) = 264;
    field<unsigned short>(nextBody.data(), 0) = 264;
    need(!P::KeepWith(nextHost.data(), nextBody.data()), "the host's own actor keeps native placement");
    for (unsigned mode : {0u, 1u, 2u, 7u}) {
        reset(); field<unsigned>(rule.data(), 8) = mode;
        need(!P::KeepWith(actor.data(), body.data()), "competitive/practice/other rule modes keep native placement");
    }
    std::ifstream file(std::filesystem::path(argv[1]), std::ios::binary);
    const std::vector<unsigned char> data{std::istreambuf_iterator<char>(file), {}};
    need(data.size() > 0x400, "read reviewed Client image");
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(data.data());
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(data.data() + dos->e_lfanew);
    auto* mapped = static_cast<unsigned char*>(VirtualAlloc(nullptr, nt->OptionalHeader.SizeOfImage,
        MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE));
    need(mapped != nullptr, "owned relocated Client image");
    std::memcpy(mapped, data.data(), nt->OptionalHeader.SizeOfHeaders);
    const auto* sections = IMAGE_FIRST_SECTION(nt);
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i)
        std::memcpy(mapped + sections[i].VirtualAddress, data.data() + sections[i].PointerToRawData, sections[i].SizeOfRawData);
    const qqt_practice_latency::Image image{mapped, nt->OptionalHeader.SizeOfImage};
    need(P::CaveGate(image) == P::CaveWorldAddressing::PointerLoadBug, "retail image has the observed old world-address bug");
    // 0x10F7 prop-trigger handler, its caves and its single coordinate CALL.
    need(P::PropTriggerSite(image), "retail 0x10F7 handler/caves/setup are the audited bytes");
    for (int fail = 0; fail < 5; ++fail) {
        qqt_practice_latency::Transaction tx(image);
        need(P::Plan(image, tx) && P::RestoreFa5Gate(image, tx) && !tx.commit(fail, -1), "each of five writes fails transactionally");
        need(image.branch(P::Fa5PlaceCall, P::NativePlace, 0xe8) && P::Fa5GatePatched(image), "failure restores both FA5 sites");
        need(image.branch(P::PropTriggerPlaceCall, P::NativePlace, 0xe8), "failure restores the 0x10F7 coordinate call");
    }
    // A drifted 0x10F7 signature must refuse the whole plan: no FA5 byte and no
    // 0x10F7 byte may be written, so a plan failure never installs half a patch.
    for (unsigned offset : {0u, 1u, 3u, 4u}) {
        auto* call = image.at(P::PropTriggerPlaceCall, 5);
        const unsigned char original = call[offset];
        call[offset] = static_cast<unsigned char>(original ^ 0xff);
        qqt_practice_latency::Transaction tx(image);
        need(!P::Plan(image, tx), "a changed 0x10F7 coordinate call byte refuses the plan");
        need(image.branch(P::Fa5PlaceCall, P::NativePlace, 0xe8) && P::Fa5GatePatched(image), "refused plan leaves the FA5 site untouched");
        call[offset] = original;
        need(P::PropTriggerSite(image), "restored 0x10F7 site is accepted again");
    }
    {
        auto* prologue = image.at(P::PropTriggerEntry, 1);
        const unsigned char original = *prologue;
        *prologue = static_cast<unsigned char>(original ^ 0xff);
        qqt_practice_latency::Transaction tx(image);
        need(!P::Plan(image, tx), "a changed 0x10F7 handler prologue refuses the plan");
        need(image.branch(P::Fa5PlaceCall, P::NativePlace, 0xe8) && P::Fa5GatePatched(image) &&
             image.branch(P::PropTriggerPlaceCall, P::NativePlace, 0xe8), "prologue mismatch writes neither site");
        *prologue = original;
    }
    {
        qqt_practice_latency::Transaction tx(image);
        need(P::Plan(image, tx) && P::RestoreFa5Gate(image, tx) && tx.commit(), "complete two-site install transaction");
        need(tx.size() == 5, "transaction carries five reviewed writes");
        need(image.branch(P::Fa5PlaceCall, reinterpret_cast<std::uintptr_t>(P::Thunk()), 0xe8), "position call targets static product hook");
        need(image.branch(P::PropTriggerPlaceCall, reinterpret_cast<std::uintptr_t>(P::TenF7Thunk()), 0xe8), "0x10F7 coordinate call targets its own product hook");
        need(!P::Fa5GatePatched(image), "old cave retired by same transaction");
    }
    need(VirtualFree(mapped, 0, MEM_RELEASE) != FALSE, "release owned instruction image");
    std::printf("PASS aux-only hit policy/transaction: %u checks; no game\n", checks);
    return 0;
}

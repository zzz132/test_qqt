// Execute the complete copied retail FA5 handler with the production hook.
// Lookup, visibility, sender and hurt/cancel boundaries are explicit stubs.
// Position writes execute the actual 5AD322 prefix; rendering/movement-list
// updates after that prefix are outside this owned fixture, not game acceptance.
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
static unsigned checks = 0, hurtCalls = 0, cancelCalls = 0, sends = 0;
static unsigned lastHurtFlag = 0;
static bool practice = false;
static unsigned char* imageBase = nullptr;
static std::array<unsigned char, 0x4f00> game{};
static std::array<unsigned char, 0x480> actor{}, local{}, other{};
static std::array<unsigned char, 0x4000> nonWorld{};
static std::array<unsigned char, 16> receiver{}, rule{}, state{}, active{}, body{};

static void need(bool value, const char* name) {
    ++checks;
    if (!value) { std::fprintf(stderr, "FAIL %s\n", name); std::exit(1); }
}
template<class T> static T& field(void* p, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(p) + offset);
}
static unsigned char* at(std::uintptr_t va) { return imageBase + va - 0x400000; }
static void branch(void* where, void* target, unsigned char opcode = 0xe9) {
    auto* code = static_cast<unsigned char*>(where);
    code[0] = opcode;
    field<std::uint32_t>(code, 1) = static_cast<std::uint32_t>(
        reinterpret_cast<std::uintptr_t>(target) - reinterpret_cast<std::uintptr_t>(code) - 5);
}
static void* world() { return game.data() + P::WorldInline; }
static bool scope(void* candidate) { return candidate == game.data() && !practice; }
static void* __thiscall findActor(void* scene, short id) {
    need(scene == world() && id == field<short>(actor.data(), P::ActorId), "retail FA5 actor lookup arguments");
    return actor.data();
}
static bool __thiscall visible(void* scene, short id) {
    need(scene == world() && id == field<short>(actor.data(), P::ActorId), "retail position predicate arguments");
    return true; // Force the real native placement call; do not mask a bad hook.
}
static void* __cdecl sender(int schema, void* packet) {
    need(schema == 0xfa5 && packet == body.data(), "retail sender builder arguments");
    return receiver.data(); // cdecl leaves arguments for the following thiscall.
}
static void __thiscall send(void* context, int schema, void* packet) {
    need(context == receiver.data() && schema == 0xfa5 && packet == body.data(), "retail send ABI");
    ++sends;
}
static void __thiscall cancel(void* target, int value) {
    need(target == actor.data() && value == 0, "native cancel arguments retained");
    ++cancelCalls;
    field<void*>(actor.data(), 0x404) = nullptr;
}
static void __thiscall hurt(void* owner, bool flag) {
    need(owner == state.data(), "native hurt-state arguments retained");
    // Retail uses SETNE AL then PUSH EAX: only the low bool byte is defined.
    ++hurtCalls; lastHurtFlag = flag ? 1u : 0u;
}
static void reset(bool isHost, unsigned short id = 300, unsigned short hostId = 264) {
    game.fill(0); actor.fill(0); local.fill(0); other.fill(0); nonWorld.fill(0);
    receiver.fill(0); rule.fill(0); state.fill(0); active.fill(0); body.fill(0);
    field<void*>(receiver.data(), 4) = game.data();
    field<void*>(game.data(), 0x4ea4) = rule.data();
    field<int>(rule.data(), 8) = 12;
    // world[0] is explicitly an owned non-world stand-in. The old MOV gate
    // reads its zero +3824 field; this is not asserted to be live vtable data.
    field<void*>(world(), 0) = nonWorld.data();
    field<void*>(world(), 0x37f8) = game.data();
    field<void*>(world(), P::LocalPlayer) = isHost ? local.data() : actor.data();
    field<void*>(world(), P::HostPlayer) = local.data();
    field<void*>(actor.data(), P::ActorScene) = world();
    field<void*>(actor.data(), P::ActorState) = state.data();
    field<void*>(state.data(), P::StateOwner) = actor.data();
    field<void*>(state.data(), 4) = active.data();
    field<unsigned>(active.data(), 0) = 0x7a21d0;
    // Live read-only snapshot: auxiliary 300, host actor 264 in the host's
    // own process. 0x328 is the session-wide actor key, not a room seat.
    field<short>(actor.data(), P::ActorId) = id;
    field<short>(local.data(), P::ActorId) = hostId;
    field<float>(actor.data(), P::ActorX) = 220.0f;
    field<float>(actor.data(), P::ActorY) = 100.0f;
    field<float>(actor.data(), P::ActorPrevX) = 219.0f;
    field<float>(actor.data(), P::ActorPrevY) = 99.0f;
    field<short>(body.data(), 0) = id;
    field<short>(body.data(), 6) = 217;
    field<short>(body.data(), 8) = 100;
    practice = false;
    hurtCalls = cancelCalls = sends = lastHurtFlag = 0;
}
static void dispatch() {
    using Handler = void (__thiscall*)(void*, int, void*);
    reinterpret_cast<Handler>(at(0x606df8))(receiver.data(), 0xfa5, body.data());
    need(hurtCalls == 1, "retail FA5 still reaches the hurt-state tail exactly once");
}
static void unchangedPosition() {
    need(field<float>(actor.data(), P::ActorX) == 220.0f &&
         field<float>(actor.data(), P::ActorPrevX) == 219.0f,
         "ordinary hit preserves both simulation position and previous position");
}
static void nativePosition() {
    need(field<float>(actor.data(), P::ActorX) == 217.0f &&
         field<float>(actor.data(), P::ActorPrevX) == 220.0f,
         "non-eligible hit executes the real native setter prefix");
}

int wmain(int argc, wchar_t** argv) {
    static_assert(sizeof(void*) == 4, "retail x86 ABI");
    need(argc == 2, "reviewed Client.exe path");
    std::ifstream file(std::filesystem::path(argv[1]), std::ios::binary);
    const std::vector<unsigned char> data{std::istreambuf_iterator<char>(file), {}};
    need(data.size() > 0x400, "read reviewed Client image");
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(data.data());
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(data.data() + dos->e_lfanew);
    const auto size = nt->OptionalHeader.SizeOfImage;
    imageBase = static_cast<unsigned char*>(VirtualAlloc(nullptr, size, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE));
    need(imageBase != nullptr, "owned relocated Client image");
    std::memcpy(imageBase, data.data(), nt->OptionalHeader.SizeOfHeaders);
    const auto* sections = IMAGE_FIRST_SECTION(nt);
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i)
        std::memcpy(imageBase + sections[i].VirtualAddress, data.data() + sections[i].PointerToRawData, sections[i].SizeOfRawData);
    const qqt_practice_latency::Image image{imageBase, size};
    need(P::Fa5Site(image) && P::PlaceBody(image) && P::WorldIsInline(image), "same-image native contracts");
    branch(at(0x5a287f), reinterpret_cast<void*>(&findActor));
    branch(at(0x404cc3), reinterpret_cast<void*>(&visible));
    branch(at(0x5a1de1), reinterpret_cast<void*>(&sender));
    branch(at(0x886494), reinterpret_cast<void*>(&send));
    branch(at(0x5adf5a), reinterpret_cast<void*>(&cancel));
    branch(at(0x5c08da), reinterpret_cast<void*>(&hurt));
    // Execute the unmodified coordinate-writing prefix, then a small owned
    // epilogue. The rest updates render/movement-list objects outside scope.
    constexpr unsigned char epilogue[] = {0x5f,0x5e,0x5b,0xc9,0xc2,0x08,0x00};
    std::memcpy(at(0x5ad360), epilogue, sizeof(epilogue));
    FlushInstructionCache(GetCurrentProcess(), imageBase, size);
    reset(false); dispatch(); nativePosition();
    reset(true); dispatch(); nativePosition();
    need(sends == 1, "host still forwards the original FA5 once");

    // Install production bytes transactionally. Only the copied-image CALL
    // needs its displacement adjusted from nominal VA to this private image.
    qqt_practice_latency::Transaction transaction(image);
    need(P::Plan(image, transaction) && P::RestoreFa5Gate(image, transaction) && transaction.commit(), "production two-site transaction");
    branch(at(P::Fa5PlaceCall), P::Thunk(), 0xe8);
    P::scopeQuery = &scope;
#if QQT_POSITION_WRITER_WITNESS
    // Force the diagnostic symbols into this witness build; the copied FA5
    // handler below still uses only the audited native setter path.
    QqtNativePositionObserver::positionObserver = &P::Observe;
#endif
    P::qqt_aphp_native_place = reinterpret_cast<decltype(P::qqt_aphp_native_place)>(at(P::NativePlace));
    FlushInstructionCache(GetCurrentProcess(), imageBase, size);
    P::qqt_aphp_keep_calls = P::qqt_aphp_keep_accepted = 0;
    reset(false); dispatch(); unchangedPosition();
    need(P::qqt_aphp_keep_calls == 1 && P::qqt_aphp_keep_accepted == 1,
         "keep boundary counts one aux call and one Keep return");
    reset(true); dispatch(); nativePosition();
    need(P::qqt_aphp_keep_calls == 2 && P::qqt_aphp_keep_accepted == 1,
         "native host path counts the call but no Keep return");
    need(sends == 1, "new host keeps normal network forwarding");
    reset(false); field<void*>(actor.data(), 0x404) = local.data(); dispatch(); unchangedPosition();
    need(cancelCalls == 1, "new aux retains native cancellation for a transformed actor");
    for (unsigned scenario = 0; scenario < 7; ++scenario) {
        reset(false);
        if (scenario == 0) body[0x0a] = 1;
        if (scenario == 1) field<unsigned>(active.data(), 0) = 0x7a2198;
        if (scenario == 2) field<int>(rule.data(), 8) = 7;
        if (scenario == 3) practice = true;
        if (scenario == 4) field<short>(actor.data(), P::ActorId) = field<short>(body.data(), 0) = 30300;
        if (scenario == 5) {
            field<void*>(world(), P::LocalPlayer) = local.data();
            field<void*>(world(), P::HostPlayer) = other.data();
        }
        if (scenario == 6) { field<void*>(world(), P::LocalPlayer) = actor.data(); field<void*>(world(), P::HostPlayer) = actor.data(); }
        dispatch();
        if (scenario <= 1) unchangedPosition();
        else nativePosition();
        if (scenario == 0) need(lastHurtFlag == 1, "real EBX trap flag still reaches the native tail without moving the aux");
    }
    reset(false); field<short>(body.data(), 6) = 100; dispatch(); unchangedPosition();
    // Repeated/very old hit positions are not a movement channel for this aux.
    for (unsigned i = 0; i < 100; ++i) {
        reset(false); field<short>(body.data(), 6) = static_cast<short>(i); dispatch(); unchangedPosition();
    }
    // Real identity domain through the copied instructions: 264 and 19999 keep
    // the auxiliary position, while the monster domain keeps the native setter.
    for (unsigned short id : {264, 19999}) {
        reset(false, id); dispatch(); unchangedPosition();
    }
    for (unsigned short id : {20000, 65535}) {
        reset(false, id); dispatch(); nativePosition();
    }
    need(VirtualFree(imageBase, 0, MEM_RELEASE) != FALSE, "release owned instruction image");
    std::printf("PASS native FA5 handler: %u checks; aux-only; live ids 300/264, host unchanged, repeated hits, real EBX flag and setter prefix; external boundaries stubbed; no game\n", checks);
    return 0;
}

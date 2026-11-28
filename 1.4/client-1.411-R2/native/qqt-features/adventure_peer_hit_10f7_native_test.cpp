// Owned x86 fixture for the 0x10F7 NotifyPropTrigger coordinate writeback.
//
// It executes the complete copied retail handler 0x601C7B..0x601D86, the two
// existing v7 blocks 0x623580 / 0x6235A0 and the real 0x5AD322 coordinate-write
// prefix, all taken from the pinned Client.exe. Trigger lookup, actor lookup,
// the per-row native effect 0x5F0559, the per-trigger init 0x5F98C9 and the
// 0x622390 error reporter are explicit stubs with their real calling contracts.
//
// 0x10F7 is the generic prop/trap trigger sync (NotifyPropTrigger), not a
// bubble-only message: body count at +0x13, 11-byte affected rows at +0x14
// (PlayerID u16, PosX u32, PosY u32, Dir u8). This fixture is not game
// acceptance; it never starts the game.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST
#include "adventure_peer_hit_position.h"
#include <array>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <vector>

namespace P = QqtAdventurePeerHitPosition;
#if defined(QQT_ADVENTURE_PEER_HIT_10F7) && QQT_ADVENTURE_PEER_HIT_10F7
#define HAVE_10F7_HOOK 1
#else
// The pre-change header has no 0x10F7 redirection. The same regression must
// still compile and then fail at the first own-aux position assertion.
#define HAVE_10F7_HOOK 0
#endif

static unsigned checks = 0;
static void need(bool value, const char* name) {
    ++checks;
    if (!value) { std::fprintf(stderr, "FAIL %s\n", name); std::exit(1); }
}
template<class T> static T& field(void* p, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(p) + offset);
}
static unsigned char* imageBase = nullptr;
static unsigned char* at(std::uintptr_t va) { return imageBase + va - 0x400000; }
static void branch(void* where, void* target, unsigned char opcode = 0xe9) {
    auto* code = static_cast<unsigned char*>(where);
    code[0] = opcode;
    field<std::uint32_t>(code, 1) = static_cast<std::uint32_t>(
        reinterpret_cast<std::uintptr_t>(target) - reinterpret_cast<std::uintptr_t>(code) - 5);
}

// ---- owned objects -------------------------------------------------------
static std::array<unsigned char, 0x4f00> game{};
static std::array<unsigned char, 0x480> own{}, remote{}, npc{}, hostActor{};
static std::array<unsigned char, 16> receiver{}, rule{}, ownState{}, remoteState{},
    npcState{}, hostState{};
static std::array<unsigned char, 0x100> body{};
static std::array<unsigned char, 0x100> trigger{};
// Replacement-boundary state lives before reset() so every case starts clean.
static unsigned triggerInitCalls = 0, rowEffectCalls = 0, reportCalls = 0;
static short lastRowId = 0;
static void* triggerLookupResult = nullptr;
static void* triggerFallbackResult = nullptr;
static void* forcedActor = nullptr;
static unsigned actorLookupCalls = 0;
static void* worldAddress() { return game.data() + P::WorldInline; }

static bool practice = false;
static bool hostProcess = false;
static bool scopeBound = true;
static bool scope(void* candidate) {
    return scopeBound && candidate == game.data() && !practice;
}
static void initActor(void* actor, void* state, unsigned short id, float x, float y,
                      float previousX, float previousY) {
    field<void*>(actor, P::ActorScene) = worldAddress();
    field<void*>(actor, P::ActorState) = state;
    field<void*>(state, P::StateOwner) = actor;
    field<unsigned short>(actor, P::ActorId) = id;
    field<float>(actor, P::ActorX) = x;
    field<float>(actor, P::ActorY) = y;
    field<float>(actor, P::ActorPrevX) = previousX;
    field<float>(actor, P::ActorPrevY) = previousY;
}
static void reset(bool isHostProcess = false) {
    game.fill(0); own.fill(0); remote.fill(0); npc.fill(0); hostActor.fill(0);
    receiver.fill(0); rule.fill(0); ownState.fill(0); remoteState.fill(0);
    npcState.fill(0); hostState.fill(0); body.fill(0); trigger.fill(0);
    hostProcess = isHostProcess;
    practice = false;
    scopeBound = true;
    // Every replacement boundary starts from a clean, explicit state.
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    forcedActor = nullptr;
    triggerInitCalls = rowEffectCalls = reportCalls = actorLookupCalls = 0;
    lastRowId = 0;
#if HAVE_10F7_HOOK
    P::qqt_aphp_10f7_calls = P::qqt_aphp_10f7_accepted = 0;
#endif
    field<void*>(receiver.data(), 4) = game.data();
    field<void*>(worldAddress(), P::SceneGame) = game.data();
    field<void*>(worldAddress(), P::LocalPlayer) = isHostProcess ? hostActor.data() : own.data();
    field<void*>(worldAddress(), P::HostPlayer) = hostActor.data();
    field<void*>(game.data(), P::RulePointer) = rule.data();
    field<unsigned>(rule.data(), 8) = 12;
    initActor(own.data(), ownState.data(), 300, 220.0f, 100.0f, 219.0f, 99.0f);
    initActor(remote.data(), remoteState.data(), 264, 800.0f, 900.0f, 799.0f, 899.0f);
    initActor(npc.data(), npcState.data(), 30300, 500.0f, 600.0f, 499.0f, 599.0f);
    initActor(hostActor.data(), hostState.data(), 264, 640.0f, 640.0f, 639.0f, 639.0f);
    // NotifyPropTrigger body: PropGUID, GameTime, UserID, PosX, PosY, Dir,
    // count at +0x13 and affected rows at +0x14 (stride 0x0B). TypeID sits at
    // the fixed +0x82 offset the native fallback lookup reads.
    field<unsigned>(body.data(), 0) = 0x11223344;
    field<unsigned>(body.data(), 4) = 0x55667788;
    field<unsigned short>(body.data(), 8) = 300;
    field<unsigned>(body.data(), 0x82) = 0x99aabbcc;
}
static unsigned char* rowAt(unsigned index) { return body.data() + 0x14 + index * 0x0b; }
static void setRow(unsigned index, unsigned short playerId, int posX, int posY, unsigned char dir) {
    auto* row = rowAt(index);
    field<unsigned short>(row, 0) = playerId;
    field<int>(row, 2) = posX;
    field<int>(row, 6) = posY;
    row[10] = dir;
}
static void setCount(unsigned count) { field<unsigned char>(body.data(), 0x13) = count; }
static bool sameAs(void* actor, float x, float y, float previousX, float previousY) {
    return field<float>(actor, P::ActorX) == x && field<float>(actor, P::ActorY) == y &&
        field<float>(actor, P::ActorPrevX) == previousX &&
        field<float>(actor, P::ActorPrevY) == previousY;
}
static bool pendingSet(void* actor) { return field<unsigned>(actor, P::ActorPending) == 1; }
static unsigned char dirOf(void* actor) {
    return field<unsigned char>(actor, 0x3b4);
}

// ---- replacement boundaries (real contracts, fake bodies) ----------------
static void* __thiscall triggerLookup(void* context, int propGuid) {
    need(context == static_cast<unsigned char*>(worldAddress()) + 0x3b20,
         "trigger lookup receives world+0x3b20");
    need(propGuid == 0x11223344, "trigger lookup receives the PropGUID body dword");
    return triggerLookupResult;
}
static void* __thiscall triggerFallback(void* context, short userId, int typeId) {
    need(context == static_cast<unsigned char*>(worldAddress()) + 0x3b20,
         "trigger fallback receives world+0x3b20");
    need(userId == 300, "trigger fallback receives the UserID body word");
    need(typeId == static_cast<int>(0x99aabbcc), "trigger fallback receives the TypeID body dword");
    return triggerFallbackResult;
}
static void* actorFor(short id) {
    if (forcedActor) return forcedActor;
    if (hostProcess) return id == 264 ? hostActor.data() : nullptr;
    if (id == 300) return own.data();
    if (id == 264) return remote.data();
    if (id == static_cast<short>(30300)) return npc.data();
    return nullptr;
}
static void* __thiscall findActor(void* world, short id) {
    need(world == worldAddress(), "actor lookup receives the inline world");
    ++actorLookupCalls;
    return actorFor(id);
}
static void* __thiscall findActorFallback(void* world, short id) {
    need(world == worldAddress(), "actor lookup fallback receives the inline world");
    return actorFor(id);
}
static void __thiscall rowEffect(void* object, short playerId) {
    need(object == trigger.data(), "per-row native effect receives the trigger object");
    ++rowEffectCalls;
    lastRowId = playerId;
}
static void __thiscall triggerInit(void* object) {
    need(object == trigger.data(), "per-trigger init receives the trigger object");
    ++triggerInitCalls;
}
static void __cdecl reportFailure(const void* first, const void* second) {
    need(first != nullptr && second != nullptr, "error reporter receives both messages");
    ++reportCalls;
}

// ---- handler invocation with an exact stack observation ------------------
// The naked trampoline loads these by name and the C++ side asserts the values
// it recorded, so both the compiler and the reader see real uses.
// External linkage: the naked trampolines address these by name, and the
// C++ side asserts what the trampoline actually loaded.
void* callTarget = nullptr, *callReceiver = nullptr, *callBody = nullptr;
unsigned espSaved = 0, espBeforeCall = 0, espAfterCall = 0;
extern "C" __attribute__((naked)) void callTriggerHandler() {
    __asm__ volatile(
        "pushal\n\t"
        "movl %esp, espSaved\n\t"
        "movl %esp, espBeforeCall\n\t"
        "pushl callBody\n\t"
        "pushl $0x10f7\n\t"
        "movl callReceiver, %ecx\n\t"
        "call *callTarget\n\t"
        "movl %esp, espAfterCall\n\t"
        "movl espSaved, %esp\n\t"
        "popal\n\t"
        "ret\n\t");
}
static unsigned x87Depth() {
    struct Environment { std::uint32_t control, status, tag, instruction, code, offset,
        data, dataSegment; } environment{};
    __asm__ volatile("fnstenv %0" : "=m"(environment));
    unsigned depth = 0;
    for (unsigned index = 0; index < 8; ++index)
        if (((environment.tag >> (2 * index)) & 3) != 3) ++depth;
    return depth;
}
static void dispatch() {
    callReceiver = receiver.data();
    callBody = body.data();
    const unsigned depthBefore = x87Depth();
    callTriggerHandler();
    need(callTarget == at(0x601c7b), "handler trampoline calls the copied 0x10F7 entry");
    need(callReceiver == receiver.data() && callBody == body.data(),
         "handler trampoline passes the receiver and the trigger body");
    need(espSaved != 0, "handler trampoline records the caller stack");
    need(espAfterCall == espBeforeCall, "0x10F7 handler returns with the caller's stack pointer");
    need(x87Depth() == depthBefore, "0x10F7 handler leaves the x87 stack depth unchanged");
}

#if HAVE_10F7_HOOK
// ---- direct thunk ABI observation ---------------------------------------
void* hookTarget = nullptr, *hookThis = nullptr, *hookRowBase = nullptr;
float hookX = 0.0f, hookY = 0.0f;
unsigned hookHost = 0;
// Two live x87 values (depth 2) must survive the thunk in the same order, and
// the control word must not change. Depth 0 alone would not prove that.
float hookSeed0 = 123.5f, hookSeed1 = -45.25f;
float hookSt0 = 0.0f, hookSt1 = 0.0f;
unsigned short hookControlBefore = 0, hookControlAfter = 0;
unsigned hookEspBefore = 0, hookEspAfter = 0;
unsigned hookRegs[7] = {};
unsigned hookFlagsBefore = 0, hookFlagsAfter = 0;
extern "C" __attribute__((naked)) void callCoordinateHook() {
    __asm__ volatile(
        "pushfl\n\t"
        "pushal\n\t"
        "movl %esp, hookHost\n\t"
        "movl $0x11111111, %eax\n\t"
        "movl $0x22222222, %ebx\n\t"
        "movl $0x44444444, %edx\n\t"
        "movl $0x66666666, %edi\n\t"
        "movl $0x77777777, %ebp\n\t"
        "flds hookSeed0\n\t" // live ST1 seed
        "flds hookSeed1\n\t" // live ST0 seed, depth 2 across the call
        "fnstcw hookControlBefore\n\t"
        "movl hookRowBase, %esi\n\t"
        "addl $2, %esi\n\t"
        "movl %esp, hookEspBefore\n\t"
        "subl $8, %esp\n\t"
        "flds hookY\n\t"
        "fstps 4(%esp)\n\t"
        "flds hookX\n\t"
        "fstps (%esp)\n\t"
        "pushfl\n\t"
        "popl hookFlagsBefore\n\t"
        "movl hookThis, %ecx\n\t"
        "call *hookTarget\n\t"
        "movl %esp, hookEspAfter\n\t"
        "fnstcw hookControlAfter\n\t"
        "fstps hookSt0\n\t" // ST0 must still be the second seed
        "fstps hookSt1\n\t" // ST1 must still be the first seed
        "movl %eax, hookRegs+0\n\t"
        "movl %ecx, hookRegs+4\n\t"
        "movl %edx, hookRegs+8\n\t"
        "movl %ebx, hookRegs+12\n\t"
        "movl %esi, hookRegs+16\n\t"
        "movl %edi, hookRegs+20\n\t"
        "movl %ebp, hookRegs+24\n\t"
        "pushfl\n\t"
        "popl hookFlagsAfter\n\t"
        "movl hookHost, %esp\n\t"
        "popal\n\t"
        "popfl\n\t"
        "ret\n\t");
}
static void callHook(void* actor, unsigned char* rowBase, float x, float y) {
    hookThis = actor;
    hookRowBase = rowBase;
    hookX = x;
    hookY = y;
    callCoordinateHook();
}
#endif // HAVE_10F7_HOOK

int wmain(int argc, wchar_t** argv) {
    static_assert(sizeof(void*) == 4, "retail x86 ABI");
    need(argc == 2, "reviewed Client.exe path");
    std::ifstream file(std::filesystem::path(argv[1]), std::ios::binary);
    const std::vector<unsigned char> data{std::istreambuf_iterator<char>(file), {}};
    need(data.size() > 0x400, "read reviewed Client image");
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(data.data());
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(data.data() + dos->e_lfanew);
    const auto size = nt->OptionalHeader.SizeOfImage;
    imageBase = static_cast<unsigned char*>(VirtualAlloc(nullptr, size,
        MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE));
    need(imageBase != nullptr, "owned relocated Client image");
    std::memcpy(imageBase, data.data(), nt->OptionalHeader.SizeOfHeaders);
    const auto* sections = IMAGE_FIRST_SECTION(nt);
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i)
        std::memcpy(imageBase + sections[i].VirtualAddress,
                    data.data() + sections[i].PointerToRawData, sections[i].SizeOfRawData);
    const qqt_practice_latency::Image image{imageBase, size};

    // The fixture itself owns the phase-1 byte check so the baseline header
    // still runs the same code: handler prologue, the single coordinate CALL
    // and the retained interior jumps.
    const unsigned char handlerHead[] = {0x55,0x8b,0xec,0x51,0x51,0x53,0x8b,0x59,0x04};
    const unsigned char caveEntry[] = {0xe9,0x68,0x18,0x02,0x00};
    need(!std::memcmp(at(0x601c7b), handlerHead, sizeof(handlerHead)),
         "pinned 0x10F7 handler prologue");
    need(!std::memcmp(at(0x601d33), caveEntry, sizeof(caveEntry)),
         "pinned 0x10F7 handler still enters the v7 trigger cave");
    need(image.branch(0x601d59, 0x5ad322, 0xe8),
         "pinned 0x10F7 coordinate call targets 0x5AD322");
    need(P::PlaceBody(image), "pinned 0x5AD322 coordinate-write prefix");

    // Replacement boundaries: engine lookups, the per-row/per-trigger native
    // bodies and the error reporter. The real caves stay as shipped bytes.
    branch(at(0x5dbf05), reinterpret_cast<void*>(&triggerLookup));
    branch(at(0x5dbaf4), reinterpret_cast<void*>(&triggerFallback));
    branch(at(0x5a287f), reinterpret_cast<void*>(&findActor));
    branch(at(0x5c7138), reinterpret_cast<void*>(&findActorFallback));
    branch(at(0x5f0559), reinterpret_cast<void*>(&rowEffect));
    branch(at(0x5f98c9), reinterpret_cast<void*>(&triggerInit));
    branch(at(0x622390), reinterpret_cast<void*>(&reportFailure));
    // Execute the deployed coordinate-write prefix, then an owned epilogue;
    // the shipped continuation (render/movement lists) is out of scope here.
    constexpr unsigned char setterEpilogue[] = {0x5f,0x5e,0x5b,0xc9,0xc2,0x08,0x00};
    std::memcpy(at(0x5ad360), setterEpilogue, sizeof(setterEpilogue));

#if HAVE_10F7_HOOK
    need(P::PropTriggerSite(image), "header accepts the pinned 0x10F7 handler/caves/setup bytes");
    {
        const unsigned char saved = *at(0x601d59 + 4);
        *at(0x601d59 + 4) = static_cast<unsigned char>(saved ^ 0xff);
        need(!P::PropTriggerSite(image), "a drifted 0x10F7 handler byte is rejected");
        *at(0x601d59 + 4) = saved;
    }
#endif
    {
        // Exactly the production plan: FA5 call, 0x10F7 call and the 15-byte
        // gate restore in one transaction.
        qqt_practice_latency::Transaction transaction(image);
        need(P::Plan(image, transaction) && P::RestoreFa5Gate(image, transaction) &&
             transaction.commit(), "single transaction installs FA5 and 0x10F7 call sites");
#if HAVE_10F7_HOOK
        need(transaction.size() == 5, "transaction carries five reviewed writes");
#endif
        // Only the owned-image displacement from nominal VA to this copy.
        branch(at(P::Fa5PlaceCall), P::Thunk(), 0xe8);
#if HAVE_10F7_HOOK
        branch(at(P::PropTriggerPlaceCall), P::TenF7Thunk(), 0xe8);
#endif
    }
    FlushInstructionCache(GetCurrentProcess(), imageBase, size);
    P::scopeQuery = &scope;
    P::qqt_aphp_native_place = reinterpret_cast<decltype(P::qqt_aphp_native_place)>(at(P::NativePlace));
    callTarget = at(0x601c7b);
#if HAVE_10F7_HOOK
    hookTarget = P::TenF7Thunk();
    P::qqt_aphp_10f7_calls = P::qqt_aphp_10f7_accepted = 0;
#endif

    // 1. First trigger of this object, own auxiliary row: only the coordinate
    // setter is skipped. Pending, Dir tail, per-row effect, per-trigger init
    // and the processed flag all stay native.
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    setCount(1);
    setRow(0, 300, 217, 101, 3);
    dispatch();
    need(sameAs(own.data(), 220.0f, 100.0f, 219.0f, 99.0f),
         "own aux keeps current and previous position on the first trigger");
    need(pendingSet(own.data()), "own aux pending flag 0x478 stays native");
    need(dirOf(own.data()) == 3, "own aux Dir/state tail 0x3B4 stays native");
    need(trigger[0x8a] == 1, "trigger object is marked processed after the handler");
    need(rowEffectCalls == 1 && lastRowId == 300, "per-row native effect still runs once for the own row");
    need(triggerInitCalls == 1, "per-trigger native init still runs once");
    need(actorLookupCalls == 1, "row identity lookup still runs once");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 1 && P::qqt_aphp_10f7_accepted == 1,
         "one own-aux trigger call keeps its coordinate write");
#endif

    // 2. Second notification of the same already-processed trigger: the v7
    // cave skips the row before the coordinate call (native behaviour kept).
    dispatch();
    need(sameAs(own.data(), 220.0f, 100.0f, 219.0f, 99.0f), "duplicate trigger notification keeps the own position");
    need(rowEffectCalls == 1 && triggerInitCalls == 1, "duplicate notification repeats neither init nor per-row effect");
    need(trigger[0x8a] == 1, "processed flag stays set");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 1 && P::qqt_aphp_10f7_accepted == 1,
         "duplicate notification never reaches the coordinate call");
#endif

    // 3. Host process: its own actor must keep the native write.
    reset(true);
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    setCount(1);
    setRow(0, 264, 700, 640, 4);
    dispatch();
    need(sameAs(hostActor.data(), 700.0f, 640.0f, 640.0f, 640.0f),
         "host keeps the native coordinate write");
    need(pendingSet(hostActor.data()) && dirOf(hostActor.data()) == 4, "host pending/Dir tails stay native");
    need(triggerInitCalls == 1 && rowEffectCalls == 1, "host trigger side effects stay native");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 1 && P::qqt_aphp_10f7_accepted == 0,
         "host trigger call is counted but never kept");
#endif

    // 4. Auxiliary process, remote player row.
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    setCount(1);
    setRow(0, 264, 701, 801, 5);
    dispatch();
    need(sameAs(remote.data(), 701.0f, 801.0f, 800.0f, 900.0f),
         "remote player row keeps the native coordinate write");
    need(sameAs(own.data(), 220.0f, 100.0f, 219.0f, 99.0f), "remote row leaves the own aux untouched");
    need(pendingSet(remote.data()) && dirOf(remote.data()) == 5, "remote pending/Dir tails stay native");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 1 && P::qqt_aphp_10f7_accepted == 0,
         "remote trigger call is counted but never kept");
#endif

    // 5. Monster/NPC identity domain.
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    setCount(1);
    setRow(0, 30300, 410, 510, 6);
    dispatch();
    need(sameAs(npc.data(), 410.0f, 510.0f, 500.0f, 600.0f),
         "monster row keeps the native coordinate write");
    need(pendingSet(npc.data()) && dirOf(npc.data()) == 6, "monster pending/Dir tails stay native");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 1 && P::qqt_aphp_10f7_accepted == 0,
         "monster trigger call is counted but never kept");
#endif

    // 6. Competitive / practice / non-adventure rule modes.
    for (unsigned mode : {0u, 7u, 11u}) {
        reset();
        triggerLookupResult = trigger.data();
        triggerFallbackResult = trigger.data();
        field<unsigned>(rule.data(), 8) = mode;
        setCount(1);
        setRow(0, 300, 217, 101, 3);
        dispatch();
        need(sameAs(own.data(), 217.0f, 101.0f, 220.0f, 100.0f),
             "competitive/practice rule mode keeps the native coordinate write");
#if HAVE_10F7_HOOK
        need(P::qqt_aphp_10f7_calls == 1 && P::qqt_aphp_10f7_accepted == 0,
             "non-adventure rule mode is counted but never kept");
#endif
    }
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    practice = true;
    setCount(1);
    setRow(0, 300, 217, 101, 3);
    dispatch();
    need(sameAs(own.data(), 217.0f, 101.0f, 220.0f, 100.0f),
         "practice scope keeps the native coordinate write");
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    scopeBound = false;
    setCount(1);
    setRow(0, 300, 217, 101, 3);
    dispatch();
    need(sameAs(own.data(), 217.0f, 101.0f, 220.0f, 100.0f),
         "unbound scene scope keeps the native coordinate write");

    // 7. Multi-row trigger: own + remote + monster in one payload. Only the
    // own row skips the setter; iteration, pending and Dir tails cover all.
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    trigger[0x8a] = 0;
    setCount(3);
    setRow(0, 300, 217, 101, 3);
    setRow(1, 264, 701, 801, 5);
    setRow(2, 30300, 410, 510, 6);
    dispatch();
    need(sameAs(own.data(), 220.0f, 100.0f, 219.0f, 99.0f), "multi-row own aux row keeps its position");
    need(sameAs(remote.data(), 701.0f, 801.0f, 800.0f, 900.0f), "multi-row remote row keeps the native write");
    need(sameAs(npc.data(), 410.0f, 510.0f, 500.0f, 600.0f), "multi-row monster row keeps the native write");
    need(pendingSet(own.data()) && pendingSet(remote.data()) && pendingSet(npc.data()),
         "multi-row pending flags stay native for every row");
    need(dirOf(own.data()) == 3 && dirOf(remote.data()) == 5 && dirOf(npc.data()) == 6,
         "multi-row Dir tails stay native for every row");
    need(rowEffectCalls == 3 && lastRowId == 30300, "multi-row per-row native effect runs for every row");
    need(triggerInitCalls == 1, "multi-row trigger init still runs once");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 3 && P::qqt_aphp_10f7_accepted == 1,
         "multi-row counts three trigger calls and one kept write");
#endif

    // 8. Row identity mismatch (lookup returns this actor for a different
    // PlayerID): the own-only predicate must fall through to native.
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    forcedActor = own.data();
    setCount(1);
    setRow(0, 301, 217, 101, 3);
    dispatch();
    need(sameAs(own.data(), 217.0f, 101.0f, 220.0f, 100.0f),
         "mismatched row PlayerID keeps the native coordinate write");
    need(pendingSet(own.data()) && dirOf(own.data()) == 3, "mismatched row still applies pending/Dir tails");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 1 && P::qqt_aphp_10f7_accepted == 0,
         "mismatched row PlayerID is counted but never kept");
#endif

    // 9. Missing actor for the row: the handler skips the row entirely.
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    setCount(1);
    setRow(0, 9999, 217, 101, 3);
    dispatch();
    need(sameAs(own.data(), 220.0f, 100.0f, 219.0f, 99.0f), "unknown row actor leaves every actor untouched");
    need(!pendingSet(own.data()) && dirOf(own.data()) == 0 && rowEffectCalls == 0,
         "unknown row actor skips the per-row effect and its tails");
    need(trigger[0x8a] == 1, "trigger object is still marked processed");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 0, "unknown row actor never reaches the coordinate call");
#endif

    // 10. Foreign scene and foreign state owner.
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    trigger[0x8a] = 0;
    field<void*>(own.data(), P::ActorScene) = game.data(); // not game+0x1310
    setCount(1);
    setRow(0, 300, 217, 101, 3);
    dispatch();
    need(sameAs(own.data(), 217.0f, 101.0f, 220.0f, 100.0f),
         "foreign scene keeps the native coordinate write");
    reset();
    triggerLookupResult = trigger.data();
    triggerFallbackResult = trigger.data();
    trigger[0x8a] = 0;
    field<void*>(ownState.data(), P::StateOwner) = remote.data();
    setCount(1);
    setRow(0, 300, 217, 101, 3);
    dispatch();
    need(sameAs(own.data(), 217.0f, 101.0f, 220.0f, 100.0f),
         "foreign state owner keeps the native coordinate write");

    // 11. Missing trigger object: the handler takes its error branch and no
    // actor is written at all.
    reset();
    triggerLookupResult = nullptr;
    triggerFallbackResult = nullptr;
    setCount(1);
    setRow(0, 300, 217, 101, 3);
    dispatch();
    need(reportCalls == 1, "missing trigger object reaches the native error reporter");
    need(sameAs(own.data(), 220.0f, 100.0f, 219.0f, 99.0f), "missing trigger object writes no actor");
    need(!pendingSet(own.data()) && dirOf(own.data()) == 0 && rowEffectCalls == 0,
         "missing trigger object skips every row");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 0, "missing trigger object never reaches the coordinate call");
#endif

    // 12. Fallback lookup path still reaches the same own-only decision.
    reset();
    triggerLookupResult = nullptr;
    triggerFallbackResult = trigger.data();
    setCount(1);
    setRow(0, 300, 217, 101, 3);
    dispatch();
    need(sameAs(own.data(), 220.0f, 100.0f, 219.0f, 99.0f), "fallback trigger lookup keeps the own position");
    need(pendingSet(own.data()) && dirOf(own.data()) == 3, "fallback trigger lookup keeps the tails");
#if HAVE_10F7_HOOK
    need(P::qqt_aphp_10f7_calls == 1 && P::qqt_aphp_10f7_accepted == 1,
         "fallback trigger lookup keeps the coordinate write");
#endif

#if HAVE_10F7_HOOK
    // 13. Direct call contract of the installed coordinate thunk: flags, all
    // GP registers, the x87 depth and the RET 8 stack cleanup.
    reset();
    P::qqt_aphp_10f7_calls = P::qqt_aphp_10f7_accepted = 0;
    std::array<unsigned char, 0x20> directRow{};
    field<unsigned short>(directRow.data(), 0) = 300;
    need(hookTarget == P::TenF7Thunk(), "direct hook observation uses the installed coordinate thunk");
    callHook(own.data(), directRow.data(), 217.0f, 101.0f);
    need(hookThis == own.data() && hookRowBase == directRow.data(),
         "coordinate thunk receives the actor and the row identity pointer");
    need(hookX == 217.0f && hookY == 101.0f, "coordinate thunk receives the trigger PosX/PosY floats");
    need(hookHost != 0, "coordinate thunk trampoline records the host stack pointer");
    need(hookEspAfter == hookEspBefore, "kept thunk call performs the RET 8 stack cleanup");
    need(hookRegs[0] == 0x11111111 && hookRegs[2] == 0x44444444 && hookRegs[3] == 0x22222222 &&
         hookRegs[5] == 0x66666666 && hookRegs[6] == 0x77777777,
         "kept thunk call preserves the general-purpose registers");
    need(hookRegs[1] == reinterpret_cast<unsigned>(own.data()), "kept thunk call preserves the thiscall target in ECX");
    need(hookRegs[4] == reinterpret_cast<unsigned>(directRow.data()) + 2,
         "kept thunk call preserves the row pointer in ESI");
    need(hookFlagsAfter == hookFlagsBefore, "kept thunk call preserves EFLAGS");
    need(hookSt0 == hookSeed1 && hookSt1 == hookSeed0,
         "kept thunk call preserves two live x87 ST values in the same order");
    need(hookControlBefore == hookControlAfter,
         "kept thunk call preserves the x87 control word");
    need(sameAs(own.data(), 220.0f, 100.0f, 219.0f, 99.0f), "kept thunk call writes no coordinate");
    need(P::qqt_aphp_10f7_calls == 1 && P::qqt_aphp_10f7_accepted == 1,
         "direct kept thunk call counts one call and one keep");

    const unsigned depthBefore = x87Depth();
    field<unsigned short>(directRow.data(), 0) = 264;
    callHook(remote.data(), directRow.data(), 701.0f, 801.0f);
    need(x87Depth() == depthBefore, "native thunk call leaves the x87 stack depth unchanged");
    need(hookEspAfter == hookEspBefore, "native thunk call performs the RET 8 stack cleanup");
    need(hookRegs[3] == 0x22222222 && hookRegs[4] == reinterpret_cast<unsigned>(directRow.data()) + 2 &&
         hookRegs[5] == 0x66666666 && hookRegs[6] == 0x77777777,
         "native thunk call preserves the callee-saved registers");
    need(hookSt0 == hookSeed1 && hookSt1 == hookSeed0,
         "native thunk call preserves two live x87 ST values in the same order");
    need(hookControlBefore == hookControlAfter,
         "native thunk call preserves the x87 control word");
    need(sameAs(remote.data(), 701.0f, 801.0f, 800.0f, 900.0f),
         "native thunk call executes the audited coordinate-write prefix");
    need(P::qqt_aphp_10f7_calls == 2 && P::qqt_aphp_10f7_accepted == 1,
         "direct native thunk call is counted but never kept");

    // 14. The FA5 keep counters stay independent of the 0x10F7 counters.
    need(P::qqt_aphp_keep_calls == 0 && P::qqt_aphp_keep_accepted == 0,
         "0x10F7 traffic never increments the FA5 keep counters");
#endif

    need(VirtualFree(imageBase, 0, MEM_RELEASE) != FALSE, "release owned instruction image");
#if HAVE_10F7_HOOK
    std::printf("PASS native 0x10F7 prop-trigger handler: %u checks; own-aux coordinate setter skipped, "
                "pending/Dir tails, per-row effect, init and duplicate gate kept; host/remote/NPC/rule/scene/"
                "state/row-mismatch native; external lookups stubbed; no game\n", checks);
#else
    std::printf("UNEXPECTED PASS without the 0x10F7 hook: %u checks\n", checks);
#endif
    return 0;
}

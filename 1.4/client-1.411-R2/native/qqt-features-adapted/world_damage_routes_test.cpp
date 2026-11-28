// Production wrapper against owned native stand-ins. No running-game claim.
#define QQT_NPC_PREDICTION_TEST
#define QQT_GAMEPLAY_TEST
#define QQT_TURN_TEST_GLOBALS
#define QQT_CHECKPOINT_OWNED_FIXTURE_LAYER 0x28006a78u
#include "features.cpp"
#include <cassert>

static unsigned char testGame[0x5400]{}, testRule[16]{}, testListener[16]{}, testActor[0x800]{};
static unsigned scans = 0;
static void __thiscall contactNative(void* listener, void* actor) {
    assert(listener == testListener && actor == testActor);
    ++scans;
}
static uintptr_t gameplayTestAddress(uintptr_t address) {
    assert(address == 0x615e6d);
    return reinterpret_cast<uintptr_t>(&contactNative);
}
int main() {
    static_assert(sizeof(void*) == 4, "native x86 ABI");
    // The checkpoint adapter has a separate, already supported fixture layer.
    // Allocate that declared address rather than reading the real Client's
    // literal 806A78 object from a standalone executable.
    void* checkpointLayer = VirtualAlloc(reinterpret_cast<void*>(0x28000000u),
        0x60000, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    assert(checkpointLayer == reinterpret_cast<void*>(0x28000000u));
    field<void*>(practice_checkpoint::layer(), 0x7d4) = testGame;
    field<unsigned char>(practice_checkpoint::layer(), 0x56f04) = 1;
    worldDamageInstalled = true;
    field<void*>(clientLayer(), 0x7d4) = testGame;
    field<unsigned char>(clientLayer(), 0x56f04) = 1;
    field<void*>(testGame, 0x4ea4) = testRule;
    field<int>(testRule, 8) = 12;
    field<int>(testGame, 8) = 1;
    field<void*>(testListener, 4) = testGame;
    localOperationConstructedGame = testGame;
    localOperationSceneGeneration = 1;
    // activeFrameCap fails closed in the standalone fixture (module base is
    // not 400000). The real dispatcher consequently uses its ordinary NPC
    // plan; the separate cadence fixture covers the 1024-specific phase.
    for (uint32_t ms = 0; ms < 1000; ++ms) {
        field<uint32_t>(testGame, 0x4b48) = ms;
        const bool owner = beginWorldDamageFrame(testGame, 1);
        assert(owner);
        assert(!beginWorldDamageFrame(testGame, 1)); // reentrant owner retained
        for (unsigned actor = 0; actor < 96; ++actor)
            worldContactDamage(testListener, nullptr, testActor);
        endWorldDamageFrame(false);
        assert(worldDamageFrameGame == testGame);
        endWorldDamageFrame(owner);
        assert(!worldDamageFrameGame);
    }
    std::fprintf(stderr, "scans=%u calls=%llu skip=%llu pass=%llu\n", scans,
        static_cast<unsigned long long>(worldDamageCounters.calls),
        static_cast<unsigned long long>(worldDamageCounters.skipped),
        static_cast<unsigned long long>(worldDamageCounters.passthrough));
    assert(scans == 64 && worldDamageCounters.calls == 96000);
    assert(worldDamageCounters.skipped == 96000 - 64);
    worldContactDamage(testListener, nullptr, testActor); // no owning game tick
    assert(scans == 65 && worldDamageCounters.passthrough == 1);
    // A same-address scene reconstruction does not retain a used listener.
    ++localOperationSceneGeneration;
    field<uint32_t>(testGame, 0x4b48) = 15;
    bool owner = beginWorldDamageFrame(testGame, 1);
    worldContactDamage(testListener, nullptr, testActor);
    worldContactDamage(testListener, nullptr, testActor);
    endWorldDamageFrame(owner);
    assert(scans == 66);
    // Previously recorded journals keep their original callback frequency.
    practice_checkpoint::g_phase = practice_checkpoint::Phase::Replay;
    practice_checkpoint::setLegacyDamageCadence(true);
    owner = beginWorldDamageFrame(testGame, 1);
    for (unsigned i = 0; i < 96; ++i) worldContactDamage(testListener, nullptr, testActor);
    endWorldDamageFrame(owner);
    assert(scans == 162);
    assert(VirtualFree(checkpointLayer, 0, MEM_RELEASE));
    std::puts("PASS production damage wrapper: 96000 callbacks -> 64 scans, native fallback, lifecycle and legacy replay");
}

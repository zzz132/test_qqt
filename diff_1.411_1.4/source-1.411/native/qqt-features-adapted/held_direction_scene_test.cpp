// The real rule wrapper and keyboard Poll run against a test device and clock.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cassert>

static DWORD sampleTime;
static bool foreground = true;
static DWORD fixtureWindowPID(HWND, DWORD* pid) {
    if (pid) *pid = foreground ? GetCurrentProcessId() : 0;
    return 1;
}
#define GetWindowThreadProcessId fixtureWindowPID
#define GetTickCount() sampleTime
#define QQT_NPC_PREDICTION_TEST
#define QQT_GAMEPLAY_TEST
#define QQT_TURN_TEST_GLOBALS
#define QQT_CHECKPOINT_OWNED_FIXTURE_LAYER 0x28000000u
#include "features.cpp"

static unsigned char scene[0x5200], actor[0x800];
static int rule;
static bool pressed;
constexpr unsigned char leftScan = 0xcb;

static void* __cdecl createRule(void* game, int mode) {
    assert(game == scene);
    rule = mode;
    return &rule;
}
static void __fastcall releaseDirection(void*, void*, int) {}
static uintptr_t gameplayTestAddress(uintptr_t address) {
    if (address == 0x5f47a9) return reinterpret_cast<uintptr_t>(&createRule);
    assert(address == 0x5a52d7 || address == 0x5cafc2);
    return reinterpret_cast<uintptr_t>(&releaseDirection);
}
static int __stdcall deviceState(void*, unsigned size, void* output) {
    assert(size == 256);
    std::memset(output, 0, size);
    static_cast<unsigned char*>(output)[leftScan] = pressed ? 0x80 : 0;
    static_cast<unsigned char*>(output)[0x39] = 0x80;
    return 0;
}
static bool poll(DWORD now, bool down = true) {
    sampleTime = now;
    pressed = down;
    auto* manager = predictorTestLayer + practice_checkpoint::kOffInputManager;
    assert(practiceInputFillBuffer(manager) == 0);
    const auto* keys = manager + practice_checkpoint::kOffInputKeyboard;
    assert(keys[0x39] == 0x80);
    return (keys[leftScan] & 0x80) != 0;
}

int main() {
    auto* checkpointLayer = static_cast<unsigned char*>(VirtualAlloc(
        reinterpret_cast<void*>(practice_checkpoint::kLayer), sizeof(predictorTestLayer),
        MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
    assert(checkpointLayer == practice_checkpoint::layerBytes());
    supported = true;
    g_inputPollInstalled = 1;
    field<void*>(clientLayer(), 0x7d4) = scene;
    field<int>(clientLayer(), 0x56ee0) = 1;
    field<int>(scene, 8) = 1;
    field<void*>(scene, 0x4b34) = actor;
    auto* manager = predictorTestLayer + practice_checkpoint::kOffInputManager;
    void* table[10]{};
    table[9] = reinterpret_cast<void*>(&deviceState);
    void** device = table;
    field<void*>(manager, 8) = &device;
    const unsigned char directions[] = {leftScan, 0xcd, 0xc8, 0xd0};
    std::memcpy(manager + practice_checkpoint::kOffInputCodeLeft, directions, sizeof(directions));

    for (const bool practice : {false, true}) {
        checkpointLayer[practice_checkpoint::kOffPractice] = practice;
        field<unsigned char>(clientLayer(), 0x56f04) = practice;
        const auto start = [practice](int mode) {
            practiceAdventure = practice && mode == 12;
            practiceNativeRule = mode;
            practiceRecipe.rule = mode;
            field<unsigned char>(scene + 0x14, qqt_practice::playerCount) = 1;
            field<unsigned char>(predictorTestLayer + 0x0e, qqt_practice::playerCount) = 1;
            // Practice selects its actual rule independently of the incoming one.
            assert(practiceRule(scene, practice ? 1 : mode) == &rule && rule == mode);
        };
        start(12);
        assert(poll(100) && poll(20099) && !poll(20100) && !poll(21000));
        assert(!poll(21001, false) && poll(21002) && !poll(41002));
        start(13);  // competitive at the same address, key still physically down
        assert(poll(41003) && poll(61003) && poll(101003));
        start(12);  // timing begins anew on entry
        assert(poll(101004) && poll(121003) && !poll(121004));
        start(12);  // a subsequent adventure also owns its own timer
        assert(poll(121005));
        QqtGameDirectionFocusLost();
        foreground = false;
        assert(!poll(121006));
        foreground = true;
        assert(!poll(121007));
        start(1);
        assert(!poll(121008) && !poll(121009, false) && poll(121010) && poll(151010));
    }
    VirtualFree(checkpointLayer, 0, MEM_RELEASE);
    std::puts("PASS online and practice factory/Poll: adventure 19999/20000 ms, release/repress, competitive 60 s, scene reuse, focus recovery and unrelated key");
}

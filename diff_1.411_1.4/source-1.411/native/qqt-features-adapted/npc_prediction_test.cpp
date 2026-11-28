#include <cassert>
#include <cstdio>
#include <climits>
#include <cstring>
#define QQT_GAMEPLAY_TEST
#define QQT_TURN_STATE_INTERNAL
#define QQT_TURN_TEST_GLOBALS
#include "features.cpp"

static uintptr_t gameplayTestAddress(uintptr_t address) { return address; }
using qqt_npc_prediction::State;
using qqt_npc_prediction::Sample;
static unsigned groups = 0;
struct HistoryTest {
    Sample samples[256] = {};
    unsigned count = 0, next = 0;
    State state;
    int x = 0, y = 0;
    void add(uint32_t tick, int a, int b = 0) {
        samples[next] = {tick, a, b};
        next = (next + 1) % 256;
        if (count < 256) ++count;
    }
    void at(uint32_t tick, uint32_t delay = 100) {
        assert(qqt_npc_prediction::position(samples, count, next, state, tick, delay, x, y));
    }
    void seed(uint32_t tick, int a, int b = 0) {
        state = {}; state.ready = true; state.tick = tick;
        state.x = static_cast<int64_t>(a) * 256;
        state.y = static_cast<int64_t>(b) * 256;
    }
};
static void coreTests() {
    {
        HistoryTest h; h.add(900, 100); h.add(950, 100);
        h.seed(1040, 70); h.at(1050); assert(h.x == 70 && h.state.vx == 0);
        h.state.x = 69 * 256; h.at(1060);
        assert(h.state.vx == 20 && h.state.x == 69 * 256 + 200);
        const auto pos = h.state.x; h.at(1060); assert(h.state.x == pos);
        ++groups;
    }
    {
        HistoryTest h; h.add(900, 100, 100); h.add(950, 100, 100);
        h.seed(1040, 82, 76); h.at(1050); assert(h.x == 82 && h.y == 76);
        h.state.x -= 256; h.at(1060); assert(h.state.vx > 0 && h.state.vy > 0);
        int32_t cx = 0, cy = 0;
        qqt_npc_prediction::boundedCorrection(1000000, 1000000, cx, cy);
        assert(cx * cx + cy * cy <= 64 * 64); // Total extra speed <=250px/s.
        ++groups;
    }
    {
        HistoryTest h; h.add(1000, 0); h.add(1050, 5); h.add(1100, 1000);
        h.at(1150); assert(h.x == 5);
        h.at(1160); assert(h.x == 6); const auto pos = h.state.x;
        h.at(1167); assert(h.state.x > pos && h.x < 10); // No future sample.
        ++groups;
    }
    {
        HistoryTest h; h.add(1000, 0); h.add(1050, 500); h.add(1100, 1000);
        h.at(1100, 500); assert(h.x == 0);
        h.at(1200, 500); assert(h.x == 0);
        h.at(1500, 500); assert(h.x == 0); // Hold birth position during warmup.
        ++groups;
    }
    {
        HistoryTest h;
        for (uint32_t t = 1000; t <= 1098; t += 7) h.add(t, (t - 1000) / 10);
        h.at(1198); h.at(1205); const auto pos = h.state.x;
        h.at(1212); assert(h.state.x > pos); ++groups;
    }
    {
        HistoryTest h;
        for (uint32_t t = 1000; t <= 1200; t += 10) h.add(t, t < 1100 ? (t - 1000) / 10 : 10);
        h.at(1180); const auto pos = h.state.x;
        h.at(1190); assert(h.state.x > pos);
        for (uint32_t t = 1200; t <= 1320; t += 10) h.at(t);
        assert(h.state.vx == 0); ++groups;
    }
    {
        HistoryTest h;
        for (uint32_t t = 0; t < 5000; t += 16) h.add(0xfffff000u + t, t / 16);
        const uint32_t last = 0xfffff000u + 4992;
        h.at(last, 2000); assert(h.x == (4992 - 2000) / 16);
        h.at(last + 10, 2000); assert(h.state.vx > 0); ++groups;
    }
    {
        HistoryTest h; h.add(1000, -10, -10); h.seed(100, 0); h.at(1100);
        assert(h.x == -10 && h.y == -10);
        const auto pos = h.state.x; h.at(1100); assert(h.state.x == pos);
        assert(!qqt_npc_prediction::position(h.samples,h.count,h.next,h.state,1100,0,h.x,h.y));
        assert(!qqt_npc_prediction::position(h.samples,h.count,h.next,h.state,1100,2001,h.x,h.y));
        ++groups;
    }
    {
        HistoryTest h; h.add(900, INT_MIN, INT_MIN); h.add(950, INT_MAX, INT_MAX);
        h.seed(1040, INT_MIN, INT_MIN); h.at(1050);
        assert(h.state.vx > 0 && h.state.vx <= 320);
        assert(h.x > INT_MIN); ++groups;
    }
    {
        HistoryTest h; h.add(900, 200); h.add(950, 200); h.seed(1040, 0);
        int64_t previous = h.state.x;
        for (uint32_t t = 1050; t <= 1400; t += 10) {
            h.at(t); assert(h.state.vx <= 64);
            assert(h.state.x - previous <= 640); previous = h.state.x;
        }
        assert(h.x > 0 && h.x < 100); ++groups; // No snap at 120ms.
    }
}

static unsigned char testGame[0x6000], testEntity[0x500], testSprite[0x400];
static unsigned char secondEntity[0x500];
static void* testRoster[2];
static int recordedX, recordedY;
static void __fastcall recordNativeDraw(void* sprite, void*) {
    recordedX = field<int>(sprite, 0x260);
    recordedY = field<int>(sprite, 0x264);
}
static void initializeGame() {
    resetPseudoClient();
    memset(testGame,0,sizeof(testGame)); memset(testEntity,0,sizeof(testEntity));
    memset(testSprite,0,sizeof(testSprite)); memset(secondEntity,0,sizeof(secondEntity));
    QqtJiePrinceNative::testLayer = clientLayer();
    supported = practiceLatencyInstalled = practiceAdventure = true;
    practiceLatencyMs = 100; appearance = 0; petrificationInstalled = false;
    field<unsigned char>(clientLayer(),0x56f04) = 1;
    field<void*>(clientLayer(),0x7d4) = testGame;
    ++practiceSceneGeneration;
    activeConstructedGame = testGame;
    field<void*>(testEntity,0x31c) = testSprite;
    field<unsigned short>(testEntity,0x328) = 20001;
    testRoster[0] = testEntity;
    field<void**>(testGame,0x264c) = testRoster;
    field<void**>(testGame,0x2650) = testRoster+1;
}
static void capture(uint32_t tick, int x, int y = 0) {
    field<uint32_t>(testGame,0x4b48) = tick;
    field<int>(testSprite,0x260) = x; field<int>(testSprite,0x264) = y;
    capturePseudoNPCs(testGame);
}
static void integrationTests() {
    predictorTestDrawAddress = reinterpret_cast<uintptr_t>(&recordNativeDraw);
    initializeGame(); capture(1000,0); capture(1050,5); capture(1100,10);
    int x = 77, y = 88;
    field<uint32_t>(testGame,0x4b48) = 1150;
    assert(delayedNPCPosition(testSprite,x,y) && x == 5);
    practiceLatencyMs = 0; assert(!delayedNPCPosition(testSprite,x,y));
    practiceLatencyMs = 100; practiceAdventure = false; assert(!delayedNPCPosition(testSprite,x,y));
    practiceAdventure = true;
    field<unsigned char>(clientLayer(),0x56f04) = 0;
    assert(!delayedNPCPosition(testSprite,x,y));
    field<unsigned char>(clientLayer(),0x56f04) = 1;
    ++groups;

    // Exercise the actual compiled draw wrapper: only its native-draw call
    // sees the predicted sprite. Authoritative position is restored afterward.
    field<int>(testSprite,0x260) = 1000; field<int>(testSprite,0x264) = 250;
    field<float>(testEntity,0x338) = 123.5f; field<float>(testEntity,0x33c) = 234.5f;
    field<uint32_t>(testGame,0x4b48) = 1160;
    drawCharacter(testSprite,nullptr);
    assert(recordedX == 6 && recordedY == 0);
    assert(field<int>(testSprite,0x260) == 1000 && field<int>(testSprite,0x264) == 250);
    assert(field<float>(testEntity,0x338) == 123.5f && field<float>(testEntity,0x33c) == 234.5f);
    ++groups;

    // Entity ID / sprite reuse cannot select an earlier track.
    field<void*>(secondEntity,0x31c) = testSprite;
    field<unsigned short>(secondEntity,0x328) = 20002;
    testRoster[0] = secondEntity; capture(1200,400);
    field<uint32_t>(testGame,0x4b48) = 1300;
    assert(delayedNPCPosition(testSprite,x,y) && x == 400);
    ++groups;

    // Same game object with a reset clock must discard the previous map samples.
    capture(10,700); field<uint32_t>(testGame,0x4b48) = 110;
    assert(delayedNPCPosition(testSprite,x,y) && x == 700);
    resetPseudoClient(); assert(!delayedNPCPosition(testSprite,x,y));
    ++groups;

    initializeGame(); field<unsigned short>(testEntity,0x328) = 1; capture(1000,20);
    assert(!delayedNPCPosition(testSprite,x,y)); // Never predict player sprites.
    ++groups;
}

static unsigned char loadEntities[256][0x500], loadSprites[256][0x400];
static void* loadRoster[256];
static void captureCadenceTests() {
    for (unsigned n : {32u, 96u, 256u}) {
        initializeGame();
        for (unsigned i = 0; i < n; ++i) {
            memset(loadEntities[i], 0, sizeof(loadEntities[i]));
            memset(loadSprites[i], 0, sizeof(loadSprites[i]));
            field<void*>(loadEntities[i],0x31c) = loadSprites[i];
            field<unsigned short>(loadEntities[i],0x328) = static_cast<unsigned short>(20000+i);
            loadRoster[i] = loadEntities[i];
        }
        field<void**>(testGame,0x264c) = loadRoster;
        field<void**>(testGame,0x2650) = loadRoster+n;
        const unsigned before = predictorTestCaptureScans;
        for (unsigned t = 0; t < 1000; ++t) capture(1000+t,0);
        const unsigned scans = predictorTestCaptureScans-before;
        assert(scans == 63);
        printf("Capture fixture %u NPC: 1000 calls -> %u roster scans (%u -> %u entity visits).\n", n, scans, 1000*n, scans*n);
        ++groups;
    }
    initializeGame();
    unsigned before = predictorTestCaptureScans;
    capture(1000,0); capture(1000,1); capture(1015,2);
    assert(predictorTestCaptureScans == before+1);
    capture(1016,3); assert(predictorTestCaptureScans == before+2);
    capture(10,4); assert(predictorTestCaptureScans == before+3);
    capture(0xfffffff8u,5);
    before = predictorTestCaptureScans;
    capture(0,6); assert(predictorTestCaptureScans == before);
    capture(8,7); assert(predictorTestCaptureScans == before+1);
    ++groups;
    // Growing the roster inside the same millisecond must sample a new actor.
    initializeGame(); capture(1000,10);
    field<void*>(secondEntity,0x31c) = loadSprites[0];
    field<unsigned short>(secondEntity,0x328) = 20002;
    testRoster[1] = secondEntity;
    field<void**>(testGame,0x2650) = testRoster+2;
    before = predictorTestCaptureScans;
    capture(1000,11); assert(predictorTestCaptureScans == before+1);
    bool found = false;
    for (const auto& npc : pseudoNPCs) if (npc.entity == secondEntity && npc.count) found = true;
    assert(found); ++groups;
    // Reset with the same backing scene and roster addresses must scan again.
    resetPseudoClient(); before = predictorTestCaptureScans;
    capture(1000,12); assert(predictorTestCaptureScans == before+1);
    ++groups;
}

int main() {
    static_assert(sizeof(void*) == 4, "Test the real x86 calling conventions");
    setvbuf(stdout,nullptr,_IONBF,0); SetErrorMode(SEM_FAILCRITICALERRORS | SEM_NOGPFAULTERRORBOX);
    coreTests(); integrationTests(); captureCadenceTests();
    printf("NPC predictor: %u deterministic and native-wrapper test groups passed.\n",groups);
}

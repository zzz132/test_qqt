#include <cassert>
#include <cstdio>
#define QQT_NPC_PREDICTION_TEST
#define QQT_GAMEPLAY_TEST
// Keep turn_state.h's eligibility fields in fixture storage; the latency
// test includes the production module and must not read the live layer.
#define QQT_TURN_TEST_GLOBALS
#include "features.cpp"

static unsigned char latencyGame[0x5200], testSession[0x5000], testPlayer[0x500];
static unsigned char testBubble[0x80], testReceiver[8], packet[0x489];
static void* cells[1];
static EmptyBubbleLookup cell;
static unsigned ordinarySends, alternateSends, localCreates, placements, explosions, hits;
static unsigned char lastSent[15];
static int sender;
static bool factorySucceeds = true;
static int constructedRule;
static void* __cdecl factoryStub(void* game, int mode) {
    assert(game == latencyGame && mode == 0x0c);
    return factorySucceeds ? &constructedRule : nullptr;
}

static void __thiscall ordinaryStub(void* self, int schema, void* data) {
    assert(self == &sender);
    assert(schema == 0xfa3 || schema == 0x115d);
    if (data) std::memcpy(lastSent, data, sizeof(lastSent));
    ++ordinarySends;
}
static void __thiscall alternateStub(void* self, int schema, void* data) {
    assert(self == &sender);
    assert(schema == 0xfa3 || schema == 0x115d);
    if (data) std::memcpy(lastSent, data, sizeof(lastSent));
    ++alternateSends;
}
static void __thiscall localCreateStub(void* receiver, int schema, void* data) {
    assert(field<void*>(receiver, 4) == testSession && schema == 0xfa3 && data);
    ++localCreates;
    // The native receiver may itself reach a sender; it must not upload early.
    pseudoSendUseBubble(&sender, nullptr, schema, data);
    pseudoImmediateBubbleSend(&sender, nullptr, schema, data);
}
static void __thiscall placeStub(void* bubble, int row, int col) {
    assert(bubble == testBubble && row == 4 && col == 5);
    ++placements;
}
static void* __thiscall lookupStub(void*, int row, int col) {
    assert(row == 4 && col == 5);
    return &cell;
}
static unsigned char __thiscall blockedStub(void*, int row, int col) {
    assert(row == 4 && col == 5);
    return 1;
}
static void __thiscall explodeStub(void* receiver, int schema, void*) {
    assert(receiver == testReceiver && schema == 0xfa4); ++explosions;
}
static void __thiscall hitStub(void* receiver, int schema, void*) {
    assert(receiver == testReceiver && schema == 0xfa5); ++hits;
}
static uintptr_t gameplayTestAddress(uintptr_t address) {
    switch (address) {
    case 0x5f47a9: return reinterpret_cast<uintptr_t>(&factoryStub);
    case 0x5a2f4c: return reinterpret_cast<uintptr_t>(&ordinaryStub);
    case 0x87960b: return reinterpret_cast<uintptr_t>(&alternateStub);
    case 0x6084bf: return reinterpret_cast<uintptr_t>(&localCreateStub);
    case 0x5df590: return reinterpret_cast<uintptr_t>(&placeStub);
    case 0x5d3bd3: return reinterpret_cast<uintptr_t>(&lookupStub);
    case 0x5d37c4: return reinterpret_cast<uintptr_t>(&blockedStub);
    case 0x606f28: return reinterpret_cast<uintptr_t>(&explodeStub);
    case 0x606df8: return reinterpret_cast<uintptr_t>(&hitStub);
    default: std::printf("unexpected native call 0x%lx\n", static_cast<unsigned long>(address));
        assert(false); return 0;
    }
}
static void reset() {
    resetPseudoClient();
    std::memset(latencyGame, 0, sizeof(latencyGame));
    std::memset(testSession, 0, sizeof(testSession));
    std::memset(testBubble, 0, sizeof(testBubble));
    std::memset(packet, 0, sizeof(packet));
    supported = practiceAdventure = practiceLatencyInstalled = true;
    practiceLatencyMs = 100;
    pseudoAlternateBubbleAlreadyCreated = false;
    ordinarySends = alternateSends = localCreates = placements = explosions = hits = 0;
    field<unsigned char>(clientLayer(), 0x56f04) = 1;
    field<void*>(clientLayer(), 0x7d4) = latencyGame;
    // The fixture has no native practiceRule construction; generate an
    // explicit scene generation for the new game object (including address
    // reuse) instead of relying on game+0x10.
    ++practiceSceneGeneration;
    activeConstructedGame = latencyGame;
    field<void*>(latencyGame, 0x37f8) = testSession;
    field<void*>(latencyGame, 0x4b34) = testPlayer;
    field<uint32_t>(latencyGame, 0x4b48) = 1000;
    field<uint16_t>(testPlayer, 0x328) = 7;
    field<uint16_t>(testBubble, 0x1c) = 7;
    field<uint32_t>(testBubble, 0x24) = 1000;
    field<uint16_t>(packet, 0) = 7;
    field<uint32_t>(packet, 2) = 1000;
    packet[6] = 9; packet[10] = 4; packet[11] = 5;
    cells[0] = testBubble;
    cell = {0, cells, cells + 1};
}
static size_t queued() {
    size_t count = 0;
    for (const auto& message : pseudoMessages) if (message.receiver) ++count;
    return count;
}
static void due() {
    for (auto& message : pseudoMessages)
        if (message.receiver) message.due = qqt_practice_peer::nowMs();
    processPseudoClientQueues();
}
int main() {
    static_assert(sizeof(void*) == 4, "x86 ABI test");
    unsigned groups = 0;
    // Ordinary placement already has an object; both current and old static
    // clients must see a single upload without invoking local creation again.
    reset();
    pseudoPlaceBubble(testBubble, nullptr, 4, 5);
    pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    assert(placements == 1 && !ordinarySends && !localCreates && queued() == 1);
    processPseudoClientQueues(); assert(!ordinarySends);
    assert(pseudoBubbleAcks[0].bubble == testBubble && !pseudoBubbleAcks[0].hostAccepted);
    assert(pseudoBubbleAt(nullptr, nullptr, 4, 5) == &cell);
    assert(pseudoMonsterBubbleAt(nullptr, nullptr, 4, 5) == &cell);
    ++pseudoMonsterQueryDepth;
    assert(pseudoMonsterBubbleAt(nullptr, nullptr, 4, 5) == &emptyBubbleLookup);
    assert(!pseudoMonsterBubbleBlocked(nullptr, nullptr, 4, 5));
    --pseudoMonsterQueryDepth;
    due();
    assert(ordinarySends == 1 && !localCreates && !queued());
    assert(pseudoBubbleAcks[0].hostAccepted && !std::memcmp(lastSent, packet, 15));
    assert(pseudoMonsterBubbleBlocked(nullptr, nullptr, 4, 5)); ++groups;

    // An unpatched alternate sender creates the local bubble once. Nested
    // receiver sends are suppressed until the queued upload is delivered.
    reset(); pseudoImmediateBubbleSend(&sender, nullptr, 0xfa3, packet);
    assert(localCreates == 1 && !ordinarySends && !alternateSends && queued() == 1);
    due(); assert(alternateSends == 1 && !ordinarySends && localCreates == 1); ++groups;

    // The static four-slot and 32-slot helpers already create the bubble.
    reset(); pseudoAlternateBubbleAlreadyCreated = true;
    pseudoImmediateBubbleSend(&sender, nullptr, 0xfa3, packet);
    assert(!localCreates && !alternateSends && queued() == 1);
    due(); assert(alternateSends == 1 && !localCreates); ++groups;

    // Both send paths deduplicate the same event. Multiplayer, no-latency,
    // unsupported client, and non-adventure practice remain ordinary native calls.
    for (int bypass = 0; bypass < 5; ++bypass) {
        reset();
        if (bypass == 0) practiceLatencyMs = 0;
        if (bypass == 1) field<unsigned char>(clientLayer(), 0x56f04) = 0;
        if (bypass == 2) practiceAdventure = false;
        if (bypass == 3) supported = false;
        if (bypass == 4) practiceLatencyInstalled = false;
        pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
        pseudoImmediateBubbleSend(&sender, nullptr, 0xfa3, packet);
        assert(ordinarySends == 1 && alternateSends == 1 && !queued() && !localCreates);
        assert(!std::memcmp(lastSent, packet, 15)); ++groups;
    }
    reset(); pseudoSendUseBubble(&sender, nullptr, 0x115d, packet);
    pseudoImmediateBubbleSend(&sender, nullptr, 0x115d, packet);
    assert(ordinarySends == 1 && alternateSends == 1 && !queued() && !localCreates); ++groups;

    reset(); pseudoAlternateBubbleAlreadyCreated = true;
    pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    pseudoImmediateBubbleSend(&sender, nullptr, 0xfa3, packet);
    assert(queued() == 1); due(); assert(ordinarySends == 1 && !alternateSends); ++groups;

    reset(); pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    field<void*>(clientLayer(), 0x7d4) = testSession;
    due(); assert(!queued() && !ordinarySends); ++groups;

    reset(); pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    field<unsigned char>(clientLayer(), 0x56f04) = 0;
    due(); assert(!queued() && !ordinarySends); ++groups;

    // A queue at capacity falls back to the native upload instead of dropping it.
    reset();
    for (unsigned i = 0; i < pseudoMessageCount; ++i) {
        field<uint32_t>(packet, 2) = 1000 + i;
        pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    }
    field<uint32_t>(packet, 2) = 2000;
    pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    assert(ordinarySends == 1 && queued() == pseudoMessageCount && !localCreates);
    due(); assert(ordinarySends == pseudoMessageCount + 1 && !queued()); ++groups;

    // Repeated host explosions and damage are delivered once through the
    // original receiver (which retains the static fallback's late guard).
    reset();
    packet[6] = 1;
    field<uint16_t>(packet, 7) = 7; field<uint32_t>(packet, 9) = 1000;
    packet[14] = 4; packet[15] = 5;
    pseudoExplosion(testReceiver, nullptr, 0xfa4, packet);
    pseudoExplosion(testReceiver, nullptr, 0xfa4, packet);
    pseudoExplosionHit(testReceiver, nullptr, 0xfa5, packet);
    pseudoExplosionHit(testReceiver, nullptr, 0xfa5, packet);
    assert(queued() == 2 && !explosions && !hits);
    due(); assert(!queued() && explosions == 1 && hits == 1);
    pseudoExplosion(testReceiver, nullptr, 0xfa4, packet);
    assert(!queued() && explosions == 1); ++groups;

    // A long pause can make every queued event older than the configured
    // delay. Same-scene events must still be delivered through the original
    // handler; only a scene/epoch change may discard them.
    reset();
    pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    assert(queued() == 1);
    for (auto& message : pseudoMessages)
        if (message.receiver) message.due = 0;
    processPseudoClientQueues();
    assert(!queued() && ordinarySends == 1); ++groups;

    // A reopened stage can reuse the game allocation. The construction
    // generation (not game+0x10) must clear old object references.
    reset();
    pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    assert(queued() == 1 && !ordinarySends);
    ++practiceSceneGeneration;
    processPseudoClientQueues();
    assert(!queued() && !ordinarySends); ++groups;
    reset();
    pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    assert(queued() == 1);
    // game+0x10 is not a scene identity: a raw change must not clear a
    // same-generation queue.
    field<uint32_t>(latencyGame, 0x10) = 0x5a5a5a5a;
    processPseudoClientQueues();
    assert(queued() == 1 && !ordinarySends);
    due();
    assert(!queued() && ordinarySends == 1); ++groups;

    // Exercise the production factory hook itself. Merely assigning a fake
    // generation in reset() cannot detect a missing construction hook.
    reset();
    practiceRole = 0;
    field<unsigned char>(clientLayer(), 0x20) = 0;
    field<unsigned char>(latencyGame, 0x26) = 0;
    const uint64_t firstGeneration = practiceSceneGeneration;
    assert(practiceRule(latencyGame, 1) == &constructedRule);
    assert(practiceSceneGeneration == firstGeneration + 1 && activeConstructedGame == latencyGame);
    pseudoSendUseBubble(&sender, nullptr, 0xfa3, packet);
    assert(queued() == 1);
    assert(practiceRule(latencyGame, 1) == &constructedRule);
    assert(practiceSceneGeneration == firstGeneration + 2 && !queued());
    factorySucceeds = false;
    assert(practiceRule(latencyGame, 1) == nullptr);
    assert(practiceSceneGeneration == firstGeneration + 2);
    ++groups;

    std::printf("Practice latency: %u native wrapper, upload, fallback, duplication, scope and lifecycle groups PASS\n", groups);
}

// Bounded position-writer witness fixture. Exercises the production
// applyPosition/observer wiring with in-memory engine-shaped objects. No game,
// renderer, network, account or process memory is touched. The real 5AD322
// prefix and ret8 ABI are covered by practice_monster_controls_test.cpp.
#ifndef QQT_POSITION_WRITER_WITNESS
#define QQT_POSITION_WRITER_WITNESS 1
#endif
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST
#include "adventure_peer_hit_position.h"
#include "../qqt-features-adapted/practice_monster_controls.h"
#include <array>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>

namespace P = QqtAdventurePeerHitPosition;
namespace W = QqtAdventurePeerHitPosition::QqtPositionWitness;
static unsigned checks = 0;
static void need(bool value, const char* label) {
    ++checks;
    if (!value) { std::fprintf(stderr, "FAIL %s\n", label); std::exit(1); }
}
template<class T> static T& field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
static std::array<unsigned char, 0x5000> game{};
static std::array<unsigned char, 0x940> actor{}, host{};
static std::array<unsigned char, 0x40> state{}, hostState{}, rule{}, otherRule{}, otherGame{};
static std::array<unsigned char, 0x300> stats{};
static void* scopeGame = nullptr;
static bool scopeAllowed = true;
static bool scope(void* candidate) { return candidate == scopeGame && scopeAllowed; }
static bool frozen = false, noSkills = false;
static bool actorHook(void*) { return true; }
static unsigned setterCalls = 0;
static void __thiscall setter(void* target, float x, float y) {
    ++setterCalls;
    field<float>(target, P::ActorPrevX) = field<float>(target, P::ActorX);
    field<float>(target, P::ActorPrevY) = field<float>(target, P::ActorY);
    field<float>(target, P::ActorX) = x;
    field<float>(target, P::ActorY) = y;
}
static void resetCounters() {
    auto& data = P::QQT_PositionWitnessV1;
    std::memset(data.records, 0, sizeof(data.records));
    data.version = 0;
    data.lastSequence = 0;
    data.overwritten = 0;
    data.publish = 0;
    P::qqt_aphp_position_calls = 0;
    P::qqt_aphp_position_records = 0;
    P::qqt_aphp_position_lost = 0;
}
static void setup() {
    game.fill(0); actor.fill(0); host.fill(0); state.fill(0); hostState.fill(0);
    rule.fill(0); otherRule.fill(0); otherGame.fill(0); stats.fill(0);
    void* world = game.data() + P::WorldInline;
    field<void*>(actor.data(), P::ActorScene) = world;
    field<void*>(actor.data(), P::ActorState) = state.data();
    field<void*>(state.data(), P::StateOwner) = actor.data();
    field<void*>(host.data(), P::ActorScene) = world;
    field<void*>(host.data(), P::ActorState) = hostState.data();
    field<void*>(hostState.data(), P::StateOwner) = host.data();
    field<void*>(world, P::SceneGame) = game.data();
    field<void*>(world, P::LocalPlayer) = actor.data();
    field<void*>(world, P::HostPlayer) = host.data();
    field<void*>(game.data(), P::RulePointer) = rule.data();
    field<unsigned>(rule.data(), 8) = 12;
    field<unsigned>(game.data(), P::GameClock) = 5000;
    field<unsigned short>(actor.data(), P::ActorId) = 300;
    field<unsigned short>(host.data(), P::ActorId) = 264;
    field<float>(actor.data(), P::ActorX) = 100.5f;
    field<float>(actor.data(), P::ActorY) = 200.5f;
    field<float>(actor.data(), P::ActorPrevX) = 99.25f;
    field<float>(actor.data(), P::ActorPrevY) = 199.75f;
    field<void*>(actor.data(), P::ActorStats) = stats.data();
    field<unsigned>(stats.data(), 0xe0) = 50U ^ 0x1234U;
    field<unsigned>(actor.data(), P::ActorPending) = 0x12345678U;
    actor[P::ActorStateB7] = 10;
    actor[P::ActorStateB8] = 2;
    scopeGame = game.data();
    scopeAllowed = true;
    P::scopeQuery = &scope;
    P::installed = true;
    QqtNativePositionObserver::positionObserver = &P::Observe;
    qqt_practice_monster::state.installed = true;
    qqt_practice_monster::state.setPosition = &setter;
    qqt_practice_monster::state.hooks = {&actorHook, &frozen, &noSkills};
    setterCalls = 0;
    frozen = noSkills = false;
}
static void write(float x, float y, std::uintptr_t caller = 0x606ebe, void* target = nullptr) {
    qqt_practice_monster::applyPosition(target ? target : actor.data(), x, y, caller);
}
static void expectNoRecord(const char* label) {
    need(P::qqt_aphp_position_calls == 1, "total observer calls still counted");
    need(P::qqt_aphp_position_records == 0 && P::QQT_PositionWitnessV1.lastSequence == 0,
         label);
    need(setterCalls == 1, "skipped record never blocks the original position call");
}
struct PublicationRace {
    volatile LONG done = 0, accepted = 0, retries = 0, torn = 0;
};
static PublicationRace race;
static DWORD WINAPI publishThread(void*) {
    for (unsigned i = 1; i <= 20000; ++i) {
        W::Record row{};
        row.clock = i;
        row.requestX = static_cast<float>(i);
        row.requestY = static_cast<float>(i);
        P::PublishPosition(row);
        if ((i & 31) == 0) SwitchToThread();
    }
    InterlockedExchange(&race.done, 1);
    return 0;
}
static DWORD WINAPI readThread(void*) {
    auto& data = P::QQT_PositionWitnessV1;
    for (unsigned attempts = 0; attempts < 500000; ++attempts) {
        const LONG before = InterlockedCompareExchange(&data.version, 0, 0);
        if (before & 1) { InterlockedIncrement(&race.retries); continue; }
        const std::uint32_t last = data.lastSequence;
        if (!last) {
            if (race.done && race.accepted) break;
            continue;
        }
        const unsigned index = (last - 1) % W::Capacity;
        const W::Record copy = data.records[index];
        const LONG after = InterlockedCompareExchange(&data.version, 0, 0);
        if (before != after || (after & 1)) {
            InterlockedIncrement(&race.retries);
            continue;
        }
        InterlockedIncrement(&race.accepted);
        // Same stable version: the whole record must belong to one publish.
        // sequence is not assumed to be the last member written.
        if (copy.sequence == 0 || copy.sequence % W::Capacity != (index + 1) % W::Capacity ||
            copy.clock != copy.sequence ||
            copy.requestX != static_cast<float>(copy.sequence) ||
            copy.requestY != static_cast<float>(copy.sequence))
            InterlockedIncrement(&race.torn);
        if (race.done && race.accepted) break;
    }
    return 0;
}
int wmain(int argc, wchar_t** argv) {
    static_assert(sizeof(void*) == 4, "retail x86 ABI");
    need(argc == 2, "reviewed Client path argument");
    (void)argv;

    // Selected auxiliary actor: one exact record, one native setter call.
    resetCounters(); setup();
    write(217.5f, 100.25f);
    auto& data = P::QQT_PositionWitnessV1;
    need(P::qqt_aphp_position_calls == 1 && P::qqt_aphp_position_records == 1 &&
         P::qqt_aphp_position_lost == 0, "selected call publishes exactly one record");
    need(setterCalls == 1, "observer does not replace the native setter call");
    need(field<float>(actor.data(), P::ActorX) == 217.5f &&
         field<float>(actor.data(), P::ActorY) == 100.25f &&
         field<float>(actor.data(), P::ActorPrevX) == 100.5f &&
         field<float>(actor.data(), P::ActorPrevY) == 200.5f,
         "requested position and previous position stay the setter's own writes");
    need(data.lastSequence == 1 && data.overwritten == 0 && (data.version & 1) == 0,
         "record published after a complete even-version write");
    const W::Record& first = data.records[0];
    need(first.sequence == 1 && first.clock == 5000 && first.caller == 0x606ebe &&
         first.actorId == 300, "sequence, scene clock, caller and entity id");
    need(first.x == 100.5f && first.y == 200.5f && first.requestX == 217.5f &&
         first.requestY == 100.25f && first.previousX == 99.25f &&
         first.previousY == 199.75f, "current, request and previous coordinates");
    need(first.hp == 50 && first.pending == 0x12345678U && first.stateB7 == 10 &&
         first.stateB8 == 2 && (first.flags & W::StatsRead) != 0,
         "audited stats+E0 XOR1234 HP, pending and action bytes");
    const LONG versionBefore = data.version;
    const W::Record snapshot = data.records[0];
    need(versionBefore == data.version && (versionBefore & 1) == 0 &&
         snapshot.sequence == 1, "external double-read sees a stable published record");

    // Unreadable stats must not borrow the FA5 packet body or skip the record.
    field<void*>(actor.data(), P::ActorStats) = nullptr;
    write(218.5f, 101.25f, 0x6029d2);
    need(P::qqt_aphp_position_records == 2 && data.lastSequence == 2 &&
         data.records[1].hp == 0xffffffffU && (data.records[1].flags & W::StatsRead) == 0,
         "missing stats object records hp=-1 without substituting packet data");
    need(data.records[1].caller == 0x6029d2, "10E0 caller is preserved in the ring");

    // Frozen gate: observer still runs, the position call is still skipped by
    // the existing gate, and no record is lost.
    resetCounters(); setup();
    frozen = true;
    write(50.0f, 60.0f, 0x5cf999);
    need(P::qqt_aphp_position_calls == 1 && P::qqt_aphp_position_records == 1 &&
         setterCalls == 0, "frozen gate keeps its own decision after observation");
    need(field<float>(actor.data(), P::ActorX) == 100.5f &&
         field<float>(actor.data(), P::ActorPrevX) == 99.25f,
         "frozen observation does not move the actor");
    frozen = false;

    // Non-whitelisted caller still reaches the untouched native setter.
    write(51.0f, 61.0f, 0x10001000);
    need(setterCalls == 1 && P::qqt_aphp_position_records == 2,
         "module caller keeps the native path and is still observed");

    // Null observer: no call, no record, original setter unchanged.
    resetCounters(); setup();
    QqtNativePositionObserver::positionObserver = nullptr;
    write(70.0f, 80.0f);
    need(P::qqt_aphp_position_calls == 0 && P::qqt_aphp_position_records == 0 &&
         setterCalls == 1 && field<float>(actor.data(), P::ActorX) == 70.0f,
         "null observer is a silent no-op");
    QqtNativePositionObserver::positionObserver = &P::Observe;

    // Host/remote/NPC/competitive/practice/invalid lifecycle are counted but
    // never recorded; every case still executes the original setter once.
    for (unsigned variant = 0; variant < 13; ++variant) {
        resetCounters(); setup();
        switch (variant) {
        case 0: field<void*>(game.data() + P::WorldInline, P::LocalPlayer) = host.data(); break;
        case 1: field<void*>(game.data() + P::WorldInline, P::LocalPlayer) = host.data();
                field<void*>(game.data() + P::WorldInline, P::HostPlayer) = host.data(); break;
        case 2: field<unsigned short>(actor.data(), P::ActorId) = 30300; break;
        case 3: field<unsigned>(rule.data(), 8) = 2; break; // competitive
        case 4: scopeAllowed = false; break; // practice or other scene
        case 5: P::scopeQuery = nullptr; break;
        case 6: field<void*>(game.data() + P::WorldInline, P::HostPlayer) = nullptr; break;
        case 7: field<void*>(state.data(), P::StateOwner) = host.data(); break;
        case 8: field<unsigned short>(actor.data(), P::ActorId) = 0; break;
        case 9: field<unsigned short>(actor.data(), P::ActorId) = 20000; break;
        case 10: field<void*>(game.data(), P::RulePointer) = nullptr; break;
        case 11: field<void*>(game.data() + P::WorldInline, P::SceneGame) = otherGame.data(); break;
        case 12: field<void*>(actor.data(), P::ActorState) = nullptr; break;
        }
        void* target = variant == 1 ? host.data() : actor.data();
        write(17.0f, 18.0f, 0x606ebe, target);
        expectNoRecord("host/remote/NPC/competitive/practice/invalid is not recorded");
    }

    // Same game object but a foreign scene pointer must be rejected by the
    // explicit scene == WorldAddress(game) guard.
    resetCounters(); setup();
    void* foreignScene = game.data() + 0x1000;
    field<void*>(actor.data(), P::ActorScene) = foreignScene;
    field<void*>(foreignScene, P::SceneGame) = game.data();
    field<void*>(foreignScene, P::LocalPlayer) = actor.data();
    field<void*>(foreignScene, P::HostPlayer) = host.data();
    write(19.0f, 20.0f);
    expectNoRecord("same game with a foreign scene is rejected");

    // Player-domain boundaries: 1 and 19999 are selected; 0 and 20000 are not.
    for (unsigned short id : {1, 19999}) {
        resetCounters(); setup();
        field<unsigned short>(actor.data(), P::ActorId) = id;
        write(11.0f, 12.0f);
        need(P::qqt_aphp_position_records == 1 && data.lastSequence == 1,
             "player identity inside 1..19999 is recorded");
    }

    // Bounded ring: capacity + 3 qualified writes overwrite three oldest slots.
    resetCounters(); setup();
    for (unsigned i = 0; i < W::Capacity + 3; ++i)
        write(static_cast<float>(i), static_cast<float>(i + 1), 0x5d0aa5);
    need(P::qqt_aphp_position_records == W::Capacity + 3 && data.lastSequence == W::Capacity + 3 &&
         data.overwritten == 3, "fixed ring wraps with an explicit overwrite count");
    const unsigned tail = W::Capacity + 3;
    const W::Record& newest = data.records[(tail - 1) % W::Capacity];
    need(newest.sequence == tail && newest.requestX == static_cast<float>(tail - 1) &&
         newest.caller == 0x5d0aa5, "ring slot is the newest fully written record");

    // A busy publisher is counted as lost, not silently dropped.
    resetCounters(); setup();
    data.publish = 1;
    write(31.0f, 32.0f);
    need(P::qqt_aphp_position_records == 0 && P::qqt_aphp_position_lost == 1 &&
         data.lastSequence == 0, "busy publish slot increments the lost counter");
    data.publish = 0;
    write(33.0f, 34.0f);
    need(P::qqt_aphp_position_records == 1 && data.lastSequence == 1 &&
         P::qqt_aphp_position_lost == 1, "next write publishes after the busy slot");

    // Publication interleaving with Root's reader shape: header-before,
    // records, header-after, requiring the same even version. A stable version
    // snapshot must contain one complete publish; no sequence-last assumption.
    resetCounters();
    race.done = race.accepted = race.retries = race.torn = 0;
    HANDLE reader = CreateThread(nullptr, 0, readThread, nullptr, 0, nullptr);
    HANDLE writer = CreateThread(nullptr, 0, publishThread, nullptr, 0, nullptr);
    need(reader != nullptr && writer != nullptr, "create publication race threads");
    need(WaitForSingleObject(writer, 30000) == WAIT_OBJECT_0,
         "publication writer finishes inside the bound");
    need(WaitForSingleObject(reader, 30000) == WAIT_OBJECT_0,
         "publication reader finishes inside the bound");
    CloseHandle(reader);
    CloseHandle(writer);
    need(P::qqt_aphp_position_records == 20000 && data.lastSequence == 20000 &&
         data.overwritten == 20000 - W::Capacity, "interleaved ring keeps its final counters");
    need(race.accepted > 0 && race.torn == 0,
         "same-version snapshots are complete under concurrent publication");

    std::printf("PASS position writer witness: %u checks; selected aux only, 1..19999, "
                "host/remote/NPC/competitive/practice rejected, 512-slot double-read ring, "
                "lost counter, %u publication snapshots/%u retries, setter behavior "
                "unchanged; no game\n", checks, static_cast<unsigned>(race.accepted),
                static_cast<unsigned>(race.retries));
    return 0;
}

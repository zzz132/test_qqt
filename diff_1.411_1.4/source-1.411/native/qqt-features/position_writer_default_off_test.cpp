// Default-build fixture: QQT_POSITION_WRITER_WITNESS is unset, so the shared
// observer and ring must not exist. The native FA5 counters and the setter
// detour remain available. No game, renderer or network is touched.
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

#if QQT_POSITION_WRITER_WITNESS
#error "default build must leave QQT_POSITION_WRITER_WITNESS at 0"
#endif

namespace P = QqtAdventurePeerHitPosition;
static unsigned checks = 0;
static void need(bool value, const char* label) {
    ++checks;
    if (!value) { std::fprintf(stderr, "FAIL %s\n", label); std::exit(1); }
}
template<class T> static T& field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
static bool frozen = false, noSkills = false;
static bool actorHook(void*) { return true; }
static unsigned setterCalls = 0;
static void __thiscall setter(void* actor, float x, float y) {
    ++setterCalls;
    field<float>(actor, P::ActorPrevX) = field<float>(actor, P::ActorX);
    field<float>(actor, P::ActorPrevY) = field<float>(actor, P::ActorY);
    field<float>(actor, P::ActorX) = x;
    field<float>(actor, P::ActorY) = y;
}
int wmain(int argc, wchar_t** argv) {
    static_assert(sizeof(void*) == 4, "retail x86 ABI");
    need(argc == 2, "reviewed Client path argument");
    (void)argv;
    std::array<unsigned char, 0x40> actor{};
    field<float>(actor.data(), P::ActorX) = 11.0f;
    field<float>(actor.data(), P::ActorY) = 12.0f;
    field<float>(actor.data(), P::ActorPrevX) = 1.0f;
    field<float>(actor.data(), P::ActorPrevY) = 2.0f;
    qqt_practice_monster::state.installed = true;
    qqt_practice_monster::state.setPosition = &setter;
    qqt_practice_monster::state.hooks = {&actorHook, &frozen, &noSkills};
    qqt_practice_monster::applyPosition(actor.data(), 7.0f, 8.0f, 0x5cf999);
    need(setterCalls == 1 && field<float>(actor.data(), P::ActorX) == 7.0f &&
         field<float>(actor.data(), P::ActorY) == 8.0f &&
         field<float>(actor.data(), P::ActorPrevX) == 11.0f &&
         field<float>(actor.data(), P::ActorPrevY) == 12.0f,
         "default applyPosition has no observer side effect and keeps the native setter");
    need(P::qqt_aphp_keep_calls == 0 && P::qqt_aphp_keep_accepted == 0,
         "default FA5 counters start at zero");
    need(P::qqt_aphp_keep_hit(nullptr, nullptr) == 0 &&
         P::qqt_aphp_keep_calls == 1 && P::qqt_aphp_keep_accepted == 0,
         "default FA5 Keep hook and its counters remain present");
    std::printf("PASS default position witness: %u checks; macro=0, no observer/ring, "
                "FA5 Keep counters retained, setter unchanged; no game\n", checks);
    return 0;
}

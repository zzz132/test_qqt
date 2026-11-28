// Owned x86 fixture: real retail protection/tick/harm/draw-gate instructions.
// State transition, effect creation, rendering and visual updates are stubs.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST
#include <windows.h>
#include <array>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <vector>
#include "adventure_revive_protection.h"
namespace R = QqtAdventureReviveProtection;
static unsigned checks = 0, enters = 0, effects = 0, draws = 0;
static bool failEntry = false, advanceEntry = false;
static std::uintptr_t mappedBase = 0;
static std::uintptr_t at(std::uintptr_t va) { return mappedBase + va - 0x400000; }
using HarmGate = bool(__fastcall*)(void*, void*);
static HarmGate harmAllowed = nullptr;
static void need(bool ok, const char* why) {
    if (!ok) { std::fprintf(stderr, "FAIL %s\n", why); std::exit(1); }
    ++checks;
}
template<class T> static T& field(void* p, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(p) + offset);
}
static std::array<unsigned char, 0x4eb0> game{};
static std::array<unsigned char, 0x3800> scene{};
static std::array<unsigned char, 0x480> actor{};
static std::array<unsigned char, 0x10> state{}, normal{}, dead{}, other{};
static std::array<unsigned char, 0x330> visual{};
static std::array<unsigned char, 12> rule{};
static std::array<std::uintptr_t, 6> bodyTable{};
static std::array<unsigned char, 4> halo{};
static unsigned char* body() { return actor.data() + 0x318; }
static void __thiscall transition(void* context) {
    need(context == state.data(), "transition receives the production state owner");
    ++enters;
    field<void*>(context, 4) = normal.data();
    field<unsigned>(context, 8) = 0;
    if (failEntry) field<void*>(context, 4) = dead.data();
    if (advanceEntry) field<void*>(context, 4) = other.data();
}
static void* __cdecl effect(const char* name, int a, int b) {
    // The unmodified instruction pushes its original string VA. This external
    // resource factory resolves that VA in the private relocated image.
    need(reinterpret_cast<std::uintptr_t>(name) == 0x7f2f00 && a == 0 && b == 0 &&
         !std::strcmp(reinterpret_cast<const char*>(at(0x7f2f00)), "effect\\flash2.eff"), "retail protection halo resource");
    ++effects;
    return halo.data();
}
static void __thiscall effectTick(void* receiver, int) { need(receiver == halo.data(), "native halo tick receiver"); }
static void __thiscall visualTick(void* receiver, int) { need(receiver == visual.data(), "native body visual tick receiver"); }
static void __thiscall drawEffect(void* receiver) { need(receiver == halo.data(), "native halo draw receiver"); ++draws; }
static void __thiscall bodyPosition(void*, float, float) {}
static void __thiscall drawVisual(void*) {}
static void jump(std::uintptr_t address, std::uintptr_t target) {
    auto* code = reinterpret_cast<unsigned char*>(address);
    code[0] = 0xe9;
    field<std::uint32_t>(code, 1) = std::uint32_t(target - address - 5);
}
static void reset() {
    game.fill(0); scene.fill(0); actor.fill(0); state.fill(0);
    normal.fill(0); dead.fill(0); other.fill(0); visual.fill(0); rule.fill(0);
    field<int>(game.data(), 8) = 1;
    field<void*>(game.data(), 0x4ea4) = rule.data();
    field<unsigned>(rule.data(), 8) = 12;
    field<void*>(scene.data(), 0x37f8) = game.data();
    field<void*>(actor.data(), 0x3fc) = scene.data();
    field<std::uint16_t>(actor.data(), 0x328) = 1;
    field<void*>(actor.data(), 0x36c) = state.data();
    field<void*>(state.data(), 0x0c) = actor.data();
    field<void*>(state.data(), 4) = dead.data();
    field<unsigned>(dead.data(), 0) = R::DeathState;
    field<unsigned>(normal.data(), 0) = R::ReliveState;
    field<unsigned>(other.data(), 0) = 0x7a2208;
    field<void*>(body(), 0) = bodyTable.data();
    field<void*>(body(), 4) = visual.data();
    enters = effects = draws = 0;
    failEntry = advanceEntry = false;
}
static void relive(bool legacy = false) {
    if (legacy) transition(state.data());
    else R::ReliveAt(state.data(), game.data(), &transition, reinterpret_cast<R::Protect>(at(R::ProtectVa)));
}
static void tick(int ms) { reinterpret_cast<void(__thiscall*)(void*, int)>(at(0x5b5244))(body(), ms); }
static void draw() { reinterpret_cast<void(__thiscall*)(void*)>(at(0x5b528f))(body()); }
static std::vector<unsigned char> load(const char* name) {
    auto* file = std::fopen(name, "rb"); need(file != nullptr, "open supplied retail image");
    std::fseek(file, 0, SEEK_END); const long size = std::ftell(file); std::rewind(file);
    need(size > 0, "image length"); std::vector<unsigned char> bytes(static_cast<size_t>(size));
    need(std::fread(bytes.data(), 1, bytes.size(), file) == bytes.size(), "read retail image");
    std::fclose(file); return bytes;
}
int main(int argc, char** argv) {
    static_assert(sizeof(void*) == 4, "retail x86 ABI");
    need(argc >= 2, "retail Client.exe argument");
    auto bytes = load(argv[1]);
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(bytes.data());
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(bytes.data() + dos->e_lfanew);
    const auto size = nt->OptionalHeader.SizeOfImage;
    auto* mapped = static_cast<unsigned char*>(VirtualAlloc(nullptr, size,
        MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE));
    need(mapped != nullptr, "owned relocated instruction map");
    mappedBase = reinterpret_cast<std::uintptr_t>(mapped);
    std::memcpy(mapped, bytes.data(), nt->OptionalHeader.SizeOfHeaders);
    auto* sections = IMAGE_FIRST_SECTION(nt);
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i)
        std::memcpy(mapped + sections[i].VirtualAddress, bytes.data() + sections[i].PointerToRawData, sections[i].SizeOfRawData);
    const qqt_practice_latency::Image image{mapped, size};
    need(R::Layout(image), "retail Relive and protection ABI signatures");
    // Two-site install is transactional, including rollback of the first site.
    for (int fail : {0, 1}) {
        qqt_practice_latency::Transaction transaction(image);
        need(R::Plan(image, transaction) && !transaction.commit(fail, -1), "two-call patch rollback");
        need(image.branch(0x5fa68f, R::ReliveVa, 0xe8) && image.branch(0x603813, R::ReliveVa, 0xe8), "rollback retains both original calls");
    }
    {
        qqt_practice_latency::Transaction transaction(image);
        need(R::Plan(image, transaction) && transaction.commit(), "two-call patch commit");
        need(image.branch(0x5fa68f, reinterpret_cast<std::uintptr_t>(&R::Relive), 0xe8) &&
             image.branch(0x603813, reinterpret_cast<std::uintptr_t>(&R::Relive), 0xe8), "both real callers target production wrapper");
    }
    // Relative calls remain valid under a uniform relocation. The native
    // protection setter, timer and harm/draw gates remain byte-for-byte native.
    jump(at(0x405489), reinterpret_cast<std::uintptr_t>(&effect));
    jump(at(0x40f376), reinterpret_cast<std::uintptr_t>(&effectTick));
    jump(at(0x40576d), reinterpret_cast<std::uintptr_t>(&visualTick));
    jump(at(0x4053a8), reinterpret_cast<std::uintptr_t>(&drawEffect));
    jump(at(0x5b514e), reinterpret_cast<std::uintptr_t>(&bodyPosition));
    jump(at(0x4063a2), reinterpret_cast<std::uintptr_t>(&drawVisual));
    bodyTable[0x14/4] = at(0x5b514a);
    auto* gate = static_cast<unsigned char*>(VirtualAlloc(nullptr, 4096, MEM_COMMIT | MEM_RESERVE, PAGE_EXECUTE_READWRITE));
    need(gate != nullptr, "owned native harm gate prologue");
    const unsigned char prologue[] = {0x55,0x8b,0xec,0x56,0x8b,0xf1,0xb8,0,0,0,0,0xff,0xe0};
    std::memcpy(gate, prologue, sizeof(prologue));
    field<std::uint32_t>(gate, 7) = std::uint32_t(at(0x5ad1c6));
    harmAllowed = reinterpret_cast<HarmGate>(gate);
    FlushInstructionCache(GetCurrentProcess(), mapped, size);
    reset(); relive(argc > 2 && !std::strcmp(argv[2], "legacy"));
    need(enters == 1 && field<unsigned char>(body(), 0x18) == 1 && field<int>(body(), 0x1c) == 1000,
         "successful adventure revive gets exactly 1000ms native protection");
    need(!harmAllowed(actor.data(), nullptr), "real native harm gate rejects damage");
    draw(); need(draws == 1 && effects == 1, "real native draw gate presents one shared halo");
    tick(999); need(!harmAllowed(actor.data(), nullptr), "protection lasts through 999ms");
    tick(1); need(harmAllowed(actor.data(), nullptr), "protection ends at 1000ms");
    draw(); need(draws == 1, "expired native halo is no longer drawn");
    for (int step : {1, 4, 8, 16, 31}) {
        reset(); relive(); int elapsed = 0;
        while (elapsed < 1000) { const int delta = elapsed + step > 1000 ? 1000 - elapsed : step; tick(delta); elapsed += delta; }
        need(harmAllowed(actor.data(), nullptr), "elapsed milliseconds independent of frame cadence");
    }
    reset(); relive(); tick(400); relive();
    need(field<int>(body(), 0x1c) == 600 && effects == 1, "duplicate live Relive does not renew protection");
    reset(); field<unsigned char>(body(), 0x18) = 1; field<int>(body(), 0x1c) = 3000; relive();
    need(field<int>(body(), 0x1c) == 3000 && effects == 0, "independent longer protection preserved");
    reset(); advanceEntry = true; relive();
    need(field<int>(body(), 0x1c) == 1000, "native entry may advance to another live state");
    reset(); R::scenePolicy = [](void*) { return false; }; relive();
    need(enters == 1 && effects == 0 && !field<unsigned char>(body(), 0x18),
         "legacy checkpoint policy keeps the original transition without the new shield");
    R::scenePolicy = nullptr;
    for (int invalid = 0; invalid < 6; ++invalid) {
        reset();
        if (invalid == 0) field<unsigned>(rule.data(), 8) = 7;
        if (invalid == 1) field<std::uint16_t>(actor.data(), 0x328) = 30104;
        if (invalid == 2) field<void*>(scene.data(), 0x37f8) = nullptr;
        if (invalid == 3) field<void*>(actor.data(), 0x36c) = nullptr;
        if (invalid == 4) field<int>(game.data(), 8) = 0;
        if (invalid == 5) failEntry = true;
        relive();
        need(enters == 1 && effects == 0 && !field<unsigned char>(body(), 0x18), "failed/non-adventure/NPC/foreign transition gets no shield");
    }
    need(VirtualFree(mapped, 0, MEM_RELEASE) != FALSE, "release owned retail instruction map");
    need(VirtualFree(gate, 0, MEM_RELEASE) != FALSE, "release owned harm gate prologue");
    std::printf("PASS revive protection: %u checks; real retail setter/tick/harm/draw instructions; transition/engine/graphics boundaries stubbed\n", checks);
}

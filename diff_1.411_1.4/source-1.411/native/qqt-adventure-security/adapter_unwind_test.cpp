// Own-process ordinary Adapter/SRW/CNG only. Synthetic session and bytes.
// No Hooks, native session exports, provider, DLL loading, socket IO or game.
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <bcrypt.h>
#include <array>
#include <cstddef>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <limits>
#include <new>
#include <vector>

namespace AllocationFault {
struct State {
    bool armed = false, injected = false;
    size_t failAt = 0, count = 0, bytes[32]{};
};
static thread_local State state;
static void Arm(size_t nth) { state = {}; state.armed = true; state.failAt = nth; }
static State Disarm() { state.armed = false; return state; }
static void* Allocate(size_t size) {
    if (state.armed) {
        const size_t index = state.count++;
        if (index < 32) state.bytes[index] = size;
        if (state.failAt && state.count == state.failAt) {
            state.injected = true;
            throw std::bad_alloc();
        }
    }
    if (void* result = std::malloc(size ? size : 1)) return result;
    throw std::bad_alloc();
}
} // namespace AllocationFault
void* operator new(size_t size) { return AllocationFault::Allocate(size); }
void* operator new[](size_t size) { return AllocationFault::Allocate(size); }
void operator delete(void* value) noexcept { std::free(value); }
void operator delete[](void* value) noexcept { std::free(value); }
void operator delete(void* value, size_t) noexcept { std::free(value); }
void operator delete[](void* value, size_t) noexcept { std::free(value); }

namespace OwnCalls {
static thread_local PSRWLOCK lastLock = nullptr;
static unsigned acquires = 0, releases = 0;
static int algorithms = 0, keys = 0;
static unsigned algorithmCreates = 0, algorithmCloses = 0, keyCreates = 0, keyCloses = 0;
static unsigned encryptCalls = 0, encryptSuccesses = 0, malformedNonce = 0;
static std::array<unsigned char, 12> lastNonce{};
static void WINAPI Acquire(PSRWLOCK lock) {
    ::AcquireSRWLockExclusive(lock);
    lastLock = lock;
    ++acquires;
}
static void WINAPI Release(PSRWLOCK lock) { ++releases; ::ReleaseSRWLockExclusive(lock); }
static NTSTATUS WINAPI OpenAlgorithm(BCRYPT_ALG_HANDLE* out, LPCWSTR name, LPCWSTR implementation, ULONG flags) {
    const auto result = ::BCryptOpenAlgorithmProvider(out, name, implementation, flags);
    if (result >= 0) { ++algorithms; ++algorithmCreates; }
    return result;
}
static NTSTATUS WINAPI CloseAlgorithm(BCRYPT_ALG_HANDLE algorithm, ULONG flags) {
    const auto result = ::BCryptCloseAlgorithmProvider(algorithm, flags);
    if (result >= 0) { --algorithms; ++algorithmCloses; }
    return result;
}
static NTSTATUS WINAPI GenerateKey(BCRYPT_ALG_HANDLE algorithm, BCRYPT_KEY_HANDLE* out,
        PUCHAR object, ULONG objectSize, PUCHAR secret, ULONG secretSize, ULONG flags) {
    const auto result = ::BCryptGenerateSymmetricKey(algorithm, out, object, objectSize, secret, secretSize, flags);
    if (result >= 0) { ++keys; ++keyCreates; }
    return result;
}
static NTSTATUS WINAPI DestroyKey(BCRYPT_KEY_HANDLE key) {
    const auto result = ::BCryptDestroyKey(key);
    if (result >= 0) { --keys; ++keyCloses; }
    return result;
}
static NTSTATUS WINAPI Encrypt(BCRYPT_KEY_HANDLE key, PUCHAR input, ULONG inputSize, VOID* padding,
        PUCHAR iv, ULONG ivSize, PUCHAR output, ULONG outputSize, ULONG* written, ULONG flags) {
    ++encryptCalls;
    const auto* auth = static_cast<BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO*>(padding);
    if (!auth || auth->cbNonce != lastNonce.size() || !auth->pbNonce) ++malformedNonce;
    else std::memcpy(lastNonce.data(), auth->pbNonce, lastNonce.size());
    const auto result = ::BCryptEncrypt(key, input, inputSize, padding, iv, ivSize, output, outputSize, written, flags);
    if (result >= 0) ++encryptSuccesses;
    return result;
}
// Save the non-blocking result first. Clean up only this recorded own lock,
// then let the caller assert. Original red must not strand the test thread.
static bool ProbeAndCleanOwnLock(bool& forcedCleanup) {
    if (!lastLock) { std::fprintf(stderr, "FIXTURE_ERROR missing own SRW lock\n"); std::exit(90); }
    const bool available = ::TryAcquireSRWLockExclusive(lastLock) != FALSE;
    if (!available) forcedCleanup = true;
    ::ReleaseSRWLockExclusive(lastLock);
    return available;
}
} // namespace OwnCalls

// Windows and STL declarations are already parsed. These test-only aliases
// transparently call real OS APIs once, without changing arguments/results.
#define AcquireSRWLockExclusive OwnCalls::Acquire
#define ReleaseSRWLockExclusive OwnCalls::Release
#define BCryptOpenAlgorithmProvider OwnCalls::OpenAlgorithm
#define BCryptCloseAlgorithmProvider OwnCalls::CloseAlgorithm
#define BCryptGenerateSymmetricKey OwnCalls::GenerateKey
#define BCryptDestroyKey OwnCalls::DestroyKey
#define BCryptEncrypt OwnCalls::Encrypt
#include "adapter.h"
#undef AcquireSRWLockExclusive
#undef ReleaseSRWLockExclusive
#undef BCryptOpenAlgorithmProvider
#undef BCryptCloseAlgorithmProvider
#undef BCryptGenerateSymmetricKey
#undef BCryptDestroyKey
#undef BCryptEncrypt

namespace A = QqtAdventureSecurity;
static unsigned cases = 0, failedCases = 0, assertions = 0, failures = 0;
static unsigned faultCases = 0, observedFaults = 0, forcedCleanups = 0;
struct Case {
    const char* name;
    unsigned before = failures;
    explicit Case(const char* label) : name(label) { ++cases; }
    ~Case() {
        const bool pass = before == failures;
        if (!pass) ++failedCases;
        std::printf("{\"case\":\"%s\",\"pass\":%s,\"newFailures\":%u}\n", name, pass ? "true" : "false", failures-before);
    }
};
static void Check(Case& c, bool pass, const char* expression, int line) {
    ++assertions;
    if (!pass) {
        ++failures;
        std::printf("{\"assertionFailure\":\"%s\",\"case\":\"%s\",\"line\":%d}\n", expression, c.name, line);
    }
}
#define CHECK(c, value) Check(c, !!(value), #value, __LINE__)
#define REQUIRE(value) do { if (!(value)) { std::fprintf(stderr, "FIXTURE_ERROR line %d: %s\n", __LINE__, #value); std::exit(90); } } while (false)

constexpr uint32_t Uin = 0x12345678, ClientTag = 0x01020304;
constexpr uint32_t Game = 77, Map = 1001;
constexpr uint16_t Room = 3;
using Packet = std::array<unsigned char, 0x800>;
static void Put32(unsigned char* out, uint32_t number) {
    for (size_t i = 0; i < 4; ++i) out[i] = static_cast<unsigned char>(number >> (24-i*8));
}
static Packet Request() {
    Packet packet{}; packet.fill(0xd6);
    Put32(packet.data(), Uin); Put32(packet.data()+4, ClientTag);
    packet[8] = 0; packet[9] = 18; packet[10] = 0x78; packet[11] = 0x11; packet[12] = packet[13] = 0;
    for (size_t i = 14; i < 28; ++i) packet[i] = static_cast<unsigned char>(0x21+i-14);
    return packet;
}
struct Fixture {
    A::Adapter adapter;
    A::SessionMaterial material{};
    std::array<unsigned char, 32> key{};
    Fixture(bool begin = true) {
        material.magic = 0x31415351; material.uin = Uin;
        for (size_t i = 0; i < key.size(); ++i) material.key[i] = key[i] = static_cast<unsigned char>(i+1);
        for (size_t i = 0; i < sizeof(material.identity); ++i) material.identity[i] = static_cast<unsigned char>(0x91+i);
        REQUIRE(adapter.SetSession(material));
        if (begin) adapter.BeginFirst(Game, Map);
    }
    A::Context Context(uint32_t game = Game, uint32_t stage = Game, uint32_t map = Map) const {
        A::Context context;
        context.uin = Uin; context.clientTag = ClientTag; context.room = Room;
        context.game = game; context.stage = stage; context.map = map;
        std::memcpy(context.session.data(), material.identity, context.session.size());
        return context;
    }
};
static uint64_t ReadSequence(const Packet& packet) {
    uint64_t value = 0;
    for (size_t i = 14+31; i < 14+A::HeaderSize; ++i) value = (value << 8) | packet[i];
    return value;
}
static uint64_t NonceSequence() {
    uint64_t value = 0;
    for (size_t i = 4; i < OwnCalls::lastNonce.size(); ++i) value = (value << 8) | OwnCalls::lastNonce[i];
    return value;
}
static void Closed(Case& c) {
    CHECK(c, OwnCalls::algorithms == 0 && OwnCalls::keys == 0);
    CHECK(c, OwnCalls::algorithmCreates == OwnCalls::algorithmCloses && OwnCalls::keyCreates == OwnCalls::keyCloses);
}
static void Trace(const char* label, const AllocationFault::State& state) {
    std::printf("{\"allocationTrace\":\"%s\",\"count\":%zu,\"sizes\":[", label, state.count);
    for (size_t i = 0; i < state.count && i < 32; ++i) std::printf("%s%zu", i ? "," : "", state.bytes[i]);
    std::printf("],\"injected\":%s}\n", state.injected ? "true" : "false");
}
static void ProbeHealthy(Case& c) {
    bool forced = false;
    const bool available = OwnCalls::ProbeAndCleanOwnLock(forced);
    CHECK(c, available && !forced);
}
static void CheckOutput(Case& c, const Fixture& f, const Packet& packet, uint32_t length, uint64_t sequence,
        uint32_t game = Game, uint32_t stage = Game, uint32_t map = Map) {
    const auto original = Request();
    CHECK(c, length == 14+A::BodySize);
    CHECK(c, std::memcmp(packet.data(), original.data(), 8) == 0 && packet[8] == 0 && packet[9] == 4+A::BodySize);
    CHECK(c, packet[10] == 0x78 && packet[11] == 0xa1 && !packet[12] && !packet[13]);
    CHECK(c, std::memcmp(packet.data()+14+A::BodySize, original.data()+14+A::BodySize, packet.size()-14-A::BodySize) == 0);
    CHECK(c, ReadSequence(packet) == sequence && NonceSequence() == sequence);
    CHECK(c, std::memcmp(OwnCalls::lastNonce.data(), "NXM1", 4) == 0 && OwnCalls::malformedNonce == 0);
    const std::vector<unsigned char> sealed(packet.begin()+14, packet.begin()+14+A::BodySize);
    std::array<unsigned char, A::PayloadSize> plaintext{};
    uint64_t actualSequence = 0;
    CHECK(c, A::Open(f.Context(game, stage, map), f.key, sealed, plaintext, actualSequence));
    CHECK(c, actualSequence == sequence && std::memcmp(plaintext.data(), original.data()+14, plaintext.size()) == 0);
    Closed(c);
}

static size_t Calibration(AllocationFault::State& saved) {
    Case c("calibration_actual_successful_Seal_allocation_sites");
    Fixture f;
    auto packet = Request(); uint32_t length = 28;
    const auto acquired = OwnCalls::acquires, released = OwnCalls::releases, encrypted = OwnCalls::encryptCalls;
    AllocationFault::Arm(0);
    const bool result = f.adapter.Rewrite(packet.data(), &length, Room);
    saved = AllocationFault::Disarm(); Trace("Rewrite_Seal_complete", saved);
    CHECK(c, result && !saved.injected);
    CHECK(c, saved.count >= 5 && saved.count <= 32);
    CHECK(c, OwnCalls::acquires == acquired+1 && OwnCalls::releases == released+1);
    CHECK(c, OwnCalls::encryptCalls == encrypted+1 && OwnCalls::encryptCalls == OwnCalls::encryptSuccesses);
    ProbeHealthy(c); CheckOutput(c, f, packet, length, 1);
    std::printf("{\"syntheticGoldenFrameHex\":\"");
    for (size_t i = 0; i < length; ++i) std::printf("%02x", packet[i]);
    std::printf("\"}\n");
    REQUIRE(saved.count >= 5 && saved.count <= 32);
    return saved.count;
}

static void BypassBeforeLock() {
    Case c("null_bounds_and_non_target_pass_without_lock_or_allocation");
    A::Adapter adapter;
    auto original = Request(), packet = original; uint32_t length = 28;
    const auto acquired = OwnCalls::acquires;
    CHECK(c, adapter.Rewrite(nullptr, &length, Room) && length == 28);
    CHECK(c, adapter.Rewrite(packet.data(), nullptr, Room) && packet == original);
    for (uint32_t invalid : {uint32_t(13), uint32_t(0x801)}) {
        length = invalid; CHECK(c, adapter.Rewrite(packet.data(), &length, Room) && length == invalid && packet == original);
    }
    for (size_t index : {size_t(10), size_t(11), size_t(12), size_t(13)}) {
        packet = original; packet[index] ^= 1; const auto expected = packet; length = 28;
        AllocationFault::Arm(1);
        const bool result = adapter.Rewrite(packet.data(), &length, Room);
        const auto trace = AllocationFault::Disarm();
        CHECK(c, result && length == 28 && packet == expected && trace.count == 0 && !trace.injected);
    }
    CHECK(c, OwnCalls::acquires == acquired);
    Closed(c);
}
static void Inactive() {
    Case c("inactive_target_pass_original_release_point");
    A::Adapter adapter; const auto original = Request(); auto packet = original; uint32_t length = 28;
    const auto acquired = OwnCalls::acquires, released = OwnCalls::releases;
    AllocationFault::Arm(1);
    const bool result = adapter.Rewrite(packet.data(), &length, Room);
    const auto trace = AllocationFault::Disarm();
    CHECK(c, result && length == 28 && packet == original && trace.count == 0 && !trace.injected);
    CHECK(c, OwnCalls::acquires == acquired+1 && OwnCalls::releases == released+1);
    ProbeHealthy(c); Closed(c);
}
static void FormatRejects() {
    Case c("active_format_and_identity_rejections_keep_fail_output_and_release");
    Fixture f; const auto encrypted = OwnCalls::encryptCalls;
    for (unsigned variant = 0; variant < 4; ++variant) {
        auto packet = Request(); uint32_t length = 28;
        if (variant == 0) length = 27;
        if (variant == 1) packet[8] = 1;
        if (variant == 2) packet[9] = 19;
        if (variant == 3) packet[0] ^= 1;
        const auto expected = packet;
        const auto acquired = OwnCalls::acquires, released = OwnCalls::releases;
        AllocationFault::Arm(1);
        const bool result = f.adapter.Rewrite(packet.data(), &length, Room);
        const auto trace = AllocationFault::Disarm();
        CHECK(c, !result && length == 0 && packet == expected && trace.count == 0 && !trace.injected);
        CHECK(c, OwnCalls::acquires == acquired+1 && OwnCalls::releases == released+1);
        ProbeHealthy(c);
    }
    auto packet = Request(); uint32_t length = 28;
    CHECK(c, f.adapter.Rewrite(packet.data(), &length, Room));
    CHECK(c, OwnCalls::encryptCalls == encrypted+1);
    CheckOutput(c, f, packet, length, 1);
}
static void SealRejects() {
    Case c("Seal_false_consumes_sequence_and_preserves_fail_output");
    Fixture f(false); const auto encrypted = OwnCalls::encryptCalls;
    for (unsigned variant = 0; variant < 3; ++variant) {
        auto packet = Request(); uint32_t length = 28;
        if (variant > 0) f.adapter.BeginFirst(Game, Map);
        if (variant == 2) packet[14] = packet[15] = 0;
        const auto expected = packet;
        const auto released = OwnCalls::releases;
        AllocationFault::Arm(1);
        const bool result = f.adapter.Rewrite(packet.data(), &length, variant == 1 ? 0 : Room);
        const auto trace = AllocationFault::Disarm();
        CHECK(c, !result && length == 0 && packet == expected && trace.count == 0 && !trace.injected);
        CHECK(c, OwnCalls::releases == released+1);
        ProbeHealthy(c); Closed(c);
    }
    auto packet = Request(); uint32_t length = 28;
    CHECK(c, f.adapter.Rewrite(packet.data(), &length, Room));
    CHECK(c, OwnCalls::encryptCalls == encrypted+1);
    CheckOutput(c, f, packet, length, 4);
}
static void NormalLifecycles() {
    Case c("normal_Seal_tag_stage_match_and_same_login_nonce_monotonicity");
    Fixture f; const auto encrypted = OwnCalls::encryptCalls;
    auto packet = Request(); uint32_t length = 28;
    CHECK(c, f.adapter.Rewrite(packet.data(), &length, Room));
    CheckOutput(c, f, packet, length, 1);
    auto corrupt = std::vector<unsigned char>(packet.begin()+14, packet.begin()+14+A::BodySize); corrupt.back() ^= 1;
    std::array<unsigned char, A::PayloadSize> plaintext{}; uint64_t sequence = 99;
    CHECK(c, !A::Open(f.Context(), f.key, corrupt, plaintext, sequence) && sequence == 0);
    for (auto byte : plaintext) CHECK(c, byte == 0);
    CHECK(c, f.adapter.SetSession(f.material));
    f.adapter.Begin(Game+1, Map+1); CHECK(c, f.adapter.Stage() == Game+1);
    packet = Request(); length = 28; CHECK(c, f.adapter.Rewrite(packet.data(), &length, Room));
    CheckOutput(c, f, packet, length, 2, Game, Game+1, Map+1);
    f.adapter.End(); CHECK(c, f.adapter.Stage() == 0);
    f.adapter.BeginFirst(Game+2, Map+2); packet = Request(); length = 28;
    CHECK(c, f.adapter.Rewrite(packet.data(), &length, Room));
    CheckOutput(c, f, packet, length, 3, Game+2, Game+2, Map+2);
    CHECK(c, OwnCalls::encryptCalls == encrypted+3);
    f.adapter.Close(); CHECK(c, f.adapter.Stage() == 0);
    const auto expected = Request(); packet = expected; length = 28;
    CHECK(c, f.adapter.Rewrite(packet.data(), &length, Room) && packet == expected && length == 28);
    ProbeHealthy(c); Closed(c);
}
static void OneAllocationFault(size_t nth, const AllocationFault::State& calibration) {
    char label[80]; std::snprintf(label, sizeof(label), "Rewrite_real_allocation_%02zu_of_%02zu", nth, calibration.count);
    Case c(label); ++faultCases;
    Fixture f;
    auto packet = Request(); uint32_t length = 28;
    REQUIRE(f.adapter.Rewrite(packet.data(), &length, Room));
    const auto seedNonce = OwnCalls::lastNonce;
    REQUIRE(ReadSequence(packet) == 1 && NonceSequence() == 1);
    const auto original = Request(); packet = original; length = 28;
    const auto acquired = OwnCalls::acquires, released = OwnCalls::releases;
    const auto encrypted = OwnCalls::encryptCalls, algorithms = OwnCalls::algorithmCreates, keyCreates = OwnCalls::keyCreates;
    OwnCalls::lastLock = nullptr;
    AllocationFault::Arm(nth);
    bool threw = false;
    try { (void)f.adapter.Rewrite(packet.data(), &length, Room); }
    catch (const std::bad_alloc&) { threw = true; }
    const auto trace = AllocationFault::Disarm();
    // Absolutely no assertion or call that may take this lock before cleanup.
    bool forced = false;
    const bool lockAvailable = OwnCalls::ProbeAndCleanOwnLock(forced);
    if (forced) ++forcedCleanups;
    if (threw && trace.injected) ++observedFaults;
    Trace(label, trace);
    std::printf("{\"unwind\":\"%s\",\"lockAvailableBeforeCleanup\":%s,\"forcedOwnLockCleanup\":%s,\"caughtBadAlloc\":%s,\"algorithmsAfterUnwind\":%d,\"keysAfterUnwind\":%d}\n",
                label, lockAvailable ? "true" : "false", forced ? "true" : "false", threw ? "true" : "false", OwnCalls::algorithms, OwnCalls::keys);
    CHECK(c, threw && trace.injected && trace.count == nth);
    bool prefixSame = true;
    for (size_t i = 0; i < nth; ++i) prefixSame = prefixSame && trace.bytes[i] == calibration.bytes[i];
    CHECK(c, prefixSame);
    CHECK(c, lockAvailable);
    CHECK(c, OwnCalls::acquires == acquired+1 && OwnCalls::releases == released+1);
    CHECK(c, packet == original && length == 28);
    CHECK(c, OwnCalls::encryptCalls == encrypted && OwnCalls::lastNonce == seedNonce);
    CHECK(c, OwnCalls::algorithmCreates == algorithms+1);
    CHECK(c, OwnCalls::keyCreates == keyCreates+(nth == 1 ? 0u : 1u));
    Closed(c);
    CHECK(c, f.adapter.Stage() == Game);
    packet = Request(); length = 28;
    CHECK(c, f.adapter.Rewrite(packet.data(), &length, Room));
    CheckOutput(c, f, packet, length, 3); // ++counter_ for the failed Seal stays consumed.
    CHECK(c, OwnCalls::lastNonce != seedNonce && OwnCalls::encryptCalls == encrypted+1);
    f.adapter.Begin(Game+1, Map+1); packet = Request(); length = 28;
    CHECK(c, f.adapter.Rewrite(packet.data(), &length, Room));
    CheckOutput(c, f, packet, length, 4, Game, Game+1, Map+1);
    f.adapter.End(); CHECK(c, f.adapter.Stage() == 0);
    f.adapter.BeginFirst(Game+2, Map+2); packet = Request(); length = 28;
    CHECK(c, f.adapter.Rewrite(packet.data(), &length, Room));
    CheckOutput(c, f, packet, length, 5, Game+2, Game+2, Map+2);
    f.adapter.Close(); CHECK(c, f.adapter.Stage() == 0); ProbeHealthy(c); Closed(c);
}
int main() {
    std::printf("{\"scope\":\"own ordinary adventure Adapter real SRW/CNG; deterministic actual new failure; no Hooks or network\",\"pointerBits\":%zu}\n", sizeof(void*)*8);
    AllocationFault::State calibration;
    const size_t count = Calibration(calibration);
    BypassBeforeLock(); Inactive(); FormatRejects(); SealRejects(); NormalLifecycles();
    for (size_t nth = 1; nth <= count; ++nth) OneAllocationFault(nth, calibration);
    std::printf("{\"summary\":true,\"cases\":%u,\"passed\":%u,\"failed\":%u,\"assertions\":%u,\"assertionFailures\":%u,\"skip\":0,\"selectedAllocationSites\":%zu,\"faultCases\":%u,\"observedBadAlloc\":%u,\"forcedOwnLockCleanup\":%u,\"remainingAlgorithms\":%d,\"remainingKeys\":%d}\n",
        cases, cases-failedCases, failedCases, assertions, failures, count, faultCases, observedFaults, forcedCleanups, OwnCalls::algorithms, OwnCalls::keys);
    return failedCases ? 1 : 0;
}

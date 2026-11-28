// Own-process, ordinary Adapter/CNG test. No Hooks, DLL loading, game, provider,
// NativeStage, socket IO, historical runners or process access.
#include <atomic>
#include <cstddef>
#include <cstdio>
#include <cstdlib>
#include <limits>
#include <new>
#include "wire.h"
#include "relay_codec.h"

namespace AllocationFault {
struct State {
    bool armed = false, injected = false;
    size_t failAt = 0, count = 0, bytes[32]{};
};
static thread_local State state;
static void Arm(size_t failAt) { state = {}; state.armed = true; state.failAt = failAt; }
static State Disarm() { state.armed = false; return state; }
static void* Allocate(size_t size) {
    if (state.armed) {
        const size_t at = state.count++;
        if (at < 32) state.bytes[at] = size;
        if (state.failAt && state.count == state.failAt) {
            state.injected = true;
            throw std::bad_alloc();
        }
    }
    if (void* value = std::malloc(size ? size : 1)) return value;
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
static unsigned algorithmCreates = 0, keyCreates = 0;
static void WINAPI Acquire(PSRWLOCK lock) {
    ::AcquireSRWLockExclusive(lock);
    lastLock = lock;
    ++acquires;
}
static void WINAPI Release(PSRWLOCK lock) { ++releases; ::ReleaseSRWLockExclusive(lock); }
static NTSTATUS WINAPI OpenAlgorithm(BCRYPT_ALG_HANDLE* out, LPCWSTR name, LPCWSTR implementation, ULONG flags) {
    const NTSTATUS result = ::BCryptOpenAlgorithmProvider(out, name, implementation, flags);
    if (result >= 0) { ++algorithms; ++algorithmCreates; }
    return result;
}
static NTSTATUS WINAPI CloseAlgorithm(BCRYPT_ALG_HANDLE algorithm, ULONG flags) {
    const NTSTATUS result = ::BCryptCloseAlgorithmProvider(algorithm, flags);
    if (result >= 0) --algorithms;
    return result;
}
static NTSTATUS WINAPI GenerateKey(BCRYPT_ALG_HANDLE algorithm, BCRYPT_KEY_HANDLE* out,
                                  PUCHAR object, ULONG objectSize, PUCHAR secret, ULONG secretSize, ULONG flags) {
    const NTSTATUS result = ::BCryptGenerateSymmetricKey(algorithm, out, object, objectSize, secret, secretSize, flags);
    if (result >= 0) { ++keys; ++keyCreates; }
    return result;
}
static NTSTATUS WINAPI DestroyKey(BCRYPT_KEY_HANDLE key) {
    const NTSTATUS result = ::BCryptDestroyKey(key);
    if (result >= 0) --keys;
    return result;
}
// This probes only the just-recorded own Adapter lock. On the original header,
// release the demonstrably stranded lock after recording failure, so no test
// thread or destructor is deliberately left hanging. Never wait on that lock.
static bool Probe(bool& forcedCleanup) {
    if (!lastLock) { std::fprintf(stderr, "FIXTURE_ERROR: missing own lock\n"); std::exit(90); }
    const bool available = ::TryAcquireSRWLockExclusive(lastLock) != FALSE;
    if (available) ::ReleaseSRWLockExclusive(lastLock);
    else { forcedCleanup = true; ::ReleaseSRWLockExclusive(lastLock); }
    return available;
}
} // namespace OwnCalls

// Dependencies were parsed above. These test-only aliases record calls to the
// real Windows SRW/CNG APIs in this one Adapter header, and never fake results.
#define AcquireSRWLockExclusive OwnCalls::Acquire
#define ReleaseSRWLockExclusive OwnCalls::Release
#define BCryptOpenAlgorithmProvider OwnCalls::OpenAlgorithm
#define BCryptCloseAlgorithmProvider OwnCalls::CloseAlgorithm
#define BCryptGenerateSymmetricKey OwnCalls::GenerateKey
#define BCryptDestroyKey OwnCalls::DestroyKey
#include "relay_compression.h"
#undef AcquireSRWLockExclusive
#undef ReleaseSRWLockExclusive
#undef BCryptOpenAlgorithmProvider
#undef BCryptCloseAlgorithmProvider
#undef BCryptGenerateSymmetricKey
#undef BCryptDestroyKey

namespace R = QqtRelayCompression;
static unsigned cases = 0, failedCases = 0, assertions = 0, failures = 0;
static const SOCKET OwnSocketId = static_cast<SOCKET>(104);
static constexpr uint32_t Stage = 77, Uin = 100001;
static constexpr uint16_t Player = 9;

[[noreturn]] static void SetupFailed(const char* expression, int line) {
    AllocationFault::Disarm();
    std::fprintf(stderr, "FIXTURE_ERROR line=%d expression=%s\n", line, expression);
    std::exit(90);
}
#define REQUIRE(expression) do { if (!(expression)) SetupFailed(#expression, __LINE__); } while (false)
struct Case {
    const char* name;
    unsigned beforeFailures = failures, beforeAssertions = assertions;
    explicit Case(const char* value) : name(value) { ++cases; }
    void Check(bool value, const char* expression, int line) {
        ++assertions;
        if (!value) { ++failures; std::printf("{\"assertion\":\"%s\",\"line\":%d,\"case\":\"%s\",\"status\":\"FAIL\"}\n", expression, line, name); }
    }
    ~Case() {
        if (failures != beforeFailures) ++failedCases;
        std::printf("{\"case\":\"%s\",\"status\":\"%s\",\"assertions\":%u,\"failures\":%u}\n", name,
                    failures == beforeFailures ? "PASS" : "FAIL", assertions-beforeAssertions, failures-beforeFailures);
    }
};
#define CHECK(testCase, expression) (testCase).Check(bool(expression), #expression, __LINE__)

static sockaddr_in Server() {
    sockaddr_in out{}; out.sin_family = AF_INET; out.sin_port = htons(18000); out.sin_addr.s_addr = htonl(0x7f000001); return out;
}
static R::Bytes NativePacket() {
    R::Bytes plain(512, 0), cipher;
    plain[0] = 0xa0; plain[3] = 1; plain[8] = 77;
    REQUIRE(QqtRelayCodec::Detail::Transform(plain.data(), plain.size(), true, cipher));
    R::Bytes raw(24 + cipher.size(), 0);
    QqtUDPRecovery::Put(raw.data(), raw.size(), 2);
    QqtUDPRecovery::Put(raw.data()+7, Player, 2); QqtUDPRecovery::Put(raw.data()+9, Uin, 4);
    QqtUDPRecovery::Put(raw.data()+13, 2, 2); raw[17] = 6;
    QqtUDPRecovery::Put(raw.data()+18, Player, 2); QqtUDPRecovery::Put(raw.data()+20, Uin, 4);
    std::copy(cipher.begin(), cipher.end(), raw.begin()+24);
    const auto checksum = QqtRelayCodec::Detail::Checksum(raw);
    raw[2] = static_cast<unsigned char>(checksum); raw[3] = static_cast<unsigned char>(checksum >> 8);
    REQUIRE(QqtRelayCodec::Detail::Checksum(raw) == 0);
    return raw;
}
struct Context {
    R::Adapter adapter;
    QqtAdventureSecurity::SessionMaterial material{};
    R::Key key{};
    sockaddr_in server = Server();
    R::Control hello{};
    explicit Context(bool seed = true) {
        material.magic = 0x31415351; material.uin = Uin;
        for (size_t i = 0; i < key.size(); ++i) material.key[i] = key[i] = static_cast<unsigned char>(0x30+i);
        for (size_t i = 0; i < sizeof(material.identity); ++i) material.identity[i] = static_cast<unsigned char>(1+i);
        REQUIRE(adapter.SetSession(material, true, 0));
        std::array<unsigned char, 24> presence{};
        QqtUDPRecovery::Put(presence.data(), presence.size(), 2);
        QqtUDPRecovery::Put(presence.data()+7, Player, 2); QqtUDPRecovery::Put(presence.data()+9, Uin, 4);
        QqtUDPRecovery::Put(presence.data()+13, 1, 2);
        adapter.ObserveNative(OwnSocketId, presence.data(), static_cast<int>(presence.size()),
                              reinterpret_cast<const sockaddr*>(&server), sizeof(server), Stage);
        if (seed) {
            R::Actions actions; adapter.Poll(OwnSocketId, 1000, Stage, actions);
            REQUIRE(actions.size() == 1);
            REQUIRE(R::OpenControl(actions[0].data.data(), actions[0].data.size(), key, hello));
            REQUIRE(hello.kind == R::Hello && hello.counter == 1 && R::Nonzero(hello.nonce));
        }
    }
    R::Bytes Ack(R::Control value) const {
        value.kind = R::Ack;
        for (size_t i = 0; i < value.nonce.size(); ++i) value.nonce[i] = static_cast<unsigned char>(0xb0+i);
        R::Bytes out; REQUIRE(R::SealControl(value, key, out)); return out;
    }
    R::ReceiveResult Receive(const R::Bytes& wire, uint64_t tick, R::Bytes& native, R::Actions& actions, uint32_t stage = Stage) {
        return adapter.Receive(OwnSocketId, wire.data(), wire.size(), server, tick, stage, native, actions);
    }
};

// Independent ordinary CNG producer, synthetic input only. All fixture-owned
// handles are closed before the fault window is armed.
static R::Bytes Data(const R::Control& hello, const R::Key& login, const R::Bytes& raw) {
    R::Bytes encoded; REQUIRE(QqtRelayCodec::EncodeRelayCodec(raw.data(), raw.size(), encoded));
    REQUIRE(encoded.size()+R::Overhead < raw.size());
    R::Key derived{}; REQUIRE(R::DeriveDataKey(hello, login, derived));
    R::Bytes wire(encoded.size()+R::Overhead, 0);
    std::memcpy(wire.data(), "QRZ1", 4); QqtUDPRecovery::Put(wire.data()+4, raw.size(), 2);
    for (size_t i = 6; i < 18; ++i) wire[i] = static_cast<unsigned char>(i+11);
    constexpr char domain[] = "QQTang relay codec data v1";
    R::Bytes aad(reinterpret_cast<const unsigned char*>(domain), reinterpret_cast<const unsigned char*>(domain)+sizeof(domain));
    aad.insert(aad.end(), wire.begin(), wire.begin()+6);
    BCRYPT_ALG_HANDLE algorithm = nullptr; BCRYPT_KEY_HANDLE key = nullptr;
    REQUIRE(::BCryptOpenAlgorithmProvider(&algorithm, BCRYPT_AES_ALGORITHM, nullptr, 0) >= 0);
    REQUIRE(::BCryptSetProperty(algorithm, BCRYPT_CHAINING_MODE,
            reinterpret_cast<PUCHAR>(const_cast<wchar_t*>(BCRYPT_CHAIN_MODE_GCM)), sizeof(BCRYPT_CHAIN_MODE_GCM), 0) >= 0);
    REQUIRE(::BCryptGenerateSymmetricKey(algorithm, &key, nullptr, 0, derived.data(), static_cast<ULONG>(derived.size()), 0) >= 0);
    BCRYPT_AUTHENTICATED_CIPHER_MODE_INFO auth; BCRYPT_INIT_AUTH_MODE_INFO(auth);
    auth.pbNonce = wire.data()+6; auth.cbNonce = 12; auth.pbAuthData = aad.data(); auth.cbAuthData = static_cast<ULONG>(aad.size());
    auth.pbTag = wire.data()+wire.size()-16; auth.cbTag = 16; ULONG written = 0;
    REQUIRE(::BCryptEncrypt(key, encoded.data(), static_cast<ULONG>(encoded.size()), &auth, nullptr, 0,
                           wire.data()+18, static_cast<ULONG>(encoded.size()), &written, 0) >= 0);
    REQUIRE(written == encoded.size());
    REQUIRE(::BCryptDestroyKey(key) >= 0); REQUIRE(::BCryptCloseAlgorithmProvider(algorithm, 0) >= 0);
    SecureZeroMemory(derived.data(), derived.size());
    return wire;
}

static void Trace(const char* label, const AllocationFault::State& state) {
    std::printf("{\"allocationTrace\":\"%s\",\"count\":%zu,\"sizes\":[", label, state.count);
    for (size_t i = 0; i < state.count && i < 32; ++i) std::printf("%s%zu", i ? "," : "", state.bytes[i]);
    std::printf("],\"injected\":%s}\n", state.injected ? "true" : "false");
}
static void CngClosed(Case& testCase) { CHECK(testCase, OwnCalls::algorithms == 0 && OwnCalls::keys == 0); }

static void PollFault(const char* name, size_t nth, bool seeded) {
    Case testCase(name);
    {
        Context context(seeded); R::Actions actions;
        bool threw = false, forced = false;
        const unsigned acquired = OwnCalls::acquires, released = OwnCalls::releases;
        AllocationFault::Arm(nth);
        try { context.adapter.Poll(OwnSocketId, seeded ? 4000 : 1000, Stage, actions); }
        catch (const std::bad_alloc&) { threw = true; }
        const auto trace = AllocationFault::Disarm();
        Trace(name, trace);
        CHECK(testCase, threw && trace.injected && trace.count == nth);
        CHECK(testCase, trace.bytes[nth-1] == (nth == 1 ? R::ControlSize : sizeof(R::Outgoing)));
        CHECK(testCase, actions.empty());
        CHECK(testCase, OwnCalls::acquires == acquired+1);
        const bool available = OwnCalls::Probe(forced);
        CHECK(testCase, available);
        CHECK(testCase, OwnCalls::releases == released+1);
        CHECK(testCase, OwnCalls::algorithms == 1 && OwnCalls::keys == 1);
        const unsigned keyCreates = OwnCalls::keyCreates, algorithmCreates = OwnCalls::algorithmCreates;
        std::printf("{\"unwind\":\"%s\",\"lockAvailable\":%s,\"forcedOwnLockCleanup\":%s,\"cachedAlgorithms\":%d,\"cachedKeys\":%d}\n",
                    name, available ? "true" : "false", forced ? "true" : "false", OwnCalls::algorithms, OwnCalls::keys);
        // The exception propagates; only the fixture catches it. No retry is
        // performed by the candidate, and partially incremented counters stay.
        context.adapter.Poll(OwnSocketId, seeded ? 4001 : 1001, Stage, actions);
        CHECK(testCase, actions.size() == 1);
        R::Control next; REQUIRE(actions.size() == 1 && R::OpenControl(actions[0].data.data(), actions[0].data.size(), context.key, next));
        CHECK(testCase, next.kind == R::Hello && next.counter == (seeded ? 3u : 2u));
        CHECK(testCase, !seeded || next.nonce == context.hello.nonce);
        CHECK(testCase, OwnCalls::keyCreates == keyCreates && OwnCalls::algorithmCreates == algorithmCreates);
        const auto raw = NativePacket(), wire = Data(next, context.key, raw);
        R::Bytes native; R::Actions responses;
        CHECK(testCase, context.Receive(wire, 4002, native, responses) == R::ReceiveResult::Data && native == raw && responses.empty());
    }
    CngClosed(testCase);
}

static void ConfirmFault(const char* name, size_t nth) {
    Case testCase(name);
    {
        Context context; auto ack = context.Ack(context.hello); R::Bytes native; R::Actions responses;
        bool threw = false, forced = false;
        const unsigned acquired = OwnCalls::acquires, released = OwnCalls::releases;
        AllocationFault::Arm(nth);
        try { context.Receive(ack, 1001, native, responses); }
        catch (const std::bad_alloc&) { threw = true; }
        const auto trace = AllocationFault::Disarm(); Trace(name, trace);
        CHECK(testCase, threw && trace.injected && trace.count == nth);
        CHECK(testCase, trace.bytes[nth-1] == (nth == 1 ? R::ControlSize : sizeof(R::Outgoing)));
        CHECK(testCase, responses.empty() && native.empty());
        CHECK(testCase, OwnCalls::acquires == acquired+1);
        const bool available = OwnCalls::Probe(forced);
        CHECK(testCase, available); CHECK(testCase, OwnCalls::releases == released+1);
        std::printf("{\"unwind\":\"%s\",\"lockAvailable\":%s,\"forcedOwnLockCleanup\":%s}\n", name,
                    available ? "true" : "false", forced ? "true" : "false");
        CHECK(testCase, context.Receive(ack, 1002, native, responses) == R::ReceiveResult::Control && responses.size() == 1);
        R::Control confirm, challenge;
        REQUIRE(responses.size() == 1 && R::OpenControl(responses[0].data.data(), responses[0].data.size(), context.key, confirm));
        REQUIRE(R::OpenControl(ack.data(), ack.size(), context.key, challenge));
        CHECK(testCase, confirm.kind == R::Confirm && confirm.counter == context.hello.counter && confirm.nonce == challenge.nonce);
        CHECK(testCase, confirm.nonce != context.hello.nonce && confirm.game == Stage && confirm.player == Player);
        responses.clear();
        CHECK(testCase, context.Receive(ack, 1003, native, responses) == R::ReceiveResult::Drop && responses.empty());
        const auto raw = NativePacket(), wire = Data(context.hello, context.key, raw);
        CHECK(testCase, context.Receive(wire, 1004, native, responses) == R::ReceiveResult::Data && native == raw);
    }
    CngClosed(testCase);
}

static void NativeFault(const char* name, size_t nth, size_t expectedSize) {
    Case testCase(name);
    {
        Context context; const auto raw = NativePacket(), wire = Data(context.hello, context.key, raw);
        R::Bytes native; R::Actions responses;
        bool threw = false, forced = false;
        const unsigned acquired = OwnCalls::acquires, released = OwnCalls::releases;
        AllocationFault::Arm(nth);
        try { context.Receive(wire, 1001, native, responses); }
        catch (const std::bad_alloc&) { threw = true; }
        const auto trace = AllocationFault::Disarm(); Trace(name, trace);
        CHECK(testCase, threw && trace.injected && trace.count == nth);
        CHECK(testCase, trace.bytes[nth-1] == (expectedSize ? expectedSize : wire.size()-R::Overhead));
        CHECK(testCase, native.empty() && responses.empty());
        CHECK(testCase, OwnCalls::acquires == acquired+1);
        const bool available = OwnCalls::Probe(forced);
        CHECK(testCase, available); CHECK(testCase, OwnCalls::releases == released+1);
        CHECK(testCase, OwnCalls::algorithms == 1 && OwnCalls::keys == 1);
        std::printf("{\"unwind\":\"%s\",\"lockAvailable\":%s,\"forcedOwnLockCleanup\":%s}\n", name,
                    available ? "true" : "false", forced ? "true" : "false");
        CHECK(testCase, context.Receive(wire, 1002, native, responses) == R::ReceiveResult::Data && native == raw && responses.empty());
        CHECK(testCase, context.Receive(wire, 1003, native, responses) == R::ReceiveResult::Data && native == raw && responses.empty());
        auto corrupt = wire; corrupt.back() ^= 1;
        CHECK(testCase, context.Receive(corrupt, 1004, native, responses) == R::ReceiveResult::Drop && native.empty());
        CHECK(testCase, context.Receive(wire, 1005, native, responses) == R::ReceiveResult::Data && native == raw);
    }
    CngClosed(testCase);
}

static void AllocationCalibration() {
    Case testCase("allocation_callsite_calibration");
    {
        Context context; const auto raw = NativePacket(), wire = Data(context.hello, context.key, raw);
        R::Bytes native; R::Actions responses;
        AllocationFault::Arm(0);
        const auto result = context.Receive(wire, 1001, native, responses);
        const auto trace = AllocationFault::Disarm(); Trace("Receive_OpenData_and_codec", trace);
        CHECK(testCase, result == R::ReceiveResult::Data && native == raw);
        CHECK(testCase, trace.count == 7);
        CHECK(testCase, trace.bytes[2] == wire.size()-R::Overhead && trace.bytes[3] == trace.bytes[2]);
        CHECK(testCase, trace.bytes[4] == raw.size() && raw.size() == 536);
        CHECK(testCase, trace.bytes[5] == 512 && trace.bytes[6] == 512);
        bool forced = false; CHECK(testCase, OwnCalls::Probe(forced) && !forced);
    }
    CngClosed(testCase);
}

static void NormalNegotiation() {
    Case testCase("normal_controls_nonce_counter_and_duplicate_data");
    {
        Context context; R::Actions actions, responses; R::Bytes native;
        const auto raw = NativePacket(), wire = Data(context.hello, context.key, raw);
        CHECK(testCase, context.Receive(wire, 1001, native, responses) == R::ReceiveResult::Data && native == raw);
        CHECK(testCase, context.Receive(wire, 1002, native, responses) == R::ReceiveResult::Data && native == raw);
        context.adapter.Poll(OwnSocketId, 3999, Stage, actions); CHECK(testCase, actions.empty());
        context.adapter.Poll(OwnSocketId, 4000, Stage, actions); REQUIRE(actions.size() == 1);
        R::Control second; REQUIRE(R::OpenControl(actions[0].data.data(), actions[0].data.size(), context.key, second));
        CHECK(testCase, second.counter == 2 && second.nonce == context.hello.nonce);
        const auto stale = context.Ack(context.hello), ack = context.Ack(second);
        CHECK(testCase, context.Receive(stale, 4001, native, responses) == R::ReceiveResult::Drop && responses.empty());
        CHECK(testCase, context.Receive(ack, 4002, native, responses) == R::ReceiveResult::Control && responses.size() == 1);
        R::Control confirm, parsedAck; REQUIRE(R::OpenControl(responses[0].data.data(), responses[0].data.size(), context.key, confirm));
        REQUIRE(R::OpenControl(ack.data(), ack.size(), context.key, parsedAck));
        CHECK(testCase, confirm.kind == R::Confirm && confirm.counter == 2 && confirm.nonce == parsedAck.nonce && confirm.nonce != second.nonce);
        responses.clear(); CHECK(testCase, context.Receive(ack, 4003, native, responses) == R::ReceiveResult::Drop && responses.empty());
        CHECK(testCase, context.Receive(wire, 4004, native, responses) == R::ReceiveResult::Data && native == raw);
        actions.clear(); context.adapter.Poll(OwnSocketId, 13999, Stage, actions); CHECK(testCase, actions.empty());
        context.adapter.Poll(OwnSocketId, 14000, Stage, actions); REQUIRE(actions.size() == 1);
        R::Control renewal; REQUIRE(R::OpenControl(actions[0].data.data(), actions[0].data.size(), context.key, renewal));
        CHECK(testCase, renewal.counter == 3 && renewal.nonce == second.nonce);
        bool forced = false; CHECK(testCase, OwnCalls::Probe(forced) && !forced);
    }
    CngClosed(testCase);
}

static void ShortAndInvalidInputs() {
    Case testCase("short_wrong_endpoint_and_invalid_control_release");
    {
        Context context; R::Bytes native{1, 2, 3}; R::Actions responses;
        const R::Bytes ordinary{1, 2, 3};
        CHECK(testCase, context.Receive(ordinary, 1001, native, responses) == R::ReceiveResult::Pass && native.empty());
        const auto ack = context.Ack(context.hello);
        for (size_t size : {size_t(4), size_t(20), R::ControlSize-1}) {
            R::Bytes shortControl(ack.begin(), ack.begin()+size);
            CHECK(testCase, context.Receive(shortControl, 1002, native, responses) == R::ReceiveResult::Drop && responses.empty());
            bool forced = false; CHECK(testCase, OwnCalls::Probe(forced) && !forced);
        }
        R::Bytes shortData{'Q', 'R', 'Z', '1'};
        CHECK(testCase, context.Receive(shortData, 1003, native, responses) == R::ReceiveResult::Drop && native.empty());
        auto wrong = context.server; wrong.sin_port = htons(18001);
        CHECK(testCase, context.adapter.Receive(OwnSocketId, ack.data(), ack.size(), wrong, 1004, Stage, native, responses) == R::ReceiveResult::Drop);
        CHECK(testCase, context.adapter.Receive(OwnSocketId+1, ack.data(), ack.size(), context.server, 1004, Stage, native, responses) == R::ReceiveResult::Drop);
        auto corrupt = ack; corrupt.back() ^= 1;
        CHECK(testCase, context.Receive(corrupt, 1005, native, responses) == R::ReceiveResult::Drop && responses.empty());
        auto future = context.hello; future.counter += 1;
        CHECK(testCase, context.Receive(context.Ack(future), 1006, native, responses) == R::ReceiveResult::Drop && responses.empty());
        CHECK(testCase, context.Receive(ack, 1007, native, responses) == R::ReceiveResult::Control && responses.size() == 1);
        bool forced = false; CHECK(testCase, OwnCalls::Probe(forced) && !forced);
    }
    CngClosed(testCase);
}

static void EarlyLimitsAndStage() {
    Case testCase("output_limits_stage_reset_and_disabled_paths");
    {
        R::Adapter disabled; R::Actions actions;
        disabled.Poll(OwnSocketId, 0, Stage, actions); CHECK(testCase, actions.empty() && !disabled.Enabled());
        Context context; R::Bytes native; R::Actions responses;
        actions.resize(16); context.adapter.Poll(OwnSocketId, 4000, Stage, actions); CHECK(testCase, actions.size() == 16);
        bool forced = false; CHECK(testCase, OwnCalls::Probe(forced) && !forced);
        actions.clear(); context.adapter.Poll(OwnSocketId, 4001, Stage, actions); REQUIRE(actions.size() == 1);
        R::Control second; REQUIRE(R::OpenControl(actions[0].data.data(), actions[0].data.size(), context.key, second));
        CHECK(testCase, second.counter == 2 && second.nonce == context.hello.nonce);
        const auto ack = context.Ack(second); responses.resize(16);
        CHECK(testCase, context.Receive(ack, 4002, native, responses) == R::ReceiveResult::Drop && responses.size() == 16);
        responses.clear(); CHECK(testCase, context.Receive(ack, 4003, native, responses) == R::ReceiveResult::Control && responses.size() == 1);
        const auto raw = NativePacket(), oldData = Data(second, context.key, raw); responses.clear();
        CHECK(testCase, context.Receive(oldData, 4004, native, responses, Stage+1) == R::ReceiveResult::Drop);
        actions.clear(); context.adapter.Poll(OwnSocketId, 4005, Stage+1, actions); REQUIRE(actions.size() == 1);
        R::Control changed; REQUIRE(R::OpenControl(actions[0].data.data(), actions[0].data.size(), context.key, changed));
        CHECK(testCase, changed.counter == 3 && changed.game == Stage+1 && changed.nonce != second.nonce);
        CHECK(testCase, context.Receive(oldData, 4006, native, responses, Stage+1) == R::ReceiveResult::Drop);
        const auto current = Data(changed, context.key, raw);
        CHECK(testCase, context.Receive(current, 4007, native, responses, Stage+1) == R::ReceiveResult::Data && native == raw);
        CHECK(testCase, context.adapter.SetSession(context.material, false, 5000));
        CHECK(testCase, context.Receive(current, 34999, native, responses, Stage+1) == R::ReceiveResult::Data && native == raw);
        CHECK(testCase, context.Receive(current, 35000, native, responses, Stage+1) == R::ReceiveResult::Drop && native.empty());
        CHECK(testCase, context.Receive(raw, 35001, native, responses, Stage+1) == R::ReceiveResult::Pass);
        CHECK(testCase, OwnCalls::Probe(forced) && !forced);
    }
    CngClosed(testCase);
}

int main() {
    std::printf("{\"scope\":\"own Adapter real SRW/CNG and deterministic real operator-new failure; no socket IO or Hooks\",\"pointerBits\":%zu}\n", sizeof(void*)*8);
    AllocationCalibration();
    NormalNegotiation(); ShortAndInvalidInputs(); EarlyLimitsAndStage();
    PollFault("Poll_initial_wire_allocation", 1, false);
    PollFault("Poll_initial_actions_allocation", 2, false);
    PollFault("Poll_renewal_wire_allocation", 1, true);
    ConfirmFault("Receive_confirm_wire_allocation", 1);
    ConfirmFault("Receive_response_actions_allocation", 2);
    NativeFault("Receive_decrypt_plaintext_allocation", 3, 0);
    NativeFault("Receive_codec_native_reserve_allocation", 5, 536);
    NativeFault("Receive_codec_transform_output_allocation", 7, 512);
    std::printf("{\"summary\":true,\"cases\":%u,\"passed\":%u,\"failed\":%u,\"assertions\":%u,\"assertionFailures\":%u,\"skip\":0,\"remainingTrackedAlgorithms\":%d,\"remainingTrackedKeys\":%d}\n",
                cases, cases-failedCases, failedCases, assertions, failures, OwnCalls::algorithms, OwnCalls::keys);
    return failedCases ? 1 : 0;
}

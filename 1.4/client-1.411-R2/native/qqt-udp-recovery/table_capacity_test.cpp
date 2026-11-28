// Only independent ordinary Adapter/SocketGeneration objects, the pure counter,
// self-owned Winsock handles and a single loopback datagram. No Hooks, Install,
// game module, Stage/provider, process-memory reader or real account material.
#define QQT_TABLE_CAPACITY_TEST
#include "adapter.h"
#include "socket_generation.h"
#include <atomic>
#include <cstdio>
#include <cstring>
#include <stdexcept>
#include <thread>
#include <vector>

namespace QqtTableCapacity {
struct TestAccess {
    static void Totals(Counter& c, uint32_t released, uint32_t refused) {
        c.value_.releasedSlots = released; c.value_.capacityRefusals = refused;
    }
};
}
namespace QqtUDPRecovery {
struct TableCapacityTestAccess {
    static SocketGeneration::Token EnterAt(SocketGeneration& g, SOCKET s, uint64_t now) {
        return g.EnterAt(s, now);
    }
    static SocketGeneration::Token CreatedAt(SocketGeneration& g, SOCKET s, uint64_t now, unsigned& cleanups) {
        return g.CreatedAt(s, now, [&](SOCKET actual) { if (actual == s) ++cleanups; });
    }
    static void Exhaust(SocketGeneration& g) { g.serial_ = (std::numeric_limits<uint64_t>::max)(); }
    static SRWLOCK* Lock(SocketGeneration& g) { return &g.lock_; }
    static SRWLOCK* Lock(Adapter& a) { return &a.lock_; }
};
}
using Snapshot = QqtTableCapacity::Snapshot;
using Access = QqtUDPRecovery::TableCapacityTestAccess;
using Registry = QqtUDPRecovery::SocketGeneration;
using Adapter = QqtUDPRecovery::Adapter;
static unsigned passed = 0, failed = 0, fixtureErrors = 0, casesFinished = 0;
static unsigned made = 0, closed = 0, cleanupErrors = 0;
static const char* currentCase = "startup";
static void Require(bool value, const char* message) {
    if (!value) throw std::runtime_error(message);
}
static void Check(bool value, const char* message) {
    if (value) ++passed; else ++failed;
    std::printf("{\"kind\":\"assertion\",\"case\":\"%s\",\"status\":\"%s\",\"assertion\":\"%s\"}\n",
                currentCase, value ? "PASS" : "FAIL", message);
}
static bool Zero(const Snapshot& s) { const Snapshot zero{}; return !std::memcmp(&s, &zero, sizeof(s)); }
static void Print(const char* table, const Snapshot& s) {
    std::printf("{\"kind\":\"sample\",\"case\":\"%s\",\"table\":\"%s\",\"sampledAt\":%llu,"
                "\"firstFullAt\":%llu,\"releasedSlots\":%u,\"capacityRefusals\":%u,\"occupancy\":%u,"
                "\"peak\":%u,\"capacity\":%u,\"flags\":%u}\n", currentCase, table,
                static_cast<unsigned long long>(s.sampledAt), static_cast<unsigned long long>(s.firstFullAt),
                s.releasedSlots, s.capacityRefusals, unsigned(s.occupancy), unsigned(s.peak),
                unsigned(s.capacity), unsigned(s.flags));
}
template<class Table> static Snapshot Take(Table& table, uint64_t now, const char* name) {
    Snapshot out{};
    Require(table.TryCapacitySnapshot(now, out), "uncontended sample unexpectedly failed");
    Print(name, out);
    Check((out.flags & QqtTableCapacity::Known) && !(out.flags &
          (QqtTableCapacity::CounterSaturated | QqtTableCapacity::Inconsistent | QqtTableCapacity::TimeUncertain)),
          "ordinary sample is known and complete");
    Check(out.sampledAt == now, "sample retains supplied acquisition tick");
    return out;
}
static int64_t AddedBetween(const Snapshot& before, const Snapshot& after) {
    return int64_t(after.occupancy) - before.occupancy + int64_t(after.releasedSlots) - before.releasedSlots;
}
struct Errors {
    int wsa; DWORD win32;
    static Errors Mark() { SetLastError(17771); WSASetLastError(17772); return {WSAGetLastError(), GetLastError()}; }
    bool Unchanged() const { const int a = WSAGetLastError(); const DWORD b = GetLastError(); return a == wsa && b == win32; }
};
struct Pool {
    std::vector<SOCKET> sockets;
    ~Pool() { for (SOCKET s : sockets) if (s != INVALID_SOCKET) {
        if (::closesocket(s) == 0) ++closed; else ++cleanupErrors;
    } }
    SOCKET Add(int type = SOCK_DGRAM) {
        const SOCKET s = ::socket(AF_INET, type, type == SOCK_DGRAM ? IPPROTO_UDP : IPPROTO_TCP);
        Require(s != INVALID_SOCKET, "self-owned socket creation failed");
        ++made; sockets.push_back(s); return s;
    }
    void Fill(size_t count) { sockets.reserve(count); while (sockets.size() < count) Add(); }
    SOCKET Close(size_t index) {
        const SOCKET s = sockets.at(index);
        Require(s != INVALID_SOCKET && ::closesocket(s) == 0, "self-owned actual close failed");
        ++closed; sockets[index] = INVALID_SOCKET; return s;
    }
    bool Distinct() const {
        for (size_t i = 0; i < sockets.size(); ++i)
            for (size_t j = 0; j < i; ++j) if (sockets[i] == sockets[j]) return false;
        return true;
    }
};
static sockaddr_in Address(SOCKET socket) {
    sockaddr_in result{}; result.sin_family = AF_INET;
    result.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
    Require(::bind(socket, reinterpret_cast<const sockaddr*>(&result), sizeof(result)) == 0, "own loopback bind");
    int size = sizeof(result);
    Require(::getsockname(socket, reinterpret_cast<sockaddr*>(&result), &size) == 0, "own getsockname");
    DWORD timeout = 1000;
    Require(::setsockopt(socket, SOL_SOCKET, SO_RCVTIMEO, reinterpret_cast<const char*>(&timeout), sizeof(timeout)) == 0,
            "bounded own receive timeout");
    return result;
}
static QqtAdventureSecurity::SessionMaterial Material(unsigned version = 1) {
    QqtAdventureSecurity::SessionMaterial m{}; m.magic = 0x31415351; m.uin = 1000001;
    m.identity[0] = static_cast<unsigned char>(version); m.identity[1] = 2; m.identity[2] = 3;
    for (unsigned i = 0; i < 32; ++i) m.key[i] = static_cast<unsigned char>(i + version);
    return m;
}
static std::array<unsigned char, 24> Presence(unsigned type = 1) {
    std::array<unsigned char, 24> p{}; p[1] = 24; p[8] = 1;
    QqtUDPRecovery::Put(p.data() + 9, 1000001, 4); p[14] = static_cast<unsigned char>(type); p[17] = 6; p[23] = 1;
    return p;
}
static bool Probe(Adapter& a, SOCKET s, const sockaddr_in& target, uint64_t tick, unsigned type = 1,
                  bool* retired = nullptr, QqtUDPRecovery::Packet* saved = nullptr) {
    const auto p = Presence(type); QqtUDPRecovery::Packet output{};
    const bool result = a.Probe(s, p.data(), int(p.size()), reinterpret_cast<const sockaddr*>(&target),
                               sizeof(target), tick, output, 0, retired);
    if (saved) *saved = output;
    return result;
}

static void PureCounter() {
    using namespace QqtTableCapacity;
    Counter c(3); Snapshot a{}, b{};
    c.Copy(10, 0, a);
    Check(a.flags == Known && a.capacity == 3 && !a.occupancy && !a.peak && !a.firstFullAt,
          "empty counter does not infer fullness from zero initialized bytes");
    c.Added(20); c.Added(21); c.Copy(22, 2, b);
    Check(b.occupancy == 2 && b.peak == 2 && !(b.flags & FirstFullSeen), "not yet full has no full event");
    c.Added(30); c.Copy(31, 3, b);
    Check((b.flags & FirstFullSeen) && b.firstFullAt == 30 && b.capacityRefusals == 0,
          "first full is allocation event before any refusal");
    c.CapacityRefused(); c.CapacityRefused(); c.Copy(32, 3, a);
    Check(a.capacityRefusals == 2 && a.occupancy == 3 && a.releasedSlots == 0 && a.firstFullAt == 30,
          "refusals leave occupancy release totals and first event unchanged");
    c.Released(2); c.Added(40); c.Copy(41, 2, b);
    Check(b.releasedSlots == 2 && b.peak == 3 && b.firstFullAt == 30 && AddedBetween(a, b) == 1,
          "delta occupancy plus delta releases recovers one admission");
    c.Released(2); c.Copy(42, 0, b);
    Check(b.releasedSlots == 4 && !b.occupancy && b.peak == 3 && b.firstFullAt == 30,
          "clear preserves object lifetime peak and event totals");
    c.Copy(29, 0, b);
    Check((b.flags & TimeUncertain) && b.sampledAt == 29 && b.firstFullAt == 30,
          "earlier caller timestamp is explicit uncertainty rather than overwritten freshness");
    Counter zeroTick(1); zeroTick.Added(0); zeroTick.Copy(1, 1, b);
    Check((b.flags & FirstFullSeen) && b.firstFullAt == 0, "zero tick remains distinguishable from no full event by flag");
    Counter saturate(2); saturate.Added(1); saturate.Added(2);
    TestAccess::Totals(saturate, UINT32_MAX - 1, UINT32_MAX - 1);
    saturate.Released(1); saturate.CapacityRefused(); saturate.Released(1); saturate.CapacityRefused();
    saturate.Copy(3, 0, b);
    Check(b.releasedSlots == UINT32_MAX && b.capacityRefusals == UINT32_MAX && (b.flags & CounterSaturated),
          "test-seeded counters saturate without wrap and invalidate delta interpretation");
    Counter mismatch(2); mismatch.Added(4); mismatch.Copy(5, 0, b);
    Check((b.flags & Inconsistent) && b.occupancy == 1, "actual-slot mismatch is explicit and not silently corrected");
    mismatch.Copy(6, 1, b);
    Check(b.flags & Inconsistent, "inconsistency evidence remains sticky for object lifetime");
    Counter underflow(1); underflow.Released(1); underflow.Copy(7, 0, b);
    Check((b.flags & Inconsistent) && b.releasedSlots == 1 && b.occupancy == 0,
          "release underflow never wraps occupancy");
    Counter overfill(1); overfill.Added(1); overfill.Added(2); overfill.Copy(3, 1, b);
    Check((b.flags & Inconsistent) && b.occupancy == 1 && b.firstFullAt == 1,
          "unexpected add above capacity never wraps or changes the first event");
}

static void GenerationValidInvalid() {
    Registry g; Pool p; const SOCKET udp = p.Add(), tcp = p.Add(SOCK_STREAM), dead = p.Add();
    const auto initial = Take(g, 10, "Generation");
    Check(initial.capacity == 256 && initial.occupancy == 0, "Generation starts empty with real capacity");
    const auto e1 = Errors::Mark(); const auto u = g.Enter(udp); const bool sameErrors1 = e1.Unchanged();
    Check(u.generation && sameErrors1, "unknown live UDP enters and preserves both error observations");
    const auto e2 = Errors::Mark(); const auto t = g.Enter(tcp); const bool sameErrors2 = e2.Unchanged();
    Check(t.generation && sameErrors2, "unknown live TCP enters and preserves both error observations");
    const auto e3 = Errors::Mark(); const auto again = g.Enter(udp); const bool sameErrors3 = e3.Unchanged();
    Check(again.generation == u.generation && sameErrors3, "known Enter keeps generation and errors");
    unsigned cleanups = 0; const auto e4 = Errors::Mark();
    const auto replaced = g.Created(udp, [&](SOCKET s) { if (s == udp) ++cleanups; });
    const bool sameErrors4 = e4.Unchanged();
    Check(replaced.generation > u.generation && cleanups == 1 && sameErrors4,
          "public Created retains cleanup and errors while replacing known generation");
    auto after = Take(g, GetTickCount64(), "Generation");
    Check(after.occupancy == 2 && after.releasedSlots == 1 && AddedBetween(initial, after) == 3,
          "same numeric Created is one logical release and one admission");
    Check(!g.Closed(u, 0, [&](SOCKET) { ++cleanups; }) && cleanups == 1,
          "old close token neither clears replacement nor calls cleanup");
    p.Close(2);
    const auto e5 = Errors::Mark(); const auto invalid = g.Enter(dead); const bool sameErrors5 = e5.Unchanged();
    Check(!invalid.generation && sameErrors5, "actually closed unknown handle allocates no entry and preserves errors");
    Check(!g.Enter(INVALID_SOCKET).generation, "INVALID_SOCKET allocates no entry");
    Check(!g.Created(INVALID_SOCKET, [&](SOCKET) { ++cleanups; }).generation && cleanups == 1,
          "failed creation remains inert without cleanup");
    auto noChange = Take(g, GetTickCount64(), "Generation");
    Check(noChange.occupancy == 2 && noChange.releasedSlots == 1 && noChange.capacityRefusals == 0,
          "invalid calls are not capacity refusals or admissions");
    p.Close(0);
    Check(g.Closed(replaced, 0, [&](SOCKET) { ++cleanups; }), "actual successful close deletes its current generation");
    const auto final = Take(g, GetTickCount64(), "Generation");
    Check(final.occupancy == 1 && final.releasedSlots == 2 && AddedBetween(noChange, final) == 0,
          "successful close counts exactly one release");
}

static void GenerationCapacity() {
    Registry g; Pool p; p.Fill(257); Require(p.Distinct(), "257 simultaneously live handles must be distinct");
    std::vector<Registry::Token> tokens; unsigned cleanups = 0;
    const auto initial = Take(g, 900, "Generation");
    for (unsigned i = 0; i < 256; ++i) {
        const auto t = Access::CreatedAt(g, p.sockets[i], 1000 + i, cleanups);
        Require(t.generation != 0, "real created handle registration failed before capacity"); tokens.push_back(t);
        if (i + 1 == 12 || i + 1 == 32) {
            const auto sample = Take(g, 1000 + i, "Generation");
            Check(sample.occupancy == i + 1 && sample.peak == i + 1 && !(sample.flags & QqtTableCapacity::FirstFullSeen),
                  "12 or 32 distinct logical entries are measured without early full flag");
        }
    }
    auto full = Take(g, 1300, "Generation");
    Check(full.occupancy == 256 && full.peak == 256 && full.firstFullAt == 1255 &&
          (full.flags & QqtTableCapacity::FirstFullSeen) && !full.capacityRefusals && AddedBetween(initial, full) == 256,
          "256th actual admission records first full before spare refusal");
    Check(!Access::CreatedAt(g, p.sockets[256], 1400, cleanups).generation && cleanups == 257,
          "full Created still executes its original cleanup on the live spare");
    Check(!Access::EnterAt(g, p.sockets[256], 1401).generation, "full Enter rejects a distinct valid live spare");
    tokens[0] = Access::CreatedAt(g, p.sockets[0], 1402, cleanups);
    auto replaced = Take(g, 1500, "Generation");
    Check(tokens[0].generation && replaced.occupancy == 256 && replaced.releasedSlots == 1 &&
          replaced.capacityRefusals == 2 && replaced.firstFullAt == 1255 && AddedBetween(full, replaced) == 1,
          "full table known replacement counts release plus add without capacity refusal");
    for (unsigned i = 0; i < 5; ++i) {
        p.Close(i);
        Require(g.Closed(tokens[i], 0, [](SOCKET) {}), "actual close must free known table entry");
    }
    auto freed = Take(g, 1600, "Generation");
    Check(freed.occupancy == 251 && freed.releasedSlots == 6 && freed.capacityRefusals == 2,
          "five successful closes release five occupied entries");
    Check(Access::EnterAt(g, p.sockets[256], 1700).generation != 0, "released capacity admits the original live spare");
    auto refill = Take(g, 1800, "Generation");
    Check(refill.occupancy == 252 && refill.peak == 256 && refill.firstFullAt == 1255 &&
          AddedBetween(freed, refill) == 1, "refill keeps lifetime peak and first full event");
}

static void GenerationSerialAndFailedClose() {
    Registry g; Pool p; const SOCKET first = p.Add(), spare = p.Add(); unsigned cleanups = 0;
    const auto token = Access::CreatedAt(g, first, 10, cleanups); Require(token.generation != 0, "created current token");
    p.Close(0);
    const auto repeatResult = ::closesocket(first); const auto repeatError = WSAGetLastError();
    Require(repeatResult == SOCKET_ERROR && repeatError == WSAENOTSOCK, "real repeated close must be WSAENOTSOCK");
    Check(!g.Closed(token, repeatResult, [&](SOCKET) { ++cleanups; }) && cleanups == 1,
          "actual failed close does not release a logical slot");
    Check(g.Enter(first).generation == token.generation,
          "known raw-closed entry retains original semantics rather than inferred lifetime cleanup");
    Access::Exhaust(g);
    Check(!Access::EnterAt(g, spare, 11).generation, "test-seeded serial exhaustion refuses unknown Enter");
    Check(!Access::CreatedAt(g, spare, 12, cleanups).generation, "serial-exhausted Created with free slot stays inert on occupancy");
    auto still = Take(g, 13, "Generation");
    Check(still.occupancy == 1 && !still.releasedSlots && !still.capacityRefusals,
          "serial exhaustion and failed close are not table capacity refusals");
    Check(!Access::CreatedAt(g, first, 14, cleanups).generation,
          "test-seeded serial exhaustion preserves original known-slot clear behavior");
    const auto cleared = Take(g, 15, "Generation");
    Check(!cleared.occupancy && cleared.releasedSlots == 1 && !cleared.capacityRefusals,
          "serial exhaustion deleting a known slot counts exactly one release");
}

static void AdapterCapacityAndClears() {
    Adapter a; Pool p; p.Fill(65); Pool relays; const auto relay = Address(relays.Add()), other = Address(relays.Add());
    const auto empty = Take(a, 1, "QUR");
    Check(empty.capacity == FD_SETSIZE && FD_SETSIZE == 64 && !empty.occupancy && !empty.releasedSlots,
          "inactive zero-filled transport array is empty telemetry");
    a.ForgetSocket(0); // Inactive backing-array zeroes must not be counted as live entries.
    Check(a.SetSession(Material()), "ordinary synthetic session initializes Adapter");
    const auto initialized = Take(a, 2, "QUR");
    Check(!initialized.occupancy && !initialized.releasedSlots, "first session clear releases zero logical entries");
    QqtUDPRecovery::Packet firstProbe{};
    Check(Probe(a, p.sockets[0], relay, 100, 1, nullptr, &firstProbe), "independent ordinary first probe succeeds");
    std::array<unsigned char, 32> key{}; const auto material = Material(); std::memcpy(key.data(), material.key, key.size());
    Check(QqtUDPRecovery::Verify(firstProbe, key) && firstProbe[34] == 1 && firstProbe[42] == 1,
          "telemetry keeps signed QUR counter and transport contract");
    const auto bytes = Presence();
    Require(::sendto(p.sockets[0], reinterpret_cast<const char*>(bytes.data()), int(bytes.size()), 0,
            reinterpret_cast<const sockaddr*>(&relay), sizeof(relay)) == int(bytes.size()), "own native datagram sent");
    std::array<unsigned char, 64> received{}; sockaddr_in source{}; int sourceSize = sizeof(source);
    const int count = ::recvfrom(relays.sockets[0], reinterpret_cast<char*>(received.data()), int(received.size()), 0,
                                reinterpret_cast<sockaddr*>(&source), &sourceSize);
    Check(count == int(bytes.size()) && !std::memcmp(received.data(), bytes.data(), bytes.size()) &&
          source.sin_addr.s_addr == htonl(INADDR_LOOPBACK), "single real loopback datagram remains exact ordinary bytes");
    for (unsigned i = 1; i < 64; ++i) {
        Require(Probe(a, p.sockets[i], relay, 100 + i), "distinct ordinary Type1 registration before capacity");
        if (i + 1 == 12 || i + 1 == 32) {
            const auto sample = Take(a, 100 + i, "QUR");
            Check(sample.occupancy == i + 1 && !sample.capacityRefusals && !(sample.flags & QqtTableCapacity::FirstFullSeen),
                  "12 or 32 QUR entries are measured before fullness");
        }
    }
    const auto full = Take(a, 170, "QUR");
    Check(full.occupancy == 64 && full.peak == 64 && full.firstFullAt == 163 && !full.capacityRefusals &&
          AddedBetween(initialized, full) == 64, "64th QUR entry records first fullness rather than first rejection");
    bool retired = false;
    Check(!Probe(a, p.sockets[64], relay, 200, 1, &retired) && retired, "full QUR retains original Type1 refusal and veto");
    Check(!Probe(a, p.sockets[64], relay, 201, 2, &retired) && retired, "full QUR retains original Type2 refusal and veto");
    Check(!Probe(a, p.sockets[0], relay, 202, 1, &retired) && retired, "known retired role remains refused for role reason");
    Check(!Probe(a, p.sockets[63], relay, 203), "same selected socket retains normal probe throttling");
    const auto refused = Take(a, 210, "QUR");
    Check(refused.occupancy == 64 && refused.capacityRefusals == 2 && refused.releasedSlots == 0 && refused.firstFullAt == 163,
          "only actual capacity refusals count; known role and throttle do not");
    a.ForgetSocket(p.sockets[0]); a.ForgetSocket(p.sockets[0]); a.ForgetSocket(INVALID_SOCKET);
    const auto freed = Take(a, 220, "QUR");
    Check(freed.occupancy == 63 && freed.releasedSlots == 1, "Forget real logical entry once; duplicates and INVALID are inert");
    Check(Probe(a, p.sockets[64], relay, 230), "freed QUR slot admits original distinct live spare");
    const auto refilled = Take(a, 240, "QUR");
    Check(refilled.occupancy == 64 && refilled.firstFullAt == 163 && AddedBetween(freed, refilled) == 1,
          "QUR refill retains first event and recovers admission count");
    Check(Probe(a, p.sockets[64], other, 250), "ordinary changed relay retains original Type1 bootstrap behavior");
    const auto changed = Take(a, 260, "QUR");
    Check(changed.occupancy == 1 && changed.releasedSlots == 65 && changed.capacityRefusals == 2 &&
          AddedBetween(refilled, changed) == 1, "relay change counts all 64 removals and the new single admission");
    Check(a.SetSession(Material()), "same session still succeeds without clearing");
    auto invalid = Material(); invalid.key[0] ^= 3;
    Check(!a.SetSession(invalid), "same identity changed key retains original rejection");
    invalid = Material(); invalid.identity[0] ^= 3;
    Check(!a.SetSession(invalid), "changed identity same key retains original rejection");
    const auto same = Take(a, 270, "QUR");
    Check(same.occupancy == 1 && same.releasedSlots == 65, "idempotent and rejected session operations do not count releases");
    Check(a.SetSession(Material(2)), "new session replaces previous ordinary state");
    const auto reset = Take(a, 280, "QUR");
    Check(!reset.occupancy && reset.releasedSlots == 66 && reset.peak == 64 && reset.firstFullAt == 163 &&
          reset.capacityRefusals == 2 && AddedBetween(same, reset) == 0,
          "new session clear counts one removal and retains object lifetime totals");
}

static void AdapterRendezvous() {
    Adapter a; Pool p; const SOCKET s = p.Add(); Pool relay; const auto to = Address(relay.Add());
    Require(a.SetSession(Material()), "synthetic rendezvous session");
    std::array<unsigned char, 30> bytes{}; bytes[1] = 30; bytes[8] = 1; bytes[14] = 3; bytes[17] = 12;
    QqtUDPRecovery::Put(bytes.data() + 9, 1000001, 4);
    QqtUDPRecovery::Put(bytes.data() + 18, 2, 2); QqtUDPRecovery::Put(bytes.data() + 20, 1000002, 4); bytes[29] = 1;
    uint32_t sum = 0; for (unsigned i = 0; i < bytes.size(); i += 2) sum += bytes[i] | (uint32_t(bytes[i + 1]) << 8);
    sum = (sum & 65535) + (sum >> 16); sum = (sum & 65535) + (sum >> 16);
    const uint16_t checksum = static_cast<uint16_t>(~sum); bytes[2] = static_cast<unsigned char>(checksum); bytes[3] = checksum >> 8;
    QqtUDPRecovery::Packet out{};
    Check(!a.Probe(s, bytes.data(), int(bytes.size()), reinterpret_cast<const sockaddr*>(&to), sizeof(to), 10, out),
          "Type3 bootstrap preserves no-QUR-emission return");
    const auto one = Take(a, 11, "QUR");
    Check(one.occupancy == 1 && one.peak == 1 && !one.releasedSlots, "Type3 bootstrap logical history is counted");
    Check(!a.Probe(s, bytes.data(), int(bytes.size()), reinterpret_cast<const sockaddr*>(&to), sizeof(to), 12, out),
          "Type3 repeat preserves original return");
    const auto repeat = Take(a, 13, "QUR");
    Check(repeat.occupancy == 1 && AddedBetween(one, repeat) == 0, "same Type3 socket is not admitted twice");
}

struct HeldLock {
    HANDLE ready = CreateEventW(nullptr, TRUE, FALSE, nullptr), release = CreateEventW(nullptr, TRUE, FALSE, nullptr);
    std::atomic<bool> timeout{false}; std::thread worker;
    explicit HeldLock(SRWLOCK* lock) {
        if (!ready || !release) {
            if (ready) CloseHandle(ready);
            if (release) CloseHandle(release);
            throw std::runtime_error("own synchronization event creation");
        }
        worker = std::thread([&, lock] {
            AcquireSRWLockExclusive(lock); SetEvent(ready);
            if (WaitForSingleObject(release, 5000) != WAIT_OBJECT_0) timeout.store(true);
            ReleaseSRWLockExclusive(lock);
        });
        if (WaitForSingleObject(ready, 2000) != WAIT_OBJECT_0) {
            Finish(); CloseHandle(ready); CloseHandle(release);
            throw std::runtime_error("own lock holder started");
        }
    }
    void Finish() { SetEvent(release); if (worker.joinable()) worker.join(); }
    ~HeldLock() { Finish(); if (ready) CloseHandle(ready); if (release) CloseHandle(release); }
};
template<class Table> static void BusySample(Table& table) {
    Snapshot out{}; std::memset(&out, 0xA5, sizeof(out));
    HeldLock held(Access::Lock(table));
    const auto errors = Errors::Mark(); const auto start = GetTickCount64();
    const bool ok = table.TryCapacitySnapshot(9000, out);
    const auto elapsed = GetTickCount64() - start; const bool unchanged = errors.Unchanged();
    held.Finish();
    Check(!ok && Zero(out), "contended getter returns false and erases all previous payload and time");
    Check(elapsed < 1000 && !held.timeout.load(), "getter does not wait for other thread holding table lock");
    Check(unchanged, "contended getter preserves incoming Winsock and Win32 errors");
    const auto freeErrors = Errors::Mark(); Snapshot good{};
    const bool accepted = table.TryCapacitySnapshot(9001, good); const bool same = freeErrors.Unchanged();
    Check(accepted && same && (good.flags & QqtTableCapacity::Known) && good.sampledAt == 9001,
          "later uncontended sample recovers without disabling table and preserves errors");
}
static void NonblockingGetters() { Registry g; Adapter a; BusySample(g); BusySample(a); }

static void Case(const char* name, void (*test)()) {
    currentCase = name; std::printf("{\"kind\":\"case_start\",\"case\":\"%s\"}\n", name);
    try { test(); ++casesFinished; std::printf("{\"kind\":\"case_end\",\"case\":\"%s\"}\n", name); }
    catch (const std::exception& e) {
        ++fixtureErrors; std::printf("{\"kind\":\"fixture_error\",\"case\":\"%s\",\"message\":\"%s\"}\n", name, e.what());
    }
}
int main() {
    WSADATA wsa{}; if (WSAStartup(MAKEWORD(2, 2), &wsa) != 0) return 2;
    Case("pure_counter", PureCounter);
    Case("generation_valid_invalid", GenerationValidInvalid);
    Case("generation_capacity", GenerationCapacity);
    Case("generation_serial_failed_close", GenerationSerialAndFailedClose);
    Case("adapter_capacity_and_clears", AdapterCapacityAndClears);
    Case("adapter_rendezvous", AdapterRendezvous);
    Case("nonblocking_getters", NonblockingGetters);
    currentCase = "cleanup";
    Check(made == closed && !cleanupErrors, "every actually created fixture socket closed exactly once");
    const int cleanup = WSACleanup(); Check(cleanup == 0, "fixture Winsock cleanup succeeds");
    const int result = fixtureErrors || cleanupErrors ? 2 : failed ? 1 : 0;
    std::printf("{\"kind\":\"summary\",\"pointerBits\":%u,\"casesFinished\":%u,\"pass\":%u,\"fail\":%u,"
                "\"fixtureErrors\":%u,\"skip\":0,\"socketsCreated\":%u,\"socketsClosed\":%u,\"cleanupErrors\":%u,"
                "\"gameRounds\":0,\"exit\":%d}\n", unsigned(sizeof(void*) * 8), casesFinished, passed, failed,
                fixtureErrors, made, closed, cleanupErrors, result);
    return result;
}

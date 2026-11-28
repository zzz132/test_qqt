// Ordinary self-owned Winsock regression for late entry after a real close.
// No hook installation, game, native stage/provider, server or process VM.
// Identical business assertions to the frozen before/after incident fixture.
#include "socket_generation.h"
#include <array>
#include <cstdio>
#include <cstring>
#include <stdexcept>
#include <vector>

using Registry = QqtUDPRecovery::SocketGeneration;
using Token = Registry::Token;
static_assert(Registry::Capacity == 256, "exercise the actual production bound");

namespace {
constexpr unsigned Tracked = 256;
constexpr unsigned Total = Tracked + 1;
constexpr int SentinelError = 19999;

struct Totals {
    unsigned businessChecks = 0, businessFailures = 0, fixtureErrors = 0;
    unsigned cleanupFailures = 0, casesFinished = 0, casesAborted = 0;
    unsigned nativeCreates = 0, nativeCloseSuccesses = 0;
    unsigned invalidReceives = 0, invalidCloses = 0;
} totals;

struct Errors {
    int wsa;
    DWORD win32;
    static Errors Capture() { return {WSAGetLastError(), GetLastError()}; }
    bool operator==(const Errors& other) const {
        return wsa == other.wsa && win32 == other.win32;
    }
};
struct NativeResult { int result; Errors errors; };
struct FixtureError : std::runtime_error { using std::runtime_error::runtime_error; };

void Need(bool condition, const char* reason) {
    if (!condition) throw FixtureError(reason);
}
void Check(bool condition, const char* test, const char* assertion) {
    ++totals.businessChecks;
    if (!condition) ++totals.businessFailures;
    std::printf("{\"kind\":\"assertion\",\"case\":\"%s\",\"assertion\":\"%s\",\"status\":\"%s\"}\n",
        test, assertion, condition ? "PASS" : "BUSINESS_FAIL");
}
void NativeLog(const char* test, const char* operation, SOCKET socket,
               const NativeResult& native, unsigned marker, bool bytesUnchanged = true) {
    std::printf("{\"kind\":\"native\",\"case\":\"%s\",\"operation\":\"%s\","
        "\"socket\":%llu,\"result\":%d,\"wsa_error\":%d,\"win32_error\":%lu,"
        "\"input_marker\":%u,\"buffer_unchanged\":%s}\n",
        test, operation, static_cast<unsigned long long>(socket), native.result,
        native.errors.wsa, static_cast<unsigned long>(native.errors.win32), marker,
        bytesUnchanged ? "true" : "false");
}

class OwnedSocket {
  public:
    explicit OwnedSocket(SOCKET value) : value_(value) {}
    OwnedSocket(const OwnedSocket&) = delete;
    OwnedSocket& operator=(const OwnedSocket&) = delete;
    OwnedSocket(OwnedSocket&& other) noexcept : value_(other.value_) {
        other.value_ = INVALID_SOCKET;
    }
    OwnedSocket& operator=(OwnedSocket&&) = delete;
    ~OwnedSocket() {
        if (value_ == INVALID_SOCKET) return;
        const SOCKET socket = value_;
        const NativeResult native = Close();
        NativeLog("cleanup", "closesocket", socket, native, 0);
        if (native.result != 0) {
            ++totals.cleanupFailures;
            std::printf("{\"kind\":\"FIXTURE_ERROR\",\"reason\":\"owned socket cleanup failed\"}\n");
        }
    }
    SOCKET Get() const { return value_; }
    NativeResult Close() {
        Need(value_ != INVALID_SOCKET, "fixture tried to close a released owner");
        WSASetLastError(SentinelError);
        const int result = ::closesocket(value_);
        const Errors errors = Errors::Capture();
        if (result == 0) {
            value_ = INVALID_SOCKET;
            ++totals.nativeCloseSuccesses;
        }
        return {result, errors};
    }
  private:
    SOCKET value_ = INVALID_SOCKET;
};

OwnedSocket NewSocket(int type, const char* test, unsigned marker) {
    WSASetLastError(SentinelError);
    const SOCKET socket = ::socket(AF_INET, type, type == SOCK_DGRAM ? IPPROTO_UDP : IPPROTO_TCP);
    const Errors errors = Errors::Capture();
    std::printf("{\"kind\":\"create\",\"case\":\"%s\",\"socket\":%llu,"
        "\"socket_type\":%d,\"valid\":%s,\"wsa_error\":%d,\"win32_error\":%lu,\"input_marker\":%u}\n",
        test, static_cast<unsigned long long>(socket), type,
        socket != INVALID_SOCKET ? "true" : "false", errors.wsa,
        static_cast<unsigned long>(errors.win32), marker);
    Need(socket != INVALID_SOCKET, "real own socket creation failed");
    ++totals.nativeCreates;
    return OwnedSocket(socket);
}

struct Pool {
    std::vector<OwnedSocket> owners;
    std::array<SOCKET, Total> numbers{};
    explicit Pool(const char* test) {
        owners.reserve(Total);
        for (unsigned i = 0; i < Total; ++i) {
            owners.push_back(NewSocket(SOCK_DGRAM, test, i + 1));
            numbers[i] = owners.back().Get();
            for (unsigned j = 0; j < i; ++j)
                Need(numbers[j] != numbers[i], "simultaneously live sockets were not distinct");
        }
        std::printf("{\"kind\":\"input_pool\",\"case\":\"%s\",\"distinct_live_sockets\":257,"
            "\"tracked_creations\":256,\"unobserved_live_spare\":%llu}\n",
            test, static_cast<unsigned long long>(numbers[Tracked]));
    }
};

void RequireType(SOCKET socket, int expectedType, const char* test, unsigned marker) {
    int type = -777, size = sizeof(type);
    WSASetLastError(SentinelError);
    const int result = ::getsockopt(socket, SOL_SOCKET, SO_TYPE,
        reinterpret_cast<char*>(&type), &size);
    const NativeResult native{result, Errors::Capture()};
    NativeLog(test, "getsockopt_SO_TYPE", socket, native, marker);
    Need(result == 0 && size == static_cast<int>(sizeof(type)) && type == expectedType,
        "expected a real live socket of the requested type");
}

Token EnterChecked(Registry& table, SOCKET socket, const char* test) {
    WSASetLastError(SentinelError);
    const Errors before = Errors::Capture();
    const Token token = table.Enter(socket); // SAME public entry for old/new headers.
    const Errors after = Errors::Capture();
    Check(before == after, test, "Enter preserves WSA and Win32 errors");
    Check(token.socket == socket, test, "Enter preserves the original socket argument");
    return token;
}

Token RecordCreation(Registry& table, SOCKET socket, const char* test, unsigned& cleanups) {
    WSASetLastError(SentinelError);
    const Errors before = Errors::Capture();
    const Token token = table.Created(socket, [&](SOCKET value) {
        Need(value == socket, "Created cleanup received the wrong input handle");
        ++cleanups;
    });
    const Errors after = Errors::Capture();
    Check(before == after, test, "Created preserves actual caller errors");
    // Failure here is NOT the intended red: the fixture must really start with
    // 256 successfully recorded creations before exercising late entries.
    Need(token.socket == socket && token.generation && table.Current(token),
        "initial observed creation could not be recorded");
    return token;
}

void CloseRecorded(Registry& table, OwnedSocket& owner, Token token,
                   const char* test, unsigned marker, unsigned& cleanups) {
    const SOCKET input = owner.Get();
    Need(token.socket == input, "close token does not match the owned socket");
    const NativeResult native = owner.Close();
    if (native.result != 0) NativeLog(test, "unexpected_close_failure", input, native, marker);
    Need(native.result == 0, "real native close did not succeed");
    const unsigned beforeCleanup = cleanups;
    const bool recorded = table.Closed(token, native.result, [&](SOCKET value) {
        Need(value == input, "Closed cleanup received the wrong input handle");
        ++cleanups;
    });
    const Errors after = Errors::Capture();
    NativeLog(test, "successful_close", input, native, marker);
    Check(native.errors == after, test, "Closed preserves original successful close errors");
    Need(recorded && cleanups == beforeCleanup + 1 && !table.Current(token),
        "successful same-generation close did not release its registered slot");
}

NativeResult ReceiveClosed(SOCKET socket, const char* test, unsigned marker) {
    std::array<unsigned char, 96> buffer{};
    for (size_t i = 0; i < buffer.size(); ++i)
        buffer[i] = static_cast<unsigned char>((marker + 29u * static_cast<unsigned>(i)) & 255u);
    std::memcpy(buffer.data(), &marker, sizeof(marker));
    const auto original = buffer;
    sockaddr_storage from{};
    int fromLength = sizeof(from);
    WSASetLastError(SentinelError);
    const int result = ::recvfrom(socket, reinterpret_cast<char*>(buffer.data()),
        static_cast<int>(buffer.size()), 0, reinterpret_cast<sockaddr*>(&from), &fromLength);
    const NativeResult native{result, Errors::Capture()};
    const bool unchanged = buffer == original;
    NativeLog(test, "recvfrom_after_real_close", socket, native, marker, unchanged);
    Need(result == SOCKET_ERROR && native.errors.wsa == WSAENOTSOCK && unchanged,
        "late recv was not an unchanged-buffer WSAENOTSOCK on the real closed socket");
    // Error-output sockaddr/fromLength are not assigned a success contract.
    ++totals.invalidReceives;
    return native;
}

NativeResult CloseAgain(SOCKET socket, const char* test, unsigned marker) {
    WSASetLastError(SentinelError);
    const int result = ::closesocket(socket);
    const NativeResult native{result, Errors::Capture()};
    if (result != SOCKET_ERROR || native.errors.wsa != WSAENOTSOCK)
        NativeLog(test, "unexpected_repeat_close_result", socket, native, marker);
    Need(result == SOCKET_ERROR && native.errors.wsa == WSAENOTSOCK,
        "repeat close was not WSAENOTSOCK on the real closed socket");
    ++totals.invalidCloses;
    return native;
}

enum class Late { None, Receive, Close };

void Churn(Late late, const char* test) {
    Registry table;
    Pool pool(test);
    std::array<Token, Tracked> live{}, ghosts{};
    unsigned cleanups = 0;
    for (unsigned i = 0; i < Tracked; ++i)
        live[i] = RecordCreation(table, pool.numbers[i], test, cleanups);
    Need(cleanups == Tracked, "not all real initial creations reached cleanup");
    RequireType(pool.numbers[Tracked], SOCK_DGRAM, test, 0xA000u);

    for (unsigned i = 0; i < Tracked; ++i) {
        CloseRecorded(table, pool.owners[i], live[i], test, i + 1, cleanups);
        if (late != Late::None) {
            ghosts[i] = EnterChecked(table, pool.numbers[i], test);
            if (late == Late::Receive) {
                ReceiveClosed(pool.numbers[i], test, 0xB1000000u + i);
            } else {
                const NativeResult native = CloseAgain(pool.numbers[i], test, 0xB2000000u + i);
                // The original close wrapper does this only AFTER the native
                // return. A failed close must not invoke cleanup for any token.
                const unsigned beforeCleanup = cleanups;
                const bool recorded = table.Closed(ghosts[i], native.result, [&](SOCKET) { ++cleanups; });
                const Errors after = Errors::Capture();
                NativeLog(test, "closesocket_after_real_close", pool.numbers[i], native, 0xB2000000u + i);
                Check(!recorded && cleanups == beforeCleanup && native.errors == after,
                    test, "failed close leaves existing generation and errors unchanged");
            }
        }
        const unsigned completed = i + 1;
        if (completed == 12 || completed == 32 || completed == Tracked) {
            unsigned ghostCount = 0, stillLive = 0;
            for (unsigned j = 0; j <= i; ++j)
                if (ghosts[j].generation && table.Current(ghosts[j])) ++ghostCount;
            for (unsigned j = i + 1; j < Tracked; ++j)
                if (table.Current(live[j])) ++stillLive;
            std::printf("{\"kind\":\"checkpoint\",\"case\":\"%s\",\"closed_inputs\":%u,"
                "\"ghost_tokens\":%u,\"expected_ghost_tokens\":0,\"remaining_tracked_live\":%u,"
                "\"unobserved_live_spares\":1}\n", test, completed, ghostCount, stillLive);
            Need(stillLive == Tracked - completed, "fixture disturbed an unrelated live token");
            Check(ghostCount == 0, test, "closed invalid late inputs must not retain new generations");
            RequireType(pool.numbers[Tracked], SOCK_DGRAM, test, completed);
        }
    }
    Need(cleanups == 2 * Tracked, "observed create/close cleanup accounting mismatch");
    const Token spare = EnterChecked(table, pool.numbers[Tracked], test);
    const bool accepted = spare.generation && table.Current(spare);
    std::printf("{\"kind\":\"spare\",\"case\":\"%s\",\"socket\":%llu,"
        "\"generation\":%llu,\"accepted\":%s,\"required\":true}\n", test,
        static_cast<unsigned long long>(pool.numbers[Tracked]),
        static_cast<unsigned long long>(spare.generation), accepted ? "true" : "false");
    Check(accepted, test, "legitimate unobserved live spare must enter after prior sockets closed");
    // Execute the same native cleanup and assertions even when the old registry
    // rejects the spare. An expected red must not skip a candidate-only branch.
    const NativeResult native = pool.owners[Tracked].Close();
    if (native.result != 0)
        NativeLog(test, "unexpected_spare_close_failure", pool.numbers[Tracked], native, Total);
    Need(native.result == 0, "real live spare did not close normally");
    const unsigned beforeCleanup = cleanups;
    const bool recorded = table.Closed(spare, native.result, [&](SOCKET value) {
        Need(value == pool.numbers[Tracked], "spare cleanup received the wrong socket");
        ++cleanups;
    });
    const Errors after = Errors::Capture();
    NativeLog(test, "successful_spare_close", pool.numbers[Tracked], native, Total);
    Check(native.errors == after, test, "spare cleanup preserves original native close errors");
    Check(recorded == accepted && cleanups == beforeCleanup + (accepted ? 1u : 0u),
        test, "spare cleanup follows admission without changing native success");
}

void UnobservedLiveTypes() {
    const char* test = "valid_unobserved_udp_tcp";
    Registry table;
    unsigned cleanups = 0;
    for (const int type : {SOCK_DGRAM, SOCK_STREAM}) {
        auto owned = NewSocket(type, test, static_cast<unsigned>(type));
        const SOCKET socket = owned.Get();
        RequireType(socket, type, test, static_cast<unsigned>(type));
        const Token token = EnterChecked(table, socket, test);
        const bool accepted = token.generation && table.Current(token);
        Check(accepted, test, "unknown live UDP and TCP retain the fallback entry path");
        if (accepted) {
            const Token again = EnterChecked(table, socket, test);
            Check(again.generation == token.generation && table.Current(token),
                test, "repeated entry keeps one live generation");
            CloseRecorded(table, owned, token, test, static_cast<unsigned>(type), cleanups);
        }
    }
}

void CreatedThenEnter() {
    const char* test = "observed_creation_keeps_generation";
    Registry table;
    unsigned cleanups = 0;
    auto owned = NewSocket(SOCK_DGRAM, test, 1);
    const Token created = RecordCreation(table, owned.Get(), test, cleanups);
    const Token entered = EnterChecked(table, owned.Get(), test);
    Check(entered.socket == created.socket && entered.generation == created.generation && table.Current(created),
        test, "Enter does not upgrade an observed creation");
    CloseRecorded(table, owned, created, test, 2, cleanups);
}

void RepeatedInvalidDeduplicates() {
    const char* test = "same_invalid_number_deduplicates";
    Registry table;
    unsigned cleanups = 0;
    auto owned = NewSocket(SOCK_DGRAM, test, 1);
    const SOCKET socket = owned.Get();
    const Token token = RecordCreation(table, socket, test, cleanups);
    CloseRecorded(table, owned, token, test, 2, cleanups);
    std::array<Token, 4> repeated{};
    for (unsigned i = 0; i < repeated.size(); ++i) {
        repeated[i] = EnterChecked(table, socket, test);
        ReceiveClosed(socket, test, 0xC1000000u + i);
    }
    unsigned unique = 0;
    for (size_t i = 0; i < repeated.size(); ++i) {
        if (!repeated[i].generation) continue;
        bool seen = false;
        for (size_t j = 0; j < i; ++j)
            seen = seen || repeated[j].generation == repeated[i].generation;
        if (!seen) ++unique;
    }
    Check(unique <= 1, test, "same invalid number cannot consume a new slot on every call");
    Check(unique == 0, test, "unknown invalid number must not acquire a generation");
    std::printf("{\"kind\":\"dedup\",\"invalid_calls\":4,\"distinct_generation_tokens\":%u}\n", unique);
}

void KnownRawCloseIsNotInferred() {
    const char* test = "known_raw_close_is_not_inferred";
    Registry table;
    unsigned cleanups = 0;
    auto owned = NewSocket(SOCK_DGRAM, test, 1);
    const SOCKET socket = owned.Get();
    const Token known = RecordCreation(table, socket, test, cleanups);
    const NativeResult native = owned.Close();
    NativeLog(test, "raw_close_without_registry_notification", socket, native, 2);
    Need(native.result == 0, "own unobserved raw close failed");
    // Deliberately do NOT report Closed. A failed later syscall is not positive
    // evidence authorizing the registry to retire or upgrade this known token.
    ReceiveClosed(socket, test, 0xC2000000u);
    const Token again = EnterChecked(table, socket, test);
    Check(again.socket == socket && again.generation == known.generation && table.Current(known),
        test, "SO_TYPE failure must not erase or replace an already known generation");
    Check(cleanups == 1, test, "unknown raw close does not manufacture a cleanup notification");
}

template<class F> void Run(const char* name, F function) {
    std::printf("{\"kind\":\"case_start\",\"case\":\"%s\"}\n", name);
    try {
        function();
        ++totals.casesFinished;
        std::printf("{\"kind\":\"case_end\",\"case\":\"%s\",\"status\":\"ASSERTIONS_RECORDED\"}\n", name);
    } catch (const std::exception& error) {
        ++totals.fixtureErrors; ++totals.casesAborted;
        std::printf("{\"kind\":\"FIXTURE_ERROR\",\"case\":\"%s\",\"reason\":\"%s\"}\n", name, error.what());
    } catch (...) {
        ++totals.fixtureErrors; ++totals.casesAborted;
        std::printf("{\"kind\":\"FIXTURE_ERROR\",\"case\":\"%s\",\"reason\":\"unknown exception\"}\n", name);
    }
}

class WinsockSession {
  public:
    bool Open() {
        WSADATA data{};
        const int result = WSAStartup(MAKEWORD(2, 2), &data);
        const Errors errors = Errors::Capture();
        std::printf("{\"kind\":\"winsock_startup\",\"result\":%d,\"wsa_error\":%d,\"win32_error\":%lu}\n",
            result, errors.wsa, static_cast<unsigned long>(errors.win32));
        active_ = result == 0;
        return active_;
    }
    void Close() {
        if (!active_) return;
        active_ = false;
        const int result = WSACleanup();
        const Errors errors = Errors::Capture();
        std::printf("{\"kind\":\"winsock_cleanup\",\"result\":%d,\"wsa_error\":%d,\"win32_error\":%lu}\n",
            result, errors.wsa, static_cast<unsigned long>(errors.win32));
        if (result != 0) ++totals.cleanupFailures;
    }
    ~WinsockSession() { Close(); }
  private:
    bool active_ = false;
};
} // namespace

int main() {
    WinsockSession winsock;
    if (!winsock.Open()) {
        std::puts("{\"kind\":\"FIXTURE_ERROR\",\"reason\":\"WSAStartup failed\",\"exit\":2}");
        return 2;
    }
    Run("late_recv", [] { Churn(Late::Receive, "late_recv"); });
    Run("late_close", [] { Churn(Late::Close, "late_close"); });
    Run("no_late_reclamation", [] { Churn(Late::None, "no_late_reclamation"); });
    Run("valid_unobserved_udp_tcp", UnobservedLiveTypes);
    Run("observed_creation_keeps_generation", CreatedThenEnter);
    Run("same_invalid_number_deduplicates", RepeatedInvalidDeduplicates);
    Run("known_raw_close_is_not_inferred", KnownRawCloseIsNotInferred);
    Check(totals.nativeCreates == totals.nativeCloseSuccesses,
        "cleanup", "every successfully created own socket was actually closed");
    winsock.Close();
    const int exitCode = totals.fixtureErrors || totals.cleanupFailures ? 2 :
        (totals.businessFailures ? 1 : 0);
    std::printf("{\"kind\":\"summary\",\"cases_finished\":%u,\"cases_aborted\":%u,"
        "\"business_checks\":%u,\"business_failures\":%u,\"fixture_errors\":%u,\"cleanup_failures\":%u,"
        "\"native_creates\":%u,\"native_close_successes\":%u,\"invalid_receives\":%u,\"invalid_closes\":%u,"
        "\"game_rounds_executed\":0,\"exit\":%d}\n",
        totals.casesFinished, totals.casesAborted, totals.businessChecks, totals.businessFailures,
        totals.fixtureErrors, totals.cleanupFailures, totals.nativeCreates, totals.nativeCloseSuccesses,
        totals.invalidReceives, totals.invalidCloses, exitCode);
    return exitCode;
}

// Root-only x86 Win32 fixture. This worker has NOT compiled or run it.
// All memory below is allocated by this executable as NON-EXECUTABLE data.
// No original game image, hook installation, other process, or injected code.
//
// The only test substitution is the include-scoped VirtualFree forwarding
// observer. It calls the actual ::VirtualFree exactly once and records that
// SAME invocation's arguments, BOOL and LastError. It fabricates no result and
// restores the captured native LastError before returning to the unchanged
// facade. Other allocation/protection/query/read APIs are actual Win32 APIs.
// Each negative mode must run in a fresh process; the real singleton is never
// reset, reconstructed, unpoisoned, or replaced.
#if !defined(_WIN32)
#error This fixture requires actual x86 Win32 and must be executed by Root.
#endif
#if !defined(_M_IX86) && !defined(__i386__)
#error This fixture requires the pinned x86 target, not merely 32-bit pointers.
#endif
#ifndef WIN32_LEAN_AND_MEAN
#define WIN32_LEAN_AND_MEAN
#endif
#ifndef NOMINMAX
#define NOMINMAX
#endif
#include <windows.h>
#include <array>
#include <atomic>
#include <cstdint>
#include <cstdio>
#include <cstring>

static_assert(sizeof(void*) == 4, "Run the pinned x86 builder; x64 is not this fixture.");

namespace Fixture {
struct FreeTrace {
    unsigned calls = 0;
    void* address = nullptr;
    SIZE_T size = 0;
    DWORD type = 0, entryError = 0, nativeError = 0;
    BOOL nativeResult = FALSE;
    bool releaseWitnessRevokedBeforeNative = false;
};
thread_local FreeTrace freeTrace;
thread_local std::atomic<bool>* releaseWitness = nullptr;
}

static BOOL WINAPI QqtFacadeFixtureNativeVirtualFree(LPVOID address, SIZE_T size, DWORD type) {
    const DWORD entryError = ::GetLastError();
    auto& trace = Fixture::freeTrace;
    ++trace.calls;
    trace.address = address; trace.size = size; trace.type = type;
    trace.entryError = entryError;
    trace.releaseWitnessRevokedBeforeNative = Fixture::releaseWitness &&
        !Fixture::releaseWitness->load(std::memory_order_acquire);
    ::SetLastError(entryError);
    const BOOL result = ::VirtualFree(address, size, type);
    const DWORD nativeError = ::GetLastError();
    trace.nativeResult = result; trace.nativeError = nativeError;
    ::SetLastError(nativeError);
    return result;
}

#define VirtualFree QqtFacadeFixtureNativeVirtualFree
#include "memory_patch_observer_win32_v2.h"
#undef VirtualFree

namespace Fixture {
namespace Facade = QqtMemoryPatchObservationV2;
namespace Core = QqtMemoryPatchObserverV2;
constexpr SIZE_T pageBytes = 4096;
// A fixture-local writer label, not a claim that a signed catalog allows it.
constexpr uint32_t writer = 0x70000001u;
constexpr DWORD allocationError = 0x03530011u, beginError = 0x03530012u,
    completeError = 0x03530013u, destroyError = 0x03530014u,
    watchError = 0x03530015u, unwatchError = 0x03530016u,
    snapshotError = 0x03530017u, freeError = 0x03530018u;
constexpr std::array<unsigned char, 8> intended{{0x13,0x27,0x3b,0x4f,0x53,0x67,0x7b,0x8f}};
constexpr std::array<unsigned char, 8> different{{0x13,0x27,0x3b,0x4f,0x53,0x67,0x7b,0x90}};
unsigned checks = 0, failures = 0;

bool Check(bool ok, const char* name) {
    ++checks;
    if (!ok) { ++failures; std::printf("FAIL %s\n", name); }
    return ok;
}

struct Journal {
    Core::Snapshot snapshot{};
    std::array<Core::Entry, 8> entries{};
};

Journal ReadJournal() {
    Journal journal;
    ::SetLastError(snapshotError);
    const int result = Facade::ReadSnapshot(&journal.snapshot, journal.entries.data(),
        static_cast<uint32_t>(journal.entries.size()));
    const DWORD observedError = ::GetLastError();
    Check(result == 1, "ReadSnapshot succeeds with bounded fixture storage");
    Check(observedError == snapshotError, "ReadSnapshot preserves this thread's LastError");
    return journal;
}

// Match the real callback contract: a single atomic store, with no other API,
// lock, allocation, output, callback into the observer, or counter increment.
void Revoke(void* context) noexcept {
    static_cast<std::atomic<bool>*>(context)->store(false, std::memory_order_release);
}

class Subscription {
    uint64_t handle_ = 0;
public:
    Subscription(const Core::Snapshot& snapshot, std::atomic<bool>& witness) {
        ::SetLastError(watchError);
        const int result = Facade::Watch(snapshot.ownerCookie, snapshot.epoch,
            &Revoke, &witness, &handle_);
        const DWORD observedError = ::GetLastError();
        Check(result == 1 && handle_ != 0, "Watch accepts the exact current cookie and epoch");
        Check(observedError == watchError, "Watch preserves this thread's LastError");
    }
    Subscription(const Subscription&) = delete;
    Subscription& operator=(const Subscription&) = delete;
    ~Subscription() { if (handle_) Facade::Unwatch(handle_); }
    void Stop() {
        ::SetLastError(unwatchError);
        Facade::Unwatch(handle_);
        const DWORD observedError = ::GetLastError();
        handle_ = 0;
        Check(observedError == unwatchError, "Unwatch preserves this thread's LastError");
    }
};

class Page {
    unsigned char* address_ = nullptr;
    bool registered_ = false;
public:
    explicit Page(bool registerOwnership = true) {
        address_ = static_cast<unsigned char*>(::VirtualAlloc(nullptr, pageBytes,
            MEM_COMMIT | MEM_RESERVE, PAGE_READWRITE));
        if (!Check(address_ != nullptr, "allocate one owned non-executable data page")) return;
        if (registerOwnership) {
            ::SetLastError(allocationError);
            Facade::ObserveAllocation(address_, pageBytes);
            const DWORD observedError = ::GetLastError();
            registered_ = true;
            Check(observedError == allocationError, "ObserveAllocation preserves LastError");
        }
        MEMORY_BASIC_INFORMATION information{};
        const SIZE_T queried = ::VirtualQuery(address_, &information, sizeof(information));
        Check(queried == sizeof(information) && information.State == MEM_COMMIT &&
            information.Type == MEM_PRIVATE && information.AllocationBase == address_ &&
            !Facade::ExecutableProtection(information.Protect), "fixture page is owned MEM_PRIVATE non-executable data");
    }
    Page(const Page&) = delete;
    Page& operator=(const Page&) = delete;
    ~Page() {
        if (address_) {
            // Cleanup is also restricted to this fixture's allocation.
            if (registered_) Facade::ObservedVirtualFree(address_, 0, MEM_RELEASE);
            else ::VirtualFree(address_, 0, MEM_RELEASE);
        }
    }
    unsigned char* Get() const { return address_; }
    void NativeReleaseSucceeded() { address_ = nullptr; }
    bool ReadOnly() {
        DWORD old = 0;
        return Check(::VirtualProtect(address_, pageBytes, PAGE_READONLY, &old) != FALSE,
            "prepare owned page as readable, non-executable, non-writable data");
    }
};

bool NativeStore(Page& page, size_t offset, const unsigned char* bytes, bool failRestore = false) {
    DWORD previous = 0;
    const BOOL writable = ::VirtualProtect(page.Get(), pageBytes, PAGE_READWRITE, &previous);
    if (!Check(writable != FALSE, "original fixture VirtualProtect permits data write")) return false;
    std::memcpy(page.Get() + offset, bytes, intended.size());
    DWORD unused = 0;
    const BOOL restored = ::VirtualProtect(page.Get(), failRestore ? 0 : pageBytes, previous, &unused);
    if (failRestore) {
        Check(restored == FALSE, "zero-size actual VirtualProtect fails the restoration negative control");
    } else {
        Check(restored != FALSE, "original fixture VirtualProtect restores prior data protection");
    }
    return restored != FALSE;
}

void CheckFresh() {
    const auto journal = ReadJournal();
    Check(journal.snapshot.fault == Core::None && journal.snapshot.active == 0 &&
        journal.snapshot.entryCount == 0 && journal.snapshot.started == 0,
        "mode starts in a fresh process with no observer reset");
}

void RunSuccess() {
    CheckFresh();
    Page page;
    if (!page.Get() || !page.ReadOnly()) return;
    auto before = ReadJournal();
    Check(before.snapshot.fault == Core::None && before.snapshot.active == 0,
        "registered private allocation is initially idle without a fault");
    std::atomic<bool> witness{true};
    Subscription watched(before.snapshot, witness);
    {
        ::SetLastError(beginError);
        Facade::WriteGuard guard(writer, page.Get() + 64, intended.data(), intended.size());
        const DWORD observedError = ::GetLastError();
        Check(observedError == beginError, "WriteGuard constructor/Begin preserves LastError");
        Check(!witness.load(std::memory_order_acquire), "Begin synchronously revokes the witness before the original store");
        const std::array<unsigned char, 8> zeros{};
        Check(std::memcmp(page.Get() + 64, zeros.data(), zeros.size()) == 0,
            "original data remains unchanged when Begin has already revoked the witness");
        const auto writing = ReadJournal();
        Check(writing.snapshot.active == 1 && writing.snapshot.entryCount == 1 &&
            writing.entries[0].state == Core::Uncertain, "in-flight guard is active and not Applied");
        const bool restored = NativeStore(page, 64, intended.data());
        ::SetLastError(completeError);
        guard.Complete(restored);
        Check(::GetLastError() == completeError, "Complete preserves LastError after actual postcondition reads");
        const auto applied = ReadJournal();
        Check(applied.snapshot.fault == Core::None && applied.snapshot.active == 0 &&
            applied.snapshot.started == 1 && applied.snapshot.finished == 1 &&
            applied.snapshot.entryCount == 1 && applied.entries[0].state == Core::Applied,
            "actual store and restored protection produce one Applied journal entry");
        const auto& entry = applied.entries[0];
        Check(entry.writer == writer && entry.target.address == reinterpret_cast<uintptr_t>(page.Get() + 64) &&
            entry.target.width == intended.size() && entry.desiredSize == intended.size() &&
            std::memcmp(entry.desired.data(), intended.data(), intended.size()) == 0,
            "Applied entry retains the exact fixture writer, range and intended bytes");
        Check((entry.target.flags & (Core::Measured | Core::OwnedPrivate | Core::NonExecutable)) ==
            (Core::Measured | Core::OwnedPrivate | Core::NonExecutable) &&
            !(entry.target.flags & Core::Image) && entry.target.allocationGeneration != 0,
            "owned private data is not classified as an image or executable code");
        Check(!witness.load(std::memory_order_acquire), "successful Finish never revives an old witness");
        ::SetLastError(destroyError);
    }
    Check(::GetLastError() == destroyError, "completed guard destructor preserves LastError");
    watched.Stop();

    // A separate, still-true signal checks an unsubscribed callback. The old
    // revoked witness above is never reset to true or reused as a new token.
    auto idle = ReadJournal();
    std::atomic<bool> detachedWitness{true};
    Subscription detached(idle.snapshot, detachedWitness);
    detached.Stop();
    {
        Facade::WriteGuard guard;
        ::SetLastError(beginError);
        guard.Begin(writer, page.Get() + 128, intended.data(), intended.size());
        Check(::GetLastError() == beginError, "explicit Begin preserves LastError");
        Check(detachedWitness.load(std::memory_order_acquire), "Unwatch suppresses callback on a later Begin");
        const bool restored = NativeStore(page, 128, intended.data());
        guard.Complete(restored);
        Check(detachedWitness.load(std::memory_order_acquire), "Unwatch suppresses callback on a later Finish");
    }

    const auto readyToRelease = ReadJournal();
    Check(readyToRelease.snapshot.fault == Core::None && readyToRelease.snapshot.entryCount == 2,
        "two completed data writes remain idle and unpoisoned before free");
    std::atomic<bool> freeWitness{true};
    Subscription releasing(readyToRelease.snapshot, freeWitness);
    auto* releasedAddress = page.Get();
    const unsigned callsBefore = freeTrace.calls;
    releaseWitness = &freeWitness;
    ::SetLastError(freeError);
    const BOOL result = Facade::ObservedVirtualFree(releasedAddress, 0, MEM_RELEASE);
    const DWORD returnedError = ::GetLastError();
    const FreeTrace trace = freeTrace;
    releaseWitness = nullptr;
    if (trace.calls == callsBefore + 1 && trace.nativeResult != FALSE) page.NativeReleaseSucceeded();
    MEMORY_BASIC_INFORMATION released{};
    const SIZE_T queried = ::VirtualQuery(releasedAddress, &released, sizeof(released));
    Check(trace.calls == callsBefore + 1, "ObservedVirtualFree calls actual native VirtualFree exactly once");
    Check(trace.address == releasedAddress && trace.size == 0 && trace.type == MEM_RELEASE,
        "forwarding observer sees the exact original free arguments");
    Check(trace.entryError == freeError, "release bookkeeping preserves LastError on entry to the same native free");
    Check(result == trace.nativeResult && result != FALSE, "ObservedVirtualFree returns the same native success BOOL");
    Check(returnedError == trace.nativeError, "ObservedVirtualFree returns the same invocation's native LastError");
    Check(trace.releaseWitnessRevokedBeforeNative && !freeWitness.load(std::memory_order_acquire),
        "release witness is revoked before actual native VirtualFree starts");
    Check(queried == sizeof(released) && released.State == MEM_FREE,
        "the fixture's allocation was actually released by native Win32");
    const auto retired = ReadJournal();
    Check(retired.snapshot.fault == Core::None && retired.snapshot.active == 0 && retired.snapshot.entryCount == 2 &&
        retired.entries[0].state == Core::Retired && retired.entries[1].state == Core::Retired,
        "successful release retires the allocation's entries without leaving activity or a fault");
    Check(detachedWitness.load(std::memory_order_acquire), "detached callback stays absent during release as well");
    releasing.Stop();
}

void RunUnregistered() {
    CheckFresh();
    Page page(false);
    if (!page.Get()) return;
    {
        ::SetLastError(beginError);
        Facade::WriteGuard guard(writer, page.Get() + 64, intended.data(), intended.size());
        Check(::GetLastError() == beginError, "unregistered-target Begin preserves LastError");
        ::SetLastError(destroyError);
    }
    Check(::GetLastError() == destroyError, "unregistered-target destructor preserves LastError");
    const auto denied = ReadJournal();
    Check(denied.snapshot.fault != Core::None && denied.snapshot.entryCount == 0 && denied.snapshot.active == 0,
        "MEM_PRIVATE alone does not become an owned or Applied target");
}

void RunIncomplete() {
    CheckFresh();
    Page page;
    if (!page.Get()) return;
    {
        Facade::WriteGuard guard(writer, page.Get() + 64, intended.data(), intended.size());
        ::SetLastError(destroyError);
    }
    Check(::GetLastError() == destroyError, "abandoned guard destructor preserves LastError");
    const auto denied = ReadJournal();
    Check(denied.snapshot.fault != Core::None && denied.snapshot.active == 0 &&
        denied.snapshot.entryCount == 1 && denied.entries[0].state != Core::Applied,
        "destruction without Complete remains a sticky failure");
}

void RunPostconditionFailure(bool failRestore) {
    CheckFresh();
    Page page;
    if (!page.Get() || !page.ReadOnly()) return;
    {
        Facade::WriteGuard guard(writer, page.Get() + 64, intended.data(), intended.size());
        const bool restored = NativeStore(page, 64, failRestore ? intended.data() : different.data(), failRestore);
        ::SetLastError(completeError);
        guard.Complete(restored);
        Check(::GetLastError() == completeError, "failed Complete preserves LastError");
    }
    const auto denied = ReadJournal();
    Check(denied.snapshot.fault != Core::None && denied.snapshot.active == 0 &&
        denied.snapshot.entryCount == 1 && denied.entries[0].state != Core::Applied,
        failRestore ? "actual failed restoration cannot produce Applied" : "actual mismatched postcondition cannot produce Applied");
}

void RunFreeFailure() {
    CheckFresh();
    Page page;
    if (!page.Get()) return;
    const unsigned callsBefore = freeTrace.calls;
    ::SetLastError(freeError);
    const BOOL result = Facade::ObservedVirtualFree(page.Get(), 1, MEM_RELEASE);
    const DWORD returnedError = ::GetLastError();
    const FreeTrace trace = freeTrace;
    if (trace.calls == callsBefore + 1 && trace.nativeResult != FALSE) page.NativeReleaseSucceeded();
    Check(trace.calls == callsBefore + 1 && trace.size == 1 && trace.type == MEM_RELEASE,
        "invalid-size free is still passed once with the original invalid arguments");
    Check(result == trace.nativeResult && result == FALSE,
        "ObservedVirtualFree preserves actual native failure BOOL");
    Check(trace.entryError == freeError && returnedError == trace.nativeError,
        "failed free preserves both native-entry and native-return LastError");
    if (page.Get()) {
        MEMORY_BASIC_INFORMATION information{};
        Check(::VirtualQuery(page.Get(), &information, sizeof(information)) == sizeof(information) &&
            information.State == MEM_COMMIT && !Facade::ExecutableProtection(information.Protect),
            "actual failed free leaves the fixture's non-executable allocation committed");
    }
    const auto denied = ReadJournal();
    Check(denied.snapshot.fault != Core::None, "invalid release remains a sticky observation failure");
}
}

int main(int argc, char** argv) {
    const char* mode = argc == 1 ? "success" : argv[1];
    if (argc > 2) { std::fprintf(stderr, "one mode per fresh process\n"); return 2; }
    if (!std::strcmp(mode, "success")) Fixture::RunSuccess();
    else if (!std::strcmp(mode, "unregistered")) Fixture::RunUnregistered();
    else if (!std::strcmp(mode, "incomplete")) Fixture::RunIncomplete();
    else if (!std::strcmp(mode, "wrong-bytes")) Fixture::RunPostconditionFailure(false);
    else if (!std::strcmp(mode, "restore-failed")) Fixture::RunPostconditionFailure(true);
    else if (!std::strcmp(mode, "free-failed")) Fixture::RunFreeFailure();
    else { std::fprintf(stderr, "unknown mode; use success/unregistered/incomplete/wrong-bytes/restore-failed/free-failed\n"); return 2; }
    std::printf("{\"mode\":\"%s\",\"checks\":%u,\"failures\":%u,\"test_only_free_forwarding_observer\":true,"
        "\"actual_win32_alloc_protect_read_query\":true,\"own_non_executable_data_only\":true,"
        "\"singleton_reset\":false,\"game_or_other_process_executed\":false}\n", mode, Fixture::checks, Fixture::failures);
    return Fixture::failures ? 23 : 0;
}

#pragma once
// Standalone candidate: transports caller-owned POD bytes only. No socket hooks,
// game objects, module loading, process memory reads, or polling thread.
// Reader.Open may query file identity metadata for image aliases; no file contents.
#include <windows.h>
#include "process_image_identity.h"
#include <sddl.h>
#include <array>
#include <cstddef>
#include <cstdint>
#include <cstring>
#include <cwchar>
#include <new>
#include <string>
#include <type_traits>
#include <vector>
#ifdef _MSC_VER
#pragma comment(lib, "Advapi32.lib")
#endif

namespace qqt_snapshot_channel {
constexpr uint32_t kMagic = 0x31534f51; // QOS1
constexpr uint32_t kVersion = 1;
constexpr uint32_t kCapacity = 4096;
constexpr DWORD kMaximumReadWaitMs = 50;
enum class Code {
    Ok, Disabled, Closed, InvalidArgument, Win32Failure, NameOccupied,
    IdentityMismatch, ImageMismatch, Busy, Abandoned, BadSchema, BadLength,
    NotReady, BadTimestamp, ProducerExited, Stopped, Stale, SequenceExhausted
};
struct Result {
    Code code = Code::Ok;
    DWORD error = ERROR_SUCCESS;
    bool ok() const { return code == Code::Ok; }
};
inline const char* Name(Code code) {
    switch (code) {
#define QQT_SNAPSHOT_CASE(x) case Code::x: return #x
        QQT_SNAPSHOT_CASE(Ok); QQT_SNAPSHOT_CASE(Disabled); QQT_SNAPSHOT_CASE(Closed);
        QQT_SNAPSHOT_CASE(InvalidArgument); QQT_SNAPSHOT_CASE(Win32Failure);
        QQT_SNAPSHOT_CASE(NameOccupied); QQT_SNAPSHOT_CASE(IdentityMismatch);
        QQT_SNAPSHOT_CASE(ImageMismatch); QQT_SNAPSHOT_CASE(Busy);
        QQT_SNAPSHOT_CASE(Abandoned); QQT_SNAPSHOT_CASE(BadSchema);
        QQT_SNAPSHOT_CASE(BadLength); QQT_SNAPSHOT_CASE(NotReady);
        QQT_SNAPSHOT_CASE(BadTimestamp); QQT_SNAPSHOT_CASE(ProducerExited);
        QQT_SNAPSHOT_CASE(Stopped); QQT_SNAPSHOT_CASE(Stale);
        QQT_SNAPSHOT_CASE(SequenceExhausted);
#undef QQT_SNAPSHOT_CASE
    }
    return "Unknown";
}
// Local Reader diagnostics only; never part of Result or any shared POD ABI.
// This records the most recent Open attempt, not whether the Reader is open now.
enum class ReaderOpenStage : uint8_t {
    NotAttempted, Arguments, OpenProcess, ProcessIdentity, MatchCreation,
    QueryProcessImage, MatchProcessImage, OpenPublicationMutex, OpenCloseEvent,
    OpenReadOnlyMapping, MapReadOnlyView, Ready
};
inline const char* OpenStageName(ReaderOpenStage stage) {
    switch (stage) {
#define QQT_OPEN_STAGE_CASE(x) case ReaderOpenStage::x: return #x
        QQT_OPEN_STAGE_CASE(NotAttempted); QQT_OPEN_STAGE_CASE(Arguments);
        QQT_OPEN_STAGE_CASE(OpenProcess); QQT_OPEN_STAGE_CASE(ProcessIdentity);
        QQT_OPEN_STAGE_CASE(MatchCreation); QQT_OPEN_STAGE_CASE(QueryProcessImage);
        QQT_OPEN_STAGE_CASE(MatchProcessImage); QQT_OPEN_STAGE_CASE(OpenPublicationMutex);
        QQT_OPEN_STAGE_CASE(OpenCloseEvent); QQT_OPEN_STAGE_CASE(OpenReadOnlyMapping);
        QQT_OPEN_STAGE_CASE(MapReadOnlyView); QQT_OPEN_STAGE_CASE(Ready);
#undef QQT_OPEN_STAGE_CASE
    }
    return "Unknown";
}
struct Identity { DWORD pid = 0; uint64_t created = 0; };
inline bool ProcessIdentity(HANDLE process, DWORD pid, Identity& out) {
    FILETIME created{}, exited{}, kernel{}, user{};
    if (!GetProcessTimes(process, &created, &exited, &kernel, &user)) return false;
    out = {pid, (uint64_t(created.dwHighDateTime) << 32) | created.dwLowDateTime};
    return out.created != 0;
}
// Channel selects names only. The default receive channel and the shared ABI
// stay unchanged so existing readers cannot attach to a different payload.
enum class Channel : uint8_t { Receive = 0, Registration = 1, ReceiveProgress = 2 };
inline bool ValidChannel(Channel channel) noexcept {
    return channel == Channel::Receive || channel == Channel::Registration || channel == Channel::ReceiveProgress;
}
struct Names { std::wstring map, mutex, closed; };
inline Names ObjectNames(Identity id, Channel channel = Channel::Receive) {
    if (!ValidChannel(channel)) return {};
    wchar_t prefix[128]{};
    swprintf_s(prefix, L"Local\\QQT.SocketSnapshot.20261019.P%lu.C%08lX%08lX",
        static_cast<unsigned long>(id.pid), static_cast<unsigned long>(id.created >> 32),
        static_cast<unsigned long>(id.created & 0xffffffffu));
    const std::wstring selected = std::wstring(prefix) +
        (channel == Channel::Registration ? L".Registration" :
         (channel == Channel::ReceiveProgress ? L".ReceiveProgress" : L""));
    return {selected + L".Map", selected + L".Mutex", selected + L".Closed"};
}

// Explicit fixed ABI; no pointers, size_t, native handles, or std::atomic layout.
// Every access to SharedBlock is protected by the same kernel mutex, including
// initialization and validation. Readers never modify this mapping.
enum : uint32_t { kInitialized = 1, kWriting = 2, kPublished = 3 };
struct alignas(8) SharedBlock {
    uint32_t magic, version, headerBytes, capacity;
    uint32_t schema, payloadBytes, producerPID, state;
    uint64_t created, sourceSampleTick, publishedTick, sequence;
    uint32_t reserved[8];
    std::array<uint8_t, kCapacity> payload;
};
static_assert(offsetof(SharedBlock, created) == 32, "fixed x86/x64 ABI");
static_assert(offsetof(SharedBlock, payload) == 96, "fixed x86/x64 ABI");
static_assert(sizeof(SharedBlock) == 4192, "fixed x86/x64 ABI");
static_assert(std::is_trivially_copyable<SharedBlock>::value, "POD transport only");
struct Snapshot {
    uint32_t schema = 0, size = 0;
    uint64_t sourceSampleTick = 0, publishedTick = 0, sequence = 0;
    std::array<uint8_t, kCapacity> bytes{};
};
struct ReadState {
    bool snapshotValid = false;
    bool processAlive = false;
    bool producerClosed = false;
    bool sourceFresh = false;
    bool publicationFresh = false;
    uint64_t sourceAgeMs = 0, publicationAgeMs = 0;
};

class OwnerSecurity {
  public:
    OwnerSecurity() = default;
    ~OwnerSecurity() { if (descriptor_) LocalFree(descriptor_); }
    OwnerSecurity(const OwnerSecurity&) = delete;
    OwnerSecurity& operator=(const OwnerSecurity&) = delete;
    bool Init() {
        HANDLE token = nullptr;
        if (!OpenProcessToken(GetCurrentProcess(), TOKEN_QUERY, &token)) return false;
        DWORD needed = 0;
        GetTokenInformation(token, TokenUser, nullptr, 0, &needed);
        if (!needed || needed > 65536) { CloseHandle(token); return false; }
        std::vector<unsigned char> storage(needed);
        const bool got = GetTokenInformation(token, TokenUser, storage.data(), needed, &needed) != FALSE;
        CloseHandle(token);
        if (!got) return false;
        LPWSTR sid = nullptr;
        if (!ConvertSidToStringSidW(reinterpret_cast<TOKEN_USER*>(storage.data())->User.Sid, &sid)) return false;
        const std::wstring sddl = std::wstring(L"O:") + sid + L"D:P(A;;GA;;;" + sid + L")";
        LocalFree(sid);
        if (!ConvertStringSecurityDescriptorToSecurityDescriptorW(sddl.c_str(), SDDL_REVISION_1,
                &descriptor_, nullptr)) return false;
        attributes_ = {sizeof(SECURITY_ATTRIBUTES), descriptor_, FALSE};
        return true;
    }
    SECURITY_ATTRIBUTES* get() { return &attributes_; }
  private:
    PSECURITY_DESCRIPTOR descriptor_ = nullptr;
    SECURITY_ATTRIBUTES attributes_{};
};
struct MutexOwnership {
    HANDLE handle;
    ~MutexOwnership() { ReleaseMutex(handle); }
};
inline Result WaitResult(DWORD result) {
    if (result == WAIT_TIMEOUT) return {Code::Busy, WAIT_TIMEOUT};
    if (result == WAIT_ABANDONED) return {Code::Abandoned, ERROR_ABANDONED_WAIT_0};
    return {Code::Win32Failure, result == WAIT_FAILED ? GetLastError() : ERROR_INVALID_DATA};
}

class Publisher {
  public:
    Publisher() = default; // Disabled until an explicit Open(true, schema).
    ~Publisher() { Close(); }
    Publisher(const Publisher&) = delete;
    Publisher& operator=(const Publisher&) = delete;
    Result Open(bool enabled, uint32_t schema, Channel channel = Channel::Receive) {
        AcquireSRWLockExclusive(&lifetime_);
        struct Unlock { SRWLOCK* p; ~Unlock() { ReleaseSRWLockExclusive(p); } } unlock{&lifetime_};
        if (!ValidChannel(channel)) return {Code::InvalidArgument, ERROR_INVALID_PARAMETER};
        if (view_) return {Code::InvalidArgument, ERROR_ALREADY_INITIALIZED};
        if (!enabled) return {Code::Disabled};
        if (!schema) return {Code::InvalidArgument, ERROR_INVALID_PARAMETER};
        if (!ProcessIdentity(GetCurrentProcess(), GetCurrentProcessId(), identity_)) return {Code::Win32Failure, GetLastError()};
        const Names names = ObjectNames(identity_, channel);
        OwnerSecurity security;
        if (!security.Init()) return {Code::Win32Failure, GetLastError()};
        mutex_ = CreateMutexW(security.get(), TRUE, names.mutex.c_str());
        DWORD error = GetLastError();
        if (!mutex_) return {Code::Win32Failure, error};
        if (error == ERROR_ALREADY_EXISTS) {
            CloseHandle(mutex_); mutex_ = nullptr; // Existing mutex was NOT acquired.
            return {Code::NameOccupied, error};
        }
        // Newly-created mutex is owned until initialization completes.
        auto fail = [&](Code code, DWORD e) {
            if (view_) { UnmapViewOfFile(view_); view_ = nullptr; }
            if (mapping_) { CloseHandle(mapping_); mapping_ = nullptr; }
            if (closed_) { CloseHandle(closed_); closed_ = nullptr; }
            ReleaseMutex(mutex_); CloseHandle(mutex_); mutex_ = nullptr;
            return Result{code, e};
        };
        // Starts closed so a concurrent reader cannot mistake partial setup for readiness.
        closed_ = CreateEventW(security.get(), TRUE, TRUE, names.closed.c_str());
        error = GetLastError();
        if (!closed_) return fail(Code::Win32Failure, error);
        if (error == ERROR_ALREADY_EXISTS) return fail(Code::NameOccupied, error);
        mapping_ = CreateFileMappingW(INVALID_HANDLE_VALUE, security.get(), PAGE_READWRITE,
                                     0, sizeof(SharedBlock), names.map.c_str());
        error = GetLastError();
        if (!mapping_) return fail(Code::Win32Failure, error);
        if (error == ERROR_ALREADY_EXISTS) return fail(Code::NameOccupied, error);
        view_ = static_cast<SharedBlock*>(MapViewOfFile(mapping_, FILE_MAP_WRITE, 0, 0, sizeof(SharedBlock)));
        if (!view_) return fail(Code::Win32Failure, GetLastError());
        ::new (static_cast<void*>(view_)) SharedBlock{};
        view_->magic = kMagic; view_->version = kVersion;
        view_->headerBytes = offsetof(SharedBlock, payload); view_->capacity = kCapacity;
        view_->schema = schema; view_->producerPID = identity_.pid; view_->created = identity_.created;
        view_->state = kInitialized;
        schema_ = schema; sequence_ = 0;
        if (!ResetEvent(closed_)) return fail(Code::Win32Failure, GetLastError());
        ReleaseMutex(mutex_);
        return {};
    }
    // Copy a newly acquired complete snapshot. No retained last-good cache.
    // sourceSampleTick is the caller's actual acquisition time, not a publication clock.
    Result Publish(const void* bytes, uint32_t size, uint64_t sourceSampleTick) {
        if (size > kCapacity || (!bytes && size) || !sourceSampleTick || sourceSampleTick > GetTickCount64())
            return {Code::InvalidArgument, ERROR_INVALID_PARAMETER};
        if (!TryAcquireSRWLockShared(&lifetime_)) return {Code::Busy, WAIT_TIMEOUT};
        struct Unlock { SRWLOCK* p; ~Unlock() { ReleaseSRWLockShared(p); } } unlock{&lifetime_};
#ifdef QQT_SNAPSHOT_CHANNEL_TEST
        if (afterLifetimeAcquireForTest) afterLifetimeAcquireForTest(afterLifetimeContextForTest);
#endif
        if (!view_) return {Code::Disabled};
        const DWORD wait = WaitForSingleObject(mutex_, 0);
        if (wait != WAIT_OBJECT_0 && wait != WAIT_ABANDONED) return WaitResult(wait);
        MutexOwnership owner{mutex_};
        if (wait == WAIT_ABANDONED) return WaitResult(wait);
        if (sequence_ == UINT64_MAX) return {Code::SequenceExhausted};
        // Preserve the crash marker even under optimizing compilation. These
        // stores are inside the mutex; readers never race a mutable plain word.
        InterlockedExchange(reinterpret_cast<volatile LONG*>(&view_->state), kWriting);
        // Even if an earlier writer died mid-publication, rewrite every mutable field.
        view_->payload.fill(0);
        if (size) std::memcpy(view_->payload.data(), bytes, size);
        view_->payloadBytes = size; view_->schema = schema_;
        view_->sourceSampleTick = sourceSampleTick;
        view_->publishedTick = GetTickCount64();
        view_->sequence = ++sequence_;
        InterlockedExchange(reinterpret_cast<volatile LONG*>(&view_->state), kPublished);
        return {};
    }
    void Close() {
        AcquireSRWLockExclusive(&lifetime_); // Lifecycle only; never used per packet.
        // No mapping write or wait on the cross-process mutex during shutdown.
        // A read-only consumer can distinguish Close from an idle publisher.
        if (closed_) SetEvent(closed_);
        if (view_) { UnmapViewOfFile(view_); view_ = nullptr; }
        if (mapping_) { CloseHandle(mapping_); mapping_ = nullptr; }
        if (closed_) { CloseHandle(closed_); closed_ = nullptr; }
        if (mutex_) { CloseHandle(mutex_); mutex_ = nullptr; }
        ReleaseSRWLockExclusive(&lifetime_);
    }
    Identity identity() const { return identity_; } // Read after Open; not a concurrent lifecycle API.
#ifdef QQT_SNAPSHOT_CHANNEL_TEST
    void (*afterLifetimeAcquireForTest)(void*) = nullptr;
    void* afterLifetimeContextForTest = nullptr;
#endif
  private:
    SRWLOCK lifetime_ = SRWLOCK_INIT;
    HANDLE mapping_ = nullptr, mutex_ = nullptr, closed_ = nullptr;
    SharedBlock* view_ = nullptr;
    Identity identity_{};
    uint32_t schema_ = 0;
    uint64_t sequence_ = 0;
};

class Reader {
  public:
    Reader() = default;
    ~Reader() { Close(); }
    Reader(const Reader&) = delete;
    Reader& operator=(const Reader&) = delete;
    // Reader instances are single-thread-owned. Process identity is pinned by
    // an open handle, never by repeatedly looking up a recycled numeric PID.
    Result Open(Identity expected, uint32_t schema, const wchar_t* expectedImage,
                Channel channel = Channel::Receive) {
        lastOpenStage_ = ReaderOpenStage::Arguments;
        if (process_ || !ValidChannel(channel) || !expected.pid || !expected.created || !schema || !expectedImage || !*expectedImage)
            return {Code::InvalidArgument, ERROR_INVALID_PARAMETER};
        lastOpenStage_ = ReaderOpenStage::OpenProcess;
        process_ = OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION | SYNCHRONIZE, FALSE, expected.pid);
        if (!process_) return {Code::Win32Failure, GetLastError()};
        auto fail = [&](Code code, DWORD error = ERROR_SUCCESS) { Close(); return Result{code, error}; };
        Identity actual{};
        lastOpenStage_ = ReaderOpenStage::ProcessIdentity;
        if (!ProcessIdentity(process_, expected.pid, actual)) return fail(Code::Win32Failure, GetLastError());
        lastOpenStage_ = ReaderOpenStage::MatchCreation;
        if (actual.created != expected.created) return fail(Code::IdentityMismatch);
        wchar_t image[32768]{}; DWORD count = 32768;
        lastOpenStage_ = ReaderOpenStage::QueryProcessImage;
        if (!QueryFullProcessImageNameW(process_, 0, image, &count)) return fail(Code::Win32Failure, GetLastError());
        lastOpenStage_ = ReaderOpenStage::MatchProcessImage;
        if (!qqt_process_image_identity::Matches(image, expectedImage)) return fail(Code::ImageMismatch);
        const Names names = ObjectNames(expected, channel);
        lastOpenStage_ = ReaderOpenStage::OpenPublicationMutex;
        mutex_ = OpenMutexW(SYNCHRONIZE | MUTEX_MODIFY_STATE, FALSE, names.mutex.c_str());
        if (!mutex_) return fail(Code::Win32Failure, GetLastError());
        lastOpenStage_ = ReaderOpenStage::OpenCloseEvent;
        closed_ = OpenEventW(SYNCHRONIZE, FALSE, names.closed.c_str());
        if (!closed_) return fail(Code::Win32Failure, GetLastError());
        lastOpenStage_ = ReaderOpenStage::OpenReadOnlyMapping;
        mapping_ = OpenFileMappingW(FILE_MAP_READ, FALSE, names.map.c_str());
        if (!mapping_) return fail(Code::Win32Failure, GetLastError());
        lastOpenStage_ = ReaderOpenStage::MapReadOnlyView;
        view_ = static_cast<const SharedBlock*>(MapViewOfFile(mapping_, FILE_MAP_READ, 0, 0, sizeof(SharedBlock)));
        if (!view_) return fail(Code::Win32Failure, GetLastError());
        identity_ = expected; schema_ = schema;
        lastOpenStage_ = ReaderOpenStage::Ready;
        return {};
    }
    ReaderOpenStage LastOpenStage() const noexcept { return lastOpenStage_; }
    Result Read(Snapshot& snapshot, ReadState& state, DWORD waitMs = 10, uint64_t maxAgeMs = 15000) {
        snapshot = {}; state = {};
        if (!view_) return {Code::Closed};
        if (waitMs > kMaximumReadWaitMs) return {Code::InvalidArgument, ERROR_INVALID_PARAMETER};
        Result life = Life(state);
        if (!life.ok()) return life;
        const DWORD wait = WaitForSingleObject(mutex_, waitMs);
        if (wait != WAIT_OBJECT_0 && wait != WAIT_ABANDONED) return WaitResult(wait);
        MutexOwnership owner{mutex_};
        if (wait == WAIT_ABANDONED) return WaitResult(wait);
        SharedBlock copy{};
        std::memcpy(&copy, view_, sizeof(copy)); // Protected by the SAME kernel mutex as publisher.
        if (copy.magic != kMagic || copy.version != kVersion || copy.headerBytes != offsetof(SharedBlock, payload) ||
            copy.capacity != kCapacity || copy.schema != schema_) return {Code::BadSchema};
        if (copy.producerPID != identity_.pid || copy.created != identity_.created) return {Code::IdentityMismatch};
        for (uint32_t reserved : copy.reserved) if (reserved) return {Code::BadSchema};
        if (copy.payloadBytes > kCapacity) return {Code::BadLength};
        if (copy.state != kPublished || !copy.sequence) return {Code::NotReady};
        const uint64_t now = GetTickCount64();
        if (!copy.sourceSampleTick || !copy.publishedTick || copy.sourceSampleTick > copy.publishedTick || copy.publishedTick > now)
            return {Code::BadTimestamp};
        snapshot.schema = copy.schema; snapshot.size = copy.payloadBytes;
        snapshot.sourceSampleTick = copy.sourceSampleTick; snapshot.publishedTick = copy.publishedTick;
        snapshot.sequence = copy.sequence; snapshot.bytes = copy.payload;
        state.snapshotValid = true;
        state.sourceAgeMs = now - copy.sourceSampleTick; state.publicationAgeMs = now - copy.publishedTick;
        state.sourceFresh = state.sourceAgeMs <= maxAgeMs; state.publicationFresh = state.publicationAgeMs <= maxAgeMs;
        // Check again after copying: a producer can Close or exit while we own the mutex.
        life = Life(state);
        if (!life.ok()) return life;
        return state.sourceFresh && state.publicationFresh ? Result{} : Result{Code::Stale};
    }
    void Close() {
        if (view_) { UnmapViewOfFile(view_); view_ = nullptr; }
        if (mapping_) { CloseHandle(mapping_); mapping_ = nullptr; }
        if (closed_) { CloseHandle(closed_); closed_ = nullptr; }
        if (mutex_) { CloseHandle(mutex_); mutex_ = nullptr; }
        if (process_) { CloseHandle(process_); process_ = nullptr; }
    }
#ifdef QQT_SNAPSHOT_CHANNEL_TEST
    const void* TestView() const { return view_; }
    bool TestNoInheritedHandles() const {
        for (HANDLE handle : {mapping_, mutex_, closed_, process_}) {
            DWORD flags = 0;
            if (!GetHandleInformation(handle, &flags) || (flags & HANDLE_FLAG_INHERIT)) return false;
        }
        return true;
    }
#endif
  private:
    Result Life(ReadState& state) const {
        const DWORD processWait = WaitForSingleObject(process_, 0);
        if (processWait != WAIT_OBJECT_0 && processWait != WAIT_TIMEOUT) return WaitResult(processWait);
        state.processAlive = processWait == WAIT_TIMEOUT;
        const DWORD closedWait = WaitForSingleObject(closed_, 0);
        if (closedWait != WAIT_OBJECT_0 && closedWait != WAIT_TIMEOUT) return WaitResult(closedWait);
        state.producerClosed = closedWait == WAIT_OBJECT_0;
        if (!state.processAlive) return {Code::ProducerExited};
        if (state.producerClosed) return {Code::Stopped};
        return {};
    }
    HANDLE process_ = nullptr, mutex_ = nullptr, closed_ = nullptr, mapping_ = nullptr;
    const SharedBlock* view_ = nullptr;
    Identity identity_{};
    uint32_t schema_ = 0;
    ReaderOpenStage lastOpenStage_ = ReaderOpenStage::NotAttempted; // Retained by Close for post-failure reporting.
};
} // namespace qqt_snapshot_channel

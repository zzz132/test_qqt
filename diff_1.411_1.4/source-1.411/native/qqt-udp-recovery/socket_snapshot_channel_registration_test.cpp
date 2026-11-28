// Ordinary, self-owned processes and QOS1 objects only. No socket hooks or game
// modules. The optional legacy build uses this same source with the frozen old
// transport header, proving that its unchanged default Reader still works.
#ifdef QQT_CHANNEL_LEGACY_READER
#include QQT_CHANNEL_LEGACY_HEADER
#else
#include "socket_snapshot_channel.h"
#endif
#include <algorithm>
#include <cstdio>
#include <cstdlib>
#include <string>
#include <vector>

namespace channel = qqt_snapshot_channel;
namespace {
constexpr uint32_t kReceiveSchema = 0x54564352; // Test transport bytes, not RSV facts.
constexpr uint32_t kRegistrationSchema = 0x54474552;
constexpr wchar_t kExecutablePrefix[] = L"socket_snapshot_channel_registration_test";
unsigned assertions = 0, failures = 0, fixtureFailures = 0;
struct Failure {};
void Require(bool value, const char* label, bool fixture = false) {
    ++assertions;
    if (value) { std::printf("PASS %s\n", label); return; }
    ++failures;
    if (fixture) ++fixtureFailures;
    std::printf("%s %s win32=%lu\n", fixture ? "FIXTURE_ERROR" : "ASSERT_FAIL",
        label, static_cast<unsigned long>(GetLastError()));
    throw Failure{};
}
struct Handle {
    HANDLE value = nullptr;
    explicit Handle(HANDLE input = nullptr) : value(input) {}
    ~Handle() { if (value && value != INVALID_HANDLE_VALUE) CloseHandle(value); }
    Handle(const Handle&) = delete;
    Handle& operator=(const Handle&) = delete;
};
std::wstring ModulePath() {
    wchar_t path[32768]{};
    const DWORD n = GetModuleFileNameW(nullptr, path, 32768);
    Require(n && n < 32768, "own executable path", true);
    return std::wstring(path, n);
}
std::wstring Directory(const std::wstring& path) {
    const auto slash = path.find_last_of(L"\\/");
    return slash == std::wstring::npos ? L"" : path.substr(0, slash);
}
bool FixtureExecutable(const std::wstring& candidate, const std::wstring& own) {
    const auto slash = candidate.find_last_of(L"\\/");
    const auto name = candidate.substr(slash == std::wstring::npos ? 0 : slash + 1);
    return !Directory(candidate).empty() &&
        !_wcsicmp(Directory(candidate).c_str(), Directory(own).c_str()) &&
        name.compare(0, std::wcslen(kExecutablePrefix), kExecutablePrefix) == 0 &&
        name.size() > 4 && !_wcsicmp(name.c_str() + name.size() - 4, L".exe");
}
std::vector<uint8_t> Payload(size_t size, uint8_t salt) {
    std::vector<uint8_t> bytes(size);
    for (size_t i = 0; i < size; ++i) bytes[i] = static_cast<uint8_t>(i * 37 + salt);
    return bytes;
}
void ReadGood(channel::Reader& reader, uint32_t schema, const std::vector<uint8_t>& expected,
              uint64_t sequence) {
    channel::Snapshot copy{}; channel::ReadState state{};
    const auto result = reader.Read(copy, state, 50);
    Require(result.ok() && state.snapshotValid && state.processAlive &&
        !state.producerClosed && state.sourceFresh && state.publicationFresh, "read fresh live snapshot");
    Require(copy.schema == schema && copy.size == expected.size() && copy.sequence == sequence,
        "schema size and independent sequence");
    Require(std::equal(expected.begin(), expected.end(), copy.bytes.begin()), "exact own payload bytes");
    Require(std::all_of(copy.bytes.begin() + expected.size(), copy.bytes.end(),
        [](uint8_t byte) { return byte == 0; }), "unused payload remains zero");
    Require(copy.sourceSampleTick && copy.sourceSampleTick <= copy.publishedTick &&
        copy.publishedTick <= GetTickCount64(), "source and publication clocks remain separate and valid");
}
void RequireCode(channel::Result result, channel::Code code, const char* label) {
    if (result.code != code) std::printf("RESULT actual=%s expected=%s error=%lu\n",
        channel::Name(result.code), channel::Name(code), static_cast<unsigned long>(result.error));
    Require(result.code == code, label);
}
int ChildReader(int argc, wchar_t** argv) {
    Require(argc == 5 && !std::wcscmp(argv[1], L"--reader-child"), "child command shape", true);
    wchar_t* pidEnd = nullptr; wchar_t* creationEnd = nullptr;
    const auto pid = std::wcstoull(argv[2], &pidEnd, 10);
    const auto created = std::wcstoull(argv[3], &creationEnd, 10);
    Require(pid && pid <= MAXDWORD && pidEnd && !*pidEnd && created && creationEnd && !*creationEnd,
        "child identity arguments", true);
    Require(FixtureExecutable(argv[4], ModulePath()), "child limited to own sibling test image", true);
    const channel::Identity identity{static_cast<DWORD>(pid), created};
    channel::Reader receive;
    RequireCode(receive.Open(identity, kReceiveSchema, argv[4]), channel::Code::Ok,
        "child opens default receive channel");
    ReadGood(receive, kReceiveSchema, Payload(4096, 17), 1);
#ifndef QQT_CHANNEL_LEGACY_READER
    channel::Reader registration;
    RequireCode(registration.Open(identity, kRegistrationSchema, argv[4], channel::Channel::Registration),
        channel::Code::Ok, "child opens explicit registration channel");
    ReadGood(registration, kRegistrationSchema, Payload(79, 93), 1);
#endif
    return 0;
}

#ifndef QQT_CHANNEL_LEGACY_READER
static_assert(sizeof(channel::SharedBlock) == 4192 && channel::kCapacity == 4096, "unchanged QOS1 ABI");
static_assert(offsetof(channel::SharedBlock, payload) == 96 &&
              offsetof(channel::SharedBlock, created) == 32, "unchanged x86/x64 offsets");
static_assert(sizeof(channel::SharedBlock::reserved) == 32, "reserved words unchanged");

void ObjectsAbsent(channel::Identity identity, channel::Channel selected) {
    const auto names = channel::ObjectNames(identity, selected);
    const HANDLE map = OpenFileMappingW(FILE_MAP_READ, FALSE, names.map.c_str());
    const DWORD mapError = GetLastError();
    if (map) CloseHandle(map);
    Require(!map && mapError == ERROR_FILE_NOT_FOUND, "mapping cleaned up");
    const HANDLE mutex = OpenMutexW(SYNCHRONIZE, FALSE, names.mutex.c_str());
    const DWORD mutexError = GetLastError();
    if (mutex) CloseHandle(mutex);
    Require(!mutex && mutexError == ERROR_FILE_NOT_FOUND, "mutex cleaned up");
    const HANDLE event = OpenEventW(SYNCHRONIZE, FALSE, names.closed.c_str());
    const DWORD eventError = GetLastError();
    if (event) CloseHandle(event);
    Require(!event && eventError == ERROR_FILE_NOT_FOUND, "close event cleaned up");
}
std::wstring Quote(const std::wstring& value) {
    std::wstring result = L"\"";
    size_t slashes = 0;
    for (const wchar_t ch : value) {
        if (ch == L'\\') { ++slashes; continue; }
        result.append(ch == L'\"' ? slashes * 2 + 1 : slashes, L'\\');
        slashes = 0;
        result += ch;
    }
    result.append(slashes * 2, L'\\');
    return result + L"\"";
}
void RunChild(const std::wstring& executable, const std::wstring& own, channel::Identity identity) {
    Require(FixtureExecutable(executable, own), "spawn limited to sibling test executable", true);
    const std::wstring command = Quote(executable) + L" --reader-child " +
        std::to_wstring(identity.pid) + L" " + std::to_wstring(identity.created) + L" " + Quote(own);
    std::vector<wchar_t> writable(command.begin(), command.end()); writable.push_back(0);
    STARTUPINFOW startup{}; startup.cb = sizeof(startup); PROCESS_INFORMATION process{};
    Require(CreateProcessW(executable.c_str(), writable.data(), nullptr, nullptr, FALSE, CREATE_NO_WINDOW,
        nullptr, Directory(own).c_str(), &startup, &process) != FALSE, "spawn own read-only consumer", true);
    Handle processHandle(process.hProcess), threadHandle(process.hThread);
    const DWORD waited = WaitForSingleObject(processHandle.value, 15000);
    if (waited != WAIT_OBJECT_0) {
        TerminateProcess(processHandle.value, 97); // Only this fixture's newly created child.
        WaitForSingleObject(processHandle.value, 5000);
        Require(false, "own reader child completed within bound", true);
    }
    DWORD code = 99;
    Require(GetExitCodeProcess(processHandle.value, &code) != FALSE, "own reader child exit query", true);
    std::printf("CHILD_RESULT pid=%lu exit=%lu\n", static_cast<unsigned long>(process.dwProcessId),
        static_cast<unsigned long>(code));
    Require(code == 0, "actual child read and ABI assertions passed");
}
void NamesAndUnknown(channel::Identity own, const std::wstring& image) {
    const channel::Identity known{42, 0x1122334455667788ULL};
    const std::wstring prefix = L"Local\\QQT.SocketSnapshot.20261019.P42.C1122334455667788";
    const auto legacy = channel::ObjectNames(known);
    const auto explicitReceive = channel::ObjectNames(known, channel::Channel::Receive);
    const auto registration = channel::ObjectNames(known, channel::Channel::Registration);
    Require(legacy.map == prefix + L".Map" && legacy.mutex == prefix + L".Mutex" &&
        legacy.closed == prefix + L".Closed", "legacy default names byte-for-byte unchanged");
    Require(legacy.map == explicitReceive.map && legacy.mutex == explicitReceive.mutex &&
        legacy.closed == explicitReceive.closed, "explicit receive equals legacy default");
    Require(registration.map == prefix + L".Registration.Map" &&
        registration.mutex == prefix + L".Registration.Mutex" &&
        registration.closed == prefix + L".Registration.Closed", "fixed independent registration names");
    for (const auto value : {2, 255}) {
        const auto unknown = static_cast<channel::Channel>(value);
        const auto names = channel::ObjectNames(own, unknown);
        Require(!channel::ValidChannel(unknown) && names.map.empty() && names.mutex.empty() && names.closed.empty(),
            "unknown channel never constructs an object name");
        channel::Publisher publisher;
        const auto open = publisher.Open(true, kRegistrationSchema, unknown);
        Require(open.code == channel::Code::InvalidArgument && open.error == ERROR_INVALID_PARAMETER,
            "unknown publisher channel rejected");
        channel::Reader reader;
        const auto readOpen = reader.Open(own, kRegistrationSchema, image.c_str(), unknown);
        Require(readOpen.code == channel::Code::InvalidArgument && readOpen.error == ERROR_INVALID_PARAMETER &&
            reader.LastOpenStage() == channel::ReaderOpenStage::Arguments, "unknown reader channel rejected before process access");
    }
    ObjectsAbsent(own, channel::Channel::Receive);
    ObjectsAbsent(own, channel::Channel::Registration);
}
void OccupiedRegistration(channel::Identity identity, channel::Reader& receive) {
    const auto names = channel::ObjectNames(identity, channel::Channel::Registration);
    for (unsigned item = 0; item != 3; ++item) {
        {
            channel::OwnerSecurity security;
            Require(security.Init(), "own collision-object security", true);
            HANDLE value = nullptr;
            if (item == 0) value = CreateMutexW(security.get(), FALSE, names.mutex.c_str());
            if (item == 1) value = CreateEventW(security.get(), TRUE, FALSE, names.closed.c_str());
            if (item == 2) value = CreateFileMappingW(INVALID_HANDLE_VALUE, security.get(), PAGE_READWRITE,
                0, sizeof(channel::SharedBlock), names.map.c_str());
            const DWORD error = GetLastError(); Handle occupied(value);
            Require(value && error != ERROR_ALREADY_EXISTS, "new own collision object", true);
            channel::Publisher rejected;
            RequireCode(rejected.Open(true, kRegistrationSchema, channel::Channel::Registration),
                channel::Code::NameOccupied, "occupied registration object fails closed");
            ReadGood(receive, kReceiveSchema, Payload(4096, 17), 1);
        }
        ObjectsAbsent(identity, channel::Channel::Registration);
    }
}
void Parent(int argc, wchar_t** argv) {
    const auto image = ModulePath();
    std::wstring peerExecutable, legacyExecutable;
    for (int i = 1; i < argc; i += 2) {
        Require(i + 1 < argc, "paired parent option", true);
        if (!std::wcscmp(argv[i], L"--peer-exe")) peerExecutable = argv[i + 1];
        else if (!std::wcscmp(argv[i], L"--legacy-reader-exe")) legacyExecutable = argv[i + 1];
        else Require(false, "known parent option", true);
    }
    channel::Identity identity{};
    Require(channel::ProcessIdentity(GetCurrentProcess(), GetCurrentProcessId(), identity), "own creation identity", true);
    NamesAndUnknown(identity, image);
    channel::Publisher receivePublisher, registrationPublisher;
    RequireCode(receivePublisher.Open(true, kReceiveSchema), channel::Code::Ok, "legacy default publisher opens");
    const auto receiveData = Payload(4096, 17), registrationData = Payload(79, 93);
    RequireCode(receivePublisher.Publish(receiveData.data(), static_cast<uint32_t>(receiveData.size()), GetTickCount64()),
        channel::Code::Ok, "receive fills existing maximum payload");
    channel::Reader receiveReader;
    RequireCode(receiveReader.Open(identity, kReceiveSchema, image.c_str()), channel::Code::Ok, "legacy default reader opens");
    ReadGood(receiveReader, kReceiveSchema, receiveData, 1);
    RequireCode(registrationPublisher.Open(false, kRegistrationSchema, channel::Channel::Registration),
        channel::Code::Disabled, "registration remains disabled without explicit enable");
    ObjectsAbsent(identity, channel::Channel::Registration);
    OccupiedRegistration(identity, receiveReader);
    RequireCode(registrationPublisher.Open(true, kRegistrationSchema, channel::Channel::Registration),
        channel::Code::Ok, "registration opens beside receive");
    RequireCode(registrationPublisher.Publish(registrationData.data(), static_cast<uint32_t>(registrationData.size()), GetTickCount64()),
        channel::Code::Ok, "independent registration publication");
    channel::Reader registrationReader;
    RequireCode(registrationReader.Open(identity, kRegistrationSchema, image.c_str(), channel::Channel::Registration),
        channel::Code::Ok, "explicit registration reader opens");
    ReadGood(registrationReader, kRegistrationSchema, registrationData, 1);
    ReadGood(receiveReader, kReceiveSchema, receiveData, 1);
    RunChild(image, image, identity);
    if (!peerExecutable.empty()) RunChild(peerExecutable, image, identity);
    if (!legacyExecutable.empty()) RunChild(legacyExecutable, image, identity);
    for (const auto selected : {channel::Channel::Receive, channel::Channel::Registration}) {
        channel::Publisher duplicate;
        RequireCode(duplicate.Open(true, kReceiveSchema, selected), channel::Code::NameOccupied,
            "duplicate publisher rejected only in its own channel");
        channel::Reader wrongSchema;
        const auto wrong = selected == channel::Channel::Receive ? kRegistrationSchema : kReceiveSchema;
        RequireCode(wrongSchema.Open(identity, wrong, image.c_str(), selected), channel::Code::Ok,
            "reader open does not pretend to validate unread schema");
        channel::Snapshot copy{}; channel::ReadState state{};
        RequireCode(wrongSchema.Read(copy, state), channel::Code::BadSchema, "wrong schema rejected without channel fallback");
        Require(!state.snapshotValid && !copy.size, "wrong schema presents no payload");
    }
    const auto unknown = static_cast<channel::Channel>(255);
    RequireCode(receivePublisher.Open(true, kReceiveSchema, unknown), channel::Code::InvalidArgument,
        "invalid reopen does not change live publisher");
    RequireCode(registrationReader.Open(identity, kRegistrationSchema, image.c_str(), unknown), channel::Code::InvalidArgument,
        "invalid reopen does not close live reader");
    ReadGood(receiveReader, kReceiveSchema, receiveData, 1);
    ReadGood(registrationReader, kRegistrationSchema, registrationData, 1);
    const auto secondReceive = Payload(11, 42), secondRegistration = Payload(91, 7);
    RequireCode(receivePublisher.Publish(secondReceive.data(), static_cast<uint32_t>(secondReceive.size()), GetTickCount64()),
        channel::Code::Ok, "receive advances independently");
    ReadGood(receiveReader, kReceiveSchema, secondReceive, 2);
    ReadGood(registrationReader, kRegistrationSchema, registrationData, 1);
    RequireCode(registrationPublisher.Publish(secondRegistration.data(), static_cast<uint32_t>(secondRegistration.size()), GetTickCount64()),
        channel::Code::Ok, "registration advances independently");
    ReadGood(registrationReader, kRegistrationSchema, secondRegistration, 2);
    ReadGood(receiveReader, kReceiveSchema, secondReceive, 2);
    registrationPublisher.Close();
    channel::Snapshot stopped{}; channel::ReadState stoppedState{};
    RequireCode(registrationReader.Read(stopped, stoppedState), channel::Code::Stopped, "registration close signals its own reader");
    Require(stoppedState.processAlive && stoppedState.producerClosed && !stoppedState.snapshotValid,
        "stopped is distinct from exited or fresh");
    ReadGood(receiveReader, kReceiveSchema, secondReceive, 2);
    {
        channel::Publisher held;
        RequireCode(held.Open(true, kRegistrationSchema, channel::Channel::Registration), channel::Code::NameOccupied,
            "retained stopped mapping cannot be reused under an old reader");
    }
    registrationReader.Close();
    ObjectsAbsent(identity, channel::Channel::Registration);
    RequireCode(registrationPublisher.Open(true, kRegistrationSchema, channel::Channel::Registration), channel::Code::Ok,
        "registration reopens after every old handle closes");
    RequireCode(registrationPublisher.Publish(registrationData.data(), static_cast<uint32_t>(registrationData.size()), GetTickCount64()),
        channel::Code::Ok, "new registration lifetime publishes");
    RequireCode(registrationReader.Open(identity, kRegistrationSchema, image.c_str(), channel::Channel::Registration), channel::Code::Ok,
        "new registration reader opens");
    ReadGood(registrationReader, kRegistrationSchema, registrationData, 1);
    receivePublisher.Close();
    RequireCode(receiveReader.Read(stopped, stoppedState), channel::Code::Stopped, "receive close signals only receive");
    ReadGood(registrationReader, kRegistrationSchema, registrationData, 1);
    receiveReader.Close(); registrationReader.Close(); registrationPublisher.Close();
    ObjectsAbsent(identity, channel::Channel::Receive);
    ObjectsAbsent(identity, channel::Channel::Registration);
}
#endif
} // namespace

int wmain(int argc, wchar_t** argv) {
    std::printf("ABI pointer_bits=%u shared_bytes=%u payload_bytes=%u payload_offset=%u\n",
        static_cast<unsigned>(sizeof(void*) * 8), static_cast<unsigned>(sizeof(channel::SharedBlock)),
        channel::kCapacity, static_cast<unsigned>(offsetof(channel::SharedBlock, payload)));
    try {
#ifdef QQT_CHANNEL_LEGACY_READER
        ChildReader(argc, argv);
#else
        if (argc > 1 && !std::wcscmp(argv[1], L"--reader-child")) ChildReader(argc, argv);
        else Parent(argc, argv);
#endif
    } catch (const Failure&) {
    } catch (...) {
        ++fixtureFailures; ++failures;
        std::printf("FIXTURE_ERROR unexpected exception\n");
    }
    std::printf("RESULT assertions=%u passed=%u failed=%u fixture_errors=%u skips=0\n",
        assertions, assertions - (failures > assertions ? assertions : failures), failures, fixtureFailures);
    return fixtureFailures ? 2 : failures ? 1 : 0;
}

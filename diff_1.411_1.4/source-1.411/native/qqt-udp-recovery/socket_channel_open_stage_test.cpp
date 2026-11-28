// Ordinary own-process diagnostic test. No Hooks, sockets, game/library loading,
// Stage/provider, process VM, remote lookup or real accounts. The reused helper's
// original entry is not called. Missing prerequisites fail instead of skipping.
#define QQT_SNAPSHOT_CHANNEL_TEST
#define wmain UnusedImageIdentityFixtureEntry
#include "process_image_identity_test.cpp"
#undef wmain

static ChildResult ReadCase(const char* name, const std::wstring& reader, const std::wstring& directory,
                            channel::Identity self, const std::wstring& image) {
    std::cout << "OPEN_STAGE_CASE " << name << '\n' << std::flush;
    return InvokeReader(reader, directory, self, image);
}
static void RequireAbsentNames(channel::Identity self) {
    const auto names = channel::ObjectNames(self);
    for (unsigned item = 0; item < 3; ++item) {
        HANDLE handle = item == 0 ? OpenMutexW(SYNCHRONIZE | MUTEX_MODIFY_STATE, FALSE, names.mutex.c_str()) :
            item == 1 ? OpenEventW(SYNCHRONIZE, FALSE, names.closed.c_str()) :
                        OpenFileMappingW(FILE_MAP_READ, FALSE, names.map.c_str());
        const DWORD error = handle ? ERROR_SUCCESS : GetLastError();
        Handle unexpected(handle);
        Require(!handle && error == ERROR_FILE_NOT_FOUND, "own names must be absent before a new fixture");
    }
}
static void MissingCase(unsigned level, const std::wstring& reader, const std::wstring& directory,
                        channel::Identity self, const std::wstring& image) {
    RequireAbsentNames(self);
    const auto names = channel::ObjectNames(self);
    Handle mutex, closed, mapping;
    if (level >= 1) {
        mutex.Reset(CreateMutexW(nullptr, FALSE, names.mutex.c_str()));
        const DWORD error = GetLastError();
        Require(mutex.value && mutex.value != INVALID_HANDLE_VALUE && error != ERROR_ALREADY_EXISTS,
                "create only this fixture's new mutex");
    }
    if (level >= 2) {
        closed.Reset(CreateEventW(nullptr, TRUE, FALSE, names.closed.c_str()));
        const DWORD error = GetLastError();
        Require(closed.value && closed.value != INVALID_HANDLE_VALUE && error != ERROR_ALREADY_EXISTS,
                "create only this fixture's new event");
    }
    if (level >= 3) {
        // One page cannot hold the existing 4192-byte QOS1 block. This is an
        // actual mapping failure; never inject an invented Win32 error value.
        mapping.Reset(CreateFileMappingW(INVALID_HANDLE_VALUE, nullptr, PAGE_READWRITE, 0, 1, names.map.c_str()));
        const DWORD error = GetLastError();
        Require(mapping.value && mapping.value != INVALID_HANDLE_VALUE && error != ERROR_ALREADY_EXISTS,
                "create this fixture's new undersized mapping");
    }
    static constexpr const char* labels[] = {"missing-mutex", "missing-event", "missing-mapping", "undersized-mapping"};
    static constexpr const char* stages[] = {"OpenPublicationMutex", "OpenCloseEvent", "OpenReadOnlyMapping", "MapReadOnlyView"};
    channel::Reader direct;
    const auto opened = direct.Open(self, facts::kSchema, image.c_str());
    Check(opened.code == channel::Code::Win32Failure && (level < 3 ? opened.error == ERROR_FILE_NOT_FOUND : opened.error != 0),
          "original direct failure class and Win32 code retained");
    Check(!direct.TestView(), "failed open cleans partial reader view and handles");
    const auto child = ReadCase(labels[level], reader, directory, self, image);
    const auto error = std::string("\"win32Error\":") + std::to_string(opened.error) + ',';
    Check(child.exit == 1 && child.text.find("\"status\":\"Win32Failure\"") != std::string::npos &&
          child.text.find(error) != std::string::npos && child.text.find("\"processAlive\":true") != std::string::npos &&
          child.text.find("\"countersPresented\":false") != std::string::npos,
          "actual CLI preserves original failure facts without presenting counters");
    const auto stage = std::string("\"readerOpenStage\":\"") + stages[level] + "\"";
    Check(child.text.find(stage) != std::string::npos, labels[level]);
}
static void HealthyCase(bool stop, const std::wstring& reader, const std::wstring& directory,
                        channel::Identity self, const std::wstring& image) {
    RequireAbsentNames(self);
    channel::Publisher publisher;
    Require(publisher.Open(true, facts::kSchema).ok(), "own legacy publisher open");
    facts::Core core;
    Require(core.SetEnabled(true, GetTickCount64()), "own synthetic core initialization");
    facts::Snapshot source{};
    Require(core.Snapshot(source, GetTickCount64()), "own legacy snapshot");
    Require(publisher.Publish(&source, sizeof(source), source.sampledAt).ok(), "own legacy publish");
    channel::Reader direct;
    Check(direct.Open(self, facts::kSchema, image.c_str()).ok() && direct.TestNoInheritedHandles(),
          "ordinary reader retains non-inheritable handle and open success contracts");
    const auto duplicate = direct.Open(self, facts::kSchema, image.c_str());
    channel::Snapshot received{};
    channel::ReadState state{};
    Check(duplicate.code == channel::Code::InvalidArgument && duplicate.error == ERROR_INVALID_PARAMETER &&
          direct.Read(received, state, 10, 60000).ok() && state.snapshotValid,
          "invalid repeated open does not close an already-open reader");
    if (stop) publisher.Close(); // Direct reader intentionally pins all names.
    const auto child = ReadCase(stop ? "stopped-after-open" : "healthy-legacy", reader, directory, self, image);
    Check(child.exit == (stop ? 5 : 0) && child.text.find(stop ? "\"status\":\"Stopped\"" : "\"payloadValidation\":\"ValidRSV1\"") != std::string::npos,
          "actual CLI keeps successful-open read and stop behavior");
    Check(child.text.find("\"readerOpenStage\":\"") == std::string::npos,
          "successful open or later stop is not labeled as an open failure");
}
int wmain(int argc, wchar_t** argv) {
    unsigned fixtures = 0;
    try {
        Require(argc == 3 && std::wcscmp(argv[1], L"--reader") == 0, "explicit own reader required");
        std::array<wchar_t, 32768> path{};
        DWORD characters = static_cast<DWORD>(path.size());
        Require(QueryFullProcessImageNameW(GetCurrentProcess(), 0, path.data(), &characters) != FALSE, "own image metadata");
        const std::wstring image(path.data(), characters), directory = Parent(image), reader = FullPath(argv[2]);
        const auto resolved = FinalDirectory(directory);
        RequireOwnPath(image, FixturePrefix, resolved);
        RequireReader(reader, resolved);
        channel::Identity self{};
        Require(channel::ProcessIdentity(GetCurrentProcess(), GetCurrentProcessId(), self), "own complete process identity");
        for (unsigned level = 0; level < 4; ++level) MissingCase(level, reader, directory, self, image);
        HealthyCase(false, reader, directory, self, image);
        HealthyCase(true, reader, directory, self, image);
        RequireAbsentNames(self);
    } catch (const std::exception& error) {
        ++fixtures;
        std::cout << "FIXTURE_FAILURE " << error.what() << '\n';
    }
    Check(cleanupFailures == 0, "all own named-object handles and reader children cleaned");
    std::cout << "OPEN_STAGE_SUMMARY pass=" << passed << " fail=" << failed << " fixture_fail=" << fixtures
              << " skip=0 cleanup_fail=" << cleanupFailures << " real_game_matches=0\n";
    return fixtures || cleanupFailures ? 2 : failed ? 1 : 0;
}

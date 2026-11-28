// Ordinary self-owned IPC metadata only. No game, sockets, module loading, VM,
// remote process lookup, account or database access.
#define QQT_SNAPSHOT_CHANNEL_TEST
#define wmain UnusedImageIdentityFixtureEntry
#include "process_image_identity_test.cpp"
#undef wmain

int wmain(int argc, wchar_t**) {
    unsigned fixtures = 0;
    try {
        Require(argc == 1, "no target arguments; this API fixture uses only itself");
        std::array<wchar_t, 32768> path{};
        DWORD characters = static_cast<DWORD>(path.size());
        Require(QueryFullProcessImageNameW(GetCurrentProcess(), 0, path.data(), &characters) != FALSE, "own image metadata");
        const std::wstring image(path.data(), characters);
        channel::Identity self{};
        Require(channel::ProcessIdentity(GetCurrentProcess(), GetCurrentProcessId(), self), "own complete identity");
        channel::Reader reader;
        using Stage = channel::ReaderOpenStage;
        Check(reader.LastOpenStage() == Stage::NotAttempted, "new reader records no open attempt");
        const auto arguments = reader.Open({}, facts::kSchema, image.c_str());
        Check(arguments.code == channel::Code::InvalidArgument && arguments.error == ERROR_INVALID_PARAMETER &&
              reader.LastOpenStage() == Stage::Arguments, "invalid arguments retain code and identify local argument stage");
        reader.Close();
        Check(reader.LastOpenStage() == Stage::Arguments, "explicit close preserves the last attempt");
        const auto missing = reader.Open(self, facts::kSchema, image.c_str());
        Check(missing.code == channel::Code::Win32Failure && missing.error == ERROR_FILE_NOT_FOUND &&
              reader.LastOpenStage() == Stage::OpenPublicationMutex && !reader.TestView(),
              "failure cleanup retains exact missing-mutex stage and original error");
        reader.Close();
        Check(reader.LastOpenStage() == Stage::OpenPublicationMutex, "repeated cleanup cannot erase failure phase");
        auto wrong = self;
        ++wrong.created;
        const auto identity = reader.Open(wrong, facts::kSchema, image.c_str());
        Check(identity.code == channel::Code::IdentityMismatch && identity.error == ERROR_SUCCESS &&
              reader.LastOpenStage() == Stage::MatchCreation, "wrong creation preserves semantic mismatch and zero Win32 error");
        const auto missingImage = image + L".missing-image";
        Require(GetFileAttributesW(missingImage.c_str()) == INVALID_FILE_ATTRIBUTES && GetLastError() == ERROR_FILE_NOT_FOUND,
                "own missing expected image precondition");
        const auto mismatch = reader.Open(self, facts::kSchema, missingImage.c_str());
        Check(mismatch.code == channel::Code::ImageMismatch && mismatch.error == ERROR_SUCCESS &&
              reader.LastOpenStage() == Stage::MatchProcessImage, "image mismatch preserves zero error and exact local matching phase");
        channel::Publisher publisher;
        Require(publisher.Open(true, facts::kSchema).ok(), "own publisher open");
        facts::Core core;
        Require(core.SetEnabled(true, GetTickCount64()), "own synthetic core enabled");
        facts::Snapshot payload{};
        Require(core.Snapshot(payload, GetTickCount64()), "own synthetic core snapshot");
        Require(publisher.Publish(&payload, sizeof(payload), payload.sampledAt).ok(), "own synthetic payload published");
        Check(reader.Open(self, facts::kSchema, image.c_str()).ok() && reader.LastOpenStage() == Stage::Ready &&
              reader.TestNoInheritedHandles(), "same reader can recover after earlier failures without new rights or inherited handles");
        channel::Snapshot sample{};
        channel::ReadState state{};
        Check(reader.Read(sample, state, 10, 60000).ok() && state.snapshotValid && reader.LastOpenStage() == Stage::Ready,
              "a successful read does not change the most recent open phase");
        const auto duplicate = reader.Open(self, facts::kSchema, image.c_str());
        Check(duplicate.code == channel::Code::InvalidArgument && duplicate.error == ERROR_INVALID_PARAMETER &&
              reader.LastOpenStage() == Stage::Arguments && reader.Read(sample, state, 10, 60000).ok(),
              "duplicate open records Arguments while preserving existing readable handles");
        reader.Close();
        Check(reader.LastOpenStage() == Stage::Arguments && reader.Read(sample, state).code == channel::Code::Closed,
              "last phase is diagnostic history rather than a promise of current openness");
        Check(reader.Open(self, facts::kSchema, image.c_str()).ok() && reader.LastOpenStage() == Stage::Ready,
              "another successful open resets phase to Ready");
        publisher.Close();
        Check(reader.Read(sample, state).code == channel::Code::Stopped && reader.LastOpenStage() == Stage::Ready,
              "later producer stop does not rewrite successful open as a failure");
        reader.Close();
        Check(reader.LastOpenStage() == Stage::Ready, "close after producer stop retains the successful attempt");
    } catch (const std::exception& error) {
        ++fixtures;
        std::cout << "FIXTURE_FAILURE " << error.what() << '\n';
    }
    Check(cleanupFailures == 0, "all self-owned API fixture handles closed");
    std::cout << "OPEN_STAGE_API_SUMMARY pass=" << passed << " fail=" << failed << " fixture_fail=" << fixtures
              << " skip=0 cleanup_fail=" << cleanupFailures << " real_game_matches=0\n";
    return fixtures || cleanupFailures ? 2 : failed ? 1 : 0;
}

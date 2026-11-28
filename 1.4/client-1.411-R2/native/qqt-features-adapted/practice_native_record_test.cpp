// Adapter isolation test for the practice native-recording entry.
//
// argv[1] = the real Client.exe to audit (read only). The adapter logic is
// driven by an injected call that reproduces the verified entry semantics, so
// nothing here loads or pokes the game. The real image is still read to prove
// the audited instruction window and call graph match this binary.
#include "practice_native_record.h"

#include <windows.h>
#include <shellapi.h>
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>

namespace R = QqtPracticeNativeRecord;
static unsigned checks = 0, failures = 0;

static void Need(bool condition, const char* what) {
    ++checks;
    if (!condition) {
        ++failures;
        std::printf("FAIL %s\n", what);
    }
}

namespace {
struct FakeLayer {
    std::vector<unsigned char> bytes = std::vector<unsigned char>(R::LayerBytes, 0);
    unsigned calls = 0, saves = 0;
    unsigned char observedPractice = 0xff;
    int observedBegin = -1;
    bool refuse = false;
    bool throwing = false;

    void* data() { return bytes.data(); }
    unsigned char& at(size_t offset) { return bytes[offset]; }
    R::Snapshot set(unsigned char recording, unsigned char unknownA, unsigned char practice,
                    unsigned char mode, uint32_t game) {
        at(R::OffRecording) = recording;
        at(R::OffUnknownA) = unknownA;
        at(R::OffPractice) = practice;
        at(R::OffMode) = mode;
        std::memcpy(&bytes[R::OffGame], &game, sizeof(game));
        return R::Read(data());
    }
};

// Reproduces the two verified early returns and the request-flag write.
void FakeInvoke(void* layer, int begin, void* context) {
    auto* fake = static_cast<FakeLayer*>(context);
    ++fake->calls;
    auto* p = static_cast<unsigned char*>(layer);
    fake->observedPractice = p[R::OffPractice];
    fake->observedBegin = begin;
    if (fake->throwing) throw 1;
    if (fake->refuse) return;
    if (p[R::OffUnknownA]) return;
    if (p[R::OffPractice]) return;
    p[R::OffRecording] = static_cast<unsigned char>(begin ? 1 : 0);
}

void FakeSave(void* layer, void* context) {
    auto* fake = static_cast<FakeLayer*>(context);
    ++fake->saves;
    auto* p = static_cast<unsigned char*>(layer);
    uint32_t game = 0;
    std::memcpy(&game, p + R::OffGame, sizeof(game));
    if (!game || !p[R::OffRecording]) return;
    // The real 0x5a35fb builds "Record/%u"; the test only counts the request
    // because a file is outside this module's proof boundary.
}

R::Gate Gate(bool practice = true, bool adventure = true, bool inGame = true,
             unsigned char playing = 0, bool supported = true) {
    R::Gate gate;
    gate.supported = supported;
    gate.practice = practice;
    gate.adventure = adventure;
    gate.inGame = inGame;
    gate.playing = playing;
    return gate;
}

std::vector<unsigned char> ReadFileBytes(const wchar_t* path) {
    std::vector<unsigned char> data;
    HANDLE file = CreateFileW(path, GENERIC_READ, FILE_SHARE_READ, nullptr, OPEN_EXISTING, 0, nullptr);
    if (file == INVALID_HANDLE_VALUE) return data;
    LARGE_INTEGER size{};
    if (GetFileSizeEx(file, &size) && size.QuadPart > 0 && size.QuadPart < (64LL << 20))
        data.resize(static_cast<size_t>(size.QuadPart));
    DWORD read = 0;
    if (data.empty() || !ReadFile(file, data.data(), static_cast<DWORD>(data.size()), &read, nullptr) ||
        read != data.size())
        data.clear();
    CloseHandle(file);
    return data;
}

unsigned CountCallsToList(const unsigned char* image, size_t size, uint32_t base, uint32_t target,
                          std::vector<uint32_t>& callers) {
    for (size_t i = 0; i + 5 <= size; ++i) {
        if (image[i] != 0xE8) continue;
        int32_t rel = 0;
        std::memcpy(&rel, image + i + 1, sizeof(rel));
        const uint32_t next = base + static_cast<uint32_t>(i) + 5;
        if (next + static_cast<uint32_t>(rel) == target) callers.push_back(base + static_cast<uint32_t>(i));
    }
    return static_cast<unsigned>(callers.size());
}
}  // namespace

int main() {
    Need(R::Layer() == reinterpret_cast<void*>(0x806a78),
         "clientLayer is the fixed object address, not its vtable pointer");
    int argc = 0;
    LPWSTR* argv = CommandLineToArgvW(GetCommandLineW(), &argc);
    if (!argv || argc != 2) {
        std::printf("usage: practice_native_record_test <Client.exe>\n");
        return 2;
    }
    // Wide argv: the client directory contains non-ASCII characters.
    wchar_t path[32768];
    wcsncpy(path, argv[1], 32767);
    path[32767] = 0;

    // --- real image: instruction window and audited call graph ------------
    const std::vector<unsigned char> image = ReadFileBytes(path);
    Need(!image.empty(), "Client.exe readable");
    constexpr uint32_t kBase = 0x400000;
    if (!image.empty()) {
        Need(R::MatchesEntryWindow(image.data(), image.size(), kBase, 0x5a4069),
             "0x5a4069 window matches the audited bytes");
        std::vector<uint32_t> entryCallers, saveCallers;
        CountCallsToList(image.data(), image.size(), kBase, 0x5a4069, entryCallers);
        CountCallsToList(image.data(), image.size(), kBase, 0x5a35fb, saveCallers);
        Need(entryCallers.size() == 2, "exactly two callers of the entry");
        Need(entryCallers.size() == 2 && entryCallers[0] == 0x534092 && entryCallers[1] == 0x5340c2,
             "entry callers are the begin/stop thunks");
        Need(saveCallers.size() == 2, "exactly two callers of the save path");
        Need(saveCallers.size() == 2 && saveCallers[0] == 0x5a4092 && saveCallers[1] == 0x876a41,
             "save callers are the ended-game branch and 0x876a41");
        // Stop touches only the request flag: no E8 to 0x5a35fb inside the
        // parameter-0 branch 0x5a40a5..0x5a40b0.
        bool saveInStop = false;
        for (uint32_t va = 0x5a40a5; va < 0x5a40b0; ++va) {
            for (uint32_t caller : saveCallers)
                if (caller == va) saveInStop = true;
        }
        Need(!saveInStop, "stop branch never calls the save path");
        std::vector<unsigned char> damaged(image.begin(), image.begin() + 0x5a4069 - kBase + 0x49);
        damaged[0x5a4072 - kBase] ^= 0xff;
        Need(!R::MatchesEntryWindow(damaged.data(), damaged.size(), kBase, 0x5a4069),
             "a changed byte is refused");
    }

    // --- adapter logic with the verified entry semantics ------------------
    FakeLayer fake;
    R::Snapshot before = fake.set(0, 0, 1, 0, 0x1000);
    R::Snapshot after;

    // Practice is refused by the raw entry, so the adapter must scope-borrow it.
    void* layer = fake.data();
    Need(R::Request(layer, Gate(), 1, &FakeInvoke, after, &fake) == R::Result::Ok,
         "begin request applied under the scope guard");
    Need(after.recording == 1, "readback shows the begin request");
    Need(fake.observedPractice == 0, "native call saw the practice byte cleared");
    Need(R::Read(layer).practice == 1, "practice byte restored after the call");
    Need(R::Read(layer).SameAs(before) == false, "only the request flag changed");

    Need(R::Request(layer, Gate(), 0, &FakeInvoke, after, &fake) == R::Result::Ok,
         "stop request applied");
    Need(after.recording == 0, "readback shows the stop request");
    Need(R::Read(layer).practice == 1, "practice byte restored after stop");

    // Gate refusals never call the native entry and never touch the byte.
    const unsigned callsBefore = fake.calls;
    fake.set(0, 0, 0, 0, 0x1000);
    Need(R::Request(layer, Gate(false, true, true), 1, &FakeInvoke, after, &fake) == R::Result::NotPractice,
         "non-practice gate refused");
    Need(fake.calls == callsBefore, "no native call when not practice");
    fake.set(0, 0, 1, 0, 0x1000);
    Need(R::Request(layer, Gate(true, false, true), 1, &FakeInvoke, after, &fake) == R::Result::NotAdventure,
         "non-adventure refusal");
    Need(R::Request(layer, Gate(true, true, false), 1, &FakeInvoke, after, &fake) == R::Result::NotInGame,
         "lobby refusal");
    Need(R::Request(layer, Gate(true, true, true, 1), 1, &FakeInvoke, after, &fake) == R::Result::PlaybackActive,
         "replay-active refusal");
    Need(R::Request(layer, Gate(true, true, true, 0, false), 1, &FakeInvoke, after, &fake) == R::Result::Unsupported,
         "unsupported client refusal");
    Need(R::Read(layer).practice == 1, "refusals leave the practice byte alone");
    Need(fake.calls == callsBefore, "refusals never reach the native entry");

    // 0x56eef (unknown flag) blocks the entry; the adapter must not clear it.
    fake.set(0, 1, 1, 0, 0x1000);
    Need(R::Request(layer, Gate(), 1, &FakeInvoke, after, &fake) == R::Result::PlaybackActive,
         "unknown flag blocks the request");
    Need(R::Read(layer).unknownA == 1, "unknown flag untouched");

    // A native early return must be reported, not assumed.
    fake.set(0, 0, 1, 0, 0x1000);
    fake.refuse = true;
    Need(R::Request(layer, Gate(), 1, &FakeInvoke, after, &fake) == R::Result::RefusedByNative,
         "native early return reported");
    Need(after.recording == 0, "no phantom recording state");
    Need(R::Read(layer).practice == 1, "practice byte restored after refusal");
    fake.refuse = false;

    // An exception still restores the byte (the guard is the only writer).
    fake.set(0, 0, 1, 0, 0x1000);
    fake.throwing = true;
    Need(R::Request(layer, Gate(), 1, &FakeInvoke, after, &fake) == R::Result::RefusedByNative,
         "throwing native call reported");
    Need(R::Read(layer).practice == 1, "practice byte restored after exception");
    fake.throwing = false;

    // Invalid inputs.
    Need(R::Request(nullptr, Gate(), 1, &FakeInvoke, after) == R::Result::InvalidLayer,
         "null layer refused");
    Need(R::Request(layer, Gate(), 1, nullptr, after) == R::Result::InvalidLayer,
         "null invoke refused");

    // Save is separate: never implied by a stop, needs an active game + begin.
    fake.set(0, 0, 1, 0, 0x1000);
    Need(R::SaveNow(layer, Gate(), &FakeSave, after, &fake) == R::Result::SaveNotPossible,
         "save refused without a begin request");
    fake.set(1, 0, 1, 0, 0);
    Need(R::SaveNow(layer, Gate(), &FakeSave, after, &fake) == R::Result::SaveNotPossible,
         "save refused without an active game");
    fake.set(1, 0, 1, 2, 0x1000);
    const unsigned savesBefore = fake.saves;
    Need(R::SaveNow(layer, Gate(), &FakeSave, after, &fake) == R::Result::Ok, "save path reached");
    Need(fake.saves == savesBefore + 1, "save called once");
    Need(after.recording == 1, "save does not clear the request flag");
    R::Gate denied = Gate();
    denied.adventure = false;
    Need(R::SaveNow(layer, denied, &FakeSave, after, &fake) == R::Result::NotAdventure,
         "save honors the adventure gate");
    Need(fake.saves == savesBefore + 1, "denied save does not call the engine");

    // Snapshot field mapping is the verified offsets, not a copy of the layer.
    FakeLayer probe;
    probe.set(1, 0, 1, 2, 0xdeadbeef);
    const R::Snapshot snap = R::Read(probe.data());
    Need(snap.recording == 1 && snap.unknownA == 0 && snap.practice == 1 && snap.mode == 2 &&
             snap.game == 0xdeadbeef,
         "snapshot maps 0x56eec/0x56eef/0x56f04/0x56ebc/0x7d4");
    const uint32_t fullMode = 0x102;
    std::memcpy(&probe.bytes[R::OffMode], &fullMode, sizeof(fullMode));
    Need(R::Read(probe.data()).mode == fullMode, "mode preserves native DWORD width");

    std::printf(
        "{\"checks\":%u,\"failures\":%u,\"real_client_bytes_verified\":%s,"
        "\"game_loaded\":false,\"native_entry_called\":false,"
        "\"recording_proven\":false,\"file_produced\":false}\n",
        checks, failures, image.empty() ? "false" : "true");
    return failures ? 23 : 0;
}

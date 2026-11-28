#pragma once
#include <cstddef>
#include <cstdint>
#include <cstring>

// Save adapter around the native 0x5a35fb writer, for LOCAL practice adventure.
//
// This module has no native call of its own: the caller injects SaveInvoke (the
// real 0x5a35fb call lives in the Root-owned practice_native_record.cpp). What
// it adds is the safety gate and the byte-level signature check for the save
// entry, so a save is only requested when every precondition is readable.
//
// Verified window of 0x5a35fb (39 bytes, audited Client.exe):
//   55 8b ec 81 ec 94 00 00 00   push ebp / mov ebp,esp / sub esp,0x94
//   56 8b f1                     push esi / mov esi,ecx
//   8b 86 d4 07 00 00 85 c0      mov eax,[esi+0x7d4] / test eax,eax
//   0f 84 b6 00 00 00            je  -> return false (no game)
//   80 be ec 6e 05 00 00 00      cmp byte [esi+0x56eec],0
//   0f 84 a9 00 00 00            je  -> return false (recording was never requested)
// i.e. the native writer itself refuses without a game object and without the
// begin request flag. It does NOT check 0x56f04 here, and it does not check the
// game state; state==1 and the player/account preconditions below are caller
// gates supplied by features.cpp, not claims about 0x5a35fb.
//
// Output of this adapter is "requested". Whether a file appears, where
// ("Record/%u" relative to the client's working directory) and whether the
// bytes are the compressed QBV the loader reads back must be checked by the
// caller afterwards. This adapter asserts none of that.
namespace QqtPracticeNativeSave {

inline constexpr uintptr_t SaveVa = 0x5a35fb;
inline constexpr size_t OffGame = 0x7d4;         // game pointer checked by the writer
inline constexpr size_t OffRecording = 0x56eec;  // begin request flag
inline constexpr size_t OffPractice = 0x56f04;   // inPractice()
inline constexpr size_t OffState = 0x56ee0;      // caller gate: must be 1 (in game)
inline constexpr size_t OffContainer = 0x44e2c;  // recording container (phase 6)
inline constexpr size_t OffCount = 0xa08c;       // recorded entry count
inline constexpr size_t OffContainerState = 0x12090;

inline constexpr size_t SaveWindowBytes = 39;
inline constexpr unsigned char SaveImage[SaveWindowBytes] = {
    0x55, 0x8b, 0xec, 0x81, 0xec, 0x94, 0x00, 0x00, 0x00, 0x56, 0x8b, 0xf1, 0x8b,
    0x86, 0xd4, 0x07, 0x00, 0x00, 0x85, 0xc0, 0x0f, 0x84, 0xb6, 0x00, 0x00, 0x00,
    0x80, 0xbe, 0xec, 0x6e, 0x05, 0x00, 0x00, 0x0f, 0x84, 0xa9, 0x00, 0x00, 0x00};

struct Snapshot {
    uint32_t game = 0;
    uint32_t state = 0;
    unsigned char recording = 0;
    unsigned char practice = 0;
    uint32_t count = 0;            // recorded entries in the container
    uint32_t containerState = 0;   // 2/3 stops appending (phase 6)
    bool SameAs(const Snapshot& o) const {
        return game == o.game && state == o.state && recording == o.recording &&
               practice == o.practice && count == o.count && containerState == o.containerState;
    }
};

// Read-only. `layer` is the literal client object at 0x806a78 (not a pointer to
// it); the caller resolves it with reinterpret_cast<void*>(0x806a78).
inline Snapshot Read(const void* layer) {
    Snapshot s;
    if (!layer) return s;
    const auto* p = static_cast<const unsigned char*>(layer);
    std::memcpy(&s.game, p + OffGame, sizeof(s.game));
    std::memcpy(&s.state, p + OffState, sizeof(s.state));
    s.recording = p[OffRecording];
    s.practice = p[OffPractice];
    std::memcpy(&s.count, p + OffContainer + OffCount, sizeof(s.count));
    std::memcpy(&s.containerState, p + OffContainer + OffContainerState,
                sizeof(s.containerState));
    return s;
}

// Caller gates that the adapter cannot derive from bytes it has not audited:
// `practice`/`adventure` come from inPractice()/practiceAdventure, `local` from
// the offline entry, `playerReady`/`accountReady` from the existing verified
// player/account accessors in features.cpp. No invented struct offsets here.
struct Gate {
    bool supported = false;
    bool practice = false;
    bool adventure = false;
    bool local = false;
    bool playerReady = false;
    bool accountReady = false;
};

enum class Result {
    Requested = 0,   // native writer called; file NOT verified by this module
    Unsupported,
    NotPractice,
    NotAdventure,
    NotLocal,
    NotPlayer,
    NotAccount,
    NoGame,
    NotInGame,       // state != 1
    NotRecording,    // begin request was never delivered
    EmptyContainer,  // policy: refuse to write an empty recording
    InvalidLayer,
};
inline const char* ResultName(Result r) {
    switch (r) {
        case Result::Requested: return "requested";
        case Result::Unsupported: return "unsupported";
        case Result::NotPractice: return "not-practice";
        case Result::NotAdventure: return "not-adventure";
        case Result::NotLocal: return "not-local";
        case Result::NotPlayer: return "not-player";
        case Result::NotAccount: return "not-account";
        case Result::NoGame: return "no-game";
        case Result::NotInGame: return "not-in-game";
        case Result::NotRecording: return "not-recording";
        case Result::EmptyContainer: return "empty-container";
        case Result::InvalidLayer: return "invalid-layer";
    }
    return "unknown";
}

using SaveInvoke = void (*)(void* layer, void* context);

// Never writes the layer itself. Returns Requested only after the injected
// writer returned without throwing; it still proves nothing about the file.
inline Result Save(void* layer, const Gate& gate, SaveInvoke save, Snapshot& before,
                   Snapshot& after, void* context = nullptr) {
    before = Snapshot{};
    after = Snapshot{};
    if (!layer || !save) return Result::InvalidLayer;
    const Snapshot now = Read(layer);
    before = now;
    after = now;
    if (!gate.supported) return Result::Unsupported;
    if (!gate.practice || !now.practice) return Result::NotPractice;
    if (!gate.adventure) return Result::NotAdventure;
    if (!gate.local) return Result::NotLocal;
    if (!gate.playerReady) return Result::NotPlayer;
    if (!gate.accountReady) return Result::NotAccount;
    if (!now.game) return Result::NoGame;
    if (now.state != 1) return Result::NotInGame;
    if (!now.recording) return Result::NotRecording;
    if (!now.count) return Result::EmptyContainer;
    try {
        save(layer, context);
    } catch (...) {
        after = Read(layer);
        return Result::InvalidLayer;
    }
    after = Read(layer);
    return Result::Requested;
}

inline bool MatchesSaveWindow(const unsigned char* image, size_t size, uint32_t baseVa,
                              uint32_t saveVa = SaveVa) {
    if (!image || saveVa < baseVa) return false;
    const size_t offset = saveVa - baseVa;
    if (offset + SaveWindowBytes > size) return false;
    return std::memcmp(image + offset, SaveImage, SaveWindowBytes) == 0;
}
}  // namespace QqtPracticeNativeSave

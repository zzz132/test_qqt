#pragma once
#include <cstddef>
#include <cstdint>
#include <cstring>

// Native recording adapter for LOCAL adventure practice.
//
// Why this exists: the script entry BeginRecord/StopRecord ends in
// 0x5a4069(layer, 1|0), whose first two checks reject every call while
// clientLayer+0x56f04 != 0 - and that byte is exactly what inPractice() reads
// (native/qqt-features/features.cpp:143). Practice therefore cannot record
// through the registered entry at all. This adapter borrows that single byte
// for the duration of one native call and restores it immediately.
//
// Verified against 本地测试包-20261029\runtime\client-patched\Client.exe:
//   0x5a4069: 80 b9 ef 6e 05 00 00   cmpb $0, 0x56eef(%ecx)   ; nonzero -> ret 4
//   0x5a4072: 80 b9 04 6f 05 00 00   cmpb $0, 0x56f04(%ecx)   ; nonzero -> ret 4
//   0x5a407b: 8a 44 24 04            movb 0x4(%esp), %al      ; 1 = begin, 0 = stop
//   0x5a4081: 88 81 ec 6e 05 00      movb %al, 0x56eec(%ecx)  ; request flag
//   0x5a4089: 83 b9 bc 6e 05 00 02   cmpl $2, 0x56ebc(%ecx)   ; ended previous game
//   0x5a4092: e8 64 f5 ff ff         call 0x5a35fb            ; save path ("Record/%u")
// Callers of 0x5a4069 are exactly the two thunks 0x534092 (begin) and
// 0x5340c2 (stop); callers of 0x5a35fb are 0x5a4092 and 0x876a41 (the latter
// is outside the script entry and is the only other save trigger).
//
// What is proven: the entry refuses in practice, the guard byte, the request
// flag it writes, the message it prints, and that the entry itself never calls
// the save routine on stop. What is NOT proven: that the recorder actually
// samples a practice scene, that 0x5a35fb flushes to disk on this path, that
// monsters/bubbles are captured, and that the later recorder code does not
// re-read 0x56f04. So the adapter reports "requested", never "recorded", and
// its save helper reports "requested", never "saved". No replay claim follows
// from any of it.
namespace QqtPracticeNativeRecord {

// Client-side state used by this adapter. Offsets are from the verified bytes
// above; 0x7d4 is the current game pointer checked by 0x5a35fb.
inline constexpr size_t OffRecording = 0x56eec;  // request flag written by the entry
inline constexpr size_t OffUnknownA = 0x56eef;   // blocks the entry when nonzero
inline constexpr size_t OffPractice = 0x56f04;   // inPractice(); blocks the entry
inline constexpr size_t OffMode = 0x56ebc;       // == 2 selects the save branch
inline constexpr size_t OffGame = 0x7d4;
inline constexpr size_t LayerBytes = 0x58000;    // upper bound touched by this adapter

// The exact verified window at 0x5a4069. Verification reads the real image,
// so a different client build is refused instead of being poked at an address
// that no longer means the same thing.
inline constexpr size_t EntryBytes = 0x49;
inline constexpr unsigned char EntryImage[EntryBytes] = {
    0x80, 0xb9, 0xef, 0x6e, 0x05, 0x00, 0x00, 0x75, 0x3e, 0x80, 0xb9, 0x04, 0x6f, 0x05, 0x00,
    0x00, 0x75, 0x35, 0x8a, 0x44, 0x24, 0x04, 0x84, 0xc0, 0x88, 0x81, 0xec, 0x6e, 0x05, 0x00,
    0x74, 0x1c, 0x83, 0xb9, 0xbc, 0x6e, 0x05, 0x00, 0x02, 0x75, 0x0c, 0xe8, 0x64, 0xf5, 0xff,
    0xff, 0x68, 0x40, 0x23, 0x7f, 0x00, 0xeb, 0x0c, 0x68, 0xe4, 0x22, 0x7f, 0x00, 0xeb, 0x05,
    0x68, 0xc4, 0x22, 0x7f, 0x00, 0xe8, 0x28, 0x41, 0x02, 0x00, 0x59, 0xc2, 0x04};

struct Snapshot {
    unsigned char recording = 0;  // 0x56eec: 1 = begin request applied
    unsigned char unknownA = 0;   // 0x56eef: meaning unproven, blocks the entry
    unsigned char practice = 0;   // 0x56f04: inPractice()
    uint32_t mode = 0;            // native instruction compares all four bytes
    uint32_t game = 0;            // 0x7d4: current game pointer
    bool SameAs(const Snapshot& o) const {
        return recording == o.recording && unknownA == o.unknownA && practice == o.practice &&
               mode == o.mode && game == o.game;
    }
};

inline Snapshot Read(const void* layer) {
    Snapshot s;
    if (!layer) return s;
    const auto* p = static_cast<const unsigned char*>(layer);
    s.recording = p[OffRecording];
    s.unknownA = p[OffUnknownA];
    s.practice = p[OffPractice];
    std::memcpy(&s.mode, p + OffMode, sizeof(s.mode));
    std::memcpy(&s.game, p + OffGame, sizeof(s.game));
    return s;
}

// Only an active local practice-adventure game may be recorded. `supported`
// comes from the native feature gate; `adventure` from practiceAdventure;
// `playing` is the entry's own blocker (0x56eef) so a replay is never recorded
// over. No online/contest flag is consulted because no such path is allowed to
// reach this adapter at all.
struct Gate {
    bool supported = false;
    bool practice = false;
    bool adventure = false;
    bool inGame = false;
    unsigned char playing = 0;
};

enum class Result {
    Ok = 0,
    Unsupported,
    NotPractice,
    NotAdventure,
    NotInGame,
    PlaybackActive,
    RefusedByNative,   // the entry early-returned: request flag unchanged
    SaveNotPossible,   // no active game or no begin request
    InvalidLayer,
};
inline const char* ResultName(Result r) {
    switch (r) {
        case Result::Ok: return "ok";
        case Result::Unsupported: return "unsupported";
        case Result::NotPractice: return "not-practice";
        case Result::NotAdventure: return "not-adventure";
        case Result::NotInGame: return "not-in-game";
        case Result::PlaybackActive: return "playback-active";
        case Result::RefusedByNative: return "refused-by-native";
        case Result::SaveNotPossible: return "save-not-possible";
        case Result::InvalidLayer: return "invalid-layer";
    }
    return "unknown";
}

inline Result Check(const Gate& gate, const Snapshot& now) {
    if (!gate.supported) return Result::Unsupported;
    if (!gate.practice || !now.practice) return Result::NotPractice;
    if (!gate.adventure) return Result::NotAdventure;
    if (!gate.inGame || !now.game) return Result::NotInGame;
    if (gate.playing || now.unknownA) return Result::PlaybackActive;
    return Result::Ok;
}

// Injected native calls. Keeping the ABI (__thiscall on ecx) out of this
// header lets the adapter be tested without the game and keeps the single
// risky call in one translation unit.
using Invoke = void (*)(void* layer, int begin, void* context);
using SaveInvoke = void (*)(void* layer, void* context);

// Restores the practice byte even if the native call throws. This is the only
// place that writes 0x56f04; it is never left cleared across calls or threads.
class ScopeGuard {
public:
    ScopeGuard(void* layer, size_t offset) : layer_(static_cast<unsigned char*>(layer)), offset_(offset),
                                            saved_(layer ? layer_[offset] : 0) {}
    ~ScopeGuard() { Restore(); }
    ScopeGuard(const ScopeGuard&) = delete;
    ScopeGuard& operator=(const ScopeGuard&) = delete;
    void Clear() { if (layer_) layer_[offset_] = 0; }
    void Restore() { if (layer_ && !restored_) { layer_[offset_] = saved_; restored_ = true; } }

private:
    unsigned char* layer_;
    size_t offset_;
    unsigned char saved_;
    bool restored_ = false;
};

// begin == 1: request recording. begin == 0: request stop.
// Returns Ok only when the request flag actually changed to the requested
// value; that is readback, not proof of a file or of captured frames.
inline Result Request(void* layer, const Gate& gate, int begin, Invoke invoke, Snapshot& after,
                     void* context = nullptr) {
    after = Snapshot{};
    if (!layer || !invoke) return Result::InvalidLayer;
    const Snapshot before = Read(layer);
    after = before;
    const Result checked = Check(gate, before);
    if (checked != Result::Ok) return checked;
    try {
        ScopeGuard guard(layer, OffPractice);
        guard.Clear();
        invoke(layer, begin ? 1 : 0, context);
        guard.Restore();
    } catch (...) {
        after = Read(layer);
        return Result::RefusedByNative;
    }
    after = Read(layer);
    const bool applied = begin ? after.recording != 0 : after.recording == 0;
    if (!applied) return Result::RefusedByNative;
    return Result::Ok;
}

// Save is a separate decision: the entry never saves on stop. 0x5a35fb is the
// verified "Record/%u" path, and it needs an active game plus the begin flag.
// Even when it returns normally this adapter only reports "requested": the
// file, its flush and its QBV content must be checked outside this module.
inline Result SaveNow(void* layer, const Gate& gate, SaveInvoke save, Snapshot& after,
                     void* context = nullptr) {
    after = Snapshot{};
    if (!layer || !save) return Result::InvalidLayer;
    const Snapshot before = Read(layer);
    after = before;
    if (!before.game || !before.recording) return Result::SaveNotPossible;
    const Result checked = Check(gate, before);
    if (checked != Result::Ok) return checked;
    try {
        save(layer, context);
    } catch (...) {
        after = Read(layer);
        return Result::RefusedByNative;
    }
    after = Read(layer);
    return Result::Ok;
}

// --- Real-image verification (no game required) ---------------------------
// Count E8 rel32 calls to `targetVa` inside a mapped image. Used to prove the
// audited call graph still matches this binary before any address is used.
inline unsigned CountCalls(const unsigned char* image, size_t size, uint32_t baseVa, uint32_t targetVa) {
    unsigned count = 0;
    if (!image || size < 5) return 0;
    for (size_t i = 0; i + 5 <= size; ++i) {
        if (image[i] != 0xE8) continue;
        int32_t rel = 0;
        std::memcpy(&rel, image + i + 1, sizeof(rel));
        const uint32_t next = baseVa + static_cast<uint32_t>(i) + 5;
        if (next + static_cast<uint32_t>(rel) == targetVa) ++count;
    }
    return count;
}

inline bool MatchesEntryWindow(const unsigned char* image, size_t size, uint32_t baseVa,
                               uint32_t entryVa) {
    if (!image || entryVa < baseVa) return false;
    const size_t offset = entryVa - baseVa;
    if (offset + EntryBytes > size) return false;
    return std::memcmp(image + offset, EntryImage, EntryBytes) == 0;
}
void* Layer();
Result Begin(void* layer, const Gate& gate, Snapshot& after);
Result Stop(void* layer, const Gate& gate, Snapshot& after);
Result Save(void* layer, const Gate& gate, Snapshot& after);
bool VerifyLoadedImage(unsigned& entryCallers, unsigned& saveCallers);
}  // namespace QqtPracticeNativeRecord

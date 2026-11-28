#pragma once
#include <cstdint>
#include <cstring>

// Practice character restore at the real CSection level (module callback style).
//
// Evidence source (2026-11-05, QQTSection.dll sha256
// 5ff7f673ff20845e28d08c9086855feb4ae5a652de6fe053c6011720384c2a3a, static
// bytes only; see build/role-native-evidence-r3.md):
//   * practice begin RVA 0x1C6F2 / end RVA 0x1C5A7 both do
//     `mov esi,[ebp+8]; sub esi,0xBF30` and then address the practice object
//     as `[esi+0x1E6]`. GetObject / the engine interface pointer is therefore
//     `interface = practiceObject + 0xBF30`; the real CSection pointer that
//     owns role/id is `practiceObject = interface - 0xBF30`. Using
//     `interface + 0x1E6` would be wrong by 0xBF30.
//   * CSection slot A: id u32 @ +0x1A8, role u8 @ +0x1E6.
//     CSection slot B: id u32 @ +0x2588, role u8 @ +0x25C6.
//   * Native setter RVA 0x24D72 (`__thiscall`, `ret 8`):
//       ecx = real CSection, [esp+4] = id (u32), [esp+8] = role (u8)
//       if ([ecx+0x1A8] == id) [ecx+0x1E6] = role;
//       if ([ecx+0x2588] == id) [ecx+0x25C6] = role;
//     Only this setter (via the host callback) is used for writes. There is no
//     cloud character-select packet, no layer+0x23 byte and no profile
//     GetPlayerDetail field in this module.
//   * Constructor default role is 0x17 (23); it is a legal original value and
//     is snapshotted/restored verbatim, never replaced by a fixed role.
//
// Timing rules:
//   * Capture only in the first practice_setup call observed while the native
//     practice flag is clear, before the engine begin runs. Rebuilds inside
//     practice (next stage, checkpoint restore, QBV replay) keep inPractice()
//     true, so they never overwrite the snapshot.
//   * Restore only after the native practice flag clears, and only when the
//     current section identity (real CSection pointer + session) still equals
//     the snapshot identity. A stale pointer is never dereferenced; the
//     currentSection callback is the only source of the object.
//   * A slot is written back only if its current id still equals the snapshot
//     id AND its current role is still the practice role 8 (i.e. unchanged
//     since the engine wrote it). A slot the user changed to another role, or
//     whose id changed, is left untouched.
//   * Empty slot (id 0) is skipped. If both slots carry the same id but the
//     snapshotted roles differ, the whole restore is refused without writes.
namespace qqt_practice_section_role {
constexpr uint32_t kSlotAIdOffset = 0x1A8;
constexpr uint32_t kSlotARoleOffset = 0x1E6;
constexpr uint32_t kSlotBIdOffset = 0x2588;
constexpr uint32_t kSlotBRoleOffset = 0x25C6;
constexpr uint8_t kPracticeRole = 8;

// Host-provided callbacks. This module never calls GetObject itself and never
// emits inline assembly; the host binds:
//   currentSection -> real CSection object (interface - 0xBF30), or nullptr
//                     when the section is unloaded;
//   session        -> monotonic login/session generation of that section;
//   inPractice     -> native practice flag (clear == lobby/other modes);
//   setRole        -> wrapper over native SetRole @ RVA 0x24D72 with
//                     __thiscall semantics: (section, id, role), ret 8.
struct Callbacks {
    void* (*currentSection)();
    uint32_t (*session)();
    bool (*inPractice)();
    void (*setRole)(void* section, uint32_t id, unsigned char role);
};

struct Snapshot {
    bool armed;
    bool sawPractice;
    void* section;   // identity only; never dereferenced after unload
    uint32_t session;
    uint32_t idA;
    uint32_t idB;
    uint8_t roleA;
    uint8_t roleB;
};

enum Result : unsigned {
    kNoSnapshot = 1u << 0,
    kStaleIdentity = 1u << 1,
    kRefused = 1u << 2,
    kCaptured = 1u << 3,
    kRestoredA = 1u << 4,
    kRestoredB = 1u << 5,
};

namespace detail {
inline uint32_t LoadU32(const void* base, uint32_t offset) {
    uint32_t value = 0;
    std::memcpy(&value, static_cast<const unsigned char*>(base) + offset, sizeof(value));
    return value;
}
inline uint8_t LoadU8(const void* base, uint32_t offset) {
    uint8_t value = 0;
    std::memcpy(&value, static_cast<const unsigned char*>(base) + offset, sizeof(value));
    return value;
}
inline void Reset(Snapshot& s) {
    s.armed = false;
    s.sawPractice = false;
    s.section = nullptr;
    s.session = 0;
    s.idA = s.idB = 0;
    s.roleA = s.roleB = 0;
}
inline void Capture(Snapshot& s, void* section, uint32_t session) {
    Reset(s);
    s.section = section;
    s.session = session;
    if (!section) return;
    s.idA = LoadU32(section, kSlotAIdOffset);
    s.roleA = LoadU8(section, kSlotARoleOffset);
    s.idB = LoadU32(section, kSlotBIdOffset);
    s.roleB = LoadU8(section, kSlotBRoleOffset);
    s.armed = true;
}
}  // namespace detail

inline void Reset(Snapshot& s) { detail::Reset(s); }

// Call at the very start of practice_setup, before the engine begin.
// Returns kCaptured only when a fresh pre-practice snapshot was taken.
// While inPractice() is true (next stage / checkpoint / replay rebuild) the
// existing snapshot is preserved, and a missing snapshot stays missing: the
// module then does nothing on exit because it never saw the lobby value.
inline unsigned BeforeSetup(Snapshot& s, const Callbacks& cb) {
    if (!cb.currentSection || !cb.inPractice) return 0;
    const bool practicing = cb.inPractice();
    if (practicing) {
        s.sawPractice = true;
        return 0;
    }
    if (s.armed) {
        if (s.section == cb.currentSection() &&
            (!cb.session || s.session == cb.session()))
            return 0;  // same identity already captured; keep it
        detail::Reset(s);  // section unloaded/reloaded: old pointer is dead
    }
    void* section = cb.currentSection();
    if (!section) return 0;
    detail::Capture(s, section, cb.session ? cb.session() : 0);
    return kCaptured;
}

// Restore after the native practice flag is clear. Safe to call repeatedly:
// the snapshot is disarmed on the first attempt (success, stale or refusal).
inline unsigned Restore(Snapshot& s, const Callbacks& cb) {
    if (!s.armed) return kNoSnapshot;
    if (!cb.currentSection || !cb.setRole) return kNoSnapshot;
    void* section = cb.currentSection();
    const uint32_t session = cb.session ? cb.session() : 0;
    if (!section || section != s.section || session != s.session) {
        detail::Reset(s);  // never touch a stale/unloaded object
        return kStaleIdentity;
    }
    if (cb.inPractice && cb.inPractice()) return 0;  // still practicing

    const uint32_t idA = s.idA;
    const uint32_t idB = s.idB;
    const uint8_t roleA = s.roleA;
    const uint8_t roleB = s.roleB;
    detail::Reset(s);

    if (idA != 0 && idB != 0 && idA == idB && roleA != roleB) return kRefused;

    unsigned result = 0;
    const uint8_t currentA = detail::LoadU8(section, kSlotARoleOffset);
    const uint8_t currentB = detail::LoadU8(section, kSlotBRoleOffset);

    if (idA != 0 && detail::LoadU32(section, kSlotAIdOffset) == idA &&
        currentA == kPracticeRole) {
        cb.setRole(section, idA, roleA);
        result |= kRestoredA;
    }
    const bool sameId = (idA != 0 && idA == idB && roleA == roleB);
    if (!sameId && idB != 0 && detail::LoadU32(section, kSlotBIdOffset) == idB &&
        currentB == kPracticeRole) {
        cb.setRole(section, idB, roleB);
        result |= kRestoredB;
    }
    // Same id in both slots: one setter call already wrote both role bytes.
    if (sameId && (result & kRestoredA)) result |= kRestoredB;
    return result;
}

// Optional passive exit detection for a frame/tick hook. Restores exactly on
// the true -> false edge of the native practice flag.
inline unsigned Poll(Snapshot& s, const Callbacks& cb, bool inPractice) {
    if (inPractice) {
        if (s.armed) s.sawPractice = true;
        return 0;
    }
    return s.sawPractice ? Restore(s, cb) : 0;
}
}  // namespace qqt_practice_section_role

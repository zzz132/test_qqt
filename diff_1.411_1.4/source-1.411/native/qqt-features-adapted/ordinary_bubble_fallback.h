#pragma once
#include <cstdint>
#ifndef QQT_BUBBLE_FALLBACK_TEST
#include <windows.h>
#else
bool qqtBubbleFallbackReadableFixture(const void*, unsigned);
#endif

// Ordinary secondary-client recovery only. Native range queries are read-only;
// all objects/records are collected before the original FA4 consumer deletes
// anything. No sender, authoritative hit message, reward or actor HP is invoked.
namespace qqt_bubble_fallback {
using Byte = unsigned char;
template<class T> inline T& at(void* p, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<Byte*>(p) + offset);
}
template<class T> inline T native(uintptr_t address) { return reinterpret_cast<T>(address); }
using Lookup = void* (__thiscall*)(void*, int, int);
using Range = unsigned short (__thiscall*)(void*, void*, int);
using Event = void (__thiscall*)(void*, int, void*);
using Destroyable = unsigned char (__thiscall*)(void*);
constexpr unsigned packetSize = 0x489, maxBombs = 64, maxBricks = 256, remembered = 4096;
inline bool ordinaryStyle(uint32_t style) {
    // FUN_005DF3D1 keeps the complete equipped appearance at object+4.
    // Normal player appearances (including default 0xF20C7FFF) are not
    // one-byte geometry IDs. FUN_005D434C compares the full value for its
    // special 13/14 paths, and only truncates when writing the FA4 record.
    // The FA4 consumer also reserves wire types 13/14 for different capacity
    // accounting, so their full-width aliases must retain native authority.
    const unsigned wireStyle = style & 255;
    return wireStyle != 13 && wireStyle != 14 &&
        (style <= 255 || (style & 0xffff0000U) == 0xf20c0000U);
}
struct Key { uint32_t time; uint16_t owner; Byte row, column; };
enum class SeenPhase : Byte { Retired, Reserved, Uncertain };
struct Seen { Key key; SeenPhase phase; };
struct Pending { Key key; uint32_t observed; bool active; };
constexpr unsigned pendingCapacity = 256;
static Seen seen[remembered];
static unsigned seenCount;
static Pending pending[pendingCapacity];
static unsigned pendingCount;
static void* scene;
static void* gridHead;
static void* localActor;
static void* arbitrator;
static uint32_t mapId, sceneTick;
static uint64_t contextRevision;
static bool delivering;
inline bool equal(const Key& a, const Key& b) {
    return a.time == b.time && a.owner == b.owner && a.row == b.row && a.column == b.column;
}
inline Key objectKey(void* object) {
    return {at<uint32_t>(object, 0x24), at<uint16_t>(object, 0x1c),
        static_cast<Byte>(at<uint16_t>(object, 0x28)), static_cast<Byte>(at<uint16_t>(object, 0x2a))};
}
inline Key recordKey(const Byte* record) {
    auto* p = const_cast<Byte*>(record);
    return {at<uint32_t>(p, 2), at<uint16_t>(p, 0), record[7], record[8]};
}
inline Seen* seenFor(const Key& key) {
    for (unsigned i = 0; i < seenCount; ++i) if (equal(seen[i].key, key)) return &seen[i];
    return nullptr;
}
inline bool known(const Key& key) {
    return seenFor(key) != nullptr;
}
inline void resetPending() {
    for (auto& entry : pending) entry.active = false;
    pendingCount = 0;
}
inline void releaseReservation(const Key& key) {
    for (unsigned i = 0; i < seenCount; ++i) if (equal(seen[i].key, key)) {
        seen[i] = seen[--seenCount]; return;
    }
}
inline void resetContext() {
    scene = nullptr; seenCount = 0; resetPending();
    if (!++contextRevision) ++contextRevision;
}
// Called only after the existing native rule factory successfully constructs
// a scene. Clear immediately even when allocation, clock and map are reused.
// game+0x10 is mutable native RNG state, never a construction identity.
inline void sceneConstructed(void* game) {
    if (!game) return;
    resetContext();
}
inline void cancelPending(const Key& key) {
    for (auto& entry : pending) if (entry.active && equal(entry.key, key)) {
        entry.active = false; --pendingCount;
    }
}
inline bool context(void* receiver) {
    void* game = receiver ? at<void*>(receiver, 4) : nullptr;
    if (!game || game != *reinterpret_cast<void**>(0x80724c)) {
        resetContext(); return false;
    }
    void* head = at<void*>(game, 0x2258);
    const uint32_t map = *reinterpret_cast<uint32_t*>(0x806a8a);
    const uint32_t tick = at<uint32_t>(game, 0x4b48);
    void* local = at<void*>(game, 0x4b34);
    void* host = at<void*>(game, 0x4b40);
    if (game != scene || head != gridHead || map != mapId ||
        local != localActor || static_cast<int32_t>(tick-sceneTick) < 0) {
        resetContext();
    }
    // An arbitrator handoff does not reconstruct the live grid. Forgetting
    // its pending keys here strands bubbles whose FA3 has already been
    // consumed: there is no second placement to arm their fallback again.
    // Keep both the original deadline and retired identities across this
    // role change; native object presence still decides consumption.
    scene = game; gridHead = head; mapId = map; sceneTick = tick;
    localActor = local; arbitrator = host;
    if (!head) resetPending();
    return head != nullptr;
}
inline bool peerContext(void* game, bool enabled) {
    // Compare the current scene before dereferencing a departed game pointer.
    if (!enabled) { resetPending(); return false; }
    if (!game || game != *reinterpret_cast<void**>(0x80724c)) { resetContext(); return false; }
    Byte receiver[8] = {};
    at<void*>(receiver, 4) = game;
    if (!context(receiver)) return false;
    void* rule = at<void*>(game, 0x4ea4);
    // While native authority belongs to us (or is being rebound), native
    // timers own delivery. Pause peer recovery without losing live keys.
    if (localActor && (!arbitrator || localActor == arbitrator)) return false;
    if (!localActor || at<int>(game, 8) != 1 || !rule || at<uintptr_t>(rule, 0) != 0x7a429c) {
        resetPending(); return false;
    }
    return true;
}
// FUN_006084BF only tests AL from this existence call. It would otherwise
// recreate a retired bubble from a late FA3, because the native query searches
// live objects only. Its receive path does not increment occupied capacity.
inline unsigned char __fastcall placementExists(void* container, void*, int row, int column,
                                                int owner, uint32_t time) {
    Byte receiver[8] = {};
    at<void*>(receiver, 4) = static_cast<Byte*>(container)-0x2250;
    const Key key{time, static_cast<uint16_t>(owner), static_cast<Byte>(row), static_cast<Byte>(column)};
    if (context(receiver) && known(key)) return 1;
    using Exists = unsigned char (__thiscall*)(void*, int, int, int, uint32_t);
    return native<Exists>(0x5d3d74)(container, row, column, owner, time);
}
inline bool validList(void** first, void** last) {
    const uintptr_t begin = reinterpret_cast<uintptr_t>(first), end = reinterpret_cast<uintptr_t>(last);
    return (!begin == !end) && !(begin & 3) && !(end & 3) && end >= begin &&
        end-begin <= sizeof(void*)*maxBombs;
}
inline bool pendingKey(const Key& key) {
    for (const auto& entry : pending) if (entry.active && equal(entry.key, key)) return true;
    return false;
}
inline bool readable(const void* address, unsigned length) {
#ifdef QQT_BUBBLE_FALLBACK_TEST
    return qqtBubbleFallbackReadableFixture(address, length);
#else
    uintptr_t begin = reinterpret_cast<uintptr_t>(address), end = begin + length;
    if (!begin || !length || end < begin) return false;
    while (begin < end) {
        MEMORY_BASIC_INFORMATION info = {};
        if (!VirtualQuery(reinterpret_cast<const void*>(begin), &info, sizeof(info)) ||
            info.State != MEM_COMMIT || (info.Protect & (PAGE_GUARD | PAGE_NOACCESS))) return false;
        const DWORD access = info.Protect & 0xff;
        if (access != PAGE_READONLY && access != PAGE_READWRITE && access != PAGE_WRITECOPY &&
            access != PAGE_EXECUTE_READ && access != PAGE_EXECUTE_READWRITE && access != PAGE_EXECUTE_WRITECOPY) return false;
        const uintptr_t next = reinterpret_cast<uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (next <= begin) return false;
        begin = next;
    }
    return true;
#endif
}
enum class Presence : Byte { Unknown, Present, Absent };
// An unavailable list cannot distinguish a consumed object from one that is
// still live. Keep the native-attempt fact until this query can resolve it.
inline Presence probeBubble(void* game, const Key& wanted, void** object = nullptr) {
    void* list = native<Lookup>(0x5d3bd3)(static_cast<Byte*>(game)+0x2250, wanted.row, wanted.column);
    if (!readable(list, 12)) return Presence::Unknown;
    auto** first = at<void**>(list, 4);
    auto** last = at<void**>(list, 8);
    if (!validList(first, last)) return Presence::Unknown;
    if (first != last && !readable(first, static_cast<unsigned>(
            reinterpret_cast<uintptr_t>(last)-reinterpret_cast<uintptr_t>(first)))) return Presence::Unknown;
    bool unknown = false;
    for (auto** it = first; it != last; ++it) {
        const uintptr_t address = reinterpret_cast<uintptr_t>(*it);
        if (!address) continue;
        if (address > UINTPTR_MAX-0x2c || !readable(reinterpret_cast<void*>(address+0x1c), 0x10)) {
            unknown = true; continue;
        }
        if (equal(objectKey(*it), wanted)) {
            if (object) *object = *it;
            return Presence::Present;
        }
    }
    return unknown ? Presence::Unknown : Presence::Absent;
}
inline bool unchangedContext(void* receiver, void* oldScene, uint64_t revision) {
    return contextRevision == revision && scene == oldScene && readable(receiver, 8) &&
        readable(static_cast<Byte*>(oldScene)+0x2258, 4) &&
        readable(static_cast<Byte*>(oldScene)+0x4b34, 0x18) && context(receiver) &&
        contextRevision == revision && scene == oldScene;
}
struct Brick { uint16_t kind; Byte row, column, layer; };
struct Build {
    void* game;
    void* bombs[maxBombs];
    Byte records[maxBombs][13];
    Brick bricks[maxBricks];
    unsigned count = 0, brickCount = 0;
    bool addBomb(void* object) {
        if (!object) return true;
        for (unsigned i = 0; i < count; ++i) if (bombs[i] == object) return true;
        // These two native special shapes do not use four ordinary rays.
        const unsigned style = at<uint32_t>(object, 4);
        if (count == maxBombs || !ordinaryStyle(style) ||
            at<uint16_t>(object, 0x28) > 255 || at<uint16_t>(object, 0x2a) > 255) return false;
        bombs[count++] = object;
        return true;
    }
    bool cell(int row, int column) {
        void* list = native<Lookup>(0x5d3bd3)(static_cast<Byte*>(game)+0x2250, row, column);
        if (list) {
            auto** first = at<void**>(list, 4);
            auto** last = at<void**>(list, 8);
            if (!validList(first, last)) return false;
            for (auto** it = first; it != last; ++it) if (!addBomb(*it)) return false;
        }
        const unsigned layers[2] = {0x213c, 0x2188};
        for (unsigned layer : layers) {
            void* brick = native<Lookup>(0x5d865c)(static_cast<Byte*>(game)+layer, row, column);
            if (!brick) continue;
            auto** table = at<void**>(brick, 0);
            if (!reinterpret_cast<Destroyable>(table[0x34/4])(brick)) continue;
            const Brick value{at<uint16_t>(brick, 4), static_cast<Byte>(row), static_cast<Byte>(column), static_cast<Byte>(layer == 0x2188)};
            bool duplicate = false;
            for (unsigned i = 0; i < brickCount; ++i)
                if (bricks[i].kind == value.kind && bricks[i].row == value.row && bricks[i].column == value.column && bricks[i].layer == value.layer)
                    duplicate = true;
            if (!duplicate) {
                if (brickCount == maxBricks) return false;
                bricks[brickCount++] = value;
            }
        }
        return true;
    }
    bool collect(void* first) {
        if (!addBomb(first)) return false;
        for (unsigned i = 0; i < count; ++i) {
            void* object = bombs[i];
            const Key key = objectKey(object);
            Byte* r = records[i];
            at<uint16_t>(r, 0) = key.owner; at<uint32_t>(r, 2) = key.time;
            r[6] = static_cast<Byte>(at<uint32_t>(object, 4));
            r[7] = key.row; r[8] = key.column;
            // Exact order and subtraction/addition from FUN_005D434C.
            const int direction[4] = {1, 3, 2, 0};
            for (unsigned d = 0; d < 4; ++d) {
                const unsigned distance = native<Range>(0x5d476f)(static_cast<Byte*>(game)+0x2250, object, direction[d]);
                const int origin = d < 2 ? key.row : key.column;
                const int end = origin + ((d & 1) ? static_cast<int>(distance) : -static_cast<int>(distance));
                if (end < 0 || end > 255) return false;
                r[9+d] = static_cast<Byte>(end);
            }
            if (!cell(key.row, key.column)) return false;
            for (int row = r[9]; row <= r[10]; ++row)
                if (row != key.row && !cell(row, key.column)) return false;
            for (int col = r[11]; col <= r[12]; ++col)
                if (col != key.column && !cell(key.row, col)) return false;
        }
        unsigned needed = 0;
        for (unsigned i = 0; i < count; ++i) {
            const Key key = recordKey(records[i]);
            bool duplicate = known(key);
            for (unsigned j = 0; !duplicate && j < i; ++j)
                duplicate = equal(recordKey(records[j]), key);
            if (!duplicate) ++needed;
        }
        return seenCount <= remembered && needed <= remembered-seenCount;
    }
};
inline void clear(Byte* p, unsigned n) { for (unsigned i = 0; i < n; ++i) p[i] = 0; }
inline void copy(Byte* to, const Byte* from, unsigned n) { for (unsigned i = 0; i < n; ++i) to[i] = from[i]; }
// Observe only a successful ordinary placement, after the native grid update.
// A peer's ClientTime is an identity, not this client's timeout clock.
inline bool placed(void* game, void* object, bool enabled, uint32_t now) {
    if (!peerContext(game, enabled) || !object) return false;
    const Key key = objectKey(object);
    const unsigned style = at<uint32_t>(object, 4);
    if (key.owner == at<uint16_t>(localActor, 0x328) || key.owner >= 20000 ||
        !ordinaryStyle(style) ||
        at<uint16_t>(object, 0x28) > 255 || at<uint16_t>(object, 0x2a) > 255 || known(key)) return false;
    void* list = native<Lookup>(0x5d3bd3)(static_cast<Byte*>(game)+0x2250, key.row, key.column);
    if (!list) return false;
    auto** first = at<void**>(list, 4);
    auto** last = at<void**>(list, 8);
    if (!validList(first, last)) return false;
    bool present = false;
    for (auto** it = first; it != last; ++it) if (*it == object) present = true;
    if (!present) return false;
    for (const auto& entry : pending) if (entry.active && equal(entry.key, key)) return true;
    for (auto& entry : pending) if (!entry.active) {
        entry = {key, now, true}; ++pendingCount; return true;
    }
    return false; // Never replace another live peer's timer on overflow.
}
// FA3 inserts the bubble only after SetPosition returns (0x60860c). Observe
// after the full native receiver, not inside its earlier placement call.
inline bool received(void* receiver, int schema, void* data, bool enabled, uint32_t now) {
    if (!receiver || schema != 0xfa3 || !data) return false;
    void* game = at<void*>(receiver, 4);
    if (!peerContext(game, enabled)) return false;
    const auto* bytes = static_cast<const Byte*>(data);
    const Key key{at<uint32_t>(data, 2), at<uint16_t>(data, 0), bytes[10], bytes[11]};
    if (key.owner == at<uint16_t>(localActor, 0x328) || key.owner >= 20000 || known(key)) return false;
    void* list = native<Lookup>(0x5d3bd3)(static_cast<Byte*>(game)+0x2250, key.row, key.column);
    if (!list) return false;
    auto** first = at<void**>(list, 4);
    auto** last = at<void**>(list, 8);
    if (!validList(first, last)) return false;
    for (auto** it = first; it != last; ++it)
        if (*it && equal(objectKey(*it), key)) return placed(game, *it, enabled, now);
    return false;
}
// Return the timer's next state: 0 gone/invalid, 1 retry without deleting any
// object, 2 delivered. The installer atomically changes its post-call store.
inline uint32_t deliver(void* receiver, int schema, void* data, bool peer) {
    if (delivering || schema != 0xfa4 || !data || !context(receiver)) return 0;
    void* local = at<void*>(scene, 0x4b34);
    if (!local || local == at<void*>(scene, 0x4b40)) return 0;
    const Key wanted = recordKey(static_cast<Byte*>(data)+7);
    if ((!peer && wanted.owner != at<uint16_t>(local, 0x328)) ||
        (peer && (wanted.owner == at<uint16_t>(local, 0x328) || wanted.owner >= 20000))) return 0;
    void* first = nullptr;
    const Presence before = probeBubble(scene, wanted, &first);
    if (before == Presence::Unknown) return 1;
    if (before == Presence::Absent) {
        if (Seen* entry = seenFor(wanted)) entry->phase = SeenPhase::Retired;
        return 0;
    }
    Build build; build.game = scene;
    if (!build.collect(first)) return 1;
    void* const oldScene = scene;
    const uint64_t revision = contextRevision;
    // Reserve identities during the native call to guard reentrant delivery.
    // Commit only confirmed removals afterwards; unconsumed peers retain their
    // original deadline and only this call's new reservations are rolled back.
    bool reserved[maxBombs] = {};
    bool locked[maxBombs] = {};
    for (unsigned i = 0; i < build.count; ++i) {
        const Key key = recordKey(build.records[i]);
        Seen* entry = seenFor(key);
        if (!entry) {
            seen[seenCount++] = {key, SeenPhase::Reserved}; reserved[i] = locked[i] = true;
        } else if (entry->phase == SeenPhase::Uncertain) {
            entry->phase = SeenPhase::Reserved; locked[i] = true;
        }
    }
    Byte packet[packetSize]; clear(packet, packetSize);
    packet[6] = static_cast<Byte>(build.count);
    for (unsigned i = 0; i < build.count; ++i) copy(packet+7+13*i, build.records[i], 13);
    delivering = true;
    unsigned offset = 0;
    do {
        const unsigned amount = build.brickCount-offset > 32 ? 32 : build.brickCount-offset;
        packet[0x347] = static_cast<Byte>(amount);
        for (unsigned i = 0; i < amount; ++i) {
            const Brick& b = build.bricks[offset+i];
            at<uint16_t>(packet, 0x348+4*i) = b.kind;
            packet[0x34a+4*i] = b.row; packet[0x34b+4*i] = b.column;
        }
        native<Event>(0x606f28)(receiver, schema, packet);
        packet[6] = 0; offset += amount;
    } while (offset < build.brickCount);
    delivering = false;
    if (!unchangedContext(receiver, oldScene, revision)) return 1;
    bool rootGone = false;
    for (unsigned i = 0; i < build.count; ++i) {
        const Key key = recordKey(build.records[i]);
        const Presence presence = probeBubble(oldScene, key);
        const bool gone = presence == Presence::Absent;
        if (gone) {
            if (Seen* entry = seenFor(key)) entry->phase = SeenPhase::Retired;
            cancelPending(key);
        } else if (locked[i]) {
            Seen* entry = seenFor(key);
            // A reentrant authority may already have confirmed this identity.
            if (entry && entry->phase == SeenPhase::Reserved) {
                if (reserved[i] && presence == Presence::Present) releaseReservation(key);
                else entry->phase = SeenPhase::Uncertain;
            }
        }
        if (!i) rootGone = gone;
    }
    return rootGone ? 2 : 1;
}
inline uint32_t __fastcall fallback(void* receiver, void*, int schema, void* data) {
    return deliver(receiver, schema, data, false);
}
inline void tick(void* game, bool enabled, uint32_t now) {
    if (delivering || !peerContext(game, enabled)) return;
    const uint64_t revision = contextRevision;
    Byte receiver[8] = {};
    at<void*>(receiver, 4) = game;
    for (auto& entry : pending) {
        // A native callback can register another bubble after this tick sampled
        // now. Its negative age must not wrap into an immediate timeout.
        if (!entry.active || static_cast<int32_t>(now-entry.observed) < 4000) continue;
        const Key key = entry.key;
        Byte packet[packetSize]; clear(packet, packetSize); packet[6] = 1;
        at<uint16_t>(packet, 7) = key.owner; at<uint32_t>(packet, 9) = key.time;
        packet[14] = key.row; packet[15] = key.column;
        const uint32_t result = deliver(receiver, 0xfa4, packet, true);
        if (contextRevision != revision || scene != game) return;
        if (result != 1 && entry.active && equal(entry.key, key)) {
            entry.active = false; --pendingCount;
        }
    }
}
inline void authoritative(void* receiver, int schema, void* data) {
    if (schema != 0xfa4 || !data || !context(receiver)) {
        native<Event>(0x606f28)(receiver, schema, data); return;
    }
    const auto* input = static_cast<const Byte*>(data);
    if (input[6] > maxBombs) { native<Event>(0x606f28)(receiver, schema, data); return; }
    const unsigned inputCount = input[6];
    Key keys[maxBombs];
    for (unsigned i = 0; i < inputCount; ++i) keys[i] = recordKey(input+7+13*i);
    void* const oldScene = scene;
    const uint64_t revision = contextRevision;
    if (!seenCount) native<Event>(0x606f28)(receiver, schema, data);
    else {
        Byte packet[packetSize]; copy(packet, input, packetSize);
        unsigned count = 0;
        for (unsigned i = 0; i < inputCount; ++i) {
            const Byte* record = input+7+13*i;
            Seen* entry = seenFor(keys[i]);
            bool omit = entry != nullptr;
            if (entry && entry->phase == SeenPhase::Uncertain) {
                const Presence presence = probeBubble(oldScene, keys[i]);
                if (presence == Presence::Present) omit = false;
                else if (presence == Presence::Absent) entry->phase = SeenPhase::Retired;
            }
            if (!omit) copy(packet+7+13*count++, record, 13);
        }
        packet[6] = static_cast<Byte>(count);
        native<Event>(0x606f28)(receiver, schema, packet);
    }
    // A native callback may construct another scene at the same address, or
    // observe another context and return. Never cancel its newly armed timers.
    if (!unchangedContext(receiver, oldScene, revision)) return;
    for (unsigned i = 0; i < inputCount; ++i) {
        Seen* entry = seenFor(keys[i]);
        if ((pendingKey(keys[i]) || (entry && entry->phase == SeenPhase::Uncertain)) &&
            probeBubble(oldScene, keys[i]) == Presence::Absent) {
            if (entry) entry->phase = SeenPhase::Retired;
            cancelPending(keys[i]);
        }
    }
}
} // namespace qqt_bubble_fallback

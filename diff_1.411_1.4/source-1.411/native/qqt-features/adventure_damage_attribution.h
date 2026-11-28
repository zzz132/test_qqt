#pragma once
#include <windows.h>
#include <array>
#include <cstdio>
#include <cstdint>
#include <cstring>
#include <limits>
#include "../qqt-features-adapted/practice_latency_install.h"
#include "blast_wave.h"

// An observation candidate, not a reward authority. Nothing is recorded until
// an authenticated server arms one particular stage and its participant/NPC
// identities. No packet, HP, difficulty, animation or timing is changed here.
// A server must match each observation to its accepted FA3/FA4/10F4 ledger and
// independently pinned NPC maximum HP before using it for a damage reward.
namespace QqtAdventureDamage {
using Byte = unsigned char;
constexpr unsigned MaxOwners = 8, MaxContributors = 64, MaxFlames = 4096;
constexpr unsigned QueueCapacity = 256, MaxNPCs = 256, MaxCellFlames = 576;
constexpr std::uint16_t FirstNPC = 30300;
enum Fault : std::uint32_t {
    MissingLineage = 1, UnknownOwner = 2, FlameCapacity = 4,
    ContributorCapacity = 8, QueueFull = 16, BadHP = 32,
    HPGap = 64, SceneChanged = 128, RawOverflow = 256,
    BadVector = 512, AfterSeal = 1024, SequenceOverflow = 2048,
    BadIdentity = 4096, ServerRejected = 8192, UnknownThreat = 16384
};
struct Binding {
    char token[33]{};
    std::uint32_t gameID = 0, mapID = 0;
    std::uint16_t npcCount = 0, ownerCount = 0;
    std::uint16_t owners[MaxOwners]{};
    Byte version = 1;
};
struct Bomb {
    std::uint16_t owner = 0;
    std::uint32_t clientTime = 0;
    Byte style = 0, row = 0, column = 0;
    Byte rowMin = 0, rowMax = 0, columnMin = 0, columnMax = 0;
};
struct Contribution {
    Bomb bomb{};
    std::uint32_t rawPerFlame = 0;
    std::uint16_t multiplicity = 0;
};
struct Report {
    std::uint32_t sequence = 0, gameID = 0, mapID = 0, tick = 0;
    std::uint32_t fullRaw = 0, flags = 0;
    std::uint16_t victim = 0, x = 0, y = 0, before = 0, after = 0;
    std::uint16_t nativeRaw = 0, count = 0;
    Byte isAvatar = 0;
    Contribution contributors[MaxContributors]{};
    Byte version = 1;
    std::uint16_t threatPlayer = 0;
};
struct Share { std::uint16_t owner = 0, damage = 0; };
struct Footer {
    std::uint32_t lastSequence = 0, flags = 0, pending = 0;
    bool sealed = false;
};
inline bool Same(const Bomb& a, const Bomb& b) {
    return a.owner == b.owner && a.clientTime == b.clientTime && a.style == b.style &&
        a.row == b.row && a.column == b.column && a.rowMin == b.rowMin &&
        a.rowMax == b.rowMax && a.columnMin == b.columnMin && a.columnMax == b.columnMax;
}
inline bool Valid(const Binding& b) {
    if (!b.gameID || !b.mapID || !b.npcCount || b.npcCount > MaxNPCs ||
        !b.ownerCount || b.ownerCount > MaxOwners || b.token[32] ||
        (b.version != 1 && b.version != 2)) return false;
    for (unsigned i = 0; i < 32; ++i)
        if (!((b.token[i] >= '0' && b.token[i] <= '9') ||
              (b.token[i] >= 'a' && b.token[i] <= 'f'))) return false;
    for (unsigned i = 0; i < b.ownerCount; ++i) {
        if (!b.owners[i] || b.owners[i] >= 20000) return false;
        for (unsigned j = 0; j < i; ++j) if (b.owners[i] == b.owners[j]) return false;
    }
    return true;
}
inline bool Same(const Binding& a, const Binding& b) {
    if (std::memcmp(a.token, b.token, 33) || a.gameID != b.gameID || a.mapID != b.mapID ||
        a.npcCount != b.npcCount || a.ownerCount != b.ownerCount || a.version != b.version) return false;
    for (unsigned i = 0; i < a.ownerCount; ++i) if (a.owners[i] != b.owners[i]) return false;
    return true;
}
template<class T> inline T Read(const void* p, std::ptrdiff_t offset) {
    T value{};
    std::memcpy(&value, static_cast<const Byte*>(p) + offset, sizeof(value));
    return value;
}
inline Bomb DecodeBomb(const void* p) {
    const auto* b = static_cast<const Byte*>(p);
    return {Read<std::uint16_t>(b, 0), Read<std::uint32_t>(b, 2),
        b[6], b[7], b[8], b[9], b[10], b[11], b[12]};
}

class Ledger {
    struct Flame { std::uintptr_t pointer = 0; Bomb bomb{}; std::uint32_t raw = 0; };
    struct NPC { bool known = false; std::uint16_t after = 0; std::uint32_t tick = 0; };
    std::array<Flame, MaxFlames> flames{};
    std::array<Report, QueueCapacity> queue{};
    std::array<NPC, MaxNPCs> npcs{};
    unsigned head = 0, length = 0;
    std::uint32_t sequence = 0, faults = 0;
    Binding binding{};
    bool armed = false, sealed = false;
    static unsigned Hash(std::uintptr_t p) { return unsigned((p >> 3) ^ (p >> 15)) & (MaxFlames - 1); }
    const Flame* Find(std::uintptr_t p) const {
        if (p <= 1) return nullptr;
        unsigned index = Hash(p);
        for (unsigned i = 0; i < MaxFlames; ++i, index = (index + 1) & (MaxFlames - 1)) {
            if (!flames[index].pointer) return nullptr;
            if (flames[index].pointer == p) return &flames[index];
        }
        return nullptr;
    }
public:
    const Binding& Bound() const { return binding; }
    bool Armed() const { return armed; }
    bool Sealed() const { return sealed; }
    std::uint32_t Faults() const { return faults; }
    unsigned Pending() const { return length; }
    void Mark(std::uint32_t fault) { faults |= fault; }
    bool Owner(std::uint16_t id) const {
        for (unsigned i = 0; i < binding.ownerCount; ++i) if (binding.owners[i] == id) return true;
        return false;
    }
    bool Arm(const Binding& b) {
        if (!Valid(b)) return false;
        if (armed && Same(binding, b)) return !sealed;
        // An active token identifies one stage. It cannot reset a sealed queue
        // or edit an existing stage's roster/HP domain by reconfiguration.
        if (binding.token[0] && !std::memcmp(binding.token, b.token, 33)) return false;
        Stop(); binding = b; armed = true; return true;
    }
    void Stop() {
        // Do not materialize a second half-megabyte array on the x86 UI
        // thread's stack while resetting a fixed-capacity stage.
        std::memset(flames.data(), 0, sizeof(flames));
        std::memset(npcs.data(), 0, sizeof(npcs));
        std::memset(queue.data(), 0, sizeof(queue));
        binding = {}; head = length = 0; sequence = faults = 0;
        armed = sealed = false;
    }
    bool Add(std::uintptr_t p, const Bomb& bomb, std::uint32_t raw) {
        if (!armed) return false;
        if (sealed) return false; // An unused new flame is not a new NPC HP event.
        if (p <= 1) { Mark(BadIdentity); return false; }
        unsigned index = Hash(p), free = MaxFlames;
        for (unsigned i = 0; i < MaxFlames; ++i, index = (index + 1) & (MaxFlames - 1)) {
            const auto key = flames[index].pointer;
            if (key == p) { flames[index] = {p, bomb, raw}; return true; }
            if (key == 1 && free == MaxFlames) free = index;
            if (!key) { if (free == MaxFlames) free = index; break; }
        }
        if (free == MaxFlames) { Mark(FlameCapacity); return false; }
        flames[free] = {p, bomb, raw}; return true;
    }
    void Remove(std::uintptr_t p) {
        const auto* found = Find(p);
        if (found) flames[static_cast<unsigned>(found - flames.data())] = {1, {}, 0};
    }
    // Inputs are the original native HP record and the exact copied flame
    // vector used by its raw-damage loop; this never guesses from kills/host.
    bool Observe(Report report, const std::uintptr_t* pointers, const std::uint32_t* raw, unsigned count) {
        if (!armed) return false;
        if (sealed) { Mark(AfterSeal); return false; }
        if (report.gameID != binding.gameID || report.mapID != binding.mapID ||
            report.victim < FirstNPC || report.victim - FirstNPC >= binding.npcCount) {
            Mark(BadIdentity); return false;
        }
        if (!pointers || !raw || !count || count > MaxCellFlames) { Mark(BadVector); return false; }
        if (report.before > 32767 || report.after > report.before) { Mark(BadHP); return false; }
        report.version = binding.version;
        if (report.version == 2 && report.threatPlayer && !Owner(report.threatPlayer))
            report.flags |= UnknownThreat;
        report.count = 0; report.fullRaw = 0;
        for (unsigned i = 0; i < count; ++i) {
            if (std::numeric_limits<std::uint32_t>::max() - report.fullRaw < raw[i]) {
                Mark(RawOverflow); return false;
            }
            report.fullRaw += raw[i];
            if (!raw[i]) continue;
            const auto* flame = Find(pointers[i]);
            if (!flame || flame->raw != raw[i]) { report.flags |= MissingLineage; continue; }
            if (!Owner(flame->bomb.owner)) report.flags |= UnknownOwner;
            unsigned c = 0;
            while (c < report.count && !(Same(report.contributors[c].bomb, flame->bomb) &&
                report.contributors[c].rawPerFlame == raw[i])) ++c;
            if (c == report.count) {
                if (c == MaxContributors) { report.flags |= ContributorCapacity; continue; }
                report.contributors[report.count++] = {flame->bomb, raw[i], 0};
            }
            ++report.contributors[c].multiplicity;
        }
        if (report.fullRaw > 65535 || std::uint16_t(report.fullRaw) != report.nativeRaw)
            report.flags |= RawOverflow;
        auto& npc = npcs[report.victim - FirstNPC];
        if (npc.known && (npc.after != report.before || std::int32_t(report.tick - npc.tick) < 0))
            report.flags |= HPGap;
        npc = {true, report.after, report.tick};
        Mark(report.flags);
        if (length == QueueCapacity) { Mark(QueueFull); return false; }
        if (sequence == std::numeric_limits<std::uint32_t>::max()) { Mark(SequenceOverflow); return false; }
        report.sequence = ++sequence;
        queue[(head + length++) % QueueCapacity] = report;
        return true;
    }
    bool Peek(Report& report) const {
        if (!length) return false;
        report = queue[head]; return true;
    }
    bool Ack(std::uint32_t seq) {
        if (!length || queue[head].sequence != seq) return false;
        head = (head + 1) % QueueCapacity; --length; return true;
    }
    Footer Seal() { sealed = true; return Status(); }
    Footer Status() const { return {sequence, faults, length, sealed}; }
};

// Largest-remainder allocation of REAL HP loss after defence and overkill.
// Ties use numeric scene owner ID, never flame arrival/host order. The server
// must independently perform the same operation only on complete evidence.
inline unsigned Allocate(const Report& report, Share (&shares)[MaxOwners]) {
    if (report.flags || !report.fullRaw || report.after > report.before || report.count > MaxContributors)
        return 0;
    struct Weight { std::uint16_t owner = 0; std::uint64_t raw = 0, remainder = 0; bool awarded = false; };
    Weight weights[MaxOwners]{}; unsigned owners = 0;
    for (unsigned c = 0; c < report.count; ++c) {
        const auto& contribution = report.contributors[c];
        if (!contribution.bomb.owner || contribution.bomb.owner >= 20000 || !contribution.rawPerFlame ||
            !contribution.multiplicity) return 0;
        unsigned index = 0;
        while (index < owners && weights[index].owner != contribution.bomb.owner) ++index;
        if (index == owners) {
            if (owners == MaxOwners) return 0;
            weights[owners++].owner = contribution.bomb.owner;
        }
        weights[index].raw += std::uint64_t(contribution.rawPerFlame) * contribution.multiplicity;
    }
    std::uint64_t total = 0;
    for (unsigned i = 0; i < owners; ++i) total += weights[i].raw;
    if (total != report.fullRaw) return 0;
    const unsigned damage = report.before - report.after;
    if (report.version == 2 && report.threatPlayer) {
        shares[0] = {report.threatPlayer, std::uint16_t(damage)};
        return 1;
    }
    unsigned assigned = 0;
    for (unsigned i = 0; i < owners; ++i) {
        const auto numerator = weights[i].raw * damage;
        shares[i] = {weights[i].owner, std::uint16_t(numerator / total)};
        weights[i].remainder = numerator % total; assigned += shares[i].damage;
    }
    while (assigned < damage) {
        unsigned best = MaxOwners;
        for (unsigned i = 0; i < owners; ++i)
            if (!weights[i].awarded && (best == MaxOwners || weights[i].remainder > weights[best].remainder ||
                (weights[i].remainder == weights[best].remainder && weights[i].owner < weights[best].owner))) best = i;
        if (best == MaxOwners) return 0;
        ++shares[best].damage; ++assigned; weights[best].awarded = true;
    }
    return owners;
}

struct Runtime {
    SRWLOCK lock = SRWLOCK_INIT;
    Ledger ledger{};
    Ledger closing{};
    struct Transmission { std::uint32_t sequence = 0, retryAt = 0, footerAt = 0; unsigned next = 0; bool waiting = false, footerSent = false; };
    Transmission send{}, closingSend{};
    bool hasClosing = false, rejected = false, closingRejected = false;
    std::uint32_t extraFaults = 0;
    void* game = nullptr;
    void* grid = nullptr;
    std::uint32_t epoch = 0, tick = 0;
    bool scope = false;
    void* readyGame = nullptr;
    std::uint32_t readyEpoch = 0, readyWire = 0, readyMap = 0, readyAt = 0;
    bool readySent = false;
    void* closedGame = nullptr;
    std::uint32_t closedEpoch = 0, closedWire = 0, closedMap = 0;
    char retired[2][33]{};
    unsigned retiredNext = 0;
    struct BeforeHP {
        std::uintptr_t frame = 0;
        void* actor = nullptr;
        std::uint16_t hp = 0, threatPlayer = 0;
    };
    std::array<BeforeHP,16> before{};
};
inline bool installed = false;
inline Runtime& State() { static Runtime state; return state; }
inline bool Readable(const void* address, std::size_t size) {
    if (!address || !size || reinterpret_cast<std::uintptr_t>(address) + size < reinterpret_cast<std::uintptr_t>(address))
        return false;
    const auto end = reinterpret_cast<std::uintptr_t>(address) + size;
    for (auto at = reinterpret_cast<std::uintptr_t>(address); at < end;) {
        MEMORY_BASIC_INFORMATION info{};
        if (!VirtualQuery(reinterpret_cast<void*>(at), &info, sizeof(info)) || info.State != MEM_COMMIT ||
            (info.Protect & (PAGE_NOACCESS | PAGE_GUARD))) return false;
        const auto next = reinterpret_cast<std::uintptr_t>(info.BaseAddress) + info.RegionSize;
        if (next <= at) return false;
        at = next;
    }
    return true;
}

// Same reviewed CNPCActor chase fields as the existing state-4 adapter:
// 5BB33A -> actor+8E4, with 8A8==1 and exact vtable 7A1F54.
// The read-only 5A287F scene lookup has the same (world,uint16) thiscall
// contract already used by team_steps_native.h. Unknown layouts are NOT
// classified as an idle monster or as somebody's zero contribution.
using ThreatLookup = void* (__thiscall*)(void*, std::uint16_t);
inline bool CaptureThreat(const Ledger& ledger, void* actor, void* world,
                          std::uint16_t& owner, ThreatLookup lookup) {
    owner = 0;
    if (!Readable(actor,0x8e8) || Read<std::uintptr_t>(actor,0) != 0x7a1f54 ||
        Read<void*>(actor,0x3fc) != world) return false;
    const auto chase = Read<std::uint32_t>(actor,0x8a8);
    if (chase == 0) return true;
    if (chase != 1) return false;
    void* target = Read<void*>(actor,0x8e4);
    if (!target) return true;
    if (!Readable(target,0x32a) || Read<std::uintptr_t>(target,0) != 0x7a1e60 || !lookup)
        return false;
    const auto id = Read<std::uint16_t>(target,0x328);
    if (!ledger.Owner(id) || lookup(world,id) != target) return false;
    owner = id;
    return true;
}
// Scope is checked only after an explicit arm. A changed scene invalidates the
// whole evidence stream; it does not silently clear flags/sequence and resume.
inline bool Context(Runtime& state, void* game) {
    const auto& b = state.ledger.Bound();
    if (!state.ledger.Armed() || !Readable(game, 0x4ea8) ||
        game != *reinterpret_cast<void**>(0x80724c) || Read<std::uint32_t>(game, 0x14) != b.gameID ||
        Read<std::uint32_t>(game, 0x18) != b.mapID) {
        // The next A is intentionally delivered before NEXTMAP/GAME_BEGIN.
        // Do not mistake that short pre-start interval for a scope rollback.
        if (state.scope) state.ledger.Mark(SceneChanged);
        return false;
    }
    const auto* rule = Read<void*>(game, 0x4ea4);
    void* local = Read<void*>(game, 0x4b34);
    void* host = Read<void*>(game, 0x4b40);
    if (!Readable(rule, 12) || Read<std::uint32_t>(rule, 8) != 12 || !local || local != host) {
        state.ledger.Mark(SceneChanged); return false;
    }
    const auto tick = Read<std::uint32_t>(game, 0x4b48), epoch = Read<std::uint32_t>(game, 0x10);
    void* grid = Read<void*>(game, 0x2258);
    if (!grid || (state.scope && (state.game != game || state.grid != grid || state.epoch != epoch ||
        std::int32_t(tick - state.tick) < 0))) { state.ledger.Mark(SceneChanged); return false; }
    if (state.ledger.Faults() & SceneChanged) return false;
    state.game = game; state.grid = grid; state.epoch = epoch; state.tick = tick; state.scope = true;
    return true;
}
inline bool ArmLocked(Runtime& state, const Binding& binding) {
    if (!Valid(binding)) return false;
    for (const auto& token : state.retired) if (token[0] && !std::memcmp(token,binding.token,33)) return false;
    const bool same = state.ledger.Armed() && Same(state.ledger.Bound(), binding);
    if (same) return true; // A retry never reopens/seals or discards a queue.
    if ((state.ledger.Armed() && !std::memcmp(state.ledger.Bound().token, binding.token, 33)) ||
        (state.hasClosing && !std::memcmp(state.closing.Bound().token, binding.token, 33))) return false;
    if (state.ledger.Armed()) {
        if (state.hasClosing) { state.extraFaults |= QueueFull; return false; }
        state.ledger.Seal();
        state.closing = state.ledger; state.hasClosing = true;
        state.closingRejected = state.rejected; state.closingSend = state.send;
        state.ledger.Stop();
    }
    const bool result = state.ledger.Arm(binding);
    if (result) {
        state.scope = false; state.game = state.grid = nullptr; state.epoch = state.tick = 0;
        state.send = {}; state.rejected = false;
        std::memset(state.before.data(),0,sizeof(state.before));
    }
    return result;
}
inline bool Arm(const Binding& binding) {
    auto& state = State(); AcquireSRWLockExclusive(&state.lock);
    const bool result = ArmLocked(state, binding);
    ReleaseSRWLockExclusive(&state.lock); return result;
}
inline void Stop() {
    auto& state = State(); AcquireSRWLockExclusive(&state.lock);
    state.ledger.Stop(); state.closing.Stop(); state.hasClosing = false;
    state.scope = false; state.game = state.grid = nullptr;
    state.send = {}; state.closingSend = {}; state.rejected = state.closingRejected = false;
    state.extraFaults = 0; state.readySent = false; state.readyGame = state.closedGame = nullptr;
    state.readyEpoch = state.readyWire = state.readyMap = state.readyAt = 0;
    state.closedEpoch = state.closedWire = state.closedMap = 0;
    std::memset(state.retired,0,sizeof(state.retired)); state.retiredNext = 0;
    std::memset(state.before.data(),0,sizeof(state.before));
    ReleaseSRWLockExclusive(&state.lock);
}
inline void Abort() { Stop(); } // Account/logout abort: no fake ACK/footer is emitted.
inline bool Peek(Report& report) {
    auto& state = State(); AcquireSRWLockShared(&state.lock);
    const bool result = state.ledger.Peek(report);
    ReleaseSRWLockShared(&state.lock); return result;
}
inline bool Ack(std::uint32_t sequence) {
    auto& state = State(); AcquireSRWLockExclusive(&state.lock);
    const bool result = state.ledger.Ack(sequence);
    ReleaseSRWLockExclusive(&state.lock); return result;
}
inline Footer Seal() {
    auto& state = State(); AcquireSRWLockExclusive(&state.lock);
    const auto result = state.ledger.Seal();
    ReleaseSRWLockExclusive(&state.lock); return result;
}
inline Footer Status() {
    auto& state = State(); AcquireSRWLockShared(&state.lock);
    const auto result = state.ledger.Status();
    ReleaseSRWLockShared(&state.lock); return result;
}

struct StatusView {
    std::uint32_t schema = 2, gameID = 0, mapID = 0, rule = 0, online = 0, arbitrator = 0;
    std::uint32_t ready = 0, armed = 0, lastSequence = 0, flags = 0, pending = 0, sealed = 0;
};
inline StatusView ViewLocked(Runtime& state) {
    StatusView view{};
    if (installed && Readable(reinterpret_cast<void*>(0x80724c),4)) {
        void* game = Read<void*>(reinterpret_cast<void*>(0x80724c),0);
        if (Readable(game,0x4ea8)) {
            view.gameID = Read<std::uint32_t>(game,0x14); view.mapID = Read<std::uint32_t>(game,0x18);
            const void* rule = Read<void*>(game,0x4ea4);
            if (Readable(rule,12)) view.rule = Read<std::uint32_t>(rule,8);
            view.online = Read<std::uint32_t>(game,8) == 1 ? 1 : 0;
            void* local = Read<void*>(game,0x4b34);
            view.arbitrator = local && local == Read<void*>(game,0x4b40) ? 1 : 0;
            const auto epoch = Read<std::uint32_t>(game,0x10);
            const bool closed = state.closedGame == game && state.closedEpoch == epoch &&
                state.closedWire == view.gameID && state.closedMap == view.mapID;
            const bool bound = state.ledger.Armed() && state.ledger.Bound().gameID == view.gameID &&
                state.ledger.Bound().mapID == view.mapID;
            view.ready = view.gameID && view.mapID && view.rule == 12 && view.online && view.arbitrator &&
                !closed && !bound ? 1 : 0;
        }
    }
    const auto active = state.ledger.Status(), closing = state.closing.Status();
    view.armed = state.ledger.Armed() || state.hasClosing ? 1 : 0; view.lastSequence = active.lastSequence;
    view.flags = active.flags | (state.hasClosing ? closing.flags : 0) | state.extraFaults;
    view.pending = active.pending + (state.hasClosing ? closing.pending : 0);
    view.sealed = active.sealed || (state.hasClosing && closing.sealed) ? 1 : 0;
    return view;
}
inline StatusView GetStatus() {
    auto& state = State(); AcquireSRWLockShared(&state.lock);
    const auto result = ViewLocked(state);
    ReleaseSRWLockShared(&state.lock); return result;
}
struct Field { const char* data = nullptr; std::size_t size = 0; };
inline unsigned Split(const char* text, std::size_t size, char separator, Field* fields, unsigned capacity) {
    unsigned count = 0; std::size_t begin = 0;
    for (std::size_t i = 0; i <= size; ++i) if (i == size || text[i] == separator) {
        if (count == capacity || i == begin) return 0;
        fields[count++] = {text + begin,i - begin}; begin = i + 1;
    }
    return count;
}
inline bool Number(Field field, std::uint32_t& value, std::uint32_t maximum = 0xffffffffU) {
    if (!field.data || !field.size || field.size > 10) return false;
    std::uint64_t parsed = 0;
    for (std::size_t i = 0; i < field.size; ++i) {
        if (field.data[i] < '0' || field.data[i] > '9') return false;
        parsed = parsed * 10 + unsigned(field.data[i] - '0'); if (parsed > maximum) return false;
    }
    value = std::uint32_t(parsed); return true;
}
inline bool Token(Field field) {
    if (field.size != 32) return false;
    for (unsigned i = 0; i < 32; ++i) if (!((field.data[i] >= '0' && field.data[i] <= '9') ||
        (field.data[i] >= 'a' && field.data[i] <= 'f'))) return false;
    return true;
}
inline Ledger* Stage(Runtime& state, Field token) {
    if (!Token(token)) return nullptr;
    if (state.ledger.Armed() && !std::memcmp(state.ledger.Bound().token,token.data,32)) return &state.ledger;
    if (state.hasClosing && !std::memcmp(state.closing.Bound().token,token.data,32)) return &state.closing;
    return nullptr;
}
inline void RetireLocked(Runtime& state, Ledger* stage) {
    std::memcpy(state.retired[state.retiredNext++ % 2],stage->Bound().token,33);
    if (stage == &state.closing) {
        state.closing.Stop(); state.hasClosing = false; state.closingRejected = false; state.closingSend = {};
    } else {
        state.closedWire = stage->Bound().gameID; state.closedMap = stage->Bound().mapID;
        state.closedGame = Readable(reinterpret_cast<void*>(0x80724c),4) ? Read<void*>(reinterpret_cast<void*>(0x80724c),0) : nullptr;
        state.closedEpoch = Readable(state.closedGame,0x14) ? Read<std::uint32_t>(state.closedGame,0x10) : 0;
        state.ledger.Stop(); state.send = {}; state.rejected = false;
        state.scope = false; state.game = state.grid = nullptr;
    }
    if (!state.ledger.Armed() && !state.hasClosing) state.extraFaults = 0;
}
inline bool Control(const char* record) {
    constexpr char prefix[] = "QQT_ADAMAGE1|";
    if (!record) return false;
    std::size_t size = 0; while (size < 499 && record[size]) ++size;
    if (size >= 499 || size <= sizeof(prefix)-1 || std::memcmp(record,prefix,sizeof(prefix)-1)) return false;
    Field fields[8]{}; const unsigned count = Split(record+sizeof(prefix)-1,size-sizeof(prefix)+1,'|',fields,8);
    if (!count || fields[0].size != 1) return false;
    const char type = fields[0].data[0];
    if (type == 'A') {
        if ((count != 6 && count != 7) || !Token(fields[1])) return false;
        Binding binding{}; std::memcpy(binding.token,fields[1].data,32);
        if (count == 7) {
            if (fields[6].size != 1 || fields[6].data[0] != '2') return false;
            binding.version = 2;
        }
        std::uint32_t npcs = 0;
        if (!Number(fields[2],binding.gameID) || !Number(fields[3],binding.mapID) ||
            !Number(fields[4],npcs,MaxNPCs)) return false;
        binding.npcCount = std::uint16_t(npcs);
        Field owners[MaxOwners]{};
        const unsigned n = Split(fields[5].data,fields[5].size,',',owners,MaxOwners);
        if (!n) return false; binding.ownerCount = std::uint16_t(n);
        for (unsigned i = 0; i < n; ++i) {
            std::uint32_t id = 0; if (!Number(owners[i],id,19999)) return false; binding.owners[i] = std::uint16_t(id);
        }
        return Arm(binding);
    }
    if (count < 2) return false;
    auto& state = State(); AcquireSRWLockExclusive(&state.lock);
    Ledger* stage = Stage(state,fields[1]); bool result = false;
    if (stage) {
        const bool old = stage == &state.closing;
        bool& rejected = old ? state.closingRejected : state.rejected;
        if (type == 'Q' && count == 2) { stage->Seal(); result = true; }
        if (type == 'K' && count == 3) {
            std::uint32_t seq = 0; result = Number(fields[2],seq) && stage->Ack(seq);
        }
        if (type == 'X' && count == 3) {
            std::uint32_t reason = 0;
            if (Number(fields[2],reason,6) && reason) { stage->Mark(ServerRejected); stage->Seal(); rejected = true; result = true; }
        }
        if (type == 'S' && count == 4) {
            std::uint32_t seq = 0, known = 0; const auto status = stage->Status();
            if (Number(fields[2],seq) && Number(fields[3],known,1) && status.sealed &&
                ((known == 1 && seq == status.lastSequence && !status.pending && !status.flags && !state.extraFaults) ||
                 (known == 0 && seq <= status.lastSequence && (!status.pending || rejected)))) {
                RetireLocked(state,stage); result = true;
            }
        }
    }
    ReleaseSRWLockExclusive(&state.lock); return result;
}
inline void BE16(Byte* p, std::uint16_t value) { p[0] = Byte(value >> 8); p[1] = Byte(value); }
inline void BE32(Byte* p, std::uint32_t value) { p[0] = Byte(value >> 24); p[1] = Byte(value >> 16); p[2] = Byte(value >> 8); p[3] = Byte(value); }
constexpr unsigned ReportHeaderBytes = 39, ThreatHeaderBytes = 41, ContributorBytes = 19, MaximumReportBytes = 1257, PartBytes = 192;
inline unsigned Encode(const Report& r, Byte (&out)[MaximumReportBytes]) {
    if (r.count > MaxContributors || r.isAvatar > 1 || !r.sequence ||
        (r.version != 1 && r.version != 2) || (r.version == 1 && r.threatPlayer)) return 0;
    const unsigned header = r.version == 2 ? ThreatHeaderBytes : ReportHeaderBytes;
    out[0]=r.version; BE32(out+1,r.sequence); BE32(out+5,r.gameID); BE32(out+9,r.mapID); BE32(out+13,r.tick);
    BE16(out+17,r.victim); BE16(out+19,r.x); BE16(out+21,r.y); out[23]=r.isAvatar;
    BE16(out+24,r.before); BE16(out+26,r.after); BE16(out+28,r.nativeRaw);
    BE32(out+30,r.fullRaw); BE32(out+34,r.flags); out[38]=Byte(r.count);
    if (r.version == 2) BE16(out+39,r.threatPlayer);
    for (unsigned i = 0; i < r.count; ++i) {
        const auto& c=r.contributors[i]; const auto& b=c.bomb; auto* p=out+header+i*ContributorBytes;
        BE16(p,b.owner); BE32(p+2,b.clientTime); p[6]=b.style; p[7]=b.row; p[8]=b.column;
        p[9]=b.rowMin; p[10]=b.rowMax; p[11]=b.columnMin; p[12]=b.columnMax;
        BE32(p+13,c.rawPerFlame); BE16(p+17,c.multiplicity);
    }
    return header+r.count*ContributorBytes;
}
inline bool Emit(Ledger& stage, Runtime::Transmission& send, bool rejected, std::uint32_t extra,
                 std::uint32_t now, char* out, std::size_t capacity) {
    if (!stage.Armed() || rejected) return false;
    Report report{};
    if (stage.Peek(report)) {
        Byte binary[MaximumReportBytes]{}; const unsigned bytes=Encode(report,binary);
        if (!bytes) { stage.Mark(BadIdentity); return false; }
        const unsigned total=(bytes+PartBytes-1)/PartBytes;
        if (send.sequence != report.sequence) { send.sequence=report.sequence; send.next=0; send.waiting=false; }
        if (send.waiting) {
            if (std::int32_t(now-send.retryAt)<0) return false;
            send.waiting=false; send.next=0;
        }
        const unsigned part=send.next, offset=part*PartBytes;
        const unsigned count=(bytes-offset)<PartBytes ? bytes-offset : PartBytes;
        const int prefix=std::snprintf(out,capacity,"/qqt pve-damage H|%s|%u|%u|%u|",stage.Bound().token,report.sequence,part,total);
        if (prefix<0 || std::size_t(prefix)+count*2>=capacity) return false;
        constexpr char hex[]="0123456789abcdef";
        for (unsigned i=0;i<count;++i) { out[prefix+i*2]=hex[binary[offset+i]>>4]; out[prefix+i*2+1]=hex[binary[offset+i]&15]; }
        out[prefix+count*2]=0;
        if (++send.next==total) { send.next=0; send.waiting=true; send.retryAt=now+350; }
        return true;
    }
    const auto status=stage.Status();
    if (status.sealed && (!send.footerSent || std::int32_t(now-send.footerAt)>=350)) {
        const int count=std::snprintf(out,capacity,"/qqt pve-damage Z|%s|%u|%u|0",stage.Bound().token,status.lastSequence,status.flags|extra);
        if (count<0 || std::size_t(count)>=capacity) return false;
        send.footerSent=true; send.footerAt=now; return true;
    }
    return false;
}
inline bool PollAt(char* out, std::size_t capacity, std::uint32_t now) {
    if (!out || capacity<500) return false; out[0]=0;
    auto& state=State(); AcquireSRWLockExclusive(&state.lock);
    bool result=state.hasClosing && Emit(state.closing,state.closingSend,state.closingRejected,state.extraFaults,now,out,capacity);
    if (!result) result=Emit(state.ledger,state.send,state.rejected,state.extraFaults,now,out,capacity);
    if (!result) {
        const auto view=ViewLocked(state);
        void* game = Readable(reinterpret_cast<void*>(0x80724c),4) ? Read<void*>(reinterpret_cast<void*>(0x80724c),0) : nullptr;
        const auto epoch = Readable(game,0x14) ? Read<std::uint32_t>(game,0x10) : 0;
        if (view.ready) {
            if (state.readyGame!=game || state.readyEpoch!=epoch || state.readyWire!=view.gameID || state.readyMap!=view.mapID) {
                state.readyGame=game; state.readyEpoch=epoch; state.readyWire=view.gameID; state.readyMap=view.mapID; state.readySent=false;
            }
            if (!state.readySent || std::int32_t(now-state.readyAt)>=5000) {
                std::snprintf(out,capacity,"/qqt pve-damage ready 2"); state.readySent=true; state.readyAt=now; result=true;
            }
        }
    }
    ReleaseSRWLockExclusive(&state.lock); return result;
}
inline bool Poll(char* out, std::size_t capacity) { return PollAt(out,capacity,GetTickCount()); }

struct Registers { std::uint32_t edi, esi, ebp, esp, ebx, edx, ecx, eax; };
// Optional local numeric diagnostics run outside the reward-ledger lock. They
// receive a const register snapshot and cannot replace the native HP result.
using HPObserver = void (*)(const Registers*);
inline HPObserver beforeHPObserver = nullptr, packetHPObserver = nullptr;
extern "C" __attribute__((used)) inline void __cdecl qqtAdventureDamageBeforeHP(Registers* saved) {
    if (beforeHPObserver) beforeHPObserver(saved);
    auto& state=State(); AcquireSRWLockExclusive(&state.lock);
    if (state.ledger.Armed() && !state.ledger.Sealed()) {
        auto* world=reinterpret_cast<Byte*>(saved->ebx);
        auto* actor=reinterpret_cast<void*>(saved->esi);
        if (Context(state,world-0x1310) && Readable(actor,0x404) && Read<void*>(actor,0x3fc)==world) {
            const auto id=Read<std::uint16_t>(actor,0x328);
            const auto hp=std::int16_t(saved->eax & 0xffffU);
            if (id>=FirstNPC && id-FirstNPC<state.ledger.Bound().npcCount) {
                Runtime::BeforeHP* free=nullptr;
                for (auto& entry:state.before) {
                    if (entry.frame==saved->ebp) { free=&entry; state.ledger.Mark(BadHP); break; }
                    if (!entry.frame && !free) free=&entry;
                }
                if (!free || hp<0 || !saved->ebp) state.ledger.Mark(BadHP);
                else {
                    std::uint16_t owner = 0;
                    if (state.ledger.Bound().version == 2 && !CaptureThreat(state.ledger,actor,world,owner,
                        reinterpret_cast<ThreatLookup>(0x5a287f))) state.ledger.Mark(UnknownThreat);
                    *free={saved->ebp,actor,std::uint16_t(hp),owner};
                }
            }
        }
    }
    ReleaseSRWLockExclusive(&state.lock);
}
extern "C" __attribute__((used)) inline void __cdecl qqtAdventureDamageAdd(Registers* saved) {
#if defined(__i386__)
    // This is the original FA4 insertion point for each of its nine flame pieces.
    // ESI identifies this bomb's record even when one packet contains mixed owners.
    const auto* game = reinterpret_cast<Byte*>(saved->edi) - 0x1310;
    const auto* entry = reinterpret_cast<Byte*>(saved->esi) - 8;
    const auto* frame = reinterpret_cast<void*>(saved->ebp);
    const auto* stack = reinterpret_cast<void*>(saved->esp);
    const auto* packet = Readable(frame, 16) ? Read<Byte*>(frame, 12) : nullptr;
    void* flame = Readable(stack, 12) ? Read<void*>(stack, 8) : nullptr;
    if (Readable(game, 0x18) && Readable(packet, 7) && packet[6] && packet[6] <= MaxContributors &&
        Readable(packet, 7 + packet[6] * 13) && entry >= packet + 7 &&
        entry < packet + 7 + packet[6] * 13 && (entry - packet - 7) % 13 == 0 &&
        Readable(flame, 0x28) && Read<std::uint32_t>(flame, 0) == 0x7a3bc8 &&
        saved->ecx == reinterpret_cast<std::uintptr_t>(game + 0x229c)) {
        const auto color = QqtBlastWave::Color(Read<std::uint32_t>(game, 0x14),
                                               Read<std::uint16_t>(entry, 0));
        QqtBlastWave::Recolor(flame, QqtBlastWave::Sprite(Read<std::uint32_t>(flame, 4), color, entry[6]));
    }
#endif
    auto& state = State(); AcquireSRWLockExclusive(&state.lock);
    if (state.ledger.Armed()) {
        auto* game = reinterpret_cast<Byte*>(saved->edi) - 0x1310;
        if (Context(state, game)) {
            // PUSHFD precedes PUSHAD. saved.esp is the stack before PUSHAD;
            // the original one-stack-argument thiscall argument is at +8.
            const auto* originalStack = reinterpret_cast<void*>(saved->esp);
            const auto* frame = reinterpret_cast<void*>(saved->ebp);
            const auto* entry = reinterpret_cast<Byte*>(saved->esi) - 8;
            const auto* packet = Readable(frame, 16) ? Read<Byte*>(frame, 12) : nullptr;
            void* flame = Readable(originalStack, 12) ? Read<void*>(originalStack, 8) : nullptr;
            if (!Readable(packet, 7) || !packet[6] || packet[6] > MaxContributors ||
                !Readable(packet, 7 + packet[6] * 13) || entry < packet + 7 ||
                entry >= packet + 7 + packet[6] * 13 || (entry - packet - 7) % 13 ||
                !Readable(flame, 0x28) || saved->ecx != reinterpret_cast<std::uintptr_t>(game + 0x229c)) {
                state.ledger.Mark(BadIdentity);
            } else {
                state.ledger.Add(reinterpret_cast<std::uintptr_t>(flame), DecodeBomb(entry), Read<std::uint32_t>(flame, 0x24));
            }
        }
    }
    ReleaseSRWLockExclusive(&state.lock);
}
extern "C" __attribute__((used)) inline void __cdecl qqtAdventureDamageRemove(Registers* saved) {
    auto& state = State(); AcquireSRWLockExclusive(&state.lock);
    if (state.ledger.Armed() && Readable(reinterpret_cast<void*>(saved->esp), 12))
        state.ledger.Remove(Read<std::uintptr_t>(reinterpret_cast<void*>(saved->esp), 8));
    ReleaseSRWLockExclusive(&state.lock);
}
extern "C" __attribute__((used)) inline void __cdecl qqtAdventureDamageHP(Registers* saved) {
    if (packetHPObserver) packetHPObserver(saved);
    auto& state = State(); AcquireSRWLockExclusive(&state.lock);
    if (state.ledger.Armed()) {
        auto* world = reinterpret_cast<Byte*>(saved->ebx);
        auto* game = world - 0x1310;
        if (state.hasClosing && Readable(game,0x4ea8) &&
            Read<std::uint32_t>(game,0x14) == state.closing.Bound().gameID &&
            Read<std::uint32_t>(game,0x18) == state.closing.Bound().mapID) {
            const auto victim = Read<std::uint16_t>(reinterpret_cast<Byte*>(saved->ebp)-0x2c,0);
            if (victim >= FirstNPC && victim - FirstNPC < state.closing.Bound().npcCount)
                state.closing.Mark(AfterSeal);
            ReleaseSRWLockExclusive(&state.lock); return;
        }
        if (Context(state, game)) {
            const auto* frame = reinterpret_cast<Byte*>(saved->ebp);
            const auto* body = frame - 0x2c;
            const auto* first = Read<std::uintptr_t*>(frame, -0x38);
            const auto* last = Read<std::uintptr_t*>(frame, -0x34);
            const auto begin = reinterpret_cast<std::uintptr_t>(first), end = reinterpret_cast<std::uintptr_t>(last);
            const auto victim = Read<std::uint16_t>(body, 0);
            if (victim >= FirstNPC && victim - FirstNPC < state.ledger.Bound().npcCount) {
                Runtime::BeforeHP sample{};
                for (auto& entry:state.before) if (entry.frame==saved->ebp) { sample=entry; entry={}; break; }
                void* actor=sample.actor;
                if (!sample.frame || !Readable(actor,0x404) || Read<std::uint16_t>(actor, 0x328) != victim ||
                    Read<void*>(actor, 0x3fc) != world) {
                    state.ledger.Mark(BadHP);
                } else if (end < begin || (end - begin) % 4 ||
                    end - begin > MaxCellFlames * 4 || !Readable(first, end - begin)) {
                    state.ledger.Mark(BadVector);
                } else {
                    Report report{};
                    report.gameID = state.ledger.Bound().gameID; report.mapID = state.ledger.Bound().mapID;
                    report.tick = Read<std::uint32_t>(body, 2); report.victim = victim;
                    report.x = Read<std::uint16_t>(body, 6); report.y = Read<std::uint16_t>(body, 8);
                    report.isAvatar = body[10];
                    report.before = sample.hp; report.after = Read<std::uint16_t>(body, 11);
                    report.threatPlayer = sample.threatPlayer;
                    report.nativeRaw = std::uint16_t(Read<std::uint32_t>(frame, 8));
                    std::uint32_t raw[MaxCellFlames]{};
                    bool valid = true; const unsigned count = unsigned((end - begin) / 4);
                    for (unsigned i = 0; i < count; ++i) {
                        const auto* flame = reinterpret_cast<void*>(first[i]);
                        if (!Readable(flame, 0x28)) { valid = false; break; }
                        raw[i] = Read<std::uint32_t>(flame, 0x24);
                    }
                    if (valid) state.ledger.Observe(report, first, raw, count);
                    else state.ledger.Mark(BadVector);
                }
            }
        }
    }
    ReleaseSRWLockExclusive(&state.lock);
}
#if defined(__i386__)
#define QQT_ADAMAGE_THUNK(name, callback, original) \
extern "C" __attribute__((naked,used)) inline void name() { \
    __asm__ volatile("pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\tcall _" #callback \
        "\n\taddl $4,%esp\n\tpopal\n\tpopfl\n\tpushl $" #original "\n\tret\n\t"); \
}
QQT_ADAMAGE_THUNK(qqtAdventureDamageAddHook, qqtAdventureDamageAdd, 0x5e5858)
QQT_ADAMAGE_THUNK(qqtAdventureDamageRemoveHook, qqtAdventureDamageRemove, 0x5e5935)
QQT_ADAMAGE_THUNK(qqtAdventureDamageHPHook, qqtAdventureDamageHP, 0x5a1de1)
#undef QQT_ADAMAGE_THUNK
// The original GET_HP at 607be7 retains its exact original call and return
// address. Observe its ALREADY RETURNED value, then replay the two displaced
// instructions (MOVSX EAX,AX; ADD EAX,EDI) with their original flag effects.
extern "C" __attribute__((naked,used)) inline void qqtAdventureDamageBeforeHPHook() {
    __asm__ volatile("pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\tcall _qqtAdventureDamageBeforeHP\n\taddl $4,%esp\n\tpopal\n\tpopfl\n\tmovswl %ax,%eax\n\taddl %edi,%eax\n\tret\n\t");
}
#endif
constexpr std::uintptr_t AddSites[] = {0x6070d0, 0x60714f, 0x6071cd, 0x607255, 0x6072d3,
                                      0x607359, 0x6073da, 0x607462, 0x6074e7};
inline bool Layout(const qqt_practice_latency::Image& image) {
    struct Pin { std::uintptr_t address; const char* bytes; std::size_t size; };
    const Pin pins[] = {
        {0x6085b8, "\x66\x8b\x06\x8b\xcf\x66\x89\x47\x1c\x8b\x46\x02\x89\x47\x24", 15},
        {0x6085e0, "\x8b\x8b\x00\x04\x00\x00\x8b\x01\xff\x50\x24\x89\x47\x20", 14},
        {0x5d43ef, "\x66\x8b\x40\x1c\x66\x89\x46\x10", 8},
        {0x606fa6, "\x83\xc6\x0f\x66\x0f\xb6\x4e\x01", 8},
        {0x60703c, "\x8b\x52\x20\x89\x55\xe8", 6},
        {0x607b37, "\xe8\xa9\xde\xfd\xff\x50\x8d\x4d\xc4", 9},
        {0x607b52, "\x8b\x08\x83\xc0\x04\x03\x51\x24\x3b\x45\xcc", 11},
        {0x607b9c, "\x8b\x8e\x00\x04\x00\x00\x0f\xb7\xfa\x89\x7d\x08", 12},
        {0x607bf7, "\x66\x89\x45\xdf\x8d\x45\xd4\xbe\xf4\x10\x00\x00\x50\x56", 14},
        {0x607be1, "\x8b\x8e\x00\x04\x00\x00\xe8\xfc\x2c\xfa\xff\x0f\xbf\xc0\x03\xc7", 16},
    };
    for (const auto& pin : pins) {
        const auto* bytes = image.at(pin.address, pin.size);
        if (!bytes || std::memcmp(bytes, pin.bytes, pin.size)) return false;
    }
    for (const auto site : AddSites) {
        const auto* prefix = image.at(site - 9, 9);
        const char* expected = "\xff\x75\x08\x8d\x8f\x8c\x0f\x00\x00";
        if (!prefix || std::memcmp(prefix, expected, 9) || !image.branch(site, 0x5e5858, 0xe8)) return false;
    }
    return image.branch(0x5f6f32, 0x5e5935, 0xe8) && image.branch(0x607c05, 0x5a1de1, 0xe8);
}
inline bool Plan(const qqt_practice_latency::Image& image, qqt_practice_latency::Transaction& transaction) {
#if defined(__i386__)
    if (!Layout(image)) return false;
    for (const auto site : AddSites)
        if (!transaction.branch(site,0x5e5858,reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageAddHook))) return false;
    Byte replacement[5]={0xe8};
    const auto delta=std::uint32_t(reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageBeforeHPHook)-0x607bec-5);
    std::memcpy(replacement+1,&delta,4);
    return transaction.bytes(0x607bec,"\x0f\xbf\xc0\x03\xc7",replacement,5) &&
        transaction.branch(0x5f6f32,0x5e5935,reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageRemoveHook)) &&
        transaction.branch(0x607c05,0x5a1de1,reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageHPHook));
#else
    (void)image; (void)transaction; return false;
#endif
}
inline bool Install() {
    if (installed) return true;
#if defined(__i386__)
    auto* base = reinterpret_cast<Byte*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<std::uintptr_t>(base) != qqt_practice_latency::imageBase) return false;
    const auto* dos = reinterpret_cast<IMAGE_DOS_HEADER*>(base);
    if (dos->e_magic != IMAGE_DOS_SIGNATURE) return false;
    const auto* nt = reinterpret_cast<IMAGE_NT_HEADERS32*>(base + dos->e_lfanew);
    if (nt->Signature != IMAGE_NT_SIGNATURE || nt->OptionalHeader.Magic != IMAGE_NT_OPTIONAL_HDR32_MAGIC) return false;
    const qqt_practice_latency::Image image{base, nt->OptionalHeader.SizeOfImage};
    qqt_practice_latency::Transaction transaction(image);
    if (!Plan(image,transaction)) return false;
    (void)State(); // Initialize fixed storage before the first gameplay callback.
    installed = transaction.commit();
#endif
    return installed;
}
} // namespace QqtAdventureDamage

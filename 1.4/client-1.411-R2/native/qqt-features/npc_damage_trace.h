#pragma once
#include "adventure_damage_attribution.h"

// Passive, fixed-size numeric evidence. No files, network requests, timers,
// accounts or GUI. The native register/packet/stat/critical-minimum values are
// never replaced. A read-only collector can snapshot this exported data.
namespace QqtNPCDamageTrace {
using Byte = unsigned char;
constexpr unsigned Capacity = 128;
enum Kind : std::uint32_t { BeforeHP = 1, PacketHP = 2, ReceiveHP = 3, Popup = 4 };
enum Flag : std::uint32_t { WideHP = 1, RawTruncated = 2, BadVector = 4 };
struct Record {
    std::uint32_t sequence = 0, kind = 0, thread = 0, game = 0;
    std::uint32_t epoch = 0, map = 0, tick = 0, npc = 0;
    std::uint32_t actor = 0, stats = 0, practice = 0, infinite = 0;
    std::uint32_t hp = 0, maximumRaw = 0, defense = 0, rawLow = 0;
    std::uint32_t rawHigh = 0, flames = 0, after = 0, messageTick = 0;
    std::uint32_t x = 0, y = 0, popup = 0, flags = 0;
};
static_assert(sizeof(Record) == 96, "read-only collector ABI");
struct Data {
    char magic[8] = {'Q','Q','T','D','M','G','1',0};
    std::uint32_t schema = 1, recordBytes = sizeof(Record), capacity = Capacity;
    volatile LONG version = 0;
    std::uint32_t lastSequence = 0, overwritten = 0;
    Record records[Capacity]{};
};
static_assert(offsetof(Data, records) == 32, "read-only collector ABI");
}
extern "C" {
__declspec(dllexport) inline QqtNPCDamageTrace::Data QQT_NPCDamageTraceV1{};
}
namespace QqtNPCDamageTrace {
inline bool installed = false;
inline const bool* infiniteFlag = nullptr;
inline SRWLOCK writeLock = SRWLOCK_INIT;
using QqtAdventureDamage::Readable;
using QqtAdventureDamage::Read;
using Registers = QqtAdventureDamage::Registers;

inline bool Context(void* actor, Record& row) {
    if (!Readable(actor, 0x940) || Read<std::uintptr_t>(actor, 0) != 0x7a1f54) return false;
    row.npc = Read<std::uint16_t>(actor, 0x328);
    if (row.npc < 30300 || row.npc >= 30556) return false;
    const auto world = Read<std::uintptr_t>(actor, 0x3fc);
    if (world < 0x1310) return false;
    auto* game = reinterpret_cast<void*>(world - 0x1310);
    if (!Readable(game, 0x4ea8) || !Readable(reinterpret_cast<void*>(0x80724c), 4) ||
        Read<void*>(reinterpret_cast<void*>(0x80724c), 0) != game) return false;
    const auto* rule = Read<void*>(game, 0x4ea4);
    row.practice = Readable(reinterpret_cast<void*>(0x85d97c), 1)
        ? Read<Byte>(reinterpret_cast<void*>(0x85d97c), 0) : 0;
    if (!Readable(rule, 12) || (Read<std::uint32_t>(rule, 8) != 12 && !row.practice)) return false;
    auto* stats = Read<void*>(actor, 0x400);
    if (!Readable(stats, 0x300)) return false;
    row.actor = std::uint32_t(reinterpret_cast<std::uintptr_t>(actor));
    row.stats = std::uint32_t(reinterpret_cast<std::uintptr_t>(stats));
    row.game = std::uint32_t(reinterpret_cast<std::uintptr_t>(game));
    row.thread = GetCurrentThreadId();
    row.epoch = Read<std::uint32_t>(game, 0x10);
    row.map = Read<std::uint32_t>(game, 0x18);
    row.tick = Read<std::uint32_t>(game, 0x4b48);
    row.infinite = row.practice && infiniteFlag && *infiniteFlag;
    // The installed TerSafe provider's type-9 value callback is a no-op.
    // Getter-return snapshots below additionally record the actual returned HP.
    row.hp = Read<std::uint32_t>(stats, 0xe0) ^ 0x1234U;
    row.maximumRaw = Read<std::uint32_t>(stats, 0x2fc);
    row.defense = Read<std::uint32_t>(actor, 0x938);
    if (row.hp > 32767) row.flags |= WideHP;
    return true;
}
inline void Append(Record row) {
    AcquireSRWLockExclusive(&writeLock);
    auto& data = QQT_NPCDamageTraceV1;
    InterlockedIncrement(&data.version);
    row.sequence = data.lastSequence + 1;
    if (!row.sequence) row.sequence = 1;
    if (data.lastSequence >= Capacity && data.overwritten != 0xffffffffU) ++data.overwritten;
    data.records[(row.sequence - 1) % Capacity] = row;
    data.lastSequence = row.sequence;
    InterlockedIncrement(&data.version);
    ReleaseSRWLockExclusive(&writeLock);
}
inline void Raw(const void* frame, Record& row) {
    if (!Readable(static_cast<const Byte*>(frame)-0x38, 0x40)) { row.flags |= BadVector; return; }
    const auto begin = Read<std::uintptr_t>(frame, -0x38);
    const auto end = Read<std::uintptr_t>(frame, -0x34);
    if (!begin || end < begin || (end-begin)%4 || end-begin > 576*4 ||
        !Readable(reinterpret_cast<void*>(begin), end-begin)) { row.flags |= BadVector; return; }
    row.flames = unsigned((end-begin)/4);
    std::uint64_t sum = 0;
    for (unsigned i=0; i<row.flames; ++i) {
        const auto* flame = Read<void*>(reinterpret_cast<void*>(begin), i*4);
        if (!Readable(flame, 0x28)) { row.flags |= BadVector; return; }
        sum += Read<std::uint32_t>(flame, 0x24);
    }
    row.rawLow = std::uint32_t(sum); row.rawHigh = std::uint32_t(sum >> 32);
    if (sum > 65535) row.flags |= RawTruncated;
}
inline void ObserveBefore(const Registers* saved) {
    Record row{};
    if (!Context(reinterpret_cast<void*>(saved->esi), row)) return;
    row.kind = BeforeHP; row.hp = saved->eax;
    if (row.hp > 32767) row.flags |= WideHP;
    Raw(reinterpret_cast<void*>(saved->ebp), row);
    Append(row);
}
inline void ObservePacket(const Registers* saved) {
    const auto* body = reinterpret_cast<const Byte*>(saved->ebp)-0x2c;
    if (!Readable(body, 13)) return;
    // The actor register has become schema 10F4. Resolve only against the
    // current native roster; never dereference that overwritten register.
    const auto* world = reinterpret_cast<const Byte*>(saved->ebx);
    if (reinterpret_cast<std::uintptr_t>(world) < 0x1310) return;
    const auto* game = world-0x1310;
    if (!Readable(game, 0x2654)) return;
    const auto begin = Read<std::uintptr_t>(game, 0x264c);
    const auto end = Read<std::uintptr_t>(game, 0x2650);
    if (!begin || end<begin || (end-begin)%4 || end-begin>256*4 ||
        !Readable(reinterpret_cast<void*>(begin), end-begin)) return;
    const auto id = Read<std::uint16_t>(body, 0);
    for (auto at=begin; at<end; at+=4) {
        auto* actor = Read<void*>(reinterpret_cast<void*>(at), 0);
        if (!Readable(actor, 0x32a) || Read<std::uint16_t>(actor, 0x328)!=id) continue;
        Record row{}; if (!Context(actor,row)) return;
        row.kind=PacketHP; row.after=Read<std::uint16_t>(body,11);
        row.messageTick=Read<std::uint32_t>(body,2);
        row.x=Read<std::uint16_t>(body,6); row.y=Read<std::uint16_t>(body,8);
        Raw(reinterpret_cast<void*>(saved->ebp),row); Append(row); return;
    }
}
extern "C" __attribute__((used)) inline void __cdecl qqtNPCDamageTraceReceive(const Registers* saved) {
    Record row{}; if (!Context(reinterpret_cast<void*>(saved->ebx),row)) return;
    row.kind=ReceiveHP; row.hp=saved->eax; row.after=saved->ecx;
    if (row.hp > 32767) row.flags |= WideHP;
    const auto* body=reinterpret_cast<const void*>(saved->esi);
    if (Readable(body,13)) {
        row.messageTick=Read<std::uint32_t>(body,2);
        row.x=Read<std::uint16_t>(body,6); row.y=Read<std::uint16_t>(body,8);
    }
    Append(row);
}
inline void __fastcall PopupBridge(void* actor,void*,int value) {
    Record row{};
    if (Context(actor,row)) { row.kind=Popup; row.popup=std::uint32_t(value); Append(row); }
    using Original=void (__thiscall*)(void*,int);
    reinterpret_cast<Original>(0x5ac68e)(actor,value);
}
#if defined(__i386__)
extern "C" __attribute__((naked,used)) inline void qqtNPCDamageTraceReceiveHook() {
    __asm__ volatile("pushfl\n\tpushal\n\tmovl %esp,%eax\n\tpushl %eax\n\tcall _qqtNPCDamageTraceReceive\n\taddl $4,%esp\n\tpopal\n\tpopfl\n\tmovswl %ax,%eax\n\tsubl %ecx,%eax\n\tret\n\t");
}
#endif
inline bool Plan(const qqt_practice_latency::Image& image,qqt_practice_latency::Transaction& tx) {
#if defined(__i386__)
    Byte replacement[5]{0xe8};
    const auto delta=std::uint32_t(reinterpret_cast<std::uintptr_t>(&qqtNPCDamageTraceReceiveHook)-0x6020c1-5);
    std::memcpy(replacement+1,&delta,4);
    return tx.bytes(0x6020c1,"\x0f\xbf\xc0\x2b\xc1",replacement,5) &&
        image.at(0x7a1fa4,4) && tx.pointer(0x7a1fa4,0x5ac68e,reinterpret_cast<std::uintptr_t>(&PopupBridge));
#else
    (void)image;(void)tx;return false;
#endif
}
inline bool Install(const bool* infinite) {
    if (installed) return true;
    if (!QqtAdventureDamage::installed) return false;
    if (QqtAdventureDamage::beforeHPObserver || QqtAdventureDamage::packetHPObserver) return false;
    auto* base=reinterpret_cast<Byte*>(GetModuleHandleW(nullptr));
    if (reinterpret_cast<std::uintptr_t>(base)!=0x400000) return false;
    const auto* dos=reinterpret_cast<const IMAGE_DOS_HEADER*>(base);
    const auto* nt=reinterpret_cast<const IMAGE_NT_HEADERS32*>(base+dos->e_lfanew);
    const qqt_practice_latency::Image image{base,nt->OptionalHeader.SizeOfImage};
    qqt_practice_latency::Transaction tx(image);
    if (!Plan(image,tx) || !tx.commit()) return false;
    infiniteFlag=infinite;
    QqtAdventureDamage::beforeHPObserver=ObserveBefore;
    QqtAdventureDamage::packetHPObserver=ObservePacket;
    installed=true;return true;
}
}

#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST 1
#include "adventure_damage_attribution.h"
#include "adventure_notices.h"
#include <cstdio>
#include <cstdlib>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <vector>

using namespace QqtAdventureDamage;
static_assert(sizeof(void*) == 4, "run the actual x86 observation ABI");
static unsigned assertions = 0, cases = 0;
static void Need(bool value, const char* message) {
    ++assertions;
    if (!value) { std::fprintf(stderr, "FAIL %s\n", message); std::exit(2); }
}
static void Done(const char* name) { ++cases; std::printf("PASS %s\n", name); }
template<class T> static void Put(void* p, std::ptrdiff_t at, T value) {
    std::memcpy(static_cast<Byte*>(p) + at, &value, sizeof(value));
}
static Binding Config(char token = '1') {
    Binding b{}; std::memset(b.token, token, 32); b.gameID = 500001; b.mapID = 1602;
    b.npcCount = 23; b.ownerCount = 3; b.owners[0] = 1; b.owners[1] = 2; b.owners[2] = 3;
    return b;
}
static Bomb Source(std::uint16_t owner = 1, std::uint32_t time = 0xffff1234) {
    return {owner, time, 9, 4, 5, 2, 6, 1, 8};
}
static Report Hit(std::uint16_t before = 100, std::uint16_t after = 60, std::uint16_t raw = 50) {
    Report r{}; r.gameID = 500001; r.mapID = 1602; r.tick = 5000;
    r.victim = FirstNPC; r.x = 220; r.y = 180; r.before = before; r.after = after; r.nativeRaw = raw;
    return r;
}
static Ledger core;
static void Start() { core.Stop(); Need(core.Arm(Config()), "arm valid stage"); }
static Report Take() { Report r{}; Need(core.Peek(r), "peek report"); Need(core.Ack(r.sequence), "ack head"); return r; }
static std::uint16_t Amount(const Share* shares, unsigned count, unsigned owner) {
    for (unsigned i = 0; i < count; ++i) if (shares[i].owner == owner) return shares[i].damage;
    return 0;
}
static void CheckBindings() {
    core.Stop(); const std::uintptr_t p = 1000; const std::uint32_t raw = 50;
    Need(!core.Add(p, Source(), raw) && !core.Observe(Hit(), &p, &raw, 1), "default off");
    Need(core.Status().lastSequence == 0 && core.Pending() == 0, "off has no records");
    Binding b = Config(); b.token[3] = 'z'; Need(!core.Arm(b), "invalid token");
    b = Config(); b.ownerCount = 9; Need(!core.Arm(b), "owner bound");
    b = Config(); b.owners[1] = 1; Need(!core.Arm(b), "unique roster");
    b = Config(); b.npcCount = 257; Need(!core.Arm(b), "NPC count bound");
    Need(core.Arm(Config()), "valid binding");
    Need(core.Add(p, Source(), raw) && core.Observe(Hit(), &p, &raw, 1), "first record");
    Need(core.Arm(Config()) && core.Pending() == 1, "arm retry preserves queue");
    b = Config(); b.mapID = 214; Need(!core.Arm(b) && core.Pending() == 1, "same nonce cannot rebind map");
    core.Seal(); Need(!core.Arm(Config()), "same nonce cannot reopen seal");
    Need(core.Arm(Config('2')) && core.Pending() == 0 && core.Faults() == 0, "new nonce clears bounded stage state");
    Done("explicit arm, nonce/roster/NPC domain, idempotence, cross-stage reset");
}
static void CheckAllocation() {
    Start(); const std::uintptr_t p[] = {1000, 2000, 3000}; const std::uint32_t raw[] = {20, 30, 50};
    Need(core.Add(p[0], Source(2, 10), raw[0]), "owner2 first flame");
    Need(core.Add(p[1], Source(1, 11), raw[1]), "owner1 flame");
    Need(core.Add(p[2], Source(2, 12), raw[2]), "owner2 second bubble");
    Need(core.Observe(Hit(31, 0, 100), p, raw, 3), "overkill record");
    const auto r = Take(); Share shares[MaxOwners]{}; const auto n = Allocate(r, shares);
    Need(n == 2 && Amount(shares, n, 1) == 9 && Amount(shares, n, 2) == 22,
        "actual31 split 30/70, same-owner aggregated before largest remainder");
    Need(r.before - r.after == 31 && r.fullRaw == 100 && r.count == 3, "raw is not credited as effective damage");
    Start(); const std::uint32_t tieRaw[] = {1, 1};
    core.Add(p[0], Source(2), 1); core.Add(p[1], Source(1), 1);
    Need(core.Observe(Hit(1, 0, 2), p, tieRaw, 2), "tie record");
    const auto tie = Take(); const auto count = Allocate(tie, shares);
    Need(count == 2 && Amount(shares, count, 1) == 1 && Amount(shares, count, 2) == 0,
        "tie goes to smaller scene owner, not first flame");
    auto zero = tie; zero.before = zero.after = 20;
    Need(Allocate(zero, shares) == 2 && Amount(shares, 2, 1) == 0 && Amount(shares, 2, 2) == 0,
        "defence fully absorbed yields zero credited");
    Done("defence/overkill, weighted owner aggregation, deterministic remainder tie");
}
static void CheckUnknown() {
    const std::uintptr_t p = 1000; const std::uint32_t raw = 50;
    for (std::uint16_t owner : {0, 8, 30300}) {
        Start(); core.Add(p, Source(owner), raw);
        Need(core.Observe(Hit(), &p, &raw, 1), "unknown retained as evidence");
        auto r = Take(); Share shares[MaxOwners]{};
        Need((r.flags & UnknownOwner) && (core.Faults() & UnknownOwner) && !Allocate(r, shares),
            "unknown/environment/NPC owner never attributed to host");
    }
    Start(); Need(core.Observe(Hit(), &p, &raw, 1), "missing flame observation");
    Need(Take().flags & MissingLineage, "missing pointer marks permanent fault");
    Start(); core.Add(p, Source(), 49); core.Observe(Hit(), &p, &raw, 1);
    Need(Take().flags & MissingLineage, "pointer raw mismatch rejects stale association");
    Start(); core.Add(p, Source(), raw); core.Remove(p); core.Observe(Hit(), &p, &raw, 1);
    Need(Take().flags & MissingLineage, "removed pointer cannot keep owner");
    Start(); core.Add(p, Source(1), raw); core.Remove(p); core.Add(p, Source(2), raw);
    core.Observe(Hit(), &p, &raw, 1); Need(Take().contributors[0].bomb.owner == 2, "reused pointer receives current owner");
    Done("unknown owners, missing/stale lineage, removal and pointer reuse");
}
static void CheckDomainsAndGaps() {
    Start(); const std::uintptr_t p = 1000; const std::uint32_t raw = 50; core.Add(p, Source(), raw);
    for (auto id : {0, 1, 30000, 30299, 30323, 65535}) {
        auto r = Hit(); r.victim = std::uint16_t(id);
        Need(!core.Observe(r, &p, &raw, 1) && core.Pending() == 0, "only registered30300+index NPCs");
    }
    Start(); core.Add(p, Source(), raw); auto r = Hit(); r.gameID++;
    Need(!core.Observe(r, &p, &raw, 1), "other game rejected");
    r = Hit(); r.mapID++; Need(!core.Observe(r, &p, &raw, 1), "other map rejected");
    r = Hit(20, 30); Need(!core.Observe(r, &p, &raw, 1), "healing is not damage");
    r = Hit(32768, 0); Need(!core.Observe(r, &p, &raw, 1), "signed native HP invalid");
    Start(); core.Add(p, Source(), raw); Need(core.Observe(Hit(), &p, &raw, 1), "first HP"); Take();
    r = Hit(61, 20); ++r.tick; core.Observe(r, &p, &raw, 1);
    Need(Take().flags & HPGap, "missing HP transition invalidates whole stage");
    Start(); core.Add(p, Source(), raw); core.Observe(Hit(), &p, &raw, 1); Take();
    r = Hit(60, 40); --r.tick; core.Observe(r, &p, &raw, 1);
    Need(Take().flags & HPGap, "scene time backwards not accepted as continuity");
    Start(); core.Add(p, Source(), raw); core.Observe(Hit(), &p, &raw, 1); Take();
    core.Observe(Hit(), &p, &raw, 1);
    Need(Take().flags & HPGap, "repeated original before/after cannot duplicate credit");
    Done("registered NPC/game/map domain, negative/healing HP, gaps and replayed loss");
}
static void CheckBounds() {
    Start(); std::uintptr_t p[MaxCellFlames]{}; std::uint32_t raw[MaxCellFlames]{};
    for (unsigned i = 0; i <= MaxContributors; ++i) {
        p[i] = 1000 + i * 16; raw[i] = 1; core.Add(p[i], Source(1, i), raw[i]);
    }
    core.Observe(Hit(100, 40, 65), p, raw, 65);
    Need(Take().flags & ContributorCapacity, "contributor overflow is explicit, not dropped silently");
    Start(); p[0] = 1000; p[1] = 2000; raw[0] = raw[1] = 40000;
    core.Add(p[0], Source(1), raw[0]); core.Add(p[1], Source(2), raw[1]);
    core.Observe(Hit(100, 0, std::uint16_t(80000)), p, raw, 2);
    Need(Take().flags & RawOverflow, "native16bit raw truncation is not a complete proof");
    Start(); for (unsigned i = 0; i < MaxFlames; ++i) Need(core.Add(1000 + 16 * i, Source(1, i), 1), "bounded flame insert");
    Need(!core.Add(900000, Source(), 1) && (core.Faults() & FlameCapacity), "flame table full stops trustworthy evidence");
    core.Remove(1000); Need(core.Add(900000, Source(), 1), "tombstone reusable within fixed table");
    Start(); p[0] = 1000; raw[0] = 50; core.Add(p[0], Source(), raw[0]);
    for (unsigned i = 0; i < QueueCapacity; ++i) {
        auto r = Hit(100, 100); r.victim = FirstNPC; r.tick += i;
        Need(core.Observe(r, p, raw, 1), "queue within cap");
    }
    auto r = Hit(100, 100); r.tick += QueueCapacity;
    Need(!core.Observe(r, p, raw, 1) && core.Pending() == QueueCapacity && (core.Faults() & QueueFull), "queue overflow retains old evidence and flags failure");
    Need(!core.Ack(2) && core.Pending() == QueueCapacity, "out of order ACK cannot discard evidence");
    const auto footer = core.Seal(); Need(footer.sealed && footer.lastSequence == QueueCapacity && footer.pending == QueueCapacity, "seal pins last sequence and drain still required");
    Need(!core.Observe(r, p, raw, 1) && (core.Faults() & AfterSeal), "post terminal observation explicitly faults");
    while (core.Peek(r)) Need(core.Ack(r.sequence), "sealed queue drains in order");
    Need(core.Status().pending == 0 && core.Status().lastSequence == QueueCapacity, "final sequence survives drain");
    Done("all fixed capacities, overflow flags, ordered ACK and terminal seal");
}
static void CheckLongLife() {
    Start(); const std::uintptr_t p = 0x1000; const std::uint32_t raw = 50;
    for (unsigned i = 0; i < 144000; ++i) {
        Need(core.Add(p, Source(1, i), raw), "bounded reuse");
        auto r = Hit(100, 100); r.tick = i * 33;
        Need(core.Observe(r, &p, &raw, 1), "long sequence observation");
        const auto result = Take(); Need(result.sequence == i + 1, "full32bit sequence does not wrap16bit");
        core.Remove(p);
    }
    Need(core.Pending() == 0 && core.Faults() == 0 && core.Status().lastSequence == 144000, "long synthetic lifecycle fixed memory and no gaps");
    Done("144000 synthetic observe/drain/remove cycles with fixed-memory reuse (not realtime gameplay)");
}

static std::vector<Byte> disk;
static Byte* image = nullptr;
static std::size_t imageSize = 0;
static std::vector<std::pair<Byte*, std::size_t>> mapped;
static void ReserveInstructionRanges() {
    // Reserve all three fixed instruction ranges before iostream/path/vector
    // allocations can place this standalone process's own heap in a range.
    const std::pair<std::uintptr_t,std::size_t> ranges[]={{0x5a0000,0x70000},{0x7a0000,0x10000},{0x800000,0x10000}};
    Byte* reserved[3]{};
    for(unsigned i=0;i<3;++i) {
        reserved[i]=static_cast<Byte*>(VirtualAlloc(reinterpret_cast<void*>(ranges[i].first),ranges[i].second,
            MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE));
        if(reserved[i]!=reinterpret_cast<Byte*>(ranges[i].first)) {
            const DWORD error=GetLastError(); MEMORY_BASIC_INFORMATION region{};
            VirtualQuery(reinterpret_cast<void*>(ranges[i].first),&region,sizeof(region));
            std::fprintf(stderr,"fixture address %08lx unavailable: error=%lu allocation=%p state=%lx type=%lx\n",
                static_cast<unsigned long>(ranges[i].first),static_cast<unsigned long>(error),region.AllocationBase,
                static_cast<unsigned long>(region.State),static_cast<unsigned long>(region.Type));
            Need(false,"own process maps only required PE instruction/data ranges");
        }
    }
    for(unsigned i=0;i<3;++i)mapped.emplace_back(reserved[i],ranges[i].second);
}
static Byte game[0x4eb0]{}, rule[16]{}, actor[0xa00]{}, stats[0x100]{}, packet[7+64*13]{};
static Byte frameSpace[0x200]{}, nativeFlame[0x28]{};
static std::uintptr_t cellFlames[8]{};
static Registers originalRegisters{};
static std::uint32_t originalFlags = 0, originalCalls = 0;
static void* originalArgument = nullptr;
extern "C" { std::uint32_t damageIntegrityCalls=0; }
extern "C" __attribute__((naked)) void IntegrityBoundary() {
    __asm__ volatile("incl _damageIntegrityCalls\n\tret $8\n\t");
}
extern "C" void __cdecl CaptureOriginal(Registers* r, std::uint32_t flags) {
    originalRegisters = *r; originalFlags = flags;
    originalArgument = Read<void*>(reinterpret_cast<void*>(r->esp),8); ++originalCalls;
}
extern "C" __attribute__((naked)) void OriginalAdd() {
    __asm__ volatile("pushfl\n\tpushal\n\tmovl 32(%esp),%edx\n\tmovl %esp,%eax\n\tpushl %edx\n\tpushl %eax\n\tcall _CaptureOriginal\n\taddl $8,%esp\n\tpopal\n\tpopfl\n\tmovl $0x11223344,%eax\n\tret $4\n\t");
}
extern "C" __attribute__((naked)) void OriginalRemove() { __asm__ volatile("ret $4\n\t"); }
static unsigned char __fastcall IsNPC(void*, void*, std::uint16_t id) { return id == FirstNPC; }
static void Jump(std::uintptr_t at, std::uintptr_t to) {
    auto* bytes = reinterpret_cast<Byte*>(at); bytes[0] = 0xe9;
    Put<std::uint32_t>(bytes, 1, std::uint32_t(to - at - 5));
}
static void Call(std::uintptr_t at, std::uintptr_t to) {
    auto* bytes = reinterpret_cast<Byte*>(at); bytes[0] = 0xe8;
    Put<std::uint32_t>(bytes, 1, std::uint32_t(to - at - 5));
}
static void Load(const wchar_t* path) {
    std::ifstream in{std::filesystem::path(path), std::ios::binary};
    Need(in.good(), "open explicit baseline PE");
    Byte header[4096]{}; in.read(reinterpret_cast<char*>(header), sizeof(header));
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(header);
    Need(dos->e_magic == IMAGE_DOS_SIGNATURE, "baseline MZ");
    Need(dos->e_lfanew > 0 && std::size_t(dos->e_lfanew) + sizeof(IMAGE_NT_HEADERS32) < sizeof(header), "NT header bounds");
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(header + dos->e_lfanew);
    Need(nt->Signature == IMAGE_NT_SIGNATURE && nt->OptionalHeader.ImageBase == 0x400000 &&
         nt->OptionalHeader.Magic == IMAGE_NT_OPTIONAL_HDR32_MAGIC, "baseline x86 image");
    imageSize = nt->OptionalHeader.SizeOfImage;
    // Only required original instruction/data ranges are mapped. Reserving the
    // whole PE would collide with unrelated CRT/WOW64 heaps in this process.
    image = reinterpret_cast<Byte*>(0x400000);
    Need(mapped.size()==3,"instruction ranges reserved before fixture heap allocations");
    in.clear(); in.seekg(0); disk.assign(std::istreambuf_iterator<char>(in), std::istreambuf_iterator<char>());
    dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(disk.data());
    nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(disk.data() + dos->e_lfanew);
    const auto* sections = IMAGE_FIRST_SECTION(nt);
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i) {
        const auto& s = sections[i];
        Need(std::size_t(s.PointerToRawData) + s.SizeOfRawData <= disk.size() &&
            std::size_t(s.VirtualAddress) + s.SizeOfRawData <= imageSize, "section bounds");
        const std::uintptr_t start = reinterpret_cast<std::uintptr_t>(image + s.VirtualAddress), end = start + s.SizeOfRawData;
        for (const auto& range : mapped) {
            const auto left = (std::max)(start,reinterpret_cast<std::uintptr_t>(range.first));
            const auto right = (std::min)(end,reinterpret_cast<std::uintptr_t>(range.first)+range.second);
            if (left < right) std::memcpy(reinterpret_cast<void*>(left), disk.data()+s.PointerToRawData+left-start,right-left);
        }
    }
    const qqt_practice_latency::Image view{image, imageSize};
    Need(Layout(view), "actual PE owner/FA4/flame/HP caller signatures");
    for (const auto site : AddSites) {
        auto* changed = reinterpret_cast<Byte*>(site - 9); *changed ^= 1;
        Need(!Layout(view), "every AddFlame caller ABI is pinned"); *changed ^= 1;
    }
    auto* changed = reinterpret_cast<Byte*>(0x607bf7); *changed ^= 1;
    Need(!Layout(view), "HP after-calculation layout rejects changed input"); *changed ^= 1;
    Done("baseline exact executable caller signatures; changed layouts fail closed");
}
static void Word(std::vector<Byte>& bytes, std::uint32_t value) {
    const auto* p = reinterpret_cast<const Byte*>(&value); bytes.insert(bytes.end(), p, p+4);
}
static void Mov(std::vector<Byte>& bytes, Byte opcode, const void* ptr) { bytes.push_back(opcode); Word(bytes, std::uint32_t(reinterpret_cast<std::uintptr_t>(ptr))); }
static void Run(std::uintptr_t code, void* ebp, void* esi, void* edi, void* ebx, unsigned edx = 0) {
    auto* page = static_cast<Byte*>(VirtualAlloc(nullptr, 4096, MEM_RESERVE | MEM_COMMIT, PAGE_EXECUTE_READWRITE));
    Need(page != nullptr, "allocate independent x86 call fixture");
    std::vector<Byte> bytes{0x55,0x53,0x56,0x57};
    Mov(bytes, 0xbd, ebp); Mov(bytes, 0xbe, esi); Mov(bytes, 0xbf, edi); Mov(bytes, 0xbb, ebx);
    bytes.push_back(0xba); Word(bytes, edx);
    bytes.push_back(0xf9); // carry is set before entering the original producer
    bytes.push_back(0xb8); Word(bytes, std::uint32_t(code)); bytes.insert(bytes.end(), {0xff,0xd0});
    bytes.insert(bytes.end(), {0x5f,0x5e,0x5b,0x5d,0xc3});
    std::memcpy(page, bytes.data(), bytes.size()); FlushInstructionCache(GetCurrentProcess(), page, bytes.size());
    reinterpret_cast<void(__cdecl*)()>(page)();
    VirtualFree(page, 0, MEM_RELEASE);
}
static Byte* Frame() { return frameSpace + 0x100; }
static void SetupNative() {
    Stop(); Need(Arm(Config()), "arm native observer fixture");
    std::memset(game,0,sizeof(game)); std::memset(rule,0,sizeof(rule));
    std::memset(actor,0,sizeof(actor)); std::memset(stats,0,sizeof(stats));
    std::memset(frameSpace,0,sizeof(frameSpace)); std::memset(packet,0,sizeof(packet));
    std::memset(nativeFlame,0,sizeof(nativeFlame));
    Put<void*>(reinterpret_cast<void*>(0x80724c),0,game);
    Put<std::uint32_t>(game,0x10,99); Put<std::uint32_t>(game,0x14,500001); Put<std::uint32_t>(game,0x18,1602);
    Put<std::uint32_t>(game,8,1);
    Put<void*>(game,0x4ea4,rule); Put<std::uint32_t>(rule,8,12); Put<void*>(rule,4,game);
    Put<void*>(game,0x4b34,actor); Put<void*>(game,0x4b40,actor); Put<void*>(game,0x2258,packet);
    Put<std::uint32_t>(game,0x4b48,5000);
    Put<std::uintptr_t>(actor,0,0x7a1f54); Put<std::uint16_t>(actor,0x328,FirstNPC);
    Put<void*>(actor,0x3fc,game+0x1310); Put<void*>(actor,0x400,stats); Put<int>(actor,0x938,20);
    Put<std::uint32_t>(stats,0xe0,100 ^ 0x1234);
    packet[6] = 1; Put<std::uint16_t>(packet,7,2); Put<std::uint32_t>(packet,9,0xffff1234);
    const Byte rest[]{9,4,5,2,6,1,8}; std::memcpy(packet+13,rest,sizeof(rest));
    Put<void*>(Frame(),12,packet); Put<void*>(Frame(),8,nativeFlame); Put<std::uint32_t>(nativeFlame,0x24,50);
    cellFlames[0] = reinterpret_cast<std::uintptr_t>(nativeFlame);
    originalCalls = 0; originalRegisters = {}; originalFlags = 0;
}
static void CheckOriginalOwner() {
    auto* page = static_cast<Byte*>(VirtualAlloc(nullptr,4096,MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE));
    Need(page != nullptr, "owner instruction scratch");
    std::memcpy(page,reinterpret_cast<void*>(0x6085b8),15); page[15] = 0xc3;
    Byte bubble[64]{}, source[16]{}; Put<std::uint16_t>(source,0,0x1234); Put<std::uint32_t>(source,2,0xfedcba98);
    Run(reinterpret_cast<std::uintptr_t>(page),Frame(),source,bubble,nullptr);
    Need(Read<std::uint16_t>(bubble,0x1c)==0x1234 && Read<std::uint32_t>(bubble,0x24)==0xfedcba98,
        "actual FA3 machine instructions store real owner and timestamp");
    std::memcpy(page,reinterpret_cast<void*>(0x5d43ef),8); page[8] = 0xc3;
    // The original serialized-entry copy consumes EAX, so prepend MOV EAX.
    std::memmove(page+5,page,9); page[0]=0xb8; Put<std::uint32_t>(page,1,reinterpret_cast<std::uint32_t>(bubble));
    Byte entry[32]{}; Run(reinterpret_cast<std::uintptr_t>(page),Frame(),entry,nullptr,nullptr);
    Need(Read<std::uint16_t>(entry,0x10)==0x1234, "actual explosion builder retains bubble owner");
    VirtualFree(page,0,MEM_RELEASE);
    Done("actual FA3 and explosion-builder machine bytes prove owner, independent of host");
}
static void CheckInstallationTransaction() {
    const qqt_practice_latency::Image view{image,imageSize};
    std::array<std::uintptr_t,12> addresses{};
    for(unsigned i=0;i<9;++i) addresses[i]=AddSites[i];
    addresses[9]=0x5f6f32; addresses[10]=0x607c05; addresses[11]=0x607bec;
    std::array<std::array<Byte,5>,12> originals{};
    for(unsigned i=0;i<12;++i) std::memcpy(originals[i].data(),reinterpret_cast<void*>(addresses[i]),5);
    for(unsigned failure=0;failure<12;++failure) {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view,transaction) && transaction.size()==12,"all twelve sites preflight before writing");
        Need(!transaction.commit(int(failure)),"injected write failure rejects transaction");
        for(unsigned i=0;i<12;++i) Need(!std::memcmp(originals[i].data(),reinterpret_cast<void*>(addresses[i]),5),"every earlier branch restored on failure");
    }
    {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view,transaction) && !transaction.commit(-1,0),"page protection failure before first write");
    }
    {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view,transaction) && transaction.commit(),"actual production transaction commits in own mapped process only");
        for(unsigned i=0;i<9;++i) Need(view.branch(addresses[i],reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageAddHook),0xe8),"exact Add callback target");
        Need(view.branch(0x5f6f32,reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageRemoveHook),0xe8) &&
            view.branch(0x607c05,reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageHPHook),0xe8),"exact remove/final-HP callback targets");
        Need(view.branch(0x607bec,reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageBeforeHPHook),0xe8) &&
             view.branch(0x607be7,0x5aa8e8,0xe8),"original protected HP getter call unchanged; capture only after it returns");
    }
    for(unsigned i=0;i<12;++i) std::memcpy(reinterpret_cast<void*>(addresses[i]),originals[i].data(),5);
    Need(Layout(view),"original callers unchanged after standalone restoration");
    Done("actual twelve-site transaction preflight, per-write rollback/protection failures, original HP getter unchanged");
}
static void CheckAddHooks() {
    Jump(0x5e5858,reinterpret_cast<std::uintptr_t>(&OriginalAdd));
    Jump(0x5e5935,reinterpret_cast<std::uintptr_t>(&OriginalRemove));
    SetupNative();
    {
        const auto site=AddSites[0]; Byte old[5]{}; std::memcpy(old,reinterpret_cast<void*>(site+5),5);
        *reinterpret_cast<Byte*>(site+5)=0xc3;
        Run(site-9,Frame(),packet+15,game+0x1310,game+0x1310);
        const auto pointer=reinterpret_cast<std::uintptr_t>(nativeFlame); const std::uint32_t raw=50;
        Need(State().ledger.Observe(Hit(),&pointer,&raw,1),"original-only control is observed");
        Report report{}; Need(Peek(report) && (report.flags&MissingLineage),"original unhooked AddFlame has no owner proof and cannot grant damage bonus");
        std::memcpy(reinterpret_cast<void*>(site+5),old,5);
        std::puts("CONTROL_REJECT unhooked original flame registration has no owner attribution; candidate is checked below");
    }
    for (const auto site : AddSites) {
        SetupNative();
        Byte old[5]{}; std::memcpy(old,reinterpret_cast<void*>(site+5),5);
        Call(site,reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageAddHook)); *reinterpret_cast<Byte*>(site+5)=0xc3;
        Run(site-9,Frame(),packet+15,game+0x1310,game+0x1310);
        Need(originalCalls==1 && originalRegisters.ecx==reinterpret_cast<std::uint32_t>(game+0x229c) &&
             originalArgument==nativeFlame,
             "native AddFlame thiscall and argument forwarded once");
        Need((originalFlags & 1) && originalRegisters.esi==reinterpret_cast<std::uint32_t>(packet+15) &&
             originalRegisters.ebp==reinterpret_cast<std::uint32_t>(Frame()), "all original registers and carry preserved before original call");
        const std::uint32_t raw=50; const std::uintptr_t pointer=reinterpret_cast<std::uintptr_t>(nativeFlame);
        auto& state=State(); Need(state.ledger.Observe(Hit(),&pointer,&raw,1), "hook-captured lineage usable");
        Report report{}; Need(Peek(report) && report.flags==0 && report.contributors[0].bomb.owner==2 &&
             report.contributors[0].bomb.clientTime==0xffff1234, "entry owner/time follow original FA4, not host");
        std::memcpy(reinterpret_cast<void*>(site+5),old,5);
    }
    Done("all nine actual AddFlame producer prefixes execute through compiled observer x86 thunk");
}
static Byte threatPlayers[2][0x400]{};
static void* __thiscall ThreatLookupFixture(void* world,std::uint16_t owner) {
    if (world != game+0x1310 || owner < 1 || owner > 2) return nullptr;
    return threatPlayers[owner-1];
}
static void SetupThreatPlayers() {
    std::memset(threatPlayers,0,sizeof(threatPlayers));
    for(unsigned i=0;i<2;++i) {
        Put<std::uintptr_t>(threatPlayers[i],0,0x7a1e60);
        Put<std::uint16_t>(threatPlayers[i],0x328,std::uint16_t(i+1));
    }
    Put<std::uint32_t>(actor,0x8a8,1);
    Put<void*>(actor,0x8e4,threatPlayers[0]);
}
static void CheckThreatCapture() {
    SetupNative(); SetupThreatPlayers();
    std::uint16_t owner=99;
    Need(CaptureThreat(State().ledger,actor,game+0x1310,owner,ThreatLookupFixture) && owner==1,
        "capture current target using the reviewed scene lookup contract");
    Put<void*>(actor,0x8e4,threatPlayers[1]);
    Need(CaptureThreat(State().ledger,actor,game+0x1310,owner,ThreatLookupFixture) && owner==2,
        "next hit follows a changed threat target, not the bubble owner");
    Put<std::uint16_t>(threatPlayers[1],0x328,99);
    Need(!CaptureThreat(State().ledger,actor,game+0x1310,owner,ThreatLookupFixture),"outsider rejected");
    Put<std::uint16_t>(threatPlayers[1],0x328,1);
    Need(!CaptureThreat(State().ledger,actor,game+0x1310,owner,ThreatLookupFixture),"stale pointer cannot borrow live ID");
    Put<void*>(actor,0x8e4,nullptr);
    Need(CaptureThreat(State().ledger,actor,game+0x1310,owner,ThreatLookupFixture) && owner==0,"known absent target");
    Put<std::uintptr_t>(actor,0,0x7a1f58);
    Need(!CaptureThreat(State().ledger,actor,game+0x1310,owner,ThreatLookupFixture),"unreviewed layout is unknown, not absent");
    Put<std::uintptr_t>(actor,0,0x7a1f54); Put<std::uint32_t>(actor,0x8a8,2);
    Need(!CaptureThreat(State().ledger,actor,game+0x1310,owner,ThreatLookupFixture),"unreviewed chase mode is unknown, not absent");
    Done("v2 current-target capture, target changes, scene lookup, outsider, stale identity and unknown layout");
}
static void CheckNativeHP(bool threat=false) {
    // Redirect only the copied call within our owned mapped range. The PE's
    // 0x40a66e import thunk is deliberately not mapped or touched.
    Call(0x607bc6,reinterpret_cast<std::uintptr_t>(&IsNPC));
    Call(0x607bec,reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageBeforeHPHook));
    // HP getter's protected-value integrity callback has no game state to
    // inspect in this standalone fixture. Only that boundary is a no-op;
    // the original getter's read/XOR and the damage/defence/clamp bytes run.
    Jump(0x5bdbc4,reinterpret_cast<std::uintptr_t>(&IntegrityBoundary));
    for (const auto hp : {100,20}) {
        SetupNative();
        Byte oldLookup[5]{};
        if(threat) {
            Stop(); auto binding=Config(); binding.version=2; Need(Arm(binding),"arm v2 native HP fixture");
            SetupThreatPlayers();
            std::memcpy(oldLookup,reinterpret_cast<void*>(0x5a287f),sizeof(oldLookup));
            Jump(0x5a287f,reinterpret_cast<std::uintptr_t>(&ThreatLookupFixture));
        }
        Put<std::uint32_t>(stats,0xe0,std::uint32_t(hp ^ 0x1234));
        damageIntegrityCalls=0;
        State().ledger.Add(reinterpret_cast<std::uintptr_t>(nativeFlame),DecodeBomb(packet+7),50);
        Put<void*>(Frame(),-0x38,cellFlames); Put<void*>(Frame(),-0x34,cellFlames+1);
        Put<std::uint16_t>(Frame(),-0x1c,FirstNPC); Put<std::uint32_t>(Frame(),-0x1a,5000);
        Put<std::uint16_t>(Frame(),-0x16,220); Put<std::uint16_t>(Frame(),-0x14,180);
        Put<Byte>(Frame(),-0x12,0); Put<std::uint32_t>(Frame(),-0x10,12);
        auto* finish=reinterpret_cast<Byte*>(0x607bfb); Byte saved[16]{}; std::memcpy(saved,finish,16);
        // The original HP calculation stops immediately before dispatch;
        // call the production observation thunk, then return to this harness.
        finish[0]=0xbe; Put<std::uint32_t>(finish,1,0x10f4); // original overwrites ESI with schema
        finish[5]=0xe8; Put<std::uint32_t>(finish,6,std::uint32_t(reinterpret_cast<std::uintptr_t>(&qqtAdventureDamageHPHook)-0x607c00-5));
        finish[10]=0xc3;
        Jump(0x5a1de1,reinterpret_cast<std::uintptr_t>(&OriginalRemove));
        // The packet factory is cdecl and receives two args in production.
        // The scratch observer call has none, so its terminal tail is RET.
        *reinterpret_cast<Byte*>(0x5a1de1)=0xc3;
        Run(0x607b6e,Frame(),actor,nullptr,game+0x1310,50);
        Report report{}; Need(Peek(report),"actual computed HP observation produced");
        Need(damageIntegrityCalls==2,"observer never adds an extra protected HP getter/integrity invocation");
        const unsigned expected=hp>30?unsigned(hp-30):0;
        Need(report.before==hp && report.after==expected && report.nativeRaw==50 && report.fullRaw==50 && report.flags==0,
            "actual native raw50 minus defence20 capped by actual HP");
        Share shares[MaxOwners]{}; const auto n=Allocate(report,shares);
        Need(n==1 && Amount(shares,n,threat?1:2)==hp-expected,"effective HP loss goes to current target in v2 and bubble owner in v1");
        if(threat) {
            Need(report.version==2 && report.threatPlayer==1,"pre-HP native capture reaches the actual report");
            std::memcpy(reinterpret_cast<void*>(0x5a287f),oldLookup,sizeof(oldLookup));
        }
        std::memcpy(finish,saved,16);
    }
    Done("actual x86 HP getter/read-XOR, defence and overkill/clamp flow with explicit integrity/NPC-classification boundaries");
}
static void CheckReturnedHPBoundaries() {
    SetupNative();
    Registers saved{}; saved.ebx=reinterpret_cast<std::uint32_t>(game+0x1310);
    saved.esi=reinterpret_cast<std::uint32_t>(actor); saved.eax=100;
    for(unsigned i=0;i<16;++i) {
        saved.ebp=0x1000+i*16; qqtAdventureDamageBeforeHP(&saved);
        Need(State().ledger.Faults()==0,"sixteen bounded original-return samples");
    }
    saved.ebp=0x5000; qqtAdventureDamageBeforeHP(&saved);
    Need(State().ledger.Faults()&BadHP,"extra in-flight HP sample cannot evict earlier evidence silently");
    SetupNative(); saved.ebp=reinterpret_cast<std::uint32_t>(Frame()); saved.eax=0xffff;
    qqtAdventureDamageBeforeHP(&saved);
    Need(State().ledger.Faults()&BadHP,"negative original signed HP is unknown, not huge damage");
    SetupNative(); saved.ebp=reinterpret_cast<std::uint32_t>(Frame()); saved.eax=100;
    qqtAdventureDamageBeforeHP(&saved);
    const auto arm=std::string("QQT_ADAMAGE1|A|")+std::string(32,'1')+"|500001|1602|23|1,2,3";
    Need(Control(arm.c_str()),"duplicate A during native calculation accepted");
    Need(State().before[0].frame==saved.ebp,"duplicate A does not erase in-flight original HP");
    auto next=Config('2'); next.gameID=500002;
    Need(Arm(next) && !State().before[0].frame,"new stage clears old in-flight original HP samples");
    Done("fixed returned-HP frame table, signed HP validation and exact A/scene lifecycle");
}
static void CheckSceneLifetime() {
    SetupNative(); auto& state=State(); Need(Context(state,game),"initial scene accepted");
    Put<std::uint32_t>(game,0x10,100); Need(!Context(state,game) && (Status().flags & SceneChanged),"epoch change never reuses old flames");
    SetupNative(); Need(Context(state,game),"scene setup"); Put<void*>(game,0x2258,actor);
    Need(!Context(state,game),"new grid head invalidates scope");
    SetupNative(); Need(Context(state,game),"scene setup2"); Put<std::uint32_t>(game,0x4b48,4999);
    Need(!Context(state,game),"scene clock rollback invalidates scope");
    SetupNative(); Put<void*>(game,0x4b40,packet); Need(!Context(state,game) && (Status().flags & SceneChanged),"non-arbitrator does not record host credit");
    Done("game epoch/grid/clock/arbitrator lifecycle is fail-closed and bounded");
}
static std::string Notice(char type,char token='1',const char* suffix="") {
    return std::string("QQT_ADAMAGE1|")+type+'|'+std::string(32,token)+suffix;
}
static bool Capture(const std::string& text,std::uint32_t source=0,std::uint32_t identity=0x4000) {
    Byte data[0x420]{}; Need(text.size()<=500,"notice fixture within native bound");
    Put<std::uint16_t>(data,4,std::uint16_t(text.size())); std::memcpy(data+6,text.data(),text.size());
    Put<std::uint32_t>(data,0x406,source); Put<std::uint32_t>(data,0x40a,identity);
    return QqtAdventureNotices::Capture(data);
}
static void QueueNativeHit() {
    const auto pointer=reinterpret_cast<std::uintptr_t>(nativeFlame); const std::uint32_t raw=50;
    State().ledger.Add(pointer,Source(2),raw);
    Need(State().ledger.Observe(Hit(),&pointer,&raw,1),"queue native fixture hit");
}
static void CheckAuthenticatedControl() {
    SetupNative(); Stop();
    const auto arm=Notice('A','1',"|500001|1602|23|1,2,3");
    Need(!Capture(arm,1,0x4000) && !State().ledger.Armed(),"player Source1 A cannot arm");
    Need(!Capture(arm,0,1) && !State().ledger.Armed(),"nonofficial identity A cannot arm");
    Need(Capture(arm) && State().ledger.Armed(),"official Capture arms immediately before any draw");
    Need(QqtAdventureNotices::pending.empty(),"damage control never enters ordinary Python chat queue");
    QueueNativeHit(); Need(Capture(arm) && State().ledger.Pending()==1,"duplicate official A keeps evidence");
    Need(Capture(Notice('Q','2')) && !State().ledger.Sealed(),"wrong nonce Q cannot seal");
    Need(Capture(Notice('S','2',"|1|1")) && State().ledger.Pending()==1,"wrong nonce S cannot clear");
    Need(Capture(Notice('Q')) && State().ledger.Sealed(),"matching official Q seals immediately");
    Need(Capture(Notice('S','1',"|1|1")) && State().ledger.Armed(),"S cannot clear unacknowledged queue");
    Need(Capture(Notice('K','2',"|1")) && State().ledger.Pending()==1,"wrong nonce K cannot pop");
    Need(Capture(Notice('K','1',"|1")) && !State().ledger.Pending(),"matching K alone pops");
    Need(Capture(Notice('S','1',"|1|1")) && !State().ledger.Armed(),"matching complete S closes stage");
    Need(!Control(arm.c_str()) && !State().ledger.Armed(),"just-retired official A cannot reopen same nonce");
    Need(QqtAdventureNotices::pending.empty(),"all native audit controls consumed outside chat");
    Done("real authenticated Source/Identity Capture immediate A/K/Q/S, no public-chat arm or stale nonce");
}
static void CheckCodecAndPacing(const std::filesystem::path& output) {
    Start(); const std::uintptr_t pointer=1000; const std::uint32_t raw=50;
    core.Add(pointer,Source(2),raw); core.Observe(Hit(),&pointer,&raw,1);
    Report one{}; Need(core.Peek(one),"one generated report");
    Byte bytes[MaximumReportBytes]{}; const auto count=Encode(one,bytes);
    Need(count==58 && bytes[0]==1 && bytes[23]==0 && bytes[38]==1,"wire39+19 exact header");
    Need(bytes[39]==0 && bytes[40]==2 && bytes[41]==0xff && bytes[42]==0xff && bytes[43]==0x12 && bytes[44]==0x34,
        "full original FA4 owner/clientTime network endian");
    Runtime::Transmission transmission{}; char line[500]{};
    Need(Emit(core,transmission,false,0,1000,line,sizeof(line)) && QqtFeatureCommands::Allowed(line),"one complete sub500 allowlisted command");
    const std::string first=line;
    Need(!Emit(core,transmission,false,0,1349,line,sizeof(line)),"no same-part resend before350ms");
    Need(Emit(core,transmission,false,0,1350,line,sizeof(line)) && first==line,"350ms exact retry byte identical");
    std::filesystem::create_directories(output);
    { std::ofstream f(output/"one-hit.bin",std::ios::binary); f.write(reinterpret_cast<const char*>(bytes),count); }
    { std::ofstream f(output/"one-hit-parts.txt",std::ios::binary); f<<first<<'\n'; }
    Need(core.Ack(1),"ACK consumes current generated head"); core.Seal();
    Need(Emit(core,transmission,false,0,1400,line,sizeof(line)) && std::strstr(line," Z|") && std::strlen(line)<500,"only drained sealed stage emits Z");
    Need(!Emit(core,transmission,false,0,1749,line,sizeof(line)) && Emit(core,transmission,false,0,1750,line,sizeof(line)),"Z retry paced350ms");
    Start(); std::uintptr_t pointers[64]{}; std::uint32_t weights[64]{};
    for(unsigned i=0;i<64;++i) { pointers[i]=1000+i*16; weights[i]=1; core.Add(pointers[i],Source(std::uint16_t(i%3+1),i+1),1); }
    Need(core.Observe(Hit(64,0,64),pointers,weights,64),"maximum real ledger contributors");
    Report maximum{}; core.Peek(maximum); const auto full=Encode(maximum,bytes);
    Need(full==1255 && bytes[38]==64,"maximum exact1255B binary");
    { std::ofstream f(output/"max-hit.bin",std::ios::binary); f.write(reinterpret_cast<const char*>(bytes),full); }
    std::ofstream parts(output/"max-hit-parts.txt",std::ios::binary); transmission={};
    for(unsigned i=0;i<7;++i) {
        Need(Emit(core,transmission,false,0,2000,line,sizeof(line)),"seven distinct bounded parts");
        Need(std::strlen(line)<500 && QqtFeatureCommands::Allowed(line),"every maximum part fits real sender strict bound");
        const auto marker=std::string("|1|")+std::to_string(i)+"|7|";
        Need(std::string(line).find(marker)!=std::string::npos,"part numbering/sequence/total exact"); parts<<line<<'\n';
    }
    Need(!Emit(core,transmission,false,0,2349,line,sizeof(line)) && Emit(core,transmission,false,0,2350,line,sizeof(line)),"maximum part cycle350ms wait");
    Done("actual binary39/19B vectors, all7 strict native-sized parts, no eager retries and drain-before-Z");
}
static void CheckThreatCodec(const std::filesystem::path& output) {
    SetupNative(); Stop();
    Need(QqtFeatureCommands::Allowed("/qqt pve-damage ready 2"),"v2 capability passes the real feature allowlist");
    Need(Capture(Notice('A','1',"|500001|1602|23|1,2,3|2")) && State().ledger.Bound().version==2,
        "authenticated A explicitly selects v2");
    const auto downgrade=Notice('A','1',"|500001|1602|23|1,2,3");
    Need(Capture(downgrade) && !Control(downgrade.c_str()) && State().ledger.Bound().version==2,
        "same-token downgrade is consumed privately but cannot re-arm legacy");
    for(unsigned count:{1u,64u}) {
        core.Stop(); auto binding=Config(); binding.version=2; Need(core.Arm(binding),"arm codec v2");
        std::uintptr_t pointers[64]{}; std::uint32_t weights[64]{};
        for(unsigned i=0;i<count;++i) {
            pointers[i]=1000+i*16;weights[i]=1;
            core.Add(pointers[i],Source(std::uint16_t(i%3+1),i+1),1);
        }
        auto hit=Hit(std::uint16_t(count),0,std::uint16_t(count)); hit.threatPlayer=3;
        Need(core.Observe(hit,pointers,weights,count),"v2 exact lineage retained");
        Report report{};Need(core.Peek(report),"v2 report queued");
        Byte bytes[MaximumReportBytes]{};const auto size=Encode(report,bytes);
        Need(size==ThreatHeaderBytes+count*ContributorBytes && bytes[0]==2 && bytes[39]==0 && bytes[40]==3,
            "v2 target field and exact header41 boundary");
        const auto name=count==1?"threat-one-hit":"threat-max-hit";
        {std::ofstream f(output/(std::string(name)+".bin"),std::ios::binary); f.write(reinterpret_cast<const char*>(bytes),size);}
        std::ofstream parts(output/(std::string(name)+"-parts.txt"),std::ios::binary);
        Runtime::Transmission send{};char line[500]{};
        for(unsigned i=0;i<(size+PartBytes-1)/PartBytes;++i) {
            Need(Emit(core,send,false,0,2000,line,sizeof(line)) && std::strlen(line)<500 && QqtFeatureCommands::Allowed(line),
                "v2 fragments stay within the original sender and bounded transport");
            parts<<line<<'\n';
        }
    }
    Done("v2 authenticated negotiation, no token downgrade, native41/19B reports and bounded7-part maximum");
}
static void CheckTwoStagesAndStatus() {
    SetupNative(); installed=true; QueueNativeHit();
    Need(Control(Notice('Q').c_str()),"seal first stage");
    auto second=Config('2'); second.gameID=500002; second.mapID=1634;
    Need(Arm(second),"new stage can arm while previous drains");
    Need(State().hasClosing && State().closing.Pending()==1 && State().ledger.Pending()==0,"old evidence retained in fixed closing slot");
    auto view=GetStatus(); Need(view.armed==1 && view.pending==1 && view.sealed==1,"status includes closing queue/seal");
    Put<void*>(reinterpret_cast<void*>(0x80724c),0,nullptr);
    char command[500]{}; Need(PollAt(command,sizeof(command),1000) && std::strstr(command,std::string(32,'1').c_str()),"room/no-game context can drain old stage");
    Need(!Control(Notice('K','3',"|1").c_str()) && State().closing.Pending()==1,"other nonce never clears closing");
    auto third=Config('3'); third.gameID=500003; third.mapID=214;
    Need(!Arm(third) && (State().extraFaults&QueueFull) && State().closing.Pending()==1,"third unfinished stage cannot silently evict");
    Need(Control(Notice('K','1',"|1").c_str()),"old stage ACK routes by nonce");
    Need(PollAt(command,sizeof(command),1100) && std::strstr(command," Z|") && std::strstr(command,"|16|0"),"capacity fault is explicit in closing footer");
    Need(!Control(Notice('S','1',"|1|1").c_str()),"capacity fault never reported known");
    Need(Control(Notice('S','1',"|1|0").c_str()) && !State().hasClosing && State().ledger.Armed(),"unknown prior S does not clear current");
    Need(Control(Notice('X','2',"|3").c_str()) && State().rejected && (State().ledger.Faults()&ServerRejected),"irrecoverable X stops only this audit stage");
    Need(!PollAt(command,sizeof(command),1500),"X stops repeated invalid head uploads");
    Need(Control(Notice('S','2',"|0|0").c_str()) && !State().ledger.Armed(),"server unknown S concludes rejected stage");
    SetupNative(); QueueNativeHit(); Abort();
    Need(!State().ledger.Armed() && !State().hasClosing && !GetStatus().pending,"account Abort clears both scopes without ACK/footer");
    Done("current+closing bounded stages, room drain, nonce ACK/X/S, third-stage failure and account abort");
}
static void CheckReadyAndParsing() {
    SetupNative(); Stop(); installed=true;
    char line[500]{};
    Need(PollAt(line,sizeof(line),1000) && !std::strcmp(line,"/qqt pve-damage ready 2"),"ordinary online arbitrator declares v2 capability");
    Need(!PollAt(line,sizeof(line),5999),"no ready before5seconds");
    Need(PollAt(line,sizeof(line),6000),"ready exact5second retry");
    Put<std::uint32_t>(rule,8,8); Need(!GetStatus().ready && !PollAt(line,sizeof(line),12000),"competitive never sends ready");
    Put<std::uint32_t>(rule,8,12); Put<std::uint32_t>(game,8,0);
    Need(!GetStatus().ready,"offline never ready"); Put<std::uint32_t>(game,8,1);
    Put<void*>(game,0x4b40,packet); Need(!GetStatus().ready,"secondary never ready"); Put<void*>(game,0x4b40,actor);
    for(const auto& bad : {Notice('A','z',"|500001|1602|23|1,2,3"),Notice('A','1',"|-1|1602|23|1,2,3"),
         Notice('A','1',"|4294967296|1602|23|1,2,3"),Notice('A','1',"|500001|1602|23|1,1"),
         Notice('A','1',"|500001|1602|257|1,2,3"),Notice('A','1',"|500001|1602|23|1,2,3|extra")})
        Need(!Control(bad.c_str()) && !State().ledger.Armed(),"malformed arm cannot partially change state");
    Need(!Control(std::string(500,'x').c_str()),"oversize control rejected");
    Done("real game/rule/online/arbitrator readiness,5s pacing, strict malformed-control parsing");
}
static void CheckFutureStageArm() {
    SetupNative(); Stop();
    Put<void*>(reinterpret_cast<void*>(0x80724c),0,nullptr);
    const auto future=Notice('A','2',"|500002|1634|23|1,2,3");
    Need(Capture(future) && State().ledger.Armed() && !State().scope,"authenticated future A is retained before GAME_BEGIN context exists");
    Need(!Context(State(),game) && !State().ledger.Faults(),"old room/wire does not poison future stage before first matching context");
    Put<void*>(reinterpret_cast<void*>(0x80724c),0,game);
    Put<std::uint32_t>(game,0x14,500002); Put<std::uint32_t>(game,0x18,1634); Put<std::uint32_t>(game,0x10,100);
    Need(Context(State(),game) && !State().ledger.Faults(),"first real matching context captures zero-prefix future stage");
    Done("same FIFO future A accepted before native context, old context ignored until exact stage matches");
}
static LONG CALLBACK DiagnosticFault(EXCEPTION_POINTERS* e) {
        std::fprintf(stderr,"HARNESS_EXCEPTION code=%08lx eip=%08lx eax=%08lx ebx=%08lx ecx=%08lx edx=%08lx esp=%08lx ebp=%08lx\n",
            e->ExceptionRecord->ExceptionCode,e->ContextRecord->Eip,e->ContextRecord->Eax,e->ContextRecord->Ebx,
            e->ContextRecord->Ecx,e->ContextRecord->Edx,e->ContextRecord->Esp,e->ContextRecord->Ebp);
    return EXCEPTION_CONTINUE_SEARCH;
}
int wmain(int argc,wchar_t** argv) {
    ReserveInstructionRanges();
    std::setvbuf(stdout,nullptr,_IONBF,0);
    AddVectoredExceptionHandler(1,&DiagnosticFault);
    Need(argc==3,"explicit read-only Client.exe and small vectors output required");
    Load(argv[1]);
    CheckBindings(); CheckAllocation(); CheckUnknown(); CheckDomainsAndGaps(); CheckBounds(); CheckLongLife();
    CheckOriginalOwner(); CheckInstallationTransaction(); CheckAddHooks(); CheckNativeHP(); CheckSceneLifetime();
    CheckAuthenticatedControl(); CheckCodecAndPacing(std::filesystem::path(argv[2]));
    CheckThreatCodec(std::filesystem::path(argv[2]));
    CheckTwoStagesAndStatus(); CheckReadyAndParsing();
    CheckReturnedHPBoundaries(); CheckFutureStageArm();
    CheckThreatCapture(); CheckNativeHP(true);
    std::printf("{\"status\":\"PASS\",\"cases\":%u,\"assertions\":%u,\"ledger_bytes\":%zu,\"runtime_bytes\":%zu,\"real_game\":false,\"native_report_wire_enabled\":false}\n",cases,assertions,sizeof(Ledger),sizeof(Runtime));
    Stop(); for (const auto& range : mapped) VirtualFree(range.first,0,MEM_RELEASE); return 0;
}

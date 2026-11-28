#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cstdint>
static std::uint64_t regionQueries = 0;
static SIZE_T WINAPI CountedVirtualQuery(LPCVOID address, PMEMORY_BASIC_INFORMATION info, SIZE_T size) {
    ++regionQueries; return ::VirtualQuery(address, info, size);
}
#define VirtualQuery CountedVirtualQuery
#include "adventure_player_regions.h"
#undef VirtualQuery
#include <cstdio>
#include <cstdlib>
#include <fstream>
#include <iterator>
#include <vector>

namespace R = QqtAdventurePlayerRegions;
static_assert(sizeof(void*) == 4, "execute the native x86 thiscall/fastcall bridge");
static unsigned checks = 0, cases = 0;
static void Need(bool value, const char* message) {
    ++checks;
    if (!value) { std::fprintf(stderr, "FAIL: %s\n", message); std::exit(2); }
}
template<class T> static void Put(void* p, unsigned offset, T value) {
    std::memcpy(static_cast<unsigned char*>(p) + offset, &value, sizeof(value));
}
static unsigned char game[0x5200], manager[0xb0], player[0x1000], rule[12];
// Reserve native instruction/IAT addresses in this fixture's PE before the CRT
// creates a heap. Late VirtualAlloc at these addresses depends on heap ASLR.
__attribute__((section(".qqtfixture"),used)) static unsigned char nativeSpace[0x580000];
static void* World() { return game + 0x1310; }
static const R::Rect locked{4, 2, 5, 5};
static unsigned char originalCall[5];
static bool failRedirect = false;
static bool Redirect(std::uintptr_t address, std::uintptr_t old, void* target, unsigned char opcode) {
    Need(address == R::callsite && old == R::nativeGetter && opcode == 0xe8, "one scoped native callsite");
    if (failRedirect) return false;
    unsigned char patch[5]{0xe8};
    const std::uint32_t delta = static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(target) - address - 5);
    std::memcpy(patch + 1, &delta, 4);
    std::memcpy(reinterpret_cast<void*>(address), patch, 5);
    FlushInstructionCache(GetCurrentProcess(), reinterpret_cast<void*>(address), 5);
    return true;
}

static void CopyCode(const std::vector<unsigned char>& file, std::uintptr_t address, unsigned size) {
    auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(file.data());
    auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(file.data() + dos->e_lfanew);
    auto* section = IMAGE_FIRST_SECTION(nt);
    const auto rva = address - nt->OptionalHeader.ImageBase;
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i) {
        if (rva < section[i].VirtualAddress || rva + size > section[i].VirtualAddress + section[i].SizeOfRawData) continue;
        const auto offset = section[i].PointerToRawData + rva - section[i].VirtualAddress;
        Need(offset + size <= file.size(), "pinned PE section bounds");
        std::memcpy(reinterpret_cast<void*>(address), file.data() + offset, size);
        return;
    }
    Need(false, "native instruction range is in pinned Client.exe");
}
static void ReserveNative() {
    const auto first=reinterpret_cast<std::uintptr_t>(nativeSpace);
    for (std::uintptr_t base : {0x5b0000u,0x5c0000u,0x5e0000u,0x5f0000u,0x600000u,
                                0x610000u,0x620000u,0x800000u,0x860000u}) {
        Need(base>=first&&base+0x10000<=first+sizeof(nativeSpace),"native range belongs to fixture reservation");
        MEMORY_BASIC_INFORMATION info{};
        Need(VirtualQuery(reinterpret_cast<void*>(base),&info,sizeof(info))&&
            info.State==MEM_COMMIT&&info.AllocationBase==GetModuleHandleW(nullptr),"native range is our committed PE image");
        DWORD previous=0;
        Need(VirtualProtect(reinterpret_cast<void*>(base),0x10000,PAGE_EXECUTE_READWRITE,&previous)!=FALSE,"fixture instruction page writable");
    }
}
static void LoadNative(const wchar_t* path) {
    std::ifstream input(path, std::ios::binary);
    Need(static_cast<bool>(input), "open pinned Client.exe");
    std::vector<unsigned char> file{std::istreambuf_iterator<char>(input), {}};
    Need(file.size() > sizeof(IMAGE_DOS_HEADER), "nonempty PE");
    CopyCode(file, 0x5b7c16, 0x105); // complete native cell/field check, RET8
    CopyCode(file, R::nativeGetter, sizeof(R::getterSignature)); // complete rectangle copy, RET4
    CopyCode(file, 0x5c8253, sizeof(R::beginCopySignature)); // actual copied GAME_BEGIN layout evidence
    CopyCode(file, 0x6200ce, 6); // original Client _ftol import thunk
    // Other users of the same getter must remain original native calls.
    for (auto address : {0x5e80ecu,0x5f3945u,0x60867bu,0x610e45u,0x6166dcu}) CopyCode(file, address, 5);
    Need(*reinterpret_cast<const std::uint16_t*>(0x6200ce) == 0x25ff, "native _ftol import ABI");
    const auto iat = R::Read<std::uintptr_t>(reinterpret_cast<void*>(0x6200ce), 2);
    Need(iat >= 0x860000 && iat + 4 <= 0x870000, "_ftol IAT lies in owned page");
    HMODULE crt = LoadLibraryW(L"msvcrt.dll");
    Need(crt != nullptr, "same x86 CRT module");
    FARPROC ftol = GetProcAddress(crt, "_ftol");
    Need(ftol != nullptr, "actual x87 _ftol implementation");
    Put<void*>(reinterpret_cast<void*>(iat), 0, reinterpret_cast<void*>(ftol));
    std::memcpy(originalCall, reinterpret_cast<void*>(R::callsite), 5);
}
static void RestoreCall() {
    std::memcpy(reinterpret_cast<void*>(R::callsite), originalCall, 5);
    FlushInstructionCache(GetCurrentProcess(), reinterpret_cast<void*>(R::callsite), 5);
    R::installed = false;
}
static void Setup(unsigned count = 2) {
    std::memset(game, 0, sizeof(game)); std::memset(manager, 0, sizeof(manager));
    std::memset(player, 0, sizeof(player)); std::memset(rule, 0, sizeof(rule));
    Put<void*>(reinterpret_cast<void*>(0x80724c), 0, game);
    Put<int>(game, 8, 1); Put<std::uint32_t>(game, 0x14, 100001); Put<std::uint32_t>(game, 0x18, 1602);
    Put<unsigned char>(game, 0x26, static_cast<unsigned char>(count));
    for (unsigned i = 0; i < count && i < 8; ++i) Put<std::uint16_t>(game, 0x27 + i * 0x49, static_cast<std::uint16_t>(i + 1));
    Put<void*>(game, 0x4ea4, rule); Put<void*>(rule, 4, game);
    Put<std::uintptr_t>(rule, 0, 0x7a429c); Put<int>(rule, 8, 12);
    Put<void*>(World(), 0x37f8, game); Put<void*>(World(), 0x3b80, manager);
    Put<int>(World(), 0x3b78, 21); Put<int>(World(), 0x3b7c, 18);
    Put<void*>(World(), 0x3828, player);
    Put<std::uintptr_t>(player, 0, 0x7a1e60); Put<std::uint16_t>(player, 0x328, 1);
    Put<void*>(player, 0x3fc, World());
    Put<float>(player, 0x338, 8 * 40.0f + 20); Put<float>(player, 0x33c, 4 * 40.0f + 20);
    Put<void*>(manager, 0x1c, World()); Put<R::Rect>(manager, 0x20, locked);
    Put<int>(manager, 4, 0); manager[0xa4] = 0;
    for (unsigned i = 0x91c; i < 0x930; ++i) player[i] = static_cast<unsigned char>(i);
}
using CellCheck = bool (__thiscall*)(void*, int, int);
static bool Cell(int row, int col) { return reinterpret_cast<CellCheck>(0x5b7c16)(World(), row, col); }
static R::Rect Direct() {
    R::Rect value{};
    Need(R::MovementRect(manager, nullptr, &value) == &value, "same native output/result pointer");
    return value;
}
static bool Same(const R::Rect& a, const R::Rect& b) { return std::memcmp(&a, &b, sizeof(a)) == 0; }

static void InstallChecks() {
    Setup(); RestoreCall();
    Need(!R::Install(nullptr), "missing redirect leaves native call intact");
    for (auto address : {R::nativeGetter, std::uintptr_t(0x5b7c16), R::callsite + 5, std::uintptr_t(0x5c8253)}) {
        auto* byte = reinterpret_cast<unsigned char*>(address); const auto saved = *byte; *byte ^= 1;
        Need(!R::Install(Redirect), "changed contract rejects installation");
        Need(std::memcmp(originalCall, reinterpret_cast<void*>(R::callsite), 5) == 0, "rejected install never patches native call");
        *byte = saved;
    }
    failRedirect = true; Need(!R::Install(Redirect), "write failure remains uninstalled"); failRedirect = false;
    Need(R::Destination() == R::nativeGetter, "failed write preserves original destination");
    Need(R::Install(Redirect) && R::Install(Redirect), "install and retry are idempotent");
    Need(R::Destination() == reinterpret_cast<std::uintptr_t>(&R::MovementRect), "actual native CALL targets compiled adapter");
    ++cases;
}
static void OriginalVsNew() {
    RestoreCall(); Setup(2);
    Need(!Cell(4, 9) && Cell(4, 8), "native baseline blocks unopened adjacent cell");
    Need(R::Install(Redirect), "install scoped movement rule");
    const auto originalManager = std::vector<unsigned char>(manager, manager + sizeof(manager));
    const auto originalGame = std::vector<unsigned char>(game, game + sizeof(game));
    const auto originalPlayer = std::vector<unsigned char>(player, player + sizeof(player));
    Need(Cell(4, 9), "two-player game walks across unopened right boundary");
    Need(Cell(17, 20), "multiplayer movement can address full map");
    Need(!Cell(-1, 5) && !Cell(18, 5) && !Cell(4, -1) && !Cell(4, 21), "native map bounds remain enforced");
    Need(std::memcmp(manager, originalManager.data(), sizeof(manager)) == 0, "no field cursor/rectangle/all-clear mutation");
    Need(std::memcmp(game, originalGame.data(), sizeof(game)) == 0, "scene/roster/clock untouched");
    Need(std::memcmp(player, originalPlayer.data(), sizeof(player)) == 0, "player state and NPC polygon sentinel untouched");
    Setup(1); Need(!Cell(4, 9) && Cell(4, 8), "solo game retains native field gate after multiplayer scene reuse");
    ++cases;
}
static void FourEdgesAndRoster() {
    for (unsigned count = 2; count <= 8; ++count) {
        Setup(count); Need(Cell(4, 9), "2..8 initial participants bypass player field only");
        // No other live actor needs to remain in the scene. The original
        // decoded PlayerNum/IDs still establish multiplayer after deaths.
        Put<void*>(game, 0x264c, nullptr); Put<void*>(game, 0x2650, nullptr);
        Need(Cell(4, 9), "multiplayer does not downgrade when other live actors disappear");
    }
    Setup(2); Put<float>(player, 0x338, 4 * 40.0f + 20); Need(Cell(4, 3), "left edge");
    Setup(2); Put<float>(player, 0x33c, 2 * 40.0f + 20); Need(Cell(1, 8), "top edge");
    Setup(2); Put<float>(player, 0x33c, 6 * 40.0f + 20); Need(Cell(7, 8), "bottom edge");
    Setup(2); Put<std::uint16_t>(player, 0x328, 2); Need(Cell(4, 9), "non-first participant gets same movement rule");
    ++cases;
}
static void ForestAndHumanIDs() {
    // These are the actual installed BattleFields (ox,oy,w,h) and dimensions,
    // decoded from battlefield_map1800..1804.dat. Native rule is 12 in all five
    // paired map files. Human IDs are session identities, not room-seat indices.
    struct Field { unsigned map; int columns,rows; R::Rect rect; };
    const Field fields[] = {
        {1800,40,30,{4,1,14,10}}, {1800,40,30,{19,2,19,11}},
        {1800,40,30,{22,13,16,11}}, {1800,40,30,{1,11,20,17}},
        {1801,30,20,{2,2,12,16}}, {1801,30,20,{15,10,14,8}}, {1801,30,20,{15,1,14,8}},
        {1802,30,30,{3,2,18,10}}, {1802,30,30,{2,14,13,14}}, {1802,30,30,{16,16,13,13}},
        {1803,30,30,{2,2,19,14}}, {1803,30,30,{11,17,17,11}},
        {1804,30,30,{2,18,16,10}}, {1804,30,30,{2,2,9,15}}, {1804,30,30,{12,5,14,12}}
    };
    for (const auto& f:fields) for (unsigned id : {9u,511u,18117u,19999u}) {
        Setup(2);
        Put<std::uint32_t>(game,0x18,f.map);
        Put<int>(World(),0x3b78,f.columns);Put<int>(World(),0x3b7c,f.rows);
        Put<R::Rect>(manager,0x20,f.rect);
        Put<std::uint16_t>(game,0x27,static_cast<std::uint16_t>(id));
        Put<std::uint16_t>(game,0x27+0x49,static_cast<std::uint16_t>(id==19999?19998:id+1));
        Put<std::uint16_t>(player,0x328,static_cast<std::uint16_t>(id));
        Put<float>(player,0x338,f.rect.left*40.0f+20);
        Put<float>(player,0x33c,f.rect.top*40.0f+20);
        const auto managerBefore=std::vector<unsigned char>(manager,manager+sizeof(manager));
        Need(Cell(f.rect.top,f.rect.left-1),"Lost Forest human ID >8 can return across the live region edge");
        Need(Same(Direct(),R::Rect{0,0,f.columns,f.rows}),"Lost Forest uses full-map player bounds");
        Need(std::memcmp(manager,managerBefore.data(),sizeof(manager))==0,"Lost Forest NPC/region manager never changes");
        Put<unsigned char>(game,0x26,1);
        Need(!Cell(f.rect.top,f.rect.left-1),"Lost Forest solo keeps the original region restriction");
    }
    for(unsigned count=2;count<=8;++count) {
        Setup(count);
        for(unsigned i=0;i<count;++i)Put<std::uint16_t>(game,0x27+i*0x49,static_cast<std::uint16_t>(1001+i));
        Put<std::uint16_t>(player,0x328,1001);
        Need(Cell(4,9),"full legal human roster is independent of seat numbering");
    }
    ++cases;
}
static void NegativeScopes() {
    for (unsigned count : {0u,1u,9u,255u}) { Setup(count); Need(Same(Direct(), locked), "solo/invalid count retains native rectangle"); }
    Setup(); Put<std::uintptr_t>(player, 0, 0x7a1f54); Need(!Cell(4, 9), "NPC movement retains native rectangle");
    Setup(); Put<std::uint16_t>(player, 0x328, 30001); Need(Same(Direct(), locked), "monster namespace is excluded");
    Setup(); Put<std::uint16_t>(player, 0x328, 3); Need(Same(Direct(), locked), "actor absent from begin roster is excluded");
    for (auto id : {0u,1u,20000u,30001u,65535u}) {
        Setup(); Put<std::uint16_t>(game, 0x27 + 0x49, static_cast<std::uint16_t>(id));
        Need(Same(Direct(), locked), "empty/duplicate/out-of-range begin ID does not unlock movement");
    }
    Setup(); Put<void*>(player, 0x3fc, rule); Need(Same(Direct(), locked), "foreign actor owner");
    Setup(); Put<void*>(rule, 4, player); Need(Same(Direct(), locked), "foreign rule owner");
    Setup(); Put<int>(rule, 8, 1); Need(Same(Direct(), locked), "competitive rule unaffected");
    Setup(); Put<std::uintptr_t>(rule, 0, 0x7a44fc); Need(Same(Direct(), locked), "unknown adventure subclass untouched");
    Setup(); Put<int>(game, 8, 0); Need(Same(Direct(), locked), "inactive scene untouched");
    Setup(); Put<void*>(reinterpret_cast<void*>(0x80724c), 0, player); Need(Same(Direct(), locked), "old scene cannot borrow current roster");
    Setup(); Put<void*>(World(), 0x3b80, player); Need(Same(Direct(), locked), "foreign manager");
    Setup(); Put<void*>(World(), 0x37f8, player); Need(Same(Direct(), locked), "world backreference mismatch");
    Setup(); Put<void*>(World(), 0x3828, nullptr); Need(Same(Direct(), locked), "missing movement actor");
    Setup(); Put<int>(World(), 0x3b78, 0); Need(Same(Direct(), locked), "invalid dimensions retain native result");
    Setup(); Put<R::Rect>(manager, 0x20, R::Rect{-1,2,5,5}); Need(Same(Direct(), R::Rect{-1,2,5,5}), "invalid native rectangle not broadened");
    Setup(); Put<std::uint32_t>(game, 0x14, 0); Need(Same(Direct(), locked), "unbound begin data");
    ++cases;
}
static void OtherNativeCalls() {
    for (auto address : {0x5e80ecu,0x5f3945u,0x60867bu,0x610e45u,0x6166dcu}) {
        Need(R::Read<unsigned char>(reinterpret_cast<void*>(address), 0) == 0xe8 &&
             address + 5 + R::Read<std::int32_t>(reinterpret_cast<void*>(address), 1) == R::nativeGetter,
             "NPC/spawn/skill/region-progress native getter call left intact");
    }
    Setup(1); Put<R::Rect>(manager, 0x20, R::Rect{0,0,21,18}); manager[0xa4] = 1;
    Need(Cell(4, 9), "already open solo map keeps original behavior");
    Need(std::memcmp(reinterpret_cast<void*>(R::nativeGetter), R::getterSignature, sizeof(R::getterSignature)) == 0,
         "shared native rectangle getter is never patched");
    ++cases;
}

static void TickScopeChecks() {
    std::uint64_t generation = 100;
    Setup(1);
    {
        R::MovementTickScope scope(game, generation);
        Need(!Cell(4,9), "scoped solo keeps locked field");
        Put<unsigned char>(game,0x26,2);
        Put<std::uint16_t>(game,0x27+0x49,2);
        Need(Cell(4,9), "same tick solo to multiplayer rereads count");
        Put<unsigned char>(game,0x26,1);
        Need(!Cell(4,9), "same tick multiplayer to solo rereads count");
        Setup(2); ++generation;
        regionQueries=0;
        Need(Cell(4,9), "same-address scene reconstruction with new generation falls back safely");
        Need(regionQueries==4, "generation change uses full uncached validation");
        Put<void*>(reinterpret_cast<void*>(0x80724c),0,player);
        Need(Same(Direct(),locked), "leaving current scene inside scope is rejected");
        Put<void*>(reinterpret_cast<void*>(0x80724c),0,game);
        Need(Cell(4,9), "current scene restored after leave uses current values");
    }
    regionQueries=0;
    Need(Cell(4,9), "outside expired scope retains fallback behavior");
    Need(regionQueries==4, "scope exit removes cached game validation");
    Setup(2);
    {
        R::MovementTickScope outer(game,generation);
        Need(Cell(4,9), "outer scope multiplayer");
        {
            R::MovementTickScope nested(game,generation);
            Need(Cell(4,9), "nested same-game scope");
            Put<unsigned char>(game,0x26,1);
            Need(!Cell(4,9), "nested scope reads solo count live");
        }
        Put<unsigned char>(game,0x26,2);
        Need(Cell(4,9), "outer restored after nested scope");
        {
            R::MovementTickScope foreign(player,generation);
            Need(Cell(4,9), "foreign nested scope falls back to current valid game");
        }
        Need(Cell(4,9), "outer restored after foreign nested scope");
        // Run all live field/ID/owner/dimension and invalid-state guards with
        // one surviving scope; Setup intentionally reconstructs same storage.
        NegativeScopes();
        Setup(2);
        Put<int>(World(),0x3b78,30); Put<int>(World(),0x3b7c,24);
        Need(Same(Direct(),R::Rect{0,0,30,24}), "map dimensions read live inside scope");
        Put<R::Rect>(manager,0x20,R::Rect{0,0,30,24});
        Need(Same(Direct(),R::Rect{0,0,30,24}), "native manager rectangle read live");
        Setup(1); Put<void*>(game,0x4ea4,reinterpret_cast<void*>(1));
        Need(Same(Direct(),locked), "solo invalid rule pointer is never dereferenced by adapter");
    }
    Setup(2);
    {
        const std::uint64_t zeroGeneration=0;
        R::MovementTickScope scope(game,zeroGeneration);
        regionQueries=0;
        Need(Cell(4,9), "zero generation falls back to native valid current scene");
        Need(regionQueries==4, "zero generation cannot cache checked game range");
    }
    Setup(2);
    {
        R::MovementTickScope scope(reinterpret_cast<void*>(1),generation);
        Put<void*>(reinterpret_cast<void*>(0x80724c),0,reinterpret_cast<void*>(1));
        Need(Same(Direct(),locked), "unreadable scope game rejected before count read");
    }
    Setup(2);
    ++cases;
}
struct BenchResult {
    unsigned count;
    std::uint64_t plainQueries, scopedQueries, plainUs, scopedUs;
    unsigned plainAllowed, scopedAllowed;
};
static BenchResult Bench(unsigned count) {
    constexpr unsigned iterations=20000;
    Setup(count);
    LARGE_INTEGER frequency{}, start{}, finish{};
    QueryPerformanceFrequency(&frequency);
    BenchResult result{}; result.count=count;
    regionQueries=0; QueryPerformanceCounter(&start);
    for(unsigned i=0;i<iterations;++i) result.plainAllowed += Cell(4,9)?1u:0u;
    QueryPerformanceCounter(&finish);
    result.plainQueries=regionQueries;
    result.plainUs=static_cast<std::uint64_t>((finish.QuadPart-start.QuadPart)*1000000/frequency.QuadPart);
    std::uint64_t generation=900;
    regionQueries=0; QueryPerformanceCounter(&start);
    {
        R::MovementTickScope scope(game,generation);
        for(unsigned i=0;i<iterations;++i) result.scopedAllowed += Cell(4,9)?1u:0u;
    }
    QueryPerformanceCounter(&finish);
    result.scopedQueries=regionQueries;
    result.scopedUs=static_cast<std::uint64_t>((finish.QuadPart-start.QuadPart)*1000000/frequency.QuadPart);
    Need(result.plainAllowed==result.scopedAllowed,"scoped and unscoped 20000 native checks have identical outcomes");
    Need(result.plainAllowed==(count==1?0u:iterations),"native benchmark obeys solo/multiplayer semantics");
    Need(result.scopedQueries<result.plainQueries,"scoped native checks reduce VirtualQuery calls");
    if(count==1) Need(result.scopedQueries==1,"one validated game range query owns all solo checks");
    ++cases; return result;
}
int wmain(int argc, wchar_t** argv) {
    ReserveNative(); Need(argc == 2, "pinned Client path required"); LoadNative(argv[1]);
    InstallChecks(); OriginalVsNew(); FourEdgesAndRoster(); ForestAndHumanIDs(); NegativeScopes(); OtherNativeCalls();
    TickScopeChecks();
    const auto solo=Bench(1), multi=Bench(2);
    std::printf("{\"status\":\"PASS\",\"cases\":%u,\"assertions\":%u,\"native_cell_check_executed\":true,\"live_game_tested\":false,\"benchmarks\":[", cases, checks);
    unsigned index=0;
    for(const auto& b:{solo,multi}) {
        std::printf("%s{\"initial_players\":%u,\"iterations_per_variant\":20000,\"unscoped\":{\"virtual_query_calls\":%llu,\"allowed\":%u,\"microseconds\":%llu},\"scoped\":{\"virtual_query_calls\":%llu,\"allowed\":%u,\"microseconds\":%llu}}",
            index++?",":"",b.count,static_cast<unsigned long long>(b.plainQueries),b.plainAllowed,static_cast<unsigned long long>(b.plainUs),
            static_cast<unsigned long long>(b.scopedQueries),b.scopedAllowed,static_cast<unsigned long long>(b.scopedUs));
    }
    std::printf("]}\n"); return 0;
}

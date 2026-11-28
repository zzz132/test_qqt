#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#define QQT_PRACTICE_LATENCY_INSTALL_TEST 1
#include "adventure_flame_rearm.h"
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <filesystem>
#include <fstream>
#include <iterator>
#include <string>
#include <utility>
#include <vector>

using namespace QqtAdventureFlameRearm;
static_assert(sizeof(void*) == 4, "run the actual x86 thiscall ABI");
static unsigned assertions = 0, cases = 0;
static void Need(bool value, const char* message) {
    ++assertions;
    if (!value) { std::fprintf(stderr, "FAIL %s\n", message); std::exit(2); }
}
static void Done(const char* name) { ++cases; std::printf("PASS %s\n", name); }

struct Game {
    std::uint32_t mode = 12;
    void* rule = nullptr;
    void* local = nullptr;
    void* host = nullptr;
    unsigned char bytes[0x4f00]{};
};
static void MakeRule(Game& game) {
    static std::uint32_t rule[3]{};
    rule[2] = game.mode;
    game.rule = rule;
    std::memcpy(game.bytes + 0x4ea4, &game.rule, 4);
    std::memcpy(game.bytes + LocalActor, &game.local, 4);
    std::memcpy(game.bytes + HostActor, &game.host, 4);
}
static void Flame(unsigned char (&flame)[0x40], std::uint32_t life) {
    std::memset(flame, 0, sizeof(flame));
    std::memcpy(flame + FlameLife, &life, 4);
}


// Query fixture models the contract Root must bind to actual game lifecycle.
// It is not a substitute for testing the eventual features.cpp callback.
static void* queryScene=nullptr;
static bool queryPractice=false,queryCurrent=true,queryWatch=false;
static unsigned queryPhase=0; //0=Idle,1=recorded Replay,2=Rebuild
static int queryLatency=0,queryRecordedLatency=0;
static unsigned queryCalls=0;
static bool legacyReplay=false;
static bool LegacyQuery(void* game){return legacyReplay && game==queryScene && queryCurrent;}
static bool PseudoQuery(void* game){
    ++queryCalls;
    if(game!=queryScene||!queryPractice||!queryCurrent||queryWatch||queryPhase>1)return false;
    return queryPhase==1?queryRecordedLatency>0:queryLatency>0;
}
static unsigned WindowQuery(void*) {
    return PseudoLifeForDelay(static_cast<unsigned>(queryPhase==1?queryRecordedLatency:queryLatency));
}
static void CheckCondition() {
    unsigned char flame[0x40]{},localActor=1,peerActor=2;
    Game game{};game.local=&localActor;game.host=&localActor;MakeRule(game);
    BindPseudoScene(nullptr);BindLegacyScene(nullptr);BindPseudoWindow(nullptr);Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<std::uint32_t>(flame,FlameLife)==502,"no callback defaults to502");
    game.host=&peerActor;MakeRule(game);Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<std::uint32_t>(flame,FlameLife)==502,"ordinary peer also uses502");
    game.mode=11;MakeRule(game);Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<std::uint32_t>(flame,FlameLife)==502,"non-adventure default is502");
    Flame(flame,500);Need(RearmAt(flame,nullptr)&&Read<std::uint32_t>(flame,FlameLife)==502,"missing game still uses ordinary502");
    for(std::uint32_t life:{0u,501u,502u,519u,520u,900u,1200u}){
        Flame(flame,life);Need(!RearmAt(flame,game.bytes)&&Read<std::uint32_t>(flame,FlameLife)==life,
            "only fresh native500 changes; existing/special lifetimes preserved");
    }
    Need(!RearmAt(nullptr,game.bytes),"null flame rejected");
    game.mode=12;game.host=&localActor;MakeRule(game);
    queryScene=game.bytes;queryPractice=true;queryCurrent=true;queryLatency=50;
    queryWatch=false;queryPhase=0;queryRecordedLatency=0;BindPseudoScene(PseudoQuery);
    Flame(flame,500);Need(RearmAt(flame,game.bytes)&&Read<std::uint32_t>(flame,FlameLife)==520,"eligible current local pseudo query selects520");
    for(unsigned variant=0;variant<6;++variant){
        queryPractice=true;queryCurrent=true;queryLatency=50;queryWatch=false;queryPhase=0;queryRecordedLatency=0;
        switch(variant){case 0:queryPractice=false;break;case 1:queryLatency=0;break;
            case 2:queryCurrent=false;break;case 3:queryWatch=true;break;case 4:queryPhase=2;break;
            case 5:queryScene=nullptr;break;}
        Flame(flame,500);Need(RearmAt(flame,game.bytes)&&Read<std::uint32_t>(flame,FlameLife)==502,
            "ordinary/disabled/old scene/watch/rebuild query must fall back to502");
        queryScene=game.bytes;
    }
    queryPractice=queryCurrent=true;queryWatch=false;queryLatency=0;queryPhase=1;queryRecordedLatency=50;
    Flame(flame,500);Need(RearmAt(flame,game.bytes)&&Read<std::uint32_t>(flame,FlameLife)==520,"recorded replay latency may select520 despite live latency zero");
    queryRecordedLatency=0;Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<std::uint32_t>(flame,FlameLife)==502,"recorded zero latency replay remains502");
    game.mode=11;MakeRule(game);queryPhase=0;queryLatency=50;unsigned before=queryCalls;
    Flame(flame,500);Need(RearmAt(flame,game.bytes)&&Read<std::uint32_t>(flame,FlameLife)==502&&queryCalls==before,
        "header rejects non-adventure override before invoking query");
    // Explicit historical journal compatibility; neither an old file version
    // nor a live peer/host is sufficient without the Root-owned query.
    game.mode=12;game.host=&localActor;MakeRule(game);queryScene=game.bytes;queryCurrent=true;
    BindLegacyScene(LegacyQuery);legacyReplay=false;Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==520,"false legacy query leaves new eligible pseudo520");
    queryLatency=0;Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==502,"ordinary live host cannot infer historical rule from host identity");
    legacyReplay=true;Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==520,"explicit historical adventure host restores old520");
    game.host=&peerActor;MakeRule(game);queryLatency=50;Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==500,"historical peer restores old500 even if new pseudo query would be true");
    game.mode=11;MakeRule(game);Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==500,"historical nonadventure retains old500");
    legacyReplay=false;Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==502,"ending legacy replay immediately restores ordinary new502");
    game.mode=12;game.host=&localActor;MakeRule(game);legacyReplay=true;queryCurrent=false;queryLatency=0;
    Flame(flame,500);Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==502,"old scene cannot enable historical policy");
    legacyReplay=false;queryCurrent=true;BindLegacyScene(nullptr);
    BindPseudoScene(nullptr);
    // Exercise the real fresh-flame selector, including the discontinuity at50.
    BindPseudoScene(PseudoQuery);BindPseudoWindow(WindowQuery);
    queryScene=game.bytes;queryPractice=true;queryCurrent=true;queryWatch=false;queryPhase=0;
    game.mode=12;game.host=&localActor;MakeRule(game);
    const unsigned delays[]={1,35,49,50,54,55,99,100,199,200,2000};
    const unsigned windows[]={520,520,520,530,530,531,539,540,559,560,920};
    for(unsigned i=0;i<sizeof(delays)/sizeof(delays[0]);++i){
        queryLatency=int(delays[i]);Flame(flame,500);
        Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==windows[i],"delay-dependent reactivation window");
        for(unsigned special:{900u,1200u}){
            Flame(flame,special);Need(!RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==special,"special flames remain unchanged");
        }
    }
    queryLatency=200;queryPractice=false;Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==502,"dynamic callback cannot enable nonpractice mode");
    queryPractice=true;queryPhase=1;queryRecordedLatency=100;Flame(flame,500);
    Need(RearmAt(flame,game.bytes)&&Read<unsigned>(flame,FlameLife)==540,"replay uses recorded100 not live200");
    BindPseudoWindow(nullptr);BindPseudoScene(nullptr);
    Done("ordinary502/pseudo520; explicit historical host520/other500 only; query lifecycle and special lifetime negatives");
}

static std::vector<unsigned char> disk;
static unsigned char* image = nullptr;
static std::size_t imageSize = 0;
static std::vector<std::pair<unsigned char*, std::size_t>> mapped;
static void Load(const wchar_t* path) {
    std::ifstream in{std::filesystem::path(path), std::ios::binary};
    Need(in.good(), "open explicit baseline PE");
    unsigned char header[4096]{}; in.read(reinterpret_cast<char*>(header), sizeof(header));
    const auto* dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(header);
    Need(dos->e_magic == IMAGE_DOS_SIGNATURE, "baseline MZ");
    Need(dos->e_lfanew > 0 && std::size_t(dos->e_lfanew) + sizeof(IMAGE_NT_HEADERS32) < sizeof(header),
        "NT header bounds");
    const auto* nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(header + dos->e_lfanew);
    Need(nt->Signature == IMAGE_NT_SIGNATURE && nt->OptionalHeader.ImageBase == 0x400000 &&
        nt->OptionalHeader.Magic == IMAGE_NT_OPTIONAL_HDR32_MAGIC, "baseline x86 image");
    imageSize = nt->OptionalHeader.SizeOfImage;
    // This fixture checks PE signatures and the patch transaction, without
    // executing the original start function. Relocate the copied image so a
    // process heap at the client's old VA cannot collide with the fixture.
    // Image::at still resolves every original VA against this owned buffer.
    image = static_cast<unsigned char*>(VirtualAlloc(nullptr, imageSize,
        MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
    Need(image != nullptr, "own process allocates a relocated PE signature fixture");
    mapped.emplace_back(image, imageSize);
    in.clear(); in.seekg(0); disk.assign(std::istreambuf_iterator<char>(in), std::istreambuf_iterator<char>());
    dos = reinterpret_cast<const IMAGE_DOS_HEADER*>(disk.data());
    nt = reinterpret_cast<const IMAGE_NT_HEADERS32*>(disk.data() + dos->e_lfanew);
    const auto* sections = IMAGE_FIRST_SECTION(nt);
    for (unsigned i = 0; i < nt->FileHeader.NumberOfSections; ++i) {
        const auto& s = sections[i];
        Need(std::size_t(s.PointerToRawData) + s.SizeOfRawData <= disk.size() &&
            std::size_t(s.VirtualAddress) + s.SizeOfRawData <= imageSize, "section bounds");
        const auto start = reinterpret_cast<std::uintptr_t>(image + s.VirtualAddress);
        const auto end = start + s.SizeOfRawData;
        for (const auto& range : mapped) {
            const auto left = (std::max)(std::uintptr_t(start), std::uintptr_t(reinterpret_cast<std::uintptr_t>(range.first)));
            const auto right = (std::min)(std::uintptr_t(end), std::uintptr_t(reinterpret_cast<std::uintptr_t>(range.first) + range.second));
            if (left < right) std::memcpy(reinterpret_cast<void*>(left),
                disk.data() + s.PointerToRawData + left - start, right - left);
        }
    }
}

static void CheckInstallSignature() {
    const qqt_practice_latency::Image view{image, imageSize};
    Need(Layout(view), "actual start bytes and vtable start slot");
    const unsigned char originalStart[7]{0xc7,0x46,0x1c,0xf4,0x01,0x00,0x00};
    Need(!std::memcmp(view.at(StartLifeVa, sizeof(originalStart)), originalStart, sizeof(originalStart)),
        "global default immediate is 500 before install");
    auto* slot = view.at(SlotVa, 4);
    unsigned char oldSlot[4]{}; std::memcpy(oldSlot, slot, 4);
    for (unsigned i = 0; i < 7; ++i) {
        auto* at = view.at(StartLifeVa + i, 1); *at ^= 1;
        Need(!Layout(view), "every start byte is part of the signature"); *at ^= 1;
    }
    for (unsigned i = 0; i < 4; ++i) {
        slot[i] ^= 1; Need(!Layout(view), "vtable slot value is pinned"); slot[i] ^= 1;
    }
    {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view, transaction) && transaction.size() == 1, "single vtable pointer write is preflighted");
        Need(!transaction.commit(0), "injected write failure rejects transaction");
        Need(!std::memcmp(slot, oldSlot, 4), "failed transaction leaves original start slot");
    }
    {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view, transaction) && !transaction.commit(-1, 0), "protection failure leaves original start slot");
        Need(!std::memcmp(slot, oldSlot, 4), "protection failure wrote nothing");
    }
    {
        qqt_practice_latency::Transaction transaction(view);
        Need(Plan(view, transaction) && transaction.commit(), "actual production transaction commits in own process");
        std::uintptr_t target = 0; std::memcpy(&target, slot, 4);
        Need(target == reinterpret_cast<std::uintptr_t>(&QqtAdventureFlameRearmStart),
            "vtable start slot points at the thiscall wrapper");
        Need(!std::memcmp(view.at(StartLifeVa, sizeof(originalStart)), originalStart, sizeof(originalStart)),
            "global 500 immediate is never rewritten");
        std::memcpy(slot, oldSlot, 4);
        Need(Layout(view), "original slot restores the signature");
    }
    Done("real vtable/start signature, one-slot transaction, rollback and untouched global 500");
}

static unsigned removals = 0;
static unsigned char removalContainer;
static void* expectedFlame = nullptr;
static void __fastcall RemoveFixture(void* owner, void*, void* flame) {
    Need(owner == &removalContainer && flame == expectedFlame, "retail expiry passes the exact container and flame");
    ++removals;
}
static void CheckRetailTimer() {
    // Execute the exact reviewed retail timer in our own process. The three
    // animation calls are ret-4 boundaries; removal records expiry instead
    // of operating on a real game container. This is not gameplay acceptance.
    constexpr std::uintptr_t tickVa = 0x5f6ef3;
    constexpr std::size_t tickBytes = 0x54;
    const auto* original = image + tickVa - 0x400000;
    Need(original[0] == 0x56 && original[0x2f] == 0x29 &&
         original[0x50] == 0x5e && original[0x51] == 0xc2,
         "retail flame decrement and ret-4 boundary match");
    auto* code = static_cast<unsigned char*>(VirtualAlloc(nullptr, 0x1000,
        MEM_RESERVE | MEM_COMMIT, PAGE_EXECUTE_READWRITE));
    Need(code != nullptr, "allocate private retail timer code");
    std::memcpy(code, original, tickBytes);
    const unsigned char animationReturn[] = {0xc2, 0x04, 0x00};
    std::memcpy(code + 0x100, animationReturn, sizeof(animationReturn));
    const unsigned offsets[] = {0x16, 0x20, 0x2a, 0x3f};
    const std::uintptr_t targets[] = {0x5f70fa, 0x5f6f5d, 0x5f6f47, 0x5e5935};
    for (unsigned i = 0; i < 4; ++i) {
        const unsigned off = offsets[i];
        std::int32_t relative{}; std::memcpy(&relative, original + off + 1, 4);
        Need(original[off] == 0xe8 && tickVa + off + 5 + relative == targets[i], "every substituted timer boundary is pinned");
        const auto target = i == 3 ? reinterpret_cast<std::uintptr_t>(&RemoveFixture) :
                                    reinterpret_cast<std::uintptr_t>(code + 0x100);
        const std::uint32_t delta = static_cast<std::uint32_t>(target - reinterpret_cast<std::uintptr_t>(code + off + 5));
        std::memcpy(code + off + 1, &delta, 4);
    }
    FlushInstructionCache(GetCurrentProcess(), code, 0x1000);
    using Tick = void (__thiscall*)(void*, unsigned);
    const auto tick = reinterpret_cast<Tick>(code);
    unsigned char flame[0x40]{}, actor = 1;
    Game game{}; game.local = &actor; game.host = &actor; MakeRule(game);

    auto reset = [&](unsigned lifetime) {
        BindPseudoScene(lifetime==PseudoLifeMs?PseudoQuery:nullptr);
        queryScene=game.bytes;queryPractice=queryCurrent=true;queryWatch=false;queryPhase=0;queryLatency=50;
        Flame(flame,500);Need(RearmAt(flame,game.bytes),"production policy initializes fresh default");
        Need(Read<unsigned>(flame,FlameLife)==lifetime,"selected lifetime matches502 or520");
        flame[0x18]=2;void* owner=&removalContainer;std::memcpy(flame+0x0c,&owner,4);
        removals=0;expectedFlame=flame;
    };
    for(unsigned lifetime:{502u,520u}){
        for(unsigned boundary:{500u,502u,503u,519u,520u,521u}){
            reset(lifetime);
            // The same exact timer body accepts an elapsed dword. Isolate its
            // boundary arithmetic here; world-sized steps are checked below.
            tick(flame,boundary);
            Need(Read<std::int32_t>(flame,FlameLife)==static_cast<int>(lifetime)-static_cast<int>(boundary),
                "retail timer subtracts exact elapsed milliseconds");
            Need(removals==(boundary>lifetime?1u:0u),"zero remains present, first negative expires");
        }
        for(unsigned fps:{64u,128u,256u,1024u}){
            reset(lifetime);unsigned elapsed=0,frame=0;
            while(!removals){
                const unsigned next=++frame*1000u/fps;tick(flame,next-elapsed);elapsed=next;
                Need(frame<fps*2,"frame-quantized native timer expiry remains bounded");
            }
            Need(elapsed>lifetime&&elapsed<=lifetime+16,"native removal occurs on first elapsed frame after lifetime");
        }
    }
    BindPseudoScene(nullptr);
    Need(VirtualFree(code, 0, MEM_RELEASE) != FALSE, "release owned timer code");
    Done("actual retail timer502/520 at500/502/503/519/520/521ms; zero/negative and64/128/256/1024 cadence");
}

static void CheckGuardPages() {
    SYSTEM_INFO info{}; GetSystemInfo(&info);
    const std::size_t page = info.dwPageSize;
    auto* pair = static_cast<unsigned char*>(VirtualAlloc(nullptr, page * 6,
        MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE));
    Need(pair != nullptr, "game range followed by a guard page");
    DWORD old = 0;
    auto* guard = pair + page * 5;
    Need(VirtualProtect(guard, page, PAGE_NOACCESS, &old) != FALSE, "guard final page");
    // 0x4B3C bytes fit in the first page, but the rule field at 0x4EA4 and the
    // host actor at 0x4B40 do not: the old short proof would read the guard.
    void* game = guard - (LocalActor + 8);
    Need(Readable(game, LocalActor + 8), "the previous short proof would accept this game range");
    Need(!AdventureScene(game), "fields beyond the proved range reject override instead of faulting");
    std::memset(pair, 0, page * 5);
    unsigned char flame[0x40]{}; Flame(flame, 500);
    Need(RearmAt(flame, game) && Read<unsigned>(flame,FlameLife)==502, "guard-page game keeps ordinary502 and never dereferences invalid override");
    // A committed game with an unreadable rule pointer must also be rejected.
    Game valid{}; unsigned char localActor = 1; valid.local = &localActor; valid.host = &localActor;
    MakeRule(valid); void* badRule = guard;
    std::memcpy(valid.bytes + RuleField, &badRule, 4);
    Need(!AdventureScene(valid.bytes), "unreadable rule pointer cannot select pseudo override");
    Flame(flame, 500);
    Need(RearmAt(flame, valid.bytes) && Read<std::uint32_t>(flame, FlameLife) == 502,
        "unreadable rule keeps ordinary502");
    VirtualFree(pair, 0, MEM_RELEASE);
    Done("guard-page and unreadable-rule negatives cover every read field");
}

int wmain(int argc, wchar_t** argv) {
    std::setvbuf(stdout, nullptr, _IONBF, 0);
    Need(argc == 2, "explicit read-only Client.exe required");
    Load(argv[1]);
    CheckCondition();
    CheckGuardPages();
    CheckInstallSignature();
    CheckRetailTimer();
    std::printf("{\"status\":\"PASS\",\"cases\":%u,\"assertions\":%u,\"real_game\":false,"
        "\"native_hook_installed\":false}\n", cases, assertions);
    for (const auto& range : mapped) VirtualFree(range.first, 0, MEM_RELEASE);
    return 0;
}

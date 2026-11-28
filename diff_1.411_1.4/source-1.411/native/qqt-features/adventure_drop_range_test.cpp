#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include "adventure_drop_range.h"
#include <cassert>
#include <cstdio>
#include <fstream>
#include <vector>

using namespace QqtAdventureDropRange;
static_assert(sizeof(void*) == 4, "native drop bridge must be tested as x86");
static unsigned char world[0x3c00]{}, game[0x4eb0]{}, rule[16]{}, actor[0x410]{}, body[16]{};
static std::uintptr_t table[48]{};
static Rect bounds, selected;
static int requested = 0, selects = 0, lookups = 0;
static unsigned bodyIDOffset = 0;
static bool found = true;
template<class T> static void Put(void* p, unsigned offset, T value) {
    std::memcpy(static_cast<unsigned char*>(p) + offset, &value, sizeof(value));
}
static const Rect* __thiscall ActorBounds(void* value) { assert(value == actor); return &bounds; }
static void* __thiscall ActorLookup(void* value, std::uint16_t id) {
    assert(value == world && id == Read<std::uint16_t>(body, bodyIDOffset));
    ++lookups;
    return found ? actor : nullptr;
}
static void* __thiscall SelectCells(void* value, void* result, int count, Rect rect) {
    assert(value == world);
    requested = count;
    selected = rect;
    ++selects;
    return result;
}
static void Setup(std::uint16_t id = 30001, unsigned position = 6) {
    std::memset(world, 0, sizeof(world));
    std::memset(game, 0, sizeof(game));
    std::memset(rule, 0, sizeof(rule));
    std::memset(actor, 0, sizeof(actor));
    std::memset(body, 0, sizeof(body));
    Put<void*>(world, 0x37f8, game); Put<int>(world, 0x3b78, 15); Put<int>(world, 0x3b7c, 13);
    Put<void*>(game, 0x4ea4, rule); Put<void*>(rule, 4, game); Put<int>(rule, 8, 12);
    Put<std::uintptr_t*>(actor, 0, table); Put<void*>(actor, 0x3fc, world); Put<std::uint16_t>(actor, 0x328, id);
    bodyIDOffset = position == 8 ? 6 : 0;
    Put<std::uint16_t>(body, 0, 1); Put<std::uint16_t>(body, bodyIDOffset, id);
    Put<std::int16_t>(body, position, 260); Put<std::int16_t>(body, position+2, 220);
    table[0xb8 / 4] = reinterpret_cast<std::uintptr_t>(&ActorBounds);
    bounds = {0, 0, 15, 13}; selected = {}; requested = selects = lookups = 0; found = true;
    originalSelect = &SelectCells; originalLookup = &ActorLookup;
}
static bool Same(Rect a, Rect b) { return std::memcmp(&a, &b, sizeof(a)) == 0; }
static void CheckRange() {
    const Rect old{4, 3, 5, 5};
    for (unsigned position : {6U, 8U}) {
        Setup(30000, position); assert(Same(Expanded(world, body, position, old), {3, 2, 7, 7}));
        Put<std::int16_t>(body, position, 0); Put<std::int16_t>(body, position+2, 0);
        assert(Same(Expanded(world, body, position, {0,0,5,5}), {0,0,7,7}));
        Put<std::int16_t>(body, position, 580); Put<std::int16_t>(body, position+2, 500);
        assert(Same(Expanded(world, body, position, {12,10,5,5}), {11,9,4,4}));
        Put<int>(world, 0x3b78, 3); Put<int>(world, 0x3b7c, 2); bounds = {0,0,3,2};
        Put<std::int16_t>(body, position, 60); Put<std::int16_t>(body, position+2, 20);
        assert(Same(Expanded(world, body, position, {0,0,5,5}), {0,0,3,2}));
        Setup(30000, position); bounds = {4,3,5,4};
        assert(Same(Expanded(world, body, position, old), {4,3,5,4}));
    }
    for (std::uint16_t id : {0,1,8,29999,65535}) {
        Setup(id); assert(Same(Expanded(world, body, 6, old), old) && lookups == 0);
    }
    for (int mode : {1,2,3,8,11,13}) {
        Setup(); Put<int>(rule,8,mode); assert(Same(Expanded(world,body,6,old),old) && lookups == 0);
    }
    Setup(); found = false; assert(Same(Expanded(world,body,6,old),old));
    Setup(); Put<std::uint16_t>(actor,0x328,30002); assert(Same(Expanded(world,body,6,old),old));
    Setup(); Put<void*>(actor,0x3fc,nullptr); assert(Same(Expanded(world,body,6,old),old));
    Setup(); Put<int>(world,0x3b78,0); assert(Same(Expanded(world,body,6,old),old));
    Setup(); bounds = {0,0,16,13}; assert(Same(Expanded(world,body,6,old),old));
    Setup(); bounds = {8,8,2,2}; assert(Same(Expanded(world,body,6,old),old));
    Setup(); Put<std::int16_t>(body,6,-1); assert(Same(Expanded(world,body,6,old),old));
    Setup(); assert(Same(Expanded(world,body,6,{0,0,15,13}),{0,0,15,13}) && lookups == 0);
    Setup(1,8); Put<std::uint16_t>(body,0,30001);
    assert(SelectKilled(world,body,body,1,old) == body && Same(selected,old) && lookups == 0);
    Setup(30001,8);
    assert(SelectKilled(world,body,body,1,old) == body && Same(selected,{3,2,7,7}) && lookups == 1);
    for (int count : {-1,0,1,25,49,64}) {
        Setup();
        assert(SelectDeath(world,body,body,count,old) == body);
        assert(selects == 1 && requested == count);
        assert(Same(selected, count > 0 ? Rect{3,2,7,7} : old));
        assert(lookups == (count > 0 ? 1 : 0));
    }
    std::puts("PASS range: NPC namespace, centre/edges/small map/region bounds, player/mode isolation, unchanged request count");
}

static void Word(std::vector<unsigned char>& code, std::uint32_t word) {
    const auto* bytes = reinterpret_cast<const unsigned char*>(&word);
    code.insert(code.end(), bytes, bytes+4);
}
static void Push(std::vector<unsigned char>& code, std::uint32_t word) { code.push_back(0x68); Word(code,word); }
static void CheckThunk() {
    auto* page = static_cast<unsigned char*>(VirtualAlloc(nullptr,4096,MEM_RESERVE|MEM_COMMIT,PAGE_EXECUTE_READWRITE));
    assert(page);
    for (const auto& s : sites) {
        Setup(31051, s.killed ? 8 : 6);
        const auto thunk = Thunk(reinterpret_cast<std::uintptr_t>(page+256),s.bodyOffset,
            reinterpret_cast<std::uintptr_t>(s.killed ? &SelectKilled : &SelectDeath));
        std::memcpy(page+256,thunk.data(),thunk.size());
        std::vector<unsigned char> code{0x55,0xbd};
        Word(code,static_cast<std::uint32_t>(reinterpret_cast<std::uintptr_t>(body)-s.bodyOffset));
        Push(code,5); Push(code,5); Push(code,3); Push(code,4); Push(code,64);
        Push(code,reinterpret_cast<std::uint32_t>(body));
        code.push_back(0xb9); Word(code,reinterpret_cast<std::uint32_t>(world));
        code.push_back(0xe8); Word(code,static_cast<std::uint32_t>(256-code.size()-4));
        code.push_back(0x5d); code.push_back(0xc3);
        std::memcpy(page,code.data(),code.size());
        FlushInstructionCache(GetCurrentProcess(),page,4096);
        const auto run = reinterpret_cast<void*(__cdecl*)()>(page);
        assert(run() == body && requested == 64 && selects == 1 && Same(selected,{3,2,7,7}));
    }
    VirtualFree(page,0,MEM_RELEASE);
    std::puts("PASS x86 bridge: all four generated EBP thunks preserve output pointer and thiscall/fastcall stack arguments");
}

static unsigned writes = 0, failAt = 0;
static bool FaultWriter(void* at, const void* bytes, size_t count) {
    if (++writes == failAt) return false;
    return Write(at,bytes,count);
}
static void CheckInstallation() {
    auto* page = static_cast<unsigned char*>(VirtualAlloc(nullptr,4096,MEM_RESERVE|MEM_COMMIT,PAGE_READWRITE));
    assert(page);
    auto points = sites;
    std::array<std::array<unsigned char,5>,4> old{};
    auto reset = [&] {
        for (size_t i=0;i<points.size();++i) {
            points[i] = sites[i];
            points[i].call=reinterpret_cast<std::uintptr_t>(page+i*128);
            points[i].guard=points[i].call+16;
            points[i].geometry=points[i].call+32;
            old[i]={0xe8,0,0,0,0};
            const auto relative=static_cast<std::uint32_t>(0x5b8574-points[i].call-5);
            std::memcpy(old[i].data()+1,&relative,4);
            std::memcpy(reinterpret_cast<void*>(points[i].call),old[i].data(),5);
            std::memcpy(reinterpret_cast<void*>(points[i].guard),points[i].guardBytes.data(),10);
            std::memcpy(reinterpret_cast<void*>(points[i].geometry),points[i].geometryBytes.data(),26);
        }
        writes=failAt=0;
    };
    for (size_t changed=0;changed<points.size();++changed) {
        reset(); *reinterpret_cast<unsigned char*>(points[changed].geometry)^=1;
        Installation state;
        assert(!InstallSites(state,points,FaultWriter) && !state.page && !state.installed && writes==0);
        for(size_t i=0;i<points.size();++i) assert(!std::memcmp(reinterpret_cast<void*>(points[i].call),old[i].data(),5));
    }
    for (unsigned failure=1;failure<=4;++failure) {
        reset(); failAt=failure;
        Installation state;
        assert(!InstallSites(state,points,FaultWriter) && !state.installed && !state.page);
        for(size_t i=0;i<points.size();++i) assert(!std::memcmp(reinterpret_cast<void*>(points[i].call),old[i].data(),5));
    }
    reset(); Installation state;
    assert(InstallSites(state,points,FaultWriter) && state.installed && writes==4);
    assert(InstallSites(state,points,FaultWriter) && writes==4);
    for(size_t i=0;i<points.size();++i) {
        assert(!std::memcmp(reinterpret_cast<void*>(points[i].geometry),points[i].geometryBytes.data(),26));
        Write(reinterpret_cast<void*>(points[i].call),old[i].data(),5);
    }
    VirtualFree(state.page,0,MEM_RELEASE); VirtualFree(page,0,MEM_RELEASE);
    std::puts("PASS installation: all-site signature preflight, rollback at each failed write, idempotence and untouched geometry");
}

int main(int argc,char** argv) {
    CheckRange(); CheckThunk(); CheckInstallation();
    if (argc == 2) {
        const auto base=reinterpret_cast<std::uintptr_t>(GetModuleHandleW(nullptr));
        std::ofstream out(argv[1]);
        out << "{\"image_base\":" << base << ",\"select_death\":" << reinterpret_cast<std::uintptr_t>(&SelectDeath)
            << ",\"select_killed\":" << reinterpret_cast<std::uintptr_t>(&SelectKilled)
            << ",\"select_variable\":" << reinterpret_cast<std::uintptr_t>(&originalSelect)
            << ",\"lookup_variable\":" << reinterpret_cast<std::uintptr_t>(&originalLookup) << ",\"sites\":[";
        const char* hex = "0123456789abcdef";
        for (size_t i=0;i<sites.size();++i) {
            const auto& s=sites[i];
            if(i) out << ',';
            out << "{\"call\":" << s.call << ",\"guard\":" << s.guard << ",\"geometry\":" << s.geometry
                << ",\"body_offset\":" << s.bodyOffset << ",\"killed\":" << (s.killed ? "true" : "false") << ",\"guard_hex\":\"";
            for(auto b:s.guardBytes) out << hex[b>>4] << hex[b&15];
            out << "\",\"geometry_hex\":\"";
            for(auto b:s.geometryBytes) out << hex[b>>4] << hex[b&15];
            out << "\"}";
        }
        out << "]}";
        assert(out.good());
    }
}

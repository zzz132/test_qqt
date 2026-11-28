"""Compare the production practice preview against retail x86 appearance reads.

Runs in an isolated x86 fixture, without loading/controlling the game. The
equipped-style getter, installed role override and style packing instructions
come from the supplied Client.exe. Resource allocation/draw are boundary stubs.
The production preview and header logic run with native endpoint addresses
relocated to private fixture memory. Their thiscall / stdcall types, caching,
scene gates, cleanup and canopy handling are retained.
"""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess

import pefile


def run(args):
    root = Path(__file__).resolve().parents[1]
    native = (args.native_root or root / 'native/qqt-features-adapted').resolve()
    work = args.work.resolve()
    work.mkdir(parents=True, exist_ok=True)
    source = (native / 'features.cpp').read_text('utf-8-sig')
    start = source.index('static void* practicePendingPreviewSprite = nullptr;')
    end = source.index('using PendingPreviewActorDraw', start)
    preview = source[start:end]
    client = args.client_root / 'Client.exe'
    pe = pefile.PE(str(client), fast_load=True)
    base = pe.OPTIONAL_HEADER.ImageBase

    def code(address, size):
        return pe.get_data(address - base, size)

    # Refuse another ABI; never run this fixture against guessed layouts.
    getter = code(0x5ad08f, 13)
    assert getter == bytes.fromhex('8b81000400008b8070020000c3')
    packing = code(0x5df4a2, 16)
    assert packing == bytes.fromhex('8b460425ffff0000c1e0080d01000003')
    override = code(0x1136600, 43)
    assert override == bytes.fromhex(
        '80bb94030000217417' '80bb9403000022740e'
        '8b4f04' '8b8300040000' 'e95c1f4dff'
        '6a006a006a15e97f1f4dff')

    def array(name, data):
        return 'static const unsigned char %s[] = {%s};\n' % (
            name, ','.join('0x%02x' % x for x in data))

    fixture = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <array>
#include <cstdint>
#include <cstdio>
#include <cstdlib>
#include <cstring>
static unsigned char* retailRegion = nullptr;
static uintptr_t remap(uintptr_t address) {
    return reinterpret_cast<uintptr_t>(retailRegion) + address - 0x5a0000;
}
// HEADER_INSERT
static_assert(sizeof(void*) == 4, "fixture must be x86");
using namespace qqt_practice_pending_visual;
static unsigned checks = 0;
static void check(bool ok, const char* why) {
    if (!ok) { std::fprintf(stderr,"FAIL: %s\n",why); std::exit(1); }
    ++checks;
}
template<class T> static T& field(void* p, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(p) + offset);
}
static unsigned char game1[0x6000]{}, game2[0x6000]{}, actor[0x500]{}, stats[0x300]{};
static void* liveGame = game1;
static bool supported = true, practice = true, pseudo = true, sessionCurrent = true;
static void* currentGame() { return liveGame; }
static bool inPractice() { return practice; }
static bool pseudoClientActive() { return pseudo; }
static void* pseudoGame = game1;
static uint64_t practiceSceneGeneration = 1;
static struct { bool matches(void*, uint64_t) { return sessionCurrent; } } pseudoSession;
static struct {
    unsigned count = 2;
    struct { std::array<unsigned char,15> packet{}; } requests[64];
} pseudoDelayedSpace;
static unsigned created = 0, released = 0, drawn = 0, updated = 0;
static unsigned packedStyle = 0, visual = kVisualVtable;
static int offsetX = -1, offsetY = -1, worldX = -1, worldY = -1;
static bool missingManager = false, missingResource = false, wrongClass = false, canopy = false;
static void* __cdecl managerStub() { return missingManager ? nullptr : &created; }
static void* __thiscall createStub(void* manager, unsigned packed) {
    check(manager == &created, "factory this pointer");
    packedStyle = packed;
    if (missingResource) return nullptr;
    ++created;
    visual = wrongClass ? 0x1234 : kVisualVtable;
    return &visual;
}
static void __thiscall offsetsStub(void* self, int x, int y) {
    check(self == &visual, "offset this pointer"); offsetX = x; offsetY = y;
}
static void __thiscall worldStub(void* self, int x, int y) {
    check(self == &visual, "world this pointer"); worldX = x; worldY = y;
}
static void __thiscall updateStub(void* self, int elapsed) {
    check(self == &visual && elapsed == 16, "preview animation update unchanged"); ++updated;
}
static void __thiscall drawStub(void* self) {
    check(self == &visual, "draw this pointer"); ++drawn;
}
static void __stdcall releaseStub(void* self) {
    check(self == &visual, "release argument"); ++released;
}
static void* __thiscall canopyStub(void* self, short row, short col) {
    check(self == static_cast<unsigned char*>(liveGame)+0x1310+0xe2c,
          "live scene canopy lookup");
    check((row == 4 && col == 5) || (row == 6 && col == 7), "pending cell unchanged");
    return canopy && row == 4 ? &canopy : nullptr;
}
static void jump(uintptr_t address, uintptr_t target) {
    auto* out = reinterpret_cast<unsigned char*>(remap(address));
    if (target >= 0x5a0000 && target < 0x610000) target = remap(target);
    out[0] = 0xe9; const int32_t displacement = static_cast<int32_t>(target-remap(address)-5);
    std::memcpy(out+1,&displacement,4);
}
'''
    fixture += array('retailGetter', getter)
    fixture += array('retailPacking', packing)
    fixture += array('retailOverride', override)
    fixture += preview
    fixture += r'''
static unsigned nativeStyle() {
    using Native = unsigned(__cdecl*)(void*);
    return reinterpret_cast<Native>(remap(0x5a0100))(actor);
}
static unsigned nativePacked(unsigned style) {
    unsigned bubble[2] = {0,style};
    using Pack = unsigned(__thiscall*)(void*);
    return reinterpret_cast<Pack>(remap(0x5a0300))(bubble);
}
int main() {
    retailRegion = static_cast<unsigned char*>(VirtualAlloc(nullptr,0x70000,
          MEM_COMMIT|MEM_RESERVE,PAGE_EXECUTE_READWRITE));
    check(retailRegion!=nullptr,"private retail endpoint mapping");
    std::memcpy(reinterpret_cast<void*>(remap(0x5ad08f)),retailGetter,sizeof(retailGetter));
    std::memcpy(reinterpret_cast<void*>(remap(0x5df4a2)),retailPacking,sizeof(retailPacking));
    *reinterpret_cast<unsigned char*>(remap(0x5df4b2)) = 0xc3;
    // Retail packing starts after its prologue has set ESI to the bubble.
    unsigned char packAdapter[] = {0x56,0x8b,0xf1,0xe8,0,0,0,0,0x5e,0xc3};
    const int32_t packCall=0x5df4a2-(0x5a0300+8);
    std::memcpy(packAdapter+4,&packCall,4);
    std::memcpy(reinterpret_cast<void*>(remap(0x5a0300)),packAdapter,sizeof(packAdapter));
    // Relocate only the two external relative JMPs of the retail override to
    // our reserved fixture region; its original low address may be a CRT heap.
    std::memcpy(reinterpret_cast<void*>(remap(0x5a0200)),retailOverride,sizeof(retailOverride));
    jump(0x5a021b,0x60857c);
    jump(0x5a0226,0x6085aa);
    // At the ordinary receiver continuation, return its original getter.
    const unsigned char ordinary[] = {0x8b,0xcb}; // mov ecx, ebx
    std::memcpy(reinterpret_cast<void*>(remap(0x60857c)),ordinary,sizeof(ordinary));
    jump(0x60857e,0x5ad08f);
    // The special-role branch has pushed (style, effect, color).
    const unsigned char special[] = {0x8b,0x04,0x24,0x83,0xc4,0x0c,0xc3};
    std::memcpy(reinterpret_cast<void*>(remap(0x6085aa)),special,sizeof(special));
    // Preserve EBX/EDI around the real receiver trampoline; fixture receiver+4
    // needs only to be readable on the ordinary branch.
    unsigned receiver[2]{};
    unsigned char adapter[] = {0x53,0x57,0x8b,0x5c,0x24,0x0c,0xbf,0,0,0,0,
                              0xe8,0,0,0,0,0x5f,0x5b,0xc3};
    const uintptr_t receiverAddress = reinterpret_cast<uintptr_t>(receiver);
    std::memcpy(adapter+7,&receiverAddress,4);
    const int32_t call = 0x5a0200-(0x5a0100+16);
    std::memcpy(adapter+12,&call,4);
    std::memcpy(reinterpret_cast<void*>(remap(0x5a0100)),adapter,sizeof(adapter));
    jump(kManager,reinterpret_cast<uintptr_t>(&managerStub));
    jump(kCreate,reinterpret_cast<uintptr_t>(&createStub));
    jump(kSetOffsets,reinterpret_cast<uintptr_t>(&offsetsStub));
    jump(kSetWorld,reinterpret_cast<uintptr_t>(&worldStub));
    jump(0x5c4893,reinterpret_cast<uintptr_t>(&updateStub));
    jump(kDraw,reinterpret_cast<uintptr_t>(&drawStub));
    jump(kRelease,reinterpret_cast<uintptr_t>(&releaseStub));
    jump(kCanopyLookup,reinterpret_cast<uintptr_t>(&canopyStub));
    FlushInstructionCache(GetCurrentProcess(),nullptr,0);
    field<void*>(game1,0x4b34)=actor; field<void*>(game2,0x4b34)=actor;
    field<int>(game1,8)=1; field<int>(game2,8)=1; field<void*>(actor,0x400)=stats;
    pseudoDelayedSpace.requests[0].packet[10]=4; pseudoDelayedSpace.requests[0].packet[11]=5;
    pseudoDelayedSpace.requests[1].packet[10]=6; pseudoDelayedSpace.requests[1].packet[11]=7;
    const auto before = pseudoDelayedSpace;
    const unsigned styles[] = {kDefaultStyle,0xf20c0002,0xf20c0030,0xf20c0031,
                               0xf20c0032,0x0b,0x15,0,0xffff,0xdead0032};
    for (unsigned char role : {0u,0x20u,0x21u,0x22u,0x23u}) {
        actor[0x394]=role;
        for (unsigned style : styles) {
            field<unsigned>(stats,0x270)=style;
            const unsigned actual = nativeStyle();
            drawPendingPreview();
            check(packedStyle == nativePacked(actual), "preview matches native equipped/role bubble");
            check(offsetX == (actual==0x0b?45:0) && offsetY == (actual==0x0b?70:15),
                  "retail style-specific origin");
            check(worldX == 300 && worldY == 260,"pending position unchanged");
            const unsigned allocations=created, deletions=released, draws=drawn;
            drawPendingPreview();
            check(created==allocations && released==deletions && drawn==draws+2,
                  "same style reuses drawable");
            check(std::memcmp(&before,&pseudoDelayedSpace,sizeof(before))==0,
                  "render never changes requests/timing/position");
        }
    }
    const unsigned draws=drawn; canopy=true; drawPendingPreview();
    check(drawn==draws+1,"canopy still hides pending preview"); canopy=false;
    unsigned deletes=released; ++practiceSceneGeneration; drawPendingPreview();
    check(released==deletes+1,"same-address scene reconstruction releases old art");
    deletes=released; liveGame=game2; pseudoGame=game2; drawPendingPreview();
    check(released==deletes+1,"different scene releases old art");
    pseudoDelayedSpace.count=0; unsigned allocations=created; drawPendingPreview();
    check(created==allocations,"empty queue does not allocate"); pseudoDelayedSpace.count=2;
    for (bool* gate : {&practice,&pseudo,&supported,&sessionCurrent}) {
        *gate=false; deletes=released; drawPendingPreview();
        check(!practicePendingPreviewSprite && released==deletes+1,"inactive gate releases preview");
        *gate=true; drawPendingPreview();
    }
    actor[0x394]=0; field<void*>(actor,0x400)=nullptr; drawPendingPreview();
    check(packedStyle==nativePacked(kDefaultStyle),"missing stats safely uses retail default");
    field<void*>(liveGame,0x4b34)=nullptr; drawPendingPreview();
    check(packedStyle==nativePacked(kDefaultStyle),"missing player safely uses retail default");
    field<void*>(liveGame,0x4b34)=actor; field<void*>(actor,0x400)=stats;
    for (bool* failure : {&missingManager,&missingResource,&wrongClass}) {
        releasePendingPreview(); *failure=true; unsigned failures=practicePendingPreviewFailures;
        drawPendingPreview();
        check(!practicePendingPreviewSprite && practicePendingPreviewFailures==failures+1,
              "unavailable drawable is rejected safely");
        *failure=false; drawPendingPreview();
        check(practicePendingPreviewSprite!=nullptr,"drawable recovers next frame");
    }
    practice=false; drawPendingPreview();
    check(created==released,"every created drawable released exactly once");
    check(updated>0,"native animation update retained");
    check(practicePendingPreviewSprites==drawn && practicePendingPreviewCreates>0,
          "preview counters correspond to actual draw/create callbacks");
    std::printf("PASS: %u checks; 50 native style/role comparisons; lifecycle and ABI stubs\n",checks);
    return 0;
}
'''
    cpp = work / 'pending_skin_fixture.cpp'
    exe = work / 'pending_skin_fixture.exe'
    # Only absolute retail endpoint addresses are relocated. Production render
    # logic and all native function types remain verbatim; no test hook ships.
    header = (native / 'practice_pending_visual.h').read_text('utf-8-sig')
    header = header.replace('#pragma once', '')
    header, relocated = re.subn(
        r'reinterpret_cast<(\w+Fn)>\((k\w+|0x5c4893)\)',
        r'reinterpret_cast<\1>(remap(\2))', header)
    assert relocated == 9
    fixture = fixture.replace('// HEADER_INSERT', header)
    cpp.write_text(fixture, 'utf-8')
    compile_result = subprocess.run([
        args.compiler, '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
        '-Wno-unused-variable', '-Wno-unused-function', '-static',
        '-Wl,--image-base,0x10000000', '-I', str(native), str(cpp), '-o', str(exe)],
        capture_output=True, text=True, encoding='utf-8', errors='replace')
    (work / 'compile.txt').write_text(compile_result.stdout + compile_result.stderr, 'utf-8')
    compile_result.check_returncode()
    result = subprocess.run([str(exe)], capture_output=True, text=True, encoding='utf-8', timeout=30)
    (work / 'result.txt').write_text(result.stdout + result.stderr, 'utf-8')
    receipt = {
        'passed': result.returncode == 0, 'client_sha256': hashlib.sha256(client.read_bytes()).hexdigest(),
        'features_sha256': hashlib.sha256((native / 'features.cpp').read_bytes()).hexdigest(),
        'header_sha256': hashlib.sha256((native / 'practice_pending_visual.h').read_bytes()).hexdigest(),
        'fixture_sha256': hashlib.sha256(cpp.read_bytes()).hexdigest(),
        'exit_code': result.returncode, 'result': result.stdout + result.stderr,
        'game_started': False, 'installed_client_modified': False,
        'scope': 'Original native style selection/packing, compiled production preview; renderer boundary stubs.'}
    (work / 'receipt.json').write_text(json.dumps(receipt, ensure_ascii=True, indent=2)+'\n', 'utf-8')
    print(result.stdout + result.stderr, end='')
    result.check_returncode()


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--compiler', required=True)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--work', type=Path, required=True)
    parser.add_argument('--native-root', type=Path)
    run(parser.parse_args())

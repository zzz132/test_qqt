#!/usr/bin/env python3
"""Compile/run the production region-lock functions against an owned manager.

Extracts `practiceRegionFields`, `practiceRegionPlayerCell`, `practiceRegionRect`,
`practiceRegionLockBounds` and `practiceUnlockRegionTick` verbatim from the
candidate features.cpp, links the real `practice_region_bounds.h` and
`adventure_regions.h`, and drives a fake native region manager in owned memory.

Covered here (production state transitions, no game process):
  open marker -> toggle closed -> field rectangle restored
  native 0x5E801B terminal rewrite -> corrected again on the next tick
  idempotent tick while the rectangle already matches (no extra write)
  player walks into another field -> boundary follows the player
  player outside every field -> cursor-field fallback
  region manager replaced -> no stale correction
  cursor / +0xA4 / actor bytes are never written

Not covered: the opening branch itself (it needs the real 0x5E801B advance and
the 0x5C378F/0x5C3795 bounds getters), and in-game acceptance.
"""
import argparse
import hashlib
import json
import subprocess
import time
from pathlib import Path

PREFIX = r'''
#include <cstdarg>
#include <cstdio>
#include <cstring>
#include <vector>

#include "adventure_regions.h"
#include "practice_region_bounds.h"

template<class T> static T& field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}

static unsigned g_traceLines = 0;
static char g_lastTrace[256] = {};
static void practiceTracef(const char* format, ...) {
    va_list args;
    va_start(args, format);
    std::vsnprintf(g_lastTrace, sizeof(g_lastTrace), format, args);
    va_end(args);
    ++g_traceLines;
}

// Fixture-owned copies of the production state that lives outside the
// extracted functions.
namespace practice_checkpoint {
static bool legacy = false;
static bool legacyPracticeRules() { return legacy; }
}
static unsigned practiceExtraInstalled = 1;
static bool practiceUnlockRegions = false;
struct PracticeRegionState {
    uintptr_t manager = 0;
    uint32_t count = 0, cleared = 0, all = 0;
    int32_t rect[4] = {0, 0, 0, 0};
    bool valid = false;
};
static PracticeRegionState practiceRegionLogged;
static DWORD practiceRegionLoggedAt = 0;
struct PracticeRegionApplied {
    uint64_t generation = 0;
    uintptr_t game = 0;
    uintptr_t manager = 0;
    bool opened = false;
};
static PracticeRegionApplied practiceRegionApplied;
static uint64_t practiceSceneGeneration = 1;   // practice_scene.h factory counter

// Owned manager/world/scene used by the fixture.
static std::vector<unsigned char> g_manager;
static std::vector<unsigned char> g_game;
static std::vector<unsigned char> g_player;
static uintptr_t g_managerAddress = 0;
static bool g_sceneReady = false;

static bool practiceRegionCursor(void* game, void*& manager, QqtAdventureRegions::Cursor& cursor) {
    manager = nullptr;
    if (!g_sceneReady || !game) return false;
    auto* world = static_cast<unsigned char*>(game) + 0x1310;
    manager = field<void*>(world, 0x3b80);
    return manager && QqtAdventureRegions::Inspect(manager, cursor) &&
        field<void*>(manager, 0x1c) == world;
}
// The fixture keeps the manager already in the native terminal state, i.e. the
// rectangle is the whole map. The production function returns false in exactly
// that case (nothing to open), so this stub cannot hide an opening write.
static bool practiceRegionOpenWholeMap(void*) { return false; }
'''

TEST = r'''
static unsigned checks = 0, failures = 0;
#define CHECK(x) do { ++checks; if (!(x)) { ++failures; std::printf("FAIL line %d: %s\n", __LINE__, #x); } } while (0)

struct Field { int left, top, width, height; };

static const Field kFields[5] = {
    {4, 1, 5, 4},     // 0: cols 4..8,  rows 1..4
    {9, 1, 6, 6},     // 1: cols 9..14, rows 1..6
    {4, 6, 5, 5},     // 2: cols 4..8,  rows 6..10
    {9, 8, 6, 4},     // 3: cols 9..14, rows 8..11
    {15, 1, 6, 10},   // 4: cols 15..20, rows 1..10
};

static void writeU32(void* at, uint32_t value) { std::memcpy(at, &value, sizeof(value)); }
static uint32_t readU32(const void* at) { uint32_t v = 0; std::memcpy(&v, at, sizeof(v)); return v; }

static void buildScene(unsigned count) {
    ++practiceSceneGeneration;                  // factory construction boundary
    g_manager.assign(0x100, 0);
    g_game.assign(0x6000, 0);
    g_player.assign(0x1000, 0);
    g_sceneReady = true;
    auto* manager = g_manager.data();
    g_managerAddress = reinterpret_cast<uintptr_t>(manager);
    static unsigned char records[64 * 16] = {};
    for (unsigned i = 0; i < count; ++i) {
        writeU32(records + i * 16 + 0, static_cast<uint32_t>(kFields[i].left));
        writeU32(records + i * 16 + 4, static_cast<uint32_t>(kFields[i].top));
        writeU32(records + i * 16 + 8, static_cast<uint32_t>(kFields[i].width));
        writeU32(records + i * 16 + 12, static_cast<uint32_t>(kFields[i].height));
    }
    const void* begin = records;              // pointer to the first record
    std::memcpy(manager + 0x0c, &begin, sizeof(begin));
    void* end = records + count * 16;
    std::memcpy(manager + 0x10, &end, sizeof(end));
    writeU32(manager + 4, count - 1);            // native cursor at the last field
    manager[0xa4] = 1;                            // native terminal flag
    auto* game = g_game.data();
    auto* world = game + 0x1310;
    void* managerPtr = manager;
    std::memcpy(world + 0x3b80, &managerPtr, sizeof(managerPtr));
    void* worldPtr = world;
    std::memcpy(manager + 0x1c, &worldPtr, sizeof(worldPtr));
    // Movement actor slot used by the native cell check.
    void* player = g_player.data();
    std::memcpy(game + 0x4b38, &player, sizeof(player));
    // Whole-map rectangle, as 0x5E801B's terminal branch leaves it.
    writeU32(manager + 0x20, 0);
    writeU32(manager + 0x24, 0);
    writeU32(manager + 0x28, 21);
    writeU32(manager + 0x2c, 18);
}

static void playerCell(int col, int row) {
    const float x = static_cast<float>(col) * 40.0f + 20.0f;
    const float y = static_cast<float>(row) * 40.0f + 20.0f;
    std::memcpy(g_player.data() + 0x338, &x, sizeof(x));
    std::memcpy(g_player.data() + 0x33c, &y, sizeof(y));
}

static void restoreWholeMap() {
    writeU32(g_manager.data() + 0x20, 0);
    writeU32(g_manager.data() + 0x24, 0);
    writeU32(g_manager.data() + 0x28, 21);
    writeU32(g_manager.data() + 0x2c, 18);
}

static bool rectIs(const Field& f) {
    auto* m = g_manager.data();
    return int(readU32(m + 0x20)) == f.left && int(readU32(m + 0x24)) == f.top &&
        int(readU32(m + 0x28)) == f.width && int(readU32(m + 0x2c)) == f.height;
}

int main() {
    buildScene(5);
    playerCell(12, 3);   // inside field 1

    // Open once with the toggle on: the manager already holds the native
    // terminal whole-map rectangle, so only the marker is set.
    practiceUnlockRegions = true;
    practiceUnlockRegionTick(g_game.data());
    CHECK(practiceRegionApplied.opened);
    CHECK(practiceRegionApplied.manager == g_managerAddress);
    CHECK(practiceRegionApplied.game == reinterpret_cast<uintptr_t>(g_game.data()));
    CHECK(practiceRegionApplied.generation == practiceSceneGeneration);
    CHECK(rectIs(Field{0, 0, 21, 18}));

    // Close: the boundary of the field the player stands in comes back.
    const uint32_t cursorBefore = readU32(g_manager.data() + 4);
    const unsigned char allBefore = g_manager[0xa4];
    std::vector<unsigned char> playerBefore = g_player;
    practiceUnlockRegions = false;
    practiceUnlockRegionTick(g_game.data());
    CHECK(rectIs(kFields[1]));
    CHECK(readU32(g_manager.data() + 4) == cursorBefore);   // cursor untouched
    CHECK(g_manager[0xa4] == allBefore);                    // terminal flag untouched
    CHECK(g_player == playerBefore);                        // no actor write

    // A native terminal rewrite of the whole map must not survive: the next
    // tick puts the field boundary back.
    restoreWholeMap();
    practiceUnlockRegionTick(g_game.data());
    CHECK(rectIs(kFields[1]));

    // Old checkpoint prefixes must keep the historical whole-map rectangle
    // until Control11 changes the policy after verified resume.
    restoreWholeMap();
    practice_checkpoint::legacy = true;
    practiceUnlockRegionTick(g_game.data());
    CHECK(rectIs(Field{0, 0, 21, 18}));
    practice_checkpoint::legacy = false;
    practiceUnlockRegionTick(g_game.data());
    CHECK(rectIs(kFields[1]));

    // While it already matches, no further writes/traces happen.
    const unsigned traces = g_traceLines;
    practiceUnlockRegionTick(g_game.data());
    practiceUnlockRegionTick(g_game.data());
    CHECK(g_traceLines == traces);

    // The player walks into another field: the boundary follows the player.
    playerCell(6, 9);   // inside field 2
    practiceUnlockRegionTick(g_game.data());
    CHECK(rectIs(kFields[2]));
    CHECK(g_traceLines == traces + 1);

    // Outside every field: fall back to the cursor field, never the whole map.
    playerCell(20, 17);
    practiceUnlockRegionTick(g_game.data());
    CHECK(rectIs(kFields[4]));
    CHECK(std::strstr(g_lastTrace, "source=cursor") != nullptr);

    // A rebuilt scene is not corrected with stale state, even when both the
    // game and the manager are allocated at the same addresses (the
    // generation key must catch a real new construction).
    const uintptr_t previousManager = g_managerAddress;
    buildScene(5);
    CHECK(g_managerAddress == previousManager);
    const unsigned tracesAfterRebuild = g_traceLines;
    practiceUnlockRegionTick(g_game.data());
    CHECK(rectIs(Field{0, 0, 21, 18}));   // untouched: this manager was never opened
    CHECK(g_traceLines == tracesAfterRebuild);
    CHECK(!practiceRegionApplied.opened);

    std::printf("region-lock checks=%u failures=%u\n", checks, failures);
    return failures ? 1 : 0;
}
'''


def function(text, name):
    start = text.rindex('static', 0, text.index(name + '('))
    brace = text.index('{', start)
    depth = 1
    at = brace + 1
    while depth:
        if text[at] == '{':
            depth += 1
        elif text[at] == '}':
            depth -= 1
        at += 1
    return text[start:at]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--source-root', type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument('--work', type=Path, required=True)
    args = parser.parse_args()
    args.work.mkdir(parents=True, exist_ok=True)
    native = args.source_root / 'native/qqt-features-adapted'
    features = native / 'features.cpp'
    text = features.read_text(encoding='utf-8-sig')
    names = ['practiceRegionFields', 'practiceRegionPlayerCell', 'practiceRegionRect',
             'practiceRegionLockBounds', 'practiceUnlockRegionTick']
    body = '\n'.join(function(text, name) for name in names)
    include = '\n'.join('#include "' + (p).as_posix() + '"'
                        for p in [native / 'practice_region_bounds.h',
                                  args.source_root / 'native/qqt-features/adventure_regions.h'])
    source = args.work / 'region-lock.cpp'
    source.write_text(PREFIX.replace('#include "adventure_regions.h"\n#include "practice_region_bounds.h"', include)
                      + '\n' + body + '\n' + TEST, encoding='utf-8', newline='\n')
    exe = args.work / 'region-lock.exe'
    cmd = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
           str(source), '-o', str(exe)]
    started = time.monotonic()
    build = subprocess.run(cmd, capture_output=True, timeout=120)
    (args.work / 'compile.log').write_bytes(build.stdout + build.stderr)
    receipt = {
        'scope': 'extracted production region-lock functions over an owned fake manager; '
                 'not in-game acceptance',
        'features_sha256': hashlib.sha256(features.read_bytes()).hexdigest(),
        'helper_sha256': hashlib.sha256((native / 'practice_region_bounds.h').read_bytes()).hexdigest(),
        'extracted': names,
        'compile_returncode': build.returncode,
        'commands': [cmd],
    }
    if build.returncode:
        (args.work / 'RESULT.json').write_text(json.dumps(receipt, ensure_ascii=False, indent=2) + '\n',
                                               encoding='utf-8')
        print(build.stderr.decode('utf-8', 'replace')[-4000:])
        return 1
    run = subprocess.run([str(exe)], capture_output=True, timeout=60)
    (args.work / 'run.log').write_bytes(run.stdout + run.stderr)
    receipt['run_returncode'] = run.returncode
    receipt['run_output'] = run.stdout.decode('utf-8', 'replace').strip()
    receipt['seconds'] = round(time.monotonic() - started, 3)
    receipt['exe_sha256'] = hashlib.sha256(exe.read_bytes()).hexdigest()
    (args.work / 'RESULT.json').write_text(json.dumps(receipt, ensure_ascii=False, indent=2) + '\n',
                                           encoding='utf-8')
    print(receipt['run_output'])
    return run.returncode


if __name__ == '__main__':
    raise SystemExit(main())

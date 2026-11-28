"""Execute the verbatim production practiceRule function in an owned fixture.

This unit fixture extracts that one function without changing its text, uses
the production fallback header, and stubs the native factory/other subsystems.
It does not test the native factory ABI or start a Client.exe process. Full
module compilation and actual installation remain separate checks.
"""
import argparse
import hashlib
import json
from pathlib import Path
import subprocess


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source-root', type=Path, default=Path(__file__).resolve().parents[1])
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--output-dir', type=Path, required=True)
    args = parser.parse_args()
    args.output_dir.mkdir(parents=True, exist_ok=True)
    native = (args.source_root / 'native/qqt-features-adapted').resolve()
    header = (native / 'practice_scene.h').read_text(encoding='utf-8')
    start = header.index('static void* __cdecl practiceRule(void* game, int mode) {')
    body = header[start:header.index('\nusing InitScene', start)]
    body_sha = hashlib.sha256(body.encode('utf-8')).hexdigest()
    prefix = '''#include <algorithm>
#include <cassert>
#include <cstdio>
#include <cstdlib>
#include "''' + (native / 'ordinary_bubble_fallback.h').as_posix() + '''"
#if FIXTURE_PREDICTOR
#define QQT_PRACTICE_SCENE_PREDICTOR 1
#endif
static unsigned char sceneGame[0x5200], fixtureLayer[0x57000];
static bool practice, factorySucceeds, practiceAdventure = true;
static int constructedRule, expectedMode;
static int practiceRole, practiceLevel, practiceNativeRule = 1, practiceRecipe;
static unsigned adventurePoints[100];
static uint64_t practiceSceneGeneration;
[[maybe_unused]] static void* activeConstructedGame;
[[maybe_unused]] static bool practiceGrantedScene;
static unsigned factories, pseudoResets, positionResets;
static bool inPractice() { return practice; }
static void* clientLayer() { return fixtureLayer; }
template<class T> static T& field(void* object, unsigned offset) {
    return *reinterpret_cast<T*>(static_cast<unsigned char*>(object) + offset);
}
static void* __cdecl factoryStub(void* game, int mode) {
    assert(game == sceneGame && mode == expectedMode); ++factories;
    return factorySucceeds ? &constructedRule : nullptr;
}
template<class T> static T native(uintptr_t address) {
    assert(address == 0x5f47a9); return reinterpret_cast<T>(&factoryStub);
}
[[maybe_unused]] static void practiceTracef(const char*, ...) {}
extern "C" void qqt_practice_checkpoint_note_seed(uint32_t) {}
[[maybe_unused]] static void resetPseudoClient() { ++pseudoResets; }
[[maybe_unused]] static void practicePositionSceneConstructed() { ++positionResets; }
namespace qqt_practice {
static bool selectCharacter(unsigned char*, int) { std::abort(); }
static bool applyRecipe(unsigned char*, int) { std::abort(); }
}
'''
    suffix = '''
static void markRecoveryState() {
    using namespace qqt_bubble_fallback;
    scene = sceneGame;
    pending[0] = {{123456, 8, 4, 5}, 1000, true}; pendingCount = 1;
    seen[0].key = {123455, 8, 4, 5}; seenCount = 1;
}
int main() {
    static_assert(sizeof(void*) == 4, "x86 ABI fixture");
    // Exercise the production Win32 readable-span predicate on owned pages;
    // the Unicorn suite separately uses a deterministic page-state boundary.
    void* pages = VirtualAlloc(nullptr, 8192, MEM_RESERVE | MEM_COMMIT, PAGE_READWRITE);
    assert(pages && qqt_bubble_fallback::readable(pages, 8192));
    DWORD previous = 0;
    assert(VirtualProtect(static_cast<unsigned char*>(pages)+4096, 4096, PAGE_NOACCESS, &previous));
    assert(qqt_bubble_fallback::readable(pages, 4096));
    assert(!qqt_bubble_fallback::readable(static_cast<unsigned char*>(pages)+4092, 8));
    assert(VirtualProtect(pages, 4096, PAGE_READWRITE | PAGE_GUARD, &previous));
    assert(!qqt_bubble_fallback::readable(pages, 4));
    assert(!qqt_bubble_fallback::readable(nullptr, 4));
    assert(!qqt_bubble_fallback::readable(reinterpret_cast<void*>(UINTPTR_MAX-3), 8));
    assert(VirtualFree(pages, 0, MEM_RELEASE));
    unsigned groups = 0;
    for (unsigned mode = 0; mode != 2; ++mode) {
        practice = mode != 0; expectedMode = practice ? 0x0c : 3;
        const uint64_t generation = practiceSceneGeneration;
        const uint32_t seed = field<uint32_t>(sceneGame, 0x10);
        const uint32_t clock = field<uint32_t>(sceneGame, 0x4b48);
        markRecoveryState(); factorySucceeds = false;
        assert(practiceRule(sceneGame, 3) == nullptr);
        assert(qqt_bubble_fallback::pendingCount == 1);
        assert(qqt_bubble_fallback::seenCount == 1);
        assert(qqt_bubble_fallback::scene == sceneGame);
        assert(practiceSceneGeneration == generation); ++groups;
        // Same address, RNG, clock, map, grid and actors: only a successful
        // factory boundary distinguishes this reconstruction from the old scene.
        factorySucceeds = true;
        assert(practiceRule(sceneGame, 3) == &constructedRule);
        assert(qqt_bubble_fallback::pendingCount == (FIXTURE_PREDICTOR ? 0u : 1u));
        assert(qqt_bubble_fallback::seenCount == (FIXTURE_PREDICTOR ? 0u : 1u));
        assert(qqt_bubble_fallback::scene == (FIXTURE_PREDICTOR ? nullptr : sceneGame));
        assert(field<uint32_t>(sceneGame, 0x10) == seed);
        assert(field<uint32_t>(sceneGame, 0x4b48) == clock);
        assert(practiceSceneGeneration == generation + (FIXTURE_PREDICTOR ? mode : 0));
        ++groups;
    }
    assert(factories == 4);
    assert(pseudoResets == (FIXTURE_PREDICTOR ? 1u : 0u));
    assert(positionResets == (FIXTURE_PREDICTOR ? 1u : 0u));
    std::printf("bubble factory hook: predictor=%u, %u groups passed\\n", FIXTURE_PREDICTOR, groups);
}
'''
    source = args.output_dir / 'bubble-scene-construction.cpp'
    source.write_text(prefix + body + suffix, encoding='utf-8')
    results = []
    for predictor in (0, 1):
        name = 'bubble-scene-construction-' + str(predictor)
        executable = args.output_dir / (name + '.exe')
        command = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
                   '-static', '-DFIXTURE_PREDICTOR=' + str(predictor),
                   str(source), '-o', str(executable)]
        compiled = subprocess.run(command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                                  text=True, encoding='utf-8', errors='replace')
        (args.output_dir / (name + '-build.log')).write_text(compiled.stdout, encoding='utf-8')
        if compiled.returncode:
            print(compiled.stdout)
            return compiled.returncode
        ran = subprocess.run([str(executable)], stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
                             text=True, encoding='utf-8', errors='replace')
        (args.output_dir / (name + '-run.log')).write_text(ran.stdout, encoding='utf-8')
        print(ran.stdout, end='')
        if ran.returncode:
            return ran.returncode
        results.append({'predictor': predictor, 'groups': 4,
                        'executable_sha256': hashlib.sha256(executable.read_bytes()).hexdigest()})
    report = {'scope': __doc__, 'verbatim_practice_rule_sha256': body_sha,
              'practice_scene_header_sha256': hashlib.sha256((native / 'practice_scene.h').read_bytes()).hexdigest(),
              'fallback_header_sha256': hashlib.sha256((native / 'ordinary_bubble_fallback.h').read_bytes()).hexdigest(),
              'results': results}
    (args.output_dir / 'bubble-scene-construction.json').write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
    return 0


if __name__ == '__main__':
    raise SystemExit(main())

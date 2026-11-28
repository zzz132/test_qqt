#!/usr/bin/env python3
"""Compile/run the extracted production F5/F9 router with deterministic stubs.

Extracts `practiceCheckpointKeys` verbatim from the candidate features.cpp and
drives key/foreground/phase sequences through it. This is the hotkey edge and
slot-routing layer only: the endpoints are stand-ins that record which slot and
which mode the router asked for. No game process, keyboard or window is used.
"""
import argparse
import hashlib
import json
import re
import subprocess
import time
from pathlib import Path

STUB = r'''
#include <cstdio>
#include <cstring>
#include <string>
#include <vector>
#include <utility>
using DWORD = unsigned;
using HWND = void*;
constexpr int VK_F5 = 116, VK_F9 = 120;

struct Env {
    unsigned down = 0;          // bit0 F5, bit1 F9
    bool practice = true;
    bool adventure = true;
    unsigned fgPid = 42;
    std::vector<std::pair<int, int>> calls;  // (kind, slot)
};
static Env env;
static bool practiceAdventure = true;
static bool practicePositionMode = false;
static DWORD practiceCheckpointLastSave = 0;
static DWORD practiceCheckpointLastRestore = 0;

enum { kFullSave = 1, kFullRestore = 2, kPosSave = 3, kPosRestore = 4 };
static bool inPractice() { return env.practice; }
static int GetAsyncKeyState(int key) {
    const unsigned bit = key == VK_F5 ? 1u : key == VK_F9 ? 2u : 0u;
    return (env.down & bit) ? 0x8000 : 0;
}
static HWND GetForegroundWindow() { return reinterpret_cast<HWND>(1); }
static unsigned GetWindowThreadProcessId(HWND, DWORD* pid) { *pid = env.fgPid; return 1; }
static unsigned GetCurrentProcessId() { return 42; }
static void practiceBubbleCorrectionReset() {}
template<class... Args> static void practiceTracef(const char*, Args...) {}
static void practicePositionSaveNative() { env.calls.push_back({kPosSave, 0}); }
static void practicePositionRestoreNative() { env.calls.push_back({kPosRestore, 0}); }
static void practiceCheckpointSave(unsigned slot) { env.calls.push_back({kFullSave, int(slot)}); }
static void practiceCheckpointRestore(unsigned slot) { env.calls.push_back({kFullRestore, int(slot)}); }
'''

TEST = r'''
static unsigned checks = 0, failures = 0;
#define CHECK(x) do { ++checks; if (!(x)) { ++failures; std::printf("FAIL line %d: %s\n", __LINE__, #x); } } while (0)

// Begin a case from a released key, cleared endpoints and cleared throttle
// timers, so each sequence starts from the same documented state.
static void reset(DWORD now) {
    env.down = 0;
    env.fgPid = 42;
    env.practice = true;
    practiceAdventure = true;
    practicePositionMode = false;
    practiceCheckpointKeys(reinterpret_cast<void*>(1), now);   // release edge
    env.calls.clear();
    practiceCheckpointLastSave = 0;
    practiceCheckpointLastRestore = 0;
}

static void tick(unsigned down, DWORD now) { env.down = down; practiceCheckpointKeys(reinterpret_cast<void*>(1), now); }
static unsigned count(int kind) {
    unsigned n = 0;
    for (auto& call : env.calls) if (call.first == kind) ++n;
    return n;
}

int main() {
    reset(1000);

    // 1) F5 then F9 then F5: the second F5 must still reach the same slot,
    //    so the newest save is the one the next F9 will load.
    tick(1, 2000);                 // F5
    CHECK(count(kFullSave) == 1);
    CHECK(env.calls.back().second == 1);
    tick(0, 2016);
    tick(2, 3000);                 // F9
    CHECK(count(kFullRestore) == 1);
    CHECK(env.calls.back().second == 1);
    tick(0, 3016);
    tick(1, 5000);                 // F5 after the restore finished
    CHECK(count(kFullSave) == 2);
    CHECK(env.calls.back().second == 1);

    // 2) A held key produces exactly one call.
    reset(2000);
    for (DWORD t = 2000; t < 2400; t += 16) tick(1, t);
    CHECK(count(kFullSave) == 1);

    // 3) Each intentional release/press saves again, including within 600 ms.
    reset(2000);
    tick(1, 2000);
    tick(0, 2016);
    tick(1, 2200);
    CHECK(count(kFullSave) == 2);
    tick(0, 2216);
    tick(1, 2800);
    CHECK(count(kFullSave) == 3);

    // 4) F5 and F9 in the same tick both run, F9 does not cancel F5.
    reset(4000);
    tick(3, 4000);
    CHECK(count(kFullSave) == 1);
    CHECK(count(kFullRestore) == 1);

    // 5) Foreground loss consumes the edge without a call.
    reset(2000);
    env.fgPid = 17;
    tick(1, 2000);
    CHECK(env.calls.empty());
    tick(0, 2016);
    env.fgPid = 42;
    tick(1, 4000);
    CHECK(count(kFullSave) == 1);

    // 6) Position mode routes both keys away from the complete checkpoint.
    reset(2000);
    practicePositionMode = true;   // UI-selected mode
    tick(1, 2000);
    tick(0, 2016);
    tick(2, 3000);
    CHECK(count(kPosSave) == 1);
    CHECK(count(kPosRestore) == 1);
    CHECK(count(kFullSave) == 0);
    CHECK(count(kFullRestore) == 0);

    // Fast F5 -> F9 -> F5 must not lose the replacement checkpoint in either
    // mode. Endpoint save/load tests independently verify actual slot content.
    for (bool position : {false, true}) {
        reset(1000);
        practicePositionMode = position;
        tick(1, 2000); tick(0, 2010);
        tick(2, 2100); tick(0, 2110);
        tick(1, 2200); tick(0, 2210);
        tick(2, 2300);
        CHECK(count(position ? kPosSave : kFullSave) == 2);
        CHECK(count(position ? kPosRestore : kFullRestore) == 2);
    }

    // 7) Outside a practice adventure scene nothing is routed or recorded.
    reset(2000);
    env.practice = false;
    tick(1, 2000);
    CHECK(env.calls.empty());
    env.practice = true;
    practiceAdventure = false;
    tick(1, 2000);
    CHECK(env.calls.empty());

    std::printf("hotkey-router checks=%u failures=%u calls=%u\n", checks, failures,
                unsigned(env.calls.size()));
    return failures ? 1 : 0;
}
'''


def function(text, name):
    start = text.index('static void ' + name + '(')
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
    parser.add_argument('--git-ref', help='Unchanged source revision for a negative control')
    parser.add_argument('--work', type=Path, required=True)
    args = parser.parse_args()
    args.work.mkdir(parents=True, exist_ok=True)
    features = args.source_root / 'native/qqt-features-adapted/features.cpp'
    if args.git_ref:
        text = subprocess.check_output(['git', '-C', str(args.source_root), 'show',
            args.git_ref + ':native/qqt-features-adapted/features.cpp']).decode('utf-8-sig')
    else:
        text = features.read_text(encoding='utf-8-sig')
    router = function(text, 'practiceCheckpointKeys')
    source = args.work / 'hotkey-router.cpp'
    source.write_text(STUB + '\n' + router + '\n' + TEST, encoding='utf-8', newline='\n')
    exe = args.work / 'hotkey-router.exe'
    cmd = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
           str(source), '-o', str(exe)]
    started = time.monotonic()
    build = subprocess.run(cmd, capture_output=True, timeout=120)
    (args.work / 'compile.log').write_bytes(build.stdout + build.stderr)
    receipt = {
        'scope': 'extracted production practiceCheckpointKeys; stand-in OS endpoints '
                 '(no game process, keyboard or window)',
        'features_text_sha256': hashlib.sha256(text.encode('utf-8')).hexdigest(),
        'source_ref': args.git_ref or 'working tree',
        'router_sha256': hashlib.sha256(router.encode('utf-16-le')).hexdigest(),
        'compile_returncode': build.returncode,
        'commands': [cmd],
    }
    if build.returncode:
        (args.work / 'RESULT.json').write_text(json.dumps(receipt, ensure_ascii=False, indent=2) + '\n',
                                               encoding='utf-8')
        print(build.stderr.decode('utf-8', 'replace')[-3000:])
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
    if run.returncode:
        print(run.stdout.decode('utf-8', 'replace')[-3000:])
    return run.returncode


if __name__ == '__main__':
    raise SystemExit(main())

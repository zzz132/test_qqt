#!/usr/bin/env python3
"""DirectInput lifecycle regression for the zero-latency practice idle tick.

The real qqt_practice_space_input::Keyboard (practice_space_input.h) runs against
a counting DirectInput COM substitute. The maintenance branch of
practiceTickApply(), pseudoClientHasState() and resetPseudoClient() are extracted
verbatim from native/qqt-features-adapted/features.cpp.

Covered here:
  * 64/128/256 zero-latency idle frames: configure once, no per-frame restore,
    with a GetDeviceState substitute that keeps a movement direction bit held;
  * a stale pseudo session/queues at the zero-latency boundary: reset exactly
    once, clearing the queues and releasing the device;
  * an explicit lifecycle reset (latency change / scene exit contract) and the
    Poll lease-invalid stop: each restores exactly once;
  * final COM reference balance at 1.

Scope: call counts and extracted production branches only. This does not run
the game, reproduce driver timing, player displacement or the reported hang,
and it does not substitute for in-game verification.

Example:
  python scripts/test-practice-keyboard-lifecycle.py \
      --source-root native/qqt-features-adapted \
      --output E:/QQ堂/工作区/练习慢走卡死修复-20261111/deepseek-evidence
On an old checkout the same command must fail: the extracted idle branch then
resets every frame and the 64-frame checkpoint reports configured=64.
"""

import argparse
import hashlib
import json
import re
import subprocess
import sys
from datetime import datetime, timezone
from pathlib import Path

REPO = Path(__file__).resolve().parent.parent
DEFAULT_SOURCE_ROOT = REPO / "native" / "qqt-features-adapted"
DEFAULT_OUTPUT = REPO.parent / "deepseek-evidence"
DEFAULT_COMPILER = Path(
    r"E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/i686-w64-mingw32-clang++.exe")
COMPILE_TIMEOUT = 90
RUN_TIMEOUT = 30


class ExtractError(RuntimeError):
    pass


def sha256(path):
    return hashlib.sha256(Path(path).read_bytes()).hexdigest()


def match_brace(text, open_index):
    """Return the index just after the brace matching text[open_index]."""
    depth = 0
    index = open_index
    state = "code"
    while index < len(text):
        char = text[index]
        if state == "code":
            if char == "/" and text.startswith("//", index):
                state = "line"
                index += 2
                continue
            if char == "/" and text.startswith("/*", index):
                state = "block"
                index += 2
                continue
            if char == '"':
                state = "string"
            elif char == "'":
                state = "char"
            elif char == "{":
                depth += 1
            elif char == "}":
                depth -= 1
                if depth == 0:
                    return index + 1
        elif state == "line":
            if char == "\n":
                state = "code"
        elif state == "block":
            if char == "*" and text.startswith("*/", index):
                state = "code"
                index += 2
                continue
        elif state in ("string", "char"):
            if char == "\\":
                index += 2
                continue
            if (state == "string" and char == '"') or (state == "char" and char == "'"):
                state = "code"
        index += 1
    raise ExtractError("unbalanced braces after index %d" % open_index)


def extract_function(text, signature):
    start = text.find(signature)
    if start < 0:
        raise ExtractError("missing function: " + signature)
    brace = text.find("{", start)
    if brace < 0:
        raise ExtractError("missing body: " + signature)
    return text[start:match_brace(text, brace)]


def extract_maintenance(text):
    """Extract the pseudo-client maintenance if/else from practiceTickApply."""
    marker = "    if (pseudoClientActive()) {"
    start = text.find(marker)
    if start < 0:
        raise ExtractError("missing pseudo-client maintenance branch")
    first_end = match_brace(text, text.find("{", start))
    end = first_end
    tail = text[first_end:]
    match = re.match(r"\s*else\s+if\s*\(.*?\)\s*\{", tail, re.S)
    if not match:
        match = re.match(r"\s*else\s*\{", tail, re.S)
    if match:
        else_brace = first_end + match.end() - 1
        end = match_brace(text, else_brace)
    return text[start:end]


def build_harness(features):
    reset = extract_function(features, "static void resetPseudoClient() {")
    try:
        predicate = extract_function(features, "static bool pseudoClientHasState() {")
    except ExtractError:
        predicate = None
    maintenance = extract_maintenance(features)
    if "pseudoClientHasState" in maintenance and predicate is None:
        raise ExtractError("maintenance references pseudoClientHasState without its definition")

    prefix = r'''
#define WIN32_LEAN_AND_MEAN
#define NOMINMAX
#include <windows.h>
#include <cstdio>
#include <cstring>
#include "practice_space_input.h"

// Counting DirectInput COM endpoints. These are substitutes, not a driver.
static unsigned bufferSize = 0, configured = 0, restored = 0, acquired = 0,
                unacquired = 0, addRefCalls = 0;
static ULONG refs = 1;
static ULONG __stdcall substituteAddRef(void*) { ++addRefCalls; return ++refs; }
static ULONG __stdcall substituteRelease(void*) { return --refs; }
static HRESULT __stdcall substituteGetProperty(void*, REFGUID, LPDIPROPHEADER h) {
    reinterpret_cast<DIPROPDWORD*>(h)->dwData = bufferSize;
    return S_OK;
}
static HRESULT __stdcall substituteSetProperty(void*, REFGUID, LPCDIPROPHEADER h) {
    const DWORD size = reinterpret_cast<const DIPROPDWORD*>(h)->dwData;
    bufferSize = size;
    if (size) ++configured; else ++restored;
    return S_OK;
}
static HRESULT __stdcall substituteAcquire(void*) { ++acquired; return S_OK; }
static HRESULT __stdcall substituteUnacquire(void*) { ++unacquired; return S_OK; }

struct FakeEvent { DWORD offset, data, stamp; };
static FakeEvent pendingEvents[8] = {};
static unsigned pendingEventCount = 0;
static void queueEvent(DWORD offset, DWORD data, DWORD stamp) {
    pendingEvents[pendingEventCount++] = FakeEvent{offset, data, stamp};
}
static HRESULT __stdcall substituteGetData(void*, DWORD, void* out, LPDWORD count, DWORD) {
    DWORD take = *count < pendingEventCount ? *count : pendingEventCount;
    auto* events = static_cast<DIDEVICEOBJECTDATA*>(out);
    for (DWORD i = 0; i < take; ++i) {
        events[i].dwOfs = pendingEvents[i].offset;
        events[i].dwData = pendingEvents[i].data;
        events[i].dwTimeStamp = pendingEvents[i].stamp;
        events[i].dwSequence = 0;
        events[i].uAppData = 0;
    }
    pendingEventCount = 0;
    *count = take;
    return S_OK;
}

// State referenced by the verbatim extracted production functions.
struct FakeSession {
    void* game = nullptr;
    uint64_t generation = 0;
    bool active() const { return game != nullptr; }
    void clear() { game = nullptr; generation = 0; }
};
struct FakeDelayedSpace { void reset() {} };
static FakeSession pseudoSession;
static void* pseudoGame = nullptr;
static bool pseudoHasState = false;
static bool pseudoDelivering = false;
static bool pseudoLocalBubbleCreating = false;
static unsigned char pseudoNPCs[8], pseudoMessages[8], pseudoBubbleAcks[8],
                     pseudoExplosionKeys[8], pseudoBubbleUploadQueue[8];
static void* pseudoLocalBubbleReceiver[2] = {};
static unsigned pseudoMonsterQueryDepth = 0;
static FakeDelayedSpace pseudoDelayedSpace;
static void releasePendingPreview() {}
static void resetPracticeTargetHistory() {}
static bool pseudoClientActive() { return false; } // zero-latency idle path
static bool practiceCheckpointReplaySuppressPseudo() { return false; }
static void capturePseudoNPCs(void*) {}
static void processPseudoClientQueues() {}

'''
    suffix = r'''
static void maintenance(void* game) {
''' + maintenance + r'''
}

static void* device = nullptr;
static const unsigned kSpaceScan = 0x39;
static const unsigned kDirectionScan = 0x26;
static uint32_t frameIndex = 0;
static bool previousSpaceDown = false;
static unsigned pressesSeen = 0;
static int failures = 0;

// The substitute GetDeviceState always reports a held movement direction, so
// the lifecycle checks do not depend on an all-zero keyboard snapshot.
static void nativeGetDeviceState(bool spaceDown, unsigned char* keys) {
    std::memset(keys, 0, 256);
    keys[kDirectionScan] = 0x80;
    if (spaceDown) keys[kSpaceScan] = 0x80;
}

static void check(bool ok, const char* phase, const char* what) {
    std::printf("%s %-46s %s\n", ok ? "PASS" : "FAIL", phase, what);
    if (!ok) ++failures;
}

static void checkCounters(const char* phase, unsigned wantConfigured, unsigned wantRestored,
                          unsigned wantAcquired, unsigned wantUnacquired, ULONG wantRefs) {
    std::printf("  %s configured=%u restored=%u acquire=%u unacquire=%u refs=%lu addRef=%u\n",
                phase, configured, restored, acquired, unacquired, refs, addRefCalls);
    check(configured == wantConfigured && restored == wantRestored &&
          acquired == wantAcquired && unacquired == wantUnacquired && refs == wantRefs,
          phase, "DirectInput lifecycle counters");
}

static bool pollFrame(bool spaceDown, bool directionEvent) {
    unsigned char nativeKeys[256];
    nativeGetDeviceState(spaceDown, nativeKeys);
    const uint32_t tick = frameIndex * 4u;
    if (directionEvent) queueEvent(kDirectionScan, 0x80, tick);
    const bool down = (nativeKeys[kSpaceScan] & 0x80) != 0;
    const auto sample = qqt_practice_space_input::keyboard.sample(
        &device, kSpaceScan, down, previousSpaceDown, tick);
    previousSpaceDown = down;
    ++frameIndex;
    pressesSeen += sample.presses;
    if (!sample.buffered) { check(false, "poll", "buffered sample available"); return false; }
    if (nativeKeys[kDirectionScan] != 0x80) {
        check(false, "poll", "held direction bit retained");
        return false;
    }
    return true;
}

static void seedStalePseudoState() {
    std::memset(pseudoNPCs, 0xa5, sizeof(pseudoNPCs));
    std::memset(pseudoMessages, 0xa5, sizeof(pseudoMessages));
    std::memset(pseudoBubbleAcks, 0xa5, sizeof(pseudoBubbleAcks));
    std::memset(pseudoExplosionKeys, 0xa5, sizeof(pseudoExplosionKeys));
    std::memset(pseudoBubbleUploadQueue, 0xa5, sizeof(pseudoBubbleUploadQueue));
    pseudoLocalBubbleReceiver[0] = reinterpret_cast<void*>(0x31);
    pseudoLocalBubbleReceiver[1] = reinterpret_cast<void*>(0x32);
    pseudoSession.game = reinterpret_cast<void*>(0x11);
    pseudoSession.generation = 1;
    pseudoGame = reinterpret_cast<void*>(0x22);
    pseudoHasState = true;
    pseudoDelivering = true;
    pseudoLocalBubbleCreating = true;
    pseudoMonsterQueryDepth = 2;
}

static bool allZero(const unsigned char* data, size_t size) {
    for (size_t i = 0; i < size; ++i) if (data[i]) return false;
    return true;
}

int main() {
    void* vtable[11] = {};
    vtable[1] = reinterpret_cast<void*>(&substituteAddRef);
    vtable[2] = reinterpret_cast<void*>(&substituteRelease);
    vtable[5] = reinterpret_cast<void*>(&substituteGetProperty);
    vtable[6] = reinterpret_cast<void*>(&substituteSetProperty);
    vtable[7] = reinterpret_cast<void*>(&substituteAcquire);
    vtable[8] = reinterpret_cast<void*>(&substituteUnacquire);
    vtable[10] = reinterpret_cast<void*>(&substituteGetData);
    device = vtable;

    // 64/128/256 zero-latency idle frames, one continuous device session.
    for (unsigned frame = 0; frame < 64; ++frame) {
        if (!pollFrame(false, frame == 16)) return 1;
        maintenance(nullptr);
    }
    checkCounters("idle-64", 1, 0, 1, 1, 2);
    if (failures) return 1;
    for (unsigned frame = 64; frame < 128; ++frame) {
        if (!pollFrame(false, false)) return 1;
        maintenance(nullptr);
    }
    checkCounters("idle-128", 1, 0, 1, 1, 2);
    if (failures) return 1;
    for (unsigned frame = 128; frame < 256; ++frame) {
        if (!pollFrame(false, false)) return 1;
        maintenance(nullptr);
    }
    checkCounters("idle-256", 1, 0, 1, 1, 2);
    if (failures) return 1;

    // A real tap still yields one buffered press under the same session.
    if (!pollFrame(true, false)) return 1;
    maintenance(nullptr);
    if (!pollFrame(false, false)) return 1;
    maintenance(nullptr);
    check(pressesSeen == 1, "idle-tap", "one press counted");
    checkCounters("idle-tap", 1, 0, 1, 1, 2);
    if (failures) return 1;

    // Stale zero-latency pseudo state: one cleanup, then silence.
    seedStalePseudoState();
    maintenance(nullptr);
    check(restored == 1 && refs == 1, "stale-boundary", "cleanup once restores and releases");
    check(pseudoSession.game == nullptr && pseudoGame == nullptr && !pseudoHasState &&
          !pseudoDelivering && !pseudoLocalBubbleCreating && pseudoMonsterQueryDepth == 0,
          "stale-boundary", "session and flags cleared");
    check(allZero(pseudoNPCs, sizeof(pseudoNPCs)) &&
          allZero(pseudoMessages, sizeof(pseudoMessages)) &&
          allZero(pseudoBubbleAcks, sizeof(pseudoBubbleAcks)) &&
          allZero(pseudoExplosionKeys, sizeof(pseudoExplosionKeys)) &&
          allZero(pseudoBubbleUploadQueue, sizeof(pseudoBubbleUploadQueue)) &&
          pseudoLocalBubbleReceiver[0] == nullptr && pseudoLocalBubbleReceiver[1] == nullptr,
          "stale-boundary", "queued pseudo state cleared");
    for (unsigned frame = 0; frame < 64; ++frame) maintenance(nullptr);
    check(restored == 1 && refs == 1, "stale-boundary", "no further cleanup after state is gone");
    checkCounters("stale-boundary", 1, 1, 2, 2, 1);
    if (failures) return 1;

    // An explicit lifecycle reset (latency change / scene exit) always stops.
    if (!pollFrame(false, false)) return 1;
    resetPseudoClient();
    check(restored == 2 && refs == 1, "explicit-reset", "unconditional reset restores once");
    checkCounters("explicit-reset", 2, 2, 4, 4, 1);
    if (failures) return 1;

    // Poll's lease-invalid path stops exactly once; a repeated stop is a no-op.
    if (!pollFrame(false, false)) return 1;
    qqt_practice_space_input::keyboard.stop();
    check(restored == 3 && bufferSize == 0 && refs == 1, "lease-stop", "stop restores once");
    qqt_practice_space_input::keyboard.stop();
    check(restored == 3 && refs == 1, "lease-stop", "repeated stop is inert");
    checkCounters("lease-stop", 3, 3, 6, 6, 1);
    check(refs == 1, "final", "COM reference balance");
    if (failures) {
        std::printf("RESULT: FAIL\n");
        return 1;
    }
    std::puts("PASS: zero-latency idle maintenance keeps one DirectInput session; "
              "boundaries restore exactly once");
    return 0;
}
'''
    production = "// Extracted production reset.\n" + reset + "\n"
    if predicate:
        production += "// Extracted production predicate.\n" + predicate + "\n"
    return prefix + production + suffix


def main():
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--source-root", type=Path, default=DEFAULT_SOURCE_ROOT,
                        help="Directory containing features.cpp and practice_space_input.h")
    parser.add_argument("--output", type=Path, default=DEFAULT_OUTPUT,
                        help="Evidence directory (created if missing)")
    parser.add_argument("--compiler", type=Path, default=DEFAULT_COMPILER,
                        help="Existing i686 llvm-mingw clang++")
    parser.add_argument("--label", default="after",
                        help="Evidence filename suffix, e.g. before/after")
    args = parser.parse_args()

    source_root = args.source_root.resolve()
    features_path = source_root / "features.cpp"
    keyboard_path = source_root / "practice_space_input.h"
    for path in (features_path, keyboard_path):
        if not path.is_file():
            parser.error("missing source: " + str(path))
    if not args.compiler.is_file():
        parser.error("missing compiler: " + str(args.compiler))
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)

    features = features_path.read_text(encoding="utf-8-sig")
    try:
        harness = build_harness(features)
    except ExtractError as error:
        record = {
            "at_utc": datetime.now(timezone.utc).isoformat(),
            "label": args.label,
            "source_root": str(source_root),
            "features_sha256": sha256(features_path),
            "keyboard_sha256": sha256(keyboard_path),
            "error": str(error),
            "scope": "DirectInput lifecycle call counts from verbatim production branches only.",
        }
        (output / ("practice-keyboard-lifecycle-" + args.label + ".json")) \
            .write_text(json.dumps(record, ensure_ascii=False, indent=2) + "\n",
                        encoding="utf-8")
        print(record["error"], file=sys.stderr)
        return 2

    fixture_path = output / ("practice-keyboard-lifecycle-fixture-" + args.label + ".cpp")
    binary_path = output / ("practice-keyboard-lifecycle-fixture-" + args.label + ".exe")
    fixture_path.write_text(harness, encoding="utf-8")
    command = [str(args.compiler), "-std=c++17", "-O2", "-Wall", "-Wextra", "-Werror",
               "-static", "-I", str(source_root), str(fixture_path), "-o", str(binary_path)]
    build = subprocess.run(command, capture_output=True, text=True, encoding="utf-8",
                           errors="replace", timeout=COMPILE_TIMEOUT)
    run = None
    if build.returncode == 0:
        run = subprocess.run([str(binary_path)], capture_output=True, text=True,
                             encoding="utf-8", errors="replace", timeout=RUN_TIMEOUT)
    record = {
        "at_utc": datetime.now(timezone.utc).isoformat(),
        "label": args.label,
        "source_root": str(source_root),
        "features_sha256": sha256(features_path),
        "keyboard_sha256": sha256(keyboard_path),
        "compiler": str(args.compiler),
        "build_exit": build.returncode,
        "build_stderr": build.stderr,
        "run_exit": run.returncode if run else None,
        "output": run.stdout if run else "",
        "run_stderr": run.stderr if run else "",
        "scope": "Actual Keyboard class plus verbatim extracted reset/maintenance/predicate. "
                 "Counting DirectInput substitutes; no game, driver timing, displacement or hang.",
    }
    record_path = output / ("practice-keyboard-lifecycle-" + args.label + ".json")
    record_path.write_text(json.dumps(record, ensure_ascii=False, indent=2) + "\n",
                           encoding="utf-8")
    print(json.dumps(record, ensure_ascii=False, indent=2))
    if build.returncode != 0:
        return 2
    return run.returncode


if __name__ == "__main__":
    sys.exit(main())

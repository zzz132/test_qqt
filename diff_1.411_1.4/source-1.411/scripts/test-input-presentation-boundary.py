"""Test a real x86 timing header and targeted regressions using owned fake time.

Usage: python test-input-presentation-boundary.py --header PATH --out NEW_DIR --compiler PATH
Only NEW_DIR is written. No Client, install, virtual desktop or real timer runs.
The fixture lives in scripts/fixtures/input-presentation-boundary.cpp.
"""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import os


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def one_replace(text, before, after, label):
    if text.count(before) != 1:
        raise ValueError(label + ': expected exactly one anchor in the actual header')
    return text.replace(before, after, 1)


def main():
    parser = argparse.ArgumentParser(__doc__)
    parser.add_argument('--header', type=Path, required=True)
    parser.add_argument('--out', type=Path, required=True)
    parser.add_argument('--compiler', type=Path, required=True)
    args = parser.parse_args()
    source = args.header.resolve(strict=True)
    compiler = args.compiler.resolve(strict=True)
    output = args.out.resolve()
    template = (Path(__file__).parent / 'fixtures/input-presentation-boundary.cpp').resolve(strict=True)
    if output.is_relative_to(source.parent):
        raise ValueError('Output may not write the actual header directory')
    output.mkdir(parents=True, exist_ok=False)
    source_pin = sha(source)
    refresh_header = source.parent / 'display_refresh_rate.h'
    refresh_pin = sha(refresh_header)
    raw = source.read_bytes()
    original = raw.decode('utf-8-sig').replace('\r\n', '\n')
    (output/'source-original.h').write_bytes(raw)
    tick_reload = ('    // F9/replay may take over the clock inside an operation pump.\n'
                   '    tick = *reinterpret_cast<Tick*>(kTickSlot);\n'
                   '    if (tick != &clientTick) {\n'
                   '        state.deadline = 0;\n'
                   '        state.operationCostTicks = state.operationLightCostTicks = 0;\n'
                   '        state.operationCompletedLight = false;\n'
                   '    }\n')
    # A real regression must fail the same positive tests; no alternate expected
    # assertions are compiled for the mutated header.
    cached_tick = one_replace(original, tick_reload, '', 'cached-Tick mutation')
    cached_tick = one_replace(cached_tick, '    auto tick = *reinterpret_cast<Tick*>(kTickSlot);\n',
        '    const auto tick = *reinterpret_cast<Tick*>(kTickSlot);\n', 'cached-Tick const')
    no_budget = one_replace(original, 'reservePresentation && deadline - readyAt',
                            'false && reservePresentation && deadline - readyAt', 'render budget mutation')
    no_decay = one_replace(original, '    state.operationCostTicks -= (state.operationCostTicks + 31) / 32;\n',
                           '', 'peak recovery mutation')
    modes = [('product', original), ('cached-tick-mutant', cached_tick),
             ('no-budget-mutant', no_budget), ('no-decay-mutant', no_decay)]
    expected_failures = {
        'product': set(),
        'cached-tick-mutant': {
            'frameStart reloads IAT after waiting before returning or tracing',
            'frameStart reloads IAT after an input pump before returning or tracing'},
        'no-budget-mutant': {
            'future input too close to presentation sleeps directly to drawing',
            'already due input with insufficient render budget yields to drawing',
            'recent slow callback reserves more than the initial minimum'},
        'no-decay-mutant': {
            'a callback longer than a frame eventually recovers without needing another cost sample'},
    }
    reviews = {}
    flags = subprocess.CREATE_NO_WINDOW if os.name == 'nt' else 0
    for mode, header in modes:
        out = output/mode
        headers = out/'headers'
        (headers/'qqt-features-adapted').mkdir(parents=True)
        (headers/'qqt-features').mkdir()
        header = one_replace(header, 'constexpr uintptr_t kTickSlot = 0x861f04;',
            'inline uintptr_t kTickSlot = reinterpret_cast<uintptr_t>(&::ownedTickSlot);', 'owned IAT rebase')
        h = headers/'qqt-features-adapted/practice_frame_timing.h'
        h.write_text(header, encoding='utf-8')
        shutil.copy2(refresh_header, h.parent / refresh_header.name)
        (headers/'qqt-features/memory_patch_observer_win32_v2.h').write_text(
            '#pragma once\nnamespace QqtMemoryPatchObservationV2 { struct WriteGuard {\n'
            ' template<class... T> WriteGuard(T...) {} void Complete(bool) {}\n}; }\n', encoding='utf-8')
        cpp = out/'check.cpp'
        cpp.write_text(template.read_text(encoding='utf-8').replace(
            '@@HEADER@@', 'headers/qqt-features-adapted/practice_frame_timing.h'), encoding='utf-8')
        argv = [str(compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
                '-static', str(cpp), '-o', str(out/'check.exe'), '-lwinmm']
        build = subprocess.run(argv, capture_output=True, timeout=30, creationflags=flags)
        (out/'build.log').write_bytes(build.stdout + build.stderr)
        if build.returncode:
            raise RuntimeError(mode + ': compile failure; not an accepted mutation result')
        run = subprocess.run([str(out/'check.exe')], capture_output=True, timeout=5, creationflags=flags)
        (out/'run.log').write_bytes(run.stdout + run.stderr)
        lines = run.stdout.decode('utf-8', errors='strict').splitlines()
        result = json.loads(lines[-1])
        failed = {line[5:] for line in lines if line.startswith('FAIL ')}
        if not expected_failures[mode].issubset(failed) or (mode == 'product' and failed):
            raise RuntimeError(mode + ': unexpected failure set: ' + repr(failed))
        if mode == 'product':
            assert run.returncode == 0 and result['passed'] and result['failures'] == 0
        else:
            assert run.returncode == 1 and not result['passed'] and result['failures'] >= len(expected_failures[mode])
        reviews[mode] = dict(result, expected_failure_labels=sorted(expected_failures[mode]),
                             observed_failure_labels=sorted(failed), expected_result_observed=True,
                             return_code=run.returncode, binary_sha256=sha(out/'check.exe'),
                             rebased_header_sha256=sha(h))
        print(mode + ': ' + json.dumps(reviews[mode], ensure_ascii=False), flush=True)
    assert sha(source) == source_pin, 'Actual product header changed during fixture'
    assert sha(refresh_header) == refresh_pin, 'Actual display helper changed during fixture'
    report = {
        'passed': True, 'source': str(source), 'source_sha256': source_pin,
        'runner_sha256': sha(Path(__file__)), 'template_sha256': sha(template),
        'display_refresh_header_sha256': refresh_pin,
        'modes': reviews, 'QA_macro_defined': False,
        'fixture_adaptations': ['owned IAT address rebase only in copied test header',
            'deterministic fake QPC/WinAPI timers/Sleep/thread/TickCount',
            'unused install WriteGuard no-op type; install/frameEnd never called',
            'callback contract stubs; not acceptance of native MayPump/epoch/F9'],
        'real_time_test': False, 'game_started': False, 'product_source_written': False,
    }
    (output/'REVIEW.json').write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
    print('PASS ' + str(output/'REVIEW.json'))


if __name__ == '__main__':
    main()

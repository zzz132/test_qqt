"""Read-only counterfactual: actual timing headers, deterministic fake time.

Writes only a NEW --out directory. No real client, keyboard, timer or desktop.
The no-budget shadow is a diagnostic control, not a proposed product patch.
"""
from pathlib import Path
import argparse
import hashlib
import json
import os
import subprocess
from datetime import datetime, timezone


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    p = argparse.ArgumentParser(__doc__)
    p.add_argument('--header', type=Path, required=True)
    p.add_argument('--rate', type=Path, required=True)
    p.add_argument('--compiler', type=Path, required=True)
    p.add_argument('--out', type=Path, required=True)
    p.add_argument('--formal-build-review', type=Path)
    args = p.parse_args()
    source = args.header.resolve(strict=True)
    rate = args.rate.resolve(strict=True)
    compiler = args.compiler.resolve(strict=True)
    output = args.out.resolve()
    if output.is_relative_to(source.parent) or output.is_relative_to(rate.parent):
        raise ValueError('Output cannot be within a product header directory')
    output.mkdir(parents=True, exist_ok=False)
    source_pin, rate_pin = sha(source), sha(rate)
    build_identity = None
    if args.formal_build_review:
        receipt = args.formal_build_review.resolve(strict=True)
        build = json.loads(receipt.read_text('utf-8-sig'))
        assert build['passed']
        assert build['source_inputs_after']['qqt-features-adapted/practice_frame_timing.h'] == source_pin
        assert build['source_inputs_after']['qqt-features-adapted/local_operation_rate.h'] == rate_pin
        build_identity = dict(path=str(receipt), sha256=sha(receipt))
    raw = source.read_text('utf-8-sig').replace('\r\n', '\n')
    anchor = 'constexpr uintptr_t kTickSlot = 0x861f04;'
    assert raw.count(anchor) == 1
    raw = raw.replace(anchor, 'inline uintptr_t kTickSlot = reinterpret_cast<uintptr_t>(&::ownedTickSlot);')
    control_anchor = 'reservePresentation && deadline - readyAt'
    assert raw.count(control_anchor) == 1
    template = Path(__file__).with_name('probe-budget.cpp').read_text('utf-8')
    results = {}
    flags = subprocess.CREATE_NO_WINDOW if os.name == 'nt' else 0
    for mode in ['product', 'guard-disabled-control']:
        target = output / mode
        (target/'headers/qqt-features-adapted').mkdir(parents=True)
        (target/'headers/qqt-features').mkdir()
        adapted = raw if mode == 'product' else raw.replace(control_anchor, 'false && reservePresentation && deadline - readyAt', 1)
        header = target/'headers/qqt-features-adapted/practice_frame_timing.h'
        header.write_text(adapted, 'utf-8')
        (target/'headers/qqt-features-adapted/local_operation_rate.h').write_bytes(rate.read_bytes())
        (target/'headers/qqt-features/memory_patch_observer_win32_v2.h').write_text(
            '#pragma once\nnamespace QqtMemoryPatchObservationV2 { struct WriteGuard {\n'
            'template<class... T> WriteGuard(T...) {} void Complete(bool) {} }; }\n', 'utf-8')
        cpp = target/'probe.cpp'
        cpp.write_text(template, 'utf-8')
        exe = target/'probe.exe'
        command = [str(compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
                   '-static', str(cpp), '-o', str(exe), '-lwinmm']
        build = subprocess.run(command, capture_output=True, timeout=30, creationflags=flags)
        (target/'build.log').write_bytes(build.stdout+build.stderr)
        if build.returncode:
            raise RuntimeError((target/'build.log').read_text('utf-8', errors='replace'))
        run = subprocess.run([str(exe)], capture_output=True, timeout=10, creationflags=flags)
        (target/'run.log').write_bytes(run.stdout+run.stderr)
        if run.returncode:
            raise RuntimeError((target/'run.log').read_text('utf-8', errors='replace'))
        result = json.loads(run.stdout.decode('utf-8'))
        results[mode] = dict(result, compiled_binary_sha256=sha(exe), adapted_header_sha256=sha(header))
    assert results['product']['one_boundary']['callbacks'] == 0
    assert results['guard-disabled-control']['one_boundary']['callbacks'] == 1
    for result in results.values():
        clean = [row for row in result['simulation'] if row['render_cap'] == 256 and row['synthetic_world_us'] == 20
                 and row['synthetic_draw_us'] == 0 and row['initial_scene_phase_ms'] == 0]
        assert len(clean) == 1 and clean[0]['synthetic_player_hz'] == 1024 and clean[0]['synthetic_world_hz'] == 64
        assert len(result['simulation']) == 36
        for row in result['simulation']:
            worlds = row['worlds_in_extra_callback']+row['worlds_in_parent_callback']
            assert abs(worlds/row['seconds']-row['synthetic_world_hz']) < 0.001
    assert sha(source) == source_pin and sha(rate) == rate_pin
    report = dict(created_utc=datetime.now(timezone.utc).isoformat(),
        source=str(source), source_sha256=source_pin, rate=str(rate), rate_sha256=rate_pin,
        formal_build_identity=build_identity,
        fixture_sha256=sha(Path(__file__).with_name('probe-budget.cpp')), runner_sha256=sha(Path(__file__)),
        modes=results, real_time_test=False, native_gameplay_test=False,
        native_layer_called=False, product_source_written=False, formal_installation_written=False,
        limitations=['Deterministic QPC/timer/keyboard eligibility/callback stubs; no OS timing performance measurement.',
            'Full actual timing header with owned IAT rebase and unused install observer stub.',
            'Native outer order modeled as parent update, frameStart wait, then synthetic drawing.',
            'The guard-disabled mode is a control, not a releasable fix; native world prediction is not validated.'])
    (output/'REVIEW.json').write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', 'utf-8')
    print(json.dumps(dict(report=str(output/'REVIEW.json'), source_sha256=source_pin,
        one_boundary={k:v['one_boundary'] for k,v in results.items()},
        selected_simulation={k:[row for row in v['simulation'] if row['render_cap'] == 256
            and row['synthetic_world_us'] in (20,1200)] for k,v in results.items()}), ensure_ascii=False))


if __name__ == '__main__':
    main()

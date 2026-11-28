"""Owned x86 production-header fixtures and real-QPC baseline/candidate A/B.

No client, game DLL, keyboard injection, visible window, install, or server.
The deterministic clock test must expose the baseline's stale-arm defect.
QPC measurements are observations, not game-rate or visual acceptance claims.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import shutil
import statistics
import subprocess
import time


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def require(ok, message):
    if not ok:
        raise ValueError(message)


def write(path, value):
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--base-native', type=Path, required=True, help='Frozen formal native root')
    parser.add_argument('--native-root', type=Path)
    parser.add_argument('--work', type=Path, required=True)
    parser.add_argument('--qpc-ms', type=int, default=600)
    parser.add_argument('--rounds', type=int, default=2)
    args = parser.parse_args()
    source_root = Path(__file__).resolve().parents[1]
    candidate = (args.native_root or source_root / 'native/qqt-features-adapted').resolve(strict=True)
    baseline = (args.base_native / 'qqt-features-adapted').resolve(strict=True)
    require(args.qpc_ms >= 300 and 1 <= args.rounds <= 4, 'Use a bounded real-QPC measurement')
    require(not args.work.exists(), 'Never overwrite timing evidence')
    args.work.mkdir(parents=True)
    compiler = args.compiler.resolve(strict=True)
    fixtures = source_root / 'scripts/fixtures'
    inputs = [candidate / 'practice_frame_timing.h', candidate / 'local_operation_rate.h',
              baseline / 'practice_frame_timing.h', baseline / 'local_operation_rate.h',
              fixtures / 'input-timing-stability.cpp', fixtures / 'input-timing-qpc.cpp',
              Path(__file__).resolve()]
    protected = {str(path): sha(path) for path in inputs}
    report = dict(passed=False, started_utc=datetime.now(timezone.utc).isoformat(),
                  compiler=str(compiler), source_inputs=protected, commands=[], checks={}, qpc=[],
                  client_started=False, game_dll_loaded=False, global_input_sent=False,
                  native_lab_accessed=False, formal_installation_read=False,
                  formal_installation_written=False, busy_spin_added=False)
    def owned_native(label, native):
        # One static address seam in private evidence only, to keep the
        # Client IAT fixture clear of standalone ASLR/heaps. All executable
        # production function bodies remain byte-identical on both sides.
        shadow = args.work / ('owned-' + label)
        adapted = shadow / 'qqt-features-adapted'
        other = shadow / 'qqt-features'
        adapted.mkdir(parents=True); other.mkdir()
        header = native / 'practice_frame_timing.h'
        data = header.read_bytes()
        require(data.count(b'0x861f04') == 1, 'Import-slot fixture seam must remain unique')
        rebased = data.replace(b'0x861f04', b'0x18601f04', 1)
        (adapted / header.name).write_bytes(rebased)
        require(rebased.replace(b'0x18601f04', b'0x861f04', 1) == data, 'Fixture changed production code')
        shutil.copy2(native / 'local_operation_rate.h', adapted / 'local_operation_rate.h')
        for name in ('memory_patch_observer_win32_v2.h', 'memory_patch_observer_v2.h'):
            shutil.copy2(native.parent / 'qqt-features' / name, other / name)
        report.setdefault('owned_import_slot_seams', {})[label] = dict(
            original_sha256=sha(header), fixture_header_sha256=sha(adapted / header.name),
            from_address='0x861f04', to_address='0x18601f04',
            function_bodies_byte_identical=True, production_file_written=False)
        return adapted
    def save():
        write(args.work / 'RESULT.json', report)
    def run(label, command, timeout=60):
        started = time.monotonic()
        result = subprocess.run([str(value) for value in command], capture_output=True,
                                timeout=timeout, creationflags=subprocess.CREATE_NO_WINDOW)
        log = args.work / (label + '.log')
        log.write_bytes(result.stdout + result.stderr)
        report['commands'].append(dict(label=label, argv=[str(value) for value in command],
                                       exit=result.returncode, seconds=round(time.monotonic()-started, 6),
                                       log_sha256=sha(log)))
        save()
        return result
    def build(label, source, native):
        exe = args.work / (label + '.exe')
        result = run(label + '-build', [compiler, '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
                    '-static', '-DUNICODE', '-D_UNICODE', '-I', native, source, '-o', exe,
                    '-luser32', '-lwinmm'])
        require(result.returncode == 0, 'x86 build failed: ' + label)
        return exe
    def run_owned(label, command):
        # The historical headers name one fixed Client import-slot page.
        # A standalone fixture may collide with an ASLR/heap reservation.
        # Retry only this explicit infrastructure refusal, never failed
        # assertions or timing observations; preserve every attempt's log.
        result = run(label, command)
        for attempt in range(1, 4):
            text = result.stdout.decode('utf-8', 'replace') + result.stderr.decode('utf-8', 'replace')
            collision = 'OWNED_FIXTURE_ALLOCATION_FAILED' in text or (
                'FAIL allocate the import-slot fixture in this test only' in text)
            if not collision:
                return result
            result = run(label + '-owned-allocation-retry-' + str(attempt), command)
        return result
    try:
        binaries = {}
        owned = {}
        for label, original_native in (('baseline', baseline), ('candidate', candidate)):
            native = owned_native(label, original_native)
            owned[label] = native
            exe = build(label + '-deterministic', fixtures / 'input-timing-stability.cpp', native)
            result = run_owned(label + '-deterministic', [exe])
            output = result.stdout.decode('utf-8', 'replace')
            report['checks'][label + '_deterministic'] = dict(exit=result.returncode, output=output)
            if label == 'candidate':
                require(result.returncode == 0, 'Current production timing fixture failed')
            else:
                require(result.returncode != 0 and
                        'FAIL eligibility time is deducted before relative timer arm' in output and
                        'FAIL native Sleep reuses its first eligibility query' in output,
                        'Baseline did not expose the diagnosed defects')
            binaries[label] = build(label + '-qpc', fixtures / 'input-timing-qpc.cpp', native)

        # Copy old fixture sources away from their quoted-header directory so
        # -I selects the real current production header, never a local shadow.
        old_tests = args.work / 'existing-fixture-sources'
        old_tests.mkdir()
        for name in ('local_operation_rate_test.cpp', 'local_operation_wait_test.cpp', 'practice_frame_timing_test.cpp'):
            original = source_root / 'native/qqt-features-adapted' / name
            copied = old_tests / name
            source_data = original.read_bytes()
            # Match the same address-only header seam in the historical
            # standalone wait fixture. No behavioral assertion is changed.
            compiled_data = source_data.replace(b'0x860000', b'0x18600000')
            copied.write_bytes(compiled_data)
            exe = build('current-' + name[:-4], copied, owned['candidate'])
            result = run_owned('current-' + name[:-4], [exe])
            require(result.returncode == 0, 'Existing timing/rate protection regressed: ' + name)
            report['checks'][name] = dict(passed=True, source_sha256=sha(original),
                                         compiled_source_sha256=sha(copied),
                                         only_fixture_allocation_address_rebased=compiled_data != source_data)

        scenarios = [('sleep', 1, 1), ('sleep', 4, 1), ('frame', 64, 1), ('frame', 128, 1),
                     ('frame', 256, 1), ('stall', 128, 1), ('sleep', 1, 32)]
        for round_index in range(args.rounds):
            order = ('baseline', 'candidate') if round_index % 2 == 0 else ('candidate', 'baseline')
            for mode, setting, gate in scenarios:
                for label in order:
                    result = run_owned('%s-%u-%u-r%u-%s' % (mode, setting, gate, round_index, label),
                                 [binaries[label], mode, setting, gate, args.qpc_ms])
                    require(result.returncode == 0, 'Real QPC timer fixture failed')
                    observation = json.loads(result.stdout.decode('utf-8'))
                    observation.update(variant=label, round=round_index)
                    require(observation['operations'] > 0 and observation['seconds'] >= args.qpc_ms / 1000,
                            'Real observation interval shortened or empty')
                    report['qpc'].append(observation)
                    save()
        comparisons = []
        for mode, setting, gate in scenarios:
            rows = [row for row in report['qpc'] if (row['mode'], row['setting'], row['gate_repetitions']) == (mode, setting, gate)]
            groups = {label: [row for row in rows if row['variant'] == label] for label in binaries}
            compared = dict(mode=mode, setting=setting, gate_repetitions=gate,
                            gate_kind='real read-only WinAPI queries; 32 is stress amplification, not measured game cost')
            for label, items in groups.items():
                compared[label] = {key: statistics.median(item[key] for item in items) for key in
                                   ('hz', 'thread_cpu_ms', 'qualification_calls', 'outer_calls', 'operations',
                                    'interval_p50_us', 'interval_p95_us', 'interval_p99_us', 'interval_max_us',
                                    'interval_under100us', 'interval_over2ms')}
                compared[label]['qualification_calls_per_operation'] = statistics.median(
                    item['qualification_calls'] / item['operations'] for item in items)
                compared[label]['qualification_calls_per_outer'] = statistics.median(
                    item['qualification_calls'] / item['outer_calls'] for item in items)
            compared['hz_delta'] = compared['candidate']['hz'] - compared['baseline']['hz']
            comparisons.append(compared)
        require(protected == {str(path): sha(path) for path in inputs}, 'Owned source changed during measurement')
        report.update(passed=True, comparisons=comparisons,
                      limitations=['Standalone production-header fixtures, not actual native game/input/visual acceptance.',
                                   'Only the fixed IAT-slot address was rebased identically in private audit header copies, away from standalone heaps; production code was unchanged.',
                                   'Measured thread CPU accounting can be coarse. Host scheduling and unrelated work affect QPC tails.',
                                   'No gate caching across waits and no historical input catch-up were introduced.',
                                   'The amplified 32-query case is a stress probe; it is not the measured cost of gameUI focus.'])
        save()
        print(json.dumps(dict(passed=True, receipt=str(args.work / 'RESULT.json'), comparisons=comparisons), ensure_ascii=False), flush=True)
    except BaseException as error:
        report['error'] = str(error)
        save()
        raise


if __name__ == '__main__':
    main()

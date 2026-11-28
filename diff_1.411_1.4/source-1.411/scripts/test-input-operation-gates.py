"""Extract actual production Next/Pump/gates and wait loop into an x86 fixture.

Only Win32 time/focus results and the native LayerTick boundary are mocked.
The six selected production function texts are retained byte for byte.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import re
import subprocess


def sha(data):
    return hashlib.sha256(data).hexdigest()


def extract(source, signature):
    match = list(re.finditer(signature, source))
    if len(match) != 1:
        raise ValueError('Ambiguous production function: ' + signature)
    start = match[0].start()
    opened = source.index('{', match[0].end())
    # Mask comments and literals while preserving all character positions.
    pattern = r'//[^\r\n]*|/\*[\s\S]*?\*/|"(?:\\.|[^"\\])*"|\'(?:\\.|[^\'\\])*\''
    masked = re.sub(pattern, lambda m: ' ' * len(m[0]), source)
    depth = 1
    for pos in range(opened + 1, len(masked)):
        if masked[pos] == '{': depth += 1
        if masked[pos] == '}': depth -= 1
        if depth == 0: return source[start:pos + 1]
    raise ValueError('Unclosed production function')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--work', type=Path, required=True)
    parser.add_argument('--native', type=Path, help='Use a frozen formal native source tree')
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    native = args.native or root / 'native/qqt-features-adapted'
    features_path = native / 'features.cpp'
    timing_path = native / 'practice_frame_timing.h'
    template_path = root / 'scripts/fixtures/input-operation-gates.cpp'
    if args.work.exists(): raise ValueError('Never overwrite evidence')
    args.work.mkdir(parents=True)
    source = features_path.read_text('utf-8-sig')
    timing = timing_path.read_text('utf-8-sig')
    signatures = {
        'Scope': r'static bool localOperationScope\(void\* game\)',
        'LiveClock': r'static bool localOperationLiveClock\(\)\s*(?=\{)',
        'MayPump': r'static bool localOperationMayPump\(\)',
        'Next': r'static int64_t localOperationNext\(int64_t now\)',
        'Pump': r'static void localOperationPump\(\)',
        'PlayerTickWithNative': r'static void localOperationPlayerTickWithNative\(void\* actor, int elapsed, uintptr_t original\)',
        'PlayerTick': r'static void __fastcall localOperationPlayerTick\(void\* actor, void\*, int elapsed\)',
    }
    functions = {name: extract(source, pattern) for name, pattern in signatures.items()}
    wait_signature = r'inline void waitOperationsUntil\(int64_t& now, int64_t deadline, int64_t firstOperationAt = -1,\s*bool reservePresentation = false\)'
    wait_function = extract(timing, wait_signature)
    budget_function = extract(timing, r'inline int64_t operationBudgetTicks\((?:bool light = false)?\)')
    helpers = ''
    if 'inline int64_t operationWaitTailTicks()' in timing:
        helpers = extract(timing, r'inline int64_t operationWaitTailTicks\(\)') + '\n' + extract(
            timing, r'inline bool finishOperationWaitTail\(int64_t target, int64_t& now, int64_t& spent, int64_t quota\)')
    frozen = {name: sha(value.encode('utf-8')) for name, value in functions.items()}
    frozen['waitOperationsUntil'] = sha(wait_function.encode('utf-8'))
    payload = '\n\n'.join(functions.values()) + '\n\nnamespace qqt_practice_frame_timing {\n' + budget_function + '\n' + helpers + '\n' + wait_function + '\n}\n'
    template = template_path.read_text('utf-8-sig')
    if template.count('// <ACTUAL-FUNCTIONS>') != 1: raise ValueError('Missing owned template seam')
    cases = {'actual': payload, 'mutant-no-actual-pump-gate': payload.replace(
        functions['Pump'], functions['Pump'].replace('    if (!localOperationMayPump()) return;\n', '', 1), 1)}
    coalesced = functions['Pump'].index('    if (localOperationMode == 2 &&')
    coalesced_end = functions['Pump'].index(' return;', coalesced) + len(' return;')
    cases['mutant-no-coalescing-recheck'] = payload.replace(functions['Pump'],
        functions['Pump'][:coalesced] + functions['Pump'][coalesced_end:], 1)
    cases['mutant-count-zero-fps'] = payload.replace(functions['PlayerTickWithNative'],
        functions['PlayerTickWithNative'].replace('if (elapsed > 0) ++localOperationHUDCompleted;', '++localOperationHUDCompleted;').replace(
            'if (ownActor && elapsed > 0)', 'if (ownActor)'), 1)
    if cases['actual'] == cases['mutant-no-actual-pump-gate']: raise ValueError('Guard mutation did not bind actual code')
    report = dict(passed=False, started_utc=datetime.now(timezone.utc).isoformat(),
                  source_features_sha256=sha(features_path.read_bytes()), source_timing_sha256=sha(timing_path.read_bytes()),
                  extracted_function_sha256=frozen, cases={}, client_started=False,
                  native_lab_accessed=False, game_dll_loaded=False, global_input_sent=False,
                  production_file_written=False,
                  limitations=['Extracted production gate/wait code with owned time/focus/fields and counted native LayerTick boundary.',
                               'No claim that the stub native layer simulates actual gameplay; full DLL/native QA is Root responsibility.'])
    for name, body in cases.items():
        fixture = args.work / (name + '.cpp')
        fixture.write_text(template.replace('// <ACTUAL-FUNCTIONS>', body), encoding='utf-8')
        exe = args.work / (name + '.exe')
        command = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
                   '-DUNICODE', '-D_UNICODE', '-I', str(native), str(fixture), '-o', str(exe), '-luser32']
        built = subprocess.run(command, capture_output=True, timeout=60, creationflags=subprocess.CREATE_NO_WINDOW)
        (args.work / (name + '-build.log')).write_bytes(built.stdout + built.stderr)
        if built.returncode: raise ValueError('Extracted x86 build failed: ' + name)
        result = subprocess.run([str(exe)], capture_output=True, timeout=5, creationflags=subprocess.CREATE_NO_WINDOW)
        output = result.stdout.decode('utf-8', 'replace')
        (args.work / (name + '.log')).write_bytes(result.stdout + result.stderr)
        report['cases'][name] = dict(exit=result.returncode, output=output, fixture_sha256=sha(fixture.read_bytes()))
        if name == 'actual' and result.returncode: raise ValueError('Actual production gating failed')
        expected = {
            'mutant-no-actual-pump-gate': 'FAIL eligibility revoked between Next and Pump',
            'mutant-no-coalescing-recheck': 'FAIL Pump rechecks whether a native frame already consumed this millisecond',
            'mutant-count-zero-fps': 'FAIL zero-ms native player callback is preserved but never inflates FPS',
        }
        if name != 'actual' and (result.returncode == 0 or expected[name] not in output):
            raise ValueError('Missing actual-pump protection was not detected')
    after = features_path.read_text('utf-8-sig')
    if any(extract(after, pattern) != functions[name] for name, pattern in signatures.items()):
        raise ValueError('Production selected functions changed during checks')
    if extract(timing_path.read_text('utf-8-sig'), wait_signature) != wait_function:
        raise ValueError('Production wait function changed during checks')
    report['passed'] = True
    (args.work / 'RESULT.json').write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print(json.dumps(dict(passed=True, receipt=str(args.work / 'RESULT.json'), cases={
        name: data['exit'] for name, data in report['cases'].items()}), ensure_ascii=False), flush=True)


if __name__ == '__main__':
    main()

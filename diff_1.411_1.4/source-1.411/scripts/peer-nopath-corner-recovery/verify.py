#!/usr/bin/env python3
"""Reusable offline verifier for peer-nopath-corner-recovery-20261114 (V2).

It never launches a client or server, never installs or replaces a pyd, and
never edits the candidate trees. It only writes below -WorkRoot, which must be
a fresh directory below the task audit.

Checks:
  * new product-path regression: V2 0 failures; AF and V1 must fail (legal L)
  * V1's 642-check suite against V2: only the two superseded axis-only negatives
  * existing witness gate 947/0 and wall oracle 19968/0 against V2
  * 0ms boundary A/B: reverting only the new 0ms block must fail the new tests
  * wrong-second-leg-target A/B: reverting the proof endpoint must fail the new
    legal/around-corner cases
  * both saved patches apply to frozen AF/V1 copies and match V2 modulo EOL
  * complete pyd build with the recorded Root formal flags
  * 390-input manifest and patch/test/pyd hashes are recorded in the receipt
"""
import argparse, hashlib, json, os, re, shutil, subprocess, sys, time

HERE = os.path.dirname(os.path.abspath(__file__))
TASK = os.path.abspath(os.path.join(HERE, '..', '..', '..'))
COMPILER = r'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\i686-w64-mingw32-clang++.exe'
TEST_FLAGS = ['-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static']
TEST_LINKS = ['-Wl,--image-base,0x1000000', '-luser32', '-ladvapi32', '-lbcrypt', '-lws2_32',
              '-liphlpapi', '-lgdiplus', '-lole32', '-lgdi32']
PYD_FLAGS = ['-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static', '-DUNICODE', '-D_UNICODE',
             '-DQQT_RELEASE_BUILD=3', '-DQQT_NEWBIE_HEAD_COLOR=1', '-shared',
             'features.cpp', 'practice_mp4_recorder.cpp']
PYD_LINKS = ['-luser32', '-ladvapi32', '-lbcrypt', '-lws2_32', '-liphlpapi', '-lgdiplus', '-lole32',
             '-lgdi32', '-lwinmm', '-lmfplat', '-lmfreadwrite', '-lmfuuid', '-loleaut32', '-luuid',
             '-lshell32']

def sha(path):
    h = hashlib.sha256()
    with open(path, 'rb') as f:
        for block in iter(lambda: f.read(1 << 20), b''):
            h.update(block)
    return h.hexdigest()

def run(exe, args, log_path, cwd=None):
    started = time.time()
    proc = subprocess.run([exe] + args, cwd=cwd, stdout=subprocess.PIPE,
                          stderr=subprocess.STDOUT, text=True, errors='replace',
                          timeout=180, creationflags=(subprocess.CREATE_NO_WINDOW
                          | subprocess.BELOW_NORMAL_PRIORITY_CLASS) if os.name == 'nt' else 0)
    output = proc.stdout or ''
    with open(log_path, 'w', encoding='utf-8', errors='replace') as f:
        f.write(output)
    match = re.search(r'checks=(\d+) failures=(\d+)', output)
    return {'command': [exe] + args, 'exit': proc.returncode, 'log': log_path,
            'seconds': round(time.time() - started, 3),
            'checks': int(match.group(1)) if match else None,
            'failures': int(match.group(2)) if match else None,
            'output': output}

def compile_and_run(name, include_tree, source, work, links=TEST_LINKS):
    exe = os.path.join(work, name + '.exe')
    build = run(COMPILER, TEST_FLAGS + ['-I', include_tree, source, '-o', exe] + links,
                os.path.join(work, name + '-build.log'))
    if build['exit'] != 0:
        return {'build': build, 'run': None}
    return {'build': build, 'run': run(exe, [], os.path.join(work, name + '-run.log'))}

def failures_of(result):
    if not result or not result.get('run'):
        return None
    return result['run']['failures']

def failed_lines(output):
    return [line for line in output.splitlines() if line.startswith('FAIL ')]

def copy_tree(src, dst):
    if os.path.exists(dst):
        raise RuntimeError('copy destination must be fresh; nothing is deleted: ' + dst)
    shutil.copytree(src, dst)

def main():
    global COMPILER
    parser = argparse.ArgumentParser()
    parser.add_argument('-WorkRoot', required=True)
    parser.add_argument('--skip-pyd', action='store_true')
    parser.add_argument('--compiler', default=COMPILER)
    args = parser.parse_args()
    COMPILER = args.compiler

    work = os.path.abspath(args.WorkRoot)
    audit = os.path.join(TASK, 'audit')
    if not work.startswith(audit + os.sep):
        raise SystemExit('WorkRoot must be below ' + audit)
    if os.path.isdir(work) and os.listdir(work):
        raise SystemExit('WorkRoot must be fresh; nothing is deleted: ' + work)
    os.makedirs(work, exist_ok=True)

    manifest_path = os.path.join(HERE, 'inputs-sha256.json')
    manifest = json.load(open(manifest_path, encoding='utf-8'))
    test = os.path.join(HERE, 'peer_nopath_corner_recovery_test.cpp')
    suites = {
        'af': os.path.join(TASK, 'candidate', 'formal-baseline', 'qqt-features-adapted'),
        'v1': os.path.join(TASK, 'candidate', 'formal-source', 'qqt-features-adapted'),
        'v2': os.path.join(TASK, 'candidate', 'formal-source-v2', 'qqt-features-adapted'),
    }
    receipt = {'started_utc': time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime()),
               'scope': 'offline independent V2 verifier; no client/server/install',
               'work_root': work, 'checks': {}, 'source_hashes': {}, 'patches': {}}
    for name, root in suites.items():
        receipt['source_hashes'][name] = sha(os.path.join(root, 'turn_autonomy.h'))
    # Root verifies all frozen inputs, including the absence of extra files.
    # V2 may replace only the reviewed autonomy header from the V1 tree.
    v1_parent = os.path.dirname(suites['v1'])
    v2_parent = os.path.dirname(suites['v2'])
    def file_map(tree):
        return {os.path.relpath(os.path.join(dp, fn), tree).replace(os.sep, '/'): sha(os.path.join(dp, fn))
                for dp, _, files in os.walk(tree) for fn in files}
    v1_files, v2_files = file_map(v1_parent), file_map(v2_parent)
    changed_inputs = sorted(k for k in v1_files if v1_files[k] != v2_files.get(k))
    if set(v1_files) != set(v2_files) or changed_inputs != ['qqt-features-adapted/turn_autonomy.h']:
        raise SystemExit('V2 changed unreviewed frozen inputs: ' + repr(changed_inputs))
    receipt['v2_input_hashes'] = v2_files
    for patch in ('v1-to-v2.patch', 'af-to-v2.patch'):
        receipt['patches'][patch] = sha(os.path.join(HERE, patch))

    # 0. 390-input manifest integrity.
    entries, digest = [], hashlib.sha256()
    formal = os.path.join(TASK, 'candidate', 'formal-source')
    for dp, dn, fn in os.walk(formal):
        for name in fn:
            rel = os.path.relpath(os.path.join(dp, name), TASK).replace(os.sep, '/')
            entries.append([rel, sha(os.path.join(dp, name))])
    entries.sort()
    for rel, value in entries:
        digest.update((rel + ' ' + value + '\n').encode())
    receipt['formal_inputs'] = {'count': len(entries), 'manifest_sha256': digest.hexdigest()}
    if len(entries) != manifest['formal_inputs_count'] or digest.hexdigest() != manifest['formal_inputs_manifest_sha256']:
        raise SystemExit('390-input manifest mismatch')

    # 1. New regression on AF / V1 / V2.
    suite = {}
    for name, root in suites.items():
        suite[name] = compile_and_run('new-' + name, root, test, work)
    receipt['checks']['new_regression'] = suite
    if failures_of(suite['v2']) != 0 or suite['v2']['run']['exit'] != 0:
        raise SystemExit('V2 new regression did not reach 0 failures')
    for name in ('af', 'v1'):
        if not failures_of(suite[name]) or suite[name]['run']['exit'] != 1:
            raise SystemExit(name + ' did not fail the legal-L regression as expected')
        legal = [line for line in failed_lines(suite[name]['run']['output']) if 'legal_l' in line or 'around_blocked' in line]
        if not legal:
            raise SystemExit(name + ' failed without a legal-L case')

    # 2. V1 642-check suite against V2. Two old axis-only negatives are
    #    superseded by design; anything else must remain green.
    v1suite = os.path.join(TASK, 'audit', 'root-verify-v2', 'tests', 'peer_nopath_recovery_test.cpp')
    result = compile_and_run('v1-suite-on-v2', suites['v2'], v1suite, work)
    receipt['checks']['v1_suite_on_v2'] = result
    lines = failed_lines(result['run']['output']) if result.get('run') else []
    allowed = ('nopath_diagonal_native_leg_rejected', 'nopath_turn_to_diagonal_stops')
    if result['build']['exit'] != 0 or failures_of(result) != 9 or any(allowed[0] not in line and allowed[1] not in line for line in lines):
        raise SystemExit('V1 suite on V2 changed more than the two superseded cases')

    # 3. Existing gate and wall oracle.
    gate = os.path.join(TASK, 'audit', 'root-verify-v2', 'tests', 'peer_receive_gate_test.cpp')
    wall = os.path.join(TASK, 'audit', 'root-verify-v2', 'tests', 'wall', 'peer_strict_autonomy_wall_test.cpp')
    gate_result = compile_and_run('gate-on-v2', suites['v2'], gate, work)
    wall_result = compile_and_run('wall-on-v2', suites['v2'], wall, work)
    receipt['checks']['gate_on_v2'] = gate_result
    receipt['checks']['wall_on_v2'] = wall_result
    if (gate_result['build']['exit'] or failures_of(gate_result) != 0
            or gate_result['run']['exit'] != 0 or gate_result['run']['checks'] != 947):
        raise SystemExit('947 witness gate did not pass on V2')
    if (wall_result['build']['exit'] or failures_of(wall_result) != 0
            or wall_result['run']['exit'] != 0 or wall_result['run']['checks'] != 19968):
        raise SystemExit('19968 wall oracle did not pass on V2')

    # 4. 0ms boundary A/B. Revert only the new zero-clock block in a copy.
    nofix = os.path.join(work, 'v2-nofix0')
    copy_tree(os.path.join(TASK, 'candidate', 'formal-source-v2'), nofix)
    header = os.path.join(nofix, 'qqt-features-adapted', 'turn_autonomy.h')
    text = open(header, encoding='utf-8', newline='').read()
    pattern = re.compile(r'    if\(!elapsed\) \{\n.*?        if\(invalid\) autonomyDropNativeEdge\(a\);\n        return;\n    \}', re.S)
    if not pattern.search(text):
        raise SystemExit('0ms block not found for the A/B')
    open(header, 'w', encoding='utf-8', newline='').write(pattern.sub('    if(!elapsed) return;', text, count=1))
    ab0 = compile_and_run('new-v2-nofix0', os.path.join(nofix, 'qqt-features-adapted'), test, work)
    receipt['checks']['zero_clock_ab'] = ab0
    zero_failures = [line for line in failed_lines(ab0['run']['output']) if 'zero_clock_' in line] if ab0.get('run') else []
    if not zero_failures:
        raise SystemExit('0ms A/B did not fail any zero-clock case')

    # 5. Wrong second-leg target A/B.
    wrong = os.path.join(work, 'v2-wrongtarget')
    copy_tree(os.path.join(TASK, 'candidate', 'formal-source-v2'), wrong)
    header = os.path.join(wrong, 'qqt-features-adapted', 'turn_autonomy.h')
    text = open(header, encoding='utf-8', newline='').read()
    good = 'autonomyFrameSegment(a,waypointX,waypointY,targetX,targetY,budget)'
    bad = ('autonomyFrameSegment(a,waypointX,waypointY,\n'
           '                       horizontalFirst?a.x:targetX,horizontalFirst?targetY:a.y,budget)')
    if good not in text:
        raise SystemExit('second-leg proof not found for the A/B')
    open(header, 'w', encoding='utf-8', newline='').write(text.replace(good, bad, 1))
    ab1 = compile_and_run('new-v2-wrongtarget', os.path.join(wrong, 'qqt-features-adapted'), test, work)
    receipt['checks']['wrong_target_ab'] = ab1
    wrong_failures = [line for line in failed_lines(ab1['run']['output']) if 'around_blocked' in line or 'frame_chord' in line] if ab1.get('run') else []
    if not wrong_failures:
        raise SystemExit('wrong-target A/B did not fail the legal/around-corner cases')

    # 6. Patches apply to frozen copies and match V2 modulo line endings.
    git = shutil.which('git')
    apply_receipt = {}
    for label, patch in (('v1', 'v1-to-v2.patch'), ('af', 'af-to-v2.patch')):
        tree = os.path.join(work, 'apply-' + label)
        copy_tree(os.path.join(TASK, 'candidate', 'formal-source-v2' if label == 'af' else 'formal-source', 'qqt-features-adapted'),
                  os.path.join(tree, 'qqt-features-adapted'))
        # Replace the copied header with the frozen source for this label.
        frozen = os.path.join(TASK, 'candidate', 'formal-baseline' if label == 'af' else 'formal-source',
                              'qqt-features-adapted', 'turn_autonomy.h')
        shutil.copy2(frozen, os.path.join(tree, 'qqt-features-adapted', 'turn_autonomy.h'))
        applied = None
        if git:
            proc = subprocess.run([git, '-c', 'core.autocrlf=false', '-C', tree, 'apply', '-p1',
                                   os.path.join(HERE, patch)], stdout=subprocess.PIPE,
                                  stderr=subprocess.STDOUT, text=True)
            applied = {'exit': proc.returncode, 'output': proc.stdout}
        with open(os.path.join(tree, 'qqt-features-adapted', 'turn_autonomy.h'), 'rb') as f:
            after = f.read().replace(b'\r\n', b'\n')
        with open(os.path.join(TASK, 'candidate', 'formal-source-v2', 'qqt-features-adapted', 'turn_autonomy.h'), 'rb') as f:
            target = f.read().replace(b'\r\n', b'\n')
        apply_receipt[label] = {'git': applied, 'matches_v2_modulo_eol': after == target}
        if git and applied['exit'] != 0:
            raise SystemExit(patch + ' failed to apply')
        if not apply_receipt[label]['matches_v2_modulo_eol']:
            raise SystemExit(patch + ' result does not match V2')
    receipt['checks']['patch_apply'] = apply_receipt

    # 7. Complete pyd with the Root formal flags (not paired/installed here).
    if not args.skip_pyd:
        pyd_dir = os.path.join(work, 'pyd')
        os.makedirs(pyd_dir, exist_ok=True)
        pyd = os.path.join(pyd_dir, 'qqtfeatures.pyd')
        build = run(COMPILER, PYD_FLAGS + ['-o', pyd] + PYD_LINKS,
                    os.path.join(pyd_dir, 'build.log'), cwd=suites['v2'])
        receipt['checks']['pyd_build'] = build
        if build['exit'] != 0:
            raise SystemExit('complete pyd build failed')
        receipt['pyd'] = {'path': pyd, 'sha256': sha(pyd), 'size': os.path.getsize(pyd)}
    else:
        receipt['pyd'] = {'skipped': True}

    receipt['finished_utc'] = time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())
    receipt['result'] = 'PASS'
    out = os.path.join(work, 'verify-receipt.json')
    json.dump(receipt, open(out, 'w', encoding='utf-8'), indent=1)
    print('VERIFY PASSED')
    print('receipt', out)
    for key in ('new_regression', 'v1_suite_on_v2', 'gate_on_v2', 'wall_on_v2',
                'zero_clock_ab', 'wrong_target_ab'):
        item = receipt['checks'][key]
        if key == 'new_regression':
            print(key, {k: (v['run'] or {}).get('failures') for k, v in item.items()})
        else:
            print(key, (item.get('run') or {}).get('failures'))
    print('pyd', receipt['pyd'])
    return 0

if __name__ == '__main__':
    sys.exit(main())

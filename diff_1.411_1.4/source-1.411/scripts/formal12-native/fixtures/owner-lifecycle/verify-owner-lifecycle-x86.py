"""Root-only owned Win32 A12 fixture. The author never executes this runner.

Reads a separately assembled, exact client composition and writes only a fresh
review output. No compiler search/download, game, live service, account DB,
installation, .e, other-process scan or fixed MCP runner.
"""
from pathlib import Path, PurePosixPath
import argparse
import datetime
import hashlib
import json
import os
import re
import subprocess
import sys
import time

EXPECTED_COMPILER_SHA256 = 'a8b7a614eeadd9105f814be3701a7f312cda4cea51751b75b408c16100c94e85'
EXPECTED_INPUT_MANIFEST_SHA256 = '4a6818ab72475dd10cd3ebc572fd87203e30c5b15d7bbd019f87eb85f57bcb87'
MODES = ('early-material', 'ready-drain', 'recovery-budget', 'post-failure',
         'queued-stop-window', 'recovery-exception', 'epoch-exhaustion',
         'process-material-before-exit', 'new-process-after-exit', 'qsa1-body')
PROCESS_PAIR = ('process-material-before-exit', 'new-process-after-exit')
parser = argparse.ArgumentParser()
parser.add_argument('--compiler', type=Path, required=True)
parser.add_argument('--source-root', type=Path, required=True,
                    help='read-only Root assembled B+S01+A03+A08+A07+A10+A12 client composition')
parser.add_argument('--output', type=Path, required=True, help='fresh own review output, never B/install')
parser.add_argument('--only', choices=('all',) + MODES, default='all')
args = parser.parse_args()
if os.name != 'nt':
    raise SystemExit('NOT_RUN: exact Windows x86/Win32 runtime is required')
sha = lambda path: hashlib.sha256(path.read_bytes()).hexdigest()
tests = Path(__file__).resolve().parent
manifest_path = tests / 'required-inputs.json'
if sha(manifest_path) != EXPECTED_INPUT_MANIFEST_SHA256:
    raise SystemExit('A12 exact required-inputs raw SHA mismatch')
if sha(args.compiler) != EXPECTED_COMPILER_SHA256:
    raise SystemExit('Existing Root x86 compiler raw SHA mismatch')
manifest = json.loads(manifest_path.read_text(encoding='utf-8'))
if manifest.get('schema') != 'qqt.s03.a12.native-fixture-inputs/1':
    raise SystemExit('Unexpected manifest schema')
source_root = args.source_root.resolve()
inputs = {manifest_path: EXPECTED_INPUT_MANIFEST_SHA256, args.compiler.resolve(): EXPECTED_COMPILER_SHA256}
selected_inputs = []
seen = set()
for entry in manifest['files']:
    relative = entry['relative_path']
    parts = PurePosixPath(relative)
    if parts.is_absolute() or '..' in parts.parts or '\\' in relative or relative in seen:
        raise SystemExit('Unsafe/repeated source path')
    seen.add(relative)
    digest = entry['sha256']
    if not re.fullmatch('[0-9a-f]{64}', digest):
        raise SystemExit('Invalid source SHA')
    source = source_root.joinpath(*parts.parts).resolve()
    if source_root not in source.parents or source.stat().st_size != entry['bytes'] or sha(source) != digest:
        raise SystemExit('Exact A12 fixture source mismatch: ' + relative)
    if entry['fixture_action'] not in ('copy_raw_to_fixture_projection', 'verified_only_not_compiled'):
        raise SystemExit('Unknown fixture source action')
    selected_inputs.append((entry, source))
    inputs[source] = digest
fixture_entry = manifest['fixture']
fixture = tests / fixture_entry['relative_path']
if fixture.parent != tests or fixture.stat().st_size != fixture_entry['bytes'] or sha(fixture) != fixture_entry['sha256']:
    raise SystemExit('Exact fixture raw SHA mismatch')
inputs[fixture] = fixture_entry['sha256']
fixture_supports = []
for entry in manifest.get('fixture_supports', []):
    relative = entry['relative_path']
    source = tests / relative
    if source.parent != tests or source.stat().st_size != entry['bytes'] or sha(source) != entry['sha256']:
        raise SystemExit('Exact fixture support raw SHA mismatch')
    fixture_supports.append((entry, source))
    inputs[source] = entry['sha256']
output = args.output.resolve()
for input_root in (source_root, tests):
    if output == input_root or input_root in output.parents:
        raise SystemExit('Output must be outside read-only source/test trees')
output.mkdir(parents=True, exist_ok=False)
projection = output / 'fixture-projection'
include = projection / 'native/qqt-features'
include.mkdir(parents=True)
def copy_exact(source, destination, digest):
    destination.parent.mkdir(parents=True, exist_ok=True)
    with destination.open('xb') as stream:
        stream.write(source.read_bytes())
    if sha(destination) != digest:
        raise SystemExit('Projection copy mismatch')
for entry, source in selected_inputs:
    copy_exact(source, output / 'verified-source' / entry['relative_path'], entry['sha256'])
    if entry['fixture_action'] == 'copy_raw_to_fixture_projection':
        copy_exact(source, projection / entry['relative_path'], entry['sha256'])
copy_exact(fixture, output / 'verified-fixture' / fixture.name, fixture_entry['sha256'])
for entry, source in fixture_supports:
    copy_exact(source, output / 'verified-fixture' / entry['relative_path'], entry['sha256'])
    if entry.get('projection_relative_path'):
        copy_exact(source, projection / entry['projection_relative_path'], entry['sha256'])
facades = {
    'native/qqt-features/adventure_notices.h': '''#pragma once
#include <cstdint>
#include <string>
namespace QqtAdventureNotices {
inline uint64_t Generation(){return S12Owned::noticeGeneration.load();}
inline bool Install(){return S12Owned::InstallNotice();}
inline std::string Pop(){return S12Owned::PopNotice();}
}
''',
    'native/qqt-features/feature_commands.h': '''#pragma once
namespace QqtFeatureCommands {inline bool Send(int room,const char* text){return S12Owned::NativeSend(room,text);}}
''',
    'native/qqt-adventure-security/hooks.h': '''#pragma once
#include <cstdint>
#include <cstddef>
namespace QqtAdventureSecurity {
#include "session-material-original-layout.inc"
static_assert(sizeof(SessionMaterial)==56,"Original QSA1 material width");
static_assert(offsetof(SessionMaterial,key)==8,"Original QSA1 key offset");
static_assert(offsetof(SessionMaterial,identity)==40,"Original QSA1 identity offset");
class NativeHooks {
public:using Observer=void(*)(bool,uint32_t,uint32_t);
struct Adapter {bool SetSession(const SessionMaterial&){++S12Owned::adventureSessions;return S12Owned::adventureSessionAccepted.load();}} adapter;
bool Install(){++S12Owned::adventureInstalls;return S12Owned::adventureInstallAccepted.load();}
void SetRoundObserver(Observer value){observer=value;}
static NativeHooks& Instance(){static NativeHooks hooks;return hooks;}
private:Observer observer=nullptr;
};
}
''',
}
facade_hashes = []
for relative, body in facades.items():
    path = projection / relative
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open('x', encoding='utf-8', newline='\n') as stream:
        stream.write(body)
    facade_hashes.append({'relative_path': relative, 'bytes': path.stat().st_size, 'sha256': sha(path)})
commands = []
environment = dict(os.environ, TMP=str(output), TEMP=str(output))
def run(name, argv, timeout):
    stdout, stderr = output / (name + '.stdout'), output / (name + '.stderr')
    entry = {'name': name, 'argv': [str(item) for item in argv], 'cwd': str(output), 'exit': None,
             'utc_start': datetime.datetime.now(datetime.timezone.utc).isoformat()}
    started = time.monotonic()
    try:
        with stdout.open('xb') as out, stderr.open('xb') as err:
            process = subprocess.Popen(argv, cwd=output, env=environment, stdout=out, stderr=err,
                                       creationflags=subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS)
            entry['owned_child_pid'] = process.pid
            try:
                entry['exit'] = process.wait(timeout=timeout)
            except subprocess.TimeoutExpired:
                process.kill()  # This exact own compiler/fixture child only.
                entry['exit'] = process.wait()
                entry['timeout'] = True
    except OSError as error:
        entry['error'] = str(error)
    entry['elapsed_ms'] = round((time.monotonic() - started) * 1000)
    entry['utc_end'] = datetime.datetime.now(datetime.timezone.utc).isoformat()
    entry['stdout'] = {'path': stdout.name, 'bytes': stdout.stat().st_size, 'sha256': sha(stdout)} if stdout.exists() else None
    entry['stderr'] = {'path': stderr.name, 'bytes': stderr.stat().st_size, 'sha256': sha(stderr)} if stderr.exists() else None
    commands.append(entry)
    print(json.dumps(entry, ensure_ascii=False), flush=True)
    return entry.get('exit') == 0 and not entry.get('timeout')
executable = output / 's03-owner-lifecycle.exe'
compile_argv = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-pthread', '-static',
                '-I', str(include), str(output / 'verified-fixture' / fixture.name), '-o', str(executable), '-lbcrypt', '-luser32']
compiled = run('compile', compile_argv, 120)
selected = MODES if args.only == 'all' else (args.only,)
summaries = {}
for mode in selected:
    if not compiled:
        commands.append({'name': mode, 'exit': None, 'status': 'NOT_RUN_COMPILE_FAILED'})
        continue
    run(mode, [str(executable), mode], 20)
    for line in (output / (mode + '.stdout')).read_text(encoding='utf-8', errors='replace').splitlines():
        try:
            value = json.loads(line)
        except ValueError:
            continue
        if isinstance(value, dict) and value.get('mode') == mode and 'checks' in value:
            summaries[mode] = value
    summary = summaries.get(mode, {})
    if not isinstance(summary.get('checks'), int) or summary['checks'] < 1 or summary.get('failures') != 0:
        commands[-1]['summary_error'] = 'Missing positive actual check count or nonzero failures'
    if summary.get('own_process_id') != commands[-1].get('owned_child_pid'):
        commands[-1]['identity_error'] = 'Fixture output is not the actual just-created child PID'
    if mode == 'process-material-before-exit' and summary.get('process_exit_with_synthetic_material') is not True:
        commands[-1]['lifetime_error'] = 'First fresh own process did not actually retain its synthetic material until exit'
    if mode == 'new-process-after-exit' and summary.get('process_exit_with_synthetic_material') is not False:
        commands[-1]['lifetime_error'] = 'Second fresh own process did not explicitly clear its independent material'
unchanged = all(sha(path) == digest for path, digest in inputs.items())
passed = compiled and unchanged and len(commands) == len(selected) + 1 and all(
    item.get('exit') == 0 and not any(k in item for k in ('summary_error', 'identity_error', 'lifetime_error', 'timeout', 'error'))
    for item in commands)
pair_executed = all(mode in summaries for mode in PROCESS_PAIR) and all(
    any(item.get('name') == mode and item.get('exit') == 0 and not any(k in item for k in ('summary_error', 'identity_error', 'lifetime_error', 'timeout', 'error')) for item in commands)
    for mode in PROCESS_PAIR)
result = {
    'schema': 'qqt.s03.a12.owned-win32-result/1', 'ticket': 'QQT-MEMORY-20261025-S03',
    'status': 'PASS_SELECTED_OWN_WIN32_ONLY' if passed else 'FAIL_OR_NOT_COMPLETE',
    'source_composition': manifest['source_composition'], 'input_manifest_sha256': EXPECTED_INPUT_MANIFEST_SHA256,
    'fixture_sha256': fixture_entry['sha256'], 'compiler_sha256': EXPECTED_COMPILER_SHA256,
    'commands': commands, 'actual_summaries': summaries, 'inputs_unchanged': unchanged,
    'selected_modes': selected, 'actual_separate_process_pair_completed': pair_executed,
    'process_pair_meaning': 'Two separately created own executable processes, sequentially waited to exit; PID reuse would not make them one lifetime. Synthetic material only.',
    'explicit_inert_facades': facade_hashes,
    'inputs': [{'path': str(path), 'sha256': digest} for path, digest in inputs.items()],
    'compiled_production_runtime_monitor_and_catalog_headers': True if compiled else False,
    'production_features_translation_unit_compiled': False,
    'actual_game_first_import_TID_or_native_message_pump_proved': False,
    'original_notice_hook_installation_or_quiescence_proved': False,
    'actual_remote_QSA1_injection_or_mandatory_game_hooks_executed': False,
    'QSA1_original_body_projection_with_inert_callees_executed': 'qsa1-body' in summaries,
    'QSA1_original_body_sha256': '06ddb048460066269ace1b5a7e3125c3023467d336a44bbfeb4bc7a1f7b93aaa',
    'password_logout_producer_or_user_game_lifetime_proved': False,
    'old_107_checks_rerun_or_claimed': False,
    'full_native_build_or_runtime_catalog_qualification_claimed': False,
    'B_installation_game_services_or_player_DB_modified': False,
}
with (output / 'result.json').open('x', encoding='utf-8', newline='\n') as stream:
    json.dump(result, stream, ensure_ascii=False, indent=2);stream.write('\n')
print(json.dumps({'status': result['status'], 'result_sha256': sha(output / 'result.json')}, ensure_ascii=False))
sys.exit(0 if passed else 1)

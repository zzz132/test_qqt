"""Root-only final-SHA Windows fixtures; author execution is NOT_RUN.

No compiler discovery/download. No B write, install, game, .e, external process,
service, database or fixed runner. All execution/output belongs to fresh --output.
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

parser = argparse.ArgumentParser()
parser.add_argument('--compiler', type=Path, required=True)
parser.add_argument('--output', type=Path, required=True)
parser.add_argument('--candidate-root', type=Path, required=True)
parser.add_argument('--candidate-manifest', type=Path, required=True)
parser.add_argument('--manifest-sha256', required=True, help='exact Root-reviewed final source manifest SHA')
parser.add_argument('--s01-root', type=Path, required=True, help='read-only S01 A03-expiry/candidate')
parser.add_argument('--baseline-header', type=Path, required=True)
parser.add_argument('--only', choices=('all', 'lifecycle', 'v2'), default='all')
args = parser.parse_args()
if os.name != 'nt':
    raise SystemExit('NOT_RUN: actual Windows x86 compiler/BCrypt/Win32 are required')
sha = lambda path: hashlib.sha256(path.read_bytes()).hexdigest()
hex64 = lambda value: isinstance(value, str) and re.fullmatch('[0-9a-f]{64}', value) is not None
if not hex64(args.manifest_sha256) or sha(args.candidate_manifest) != args.manifest_sha256:
    raise SystemExit('Final source manifest raw SHA mismatch')
compiler_sha = 'a8b7a614eeadd9105f814be3701a7f312cda4cea51751b75b408c16100c94e85'
if sha(args.compiler) != compiler_sha:
    raise SystemExit('Existing Root x86 compiler pin mismatch')
required = {
    'native/qqt-features-adapted/features.cpp',
    'native/qqt-features/adventure_notices.h',
    'native/qqt-features/integrity15.h',
    'native/qqt-features/memory_scope_core.h',
    'native/qqt-features/memory_monitor_runtime.h',
    'native/qqt-features/memory_runtime_health.h',
    'native/qqt-features/memory_window_v2.h',
    'native/qqt-features/memory_window_v2_native.h',
    'native/qqt-features/memory_profile_v2.h',
    'native/qqt-features/memory_catalog_runtime_v2.h',
    'native/qqt-features/memory_catalog_trust_v2.h',
    'native/qqt-features/memory_command_contract.h',
}
manifest = json.loads(args.candidate_manifest.read_text(encoding='utf-8'))
entries = manifest.get('files')
if not isinstance(entries, list) or len(entries) != len(required):
    raise SystemExit('Final source manifest must list exactly the reviewed 12 sources')
candidate_inputs = {}
for entry in entries:
    relative = entry.get('relative_path')
    digest = entry.get('new_raw_sha256')
    if relative not in required or relative in candidate_inputs or not hex64(digest):
        raise SystemExit('Unexpected, repeated or invalid manifest source entry')
    parts = PurePosixPath(relative)
    if parts.is_absolute() or '..' in parts.parts or '\\' in relative:
        raise SystemExit('Unsafe relative source path')
    source = args.candidate_root.joinpath(*parts.parts).resolve()
    if args.candidate_root.resolve() not in source.parents or sha(source) != digest:
        raise SystemExit('Candidate raw SHA mismatch: ' + relative)
    if source.stat().st_size != entry.get('bytes'):
        raise SystemExit('Candidate byte count mismatch: ' + relative)
    candidate_inputs[relative] = (source, digest)
if set(candidate_inputs) != required:
    raise SystemExit('Incomplete final source manifest')
support_pins = {
    'integrity15_core.h': '992a99dc181b036506dd9db51ed81c81972527a204a7983a613fdd5800dee3f2',
    'memory_window_v1.h': 'f2aa86416ef17951d8b20bdec905cac4d747034b1ad247a5e2cafc36c4328039',
    'memory_window_v1_native.h': '3e33fd1c41a14cdb5d345e758252cda285da10779a0157020ce22cc31ae9e079',
}
support_inputs = {args.s01_root / 'native/qqt-features' / name: digest for name, digest in support_pins.items()}
support_inputs[args.baseline_header] = 'f1a8488c18a66a8ac2c78bc8e3698354cce8a331ca0f76c8ce37b787460f4d4d'
tests = Path(__file__).resolve().parent
fixture_pins = {
    'lifecycle': ('s03-integrated-lifecycle-win32.cpp', 'f0e23d2753143a6f3750c8f19acb9cb827d5c7a99699cccaf11b59fc1e0027a9'),
    'v2': ('s03-integrated-v2-monitor-win32.cpp', '3e25bbe5b3ce47e34d7bfd3b0ed3fa357e9f1d328cdeea8b87117b70dbe60b2b'),
}
inputs = {args.candidate_manifest: args.manifest_sha256}
inputs.update({source: digest for source, digest in candidate_inputs.values()})
inputs.update(support_inputs)
for filename, digest in fixture_pins.values():
    inputs[tests / filename] = digest
for source, digest in inputs.items():
    if sha(source) != digest:
        raise SystemExit('Pinned input mismatch: ' + str(source))
output = args.output.resolve()
for input_root in (args.candidate_root.resolve(), args.s01_root.resolve(), args.baseline_header.resolve().parents[2]):
    if output == input_root or input_root in output.parents:
        raise SystemExit('Output cannot be inside a read-only source tree')
output.mkdir(parents=True, exist_ok=False)
projection = output / 'fixture-projection'
include = projection / 'native/qqt-features'
include.mkdir(parents=True)
def copy_exact(source, destination, digest):
    destination.parent.mkdir(parents=True, exist_ok=True)
    with destination.open('xb') as stream:
        stream.write(source.read_bytes())
    if sha(destination) != digest:
        raise SystemExit('Projection copy SHA mismatch')
# Preserve all final input files byte-for-byte. The production features unit
# is not compiled here; its notice header is replaced only in the explicit
# fixture projection. This does not constitute a full predictor build.
facade_source_paths = {'native/qqt-features/adventure_notices.h',
                       'native/qqt-features-adapted/features.cpp'}
for relative, (source, digest) in candidate_inputs.items():
    copy_exact(source, output / 'verified-candidate-source' / relative, digest)
    if relative not in facade_source_paths:
        copy_exact(source, projection / relative, digest)
for source, digest in support_inputs.items():
    copy_exact(source, include / source.name, digest)
for filename, digest in fixture_pins.values():
    copy_exact(tests / filename, output / 'verified-fixtures' / filename, digest)
stubs = {
    'native/qqt-features/adventure_notices.h': '''#pragma once
#include <cstdint>
namespace QqtAdventureNotices {
inline uint64_t Generation(){return S03Synthetic::noticeGeneration.load();}
inline bool Install(){++S03Synthetic::noticeInstallCalls;return true;}
}
''',
    'native/qqt-features/feature_commands.h': '''#pragma once
namespace QqtFeatureCommands {inline bool Send(int room,const char* text){return S03Synthetic::NativeSend(room,text);}}
''',
    'native/qqt-adventure-security/hooks.h': '''#pragma once
#include <cstdint>
namespace QqtAdventureSecurity {
struct SessionMaterial {uint32_t magic=0,uin=0;unsigned char identity[16]{},key[32]{};};
class NativeHooks {public:using Observer=void(*)(bool,uint32_t,uint32_t);void SetRoundObserver(Observer value){observer=value;}static NativeHooks& Instance(){static NativeHooks hooks;return hooks;}private:Observer observer=nullptr;};
}
''',
}
for relative, body in stubs.items():
    destination = projection / relative
    destination.parent.mkdir(parents=True, exist_ok=True)
    with destination.open('x', encoding='utf-8', newline='\n') as stream:
        stream.write(body)
commands = []
environment = dict(os.environ, TMP=str(output), TEMP=str(output))
def run(name, argv, timeout):
    stdout, stderr = output / (name + '.stdout'), output / (name + '.stderr')
    entry = {'name': name, 'argv': [str(item) for item in argv], 'exit': None}
    try:
        with stdout.open('xb') as out, stderr.open('xb') as err:
            completed = subprocess.run(argv, cwd=output, env=environment, stdout=out, stderr=err,
                                       timeout=timeout, creationflags=subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS)
        entry['exit'] = completed.returncode
    except (subprocess.TimeoutExpired, OSError) as error:
        entry['error'] = str(error)
    entry['stdout_sha256'] = sha(stdout) if stdout.exists() else None
    entry['stderr_sha256'] = sha(stderr) if stderr.exists() else None
    commands.append(entry)
    print(json.dumps(entry, ensure_ascii=False), flush=True)
    return entry['exit'] == 0
selected = ('lifecycle', 'v2') if args.only == 'all' else (args.only,)
summaries = {}
for name in selected:
    filename, digest = fixture_pins[name]
    executable = output / ('s03-integrated-' + name + '.exe')
    argv = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static',
            '-I', str(include), str(output / 'verified-fixtures' / filename), '-o', str(executable), '-lbcrypt', '-luser32']
    if not run(name + '-compile', argv, 90):
        commands.append({'name': name + '-execute', 'exit': None, 'status': 'NOT_RUN_COMPILE_FAILED'})
        continue
    if not run(name + '-execute', [str(executable)], 25):
        continue
    for line in (output / (name + '-execute.stdout')).read_text(encoding='utf-8', errors='replace').splitlines():
        try:
            value = json.loads(line)
        except ValueError:
            continue
        if isinstance(value, dict) and 'checks' in value:
            summaries[name] = value
    summary = summaries.get(name, {})
    if not isinstance(summary.get('checks'), int) or summary['checks'] < 1 or summary.get('failures') != 0:
        commands[-1]['summary_error'] = 'No valid nonzero actual check count with zero failures'
    if name == 'v2' and summary.get('caps') != 8:
        commands[-1]['summary_error'] = 'Missing caps8-only fixture summary'
unchanged = all(sha(source) == digest for source, digest in inputs.items()) and sha(args.compiler) == compiler_sha
passed = (unchanged and len(commands) == 2 * len(selected)
          and all(entry.get('exit') == 0 and 'summary_error' not in entry for entry in commands))
result = {
    'ticket': 'QQT-MEMORY-20261025-S03', 'stage': 'A02-A03-final-client-fixtures',
    'status': 'PASS_SELECTED_OWN_WINDOWS_FIXTURES_ONLY' if passed else 'FAIL_OR_NOT_COMPLETE',
    'utc': datetime.datetime.now(datetime.timezone.utc).isoformat(),
    'candidate_manifest_sha256': args.manifest_sha256,
    'compiler_sha256': compiler_sha, 'selected': selected,
    'commands': commands, 'actual_summaries': summaries, 'inputs_unchanged': unchanged,
    'inputs': [{'path': str(source), 'sha256': digest} for source, digest in inputs.items()],
    'stubbed_boundaries': ['native game view', 'module facts', 'native hook facade', 'native sender',
                          'own fixed point bytes', 'synthetic server replies', 'v2 fixture patch/module lifetime witness'],
    'verified_but_not_compiled_as_production': sorted(facade_source_paths),
    'full_predictor_build_performed': False,
    'original_game_owner_pump_sender_or_qualification_proved': False,
    'production_logout_caller_proved': False,
    'game_PE_other_process_account_DB_or_live_service_accessed': False,
    'B_or_installation_modified': False,
}
with (output / 'result.json').open('x', encoding='utf-8', newline='\n') as stream:
    json.dump(result, stream, ensure_ascii=False, indent=2)
    stream.write('\n')
print(json.dumps({'status': result['status'], 'result_sha256': sha(output / 'result.json')}, ensure_ascii=False))
sys.exit(0 if passed else 1)

"""Regression: removed repeat stays absent alongside retired buffer compatibility.

The old 111/390/30ms automatic repeat must stay unreachable from the product.
The later 111/400/50ms buffer is also retired. Its native compatibility symbols
remain so existing Python2.3 UI keeps working. The production Poll and pseudo
pipeline regressions verify it cannot be armed. Pass --features-pyd/--ui to check artifacts,
--python23-dll to compile the payload in the retail interpreter, and
--removal-source (a Python2.3 UI that still has the block) to prove the removal
tool keeps features appended after the block. No game process is started and
no key, bubble or packet is produced.
"""
import argparse
import importlib.util
from pathlib import Path
import re
import struct
import subprocess
import sys
import tempfile

ROOT = Path(__file__).resolve().parents[1]
TOOL = ROOT / 'scripts/remove-python23-practice-bubble-assist.py'
ASSIST = ('practice_bubble_assist', 'practicebubbleassist',
          'kRepeatMs', 'kTriggerMs', 'kMaxLateMs')
NEW_BUFFER = ('practice_bubble_buffer', 'practice_bubble_buffer_permit')
RESTORED = (
    'static int __stdcall practiceInputFillBuffer(void* manager)',
    'practice_checkpoint::noteInputMask',
    'pseudoSpaceInput(game, mask, spacePresses)',
    'practiceLogicalInputMask = pseudoSpaceInput')
BEGIN = b'# QQT_PRACTICE_BUBBLE_ASSIST_V1_BEGIN'
END = b'# QQT_PRACTICE_BUBBLE_ASSIST_V1_END'
TAIL = (b'\n# coding: ascii\n'
        b'# QQT_TRAILING_PROBE_V1_BEGIN\n'
        b'def qqtTrailingFeatureProbe():\n'
        b'    return 1\n'
        b'# QQT_TRAILING_PROBE_V1_END\n')


def check_source(root, report):
    text = (root / 'native/qqt-features-adapted/features.cpp').read_text(encoding='utf-8').lower()
    for token in ASSIST:
        if token.lower() in text: raise SystemExit('FAIL assist wiring remains: %s' % token)
    missing = [line for line in RESTORED if line.lower() not in text]
    if missing: raise SystemExit('FAIL restored physical input path missing: %s' % missing)
    ui = (root / 'scripts/patch-python23-feature-ui.py').read_text(encoding='utf-8')
    if 'practice_bubble_assist' in ui: raise SystemExit('FAIL UI generator still appends the assist')
    report['source'] = 'no assist symbols/timer; physical edge path present; UI generator clean'


def check_module(path, report):
    data = Path(path).read_bytes()
    for token in (b'practice_bubble_assist_permit', b'practice_bubble_assist_status',
                  b'Practice-only automatic111/390/30ms'):
        if token in data: raise SystemExit('FAIL built module still exports old repeat %r' % token)
    if b'practice_bubble_buffer_permit' not in data or b'practice_bubble_buffer_status' not in data:
        raise SystemExit('FAIL retired buffer compatibility methods missing')
    for token in (b'bubble-buffer retry tick=', b'bubble-buffer hold tick=', b'bubble-buffer blocked tick='):
        if token in data: raise SystemExit('FAIL compiled blocked-press retry path remains %r' % token)
    if b'practice_training_keys_permit' not in data:
        raise SystemExit('FAIL positive control: existing practice method missing')
    report['module'] = '%s: old repeat absent; retired buffer compatibility and existing practice methods present' % Path(path).name


def check_ui(path, report):
    from xdis.load import load_module
    version, _, _, code, *_ = load_module(str(Path(path)))
    if version != (2, 3): raise SystemExit('FAIL retail Python2.3 module required')
    found = [v.encode('latin1') if isinstance(v, str) else v for v in code.co_consts
             if isinstance(v, (str, bytes)) and 'QQT_FEATURE_UI_V1' in
             (v if isinstance(v, str) else v.decode('latin1'))]
    if len(found) != 1: raise SystemExit('FAIL expected exactly one feature payload')
    text = found[0]
    if BEGIN in text or END in text: raise SystemExit('FAIL assist block still in the UI payload')
    others = re.findall(rb'^# QQT_[A-Za-z0-9_]+_BEGIN$', text, re.M)
    if not others: raise SystemExit('FAIL positive control: no other feature block survived')
    report['ui'] = '%s: assist block absent; %d other feature blocks kept' % (Path(path).name, len(others))


def check_python23(dll, ui, work):
    script = '''import marshal
raw = open(%(path)s, 'rb').read()
code = marshal.loads(raw[8:])
found = []
for value in code.co_consts:
    if type(value) is str and 'QQT_FEATURE_UI_V1' in value: found.append(value)
if len(found) != 1: raise SystemExit('FAIL expected one feature payload')
text = found[0]
compile(text, '<feature-payload>', 'exec')
if 'BUBBLE_ASSIST' in text: raise SystemExit('FAIL assist block present')
if 'qqtPracticeUpdateBeforeJournal' not in text: raise SystemExit('FAIL journal wrapper missing')
if 'qqtPracticeTrainingBlocked' not in text: raise SystemExit('FAIL training control missing')
print 'PASS retail Python2.3 compiles the feature payload; assist block absent, training control kept'
''' % {'path': "'" + ''.join('\\x%02x' % value for value in str(Path(ui).resolve()).encode('mbcs')) + "'"}
    fixture = Path(work) / 'verify-practice-bubble-assist-removed.py'
    fixture.write_bytes(script.encode('ascii'))
    powershell = Path(__import__('os').environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    result = subprocess.run([str(powershell), '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
                             '-File', str(ROOT / 'scripts/run-python23.ps1'), '-PythonDll', str(Path(dll).resolve()),
                             '-ScriptFile', str(fixture.resolve())], capture_output=True, timeout=120)
    log = (result.stdout + result.stderr).decode('utf-8', errors='replace')
    (Path(work) / 'python23.log').write_bytes(result.stdout + result.stderr)
    if result.returncode: raise SystemExit('FAIL python23 check: %s' % log.strip())
    return log.strip()


def load_tool():
    spec = importlib.util.spec_from_file_location('remove_assist', TOOL)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def rewrite_payload(raw, before, after):
    old = b's' + struct.pack('<i', len(before)) + before
    if raw.count(old) != 1: raise SystemExit('FAIL removal source is not uniquely serialized')
    return raw.replace(old, b's' + struct.pack('<i', len(after)) + after, 1)


def check_removal_tool(source_pyc, work):
    from xdis.load import load_module
    tool = load_tool()
    raw = Path(source_pyc).read_bytes()
    before = tool.payload(load_module(str(source_pyc))[3])
    start, end = tool.block_span(before)
    head, tail = before[:start], before[end:]
    fixture = Path(work) / 'ui-with-trailing-feature.pyc'
    for stale in (fixture, Path(work) / 'ui-removed-with-trailing-feature.pyc'):
        if stale.exists(): stale.unlink()
    source_payload = head + before[start:end] + TAIL + tail
    fixture.write_bytes(rewrite_payload(raw, before, source_payload))
    out = Path(work) / 'ui-removed-with-trailing-feature.pyc'
    run = subprocess.run([sys.executable, str(TOOL), str(fixture), str(out)],
                         capture_output=True, text=True)
    if run.returncode: raise SystemExit('FAIL removal tool: %s' % ((run.stdout + run.stderr).strip(),))
    after = tool.payload(load_module(str(out))[3])
    if after != head + TAIL + tail:
        raise SystemExit('FAIL removal changed bytes outside the block or cut trailing features')
    if TAIL not in after: raise SystemExit('FAIL trailing feature lost')
    duplicate = Path(work) / 'ui-duplicate-block.pyc'
    duplicate.write_bytes(rewrite_payload(raw, before, before + before[start:end]))
    dup = subprocess.run([sys.executable, str(TOOL), str(duplicate), str(Path(work) / 'unused.pyc')],
                         capture_output=True, text=True)
    if dup.returncode == 0: raise SystemExit('FAIL duplicate assist block was not rejected')
    return 'block removed at its own span; trailing feature kept; duplicate block rejected'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--root', type=Path, default=ROOT)
    parser.add_argument('--features-pyd', type=Path)
    parser.add_argument('--ui', type=Path)
    parser.add_argument('--python23-dll', type=Path, help='Retail python23.dll; compiles --ui in Python2.3')
    parser.add_argument('--removal-source', type=Path,
                        help='Python2.3 UI that still contains the assist block, with bytes after it')
    parser.add_argument('--work-dir', type=Path, help='Directory for fixtures and logs')
    args = parser.parse_args()
    report = {}
    check_source(args.root.resolve(), report)
    if args.features_pyd: check_module(args.features_pyd, report)
    if args.ui: check_ui(args.ui, report)
    work = args.work_dir or Path(tempfile.mkdtemp(prefix='qqt-remove-assist-'))
    if args.removal_source or args.python23_dll:
        work.mkdir(parents=True, exist_ok=True)
    if args.removal_source: report['removal'] = check_removal_tool(args.removal_source, work)
    if args.python23_dll:
        if not args.ui: raise SystemExit('--python23-dll needs --ui')
        report['python23'] = check_python23(args.python23_dll, args.ui, work)
    for key in ('source', 'module', 'ui', 'removal', 'python23'):
        if key in report: print('PASS %s: %s' % (key, report[key]))
    print('PASS old 30ms automatic repeat remains removed; retired buffer compatibility symbols retained. No game process tested.')
    return 0


if __name__ == '__main__':
    sys.exit(main())

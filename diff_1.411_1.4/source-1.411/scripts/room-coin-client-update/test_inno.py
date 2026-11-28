"""Run the built Inno only against minimal isolated installation fixtures."""
import argparse
import ctypes
from ctypes import wintypes
import hashlib
import json
import os
from pathlib import Path
import subprocess
import tempfile

HERE = Path(__file__).resolve().parent
REL = 'runtime/client-patched/res/uiRes/uiMain.pyc'
OLD = 'f9ca95689512c42e2dff9dd3d51f977fa75e307bcc5e1c8791ccf03c1e3dd189'


def digest(data):
    return hashlib.sha256(data).hexdigest()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--installer', type=Path, required=True)
    p.add_argument('--baseline-ui', type=Path, required=True)
    p.add_argument('--baseline-manifest', type=Path, required=True)
    p.add_argument('--new-ui', type=Path, required=True)
    args = p.parse_args()
    if os.name != 'nt':
        raise SystemExit('Windows Inno fixture QA only')

    # Keep the read-only inputs closed to replacement while testing. Even if
    # a future installer accidentally ignored /DIR, it cannot update them.
    kernel = ctypes.WinDLL('kernel32', use_last_error=True)
    kernel.CreateFileW.argtypes = [wintypes.LPCWSTR, wintypes.DWORD, wintypes.DWORD,
                                  ctypes.c_void_p, wintypes.DWORD, wintypes.DWORD, wintypes.HANDLE]
    kernel.CreateFileW.restype = wintypes.HANDLE
    kernel.CloseHandle.argtypes = [wintypes.HANDLE]
    handles = []
    try:
        for source in (args.baseline_ui, args.baseline_manifest):
            handle = kernel.CreateFileW(str(source.resolve()), 0x80000000, 1, None, 3, 0, None)
            if handle == ctypes.c_void_p(-1).value:
                raise ctypes.WinError(ctypes.get_last_error())
            handles.append(handle)
        old_ui = args.baseline_ui.read_bytes()
        old_manifest = args.baseline_manifest.read_bytes()
        new_ui = args.new_ui.read_bytes()
        assert digest(old_ui) == OLD
        source_snapshot = (digest(old_ui), digest(old_manifest))
        entries = len(json.loads(old_manifest.decode('utf-8-sig'))['files'])
        assert entries > 100000, 'QA input must exercise the real large manifest'

        with tempfile.TemporaryDirectory(prefix='.qa-inno-', dir=HERE) as temporary:
            base = Path(temporary).resolve()
            assert base.is_relative_to(HERE)

            def fixture(name):
                root = base/name
                (root/REL).parent.mkdir(parents=True)
                (root/REL).write_bytes(old_ui)
                (root/'release-manifest.json').write_bytes(old_manifest)
                (root/'QQTang-Client.exe').write_bytes(b'isolated launcher marker; never executed')
                return root

            def snapshot(root):
                return {str(f.relative_to(root)): digest(f.read_bytes())
                        for f in root.rglob('*') if f.is_file()}

            def run(extra):
                return subprocess.run([str(args.installer.resolve()), '/VERYSILENT', '/SUPPRESSMSGBOXES',
                                       '/NORESTART', '/SP-', *extra], capture_output=True, timeout=120)

            results = {}
            for mode in ('DIR', 'LOADINF'):
                root = fixture('中文 空格-'+mode)
                before = snapshot(root)
                if mode == 'DIR':
                    flags = ['/DIR='+str(root)]
                else:
                    inf = base/'saved-directory.inf'
                    # This is the same selected directory value stored by the
                    # wizard; it exercises a second input into WizardDirValue.
                    inf.write_text('[Setup]\r\nDir='+str(root)+'\r\nNoIcons=1\r\n', encoding='utf-16')
                    flags = ['/LOADINF='+str(inf)]
                outcome = run(flags)
                assert outcome.returncode == 0, (mode, outcome.returncode)
                after = snapshot(root)
                assert before.keys() == after.keys(), (mode, 'unexpected installation files')
                assert {key for key in before if before[key] != after[key]} == {
                    str(Path(REL)), 'release-manifest.json'}
                assert digest((root/REL).read_bytes()) == digest(new_ui)
                parsed = json.loads((root/'release-manifest.json').read_text(encoding='utf-8-sig'))
                matched = [e for e in parsed['files'] if e['path'] == REL]
                assert len(matched) == 1 and matched[0]['sha256'] == digest(new_ui)
                again = run(flags)
                assert again.returncode == 0 and snapshot(root) == after, (mode, 'non-idempotent')
                results[mode] = {'exit_code': 0, 'changed_files': 2, 'idempotent': True}

            missing = base/'must-not-create'
            denied = run(['/DIR='+str(missing)])
            assert denied.returncode != 0 and not missing.exists()
            results['missing_directory'] = {'exit_code': denied.returncode, 'created': False}

            foreign = fixture('foreign-ui')
            (foreign/REL).write_bytes(b'unrecognized UI composition')
            before = snapshot(foreign)
            denied = run(['/DIR='+str(foreign)])
            assert denied.returncode != 0 and snapshot(foreign) == before
            results['foreign_ui'] = {'exit_code': denied.returncode, 'changed_files': 0}

        assert source_snapshot == (digest(args.baseline_ui.read_bytes()),
                                   digest(args.baseline_manifest.read_bytes()))
        print(json.dumps({'state': 'PASS', 'real_manifest_entries': entries,
                          'installer_sha256': digest(args.installer.read_bytes()),
                          'new_ui_sha256': digest(new_ui), 'cases': results,
                          'read_only_inputs_unchanged': True}, ensure_ascii=False))
    finally:
        for handle in handles:
            kernel.CloseHandle(handle)


if __name__ == '__main__':
    main()

"""Freeze the reviewed diagnostics entry with its local LLVM tool closure.

Use the existing Python/PyInstaller/pefile environment; never install packages,
launch a game, or write outside a new --output-root. The installer recipe reads
the emitted receipts/portable-leaves.json. Actual frozen self-test is mandatory
against a pinned client tree after building; this script alone is not acceptance.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import importlib.metadata
import json
from pathlib import Path
import shutil
import subprocess
import sys
import time


READERS = ('capture-client-scene-timing.py', 'capture-secondary-autonomy.py',
           'watch-client-scene-diagnostics.py', 'diagnose-client-sync.py')
HIDDEN = ('argparse', 'collections', 'ctypes', 'ctypes.wintypes', 'datetime',
          'hashlib', 'importlib', 'importlib.util', 'json', 'math', 'msvcrt', 'os',
          'pathlib', 'pefile', 're', 'struct', 'subprocess', 'sys', 'threading', 'time')
TOOLS = ('llvm-nm.exe', 'libLLVM-23.dll', 'libc++.dll', 'libunwind.dll')


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def write(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def license_file(distribution, suffix):
    package = importlib.metadata.distribution(distribution)
    matches = [package.locate_file(p) for p in package.files if str(p).replace('\\', '/').endswith(suffix)]
    if len(matches) != 1:
        raise ValueError('Cannot select a unique installed license: ' + distribution)
    return Path(matches[0])


def build(root, scripts, llvm):
    if root.exists():
        raise ValueError('Build into a new output root; never overwrite a frozen bundle')
    inputs = [scripts / 'player-scene-diagnostics.py', *[scripts / name for name in READERS],
              *[llvm / name for name in TOOLS]]
    pins = {str(p): dict(bytes=p.stat().st_size, sha256=sha(p)) for p in inputs}
    # Check that this locally installed LLVM version has no extra private DLL
    # dependency beyond the four reviewed tools. System imports stay on Windows.
    import pefile
    dependency_rows = []
    for name in TOOLS:
        image = pefile.PE(str(llvm / name), fast_load=True)
        try:
            image.parse_data_directories(directories=[pefile.DIRECTORY_ENTRY['IMAGE_DIRECTORY_ENTRY_IMPORT']])
            imports = [r.dll.decode('ascii') for r in getattr(image, 'DIRECTORY_ENTRY_IMPORT', [])]
        finally:
            image.close()
        local = [name for name in imports if (llvm / name).is_file()]
        if any(name.lower() not in {n.lower() for n in TOOLS} for name in local):
            raise ValueError('Unreviewed local LLVM dependency: ' + repr(local))
        dependency_rows.append(dict(name=name, imports=imports, local=local))
    licenses = {
        'Python-LICENSE.txt': Path(sys.base_prefix) / 'LICENSE.txt',
        'LLVM-LICENSE.txt': llvm.parent / 'LICENSE.TXT',
        'pefile-LICENSE.txt': license_file('pefile', '/LICENSE'),
        'PyInstaller-COPYING.txt': license_file('PyInstaller', '/licenses/COPYING.txt'),
    }
    build_dir = root / 'build'
    for name, source in licenses.items():
        target = build_dir / 'licenses' / name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source, target)
    args = [sys.executable, '-m', 'PyInstaller', '--onedir', '--windowed', '--noupx',
            '--name', 'qqt-scene-diagnostics', '--distpath', str(root / 'portable'),
            '--workpath', str(build_dir / 'pyinstaller'), '--specpath', str(build_dir),
            '--add-data', str(build_dir / 'licenses') + ';licenses']
    for name in READERS:
        args += ['--add-data', str(scripts / name) + ';readers']
    for name in TOOLS:
        args += ['--add-binary', str(llvm / name) + ';tools']
    for name in HIDDEN:
        args += ['--hidden-import', name]
    args += [str(scripts / 'player-scene-diagnostics.py')]
    write(build_dir / 'portable-args.json', args)
    write(build_dir / 'portable-inputs.json', pins)
    begin = time.monotonic()
    with (build_dir / 'pyinstaller.log').open('xb') as log:
        result = subprocess.run(args, stdout=log, stderr=subprocess.STDOUT, timeout=600,
                                creationflags=subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS)
    if result.returncode:
        raise RuntimeError('PyInstaller failed; retained build/pyinstaller.log')
    if pins != {str(p): dict(bytes=p.stat().st_size, sha256=sha(p)) for p in inputs}:
        raise ValueError('Source/tool inputs drifted during the freeze')
    bundle = root / 'portable/qqt-scene-diagnostics'
    internal = (bundle / '_internal').resolve(strict=True)
    removed = []
    for name in TOOLS[1:]:
        duplicate, retained = internal / name, internal / 'tools' / name
        if duplicate.exists():
            if (duplicate.resolve().parent != internal or
                    retained.resolve().parent != internal / 'tools' or
                    sha(duplicate) != sha(retained) or sha(retained) != pins[str(llvm / name)]['sha256']):
                raise ValueError('Cannot prune an unproven duplicate tool DLL')
            removed.append(dict(path=duplicate.relative_to(bundle).as_posix(), sha256=sha(duplicate)))
            duplicate.unlink()  # exact verified new-build duplicate; never recursive
    rows = [dict(path=p.relative_to(bundle).as_posix(), bytes=p.stat().st_size, sha256=sha(p))
            for p in sorted(bundle.rglob('*')) if p.is_file()]
    write(root / 'receipts/portable-leaves.json', rows)
    report = dict(status='PASS', utc=datetime.now(timezone.utc).isoformat(),
                  files=len(rows), bytes=sum(p['bytes'] for p in rows),
                  exe_sha256=sha(bundle / 'qqt-scene-diagnostics.exe'),
                  pyinstaller=importlib.metadata.version('PyInstaller'), python=sys.version,
                  seconds=round(time.monotonic()-begin, 3), input_sha256=pins,
                  llvm_dependency_closure=dependency_rows, duplicate_tool_leaves_removed=removed,
                  game_started=False, runtime_python_required=False, frozen_self_test='required')
    write(root / 'receipts/portable-build.json', report)
    print(json.dumps(dict(status='PORTABLE_BUILD_PASS', files=report['files'], bytes=report['bytes'])), flush=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output-root', required=True, type=Path)
    parser.add_argument('--llvm-bin', required=True, type=Path)
    parser.add_argument('--scripts-dir', type=Path, default=Path(__file__).resolve().parent)
    args = parser.parse_args()
    build(args.output_root.resolve(), args.scripts_dir.resolve(strict=True), args.llvm_bin.resolve(strict=True))


if __name__ == '__main__':
    main()

"""Portable local diagnostics entry; no game launch, input, or process writes.

Frozen layout: EXE at support/scene-diagnostics; _MEIPASS/readers contains
the four reviewed scripts, _MEIPASS/tools contains llvm-nm.exe and its DLLs.
Only the two exact bundled capture readers are executable child routes.
"""
import argparse
import ctypes as C
from ctypes import wintypes as W
import hashlib
import importlib
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys

SUPPORTED = {
    '4d9900692560d8aa45b687605d222d4bcd9bd99828417751d92c09ff7cb1301e': 'legacy-c9',
    '31cf6c7cb1f35e1365a2b06c940608fd3d6f05ff62fcbd50c445d82826d501cc': 'sample-driven',
}
CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
READERS = ('capture-client-scene-timing.py', 'capture-secondary-autonomy.py')
COMPANIONS = READERS + ('watch-client-scene-diagnostics.py', 'diagnose-client-sync.py')


def runtime_paths(game_root=None, nm=None, deps=None):
    frozen = bool(getattr(sys, 'frozen', False))
    executable = Path(sys.executable).resolve(strict=True)
    if frozen:
        if nm is not None or deps is not None:
            raise ValueError('Frozen diagnostics use bundled tools/dependencies only')
        bundle = Path(sys._MEIPASS).resolve(strict=True)
        readers = (bundle / 'readers').resolve(strict=True)
        if readers.parent != bundle:
            raise ValueError('Bundled readers escape the bundle')
        nm, deps = bundle / 'tools' / 'llvm-nm.exe', bundle
        default_root = executable.parent.parent.parent
    else:
        bundle = Path(__file__).resolve().parent
        readers = bundle
        default_root = bundle.parent
        nm = Path(nm) if nm is not None else bundle / 'tools' / 'llvm-nm.exe'
        if deps is None:
            module = importlib.util.find_spec('pefile')
            # Routing and STOP do not need pefile. make_config checks the real
            # dependency before a reader/watcher can inspect an installation.
            deps = Path(module.origin).parent if module is not None and module.origin else bundle
    root = Path(game_root).resolve(strict=True) if game_root is not None else default_root.resolve(strict=True)
    captures = (root / 'support' / 'scene-diagnostics' / 'captures').resolve()
    if not captures.is_relative_to(root) or captures == root:
        raise ValueError('Diagnostics output escapes the selected installation')
    return dict(frozen=frozen, executable=executable, bundle=bundle, readers=readers,
                game_root=root, captures=captures, nm=Path(nm).resolve(), deps=Path(deps).resolve())


def companion(paths, name):
    if name not in COMPANIONS:
        raise ValueError('Unknown bundled companion')
    path = (paths['readers'] / name).resolve(strict=True)
    if path.parent != paths['readers'] or path.name != name or not path.is_file():
        raise ValueError('Companion must be the exact bundled file: ' + name)
    return path


def route_target(argument, paths):
    requested = Path(argument).resolve(strict=True)
    for name in READERS:
        expected = companion(paths, name)
        if requested == expected:
            return expected
    raise ValueError('Only the two exact bundled capture readers may be routed')


def load_script(path):
    spec = importlib.util.spec_from_file_location('_qqt_portable_' + path.stem.replace('-', '_'), path)
    module = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = module
    spec.loader.exec_module(module)
    return module


def invoke(path, arguments):
    previous = sys.argv
    try:
        sys.argv = [str(path), *arguments]
        result = load_script(path).main()
        return result if isinstance(result, int) else 0
    finally:
        sys.argv = previous


def file_sha(path):
    if not path.is_file() or path.stat().st_size > 64 * 1024 * 1024:
        raise ValueError('Missing or oversized input: ' + path.name)
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def make_config(paths):
    for name in COMPANIONS:
        companion(paths, name)
    if not paths['nm'].is_file() or not paths['deps'].is_dir():
        raise ValueError('Bundled llvm-nm/dependencies are missing')
    if paths['frozen'] and paths['nm'].parent != paths['bundle'] / 'tools':
        raise ValueError('llvm-nm escapes bundled tools')
    if str(paths['deps']) not in sys.path:
        sys.path.insert(0, str(paths['deps']))
    importlib.import_module('pefile')
    client = paths['game_root'] / 'runtime' / 'client-patched'
    for name in ('Client.exe', 'qqtfeatures.pyd'):
        if (client / name).resolve(strict=True).parent != client:
            raise ValueError('Client binary escapes the selected installation')
    sha = file_sha(client / 'qqtfeatures.pyd')
    if sha not in SUPPORTED:
        raise ValueError('unsupported_module: only formal4d and C16 are reviewed')
    if file_sha(client / 'Client.exe') != CLIENT_SHA:
        raise ValueError('integrity_rejected: Client.exe differs')
    return dict(game_root=str(paths['game_root']), python=str(paths['executable']),
                nm=str(paths['nm']), deps=str(paths['deps']), scripts_dir=str(paths['readers']),
                output_root=str(paths['captures']), sha256=sha, wait_seconds=1800,
                max_seconds=1800, max_total_bytes=256 * 1024 * 1024)


def child_inspect(paths, config, name):
    target = companion(paths, name)
    args = [str(paths['executable']), str(target), '--inspect', '--client-root',
            str(paths['game_root'] / 'runtime' / 'client-patched'),
            '--sha256', config['sha256'], '--nm', str(paths['nm'])]
    if name == READERS[0]:
        args += ['--deps', str(paths['deps'])]
    return args


def self_test(paths, config):
    """Execute both real --inspect paths; neither opens a game process."""
    flags = subprocess.CREATE_NO_WINDOW if os.name == 'nt' else 0
    env = dict(os.environ, PYTHONPATH=str(paths['deps']), PYTHONUTF8='1', PYTHONDONTWRITEBYTECODE='1')
    checks = []
    for name in READERS:
        result = subprocess.run(child_inspect(paths, config, name), cwd=paths['readers'],
                                env=env, stdin=subprocess.DEVNULL, capture_output=True,
                                creationflags=flags, timeout=45)
        if len(result.stdout) + len(result.stderr) > 256 * 1024:
            raise ValueError('Self-test output exceeds 256KiB')
        if result.returncode:
            detail = (result.stderr + result.stdout)[-1500:].decode('utf-8', errors='replace')
            raise RuntimeError('Reader inspect failed: ' + name + ': ' + detail)
        layout = json.loads(result.stdout.decode('utf-8'))
        if layout.get('sha256') != config['sha256']:
            raise ValueError('Reader self-test did not return the selected module proof')
        checks.append(dict(reader=name, status='inspect_pass', sha256=layout['sha256']))
    return dict(status='self_test_pass', frozen=paths['frozen'], checks=checks,
                policy=SUPPORTED[config['sha256']], no_game_process_opened=True)


def write_json(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    data = json.dumps(value, ensure_ascii=False, indent=2).encode('utf-8')
    if len(data) > 16384:
        raise ValueError('Entry report exceeds 16KiB')
    temp = path.with_suffix(path.suffix + '.tmp-' + str(os.getpid()))
    temp.write_bytes(data)
    os.replace(temp, path)


def inherited_output():
    """Use UTF-8 for this process's standard pipes, including windowed children."""
    if os.name != 'nt':
        return
    k = C.WinDLL('kernel32', use_last_error=True)
    k.SetErrorMode.argtypes, k.SetErrorMode.restype = [W.UINT], W.UINT
    k.SetErrorMode(0x8003)  # suppress child-loader dialogs; never create a console
    k.GetStdHandle.argtypes, k.GetStdHandle.restype = [W.DWORD], W.HANDLE
    k.GetFileType.argtypes, k.GetFileType.restype = [W.HANDLE], W.DWORD
    k.GetCurrentProcess.restype = W.HANDLE
    k.DuplicateHandle.argtypes = [W.HANDLE, W.HANDLE, W.HANDLE, C.POINTER(W.HANDLE), W.DWORD, W.BOOL, W.DWORD]
    k.DuplicateHandle.restype = W.BOOL
    k.CloseHandle.argtypes = [W.HANDLE]
    import msvcrt
    for attribute, number in (('stdout', -11), ('stderr', -12)):
        stream = getattr(sys, attribute)
        if stream is not None:
            # Frozen bootloaders can create CP936 streams despite PYTHONUTF8.
            # Only configure this process's existing stdout/stderr; leave
            # injected file-like objects without reconfigure untouched.
            reconfigure = getattr(stream, 'reconfigure', None)
            if callable(reconfigure):
                reconfigure(encoding='utf-8', errors='backslashreplace', line_buffering=True)
            continue
        handle = k.GetStdHandle(number & 0xffffffff)
        if not handle or handle == C.c_void_p(-1).value or k.GetFileType(handle) not in (1, 3):
            continue
        duplicate = W.HANDLE()
        owner = k.GetCurrentProcess()
        if k.DuplicateHandle(owner, handle, owner, C.byref(duplicate), 0, False, 2):
            try:
                fd = msvcrt.open_osfhandle(duplicate.value, os.O_WRONLY | os.O_BINARY)
            except BaseException:
                k.CloseHandle(duplicate)
                raise
            setattr(sys, attribute, os.fdopen(fd, 'w', encoding='utf-8', errors='backslashreplace', buffering=1))


def main(arguments=None):
    inherited_output()
    args = list(sys.argv[1:] if arguments is None else arguments)
    if args and not args[0].startswith('-'):
        try:
            return invoke(route_target(args[0], runtime_paths()), args[1:])
        except Exception as error:
            if sys.stderr is not None:
                print(json.dumps(dict(status='reader_rejected', error_type=type(error).__name__, detail=str(error)[:1500]), ensure_ascii=False), file=sys.stderr)
            return 2
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--game-root', type=Path)
    parser.add_argument('--nm', type=Path, help='Development .py only')
    parser.add_argument('--deps', type=Path, help='Development .py only')
    mode = parser.add_mutually_exclusive_group()
    mode.add_argument('--stop', action='store_true')
    mode.add_argument('--probe', action='store_true')
    mode.add_argument('--self-test', action='store_true')
    options = parser.parse_args(args)
    paths = None
    try:
        paths = runtime_paths(options.game_root, options.nm, options.deps)
        if options.stop:
            load_script(companion(paths, 'watch-client-scene-diagnostics.py')).request_stop(paths['captures'])
            return 0
        config = make_config(paths)
        if options.self_test:
            result = self_test(paths, config)
            write_json(paths['captures'] / 'player-self-test.json', result)
            if sys.stdout is not None:
                print(json.dumps(result, ensure_ascii=False))
            return 0
        config_file = paths['captures'] / 'player-config.json'
        write_json(config_file, config)
        return invoke(companion(paths, 'watch-client-scene-diagnostics.py'),
                      ['--config', str(config_file)] + (['--probe'] if options.probe else []))
    except Exception as error:
        result = dict(status='entry_rejected', error_type=type(error).__name__, detail=str(error)[:1500])
        if paths is not None:
            try:
                write_json(paths['captures'] / 'player-entry-error.json', result)
            except OSError as report_error:
                result['report_error'] = type(report_error).__name__
        if sys.stderr is not None:
            print(json.dumps(result, ensure_ascii=False), file=sys.stderr)
        return 2


if __name__ == '__main__':
    raise SystemExit(main())

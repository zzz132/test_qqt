"""Install local read-only diagnostics beside a pinned game, without changing it.

Uses the existing local Python/nm/deps; this is not a redistributable player
package. Does not start, stop or focus the game. Optional --start launches only
the hidden watcher. Runtime reports stay local and must not be committed.
"""
import argparse
from datetime import datetime, timezone
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import time


FILES = ('watch-client-scene-diagnostics.py', 'capture-client-scene-timing.py',
         'capture-secondary-autonomy.py', 'diagnose-client-sync.py')
SUPPORTED = {'4d9900692560d8aa45b687605d222d4bcd9bd99828417751d92c09ff7cb1301e',
             '31cf6c7cb1f35e1365a2b06c940608fd3d6f05ff62fcbd50c445d82826d501cc'}
PRODUCTS = ('QQTang-Client.exe', 'runtime/client-patched/Client.exe',
            'runtime/client-patched/qqtfeatures.pyd', 'runtime/client-patched/d3d8.dll',
            'runtime/bin/qqt-launcher-core.exe')


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def write_json(path, value):
    with path.open('x', encoding='utf-8') as output:
        output.write(json.dumps(value, ensure_ascii=False, indent=2) + '\n')


def ps_quote(value):
    return "'" + str(value).replace("'", "''") + "'"


def occupied(path):
    return path.exists() or path.is_symlink() or (hasattr(path, 'is_junction') and path.is_junction())


def shortcuts(root, pythonw, watcher, config):
    commands = ["$ErrorActionPreference = 'Stop'", "$shell = New-Object -ComObject WScript.Shell"]
    result = []
    for name, suffix in (('Start-Qqt-Diagnostics.lnk', []), ('Stop-Qqt-Diagnostics.lnk', ['--stop'])):
        path = root / name
        if occupied(path):
            raise ValueError('Refusing to replace an existing shortcut: ' + str(path))
        arguments = subprocess.list2cmdline(['-I', '-B', str(watcher), '--config', str(config), *suffix])
        commands.extend([
            '$link = $shell.CreateShortcut(' + ps_quote(path) + ')',
            '$link.TargetPath = ' + ps_quote(pythonw),
            '$link.Arguments = ' + ps_quote(arguments),
            '$link.WorkingDirectory = ' + ps_quote(watcher.parent),
            '$link.WindowStyle = 7',
            '$link.Description = ' + ps_quote('QQTang read-only scene and NPC diagnostics'),
            '$link.IconLocation = ' + ps_quote(str(root / 'QQTang-Client.exe') + ',0'),
            '$link.Save()',
        ])
        result.append(path)
    subprocess.run(['powershell.exe', '-NoProfile', '-NonInteractive', '-Command', '\n'.join(commands)],
                   check=True, capture_output=True, creationflags=subprocess.CREATE_NO_WINDOW, timeout=20)
    if not all(path.is_file() for path in result):
        raise RuntimeError('Shortcut creation did not finish')
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ('game-root', 'python', 'nm', 'deps', 'checker', 'receipt'):
        parser.add_argument('--' + name, type=Path, required=True)
    parser.add_argument('--start', action='store_true')
    args = parser.parse_args()
    if sys.platform != 'win32':
        parser.error('Windows local deployment only')
    root = args.game_root.resolve(strict=True)
    source = Path(__file__).resolve().parent
    python = args.python.resolve(strict=True)
    pythonw = python.with_name('pythonw.exe').resolve(strict=True)
    nm, deps, checker = (path.resolve(strict=True) for path in (args.nm, args.deps, args.checker))
    if not root.is_dir() or not deps.is_dir() or not all((source / name).is_file() for name in FILES):
        raise ValueError('Missing local deployment input')
    for rel in PRODUCTS:
        if not (root / rel).is_file() or not (root / rel).resolve().is_relative_to(root):
            raise ValueError('Product file missing/outside selected root: ' + rel)
    if sha(root / 'runtime/client-patched/Client.exe') != 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68':
        raise ValueError('Client is not the instruction-verified image')
    digest = sha(root / 'runtime/client-patched/qqtfeatures.pyd')
    if digest not in SUPPORTED:
        raise ValueError('Feature module needs a new reviewed binding')
    args.receipt.parent.mkdir(parents=True, exist_ok=True)
    if args.receipt.exists():
        raise ValueError('Receipt must be new')
    before = {rel: sha(root / rel) for rel in PRODUCTS}
    target = root / 'support/scene-diagnostics'
    if not target.resolve().is_relative_to(root):
        raise ValueError('Diagnostic support path resolves outside the selected installation')
    if occupied(target):
        raise ValueError('Existing diagnostics must be stopped and reviewed before updating')
    # Validate all additions before creating anything in the installed client.
    for name in ('Start-Qqt-Diagnostics.lnk', 'Stop-Qqt-Diagnostics.lnk'):
        if occupied(root / name):
            raise ValueError('Diagnostic shortcut already exists')
    target.mkdir(parents=True)
    for name in FILES:
        shutil.copy2(source / name, target / name)
        if sha(source / name) != sha(target / name):
            raise RuntimeError('Source changed during copy: ' + name)
    output = target / 'captures'
    config = dict(game_root=str(root), python=str(python), nm=str(nm), deps=str(deps),
                  scripts_dir=str(target), output_root=str(output), sha256=digest,
                  wait_seconds=1800, max_seconds=1800, max_total_bytes=256 * 1024 * 1024)
    config_path = target / 'config.json'
    write_json(config_path, config)
    links = shortcuts(root, pythonw, target / FILES[0], config_path)
    policy_run = subprocess.run([str(checker), '--client-root', str(root / 'runtime/client-patched')],
        check=True, capture_output=True, creationflags=subprocess.CREATE_NO_WINDOW, timeout=30)
    policy = json.loads(policy_run.stdout)
    if not policy.get('allowed'):
        raise RuntimeError('Original module validation did not pass')
    if before != {rel: sha(root / rel) for rel in PRODUCTS}:
        raise RuntimeError('Product files changed during deployment')
    manifest = dict(status='INSTALLED_LOCAL_READONLY_DIAGNOSTICS',
        utc=datetime.now(timezone.utc).isoformat(), root=str(root),
        scripts={name: sha(target / name) for name in FILES},
        config_sha256=sha(config_path), shortcuts=[str(path) for path in links],
        products_unchanged=before, module_policy=policy,
        dependencies=dict(python=str(python), nm=str(nm), deps=str(deps)),
        cloud_changed=False, game_started=False, game_stopped=False)
    write_json(target / 'install-manifest.json', manifest)
    if args.start:
        with (target / 'watcher-launch.log').open('xb') as log:
            child = subprocess.Popen([str(pythonw), '-I', '-B', str(target / FILES[0]),
                                      '--config', str(config_path)],
                stdin=subprocess.DEVNULL, stdout=log, stderr=subprocess.STDOUT,
                cwd=target, creationflags=subprocess.CREATE_NO_WINDOW)
        manifest['watcher_pid'] = child.pid
        manifest['watcher_started'] = False
        deadline = time.monotonic() + 8
        stable_since = None
        while time.monotonic() < deadline:
            status_path = output / 'status.json'
            if status_path.is_file():
                manifest['watcher_status'] = json.loads(status_path.read_text('utf-8-sig'))
                status = manifest['watcher_status']
                if status.get('completed') or status.get('status') not in (
                        'waiting', 'waiting_module', 'module_loaded_startup_grace',
                        'starting_collectors', 'capturing'):
                    manifest['status'] = 'INSTALLED_WATCHER_START_FAILED'
                    write_json(args.receipt, manifest)
                    raise RuntimeError('Diagnostic watcher published a terminal/error status')
                if stable_since is None:
                    stable_since = time.monotonic()
                elif time.monotonic() - stable_since >= 1 and child.poll() is None:
                    manifest['watcher_started'] = True
                    break
            if child.poll() is not None:
                manifest['status'] = 'INSTALLED_WATCHER_START_FAILED'
                write_json(args.receipt, manifest)
                raise RuntimeError('Diagnostic watcher exited before publishing status')
            time.sleep(.1)
        else:
            manifest['status'] = 'INSTALLED_WATCHER_START_TIMEOUT'
            write_json(args.receipt, manifest)
            raise RuntimeError('Diagnostic watcher did not publish startup status')
    write_json(args.receipt, manifest)
    print(json.dumps(dict(status=manifest['status'], root=str(target),
                          watcher_pid=manifest.get('watcher_pid'),
                          watcher_status=manifest.get('watcher_status')),
                     ensure_ascii=False))


if __name__ == '__main__':
    main()

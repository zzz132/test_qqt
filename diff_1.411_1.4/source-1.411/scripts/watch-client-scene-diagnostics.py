"""Local, bounded read-only diagnostics supervisor. Never launches a game.

--config FILE waits for one exact Client.exe and rotates the two reviewed
collectors. --stop only creates output_root/STOP. --probe only reports discovery.
All target-process handles are QUERY_LIMITED_INFORMATION; the existing children
own their separately reviewed read-only memory access. No focus or input APIs.
"""
import argparse
import ctypes as C
from ctypes import wintypes as W
from datetime import datetime, timezone
import hashlib
import json
import math
import os
from pathlib import Path
import subprocess
import threading
import time

SUPPORTED = {
    '4d9900692560d8aa45b687605d222d4bcd9bd99828417751d92c09ff7cb1301e': 'legacy-c9',
    '31cf6c7cb1f35e1365a2b06c940608fd3d6f05ff62fcbd50c445d82826d501cc': 'sample-driven',
}
CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
MIB, LOG_LIMIT, STATUS_RESERVE = 1024 * 1024, 64 * 1024, 64 * 1024
KINDS = {'scene': ('capture-client-scene-timing.py', 120, 16 * MIB),
         'npc': ('capture-secondary-autonomy.py', 60, 32 * MIB)}


def utc():
    return datetime.now(timezone.utc).isoformat()


def canonical(path):
    return os.path.normcase(str(Path(path).resolve()))


def atomic_replace(source, target):
    for attempt in range(4):
        try:
            os.replace(source, target)
            return
        except PermissionError:
            if attempt == 3:
                raise
            time.sleep(.01 * (attempt + 1))


def digest(path):
    if not path.is_file() or path.stat().st_size > 64 * MIB:
        raise ValueError('Missing or oversized input: ' + path.name)
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def configuration(path):
    if path.stat().st_size > 65536:
        raise ValueError('Configuration exceeds 64KiB')
    config = json.loads(path.read_text('utf-8-sig'))
    for key in ('game_root', 'python', 'nm', 'deps', 'scripts_dir', 'output_root'):
        value = Path(config[key])
        if not value.is_absolute():
            raise ValueError('Configuration path must be absolute: ' + key)
        config[key] = value.resolve()
    for key in ('wait_seconds', 'max_seconds'):
        value = config.get(key, 1800)
        if isinstance(value, bool) or not isinstance(value, (int, float)) or not math.isfinite(value) or not 0 < value <= 1800:
            raise ValueError(key + ' must be finite and in (0,1800]')
        config[key] = value
    cap = config.get('max_total_bytes', 256 * MIB)
    if isinstance(cap, bool) or not isinstance(cap, int) or not 65536 <= cap <= 256 * MIB:
        raise ValueError('max_total_bytes must be in [65536,256MiB]')
    config['max_total_bytes'] = cap
    target = config.get('target_identity')
    if target is not None:
        if not isinstance(target, dict) or set(target) != {'pid', 'created_filetime'}:
            raise ValueError('target_identity requires exactly pid and created_filetime')
        for key, bound in (('pid', 1 << 32), ('created_filetime', 1 << 64)):
            value = target[key]
            if isinstance(value, bool) or not isinstance(value, int) or not 0 < value < bound:
                raise ValueError('target_identity has invalid ' + key)
    config['client_root'] = config['game_root'] / 'runtime' / 'client-patched'
    for name in ('Client.exe', 'qqtfeatures.pyd'):
        if (config['client_root'] / name).resolve().parent != config['client_root']:
            raise ValueError('Client inputs must remain inside the exact root')
    if (not config['output_root'].is_relative_to(config['game_root']) or
            config['output_root'] == config['game_root'] or
            config['output_root'].is_relative_to(config['client_root'])):
        raise ValueError('Output must stay below game_root and outside client binaries')
    return config


def selected_clients(config, windows, expected):
    """Opt-in exact process identity; default multi-client refusal is unchanged."""
    clients = windows.discover(expected)
    target = config.get('target_identity')
    if target is None:
        return clients
    chosen = [row for row in clients if row['pid'] == target['pid']]
    if any(row['created_filetime'] != target['created_filetime'] for row in chosen):
        raise ValueError('Selected target PID creation identity differs; never switch to its replacement')
    return chosen


def check_inputs(config):
    if config['sha256'] not in SUPPORTED:
        raise ValueError('unsupported_module: only formal4d and C16 are reviewed')
    for key in ('python', 'nm'):
        if not config[key].is_file():
            raise ValueError('Missing configured executable: ' + key)
    if not config['deps'].is_dir():
        raise ValueError('Missing configured dependencies')
    for script in [v[0] for v in KINDS.values()] + ['diagnose-client-sync.py']:
        if not (config['scripts_dir'] / script).is_file():
            raise ValueError('Missing companion script: ' + script)
    if digest(config['client_root'] / 'Client.exe') != CLIENT_SHA:
        raise ValueError('integrity_rejected: Client.exe SHA256 differs')
    if digest(config['client_root'] / 'qqtfeatures.pyd') != config['sha256']:
        raise ValueError('integrity_rejected: qqtfeatures.pyd SHA256 differs')


class Windows:
    """Toolhelp lists only; no virtual-address or heap scans."""
    class ProcessEntry(C.Structure):
        _fields_ = [('size', W.DWORD), ('usage', W.DWORD), ('pid', W.DWORD),
                    ('heap', C.c_size_t), ('module', W.DWORD), ('threads', W.DWORD),
                    ('parent', W.DWORD), ('priority', W.LONG), ('flags', W.DWORD),
                    ('exe', W.WCHAR * 260)]

    class ModuleEntry(C.Structure):
        _fields_ = [('size', W.DWORD), ('module', W.DWORD), ('pid', W.DWORD),
                    ('global_usage', W.DWORD), ('process_usage', W.DWORD),
                    ('base', C.c_void_p), ('bytes', W.DWORD), ('handle', W.HMODULE),
                    ('name', W.WCHAR * 256), ('path', W.WCHAR * 260)]

    def __init__(self):
        if os.name != 'nt' or C.sizeof(C.c_void_p) != 8:
            raise RuntimeError('Requires Windows x64 Python')
        self.k = C.WinDLL('kernel32', use_last_error=True)
        signatures = {
            'CreateToolhelp32Snapshot': ([W.DWORD, W.DWORD], W.HANDLE),
            'Process32FirstW': ([W.HANDLE, C.POINTER(self.ProcessEntry)], W.BOOL),
            'Process32NextW': ([W.HANDLE, C.POINTER(self.ProcessEntry)], W.BOOL),
            'Module32FirstW': ([W.HANDLE, C.POINTER(self.ModuleEntry)], W.BOOL),
            'Module32NextW': ([W.HANDLE, C.POINTER(self.ModuleEntry)], W.BOOL),
            'OpenProcess': ([W.DWORD, W.BOOL, W.DWORD], W.HANDLE),
            'QueryFullProcessImageNameW': ([W.HANDLE, W.DWORD, W.LPWSTR, C.POINTER(W.DWORD)], W.BOOL),
            'GetProcessTimes': ([W.HANDLE] + [C.POINTER(W.FILETIME)] * 4, W.BOOL),
            'GetExitCodeProcess': ([W.HANDLE, C.POINTER(W.DWORD)], W.BOOL),
            'CloseHandle': ([W.HANDLE], W.BOOL),
            'CreateMutexW': ([C.c_void_p, W.BOOL, W.LPCWSTR], W.HANDLE),
        }
        for name, (args, result) in signatures.items():
            function = getattr(self.k, name)
            function.argtypes, function.restype = args, result

    def mutex(self, root):
        name = 'Local\\QQTSceneDiagnostics-' + hashlib.sha256(canonical(root).encode('utf-8')).hexdigest()[:32]
        C.set_last_error(0)
        handle = self.k.CreateMutexW(None, False, name)
        if not handle:
            raise C.WinError(C.get_last_error())
        if C.get_last_error() == 183:
            self.k.CloseHandle(handle)
            return None
        return handle

    def entries(self, pid=None):
        handle = self.k.CreateToolhelp32Snapshot(2 if pid is None else 0x18, pid or 0)
        if handle == C.c_void_p(-1).value:
            raise C.WinError(C.get_last_error())
        entry = self.ProcessEntry() if pid is None else self.ModuleEntry()
        entry.size = C.sizeof(entry)
        first, next_ = (('Process32FirstW', 'Process32NextW') if pid is None else
                        ('Module32FirstW', 'Module32NextW'))
        try:
            ok = getattr(self.k, first)(handle, C.byref(entry))
            for _ in range(16384 if pid is None else 1024):
                if not ok:
                    if C.get_last_error() != 18:
                        raise C.WinError(C.get_last_error())
                    return
                yield (entry.pid, entry.exe) if pid is None else (entry.name, entry.path)
                ok = getattr(self.k, next_)(handle, C.byref(entry))
            raise RuntimeError('Toolhelp enumeration bound exceeded')
        finally:
            self.k.CloseHandle(handle)

    def pin(self, pid, expected):
        handle = self.k.OpenProcess(0x1000, False, pid)  # QUERY_LIMITED_INFORMATION only
        if not handle:
            raise C.WinError(C.get_last_error())
        try:
            path, size = C.create_unicode_buffer(32768), W.DWORD(32768)
            if not self.k.QueryFullProcessImageNameW(handle, 0, path, C.byref(size)):
                raise C.WinError(C.get_last_error())
            if canonical(path.value) != canonical(expected):
                self.k.CloseHandle(handle)
                return None
            times = [W.FILETIME() for _ in range(4)]
            if not self.k.GetProcessTimes(handle, *[C.byref(v) for v in times]):
                raise C.WinError(C.get_last_error())
            created = (times[0].dwHighDateTime << 32) | times[0].dwLowDateTime
            return dict(handle=handle, pid=pid, created_filetime=created)
        except BaseException:
            self.k.CloseHandle(handle)
            raise

    def discover(self, expected):
        clients = []
        for pid, name in self.entries():
            if name.lower() != 'client.exe':
                continue
            try:
                pin = self.pin(pid, expected)
            except OSError as error:
                if error.winerror in (87, 1168):  # exited between list and query
                    continue
                raise
            if pin:
                clients.append({key: pin[key] for key in ('pid', 'created_filetime')})
                self.k.CloseHandle(pin['handle'])
        return clients

    def alive(self, pin):
        code = W.DWORD()
        return bool(self.k.GetExitCodeProcess(pin['handle'], C.byref(code)) and code.value == 259)

    def module_ready(self, pin, expected):
        matches = [path for name, path in self.entries(pin['pid']) if name.lower() == 'qqtfeatures.pyd']
        if not matches:
            return False
        if len(matches) != 1 or canonical(matches[0]) != canonical(expected):
            raise ValueError('integrity_rejected: loaded module path differs')
        return True


def disk_bytes(root):
    total, count = 0, 0
    def fail(error):
        raise error
    for directory, dirs, files in os.walk(root, followlinks=False, onerror=fail):
        for name in dirs + files:
            path = Path(directory) / name
            if path.is_symlink() or (hasattr(path, 'is_junction') and path.is_junction()):
                raise ValueError('Output directory contains a link or junction')
            count += 1
            if count > 4096:
                raise ValueError('Output directory entry bound exceeded')
        total += sum((Path(directory) / name).stat().st_size for name in files)
    return total


def capture_state(path, pin, sha, kind, prior=None):
    """Bounded file evidence, not a claim inferred from a live child PID."""
    if not path.exists():
        return dict(verified=False, progress=False, end=None)
    with path.open('rb') as stream:
        head = b'' if prior and prior['verified'] and prior['progress'] else stream.read(128 * 1024)
        stream.seek(max(0, path.stat().st_size - 8192))
        tail = stream.read(8192)
    rows = []
    for line in head.splitlines():
        try:
            rows.append(json.loads(line))
        except (ValueError, UnicodeError):
            break  # the live writer may not have completed its final line
    if not rows and not head and prior and prior['verified'] and prior['progress']:
        rows = None
    elif not rows:
        return dict(verified=False, progress=False, end=None)
    first = rows[0] if rows else None
    schema = 'qqt-client-scene-timing-v1' if kind == 'scene' else 'qqt-secondary-autonomy-v1'
    if first is not None and (not isinstance(first, dict) or first.get('schema') != schema or
            first.get('event') != 'start' or first.get('pid') != pin['pid'] or
            first.get('process_created_filetime') != pin['created_filetime'] or
            first.get('layout', {}).get('sha256') != sha or
            (kind == 'npc' and first.get('policy') != SUPPORTED[sha])):
        raise ValueError('Collector start identity/policy differs from pinned process')
    end = None
    for line in tail.splitlines():
        try:
            row = json.loads(line)
            if row.get('event') == 'end':
                end = row
        except (ValueError, UnicodeError):
            pass
    progress = rows is None or any(row.get('event') in ('sample', 'record', 'header') for row in rows[1:])
    return dict(verified=True, progress=progress, end=end)


def command(config, pin, kind, output, stop, seconds):
    script, _, cap = KINDS[kind]
    args = [str(config['python']), str(config['scripts_dir'] / script),
            '--pid', str(pin['pid']), '--created-filetime', str(pin['created_filetime']),
            '--client-root', str(config['client_root']), '--sha256', config['sha256'],
            '--nm', str(config['nm']), '--output', str(output), '--seconds', str(seconds),
            '--interval', '.025', '--stop-file', str(stop)]
    if kind == 'scene':
        args += ['--deps', str(config['deps'])]
    else:
        args += ['--context', '--target-context', '--policy', SUPPORTED[config['sha256']],
                 '--max-bytes', str(cap)]
    return args


class Child:
    def __init__(self, config, pin, kind, output, stop, seconds):
        self.kind, self.output = kind, output
        self.log = output.with_suffix('.log')
        self.maximum = KINDS[kind][2]
        self.started, self.log_written, self.tail = time.monotonic(), 0, b''
        self.state = dict(verified=False, progress=False, end=None)
        env = dict(os.environ, PYTHONPATH=str(config['deps']), PYTHONUTF8='1', PYTHONDONTWRITEBYTECODE='1')
        self.process = subprocess.Popen(command(config, pin, kind, output, stop, seconds),
            cwd=config['scripts_dir'], env=env, stdin=subprocess.DEVNULL,
            stdout=subprocess.PIPE, stderr=subprocess.STDOUT,
            creationflags=subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS)
        self.thread = threading.Thread(target=self.drain, daemon=True)
        self.thread.start()

    def drain(self):
        with self.log.open('xb') as out:
            while True:
                data = self.process.stdout.read(4096)
                if not data:
                    break
                self.tail = (self.tail + data)[-4096:]
                keep = data[:max(0, LOG_LIMIT - self.log_written)]
                out.write(keep)
                out.flush()
                self.log_written += len(keep)

    def reservation(self):
        written = self.output.stat().st_size if self.output.exists() else 0
        if written > self.maximum:
            raise RuntimeError('Collector exceeded its output bound')
        return self.maximum - written + LOG_LIMIT - self.log_written


class Watcher:
    def __init__(self, config, windows):
        self.config, self.windows = config, windows
        self.root, self.pin = config['output_root'], None
        self.children, self.counts = {}, dict.fromkeys(KINDS, 0)
        self.state = dict(schema='qqt-scene-diagnostics-watcher-v1', status='waiting',
                          sha256=config['sha256'], policy=SUPPORTED.get(config['sha256']),
                          no_game_writes=True, segments=dict(self.counts))
        if config.get('target_identity') is not None:
            self.state['requested_target'] = dict(config['target_identity'])

    def status(self, value, **extra):
        self.state.update(status=value, utc=utc(), **extra)
        self.state['segments'] = dict(self.counts)
        self.state['collectors'] = {kind: dict(pid=job.process.pid,
            output=str(job.output), verified=job.state['verified'],
            progress=job.state['progress'], returncode=job.process.poll(),
            end_reason=(job.state['end'] or {}).get('reason')) for kind, job in self.children.items()}
        data = json.dumps(self.state, ensure_ascii=False, indent=2).encode('utf-8')
        if len(data) > 16384:
            raise RuntimeError('Watcher status exceeded its bound')
        temp = self.root / 'status.json.tmp'
        temp.write_bytes(data)
        atomic_replace(temp, self.root / 'status.json')

    def stop_children(self):
        # STOP only controls the two held Popen objects. Never enumerate/kill games.
        errors = []
        try:
            request_stop(self.root)
        except Exception as error:
            errors.append('stop_marker: ' + str(error)[:600])
        deadline = time.monotonic() + 5
        for job in self.children.values():
            try:
                try:
                    job.process.wait(timeout=max(.01, deadline - time.monotonic()))
                except subprocess.TimeoutExpired:
                    job.process.terminate()
                    try:
                        job.process.wait(timeout=2)
                    except subprocess.TimeoutExpired:
                        job.process.kill()  # still only this owned child handle
                        job.process.wait(timeout=2)
                job.thread.join(timeout=1)
                if self.pin:
                    job.state = capture_state(job.output, self.pin, self.config['sha256'], job.kind, job.state)
            except Exception as error:
                errors.append(job.kind + ': ' + str(error)[:600])
        return errors

    def run(self):
        self.root.mkdir(parents=True, exist_ok=True)
        stop = self.root / 'STOP'
        begin, capture_begin, ready_since, run_root = time.monotonic(), None, None, None
        expected = self.config['client_root'] / 'Client.exe'
        reason, failed = 'stopped', False
        try:
            self.status('waiting')
            check_inputs(self.config)
            next_discovery = 0
            while True:
                now = time.monotonic()
                if stop.exists():
                    reason = 'operator_stopped'
                    break
                if now >= next_discovery:
                    clients = selected_clients(self.config, self.windows, expected)
                    next_discovery = now + 1
                    if len(clients) > 1:
                        reason, failed = 'multiple_clients', True
                        break
                    if self.pin is None and clients:
                        found = clients[0]
                        pin = self.windows.pin(found['pid'], expected)
                        if pin:
                            if pin['created_filetime'] != found['created_filetime']:
                                self.windows.k.CloseHandle(pin['handle'])
                                raise ValueError('PID creation identity changed during discovery')
                            self.pin = pin
                            self.state['binding'] = {key: pin[key] for key in ('pid', 'created_filetime')}
                if self.pin is None:
                    if now - begin >= self.config['wait_seconds']:
                        reason = 'wait_timeout'
                        break
                    self.status('waiting')
                elif not self.windows.alive(self.pin):
                    reason = 'client_exited'
                    break
                elif capture_begin is None:
                    if now - begin >= self.config['wait_seconds']:
                        reason = 'module_wait_timeout'
                        break
                    if not self.windows.module_ready(self.pin, self.config['client_root'] / 'qqtfeatures.pyd'):
                        ready_since = None
                        self.status('waiting_module')
                    elif ready_since is None:
                        ready_since = now
                        self.status('module_loaded_startup_grace')
                    elif now - ready_since >= 2:
                        check_inputs(self.config)
                        capture_begin = now
                        run_root = self.root / ('run-' + datetime.now(timezone.utc).strftime('%Y%m%dT%H%M%S') + '-' + str(os.getpid()))
                        run_root.mkdir(exist_ok=False)
                else:
                    if now - capture_begin >= self.config['max_seconds']:
                        reason = 'max_seconds_reached'
                        break
                    for kind, job in list(self.children.items()):
                        result = job.process.poll()
                        job.state = capture_state(job.output, self.pin, self.config['sha256'], kind, job.state)
                        if result is not None:
                            job.thread.join(timeout=1)
                            end = job.state['end']
                            if result != 0 or not job.state['verified'] or not end or end.get('reason') not in ('duration_reached', 'output_byte_limit', 'output_record_limit'):
                                detail = job.tail.decode('utf-8', errors='replace')[-1500:]
                                raise RuntimeError(f'{kind} collector rejected/exited: code={result}, end={end}, log={detail}')
                            self.state['last_completed'] = dict(kind=kind, reason=end['reason'], output=str(job.output))
                            del self.children[kind]
                        elif not job.state['progress'] and now - job.started > 45:
                            raise RuntimeError(kind + ' collector did not produce verified data within 45s')
                    for kind in KINDS:
                        if kind in self.children:
                            continue
                        remaining = self.config['max_seconds'] - (time.monotonic() - capture_begin)
                        if remaining < 1:
                            continue
                        reserved = sum(job.reservation() for job in self.children.values())
                        if disk_bytes(self.root) + reserved + KINDS[kind][2] + LOG_LIMIT + STATUS_RESERVE > self.config['max_total_bytes']:
                            reason = 'byte_budget_reached'
                            break
                        check_inputs(self.config)
                        self.counts[kind] += 1
                        output = run_root / f'{kind}-{self.counts[kind]:04d}.jsonl'
                        self.children[kind] = Child(self.config, self.pin, kind, output, stop, min(KINDS[kind][1], remaining))
                    if reason == 'byte_budget_reached':
                        break
                    verified = len(self.children) == 2 and all(job.state['verified'] and job.state['progress'] for job in self.children.values())
                    self.status('capturing' if verified else 'starting_collectors')
                time.sleep(.25)
        except KeyboardInterrupt:
            reason = 'operator_stopped'
        except Exception as error:
            reason, failed = 'rejected', True
            self.state.update(error_type=type(error).__name__, detail=str(error)[-2200:])
        finally:
            try:
                cleanup = self.stop_children()
                if cleanup:
                    self.state['cleanup_errors'] = cleanup
                    reason, failed = 'cleanup_failed', True
            finally:
                if self.pin:
                    self.windows.k.CloseHandle(self.pin['handle'])
            self.status(reason, completed=reason != 'cleanup_failed')
        return 2 if failed else 0


def request_stop(root):
    root.mkdir(parents=True, exist_ok=True)
    stamp = time.time_ns()
    temp = root / f'STOP.tmp-{os.getpid()}-{stamp}'
    temp.write_text(str(stamp), encoding='ascii')
    atomic_replace(temp, root / 'STOP')


def retire_previous_stop(root, invocation_ns):
    """Atomically claim only the old marker; never unlink a newer STOP by name."""
    claim = root / f'.previous-stop-{os.getpid()}-{invocation_ns}'
    try:
        os.replace(root / 'STOP', claim)
    except FileNotFoundError:
        return
    try:
        text = claim.read_text('ascii')[:128]
        requested = int(text) if text.isdecimal() else 0
        if max(claim.stat().st_mtime_ns, requested) >= invocation_ns:
            request_stop(root)  # recent or concurrent requests retain stop semantics
    finally:
        claim.unlink()


def main():
    invocation_ns = time.time_ns()
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--config', required=True, type=Path)
    parser.add_argument('--stop', action='store_true')
    parser.add_argument('--probe', action='store_true')
    args = parser.parse_args()
    config = configuration(args.config.resolve(strict=True))
    if args.stop:
        request_stop(config['output_root'])
        return 0
    windows = Windows()
    if args.probe:
        check_inputs(config)
        clients = selected_clients(config, windows, config['client_root'] / 'Client.exe')
        print(json.dumps(dict(status='multiple_clients' if len(clients) > 1 else 'client_found' if clients else 'waiting', clients=clients, process_access=0x1000, no_game_writes=True)))
        return 2 if len(clients) > 1 else 0
    mutex = windows.mutex(config['game_root'])
    if mutex is None:
        return 0
    try:
        retire_previous_stop(config['output_root'], invocation_ns)
        return Watcher(config, windows).run()
    finally:
        windows.k.CloseHandle(mutex)


if __name__ == '__main__':
    raise SystemExit(main())

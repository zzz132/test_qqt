"""Hidden WinSta0 desktop wrapper and read-only desktop identity checks.

The CLI starts exactly one sibling guard.py on a fresh, randomly named
WinSta0 desktop.  It accepts only guard.py's existing arguments; it never
accepts a shell, an arbitrary executable, a user desktop name, a daemon, or a
scheduled task.  guard.py, run.py, analyze/suite scripts and product code are
not modified.

Safety invariants
-----------------
* CreateDesktopW only, in the calling process's WinSta0 window station;
* no SwitchDesktop, SetThreadDesktop, SetForegroundWindow, SendInput or global
  keyboard/mouse call is made here;
* the child is created suspended with STARTUPINFOW.lpDesktop set to
  WinSta0\\<name>, assigned to a private kill-on-close Job Object (reusing the
  audited guard job primitive), and only then resumed;
* the desktop handle is held until the child and its Job are gone; normal and
  error paths close only handles created by this module.

desktop_identity()/require_owned_desktop() are the read-only API exported for
run.py's real entry.  They use GetThreadDesktop, OpenInputDesktop and
GetUserObjectInformationW(UOI_NAME).  An environment variable or CLI flag is
never accepted as proof of isolation.
"""
from __future__ import annotations

import argparse
import ctypes
from ctypes import wintypes
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
import json
import math
import os
from pathlib import Path
import secrets
import sys
import threading
import time
from typing import Any, Callable, Sequence

import guard as _guard

DESKTOP_PREFIX = 'QQT.PeerLab.20261114.'
WINDOW_STATION = 'WinSta0'
SCENARIOS = ('passive', 'move-probe', 'move-loop', 'stop-turn')
TREE = Path(__file__).resolve().parents[2]
GUARD = Path(__file__).with_name('guard.py')

UOI_NAME = 2
DESKTOP_READOBJECTS = 0x0001
# DESKTOP_ALL_ACCESS & ~DESKTOP_SWITCHDESKTOP: no switch right is requested.
DESKTOP_SAFE_ACCESS = 0x000F00FF
ERROR_INSUFFICIENT_BUFFER = 122
ERROR_ALREADY_EXISTS = 183
WAIT_OBJECT_0 = 0x00000000
WAIT_FAILED = 0xFFFFFFFF
CLEANUP_RESERVE_SECONDS = 120.0
MAX_LOG_BYTES = 256 * 1024

user32 = (ctypes.WinDLL('user32', use_last_error=True)
          if sys.platform == 'win32' else None)
kernel32 = _guard.kernel32


class DesktopError(RuntimeError):
    pass


class DesktopRefusal(DesktopError):
    pass


def _bind_user32() -> None:
    if user32 is None:
        return
    user32.GetThreadDesktop.argtypes = [wintypes.DWORD]
    user32.GetThreadDesktop.restype = wintypes.HANDLE
    user32.GetProcessWindowStation.restype = wintypes.HANDLE
    user32.GetUserObjectInformationW.argtypes = [
        wintypes.HANDLE, ctypes.c_int, wintypes.LPVOID, wintypes.DWORD,
        ctypes.POINTER(wintypes.DWORD)]
    user32.GetUserObjectInformationW.restype = wintypes.BOOL
    user32.OpenInputDesktop.argtypes = [wintypes.DWORD, wintypes.BOOL,
                                        wintypes.DWORD]
    user32.OpenInputDesktop.restype = wintypes.HANDLE
    user32.OpenDesktopW.argtypes = [wintypes.LPCWSTR, wintypes.DWORD,
                                    wintypes.BOOL, wintypes.DWORD]
    user32.OpenDesktopW.restype = wintypes.HANDLE
    user32.CloseDesktop.argtypes = [wintypes.HANDLE]
    user32.CloseDesktop.restype = wintypes.BOOL
    user32.CreateDesktopW.argtypes = [wintypes.LPCWSTR, wintypes.LPCWSTR,
                                      wintypes.LPVOID, wintypes.DWORD,
                                      wintypes.DWORD, wintypes.LPVOID]
    user32.CreateDesktopW.restype = wintypes.HANDLE


_bind_user32()


def _win_error(prefix: str) -> str:
    code = ctypes.get_last_error()
    detail = ctypes.FormatError(code).strip() if code else 'no Win32 error'
    return '%s (WinError %s: %s)' % (prefix, code, detail)


def _query_name(handle: Any) -> tuple[str | None, str | None]:
    if not handle:
        return None, 'null object handle'
    needed = wintypes.DWORD(0)
    if not user32.GetUserObjectInformationW(
            handle, UOI_NAME, None, 0, ctypes.byref(needed)):
        error = ctypes.get_last_error()
        if error != ERROR_INSUFFICIENT_BUFFER:
            return None, _win_error('GetUserObjectInformationW(size) failed')
    size = max(int(needed.value) // ctypes.sizeof(ctypes.c_wchar) + 1, 64)
    buffer = ctypes.create_unicode_buffer(size)
    if not user32.GetUserObjectInformationW(
            handle, UOI_NAME, ctypes.cast(buffer, wintypes.LPVOID),
            size * ctypes.sizeof(ctypes.c_wchar), ctypes.byref(needed)):
        return None, _win_error('GetUserObjectInformationW(name) failed')
    return buffer.value, None


def _thread_desktop_name() -> tuple[str | None, str | None]:
    if user32 is None or kernel32 is None:
        return None, 'Windows is required'
    handle = user32.GetThreadDesktop(kernel32.GetCurrentThreadId())
    # GetThreadDesktop's handle belongs to the thread and must not be closed.
    return _query_name(handle)


def _window_station_name() -> tuple[str | None, str | None]:
    if user32 is None:
        return None, 'Windows is required'
    # GetProcessWindowStation's handle must not be closed.
    return _query_name(user32.GetProcessWindowStation())


def _input_desktop_name() -> tuple[str | None, str | None]:
    if user32 is None:
        return None, 'Windows is required'
    handle = user32.OpenInputDesktop(0, False, DESKTOP_READOBJECTS)
    if not handle:
        return None, _win_error('OpenInputDesktop(READOBJECTS) failed')
    try:
        return _query_name(handle)
    finally:
        user32.CloseDesktop(handle)


def _identity_verdict(current_name: str | None, input_name: str | None,
                      expected_name: str | None = None,
                      prefix: str = DESKTOP_PREFIX) -> dict[str, Any]:
    """Pure name comparison used by desktop_identity/require_owned_desktop."""
    reasons: list[str] = []
    if not current_name:
        reasons.append('current_desktop_unknown')
    if not input_name:
        reasons.append('input_desktop_unknown')
    owned = bool(current_name and prefix
                 and len(current_name) > len(prefix)
                 and current_name.casefold().startswith(prefix.casefold()))
    if current_name and not owned:
        reasons.append('current_desktop_is_not_this_own_prefix')
    expected = expected_name or None
    matches = None
    if expected:
        if not (expected.casefold().startswith(prefix.casefold())
                and len(expected) > len(prefix)):
            reasons.append('expected_name_is_not_this_own_prefix')
        matches = bool(current_name
                       and current_name.casefold() == expected.casefold())
        if not matches:
            reasons.append('current_desktop_does_not_match_expected_name')
    distinct = bool(current_name and input_name
                    and current_name.casefold() != input_name.casefold())
    if current_name and input_name and not distinct:
        reasons.append('current_desktop_equals_input_desktop')
    return {'current_desktop_owned': owned, 'input_distinct': distinct,
            'expected_name': expected, 'expected_name_matches': matches,
            'verified': not reasons, 'refusal_reasons': reasons}


def desktop_identity(expected_name: str | None = None,
                     prefix: str = DESKTOP_PREFIX) -> dict[str, Any]:
    """Read the actual thread/input desktop names; never trusts env or flags."""
    if user32 is None or kernel32 is None:
        return {'schema': 'qqt-peer-nopath-desktop-identity-v1',
                'current_desktop': None, 'input_desktop': None,
                'window_station': None, 'verified': False,
                'refusal_reasons': ['windows_required'], 'errors': []}
    current, current_error = _thread_desktop_name()
    station, station_error = _window_station_name()
    input_name, input_error = _input_desktop_name()
    verdict = _identity_verdict(current, input_name, expected_name, prefix)
    errors = [item for item in (current_error, station_error, input_error)
              if item]
    station_ok = bool(station and station.casefold() == WINDOW_STATION.casefold())
    if not station_ok:
        verdict['refusal_reasons'].append('window_station_is_not_winsta0')
    return {
        'schema': 'qqt-peer-nopath-desktop-identity-v1',
        'current_desktop': current, 'input_desktop': input_name,
        'window_station': station,
        'current_desktop_owned': verdict['current_desktop_owned'],
        'input_desktop_readable': input_name is not None,
        'input_distinct': verdict['input_distinct'],
        'window_station_is_winsta0': station_ok,
        'expected_name': verdict['expected_name'],
        'expected_name_matches': verdict['expected_name_matches'],
        'verified': bool(verdict['verified'] and station_ok and not errors),
        'refusal_reasons': verdict['refusal_reasons'], 'errors': errors,
    }


def require_owned_desktop(expected_name: str | None = None,
                          prefix: str = DESKTOP_PREFIX) -> dict[str, Any]:
    """Fail closed unless this thread is on this own prefixed, non-input desktop."""
    identity = desktop_identity(expected_name=expected_name, prefix=prefix)
    if not identity['verified']:
        reasons = identity['refusal_reasons'] or identity['errors'] or ['unknown']
        raise DesktopRefusal('desktop identity is not verified: %s'
                             % ', '.join(reasons))
    return identity


@dataclass
class DesktopSession:
    name: str
    prefix: str
    token: str
    window_station: str
    handle: int
    created_utc: str
    closed: bool = False

    def as_dict(self) -> dict[str, Any]:
        return {'schema': 'qqt-peer-nopath-desktop-session-v1',
                'name': self.name, 'prefix': self.prefix,
                'token': self.token, 'window_station': self.window_station,
                'handle_created': bool(self.handle), 'closed': self.closed,
                'created_utc': self.created_utc}

    def close(self) -> None:
        if self.handle and user32 is not None:
            if not user32.CloseDesktop(wintypes.HANDLE(self.handle)):
                raise DesktopError(_win_error('CloseDesktop owned handle failed'))
            self.handle = 0
        self.closed = True


def create_hidden_desktop(prefix: str = DESKTOP_PREFIX) -> DesktopSession:
    """Create one random hidden desktop in WinSta0; never switch to it."""
    if user32 is None or kernel32 is None:
        raise DesktopRefusal('Windows is required for CreateDesktopW')
    station, error = _window_station_name()
    if error or not station:
        raise DesktopRefusal('cannot read window station: %s' % (error or 'unknown'))
    if station.casefold() != WINDOW_STATION.casefold():
        raise DesktopRefusal('not on WinSta0 (actual=%r); refusing to create '
                             'a desktop in another window station' % station)
    input_name, input_error = _input_desktop_name()
    if input_error:
        raise DesktopRefusal('cannot read the input desktop: %s' % input_error)
    last_error = ''
    for _ in range(3):
        token = secrets.token_hex(8)
        name = prefix + token
        if input_name and name.casefold() == input_name.casefold():
            continue
        handle = user32.CreateDesktopW(name, None, None, 0,
                                       DESKTOP_SAFE_ACCESS, None)
        if not handle:
            last_error = _win_error('CreateDesktopW failed')
            if ctypes.get_last_error() == ERROR_ALREADY_EXISTS:
                continue
            raise DesktopError(last_error)
        session = DesktopSession(name=name, prefix=prefix, token=token,
                                 window_station=station,
                                 handle=_guard._hvalue(handle) or 0,
                                 created_utc=_guard.utc_now())
        actual, name_error = _query_name(handle)
        if name_error or not actual or actual.casefold() != name.casefold():
            session.close()
            raise DesktopError('new desktop name could not be verified: %s'
                               % (name_error or actual))
        return session
    raise DesktopError(last_error or 'could not allocate a unique desktop name')


def _desktop_exists(name: str) -> bool:
    """Read-only probe used by tests; closes its own handle."""
    if user32 is None:
        return False
    handle = user32.OpenDesktopW(name, 0, False, DESKTOP_READOBJECTS)
    if not handle:
        return False
    user32.CloseDesktop(handle)
    return True


def _emit(data: bytes, stream: Any) -> None:
    buffer = getattr(stream, 'buffer', None)
    if buffer is not None:
        buffer.write(data)
        buffer.flush()
    else:
        stream.write(data.decode('utf-8', 'replace'))
        stream.flush()


def _reader(handle: int, stream: Any, stats: dict[str, Any], relay: bool) -> None:
    try:
        while True:
            buffer = ctypes.create_string_buffer(8192)
            count = wintypes.DWORD(0)
            if not kernel32.ReadFile(wintypes.HANDLE(handle), buffer, 8192,
                                     ctypes.byref(count), None):
                break
            if count.value == 0:
                break
            data = buffer.raw[:count.value]
            stats['bytes'] += len(data)
            if relay and stats['bytes'] <= MAX_LOG_BYTES:
                _emit(data, stream)
    except Exception as error:
        stats['error'] = str(error)
    finally:
        _guard._close_handle(handle)


def _new_reader(handle: int, stream: Any, stats: dict[str, Any],
                relay: bool) -> Any:
    return threading.Thread(target=_reader,
                            args=(handle, stream, stats, relay), daemon=True)


def _safe_join(thread: Any) -> None:
    if thread is None:
        return
    try:
        if thread.ident is not None and thread.is_alive():
            thread.join(timeout=5.0)
    except Exception:
        pass


def _join_reader(thread: Any, result: dict[str, Any], key: str) -> None:
    _safe_join(thread)
    try:
        if (thread is not None and getattr(thread, 'ident', None) is not None
                and not thread.is_alive()):
            result['handles'][key] = True
    except Exception:
        pass


def run_on_desktop(session: DesktopSession, argv: Sequence[str],
                   deadline: datetime, *,
                   python: str | os.PathLike[str] | None = None,
                   cwd: Path | None = None, relay: bool = True,
                   residual_grace_seconds: float = 2.0,
                   termination_grace_seconds: float = 15.0,
                   assign_fn: Callable[[Any, int], bool] | None = None,
                   reader_factory: Callable[[int, Any, dict[str, Any], bool],
                                            Any] | None = None) -> dict[str, Any]:
    """Run one fixed Python script on *session* in a private kill-on-close Job.

    The CLI always supplies guard.py.  Tests may pass a synthetic Python script
    through this internal function; the CLI exposes no executable/shell choice.
    """
    result: dict[str, Any] = {
        'schema': 'qqt-peer-nopath-desktop-child-v1',
        'started_utc': _guard.utc_now(), 'finished_utc': None, 'ok': False,
        'python': str(python or sys.executable), 'argv': list(argv),
        'pid': None, 'exit_code': None, 'wait_ms': None,
        'forced_stop': None, 'error': None, 'traceback': None,
        'job': {'created': False, 'assigned': False, 'closed': False,
                'kill_on_job_close': True, 'active_before_close': None,
                'zero_confirmed_before_close': False},
        'handles': {'stdout_write_closed': False, 'stderr_write_closed': False,
                    'nul_closed': False, 'stdout_read_closed': False,
                    'stderr_read_closed': False, 'process_closed': False,
                    'thread_closed': False, 'job_closed': False},
        'logs': {'stdout_bytes': 0, 'stderr_bytes': 0}}
    if user32 is None or kernel32 is None:
        result['error'] = 'Windows is required'
        result['finished_utc'] = _guard.utc_now()
        return result
    if not argv:
        result['error'] = 'argv is empty'
        result['finished_utc'] = _guard.utc_now()
        return result
    python_path = Path(python or sys.executable).resolve()
    result['python'] = str(python_path)
    if not python_path.is_file():
        result['error'] = 'Python executable is missing: %s' % python_path
        result['finished_utc'] = _guard.utc_now()
        return result
    script = Path(str(argv[0])).resolve()
    if not script.is_file():
        result['error'] = 'fixed script is missing: %s' % script
        result['finished_utc'] = _guard.utc_now()
        return result
    deadline = deadline.astimezone(timezone.utc)
    if deadline <= datetime.now(timezone.utc):
        result['error'] = 'deadline already passed before launch'
        result['finished_utc'] = _guard.utc_now()
        return result
    job = None
    process = thread = 0
    stdout_write = stderr_write = nul = 0
    stdout_read = stderr_read = 0
    stdout_thread = stderr_thread = None
    stdout_stats = {'bytes': 0}
    stderr_stats = {'bytes': 0}
    forced = None
    assigned = False
    try:
        job = _guard._create_job()
        result['job'].update({'created': True,
                              'handle_value': job.get('handle_value')})
        stdout_read, stdout_write = _guard._make_pipe()
        stderr_read, stderr_write = _guard._make_pipe()
        nul = _guard._open_nul()
        startup = _guard.STARTUPINFO()
        startup.cb = ctypes.sizeof(_guard.STARTUPINFO)
        startup.dwFlags = _guard.STARTF_USESTDHANDLES
        desktop_buffer = ctypes.create_unicode_buffer(
            '%s\\%s' % (session.window_station, session.name))
        startup.lpDesktop = ctypes.cast(desktop_buffer, wintypes.LPWSTR)
        startup.hStdInput = wintypes.HANDLE(nul)
        startup.hStdOutput = wintypes.HANDLE(stdout_write)
        startup.hStdError = wintypes.HANDLE(stderr_write)
        command = _guard_list2cmdline(
            [str(python_path), '-B', '-X', 'utf8', str(script)]
            + [str(item) for item in argv[1:]])
        command_buffer = ctypes.create_unicode_buffer(command)
        process_info = _guard.PROCESS_INFORMATION()
        hints = {'QQT_PEERLAB_DESKTOP_NAME': session.name,
                 'QQT_PEERLAB_DESKTOP_PREFIX': session.prefix}
        previous = {key: os.environ.get(key) for key in hints}
        os.environ.update(hints)
        try:
            created = kernel32.CreateProcessW(
                str(python_path), command_buffer, None, None, True,
                _guard.CREATE_SUSPENDED | _guard.CREATE_NO_WINDOW
                | _guard.BELOW_NORMAL_PRIORITY_CLASS,
                None, str(cwd or TREE), ctypes.byref(startup),
                ctypes.byref(process_info))
        finally:
            for key, value in previous.items():
                if value is None:
                    os.environ.pop(key, None)
                else:
                    os.environ[key] = value
        if not created:
            result['error'] = _win_error('CreateProcessW failed')
            return result
        process = _guard._hvalue(process_info.hProcess) or 0
        thread = _guard._hvalue(process_info.hThread) or 0
        result['pid'] = int(process_info.dwProcessId)
        result['job']['child_created'] = True
        for name, value in (('stdout_write_closed', stdout_write),
                            ('stderr_write_closed', stderr_write),
                            ('nul_closed', nul)):
            _guard._close_handle(value)
            result['handles'][name] = True
        stdout_write = stderr_write = nul = 0
        factory = reader_factory or _new_reader
        stdout_thread = factory(stdout_read, sys.stdout, stdout_stats, relay)
        stdout_thread.start()
        # The reader thread owns stdout_read only after start() returned.
        stdout_read = 0
        stderr_thread = factory(stderr_read, sys.stderr, stderr_stats, relay)
        stderr_thread.start()
        stderr_read = 0
        assign_ok = (assign_fn(job, process) if assign_fn
                     else bool(kernel32.AssignProcessToJobObject(
                         wintypes.HANDLE(job['handle']),
                         wintypes.HANDLE(process))))
        if not assign_ok:
            forced = {'reason': 'assign_failed', 'utc': _guard.utc_now(),
                      'detail': 'AssignProcessToJobObject returned false'}
            result['forced_stop'] = forced
            result['error'] = forced['detail'] + '; suspended child terminated'
            kernel32.TerminateProcess(wintypes.HANDLE(process), 1)
            kernel32.WaitForSingleObject(wintypes.HANDLE(process), 5000)
            return result
        assigned = True
        result['job']['assigned'] = True
        if kernel32.ResumeThread(wintypes.HANDLE(thread)) == 0xFFFFFFFF:
            forced = {'reason': 'resume_failed', 'utc': _guard.utc_now(),
                      'detail': _win_error('ResumeThread failed')}
            result['forced_stop'] = forced
            result['error'] = forced['detail'] + '; suspended child terminated'
            kernel32.TerminateProcess(wintypes.HANDLE(process), 1)
            kernel32.WaitForSingleObject(wintypes.HANDLE(process), 5000)
            return result
        start = time.monotonic()
        while True:
            wait = kernel32.WaitForSingleObject(wintypes.HANDLE(process), 200)
            if wait == WAIT_OBJECT_0:
                break
            if wait == WAIT_FAILED:
                forced = {'reason': 'wait_failed', 'utc': _guard.utc_now(),
                          'detail': _win_error('WaitForSingleObject failed')}
                break
            if datetime.now(timezone.utc) >= deadline:
                forced = {'reason': 'absolute_deadline', 'utc': _guard.utc_now(),
                          'detail': 'wrapper deadline reached'}
                break
        result['wait_ms'] = int((time.monotonic() - start) * 1000)
        if forced:
            result['forced_stop'] = forced
            kernel32.TerminateJobObject(wintypes.HANDLE(job['handle']), 1)
            kernel32.WaitForSingleObject(wintypes.HANDLE(process), 10000)
        code = wintypes.DWORD()
        result['exit_code'] = (int(code.value)
                               if kernel32.GetExitCodeProcess(
                                   wintypes.HANDLE(process), ctypes.byref(code))
                               else None)
        active = _guard._query_active(job)
        result['job']['active_processes_at_child_exit'] = active
        if active > 0 and forced is None:
            active, _ = _guard._wait_active_zero(job, residual_grace_seconds)
            if active > 0:
                result['forced_stop'] = {
                    'reason': 'residual_after_child', 'utc': _guard.utc_now(),
                    'detail': 'child exited but %d job process(es) remained' % active}
        if active > 0:
            kernel32.TerminateJobObject(wintypes.HANDLE(job['handle']), 1)
            active, zero = _guard._wait_active_zero(job, termination_grace_seconds)
            result['job']['active_after_terminate'] = active
            result['job']['zero_after_terminate'] = zero
        result['job']['active_before_close'] = active
        result['job']['zero_confirmed_before_close'] = active == 0
        _guard._close_handle(job['handle'])
        result['job']['closed'] = True
        result['handles']['job_closed'] = True
        job = None
        result['logs'] = {'stdout_bytes': stdout_stats['bytes'],
                          'stderr_bytes': stderr_stats['bytes']}
        if stderr_stats.get('error'):
            result['logs']['stderr_error'] = stderr_stats['error']
        result['ok'] = (result['exit_code'] == 0
                        and result['forced_stop'] is None
                        and result['job']['zero_confirmed_before_close']
                        and result['error'] is None)
        return result
    except Exception as error:
        result['error'] = str(error)
        import traceback
        result['traceback'] = traceback.format_exc()
        if process and not assigned and result.get('forced_stop') is None:
            result['forced_stop'] = {
                'reason': 'pre_assign_exception', 'utc': _guard.utc_now(),
                'detail': 'exception before job assignment: %s' % error}
        return result
    finally:
        for name, value in (('stdout_write_closed', stdout_write),
                            ('stderr_write_closed', stderr_write),
                            ('nul_closed', nul)):
            if value:
                _guard._close_handle(value)
                result['handles'][name] = True
        for name, value in (('stdout_read_closed', stdout_read),
                            ('stderr_read_closed', stderr_read)):
            if value:
                _guard._close_handle(value)
                result['handles'][name] = True
        if process:
            if assigned and job is not None:
                kernel32.TerminateJobObject(wintypes.HANDLE(job['handle']), 1)
            wait = kernel32.WaitForSingleObject(wintypes.HANDLE(process), 5000)
            if wait != WAIT_OBJECT_0:
                kernel32.TerminateProcess(wintypes.HANDLE(process), 1)
                wait = kernel32.WaitForSingleObject(
                    wintypes.HANDLE(process), 5000)
            if assigned:
                result['job']['assigned_child_wait_result'] = wait
            else:
                result['job']['unassigned_child_wait_result'] = wait
                result['job']['unassigned_child_terminated'] = (
                    wait == WAIT_OBJECT_0)
            _guard._close_handle(process)
            result['handles']['process_closed'] = True
        if thread:
            _guard._close_handle(thread)
            result['handles']['thread_closed'] = True
        if job is not None:
            _guard._close_handle(job['handle'])
            result['job']['closed'] = True
            result['handles']['job_closed'] = True
        _join_reader(stdout_thread, result, 'stdout_read_closed')
        _join_reader(stderr_thread, result, 'stderr_read_closed')
        result['finished_utc'] = _guard.utc_now()


def _guard_list2cmdline(argv: Sequence[str]) -> str:
    if os.name != 'nt':
        return ' '.join(argv)
    import subprocess
    return subprocess.list2cmdline(list(argv))


def run_guard_on_desktop(guard_args: Sequence[str], deadline: datetime, *,
                         python: str | os.PathLike[str] | None = None,
                         guard: str | os.PathLike[str] | None = None,
                         relay: bool = True) -> dict[str, Any]:
    """Create the hidden desktop and run the fixed sibling guard.py on it."""
    guard_path = Path(guard or GUARD).resolve()
    session = create_hidden_desktop()
    result: dict[str, Any] = {
        'schema': 'qqt-peer-nopath-desktop-wrapper-v1',
        'started_utc': _guard.utc_now(), 'finished_utc': None,
        'status': 'failed', 'ok': False, 'desktop': session.as_dict(),
        'parent_identity': desktop_identity(), 'child': None, 'error': None,
        'limitations': [
            'This wrapper proves desktop selection and containment only; it is not gameplay acceptance.',
            'The guard must still back up/restore lab files; a hard-killed parent cannot run that restore.',
            'The environment hint QQT_PEERLAB_DESKTOP_NAME is advisory; run.py must call require_owned_desktop().',
            'No SwitchDesktop, SetThreadDesktop, SetForegroundWindow, SendInput, global input or daemon is used.',
        ]}
    try:
        child = run_on_desktop(
            session, [str(guard_path)] + [str(item) for item in guard_args],
            deadline, python=python, relay=relay)
        result['child'] = child
        result['ok'] = bool(child.get('ok'))
        result['status'] = 'passed' if result['ok'] else 'failed'
        if not result['ok']:
            result['error'] = child.get('error') or child.get('forced_stop')
        return result
    finally:
        session.close()
        result['desktop'] = session.as_dict()
        result['finished_utc'] = _guard.utc_now()


def _seconds_text(value: float) -> str:
    if float(value).is_integer():
        return str(int(value))
    return ('%.3f' % value).rstrip('0').rstrip('.')


def _probe_ms(args: argparse.Namespace) -> int | None:
    """Optional QA virtual-input TTL override; refused before any child launch."""
    value = getattr(args, 'probe_ms', None)
    if value is None:
        return None
    if not getattr(args, 'qa_virtual_input', False):
        raise DesktopRefusal('--probe-ms requires explicit --qa-virtual-input')
    if not 50 <= int(value) <= 1000:
        raise DesktopRefusal('--probe-ms must stay in 50..1000')
    return int(value)


def _guard_argv(args: argparse.Namespace) -> list[str]:
    argv = ['--variant', args.variant, '--fps', str(args.fps),
            '--seconds', _seconds_text(float(args.seconds)),
            '--scenario', args.scenario,
            '--deadline-utc', args.deadline_utc, '--output', str(args.output)]
    if args.timeout is not None:
        argv += ['--timeout', _seconds_text(float(args.timeout))]
    if args.guard_dir is not None:
        argv += ['--guard-dir', str(args.guard_dir)]
    if args.module_dir is not None:
        argv += ['--module-dir', str(args.module_dir)]
    if args.candidate_manifest is not None:
        argv += ['--candidate-manifest', str(args.candidate_manifest)]
    qa_manifest = getattr(args, 'qa_renderer_manifest', None)
    if qa_manifest is not None:
        # Optional Root QA-only renderer admission; forwarded verbatim so
        # guard.py performs the admission parse and desktop gate itself.
        argv += ['--qa-renderer-manifest', str(qa_manifest)]
    if getattr(args, 'qa_virtual_input', False):
        # Explicit QA-only virtual direction source; forwarded verbatim so the
        # child run.py re-checks the admission kind, desktop and scenario.
        argv += ['--qa-virtual-input']
    probe_ms = _probe_ms(args)
    if probe_ms is not None:
        # Only an explicit --probe-ms is forwarded.  Omitting it keeps the old
        # argv byte-identical, so run.py still applies its own default (300).
        argv += ['--probe-ms', str(probe_ms)]
    return argv


def _deadline(args: argparse.Namespace) -> datetime:
    seconds = float(args.seconds)
    if not math.isfinite(seconds) or not 30 <= seconds <= 120:
        raise DesktopRefusal('--seconds must stay in 30..120')
    try:
        deadline = _guard.parse_utc(args.deadline_utc)
    except Exception as error:
        raise DesktopRefusal('--deadline-utc is invalid: %s' % error) from error
    timeout = (float(args.timeout) if args.timeout is not None
               else seconds + 180.0)
    if not math.isfinite(timeout) or not 180 <= timeout <= 900:
        raise DesktopRefusal('--timeout must stay in 180..900 seconds')
    if timeout < seconds + 60:
        raise DesktopRefusal('--timeout must leave at least 60 seconds beyond --seconds')
    remaining = (deadline - datetime.now(timezone.utc)).total_seconds()
    if remaining < seconds + 120:
        raise DesktopRefusal('deadline is too close: %.1f s remaining for a %.1f s case'
                             % (remaining, seconds))
    if remaining < timeout + CLEANUP_RESERVE_SECONDS:
        raise DesktopRefusal('deadline leaves less than the %.0f s cleanup reserve: '
                             '%.1f s remaining, %.1f s timeout'
                             % (CLEANUP_RESERVE_SECONDS, remaining, timeout))
    return deadline


def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description='Run one peer-nopath-live guard.py on a fresh hidden WinSta0 desktop.')
    parser.add_argument('--variant', choices=('baseline', 'candidate'), required=True)
    parser.add_argument('--fps', type=int, choices=(64, 128, 256), required=True)
    parser.add_argument('--seconds', type=float, required=True,
                        help='capture window, 30..120 seconds')
    parser.add_argument('--scenario', choices=SCENARIOS, required=True)
    parser.add_argument('--deadline-utc', required=True)
    parser.add_argument('--timeout', type=float,
                        help='guard wall-clock limit (180..900; default seconds+180)')
    parser.add_argument('--output', type=Path, required=True,
                        help='fresh run.py output directory under this task audit')
    parser.add_argument('--guard-dir', type=Path)
    parser.add_argument('--module-dir', type=Path)
    parser.add_argument('--candidate-manifest', type=Path)
    parser.add_argument('--qa-renderer-manifest', type=Path,
                        help='optional Root QA-only renderer admission; '
                             'private-desktop exploration, never formal')
    parser.add_argument('--qa-virtual-input', action='store_true',
                        help='explicit QA-only private direction input '
                             '(private-input pyd only; never product input)')
    parser.add_argument('--probe-ms', type=int, default=None,
                        help='optional QA virtual-input hold/TTL in ms '
                             '(50..1000; requires --qa-virtual-input; omitted '
                             'keeps the run.py default of 300)')
    return parser


def main(argv: Sequence[str] | None = None) -> int:
    args = _parser().parse_args(argv)
    try:
        # Validate the optional QA probe override before any desktop/process
        # creation; the child still re-validates it in guard.py and run.py.
        _probe_ms(args)
        deadline = _deadline(args)
        result = run_guard_on_desktop(_guard_argv(args), deadline, relay=True)
        payload = {'status': 'passed' if result.get('ok') else 'failed',
                   'desktop': result.get('desktop'),
                   'parent_identity': result.get('parent_identity'),
                   'child': result.get('child'), 'error': result.get('error')}
        print('DESKTOP_WRAPPER_JSON ' + json.dumps(payload, ensure_ascii=False,
                                                   sort_keys=True))
        return 0 if result.get('ok') else 1
    except DesktopRefusal as error:
        print('peer-nopath-live desktop: refused: %s' % error, file=sys.stderr)
        print('DESKTOP_WRAPPER_JSON ' + json.dumps(
            {'status': 'refused', 'error': str(error)}, ensure_ascii=False,
            sort_keys=True))
        return 2
    except Exception as error:
        print('peer-nopath-live desktop: failed: %s' % error, file=sys.stderr)
        print('DESKTOP_WRAPPER_JSON ' + json.dumps(
            {'status': 'failed', 'error': str(error)}, ensure_ascii=False,
            sort_keys=True))
        return 1


if __name__ == '__main__':
    sys.exit(main())

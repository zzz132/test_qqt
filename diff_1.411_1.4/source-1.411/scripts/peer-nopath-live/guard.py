"""Single-case Windows Job Object guard for peer-nopath-live run.py.

This file is a containment wrapper, not a game driver.  It starts exactly one
sibling run.py case inside a non-breakaway Job Object:

  * CreateProcessW with CREATE_SUSPENDED | CREATE_NO_WINDOW |
    BELOW_NORMAL_PRIORITY_CLASS;
  * AssignProcessToJobObject before ResumeThread, with
    JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
  * if assignment or resume fails, the just-created suspended child is
    terminated and the guard fails closed;
  * the child and every descendant are supervised against an explicit UTC
    deadline and a wall-clock timeout;
  * after the driver exits (normally or by timeout) the guard verifies that
    the job has zero active processes before closing the job handle.

Before starting run.py the guard backs up the exact allowlisted lab files
(pyd/core, the four endpoint INIs, GameCFG.ini, the two role configs and the
isolated UI fixture) under a fresh audit directory.  After the job is drained
and closed it verifies and restores every backup, removing only exact files
that did not exist before the case.  The driver's summary.json is read but
never rewritten; a killed or failed driver remains failed.

The CLI accepts only variant/fps/seconds/scenario/deadline/output and, for a
candidate, the Root manifest plus module directory.  It builds an argv list for
the sibling run.py; it never constructs a shell command, never launches a test
client itself, and never terminates or reassigns a pre-existing process.

Synthetic, no-GUI process-tree tests live in guard_test.py.  They exercise the
job helper and refusal paths only; they are not a real game cleanup or
gameplay acceptance.
"""
from __future__ import annotations

import argparse
import ctypes
from ctypes import wintypes
from dataclasses import dataclass
from datetime import datetime, timedelta, timezone
import hashlib
import json
import math
import os
from pathlib import Path
import subprocess
import sys
import threading
import time
import traceback
from typing import Any, Callable, Mapping, Sequence

TREE = Path(__file__).resolve().parents[2]
WORKSPACE = TREE.parent
AUDIT = WORKSPACE / 'audit'
LAB = WORKSPACE / 'native-lab'
RUN = Path(__file__).with_name('run.py')

CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
LOGIN_SHA = '02fe219011471f86d0fe810b4e4db47a67d9104f96e5780e7317552f766917e0'
UI_HELPER_SHA = '03f135f9994b3b075753b85e2942a5391c26a34702436d5a92219e66a52328ab'
BASELINE_PYD_SHA = 'af40319beb94dfb4054fdfdbb47600612d32803da0a99f1238d2e8a1b6c0bb75'
BASELINE_CORE_SHA = 'dc2cf95adf964b033972de01d7aa16711a92ac01a03f60c9b4005838d5084292'
RESTORED_PYD_SHA = 'd42ae34ccff7ee3e57c29ad44b48e671fd2786c0886a90eaba8c1d707140700c'
RESTORED_CORE_SHA = '3d8ce8e1f4d7feea3456a28a78efd39e8fcd15e623b783cf32b5d2270558c99d'
# Known original lab scaler, used only by the optional QA renderer readiness
# check.  It never becomes an accepted replacement source.
LAB_ORIGINAL_SCALER_SHA = ('270043b3b843a785f8721f3f797e152541cbd7a320c9168439e1d'
                           '89b1f3abcfa')
KNOWN_PAIRS = {
    (RESTORED_PYD_SHA, RESTORED_CORE_SHA): 'restored-d42-3d8ce8e1',
    (BASELINE_PYD_SHA, BASELINE_CORE_SHA): 'formal-af40319b-dc2cf95',
}

ALLOWED_FILES = (
    ('pyd', ('runtime', 'client-patched', 'qqtfeatures.pyd')),
    ('core', ('runtime', 'bin', 'qqt-launcher-core.exe')),
    ('endpoint:DirCfg.ini', ('runtime', 'client-patched', 'DirCfg.ini')),
    ('endpoint:caserver.ini', ('runtime', 'client-patched', 'caserver.ini')),
    ('endpoint:webserver.ini', ('runtime', 'client-patched', 'webserver.ini')),
    ('endpoint:p2psvrInfo.ini', ('runtime', 'client-patched', 'p2psvrInfo.ini')),
    ('gamecfg', ('runtime', 'client-patched', 'config', 'GameCFG.ini')),
    ('role-config:network.json', ('configs', 'network.json')),
    ('role-config:server-directory-local-ui.json',
     ('configs', 'server-directory-local-ui.json')),
    ('fixture', ('.qqt-isolated-ui-fixture.json',)),
)
# QA renderer pairing adds exactly two allowlisted graphics rows.  They are
# only added when an explicit Root QA admission was parsed and pinned ahead of
# the case; the normal path keeps the ten rows above unchanged.
QA_ALLOWED_FILES = (
    ('qa-scaler', ('runtime', 'client-patched', 'd3d8.dll')),
    ('qa-translator', ('runtime', 'client-patched',
                       'qqt-private-d3d8to9.dll')),
)
SCENARIOS = ('passive', 'move-probe', 'move-loop', 'stop-turn')
MAX_LOG_BYTES = 1024 * 1024
DEFAULT_TIMEOUT_MARGIN = 180.0
RESIDUAL_GRACE_SECONDS = 2.0
TERMINATION_GRACE_SECONDS = 15.0
POST_TERMINATE_WAIT_SECONDS = 10.0
PID_WAIT_SECONDS = 5.0
PIPE_JOIN_SECONDS = 5.0
# Absolute deadline must leave this much room after the supervised job stops:
# 10 s TerminateJobObject wait + two 15 s job drains + 5 s PID liveness wait
# + two 5 s pipe joins + 30 s restore/verify + 30 s safety margin.
CLEANUP_RESERVE_SECONDS = 120.0


class GuardError(RuntimeError):
    pass


class GuardRefusal(GuardError):
    pass


class LaunchWindowRefused(GuardRefusal):
    pass


def require(value: Any, message: str) -> None:
    if not value:
        raise GuardRefusal(message)


def utc_now() -> str:
    return time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())


def utc_stamp() -> str:
    return time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())


def now_utc() -> datetime:
    return datetime.now(timezone.utc)


def parse_utc(value: str) -> datetime:
    text = str(value).strip()
    if text.endswith('Z'):
        text = text[:-1] + '+00:00'
    parsed = datetime.fromisoformat(text)
    if parsed.tzinfo is None:
        parsed = parsed.replace(tzinfo=timezone.utc)
    return parsed.astimezone(timezone.utc)


def iso(value: datetime) -> str:
    return value.astimezone(timezone.utc).strftime('%Y-%m-%dT%H:%M:%SZ')


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    digest = hashlib.sha256()
    with open(path, 'rb') as stream:
        for chunk in iter(lambda: stream.read(1024 * 1024), b''):
            digest.update(chunk)
    return digest.hexdigest()


def write_json(path: Path, value: Any) -> None:
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    temp = path.with_suffix(path.suffix + '.tmp')
    temp.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n',
                    encoding='utf-8')
    os.replace(temp, path)


def read_json(path: Path) -> Any:
    return json.loads(Path(path).read_text(encoding='utf-8-sig'))


def _norm(path: Path) -> str:
    return os.path.normcase(os.path.abspath(str(path)))


@dataclass(frozen=True)
class LabPolicy:
    lab_root: Path
    tree: Path
    audit_root: Path
    client_sha: str
    login_sha: str
    ui_helper_sha: str
    known_pairs: Mapping[tuple[str, str], str]
    lab_original_scaler_sha: str = LAB_ORIGINAL_SCALER_SHA
    # Test seam mirrored after `known_pairs`: None means the fixed
    # AF/V2 native pyd rows.  A real run never overrides it.
    qa_known_pyds: Mapping[str, str] | None = None


LAB_POLICY = LabPolicy(
    lab_root=LAB,
    tree=TREE,
    audit_root=AUDIT,
    client_sha=CLIENT_SHA,
    login_sha=LOGIN_SHA,
    ui_helper_sha=UI_HELPER_SHA,
    known_pairs=KNOWN_PAIRS,
    lab_original_scaler_sha=LAB_ORIGINAL_SCALER_SHA,
    qa_known_pyds=None,
)


def qa_policy_for(policy: LabPolicy = LAB_POLICY):
    """Derive the QA policy from a lab policy (candidate stays a sibling)."""
    import qa_renderer
    return qa_renderer.qa_policy(
        policy.lab_root, client_sha=policy.client_sha,
        login_sha=policy.login_sha, ui_helper_sha=policy.ui_helper_sha,
        original_scaler_sha=policy.lab_original_scaler_sha,
        known_pyds=policy.qa_known_pyds)


# --- Win32 Job Object / process primitives ---------------------------------
if os.name == 'nt':
    kernel32 = ctypes.WinDLL('kernel32', use_last_error=True)
else:  # pragma: no cover - the real case is Windows only
    kernel32 = None

WAIT_OBJECT_0 = 0x00000000
WAIT_TIMEOUT = 0x00000102
WAIT_FAILED = 0xFFFFFFFF
CREATE_SUSPENDED = 0x00000004
CREATE_NO_WINDOW = 0x08000000
BELOW_NORMAL_PRIORITY_CLASS = 0x00004000
JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE = 0x00002000
JOB_OBJECT_BASIC_ACCOUNTING_INFORMATION = 1
JOB_OBJECT_BASIC_PROCESS_ID_LIST = 3
JOB_OBJECT_EXTENDED_LIMIT_INFORMATION = 9
STARTF_USESTDHANDLES = 0x00000100
HANDLE_FLAG_INHERIT = 0x00000001
GENERIC_READ = 0x80000000
FILE_SHARE_READ = 0x00000001
FILE_SHARE_WRITE = 0x00000002
OPEN_EXISTING = 3
PROCESS_QUERY_LIMITED_INFORMATION = 0x00001000
SYNCHRONIZE = 0x00100000
TH32CS_SNAPPROCESS = 0x00000002
INVALID_HANDLE_VALUE = ctypes.c_void_p(-1).value


class SECURITY_ATTRIBUTES(ctypes.Structure):
    _fields_ = [('nLength', wintypes.DWORD),
                ('lpSecurityDescriptor', ctypes.c_void_p),
                ('bInheritHandle', wintypes.BOOL)]


class STARTUPINFO(ctypes.Structure):
    _fields_ = [('cb', wintypes.DWORD),
                ('lpReserved', wintypes.LPWSTR),
                ('lpDesktop', wintypes.LPWSTR),
                ('lpTitle', wintypes.LPWSTR),
                ('dwX', wintypes.DWORD), ('dwY', wintypes.DWORD),
                ('dwXSize', wintypes.DWORD), ('dwYSize', wintypes.DWORD),
                ('dwXCountChars', wintypes.DWORD),
                ('dwYCountChars', wintypes.DWORD),
                ('dwFillAttribute', wintypes.DWORD),
                ('dwFlags', wintypes.DWORD),
                ('wShowWindow', wintypes.WORD),
                ('cbReserved2', wintypes.WORD),
                ('lpReserved2', ctypes.c_void_p),
                ('hStdInput', wintypes.HANDLE),
                ('hStdOutput', wintypes.HANDLE),
                ('hStdError', wintypes.HANDLE)]


class PROCESS_INFORMATION(ctypes.Structure):
    _fields_ = [('hProcess', wintypes.HANDLE),
                ('hThread', wintypes.HANDLE),
                ('dwProcessId', wintypes.DWORD),
                ('dwThreadId', wintypes.DWORD)]


class JOBOBJECT_BASIC_LIMIT_INFORMATION(ctypes.Structure):
    _fields_ = [('PerProcessUserTimeLimit', ctypes.c_int64),
                ('PerJobUserTimeLimit', ctypes.c_int64),
                ('LimitFlags', wintypes.DWORD),
                ('MinimumWorkingSetSize', ctypes.c_size_t),
                ('MaximumWorkingSetSize', ctypes.c_size_t),
                ('ActiveProcessLimit', wintypes.DWORD),
                ('Affinity', ctypes.c_size_t),
                ('PriorityClass', wintypes.DWORD),
                ('SchedulingClass', wintypes.DWORD)]


class IO_COUNTERS(ctypes.Structure):
    _fields_ = [('ReadOperationCount', ctypes.c_ulonglong),
                ('WriteOperationCount', ctypes.c_ulonglong),
                ('OtherOperationCount', ctypes.c_ulonglong),
                ('ReadTransferCount', ctypes.c_ulonglong),
                ('WriteTransferCount', ctypes.c_ulonglong),
                ('OtherTransferCount', ctypes.c_ulonglong)]


class JOBOBJECT_EXTENDED_LIMIT_INFORMATION(ctypes.Structure):
    _fields_ = [('BasicLimitInformation', JOBOBJECT_BASIC_LIMIT_INFORMATION),
                ('IoInfo', IO_COUNTERS),
                ('ProcessMemoryLimit', ctypes.c_size_t),
                ('JobMemoryLimit', ctypes.c_size_t),
                ('PeakProcessMemoryUsed', ctypes.c_size_t),
                ('PeakJobMemoryUsed', ctypes.c_size_t)]


class JOBOBJECT_BASIC_ACCOUNTING_INFORMATION(ctypes.Structure):
    _fields_ = [('TotalUserTime', ctypes.c_int64),
                ('TotalKernelTime', ctypes.c_int64),
                ('ThisPeriodTotalUserTime', ctypes.c_int64),
                ('ThisPeriodTotalKernelTime', ctypes.c_int64),
                ('TotalPageFaultCount', wintypes.DWORD),
                ('TotalProcesses', wintypes.DWORD),
                ('ActiveProcesses', wintypes.DWORD),
                ('TotalTerminatedProcesses', wintypes.DWORD)]


class JOBOBJECT_BASIC_PROCESS_ID_LIST_HEADER(ctypes.Structure):
    _fields_ = [('NumberOfAssignedProcesses', wintypes.DWORD),
                ('NumberOfProcessIdsInList', wintypes.DWORD)]


class PROCESSENTRY32W(ctypes.Structure):
    _fields_ = [('dwSize', wintypes.DWORD),
                ('cntUsage', wintypes.DWORD),
                ('th32ProcessID', wintypes.DWORD),
                ('th32DefaultHeapID', ctypes.c_size_t),
                ('th32ModuleID', wintypes.DWORD),
                ('cntThreads', wintypes.DWORD),
                ('th32ParentProcessID', wintypes.DWORD),
                ('pcPriClassBase', ctypes.c_long),
                ('dwFlags', wintypes.DWORD),
                ('szExeFile', wintypes.WCHAR * 260)]


if kernel32 is not None:
    kernel32.CreateJobObjectW.argtypes = [ctypes.c_void_p, wintypes.LPCWSTR]
    kernel32.CreateJobObjectW.restype = wintypes.HANDLE
    kernel32.SetInformationJobObject.argtypes = [
        wintypes.HANDLE, ctypes.c_int, ctypes.c_void_p, wintypes.DWORD]
    kernel32.SetInformationJobObject.restype = wintypes.BOOL
    kernel32.AssignProcessToJobObject.argtypes = [wintypes.HANDLE, wintypes.HANDLE]
    kernel32.AssignProcessToJobObject.restype = wintypes.BOOL
    kernel32.QueryInformationJobObject.argtypes = [
        wintypes.HANDLE, ctypes.c_int, ctypes.c_void_p, wintypes.DWORD,
        ctypes.POINTER(wintypes.DWORD)]
    kernel32.QueryInformationJobObject.restype = wintypes.BOOL
    kernel32.TerminateJobObject.argtypes = [wintypes.HANDLE, wintypes.UINT]
    kernel32.TerminateJobObject.restype = wintypes.BOOL
    kernel32.TerminateProcess.argtypes = [wintypes.HANDLE, wintypes.UINT]
    kernel32.TerminateProcess.restype = wintypes.BOOL
    kernel32.ResumeThread.argtypes = [wintypes.HANDLE]
    kernel32.ResumeThread.restype = wintypes.DWORD
    kernel32.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
    kernel32.WaitForSingleObject.restype = wintypes.DWORD
    kernel32.GetExitCodeProcess.argtypes = [
        wintypes.HANDLE, ctypes.POINTER(wintypes.DWORD)]
    kernel32.GetExitCodeProcess.restype = wintypes.BOOL
    kernel32.GetProcessTimes.argtypes = [
        wintypes.HANDLE, ctypes.POINTER(wintypes.FILETIME),
        ctypes.POINTER(wintypes.FILETIME), ctypes.POINTER(wintypes.FILETIME),
        ctypes.POINTER(wintypes.FILETIME)]
    kernel32.GetProcessTimes.restype = wintypes.BOOL
    kernel32.CloseHandle.argtypes = [wintypes.HANDLE]
    kernel32.CloseHandle.restype = wintypes.BOOL
    kernel32.CreatePipe.argtypes = [
        ctypes.POINTER(wintypes.HANDLE), ctypes.POINTER(wintypes.HANDLE),
        ctypes.POINTER(SECURITY_ATTRIBUTES), wintypes.DWORD]
    kernel32.CreatePipe.restype = wintypes.BOOL
    kernel32.SetHandleInformation.argtypes = [
        wintypes.HANDLE, wintypes.DWORD, wintypes.DWORD]
    kernel32.SetHandleInformation.restype = wintypes.BOOL
    kernel32.CreateFileW.argtypes = [
        wintypes.LPCWSTR, wintypes.DWORD, wintypes.DWORD,
        ctypes.POINTER(SECURITY_ATTRIBUTES), wintypes.DWORD, wintypes.DWORD,
        wintypes.HANDLE]
    kernel32.CreateFileW.restype = wintypes.HANDLE
    kernel32.CreateProcessW.argtypes = [
        wintypes.LPCWSTR, wintypes.LPWSTR, ctypes.c_void_p, ctypes.c_void_p,
        wintypes.BOOL, wintypes.DWORD, ctypes.c_void_p, wintypes.LPCWSTR,
        ctypes.POINTER(STARTUPINFO), ctypes.POINTER(PROCESS_INFORMATION)]
    kernel32.CreateProcessW.restype = wintypes.BOOL
    kernel32.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
    kernel32.OpenProcess.restype = wintypes.HANDLE
    kernel32.QueryFullProcessImageNameW.argtypes = [
        wintypes.HANDLE, wintypes.DWORD, wintypes.LPWSTR,
        ctypes.POINTER(wintypes.DWORD)]
    kernel32.QueryFullProcessImageNameW.restype = wintypes.BOOL
    kernel32.CreateToolhelp32Snapshot.argtypes = [wintypes.DWORD, wintypes.DWORD]
    kernel32.CreateToolhelp32Snapshot.restype = wintypes.HANDLE
    kernel32.Process32FirstW.argtypes = [
        wintypes.HANDLE, ctypes.POINTER(PROCESSENTRY32W)]
    kernel32.Process32FirstW.restype = wintypes.BOOL
    kernel32.Process32NextW.argtypes = [
        wintypes.HANDLE, ctypes.POINTER(PROCESSENTRY32W)]
    kernel32.Process32NextW.restype = wintypes.BOOL


def _win_error(prefix: str) -> str:
    code = ctypes.get_last_error()
    try:
        detail = ctypes.FormatError(code)
    except Exception:
        detail = 'unknown error'
    return '%s (WinError %s: %s)' % (prefix, code, detail.strip())


def _hvalue(handle: Any) -> int | None:
    if handle is None:
        return None
    if isinstance(handle, int):
        return handle
    value = getattr(handle, 'value', None)
    return int(value) if value is not None else None


def _close_handle(handle: Any) -> None:
    value = _hvalue(handle)
    if value:
        kernel32.CloseHandle(wintypes.HANDLE(value))


def _open_process(pid: int, access: int) -> int | None:
    handle = kernel32.OpenProcess(access, False, int(pid))
    value = _hvalue(handle)
    return value if value else None


def _process_creation_filetime(process_handle: int) -> int | None:
    times = [wintypes.FILETIME() for _ in range(4)]
    if not kernel32.GetProcessTimes(
            wintypes.HANDLE(process_handle), *[ctypes.byref(t) for t in times]):
        return None
    return (times[0].dwHighDateTime << 32) | times[0].dwLowDateTime


def _exit_code(process_handle: int) -> int | None:
    code = wintypes.DWORD()
    if not kernel32.GetExitCodeProcess(wintypes.HANDLE(process_handle),
                                       ctypes.byref(code)):
        return None
    return int(code.value)


def pid_alive(pid: int) -> bool | None:
    """Read-only liveness check; never terminates the process."""
    handle = _open_process(pid, SYNCHRONIZE | PROCESS_QUERY_LIMITED_INFORMATION)
    if not handle:
        code = ctypes.get_last_error()
        return False if code == 87 else None  # ERROR_INVALID_PARAMETER = gone
    try:
        wait = kernel32.WaitForSingleObject(wintypes.HANDLE(handle), 0)
        if wait == WAIT_TIMEOUT:
            return True
        if wait == WAIT_OBJECT_0:
            return False
        return None
    finally:
        _close_handle(handle)


def wait_pid_gone(pid: int, timeout: float = PID_WAIT_SECONDS) -> bool | None:
    """Wait briefly for a PID to leave; never terminates it."""
    end = time.monotonic() + max(0.0, timeout)
    state = pid_alive(pid)
    while state is True and time.monotonic() < end:
        time.sleep(0.1)
        state = pid_alive(pid)
    return state


def wait_pids_gone(pids: Sequence[int], timeout: float = PID_WAIT_SECONDS) -> dict[str, bool | None]:
    end = time.monotonic() + max(0.0, timeout)
    pending = [int(pid) for pid in pids]
    result: dict[str, bool | None] = {}
    while pending and time.monotonic() < end:
        remaining = []
        for pid in pending:
            state = pid_alive(pid)
            if state is True:
                remaining.append(pid)
            else:
                result[str(pid)] = state
        pending = remaining
        if pending:
            time.sleep(0.1)
    for pid in pending:
        result[str(pid)] = pid_alive(pid)
    return result


def _process_image_path(pid: int) -> tuple[str | None, int]:
    handle = _open_process(pid, PROCESS_QUERY_LIMITED_INFORMATION)
    if not handle:
        return None, ctypes.get_last_error()
    try:
        buffer = ctypes.create_unicode_buffer(32768)
        size = wintypes.DWORD(len(buffer))
        if not kernel32.QueryFullProcessImageNameW(
                wintypes.HANDLE(handle), 0, buffer, ctypes.byref(size)):
            return None, ctypes.get_last_error()
        return buffer.value, 0
    finally:
        _close_handle(handle)


def find_client_processes(policy: LabPolicy = LAB_POLICY) -> dict[str, Any]:
    """Read-only enumeration of Client.exe paths for the owned-image precheck.

    The guard never terminates anything found here.  A match with either owned
    Client.exe path refuses the case; an unreadable Client.exe path also fails
    closed because liveness cannot be excluded.
    """
    require(kernel32 is not None, 'Windows is required for the process precheck')
    snapshot = kernel32.CreateToolhelp32Snapshot(TH32CS_SNAPPROCESS, 0)
    snapshot_value = _hvalue(snapshot)
    if not snapshot_value or snapshot_value == INVALID_HANDLE_VALUE:
        raise GuardError(_win_error('CreateToolhelp32Snapshot failed'))
    rows: list[dict[str, Any]] = []
    try:
        entry = PROCESSENTRY32W()
        entry.dwSize = ctypes.sizeof(PROCESSENTRY32W)
        ok = kernel32.Process32FirstW(wintypes.HANDLE(snapshot_value),
                                      ctypes.byref(entry))
        while ok:
            name = str(entry.szExeFile)
            if name.lower() == 'client.exe':
                path, error = _process_image_path(int(entry.th32ProcessID))
                rows.append({'pid': int(entry.th32ProcessID), 'name': name,
                             'path': path, 'path_error': error})
            ok = kernel32.Process32NextW(wintypes.HANDLE(snapshot_value),
                                         ctypes.byref(entry))
    finally:
        _close_handle(snapshot)
    own = {
        _norm(policy.lab_root / 'host' / 'runtime/client-patched/Client.exe'),
        _norm(policy.lab_root / 'guest' / 'runtime/client-patched/Client.exe'),
    }
    matches = [row for row in rows
               if row['path'] and _norm(Path(row['path'])) in own]
    unreadable = [row for row in rows if not row['path']]
    return {'rows': rows, 'own_images': sorted(own), 'matches': matches,
            'unreadable': unreadable}


# --- lab admission, backup and restore -------------------------------------
def _allowed_specs(role_root: Path, qa: bool = False) -> list[dict[str, Any]]:
    specs = list(ALLOWED_FILES) + (list(QA_ALLOWED_FILES) if qa else [])
    result = []
    for label, relative in specs:
        path = role_root.joinpath(*relative)
        result.append({'label': label, 'relative': '/'.join(relative),
                       'path': path})
    return result


def _relative_to(path: Path, root: Path) -> bool:
    try:
        path.resolve().relative_to(root.resolve())
        return True
    except ValueError:
        return False


def _file_record(role: str, role_root: Path, spec: dict[str, Any]) -> dict[str, Any]:
    path = spec['path']
    record = {'role': role, 'label': spec['label'],
              'relative': spec['relative'], 'path': str(path),
              'exists': path.exists()}
    if not record['exists']:
        return record
    require(path.is_file(), '%s %s is not a regular file' % (role, spec['label']))
    require(not os.path.islink(path),
            '%s %s is a link; refusing an aliased lab file' % (role, spec['label']))
    require(_relative_to(path, role_root),
            '%s %s escapes the owned role root' % (role, spec['label']))
    data = path.read_bytes()
    record['size'] = len(data)
    record['sha256'] = sha256_bytes(data)
    return record


def _fixed_hash(path: Path, expected: str, label: str) -> str:
    require(path.is_file(), '%s is missing: %s' % (label, path))
    actual = sha256_file(path)
    require(actual == expected,
            '%s SHA mismatch: %s != %s' % (label, actual, expected))
    return actual


def require_graphics_ready(role: str, role_root: Path,
                           admission: Mapping[str, Any] | None,
                           policy: LabPolicy | None = None) -> None:
    """FP: both graphics rows must be at the known original/absent state.

    Only called when an explicit Root QA admission was already parsed.  The
    normal path never reaches this function, so ordinary cases are unchanged.
    """
    policy = policy or LAB_POLICY
    require(admission is not None,
            '%s QA graphics readiness requires a parsed Root QA admission' % role)
    require(admission.get('purpose') == 'private-renderer-exploration',
            '%s QA admission purpose is not private-renderer-exploration' % role)
    require(admission.get('graphics_scope') == 'qa-only',
            '%s QA admission graphics scope is not qa-only' % role)
    client_root = role_root / 'runtime/client-patched'
    scaler = client_root / 'd3d8.dll'
    translator = client_root / 'qqt-private-d3d8to9.dll'
    require(scaler.is_file(), '%s known original scaler is missing: %s'
            % (role, scaler))
    require(not os.path.islink(scaler),
            '%s scaler is a link; refusing an aliased lab file' % role)
    actual = sha256_file(scaler)
    require(actual == policy.lab_original_scaler_sha,
            '%s scaler is not the known original %s (got %s); restore the '
            'owned lab before a QA renderer case'
            % (role, policy.lab_original_scaler_sha[:12], actual[:12]))
    require(not os.path.lexists(translator),
            '%s translator already exists; only a lab without it may open a '
            'QA renderer case' % role)


def preflight_lab(policy: LabPolicy = LAB_POLICY, lab_root: Path | None = None,
                  scan_processes: bool = True,
                  qa_admission: Mapping[str, Any] | None = None) -> dict[str, Any]:
    require(os.name == 'nt', 'Windows native clients are required')
    lab = Path(lab_root if lab_root is not None else policy.lab_root).resolve()
    require(lab == policy.lab_root.resolve(),
            'unknown lab root %s; only %s is owned' % (lab, policy.lab_root))
    require(lab.is_dir(), 'owned lab root is missing: %s' % lab)
    require(not _relative_to(lab, policy.tree), 'owned lab must stay outside the Git tree')
    qa = qa_admission is not None
    roles: dict[str, Any] = {}
    all_files: list[dict[str, Any]] = []
    ui_helper = lab / 'tools/qqt-isolated-ui-script.exe'
    ui_sha = _fixed_hash(ui_helper, policy.ui_helper_sha, 'isolated UI helper')
    for role in ('host', 'guest'):
        role_root = lab / role
        require(role_root.resolve() == (lab / role).resolve(),
                'owned %s root escaped its lab path' % role)
        require(role_root.is_dir(), 'owned role root is missing: %s' % role_root)
        client = role_root / 'runtime/client-patched/Client.exe'
        login = role_root / 'runtime/bin/qqt-login-immediate.exe'
        client_sha = _fixed_hash(client, policy.client_sha,
                                 '%s Client.exe' % role)
        login_sha = _fixed_hash(login, policy.login_sha,
                                '%s login helper' % role)
        pyd = role_root / 'runtime/client-patched/qqtfeatures.pyd'
        core = role_root / 'runtime/bin/qqt-launcher-core.exe'
        require(pyd.is_file(), '%s pyd is missing' % role)
        require(core.is_file(), '%s core is missing' % role)
        pyd_sha = sha256_file(pyd)
        core_sha = sha256_file(core)
        pair = (pyd_sha, core_sha)
        require(pair in policy.known_pairs,
                '%s starts from an unknown pair %s/%s; restore the owned lab first'
                % (role, pyd_sha[:12], core_sha[:12]))
        gamecfg = role_root / 'runtime/client-patched/config/GameCFG.ini'
        require(gamecfg.is_file(), '%s GameCFG.ini is missing' % role)
        fixture_path = role_root / '.qqt-isolated-ui-fixture.json'
        require(fixture_path.is_file(), '%s fixture marker is missing' % role)
        fixture = read_json(fixture_path)
        fixture_pid = fixture.get('pid')
        require(type(fixture_pid) is int and fixture_pid == 0,
                '%s fixture pid must be exactly 0, got %r'
                % (role, fixture_pid))
        require(fixture.get('sha256') == policy.client_sha,
                '%s fixture Client SHA is not pinned' % role)
        executable = fixture.get('executable')
        require(executable and Path(executable).resolve() == client.resolve(),
                '%s fixture executable does not match the owned Client' % role)
        records = [_file_record(role, role_root, spec)
                   for spec in _allowed_specs(role_root, qa=qa)]
        if qa:
            require_graphics_ready(role, role_root, qa_admission, policy)
        all_files.extend(records)
        roles[role] = {
            'root': str(role_root.resolve()),
            'client_sha256': client_sha,
            'login_sha256': login_sha,
            'pyd_sha256': pyd_sha,
            'core_sha256': core_sha,
            'pair': policy.known_pairs[pair],
            'fixture': fixture,
            'files': records,
            'qa_renderer': bool(qa),
        }
    process_scan: dict[str, Any]
    if scan_processes:
        process_scan = find_client_processes(policy)
        require(not process_scan['matches'],
                'an owned Client.exe is already running: %s'
                % [row['pid'] for row in process_scan['matches']])
        require(not process_scan['unreadable'],
                'Client.exe path could not be read for PID(s) %s; refusing'
                % [row['pid'] for row in process_scan['unreadable']])
    else:
        process_scan = {'skipped': True, 'matches': [], 'unreadable': []}
    return {'schema': 'qqt-peer-nopath-guard-preflight-v1',
            'created_utc': utc_now(), 'lab_root': str(lab),
            'ui_helper': {'path': str(ui_helper), 'sha256': ui_sha},
            'qa_renderer': ({
                'manifest_path': qa_admission.get('admission_path'),
                'manifest_sha256': qa_admission.get('admission_sha256'),
                'pyd_sha256': qa_admission.get('pyd_sha256'),
                'core_sha256': qa_admission.get('core_sha256'),
                'scaler_sha256': qa_admission.get('scaler_sha256'),
                'translator_sha256': qa_admission.get('translator_sha256'),
                'purpose': qa_admission.get('purpose'),
                'graphics_scope': qa_admission.get('graphics_scope'),
            } if qa else None),
            'roles': roles, 'files': all_files,
            'process_scan': process_scan}


def backup_allowed(policy: LabPolicy, guard_dir: Path,
                   preflight: Mapping[str, Any]) -> dict[str, Any]:
    backup_root = guard_dir / 'originals'
    manifest = {'schema': 'qqt-peer-nopath-guard-backup-v1',
                'created_utc': utc_now(), 'backup_root': str(backup_root),
                'lab_root': preflight['lab_root'], 'files': []}
    for record in preflight['files']:
        item = dict(record)
        source = Path(record['path'])
        if record['exists']:
            require(source.is_file(), 'backup source disappeared: %s' % source)
            data = source.read_bytes()
            actual = sha256_bytes(data)
            require(actual == record['sha256'],
                    'lab file changed after preflight: %s' % source)
            target = backup_root / record['role'] / record['relative']
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
            require(sha256_file(target) == record['sha256'],
                    'backup copy did not reproduce %s' % source)
            item['backup'] = str(target.relative_to(guard_dir))
            item['backup_sha256'] = sha256_file(target)
        else:
            require(not source.exists(),
                    'lab file appeared after preflight: %s' % source)
            item['backup'] = None
        manifest['files'].append(item)
    write_json(guard_dir / 'backup-manifest.json', manifest)
    return manifest


def _restore_one(policy: LabPolicy, guard_dir: Path, record: Mapping[str, Any]) -> dict[str, Any]:
    role_root = policy.lab_root / record['role']
    target = Path(record['path'])
    require(_relative_to(target, role_root),
            'restore target escaped the owned role root: %s' % target)
    result = {'role': record['role'], 'label': record['label'],
              'path': str(target), 'original_exists': record['exists']}
    if record['exists']:
        original_sha = record['sha256']
        require(record.get('backup'), 'backup path is missing for %s' % target)
        backup = guard_dir / record['backup']
        require(_relative_to(backup, guard_dir / 'originals'),
                'backup path escaped the guard originals directory: %s' % backup)
        require(backup.is_file(), 'backup is missing: %s' % backup)
        require(sha256_file(backup) == original_sha,
                'backup digest changed: %s' % backup)
        current_sha = None
        if target.exists():
            require(target.is_file() and not os.path.islink(target),
                    'restore target is not the exact regular file: %s' % target)
            current_sha = sha256_file(target)
        if current_sha == original_sha:
            result['action'] = 'unchanged'
        else:
            require(not target.exists() or target.is_file(),
                    'restore target is a directory: %s' % target)
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(backup.read_bytes())
            result['action'] = 'restored'
        result['current_sha256'] = current_sha
        result['restored_sha256'] = sha256_file(target)
        result['verified'] = result['restored_sha256'] == original_sha
        require(result['verified'], 'restore digest mismatch: %s' % target)
    else:
        if target.exists():
            require(target.is_file() and not os.path.islink(target),
                    'created file cannot be removed exactly (not a regular file): %s'
                    % target)
            target.unlink()
            result['action'] = 'removed_created'
        else:
            result['action'] = 'unchanged_absent'
        result['verified'] = not target.exists()
        require(result['verified'], 'created file was not removed: %s' % target)
    return result


def verify_post_restore(policy: LabPolicy, preflight: Mapping[str, Any],
                        restore_files: Sequence[Mapping[str, Any]],
                        scan_fn: Callable[[LabPolicy], Mapping[str, Any]] | None = None
                        ) -> dict[str, Any]:
    checks: list[dict[str, Any]] = []
    failures: list[str] = []
    for role in ('host', 'guest'):
        role_root = policy.lab_root / role
        expected = preflight['roles'][role]
        for label, path, expected_sha in (
                ('Client.exe', role_root / 'runtime/client-patched/Client.exe',
                 policy.client_sha),
                ('login helper', role_root / 'runtime/bin/qqt-login-immediate.exe',
                 policy.login_sha),
                ('pyd', role_root / 'runtime/client-patched/qqtfeatures.pyd',
                 expected['pyd_sha256']),
                ('core', role_root / 'runtime/bin/qqt-launcher-core.exe',
                 expected['core_sha256'])):
            try:
                actual = _fixed_hash(path, expected_sha, role + ' ' + label)
                checks.append({'role': role, 'label': label, 'sha256': actual,
                               'ok': True})
            except Exception as error:
                failures.append(str(error))
                checks.append({'role': role, 'label': label, 'ok': False,
                               'error': str(error)})
        pyd_path = role_root / 'runtime/client-patched/qqtfeatures.pyd'
        core_path = role_root / 'runtime/bin/qqt-launcher-core.exe'
        try:
            pyd_sha = sha256_file(pyd_path)
            core_sha = sha256_file(core_path)
            pair_ok = (pyd_sha, core_sha) in policy.known_pairs
        except Exception as error:
            pyd_sha = core_sha = None
            pair_ok = False
            failures.append('%s restored pair could not be read: %s' % (role, error))
        checks.append({'role': role, 'label': 'pair',
                       'pair': [pyd_sha, core_sha], 'ok': pair_ok})
        if not pair_ok and pyd_sha is not None:
            failures.append('%s restored pair is unknown' % role)
        fixture_path = role_root / '.qqt-isolated-ui-fixture.json'
        try:
            fixture = read_json(fixture_path)
            fixture_pid = fixture.get('pid')
            fixture_ok = (type(fixture_pid) is int and fixture_pid == 0
                          and fixture.get('sha256') == policy.client_sha)
            checks.append({'role': role, 'label': 'fixture',
                           'pid': fixture.get('pid'), 'ok': fixture_ok})
            if not fixture_ok:
                failures.append('%s restored fixture is not idle/pinned' % role)
        except Exception as error:
            failures.append('%s restored fixture is unreadable: %s' % (role, error))
            checks.append({'role': role, 'label': 'fixture', 'ok': False,
                           'error': str(error)})
    try:
        _fixed_hash(policy.lab_root / 'tools/qqt-isolated-ui-script.exe',
                    policy.ui_helper_sha, 'isolated UI helper')
        checks.append({'label': 'isolated UI helper',
                       'sha256': policy.ui_helper_sha, 'ok': True})
    except Exception as error:
        failures.append(str(error))
        checks.append({'label': 'isolated UI helper', 'ok': False,
                       'error': str(error)})
    for record in preflight['files']:
        path = Path(record['path'])
        if record['exists']:
            if not path.is_file() or sha256_file(path) != record['sha256']:
                failures.append('allowlisted file is not back to its original: %s'
                                % path)
        elif path.exists():
            failures.append('allowlisted file created by the case remains: %s'
                            % path)
    try:
        scan = (scan_fn or find_client_processes)(policy)
        own_ok = not scan['matches'] and not scan['unreadable']
        checks.append({'label': 'owned Client precheck after restore',
                       'ok': own_ok,
                       'matches': [row['pid'] for row in scan['matches']],
                       'unreadable': [row['pid'] for row in scan['unreadable']]})
        if not own_ok:
            failures.append('an owned Client.exe is still running after the job')
    except Exception as error:
        failures.append('post-restore Client scan failed: %s' % error)
        checks.append({'label': 'owned Client precheck after restore',
                       'ok': False, 'error': str(error)})
    return {'schema': 'qqt-peer-nopath-guard-restore-v1',
            'created_utc': utc_now(), 'files': list(restore_files),
            'checks': checks, 'ok': not failures, 'failures': failures}


def restore_allowed(policy: LabPolicy, guard_dir: Path,
                    backup_manifest: Mapping[str, Any],
                    preflight: Mapping[str, Any],
                    scan_fn: Callable[[LabPolicy], Mapping[str, Any]] | None = None
                    ) -> dict[str, Any]:
    results = []
    for record in backup_manifest['files']:
        results.append(_restore_one(policy, guard_dir, record))
    verification = verify_post_restore(policy, preflight, results, scan_fn=scan_fn)
    write_json(guard_dir / 'restore.json', verification)
    return verification


# --- plan / fixed argv ------------------------------------------------------
def _ensure_fresh_under_audit(policy: LabPolicy, path: Path, label: str) -> Path:
    resolved = Path(path).resolve()
    require(_relative_to(resolved, policy.audit_root),
            '%s must be under %s' % (label, policy.audit_root))
    require(not _relative_to(resolved, policy.tree),
            '%s must stay outside the Git tree' % label)
    require(not resolved.exists(), '%s must be a fresh path: %s' % (label, resolved))
    return resolved


@dataclass(frozen=True)
class CasePlan:
    variant: str
    fps: int
    seconds: float
    scenario: str
    deadline: datetime
    job_deadline: datetime
    cleanup_reserve_seconds: float
    timeout: float
    effective_stop: datetime
    output: Path
    guard_dir: Path
    module_dir: Path | None
    manifest: Path | None
    argv: tuple[str, ...]
    qa_manifest: Path | None = None
    qa_admission: Mapping[str, Any] | None = None
    probe_ms: int | None = None

    def as_dict(self) -> dict[str, Any]:
        return {
            'schema': 'qqt-peer-nopath-guard-plan-v1',
            'variant': self.variant, 'fps': self.fps,
            'seconds': self.seconds, 'scenario': self.scenario,
            'deadline_utc': iso(self.deadline),
            'job_deadline_utc': iso(self.job_deadline),
            'cleanup_reserve_seconds': self.cleanup_reserve_seconds,
            'timeout_seconds': self.timeout,
            'effective_stop_utc': iso(self.effective_stop),
            'output': str(self.output), 'guard_dir': str(self.guard_dir),
            'module_dir': str(self.module_dir) if self.module_dir else None,
            'candidate_manifest': str(self.manifest) if self.manifest else None,
            'qa_renderer_manifest': (str(self.qa_manifest)
                                     if self.qa_manifest else None),
            'qa_renderer': (dict(self.qa_admission)
                            if self.qa_admission else None),
            'probe_ms': self.probe_ms,
            'argv': list(self.argv),
            'run_py': str(RUN), 'run_py_sha256': sha256_file(RUN),
        }


def _seconds_text(value: float) -> str:
    if float(value).is_integer():
        return str(int(value))
    return ('%.3f' % value).rstrip('0').rstrip('.')


def build_plan(args: argparse.Namespace, policy: LabPolicy = LAB_POLICY,
               current: datetime | None = None) -> CasePlan:
    require(args.variant in ('baseline', 'candidate'),
            '--variant must be baseline or candidate')
    require(args.fps in (64, 128, 256), '--fps must be 64, 128 or 256')
    seconds = float(args.seconds)
    require(math.isfinite(seconds) and 30 <= seconds <= 120,
            '--seconds must stay in 30..120')
    require(args.scenario in SCENARIOS,
            '--scenario must be one of %s' % (SCENARIOS,))
    probe_ms = getattr(args, 'probe_ms', None)
    if probe_ms is not None:
        # QA-only hold/TTL override.  It is meaningless without the explicit
        # private virtual-input flag, and it changes only QA timing, never a
        # formal input path or any admission/cleanup gate.
        require(getattr(args, 'qa_virtual_input', False),
                '--probe-ms requires explicit --qa-virtual-input')
        require(50 <= probe_ms <= 1000,
                '--probe-ms must stay in 50..1000')
    require(args.deadline_utc, '--deadline-utc is required')
    deadline = parse_utc(args.deadline_utc)
    now = current or now_utc()
    remaining = (deadline - now).total_seconds()
    timeout = float(args.timeout) if args.timeout is not None else (
        seconds + DEFAULT_TIMEOUT_MARGIN)
    require(180 <= timeout <= 900, '--timeout must stay in 180..900 seconds')
    require(timeout >= seconds + 60,
            '--timeout must leave at least 60 seconds beyond --seconds')
    require(remaining >= seconds + 120,
            'deadline is too close: %.1f s remaining for a %.1f s case'
            % (remaining, seconds))
    job_deadline = deadline - timedelta(seconds=CLEANUP_RESERVE_SECONDS)
    require(remaining >= timeout + CLEANUP_RESERVE_SECONDS,
            'deadline leaves less than the %.0f s cleanup reserve: '
            '%.1f s remaining, %.1f s timeout'
            % (CLEANUP_RESERVE_SECONDS, remaining, timeout))
    require((job_deadline - now).total_seconds() >= timeout,
            'cleanup-reserved job deadline is too close: %.1f s for a %.1f s timeout'
            % ((job_deadline - now).total_seconds(), timeout))
    module_dir = Path(args.module_dir).resolve() if args.module_dir else None
    manifest = Path(args.candidate_manifest).resolve() if args.candidate_manifest else None
    qa_manifest = Path(getattr(args, 'qa_renderer_manifest', None) or '')
    qa_admission = None
    if getattr(args, 'qa_renderer_manifest', None):
        # Optional and explicit.  A DS pair review is not Root authority, so
        # this refuses unless a full Root QA admission parses.
        import qa_renderer
        qa_manifest = qa_manifest.resolve()
        try:
            require(qa_manifest.is_file(),
                    'QA renderer manifest is missing: %s' % qa_manifest)
            qa_admission = qa_renderer.load_admission(qa_manifest,
                                                     policy=qa_policy_for(policy))
            require(args.variant in ('baseline', 'candidate'),
                    '--variant must be baseline or candidate')
            require(module_dir is not None,
                    'QA renderer case requires --module-dir for the admitted pair')
            require(module_dir.resolve()
                    == Path(qa_admission['source_dir']).resolve(),
                    '--module-dir must be the admitted QA source directory')
        except qa_renderer.QaRefusal as error:
            raise GuardRefusal('QA renderer admission refused: %s' % error)
    else:
        qa_manifest = None
    if args.variant == 'baseline':
        if qa_admission is None:
            require(module_dir is None and manifest is None,
                    'baseline does not accept --module-dir or --candidate-manifest')
        else:
            # A QA case may pair the AF pyd with the QA graphics modules, so
            # the AF module directory is the admitted QA source directory.
            require(manifest is None,
                    'a QA baseline case does not accept --candidate-manifest')
            require(module_dir is not None,
                    'a QA baseline case requires --module-dir')
            require(module_dir.resolve()
                    == Path(qa_admission['source_dir']).resolve(),
                    '--module-dir must be the admitted QA source directory')
    else:
        require(module_dir is not None, 'candidate requires --module-dir')
        require(manifest is not None, 'candidate requires --candidate-manifest')
        require(module_dir.is_dir(), 'candidate module directory is missing: %s'
                % module_dir)
        require(manifest.is_file(), 'candidate manifest is missing: %s' % manifest)
    require(RUN.is_file(), 'sibling run.py is missing: %s' % RUN)
    python = Path(sys.executable).resolve()
    require(python.is_file(), 'guard Python executable is missing: %s' % python)
    output = _ensure_fresh_under_audit(policy, args.output, '--output')
    guard_dir = (_ensure_fresh_under_audit(policy, args.guard_dir, '--guard-dir')
                 if args.guard_dir else
                 _ensure_fresh_under_audit(
                     policy, output.with_name(output.name + '-guard'),
                     'default guard directory'))
    require(output != guard_dir, '--output and --guard-dir must differ')
    require(not _relative_to(output, guard_dir)
            and not _relative_to(guard_dir, output),
            '--output and --guard-dir must not contain each other')
    argv = [str(python), '-B', '-X', 'utf8', str(RUN),
            '--variant', args.variant, '--fps', str(args.fps),
            '--seconds', _seconds_text(seconds), '--scenario', args.scenario,
            '--deadline-utc', iso(job_deadline), '--output', str(output)]
    if args.variant == 'candidate':
        argv += ['--module-dir', str(module_dir),
                 '--candidate-manifest', str(manifest)]
    elif qa_admission is not None:
        # A QA baseline case installs the AF pyd from the admitted QA source
        # directory, so the child must receive --module-dir as well.  Without
        # this the child would fall back to the default AF directory and the
        # QA core/graphics rows would never be installed.
        argv += ['--module-dir', str(module_dir)]
    if qa_admission is not None:
        # The QA flag is forwarded explicitly, after the ordinary arguments.
        argv += ['--qa-renderer-manifest', str(qa_manifest)]
    if getattr(args, 'qa_virtual_input', False):
        # Explicit QA-only virtual direction source; the child re-checks the
        # admission kind, desktop, scenario and actor before any arm call.
        argv += ['--qa-virtual-input']
    if probe_ms is not None:
        # Forward only an explicit override; omitting it keeps the exact old
        # argv so the child run.py applies its own default (300 ms).
        argv += ['--probe-ms', str(probe_ms)]
    effective_stop = min(job_deadline, now + timedelta(seconds=timeout))
    return CasePlan(variant=args.variant, fps=args.fps, seconds=seconds,
                    scenario=args.scenario, deadline=deadline,
                    job_deadline=job_deadline,
                    cleanup_reserve_seconds=CLEANUP_RESERVE_SECONDS,
                    timeout=timeout, effective_stop=effective_stop,
                    output=output, guard_dir=guard_dir,
                    module_dir=module_dir, manifest=manifest,
                    argv=tuple(argv), qa_manifest=qa_manifest,
                    qa_admission=qa_admission, probe_ms=probe_ms)


def confirm_launch_window(plan: CasePlan,
                          current: datetime | None = None) -> datetime:
    """Re-check the cleanup-reserved window after backup and before launch."""
    now = current or now_utc()
    remaining = (plan.job_deadline - now).total_seconds()
    if remaining < plan.timeout:
        raise LaunchWindowRefused(
            'post-backup deadline leaves less than the %.0f s cleanup reserve: '
            '%.1f s to the reserved job deadline, %.1f s timeout'
            % (CLEANUP_RESERVE_SECONDS, remaining, plan.timeout))
    return plan.job_deadline


# --- Job Object runner ------------------------------------------------------
def _create_job() -> dict[str, Any]:
    require(kernel32 is not None, 'Windows is required for the Job Object')
    handle = kernel32.CreateJobObjectW(None, None)
    value = _hvalue(handle)
    if not value:
        raise GuardError(_win_error('CreateJobObjectW failed'))
    info = JOBOBJECT_EXTENDED_LIMIT_INFORMATION()
    info.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
    if not kernel32.SetInformationJobObject(
            wintypes.HANDLE(value), JOB_OBJECT_EXTENDED_LIMIT_INFORMATION,
            ctypes.byref(info), ctypes.sizeof(info)):
        error = _win_error('SetInformationJobObject failed')
        _close_handle(value)
        raise GuardError(error)
    return {'handle': value,
            'handle_value': str(value),
            'limit_flags': JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
            'kill_on_job_close': True, 'created': True}


def _assign_process_to_job(job: Mapping[str, Any], process: int) -> bool:
    return bool(kernel32.AssignProcessToJobObject(
        wintypes.HANDLE(job['handle']), wintypes.HANDLE(process)))


def _query_active(job: Mapping[str, Any]) -> int:
    info = JOBOBJECT_BASIC_ACCOUNTING_INFORMATION()
    returned = wintypes.DWORD()
    if not kernel32.QueryInformationJobObject(
            wintypes.HANDLE(job['handle']),
            JOB_OBJECT_BASIC_ACCOUNTING_INFORMATION, ctypes.byref(info),
            ctypes.sizeof(info), ctypes.byref(returned)):
        raise GuardError(_win_error('QueryInformationJobObject(accounting) failed'))
    return int(info.ActiveProcesses)


def _query_job_pids(job: Mapping[str, Any], max_pids: int = 128) -> list[int]:
    size = (ctypes.sizeof(JOBOBJECT_BASIC_PROCESS_ID_LIST_HEADER)
            + ctypes.sizeof(ctypes.c_size_t) * (max_pids - 1))
    buffer = ctypes.create_string_buffer(size)
    returned = wintypes.DWORD()
    if not kernel32.QueryInformationJobObject(
            wintypes.HANDLE(job['handle']), JOB_OBJECT_BASIC_PROCESS_ID_LIST,
            buffer, size, ctypes.byref(returned)):
        raise GuardError(_win_error('QueryInformationJobObject(pids) failed'))
    header = JOBOBJECT_BASIC_PROCESS_ID_LIST_HEADER.from_buffer(buffer)
    count = min(int(header.NumberOfProcessIdsInList), max_pids)
    offset = ctypes.sizeof(JOBOBJECT_BASIC_PROCESS_ID_LIST_HEADER)
    pids = (ctypes.c_size_t * count).from_address(ctypes.addressof(buffer) + offset)
    return [int(pid) for pid in pids]


def _terminate_job(job: Mapping[str, Any]) -> bool:
    ok = bool(kernel32.TerminateJobObject(wintypes.HANDLE(job['handle']), 1))
    return ok


def _make_pipe() -> tuple[int, int]:
    read = wintypes.HANDLE()
    write = wintypes.HANDLE()
    attributes = SECURITY_ATTRIBUTES()
    attributes.nLength = ctypes.sizeof(SECURITY_ATTRIBUTES)
    attributes.bInheritHandle = True
    if not kernel32.CreatePipe(ctypes.byref(read), ctypes.byref(write),
                               ctypes.byref(attributes), 0):
        raise GuardError(_win_error('CreatePipe failed'))
    read_value = int(read.value)
    write_value = int(write.value)
    if not kernel32.SetHandleInformation(wintypes.HANDLE(read_value),
                                         HANDLE_FLAG_INHERIT, 0):
        _close_handle(read_value)
        _close_handle(write_value)
        raise GuardError(_win_error('SetHandleInformation failed'))
    return read_value, write_value


def _open_nul() -> int:
    attributes = SECURITY_ATTRIBUTES()
    attributes.nLength = ctypes.sizeof(SECURITY_ATTRIBUTES)
    attributes.bInheritHandle = True
    handle = kernel32.CreateFileW('NUL', GENERIC_READ,
                                  FILE_SHARE_READ | FILE_SHARE_WRITE,
                                  ctypes.byref(attributes), OPEN_EXISTING, 0, None)
    value = _hvalue(handle)
    if not value or value == INVALID_HANDLE_VALUE:
        raise GuardError(_win_error('CreateFileW(NUL) failed'))
    return value


def _drain_pipe(handle: int, path: Path, max_bytes: int,
                stats: dict[str, Any]) -> None:
    import msvcrt
    try:
        fd = msvcrt.open_osfhandle(handle, os.O_RDONLY)
        with os.fdopen(fd, 'rb', buffering=0) as stream, open(path, 'wb') as output:
            while True:
                chunk = stream.read(65536)
                if not chunk:
                    break
                stats['total_bytes'] += len(chunk)
                remaining = max_bytes - stats['written_bytes']
                if remaining > 0:
                    output.write(chunk[:remaining])
                    stats['written_bytes'] += min(remaining, len(chunk))
                if stats['total_bytes'] > stats['written_bytes']:
                    stats['truncated'] = True
    except Exception as error:  # pragma: no cover - pipe teardown race
        stats['error'] = str(error)


def _start_reader(handle: int, path: Path, max_bytes: int) -> tuple[threading.Thread, dict[str, Any]]:
    stats = {'total_bytes': 0, 'written_bytes': 0, 'truncated': False,
             'path': str(path), 'max_bytes': max_bytes, 'error': None}
    thread = threading.Thread(target=_drain_pipe,
                              args=(handle, path, max_bytes, stats),
                              name='guard-log-%s' % path.name, daemon=True)
    thread.start()
    return thread, stats


def _wait_active_zero(job: Mapping[str, Any], seconds: float) -> tuple[int, bool]:
    end = time.monotonic() + seconds
    last = -1
    while time.monotonic() <= end:
        try:
            last = _query_active(job)
        except Exception:
            return last, False
        if last == 0:
            return 0, True
        time.sleep(0.1)
    return last, False


def run_job(argv: Sequence[str], *, timeout_seconds: float,
            deadline: datetime, stdout_path: Path, stderr_path: Path,
            max_log_bytes: int = MAX_LOG_BYTES,
            assign_fn: Callable[[Mapping[str, Any], int], bool] | None = None,
            start_reader_fn: Callable[[int, Path, int],
                                      tuple[threading.Thread, dict[str, Any]]] | None = None,
            cwd: Path | None = None,
            residual_grace_seconds: float = RESIDUAL_GRACE_SECONDS,
            termination_grace_seconds: float = TERMINATION_GRACE_SECONDS) -> dict[str, Any]:
    """Run one argv list in a suspended-then-assigned Job Object.

    This low-level helper is also used by guard_test.py with synthetic Python
    process trees.  The CLI above only builds the sibling run.py argv.
    """
    result: dict[str, Any] = {
        'schema': 'qqt-peer-nopath-guard-job-v1',
        'started_utc': utc_now(), 'finished_utc': None,
        'argv': list(argv), 'pid': None, 'created_filetime': None,
        'child_created': False,
        'job': {'created': False, 'kill_on_job_close': True,
                'limit_flags': JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
                'assigned': False, 'closed': False, 'terminated': False},
        'assign_ok': False, 'resumed': False, 'forced_stop': None,
        'timed_out': False, 'exit_code': None, 'wait_ms': None,
        'logs': {}, 'ok': False, 'error': None, 'traceback': None,
        'deadline_utc': iso(deadline), 'timeout_seconds': timeout_seconds,
    }
    if kernel32 is None:
        result['error'] = 'Windows is required for the Job Object'
        result['finished_utc'] = utc_now()
        return result
    if timeout_seconds <= 0 or not math.isfinite(timeout_seconds):
        result['error'] = 'timeout must be positive and finite'
        result['finished_utc'] = utc_now()
        return result
    if deadline <= now_utc():
        result['error'] = 'deadline already passed before launch'
        result['finished_utc'] = utc_now()
        return result
    require(argv and Path(argv[0]).is_file(),
            'argv[0] must be an existing executable')
    job: dict[str, Any] | None = None
    process_handle: int | None = None
    thread_handle: int | None = None
    stdout_read = stdout_write = stderr_read = stderr_write = None
    nul_handle = None
    stdout_thread = stderr_thread = None
    stdout_stats: dict[str, Any] = {}
    stderr_stats: dict[str, Any] = {}
    child_created = False
    assigned_confirmed = False
    try:
        job = _create_job()
        result['job'].update(job)
        stdout_read, stdout_write = _make_pipe()
        stderr_read, stderr_write = _make_pipe()
        nul_handle = _open_nul()
        startup = STARTUPINFO()
        startup.cb = ctypes.sizeof(STARTUPINFO)
        startup.dwFlags = STARTF_USESTDHANDLES
        startup.hStdInput = wintypes.HANDLE(nul_handle)
        startup.hStdOutput = wintypes.HANDLE(stdout_write)
        startup.hStdError = wintypes.HANDLE(stderr_write)
        process_info = PROCESS_INFORMATION()
        command_line = subprocess.list2cmdline(list(argv))
        command_buffer = ctypes.create_unicode_buffer(command_line)
        application = str(Path(argv[0]).resolve())
        flags = (CREATE_SUSPENDED | CREATE_NO_WINDOW |
                 BELOW_NORMAL_PRIORITY_CLASS)
        ok = kernel32.CreateProcessW(
            application, command_buffer, None, None, True, flags, None,
            str(cwd or TREE), ctypes.byref(startup), ctypes.byref(process_info))
        if not ok:
            result['error'] = _win_error('CreateProcessW failed')
            return result
        child_created = True
        result['child_created'] = True
        process_handle = _hvalue(process_info.hProcess)
        thread_handle = _hvalue(process_info.hThread)
        result['pid'] = int(process_info.dwProcessId)
        result['created_filetime'] = _process_creation_filetime(process_handle)
        _close_handle(stdout_write)
        _close_handle(stderr_write)
        _close_handle(nul_handle)
        stdout_write = stderr_write = None
        nul_handle = None
        stdout_thread, stdout_stats = (start_reader_fn or _start_reader)(
            stdout_read, Path(stdout_path), max_log_bytes)
        stdout_read = None
        stderr_thread, stderr_stats = (start_reader_fn or _start_reader)(
            stderr_read, Path(stderr_path), max_log_bytes)
        stderr_read = None
        result['logs'] = {'stdout': stdout_stats, 'stderr': stderr_stats}
        assign = assign_fn(job, process_handle) if assign_fn else \
            _assign_process_to_job(job, process_handle)
        result['assign_ok'] = bool(assign)
        if not result['assign_ok']:
            result['job']['assigned'] = False
            result['forced_stop'] = {'reason': 'assign_failed',
                                     'utc': utc_now(),
                                     'detail': 'AssignProcessToJobObject failed'}
            result['error'] = 'AssignProcessToJobObject failed; the suspended child was terminated'
            kernel32.TerminateProcess(wintypes.HANDLE(process_handle), 1)
            kernel32.WaitForSingleObject(wintypes.HANDLE(process_handle), 5000)
            result['exit_code'] = _exit_code(process_handle)
            return result
        result['job']['assigned'] = True
        result['job']['assigned_confirmed'] = True
        assigned_confirmed = True
        resume_result = kernel32.ResumeThread(wintypes.HANDLE(thread_handle))
        if resume_result == 0xFFFFFFFF:
            result['forced_stop'] = {'reason': 'resume_failed',
                                     'utc': utc_now(),
                                     'detail': _win_error('ResumeThread failed')}
            result['error'] = 'ResumeThread failed; the child was terminated'
            kernel32.TerminateProcess(wintypes.HANDLE(process_handle), 1)
            kernel32.WaitForSingleObject(wintypes.HANDLE(process_handle), 5000)
            result['exit_code'] = _exit_code(process_handle)
            return result
        result['resumed'] = True
        start_mono = time.monotonic()
        forced_reason = None
        while True:
            wait = kernel32.WaitForSingleObject(wintypes.HANDLE(process_handle), 200)
            if wait == WAIT_OBJECT_0:
                break
            if wait == WAIT_FAILED:
                forced_reason = 'wait_failed'
                break
            elapsed = time.monotonic() - start_mono
            if elapsed >= timeout_seconds:
                forced_reason = 'timeout'
                break
            if now_utc() >= deadline:
                forced_reason = 'absolute_deadline'
                break
        result['wait_ms'] = int((time.monotonic() - start_mono) * 1000)
        if forced_reason:
            result['timed_out'] = forced_reason in ('timeout', 'absolute_deadline')
            result['forced_stop'] = {'reason': forced_reason, 'utc': utc_now(),
                                     'detail': 'supervision limit reached'}
            try:
                result['job']['active_processes_at_forced_stop'] = _query_active(job)
                result['job']['pids_at_forced_stop'] = _query_job_pids(job)
            except Exception as error:
                result['job']['forced_stop_query_error'] = str(error)
            result['job']['terminated'] = _terminate_job(job)
            kernel32.WaitForSingleObject(
                wintypes.HANDLE(process_handle),
                int(POST_TERMINATE_WAIT_SECONDS * 1000))
            result['job']['active_after_terminate'] = _wait_active_zero(
                job, termination_grace_seconds)[0]
        result['exit_code'] = _exit_code(process_handle)
        try:
            active_at_exit = _query_active(job)
            result['job']['active_processes_at_child_exit'] = active_at_exit
            result['job']['pids_at_child_exit'] = _query_job_pids(job)
        except Exception as error:
            active_at_exit = -1
            result['job']['accounting_error'] = str(error)
            result['forced_stop'] = result.get('forced_stop') or {
                'reason': 'accounting_failed', 'utc': utc_now(),
                'detail': str(error)}
        if not forced_reason and active_at_exit > 0:
            end = time.monotonic() + max(0.0, residual_grace_seconds)
            while time.monotonic() < end and active_at_exit > 0:
                time.sleep(0.1)
                try:
                    active_at_exit = _query_active(job)
                except Exception as error:
                    result['job']['accounting_error'] = str(error)
                    break
            if active_at_exit > 0:
                result['forced_stop'] = {
                    'reason': 'residual_after_exit', 'utc': utc_now(),
                    'detail': 'driver exited but left %d job process(es)'
                              % active_at_exit}
        active_before_close = active_at_exit
        if active_before_close != 0 and not result['job']['terminated']:
            result['job']['terminated'] = _terminate_job(job)
        if active_before_close != 0:
            active_before_close, zero = _wait_active_zero(
                job, termination_grace_seconds)
            result['job']['active_after_terminate'] = active_before_close
            if not zero:
                result['error'] = ('job still had %d active process(es) after '
                                   'TerminateJobObject; closing with KILL_ON_JOB_CLOSE'
                                   % active_before_close)
        result['job']['active_before_close'] = active_before_close
        if active_before_close != 0 and result['job'].get('active_after_terminate') != 0:
            result['job']['close_with_active_processes'] = True
            result['ok'] = False
        result['job']['zero_confirmed_before_close'] = (
            active_before_close == 0
            and not result['job'].get('close_with_active_processes'))
        _close_handle(job['handle'])
        job['closed'] = True
        result['job']['closed'] = True
        result['job'].pop('handle', None)
        job = None
        pids_after = (result['job'].get('pids_at_child_exit')
                      or result['job'].get('pids_at_forced_stop') or [])
        if pids_after:
            result['job']['pids_after_close'] = wait_pids_gone(
                pids_after, timeout=PID_WAIT_SECONDS)
        result['ok'] = (result['forced_stop'] is None
                        and result['exit_code'] == 0
                        and not result['job'].get('close_with_active_processes')
                        and result['error'] is None)
        return result
    except Exception as error:
        result['error'] = str(error)
        result['traceback'] = traceback.format_exc()
        result['ok'] = False
        if child_created and not assigned_confirmed and result.get('forced_stop') is None:
            result['forced_stop'] = {
                'reason': 'pre_assign_exception', 'utc': utc_now(),
                'detail': 'exception before job assignment: %s' % error}
        return result
    finally:
        for handle in (stdout_write, stderr_write, nul_handle,
                       stdout_read, stderr_read):
            if handle:
                _close_handle(handle)
        if child_created and process_handle:
            if job is not None:
                try:
                    _terminate_job(job)
                except Exception:
                    pass
                try:
                    _wait_active_zero(job, TERMINATION_GRACE_SECONDS
                                      if assigned_confirmed else 5.0)
                except Exception:
                    pass
                try:
                    active = _query_active(job)
                    result['job']['finally_active_before_close'] = active
                    if active == 0:
                        result['job']['zero_confirmed_before_close'] = True
                except Exception as error:
                    result['job']['finally_accounting_error'] = str(error)
            # This is the exact child handle just created by this guard.  If it
            # is still alive (including a suspended child that was never
            # assigned to the job), terminate that handle directly.
            try:
                state = kernel32.WaitForSingleObject(
                    wintypes.HANDLE(process_handle), 0)
                if state == WAIT_TIMEOUT:
                    result['job']['finally_child_terminated'] = bool(
                        kernel32.TerminateProcess(
                            wintypes.HANDLE(process_handle), 1))
                    kernel32.WaitForSingleObject(
                        wintypes.HANDLE(process_handle), 5000)
                    if kernel32.WaitForSingleObject(
                            wintypes.HANDLE(process_handle), 0) == WAIT_TIMEOUT:
                        result['job']['finally_child_still_alive'] = True
                else:
                    result['job']['finally_child_already_exited'] = True
            except Exception as error:
                result['job']['finally_child_error'] = str(error)
            result['job']['finally_child_exit_code'] = _exit_code(process_handle)
            if result.get('exit_code') is None:
                result['exit_code'] = result['job']['finally_child_exit_code']
            if not assigned_confirmed and result.get('pid'):
                state = wait_pid_gone(result['pid'], PID_WAIT_SECONDS)
                result['job']['child_pid_state'] = state
                result['job']['child_pid_gone'] = state is False
                result['job']['unassigned_child_terminated'] = state is False
        _close_handle(thread_handle)
        _close_handle(process_handle)
        if job is not None:
            _close_handle(job['handle'])
            result['job']['closed'] = True
            result['job'].pop('handle', None)
        for thread, stats in ((stdout_thread, stdout_stats),
                              (stderr_thread, stderr_stats)):
            if thread is not None and thread.is_alive():
                thread.join(timeout=PIPE_JOIN_SECONDS)
            if stats:
                stats['reader_alive'] = bool(thread and thread.is_alive())
        result['logs'] = {'stdout': stdout_stats, 'stderr': stderr_stats}
        result['finished_utc'] = utc_now()


def read_driver_summary(output: Path) -> dict[str, Any]:
    path = Path(output) / 'summary.json'
    if not path.is_file():
        return {'present': False, 'path': str(path), 'status': 'missing'}
    record = {'present': True, 'path': str(path), 'sha256': sha256_file(path)}
    try:
        value = read_json(path)
        record['status'] = value.get('status')
        record['error'] = value.get('error')
        record['cleanup_error'] = value.get('cleanup_error')
        record['packages_unchanged'] = value.get('packages_unchanged')
        record['clients_restored'] = value.get('clients_restored')
    except Exception as error:
        record['status'] = 'unreadable'
        record['error'] = str(error)
    return record


# --- CLI --------------------------------------------------------------------
def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(
        description='Run one peer-nopath-live run.py case in a Windows Job Object.')
    parser.add_argument('--variant', choices=('baseline', 'candidate'),
                        required=True)
    parser.add_argument('--fps', type=int, choices=(64, 128, 256), required=True)
    parser.add_argument('--seconds', type=float, required=True,
                        help='capture window, 30..120 seconds')
    parser.add_argument('--scenario', choices=SCENARIOS, required=True)
    parser.add_argument('--deadline-utc', required=True)
    parser.add_argument('--timeout', type=float,
                        help='guard wall-clock limit (180..900; default seconds+180)')
    parser.add_argument('--output', type=Path, required=True,
                        help='fresh run.py output directory under this task audit')
    parser.add_argument('--guard-dir', type=Path,
                        help='fresh guard evidence directory (default <output>-guard)')
    parser.add_argument('--module-dir', type=Path,
                        help='candidate module directory (candidate only)')
    parser.add_argument('--candidate-manifest', type=Path,
                        help='Root candidate manifest (candidate only)')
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


def _save_refusal(args: argparse.Namespace, error: Exception) -> str | None:
    """Save an early refusal without creating a case or guard directory."""
    try:
        root = AUDIT / 'nopath-guard-refusals'
        root.mkdir(parents=True, exist_ok=True)
        stem = '%s-%d' % (utc_stamp(), os.getpid())
        path = root / (stem + '.json')
        counter = 0
        while path.exists():
            counter += 1
            path = root / ('%s-%d.json' % (stem, counter))
        write_json(path, {
            'schema': 'qqt-peer-nopath-guard-refusal-v1',
            'created_utc': utc_now(), 'error': str(error),
            'error_type': type(error).__name__,
            'argv': list(sys.argv[1:]),
            'args': {key: str(value) for key, value in vars(args).items()},
        })
        return str(path)
    except Exception:
        return None


def require_qa_desktop() -> dict[str, Any]:
    """QA mode must prove an owned non-input desktop before any lab write.

    The Default (user input) desktop is always refused, and a missing or
    unverifiable desktop fails closed.  This is a read-only identity check
    reusing the reviewed desktop module; it never switches desktops.
    """
    import desktop as desktop_guard
    try:
        identity = desktop_guard.require_owned_desktop(
            expected_name=os.environ.get('QQT_PEERLAB_DESKTOP_NAME'))
    except desktop_guard.DesktopRefusal as error:
        raise GuardRefusal('QA renderer cases require a verified owned hidden '
                           'desktop: %s' % error)
    current = identity.get('current_desktop')
    input_desktop = identity.get('input_desktop')
    require(identity.get('verified') is True,
            'QA renderer case refused: desktop identity is not verified')
    require(identity.get('input_distinct') is True and current,
            'QA renderer case refused: desktop is not distinct from input')
    require(current.casefold() != (input_desktop or '').casefold(),
            'QA renderer case refused: the input desktop can never host a '
            'renderer case')
    return identity


def check_restore_gate(policy: LabPolicy = LAB_POLICY,
                       job_result: Mapping[str, Any] | None = None,
                       scan_fn: Callable[[LabPolicy], Mapping[str, Any]] | None = None
                       ) -> dict[str, Any]:
    """Decide whether lab restoration may write anything.

    The gate is deliberately read-only.  It requires confirmed job accounting
    zero for the assigned path, or a confirmed dead unassigned child for the
    pre-assignment failure paths, plus a fresh exact own-image scan.  Unknown
    or still-live state blocks restoration before any file is written.
    """
    gate: dict[str, Any] = {
        'schema': 'qqt-peer-nopath-guard-restore-gate-v1',
        'created_utc': utc_now(), 'ok': False, 'reasons': [],
        'policy_lab_root': str(policy.lab_root), 'job': {},
        'own_image_scan': None,
    }
    if not job_result:
        gate['reasons'].append('job_result_missing')
        return gate
    job = job_result.get('job') or {}
    gate['job'] = {
        'created': job.get('created'), 'assigned': job.get('assigned'),
        'closed': job.get('closed'),
        'active_before_close': job.get('active_before_close'),
        'zero_confirmed_before_close': job.get('zero_confirmed_before_close'),
        'close_with_active_processes': job.get('close_with_active_processes'),
        'unassigned_child_terminated': job.get('unassigned_child_terminated'),
        'child_pid_gone': job.get('child_pid_gone'),
        'child_pid_state': job.get('child_pid_state'),
    }
    raw_child_created = job_result.get('child_created')
    if not isinstance(raw_child_created, bool):
        gate['reasons'].append('child_created_unknown')
    child_created = raw_child_created is True
    gate['child_created'] = child_created
    if child_created:
        if job.get('created') is not True:
            gate['reasons'].append('job_not_created_for_child')
        if job.get('assigned'):
            if job.get('closed') is not True:
                gate['reasons'].append('assigned_job_not_closed')
            if job.get('zero_confirmed_before_close') is not True:
                gate['reasons'].append('job_active_processes_not_confirmed_zero')
            if job.get('active_before_close') != 0:
                gate['reasons'].append('job_active_before_close=%r'
                                       % job.get('active_before_close'))
            if job.get('close_with_active_processes'):
                gate['reasons'].append('job_closed_with_active_processes')
        else:
            if job.get('unassigned_child_terminated') is not True:
                gate['reasons'].append('unassigned_child_not_confirmed_terminated')
            if job.get('child_pid_gone') is not True:
                gate['reasons'].append('unassigned_child_pid_not_confirmed_gone')
    else:
        if job.get('created') and job.get('active_before_close') not in (None, 0):
            gate['reasons'].append('job_without_child_has_active_processes')
    try:
        scan = (scan_fn or find_client_processes)(policy)
    except Exception as error:
        gate['own_image_scan'] = {'error': str(error)}
        gate['reasons'].append('own_image_scan_error: %s' % error)
        scan = None
    if scan is not None:
        gate['own_image_scan'] = {
            'matches': scan.get('matches'),
            'unreadable': scan.get('unreadable'),
        }
        if scan.get('matches'):
            gate['reasons'].append('owned_client_still_running')
        if scan.get('unreadable'):
            gate['reasons'].append('owned_client_liveness_unknown')
    gate['ok'] = not gate['reasons']
    return gate


def _record_restore(report: dict[str, Any], plan: CasePlan,
                    backup_manifest: Mapping[str, Any],
                    preflight: Mapping[str, Any],
                    job_result: Mapping[str, Any] | None,
                    policy: LabPolicy = LAB_POLICY,
                    scan_fn: Callable[[LabPolicy], Mapping[str, Any]] | None = None
                    ) -> dict[str, Any] | None:
    gate = check_restore_gate(policy, job_result, scan_fn=scan_fn)
    report['restore_gate'] = gate
    write_json(plan.guard_dir / 'restore-gate.json', gate)
    if not gate['ok']:
        report['restore_blocked'] = True
        report['restore_block_reasons'] = gate['reasons']
        try:
            write_json(plan.guard_dir / 'pending-restore.json', {
                'schema': 'qqt-peer-nopath-guard-pending-restore-v1',
                'updated_utc': utc_now(), 'status': 'blocked',
                'block_reasons': gate['reasons'],
                'restore_gate': str(plan.guard_dir / 'restore-gate.json'),
                'backup_manifest': str(plan.guard_dir / 'backup-manifest.json'),
                'plan': plan.as_dict(),
            })
        except Exception:
            pass
        return None
    try:
        restore = restore_allowed(policy, plan.guard_dir,
                                  backup_manifest, preflight, scan_fn=scan_fn)
        report['restore'] = restore
        write_json(plan.guard_dir / 'pending-restore.json', {
            'schema': 'qqt-peer-nopath-guard-pending-restore-v1',
            'updated_utc': utc_now(),
            'status': 'completed' if restore.get('ok') else 'failed',
            'backup_manifest': str(plan.guard_dir / 'backup-manifest.json'),
            'restore': str(plan.guard_dir / 'restore.json'),
            'plan': plan.as_dict(),
        })
        return restore
    except Exception as error:
        report['restore_error'] = str(error)
        try:
            write_json(plan.guard_dir / 'pending-restore.json', {
                'schema': 'qqt-peer-nopath-guard-pending-restore-v1',
                'updated_utc': utc_now(), 'status': 'failed',
                'error': str(error),
                'backup_manifest': str(plan.guard_dir / 'backup-manifest.json'),
                'plan': plan.as_dict(),
            })
        except Exception:
            pass
        return None


def main(argv: Sequence[str] | None = None) -> int:
    parser = _parser()
    args = parser.parse_args(argv)
    try:
        plan = build_plan(args)
    except GuardRefusal as error:
        refusal = _save_refusal(args, error)
        print('peer-nopath-live guard: refused: %s%s'
              % (error, (' [%s]' % refusal) if refusal else ''),
              file=sys.stderr)
        return 2
    report: dict[str, Any] = {
        'schema': 'qqt-peer-nopath-guard-report-v1',
        'started_utc': utc_now(), 'finished_utc': None,
        'status': 'failed', 'error': None, 'plan': plan.as_dict(),
        'run_sha256': sha256_file(RUN), 'preflight': None,
        'backup': None, 'job': None, 'driver': None, 'restore': None,
        'forced_stop': None,
        'limitations': [
            'One supervised single case; this is not a suite and not gameplay acceptance.',
            'The driver summary.json is read, never rewritten; a killed driver stays failed.',
            'Synthetic guard tests use Python process trees, not a real Client/server cleanup.',
            'The guard cannot restore lab files if the guard process itself is hard-killed; pending-restore.json records the exact backups.',
            'A QA renderer case is private-desktop exploration only; its frame '
            'timing and screenshots are never formal D3D8 performance evidence.',
        ],
    }
    try:
        plan.guard_dir.mkdir(parents=True, exist_ok=False)
    except Exception as error:
        print('peer-nopath-live guard: cannot create guard dir: %s' % error,
              file=sys.stderr)
        return 2
    write_json(plan.guard_dir / 'plan.json', plan.as_dict())
    try:
        qa_desktop = (require_qa_desktop()
                      if plan.qa_admission is not None else None)
    except GuardRefusal as error:
        # No lab write has happened yet; record the refusal without a backup.
        report['status'] = 'refused'
        report['error'] = str(error)
        report['qa_desktop'] = {'refused': True, 'error': str(error)}
        write_json(plan.guard_dir / 'pending-restore.json', {
            'schema': 'qqt-peer-nopath-guard-pending-restore-v1',
            'updated_utc': utc_now(), 'status': 'not_launched_no_desktop',
            'error': str(error), 'plan': plan.as_dict(),
        })
        return 2
    report['qa_desktop'] = qa_desktop
    backup_done = False
    preflight = None
    backup_manifest = None
    job_result: dict[str, Any] | None = None
    try:
        preflight = preflight_lab(qa_admission=plan.qa_admission)
        write_json(plan.guard_dir / 'preflight.json', preflight)
        report['preflight'] = preflight
        backup_manifest = backup_allowed(LAB_POLICY, plan.guard_dir, preflight)
        backup_done = True
        report['backup'] = {
            'manifest': str(plan.guard_dir / 'backup-manifest.json'),
            'files': len(backup_manifest['files']),
            'existing': sum(1 for row in backup_manifest['files'] if row['exists']),
        }
        write_json(plan.guard_dir / 'pending-restore.json', {
            'schema': 'qqt-peer-nopath-guard-pending-restore-v1',
            'created_utc': utc_now(), 'status': 'pending',
            'backup_manifest': str(plan.guard_dir / 'backup-manifest.json'),
            'plan': plan.as_dict(),
        })
        try:
            launch_now = now_utc()
            run_deadline = confirm_launch_window(plan, current=launch_now)
        except LaunchWindowRefused as error:
            report['status'] = 'refused'
            report['error'] = str(error)
            report['launch_refused'] = True
            write_json(plan.guard_dir / 'pending-restore.json', {
                'schema': 'qqt-peer-nopath-guard-pending-restore-v1',
                'updated_utc': utc_now(), 'status': 'not_launched_deadline',
                'error': str(error),
                'backup_manifest': str(plan.guard_dir / 'backup-manifest.json'),
                'plan': plan.as_dict(),
            })
            return 2
        report['launch_window'] = {
            'confirmed_utc': utc_now(),
            'job_deadline_utc': iso(run_deadline),
            'effective_stop_utc': iso(min(
                run_deadline,
                launch_now + timedelta(seconds=plan.timeout))),
            'timeout_seconds': plan.timeout,
            'cleanup_reserve_seconds': plan.cleanup_reserve_seconds,
        }
        run_stop = min(run_deadline,
                       launch_now + timedelta(seconds=plan.timeout))
        job_result = run_job(
            plan.argv, timeout_seconds=plan.timeout, deadline=run_stop,
            stdout_path=plan.guard_dir / 'case-stdout.log',
            stderr_path=plan.guard_dir / 'case-stderr.log')
        report['job'] = job_result
        report['forced_stop'] = job_result.get('forced_stop')
        write_json(plan.guard_dir / 'job.json', job_result)
        restore = _record_restore(report, plan, backup_manifest, preflight,
                                  job_result)
        summary = read_driver_summary(plan.output)
        report['driver'] = summary
        job_ok = (job_result.get('ok')
                  and not job_result.get('forced_stop')
                  and job_result.get('exit_code') == 0)
        restore_ok = bool(restore and restore.get('ok'))
        summary_ok = summary.get('status') == 'passed'
        report['status'] = ('passed' if job_ok and restore_ok
                            and summary_ok else 'failed')
        if not job_ok:
            report['error'] = job_result.get('error') or 'job did not finish cleanly'
        elif not restore_ok:
            if report.get('restore_blocked'):
                report['error'] = ('lab restore blocked: %s'
                                   % report.get('restore_block_reasons'))
            elif restore is not None:
                report['error'] = 'lab restore verification failed'
            else:
                report['error'] = ('lab restore failed: %s'
                                   % report.get('restore_error'))
        elif not summary_ok:
            report['error'] = 'driver summary is not passed (status=%r)' % summary.get('status')
    except KeyboardInterrupt:
        report['status'] = 'failed'
        report['error'] = 'guard interrupted'
        report['traceback'] = traceback.format_exc()
        if preflight is not None and backup_done:
            _record_restore(report, plan, backup_manifest, preflight,
                            job_result)
    except Exception as error:
        report['status'] = ('refused' if isinstance(error, GuardRefusal) else 'failed')
        report['error'] = str(error)
        report['traceback'] = traceback.format_exc()
        if preflight is not None and backup_done:
            _record_restore(report, plan, backup_manifest, preflight,
                            job_result)
    finally:
        report['finished_utc'] = utc_now()
        report_path = plan.guard_dir / 'guard-report.json'
        write_json(report_path, report)
        print(json.dumps({'status': report['status'],
                          'report': str(report_path),
                          'output': str(plan.output),
                          'error': report.get('error')},
                         ensure_ascii=False))
    return 0 if report['status'] == 'passed' else (
        2 if report['status'] == 'refused' else 1)


if __name__ == '__main__':
    sys.exit(main())

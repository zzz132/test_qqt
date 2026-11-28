"""Dual-client lost-forest (map 1800) peer autonomy sample harness.

Review draft for Root: it only drives the two disposable clients in
../native-lab (host/guest) against a fresh private 1.31 server on random
loopback ports, enters the first lost-forest stage through the original room
UI, and records the 96-byte real_turn::autonomyDiagnostics ring plus host
flag, scene identity/clock and configured client fps for both roles.

Boundaries (do not widen without a new review):
  * baseline keeps pyd D42 and launcher core 3d8ce8e1; candidate installs the
    Root-provided paired-final pyd/launcher core only into the own clients;
  * every writable server/database/log path is rewritten under --output;
  * only the own PIDs returned by this launch are cleaned up, each verified by
    creation FILETIME and the exact client executable path;
  * no global keyboard/mouse, no SetForegroundWindow, no validation bypass:
    the formal login helper's native admission reply must be 2 ("submitted");
  * no process is started by this file while it is being reviewed.

Usage (Root runs it):
  python scripts/peer-autonomy-live/run.py --variant baseline \
      --server-package <stage-server> --output <fresh dir>
  python scripts/peer-autonomy-live/run.py --variant candidate \
      --module-dir ../candidate/paired-final --fps 128 --seconds 12
"""
import argparse
import ast
import ctypes
from ctypes import wintypes
import importlib.util
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import struct
import subprocess
import sys
import threading
import time
import traceback

TREE = Path(__file__).resolve().parents[2]
WORKSPACE = TREE.parent
LAB = WORKSPACE / 'native-lab'
CANDIDATE = WORKSPACE / 'candidate' / 'paired-final'
DEFAULT_SERVER_PACKAGE = Path(
    r'E:\QQ堂\工作区\版本1.31与旧版禁登-20261112\server-release\打包批次'
    r'\QQTang-Server-1.31-20261112-Formal-PetMood\stage-server'
    r'\QQTang-Server-1.31-20261112-Formal-PetMood')
DEFAULT_NM = Path(r'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\llvm-nm.exe')
DEFAULT_UI_HELPER = LAB / 'tools' / 'qqt-isolated-ui-script.exe'

CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
LOGIN_SHA = '02fe219011471f86d0fe810b4e4db47a67d9104f96e5780e7317552f766917e0'
BASELINE_PYD_SHA = 'd42ae34ccff7ee3e57c29ad44b48e671fd2786c0886a90eaba8c1d707140700c'
BASELINE_CORE_SHA = '3d8ce8e1f4d7feea3456a28a78efd39e8fcd15e623b783cf32b5d2270558c99d'
CANDIDATE_PYD_SHA = 'af40319beb94dfb4054fdfdbb47600612d32803da0a99f1238d2e8a1b6c0bb75'
CANDIDATE_CORE_SHA = 'dc2cf95adf964b033972de01d7aa16711a92ac01a03f60c9b4005838d5084292'
UI_HELPER_SHA = '03f135f9994b3b075753b85e2942a5391c26a34702436d5a92219e66a52328ab'

SCENARIO = 'lost-forest-first-1800'
GAME_TYPE_ADVENTURE = 2
MAP_ID = 1800
CONTINUE_ID = 13
HOST_UIN = 4200001
GUEST_UIN = 4200002
QA_PASSWORD = '123456'
FEATHER_ITEM = 473
FEATHER_INVENTORY = 5
FEATHER_WELCOME_GIFT = 3

GAME_SLOT = 0x80724c          # Client.exe dd27a8 current game pointer slot
FRAME_STATE_SYMBOL = 'qqt_practice_frame_timing::state'
FRAME_STATE_BYTES = 64
FRAME_ENABLED = 0
FRAME_THREAD = 4
FRAME_FPS = 40
FRAME_FREQUENCY = 24


def load_tree_script(name, filename):
    path = TREE / 'scripts' / filename
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


smoke = load_tree_script('peer_autonomy_smoke', 'smoke-server-package.py')
autonomy = load_tree_script('peer_autonomy_capture', 'capture-secondary-autonomy.py')
diagnostics = load_tree_script('peer_autonomy_diagnostics', 'diagnose-client-sync.py')

require = smoke.require
read_json = smoke.read_json
write_json = smoke.write_json
digest = smoke.digest


def utc_stamp():
    return time.strftime('%Y%m%dT%H%M%SZ', time.gmtime())


def utc_now():
    return time.strftime('%Y-%m-%dT%H:%M:%SZ', time.gmtime())


def wait_until(predicate, seconds, message, interval=0.2):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        value = predicate()
        if value:
            return value
        time.sleep(interval)
    raise RuntimeError(message)


def sha256(path):
    return digest(Path(path))


def gbk_text(value):
    if not isinstance(value, str):
        return value
    try:
        return value.encode('latin1').decode('gbk')
    except (UnicodeEncodeError, UnicodeDecodeError):
        return value


# --- original Py2.3 fixture scripts (run inside the copied client) ----------

def state_script(target):
    return """import __builtin__ as qalt_builtin
qalt_file=open(%s,'wb')
def qalt_put(qalt_key,qalt_value):
    qalt_file.write(qalt_key+'='+repr(qalt_value)+'\\n')
qalt_ns_list=[]
def qalt_add(qalt_value):
    qalt_ns=getattr(qalt_value,'func_globals',None)
    if qalt_ns is None: return
    for qalt_seen in qalt_ns_list:
        if qalt_seen is qalt_ns: return
    qalt_ns_list.append(qalt_ns)
for qalt_name in ('CreateRoom','EnterRoom','UserReady','Notify_ChangeReadyButtonStateInWaitingRoom','doUI'):
    qalt_add(globals().get(qalt_name) or qalt_builtin.__dict__.get(qalt_name))
qalt_ns_list.insert(0,globals())
def qalt_read(qalt_key):
    for qalt_ns in qalt_ns_list:
        if qalt_key in qalt_ns: return qalt_ns[qalt_key]
    return '__absent__'
qalt_put('screen',Win_GetCurScreen())
for qalt_key in ('roomID','GameType','isMaster','isMeReady','isRoomReady','practiceMode','ui_createRoomOK','ui_NotifyRoomID','GameState','mapID'):
    qalt_put(qalt_key,qalt_read(qalt_key))
for qalt_widget in ('UI.room.mapName','UI.room.roomName'):
    try: qalt_put(qalt_widget,Win_GetText(qalt_widget))
    except: qalt_put(qalt_widget,'__error__')
try:
    qalt_module=__import__('qqtfeatures')
    qalt_put('practice_status',qalt_module.practice_status())
except: qalt_put('practice_status','__unavailable__')
qalt_file.close()
""" % ('u' + ascii(str(target)))


def nested_script(body, error_file):
    return ('try:\n' + ''.join('    ' + line + '\n' for line in body.splitlines())
            + "except:\n    import sys\n    qalt_err=open(%s,'a')\n"
              "    qalt_err.write(repr(sys.exc_info())+' '+str(sys.exc_info()[1])+'\\n')\n"
              "    qalt_err.close()\n" % ('u' + ascii(str(error_file))))


def parse_state(text):
    result = {}
    for line in text.splitlines():
        if '=' not in line:
            continue
        key, raw = line.split('=', 1)
        try:
            result[key] = ast.literal_eval(re.sub(r'(?<=\d)L\b', '', raw))
        except (ValueError, SyntaxError):
            result[key] = raw
    return result


# --- fixture preparation ----------------------------------------------------

def prepare_server(package, output):
    config_path, config, reservations = smoke.prepare_config(package, output)
    profile = config['player_profile']
    profile['gender'] = 1
    profile['inventory'] = [row for row in profile.get('inventory', [])
                            if int(row['id']) != FEATHER_ITEM]
    profile['inventory'].append({'id': FEATHER_ITEM, 'quantity': FEATHER_INVENTORY})
    gift = config['welcome_gift']
    require(gift.get('enabled') is True, 'packaged welcome gift must remain enabled')
    gift['items'] = [row for row in gift.get('items', [])
                     if int(row['id']) != FEATHER_ITEM]
    gift['items'].append({'id': FEATHER_ITEM, 'quantity': FEATHER_WELCOME_GIFT})
    config['seed_uin'] = HOST_UIN
    config['initial_accounts'] = [
        {'uin': HOST_UIN, 'gender': 1},
        {'uin': GUEST_UIN, 'nickname': '糖二', 'gender': 0},
    ]
    config['capture_packets'] = False
    require(config['client_compatibility']['minimum_launcher_version'] == 10,
            'fixture must require launcher compatibility 10')
    settings_path = Path(config['gm_settings_path'])
    settings = read_json(settings_path)
    settings['client_registration_enabled'] = False
    write_json(settings_path, settings)
    write_json(config_path, config)
    return config_path, config, reservations


def port_map(package_config, fixture_config):
    ports = {}
    for original, fixture in zip(package_config['listeners'], fixture_config['listeners']):
        old = int(original['address'].rsplit(':', 1)[1])
        ports[(original['network'], old)] = int(fixture['address'].rsplit(':', 1)[1])
    return ports


def rewrite_client_endpoints(client_root, ports, fps, backup_root):
    """Only the two disposable client copies: loopback + fixture ports + cap."""
    names = ('DirCfg.ini', 'caserver.ini', 'webserver.ini', 'p2psvrInfo.ini')
    for name in names:
        path = client_root / name
        if not path.exists():
            continue
        original = path.read_bytes()
        backup = backup_root / name
        backup.parent.mkdir(parents=True, exist_ok=True)
        backup.write_bytes(original)
        raw = original.decode('latin1')
        raw = re.sub(r'(?im)^((?:dir|tcp|udp|stun)?ip2?)[ \t]*=[ \t]*[^\r\n]+',
                     r'\1=127.0.0.1', raw)

        def replace_port(match):
            key, old = match.group(1), int(match.group(2))
            network = 'udp' if key.lower() in ('udpport', 'stunport') else 'tcp'
            require((network, old) in ports,
                    'client %s port %d has no isolated listener' % (name, old))
            return key + '=' + str(ports[(network, old)])

        raw = re.sub(r'(?im)^(DirPort|port2?|tcpport|udpport|stunport)\s*=\s*(\d+)',
                     replace_port, raw)
        addresses = re.findall(r'(?im)^(?:dir|tcp|udp|stun)?ip2?\s*=\s*([^\r\n]+)', raw)
        require(addresses and all(value.strip() == '127.0.0.1' for value in addresses),
                'native endpoint was not fenced to loopback: ' + name)
        path.write_bytes(raw.encode('latin1'))
    game_cfg = client_root / 'config/GameCFG.ini'
    require(game_cfg.is_file(), 'client GameCFG.ini is missing')
    original = game_cfg.read_bytes()
    backup = backup_root / 'config' / 'GameCFG.ini'
    backup.parent.mkdir(parents=True, exist_ok=True)
    backup.write_bytes(original)
    raw = original.decode('latin1')
    raw = re.sub(r'(?im)^(\s*limitfps\s*=\s*)\d+', r'\g<1>' + str(fps), raw)
    require(re.search(r'(?im)^\s*limitfps\s*=\s*%d\s*$' % fps, raw) is not None,
            'client frame cap was not rewritten')
    game_cfg.write_bytes(raw.encode('latin1'))


def install_variant(role, role_root, module_dir, variant, backup_root):
    """Copy only the variant's pyd/controller into this own client copy."""
    client_root = role_root / 'runtime/client-patched'
    pyd = client_root / 'qqtfeatures.pyd'
    core = role_root / 'runtime/bin/qqt-launcher-core.exe'
    require(sha256(pyd) == BASELINE_PYD_SHA and sha256(core) == BASELINE_CORE_SHA,
            'own fixture must start with the exact restored baseline pair')
    for path in (pyd, core):
        require(path.is_file(), 'missing own client file: %s' % path)
        backup = backup_root / path.parent.name / path.name
        backup.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(path, backup)
    if variant == 'baseline':
        require(sha256(pyd) == BASELINE_PYD_SHA, 'baseline pyd is not D42')
        require(sha256(core) == BASELINE_CORE_SHA, 'baseline launcher core is not 3d8ce8e1')
        return BASELINE_PYD_SHA, BASELINE_CORE_SHA
    source_pyd = module_dir / 'qqtfeatures.pyd'
    source_core = module_dir / 'qqt-launcher-core.exe'
    for path in (source_pyd, source_core):
        require(path.is_file(), 'candidate module is missing: %s' % path)
    pyd_sha, core_sha = sha256(source_pyd), sha256(source_core)
    require(pyd_sha == CANDIDATE_PYD_SHA, 'candidate pyd SHA mismatch')
    require(core_sha == CANDIDATE_CORE_SHA, 'candidate core SHA mismatch')
    shutil.copy2(source_pyd, pyd)
    shutil.copy2(source_core, core)
    require(sha256(pyd) == pyd_sha and sha256(core) == core_sha,
            'candidate copy into %s did not reproduce its digest' % role)
    return pyd_sha, core_sha


def restore_role(role_root, backup_root, baseline_pyd, baseline_core):
    """Backups are written as originals/<area>/<file>: client-patched|bin."""
    restored = []
    client_root = role_root / 'runtime/client-patched'
    targets = {
        'client-patched': lambda name: client_root / name,
        'bin': lambda name: role_root / 'runtime/bin' / name,
        'config': lambda name: client_root / 'config' / name,
        'package-configs': lambda name: role_root / 'configs' / name,
        '.': lambda name: client_root / name,
    }
    for source in sorted(backup_root.rglob('*')):
        if not source.is_file():
            continue
        relative = source.relative_to(backup_root)
        area = relative.parts[0] if len(relative.parts) > 1 else '.'
        require(area in targets, 'unexpected client backup area: %s' % area)
        target = targets[area](relative.name)
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source, target)
        restored.append(dict(file=str(target), sha256=sha256(target)))
    require(sha256(client_root / 'qqtfeatures.pyd') == baseline_pyd,
            'baseline pyd was not restored')
    require(sha256(role_root / 'runtime/bin/qqt-launcher-core.exe') == baseline_core,
            'baseline launcher core was not restored')
    require(sha256(client_root / 'Client.exe') == CLIENT_SHA,
            'Client.exe changed in the own client copy')
    require(sha256(role_root / 'runtime/bin/qqt-login-immediate.exe') == LOGIN_SHA,
            'formal login helper changed in the own client copy')
    return restored


# --- process/UI helpers ----------------------------------------------------

def run_ui(ctx, role, label, body):
    role_ctx = ctx['clients'][role]
    script = role_ctx['qa'] / (label + '.py')
    text = nested_script(body, role_ctx['qa'] / 'errors.txt')
    # Python 2.3's parser rejects CRLF and the helper caps the script at 0xBFF.
    require(len(text) < 0xBFF - 8, 'fixture script too long: ' + label)
    script.write_text(text, encoding='ascii', newline='\n')
    error_file = role_ctx['qa'] / 'errors.txt'
    previous = error_file.stat().st_size if error_file.exists() else 0
    result = subprocess.run(
        [str(ctx['ui_helper']), '-pid', str(role_ctx['pid']), '-fixture',
         str(role_ctx['role_root']), '-script', str(script)],
        cwd=str(role_ctx['client_root']), capture_output=True,
        creationflags=subprocess.CREATE_NO_WINDOW, timeout=30)
    (role_ctx['out'] / (label + '-helper.txt')).write_bytes(result.stdout + result.stderr)
    require(result.returncode == 0, '%s fixture script failed: %s'
            % (role, result.stderr.decode('utf-8', 'replace')[:800]))
    require(not error_file.exists() or error_file.stat().st_size == previous,
            '%s fixture action raised; inspect errors.txt' % role)


def snapshot(ctx, role, label):
    role_ctx = ctx['clients'][role]
    target = role_ctx['qa'] / ('state-' + label + '.txt')
    if target.exists():
        target.unlink()
    run_ui(ctx, role, 'state-' + label, state_script(target))
    require(target.exists(), '%s native state report missing' % role)
    text = target.read_text(encoding='latin1')
    shutil.copy2(target, role_ctx['out'] / (label + '.txt'))
    state = parse_state(text)
    ctx['report'].setdefault('snapshots', {}).setdefault(role, {})[label] = state
    write_json(ctx['output'] / 'progress.json', ctx['report'])
    print('%s %s screen=%s roomID=%s' % (role, label, state.get('screen'),
                                         state.get('roomID')), flush=True)
    return state


def state_text(state, key):
    return gbk_text(state.get(key))


def verify_client_base(process, role_ctx):
    """The pinned Client.exe is a fixed-base image; GAME_SLOT depends on it."""
    require(process.path == (role_ctx['client_root'] / 'Client.exe').resolve(),
            'PID is not the copied Client.exe')
    loaded = [(base, size) for path, base, size in process.modules()
              if path == (role_ctx['client_root'] / 'Client.exe').resolve()]
    require(len(loaded) == 1 and loaded[0][0] == 0x400000,
            'Client.exe must be loaded exactly at its fixed 0x400000 base')
    return process.read


def create_clients(ctx):
    for role in ('host', 'guest'):
        role_ctx = ctx['clients'][role]
        require((role_ctx['role_root'] / 'runtime/bin/qqt-launch-local.exe').is_file(),
                'missing own launch helper for ' + role)
        launch = role_ctx['out'] / 'launch.json'
        result = subprocess.run(
            [str(role_ctx['role_root'] / 'runtime/bin/qqt-launch-local.exe'),
             '-exe', str(role_ctx['client_root'] / 'Client.exe'),
             '-cwd', str(role_ctx['client_root']), '-tp-free', '-initially-hidden',
             '-disable-ime', '-high-resolution-timer', '-wait', '1s',
             '-out', str(launch)],
            cwd=str(ctx['output']), capture_output=True,
            creationflags=subprocess.CREATE_NO_WINDOW, timeout=45)
        (role_ctx['out'] / 'launch-helper.txt').write_bytes(result.stdout + result.stderr)
        require(result.returncode == 0 and launch.exists(), '%s launch failed' % role)
        value = read_json(launch)
        pid = int(value.get('pid') or 0)
        require(pid > 0 and value.get('running'), '%s launch did not return a live PID' % role)
        process = diagnostics.WindowsProcess(pid)
        try:
            require(process.path == (role_ctx['client_root'] / 'Client.exe').resolve(),
                    '%s PID is not the copied Client.exe' % role)
            created = process.created_filetime
        finally:
            process.close()
        role_ctx.update(pid=pid, created_filetime=created)
        write_json(role_ctx['role_root'] / '.qqt-isolated-ui-fixture.json', {
            'pid': pid,
            'executable': str(role_ctx['client_root'] / 'Client.exe'),
            'sha256': CLIENT_SHA,
        })
        role_ctx['qa'].mkdir(parents=True, exist_ok=True)
        write_json(role_ctx['out'] / 'process.json', {
            'pid': pid, 'created_filetime': created,
            'executable': str(role_ctx['client_root'] / 'Client.exe'),
            'client_sha256': CLIENT_SHA,
        })
        ctx['report'].setdefault('pids', {})[role] = pid
    # No focus/global input: keep the hidden window unless Root asks otherwise.
    if getattr(ctx['args'], 'offscreen', False):
        user = ctypes.WinDLL('user32', use_last_error=True)
        user.GetWindowThreadProcessId.argtypes = [wintypes.HWND, ctypes.POINTER(wintypes.DWORD)]
        user.FindWindowExW.argtypes = [wintypes.HWND, wintypes.HWND, wintypes.LPCWSTR, wintypes.LPCWSTR]
        user.FindWindowExW.restype = wintypes.HWND
        user.ShowWindow.argtypes = [wintypes.HWND, ctypes.c_int]
        user.GetClientRect.argtypes = [wintypes.HWND, ctypes.POINTER(wintypes.RECT)]
        user.GetWindowRect.argtypes = [wintypes.HWND, ctypes.POINTER(wintypes.RECT)]
        user.GetForegroundWindow.restype = wintypes.HWND
        user.SetWindowPos.argtypes = [wintypes.HWND, wintypes.HWND, ctypes.c_int, ctypes.c_int,
                                      ctypes.c_int, ctypes.c_int, ctypes.c_uint]
        for index, role in enumerate(('host', 'guest')):
            pid = ctx['clients'][role]['pid']
            handle = 0
            windows = []
            while True:
                handle = user.FindWindowExW(None, handle, None, None)
                if not handle:
                    break
                owner = wintypes.DWORD()
                user.GetWindowThreadProcessId(handle, ctypes.byref(owner))
                if owner.value == pid:
                    rect = wintypes.RECT()
                    if user.GetClientRect(handle, ctypes.byref(rect)):
                        area = (rect.right - rect.left) * (rect.bottom - rect.top)
                        if area >= 640 * 480:
                            windows.append((area, handle))
            require(windows, 'own native window not found for ' + role)
            _, handle = max(windows)
            right = user.GetSystemMetrics(76) + user.GetSystemMetrics(78)
            x = right + 256 + index * 1600
            require(-32000 < x < 32000, 'offscreen coordinate outside Win32 bounds')
            flags = 0x0010 | 0x0001 | 0x0400  # NOACTIVATE | NOSIZE | ASYNCWINDOWPOS
            before = int(user.GetForegroundWindow() or 0)
            require(user.SetWindowPos(handle, 1, x, 64, 0, 0, flags), 'own window move failed')
            user.ShowWindow(handle, 4)
            require(user.SetWindowPos(handle, 1, x, 64, 0, 0, flags), 'own window move failed')
            rect = wintypes.RECT()
            require(user.GetWindowRect(handle, ctypes.byref(rect)) and rect.left >= right,
                    'own window did not stay outside the virtual desktop')
            after = int(user.GetForegroundWindow() or 0)
            foreground_owner = wintypes.DWORD()
            user.GetWindowThreadProcessId(after, ctypes.byref(foreground_owner))
            ctx['report'].setdefault('offscreen_windows', []).append(
                {'role': role, 'rectangle': [rect.left, rect.top, rect.right, rect.bottom],
                 'foreground_before': before, 'foreground_after': after,
                 'foreground_owner_after': foreground_owner.value})
            own_pids = {value['pid'] for value in ctx['clients'].values()}
            require(before == after or foreground_owner.value not in own_pids,
                    'owned offscreen client unexpectedly became foreground')


def login_clients(ctx, game_address):
    for role, uin in (('host', HOST_UIN), ('guest', GUEST_UIN)):
        role_ctx = ctx['clients'][role]
        admission_file = role_ctx['qa'] / 'runtime-admission.txt'
        admission_reads = []

        def module_admission(mode):
            run_ui(ctx, role, 'runtime-admission',
                   "import qqtfeatures as qalt_admission\n"
                   "qalt_status=qalt_admission.runtime_admission(%d)\n" % mode
                   + "qalt_result=open(%s,'w')\n" % ('u' + ascii(str(admission_file)))
                   + "qalt_result.write(str(qalt_status))\nqalt_result.close()\n")
            status = int(admission_file.read_text(encoding='ascii').strip())
            admission_reads.append(status)
            require(status in (1, 2), '%s strict runtime admission rejected/unknown: %r' % (role, status))
            return status

        initial_admission = module_admission(1)
        if initial_admission != 2:
            wait_until(lambda: module_admission(0) == 2, 30,
                       '%s strict runtime module admission did not clear' % role)
        ctx['report'].setdefault('runtime_module_admission', {})[role] = admission_reads
        out, ready = role_ctx['out'] / 'login.json', role_ctx['out'] / 'login-ready.json'
        login_out = (role_ctx['out'] / 'login-out.txt').open('wb')
        login_err = (role_ctx['out'] / 'login-err.txt').open('wb')
        role_ctx['streams'] = (login_out, login_err)
        handle = subprocess.Popen(
            [str(role_ctx['role_root'] / 'runtime/bin/qqt-login-immediate.exe'),
             '-pid', str(role_ctx['pid']),
             '-trace', str(role_ctx['role_root'] / 'configs/sso-message-trace-stable.json'),
             '-auth-address', game_address, '-out', str(out), '-ready', str(ready),
             '-credential-stdin', '-uin', str(uin), '-single-lobby',
             '-click-timeout', '90s', '-lobby-timeout', '90s',
             '-duration', '15m', '-keep-until-client-exit'],
            cwd=str(role_ctx['client_root']), stdin=subprocess.PIPE,
            stdout=login_out, stderr=login_err,
            creationflags=subprocess.CREATE_NO_WINDOW)
        role_ctx['login'] = handle
        handle.stdin.write(QA_PASSWORD.encode('ascii') + b'\n')
        handle.stdin.close()

        def lobby():
            if ready.exists():
                try:
                    value = read_json(ready)
                except json.JSONDecodeError:
                    value = None
                if value and value.get('stage') in ('lobby_prepared', 'lobby_prepare_failed', 'failed'):
                    return value
            if handle.poll() is not None:
                raise RuntimeError('%s own login helper exited before lobby' % role)
            return None

        value = wait_until(lobby, 120, '%s lobby timeout' % role)
        require(value['stage'] == 'lobby_prepared',
                '%s native login failed: %s' % (role, value.get('error') or value['stage']))
        # The frozen helper writes its final -out report only on exit.
        # Its ready receipt carries authentication while it remains attached.
        result = value
        require(result.get('authenticated') is True
                and int(result.get('authenticated_uin') or 0) == uin,
                '%s authentication did not bind the fresh QA account' % role)
        ctx['report'].setdefault('login', {})[role] = {
            'stage': value['stage'],
            'runtime_module_admission': 2,
            'authenticated': result.get('authenticated'),
            'authenticated_uin': result.get('authenticated_uin'),
            'native_login_submissions': result.get('native_login_submissions'),
        }
    time.sleep(2)


def feather_quantity(database_path):
    with sqlite3.connect(Path(database_path).as_uri() + '?mode=ro', uri=True) as database:
        row = database.execute(
            'SELECT quantity FROM player_inventory WHERE uin=? AND item_id=?',
            (HOST_UIN, FEATHER_ITEM)).fetchone()
    return None if row is None else int(row[0])


def enter_lost_forest(ctx, gm_base):
    state = snapshot(ctx, 'host', '01-lobby')
    require(state.get('screen') == 'selRoom', 'host login did not reach the lobby')
    state = snapshot(ctx, 'guest', '01-lobby')
    require(state.get('screen') == 'selRoom', 'guest login did not reach the lobby')

    # The retail selector calls native SetGameType and updates the Python
    # globals. CreateRoom's 2,1 arguments are not the adventure selector.
    for role in ('host', 'guest'):
        run_ui(ctx, role, '01-adventure-mode', 'ui_SetGameType(2)\n')
    time.sleep(1)

    run_ui(ctx, 'host', '02-create-room',
           "doUI('UI.selRoom.newRoomBtn','OnClick')\n")
    time.sleep(3)
    state = snapshot(ctx, 'host', '03-room-created')
    require(state.get('screen') == 'room', 'host is not in the room screen')
    require(state.get('GameType') == GAME_TYPE_ADVENTURE,
            'host room is not the adventure game type: %r' % state.get('GameType'))
    require(state.get('roomID') == 1,
            'fresh server must create room 1, got %r' % state.get('roomID'))

    run_ui(ctx, 'guest', '04-enter-room', "EnterRoom(1,'')\n")
    time.sleep(3)
    state = snapshot(ctx, 'guest', '05-room-joined')
    require(state.get('screen') == 'room' and state.get('roomID') == 1,
            'guest did not join the same room 1')

    def both_in_room():
        value = smoke.request_json(gm_base, '/gm/api/online-users')
        users = {int(row['uin']): row for row in value.get('users', [])}
        if HOST_UIN not in users or GUEST_UIN not in users:
            return None
        both = [users[HOST_UIN], users[GUEST_UIN]]
        if all(row.get('room_id') == 1 and row.get('room_status') == 'confirmed_room'
               for row in both):
            return value
        return None

    ctx['report']['online_before_start'] = wait_until(
        both_in_room, 30, 'both accounts are not confirmed in room 1')

    run_ui(ctx, 'host', '06-select-map-1800',
           'UserSelMapInRoom(%d,%d)\n' % (MAP_ID, CONTINUE_ID))
    time.sleep(3)
    host_state = snapshot(ctx, 'host', '07-map-selected')
    guest_state = snapshot(ctx, 'guest', '08-guest-map')
    map_text = state_text(host_state, 'UI.room.mapName')
    require('迷失森林' in map_text,
            'native room map label did not become lost forest: %r' % map_text)
    require(state_text(host_state, 'UI.room.mapName') == state_text(guest_state, 'UI.room.mapName'),
            'host and guest do not show the same committed map label')
    ctx['report']['room'] = {
        'room_id': 1, 'host_map_label': map_text,
        'guest_map_label': state_text(guest_state, 'UI.room.mapName'),
    }

    # Guest announces ready first; the owner's start requires every peer ready.
    run_ui(ctx, 'guest', '09-ready', "doUI('UI.room.startBtn','OnClick')\n")
    time.sleep(2)

    def guest_ready():
        value = snapshot(ctx, 'guest', '10-ready-state')
        return value if any(type(value.get(key)) in (bool, int) and value[key] == 1
                            for key in ('isMeReady', 'isRoomReady')) else None

    ready = wait_until(guest_ready, 20,
                       'guest native ready state did not become ready', interval=1.0)
    ctx['report']['ready'] = {
        'guest_isMeReady': ready.get('isMeReady'),
        'guest_isRoomReady': ready.get('isRoomReady'),
    }

    feather_before = feather_quantity(ctx['config']['database_path'])
    require(feather_before is not None and feather_before >= 1,
            'owner has no elf feather before the lost-forest start: %r'
            % (feather_before,))
    ctx['report']['owner_feather_before_start'] = feather_before

    run_ui(ctx, 'host', '11-start', "doUI('UI.room.startBtn','OnClick')\n")
    deadline = time.monotonic() + 60
    screens = {}
    while time.monotonic() < deadline:
        screens = {role: snapshot(ctx, role, '12-game') for role in ('host', 'guest')}
        if all(value.get('screen') == 'game' for value in screens.values()):
            break
        time.sleep(1)
    errors = smoke.json_events(Path(ctx['config']['log_file']))
    rejected = [row for row in errors if row.get('event') == 'room_start_rejected']
    require(all(value.get('screen') == 'game' for value in screens.values()),
            'match did not start; rejected=%r' % [
                row.get('error_context') for row in rejected[-4:]])
    ctx['report']['screens_after_start'] = {
        role: value.get('screen') for role, value in screens.items()}

    practice = {}
    for role, value in screens.items():
        status = value.get('practice_status')
        practice[role] = status
        if isinstance(status, (list, tuple)) and status and int(status[0]) == 1:
            raise RuntimeError('%s reports an active practice mode' % role)
    ctx['report']['practice_status'] = practice

    feather_after = feather_quantity(ctx['config']['database_path'])
    require(feather_after == feather_before - 1,
            'owner feather was not consumed exactly once by the first stage: %r -> %r'
            % (feather_before, feather_after))
    ctx['report']['owner_feather_after_start'] = feather_after


# --- autonomy/scene sampling ----------------------------------------------

def resolve_symbol(nm, pyd, name):
    text = subprocess.run([str(nm), '--defined-only', '--demangle', str(pyd)],
                          check=True, capture_output=True, text=True, timeout=30).stdout
    found = [int(m.group(1), 16) for line in text.splitlines()
             if (m := re.fullmatch(r'\s*([0-9a-fA-F]+)\s+[a-zA-Z]\s+'
                                   + re.escape(name) + r'\s*', line))]
    require(len(found) == 1, 'symbol %s must resolve exactly once' % name)
    return found[0]


def read_u32(read, address):
    data = read(address, 4)
    require(data is not None and len(data) == 4, 'u32 read failed at 0x%X' % address)
    return struct.unpack('<I', data)[0]


def scene_sample(read, frame_address):
    game = read_u32(read, GAME_SLOT)
    if not game:
        return {'status': 'no_scene'}
    require(0x10000 <= game < 0x100000000, 'game pointer outside the x86 space')
    identity = read(game + 0x14, 8)
    require(identity is not None and len(identity) == 8, 'scene identity unreadable')
    game_id, map_id = struct.unpack('<II', identity)
    clock = read_u32(read, game + 0x4b48)
    state = read_u32(read, game + 8)
    local = read_u32(read, game + 0x4b34)
    host_id_raw = read(game + 0x4b3c, 2)
    arbitrator = read_u32(read, game + 0x4b40)
    require(local and arbitrator and host_id_raw is not None and len(host_id_raw) == 2,
            'native local/arbitrator identity is missing')
    local_id_raw = read(local + 0x328, 2)
    arbitrator_id_raw = read(arbitrator + 0x328, 2)
    require(local_id_raw is not None and len(local_id_raw) == 2
            and arbitrator_id_raw == host_id_raw, 'native arbitrator actor ID mismatch')
    require(read_u32(read, GAME_SLOT) == game and read(game + 0x14, 8) == identity
            and read_u32(read, game + 0x4b34) == local
            and read_u32(read, game + 0x4b40) == arbitrator
            and read(game + 0x4b3c, 2) == host_id_raw,
            'native scene ownership changed during the asynchronous sample')
    global_mode_flag = read(0x806a89, 1)
    practice_flag = read(0x85d97c, 1)
    require(global_mode_flag in (b'\0', b'\1') and practice_flag == b'\0',
            'native mode/practice flags are invalid for a real match')
    fps = None
    if frame_address:
        raw = read(frame_address, FRAME_STATE_BYTES)
        if raw is not None and len(raw) == FRAME_STATE_BYTES:
            enabled = raw[FRAME_ENABLED]
            thread = struct.unpack_from('<I', raw, FRAME_THREAD)[0]
            frequency = struct.unpack_from('<q', raw, FRAME_FREQUENCY)[0]
            declared = struct.unpack_from('<I', raw, FRAME_FPS)[0]
            fps = {'enabled': enabled, 'ui_thread': thread,
                   'qpc_frequency': frequency, 'declared': declared}
    return {'status': 'sampled_async', 'game_id': game_id, 'map_id': map_id,
            'scene_state': state, 'scene_clock_ms': clock,
            'hostflag': int(local == arbitrator),
            'host_actor_id': struct.unpack('<H', host_id_raw)[0],
            'local_actor_id': struct.unpack('<H', local_id_raw)[0],
            'global_mode_flag': global_mode_flag[0], 'practice': practice_flag[0],
            'fps': fps}


def capture_role(ctx, role, sample):
    role_ctx = ctx['clients'][role]
    client_root = role_ctx['client_root']
    out = role_ctx['out']
    layout = autonomy.pinned_layout(client_root, role_ctx['pyd_sha'], ctx['nm'])
    process = diagnostics.WindowsProcess(role_ctx['pid'])
    try:
        require(process.path == (client_root / 'Client.exe').resolve(),
                '%s capture PID path mismatch' % role)
        require(process.created_filetime == role_ctx['created_filetime'],
                '%s capture PID creation identity changed' % role)
        modules = process.modules()
        matched = [(base, size) for path, base, size in modules
                   if path == Path(layout['module'])]
        require(len(matched) == 1, '%s pinned pyd must be loaded exactly once' % role)
        base, size = matched[0]
        require(size == layout['image_size'], '%s loaded pyd size mismatch' % role)
        require(autonomy.normalized_header_matches(
            process.read(base, layout['header_probe_bytes']), base, layout),
            '%s loaded pyd header differs from disk' % role)
        code = autonomy.verify_runtime_code(process.read, base, layout)
        game_address, hooks = autonomy.native_binding(
            client_root, modules, process.read, base, layout)
        require(game_address == GAME_SLOT, 'game slot binding moved')
        draw_rva = resolve_symbol(ctx['nm'], Path(layout['module']),
                                  '@_ZL13drawCharacterPvS_@8') - layout['image_base']
        draw_call = process.read(0x4063a2, 5)
        require(draw_call is not None and len(draw_call) == 5 and draw_call[0] == 0xe9,
                'native draw hook is missing')
        draw_target = (0x4063a2 + 5 + struct.unpack_from('<i', draw_call, 1)[0]) & 0xffffffff
        require(draw_target == base + draw_rva, 'native draw hook is not the pinned module')
        hooks.append({'native_rva': 0x63a2, 'bridge': 'drawCharacter', 'module_target_rva': draw_rva})
        frame_address = None
        try:
            frame_rva = resolve_symbol(ctx['nm'], Path(layout['module']), FRAME_STATE_SYMBOL) - layout['image_base']
            require(0 <= frame_rva <= layout['image_size'] - FRAME_STATE_BYTES,
                    'frame timing symbol lies outside the pinned image')
            frame_address = base + frame_rva
        except (RuntimeError, subprocess.SubprocessError) as error:
            sample['fps_symbol_error'] = str(error)
        address = base + layout['symbol_rva']
        reader = autonomy.RingReader()
        records_path = out / 'autonomy-records.jsonl'
        samples_path = out / 'scene-samples.jsonl'
        begin, emitted, next_header, next_scene = time.monotonic(), 0, 0.0, 0.0
        stopped = 'duration_reached'
        with records_path.open('xb') as raw_records, samples_path.open('xb') as raw_scenes:
            bounded = autonomy.BoundedOutput(raw_records, 64 * 1024 * 1024)
            while time.monotonic() - begin < ctx['args'].seconds:
                if not process.alive():
                    stopped = 'process_exited'
                    break
                events = reader.poll(process.read, address)
                for event in events:
                    event['capture_s'] = round(time.monotonic() - begin, 6)
                    if event.get('event') == 'record':
                        # Pointers stay in the private ring capture only.
                        for key in ('game', 'entity', 'sprite', 'controller'):
                            event.pop(key, None)
                        emitted += 1
                    if not bounded.emit(event):
                        stopped = 'output_byte_limit'
                        break
                if stopped != 'duration_reached':
                    break
                elapsed = time.monotonic() - begin
                if elapsed >= next_scene:
                    value = scene_sample(process.read, frame_address)
                    value['capture_s'] = round(elapsed, 6)
                    # Live actor pointers stay in memory; samples keep only
                    # derived flags/identities and the scene identity/clock.
                    public = dict(value)
                    for key in ('local_player', 'host_actor'):
                        public.pop(key, None)
                    raw_scenes.write((json.dumps(public, separators=(',', ':')) + '\n').encode())
                    raw_scenes.flush()
                    sample.setdefault('scene_samples', []).append(public)
                    next_scene = elapsed + 1.0
                if elapsed >= next_header:
                    bounded.emit(dict(event='header', capture_s=round(elapsed, 6),
                                      non_atomic_counters=reader.last_header,
                                      reader=reader.summary()))
                    raw_records.flush()
                    next_header = elapsed + 1.0
                remaining = ctx['args'].seconds - (time.monotonic() - begin)
                if remaining > 0:
                    time.sleep(min(0.01, remaining))
            end = dict(event='end', schema=autonomy.SCHEMA, utc=autonomy.utc(),
                       reason=stopped, seconds=round(time.monotonic() - begin, 6),
                       emitted_records=emitted, reader=reader.summary())
            bounded.emit(end, final=True)
        sample['autonomy'] = {
            'capture_file': str(records_path),
            'module_sha256': layout['sha256'],
            'symbol': layout['symbol'],
            'symbol_rva': layout['symbol_rva'],
            'record_bytes': layout['record_bytes'],
            'capacity': layout['capacity'],
            'runtime_code_sections': code,
            'installed_hooks': hooks,
            'end': end,
        }
        sample['frame_state_rva'] = (frame_address - base) if frame_address else None
        scene = sample.get('scene_samples') or []
        require(len(scene) >= 2, '%s scene sampling produced too few samples' % role)
        require(all(row.get('status') == 'sampled_async' for row in scene),
                '%s scene sampling was incomplete: %r' % (role, scene))
        hostflags = {row.get('hostflag') for row in scene}
        require(len(hostflags) == 1, '%s host flag changed during the sample' % role)
        sample['hostflag'] = hostflags.pop()
        require(sample['hostflag'] == (1 if role == 'host' else 0),
                '%s is not the expected real host/guest role' % role)
        if role == 'guest':
            require(emitted > 0 and reader.last_header.get('draws', 0) > 0,
                    'guest produced no live autonomy draw records')
        maps = {(row.get('game_id'), row.get('map_id')) for row in scene
                if row.get('status') == 'sampled_async'}
        require(maps == {tuple(ctx['report']['scene_identity'])},
                '%s scene identity differs from the started match: %r' % (role, maps))
        clocks = [row['scene_clock_ms'] for row in scene if 'scene_clock_ms' in row]
        require(len(clocks) >= 2, '%s scene clock is unavailable' % role)
        advanced = (clocks[-1] - clocks[0]) & 0xFFFFFFFF
        require(0 < advanced < 0x80000000,
                '%s scene clock did not advance during the sample: %r' % (role, advanced))
        sample['scene'] = {
            'game_id': ctx['report']['scene_identity'][0],
            'map_id': ctx['report']['scene_identity'][1],
            'scene_clock_start_ms': clocks[0],
            'scene_clock_end_ms': clocks[-1],
            'scene_clock_advanced_ms': advanced,
            'scene_state': scene[-1].get('scene_state'),
        }
        declared = [row['fps']['declared'] for row in scene
                    if row.get('fps') and row['fps'].get('enabled')]
        sample['fps'] = {'configured': ctx['args'].fps,
                         'observed': sorted(set(declared))}
        if declared:
            require(set(declared) == {ctx['args'].fps},
                    '%s observed frame cap %r differs from --fps %d'
                    % (role, sorted(set(declared)), ctx['args'].fps))
        else:
            sample['fps']['note'] = 'frame timing state unavailable; cap not observed'
            raise RuntimeError('frame timing state unavailable; frame cap not verified')
        sample['autonomy']['records'] = emitted
        sample['status'] = 'sampled'
    finally:
        process.close()


def sample_scene(ctx):
    """Read the started match identity once, before the ring capture."""
    read = None
    role_ctx = ctx['clients']['host']
    process = diagnostics.WindowsProcess(role_ctx['pid'])
    try:
        read = verify_client_base(process, role_ctx)
        value = scene_sample(read, None)
    finally:
        process.close()
    require(value.get('status') == 'sampled_async' and value.get('map_id') == MAP_ID,
            'started scene is not lost forest 1800: %r' % value)
    ctx['report']['scene_identity'] = [value['game_id'], value['map_id']]
    ctx['report']['scene_first'] = value


def capture_both(ctx):
    samples = {}
    threads = []
    failures = {}

    def worker(role):
        sample = {'schema': 'qqt-peer-autonomy-live-sample-v1',
                  'scenario': SCENARIO, 'variant': ctx['args'].variant, 'role': role,
                  'client_sha256': CLIENT_SHA,
                  'pyd_sha256': ctx['clients'][role]['pyd_sha'],
                  'launcher_core_sha256': ctx['clients'][role]['core_sha'],
                  'pid': ctx['clients'][role]['pid'],
                  'created_filetime': ctx['clients'][role]['created_filetime'],
                  'practice_status': ctx['report'].get('practice_status', {}).get(role),
                  'requested_seconds': ctx['args'].seconds,
                  'started_utc': utc_now()}
        samples[role] = sample
        try:
            capture_role(ctx, role, sample)
        except BaseException as error:  # surfaced in the main thread
            failures[role] = error
            sample['status'] = 'failed'
            sample['error'] = str(error)
            sample['traceback'] = traceback.format_exc()

    for role in ('host', 'guest'):
        thread = threading.Thread(target=worker, args=(role,), name='sample-' + role)
        threads.append(thread)
        thread.start()
    for thread in threads:
        thread.join(180)
    require(all(not thread.is_alive() for thread in threads),
            'autonomy capture thread did not finish')
    require(not failures, 'autonomy capture failed: %r' % failures)
    require(all(sample.get('status') == 'sampled' for sample in samples.values()),
            'autonomy sample is incomplete: %r'
            % {role: sample.get('status') for role, sample in samples.items()})
    require({sample.get('hostflag') for sample in samples.values()} == {0, 1},
            'the two clients did not report one real host and one peer: %r'
            % {role: sample.get('hostflag') for role, sample in samples.items()})
    for role, sample in samples.items():
        write_json(ctx['clients'][role]['out'] / 'sample.json', sample)
    ctx['report']['samples'] = samples


# --- cleanup ---------------------------------------------------------------

def stop_client(ctx, role):
    role_ctx = ctx['clients'].get(role, {})
    pid = role_ctx.get('pid')
    if not pid:
        return None
    record = {'pid': pid, 'stopped': False}
    kernel = ctypes.WinDLL('kernel32', use_last_error=True)
    kernel.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
    kernel.OpenProcess.restype = wintypes.HANDLE
    kernel.QueryFullProcessImageNameW.argtypes = [wintypes.HANDLE, wintypes.DWORD,
                                                  wintypes.LPWSTR, ctypes.POINTER(wintypes.DWORD)]
    kernel.GetProcessTimes.argtypes = [wintypes.HANDLE] + [ctypes.POINTER(wintypes.FILETIME)] * 4
    kernel.TerminateProcess.argtypes = [wintypes.HANDLE, wintypes.UINT]
    kernel.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
    kernel.CloseHandle.argtypes = [wintypes.HANDLE]
    handle = kernel.OpenProcess(0x100000 | 0x1000 | 0x0400 | 0x0001, False, pid)
    if not handle:
        record['reason'] = 'own process is already gone'
        return record
    try:
        path = ctypes.create_unicode_buffer(32768)
        size = wintypes.DWORD(len(path))
        times = [wintypes.FILETIME() for _ in range(4)]
        ok_path = kernel.QueryFullProcessImageNameW(handle, 0, path, ctypes.byref(size))
        ok_times = kernel.GetProcessTimes(handle, *[ctypes.byref(t) for t in times])
        created = (times[0].dwHighDateTime << 32) | times[0].dwLowDateTime
        if (ok_path and Path(path.value).resolve()
                == (role_ctx['client_root'] / 'Client.exe').resolve()
                and ok_times and created == role_ctx['created_filetime']):
            require(kernel.TerminateProcess(handle, 0) != 0,
                    '%s own client terminate failed' % role)
            require(kernel.WaitForSingleObject(handle, 5000) == 0,
                    '%s own client did not exit before file restoration' % role)
            record['stopped'] = True
        else:
            record['reason'] = 'exact path/creation identity check refused'
    finally:
        kernel.CloseHandle(handle)
    return record


def cleanup(ctx):
    summary = ctx['report']
    for role in ('guest', 'host'):
        try:
            summary.setdefault('cleanup', {})[role] = stop_client(ctx, role)
        except Exception as error:
            summary.setdefault('cleanup', {})[role] = {'error': str(error)}
    for role in ('host', 'guest'):
        helper = ctx['clients'].get(role, {}).get('login')
        if helper is None:
            continue
        try:
            helper.wait(timeout=30)
        except subprocess.TimeoutExpired:
            helper.terminate()
            helper.wait(timeout=10)
            summary['cleanup'].setdefault('login_terminated', []).append(role)
        finally:
            for stream in ctx['clients'][role].get('streams', ()):
                stream.close()
    server = ctx.get('server')
    if server is not None and server.poll() is None:
        summary['stop_event'] = smoke.signal_own_stop(server.pid)
        try:
            server.wait(timeout=40)
        except subprocess.TimeoutExpired:
            server.terminate()
            server.wait(timeout=10)
            summary['cleanup']['server_terminated'] = True
    if server is not None:
        summary['server_exit_code'] = server.returncode
    if ctx.get('clients'):
        time.sleep(2)  # termination is asynchronous; no file may stay mapped
        restored = {}
        for role in ('host', 'guest'):
            role_ctx = ctx['clients'].get(role) or {}
            if not role_ctx.get('pyd_sha'):
                continue
            try:
                restored[role] = restore_role(
                    role_ctx['role_root'],
                    role_ctx['out'] / 'originals',
                    BASELINE_PYD_SHA, BASELINE_CORE_SHA)
                for created_path in role_ctx.get('created_package_configs', []):
                    require(created_path.parent == role_ctx['role_root'] / 'configs',
                            'created config escaped the own fixture')
                    created_path.unlink(missing_ok=True)
                write_json(role_ctx['role_root'] / '.qqt-isolated-ui-fixture.json', {
                    'pid': 0,
                    'executable': str(role_ctx['client_root'] / 'Client.exe'),
                    'sha256': CLIENT_SHA,
                })
            except Exception as error:
                restored[role] = {'error': str(error)}
                summary['status'] = 'failed'
        summary['clients_restored'] = restored
    user = ctypes.WinDLL('user32')
    user.GetForegroundWindow.restype = wintypes.HWND
    summary['foreground_after'] = int(user.GetForegroundWindow() or 0)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--variant', choices=('baseline', 'candidate'), required=True)
    parser.add_argument('--module-dir', type=Path,
                        help='candidate paired-final pyd/launcher core (candidate only)')
    parser.add_argument('--server-package', type=Path, default=DEFAULT_SERVER_PACKAGE)
    parser.add_argument('--host-client', type=Path, default=LAB / 'host')
    parser.add_argument('--guest-client', type=Path, default=LAB / 'guest')
    parser.add_argument('--ui-helper', type=Path, default=DEFAULT_UI_HELPER)
    parser.add_argument('--nm', type=Path, default=DEFAULT_NM)
    parser.add_argument('--output', type=Path,
                        default=WORKSPACE / 'audit/live' / ('%s-1800-%s' % (utc_stamp(), 'run')))
    parser.add_argument('--fps', type=int, choices=(64, 128, 256), default=256)
    parser.add_argument('--seconds', type=float, default=10,
                        help='autonomy sample window per client (6..20)')
    parser.add_argument('--offscreen', action='store_true',
                        help='opt-in: show own hidden window without activation and move it offscreen')
    args = parser.parse_args()
    require(os.name == 'nt', 'Windows native clients are required')
    require(6 <= args.seconds <= 20, '--seconds must stay in 6..20')
    if args.variant == 'candidate':
        require(args.module_dir is not None, 'candidate requires --module-dir')
        args.module_dir = args.module_dir.resolve()
    else:
        require(args.module_dir is None, 'baseline keeps D42/3d8ce8e1; omit --module-dir')

    server_pkg = args.server_package.resolve()
    output = args.output.resolve()
    require(server_pkg.is_dir() and (server_pkg / 'configs/server-directory-local-ui.json').is_file(),
            'server package is incomplete')
    require(not output.exists(), 'use a fresh output directory')
    require(output.is_relative_to((WORKSPACE / 'audit/live').resolve()),
            'output must be a new child of this task audit/live directory')
    require(not output.is_relative_to(server_pkg), 'output must stay outside the released package')
    for role_root in (args.host_client.resolve(), args.guest_client.resolve()):
        require(role_root.is_dir(), 'missing own client: %s' % role_root)
        require(not output.is_relative_to(role_root), 'output must stay outside the own client')
    require(args.host_client.resolve() == (LAB / 'host').resolve()
            and args.guest_client.resolve() == (LAB / 'guest').resolve(),
            'only this task owned native-lab/host and guest may be modified')
    for role_root in (args.host_client.resolve(), args.guest_client.resolve()):
        marker = read_json(role_root / '.qqt-isolated-ui-fixture.json')
        require(marker.get('pid') == 0 and marker.get('sha256') == CLIENT_SHA,
                'own fixture is not marked idle with the pinned Client')
    proc = subprocess.run(['powershell.exe', '-NoProfile', '-Command',
                           "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; Get-CimInstance Win32_Process -Filter \"Name='Client.exe'\" | Select-Object ExecutablePath | ConvertTo-Json -Compress"],
                          capture_output=True, timeout=20, check=True,
                          creationflags=subprocess.CREATE_NO_WINDOW)
    rows = json.loads(proc.stdout.decode('utf-8-sig').strip() or '[]')
    if isinstance(rows, dict):
        rows = [rows]
    own_images = {(args.host_client / 'runtime/client-patched/Client.exe').resolve(),
                  (args.guest_client / 'runtime/client-patched/Client.exe').resolve()}
    require(not any(row.get('ExecutablePath') and Path(row['ExecutablePath']).resolve() in own_images
                    for row in rows), 'an owned fixture Client is already running')
    require(args.nm.is_file(), 'llvm-nm is required')
    require(args.ui_helper.is_file(), 'isolated UI helper is required')
    require(sha256(args.ui_helper) == UI_HELPER_SHA,
            'isolated UI helper SHA mismatch')

    output.mkdir(parents=True)
    report = {'status': 'failed', 'started_utc': utc_now(),
              'scenario': SCENARIO, 'variant': args.variant, 'output': str(output),
              'fps': args.fps, 'seconds': args.seconds,
              'behavior': 'own host/guest copies only; private loopback server; '
                          'original room UI; no global input or focus change',
              'ui_helper': {'path': str(args.ui_helper), 'sha256': sha256(args.ui_helper)},
              'limitations': [
                  'Samples describe observed scalar/scene/ring data, not visual acceptance.',
                  'The 96-byte ring carries no pointer-free callback provenance.',
                  'Root must review the candidate/core pairing before running.']}
    ctx = {'args': args, 'output': output, 'report': report, 'nm': args.nm,
           'ui_helper': args.ui_helper, 'clients': {}}
    open_files = []
    reservations = []
    package_baseline = None
    user = ctypes.WinDLL('user32')
    user.GetForegroundWindow.restype = wintypes.HWND
    report['foreground_before'] = int(user.GetForegroundWindow() or 0)
    try:
        for role, key in (('host', 'host_client'), ('guest', 'guest_client')):
            role_root = getattr(args, key).resolve()
            client_root = (role_root / 'runtime/client-patched').resolve()
            out = output / 'clients' / role
            out.mkdir(parents=True)
            pin = {
                'role_root': role_root, 'client_root': client_root,
                'out': out, 'qa': role_root / 'qa', 'pid': 0,
                'login': None}
            require(sha256(client_root / 'Client.exe') == CLIENT_SHA,
                    '%s Client.exe is not dd27a8' % role)
            require(sha256(role_root / 'runtime/bin/qqt-login-immediate.exe') == LOGIN_SHA,
                    '%s formal login helper is not 02fe2190' % role)
            pin['pyd_sha'], pin['core_sha'] = install_variant(
                role, role_root, args.module_dir, args.variant, out / 'originals')
            ctx['clients'][role] = pin
        report['pins'] = {
            'client_sha256': CLIENT_SHA, 'login_helper_sha256': LOGIN_SHA,
            'ui_helper_sha256': sha256(args.ui_helper),
            'baseline_pyd_sha256': BASELINE_PYD_SHA,
            'baseline_launcher_core_sha256': BASELINE_CORE_SHA}
        if args.variant == 'candidate':
            report['pins']['candidate_pyd_sha256'] = ctx['clients']['host']['pyd_sha']
            report['pins']['candidate_launcher_core_sha256'] = ctx['clients']['host']['core_sha']
            checker = args.module_dir / 'qqt-module-check.exe'
            if checker.is_file():
                report['pins']['module_check_sha256'] = sha256(checker)
        write_json(output / 'run.json', report)

        package_config = read_json(server_pkg / 'configs/server-directory-local-ui.json')
        config_path, config, reservations = prepare_server(server_pkg, output)
        ctx['config'] = config
        report['config_path'] = str(config_path)
        ports = port_map(package_config, config)
        report['listeners'] = [dict(name=row['name'], address=row['address'])
                               for row in config['listeners']]
        for role in ('host', 'guest'):
            pin = ctx['clients'][role]
            rewrite_client_endpoints(pin['client_root'], ports, args.fps,
                                     pin['out'] / 'originals')
            package_configs = pin['role_root'] / 'configs'
            config_backup = pin['out'] / 'originals/package-configs'
            config_backup.mkdir(parents=True)
            pin['created_package_configs'] = []
            for name in ('network.json', 'server-directory-local-ui.json'):
                target = package_configs / name
                if target.exists():
                    shutil.copy2(target, config_backup / name)
                else:
                    pin['created_package_configs'].append(target)
            shutil.copy2(output / 'network.json', package_configs / 'network.json')
            role_config = json.loads(json.dumps(config))
            role_config['client_root'] = str(pin['client_root'])
            write_json(package_configs / 'server-directory-local-ui.json', role_config)
        game_address = next(row['address'] for row in config['listeners']
                            if row['name'] == 'directory-game-capture')
        report['game_address'] = game_address
        gm_base = 'http://' + config['gm_http_address']
        for name in ('server-out.jsonl', 'server-err.txt'):
            open_files.append((output / name).open('wb'))
        for reservation in reservations:
            reservation.close()
        reservations.clear()
        server_exe = server_pkg / 'runtime/bin/qqt-server-local.exe'
        require(server_exe.is_file(), 'server executable is missing')
        report['server_sha256'] = sha256(server_exe)
        package_baseline = smoke.snapshot(server_pkg)
        server = subprocess.Popen(
            [str(server_exe), '-config', str(config_path)], cwd=str(output),
            stdin=subprocess.DEVNULL, stdout=open_files[0], stderr=open_files[1],
            creationflags=subprocess.CREATE_NO_WINDOW)
        ctx['server'] = server
        report['server_pid'] = server.pid

        def server_ready():
            require(server.poll() is None, 'private server exited before ready')
            return next((row for row in smoke.json_events(output / 'server-out.jsonl')
                         if row.get('event') == 'server_ready'), None)

        ready = wait_until(server_ready, 120, 'private server readiness timeout')
        for entry in ready.get('addresses', []):
            require(entry['address'].startswith('127.0.0.1:'),
                    'non-loopback listener: %s' % entry)
        report['server_ready'] = ready

        create_clients(ctx)
        login_clients(ctx, game_address)
        enter_lost_forest(ctx, gm_base)
        sample_scene(ctx)
        capture_both(ctx)
        report['status'] = 'passed'
    except Exception as error:
        report['error'] = str(error)
        report['traceback'] = traceback.format_exc()
    finally:
        for reservation in reservations:
            reservation.close()
        try:
            cleanup(ctx)
        except Exception as error:
            report['cleanup_error'] = str(error)
            report['status'] = 'failed'
        for stream in open_files:
            stream.close()
        if not ctx.get('config'):
            for path, value in (('run.json', report),):
                write_json(output / path, value)
        report['finished_utc'] = utc_now()
        report['packages_unchanged'] = None
        if package_baseline is not None:
            report['packages_unchanged'] = package_baseline == smoke.snapshot(server_pkg)
            if not report['packages_unchanged']:
                report['status'] = 'failed'
                report['error'] = 'released server package changed during the run'
        write_json(output / 'summary.json', report)
    print(json.dumps({'status': report['status'], 'summary': str(output / 'summary.json'),
                      'error': report.get('error')}, ensure_ascii=False))
    return 0 if report['status'] == 'passed' else 1


if __name__ == '__main__':
    sys.exit(main())

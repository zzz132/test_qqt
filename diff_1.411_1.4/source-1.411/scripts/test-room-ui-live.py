"""Exercise room titles in a new hidden native client and a private server.

All writable paths, test accounts and loopback ports are isolated. The script
never attaches to an existing Client: only the PID returned from this launch
is given to the guarded GUI-thread helper. No foreground activation or global
keyboard/mouse input is used. Released packages are read only.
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
import subprocess
import time

spec = importlib.util.spec_from_file_location('package_smoke', Path(__file__).with_name('smoke-server-package.py'))
smoke = importlib.util.module_from_spec(spec)
spec.loader.exec_module(smoke)


def wait_until(predicate, seconds, message):
    deadline = time.monotonic() + seconds
    while time.monotonic() < deadline:
        value = predicate()
        if value:
            return value
        time.sleep(0.2)
    raise RuntimeError(message)


def state_script(filename):
    return """import __builtin__, sys
f=open(%s,'w')
f.write('screen='+repr(Win_GetCurScreen())+'\\n')
for k in ('roomID','GameType','CreateRoom','EnterRoom','LeaveRoom','ui_NotifyRoomID','ui_createRoomOK','UI_children_selRoom','UI_children_room'):
    v=globals().get(k,__builtin__.__dict__.get(k,'absent'))
    f.write(k+'='+repr(v)+'\\n')
    if hasattr(v,'func_globals'):
        f.write(k+'.roomID='+repr(v.func_globals.get('roomID','absent'))+'\\n')
try:
    f.write('title='+repr(Win_GetText('UI.room.roomName'))+'\\n')
except:
    f.write('title_error='+repr(sys.exc_info()[1])+'\\n')
f.close()
""" % ('u' + ascii(str(filename)))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--server-package', type=Path, required=True)
    parser.add_argument('--client-package', type=Path, required=True)
    parser.add_argument('--probe', type=Path, required=True)
    parser.add_argument('--ui-helper', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    parser.add_argument('--today-adventure', action='store_true', help='verify the authoritative daily-map room label')
    parser.add_argument('--server-exe', type=Path, help='candidate server; all accounts and listeners remain isolated')
    parser.add_argument('--features', type=Path, help='candidate native features copied only into the disposable client')
    parser.add_argument('--server-client-root', type=Path, help='read-only client catalog paired with the candidate server')
    parser.add_argument('--commodity-ini', type=Path, help='generated catalog installed only in a read-only fixture overlay')
    parser.add_argument('--catalog-patch', type=Path, help='reviewed item/pet metadata copied into the disposable client')
    parser.add_argument('--rooms', type=int, choices=(2, 400), default=2,
                        help='create the second or last room in the native client')
    args = parser.parse_args()
    server_pkg, client_pkg = args.server_package.resolve(), args.client_package.resolve()
    output = args.output.resolve()
    smoke.require(os.name == 'nt', 'Windows native client required')
    smoke.require(not output.exists() and not output.is_relative_to(server_pkg) and not output.is_relative_to(client_pkg), 'use a new output outside both packages')
    output.mkdir(parents=True)
    def inputs_snapshot():
        if not args.today_adventure:
            return {'server':smoke.snapshot(server_pkg), 'client':smoke.snapshot(client_pkg)}
        # An installed client may be running. Compare the read-only build
        # inputs, not other players' changing logs or account databases.
        inputs = [server_pkg / 'configs/server-directory-local-ui.json', server_pkg / 'runtime/bin/qqt-server-local.exe']
        inputs += [client_pkg / 'runtime/client-patched' / name for name in
                   ('Client.exe', 'Core.dll', 'QQTSection.dll', 'python23.dll', 'qqtfeatures.pyd', 'res/uiRes/uiRoom.pyc', 'res/uiRes/uiMain.pyc')]
        return {str(path): smoke.digest(path) for path in inputs}
    package_baseline = inputs_snapshot()
    # Runtime admission resolves the controller relative to qqtfeatures.pyd
    # and checks that the process belongs to the controller's package root.
    copied_client = output / 'runtime/client-patched'
    shutil.copytree(client_pkg / 'runtime/client-patched', copied_client)
    for name in ('runtime/bin/qqt-launcher-core.exe', 'configs/server-directory-local-ui.json'):
        target = output / name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(client_pkg / name, target)
    if args.features:
        shutil.copy2(args.features.resolve(), copied_client / 'qqtfeatures.pyd')
    if args.catalog_patch:
        for name in ('object/itemCFG.py', 'object/commodityCFG.py', 'config/PetCfg.ini'):
            shutil.copy2(args.catalog_patch.resolve() / name, copied_client / name)
    if args.today_adventure:
        patch_spec = importlib.util.spec_from_file_location('room_feature_patch', Path(__file__).with_name('patch-python23-feature-ui.py'))
        patcher = importlib.util.module_from_spec(patch_spec)
        patch_spec.loader.exec_module(patcher)
        import sys
        sys.path.insert(0, str(Path(__file__).resolve().parent.parent / 'build-assets/pytools'))
        for module in ('uiMain', 'uiRoom'):
            path = copied_client / 'res/uiRes' / (module + '.pyc')
            source = Path(__file__).parent / 'feature-ui' / (module + '.py')
            patcher.patch(path, source)
            patcher.verify(path, source)
    config_path, config, reservations = smoke.prepare_config(server_pkg, output)
    if args.server_client_root:
        config['client_root'] = str(args.server_client_root.resolve())
    if args.catalog_patch:
        config['client_root'] = str(copied_client)
    if args.commodity_ini:
        config['client_root'] = str(smoke.prepare_client_catalog_overlay(Path(config['client_root']), args.commodity_ini.resolve(), output))
    config['welcome_gift']['enabled'] = False
    settings_path = Path(config['gm_settings_path'])
    settings = smoke.read_json(settings_path)
    settings.update(client_registration_enabled=True, registration_mode='direct', registration_ip_limit=args.rooms+1)
    smoke.write_json(settings_path, settings)
    smoke.write_json(config_path, config)
    original_config = smoke.read_json(server_pkg / 'configs/server-directory-local-ui.json')
    ports = {}
    for original, fixture in zip(original_config['listeners'], config['listeners']):
        ports[(original['network'], int(original['address'].rsplit(':',1)[1]))] = int(fixture['address'].rsplit(':',1)[1])
    for name in ('DirCfg.ini', 'caserver.ini', 'webserver.ini', 'p2psvrInfo.ini'):
        path = copied_client / name
        raw = path.read_bytes().decode('latin1')
        raw = re.sub(r'(?im)^((?:dir|tcp|udp|stun)?ip2?)[ \t]*=[ \t]*[^\r\n]+', r'\1=127.0.0.1', raw)
        def replace_port(match):
            key, old = match.group(1), int(match.group(2))
            network = 'udp' if key.lower() in ('udpport','stunport') else 'tcp'
            smoke.require((network, old) in ports, 'unknown native configured port')
            return key + '=' + str(ports[(network, old)])
        raw = re.sub(r'(?im)^(DirPort|port2?|tcpport|udpport|stunport)\s*=\s*(\d+)', replace_port, raw)
        path.write_bytes(raw.encode('latin1'))
    game_address = next(row['address'] for row in config['listeners'] if row['name'] == 'directory-game-capture')
    server = probe = login = None
    native_pid = None
    report = {'status': 'failed', 'source_revision': smoke.read_json(client_pkg / 'release-manifest.json')['source_revision'], 'game_address': game_address,
              'behavior': 'new hidden native client; original CreateRoom/EnterRoom/LeaveRoom; private accounts/database; no foreground or global input'}
    server_executable = args.server_exe.resolve() if args.server_exe else server_pkg / 'runtime/bin/qqt-server-local.exe'
    report['server_sha256'] = smoke.digest(server_executable)
    report['features_sha256'] = smoke.digest(copied_client / 'qqtfeatures.pyd')
    open_files = []
    user = ctypes.WinDLL('user32', use_last_error=True)
    user.GetForegroundWindow.restype = wintypes.HWND
    report['foreground_before'] = int(user.GetForegroundWindow() or 0)
    def run_script(label, script):
        path = output / (label + '.py')
        # The guarded pending callback evaluates in the native UI frame's
        # globals rather than the different __main__ / login namespaces.
        error_file = output / 'qa-script-error.txt'
        previous_error_size = error_file.stat().st_size if error_file.exists() else 0
        nested = 'try:\n' + ''.join('    '+line+'\n' for line in script.splitlines()) + "except:\n    import sys\n    e=open(%s,'a')\n    e.write(repr(sys.exc_info())+' '+str(sys.exc_info()[1])+'\\n')\n    e.close()\n" % ('u' + ascii(str(error_file)))
        # Python 2.3's string parser does not accept Windows CRLF input.
        path.write_text(nested, encoding='ascii', newline='\n')
        result = subprocess.run([str(args.ui_helper.resolve()), '-pid', str(native_pid), '-fixture', str(output), '-script', str(path)],
                                cwd=copied_client, capture_output=True, creationflags=subprocess.CREATE_NO_WINDOW, timeout=20)
        (output / (label + '-helper.txt')).write_bytes(result.stdout + result.stderr)
        smoke.require(result.returncode == 0, result.stderr.decode('utf-8',errors='replace'))
        smoke.require(not error_file.exists() or error_file.stat().st_size == previous_error_size,
                      'native fixture action failed; inspect qa-script-error.txt')
    def snapshot(label):
        filename = output / ('qa-' + label + '.txt')
        run_script(label, state_script(filename))
        smoke.require(filename.exists(), 'native state report missing; inspect isolated script error')
        state = filename.read_text(encoding='latin1')
        report.setdefault('snapshots', {})[label] = state
        smoke.write_json(output / 'progress.json', report)
        print(label + ': ' + state.splitlines()[0], flush=True)
        return state
    def require_room(label, room_id):
        state = snapshot(label)
        smoke.require("screen='room'\n" in state and 'roomID='+str(room_id)+'\n' in state,
                      'native room state differs from the requested room')
        title = ast.literal_eval(next(line.split('=',1)[1] for line in state.splitlines() if line.startswith('title=')))
        smoke.require('  >>  %03d ' % room_id in title, 'actual native room-title widget has an incorrect number')
        report.setdefault('verified_native_titles', []).append({'room_id':room_id, 'title':title.encode('latin1').decode('gbk',errors='replace')})
    try:
        for socket in reservations:
            socket.close()
        reservations.clear()
        for name in ('server-out.txt','server-err.txt','probe-out.txt','probe-err.txt','login-out.txt','login-err.txt'):
            open_files.append((output / name).open('wb'))
        server = subprocess.Popen([str(server_executable),'-config',str(config_path)],cwd=output,
                                  stdin=subprocess.DEVNULL,stdout=open_files[0],stderr=open_files[1],creationflags=subprocess.CREATE_NO_WINDOW)
        report['server_pid'] = server.pid
        def server_ready():
            smoke.require(server.poll() is None, 'private server exited before ready: ' + (output / 'server-err.txt').read_text(encoding='utf-8', errors='replace')[:1200])
            return any(row.get('event') == 'server_ready' for row in smoke.json_events(output / 'server-out.txt'))
        wait_until(server_ready, 90, 'private server readiness timeout')
        probe_report = output / 'tcp-room-report.json'
        probe = subprocess.Popen([str(args.probe.resolve()),'-address',game_address,'-isolated-fixture','-rooms',str(args.rooms),'-out',str(probe_report),'-hold-for-ui-fixture'],
                                 cwd=output,stdin=subprocess.PIPE,stdout=open_files[2],stderr=open_files[3],creationflags=subprocess.CREATE_NO_WINDOW)
        wait_until(lambda: Path(str(probe_report)+'.ready').exists() or probe.poll() is not None, 60, 'TCP bootstrap timeout')
        smoke.require(probe.poll() is None, 'TCP bootstrap failed; inspect private probe error')
        report['bootstrap'] = smoke.read_json(probe_report)
        print('private server and bootstrap rooms ready; launching a new hidden Client.exe', flush=True)
        # The released Core.dll already skips the existing-instance branch.
        # Verify that disk patch before launching, rather than installing a
        # second incompatible runtime patch or activating an existing client.
        import pefile
        core_image = pefile.PE(str(copied_client / 'Core.dll')).get_memory_mapped_image()
        smoke.require(core_image[0x26f0:0x2703] == bytes.fromhex('3bc689077463ff15b4c400103db7000000eb56'), 'released Core singleton bypass not present')
        launch_result = output / 'launch.json'
        launched = subprocess.run([str(client_pkg / 'runtime/bin/qqt-launch-local.exe'),'-exe',str(copied_client / 'Client.exe'),'-cwd',str(copied_client),
                                   '-tp-free','-initially-hidden','-disable-ime','-high-resolution-timer','-wait','1s','-out',str(launch_result)],
                                  cwd=output,capture_output=True,creationflags=subprocess.CREATE_NO_WINDOW,timeout=45)
        (output / 'launch-helper.txt').write_bytes(launched.stdout+launched.stderr)
        if launch_result.exists() and launch_result.stat().st_size:
            launch = smoke.read_json(launch_result)
            native_pid = launch.get('pid')
            report['native_pid'] = native_pid
        smoke.require(launched.returncode == 0 and native_pid and launch.get('running'), 'isolated native launch failed')
        smoke.write_json(output / '.qqt-isolated-ui-fixture.json', {'pid':native_pid,'executable':str(copied_client / 'Client.exe'),'sha256':smoke.digest(copied_client / 'Client.exe')})
        login_ready = output / 'login-ready.json'
        login = subprocess.Popen([str(client_pkg / 'runtime/bin/qqt-login-immediate.exe'),'-pid',str(native_pid),'-trace',str(client_pkg / 'configs/sso-message-trace-stable.json'),
                                  '-auth-address',game_address,'-out',str(output / 'login.json'),'-ready',str(login_ready),'-credential-stdin','-uin',str(3000000+args.rooms+1),
                                  '-single-lobby','-click-timeout','45s','-lobby-timeout','45s','-duration','120s','-keep-until-client-exit'],cwd=copied_client,
                                 stdin=subprocess.PIPE,stdout=open_files[4],stderr=open_files[5],creationflags=subprocess.CREATE_NO_WINDOW)
        login.stdin.write(b'123456\n')
        login.stdin.close()
        def lobby_ready():
            if login_ready.exists():
                try:
                    value = smoke.read_json(login_ready)
                    if value.get('stage') in ('lobby_prepared','lobby_prepare_failed','failed'):
                        return value
                except json.JSONDecodeError:
                    pass
            if login.poll() is not None:
                raise RuntimeError('own login helper exited before native lobby readiness')
            return None
        ready = wait_until(lobby_ready, 75, 'native lobby timeout')
        report['login_stage'] = ready['stage']
        smoke.require(ready['stage'] == 'lobby_prepared',
                      'isolated native login failed: ' + (ready.get('error') or ready['stage']))
        time.sleep(2)
        initial_lobby = snapshot('01-lobby')
        smoke.require("screen='selRoom'\n" in initial_lobby,
                      'login prepared but native lobby screen did not initialize')
        if args.today_adventure:
            # The TCP fixture already created a real GameType=2 room. Enter
            # it through the original client rather than guessing the native
            # CreateRoom callback's argument order.
            run_script('daily-enter', "EnterRoom(1,'')\n")
            time.sleep(3)
            require_room('daily-adventure-room', 1)
            state_path = output / 'daily-native-state.txt'
            run_script('daily-state', "import __builtin__\n"
                       "s=__builtin__.qqtTodayAdventureState\n"
                       "f=open(%s,'w')\n"
                       "f.write('game_type='+repr(GameType)+'\\n')\n"
                       "f.write('state='+repr(s)+'\\n')\n"
                       "f.write('record='+repr(s['record'])+'\\n')\n"
                       "f.write('caption='+repr(Win_GetText('UI.room.qqtTodayAdventure'))+'\\n')\n"
                       "f.write('today_rect='+repr(Win_GetRect('UI.room.qqtTodayAdventure',value_channel_winrect))+'\\n')\n"
                       "f.write('appearance_rect='+repr(Win_GetRect('UI.room.qqtAppearance',value_channel_winrect))+'\\n')\n"
                       "f.close()\n"
                       "assert GameType==2\n"
                       "assert s['record'] is not None\n"
                       "assert Win_IsVisible('UI.room.qqtTodayAdventure')\n" % ('u' + ascii(str(state_path))))
            state = dict(line.split('=',1) for line in state_path.read_text(encoding='latin1').splitlines())
            # The original client is Python 2.3 and repr(long) appends L.
            record = ast.literal_eval(re.sub(r'(?<=\d)L\b', '', state['record']))
            with sqlite3.connect(config['database_path']) as database:
                stored = database.execute('SELECT day_key,route_id FROM daily_adventure_routes').fetchall()
            smoke.require(len(stored)==1 and int(stored[0][0].replace('-',''))==record[0] and stored[0][1]==record[1], 'native label differs from the durable daily route')
            caption = ast.literal_eval(state['caption']).encode('latin1').decode('gbk')
            names={12:'永冬之巅',6:'迷之沙漠',3:'机械王国',2:'魔法王国2',4:'黑龙王国'}
            smoke.require(caption=='今日地图：%s（勇气×2）' % names[record[1]], 'native caption differs from authoritative route')
            rect, appearance = ast.literal_eval(state['today_rect']), ast.literal_eval(state['appearance_rect'])
            smoke.require(rect[0]>=633 and rect[0]+rect[2]<=790 and rect[1]>=49 and rect[1]+rect[3]<=190 and rect[1]+rect[3]<=appearance[1], 'daily label overlaps appearance control')
            report['daily_adventure']={'stored':stored,'native_record':record,'caption':caption,'rect':rect,'appearance_rect':appearance}
            run_script('daily-leave', "doUI('UI.room.leave','OnClick')\n")
            time.sleep(2)
            run_script('daily-select-competitive', "doUI('UI.selRoom.modeCompete','OnClick')\n")
            time.sleep(1)
        run_script('02-create', "CreateRoom('QA native room',2,1,'')\n")
        time.sleep(3)
        require_room('03-created-target', args.rooms)
        if args.today_adventure:
            run_script('daily-competitive-hidden', "assert GameType==0\nassert not Win_IsVisible('UI.room.qqtTodayAdventure')\n")
            report['daily_hidden_in_competitive_room'] = True
        run_script('04-leave', "doUI('UI.room.leave','OnClick')\n")
        time.sleep(2)
        smoke.require("screen='selRoom'\n" in snapshot('05-after-leave'), 'original leave button did not return to the lobby')
        run_script('06-enter-first', "EnterRoom(1,'')\n")
        time.sleep(2)
        require_room('07-entered-first', 1)
        run_script('08-leave-first', "doUI('UI.room.leave','OnClick')\n")
        time.sleep(2)
        smoke.require("screen='selRoom'\n" in snapshot('09-returned-to-lobby'), 'second leave did not return to the lobby')
        run_script('10-create-again', "CreateRoom('QA native repeat',2,1,'')\n")
        time.sleep(3)
        require_room('11-recreated-target', args.rooms)
        report['status'] = 'passed'
    finally:
        for socket in reservations:
            socket.close()
        if native_pid:
            kernel = ctypes.WinDLL('kernel32', use_last_error=True)
            kernel.OpenProcess.argtypes=[wintypes.DWORD,wintypes.BOOL,wintypes.DWORD]
            kernel.OpenProcess.restype=wintypes.HANDLE
            kernel.TerminateProcess.argtypes=[wintypes.HANDLE,wintypes.UINT]
            kernel.CloseHandle.argtypes=[wintypes.HANDLE]
            kernel.QueryFullProcessImageNameW.argtypes=[wintypes.HANDLE,wintypes.DWORD,wintypes.LPWSTR,ctypes.POINTER(wintypes.DWORD)]
            # This exact PID is returned from our launch, never discovered by name.
            handle=kernel.OpenProcess(0x1001,False,native_pid)
            if handle:
                try:
                    path=ctypes.create_unicode_buffer(32768)
                    size=wintypes.DWORD(len(path))
                    if kernel.QueryFullProcessImageNameW(handle,0,path,ctypes.byref(size)) and Path(path.value).resolve() == (copied_client / 'Client.exe').resolve():
                        kernel.TerminateProcess(handle,0)
                        report['native_stopped_after_exact_path_check'] = True
                    else:
                        report['native_stop_refused_path_mismatch'] = True
                finally:
                    kernel.CloseHandle(handle)
        if login is not None:
            try:
                login.wait(timeout=15)
            except subprocess.TimeoutExpired:
                login.terminate()
                login.wait(timeout=5)
        if probe is not None:
            if probe.stdin and not probe.stdin.closed:
                probe.stdin.close()
            try:
                probe.wait(timeout=10)
            except subprocess.TimeoutExpired:
                probe.terminate()
                probe.wait(timeout=5)
        if server is not None and server.poll() is None:
            report['stop_event'] = smoke.signal_own_stop(server.pid)
            server.wait(timeout=30)
        report['server_exit_code'] = server.returncode if server else None
        report['foreground_after'] = int(user.GetForegroundWindow() or 0)
        for stream in open_files:
            stream.close()
        report['packages_unchanged'] = package_baseline == inputs_snapshot()
        smoke.write_json(output / 'summary.json', report)
    print(json.dumps({'status':report['status'],'summary':str(output / 'summary.json')}), flush=True)


if __name__ == '__main__':
    main()

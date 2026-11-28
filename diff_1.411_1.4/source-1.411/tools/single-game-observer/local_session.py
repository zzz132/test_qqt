"""Future-button local coordinator; CLI start --config PRIVATE.json.

Keeps controller state untouched. Capture failure is separate from game results.
"""
import argparse
import ctypes
import ipaddress
import json
import math
import os
from pathlib import Path
import socket
import struct
import subprocess
import sys
import threading
import time
import uuid

import controller


def process_info(pid):
    if os.name != 'nt' or type(pid) is not int or pid <= 0:
        return None
    k = ctypes.WinDLL('kernel32', use_last_error=True)
    k.OpenProcess.argtypes = [ctypes.c_uint32, ctypes.c_int, ctypes.c_uint32]
    k.OpenProcess.restype = ctypes.c_void_p
    k.CloseHandle.argtypes = [ctypes.c_void_p]
    k.WaitForSingleObject.argtypes = [ctypes.c_void_p, ctypes.c_uint32]
    k.QueryFullProcessImageNameW.argtypes = [ctypes.c_void_p, ctypes.c_uint32, ctypes.c_wchar_p, ctypes.POINTER(ctypes.c_uint32)]
    k.GetProcessTimes.argtypes = [ctypes.c_void_p] + [ctypes.c_void_p]*4
    handle = k.OpenProcess(0x100000 | 0x1000, False, pid)
    if not handle:
        return None
    try:
        if k.WaitForSingleObject(handle, 0) == 0:
            return None
        buf, size = ctypes.create_unicode_buffer(32768), ctypes.c_uint32(32768)
        times = [ctypes.c_uint64() for _ in range(4)]
        if not k.QueryFullProcessImageNameW(handle, 0, buf, ctypes.byref(size)) or not k.GetProcessTimes(handle, *(ctypes.byref(x) for x in times)):
            return None
        return {'pid': pid, 'exe': os.path.normcase(str(Path(buf.value).resolve())), 'birth': times[0].value}
    finally:
        k.CloseHandle(handle)


def established(pid, server, port):
    """IPv4 owner-PID table only; return boolean, never expose other endpoints."""
    if os.name != 'nt':
        return False
    api = ctypes.WinDLL('iphlpapi', use_last_error=True).GetExtendedTcpTable
    api.argtypes = [ctypes.c_void_p, ctypes.POINTER(ctypes.c_uint32), ctypes.c_int,
                    ctypes.c_uint32, ctypes.c_uint32, ctypes.c_uint32]
    length = ctypes.c_uint32()
    if api(None, ctypes.byref(length), False, 2, 5, 0) not in (0, 122) or not 4 <= length.value <= 8*1024*1024:
        return False
    buffer = ctypes.create_string_buffer(length.value)
    if api(buffer, ctypes.byref(length), False, 2, 5, 0) != 0:
        return False
    raw = buffer.raw[:length.value]
    count, = struct.unpack_from('<I', raw)
    if count > (len(raw)-4)//24:
        return False
    for offset in range(4, 4+count*24, 24):
        state, _, _, address, netport, owner = struct.unpack_from('<6I', raw, offset)
        if owner == pid and state == 5 and socket.inet_ntoa(struct.pack('<I', address)) == server and socket.ntohs(netport & 0xffff) == port:
            return True
    return False


def eligible(config):
    try:
        ready = controller.read_json(config['login_status_path'])
        expected = str(config['display_account'])
        if not expected.isdecimal() or ready.get('authenticated') is not True or str(ready.get('authenticated_uin')) != expected:
            return None
        info = process_info(ready.get('pid'))
        if info is None or info['exe'] != os.path.normcase(str(config['client_exe'].resolve())):
            return None
        if 'updated_utc' in ready:
            updated = controller.dt.datetime.fromisoformat(ready['updated_utc'].replace('Z', '+00:00'))
            birth = controller.dt.datetime.fromtimestamp(info['birth']/10000000-11644473600, controller.dt.timezone.utc)
            if updated.tzinfo is None or updated < birth:
                return None
        if not established(info['pid'], config['server_ip'], config['server_port']):
            return None
        return info
    except (OSError, ValueError, TypeError, KeyError, AttributeError, OverflowError):
        return None


def config_read(path):
    config = controller.config_read(path)
    raw = controller.read_json(path)
    for key in ('client_exe', 'login_status_path', 'client_traffic_exe'):
        value = raw.get(key)
        if not isinstance(value, str) or value.startswith(('\\\\', '//')) or not Path(value).is_absolute():
            raise ValueError('LOCAL_CAPTURE_PATH_REQUIRED')
        config[key] = Path(value).resolve()
    for key in ('clock_file', 'clock_template', 'operator_end_template'):
        if raw.get(key):
            value = Path(raw[key])
            if not value.is_absolute() or str(value).startswith(('\\\\', '//')):
                raise ValueError('LOCAL_OPTION_PATH_REQUIRED')
            config[key] = value.resolve()
    config['clock_max_age_seconds'] = raw.get('clock_max_age_seconds', 300)
    if type(config['clock_max_age_seconds']) is not int or not 1 <= config['clock_max_age_seconds'] <= 900:
        raise ValueError('CLOCK_FRESHNESS_LIMIT_REQUIRED')
    config['display_account'] = raw.get('display_account')
    config['server_ip'] = str(ipaddress.IPv4Address(raw['server_ip']))
    config['server_port'] = raw.get('server_port', 18000)
    if config['server_port'] != 18000 or not str(config['display_account']).isdecimal():
        raise ValueError('EXACT_GAME_TARGET_REQUIRED')
    for key in ('client_exe', 'client_traffic_exe'):
        if not config[key].is_file():
            raise ValueError('CAPTURE_INPUT_MISSING')
    return config


def same_process(info):
    return bool(info and process_info(info.get('pid')) == info)


def instant(value):
    value = controller.dt.datetime.fromisoformat(value.replace('Z', '+00:00'))
    if value.tzinfo is None:
        raise ValueError('CLOCK_TIMEZONE_REQUIRED')
    return value.astimezone(controller.dt.timezone.utc)


def valid_clock(value, run_id, fresh=False, max_age=300):
    try:
        if (not isinstance(value, dict) or value.get('status', 'known') != 'known'
                or value.get('run_id', run_id) != run_id or value.get('client_clock_consistent', True) is not True):
            return False
        offset, uncertainty = value.get('server_minus_client_ms'), value.get('uncertainty_ms')
        if not all(isinstance(x, (int, float)) and not isinstance(x, bool) and math.isfinite(x) for x in (offset, uncertainty)) or uncertainty < 0:
            return False
        age = (instant(controller.now())-instant(value['sampled_utc'])).total_seconds()
        return -5 <= age and (not fresh or age <= max_age)
    except (ValueError, TypeError, AttributeError, KeyError):
        return False


def sample_clock(config, folder, run_id, invalid):
    """Three read-only UTC probes; intersect round-trip bounds, never invent RTT."""
    destination = folder/'clock.json'
    try:
        template = config['clock_template'].read_text(encoding='utf-8-sig')
        work = config['transport_workdir']/run_id
        work.mkdir(exist_ok=True)
        script = work/'clock-read.ps1'
        script.write_text(template.replace('__RUN_ID__', run_id), encoding='utf-8-sig')
        lower = upper = None
        first_wall, first_mono = instant(controller.now()), time.monotonic()
        for index in range(3):
            out = work/('clock-read-%d.json' % index)
            out.unlink(missing_ok=True)
            a, ma = instant(controller.now()), time.monotonic()
            child = controller.launch(config, script, out)
            try:
                code = child.wait(timeout=75)
            except subprocess.TimeoutExpired:
                child.kill()  # exact own read-only local bridge child only
                child.wait()
                raise ValueError('clock_probe_timeout')
            b, mb = instant(controller.now()), time.monotonic()
            row = controller.read_json(out)
            out.unlink(missing_ok=True)
            if code != 0 or not isinstance(row, dict) or set(row) != {'utc'}:
                raise ValueError('clock_probe_unavailable')
            if (mb < ma or abs((b-a).total_seconds()-(mb-ma)) > .1 or
                    abs((b-first_wall).total_seconds()-(mb-first_mono)) > .1):
                raise ValueError('client_clock_changed')
            server = instant(row['utc'])
            lo, hi = (server-b).total_seconds()*1000, (server-a).total_seconds()*1000
            lower = lo if lower is None else max(lower, lo)
            upper = hi if upper is None else min(upper, hi)
            if lower > upper:
                raise ValueError('inconsistent_roundtrip_bounds')
        if invalid.is_set():
            raise ValueError('client_clock_changed')
        controller.atomic(destination, dict(status='known', run_id=run_id, sampled_utc=b.isoformat(),
            server_minus_client_ms=(lower+upper)/2, uncertainty_ms=(upper-lower)/2+5,
            samples=3, method='read_only_utc_roundtrip_bounds', client_clock_consistent=True))
    except (OSError, ValueError, TypeError, KeyError, AttributeError):
        controller.atomic(destination, dict(status='unknown', run_id=run_id, sampled_utc=controller.now(),
                                             reason='clock_probe_or_client_clock_unverified'))


def prepare_clock(config, folder, run_id):
    destination = folder/'clock.json'
    supplied = config.get('clock_file')
    invalid = threading.Event()
    config['clock_file'] = destination
    if destination.exists():
        return invalid  # same run resumes its own calibration, never an old run's
    if config.get('clock_template'):
        controller.atomic(destination, dict(status='unknown', run_id=run_id, sampled_utc=controller.now(), reason='probe_pending'))
        threading.Thread(target=sample_clock, args=(config, folder, run_id, invalid), daemon=True).start()
    else:
        try:
            value = controller.read_json(supplied) if supplied else None
        except (OSError, ValueError, TypeError):
            value = None
        if valid_clock(value, run_id, fresh=True, max_age=config['clock_max_age_seconds']):
            # Keep its actual original sampled timestamp; do not refresh age.
            controller.atomic(destination, dict({key:value[key] for key in
                ('sampled_utc', 'server_minus_client_ms', 'uncertainty_ms')}, run_id=run_id, status='known',
                freshness_limit_seconds=config['clock_max_age_seconds'], method='fresh_independent_calibration'))
        else:
            controller.atomic(destination, dict(status='unknown', run_id=run_id, sampled_utc=controller.now(),
                reason='fresh_run_calibration_unavailable', freshness_limit_seconds=config['clock_max_age_seconds']))
    return invalid


def account_switched(config, client_pid):
    try:
        ready = controller.read_json(config['login_status_path'])
        other = str(ready.get('authenticated_uin'))
        return (ready.get('pid') == client_pid and ready.get('authenticated') is True
                and other.isdecimal() and int(other) > 0 and other != str(config['display_account']))
    except (OSError, ValueError, TypeError, AttributeError):
        return False


def traffic_ready(path, client_pid, server=None, port=None):
    try:
        with path.open('rb') as stream:
            row = json.loads(stream.readline(65537))
        return (row.get('schema') == 'qqt-client-traffic-v1' and row.get('type') == 'ready'
                and row.get('ready') is True and row.get('pid') == client_pid
                and (server is None or row.get('server_ip') == server)
                and (port is None or row.get('server_port') == port))
    except (OSError, ValueError, TypeError):
        return False


def manual(config, run_id):
    path = config['operator_home']/'manual-markers'/(run_id+'.json')
    try:
        row = controller.read_json(path)
        if row.get('schema') != 'qqt-one-game-local-markers-v1' or row.get('run_id') != run_id or row.get('scope') != 'local_manual_clock_only_not_remote_settlement':
            return None
        result = {}
        for source, target in [('manual_started_utc', 'start_utc'), ('manual_settled_utc', 'end_utc')]:
            if source in row:
                value = row[source]
                instant = controller.dt.datetime.fromisoformat(value.replace('Z', '+00:00'))
                if instant.tzinfo is None:
                    return None
                result[target] = value
        return result
    except (OSError, ValueError, TypeError):
        return None


def finish_reports(config, folder, run_id, state, markers, capture_status):
    summary = state.get('last_good')
    summary_path = folder/'server-summary.json'
    if isinstance(summary, dict):
        controller.validate(summary, run_id)
        controller.atomic(summary_path, summary)
    else:
        controller.atomic(summary_path, {'phase': state.get('phase'), 'timeline': {}, 'coverage': {}})
    args = [sys.executable, '-B', str(Path(__file__).with_name('compare_traffic.py')),
            '--out', str(folder/'traffic-report')]
    traffic = folder/'traffic.jsonl'
    if not capture_status.get('account_switched') and traffic.is_file() and traffic_ready(traffic, capture_status.get('client_pid'), config['server_ip'], config['server_port']):
        args += ['--traffic-180', str(traffic)]
    args += ['--summary-180', str(summary_path)]
    clock_ok = False
    if config.get('clock_file'):
        try:
            clock = controller.read_json(config['clock_file'])
            clock_ok = clock.get('run_id') == run_id and valid_clock(clock, run_id, fresh=True,
                max_age=config.get('clock_max_age_seconds', 300))
        except (OSError, ValueError, TypeError, AttributeError):
            pass
    timeline = summary.get('timeline') if isinstance(summary, dict) else None
    auto = (clock_ok and isinstance(summary, dict) and summary.get('phase') == 'finished'
            and isinstance(timeline, dict) and timeline.get('completed') is True
            and bool(timeline.get('started_utc')) and bool(timeline.get('whole_match_completed_utc')))
    capture_status['boundary_source'] = 'server_automatic' if auto else 'unavailable'
    capture_status['clock_status'] = 'fresh_known' if clock_ok else 'unknown_or_stale'
    if markers and 'start_utc' in markers and 'end_utc' in markers:
        controller.atomic(folder/'manual-boundaries.json', markers)
        if not auto:
            args += ['--manual-180', str(folder/'manual-boundaries.json')]
            capture_status['boundary_source'] = 'manual_fallback'
    if clock_ok:
        args += ['--clock-180', str(config['clock_file'])]
    if any(x in args for x in ('--traffic-180', '--summary-180', '--manual-180')):
        try:
            subprocess.run(args, timeout=45, check=True, **controller.hidden_options())
        except (OSError, subprocess.SubprocessError):
            capture_status['comparison_error'] = 'comparison_unavailable'
    else:
        capture_status['comparison_error'] = 'no_confirmed_capture_or_summary'
    controller.atomic(folder/'capture-status.json', capture_status)
    if not (folder/'traffic-report.json').exists():
        controller.atomic(folder/'traffic-report.json', {'status': 'unavailable',
            'reason': capture_status.get('comparison_error', 'comparison_unavailable'),
            'metrics': None, 'server_result_not_changed': True})
        controller.atomic(folder/'traffic-report.md', '# 本机流量报告\n\n采集或分析未能完成，流量指标无法判断。\n')
    game_report = state.get('report')
    lines = ['# 本局游戏与本机流量', '', '- 运行编号：'+run_id,
             '- 采集状态：'+capture_status['status'],
             '- 服务端阶段：'+str(state.get('phase', 'unknown')),
             '', '本机手动边界不是远端结算证明；流量采集失败不改变服务端记录。']
    if game_report and Path(game_report).is_file():
        lines += ['', '[打开游戏报告](<'+Path(game_report).as_uri()+'>)']
    if (folder/'traffic-report.md').is_file():
        lines += ['', '[打开单侧流量报告](traffic-report.md)']
    if capture_status.get('comparison_error'):
        lines += ['', '流量报告未能完整生成：'+capture_status['comparison_error']]
    destination = folder/'session-report.md'
    controller.atomic(destination, '\n'.join(lines)+'\n')
    return destination


def run(config_path, sleep=time.sleep):
    config = config_read(config_path)
    lock_home = config['operator_home']/'.local-session'
    lock_home.mkdir(exist_ok=True)
    local_state = config['operator_home']/'local-session-state.json'
    with controller.lock(lock_home):
        # The controller itself owns its independent mutex/run recovery. Do
        # not modify its state or kill it when this wrapper is closed.
        session_pin = config['operator_home']/'local-session-active.json'
        pinned = controller.read_json(session_pin) if session_pin.exists() else {}
        active_file = config['operator_home']/'active-run.json'
        before = controller.read_json(active_file) if active_file.exists() else {}
        old_terminal = before.get('run_id') if before.get('phase') in controller.TERMINAL else None
        run_id = pinned.get('run_id') if pinned.get('complete') is False else None
        if run_id is not None and (not isinstance(run_id, str) or str(uuid.UUID(run_id)) != run_id):
            raise ValueError('INVALID_PINNED_LOCAL_RUN')
        # An unfinished local capture pins its old server run even when that
        # controller has already completed. Do not accidentally start new play.
        if run_id is None or (before.get('run_id') == run_id and before.get('phase') not in controller.TERMINAL):
            subprocess.Popen([sys.executable, '-B', str(Path(__file__).with_name('controller.py')),
                'start', '--config', str(config_path)], **controller.hidden_options())
        while run_id is None:
            try:
                state = controller.read_json(config['state_file'])
                value = state.get('run_id')
                if isinstance(value, str) and str(uuid.UUID(value)) == value and value != old_terminal:
                    run_id = value
                    break
            except (OSError, ValueError, TypeError):
                pass
            sleep(1)
        controller.atomic(session_pin, dict(run_id=run_id, complete=False))
        if 'state' not in locals():
            state = controller.read_json(config['state_file'])
        if state.get('run_id') != run_id:
            raise ValueError('PINNED_SERVER_RUN_CHANGED')
        folder = config['reports_dir']/run_id
        folder.mkdir(exist_ok=True)
        manifest_path = folder/'local-capture.json'
        manifest = controller.read_json(manifest_path) if manifest_path.exists() else dict(run_id=run_id, status='waiting_for_verified_client')
        if manifest.get('run_id') != run_id:
            raise ValueError('CAPTURE_RUN_ID_MISMATCH')
        if manifest.get('status') == 'complete':
            return controller.read_json(local_state)
        clock_invalid = prepare_clock(config, folder, run_id)
        traffic, stop = folder/'traffic.jsonl', folder/'stop.flag'
        if manifest.get('status') in ('launching', 'capturing'):
            # A restarted wrapper may adopt only its previously verified ready
            # collector, with the same native process creation identity.
            if (not same_process(manifest.get('collector')) or
                    manifest['collector']['exe'] != os.path.normcase(str(config['client_traffic_exe'])) or
                    not traffic_ready(traffic, manifest.get('client_pid'), config['server_ip'], config['server_port'])):
                manifest.update(status='capture_failed', reason='previous_collector_not_verifiably_ready')
        client = None
        while True:
            wall, mono = instant(controller.now()), time.monotonic()
            previous = manifest.get('local_clock_observation')
            if previous and (mono < previous['monotonic'] or abs((wall-instant(previous['utc'])).total_seconds()-(mono-previous['monotonic'])) > .25):
                clock_invalid.set()
                controller.atomic(folder/'clock.json', dict(status='unknown', run_id=run_id,
                    sampled_utc=controller.now(), reason='client_clock_changed_during_session'))
            manifest['local_clock_observation'] = dict(utc=wall.isoformat(), monotonic=mono)
            try:
                candidate = controller.read_json(config['state_file'])
                if candidate.get('run_id') != run_id:
                    raise ValueError('SERVER_RUN_CHANGED')
                state = candidate
            except (OSError, ValueError, TypeError):
                # Preserve last state, never start another capture/run.
                pass
            markers = manual(config, run_id)
            ended = bool(markers and markers.get('end_utc'))
            terminal = state.get('phase') in controller.TERMINAL
            switched = account_switched(config, manifest.get('client_pid')) if manifest.get('client_pid') else False
            if switched:
                manifest.update(status='capture_failed', reason='same_pid_authenticated_account_changed', account_switched=True)
            if manifest['status'] == 'waiting_for_verified_client' and not ended and not terminal:
                client = eligible(config)
                if client:
                    if traffic.exists() or stop.exists():
                        manifest.update(status='capture_failed', reason='preexisting_capture_files')
                    else:
                        manifest.update(status='launching', client_pid=client['pid'], client=client)
                        controller.atomic(manifest_path, manifest)
                        with (folder/'capture-stderr.txt').open('ab') as error_output:
                            options = controller.hidden_options()
                            # Native writer already owns traffic.jsonl. Its
                            # mirrored stdout must not duplicate the full flow.
                            options.update(stdout=subprocess.DEVNULL, stderr=error_output)
                            try:
                                proc = subprocess.Popen([str(config['client_traffic_exe']), '--pid', str(client['pid']),
                                    '--expected-exe', str(config['client_exe']), '--server', config['server_ip'],
                                    '--server-port', str(config['server_port']), '--out', str(traffic), '--stop-file', str(stop)], **options)
                                manifest['collector'] = process_info(proc.pid)
                                manifest['capture_requested_utc'] = controller.now()
                            except OSError:
                                manifest.update(status='capture_failed', reason='capture_launch_failed')
            if manifest['status'] == 'launching':
                if traffic_ready(traffic, manifest.get('client_pid'), config['server_ip'], config['server_port']):
                    manifest['status'] = 'capturing'
                elif not same_process(manifest.get('collector')):
                    manifest.update(status='capture_failed', reason='collector_exited_before_ready')
            if manifest['status'] == 'capturing' and not same_process(manifest.get('collector')) and not (ended or terminal):
                manifest.update(status='capture_failed', reason='collector_exited_before_end')
            if ended and config.get('operator_end_template') and not manifest.get('end_dispatched'):
                manifest['end_dispatched'] = True  # unknown transport success must not replay signal
                controller.atomic(manifest_path, manifest)
                template = config['operator_end_template'].read_text(encoding='utf-8-sig')
                if '__RUN_ID__' not in template:
                    manifest['end_signal_error'] = 'end_template_run_id_missing'
                else:
                    work = config['transport_workdir']/run_id
                    work.mkdir(exist_ok=True)
                    script = work/'operator-end.ps1'
                    script.write_text(template.replace('__RUN_ID__', run_id), encoding='utf-8-sig')
                    try:
                        controller.launch(config, script, work/'operator-end-result.json')
                    except OSError:
                        manifest['end_signal_error'] = 'end_transport_launch_failed'
            controller.atomic(manifest_path, manifest)
            controller.atomic(local_state, dict(run_id=run_id, phase=state.get('phase'),
                capture_status=manifest['status'], status='本机流量：'+manifest['status'], server_state_unchanged=True))
            if terminal or ended or manifest.get('account_switched'):
                stop_confirmed = True
                if manifest.get('collector') and same_process(manifest['collector']):
                    if not stop.exists():
                        controller.atomic(stop, 'stop\n')
                    for _ in range(30):
                        if not same_process(manifest['collector']):
                            break
                        sleep(.5)
                    if same_process(manifest['collector']):
                        manifest.update(status='capture_failed', reason='collector_stop_unconfirmed')
                        stop_confirmed = False
                if manifest['status'] == 'waiting_for_verified_client':
                    manifest.update(status='capture_failed', reason='no_verified_client_before_end')
                if manifest['status'] == 'launching':
                    manifest.update(status='capture_failed', reason='capture_not_ready_before_end')
                if stop_confirmed and manifest['status'] == 'capturing':
                    manifest['status'] = 'stopped'
                manifest['capture_stopped'] = stop_confirmed
                controller.atomic(manifest_path, manifest)
                if manifest.get('account_switched'):
                    controller.atomic(folder/'capture-status.json', manifest)
                if not terminal:
                    controller.atomic(local_state, dict(run_id=run_id, phase=state.get('phase'),
                        capture_status=manifest['status'],
                        status='本机流量已停止，继续等待同一局服务端最终结论。' if stop_confirmed else '正在确认本机采集停止，继续等待同一局服务端结论。',
                        server_state_unchanged=True))
                    sleep(1)
                    continue
                report = finish_reports(config, folder, run_id, state, markers, manifest)
                manifest['status_before_complete'] = manifest['status']
                if stop_confirmed:
                    manifest['status'] = 'complete'
                    controller.atomic(session_pin, dict(run_id=run_id, complete=True))
                controller.atomic(manifest_path, manifest)
                result = dict(run_id=run_id, phase=state.get('phase'), status='本局本机报告已保存', report=str(report),
                              capture_status=manifest['status_before_complete'], server_state_unchanged=True)
                controller.atomic(local_state, result)
                return result
            sleep(1)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('command', choices=('start',))
    parser.add_argument('--config', required=True, type=Path)
    args = parser.parse_args()
    run(args.config)


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, KeyError, TypeError):
        print('{"status":"error","reason":"local_session_unavailable"}')
        sys.exit(2)

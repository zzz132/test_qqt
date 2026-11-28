"""One-run local coordinator. Only a trusted pinned runner performs transport.

Usage: controller.py start --config PRIVATE.json
Restarting an unfinished invocation resumes reads of its original run UUID.
"""
import argparse
import contextlib
import datetime as dt
import hashlib
import json
import math
import os
import re
from pathlib import Path
import subprocess
import sys
import time
import uuid


PHASES = {'arming': '正在准备监测', 'waiting': '已就绪，等待你手动开始游戏',
          'recording': '正在记录本局', 'settling': '正在等待本局结算',
          'finished': '本局监测完成，可打开报告', 'partial': '本局仅有部分证据，可打开报告',
          'error': '监测返回错误，已保留报告'}
TERMINAL = {'finished', 'partial', 'error'}
FIELDS = {'schema', 'reason', 'account_baseline_status', 'run_id', 'phase', 'armed_utc',
          'updated_utc', 'timeline', 'ledger', 'coverage', 'server_metrics'}
REASONS = {'room_completed_and_target_settled': '整局完成，且目标账号结算已核实',
           'target_settled_room_completion_unobserved': '账号结算已核实，未观察到整房结束日志',
           'room_completed_target_settlement_unverified': '整局结束已记录，但账号结算尚未核实',
           'observed_server_process_exited': '监测中的服务进程已退出',
           'whole_match_completion': '记录到整局完成',
           'target_connection_closed': '目标连接已断开',
           'target_returned_to_lobby': '目标已返回大厅',
           'match_start_cancelled': '开局已取消'}


def now():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def read_json(path):
    with Path(path).open('rb') as stream:
        raw = stream.read(1024*1024+1)
    if len(raw) > 1024*1024:
        raise ValueError('JSON_LIMIT')
    return json.loads(raw.decode('utf-8-sig'))


def atomic(path, value):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    temporary = path.with_name('.' + path.name + '.' + uuid.uuid4().hex + '.tmp')
    try:
        with temporary.open('w', encoding='utf-8', newline='\n') as stream:
            if isinstance(value, str):
                stream.write(value)
            else:
                json.dump(value, stream, ensure_ascii=False, allow_nan=False, indent=2)
            stream.flush()
            os.fsync(stream.fileno())
        os.replace(temporary, path)
    finally:
        temporary.unlink(missing_ok=True)


@contextlib.contextmanager
def lock(home):
    path = home / 'controller.lock'
    with path.open('a+b') as stream:
        stream.seek(0, 2)
        if stream.tell() == 0:
            stream.write(b'0')
            stream.flush()
        stream.seek(0)
        try:
            if os.name == 'nt':
                import msvcrt
                msvcrt.locking(stream.fileno(), msvcrt.LK_NBLCK, 1)
            else:
                import fcntl
                fcntl.flock(stream, fcntl.LOCK_EX | fcntl.LOCK_NB)
        except OSError:
            raise ValueError('ALREADY_RUNNING') from None
        try:
            yield
        finally:
            stream.seek(0)
            if os.name == 'nt':
                msvcrt.locking(stream.fileno(), msvcrt.LK_UNLCK, 1)
            else:
                fcntl.flock(stream, fcntl.LOCK_UN)


def config_read(path):
    obj = read_json(path)
    if not isinstance(obj, dict):
        raise ValueError('CONFIG_OBJECT_REQUIRED')
    result = {}
    for key in ('operator_home', 'state_file', 'reports_dir', 'transport_python',
                'pinned_runner', 'transport_workdir', 'start_template', 'read_template'):
        value = obj.get(key)
        if not isinstance(value, str) or value.startswith(('\\\\', '//')) or not Path(value).is_absolute():
            raise ValueError('ABSOLUTE_LOCAL_CONFIG_PATH_REQUIRED')
        result[key] = Path(value).resolve()
    for key in ('transport_python', 'pinned_runner', 'start_template', 'read_template'):
        if not result[key].is_file():
            raise ValueError('CONFIG_INPUT_MISSING')
    for key in ('operator_home', 'reports_dir', 'transport_workdir'):
        result[key].mkdir(parents=True, exist_ok=True)
    result['identity'] = hashlib.sha256(json.dumps({k: str(v) for k, v in result.items()},
                                                  sort_keys=True).encode()).hexdigest()
    return result


def hidden_options():
    result = dict(stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    if os.name == 'nt':
        startup = subprocess.STARTUPINFO()
        startup.dwFlags |= subprocess.STARTF_USESHOWWINDOW
        startup.wShowWindow = subprocess.SW_HIDE
        result.update(startupinfo=startup, creationflags=subprocess.CREATE_NO_WINDOW)
    return result


def launch(config, script, output):
    return subprocess.Popen([str(config['transport_python']), '-B', str(config['pinned_runner']),
        str(script), '--output', str(output)], cwd=str(config['pinned_runner'].parent), **hidden_options())


def validate(value, run_id):
    if value is None:
        return None
    if not isinstance(value, dict) or set(value) - FIELDS or value.get('run_id') != run_id or value.get('phase') not in PHASES:
        raise ValueError('UNTRUSTED_REMOTE_SUMMARY')
    if 'schema' in value and value['schema'] != 'qqt-one-game-v1':
        raise ValueError('INVALID_REMOTE_SCHEMA')
    if value.get('reason') is not None and (not isinstance(value['reason'], str) or
            not re.fullmatch(r'[A-Za-z0-9_-]{1,128}', value['reason'])):
        raise ValueError('INVALID_REMOTE_REASON')
    if 'account_baseline_status' in value and value['account_baseline_status'] not in ('ok', 'unknown', None):
        raise ValueError('INVALID_BASELINE_STATUS')
    for key in ('armed_utc', 'updated_utc'):
        if key in value and value[key] is not None:
            if not isinstance(value[key], str):
                raise ValueError('INVALID_REMOTE_TIME')
            stamp = dt.datetime.fromisoformat(value[key].replace('Z', '+00:00'))
            if stamp.tzinfo is None:
                raise ValueError('INVALID_REMOTE_TIME')
    for key in ('timeline', 'ledger', 'coverage', 'server_metrics'):
        if key in value and value[key] is not None and not isinstance(value[key], (dict, list)):
            raise ValueError('INVALID_REMOTE_SECTION')
    def safe(node, depth=0):
        if depth > 16:
            raise ValueError('REMOTE_SUMMARY_LIMIT')
        if isinstance(node, dict):
            if len(node) > 2000:
                raise ValueError('REMOTE_SUMMARY_LIMIT')
            for key, child in node.items():
                lower = key.lower().replace('_', '').replace('-', '')
                if (lower.endswith('uin') or any(word in lower for word in
                        ('password', 'secret', 'credential', 'payload', 'rawlog', 'accountid',
                         'remoteaddress', 'localaddress', 'connectionid', 'token'))):
                    raise ValueError('PRIVATE_REMOTE_FIELD_REJECTED')
                safe(child, depth+1)
        elif isinstance(node, list):
            if len(node) > 2000:
                raise ValueError('REMOTE_SUMMARY_LIMIT')
            for child in node:
                safe(child, depth+1)
        elif isinstance(node, str):
            if len(node) > 4000:
                raise ValueError('REMOTE_SUMMARY_LIMIT')
        elif isinstance(node, float) and not math.isfinite(node):
            raise ValueError('NONFINITE_REMOTE_VALUE')
        elif node is not None and not isinstance(node, (int, float, bool)):
            raise ValueError('INVALID_REMOTE_VALUE')
    safe(value)
    return value


def elapsed(begin, end):
    try:
        a = dt.datetime.fromisoformat(begin.replace('Z', '+00:00'))
        b = dt.datetime.fromisoformat(end.replace('Z', '+00:00'))
        if a.tzinfo is None or b.tzinfo is None or b < a:
            return '无法判断'
        return '%.3f 秒' % (b-a).total_seconds()
    except (AttributeError, TypeError, ValueError):
        return '无法判断'


def reason_text(reason):
    if reason in REASONS:
        return REASONS[reason]
    if isinstance(reason, str) and reason.startswith('collector_'):
        return '采集器异常，保留已有证据（' + reason + '）'
    return reason or '未提供'


def human_summary(summary):
    timeline = summary.get('timeline') or {}
    ledger = summary.get('ledger') or {}
    coverage = summary.get('coverage') or {}
    if not isinstance(timeline, dict):
        timeline = {}
    if not isinstance(ledger, dict):
        ledger = {}
    if not isinstance(coverage, dict):
        coverage = {}
    maps = timeline.get('map_ids')
    maps_text = '、'.join(str(x) for x in maps) if isinstance(maps, list) and maps else '未记录'
    modes = {'competitive': '竞技', 'adventure': '探险'}
    lines = ['## 本局摘要', '', '- 玩法：' + modes.get(ledger.get('mode') or timeline.get('mode'), '未确认'),
             '- 地图编号：' + maps_text,
             '- 监测窗口耗时：' + elapsed(summary.get('armed_utc'), summary.get('updated_utc')),
             '- 观察到本局场景确认至整局结束：' + elapsed(timeline.get('started_utc'), timeline.get('whole_match_completed_utc')),
             '- 场景确认至全员放行：' + elapsed(timeline.get('started_utc'), timeline.get('released_utc')),
             '- 终结原因：' + reason_text(summary.get('reason')),
             '- 账号开局基线：' + {'ok': '读取成功', 'unknown': '未能核实'}.get(summary.get('account_baseline_status'), '未提供'),
             '- 结算证据：' + {'final': '已核实落库', 'pending': '尚未核实', 'unknown': '无法判断',
                              'ambiguous': '证据存在歧义', 'voided': '已作废'}.get(ledger.get('status'), '未提供')]
    def amount(group, key):
        values = ledger.get(group)
        number = values.get(key) if isinstance(values, dict) else None
        return str(number) if isinstance(number, (int, float)) and not isinstance(number, bool) else '未核实'
    lines += ['- 竞技经验：奖励 ' + amount('awarded', 'competitive_points') + '，净额 ' + amount('net', 'competitive_points'),
              '- 探险勇气：奖励 ' + amount('awarded', 'adventure_points') + '，净额 ' + amount('net', 'adventure_points'),
              '- 扣减：经验 ' + amount('deducted', 'experience') + '，勇气 ' + amount('deducted', 'courage')]
    if ledger.get('won') is not None:
        lines.append('- 探险结果：' + ('胜利' if ledger['won'] is True else '未胜利' if ledger['won'] is False else '未确认'))
    if isinstance(coverage.get('gaps'), int):
        lines.append('- 日志缺口计数：' + str(coverage['gaps']))
    lines += ['', '时间来自服务端日志与采集回执；不等于房主鼠标点击、客户端首次画面或网络RTT。',
              '“已核实落库”仅说明记录存在；本工具不发放奖励，也不修改玩家数据。']
    return lines


def report(config, summary):
    run_id = summary['run_id']
    folder = config['reports_dir'] / (dt.datetime.now().strftime('%Y%m%d') + '-' + run_id[:8])
    folder.mkdir(exist_ok=True)
    raw = folder / 'report.json'
    if raw.exists():
        if read_json(raw) != summary:
            raise ValueError('FINAL_REPORT_ALREADY_DIFFERS')
    else:
        atomic(raw, summary)
    sections = ['# 单局监测报告', '', '状态：' + PHASES[summary['phase']],
                '', '运行编号：' + run_id, '',
                '以下为服务端已记录证据；缺失项不代表耗时为零，也不能当作客户端首次显示时间。']
    sections += ['', *human_summary(summary)]
    for key, title in [('armed_utc', '开始监测时间'), ('updated_utc', '最后回执时间'),
                       ('timeline', '本局时间线'), ('ledger', '结算核对'),
                       ('coverage', '证据覆盖范围'), ('server_metrics', '服务器指标')]:
        value = summary.get(key)
        sections += ['', '## ' + title, '', '未提供，无法判断。' if value is None else
                     '```json\n' + json.dumps(value, ensure_ascii=False, indent=2) + '\n```']
    destination = folder / 'report.md'
    if not destination.exists():
        atomic(destination, '\n'.join(sections) + '\n')
    return destination


def coordinate(config, sleep=time.sleep):
    active_path = config['operator_home'] / 'active-run.json'
    with lock(config['operator_home']):
        active = read_json(active_path) if active_path.exists() else None
        if active and active.get('phase') not in TERMINAL:
            if active.get('config_identity') != config['identity']:
                raise ValueError('ACTIVE_RUN_CONFIG_CHANGED')
            run_id = active['run_id']
            if str(uuid.UUID(run_id)) != run_id:
                raise ValueError('INVALID_SAVED_RUN_ID')
            work = config['transport_workdir'] / run_id
            if not (work / 'read.ps1').is_file():
                raise ValueError('ACTIVE_READ_SCRIPT_MISSING')
            foreground = None  # resume read only; never dispatch a second start
        else:
            run_id = str(uuid.uuid4())
            work = config['transport_workdir'] / run_id
            work.mkdir(exist_ok=False)
            for key, name in [('start_template', 'start.ps1'), ('read_template', 'read.ps1')]:
                template = config[key].read_text(encoding='utf-8-sig')
                if '__RUN_ID__' not in template:
                    raise ValueError('TEMPLATE_RUN_ID_REQUIRED')
                (work / name).write_text(template.replace('__RUN_ID__', run_id), encoding='utf-8-sig')
            active = dict(run_id=run_id, phase='arming', config_identity=config['identity'])
            # Persist identity before dispatch: crash recovery must never start
            # another remote run even if transport success is uncertain.
            atomic(active_path, active)
            atomic(config['state_file'], dict(run_id=run_id, phase='arming', status=PHASES['arming'], updated_utc=now()))
            foreground = launch(config, work / 'start.ps1', work / 'foreground-result.json')
        last = None
        if config['state_file'].exists():
            state = read_json(config['state_file'])
            if isinstance(state, dict) and state.get('run_id') == run_id:
                last = state.get('last_good')
                if last is not None:
                    last = validate(last, run_id)
        failures, sequence = 0, 0
        while True:
            sequence += 1
            receipt = work / ('read-result-%06d.json' % sequence)
            # On resume, preserve prior receipts and choose a new unused name.
            while receipt.exists():
                sequence += 1
                receipt = work / ('read-result-%06d.json' % sequence)
            reader = None
            problem = None
            try:
                reader = launch(config, work / 'read.ps1', receipt)
                code = reader.wait(timeout=75)
                if code != 0:
                    raise ValueError('READ_TRANSPORT_FAILED')
                candidate = validate(read_json(receipt), run_id)
                if candidate is not None:
                    last = candidate
                failures = 0
            except (OSError, ValueError, subprocess.TimeoutExpired):
                failures += 1
                problem = '连接暂时不可用，保留最后有效状态并继续查询同一局。'
                if reader is not None and reader.poll() is None:
                    # This is our exact local read-only transport child, never
                    # a remote collector or the foreground start invocation.
                    reader.kill()
                    reader.wait()
            foreground_failed = foreground is not None and foreground.poll() not in (None, 0)
            phase = last['phase'] if last else 'arming'
            status = PHASES[phase]
            if last and last.get('reason'):
                status += '：' + reason_text(last['reason'])
            if problem:
                status += '；' + problem
            if foreground_failed:
                status += '；启动通道返回异常，仍在查询原运行结果，不会重复开始。'
            state = dict(run_id=run_id, phase=phase, status=status, updated_utc=now(),
                         consecutive_read_failures=failures, last_good=last)
            if phase in TERMINAL:
                destination = report(config, last)
                state['report'] = str(destination)
                active['phase'] = phase
                atomic(active_path, active)
            atomic(config['state_file'], state)
            if phase in TERMINAL:
                return state
            sleep(3.5)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('command', choices=('start',))
    parser.add_argument('--config', required=True, type=Path)
    args = parser.parse_args()
    coordinate(config_read(args.config))


if __name__ == '__main__':
    try:
        main()
    except (OSError, ValueError, KeyError):
        # No exception text: it can contain private configured paths or output.
        print('{"status":"error","code":"LOCAL_COORDINATOR_FAILED"}')
        sys.exit(2)

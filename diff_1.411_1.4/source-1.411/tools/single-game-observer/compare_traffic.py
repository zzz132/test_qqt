"""Conservative one-match traffic comparisons, Python 3 standard library only.

Clock convention: server UTC = client UTC + server_minus_client_ms. Each clock
input is independent. One-second bins are never prorated across match edges.
Only aggregate technical measurements leave this module; raw summaries, IPs,
ports, process IDs and account identifiers are never copied to the report.
"""
import argparse
from collections import defaultdict
from datetime import datetime, timedelta, timezone
import json
import math
from pathlib import Path

SCHEMA = 'qqt-client-traffic-v1'
SCOPES = {'server_game', 'server_other', 'peer_explicit', 'client_other'}
GROUPS = {'direct_server': {'server_game', 'server_other'},
          'other_endpoints': {'peer_explicit', 'client_other'}, 'all_client': SCOPES}
CN = {'direct_server': '直连服务器', 'other_endpoints': '其他端点', 'all_client': 'Client合计',
      'send': '上行', 'receive': '下行'}


def utc(value):
    if not isinstance(value, str):
        raise ValueError('UTC_REQUIRED')
    value = datetime.fromisoformat(value.replace('Z', '+00:00'))
    if value.tzinfo is None:
        raise ValueError('UTC_OFFSET_REQUIRED')
    return value.astimezone(timezone.utc)


def stamp(value):
    return value.isoformat(timespec='microseconds').replace('+00:00', 'Z')


def number(value, integer=False):
    if isinstance(value, bool) or not isinstance(value, (int, float)):
        raise ValueError('INVALID_NUMBER')
    if not math.isfinite(value) or value < 0 or (integer and int(value) != value):
        raise ValueError('INVALID_NUMBER')
    return int(value) if integer else float(value)


def interval(low, high):
    return {'min': round(low, 6), 'max': round(high, 6)}


def load_json(path, limit=4*1024*1024):
    data = Path(path).read_bytes()
    if len(data) > limit:
        raise ValueError('INPUT_TOO_LARGE')
    value = json.loads(data.decode('utf-8-sig'))
    if not isinstance(value, dict):
        raise ValueError('JSON_OBJECT_REQUIRED')
    return value


def load_traffic(path):
    if Path(path).stat().st_size > 64*1024*1024:
        raise ValueError('TRAFFIC_TOO_LARGE')
    with Path(path).open(encoding='utf-8-sig') as handle:
        return [json.loads(line) for line in handle if line.strip()]


def parse_traffic(records):
    """Validate unique ordered records, zero buckets and late deltas separately."""
    issues, buckets, seen_seq = [], {}, set()
    ready = final = None
    previous = None
    late_records = 0
    for row in records:
        if not isinstance(row, dict) or row.get('schema') != SCHEMA:
            raise ValueError('TRAFFIC_SCHEMA_MISMATCH')
        seq = number(row.get('record_sequence'), True)
        if previous is None and seq not in (0, 1):
            issues.append('ETW记录未从初始序号开始')
        if seq in seen_seq:
            issues.append('ETW记录序号重复，拒绝猜测去重')
            continue
        if previous is not None and seq != previous + 1:
            issues.append('ETW记录序号断档或乱序')
        seen_seq.add(seq)
        previous = seq
        kind = row.get('type')
        if final is not None:
            issues.append('final之后仍有采集记录')
        if ready is None and kind != 'ready':
            issues.append('ETW记录缺少首个ready起点')
        if kind == 'ready':
            if ready is not None:
                issues.append('出现多个采集起点')
            ready = row
        elif kind == 'final':
            if final is not None:
                issues.append('出现多个采集终点')
            final = row
        elif kind in ('bucket', 'late_bucket_delta'):
            start = utc(row.get('bucket_start_utc'))
            duration = number(row.get('duration_seconds'))
            if duration != 1 or start.microsecond:
                raise ValueError('EXPECTED_ALIGNED_ONE_SECOND_BUCKETS')
            entry = buckets.setdefault(start, {'base': 0, 'counts': defaultdict(lambda: [0, 0])})
            if kind == 'bucket':
                entry['base'] += 1
                if entry['base'] > 1:
                    issues.append('每秒基础桶重复')
            else:
                late_records += 1
            if not isinstance(row.get('counts'), list):
                raise ValueError('COUNTS_ARRAY_REQUIRED')
            for item in row['counts']:
                if (not isinstance(item, dict) or item.get('scope') not in SCOPES
                        or item.get('direction') not in ('send', 'receive')
                        or item.get('protocol') not in ('tcp', 'udp')
                        or item.get('kind') not in ('data', 'retransmit')
                        or item.get('ip_version') not in (4, 6)):
                    raise ValueError('COUNT_DIMENSION_INVALID')
                key = (item['scope'], item['direction'], item['kind'])
                values = entry['counts'][key]
                values[0] += number(item.get('bytes'), True)
                values[1] += number(item.get('events'), True)
        else:
            issues.append('出现未识别采集记录')
    if ready is None or final is None:
        issues.append('ETW缺少完整ready/final记录')
    health = {}
    for key in ('events_lost', 'buffers_lost', 'unknown_size_target',
                'unknown_endpoint_target', 'pid_decode_failure_seen'):
        health[key] = final.get(key) if final else None
        if health[key] is None:
            issues.append('ETW未报告完整性字段：' + key)
        elif ((health[key] is True) if key == 'pid_decode_failure_seen' and isinstance(health[key], bool)
              else number(health[key], True) != 0):
            issues.append('ETW丢事件或字段未知：' + key)
    if final:
        if not isinstance(final.get('coverage'), dict) or final['coverage'].get('complete') is not True:
            issues.append('ETW采集器未确认覆盖完整')
        if final.get('own_session_stopped') is not True:
            issues.append('ETW自有会话停止未确认')
        for key in ('consumer_status', 'close_status'):
            health[key] = final.get(key)
            if health[key] is None or number(health[key], True) != 0:
                issues.append('ETW读取/关闭状态未确认成功：' + key)
    if final and final.get('circular_overwrite_possible') is True:
        issues.append('ETW文件可能循环覆盖')
    health.update(late_bucket_delta_records=late_records,
                  late_events=final.get('late_events') if final else None,
                  duplicate_candidates=final.get('duplicate_candidates') if final else None,
                  duplicate_policy='仅报告指纹候选；不擅自删传输事件')
    if final and number(final.get('duplicate_candidates', 0), True):
        issues.append('ETW存在未去重指纹候选，不能认定传输事件计数完整准确')
    return ready, final, buckets, list(dict.fromkeys(issues)), health


def conditions(summary, supplied):
    supplied = supplied or {}
    timeline = (summary or {}).get('timeline') or {}
    maps = supplied.get('map_ids', timeline.get('map_ids'))
    if not isinstance(maps, list) or any(type(v) is not int or v <= 0 for v in maps):
        maps = None
    count = supplied.get('participant_count', timeline.get('participant_count'))
    if type(count) is not int or count <= 0:
        count = None
    mode = supplied.get('mode', timeline.get('mode'))
    if mode not in ('adventure', 'competitive'):
        mode = None
    role = supplied.get('role')
    if role not in ('primary', 'secondary', 'spectator'):
        role = None
    source = supplied.get('participant_count_source', timeline.get('participant_count_source'))
    if source not in ('confirmed_players_release', 'settlement_recipients_not_start_confirmation', 'operator_declared'):
        source = None
    return {'map_ids': maps or None, 'participant_count': count, 'mode': mode, 'role': role,
            'participant_count_source': source}


def summarize(summary, records, clock=None, manual=None, supplied_conditions=None):
    result = {'status': 'unavailable', 'issues': [], 'conditions': conditions(summary, supplied_conditions),
              'metrics': None, 'window': None, 'health': None}
    if records is None:
        result['issues'].append('该侧未提供客户端ETW，不能从服务器全服计数反推玩家流量')
        return result
    ready, final, buckets, issues, health = parse_traffic(records)
    result['health'] = health
    timeline = (summary or {}).get('timeline') or {}
    if manual is not None:
        start, end = utc(manual['start_utc']), utc(manual['end_utc'])
        uncertainty = number(manual.get('uncertainty_ms', 0))/1000
        method = '本机手动UTC边界；不是服务器自动确认的整局'
        full_match = False
        start_uncertainty = end_uncertainty = uncertainty
        start_basis = 'manual_client_utc'
    else:
        if not timeline.get('started_utc') or not timeline.get('whole_match_completed_utc'):
            result['issues'] = ['缺少完整服务器开局/整局结束边界'] + issues
            return result
        if not isinstance(clock, dict):
            result['issues'] = ['缺少本侧独立时钟偏差和不确定度'] + issues
            return result
        offset = clock.get('server_minus_client_ms')
        if isinstance(offset, bool) or not isinstance(offset, (int, float)) or not math.isfinite(offset):
            raise ValueError('CLOCK_OFFSET_INVALID')
        uncertainty = number(clock.get('uncertainty_ms'))/1000
        start = utc(timeline['started_utc']) - timedelta(milliseconds=offset)
        end = utc(timeline['whole_match_completed_utc']) - timedelta(milliseconds=offset)
        start_basis = timeline.get('start_basis') or 'target_scene_confirmed'
        if start_basis not in ('target_scene_confirmed', 'adventure_room_start_event_interval'):
            raise ValueError('UNRECOGNIZED_START_BASIS')
        start_uncertainty = end_uncertainty = uncertainty
        method = '服务器场景确认至整局结束；按本侧时钟偏差换算'
        if start_basis == 'adventure_room_start_event_interval':
            earliest = utc(timeline['start_earliest_utc']) - timedelta(milliseconds=offset)
            latest = utc(timeline['start_latest_utc']) - timedelta(milliseconds=offset)
            width = (latest-earliest).total_seconds()
            if not 0 <= width <= 5:
                raise ValueError('ROOM_START_INTERVAL_INVALID')
            start = earliest+(latest-earliest)/2
            start_uncertainty += max((start-earliest).total_seconds(), (latest-start).total_seconds())
            method = '房间开局事件区间至整局结束；两端校时，非客户端scene确认'
        full_match = bool(timeline.get('completed')) and (summary or {}).get('phase') == 'finished'
        if not full_match:
            issues.append('服务端单局summary尚未完整终结')
        coverage = (summary or {}).get('coverage')
        if not isinstance(coverage, dict):
            issues.append('缺少服务端日志覆盖健康信息')
        elif any(coverage.get(k, 0) for k in ('gaps', 'json_errors', 'io_errors', 'truncations',
                                             'oversized_lines', 'incomplete_lines', 'pending_segments')):
            issues.append('服务端日志缺段、坏行或仍有未读轮转段')
    duration = (end-start).total_seconds()
    if duration <= 0 or duration > 21600 or start_uncertainty+end_uncertainty >= duration:
        raise ValueError('EMPTY_OR_CLOCK_UNCERTAIN_WINDOW')
    possible_start, possible_end = start-timedelta(seconds=start_uncertainty), end+timedelta(seconds=end_uncertainty)
    certain_start, certain_end = start+timedelta(seconds=start_uncertainty), end-timedelta(seconds=end_uncertainty)
    result['window'] = {'start_client_utc': stamp(start), 'end_client_utc': stamp(end),
                        'nominal_seconds': duration, 'boundary_uncertainty_ms': max(start_uncertainty,end_uncertainty)*1000,
                        'start_uncertainty_ms': start_uncertainty*1000,
                        'end_uncertainty_ms': end_uncertainty*1000,
                        'start_basis': start_basis,
                        'scene_confirmed': start_basis == 'target_scene_confirmed',
                        'method': method, 'whole_match_confirmed': full_match,
                        'server_minus_client_ms': None if manual is not None else offset,
                        'bucket_edge_policy': '整桶上下界；不将边缘秒按比例摊流量'}
    if not ready or not final:
        result['issues'] = list(dict.fromkeys(issues))
        return result
    capture_start, capture_end = utc(ready.get('start_utc')), utc(final.get('end_utc'))
    if utc(final.get('start_utc')) != capture_start:
        issues.append('ETW起点记录与终点回执不一致')
    if capture_start > possible_start or capture_end < possible_end:
        issues.append('ETW未覆盖含时钟误差的完整对局窗口')
    totals = {group: {direction: {'data': [0, 0, 0, 0], 'retransmit': [0, 0, 0, 0]}
                      for direction in ('send', 'receive')} for group in GROUPS}
    cursor = possible_start.replace(microsecond=0)
    edge_buckets = missing_buckets = 0
    while cursor < possible_end:
        end_bucket = cursor+timedelta(seconds=1)
        entry = buckets.get(cursor)
        if entry is None or entry['base'] != 1:
            missing_buckets += 1
        if entry is not None:
            certain = cursor >= certain_start and end_bucket <= certain_end
            if not certain:
                edge_buckets += 1
            for (scope, direction, kind), (size, events) in entry['counts'].items():
                for group, scopes in GROUPS.items():
                    if scope in scopes:
                        values = totals[group][direction][kind]
                        values[2] += size
                        values[3] += events
                        if certain:
                            values[0] += size
                            values[1] += events
        cursor = end_bucket
    if missing_buckets:
        issues.append('对局时间窗缺少基础秒桶：%d' % missing_buckets)
    result['window'].update(edge_buckets=edge_buckets, missing_buckets=missing_buckets)
    metrics = {}
    for group, directions in totals.items():
        metrics[group] = {}
        for direction, kinds in directions.items():
            low_bytes, low_events, high_bytes, high_events = kinds['data']
            retrans = kinds['retransmit']
            metrics[group][direction] = {
                'bytes': interval(low_bytes, high_bytes), 'MiB': interval(low_bytes/2**20, high_bytes/2**20),
                'B_per_s': interval(low_bytes/(duration+start_uncertainty+end_uncertainty), high_bytes/(duration-start_uncertainty-end_uncertainty)),
                'events': interval(low_events, high_events),
                'events_per_s': interval(low_events/(duration+start_uncertainty+end_uncertainty), high_events/(duration-start_uncertainty-end_uncertainty)),
                'tcp_retransmit_events': interval(retrans[1], retrans[3]),
                'tcp_retransmit_size_bytes': interval(retrans[0], retrans[2])}
    result.update(status='complete_interval' if not issues else 'partial_observation',
                  issues=list(dict.fromkeys(issues)), metrics=metrics,
                  metric_scope='完整时间窗的保守界限' if not issues else '仅已观察秒桶；上界不是完整窗口上界')
    return result


def compare(sides):
    limitations = []
    a, b = sides.get('180'), sides.get('45')
    if not a or not b or a['status'] != 'complete_interval' or b['status'] != 'complete_interval':
        return {'status': '完整差值不可用', 'reason': '两侧须各自具备完整无丢失时间窗', 'differences': None, 'limitations': []}
    for key, label in (('map_ids', '地图及顺序'), ('participant_count', '人数'), ('mode', '模式'), ('role', '主辅机角色')):
        if a['conditions'][key] is None or b['conditions'][key] is None:
            limitations.append(label+'未同时核实，不支持归因服务器性能')
        elif a['conditions'][key] != b['conditions'][key]:
            limitations.append(label+'不同，仅能作描述性流量比较')
    if a['window'].get('start_basis') != b['window'].get('start_basis'):
        limitations.append('开局边界来源不同，不能当相同客户端scene时窗')
    if any(side['conditions'].get('participant_count_source') == 'settlement_recipients_not_start_confirmation' for side in (a,b)):
        limitations.append('人数来自结算接收者，不是开局全员确认人数')
    if a['window']['nominal_seconds'] != b['window']['nominal_seconds']:
        limitations.append('单局时长不同；总字节差包含时长影响，B/s仅用于描述')
    if not a['window']['whole_match_confirmed'] or not b['window']['whole_match_confirmed']:
        limitations.append('包含手动时间窗，不能称为两侧完整单局对比')
    differences = {}
    for group in GROUPS:
        differences[group] = {}
        for direction in ('send', 'receive'):
            differences[group][direction] = {}
            for metric in ('bytes', 'MiB', 'B_per_s', 'events_per_s'):
                x, y = a['metrics'][group][direction][metric], b['metrics'][group][direction][metric]
                ratio = None
                if x['min'] > 0:
                    ratio = interval(y['min']/x['max'], y['max']/x['min'])
                differences[group][direction][metric] = {
                    'delta_45_minus_180': interval(y['min']-x['max'], y['max']-x['min']),
                    'ratio_45_over_180': ratio}
    return {'status': '仅描述性比较' if limitations else '条件一致的完整窗口比较',
            'differences': differences, 'limitations': limitations}


def build_report(cases):
    sides = {}
    for label in ('180', '45'):
        case = cases.get(label)
        if case:
            try:
                sides[label] = summarize(case.get('summary'), case.get('traffic'), case.get('clock'),
                                         case.get('manual'), case.get('conditions'))
            except (ValueError, KeyError, TypeError, OverflowError):
                sides[label] = {'status': 'unavailable', 'issues': ['输入格式或时间边界无效'],
                                'conditions': conditions(None, None), 'metrics': None, 'window': None}
    return {'schema': 'qqt-traffic-comparison-v1', 'title': '180与45单局玩家流量比较',
            'measurement': 'ETW内核网络size和传输事件；不是物理线上包数，也不是游戏内部消息数',
            'sides': sides, 'comparison': compare(sides),
            'limits': ['字节保留ETW size原口径，不补算IP/TCP/UDP头',
                       '重传单列，未再加进data以免重复计数',
                       '每秒边缘及独立时钟误差给上下界，不作线性摊分',
                       '未输出地址、端口、账号、PID或原始日志']}


def markdown(report):
    def fmt(v):
        return '%g' % v['min'] if v['min'] == v['max'] else '%g～%g' % (v['min'], v['max'])
    lines = ['# '+report['title'], '', report['measurement'], '',
             '|服|范围|方向|bytes|MiB|B/s|传输事件/s|', '|---|---|---|---:|---:|---:|---:|']
    notes = []
    for label, side in report['sides'].items():
        if side.get('metrics'):
            for group in GROUPS:
                for direction in ('send', 'receive'):
                    value = side['metrics'][group][direction]
                    lines.append('|%s|%s|%s|%s|%s|%s|%s|' % (label, CN[group], CN[direction],
                        *(fmt(value[k]) for k in ('bytes', 'MiB', 'B_per_s', 'events_per_s'))))
        notes += ['', '**%s：%s**' % (label, side['status'])]
        if side.get('window'):
            w = side['window']
            notes.append('%s；%.3f秒；边界±%gms；%s → %s' % (
                w['method'], w['nominal_seconds'], w['boundary_uncertainty_ms'], w['start_client_utc'], w['end_client_utc']))
        if side.get('metric_scope'):
            notes.append(side['metric_scope'])
        if side.get('issues'):
            notes.append('限制：'+'；'.join(side['issues']))
    lines += notes
    comp = report['comparison']
    lines += ['', '**跨服结论：'+comp['status']+'**']
    if comp['differences']:
        for group in GROUPS:
            for direction in ('send', 'receive'):
                value = comp['differences'][group][direction]
                ratio = value['bytes']['ratio_45_over_180']
                lines.append('%s%s：45−180 bytes %s；45/180 %s；B/s差 %s。' % (
                    CN[group], CN[direction], fmt(value['bytes']['delta_45_minus_180']),
                    fmt(ratio) if ratio else '分母含零，不能计算',
                    fmt(value['B_per_s']['delta_45_minus_180'])))
    lines.extend(comp.get('limitations', []))
    lines += ['', '边缘误差和重传/丢失/缺段详见JSON；部分观察不提供完整差值。']
    return '\n'.join(lines)+'\n'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for label in ('180', '45'):
        parser.add_argument('--summary-'+label)
        parser.add_argument('--traffic-'+label)
        parser.add_argument('--clock-'+label, help='JSON: server_minus_client_ms, uncertainty_ms')
        parser.add_argument('--manual-'+label, help='JSON: 本机start_utc/end_utc，选填uncertainty_ms')
        parser.add_argument('--conditions-'+label, help='JSON: map_ids/participant_count/mode/role')
    parser.add_argument('--out', required=True, help='输出前缀；生成.json及.md')
    args = vars(parser.parse_args())
    cases = {}
    for label in ('180', '45'):
        if any(args.get(key+'_'+label) for key in ('summary', 'traffic', 'manual')):
            case = {}
            for key in ('summary', 'clock', 'manual', 'conditions'):
                path = args.get(key+'_'+label)
                if path:
                    case[key] = load_json(path)
            path = args.get('traffic_'+label)
            if path:
                case['traffic'] = load_traffic(path)
            cases[label] = case
    if not cases:
        parser.error('至少提供一侧服务端summary、客户端traffic或手动边界')
    result = build_report(cases)
    prefix = Path(args['out'])
    prefix.with_suffix('.json').write_text(json.dumps(result, ensure_ascii=False, indent=2, allow_nan=False), encoding='utf-8')
    prefix.with_suffix('.md').write_text(markdown(result), encoding='utf-8')
    print(json.dumps({'status': result['comparison']['status'], 'report_json': str(prefix.with_suffix('.json'))}, ensure_ascii=False))


if __name__ == '__main__':
    main()

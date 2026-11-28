"""Read-only legacy timing evidence. Never treats an in-match proof as scene ACK.

8b7823d3: proof stage_id is a wire generation, not an ordinal. stage_id==game_id
identifies the initial generation. elapsed_ns is monotonic objective duration;
log/created_utc follows persistence and is not its endpoint. No finite delay or
wall-clock error bound is established by these logs themselves.
"""
from datetime import datetime, timedelta, timezone
import hashlib
import json
from pathlib import Path
import re
import sqlite3

PROOF = re.compile(r'^stage_(\d+)_map_(\d+)_seed_(\d+)_elapsed_(\d+)ns_min_(\d+)ms_pending_final_winner$')
COMPLETE = {'adventure_room_match_completed','adventure_match_completed_room_retained',
            'competitive_room_match_completed'}


def utc(value):
    result=datetime.fromisoformat(value.replace('Z','+00:00'))
    if result.tzinfo is None:
        raise ValueError('UTC_REQUIRED')
    return result.astimezone(timezone.utc)


def stamp(value):
    return value.isoformat(timespec='microseconds').replace('+00:00','Z')


def identity(value):
    if isinstance(value,bool):
        raise ValueError('INVALID_ID')
    result=int(value)
    if not 0 < result < 2**32:
        raise ValueError('INVALID_ID')
    return result


def derive_times(rows, uin, game_id, room_id, max_evidence_delay_ms=None,
                 wall_clock_error_ms=None):
    # Caller must restrict rows to one verified server boot and a narrow UTC
    # window. Raw log game IDs alone cannot distinguish historical boot reuse.
    uin,game_id,room_id=identity(uin),identity(game_id),identity(room_id)
    assumed=max_evidence_delay_ms is not None and wall_clock_error_ms is not None
    if assumed and (not 0 <= max_evidence_delay_ms <= 3600000 or not 0 <= wall_clock_error_ms <= 60000):
        raise ValueError('ASSUMPTION_OUT_OF_RANGE')
    stages,observed,completion={},[],None
    for row in rows:
        if not isinstance(row,dict):continue
        try:
            t=utc(row['time']);room=identity(row.get('room_id'))
        except (ValueError,TypeError,KeyError,AttributeError,OverflowError):continue
        if room != room_id:continue
        event=row.get('event');result=row.get('result','')
        if not isinstance(result,str):continue
        candidate=row.get('game_id')
        if not candidate and event in COMPLETE:
            m=re.match(r'^game_(\d+)(?:_|$)',result)
            candidate=m[1] if m else None
        try:
            if identity(candidate)!=game_id:continue
        except (ValueError,TypeError):continue
        if event in COMPLETE:
            completion=t if completion is None else min(completion,t)
            continue
        # Account ownership is mandatory. Do not borrow another reporter's row.
        if str(row.get('account_id','')) != str(uin):continue
        if event=='spectator_source_authorized' and result=='source_ready':
            observed.append(t)
        if event!='minimum_victory_stage_evidence':continue
        match=PROOF.fullmatch(result)
        if not match:continue
        stage,map_id,seed,elapsed,minimum=(int(x) for x in match.groups())
        if (not 0<stage<2**32 or not 0<map_id<2**32 or not 0<seed<2**32
                or not 0<=elapsed<minimum*1000000 or elapsed>86400*10**9):continue
        observed.append(t)
        item={'stage_game_id':stage,'map_id':map_id,'is_first_generation':stage==game_id,
              'elapsed_ns':elapsed,'elapsed_seconds':elapsed/1e9,'evidence_logged_utc':stamp(t),
              'start_server_utc_range':None,'objective_end_server_utc_range':None,
              'traffic':None,'boundary_basis':'unknown_log_delay_and_wall_clock_error'}
        if assumed:
            delay=timedelta(milliseconds=max_evidence_delay_ms)
            error=timedelta(milliseconds=wall_clock_error_ms)
            duration=timedelta(microseconds=elapsed/1000)
            item['start_server_utc_range']={'earliest':stamp(t-delay-duration-error),'latest':stamp(t-duration+error)}
            item['objective_end_server_utc_range']={'earliest':stamp(t-delay-error),'latest':stamp(t+error)}
            item['boundary_basis']='derived_only_under_operator_declared_delay_and_clock_bounds'
        prior=stages.get(stage)
        if prior and (prior['map_id'],prior['elapsed_ns'])!=(map_id,elapsed):
            raise ValueError('CONFLICTING_STAGE_EVIDENCE')
        if prior is None or t<utc(prior['evidence_logged_utc']):stages[stage]=item
    values=sorted(stages.values(),key=lambda x:x['evidence_logged_utc'])
    first=min(observed) if observed else None
    window=None
    if first and completion and completion>first:
        window={'start_server_utc':stamp(first),'end_server_utc':stamp(completion),
                'kind':'observed_in_match_subset_not_full_match',
                'scene_confirmed':False,'whole_match_start_known':False,
                'usable_for':'同口径局内观察子窗口；需两侧独立时钟校正，不能称完整单局流量'}
    return {'schema':'qqt-legacy-times-v1','game_id':game_id,'room_id':room_id,
            'scene_confirmed':False,'whole_match_start_utc':None,
            'whole_match_completion_logged_utc':stamp(completion) if completion else None,
            'observed_comparison_window':window,'stages':values,
            'assumptions':{'max_evidence_delay_ms':max_evidence_delay_ms,'wall_clock_error_ms':wall_clock_error_ms,
                           'verified_by_source':False},
            'limitations':['调用者须保证同一次server boot窄窗；原JSONL无run_nonce，不能拼接跨重启历史',
                           'proof仅记录低于minimum阈值的可信关卡，缺失不能解释为该关不存在',
                           'stage_game_id是wire generation，不是第几关',
                           '日志时刻在持久化后，3秒DB timeout不是全部延迟的保证上界',
                           '授权旁观源只证明当时在局内，不证明新开局',
                           'stage elapsed不含后续捡物宽限；每关墙钟时间默认未知']}


def read_database(path, run_nonce, game_id, uin):
    """Only indexed exact-run reads, aggregate output, never account rows/IPs.

    The caller must obtain the correct boot/run nonce separately. Do not discover
    it by scanning every historical game_id or touching live player profiles.
    """
    if not isinstance(run_nonce,str) or not re.fullmatch('[0-9a-f]{32}',run_nonce):
        raise ValueError('EXACT_RUN_NONCE_REQUIRED')
    game_id,uin=identity(game_id),identity(uin)
    path=Path(path).resolve(strict=True)
    if not path.is_file():raise ValueError('DATABASE_FILE_REQUIRED')
    connection=sqlite3.connect(path.as_uri()+'?mode=ro',uri=True,timeout=1)
    connection.execute('PRAGMA query_only=ON')
    connection.execute('PRAGMA busy_timeout=1000')
    try:
        proof_rows=connection.execute('SELECT stage_id,proof_json,created_utc,proof_sha256 FROM minimum_victory_stage_proofs '
            'WHERE boot_nonce=? AND game_id=? AND owner_uin=? ORDER BY stage_id LIMIT 129',
            (run_nonce,game_id,uin)).fetchall()
        if len(proof_rows)>128:raise ValueError('PROOF_LIMIT')
        proofs=[]
        for stage,raw,created,digest in proof_rows:
            if hashlib.sha256(raw.encode('utf-8')).hexdigest()!=digest:
                raise ValueError('PROOF_HASH_MISMATCH')
            proof=json.loads(raw)
            if proof.get('game_id')!=game_id or proof.get('stage_id')!=stage:
                raise ValueError('PROOF_IDENTITY_MISMATCH')
            proofs.append({key:proof.get(key) for key in ('stage_id','map_id','elapsed_ns','minimum_ms')})
            proofs[-1]['created_utc']=created
        ledger=connection.execute('SELECT finalized,won,ready,whole_elapsed_ms,shortest_stage_ms,updated_unix,voided '
            'FROM adventure_reward_ledger WHERE run_nonce=? AND game_id=? AND uin=?',
            (run_nonce,game_id,uin)).fetchone()
        batch=connection.execute('SELECT recipients,created_unix FROM room_settlement_batches '
            'WHERE run_nonce=? AND game_id=?',(run_nonce,game_id)).fetchone()
        return {'game_id':game_id,'stage_proofs':proofs,
                'adventure_ledger':dict(zip(('finalized','won','ready','whole_elapsed_ms','shortest_stage_ms',
                                            'updated_unix','voided'),ledger)) if ledger else None,
                'settlement_batch':dict(zip(('recipients','created_unix'),batch)) if batch else None,
                'wall_start_utc':None,'wall_end_utc':None,
                'timestamp_note':'created/updated均为落库或更新时刻，不是精确战斗起止'}
    finally:
        connection.close()


def stage_traffic_bounds(evidence, records, clock):
    """Optional ETW bounds, only for explicitly assumed stage wall-time bounds.

    Reuses the validated metadata-only bucket reducer. It does not label a
    derived interval manual or scene-confirmed and never upgrades missing data.
    """
    from compare_traffic import summarize
    output=json.loads(json.dumps(evidence))
    offset=clock['server_minus_client_ms']
    clock_error=clock['uncertainty_ms']
    if isinstance(clock_error,bool) or clock_error<0:raise ValueError('CLOCK_ERROR_INVALID')
    for stage in output['stages']:
        start_range,end_range=stage['start_server_utc_range'],stage['objective_end_server_utc_range']
        if not start_range or not end_range:continue
        s0,s1=utc(start_range['earliest']),utc(start_range['latest'])
        e0,e1=utc(end_range['earliest']),utc(end_range['latest'])
        start=s0+(s1-s0)/2-timedelta(milliseconds=offset)
        end=e0+(e1-e0)/2-timedelta(milliseconds=offset)
        uncertainty=max((s1-s0).total_seconds(),(e1-e0).total_seconds())*500+clock_error
        if (end-start).total_seconds()*1000 <= uncertainty*2:continue
        result=summarize(None,records,manual={'start_utc':stamp(start),'end_utc':stamp(end),
                                           'uncertainty_ms':uncertainty})
        if result['window']:
            result['window']['method']='推导关卡边界及声明误差；不是手动或scene确认'
        stage['traffic']=result
    return output

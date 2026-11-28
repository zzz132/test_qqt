"""One bounded before/after loopback campaign; no installation or public traffic.

Reuses the original frozen 8/400/1200 trace, ordinary InMatch resolver/relay,
separate Go receiver and packets_N_bytes_N + unreported-tail reconciliation.
Server CPU excludes client CPU and setup. This is not NIC/public/game capacity.
"""
import argparse
import base64
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import subprocess
import time

ROOT=Path(__file__).resolve().parents[1]
spec=importlib.util.spec_from_file_location('qqt1_existing_load',ROOT/'scripts/run-qqt1-relay-trace-load.py')
legacy=importlib.util.module_from_spec(spec); spec.loader.exec_module(legacy)

def digest(p): return hashlib.sha256(p.read_bytes()).hexdigest()
def save(p,obj): p.write_text(json.dumps(obj,ensure_ascii=False,indent=2)+'\n',encoding='utf-8')

def qualified_cpu_reduction(before, after):
    # GetProcessTimes has finite CPU tick resolution. A zero/small sample is
    # not evidence of eliminating all server work. Keep the raw values but
    # never turn the 8-player calibration into a claimed 100% CPU reduction.
    if min(before, after) < 0.25:
        return None
    return (before-after)*100/before

def campaign(args):
    out=args.output.resolve(); out.mkdir(parents=True,exist_ok=True)
    marker=out/'qqt1-capacity.started'
    with marker.open('x') as f: f.write(legacy.utc())
    baseline=args.before.resolve(); candidate=args.after.resolve()
    for p in (baseline,candidate):
        if not p.is_file(): raise ValueError('missing verified binary')
    sources=['internal/server/probe/room_peer_udp.go','internal/server/probe/room_peer_compression.go',
        'internal/protocol/game/relay_codec.go','internal/server/probe/qqt1_relay_codec_load_windows_test.go',
        'internal/server/probe/qqt1_relay_trace_load_test.go','scripts/qqt1-compare-relay-preparation.py']
    hashes={n:digest(ROOT/n) for n in sources}
    receipt={'started':legacy.utc(),'campaign_runs':1,'baseline_commit':args.baseline_commit,
        'before_binary_sha256':digest(baseline),'after_binary_sha256':digest(candidate),
        'source_sha256':hashes,'steps':64,'duration_ms':22000,'repeat':1,'gomaxprocs':2,
        'cases':[],'comparisons':[],'commands':[],'queue_checks':[],'scope':
        'synthetic InMatch resolver/relay; no gameplay consumer, public network/NIC or high-load ingress queue',
        'direct_enabled':False,'installed':False,'deployed':False,'passed':False}
    result=out/'qqt1-capacity-result.json'
    save(result,receipt)
    env=dict(os.environ,GOMAXPROCS='2',QQT1_CODEC_LOAD_DIR=str(out),QQT1_CODEC_LOAD_STEPS='64',
        QQT1_CODEC_LOAD_DURATION_MS='22000',QQT1_CODEC_LOAD_REPEAT='1')
    env.pop('QQT1_CODEC_LOAD_PROFILE',None)
    try:
        for count in (8,400,1200):
            labels=['before','after'] if count!=400 else ['after','before']
            for label in labels:
                binary=baseline if label=='before' else candidate
                tag=f'{label}{count}'
                case_env=dict(env,QQT1_CODEC_LOAD_PARTICIPANTS=str(count),QQT1_CODEC_LOAD_LABEL=tag)
                command=[str(binary),'-test.run=^TestQQT1RelayCodecCapacity$','-test.v','-test.timeout=4m']
                log=out/f'qqt1-capacity-{tag}.log'
                print(f'BEGIN {tag} actual InMatch, 64 steps / 22s, raw + compression',flush=True)
                started=time.monotonic()
                with log.open('xb') as stream:
                    p=subprocess.run(command,cwd=ROOT,env=case_env,stdout=stream,stderr=subprocess.STDOUT,
                        creationflags=subprocess.CREATE_NO_WINDOW|subprocess.BELOW_NORMAL_PRIORITY_CLASS,timeout=250)
                receipt['commands'].append({'command':command,'env':{k:v for k,v in case_env.items() if k.startswith('QQT1_CODEC') or k=='GOMAXPROCS'},
                    'exit_code':p.returncode,'elapsed_seconds':time.monotonic()-started,'log':str(log)})
                current=[]
                for path in sorted(out.glob(tag+'-*/measurement.json')):
                    c=json.loads(path.read_text(encoding='utf-8'))
                    counters=legacy.counter_totals(path.parent,c['server'])
                    c['audit_counters']=counters
                    c['checks'].update(
                        write_and_receive_exact=counters['physical_output_datagrams']==c['received_packets'] and counters['physical_output_payload_bytes']==c['received_payload_bytes'],
                        packets_N_bytes_N_and_tail_exact=counters['legacy_packets_N_sum']+counters['legacy_tail_packets']==c['received_packets'] and counters['legacy_bytes_N_sum']+counters['legacy_tail_bytes']==c['received_payload_bytes'],
                        source_input_exact=counters['physical_input_datagrams']==c['source_packets'] and counters['physical_input_payload_bytes']==c['source_payload_bytes'],
                        compression_counter_exact=counters['compressed_output_datagrams']==c['received_compressed_packets'] and counters['compression_payload_bytes_saved']==c['restored_native_payload_bytes']-c['received_payload_bytes'],
                        physical_output_second_bins=counters['actual_output_utc_second_bins_complete'],
                        real_latency_samples_valid=legacy.verify_copy_latency_samples(path.parent,c),
                        no_write_error=counters['write_errors']==0)
                    c['passed']=c['passed'] and all(c['checks'].values())
                    c['implementation']=label; c['path']=str(path)
                    c['packet_receive_gap']=c['source_packets']*7-c['received_packets']
                    c['udp_ipv4_header_bytes_estimate']=c['received_packets']*28
                    c['wire_header_estimate_is_not_nic']=True
                    save(path.parent/'qqt1-reconciled.json',c)
                    receipt['cases'].append(c); current.append(c)
                print(f'END {tag} exit={p.returncode} complete_cases={len(current)}',flush=True)
                save(result,receipt)
                if count==8 and (p.returncode or len(current)!=2 or not all(c['passed'] for c in current)):
                    raise RuntimeError('8-player calibration failed; do not escalate resource load')
            cases=[c for c in receipt['cases'] if c['participants']==count]
            compressed={c['implementation']:c for c in cases if c['mode']=='compressed'}
            complete=len(cases)==4 and all(c['passed'] for c in cases)
            same_trace=len({c['trace_sha256'] for c in cases})==1
            same_native=len({c['native_streams_sha256'] for c in cases})==1
            comp={'participants':count,'integrity_passed':complete and same_trace and same_native,
                'same_frozen_input':same_trace,'same_native_streams_including_ack_retry_order':same_native,
                'offered_load_sustained':complete and all(c['all_offered_load_sustained'] for c in cases),
                'public_or_full_ingress_capacity_claimed':False,'new_network_payload_savings_bytes':None}
            if comp['integrity_passed'] and len(compressed)==2:
                a,b=compressed['before'],compressed['after']
                comp['equal_compressed_wire_byte_counts']=a['received_payload_bytes']==b['received_payload_bytes']
                comp['new_network_payload_savings_bytes']=a['received_payload_bytes']-b['received_payload_bytes']
                comp['server_cpu_seconds']=[a['server']['server_replay_cpu_seconds'],b['server']['server_replay_cpu_seconds']]
                x,y=comp['server_cpu_seconds']
                comp['observed_server_cpu_reduction_percent']=qualified_cpu_reduction(x,y)
                comp['cpu_small_sample_limit']=min(x,y)<0.25
                comp['receive_complete_seconds']=[a['replay_receive_complete_seconds'],b['replay_receive_complete_seconds']]
                comp['latency_ms']={k:[a['observed_copy_latency'][k],b['observed_copy_latency'][k]] for k in ('p50_ms','p95_ms','p99_ms')}
                comp['compression_packet_counts']=[a['received_compressed_packets'],b['received_compressed_packets']]
            receipt['comparisons'].append(comp); save(result,receipt)
        # Exercise the existing actual bounded ingress queue separately. These
        # small legacy traces do not negotiate compression, so do not label
        # their queue PASS as a compressed 1200-player ingress capacity result.
        prev=None
        for label,binary in [('before',baseline),('after',candidate)]:
            queue_dir=out/('qqt1-queue-'+label); queue_dir.mkdir()
            if prev:
                for p in prev.glob('frozen-*.json'): shutil.copy2(p,queue_dir/p.name)
            c=legacy.run_case(binary,queue_dir,8,32,2000,'enabled_main',1)
            receipt['queue_checks'].append({'implementation':label,'case':c})
            prev=queue_dir; save(result,receipt)
        receipt['passed']=len(receipt['comparisons'])==3 and all(c['integrity_passed'] for c in receipt['comparisons']) and all(q['case']['passed'] for q in receipt['queue_checks'])
    except Exception as e:
        receipt['error']=type(e).__name__+': '+str(e)
        raise
    finally:
        receipt['finished']=legacy.utc()
        receipt['source_sha256_after']={n:digest(ROOT/n) for n in sources}
        receipt['source_unchanged']=receipt['source_sha256_after']==hashes
        receipt['passed']=receipt['passed'] and receipt['source_unchanged']
        receipt['evidence_sha256']={str(p.relative_to(out)):digest(p) for p in out.rglob('*') if p.is_file() and p!=result and not p.name.endswith('.exe')}
        save(result,receipt)
    if not receipt['passed']: raise SystemExit('campaign has failures; retain exact gaps and do not claim capacity/savings')

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--output',required=True,type=Path); p.add_argument('--before',required=True,type=Path)
    p.add_argument('--after',required=True,type=Path); p.add_argument('--baseline-commit',required=True)
    campaign(p.parse_args())

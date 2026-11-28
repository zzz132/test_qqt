#!/usr/bin/env python3
"""Run C15 callbacks in original Python 2.3 with explicit UI/transport doubles.
Compiles all eight complete production payloads. Does not start Client.exe,
render a real window, connect a server, or alter an installed client.
"""
import argparse
import ast
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import time

ROOT = Path(__file__).resolve().parents[1]
UI = ROOT / 'scripts/feature-ui'
MODULES = ('uiRoom','uiMain','uiShop','uiGame','uiSelRoom','uiLogin','uiLogo','uiSelSect')

FIXTURE = r'''
import sys
import __builtin__
class Widget: pass
class Node:
    def __getattr__(self,name):
        value=Node();setattr(self,name,value);return value
class Clock:
    def time(self):return env['now']
class Native:
    def room_signup_ready(self):return env['capable']
    def feature_command(self,*args):
        env['calls'].append(('feature',args));return env['send_result']
    def adventure_notice(self):
        if env['queue']:return env['queue'].pop(0)
        return ''
def capture(path):env['visible']=1;env['calls'].append(('capture',path))
def chat(*args):
    env['calls'].append(('section',args))
    if env['switch_during_send']:env['account']+=1
def setup():
    global env,native,ns
    env={'now':100.0,'account':1000001,'screen':'room','capable':1,'visible':1,'send_result':1,'switch_during_send':0,'queue':[],'calls':[],'text':{},'enabled':{}}
    native=Native();sys.modules['qqtfeatures']=native
    ns={'__name__':'c15_fixture','__builtins__':__builtin__,'qqtBuiltins':__builtin__, 'TDlg':Widget,'TLabel':Widget,'TStatic':Widget,'QQTRoomFeatureButton':Widget,'QQTRoomOptions':Node(),'UI_children_room':Node(),
      'dt_center':1,'dt_vcenter':2,'qqtRoomCurrentID':73,'qqtNativeFeatures':native,
      'GetLocalUin':lambda:env['account'],'Win_GetCurScreen':lambda:env['screen'],'Win_IsVisible':lambda p:env['visible'],
      'Win_SetText':lambda p,v:env['text'].__setitem__(p,v),'Win_EnableWidget':lambda p,v:env['enabled'].__setitem__(p,v),
      'Win_ShowWidget':lambda *a:env['calls'].append(('show',a)),'Win_SetFocus':lambda *a:env['calls'].append(('focus',a)),
      'UserReady':lambda *a:env['calls'].append(('start',a)),'GetSeatInfo':lambda x:None,
      'SetWisperPlayer':lambda *a:env['calls'].append(('whisper',a)),'SectionChat':chat,'ui_setCapture':capture,
      'qqtReceiveFriendTrack':lambda *a:0,'qqtReceiveSpectator':lambda *a:0,'qqtReceiveAdventureProgress':lambda *a:0,'qqtReceiveAdventureTier':lambda *a:0,'qqtUpdateDifficulty':lambda:None,'qqtPumpRoomPetAppearance':lambda:None}
    exec helper in ns
    exec fragment in ns
    exec drain in ns
    exec watcher in ns
    ns['qqtSignupTime']=Clock();ns['qqtAdventureNoticeBuiltins']=__builtin__
    __builtin__.qqtDrainAdventureNotices=ns['qqtDrainAdventureNotices']
    ns['qqtUpdateRoomSignup']();env['calls'][:]=[]
def receive(**changes):
    values={'account':1000001,'room':73,'instance':11,'epoch':2,'revision':4,'phase':2,'owner':1,'mine':1,'map':901,'type':0,'free':0,'random':0,'capacity':8,'reason':'open','rows':'1,1,1,0,0,1;2,2,2,0,1,1'}
    values.update(changes)
    message='QQT_ROOM_SIGNUP|%(account)d|STATE|%(room)d|%(instance)d|%(epoch)d|%(revision)d|%(phase)d|%(owner)d|%(mine)d|%(map)d|%(type)d|%(free)d|%(random)d|%(capacity)d|%(reason)s|%(rows)s'%values
    return ns['qqtReceiveRoomSignup'](message)
def commands():return [args for kind,args in env['calls'] if kind=='feature']
def starts():return [args for kind,args in env['calls'] if kind=='start']
def enabled(action):return env['enabled'].get('UI.room.qqtSignup.'+action,0)
def paint():ns['qqtSignupPaint']()
def send(action):ns['qqtSignupSend'](action)
def test_sync_poll_interval_and_hidden():
    ns['qqtSignupRetry']=0;ns['qqtUpdateRoomSignup']();assert commands()==[(1,'/qqt room-signup sync')]
    ns['qqtUpdateRoomSignup']();assert len(commands())==1
    env['now']+=2;ns['qqtUpdateRoomSignup']();assert len(commands())==2
    receive();env['visible']=0;env['now']+=2;ns['qqtUpdateRoomSignup']();assert len(commands())==2
def test_atomic_snapshot_and_old_revision():
    receive();old=ns['qqtSignupState'];receive(revision=3);assert ns['qqtSignupState'] is old
    receive(rows='1,1,1,0,0,1;1,2,2,0,1,1');assert ns['qqtSignupState'] is old
    receive(capacity=9);assert ns['qqtSignupState'] is old
    receive(instance=10,revision=999);assert ns['qqtSignupState'] is old
    receive(instance=12,revision=1);assert ns['qqtSignupState']['token']==(12,2)
def test_epoch_never_regresses():
    receive();old=ns['qqtSignupState'];receive(epoch=1,revision=5);assert ns['qqtSignupState'] is old
def test_same_revision_cannot_change_snapshot():
    receive();old=ns['qqtSignupState'];receive(revision=4,map=902);assert ns['qqtSignupState'] is old
def test_room_change_rejects_old_snapshot():
    receive();ns['qqtRoomCurrentID']=74;ns['qqtUpdateRoomSignup']();assert ns['qqtSignupState'] is None
    receive();assert ns['qqtSignupState'] is None
    receive(room=74,instance=12);assert ns['qqtSignupState']['token'][0]==12
def test_account_change_rejects_old_snapshot():
    receive();env['account']=1000002;ns['qqtUpdateRoomSignup']();assert ns['qqtSignupState'] is None
    receive();assert ns['qqtSignupState'] is None
    receive(account=1000002);assert ns['qqtSignupState'] is not None
def test_old_context_start_before_watcher_account():
    receive();env['account']=1000002;ns['qqtSignupStart']();assert not starts()
def test_old_context_start_before_watcher_room():
    receive();ns['qqtRoomCurrentID']=74;ns['qqtSignupStart']();assert not starts()
def test_old_context_send_before_watcher_room():
    receive();ns['qqtRoomCurrentID']=74;send('leave');assert not commands()
def test_old_account_send_before_watcher():
    receive();env['account']=1000002;send('leave');assert not commands()
def test_account_switch_inside_helper():
    receive();env['switch_during_send']=1;send('leave');assert not commands();assert env['account']==1000002
def test_native_missing_disables_all_controls():
    receive();ns['qqtNativeFeatures']=None;ns['qqtUpdateRoomSignup']();assert not [a for a in ('open','closeRound','join','leave','ready','start') if enabled(a)]
def test_native_missing_start_is_inert():
    receive();ns['qqtNativeFeatures']=None;ns['qqtSignupStart']();assert not starts()
def test_native_missing_send_and_sync_are_inert():
    receive();ns['qqtNativeFeatures']=None;send('join');ns['qqtSignupRetry']=0;ns['qqtUpdateRoomSignup']();assert not commands()
def test_stale_state_disables_and_blocks_send():
    receive();env['now']+=7;paint();assert not [v for v in env['enabled'].values() if v];send('join');assert not commands()
def test_stale_state_start_is_inert():
    receive();env['now']+=7;ns['qqtSignupStart']();assert not starts()
def test_owner_start_needs_all_enrolled_ready():
    receive(rows='1,1,1,0,0,1;2,2,2,0,0,0');paint();assert not enabled('start');ns['qqtSignupStart']();assert not starts()
def test_valid_owner_start_uses_original_native_request():
    receive();paint();assert enabled('start');ns['qqtSignupStart']();assert starts()==[(0,)] and not commands()
def test_member_controls_and_ready_toggle():
    receive(mine=2);paint();assert enabled('ready') and not enabled('start') and not enabled('open')
    callback=ns['QQTRoomSignup'].children.ready.__dict__['OnClick'];callback(None);assert commands()==[(1,'/qqt room-signup unready 73 11 2')]
def test_open_close_join_leave_controls():
    receive(phase=0);paint();assert enabled('open') and not enabled('closeRound')
    receive(revision=5,phase=2,mine=2,rows='1,1,1,0,0,1;2,2,2,0,0,0');paint();assert enabled('join') and not enabled('leave') and not enabled('ready')
    ns['QQTRoomSignup'].children.join.__dict__['OnClick'](None);assert commands()==[(1,'/qqt room-signup join 73 11 2')]
def test_busy_prevents_duplicate_action():
    receive();send('leave');send('leave');assert len(commands())==1
def test_failed_native_send_does_not_claim_pending():
    receive();env['send_result']=0;send('leave');assert ns['qqtSignupBusy']==0 and ns['qqtSignupError']
def test_error_requires_exact_room_instance_epoch():
    receive();send('leave');busy=ns['qqtSignupBusy'];ns['qqtReceiveRoomSignup']('QQT_ROOM_SIGNUP|1000001|ERROR|73|11|1|657272');assert ns['qqtSignupBusy']==busy
    ns['qqtReceiveRoomSignup']('QQT_ROOM_SIGNUP|1000001|ERROR|73|11|2|657272');assert ns['qqtSignupError']=='err' and not ns['qqtSignupBusy']
def test_receipt_queue_routes_only_current_account():
    env['queue'].append('QQT_ROOM_SIGNUP|1000002|STATE|73|11|2|4|2|1|1|901|0|0|0|8|open|1,1,1,0,0,1');ns['qqtDrainAdventureNotices']();assert ns['qqtSignupState'] is None
    env['queue'].append('QQT_ROOM_SIGNUP|1000001|STATE|73|11|2|4|2|1|1|901|0|0|0|8|open|1,1,1,0,0,1');ns['qqtDrainAdventureNotices']();assert ns['qqtSignupState'] is not None
def test_hidden_or_nonroom_does_not_start_or_send():
    receive();env['screen']='selRoom';ns['qqtSignupStart']();send('leave');assert not starts() and not commands()
def test_duplicate_snapshot_preserves_pending_and_error():
    receive();send('leave');busy=ns['qqtSignupBusy'];receive();assert ns['qqtSignupBusy']==busy
    env['now']+=1;receive();assert ns['qqtSignupSeen']==env['now'] and ns['qqtSignupBusy']==busy
    receive(epoch=3,revision=5);assert ns['qqtSignupBusy']==0 and ns['qqtSignupState']['token']==(11,3)
def test_pending_timeout_allows_retry_only_while_fresh():
    receive();send('leave');env['now']+=2;send('leave');assert len(commands())==1
    env['now']+=1;send('leave');assert len(commands())==2
    env['now']+=4;send('leave');assert len(commands())==2
def test_start_is_also_debounced():
    receive();ns['qqtSignupStart']();ns['qqtSignupStart']();assert len(starts())==1
def test_complete_button_callbacks_send_server_token():
    receive(phase=0);ns['QQTRoomSignup'].children.open.__dict__['OnClick'](None);assert commands()[-1]==(1,'/qqt room-signup open 73 11 2')
    receive(phase=2,revision=5);ns['QQTRoomSignup'].children.closeRound.__dict__['OnClick'](None);assert commands()[-1]==(1,'/qqt room-signup close 73 11 2')
    receive(mine=2,revision=6,rows='1,1,1,0,0,1;2,2,2,0,0,1');ns['QQTRoomSignup'].children.ready.__dict__['OnClick'](None);assert commands()[-1]==(1,'/qqt room-signup ready 73 11 2')
    receive(mine=2,revision=7);ns['QQTRoomSignup'].children.leave.__dict__['OnClick'](None);assert commands()[-1]==(1,'/qqt room-signup leave 73 11 2')
def test_actual_room_watcher_runs_signup_at_250ms():
    ns['sc_getDeltaTick']=lambda:125
    for callback in ('qqtInstallRoomStateHooks','qqtPollRoomSettings','qqtUpdateTodayAdventureRoom'):
        ns[callback]=lambda:None
    ns['qqtSignupRetry']=0;watch=ns['QQTRoomStateWatcher'].__dict__['OnDraw']
    watch();assert not commands();watch();assert commands()==[(1,'/qqt room-signup sync')]
def test_full_fragment_installs_ui_and_private_receiver():
    assert ns['UI_children_room'].children.qqtSignup is ns['QQTRoomSignup']
    assert ns['QQTRoomOptions'].children.signup is ns['QQTRoomSignupEntry']
    assert __builtin__.qqtReceiveRoomSignup is ns['qqtReceiveRoomSignup']
def test_native_readiness_false_disables_controls():
    receive();env['capable']=0;ns['qqtUpdateRoomSignup']();assert not [v for v in env['enabled'].values() if v]
    send('leave');ns['qqtSignupStart']();assert not commands() and not starts()
failures=[];passed=[]
test_names=[n for n in globals().keys() if n.startswith('test_')];test_names.sort()
for name in test_names:
    setup()
    try:
        globals()[name]()
        passed.append(name);print 'PASS',name
    except Exception:
        failures.append(name);print 'FAIL',name;print sys.exc_info()[0],str(sys.exc_info()[1])
print 'C15_COUNTS',len(passed),len(failures)
if failures:raise AssertionError(','.join(failures))
'''

def main():
    ap=argparse.ArgumentParser(description=__doc__)
    ap.add_argument('--output',type=Path,required=True)
    ap.add_argument('--python-dll',type=Path,required=True)
    args=ap.parse_args();out=args.output.resolve();out.mkdir(parents=True,exist_ok=True)
    spec=importlib.util.spec_from_file_location('c15_patch',ROOT/'scripts/patch-python23-feature-ui.py')
    patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    script='import sys\nassert sys.version_info[:2] == (2, 3)\nprint \"PYTHON_VERSION\",sys.version\n'
    inputs=[]
    for name in MODULES:
        path=UI/(name+'.py');payload=patch.payload_for(path)
        script+='compile(%r,%r,"exec")\nprint "PASS full Python 2.3 compile %s"\n'%(payload.decode('ascii'),name,name)
        inputs.append(dict(module=name,payload_sha256=hashlib.sha256(payload).hexdigest(),bytes=len(payload)))
    def escaped(path):
        return ''.join(chr(b) if b<128 else '\\x%02x'%b for b in path.read_text(encoding='utf-8').replace('coding: utf-8','coding: ascii').encode('gbk'))
    script+='helper='+repr(escaped(UI/'feature_commands_fragment.py'))+'\n'
    script+='fragment='+repr(escaped(UI/'room_signup_fragment.py'))+'\n'
    source=(UI/'adventure_progress_fragment.py').read_text(encoding='utf-8');tree=ast.parse(source)
    node=next(n for n in tree.body if isinstance(n,ast.FunctionDef) and n.name=='qqtDrainAdventureNotices')
    text='\n'.join(source.splitlines()[node.lineno-1:node.end_lineno])
    script+='drain='+repr(''.join(chr(b) if b<128 else '\\x%02x'%b for b in text.encode('gbk')))+'\n'
    room_source=(UI/'uiRoom.py').read_text(encoding='utf-8');tree=ast.parse(room_source)
    watcher=next(n for n in tree.body if isinstance(n,ast.ClassDef) and n.name=='QQTRoomStateWatcher')
    text='\n'.join(room_source.splitlines()[watcher.lineno-1:watcher.end_lineno])
    script+='watcher='+repr(text)+'\n'+FIXTURE
    history=out/'commands.json';commands=json.loads(history.read_text(encoding='utf-8')) if history.exists() else []
    number='%03d'%len(commands);path=out/(number+'-c15-python23.py');path.write_bytes(script.encode('ascii'))
    argv=[str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),'-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(args.python_dll.resolve()),'-ScriptFile',str(path)]
    start=time.time();proc=subprocess.run(argv,capture_output=True,timeout=120,cwd=out);log=out/(number+'-python23.log');log.write_bytes(proc.stdout+proc.stderr)
    commands.append(dict(argv=argv,cwd=str(out),exit_code=proc.returncode,elapsed_seconds=time.time()-start,log=str(log)))
    history.write_text(json.dumps(commands,ensure_ascii=False,indent=2),encoding='utf-8')
    output=(proc.stdout+proc.stderr).decode('utf-8',errors='replace');print(output[-16000:])
    result=dict(status='passed' if proc.returncode==0 else 'failed',scope='Original Python 2.3 compiles all eight full payloads and executes complete C15 fragment, shared command helper, and actual notice-drain function and room watcher with explicit engine doubles. No live UI rendering or network.',payloads=inputs,passed=[l for l in output.splitlines() if l.startswith('PASS ')],failed=[l for l in output.splitlines() if l.startswith('FAIL ')],commands=commands,files=[dict(path=str(p.resolve()),sha256=hashlib.sha256(p.read_bytes()).hexdigest()) for p in [Path(__file__),args.python_dll,UI/'room_signup_fragment.py',UI/'feature_commands_fragment.py',UI/'adventure_progress_fragment.py',UI/'uiRoom.py',ROOT/'scripts/patch-python23-feature-ui.py',path,log]])
    result['behavior_tests_passed']=sum(line.startswith('PASS test_') for line in output.splitlines())
    result['full_payload_compiles_passed']=sum(line.startswith('PASS full Python 2.3 compile ') for line in output.splitlines())
    result['repairs']=['Shared current account/room/screen/native/freshness/busy/action eligibility for controls and callbacks','Monotonic instance, epoch and revision; identical snapshots refresh age without clearing a pending action','Native send failure stays idle with an error; successful action and start are debounced']
    result['limits']=['Eight complete payloads compiled; C15 fragment, helper, notice drain and room watcher executed with engine doubles.','No live rendering, real mouse interaction, native network request, game process, install or deployment.']
    (out/('result-'+number+'.json')).write_text(json.dumps(result,ensure_ascii=False,indent=2),encoding='utf-8')
    (out.parent/'C15-result.json').write_text(json.dumps(result,ensure_ascii=False,indent=2),encoding='utf-8')
    raise SystemExit(proc.returncode)

if __name__=='__main__':main()

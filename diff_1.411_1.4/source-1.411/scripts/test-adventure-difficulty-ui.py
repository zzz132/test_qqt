#!/usr/bin/env python3
"""Run the real difficulty fragment in retail Python 2.3, with UI/transport doubles."""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]
FIXTURE = r'''
import sys, __builtin__
class Widget: pass
class Node: pass
class Clock:
    def time(self):return env['now']
class Native:
    def adventure_difficulty_ready(self):return env['capable']
    def feature_command(self,*args):env['calls'].append(args);return env['send']
native=Native();sys.modules['qqtfeatures']=native
def setup():
    global env,ns
    env={'now':100.0,'account':1000001,'screen':'room','visible':1,'capable':1,'send':1,'calls':[],'texts':{},'enabled':{}}
    children=Node();children.children=Node()
    ns={'__name__':'difficulty_fixture','__builtins__':__builtin__,'TDlg':Widget,'TLabel':Widget,'QQTRoomFeatureButton':Widget,
      'UI_children_room':children,'dt_center':1,'dt_vcenter':2,'qqtRoomCurrentID':73,'qqtNativeFeatures':native,
      'GetLocalUin':lambda:env['account'],'Win_GetCurScreen':lambda:env['screen'],'Win_IsVisible':lambda p:env['visible'],
      'Win_SetText':lambda p,v:env['texts'].__setitem__(p,v),'Win_EnableWidget':lambda p,v:env['enabled'].__setitem__(p,v),
      'Win_ShowWidget':lambda *a:None,'ui_setCapture':lambda *a:None,'SetWisperPlayer':lambda *a:None,'SectionChat':lambda *a:None}
    exec helper in ns
    exec fragment in ns
    ns['qqtDifficultyTime']=Clock()
    ns['qqtUpdateDifficulty']();env['calls'][:]=[]
def receive(**changes):
    s={'uin':1000001,'room':73,'instance':11,'revision':5,'owner':1,'mine':1,'map':1623,'type':2,'phase':1,'level':0,'contest':0,'open':1}
    s.update(changes)
    return ns['qqtReceiveDifficulty']('QQT_DIFFICULTY|%(uin)d|STATE|%(room)d|%(instance)d|%(revision)d|%(owner)d|%(mine)d|%(map)d|%(type)d|%(phase)d|%(level)d|%(contest)d|%(open)d'%s)
def test_no_difficulty_entry_or_set_even_with_old_server_open():
    for level in range(10):
        receive(level=level,open=1)
        assert ns['qqtDifficultyState']['level']==0 and ns['qqtDifficultyState']['open']==0
        assert not ns['qqtChooseDifficulty'](level)
        assert not ns['qqtOpenDifficulty']()
        ns['qqtUpdateDifficulty']()
    assert not [call for call in env['calls'] if 'pve-difficulty' in call[1]]
    assert ns['QQTDifficultyEntry'].visible==0 and ns['QQTDifficultyDialog'].visible==0

def test_neutral_metadata_preserves_owner_and_generation():
    receive(owner=2,mine=1,revision=6,level=9)
    state=ns['qqtDifficultyState']
    assert (state['owner'],state['mine'],state['revision'],state['instance'])==(2,1,6,11)
    assert state['level']==state['open']==0
    for changes in ({'uin':1000002},{'room':74},{'revision':4},{'instance':10},{'level':10},{'level':-1}):
        receive(**changes);assert ns['qqtDifficultyState'] is state

def test_owner_sync_retry_is_bounded_and_does_not_send_difficulty_request():
    ns['qqtDifficultyRetry']=0
    for n in range(20):ns['qqtUpdateDifficulty']()
    assert env['calls']==[(1,'/qqt room-options owner-sync 1')]
    env['now']+=5;ns['qqtUpdateDifficulty']();assert len(env['calls'])==2
    receive();env['now']+=100;ns['qqtUpdateDifficulty']();assert len(env['calls'])==2
    ns['qqtRoomCurrentID']=74;ns['qqtUpdateDifficulty']();assert ns['qqtDifficultyState'] is None

def test_old_thirteen_field_snapshot_is_neutral():
    ns['qqtReceiveDifficulty']('QQT_DIFFICULTY|1000001|STATE|73|11|5|1|1|1623|2|1|9|0')
    assert ns['qqtDifficultyState']['level']==ns['qqtDifficultyState']['open']==0
    assert not ns['qqtChooseDifficulty'](9)

def test_account_screen_and_missing_module_never_set_or_reopen():
    receive();env['account']+=1;assert not ns['qqtChooseDifficulty'](9)
    ns['qqtUpdateDifficulty']();assert ns['qqtDifficultyState'] is None
    env['capable']=0;env['calls'][:]=[]
    for n in range(20):ns['qqtUpdateDifficulty']()
    assert env['calls']==[]
    env['screen']='game';ns['qqtUpdateDifficulty']();assert env['calls']==[]

names=[name for name in globals().keys() if name.startswith('test_')];names.sort()
for name in names:
    setup();globals()[name]();print 'PASS',name
'''

def main():
    p=argparse.ArgumentParser();p.add_argument('--output',type=Path,required=True);p.add_argument('--python-dll',type=Path,required=True);args=p.parse_args()
    args.output.mkdir(parents=True,exist_ok=True)
    spec=importlib.util.spec_from_file_location('ui_patch',ROOT/'scripts/patch-python23-feature-ui.py');patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    script='import sys\nassert sys.version_info[:2]==(2,3)\n'
    for name in ('uiRoom','uiMain','uiShop','uiGame','uiSelRoom','uiLogin','uiLogo','uiSelSect'):
        payload=patch.payload_for(ROOT/'scripts/feature-ui'/(name+'.py'))
        script+='compile(%r,%r,"exec")\nprint "PASS compile %s"\n'%(payload.decode('ascii'),name,name)
    for var,file in [('helper','feature_commands_fragment.py'),('fragment','adventure_difficulty_fragment.py')]:
        raw=(ROOT/'scripts/feature-ui'/file).read_text(encoding='utf-8').replace('coding: utf-8','coding: ascii').encode('gbk')
        escaped=''.join(chr(b) if b<128 else '\\x%02x'%b for b in raw)
        script+=var+'='+repr(escaped)+'\n'
    source=args.output/'difficulty-python23.py';source.write_bytes((script+FIXTURE).encode('ascii'))
    argv=[str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),'-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(args.python_dll.resolve()),'-ScriptFile',str(source.resolve())]
    result=subprocess.run(argv,capture_output=True,timeout=90);(args.output/'python23.log').write_bytes(result.stdout+result.stderr)
    (args.output/'command.json').write_text(json.dumps({'argv':argv,'exit_code':result.returncode},ensure_ascii=False,indent=2),encoding='utf-8')
    print((result.stdout+result.stderr).decode('utf-8','replace'));raise SystemExit(result.returncode)
if __name__=='__main__':main()

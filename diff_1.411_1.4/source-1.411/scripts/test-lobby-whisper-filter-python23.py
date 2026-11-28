"""Retail whisper callback plus the real CAP receiver; native widgets are doubles."""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def function_source(text, name):
    start = text.index('def ' + name + '(')
    end = text.find('\ndef ', start + 4)
    return text[start:] if end < 0 else text[start:end]


FIXTURE = r'''
import marshal,sys
assert sys.version_info[:2]==(2,3)
Function=type(lambda:None)
def find(code,name):
    for value in code.co_consts:
        if hasattr(value,'co_code') and value.co_name==name:return value
    raise AssertionError(name)
f=file(retail_path,'rb');f.read(8);retail=marshal.load(f);f.close()
calls=[];images={};texts={};screen='selRoom'
uin=1000001;ChatMode=1;curGameMode=3;GameType=2;roomPagePos=24
gameModeList=[(0,'all','all'),(1,'a','a'),(2,'b','b'),(13,'forest','forest')]
qqtScreenAllowed=1;qqtScreenViewing=qqtScreenPending=qqtScreenSourcePending=qqtScreenStatusPending=0
uiPlayerInfoDlg='UI.playerInfoDlg'
class Detail:m_dwFriendUin=1000002
def GetPlayerDetail():return Detail()
def GetLocalUin():return uin
def Win_GetCurScreen():return screen
def Win_GetText(path):return 'friend'
def Win_ShowWidget(*args):pass
def Win_SetText(path,text):texts[path]=text
def Win_SetImg(path,img):images[path]=img
def SetWisperPlayer(account,name):calls.append(('whisper',account,name))
def ChangeChatMode(value):calls.append(('chatmode',value))
def UpdateUIWisper():calls.append(('whisper-ui',))
def request_UserSelGameModeList(value):calls.append(('filter-query',value))
def qqtScreenCanWatch():return qqtScreenAllowed
def qqtScreenRefreshCards():calls.append(('cards',))
def qqtScreenClose():calls.append(('close',))
NotifyWisper=Function(find(retail,'NotifyWisper'),globals())
exec private_source
exec receiver_source
exec old_prepare
qqtReceiveSpectator(system_name,0,'QQT_SPECTATE|1000001|CAP|1')
assert curGameMode==0 and ('filter-query',0) in calls
print 'PASS original_CAP_reproduces_filter_reset'
exec prepare_source
for allowed in (0,1):
    for selected in range(len(gameModeList)):
        calls[:]=[];curGameMode=selected;roomPagePos=24;GameType=2
        before=(curGameMode,roomPagePos,GameType)
        qqtProfilePrivateChat('private-button')
        for repeat in range(20):
            qqtReceiveSpectator(system_name,0,'QQT_SPECTATE|1000001|CAP|%d'%allowed)
        assert before==(curGameMode,roomPagePos,GameType)
        assert ('whisper',1000002,'friend') in calls
        assert not [call for call in calls if call[0]=='filter-query']
        print 'PASS retail_whisper_CAP_keeps_filter_page',allowed,selected
screen='room';calls[:]=[]
qqtReceiveSpectator(system_name,0,'QQT_SPECTATE|1000001|CAP|1')
assert not [call for call in calls if call[0]=='filter-query']
screen='selRoom';calls[:]=[]
qqtReceiveSpectator('player',1000002,'QQT_SPECTATE|1000001|CAP|1')
qqtReceiveSpectator(system_name,0,'QQT_SPECTATE|1000002|CAP|1')
assert calls==[]
print 'PASS foreign_scene_and_forged_CAP_cannot_change_filter'
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--python-dll', type=Path, required=True)
    parser.add_argument('--ui-directory', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=False)
    spec = importlib.util.spec_from_file_location('patch_ui', ROOT/'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    folder = ROOT/'scripts/feature-ui'
    baseline = subprocess.check_output(['git', '-C', str(ROOT), 'show', 'd3102141:scripts/feature-ui/uiSelRoom.py']).decode('utf-8')
    sources = {
        'prepare_source': function_source((folder/'uiSelRoom.py').read_text('utf-8'), 'qqtScreenPrepareLobby'),
        'old_prepare': function_source(baseline, 'qqtScreenPrepareLobby'),
        'receiver_source': function_source((folder/'spectator_fragment.py').read_text('utf-8'), 'qqtReceiveSpectator'),
        'private_source': function_source((folder/'uiMain.py').read_text('utf-8'), 'qqtProfilePrivateChat'),
    }
    script = 'retail_path=u' + ascii(str((args.ui_directory/'uiSelRoom.pyc').resolve())) + '\n'
    script += "system_name='\\xcf\\xb5\\xcd\\xb3'\n"
    for key, source in sources.items():
        script += key + '=' + repr(patch.ascii_gbk_source(source)) + '\n'
    source_path = args.output/'whisper-filter-python23.py'
    source_path.write_text(script + FIXTURE, encoding='ascii', newline='\n')
    command = [str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),
               '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-File', str(ROOT/'scripts/run-python23.ps1'),
               '-PythonDll', str(args.python_dll.resolve()), '-ScriptFile', str(source_path.resolve())]
    run = subprocess.run(command, capture_output=True, timeout=90)
    (args.output/'python23.log').write_bytes(run.stdout + run.stderr)
    inputs = [args.python_dll, args.ui_directory/'uiSelRoom.pyc', *(folder/name for name in ('uiSelRoom.py','spectator_fragment.py','uiMain.py'))]
    result = {'exit_code': run.returncode, 'argv': command,
              'inputs': [{'path': str(p.resolve()), 'sha256': hashlib.sha256(p.read_bytes()).hexdigest()} for p in inputs],
              'native_UI_and_network_executed': False}
    (args.output/'result.json').write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding='utf-8')
    print((run.stdout + run.stderr).decode('utf-8','replace'))
    raise SystemExit(run.returncode)


if __name__ == '__main__':
    main()

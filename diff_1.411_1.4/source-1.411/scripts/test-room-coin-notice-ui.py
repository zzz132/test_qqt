#!/usr/bin/env python3
"""Run installed uiMain's real notice drain/event functions in Python 2.3.

Native queue and drawing are API fixtures; no game/plugin/network is started.
Installed bytecode and Python DLL are read-only. Outputs are isolated QA files.
"""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]

FIXTURE = r'''
import marshal
CodeType=type(compile('pass','fixture','exec'))
FunctionType=type(lambda:None)
def find(code,name):
    if code.co_name==name:return code
    for value in code.co_consts:
        if type(value)==CodeType:
            result=find(value,name)
            if result is not None:return result
    return None
def load(path):
    stream=open(path,'rb');stream.read(8);result=marshal.load(stream);stream.close();return result
class Holder:pass
class TStatic:pass
class TLabel:pass
class UIBase:
    def OnInit(*args):life.append('main-inherited')
class UI(UIBase):
    class children:
        class room:
            class children:
                class leave:pass
roomNS={}
exec 'roomID=41\ndef leave(this=None):pass' in roomNS
class LeaveBase:OnClick=roomNS['leave']
class Leave(LeaveBase):pass
UI.children.room.children.leave=Leave
drawflag_win_fill=1;drawflag_win_edge=2;dt_left=0;dt_right=2;dt_vcenter=4
account=1000001L;screen='room';shown={};texts={};rects={};timers={};captures=[];focuses=[];footers=[];life=[];nativeReads=[];uinReads=[]
value_channel_winrect=1;value_channel_clientrect=2
def originalLife(*args):life.append(1)
class ScreenBase:OnInit=originalLife
def screenType():
    class Screen(ScreenBase):pass
    return Screen
for name in ['game','room','login','selSect','selRoom']:
    obj=getattr(UI.children,name,None)
    if obj is None:obj=screenType();setattr(UI.children,name,obj)
    if name=='room':
        class RoomScreen(ScreenBase):children=obj.children
        UI.children.room=RoomScreen
def GetLocalUin():uinReads.append(1);return account
def Win_GetCurScreen():return screen
def Win_ShowWidget(path,value):shown[path]=value
def Win_SetText(path,value):texts[path]=value
def Win_SetRect(path,channel,x,y,w,h):rects[(path,channel)]=(x,y,w,h)
def Win_Timer(path,value):timers[path]=value
def Win_SetCapture(*args):captures.append(args)
def Win_SetFocus(*args):focuses.append(args)
class Clock:
    now=0
    def clock(self):return self.now
clock=Clock()
class Native:
    queue=[]
    def adventure_notice(self):
        if self.queue:return self.queue.pop(0)
        return ''
    def adventure_damage_status(self):nativeReads.append(1);raise AssertionError('must not poll native status')
qqtNativeFeatures=Native()
import __builtin__ as qqtAdventureNoticeBuiltins
def qqtAdvertiseBlastWave():pass
def qqtAdventureNoticeReady():return 1
def no(*args):return 0
qqtReceiveTodayAdventure=qqtReceiveFriendTrack=qqtReceiveSpectator=qqtReceiveAdventureProgress=qqtReceiveAdventureTier=no
qqtEventAccount=account
qqtEventPublished={}
def qqtEventFooter():footers.append(1)
'''

CHECKS = r'''
qqtRoomCoinTime=clock
for kind in ['game','room','login','selSect','selRoom']:
    assert getattr(UI.children,kind).__dict__['OnInit'].qqtRoomCoinOriginal is originalLife
assert UI.__dict__['OnInit'].qqtRoomCoinOriginal is UIBase.__dict__['OnInit']
assert UI.children.room.children.leave.__dict__['OnClick'].qqtRoomCoinOriginal is roomNS['leave']
UI.__dict__['OnInit']();assert life[-1]=='main-inherited'
def tick():UI.children.qqtRoomCoinNotice.children.timer.__dict__['OnTimer'](qqtRoomCoinPath+'.timer')
def enter(name):
    global screen
    screen=name
    getattr(UI.children,name).__dict__['OnInit']()
def notice(game=77,rows=None,owner=None,room=41):
    if rows is None:rows=['75:706c61796572']
    if owner is None:owner=account
    return 'QQT_EVENT|%d|ROOM_COINS|%d|%d|'%(owner,room,game)+'|'.join(rows)
def queued(value):
    qqtNativeFeatures.queue.append(value)
    qqtDrainAdventureNotices()
def showing():return shown.get(qqtRoomCoinPath,0)
enter('room')
queued(notice());assert not showing()
enter('game')
assert qqtReceiveEvent('\xcf\xb5\xcd\xb3',0,notice())==0 and not showing()
assert qqtReceiveEvent('player',0,notice())==0 and not showing()
assert qqtReceiveEvent('\xcf\xb5\xcd\xb3',1,notice())==0 and not showing()
queued('QQT_EVENT|1000001|STATUS|0|0|false|false')
assert len(footers)==1
for bad in [notice(rows=[]),notice(rows=['1:61']*9),notice(owner=1000002),notice(room=42),
            notice(game=0),notice(rows=['-1:61']),notice(rows=['4294967296:61']),
            notice(rows=['1:0a']),notice(rows=['1:81']),notice(rows=['1:817f']),
            notice(rows=['1:zz']),notice(rows=['1:'+('61'*21)]),notice(rows=['1:61:61']),
            notice(rows=['1:61'])+'x'*501]:
    queued(bad);assert not showing(),bad
queued(notice());assert showing()
assert texts[qqtRoomCoinPath+'.name0']=='player' and texts[qqtRoomCoinPath+'.amount0']=='+75'
assert rects[(qqtRoomCoinPath,value_channel_winrect)]==(482,449,306,67)
assert timers[qqtRoomCoinPath+'.timer']==125
assert not shown[qqtRoomCoinPath+'.name1']
deadline=qqtRoomCoinState['deadline'];clock.now=1
queued(notice());assert qqtRoomCoinState['deadline']==deadline
queued(notice(game=76));assert qqtRoomCoinState['active'][3]==77
# Native result dialog remains under root overlay; returning to original room
# preserves the receipt, while even same-screen OnInit rebuild revokes it.
resultVisible=1;tick();assert showing()
enter('room');assert showing()
enter('game');assert not showing()
assert timers[qqtRoomCoinPath+'.timer']==0
queued(notice(game=77));assert not showing()
rows=['0:706c6179657230']+['4294967295:'+('cde6bcd2'*5)]*7
queued(notice(game=78,rows=rows));assert showing()
assert texts[qqtRoomCoinPath+'.amount0']=='+0'
for index in range(1,8):
    assert len(texts[qqtRoomCoinPath+'.name%d'%index])==20
    assert texts[qqtRoomCoinPath+'.amount%d'%index]=='+4294967295'
panel=UI.children.qqtRoomCoinNotice
assert not hasattr(panel,'OnDraw') and not hasattr(UI.children,'qqtRoomCoinPump')
assert panel.enable==0 and panel.initlayer>89999
for width,height in [(800,600),(1200,900)]:
    scale=width/800.0
    x,y,w,h=[value*scale for value in rects[(qqtRoomCoinPath,value_channel_winrect)]]
    assert x>=0 and x+w<=width and y+h==516*scale and 538*scale-(y+h)>=22*scale
    for index in range(8):
        for key in ['name','amount']:
            row=getattr(panel.children,key+str(index))
            assert row.enable==0 and row.rect[1]+row.rect[3]<=214-8
clock.now=qqtRoomCoinState['deadline'];tick();assert not showing()
queued(notice(game=78,rows=rows));assert not showing()
reads=len(uinReads)
for unused in range(10):tick()
assert len(uinReads)==reads and not nativeReads
enter('game');queued(notice(game=79,rows=['12:80','0:418042']));assert showing()
assert texts[qqtRoomCoinPath+'.name0']=='\x80' and texts[qqtRoomCoinPath+'.name1']=='A\x80B'
assert rects[(qqtRoomCoinPath,value_channel_winrect)]==(482,428,306,88)
enter('game');assert not showing()
queued(notice(game=80));assert showing()
enter('selRoom');assert not showing()
enter('game');queued(notice(game=81));assert showing()
account=1000002L;tick();assert not showing()
queued(notice(game=81,owner=1000001));assert not showing()
enter('game');queued(notice(game=82));assert showing()
roomNS['roomID']=42;tick();assert not showing()
enter('game');queued(notice(game=83,room=42));assert showing()
UI.children.room.children.leave.__dict__['OnClick']();assert not showing()
enter('login');assert not showing()
exec fragment
qqtRoomCoinTime=clock
assert qqtReceiveEvent is wrappedEvent and qqtDrainAdventureNotices is wrappedDrain
assert not captures and not focuses and not nativeReads and life
print 'PASS actual Python2.3/installed uiMain queue-event route; strict 0/8 rows, lifecycle/duplicates/expiry, adaptive layout/two sizes; no native polling, extra drain, focus or capture'
'''



def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    source = ROOT / 'scripts/feature-ui/room_coin_notice_fragment.py'
    installed = args.client_root / 'res/uiRes/uiMain.pyc'
    before = hashlib.sha256(installed.read_bytes()).hexdigest()
    spec = importlib.util.spec_from_file_location('patch', ROOT / 'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    fragment = patch.ascii_gbk_source(source.read_text(encoding='utf-8'))
    whole_payload = patch.ascii_gbk_source(patch.source_text_for(ROOT / 'scripts/feature-ui/uiMain.py'))
    literal = lambda p: repr(str(p).encode('gbk'))[1:]
    script = FIXTURE + '\nretail=load(%s)\n' % literal(installed)
    script += '\nexec load(%s)\n' % literal(installed.with_name('uiConst.pyc'))
    script += '\nassert drawflag_win_edge==1 and drawflag_win_fill==2\nassert value_channel_winrect==34 and value_channel_clientrect==35\n'
    script += r'''
payloads=[x for x in retail.co_consts if type(x)==str and 'QQT_FEATURE_UI_V1' in x]
assert len(payloads)==1,'installed uiMain payload identity'
payload=compile(payloads[0],'actual-installed-uiMain-payload','exec')
drainCode=find(payload,'qqtDrainAdventureNotices');eventCode=find(payload,'qqtReceiveEvent')
assert drainCode is not None and eventCode is not None,'installed native queue route unavailable'
qqtDrainAdventureNotices=FunctionType(drainCode,globals())
qqtReceiveEvent=FunctionType(eventCode,globals())
'''
    script += '\ncompile(%r,\"candidate-full-uiMain-payload\",\"exec\")\n' % whole_payload
    script += '\nfragment=%r\nexec fragment\nwrappedEvent=qqtReceiveEvent;wrappedDrain=qqtDrainAdventureNotices\n' % fragment
    script += CHECKS
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    runner = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    result = subprocess.run([str(runner), '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
        '-File', str(ROOT / 'scripts/run-python23.ps1'), '-PythonDll', str(args.client_root / 'python23.dll'),
        '-ScriptFile', str(args.output)], text=True, capture_output=True)
    print(result.stdout)
    if result.returncode:
        print(result.stderr)
        raise SystemExit(result.returncode)
    assert hashlib.sha256(installed.read_bytes()).hexdigest() == before, 'installed uiMain changed'
    from xdis.load import load_module
    def code_names(code):
        result = set(code.co_names)
        for value in code.co_consts:
            if hasattr(value, 'co_consts'):
                result.update(code_names(value))
        return result
    artifact_names = {}
    for name in ['uiMain', 'uiGame', 'uiRoom', 'uiConst']:
        artifact_names[name] = code_names(load_module(str(installed.with_name(name+'.pyc')))[3])
    external_names = ['TStatic', 'TLabel', 'Win_SetRect', 'Win_Timer', 'Win_ShowWidget', 'Win_SetText', 'Win_GetCurScreen', 'GetLocalUin', 'textEdgeType', 'bkcolor', 'edgecolor', 'initlayer', 'enable', 'visible', 'textsize', 'textfont', 'textstyle', 'drawcolor', 'drawflag_win_edge', 'drawflag_win_fill', 'dt_left', 'dt_right', 'dt_vcenter', 'value_channel_winrect', 'value_channel_clientrect']
    symbol_evidence = {name: [artifact+'.pyc:co_names' for artifact, names in artifact_names.items() if name in names] for name in external_names}
    assert all(symbol_evidence.values()), symbol_evidence
    report = {'passed': True, 'gbk_single_byte_euro': True, 'inherited_callbacks_preserved': True,
        'installed_uiConst_executed': True, 'installed_symbol_evidence': symbol_evidence,
        'installed_uiConst_sha256': hashlib.sha256(installed.with_name('uiConst.pyc').read_bytes()).hexdigest(), 'installed_uiMain_sha256': before,
        'fragment_sha256': hashlib.sha256(source.read_bytes()).hexdigest(), 'python': 'actual embedded Python 2.3', 'full_candidate_uiMain_payload_compiled': True,
        'sizes': [[800, 600], [1200, 900]], 'rows': [0, 1, 8, 9],
        'real_functions': ['installed qqtDrainAdventureNotices', 'installed qqtReceiveEvent'],
        'limitations': ['Native notice queue, lifecycle and drawing are fixture APIs; real installed drain/event code ran, but no live renderer, game or server was run.',
            'Stable journey game ID is not compared with the native stage ID; unseen delayed old packets need server-side current match/room/connection binding.']}
    args.output.with_suffix('.json').write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')


if __name__ == '__main__':
    main()

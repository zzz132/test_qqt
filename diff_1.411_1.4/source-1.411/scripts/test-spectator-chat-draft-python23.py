"""Exercise retained spectator callbacks and pasted drafts in retail Python 2.3.

Loads existing/candidate PYC as data and executes only reviewed callbacks with
explicit widget/network doubles. No game, native plugin or service is started.
"""
import argparse
import hashlib
import io
import json
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'build-assets/pytools'))
from xdis.load import load_module_from_file_object


def sha(data): return hashlib.sha256(data).hexdigest()


def payload(path):
    raw = path.read_bytes()
    version, _, _, code, *_ = load_module_from_file_object(io.BytesIO(raw))
    assert version == (2, 3)
    values = [v.encode('latin1') if isinstance(v, str) else v for v in code.co_consts
              if isinstance(v, (str, bytes)) and b'QQT_FEATURE_UI_V1' in
              (v.encode('latin1') if isinstance(v, str) else v)]
    assert len(values) == 1
    return values[0]


def function(source, name):
    lines = source.decode('ascii').splitlines(True)
    starts = [i for i, line in enumerate(lines) if line.startswith('def ' + name + '(')]
    assert len(starts) == 1, name
    start = starts[0]; end = start + 1
    while end < len(lines) and (not lines[end].strip() or lines[end][0].isspace()): end += 1
    return ''.join(lines[start:end])


def literal(source): return repr(source if isinstance(source, str) else source.decode('ascii'))


FIXTURE = r'''
import marshal
CodeType=type(compile('pass','fixture','exec'))
FunctionType=type(lambda:None)
def child(code,path):
    for name in path.split('/'):
        choices=[v for v in code.co_consts if type(v)==CodeType and v.co_name==name]
        assert len(choices)==1,(path,name)
        code=choices[0]
    return code
class Object:pass
class TDlg:pass
class TLabel:pass
class TButton:pass
dt_center=1
UI=Object();UI.children=Object()
UI_children_selRoom=Object();UI_children_selRoom.children=Object()
for i in range(1,9):
    card=Object();card.rect=(27+(i-1)*2,101,174,105)
    setattr(UI_children_selRoom.children,'room'+str(i),card)
text={};shown={};focus=[];captures=[];human=[];controls=[];resets=[];filters=[]
selectors=[99,1];account=7;scene='selRoom';clock=0.0;native_state=(2,2,1,0)
def GetLocalUin():return account
def Win_GetCurScreen():return scene
def Win_GetText(path):return text.get(path,'')
def Win_SetText(path,value,*channels):
    if channels:return
    text[path]=value
def Win_ShowWidget(path,value):shown[path]=value
def Win_IsVisible(path):return shown.get(path,0)
def Win_SetFocus(*args):focus.append(args)
def ui_setCapture(path):shown[path]=1;captures.append(path)
def Win_SetImg(*args):pass
def Win_EnableWidget(*args):pass
def Win_SetValue(*args):pass
def GetBugleNumber():return 1
def setFacePage(*args):pass
isMemberFace=0;facePage=0;facePageNum=12
uiPlayerInfoDlg='UI.playerInfoDlg';value_channel_edithistory=901;ChatMode=0
def filterChatMsg(value):return value
def doUI(path,callback):
    assert (path,callback)==('UI.selRoom.chatArea.sendBtn','OnClick')
    return retail_send(path)
def NotifyWisper(*args):pass
chatNameInSec='normal';chatNameSpeaker='bugle'
def SetWisperPlayer(*args):
    resets.append(('whisper',args));selectors[0]=args[0]
def SectionChat(kind,value):
    if value=='/kinchat off':
        resets.append(('kin',value));selectors[1]=0
        retail_change_mode(0)
    else:human.append((kind,value))
def forbidden_chat_ui(*args):raise AssertionError('background control touched human chat UI')
def modern_send(where,value):
    before=selectors[:]
    try:
        selectors[:]=[0,0]
        controls.append((where,value))
        return 1
    finally:selectors[:]=before
class Native:
    starts=[];stops=0;ticks=[]
    def screen_start(self,*args):self.starts.append(args);return 1
    def screen_stop(self):self.stops+=1
    def screen_tick(self,active):self.ticks.append(active)
    def screen_status(self):return native_state
    def practice_status(self):return (0,)
    def screen_roster(self):return (1,'1,1000001,416c696365')
    def friend_track_ready(self):return 1
qqtNativeFeatures=Native()
def qqtDrainAdventureNotices():pass
def qqtBlueColor(*args):return 0
def sc_drawBar(*args):pass
def request_UserSelGameModeList(value):filters.append(value)
def myGetRoomCnt():return int(bool(filters))
GameType=2;gameModeList=[(-1,'none','all rooms')]
class Info:
    iRoomFlag=3;shRoomLogicalID=63
def GetRoomInfo(*args):return Info()
def updateRoom():pass
import sys
feature=type(sys)('qqtfeatures')
feature.feature_command=modern_send
sys.modules['qqtfeatures']=feature
'''

CHECKS = r'''
# Reproduce the old sender's dangerous branch using the actual retail mode
# callback. SectionChat is an explicit native-callback double, not a live DLL.
text['UI.selRoom.chatArea.chatEdit']='pasted before old control'
assert qqtSendFeatureCommand(0,'/qqt screen status')==1
assert text['UI.selRoom.chatArea.chatEdit']==''
assert [r[0] for r in resets]==['whisper','kin']
'''

NEW_CHECKS = r'''
class Clock:
    def time(self):return clock
qqtScreenClock=Clock()
def draw():QQTSpectatorPump.__dict__['OnDraw']()
retail_mode_switch=retail_change_mode
SetWisperPlayer=SectionChat=forbidden_chat_ui
feature.feature_command_preserve_chat=modern_send
def wrong_sender(*args):raise AssertionError('new native alias ignored')
feature.feature_command=wrong_sender
cases=0
for whisper,kin in ((0,0),(99,0),(0,1),(99,1)):
    for permit in (0,1):
        selectors[:]=[whisper,kin];controls[:]=[];filters[:]=[];resets[:]=[]
        qqtScreenAccount=0;qqtScreenLastScene='';qqtScreenAllowed=0
        qqtScreenViewing=qqtScreenPending=0;qqtScreenStatusPending=0
        draft='pasted unsent '+str(whisper)+':'+str(kin)+':'+str(permit)
        text['UI.selRoom.chatArea.chatEdit']=draft
        for moment in (0.0,1.0,4.9,5.0,10.0):
            clock=moment
            for repeat in range(40):draw()
            assert text['UI.selRoom.chatArea.chatEdit']==draft
            assert selectors==[whisper,kin]
        assert controls==[(0,'/qqt screen status')]*3
        for name,source,message in (('player',0,'QQT_SPECTATE|7|CAP|1'),
                                     ('SYSTEM_NAME',99,'QQT_SPECTATE|7|CAP|1'),
                                     ('SYSTEM_NAME',0,'QQT_SPECTATE|8|CAP|1')):
            if name=='SYSTEM_NAME':name=SYSTEM_NAME
            qqtReceiveSpectator(name,source,message)
        assert not qqtScreenCanWatch()
        qqtReceiveSpectator(SYSTEM_NAME,0,'QQT_SPECTATE|7|CAP|'+str(permit))
        clock=100.0
        for repeat in range(40):draw();updateRoom()
        assert len(controls)==3
        assert text['UI.selRoom.chatArea.chatEdit']==draft
        if permit:
            assert shown['UI.selRoom.qqtWatch1'] and not shown['UI.selRoom.qqtWatch2']
            UI_children_selRoom.children.qqtWatch1.__dict__['OnClick']('UI.selRoom.qqtWatch1')
            assert controls[-1]==(0,'/qqt screen watch 63')
            qqtReceiveSpectator(SYSTEM_NAME,0,'QQT_SPECTATE|7|VIEW|'+'a'*64+'|8000|63')
            assert qqtScreenViewing==63 and qqtScreenPending==0
            assert qqtNativeFeatures.starts[-1]==('a'*64,2,8000)
            draw()
            assert text['UI.qqtSpectator.name1']=='Alice'
            assert text['UI.qqtSpectator.id1']=='ID: 1000001'
            qqtReceiveSpectator(SYSTEM_NAME,0,'QQT_SPECTATE|7|CAP|0')
            assert qqtScreenViewing==qqtScreenPending==0
            assert not shown['UI.qqtSpectator'] and not shown['UI.selRoom.qqtWatch1']
            assert controls[-1]==(0,'/qqt screen off')
            before=len(qqtNativeFeatures.starts)
            qqtReceiveSpectator(SYSTEM_NAME,0,'QQT_SPECTATE|7|VIEW|'+'a'*64+'|8000|63')
            assert len(qqtNativeFeatures.starts)==before
        else:
            assert not shown['UI.selRoom.qqtWatch1']
            before=len(controls)
            qqtScreenWatch(63)
            assert len(controls)==before
        assert text['UI.selRoom.chatArea.chatEdit']==draft and selectors==[whisper,kin]
        cases+=1
# An old native API can fail without changing the draft or falling back to chat.
del feature.feature_command_preserve_chat
def old_rejected(where,value):controls.append((where,value));return 0
feature.feature_command=old_rejected
qqtScreenLastScene='';qqtScreenAllowed=0;controls[:]=[]
text['UI.selRoom.chatArea.chatEdit']='old module rejected draft'
for clock in (0.0,5.0,10.0):draw()
assert controls==[(0,'/qqt screen status')]*3 and qqtScreenStatusPending
assert text['UI.selRoom.chatArea.chatEdit']=='old module rejected draft'
# A failed direct watch clears pending and cannot accept a late VIEW ticket.
feature.feature_command_preserve_chat=modern_send
qqtReceiveSpectator(SYSTEM_NAME,0,'QQT_SPECTATE|7|CAP|1')
feature.feature_command_preserve_chat=old_rejected
qqtScreenWatch(63);assert qqtScreenPending==0
before=len(qqtNativeFeatures.starts)
qqtReceiveSpectator(SYSTEM_NAME,0,'QQT_SPECTATE|7|VIEW|'+'b'*64+'|8000|63')
assert len(qqtNativeFeatures.starts)==before
# The same production sender supports friend reads without invoking selector UI.
feature.feature_command_preserve_chat=modern_send
qqtTrackState={'serial':0,'pending':{'target':9}}
track_stops=[]
def qqtTrackStage(stage):qqtTrackState['pending']['stage']=stage
def qqtTrackStop(message):qqtTrackState['pending']=None;track_stops.append(message)
qqtTrackQuery();assert qqtTrackState['pending']['stage']=='query'
assert controls[-1]==(0,'/qqt friend-track 1 9')
feature.feature_command_preserve_chat=old_rejected
qqtTrackQuery();assert qqtTrackState['pending'] is None and len(track_stops)==1
assert text['UI.selRoom.chatArea.chatEdit']=='old module rejected draft'
# Only the actual user's native Return callback is allowed to submit/clear.
SetWisperPlayer=lambda *args:None
def SectionChat(kind,value):human.append((kind,value))
text['UI.selRoom.chatArea.chatEdit']='explicit human send'
retail_return()
assert human[-1]==(0,'explicit human send')
assert text['UI.selRoom.chatArea.chatEdit']==''
print 'SPECTATOR_CHAT_DRAFT_PY23_PASS cases=',cases,'background_draws=',8*240+3,'retail_return=1'
'''


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client-root', type=Path, required=True)
    p.add_argument('--candidate-root', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    a = p.parse_args(); a.output.mkdir(parents=True, exist_ok=True)
    original = a.client_root / 'res/uiRes/uiSelRoom.pyc'
    before = {str(original): sha(original.read_bytes()), str(a.client_root/'python23.dll'): sha((a.client_root/'python23.dll').read_bytes())}
    main_payload = payload(a.candidate_root/'res/uiRes/uiMain.pyc')
    lobby_payload = payload(a.candidate_root/'res/uiRes/uiSelRoom.pyc')
    old_sender = function(payload(a.client_root/'res/uiRes/uiMain.pyc'), 'qqtSendFeatureCommand')
    sender = function(main_payload, 'qqtSendFeatureCommand')
    start = main_payload.index(b'# Native 800x600 coordinates')
    end_marker = b'UI.children.qqtSpectator = QQTSpectator\n'
    end = main_payload.index(end_marker, start) + len(end_marker)
    spectator = main_payload[start:end]
    lobby_start = lobby_payload.index(b'# Sibling controls')
    lobby_end = lobby_payload.index(b'# The original profile formatter', lobby_start)
    lobby = lobby_payload[lobby_start:lobby_end]
    query = function(main_payload, 'qqtTrackQuery')
    script = FIXTURE + '\nretail=marshal.loads(open(u%s,"rb").read()[8:])\n' % ascii(str(original))
    script += "retail_change_mode=FunctionType(child(retail,'ChangeChatMode'),globals())\nretail_send=FunctionType(child(retail,'UI_children_selRoom/children/chatArea/children/sendBtn/OnClick'),globals())\nretail_return=FunctionType(child(retail,'UI_children_selRoom/OnEnter'),globals())\n"
    script += 'exec %s\n' % literal(old_sender) + CHECKS
    script += 'exec %s\nexec %s\nexec %s\nexec %s\n' % tuple(literal(v) for v in (sender, spectator, lobby, query))
    script += "SYSTEM_NAME='\\xcf\\xb5\\xcd\\xb3'\n" + NEW_CHECKS
    for path in sorted((a.candidate_root/'res/uiRes').glob('*.pyc')):
        before[str(path)] = sha(path.read_bytes())
        script += "c=marshal.loads(open(u%s,'rb').read()[8:])\n" % ascii(str(path))
        script += "p=[v for v in c.co_consts if isinstance(v,str) and 'QQT_FEATURE_UI_V1' in v]\nassert len(p)==1\ncompile(p[0],%r,'exec')\n" % path.name
    script += "print 'EIGHT_FULL_CANDIDATE_PAYLOADS_COMPILED'\n"
    harness = a.output/'spectator-chat-draft-python23.py';harness.write_bytes(script.encode('ascii'))
    command = [r'C:\Windows\SysWOW64\WindowsPowerShell\v1.0\powershell.exe','-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(a.client_root/'python23.dll'),'-ScriptFile',str(harness)]
    run = subprocess.run(command, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, timeout=60)
    (a.output/'python23.log').write_bytes(run.stdout)
    success = run.returncode == 0 and b'SPECTATOR_CHAT_DRAFT_PY23_PASS' in run.stdout and b'EIGHT_FULL_CANDIDATE_PAYLOADS_COMPILED' in run.stdout
    after = {name:sha(Path(name).read_bytes()) for name in before}
    report = {'passed':success,'exit_code':run.returncode,'argv':command,'input_sha256':before,'inputs_unchanged':before==after,'candidate_callback_sources_from_existing_pyc':True,'retail_mode_and_send_and_return_callbacks_loaded':True,'role_route_cases':8,'old_sender_draft_loss_with_explicit_native_callback_double':True,'native_and_widget_and_network_are_test_doubles':True,'full_game_launched':False,'native_plugin_loaded':False,'server_started':False,'real_player_data_used':False,'log_sha256':sha(run.stdout)}
    (a.output/'result.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),encoding='utf-8')
    if not success or before!=after:raise RuntimeError('Retail Python 2.3 regression failed: '+str(a.output/'python23.log'))
    print('PASS retail Py2.3: pasted drafts, real draw/cards/receipts, native Return, eight full candidate payloads')


if __name__ == '__main__':main()

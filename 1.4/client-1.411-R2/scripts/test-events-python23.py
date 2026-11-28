"""Compile all UI payloads and execute event UI flows in real Python 2.3.

Only reads the supplied client; helper files stay under the worktree build.
The optional native module is imported in a separate, unsupported host so
no game process, client file, or real account is modified.
Widget/input/image APIs are explicit doubles. This is not a game screenshot,
real mouse/DPI acceptance, or proof that the running client loaded its art.
"""
import argparse
import ast
import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]
FIXTURE = r'''
class Widget(object):
    rect=(0,0,84,31)
class Static(object): pass
class Object: pass
class Native:
    configured=[]
    screen_starts=[]
    replay_state=(-1,-1,0,0,0)
    def screen_replay_status(self): return self.replay_state
    def contest_configure(self,*args): self.configured.append(args);return 1
    def contest_status(self): return (2,4,35500,0,0,0)
    def screen_status(self): return (1,2,50,0)
    def screen_start(self,*args): self.screen_starts.append(args);return 1
    def screen_stop(self): pass
TButton=TDlg=TLabel=Widget
dt_center=1;dt_vcenter=2;dt_singleline=4
UI=Object();UI.children=Object();UI.children.guideBar=Object();UI.children.guideBar.children=Object()
for name in ('tradeBtn','socialityBtn','taskBtn','memberBtn','infoBtn','PetBtn','menuBtn'):
    button=type(name,(Widget,),{})
    setattr(UI.children.guideBar.children,name,button)
UI.children.guideBar.children.tradeBtn.rect=(5,1,102,31)
UI.children.guideBar.children.menuBtn.rect=(691,1,90,31)
qqtRetailGuideRects=dict(tradeBtn=(5,1,102,31),socialityBtn=(142,-2,84,39),taskBtn=(252,-2,84,39),memberBtn=(362,-2,84,39),infoBtn=(472,-2,84,39),PetBtn=(582,-2,84,39),menuBtn=(691,1,90,31))
for name,rect in qqtRetailGuideRects.items():getattr(UI.children.guideBar.children,name).rect=rect
UI.children.guideBar.children.memberBtn.visible=0
qqtNativeFeatures=Native()
scene='selRoom';account=1000001;sent=[];shown={};texts={};created=[];started=[];captures=[];focuses=[];images={};enabled={}
room_chat_calls=[];feature_calls=[]
qqtScreenViewing=qqtScreenPending=0
def qqtScreenSupported(): return 1
def qqtAdventureNoticeReady(): return 1
def qqtScreenCommand(value): sent.append(value)
def RoomChat(kind,value): room_chat_calls.append((kind,value))
def SectionChat(*args): pass
def feature_command(kind,value):
    feature_calls.append((kind,value));sent.append(value);return 1
import sys
feature_module=type(sys)('qqtfeatures')
feature_module.feature_command=feature_command
sys.modules['qqtfeatures']=feature_module
def SetWisperPlayer(*args): pass
def GetLocalUin(): return account
def Win_GetCurScreen(): return scene
def Win_SetDrawColor(*args):pass
def Win_SetText(path,value): texts[path]=value
def Win_ShowWidget(path,value): shown[path]=value
def Win_SetFocus(*args): focuses.append(args)
def Win_SetCapture(path): captures.append(path)
def ui_setCapture(path): Win_SetCapture(path)
def Win_SetImg(path,value): images[path]=value
def Win_EnableWidget(path,value): enabled[path]=value
def Win_IsEnabled(path): return enabled.get(path,1)
def CreateRoom(*args): created.append(args)
def UserReady(*args): started.append(args)
def qqtScreenClearRoster(): pass
def qqtScreenClose():
    global qqtScreenViewing
    qqtScreenViewing=0
def qqtBlueColor(*args): return 0
def sc_drawBar(*args): pass
'''
CHECKS = r'''
# Art files are exercised by the install/resource validator. This host has
# API doubles and intentionally never loads or writes the supplied client.
qqtEventCheckAssets=lambda:''
def receipt(body,uin=None,source=0):
    if uin is None: uin=GetLocalUin()
    return qqtReceiveEvent('\xcf\xb5\xcd\xb3',source,'QQT_EVENT|%d|%s'%(uin,body))
def latest_query():
    for command in sent[::-1]:
        words=command.split()
        if len(words)>=8 and words[:3]==['/qqt','events','list2']:
            return (words[7],words[3],words[4],words[5],words[6])
    assert 0,'no version-two list request'
def frame(kind,query,payload=()):
    return receipt('|'.join((kind,)+query+tuple([str(value) for value in payload])))
def row(rank,run,mapID='1649',elapsed='65000',damage='0',hp='0',tier='-1',owner='1000001',
        status='cleared',info='true',video='true',pending='0',replay='verified',role='1'):
    return (str(rank),run,str(owner),'706c61796572',str(mapID),str(elapsed),'2',str(damage),status,
        info,video,str(pending),'2026-10-10 12:00',str(hp),str(tier),str(role),replay,
        '756e6b6e6f776e','2026-10-10 11:58')
def page(query,rows,mine=None,state='ranked',pending=None,mine_pending=None,more='false',total=None):
    if total is None: total=len(rows)
    if mine is None:
        mine=row(0,'',query[3],elapsed='0',status='',info='false',video='false',replay='missing')
        if state=='ranked': state='no_result'
    pending_count=0
    if pending is not None: pending_count=1
    frame('LIST2',query,(total,more,len(rows),10,pending_count))
    for value in rows: frame('ROW2',query,value)
    if pending is not None: frame('PENDING2',query,pending[0]+(pending[1],))
    frame('MYBEST2',query,(state,)+mine)
    if mine_pending is not None: frame('MYPENDING2',query,(mine_pending[1],)+mine_pending[0])
    frame('ENDLIST2',query,(len(rows),pending_count))
def run_ids(): return [value[1] for value in qqtEventRows]
def latest_replay():
    for command in sent[::-1]:
        words=command.split()
        if len(words)==5 and words[:3]==['/qqt','events','replay2']:
            return (words[4],words[3])
    assert 0,'no version-two replay request'

# Real callbacks execute inside the retail interpreter; protocol identity is
# checked before any state is accepted, including a source-spoofed message.
for name,rect in qqtRetailGuideRects.items():assert getattr(UI.children.guideBar.children,name).rect==rect
assert UI.children.guideBar.children.eventsBtn.rect==(362,-2,84,39)
assert UI.children.guideBar.children.memberBtn.visible==0
print 'PASS: center-slot event entry preserves all retail navigation rectangles'
UI.children.guideBar.children.eventsBtn().OnClick()
assert shown['UI.qqtEvents'] and '/qqt events sync' in sent
assert receipt('STATUS|2|30|old|old',source=7)==0
receipt('STATUS|2|30|old|old',uin=9);assert qqtEventUsed==0
receipt('STATUS|2|30|old|old');assert (qqtEventUsed,qqtEventBonus)==(2,30)
receipt('MAPS');receipt('MAP|1649|6d6170');receipt('MAP|1700|6d617032');receipt('MAPEND')
assert qqtEventMap==1649
runA,runB,runC='a'*32,'b'*32,'c'*32
queryA=latest_query();page(queryA,[row(1,runA)],row(1,runA))
assert run_ids()==[runA] and not qqtEventLoading
assert '%d%%'%qqtEventBonus not in ''.join(texts.values())
print 'PASS: private source/account checks and first committed V2 page'

# A partial response is staged, and even its later END cannot commit after a
# different map/filter has become current. Legacy uncorrelated rows are ignored.
qqtEventRefresh(0);queryB=latest_query()
frame('LIST2',queryB,(1,'false',1,10,0));frame('ROW2',queryB,row(1,runB))
frame('MYBEST2',queryB,('ranked',)+row(1,runB))
assert runB not in run_ids()
qqtEventChooseMap(1);queryC=latest_query()
assert queryC!=queryB and queryC[3]=='1700'
frame('ENDLIST2',queryB,(1,0));assert runB not in run_ids()
old_hint=texts.get('UI.qqtEvents.status','')
frame('ERR2',queryB,('unavailable','7374616c65206572726f72'))
assert texts.get('UI.qqtEvents.status','')==old_hint
page(queryC,[row(1,runC,'1700',owner='1000002')],row(2,runA,'1700'))
assert run_ids()==[runC]
receipt('ROW|0|%s|1000001|706c61796572|1649|65000|2|0|cleared|true|true|0'%runB)
assert run_ids()==[runC]
qqtEventSelectRow(0);qqtEventHistory();history_query=latest_query()
assert history_query[1]=='history'
assert '1000002' not in ''.join(texts.values()) and '1000001' not in ''.join(texts.values())
page(history_query,[row(0,runC,'1700',owner='1000002')],state='no_result',more='true',total=11)
qqtEventPageRows(1);second_page=latest_query()
assert second_page[4]=='1'
page(second_page,[row(0,runC,'1700',owner='1000002')],state='no_result',total=11)
assert len(qqtEventRows)==1 and qqtEventPage==1
print 'PASS: atomic V2 commit, interleaved maps/pages, stale error and hidden account numbers'

# The permanent personal performance is independent of the certified board.
# These additive frames must also survive the real 2.3 byte-string decoder.
qqtEventRefresh(0);record_query=latest_query()
frame('MYRECORD2',record_query,('saved',)+row(0,runB,'1700',elapsed='30000',video='false',replay='missing'))
frame('ERR2',record_query,('verifying','626f6172642062757379'))
assert qqtEventRecord[1]==runB and '00:30.000' in texts['UI.qqtEvents.recordValue']
assert not enabled['UI.qqtEvents.myBestReplay']
qqtEventRefresh(0);record_query=latest_query()
page(record_query,[row(1,runC,'1700',owner='1000002')],row(2,runA,'1700'))
assert qqtEventRecord[1]==runB
qqtEventSelectRow(0);qqtEventHistory();peer_query=latest_query()
frame('TARGETRECORD2',peer_query,('1000002','saved')+row(0,runC,'1700',owner='1000002',elapsed='25000'))
assert qqtEventViewedRecord[1]==runC and qqtEventRecord[1]==runB
assert '00:25.000' in texts['UI.qqtEventRecordDetail.score']
assert captures[-1]=='UI.qqtEventRecordDetail'
UI.children.qqtEventRecordDetail.__dict__['OnEscape']()
assert captures[-1]=='UI.qqtEvents' and not shown['UI.qqtEventRecordDetail']
print 'PASS: independent permanent/peer personal records, busy board and detail Escape capture'

# Python 2.3 uses long throughout; no float or signed-32-bit score conversion.
qqtEventTabSelect('damage');qqtEventListSelect('best');damage_query=latest_query()
maximum='18446744073709551615'
damage_row=row(1,runA,'1650','300000',maximum,status='timeout')
page(damage_query,[damage_row],damage_row)
assert qqtEventRows[0][7]==long(maximum) and maximum in ''.join(texts.values())
qqtEventTabSelect('lowtier');qqtEventListSelect('best');low_query=latest_query()
official=row(1,runA,hp='1400',tier='9')
candidate=row(0,runB,elapsed='30000',hp='1000',tier='5',video='false',pending='1',replay='missing')
page(low_query,[official],official,pending=(candidate,'missing_recording'),mine_pending=(candidate,'missing_recording'))
assert run_ids()==[runA] and qqtEventRows[0][13]==1400 and qqtEventRows[0][14]==9
assert '1400' in ''.join(texts.values()) and '1000' in ''.join(texts.values())
qqtEventRefresh(0);unknown_query=latest_query()
page(unknown_query,[],row(0,runB,hp='1400',tier='-1'),state='unknown_combat')
assert qqtEventBest[0]=='unknown_combat' and '1400' not in texts['UI.qqtEvents.personal']
qqtEventRefresh(0);failed_query=latest_query()
page(failed_query,[],row(0,runB,hp='1000',tier='5',status='failed'),state='not_cleared')
assert not qqtEventRows and qqtEventBest[0]=='not_cleared' and qqtEventBest[1][0]==0
print 'PASS: exact uint64 damage and independent official/pending locked-HP bests'

# Current errors and ten-second timeouts unlock retry. Escape invalidates the
# token, releases native capture, and a reopened window gets a fresh identity.
qqtEventPump(1);qqtEventRefresh(0);error_query=latest_query()
frame('ERR2',error_query,('unavailable','7265747279207265616479'))
assert not qqtEventLoading and 'retry ready' in texts['UI.qqtEvents.status']
qqtEventRefresh(0);partial_query=latest_query()
frame('LIST2',partial_query,(2,'false',2,10,0));frame('ROW2',partial_query,row(1,runA,hp='1400',tier='9'))
frame('MYBEST2',partial_query,('ranked',)+row(1,runA,hp='1400',tier='9'))
frame('ENDLIST2',partial_query,(2,0))
assert not qqtEventLoading and not qqtEventRows and qqtEventLoadError
qqtEventRefresh(0);timeout_query=latest_query();assert qqtEventLoading
qqtEventPump(10001);assert not qqtEventLoading
page(timeout_query,[row(1,runC)],row(1,runC));assert runC not in run_ids()
qqtEventRefresh(0);closed_query=latest_query()
QQTEventPanel.__dict__['OnEscape']()
assert not shown['UI.qqtEvents'] and not qqtEventVisible and captures[-1]=='UI'
page(closed_query,[row(1,runC)],row(1,runC));assert not shown['UI.qqtEvents']
UI.children.guideBar.children.eventsBtn().OnClick()
reopen_query=latest_query();assert reopen_query!=closed_query and qqtEventVisible
page(reopen_query,[],state='no_result');assert not qqtEventLoading
for name in ('tradeBtn','socialityBtn','taskBtn','memberBtn','infoBtn','PetBtn','menuBtn'):
    assert hasattr(UI.children.guideBar.children,name)
print 'PASS: recoverable error/timeout, Escape capture release, close/reopen and empty state'

# Keep the original formal-start, telemetry flush and daily-publication flows.
qqtEventTabSelect('speedrun');receipt('STATUS|2|30|old|old')
qqtEventStart();assert sent[-1]=='/qqt events prepare speedrun 1649'
receipt('ARMED|speedrun|1649');assert created==[('',2,2,'')]
scene='room';qqtEventPump(300);assert started==[(0,)]
run='a'*32
receipt('BEGIN|%s|damage|1650'%run);assert qqtNativeFeatures.configured[-1]==(run,2)
scene='game';qqtEventPump(250)
assert shown['UI.qqtEventLive'] and '35500' in texts['UI.qqtEventLive.value']
receipt('FLUSH|'+run);qqtEventPump(50)
assert qqtEventFinalSent and qqtEventFlush
receipt('BEGIN|%s|damage|1650'%run);assert qqtEventFinalSent and qqtEventFlush
scene='room';qqtEventPump(50)
assert not shown['UI.qqtEventLive']
assert sent[-1]=='/qqt events attest %s 4 35500 0'%run
receipt('END|%s|timeout|300000|0|35500|true|true'%run)
assert qqtEventRun=='' and shown['UI.qqtEventFinish']
qqtEventFinishChoice(0);assert '/qqt events select '+run not in sent
scene='selRoom';qqtEventOpen();query=latest_query()
page(query,[row(0,run,'1650','300000','35500',status='timeout')],row(1,run,'1650','300000','35500',status='timeout'))
qqtEventSelectRow(0);qqtEventPublishSelected();qqtEventFinishChoice(1)
assert '/qqt events select '+run in sent
receipt('SELECTED|'+run)
assert latest_query()[1:4]==('board','damage','1650')
receipt('MYRANK|damage|%s|1650|12|ranked|300000|35500|0|timeout'%run)
receipt('LATEST|damage|%s|1650|timeout|300000|35500|0'%run)
assert '12' in texts['UI.qqtEvents.today'] and '35500' in texts['UI.qqtEvents.today']
run='e'*32
scene='game';receipt('BEGIN|%s|speedrun|1649'%run)
receipt('END|%s|cleared|65000|2|0|true|true'%run)
assert qqtEventPendingEnd is not None
scene='selRoom';qqtEventPump(50)
assert qqtEventPendingEnd is None
qqtEventFinishChoice(0);qqtEventOpen();query=latest_query()
assert query[1:4]==('history','speedrun','1649')
receipt('LATEST|speedrun|%s|1649|cleared|65000|0|2'%run)
assert '01:05.000' in texts['UI.qqtEvents.today']
page(query,[row(0,run)],row(1,run))
qqtEventSelectRow(0)
qqtEventReplaySelected();expired_token,expired_run=latest_replay()
count=len(qqtNativeFeatures.screen_starts)
qqtEventPump(35000)
assert qqtEventReplayToken and qqtEventReplay
qqtEventPump(5001)
assert not qqtEventReplayToken and not qqtEventReplay
receipt('VIEW2|%s|%s|%s|8000|65000|706c61796572'%(expired_token,expired_run,'f'*64))
assert len(qqtNativeFeatures.screen_starts)==count
qqtEventReplaySelected();cancelled_token,cancelled_run=latest_replay()
qqtEventChooseMap(1)
receipt('VIEW2|%s|%s|%s|8000|65000|706c61796572'%(cancelled_token,cancelled_run,'f'*64))
assert len(qqtNativeFeatures.screen_starts)==count and not qqtEventReplayToken
page(latest_query(),[row(0,runB,'1700')],row(1,runB,'1700'))
qqtEventChooseMap(0);page(latest_query(),[row(0,run)],row(1,run));qqtEventSelectRow(0)
qqtEventReplaySelected();failed_token,failed_run=latest_replay()
receipt('REPLAYERR2|%s|%s|7265747279207265616479'%(failed_token,failed_run))
assert not qqtEventReplayToken and 'retry ready' in texts['UI.qqtEvents.status']
qqtEventReplaySelected();replay_token,replay_run=latest_replay()
assert replay_run==run
qqtEventPump(35000)
assert qqtEventReplayToken and qqtEventReplay
count=len(qqtNativeFeatures.screen_starts)
receipt('VIEW2|obsolete|%s|%s|8000|65000|706c61796572'%(run,'f'*64))
receipt('VIEW2|%s|%s|%s|8000|65000|706c61796572'%(replay_token,runB,'f'*64))
assert len(qqtNativeFeatures.screen_starts)==count
receipt('VIEW2|%s|%s|%s|8000|65000|706c61796572'%(replay_token,run,'f'*64))
assert qqtScreenViewing==-1
assert len(qqtNativeFeatures.screen_starts)==count+1
qqtScreenClose();assert qqtEventVisible
print 'PASS: solo start, native damage attestation, keep/publish daily choice and exact-run replay/return'

# Separate low-tier allowance and whole-run item lock survive the UI change.
receipt('STATUS|3|30|speed|damage');receipt('ALLOWANCE|lowtier|0|')
scene='selRoom';qqtEventTabSelect('lowtier');qqtEventStart()
assert sent[-1]=='/qqt events prepare lowtier 1649'
receipt('MYRANK|lowtier|%s|1649|1|ranked|90000|0|2|cleared|1400'%run)
receipt('LATEST|lowtier|%s|1649|cleared|90000|0|2|1400'%run)
assert qqtEventHP['lowtier']==1400 and qqtEventLatestHP['lowtier']==1400
assert '01:30.000' in texts['UI.qqtEvents.today']
run='d'*32
scene='game';receipt('BEGIN|%s|lowtier|1649'%run)
assert qqtNativeFeatures.configured[-1]==(run,1) and qqtEventItemsLocked
assert shown['UI.qqtEventItemNotice']
receipt('END|%s|cleared|90000|2|0|true|true'%run)
assert not qqtEventItemsLocked and not shown['UI.qqtEventItemNotice']
print 'PASS: separate low-tier allowance, locked HP display and full-run item-lock transitions'

# An account change must hide old rows and release both panel and settlement
# capture before a new account starts its own private request sequence.
scene='selRoom';qqtEventOpen();old_account_query=latest_query()
page(old_account_query,[row(1,run,hp='1400',tier='9')],row(1,run,hp='1400',tier='9'))
qqtEventAskPublish(run,'old account settlement')
assert shown['UI.qqtEventFinish']
account=1000002;qqtEventPump(0)
assert not qqtEventVisible and not shown['UI.qqtEvents'] and not shown['UI.qqtEventFinish']
assert captures[-1]=='UI' and not qqtEventRows and qqtEventBest is None
receipt('BEGIN|%s|lowtier|1649'%run,uin=1000001)
assert not qqtEventRun and not qqtEventItemsLocked
qqtEventOpen();new_account_query=latest_query()
assert new_account_query!=old_account_query
page(old_account_query,[row(1,runC,hp='1400',tier='9')],row(1,runC,hp='1400',tier='9'))
assert not qqtEventRows
new_owner=row(1,runB,hp='1000',tier='5',owner='1000002')
page(new_account_query,[new_owner],new_owner)
assert run_ids()==[runB] and qqtEventRows[0][2]==1000002 and not qqtEventLoading
print 'PASS: account switch clears old rows/settlement capture and rejects prior account receipts'

# After a challenge the panel may already be closed while only the settlement
# dialog owns capture. Account reset must release that hidden-dialog case too.
qqtEventClose();qqtEventAskPublish(runB,'settlement without events panel')
assert not qqtEventVisible and shown['UI.qqtEventFinish'] and captures[-1]=='UI.qqtEventFinish'
account=1000003;qqtEventPump(0)
assert not qqtEventVisible and not shown['UI.qqtEventFinish'] and captures[-1]=='UI'
assert qqtEventFinish is None and qqtEventPendingEnd is None and not qqtEventRows and qqtEventBest is None
print 'PASS: account switch releases capture when only the settlement dialog was visible'

# Data reconstruction uses the server's verified timeline and terminal ACK,
# never the elapsed argument passed by the local UI drawing loop.
scene='selRoom';qqtEventOpen();data_query=latest_query()
data_row=row(1,runB,owner=str(account))
page(data_query,[data_row],data_row)
qqtEventSelected=0;qqtEventReplaySelected();data_token,data_run=latest_replay()
receipt('VIEW2|%s|%s|%s|8000|65000|706c61796572|server-data-v1'%(data_token,data_run,'f'*64))
assert shown['UI.qqtSpectator'] and qqtScreenViewing==-1
assert qqtEventReplayFormat=='server-data-v1'
assert '\xca\xfd\xbe\xdd\xd6\xd8\xbd\xa8' in texts['UI.qqtSpectator.title']
qqtEventPump(999999)
assert qqtEventReplayTick==0 and '\xbb\xd8\xb7\xc5\xbd\xe1\xca\xf8' not in texts['UI.qqtSpectator.status']
qqtNativeFeatures.replay_state=(1,2,15000,65000,3)
qqtEventPump(999999)
assert qqtEventReplayTick==15000 and '\xb2\xa5\xb7\xc5\xd6\xd0' in texts['UI.qqtSpectator.status']
qqtNativeFeatures.replay_state=(3,2,15000,65000,3)
qqtEventPump(1)
assert '\xb2\xbb\xcd\xea\xd5\xfb' in texts['UI.qqtSpectator.status']
qqtNativeFeatures.replay_state=(2,2,65000,65000,8)
qqtEventPump(0)
assert '\xb7\xfe\xce\xf1\xb6\xcb\xd2\xd1\xc8\xb7\xc8\xcf' in texts['UI.qqtSpectator.status']
qqtScreenClose();assert shown['UI.qqtEvents'] and not qqtEventReplay
receipt('END|%s|cleared|65000|2|0|false|true|1|complete'%runC)
assert '\xca\xfd\xbe\xdd\xbc\xc7\xc2\xbc\xcd\xea\xd5\xfb' in qqtEventFinishLabel
assert '\xba\xf2\xd1\xa1\xd0\xeb\xb5\xc8\xb4\xfd\xba\xcb\xd1\xe9' not in qqtEventFinishLabel
print 'PASS: data reconstruction opens real panel callback, server progress, incomplete state, confirmed finish and image-independent terminal message'
scene='room';feature_calls[:]=[]
qqtEventSend('status')
assert feature_calls==[(1,'/qqt events status')] and not room_chat_calls
del feature_module.feature_command
count=len(sent);assert qqtEventSend('status')==0
qqtEventRefresh()
assert len(sent)==count and not room_chat_calls and not qqtEventLoading and not qqtEventRequestToken
print 'PASS: shared room event command uses native API and old native modules fail closed without human chat'
print 'PASS: real Python 2.3 event callbacks with explicit API doubles; actual client art/mouse/DPI acceptance remains separate'
'''


def byte_literal(value):
    return repr(value.encode('gbk'))[1:]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client',type=Path,required=True)
    parser.add_argument('--native',type=Path)
    parser.add_argument('--candidate-root',type=Path)
    parser.add_argument('--server-vectors',type=Path)
    parser.add_argument('--output-root',type=Path,
        help='Isolated helper output directory beneath E:\\QQ堂')
    args = parser.parse_args()
    spec=importlib.util.spec_from_file_location('ui_patch',ROOT/'scripts/patch-python23-feature-ui.py')
    patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    script=''
    payloads={}
    for name in ('uiRoom','uiMain','uiShop','uiGame','uiSelRoom','uiLogin','uiLogo','uiSelSect'):
        if args.candidate_root:
            import sys
            sys.path.insert(0,str(ROOT/'build-assets/pytools'))
            from xdis.load import load_module
            code=load_module(str(args.candidate_root/'res/uiRes'/(name+'.pyc')))[3]
            found=[v.encode('latin1') if isinstance(v,str) else v for v in code.co_consts
                   if isinstance(v,(str,bytes)) and b'QQT_FEATURE_UI_V1' in (v.encode('latin1') if isinstance(v,str) else v)]
            assert len(found)==1,(name,'actual feature marshal source')
            payload=found[0].decode('ascii')
        else:
            payload=patch.payload_for(ROOT/'scripts/feature-ui'/(name+'.py')).decode('ascii')
        payloads[name]=payload
        script+='compile(%r,%r,"exec")\nprint "PASS: compiled %s in Python 2.3"\n'%(payload,name,name)
    if args.native:
        script+='import sys\nsys.path.insert(0,%s)\nimport qqtfeatures\n'%byte_literal(str(args.native.resolve().parent))
        script+='assert qqtfeatures.contest_configure("../bad",2)==0\n'
        script+='assert qqtfeatures.contest_configure("a"*32,2)==1\n'
        script+='assert qqtfeatures.contest_status()==(2,0,0,0,0,0)\n'
        script+='assert qqtfeatures.contest_configure("",0)==1\n'
        script+='print "PASS: real native event API import and configuration"\n'
    script+=FIXTURE
    spectator=ROOT/'scripts/feature-ui/spectator_fragment.py'
    spectator_text=spectator.read_text(encoding='utf-8')
    command=next(node for node in ast.parse(spectator_text).body
        if isinstance(node,ast.FunctionDef) and node.name=='qqtScreenCommand')
    actual_command='\n'.join(spectator_text.splitlines()[command.lineno-1:command.end_lineno])
    actual_command=patch.ascii_gbk_source(actual_command)
    script+='\nexec '+repr(actual_command)+'\n'
    for name in ('feature_commands_fragment.py','events_fragment.py'):
        source=(ROOT/'scripts/feature-ui'/name).read_text(encoding='utf-8').replace('coding: utf-8','coding: ascii')
        escaped=''.join(chr(b) if b<128 else '\\x%02x'%b for b in source.encode('gbk'))
        if args.candidate_root: assert payloads['uiMain'].count(escaped)==1,(name,'candidate exact source')
        script+='\nexec '+repr(escaped)+'\n'
    script+=CHECKS
    if args.server_vectors:
        # These records come from the production finalize formatter used by
        # the real temporary-SQLite handler integration, not a UI-built string.
        records=[(name,(args.server_vectors/name).read_text('utf-8').strip())
                 for name in ('end-complete.txt','end-incomplete.txt')]
        script+='\nserver_records='+repr(records)+'\n'
        script+='''
for vector_name,record in server_records:
    fields=record.split('|')
    assert len(fields)==12 and fields[0]=='QQT_EVENT' and fields[2]=='END'
    account=long(fields[1]);scene='selRoom';qqtEventResetAccount(account)
    qqtEventRun=fields[3];qqtEventRunKind='damage';qqtEventRunMap=1650
    qqtEventLastEnd=''
    assert qqtReceiveEvent('system-spoof',7,record)==0
    assert qqtReceiveEvent('\\xcf\\xb5\\xcd\\xb3',0,record)==1
    assert not qqtEventRun and qqtEventLastEnd==fields[3]
    if vector_name=='end-complete.txt':
        assert fields[8:12]==['false','true','1','complete']
        assert '\\xca\\xfd\\xbe\\xdd\\xbc\\xc7\\xc2\\xbc\\xcd\\xea\\xd5\\xfb' in qqtEventFinishLabel
        assert '\\xba\\xf2\\xd1\\xa1\\xd0\\xeb\\xb5\\xc8\\xb4\\xfd\\xba\\xcb\\xd1\\xe9' not in qqtEventFinishLabel
    else:
        assert fields[10]=='0' and fields[11] in ('failed','incomplete')
        assert '\\xb2\\xbb\\xcd\\xea\\xd5\\xfb' in qqtEventFinishLabel
print 'PASS: exact production server complete/incomplete END records decoded with preserved image/info flags and integer data flag'
'''
    temporary=(args.output_root or ROOT/'build/events-history/python23').resolve()
    try:
        temporary.relative_to(Path(r'E:\QQ堂').resolve())
    except ValueError:
        parser.error('--output-root must remain beneath E:\\QQ堂')
    temporary.mkdir(parents=True,exist_ok=True)
    powershell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    with tempfile.TemporaryDirectory(prefix='events-',dir=temporary) as directory:
        path=Path(directory)/'events.py';path.write_bytes(script.encode('ascii'))
        subprocess.run([str(powershell),'-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',
            str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(args.client.resolve()/'python23.dll'),'-ScriptFile',str(path)],check=True)


if __name__=='__main__':main()

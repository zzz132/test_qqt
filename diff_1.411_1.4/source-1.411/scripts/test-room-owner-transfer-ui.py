#!/usr/bin/env python3
"""Run room-owner callbacks in retail Python 2.3; native UI/network are doubles."""
import argparse
import importlib.util
import json
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('difficulty_test', ROOT / 'scripts/test-adventure-difficulty-ui.py')
base = importlib.util.module_from_spec(spec)
spec.loader.exec_module(base)
FIXTURE = base.FIXTURE.split("names=[name for name in globals().keys()", 1)[0] + r'''
RetailFunction=type(lambda:None)
class Info: pass
class RoomObject:
    def setNameRule(self,*args): pass
class LevelObject:
    def setUI(self,*args): pass
    def getInfo(self,point): return 1
class SectObject:
    def meGetPoint(self): return 0

def find(code,names):
    if not names:return code
    for child in code.co_consts:
        if hasattr(child,'co_code') and child.co_name==names[0]:return find(child,names[1:])
    raise AssertionError(names)
base_setup=setup

def native_seat(seat):
    info=env['info'];value=env['seats'].get(seat,0)
    raw=Info();raw.seatStatus=chr(0)
    if value:raw.seatStatus=chr(2)
    raw.seatStatus=env['statuses'].get(seat,raw.seatStatus)
    player=Info();raw.player=player
    player.m_dwUin=value;player.m_szQQNickname='native';player.m_dwIdentity=0
    player.m_dwKinIndex=0;player.m_szKinName='';player.m_stKinFlagID=Info()
    player.m_stKinFlagID.m_iFlagID=0
    raw.bIsMaster=chr(0);player.m_bStatus=0
    if value==1000001:
        raw.bIsMaster=chr(int(info.isMaster));player.m_bStatus=info.readyState
    player.m_bTermAndSeat=16;player.m_stGameInfo=Info()
    player.m_stGameInfo.m_dwPoint=0;player.m_stGameInfo.m_bRoleID=1
    return raw

def no_human_chat(*args):
    raise AssertionError('dedicated owner button touched human chat')

def setup():
    if hasattr(native,'feature_command_preserve_chat'):del native.feature_command_preserve_chat
    base_setup()
    env['seats']={0:1000001,3:1000002}
    env['refreshes']=[];env['visible']={};env['images']={};env['native_ready']=[]
    env['statuses']={};env['labels']=['']*8;env['messages']=[];env['preserve_calls']=[]
    def preserve(*args):
        env['preserve_calls'].append(args)
        return native.feature_command(*args)
    native.feature_command_preserve_chat=preserve
    info=Info()
    for key,value in {'uin':1000001,'seatStatus':2,'readyState':0,'isMaster':1,'roleIdx':1,'colorIdx':1,'kinIndex':0,'totemID':0,'isgoldDiamond':0,'name':'local','level':1}.items():setattr(info,key,value)
    env['info']=info
    ns.update({'uin':1000001,'isMaster':1,'isMeReady':0,'isRoomReady':0,'seatDic':{},
       'GetSeatInfo':native_seat,'CNil':Info,'isCompeteMode':lambda:0,
       'Win_GetText':lambda path:env['labels'][int(path.split('player')[1].split('.')[0])-1],
       'Win_ShowMsgBox':lambda *args:env['messages'].append(args),
       'SectionChat':no_human_chat,'SetWisperPlayer':no_human_chat,
       'ui_UpdateRole':lambda:None,'SetSelfSeatId':lambda seat:None,'setTeamColorUI':lambda:None,
       'clearSeatCostume':lambda seat:None,'room_changePlayer':lambda *args:None,
       'normalNameColor':(0,0,0,0),'memberNameColor':(0,0,0,0),'Level':LevelObject,
       'Win_SetDrawColor':lambda *args:None,'Win_Timer':lambda *args:None,
       'PlaySound':lambda *args:None,'soundMain':1,'soundUI':2,
       'Win_IsEnabled':lambda path:env['enabled'].get(path,1),
       'Win_SetText':lambda path,value,*rest:env['texts'].__setitem__(path,value),
       'Win_SetImg':lambda path,value:env['images'].__setitem__(path,value),
       'Win_ShowWidget':lambda path,value:env['visible'].__setitem__(path,value),
       'GetRoomNameFromID':lambda room:'room','Room':RoomObject,
       'EnterRoom':lambda *args:env['refreshes'].append(args),
       'UserReady':lambda value:env['native_ready'].append((ns['isMaster'],value))})
    ns['ui_NotifyRoomID']=RetailFunction(find(retail_room,['ui_NotifyRoomID']),ns)
    ns['ui_NotifyRoomSeatChange']=RetailFunction(find(retail_room,['ui_NotifyRoomSeatChange']),ns)
    ns['Notify_ChangeReadyButtonStateInWaitingRoom']=RetailFunction(find(retail_room,['Notify_ChangeReadyButtonStateInWaitingRoom']),ns)
    ns['retailStartClick']=RetailFunction(find(retail_room,['UI_children_room','children','startBtn','OnClick']),ns)
    ns['getUinbySeatID']=RetailFunction(find(retail_room,['getUinbySeatID']),ns)
    ns['myGetSeatInfo']=RetailFunction(find(retail_room,['myGetSeatInfo']),ns)
    button=find(retail_feature_code,['QQTRoomTransferOwnerButton','OnClick'])
    assert button.co_argcount==1
    ns['retailTransferClick']=RetailFunction(button,ns)
    for name in ('playerBg_clear','initAllUse','ChatAreaTab','setMapState','setRoomNormal','setRoomWating','chatFlexArea',
                 'SetRoomType','setRoomFacePage','Win_SelectSelf','doUI','Win_SetFocus','PlayMusic','InitSpeaker','InitChatMode',
                 'startGlint','endGlint','ui_UpdateRoomEquip','SetRoomChat','screenStartIn'):
        ns[name]=lambda *args:None
    for name in ('uiGuideBar','uiSocialityDlg','uiMenuDlg','uiPlayerMenu','uiSelModeDlg','uiModifyRoomDlg','uiRoomStorageDlg'):
        ns[name]='UI.'+name
    ns.update({'Fetch_RoomType':lambda:0,'GameType':2,'LootType':4,'isMemberFace':0,
       'memberFacePageNum':1,'facePageNum':1,'Win_IsChecked':lambda *args:0,
       'musicRoom':1,'isShowRoomHelp':0,'Sect':SectObject,'GetBugleNumber':lambda:0,
       'GetLeaveWordCount':lambda:0,'currentChatBgID':0,'value_channel_listitem_num':0})
    ns['UI_children_room'].OnInit=RetailFunction(find(retail_room,['UI_children_room','OnInit']),ns)
    exec owner_fragment in ns
    receive();ns['qqtUpdateDifficulty']()
    ns['ui_NotifyRoomSeatChange'](0)
    env['initial_calls']=env['calls'][:];env['calls'][:]=[]

def owner_test_action_has_authoritative_revision_and_debounce():
    assert ns['qqtCanTransferRoomOwner']()
    assert ns['qqtTransferRoomOwner']()
    assert env['calls']==[(1,'/qqt room-options transfer 73 11 5')]
    assert not ns['qqtTransferRoomOwner']()
    assert not env['enabled']['UI.room.startBtn']
    ns['UserReady'](0);assert env['native_ready']==[]

def owner_test_all_room_families_and_single_player():
    for game_type in (0,1,2,3,4):
        receive(type=game_type);assert ns['qqtCanTransferRoomOwner'](),game_type
    for seats in ({0:1000001},{0:1000001,1:0},{0:1000001,1:-1},{0:1000001,1:4294967295}):
        env['seats']=seats;assert not ns['qqtTransferRoomOwner']()
    assert env['calls']==[]

def owner_test_actual_cyan_button_and_native_getter_ignore_blank_or_stale_labels():
    assert ns['myGetSeatInfo'](1).uin==1000001
    assert ns['myGetSeatInfo'](4).uin==1000002
    for labels in (['']*8,['1000001']+['0']*7,['1000001']+['-1']*7):
        env['labels']=labels
        if not labels[0]:
            try:ns['getUinbySeatID'](0)
            except ValueError:pass
            else:raise AssertionError('actual retail hidden-label getter changed')
        ns['qqtDifficultyBusy']=0;env['calls'][:]=[];env['preserve_calls'][:]=[]
        ns['retailTransferClick']('UI.room.qqtTransferOwner')
        assert env['calls']==env['preserve_calls']==[(1,'/qqt room-options transfer 73 11 5')]
        assert env['messages']==[]

def owner_test_unknown_native_records_and_nonplayers_are_visible_only_on_click():
    for case in ('single','locked','npc_zero','npc_minus_one','npc_max','duplicate','missing_self','unknown','empty_status','numeric_status','missing_player'):
        setup()
        if case=='single':env['seats']={0:1000001}
        if case=='locked':env['statuses'][3]=chr(1)
        if case=='npc_zero':env['seats'][3]=0;env['statuses'][3]=chr(2)
        if case=='npc_minus_one':env['seats'][3]=-1
        if case=='npc_max':env['seats'][3]=4294967295L
        if case=='duplicate':env['seats'][3]=1000001
        if case=='missing_self':env['seats'][0]=1000003
        if case=='unknown':env['statuses'][3]=chr(9)
        if case=='empty_status':env['statuses'][3]=''
        if case=='numeric_status':env['statuses'][3]=2
        if case=='missing_player':
            def broken(seat):
                raw=native_seat(seat)
                if seat==3:del raw.player
                return raw
            ns['GetSeatInfo']=broken
        assert not ns['qqtCanTransferRoomOwner'](),case
        assert not env['messages'] and not env['calls'],case
        ns['retailTransferClick']('UI.room.qqtTransferOwner')
        assert len(env['messages'])==1 and env['messages'][0][0] and not env['calls'],case
        assert ns['qqtDifficultyBusy']==0 and env['enabled']['UI.room.startBtn'],case
    # An observer outside the eight native playing seats cannot be a target.
    setup();env['seats']={0:1000001,8:1000002}
    assert not ns['qqtTransferRoomOwner']() and not env['calls']

def owner_test_callbacks_during_native_read_cannot_send_for_a_new_snapshot():
    for case in ('account','room','instance','revision','phase','screen','capability','pending','busy','leave'):
        setup()
        def changed(seat):
            raw=native_seat(seat)
            if seat==7:
                if case=='account':env['account']+=1
                if case=='room':
                    ns['qqtRoomCurrentID']=74;ns['qqtDifficultyContext']=(env['account'],74)
                    receive(room=74,instance=12)
                if case=='instance':receive(instance=12)
                if case=='revision':receive(revision=6)
                if case=='phase':receive(phase=2,revision=6)
                if case=='screen':env['screen']='game'
                if case=='capability':env['capable']=0
                if case=='pending':ns['qqtOwnerRefreshPending']=1
                if case=='busy':ns['qqtDifficultyBusy']=101
                if case=='leave':
                    env['seats']={0:1000001};receive(revision=6)
            return raw
        ns['GetSeatInfo']=changed
        ns['retailTransferClick']('UI.room.qqtTransferOwner')
        assert not env['calls'] and len(env['messages'])==1,case
        assert env['enabled']['UI.room.startBtn'],case

def owner_test_missing_native_sender_never_falls_back_to_human_chat():
    old=native.feature_command_preserve_chat;old_fallback=native.feature_command
    native.feature_command_preserve_chat=None;native.feature_command=None
    try:
        ns['retailTransferClick']('UI.room.qqtTransferOwner')
        assert not env['calls'] and len(env['messages'])==1
        assert ns['qqtDifficultyBusy']==0 and env['enabled']['UI.room.startBtn']
    finally:
        native.feature_command_preserve_chat=old;native.feature_command=old_fallback

def owner_test_nonowner_active_contest_changed_account_and_old_sdk():
    for changes in ({'mine':2},{'phase':2},{'phase':3},{'contest':1}):
        receive(**changes);assert not ns['qqtTransferRoomOwner']()
    receive();env['account']+=1;assert not ns['qqtTransferRoomOwner']()
    env['account']-=1;env['capable']=0;assert not ns['qqtTransferRoomOwner']()
    assert env['calls']==[]

def owner_test_failed_send_does_not_disable_start():
    env['send']=0;assert not ns['qqtTransferRoomOwner']()
    assert ns['qqtDifficultyBusy']==0 and env['enabled']['UI.room.startBtn']

def owner_test_room_id_is_not_a_native_owner_ack():
    receive(owner=2,revision=6);ns['qqtUpdateDifficulty']()
    assert env['refreshes']==[(73,'')] and ns['qqtOwnerRefreshPending']
    ns['ui_NotifyRoomID'](73)
    assert ns['qqtOwnerRefreshPending']
    # Old local-seat projection does not match the new owner identity yet.
    ns['ui_NotifyRoomSeatChange'](0)
    assert ns['qqtOwnerRefreshPending'] and not env['enabled']['UI.room.startBtn']
    env['info'].isMaster=0;ns['ui_NotifyRoomSeatChange'](0)
    assert not ns['qqtOwnerRefreshPending'] and not ns['isMaster']

def owner_test_new_host_with_auto_ready_late_callbacks_still_starts():
    for auto in (0,1):
        setup()
        ns['isMaster']=0;env['info'].isMaster=0
        receive(owner=2,mine=2,revision=6);ns['qqtUpdateDifficulty']()
        assert ns['qqtOwnerRefreshPending']
        ns['UserReady'](0);assert env['native_ready']==[]
        env['info'].isMaster=1;env['info'].readyState=1
        ns['ui_NotifyRoomID'](73);ns['ui_NotifyRoomSeatChange'](0)
        assert not ns['qqtOwnerRefreshPending'] and ns['isMaster']
        if auto:
            for value in (1,2,0,2):ns['Notify_ChangeReadyButtonStateInWaitingRoom'](value)
        assert env['enabled']['UI.room.startBtn']
        assert env['images']['UI.room.startBtn']=='object/ui/room/btn_start.img'
        assert not ns['isMeReady'] and not ns['isRoomReady']
        ns['retailStartClick']('UI.room.startBtn')
        assert env['native_ready']==[(1,0)]

def owner_test_original_callback_reproduces_disabled_start_without_guard():
    ns['qqtOwnerOriginalSeatChange'](0)
    assert env['enabled']['UI.room.startBtn']
    ns['qqtOwnerOriginalReadyButton'](2)
    assert not env['enabled']['UI.room.startBtn']
    assert env['images']['UI.room.startBtn']=='object/ui/room/btn_ready.img'
    ns['Notify_ChangeReadyButtonStateInWaitingRoom'](2)
    assert env['enabled']['UI.room.startBtn']
    assert env['images']['UI.room.startBtn']=='object/ui/room/btn_start.img'

def owner_test_original_host_auto_ready_becomes_ordinary_peer():
    receive(owner=2,revision=6);ns['qqtUpdateDifficulty']()
    env['info'].isMaster=0;env['info'].readyState=0
    ns['ui_NotifyRoomSeatChange'](0)
    ns['Notify_ChangeReadyButtonStateInWaitingRoom'](2)
    assert not env['enabled']['UI.room.startBtn']
    ns['Notify_ChangeReadyButtonStateInWaitingRoom'](0)
    assert env['enabled']['UI.room.startBtn']
    ns['retailStartClick']('UI.room.startBtn')
    assert env['native_ready']==[(0,0)]

def owner_test_repeated_transfer_ignores_stale_local_seat_and_state():
    for owner,revision in ((2,6),(1,7),(2,8),(1,9)):
        receive(owner=owner,revision=revision);ns['qqtUpdateDifficulty']()
        assert ns['qqtOwnerRefreshPending']
        ns['ui_NotifyRoomID'](73);assert ns['qqtOwnerRefreshPending']
        env['info'].isMaster=int(owner==1)
        ns['ui_NotifyRoomSeatChange'](0)
        assert not ns['qqtOwnerRefreshPending']
    receive(owner=2,revision=6);assert ns['qqtDifficultyState']['owner']==1
    ns['Notify_ChangeReadyButtonStateInWaitingRoom'](2)
    assert env['enabled']['UI.room.startBtn']

def owner_test_refresh_retries_are_bounded_and_game_cancels_reentry():
    receive(owner=2,revision=6);ns['qqtUpdateDifficulty']()
    env['now']+=4.99;ns['qqtUpdateDifficulty']();assert len(env['refreshes'])==1
    env['now']+=0.01;ns['qqtUpdateDifficulty']();assert len(env['refreshes'])==2
    receive(owner=2,revision=7,phase=2);env['screen']='game';ns['qqtUpdateDifficulty']()
    assert not ns['qqtOwnerRefreshPending']
    env['now']+=100;ns['qqtUpdateDifficulty']();assert len(env['refreshes'])==2
    old=dict(env['images']);ns['Notify_ChangeReadyButtonStateInWaitingRoom'](2)
    assert env['images']==old

def owner_test_old_context_cannot_promote_another_player():
    env['account']+=1;ns['qqtUpdateDifficulty']()
    ns['isMaster']=0
    ns['Notify_ChangeReadyButtonStateInWaitingRoom'](2)
    assert not env['enabled']['UI.room.startBtn']
    assert not ns['isMaster'] and not ns['qqtCanTransferRoomOwner']()

def owner_test_ten_same_room_rounds_reenter_with_native_callbacks_and_fresh_metadata():
    for round in range(10):
        revision=10+round*4
        receive(owner=1,mine=1,phase=1,revision=revision)
        ns['qqtUpdateDifficulty']()
        env['info'].isMaster=1;env['info'].readyState=0
        ns['ui_NotifyRoomID'](73);ns['ui_NotifyRoomSeatChange'](0)
        if round%2:ns['Notify_ChangeReadyButtonStateInWaitingRoom'](2)
        before=len(env['native_ready'])
        ns['retailStartClick']('UI.room.startBtn')
        assert len(env['native_ready'])==before+1
        receive(phase=2,revision=revision+1);env['screen']='game';ns['qqtUpdateDifficulty']()
        env['screen']='room'
        ns['UI_children_room'].OnInit()
        assert ns['qqtDifficultyState'] is None
        # A missing/old same-room metadata reply is never a permanent Ready
        # gate. Original native input remains available while the new query runs.
        ns['UserReady'](0);assert len(env['native_ready'])==before+2
        ns['qqtUpdateDifficulty']()
        env['info'].readyState=0
        if round%3==0:ns['isMaster']=0
        ns['ui_NotifyRoomID'](73);ns['ui_NotifyRoomSeatChange'](0)
        receive(phase=2,revision=revision+1);ns['qqtUpdateDifficulty']()
        ns['Notify_ChangeReadyButtonStateInWaitingRoom'](2)
        receive(phase=1,revision=revision+2);ns['qqtUpdateDifficulty']()
        assert env['enabled']['UI.room.startBtn']
        assert env['images']['UI.room.startBtn']=='object/ui/room/btn_start.img'
        assert not ns['isMeReady'] and not ns['isRoomReady']


def owner_test_button_native_prelayer_cannot_put_chat_above_click_rect():
    # Frozen retail Python2.3 room.children order after the actual full payload:
    # owner=31, chatArea=63, chatRoomBg=84. Original native +0x100 prelayer
    # participates in both comparator and child-first hit traversal.
    button=ns['UI_children_room'].children.qqtTransferOwner
    assert button.initlayer+31 > 20000+63
    assert button.initlayer+31 > 19999+84
    assert button.initlayer+31 < 999999+27 # signup modal still wins
    assert button.rect==(397,480,94,16)
    drawn=[]
    ns['qqtRoomButton']=lambda *args:drawn.append(args)
    button.__dict__['OnDraw']()
    assert drawn==[button.rect]

names=[name for name in globals().keys() if name.startswith('owner_test_')];names.sort()
for name in names:
    setup();globals()[name]();print 'PASS',name
'''


def main():
    p=argparse.ArgumentParser()
    p.add_argument('--output',type=Path,required=True)
    p.add_argument('--python-dll',type=Path,required=True)
    p.add_argument('--ui-directory',type=Path,required=True)
    args=p.parse_args()
    args.output.mkdir(parents=True,exist_ok=True)
    spec=importlib.util.spec_from_file_location('owner_patcher',ROOT/'scripts/patch-python23-feature-ui.py')
    patcher=importlib.util.module_from_spec(spec);spec.loader.exec_module(patcher)
    script="import marshal\nretail_file=file(%s,'rb');retail_file.read(8);retail_room=marshal.load(retail_file);retail_file.close()\n" % ('u'+ascii(str((args.ui_directory/'uiRoom.pyc').resolve())))
    script+="retail_payloads=[c for c in retail_room.co_consts if isinstance(c,str) and 'QQT_FEATURE_UI_V1' in c]\nassert len(retail_payloads)==1\nretail_feature_code=compile(retail_payloads[0],'actual-installed-uiRoom-payload','exec')\n"
    for var,name in [('helper','feature_commands_fragment.py'),('fragment','adventure_difficulty_fragment.py'),('owner_fragment','room_owner_transfer_fragment.py')]:
        script+=var+'='+repr(patcher.ascii_gbk_source((ROOT/'scripts/feature-ui'/name).read_text(encoding='utf-8')))+'\n'
    source=args.output/'fixture.py'
    source.write_bytes((script+FIXTURE).encode('ascii'))
    argv=[str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),'-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(args.python_dll.resolve()),'-ScriptFile',str(source.resolve())]
    result=subprocess.run(argv,capture_output=True,timeout=90)
    (args.output/'python23.log').write_bytes(result.stdout+result.stderr)
    (args.output/'command.json').write_text(json.dumps({'argv':argv,'exit_code':result.returncode},ensure_ascii=False,indent=2),encoding='utf-8')
    print((result.stdout+result.stderr).decode('utf-8','replace'))
    raise SystemExit(result.returncode)


if __name__=='__main__': main()

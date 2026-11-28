"""Run retail pet classes/callbacks and the room adapter in native Python 2.3.

Win_* and account APIs are synthetic; this does not run the game UI or a DB.
"""
import argparse
import ast
import hashlib
import importlib.util
import json
from pathlib import Path
import subprocess


def native_path(path):
    return 'u' + ascii(str(path.resolve()))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--python-dll', type=Path, required=True)
    parser.add_argument('--ui-directory', type=Path, required=True)
    parser.add_argument('--candidate-root', type=Path)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    if args.output.exists():
        raise ValueError('Use a fresh output directory')
    args.output.mkdir(parents=True)
    spec = importlib.util.spec_from_file_location('pet_feature_patch', root/'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    ui = root/'scripts/feature-ui'
    payloads = [patch.payload_for(ui/(module+'.py')) for module in
                ('uiRoom','uiMain','uiShop','uiGame','uiSelRoom','uiLogin','uiLogo','uiSelSect')]
    # Execute the actual nested source literal shipped in uiSelRoom, including
    # its encoding cookie. Compiling only the outer payload misses parser errors.
    source = ast.literal_eval(patch.source_text_for(ui/'uiSelRoom.py').rsplit('\nexec ', 1)[1].split(' in qqtPetMainGlobals', 1)[0])
    candidate_inputs=[]
    if args.candidate_root is not None:
        # Read the actual composed marshal strings, preserving local retail
        # bindings. Do not substitute a reconstructed full-main payload.
        import sys
        sys.path.insert(0,str(root/'build-assets/pytools'))
        from xdis.load import load_module
        payloads=[]
        for module in ('uiRoom','uiMain','uiShop','uiGame','uiSelRoom','uiLogin','uiLogo','uiSelSect'):
            path=args.candidate_root/'res/uiRes'/(module+'.pyc')
            code=load_module(str(path))[3]
            found=[value.encode('latin1') if isinstance(value,str) else value
                   for value in code.co_consts if isinstance(value,(str,bytes))
                   and b'QQT_FEATURE_UI_V1' in (value.encode('latin1') if isinstance(value,str) else value)]
            assert len(found)==1,(module,'exact feature marshal source')
            payloads.append(found[0]);candidate_inputs.append(path)
            if module=='uiSelRoom':
                source=ast.literal_eval(found[0].decode('ascii').rsplit('\nexec ',1)[1].split(' in qqtPetMainGlobals',1)[0])
            if module=='uiMain':main_payload=found[0].decode('ascii')
        assert source==patch.ascii_gbk_source('\n'.join((ui/name).read_text('utf-8').replace('coding: utf-8','coding: ascii')
                                                     for name in ('room_pet_fragment.py','pet_feed_batch_fragment.py','pet_border_home_fragment.py')))
    else:
        main_payload=patch.payload_for(ui/'uiMain.py').decode('ascii')
    a=main_payload.index('def qqtDrainAdventureNotices():')
    drain_source=main_payload[a:main_payload.index('\ndef ',a+4)]
    assert source.isascii(), 'Nested Python 2.3 source must itself be ASCII'
    declarations = patch.ascii_gbk_source('\n'.join((ui/name).read_text('utf-8')
                                                     for name in ('pet_declarations_fragment.py','pet_feed_batch_dialog.py')))
    script = 'import marshal\n'
    script += 'payloads=' + repr([p.decode('ascii') for p in payloads]) + '\n'
    script += 'for payload in payloads: compile(payload,"full-feature-payload","exec")\n'
    script += 'sel=marshal.loads(file(%s,"rb").read()[8:])\n' % native_path(args.ui_directory/'uiSelRoom.pyc')
    script += 'main=marshal.loads(file(%s,"rb").read()[8:])\n' % native_path(args.ui_directory/'uiMain.pyc')
    script += '''
def find(code,names):
    for child in code.co_consts:
        if type(child)==type(code) and child.co_name==names[0]:
            if len(names)==1: return child
            return find(child,names[1:])
    raise AssertionError(names)
Function=type(lambda:None)
class Base(object): pass
class Item(object):
    m_nItemID=27001
    m_iNumOfItem=2
calls=[]
visible={}
enabled={}
state={'screen':'room','room':73,'editable':1}
def show(path,value):
    was=visible.get(path,0)
    visible[path]=value
    calls.append(('show',path,value))
    if path=='UI.petPan' and was and not value:
        UI.children.petPan.__dict__['OnDenit']()
def win(*args):
    calls.append(('win',args))
def take(pet): calls.append(('take',pet))
def stop(pet): calls.append(('stop',pet))
def raise_pet(item,pet): calls.append(('raise',item,pet))
def message(*args): calls.append(('message',args))
queue=[]
class Native(object):
    def room_pet_operation_ready(self): return 1
    def adventure_notice(self):
        if queue: return queue.pop(0)
        return ''
import sys
sys.modules['qqtfeatures']=Native()
class Clock(object):
    value=1700000000.0
    def time(self): return self.value
clock=Clock()
common={'__name__':'retail_pet_fixture','__builtins__':__builtins__,
        'TDlg':Base,'TButton':Base,'TLabel':Base,
        'TStatic':Base,'TEdit':Base,'lightColor':0,'darkColor':0,'maskColor':0,
        'dt_center':1,'dt_vcenter':2,'dt_left':4,'dt_top':8,'zoneChooseColor':0,'uiPetPan':'UI.selRoom.petPan','Win_ShowWidget':show,
        'Win_EnableWidget':lambda p,v:enabled.__setitem__(p,v),
        'Win_SetImg':win,'Win_SetText':win,'Win_SetDrawTexRect':win,'Win_SetDrawWinRect':win,
        'Win_Move2Pos':win,'Win_IsVisible':lambda p:visible.get(p,0),
        'PlaySound':win,'soundUI':1,'FreePet':lambda pet:calls.append(('free',pet)),
        'ChangePetName':lambda pet,name:calls.append(('rename',pet,name)), 'TakePet':take,'StopTakePet':stop,'RaisePet':raise_pet,
        'Win_ShowMsgBox':message,'ui_msgBox':win,'uin':1000001,
        'GetLocalUin':lambda:adapter['uin'],
        'qqtSendFeatureCommand':lambda room,cmd,owner:calls.append(('control',room,cmd,owner)) or 1,
        'Win_GetCurScreen':lambda:state['screen'],
        'RequestPetsInfo':lambda:calls.append(('request',)),
        'ui_setCapture':lambda p:calls.append(('capture',p)),
        'CloseC2CDealDlg':win,'bC2CDealShow':0,
        'sc_HideWeb':win,'uiSocialityDlg':'UI.socialityDlg',
        'GetPlayerAllPetsId':lambda:[],'GetAllMyPetItems':lambda:[],
        'curPetId':0,'curPetState':0,'curUseItem':0,
        'petItemPos':0,'defPetItemCnt':12,'getMyIdx2':lambda:0,
        'itemList':{27001:('skill',1,'book','skill description')},
        'petItemList':[Item()],'qqtAdvertiseBlastWave':lambda:None}
'''
    script += 'exec ' + repr((ui/'pet_borders_fragment.py').read_text('ascii')) + ' in common\n'
    script += '''
data=common.copy()
data['UpdatePetInfo']=Function(find(sel,['UpdatePetInfo']),data)
data['UpdatePetItemUi']=Function(find(sel,['UpdatePetItemUi']),data)
data['ShowPetInfoDlg']=Function(find(sel,['ShowPetInfoDlg']),data)
panelCode=find(sel,['UI_children_selRoom','children','petPan'])
panelValues=Function(panelCode,data)()
panel=type('petPan',(Base,),panelValues)
originalImage=panel.bkimage
originalRect=panel.rect
mainGlobals=common.copy()
mainGlobals['UpdatePetInfo']=data['UpdatePetInfo']
mainGlobals['ui_OnMsgBoxResult']=Function(find(main,['ui_OnMsgBoxResult']),mainGlobals)
buttonValues=Function(find(main,['UI','children','guideBar','children','PetBtn']),mainGlobals)()
button=type('PetBtn',(Base,),buttonValues)
originalButton=button.__dict__['OnClick']
class Lobby(Base):
    class children(Base): pass
    def OnDenit(): calls.append(('lobby-denit',))
class Room(Base):
    def OnDenit(): calls.append(('room-denit',))
class UI(Base):
    class children(Base):
        selRoom=Lobby
        room=Room
        class guideBar(Base):
            class children(Base): pass
Lobby.children.petPan=panel
UI.children.guideBar.children.PetBtn=button
UI.children.SysMsgbox=type('SysMsgbox',(Base,),Function(find(main,['UI','children','SysMsgbox']),common)())
UI.children.guideBar.rect=(0,-4,800,40)
early=common.copy()
early['UI']=UI
early['file']=lambda path,mode:file(qqtRetailPanelFile,mode)
early['MyExecFile']=lambda path:1/0
'''
    script += 'qqtRetailPanelFile=%s\n' % native_path(args.ui_directory/'uiSelRoom.pyc')
    script += 'exec ' + repr(declarations.encode('ascii'))[1:] + ' in early\n'
    script += '''
# These declarations must already exist when the root UI is constructed;
# loading the full lobby here would initialize its connection before login.
assert UI.children.petPan.rect==panel.rect
assert UI.children.petPan.bkimage==panel.bkimage
assert hasattr(UI.children.petPan.children.baseSkillDlg.children,'skill3')
# Match gameUI's PyDict_Items enumeration, rather than Python's inherited
# attribute lookup which previously hid the missing native labels.
assert [name for name in ('skill0','skill1','skill2','skill3') if name in UI.children.petPan.children.baseSkillDlg.children.__dict__]==['skill0','skill1','skill2','skill3']
assert hasattr(UI.children,'qqtRoomPetEntry')
assert UI.children.qqtRoomPetReadyNotice.children.yesbtn.rect==(162,280,44,32)
assert not hasattr(UI.children.qqtRoomPetReadyNotice.children,'nobtn')
import __builtin__
__builtin__.qqtRoomPetContext=lambda:(state['room'],state['editable'])
adapter=common.copy()
adapter.update({'UI':UI,'ui_OnMsgBoxResult':mainGlobals['ui_OnMsgBoxResult'],
                'Win_Timer':lambda *args:calls.append(('timer',args))})
'''
    script += 'pet_source=' + repr(source.encode('gbk'))[1:] + '\nexec pet_source in adapter\n'
    script += 'exec ' + repr(drain_source) + ' in adapter\n'
    script += '''
adapter['qqtRoomPetTime']=clock
adapter['qqtNativeFeatures']=sys.modules['qqtfeatures']
adapter['qqtAdventureNoticeBuiltins']=__builtin__
__builtin__.qqtDrainAdventureNotices=adapter['qqtDrainAdventureNotices']
def reinstall_pet():
    exec pet_source in adapter
    adapter['qqtRoomPetTime']=clock
    adapter['qqtNativeFeatures']=sys.modules['qqtfeatures']
def receipt(result='0',**change):
    op=adapter['qqtRoomPetOperation']().copy()
    op.update(change)
    queue.append('QQT_ROOM_PET|2|%d|%d|%s|%d|%d|%d|%s' %
                 (op['uin'],op['room'],op['token'],op['event'],op['pet'],op['item'],result))
    adapter['qqtDrainAdventureNotices']()
def advance():
    clock.value+=4
    adapter['qqtDrainAdventureNotices']()
state['editable']=0
adapter['qqtRoomPetsOpen']()
assert not visible.get('UI.petPan',0)
assert len([x for x in calls if x[0]=='request'])==0
notice=UI.children.qqtRoomPetReadyNotice
assert not hasattr(notice.children,'nobtn')
assert notice.children.yesbtn.rect==(162,280,44,32)
notice.__dict__['OnMsgBoxOk'](0)
state['editable']=1
calls[:]=[]
assert UI.children.petPan is panel
assert Lobby.children.petPan is panel
assert not hasattr(UI.children,'qqtRoomPets')
assert panel.bkimage==originalImage and panel.rect==originalRect
assert data['uiPetPan']==mainGlobals['uiPetPan']=='UI.petPan'
assert panel.children.foodDlg.children.petItem0.tipwidget=='UI.petPan.description'
assert panel.children.foodDlg.children.petItem11.tipwidget=='UI.petPan.description'
assert panel.children.baseSkillDlg.children.skill2.tipwidget=='UI.petPan.description'
adapter['qqtShowRoomPetEntry']()
assert visible['UI.qqtRoomPetEntry']
assert issubclass(UI.children.qqtRoomPetEntry,button)
enabled['UI.guideBar']=0
UI.children.qqtRoomPetEntry.__dict__['OnClick']('UI.qqtRoomPetEntry')
assert enabled['UI.guideBar']==0
assert visible['UI.petPan']
assert ('capture','UI.petPan') in calls
assert len([x for x in calls if x[0]=='request'])==1
assert not [x for x in calls if x[0]=='message']
assert not [x for x in calls if x[0]=='win' and 'UI.selRoom.petPan' in repr(x)]
data['curPetId']=501
data['curPetState']=2
panel.children.petStateBtn.__dict__['OnClick']('UI.petPan.petStateBtn')
assert ('take',501) in calls
panel.children.petStateBtn.__dict__['OnClick']('UI.petPan.petStateBtn')
assert len([x for x in calls if x[0]=='take'])==1
adapter['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|2|501|0|0')
data['curPetId']=501
data['petItemList']=[Item()]
data['petItemPos']=0
panel.children.foodDlg.children.petItem0.__dict__['OnRClick']()
assert calls[-1][0] in ('message','win') or [x for x in calls if x[0]=='message']
assert [x for x in calls if x[0]=='message'][-1][1][-1]==-8
data['curPetId']=999
confirmed=adapter['qqtRoomPetConfirm']
reinstall_pet();reinstall_pet()
assert adapter['qqtRoomPetConfirm'] is confirmed
adapter['ui_OnMsgBoxResult'](-8,1)
assert not [x for x in calls if x[0]=='raise']
first=adapter['qqtRoomPetOperation']().copy()
pending_operation=adapter['qqtRoomPetOperation']()
reinstall_pet();reinstall_pet()
assert adapter['qqtRoomPetOperation']() is pending_operation
assert (first['event'],first['pet'],first['item'])==(6,501,27001)
assert [x for x in calls if x[0]=='control'][-1][2].endswith(' 73 6 501 27001')
receipt('0',token='f'*32)
assert adapter['qqtRoomPetOperation']() is not None
adapter['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|6|501|27001|0')
assert adapter['qqtRoomPetOperation']() is not None
receipt('2')
panel.__dict__['OnDenit']()
adapter['qqtRoomPetsOpen']()
advance()
assert [x for x in calls if x[0]=='control'][-1][2]=='/qqt room-pet-sync status '+first['token']
receipt('0')
assert adapter['qqtRoomPetOperation']() is None
assert enabled['UI.petPan.foodDlg.petItem0']
tokens=[first['token']]
for unused in range(3):
    adapter['RaisePet'](27001,501)
    tokens.append(adapter['qqtRoomPetOperation']()['token'])
    assert not enabled['UI.petPan.foodDlg.petItem0']
    advance()
    receipt('0',**first)
    assert adapter['qqtRoomPetOperation']() is not None
    receipt('0')
    assert adapter['qqtRoomPetOperation']() is None
assert len(dict([(token,1) for token in tokens]))==4
# Unknown does not clear pending; the same token/immutable args are retried.
adapter['RaisePet'](27001,501)
lost=adapter['qqtRoomPetOperation']().copy()
receipt('unknown',room=0,event=0,pet=0,item=0)
advance()
assert [x for x in calls if x[0]=='control'][-1][2]=='/qqt room-pet-sync use '+lost['token']+' 73 6 501 27001'
# Leaving must cancel the old token before a new room/lobby mutation.
state['screen']='selRoom'
receipt('unknown',room=0,event=0,pet=0,item=0)
advance()
assert [x for x in calls if x[0]=='control'][-1][2]=='/qqt room-pet-sync cancel '+lost['token']+' 73 6 501 27001'
adapter['RaisePet'](27001,501)
assert not [x for x in calls if x[0]=='raise']
receipt('1')
assert adapter['qqtRoomPetOperation']() is None
state['screen']='room'
data['curPetId']=501
data['petItemList']=[Item()]
panel.children.foodDlg.children.petItem0.__dict__['OnRClick']()
Room.__dict__['OnDenit']()
state['screen']='selRoom'
before=len([x for x in calls if x[0]=='raise'])
adapter['ui_OnMsgBoxResult'](-8,1)
assert len([x for x in calls if x[0]=='raise'])==before
assert not visible['UI.petPan']
UI.children.guideBar.children.PetBtn.__dict__['OnClick']('UI.guideBar.PetBtn')
assert visible['UI.petPan']
panel.__dict__['OnTimer']('UI.petPan')
assert visible['UI.petPan']
visible['UI.petPan']=0
UI.children.qqtRoomPetEntry.__dict__['OnClick']('UI.qqtRoomPetEntry')
assert visible['UI.petPan']
assert adapter['qqtRoomPetOriginalButton'] is originalButton
assert data['uiPetPan']==mainGlobals['uiPetPan']=='UI.petPan'
# A committed legacy operation may have missed its full cache refresh. The
# same account can close/reopen, query a nonce-bound read-only refresh, then
# carry/release without restarting or replaying the native operation.
state['screen']='room';state['room']=73;state['editable']=1
panel.__dict__['OnDenit']();adapter['qqtRoomPetsOpen']()
legacy_tokens=[]
for event,name,args in ((2,'TakePet',(501,)),(3,'StopTakePet',(501,)),(5,'ChangePetName',(501,'new')),(4,'FreePet',(501,))):
    adapter[name](*args)
    assert adapter['qqtRoomPetPending'] is not None
    adapter['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|%d|501|0|2'%event)
    token=adapter['qqtRoomPetRefresh']['token'];legacy_tokens.append(token)
    pending=adapter['qqtRoomPetPending'];refresh=adapter['qqtRoomPetRefresh']
    reinstall_pet();reinstall_pet()
    assert adapter['qqtRoomPetPending'] is pending
    assert adapter['qqtRoomPetRefresh'] is refresh
    panel.__dict__['OnDenit']();adapter['qqtRoomPetsOpen']()
    advance()
    assert [x for x in calls if x[0]=='control'][-1][2]=='/qqt room-pet-sync refresh %s 73 %d 501'%(token,event)
    adapter['qqtReceiveRoomPetResult']('QQT_ROOM_PET|3|1000001|73|%s|%d|501|0|0'%('f'*32,event))
    assert adapter['qqtRoomPetPending'] is not None
    adapter['qqtReceiveRoomPetResult']('QQT_ROOM_PET|3|1000001|73|%s|%d|501|0|0'%(token,event))
    assert adapter['qqtRoomPetPending'] is None and not adapter['qqtRoomPetNeedsReopen']
    assert enabled['UI.petPan.foodDlg.petItem0']
assert len(dict([(token,1) for token in legacy_tokens]))==4
adapter['RaisePet'](27001,501);receipt('0')
assert adapter['qqtRoomPetOperation']() is None
# Full source reload across a native game -> room lifecycle must preserve the
# actual room/lobby callbacks and execute each mutation only once.
before=len([x for x in calls if x[0]=='take'])
state['screen']='game';Room.__dict__['OnDenit']()
reinstall_pet();reinstall_pet()
state['screen']='room';adapter['qqtRoomPetsOpen']()
adapter['TakePet'](501)
assert len([x for x in calls if x[0]=='take'])==before+1
adapter['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|2|501|0|0')
adapter['RaisePet'](27001,501);receipt('0')
adapter['ui_OnMsgBoxResult'](-11,1)
# Batch uses the shared right-click handler and the early native dialog.
batchText={}
adapter['Win_SetText']=lambda path,value:batchText.__setitem__(path,value)
adapter['Win_GetText']=lambda path:batchText.get(path,'')
# The synthetic early fixture has separate globals. In uiMain these are
# already the same namespace in which the later callbacks are installed.
for key in ('qqtPetFeedBatchAdjust','qqtPetFeedBatchSubmit','qqtPetFeedBatchClose','qqtPetFeedBatchDraw'):
    early[key]=adapter[key]
class FoodItem(Item):
    m_nItemID=26002
    m_iNumOfItem=12
class BatchPet(object):
    m_szPetName='pet'
data['GetPetBaseInfo']=lambda pet:BatchPet()
data['petItemList']=[FoodItem()]
data['itemList'][26002]=('food',2,'food','description')
data['curPetId']=501
for screen, room in [('selRoom',0),('room',73)]:
    state['screen']=screen
    data['curPetId']=501
    data['petItemList']=[FoodItem()]
    visible['UI.petPan']=1
    panel.children.foodDlg.children.petItem0.__dict__['OnRClick']()
    op=adapter['qqtPetFeedBatchView']
    assert visible['UI.qqtPetFeedBatch'] and op['room']==room
    assert [x for x in calls if x[0]=='control'][-1][2]=='/qqt room-pet-sync batch-quote %s %d 501 26002'%(op['token'],room)
    queue.append('QQT_ROOM_PET|4|1000001|%s|quote|ok|%d|501|26002|12|3|0|60|225|0|20|400|0'%(op['token'],room))
    adapter['qqtDrainAdventureNotices']()
    dialog=UI.children.qqtPetFeedBatch
    assert dialog.bkimage=='object/ui/common/dlg_msgBox.img'
    dialog.children.maximum.__dict__['OnClick'](None)
    assert batchText['UI.qqtPetFeedBatch.quantity']=='3'
    dialog.children.confirm.__dict__['OnClick'](None)
    sent=[x for x in calls if x[0]=='control'][-1][2]
    assert sent=='/qqt room-pet-sync batch-use %s %d 501 26002 3'%(op['token'],room)
    dialog.children.confirm.__dict__['OnClick'](None)
    assert len([x for x in calls if x[0]=='control' and x[2]==sent])==1
    dialog.children.cancel.__dict__['OnClick'](None)
    data['petItemList']=[]
    adapter['qqtRoomPetButton'](None)
    assert visible['UI.qqtPetFeedBatch'] and adapter['qqtPetFeedBatchView'] is op
    clock.value+=6
    dialog.children.confirm.__dict__['OnClick'](None)
    assert [x for x in calls if x[0]=='control'][-1][2]=='/qqt room-pet-sync batch-status '+op['token']
    queue.append('QQT_ROOM_PET|4|1000001|%s|result|unknown|0|0|0|0|0'%op['token'])
    adapter['qqtDrainAdventureNotices']()
    dialog.children.confirm.__dict__['OnClick'](None)
    assert [x for x in calls if x[0]=='control'][-1][2]==sent
    queue.append('QQT_ROOM_PET|4|1000001|%s|result|ok|%d|501|26002|3|0'%(op['token'],room))
    adapter['qqtDrainAdventureNotices']()
    assert adapter['qqtRoomPetOperation']() is None and op['phase']=='done'
    dialog.children.confirm.__dict__['OnClick'](None)
    assert not visible['UI.qqtPetFeedBatch']

assert UI.children.petPan.children.qqtPetBorder.rect==UI.children.petPan.children.petPreview.rect
class CardItem:
    def __init__(self,item): self.m_nItemID=item
data['petItemList']=map(CardItem,[28079,28081,28084,28085,27001])
data['petItemPos']=1
data['itemList'].update({28079:('petcard',),28081:('petcard',),28084:('petcard',),28085:('petcard',)})
adapter['qqtDrawPetBackpackBorders'](data)
for slot,color in ((0,'orange'),(1,'red'),(2,'blue')):
    path='UI.petPan.foodDlg.petItem%d.qqtPetBorder'%slot
    assert ('win',(path,'object/ui/pet/qqt_pet_border_%s.img'%color)) in calls
assert not visible['UI.petPan.foodDlg.petItem3.qqtPetBorder']
class Starfleece:
    m_dwPetTypeId=25920
adapter['qqtDrawPetHomeBorder'](Starfleece())
assert ('win',('UI.petPan.qqtPetBorder','object/ui/pet/qqt_pet_border_black.img')) in calls
adapter['qqtDrawPetHomeBorder'](None)
assert not visible['UI.petPan.qqtPetBorder']
result={'interpreter':'Python 2.3 retail DLL','full_feature_payloads_compiled':8,
        'root_pet_windows_declared_before_lobby':1,
        'shared_retail_template':1,'root_pet_talent_labels_enumerated_native':4,'entry_outside_disabled_toolbar':1,'ready_notice_one_centered_button':1,'original_art_and_geometry_preserved':1,
        'original_empty_pet_cache_callback_executed':1,
        'original_activate_callback_executed_once':1,
        'original_item_confirmation_callback_executed':1,
        'frozen_confirmed_ids':1,'late_room_confirmation_discarded':1,
        'four_tokenized_uses_no_original_native_raise':1,
        'lost_receipt_status_only':1,'committed_refresh_failure_recovers':1,'four_legacy_committed_refresh_failures_reopen_and_ack':1,
        'whole_fragment_reinstall_keeps_confirmation_token_and_v3_nonce':1,
        'whole_fragment_reinstall_game_room_callbacks_no_recursion':1,
        'wrong_or_legacy_token_cannot_unlock':1,'unknown_same_token_retry':1,
        'leave_unknown_cancel_tombstone':1,
        'original_lobby_button_executed':1,'tooltips_rebound':3,
        'batch_feeding_lobby_and_room':1,'batch_effective_all_and_same_token_retry':1,
        'native_game_widgets_executed':0,'real_player_database_used':0}
'''
    output = args.output/'native-results.txt'
    script += 'file(%s,"w").write(repr(result))\nprint "PASS retail pet window callbacks"\n' % native_path(output)
    script_path = args.output/'callbacks-python23.py'
    script_path.write_text(script, encoding='ascii', newline='\n')
    powershell = Path(r'C:\Windows\SysWOW64\WindowsPowerShell\v1.0\powershell.exe')
    command = [str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
               str(root/'scripts/run-python23.ps1'), '-PythonDll', str(args.python_dll.resolve()),
               '-ScriptFile', str(script_path.resolve())]
    run = subprocess.run(command, check=True)
    result = ast.literal_eval(output.read_text(encoding='ascii'))
    inputs = [args.python_dll, args.ui_directory/'uiMain.pyc', args.ui_directory/'uiSelRoom.pyc',
              ui/'room_pet_fragment.py', ui/'pet_declarations_fragment.py']+candidate_inputs
    result.update(command=command, exit_code=run.returncode,
                  inputs=[{'path':str(p.resolve()), 'sha256':hashlib.sha256(p.read_bytes()).hexdigest()}
                          for p in inputs])
    (args.output/'result.json').write_text(json.dumps(result, ensure_ascii=False, indent=2)+'\n',
                                         encoding='utf-8')
    print(json.dumps(result, ensure_ascii=True))


if __name__ == '__main__':
    main()

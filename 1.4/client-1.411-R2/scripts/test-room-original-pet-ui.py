"""Exercise shared retail pet-window routing without a game or player database."""
import argparse
import builtins
import sys
from pathlib import Path
from types import SimpleNamespace
import unittest


FRAGMENT = Path(__file__).with_name('feature-ui') / 'room_pet_fragment.py'


class LegacyDict(dict):
    def has_key(self, key):
        return key in self


class SharedPetTests(unittest.TestCase):
    def setUp(self):
        self.state = SimpleNamespace(screen='room', room=73, editable=True)
        self.calls, self.visible, self.enabled = [], {}, {}
        self.saved_bridge = {
            key: getattr(builtins, key, None)
            for key in ('qqtRoomPetContext', 'qqtReceiveRoomPetResult', 'qqtShowRoomPetEntry',
                        'qqtRoomPetOperations', 'qqtPumpRoomPetOperation')
        }
        if hasattr(builtins, 'qqtRoomPetOperations'): del builtins.qqtRoomPetOperations
        self.old_native = sys.modules.get('qqtfeatures')
        self.native = SimpleNamespace(room_pet_operation_ready=lambda: 1)
        sys.modules['qqtfeatures'] = self.native
        self.clock = SimpleNamespace(value=1700000000.0)
        builtins.qqtRoomPetContext = lambda: (self.state.room, self.state.editable)

        def show(path, value):
            self.visible[path] = bool(value)
            self.calls.append(('show', path, value))

        common = {
            'calls': self.calls, 'uiPetPan': 'UI.selRoom.petPan',
            'Win_ShowWidget': show,
            'Win_EnableWidget': lambda p, v: self.enabled.__setitem__(p, bool(v)),
            'RequestPetsInfo': lambda: self.calls.append(('request',)),
            'GetLocalUin': lambda: self.ns['uin'],
            'long': int,
            'qqtSendFeatureCommand': lambda room, cmd, owner: self.calls.append(('control', room, cmd, owner)) or 1,
            'Win_GetCurScreen': lambda: self.state.screen,
            'ui_setCapture': lambda p: self.calls.append(('capture', p)),
            'PlaySound': lambda *a: self.calls.append(('sound',)),
            'soundUI': 1,
            'FreePet': lambda pet: self.calls.append(('free', pet)),
            'ChangePetName': lambda pet, name: self.calls.append(('rename', pet, name)),
            'Win_ShowMsgBox': lambda *args: self.calls.append(('notice',) + args),
        }
        self.data = dict(common)
        self.data.update(curPetId=501, curPetState=2, curUseItem=0,
                         petItemPos=0, getMyIdx2=lambda: 0,
                         petItemList=[SimpleNamespace(m_nItemID=27001, m_iNumOfItem=2)])
        exec("""
def denit():
    Win_ShowWidget(uiPetPan, 0)
    Win_ShowWidget(uiPetPan + '.foodDlg', 0)
def UpdatePetInfo():
    calls.append(('update', uiPetPan))
    for key in ('adoptPetBtn','freePetBtn','changeNameBtn','nameEdit','petStateBtn'):
        Win_EnableWidget(uiPetPan + '.' + key, 1)
    return True
def UpdatePetItemUi():
    calls.append(('items', uiPetPan))
def TakePet(pet): calls.append(('take',pet))
def StopTakePet(pet): calls.append(('stop',pet))
def RaisePet(item,pet): calls.append(('raise',item,pet))
def itemClick():
    global curUseItem
    curUseItem = petItemList[petItemPos + getMyIdx2()].m_nItemID
    calls.append(('confirmation',curUseItem,curPetId))
""", self.data)
        row = type('petItem0', (), {'OnRClick': self.data['itemClick'],
                                   'tipwidget': 'UI.selRoom.petPan.description',
                                   'rect': (8, 8, 40, 40), 'bkimage': 'original-item.img'})
        row1 = type('petItem1', (row,), {'rect': (48, 8, 40, 40)})
        food = type('foodDlg', (), {
            'children': type('FoodChildren', (), {'petItem0': row, 'petItem1': row1}),
            'bkimage': 'object/ui/pet/dlg_food.img', 'rect': (1, 280, 250, 217)})
        skill = type('skill0', (), {'tipwidget': 'UI.selRoom.petPan.description'})
        skills = type('baseSkillDlg', (), {
            'children': type('SkillChildren', (), {'skill0': skill}),
            'bkimage': 'object/ui/pet/dlg_baseskill.img', 'rect': (244, -2, 108, 100)})
        self.panel = type('petPan', (), {
            'OnDenit': self.data['denit'], 'visible': 0, 'darkBG': 1,
            'rect': (80, 100, 353, 530), 'bkimage': 'object/ui/pet/dlg_pet.img',
            'children': type('PetChildren', (), {'foodDlg': food, 'baseSkillDlg': skills,
                'freePetBtn': type('FreeBtn', (), {'OnClick': lambda this: self.calls.append(('free-confirm',))}),
                'adoptPetBtn': type('AdoptBtn', (), {'OnClick': lambda this: self.calls.append(('adopt-shop',))})})})
        self.lobby = dict(common)
        exec("""
def click(this):
    calls.append(('original-button',this))
    if Win_GetCurScreen() == 'selRoom':
        RequestPetsInfo()
        UpdatePetInfo()
        Win_ShowWidget(uiPetPan, 1)
        ui_setCapture(uiPetPan)
def message(handle,ok):
    calls.append(('original-message',handle,ok))
def lobbyDenit(): calls.append(('lobby-denit',))
def roomDenit(): calls.append(('room-denit',))
""", self.lobby)
        self.lobby['UpdatePetInfo'] = self.data['UpdatePetInfo']
        self.original_button = self.lobby['click']
        button = type('PetBtn', (), {'OnClick': self.original_button, 'rect': (506, 1, 84, 31), 'bkimage': 'original-pet-button.img'})
        sel = type('selRoom', (), {
            'children': type('LobbyChildren', (), {'petPan': self.panel}),
            'OnDenit': self.lobby['lobbyDenit']})
        room = type('room', (), {'OnDenit': self.lobby['roomDenit']})
        guide = type('guideBar', (), {'children': type('GuideChildren', (), {'PetBtn': button})})
        sysbox = type('SysMsgbox', (), {'rect': (216, 137, 368, 326),
            'bkimage': 'object/ui/common/dlg_msgBox.img',
            'children': type('MsgChildren', (), {
                'textlabel': type('Text', (), {'rect': (40,82,280,130)}),
                'yesbtn': type('Yes', (), {'rect': (100,280,65,31)}),
                'nobtn': type('No', (), {'rect': (225,280,65,31)})})})
        ui = type('UI', (), {'children': type('RootChildren', (), {
            'selRoom': sel, 'room': room, 'guideBar': guide, 'SysMsgbox': sysbox})})
        self.ns = dict(common)
        self.ns.update(UI=ui, uin=1000001, bC2CDealShow=0,
                       TDlg=type('TDlg', (), {}), TButton=type('TButton', (), {}),
                       TLabel=type('TLabel', (), {}),
                       ui_OnMsgBoxResult=self.lobby['message'],
                       Win_IsVisible=lambda p: self.visible.get(p, False),
                       Win_Timer=lambda *a: self.calls.append(('timer',) + a),
                       CloseC2CDealDlg=lambda *a: self.calls.append(('close-trade',)),
                       TakePet=self.data['TakePet'], StopTakePet=self.data['StopTakePet'],
                       RaisePet=self.data['RaisePet'],
                       itemList=LegacyDict({27001: ('skill', 1), 23001: ('food', 1),
                                            25915: ('petcard', 1)}))
        self.ui, self.button = ui, button
        exec(compile(FRAGMENT.read_text(encoding='utf-8'), str(FRAGMENT), 'exec'), self.ns)
        self.ns['qqtRoomPetTime'] = SimpleNamespace(time=lambda: self.clock.value)

    def tearDown(self):
        if self.old_native is None: sys.modules.pop('qqtfeatures', None)
        else: sys.modules['qqtfeatures'] = self.old_native
        for key, value in self.saved_bridge.items():
            if value is None:
                if hasattr(builtins, key): delattr(builtins, key)
            else:
                setattr(builtins, key, value)

    def open(self):
        self.button.OnClick('UI.guideBar.PetBtn')

    def item_click(self):
        self.panel.children.foodDlg.children.petItem0.OnRClick()

    def mutations(self):
        return [c for c in self.calls if c[0] in ('take', 'stop', 'raise')]

    def operation(self):
        return self.ns['qqtRoomPetOperation']()

    def receipt(self, state='0', **change):
        op = dict(self.operation())
        op.update(change)
        message = 'QQT_ROOM_PET|2|%d|%d|%s|%d|%d|%d|%s' % (
            op['uin'],op['room'],op['token'],op['event'],op['pet'],op['item'],state)
        self.ns['qqtReceiveRoomPetResult'](message)

    def advance(self, seconds=4):
        self.clock.value += seconds
        self.ns['qqtPumpRoomPetOperation']()

    def test_single_original_template_and_no_second_home(self):
        self.assertIs(getattr(self.ui.children, 'petPan', None), self.panel)
        self.assertIs(self.ui.children.selRoom.children.petPan, self.panel)
        self.assertFalse(hasattr(self.ui.children, 'qqtRoomPets'))
        self.assertNotIn('QQTRoomPetsDialog', self.ns)
        self.assertEqual((self.panel.bkimage, self.panel.rect),
                         ('object/ui/pet/dlg_pet.img', (80, 100, 353, 530)))
        self.assertEqual(self.panel.children.foodDlg.bkimage, 'object/ui/pet/dlg_food.img')

    def test_tooltips_and_separate_callback_namespaces_follow_same_window(self):
        self.assertEqual(self.data['uiPetPan'], 'UI.petPan')
        self.assertEqual(self.lobby['uiPetPan'], 'UI.petPan')
        self.assertEqual(self.panel.children.foodDlg.children.petItem1.tipwidget,
                         'UI.petPan.description')
        self.assertEqual(self.panel.children.baseSkillDlg.children.skill0.tipwidget,
                         'UI.petPan.description')

    def test_room_opens_original_once_without_leaving_or_changing_screen(self):
        self.open()
        self.open()
        self.assertEqual(self.state.screen, 'room')
        self.assertEqual(self.state.room, 73)
        self.assertEqual(self.calls.count(('request',)), 1)
        self.assertIn(('update', 'UI.petPan'), self.calls)
        self.assertIn(('capture', 'UI.petPan'), self.calls)
        self.assertTrue(self.visible['UI.petPan'])
        self.assertFalse(any(c[0] == 'original-button' for c in self.calls))

    def test_room_entry_is_outside_disabled_toolbar_and_uses_same_art(self):
        entry = self.ui.children.qqtRoomPetEntry
        self.assertTrue(issubclass(entry, self.button))
        self.assertEqual(entry.rect, self.button.rect)
        self.assertEqual(entry.bkimage, self.button.bkimage)
        self.enabled['UI.guideBar'] = False
        self.ns['qqtShowRoomPetEntry']()
        self.assertTrue(self.visible['UI.qqtRoomPetEntry'])
        entry.OnClick('UI.qqtRoomPetEntry')
        self.assertTrue(self.visible['UI.petPan'])
        self.assertFalse(self.enabled['UI.guideBar'])
        self.ns['qqtRoomPetsClose']()
        self.assertFalse(self.visible['UI.qqtRoomPetEntry'])
        self.state.screen = 'selRoom'
        self.ns['qqtShowRoomPetEntry']()
        self.assertFalse(self.visible['UI.qqtRoomPetEntry'])

    def test_lobby_keeps_original_button_and_native_operations(self):
        self.state.screen = 'selRoom'
        self.open()
        self.assertIn(('original-button', 'UI.guideBar.PetBtn'), self.calls)
        self.assertIn(('capture', 'UI.petPan'), self.calls)
        self.ns['RaisePet'](23001, 501)
        self.assertEqual(self.mutations(), [('raise', 23001, 501)])

    def test_lobby_entry_overlay_dispatches_original_lobby_button(self):
        self.state.screen = 'selRoom'
        self.ui.children.qqtRoomPetEntry.OnClick('UI.qqtRoomPetEntry')
        self.assertTrue(self.visible['UI.petPan'])
        self.assertIn(('capture', 'UI.petPan'), self.calls)

    def test_stale_room_timer_does_not_close_lobby_pet_home(self):
        self.open()
        self.state.screen = 'selRoom'
        self.ns['qqtRoomPetsClose']()
        self.visible['UI.petPan'] = False
        self.open()
        self.panel.OnTimer('UI.petPan')
        self.assertTrue(self.visible['UI.petPan'])
        self.ns['RaisePet'](23001, 501)
        self.assertEqual(self.mutations(), [('raise', 23001, 501)])

    def test_missing_room_context_does_not_request_or_open(self):
        self.state.room = 0
        self.open()
        self.assertNotIn(('request',), self.calls)
        self.assertFalse(self.visible.get('UI.petPan', False))

    def test_ready_opens_single_centered_confirm_notice_and_no_pet_request(self):
        self.state.editable = False
        self.open()
        self.assertFalse(self.visible.get('UI.petPan', False))
        self.assertNotIn(('request',), self.calls)
        notice = self.ui.children.qqtRoomPetReadyNotice
        self.assertFalse(hasattr(notice.children, 'nobtn'))
        self.assertEqual(notice.children.yesbtn.rect, (162,280,44,32))
        self.assertEqual(notice.children.yesbtn.bkimage, 'object/ui/common/btn_confirm.img')
        self.assertIn(('notice', '玩家未准备状态下可以打开宠物之家', '温馨提示', 0,
                       'UI.qqtRoomPetReadyNotice', 0), self.calls)
        notice.OnMsgBoxOk(0)
        self.assertFalse(self.visible.get('UI.qqtRoomPetReadyNotice', False))
        self.state.editable = True
        self.open()
        self.assertTrue(self.visible['UI.petPan'])

    def test_unready_all_actions_enabled_and_rename_release_adoption_guarded(self):
        self.open()
        for name in ('adoptPetBtn','freePetBtn','changeNameBtn','nameEdit'):
            self.assertTrue(self.enabled['UI.petPan.'+name])
        self.panel.children.adoptPetBtn.OnClick(None)
        self.assertTrue(self.visible['UI.petPan.foodDlg'])
        self.assertNotIn(('adopt-shop',), self.calls)
        self.ns['ChangePetName'](501,'新名字')
        self.assertIn(('rename',501,'新名字'),self.calls)
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|5|501|0|0')
        self.panel.children.freePetBtn.OnClick(None)
        self.data['curPetId']=999
        self.ns['ui_OnMsgBoxResult'](-9,1)
        self.assertIn(('free',501),self.calls)
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|4|501|0|0')
        self.state.editable = False
        self.panel.OnTimer(None)
        self.assertFalse(self.visible['UI.petPan'])

    def test_one_in_flight_requires_matching_server_result(self):
        self.open()
        self.ns['TakePet'](501)
        self.ns['StopTakePet'](501)
        self.assertEqual(self.mutations(), [('take', 501)])
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|2|999|0|0')
        self.ns['StopTakePet'](501)
        self.assertEqual(len(self.mutations()), 1)
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|2|501|0|0')
        self.ns['StopTakePet'](501)
        self.assertEqual(self.mutations(), [('take', 501), ('stop', 501)])
        self.assertIn(('items', 'UI.petPan'), self.calls)

    def test_carry_unlocks_only_after_matching_authoritative_cache_change(self):
        cached = SimpleNamespace(m_wPetState=2)
        self.data['GetPetBaseInfo'] = lambda pet: cached
        self.open()
        self.ns['TakePet'](501)
        self.panel.OnTimer(None)
        self.assertIsNotNone(self.ns['qqtRoomPetPending'])
        self.assertFalse(self.enabled['UI.petPan.petStateBtn'])
        cached.m_wPetState = 1
        self.data['curPetId'] = 999
        self.panel.OnTimer(None)
        self.assertIsNone(self.ns['qqtRoomPetPending'])
        self.assertEqual(self.data['curPetId'], 501)
        self.assertTrue(self.enabled['UI.petPan.petStateBtn'])
        self.ns['StopTakePet'](501)
        cached.m_wPetState = 2
        self.panel.OnTimer(None)
        self.assertIsNone(self.ns['qqtRoomPetPending'])
        self.assertEqual(self.mutations(), [('take', 501), ('stop', 501)])

    def test_unchanged_carry_cache_is_not_a_new_completion(self):
        self.data['GetPetBaseInfo'] = lambda pet: SimpleNamespace(m_wPetState=1)
        self.open()
        self.ns['TakePet'](501)
        self.panel.OnTimer(None)
        self.assertIsNotNone(self.ns['qqtRoomPetPending'])

    def test_carry_cache_from_another_room_does_not_unlock(self):
        cached = SimpleNamespace(m_wPetState=2)
        self.data['GetPetBaseInfo'] = lambda pet: cached
        self.open()
        self.ns['TakePet'](501)
        cached.m_wPetState = 1
        self.state.room = 74
        self.ns['qqtRoomPetReconcileCarry']()
        self.assertIsNotNone(self.ns['qqtRoomPetPending'])

    def test_cache_reconciliation_does_not_complete_item_consumption(self):
        self.data['GetPetBaseInfo'] = lambda pet: SimpleNamespace(m_wPetState=1)
        self.open()
        self.ns['RaisePet'](23001, 501)
        self.panel.OnTimer(None)
        self.assertIsNotNone(self.operation())
        self.assertEqual(self.mutations(), [])

    def test_feed_skill_then_carry_complete_through_native_queue_without_lobby(self):
        self.open()
        queue = []
        bridge = {'qqtNativeFeatures': SimpleNamespace(adventure_notice=lambda: queue.pop(0) if queue else ''),
                  'qqtAdventureNoticeBuiltins': builtins}
        source = (FRAGMENT.parent / 'adventure_progress_fragment.py').read_text('utf-8')
        start = source.index('def qqtDrainAdventureNotices():')
        end = source.index('\ndef ', start + 4)
        exec(source[start:end], bridge)
        old = getattr(builtins, 'qqtDrainAdventureNotices', None)
        builtins.qqtDrainAdventureNotices = bridge['qqtDrainAdventureNotices']
        try:
            for item, event in ((23001,1),(27001,6),(23001,1),(27001,6)):
                self.ns['RaisePet'](item, 501)
                self.assertFalse(self.enabled['UI.petPan.petStateBtn'])
                token = self.operation()['token']
                # A result from a different room cannot release this operation.
                queue.append('QQT_ROOM_PET|2|1000001|74|%s|%d|501|%d|0' % (token,event,item))
                self.panel.OnTimer(None)
                self.assertIsNotNone(self.operation())
                queue.append('QQT_ROOM_PET|2|1000001|73|%s|%d|501|%d|0' % (token,event,item))
                self.panel.OnTimer(None)
                self.assertIsNone(self.operation())
                self.assertTrue(self.enabled['UI.petPan.petStateBtn'])
                self.assertTrue(self.enabled['UI.petPan.foodDlg.petItem0'])
            self.ns['TakePet'](501)
            self.assertEqual(self.mutations()[-1],('take',501))
        finally:
            if old is None: del builtins.qqtDrainAdventureNotices
            else: builtins.qqtDrainAdventureNotices=old

    def test_original_confirmation_freezes_pet_item_and_room(self):
        self.open()
        self.item_click()
        self.ns['TakePet'](501)
        self.assertEqual(self.mutations(), [])
        self.data['curPetId'] = 999
        self.data['curUseItem'] = 23001
        self.ns['ui_OnMsgBoxResult'](-8, 1)
        self.assertEqual(self.mutations(), [])
        self.assertEqual((self.operation()['event'],self.operation()['pet'],self.operation()['item']), (6,501,27001))
        self.assertTrue([c for c in self.calls if c[0]=='control'][-1][2].endswith(' 73 6 501 27001'))
        self.assertIn(('confirmation', 27001, 501), self.calls)

    def test_confirmation_cancel_sends_nothing(self):
        self.open()
        self.item_click()
        self.ns['ui_OnMsgBoxResult'](-8, 0)
        self.assertEqual(self.mutations(), [])

    def test_room_change_discards_old_confirmation(self):
        self.open()
        self.item_click()
        self.state.room = 74
        self.panel.OnTimer(None)
        self.ns['ui_OnMsgBoxResult'](-8, 1)
        self.assertEqual(self.mutations(), [])
        self.assertFalse(self.visible['UI.petPan'])

    def test_closed_room_confirmation_never_falls_through_to_lobby(self):
        self.open()
        self.item_click()
        self.ui.children.room.OnDenit()
        self.state.screen = 'selRoom'
        self.ns['ui_OnMsgBoxResult'](-8, 1)
        self.assertEqual(self.mutations(), [])
        self.assertNotIn(('original-message', -8, 1), self.calls)

    def test_close_reopen_does_not_bypass_pending_operation(self):
        self.open()
        self.ns['TakePet'](501)
        self.panel.OnDenit()
        self.open()
        self.ns['TakePet'](501)
        self.assertEqual(self.mutations(), [('take', 501)])

    def test_post_commit_refresh_failure_queries_without_reconsume_and_recovers(self):
        self.open()
        self.ns['RaisePet'](23001, 501)
        token = self.operation()['token']
        self.receipt('2')
        self.panel.OnDenit()
        self.open()
        self.ns['RaisePet'](23001, 501)
        self.advance()
        self.assertEqual(self.mutations(), [])
        self.assertEqual(self.calls[-1][2], '/qqt room-pet-sync status ' + token)
        self.receipt('0')
        self.assertIsNone(self.operation())
        self.ns['RaisePet'](23001, 501)
        self.assertNotEqual(self.operation()['token'], token)
        self.assertFalse(self.ns['qqtRoomPetNeedsReopen'])

    def test_three_consumptions_have_distinct_tokens_and_no_native_raise(self):
        self.open()
        tokens=[]
        for event,item,pet in ((1,23001,501),(6,27001,501),(7,25915,0)):
            self.ns['RaisePet'](item,pet)
            op=self.operation()
            self.assertEqual((op['event'],op['item'],op['pet']),(event,item,pet))
            self.assertEqual(len(op['token']),32)
            self.assertFalse(op['token'].strip('0123456789abcdef'))
            tokens.append(op['token'])
            self.receipt()
            self.assertTrue(self.enabled['UI.petPan.foodDlg.petItem0'])
        self.assertEqual(len(set(tokens)),3)
        self.assertEqual(self.mutations(),[])

    def test_legacy_wrong_token_owner_room_and_item_do_not_unlock(self):
        self.open()
        self.ns['RaisePet'](23001,501)
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|1|501|23001|0')
        for change in ({'token':'f'*32},{'uin':1000002},{'room':74},{'pet':999},{'item':27001}):
            self.receipt('0',**change)
            self.assertIsNotNone(self.operation())
        self.receipt('bad')
        self.assertIsNotNone(self.operation())
        self.receipt('1')
        self.assertIsNone(self.operation())
        self.ns['RaisePet'](23001,501)
        self.assertIsNotNone(self.operation())

    def test_lost_reply_uses_status_not_a_new_native_operation(self):
        self.open()
        self.ns['RaisePet'](23001,501)
        op=dict(self.operation())
        for unused in range(4): self.advance()
        commands=[c[2] for c in self.calls if c[0]=='control']
        self.assertEqual(len([c for c in commands if ' use ' in c]),1)
        self.assertEqual(commands[-1],'/qqt room-pet-sync status '+op['token'])
        self.receipt('0')
        self.ns['RaisePet'](23001,501)
        new=self.operation()['token']
        self.receipt('0',**op)
        self.assertEqual(self.operation()['token'],new)

    def test_unknown_retries_same_token_and_args_then_completes(self):
        self.open()
        self.ns['RaisePet'](23001,501)
        first=[c for c in self.calls if c[0]=='control'][-1]
        self.receipt('unknown',room=0,event=0,pet=0,item=0)
        self.advance()
        self.assertEqual([c for c in self.calls if c[0]=='control'][-1],first)
        self.receipt('0')
        self.assertIsNone(self.operation())

    def test_leave_unknown_cancels_original_token_and_lobby_cannot_reconsume(self):
        self.open()
        self.ns['RaisePet'](23001,501)
        token=self.operation()['token']
        self.state.screen='selRoom'
        self.ns['RaisePet'](23001,501)
        self.assertEqual(self.mutations(),[])
        self.receipt('unknown',room=0,event=0,pet=0,item=0)
        self.advance()
        self.assertEqual([c for c in self.calls if c[0]=='control'][-1],
                         ('control',False,'/qqt room-pet-sync cancel '+token+' 73 1 501 23001',1000001))
        self.state.screen='room'
        self.receipt('unknown',room=0,event=0,pet=0,item=0)
        self.advance()
        self.assertIn(' cancel ',[c for c in self.calls if c[0]=='control'][-1][2])
        self.receipt('1')
        self.assertIsNone(self.operation())

    def test_close_and_shared_source_reload_preserve_operation(self):
        self.open()
        self.ns['RaisePet'](23001,501)
        operation=self.operation()
        self.panel.OnDenit()
        self.open()
        self.assertIs(self.operation(),operation)
        self.ns['RaisePet'](23001,501)
        self.assertEqual(len([c for c in self.calls if c[0]=='control' and ' use ' in c[2]]),1)
        # Reloading just the state definitions uses the existing builtins map.
        source=FRAGMENT.read_text('utf-8')
        a=source.index("if not hasattr(qqtPetBuiltins, 'qqtRoomPetOperations'):")
        b=source.index('\ndef qqtRoomPetOperation():',a)
        exec(source[a:b],self.ns)
        self.assertIs(self.operation(),operation)
        self.receipt('0')
        self.assertTrue(self.enabled['UI.petPan.foodDlg.petItem0'])

    def test_account_change_keeps_old_receipt_scoped_and_safe(self):
        self.open()
        self.ns['RaisePet'](23001,501)
        old=dict(self.operation())
        self.ns['uin']=1000002
        self.panel.OnTimer(None)
        self.open()
        self.ns['RaisePet'](27001,501)
        current=self.operation()['token']
        self.receipt('0',**old)
        self.assertEqual(self.operation()['token'],current)
        self.receipt('0')
        self.ns['uin']=1000001
        self.assertEqual(self.operation()['token'],old['token'])

    def test_missing_paired_native_refuses_without_pending_or_native_fallback(self):
        self.open()
        del self.native.room_pet_operation_ready
        self.ns['RaisePet'](23001,501)
        self.assertIsNone(self.operation())
        self.assertEqual(self.mutations(),[])
        self.assertTrue(self.enabled['UI.petPan.foodDlg.petItem0'])
        self.assertTrue([c for c in self.calls if c[0]=='notice'])

    def test_account_change_closes_and_does_not_consume_old_reply(self):
        self.open()
        self.ns['TakePet'](501)
        self.ns['uin'] = 1000002
        self.panel.OnTimer(None)
        self.assertFalse(self.visible['UI.petPan'])
        self.open()
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|2|501|0|0')
        self.assertIsNone(self.ns['qqtRoomPetPending'])
        self.ns['TakePet'](501)
        self.assertEqual(len(self.mutations()), 2)

    def test_scene_cleanup_preserves_original_callbacks(self):
        self.open()
        self.visible['UI.petPan.foodDlg'] = True
        self.ui.children.room.OnDenit()
        self.assertIn(('room-denit',), self.calls)
        self.assertFalse(self.visible['UI.petPan'])
        self.assertFalse(self.visible['UI.petPan.foodDlg'])
        self.assertIn(('timer', 'UI.petPan', 0), self.calls)
        self.ui.children.selRoom.OnDenit()
        self.assertIn(('lobby-denit',), self.calls)

    def refresh_receipt(self, state='0', **change):
        refresh = self.ns['qqtRoomPetRefresh']
        owner,room,event,pet,item=refresh['pending']
        values=dict(owner=owner,room=room,event=event,pet=pet,item=item,token=refresh['token'],state=state)
        values.update(change)
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|3|%(owner)d|%(room)d|%(token)s|%(event)d|%(pet)d|%(item)d|%(state)s' % values)

    def test_committed_legacy_refresh_failure_reopens_and_all_actions_recover(self):
        self.open()
        for event,name,args in ((2,'TakePet',(501,)),(3,'StopTakePet',(501,)),(4,'FreePet',(501,)),(5,'ChangePetName',(501,'new'))):
            self.ns[name](*args)
            pending=self.ns['qqtRoomPetPending']
            self.assertIsNotNone(pending)
            self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|%d|501|0|2' % event)
            token=self.ns['qqtRoomPetRefresh']['token']
            self.panel.OnDenit();self.open()
            self.assertEqual(self.ns['qqtRoomPetPending'],pending)
            self.advance()
            self.assertEqual([c for c in self.calls if c[0]=='control'][-1][2],
                '/qqt room-pet-sync refresh %s 73 %d 501' % (token,event))
            for change in ({'token':'f'*32},{'owner':1000002},{'room':74},{'event':1},{'pet':999},{'item':23001}):
                self.refresh_receipt(**change)
                self.assertIsNotNone(self.ns['qqtRoomPetPending'])
            self.refresh_receipt('2')
            self.assertTrue(self.ns['qqtRoomPetNeedsReopen'])
            self.refresh_receipt()
            self.assertIsNone(self.ns['qqtRoomPetPending'])
            self.assertFalse(self.ns['qqtRoomPetNeedsReopen'])
            self.assertTrue(self.enabled['UI.petPan.foodDlg.petItem0'])
        self.ns['RaisePet'](23001,501);self.receipt()
        self.ns['RaisePet'](27001,501);self.receipt()
        self.assertIsNone(self.operation())
        self.assertFalse(any(c[0]=='raise' for c in self.calls))

    def test_old_refresh_ack_and_changed_context_cannot_unlock_later_operation(self):
        self.open()
        self.ns['TakePet'](501)
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|2|501|0|2')
        old=self.ns['qqtRoomPetRefresh']['token']
        self.state.room=74
        self.refresh_receipt()
        self.assertIsNotNone(self.ns['qqtRoomPetPending'])
        self.ns['uin']=1000002
        self.refresh_receipt()
        self.assertIsNotNone(self.ns['qqtRoomPetPending'])
        self.ns['uin']=1000001;self.state.room=73
        self.refresh_receipt()
        self.ns['StopTakePet'](501)
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|3|501|0|2')
        self.refresh_receipt(token=old)
        self.assertIsNotNone(self.ns['qqtRoomPetPending'])
        self.refresh_receipt()
        self.assertIsNone(self.ns['qqtRoomPetPending'])

    def test_unconfirmed_legacy_action_never_times_out_or_resends(self):
        self.open();self.ns['TakePet'](501)
        for result in (-1,3,9):
            self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|2|501|0|%d' % result)
            self.assertIsNotNone(self.ns['qqtRoomPetPending'])
        self.panel.OnDenit();self.open()
        for unused in range(10):self.advance(30)
        self.assertIsNotNone(self.ns['qqtRoomPetPending'])
        self.assertIsNone(self.ns['qqtRoomPetRefresh'])
        self.assertEqual(self.mutations(),[('take',501)])
        self.assertFalse([c for c in self.calls if c[0]=='control'])

    def reload_complete_pet_fragment(self):
        # Actual uiSelRoom composition re-executes the whole adapter in the
        # same uiMain dictionary, not just the builtin token-state block.
        clock = self.ns['qqtRoomPetTime']
        exec(compile(FRAGMENT.read_text('utf-8'), str(FRAGMENT), 'exec'), self.ns)
        self.ns['qqtRoomPetTime'] = clock

    def test_whole_reinstall_retains_token_and_calls_originals_once(self):
        self.open()
        self.ns['RaisePet'](23001,501)
        operation=self.operation()
        for unused in range(2):
            self.reload_complete_pet_fragment()
            self.assertIs(self.operation(),operation)
        self.panel.OnDenit();self.open()
        self.receipt();self.assertIsNone(self.operation())
        self.ns['TakePet'](501)
        self.assertEqual(self.mutations(),[('take',501)])
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|2|501|0|0')
        self.ns['ui_OnMsgBoxResult'](-11,1)
        self.assertEqual(self.calls.count(('original-message',-11,1)),1)

    def test_whole_reinstall_retains_v3_refresh_nonce_and_pending(self):
        self.open();self.ns['TakePet'](501)
        self.ns['qqtReceiveRoomPetResult']('QQT_ROOM_PET|1000001|73|2|501|0|2')
        pending=self.ns['qqtRoomPetPending'];refresh=self.ns['qqtRoomPetRefresh']
        for unused in range(2):
            self.reload_complete_pet_fragment()
            self.assertIs(self.ns['qqtRoomPetPending'],pending)
            self.assertIs(self.ns['qqtRoomPetRefresh'],refresh)
            self.assertTrue(self.ns['qqtRoomPetNeedsReopen'])
        self.panel.OnDenit();self.open();self.advance()
        self.refresh_receipt(token='f'*32)
        self.assertIs(self.ns['qqtRoomPetPending'],pending)
        self.refresh_receipt();self.assertIsNone(self.ns['qqtRoomPetPending'])
        self.ns['StopTakePet'](501)
        self.assertEqual(self.mutations(),[('take',501),('stop',501)])

    def test_whole_reinstall_preserves_unanswered_confirmation(self):
        self.open()
        self.panel.children.foodDlg.children.petItem0.OnRClick()
        confirmed=self.ns['qqtRoomPetConfirm']
        self.assertIsNotNone(confirmed)
        self.reload_complete_pet_fragment();self.reload_complete_pet_fragment()
        self.assertIs(self.ns['qqtRoomPetConfirm'],confirmed)
        self.ns['ui_OnMsgBoxResult'](-8,1)
        self.assertIsNotNone(self.operation())
        self.assertEqual(self.mutations(),[])
        self.receipt();self.ns['RaisePet'](23001,501);self.receipt()
        self.assertIsNone(self.operation())

    def test_idle_timer_never_polls_network_or_mutates(self):
        self.open()
        for _ in range(24): self.panel.OnTimer(None)
        self.assertEqual(self.calls.count(('request',)), 1)
        self.assertEqual(self.mutations(), [])

    def test_unrelated_message_boxes_keep_original_routing(self):
        self.ns['ui_OnMsgBoxResult'](-11, 1)
        self.assertIn(('original-message', -11, 1), self.calls)

    def test_room_cleanup_waits_for_late_room_declaration(self):
        children = self.ns['UI'].children
        del children.room
        self.ns['qqtPetBoundRoom'] = None
        self.ns['qqtBindRoomPetCleanup']()
        self.assertIsNone(self.ns['qqtPetBoundRoom'])
        original = lambda: self.calls.append(('late-room-denit',))
        children.room = type('LateRoom', (), {'OnDenit': original})
        self.ns['qqtBindRoomPetCleanup']()
        self.ns['qqtBindRoomPetCleanup']()
        self.assertIs(self.ns['qqtPetOriginalRoomDenit'], original)
        children.room.__dict__['OnDenit']()
        self.assertEqual(self.calls.count(('late-room-denit',)), 1)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__, add_help=False)
    parser.add_argument('--fragment', type=Path, default=FRAGMENT)
    options, remaining = parser.parse_known_args()
    FRAGMENT = options.fragment
    unittest.main(argv=[__file__] + remaining)

"""Exercise feature callbacks with a native-API double (not visual acceptance)."""
import pathlib
import unittest
from ui_command_test_support import install_feature_command_sender

class NativeClass(type):
    def __getattr__(cls, name):
        child = NativeClass(name, (object,), {})
        setattr(cls, name, child)
        return child

def namespace(module):
    calls, texts = [], {}
    def record(name):
        def call(*args):
            calls.append((name, args))
        return call
    ns = {name: NativeClass(name, (object,), {}) for name in
          ('TButton','TDlg','TLabel','TEdit','TStatic','UI_children_shop','UI_children_room','UI_children_game')}
    ns.update({name: record(name) for name in
               ('Win_ShowWidget','Win_EnableWidget','Win_SetText','Win_SetColorText','Win_SetFocus','PlaySound','ui_setCapture','RoomChat','SectionChat','SetWisperPlayer','useItem','setTeamColorUI','ui_NotifyRoomID','ui_NotifyShowRoomChatMsg','sc_drawBar')})
    ns.update(Win_GetText=lambda path: texts.get(path,''),
              Win_IsVisible=lambda path: texts.get(path, False),
              fetch_PlayerIdentityByUin=lambda _: 0, uin=1000001, isMaster=False, kickOutPlayerID=2,
              ShowKickoutDlg=record('native-kick-menu'),
              UserClickSeatInRoom=record('native-seat-click'),
              getUinbySeatID=lambda seat: 1000002,
              sc_getDeltaTick=lambda: 300,
              qqtUpdatePetCodexMessage=record('qqtUpdatePetCodexMessage'),
              Win_GetMyPath=lambda: 'UI.shop.item1',
              getCharIconName=record('native-char-icon-name'),
              GetAvatarForgeItem=lambda itemType: [],
              sectionRows={},
              GetItemInfoFromSec=lambda itemID: ns['sectionRows'].get(itemID),
              GetEnableTeamColors=lambda:[1,2],getMapTypeByID=lambda _: 'tank',
              mapID=1701,roomID=0,isMeReady=0,GameType=0,LootType=2,dt_center=1,dt_vcenter=2,dt_right=4,dt_left=8,
              itemList={i:('card',i,'道具'+str(i)) for i in (4052,4055,4058,4061,4062)})
    ns.update(long=int, GetLocalUin=lambda: ns['uin'], Win_GetCurScreen=lambda: 'room' if module=='uiRoom' else 'selRoom')
    ns['qqtNativeFeatures'] = install_feature_command_sender(ns,
        lambda room, command: calls.append(('feature', (room, command))) or 1)
    source=pathlib.Path(__file__).parent/'feature-ui'/(module+'.py')
    if module == 'uiShop':
        class ItemList:
            def __get(self, itemType, index):
                return type('ItemInfo', (), {'hasClient': 1})()
        ns['ItemList'] = ItemList
        ns['WareList'] = NativeClass('WareList', (object,), {'getCnt': record('native-ware-count')})
        ns['ui_updateAll'] = record('native-shop-update')
        ns['setItemSubType'] = record('native-shop-subtype')
        ns['setLRPosition'] = record('native-shop-position')
        ns['GetEnableItemInfo'] = lambda itemType, index: type('NativeItem', (), {'m_nItemID': index, 'm_iNumOfItem': 1, 'm_iAvailPeriod': -1})()
        ns['GetEnableItemCnt'] = lambda itemType: 1
        ns['UpdateMyItem'] = record('native-inventory-refresh')
        ns['UI_children_shop'].children.item1.OnClick = record('native-inventory-click')
        ns['UI_children_shop'].children.item1.OnRClick = record('native-inventory-right-click')
        ns['originalBalanceCallbacks'] = {}
        for name in ('sugarMoney', 'shopTicket'):
            callback = record('native-' + name + '-init')
            getattr(ns['UI_children_shop'].children, name).OnInit = callback
            ns['originalBalanceCallbacks'][name] = callback
    if module == 'uiRoom':
        ns['qqtUpdateTodayAdventureRoom'] = lambda: None
        ns['qqtUpdateDifficulty'] = lambda: None
        ns['UI_children_room'].children.kickOutDlg.children.kickOutBtn.OnClick = record('native-kick-click')
    if module in ('uiRoom', 'uiGame'):
        appearance_source = source.with_name('appearance_fragment.py')
        exec(compile(appearance_source.read_text(encoding='utf-8'), str(appearance_source), 'exec'), ns)
    exec(compile(source.read_text(encoding='utf-8'),str(source),'exec'),ns)
    if module == 'uiRoom':
        signup = source.with_name('room_signup_fragment.py')
        exec(compile(signup.read_text(encoding='utf-8'),str(signup),'exec'),ns)
        pet_state = source.with_name('room_pet_state_fragment.py')
        exec(compile(pet_state.read_text(encoding='utf-8'),str(pet_state),'exec'),ns)
    calls.clear()
    return ns,calls,texts

class FeatureTests(unittest.TestCase):
    def test_inventory_action_label_matches_use_without_discarding_cards(self):
        for item_id, command in ((30121, 'vip'), (30122, 'vip'),
                                  (4052, 'card'), (4055, 'card'), (4058, 'card'),
                                  (4061, 'card'), (4062, 'card')):
            ns, calls, texts = namespace('uiShop')
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            dialog = ns['UI_children_shop'].children.repairDlg
            dialog.OnSelfShow()
            self.assertIn(('Win_SetText', ('UI.shop.repairDlg.removeBtn', '使用')), calls)
            dialog.children.removeBtn.OnClick(None)
            self.assertIn(('feature', (0, '/qqt %s use %d' % (command, item_id))), calls)
            self.assertFalse(any(name == 'ui_setCapture' for name, _ in calls))

    def test_inventory_delete_requires_confirmation_and_keeps_selected_item(self):
        ns, calls, texts = namespace('uiShop')
        texts.update({'UI.shop.repairDlg.ID': '40001', 'UI.shop.repairDlg.title': '测试装备'})
        dialog = ns['UI_children_shop'].children.repairDlg
        dialog.OnSelfShow()
        self.assertIn(('Win_SetText', ('UI.shop.repairDlg.removeBtn', '删除')), calls)
        dialog.children.removeBtn.OnClick(None)
        self.assertIn(('ui_setCapture', ('UI.shop.qqtDiscard',)), calls)
        self.assertFalse(any(name == 'SectionChat' for name, _ in calls))
        ns['QQTDiscardDialog'].children.close.OnClick(None)
        ns['QQTDiscardDialog'].OnEscape()
        self.assertFalse(any(name == 'SectionChat' for name, _ in calls))
        texts['UI.shop.repairDlg.ID'] = '40002'
        texts['UI.shop.qqtDiscard.quantity'] = '0'
        ns['QQTDiscardDialog'].children.confirm.OnClick(None)
        self.assertFalse(any(name == 'SectionChat' for name, _ in calls))
        texts['UI.shop.qqtDiscard.quantity'] = '2'
        ns['QQTDiscardDialog'].children.confirm.OnClick(None)
        self.assertIn(('feature', (0, '/qqt discard 40001 2 confirm')), calls)

    def test_shop_balance_uses_text_without_replacing_update_callbacks(self):
        ns, calls, texts = namespace('uiShop')
        for name in ('sugarMoney', 'shopTicket'):
            widget = getattr(ns['UI_children_shop'].children, name)
            self.assertEqual(widget.type, 'LABEL')
            self.assertEqual(widget.bkimage, '')
            self.assertEqual(widget.textstyle, ns['dt_right'] | ns['dt_vcenter'])
            self.assertEqual(widget.drawcolor, (255, 255, 255, 255))
            self.assertIs(widget.OnInit, ns['originalBalanceCallbacks'][name])
        self.assertFalse(any(name == 'SectionChat' for name, args in calls))
        ticket = ns['UI_children_shop'].children.shopTicket
        self.assertEqual(ticket.rect, (679, 8, 110, 13))
        self.assertLessEqual(ticket.rect[0] + ticket.rect[2], 800)

    def test_kick_identity_matrix_uses_true_owner_and_no_purple_protection(self):
        identities = (0, 0x2000, 0x10000, 0x20000, 0x40000, 0x80000, 0x22000, 0x42000, 0x82000)
        for owner in (False, True):
            for actor in identities:
                for target in identities:
                    ns,calls,texts=namespace('uiRoom')
                    ns['isMaster'] = owner
                    ns['fetch_PlayerIdentityByUin'] = lambda account, a=actor, t=target: a if account == 1000001 else t
                    allowed = bool(actor & 0x40000 or (actor & 0x20000 and not target & 0x40000) or
                                   (not actor & 0x60000 and owner and not target & 0xe0000))
                    texts['UI.room.kickOutDlg'] = True
                    ns['ShowKickoutDlg'](2)
                    self.assertEqual(calls[-1], ('Win_EnableWidget', ('UI.room.kickOutDlg.kickOutBtn', allowed)))
                    ns['qqtKickoutClick'](None)
                    self.assertEqual([args for name,args in calls if name == 'feature'],
                        [(1, '/qqt staff-kick 1000002')] if allowed else [], (owner, actor, target))
                    self.assertFalse(any(name == 'RoomChat' for name,_ in calls))
                    self.assertFalse(any(name == 'native-kick-click' for name,_ in calls))
                    self.assertEqual(ns['isMaster'], owner)

    def test_eligible_seat_opens_real_dialog_and_other_actions_remain_native(self):
        ns,calls,texts=namespace('uiRoom')
        ns['isMaster'] = True
        ns['fetch_PlayerIdentityByUin'] = lambda account: 0 if account == 1000001 else 0x2000
        ns['UserClickSeatInRoom'](2, 0)
        self.assertIn(('native-kick-menu', (2,)), calls)
        self.assertNotIn(('native-seat-click', (2, 0)), calls)
        ns['UserClickSeatInRoom'](2, 1)
        self.assertIn(('native-seat-click', (2, 1)), calls)
        ns['getUinbySeatID'] = lambda seat: 0
        ns['UserClickSeatInRoom'](2, 0)
        self.assertIn(('native-seat-click', (2, 0)), calls)

    def test_kick_revalidates_identity_and_bound_seat_before_send(self):
        for change in ('occupant', 'identity', 'owner', 'closed'):
            ns,calls,texts=namespace('uiRoom')
            ns['isMaster'] = True
            texts['UI.room.kickOutDlg'] = True
            ns['ShowKickoutDlg'](2)
            if change == 'occupant': ns['getUinbySeatID'] = lambda seat: 1000003
            if change == 'identity': ns['fetch_PlayerIdentityByUin'] = lambda account: 0 if account == 1000001 else 0x80000
            if change == 'owner': ns['isMaster'] = False
            if change == 'closed': texts['UI.room.kickOutDlg'] = False
            ns['qqtKickoutClick'](None)
            self.assertFalse(any(name == 'RoomChat' for name,_ in calls), change)

    def test_staff_kick_menu_respects_modal_blockers_and_invalid_targets(self):
        for blocker in ('UI.playerInfoDlg', 'UI.SysMsgbox'):
            ns,calls,texts=namespace('uiRoom')
            ns['fetch_PlayerIdentityByUin'] = lambda _: 0x40000
            texts.update({'UI.room.kickOutDlg': True, blocker: True})
            ns['ShowKickoutDlg'](2)
            self.assertNotIn(('Win_EnableWidget', ('UI.room.kickOutDlg.kickOutBtn', 1)), calls)
        for target in (-1, 0, 1000001):
            ns,calls,_=namespace('uiRoom')
            ns['fetch_PlayerIdentityByUin'] = lambda _: 0x40000
            ns['getUinbySeatID'] = lambda _, value=target: value
            ns['kickOutPlayerID'] = 2
            ns['qqtKickoutClick'](None)
            self.assertFalse(any(name == 'RoomChat' for name,_ in calls))

    def test_room_state_is_hidden_when_native_keeps_original_chat_callback(self):
        ns,calls,_=namespace('uiRoom')
        def original_chat(flag, color, message):
            ns['Win_SetColorText']('UI.room.chatArea.chatList', message, 0, 255, 255, 255)
        ns['qqtOriginalRoomMessage'] = original_chat
        original_chat(0, 0, '房主说:QQT_ROOM_STATE:房间设置：随机队友=开启；随机地图=抢包山。')
        self.assertEqual(ns['qqtRoomStatus'], '随机队友：开启    随机地图：抢包山')
        self.assertFalse(any(name == 'Win_SetColorText' for name, _ in calls))
        calls.clear()
        original_chat(0, 0, '房主说:正常消息')
        self.assertIn(('Win_SetColorText', ('UI.room.chatArea.chatList', '房主说:正常消息', 0, 255, 255, 255)), calls)
        calls.clear()
        ns['ui_NotifyShowRoomChatMsg'](0, 0, '宠物图鉴|28047,圣诞老人,1')
        self.assertFalse(any(name == 'qqtUpdatePetCodexMessage' for name, _ in calls))
        self.assertIn(('Win_SetColorText', ('UI.room.chatArea.chatList', '宠物图鉴|28047,圣诞老人,1', 0, 255, 255, 255)), calls)

    def test_room_state_is_hidden_in_namespaces_the_module_never_replaced(self):
        # The native client composes Win_SetColorText('UI.room.chatArea.chatList', ...)
        # and runs it in another namespace, bypassing the module-level replacement.
        import sys, types, builtins
        ns,calls,_=namespace('uiRoom')
        ns['qqtWriteRoomStateLog'] = lambda line: None
        original = ns['qqtOriginalSetColorText']
        script_namespace = types.ModuleType('qqt_script_namespace')
        script_namespace.Win_SetColorText = original
        sys.modules['qqt_script_namespace'] = script_namespace
        builtins.Win_SetColorText = original
        try:
            ns['qqtInstallRoomStateHooks']()
            self.assertIs(builtins.Win_SetColorText, ns['qqtSetColorText'])
            self.assertIs(script_namespace.Win_SetColorText, ns['qqtSetColorText'])
            builtins.Win_SetColorText('UI.room.chatArea.chatList',
                                      '房主说:QQT_ROOM_STATE:房间设置：随机队友=开启；随机地图=抢包山。',
                                      0, 255, 255, 255)
            self.assertEqual(ns['qqtRoomStatus'], '随机队友：开启    随机地图：抢包山')
            self.assertFalse(any(name == 'Win_SetColorText' for name, _ in calls))
            builtins.Win_SetColorText('UI.room.chatArea.chatList', '房主说:正常消息', 0, 255, 255, 255)
            self.assertIn(('Win_SetColorText', ('UI.room.chatArea.chatList', '房主说:正常消息', 0, 255, 255, 255)), calls)
        finally:
            del sys.modules['qqt_script_namespace']
            del builtins.Win_SetColorText

    def test_room_state_guard_is_reinstalled_while_room_is_drawn(self):
        ns,calls,_=namespace('uiRoom')
        ns['qqtWriteRoomStateLog'] = lambda line: None
        self.assertIs(ns['UI_children_room'].children.qqtRoomStateWatcher, ns['QQTRoomStateWatcher'])
        ns['QQTRoomStateWatcher'].OnDraw()

    def test_room_state_is_read_back_from_the_chat_list(self):
        # The native client draws the readable state line but never calls Python,
        # so the panel reads the text back out of the chat list widget.
        ns,calls,texts=namespace('uiRoom')
        ns['qqtWriteRoomStateLog'] = lambda line: None
        texts['UI.room.chatArea.chatPanel.chatList'] = (
            '糖一说:房间设置：随机队友=关闭；随机地图=机械世界。\n'
            '系统:房间设置：随机队友=开启；随机地图=关闭。')
        ns['qqtPollRoomSettings']()
        self.assertEqual(ns['qqtRoomStatus'], '随机队友：开启    随机地图：关闭')
        self.assertIn(('Win_SetText',('UI.room.qqtOptions.status','随机队友：开启    随机地图：关闭')),calls)

    def test_room_colors_follow_ack_and_reset_on_entry(self):
        ns,calls,_=namespace('uiRoom')
        self.assertEqual(list(ns['GetEnableTeamColors']()),list(range(1,9)))
        ns['ui_NotifyRoomID'](9)
        self.assertNotIn(('feature',(1,'/qqt room-options')),calls)
        calls.clear()
        ns['QQTRoomFeatureButton'].OnClick(None)
        self.assertIn(('feature',(1,'/qqt room-options')),calls)
        calls.clear()
        ns['ui_NotifyShowRoomChatMsg'](0,0,'房主说:QQT_ROOM_STATE:房间设置：随机队友=开启；随机地图=抢包山。')
        self.assertEqual(ns['GetEnableTeamColors'](),[1,2])
        self.assertIn(('Win_SetText',('UI.room.qqtOptions.status','随机队友：开启    随机地图：抢包山')),calls)
        self.assertIn(('Win_EnableWidget',('UI.room.teamColor8',False)),calls)
        self.assertFalse(any(call[0] == 'ui_NotifyShowRoomChatMsg' for call in calls))
        calls.clear()
        ns['QQTRoomFeatureButton'].OnClick(None)
        self.assertNotIn(('feature',(1,'/qqt room-options')),calls)
        ns['ui_NotifyShowRoomChatMsg'](0,0,'房间设置：随机队友=关闭。')
        self.assertEqual(list(ns['GetEnableTeamColors']()),list(range(1,9)))
        ns['ui_NotifyRoomID'](10)
        self.assertIn(('Win_ShowWidget',('UI.room.qqtOptions',0)),calls)
        self.assertEqual(ns['qqtRoomStatus'],'')

    def test_room_buttons_send_supported_commands(self):
        ns,calls,_=namespace('uiRoom')
        ns['QQTRoomOptions'].OnDraw()
        self.assertIn(('sc_drawBar',(220,130,360,340,ns['qqtRoomColor'](5,58,94))),calls)
        calls.clear()
        for button,command in [('teamsOn','/qqt random-teams on'),('teamsOff','/qqt random-teams off'),('ordinary','/qqt random-map on'),('kick','/qqt random-map off'),('bun','/qqt random-map 3'),('sculpture','/qqt random-map 6'),('machine','/qqt random-map 7'),('box','/qqt random-map 13')]:
            getattr(ns['QQTRoomOptions'].children,button).OnClick(None)
            self.assertEqual(calls[-1],('feature',(1,command)))
            before=len(calls)
            getattr(ns['QQTRoomOptions'].children,button).OnClick(None)
            self.assertEqual(len(calls),before)

if __name__=='__main__': unittest.main()

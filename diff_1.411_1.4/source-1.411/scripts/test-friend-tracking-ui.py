"""Exercise tracking transitions with native API doubles; no visual claims."""
import builtins
import pathlib
import sys
import types
import unittest
from unittest.mock import patch


class NativeClass(type):
    def __getattr__(cls, name):
        child = NativeClass(name, (object,), {})
        setattr(cls, name, child)
        return child


class FriendTrackingTests(unittest.TestCase):
    def setUp(self):
        builtins.qqtFriendTracking = {'serial': 0, 'pending': None}
        self.addCleanup(lambda: delattr(builtins, 'qqtFriendTracking'))
        self.calls = []
        self.screen = 'selRoom'
        self.section = 1
        self.clock = 100
        self.friends = {2}
        self.visible = set()
        self.directory = {(0, 0, 0): (1, 1), (0, 0, 1): (2, 1), (0, 0, 2): (3, 99)}
        ns = {name: NativeClass(name, (object,), {}) for name in ('UI', 'TStatic', 'TDlg', 'TLabel', 'TButton')}
        ns['UI'].children.playerMenu.OnSelfShow = self.record('menu-show')
        ns['UI'].children.room.children.leave.OnClick = self.record('leave')
        self.password_ns = {'roomID': 0}
        exec('def confirm(this): pass', self.password_ns)
        ns['UI'].children.selRoom.children.pwRoom.children.confirm.OnClick = self.password_ns['confirm']
        for name in ('Win_Timer', 'Win_ShowWidget', 'Win_ShowMsgBox', 'ui_msgBox',
                     'ui_setCapture', 'Win_SetText', 'Win_SetFocus', 'Win_EnableWidget',
                     'CloseC2CDealDlg', 'SetWisperPlayer', 'SectionChat', 'RoomChat', 'EnterRoom', 'doUI'):
            ns[name] = self.record(name)
        ns.update(Win_GetCurScreen=lambda: self.screen, GetLocalUin=lambda: 1,
                  GetAttribute=lambda target, attr: target in self.friends,
                  sc_getCurSectInfo=lambda: types.SimpleNamespace(m_nSectionID=self.section, m_iServerID=1),
                  GetSectionInfo=lambda ch, area, index: types.SimpleNamespace(
                      m_nSectionID=self.directory[ch, area, index][0],
                      m_iServerID=self.directory[ch, area, index][1]),
                  Win_IsVisible=lambda path: path in self.visible,
                  Win_GetText=lambda path: '*',
                  GetPlayerDetail=lambda: types.SimpleNamespace(m_dwFriendUin=2),
                  friendUin=2, friendCnt=1,
                  fetch_PlayerInfoInPlayerList=lambda index, mode: types.SimpleNamespace(
                      m_PlayerInfo=types.SimpleNamespace(m_dwPlayerUin=2), m_nPlayerStatus=1),
                  bC2CDealShow=0, uiPlayerMenu='UI.playerMenu', uiPlayerInfoDlg='UI.playerInfoDlg', roomID=8)
        record = self.record
        class Channel:
            def getChannelCnt(self): return 1
            def getAreaCnt(self, ch): return 1
            def getSectCnt(self, ch, area): return 3
            def login(self, *args): record('login')(*args)
        ns['Channel'] = Channel
        self.messages = []
        feature_module = types.ModuleType('qqtfeatures')
        def send_feature(where, command):
            self.calls.append(('feature_command', (where, command)))
            return 1
        feature_module.feature_command_preserve_chat = send_feature
        self.feature_module = feature_module
        patcher = patch.dict(sys.modules, {'qqtfeatures': feature_module})
        patcher.start()
        self.addCleanup(patcher.stop)
        ns.update(long=int, qqtNativeFeatures=types.SimpleNamespace(
            friend_track_ready=lambda: 1,
            adventure_notice=lambda: self.messages.pop(0) if self.messages else ''),
            qqtReceiveSpectator=lambda *args: 0,
            qqtReceiveAdventureTier=lambda *args: 0)
        progress = pathlib.Path(__file__).parent / 'feature-ui/adventure_progress_fragment.py'
        exec(compile(progress.read_text(encoding='utf-8'), str(progress), 'exec'), ns)
        common = pathlib.Path(__file__).parent / 'feature-ui/feature_commands_fragment.py'
        exec(compile(common.read_text(encoding='utf-8'), str(common), 'exec'), ns)
        source = pathlib.Path(__file__).parent / 'feature-ui/friend_tracking_fragment.py'
        exec(compile(source.read_text(encoding='utf-8'), str(source), 'exec'), ns)
        ns['qqtTrackTime'] = types.SimpleNamespace(time=lambda: self.clock)
        self.ns = ns

    def record(self, name):
        def call(*args): self.calls.append((name, args))
        return call

    def pending(self): return builtins.qqtFriendTracking['pending']

    def reply(self, section=1, room=17, status=2, locked=0, result='ok', source=0, request=None):
        if request is None: request = self.pending()['request']
        message = 'QQT_FRIEND_TRACK|%d|2|%s|%d|%d|%d|%d' % (request, result, section, room, status, locked)
        return self.ns['qqtReceiveFriendTrack']('系统', source, message)

    def tick(self): self.ns['qqtTrackTick']('UI.qqtFriendTrackTimer')

    def test_native_queue_reply_works_without_broadcast_callback(self):
        self.ns['qqtTrackStart'](2)
        request = self.pending()['request']
        self.messages.append('QQT_FRIEND_TRACK|%d|2|ok|1|17|2|0' % request)
        self.tick()
        self.assertIn(('EnterRoom', (17, '')), self.calls)
        self.assertEqual(self.pending()['stage'], 'enter')
        self.assertEqual(self.messages, [])

    def test_receiver_must_be_installed_before_request(self):
        self.ns['qqtNativeFeatures'].friend_track_ready = lambda: 0
        self.ns['qqtTrackStart'](2)
        self.assertIsNone(self.pending())
        self.assertFalse(any(name == 'SectionChat' for name, args in self.calls))

    def test_old_native_component_does_not_send_request(self):
        del self.ns['qqtNativeFeatures'].friend_track_ready
        self.ns['qqtTrackStart'](2)
        self.assertIsNone(self.pending())
        self.assertFalse(any(name == 'SectionChat' for name, args in self.calls))

    def test_ready_precedes_send_and_queued_reply_precedes_timeout(self):
        self.ns['qqtNativeFeatures'].friend_track_ready = lambda: self.calls.append(('ready', ())) or 1
        self.ns['qqtTrackStart'](2)
        self.assertLess(self.calls.index(('ready', ())), next(i for i, (name, args) in enumerate(self.calls) if name == 'feature_command'))
        self.messages.append('QQT_FRIEND_TRACK|%d|2|ok|1|17|2|0' % self.pending()['request'])
        self.clock += 10
        self.tick()
        self.assertIn(('EnterRoom', (17, '')), self.calls)

    def test_timeout_identifies_the_blocked_stage(self):
        for stage, text in (('query', '查询好友位置超时'), ('leave', '退出房间超时'),
                            ('switch', '切换好友所在小区超时'), ('enter', '进入好友房间超时')):
            self.ns['qqtTrackStop']()
            self.ns['qqtTrackStart'](2)
            self.ns['qqtTrackStage'](stage)
            self.clock += 11
            self.calls.clear()
            self.tick()
            self.assertIsNone(self.pending())
            self.assertTrue(any(name == 'Win_ShowMsgBox' and args[0].startswith(text)
                                for name, args in self.calls), stage)

    def test_same_section_entry_and_completion(self):
        self.ns['qqtTrackStart'](2)
        self.reply()
        self.assertIn(('EnterRoom', (17, '')), self.calls)
        self.screen = 'room'
        self.tick()
        self.assertIsNone(self.pending())

    def test_cross_section_waits_then_requeries(self):
        self.ns['qqtTrackStart'](2)
        old = self.pending()['request']
        self.reply(section=2)
        self.assertIn(('login', (1, 0, 0, 1)), self.calls)
        self.tick()
        self.assertEqual(self.pending()['stage'], 'switch')
        self.section = 2
        self.tick()
        self.assertGreater(self.pending()['request'], old)
        self.reply(section=2, request=old)
        self.assertNotIn(('EnterRoom', (17, '')), self.calls)
        self.reply(section=2)
        self.assertIn(('EnterRoom', (17, '')), self.calls)

    def test_confirm_cancel_and_leave_wait(self):
        self.screen = 'room'
        self.ns['qqtTrackStart'](2)
        self.reply()
        self.assertEqual(self.pending()['stage'], 'confirm')
        dialog = self.ns['QQTFriendTrackConfirm']
        dialog.children.cancel.OnClick(None)
        self.assertIsNone(self.pending())
        self.assertFalse(any(name == 'doUI' for name, args in self.calls))
        self.ns['qqtTrackStart'](2)
        self.reply()
        dialog.children.confirm.OnClick(None)
        self.assertIn(('doUI', ('UI.room.leave', 'OnClick')), self.calls)
        self.tick()
        self.assertEqual(self.pending()['stage'], 'leave')
        self.screen = 'selRoom'
        self.tick()
        self.assertEqual(self.pending()['stage'], 'query')

    def test_password_uses_original_dialog(self):
        self.ns['qqtTrackStart'](2)
        self.reply(locked=1)
        self.assertIn(('ui_setCapture', ('UI.selRoom.pwRoom',)), self.calls)
        self.assertFalse(any(name == 'EnterRoom' for name, args in self.calls))
        self.assertEqual(self.ns['roomID'], 17)
        self.assertEqual(self.password_ns['roomID'], 17)
        self.assertIsNone(self.pending())

    def test_in_game_friend_stops_at_lobby(self):
        self.ns['qqtTrackStart'](2)
        self.reply(status=3)
        self.assertIsNone(self.pending())
        self.assertFalse(any(name == 'EnterRoom' for name, args in self.calls))

    def test_same_room_or_friend_in_lobby_needs_no_entry(self):
        self.screen = 'room'
        self.ns['qqtTrackStart'](2)
        self.reply(room=8)
        self.assertIsNone(self.pending())
        self.screen = 'selRoom'
        self.ns['qqtTrackStart'](2)
        self.reply(room=0, status=1)
        self.assertIsNone(self.pending())
        self.assertFalse(any(name in ('EnterRoom', 'doUI', 'login') for name, args in self.calls))

    def test_rejects_nonfriends_self_and_game_screen(self):
        for target, screen in ((3, 'selRoom'), (1, 'selRoom'), (2, 'game')):
            self.screen = screen
            self.ns['qqtTrackStart'](target)
            self.assertIsNone(self.pending())
        self.assertFalse(any(name.endswith('Chat') for name, args in self.calls))

    def test_private_source_matching_timeout_and_late_reply(self):
        self.ns['qqtTrackStart'](2)
        request = self.pending()['request']
        self.assertEqual(self.reply(source=2), 0)
        self.reply(request=request + 1)
        self.assertEqual(self.pending()['stage'], 'query')
        self.clock += 11
        self.tick()
        self.assertIsNone(self.pending())
        self.reply(request=request)
        self.assertFalse(any(name == 'EnterRoom' for name, args in self.calls))

    def test_duplicate_click_disconnect_and_moved_target(self):
        self.ns['qqtTrackStart'](2)
        serial = self.pending()['request']
        self.ns['qqtTrackStart'](2)
        self.assertEqual(self.pending()['request'], serial)
        self.screen = 'login'
        self.tick()
        self.assertIsNone(self.pending())
        self.screen = 'selRoom'
        self.ns['qqtTrackStart'](2)
        self.reply(section=2)
        self.section = 2
        self.tick()
        self.reply(section=1)
        self.assertIsNone(self.pending())
        self.assertEqual(sum(name == 'login' for name, args in self.calls), 1)

    def test_other_server_and_server_rejections_do_not_leave(self):
        self.ns['qqtTrackStart'](2)
        self.reply(section=3)
        self.assertIsNone(self.pending())
        self.screen = 'room'
        for result in ('not_friend', 'offline', 'unavailable', 'in_game'):
            self.ns['qqtTrackStart'](2)
            self.reply(result=result, section=0, room=0, status=0)
            self.assertIsNone(self.pending())
        self.assertFalse(any(name in ('login', 'EnterRoom', 'doUI') for name, args in self.calls))

    def test_menu_and_profile_share_entry_and_friend_gating(self):
        self.ns['qqtTrackMenuShow']()
        self.assertIn(('Win_EnableWidget', ('UI.playerMenu.traceBtn', True)), self.calls)
        self.friends.clear()
        self.ns['qqtTrackMenuShow']()
        self.assertEqual(self.calls[-1], ('Win_EnableWidget', ('UI.playerMenu.traceBtn', 0)))
        self.friends.add(2)
        self.ns['qqtTrackProfileClick'](None)
        self.assertEqual(self.pending()['target'], 2)

    def install_native_chat_selectors(self, whisper, family):
        # Mirror the paired native sender's synchronous isolate/restore
        # contract. The real C++ scope is independently tested by the owner.
        selectors = [whisper, family]
        delivered = []
        def reset_whisper(account, nickname):
            self.calls.append(('SetWisperPlayer', (account, nickname)))
            selectors[0] = account
        def section(style, message):
            self.calls.append(('SectionChat', (style, message)))
            if message == '/kinchat off':
                selectors[1] = 0
            elif message.startswith('/qqt friend-track ') and not any(selectors):
                delivered.append(('section', message))
        def room(style, message):
            self.calls.append(('RoomChat', (style, message)))
            if message.startswith('/qqt friend-track ') and not any(selectors):
                delivered.append(('room', message))
        def feature(where, message):
            before = selectors[:]
            self.calls.append(('feature_command', (where, message)))
            try:
                selectors[:] = [0, 0]
                delivered.append(('room' if where else 'section', message))
                return 1
            finally:
                selectors[:] = before
        self.feature_module.feature_command_preserve_chat = feature
        self.ns.update(SetWisperPlayer=reset_whisper, SectionChat=section, RoomChat=room)
        return selectors, delivered

    def test_tracking_reaches_server_after_whisper_or_family_chat(self):
        for screen in ('selRoom', 'room'):
            for whisper, family in ((99, 0), (0, 1), (99, 1)):
                with self.subTest(screen=screen, whisper=whisper, family=family):
                    self.ns['qqtTrackStop']()
                    self.screen = screen
                    self.ns['roomID'] = 8
                    selectors, delivered = self.install_native_chat_selectors(whisper, family)
                    self.ns['qqtTrackStart'](2)
                    request = self.pending()['request']
                    self.assertEqual(delivered, [
                        ('room' if screen == 'room' else 'section',
                         '/qqt friend-track %d 2' % request)])
                    self.assertEqual(selectors, [whisper, family])
                    self.messages.append('QQT_FRIEND_TRACK|%d|2|ok|1|17|2|0' % request)
                    self.tick()
                    self.assertEqual(self.pending()['stage'],
                                     'confirm' if screen == 'room' else 'enter')

    def test_cross_section_requery_preserves_new_chat_selection(self):
        selectors, delivered = self.install_native_chat_selectors(0, 0)
        self.ns['qqtTrackStart'](2)
        self.reply(section=2)
        selectors[:] = [99, 1]
        self.section = 2
        self.tick()
        self.assertEqual(len(delivered), 2)
        self.assertEqual(selectors, [99, 1])
        self.reply(section=2)
        self.assertIn(('EnterRoom', (17, '')), self.calls)

    def test_tracking_does_not_call_chat_selector_reset_bindings(self):
        def fail(*args):
            raise RuntimeError('native chat routing unavailable')
        for reset in ('SetWisperPlayer', 'SectionChat'):
            with self.subTest(reset=reset):
                self.ns['qqtTrackStop']()
                selectors, delivered = self.install_native_chat_selectors(99, 1)
                self.ns[reset] = fail
                self.ns['qqtTrackStart'](2)
                self.assertIsNotNone(self.pending())
                self.assertEqual(selectors, [99, 1])
                self.assertEqual(len(delivered), 1)
                self.assertFalse(any(name in ('SetWisperPlayer', 'SectionChat', 'RoomChat') for name, args in self.calls))

    def test_rejected_native_control_does_not_leave_a_pending_query(self):
        self.feature_module.feature_command_preserve_chat = lambda *args: 0
        self.ns['qqtTrackStart'](2)
        self.assertIsNone(self.pending())
        self.assertFalse(any(name in ('SetWisperPlayer', 'SectionChat', 'RoomChat') for name, args in self.calls))

    def test_native_send_or_route_failure_clears_operation(self):
        def fail(*args): raise RuntimeError('connection unavailable')
        self.feature_module.feature_command_preserve_chat = fail
        self.ns['qqtTrackStart'](2)
        self.assertIsNone(self.pending())
        self.feature_module.feature_command_preserve_chat = lambda *args: 1
        self.ns['qqtTrackStart'](2)
        self.reply(section=2)
        self.ns['sc_getCurSectInfo'] = fail
        self.tick()
        self.assertIsNone(self.pending())


if __name__ == '__main__': unittest.main()

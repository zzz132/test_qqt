"""Exercise actual view callbacks, private receipts and scene/cancel guards."""
from pathlib import Path
from types import SimpleNamespace
from unittest.mock import patch
import sys
import types
import unittest


class SpectatorUI(unittest.TestCase):
    def setUp(self):
        self.sent, self.started, self.ticks, self.text, self.shown = [], [], [], {}, {}
        self.whisper, self.family, self.leaked = 272925160, True, []
        self.roster = (0, '')
        self.published = []
        self.scene = 'selRoom'
        class Widget: pass
        native = SimpleNamespace(screen_start=lambda *args: self.started.append(args) or 1,
                                 screen_stop=lambda: None, screen_tick=self.ticks.append,
                                 screen_status=lambda: (2, 2, 50, 10), practice_status=lambda: (0,),
                                 screen_roster=lambda: self.roster,
                                 screen_set_roster=self.published.append)
        def set_whisper(account, name):
            self.whisper = account
        def section_chat(mode, message):
            if message == '/kinchat off':
                self.family = False
                return
            if self.whisper or self.family:
                self.leaked.append((self.whisper, self.family, message))
            else:
                self.sent.append(message)
        self.ns = dict(long=int, TDlg=Widget, TLabel=Widget, TButton=Widget, dt_center=1,
                       UI=SimpleNamespace(children=SimpleNamespace()), qqtNativeFeatures=native,
                       GetLocalUin=lambda: 7, Win_GetCurScreen=lambda: self.scene,
                       Win_SetFocus=lambda *args: None, ui_setCapture=lambda *args: None,
                       Win_SetText=lambda key, value: self.text.__setitem__(key, value),
                       Win_ShowWidget=lambda key, value: self.shown.__setitem__(key, value),
                       Win_GetText=lambda key: self.text.get(key, ''),
                       SetWisperPlayer=set_whisper, SectionChat=section_chat,
                       qqtDrainAdventureNotices=lambda: None)
        feature_native = types.ModuleType('qqtfeatures')
        feature_native.feature_command = lambda where, command: self.sent.append(command) or 1
        patcher = patch.dict(sys.modules, {'qqtfeatures': feature_native})
        patcher.start()
        self.addCleanup(patcher.stop)
        common = Path(__file__).parent / 'feature-ui/feature_commands_fragment.py'
        exec(compile(common.read_text(encoding='utf-8'), str(common), 'exec'), self.ns)
        source = Path(__file__).parent / 'feature-ui/spectator_fragment.py'
        exec(compile(source.read_text(encoding='utf-8'), str(source), 'exec'), self.ns)

    def test_source_failure_retries_without_scene_change_and_is_rate_limited(self):
        clock = [0.0]
        self.ns['qqtScreenClock'] = SimpleNamespace(time=lambda: clock[0])
        self.scene = 'game'
        native = self.ns['qqtNativeFeatures']
        native.screen_status = lambda: (0, 3, 0, 0)
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen source'), 1)
        for _ in range(100):
            clock[0] = 2.9
            self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen source'), 1)
        clock[0] = 3.0
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen source'), 2)
        native.screen_status = lambda: (1, 1, 0, 0)
        clock[0] = 30.0
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen source'), 2)
        self.scene = 'room'
        self.ns['qqtScreenPump']()
        clock[0] = 90.0
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen source'), 2)

    def test_legacy_without_dedicated_sender_does_not_use_human_chat(self):
        del sys.modules['qqtfeatures'].feature_command
        self.scene = 'game'
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent, [])
        self.assertEqual(self.leaked, [])
        self.assertEqual(self.whisper, 272925160)
        self.assertTrue(self.family)
        self.assertTrue(self.ns['qqtScreenSourcePending'])

    def test_preferred_sender_preserves_pasted_draft_during_lobby_retries(self):
        now = [0.0]
        self.ns['qqtScreenClock'] = SimpleNamespace(time=lambda: now[0])
        draft = 'pasted unsent message'
        self.text['UI.selRoom.chatArea.chatEdit'] = draft
        def forbidden(*args):
            self.text['UI.selRoom.chatArea.chatEdit'] = ''
            raise AssertionError('polling changed visible chat mode')
        self.ns.update(SetWisperPlayer=forbidden, SectionChat=forbidden)
        calls = []
        sys.modules['qqtfeatures'].feature_command_preserve_chat = lambda where, command: calls.append(command) or 1
        sys.modules['qqtfeatures'].feature_command = lambda *args: self.fail('preferred sender was ignored')
        for value in (0.0, 1.0, 4.9, 5.0, 10.0):
            now[0] = value
            for unused in range(50): self.ns['QQTSpectatorPump'].OnDraw()
            self.assertEqual(self.text['UI.selRoom.chatArea.chatEdit'], draft)
        self.assertEqual(calls, ['/qqt screen status'] * 3)
        self.receipt('QQT_SPECTATE|7|CAP|0')
        now[0] = 90.0
        self.ns['QQTSpectatorPump'].OnDraw()
        self.assertEqual(len(calls), 3)
        self.assertEqual(self.text['UI.selRoom.chatArea.chatEdit'], draft)
        self.assertEqual((self.whisper, self.family), (272925160, True))

    def test_old_sender_rejection_retries_without_resetting_chat(self):
        now = [0.0]
        self.ns['qqtScreenClock'] = SimpleNamespace(time=lambda: now[0])
        self.text['UI.selRoom.chatArea.chatEdit'] = 'still composing'
        attempts = []
        sys.modules['qqtfeatures'].feature_command = lambda where, command: attempts.append(command) or 0
        for value in (0.0, 5.0, 10.0):
            now[0] = value
            self.ns['qqtScreenPump']()
        self.assertEqual(attempts, ['/qqt screen status'] * 3)
        self.assertFalse(self.ns['qqtScreenCanWatch']())
        self.assertEqual(self.text['UI.selRoom.chatArea.chatEdit'], 'still composing')
        self.assertEqual((self.whisper, self.family), (272925160, True))

    def test_failed_watch_has_no_pending_or_legacy_chat_fallback(self):
        self.receipt('QQT_SPECTATE|7|CAP|1')
        self.text['UI.selRoom.chatArea.chatEdit'] = 'draft before click'
        sys.modules['qqtfeatures'].feature_command = lambda *args: 0
        self.ns['qqtScreenWatch'](63)
        self.assertEqual(self.ns['qqtScreenPending'], 0)
        self.assertEqual(self.started, [])
        self.assertIn('未发送', self.text['UI.qqtSpectator.status'])
        self.assertEqual(self.text['UI.selRoom.chatArea.chatEdit'], 'draft before click')
        self.assertEqual(self.sent, [])

    def test_present_native_sender_failure_never_retries_over_chat(self):
        sys.modules['qqtfeatures'].feature_command = lambda *args: 0
        self.ns['qqtScreenCommand']('/qqt screen source')
        self.ns['qqtScreenCommand']('/qqt discard 451 1 confirm')
        self.assertEqual(self.sent, [])

    def receipt(self, message, source=0, name='系统'):
        return self.ns['qqtReceiveSpectator'](name, source, message)

    def test_only_own_private_server_receipt_enables_view(self):
        self.ns['qqtScreenWatch'](63)
        self.assertEqual(self.sent, [])
        self.receipt('QQT_SPECTATE|7|CAP|1', source=123)
        self.receipt('QQT_SPECTATE|8|CAP|1')
        self.assertFalse(self.ns['qqtScreenCanWatch']())
        self.receipt('QQT_SPECTATE|7|CAP|1')
        self.ns['qqtScreenWatch'](63)
        self.assertEqual(self.sent, ['/qqt screen watch 63'])
        self.receipt('QQT_SPECTATE|7|VIEW|'+'a'*64+'|8000|63')
        self.assertEqual(self.started, [('a'*64, 2, 8000)])
        self.assertEqual(self.ns['qqtScreenViewing'], 63)
        self.assertEqual(self.leaked, [])

    def test_cancel_drops_late_view_ticket_and_returns_to_lobby(self):
        self.receipt('QQT_SPECTATE|7|CAP|1')
        self.ns['qqtScreenWatch'](63)
        self.ns['qqtScreenClose']()
        self.receipt('QQT_SPECTATE|7|VIEW|'+'a'*64+'|8000|63')
        self.assertEqual(self.started, [])
        self.assertFalse(self.shown['UI.qqtSpectator'])
        self.assertEqual(self.sent[-1], '/qqt screen off')
        self.assertEqual(self.leaked, [])

    def test_capture_requires_real_battle_and_stops_on_scene_exit(self):
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent, ['/qqt screen status'])
        self.assertEqual(self.ticks[-1], 0)
        self.receipt('QQT_SPECTATE|7|SOURCE|'+'a'*64+'|8000|63')
        self.assertEqual(self.started, [])
        self.scene = 'game'
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent[-1], '/qqt screen source')
        self.assertEqual(self.ticks[-1], 1)
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen source'), 1)
        self.scene = 'room'
        self.ns['qqtScreenPump']()
        self.assertEqual(self.ticks[-1], 0)
        self.assertEqual(self.sent[-1], '/qqt screen off')
        self.assertEqual(self.leaked, [])

    def test_initial_failed_status_send_recovers_in_same_lobby(self):
        now = [0.0]
        self.ns['qqtScreenClock'] = SimpleNamespace(time=lambda: now[0])
        calls = []
        ready = [False]
        def sender(where, command):
            calls.append(command)
            return int(ready[0])
        sys.modules['qqtfeatures'].feature_command = sender
        self.ns['qqtScreenPump']()
        self.assertEqual(calls, ['/qqt screen status'])
        ready[0] = True
        now[0] = 4.9
        for _ in range(100): self.ns['qqtScreenPump']()
        self.assertEqual(len(calls), 1)
        now[0] = 5.0
        self.ns['qqtScreenPump']()
        self.assertEqual(calls, ['/qqt screen status'] * 2)
        self.receipt('QQT_SPECTATE|7|CAP|1')
        self.assertTrue(self.ns['qqtScreenCanWatch']())
        now[0] = 100.0
        self.ns['qqtScreenPump']()
        self.assertEqual(len(calls), 2)

    def test_missing_status_reply_retries_but_denial_stops(self):
        now = [0.0]
        self.ns['qqtScreenClock'] = SimpleNamespace(time=lambda: now[0])
        self.ns['qqtScreenPump']()
        now[0] = 5.0
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen status'), 2)
        self.assertFalse(self.ns['qqtScreenCanWatch']())
        self.receipt('QQT_SPECTATE|7|CAP|0')
        now[0] = 100.0
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen status'), 2)
        self.assertFalse(self.ns['qqtScreenCanWatch']())

    def test_bad_or_other_account_cap_does_not_cancel_pending(self):
        now = [0.0]
        self.ns['qqtScreenClock'] = SimpleNamespace(time=lambda: now[0])
        self.ns['qqtScreenPump']()
        for message in ('QQT_SPECTATE|8|CAP|1', 'QQT_SPECTATE|7|CAP|x', 'QQT_SPECTATE|7|CAP|1|extra'):
            self.receipt(message)
        self.assertFalse(self.ns['qqtScreenCanWatch']())
        now[0] = 5.0
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen status'), 2)
        self.scene = 'room'
        self.ns['qqtScreenPump']()
        now[0] = 100.0
        self.ns['qqtScreenPump']()
        self.assertEqual(self.sent.count('/qqt screen status'), 2)

    def test_cap_refreshes_existing_cards_after_selecting_native_filter(self):
        calls = []
        self.ns['qqtScreenPrepareLobby'] = lambda: calls.append('filter')
        self.ns['qqtScreenRefreshCards'] = lambda: calls.append('cards')
        self.receipt('QQT_SPECTATE|7|CAP|1')
        self.assertEqual(calls, ['filter', 'cards'])
        calls[:] = []
        self.receipt('QQT_SPECTATE|7|CAP|0')
        self.assertEqual(calls, ['cards'])

    def test_account_change_closes_view_and_clears_cached_cards_before_cap(self):
        self.open_view()
        refreshed = []
        self.ns['qqtScreenRefreshCards'] = lambda: refreshed.append(self.ns['qqtScreenCanWatch']())
        self.ns['GetLocalUin'] = lambda: 8
        self.ns['qqtScreenPump']()
        self.assertEqual(self.ns['qqtScreenViewing'], 0)
        self.assertEqual(self.ns['qqtScreenPending'], 0)
        self.assertFalse(self.shown['UI.qqtSpectator'])
        self.assertEqual(refreshed, [0])
        self.receipt('QQT_SPECTATE|7|CAP|1')
        self.assertFalse(self.ns['qqtScreenCanWatch']())
        self.receipt('QQT_SPECTATE|8|CAP|0')
        self.assertFalse(self.ns['qqtScreenCanWatch']())

    def test_server_cap_revocation_closes_pending_or_open_view(self):
        self.open_view()
        self.receipt('QQT_SPECTATE|7|CAP|0')
        self.assertFalse(self.ns['qqtScreenCanWatch']())
        self.assertEqual(self.ns['qqtScreenViewing'], 0)
        self.assertEqual(self.ns['qqtScreenPending'], 0)
        self.assertFalse(self.shown['UI.qqtSpectator'])
        self.assertEqual(self.sent[-1], '/qqt screen off')

    def open_view(self):
        self.ns['qqtScreenAccount'] = 7
        self.receipt('QQT_SPECTATE|7|CAP|1')
        self.ns['qqtScreenWatch'](63)
        self.receipt('QQT_SPECTATE|7|VIEW|'+'a'*64+'|8000|63')

    def test_side_roster_shows_all_eight_real_ids_and_duplicate_punctuated_names(self):
        self.open_view()
        nickname = '同名|,;'.encode('gbk')
        self.roster = (1, ';'.join('%d,%d,%s' % (seat, 619745055+seat, nickname.hex())
                                  for seat in range(1, 9)))
        self.ns['qqtScreenPump']()
        for seat in range(1, 9):
            self.assertEqual(self.text['UI.qqtSpectator.name'+str(seat)], nickname.decode('latin1'))
            self.assertEqual(self.text['UI.qqtSpectator.id'+str(seat)], 'ID: '+str(619745055+seat))
            children = self.ns['QQTSpectator'].children
            name = getattr(children, 'name'+str(seat)).rect
            account = getattr(children, 'id'+str(seat)).rect
            self.assertGreaterEqual(name[0], 618)
            self.assertLessEqual(account[1]+account[3], 546)
            self.assertLessEqual(name[0]+name[2], 792)

    def test_source_snapshots_room_account_labels_and_publishes_after_source_ticket(self):
        for seat in range(1, 9):
            self.text['UI.room.player%d.uin' % seat] = str(100000000+seat)
            self.text['UI.room.player%d.name' % seat] = ('玩家%d' % seat).encode('gbk').decode('latin1')
        self.scene = 'game'
        self.ns['qqtScreenPump']()
        self.receipt('QQT_SPECTATE|7|SOURCE|'+'a'*64+'|8000|63')
        self.assertEqual(len(self.published), 1)
        rows = self.ns['qqtScreenRosterRows'](self.published[0])
        self.assertEqual([row[1] for row in rows], [str(100000000+seat) for seat in range(1, 9)])
        self.assertEqual(self.leaked, [])

    def test_cancel_switch_logout_and_old_client_frames_clear_roster(self):
        self.open_view()
        self.roster = (1, '1,619745055,416c696365')
        self.ns['qqtScreenPump']()
        self.assertEqual(self.text['UI.qqtSpectator.name1'], 'Alice')
        self.ns['qqtScreenWatch'](73)
        self.assertEqual(self.text['UI.qqtSpectator.name1'], '')
        self.receipt('QQT_SPECTATE|7|VIEW|'+'a'*64+'|8000|63')
        self.assertEqual(self.ns['qqtScreenViewing'], 0)

    def test_room_snapshot_survives_removed_controls_and_does_not_leak_to_next_room(self):
        for seat in range(1, 9):
            self.text['UI.room.player%d.uin' % seat] = str(100000000+seat)
            self.text['UI.room.player%d.name' % seat] = 'Player%d' % seat
        self.scene = 'room'
        self.ns['qqtScreenPump']()
        self.text['UI.room.player8.name'] = 'Latest nickname'
        self.ns['qqtScreenPump']()
        self.text.clear()  # Native game transition may remove the room controls.
        self.scene = 'game'
        self.ns['qqtScreenPump']()
        self.receipt('QQT_SPECTATE|7|SOURCE|'+'a'*64+'|8000|63')
        rows = self.ns['qqtScreenRosterRows'](self.published[-1])
        self.assertEqual(len(rows), 8)
        self.assertEqual(rows[-1], (8, '100000008', 'Latest nickname'))
        self.scene = 'selRoom'
        self.ns['qqtScreenPump']()
        self.assertEqual(self.ns['qqtScreenSourceRoster'], '')
        self.scene = 'room'
        self.text['UI.room.player1.uin'] = '253450924'
        self.text['UI.room.player1.name'] = 'New room'
        self.ns['qqtScreenPump']()
        self.text.clear()
        self.scene = 'game'
        self.ns['qqtScreenPump']()
        self.receipt('QQT_SPECTATE|7|SOURCE|'+'b'*64+'|8000|73')
        self.assertEqual(self.ns['qqtScreenRosterRows'](self.published[-1]), [(1, '253450924', 'New room')])
        self.receipt('QQT_SPECTATE|7|VIEW|'+'b'*64+'|8000|73')
        self.roster = (2, '')
        self.ns['qqtScreenPump']()
        self.assertEqual(self.text['UI.qqtSpectator.id1'], '')
        self.ns['qqtScreenClose']()
        self.assertEqual(self.text['UI.qqtSpectator.name1'], '')
        self.scene = 'login'
        self.ns['qqtScreenPump']()
        self.assertEqual(self.ns['qqtScreenViewing'], 0)

    def test_malformed_roster_is_rejected_atomically(self):
        self.open_view()
        for value in ('1,7,41;1,8,42', '1,7,41;2,7,42', '9,7,41', '1,4294967296,41',
                      '1,7,0a', '1,7,4g', '1,7,4', '1,7,'+'41'*21, '1,7,41;', 'x'*513):
            self.assertIsNone(self.ns['qqtScreenRosterRows'](value), value)
        self.roster = (2, '1,619745055,416c696365;2,8,0a')
        self.ns['qqtScreenPump']()
        self.assertEqual(self.text['UI.qqtSpectator.name1'], '')

    def test_roster_widgets_only_update_on_changed_roster(self):
        self.open_view()
        self.roster = (1, '1,619745055,416c696365')
        self.ns['qqtScreenPump']()
        self.text['UI.qqtSpectator.name1'] = 'unchanged widget sentinel'
        self.ns['qqtScreenPump']()
        self.assertEqual(self.text['UI.qqtSpectator.name1'], 'unchanged widget sentinel')


class SpectatorTeamClock(unittest.TestCase):
    def compose(self):
        fixture = SpectatorUI('test_capture_requires_real_battle_and_stops_on_scene_exit')
        fixture.setUp()
        self.addCleanup(fixture.doCleanups)
        now = [0.0]
        clock = types.ModuleType('time')
        clock.clock = lambda: now[0]
        clock.time = lambda: now[0]
        native = fixture.ns['qqtNativeFeatures']
        native.team_steps_ready = lambda: 1
        native.team_steps_reset = lambda: 1
        native.team_steps_report = lambda *args: ''
        source = Path(__file__).parent / 'feature-ui/team_steps_fragment.py'
        # Retail UI has no ambient global named time. Execute the real team
        # fragment and then the real spectator draw, rather than stubbing out
        # the earlier callback that prevented CAP polling in the field.
        self.assertNotIn('time', fixture.ns)
        with patch.dict(sys.modules, {'time': clock}):
            exec(compile(source.read_text(encoding='utf-8'), str(source), 'exec'), fixture.ns)
        fixture.ns['qqtScreenClock'] = clock
        available, filters = [False], []
        card = SimpleNamespace(rect=(27, 101, 174, 105))
        children = SimpleNamespace(**{'room'+str(i): card for i in range(1, 9)})
        def select_filter(mode):
            filters.append(mode)
            available[0] = mode == -1
        fixture.ns.update(UI_children_selRoom=SimpleNamespace(children=children),
            gameModeList=[(-1, 'none', '所有房间')], GameType=2,
            Win_SetImg=lambda *args: None, request_UserSelGameModeList=select_filter,
            myGetRoomCnt=lambda: int(available[0]),
            GetRoomInfo=lambda *args: SimpleNamespace(iRoomFlag=3, shRoomLogicalID=63),
            Win_IsVisible=lambda key: fixture.shown.get(key, 0), updateRoom=lambda: None)
        lobby = Path(__file__).parent / 'feature-ui/uiSelRoom.py'
        text = '# Sibling controls' + lobby.read_text(encoding='utf-8').split('# Sibling controls', 1)[1]
        text = text.split('# The original profile formatter', 1)[0]
        with patch.dict(sys.modules, {'__builtin__': types.ModuleType('__builtin__')}):
            exec(compile(text, str(lobby), 'exec'), fixture.ns)
        return fixture, now, filters

    def test_real_draw_reaches_private_cap_and_running_card_without_ambient_time(self):
        fixture, now, filters = self.compose()
        fixture.ns['QQTSpectatorPump'].OnDraw()
        self.assertEqual(fixture.sent, ['/qqt team-steps ready', '/qqt screen status'])
        self.assertTrue(fixture.ns['qqtScreenStatusPending'])
        fixture.receipt('QQT_SPECTATE|7|CAP|1')
        self.assertEqual(filters, [-1])
        self.assertTrue(fixture.shown['UI.selRoom.qqtWatch1'])
        self.assertFalse(fixture.shown['UI.selRoom.qqtWatch2'])

    def test_private_cap_denial_keeps_cards_hidden_after_team_callback(self):
        fixture, now, filters = self.compose()
        fixture.ns['QQTSpectatorPump'].OnDraw()
        fixture.receipt('QQT_SPECTATE|7|CAP|0')
        self.assertFalse(fixture.ns['qqtScreenCanWatch']())
        self.assertFalse(fixture.shown['UI.selRoom.qqtWatch1'])
        self.assertEqual(filters, [])

    def test_host_time_name_does_not_replace_fragment_clock_or_block_retries(self):
        fixture, now, filters = self.compose()
        fixture.ns['time'] = object()
        for moment in (0.0, 1.0, 4.9, 5.0, 10.0):
            now[0] = moment
            fixture.ns['QQTSpectatorPump'].OnDraw()
        self.assertEqual(fixture.sent.count('/qqt screen status'), 3)
        self.assertEqual(fixture.sent.count('/qqt team-steps ready'), 3)


class SpectatorCards(unittest.TestCase):
    def test_staff_default_native_filter_exposes_clickable_locked_match_card(self):
        shown, sent, filters = {}, [], []
        available = [False]
        allowed = [True]
        card = SimpleNamespace(rect=(27, 101, 174, 105))
        children = SimpleNamespace(**{'room'+str(i): card for i in range(1, 9)})
        class Widget: pass
        def select_filter(mode):
            filters.append(mode)
            available[0] = mode == -1
        ns = dict(TButton=Widget, dt_center=1, UI_children_selRoom=SimpleNamespace(children=children),
                  qqtScreenCanWatch=lambda: allowed[0], Win_GetCurScreen=lambda: 'selRoom',
                  gameModeList=[(-1, 'none', '所有房间')], Win_SetText=lambda *args: None,
                  Win_SetImg=lambda *args: None, request_UserSelGameModeList=select_filter,
                  myGetRoomCnt=lambda: int(available[0]), GameType=2,
                  GetRoomInfo=lambda *args: SimpleNamespace(iRoomFlag=3, shRoomLogicalID=63),
                  Win_ShowWidget=lambda key, value: shown.__setitem__(key, value),
                  Win_IsVisible=lambda key: shown.get(key, 0), qqtScreenWatch=sent.append,
                  updateRoom=lambda: None)
        path = Path(__file__).parent / 'feature-ui/uiSelRoom.py'
        source = path.read_text(encoding='utf-8').split('# Sibling controls', 1)[1]
        source = '# Sibling controls' + source.split('# The original profile formatter', 1)[0]
        with patch.dict(sys.modules, {'__builtin__': types.ModuleType('__builtin__')}):
            exec(compile(source, str(path), 'exec'), ns)
        ns['qqtScreenRefreshCards']()
        self.assertFalse(shown['UI.selRoom.qqtWatch1'])
        ns['qqtScreenPrepareLobby']()
        ns['updateRoom']()
        self.assertEqual(filters, [-1])
        self.assertTrue(shown['UI.selRoom.qqtWatch1'])
        self.assertFalse(shown['UI.selRoom.qqtWatch2'])
        children.qqtWatch1.OnClick('UI.selRoom.qqtWatch1')
        children.qqtWatch2.OnClick('UI.selRoom.qqtWatch2')
        self.assertEqual(sent, [63])
        allowed[0] = False
        ns['qqtScreenPrepareLobby']()
        ns['qqtScreenRefreshCards']()
        children.qqtWatch1.OnClick('UI.selRoom.qqtWatch1')
        self.assertEqual(filters, [-1])
        self.assertEqual(sent, [63])
        self.assertFalse(shown['UI.selRoom.qqtWatch1'])


if __name__ == '__main__':
    unittest.main()

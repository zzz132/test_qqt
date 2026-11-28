"""Exercise the actual profile-slider callbacks, limits and private receipts."""
import pathlib
import types
import unittest
from ui_command_test_support import install_feature_command_sender

ROOT = pathlib.Path(__file__).parent / 'feature-ui'


class TierUITests(unittest.TestCase):
    def setUp(self):
        self.text, self.rects, self.enabled, self.shown = {}, {}, {}, {}
        self.position = 0
        self.limit = 40
        self.sent = []
        self.chat_resets = []
        self.human_chat = []
        self.alerts = []
        self.position_writes = 0
        self.range_writes = 0
        self.screen = 'selRoom'
        self.receiver_ready = True
        self.receive_installed = False
        self.profile_visible = True
        self.detail = types.SimpleNamespace(m_dwFriendUin=1000001,
            m_stGameInfo=types.SimpleNamespace(m_dwExtPoint=96000))
        class Widget: pass
        class Static: pass
        children = types.SimpleNamespace()
        self.ns = {
            'long': int, 'uiPlayerInfoDlg': 'UI.profile', 'uiPveInfoDlg': 'UI.profile.pve',
            'UI': types.SimpleNamespace(children=types.SimpleNamespace(playerInfoDlg=
                types.SimpleNamespace(children=types.SimpleNamespace(pveInfoDlg=
                    types.SimpleNamespace(children=children))))),
            'TVScroll': Widget, 'TScrollBtn': Widget, 'TButton': Widget, 'TLabel': Widget,
            'Static': Static, 'dt_center': 1, 'dt_vcenter': 2,
            'Win_IsVisible': lambda path: self.profile_visible,
            'GetLocalUin': lambda: 1000001,
            'GetPlayerDetail': lambda: self.detail,
            'GetPVEData': lambda points: types.SimpleNamespace(m_unLevel=9 if points == 96000 else 10),
            'Win_GetCurScreen': lambda: self.screen,
            'Win_SetText': lambda path, value: self.text.__setitem__(path, value),
            'Win_SetDrawTexRect': lambda path, *rect: self.rects.__setitem__(path, rect),
            'Win_EnableWidget': lambda path, value: self.enabled.__setitem__(path, value),
            'Win_ShowWidget': lambda path, value: self.shown.__setitem__(path, value),
            'Win_SetScrollPos': self.set_position,
            'Win_SetRange': self.set_range,
            'Win_ShowMsgBox': lambda *args: self.alerts.append(args),
            'Win_GetPos': lambda path: self.position,
            'Win_GetX': lambda path: 204, 'Win_GetY': lambda path: 51,
            'qqtRoundBox': lambda *args: None, 'qqtBlueColor': lambda *rgb: rgb,
            'qqtGlossBox': lambda *args: None, 'sc_drawBar': lambda *args: None,
            'SetWisperPlayer': lambda *args: self.chat_resets.append(('whisper', args)),
            'SectionChat': lambda *args: self.chat_resets.append(('family', args)),
            'RoomChat': lambda *args: self.human_chat.append(args),
            'qqtAdventureNoticeReady': self.prepare_receiver,
            'qqtDrainAdventureNotices': lambda: None,
        }
        self.native = install_feature_command_sender(self.ns,
            lambda room, command: self.send('room' if room else 'lobby', 0, command) or 1)
        for name in ('adventure_tier_data.py', 'adventure_tier_fragment.py'):
            path = ROOT / name
            exec(compile(path.read_text(encoding='utf-8'), str(path), 'exec'), self.ns)

    def set_position(self, path, level):
        self.position_writes += 1
        self.position = level
        # The real native setter may also fire OnPosChange; avoid recursion.
        if 'qqtAdventureTierMoved' in self.ns:
            self.ns['qqtAdventureTierMoved']()

    def set_range(self, path, value):
        self.range_writes += 1
        self.limit = value

    def prepare_receiver(self):
        self.receive_installed = self.receiver_ready
        return self.receiver_ready

    def send(self, screen, dest, message):
        self.assertTrue(self.receive_installed, 'first private reply races the receiver')
        self.sent.append((screen, dest, message))

    def receive(self, record, name='系统', source=0):
        return self.ns['qqtReceiveAdventureTier'](name, source, 'QQT_ADVENTURE_TIER|' + record)

    def ready(self, real=9, selected=-1):
        self.ns['qqtUpdateAdventureTierProfile']()
        self.receive('1000001|%d|%d|%d|0' % (selected, real, real if selected < 0 else min(real, selected)))

    def move(self, level):
        self.position = level
        self.ns['qqtAdventureTierMoved']()

    def test_1400_character_cannot_drag_to_1700(self):
        self.ready()
        self.assertEqual(self.sent, [('lobby', 0, '/qqt pve-tier sync')])
        self.move(10)
        self.assertEqual(self.limit, 9)
        self.assertEqual(self.position, 9)
        self.assertEqual(self.text['UI.profile.pve.pveLife'], '1400')
        self.ns['qqtAdventureTierApply'](0)
        self.assertEqual(self.sent[-1], ('lobby', 0, '/qqt pve-tier 9'))
        self.assertFalse(self.enabled['UI.profile.pve.qqtTierSlider'])
        self.ns['qqtAdventureTierApply'](0)
        self.assertEqual(len(self.sent), 2)

    def test_1700_character_can_preview_and_save_whole_1400_tier(self):
        self.detail.m_stGameInfo.m_dwExtPoint = 154000
        self.ready(real=10)
        self.assertEqual(self.limit, 10)
        self.move(9)
        self.assertEqual(self.text['UI.profile.pve.pveLife'], '1400')
        self.assertEqual(self.rects['UI.profile.pve.pveBomb'], (0, 0, 5 * 118 // 9, 12))
        self.assertEqual(self.rects['UI.profile.pve.pvePower'], (0, 0, 1100 * 118 // 3500, 12))
        self.assertEqual(self.rects['UI.profile.pve.pveSpeed'], (0, 0, 59, 12))
        self.screen = 'room'
        self.ns['qqtAdventureTierApply'](0)
        self.assertEqual(self.sent[-1], ('room', 0, '/qqt pve-tier 9'))
        self.receive('1000001|9|10|9|1')
        self.assertEqual(self.ns['qqtAdventureTierByUin'][1000001], (9, 10, 9))
        self.assertTrue(self.enabled['UI.profile.pve.qqtTierSlider'])
        self.ns['qqtAdventureTierApply'](1)
        self.assertEqual(self.sent[-1], ('room', 0, '/qqt pve-tier off'))
        self.receive('1000001|-1|10|10|1')
        self.assertEqual(self.text['UI.profile.pve.pveLife'], '1700')

    def test_rejected_save_restores_committed_tier(self):
        self.ready(selected=8)
        self.move(0)
        self.ns['qqtAdventureTierApply'](0)
        self.receive('1000001|8|9|8|2')
        self.assertEqual(self.position, 8)
        self.assertEqual(self.text['UI.profile.pve.pveLife'], '1300')
        self.assertEqual(self.alerts[-1][0], '请结束对局后再调整')

    def click_action(self):
        self.ns['QQTAdventureTierApply'].OnClick(self.ns['QQTAdventureTierApply']())

    def test_one_button_applies_then_restores_real_hp_and_all_stats(self):
        self.detail.m_stGameInfo.m_dwExtPoint = 154000
        self.ready(real=10)
        self.assertFalse(self.shown['UI.profile.pve.qqtTierReset'])
        self.move(9)
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '应用')
        self.click_action()
        self.assertEqual(self.sent[-1][2], '/qqt pve-tier 9')
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '保存')
        self.click_action()
        self.assertEqual(len(self.sent), 2, 'pending action must not send twice')
        self.receive('1000001|9|10|9|1')
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '恢复')
        self.click_action()
        self.assertEqual(self.sent[-1][2], '/qqt pve-tier off')
        self.receive('1000001|-1|10|10|1')
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '应用')
        self.assertEqual(self.position, 10)
        self.assertEqual(self.text['UI.profile.pve.pveLife'], '1700')
        hp, bubbles, recovery, power, speed, projection = self.ns['qqtAdventureTierStats'][10]
        for name, width in (('pveBomb', bubbles * 118 // 9),
                            ('pveBombResume', int(118.0 / (2.0 * (recovery + 0.0001)))),
                            ('pvePower', power * 118 // 3500),
                            ('pveSpeed', speed * 118 // 8)):
            self.assertEqual(self.rects['UI.profile.pve.' + name], (0, 0, min(118, width), 12))

    def test_saved_override_shows_restore_when_profile_reopens(self):
        self.ready(selected=8)
        self.ns['qqtUpdateAdventureTierProfile']()
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '恢复')
        self.assertFalse(self.shown['UI.profile.pve.qqtTierReset'])
        self.click_action()
        self.assertEqual(self.sent[-1][2], '/qqt pve-tier off')

    def test_dragging_after_apply_can_save_another_tier(self):
        self.ready(selected=8)
        self.move(7)
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '应用')
        self.click_action()
        self.assertEqual(self.sent[-1][2], '/qqt pve-tier 7')
        self.receive('1000001|7|9|7|1')
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '恢复')
        self.move(9)
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '应用')
        self.move(7)
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '恢复')

    def test_rejected_restore_keeps_saved_hp_and_restore_action(self):
        self.ready(selected=8)
        self.click_action()
        self.receive('1000001|8|9|8|2')
        self.assertEqual(self.text['UI.profile.pve.pveLife'], '1300')
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '恢复')
        self.assertEqual(self.alerts[-1][0], '请结束对局后再调整')

    def test_apply_at_real_tier_still_allows_clearing_override(self):
        self.ready()
        self.click_action()
        self.receive('1000001|9|9|9|1')
        self.assertEqual(self.text['UI.profile.pve.qqtTierApply'], '恢复')
        self.click_action()
        self.assertEqual(self.sent[-1][2], '/qqt pve-tier off')

    def test_other_profiles_are_read_only_and_commands_never_target_other_accounts(self):
        self.detail.m_dwFriendUin = 1000002
        self.ns['qqtUpdateAdventureTierProfile']()
        self.ns['qqtAdventureTierApply'](0)
        self.assertEqual(self.sent, [])
        self.assertFalse(self.shown['UI.profile.pve.qqtTierSlider'])
        self.assertTrue(self.shown['UI.profile.pve.pveLevel'])

    def test_players_cannot_forge_private_state_or_unlock_higher_tiers(self):
        for source, name in ((1000001, '系统'), (0, '玩家')):
            self.assertEqual(self.receive('1000001|10|10|10|1', name, source), 0)
        for record in ('1000002|10|10|10|1', '1000001|10|9|10|1',
                       '1000001|41|9|9|1', '1000001|-2|9|9|1',
                       '1000001|x|9|9|1', '1000001|9|9|9|99',
                       '1000001|9|9|8|1'):
            self.assertEqual(self.receive(record), 1)
        self.assertEqual(self.ns['qqtAdventureTierByUin'], {})

    def test_level_zero_and_level_40_endpoints(self):
        self.ready(real=40)
        self.move(0)
        self.assertEqual(self.position, 0)
        self.assertEqual(self.text['UI.profile.pve.pveLife'], '300')
        self.move(40)
        self.assertEqual(self.position, 40)
        self.assertEqual(self.text['UI.profile.pve.pveLife'], '6000')
        self.ns['qqtAdventureTierDraw']()

    def test_lazy_receiver_does_not_request_records_until_ready(self):
        self.receiver_ready = False
        self.ns['qqtUpdateAdventureTierProfile']()
        self.assertEqual(self.sent, [])
        self.assertTrue(self.ns['qqtAdventureTierPending'])
        self.receiver_ready = True
        for unused in range(40): self.ns['qqtAdventureStateTick'](50)
        self.assertEqual(self.sent, [('lobby', 0, '/qqt pve-tier sync')])
        self.receive('1000001|-1|9|9|0')
        self.assertTrue(self.enabled['UI.profile.pve.qqtTierSlider'])

    def test_status_received_while_profile_hidden_enables_first_open(self):
        self.profile_visible = False
        self.ns['qqtAdventureStateEnter']()
        self.receive('1000001|-1|9|9|0')
        self.assertFalse(self.ns['qqtAdventureTierPending'])
        self.profile_visible = True
        self.ns['qqtUpdateAdventureTierProfile']()
        self.assertTrue(self.enabled['UI.profile.pve.qqtTierSlider'])
        self.assertEqual(len(self.sent), 1)

    def test_missing_receipt_retries_are_bounded_and_only_read_state(self):
        self.ready()
        self.move(8)
        self.ns['qqtAdventureTierApply'](0)
        for unused in range(200): self.ns['qqtAdventureStateTick'](50)
        self.assertEqual([message for _,_,message in self.sent], [
            '/qqt pve-tier sync', '/qqt pve-tier 8', '/qqt pve-tier sync', '/qqt pve-tier sync'])
        self.assertFalse(self.ns['qqtAdventureTierPending'])
        self.assertIn('超时', self.alerts[-1][0])
        self.receive('1000001|8|9|8|0')
        self.assertTrue(self.enabled['UI.profile.pve.qqtTierSlider'])

    def test_real_four_billion_courage_tier_record_enables_slider(self):
        self.detail.m_stGameInfo.m_dwExtPoint = 898707647
        self.ns['GetPVEData'] = lambda points: types.SimpleNamespace(m_unLevel=34)
        self.ns['qqtUpdateAdventureTierProfile']()
        self.receive('1000001|-1|34|34|0')
        self.assertTrue(self.enabled['UI.profile.pve.qqtTierSlider'])
        self.move(20)
        self.assertEqual(self.position, 20)
        self.assertEqual(self.limit, 34)

    def test_continuous_drag_previews_without_resetting_native_thumb(self):
        self.detail.m_stGameInfo.m_dwExtPoint = 898707647
        self.ns['GetPVEData'] = lambda points: types.SimpleNamespace(m_unLevel=34)
        self.ready(real=34)
        self.position_writes = self.range_writes = 0
        for level in (33, 28, 15, 0, 4, 18, 34):
            self.move(level)
            self.assertEqual(self.ns['qqtAdventureTierSelected'], level)
            self.assertEqual(self.text['UI.profile.pve.pveLife'], str(self.ns['qqtAdventureTierStats'][level][0]))
        self.assertEqual((self.position_writes, self.range_writes), (0, 0))
        self.assertEqual(self.ns['QQTAdventureTierSlider'].extendstyle, 0)
        self.assertEqual(self.alerts, [])
        self.assertNotIn('UI.profile.pve.qqtTierHint', self.shown)
        self.assertEqual(len(self.sent), 1, 'dragging only previews; Apply sends the write')


if __name__ == '__main__':
    unittest.main()

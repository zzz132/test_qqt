"""Exact courage display, server-source checks and stale-profile handling."""
import pathlib
import types
import unittest


class ProgressUITests(unittest.TestCase):
    def setUp(self):
        self.text = {}
        self.rects = {}
        self.visible = True
        self.detail = types.SimpleNamespace(m_dwFriendUin=1000001,
            m_stGameInfo=types.SimpleNamespace(m_dwExtPoint=1428326799))
        self.ns = {'long': int, 'qqtNativeFeatures': None,
            'uiPlayerInfoDlg': 'UI.profile', 'uiPveInfoDlg': 'UI.pve',
            'Win_GetCurScreen': lambda: 'room',
            'Win_IsVisible': lambda path: self.visible,
            'Win_SetText': lambda path, text: self.text.__setitem__(path, text),
            'Win_SetDrawTexRect': lambda path, *rect: self.rects.__setitem__(path, rect),
            'GetPlayerDetail': lambda: self.detail,
            'GetPVEData': lambda value: types.SimpleNamespace(m_unLevel=20, m_unBombNum=9)}
        path = pathlib.Path(__file__).parent / 'feature-ui/adventure_progress_fragment.py'
        exec(compile(path.read_text(encoding='utf-8'), str(path), 'exec'), self.ns)

    def send(self, record, name='系统', source=0):
        return self.ns['qqtReceiveAdventureProgress'](name, source, 'QQT_ADVENTURE_PROGRESS|' + record)

    def test_full_40_balance_and_bar(self):
        self.assertEqual(self.send('1000001|10000000000000|1428326799|40|47195712785|10000000000000'), 1)
        self.assertEqual(self.text['UI.pve.pveCourage'], '10000000000000')
        self.assertEqual(self.text['UI.pve.pveLevelLabel'], '40')
        self.assertEqual(self.rects['UI.pve.pveLevel'], (0, 0, 118, 12))
        self.assertEqual(self.rects['UI.pve.pveBomb'], (0, 0, 118, 12))

    def test_old_cap_record_still_renders_as_a_migration_sample(self):
        # A server from before the cap change sends 47195712785 as the last
        # field. It is still a valid level-40 balance and must keep displaying
        # the exact value instead of the encoded DWORD.
        self.assertEqual(self.send('1000001|47195712785|1428326799|40|47195712785|47195712785'), 1)
        self.assertEqual(self.text['UI.pve.pveCourage'], '47195712785')
        self.assertEqual(self.text['UI.pve.pveLevelLabel'], '40')

    def test_limits_match_the_reviewed_xml_source(self):
        import xml.etree.ElementTree as ET
        root = ET.parse(str(pathlib.Path(__file__).parent.parent / 'configs/adventure-progression.xml')).getroot()
        rows = list(root)
        self.assertEqual(self.ns['qqtAdventureMaximum'], int(root.attrib['maxCourage']))
        self.assertEqual(self.ns['qqtAdventureMinimum'], -int(rows[-1].attrib['point']))
        self.assertEqual(self.ns['qqtAdventureMaximum'], 10000000000000)
        self.assertEqual(self.ns['qqtAdventureMinimum'], -47195712785)

    def test_players_cannot_impersonate_reserved_source(self):
        record = '1000001|47195712785|1428326799|40|47195712785|47195712785'
        self.assertEqual(self.send(record, source=1000001), 0)
        self.assertEqual(self.send(record, name='玩家'), 0)
        self.assertEqual(self.ns['qqtAdventureProgressByUin'], {})

    def test_invalid_records_never_change_cache(self):
        for record in ('x|1|2|3|4|5', '0|1|1|0|0|572',
                '1|47195712786|1428326799|40|47195712785|47195712785',
                '1|47195712785|1428326799|39|47195712785|47195712785',
                '1|47195712785|1428326800|40|47195712785|47195712785',
                '1|1|1|0|2|572',
                '1|10000000000001|1428326799|40|47195712785|10000000000000',
                '1|10000000000000|1428326800|40|47195712785|10000000000000',
                '1|10000000000000|1428326799|40|47195712785|10000000000001',
                '1|100000000000000|1428326799|40|47195712785|10000000000000'):
            self.assertEqual(self.send(record), 1)
        self.assertEqual(self.ns['qqtAdventureProgressByUin'], {})

    def test_other_profiles_and_stale_projection_do_not_show_encoded_balance(self):
        self.send('1000002|47195712785|1428326799|40|47195712785|47195712785')
        self.assertEqual(self.text['UI.pve.pveCourage'], '正在读取勇气…')
        self.send('1000001|47195712785|1428326799|40|47195712785|47195712785')
        self.detail.m_stGameInfo.m_dwExtPoint = 928326799
        self.ns['qqtUpdateAdventureProfile']()
        self.assertEqual(self.text['UI.pve.pveCourage'], '正在读取勇气…')
        self.assertEqual(self.text['UI.pve.pveLevelLabel'], '35')

    def test_old_balances_unchanged_and_hidden_profiles_skipped(self):
        self.detail.m_stGameInfo.m_dwExtPoint = 3010000
        self.text['UI.pve.pveCourage'] = '3010000'
        self.ns['qqtUpdateAdventureProfile']()
        self.assertEqual(self.text['UI.pve.pveCourage'], '3010000')
        self.assertEqual(self.text['UI.pve.pveLevelLabel'], '20')
        self.visible = False
        self.text.clear()
        self.ns['qqtUpdateAdventureProfile']()
        self.assertEqual(self.text, {})

    def test_native_receipts_drain_on_ui_thread_without_broadcast_callback(self):
        self.detail.m_stGameInfo.m_dwExtPoint = 850000000
        legacy_spawn_receipts = []
        self.ns['qqtAdventureNoticeBuiltins'] = types.SimpleNamespace(
            qqtReceiveSeatSpawns=legacy_spawn_receipts.append)
        messages = ['QQT_SEAT_SPAWN|1|1|0,A1;1,A2',
                    'QQT_ADVENTURE_PROGRESS|1000001|4000000000|850000000|34|3000000000|4500000000',
                    'QQT_ADVENTURE_TIER|1000001|-1|34|34|0', '']
        self.ns['qqtNativeFeatures'] = types.SimpleNamespace(adventure_notice=lambda: messages.pop(0))
        tiers = []
        self.ns['qqtReceiveAdventureTier'] = lambda name, source, message: tiers.append((name,source,message))
        self.ns['qqtReceiveSpectator'] = lambda *args: 0
        self.ns['qqtReceiveFriendTrack'] = lambda *args: 0
        self.ns['qqtDrainAdventureNotices']()
        self.assertEqual(self.text['UI.pve.pveCourage'], '4000000000')
        self.assertEqual(tiers, [('系统',0,'QQT_ADVENTURE_TIER|1000001|-1|34|34|0')])
        self.assertEqual(legacy_spawn_receipts, [])
        self.assertEqual(messages, [])

    def test_negative_courage_is_exact_at_minimum_rank_and_repayment_replaces_cache(self):
        self.detail.m_stGameInfo.m_dwExtPoint = 0
        self.send('1000001|-12345|0|0|0|572')
        self.assertEqual(self.text['UI.pve.pveCourage'], '-12345')
        self.assertEqual(self.text['UI.pve.pveLevelLabel'], '0')
        self.assertEqual(self.rects['UI.pve.pveLevel'], (0, 0, 0, 12))
        self.send('1000001|0|0|0|0|572')
        self.assertEqual(self.text['UI.pve.pveCourage'], '0')
        self.detail.m_stGameInfo.m_dwExtPoint = 573
        self.send('1000001|573|573|1|573|1288')
        self.assertEqual(self.text['UI.pve.pveCourage'], '573')
        self.assertEqual(self.text['UI.pve.pveLevelLabel'], '1')

    def test_negative_courage_has_strict_bounds_source_and_unsigned_other_fields(self):
        self.detail.m_stGameInfo.m_dwExtPoint = 0
        for record in ('1000001|-47195712786|0|0|0|572',
                '1000001|-10000000000000|0|0|0|572',
                '1000001|-1|1|0|0|572', '1000001|-1|0|1|0|572',
                '1000001|-1|0|0|-1|572', '1000001|--1|0|0|0|572',
                '1000001|-1|0|0|0|1000', '-1|-1|0|0|0|572',
                '1000001|+1|1|0|0|572', '1000001|-１|0|0|0|572'):
            self.assertEqual(self.send(record), 1)
        self.assertEqual(self.send('1000001|-1|0|0|0|572', source=1000001), 0)
        self.assertEqual(self.ns['qqtAdventureProgressByUin'], {})
        self.send('1000001|-47195712785|0|0|0|572')
        self.assertEqual(self.text['UI.pve.pveCourage'], '-47195712785')

    def test_profile_switch_uses_the_target_account_and_discards_stale_debt_text(self):
        self.detail.m_stGameInfo.m_dwExtPoint = 0
        self.send('1000001|-1000|0|0|0|572')
        self.detail.m_dwFriendUin = 1000002
        self.ns['qqtUpdateAdventureProfile']()
        self.assertEqual(self.text['UI.pve.pveCourage'], '0')
        self.detail.m_dwFriendUin = 1000001
        self.ns['qqtUpdateAdventureProfile']()
        self.assertEqual(self.text['UI.pve.pveCourage'], '-1000')


if __name__ == '__main__':
    unittest.main()

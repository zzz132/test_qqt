"""Daily map visibility, authenticated replies, retries and server-day rollover."""
import builtins
import pathlib
import types
import unittest


class TodayAdventureUITests(unittest.TestCase):
    def setUp(self):
        self.saved = {name: getattr(builtins, name, None) for name in
                      ('qqtTodayAdventureState', 'qqtReceiveTodayAdventure', 'qqtDrainAdventureNotices')}
        if hasattr(builtins, 'qqtTodayAdventureState'):
            del builtins.qqtTodayAdventureState
        self.clock = 1700000000
        self.sent, self.text, self.visible, self.queue = [], {}, {}, []
        self.ns = {'long': int, 'TLabel': type('Label', (), {}),
                   'UI_children_room': types.SimpleNamespace(children=types.SimpleNamespace()),
                   'dt_center': 1, 'dt_vcenter': 2, 'GameType': 2,
                   'qqtRoomCurrentID': 7, 'GetLocalUin': lambda: 1000001,
                   'qqtNativeFeatures': types.SimpleNamespace(today_adventure_ready=lambda: True),
                   'RoomChat': lambda target, command: self.sent.append(command),
                   'qqtSendFeatureCommand': lambda target, command: self.sent.append(command),
                   'Win_ShowWidget': lambda path, value: self.visible.__setitem__(path, value),
                   'Win_SetText': lambda path, value: self.text.__setitem__(path, value)}
        root = pathlib.Path(__file__).parent / 'feature-ui'
        for name in ('today_adventure_fragment.py', 'today_adventure_room_fragment.py'):
            path = root / name
            exec(compile(path.read_text(encoding='utf-8'), str(path), 'exec'), self.ns)
        for name in ('qqtTodayTime', 'qqtTodayRoomTime'):
            self.ns[name] = types.SimpleNamespace(time=lambda: self.clock)
        builtins.qqtDrainAdventureNotices = self.drain
        self.state = builtins.qqtTodayAdventureState
        self.update = self.ns['qqtUpdateTodayAdventureRoom']
        self.path = 'UI.room.qqtTodayAdventure'

    def tearDown(self):
        for name, value in self.saved.items():
            if value is None:
                delattr(builtins, name)
            else:
                setattr(builtins, name, value)

    def drain(self):
        while self.queue:
            self.ns['qqtReceiveTodayAdventure']('系统', 0, self.queue.pop(0))

    def reply(self, route=3, remaining=60, request=None, source=0):
        if request is None:
            request = self.state['pending']
        message = 'QQT_ADVENTURE_TODAY|%d|20261004|%d|%d|%d' % (
            request, route, 1800000000, 1800000000 + remaining)
        return self.ns['qqtReceiveTodayAdventure']('系统', source, message)

    def test_room_label_and_no_per_frame_network_poll(self):
        self.update()
        self.assertEqual(self.sent, ['/qqt today-adventure sync 1'])
        self.assertTrue(self.visible[self.path])
        self.reply()
        for unused in range(100):
            self.update()
        self.assertEqual(self.text[self.path], '今日地图：机械王国')
        self.assertEqual(len(self.sent), 1)
        x, y, width, height = self.ns['QQTTodayAdventureLabel'].rect
        self.assertGreaterEqual(x, 633)
        self.assertGreaterEqual(y, 49)
        self.assertLessEqual(x + width, 790)
        self.assertLessEqual(y + height, 190)  # Inside the original map preview.

    def test_competitive_room_hides_label_and_does_not_query(self):
        self.ns['GameType'] = 1
        self.update()
        self.assertFalse(self.visible[self.path])
        self.assertEqual(self.sent, [])

    def test_lost_forest_is_accepted_and_named(self):
        self.update()
        self.reply(route=13)
        self.update()
        self.assertEqual(self.text[self.path], '今日地图：迷失森林')
        self.assertEqual(self.state['record'], (20261004, 13))

    def test_rollover_uses_server_remaining_time_despite_client_clock(self):
        self.clock = 42
        self.update()
        self.reply(route=4, remaining=1)
        self.update()
        self.assertIn('黑龙王国', self.text[self.path])
        self.clock += 1
        self.update()
        self.assertEqual(len(self.sent), 2)
        self.assertNotIn('黑龙王国', self.text[self.path])
        self.reply(route=12)
        self.update()
        self.assertEqual(self.text[self.path], '今日地图：永冬之巅')

    def test_spoofed_stale_or_malformed_replies_cannot_change_map(self):
        self.update()
        self.assertEqual(self.reply(source=123), 0)
        for route, remaining, request in ((1, 60, 1), (3, 0, 1), (3, 86401, 1), (3, 60, 999)):
            self.reply(route, remaining, request)
            self.assertIsNone(self.state['record'])
        receive = self.ns['qqtReceiveTodayAdventure']
        for payload in ('QQT_ADVENTURE_TODAY|1|a|3|1|2', 'QQT_ADVENTURE_TODAY|1|20261004|3|1', 'unrelated chat'):
            receive('系统', 0, payload)
        self.assertIsNone(self.state['record'])

    def test_retry_and_new_room_discard_stale_reply(self):
        self.update()
        self.clock += 14
        self.update()
        self.assertEqual(len(self.sent), 1)
        self.clock += 1
        self.update()
        self.assertEqual(len(self.sent), 2)
        self.ns['qqtRoomCurrentID'] = 8
        self.update()
        self.reply(request=2)
        self.assertIsNone(self.state['record'])
        self.reply(request=3, route=6)
        self.update()
        self.assertIn('迷之沙漠', self.text[self.path])

    def test_old_native_module_does_not_receive_unknown_machine_records(self):
        self.ns['qqtNativeFeatures'] = types.SimpleNamespace(adventure_notice_ready=lambda: True)
        self.update()
        self.assertEqual(self.sent, [])
        self.assertEqual(self.text[self.path], '今日地图：请更新客户端')


if __name__ == '__main__':
    unittest.main()

"""Check native section teardown ordering without claiming visual acceptance."""
import pathlib
import unittest


class SectionReentryTests(unittest.TestCase):
    def setup_namespace(self, fail=False):
        calls = []
        class Channel:
            def login(self, *args):
                calls.append(('login', self, args))
                return 'native-result'
        def logout(account):
            calls.append(('logout', account))
            if fail:
                raise RuntimeError('teardown failed')
        ns = {'Channel': Channel, 'LogoutSection': logout,
              'qqtAdventureProgressByUin': {1000001: 'previous-section-value'}}
        source = pathlib.Path(__file__).parent / 'feature-ui/uiSelSect.py'
        exec(compile(source.read_text(encoding='utf-8'), str(source), 'exec'), ns)
        channel = Channel()
        channel.progress_cache = ns['qqtAdventureProgressByUin']
        return channel, calls

    def test_each_entry_cleans_before_login_and_preserves_arguments(self):
        channel, calls = self.setup_namespace()
        for area in (0, 1, 0):
            self.assertEqual(channel.login(1000001, 2, area, 3), 'native-result')
            self.assertEqual(calls[-2:], [('logout', 1000001),
                                         ('login', channel, (1000001, 2, area, 3))])
            self.assertEqual(channel.progress_cache, {})
            self.assertEqual(channel.login.__globals__['chIdx'], 2)
            self.assertEqual(channel.login.__globals__['areaIdx'], area)

    def test_cleanup_failure_does_not_open_second_section(self):
        channel, calls = self.setup_namespace(True)
        with self.assertRaises(RuntimeError):
            channel.login(1000001, 2, 0, 3)
        self.assertEqual(calls, [('logout', 1000001)])


if __name__ == '__main__':
    unittest.main()

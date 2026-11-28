"""Execute the menu callback with isolated OS/UI doubles; never open a browser."""
import importlib.util
from pathlib import Path
from types import SimpleNamespace
import unittest
from unittest.mock import Mock, patch

from ui_command_test_support import compile_payload_for_python3

ROOT = Path(__file__).resolve().parents[1]
FRAGMENT = ROOT / 'scripts/feature-ui/official_website_fragment.py'
spec = importlib.util.spec_from_file_location('website_composition', ROOT / 'scripts/patch-python23-feature-ui.py')
composition = importlib.util.module_from_spec(spec)
spec.loader.exec_module(composition)


class WebsiteUI(unittest.TestCase):
    def setUp(self):
        self.calls = []
        # Keep these logic tests portable; the separate Python 2.3 test checks
        # the client's real built-in nt module and can open a real browser.
        native = patch.dict('sys.modules', {'nt': SimpleNamespace(startfile=Mock())})
        native.start()
        self.addCleanup(native.stop)
        def original(*args):
            self.fail('retired internal browser callback ran')
        self.button = SimpleNamespace(OnClick=original)
        self.help_button = SimpleNamespace(OnClick=original)
        menu = SimpleNamespace(QQTWebBtn=self.button, helpBtn=self.help_button)
        self.ns = dict(UI=SimpleNamespace(children=SimpleNamespace(menuDlg=SimpleNamespace(children=menu))),
                       uiMenuDlg='UI.menuDlg',
                       Win_ShowWidget=lambda *args: self.calls.append(('widget',) + args),
                       ui_msgBox=lambda *args: self.calls.append(('layout',) + args),
                       Win_ShowMsgBox=lambda *args: self.calls.append(('message',) + args))
        self.original = original
        exec(compile(FRAGMENT.read_text(encoding='utf-8'), str(FRAGMENT), 'exec'), self.ns)

    def test_only_original_official_button_is_rebound(self):
        self.assertIs(self.button.OnClick, self.ns['qqtOpenOfficialWebsite'])
        self.assertIs(self.help_button.OnClick, self.original)

    def test_lobby_and_room_click_open_fixed_url_without_scene_or_room_calls(self):
        # No GotoUIScreen, LeaveRoom, JumpHelpWeb or ui_jumpWeb is available:
        # entering any of those paths fails this actual callback execution.
        for scene in ('selRoom', 'room'):
            with self.subTest(scene=scene), patch('nt.startfile') as open_browser:
                self.ns['currentScreen'] = scene
                self.ns['currentRoom'] = 42
                self.assertEqual(self.button.OnClick('UI.menuDlg.QQTWebBtn'), 1)
                open_browser.assert_called_once_with('http://forum.hjqqt.com/')
                self.assertEqual((self.ns['currentScreen'], self.ns['currentRoom']), (scene, 42))
        self.assertEqual(self.calls, [('widget', 'UI.menuDlg', 0)] * 2)

    def test_browser_launch_failure_has_actionable_message(self):
        with patch('nt.startfile', side_effect=OSError('no association')):
            self.assertEqual(self.button.OnClick(None), 0)
        self.assertEqual(self.calls[1], ('layout', 2))
        message = self.calls[2]
        self.assertEqual(message[0], 'message')
        self.assertIn('默认浏览器', message[1])
        self.assertIn('http://forum.hjqqt.com/', message[1])
        self.assertEqual(message[-1], -1)

    def test_missing_nt_capability_reports_failure(self):
        with patch.dict('sys.modules', {'nt': SimpleNamespace()}):
            self.assertEqual(self.button.OnClick(None), 0)
        self.assertEqual(self.calls[-1][0], 'message')

    def test_callback_does_not_require_os_module(self):
        with patch.dict('sys.modules', {'os': None}), patch('nt.startfile') as open_browser:
            self.assertEqual(self.button.OnClick(None), 1)
        open_browser.assert_called_once_with('http://forum.hjqqt.com/')

    def test_release_composition_contains_binding_and_main_payload_compiles(self):
        main = composition.source_text_for(ROOT / 'scripts/feature-ui/uiMain.py')
        self.assertEqual(main.count('UI.children.menuDlg.children.QQTWebBtn.OnClick = qqtOpenOfficialWebsite'), 1)
        payload = composition.payload_for(ROOT / 'scripts/feature-ui/uiMain.py')
        compile_payload_for_python3(payload, 'uiMain')


if __name__ == '__main__':
    unittest.main()

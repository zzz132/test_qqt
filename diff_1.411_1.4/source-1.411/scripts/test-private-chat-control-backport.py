"""Exercise old control-source upgrades with synthetic payloads, no game files."""
import ast
import importlib.util
from pathlib import Path
from types import SimpleNamespace
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('chat_backport', ROOT / 'scripts/patch-private-chat-control-leak.py')
backport = importlib.util.module_from_spec(spec)
spec.loader.exec_module(backport)

LEGACY = b'''# QQT_FEATURE_UI_V1
unrelated_before = 'preserve this'

def qqtAdventureTierSend(value):
    if not qqtAdventureNoticeReady():
        return 0
    if value == 'status':
        value = 'sync'
    if Win_GetCurScreen() == 'room':
        RoomChat(0, '/qqt pve-tier ' + value)
    else:
        SectionChat(0, '/qqt pve-tier ' + value)
    return 1

unrelated_after = 'preserve this too'
'''
RESET = LEGACY.replace(b"    if Win_GetCurScreen() == 'room':", b"    SetWisperPlayer(0, '')\n    SectionChat(0, '/kinchat off')\n    if Win_GetCurScreen() == 'room':")


class ChatBackport(unittest.TestCase):
    def context(self, native, scene='selRoom', whisper=99, family=7):
        self.state = dict(draft='整段文字 pasted unsent message', whisper=whisper, family=family,
                          screen=scene, room=38)
        def forbidden(*args):
            self.state['draft'] = ''
            self.fail('control used a human-chat setter or sender')
        return dict(long=int, GetLocalUin=lambda: 7, qqtAdventureNoticeReady=lambda: 1,
                    Win_GetCurScreen=lambda: scene, SetWisperPlayer=forbidden,
                    SectionChat=forbidden, RoomChat=forbidden, ChangeChatMode=forbidden)

    def test_original_and_previously_patched_payloads_are_safe_and_idempotent(self):
        for old in (LEGACY, RESET):
            with self.subTest(previous_reset=old == RESET):
                new, meta = backport.patch_payload(old, 'uiMain.pyc')
                self.assertTrue(meta['changed'])
                self.assertEqual(meta['inserted_legacy_destination_reset_calls'], 0)
                self.assertNotIn(b'SetWisperPlayer(', new)
                self.assertNotIn(b'SectionChat(', new)
                self.assertNotIn(b'RoomChat(', new)
                self.assertIn(b"unrelated_before = 'preserve this'", new)
                self.assertTrue(new.endswith(b"unrelated_after = 'preserve this too'\n"))
                second, meta = backport.patch_payload(new, 'uiMain.pyc')
                self.assertEqual(new, second)
                self.assertFalse(meta['changed'])
                ast.parse(new)

    def test_existing_old_shared_helper_is_replaced_once(self):
        old = b"def qqtSendFeatureCommand(where, text):\n    SetWisperPlayer(0, '')\n    return 1\n\n" + LEGACY
        new, meta = backport.patch_payload(old, 'uiMain.pyc')
        self.assertEqual(new.count(b'def qqtSendFeatureCommand('), 1)
        self.assertNotIn(b'SetWisperPlayer(', new)
        self.assertEqual(meta['updated_shared_feature_sender'], 1)

    def test_repeated_queries_preserve_draft_and_routes_in_lobby_and_room(self):
        source, _ = backport.patch_payload(RESET, 'uiMain.pyc')
        for scene in ('selRoom', 'room'):
            for whisper, family in ((0, 0), (99, 0), (0, 7), (99, 7)):
                with self.subTest(scene=scene, whisper=whisper, family=family):
                    sends = []
                    native = SimpleNamespace(feature_command_preserve_chat=lambda *args: sends.append(args) or 1,
                                             feature_command=lambda *args: self.fail('preferred API ignored'))
                    ns = self.context(native, scene, whisper, family)
                    before = dict(self.state)
                    exec(compile(source, 'patched-source', 'exec'), ns)
                    with patch.dict('sys.modules', {'qqtfeatures': native}):
                        for unused in range(60):
                            self.assertEqual(ns['qqtAdventureTierSend']('status'), 1)
                            self.assertEqual(self.state, before)
                    self.assertEqual(sends, [(int(scene == 'room'), '/qqt pve-tier sync')] * 60)

    def test_missing_or_rejected_native_api_never_resets_or_uses_human_chat(self):
        source, _ = backport.patch_payload(LEGACY, 'uiMain.pyc')
        for native in (SimpleNamespace(), SimpleNamespace(feature_command=lambda *args: 0),
                       SimpleNamespace(feature_command_preserve_chat=lambda *args: 0)):
            with self.subTest(native=native):
                ns = self.context(native)
                before = dict(self.state)
                exec(compile(source, 'patched-source', 'exec'), ns)
                with patch.dict('sys.modules', {'qqtfeatures': native}):
                    self.assertEqual(ns['qqtAdventureTierSend']('status'), 0)
                self.assertEqual(self.state, before)

    def test_current_source_and_account_guard_preserve_draft(self):
        native = SimpleNamespace(feature_command_preserve_chat=lambda *args: self.fail('wrong account sent'))
        ns = self.context(native)
        exec(compile(backport.reviewed_source('feature_commands_fragment.py'), 'sender', 'exec'), ns)
        before = dict(self.state)
        with patch.dict('sys.modules', {'qqtfeatures': native}):
            self.assertEqual(ns['qqtSendFeatureCommand'](0, '/qqt screen status', 8), 0)
        self.assertEqual(self.state, before)

    def test_return_key_sends_chat_once_without_refreshing_adventure(self):
        source = b'''# QQT_FEATURE_UI_V1
def qqtWelcomeLobbyEnter():
    qqtPetSaleSyncAccount()
    qqtOriginalLobbyEnter()
    qqtAdventureStateEnter()
    qqtEnsureAdventureProgress()
    qqtTryShowWelcomeNotice()

unrelated = 1
'''
        result, meta = backport.patch_payload(source, 'uiSelRoom.pyc')
        self.assertEqual(meta['removed_return_key_sync_calls'], 1)
        calls = []
        ns = dict(qqtPetSaleSyncAccount=lambda: None,
                  qqtOriginalLobbyEnter=lambda: calls.append('send'),
                  qqtAdventureStateEnter=lambda: self.fail('Return queried state'),
                  qqtEnsureAdventureProgress=lambda: None, qqtTryShowWelcomeNotice=lambda: None)
        exec(result, ns)
        for unused in range(50):
            ns['qqtWelcomeLobbyEnter']()
        self.assertEqual(calls, ['send'] * 50)
        self.assertEqual(backport.patch_payload(result, 'uiSelRoom.pyc')[0], result)

    def test_unknown_and_ambiguous_payloads_rejected(self):
        for source, module in ((LEGACY, 'unknown.pyc'),
                               (LEGACY + LEGACY, 'uiMain.pyc'),
                               (b'# absent callback', 'uiMain.pyc')):
            with self.subTest(module=module), self.assertRaises(ValueError):
                backport.patch_payload(source, module)


if __name__ == '__main__':
    unittest.main()

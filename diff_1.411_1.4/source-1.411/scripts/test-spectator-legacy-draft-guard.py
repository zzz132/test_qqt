"""The compatibility append must preserve edits around the old synchronous sender."""
from pathlib import Path
import unittest

SOURCE = Path(__file__).parent/'feature-ui/spectator_legacy_draft_guard_fragment.py'


class LegacyDraftGuard(unittest.TestCase):
    def setUp(self):
        self.scene = 'selRoom'
        self.account = 7
        self.path = 'UI.selRoom.chatArea.chatEdit'
        self.edits = {self.path: 'unsubmitted pasted message', 'UI.room.chatArea.chatEdit': 'room draft'}
        self.commands = []
        def legacy(command):
            self.commands.append(command)
            for path in self.edits:
                self.edits[path] = ''
            return 1
        self.ns = dict(long=int, Win_GetCurScreen=lambda: self.scene, GetLocalUin=lambda: self.account,
            Win_GetText=lambda path: self.edits[path],
            Win_SetText=lambda path, value: self.edits.__setitem__(path, value),
            qqtScreenCommand=legacy)
        exec(compile(SOURCE.read_text(encoding='utf-8'), str(SOURCE), 'exec'), self.ns)

    def test_lobby_status_watch_and_off_preserve_the_current_edit(self):
        for command in ['/qqt screen status', '/qqt screen watch 63', '/qqt screen off']:
            self.assertEqual(self.ns['qqtScreenCommand'](command), 1)
            self.assertEqual(self.edits[self.path], 'unsubmitted pasted message')
        self.assertEqual(len(self.commands), 3)

    def test_room_command_preserves_room_edit(self):
        self.scene = 'room'
        self.assertEqual(self.ns['qqtScreenCommand']('/qqt screen off'), 1)
        self.assertEqual(self.edits['UI.room.chatArea.chatEdit'], 'room draft')

    def test_an_exception_still_restores_draft_without_hiding_the_failure(self):
        def failed(command):
            self.edits[self.path] = ''
            raise RuntimeError('native send failure')
        self.ns['qqtLegacySpectatorCommand'] = failed
        with self.assertRaisesRegex(RuntimeError, 'native send failure'):
            self.ns['qqtScreenCommand']('/qqt screen status')
        self.assertEqual(self.edits[self.path], 'unsubmitted pasted message')

    def test_account_or_scene_transition_does_not_restore_an_old_draft(self):
        for changed in ['account', 'scene']:
            self.setUp()
            def changed_sender(command):
                self.edits[self.path] = 'new context text'
                if changed == 'account': self.account = 8
                else: self.scene = 'login'
                return 0
            self.ns['qqtLegacySpectatorCommand'] = changed_sender
            self.assertEqual(self.ns['qqtScreenCommand']('/qqt screen status'), 0)
            self.assertEqual(self.edits[self.path], 'new context text')

    def test_game_publisher_has_no_visible_chat_edit_access(self):
        self.scene = 'game'
        self.ns['Win_GetText'] = lambda path: self.fail('inactive edit read')
        self.ns['Win_SetText'] = lambda *args: self.fail('inactive edit write')
        self.assertEqual(self.ns['qqtScreenCommand']('/qqt screen source'), 1)
        self.assertEqual(self.commands, ['/qqt screen source'])


if __name__ == '__main__':
    unittest.main()

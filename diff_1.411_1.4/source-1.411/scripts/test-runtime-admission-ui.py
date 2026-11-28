"""Exercise startup admission and scan-free game entry using inert UI fakes."""
import importlib.util
import pathlib
import struct
import sys
import tempfile
import types
import unittest
from unittest.mock import patch

ROOT = pathlib.Path(__file__).resolve().parents[1]
UI = ROOT / 'scripts/feature-ui'


class Native:
    def __init__(self):
        self.state = 2
        self.fresh = 0
        self.notices = []
        self.memory_state = 2
        self.exports = 0

    def runtime_admission(self, fresh):
        if fresh:
            self.fresh += 1
            self.state = 1
        return self.state

    def runtime_memory_status(self):
        return self.memory_state

    def runtime_memory_export(self):
        self.exports += 1
        return 1

    def runtime_admission_notice(self, state):
        self.notices.append(state)


def main_namespace(native):
    events = []
    screen = ['login']
    builtins = types.SimpleNamespace()
    class Main:
        children = types.SimpleNamespace()
        OnInit = lambda: events.append('original_main_init')
    ns = dict(UI=Main, TDlg=object, TLabel=object, TStatic=object, dt_center=1,
              Win_Timer=lambda *args: events.append(('timer',) + args),
              Win_ShowWidget=lambda *args: events.append(('show',) + args),
              Win_SetText=lambda *args: events.append(('text',) + args),
              ui_setCapture=lambda *args: events.append(('capture',) + args),
              Win_GetCurScreen=lambda: screen[0], Quit=lambda: events.append('quit'))
    source = (UI / 'runtime_admission_fragment.py').read_text(encoding='utf-8')
    with patch.dict(sys.modules, {'__builtin__': builtins, 'qqtfeatures': native}):
        exec(compile(source, 'runtime-main', 'exec'), ns)
    return ns, native, builtins, screen, events


class AdmissionUI(unittest.TestCase):
    def test_game_and_room_install_no_monitor_or_exit_handler(self):
        native = Native()
        ns, _, builtins, screen, events = main_namespace(native)
        class Game:
            OnSelfShow = lambda: events.append('original_game_show')
        game = dict(UI_children_game=Game, Quit=lambda: events.append('quit'))
        with patch.dict(sys.modules, {'__builtin__': builtins, 'qqtfeatures': native}):
            exec(compile((UI/'runtime_admission_game_fragment.py').read_text(encoding='utf-8'), 'runtime-game', 'exec'), game)
            ns['UI'].OnInit()
            startup_scans = native.fresh
            for current_screen in ('room', 'game', 'room', 'game'):
                screen[0] = current_screen
                Game.OnSelfShow()
                for state in range(10):
                    native.memory_state = state
                    Game.OnSelfShow()
            self.assertEqual(native.fresh, startup_scans)
        self.assertNotIn('quit', events)
        self.assertEqual(native.notices, [])
        self.assertEqual(native.exports, 0)
        self.assertFalse(any(isinstance(e, tuple) and e[0] == 'timer' for e in events))
        self.assertFalse(any(isinstance(e,tuple) and e[0]=='show' and e[2] for e in events))

    def test_startup_missing_native_api_does_not_install_game_work(self):
        native = types.SimpleNamespace()
        ns, _, builtins, screen, events = main_namespace(native)
        with patch.dict(sys.modules, {'__builtin__': builtins, 'qqtfeatures': native}):
            screen[0] = 'game'
            ns['UI'].OnInit()
        self.assertNotIn('qqtAdmissionTick', ns)
        self.assertNotIn('qqtAdmissionBeginGame', ns)
        self.assertFalse(hasattr(ns['UI'].children, 'qqtRuntimeAdmissionTimer'))
        self.assertFalse(any(isinstance(e, tuple) and e[0] == 'timer' for e in events))
        self.assertNotIn('quit', events)

    def test_login_only_submits_after_clear_and_does_not_queue_password(self):
        spec = importlib.util.spec_from_file_location('login_fixture', ROOT/'scripts/test-login-inventory-ui.py')
        fixture = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(fixture)
        ns, _, _, writes, calls = fixture.login_namespace()
        # The isolated legacy fixture stops before widget assignments. Model
        # the assignment the full original payload performs before this suffix.
        ns['UI_children_login'].children.loginDlg.children.confirmBtn.OnClick = ns['qqtNativeLoginClick']
        builtins = types.SimpleNamespace()
        with patch.dict(sys.modules, {'__builtin__': builtins}):
            exec(compile((UI/'runtime_admission_login_fragment.py').read_text(encoding='utf-8'), 'runtime-login', 'exec'), ns)
        for state in (1, 3, 4, 99):
            ns['qqtNativeFeatures'].runtime_admission = lambda _, value=state: value
            ns['qqtAdmissionLoginClick'](None)
            self.assertEqual(builtins.qqtAdmissionLauncherLogin(1000001, '123456'),
                             state if state in (1, 3, 4) else 4)
            self.assertIsNone(ns['qqtPendingLogin'])
            self.assertEqual(calls, [])
            self.assertEqual(writes, [])
        ns['qqtNativeFeatures'].runtime_admission = lambda _: 2
        self.assertEqual(builtins.qqtAdmissionLauncherLogin(1000001, '123456'), 2)
        self.assertEqual(calls, ['submit'])

    def test_complete_payload_generator_retains_startup_and_removes_game_guard(self):
        spec = importlib.util.spec_from_file_location('feature_generator', ROOT/'scripts/patch-python23-feature-ui.py')
        generator = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(generator)
        for name, marker in [('uiMain', 'qqtAdmissionStatus'), ('uiGame', 'qqtAdmissionGameInstalled'), ('uiLogin', 'qqtAdmissionLoginStatus')]:
            payload = generator.payload_for(UI/(name+'.py'))
            self.assertTrue(payload.isascii())
            self.assertIn(marker.encode(), payload)
            self.assertNotIn(b'qqtAdmissionTick', payload)
            self.assertNotIn(b'qqtAdmissionGameShow', payload)
        # These source fragments deliberately use syntax available in Python
        # 2.3; this Python 3 fixture is not native-interpreter acceptance.
        for name in ('runtime_admission_fragment.py', 'runtime_admission_game_fragment.py'):
            compile((UI/name).read_text(encoding='utf-8'), name, 'exec')

    def test_full_payload_and_incremental_suffix_can_never_wrap_twice(self):
        native = Native()
        ns, _, builtins, screen, events = main_namespace(native)
        class Game:
            OnSelfShow = lambda: events.append('original_game_show')
        game = dict(UI_children_game=Game, Quit=lambda: events.append('quit'))
        with patch.dict(sys.modules, {'__builtin__': builtins, 'qqtfeatures': native}):
            exec(compile((UI/'runtime_admission_fragment.py').read_text(encoding='utf-8'), 'runtime-main-again', 'exec'), ns)
            source = compile((UI/'runtime_admission_game_fragment.py').read_text(encoding='utf-8'), 'runtime-game-again', 'exec')
            exec(source, game)
            exec(source, game)
            ns['UI'].OnInit()
            screen[0] = 'game'
            Game.OnSelfShow()
        self.assertEqual(events.count('original_main_init'), 1)
        self.assertEqual(events.count('original_game_show'), 1)
        self.assertEqual(native.fresh, 1)
        self.assertNotIn('quit', events)

        spec = importlib.util.spec_from_file_location('login_repeat_fixture', ROOT/'scripts/test-login-inventory-ui.py')
        fixture = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(fixture)
        login, _, _, _, calls = fixture.login_namespace()
        login['UI_children_login'].children.loginDlg.children.confirmBtn.OnClick = login['qqtNativeLoginClick']
        source = compile((UI/'runtime_admission_login_fragment.py').read_text(encoding='utf-8'), 'runtime-login-again', 'exec')
        with patch.dict(sys.modules, {'__builtin__': types.SimpleNamespace()}):
            exec(source, login)
            exec(source, login)
        login['qqtNativeFeatures'].runtime_admission = lambda _: 2
        login['qqtAdmissionLoginClick'](None)
        self.assertEqual(calls, ['submit'])

    def test_incremental_pyc_preserves_old_bytes_and_is_idempotent(self):
        prepare = self.preparer()
        for name, filename in prepare.FRAGMENTS.items():
            with self.subTest(module=name), tempfile.TemporaryDirectory() as directory:
                target = pathlib.Path(directory)/(name+'.pyc')
                original = self.pyc_fixture(prepare, [b'local art and existing event payload'])
                target.write_bytes(original)
                result = prepare.append_fragment(target, UI/filename)
                self.assertEqual(result['status'], 'suffix_appended')
                self.assertTrue(result['original_code_and_constants_preserved'])
                once = target.read_bytes()
                self.assertEqual(prepare.append_fragment(target, UI/filename)['status'], 'already_current')
                self.assertEqual(target.read_bytes(), once)

    def test_pyc_already_built_from_full_source_does_not_wrap_twice(self):
        prepare = self.preparer()
        for name, filename in prepare.FRAGMENTS.items():
            with self.subTest(module=name), tempfile.TemporaryDirectory() as directory:
                target = pathlib.Path(directory)/(name+'.pyc')
                payload = prepare.feature.payload_for(UI/(name+'.py'))
                original = self.pyc_fixture(prepare, [payload])
                target.write_bytes(original)
                self.assertEqual(prepare.append_fragment(target, UI/filename)['status'], 'already_current')
                self.assertEqual(target.read_bytes(), original)

    def test_pyc_other_or_ambiguous_admission_logic_is_not_replaced(self):
        prepare = self.preparer()
        fragment = UI/'runtime_admission_fragment.py'
        for constants in ([b'# QQT_RUNTIME_ADMISSION_SUFFIX_V1\nold'],
                          [b'# QQT_RUNTIME_ADMISSION_LOGIC_V1 uiMain\nold'],
                          [b'# QQT_RUNTIME_ADMISSION_LOGIC_V1 uiMain\nold']*2,
                          [prepare.feature.payload_for(UI/'uiMain.py') + b'\n# unknown appended logic']):
            with self.subTest(constants=len(constants)), tempfile.TemporaryDirectory() as directory:
                target = pathlib.Path(directory)/'uiMain.pyc'
                original = self.pyc_fixture(prepare, constants)
                target.write_bytes(original)
                with self.assertRaises(RuntimeError): prepare.append_fragment(target, fragment)
                self.assertEqual(target.read_bytes(), original)

    @staticmethod
    def preparer():
        spec = importlib.util.spec_from_file_location('admission_prepare_fixture', ROOT/'scripts/prepare-runtime-admission-client.py')
        module = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(module)
        return module

    @staticmethod
    def pyc_fixture(prepare, strings):
        from xdis.magics import by_version
        op = prepare.get_opcode_module((2, 3))
        emit, marshal = prepare.writer.emit, prepare.writer.marshal_value
        code = emit(op.opmap, 'LOAD_CONST', 0) + emit(op.opmap, 'RETURN_VALUE')
        empty = b'(' + struct.pack('<i', 0)
        return (by_version['2.3'] + struct.pack('<i', 0) + b'c' + struct.pack('<4i', 0, 0, 3, 0)
                + marshal(code) + b'(' + struct.pack('<i', len(strings)+1) + b'N'
                + b''.join(marshal(value) for value in strings) + empty*4
                + marshal(b'fixture.py') + marshal(b'<module>') + struct.pack('<i', 1) + marshal(b''))


if __name__ == '__main__':
    unittest.main()

#!/usr/bin/env python3
"""Verify the adventure-practice pseudo-secondary latency entry.

The UI callbacks are executed with native/UI doubles in Python 3 and again in
the retail Python 2.3 interpreter. The full uiMain payload is compiled by the
same Python 2.3 module, so Python 3 syntax acceptance cannot mask a regression.
No client, plugin, account or service is started.
"""
import argparse
import ast
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import sys
import unittest

ROOT = Path(__file__).resolve().parents[1]
UI_MAIN = ROOT / 'scripts/feature-ui/uiMain.py'
DEFAULT_DLL = (ROOT.parents[2] / '本地测试包-20261029/runtime/client-patched/python23.dll')
POWERSHELL = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'

FUNCTIONS = (
    'qqtPracticeLatencyValue', 'qqtPracticeLatencyIndexFor',
    'qqtApplyPracticeLatency', 'qqtPracticeSelectLatency',
    'qqtPracticeCycleLatency', 'qqtTogglePracticePeer',
    'qqtResetPracticePeer', 'qqtPracticeAdvance',
    'qqtPracticeDriveTransition', 'qqtUpdatePracticeControls',
    'qqtEnterPractice',
)
ASSIGNMENTS = (
    'qqtPracticeLatencyOptions', 'qqtPracticeLatencyDefault',
    'qqtPracticeLatencyIndex', 'qqtPracticePeerOn', 'qqtPracticePeerLast',
    'qqtPracticePeerNote',
)


def source_and_code(path):
    source = path.read_text(encoding='utf-8')
    tree = ast.parse(source)
    found, parts = set(), []
    for node in tree.body:
        if isinstance(node, ast.FunctionDef) and node.name in FUNCTIONS:
            found.add(node.name)
            parts.append(ast.get_source_segment(source, node))
        elif isinstance(node, ast.Assign) and any(
                isinstance(t, ast.Name) and t.id in ASSIGNMENTS for t in node.targets):
            found.update(t.id for t in node.targets if isinstance(t, ast.Name))
            parts.append(ast.get_source_segment(source, node))
    missing = sorted((set(FUNCTIONS) | set(ASSIGNMENTS)) - found)
    if missing:
        raise AssertionError('missing practice UI source: %s' % ', '.join(missing))
    return source, '\n\n'.join(parts)


class Native:
    """Records every native practice call and keeps the status tuple honest."""
    def __init__(self, state):
        self.state = list(state)
        self.calls = []
        self.accept = 1
        self.setup_ok = 1
        self.character_ok = 1

    def practice_status(self):
        self.calls.append(('status',))
        return tuple(self.state)

    def practice_latency(self, value):
        self.calls.append(('latency', value))
        if not self.accept:
            return 0
        self.state[4] = value
        return 1

    def practice_control(self, option, enabled):
        self.calls.append(('control', option, enabled))
        self.state[2 + option] = enabled
        return 1

    def practice_setup(self, map_id, adventure, level, rule, *rest):
        self.calls.append(('setup', map_id, adventure, level, rule) + rest)
        if not self.setup_ok:
            return 0
        self.state = [1, 1, 0, 0, 0, self.state[5]]
        return 1

    def practice_character(self, role):
        self.calls.append(('character', role))
        return self.character_ok

    def practice_stage_status(self):
        return (1, 0, 1, 0)


class Harness:
    def __init__(self):
        self.texts, self.shown, self.visible, self.focus = {}, {}, {}, []
        self.calls = []
        self.screen = 'game'
        native = Native((1, 1, 0, 0, 0, 1))
        self.native = native
        outer = self

        def set_text(path, value):
            outer.calls.append(('text', path, value))
            outer.texts[path] = value

        def show(path, value):
            outer.calls.append(('show', path, value))
            outer.shown[path] = value
            outer.visible[path] = value

        self.ns = {
            '__name__': 'practice_peer_fixture',
            'qqtNativeFeatures': native,
            'Win_SetText': set_text,
            'Win_ShowWidget': show,
            'Win_IsVisible': lambda path: outer.visible.get(path, 0),
            'Win_SetFocus': lambda *args: outer.focus.append(args),
            'Win_GetCurScreen': lambda: outer.screen,
            'qqtPracticeStages': [[1601, 'mapA'], [1602, 'mapB'], [1603, 'mapC']],
            'qqtPracticeStage': 0,
            'qqtPracticeTransition': None,
            'qqtPracticeRestore': None,
            'qqtPracticeExpanded': 0,
            'qqtPracticeLevel': 20,
            'qqtPracticeMaps': [[1601, 'mapA']],
            'qqtPracticeSelected': 0,
            'qqtPracticeCategory': 1,
            'qqtPracticeRoles': ((1, 'xwk'),),
            'qqtPracticeRoleIndex': 0,
            'qqtPracticeNativeRule': lambda row: 0,
            'qqtPracticeObjectiveCells': lambda row: None,
            'DisableEnterRoom': lambda: outer.calls.append(('disable',)),
            'sc_beginFreePractice': lambda: outer.calls.append(('begin',)),
            'LeaveGame': lambda: outer.calls.append(('leave',)),
        }
        _, code = source_and_code(UI_MAIN)
        exec(compile(code, str(UI_MAIN), 'exec'), self.ns)

    def call(self, name, *args):
        return self.ns[name](*args)

    def native_calls(self, kind):
        return [c for c in self.native.calls if c[0] == kind]

    def clear(self):
        self.calls[:] = []
        self.texts.clear()
        self.focus[:] = []
        self.native.calls[:] = []


class PracticePeerUi(unittest.TestCase):
    def setUp(self):
        self.h = Harness()

    def test_presets_stay_in_the_native_zero_to_two_second_window(self):
        options = self.h.ns['qqtPracticeLatencyOptions']
        self.assertEqual(options, (0, 35, 50, 100, 200, 500, 1000, 2000))
        self.assertEqual(options[0], 0)
        self.assertEqual(self.h.ns['qqtPracticeLatencyValue'](), 35)
        self.assertEqual(self.h.ns['qqtPracticeLatencyIndexFor'](500), 5)
        self.assertEqual(self.h.ns['qqtPracticeLatencyIndexFor'](250), -1)
        # The settings rows must stay inside the existing right-hand strip.
        source, _ = source_and_code(UI_MAIN)
        self.assertIn("sc_drawBar(599, 401, 190, 28", source)
        self.assertNotIn("'存档'", source)
        self.assertNotIn("'回放'", source)

    def test_gate_rejects_lobby_competitive_and_missing_module_with_feedback(self):
        h = self.h
        h.screen = 'room'
        self.assertEqual(h.call('qqtPracticeSelectLatency', 500), 0)
        self.assertEqual(h.native_calls('latency'), [])
        self.assertIn('请先进入探险练习', h.ns['qqtPracticePeerNote'])

        h.screen = 'game'
        h.native.state = [1, 0, 0, 0, 0, 1]
        self.assertEqual(h.call('qqtPracticeSelectLatency', 500), 0)
        self.assertIn('仅用于探险练习', h.ns['qqtPracticePeerNote'])
        self.assertEqual(h.native_calls('latency'), [])

        h.native.state = [1, 1, 0, 0, 0, 0]
        self.assertEqual(h.call('qqtPracticeSelectLatency', 500), 0)
        self.assertIn('缺少延迟模块', h.ns['qqtPracticePeerNote'])
        self.assertEqual(h.native_calls('latency'), [])
        h.call('qqtUpdatePracticeControls')
        self.assertEqual(h.texts['UI.qqtPracticeSettings.peerState'],
                         '不可用：客户端缺少延迟模块')
        self.assertEqual(h.ns['qqtPracticePeerOn'], 0)

    def test_switch_applies_preset_and_shows_the_accepted_value(self):
        h = self.h
        h.native.state = [1, 1, 0, 0, 0, 1]
        self.assertEqual(h.call('qqtPracticeSelectLatency', 500), 1)
        self.assertEqual(h.native_calls('latency'), [('latency', 500)])
        h.call('qqtUpdatePracticeControls')
        self.assertEqual(h.texts['UI.qqtPracticeSettings.peer'], '伪辅机：开')
        self.assertEqual(h.texts['UI.qqtPracticeSettings.latencyBar.value'], '延迟：500ms')
        self.assertEqual(h.texts['UI.qqtPracticeSettings.peerState'],
                         '')
        self.assertEqual(h.ns['qqtPracticeLatencyIndex'], 5)
        self.assertEqual(h.ns['qqtPracticePeerOn'], 1)

        h.call('qqtTogglePracticePeer')
        self.assertEqual(h.native_calls('latency')[-1], ('latency', 0))
        self.assertEqual(h.ns['qqtPracticePeerOn'], 0)
        self.assertEqual(h.texts['UI.qqtPracticeSettings.peer'], '伪辅机：关')
        self.assertEqual(h.texts['UI.qqtPracticeSettings.latencyBar.value'], '延迟：关')

        h.call('qqtTogglePracticePeer')
        self.assertEqual(h.native_calls('latency')[-1], ('latency', 500))
        self.assertEqual(h.texts['UI.qqtPracticeSettings.latencyBar.value'], '延迟：500ms')
        self.assertIn(('UI.game',), h.focus)

    def test_cycle_wraps_and_failed_change_keeps_previous_selection(self):
        h = self.h
        h.native.state = [1, 1, 0, 0, 200, 1]
        h.call('qqtPracticeSelectLatency', 200)
        h.native.accept = 0
        h.call('qqtPracticeSelectLatency', 1000)
        self.assertEqual(h.ns['qqtPracticeLatencyIndex'], 4)
        self.assertEqual(h.ns['qqtPracticePeerNote'], '延迟未生效，请确认练习已开始')
        h.call('qqtUpdatePracticeControls')
        self.assertEqual(h.texts['UI.qqtPracticeSettings.latencyBar.value'], '延迟：200ms')
        self.assertEqual(h.texts['UI.qqtPracticeSettings.peerState'],
                         '延迟未生效，请确认练习已开始')
        # The rejected change never ran; the 200 ms selection still does.
        self.assertEqual(h.ns['qqtPracticePeerOn'], 1)

        h.native.accept = 1
        h.call('qqtPracticeCycleLatency', 1)
        self.assertEqual(h.texts['UI.qqtPracticeSettings.latencyBar.value'], '延迟：500ms')
        h.ns['qqtPracticeLatencyIndex'] = 0
        h.call('qqtPracticeCycleLatency', -1)
        self.assertEqual(h.native_calls('latency')[-1], ('latency', 2000))

    def test_missing_interface_is_reported_without_showing_a_delay(self):
        h = self.h
        class StatusOnly:
            def practice_status(self):
                return (1, 1, 0, 0, 0, 1)
        h.ns['qqtNativeFeatures'] = StatusOnly()
        self.assertEqual(h.call('qqtPracticeSelectLatency', 500), 0)
        self.assertIn('延迟未生效', h.ns['qqtPracticePeerNote'])
        self.assertEqual(h.ns['qqtPracticeLatencyIndex'], 1)

    def test_next_stage_keeps_latency_in_slot_five_and_restores_it(self):
        h = self.h
        h.native.state = [1, 1, 1, 1, 500, 1]
        self.assertEqual(h.call('qqtPracticeSelectLatency', 500), 1)
        h.call('qqtPracticeAdvance')
        transition = h.ns['qqtPracticeTransition']
        self.assertEqual(transition[4], 0, 'slot 4 must stay the timeout counter')
        self.assertEqual(transition[5], 500)
        h.clear()

        # The lobby frame between LeaveGame and the next setup must not reset
        # the choice, and the 50 ms watchdog must only touch slot 4.
        h.screen = 'room'
        h.native.state = [0, 0, 0, 0, 0, 1]
        h.call('qqtUpdatePracticeControls')
        self.assertEqual(h.ns['qqtPracticeLatencyIndex'], 5)
        h.call('qqtPracticeDriveTransition')
        self.assertEqual(transition[4], 50)
        self.assertEqual(h.ns['qqtPracticeStage'], 1)
        self.assertEqual(h.ns['qqtPracticeRestore'], (1, 1, 500))
        self.assertEqual([c[0] for c in h.native_calls('setup')], ['setup'])

        h.screen = 'game'
        h.native.state = [1, 1, 0, 0, 0, 1]
        h.calls[:] = []
        h.call('qqtUpdatePracticeControls')
        self.assertIn(('control', 0, 1), h.native.calls)
        self.assertIn(('control', 1, 1), h.native.calls)
        self.assertIn(('latency', 500), h.native.calls)
        self.assertIsNone(h.ns['qqtPracticeRestore'])
        self.assertEqual(h.native.state[4], 500)
        self.assertEqual(h.texts['UI.qqtPracticeSettings.latencyBar.value'], '延迟：500ms')

    def test_exit_and_new_training_reset_the_switch_without_touching_chat(self):
        h = self.h
        h.native.state = [1, 1, 0, 0, 0, 1]
        h.call('qqtPracticeSelectLatency', 1000)
        h.call('qqtUpdatePracticeControls')
        h.clear()

        h.screen = 'room'
        h.native.state = [0, 0, 0, 0, 0, 1]
        h.call('qqtUpdatePracticeControls')
        self.assertEqual(h.ns['qqtPracticeLatencyIndex'], 1)
        self.assertEqual(h.ns['qqtPracticePeerOn'], 0)
        self.assertEqual(h.ns['qqtPracticePeerNote'], '')
        self.assertEqual(h.native_calls('latency'), [])

        h.screen = 'game'
        h.call('qqtUpdatePracticeControls')
        self.assertEqual(h.focus, [], 'periodic refresh must not steal focus')
        for kind, path, _value in h.calls:
            if kind == 'text':
                self.assertTrue(path.startswith('UI.qqtPractice'), path)
                self.assertNotIn('chat', path)

        h.ns['qqtPracticeExpanded'] = 1
        h.call('qqtEnterPractice')
        self.assertEqual(h.ns['qqtPracticeLatencyIndex'], 1)
        self.assertEqual(h.ns['qqtPracticePeerOn'], 0)
        self.assertIn('UI.qqtPractice', h.shown)
        self.assertEqual(h.shown['UI.qqtPractice'], 0)
        self.assertEqual(h.ns['qqtPracticeTransition'], None)
        self.assertEqual(h.ns['qqtPracticeRestore'], None)
        # A new training session forgets the old delay and reopens at 35 ms.
        h.call('qqtTogglePracticePeer')
        self.assertEqual(h.native_calls('latency')[-1], ('latency', 35))

    def test_panel_geometry_fits_below_the_next_stage_controls(self):
        source = UI_MAIN.read_text(encoding='utf-8')
        tree = ast.parse(source)
        settings = next(n for n in tree.body
                        if isinstance(n, ast.ClassDef) and n.name == 'QQTPracticeSettings')
        rect = self.rect(settings)
        self.assertEqual(rect, (590, 266, 208, 214))
        children = {}
        for node in settings.body:
            if isinstance(node, ast.ClassDef) and node.name == 'children':
                for child in node.body:
                    if isinstance(child, ast.ClassDef):
                        children[child.name] = self.rect(child)
        for name in ('health', 'bubbles', 'peer', 'latencyBar', 'peerState', 'note'):
            self.assertIn(name, children)
        left, top, width, height = rect
        for name, (x, y, w, h) in children.items():
            self.assertGreaterEqual(x, 0, name)
            self.assertGreaterEqual(y, 0, name)
            self.assertLessEqual(x + w, width, name)
            self.assertLessEqual(y + h, height, name)
        bar_width, bar_height = children['latencyBar'][2:]
        bar = [n for n in self.children_node(settings).body
               if isinstance(n, ast.ClassDef) and n.name == 'latencyBar'][0]
        for name, (x, y, w, h) in [(n.name, self.rect(n))
                                   for n in self.children_node(bar).body
                                   if isinstance(n, ast.ClassDef)]:
            self.assertGreaterEqual(x, 0, name)
            self.assertLessEqual(x + w, bar_width, name)
            self.assertLessEqual(y + h, bar_height, name)
        self.assertEqual(children['latencyBar'], (9, 135, 190, 28))
        self.assertEqual(children['note'][1] + children['note'][3], 209)
        self.assertGreaterEqual(left, 590, 'settings stay off the playfield centre')
        self.assertLessEqual(top + height, 480)
        self.assertNotIn("'存档'", source)
        self.assertNotIn("'回放'", source)

    @staticmethod
    def rect(node):
        for item in node.body:
            if isinstance(item, ast.Assign) and any(
                    isinstance(t, ast.Name) and t.id == 'rect' for t in item.targets):
                return ast.literal_eval(item.value)
        raise AssertionError('%s has no rect' % node.name)

    @staticmethod
    def children_node(node):
        for item in node.body:
            if isinstance(item, ast.ClassDef) and item.name == 'children':
                return item
        raise AssertionError('%s has no children' % node.name)


def gbk_escaped(text):
    return ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in text.encode('gbk'))


def source_escaped(source):
    return ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in source.encode('gbk'))


def literal_gbk(text):
    return "'" + gbk_escaped(text) + "'"


def python23_fixture(source_code):
    # Only ASCII is emitted. Escaped GBK bytes reproduce the retail strings in
    # Python 2.3 exactly as the installed feature UI compiles them.
    lines = [
        'import sys',
        'assert sys.version_info[:2] == (2, 3)',
        'FUNCS = %r' % source_escaped(source_code),
        'EXPECT_PEER_ON = %s' % literal_gbk('伪辅机：开'),
        'EXPECT_PEER_OFF = %s' % literal_gbk('伪辅机：关'),
        'EXPECT_LATENCY_500 = %s' % literal_gbk('延迟：500ms'),
        'EXPECT_GATE = %s' % literal_gbk('请先进入探险练习'),
        'class Native:',
        '    def __init__(self):',
        '        self.state = [1, 1, 0, 0, 0, 1]',
        '        self.calls = []',
        '    def practice_status(self):',
        '        return tuple(self.state)',
        '    def practice_latency(self, value):',
        '        self.calls.append(("latency", value))',
        '        self.state[4] = value',
        '        return 1',
        '    def practice_control(self, option, enabled):',
        '        self.calls.append(("control", option, enabled))',
        '        return 1',
        '    def practice_setup(self, map_id, adventure, level, rule):',
        '        self.calls.append(("setup", map_id))',
        '        return 1',
        '    def practice_stage_status(self):',
        '        return (1,)',
        'native = Native()',
        'texts = {}',
        'focus = []',
        'screen = ["game"]',
        'shown = {}',
        'def leave_game():',
        '    pass',
        'ns = {"__builtins__": __builtins__, "qqtNativeFeatures": native,',
        '      "Win_SetText": lambda p, v: texts.__setitem__(p, v),',
        '      "Win_ShowWidget": lambda p, v: shown.__setitem__(p, v),',
        '      "Win_IsVisible": lambda p: 0,',
        '      "Win_SetFocus": lambda *a: focus.append(a),',
        '      "Win_GetCurScreen": lambda: screen[0],',
        '      "qqtPracticeStages": [[1601], [1602], [1603]],',
        '      "qqtPracticeStage": 0, "qqtPracticeTransition": None,',
        '      "qqtPracticeRestore": None, "qqtPracticeExpanded": 0,',
        '      "qqtPracticeLevel": 20,',
        '      "LeaveGame": leave_game,',
        '      "DisableEnterRoom": lambda: None,',
        '      "sc_beginFreePractice": lambda: None}',
        'exec FUNCS in ns',
        '# Inactive lobby gates the change and reports it.',
        'native.state = [0, 0, 0, 0, 0, 1]',
        'assert ns["qqtPracticeSelectLatency"](500) == 0',
        'assert [c for c in native.calls if c[0] == "latency"] == []',
        'assert EXPECT_GATE in ns["qqtPracticePeerNote"]',
        '# An active adventure practice accepts the preset.',
        'native.state = [1, 1, 0, 0, 0, 1]',
        'assert ns["qqtPracticeSelectLatency"](500) == 1',
        'assert ("latency", 500) in native.calls',
        'ns["qqtUpdatePracticeControls"]()',
        'assert texts["UI.qqtPracticeSettings.peer"] == EXPECT_PEER_ON',
        'assert texts["UI.qqtPracticeSettings.latencyBar.value"] == EXPECT_LATENCY_500',
        'assert ns["qqtPracticeLatencyIndex"] == 5',
        '# Next stage stores latency in slot 5 and restores it on the new map.',
        'ns["qqtPracticeAdvance"]()',
        'transition = ns["qqtPracticeTransition"]',
        'assert transition[4] == 0 and transition[5] == 500',
        'screen[0] = "room"',
        'native.state = [0, 0, 0, 0, 0, 1]',
        'ns["qqtUpdatePracticeControls"]()',
        'assert ns["qqtPracticeLatencyIndex"] == 5',
        'ns["qqtPracticeDriveTransition"]()',
        'assert transition[4] == 50',
        'assert ns["qqtPracticeRestore"] == (0, 0, 500)',
        'assert ns["qqtPracticeStage"] == 1',
        'screen[0] = "game"',
        'native.state = [1, 1, 0, 0, 0, 1]',
        'ns["qqtUpdatePracticeControls"]()',
        'assert ("latency", 500) in native.calls',
        'assert ns["qqtPracticeRestore"] is None',
        'assert native.state[4] == 500',
        '# Leaving resets the switch, and refresh never steals focus.',
        'screen[0] = "room"',
        'native.state = [0, 0, 0, 0, 0, 1]',
        'focus[:] = []',
        'written = len(texts)',
        'ns["qqtUpdatePracticeControls"]()',
        'assert ns["qqtPracticeLatencyIndex"] == 1',
        'assert ns["qqtPracticePeerOn"] == 0',
        'assert focus == []',
        'assert len(texts) == written',
        'print "PASS python23 practice peer callbacks"',
    ]
    return '\n'.join(lines) + '\n'


def load_patch_module():
    spec = importlib.util.spec_from_file_location(
        'feature_ui_patch', ROOT / 'scripts/patch-python23-feature-ui.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def run_python23(output, python_dll):
    output.mkdir(parents=True, exist_ok=True)
    patch = load_patch_module()
    payload = patch.payload_for(UI_MAIN).decode('ascii')
    _, code = source_and_code(UI_MAIN)
    fixture = python23_fixture(code)
    script = ('import sys\nassert sys.version_info[:2] == (2, 3)\n'
              'compile(%r, %r, "exec")\n'
              'print "PASS compile uiMain"\n' % (payload, str(UI_MAIN.name)))
    script += fixture
    if any(ord(character) > 127 for character in script):
        raise AssertionError('Python 2.3 fixture must stay ASCII escaped')
    script_path = output / 'practice-peer-python23.py'
    script_path.write_bytes(script.encode('ascii'))
    log_path = output / 'python23.log'
    argv = [str(POWERSHELL), '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
            '-File', str(ROOT / 'scripts/run-python23.ps1'),
            '-PythonDll', str(python_dll.resolve()), '-ScriptFile', str(script_path.resolve())]
    result = subprocess.run(argv, capture_output=True, timeout=180)
    log_path.write_bytes(result.stdout + result.stderr)
    return result.returncode, log_path, argv


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--python-dll', type=Path, default=DEFAULT_DLL)
    parser.add_argument('--output', type=Path, default=ROOT / 'build/practice-ui')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)

    suite = unittest.defaultTestLoader.loadTestsFromTestCase(PracticePeerUi)
    runner = unittest.TextTestRunner(verbosity=2)
    result = runner.run(suite)

    code, log_path, argv = run_python23(args.output, args.python_dll)
    log = log_path.read_text(encoding='utf-8', errors='replace')
    print(log)
    summary = {
        'baseline': 'dev/dev_1.3 ab57a4de',
        'source': str(UI_MAIN),
        'python3': {
            'tests': result.testsRun,
            'failures': len(result.failures),
            'errors': len(result.errors),
        },
        'python23': {
            'command': argv,
            'exit_code': code,
            'log': str(log_path),
            'compile': 'PASS' in log,
            'callbacks': 'PASS python23 practice peer callbacks' in log,
        },
        'passed': result.wasSuccessful() and code == 0 and
                  'PASS python23 practice peer callbacks' in log,
    }
    (args.output / 'result.json').write_text(
        json.dumps(summary, ensure_ascii=False, indent=2), encoding='utf-8')
    print(json.dumps(summary, ensure_ascii=False, indent=2))
    return 0 if summary['passed'] else 1


if __name__ == '__main__':
    sys.exit(main())

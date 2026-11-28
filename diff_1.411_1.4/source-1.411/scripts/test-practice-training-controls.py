#!/usr/bin/env python3
"""Verify the training-ground HP label, 3/4 hotkeys and text clarity.

The practice UI callbacks run with native/UI doubles in Python 3 and again in
the retail Python 2.3 interpreter. The full uiMain payload is compiled by the
same Python 2.3 module, so Python 3 syntax acceptance cannot mask a payload
regression. No client, plugin, account or service is started.
"""
import argparse
import ast
import importlib.util
import os
from pathlib import Path
import subprocess
import sys
import unittest

ROOT = Path(__file__).resolve().parents[1]
UI_MAIN = ROOT / 'scripts/feature-ui/uiMain.py'
JOURNAL = ROOT / 'scripts/feature-ui/practice_journal_fragment.py'
TIER_DATA = ROOT / 'scripts/feature-ui/adventure_tier_data.py'
DEFAULT_DLL = (ROOT.parents[2] / '本地测试包-20261029/runtime/client-patched/python23.dll')
POWERSHELL = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
long = int

UI_FUNCTIONS = (
    'qqtPracticePlayableRole', 'qqtPracticeRoleIndexFor', 'qqtPracticeRoomID',
    'qqtPracticeSeatRole', 'qqtPracticeResetRoomRole', 'qqtPracticeRoleWatch',
    'qqtPracticeSyncRoomRole', 'qqtPracticeHP', 'qqtPracticeLevelCaption',
    'qqtPracticeChooseRole', 'qqtPracticeLevelSync', 'qqtPracticeLevelMoved',
    'qqtOpenPractice',
)
UI_ASSIGNMENTS = (
    'qqtPracticeRoleIndex', 'qqtPracticeRoles', 'qqtPracticeRoomRole',
    'qqtPracticeRoomRoleProbe', 'qqtPracticeRoleOwner', 'qqtPracticeRoleScreen',
    'qqtPracticeLevel', 'qqtPracticeLevelSyncing', 'qqtPracticeLevelPath',
    'qqtPracticeSelected', 'qqtPracticeMaps', 'qqtPracticeCategory',
    'qqtPracticeStages', 'qqtPracticeStage', 'qqtPracticeTransition',
    'qqtPracticeRestore', 'qqtPracticeExpanded', 'qqtPracticeLatencyIndex',
    'qqtPracticePeerOn', 'qqtPracticePeerLast', 'qqtPracticePeerNote',
)
UI_CLASSES = (
    'QQTPracticeDialog', 'QQTPracticeMapButton', 'QQTPracticeHint',
    'QQTPracticeSettings', 'QQTPracticeSettingsToggle', 'QQTPracticeNextStage',
)
JOURNAL_FUNCTIONS = (
    'qqtPracticeTrainingEditFocus', 'qqtPracticeTrainingFocusPath',
    'qqtPracticeTrainingBusy',
    'qqtPracticeTrainingBlocked',
    'qqtPracticeTrainingPermit', 'qqtPracticeTrainingReady',
    'qqtPracticeTrainingNotice', 'qqtPracticeTrainingToggleInfinite',
    'qqtPracticeTrainingRestart', 'qqtPracticeTrainingPoll',
)


def source_parts(path, functions, assignments=(), classes=()):
    source = path.read_text(encoding='utf-8')
    tree = ast.parse(source)
    found, parts = set(), []
    for node in tree.body:
        if isinstance(node, ast.FunctionDef) and node.name in functions:
            found.add(node.name)
            parts.append(ast.get_source_segment(source, node))
        elif isinstance(node, ast.Assign) and any(
                isinstance(t, ast.Name) and t.id in assignments for t in node.targets):
            found.update(t.id for t in node.targets if isinstance(t, ast.Name))
            parts.append(ast.get_source_segment(source, node))
        elif isinstance(node, ast.ClassDef) and node.name in classes:
            parts.append(ast.get_source_segment(source, node))
    missing = sorted(set(functions) - found)
    if missing:
        raise AssertionError('missing source: %s' % ', '.join(missing))
    return source, '\n\n'.join(parts)


def load_tier_stats():
    namespace = {}
    exec(compile(TIER_DATA.read_text(encoding='utf-8'), str(TIER_DATA), 'exec'), namespace)
    return namespace['qqtAdventureTierStats']


def widget_bases():
    # Distinct classic-class bases: the retail widgets are Python 2 classic
    # classes and some labels inherit from two of them.
    names = ('TLabel', 'TButton', 'TStatic', 'TCheck', 'TVScroll', 'TEdit',
             'TScrollBtn', 'TDlg', 'Static')
    classes = {}
    for name in names:
        classes[name] = type(name, (object,), {})
    classes['dt_center'] = 1
    classes['dt_vcenter'] = 4
    return classes


class Seat:
    def __init__(self, uin, role, status=chr(2)):
        self.seatStatus = status
        player = type('Player', (), {})()
        player.m_dwUin = uin
        player.m_stGameInfo = type('GameInfo', (), {})()
        player.m_stGameInfo.m_bRoleID = role
        self.player = player


class UIHarness:
    def __init__(self):
        self.texts, self.images, self.shown, self.calls = {}, {}, {}, []
        self.screen = 'room'
        self.uin = 1001
        self.room = 7
        self.seats = {0: Seat(1001, 3)}
        self.seat_raises = False
        self.profile_reads = 0
        self.namespace = widget_bases()
        outer = self

        def set_text(path, value):
            outer.calls.append(('text', path, value))
            outer.texts[path] = value

        def set_image(path, value):
            outer.calls.append(('img', path, value))
            outer.images[path] = value

        def get_seat_info(seat):
            if outer.seat_raises:
                raise RuntimeError('seat refresh in progress')
            return outer.seats[seat]

        def profile(*args, **kwargs):
            outer.profile_reads += 1
            raise AssertionError('account profile role must not be used')

        namespace = self.namespace
        namespace.update({
            '__builtins__': __builtins__,
            'long': long,
            'Win_SetText': set_text,
            'Win_SetImg': set_image,
            'Win_SetDrawWinRect': lambda *a: outer.calls.append(('drawrect',) + a),
            'Win_SetRange': lambda *a: outer.calls.append(('range',) + a),
            'Win_SetScrollPos': lambda *a: outer.calls.append(('scroll',) + a),
            'Win_GetPos': lambda path: outer.calls.append(('getpos', path)) or 0,
            'Win_ShowWidget': lambda path, value: outer.shown.__setitem__(path, value),
            'Win_GetCurScreen': lambda: outer.screen,
            'GetLocalUin': lambda: outer.uin,
            'GetSeatIDByUin': lambda uin: 0,
            'GetSeatInfo': get_seat_info,
            'GetPlayerInfoByUin': profile,
            'qqtPracticeSwitch': lambda category: outer.calls.append(('switch', category)),
            'qqtPracticeSetLevel': lambda delta: outer.calls.append(('setlevel', delta)),
            'qqtPracticeRefresh': lambda reset: outer.calls.append(('refresh', reset)),
            'qqtPracticeNativeRule': lambda row: 0,
            'qqtPracticeObjectiveCells': lambda row: None,
            'CloseC2CDealDlg': lambda value: None,
            'ui_setCapture': lambda path: None,
            'bC2CDealShow': 0,
            'uiTaskSelDlg': 'UI.taskSel',
            'qqtNativeFeatures': None,
            'DisableEnterRoom': lambda: outer.calls.append(('disable',)),
            'sc_beginFreePractice': lambda: outer.calls.append(('begin',)),
            'qqtResetPracticePeer': lambda: outer.calls.append(('resetpeer',)),
        })
        self.namespace = namespace
        self.namespace['roomID'] = self.room
        code = source_parts(UI_MAIN, UI_FUNCTIONS, UI_ASSIGNMENTS, UI_CLASSES)[1]
        exec(compile(code, str(UI_MAIN), 'exec'), self.namespace)

    def watch(self):
        self.namespace['roomID'] = self.room
        self.namespace['qqtPracticeRoleWatch']()

    def sync(self):
        self.namespace['roomID'] = self.room
        return self.namespace['qqtPracticeSyncRoomRole']()

    def open(self):
        self.namespace['roomID'] = self.room
        self.namespace['qqtOpenPractice'](None)


class HotkeyHarness:
    def __init__(self):
        self.texts, self.calls, self.permits, self.focus = {}, [], [], []
        self.screen = 'game'
        self.edit_focus = 0
        self.focus_path = ''
        self.modal = 0
        self.replay = 0
        self.phase = 0
        self.restarts = []
        self.hints = []
        self.state = [1, 1, 0, 0, 0, 1]
        self.pending = 0
        self.pending_cleared = 0
        outer = self

        class Native:
            def practice_status(self):
                return tuple(outer.state)

            def practice_control(self, option, enabled):
                outer.calls.append(('control', option, enabled))
                outer.state[2 + option] = enabled
                return 1

            def practice_training_keys_permit(self, allowed):
                outer.permits.append(allowed)
                if not allowed:
                    outer.pending = 0
                    outer.pending_cleared += 1
                return 1

            def practice_training_hotkey(self):
                action = outer.pending
                outer.pending = 0
                return action

            def practice_replay_status(self):
                return (outer.replay, outer.phase, 0, 0, 1, 0, 0)

        self.native = Native()
        ns = {
            '__builtins__': __builtins__,
            'qqtNativeFeatures': self.native,
            'Win_SetText': lambda p, v: outer.texts.__setitem__(p, v),
            'Win_SetFocus': lambda *a: outer.focus.append(a),
            'Win_IsVisible': lambda path: outer.modal if path == 'UI.SysMsgbox' else 0,
            'Win_GetCurScreen': lambda: outer.screen,
            'Win_IsEditFocus': lambda: outer.edit_focus,
            'Win_GetFocusPath': lambda: outer.focus_path,
            'qqtPracticeHint': lambda text, ticks: outer.hints.append((text, ticks)),
            'qqtUpdatePracticeControls': lambda: outer.calls.append(('refresh',)),
            'qqtPracticeRestart': lambda: outer.restarts.append(outer.state[:]),
            'qqtPracticeTransition': None,
            'qqtPracticeRestore': None,
        }
        self.ns = ns
        code = source_parts(JOURNAL, JOURNAL_FUNCTIONS)[1]
        exec(compile(code, str(JOURNAL), 'exec'), ns)

    def poll(self):
        self.ns['qqtPracticeTrainingPoll']()


class TrainingControls(unittest.TestCase):
    def setUp(self):
        self.ui = UIHarness()
        self.hot = HotkeyHarness()

    # ------------------------------------------------------------------ HP
    def test_hp_uses_the_real_level_index_not_level_minus_one(self):
        stats = load_tier_stats()
        self.assertEqual(len(stats), 41, 'lev_0..lev_40 must stay 41 rows')
        self.ui.namespace['qqtAdventureTierStats'] = stats
        hp = self.ui.namespace['qqtPracticeHP']
        caption = self.ui.namespace['qqtPracticeLevelCaption']
        for level in range(1, 41):
            self.assertEqual(hp(level), stats[level][0], level)
        self.assertEqual(hp(1), 400)
        self.assertEqual(hp(30), 4500)
        self.assertEqual(hp(40), 6000)
        self.assertNotEqual(hp(1), stats[0][0], 'level 1 is not lev_0')
        self.assertNotEqual(hp(30), stats[29][0], 'level 30 is not lev_29')
        self.assertEqual(caption(30), '血量：4500')
        self.assertNotIn('等级', caption(30))
        self.assertEqual(caption(1), '血量：400')

    def test_missing_table_keeps_an_honest_level_fallback(self):
        caption = self.ui.namespace['qqtPracticeLevelCaption']
        self.assertEqual(caption(30), '等级：30')

    def test_slider_keeps_40_positions_and_updates_the_hp_caption(self):
        ns = self.ui.namespace
        ns['qqtAdventureTierStats'] = load_tier_stats()
        ns['qqtPracticeLevel'] = 30
        ns['qqtPracticeLevelSync']()
        self.assertEqual(self.ui.texts['UI.qqtPractice.adventureOptions.level'],
                         '血量：4500')
        self.assertIn(('range', 'UI.qqtPractice.adventureOptions.levelSlider', 39),
                      self.ui.calls)
        self.assertIn(('scroll', 'UI.qqtPractice.adventureOptions.levelSlider', 29),
                      self.ui.calls)
        for pos, expected in ((0, 1), (29, 30), (39, 40), (-5, 1), (99, 40)):
            ns['Win_GetPos'] = lambda path, value=pos: value
            ns['qqtPracticeLevelMoved']()
            self.assertEqual(ns['qqtPracticeLevel'], expected)
            self.assertEqual(self.ui.texts['UI.qqtPractice.adventureOptions.level'],
                             '血量：%d' % load_tier_stats()[expected][0])

    # ------------------------------------------------------------- layout
    def test_level_label_and_slider_do_not_overlap(self):
        dialog = self.ui.namespace['QQTPracticeDialog']
        options = dialog.children.adventureOptions
        self.assertEqual(options.rect, (12, 387, 376, 34))
        stage = options.children.stage
        up = options.children.stageUp
        level = options.children.level
        slider = options.children.levelSlider
        self.assertEqual(stage.rect, (34, 5, 58, 24))
        self.assertEqual(up.rect, (92, 0, 34, 34))
        self.assertEqual(level.rect, (132, 4, 84, 26))
        self.assertEqual(slider.rect, (222, 7, 146, 20))
        stage_end = stage.rect[0] + stage.rect[2]
        up_end = up.rect[0] + up.rect[2]
        level_end = level.rect[0] + level.rect[2]
        self.assertGreaterEqual(level.rect[0] - up_end, 4, 'stage gap')
        self.assertGreaterEqual(slider.rect[0] - level_end, 4, 'slider gap')
        self.assertGreaterEqual(level.rect[2], 80, 'fits 血量：6000 at 16 px')
        self.assertGreaterEqual(slider.rect[2], 120, 'slider drag travel')
        self.assertEqual(stage_end, up.rect[0])
        for name, (x, y, w, h) in [(n, getattr(options.children, n).rect)
                                   for n in ('stage', 'stageDown', 'stageUp',
                                             'level', 'levelSlider')]:
            self.assertGreaterEqual(x, 0, name)
            self.assertGreaterEqual(y, 0, name)
            self.assertLessEqual(x + w, options.rect[2], name)
            self.assertLessEqual(y + h, options.rect[3], name)
        # The custom thumb draw must use the same absolute rectangle as the
        # native scrollbar hit area (dialog 20 + options 12 + child 222).
        source = UI_MAIN.read_text(encoding='utf-8')
        self.assertIn('x, y, width, thumb = 254, 474, 146, 12', source)
        self.assertEqual(dialog.rect[0] + options.rect[0] + slider.rect[0], 254)
        self.assertEqual(dialog.rect[0] + options.rect[0] + slider.rect[0] + slider.rect[2], 254 + 146)
        left, top, width, height = dialog.rect
        self.assertGreaterEqual(left, 0)
        self.assertGreaterEqual(top, 0)
        self.assertLessEqual(left + width, 800)
        self.assertLessEqual(top + height, 600)

    def test_native_stage_arrows_leave_the_caption_uncovered(self):
        controls = self.ui.namespace['QQTPracticeDialog'].children.adventureOptions.children
        for name in ('stageDown', 'stageUp'):
            button = getattr(controls, name)
            self.assertGreaterEqual(button.rect[2], 34, 'original arrow art width')
            self.assertGreaterEqual(button.rect[3], 34, 'original arrow art height')
        self.assertLessEqual(controls.stageDown.rect[0] + controls.stageDown.rect[2],
                             controls.stage.rect[0])
        self.assertLessEqual(controls.stage.rect[0] + controls.stage.rect[2],
                             controls.stageUp.rect[0])

    def test_clarity_attributes_and_caption_widths(self):
        ns = self.ui.namespace
        widgets = {
            'title': ns['QQTPracticeDialog'].children.title,
            'mapInfo': ns['QQTPracticeDialog'].children.mapInfo,
            'status': ns['QQTPracticeDialog'].children.status,
            'search': ns['QQTPracticeDialog'].children.searchBar.children.search,
            'searchLabel': ns['QQTPracticeDialog'].children.searchBar.children.label,
            'enter': ns['QQTPracticeDialog'].children.enter,
            'level': ns['QQTPracticeDialog'].children.adventureOptions.children.level,
            'stage': ns['QQTPracticeDialog'].children.adventureOptions.children.stage,
            'roleLabel': ns['QQTPracticeDialog'].children.roleBar.children.label,
            'roleIndex': ns['QQTPracticeDialog'].children.roleBar.children.index,
            'hintTitle': ns['QQTPracticeHint'].children.title,
            'hintHelp': ns['QQTPracticeHint'].children.help,
            'hintStatus': ns['QQTPracticeHint'].children.status,
            'hintHealth': ns['QQTPracticeHint'].children.health,
            'hintNote': ns['QQTPracticeHint'].children.note,
            'settingsTitle': ns['QQTPracticeSettings'].children.title,
            'settingsHealth': ns['QQTPracticeSettings'].children.health,
            'settingsNote': ns['QQTPracticeSettings'].children.note,
            'settingsToggle': ns['QQTPracticeSettingsToggle'],
            'nextStage': ns['QQTPracticeNextStage'],
        }
        for name, widget in widgets.items():
            self.assertEqual(widget.textEdgeType, -1, name + ' still draws an outline')
            self.assertEqual(widget.drawflag, 32, name + ' lacks the clipped crisp flag')
            self.assertGreaterEqual(widget.textsize, 12, name + ' text too small')
        for name in ('title', 'mapInfo', 'level', 'hintTitle',
                     'hintStatus', 'hintHealth', 'settingsTitle', 'settingsToggle',
                     'nextStage'):
            self.assertGreaterEqual(widgets[name].textsize, 16, name)
        # The retail bitmap font advances one half-em per GBK byte.
        for name, widget in widgets.items():
            caption = getattr(widget, 'caption', '')
            if not caption:
                continue
            width = max(len(line.encode('gbk')) * widget.textsize / 2
                        for line in caption.split('\n'))
            self.assertLessEqual(width, widget.rect[2] + 0.5,
                                 '%s caption overflows: %r' % (name, caption))
            self.assertLessEqual(widget.textsize, widget.rect[3], name + ' height')

    def test_journal_restart_and_slot_do_not_overlap(self):
        # The journal fragment assigns these after the class body.
        source = JOURNAL.read_text(encoding='utf-8')
        self.assertIn('QQTJournalPanel.children.slot.rect = (8, 66, 132, 26)', source)
        self.assertIn('rect = (144, 66, 60, 26)', source)
        self.assertIn('def OnDraw(): qqtGlossBox(734, 152, 60, 26, 0)', source)
        self.assertLessEqual(8 + 132, 144, 'slot/restart overlap')
        self.assertGreaterEqual(144 + 60, 144)
        self.assertLessEqual(144 + 60, 208)
        # Refused captions must fit the 60 px button at 14 px.
        for caption in ('重开', '重开中', '重开失败'):
            self.assertLessEqual(len(caption.encode('gbk')) * 14 / 2, 60, caption)

    # --------------------------------------------------------- room role
    def test_open_uses_the_room_seat_role_and_not_the_profile(self):
        self.ui.open()
        self.assertEqual(self.ui.profile_reads, 0)
        ns = self.ui.namespace
        self.assertEqual(ns['qqtPracticeRoleIndex'], 2)
        self.assertEqual(ns['qqtPracticeRoomRoleProbe'], 3)
        self.assertTrue(self.ui.images['UI.qqtPractice.roleBar.portrait']
                        .endswith('icon_xq.img'))
        self.assertEqual(self.ui.texts['UI.qqtPractice.roleBar.index'], '3 / 18')

    def test_manual_practice_role_does_not_replace_the_room_default(self):
        self.ui.open()
        ns = self.ui.namespace
        ns['qqtPracticeChooseRole'](1)
        self.assertEqual(ns['qqtPracticeRoleIndex'], 3, 'manual local picker choice')
        # Practice exited back to the lobby: the captured room role survives.
        self.ui.screen = 'selRoom'
        self.ui.room = 0
        self.ui.watch()
        self.ui.sync()
        self.assertEqual(ns['qqtPracticeRoleIndex'], 2)
        self.assertEqual(ns['qqtPracticeRoomRoleProbe'], 3)

    def test_owner_and_room_isolation(self):
        ns = self.ui.namespace
        self.ui.open()
        self.assertEqual(ns['qqtPracticeRoleOwner'], 1001)
        # A different account must drop the old default and cache.
        self.ui.uin = 2002
        self.ui.seats = {0: Seat(2002, 5)}
        self.ui.screen = 'room'
        self.ui.room = 8
        self.ui.watch()
        self.ui.sync()
        self.assertEqual(ns['qqtPracticeRoleOwner'], 2002)
        self.assertEqual(ns['qqtPracticeRoleIndex'], 4)
        self.assertEqual(ns['qqtPracticeRoomRoleProbe'], 5)
        self.assertEqual(ns['qqtPracticeRoomRole'][0], 2002)
        # A room change with an unreadable seat must not reuse the old role
        # in the lobby afterwards.
        self.ui.seat_raises = True
        self.ui.room = 9
        self.ui.watch()
        self.assertIsNone(ns['qqtPracticeRoomRole'])
        self.ui.screen = 'selRoom'
        self.ui.room = 0
        self.ui.watch()
        self.ui.sync()
        self.assertEqual(ns['qqtPracticeRoomRoleProbe'], 0)
        self.assertIsNone(ns['qqtPracticeRoomRole'])
        # Logout clears the owner, cache and default index.
        self.ui.screen = 'login'
        self.ui.watch()
        self.assertEqual(ns['qqtPracticeRoleOwner'], 0)
        self.assertEqual(ns['qqtPracticeRoleIndex'], 0)
        self.assertIsNone(ns['qqtPracticeRoomRole'])

    def test_seat_mismatch_and_unplayable_role_are_refused(self):
        ns = self.ui.namespace
        self.ui.seats = {0: Seat(9999, 3)}
        self.assertEqual(ns['qqtPracticeSeatRole'](), 0)
        self.ui.seats = {0: Seat(1001, 23)}
        self.assertEqual(ns['qqtPracticeSeatRole'](), 0)
        self.ui.seats = {0: Seat(1001, 3, chr(1))}
        self.assertEqual(ns['qqtPracticeSeatRole'](), 0)

    # ------------------------------------------------------------- hotkeys
    def test_same_room_character_change_refreshes_the_lobby_default(self):
        ns = self.ui.namespace
        self.ui.open()
        self.assertEqual(ns['qqtPracticeRoleIndex'], 2)
        self.assertEqual(ns['qqtPracticeRoomRoleProbe'], 3)
        # Same room, the player changes 3 -> 6 without leaving.
        self.ui.seats = {0: Seat(1001, 6)}
        self.ui.room = 7
        self.ui.watch()
        self.assertEqual(ns['qqtPracticeRoomRole'][2], 6, 'cache refreshed in room')
        self.assertEqual(ns['qqtPracticeRoleIndex'], 2,
                         'watch must not overwrite a manual/previous picker index')
        self.assertEqual(ns['qqtPracticeRoomRoleProbe'], 3,
                         'probe changes only when the picker opens')
        # Leaving to the lobby keeps the refreshed room default.
        self.ui.screen = 'selRoom'
        self.ui.room = 0
        self.ui.watch()
        self.ui.sync()
        self.assertEqual(ns['qqtPracticeRoleIndex'], 5, 'role 6 index')
        self.assertEqual(ns['qqtPracticeRoomRoleProbe'], 6)

    def test_restore_phase_blocks_3_and_4(self):
        hot = self.hot
        hot.state = [1, 1, 0, 0, 0, 1]
        hot.phase = 1  # restoring: infinite state would change the hash
        hot.pending = 3
        hot.poll()
        self.assertEqual(hot.permits, [0])
        self.assertEqual([c for c in hot.calls if c[0] == 'control'], [])
        hot.permits[:] = []
        hot.pending = 4
        hot.poll()
        self.assertEqual(hot.permits, [0])
        self.assertEqual(hot.restarts, [])
        # Idle (0) and Done (4) remain usable.
        hot.permits[:] = []
        hot.phase = 4
        hot.pending = 3
        hot.poll()
        self.assertEqual(hot.permits, [1])
        self.assertEqual(hot.state[2:4], [1, 1])

    def test_combo_switch_turns_both_on_then_both_off(self):
        hot = self.hot
        hot.state = [1, 1, 0, 0, 0, 1]
        hot.pending = 3
        hot.poll()
        self.assertEqual(hot.permits, [1])
        self.assertEqual(hot.state[2:4], [1, 1])
        self.assertEqual(hot.ns.get('qqtPracticeRestartNote'), '无限血/泡：开')
        hot.state = [1, 1, 1, 0, 0, 1]
        hot.pending = 3
        hot.poll()
        self.assertEqual(hot.state[2:4], [1, 1])
        hot.state = [1, 1, 1, 1, 0, 1]
        hot.pending = 3
        hot.poll()
        self.assertEqual(hot.state[2:4], [0, 0])
        self.assertEqual(hot.ns.get('qqtPracticeRestartNote'), '无限血/泡：关')

    def test_combo_requires_adventure_and_keeps_individual_buttons(self):
        hot = self.hot
        hot.state = [1, 0, 0, 0, 0, 1]
        hot.pending = 3
        hot.poll()
        self.assertEqual([c for c in hot.calls if c[0] == 'control'], [])
        self.assertEqual(hot.ns.get('qqtPracticeRestartNote'), '无限血/泡仅探险练习可用')
        hot.state = [1, 1, 0, 0, 0, 1]
        hot.pending = 3
        hot.poll()
        self.assertEqual([c for c in hot.calls if c[0] == 'control'],
                         [('control', 0, 1), ('control', 1, 1)])

    def test_edit_focus_message_box_replay_and_screen_revoke_the_lease(self):
        hot = self.hot
        for mutate, label in (
                (lambda: setattr(hot, 'screen', 'room'), 'screen'),
                (lambda: setattr(hot, 'edit_focus', 1), 'edit focus'),
                (lambda: setattr(hot, 'modal', 1), 'message box'),
                (lambda: setattr(hot, 'replay', 1), 'replay')):
            hot.screen, hot.edit_focus, hot.modal, hot.replay = 'game', 0, 0, 0
            mutate()
            hot.permits[:] = []
            hot.pending = 3
            hot.poll()
            self.assertEqual(hot.permits, [0], label)
            self.assertEqual(hot.pending, 0, label)
            self.assertEqual([c for c in hot.calls if c[0] == 'control'], [], label)

    def test_message_box_focus_path_also_blocks(self):
        hot = self.hot
        hot.focus_path = 'UI.SysMsgbox.confirm'
        hot.poll()
        self.assertEqual(hot.permits, [0])

    def test_hotkey_4_reuses_the_existing_restart_flow(self):
        hot = self.hot
        hot.pending = 4
        hot.poll()
        self.assertEqual(len(hot.restarts), 1)
        hot.screen = 'room'
        hot.pending = 4
        hot.poll()
        self.assertEqual(len(hot.restarts), 1, 'lobby press must not restart')

    def test_partial_native_failure_is_reported(self):
        hot = self.hot
        original = hot.native.practice_control
        calls = []
        def partial(option, enabled):
            calls.append(option)
            if option == 1:
                return 0
            return original(option, enabled)
        hot.native.practice_control = partial
        hot.state = [1, 1, 0, 0, 0, 1]
        hot.pending = 3
        hot.poll()
        self.assertEqual(hot.ns.get('qqtPracticeRestartNote'), '无限血/泡仅部分生效')

    def test_old_native_without_training_keys_stays_compatible(self):
        hot = self.hot
        class Old:
            def practice_status(self):
                return (1, 1, 0, 0, 0, 1)
        hot.ns['qqtNativeFeatures'] = Old()
        hot.poll()  # no attribute error, no action
        self.assertEqual(hot.restarts, [])


def gbk_escaped(text):
    return ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in text.encode('gbk'))


def source_escaped(source):
    return ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in source.encode('gbk'))


def python23_fixture(ui_code, hot_code):
    stats = load_tier_stats()
    hp = ', '.join(str(stats[level][0]) for level in range(0, 41))
    lines = [
        'import sys',
        'assert sys.version_info[:2] == (2, 3)',
        'HP = (%s)' % hp,
        'UI_FUNCS = %r' % source_escaped(ui_code),
        'HOT_FUNCS = %r' % source_escaped(hot_code),
        'class Seat:',
        '    def __init__(self, uin, role):',
        '        self.seatStatus = chr(2)',
        '        self.player = Player(uin, role)',
        'class Player:',
        '    def __init__(self, uin, role):',
        '        self.m_dwUin = uin',
        '        self.m_stGameInfo = GameInfo(role)',
        'class GameInfo:',
        '    def __init__(self, role):',
        '        self.m_bRoleID = role',
        'seat = [Seat(1001, 3)]',
        'texts = {}',
        'screen = ["room"]',
        'def seat_info(index): return seat[index]',
        'def profile(uin):',
        '    raise AssertionError("profile")',
        'names = {"__builtins__": __builtins__, "long": long,',
        '  "Win_SetText": lambda p, v: texts.__setitem__(p, v),',
        '  "Win_SetImg": lambda p, v: None,',
        '  "Win_SetDrawWinRect": lambda *a: None,',
        '  "Win_SetRange": lambda *a: None,',
        '  "Win_SetScrollPos": lambda *a: None,',
        '  "Win_GetPos": lambda p: 29,',
        '  "Win_ShowWidget": lambda p, v: None,',
        '  "Win_GetCurScreen": lambda: screen[0],',
        '  "GetLocalUin": lambda: 1001,',
        '  "GetSeatIDByUin": lambda uin: 0,',
        '  "GetSeatInfo": seat_info,',
        '  "GetPlayerInfoByUin": profile,',
        '  "qqtPracticeSwitch": lambda c: None,',
        '  "qqtPracticeSetLevel": lambda d: None,',
        '  "qqtPracticeRefresh": lambda r: None,',
        '  "qqtPracticeNativeRule": lambda row: 0,',
        '  "qqtPracticeObjectiveCells": lambda row: None,',
        '  "CloseC2CDealDlg": lambda v: None,',
        '  "ui_setCapture": lambda p: None,',
        '  "bC2CDealShow": 0, "uiTaskSelDlg": "UI.taskSel",',
        '  "roomID": 7, "qqtNativeFeatures": None,',
        '  "DisableEnterRoom": lambda: None, "sc_beginFreePractice": lambda: None,',
        '  "qqtResetPracticePeer": lambda: None}',
        'ex = {}',
        'exec "qqtAdventureTierStats = " + repr(tuple([(h, 0, 0, 0, 0, 0) for h in HP])) in ex',
        'names.update(ex)',
        'exec UI_FUNCS in names',
        'assert names["qqtPracticeHP"](1) == 400',
        'assert names["qqtPracticeHP"](30) == 4500',
        'assert names["qqtPracticeHP"](40) == 6000',
        'assert names["qqtPracticeLevelCaption"](30) == %s' % gbk_escaped('血量：4500').join(["'", "'"]),
        'names["qqtOpenPractice"](None)',
        'assert names["qqtPracticeRoleIndex"] == 2',
        'assert names["qqtPracticeRoomRoleProbe"] == 3',
        'class Native:',
        '    def __init__(self):',
        '        self.state = [1, 1, 0, 0, 0, 1]',
        '        self.calls = []',
        '        self.pending = 3',
        '    def practice_status(self): return tuple(self.state)',
        '    def practice_control(self, option, enabled):',
        '        self.calls.append((option, enabled))',
        '        self.state[2 + option] = enabled',
        '        return 1',
        '    def practice_training_keys_permit(self, allowed):',
        '        self.calls.append(("permit", allowed))',
        '        if not allowed: self.pending = 0',
        '        return 1',
        '    def practice_training_hotkey(self):',
        '        action = self.pending',
        '        self.pending = 0',
        '        return action',
        '    def practice_replay_status(self): return (0, 0, 0, 0, 1, 0, 0)',
        'native = Native()',
        'hints = []',
        'hot = {"__builtins__": __builtins__, "qqtNativeFeatures": native,',
        '  "Win_SetText": lambda p, v: texts.__setitem__(p, v),',
        '  "Win_SetFocus": lambda *a: None, "Win_IsVisible": lambda p: 0,',
        '  "Win_GetCurScreen": lambda: "game",',
        '  "Win_IsEditFocus": lambda: 0, "Win_GetFocusPath": lambda: "",',
        '  "qqtPracticeHint": lambda t, n: hints.append(t),',
        '  "qqtUpdatePracticeControls": lambda: None,',
        '  "qqtPracticeRestart": lambda: hints.append("restart"),',
        '  "qqtPracticeTransition": None, "qqtPracticeRestore": None}',
        'exec HOT_FUNCS in hot',
        'hot["qqtPracticeTrainingPoll"]()',
        'assert native.state[2:4] == [1, 1]',
        'assert hot["qqtPracticeRestartNote"] == %s' % gbk_escaped('无限血/泡：开').join(["'", "'"]),
        'print "PASS python23 practice training controls"',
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
    ui_code = source_parts(UI_MAIN, UI_FUNCTIONS, UI_ASSIGNMENTS)[1]
    hot_code = source_parts(JOURNAL, JOURNAL_FUNCTIONS)[1]
    fixture = python23_fixture(ui_code, hot_code)
    script = ('import sys\nassert sys.version_info[:2] == (2, 3)\n'
              'compile(%r, %r, "exec")\n'
              'print "PASS compile uiMain"\n' % (payload, str(UI_MAIN.name)))
    script += fixture
    if any(ord(character) > 127 for character in script):
        raise AssertionError('Python 2.3 fixture must stay ASCII escaped')
    script_path = output / 'practice-training-python23.py'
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
    parser.add_argument('--output', type=Path, default=ROOT / 'build/practice-training')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)

    suite = unittest.defaultTestLoader.loadTestsFromTestCase(TrainingControls)
    runner = unittest.TextTestRunner(verbosity=2)
    result = runner.run(suite)
    code, log_path, argv = run_python23(args.output, args.python_dll)
    print('python23 log:', log_path)
    if code != 0:
        print(log_path.read_text(encoding='utf-8', errors='replace'))
        print('command:', ' '.join(argv))
    return 0 if result.wasSuccessful() and code == 0 else 1


if __name__ == '__main__':
    sys.exit(main())

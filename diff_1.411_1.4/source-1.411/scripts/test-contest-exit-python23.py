"""Focused Python 2.3 host for the contest exit guard and its uiGame wiring.

Compiles the exact uiMain/uiGame feature payloads in the original embedded
interpreter, then executes the events_fragment source and the uiGame wiring
block against explicit API doubles. Synthetic APIs only: this is not a game,
mouse or DPI acceptance, and it never starts the client or a server.
"""
import argparse
import os
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]

MAIN_FIXTURE = r'''
class Widget(object):
    rect = (0, 0, 84, 31)
class Static(object): pass
class Object: pass
TButton = TDlg = TLabel = Widget
dt_center = 1
dt_vcenter = 2
dt_singleline = 4
UI = Object()
UI.children = Object()
UI.children.guideBar = Object()
UI.children.guideBar.children = Object()
UI.children.guideBar.children.memberBtn = type('MemberBtn', (Widget,), {})
scene = 'game'
account = 1000001
texts = {}
shown = {}
messages = []
captures = []
box_results = []
class Native(object):
    configured = []
    def contest_configure(self, *args):
        self.configured.append(args)
        return 1
    def contest_status(self): return (1, 0, 0, 0, 0, 0)
    def screen_stop(self): pass
    def screen_status(self): return (0, 2, 0, 0)
    def practice_status(self): return (practice_status_value, 0)
practice_status_value = 0
qqtNativeFeatures = Native()
qqtScreenViewing = 0
qqtEventReplay = ''
def Win_GetCurScreen(): return scene
def Win_SetText(path, value): texts[path] = value
def Win_ShowWidget(path, value): shown[path] = value
def Win_EnableWidget(path, value): shown[path] = value
def Win_SetImg(*args): pass
def Win_SetDrawColor(*args): pass
def Win_SetRect(*args): pass
def Win_IsVisible(path): return 0
def Win_SetFocus(*args): pass
def ui_setCapture(path): captures.append(path)
def Win_SetCapture(path): captures.append(path)
def GetLocalUin(): return account
def qqtScreenSupported(): return 1
def qqtAdventureNoticeReady(): return 1
def qqtSendFeatureCommand(inRoom, command, expected=None): return 1
def ui_msgBox(kind): messages.append(('kind', kind))
def Win_ShowMsgBox(message, title, kind, parent, handle):
    messages.append(('box', message, title, kind, parent, handle))
def qqtScreenCommand(value): pass
def qqtScreenClose(): pass
def retail_msg_box_result(handle, isOK):
    box_results.append((handle, isOK))
ui_OnMsgBoxResult = retail_msg_box_result
'''

MAIN_CHECKS = r'''
def message_text():
    for entry in messages:
        if entry[0] == 'box':
            return entry[1]
    assert 0, 'no message box shown'
def message_title():
    for entry in messages:
        if entry[0] == 'box':
            return entry[2]
    assert 0, 'no message box shown'
def receipt(body):
    return qqtReceiveEvent('\xcf\xb5\xcd\xb3', 0, 'QQT_EVENT|%d|%s' % (account, body))
run = 'a' * 32
# END remembers its run id (qqtEventLastEnd), so a later race needs a new id.
run2 = 'b' * 32
run3 = 'c' * 32

# 1. No contest: ordinary game exit stays untouched.
scene = 'game'
assert qqtEventExitBlocked() == ''
print 'PASS: ordinary game/speedrun-empty state is not blocked'

# 2. Real BEGIN arms the same account on the real game screen.
assert receipt('BEGIN|%s|speedrun|1649' % run) == 1
assert qqtEventRun == run
label = qqtEventExitBlocked()
assert label == expect['speedrun'], label
print 'PASS: armed speedrun run blocks the current account in the game scene'

# 3. Warning text: the four consequences and "not fixed yet" wording lead.
messages[:] = []
qqtEventExitWarn(label)
assert messages[0] == ('kind', 2), messages[0]
box = [e for e in messages if e[0] == 'box']
assert len(box) == 1 and box[0][4] == 'UI.SysMsgbox' and box[0][5] == -12
text = message_text()
for expected in (expect['no_exit'],
                 expect['no_settle'],
                 expect['no_level'],
                 expect['no_item'],
                 expect['no_pet'],
                 expect['unfixed'],
                 expect['finish']):
    assert expected in text, expected
for banned in (expect['ban'], expect['neverfix'], expect['forever']):
    assert banned not in text, banned
assert message_title() == expect['title']
lines = text.split('\n')
assert expect['no_settle'] in lines[2] and expect['no_pet'] in lines[3]
print 'PASS: warning names all four consequences in the leading lines and avoids ban/permanent claims'

# 4. The one-button result closes the retail box instead of leaving the room.
captures[:] = []
shown['UI.SysMsgbox'] = 1
ui_OnMsgBoxResult(-12, 1)
assert box_results == [] and not shown['UI.SysMsgbox']
assert captures == ['UI']
ui_OnMsgBoxResult(-4, 1)
assert box_results == [(-4, 1)]
print 'PASS: -12 acknowledgement closes the box and chains every other dialog id'


# 4b. Native exit confirmations (h=-1 execStr, h=-2/-6) are refused while
# the contest is live, and untouched for every other confirmation.
receipt('BEGIN|%s|speedrun|1649' % run)
assert qqtEventExitBlocked()
shown['UI.SysMsgbox'] = 1
box_results[:] = []
execStr = 'LeaveRoom(uin)'
ui_OnMsgBoxResult(-1, 1)
assert box_results == [], box_results
assert not shown['UI.SysMsgbox']
assert messages[-1][0] == 'box'
execStr = ''
ui_OnMsgBoxResult(-1, 1)
assert box_results == [(-1, 1)]
execStr = 'GetLeaveWord()'
ui_OnMsgBoxResult(-1, 1)
assert box_results == [(-1, 1), (-1, 1)]
for handle in (-2, -6):
    shown['UI.SysMsgbox'] = 1
    before = len(box_results)
    ui_OnMsgBoxResult(handle, 1)
    assert len(box_results) == before, box_results
    assert not shown['UI.SysMsgbox']
    ui_OnMsgBoxResult(handle, 0)
    assert box_results[-1] == (handle, 0)
print 'PASS: native leave confirmations are refused only inside a live contest'

# 4c. -12 acknowledgement releases capture to the UI root and scene focus.
captures[:] = []
shown['UI.SysMsgbox'] = 1
ui_OnMsgBoxResult(-12, 1)
assert not shown['UI.SysMsgbox'] and captures == ['UI'], captures
print 'PASS: warning acknowledgement closes the box and restores input capture'

# 4d. The guard asks the verified native practice flag only.
practice_status_value = 1
assert qqtEventExitBlocked() == ''
practice_status_value = 0
assert qqtEventExitBlocked()
print 'PASS: native practice status excludes practice play from the guard'

qqtEventRulesText[0] = 'r1\nr2\nr3\nr4'
rules = (qqtEventExitRulesText + '\n\n' + qqtEventRulesText[0]).split('\n')
assert len(rules) == 10, len(rules)
# The product deliberately wraps "adventure level / cannot restore" over two
# visual lines for narrow labels; those five visible lines are read in order.
head = ''.join(rules[:5])
for expected in (expect['no_settle'], expect['no_level'],
                 expect['no_item'], expect['no_pet'],
                 expect['unfixed']):
    assert expected in head, expected
assert qqtEventLineCounts['UI.qqtEventRules.message'] == 10
print 'PASS: rules entry shows all four consequences plus the unfixed notice (10 lines)'

# 5. Terminal and non-contest lifecycles release the block.
receipt('FLUSH|%s' % run)
assert qqtEventFlush == 1 and qqtEventExitBlocked() == ''
print 'PASS: FLUSH (server-terminal, waiting END) allows exit'
receipt('END|%s|cleared|65000|2|0|true|true' % run)
assert not qqtEventRun and qqtEventExitBlocked() == ''
print 'PASS: END clears the run and allows exit'
receipt('BEGIN|%s|damage|1650' % run2)
assert qqtEventExitBlocked()
receipt('NONE')
assert not qqtEventRun and qqtEventExitBlocked() == ''
print 'PASS: NONE clears the armed run'
receipt('BEGIN|%s|lowtier|1649' % run3)
assert qqtEventExitBlocked()
account = 1000002
assert qqtEventExitBlocked() == ''
qqtEventPump(0)
assert qqtEventAccount == 1000002 and not qqtEventRun
print 'PASS: stale run for another account is not blocked and the account switch clears it'
account = 1000001
receipt('BEGIN|%s|lowtier|1649' % run)
assert qqtEventExitBlocked()
scene = 'room'
assert qqtEventExitBlocked() == ''
scene = 'selRoom'
assert qqtEventExitBlocked() == ''
scene = 'game'
practice_status_value = 1
assert qqtEventExitBlocked() == ''
practice_status_value = 0
qqtEventReplay = 'token'
qqtScreenViewing = -1
assert qqtEventExitBlocked() == ''
qqtEventReplay = ''
qqtScreenViewing = 0
assert qqtEventExitBlocked()
print 'PASS: room/lobby, practice and replay are never blocked'

# 6. BEGIN handshake window: armed but no BEGIN yet, still inside the game.
qqtEventResetAccount(account)
qqtEventExpectBegin = 1
qqtEventTab = 'damage'
assert qqtEventExitBlocked() == expect['damage']
qqtEventExpectBegin = 0
assert qqtEventExitBlocked() == ''
print 'PASS: pre-BEGIN handshake window blocks, and clears with BEGIN/END/NONE state'
'''

GAME_FIXTURE = r'''
calls = []
class Node(object): pass
class UI_children_game(object):
    def OnAccel_OnEscape():
        calls.append('escape')
        return 1
    class children:
        class pveFuncDlg:
            class children:
                class leaveBtn:
                    def OnClick(this):
                        calls.append('leaveBtn')
                class storageBtn:
                    def OnClick(this):
                        calls.append('storage')
        class playerListDlg:
            class children:
                class leave:
                    def OnClick(this):
                        calls.append('leave')
Win_IsVisible = lambda path: 0
'''

GAME_CHECKS = r'''
# The guard is the real function exported by the uiMain payload above; the two
# modules keep separate globals and only share the __builtin__ export.
def set_guard(label):
    import __builtin__
    __builtin__.qqtEventExitBlocked = lambda: label
def warn_calls():
    import __builtin__
    return __builtin__.qqtEventExitWarnWitness
import __builtin__
witness = []
__builtin__.qqtEventExitWarnWitness = witness
real_warn = __builtin__.qqtEventExitWarn
def spy_warn(label):
    witness.append(label)
    return real_warn(label)
__builtin__.qqtEventExitWarn = spy_warn

leaveBtn = UI_children_game.children.pveFuncDlg.children.leaveBtn
leave = UI_children_game.children.playerListDlg.children.leave
storage = UI_children_game.children.pveFuncDlg.children.storageBtn
original_leave = leaveBtn.__dict__['OnClick']
original_player = leave.__dict__['OnClick']
original_escape = UI_children_game.__dict__['OnAccel_OnEscape']
# Native resolves these class attributes as plain functions and passes the
# widget object explicitly; Python 2 unbound-method binding is not involved.
def clickLeave():
    leaveBtn.__dict__['OnClick'](leaveBtn)
def clickPlayerLeave():
    leave.__dict__['OnClick'](leave)
def clickStorage():
    storage.__dict__['OnClick'](storage)
def pressEscape():
    UI_children_game.__dict__['OnAccel_OnEscape']()

# Blocked: neither native LeaveGame callback runs; the warning is shown instead.
set_guard(expect['speedrun'])
calls[:] = []
clickLeave()
clickPlayerLeave()
pressEscape()
assert calls == [], calls
assert witness == [expect['speedrun']] * 3, witness
print 'PASS: blocked leaveBtn/player-list leave/Escape never reach the original callbacks'

# The retail Escape callback must still close a visible message box first.
Win_IsVisible = lambda path: 1
restores = []
__builtin__.qqtEventExitRestoreCapture = lambda: restores.append('UI')
calls[:] = []
pressEscape()
assert calls == ['escape'] and restores == ['UI'], (calls, restores)
assert len(witness) == 3
Win_IsVisible = lambda path: 0
print 'PASS: Escape still closes the visible native message box while blocked'

# Allowed: original callbacks run unchanged with the same arguments/returns.
set_guard('')
witness[:] = []
calls[:] = []
clickLeave()
clickPlayerLeave()
assert calls == ['leaveBtn', 'leave'], calls
assert witness == []
class Args(object):
    def OnClick(this, value=None):
        calls.append(('args', value))
        return 'kept'
wrapped = qqtWrapGameContestLeave(Args.__dict__['OnClick'])
assert wrapped(None, 7) == 'kept' and calls[-1] == ('args', 7)
print 'PASS: non-contest exits keep the original callbacks, arguments and return value'

# Repeated payload execution must not stack wrappers (no recursion, no drops).
set_guard(expect['damage'])
installed_leave = leaveBtn.__dict__['OnClick']
qqtInstallGameContestExit()
assert leaveBtn.__dict__['OnClick'] is installed_leave
assert UI_children_game.__dict__['OnAccel_OnEscape'].qqtGameContestExitWrapped
# The payload already installed its wrappers at load time; a second install
# must reuse those exact objects instead of stacking another layer.
assert original_leave.qqtGameContestLeaveWrapped
assert original_player.qqtGameContestLeaveWrapped
assert original_escape.qqtGameContestExitWrapped
witness[:] = []
calls[:] = []
clickLeave()
assert calls == [] and witness == [expect['damage']]
assert storage.__dict__['OnClick'] is not None
clickStorage()
assert calls == ['storage']
print 'PASS: duplicate install keeps one wrapper and unrelated buttons are untouched'

# Missing shared export fails open, exactly like an older client payload.
real_blocked = __builtin__.qqtEventExitBlocked
del __builtin__.qqtEventExitBlocked
calls[:] = []
clickLeave()
assert calls == ['leaveBtn'], calls
print 'PASS: missing uiMain guard export falls back to the retail exit'
'''

EXPECT = {
    'speedrun': u'探险速通挑战',
    'damage': u'累计伤害挑战',
    'title': u'赛事进行中',
    'no_exit': u'禁止主动退出',
    'no_settle': u'无法结算',
    'no_level': u'探险等级无法调回',
    'no_item': u'道具无法使用',
    'no_pet': u'宠物无法更换',
    'unfixed': u'该异常当前版本暂未修复',
    'finish': u'请完成赛事后再退出',
    'ban': u'封号',
    'neverfix': u'永久不可修复',
    'forever': u'将会永久',
}

EXPECT_BYTES = dict((key, value.encode('gbk')) for key, value in EXPECT.items())


def py2_bytes_dict(mapping):
    """Python 3 repr() of bytes carries a b prefix Python 2.3 rejects."""
    return '{' + ', '.join('%r: %s' % (key, repr(value)[1:])
                           for key, value in sorted(mapping.items())) + '}'


def byte_literal(value):
    return repr(value.encode('gbk'))[1:]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--candidate-root', type=Path)
    parser.add_argument('--output-root', type=Path)
    args = parser.parse_args()
    import importlib.util
    spec = importlib.util.spec_from_file_location(
        'ui_patch', ROOT / 'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)

    script = ''
    for name in ('uiMain', 'uiGame'):
        payload = patch.payload_for(ROOT / 'scripts/feature-ui' / (name + '.py')).decode('ascii')
        if args.candidate_root:
            import sys
            sys.path.insert(0, str(ROOT / 'build-assets/pytools'))
            from xdis.load import load_module
            code = load_module(str(args.candidate_root / 'res/uiRes' / (name + '.pyc')))[3]
            found = [v.encode('latin1') if isinstance(v, str) else v for v in code.co_consts
                     if isinstance(v, (str, bytes)) and b'QQT_FEATURE_UI_V1' in
                     (v.encode('latin1') if isinstance(v, str) else v)]
            assert len(found) == 1, (name, 'candidate payload')
            assert found[0].decode('ascii') == payload, (name, 'candidate payload differs from source')
        script += 'compile(%r, %r, "exec")\nprint "PASS: compiled %s payload in Python 2.3"\n' % (
            payload, name, name)

    events = (ROOT / 'scripts/feature-ui/events_fragment.py').read_text(encoding='utf-8')
    events = events.replace('coding: utf-8', 'coding: ascii')
    escaped = ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in events.encode('gbk'))
    game_source = (ROOT / 'scripts/feature-ui/uiGame.py').read_text(encoding='utf-8')
    start = game_source.index('# Contest exit protection. Native LeaveGame')
    block = game_source[start:]
    block = ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in block.encode('gbk'))

    script += 'expect = %s\n' % py2_bytes_dict(EXPECT_BYTES)
    script += 'main_globals = {"__builtins__": __builtins__, "expect": expect}\n'
    script += 'exec %r in main_globals, main_globals\n' % MAIN_FIXTURE
    script += 'exec %r in main_globals, main_globals\n' % escaped
    script += 'exec %r in main_globals, main_globals\n' % MAIN_CHECKS
    script += 'game_globals = {"__builtins__": __builtins__, "expect": expect}\n'
    script += 'exec %r in game_globals, game_globals\n' % GAME_FIXTURE
    script += 'exec %r in game_globals, game_globals\n' % block
    script += 'exec %r in game_globals, game_globals\n' % GAME_CHECKS
    script += ('print "PASS: contest exit guard and uiGame wiring in real Python 2.3 '
               '(synthetic widget/message-box APIs; no client or server process)"\n')

    temporary = (args.output_root or ROOT / 'build/contest-exit-20261105/python23').resolve()
    try:
        temporary.relative_to(Path(r'E:\QQ堂').resolve())
    except ValueError:
        parser.error('--output-root must remain beneath E:\\QQ堂')
    temporary.mkdir(parents=True, exist_ok=True)
    powershell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    with tempfile.TemporaryDirectory(prefix='contest-exit-', dir=temporary) as directory:
        path = Path(directory) / 'contest_exit.py'
        path.write_bytes(script.encode('ascii'))
        subprocess.run([str(powershell), '-NoProfile', '-NonInteractive',
                        '-ExecutionPolicy', 'Bypass', '-File',
                        str(ROOT / 'scripts/run-python23.ps1'),
                        '-PythonDll', str(args.client.resolve() / 'python23.dll'),
                        '-ScriptFile', str(path)], check=True)


if __name__ == '__main__':
    main()

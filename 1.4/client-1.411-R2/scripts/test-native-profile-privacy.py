"""Check profile masking and action routing in the retail Python 2.3 DLL."""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile


FIXTURE = r'''
class Node: pass
UI = Node()
UI.children = Node()
UI.children.playerInfoDlg = Node()
UI.children.playerInfoDlg.children = Node()
for name in ('QQ', 'avtUin', 'addFriendBtn', 'deleteFriendBtn', 'privateChatBtn', 'spark'):
    setattr(UI.children.playerInfoDlg.children, name, Node())
uiPlayerInfoDlg = 'UI.playerInfoDlg'
uiAddFriendDlg = 'UI.requestMakeFriendsDlg'
uiSparkDlg = 'UI.sparkDlg'
soundLeave = 'leave'
calls = []
detail = Node()
def GetPlayerDetail(): return detail
def record(name):
    def call(*args): calls.append((name, args))
    return call
for name in ('Win_SetText', 'Win_ShowWidget', 'Win_SetFocus', 'ui_setCapture',
             'DoFriendTask', 'NotifyWisper', 'PlaySound'):
    globals()[name] = record(name)
def Win_GetText(path):
    assert path != uiPlayerInfoDlg + '.QQ', 'routing read masked text'
    return 'Player\nName'
def GetPlayerNickNamebyUin(account, mode):
    calls.append(('nickname', (account, mode)))
    return 'Player\nName'
'''

CHECKS = r'''
for account, masked in ((10001, '1***1'), (1000001, '1*****1'),
                        (long('4294967295'), '4********5'),
                        (123456789, '1*******9'), (None, '*'), ('', '*'),
                        (0, '*'), (1, '*'), (12, '*'), (-123, '*'), ('1***1', '*')):
    assert qqtMaskProfileUin(account) == masked
assert UI.children.playerInfoDlg.children.QQ.caption == '*'
assert UI.children.playerInfoDlg.children.QQ.visible == 1

# Use a separate screen namespace, as the real formatter does.
screen = {'Win_SetText': Win_SetText}
exec "def fill():\n Win_SetText('UI.playerInfoDlg.QQ', 'unmasked')\n Win_SetText('UI.playerInfoDlg.nickName', 'Player')\n" in screen
original = screen['Win_SetText']
for account in (10001, 1000001, 10001, long('4294967295'), 0, 1000001):
    detail.m_dwFriendUin = account
    calls[:] = []
    qqtFillPrivateProfile(screen['fill'])
    assert calls == [('Win_SetText', ('UI.playerInfoDlg.QQ', qqtMaskProfileUin(account))),
                     ('Win_SetText', ('UI.playerInfoDlg.nickName', 'Player'))]
    assert screen['Win_SetText'] is original
exec "def fail():\n raise ValueError('formatter failure')\n" in screen
try:
    qqtFillPrivateProfile(screen['fail'])
except ValueError: pass
else: raise AssertionError('formatter error lost')
assert screen['Win_SetText'] is original

for account in (10001, long('4294967295'), 1000001):
    detail.m_dwFriendUin = account
    calls[:] = []
    qqtProfileAddFriend(None)
    assert friendUin == account
    assert ('nickname', (account, 0)) in calls
    assert ('Win_SetText', (uiAddFriendDlg + '.name', 'PlayerName')) in calls
    qqtProfileDeleteFriend(None)
    assert ('DoFriendTask', ('', 0, account, 2)) in calls
    qqtProfilePrivateChat(None)
    assert ('NotifyWisper', ('Player\nName', account)) in calls
    qqtProfileSpark(None)
    assert beSparkedUin == account
    assert ('Win_SetText', (uiSparkDlg + '.spouseName', 'Player\nName')) in calls
print 'Python 2.3 profile privacy and routing passed'
'''


def main():
    root = Path(__file__).resolve().parent.parent
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--python-dll', type=Path, required=True)
    args = parser.parse_args()
    spec = importlib.util.spec_from_file_location('feature_patch', root / 'scripts/patch-python23-feature-ui.py')
    patcher = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patcher)
    # Compile the complete release payloads using the client interpreter.
    checks = []
    for module in ('uiMain', 'uiSelRoom'):
        payload = patcher.payload_for(root / ('scripts/feature-ui/' + module + '.py'))
        checks.append('compile(%r, %r, "exec")' % (payload.decode('ascii'), module))
    source = (root / 'scripts/feature-ui/uiMain.py').read_text(encoding='utf-8')
    privacy = source[source.index('def qqtMaskProfileUin('):source.index('# The original guide-bar')]
    script = '\n'.join(checks) + '\n' + FIXTURE + '\n' + privacy + '\n' + CHECKS
    powershell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    with tempfile.TemporaryDirectory(prefix='qqt-profile-python23-') as directory:
        path = Path(directory) / 'check.py'
        path.write_bytes(script.encode('ascii'))
        subprocess.run([str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
                        str(root / 'scripts/run-python23.ps1'), '-PythonDll', str(args.python_dll.resolve()),
                        '-ScriptFile', str(path)], check=True)


if __name__ == '__main__':
    main()

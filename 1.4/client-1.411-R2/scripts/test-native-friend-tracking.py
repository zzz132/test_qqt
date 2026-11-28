"""Run the tracking payload in the retail Python 2.3 DLL with API doubles."""
import argparse
import os
from pathlib import Path
import subprocess
import tempfile


FIXTURE = r'''
class Node: pass
class TStatic: pass
class TDlg: pass
class TLabel: pass
class TButton: pass
UI = Node()
UI.children = Node()
for name in ('playerMenu', 'playerInfoDlg', 'room', 'selRoom'):
    node = Node()
    node.children = Node()
    setattr(UI.children, name, node)
UI.children.playerMenu.children.traceBtn = Node()
UI.children.playerInfoDlg.children.traceBtn = Node()
UI.children.room.children.leave = Node()
UI.children.room.children.leave.OnClick = lambda this: None
UI.children.selRoom.children.pwRoom = Node()
UI.children.selRoom.children.pwRoom.children = Node()
UI.children.selRoom.children.pwRoom.children.confirm = Node()
passwordNamespace = {'roomID': 0}
exec 'def confirm(this): pass' in passwordNamespace
UI.children.selRoom.children.pwRoom.children.confirm.OnClick = passwordNamespace['confirm']
UI.children.playerMenu.OnSelfShow = lambda: None
calls = []
messages = []
class NativeFeatures:
    def friend_track_ready(this):
        calls.append(('ready', ()))
        return 1
    def adventure_notice(this):
        if messages: return messages.pop(0)
        return ''
qqtNativeFeatures = NativeFeatures()
def qqtReceiveSpectator(*args): return 0
def qqtReceiveAdventureTier(*args): return 0
def record(name):
    def call(*args): calls.append((name, args))
    return call
for name in ('Win_Timer', 'Win_ShowWidget', 'Win_ShowMsgBox', 'ui_msgBox',
             'ui_setCapture', 'Win_SetText', 'Win_SetFocus', 'Win_EnableWidget',
             'CloseC2CDealDlg', 'SetWisperPlayer', 'SectionChat', 'RoomChat', 'EnterRoom', 'doUI'):
    globals()[name] = record(name)
screen = 'selRoom'
section = 1
def Win_GetCurScreen(): return screen
def GetLocalUin(): return 1
def GetAttribute(target, attr): return target == 2
def Win_IsVisible(path): return 0
def Win_GetText(path): return '*'
def GetPlayerDetail():
    info = Node()
    info.m_dwFriendUin = 2
    return info
def sc_getCurSectInfo():
    info = Node()
    info.m_nSectionID, info.m_iServerID = section, 1
    return info
def GetSectionInfo(ch, area, index):
    info = Node()
    info.m_nSectionID, info.m_iServerID = index + 1, 1
    return info
class Channel:
    def getChannelCnt(this): return 1
    def getAreaCnt(this, ch): return 1
    def getSectCnt(this, ch, area): return 2
    def login(this, *args): calls.append(('login', args))
uin, friendUin, friendCnt, roomID = 1, 2, 1, 8
bC2CDealShow = 0
uiPlayerMenu, uiPlayerInfoDlg = 'UI.playerMenu', 'UI.playerInfoDlg'
'''

CHECKS = r'''
import __builtin__
state = __builtin__.qqtFriendTracking
def reply(sectionID, room, status, locked=0):
    # Reuse every existing query/requery case to verify native routing order.
    command = '/qqt friend-track %d 2' % state['pending']['request']
    sender = 'SectionChat'
    if screen == 'room': sender = 'RoomChat'
    routed = [call for call in calls if call[0] in ('SetWisperPlayer', 'SectionChat', 'RoomChat')]
    assert routed[-3:] == [('SetWisperPlayer', (0, '')),
                           ('SectionChat', (0, '/kinchat off')),
                           (sender, (0, command))], 'tracking chat routing order'
    message = 'QQT_FRIEND_TRACK|%d|2|ok|%d|%d|%d|%d' % (state['pending']['request'], sectionID, room, status, locked)
    messages.append(message)
    qqtTrackTick('UI.qqtFriendTrackTimer')
    assert not messages
qqtTrackProfileClick(None)
reply(1, 17, 2)
assert ('EnterRoom', (17, '')) in calls
assert passwordNamespace['roomID'] == 17
screen = 'room'
qqtTrackTick('UI.qqtFriendTrackTimer')
assert state['pending'] is None
screen = 'selRoom'
qqtTrackStart(2)
reply(2, 17, 2)
assert ('login', (1, 0, 0, 1)) in calls
section = 2
qqtTrackTick('UI.qqtFriendTrackTimer')
assert state['pending']['stage'] == 'query'
reply(2, 17, 2, 1)
assert ('ui_setCapture', ('UI.selRoom.pwRoom',)) in calls
assert state['pending'] is None
screen, roomID = 'room', 8
qqtTrackStart(2)
reply(2, 17, 2)
assert state['pending']['stage'] == 'confirm'
QQTFriendTrackConfirm.children.cancel().OnClick()
assert state['pending'] is None
qqtTrackStart(2)
reply(2, 17, 2)
QQTFriendTrackConfirm.children.confirm().OnClick()
assert ('doUI', ('UI.room.leave', 'OnClick')) in calls
assert state['pending']['stage'] == 'leave'
screen = 'selRoom'
qqtTrackTick('UI.qqtFriendTrackTimer')
reply(2, 17, 3)
assert state['pending'] is None
print 'Python 2.3 tracking transitions passed'
'''


def main():
    root = Path(__file__).resolve().parent.parent
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--python-dll', type=Path, default=root / 'client/original/python23.dll')
    parser.add_argument('--native', type=Path, help='Also verify the built qqtfeatures.pyd exports tracking readiness')
    args = parser.parse_args()
    source = '\n'.join((root / 'scripts/feature-ui' / name).read_text(encoding='utf-8')
                       for name in ('adventure_progress_fragment.py', 'friend_tracking_fragment.py')).encode('gbk')
    # Emit one ASCII script. PyRun_SimpleString requires LF, unlike file parsing.
    escaped = ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in source)
    script = FIXTURE + '\nexec ' + repr(escaped) + '\n' + CHECKS
    if args.native:
        script = ('import sys\nsys.path.insert(0, %r)\nimport qqtfeatures\n'
                  'assert qqtfeatures.friend_track_ready() == 0\n' % str(args.native.resolve().parent)) + script
    powershell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    with tempfile.TemporaryDirectory(prefix='qqt-track-python23-') as directory:
        path = Path(directory) / 'smoke.py'
        path.write_bytes(script.encode('ascii'))
        subprocess.run([str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
                        str(root / 'scripts/run-python23.ps1'), '-PythonDll', str(args.python_dll.resolve()),
                        '-ScriptFile', str(path)], check=True)


if __name__ == '__main__': main()

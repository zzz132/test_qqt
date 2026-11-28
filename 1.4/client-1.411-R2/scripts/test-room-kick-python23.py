"""Run original retail room callbacks and the kick guard in Python 2.3.

Seat OnClick/OnRClick, ShowKickoutDlg and dialog callbacks come from uiRoom.pyc.
Native UI/network APIs are recording doubles; no client or server is started.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import shutil
import subprocess
import sys


CHECKS = r'''
import marshal
f=open(pyc_path,'rb');f.read(8);room_code=marshal.load(f);f.close()
payloads=[c for c in room_code.co_consts if type(c)==str and 'QQT_FEATURE_UI_V1' in c]
assert len(payloads)==1
payload=payloads[0]
guard_source=payload[payload.index('qqtOriginalKickoutDlg ='):payload.index('def qqtEnableTeamColors():')]
assert guard_source==expected_guard_source
def code_path(code,path):
    for name in path.split('/'):
        matches=[c for c in code.co_consts if type(c)==type(code) and c.co_name==name]
        assert len(matches)==1,(name,len(matches))
        code=matches[0]
    return code
def retail(path): return type(lambda:None)(code_path(room_code,path),globals())
class Node: pass
class Button: pass
class DialogChildren: kickOutBtn=Button
class Dialog: children=DialogChildren
class RoomChildren: kickOutDlg=Dialog
class UI_children_room: children=RoomChildren
shown,enabled,sent,native_calls,texts={}, {}, [], [], {}
uin,selected_seat,kickOutPlayerID=1000001,2,-1
isMaster,isMeReady,target_owner,target_card=0,0,0,0
actor_identity,target_identity,target_account=0,0,1000002
soundUI='original-room-sound'
def Win_IsVisible(path): return shown.get(path,0)
def Win_ShowWidget(path,value): shown[path]=value
def Win_EnableWidget(path,value): enabled[path]=value
def Win_GetMyPath(): return 'UI.room.player%d'%(selected_seat+1)
def Win_GetText(path): return str(target_account)
def getMyIdx(): return selected_seat+1
def getMyIdx2(): return selected_seat+1
def getUinbySeatID(seat): return target_account
def fetch_PlayerIdentityByUin(account):
    if account==uin:return actor_identity
    return target_identity
def RoomChat(*args): sent.append(args)
def SetPlayerModeInfo(*args): native_calls.append(('profile',args))
def PlaySound(*args): native_calls.append(('sound',args))
def GetMyIdentity(): raise AssertionError('boolean identity must not be forged/read as a mask')
def UserClickSeatInRoom(seat,action):
    native_calls.append(('native-seat',(seat,action)))
    # This is a native boundary double, not a substitute for retail callbacks.
    if action==0 and target_account>0 and target_account!=uin and not target_owner and not target_identity&0x2000:
        ShowKickoutDlg(seat)
native_seat=UserClickSeatInRoom
ShowKickoutDlg=retail('ShowKickoutDlg')
prefix='UI_children_room/children/'
original_kick=retail(prefix+'kickOutDlg/children/kickOutBtn/OnClick')
Button.OnClick=original_kick
left=retail(prefix+'player1/OnClick')
right=retail(prefix+'player1/OnRClick')
lookover=retail(prefix+'kickOutDlg/children/lookoverBtn/OnClick')
# The native seat operation is a binding, not code defined in uiRoom.pyc.
assert 'UserClickSeatInRoom' in left.func_code.co_names
assert 'UserClickSeatInRoom' in original_kick.func_code.co_names
assert 'UserClickSeatInRoom' not in [c.co_name for c in room_code.co_consts if type(c)==type(room_code)]
# Original callback really delegates to the native branch.
original_kick(None)
assert ('native-seat',(-1,0)) in native_calls
exec guard_source
identities=(0,0x2000,0x10000,0x20000,0x40000,0x80000,0x22000,0x42000,0x82000)
count=0
for isMaster in (0,1):
    for actor_identity in identities:
        for target_identity in identities:
            for isMeReady in (0,1):
                shown.clear();enabled.clear();sent[:]=[];native_calls[:]=[]
                target_account,target_owner,target_card=1000002,1,1
                allowed=bool(actor_identity&0x40000 or (actor_identity&0x20000 and not target_identity&0x40000) or
                    (not actor_identity&0x60000 and isMaster and not target_identity&0xe0000))
                before=isMaster
                left(None)
                if allowed:
                    assert shown.get('UI.room.kickOutDlg')==1
                    assert enabled['UI.room.kickOutDlg.kickOutBtn']
                    assert ('native-seat',(selected_seat,0)) not in native_calls
                    assert kickOutPlayerID==selected_seat
                else:
                    # Also exercise the real ShowKickoutDlg owner-based enable,
                    # which the guard must override for protected identities.
                    ShowKickoutDlg(selected_seat)
                    assert not enabled['UI.room.kickOutDlg.kickOutBtn']
                Button.OnClick.im_func(None)
                expected=[]
                if allowed:expected=[(0,'/qqt staff-kick 1000002')]
                assert sent==expected,(actor_identity,target_identity,isMaster,sent)
                assert isMaster==before
                count+=1
# Original right-click and lookover still reach native player information.
sent[:]=[];native_calls[:]=[]
right();lookover(None)
assert native_calls.count(('native-seat',(selected_seat,1)))==2
assert not sent
# Empty seats still call the original operation (opening/closing a seat).
target_account=0;native_calls[:]=[]
left(None)
assert ('native-seat',(selected_seat,0)) in native_calls
# A replaced target, closed dialog or modal must never dispatch a kick.
actor_identity,isMaster,target_identity=0x40000,0,0
for blocker in ('occupant','identity','closed','UI.playerInfoDlg','UI.SysMsgbox'):
    shown.clear();sent[:]=[]
    target_account=1000002
    ShowKickoutDlg(selected_seat)
    if blocker=='occupant':target_account=1000003
    elif blocker=='identity':actor_identity=0
    elif blocker=='closed':shown['UI.room.kickOutDlg']=0
    else:shown[blocker]=1
    Button.OnClick.im_func(None)
    assert not sent,blocker
    actor_identity=0x40000
for target_account in (-1,0,uin):
    shown.clear();sent[:]=[]
    ShowKickoutDlg(selected_seat);Button.OnClick.im_func(None)
    assert not sent
for modal in ('UI.playerInfoDlg','UI.SysMsgbox'):
    shown.clear();shown[modal]=1;sent[:]=[];target_account=1000002
    left(None)
    assert not shown.get('UI.room.kickOutDlg')
    Button.OnClick.im_func(None)
    assert not sent
print 'PASS: %d retail Python 2.3 identity/owner/ready cases; real seat/menu/dialog callbacks, stale target/modal checks and unchanged owner/profile actions'%count
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    spec = importlib.util.spec_from_file_location('helpers', root/'scripts/test-pet-codex-python23.py')
    helpers = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(helpers)
    source = (root/'scripts/feature-ui/uiRoom.py').read_text(encoding='utf-8')
    guard = source[source.index('qqtOriginalKickoutDlg ='):source.index('def qqtEnableTeamColors():')]
    args.output.mkdir(parents=True, exist_ok=True)
    # Patch only a disposable PYC. Execute the guard read back from its actual
    # marshalled payload, alongside the unchanged retail callback code objects.
    patched = args.output/'uiRoom.pyc'
    shutil.copy2(args.client.resolve()/'res/uiRes/uiRoom.pyc', patched)
    sys.path.insert(0, str(root/'build-assets/pytools'))
    spec = importlib.util.spec_from_file_location('patcher', root/'scripts/patch-python23-feature-ui.py')
    patcher = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patcher)
    patcher.patch(patched, root/'scripts/feature-ui/uiRoom.py')
    patcher.verify(patched, root/'scripts/feature-ui/uiRoom.py')
    script = 'pyc_path=%s\nexpected_guard_source=%r\n' % (
        helpers.literal(str(patched.resolve())), helpers.escaped(guard))
    script += CHECKS
    path = args.output/'retail-kick-smoke.py'
    path.write_bytes(script.encode('ascii'))
    powershell = Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
        str(root/'scripts/run-python23.ps1'), '-PythonDll', str(args.client.resolve()/'Python23.dll'),
        '-ScriptFile', str(path.resolve())], check=True)


if __name__ == '__main__': main()

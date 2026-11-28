#!/usr/bin/env python3
"""Compile the full feature UI and execute codex callbacks/widgets in retail Python 2.3."""
import argparse
import ast
import importlib.util
import os
from pathlib import Path
import subprocess
import struct


def escaped(source):
    return "".join(chr(byte) if byte < 128 else "\\x%02x" % byte for byte in source.encode("gbk"))


def literal(value):
    return repr(value.encode("gbk"))[1:]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--python-dll", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--ui-directory", type=Path)
    parser.add_argument("--native-replies", type=Path, help="Length-prefixed GBK records captured by the compiled native receiver")
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    path = root / "scripts/feature-ui/uiMain.py"
    source = path.read_text(encoding="utf-8")
    spec = importlib.util.spec_from_file_location("feature_patch", root / "scripts/patch-python23-feature-ui.py")
    helper = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(helper)
    fixture_spec=importlib.util.spec_from_file_location('codex_fixture',root/'scripts/test-pet-codex-ui.py')
    fixture=importlib.util.module_from_spec(fixture_spec);fixture_spec.loader.exec_module(fixture)
    selected=[fixture.codex_source()]
    script = "compile(%r,'full-feature-ui','exec')\n" % helper.payload_for(path).decode("ascii")
    if args.ui_directory:
        script += "import marshal\n"
        for module in ("uiMain", "uiSelRoom", "uiRoom"):
            script += "f=open(%s,'rb');f.read(8);code=marshal.load(f);f.close()\n" % literal(str(args.ui_directory.resolve() / (module + ".pyc")))
            script += "payloads=[x for x in code.co_consts if type(x)==str and x.find('QQT_FEATURE_UI_V1')>=0]\nassert len(payloads)==1\ncompile(payloads[0],'staged-%s','exec')\n" % module
    script += """class TButton: pass
class TDlg: pass
class TStatic: pass
class TLabel: pass
class Static: pass
import time as qqtPetCodexTime
dt_center=1
dt_vcenter=2
class UI:
    class children:
        class playerInfoDlg:
            class children:pass
calls=[]
Win_SetDrawColor=lambda *args:calls.append(('color',args))
Win_SetDrawTexRect=lambda *args:calls.append(('tex',args))
Win_SetDrawWinRect=lambda *args:calls.append(('dest',args))
Win_EnableWidget=lambda *args:calls.append(('enable',args))
Win_Timer=lambda *args:calls.append(('timer',args))
Win_SetText=lambda *args:calls.append(('text',args))
Win_SetImg=lambda *args:calls.append(('img',args))
Win_ShowWidget=lambda *args:calls.append(('show',args))
Win_GetCurScreen=lambda:'selRoom'
GetLocalUin=lambda:1000001
ui_setCapture=lambda *args:calls.append(('capture',args))
SectionChat=lambda *args:calls.append(('section',args))
SetWisperPlayer=lambda *args:calls.append(('whisper',args))
RoomChat=lambda *args:calls.append(('room',args))
import sys
feature_module=type(sys)('qqtfeatures')
def feature_command(room,command):
    calls.append(('feature',(room,command)));return 1
feature_module.feature_command=feature_command
sys.modules['qqtfeatures']=feature_module
qqtBlueColor=lambda *args:args
qqtRoundBox=lambda *args:None
qqtGlossBox=lambda *args:None
"""
    sender = (root / 'scripts/feature-ui/feature_commands_fragment.py').read_text(encoding='utf-8')
    script += "exec %r\n" % escaped(sender)
    script += "exec %r\n" % (root / 'scripts/feature-ui/native_icon_fragment.py').read_text(encoding='ascii')
    script += "exec %r\n" % (root / 'scripts/feature-ui/pet_borders_fragment.py').read_text(encoding='ascii')
    script += "exec %r\n" % escaped("\n\n".join(selected))
    script += """qqtPetCodexProtocol=3
assert len(qqtPetCodexCards)==65
QQTPetCodexButton.__dict__['OnClick'](None)
assert ('capture',('UI.qqtPetCodex',)) in calls
assert ('feature',(0,'/qqt petcodex 3 0')) in calls
def reply(page,state=2,version=3):
    records=['%d,%d'%(row[0],state) for row in qqtPetCodexCards[page*12:page*12+12]]
    return qqtPetCodexPrefix+'%d,%d,65,65,4800,5050,4300,910,4600|'%(version,page)+';'.join(records)
for page in range(6):
    assert qqtPetCodexPage==page
    assert qqtUpdatePetCodexMessage(reply(page))==1
assert not qqtPetCodexPending and qqtPetCodexComplete
assert len(qqtPetCodexStates)==65
assert qqtPetCodexPercent(150)=='1.5%' and qqtPetCodexPercent(250)=='2.5%'
assert ('text',('UI.qqtPetCodex.value3','+9.1%')) in calls
assert QQTPetCodexButton.rect==(250,430,86,31) and QQTPetCodexButton.caption==''
assert QQTPetCodexDialog.rect==(40,26,720,548)
assert QQTPetCodexHelpDialog.rect==(148,113,504,374)
for i in range(5):QQTPetCodexDialog.children.next.__dict__['OnClick'](None)
assert qqtPetCodexViewPage==5 and len(qqtPetCodexVisibleCards)==5
assert qqtPetCodexVisibleCards[-1][0]==28085
assert ('show',('UI.qqtPetCodex.card5',0)) in calls
QQTPetCodexDialog.children.filter2.__dict__['OnClick'](None)
assert not qqtPetCodexVisibleCards
QQTPetCodexDialog.children.help.__dict__['OnClick'](None)
assert ('capture',('UI.qqtPetCodexHelp',)) in calls
QQTPetCodexHelpDialog.__dict__['OnEscape']()
assert calls[-1]==('capture',('UI.qqtPetCodex',))
qqtOpenPetCodex()
assert qqtUpdatePetCodexMessage(reply(0,3,2))==0
for page in range(6):assert qqtUpdatePetCodexMessage(reply(page,3))==1
qqtPetCodexSetFilter(2)
assert len(qqtPetCodexVisibleCards)==12
qqtPetCodexNextGrade()
assert len(qqtPetCodexVisibleCards)==11
qqtOpenPetCodex()
qqtPetCodexDeadline=0
qqtPetCodexTick(None)
assert not qqtPetCodexPending
assert qqtUpdatePetCodexMessage(reply(0))==0
print 'PASS: actual Python23 full UI compilation, six-page cache, filters, cards, pagination, help capture and timeout'
"""
    progress = (root / 'scripts/feature-ui/adventure_progress_fragment.py').read_text(encoding='utf-8')
    drain = next(node for node in ast.parse(progress).body if isinstance(node, ast.FunctionDef) and node.name == 'qqtDrainAdventureNotices')
    script += "exec %r\n" % escaped(ast.get_source_segment(progress, drain))
    script += """import __builtin__ as qqtAdventureNoticeBuiltins
def qqtAdvertiseBlastWave(): pass
class NativeCodex:
    def pet_codex_notice_ready(self): return 1
    def adventure_notice(self):
        if messages: return messages.pop(0)
        return ''
qqtNativeFeatures=NativeCodex()
messages=[]
qqtOpenPetCodex()
for page in range(6):
    assert ('feature',(0,'/qqt petcodex 3 %d raw'%page)) in calls
    messages.append('QQT_PET_CODEX|1000001|'+reply(page,3))
    QQTPetCodexDialog.__dict__['OnDraw']()
assert not qqtPetCodexPending and qqtPetCodexComplete
for index in range(12):
    card=qqtMakePetCodexCard(index)
    for name in ('label','rank','status'):
        assert getattr(card.children,name).textEdgeType==-1
qqtOpenPetCodex()
qqtRequestPetCodexPage(0)
qqtPetCodexDeadline=0
QQTPetCodexDialog.__dict__['OnDraw']()
assert qqtPetCodexPending and not qqtPetCodexNativePending
qqtPetCodexDeadline=0
QQTPetCodexDialog.__dict__['OnDraw']()
assert not qqtPetCodexPending
print 'PASS: real Python23 native queue -> OnDraw -> six pages without NotifyBroadcast/OnTimer; every caption disables glyph edges'
feature_module.feature_command=lambda room,command:0
qqtOpenPetCodex()
assert not qqtPetCodexPending and qqtPetCodexDeadline==0
del feature_module.feature_command
calls[:]=[]
qqtOpenPetCodex()
assert not qqtPetCodexPending
assert not [entry for entry in calls if entry[0] in ('section','room','feature')]
feature_module.feature_command=feature_command
Win_GetCurScreen=lambda:'room'
calls[:]=[]
qqtOpenPetCodex()
assert [entry for entry in calls if entry[0]=='feature']==[('feature',(1,'/qqt petcodex 3 0 raw'))]
assert not [entry for entry in calls if entry[0] in ('section','whisper','room')]
Win_GetCurScreen=lambda:'selRoom'
print 'PASS: rejected/missing native command fails immediately; room query uses one authenticated command without resetting human chat'
"""
    script += "exec %r\n" % escaped("""qqtPetCodexProtocol=4
qqtOpenPetCodex()
def snapshot_reply(page,request=None):
    rows=qqtPetCodexSnapshotCards[page*12:page*12+12]
    records=[]
    for card in rows:
        state=3*int(card[0]==28081)
        if card in qqtPetCodexCards: state=2
        records.append('%d,%d'%(card[0], state))
    return '|'.join(['宠物图鉴4',request or qqtPetCodexRequest,'fixture123',qqtPetCodexCatalogVersion(),
        '2026-10-28',str(page),'6','70,65,4800,5050,4300,910,4600',';'.join(records)])
old_request=qqtPetCodexRequest
for page in (5,0,2,0): messages.append('QQT_PET_CODEX|1000001|'+snapshot_reply(page))
QQTPetCodexDialog.__dict__['OnDraw']()
assert len(qqtPetCodexIncoming)==3 and not qqtPetCodexComplete
qqtPetCodexRetryAt=0
QQTPetCodexDialog.__dict__['OnDraw']()
assert calls[-1][0]=='feature' and calls[-1][1][1].endswith(' fixture123 1,3,4 raw')
for page in (4,3,1): messages.append('QQT_PET_CODEX|1000001|'+snapshot_reply(page))
QQTPetCodexDialog.__dict__['OnDraw']()
assert qqtPetCodexComplete and len(qqtPetCodexStates)==70 and not qqtPetCodexPending
qqtPetCodexSwitchTab(1)
assert ('text',('UI.qqtPetCodex.count','已收藏 1 / 5')) in calls
assert ('text',('UI.qqtPetCodex.pendingCount','1种待生效')) in calls
assert ('img',('UI.qqtPetCodex.card0.border','object/ui/pet/qqt_pet_border_orange.img')) in calls
qqtPetCodexSwitchTab(0)
assert ('text',('UI.qqtPetCodex.count','已生效 65 / 65')) in calls
qqtPetCodexRefresh()
assert qqtPetCodexRequest!=old_request
assert qqtUpdatePetCodexMessage(snapshot_reply(0,old_request))==1 and not qqtPetCodexIncoming
qqtPetCodexDeadline=0
QQTPetCodexDialog.__dict__['OnDraw']()
assert qqtPetCodexComplete and not qqtPetCodexPending and '上次读取结果' in qqtPetCodexError
Win_GetCurScreen=lambda:'room'
qqtOpenPetCodex()
assert [entry for entry in calls if entry[0]=='feature'][-1][1][0]==1
qqtUpdatePetCodexMessage('宠物图鉴4错误|'+qqtPetCodexRequest+'|catalog')
assert not qqtPetCodexPending and '目录不一致' in qqtPetCodexError
GetLocalUin=lambda:1000002
QQTPetCodexDialog.__dict__['OnDraw']()
assert not qqtPetCodexVisible and not qqtPetCodexStates and not qqtPetCodexIncoming
GetLocalUin=lambda:1000001
Win_GetCurScreen=lambda:'selRoom'
qqtPetCodexProtocol=3
print 'PASS: Python23 v4 missing-page retries, stale request isolation, cached display, room route, error reasons and account cleanup'
""")
    if args.native_replies:
        data = args.native_replies.read_bytes()
        replies = []
        while data:
            size = struct.unpack('<I', data[:4])[0]
            assert 0 < size <= 500 and len(data) >= size + 4
            replies.append(data[4:4+size])
            data = data[4+size:]
        assert len(replies) == 6
        script += "native_replies=[%s]\n" % ','.join(repr(r)[1:] for r in replies)
        if '宠物图鉴4|'.encode('gbk') in replies[0]:
            request = replies[0].decode('gbk').split('|')[3]
            script += "qqtPetCodexProtocol=4\nqqtOpenPetCodex()\nqqtPetCodexRequest=%r\n" % request
            script += 'page_order=(5,2,0,4,1,3)\n'
        else:
            script += 'qqtOpenPetCodex()\n'
            script += 'page_order=range(6)\n'
        script += """for page in page_order:
    messages.append(native_replies[page])
    QQTPetCodexDialog.__dict__['OnDraw']()
assert not qqtPetCodexPending and qqtPetCodexComplete
print 'PASS: Go server six-page payload -> native queue -> actual Python23 snapshot'
"""
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode("ascii"))
    powershell = Path(os.environ["WINDIR"]) / "SysWOW64/WindowsPowerShell/v1.0/powershell.exe"
    subprocess.run([str(powershell), "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", str(root / "scripts/run-python23.ps1"),
                    "-PythonDll", str(args.python_dll.resolve()), "-ScriptFile", str(args.output.resolve())], check=True)


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Run batch crafting with retail compose callbacks in the original Python 2.3 DLL.

UI/network APIs are recording doubles; no real client, account or server is used.
"""
import argparse
import os
from pathlib import Path
import subprocess

FIXTURE = r'''
import marshal
import sys
class Node: pass
class TStatic: pass
class TButton: pass
class TLabel: pass
class TDlg: pass
class TEdit: pass
class QQTShopButton(TButton): pass
def code_path(code, path):
    for name in path.split('/'):
        codes = [c for c in code.co_consts if type(c) == type(code) and c.co_name == name]
        assert len(codes) == 1, (name, len(codes))
        code = codes[0]
    return code
def retail_class(path):
    body = type(lambda:None)(code_path(retail, path), globals())
    return type(TButton)(path.split('/')[-1], (), body())
f = open(ui_path, 'rb'); f.read(8); retail = marshal.load(f); f.close()
sources = [c for c in retail.co_consts if isinstance(c, str) and 'QQT_COMBINE_BATCH_V1.' in c]
assert len(sources) == 1
fragment = sources[0][sources[0].index('# QQT_COMBINE_BATCH_V1.'):]
if candidate_fragment is not None:
    fragment = candidate_fragment
class UI_children_shop:
    class children:
        class refineDlg:
            class children:
                class composeDlg:
                    class children: pass
children = UI_children_shop.children.refineDlg.children.composeDlg.children
children.composeBtn = retail_class('UI_children_shop/children/refineDlg/children/composeDlg/children/composeBtn')
ui_ReceiveComResult = type(lambda:None)(code_path(retail, 'ui_ReceiveComResult'), globals())
calls, texts = [], {}
uin, composeItemID, composeItemCnt, defComposeMeterCnt = 1000001, 20003, 1, 3
uiComposeDlg = 'UI.shop.refineDlg.composeDlg'
value_channel_itemtext = 0
class List:
    def __init__(this, items): this.items = items
    def update(this): calls.append(('refresh',))
    def at(this, index): return this.items[index]
product = Node(); product.iPropID = composeItemID; product.iCanBeNum = 20; product.szPropName = 'Potion'
g_ComposeItemList = List([product])
materials = []
for i in range(3):
    m = Node(); m.iMaterialID = 30001 + i; m.szMaterialName = 'Material%d' % i
    m.unNeedMatlNum = i+1; m.unHadMatNum = (i+1)*20; materials.append(m)
g_ComposeMeterialList = List(materials)
def record(name):
    def call(*args): calls.append((name, args))
    return call
for name in ('Win_ShowWidget','Win_EnableWidget','Win_Timer','Win_SetFocus','ui_setCapture','Win_SetImg',
             'Win_SetColorText','doUI','RequestCombine','SetWisperPlayer','SectionChat'):
    globals()[name] = record(name)
def Win_GetText(path): return texts.get(path, '')
def Win_SetText(path, text, *args): texts[path] = text
def GetLocalUin(): return uin
def Win_GetX(path): return 175
def Win_GetY(path): return 100
def qqtShopPanel(*args): pass
exec controls_fragment
exec fragment
send_mode, switch_on_target_reset = 'ok', False
class Native:
    def combine_batch_ready(this): return 1
    def feature_command(this, *args):
        calls.append(('feature_command',args))
        if send_mode == 'raise': raise RuntimeError('uncertain native send')
        return send_mode != 'false'
def SectionChat(*args):
    global uin
    # Ordinary chat may clear kin targeting, but never carries /qqt combine.
    assert args == (0, '/kinchat off')
    calls.append(('SectionChat',args))
    if switch_on_target_reset: uin += 1
sys.modules['qqtfeatures'] = Native()
class Clock:
    now = 1791612345.0
    def time(this): return this.now
qqtCombineTime = Clock()
qqtCombineNative = Native()
def sent(): return [c[1][1] for c in calls if c[0] == 'feature_command' and c[1][1].startswith('/qqt combine ')]
def click(widget): widget.OnClick.im_func('fixture')
def reply(status, token=None):
    pending = qqtCombineState['pending']
    if token is None: token = pending['token']
    return 'QQT_COMBINE|%d|%s|%s|%d|%d' % (pending['uin'], token, status, pending['product'], pending['count'])
single = children.composeBtn
click(single)
assert len([c for c in calls if c[0] == 'RequestCombine']) == 1
qqtCombineOpen()
assert texts[qqtCombineDialog + '.quantity'] == '1'
if candidate_fragment is not None:
    # Quantities acquired after opening must be available to this submit.
    # This exercises retail list refresh semantics with a changed inventory.
    product.iCanBeNum = 0
    qqtCombineOpen()
    assert qqtCombineSelection['maximum'] == 0
    product.iCanBeNum = 20
    calls[:] = []
    qqtCombineStart()
    assert len(sent()) == 1 and qqtCombineState['pending']['count'] == 1
    modal_reply = reply('ok')
    class ModalNotices:
        items = [modal_reply]
        def adventure_notice(this):
            if this.items: return this.items.pop(0)
            return ''
    qqtNativeFeatures = ModalNotices()
    exec progress_fragment
    # Deliberately dispatch neither the root OnDraw pump nor hidden timer.
    getattr(QQTCombineDialog.OnDraw, 'im_func', QQTCombineDialog.OnDraw)()
    assert qqtCombineState['pending'] is None
    assert texts[qqtCombineDialog + '.start'] == '\xbf\xaa\xca\xbc\xba\xcf\xb3\xc9'
    qqtCombineOpen()
    product.iCanBeNum = 0
    before = len(sent()); qqtCombineStart()
    assert qqtCombineState['pending'] is None and len(sent()) == before
    product.iCanBeNum = 20
    qqtCombineOpen(); calls[:] = []
    print 'PASS: modal draw consumes authenticated result without hidden timer; submit refreshes changed inventory in both directions'
for text in ('0', '-1', '1001', '99999', '1e2', '1.5', ''):
    Win_SetText(qqtCombineDialog + '.quantity', text)
    qqtCombineStart(); assert qqtCombineState['pending'] is None
Win_SetText(qqtCombineDialog + '.quantity', '10')
qqtCombinePreview()
assert '20' in texts[qqtCombineDialog + '.materials'] and '30' in texts[qqtCombineDialog + '.materials']
calls[:] = []
qqtCombinePreview(); assert calls == []
click(QQTCombineDialog.children.plus); assert qqtCombineQuantity() == 11
click(QQTCombineDialog.children.minus); assert qqtCombineQuantity() == 10
click(QQTCombineDialog.children.maximum); assert qqtCombineQuantity() == 20
Win_SetText(qqtCombineDialog + '.quantity', '10')
old = qqtCombineNative; qqtCombineNative = None
qqtCombineStart(); assert sent() == []
qqtCombineNative = old
QQTCombineDialog.children.quantity.OnEnter.im_func()
assert len(sent()) == 1
assert ('Win_EnableWidget', (qqtCombineDialog + '.quantity', False)) in calls
pending = qqtCombineState['pending']; token = pending['token']
assert len(token) == 32 and not token.strip('0123456789abcdef')
routed = [c for c in calls if c[0] in ('SetWisperPlayer','SectionChat','feature_command')]
assert routed[-3][0] == 'SetWisperPlayer' and routed[-2][1][1] == '/kinchat off'
assert routed[-1] == ('feature_command', (0, sent()[-1]))
qqtCombineStart(); click(single); assert len(sent()) == 1
qqtCombineAdjust(1); assert pending['count'] == 10
assert qqtReceiveCombineBatch(reply('ok').replace('|1000001|', '|1000002|')) == 1
assert qqtReceiveCombineBatch(reply('ok', '0'*32)) == 1
assert qqtReceiveCombineBatch(reply('ok').replace('|20003|', '|20004|')) == 1
assert qqtCombineState['pending'] is pending
qqtCombineTime.now += 16
qqtCombineTick(qqtCombineDialog + '.timer'); assert len(sent()) == 1
qqtCombineStart(); assert len(sent()) == 2 and sent()[0] == sent()[1]
qqtReceiveCombineBatch(reply('unknown')); qqtCombineStart()
assert len(sent()) == 3 and sent()[0] == sent()[2]
QQTCombineDialog.OnEscape.im_func()
assert qqtCombineState['pending'] is pending
exec fragment
assert qqtCombineState['pending'] is pending
qqtCombineOpen(); assert qqtCombineQuantity() == 10
for m in materials: m.unHadMatNum -= m.unNeedMatlNum * 10
product.iCanBeNum = 10
ok = reply('ok')
class Notices:
    items = [ok]
    def adventure_notice(this):
        if this.items: return this.items.pop(0)
        return ''
qqtNativeFeatures = Notices()
exec progress_fragment
qqtCombineTick(qqtCombineDialog + '.timer')
assert qqtCombineState['pending'] is None
assert ('Win_EnableWidget', (qqtCombineDialog + '.quantity', True)) in calls
assert qqtCombineSelection['maximum'] == 10
assert [c for c in calls if c[0] == 'Win_SetColorText']
qqtReceiveCombineBatch(ok); assert qqtCombineState['pending'] is None
# Reinstalling the fragment must not recurse or replace single crafting.
click(single)
assert len([c for c in calls if c[0] == 'RequestCombine']) == 1
qqtCombineNative = Native(); qqtCombineTime = Clock()
for status in ('materials','book','full','invalid','in_game'):
    qqtCombineOpen(); qqtCombineStart(); assert qqtCombineState['pending']
    qqtReceiveCombineBatch(reply(status)); assert qqtCombineState['pending'] is None
qqtCombineOpen(); qqtCombineStart(); assert qqtCombineState['pending']
uin = 1000002; assert qqtCombinePending() is None
composeItemID = 0; qqtCombineOpen(); assert qqtCombineState['pending'] is None
# Retry the exact pending operation after an explicit rejection or uncertain send.
uin, composeItemID = 1000001, 20003
qqtCombineNative = Native(); sys.modules['qqtfeatures'] = Native()
for mode in ('false','raise'):
    qqtCombineOpen(); send_mode = mode; before = len(sent()); qqtCombineStart()
    pending = qqtCombineState['pending']; token = pending['token']
    assert len(sent()) == before+1 and pending['deadline'] == 0 and pending['timeout_shown']
    first = sent()[-1]; send_mode = 'ok'; qqtCombineStart()
    assert sent()[-1] == first and qqtCombineState['pending'] is pending and pending['token'] == token
    qqtReceiveCombineBatch(reply('materials')); assert qqtCombineState['pending'] is None
# Older native modules must not silently fall back to player chat.
sys.modules['qqtfeatures'] = Node(); qqtCombineOpen(); before = len(sent()); qqtCombineStart()
pending = qqtCombineState['pending']; assert len(sent()) == before and pending['deadline'] == 0
old_token = pending['token']; sys.modules['qqtfeatures'] = Native(); qqtCombineStart()
assert qqtCombineState['pending'] is pending and pending['token'] == old_token
qqtReceiveCombineBatch(reply('materials'))
# An account change inside target clearing must stop before native send.
qqtCombineOpen(); switch_on_target_reset = True; before = len(sent()); qqtCombineStart()
pending = qqtCombineState['pending']; old_token = pending['token']; old_reply = reply('ok')
assert uin == 1000002 and pending['uin'] == 1000001 and len(sent()) == before
assert pending['deadline'] == 0 and pending['timeout_shown']
switch_on_target_reset = False
assert qqtCombinePending() is None
qqtReceiveCombineBatch(old_reply); assert qqtCombineState['pending'] is None
# A deliberate new operation on the new account cannot reuse the old identity.
qqtCombineOpen(); qqtCombineStart(); assert qqtCombineState['pending']['uin'] == 1000002
assert qqtCombineState['pending']['token'] != old_token
qqtReceiveCombineBatch(old_reply); assert qqtCombineState['pending'] is not None
qqtReceiveCombineBatch(reply('materials')); assert qqtCombineState['pending'] is None
print 'PASS: scoped native control, no ordinary-chat command, false/exception/missing API retain same token, account switch aborts send and rejects old receipt'
for width, height in ((800,600),(1200,900),(1920,1080)):
    scale = min(width/800.0, height/600.0)
    x,y,w,h = QQTCombineDialog.rect
    assert x >= 0 and y >= 0 and x+w <= 800 and y+h <= 600
    assert (x+w)*scale <= width and (y+h)*scale <= height
    for name, widget in QQTCombineDialog.children.__dict__.items():
        if name.startswith('__'): continue
        x,y,cw,ch = widget.rect; assert x>=0 and y>=0 and x+cw<=w and y+ch<=h, name
print 'PASS: Python 2.3 retail compose callbacks, counts/preview, maximum, duplicate clicks, private routing, timeout/replay, receipt matching, rejection, close/reopen, repeat load, account switch, logical layout'
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--ui-shop', type=Path, required=True)
    parser.add_argument('--python-dll', type=Path, required=True)
    parser.add_argument('--native', type=Path)
    parser.add_argument('--fragment', type=Path,
                        help='Test a reviewed candidate fragment with the retail callbacks.')
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    literal = lambda p: 'u' + ascii(str(p.resolve()))
    root = Path(__file__).resolve().parents[1]
    script = 'ui_path = %s\n' % literal(args.ui_shop)
    candidate = None
    if args.fragment:
        candidate = args.fragment.read_text(encoding='utf-8').replace('coding: utf-8', 'coding: ascii').encode('gbk')
        candidate = ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in candidate)
    script += 'candidate_fragment = %r\n' % candidate
    progress = (root/'scripts/feature-ui/adventure_progress_fragment.py').read_text(encoding='utf-8').encode('gbk')
    escaped = ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in progress)
    script += 'progress_fragment = %r\n' % escaped
    controls = (root/'scripts/feature-ui/feature_commands_fragment.py').read_text(encoding='utf-8').replace('coding: utf-8','coding: ascii').encode('gbk')
    escaped = ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in controls)
    script += 'controls_fragment = %r\n' % escaped
    if args.native:
        script += ('import sys\nsys.path.insert(0, %s)\nimport qqtfeatures\n'
                   'assert qqtfeatures.combine_batch_ready() == 0\n' % literal(args.native.parent))
    script += FIXTURE
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    powershell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
                    str(root/'scripts/run-python23.ps1'), '-PythonDll', str(args.python_dll.resolve()),
                    '-ScriptFile', str(args.output.resolve())], check=True)


if __name__ == '__main__': main()

#!/usr/bin/env python3
"""Compile the full uiShop payload and run caption/click callbacks in Python 2.3.

The native APIs are synthetic doubles. This checks the retail interpreter's
syntax and callback semantics, not an installed game or a visual run.
"""
import argparse
import ast
import importlib.util
import os
from pathlib import Path
import subprocess
import sys


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--python-dll', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    spec = importlib.util.spec_from_file_location(
        'feature_patch', root / 'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)

    shop_source = (root / 'scripts/feature-ui/uiShop.py').read_text(encoding='utf-8')
    purple_source = (root / 'scripts/feature-ui/purple_subscription_fragment.py').read_text(encoding='utf-8')

    def select(source, assignments, functions):
        chosen = []
        for node in ast.parse(source).body:
            if isinstance(node, ast.Assign):
                names = [target.id for target in node.targets
                         if isinstance(target, ast.Name)]
                if any(name in assignments for name in names):
                    chosen.append(ast.get_source_segment(source, node))
            elif isinstance(node, ast.FunctionDef) and node.name in functions:
                chosen.append(ast.get_source_segment(source, node))
        return '\n\n'.join(chosen)

    shop = select(shop_source,
                  ('qqtDiscardItem', 'qqtInventoryVIPItemIDs',
                   'qqtInventoryCardItemIDs', 'qqtInventoryCaptionUseIDs'),
                  ('qqtInventoryPetCard', 'qqtInventoryOpenPetSale',
                   'qqtOpenDiscard', 'qqtInventoryVIPTerm', 'qqtUseOrDiscard',
                   'qqtInventoryActionCaption', 'qqtInventoryActionReady',
                   'qqtInventoryActionDraw'))
    purple = select(purple_source,
                    ('qqtPurpleUseSeq', 'qqtPurplePending',
                     'qqtPurpleStockItemIDs', 'qqtPurpleActionCaption'),
                    ('qqtPurpleInventoryCount', 'qqtPurpleUseCard',
                     'qqtPurpleUseOrDiscard', 'qqtPurpleActionReady',
                     'qqtPurpleActionDraw'))

    payload = patch.payload_for(root / 'scripts/feature-ui/uiShop.py').decode('ascii')
    script = 'payload=' + repr(payload) + '\n'
    script += "compile(payload, 'uiShop-feature-payload', 'exec')\n"
    script += r'''
class TButton: pass
class TDlg: pass
calls=[]
texts={}
commands=[]
sales=[]
timer=[]
def call(*args): calls.append(args)
def Win_GetText(path): return texts.get(path, '')
def Win_SetText(path, value):
    texts[path]=value
    calls.append(('set', path, value))
def Win_ShowWidget(*args): calls.append(('show',)+args)
def ui_setCapture(*args): calls.append(('capture',)+args)
def Win_GetX(path): return 100
def Win_GetY(path): return 200
def sc_drawBar(*args): pass
def qqtShopColor(*args): return 0
def qqtSendFeatureCommand(room, command, expected=None):
    commands.append(command)
    return 1
GetLocalUin=lambda: 1000001
class Item: pass
def qqtInventoryRecord(itemID):
    item=Item()
    item.m_nItemID=itemID
    item.m_iNumOfItem=1
    item.m_iAvailPeriod=-1
    return item
class Clock:
    def time(self): return 1900000000
qqtInventoryClock=Clock()
def GetItemInfoFromSec(itemID): return None
term_calls=[]
def qqtInventoryTermText(itemID):
    term_calls.append(itemID)
    return None
import time as qqtPurpleClock
itemList={28047:('petcard',), 28048:('petcard',), 30121:('card',),
          30124:('card',), 30125:('card',), 4052:('card',)}
class Button:
    OnClick=None
    OnDraw=None
class Root: pass
UI=Root(); UI.children=Root()
repair=Root(); repair.children=Root(); remove=Button()
repair.children.removeBtn=remove
shop=Root(); shop.children=Root(); shop.children.repairDlg=repair
UI_children_shop=shop
def inventoryMainInit(): pass
UI.OnInit=inventoryMainInit
def qqtOpenPetSaleForItem(itemID):
    sales.append(itemID)
    return 1
'''
    script += patch.ascii_gbk_source(shop) + '\n\n'
    script += patch.ascii_gbk_source(purple) + '\n\n'
    script += r'''
for qqtPurpleCaptionItemID in qqtPurpleStockItemIDs:
    qqtInventoryCaptionUseIDs[qqtPurpleCaptionItemID]=1
qqtPurpleOriginalUseOrDiscard=qqtUseOrDiscard
qqtPurpleOriginalActionReady=qqtInventoryActionReady
qqtPurpleOriginalActionDraw=qqtInventoryActionDraw
remove.OnClick=qqtPurpleUseOrDiscard
remove.OnDraw=qqtPurpleActionDraw
repair.OnSelfShow=qqtPurpleActionReady
USE='\xca\xb9\xd3\xc3'
SELL='\xb3\xf6\xca\xdb'
DELETE='\xc9\xbe\xb3\xfd'
expected=((30121,USE),(30122,USE),(30123,USE),(4052,USE),(4055,USE),
          (4058,USE),(4061,USE),(4062,USE),(28047,SELL),(28048,SELL),
          (30124,USE),(30125,USE),(40001,DELETE))
def draw(): remove.OnDraw()
def click(): remove.OnClick(None)
def caption(): return Win_GetText('UI.shop.repairDlg.removeBtn')
for item_id, want in expected:
    texts['UI.shop.repairDlg.ID']=str(item_id)
    texts['UI.shop.repairDlg.removeBtn']=DELETE
    draw()
    assert caption()==want, (item_id, caption(), want)
    texts['UI.shop.repairDlg.removeBtn']=DELETE
    draw()
    assert caption()==want, ('late-native', item_id, caption(), want)
    texts['UI.shop.repairDlg.removeBtn']=want
    calls[:]=[]
    for unused in range(3): draw()
    assert not [c for c in calls if c[0]=='set' and c[1]=='UI.shop.repairDlg.removeBtn'], item_id

for item_id, command in ((30121,'/qqt vip use 30121'),(30122,'/qqt vip use 30122'),
                         (30123,'/qqt vip use 30123'),(4052,'/qqt card use 4052'),
                         (4055,'/qqt card use 4055'),(4058,'/qqt card use 4058'),
                         (4061,'/qqt card use 4061'),(4062,'/qqt card use 4062')):
    texts['UI.shop.repairDlg.ID']=str(item_id)
    commands[:]=[]; calls[:]=[]; sales[:]=[]
    click()
    assert commands==[command], (item_id, commands)
    assert not [c for c in calls if c[0]=='capture' and c[1]=='UI.shop.qqtDiscard']
    assert sales==[]

for item_id in (28047,28048):
    texts['UI.shop.repairDlg.ID']=str(item_id)
    commands[:]=[]; calls[:]=[]; sales[:]=[]
    click()
    assert sales==[item_id], (item_id, sales)
    assert commands==[]
    assert not [c for c in calls if c[0]=='capture' and c[1]=='UI.shop.qqtDiscard']

for item_id in (30124,30125):
    texts['UI.shop.repairDlg.ID']=str(item_id)
    commands[:]=[]; calls[:]=[]; sales[:]=[]
    click()
    assert len(commands)==1, (item_id, commands)
    parts=commands[0].split(' ')
    assert parts[:4]==['/qqt','purple','use',str(item_id)], commands[0]
    assert len(parts)==5 and len(parts[4])==32, commands[0]
    for token_char in parts[4]:
        assert token_char in '0123456789abcdef', commands[0]
    assert not [c for c in calls if c[0]=='capture' and c[1]=='UI.shop.qqtDiscard']
    assert sales==[]

for value in ('', '0', 'abc', '   '):
    texts['UI.shop.repairDlg.ID']=value
    commands[:]=[]; calls[:]=[]; sales[:]=[]
    click()
    assert commands==[] and calls==[] and sales==[], value

texts['UI.shop.repairDlg.ID']='40001'
texts['UI.shop.repairDlg.title']='unknown-item'
commands[:]=[]; calls[:]=[]; sales[:]=[]
click()
assert [c for c in calls if c[0]=='capture' and c[1]=='UI.shop.qqtDiscard'], calls
assert commands==[] and sales==[]
assert qqtPurpleOriginalUseOrDiscard is qqtUseOrDiscard
assert qqtPurpleOriginalActionDraw is qqtInventoryActionDraw
assert qqtPurpleOriginalActionReady.__name__=='qqtInventoryActionReady'
print 'PASS retail Python2.3: full uiShop payload compiles; draw caption for VIP/timed/petcard/purple/ordinary; late native overwrite corrected; repeated draw no SetText; use/sale/purple token/empty/delete clicks; synthetic APIs'
'''
    script = ''.join(char if ord(char) < 128 else '\\x%02x' % ord(char)
                     for char in script)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))

    powershell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    flags = getattr(subprocess, 'BELOW_NORMAL_PRIORITY_CLASS', 0x4000)
    process = subprocess.Popen(
        [str(powershell), '-NoProfile', '-NonInteractive', '-ExecutionPolicy',
         'Bypass', '-File', str(root / 'scripts/run-python23.ps1'),
         '-PythonDll', str(args.python_dll.resolve()), '-ScriptFile',
         str(args.output.resolve())],
        creationflags=flags)
    raise SystemExit(process.wait())


if __name__ == '__main__':
    main()

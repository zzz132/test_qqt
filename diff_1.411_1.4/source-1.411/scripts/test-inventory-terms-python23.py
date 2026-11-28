"""Exercise the inventory term/refresh source in the original Python 2.3 DLL.

Uses an isolated interpreter with widget/inventory doubles; starts no game.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    spec = importlib.util.spec_from_file_location('composer', ROOT/'scripts/patch-python23-feature-ui.py')
    composer = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(composer)
    source = (ROOT/'scripts/feature-ui/uiShop.py').read_text('utf-8')
    start = source.index('def qqtInventoryRecord(')
    term = source[start:source.index('class QQTShopButton', start)]
    start = source.index('def qqtInventoryDetailDraw(')
    draw = source[start:source.index('UI_children_shop.children.repairDlg.OnDraw', start)]
    script = r'''
class Row:
    def __init__(self, id, quantity, period):
        self.m_nItemID=id;self.m_iNumOfItem=quantity;self.m_iAvailPeriod=period
rows=[];myItemType=3
itemList={32010:('bomb',),32011:('bg',),32012:('namecard',),459:('cloth',),294:('platform',)}
remaining={};counts={}
def GetEnableItemCnt(group):return len(rows)
def GetEnableItemInfo(group,index):return rows[index]
def GetItemLeaveTime(id):return remaining.get(id,0)
def GetItemLeaveCount(id):return counts.get(id,0)
texts={'UI.shop.repairDlg.ID':'32010','UI.shop.repairDlg.time':'pending'}
writes=[];draws=[]
def Win_GetText(path):return texts.get(path,'')
def Win_SetText(path,value):texts[path]=value;writes.append(value)
class Clock:
    now=100
    def time(self):return self.now
qqtInventoryClock=Clock();qqtInventoryNextRefresh=0
def qqtOriginalInventoryDetailDraw():draws.append(1)
'''
    script += '\n'+composer.ascii_gbk_source(term)+'\n'+composer.ascii_gbk_source(draw)+'\n'
    script += composer.ascii_gbk_source('''
assert qqtInventoryTermText(32010)=='更新中'
qqtInventoryDetailDraw()
assert writes[-1]=='更新中'
for id in (32010,32011,32012):
    rows.append(Row(id,1,-1))
    assert qqtInventoryTermText(id)=='永久'
rows[0].m_iAvailPeriod=4294967295L
assert qqtInventoryTermText(32010)=='永久'
qqtInventoryClock.now+=.3;qqtInventoryDetailDraw()
assert writes[-1]=='永久'
before=len(writes);qqtInventoryClock.now+=.3;qqtInventoryDetailDraw()
assert len(writes)==before
rows.append(Row(459,1,30))
assert qqtInventoryTermText(459)=='更新中'
counts[459]=1;remaining[459]=29
assert qqtInventoryTermText(459)=='29     天'
remaining[459]=0
assert qqtInventoryTermText(459)=='0     天'
remaining[459]=-2
assert qqtInventoryTermText(459)=='0     天'
rows[0].m_iNumOfItem=0
qqtInventoryClock.now+=.3;qqtInventoryDetailDraw()
assert writes[-1]=='0     天'
rows[:]=[]
qqtInventoryClock.now+=.3;qqtInventoryDetailDraw()
assert writes[-1]=='更新中'
assert qqtInventoryTermText(294) is None
assert len(draws)==5
print 'PASS: retail Python 2.3 permanent/missing/timed/expired/deleted terms and delayed visible refresh'
''')
    output = args.output/'inventory-terms-python23.py'
    output.write_bytes(script.encode('ascii'))
    subprocess.run([str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),
                    '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(ROOT/'scripts/run-python23.ps1'),
                    '-PythonDll', str(args.client_root.resolve()/'python23.dll'), '-ScriptFile', str(output.resolve())], check=True)


if __name__ == '__main__':
    main()

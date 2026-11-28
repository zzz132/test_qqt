"""Run the VIP use callback in the original Python 2.3 DLL.

The Section getter, widget APIs and feature sender are recording doubles;
this checks the real Python 2.3 code path only. The Purple Diamond fragment is
appended in its installed order so non-VIP delegation is exercised through the
same final click wrapper. It starts no game and only reads the supplied
python23.dll.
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
    start = source.index('def qqtInventoryVIPTerm(')
    fragment = source[start:source.index('def qqtInventoryActionReady(', start)]
    purple = (ROOT/'scripts/feature-ui/purple_subscription_fragment.py').read_text('utf-8')
    script = composer.ascii_gbk_source(r'''
class Row:
    def __init__(self, itemID, quantity, buyTime, period):
        self.m_nItemID = itemID
        self.m_iNumOfItem = quantity
        self.m_dwBuyTime = buyTime
        self.m_iAvailPeriod = period
rows = {}
texts = {'UI.shop.repairDlg.ID': '30121', 'UI.shop.repairDlg.title': 'VIP卡'}
shown = []
sends = []
discards = []
bubbles = []
pets = []
def Win_GetText(path): return texts.get(path, '')
def Win_SetText(path, value): texts[path] = value
def Win_ShowWidget(*value): shown.append(value)
def ui_setCapture(*value): pass
def qqtSendFeatureCommand(room, command, *args):
    sends.append((room, command))
    return send_ok[0]
def qqtInventoryPetCard(itemID):
    entry = itemList.get(itemID)
    return entry is not None and entry[0] == 'petcard'
def qqtInventoryOpenPetSale(itemID): pets.append(itemID)
def qqtOpenDiscard(this): discards.append(this)
def qqtBubbleOpen(itemID): bubbles.append(itemID)
def GetLocalUin(): return 1000002
def qqtInventoryRecord(itemID):
    if itemID == 30124:
        return Row(30124, 1, 0, 0)
    return None
class Clock:
    now = 1900000000
    def time(self): return self.now
qqtInventoryClock = Clock()
qqtInventoryVIPItemIDs = (30121, 30122, 30123)
qqtInventoryCardItemIDs = (4052, 4055, 4058, 4061, 4062)
qqtInventoryCaptionUseIDs = {}
qqtDiscardItem = 0
itemList = {}
send_ok = [1]
def GetItemInfoFromSec(itemID):
    if broken[0]:
        raise RuntimeError('section unavailable')
    return rows.get(itemID)
broken = [0]
''')
    script += '\n' + composer.ascii_gbk_source(fragment) + '\n'
    script += composer.ascii_gbk_source(r'''
class Widget: pass
class Repair(Widget): pass
class Shop(Widget): pass
remove = Widget()
remove.OnClick = qqtUseOrDiscard
remove.OnDraw = lambda: None
repair = Repair()
repair.OnSelfShow = lambda: None
repair.children = Widget()
repair.children.removeBtn = remove
UI_children_shop = Shop()
UI_children_shop.children = Widget()
UI_children_shop.children.repairDlg = repair
''')
    script += '\n' + composer.ascii_gbk_source(purple) + '\n'
    script += composer.ascii_gbk_source(r'''
def click(itemID):
    texts['UI.shop.repairDlg.ID'] = str(itemID)
    sends[:] = []
    shown[:] = []
    remove.OnClick('UI.shop.repairDlg.removeBtn')

# A permanent VIP already in the Section inventory: name it, send nothing.
for period in (4294967295L, -1):
    rows[121] = Row(121, 100, 0, period)
    click(30121)
    assert sends == [], sends
    assert 'VIP' in texts['UI.shop.repairDlg.time']
    assert '永久' in texts['UI.shop.repairDlg.time'], texts['UI.shop.repairDlg.time']
    assert '未消耗' in texts['UI.shop.repairDlg.time'], texts['UI.shop.repairDlg.time']
    assert shown == [], shown
    assert texts['UI.shop.repairDlg.ID'] == '30121'

# A finite VIP before expiry: remaining days, still nothing sent.
rows[121] = Row(121, 1, 1900000000 - 86400, 7)
click(30122)
assert sends == [], sends
assert '剩6天' in texts['UI.shop.repairDlg.time'], texts['UI.shop.repairDlg.time']
assert shown == [], shown

# One second left is still live; the exact expiry second is not.
rows[121] = Row(121, 1, 1900000000 - 7 * 86400 + 1, 7)
click(30123)
assert sends == [], sends
assert '剩1天' in texts['UI.shop.repairDlg.time'], texts['UI.shop.repairDlg.time']
rows[121] = Row(121, 1, 1900000000 - 7 * 86400, 7)
click(30121)
assert sends == [(0, '/qqt vip use 30121')], sends
assert shown == [('UI.shop.repairDlg', 0)], shown

# No entitlement, a zeroed/foreign record or an unproven day unit leave
# the normal sender alone.
for state in (None, Row(121, 0, 0, 0), Row(0, 1, 0, 4294967295L),
              Row(121, 1, 1900000000 - 1000, 259200)):
    if state is None:
        rows.clear()
    else:
        rows[121] = state
    click(30121)
    assert sends == [(0, '/qqt vip use 30121')], sends
    assert shown == [('UI.shop.repairDlg', 0)], shown

# A failing or missing getter must defer to the server, never block the card.
broken[0] = 1
click(30121)
assert sends == [(0, '/qqt vip use 30121')], sends
assert shown == [('UI.shop.repairDlg', 0)], shown
broken[0] = 0
rows.clear()

# Transport refusal keeps the selected card and the retry hint.
send_ok[0] = 0
click(30121)
assert sends == [(0, '/qqt vip use 30121')], sends
assert shown == [], shown
assert '请求未发送' in texts['UI.shop.repairDlg.time'], texts['UI.shop.repairDlg.time']
assert texts['UI.shop.repairDlg.ID'] == '30121'
send_ok[0] = 1

# Purple Diamond keeps its own token sender instead of the VIP/discard paths.
itemList[30124] = ('purplecard',)
click(30124)
assert len(sends) == 1 and sends[0][0] == 0, sends
assert sends[0][1].startswith('/qqt purple use 30124 '), sends[0][1]
assert shown == [('UI.shop.repairDlg', 0)], shown

# Timed cards, pet cards and plain items keep their original delegation.
click(4052)
assert sends == [(0, '/qqt card use 4052')], sends
assert shown == [('UI.shop.repairDlg', 0)], shown
itemList[27021] = ('petcard',)
click(27021)
assert sends == [] and pets == [27021], (sends, pets)
click(40001)
assert sends == [] and discards == ['UI.shop.repairDlg.removeBtn'], (sends, discards)

print 'PASS retail Python 2.3 VIP use: permanent/finite/boundary/missing/getter-failure/send-false'
print '     plus final purple wrapper delegation: purple token/timed card/pet sale/discard'
print '     doubles only: GetItemInfoFromSec/usermade widgets/qqtSendFeatureCommand; no game, native plugin or network'
''')
    output = args.output/'vip-active-python23.py'
    output.write_bytes(script.encode('ascii'))
    subprocess.run([str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),
                    '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(ROOT/'scripts/run-python23.ps1'),
                    '-PythonDll', str(args.client_root.resolve()/'python23.dll'), '-ScriptFile', str(output.resolve())], check=True)


if __name__ == '__main__':
    main()

"""Exercise original shop arrows with inventory replies in retail Python 2.3."""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]

SETUP = r'''
import marshal
class TStatic: pass
class TLabel: pass
dt_center=1;dt_vcenter=2
class UI_children_shop:
    class children:pass
def findCode(root,name):
    return [obj for obj in root.co_consts if type(obj)==type(root) and obj.co_name==name][0]
uiChildren=findCode(findCode(shopCode,'UI_children_shop'),'children')
for name in ('myLeft','myRight','myFunction','myCostume','myEquip','mypet','myturplediamond'):
    node=type(name, (), {})
    node.OnClick=type(lambda:None)(findCode(findCode(uiChildren,name),'OnClick'),globals())
    setattr(UI_children_shop.children,name,node)
details=[]
# The retail item-row right click is a zero-argument callback; it reads the
# widget path itself. Keep the harness on that same native contract.
def stockItemDetail(): details.append(Win_GetMyPath())
for index in range(1,16):
    node=type('Item%d'%index,(),{})
    node.OnRClick=stockItemDetail
    setattr(UI_children_shop.children,'item%d'%index,node)
def originalInit(): pass
UI_children_shop.OnInit=originalInit
oldShows=[]
def oldShow(): oldShows.append(1)
UI_children_shop.OnSelfShow=oldShow
class Clock:
    now=1800000000.0
    def time(self):return self.now
clock=Clock()
scene='shop';account=1000001
mousePath='UI.shop.item1'
enabled={};visible={};sent=[];captions={};cacheUpdates=[];scans=[];painted=[];lockDuringUpdate=[]
itemPos=[0]*10
myItemType=2;itemCnt=0
nativeRows={}
class Row:
    def __init__(self,itemID): self.ID=itemID
class ItemList:
    items=[]
    def getCnt(this,group):
        global itemCnt
        scans.append(group)
        ItemList.items=[Row(itemID) for itemID in nativeRows.get(group,[])]
        itemCnt=len(ItemList.items)
        return itemCnt
def GetLocalUin():return account
def Win_GetCurScreen():return scene
def Win_GetMyPath():return mousePath
def Win_IsVisible(path):return visible.get(path,0)
def Win_EnableWidget(path,value):enabled[path]=value
def Win_SetText(path,value):captions[path]=value
def qqtSendFeatureCommand(room,command,expected):
    assert expected==account
    sent.append(command)
    return 1
def UpdateMyItem():
    cacheUpdates.append('cache')
    lockDuringUpdate.append(enabled.get('UI.shop.item1'))
def ui_updateMyItems():
    ItemList().getCnt(myItemType)
    start=itemPos[myItemType]
    painted.append([row.ID for row in ItemList.items[start:start+15]])
def PlaySound(*args):pass
soundUI=None
'''

CHECKS = r'''
import __builtin__
assert __builtin__.qqtReceiveInventoryPage is qqtReceiveInventoryPage
assert UI_children_shop.__dict__['OnInit'] is originalInit
assert not hasattr(UI_children_shop.children,'qqtInventoryPages')
assert QQTInventoryCount.rect==(650,496,64,24)
left=UI_children_shop.children.myLeft.__dict__['OnClick']
right=UI_children_shop.children.myRight.__dict__['OnClick']
assert UI_children_shop.children.item1.__dict__['OnRClick'] is stockItemDetail
assert UI_children_shop.children.item1.__dict__['OnRClick'].func_code.co_argcount==0
UI_children_shop.__dict__['OnSelfShow']()
assert oldShows==[1]
def pump():
    clock.now+=1.2
    QQTInventoryCount.__dict__['OnDraw']()
def reply(page,pages=3,total=1000,status='ok',token=None,owner=None):
    if token is None: token=qqtInventoryState['job']['token']
    if owner is None: owner=account
    qqtReceiveInventoryPage('QQT_INVENTORY|%d|%s|%s|%d|%d|%d|1000'%(owner,token,status,page,pages,total))
def showRows(ids):
    nativeRows[2]=ids
def noPageSent(since):
    return [c for c in sent[since:] if c.startswith('/qqt inventory page ')]==[]
pump()
assert sent[-1].startswith('/qqt inventory page 0 ')
assert not enabled['UI.shop.item1'] and not enabled['UI.shop.saveEquip']
token=qqtInventoryState['job']['token']
reply(0,owner=account+1)
reply(0,token='f'*16)
assert qqtInventoryState['job']['token']==token and not cacheUpdates
showRows(range(1,21))
reply(0)
assert captions['UI.shop.qqtInventoryCount']=='1000/1000' and itemPos[2]==0
assert lockDuringUpdate[-1] is False, 'unlocked before the acknowledged page reached the cache'
assert enabled['UI.shop.item1'] and enabled['UI.shop.saveEquip']
beforeScans=len(scans)
right(None)
assert itemPos[2]==15 and len(sent)==1
assert len(scans)==beforeScans and painted[-1]==range(16,21), 'stock arrow rescanned the cached inventory'
right(None);pump()
assert sent[-1].startswith('/qqt inventory page 1 ')
showRows([1]);reply(1);pump()
assert sent[-1].startswith('/qqt inventory page 2 ')
showRows([1]+range(30,53));reply(2)
assert [row.ID for row in ItemList.items]==range(30,53) and itemPos[2]==0
right(None);assert itemPos[2]==15
left(None);assert itemPos[2]==0
left(None);pump()
assert sent[-1].startswith('/qqt inventory page 1 ')
showRows([1]);reply(1);pump()
assert sent[-1].startswith('/qqt inventory page 0 ')
showRows(range(1,21));reply(0)
assert itemPos[2]==15 and [row.ID for row in ItemList.items]==range(1,21)
# Rejections for the current page token release the controls, keep the rows
# already cached by the stock shop, and do not immediately request the page again.
for status in ('lobby_only','unavailable','busy'):
    before=len(sent)
    right(None);pump()
    assert sent[-1].startswith('/qqt inventory page 1 '), status
    rejected=qqtInventoryState['job']['token']
    assert rejected and not enabled['UI.shop.item1'], status
    reply(1,token=rejected,status=status)
    assert qqtInventoryState['job'] is None, status
    assert enabled['UI.shop.item1'] and enabled['UI.shop.saveEquip'], status
    assert qqtInventoryState['page']==0 and itemPos[2]==15, status
    left(None)
    assert painted[-1]==range(1,16) and itemPos[2]==0, status
    right(None)
    assert painted[-1]==range(16,21) and itemPos[2]==15, status
    UI_children_shop.children.item1.__dict__['OnRClick']()
    assert details[-1]=='UI.shop.item1', status
    assert len(sent)==before+1, status
    pump();pump()
    assert noPageSent(before+1), status
# A timeout abandons the same job, leaves the previous page usable, and late
# replies for its token cannot apply a page or cancel the next request.
right(None);pump()
assert sent[-1].startswith('/qqt inventory page 1 ')
old=qqtInventoryState['job']['token']
clock.now+=9
qqtInventoryPump()
assert qqtInventoryState['job'] is None
assert enabled['UI.shop.item1'] and enabled['UI.shop.saveEquip']
assert qqtInventoryState['page']==0 and itemPos[2]==15
before=len(sent)
pump();pump()
assert noPageSent(before)
left(None);assert painted[-1]==range(1,16)
right(None);assert painted[-1]==range(16,21)
showRows([9]);reply(1,token=old)
assert qqtInventoryState['job'] is None and enabled['UI.shop.item1']
assert qqtInventoryState['page']==0
assert [row.ID for row in ItemList.items]==range(1,21)
right(None);pump()
assert sent[-1].startswith('/qqt inventory page 1 ')
newToken=qqtInventoryState['job']['token']
assert newToken and newToken!=old and not enabled['UI.shop.item1']
showRows([9]);reply(1,token=old)
reply(1,token='0'*16,status='busy')
assert qqtInventoryState['job']['token']==newToken and not enabled['UI.shop.item1']
assert qqtInventoryState['page']==0
showRows([1,25,26]);reply(1)
assert itemPos[2]==0 and [row.ID for row in ItemList.items]==[25,26]
assert enabled['UI.shop.item1']
# The stock left-hand shop category handlers can change the bag category
# directly, without calling a right-hand bag tab's click handler.
before=len(sent)
beforeScans=len(scans)
myItemType=3
nativeRows[3]=range(90,110)
ui_updateMyItems()
pump()
assert len(sent)==before and len(scans)==beforeScans+1, 'category reloaded an already usable cache'
right(None)
assert itemPos[3]==15 and painted[-1]==range(105,110) and len(scans)==beforeScans+1
myItemType=2
ui_updateMyItems()
pump()
assert len(sent)==before and painted[-1]==[25,26]
myItemType=3
itemPos[3]=0
ui_updateMyItems()
pump()
assert len(sent)==before and painted[-1]==range(105,110), 'category lost its position in the current cache'
myItemType=2
ui_updateMyItems()
pump()
myItemType=3
nativeRows[3]=[]
ui_updateMyItems()
pump()
assert sent[-1].startswith('/qqt inventory page 0 ')
nativeRows[3]=[90]
reply(0)
assert [row.ID for row in ItemList.items]==[90] and itemPos[3]==0
# A count receipt never unlocks the page job; rejection and success are both
# covered while the page cache switch is still pending.
clock.now+=6;qqtInventoryPump()
assert sent[-1].startswith('/qqt inventory count 0 ')
countToken=qqtInventoryState['countToken']
itemPos[3]=0
clock.now+=1.2
right(None)
pageToken=qqtInventoryState['job']['token']
assert pageToken and not enabled['UI.shop.item1']
nativeRows[3]=[90,91]
reply(0,token=countToken,status='busy')
assert qqtInventoryState['countToken']=='' and qqtInventoryState['job']['token']==pageToken
assert not enabled['UI.shop.item1']
reply(1)
assert qqtInventoryState['job'] is None and enabled['UI.shop.item1']
assert [row.ID for row in ItemList.items]==[91]
clock.now+=6;qqtInventoryPump()
assert sent[-1].startswith('/qqt inventory count 0 ')
countToken=qqtInventoryState['countToken']
itemPos[3]=0
clock.now+=1.2
right(None)
pageToken=qqtInventoryState['job']['token']
assert pageToken and not enabled['UI.shop.item1']
cacheCount=len(cacheUpdates)
reply(0,pages=3,total=1000,token=countToken)
assert qqtInventoryState['countToken']=='' and qqtInventoryState['job']['token']==pageToken
assert not enabled['UI.shop.item1'] and len(cacheUpdates)==cacheCount
nativeRows[3]=[90,91,92]
reply(2,pages=4)
assert qqtInventoryState['job'] is None and enabled['UI.shop.item1']
assert [row.ID for row in ItemList.items]==[92]
clock.now+=6;qqtInventoryPump()
assert sent[-1].startswith('/qqt inventory count 0 ')
countToken=qqtInventoryState['countToken']
cacheCount=len(cacheUpdates)
reply(0,pages=1,total=999,token=countToken)
assert captions['UI.shop.qqtInventoryCount']=='999/1000' and len(cacheUpdates)==cacheCount
visible['UI.shop.repairDlg']=1
before=len(sent)
right(None);pump()
assert len(sent)==before
visible['UI.shop.repairDlg']=0
pump()
assert sent[-1].startswith('/qqt inventory page 2 '), 'count change lost the selected page'
old=qqtInventoryState['job']['token']
account+=1
reply(0,token=old,owner=account-1)
assert qqtInventoryState['account']==account
assert qqtInventoryState['job'] is None and qqtInventoryState['total'] is None
assert enabled['UI.shop.item1'] and enabled['UI.shop.saveEquip']
# Reopening the shop drops an in-flight job with its lock, is reentrant, and
# lets a new page load start cleanly.
pump()
assert sent[-1].startswith('/qqt inventory page 0 ')
assert not enabled['UI.shop.item1']
UI_children_shop.__dict__['OnSelfShow']()
UI_children_shop.__dict__['OnSelfShow']()
assert qqtInventoryState['job'] is None and enabled['UI.shop.item1']
pump()
assert sent[-1].startswith('/qqt inventory page 0 ')
nativeRows[3]=range(1,21)
reply(0)
assert [row.ID for row in ItemList.items]==range(1,21)
assert enabled['UI.shop.item1'] and itemPos[3]==0
# Leaving the shop stops the pump; the stale job still recovers on the first
# drawn frame after returning without requiring a second OnSelfShow.
itemPos[3]=15
right(None);pump()
assert sent[-1].startswith('/qqt inventory page 1 ')
assert not enabled['UI.shop.item1']
scene='game'
clock.now+=9
qqtInventoryPump()
assert qqtInventoryState['job'] is not None and not enabled['UI.shop.item1']
scene='shop'
qqtInventoryPump()
assert qqtInventoryState['job'] is None and enabled['UI.shop.item1']
assert qqtInventoryState['page']==0 and itemPos[3]==15
myItemType=4
qqtInventoryReset(account)
nativeRows[4]=range(200,260)
ui_updateMyItems()
before=len(sent)
beforeScans=len(scans)
for arrow,start in [(right,215),(right,230),(right,245),(left,230),(left,215),(left,200)]:
    arrow(None)
    assert painted[-1]==range(start,start+15)
assert len(sent)==before and len(scans)==beforeScans
nativeRows[4]=range(300,360)
ui_updateMyItems()
assert len(scans)==beforeScans+1
right(None)
assert painted[-1]==range(315,330) and len(scans)==beforeScans+1
print 'PASS: retail arrows redraw 15 slots without rescanning; stock refresh still sees changed inventory'
print 'PASS: rejection, timeout, stale tokens, reopen and count replies keep the page job lock lifecycle exact'
# One slow count must not create a stream of newer tokens. Timeout releases
# only that count, backs off, and leaves the page controls usable.
qqtInventoryReset(account)
qqtInventoryState['needsLoad']=0
qqtInventoryState['total']=60
before=len(sent)
qqtInventoryPump()
slowCount=qqtInventoryState['countToken']
assert slowCount and len(sent)==before+1
clock.now+=5.2
qqtInventoryPump()
assert len(sent)==before+1, 'pending count was sent again after five seconds'
assert qqtInventoryState['countToken']==slowCount
clock.now+=3.1
qqtInventoryPump()
assert not qqtInventoryState['countToken'] and len(sent)==before+1
assert enabled['UI.shop.item1'], 'count timeout owns no page lock'
reply(0,total=61,token=slowCount)
assert qqtInventoryState['total']==60
clock.now+=5.2
qqtInventoryPump()
assert len(sent)==before+2
freshCount=qqtInventoryState['countToken']
assert freshCount and freshCount!=slowCount
# A late busy reply also waits a full polling interval before retrying.
clock.now+=7
reply(0,token=freshCount,status='busy')
before=len(sent)
clock.now+=0.2
qqtInventoryPump()
assert len(sent)==before and not qqtInventoryState['countToken']
clock.now+=5.2
qqtInventoryPump()
freshCount=qqtInventoryState['countToken']
assert freshCount and len(sent)==before+1
# Sending a page supersedes an older count. Its late response cannot make a
# fresh, successfully loaded page request another first page.
clock.now+=1.2
qqtInventoryQueue(1,None)
pageToken=qqtInventoryState['job']['token']
reply(0,total=61,token=freshCount)
nativeRows[4]=range(600,620)
reply(1,total=61)
assert qqtInventoryState['job'] is None and not qqtInventoryState['needsLoad']
before=len(sent)
clock.now+=1.2
qqtInventoryPump()
assert len(sent)==before, 'fresh page was followed by a redundant page reload'
# Keep a known category window across a same-account reopen. The server still
# validates/clamps the requested page against the current inventory.
UI_children_shop.__dict__['OnSelfShow']()
pump()
assert sent[-1].startswith('/qqt inventory page 1 '), 'reopen discarded the known category page'
nativeRows[4]=range(600,620)
reply(0,pages=1,total=20)
assert qqtInventoryState['page']==0 and qqtInventoryState['job'] is None
assert enabled['UI.shop.item1']
print 'PASS: count in-flight gate, timeout backoff, page supersession and remembered category window'
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    target = args.output.resolve()
    if not target.is_relative_to(ROOT / 'outputs'):
        raise ValueError('output must stay inside this worktree outputs')
    target.mkdir(parents=True, exist_ok=True)
    spec = importlib.util.spec_from_file_location('patch', ROOT / 'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    shop = repr(str(args.client_root / 'res/uiRes/uiShop.pyc').encode('gbk'))[1:]
    script = "import marshal\nf=open(" + shop + ",'rb');f.read(8);shopCode=marshal.load(f);f.close()\n"
    script += SETUP
    escaped = patch.ascii_gbk_source((ROOT / 'scripts/feature-ui/inventory_pages_fragment.py').read_text('utf-8'))
    script += '\nexec ' + repr(escaped) + "\nqqtInventoryClock=clock\n" + CHECKS
    test = target / 'inventory-pages-python23.py'
    test.write_bytes(script.encode('ascii'))
    shell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(ROOT / 'scripts/run-python23.ps1'),
                    '-PythonDll', str(args.client_root / 'Python23.dll'), '-ScriptFile', str(test)], check=True)


if __name__ == '__main__':
    main()

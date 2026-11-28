"""Exercise purchase refresh through retail bag code in the real Python 2.3 VM."""
import argparse
import importlib.util
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def load(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


SETUP = r'''
itemPos=[0]*10
myItemType=3
itemCnt=0
bClickSaveEquip=0
nativeRows=[]
wareIDs=[]
buyCalls=[]
refreshes=[]
def BuyCommodity(*args):
    buyCalls.append(args)
    return 123
def GetEnableItemCnt(group):return len(nativeRows)
def GetEnableItemInfo(group,i):return nativeRows[i]
def findAny(c,name):
    if c.co_name==name:return c
    for x in c.co_consts:
        if type(x)==type(c):
            found=findAny(x,name)
            if found is not None:return found
retailItem=findAny(shopCode,'ItemList')
ItemList.getCnt=type(lambda:None)(findCode(retailItem,'getCnt'),globals())
ItemList._ItemList__get=type(lambda:None)(findCode(retailItem,'__get'),globals())
ItemList.at=type(lambda:None)(findCode(retailItem,'at'),globals())
retailUpdate=type(lambda:None)(findAny(shopCode,'ui_updateMyItems'),globals())
def ui_updateMyItems():
    retailUpdate()
    refreshes.append([row.ID for row in ItemList.items])
def updateLightIcon():pass
class FakeClock:
    now=0.0
    def clock(self):return self.now
    def time(self):return self.now
clock=FakeClock()
sent=[]
account=1000001
role=1
scene='shop'
def GetLocalUin():return account
def shopPlayer_getRoleIdx():return role
def Win_GetCurScreen():return scene
def qqtSendFeatureCommand(room,command,*args):
    sent.append((clock.now,command))
    return 1
class Native:
    def blast_wave_ready(self):return 1
    def blast_wave_shop(self,color):pass
import sys
sys.modules['qqtfeatures']=Native()
'''

CHECKS = r'''
qqtBlastTime=clock
qqtInventoryClock=clock
qqtBlastResetRole(account,role)
qqtBlastReady=1
qqtInventoryReset(account)
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000001|1|0|0|ok|0|0')
qqtBlastPump()
assert qqtBlastReadAt==15
sent[:]=[]
clock.now=1
assert BuyCommodity(34008,2,3,1)==123
assert buyCalls==[(34008,2,3,1)]
# Native category omits the item: the authoritative purchase snapshot must
# make the actual retail grid show it before the 15-second poll.
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000001|0|0|1|ok|0|0')
assert shown.get('UI.shop.item1')==1, 'purchase snapshot did not show the new blast wave immediately'
assert captions['UI.shop.item1.ID']=='34008' and not sent
assert qqtBlastWorn==0, 'purchase must not auto-equip'
# Renewal has the same owned bit; it must still repaint native expiry data.
before=len(refreshes)
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000001|0|0|1|ok|0|0')
assert len(refreshes)==before+1
# Both colors, duplicate delivery, existing wearer and pending save survive.
qqtBlastSaving=34009
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000001|0|0|3|ok|1|0')
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000001|0|0|3|ok|1|0')
assert [row.ID for row in ItemList.items]==[34008,34009]
assert qqtBlastWorn==34008 and qqtBlastSaving==34009
qqtBlastSaving=None
# A purchase arms one read-only check, bypassing the regular poll deadline.
clock.now=3.1
qqtBlastPump()
assert sent==[(3.1,'/qqt blast-wave status2 1')], sent
clock.now=4
qqtBlastPump()
assert len(sent)==1 and len(buyCalls)==1
# Rapid purchases coalesce the read; both native buy calls run once.
clock.now=5
BuyCommodity(34008,2,3,1)
clock.now=5.5
BuyCommodity(34009,2,3,1)
clock.now=7.6
qqtBlastPump()
assert sent[-1]==(7.6,'/qqt blast-wave status2 1') and len(buyCalls)==3
# A rejected purchase gets a read, never a speculative owned bit.
qqtBlastOwned=0
clock.now=8
BuyCommodity(34009,2,3,1)
assert qqtBlastOwned==0
# Role change and an old role reply cannot overwrite the new wearer.
role=2
clock.now=8.1
qqtBlastPump()
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000001|1|34008|3|ok|1|0')
assert qqtBlastWorn==0
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000001|0|0|3|ok|1|2')
assert qqtBlastWorn==34009
before=qqtBlastOwned
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000002|0|0|0|ok|0|0')
assert qqtBlastOwned==before
# Paint a later page through the real page wrapper. Earlier items are not
# duplicated; returning to page zero exposes both cards again.
qqtInventoryState['known'][(3,0)]=[34008,34009]
qqtInventoryState['page']=1
ui_updateMyItems()
assert not ItemList.items
qqtInventoryState['page']=0
ui_updateMyItems()
assert [row.ID for row in ItemList.items]==[34008,34009]
# A snapshot while outside the shop must not paint a retired screen.
scene='selRoom'
before=len(refreshes)
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000001|0|0|3|ok|1|2')
assert len(refreshes)==before
scene='shop'
qqtBlastShopShow()
clock.now=11
qqtBlastPump()
assert sent[-1][1]=='/qqt blast-wave status2 2'
qqtBlastEquipStatus('QQT_BLAST_WAVE_EQUIP|1|1000001|2|34009|3|ok|1|2')
assert qqtBlastWorn==34009 and len(ItemList.items)==2
# Ordinary purchases keep the native call and do not arm blast polling.
clock.now=12
before=qqtBlastPurchaseCheckAt
assert BuyCommodity(101,2,3,1)==123
assert qqtBlastPurchaseCheckAt==before
# Failed transport consumes the extra check once and keeps the normal
# scheduling interval, rather than sending another query on every draw.
clock.now=13
BuyCommodity(34008,2,3,1)
def qqtSendFeatureCommand(room,command,*args):
    sent.append((clock.now,command))
    return 0
clock.now=15.1
qqtBlastPump()
before=len(sent)
clock.now=15.2
qqtBlastPump()
assert len(sent)==before and qqtBlastPurchaseCheckAt==0
# Delisted storefront entry stays hidden on entry and every category change.
# An old callback cannot select its obsolete sales page; inventory stays intact.
qqtBlastShopShow()
assert shown.get(qqtBlastTabPath)==0, 'blast wave storefront entry is visible'
for group in (2,3,4,3):
    setItemType(group)
    assert shown.get(qqtBlastTabPath)==0, 'category switch exposed blast wave storefront'
itemSubType=1
qqtBlastOpen(None)
assert itemSubType==1
print 'PASS: immediate two-color purchase/renewal, one read-only check, rapid buys, role/account isolation, pages and reopen'
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--baseline-rev')
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    right = load('right', ROOT/'scripts/test-shop-rightclick-python23.py')
    patch = load('patch', ROOT/'scripts/patch-python23-feature-ui.py')
    fragment = (ROOT/'scripts/feature-ui/blast_wave_shop_fragment.py').read_text('utf-8')
    if args.baseline_rev:
        fragment = subprocess.run(['git', 'show', args.baseline_rev+':scripts/feature-ui/blast_wave_shop_fragment.py'],
                                  cwd=ROOT, check=True, capture_output=True, text=True, encoding='utf-8').stdout
    page = (ROOT/'scripts/feature-ui/inventory_pages_fragment.py').read_text('utf-8').split('class QQTInventoryCount(')[0]
    script = 'SHOP_PYC='+repr(str(args.client_root/'res/uiRes/uiShop.pyc').encode('gbk'))[1:]+'\n'
    script += right.SETUP+'\n'+SETUP+'\nexec '+repr(patch.ascii_gbk_source(fragment))+'\n'
    script += 'exec '+repr(patch.ascii_gbk_source(page))+'\nItemList.getCnt=qqtInventoryItems\n'+CHECKS
    result = right.run_script(script, args.output, args.client_root/'python23.dll')
    print(result.stdout, end='')
    print(result.stderr, end='')
    if args.baseline_rev:
        if result.returncode == 0 or 'purchase snapshot did not show' not in result.stderr:
            raise SystemExit('baseline did not reproduce the delayed purchase display')
        print('PASS: baseline reproduces missing immediate purchase display')
    elif result.returncode != 0:
        raise SystemExit(result.returncode)


if __name__ == '__main__':
    main()

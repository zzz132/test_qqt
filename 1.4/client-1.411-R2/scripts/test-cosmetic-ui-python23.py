"""Exercise cosmetic display fixes in retail Python 2.3 without starting game."""
import argparse,importlib.util,os,subprocess
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]

def main():
 p=argparse.ArgumentParser();p.add_argument('--client-root',type=Path,required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args();a.output.mkdir(parents=True,exist_ok=True)
 spec=importlib.util.spec_from_file_location('fixture',ROOT/'scripts/test-shop-pet-python23.py');f=importlib.util.module_from_spec(spec);spec.loader.exec_module(f)
 script=f.FIXTURE
 script+='\nf=open(%s,"rb");f.read(8);shop_code=marshal.load(f);f.close()\n' % f.literal(str(a.client_root/'res/uiRes/uiShop.pyc'))
 script+=r'''
class Inventory:
    def getCnt(self, group): return len(rows)
    def at(self, group, index): return rows[index]
ItemList=Inventory
itemPos=[0,0,0,0,0,0,0];myItemType=3
bClickSaveEquip=0
updateSelectedItems=noop
itemList={32002:('bomb',1001),32007:('bg',1002),32009:('namecard',1001),
    32005:('platform',32005),32006:('platform',32006),20065:('forge',65),28081:('petcard',81),
    12087:('namecard',92),123:('cloth',23),999:('unknown',1),
    32010:('bomb',1005),32011:('bg',1003),32012:('namecard',1002)}
rows=[]
for id in (32002,32005,32006,20065,28081,32007,32009,12087,123,999,32010,32011,32012):
    row=Node();row.ID=id;row.roleID=0;row.effectID=0;row.status=0;row.picName='icon';rows.append(row)
def GetItemLeaveTime(id):
    if id==12087:return 14
    return -1
def GetItemLeaveCount(id):
    if id==32005:return 17
    return 1
ui_updateMyItems=function_from(shop_code,'ui_updateMyItems')
ui_updateMyItems()
assert texts['UI.shop.item1.number']=='0001'
assert texts['UI.shop.item2.number']=='0017'
'''
 script+='\nexec '+repr((ROOT/'scripts/feature-ui/cosmetic_inventory_fragment.py').read_text('utf8'))+'\n'
 script+=r'''
ui_updateMyItems()
for slot in (1,6,7,8,9,11,12,13):assert texts['UI.shop.item%d.number'%slot]==''
for slot,value in ((2,'0017'),(3,'0001'),(4,'0001'),(5,'0001'),(10,'0001')):
    assert texts['UI.shop.item%d.number'%slot]==value
# A recycled slot must regain its consumable count after changing page.
rows=[rows[1]];itemPos[3]=0;ui_updateMyItems();assert texts['UI.shop.item1.number']=='0017'
rows=[];ui_updateMyItems()
print 'PASS: retail permanent/term cosmetics, materials, pet cards and recycled inventory slots'
'''
 script+='\nf=open(%s,"rb");f.read(8);lobby_code=marshal.load(f);f.close()\n' % f.literal(str(a.client_root/'res/uiRes/uiSelRoom.pyc'))
 script+=r'''
for name in ('useExtItem','useExtItem2'):
    code=code_named(lobby_code,name)
    assert code.co_varnames[:code.co_argcount]==('ID','playerNum')
images=[]
def Win_SetImg(path,image):images.append((path,image))
commodityList={90001:('namecard',91),90002:('namecardbound',2)}
uiPlayerListDlg='UI.socialityDlg.playerListDlg';uiSelroomPlayerList='UI.selRoom.playerListDlg'
old=function_from(lobby_code,'useExtItem2');old(32009,1);assert images==[]
'''
 script+='\nexec '+repr((ROOT/'scripts/feature-ui/cosmetic_lobby_fragment.py').read_text('utf8'))+'\n'
 script+=r'''
for fn,root in ((useExtItem,uiPlayerListDlg),(useExtItem2,uiSelroomPlayerList)):
    fn(32009,1);assert images[-1]==(root+'.playerInfo1.namecard','object/namecard/namecard1001_stand.img')
    fn(32012,5);assert images[-1]==(root+'.playerInfo5.namecard','object/namecard/namecard1002_stand.img')
    fn(12087,2);assert images[-1][1]=='object/namecard/namecard92_stand.img'
    fn(90001,3);assert images[-1][1]=='object/namecard/namecard91_stand.img'
    fn(90002,4);assert images[-1][1]=='object/namecardbound/namecardbound2_stand.img'
    count=len(images);fn(32005,1);fn(77777,1);assert len(images)==count
# Dynamic downloaded item registry becomes visible without a commodity entry.
itemList[45001]=('namecard',1010);useExtItem2(45001,8)
assert images[-1][1]=='object/namecard/namecard1010_stand.img'
assert 32009 not in commodityList and 32012 not in commodityList and 45001 not in commodityList
print 'PASS: retail argument order, reward-only/dynamic/lobby/social namecards and legacy fallback'
'''
 script+='\nf=open(%s,"rb");f.read(8);room_code=marshal.load(f);f.close()\n' % f.literal(str(a.client_root/'res/uiRes/uiRoom.pyc'))
 script+=r'''
lightColor=-1
UI_children_room=Node()
originalRoomRects={}
for seat in ('player1','player5'):
    code=room_code
    for part in ('UI_children_room','children',seat,'children'):
        code=[c for c in code.co_consts if type(c)==type(code) and c.co_name==part][0]
    children=Node()
    for widget in ('namecard','name','levelIcon','kintotem','namecardbound'):
        body=[c for c in code.co_consts if type(c)==type(code) and c.co_name==widget][0]
        real=type(widget,(),type(lambda:None)(body,globals())())
        setattr(children,widget,real)
        originalRoomRects[seat,widget]=real.rect
    getattr(UI_children_room.children,seat).children=children
'''
 script+='\nexec '+repr((ROOT/'scripts/feature-ui/cosmetic_room_fragment.py').read_text('utf8'))+'\n'
 script+=r'''
for seat in ('player1','player5'):
    children=getattr(UI_children_room.children,seat).children
    assert children.namecard.rect==originalRoomRects[seat,'namecard'][:3]+(18,)
    for widget in ('name','levelIcon','kintotem','namecardbound'):
        assert getattr(children,widget).rect==originalRoomRects[seat,widget]
print 'PASS: both real retail room seat archetypes retain name/rank positions and use supplied short-card height'
'''
 output=a.output/'cosmetic-python23.py';output.write_bytes(script.encode('ascii'))
 subprocess.run([str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(a.client_root/'python23.dll'),'-ScriptFile',str(output)],check=True)
if __name__=='__main__':main()

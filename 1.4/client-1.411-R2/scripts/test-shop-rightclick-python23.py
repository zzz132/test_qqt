"""Verify the shop bag right click against the retail zero-argument callback.

The mall shop screen (entered by selRoom.shopBtn -> go2shop) shows the 15-slot
inventory grid UI.shop.item1..15.  Its shipping OnRClick callback takes no
arguments and reads the current row with Win_GetMyPath().  This test loads the
real code object from the installed uiShop.pyc and executes the reviewed blast
wave fragment on top of it in the original Python 2.3 interpreter, so a
one-argument stub cannot hide a delegation arity error.

The optional --baseline-rev re-runs the same checks against the fragment from
an older revision and requires that run to fail, proving the regression catches
the defect rather than describing the fixed code.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]

SETUP = r'''
import marshal
def findCode(root,name):
    found=[obj for obj in root.co_consts if type(obj)==type(root) and obj.co_name==name]
    assert len(found)==1, name
    return found[0]
shopFile=open(SHOP_PYC,'rb')
shopFile.read(8)
shopCode=marshal.load(shopFile)
shopFile.close()
uiChildren=findCode(findCode(shopCode,'UI_children_shop'),'children')
item1Code=findCode(uiChildren,'item1')
rclickCode=findCode(item1Code,'OnRClick')
clickCode=findCode(item1Code,'OnClick')
assert rclickCode.co_argcount==0, 'retail OnRClick must stay zero-argument'
assert clickCode.co_argcount==1, 'retail OnClick carries its widget path'
class TStatic: pass
class TCheck: pass
class TButton: pass
class TRadio: pass
class SubTab1(TRadio): pass
class Preview:
    class children: pass
class UI_children_shop:
    class children: pass
UI_children_shop.children.subTab1=SubTab1
UI_children_shop.children.preview=Preview
class ItemNode(TCheck): pass
ItemNode.OnRClick=type(lambda:None)(rclickCode,globals())
ItemNode.OnClick=type(lambda:None)(clickCode,globals())
for index in range(1,16):
    setattr(UI_children_shop.children,'item%d'%index,ItemNode)
def saveOriginal(this): pass
def cancelOriginal(this): pass
def roleOriginal(this): pass
class SaveEquip(TButton):
    OnClick=saveOriginal
class CancelEquip(TButton):
    OnClick=cancelOriginal
class RoleBtn(TButton):
    OnClick=roleOriginal
UI_children_shop.children.saveEquip=SaveEquip
UI_children_shop.children.cancelEquip=CancelEquip
UI_children_shop.children.charUpBtn=RoleBtn
UI_children_shop.children.charDownBtn=RoleBtn
captions={}
images={}
shown={}
enabled={}
captures=[]
sounds=[]
used=[]
mousePath='UI.shop.item3'
curID='101'
itemList={
 101:['equip',1,'\xd2\xf8\xd7\xcf\xd2\xc2\xbc\xd7','\xd7\xb0\xb1\xb8\xc3\xe8\xca\xf6'],
 9001:['platform',1,'\xb4\xb8\xd7\xd3','\xb5\xb0\xc3\xe8\xca\xf6'],
 34008:['blastwave',1,'\xb1\xac\xd5\xa8\xb2\xa8',''],
}
itemPos=[0,0,0]
myItemType=2
class Info: pass
class ItemList:
    items=[]
    def at(this,itemType,itemIdx):
        obj=Info()
        obj.ID=101
        obj.status=0
        obj.effectID=0
        return obj
    def getCnt(this,itemType):
        return len(ItemList.items)
def getTailNum(path):
    return int(path[len('UI.shop.item'):])
def Win_GetMyPath(): return mousePath
def Win_GetText(path):
    if path.endswith('.ID'): return curID
    return captions.get(path,'')
def Win_SetText(path,value): captions[path]=value
def Win_SetImg(path,value): images[path]=value
def Win_ShowWidget(path,value): shown[path]=value
def Win_EnableWidget(path,value): enabled[path]=value
def Win_GetCurScreen(): return 'shop'
def GetItemLeaveTime(itemID): return -1
def GetItemLeaveCount(itemID): return 7
def GetRepairPrice(itemID): return 500
def ui_setCapture(path): captures.append(path)
def PlaySound(*args): sounds.append(args)
soundUI=None
def useItem(itemID): used.append(itemID)
def updateSelectedItems(): pass
def GetLocalUin(): return 1000001
def shopPlayer_getRoleIdx(): return 1
def qqtSendFeatureCommand(room,command): return 1
itemType=3
itemSubType=6
warePos=[[0,0,0,0,0,0,0],[0,0,0,0,0,0,0],[0,0,0,0,0,0,0],[0,0,0,0,0,0,0]]
def setItemType(group): pass
def ui_updateWares(): pass
def hideWareForFruitMachine(): pass
def setLRPosition(): pass
def Win_SelectSelf(path): pass
def Win_SetFocus(*args): pass
def ui_updateMyItems(): pass
def BuyCommodity(*args): pass
class CNil: pass
'''

CHECKS = r'''
assert qqtBlastOriginalInventoryContext.func_code is rclickCode
assert qqtBlastOriginalInventoryClick.func_code is clickCode
assert UI_children_shop.children.item1.__dict__['OnRClick'] is qqtBlastInventoryContext
# Ordinary equipment: the retail callback runs and fills the detail dialog
# from the row path, exactly as it did before the fragment existed.
curID='101'
mousePath='UI.shop.item3'
UI_children_shop.children.item3.__dict__['OnRClick']()
assert captures[-1]=='UI.shop.repairDlg'
assert captions['UI.shop.repairDlg.title']==itemList[101][2]
assert captions['UI.shop.repairDlg.text']==itemList[101][3]
assert captions['UI.shop.repairDlg.ID']=='101'
assert captions['UI.shop.repairDlg.time']!=''
assert captions['UI.shop.repairDlg.price']!=''
# Egg rows keep their own retail dialog through the same delegation.
curID='9001'
mousePath='UI.shop.item5'
UI_children_shop.children.item5.__dict__['OnRClick']()
assert captures[-1]=='UI.shop.breakEggDlg'
assert images['UI.shop.breakEggDlg.eggPic']=='res/uires/icon/platform/platform1.img'
assert captions['UI.shop.breakEggDlg.description']==itemList[9001][3]
# Blast wave products keep the intentional suppression: no repair dialog.
curID='34008'
mousePath='UI.shop.item2'
before=len(captures)
UI_children_shop.children.item2.__dict__['OnRClick']()
assert len(captures)==before
# Left click still delegates with the widget path for ordinary rows.
curID='101'
mousePath='UI.shop.item2'
UI_children_shop.children.item2.__dict__['OnClick']('UI.shop.item2')
assert used[-1]=='101'
# ...and still selects a blast product instead of using it.
curID='34008'
UI_children_shop.children.item2.__dict__['OnClick']('UI.shop.item2')
assert qqtBlastPending==34008 and used[-1]=='101'
assert shown['UI.shop.item2.frame']==1
assert qqtBlastInventoryContext.func_code.co_argcount==0
print 'PASS: retail zero-argument bag right click reaches equipment, egg and blast handlers'
'''


def build_script(shop_pyc, fragment_source, patch):
    escaped = patch.ascii_gbk_source(fragment_source)
    script = 'SHOP_PYC=' + repr(str(shop_pyc).encode('gbk'))[1:] + '\n'
    script += SETUP
    script += '\nexec ' + repr(escaped) + '\n'
    script += CHECKS
    return script


def run_script(script, target, python_dll):
    test = target / 'shop-rightclick-python23.py'
    test.write_bytes(script.encode('ascii'))
    shell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    completed = subprocess.run(
        [str(shell), '-NoProfile', '-ExecutionPolicy', 'Bypass',
         '-File', str(ROOT / 'scripts/run-python23.ps1'),
         '-PythonDll', str(python_dll), '-ScriptFile', str(test)],
        capture_output=True, text=True, errors='replace')
    return completed


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', required=True, type=Path)
    parser.add_argument('--python-dll', type=Path)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--baseline-rev')
    args = parser.parse_args()
    target = args.output.resolve()
    allowed = (ROOT / 'outputs', ROOT.parent / 'outputs')
    if not any(target == base or base in target.parents for base in allowed):
        raise ValueError('output must stay inside an outputs directory')
    target.mkdir(parents=True, exist_ok=True)
    python_dll = args.python_dll or (args.client_root / 'python23.dll')
    shop_pyc = args.client_root / 'res/uiRes/uiShop.pyc'
    spec = importlib.util.spec_from_file_location('patch', ROOT / 'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    fragment = (ROOT / 'scripts/feature-ui/blast_wave_shop_fragment.py').read_text('utf-8')
    script = build_script(shop_pyc, fragment, patch)
    completed = run_script(script, target, python_dll)
    print(completed.stdout, end='')
    print(completed.stderr, end='')
    if completed.returncode != 0 or 'PASS: retail zero-argument bag right click' not in completed.stdout:
        raise SystemExit('right click regression failed')
    if args.baseline_rev:
        old = subprocess.run(['git', 'show', args.baseline_rev + ':scripts/feature-ui/blast_wave_shop_fragment.py'],
                             cwd=str(ROOT), capture_output=True, text=True, encoding='utf-8', errors='replace')
        if old.returncode != 0:
            raise SystemExit('baseline fragment not available')
        baseline_dir = target / 'baseline'
        baseline_dir.mkdir(exist_ok=True)
        baseline = build_script(shop_pyc, old.stdout, patch)
        completed = run_script(baseline, baseline_dir, python_dll)
        print(completed.stdout, end='')
        print(completed.stderr, end='')
        if completed.returncode == 0 or 'TypeError' not in completed.stderr:
            raise SystemExit('baseline fragment did not reproduce the arity failure')
        print('PASS: baseline fragment fails with TypeError when the retail zero-argument event runs')


if __name__ == '__main__':
    main()

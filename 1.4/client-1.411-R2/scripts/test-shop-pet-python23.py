"""Run search through original retail WareList bytecode in real Python 2.3.

Rendering/network APIs are doubles; legacy catalog, pagination and purchase
callbacks execute unchanged. No game or server process is started.
"""
import argparse
import ast
import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile


FIXTURE = r'''
import marshal
class Node:
    def __getattr__(self, name):
        if name.startswith('__'): raise AttributeError(name)
        result = Node()
        setattr(self, name, result)
        return result
class TTabWin: pass
class PurpleDiamondTab(TTabWin): pass
class TStatic: pass
class TButton: pass
class TEdit: pass
class TDlg: pass
class TLabel: pass
class ItemList:
    def __get(self, group, index): return Node()
CNil = Node
UI_children_shop = Node()
UI_children_shop.children.purplediamondTab=PurpleDiamondTab
texts, sent = {}, []
def Win_SetText(path, value): texts[path] = value
def Win_GetText(path): return texts.get(path, '')
def Win_GetCurScreen(): return 'shop'
def noop(*args): pass
Win_ShowWidget = Win_EnableWidget = Win_SetImg = Win_Move2Pos = noop
PlaySound = setWareCheck = ui_updateMyItems = noop
dt_center, dt_vcenter, dt_right = 1, 2, 4
soundLeave = 'leave'
isLeague = 0
attrMap = {}
warePos = [[0]*10 for n in range(10)]
wareIDs, buyModes, curDispWares = [], [], [None]*12
curMoneyType, isDispNotBuy, itemType, itemSubType = 'TangB', 0, 2, 1
def BuyCommodity(*args): sent.append(args)
def make_item(id, name, sugar):
    item = Node()
    item.m_iCommodityID = id
    item.m_szCommodityName = name
    item.m_iPriceQQ, item.m_iPriceQQGame, item.m_iPriceQQTang = 120, 0, sugar
    item.m_dwAttribute, item.m_bMemberRebate, item.m_bRebate = 0, 100, 100
    return item
products = {(2,1): [make_item(101,'speed',10)],
    (3,4): [make_item(201,'\xba\xa3\xeb\xe0',-1)],
    (4,3): [make_item(301,'\xba\xa3\xeb\xe0\xb3\xe1\xb0\xf2',100), make_item(101,'speed',10)],
    (5,2): [make_item(401,'\xb3\xe8\xce\xef\xba\xa3\xeb\xe0',200)]}
commodityList = dict([(id, ('skill',id,'','description')) for id in (101,201,301,401)])
def fetchCommodityCnt(group, sub): return len(products.get((group,sub), []))
def fetchCommodity(group, sub, index): return products[(group,sub)][index]
def fetchCommItem(*args):
    item = Node()
    item.m_nAvailPeriod, item.m_iItemNum = 180, 1
    return item
def code_named(code, name):
    for child in code.co_consts:
        if type(child) == type(code):
            if child.co_name == name: return child
            result = code_named(child,name)
            if result: return result
    return None
def function_from(code, name):
    found = code_named(code,name)
    assert found is not None, name
    return type(lambda:None)(found, globals())
'''

CHECKS = r'''
texts['UI.shop.qqtSearch.query'] = '\xba\xa3\xeb\xe0'
qqtShopApplySearch()
assert wareIDs == [301,401], wareIDs
assert WareList().at(itemType,itemSubType,0).period == 180
assert texts['UI.shop.warePage'] == '1/1'
curBuyWareID = wareIDs[0]
texts['UI.shop.buyDlg.qqtQuantity'] = '2'
qqtBuyWithQuantity(None)
assert sent == [(301,2,3,2)], sent
curMoneyType = 'QB'
ui_updateAll()
assert wareIDs == [201,301,401], wareIDs
assert qqtShopSearchFold('\x81\x41ABC') == '\x81\x41abc'
texts['UI.shop.qqtSearch.query'] = '401'
qqtShopApplySearch()
assert wareIDs == [401], wareIDs
texts['UI.shop.qqtSearch.query'] = 'missing-name'
qqtShopApplySearch()
assert wareIDs == []
qqtShopClearSearch()
assert wareIDs == [101]
print 'PASS: original WareList/catalog/render/pagination bytecode, GBK, currency filters and purchase IDs in Python 2.3'
curPetId = 19
curUseItem = 0
petItemPos = 0
petItemList = [Node()]
petItemList[0].m_nItemID = 27021
itemList = {27021: ('skill', 1, 'skill book', 'description')}
soundUI = 'use'
def getMyIdx2(): return 0
ui_msgBox = ui_setCapture = noop
uiPetPan = 'UI.selRoom.petPan'
def Win_ShowMsgBox(*args): sent.append(args)
def RaisePet(*args): sent.append(('pet',)+args)
qqtPetUseItem()
assert curUseItem == 27021
assert sent[-1][-1] == -8
assert '\xb8\xb2\xb8\xc7' in sent[-1][0]
before = len(sent)
h, isOK = -8, 0
ui_OnMsgBoxResult(h,isOK)
assert len(sent) == before
isOK = 1
ui_OnMsgBoxResult(h,isOK)
assert sent[-1] == ('pet',27021,19), sent[-1]
print 'PASS: pet confirmation and original accept/cancel callback, replacement only and no deletion'
'''


def literal(value):
    return repr(value.encode('gbk'))[1:]


def main():
    root = Path(__file__).resolve().parents[1]
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--native', type=Path)
    args = parser.parse_args()
    client = args.client.resolve(strict=True)
    spec = importlib.util.spec_from_file_location('patch', Path(__file__).with_name('patch-python23-feature-ui.py'))
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    script = FIXTURE
    script += "\nf=open(%s,'rb');f.read(8);shop_code=marshal.load(f);f.close()\n" % literal(str(client/'res/uiRes/uiShop.pyc'))
    script += "locals_=function_from(shop_code,'WareList')()\nWareList=type('WareList',(),locals_)\n"
    for name in ('ui_updateWares', 'ui_updateWarePages', 'ui_updateAll', 'setLRPosition', 'setItemSubType', 'makeStr', 'num2chinese'):
        script += '%s=function_from(shop_code,%r)\n' % (name, name)
    script += 'makeStr.func_defaults=(0,)\n'
    script += '\nexec '+repr(patch.payload_for(root/'scripts/feature-ui/uiShop.py').decode('ascii'))+'\n'
    pet_source = root/'scripts/feature-ui/uiSelRoom.py'
    tree = ast.parse(pet_source.read_text(encoding='utf-8'))
    func = next(n for n in tree.body if isinstance(n, ast.FunctionDef) and n.name == 'qqtPetUseItem')
    code = ast.get_source_segment(pet_source.read_text(encoding='utf-8'), func)
    escaped = ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in code.encode('gbk'))
    script += '\nexec '+repr(escaped)+'\n'
    script += "\nf=open(%s,'rb');f.read(8);pet_code=marshal.load(f);f.close()\nui_OnMsgBoxResult=function_from(pet_code,'ui_OnMsgBoxResult')\n" % literal(str(client/'res/uiRes/uiMain.pyc'))
    script += CHECKS
    if args.native:
        script += '\nimport sys\nsys.path.insert(0,%s)\nimport qqtfeatures\nassert hasattr(qqtfeatures,"practice_character")\nassert qqtfeatures.practice_character(1) == 0\nprint "PASS: new practice API guards unsupported host"\n' % literal(str(args.native.resolve().parent))
    powershell = Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    temporary_root = root/'build/python23-tests'
    temporary_root.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='qqt-shop-pet-', dir=temporary_root) as directory:
        if not Path(directory).resolve().is_relative_to(temporary_root.resolve()):
            raise ValueError('Test temporary path escapes the workspace')
        test = Path(directory)/'smoke.py'
        test.write_bytes(script.encode('ascii'))
        subprocess.run([str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
            str(root/'scripts/run-python23.ps1'), '-PythonDll', str(client/'Python23.dll'), '-ScriptFile', str(test)], check=True)


if __name__ == '__main__':
    main()

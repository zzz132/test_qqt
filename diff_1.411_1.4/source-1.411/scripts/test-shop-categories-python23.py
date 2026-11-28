"""Exercise the packed shop's retail category callbacks in Python 2.3.

Reads the actual PYC feature payload. Native catalog/render/send APIs are
recording doubles; retail click, list, pagination and selection code is real.
Does not launch or alter a game or server.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess
import tempfile


SETUP = r'''
focused, selected, captures = [], [], []
def record_focus(*args): focused.append(args)
def record_selected(*args): selected.append(args)
def record_capture(*args): captures.append(args)
Win_SetFocus, Win_SelectSelf, ui_setCapture = record_focus, record_selected, record_capture
initFruitMachine = updateSelectedItems = noop
PresentCommodity = noop
soundUI = 'ui'
myItemType = 2

def code_path(code, path):
    for name in path.split('/'):
        matches = [c for c in code.co_consts if type(c) == type(code) and c.co_name == name]
        assert len(matches) == 1, (name, len(matches))
        code = matches[0]
    return code
def retail_function(path):
    return type(lambda:None)(code_path(shop_code, path), globals())

groups = [('functionTab',2,5), ('costumeTab',3,5), ('equipTab',4,5),
          ('petTab',5,3), ('purplediamondTab',6,1)]
products, commodityList = {}, {}
for tab, group, count in groups:
    for sub in range(1, count+1):
        rows = []
        for index in range(13):
            id = group*10000+sub*100+index
            rows.append(make_item(id, 'match-%d-%d-%d' % (group, sub, index), 100))
            commodityList[id] = ('skill',id,'','description')
        products[group,sub] = rows
'''

CHECKS = r'''
callbacks = {}
for tab, group, count in groups:
    callbacks[tab] = retail_function('UI_children_shop/children/'+tab+'/OnClick')
for sub in range(1,6):
    callbacks['subTab%d' % sub] = retail_function('UI_children_shop/children/subTab%d/OnClick' % sub)

def click_category(tab, group, sub):
    callbacks[tab](None)
    callbacks['subTab%d' % sub](None)
    assert (itemType,itemSubType,myItemType) == (group,sub,group), (itemType,itemSubType,myItemType)
    assert focused[-1] == (), focused[-1:]
    assert wareIDs == [group*10000+sub*100+i for i in range(12)], (group,sub,wareIDs)
    assert texts['UI.shop.warePage'] == '1/2', texts['UI.shop.warePage']
    assert WareList().at(group,sub,0).period == 180

count = 0
for currency in ('TangB','QB','VNet'):
    curMoneyType = currency
    for tab, group, total in groups:
        for sub in range(1,total+1):
            click_category(tab, group, sub)
            warePos[group][sub] = 12
            ui_updateWares()
            ui_updateWarePages()
            assert wareIDs == [group*10000+sub*100+12], (group,sub,wareIDs)
            assert texts['UI.shop.warePage'] == '2/2'
            # Returning from search must restore the clicked category, not the
            # cached all-catalog results, including the no-results case.
            for query in ('match', 'not-in-catalog'):
                texts['UI.shop.qqtSearch.query'] = query
                qqtShopApplySearch()
                if query == 'match':
                    assert len(qqtShopSearchItems) == 247
                else:
                    assert wareIDs == []
                callbacks['subTab%d' % sub](None)
                assert qqtShopQuery == '' and qqtShopSearchCache is None
                assert texts['UI.shop.qqtSearch.query'] == ''
                assert wareIDs == [group*10000+sub*100+i for i in range(12)], (group,sub,wareIDs)
                assert texts['UI.shop.warePage'] == '1/2'
            count += 1
assert count == 57, count

# No-argument calls reset focus throughout the retail UI. Explicit unrelated
# focus/capture calls still pass their complete arguments through. Gift paths
# stay blocked even with the optional native arguments.
before = len(focused)
Win_SetFocus()
Win_SetFocus('UI.shop.qqtSearch.query')
Win_SetFocus('UI.shop.qqtSearch.query', 1)
assert focused[before:] == [(),('UI.shop.qqtSearch.query',),('UI.shop.qqtSearch.query',1)]
Win_SetFocus('UI.shop.donateDlg.receiveUin')
Win_SetFocus('UI.shop.donateDlg.receiveUin', 1)
assert len(focused) == before+3
ui_setCapture('UI.shop.buyDlg')
assert captures[-1] == ('UI.shop.buyDlg',)
before = len(captures)
ui_setCapture('UI.shop.donateDlg')
assert len(captures) == before
# Ordinary purchase retains the selected commodity ID, currency and quantity.
curMoneyType = 'TangB'
click_category('functionTab',2,3)
curBuyWareID = wareIDs[0]
texts['UI.shop.buyDlg.qqtQuantity'] = '2'
qqtBuyWithQuantity(None)
assert sent[-1] == (20300,2,3,2), sent[-1]
print 'PASS: 57 retail category/currency combinations, search/no-match exit, pagination, native focus reset, gift guards and purchase IDs from packed PYC'
'''


def main():
    root = Path(__file__).resolve().parents[1]
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--patched-ui', type=Path)
    args = parser.parse_args()
    client = args.client.resolve(strict=True)
    ui = args.patched_ui.resolve(strict=True) if args.patched_ui else client / 'res/uiRes'
    spec = importlib.util.spec_from_file_location('shop_fixture', root/'scripts/test-shop-pet-python23.py')
    fixture = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(fixture)
    script = fixture.FIXTURE + SETUP
    script += "\nf=open(%s,'rb');f.read(8);shop_code=marshal.load(f);f.close()\n" % fixture.literal(str(ui/'uiShop.pyc'))
    script += "locals_=function_from(shop_code,'WareList')()\nWareList=type('WareList',(),locals_)\n"
    for name in ('ui_updateWares', 'ui_updateWarePages', 'ui_updateAll', 'setLRPosition',
                 'setItemType', 'setItemSubType', 'hideWareForFruitMachine', 'makeStr', 'num2chinese'):
        script += '%s=function_from(shop_code,%r)\n' % (name, name)
    script += 'makeStr.func_defaults=(0,)\n'
    script += "payloads=[c for c in shop_code.co_consts if isinstance(c,str) and 'QQT_FEATURE_UI_V1' in c]\nassert len(payloads)==1\nexec payloads[0]\n"
    script += CHECKS
    output = root/'build/python23-tests'
    output.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='shop-categories-', dir=output) as directory:
        test = Path(directory)/'smoke.py'
        test.write_bytes(script.encode('ascii'))
        powershell = Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
        subprocess.run([str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
            str(root/'scripts/run-python23.ps1'), '-PythonDll', str(client/'Python23.dll'),
            '-ScriptFile', str(test)], check=True)


if __name__ == '__main__':
    main()

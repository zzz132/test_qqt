"""Exercise retail gift classes/callbacks in Python 2.3 without a live client.

The native rendering and send APIs are recording doubles. Optional --patched-ui
reads the guard from the actual packed PYC payload, instead of its source file.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess


CHECKS = r'''
def code_path(code, path):
    for name in path.split('/'):
        matches = [c for c in code.co_consts if type(c) == type(code) and c.co_name == name]
        assert len(matches) == 1, (name, len(matches))
        code = matches[0]
    return code
def retail_function(path):
    return type(lambda:None)(code_path(shop_code, path), globals())
def retail_class(path):
    return type(path.split('/')[-1], (), retail_function(path)())
class Static: pass
class TEditID: pass
class TStdCheck: pass
lightColor, maskColor, zoneChooseColor = 1, 2, 3
dt_left, dt_top, dt_wordbreak, dt_singleline = 8, 16, 32, 64
def record_show(*args): shown.append(args)
def record_enable(*args): enabled.append(args)
def record_focus(*args): focused.append(args)
def record_capture(*args): captured.append(args)
def record_gift(*args): gifted.append(args)
shown, enabled, focused, captured, gifted = [], [], [], [], []
Win_ShowWidget, Win_EnableWidget = record_show, record_enable
Win_SetFocus, ui_setCapture = record_focus, record_capture
PresentCommodity = record_gift
curBuyWareID, isAllowPresentMixedPay = 301, 0
base = 'UI_children_shop/children/'
# Execute real class declarations, including nested children and callbacks.
buy = retail_class(base+'buyDlg')
donate = retail_class(base+'donateDlg')
class ShopChildren: pass
ShopChildren.buyDlg, ShopChildren.donateDlg = buy, donate
class Shop: children = ShopChildren
UI_children_shop = Shop
old_confirm = donate.children.confirm.OnClick.im_func
old_click = buy.children.donateBtn.OnClick.im_func
old_buy = buy.children.buy1Btn.OnClick.im_func
assert buy.children.donateBtn.enable == 1
texts['UI.shop.donateDlg.receiveUin'] = '12345'
texts['UI.shop.donateDlg.text'] = 'test'
# Baseline proves the callback really reaches all three payment branches.
for curMoneyType in ('QB', 'TangB', 'VNet'):
    old_confirm(None)
assert len(gifted) == 3, gifted
assert [entry[5] for entry in gifted] == [1, 3, 4], gifted
gifted[:] = []
exec guard_source
assert buy.children.donateBtn.enable == 0
assert buy.children.donateBtn.visible == 0
assert buy.children.donateBtn.rect == (0, 0, 0, 0)
assert donate.enable == 0 and donate.visible == 0
assert donate.children.confirm.enable == 0
assert donate.children.receiveUin.enable == 0
assert buy.children.buy1Btn.OnClick.im_func is old_buy
for curMoneyType in ('QB', 'TangB', 'VNet'):
    old_confirm(None)
    old_click(None)
    donate.children.confirm.OnClick.im_func(None)
    PresentCommodity(12345, 301, 4, 'test', 2, 3, 0)
assert not gifted, gifted
assert not captured, captured
for path in ('UI.shop.buyDlg.donateBtn', 'UI.shop.donateDlg', 'UI.shop.donateDlg.receiveUin', 'UI.room.playerMenu.giftBtn'):
    Win_ShowWidget(path, 1)
    Win_EnableWidget(path, 1)
    assert shown[-1] == (path, 0)
    assert enabled[-1] == (path, 0)
    Win_SetFocus(path)
    ui_setCapture(path)
assert not focused and not captured
Win_SetFocus()
Win_SetFocus('UI.shop.qqtSearch.query', 1)
assert focused == [(), ('UI.shop.qqtSearch.query', 1)], focused
for path in ('UI.shop.buyDlg', 'UI.shop.buyDlg.buy1Btn', 'UI.room.shopBtn', 'UI.playerMenu.C2CInviteBtn', 'UI.selRoom.chatArea.donateInfo'):
    Win_ShowWidget(path, 1)
    Win_EnableWidget(path, 1)
    Win_SetFocus(path)
    ui_setCapture(path)
    assert shown[-1] == (path, 1) and enabled[-1] == (path, 1)
    assert focused[-1] == (path,) and captured[-1] == (path,)
before = Win_ShowWidget
qqtInstallShopGiftGuards(globals())
assert before is Win_ShowWidget
# Native eval and other UI modules may resolve through builtins or __main__.
import __builtin__, __main__
__builtin__.PresentCommodity(1, 2, 3)
__main__.PresentCommodity(1, 2, 3)
assert not gifted
# Original ordinary purchase callback is still usable in all currencies.
isAllowQBMixedPay = 0
sent[:] = []
for curMoneyType in ('QB', 'TangB', 'VNet'):
    old_buy(None)
assert len(sent) == 3, sent
# Real original try-on code still reaches native preview and updates selection.
useSth = retail_function('useSth')
selectedItems, useItems = {}, {}
g_ItemsNotPreview, g_ItemsPreview = [], ['body']
worn = []
def GetItemInfoFromSec(id):
    class Item: m_bItemEffect, m_bItemColor = 1, 2
    return Item()
def shopPlayer_wear(*args): worn.append(args)
updateSelectedItems = noop
useSth({501: ('body', 9)}, '501', 0)
assert worn == [('body', 9, 1, 2)] and useItems['body'] == 501
print 'PASS: retail gift class enable/visibility, stale callbacks, three currencies, eval guards, ordinary purchase and try-on'
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--patched-ui', type=Path)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    spec = importlib.util.spec_from_file_location('shop_test', root/'scripts/test-shop-pet-python23.py')
    fixture = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(fixture)
    script = fixture.FIXTURE
    script += "\nf=open(%s,'rb');f.read(8);shop_code=marshal.load(f);f.close()\n" % fixture.literal(str(args.client.resolve()/'res/uiRes/uiShop.pyc'))
    if args.patched_ui:
        script += "\nf=open(%s,'rb');f.read(8);patched=marshal.load(f);f.close()\n" % fixture.literal(str(args.patched_ui.resolve()/'uiShop.pyc'))
        script += "payloads=[c for c in patched.co_consts if isinstance(c,str) and '# QQT_SHOP_GIFT_DISABLED_V1' in c]\nassert len(payloads)==1\nguard_source=payloads[0][payloads[0].index('# QQT_SHOP_GIFT_DISABLED_V1'):]\n"
    else:
        source = (root/'scripts/feature-ui/shop_gift_disabled_fragment.py').read_text(encoding='utf-8')
        script += '\nguard_source='+repr(source)+'\n'
    script += CHECKS
    output = root/'build/shop-gift-disabled'
    output.mkdir(parents=True, exist_ok=True)
    test = output/'retail-gift-smoke.py'
    test.write_bytes(script.encode('ascii'))
    powershell = Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
        str(root/'scripts/run-python23.ps1'), '-PythonDll', str(args.client.resolve()/'Python23.dll'),
        '-ScriptFile', str(test)], check=True)


if __name__ == '__main__':
    main()

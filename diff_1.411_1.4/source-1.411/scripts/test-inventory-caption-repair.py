"""Focused regression tests for the native inventory button caption.

The retail detail dialog gets its ID from a native right-click that calls
ui_setCapture, not OnSelfShow. These tests therefore draw the existing button
without invoking OnSelfShow and check the final caption and click command.
The native APIs are doubles; this is not an in-game acceptance run.
"""
import importlib.util
from pathlib import Path
from types import SimpleNamespace
import re
import sys
import unittest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'scripts'))


def module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


shop_test = module('inventory_caption_feature_tests',
                   ROOT / 'scripts/test-workorder-feature-ui.py')
PURPLE_SOURCE = ROOT / 'scripts/feature-ui/purple_subscription_fragment.py'


def composed_namespace():
    """Load uiShop then the purple fragment in the same order as the PYC."""
    ns, calls, texts = shop_test.namespace('uiShop')

    def set_text(path, value):
        calls.append(('Win_SetText', (path, value)))
        texts[path] = value
    ns['Win_SetText'] = set_text
    ns['Win_GetX'] = lambda path: 100
    ns['Win_GetY'] = lambda path: 200
    ns['GetItemLeaveCount'] = lambda itemID: 1
    ns['GetItemLeaveTime'] = lambda itemID: 1
    ns['qqtTestInventoryID'] = 30124
    ns['GetEnableItemCnt'] = lambda itemType: 1
    ns['GetEnableItemInfo'] = lambda itemType, index: SimpleNamespace(
        m_nItemID=ns['qqtTestInventoryID'], m_iNumOfItem=1, m_iAvailPeriod=-1)
    ns['itemList'].update({
        28047: ('petcard', '圣诞老人', 'S'),
        28048: ('petcard', '雪人', 'A'),
        30121: ('card', 'VIP卡', ''),
        30124: ('card', '紫钻体验卡', ''),
        30125: ('card', '紫钻体验卡', ''),
        4052: ('card', '糖泡天书', ''),
    })

    class LegacyItemList(dict):
        def has_key(self, key):
            return key in self
    ns['itemList'] = LegacyItemList(ns['itemList'])

    class UIHolder(object):
        pass
    ui = UIHolder()
    exec('def qqtTestInventoryOnInit(): pass', ns)
    ui.OnInit = ns['qqtTestInventoryOnInit']
    ns['UI'] = ui

    def open_pet_sale(itemID):
        calls.append(('pet-sale-open', (itemID,)))
        return 1
    ns['qqtOpenPetSaleForItem'] = open_pet_sale

    purple = PURPLE_SOURCE.read_text(encoding='utf-8')
    exec(compile(purple, str(PURPLE_SOURCE), 'exec'), ns)

    ns['BuyCommodity'] = lambda *args: calls.append(('BuyCommodity', args))
    ns['soundLeave'] = 1
    ns['curBuyWareID'] = 12345
    calls.clear()
    return ns, calls, texts


def dialog(ns):
    return ns['UI_children_shop'].children.repairDlg


def button(ns):
    return dialog(ns).children.removeBtn


def draw(ns):
    button(ns).OnDraw()


def click(ns):
    button(ns).OnClick(None)


def caption_sets(calls):
    return [args for name, args in calls
            if name == 'Win_SetText' and args[0] == 'UI.shop.repairDlg.removeBtn']


class InventoryCaptionRepairTests(unittest.TestCase):
    EXPECTED = ((30121, '使用'), (30122, '使用'), (30123, '使用'),
                (4052, '使用'), (4055, '使用'), (4058, '使用'),
                (4061, '使用'), (4062, '使用'),
                (28047, '出售'), (28048, '出售'),
                (30124, '使用'), (30125, '使用'),
                (40001, '删除'))

    def test_button_draw_sets_caption_without_native_onselfshow(self):
        for item_id, expected in self.EXPECTED:
            ns, calls, texts = composed_namespace()
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            texts['UI.shop.repairDlg.removeBtn'] = '删除'
            shown = []
            dialog(ns).OnSelfShow = lambda: shown.append(1)
            draw(ns)
            self.assertEqual(texts['UI.shop.repairDlg.removeBtn'], expected, item_id)
            self.assertEqual(shown, [], item_id)

    def test_native_late_delete_caption_is_corrected_on_next_draw(self):
        for item_id, expected in self.EXPECTED:
            ns, calls, texts = composed_namespace()
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            draw(ns)
            self.assertEqual(texts['UI.shop.repairDlg.removeBtn'], expected, item_id)
            # Simulate native code writing the default after the first draw.
            texts['UI.shop.repairDlg.removeBtn'] = '删除'
            calls.clear()
            draw(ns)
            self.assertEqual(texts['UI.shop.repairDlg.removeBtn'], expected, item_id)

    def test_repeated_draw_does_not_rewrite_unchanged_caption(self):
        for item_id, expected in self.EXPECTED:
            ns, calls, texts = composed_namespace()
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            draw(ns)
            calls.clear()
            for unused in range(4):
                draw(ns)
            self.assertEqual(caption_sets(calls), [], item_id)

    def test_consecutive_item_switches_keep_exact_final_caption(self):
        ns, calls, texts = composed_namespace()
        sequence = (30121, 4052, 28047, 30124, 40001, 30125, 4055,
                    28048, 30123, 4062, 40001, 30121)
        lookup = dict(self.EXPECTED)
        for item_id in sequence:
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            # Native may still hold the previous row's "使用" or reset to 删除.
            texts['UI.shop.repairDlg.removeBtn'] = '使用'
            draw(ns)
            self.assertEqual(texts['UI.shop.repairDlg.removeBtn'],
                             lookup[item_id], item_id)

    def test_draw_does_not_scan_the_whole_inventory(self):
        ns, calls, texts = composed_namespace()

        def forbidden_scan(itemType):
            raise AssertionError('button draw scanned the inventory')
        ns['GetEnableItemCnt'] = forbidden_scan
        term_calls = []
        ns['qqtInventoryTermText'] = lambda itemID: term_calls.append(itemID)
        for item_id, expected in self.EXPECTED:
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            texts['UI.shop.repairDlg.removeBtn'] = '删除'
            draw(ns)
            self.assertEqual(texts['UI.shop.repairDlg.removeBtn'], expected, item_id)
        self.assertEqual(term_calls, [])

    def test_click_reads_current_id_not_the_last_shown_selection(self):
        ns, calls, texts = composed_namespace()
        texts.update({'UI.shop.repairDlg.ID': '30121',
                      'UI.shop.repairDlg.title': 'VIP卡'})
        dialog(ns).OnSelfShow()
        texts.update({'UI.shop.repairDlg.ID': '40001',
                      'UI.shop.repairDlg.title': '测试装备'})
        click(ns)
        self.assertEqual(ns['qqtDiscardItem'], 40001)
        self.assertIn(('ui_setCapture', ('UI.shop.qqtDiscard',)), calls)
        self.assertFalse(any(name == 'feature' and '/qqt vip use' in args[1]
                             for name, args in calls))

        texts['UI.shop.repairDlg.ID'] = '28047'
        dialog(ns).OnSelfShow()
        texts['UI.shop.repairDlg.ID'] = '40002'
        click(ns)
        self.assertEqual(ns['qqtDiscardItem'], 40002)
        self.assertFalse(any(name == 'pet-sale-open' for name, args in calls))

        texts['UI.shop.repairDlg.ID'] = '30121'
        dialog(ns).OnSelfShow()
        texts['UI.shop.repairDlg.ID'] = '28047'
        calls.clear()
        click(ns)
        self.assertIn(('pet-sale-open', (28047,)), calls)
        self.assertFalse(any(name == 'feature' for name, args in calls))
        self.assertNotIn(('ui_setCapture', ('UI.shop.qqtDiscard',)), calls)

    def test_vip_and_timed_card_clicks_send_use_not_discard(self):
        for item_id in (30121, 30122, 30123):
            ns, calls, texts = composed_namespace()
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            click(ns)
            self.assertIn(('feature', (0, '/qqt vip use %d' % item_id)), calls)
            self.assertNotIn(('ui_setCapture', ('UI.shop.qqtDiscard',)), calls)
            self.assertFalse(any(name == 'feature' and 'discard' in args[1]
                                 for name, args in calls))
        for item_id in (4052, 4055, 4058, 4061, 4062):
            ns, calls, texts = composed_namespace()
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            click(ns)
            self.assertIn(('feature', (0, '/qqt card use %d' % item_id)), calls)
            self.assertNotIn(('ui_setCapture', ('UI.shop.qqtDiscard',)), calls)
            self.assertFalse(any(name == 'feature' and 'discard' in args[1]
                                 for name, args in calls))

    def test_every_petcard_opens_sale_and_never_sends_discard(self):
        for item_id in (28047, 28048):
            ns, calls, texts = composed_namespace()
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            click(ns)
            self.assertIn(('pet-sale-open', (item_id,)), calls)
            self.assertIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)
            self.assertNotIn(('ui_setCapture', ('UI.shop.qqtDiscard',)), calls)
            self.assertFalse(any(name == 'feature' for name, args in calls))

    def test_purple_stock_card_click_keeps_token_command(self):
        for item_id in (30124, 30125):
            ns, calls, texts = composed_namespace()
            ns['qqtTestInventoryID'] = item_id
            texts['UI.shop.repairDlg.ID'] = str(item_id)
            click(ns)
            commands = [args[1] for name, args in calls if name == 'feature']
            self.assertEqual(len(commands), 1, item_id)
            self.assertRegex(commands[0],
                             r'^/qqt purple use %d [0-9a-f]{32}$' % item_id)
            self.assertNotIn(('ui_setCapture', ('UI.shop.qqtDiscard',)), calls)
            self.assertIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)

    def test_empty_or_invalid_id_performs_no_action(self):
        for value in ('', '0', 'abc', '   '):
            ns, calls, texts = composed_namespace()
            texts['UI.shop.repairDlg.ID'] = value
            click(ns)
            self.assertFalse(any(name == 'feature' for name, args in calls), value)
            self.assertFalse(any(name == 'ui_setCapture' for name, args in calls), value)
            self.assertFalse(any(name == 'pet-sale-open' for name, args in calls), value)
            self.assertFalse(any(name == 'Win_ShowWidget' for name, args in calls), value)

    def test_unknown_but_valid_id_still_requires_delete_confirmation(self):
        ns, calls, texts = composed_namespace()
        texts.update({'UI.shop.repairDlg.ID': '99999',
                      'UI.shop.repairDlg.title': '未知装备'})
        draw(ns)
        self.assertEqual(texts['UI.shop.repairDlg.removeBtn'], '删除')
        click(ns)
        self.assertEqual(ns['qqtDiscardItem'], 99999)
        self.assertFalse(any(name == 'feature' for name, args in calls))
        texts['UI.shop.qqtDiscard.quantity'] = '2'
        ns['QQTDiscardDialog'].children.confirm.OnClick(None)
        self.assertIn(('feature', (0, '/qqt discard 99999 2 confirm')), calls)

    def test_existing_shop_and_native_callbacks_are_retained(self):
        ns, calls, texts = composed_namespace()
        shop = ns['UI_children_shop']
        self.assertIs(shop.children.buyDlg.OnSelfShow, ns['qqtResetBuyQuantity'])
        self.assertIs(shop.children.buyDlg.children.buy1Btn.OnClick,
                      ns['qqtBuyWithQuantity'])
        self.assertIs(dialog(ns).OnDraw, ns['qqtInventoryDetailDraw'])
        self.assertIs(ns['qqtPurpleOriginalUseOrDiscard'], ns['qqtUseOrDiscard'])
        self.assertIs(ns['qqtPurpleOriginalActionDraw'],
                      ns['qqtInventoryActionDraw'])
        self.assertEqual(ns['qqtPurpleOriginalActionReady'].__name__,
                         'qqtInventoryActionReady')
        self.assertIs(button(ns).OnClick, ns['qqtPurpleUseOrDiscard'])
        self.assertIs(dialog(ns).OnSelfShow, ns['qqtPurpleActionReady'])
        self.assertIs(shop.children.sugarMoney.OnInit,
                      ns['originalBalanceCallbacks']['sugarMoney'])
        self.assertEqual(shop.children.shopTicket.rect, (679, 8, 110, 13))

        texts['UI.shop.buyDlg.qqtQuantity'] = '5'
        ns['qqtBuyWithQuantity'](None)
        self.assertIn(('BuyCommodity', (12345, 2, 3, 5)), calls)

        texts['UI.shop.item1.ID'] = '4052'
        calls.clear()
        shop.children.item1.OnClick('UI.shop.item1')
        self.assertIn(('native-inventory-click', ('UI.shop.item1',)), calls)


if __name__ == '__main__':
    unittest.main()

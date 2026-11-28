"""Source-only VIP use tests with the existing native API test double.

The Section getter and the feature sender are recording doubles; this proves
the Python callback contract only, not an in-game transport or server result.
"""
import importlib.util
import pathlib
import types
import unittest

spec = importlib.util.spec_from_file_location(
    'workorder_ui', pathlib.Path(__file__).with_name('test-workorder-feature-ui.py'))
workorder = importlib.util.module_from_spec(spec)
spec.loader.exec_module(workorder)

NOW = 1900000000
DAY = 86400


def row(item_id=121, quantity=1, buy_time=0, period=0xffffffff):
    return types.SimpleNamespace(m_nItemID=item_id, m_iNumOfItem=quantity,
                                 m_dwBuyTime=buy_time, m_iAvailPeriod=period)


def setup(rows=None, send_results=(1,)):
    ns, calls, texts = workorder.namespace('uiShop')
    ns['sectionRows'].update(rows or {})
    ns['qqtInventoryClock'] = types.SimpleNamespace(time=lambda: NOW)
    results = list(send_results)
    attempts = []

    def send(room, command):
        attempts.append((room, command))
        return results.pop(0) if len(results) > 1 else results[0]

    def set_text(path, value):
        calls.append(('Win_SetText', (path, value)))
        texts[path] = value

    ns['qqtSendFeatureCommand'] = send
    ns['Win_SetText'] = set_text
    return ns, calls, texts, attempts


def click(ns, texts, item_id):
    texts['UI.shop.repairDlg.ID'] = str(item_id)
    ns['qqtUseOrDiscard'](None)


class VIPUseFeedbackTests(unittest.TestCase):
    def test_permanent_vip_is_named_and_card_is_not_sent(self):
        for signed in (0xffffffff, -1):
            with self.subTest(period=signed):
                ns, calls, texts, attempts = setup({121: row(quantity=100, buy_time=0, period=signed)})
                click(ns, texts, 30121)
                self.assertEqual(attempts, [])
                self.assertEqual(texts['UI.shop.repairDlg.time'],
                                 'VIP仍在生效：永久，卡片未消耗')
                self.assertEqual(texts['UI.shop.repairDlg.ID'], '30121')
                self.assertNotIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)

    def test_finite_vip_before_expiry_blocks_with_remaining_days(self):
        ns, calls, texts, attempts = setup({121: row(quantity=1, buy_time=NOW - DAY, period=7)})
        click(ns, texts, 30122)
        self.assertEqual(attempts, [])
        self.assertEqual(texts['UI.shop.repairDlg.time'],
                         'VIP仍在生效：剩6天，卡片未消耗')
        self.assertNotIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)

    def test_finite_vip_expiry_boundary(self):
        # One second left: still live, so the card must not be sent.
        ns, calls, texts, attempts = setup({121: row(quantity=1, buy_time=NOW - 7 * DAY + 1, period=7)})
        click(ns, texts, 30123)
        self.assertEqual(attempts, [])
        self.assertEqual(texts['UI.shop.repairDlg.time'],
                         'VIP仍在生效：剩1天，卡片未消耗')
        # Exact expiry second: no live entitlement, so the normal sender runs.
        ns, calls, texts, attempts = setup({121: row(quantity=1, buy_time=NOW - 7 * DAY, period=7)})
        click(ns, texts, 30121)
        self.assertEqual(attempts, [(0, '/qqt vip use 30121')])
        self.assertIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)

    def test_last_fractional_second_uses_the_server_integer_clock(self):
        ns, calls, texts, attempts = setup({121: row(buy_time=NOW - DAY + 1, period=1)})
        ns['qqtInventoryClock'] = types.SimpleNamespace(time=lambda: NOW + 0.75)
        click(ns, texts, 30121)
        self.assertEqual(attempts, [])
        self.assertEqual(texts['UI.shop.repairDlg.time'], 'VIP仍在生效：剩1天，卡片未消耗')

    def test_missing_foreign_or_unproven_unit_sends_normally(self):
        for rows in ({}, {121: row(121, 0, 0, 0)}, {121: row(0, 1, 0, 0xffffffff)},
                     {121: row(121, 1, NOW - 1000, 259200)}):
            with self.subTest(rows=rows):
                ns, calls, texts, attempts = setup(rows)
                click(ns, texts, 30121)
                self.assertEqual(attempts, [(0, '/qqt vip use 30121')])
                self.assertIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)

    def test_section_getter_failure_falls_back_to_server_validation(self):
        def broken(item_id):
            raise RuntimeError('section unavailable')
        ns, calls, texts, attempts = setup()
        ns['qqtOriginalItemInfoFromSec'] = broken
        click(ns, texts, 30121)
        self.assertEqual(attempts, [(0, '/qqt vip use 30121')])
        self.assertIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)

    def test_send_failure_keeps_card_dialog_and_retry_sends_once(self):
        for card_id in (30121, 30122, 30123):
            with self.subTest(card_id=card_id):
                ns, calls, texts, attempts = setup(send_results=(0, 1))
                click(ns, texts, card_id)
                self.assertEqual(attempts, [(0, '/qqt vip use ' + str(card_id))])
                self.assertIn(('Win_SetText', ('UI.shop.repairDlg.time',
                                               '请求未发送，请稍后重试。')), calls)
                self.assertNotIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)
                self.assertEqual(texts['UI.shop.repairDlg.ID'], str(card_id))
                self.assertFalse(any(name == 'ui_setCapture' for name, _ in calls))
                calls.clear()
                ns['qqtUseOrDiscard'](None)
                self.assertEqual(attempts, [(0, '/qqt vip use ' + str(card_id))] * 2)
                self.assertIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)

    def test_non_vip_paths_keep_their_delegation(self):
        ns, calls, texts, attempts = setup()
        click(ns, texts, 4052)
        self.assertEqual(attempts, [(0, '/qqt card use 4052')])
        self.assertIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)

        ns, calls, texts, attempts = setup()
        ns['itemList'][27021] = ('petcard', 27021, 'pet', '')
        ns['UI'] = types.SimpleNamespace(
            OnInit=type('OnInit', (), {'__globals__': {
                'qqtOpenPetSaleForItem': lambda item_id: 1}})())
        click(ns, texts, 27021)
        self.assertEqual(attempts, [])
        self.assertIn(('Win_ShowWidget', ('UI.shop.repairDlg', 0)), calls)

        ns, calls, texts, attempts = setup()
        texts['UI.shop.repairDlg.title'] = '测试装备'
        click(ns, texts, 40001)
        self.assertEqual(attempts, [])
        self.assertEqual(ns['qqtDiscardItem'], 40001)
        self.assertIn(('ui_setCapture', ('UI.shop.qqtDiscard',)), calls)


if __name__ == '__main__':
    unittest.main()

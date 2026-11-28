"""Exercise catalog search, role-picker geometry and pet-use confirmation."""
import ast
from pathlib import Path
from types import SimpleNamespace
import unittest

UI = Path(__file__).with_name("feature-ui")


def functions(path, prefix, extra=()):
    tree = ast.parse(path.read_text(encoding="utf-8"))
    nodes = [n for n in tree.body if
             isinstance(n, ast.FunctionDef) and (n.name.startswith(prefix) or n.name in extra)]
    return compile(ast.Module(body=nodes, type_ignores=[]), str(path), "exec")


class ShopSearchTests(unittest.TestCase):
    def setUp(self):
        self.products = {
            (2, 1): [self.item(101, "速度药水"), self.item(102, "恢复药水")],
            (3, 4): [self.item(201, "青色海豚", tang=-1), self.item(202, "Blue cap")],
            (4, 3): [self.item(301, "海豚翅膀"), self.item(101, "速度药水")],
            (5, 2): [self.item(401, "宠物海豚"), self.item(402, "海豚无图", artwork=False)],
        }
        self.calls, self.texts = [], {}
        class NativeWareList:
            items = []
            def at(this, group, sub, index):
                return this.items[index] if 0 <= index < len(this.items) else None
        self.ware_list = NativeWareList
        def native_count(this, group, sub):
            NativeWareList.items = [i for i in self.products.get((group, sub), [])
                if i.hasClient and (self.ns["isDispNotBuy"] or
                (i.priceQQTang >= 0 if self.ns["curMoneyType"] == "TangB" else i.priceQQ >= 0))]
            self.calls.append((group, sub))
            return len(NativeWareList.items)
        def set_text(path, value): self.texts[path] = value
        def original_subtype(sub): self.ns["itemSubType"] = sub
        def set_type(group):
            self.ns["itemType"] = group
            self.ns["qqtShopSelectSubType"](1)
        self.ns = {"WareList": NativeWareList, "qqtShopOriginalWareCount": native_count,
            "qqtShopQuery": "", "qqtShopSearchCache": None, "qqtShopSearchItems": [],
            "qqtShopGroups": ((1, 4), (2, 5), (3, 5), (4, 5), (5, 3), (6, 1)),
            "curMoneyType": "TangB", "isDispNotBuy": False, "unicode": str,
            "itemType": 2, "itemSubType": 1, "warePos": [[0]*10 for _ in range(10)],
            "Win_SetText": set_text, "Win_GetText": lambda p: self.texts.get(p, ""),
            "Win_Move2Pos": lambda *a: self.calls.append(a),
            "fetchCommodityCnt": lambda g, s: len(self.products.get((g, s), [])),
            "ui_updateWares": lambda: self.calls.append("wares"),
            "ui_updateWarePages": lambda: self.calls.append("pages"),
            "qqtShopOriginalSubType": original_subtype, "setItemType": set_type,
            "qqtShopOriginalUpdateAll": lambda: self.calls.append("all"),
            "qqtShopOriginalLRPosition": lambda: None}
        exec(functions(UI/"uiShop.py", "qqtShopSearch", ("qqtShopResetSearch", "qqtShopApplySearch",
             "qqtShopClearSearch", "qqtShopSelectSubType", "qqtShopRefreshAll")), self.ns)

    @staticmethod
    def item(id, name, tang=100, artwork=True):
        return SimpleNamespace(ID=id, name=name, priceQQ=120, priceQQTang=tang,
                               hasClient=artwork, period=180, num=1)

    def search(self, query):
        self.texts["UI.shop.qqtSearch.query"] = query
        self.ns["qqtShopApplySearch"]()
        return self.ns["qqtShopSearchGetCount"](self.ware_list(), 2, 1)

    def test_cross_category_search_preserves_currency_artwork_and_purchase_ids(self):
        self.assertEqual(self.search("海豚"), 2)
        self.assertEqual([i.ID for i in self.ware_list.items], [301, 401])
        # The existing purchase callback obtains this ID from WareList.at.
        first = self.ware_list().at(2, 1, 0)
        self.assertEqual((first.ID, first.priceQQTang, first.period, first.num), (301, 100, 180, 1))
        self.ns["curMoneyType"] = "QB"
        self.assertEqual(self.ns["qqtShopSearchGetCount"](self.ware_list(), 2, 1), 3)
        self.assertEqual([i.ID for i in self.ware_list.items], [201, 301, 401])
        self.ns["isDispNotBuy"] = True
        self.ns["curMoneyType"] = "TangB"
        self.assertEqual(self.ns["qqtShopSearchGetCount"](self.ware_list(), 2, 1), 3)

    def test_name_id_case_dedup_and_no_result(self):
        self.assertEqual(self.search("药水"), 2)
        self.assertEqual([i.ID for i in self.ware_list.items], [101, 102])
        self.assertEqual(self.search("  BLUE  "), 1)
        self.assertEqual(self.ware_list.items[0].ID, 202)
        self.assertEqual(self.search("401"), 1)
        self.assertEqual(self.search("不存在"), 0)
        self.assertIn("没有匹配", self.texts["UI.shop.qqtSearch.status"])
        self.assertIsNone(self.ware_list().at(2, 1, 0))

    def test_pagination_cache_and_catalog_change(self):
        self.products[4, 1] = [self.item(i, "测试商品%d" % i) for i in range(1000, 1029)]
        self.assertEqual(self.search("测试商品"), 29)
        self.ns["warePos"][2][1] = 24
        count = len(self.calls)
        self.assertEqual(self.ns["qqtShopSearchGetCount"](self.ware_list(), 2, 1), 29)
        self.assertEqual(len(self.calls), count)
        self.assertEqual(self.ware_list().at(2, 1, 24).ID, 1024)
        self.products[4, 1] = self.products[4, 1][:2]
        self.assertEqual(self.ns["qqtShopSearchGetCount"](self.ware_list(), 2, 1), 2)
        self.assertEqual(self.ns["warePos"][2][1], 0)

    def test_clear_and_category_change_restore_original_list(self):
        self.search("海豚")
        self.ns["qqtShopClearSearch"]()
        self.assertEqual(self.ns["qqtShopSearchGetCount"](self.ware_list(), 2, 1), 2)
        self.assertEqual([i.ID for i in self.ware_list.items], [101, 102])
        self.search("海豚")
        self.ns["qqtShopSelectSubType"](3)
        self.assertEqual(self.ns["qqtShopQuery"], "")
        self.assertEqual(self.ns["itemSubType"], 3)

    def test_catalog_refresh_invalidates_prices_without_a_count_change(self):
        self.search("海豚")
        self.products[4, 3][0] = self.item(301, "海豚翅膀", tang=300)
        self.ns["qqtShopRefreshAll"]()
        self.ns["qqtShopSearchGetCount"](self.ware_list(), 2, 1)
        self.assertEqual(self.ware_list.items[0].priceQQTang, 300)

    def test_gbk_trail_bytes_are_not_lowercased(self):
        self.ns["unicode"] = type("Py2Unicode", (str,), {})
        raw = "丄ABC".encode("gbk").decode("latin1")
        # 丄 is 81 41 in GBK: byte 41 must remain intact, trailing ABC folds.
        expected = "丄abc".encode("gbk").decode("latin1")
        self.assertEqual(self.ns["qqtShopSearchFold"](raw), expected)

    def test_search_bar_follows_both_native_page_layouts(self):
        self.ns["qqtShopSearchPosition"]()
        self.assertIn(("UI.shop.qqtSearch", 16, 545), self.calls)
        self.ns["itemType"] = 1
        self.ns["qqtShopSearchPosition"]()
        self.assertIn(("UI.shop.qqtSearch", 16, 375), self.calls)


class ShopGiftFocusTests(unittest.TestCase):
    def setUp(self):
        self.focused, self.captured = [], []
        self.ns = {
            'basestring': str,
            'Win_SetFocus': lambda *args: self.focused.append(args),
            'ui_setCapture': lambda *args: self.captured.append(args),
        }
        exec(functions(UI/'shop_gift_disabled_fragment.py', 'qqt'), self.ns)
        self.ns['qqtInstallShopGiftGuards'](self.ns)

    def test_native_category_focus_reset_keeps_zero_argument_form(self):
        self.ns['Win_SetFocus']()
        self.assertEqual(self.focused, [()])

    def test_non_gift_focus_and_capture_preserve_optional_arguments(self):
        self.ns['Win_SetFocus']('UI.shop.qqtSearch.query', 1)
        self.ns['ui_setCapture']('UI.shop.buyDlg', 2)
        self.assertEqual(self.focused, [('UI.shop.qqtSearch.query', 1)])
        self.assertEqual(self.captured, [('UI.shop.buyDlg', 2)])

    def test_gift_paths_stay_blocked_and_duplicate_install_is_idempotent(self):
        before = self.ns['Win_SetFocus']
        self.ns['qqtInstallShopGiftGuards'](self.ns)
        self.assertIs(self.ns['Win_SetFocus'], before)
        self.ns['Win_SetFocus']('UI.shop.donateDlg.receiveUin', 1)
        self.ns['ui_setCapture']('UI.shop.donateDlg')
        self.assertEqual(self.focused, [])
        self.assertEqual(self.captured, [])


class PetConfirmationTests(unittest.TestCase):
    def test_books_warn_about_overwrite_food_keeps_normal_confirmation(self):
        for id in (27001, 27080, 26001):
            calls = []
            ns = {"petItemPos": 0, "getMyIdx2": lambda: 0,
                  "petItemList": [SimpleNamespace(m_nItemID=id)],
                  "itemList": SimpleNamespace(has_key=lambda value: value == id),
                  "soundUI": "sound", "PlaySound": lambda *a: None,
                  "ui_msgBox": lambda *a: None, "Win_ShowMsgBox": lambda *a: calls.append(a)}
            exec(functions(UI/"uiSelRoom.py", "qqtPetUseItem"), ns)
            ns["qqtPetUseItem"]()
            self.assertEqual(ns["curUseItem"], id)
            self.assertEqual(calls[0][-1], -8)
            self.assertEqual("覆盖" in calls[0][0], 27001 <= id <= 27080)
            self.assertNotIn("删除", calls[0][0])


class LayoutTests(unittest.TestCase):
    def test_practice_dialog_and_shop_search_fit_reference_and_1200_windows(self):
        tree = ast.parse((UI/"uiMain.py").read_text(encoding="utf-8"))
        picker = next(n for n in tree.body if isinstance(n, ast.ClassDef) and n.name == "QQTPracticeDialog")
        rect = next(ast.literal_eval(n.value) for n in picker.body if isinstance(n, ast.Assign)
                    and any(isinstance(t, ast.Name) and t.id == "rect" for t in n.targets))
        self.assertEqual(rect, (20, 80, 400, 488))
        for scale in (1, 1.5, 2):
            x, y, w, h = [n*scale for n in rect]
            self.assertLessEqual(x+w, 800*scale)
            self.assertLessEqual(y+h, 600*scale)
        source = (UI/"uiShop.py").read_text(encoding="utf-8")
        self.assertIn("rect = (16, 545, 225, 51)", source)
        self.assertLess(16+225, 250)  # native page-back button starts here
        self.assertLessEqual(545+51, 600)


if __name__ == "__main__":
    unittest.main()

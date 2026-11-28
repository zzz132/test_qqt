"""Test submitted-login lifetime and authoritative inventory deletion."""
import pathlib
import types
import unittest
from unittest import mock

ROOT = pathlib.Path(__file__).parent / 'feature-ui'

def login_namespace(renderer_module=None):
    texts, checks, writes, calls = {}, {}, [], []
    native = types.SimpleNamespace(saved_login=lambda: ('100001', 'test123'),
        remember_login=lambda *values: writes.append(values) or True,
        login_fps=lambda *values: values[0] if values else 128,
        login_operation_mode=lambda *values: values[0] if values else 0)
    confirm = type('Confirm', (), {'OnClick': lambda this: calls.append('submit')})
    panel = types.SimpleNamespace(children=types.SimpleNamespace(confirmBtn=confirm))
    login = type('Login', (), {'OnInit': lambda: None,
        'children': types.SimpleNamespace(loginDlg=panel)})
    ns = dict(UI_children_login=login, LoginOK=lambda: calls.append('success'),
        qqtNativeFeatures=native, long=int,
        Win_GetText=lambda path: texts.get(path, ''),
        Win_SetText=lambda path, value: texts.__setitem__(path, value),
        Win_IsChecked=lambda path: checks.get(path, False),
        Win_SetCheck=lambda path, value: checks.__setitem__(path, value),
        Win_SetFocus=lambda *args: None, Win_ShowWidget=lambda *args: None,
        Win_SetDrawWinRect=lambda *args: None, Win_ShowMsgBox=lambda *args: None)
    source = (ROOT / 'uiLogin.py').read_text(encoding='utf-8').split('UI_children_login.rect =')[0]
    with mock.patch.dict('sys.modules', qqtrender=renderer_module):
        exec(compile(source.replace('4294967295L', '4294967295'), 'uiLogin.py', 'exec'), ns)
    texts.update({'UI.login.loginDlg.player1.id': '100002', 'UI.login.loginDlg.player1.pwd': 'test456'})
    checks['UI.login.loginDlg.rememberPassword'] = True
    return ns, texts, checks, writes, calls

class LoginTests(unittest.TestCase):
    def test_independent_switches_start_closed_and_fps_reload_stays_fixed(self):
        ns, texts, _, _, _ = login_namespace()
        ns['qqtNativeLoginInit']()
        self.assertEqual(ns['qqtLoginFPS'], 128)
        # Both independent switches are closed on first run and the renderer-less
        # fallback marks the selected fixed cap plus both plain captions.
        self.assertEqual(ns['qqtLoginOperationMode'], 0)
        self.assertEqual(ns['qqtLoginHD'], 0)
        self.assertEqual(texts['UI.login.fps128'], '[128]')
        self.assertEqual(texts['UI.login.operationMode'], '千帧')
        self.assertEqual(texts['UI.login.hdMode'], '高清')
        for name in ('qqtSetLoginOperationHz', 'qqtSetLoginHD'):
            self.assertIn(name, ns)

    def test_success_uses_submitted_values_after_native_widgets_are_cleared(self):
        ns, texts, _, writes, calls = login_namespace()
        ns['qqtNativeLoginClick'](None)
        self.assertEqual(writes, [])
        texts.clear()
        ns['LoginOK']()
        self.assertEqual(writes, [('100002', 'test456')])
        self.assertEqual(calls, ['submit', 'success'])
        ns['LoginOK']()
        self.assertEqual(len(writes), 1)
        self.assertIsNone(ns['qqtPendingLogin'])

    def test_immediate_success_and_opt_out(self):
        ns, texts, checks, writes, _ = login_namespace()
        ns['qqtOriginalLoginClick'] = lambda this: ns['LoginOK']()
        ns['qqtNativeLoginClick'](None)
        self.assertEqual(writes, [('100002', 'test456')])
        checks['UI.login.loginDlg.rememberPassword'] = False
        ns['qqtRememberLoginPassword'](None)
        self.assertEqual(writes[-1], ('', ''))

    def test_failure_and_invalid_retry_never_persist(self):
        ns, texts, _, writes, _ = login_namespace()
        ns['qqtNativeLoginClick'](None)
        self.assertEqual(writes, [])
        texts['UI.login.loginDlg.player1.id'] = 'invalid'
        ns['qqtNativeLoginClick'](None)
        self.assertIsNone(ns['qqtPendingLogin'])
        self.assertEqual(writes, [])
        texts['UI.login.loginDlg.player1.id'] = '100002'
        def fail(this): raise RuntimeError('native failed')
        ns['qqtOriginalLoginClick'] = fail
        with self.assertRaises(RuntimeError): ns['qqtNativeLoginClick'](None)
        self.assertIsNone(ns['qqtPendingLogin'])
        self.assertEqual(writes, [])

    def test_reload_prefills_and_visible_password_is_submitted(self):
        ns, texts, checks, writes, _ = login_namespace()
        ns['qqtNativeLoginInit']()
        self.assertEqual(texts['UI.login.loginDlg.player1.id'], '100001')
        self.assertEqual(texts['UI.login.loginDlg.player1.pwd'], 'test123')
        checks['UI.login.loginDlg.showPassword'] = True
        texts['UI.login.loginDlg.player1.plain'] = 'test789'
        ns['qqtNativeLoginClick'](None)
        ns['LoginOK']()
        self.assertEqual(writes, [('100001', 'test789')])

    def test_native_login_painter_tracks_fps_switch_and_checkbox_state_until_success(self):
        ns, texts, checks, _, calls = login_namespace()
        renderer = types.SimpleNamespace(
            login_frame=lambda: calls.append('paint'),
            login_controls=lambda *values: calls.append(('controls', values)),
            login_hd_mode=lambda *values: values[0] if values else 0,
            end_login=lambda: calls.append('stop'))
        ns['qqtNativeRenderer'] = renderer
        ns['qqtNativeSettings'] = renderer
        ns['qqtSunnyLogin'] = True
        ns['qqtNativeLoginInit']()
        self.assertIn(('controls', (128, 0, 1, 0, 0)), calls)
        checks['UI.login.loginDlg.showPassword'] = True
        ns['qqtShowLoginPassword'](None)
        self.assertIn(('controls', (128, 1, 1, 0, 0)), calls)
        ns['qqtSetLoginFPS'](512)
        self.assertIn(('controls', (512, 1, 1, 0, 0)), calls)
        ns['qqtSetLoginOperationHz']()
        self.assertIn(('controls', (512, 1, 1, 1, 0)), calls)
        ns['qqtSetLoginHD']()
        self.assertIn(('controls', (512, 1, 1, 1, 1)), calls)
        # Each switch toggles independently of the other and of the cap.
        ns['qqtSetLoginOperationHz']()
        self.assertEqual(calls[-1], ('controls', (512, 1, 1, 0, 1)))
        self.assertEqual(ns['qqtLoginOperationMode'], 0)
        self.assertEqual(ns['qqtLoginHD'], 1)
        ns['qqtNativeLoginClick'](None)
        ns['LoginOK']()
        self.assertLess(calls.index('stop'), calls.index('success'))

    def test_rendererless_hd_reads_saved_and_toggles_without_paint(self):
        saved = [1]
        def preference(*values):
            if values: saved[0] = values[0]
            return saved[0]
        module = types.SimpleNamespace(available=lambda: False, login_hd_mode=preference,
            login_frame=lambda: self.fail('rendererless painter invoked'))
        ns, texts, _, _, _ = login_namespace(module)
        ns['qqtNativeLoginInit']()
        self.assertIsNone(ns['qqtNativeRenderer'])
        self.assertEqual(ns['qqtLoginHD'], 1)
        self.assertEqual(texts['UI.login.hdMode'], '[高清]')
        for value in (0, 1):
            ns['qqtSetLoginHD']()
            self.assertEqual(saved[0], value)
            self.assertEqual(ns['qqtLoginHD'], value)
        ns['qqtNativeLoginInit']()
        self.assertEqual(ns['qqtLoginHD'], 1)

    def test_rendererless_hd_failure_keeps_state(self):
        for module in (None, types.SimpleNamespace(available=lambda: False),
                types.SimpleNamespace(available=lambda: False, login_hd_mode=lambda *args: -1)):
            ns, texts, _, _, _ = login_namespace(module)
            ns['qqtNativeLoginInit']()
            ns['qqtSetLoginHD']()
            self.assertEqual(ns['qqtLoginHD'], 0)
            self.assertEqual(texts['UI.login.hdMode'], '高清')
            self.assertIn('保存失败', texts['UI.login.loginDlg.status'])

    def test_rendererless_hd_write_exception_is_not_swallowed(self):
        def preference(*values):
            if values: raise RuntimeError('native write failed')
            return 0
        ns, _, _, _, _ = login_namespace(types.SimpleNamespace(
            available=lambda: False, login_hd_mode=preference))
        ns['qqtNativeLoginInit']()
        with self.assertRaises(RuntimeError): ns['qqtSetLoginHD']()
        self.assertEqual(ns['qqtLoginHD'], 0)
class InventoryTests(unittest.TestCase):
    def test_high_inventory_ids_keep_native_records_and_thirty_day_terms(self):
        source = (ROOT / 'uiShop.py').read_text(encoding='utf-8')
        item_id = 34003
        row = self.row(item_id - 65536, 30)
        rebuilt = []
        ns = dict(GetEnableItemCnt=lambda group: 1,
                  GetEnableItemInfo=lambda group, index: row,
                  GetAvatarForgeItem=lambda group: [[row], []],
                  GetItemInfoFromSec=lambda item: row,
                  UpdateMyItem=lambda: rebuilt.append(True), myItemType=4,
                  itemList={item_id: ('bg',)}, GetItemLeaveCount=lambda item: 1,
                  GetItemLeaveTime=lambda item: 30)
        wrapper = source[source.index('class QQTInventoryInfoView:'):source.index('# NOTIFY_PLAYER_ITEMADD')]
        term = source[source.index('def qqtInventoryRecord('):source.index('class QQTShopButton')]
        native = types.SimpleNamespace(inventory_ids=lambda: True)
        with mock.patch.dict('sys.modules', qqtfeatures=native):
            exec(compile(wrapper + '\n' + term, 'unsigned-inventory', 'exec'), ns)
            view = ns['GetEnableItemInfo'](4, 0)
            self.assertIs(view.native, row)
            self.assertEqual(view.m_nItemID, item_id)
            self.assertEqual(row.m_nItemID, -31533)
            self.assertEqual(ns['qqtInventoryTermText'](item_id), '30     天')
            ns['GetEnableItemCnt'](4)
            self.assertEqual(rebuilt, [True])
            row.m_iNumOfItem = 0
            self.assertEqual(ns['qqtInventoryTermText'](item_id), '0     天')
            row.m_nItemID = 451
            self.assertIs(ns['GetEnableItemInfo'](4, 0), row)

    def test_forge_and_revert_lists_and_result_refresh_keep_unsigned_native_ids(self):
        source = (ROOT / 'uiShop.py').read_text(encoding='utf-8')
        rows = [self.row(32998 - 65536, 2592000), self.row(32999 - 65536, 2592000)]
        rows[0].m_bItemEffect, rows[0].m_bItemColor = 0, 0
        rows[1].m_bItemEffect, rows[1].m_bItemColor = 20, 40
        ns = dict(GetEnableItemCnt=lambda group: 2,
                  GetEnableItemInfo=lambda group, i: rows[i],
                  GetAvatarForgeItem=lambda group: [[rows[0]], [rows[1]]],
                  GetItemInfoFromSec=lambda item: rows[item - 32998])
        wrapper = source[source.index('class QQTInventoryInfoView:'):source.index('# NOTIFY_PLAYER_ITEMADD')]
        exec(compile(wrapper, 'unsigned-forge', 'exec'), ns)
        pending, forged = ns['GetAvatarForgeItem'](3)
        self.assertEqual([x.m_nItemID for x in pending], [32998])
        self.assertEqual([x.m_nItemID for x in forged], [32999])
        self.assertIs(pending[0].native, rows[0])
        self.assertEqual((forged[0].m_bItemEffect, forged[0].m_bItemColor), (20, 40))
        self.assertEqual(forged[0].m_iAvailPeriod, 2592000)
        rows[0].m_bItemEffect, rows[0].m_bItemColor = 18, 2
        refreshed = ns['GetItemInfoFromSec'](32998)
        self.assertEqual((refreshed.m_nItemID, refreshed.m_bItemEffect, refreshed.m_bItemColor), (32998, 18, 2))
        self.assertIs(refreshed.native, rows[0])

    def term_namespace(self):
        source = (ROOT / 'uiShop.py').read_text(encoding='utf-8')
        start = source.index('def qqtInventoryRecord(')
        source = source[start:source.index('class QQTShopButton', start)]
        rows, remaining, counts = [], {}, {}
        ns = dict(itemList={451: ('cap',), 459: ('npack',), 452: ('cloth',), 450: ('material',)},
                  myItemType=3, GetEnableItemCnt=lambda kind: len(rows),
                  GetEnableItemInfo=lambda kind, index: rows[index],
                  GetItemLeaveTime=lambda item: remaining.get(item, 0),
                  GetItemLeaveCount=lambda item: counts.get(item, 0))
        exec(compile(source, 'equipment-term', 'exec'), ns)
        return ns, rows, remaining, counts

    def row(self, item, period, quantity=1):
        return types.SimpleNamespace(m_nItemID=item, m_iAvailPeriod=period, m_iNumOfItem=quantity)

    def test_equipment_term_uses_native_days_or_permanent_not_stock_count(self):
        ns, rows, remaining, counts = self.term_namespace()
        rows.extend([self.row(451, -1), self.row(459, 30), self.row(452, 1)])
        remaining.update({451: 0, 459: 29, 452: 0})
        counts.update({459: 1, 452: 1})
        text = ns['qqtInventoryTermText']
        self.assertEqual(text(451), '永久')
        self.assertEqual(text(459), '29     天')
        self.assertEqual(text(452), '0     天')
        self.assertIsNone(text(450))

    def test_missing_is_pending_expired_is_zero_and_only_sentinel_is_permanent(self):
        ns, rows, remaining, counts = self.term_namespace()
        text = ns['qqtInventoryTermText']
        self.assertEqual(text(451), '更新中')
        rows.append(self.row(451, 30))
        self.assertEqual(text(451), '更新中')
        counts[451] = 1
        remaining[451] = -2  # Overdue finite records are never permanent.
        self.assertEqual(text(451), '0     天')
        rows[0].m_iAvailPeriod = 0xffffffff
        self.assertEqual(text(451), '永久')
        rows[0].m_iNumOfItem = 0
        self.assertEqual(text(451), '0     天')

    def test_open_detail_refreshes_delayed_reward_and_expiry_without_reentry(self):
        ns, rows, remaining, counts = self.term_namespace()
        texts = {'UI.shop.repairDlg.ID': '451', 'UI.shop.repairDlg.time': '更新中'}
        writes, original, now = [], [], [100.0]
        ns.update(qqtInventoryNextRefresh=0, qqtInventoryClock=types.SimpleNamespace(time=lambda: now[0]),
                  qqtOriginalInventoryDetailDraw=lambda: original.append(True),
                  Win_GetText=lambda path: texts.get(path, ''),
                  Win_SetText=lambda path, value: (texts.__setitem__(path, value), writes.append(value)))
        source = (ROOT / 'uiShop.py').read_text(encoding='utf-8')
        start = source.index('def qqtInventoryDetailDraw(')
        exec(compile(source[start:source.index('UI_children_shop.children.repairDlg.OnDraw', start)], 'detail-draw', 'exec'), ns)
        draw = ns['qqtInventoryDetailDraw']
        draw()
        rows.append(self.row(451, -1))
        now[0] += .1
        draw()
        self.assertEqual(writes, [])
        now[0] += .2
        draw()
        self.assertEqual(writes, ['永久'])
        now[0] += .3
        draw()
        self.assertEqual(writes, ['永久'])
        rows[0].m_iAvailPeriod = 1
        counts[451], remaining[451] = 1, 0
        now[0] += .3
        draw()
        self.assertEqual(writes[-1], '0     天')
        texts['UI.shop.repairDlg.ID'] = '452'  # No previous item/account fallback.
        now[0] += .3
        draw()
        self.assertEqual(writes[-1], '更新中')
        self.assertEqual(len(original), 6)

    def test_server_zero_update_hides_icon_but_partial_stock_stays(self):
        rows = [types.SimpleNamespace(m_nItemID=451, m_iNumOfItem=n, m_iAvailPeriod=p)
                for n, p in [(2, -1), (1, -1), (0, -1), (1, 0)]]
        class ItemList:
            def __get(self, itemType, index): return types.SimpleNamespace(hasClient=1)
        ns = dict(ItemList=ItemList, getCharIconName=lambda: 'retail-character-icon',
                  GetEnableItemInfo=lambda kind, index: rows[index],
                  GetAvatarForgeItem=lambda kind: [[], []],
                  GetItemInfoFromSec=lambda item: rows[0],
                  GetEnableItemCnt=lambda kind: len(rows))
        source = (ROOT / 'uiShop.py').read_text(encoding='utf-8').split('class QQTShopButton')[0]
        exec(compile(source, 'uiShop.py', 'exec'), ns)
        listing = ItemList()
        self.assertEqual([listing._ItemList__get(0, i).hasClient for i in range(4)], [1, 1, 0, 0])
        rows[1].m_iNumOfItem = 0
        self.assertEqual(listing._ItemList__get(0, 1).hasClient, 0)

class LobbyPlayerPushTests(unittest.TestCase):
    def test_late_push_does_not_access_destroyed_lobby_widgets(self):
        screen, painted = ['shop'], []
        def mask(begin, end):
            if screen[0] != 'selRoom':
                raise RuntimeError('native missing-widget access')
            painted.append((begin, end))
        def refresh():
            ns['maskPlayer2'](0, 11)
            return 'redrawn-from-native-cache'
        ns = dict(updatePlayer2=refresh, maskPlayer2=mask,
                  Win_GetCurScreen=lambda: screen[0])
        source = (ROOT/'uiSelRoom.py').read_text(encoding='utf8')
        source = source[source.index('qqtOriginalLobbyPlayerRefresh ='):source.index('def qqtPlainLobbyChatPanel')]
        exec(compile(source, 'lobby-player-push', 'exec'), ns)
        for scene in ('shop', 'room', 'game', 'selSect'):
            screen[0] = scene
            ns['updatePlayer2']()
            # A previously cached update callback can still resolve the new
            # mask function through its original global namespace.
            refresh()
        self.assertEqual(painted, [])
        screen[0] = 'selRoom'
        self.assertEqual(ns['updatePlayer2'](), 'redrawn-from-native-cache')
        self.assertEqual(painted, [(0, 11)])


if __name__ == '__main__': unittest.main()

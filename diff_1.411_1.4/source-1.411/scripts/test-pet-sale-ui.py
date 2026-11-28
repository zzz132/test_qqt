#!/usr/bin/env python3
"""Exercise reviewed sale callbacks with engine doubles; no native UI execution."""
import ast
import importlib.util
from pathlib import Path
import unittest
from types import SimpleNamespace
import sys
from unittest import mock
from ui_command_test_support import compile_payload_for_python3


ROOT = Path(__file__).resolve().parents[1]
SOURCE = ROOT / 'scripts/feature-ui/uiMain.py'
TOKEN = '0123456789abcdef0123456789abcdef'
OTHER_TOKEN = 'f' * 32


class PetSaleUITests(unittest.TestCase):
    def setUp(self):
        self.calls, self.queue, self.text, self.enabled, self.shown, self.bars = [], [], {}, {}, {}, []
        self.now, self.account, self.screen, self.ready = 1000, 1000001, 'selRoom', True
        class Widget: pass
        class Static: pass
        self.ns = {'long': int, 'TButton': Widget, 'TDlg': Widget, 'TLabel': Widget,
            'Static': Static, 'dt_center': 1, 'dt_vcenter': 4,
            'qqtPetCodexTime': SimpleNamespace(time=lambda: self.now),
            'GetLocalUin': lambda: self.account, 'Win_GetCurScreen': lambda: self.screen,
            'Win_SetText': lambda p, v: self.text.__setitem__(p, v),
            'Win_EnableWidget': lambda p, v: self.enabled.__setitem__(p, v),
            'Win_ShowWidget': lambda p, v: self.shown.__setitem__(p, v),
            'Win_Timer': lambda *a: self.calls.append(('timer', a)),
            'ui_setCapture': lambda *a: self.calls.append(('capture', a)),
            'SetWisperPlayer': lambda *a: self.calls.append(('whisper', a)),
            'SectionChat': lambda *a: self.calls.append(('section', a)),
            'RoomChat': lambda *a: self.fail('Sales must never route through RoomChat'),
            'qqtClosePetCodex': lambda: self.calls.append(('close_codex', ())),
            'sc_drawBar': lambda *a: self.bars.append(a),
            'qqtReceiveFriendTrack': lambda *a: 0,
            'qqtReceiveSpectator': lambda *a: 0,
            'qqtReceiveAdventureProgress': lambda *a: 0,
            'qqtReceiveAdventureTier': lambda *a: 0,
            'qqtReceiveWelcomeNotice': lambda *a: 0,
            'qqtReceiveRoomPetResult': lambda *a: 0,
            'qqtUpdatePetCodexMessage': lambda *a: 0}
        self.native = SimpleNamespace(pet_sale_notice_ready=lambda: self.ready,
            adventure_notice=lambda: self.queue.pop(0) if self.queue else '')
        self.ns['qqtNativeFeatures'] = self.native
        self.native.feature_command = lambda *a: self.calls.append(('feature', a)) or 1
        module_patch = mock.patch.dict(sys.modules, {'qqtfeatures': self.native})
        module_patch.start()
        self.addCleanup(module_patch.stop)
        helper = ROOT / 'scripts/feature-ui/feature_commands_fragment.py'
        self.execute(ast.parse(helper.read_text(encoding='utf-8')).body, helper)
        names = {'qqtPetCodexCards', 'qqtOpenPetSale', 'qqtClosePetSale',
                 'qqtMakePetSaleCard', 'qqtUpdatePetSaleMessage',
                 'qqtBlueColor', 'qqtRoundBox', 'qqtGlossBox'}
        nodes = []
        for node in ast.parse(SOURCE.read_text(encoding='utf-8')).body:
            if isinstance(node, (ast.FunctionDef, ast.ClassDef)) and (
                    node.name.startswith(('qqtPetSale', 'QQTPetSale')) or node.name in names):
                nodes.append(node)
            elif isinstance(node, ast.Assign) and any(isinstance(t, ast.Name) and (
                    t.id.startswith('qqtPetSale') or t.id in names) for t in node.targets):
                nodes.append(node)
        self.execute(nodes, SOURCE)
        progress = ROOT / 'scripts/feature-ui/adventure_progress_fragment.py'
        self.execute([n for n in ast.parse(progress.read_text(encoding='utf-8')).body
                      if isinstance(n, ast.FunctionDef) and n.name == 'qqtDrainAdventureNotices'], progress)

    def execute(self, nodes, source):
        exec(compile(ast.Module(body=nodes, type_ignores=[]), str(source), 'exec'), self.ns)

    @property
    def state(self):
        return self.ns['qqtPetSaleState']

    def run_ui(self, name, *args):
        return self.ns[name](*args)

    def commands(self):
        return [a[1] for kind, a in self.calls if kind == 'feature' and a[1].startswith('/qqt petsell')]

    def sales(self):
        return [c for c in self.commands() if ' sell ' in c]

    def open(self):
        self.run_ui('qqtOpenPetSale')

    def choose(self, index=0):
        self.run_ui('qqtPetSaleSelect', index)

    def quote(self, token=TOKEN, quantity=4, expires=None, card=None, price=None):
        row = self.run_ui('qqtPetSaleCard', card or self.state['card'])
        card = row[0]
        if price is None: price = self.ns['qqtPetSalePrices'][row[2]]
        if expires is None: expires = self.now + 120
        return 'quote|%d|%s|%d|%d|%d' % (card, token, price, quantity, expires)

    def receive(self, payload, account=None):
        if account is None: account = self.account
        self.queue.append('QQT_PET_SALE|%s|%s' % (account, payload))
        self.run_ui('qqtDrainAdventureNotices')

    def prepare(self):
        self.open()
        self.choose()
        self.receive(self.quote())

    def sell(self):
        self.prepare()
        self.run_ui('qqtPetSaleConfirm')

    def success(self, token=TOKEN, card=28047):
        return 'sold|%d|%s|40000|3|40000' % (card, token)

    def error(self, code, token=TOKEN, card=28047):
        return 'error|%d|%s|%s' % (card, token, code)

    def test_open_is_empty_and_selection_only_quotes_after_click(self):
        self.open()
        self.assertIsNone(self.state['card'])
        self.assertFalse(self.enabled['UI.qqtPetSale.confirm'])
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.commands(), [])
        self.choose()
        self.assertEqual(self.commands(), ['/qqt petsell quote 28047'])
        self.assertEqual(self.sales(), [])
        self.assertEqual([c for c in self.calls if c[0] in ('whisper', 'section', 'feature')], [
            ('whisper', (0, '')), ('section', (0, '/kinchat off')),
            ('feature', (0, '/qqt petsell quote 28047'))])

    def test_all_64_cards_and_rank_prices_use_exact_name_quantity_and_fixed_one(self):
        for index, row in enumerate(self.ns['qqtPetCodexCards']):
            self.open()
            self.state['page'] = index // 6
            self.choose(index % 6)
            token = '%032x' % (index + 1)
            self.receive(self.quote(token=token, quantity=20))
            self.assertIn(row[1], self.text['UI.qqtPetSale.selected'])
            self.assertIn(row[2], self.text['UI.qqtPetSale.selected'])
            price = {'S': 40000, 'A': 800, 'B': 800, 'C': 200, 'D': 100}[row[2]]
            self.assertEqual(self.state['price'], price)
            self.assertIn('20张', self.text['UI.qqtPetSale.quote'])
            self.assertIn('出售1张', self.text['UI.qqtPetSale.quote'])
            self.run_ui('qqtPetSaleConfirm')
            self.assertEqual(self.commands()[-1], '/qqt petsell sell %d %s' % (row[0], token))
            self.receive('sold|%d|%s|%d|19|%d' % (row[0], token, price, price))
            self.assertIsNone(self.state['card'])
            self.assertEqual(self.state['phase'], 'idle')
            self.assertFalse(self.enabled['UI.qqtPetSale.confirm'])
        self.assertEqual(len(self.sales()), 64)

    def test_server_approved_permanent_card_uses_quote_without_local_purchase_time_gate(self):
        # The quote wire format intentionally omits BuyTime. A historic
        # permanent card approved by the server needs no client-side metadata
        # gate; persistence coverage verifies the actual nonzero timestamps.
        def forbid_metadata(*args):
            self.fail('Sale UI must use the authoritative quote, not local purchase metadata')
        self.ns['GetItemInfo'] = forbid_metadata
        self.open()
        self.choose()
        self.receive(self.quote(quantity=2))
        self.assertEqual(self.state['phase'], 'quoted')
        self.assertEqual(self.sales(), [])
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.sales(), ['/qqt petsell sell 28047 ' + TOKEN])
        self.receive('sold|28047|%s|40000|1|40007' % TOKEN)
        self.assertEqual(self.state['phase'], 'idle')
        self.assertIn('糖币余额40007', self.text['UI.qqtPetSale.status'])

    def test_double_click_and_idle_pumps_never_duplicate_or_autoselect(self):
        self.sell()
        for _ in range(30):
            self.run_ui('qqtPetSaleConfirm')
            self.run_ui('qqtPetSalePump')
            self.choose(1)
            self.run_ui('qqtPetSaleTurnPage', 1)
        self.assertEqual(len(self.sales()), 1)
        self.assertEqual(self.state['card'], 28047)
        self.receive(self.success())
        self.receive(self.success())
        self.run_ui('qqtPetSaleConfirm')
        self.assertIsNone(self.state['card'])
        self.assertEqual(len(self.sales()), 1)

    def test_quote_timeout_close_reopen_waits_for_same_query_without_sending(self):
        self.open()
        self.choose()
        response = self.quote()
        self.now += 11
        self.run_ui('qqtPetSaleTick', None)
        self.choose(1)
        self.run_ui('qqtPetSaleTurnPage', 1)
        self.assertEqual(self.state['phase'], 'quoting')
        self.run_ui('qqtClosePetSale')
        self.open()
        self.choose(0)
        self.assertEqual(self.commands(), ['/qqt petsell quote 28047'])
        self.receive(response)
        self.assertEqual(self.state['phase'], 'quoted')
        self.assertEqual(self.sales(), [])

    def test_lost_quote_recovery_requires_explicit_click_and_requotes_only_same_card(self):
        self.open()
        self.choose()
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(len(self.commands()), 1)
        self.now += 11
        self.run_ui('qqtPetSalePump')
        self.assertEqual(self.text['UI.qqtPetSale.confirm'], '重新查询此卡')
        self.assertEqual(len(self.commands()), 1)
        self.choose(1)
        self.run_ui('qqtPetSaleTurnPage', 1)
        self.run_ui('qqtPetSaleConfirm')
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.commands(), ['/qqt petsell quote 28047'] * 2)
        self.assertEqual(self.sales(), [])
        self.receive(self.quote(token=OTHER_TOKEN))
        self.assertEqual(self.state['phase'], 'quoted')
        self.assertEqual(self.sales(), [])
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.sales(), ['/qqt petsell sell 28047 ' + OTHER_TOKEN])

    def test_requote_late_same_card_token_still_requires_confirm_and_can_expire_safely(self):
        self.open()
        self.choose()
        older = self.quote()
        self.now += 11
        self.run_ui('qqtPetSalePump')
        self.run_ui('qqtPetSaleConfirm')
        self.receive(older)
        self.receive(self.quote(token=OTHER_TOKEN))
        self.assertEqual(self.state['token'], TOKEN)
        self.assertEqual(self.sales(), [])
        self.run_ui('qqtPetSaleConfirm')
        self.receive(self.error('quote_invalid'))
        self.assertEqual(self.state['phase'], 'idle')
        self.assertEqual(len(self.sales()), 1)
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(len(self.commands()), 3)

    def test_quote_retry_transport_failure_never_enters_sale_phase(self):
        self.open()
        self.choose()
        self.now += 11
        self.run_ui('qqtPetSalePump')
        def broken(*args): raise RuntimeError('offline')
        self.native.feature_command = broken
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.state['phase'], 'quoting')
        self.assertTrue(self.state['retry'])
        self.assertEqual(self.sales(), [])

    def test_late_quote_while_closed_cancels_unsubmitted_selection(self):
        self.open()
        self.choose()
        response = self.quote()
        self.run_ui('qqtClosePetSale')
        self.receive(response)
        self.assertEqual(self.state['phase'], 'idle')
        self.open()
        self.choose()
        # A duplicate of the already retired quote cannot replace a new one.
        self.receive(response)
        self.assertEqual(self.state['phase'], 'quoting')
        self.receive(self.quote(token=OTHER_TOKEN))
        self.assertEqual(self.state['token'], OTHER_TOKEN)

    def test_different_card_or_duplicate_quote_never_overwrites_selection(self):
        self.open()
        self.choose()
        self.receive(self.quote(card=28049))
        self.assertEqual(self.state['phase'], 'quoting')
        self.receive(self.quote())
        self.receive(self.quote(token=OTHER_TOKEN))
        self.assertEqual(self.state['token'], TOKEN)
        self.choose(1)
        self.assertEqual(self.state['card'], 28049)
        self.receive(self.quote(card=28047, token=OTHER_TOKEN))
        self.assertEqual(self.state['phase'], 'quoting')

    def test_pending_sale_close_and_reopen_only_retries_original_token_even_expired(self):
        self.sell()
        self.run_ui('qqtClosePetSale')
        self.now += 200
        self.open()
        self.assertTrue(self.state['retry'])
        self.choose(1)
        self.run_ui('qqtPetSaleTurnPage', 1)
        self.assertEqual(self.state['card'], 28047)
        self.assertEqual(len(self.commands()), 2)
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.sales(), ['/qqt petsell sell 28047 ' + TOKEN] * 2)
        self.receive(self.success())
        self.assertEqual(self.state['phase'], 'idle')
        self.assertIn('糖币余额40000', self.text['UI.qqtPetSale.status'])

    def test_pending_sale_resolves_while_closed_without_new_command(self):
        self.sell()
        self.run_ui('qqtClosePetSale')
        self.receive(self.success())
        self.assertEqual(self.state['phase'], 'idle')
        self.open()
        self.assertIsNone(self.state['card'])
        self.assertIn('已出售圣诞老人 1张', self.text['UI.qqtPetSale.status'])
        self.assertEqual(len(self.sales()), 1)

    def test_last_owned_card_reaches_zero_without_selecting_or_selling_next_card(self):
        self.open()
        self.choose()
        self.receive(self.quote(quantity=1))
        self.run_ui('qqtPetSaleConfirm')
        self.receive('sold|28047|%s|40000|0|4294967295' % TOKEN)
        self.assertIsNone(self.state['card'])
        self.assertIn('剩余卡片0张', self.text['UI.qqtPetSale.status'])
        self.assertIn('糖币余额4294967295', self.text['UI.qqtPetSale.status'])
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(len(self.sales()), 1)

    def test_close_cancel_and_paging_never_sell_or_keep_unsubmitted_selection(self):
        self.prepare()
        self.run_ui('qqtPetSaleTurnPage', 1)
        self.assertEqual(self.state['phase'], 'idle')
        self.assertIsNone(self.state['card'])
        self.choose()
        self.receive(self.quote(token=OTHER_TOKEN))
        self.run_ui('qqtClosePetSale')
        self.open()
        self.assertIsNone(self.state['card'])
        self.assertEqual(self.sales(), [])

    def test_expired_quote_is_rejected_both_on_delivery_and_confirm(self):
        self.open()
        self.choose()
        self.receive(self.quote(expires=self.now))
        self.assertEqual(self.state['phase'], 'idle')
        self.choose()
        self.receive(self.quote(token=OTHER_TOKEN))
        self.now += 121
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.state['phase'], 'idle')
        self.assertEqual(self.sales(), [])

    def test_no_automatic_retries_after_timeout_or_multiple_paints(self):
        self.sell()
        self.now += 30
        for _ in range(50):
            self.ns['QQTPetSaleDialog'].OnDraw()
            self.run_ui('qqtPetSaleTick', None)
        self.assertTrue(self.state['retry'])
        self.assertEqual(len(self.sales()), 1)
        self.assertEqual(len(self.commands()), 2)

    def test_unknown_and_ambiguous_sale_errors_preserve_token(self):
        for code in ('retry', 'unavailable', 'lobby_only', 'future_code'):
            with self.subTest(code=code):
                self.setUp()
                self.sell()
                self.receive(self.error(code))
                self.assertEqual(self.state['phase'], 'selling')
                self.assertEqual(self.state['token'], TOKEN)
                self.assertTrue(self.state['retry'])
                self.choose(1)
                self.run_ui('qqtPetSaleConfirm')
                self.assertEqual(self.sales(), ['/qqt petsell sell 28047 ' + TOKEN] * 2)

    def test_explicit_not_sold_errors_clear_without_autoselect_or_resale(self):
        for code in ('bad_request', 'quote_invalid', 'missing', 'not_sellable', 'money_limit'):
            with self.subTest(code=code):
                self.setUp()
                self.sell()
                self.receive(self.error(code))
                self.assertEqual(self.state['phase'], 'idle')
                self.assertIsNone(self.state['card'])
                self.run_ui('qqtPetSaleConfirm')
                self.assertEqual(len(self.sales()), 1)

    def test_quote_error_unlocks_only_matching_request_and_known_code(self):
        self.open()
        self.choose()
        for payload in (self.error('missing', token='-', card=28049),
                        self.error('missing'), self.error('missing', token='-', card=0),
                        self.error('unknown', token='-')):
            self.receive(payload)
            self.assertEqual(self.state['phase'], 'quoting')
        self.receive(self.error('missing', token='-'))
        self.assertEqual(self.state['phase'], 'idle')
        self.assertIn('现役宠物不会出售', self.text['UI.qqtPetSale.status'])

    def test_mismatched_sale_receipts_errors_and_quotes_are_ignored(self):
        self.sell()
        expected = dict(self.state)
        for payload in (self.success(token=OTHER_TOKEN), self.success(card=28049),
                        self.error('missing', token='-'), self.error('missing', token=OTHER_TOKEN),
                        self.error('missing', card=28049), self.quote(token=OTHER_TOKEN),
                        self.success().replace('|40000|3|', '|3000|3|')):
            self.receive(payload)
            self.assertEqual(self.state, expected)

    def test_raw_notice_checks_current_account_and_no_chat_callback_can_apply_sale(self):
        self.open()
        self.choose()
        response = self.quote()
        for account in (1000002, 0, -1, 'x', '4294967296', '99999999999999'):
            self.receive(response, account)
            self.assertEqual(self.state['phase'], 'quoting')
        callback_path = ROOT / 'scripts/feature-ui/uiSelRoom.py'
        self.execute([n for n in ast.parse(callback_path.read_text(encoding='utf-8')).body
                      if isinstance(n, ast.FunctionDef) and n.name == 'qqtPetCodexBroadcast'], callback_path)
        broadcasts = []
        self.ns['qqtOriginalBroadcast'] = lambda *a: broadcasts.append(a)
        for name, account in (('系统', 0), ('系统', self.account), ('玩家', self.account)):
            self.ns['qqtPetCodexBroadcast'](name, account, 'QQT_PET_SALE|1000001|' + response)
        self.assertEqual(self.state['phase'], 'quoting')
        self.assertEqual(len(broadcasts), 3)
        self.receive(response)
        self.assertEqual(self.state['phase'], 'quoted')

    def test_account_switch_discards_old_quote_sale_and_never_sends_old_account(self):
        for phase in ('quoting', 'quoted', 'selling'):
            with self.subTest(phase=phase):
                self.setUp()
                self.open()
                self.choose()
                if phase != 'quoting': self.receive(self.quote())
                if phase == 'selling': self.run_ui('qqtPetSaleConfirm')
                before = list(self.commands())
                self.account += 1
                self.run_ui('qqtPetSaleConfirm')
                self.assertEqual(self.commands(), before)
                self.assertFalse(self.state['open'])
                self.assertEqual(self.state['phase'], 'idle')
                self.assertIsNone(self.state['card'])
                self.receive(self.success(), 1000001)
                self.open()
                self.assertIsNone(self.state['card'])

    def test_account_changes_between_chat_selector_and_request_abort_send(self):
        self.open()
        def section(flag, command):
            self.calls.append(('section', (flag, command)))
            if command == '/kinchat off': self.account += 1
        self.ns['SectionChat'] = section
        self.choose()
        self.assertEqual(self.commands(), [])
        self.assertEqual(self.state['phase'], 'idle')
        self.assertFalse(self.state['open'])

    def test_lobby_only_and_old_clients_read_only_without_legacy_fallback(self):
        def broken(): raise RuntimeError('missing hook')
        for native in (None, SimpleNamespace(), SimpleNamespace(pet_sale_notice_ready=False),
                       SimpleNamespace(pet_sale_notice_ready=lambda: False),
                       SimpleNamespace(pet_sale_notice_ready=broken)):
            with self.subTest(native=native):
                self.ns['qqtNativeFeatures'] = native
                self.open()
                self.choose()
                self.run_ui('qqtPetSaleConfirm')
                self.assertEqual(self.commands(), [])
                self.assertIn('新版客户端', self.text['UI.qqtPetSale.status'])
                self.assertFalse(self.enabled['UI.qqtPetSale.card0'])
        self.ns['qqtNativeFeatures'] = self.native
        self.screen = 'room'
        self.open()
        self.choose()
        self.run_ui('qqtPetSaleTurnPage', 1)
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.commands(), [])
        self.assertIn('房间内只读', self.text['UI.qqtPetSale.status'])

    def test_room_transition_or_capability_loss_cannot_confirm_or_retry(self):
        self.sell()
        self.now += 30
        self.screen = 'room'
        self.run_ui('qqtPetSalePump')
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(len(self.sales()), 1)
        self.assertFalse(self.enabled['UI.qqtPetSale.confirm'])
        self.screen = 'selRoom'
        self.ready = False
        self.run_ui('qqtPetSalePump')
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(len(self.sales()), 1)
        self.ready = True
        self.run_ui('qqtPetSalePump')
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(len(self.sales()), 2)
        self.assertEqual(self.sales()[0], self.sales()[1])

    def test_send_exception_keeps_uncertain_request_and_never_generates_new_token(self):
        def fail(flag, command):
            self.calls.append(('feature', (flag, command)))
            if command.startswith('/qqt petsell'): raise RuntimeError('connection reset')
        self.open()
        self.native.feature_command = fail
        self.choose()
        self.assertEqual(self.state['phase'], 'quoting')
        self.choose(1)
        self.assertEqual(len(self.commands()), 1)
        self.receive(self.quote())
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.state['phase'], 'selling')
        self.assertTrue(self.state['retry'])
        self.run_ui('qqtPetSaleConfirm')
        self.assertEqual(self.sales(), ['/qqt petsell sell 28047 ' + TOKEN] * 2)

    def test_invalid_payloads_are_atomic_and_quantity_cannot_be_zero(self):
        self.open()
        self.choose()
        expected = dict(self.state)
        valid = self.quote()
        invalid = ['', 'quote', 'quote|28047', valid + '|extra', 'x' * 193,
                   valid.replace(TOKEN, 'ABCDEF0123456789abcdef0123456789'),
                   valid.replace(TOKEN, TOKEN + '0'), valid.replace('quote|', 'unknown|'),
                   self.quote(quantity=0), self.quote(price=1), self.quote(quantity=-1),
                   self.quote(quantity=4294967296), valid.replace('|4|', '|²|'),
                   valid.replace('|4|', '|4.0|'), valid.replace('|4|', '|+4|'),
                   valid.replace('28047', '99999'), valid.replace('|4|', '||')]
        for payload in invalid:
            with self.subTest(payload=payload):
                self.assertEqual(self.run_ui('qqtUpdatePetSaleMessage', payload), 0)
                self.assertEqual(self.state, expected)

    def test_empty_pages_hidden_and_out_of_bounds_selection_does_not_query(self):
        self.open()
        for page in range(1, 11): self.run_ui('qqtPetSaleTurnPage', 1)
        self.assertEqual(self.state['page'], 10)
        self.assertFalse(self.shown['UI.qqtPetSale.card4'])
        self.assertFalse(self.shown['UI.qqtPetSale.card5'])
        self.run_ui('qqtPetSaleTurnPage', 1)
        self.assertEqual(self.state['page'], 10)
        for index in (-1, 4, 5, 6, 999): self.choose(index)
        self.assertEqual(self.commands(), [])

    def test_dialog_widget_bounds_text_fit_and_painted_button_hit_rectangles(self):
        self.open()
        dialog = self.ns['QQTPetSaleDialog']
        ox, oy, width, height = dialog.rect
        self.assertTrue(0 <= ox and ox + width <= 800 and 0 <= oy and oy + height <= 600)
        controls = dict((n, c) for n, c in vars(dialog.children).items() if isinstance(c, type))
        controls.update(('card%d' % i, self.run_ui('qqtMakePetSaleCard', i)) for i in range(6))
        for page in range(11):
            self.state['page'] = page
            self.run_ui('qqtPetSaleRender')
            for name, widget in controls.items():
                x, y, w, h = widget.rect
                self.assertTrue(0 <= x and x + w <= width and 0 <= y and y + h <= height, name)
                self.assertGreaterEqual(widget.textsize, 16)
                self.assertEqual(widget.textEdgeType, -1)
                caption = self.text.get('UI.qqtPetSale.' + name, widget.caption)
                for line in caption.splitlines():
                    self.assertLessEqual(len(line.encode('gbk')) * widget.textsize / 2, w, (name, caption))
                if hasattr(widget, 'OnDraw'):
                    self.bars.clear()
                    widget.OnDraw()
                    bounds = (min(b[0] for b in self.bars), min(b[1] for b in self.bars),
                              max(b[0] + b[2] for b in self.bars), max(b[1] + b[3] for b in self.bars))
                    self.assertEqual(bounds, (ox + x, oy + y, ox + x + w, oy + y + h))
        self.state['page'] = 0
        self.choose()
        self.receive(self.quote(quantity=4294967295))
        for name in ('selected', 'quote', 'status'):
            widget = controls[name]
            for line in self.text['UI.qqtPetSale.' + name].splitlines():
                self.assertLessEqual(len(line.encode('gbk')) * widget.textsize / 2, widget.rect[2])

    def test_lobby_hooks_check_account_and_legacy_python_payload_stays_encodable(self):
        lobby = ROOT / 'scripts/feature-ui/uiSelRoom.py'
        # Native OnEnter is the Return key, not scene entry.
        for name in ('qqtPracticeLobbyInit',):
            node = next(n for n in ast.parse(lobby.read_text(encoding='utf-8')).body
                        if isinstance(n, ast.FunctionDef) and n.name == name)
            self.assertIn('qqtPetSaleSyncAccount', ast.get_source_segment(lobby.read_text(encoding='utf-8'), node))
        path = ROOT / 'scripts/patch-python23-feature-ui.py'
        spec = importlib.util.spec_from_file_location('feature_payload', path)
        helper = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(helper)
        for source in (SOURCE, lobby):
            payload = helper.payload_for(source)
            self.assertIn(b'QQT_FEATURE_UI_V1', payload)
            compile_payload_for_python3(payload, str(source))
        # Static syntax guard only. Retail Python23 and native UI are not run.
        disallowed = (ast.Set, ast.SetComp, ast.DictComp, ast.GeneratorExp,
                      ast.IfExp, ast.JoinedStr, ast.With, ast.AsyncFunctionDef, ast.NamedExpr)
        for node in ast.parse(SOURCE.read_text(encoding='utf-8')).body:
            if isinstance(node, (ast.FunctionDef, ast.ClassDef)) and 'PetSale' in node.name:
                self.assertFalse(any(isinstance(n, disallowed) for n in ast.walk(node)), node.name)

    def test_codex_has_one_explicit_sale_entry_and_registers_independent_dialog(self):
        source = SOURCE.read_text(encoding='utf-8')
        tree = ast.parse(source)
        codex = next(n for n in tree.body if isinstance(n, ast.ClassDef) and n.name == 'QQTPetCodexDialog')
        children = next(n for n in codex.body if isinstance(n, ast.ClassDef) and n.name == 'children')
        factory = [n for n in children.body if isinstance(n, ast.Assign)
                   and any(isinstance(t,ast.Name) and t.id=='sell' for t in n.targets)]
        if factory:
            entry=factory[0].value
            self.assertEqual(entry.func.id,'qqtPetCodexButtonControl')
            caption=entry.args[1].value
            click=entry.args[2]
        else:
            entry = next(n for n in children.body if isinstance(n, ast.ClassDef) and n.name == 'sell')
            caption = next(n.value.value for n in entry.body if isinstance(n, ast.Assign)
                           and any(isinstance(t, ast.Name) and t.id == 'caption' for t in n.targets))
            click = next(n for n in entry.body if isinstance(n, ast.FunctionDef) and n.name == 'OnClick')
        self.assertEqual(caption, '出售宠物卡')
        calls = [n.func.id for n in ast.walk(click) if isinstance(n, ast.Call) and isinstance(n.func, ast.Name)]
        self.assertEqual(calls, ['qqtOpenPetSale'])
        self.assertIn('UI.children.qqtPetSale = QQTPetSaleDialog', source)


if __name__ == '__main__':
    unittest.main()

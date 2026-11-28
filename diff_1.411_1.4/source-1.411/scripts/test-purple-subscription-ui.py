"""Purple Diamond must use the normal item detail, not a renewal dialog."""
from pathlib import Path
import builtins
import re
import sys

sys.modules['__builtin__'] = builtins

source = (Path(__file__).with_name('feature-ui') / 'purple_subscription_fragment.py').read_text(encoding='utf-8')

class Holder(object):
    pass

class Button(object):
    OnClick = None

class InventoryItem(object):
    def __init__(self, quantity):
        self.m_iNumOfItem = quantity

shop = Holder()
repair = Holder()
remove = Button()
repair.children = Holder()
repair.children.removeBtn = remove
repair.OnSelfShow = None
shop.children = Holder()
shop.children.repairDlg = repair
UI_children_shop = shop

state = {'id': '30124', 'qty': 1, 'sent': [], 'hidden': [], 'texts': {},
         'send_ok': 1, 'original_use': 0, 'original_ready': 0, 'original_draw': 0}

remove.OnClick = lambda this: state.__setitem__('original_use', state['original_use'] + 1)
remove.OnDraw = lambda: state.__setitem__('original_draw', state['original_draw'] + 1)

def get_text(path):
    if path.endswith('.ID'):
        return state['id']
    return state['texts'].get(path, '')

def show(path, value):
    state['hidden'].append((path, value))

def set_text(path, value):
    state['texts'][path] = value

def original_action_ready():
    state['original_ready'] += 1
    set_text('UI.shop.repairDlg.removeBtn', '删除')

repair.OnSelfShow = original_action_ready

def send(in_room, command, expected_account=None):
    state['sent'].append((in_room, command, expected_account))
    return state['send_ok']

def inventory_record(item_id):
    if state['qty'] <= 0:
        return None
    return InventoryItem(state['qty'])

ns = {
    '__name__': 'purple-card-test',
    'long': int,
    'GetLocalUin': lambda: '1000002',
    'Win_GetText': get_text,
    'Win_ShowWidget': show,
    'Win_SetText': set_text,
    'qqtSendFeatureCommand': send,
    'qqtInventoryRecord': inventory_record,
    'qqtInventoryActionReady': original_action_ready,
    'UI_children_shop': UI_children_shop,
}
exec(compile(source, 'purple_subscription_fragment.py', 'exec'), ns)

for forbidden in ('class QQTPurpleShopEntry', 'class QQTPurpleShopDialog',
                  'qqtPurpleEntry', 'qqtPurpleShop', 'qqtPurpleOpen', 'qqtPurpleClose'):
    assert forbidden not in source, 'retired renewal UI remains: ' + forbidden
assert 'qqtPurpleUseCard' in source and 'qqtPurpleUseOrDiscard' in source
assert 'qqtPurpleActionReady' in source

use = ns['qqtPurpleUseOrDiscard']
ready = ns['qqtPurpleActionReady']

use(None)
assert len(state['sent']) == 1
in_room, first_command, account = state['sent'][0]
assert in_room == 0 and account == 1000002
assert re.match(r'^/qqt purple use 30124 [0-9a-f]{32}$', first_command), first_command
assert state['hidden'][-1] == ('UI.shop.repairDlg', 0)
assert state['original_use'] == 0

# a04 native right-click sets ID then calls ui_setCapture (Show/Focus/Capture),
# which does not call OnSelfShow. Later native/original code may write 删除.
# The existing button draw callback must be the final caption authority.
state['id'] = '30124'
set_text('UI.shop.repairDlg.removeBtn', '删除')
remove.OnDraw()
assert state['texts']['UI.shop.repairDlg.removeBtn'] == '使用'
assert state['original_draw'] == 1

# The native global qqtInventoryActionReady name is wrapped too; it must win
# even when called after the dialog is already visible.
state['id'] = '30124'
set_text('UI.shop.repairDlg.removeBtn', '删除')
ns['qqtInventoryActionReady']()
assert state['texts']['UI.shop.repairDlg.removeBtn'] == '使用'

# OnSelfShow then a later native overwrite must still end as 使用 on draw.
state['id'] = '30124'
ready()
set_text('UI.shop.repairDlg.removeBtn', '删除')
remove.OnDraw()
assert state['texts']['UI.shop.repairDlg.removeBtn'] == '使用'

# Non-purple rows revert through the original action-ready callback.
state['id'] = '20043'
set_text('UI.shop.repairDlg.removeBtn', '使用')
remove.OnDraw()
assert state['texts']['UI.shop.repairDlg.removeBtn'] == '删除'

state['id'] = '30124'

# An unchanged inventory row means a lost response/retry: reuse the same token.
use(None)
assert len(state['sent']) == 2
assert state['sent'][1][1] == first_command, 'retry generated a new operation token'
assert state['hidden'][-1] == ('UI.shop.repairDlg', 0)

# A successful use changes the row; the next click is a new operation.
state['qty'] = 0
hidden_before = len(state['hidden'])
use(None)
assert len(state['sent']) == 2
assert len(state['hidden']) == hidden_before
assert '未发送' in state['texts']['UI.shop.repairDlg.time']

state['qty'] = 1
use(None)
assert len(state['sent']) == 3
second_command = state['sent'][2][1]
assert re.match(r'^/qqt purple use 30124 [0-9a-f]{32}$', second_command), second_command
assert second_command != first_command

state['id'] = '30125'
state['qty'] = 1
use(None)
assert re.match(r'^/qqt purple use 30125 [0-9a-f]{32}$', state['sent'][-1][1])
assert state['hidden'][-1] == ('UI.shop.repairDlg', 0)

state['id'] = '20043'
use(None)
assert state['original_use'] == 1
assert len(state['sent']) == 4

state['id'] = '30125'
state['qty'] = 1
state['send_ok'] = 0
hidden_before = len(state['hidden'])
use(None)
assert len(state['sent']) == 5
assert len(state['hidden']) == hidden_before
assert '未发送' in state['texts']['UI.shop.repairDlg.time']
assert state['original_use'] == 1

state['id'] = '30125'
ready()
assert state['texts']['UI.shop.repairDlg.removeBtn'] == '使用'
state['id'] = '20043'
ready()
assert state['original_ready'] >= 2

print('PASS: purple stock cards use the existing item-detail button; retries reuse one token; no renewal child/dialog remains')

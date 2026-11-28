# coding: utf-8
# Purple Diamond is an ordinary experience-card stock item: checkout grants a
# warehouse card and the existing item-use button starts/extends the timed
# identity. This fragment deliberately adds NO renewal entry and NO custom
# dialog. It only routes the two stock IDs through the already-reviewed
# feature-command transport used by VIP/experience cards.
#
# Python 2.3-compatible: no f-strings, annotations or nonstandard syntax.
import time as qqtPurpleClock
import __builtin__ as qqtPurpleBuiltins

qqtPurpleUseSeq = 0
qqtPurplePending = {}

def qqtPurpleRawCallback(callback):
    # Python 2.3 old-style class access returns an unbound method. Native
    # draw/show callbacks pass no self, and click passes the widget path as
    # the reviewed argument; keep the raw function before wrapping it.
    return getattr(callback, 'im_func', callback)

# Must match internal/server/persistence.Purple*StockItemID and the item
# registry patch. Keeping the IDs here avoids treating another card's click as
# a Purple Diamond purchase.
qqtPurpleStockItemIDs = (30124, 30125)

# The shared button draw resolves the final caption. Register the two stock
# cards there; the click below still sends the existing token command.
qqtPurpleCaptionRegistry = globals().get('qqtInventoryCaptionUseIDs')
if qqtPurpleCaptionRegistry is not None:
    for qqtPurpleCaptionItemID in qqtPurpleStockItemIDs:
        qqtPurpleCaptionRegistry[qqtPurpleCaptionItemID] = 1
qqtPurpleActionCaption = globals().get('qqtInventoryActionCaption')


def qqtPurpleInventoryCount(itemID):
    try:
        item = qqtInventoryRecord(itemID)
        if item is None:
            return 0
        return int(item.m_iNumOfItem)
    except Exception:
        return -1


def qqtPurpleUseCard(itemID):
    global qqtPurpleUseSeq
    try:
        uin = long(GetLocalUin())
        if uin <= 0 or uin > long('4294967295'):
            return 0
        quantity = qqtPurpleInventoryCount(itemID)
        pending = qqtPurplePending.get(itemID)
        if pending is not None:
            if pending['uin'] != uin:
                pending = None
            elif quantity >= 0 and quantity != pending['quantity']:
                # A refresh after the previous operation changed the row. The
                # old operation is no longer a retry; a new click is a new use.
                pending = None
        if quantity == 0:
            if itemID in qqtPurplePending:
                del qqtPurplePending[itemID]
            return 0
        if pending is None:
            qqtPurpleUseSeq = (qqtPurpleUseSeq + 1) % 4294967296
            token = '%016x%08x%08x' % (long(qqtPurpleClock.time() * 1000000), uin, qqtPurpleUseSeq)
            pending = {'uin': uin, 'token': token, 'quantity': quantity}
            qqtPurplePending[itemID] = pending
        command = '/qqt purple use %d %s' % (itemID, pending['token'])
        # Keep pending on a failed send so the user can retry the SAME
        # operation instead of manufacturing a new idempotency key.
        return qqtSendFeatureCommand(0, command, uin)
    except Exception:
        return 0


# The retail repair dialog is the existing warehouse item detail. Other
# features already reuse its remove/use button; only the two Purple Diamond
# stock IDs are intercepted here. No clickable rectangle exists when this
# dialog is closed because no shop child is injected.
qqtPurpleOriginalUseOrDiscard = qqtPurpleRawCallback(UI_children_shop.children.repairDlg.children.removeBtn.OnClick)


def qqtPurpleUseOrDiscard(this):
    value = Win_GetText('UI.shop.repairDlg.ID')
    if value.isdigit() and int(value) in qqtPurpleStockItemIDs:
        if qqtPurpleUseCard(int(value)):
            Win_ShowWidget('UI.shop.repairDlg', 0)
        else:
            Win_SetText('UI.shop.repairDlg.time', '请求未发送，请稍后重试；卡片未消耗。')
        return
    return qqtPurpleOriginalUseOrDiscard(this)


UI_children_shop.children.repairDlg.children.removeBtn.OnClick = qqtPurpleUseOrDiscard

qqtPurpleOriginalActionReady = qqtPurpleRawCallback(UI_children_shop.children.repairDlg.OnSelfShow)


def qqtPurpleActionReady():
    qqtPurpleOriginalActionReady()
    value = Win_GetText('UI.shop.repairDlg.ID')
    if value.isdigit() and int(value) in qqtPurpleStockItemIDs:
        Win_SetText('UI.shop.repairDlg.removeBtn', '使用')


UI_children_shop.children.repairDlg.OnSelfShow = qqtPurpleActionReady

# Native right-click fills repairDlg.ID and calls ui_setCapture, whose verified
# body only does Win_ShowWidget/SetFocus/SetCapture. It does not call
# OnSelfShow or the action-ready helper directly. Keep the native global name
# wrapped too, and enforce the final caption from the existing button draw
# callback after the ID is present; no new widget or click area is added.
qqtInventoryActionReady = qqtPurpleActionReady

qqtPurpleOriginalActionDraw = qqtPurpleRawCallback(UI_children_shop.children.repairDlg.children.removeBtn.OnDraw)


def qqtPurpleActionDraw():
    value = Win_GetText('UI.shop.repairDlg.ID')
    if value.isdigit() and int(value) in qqtPurpleStockItemIDs:
        if Win_GetText('UI.shop.repairDlg.removeBtn') != '使用':
            Win_SetText('UI.shop.repairDlg.removeBtn', '使用')
    elif Win_GetText('UI.shop.repairDlg.removeBtn') == '使用':
        # Common draw is the final authority. Revert only a genuinely stale
        # caption, so a real VIP/timed use row does not rerun expiry lookup.
        if qqtPurpleActionCaption is None or qqtPurpleActionCaption(value) != '使用':
            qqtPurpleOriginalActionReady()
    qqtPurpleOriginalActionDraw()


UI_children_shop.children.repairDlg.children.removeBtn.OnDraw = qqtPurpleActionDraw


# The retired /qqt purple buy path may still receive an old private record on a
# mixed client. Consume it silently; there is no renewal UI to update.
def qqtReceivePurpleSubscription(message):
    if message.startswith('QQT_PURPLE|'):
        return 1
    return 0


qqtPurpleBuiltins.qqtReceivePurpleSubscription = qqtReceivePurpleSubscription

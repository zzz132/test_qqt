# coding: utf-8
import time as qqtBlastTime
import __builtin__ as qqtBlastBuiltins

qqtBlastProducts = {34008: 1, 34009: 2}
qqtBlastTabPath = 'UI.shop.qqtBlastWaveEntry'
qqtBlastSlotPath = 'UI.shop.preview.qqtBlastWaveSlot'
qqtBlastArt = 'object/ui/blastwave/shop/'
qqtBlastDurations = (130, 130, 130, 130, 55, 65, 140, 110, 115, 130, 145, 1080)
qqtBlastFrames = {}
qqtBlastAccount = 0
qqtBlastRole = 0
qqtBlastReady = 0
qqtBlastSynced = 0
qqtBlastWorn = 0
qqtBlastOwned = 0
qqtBlastWearers = {}
qqtBlastPending = None
qqtBlastSaving = None
qqtBlastDeadline = 0
qqtBlastReadAt = 0
qqtBlastBadge = -1
qqtBlastPurchaseCheckAt = 0

def qqtBlastBuyCommodity(*args):
    global qqtBlastPurchaseCheckAt
    result = qqtBlastOriginalBuyCommodity(*args)
    if args[0] in qqtBlastProducts:
        # One read-only check per burst also covers a missing purchase push.
        # This is a sent request, not proof of ownership or a reason to rebuy.
        qqtBlastPurchaseCheckAt = qqtBlastTime.clock() + 2
    return result

def qqtBlastCommand(action):
    return qqtSendFeatureCommand(0, '/qqt blast-wave ' + action)

def qqtBlastShownWearer(itemID):
    wearer = qqtBlastWearers.get(itemID, 0)
    if qqtBlastSaving is not None:
        if itemID == qqtBlastSaving:
            return qqtBlastRole
        if wearer == qqtBlastRole:
            return 0
    return wearer

def qqtBlastRefreshWear(refreshInventory=0):
    global qqtBlastBadge
    item = qqtBlastWorn
    if qqtBlastSaving is not None:
        item = qqtBlastSaving
    color = qqtBlastProducts.get(item, 0)
    equipped = int(bool(color))
    if equipped != qqtBlastBadge:
        Win_SetImg(qqtBlastSlotPath, qqtBlastArt + (equipped and 'slot_worn.img' or 'slot_empty.img'))
        qqtBlastBadge = equipped
    native = globals().get('qqtBlastNative')
    if native is not None and hasattr(native, 'blast_wave_shop'):
        native.blast_wave_shop(color)
    if refreshInventory and myItemType == 3:
        ui_updateMyItems()

def qqtBlastResetRole(account, role):
    global qqtBlastAccount, qqtBlastRole, qqtBlastReady, qqtBlastSynced
    global qqtBlastPending, qqtBlastSaving, qqtBlastDeadline, qqtBlastReadAt, qqtBlastOwned, qqtBlastWorn
    global qqtBlastPurchaseCheckAt
    if account != qqtBlastAccount:
        qqtBlastReady = 0
        qqtBlastWearers.clear()
        qqtBlastPurchaseCheckAt = 0
    qqtBlastAccount, qqtBlastRole = account, role
    qqtBlastSynced = 0
    qqtBlastWorn = qqtBlastOwned = 0
    qqtBlastPending = qqtBlastSaving = None
    qqtBlastDeadline = qqtBlastReadAt = 0
    qqtBlastRefreshWear()

def qqtBlastEquipStatus(message):
    global qqtBlastOwned, qqtBlastWorn, qqtBlastSynced, qqtBlastSaving, qqtBlastDeadline
    fields = message.split('|')
    if len(fields) not in (7, 9) or Win_GetCurScreen() != 'shop':
        return
    # Role zero is an account snapshot sent after a committed purchase. Its
    # complete wearer map lets it survive a role change during that purchase.
    snapshot = len(fields) == 9 and fields[3] == '0' and fields[6] == 'ok'
    if fields[2] != str(GetLocalUin()) or qqtBlastAccount != GetLocalUin():
        return
    if shopPlayer_getRoleIdx() != qqtBlastRole or (not snapshot and fields[3] != str(qqtBlastRole)):
        return
    if not fields[4].isdigit() or not fields[5].isdigit():
        return
    previousOwned = qqtBlastOwned
    previousWearers = qqtBlastWearers.copy()
    if len(fields) == 9:
        for itemID, color in qqtBlastProducts.items():
            value = fields[6 + color]
            if not value.isdigit() or int(value) > 250:
                return
        for itemID, color in qqtBlastProducts.items():
            qqtBlastWearers[itemID] = int(fields[6 + color])
    else:
        for itemID in qqtBlastProducts:
            if qqtBlastWearers.get(itemID) == qqtBlastRole:
                del qqtBlastWearers[itemID]
        if int(fields[4]) in qqtBlastProducts:
            qqtBlastWearers[int(fields[4])] = qqtBlastRole
    qqtBlastOwned = int(fields[5])
    if snapshot:
        qqtBlastWorn = 0
        for itemID in qqtBlastProducts:
            if qqtBlastWearers.get(itemID) == qqtBlastRole:
                qqtBlastWorn = itemID
    else:
        qqtBlastWorn = int(fields[4])
    qqtBlastSynced = 1
    finished = not snapshot and qqtBlastSaving is not None and (qqtBlastSaving == qqtBlastWorn or fields[6] != 'ok')
    if finished:
        qqtBlastSaving = None
        qqtBlastDeadline = 0
    qqtBlastRefreshWear(snapshot or finished or previousOwned != qqtBlastOwned or previousWearers != qqtBlastWearers)
    if fields[6] != 'ok':
        ui_msgBox(2)
        Win_ShowMsgBox('未能装备爆炸波，请检查道具有效期。')

qqtBlastBuiltins.qqtBlastEquipStatus = qqtBlastEquipStatus

def qqtBlastCategory():
    return itemType == 3 and itemSubType == 6

def qqtBlastUpdateProducts():
    if not qqtBlastCategory() or Win_GetCurScreen() != 'shop':
        return
    qqtBlastFrames.clear()
    for index in range(12):
        name = 'UI.shop.ware%d' % (index + 1)
        shown = index < len(wareIDs) and wareIDs[index] in qqtBlastProducts
        Win_ShowWidget(name, shown)
        if shown:
            Win_ShowWidget(name + '.memberPic', 0)
            Win_SetText(name + '.memberPrice', '')
    qqtBlastAnimate(qqtBlastTime.clock())

def qqtBlastAnimate(now):
    if not qqtBlastCategory():
        return
    for index, item in enumerate(wareIDs):
        if item not in qqtBlastProducts:
            continue
        color = qqtBlastProducts[item]
        elapsed = (int(now * 1000) + (color - 1) * 580) % sum(qqtBlastDurations)
        for frame, duration in enumerate(qqtBlastDurations):
            if elapsed < duration:
                break
            elapsed -= duration
        if qqtBlastFrames.get(index) != (color, frame):
            Win_SetImg('UI.shop.ware%d.picture' % (index + 1), qqtBlastArt + 'wave%d_%02d.img' % (color, frame))
            qqtBlastFrames[index] = (color, frame)

def qqtBlastPump():
    global qqtBlastReady, qqtBlastReadAt, qqtBlastDeadline, qqtBlastSaving, qqtBlastNative
    global qqtBlastPurchaseCheckAt
    if Win_GetCurScreen() != 'shop':
        return
    now = qqtBlastTime.clock()
    qqtBlastAnimate(now)
    account, role = GetLocalUin(), shopPlayer_getRoleIdx()
    if account != qqtBlastAccount or role != qqtBlastRole:
        qqtBlastResetRole(account, role)
    drain = getattr(qqtBlastBuiltins, 'qqtDrainAdventureNotices', None)
    if drain:
        drain()
    if qqtBlastDeadline and now >= qqtBlastDeadline:
        qqtBlastSaving = None
        qqtBlastDeadline = 0
        qqtBlastReadAt = 0
        qqtBlastRefreshWear(1)
    purchaseCheck = qqtBlastPurchaseCheckAt and now >= qqtBlastPurchaseCheckAt
    if purchaseCheck:
        qqtBlastPurchaseCheckAt = 0
        qqtBlastReadAt = 0
    if account <= 0 or role <= 0 or now < qqtBlastReadAt:
        return
    qqtBlastReadAt = now + 2
    if not qqtBlastReady:
        try:
            import qqtfeatures
            qqtBlastNative = qqtfeatures
            if not qqtfeatures.blast_wave_ready():
                return
        except (ImportError, AttributeError):
            return
        qqtBlastReady = qqtBlastCommand('ready 1')
    if qqtBlastReady and qqtBlastCommand('status2 %d' % role):
        if qqtBlastSynced and qqtBlastSaving is None:
            qqtBlastReadAt = now + 15

def qqtBlastCountInventory(this, group):
    count = qqtBlastOriginalInventoryCount(this, group)
    if group != 3:
        return count
    items = ItemList.items
    present = dict([(item.ID, item) for item in items if item.ID in qqtBlastProducts])
    for itemID, color in qqtBlastProducts.items():
        item = present.get(itemID)
        if item is None:
            if not (qqtBlastOwned & (1 << (color - 1))):
                continue
            item = CNil()
            item.ID = itemID
            item.effectID = item.buyTime = 0
            item.hasClient = 1
            item.picName = 'res/uires/icon/blastwave/blastwave%d.img' % color
            items.append(item)
        if itemID in qqtBlastWearers or qqtBlastSaving == itemID:
            item.roleID = qqtBlastShownWearer(itemID)
            item.status = int(bool(item.roleID))
    return len(items)

def qqtBlastInventoryContext():
    # The retail item-row event is dispatched with no arguments and reads its
    # own widget path; keep that contract for the preserved handler too.
    this = Win_GetMyPath()
    value = Win_GetText(this + '.ID')
    if not (value and value.isdigit() and int(value) in qqtBlastProducts):
        qqtBlastOriginalInventoryContext()
def qqtBlastSelectInventory(this):
    global qqtBlastPending
    if this.startswith('UI.shop.item'):
        name = this
        value = Win_GetText(name + '.ID')
        if value and value.isdigit() and int(value) in qqtBlastProducts:
            qqtBlastPending = int(value)
            updateSelectedItems()
            Win_ShowWidget(name + '.frame', 1)
            PlaySound(soundUI, 1)
            return
    qqtBlastOriginalInventoryClick(this)

def qqtBlastSave(this):
    global qqtBlastPending, qqtBlastSaving, qqtBlastDeadline, qqtBlastReadAt
    if not qqtBlastReady or shopPlayer_getRoleIdx() != qqtBlastRole or GetLocalUin() != qqtBlastAccount:
        qqtBlastPump()
    qqtBlastOriginalSave(this)
    if qqtBlastPending is None or not qqtBlastReady or qqtBlastSaving is not None or qqtBlastRole <= 0:
        return
    item = qqtBlastPending
    if qqtBlastSynced and item == qqtBlastWorn:
        qqtBlastPending = None
        return
    if item == 0:
        action = 'remove2 %d' % qqtBlastRole
    else:
        action = 'equip2 %d %d' % (qqtBlastRole, item)
    if not qqtBlastCommand(action):
        return
    qqtBlastSaving = item
    qqtBlastPending = None
    now = qqtBlastTime.clock()
    qqtBlastDeadline = now + 6
    qqtBlastReadAt = now + 2
    qqtBlastRefreshWear(1)

def qqtBlastDefault(this):
    global qqtBlastPending
    qqtBlastOriginalDefault(this)
    qqtBlastPending = 0

def qqtBlastOpen(this):
    # The storefront is closed; inventory selection still uses its own handler.
    return

def qqtBlastChangeRole(this):
    qqtBlastOriginalRoleButtons[this](this)
    qqtBlastPump()
def qqtBlastSetCategory(group):
    qqtBlastOriginalSetCategory(group)
    Win_ShowWidget(qqtBlastTabPath, 0)

def qqtBlastNativeUpdateWares():
    qqtBlastOriginalUpdateWares()
    qqtBlastUpdateProducts()

def qqtBlastNativeHideWares():
    qqtBlastOriginalHideWares()
    qqtBlastUpdateProducts()

def qqtBlastShopShow():
    qqtBlastResetRole(0, 0)
    if qqtBlastOriginalShopShow:
        qqtBlastOriginalShopShow()
    Win_ShowWidget(qqtBlastTabPath, 0)

class QQTBlastEntry(UI_children_shop.children.subTab1):
    rect = (336, 44, 57, 25)
    groupstop = 5
    visible = 0
    caption = '爆炸波'
    OnClick = qqtBlastOpen

class QQTBlastSlot(TStatic):
    # Sibling of the native demo (layer 9999), below the avatar draw.
    initlayer = 998
    rect = (201, 29, 27, 28)
    bkimage = qqtBlastArt + 'slot_empty.img'
    OnDraw = qqtBlastPump

qqtBlastOriginalSetCategory = setItemType
qqtBlastOriginalBuyCommodity = BuyCommodity
BuyCommodity = qqtBlastBuyCommodity
setItemType = qqtBlastSetCategory
qqtBlastOriginalUpdateWares = ui_updateWares
ui_updateWares = qqtBlastNativeUpdateWares
qqtBlastOriginalHideWares = hideWareForFruitMachine
hideWareForFruitMachine = qqtBlastNativeHideWares
qqtBlastChildren = UI_children_shop.children
qqtBlastOriginalRoleButtons = {}
for qqtBlastName in ('charUpBtn','charDownBtn'):
    qqtBlastRoleButton = getattr(qqtBlastChildren, qqtBlastName)
    qqtBlastOriginalRoleButtons['UI.shop.' + qqtBlastName] = getattr(qqtBlastRoleButton.OnClick, 'im_func', qqtBlastRoleButton.OnClick)
    qqtBlastRoleButton.OnClick = qqtBlastChangeRole
qqtBlastOriginalInventoryCount = getattr(ItemList.getCnt, 'im_func', ItemList.getCnt)
ItemList.getCnt = qqtBlastCountInventory
qqtBlastOriginalInventoryContext = getattr(qqtBlastChildren.item1.OnRClick, 'im_func', qqtBlastChildren.item1.OnRClick)
qqtBlastOriginalInventoryClick = getattr(qqtBlastChildren.item1.OnClick, 'im_func', qqtBlastChildren.item1.OnClick)
for qqtBlastIndex in range(1, 16):
    qqtBlastItemWidget = getattr(qqtBlastChildren, 'item%d' % qqtBlastIndex)
    qqtBlastItemWidget.OnClick = qqtBlastSelectInventory
    qqtBlastItemWidget.OnRClick = qqtBlastInventoryContext
qqtBlastOriginalSave = getattr(qqtBlastChildren.saveEquip.OnClick, 'im_func', qqtBlastChildren.saveEquip.OnClick)
qqtBlastChildren.saveEquip.OnClick = qqtBlastSave
qqtBlastOriginalDefault = getattr(qqtBlastChildren.cancelEquip.OnClick, 'im_func', qqtBlastChildren.cancelEquip.OnClick)
qqtBlastChildren.cancelEquip.OnClick = qqtBlastDefault
qqtBlastOriginalShopShow = getattr(UI_children_shop, 'OnSelfShow', None)
qqtBlastOriginalShopShow = getattr(qqtBlastOriginalShopShow, 'im_func', qqtBlastOriginalShopShow)
UI_children_shop.OnSelfShow = qqtBlastShopShow
qqtBlastChildren.qqtBlastWaveEntry = QQTBlastEntry
qqtBlastChildren.preview.children.qqtBlastWaveSlot = QQTBlastSlot

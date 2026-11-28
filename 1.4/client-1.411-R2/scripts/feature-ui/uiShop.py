# coding: utf-8
# QQT_FEATURE_UI_V1
qqtDiscardItem = 0

qqtOriginalShopCharIconName = getCharIconName

def getCharIconName():
    if shopPlayer_getRoleIdx() == 200:
        return 'object/ui/shop/charIcon/xxm.img'
    return qqtOriginalShopCharIconName()

# The schema exposes ITEM_INFO.ItemID as a signed short to Python 2.3.
# Keep its wire bits and native ownership; normalize only the read view.
class QQTInventoryInfoView:
    def __init__(self, native):
        self.native = native
    def __getattr__(self, name):
        value = getattr(self.native, name)
        if name == 'm_nItemID':
            return value & 65535
        return value

qqtOriginalEnableItemInfo = GetEnableItemInfo
qqtOriginalEnableItemCnt = GetEnableItemCnt
qqtInventoryIDsReady = False

def qqtInventoryEnableItemInfo(itemType, index):
    item = qqtOriginalEnableItemInfo(itemType, index)
    if item.m_nItemID < 0:
        return QQTInventoryInfoView(item)
    return item

def qqtInventoryEnableItemCnt(itemType):
    global qqtInventoryIDsReady
    if not qqtInventoryIDsReady:
        try:
            native = __import__('qqtfeatures')
        except ImportError:
            native = None
        install = getattr(native, 'inventory_ids', None)
        if install and install():
            qqtInventoryIDsReady = True
            # The DLL may have built its category lists before it was patched.
            # Rebuild exclusively from the acknowledged Section inventory.
            UpdateMyItem()
    return qqtOriginalEnableItemCnt(itemType)

GetEnableItemInfo = qqtInventoryEnableItemInfo
GetEnableItemCnt = qqtInventoryEnableItemCnt

# Forge lists and post-forge refreshes expose the same signed ITEM_INFO field.
# Keep both native lists (forge / revert) and their authoritative record data.
qqtOriginalAvatarForgeItem = GetAvatarForgeItem
qqtOriginalItemInfoFromSec = GetItemInfoFromSec

def qqtInventoryAvatarForgeItem(itemType):
    groups = qqtOriginalAvatarForgeItem(itemType)
    return [[QQTInventoryInfoView(item) for item in group] for group in groups]

def qqtInventoryItemInfoFromSec(itemID):
    return QQTInventoryInfoView(qqtOriginalItemInfoFromSec(itemID))

GetAvatarForgeItem = qqtInventoryAvatarForgeItem
GetItemInfoFromSec = qqtInventoryItemInfoFromSec

# NOTIFY_PLAYER_ITEMADD updates absolute quantities, including zero. The
# original ItemList tests only whether icon artwork exists, so an exhausted
# row can remain visible. Filter from the acknowledged native inventory.
qqtOriginalItemGet = ItemList.__dict__['_ItemList__get']
def qqtInventoryItemGet(this, itemType, index):
    info = qqtOriginalItemGet(this, itemType, index)
    item = GetEnableItemInfo(itemType, index)
    if item.m_iNumOfItem <= 0 or item.m_iAvailPeriod == 0:
        info.hasClient = 0
    return info
ItemList._ItemList__get = qqtInventoryItemGet

# Match by ID in the same native list that supplies the visible inventory.
# A Section lookup alone returns zero both for missing and expired records.
def qqtInventoryRecord(itemID):
    for index in range(GetEnableItemCnt(myItemType)):
        item = GetEnableItemInfo(myItemType, index)
        if item.m_nItemID == itemID:
            return item
    return None

def qqtInventoryTermText(itemID):
    entry = itemList.get(itemID)
    if entry is None or entry[0] not in ('cap', 'fhadorn', 'bhadorn', 'thadorn',
        'hair', 'mask', 'eye', 'mouth', 'ear', 'cloth', 'cladorn', 'fpack', 'npack',
        'leg', 'foot', 'bomb', 'huanying', 'footprint', 'bg', 'frame', 'enter',
        'namecard', 'namecardbound'):
        return None
    item = qqtInventoryRecord(itemID)
    if item is None:
        return '更新中'
    period = item.m_iAvailPeriod & 4294967295
    if item.m_iNumOfItem <= 0 or period == 0:
        return '0     天'
    if period == 4294967295:
        return '永久'
    if GetItemLeaveCount(itemID) <= 0:
        return '更新中'
    return str(max(0, GetItemLeaveTime(itemID))) + '     天'

class QQTShopButton(TButton):
    bkcolor = (30, 60, 100, 255)
    drawcolor = (255, 255, 255, 255)

def qqtShopColor(r, g, b):
    return -16777216 + r * 65536 + g * 256 + b

def qqtShopPanel(x, y, width, height):
    sc_drawBar(x, y, width, height, qqtShopColor(8, 55, 91))
    sc_drawBar(x + 3, y + 3, width - 6, height - 6, qqtShopColor(34, 112, 154))
    sc_drawBar(x + 7, y + 42, width - 14, height - 50, qqtShopColor(23, 73, 109))

def qqtShopAction(x, y, width, height):
    sc_drawBar(x, y, width, height, qqtShopColor(8, 55, 91))
    sc_drawBar(x + 2, y + 2, width - 4, height - 4, qqtShopColor(58, 145, 183))

class QQTQuantityLabel(TLabel):
    rect = (35, 148, 110, 24)
    caption = '糖币购买份数：'
    drawcolor = (255, 255, 255, 255)
    textEdgeType = -1

class QQTBuyQuantity(TEdit):
    rect = (150, 148, 90, 24)
    caption = '1'
    maxchar = 9
    bkcolor = (55, 60, 70, 255)
    drawcolor = (255, 255, 255, 255)
    textEdgeType = -1

def qqtBuyWithQuantity(this):
    quantity = Win_GetText('UI.shop.buyDlg.qqtQuantity').strip()
    if not quantity.isdigit() or int(quantity) < 1 or int(quantity) > 65535:
        Win_SetText('UI.shop.buyDlg.qqtQuantity', '1')
        return
    Win_ShowWidget('UI.shop.buyDlg', 0)
    PlaySound(soundLeave, 1)
    # Sugar purchases reuse this otherwise-boolean wire field as a quantity.
    BuyCommodity(curBuyWareID, 2, 3, int(quantity))

def qqtResetBuyQuantity():
    Win_SetText('UI.shop.buyDlg.qqtQuantity', '1')

qqtInventoryVIPItemIDs = (30121, 30122, 30123)
qqtInventoryCardItemIDs = (4052, 4055, 4058, 4061, 4062)
# Purple Diamond registers its two stock IDs here after this module loads.
# This table only resolves the caption; its click keeps the token sender.
qqtInventoryCaptionUseIDs = {}

def qqtInventoryPetCard(itemID):
    entry = itemList.get(itemID)
    return entry is not None and entry[0] == 'petcard'

def qqtInventoryActionCaption(value):
    # O(1) lookup of the row the native dialog currently points at. Never
    # scan the inventory from a draw callback; expiry text keeps its timer.
    if not value.isdigit():
        return '删除'
    itemID = int(value)
    # Every registered pet card sells through the count-bound quote dialog.
    if qqtInventoryPetCard(itemID):
        return '出售'
    if itemID in qqtInventoryCaptionUseIDs:
        return '使用'
    if itemID in qqtInventoryVIPItemIDs or itemID in qqtInventoryCardItemIDs:
        return '使用'
    return '删除'

def qqtInventoryOpenPetSale(itemID):
    callback = getattr(UI.OnInit, 'im_func', UI.OnInit)
    namespace = getattr(callback, 'func_globals', getattr(callback, '__globals__', {}))
    handler = namespace.get('qqtOpenPetSaleForItem')
    if handler and handler(itemID):
        Win_ShowWidget('UI.shop.repairDlg', 0)
        return
    # A missing sale handler must never fall back to permanent deletion.
    Win_SetText('UI.shop.repairDlg.time', '暂不能出售，请重新进入大厅后重试。')

def qqtOpenDiscard(this):
    global qqtDiscardItem
    value = Win_GetText('UI.shop.repairDlg.ID')
    if not value.isdigit() or int(value) < 1:
        return
    if qqtInventoryPetCard(int(value)):
        qqtInventoryOpenPetSale(int(value))
        return
    qqtDiscardItem = int(value)
    name = Win_GetText('UI.shop.repairDlg.title')
    Win_SetText('UI.shop.qqtDiscard.title', '删除：' + name)
    Win_SetText('UI.shop.qqtDiscard.quantity', '1')
    Win_ShowWidget('UI.shop.repairDlg', 0)
    ui_setCapture('UI.shop.qqtDiscard')

# Read the live VIP entitlement from the acknowledged Section record. The
# paged myItemType rows only expose the visible page, so item 121 can be
# absent there while still active. ITEM_INFO carries m_iNumOfItem,
# m_dwBuyTime (Unix seconds) and m_iAvailPeriod (days; 0xffffffff is the
# permanent sentinel). The server converts durable seconds to those days so
# that buyTime + days * 86400 is the exact expiry second, and the native
# GetItemLeaveTime uses the same equation, so this pre-check mirrors an
# already-proven rule. Any missing/odd record defers to the server decision.
def qqtInventoryVIPTerm():
    try:
        item = GetItemInfoFromSec(121)
        if (item.m_nItemID & 65535) != 121 or item.m_iNumOfItem <= 0:
            return None
        period = item.m_iAvailPeriod & 4294967295
        if period == 0:
            return None
        if period == 4294967295:
            return '永久'
        if period > 3660:
            # This server grants 1/3/7-day VIP terms. A far larger value has
            # no proven day unit, so leave the decision to server validation.
            return None
        bought = item.m_dwBuyTime & 4294967295
        if bought == 0:
            # Untimed legacy grants are permanent in the shipped projection.
            return '永久'
        left = bought + period * 86400 - long(qqtInventoryClock.time())
        if left <= 0:
            return None
        return '剩%d天' % int((left + 86399) // 86400)
    except Exception:
        # Pre-check only: a missing getter or record must not block a usable
        # card; ActivateVIPCard stays the authority for activation and stock.
        return None

def qqtUseOrDiscard(this):
    value = Win_GetText('UI.shop.repairDlg.ID')
    if not value.isdigit() or int(value) < 1:
        return
    itemID = int(value)
    if itemID in (4237,4238):
        Win_ShowWidget('UI.shop.repairDlg', 0)
        qqtBubbleOpen(itemID)
        return
    # Pet cards always sell; a stale VIP/timed caption cannot redirect them.
    if qqtInventoryPetCard(itemID):
        qqtInventoryOpenPetSale(itemID)
        return
    if itemID in qqtInventoryVIPItemIDs:
        term = qqtInventoryVIPTerm()
        if term is not None:
            # A live VIP makes the server answer ErrVIPAlreadyActive without
            # consuming the stock card. Keep the detail open and name the term
            # so no dismissal can be read as this click activating anything.
            Win_SetText('UI.shop.repairDlg.time',
                        'VIP仍在生效：' + term + '，卡片未消耗')
            return
        if qqtSendFeatureCommand(0, '/qqt vip use ' + value):
            Win_ShowWidget('UI.shop.repairDlg', 0)
        else:
            # Keep the selected card and its use button available for retry.
            Win_SetText('UI.shop.repairDlg.time', '请求未发送，请稍后重试。')
        return
    if itemID in qqtInventoryCardItemIDs:
        Win_ShowWidget('UI.shop.repairDlg', 0)
        qqtSendFeatureCommand(0, '/qqt card use ' + value)
        return
    qqtOpenDiscard(this)

def qqtInventoryActionReady():
    value = Win_GetText('UI.shop.repairDlg.ID')
    caption = qqtInventoryActionCaption(value)
    if Win_GetText('UI.shop.repairDlg.removeBtn') != caption:
        Win_SetText('UI.shop.repairDlg.removeBtn', caption)
    if value.isdigit():
        text = qqtInventoryTermText(int(value))
        if text is not None:
            Win_SetText('UI.shop.repairDlg.time', text)


def qqtInventoryActionDraw():
    # Native right-click only writes repairDlg.ID and calls ui_setCapture
    # (Show/Focus/Capture), so the button draw is the final caption authority.
    # Read the row afresh each time: no cached selection, no inventory scan.
    value = Win_GetText('UI.shop.repairDlg.ID')
    caption = qqtInventoryActionCaption(value)
    if Win_GetText('UI.shop.repairDlg.removeBtn') != caption:
        Win_SetText('UI.shop.repairDlg.removeBtn', caption)
    # Match the native cyan button row in the dialog's logical coordinates.
    # Drawing and hit testing use this same child rect at every window scale.
    path = 'UI.shop.repairDlg.removeBtn'
    x, y = Win_GetX(path), Win_GetY(path)
    def rounded(x, y, w, h, color):
        sc_drawBar(x + 4, y, w - 8, h, qqtShopColor(*color))
        sc_drawBar(x + 1, y + 2, w - 2, h - 4, qqtShopColor(*color))
        sc_drawBar(x, y + 4, w, h - 8, qqtShopColor(*color))
    rounded(x, y, 63, 31, (22, 141, 184))
    rounded(x + 1, y + 1, 61, 29, (181, 249, 255))
    rounded(x + 2, y + 2, 59, 27, (37, 179, 221))
    for row in range(23):
        top, bottom = (160, 237, 250), (39, 172, 214)
        color = tuple([top[i] + (bottom[i] - top[i]) * row // 22 for i in range(3)])
        sc_drawBar(x + 4, y + 4 + row, 55, 1, qqtShopColor(*color))
    sc_drawBar(x + 7, y + 3, 49, 1, qqtShopColor(227, 255, 255))

class QQTDiscardDialog(TDlg):
    rect = (220, 190, 360, 220)
    visible = 0
    initlayer = 999999
    bkcolor = (30, 45, 65, 255)
    def OnDraw():
        qqtShopPanel(220, 190, 360, 220)
    def OnEscape():
        Win_ShowWidget('UI.shop.qqtDiscard', 0)
    class children:
        class title(TLabel):
            rect = (15, 15, 330, 35)
            drawcolor = (255, 255, 255, 255)
        class hint(title):
            rect = (15, 65, 330, 50)
            caption = '请输入删除数量。\n确认后物品将永久删除，无法恢复。'
        class quantity(QQTBuyQuantity):
            rect = (15, 120, 150, 26)
        class confirm(QQTShopButton):
            rect = (15, 175, 150, 26)
            caption = '确认永久删除'
            def OnDraw():
                qqtShopAction(235, 365, 150, 26)
            def OnClick(this):
                if qqtInventoryPetCard(qqtDiscardItem): return
                quantity = Win_GetText('UI.shop.qqtDiscard.quantity').strip()
                if not quantity.isdigit() or int(quantity) < 1:
                    return
                qqtSendFeatureCommand(0, '/qqt discard ' + str(qqtDiscardItem) + ' ' + quantity + ' confirm')
                Win_ShowWidget('UI.shop.qqtDiscard', 0)
        class close(confirm):
            rect = (195, 175, 150, 26)
            caption = '取消'
            def OnDraw():
                qqtShopAction(415, 365, 150, 26)
            def OnClick(this):
                Win_ShowWidget('UI.shop.qqtDiscard', 0)

UI_children_shop.children.buyDlg.children.qqtQuantityLabel = QQTQuantityLabel
UI_children_shop.children.buyDlg.children.qqtQuantity = QQTBuyQuantity
for qqtPriceLabel in ('price1', 'price2', 'price3'):
    getattr(UI_children_shop.children.buyDlg.children, qqtPriceLabel).drawcolor = (255, 255, 255, 255)
UI_children_shop.children.buyDlg.OnSelfShow = qqtResetBuyQuantity
# Reserve the last 32 pixels of the description area for the quantity field.
UI_children_shop.children.buyDlg.children.txt.rect = (35, 65, 250, 78)
# Native buy1Btn handles sugar currency when curMoneyType is TangB (PayType 3).
UI_children_shop.children.buyDlg.children.buy1Btn.OnClick = qqtBuyWithQuantity
UI_children_shop.children.repairDlg.children.removeBtn.visible = 1
UI_children_shop.children.repairDlg.children.removeBtn.rect = (169, 309, 63, 31)
UI_children_shop.children.repairDlg.children.removeBtn.caption = '删除'
UI_children_shop.children.repairDlg.children.removeBtn.bkimage = ''
UI_children_shop.children.repairDlg.children.removeBtn.bkcolor = (0, 0, 0, 0)
UI_children_shop.children.repairDlg.children.removeBtn.drawcolor = (0, 80, 136, 255)
UI_children_shop.children.repairDlg.children.removeBtn.textsize = 14
UI_children_shop.children.repairDlg.children.removeBtn.textstyle = dt_center | dt_vcenter
UI_children_shop.children.repairDlg.children.removeBtn.textEdgeType = 1
UI_children_shop.children.repairDlg.children.removeBtn.OnDraw = qqtInventoryActionDraw
UI_children_shop.children.repairDlg.children.removeBtn.OnClick = qqtUseOrDiscard
UI_children_shop.children.repairDlg.OnSelfShow = qqtInventoryActionReady
# Notifications may arrive after the result dialog. Refresh a visible detail
# without reopening the section; cap lookup work and skip unchanged text.
import time as qqtInventoryClock
qqtInventoryNextRefresh = 0
qqtOriginalInventoryDetailDraw = getattr(UI_children_shop.children.repairDlg, 'OnDraw', None)
qqtOriginalInventoryDetailDraw = getattr(qqtOriginalInventoryDetailDraw, 'im_func', qqtOriginalInventoryDetailDraw)

def qqtInventoryDetailDraw():
    global qqtInventoryNextRefresh
    if qqtOriginalInventoryDetailDraw:
        qqtOriginalInventoryDetailDraw()
    now = qqtInventoryClock.time()
    if now < qqtInventoryNextRefresh and qqtInventoryNextRefresh - now < 1:
        return
    qqtInventoryNextRefresh = now + 0.25
    value = Win_GetText('UI.shop.repairDlg.ID')
    if value.isdigit():
        text = qqtInventoryTermText(int(value))
        if text is not None and text != Win_GetText('UI.shop.repairDlg.time'):
            Win_SetText('UI.shop.repairDlg.time', text)

UI_children_shop.children.repairDlg.OnDraw = qqtInventoryDetailDraw
UI_children_shop.children.qqtDiscard = QQTDiscardDialog

# Keep the existing balance update callbacks, but render amounts with the
# same native text renderer as prices. Sprite digits still confuse 5 and 9
# on the player's raster path even after restoring the original atlas.
for qqtBalanceName in ('sugarMoney', 'shopTicket'):
    qqtBalanceWidget = getattr(UI_children_shop.children, qqtBalanceName)
    qqtBalanceWidget.type = 'LABEL'
    qqtBalanceWidget.bkimage = ''
    qqtBalanceWidget.textsize = 12
    qqtBalanceWidget.textstyle = dt_right | dt_vcenter
    qqtBalanceWidget.textEdgeType = -1
    qqtBalanceWidget.drawcolor = (255, 255, 255, 255)
# The previous right-aligned rect ended at x=809, outside the 800px viewport.
UI_children_shop.children.shopTicket.rect = (679, 8, 110, 13)

# Search the native catalog. Retain WareList's original artwork, currency and
# availability checks and the returned commodity IDs used by buy/donate.
qqtShopQuery = ''
qqtShopSearchCache = None
qqtShopSearchItems = []
qqtShopGroups = ((1, 4), (2, 5), (3, 5), (4, 5), (5, 3), (6, 1))
qqtShopOriginalWareCount = WareList.getCnt

def qqtShopSearchFold(value):
    if isinstance(value, unicode):
        return value.strip().lower()
    value = str(value).strip()
    result, index = '', 0
    while index < len(value):
        code = ord(value[index])
        # GBK trail bytes can be ASCII letters. Lowercase ASCII only outside
        # a multibyte character, so Chinese names remain byte-for-byte intact.
        if code >= 128 and index + 1 < len(value):
            result += value[index:index + 2]
            index += 2
        else:
            if 65 <= code <= 90:
                result += chr(code + 32)
            else:
                result += value[index]
            index += 1
    return result

def qqtShopSearchGetCount(this, type, subType):
    global qqtShopSearchCache, qqtShopSearchItems
    if not qqtShopQuery:
        Win_SetText('UI.shop.qqtSearch.status', '按名称或编号搜索全商城')
        count = qqtShopOriginalWareCount(this, type, subType)
        return count
    groups = []
    for group, count in qqtShopGroups:
        for sub in range(1, count + 1):
            groups.append((group, sub, fetchCommodityCnt(group, sub)))
    key = (qqtShopQuery, curMoneyType, isDispNotBuy, tuple(groups))
    if key != qqtShopSearchCache:
        matches, seen = [], {}
        for group, sub, count in groups:
            qqtShopOriginalWareCount(this, group, sub)
            for info in WareList.items:
                if info.ID not in seen and (qqtShopQuery in qqtShopSearchFold(info.name)
                                           or qqtShopQuery in str(info.ID)):
                    seen[info.ID] = 1
                    matches.append(info)
        qqtShopSearchItems = matches
        qqtShopSearchCache = key
    WareList.items = qqtShopSearchItems[:]
    if warePos[type][subType] >= len(WareList.items):
        warePos[type][subType] = 0
    if WareList.items:
        message = '全商城：%d件匹配商品' % len(WareList.items)
    else:
        message = '没有匹配商品，请换名称或编号'
    Win_SetText('UI.shop.qqtSearch.status', message)
    return len(WareList.items)

WareList.getCnt = qqtShopSearchGetCount
qqtShopOriginalUpdateAll = ui_updateAll

def qqtShopRefreshAll():
    global qqtShopSearchCache
    # Shop/catalog notifications can change prices without changing row counts.
    # Refresh them here, while ordinary page changes reuse the matching rows.
    qqtShopSearchCache = None
    return qqtShopOriginalUpdateAll()

ui_updateAll = qqtShopRefreshAll

def qqtShopResetSearch():
    global qqtShopQuery, qqtShopSearchCache, qqtShopSearchItems
    qqtShopQuery = ''
    qqtShopSearchCache = None
    qqtShopSearchItems = []
    Win_SetText('UI.shop.qqtSearch.query', '')
    for group in range(len(warePos)):
        for sub in range(len(warePos[group])):
            warePos[group][sub] = 0

def qqtShopApplySearch():
    global qqtShopQuery, qqtShopSearchCache
    query = qqtShopSearchFold(Win_GetText('UI.shop.qqtSearch.query'))
    # The retired recommendation page uses eight cards plus a fruit machine.
    # A full catalog result uses the ordinary twelve-card product layout.
    if query and itemType == 1 and itemSubType == 1:
        setItemType(2)
        Win_SetText('UI.shop.qqtSearch.query', query)
    qqtShopQuery = query
    qqtShopSearchCache = None
    warePos[itemType][itemSubType] = 0
    ui_updateWares()
    ui_updateWarePages()

def qqtShopClearSearch():
    qqtShopResetSearch()
    ui_updateWares()
    ui_updateWarePages()

qqtShopOriginalSubType = setItemSubType

def qqtShopSelectSubType(subType):
    qqtShopResetSearch()
    return qqtShopOriginalSubType(subType)

setItemSubType = qqtShopSelectSubType
qqtShopOriginalLRPosition = setLRPosition

def qqtShopSearchPosition():
    qqtShopOriginalLRPosition()
    y = 545
    if itemType == 1 and itemSubType == 1:
        y = 375
    Win_Move2Pos('UI.shop.qqtSearch', 16, y)

setLRPosition = qqtShopSearchPosition

class QQTShopSearch(TStatic):
    rect = (16, 545, 225, 51)
    initlayer = 100001
    bkcolor = (0, 0, 0, 0)
    class children:
        class query(TEdit):
            rect = (0, 0, 127, 27)
            captionrect = (4, 5, 119, 17)
            maxchar = 60
            bkcolor = (9, 75, 118, 255)
            drawcolor = (255, 255, 255, 255)
            textsize = 12
            textEdgeType = -1
            def OnEnter(): qqtShopApplySearch()
            def OnDraw():
                x, y = Win_GetX('UI.shop.qqtSearch.query'), Win_GetY('UI.shop.qqtSearch.query')
                sc_drawBar(x, y, 127, 1, qqtShopColor(151, 230, 249))
                sc_drawBar(x, y + 26, 127, 1, qqtShopColor(151, 230, 249))
        class search(QQTShopButton):
            rect = (132, 0, 44, 27)
            caption = '搜索'
            textsize = 12
            textstyle = dt_center | dt_vcenter
            def OnDraw():
                qqtShopAction(Win_GetX('UI.shop.qqtSearch.search'), Win_GetY('UI.shop.qqtSearch.search'), 44, 27)
            def OnClick(this): qqtShopApplySearch()
        class clear(search):
            rect = (181, 0, 44, 27)
            caption = '清空'
            def OnDraw():
                qqtShopAction(Win_GetX('UI.shop.qqtSearch.clear'), Win_GetY('UI.shop.qqtSearch.clear'), 44, 27)
            def OnClick(this): qqtShopClearSearch()
        class status(TLabel):
            rect = (0, 29, 225, 19)
            caption = '按名称或编号搜索全商城'
            drawcolor = (218, 245, 255, 255)
            textsize = 12
            textEdgeType = -1

UI_children_shop.children.qqtSearch = QQTShopSearch

# Original ItemList.__get selects salou.img and hasClient=0 for an absent
# itemList entry. Do not invent metadata or remove account inventory. A click
# can now report the exact unknown ID even when the native detail page cannot.
def qqtUnknownInventoryClick(original):
    def click(this):
        try:
            itemID = int(Win_GetText(this + '.ID'))
        except (ValueError, TypeError):
            return original(this)
        if itemID > 0 and not itemList.has_key(itemID):
            ui_msgBox(2)
            Win_ShowMsgBox('未识别道具 ID:%d\n客户端缺少名称和图标注册，请核对客户端版本。' % itemID,
                           '道具信息', 2, 'UI.SysMsgbox', 0)
            return
        return original(this)
    return click

for qqtUnknownSlot in range(1, 16):
    qqtUnknownWidget = getattr(UI_children_shop.children, 'item%d' % qqtUnknownSlot)
    qqtUnknownOriginalClick = qqtUnknownWidget.OnClick
    qqtUnknownOriginalClick = getattr(qqtUnknownOriginalClick, 'im_func', qqtUnknownOriginalClick)
    qqtUnknownWidget.OnClick = qqtUnknownInventoryClick(qqtUnknownOriginalClick)

# The retail forge declares six native groups but only four visible tabs.
# Mouth/eye equipment uses the existing face rules and result callbacks.
def qqtForgeSelectFace(this):
    global g_AvatarForgeCurrentType
    if 'face' not in g_AvatarTypeList:
        return
    # ui_InitForgeDlg recreates four per-category page offsets on opening.
    # Preserve those offsets and the page size while adding native groups.
    for pages in (g_AvatarForgePage, g_AvatarRevertPage):
        while len(pages[0]) < len(g_AvatarTypeList):
            pages[0].append(0)
    g_AvatarForgeCurrentType = g_AvatarTypeList.index('face')
    root = 'UI.shop.refineDlg.AvatarForgeDlg'
    for index in range(4):
        Win_SetCheck(root + '.forgeType%d' % index, 0)
    ui_showAvatar()
    PlaySound(soundUI, 1)

class QQTFaceForgeTab(QQTShopButton):
    rect = (259, 115, 57, 18)
    caption = '面饰'
    bkimage = ''
    textsize = 12
    textstyle = dt_center | dt_vcenter
    textEdgeType = -1
    def OnClick(this): qqtForgeSelectFace(this)
    def OnDraw():
        path = 'UI.shop.refineDlg.AvatarForgeDlg.qqtFaceForge'
        x, y = Win_GetX(path), Win_GetY(path)
        qqtShopAction(x, y, 57, 18)
        if (g_AvatarForgeCurrentType < len(g_AvatarTypeList) and
                g_AvatarTypeList[g_AvatarForgeCurrentType] == 'face'):
            sc_drawBar(x + 2, y + 16, 53, 2, qqtShopColor(255, 211, 73))

UI_children_shop.children.refineDlg.children.AvatarForgeDlg.children.qqtFaceForge = QQTFaceForgeTab

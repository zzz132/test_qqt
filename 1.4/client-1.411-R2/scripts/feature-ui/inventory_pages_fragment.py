# coding: utf-8
# The stock arrows scroll 15 slots. The server keeps the complete inventory
# and projects at most 500 records into the original native cache.
import time as qqtInventoryClock
import __builtin__ as qqtInventoryBuiltins

qqtInventoryState = {'account': 0, 'sequence': 0, 'needsLoad': 1}
qqtInventoryOriginalItems = ItemList.__dict__['getCnt']
qqtInventoryTabs = ('myFunction', 'myCostume', 'myEquip', 'mypet', 'myturplediamond')

def qqtInventoryReset(account):
    qqtInventoryRelease()
    qqtInventoryState.update({'account': account, 'category': myItemType, 'page': 0, 'pages': 1,
        'total': None, 'maximum': 1000, 'known': {}, 'empty': {}, 'limits': {},
        'job': None, 'locked': False, 'countToken': '', 'countDeadline': 0, 'countAt': 0, 'sendAt': 0,
        'needsLoad': 1, 'applying': False, 'pumpAt': 0, 'caption': None,
        'view': None, 'rows': [], 'paintRows': None, 'positions': {}, 'lastPage': {}})

def qqtInventoryAccount():
    account = long(GetLocalUin())
    if account != qqtInventoryState['account'] or 'total' not in qqtInventoryState:
        qqtInventoryReset(account)
    return account

def qqtInventoryItems(this, itemType):
    global itemCnt
    state = qqtInventoryState
    rows = state.get('paintRows')
    if rows is not None and itemType == myItemType:
        ItemList.items = rows
        itemCnt = len(rows)
        return itemCnt
    result = qqtInventoryOriginalItems(this, itemType)
    if itemType != myItemType or 'known' not in state or (state['job'] and not state['applying']):
        return result
    page = state['page']
    view = (itemType, page)
    state['known'][view] = [row.ID for row in ItemList.items]
    earlier = {}
    for (category, index), ids in state['known'].items():
        if category == itemType and index < page:
            for itemID in ids: earlier[itemID] = 1
    ItemList.items = [row for row in ItemList.items if row.ID not in earlier]
    state['rows'] = ItemList.items
    itemCnt = len(ItemList.items)
    if view != state['view'] and not state['applying']:
        itemPos[itemType] = min(state['positions'].get(view, 0), ((max(1, itemCnt)-1)//15)*15)
    state['view'], state['empty'][view] = view, not itemCnt
    if itemCnt: state['lastPage'][itemType] = page
    return itemCnt

def qqtInventoryPaint(callback, *args):
    global itemCnt
    state = qqtInventoryState
    rows = state['rows']
    itemCnt = len(rows)
    state['paintRows'] = rows
    try:
        return callback(*args)
    finally:
        state['paintRows'] = None

def qqtInventoryLock(locked):
    for index in range(1, 16):
        Win_EnableWidget('UI.shop.item%d' % index, not locked)
    for name in ('saveEquip', 'cancelEquip', 'myLeft', 'myRight') + qqtInventoryTabs:
        Win_EnableWidget('UI.shop.' + name, not locked)

def qqtInventoryRelease():
    state = qqtInventoryState
    if state.get('locked'):
        state['locked'] = False
        qqtInventoryLock(False)

def qqtInventoryRestore():
    # A rejected or timed-out page is abandoned without applying any page state.
    # Keep the stock shop usable by reusing the rows it already displays; only
    # repaint through the native refresh when our view does not describe them.
    state = qqtInventoryState
    if state['applying'] or state['category'] != myItemType: return
    if state['rows'] and state['view'] == (myItemType, state['page']): return
    ui_updateMyItems()

def qqtInventoryFail():
    state = qqtInventoryState
    state['job'] = None
    qqtInventoryRelease()
    qqtInventoryRestore()

def qqtInventoryRender():
    state = qqtInventoryState
    if state['total'] is None: text = '--/%d' % state['maximum']
    else: text = '%d/%d' % (state['total'], state['maximum'])
    if state['caption'] != text:
        Win_SetText('UI.shop.qqtInventoryCount', text)
        state['caption'] = text

def qqtInventoryToken():
    state = qqtInventoryState
    state['sequence'] = (state['sequence'] + 1) & 4294967295L
    return '%08x%08x' % (long(qqtInventoryClock.time() * 1000) & 4294967295L, state['sequence'])

def qqtInventoryModal():
    return Win_IsVisible('UI.shop.repairDlg') or Win_IsVisible('UI.shop.buyDlg') or Win_IsVisible('UI.shop.recycler')

def qqtInventoryQueue(page, direction, offset=0):
    state = qqtInventoryState
    state['job'] = {'target': page, 'direction': direction,
        'origin': (state['page'], offset), 'token': '', 'deadline': 0}
    qqtInventorySend()

def qqtInventoryCategoryPage():
    state = qqtInventoryState
    lastPage = state['lastPage'].get(myItemType)
    candidates = range(state['pages'])
    if lastPage in candidates:
        candidates.remove(lastPage)
        candidates.insert(0, lastPage)
    for page in candidates:
        if page != state['page'] and not state['empty'].get((myItemType, page)):
            return page
    return None

def qqtInventorySend():
    state = qqtInventoryState
    job = state['job']
    now = qqtInventoryClock.time()
    if job['token'] or now < state['sendAt'] or qqtInventoryModal(): return
    token = qqtInventoryToken()
    state['sendAt'] = now + 1.1
    action = 'page'
    if job['target'] > 255: action = 'flow'
    if qqtSendFeatureCommand(0, '/qqt inventory %s %d %s' % (action, job['target'], token), state['account']):
        state['countToken'], state['countDeadline'] = '', 0
        job['token'], job['deadline'] = token, now + 8
        state['locked'] = True
        qqtInventoryLock(True)

def qqtReceiveInventoryPage(message):
    if not message.startswith('QQT_INVENTORY|'): return 0
    account = qqtInventoryAccount()
    state = qqtInventoryState
    parts = message.split('|')
    if len(parts) != 8 or len(message) > 200 or parts[1] != str(account) or Win_GetCurScreen() != 'shop': return 1
    job = state['job']
    isCount = bool(state['countToken'] and parts[2] == state['countToken'])
    if not isCount and not (job and job['token'] and parts[2] == job['token']): return 1
    if parts[3] != 'ok':
        # Only the rejected page job is abandoned; a count receipt never owns
        # the page load lock and stale tokens were already filtered above.
        if isCount:
            state['countToken'], state['countDeadline'] = '', 0
            state['countAt'] = qqtInventoryClock.time() + 5
        else: qqtInventoryFail()
        return 1
    for value in parts[4:]:
        if not value.isdigit() or len(value) > 4: return 1
    page, pages, total, maximum = map(int, parts[4:])
    if maximum != 1000 or total > maximum or not 0 <= page < pages <= maximum: return 1
    previousTotal = state['total']
    state['total'], state['maximum'] = total, maximum
    state['countAt'] = qqtInventoryClock.time() + 5
    if isCount:
        state['countToken'], state['countDeadline'] = '', 0
        if total != previousTotal:
            state['known'], state['empty'], state['limits'] = {}, {}, {}
            state['needsLoad'] = 1
        qqtInventoryRender()
        return 1

    state['page'], state['pages'], state['needsLoad'] = page, pages, 0
    job['target'] = page
    if state['category'] != myItemType:
        # The left-hand shop categories can change the bag category as well.
        state['category'], state['limits'] = myItemType, {}
        job['direction'] = None
    direction = job['direction']
    state['applying'] = True
    try:
        UpdateMyItem()
        count = ItemList().getCnt(myItemType)
        if not count and direction is None and page == job['target']:
            nextPage = qqtInventoryCategoryPage()
            if nextPage is not None:
                job['target'], job['token'] = nextPage, ''
                return 1
        if not count and direction:
            nextPage = page + direction
            if 0 <= nextPage < pages and page == job['target']:
                job['target'], job['token'] = nextPage, ''
                return 1
            origin, offset = job['origin']
            state['limits'][direction] = min(origin, pages-1)
            if page != origin and origin < pages:
                job['target'], job['token'], job['direction'] = origin, '', 0
                return 1
        offset = 0
        if direction == -1 and count: offset = ((count-1)//15)*15
        if direction == 0 and page == job['origin'][0]: offset = job['origin'][1]
        if direction is None: offset = state['positions'].get(state['view'], 0)
        itemPos[myItemType] = min(offset, ((max(1, count)-1)//15)*15)
        state['positions'][state['view']] = itemPos[myItemType]
        qqtInventoryPaint(ui_updateMyItems)
    finally:
        state['applying'] = False
    state['job'] = None
    qqtInventoryRelease()
    qqtInventoryRender()
    return 1

def qqtInventoryTurn(this, direction):
    qqtInventoryAccount()
    state = qqtInventoryState
    if state['job'] or state['category'] != myItemType or qqtInventoryModal(): return
    step = itemPos[myItemType] + direction*15
    if 0 <= step < len(state['rows']):
        qqtInventoryPaint(qqtInventoryArrows[direction], this)
        state['positions'][state['view']] = itemPos[myItemType]
        return
    page = state['page']
    if 0 <= page + direction < state['pages'] and state['limits'].get(direction) != page:
        qqtInventoryQueue(page + direction, direction, itemPos[myItemType])

def qqtInventoryLeft(this): qqtInventoryTurn(this, -1)
def qqtInventoryRight(this): qqtInventoryTurn(this, 1)

def qqtInventoryPump():
    if Win_GetCurScreen() != 'shop' or qqtInventoryAccount() <= 0: return
    now = qqtInventoryClock.time()
    state = qqtInventoryState
    if now < state['pumpAt']: return
    state['pumpAt'] = now + 0.2
    if qqtInventoryModal(): return
    job = state['job']
    if job:
        if job['token'] and now >= job['deadline']:
            qqtInventoryFail()
            return
        qqtInventorySend()
        return
    categoryChanged = state['category'] != myItemType
    if categoryChanged: state['category'], state['limits'] = myItemType, {}
    if state['needsLoad']:
        state['needsLoad'] = 0
        qqtInventoryQueue(state['page'], None)
        return
    if categoryChanged:
        if state['view'] != (myItemType, state['page']): ui_updateMyItems()
        if not state['rows']:
            page = qqtInventoryCategoryPage()
            if page is not None:
                qqtInventoryQueue(page, None)
                return
    if state['countToken']:
        if now >= state['countDeadline']:
            state['countToken'], state['countDeadline'] = '', 0
            state['countAt'] = now + 5
        return
    if now >= state['countAt'] and now >= state['sendAt']:
        token = qqtInventoryToken()
        state['countAt'], state['sendAt'] = now + 5, now + 1.1
        if qqtSendFeatureCommand(0, '/qqt inventory count 0 ' + token, state['account']):
            state['countToken'] = token
            state['countDeadline'] = now + 8

class QQTInventoryCount(TLabel):
    rect = (650, 496, 64, 24)
    caption = '--/1000'
    textsize = 12
    textstyle = dt_center | dt_vcenter
    textEdgeType = -1
    drawcolor = (20, 70, 105, 255)
    def OnDraw(): qqtInventoryPump()

qqtInventoryOriginalShopShow = getattr(UI_children_shop, 'OnSelfShow', None)
qqtInventoryOriginalShopShow = getattr(qqtInventoryOriginalShopShow, 'im_func', qqtInventoryOriginalShopShow)
def qqtInventoryShopShow():
    if qqtInventoryOriginalShopShow: qqtInventoryOriginalShopShow()
    account = long(GetLocalUin())
    lastPages = {}
    if qqtInventoryState['account'] == account:
        lastPages = qqtInventoryState.get('lastPage', {}).copy()
    qqtInventoryReset(account)
    qqtInventoryState['lastPage'] = lastPages
    qqtInventoryState['page'] = lastPages.get(myItemType, 0)
    qqtInventoryRender()

ItemList.getCnt = qqtInventoryItems
qqtInventoryWidgets = UI_children_shop.children
qqtInventoryArrows = {-1: qqtInventoryWidgets.myLeft.__dict__['OnClick'],
    1: qqtInventoryWidgets.myRight.__dict__['OnClick']}
qqtInventoryWidgets.myLeft.OnClick = qqtInventoryLeft
qqtInventoryWidgets.myRight.OnClick = qqtInventoryRight
qqtInventoryWidgets.qqtInventoryCount = QQTInventoryCount
UI_children_shop.OnSelfShow = qqtInventoryShopShow
qqtInventoryBuiltins.qqtReceiveInventoryPage = qqtReceiveInventoryPage

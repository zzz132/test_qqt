# coding: utf-8
# Inventory card sales use count-bound server quotes. The older codex window
# keeps its one-card wire contract; a new client never downgrades a batch sale.
qqtPetInventoryDefaults = {'account': 0, 'open': 0, 'card': 0, 'count': 1,
    'phase': 'idle', 'token': '', 'price': 0, 'inventory': 0, 'expires': 0,
    'deadline': 0, 'retry': 0, 'message': ''}
qqtPetInventoryState = qqtPetInventoryDefaults.copy()
qqtPetInventorySeen = {}

def qqtPetInventorySync():
    account = 0
    try:
        account = long(GetLocalUin())
    except Exception:
        pass
    if account < 1 or account > long('4294967295'): account = 0
    if account == qqtPetInventoryState['account']: return 0
    qqtPetInventoryState.clear()
    qqtPetInventoryState.update(qqtPetInventoryDefaults)
    qqtPetInventoryState['account'] = account
    qqtPetInventorySeen.clear()
    Win_Timer('UI.qqtPetSaleQuantity', 0)
    Win_ShowWidget('UI.qqtPetSaleQuantity', 0)
    return 1

def qqtPetInventoryAllowed():
    return (qqtPetInventoryState['account'] > 0 and qqtPetSaleReady()
            and Win_GetCurScreen() in ('selRoom', 'shop'))

def qqtPetInventorySend(command):
    if qqtPetInventorySync() or not qqtPetInventoryAllowed(): return 0
    try:
        return bool(qqtSendFeatureCommand(0, command, qqtPetInventoryState['account']))
    except Exception:
        return 0

def qqtPetInventoryRender():
    state = qqtPetInventoryState
    if not state['open']: return
    row = qqtPetSaleCard(state['card'])
    if row is None: return
    path = 'UI.qqtPetSaleQuantity.'
    Win_SetText(path + 'selected', '%s（%s级宠物卡）' % (row[1], row[2]))
    quote = '单价：%d糖币；等待库存与数量报价。' % qqtPetSaleUnitPrice(row)
    if state['phase'] in ('quoted', 'selling'):
        quote = '单价%d × %d张 = %d糖币\n背包库存：%d张' % (state['price'], state['count'], state['price'] * state['count'], state['inventory'])
    Win_SetText(path + 'quote', quote)
    allowed = qqtPetInventoryAllowed()
    locked = state['phase'] in ('quoting', 'selling')
    message = state['message'] or '修改数量后先核对报价，再确认出售。'
    if not allowed: message = '请退出房间，返回大厅背包后重试出售。'
    Win_SetText(path + 'status', message)
    Win_EnableWidget(path + 'quantity', bool(allowed and not locked))
    Win_EnableWidget(path + 'maximum', bool(allowed and state['phase'] == 'quoted'))
    Win_EnableWidget(path + 'refresh', bool(allowed and not locked))
    caption = '确认出售%d张' % state['count']
    if state['phase'] == 'quoting': caption = '等待报价'
    if state['phase'] == 'selling': caption = '等待出售结果'
    if state['retry']: caption = '重试同一笔'
    Win_SetText(path + 'confirm', caption)
    Win_EnableWidget(path + 'confirm', bool(allowed and (state['phase'] == 'quoted' or (locked and state['retry']))))

def qqtPetInventoryReadCount():
    value = Win_GetText('UI.qqtPetSaleQuantity.quantity').strip()
    if not value or len(value) > 5: value = '0'
    for char in value:
        if char not in '0123456789': value = '0'; break
    count = long(value)
    if count < 1 or count > 99999:
        Win_SetText('UI.qqtPetSaleQuantity.status', '请输入1至99999的整数数量。')
        return 0
    return count

def qqtPetInventoryQuote():
    state = qqtPetInventoryState
    state.update({'phase': 'quoting', 'deadline': qqtPetCodexTime.time() + 10,
        'retry': 0, 'message': '正在核对库存、数量与总糖币…'})
    qqtPetInventoryRender()
    sent = qqtPetInventorySend('/qqt petsell quote-count %d %d' % (state['card'], state['count']))
    if not sent and not qqtPetInventorySync() and state['phase'] == 'quoting':
        state.update({'deadline': 0, 'retry': 1, 'message': '查询未确认，请重试；尚未出售。'})
        qqtPetInventoryRender()

def qqtPetInventoryRefresh():
    if qqtPetInventorySync(): return
    state = qqtPetInventoryState
    if not state['open'] or not qqtPetInventoryAllowed() or state['phase'] in ('quoting', 'selling'): return
    count = qqtPetInventoryReadCount()
    if not count: return
    if state['phase'] == 'quoted' and count == state['count'] and qqtPetCodexTime.time() < state['expires']: return
    state.update({'count': count, 'token': '', 'expires': 0})
    qqtPetInventoryQuote()

def qqtPetInventoryMaximum():
    state = qqtPetInventoryState
    if state['phase'] != 'quoted': return
    Win_SetText('UI.qqtPetSaleQuantity.quantity', str(min(state['inventory'], 99999)))
    qqtPetInventoryRefresh()

def qqtPetInventoryConfirm():
    if qqtPetInventorySync(): return
    state = qqtPetInventoryState
    if not state['open'] or not qqtPetInventoryAllowed(): return
    if state['phase'] == 'quoting':
        if state['retry']: qqtPetInventoryQuote()
        return
    if state['phase'] == 'quoted':
        count = qqtPetInventoryReadCount()
        if not count: return
        if count != state['count'] or qqtPetCodexTime.time() >= state['expires']:
            # A changed/expired quantity requires a fresh quote and another
            # explicit confirmation. This click cannot sell the old count.
            qqtPetInventoryRefresh()
            return
    elif state['phase'] != 'selling' or not state['retry']: return
    state.update({'phase': 'selling', 'retry': 0, 'deadline': qqtPetCodexTime.time() + 10,
        'message': '正在出售，请等待结果；重试仍是同一笔。'})
    qqtPetInventoryRender()
    sent = qqtPetInventorySend('/qqt petsell sell-count %d %d %s' % (state['card'], state['count'], state['token']))
    if not sent and not qqtPetInventorySync() and state['phase'] == 'selling':
        state.update({'deadline': 0, 'retry': 1, 'message': '结果未确认；请重试同一笔，不会重复扣卡。'})
        qqtPetInventoryRender()

def qqtPetInventoryReceive(payload):
    if qqtPetInventorySync(): return 0
    state = qqtPetInventoryState
    if state['phase'] not in ('quoting', 'selling') or len(payload) > 192: return 0
    parts = payload.split('|')
    if len(parts) not in (4, 7) or not qqtPetSaleNumber(parts[1]) or long(parts[1]) != state['card']: return 0
    if parts[0] == 'error':
        if len(parts) != 4: return 0
        token = '-'
        if state['phase'] == 'selling': token = state['token']
        if parts[2] != token: return 0
        messages = {'bad_request': '此服务端暂不支持按数量出售，请更新后重试。',
            'lobby_only': '仅大厅可出售，请先退出房间。', 'not_sellable': '此物品不能出售。',
            'missing': '库存不足，请重新核对出售数量。', 'quote_invalid': '报价已过期或不匹配，请重新核对。',
            'money_limit': '出售后糖币将超过上限，本次未成交。',
            'invalid_quantity': '数量无效，请输入1至99999且不超过库存。'}
        if parts[3] in messages:
            state.update({'phase': 'idle', 'token': '', 'deadline': 0, 'retry': 0, 'message': messages[parts[3]]})
        else:
            state.update({'deadline': 0, 'retry': 1, 'message': '结果未确认；请重试同一笔。'})
        qqtPetInventoryRender()
        return 1
    if len(parts) != 7 or not qqtPetSaleToken(parts[2]): return 0
    for value in parts[3:]:
        if not qqtPetSaleNumber(value): return 0
    price, inventory, finalValue, count = map(long, parts[3:])
    row = qqtPetSaleCard(state['card'])
    if row is None or price != qqtPetSaleUnitPrice(row) or count != state['count']: return 0
    if parts[0] == 'quote_count' and state['phase'] == 'quoting':
        if inventory < count or parts[2] in qqtPetInventorySeen: return 0
        qqtPetInventorySeen[parts[2]] = 1
        if not state['open'] or finalValue <= qqtPetCodexTime.time():
            state.update({'phase': 'idle', 'deadline': 0, 'retry': 0, 'message': '请重新核对库存和数量。'})
        else:
            state.update({'phase': 'quoted', 'token': parts[2], 'price': price, 'inventory': inventory,
                'expires': finalValue, 'deadline': 0, 'retry': 0, 'message': '请核对数量与总糖币，再确认出售。'})
    elif parts[0] == 'sold_count' and state['phase'] == 'selling' and parts[2] == state['token']:
        state.update({'phase': 'idle', 'token': '', 'deadline': 0, 'retry': 0, 'inventory': inventory,
            'message': '已出售%d张，获得%d糖币。\n剩余%d张，糖币余额%d。' % (count, price * count, inventory, finalValue)})
    else: return 0
    qqtPetInventoryRender()
    return 1

def qqtPetInventoryClose():
    state = qqtPetInventoryState
    state['open'] = 0
    if state['phase'] == 'quoted': state.update({'phase': 'idle', 'token': ''})
    Win_Timer('UI.qqtPetSaleQuantity', 0)
    Win_ShowWidget('UI.qqtPetSaleQuantity', 0)

def qqtPetInventoryPump():
    if qqtPetInventorySync(): return
    state = qqtPetInventoryState
    if not state['open']: return
    if Win_GetCurScreen() not in ('shop', 'selRoom', 'room'):
        qqtPetInventoryClose()
        return
    drain = globals().get('qqtDrainAdventureNotices')
    if drain: drain()
    now = qqtPetCodexTime.time()
    if state['deadline'] and now >= state['deadline']:
        state.update({'deadline': 0, 'retry': 1, 'message': '结果尚未确认；可重试同一笔。'})
    if state['phase'] == 'quoted' and now >= state['expires']:
        state.update({'phase': 'idle', 'token': '', 'message': '报价已过期，请重新核对数量。'})
    qqtPetInventoryRender()

def qqtPetInventoryTick(this):
    qqtPetInventoryPump()
    if qqtPetInventoryState['open']: Win_Timer('UI.qqtPetSaleQuantity', 250)

def qqtOpenPetSaleForItem(itemID):
    qqtPetInventorySync()
    state = qqtPetInventoryState
    if not qqtPetInventoryAllowed() or qqtPetSaleCard(itemID) is None: return 0
    if qqtPetSaleState['phase'] == 'selling': return 0
    if qqtPetSaleState['phase'] == 'quoting': qqtPetSaleClearSelection('')
    if state['phase'] != 'selling':
        state.update({'card': itemID, 'phase': 'idle', 'count': 1, 'token': '', 'message': ''})
        Win_SetText('UI.qqtPetSaleQuantity.quantity', '1')
    qqtClosePetSale()
    state['open'] = 1
    ui_setCapture('UI.qqtPetSaleQuantity')
    if state['phase'] == 'idle': qqtPetInventoryRefresh()
    qqtPetInventoryPump()
    if state['open']: Win_Timer('UI.qqtPetSaleQuantity', 250)
    return 1

qqtPetInventoryLegacyReceive = qqtUpdatePetSaleMessage
def qqtUpdatePetSaleMessage(payload):
    if qqtPetInventoryReceive(payload): return 1
    return qqtPetInventoryLegacyReceive(payload)

qqtPetInventoryLegacyOpen = qqtOpenPetSale
def qqtOpenPetSale():
    qqtPetInventorySync()
    if qqtPetInventoryState['phase'] in ('quoting', 'selling'):
        if Win_GetCurScreen() in ('selRoom', 'shop', 'room'):
            qqtPetInventoryState['open'] = 1
            ui_setCapture('UI.qqtPetSaleQuantity')
            qqtPetInventoryPump()
            Win_Timer('UI.qqtPetSaleQuantity', 250)
        return
    qqtPetInventoryClose()
    return qqtPetInventoryLegacyOpen()

class QQTPetSaleQuantityDialog(TDlg):
    rect = (150, 150, 500, 300)
    visible = 0
    initlayer = 999999
    darkBG = 0
    def OnDraw():
        qqtPetInventoryPump()
        qqtRoundBox(150, 150, 500, 300, qqtBlueColor(0, 69, 120))
        qqtRoundBox(153, 153, 494, 294, qqtBlueColor(0, 95, 148))
        qqtGlossBox(157, 157, 486, 32, 0)
    def OnEscape(): qqtPetInventoryClose()
    OnTimer = qqtPetInventoryTick
    class children:
        class title(TLabel, Static):
            rect = (20, 12, 460, 24)
            caption = '出售宠物卡'
            textsize = 16
            textEdgeType = -1
            drawflag = 32
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
        class selected(title):
            rect = (20, 42, 460, 24)
            caption = ''
        class prices(title):
            rect = (20, 70, 460, 24)
            caption = '单张：海豚4000；其余S 40000 / A 800 / B 800 / C 200 / D 100'
        class quote(title):
            rect = (20, 98, 460, 40)
            caption = ''
            textstyle = 0
        class quantityLabel(title):
            rect = (20, 146, 80, 28)
            caption = '出售数量'
        class quantity(TEdit):
            rect = (104, 146, 80, 28)
            caption = '1'
            maxchar = 5
            textsize = 16
            textEdgeType = -1
            bkcolor = (25, 63, 95, 255)
            drawcolor = (255, 255, 255, 255)
        class status(quote):
            rect = (20, 182, 460, 56)
        class maximum(TButton):
            rect = (196, 146, 84, 28)
            caption = '最大数量'
            textsize = 16
            textEdgeType = -1
            drawflag = 32
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            def OnDraw(): qqtGlossBox(346, 296, 84, 28, 0)
            def OnClick(this): qqtPetInventoryMaximum()
        class refresh(maximum):
            rect = (294, 146, 186, 28)
            caption = '核对数量与总价'
            def OnDraw(): qqtGlossBox(444, 296, 186, 28, 0)
            def OnClick(this): qqtPetInventoryRefresh()
        class confirm(maximum):
            rect = (20, 254, 220, 28)
            caption = '确认出售'
            def OnDraw(): qqtGlossBox(170, 404, 220, 28, 1)
            def OnClick(this): qqtPetInventoryConfirm()
        class close(maximum):
            rect = (360, 254, 120, 28)
            caption = '取消'
            def OnDraw(): qqtGlossBox(510, 404, 120, 28, 0)
            def OnClick(this): qqtPetInventoryClose()

UI.children.qqtPetSaleQuantity = QQTPetSaleQuantityDialog

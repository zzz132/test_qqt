# coding: utf-8
qqtPetFeedBatchPath = 'UI.qqtPetFeedBatch'
qqtPetFeedBatchView = None

def qqtPetFeedBatchClose(restore=1):
    global qqtPetFeedBatchView
    if qqtPetFeedBatchView is None: return
    qqtPetFeedBatchView = None
    Win_ShowWidget(qqtPetFeedBatchPath, 0)
    if restore and Win_IsVisible(uiPetPan): ui_setCapture(uiPetPan)

def qqtPetFeedBatchSend(view, verb):
    screen = Win_GetCurScreen()
    if screen not in ('room', 'selRoom') or long(GetLocalUin()) != view['uin']: return
    command = '/qqt room-pet-sync batch-%s %s' % (verb, view['token'])
    if verb != 'status':
        command += ' %d %d %d' % (view['room'], view['pet'], view['item'])
    if verb == 'use': command += ' %d' % view['quantity']
    view['deadline'] = qqtRoomPetTime.time() + 5
    qqtSendFeatureCommand(screen == 'room', command, view['uin'])

def qqtPetFeedBatchOpen(itemID, petID):
    global qqtPetFeedBatchView
    if not qqtRoomPetOperationReady(): return 0
    owner = long(GetLocalUin())
    operation = qqtRoomPetOperation()
    if operation is not None and not operation.get('batch'): return 1
    if operation is None:
        qqtRoomPetOperations['serial'] = (qqtRoomPetOperations['serial'] + 1) & long('4294967295')
        token = '%016x%08x%08x' % (long(qqtRoomPetTime.time() * 1000000), owner, qqtRoomPetOperations['serial'])
        operation = {'uin': owner, 'room': qqtRoomPetsContext()[0], 'pet': petID,
                     'item': itemID, 'token': token, 'phase': 'quote', 'batch': 1}
    qqtPetFeedBatchView = operation
    operation['drawn'] = None
    entry = itemList[operation['item']]
    path = qqtPetFeedBatchPath
    Win_SetImg(path + '.icon', 'res/uiRes/icon/food/food%d.img' % entry[1])
    Win_SetText(path + '.item', entry[2])
    pet = qqtPetDataGlobals['GetPetBaseInfo'](operation['pet'])
    name = '喂养宠物'
    if pet: name += '：' + pet.m_szPetName
    Win_SetText(path + '.pet', name)
    Win_SetText(path + '.quantity', str(operation.get('quantity', 1)))
    Win_ShowWidget(path, 1)
    ui_setCapture(path)
    if operation['phase'] == 'quote': qqtPetFeedBatchSend(operation, 'quote')
    qqtPetFeedBatchDraw()
    return 1

def qqtPetFeedBatchQuantity():
    text = Win_GetText(qqtPetFeedBatchPath + '.quantity').strip()
    if 0 < len(text) <= 4 and not text.strip('0123456789'): return int(text)
    return 0

def qqtPetFeedBatchDraw():
    view = qqtPetFeedBatchView
    if view is None: return
    if long(GetLocalUin()) != view['uin'] or not Win_IsVisible(uiPetPan):
        qqtPetFeedBatchClose(0)
        return
    drain = getattr(qqtPetBuiltins, 'qqtDrainAdventureNotices', None)
    if drain: drain()
    if qqtPetFeedBatchView is not view: return
    path = qqtPetFeedBatchPath
    count = qqtPetFeedBatchQuantity()
    phase = view['phase']
    timed = qqtRoomPetTime.time() >= view.get('deadline', 0)
    key = (count, phase, timed, view.get('maximum'), view.get('message'))
    if view.get('drawn') == key: return
    view['drawn'] = key
    maximum = view.get('maximum', 0)
    ready = phase == 'edit' and maximum > 0
    valid = ready and 1 <= count <= maximum
    Win_EnableWidget(path + '.quantity', ready)
    Win_EnableWidget(path + '.minus', valid and count > 1)
    Win_EnableWidget(path + '.plus', valid and count < maximum)
    Win_EnableWidget(path + '.maximum', ready)
    Win_EnableWidget(path + '.confirm', valid or phase in ('done', 'retry', 'refresh') or
                     phase in ('quote', 'waiting') and timed)
    if 'stock' in view: Win_SetText(path + '.stock', '持有 %d 份' % view['stock'])
    else: Win_SetText(path + '.stock', '')
    effect, status = '', view.get('message', '')
    if phase == 'quote':
        status = '正在读取背包和宠物状态…'
        if timed: status = '暂未收到报价，点确定重试。'
    elif phase == 'waiting':
        status = '正在喂养，请稍候…'
        if timed: status = '暂未确认，点确定查询结果。'
    elif phase == 'retry':
        status = '未查到回执，点确定重试本次喂养。'
    elif phase == 'refresh':
        status = '已喂养，点确定重新同步宠物与背包。'
    elif phase == 'edit':
        if maximum:
            status = '请输入 1 到 %d 份。' % maximum
            if valid: status = '可用 1 到 %d 份' % maximum
        else:
            status = '这只宠物已无法从该道具获得提升。'
            if not view['stock']: status = '背包道具不足。'
        if valid:
            exp, cap, stamina, mood, dx, ds, dm = view['values']
            parts = []
            if dx: parts.append('成长 +%d' % min(count * dx, max(0, cap-exp)))
            if ds: parts.append('体力 %d/1000' % min(1000, stamina+count*ds))
            if dm: parts.append('心情 %d/100' % min(100, mood+count*dm))
            effect = '    '.join(parts)
    Win_SetText(path + '.effect', effect)
    Win_SetText(path + '.status', status)

def qqtPetFeedBatchAdjust(delta):
    view = qqtPetFeedBatchView
    if view is None or view['phase'] != 'edit': return
    path = qqtPetFeedBatchPath + '.quantity'
    count = qqtPetFeedBatchQuantity() or 1
    if delta: count = min(view['maximum'], max(1, count + delta))
    else: count = view['maximum']
    Win_SetText(path, str(count))
    qqtPetFeedBatchDraw()

def qqtPetFeedBatchSubmit():
    view = qqtPetFeedBatchView
    if view is None: return
    phase = view['phase']
    if phase == 'done':
        qqtPetFeedBatchClose()
        return
    if phase == 'edit':
        count = qqtPetFeedBatchQuantity()
        if not 1 <= count <= view['maximum']: return
        if qqtPetItemGlobals['curPetId'] != view['pet'] or qqtRoomPetsContext()[0] != view['room']:
            qqtPetFeedBatchClose()
            return
        view['quantity'] = count
        qqtRoomPetOperations['pending'][view['uin']] = view
        qqtRoomPetsControls()
        verb = 'use'
    elif phase == 'retry':
        verb = 'use'
    elif phase == 'refresh' or phase == 'waiting' and qqtRoomPetTime.time() >= view['deadline']:
        verb = 'status'
    elif phase == 'quote' and qqtRoomPetTime.time() >= view['deadline']:
        verb = 'quote'
    else:
        return
    if verb != 'quote': view['phase'] = 'waiting'
    qqtPetFeedBatchSend(view, verb)
    qqtPetFeedBatchDraw()

def qqtReceivePetFeedBatch(fields):
    if len(fields) not in (11, 18): return
    owner = long(GetLocalUin())
    if fields[2] != str(owner): return
    token, kind, status = fields[3:6]
    if kind == 'quote': view = qqtPetFeedBatchView
    else: view = qqtRoomPetOperation()
    if view is None or not view.get('batch') or token != view['token']: return
    if kind == 'quote' and len(fields) == 18 and view['phase'] == 'quote':
        try: room, petID, itemID, stock, maximum = map(int, fields[6:11])
        except ValueError: return
        if (room, petID, itemID) != (view['room'], view['pet'], view['item']): return
        if status == 'ok':
            try: view['values'] = tuple(map(int, fields[11:18]))
            except ValueError: return
            view['phase'], view['stock'], view['maximum'] = 'edit', stock, maximum
        else:
            view['phase'], view['message'] = 'done', '当前无法喂养，请重新打开宠物背包。'
    elif kind == 'result' and len(fields) == 11:
        if status in ('unknown', 'refresh'):
            if status == 'unknown': view['phase'] = 'retry'
            else: view['phase'] = 'refresh'
        else:
            del qqtRoomPetOperations['pending'][owner]
            view['phase'] = 'done'
            if status == 'ok':
                if Win_IsVisible(uiPetPan):
                    qqtPetDataGlobals['UpdatePetInfo']()
                    qqtPetDataGlobals['UpdatePetItemUi']()
                view['message'] = '已喂养 %d 份。' % view['quantity']
            elif status == 'limit':
                view['message'] = '当前最多可用 %s 份，请重新选择。' % fields[10]
            elif status == 'conflict':
                view['message'] = '请求编号冲突，请重新打开宠物背包。'
            else:
                view['message'] = '喂养失败，未扣除道具。'
            qqtRoomPetsControls()
    if qqtPetFeedBatchView is view: view['drawn'] = None

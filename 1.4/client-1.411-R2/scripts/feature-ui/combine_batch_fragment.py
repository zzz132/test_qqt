# coding: utf-8
# QQT_COMBINE_BATCH_V1. Keep the retail recipe selector and 800x600 canvas.
import time as qqtCombineTime
try:
    import __builtin__ as qqtCombineBuiltins
except ImportError:
    import builtins as qqtCombineBuiltins
try:
    import qqtfeatures as qqtCombineNative
except ImportError:
    qqtCombineNative = None

if not hasattr(qqtCombineBuiltins, 'qqtCombineState'):
    qqtCombineBuiltins.qqtCombineState = {'serial': 0, 'pending': None}
qqtCombineState = qqtCombineBuiltins.qqtCombineState
qqtCombineDialog = 'UI.shop.qqtCombine'
qqtCombineSelection = None
qqtCombinePreviewText = None

def qqtCombineHint(text):
    Win_SetText(qqtCombineDialog + '.status', text)

def qqtCombineLockQuantity(locked):
    for name in ('quantity', 'minus', 'plus', 'maximum'):
        Win_EnableWidget(qqtCombineDialog + '.' + name, not locked)

def qqtCombinePending():
    pending = qqtCombineState['pending']
    if pending and pending['uin'] != long(GetLocalUin()):
        qqtCombineState['pending'] = None
        return None
    return pending

def qqtCombineQuantity():
    text = Win_GetText(qqtCombineDialog + '.quantity').strip()
    if not text or len(text) > 4 or text.strip('0123456789'):
        return 0
    count = int(text)
    if count < 1 or count > 1000:
        return 0
    return count

def qqtCombineReadSelection():
    if composeItemID <= 0:
        return None
    g_ComposeItemList.update()
    selected = None
    for index in range(composeItemCnt):
        item = g_ComposeItemList.at(index)
        if item and int(item.iPropID) == int(composeItemID):
            selected = item
            break
    if selected is None:
        return None
    g_ComposeMeterialList.update()
    materials = []
    maximum = min(1000, max(0, int(selected.iCanBeNum)))
    for index in range(defComposeMeterCnt):
        item = g_ComposeMeterialList.at(index)
        if item and item.iMaterialID > 0 and item.unNeedMatlNum > 0:
            materials.append((item.szMaterialName, long(item.unHadMatNum), long(item.unNeedMatlNum)))
            maximum = min(maximum, long(item.unHadMatNum) // long(item.unNeedMatlNum))
    if not materials:
        return None
    return {'product': int(composeItemID), 'name': selected.szPropName,
            'materials': materials, 'maximum': maximum}

def qqtCombinePreview():
    global qqtCombinePreviewText
    # Legacy EDIT has no text-changed callback. Invalidate only when its text
    # changes; inventory is read on opening/acknowledgement, never per frame.
    text = Win_GetText(qqtCombineDialog + '.quantity')
    if text == qqtCombinePreviewText or qqtCombineSelection is None:
        return
    qqtCombinePreviewText = text
    count = qqtCombineQuantity()
    rows = []
    for name, have, need in qqtCombineSelection['materials']:
        if count:
            rows.append('%s：需要 %d，持有 %d' % (name, need * count, have))
        else:
            rows.append('%s：每次 %d，持有 %d' % (name, need, have))
    Win_SetText(qqtCombineDialog + '.materials', '\n\n'.join(rows))
    if not qqtCombinePending():
        if not count:
            qqtCombineHint('请输入 1 至 1000 次。')
        elif count > qqtCombineSelection['maximum']:
            qqtCombineHint('材料不足或配方未学习，本批不会扣除材料。')
        else:
            qqtCombineHint('本批产出 %d 个；扣料与发放一并完成。' % count)

def qqtCombineOpen(this=None):
    global qqtCombineSelection, qqtCombinePreviewText
    pending = qqtCombinePending()
    selection = qqtCombineReadSelection()
    if pending:
        selection = pending['selection']
    if selection is None:
        Win_SetText(uiComposeDlg + '.composeInfo', '请先选择需要合成的物品', value_channel_itemtext)
        return
    qqtCombineSelection = selection
    qqtCombinePreviewText = None
    Win_SetText(qqtCombineDialog + '.title', '批量合成：' + selection['name'])
    count = 1
    if pending:
        count = pending['count']
    Win_SetText(qqtCombineDialog + '.quantity', str(count))
    Win_SetText(qqtCombineDialog + '.limit', '当前最多 %d 次 · 每批上限 1000 次' % selection['maximum'])
    qqtCombinePreview()
    if pending:
        qqtCombineHint('上批结果尚未确认，查询/重试使用同一回执，不重复扣料。')
    Win_SetText(qqtCombineDialog + '.start', '开始合成')
    if pending:
        Win_SetText(qqtCombineDialog + '.start', '查询/重试')
    qqtCombineLockQuantity(pending is not None)
    ui_setCapture(qqtCombineDialog)
    Win_SetFocus(qqtCombineDialog + '.quantity')

def qqtCombineAdjust(delta):
    if qqtCombinePending():
        return
    count = qqtCombineQuantity() or 1
    count = max(1, min(1000, count + delta))
    Win_SetText(qqtCombineDialog + '.quantity', str(count))
    qqtCombinePreview()

def qqtCombineMaximum(this=None):
    if qqtCombinePending() or qqtCombineSelection is None:
        return
    Win_SetText(qqtCombineDialog + '.quantity', str(max(1, qqtCombineSelection['maximum'])))
    qqtCombinePreview()

def qqtCombineStart(this=None):
    global qqtCombineSelection, qqtCombinePreviewText
    pending = qqtCombinePending()
    if pending and qqtCombineTime.time() < pending['deadline']:
        return
    if qqtCombineNative is None or not hasattr(qqtCombineNative, 'combine_batch_ready') or not qqtCombineNative.combine_batch_ready():
        qqtCombineHint('请更新批量合成客户端组件后重试。原单次合成仍可使用。')
        return
    if not pending:
        # Opening a modal dialog freezes its preview. Single crafting or an
        # inventory notification may have changed the native list since then.
        # Refresh only on the explicit submit, never for every drawing frame.
        selection = qqtCombineReadSelection()
        if (qqtCombineSelection is None or selection is None or
                selection['product'] != qqtCombineSelection['product']):
            qqtCombineHint('配方已变化，请关闭后重新选择。')
            return
        qqtCombineSelection = selection
        qqtCombinePreviewText = None
        qqtCombinePreview()
        Win_SetText(qqtCombineDialog + '.limit', '当前最多 %d 次 · 每批上限 1000 次' % selection['maximum'])
        count = qqtCombineQuantity()
        if not count or qqtCombineSelection is None or count > qqtCombineSelection['maximum']:
            qqtCombineHint('请检查合成次数、材料和已学习的配方。')
            return
        uin = long(GetLocalUin())
        if uin < 1 or uin > long('4294967295'):
            return
        qqtCombineState['serial'] = (qqtCombineState['serial'] + 1) % 4294967296
        # Unique operation identity, not an authentication secret. Authorization
        # always comes from the server-bound account. Retain it on retry.
        token = '%016x%08x%08x' % (long(qqtCombineTime.time() * 1000000), uin, qqtCombineState['serial'])
        pending = {'uin': uin, 'token': token, 'product': qqtCombineSelection['product'],
                   'count': count, 'selection': qqtCombineSelection, 'deadline': 0}
        qqtCombineState['pending'] = pending
    pending['deadline'] = qqtCombineTime.time() + 15
    pending['timeout_shown'] = 0
    qqtCombineLockQuantity(1)
    qqtCombineHint('正在合成 %d 个，请等待服务器确认…' % pending['count'])
    Win_SetText(qqtCombineDialog + '.start', '等待确认')
    Win_Timer(qqtCombineDialog + '.timer', 250)
    # Use the scoped control sender and keep the pending account on retries.
    try:
        command = '/qqt combine %d %d %s' % (pending['product'], pending['count'], pending['token'])
        if not qqtSendFeatureCommand(0, command, pending['uin']):
            raise RuntimeError('feature command was not accepted')
    except Exception:
        pending['deadline'] = 0
        pending['timeout_shown'] = 1
        qqtCombineHint('连接中断；恢复后点查询/重试，请勿重复新建合成。')
        Win_SetText(qqtCombineDialog + '.start', '查询/重试')

def qqtReceiveCombineBatch(message):
    global qqtCombineSelection, qqtCombinePreviewText
    if not message.startswith('QQT_COMBINE|'):
        return 0
    parts = message.split('|')
    pending = qqtCombinePending()
    if len(parts) != 6 or not pending:
        return 1
    if parts[1] != str(pending['uin']) or parts[2] != pending['token'] or parts[4] != str(pending['product']) or parts[5] != str(pending['count']):
        return 1
    status = parts[3]
    if status == 'unknown':
        pending['deadline'] = 0
        pending['timeout_shown'] = 1
        qqtCombineHint('结果尚未确认，请点查询/重试；不会重复扣料。')
        Win_SetText(qqtCombineDialog + '.start', '查询/重试')
        return 1
    reasons = {'materials': '材料不足，本批未合成。', 'book': '请先学习对应的合成书。',
               'full': '背包或成品数量已满，本批未合成。', 'invalid': '合成请求无效，请重新进入小区核对背包。',
               'in_game': '对局中不能合成。'}
    if status != 'ok' and status not in reasons:
        return 1
    qqtCombineState['pending'] = None
    qqtCombineLockQuantity(0)
    Win_Timer(qqtCombineDialog + '.timer', 0)
    Win_SetText(qqtCombineDialog + '.start', '开始合成')
    message = reasons.get(status, '合成成功：%s ×%d' % (pending['selection']['name'], pending['count']))
    if composeItemID == pending['product']:
        result = 1
        if status == 'ok':
            result = 0
        ui_ReceiveComResult(result, message)
        qqtCombineSelection = qqtCombineReadSelection()
        qqtCombinePreviewText = None
        qqtCombinePreview()
        if qqtCombineSelection:
            Win_SetText(qqtCombineDialog + '.limit', '当前最多 %d 次 · 每批上限 1000 次' % qqtCombineSelection['maximum'])
    qqtCombineHint(message)
    return 1

qqtCombineBuiltins.qqtReceiveCombineBatch = qqtReceiveCombineBatch

def qqtCombinePump():
    if not qqtCombinePending():
        return
    drain = getattr(qqtCombineBuiltins, 'qqtDrainAdventureNotices', None)
    if drain:
        drain()
    pending = qqtCombinePending()
    if pending:
        if qqtCombineTime.time() >= pending['deadline'] and not pending.get('timeout_shown', 0):
            pending['timeout_shown'] = 1
            qqtCombineHint('等待超时，请点查询/重试。旧版服务端不支持批量合成。')
            Win_SetText(qqtCombineDialog + '.start', '查询/重试')

def qqtCombineTick(this):
    qqtCombinePump()
    interval = 0
    if qqtCombinePending():
        interval = 250
    Win_Timer(this, interval)

def qqtCombineClose(this=None):
    Win_ShowWidget(qqtCombineDialog, 0)

class QQTCombineDialog(TDlg):
    rect = (175, 100, 450, 360)
    visible = 0
    initlayer = 999999
    bkcolor = (20, 65, 95, 255)
    OnEscape = qqtCombineClose
    def OnDraw():
        qqtShopPanel(Win_GetX(qqtCombineDialog), Win_GetY(qqtCombineDialog), 450, 360)
        # Modal capture can suspend the main screen's draw callbacks; native
        # hidden-widget timers must not be the only way to consume a receipt.
        qqtCombinePump()
    class children:
        class title(TLabel):
            rect = (18, 13, 414, 24)
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
        class label(title):
            rect = (20, 55, 70, 24)
            caption = '合成次数'
        class quantity(TEdit):
            rect = (92, 52, 88, 28)
            captionrect = (5, 5, 78, 18)
            caption = '1'
            maxchar = 4
            textEdgeType = -1
            bkcolor = (9, 55, 81, 255)
            drawcolor = (255, 255, 255, 255)
            OnEnter = qqtCombineStart
            OnDraw = qqtCombinePreview
        class minus(QQTShopButton):
            rect = (190, 52, 38, 28)
            caption = '-'
            def OnClick(this): qqtCombineAdjust(-1)
        class plus(minus):
            rect = (236, 52, 38, 28)
            caption = '+'
            def OnClick(this): qqtCombineAdjust(1)
        class maximum(minus):
            rect = (286, 52, 124, 28)
            caption = '最大数量'
            OnClick = qqtCombineMaximum
        class limit(title):
            rect = (20, 91, 410, 22)
        class materials(title):
            rect = (20, 124, 410, 108)
        class status(title):
            rect = (20, 241, 410, 44)
        class start(QQTShopButton):
            rect = (82, 304, 128, 32)
            caption = '开始合成'
            OnClick = qqtCombineStart
        class close(start):
            rect = (240, 304, 128, 32)
            caption = '关闭'
            OnClick = qqtCombineClose
        class timer(TStatic):
            rect = (0, 0, 1, 1)
            visible = 0
            OnTimer = qqtCombineTick

class QQTCombineOpenButton(QQTShopButton):
    rect = (280, 533, 116, 30)
    caption = '批量合成'
    OnClick = qqtCombineOpen

UI_children_shop.children.qqtCombine = QQTCombineDialog
qqtComposeChildren = UI_children_shop.children.refineDlg.children.composeDlg.children
qqtComposeChildren.qqtBatch = QQTCombineOpenButton
qqtCombineOriginalSingle = getattr(qqtComposeChildren.composeBtn, 'qqtCombineOriginalSingle', qqtComposeChildren.composeBtn.OnClick)
qqtCombineOriginalSingle = getattr(qqtCombineOriginalSingle, 'im_func', qqtCombineOriginalSingle)
qqtComposeChildren.composeBtn.qqtCombineOriginalSingle = qqtCombineOriginalSingle

def qqtCombineSingle(this):
    if qqtCombinePending():
        return qqtCombineOpen()
    return qqtCombineOriginalSingle(this)

qqtComposeChildren.composeBtn.OnClick = qqtCombineSingle

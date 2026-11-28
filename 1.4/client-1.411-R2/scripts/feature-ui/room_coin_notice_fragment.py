# coding: utf-8
# QQT_ROOM_COIN_NOTICE_V1
# Authenticated native notice queue only. No socket, chat callback or input lease.
import time as qqtRoomCoinTime
try:
    import __builtin__ as qqtRoomCoinBuiltins
except ImportError:
    import builtins as qqtRoomCoinBuiltins

qqtRoomCoinPath = 'UI.qqtRoomCoinNotice'
if not hasattr(qqtRoomCoinBuiltins, 'qqtRoomCoinState'):
    qqtRoomCoinBuiltins.qqtRoomCoinState = {'account': 0, 'room': 0, 'screen': '',
        'round': 0, 'wire': 0, 'active': None, 'seen': [], 'deadline': 0}
qqtRoomCoinState = qqtRoomCoinBuiltins.qqtRoomCoinState
qqtRoomCoinAuthenticated = 0


def qqtRoomCoinRoom():
    # uiRoom has its own namespace. This is the same verified native room-ID
    # source used by friend tracking; a uiMain roomID alone can be stale.
    try:
        callback = UI.children.room.children.leave.OnClick
        callback = getattr(callback, 'im_func', callback)
        callback = getattr(callback, 'qqtRoomCoinOriginal', callback)
        callback = getattr(callback, 'im_func', callback)
        namespace = getattr(callback, 'func_globals', getattr(callback, '__globals__', {}))
        return long(namespace.get('roomID', 0) or 0)
    except (AttributeError, TypeError, ValueError, OverflowError):
        return 0


def qqtRoomCoinHide():
    state = qqtRoomCoinState
    if state['active']:
        state['active'] = None
        state['deadline'] = 0
        Win_Timer(qqtRoomCoinPath+'.timer', 0)
        Win_ShowWidget(qqtRoomCoinPath, 0)


def qqtRoomCoinSync():
    # Called by an actual receipt or by the timer only while visible. No
    # OnDraw, additional drain, native status API or network call is added.
    state = qqtRoomCoinState
    account, screen = long(GetLocalUin()), Win_GetCurScreen()
    room = 0
    if screen in ('room', 'game'): room = qqtRoomCoinRoom()
    if account != state['account'] or room != state['room']:
        qqtRoomCoinHide()
        state['seen'], state['round'], state['roundGame'] = [], 0, 0
    state['account'], state['room'], state['screen'] = account, room, screen
    if not account or not room or screen not in ('room', 'game'):
        qqtRoomCoinHide()
    if state['active'] and qqtRoomCoinTime.clock() >= state['deadline']:
        qqtRoomCoinHide()


def qqtRoomCoinTick(this):
    if qqtRoomCoinState['active']:
        qqtRoomCoinSync()
        if qqtRoomCoinState['active']: Win_Timer(qqtRoomCoinPath+'.timer', 125)


def qqtRoomCoinWrapLife(original, kind):
    def callback(*args):
        # Hide before the native screen rebuild. Return to the same room
        # intentionally preserves the receipt through its original OnInit.
        if kind != 'room': qqtRoomCoinHide()
        result = None
        if original: result = original(*args)
        qqtRoomCoinInstallLife()
        qqtRoomCoinSync()
        if kind == 'game':
            qqtRoomCoinState['round'] += 1
            qqtRoomCoinState['roundGame'] = 0
        elif kind not in ('room', 'main'):
            qqtRoomCoinState['round'] = 0
            qqtRoomCoinState['roundGame'] = 0
        return result
    callback.qqtRoomCoinLife = 1
    callback.qqtRoomCoinOriginal = original
    return callback


def qqtRoomCoinCallback(owner, name):
    # Python 2.3 getattr follows old-style class inheritance, unlike __dict__.
    # Native UI callbacks are plain functions (not Python bound methods).
    callback = getattr(owner, name, None)
    return getattr(callback, 'im_func', callback)


def qqtRoomCoinInstallLife():
    for kind in ('game', 'room', 'login', 'selSect', 'selRoom'):
        screen = getattr(UI.children, kind, None)
        if screen is None: continue
        original = qqtRoomCoinCallback(screen, 'OnInit')
        if not getattr(original, 'qqtRoomCoinLife', 0):
            screen.OnInit = qqtRoomCoinWrapLife(original, kind)
    original = qqtRoomCoinCallback(UI, 'OnInit')
    if not getattr(original, 'qqtRoomCoinLife', 0):
        UI.OnInit = qqtRoomCoinWrapLife(original, 'main')
    try:
        leave = UI.children.room.children.leave
        original = qqtRoomCoinCallback(leave, 'OnClick')
        if not getattr(original, 'qqtRoomCoinLife', 0):
            leave.OnClick = qqtRoomCoinWrapLife(original, 'leave')
    except AttributeError:
        pass


def qqtRoomCoinNumber(value, maximum):
    if not value or len(value) > 10 or value.strip('0123456789'): raise ValueError('number')
    number = long(value)
    if number > maximum: raise ValueError('number bound')
    return number


def qqtRoomCoinName(value):
    if not value or len(value) > 40 or len(value) % 2 or value.strip('0123456789abcdefABCDEF'):
        raise ValueError('name hex')
    result = ''
    for index in range(0, len(value), 2): result += chr(int(value[index:index+2], 16))
    # No codec package is required by retail Python 2.3. Enforce printable
    # single-line GBK byte structure, including the server GBK single-byte
    # euro extension 0x80 and no dangling double-byte lead.
    index = 0
    while index < len(result):
        byte = ord(result[index])
        if 32 <= byte <= 126 or byte == 128:
            index += 1
        elif 129 <= byte <= 254 and index+1 < len(result):
            trail = ord(result[index+1])
            if trail < 64 or trail > 254 or trail == 127: raise ValueError('GBK trail')
            index += 2
        else: raise ValueError('GBK name')
    return result


def qqtRoomCoinReceive(message):
    # Called only inside the wrapped native-queue drain, never from room chat.
    if not qqtRoomCoinAuthenticated: return 0
    qqtRoomCoinSync()
    state = qqtRoomCoinState
    try:
        fields = message.split('|')
        if len(message) > 500 or len(fields) < 6 or len(fields) > 13: return 1
        account = qqtRoomCoinNumber(fields[1], long('4294967295'))
        room = qqtRoomCoinNumber(fields[3], 65535)
        game = qqtRoomCoinNumber(fields[4], long('4294967295'))
        if not account or not room or not game: return 1
        if (account, room) != (state['account'], state['room']) or state['screen'] not in ('room','game') or not state['round']: return 1
        key = (account, room, game)
        if key in state['seen']: return 1
        if state.get('roundGame', 0) and state['roundGame'] != game: return 1
        if state['active'] and state['active'][3] != game: return 1
        rows = []
        for item in fields[5:]:
            pair = item.split(':')
            if len(pair) != 2: return 1
            amount = qqtRoomCoinNumber(pair[0], long('4294967295'))
            rows.append((qqtRoomCoinName(pair[1]), amount))
        for index in range(8):
            name, value = '', ''
            if index < len(rows): name, amount = rows[index]; value = '+%d' % amount
            Win_SetText(qqtRoomCoinPath+'.name%d'%index, name)
            Win_SetText(qqtRoomCoinPath+'.amount%d'%index, value)
        state['active'] = (account, room, state['round'], game)
        state['roundGame'] = game
        state['seen'].append(key)
        state['seen'] = state['seen'][-64:]
        state['deadline'] = qqtRoomCoinTime.clock()+8
        height = 46+21*len(rows)
        Win_SetRect(qqtRoomCoinPath, value_channel_winrect, 482, 516-height, 306, height)
        Win_SetRect(qqtRoomCoinPath, value_channel_clientrect, 0, 0, 306, height)
        for index in range(8):
            Win_ShowWidget(qqtRoomCoinPath+'.name%d'%index, int(index < len(rows)))
            Win_ShowWidget(qqtRoomCoinPath+'.amount%d'%index, int(index < len(rows)))
        Win_Timer(qqtRoomCoinPath+'.timer', 125)
        Win_ShowWidget(qqtRoomCoinPath, 1)
    except (ValueError, TypeError, OverflowError):
        pass
    return 1


def qqtRoomCoinWrapEvent(original):
    def receive(name, source, message):
        if name == '系统' and source == 0 and message.startswith('QQT_EVENT|'):
            fields = message.split('|', 3)
            if len(fields) >= 3 and fields[2] == 'ROOM_COINS': return qqtRoomCoinReceive(message)
        return original(name, source, message)
    receive.qqtRoomCoinWrapped = 1
    return receive


def qqtRoomCoinWrapDrain(original):
    def drain():
        global qqtRoomCoinAuthenticated
        previous = qqtRoomCoinAuthenticated
        qqtRoomCoinAuthenticated = 1
        try: return original()
        finally: qqtRoomCoinAuthenticated = previous
    drain.qqtRoomCoinWrapped = 1
    return drain


if not getattr(qqtReceiveEvent, 'qqtRoomCoinWrapped', 0):
    qqtReceiveEvent = qqtRoomCoinWrapEvent(qqtReceiveEvent)
if not getattr(qqtDrainAdventureNotices, 'qqtRoomCoinWrapped', 0):
    qqtDrainAdventureNotices = qqtRoomCoinWrapDrain(qqtDrainAdventureNotices)
    qqtRoomCoinBuiltins.qqtDrainAdventureNotices = qqtDrainAdventureNotices


class QQTRoomCoinNotice(TStatic):
    # Reference-canvas coordinates: right inset12, bottom84 leaves the native
    # game buttons/status bar at y>=538 free. The engine scales this once.
    rect = (482, 302, 306, 214)
    visible = 0
    enable = 0
    initlayer = 1000001
    drawflag = drawflag_win_fill | drawflag_win_edge
    bkcolor = (15, 28, 44, 240)
    edgecolor = (209, 176, 97, 255)
    class children:
        class timer(TStatic):
            rect = (0, 0, 1, 1)
            visible = 0
            enable = 0
            OnTimer = qqtRoomCoinTick
        class title(TLabel):
            rect = (12, 9, 282, 23)
            enable = 0
            textsize = 15
            textfont = 1
            drawcolor = (255, 226, 154, 255)
            textEdgeType = 1
            caption = '本局糖币 · 实际到账'


def qqtRoomCoinLabel(index, amount):
    class Row(TLabel):
        rect = (12, 36+index*21, 164, 20)
        enable = 0
        textfont = 1
        textsize = 14
        textstyle = dt_left | dt_vcenter
        drawcolor = (240, 245, 252, 255)
        textEdgeType = 1
    if amount:
        Row.rect = (180, 36+index*21, 114, 20)
        Row.drawcolor = (255, 226, 154, 255)
        Row.textstyle = dt_right | dt_vcenter
    return Row


for qqtRoomCoinIndex in range(8):
    setattr(QQTRoomCoinNotice.children, 'name%d'%qqtRoomCoinIndex, qqtRoomCoinLabel(qqtRoomCoinIndex, 0))
    setattr(QQTRoomCoinNotice.children, 'amount%d'%qqtRoomCoinIndex, qqtRoomCoinLabel(qqtRoomCoinIndex, 1))
UI.children.qqtRoomCoinNotice = QQTRoomCoinNotice


qqtRoomCoinInstallLife()

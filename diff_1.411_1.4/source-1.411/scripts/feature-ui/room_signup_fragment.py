# coding: utf-8
# Python 2.3: appended to uiRoom. State is received only by the authenticated
# native notice queue and installed as one complete server-owned snapshot.
import time as qqtSignupTime
try:
    import __builtin__ as qqtSignupBuiltins
except ImportError:
    import builtins as qqtSignupBuiltins

qqtSignupPath = 'UI.room.qqtSignup'
qqtSignupContext = None
qqtSignupState = None
qqtSignupRetry = 0
qqtSignupSeen = 0
qqtSignupBusy = 0
qqtSignupError = ''

def qqtSignupSupported():
    native = globals().get('qqtNativeFeatures')
    try:
        return native is not None and hasattr(native, 'room_signup_ready') and native.room_signup_ready()
    except (AttributeError, TypeError, RuntimeError):
        return 0

def qqtSignupCurrent():
    return (qqtSignupContext == (long(GetLocalUin()), qqtRoomCurrentID) and
        Win_GetCurScreen() == 'room' and qqtRoomCurrentID and qqtSignupSupported())

def qqtSignupActionAllowed(action):
    state = qqtSignupState
    now = qqtSignupTime.time()
    if (not state or not qqtSignupCurrent() or now - qqtSignupSeen > 6 or
        now < qqtSignupBusy):
        return 0
    mine = None
    allReady = True
    for row in state['rows']:
        if row[0] == state['mine']: mine = row
        if not row[5] or (row[0] != state['owner'] and not row[4]): allReady = False
    if not mine: return 0
    owner = state['owner'] == state['mine']
    opened = state['phase'] == 2
    if action == 'open': return owner and state['phase'] in (0, 1) and state['map'] > 0 and state['type'] != 4
    if action == 'close': return owner and opened
    if action == 'join': return opened and not mine[5]
    if action == 'leave': return opened and mine[5]
    if action == 'ready': return opened and mine[5] and not owner and not mine[4]
    if action == 'unready': return opened and mine[5] and not owner and mine[4]
    if action == 'start': return owner and opened and allReady
    return 0

def qqtReceiveRoomSignup(message):
    global qqtSignupState, qqtSignupSeen, qqtSignupBusy, qqtSignupError
    if not message.startswith('QQT_ROOM_SIGNUP|'):
        return 0
    p = message.split('|')
    try:
        if len(p) < 7 or long(p[1]) != long(GetLocalUin()) or int(p[3]) != qqtRoomCurrentID:
            return 1
        if qqtSignupContext != (long(GetLocalUin()), qqtRoomCurrentID):
            return 1
        if p[2] == 'ERROR' and len(p) == 7:
            if qqtSignupState and (long(p[4]), long(p[5])) == qqtSignupState['token']:
                text = p[6]
                if len(text) <= 400 and len(text) % 2 == 0:
                    qqtSignupError = ''.join([chr(int(text[i:i+2], 16)) for i in range(0, len(text), 2)])
                    qqtSignupBusy = 0
            return 1
        if p[2] != 'STATE' or len(p) != 17:
            return 1
        values = [long(value) for value in p[3:15]]
        room, instance, epoch, revision, phase, owner, mine, selectedMap, gameType, freeRule, randomTeams, capacity = values
        if instance <= 0 or epoch <= 0 or revision < 0 or phase not in (0, 1, 2, 3) or capacity < 1 or capacity > 8:
            return 1
        if qqtSignupState:
            oldInstance, oldEpoch = qqtSignupState['token']
            if instance < oldInstance or (instance == oldInstance and
                (epoch < oldEpoch or revision < qqtSignupState['revision'])):
                return 1
        rows, ids = [], []
        for raw in p[16].split(';'):
            row = [int(value) for value in raw.split(',')]
            if len(row) != 6 or row[0] <= 0 or row[0] in ids or row[1] < 1 or row[1] > 8 or row[4] not in (0, 1) or row[5] not in (0, 1):
                return 1
            rows.append(row)
            ids.append(row[0])
        if len(rows) > 8 or mine not in ids or owner not in ids:
            return 1
        state = {'token': (instance, epoch), 'revision': revision, 'phase': phase,
            'owner': owner, 'mine': mine, 'map': selectedMap, 'type': gameType,
            'free': freeRule, 'random': randomTeams, 'capacity': capacity, 'reason': p[15], 'rows': rows}
        if qqtSignupState and instance == qqtSignupState['token'][0] and revision == qqtSignupState['revision']:
            if state == qqtSignupState: qqtSignupSeen = qqtSignupTime.time()
            return 1
        qqtSignupState = state
        qqtSignupSeen = qqtSignupTime.time()
        qqtSignupError = ''
        qqtSignupBusy = 0
    except (ValueError, TypeError, IndexError, OverflowError):
        pass
    return 1

qqtSignupBuiltins.qqtReceiveRoomSignup = qqtReceiveRoomSignup

def qqtSignupSend(action):
    global qqtSignupBusy, qqtSignupError
    if not qqtSignupActionAllowed(action):
        if qqtSignupState and qqtSignupTime.time() - qqtSignupSeen > 6:
            qqtSignupError = '状态正在更新，请稍候。'
        return 0
    instance, epoch = qqtSignupState['token']
    qqtSignupError = ''
    try:
        sent = qqtSendFeatureCommand(1, '/qqt room-signup %s %d %d %d' % (action, qqtRoomCurrentID, instance, epoch), qqtSignupContext[0])
    except (AttributeError, TypeError, RuntimeError):
        sent = 0
    if not sent or not qqtSignupCurrent():
        qqtSignupBusy = 0
        qqtSignupError = '报名请求未发送，请稍后重试。'
        return 0
    qqtSignupBusy = qqtSignupTime.time() + 3
    return 1

def qqtSignupStart():
    global qqtSignupBusy
    if not qqtSignupActionAllowed('start'):
        return
    qqtSignupBusy = qqtSignupTime.time() + 3
    # The ordinary native Start request still reaches all original readiness,
    # admission, map and team checks plus the server-owned signup gate.
    Win_ShowWidget(qqtSignupPath, 0)
    Win_SetFocus('UI.room')
    UserReady(0)

def qqtSignupNames():
    result = {}
    for seat in range(8):
        try:
            player = GetSeatInfo(seat).player
            if long(player.m_dwUin) > 0:
                result[int(player.m_nPlayerID)] = player.m_szQQNickname
        except (AttributeError, TypeError, IndexError):
            pass
    return result

def qqtSignupPaint():
    state = qqtSignupState
    actions = ('open', 'closeRound', 'join', 'leave', 'ready', 'start')
    for action in actions:
        Win_EnableWidget(qqtSignupPath + '.' + action, 0)
    if not state:
        Win_SetText(qqtSignupPath + '.status', qqtSignupError or '正在读取服务器报名状态…')
        return
    phases = ('普通房间 · 尚未开启报名', '待房主确认配置', '报名开放 · 房主已确认规则', '对局进行中 · 名单已冻结')
    reasons = {'rules_changed': '规则已变更，旧报名和准备状态已清空。',
        'owner_changed': '房主已更换，请新房主重新确认配置。',
        'finished': '本局结束或开赛撤回，请重新确认配置。', 'closed': '房主已结束报名，名单和准备状态已清空。'}
    status = phases[state['phase']]
    if state['phase'] == 1:
        status = reasons.get(state['reason'], status)
    Win_SetText(qqtSignupPath + '.status', qqtSignupError or status)
    modes = {0: '竞技无道具', 1: '竞技道具', 2: '探险', 3: '夺宝', 4: '聊天'}
    free = ('标准规则', '自由规则')[bool(state['free'])]
    teams = ('自行组队', '随机组队')[bool(state['random'])]
    Win_SetText(qqtSignupPath + '.rules', '地图 %d · %s\n%s · %s · 容量 %d' %
        (state['map'], modes.get(state['type'], '未知模式'), free, teams, state['capacity']))
    names = qqtSignupNames()
    mine = None
    for index in range(8):
        caption = ''
        if index < len(state['rows']):
            pid, seat, team, role, ready, enrolled = state['rows'][index]
            if pid == state['mine']:
                mine = state['rows'][index]
            label = '未报名'
            if enrolled:
                label = '已报名 · 待准备'
                if ready: label = '已报名 · 已准备'
                if pid == state['owner']: label = '已报名 · 房主'
            caption = '%d号位  %s  · %s' % (seat, names.get(pid, '玩家%d' % pid), label)
        Win_SetText(qqtSignupPath + '.row%d' % index, caption)
    now = qqtSignupTime.time()
    if not qqtSignupCurrent() or now - qqtSignupSeen > 6 or now < qqtSignupBusy or not mine:
        return
    Win_EnableWidget(qqtSignupPath + '.open', qqtSignupActionAllowed('open'))
    Win_EnableWidget(qqtSignupPath + '.closeRound', qqtSignupActionAllowed('close'))
    Win_EnableWidget(qqtSignupPath + '.join', qqtSignupActionAllowed('join'))
    Win_EnableWidget(qqtSignupPath + '.leave', qqtSignupActionAllowed('leave'))
    Win_EnableWidget(qqtSignupPath + '.ready', qqtSignupActionAllowed('ready') or qqtSignupActionAllowed('unready'))
    Win_SetText(qqtSignupPath + '.ready', ('准备', '取消准备')[bool(mine[4])])
    Win_EnableWidget(qqtSignupPath + '.start', qqtSignupActionAllowed('start'))

def qqtUpdateRoomSignup():
    global qqtSignupContext, qqtSignupState, qqtSignupRetry, qqtSignupError, qqtSignupSeen, qqtSignupBusy
    context = (long(GetLocalUin()), qqtRoomCurrentID)
    if context != qqtSignupContext:
        qqtSignupContext, qqtSignupState = context, None
        qqtSignupRetry, qqtSignupSeen, qqtSignupBusy = 0, 0, 0
        qqtSignupError = ''
    if Win_GetCurScreen() != 'room' or not qqtRoomCurrentID:
        return
    drain = getattr(qqtSignupBuiltins, 'qqtDrainAdventureNotices', None)
    if drain: drain()
    visible = Win_IsVisible(qqtSignupPath)
    if not qqtSignupSupported():
        qqtSignupError = '请配套更新客户端后使用本局报名。'
        if visible: qqtSignupPaint()
        return
    now = qqtSignupTime.time()
    if now >= qqtSignupRetry and (visible or qqtSignupState is None):
        qqtSignupRetry = now + 2
        qqtSendFeatureCommand(1, '/qqt room-signup sync', context[0])
    if visible: qqtSignupPaint()

def qqtOpenRoomSignup():
    global qqtSignupRetry
    qqtSignupRetry = 0
    Win_ShowWidget('UI.room.qqtOptions', 0)
    ui_setCapture(qqtSignupPath)
    qqtUpdateRoomSignup()

class QQTRoomSignupEntry(QQTRoomFeatureButton):
    rect = (55, 337, 250, 28)
    caption = '本局报名 / 开赛'
    def OnDraw(): qqtRoomButton(275, 467, 250, 28)
    def OnClick(this): qqtOpenRoomSignup()

QQTRoomOptions.children.signup = QQTRoomSignupEntry

class QQTRoomSignup(TDlg):
    rect = (165, 50, 470, 500)
    visible = 0
    initlayer = 999999
    darkBG = 0
    def OnDraw(): qqtRoomPanel(165, 50, 470, 500)
    def OnEscape(): Win_ShowWidget(qqtSignupPath, 0)
    class children:
        class title(TLabel):
            rect = (15, 9, 440, 24)
            caption = '本局规则 · 报名 · 开赛'
            drawcolor = (255, 255, 255, 255)
            textstyle = dt_center | dt_vcenter
        class status(title):
            rect = (15, 45, 440, 36)
            caption = '正在读取服务器报名状态…'
            textsize = 12
        class rules(status):
            rect = (15, 84, 440, 42)
            caption = '先在原房间选定地图、游戏类型和自由规则。'
        class roster(title):
            rect = (15, 134, 440, 22)
            caption = '在座玩家 · 报名与准备状态'
        class row0(status):
            rect = (25, 161, 420, 20)
            caption = ''
        class row1(row0): rect = (25, 182, 420, 20)
        class row2(row0): rect = (25, 203, 420, 20)
        class row3(row0): rect = (25, 224, 420, 20)
        class row4(row0): rect = (25, 245, 420, 20)
        class row5(row0): rect = (25, 266, 420, 20)
        class row6(row0): rect = (25, 287, 420, 20)
        class row7(row0): rect = (25, 308, 420, 20)
        class open(QQTRoomFeatureButton):
            rect = (15, 340, 215, 29)
            caption = '房主确认配置 · 开放报名'
            def OnDraw(): qqtRoomButton(180, 390, 215, 29)
            def OnClick(this): qqtSignupSend('open')
        class closeRound(open):
            rect = (240, 340, 215, 29)
            caption = '房主结束本次报名'
            def OnDraw(): qqtRoomButton(405, 390, 215, 29)
            def OnClick(this): qqtSignupSend('close')
        class join(open):
            rect = (15, 378, 100, 29)
            caption = '报名'
            def OnDraw(): qqtRoomButton(180, 428, 100, 29)
            def OnClick(this): qqtSignupSend('join')
        class leave(join):
            rect = (125, 378, 100, 29)
            caption = '退出报名'
            def OnDraw(): qqtRoomButton(290, 428, 100, 29)
            def OnClick(this): qqtSignupSend('leave')
        class ready(join):
            rect = (240, 378, 100, 29)
            caption = '准备'
            def OnDraw(): qqtRoomButton(405, 428, 100, 29)
            def OnClick(this):
                if qqtSignupState:
                    for row in qqtSignupState['rows']:
                        if row[0] == qqtSignupState['mine']:
                            action = 'ready'
                            if row[4]: action = 'unready'
                            qqtSignupSend(action)
                            return
        class start(join):
            rect = (350, 378, 105, 29)
            caption = '房主开赛'
            def OnDraw(): qqtRoomButton(515, 428, 105, 29)
            def OnClick(this): qqtSignupStart()
        class hint(status):
            rect = (15, 414, 440, 35)
            caption = '改规则会清空旧报名；断线或离房后需重新报名。\n全体在座玩家报名并准备后开赛，不自动踢走未报名者。'
        class settings(open):
            rect = (15, 458, 215, 28)
            caption = '返回房间调整地图 / 规则'
            def OnDraw(): qqtRoomButton(180, 508, 215, 28)
            def OnClick(this):
                Win_ShowWidget(qqtSignupPath, 0)
                Win_SetFocus('UI.room')
        class close(closeRound):
            rect = (240, 458, 215, 28)
            caption = '关闭面板'
            def OnDraw(): qqtRoomButton(405, 508, 215, 28)
            def OnClick(this): Win_ShowWidget(qqtSignupPath, 0)

UI_children_room.children.qqtSignup = QQTRoomSignup

# coding: utf-8
# Native 800x600 coordinates follow the renderer's existing input transform.
import time as qqtScreenClock
qqtScreenNextSourceAt = 0.0
qqtScreenAllowed = 0
qqtScreenStatusPending = 0
qqtScreenNextStatusAt = 0.0
qqtScreenAccount = 0
qqtScreenLastScene = ''
qqtScreenViewing = 0
qqtScreenPending = 0
qqtScreenSourcePending = 0
qqtScreenUIState = None
qqtScreenRosterState = None
qqtScreenSourceRoster = ''

def qqtScreenCommand(command):
    # Keep this allowlist even when the shared transport accepts other UI
    # features. Screen retries must never mutate a human chat draft or route.
    parts = command.split()
    valid = (parts in (['/qqt', 'screen', 'source'],
                       ['/qqt', 'screen', 'status'], ['/qqt', 'screen', 'off']) or
             (len(parts) == 4 and parts[:3] == ['/qqt', 'screen', 'watch'] and
              parts[3].isdigit() and 0 < long(parts[3]) < 65536))
    if not valid:
        return 0
    return qqtSendFeatureCommand(0, command)

def qqtScreenClearRoster():
    global qqtScreenRosterState
    qqtScreenRosterState = None
    for seat in range(1, 9):
        Win_SetText('UI.qqtSpectator.name' + str(seat), '')
        Win_SetText('UI.qqtSpectator.id' + str(seat), '')
    Win_SetText('UI.qqtSpectator.rosterStatus', '等待参战玩家名单…')

def qqtScreenReadSourceRoster():
    # The room's hidden UIN labels hold real account IDs; in-game PlayerID is
    # temporary and cannot identify a player. Read while the room is visible;
    # some native screen transitions remove its controls before the game draws.
    rows = []
    accounts = {}
    for seat in range(1, 9):
        path = 'UI.room.player' + str(seat)
        account = Win_GetText(path + '.uin')
        name = Win_GetText(path + '.name')
        if (not account.isdigit() or long(account) < 1 or
                long(account) > 4294967295 or long(account) in accounts or
                not name or len(name) > 20):
            continue
        valid = 1
        for character in name:
            if ord(character) < 32 or ord(character) == 127 or ord(character) > 255:
                valid = 0
        if not valid:
            continue
        accounts[long(account)] = 1
        encoded = ''.join(['%02x' % ord(character) for character in name])
        rows.append('%d,%s,%s' % (seat, account, encoded))
    return ';'.join(rows)

def qqtScreenRosterRows(value):
    if len(value) > 512:
        return None
    if not value:
        return []
    rows = value.split(';')
    if len(rows) > 8:
        return None
    result, seats, accounts = [], {}, {}
    for row in rows:
        parts = row.split(',')
        if len(parts) != 3 or not parts[0].isdigit() or not parts[1].isdigit():
            return None
        seat, account, encoded = int(parts[0]), long(parts[1]), parts[2]
        if (seat < 1 or seat > 8 or seat in seats or account < 1 or
                account > 4294967295 or account in accounts or
                not encoded or len(encoded) > 40 or len(encoded) % 2):
            return None
        for character in encoded:
            if character not in '0123456789abcdef':
                return None
        name = ''.join([chr(int(encoded[i:i+2], 16)) for i in range(0, len(encoded), 2)])
        for character in name:
            if ord(character) < 32 or ord(character) == 127:
                return None
        seats[seat], accounts[account] = 1, 1
        result.append((seat, str(account), name))
    return result

def qqtScreenRefreshRoster():
    global qqtScreenRosterState
    if not hasattr(qqtNativeFeatures, 'screen_roster'):
        return
    state = qqtNativeFeatures.screen_roster()
    if state == qqtScreenRosterState:
        return
    rows = qqtScreenRosterRows(state[1])
    qqtScreenClearRoster()
    qqtScreenRosterState = state
    if rows is None or not rows:
        Win_SetText('UI.qqtSpectator.rosterStatus', '参战玩家也需更新客户端')
        return
    for seat, account, name in rows:
        Win_SetText('UI.qqtSpectator.name' + str(seat), name)
        Win_SetText('UI.qqtSpectator.id' + str(seat), 'ID: ' + account)
    Win_SetText('UI.qqtSpectator.rosterStatus', '%d 位参战玩家' % len(rows))

def qqtScreenSupported():
    return qqtNativeFeatures is not None and hasattr(qqtNativeFeatures, 'screen_start')

def qqtScreenCanWatch():
    return qqtScreenAllowed and qqtScreenSupported()

def qqtScreenClose():
    global qqtScreenViewing, qqtScreenPending
    qqtScreenViewing = 0
    qqtScreenPending = 0
    qqtScreenClearRoster()
    if qqtScreenSupported():
        qqtNativeFeatures.screen_stop()
    Win_ShowWidget('UI.qqtSpectator', 0)
    Win_SetFocus('UI.selRoom')
    qqtScreenCommand('/qqt screen off')

def qqtScreenWatch(room):
    global qqtScreenPending, qqtScreenViewing, qqtScreenUIState
    if not qqtScreenCanWatch() or Win_GetCurScreen() != 'selRoom':
        return
    qqtScreenPending = int(room)
    qqtScreenViewing = 0
    qqtScreenUIState = None
    qqtScreenClearRoster()
    qqtNativeFeatures.screen_stop()
    Win_SetText('UI.qqtSpectator.title', '房间 %03d · 实时旁观 · 参战玩家视角' % room)
    Win_SetText('UI.qqtSpectator.status', '正在连接对局画面…')
    ui_setCapture('UI.qqtSpectator')
    Win_SetFocus('UI.qqtSpectator.close')
    if not qqtScreenCommand('/qqt screen watch ' + str(room)):
        qqtScreenPending = 0
        Win_SetText('UI.qqtSpectator.status', '旁观请求未发送，请更新配套客户端后重试。')

def qqtReceiveSpectator(name, source, message):
    global qqtScreenAllowed, qqtScreenViewing, qqtScreenPending, qqtScreenSourcePending, qqtScreenStatusPending
    if name != '系统' or source != 0 or not message.startswith('QQT_SPECTATE|'):
        return 0
    parts = message.split('|')
    if len(parts) < 4 or not parts[1].isdigit() or long(parts[1]) != long(GetLocalUin()):
        return 1
    kind = parts[2]
    if kind == 'CAP':
        if len(parts) != 4 or parts[3] not in ('0', '1'): return 1
        qqtScreenStatusPending = 0
        qqtScreenAllowed = parts[3] == '1'
        if not qqtScreenAllowed and (qqtScreenViewing or qqtScreenPending):
            qqtScreenClose()
        try:
            if qqtScreenAllowed:
                qqtScreenPrepareLobby()
            # Repaint cached cards even if the native list callback is delayed.
            qqtScreenRefreshCards()
        except NameError:
            pass
    elif kind in ('VIEW', 'SOURCE') and len(parts) == 6:
        if not parts[4].isdigit() or not parts[5].isdigit() or not qqtScreenSupported():
            return 1
        if kind == 'VIEW' and (int(parts[5]) != qqtScreenPending or Win_GetCurScreen() != 'selRoom'):
            return 1
        if kind == 'SOURCE' and Win_GetCurScreen() != 'game':
            return 1
        mode = 1
        if kind == 'VIEW':
            mode = 2
        if not qqtNativeFeatures.screen_start(parts[3], mode, int(parts[4])):
            if kind == 'VIEW':
                Win_SetText('UI.qqtSpectator.status', '画面连接失败，请退出后重试。')
            return 1
        if kind == 'VIEW':
            qqtScreenViewing = int(parts[5])
            qqtScreenPending = 0
        elif hasattr(qqtNativeFeatures, 'screen_set_roster'):
            qqtNativeFeatures.screen_set_roster(qqtScreenSourceRoster)
    elif kind in ('ERR', 'END'):
        if qqtScreenPending or qqtScreenViewing:
            Win_SetText('UI.qqtSpectator.status', parts[3])
            qqtScreenPending = 0
        qqtScreenSourcePending = 0
    return 1

def qqtScreenPump():
    global qqtScreenLastScene, qqtScreenAllowed, qqtScreenAccount, qqtScreenSourcePending, qqtScreenUIState
    global qqtScreenViewing, qqtScreenPending, qqtScreenSourceRoster, qqtScreenNextSourceAt
    global qqtScreenStatusPending, qqtScreenNextStatusAt
    # Movement collection is independent of spectator permission/viewers.
    qqtDrainAdventureNotices()
    if 'qqtTeamStepsPump' in globals():
        qqtTeamStepsPump()
    if not qqtScreenSupported():
        return
    scene = Win_GetCurScreen()
    account = long(GetLocalUin())
    active = scene == 'game' and not qqtNativeFeatures.practice_status()[0]
    qqtNativeFeatures.screen_tick(int(active))
    if account != qqtScreenAccount:
        qqtScreenAllowed = 0
        qqtScreenAccount = account
        qqtScreenLastScene = ''
        qqtScreenViewing = 0
        qqtScreenPending = 0
        qqtScreenSourceRoster = ''
        qqtScreenClearRoster()
        qqtNativeFeatures.screen_stop()
        Win_ShowWidget('UI.qqtSpectator', 0)
        try:
            qqtScreenRefreshCards()
        except NameError:
            pass
    if scene == 'room':
        qqtScreenSourceRoster = qqtScreenReadSourceRoster()
    if scene != qqtScreenLastScene:
        previous = qqtScreenLastScene
        qqtScreenLastScene = scene
        if previous == 'game':
            hold = 'qqtEventRun' in globals() and qqtEventRun
            if not hold:
                qqtNativeFeatures.screen_stop()
                qqtScreenSourcePending = 0
                qqtScreenSourceRoster = ''
                qqtScreenCommand('/qqt screen off')
        qqtScreenStatusPending = 0
        if scene == 'selRoom':
            qqtScreenSourceRoster = ''
            qqtScreenStatusPending, qqtScreenNextStatusAt = 1, 0.0
        elif active:
            qqtScreenSourcePending = 1
            if not qqtScreenSourceRoster:
                qqtScreenSourceRoster = qqtScreenReadSourceRoster()
            qqtScreenNextSourceAt = qqtScreenClock.time() + 3.0
            qqtScreenCommand('/qqt screen source')
        elif scene in ('login', 'selSect', 'logo'):
            qqtScreenSourceRoster = ''
            qqtNativeFeatures.screen_stop()
            Win_ShowWidget('UI.qqtSpectator', 0)
        if scene != 'selRoom':
            qqtScreenViewing = 0
            qqtScreenPending = 0
            qqtScreenClearRoster()
    # A rejected native send or absent private reply must not disable
    # spectators for the entire lobby visit. Stop after either CAP result.
    now = qqtScreenClock.time()
    if scene == 'selRoom' and account > 0 and qqtScreenStatusPending and now >= qqtScreenNextStatusAt:
        qqtScreenNextStatusAt = now + 5.0
        qqtScreenCommand('/qqt screen status')
    if active and qqtScreenClock.time() >= qqtScreenNextSourceAt:
        mode, state, count, age = qqtNativeFeatures.screen_status()
        if mode != 1 or state == 3:
            qqtScreenSourcePending = 1
            qqtScreenNextSourceAt = qqtScreenClock.time() + 3.0
            qqtScreenCommand('/qqt screen source')
    if qqtScreenViewing:
        mode, state, count, age = qqtNativeFeatures.screen_status()
        if mode == 2 and state == 2 and age <= 2000:
            qqtScreenRefreshRoster()
        # Update labels only when the connection/freshness state changes.
        current = (mode, state, age > 2000)
        if current != qqtScreenUIState and not (qqtScreenViewing == -1 and globals().get('qqtEventReplay')):
            qqtScreenUIState = current
            text = '只读旁观 · 头顶标注 F8 · Esc 退出'
            if state == 3:
                text = '画面连接已结束，请退出旁观。'
            elif age > 2000:
                text = '等待实时画面…'
            Win_SetText('UI.qqtSpectator.status', text)

class QQTSpectatorPump(TDlg):
    rect = (0, 0, 1, 1)
    def OnDraw(): qqtScreenPump()
UI.children.qqtSpectatorPump = QQTSpectatorPump

class QQTSpectator(TDlg):
    rect = (0, 0, 800, 600)
    visible = 0
    initlayer = 999999
    def OnEscape(): qqtScreenClose()
    def OnDraw():
        sc_drawBar(0, 0, 800, 600, qqtBlueColor(8, 32, 49))
        # Reserve only the top controls and bottom connection status.
        sc_drawBar(6, 32, 788, 548, qqtBlueColor(44, 152, 185))
        sc_drawBar(8, 34, 784, 544, qqtBlueColor(3, 14, 22))
    class children:
        class title(TLabel):
            rect = (10, 8, 675, 22)
            drawcolor = (223, 248, 255, 255)
        class status(title):
            rect = (10, 580, 780, 18)
        # Keep hidden receipt targets for existing callbacks; nicknames
        # remain on the corresponding frame via the native F8 overlay.
        class rosterTitle(title):
            visible = 0
            rect = (624, 48, 160, 20)
            caption = '参战玩家 · 昵称 / ID'
            textfont = 1
        class rosterStatus(title):
            visible = 0
            rect = (624, 546, 160, 16)
            textfont = 1
            drawcolor = (170, 216, 231, 255)
        class close(TButton):
            rect = (705, 4, 86, 26)
            caption = '退出旁观'
            textstyle = dt_center
            drawcolor = (255, 255, 255, 255)
            bkcolor = (27, 107, 144, 255)
            def OnClick(this): qqtScreenClose()
def qqtScreenRosterLabel(seat, account):
    # Native Python 2.3 widgets are classic classes: use the same class
    # factory as the existing room-card buttons, rather than type(...).
    y, height, color = 78, 22, (238, 250, 255, 255)
    if account:
        y, height, color = 102, 18, (145, 212, 238, 255)
    class Label(TLabel):
        visible = 0
        rect = (624, y + (seat - 1) * 58, 160, height)
        textfont = 1
        drawcolor = color
    return Label
for qqtScreenSeat in range(1, 9):
    setattr(QQTSpectator.children, 'name' + str(qqtScreenSeat), qqtScreenRosterLabel(qqtScreenSeat, 0))
    setattr(QQTSpectator.children, 'id' + str(qqtScreenSeat), qqtScreenRosterLabel(qqtScreenSeat, 1))
UI.children.qqtSpectator = QQTSpectator

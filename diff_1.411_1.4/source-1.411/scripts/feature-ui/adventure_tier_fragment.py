# coding: utf-8
# Uses the client's native horizontal SCROLLBAR and movable block button.
# Positions are in the existing 800x600 logical canvas; the 4:3 renderer
# scales both input and drawing. Chrome is anchored to the profile dialog.
qqtAdventureTierPrefix = 'QQT_ADVENTURE_TIER|'
qqtAdventureTierByUin = {}
qqtAdventureTierAccount = 0
qqtAdventureTierActual = 0
qqtAdventureTierSelected = 0
qqtAdventureTierPending = 0
qqtAdventureTierSyncing = 0
qqtAdventureTierWaitMs = 0
qqtAdventureTierAttempts = 0
qqtAdventureTierMessage = ''
qqtAdventureTierPath = uiPveInfoDlg + '.qqtTierSlider'

def qqtAdventureTierOwnProfile():
    return (Win_IsVisible(uiPlayerInfoDlg) and
            int(GetPlayerDetail().m_dwFriendUin) == int(GetLocalUin()))

def qqtAdventureTierSend(value):
    # QQTSection.dll is lazy-loaded. The first reply can precede the first
    # profile paint: install its receiver BEFORE sending any UI request.
    if not qqtAdventureNoticeReady():
        return 0
    if value == 'status':
        value = 'sync'
    if Win_GetCurScreen() == 'room':
        return qqtSendFeatureCommand(1, '/qqt pve-tier ' + value)
    return qqtSendFeatureCommand(0, '/qqt pve-tier ' + value)

def qqtAdventureTierStartQuery():
    global qqtAdventureTierPending, qqtAdventureTierWaitMs, qqtAdventureTierAttempts
    qqtAdventureTierPending = 1
    qqtAdventureTierWaitMs = 0
    qqtAdventureTierAttempts = 1
    qqtAdventureTierSend('status')

def qqtAdventureStateEnter():
    # A fresh channel socket must opt in again. Ordinary list refreshes do
    # not call this or send another balance when the value is unchanged.
    if not qqtAdventureTierPending:
        qqtAdventureTierStartQuery()

qqtDisconnectRegisterElapsed = 0

def qqtDisconnectConfirmationTick(elapsed):
    global qqtDisconnectRegisterElapsed
    if Win_GetCurScreen() not in ('selRoom', 'room', 'game'):
        qqtDisconnectRegisterElapsed = 0
        return
    qqtDisconnectRegisterElapsed += max(0, min(250, elapsed))
    if qqtDisconnectRegisterElapsed < 1000:
        return
    qqtDisconnectRegisterElapsed = 0
    native = globals().get('qqtNativeFeatures')
    ready = native and getattr(native, 'disconnect_ready', None)
    if ready:
        command = ready()
        if command:
            qqtSendFeatureCommand(int(Win_GetCurScreen() != 'selRoom'), command, long(GetLocalUin()))

def qqtAdventureStateTick(elapsed):
    global qqtAdventureTierPending, qqtAdventureTierWaitMs, qqtAdventureTierAttempts
    qqtDisconnectConfirmationTick(elapsed)
    # Drain on the shared UI tick even while the profile page is closed.
    qqtDrainAdventureNotices()
    if 'qqtEventPump' in globals():
        qqtEventPump(elapsed)
    if not qqtAdventureTierPending:
        return
    qqtAdventureTierWaitMs += max(0, min(1000, elapsed))
    if qqtAdventureTierWaitMs < 2000:
        return
    qqtAdventureTierWaitMs = 0
    if qqtAdventureTierAttempts < 3:
        qqtAdventureTierAttempts += 1
        # Retry only a read. A lost save reply must never repeat the write.
        qqtAdventureTierSend('status')
    else:
        qqtAdventureTierPending = 0
        if qqtAdventureTierOwnProfile():
            qqtAdventureTierHint('读取超时，请重新打开资料页', 1)

def qqtAdventureTierCanRestore():
    # A saved override is restored only while the preview still matches it.
    # Dragging to another tier makes the same button apply that new choice.
    state = qqtAdventureTierByUin.get(int(GetLocalUin()))
    return (state is not None and state[0] >= 0 and
            qqtAdventureTierSelected == state[2])

def qqtAdventureTierToggle():
    qqtAdventureTierApply(qqtAdventureTierCanRestore())

def qqtAdventureTierHint(text, alert=0):
    global qqtAdventureTierMessage
    qqtAdventureTierMessage = text
    caption = '应用'
    if qqtAdventureTierCanRestore():
        caption = '恢复'
    if text.startswith('正在读取'):
        caption = '读取'
    elif text.startswith('正在保存'):
        caption = '保存'
    Win_SetText(uiPveInfoDlg + '.qqtTierApply', caption)
    if alert:
        # Reuse the original dismiss-only dialog; the removed footer is not
        # needed for errors, and ordinary previews never open a popup.
        Win_ShowMsgBox(text, '提示', 3, 'UI.SysMsgbox', -1)

def qqtAdventureTierPreview():
    hp, bubbles, recovery, power, speed, projection = qqtAdventureTierStats[qqtAdventureTierSelected]
    Win_SetText(uiPveInfoDlg + '.pveLife', str(hp))
    for name, width in (('pveBomb', bubbles * 118 // 9),
                        ('pveBombResume', int(118.0 / (2.0 * (recovery + 0.0001)))),
                        ('pvePower', power * 118 // 3500),
                        ('pveSpeed', speed * 118 // 8)):
        Win_SetDrawTexRect(uiPveInfoDlg + '.' + name, 0, 0, min(118, width), 12)

def qqtAdventureTierSetPosition(level):
    global qqtAdventureTierSelected, qqtAdventureTierSyncing
    qqtAdventureTierSelected = max(0, min(qqtAdventureTierActual, int(level)))
    qqtAdventureTierSyncing = 1
    try:
        # Spread the unlocked tiers across the whole existing bar. Low-level
        # accounts can still select each tier without a two-pixel drag target.
        Win_SetRange(qqtAdventureTierPath, max(1, qqtAdventureTierActual))
        Win_SetScrollPos(qqtAdventureTierPath, qqtAdventureTierSelected)
    finally:
        qqtAdventureTierSyncing = 0
    qqtAdventureTierPreview()

def qqtUpdateAdventureTierProfile():
    global qqtAdventureTierAccount, qqtAdventureTierActual, qqtAdventureTierPending
    if not Win_IsVisible(uiPlayerInfoDlg):
        return
    own = qqtAdventureTierOwnProfile()
    for suffix in ('.qqtTierSlider', '.qqtTierApply'):
        Win_ShowWidget(uiPveInfoDlg + suffix, own)
    # The action beside the slider now includes Restore; hide the old button.
    Win_ShowWidget(uiPveInfoDlg + '.qqtTierReset', 0)
    Win_ShowWidget(uiPveInfoDlg + '.pveLevel', not own)
    if not own:
        qqtAdventureTierAccount = 0
        qqtAdventureTierPending = 0
        return
    account = int(GetLocalUin())
    projected = int(GetPlayerDetail().m_stGameInfo.m_dwExtPoint)
    actual = int(GetPVEData(projected).m_unLevel)
    state = qqtAdventureTierByUin.get(account)
    if account != qqtAdventureTierAccount or actual != qqtAdventureTierActual:
        qqtAdventureTierAccount = account
        qqtAdventureTierActual = max(0, min(40, actual))
        qqtAdventureTierPending = 0
        if state is not None and state[1] != actual:
            qqtAdventureTierByUin.pop(account)
            state = None
    if state is None:
        qqtAdventureTierSetPosition(actual)
        if not qqtAdventureTierPending:
            qqtAdventureTierHint('正在读取档位…')
            qqtAdventureTierStartQuery()
        else:
            qqtAdventureTierHint('正在读取档位…')
    else:
        selected, actual, effective = state
        qqtAdventureTierActual = actual
        qqtAdventureTierSetPosition(effective)
        qqtAdventureTierHint('Lv.%d · %d血，下局生效' %
                             (effective, qqtAdventureTierStats[effective][0]))
    ready = state is not None and not qqtAdventureTierPending
    Win_EnableWidget(qqtAdventureTierPath, ready)
    Win_EnableWidget(uiPveInfoDlg + '.qqtTierApply', ready)
    Win_EnableWidget(uiPveInfoDlg + '.qqtTierReset', ready)

def qqtAdventureTierMoved():
    global qqtAdventureTierSelected
    if qqtAdventureTierSyncing or qqtAdventureTierPending or not qqtAdventureTierOwnProfile():
        return
    level = int(Win_GetPos(qqtAdventureTierPath))
    qqtAdventureTierSelected = max(0, min(qqtAdventureTierActual, level))
    if level != qqtAdventureTierSelected:
        qqtAdventureTierSetPosition(qqtAdventureTierSelected)
    else:
        # Native dragging already moved the thumb. Do not re-layout it from
        # inside its own OnPosChange notification on every mouse movement.
        qqtAdventureTierPreview()
    qqtAdventureTierHint('选择Lv.%d · %d血，点击应用' %
                         (qqtAdventureTierSelected, qqtAdventureTierStats[qqtAdventureTierSelected][0]))

def qqtAdventureTierApply(reset):
    global qqtAdventureTierPending, qqtAdventureTierWaitMs, qqtAdventureTierAttempts
    if qqtAdventureTierPending or not qqtAdventureTierOwnProfile():
        return
    if qqtAdventureTierSelected > qqtAdventureTierActual:
        return
    qqtAdventureTierPending = 1
    qqtAdventureTierWaitMs = 0
    qqtAdventureTierAttempts = 1
    for path in (qqtAdventureTierPath, uiPveInfoDlg + '.qqtTierApply', uiPveInfoDlg + '.qqtTierReset'):
        Win_EnableWidget(path, 0)
    qqtAdventureTierHint('正在保存…')
    if reset:
        qqtAdventureTierSend('off')
    else:
        qqtAdventureTierSend(str(qqtAdventureTierSelected))

def qqtReceiveAdventureTier(name, source, message):
    global qqtAdventureTierActual, qqtAdventureTierPending
    if name != '系统' or source != 0 or not message.startswith(qqtAdventureTierPrefix):
        return 0
    parts = message[len(qqtAdventureTierPrefix):].split('|')
    if len(parts) != 5:
        return 1
    for index in (0, 2, 3, 4):
        if not parts[index].isdigit() or len(parts[index]) > 10:
            return 1
    if parts[1] != '-1' and (not parts[1].isdigit() or len(parts[1]) > 2):
        return 1
    account, selected, actual, effective, code = map(long, parts)
    if (account != int(GetLocalUin()) or selected < -1 or selected > 40 or
            actual > 40 or effective > actual or code > 6):
        return 1
    expected = actual
    if selected >= 0:
        expected = min(selected, actual)
    if effective != expected:
        return 1
    qqtAdventureTierByUin[account] = (selected, actual, effective)
    qqtAdventureTierPending = 0
    if not qqtAdventureTierOwnProfile():
        return 1
    qqtAdventureTierActual = int(actual)
    qqtAdventureTierSetPosition(effective)
    for path in (qqtAdventureTierPath, uiPveInfoDlg + '.qqtTierApply', uiPveInfoDlg + '.qqtTierReset'):
        Win_EnableWidget(path, code not in (4, 5))
    if code in (0, 1):
        qqtAdventureTierHint('Lv.%d · %d血，下局生效' % (effective, qqtAdventureTierStats[effective][0]))
    else:
        qqtAdventureTierHint(('', '', '请结束对局后再调整', '档位无效，请重新选择',
                              '服务器暂不支持此功能', '保存失败，请稍后重试',
                              '该档位尚未解锁')[int(code)], 1)
    return 1

def qqtAdventureTierDraw():
    if not qqtAdventureTierOwnProfile():
        return
    # The original pve page is a child at (0,314) of the centered profile.
    x = Win_GetX(uiPlayerInfoDlg) + 92
    y = Win_GetY(uiPlayerInfoDlg) + 314 + 1
    span = 106
    unlocked = 0
    if qqtAdventureTierActual:
        unlocked = span
    selected = qqtAdventureTierSelected * span // max(1, qqtAdventureTierActual)
    qqtRoundBox(x, y + 4, 118, 12, qqtBlueColor(4, 82, 128))
    sc_drawBar(x + 2, y + 6, 114, 8, qqtBlueColor(32, 119, 158))
    if unlocked:
        sc_drawBar(x + 6, y + 6, unlocked, 8, qqtBlueColor(90, 209, 230))
    if selected:
        sc_drawBar(x + 6, y + 8, selected, 4, qqtBlueColor(255, 207, 80))
    sc_drawBar(x + 5 + unlocked, y + 3, 2, 14, qqtBlueColor(231, 253, 255))
    # A narrow thumb needs its own drawing: the common glossy button's
    # innermost border is wider than twelve pixels.
    qqtRoundBox(x + selected, y, 12, 20, qqtBlueColor(121, 66, 8))
    qqtRoundBox(x + selected + 1, y + 1, 10, 18, qqtBlueColor(255, 245, 169))
    sc_drawBar(x + selected + 3, y + 3, 6, 14, qqtBlueColor(255, 207, 69))
    sc_drawBar(x + selected + 5, y + 7, 2, 6, qqtBlueColor(157, 91, 15))

def qqtAdventureTierPanelDraw():
    qqtDrainAdventureNotices()
    # Rebuild the small PVE panel with the current blue UI palette. Keep the
    # original named value widgets and logical coordinates used by the client.
    x = Win_GetX(uiPlayerInfoDlg)
    y = Win_GetY(uiPlayerInfoDlg) + 314
    qqtRoundBox(x + 3, y - 4, 250, 145, qqtBlueColor(4, 91, 146))
    qqtRoundBox(x + 4, y - 3, 248, 143, qqtBlueColor(169, 245, 255))
    qqtRoundBox(x + 6, y - 1, 244, 139, qqtBlueColor(29, 158, 202))
    for top in (24, 44):
        qqtRoundBox(x + 92, y + top, 118, 16, qqtBlueColor(6, 98, 151))
    for top in (64, 83, 103, 122):
        qqtRoundBox(x + 91, y + top - 1, 120, 14, qqtBlueColor(121, 226, 247))
        sc_drawBar(x + 92, y + top, 118, 12, qqtBlueColor(6, 98, 151))

class QQTAdventureTierSlider(TVScroll):
    rect = (92, 1, 118, 20)
    style = 0
    # TVScroll inherits extendstyle=2, which reverses the native thumb.
    # Clear it so the draggable hit area follows the painted gold thumb.
    extendstyle = 0
    pos = 0
    range = 40
    pagesize = -1
    visible = 0
    def OnInit(): Win_SetRange(qqtAdventureTierPath, 40)
    def OnPosChange(): qqtAdventureTierMoved()
    def OnDraw(): qqtAdventureTierDraw()
    class children:
        class blockbtn(TScrollBtn):
            rect = (0, 0, 12, 20)
            bkcolor = (0, 0, 0, 0)
            framescheme = [(-1, -1, -1, -1, -1, -1, -1, -1)]

class QQTAdventureTierApply(TButton):
    rect = (218, 0, 32, 22)
    caption = '应用'
    textsize = 11
    textstyle = dt_center | dt_vcenter
    drawcolor = (255, 255, 255, 255)
    visible = 0
    def OnDraw():
        qqtGlossBox(Win_GetX(uiPlayerInfoDlg) + 218,
                    Win_GetY(uiPlayerInfoDlg) + 314, 32, 22, 0)
    def OnClick(this): qqtAdventureTierToggle()

class QQTAdventureTierReset(QQTAdventureTierApply):
    rect = (218, 118, 32, 22)
    caption = '恢复'
    def OnDraw():
        qqtGlossBox(Win_GetX(uiPlayerInfoDlg) + 218,
                    Win_GetY(uiPlayerInfoDlg) + 432, 32, 22, 0)
    def OnClick(this): qqtAdventureTierApply(1)

class QQTAdventureTierLabel(TLabel, Static):
    rect = (12, 3, 45, 16)
    caption = '等级'
    textsize = 12
    drawcolor = (238, 253, 255, 255)
    textEdgeType = -1

class QQTAdventureCourageLabel(QQTAdventureTierLabel):
    rect = (12, 24, 76, 16)
    caption = '勇气值'

class QQTAdventureLifeLabel(QQTAdventureTierLabel):
    rect = (12, 44, 76, 16)
    caption = '血量'

class QQTAdventureBombLabel(QQTAdventureTierLabel):
    rect = (12, 62, 76, 16)
    caption = '糖泡数量'

class QQTAdventureRecoveryLabel(QQTAdventureTierLabel):
    rect = (12, 81, 76, 16)
    caption = '恢复速度'

class QQTAdventurePowerLabel(QQTAdventureTierLabel):
    rect = (12, 101, 76, 16)
    caption = '威力'

class QQTAdventureSpeedLabel(QQTAdventureTierLabel):
    rect = (12, 120, 76, 16)
    caption = '速度'

class QQTAdventureLevelValue(QQTAdventureTierLabel):
    rect = (61, 3, 27, 16)
    caption = ''
    drawcolor = (255, 245, 169, 255)

class QQTAdventureCourageValue(QQTAdventureTierLabel):
    rect = (100, 25, 118, 16)
    caption = ''

class QQTAdventureLifeValue(QQTAdventureCourageValue):
    rect = (100, 45, 118, 16)
    drawcolor = (255, 245, 169, 255)

qqtAdventureTierPanel = UI.children.playerInfoDlg.children.pveInfoDlg
qqtAdventureTierPanel.rect = (0, 314, 258, 143)
qqtAdventureTierPanel.bkimage = ''
qqtAdventureTierPanel.OnDraw = qqtAdventureTierPanelDraw
qqtAdventureTierChildren = UI.children.playerInfoDlg.children.pveInfoDlg.children
qqtAdventureTierChildren.qqtLevelLabel = QQTAdventureTierLabel
qqtAdventureTierChildren.qqtCourageLabel = QQTAdventureCourageLabel
qqtAdventureTierChildren.qqtLifeLabel = QQTAdventureLifeLabel
qqtAdventureTierChildren.qqtBombLabel = QQTAdventureBombLabel
qqtAdventureTierChildren.qqtRecoveryLabel = QQTAdventureRecoveryLabel
qqtAdventureTierChildren.qqtPowerLabel = QQTAdventurePowerLabel
qqtAdventureTierChildren.qqtSpeedLabel = QQTAdventureSpeedLabel
qqtAdventureTierChildren.pveLevelLabel = QQTAdventureLevelValue
qqtAdventureTierChildren.pveCourage = QQTAdventureCourageValue
qqtAdventureTierChildren.pveLife = QQTAdventureLifeValue
qqtAdventureTierChildren.qqtTierSlider = QQTAdventureTierSlider
qqtAdventureTierChildren.qqtTierApply = QQTAdventureTierApply
qqtAdventureTierChildren.qqtTierReset = QQTAdventureTierReset

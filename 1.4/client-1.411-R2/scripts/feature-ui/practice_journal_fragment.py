# coding: utf-8
# QQT_PRACTICE_JOURNAL_V1
# Python 2.3. Local practice only; no account, room, chat or network writes.
qqtReplaySlot = 1
qqtReplayPending = None
qqtReplayPendingTicks = 0
qqtReplayNote = ''
qqtPracticeManualLatencyLast = None

def qqtDrawPracticeSettingsButton(button, selected, container = None):
    # Draw from the same local rectangles the native UI uses for text and hit
    # testing. A later compact-layout override must move all three together.
    panel = QQTPracticeSettings.rect
    rect = button.rect
    x, y = panel[0] + rect[0], panel[1] + rect[1]
    if container:
        x, y = x + container.rect[0], y + container.rect[1]
    qqtGlossBox(x, y, rect[2], rect[3], selected)

def qqtPracticeSelectLatency(value):
    global qqtPracticeLatencyIndex, qqtPracticePeerLast
    if value < 0 or value > 2000 or not qqtApplyPracticeLatency(value): return 0
    index = qqtPracticeLatencyIndexFor(value)
    if index >= 0: qqtPracticeLatencyIndex = index
    if value: qqtPracticePeerLast = value
    return 1

def qqtPracticeApplyManualLatency():
    global qqtPracticePeerNote, qqtPracticePeerLast
    text = Win_GetText('UI.qqtPracticeSettings.latencyBar.manual').strip()
    if not text or not text.isdigit() or len(text) > 4:
        qqtPracticePeerNote = '请输入 0 至 2000 毫秒的整数'
    else:
        value = int(text)
        if value < 0 or value > 2000:
            qqtPracticePeerNote = '延迟范围：0 至 2000 毫秒'
        elif qqtApplyPracticeLatency(value):
            if value: qqtPracticePeerLast = value
    qqtUpdatePracticeControls()
    Win_SetFocus('UI.game')

class QQTPracticeManualLatencyBar(TStatic):
    rect = (9, 135, 190, 28)
    class children:
        # Keep the legacy updater's path. Its caption is normalized below;
        # only native latency changes refresh the editable digits.
        class value(TLabel, Static):
            rect = (0, 2, 64, 24)
            caption = '延迟：'
            textsize = 14
            textstyle = dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
        class manual(TEdit):
            rect = (65, 3, 47, 22)
            caption = '0'
            maxchar = 4
            bkcolor = (0, 60, 95, 255)
            drawcolor = (255, 255, 255, 255)
            textsize = 16
            textEdgeType = -1
            drawflag = 32
        class unit(TLabel, Static):
            rect = (113, 2, 20, 24)
            caption = 'ms'
            textsize = 14
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
        class apply(TButton):
            rect = (137, 0, 53, 28)
            caption = '应用'
            textsize = 16
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
            def OnDraw(): qqtDrawPracticeSettingsButton(QQTPracticeManualLatencyBar.children.apply, 0, QQTPracticeManualLatencyBar)
            def OnClick(this): qqtPracticeApplyManualLatency()

QQTPracticeSettings.children.latencyBar = QQTPracticeManualLatencyBar
QQTPracticeSettings.children.peerState.caption = ''
QQTPracticeSettings.children.note.caption = '3 无限血/泡  4 重开'

def qqtCompactPracticeSettingsDraw():
    qqtRoundBox(590, 266, 208, 172, qqtBlueColor(125, 234, 255))
    qqtRoundBox(592, 268, 204, 168, qqtBlueColor(4, 96, 144))
    sc_drawBar(599, 401, 190, 28, qqtBlueColor(3, 76, 120))

def qqtCompactPracticeToggleDraw(): qqtGlossBox(700, 484, 97, 27, 0)
def qqtCompactPracticeNextDraw(): qqtGlossBox(590, 484, 105, 27, 1)

QQTPracticeSettings.rect = (590, 266, 208, 172)
QQTPracticeSettings.OnDraw = qqtCompactPracticeSettingsDraw
QQTPracticeSettingsToggle.rect = (700, 484, 97, 27)
QQTPracticeSettingsToggle.OnDraw = qqtCompactPracticeToggleDraw
QQTPracticeNextStage.rect = (590, 484, 105, 27)
QQTPracticeNextStage.OnDraw = qqtCompactPracticeNextDraw

def qqtPracticeHalfHealthDraw(): qqtDrawPracticeSettingsButton(QQTPracticeSettings.children.health, 0)
def qqtPracticeHalfBubblesDraw(): qqtDrawPracticeSettingsButton(QQTPracticeSettings.children.bubbles, 0)
def qqtPracticeHalfPeerDraw(): qqtDrawPracticeSettingsButton(QQTPracticeSettings.children.peer, 0)

QQTPracticeSettings.children.health.rect = (9, 33, 93, 28)
QQTPracticeSettings.children.health.OnDraw = qqtPracticeHalfHealthDraw
QQTPracticeSettings.children.bubbles.rect = (9, 67, 93, 28)
QQTPracticeSettings.children.bubbles.OnDraw = qqtPracticeHalfBubblesDraw
QQTPracticeSettings.children.peer.rect = (9, 101, 93, 28)
QQTPracticeSettings.children.peer.OnDraw = qqtPracticeHalfPeerDraw
QQTPracticeSettings.children.health.textsize = 14
QQTPracticeSettings.children.bubbles.textsize = 14
QQTPracticeSettings.children.peer.textsize = 14

def qqtTogglePracticeExtra(option):
    if not qqtNativeFeatures or not hasattr(qqtNativeFeatures, 'practice_extra_status'): return
    state = qqtNativeFeatures.practice_extra_status()
    qqtNativeFeatures.practice_extra_control(option, not state[option])
    qqtUpdatePracticeControls()
    Win_SetFocus('UI.game')

class QQTPracticeUnlockRegions(TButton):
    rect = (106, 33, 93, 28)
    caption = '区域解锁：关'
    textsize = 14
    textstyle = dt_center | dt_vcenter
    drawcolor = (255, 255, 255, 255)
    def OnDraw(): qqtDrawPracticeSettingsButton(QQTPracticeUnlockRegions, 0)
    def OnClick(this): qqtTogglePracticeExtra(0)

def qqtTogglePracticeMonster(option):
    if not qqtNativeFeatures or not hasattr(qqtNativeFeatures, 'practice_monster_status'): return
    state = qqtNativeFeatures.practice_monster_status()
    qqtNativeFeatures.practice_monster_control(option, not state[option])
    qqtUpdatePracticeControls()
    Win_SetFocus('UI.game')

class QQTPracticeOneCross(QQTPracticeUnlockRegions):
    rect = (106, 67, 93, 28)
    caption = '怪物不动：关'
    def OnDraw(): qqtDrawPracticeSettingsButton(QQTPracticeOneCross, 0)
    def OnClick(this): qqtTogglePracticeMonster(0)

class QQTPracticeBreakHard(QQTPracticeUnlockRegions):
    rect = (106, 101, 93, 28)
    caption = '禁止令：关'
    def OnDraw(): qqtDrawPracticeSettingsButton(QQTPracticeBreakHard, 0)
    def OnClick(this): qqtTogglePracticeMonster(1)

QQTPracticeSettings.children.unlockRegions = QQTPracticeUnlockRegions
QQTPracticeSettings.children.oneCross = QQTPracticeOneCross
QQTPracticeSettings.children.breakHard = QQTPracticeBreakHard

# Carry the three new preferences through the existing native next-stage
# transition, just like health, bubble capacity and the manual latency.
qqtPracticeExtraRestore = None
qqtPracticeAdvanceBeforeExtra = qqtPracticeAdvance

def qqtPracticeAdvance():
    global qqtPracticeExtraRestore
    extra = None
    if qqtNativeFeatures and hasattr(qqtNativeFeatures, 'practice_extra_status'):
        extra = (qqtNativeFeatures.practice_extra_status()[0], 0, 0, 0)
        if hasattr(qqtNativeFeatures, 'practice_monster_status'):
            monster = qqtNativeFeatures.practice_monster_status()
            extra = (extra[0], monster[0], monster[1], 0)
        if hasattr(qqtNativeFeatures, 'practice_bubble_correction_status'):
            extra = (extra[0], extra[1], extra[2], qqtNativeFeatures.practice_bubble_correction_status()[0])
    qqtPracticeAdvanceBeforeExtra()
    if qqtPracticeTransition: qqtPracticeExtraRestore = extra

def qqtJournalResult(code, success):
    global qqtReplayNote
    if code == 0:
        qqtReplayNote = success
    else:
        qqtReplayNote = '操作未完成（%d），请查看练习状态' % code
    Win_SetFocus('UI.game')
    qqtJournalUpdate()

def qqtJournalCheckpoint(restore):
    if not qqtNativeFeatures: return
    if restore:
        code = qqtNativeFeatures.practice_checkpoint_restore(1)
        qqtJournalResult(code, '正在回档，请稍候…')
    else:
        code = qqtNativeFeatures.practice_checkpoint_save(1)
        qqtJournalResult(code, '存档完成（F9 回档）')

def qqtJournalSaveReplay():
    if not qqtNativeFeatures: return
    qqtJournalResult(qqtNativeFeatures.practice_replay_save(qqtReplaySlot),
                     '录像已保存到槽位 %d' % qqtReplaySlot)

def qqtJournalSelect(delta):
    global qqtReplaySlot
    qqtReplaySlot = ((qqtReplaySlot - 1 + delta) % 9) + 1
    qqtJournalUpdate()

def qqtReplaySelect(slot):
    global qqtReplaySlot
    qqtReplaySlot = slot
    qqtReplayBrowserRefresh()

def qqtReplayDescription(slot, info):
    if not info[0]: return '%d  空槽位' % slot
    row = qqtPracticeMapByID(info[1])
    name = '地图 %d' % info[1]
    if row: name = row[2].replace('\n', ' ')
    seconds = info[4] // 1000
    return '%d  %s  %d:%02d  %.1fKB' % (slot, name, seconds // 60,
                                         seconds % 60, info[5] / 1024.0)

def qqtReplayBrowserRefresh():
    if not qqtNativeFeatures: return
    for slot in range(1, 10):
        info = qqtNativeFeatures.practice_replay_info(slot)
        label = qqtReplayDescription(slot, info)
        if slot == qqtReplaySlot: label = '* ' + label
        Win_SetText('UI.qqtReplayBrowser.slot%d' % slot, label)
    Win_SetText('UI.qqtReplayBrowser.status', '选择录像后点击观看；观看期间不能操作角色。')

def qqtOpenReplayBrowser():
    qqtReplayBrowserRefresh()
    Win_ShowWidget('UI.qqtReplayBrowser', 1)
    ui_setCapture('UI.qqtReplayBrowser')

def qqtStartDataReplay():
    global qqtReplayPending, qqtReplayPendingTicks, qqtReplayNote
    if not qqtNativeFeatures: return
    info = qqtNativeFeatures.practice_replay_info(qqtReplaySlot)
    if not info[0]:
        qqtReplayNote = '此槽位没有可用录像'
        Win_SetText('UI.qqtReplayBrowser.status', qqtReplayNote)
        qqtJournalUpdate()
        return
    Win_ShowWidget('UI.qqtReplayBrowser', 0)
    if Win_GetCurScreen() == 'game':
        qqtJournalResult(qqtNativeFeatures.practice_replay_play(qqtReplaySlot), '正在加载录像…')
        return
    if Win_GetCurScreen() != 'selRoom': return
    if not qqtNativeFeatures.practice_character(info[3]): return
    if not qqtNativeFeatures.practice_setup(info[1], 1, info[2], 0): return
    qqtReplayPending = qqtReplaySlot
    qqtReplayPendingTicks = 0
    Win_ShowWidget('UI.qqtPractice', 0)
    DisableEnterRoom()
    sc_beginFreePractice()

def qqtReplayCommand(action):
    state = qqtNativeFeatures.practice_replay_status()
    if action == 0:
        qqtNativeFeatures.practice_replay_stop()
        LeaveGame()
    elif action == -1:
        qqtNativeFeatures.practice_replay_control(state[4], not state[5])
    else:
        qqtNativeFeatures.practice_replay_control(action, 0)
    qqtJournalUpdate()

class QQTJournalPanel(TDlg):
    rect = (590, 86, 208, 170)
    visible = 0
    initlayer = 999999
    def OnDraw():
        qqtRoundBox(590, 86, 208, 170, qqtBlueColor(125, 234, 255))
        qqtRoundBox(592, 88, 204, 166, qqtBlueColor(4, 96, 144))
    class children:
        class title(TLabel, Static):
            rect = (8, 5, 192, 20)
            caption = '存档与数据录像'
            textsize = 16
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
        class save(TButton):
            rect = (8, 30, 90, 28)
            caption = '存档 F5'
            textsize = 16
            textstyle = dt_center | dt_vcenter
            drawcolor = (255, 255, 255, 255)
            textEdgeType = -1
            drawflag = 32
            def OnDraw(): qqtGlossBox(598, 116, 90, 28, 0)
            def OnClick(this): qqtJournalCheckpoint(0)
        class restore(save):
            rect = (110, 30, 90, 28)
            caption = '回档 F9'
            def OnDraw(): qqtGlossBox(700, 116, 90, 28, 0)
            def OnClick(this): qqtJournalCheckpoint(1)
        class previous(save):
            rect = (8, 66, 26, 26)
            caption = '＜'
            def OnDraw(): qqtGlossBox(598, 152, 26, 26, 0)
            def OnClick(this): qqtJournalSelect(-1)
        class following(previous):
            rect = (174, 66, 26, 26)
            caption = '＞'
            def OnDraw(): qqtGlossBox(764, 152, 26, 26, 0)
            def OnClick(this): qqtJournalSelect(1)
        class slot(title):
            rect = (40, 66, 128, 26)
            caption = '录像槽位 1 / 9'
            textsize = 14
        class record(save):
            rect = (8, 98, 192, 28)
            caption = '保存本局数据录像'
            def OnDraw(): qqtGlossBox(598, 184, 192, 28, 0)
            def OnClick(this): qqtJournalSaveReplay()
        class watch(record):
            rect = (8, 132, 192, 28)
            caption = '观看所选录像'
            def OnDraw(): qqtGlossBox(598, 218, 192, 28, 0)
            def OnClick(this): qqtStartDataReplay()
        class status(title):
            rect = (8, 164, 192, 0)
            caption = ''
            textsize = 12
            visible = 0

class QQTReplayBrowser(TDlg):
    rect = (180, 110, 440, 364)
    visible = 0
    initlayer = 999999
    def OnDraw():
        qqtRoundBox(180, 110, 440, 364, qqtBlueColor(125, 234, 255))
        qqtRoundBox(182, 112, 436, 360, qqtBlueColor(4, 96, 144))
    def OnEscape(): Win_ShowWidget('UI.qqtReplayBrowser', 0)
    class children:
        class title(QQTJournalPanel.children.title):
            rect = (10, 8, 420, 22)
            caption = '本地数据录像'
        class watch(QQTJournalPanel.children.record):
            rect = (200, 318, 100, 30)
            caption = '观看'
            def OnDraw(): qqtGlossBox(380, 428, 100, 30, 0)
            def OnClick(this): qqtStartDataReplay()
        class close(watch):
            rect = (314, 318, 100, 30)
            caption = '返回'
            def OnDraw(): qqtGlossBox(494, 428, 100, 30, 0)
            def OnClick(this): Win_ShowWidget('UI.qqtReplayBrowser', 0)
        class status(title):
            rect = (10, 282, 420, 28)
            caption = '选择录像后点击观看'

def qqtMakeReplayRow(slot):
    # The legacy UI classes are Python 2 classic classes. type(name, bases,
    # dict) would create a new-style class and break the native UI builder.
    class ReplayRow(TButton):
        rect = (12, 34 + (slot - 1) * 27, 416, 25)
        caption = '%d  空槽位' % slot
        drawcolor = (255, 255, 255, 255)
        textstyle = dt_vcenter
        def OnClick(this): qqtReplaySelect(slot)
    return ReplayRow
for qqtReplayIndex in range(1, 10):
    setattr(QQTReplayBrowser.children, 'slot%d' % qqtReplayIndex, qqtMakeReplayRow(qqtReplayIndex))

class QQTReplayBar(TDlg):
    rect = (100, 20, 600, 64)
    visible = 0
    initlayer = 999999
    def OnDraw():
        qqtRoundBox(100, 20, 600, 64, qqtBlueColor(4, 96, 144))
        # Playback virtualizes simulation time. The normal UI timer can stay
        # behind its previous epoch, so refresh this bar on the render path.
        qqtReplayBarUpdate()
    class children:
        class status(QQTJournalPanel.children.title):
            rect = (8, 3, 584, 22)
            caption = '数据录像'
        class pause(QQTJournalPanel.children.save):
            rect = (8, 29, 100, 28)
            caption = '暂停'
            def OnDraw(): qqtGlossBox(108, 49, 100, 28, 0)
            def OnClick(this): qqtReplayCommand(-1)
        class normal(pause):
            rect = (118, 29, 100, 28)
            caption = '1倍'
            def OnDraw(): qqtGlossBox(218, 49, 100, 28, 0)
            def OnClick(this): qqtReplayCommand(1)
        class double(pause):
            rect = (228, 29, 100, 28)
            caption = '2倍'
            def OnDraw(): qqtGlossBox(328, 49, 100, 28, 0)
            def OnClick(this): qqtReplayCommand(2)
        class fast(pause):
            rect = (338, 29, 100, 28)
            caption = '4倍'
            def OnDraw(): qqtGlossBox(438, 49, 100, 28, 0)
            def OnClick(this): qqtReplayCommand(4)
        class exit(pause):
            rect = (484, 29, 108, 28)
            caption = '退出回放'
            def OnDraw(): qqtGlossBox(584, 49, 108, 28, 0)
            def OnClick(this): qqtReplayCommand(0)

class QQTReplayOpenButton(QQTPracticeDialog.children.enter):
    rect = (132, 422, 86, 32)
    caption = '本地录像'
    def OnDraw(): qqtGlossBox(152, 502, 86, 32, 0)
    def OnClick(this): qqtOpenReplayBrowser()

QQTPracticeDialog.children.replays = QQTReplayOpenButton
UI.children.qqtJournal = QQTJournalPanel
UI.children.qqtReplayBrowser = QQTReplayBrowser
UI.children.qqtReplayBar = QQTReplayBar

def qqtCheckpointLoading():
    if not qqtNativeFeatures or Win_GetCurScreen() != 'game': return 0
    phase = qqtNativeFeatures.practice_checkpoint_status()[1]
    watching = qqtNativeFeatures.practice_replay_status()[0]
    return phase in (1, 2, 3) and not watching

class QQTRestoreCurtain(TDlg):
    rect = (0, 0, 800, 600)
    visible = 0
    initlayer = 9999999
    darkBG = 0
    def OnDraw():
        # Read the current phase on the draw path: simulation virtual time
        # must never leave a stale curtain covering the restored game.
        if qqtCheckpointLoading():
            sc_drawBar(0, 0, 800, 600, -16777216)
            state = qqtNativeFeatures.practice_checkpoint_loading()
            percent = 0
            if state[2]: percent = min(100, state[1] * 100 // state[2])
            seconds = (state[3] + 999) // 1000
            message = '预计剩余 %d 秒' % seconds
            if qqtNativeFeatures.practice_checkpoint_status()[1] == 3:
                message = '正在校验回档状态…'
            Win_SetText('UI.qqtRestoreCurtain.remaining', message)
            Win_SetText('UI.qqtRestoreCurtain.progress', '回档进度 %d%%' % percent)
            sc_drawBar(200, 340, 400, 6, qqtBlueColor(45, 45, 45))
            if percent: sc_drawBar(200, 340, percent * 4, 6, qqtBlueColor(65, 180, 240))
        else:
            Win_ShowWidget('UI.qqtRestoreCurtain', 0)
    class children:
        class title(TLabel, Static):
            rect = (0, 242, 800, 32)
            caption = '正在回档，请稍候'
            drawcolor = (255, 255, 255, 255)
            textstyle = dt_center | dt_vcenter
            textsize = 20
        class remaining(title):
            rect = (0, 282, 800, 28)
            caption = '正在计算剩余时间…'
            textsize = 16
        class progress(title):
            rect = (0, 358, 800, 24)
            caption = '回档进度 0%'
            textsize = 12

qqtRestoreGameHidden = 0

class QQTRestoreCurtainWatcher(TStatic):
    rect = (0, 0, 1, 1)
    visible = 1
    def OnDraw():
        global qqtRestoreGameHidden
        loading = qqtCheckpointLoading()
        if loading and not qqtRestoreGameHidden:
            Win_ShowWidget('UI.game', 0)
            qqtRestoreGameHidden = 1
        elif not loading and qqtRestoreGameHidden:
            if Win_GetCurScreen() == 'game': Win_ShowWidget('UI.game', 1)
            qqtRestoreGameHidden = 0
        Win_ShowWidget('UI.qqtRestoreCurtain', loading)

UI.children.qqtRestoreCurtain = QQTRestoreCurtain
UI.children.qqtRestoreCurtainWatcher = QQTRestoreCurtainWatcher

# Delayed-bubble previews are drawn by the native client module in the world
# render pass (native/qqt-features-adapted/practice_pending_visual.h): one
# standalone retail bubble visual is drawn immediately before the first world
# character draw, so avatars/monsters paint over it exactly like a native
# bubble. Do not add HUD markers here again: a game-screen TStatic runs after
# the native scene and covers the player. Older payloads may still carry those
# markers, so hide them once per screen entry.
qqtPendingBubbleLegacyScreen = None

def qqtHideLegacyPendingBubbles():
    global qqtPendingBubbleLegacyScreen
    screen = Win_GetCurScreen()
    if screen == qqtPendingBubbleLegacyScreen: return
    qqtPendingBubbleLegacyScreen = screen
    for slot in range(64):
        try: Win_ShowWidget('UI.game.qqtPendingBubble%d' % slot, 0)
        except: pass
    # Drop the native display-only visual as soon as the game screen closes;
    # it must not keep retail animation resources alive across scenes.
    if screen != 'game' and qqtNativeFeatures and hasattr(qqtNativeFeatures, 'practice_pending_visual_release'):
        qqtNativeFeatures.practice_pending_visual_release()

class QQTPracticePendingBubblePump(TStatic):
    rect = (0, 0, 1, 1)
    def OnDraw(): qqtHideLegacyPendingBubbles()

UI.children.qqtPendingBubblePump = QQTPracticePendingBubblePump

# ---------------------------------------------------------------------------
# Practice restart: rebuild the current stage as a fresh real scene.
#
# The compact panel keeps its 208x170 rectangle. The MP4 fragment hides the two
# recording-slot arrows, so the slot row is reused as <slot 136 px> plus a
# 52x26 restart button on the same line, right of the slot text and above the
# record/watch rows. Nothing below is moved: the practice settings panel is
# untouched.
#
# Restart reuses the proven adventure next-stage path (LeaveGame -> wait for the
# scene to close -> practice_setup -> DisableEnterRoom -> sc_beginFreePractice).
# It never replays a position snapshot, never replays recorded input and never
# rebuilds the scene from a journal file.
qqtRestartState = 0          # 0 idle, 1 leaving the scene, 2 building the scene
qqtRestartTicks = 0
qqtRestartTarget = None
# Shared with the MP4 fragment (task 9e278af1): it shows this short note when
# no recording/finalizing work owns the journal note line, so a restart result
# is never hidden behind the recording state.
qqtPracticeRestartNote = ''
qqtRestartNoteTicks = 0
qqtRestartCaption = '重开'
qqtRestartShown = None

# The arrows only changed the data-replay slot; the MP4 fragment already owns
# that row, so keep the layout free of overlapping hit boxes even when the
# native MP4 module is missing and its refresh returns early.
QQTJournalPanel.children.previous.visible = 0
QQTJournalPanel.children.following.visible = 0
QQTJournalPanel.children.slot.rect = (8, 66, 132, 26)

class QQTRestartButton(TButton):
    rect = (144, 66, 60, 26)
    caption = '重开'
    textsize = 14
    textstyle = dt_center | dt_vcenter
    drawcolor = (255, 255, 255, 255)
    textEdgeType = -1
    drawflag = 32
    def OnDraw(): qqtGlossBox(734, 152, 60, 26, 0)
    def OnClick(this): qqtPracticeRestart()

QQTJournalPanel.children.restart = QQTRestartButton

def qqtRestartCaptionRefresh():
    global qqtRestartShown
    if qqtRestartShown == qqtRestartCaption: return
    qqtRestartShown = qqtRestartCaption
    Win_SetText('UI.qqtJournal.restart', qqtRestartCaption)

def qqtRestartNotice(text, caption, ticks):
    # Visible feedback has to live on a real widget: UI.qqtJournal.status is
    # 192x0 and stays invisible. The shared note is read by the MP4 fragment
    # (idle only), the button caption always carries the short restart state,
    # and the practice dialog keeps the reason for its next opening.
    global qqtPracticeRestartNote, qqtRestartNoteTicks, qqtRestartCaption
    qqtPracticeRestartNote = text
    qqtRestartNoteTicks = ticks
    qqtRestartCaption = caption
    qqtRestartCaptionRefresh()
    Win_SetText('UI.qqtJournal.status', text)
    Win_SetText('UI.qqtPractice.status', text)
    Win_SetFocus('UI.game')

def qqtPracticeHint(text, ticks):
    # Reuse the same shared line for the F9 refusal, without touching the
    # restart button caption.
    global qqtPracticeRestartNote, qqtRestartNoteTicks
    qqtPracticeRestartNote = text
    qqtRestartNoteTicks = ticks

def qqtRestartRefuse(text):
    global qqtRestartState, qqtRestartTarget
    qqtRestartState = 0
    qqtRestartTarget = None
    qqtRestartNotice(text, '重开失败', 6000)
    return 0

def qqtRestartModeReset():
    # A new setup starts a new run; the previous run's position snapshot must
    # never be restorable. The native reset only clears the snapshot and
    # requires a new F5, it does not delete the on-disk full journal.
    if not qqtNativeFeatures: return 0
    if not hasattr(qqtNativeFeatures, 'practice_restore_mode_reset'): return 0
    try: return int(qqtNativeFeatures.practice_restore_mode_reset())
    except: return 0

def qqtRestartNativeStatus():
    try: return qqtNativeFeatures.practice_status()
    except: return None

def qqtRestartSceneStatus():
    try: return qqtNativeFeatures.practice_scene_status()
    except: return None

def qqtRestartContext():
    # (active, mapId, level, role) from the real running scene: map is the
    # actual game+0x18 value and level/role come from the current profile, so
    # a full F9 that applied an older profile can never make this UI restart
    # the menu's stale level/role. Missing getter -> None, never a guess.
    if not qqtNativeFeatures: return None
    if not hasattr(qqtNativeFeatures, 'practice_restart_context'): return None
    try:
        context = qqtNativeFeatures.practice_restart_context()
    except:
        return None
    if not context or len(context) < 4: return None
    try:
        return (int(context[0]), int(context[1]), int(context[2]), int(context[3]))
    except:
        return None

def qqtPracticeRestart():
    global qqtRestartState, qqtRestartTicks, qqtRestartTarget
    global qqtPracticeRestartNote, qqtRestartNoteTicks, qqtRestartCaption
    global qqtReplayPending, qqtReplayPendingTicks
    if qqtRestartState: return
    # A new click always starts from a clean note and caption.
    qqtPracticeRestartNote = ''
    qqtRestartNoteTicks = 0
    qqtRestartCaption = '重开'
    qqtRestartCaptionRefresh()
    if not qqtNativeFeatures:
        qqtRestartRefuse('练习模块不可用，无法重开')
        return
    if Win_GetCurScreen() != 'game':
        qqtRestartRefuse('仅练习关卡内可重开')
        return
    practice = qqtRestartNativeStatus()
    if not practice or not practice[0]:
        qqtRestartRefuse('当前不在练习关卡，未重开')
        return
    if qqtPracticeTransition or qqtPracticeRestore:
        qqtRestartRefuse('正在切换关卡，请稍候')
        return
    if hasattr(qqtNativeFeatures, 'practice_checkpoint_status'):
        try:
            if int(qqtNativeFeatures.practice_checkpoint_status()[1]) not in (0, 4):
                qqtRestartRefuse('正在存档或回档，请稍候')
                return
        except: pass
    # The real map/level/role of the running scene, not the stale picker
    # values. Without this getter the level and role cannot be trusted, so the
    # restart is reported unavailable instead of rebuilding another stage.
    context = qqtRestartContext()
    if context is None:
        qqtRestartRefuse('缺少重开上下文接口，未重开')
        return
    if not context[0]:
        qqtRestartRefuse('当前不在练习关卡，未重开')
        return
    mapID = context[1]
    level = context[2]
    role = context[3]
    if mapID < 1 or mapID > 65535:
        qqtRestartRefuse('无法读取当前关卡，未重开')
        return
    # Cross-check against practice_scene_status (same game+0x18 field). A
    # mismatch means the scene is changing; do not build a guessed stage.
    scene = qqtRestartSceneStatus()
    if scene and len(scene) > 3:
        actual = 0
        try:
            if scene[0] and scene[1]: actual = int(scene[3])
        except: actual = 0
        if actual != mapID:
            qqtRestartRefuse('关卡状态不一致，未重开')
            return
    if level < 1 or level > 40:
        qqtRestartRefuse('当前等级无法重开，未重开')
        return
    if role < 1 or role > 255:
        qqtRestartRefuse('当前角色无法重开，未重开')
        return
    adventure = 0
    if practice[1]: adventure = 1
    row = qqtPracticeMapByID(mapID)
    rule = 0
    objectives = None
    if not adventure:
        if not row:
            qqtRestartRefuse('当前地图不在练习目录，未重开')
            return
        rule = qqtPracticeNativeRule(row)
        if not rule:
            qqtRestartRefuse('当前地图规则无法读取，未重开')
            return
        if rule in (3, 6, 13):
            objectives = qqtPracticeObjectiveCells(row)
            if objectives is None:
                qqtRestartRefuse('当前地图目标坐标无法读取，未重开')
                return
    health = bubbles = latency = 0
    extras = None
    if adventure:
        if practice[2]: health = 1
        if practice[3]: bubbles = 1
        if len(practice) > 4:
            try: latency = int(practice[4])
            except: latency = 0
        if hasattr(qqtNativeFeatures, 'practice_extra_status'):
            try:
                extra = qqtNativeFeatures.practice_extra_status()
                extras = (int(extra[0]), 0, 0, 0)
                if hasattr(qqtNativeFeatures, 'practice_monster_status'):
                    monster = qqtNativeFeatures.practice_monster_status()
                    extras = (extras[0], int(monster[0]), int(monster[1]), 0)
                if hasattr(qqtNativeFeatures, 'practice_bubble_correction_status'):
                    extras = (extras[0], extras[1], extras[2], int(qqtNativeFeatures.practice_bubble_correction_status()[0]))
            except: extras = None
    try:
        if not qqtNativeFeatures.practice_character(role):
            qqtRestartRefuse('角色准备失败，未重开')
            return
    except:
        qqtRestartRefuse('角色接口缺失，未重开')
        return
    prefs = (qqtPracticePeerLast, qqtPracticePeerOn, qqtPracticeLatencyIndex,
             Win_GetText('UI.qqtPracticeSettings.latencyBar.manual'), qqtPracticeExpanded)
    qqtRestartTarget = (mapID, adventure, level, rule, objectives,
                        role, health, bubbles, latency, extras, prefs)
    qqtReplayPending = None
    qqtReplayPendingTicks = 0
    # Save the recording segment that covers this run, then continue on the
    # next 50 ms tick: never wait for the encoder on the UI thread.
    if hasattr(qqtNativeFeatures, 'practice_mp4_status'):
        try:
            mp4 = qqtNativeFeatures.practice_mp4_status()
            if mp4 and int(mp4[0]) in (1, 5):
                qqtNativeFeatures.practice_mp4_stop()
        except: pass
    qqtRestartState = 1
    qqtRestartTicks = 0
    qqtPracticeRestartNote = '正在重开…'
    qqtRestartNoteTicks = 0
    qqtRestartCaption = '重开中'
    qqtRestartCaptionRefresh()
    Win_SetText('UI.qqtJournal.status', qqtPracticeRestartNote)
    try:
        LeaveGame()
    except Exception:
        qqtRestartRefuse('无法退出当前关卡，未重开')

def qqtRestartBuild(target):
    global qqtPracticeTransition, qqtPracticeRestore, qqtPracticeStage
    global qqtPracticeExtraRestore
    global qqtRestartState, qqtRestartTicks, qqtPracticeRestartNote
    global qqtRestartCaption, qqtRestartTarget
    if not target or not qqtNativeFeatures:
        qqtRestartRefuse('重开失败：练习模块不可用')
        return 0
    mapID = target[0]
    adventure = target[1]
    level = target[2]
    rule = target[3]
    objectives = target[4]
    configured = 0
    try:
        if not qqtNativeFeatures.practice_character(target[5]):
            qqtRestartRefuse('重开失败：角色准备失败')
            return 0
        if objectives is None:
            configured = qqtNativeFeatures.practice_setup(mapID, adventure, level, rule)
        else:
            configured = qqtNativeFeatures.practice_setup(
                mapID, adventure, level, rule, 2,
                objectives[0], objectives[1], objectives[2], objectives[3])
    except Exception:
        configured = 0
    if not configured:
        qqtRestartRefuse('重开失败：练习规则未被接受')
        return 0
    qqtPracticeTransition = None
    if adventure:
        # The right-hand practice switches are session settings: they are
        # re-applied by the existing restore path once the new scene is live.
        qqtPracticeRestore = (target[6], target[7], target[8])
        if target[9] is not None: qqtPracticeExtraRestore = target[9]
    else:
        qqtPracticeRestore = None
    if adventure and qqtPracticeStages:
        for index in range(len(qqtPracticeStages)):
            if qqtPracticeStages[index][0] == mapID:
                qqtPracticeStage = index
                break
    qqtRestartModeReset()
    qqtRestartTarget = target
    qqtRestartState = 2
    qqtRestartTicks = 0
    qqtPracticeRestartNote = '正在重开…'
    qqtRestartCaption = '重开中'
    qqtRestartCaptionRefresh()
    try:
        DisableEnterRoom()
        sc_beginFreePractice()
    except Exception:
        qqtPracticeRestore = None
        qqtRestartRefuse('重开失败：无法进入练习场景')
        return 0
    return 1

def qqtPracticeRestartTick():
    global qqtRestartState, qqtRestartTicks, qqtRestartTarget, qqtRestartCaption
    global qqtPracticePeerLast, qqtPracticePeerOn, qqtPracticeLatencyIndex
    global qqtPracticeExpanded, qqtPracticeManualLatencyLast
    global qqtPracticeRestartNote, qqtRestartNoteTicks
    if qqtRestartNoteTicks > 0:
        qqtRestartNoteTicks -= 50
        if qqtRestartNoteTicks <= 0:
            qqtRestartNoteTicks = 0
            qqtPracticeRestartNote = ''
            qqtRestartCaption = '重开'
            qqtRestartCaptionRefresh()
    if not qqtRestartState: return
    qqtRestartTicks += 50
    if qqtRestartState == 1:
        if qqtRestartTicks > 10000:
            qqtRestartRefuse('重开超时，请手动退出')
            return
        try: screen = Win_GetCurScreen()
        except: screen = ''
        active = 0
        try: active = qqtNativeFeatures.practice_status()[0]
        except: active = 0
        if screen == 'game' or active: return
        target = qqtRestartTarget
        qqtRestartState = 0
        qqtRestartTarget = None
        qqtRestartBuild(target)
        return
    if qqtRestartState == 2:
        if qqtRestartTicks > 15000:
            qqtRestartRefuse('重开超时，请手动退出')
            return
        try: screen = Win_GetCurScreen()
        except: screen = ''
        if screen != 'game': return
        practice = qqtRestartNativeStatus()
        if not practice or not practice[0]: return
        target = qqtRestartTarget
        context = qqtRestartContext()
        if not context or not context[0] or not target or context[1:4] != (target[0], target[2], target[5]):
            return
        prefs = target[10]
        qqtPracticePeerLast, qqtPracticePeerOn, qqtPracticeLatencyIndex = prefs[:3]
        Win_SetText('UI.qqtPracticeSettings.latencyBar.manual', prefs[3])
        qqtPracticeExpanded = prefs[4]
        qqtPracticeManualLatencyLast = int(practice[4])
        qqtRestartState = 0
        qqtRestartTarget = None
        qqtRestartNotice('已重开', '已重开', 3000)

# Training hotkeys 3/4. The native module only samples top-row digits and
# reports a press edge through a short UI lease; all state changes stay here.
# Native also re-checks active practice, foreground and edit focus at consume
# time, and permit(0) discards an unconsumed press, so a chat box, message box
# or replay cannot receive a delayed action.
def qqtPracticeTrainingEditFocus():
    fn = globals().get('Win_IsEditFocus')
    if not fn: return 1
    try:
        if fn(): return 1
    except:
        return 1
    return 0


def qqtPracticeTrainingFocusPath():
    fn = globals().get('Win_GetFocusPath')
    if not fn: return ''
    try:
        return str(fn())
    except:
        return ''


def qqtPracticeTrainingBusy():
    # practice_replay_status() = (watching, phase, ...). A restore/replay
    # phase other than Idle (0) or Done (4) must block the 3/4 router: the
    # infinite-state change would alter the full-restore hash, and restart
    # already refuses a busy checkpoint. Missing/raising getters fail closed.
    if not qqtNativeFeatures: return 1
    if not hasattr(qqtNativeFeatures, 'practice_replay_status'): return 0
    try:
        state = qqtNativeFeatures.practice_replay_status()
        if int(state[0]): return 1
        phase = int(state[1])
    except:
        return 1
    if phase == 0 or phase == 4: return 0
    return 1


def qqtPracticeTrainingBlocked():
    # This client has no Win_GetCapture getter; UI.SysMsgbox is the shared
    # visible modal path used by the retail and feature message boxes, and
    # edit focus covers chat/search/latency boxes. Fail closed on errors.
    if qqtPracticeTrainingEditFocus(): return 1
    try:
        if Win_IsVisible('UI.SysMsgbox'): return 1
        if Win_IsVisible('UI.qqtPractice'): return 1
    except:
        return 1
    focus = qqtPracticeTrainingFocusPath()
    if focus and (focus.startswith('UI.SysMsgbox') or
                  focus.startswith('UI.qqtPractice')):
        return 1
    return 0


def qqtPracticeTrainingPermit():
    if not qqtNativeFeatures: return 0
    fn = getattr(qqtNativeFeatures, 'practice_training_keys_permit', None)
    if not fn: return 0
    allowed = 0
    try:
        if (Win_GetCurScreen() == 'game' and not qqtPracticeTrainingBlocked()
                and not qqtPracticeTrainingBusy()
                and not globals().get('qqtPracticeTransition')
                and not globals().get('qqtPracticeRestore')
                and not globals().get('qqtRestartState')):
            state = qqtNativeFeatures.practice_status()
            if state[0]: allowed = 1
    except:
        allowed = 0
    try:
        fn(allowed)
    except:
        return 0
    return allowed


def qqtPracticeTrainingReady():
    if not qqtNativeFeatures: return 0
    if Win_GetCurScreen() != 'game': return 0
    if qqtPracticeTrainingBlocked(): return 0
    if qqtPracticeTrainingBusy(): return 0
    # A restart in progress must not race its own settings snapshot.
    if globals().get('qqtRestartState'): return 0
    try:
        state = qqtNativeFeatures.practice_status()
    except:
        return 0
    return int(state[0])


def qqtPracticeTrainingNotice(text, ticks):
    # Self-contained shared note (the MP4 slot row reads it when idle) so the
    # hotkey path cannot depend on another helper being present.
    global qqtPracticeRestartNote, qqtRestartNoteTicks
    qqtPracticeRestartNote = text
    qqtRestartNoteTicks = ticks
    Win_SetText('UI.qqtPractice.status', text)
    Win_SetFocus('UI.game')


def qqtPracticeTrainingToggleInfinite():
    # Combined switch: turn both on when either is off; turn both off only
    # when both are already on. The individual buttons keep their own paths.
    if not qqtPracticeTrainingReady(): return 0
    try:
        state = qqtNativeFeatures.practice_status()
    except:
        return 0
    if not state[1]:
        qqtPracticeTrainingNotice('无限血/泡仅探险练习可用', 3000)
        return 0
    if state[2] and state[3]:
        target = 0
    else:
        target = 1
    try:
        first = qqtNativeFeatures.practice_control(0, target)
        second = qqtNativeFeatures.practice_control(1, target)
        after = qqtNativeFeatures.practice_status()
        health, bubbles = int(after[2]), int(after[3])
    except:
        qqtPracticeTrainingNotice('无限血/泡切换失败', 3000)
        return 0
    if health != target or bubbles != target:
        if not first and not second:
            qqtPracticeTrainingNotice('无限血/泡切换失败', 3000)
        else:
            qqtPracticeTrainingNotice('无限血/泡仅部分生效', 3000)
        qqtUpdatePracticeControls()
        Win_SetFocus('UI.game')
        return 0
    qqtPracticeTrainingNotice(('无限血/泡：关', '无限血/泡：开')[target], 2000)
    qqtUpdatePracticeControls()
    Win_SetFocus('UI.game')
    return 1


def qqtPracticeTrainingRestart():
    if not qqtPracticeTrainingReady(): return 0
    qqtPracticeRestart()
    # The existing restart flow reports its own refusal; only an accepted
    # restart (scene teardown/build started) counts as success here.
    if globals().get('qqtRestartState'): return 1
    return 0


def qqtPracticeTrainingPoll():
    if not qqtNativeFeatures: return
    qqtPracticeTrainingPermit()
    fn = getattr(qqtNativeFeatures, 'practice_training_hotkey', None)
    if not fn: return
    try:
        action = int(fn())
    except:
        return
    if action == 3:
        qqtPracticeTrainingToggleInfinite()
    elif action == 4:
        qqtPracticeTrainingRestart()


def qqtJournalUpdate():
    global qqtReplayPending, qqtReplayPendingTicks, qqtPracticeManualLatencyLast, qqtPracticeExtraRestore
    if not qqtNativeFeatures: return
    qqtPracticeTrainingPoll()
    qqtPracticeRestartTick()
    qqtRestartCaptionRefresh()
    screen = Win_GetCurScreen()
    if screen == 'game':
        Win_SetText('UI.qqtPracticeSettings.latencyBar.value', '延迟：')
        latency = qqtNativeFeatures.practice_status()[4]
        if latency != qqtPracticeManualLatencyLast:
            Win_SetText('UI.qqtPracticeSettings.latencyBar.manual', str(latency))
            qqtPracticeManualLatencyLast = latency
        if hasattr(qqtNativeFeatures, 'practice_extra_status'):
            if qqtPracticeExtraRestore is not None and not qqtPracticeTransition:
                restored = 1
                if not qqtNativeFeatures.practice_extra_control(0, qqtPracticeExtraRestore[0]):
                    restored = 0
                if hasattr(qqtNativeFeatures, 'practice_monster_control'):
                    for option in range(2):
                        if not qqtNativeFeatures.practice_monster_control(option, qqtPracticeExtraRestore[option + 1]):
                            restored = 0
                else: restored = 0
                if len(qqtPracticeExtraRestore) > 3 and hasattr(qqtNativeFeatures, 'practice_bubble_correction_control'):
                    if not qqtNativeFeatures.practice_bubble_correction_control(qqtPracticeExtraRestore[3]):
                        restored = 0
                if restored: qqtPracticeExtraRestore = None
            extra = qqtNativeFeatures.practice_extra_status()
            practice = qqtNativeFeatures.practice_status()
            path = 'UI.qqtPracticeSettings.unlockRegions'
            Win_SetText(path, '区域解锁：' + ('关', '开')[bool(extra[0])])
            Win_ShowWidget(path, practice[0] and practice[1])
            Win_EnableWidget(path, bool(extra[3] & 1))
            monster = (0, 0, 0)
            if hasattr(qqtNativeFeatures, 'practice_monster_status'):
                monster = qqtNativeFeatures.practice_monster_status()
            for option, child, label in ((0, 'oneCross', '怪物不动'), (1, 'breakHard', '禁止令')):
                path = 'UI.qqtPracticeSettings.' + child
                Win_SetText(path, label + '：' + ('关', '开')[bool(monster[option])])
                Win_ShowWidget(path, practice[0] and practice[1])
                Win_EnableWidget(path, bool(monster[2] & (1 << option)))
    else:
        qqtPracticeManualLatencyLast = None
        if not qqtPracticeTransition and not qqtPracticeRestore: qqtPracticeExtraRestore = None
    if qqtReplayPending:
        qqtReplayPendingTicks += 50
        if screen == 'game' and qqtNativeFeatures.practice_checkpoint_status()[4]:
            selected = qqtReplayPending
            qqtReplayPending = None
            qqtNativeFeatures.practice_replay_play(selected)
        elif qqtReplayPendingTicks > 10000:
            qqtReplayPending = None
            Win_SetText('UI.qqtReplayBrowser.status', '录像加载超时，请重新打开。')
    state = qqtNativeFeatures.practice_replay_status()
    watching = screen == 'game' and state[0]
    Win_ShowWidget('UI.qqtReplayBar', watching)
    show = 0
    if screen == 'game' and not watching:
        practice = qqtNativeFeatures.practice_status()
        show = practice[0] and practice[1] and qqtPracticeExpanded
    Win_ShowWidget('UI.qqtJournal', show)
    if show:
        Win_SetText('UI.qqtJournal.slot', '录像槽位 %d / 9' % qqtReplaySlot)
        if qqtReplayNote: Win_SetText('UI.qqtJournal.status', qqtReplayNote)
    if watching:
        Win_ShowWidget('UI.qqtPracticeSettings', 0)
        Win_ShowWidget('UI.qqtPracticeSettingsToggle', 0)
        Win_ShowWidget('UI.qqtPracticeNextStage', 0)
        qqtReplayBarUpdate()

def qqtReplayBarUpdate():
    state = qqtNativeFeatures.practice_replay_status()
    note = '播放中'
    if state[5]: note = '已暂停'
    if state[7]: note = '播放完成，状态校验通过'
    elif state[6]: note = '回放失败（%d），请退出' % state[6]
    Win_SetText('UI.qqtReplayBar.status', '数据回放  %d / %d秒  %d倍  %s' %
                (state[2] // 1000, state[3] // 1000, state[4], note))
    Win_SetText('UI.qqtReplayBar.pause', ('暂停', '继续')[bool(state[5])])

qqtPracticeUpdateBeforeJournal = qqtUpdatePracticeControls
def qqtUpdatePracticeControls():
    qqtPracticeUpdateBeforeJournal()
    qqtJournalUpdate()

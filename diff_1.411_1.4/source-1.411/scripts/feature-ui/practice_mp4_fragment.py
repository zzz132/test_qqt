# coding: utf-8
# QQT_PRACTICE_MP4_V2
# Python 2.3. Local practice MP4 (60 Hz, real game image). No network, no
# account, room or log writes. Loaded after the practice position/journal
# fragment so the record/watch buttons are replaced last.
#
# Native API (implemented in qqtfeatures):
#   practice_mp4_start()      -> 1 accepted / 0 refused (not practice or busy)
#   practice_mp4_stop()       -> 1
#   practice_mp4_status()     -> 11 tuple
#                                (state, submitted, encoded, dropped, anchors,
#                                 rewinds, keyframes, elapsed_ms, bytes,
#                                 last_path_unicode, error_ascii)
#   practice_mp4_open_dir()   -> 1 / 0
#   practice_mp4_keys_permit(allowed) -> 1   # lease for the 1/2 digit hotkeys
#   practice_mp4_keys_status()        -> (permitted, presses, starts, stops,
#                                        blocked, failed, lease_age_ms)
#   practice_restore_mode_status()    -> (needs_save, last_saved_mode, current)
# state: 0 idle, 1 recording, 2 finalizing, 3 error, 4 ready, 5 starting.
# Digit hotkeys (native): 1 starts, 2 stops. They only work while this file
# refreshes the permit lease with no text-edit focus; F5/F9 are unaffected.
# Mark (F5 success) and Rewind (F9 verified success) are driven natively by
# the active restore module; this file only starts/stops and shows the result.
#
# Panel geometry: the status row used to have height 0 (invisible). The compact
# slot row stays short (another task owns its frame and the restart button), so
# the state line is the visible status row and the slot only carries
# "录制中 0:12 / 保存中… / 已保存 / 1开始 2结束".

qqtMp4Note = ''
qqtMp4CheckpointPhase = 0
qqtMp4RestoreWatch = 0
qqtMp4LastState = -1
qqtMp4UiTick = 0
qqtMp4PermitState = -1

qqtMp4StateNames = ('空闲', '录制中', '保存中', '出错', '已完成', '启动中')


def qqtMp4Native():
    if not qqtNativeFeatures: return None
    if not hasattr(qqtNativeFeatures, 'practice_mp4_status'): return None
    return qqtNativeFeatures


def qqtMp4Status():
    native = qqtMp4Native()
    if not native: return None
    try:
        return native.practice_mp4_status()
    except:
        return None


def qqtMp4Busy():
    state = qqtMp4Status()
    if state is None: return 0
    if state[0] == 1 or state[0] == 5: return 1
    return 0


def qqtMp4Clock(ms):
    if ms < 0: ms = 0
    return '%d:%02d' % (ms // 60000, (ms // 1000) % 60)


def qqtMp4Api(name):
    if not qqtNativeFeatures: return None
    if not hasattr(qqtNativeFeatures, name): return None
    return getattr(qqtNativeFeatures, name)


def qqtMp4EditFocus():
    # The retail UI exposes Win_IsEditFocus(); it is the only in-engine signal
    # for chat/latency/level edit boxes. Fail closed when it is unavailable so
    # typing in a chat box can never start or stop a recording.
    fn = globals().get('Win_IsEditFocus')
    if not fn: return 1
    try:
        if fn(): return 1
    except:
        return 1
    return 0


def qqtMp4Permit():
    # Native lease for the 1/2 hotkeys. Refreshed every UI tick (~50 ms) only
    # while the practice game screen is visible and no edit box has focus; a
    # stopped UI pump or a revoked lease also expires it (ttl 350 ms native).
    global qqtMp4PermitState
    permit = qqtMp4Api('practice_mp4_keys_permit')
    if not permit:
        qqtMp4PermitState = -1
        return 0
    allowed = 0
    try:
        if Win_GetCurScreen() == 'game' and not qqtMp4EditFocus():
            practice = qqtNativeFeatures.practice_status()
            if practice[0] and practice[1]: allowed = 1
            else: allowed = 0
    except:
        allowed = 0
    try:
        permit(allowed)
    except:
        allowed = 0
        qqtMp4PermitState = -1
        return 0
    qqtMp4PermitState = allowed
    return allowed


def qqtMp4ToggleRecord():
    global qqtMp4Note
    native = qqtMp4Native()
    if not native:
        qqtMp4Note = '本机未提供 MP4 录制'
        qqtMp4Refresh()
        return
    if qqtMp4Busy():
        native.practice_mp4_stop()
        qqtMp4Note = '正在保存 MP4，请稍候…'
    elif native.practice_mp4_start():
        qqtMp4Note = '录制中：F5 记录锚点，F9 回档成功后剪除失败片段'
    else:
        qqtMp4Note = '无法开始：仅练习场景可录制，或录制忙'
    qqtMp4Refresh()


def qqtMp4OpenFolder():
    global qqtMp4Note
    native = qqtMp4Native()
    if not native:
        qqtMp4Note = '本机未提供 MP4 录制'
        qqtMp4Refresh()
        return
    if not native.practice_mp4_open_dir():
        qqtMp4Note = '无法打开录像目录'
    qqtMp4Refresh()


def qqtMp4CheckpointReason(state, code):
    text = 'F9 未完成（%d）' % code
    if len(state) > 10 and state[10]:
        text = 'F9 未完成（%d）：%s' % (code, state[10])
    return text


def qqtMp4PollCheckpoint():
    # The native side trims the recording only after a verified restore. Surface
    # the refusal instead of hiding a failed F9 behind a normal clip.
    global qqtMp4CheckpointPhase, qqtMp4RestoreWatch, qqtMp4Note
    if not qqtNativeFeatures: return
    if not hasattr(qqtNativeFeatures, 'practice_checkpoint_status'): return
    try:
        state = qqtNativeFeatures.practice_checkpoint_status()
    except:
        return
    phase = state[1]
    was = qqtMp4CheckpointPhase
    qqtMp4CheckpointPhase = phase
    if phase != 0 and was == 0:
        qqtMp4RestoreWatch = 1
        return
    if phase == 0 and qqtMp4RestoreWatch:
        qqtMp4RestoreWatch = 0
        if state[7] == 0:
            qqtMp4Note = '回档完成，录像已剪除失败片段'
        else:
            qqtMp4Note = qqtMp4CheckpointReason(state, state[7])


def qqtMp4ShortError(text):
    text = str(text or '')
    if len(text) > 30: text = text[:30]
    return text


def qqtMp4ModeNeedsSave():
    # Read-only: after a mode switch F9 is refused until an F5 in that mode.
    fn = qqtMp4Api('practice_restore_mode_status')
    if not fn: return 0
    try:
        return int(fn()[0])
    except:
        return 0


def qqtMp4Refresh():
    native = qqtMp4Native()
    if not native: return
    state = qqtMp4Status()
    if state is None: return
    if Win_GetCurScreen() != 'game': return
    recording = state[0] == 1 or state[0] == 5
    saving = state[0] == 2
    if saving:
        Win_SetText('UI.qqtJournal.record', '保存中…')
    elif recording:
        Win_SetText('UI.qqtJournal.record', '结束录像 2')
    else:
        Win_SetText('UI.qqtJournal.record', '开始录像 1')
    practice = qqtNativeFeatures.practice_status()
    Win_EnableWidget('UI.qqtJournal.record', not saving and bool(practice[0] and practice[1]))
    Win_EnableWidget('UI.qqtJournal.watch', 1)
    Win_SetText('UI.qqtJournal.watch', '打开视频目录')
    Win_ShowWidget('UI.qqtJournal.previous', 0)
    Win_ShowWidget('UI.qqtJournal.following', 0)
    # The slot row is short (136 px). Recording/saving always wins; when idle it
    # may carry the restart note another task sets, else only the hotkey hint.
    restart = globals().get('qqtPracticeRestartNote', '')
    if state[0] == 5:
        slot = '● 启动录制…'
    elif recording:
        slot = '● 录制中 %s' % qqtMp4Clock(state[7])
    elif saving:
        slot = '保存中…'
    elif restart:
        if len(restart) <= 22:
            slot = restart
        else:
            slot = '操作未完成'
    elif state[0] == 4:
        if state[8]:
            slot = '已保存 %.1fMB' % (state[8] / 1048576.0)
        else:
            slot = '已保存'
    elif state[0] == 3:
        slot = '录像出错'
    else:
        slot = restart or '1开始 2结束'
    Win_SetText('UI.qqtJournal.slot', slot)
    # The status row is now really visible (rect assigned below); it carries the
    # live state and the short error, never a long explanation.
    error = ''
    if len(state) > 10:
        error = qqtMp4ShortError(state[10])
    if state[0] == 5:
        note = '正在启动录制，请稍候…'
    elif recording:
        note = '录制中 %s；2 结束并保存' % qqtMp4Clock(state[7])
    elif saving:
        note = '正在保存 MP4…'
    elif state[0] == 3:
        if error:
            note = '保存失败：' + error
        else:
            note = 'MP4 保存失败，请重试'
    elif restart:
        note = restart
    elif state[0] == 4:
        note = '已保存；按 1 开始新录制'
    else:
        note = qqtMp4Note or '按 1 开始录制（60 帧）'
        if qqtMp4ModeNeedsSave() and not qqtMp4Note:
            note = '按 1 开始录制；F9 需先按 F5'
    Win_SetText('UI.qqtJournal.status', note)


def qqtMp4Tick():
    # Called from the journal update path (~20 Hz). Nothing here touches the
    # render thread's D3D state and no file IO happens while idle.
    global qqtMp4UiTick, qqtMp4LastState, qqtMp4Note
    qqtMp4Permit()
    qqtMp4PollCheckpoint()
    state = qqtMp4Status()
    if state is None: return
    current = state[0]
    if current == 1 or current == 5:
        practice = qqtNativeFeatures.practice_status()
        if Win_GetCurScreen() != 'game' or not (practice[0] and practice[1]):
            qqtNativeFeatures.practice_mp4_stop()
    if current != qqtMp4LastState:
        qqtMp4LastState = current
        if current == 4:
            qqtMp4Note = 'MP4 已保存'
        if current == 3 and len(state) > 10 and state[10]:
            qqtMp4Note = qqtMp4ShortError(state[10])
    qqtMp4Refresh()


# Chain after the journal fragment: its update runs first (it sets the slot row
# from the data replay wrapper), then the MP4 row/notes override it.
qqtMp4JournalUpdateBefore = qqtJournalUpdate


def qqtJournalUpdate():
    if qqtNativeFeatures: qqtNativeFeatures.practice_status()
    qqtMp4JournalUpdateBefore()
    qqtMp4Tick()


class QQTMp4RecordButton(QQTJournalPanel.children.record):
    caption = '开始录像 1'
    def OnDraw(): qqtGlossBox(598, 180, 192, 24, 0)
    def OnClick(this): qqtMp4ToggleRecord()


class QQTMp4FolderButton(QQTJournalPanel.children.watch):
    caption = '打开视频目录'
    def OnDraw(): qqtGlossBox(598, 207, 192, 24, 0)
    def OnClick(this): qqtMp4OpenFolder()


# Reflow only these three rows so the status line becomes visible inside the
# unchanged 208x170 panel. The slot row (owned by another task) keeps its place.
QQTJournalPanel.children.record = QQTMp4RecordButton
QQTJournalPanel.children.record.rect = (8, 94, 192, 24)
QQTJournalPanel.children.watch = QQTMp4FolderButton
QQTJournalPanel.children.watch.rect = (8, 121, 192, 24)
QQTJournalPanel.children.status.rect = (8, 147, 192, 22)
QQTJournalPanel.children.status.visible = 1

try:
    qqtMp4Refresh()
except:
    qqtMp4Note = 'MP4 面板初始化失败'

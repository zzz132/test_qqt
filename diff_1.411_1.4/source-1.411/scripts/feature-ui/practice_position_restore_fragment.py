# coding: utf-8
# QQT_PRACTICE_POSITION_RESTORE_V1
# Python 2.3. Local practice only. Load AFTER practice_journal_fragment.py.
#
# Adds one compact two-state selector to the existing journal panel title row:
#   完整存档 (legacy F5/F9 checkpoint)  <->  位置回档 (new position-only mode)
# Full (0) is the default and keeps the existing cross-session disk journal.
# The mode is the only new user choice. The restore scope is fixed by product
# decision: local player + monsters that are still alive. There is no scope
# control in the UI and no second set of hotkeys.
#
# Native mode contract (implemented with the restart work, other task):
#   practice_restore_mode_status() -> (needs_save, last_saved_mode, current_mode)
#       last_saved_mode starts at -1; needs_save becomes 1 after a real mode
#       change and returns to 0 after a successful F5 save.
#   practice_restore_mode_reset() -> 1
#       A successful restart setup calls it: the old position snapshot is gone
#       and a new F5 is required, but no disk file is deleted.
# F9 must read needs_save before it touches any journal, otherwise a mode
# switch would replay the previous run's file.
#
# Recording: a position restore breaks the history, so the branch must never
# export a data recording. The UI only mirrors / explains the backend gate;
# the export entry points in features.cpp must refuse on their own.
qqtPositionMode = 0          # default: full checkpoint; 1 = position restore
qqtPositionAppliedMode = -1  # native hotkey router already told about this mode
qqtPositionNote = ''
qqtPositionSeen = None      # last status signature seen by the 50 ms update
qqtPositionNoteSig = None   # signature the current note was produced for

def qqtPositionApi(name):
    if not qqtNativeFeatures: return None
    if not hasattr(qqtNativeFeatures, name): return None
    return getattr(qqtNativeFeatures, name)

def qqtPositionUsable():
    return qqtPositionApi('practice_position_restore_status') is not None

def qqtModeStatusApi(name):
    if not qqtNativeFeatures: return None
    if not hasattr(qqtNativeFeatures, name): return None
    return getattr(qqtNativeFeatures, name)

def qqtModeStatus():
    # (needs_save, last_saved_mode, current_mode); None when this client does
    # not provide the mode journal guard.
    api = qqtModeStatusApi('practice_restore_mode_status')
    if not api: return None
    try: return api()
    except: return None

def qqtModeNeedsSave():
    # 1 the mode changed and F9 must be refused, 0 saved/ready, -1 unknown.
    status = qqtModeStatus()
    if not status: return -1
    try: return int(status[0])
    except: return -1

def qqtModeCurrent():
    status = qqtModeStatus()
    if not status: return -1
    try: return int(status[2])
    except: return -1

def qqtModeResetRun():
    api = qqtModeStatusApi('practice_restore_mode_reset')
    if not api: return 0
    try: return int(api())
    except: return 0

def qqtPositionHintShared(text, ticks):
    # The restarted journal fragment owns the shared short note line that the
    # MP4 fragment prefers while it is idle.
    api = globals().get('qqtPracticeHint')
    if not api: return 0
    try:
        api(text, ticks)
        return 1
    except:
        return 0

def qqtPositionRecordingBlocked():
    status = qqtPositionApi('practice_position_restore_status')
    if not status: return 0
    try: return int(status()[2])
    except: return 0

def qqtPositionSignature(st):
    # Keep Root's existing 13-tuple interface: restores=5, saves=4, monsters=7,
    # dirty=2, lastCode=8. Only read, never re-pack the tuple.
    return tuple(st[:12])

def qqtPositionCodeText(code):
    try: code = int(code)
    except: code = 0
    texts = {1: '位置功能未安装', 2: '非练习模式', 3: '联机/回放中不可用',
             4: '完整存档忙，请稍后', 5: '场景校验失败',
             6: '无快照，请先按 F5', 7: '快照损坏', 8: '怪物范围不符',
             9: '怪物数据不可用', 10: '怪物超过上限', 11: '场景已变化，请重存',
             12: '会话已变化，请重存', 13: '地图已变化，请重存',
             14: '玩家已变化，请重存', 15: '保存时玩家已死',
             16: '玩家当前已死亡', 17: '目标格越界', 18: '目标格被挡住',
             19: '目标格占用未知', 20: '写入被拒绝', 21: '位置校验失败',
             22: '回滚失败', 23: '本分支不可录像', 24: '快照槽位忙'}
    return texts.get(code, '未完成（%d）' % code)

def qqtPositionRefresh(force=0):
    # Called from the existing 50 ms journal update. Refresh only when the
    # native tuple changes, so F5/F9 hotkeys (which bypass the UI buttons)
    # update the note, while an unchanged status cannot overwrite a click note.
    global qqtPositionNote, qqtPositionSeen, qqtPositionNoteSig
    if not qqtPositionUsable():
        qqtPositionNote = ''
        qqtPositionSeen = None
        qqtPositionNoteSig = None
        return
    try:
        st = qqtPositionApi('practice_position_restore_status')()
        sig = qqtPositionSignature(st)
    except:
        return
    if not force and sig == qqtPositionSeen: return
    prev = qqtPositionSeen
    qqtPositionSeen = sig
    if not force and qqtPositionNoteSig == sig: return
    qqtPositionNoteSig = None
    if not qqtPositionMode:
        qqtPositionNote = ''
        return
    try: code = int(st[8])
    except: code = 0
    if code and prev is not None:
        # Prefer the meaningful Chinese reason over a generic saved note.
        qqtPositionNote = qqtPositionCodeText(code)
        return
    if prev is not None:
        try:
            if not code and int(st[5]) > int(prev[5]):
                qqtPositionNote = '已回档·不可录像'
                return
            if not code and int(st[4]) > int(prev[4]):
                qqtPositionNote = '已存快照·怪%d（F9）' % int(st[7])
                return
        except: pass
    if st[1]:
        qqtPositionNote = '快照·怪%d（F9 回档）' % int(st[7])
    else:
        qqtPositionNote = '无快照（F5 保存）'

def qqtSyncPositionHotkey():
    # Push the selected mode to the native hotkey router. Called on toggle and
    # from the existing 50 ms journal update only when the mode changed; there
    # is deliberately no per-frame pump widget. When the native mode is already
    # the selected one the push is skipped, so a fresh entry cannot turn a
    # stored journal into "needs save" just because both defaults disagree.
    global qqtPositionAppliedMode
    qqtPositionAppliedMode = -1
    if qqtModeCurrent() == qqtPositionMode:
        qqtPositionAppliedMode = qqtPositionMode
        return 1
    mode = qqtPositionApi('practice_position_restore_mode')
    if not mode: return 0
    try:
        mode(qqtPositionMode)
        qqtPositionAppliedMode = qqtPositionMode
        return 1
    except:
        return 0

def qqtPositionSyncIfNeeded():
    if qqtPositionAppliedMode != qqtPositionMode:
        qqtSyncPositionHotkey()

def qqtPositionResetSync():
    global qqtPositionAppliedMode
    qqtPositionAppliedMode = -1

def qqtTogglePositionMode():
    global qqtPositionMode, qqtPositionNote
    if not qqtPositionUsable():
        qqtPositionNote = '位置回档在本客户端不可用'
        qqtJournalUpdate()
        return
    qqtPositionMode = 1 - qqtPositionMode
    qqtSyncPositionHotkey()
    # Re-read the position tuple first: its update may rewrite the note, so the
    # mode hint below is set last and stays visible.
    qqtPositionRefresh(1)
    if qqtModeStatus() is None:
        # Safe degrade: no mode journal guard in this client, so the previous
        # save cannot be validated. Never raise, only ask for a fresh F5.
        qqtPositionNote = '缺少模式校验，请先按F5'
        qqtPositionHintShared('本客户端缺少模式校验，请先按F5存档', 6000)
    elif qqtModeNeedsSave() == 1:
        qqtPositionNote = '请先F5存档或重新开始'
        qqtPositionHintShared('请先F5存档或重新开始', 6000)
    qqtJournalUpdate()

def qqtJournalCheckpoint(restore):
    # Overrides the base fragment's function; button callbacks resolve this
    # name at click time, so no other file needs editing.
    global qqtPositionNote, qqtPositionSeen, qqtPositionNoteSig
    # A position teleport breaks the complete-history save. The native gate
    # correctly refuses a new full F5 on that branch, so tell the player the
    # actual remedy instead of repeatedly suggesting an impossible F5.
    if not qqtPositionMode and qqtPositionRecordingBlocked():
        qqtPositionNote = '切回完整请先重开'
        qqtPositionHintShared(qqtPositionNote, 6000)
        Win_SetText('UI.qqtJournal.status', qqtPositionNote)
        Win_SetFocus('UI.game')
        qqtJournalUpdate()
        return
    if restore and qqtModeNeedsSave() == 1:
        # The mode changed after the last save, so the journal on disk belongs
        # to another mode/run. Refuse before any restore or scene rebuild work.
        qqtPositionNote = '请先F5存档或重新开始'
        Win_SetText('UI.qqtJournal.restore', '需先F5')
        Win_SetText('UI.qqtJournal.status', qqtPositionNote)
        qqtPositionHintShared('请先F5存档或重新开始', 6000)
        Win_SetFocus('UI.game')
        qqtJournalUpdate()
        return
    if qqtPositionMode and qqtPositionUsable():
        save = qqtPositionApi('practice_position_restore_save')
        load = qqtPositionApi('practice_position_restore_restore')
        if not save or not load:
            qqtPositionNote = '位置回档接口缺失'
        else:
            if restore:
                code = load(1)
            else:
                code = save(1)
            st = None
            try: st = qqtPositionApi('practice_position_restore_status')()
            except: st = None
            if restore:
                if code == 0: qqtPositionNote = '已回档·不可录像'
                else: qqtPositionNote = '回档：' + qqtPositionCodeText(code)
            elif code == 0:
                if st and st[1]:
                    qqtPositionNote = '已存快照·怪%d（F9）' % int(st[7])
                else:
                    qqtPositionNote = '快照已保存（F9 回档）'
            else:
                qqtPositionNote = '保存：' + qqtPositionCodeText(code)
            if st:
                try:
                    qqtPositionNoteSig = qqtPositionSignature(st)
                    qqtPositionSeen = qqtPositionNoteSig
                except: pass
        # Do not recompute from status here: an unchanged tuple would replace
        # the actual save/restore result with a generic note.
        Win_SetFocus('UI.game')
        qqtJournalUpdate()
        return
    qqtJournalResultCode(restore)

def qqtJournalResultCode(restore):
    # Keep the legacy full-checkpoint behavior untouched.
    if not qqtNativeFeatures: return
    if restore:
        code = qqtNativeFeatures.practice_checkpoint_restore(1)
        qqtJournalResult(code, '正在回档，请稍候…')
    else:
        code = qqtNativeFeatures.practice_checkpoint_save(1)
        qqtJournalResult(code, '存档完成（F9 回档）')

def qqtJournalSaveReplay():
    global qqtReplayNote
    # UI-side refusal; the native export path enforces the same rule and this
    # branch never produces a complete recording.
    if qqtPositionMode or qqtPositionRecordingBlocked():
        qqtReplayNote = '位置回档分支不可录像；请完整回档成功后或换新场景再录'
        qqtJournalUpdate()
        return
    if not qqtNativeFeatures: return
    qqtJournalResult(qqtNativeFeatures.practice_replay_save(qqtReplaySlot),
                     '录像已保存到槽位 %d' % qqtReplaySlot)

# Compact two-state selector: the panel title row becomes a button, so the
# 208x170 panel keeps its geometry.
class QQTJournalModeButton(TButton):
    rect = (104, 4, 96, 22)
    textstyle = dt_center | dt_vcenter
    drawcolor = (255, 255, 255, 255)
    def OnDraw(): qqtGlossBox(694, 90, 96, 22, 0)
    def OnClick(this): qqtTogglePositionMode()

QQTJournalPanel.children.title.rect = (8, 5, 94, 20)
QQTJournalPanel.children.title.caption = '存档与录像'
QQTJournalPanel.children.mode = QQTJournalModeButton

qqtJournalUpdateBeforePosition = qqtJournalUpdate
def qqtJournalUpdate():
    global qqtPositionNote, qqtPositionSeen, qqtPositionNoteSig
    qqtJournalUpdateBeforePosition()
    if not qqtNativeFeatures: return
    if Win_GetCurScreen() != 'game':
        # Re-entry must push the current mode and re-read the native status;
        # the original journal update already runs every 50 ms.
        qqtPositionNote = ''
        qqtPositionSeen = None
        qqtPositionNoteSig = None
        qqtPositionResetSync()
        return
    qqtPositionSyncIfNeeded()
    qqtPositionRefresh()
    practice = qqtNativeFeatures.practice_status()
    show = practice[0] and practice[1] and qqtPracticeExpanded
    if not show: return
    # The 96 px mode button is the only always-visible journal row, so the
    # "mode changed, save first" instruction lives on its caption. The MP4
    # fragment owns UI.qqtJournal.status and the slot row while recording, so
    # neither may carry this state alone.
    needs = qqtModeNeedsSave()
    caption = ('方式：完整', '方式：位置')[bool(qqtPositionMode)]
    if needs == 1:
        if not qqtPositionMode and qqtPositionRecordingBlocked():
            caption = '完整：需重开'
            Win_SetText('UI.qqtJournal.restore', '请重开')
        else:
            caption = ('完整：先F5', '位置：先F5')[bool(qqtPositionMode)]
            Win_SetText('UI.qqtJournal.restore', '需先F5')
    elif needs == 0:
        Win_SetText('UI.qqtJournal.restore', '回档 F9')
    Win_SetText('UI.qqtJournal.mode', caption)
    Win_SetText('UI.qqtJournal.status', qqtPositionNote or qqtReplayNote)
    # When the native MP4 recorder is present, practice_mp4_fragment.py owns
    # this button and sets its caption/enabled state from qqtMp4Refresh().
    # Writing Win_EnableWidget(record, 0) here every 50 ms (position mode is
    # the original default) reaches gameUI!Win_EnableWidget -> 0x10028B84, which sets
    # the disabled bit and clears the native mouse bits (flags &= ~0x63,
    # including pressed 0x2). The actual record-button release handler 0x100043AF only calls
    # OnClick while 0x2 is set, so a real mouse-down/up crossing one update
    # loses the click. The MP4 button never saves data recordings; the old
    # data gate stays in qqtJournalSaveReplay() and in the native export
    # path, so this UI write is no longer needed for protection.
    if not (qqtNativeFeatures and hasattr(qqtNativeFeatures, 'practice_mp4_status')):
        blocked = qqtPositionMode or qqtPositionRecordingBlocked()
        Win_EnableWidget('UI.qqtJournal.record', not blocked)
        if blocked:
            Win_SetText('UI.qqtJournal.record', '本分支不可录像')
        else:
            Win_SetText('UI.qqtJournal.record', '保存本局数据录像')

# coding: utf-8
# QQT_FEATURE_UI_V1

# Keep the native animated banner; its child supplies the rich-text parser.
class QQTBugleGameWords:
    type = 'MULTIEDIT'
    rect = (12, 3, 380, 14)
    captionrect = (0, 0, 380, 14)
    editable = 0
    maxline = 1
    rowspace = 0
    iconflag = 1
    textEdgeType = -1

class QQTBugleGameChildren:
    words = QQTBugleGameWords

UI_children_game.children.broadcastZone.children.speaker.children = QQTBugleGameChildren

def setRecordQQNumber(qqnumber):
    # A recording's owner account must not become a public label either.
    Win_SetText('UI.game.RecordPlayer.QQNumber', '')

class QQTGameAppearanceButton(QQTAppearanceButton):
    # uiGame-specific child; the room keeps the original QQTAppearanceButton.
    pass

UI_children_game.children.qqtAppearance = QQTGameAppearanceButton

# The retail PVE function parent at (620,538,181,64) is drawn by the
# engine. Extend it left to enclose the battle-item overlay; preserve the
# screen coordinates and callbacks of storageBtn and leaveBtn.
class QQTGamePveBackdrop(TStatic):
    rect = (60,0,181,64)
    style = 32768
    pluslayer = 0
    initlayer = 0
    bkimage = 'object/ui/game/dlg_pveFunc.img'

class QQTGamePveAppearanceButton(QQTAppearanceButton):
    rect = (0,36,63,26)
    visible = 0
    initlayer = 1000
    caption = '装扮显示'
    textsize = 12
    textEdgeType = -1
    bkimage = 'object/ui/task/qqt_ui_white_63_26.img'
    framescheme = [(0,0,0,0,0,0,1,1)]
    drawcolor = (18,78,112,255)
    textstyle = dt_center | dt_vcenter
    def OnClick(this): qqtAppearanceOpen()

qqtPveFunc = UI_children_game.children.pveFuncDlg
qqtPveFunc.rect = (560,538,241,64)
qqtPveFunc.bkimage = ''
qqtPveFunc.children.storageBtn.rect = (75,10,95,45)
qqtPveFunc.children.storageBtn.initlayer = 1000
qqtPveFunc.children.leaveBtn.rect = (172,8,52,48)
qqtPveFunc.children.qqtBackdrop = QQTGamePveBackdrop
qqtPveFunc.children.qqtAppearance = QQTGamePveAppearanceButton

def qqtPveRuntimeRect(path, rect):
    x,y,w,h = rect
    Win_SetRect(path, value_channel_winrect, x, y, w, h)
    Win_SetRect(path, value_channel_clientrect, 0, 0, w, h)
    Win_SetRect(path, value_channel_captionrect, 0, 0, w, h)

def qqtApplyGameAppearance(mode=None, runtime=1):
    if mode is None: mode = globals().get('GameType', 0)
    try: adventure = int(mode) != 0
    except (TypeError, ValueError): adventure = 0
    path = None
    if runtime: path = 'UI.game.qqtAppearance'
    qqtAppearanceApplyButton(UI_children_game.children.qqtAppearance, 0, path)
    if runtime:
        parent = 'UI.game.pveFuncDlg'
        if adventure:
            qqtPveRuntimeRect(parent, (560,538,241,64))
            Win_SetImg(parent, '')
        else:
            qqtPveRuntimeRect(parent, (620,538,181,64))
            Win_SetImg(parent, 'object/ui/game/dlg_pveFunc.img')
        # Win_SetRect's winrect uses screen coordinates in this engine.
        qqtPveRuntimeRect(parent+'.storageBtn', (635,548,95,45))
        qqtPveRuntimeRect(parent+'.leaveBtn', (732,546,52,48))
        qqtPveRuntimeRect(parent+'.qqtBackdrop', (620,538,181,64))
        qqtPveRuntimeRect(parent+'.qqtAppearance', (560,574,63,26))
        Win_SetImg(parent+'.qqtBackdrop', 'object/ui/game/dlg_pveFunc.img')
        Win_SetText(parent+'.qqtAppearance', '装扮显示')
        Win_SetImg(parent+'.qqtAppearance', 'object/ui/task/qqt_ui_white_63_26.img')
        Win_ShowWidget(parent+'.qqtBackdrop', adventure)
        Win_ShowWidget(parent+'.qqtAppearance', adventure)
        Win_ShowWidget(path, not adventure)

def qqtWrapGameAppearanceSetMode(original):
    def qqtSetGameModeWithAppearance(mode):
        result = original(mode)
        try:
            qqtApplyGameAppearance(mode)
        except (NameError, AttributeError, TypeError, ValueError):
            pass
        return result
    qqtSetGameModeWithAppearance.qqtAppearanceModeWrapped = 1
    return qqtSetGameModeWithAppearance

def qqtInstallGameAppearanceMode():
    import sys, __main__, __builtin__
    for namespace in (globals(), __main__.__dict__, __builtin__.__dict__):
        original = namespace.get('ui_SetGameMode')
        if original and not getattr(original, 'qqtAppearanceModeWrapped', 0):
            namespace['ui_SetGameMode'] = qqtWrapGameAppearanceSetMode(original)

qqtInstallGameAppearanceMode()

# Show a rejected native save in the game frame without taking input focus.
qqtRecordSaveNoticePath = 'UI.game.qqtRecordSaveNotice'
qqtRecordSaveNoticeTicks = 0

class QQTRecordSaveNotice(TLabel):
    rect = (118, 40, 380, 22)
    visible = 0
    initlayer = 1200
    textsize = 14
    drawcolor = (255, 230, 150, 255)
    textstyle = dt_center | dt_vcenter
    textEdgeType = -1
    caption = '本局录像数据异常，保存失败'

    def OnTimer(this):
        global qqtRecordSaveNoticeTicks
        if Win_GetCurScreen() != 'game': return
        try:
            import qqtfeatures
            failed = qqtfeatures.native_record_save_failed()
        except (ImportError, AttributeError):
            return
        if failed:
            qqtRecordSaveNoticeTicks = 12
            Win_ShowWidget(qqtRecordSaveNoticePath, 1)
        elif qqtRecordSaveNoticeTicks:
            qqtRecordSaveNoticeTicks -= 1
            if not qqtRecordSaveNoticeTicks:
                Win_ShowWidget(qqtRecordSaveNoticePath, 0)

UI_children_game.children.qqtRecordSaveNotice = QQTRecordSaveNotice

# OnInit is a real game-entry callback. Bind the current original in a factory
# closure; never read a mutable global alias from inside the wrapper. On a
# shared-namespace payload re-exec, the wrapper itself is already marked and
# is left in place, so repeated OnInit calls cannot recurse.
def qqtWrapGameAppearanceInit(original):
    def qqtGameAppearanceInit():
        result = original()
        Win_ShowWidget(qqtRecordSaveNoticePath, 0)
        Win_Timer(qqtRecordSaveNoticePath, 250)
        try:
            qqtApplyGameAppearance(globals().get('GameType', 0))
        except (NameError, AttributeError, TypeError, ValueError):
            pass
        return result
    qqtGameAppearanceInit.qqtAppearanceInitWrapped = 1
    return qqtGameAppearanceInit

qqtCurrentGameAppearanceInit = UI_children_game.__dict__.get('OnInit')
if qqtCurrentGameAppearanceInit and not getattr(qqtCurrentGameAppearanceInit, 'qqtAppearanceInitWrapped', 0):
    UI_children_game.OnInit = qqtWrapGameAppearanceInit(qqtCurrentGameAppearanceInit)

# Build the class defaults now; runtime geometry waits for OnInit/ui_SetGameMode.
qqtApplyGameAppearance(globals().get('GameType', 0), 0)

# The game scene has its own rich-text callback namespace. Retail only
# installs these callbacks in the room/lobby modules; preserve its lookup
# until the shared adventure-token wrapper is appended below this payload.
def ui_GetLevelMainPath(point):
    level = Level().getInfo(point)
    return Level().getMainLevel(level[1])

def ui_GetLevelSubPath(point):
    level = Level().getInfo(point)
    return Level().getMinLevel(level[1], level[2])

# Contest exit protection. Native LeaveGame (and the Escape confirm behind
# UI.entry.cancel) destroys the local game scene before the server could reject
# a departure, so an in-progress contest must be stopped *before* those calls.
# The lifecycle predicate lives in the main UI module and is exported through
# __builtin__: these PYC modules do not share one globals dict.
def qqtGameContestExit():
    try:
        import __builtin__
        blocked = getattr(__builtin__, 'qqtEventExitBlocked', None)
        if blocked is None: return ''
        return blocked()
    except (ImportError, AttributeError, TypeError, ValueError, NameError):
        return ''

def qqtGameContestWarn(label):
    try:
        import __builtin__
        warn = getattr(__builtin__, 'qqtEventExitWarn', None)
        if warn is None: return 0
        warn(label)
        return 1
    except (ImportError, AttributeError, TypeError, ValueError, NameError):
        return 0

# Bind the current original in a closure and mark the wrapper: a re-executed
# payload must not wrap itself again, and never look the original up by name.
def qqtWrapGameContestLeave(original):
    def qqtGameContestLeave(*args, **kwargs):
        label = qqtGameContestExit()
        if label:
            qqtGameContestWarn(label)
            return None
        return original(*args, **kwargs)
    qqtGameContestLeave.qqtGameContestLeaveWrapped = 1
    return qqtGameContestLeave

def qqtGameContestRestore():
    # The retail Escape path only hides UI.SysMsgbox. Return the capture to the
    # current scene so the closed warning cannot keep eating game input.
    try:
        import __builtin__
        restore = getattr(__builtin__, 'qqtEventExitRestoreCapture', None)
        if restore is not None: restore()
    except (ImportError, AttributeError, TypeError, ValueError, NameError):
        pass

def qqtWrapGameContestEscape(original):
    def qqtGameContestEscape(*args, **kwargs):
        # Escape still closes a visible native message box first, exactly like
        # the retail callback; otherwise the warning would trap its own box.
        try:
            if Win_IsVisible('UI.SysMsgbox'):
                result = original(*args, **kwargs)
                qqtGameContestRestore()
                return result
        except (NameError, AttributeError, TypeError, ValueError):
            pass
        label = qqtGameContestExit()
        if label:
            qqtGameContestWarn(label)
            return 1
        return original(*args, **kwargs)
    qqtGameContestEscape.qqtGameContestExitWrapped = 1
    return qqtGameContestEscape

def qqtInstallGameContestExit():
    for dialog, name in ((UI_children_game.children.pveFuncDlg, 'leaveBtn'),
                         (UI_children_game.children.playerListDlg, 'leave')):
        target = getattr(dialog.children, name)
        original = target.__dict__.get('OnClick')
        if original and not getattr(original, 'qqtGameContestLeaveWrapped', 0):
            target.OnClick = qqtWrapGameContestLeave(original)
    original = UI_children_game.__dict__.get('OnAccel_OnEscape')
    if original and not getattr(original, 'qqtGameContestExitWrapped', 0):
        UI_children_game.OnAccel_OnEscape = qqtWrapGameContestEscape(original)

qqtInstallGameContestExit()

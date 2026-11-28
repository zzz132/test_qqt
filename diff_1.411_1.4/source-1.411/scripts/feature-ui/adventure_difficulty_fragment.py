# coding: utf-8
# Appended to uiRoom; all choices are acknowledged by the current room actor.
import time as qqtDifficultyTime
try:
    import __builtin__ as qqtDifficultyBuiltins
except ImportError:
    import builtins as qqtDifficultyBuiltins

qqtDifficultyPath = 'UI.room.qqtDifficulty'
qqtDifficultyContext = None
qqtDifficultyState = None
qqtDifficultyRetry = 0
qqtDifficultyBusy = 0
qqtDifficultyError = ''

def qqtDifficultySupported():
    try:
        return qqtNativeFeatures and qqtNativeFeatures.adventure_difficulty_ready()
    except (AttributeError, TypeError, RuntimeError):
        return 0

def qqtReceiveDifficulty(message):
    global qqtDifficultyState, qqtDifficultyBusy, qqtDifficultyError
    if not message.startswith('QQT_DIFFICULTY|'): return 0
    p = message.split('|')
    if len(p) > 1 and p[1] == 'ARM': return 1
    try:
        if (len(p) < 5 or long(p[1]) != long(GetLocalUin()) or int(p[3]) != qqtRoomCurrentID or
            qqtDifficultyContext != (long(GetLocalUin()), qqtRoomCurrentID)): return 1
        if p[2] == 'ERROR' and len(p) == 5:
            if len(p[4]) <= 400 and len(p[4]) % 2 == 0:
                raw = ''.join([chr(int(p[4][i:i+2],16)) for i in range(0,len(p[4]),2)])
                qqtDifficultyError = raw.decode('gbk','replace')[:28].encode('gbk','replace')
                qqtDifficultyBusy = 0
            return 1
        if p[2] != 'STATE' or len(p) not in (13,14): return 1
        values = [long(value) for value in p[3:]]
        # Legacy servers do not advertise a calendar: keep level zero usable,
        # but require the authoritative new flag before selecting a difficulty.
        if len(values) == 10: values.append(0)
        room, instance, revision, owner, mine, selectedMap, gameType, phase, level, contest, opened = values
        if (instance <= 0 or revision < 0 or owner <= 0 or mine <= 0 or
            gameType not in (0,1,2,3,4) or phase not in (1,2,3) or level < 0 or level > 9 or
            contest not in (0,1) or opened not in (0,1)): return 1
        if qqtDifficultyState:
            old = qqtDifficultyState
            if instance < old['instance'] or (instance == old['instance'] and revision < old['revision']): return 1
        qqtDifficultyState = {'instance':instance, 'revision':revision, 'owner':owner, 'mine':mine,
            'map':selectedMap, 'type':gameType, 'phase':phase, 'level':0, 'contest':contest, 'open':0}
        qqtDifficultyBusy = 0
        qqtDifficultyError = ''
    except (ValueError, TypeError, IndexError, OverflowError, UnicodeError):
        pass
    return 1

qqtDifficultyBuiltins.qqtReceiveDifficulty = qqtReceiveDifficulty

# Keep only the authenticated room metadata receiver used by owner handover.
# No difficulty entry, choice, set request or cached multiplier remains usable.
def qqtDifficultyEditable(): return 0

def qqtChooseDifficulty(level): return 0

def qqtDifficultyExperiencePercent(level): return '100'

def qqtDifficultyPaint():
    Win_ShowWidget(qqtDifficultyPath,0)
    Win_ShowWidget('UI.room.qqtDifficultyEntry',0)

def qqtUpdateDifficulty():
    global qqtDifficultyContext, qqtDifficultyState, qqtDifficultyRetry, qqtDifficultyBusy, qqtDifficultyError
    context = (long(GetLocalUin()),qqtRoomCurrentID)
    if context != qqtDifficultyContext:
        qqtDifficultyContext, qqtDifficultyState = context, None
        qqtDifficultyRetry, qqtDifficultyBusy, qqtDifficultyError = 0, 0, ''
    qqtDifficultyPaint()
    if Win_GetCurScreen() != 'room' or not qqtRoomCurrentID: return
    drain = getattr(qqtDifficultyBuiltins,'qqtDrainAdventureNotices',None)
    if drain: drain()
    now = qqtDifficultyTime.time()
    if not qqtDifficultyState and now >= qqtDifficultyRetry and qqtDifficultySupported():
        qqtDifficultyRetry = now + 5
        qqtSendFeatureCommand(1,'/qqt room-options owner-sync 1',context[0])

def qqtOpenDifficulty(): return 0

class QQTDifficultyEntry(QQTRoomFeatureButton):
    visible = 0
    rect = (0,0,1,1)
    def OnClick(this): return 0

class QQTDifficultyDialog(TDlg):
    visible = 0
    rect = (0,0,1,1)
    def OnDraw(): qqtDifficultyPaint()

UI_children_room.children.qqtDifficultyEntry = QQTDifficultyEntry
UI_children_room.children.qqtDifficulty = QQTDifficultyDialog

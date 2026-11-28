# coding: utf-8
# Presentation/clock transport only. Public chat cannot arm a cast or freeze
# a player: the native authenticated receiver owns that state.
import time as qqtPetrificationTime
qqtPetrificationAccount = 0
qqtPetrificationScene = ''
qqtPetrificationNext = 0
qqtPetrificationSyncs = 0
qqtPetrificationSpeechAt = -1000
qqtPetrificationDiagnosticNext = 0
qqtPetrificationDiagnosticLast = ""
qqtPetrificationFreezeNext = 0

class QQTPetrificationNotice(QQTBossSkillNotice):
    warningRoots = ('UI.game.qqtPetrifyWarning',)
    speechRoots = ('UI.game.qqtPetrifySpeech',)
    speechWidth = 220

qqtPetrificationNotice = QQTPetrificationNotice()

def qqtPetrificationPump():
    global qqtPetrificationAccount, qqtPetrificationScene
    global qqtPetrificationNext, qqtPetrificationSyncs
    global qqtPetrificationSpeechAt, qqtPetrificationDiagnosticNext, qqtPetrificationDiagnosticLast
    global qqtPetrificationFreezeNext
    native = globals().get('qqtNativeFeatures')
    if not native or not hasattr(native, 'petrification_sync'):
        return
    account, scene = long(GetLocalUin()), Win_GetCurScreen()
    if account != qqtPetrificationAccount or scene in ('login', 'logo', 'selSect'):
        if qqtPetrificationAccount:
            native.petrification_reset()
        qqtPetrificationAccount = account
        qqtPetrificationNext, qqtPetrificationSyncs = 0, 0
        qqtPetrificationFreezeNext = 0
    if scene != qqtPetrificationScene:
        qqtPetrificationScene = scene
        qqtPetrificationSpeechAt = -1000
        qqtPetrificationDiagnosticNext, qqtPetrificationDiagnosticLast = 0, ''
        qqtPetrificationNext, qqtPetrificationSyncs = 0, 0
    if not account or scene not in ('selRoom', 'room', 'game'):
        return
    now = qqtPetrificationTime.clock()
    if now >= qqtPetrificationNext:
        command = native.petrification_sync()
        if command and qqtSendFeatureCommand(int(scene != 'selRoom'), command, account):
            qqtPetrificationSyncs += 1
            delay = 30
            if qqtPetrificationSyncs < 3: delay = 1
            qqtPetrificationNext = now + delay
        else:
            qqtPetrificationNext = now + 1
    if scene != 'game':
        return
    if now >= qqtPetrificationFreezeNext and hasattr(native, 'petrification_freeze'):
        command = native.petrification_freeze()
        if command: qqtSendFeatureCommand(1, command, account)
        if hasattr(native, 'petrification_slide'):
            command = native.petrification_slide()
            if command: qqtSendFeatureCommand(1, command, account)
        qqtPetrificationFreezeNext = now + 0.15
    if hasattr(native, 'petrification_talks'):
        speech = native.petrification_talks()
        if speech and speech.isdigit(): qqtPetrificationSpeechAt = now
    age = now - qqtPetrificationSpeechAt
    speeches = []
    if age >= 0 and age < 1.8:
        speeches.append(('石化波！！！', age))
    qqtPetrificationNotice.showSpeeches(speeches)
    if now >= qqtPetrificationDiagnosticNext and hasattr(native, 'petrification_diagnostic'):
        diagnostic = native.petrification_diagnostic()
        if diagnostic and diagnostic != qqtPetrificationDiagnosticLast:
            if qqtSendFeatureCommand(1, diagnostic, account): qqtPetrificationDiagnosticLast = diagnostic
        qqtPetrificationDiagnosticNext = now + 5
    names, mine = qqtPetrificationNotice.players(account)
    rows = native.petrification_view()
    warnings = []
    seen = {}
    for row in rows.split('|'):
        fields = row.split(',')
        if len(fields) != 5: continue
        try: pid, phase, seconds, x, y = map(int, fields)
        except (TypeError, ValueError): continue
        if pid < 1 or pid >= 20000 or phase not in (1, 2, 3) or seconds < 1 or seconds > 20: continue
        if pid in seen or len(seen) >= 8: continue
        # Eight reusable labels, keyed separately from the online actor ID.
        slot = len(seen) + 1
        root = 'UI.game.qqtPetrify%d' % slot
        text = '石化 %d' % seconds
        if phase == 1: text = '▼ 石化波 %d' % seconds
        Win_SetText(root, text)
        # A separate label above the nickname, never over the avatar's face.
        markY = y - 108
        if y < 128: markY = y + 12
        Win_SetRect(root, value_channel_winrect, max(0, min(480, x - 60)), markY, 120, 18)
        Win_ShowWidget(root, 1)
        seen[pid] = slot
        if phase == 1:
            if pid == mine:
                warnings.append('你被石化波锁定！%d 秒后石化' % seconds)
            else:
                warnings.append('石化波：%s将在 %d 秒后被石化' % (names.get(pid, '玩家%d' % pid), seconds))
    for slot in range(len(seen) + 1, 9):
        Win_ShowWidget('UI.game.qqtPetrify%d' % slot, 0)
    if warnings: warnings = ['；'.join(warnings)]
    qqtPetrificationNotice.showWarnings(warnings)

class QQTPetrificationPump(TStatic):
    rect = (0, 0, 1, 1)
    def OnDraw(): qqtPetrificationPump()
UI.children.qqtPetrificationPump = QQTPetrificationPump

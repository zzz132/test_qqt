# coding: utf-8
# Appended to uiMain's reviewed Python 2.3 payload, never loaded from a loose
# third-party script. Only a reserved authenticated server source supplies
# full courage; a player's display name alone is not authority.
# Mirrors configs/adventure-progression.xml: the root maxCourage attribute is
# the positive lifetime cap, level 40 keeps its reviewed 47195712785 threshold
# and the debt floor is exactly -47195712785. test-adventure-progress-ui.py
# checks these constants against the XML source of truth.
qqtAdventureProgressPrefix = 'QQT_ADVENTURE_PROGRESS|'
qqtAdventureProgressByUin = {}
qqtAdventureProgressReady = 0
qqtAdventureMaximum = long('10000000000000')
qqtAdventureMinimum = long('-47195712785')
qqtAdventureProgressFieldDigits = (10, 14, 10, 2, 14, 14)
qqtAdventureLegacyMaximum = 428326799
qqtAdventureLevelStep = 100000000

def qqtAdventureNoticeReady():
    if qqtNativeFeatures:
        try:
            return qqtNativeFeatures.adventure_notice_ready()
        except AttributeError:
            pass
    return 0

qqtBlastAdvertised = 0

def qqtAdvertiseBlastWave():
    global qqtBlastAdvertised
    screen = Win_GetCurScreen()
    if screen in ('login', 'selSect'):
        qqtBlastAdvertised = 0
        return
    if qqtBlastAdvertised or screen not in ('selRoom', 'shop', 'room'):
        return
    if qqtNativeFeatures and getattr(qqtNativeFeatures, 'blast_wave_ready', None) and qqtNativeFeatures.blast_wave_ready():
        qqtBlastAdvertised = qqtSendFeatureCommand(screen == 'room', '/qqt blast-wave ready 1')

def qqtDrainAdventureNotices():
    qqtAdvertiseBlastWave()
    petPump = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtPumpRoomPetOperation', None)
    if petPump: petPump()
    if not qqtNativeFeatures:
        return
    try:
        receive = qqtNativeFeatures.adventure_notice
    except AttributeError:
        return
    for unused in range(16):
        message = receive()
        if not message:
            break
        if message.startswith('QQT_BLAST_WAVE_ROOM|1|'):
            receiveRoomBlast = getattr(qqtAdventureNoticeBuiltins, 'qqtReceiveRoomBlastWave', None)
            if receiveRoomBlast is not None:
                receiveRoomBlast(message)
            continue
        if message.startswith('QQT_BLAST_WAVE_EQUIP|1|'):
            receiveBlast = getattr(qqtAdventureNoticeBuiltins, 'qqtBlastEquipStatus', None)
            if receiveBlast: receiveBlast(message)
            continue
        inventory = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtReceiveInventoryPage', None)
        if inventory and inventory(message):
            continue
        if 'qqtReceiveTeamSteps' in globals() and qqtReceiveTeamSteps(message):
            continue
        competitive = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtReceiveTodayCompetitive', None)
        if competitive and competitive(message):
            continue
        preview = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtReceiveRoomPreview', None)
        if preview and preview(message):
            continue
        # Ignore a retired preview from an older server.
        if message.startswith('QQT_SEAT_SPAWN|'):
            continue
        difficulty = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtReceiveDifficulty', None)
        if difficulty and difficulty(message):
            continue
        petResult = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtReceiveRoomPetResult', None)
        if petResult and petResult(message):
            continue
        pet = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtReceiveRoomPetAppearance', None)
        if pet and pet(message):
            continue
        signup = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtReceiveRoomSignup', None)
        if signup and signup(message):
            continue
        if message.startswith('QQT_PET_SALE|'):
            # This queue accepts authenticated server-only private notices.
            record = message.split('|', 2)
            sale = globals().get('qqtUpdatePetSaleMessage')
            if len(record) == 3 and record[1].isdigit() and len(record[1]) <= 10:
                if sale and long(record[1]) == long(GetLocalUin()): sale(record[2])
            continue
        combine = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtReceiveCombineBatch', None)
        if combine and combine(message):
            continue
        purple = getattr(qqtAdventureNoticeBuiltins,'qqtReceivePurpleSubscription',None)
        if purple and purple(message):
            continue
        activities = getattr(globals().get('qqtAdventureNoticeBuiltins'), 'qqtReceiveActivities', None)
        if activities and activities(message):
            continue
        if message.startswith('QQT_PET_SALE|'):
            # Only the authenticated native private-notice queue reaches
            # this path. Ordinary chat callbacks must never deliver sales.
            record = message.split('|', 2)
            sale = globals().get('qqtUpdatePetSaleMessage')
            if len(record) == 3 and record[1].isdigit() and len(record[1]) <= 10:
                if sale and long(record[1]) == long(GetLocalUin()): sale(record[2])
            continue
        if message.startswith('QQT_PET_CODEX|'):
            record = message.split('|', 2)
            codex = getattr(qqtAdventureNoticeBuiltins, 'qqtUpdatePetCodexMessage', None) or globals().get('qqtUpdatePetCodexMessage')
            if len(record) == 3 and record[1].isdigit() and len(record[1]) <= 10:
                if codex and long(record[1]) == long(GetLocalUin()): codex(record[2])
            continue
        today = globals().get('qqtReceiveTodayAdventure')
        if today and today('系统', 0, message):
            continue
        if qqtReceiveFriendTrack('系统', 0, message):
            continue
        if qqtReceiveSpectator('系统', 0, message):
            continue
        if 'qqtReceiveEvent' in globals() and qqtReceiveEvent('系统', 0, message):
            continue
        # Native code accepts only SourceUIN=0 state records from the server.
        if not qqtReceiveAdventureProgress('系统', 0, message):
            qqtReceiveAdventureTier('系统', 0, message)

def qqtEnsureAdventureProgress():
    global qqtAdventureProgressReady
    if qqtAdventureProgressReady:
        return 1
    if qqtNativeFeatures:
        try:
            qqtAdventureProgressReady = qqtNativeFeatures.adventure_progress_ready()
        except AttributeError:
            pass
    return qqtAdventureProgressReady

def qqtUpdateAdventureProfile():
    if not Win_IsVisible(uiPlayerInfoDlg):
        return
    qqtEnsureAdventureProgress()
    detail = GetPlayerDetail()
    account = int(detail.m_dwFriendUin)
    projected = int(detail.m_stGameInfo.m_dwExtPoint)
    progress = qqtAdventureProgressByUin.get(account)
    if progress is not None and progress[1] == projected:
        points, projected, level, minimum, maximum = progress
        Win_SetText(uiPveInfoDlg + '.pveCourage', str(points))
    elif projected < qqtAdventureLegacyMaximum:
        level = int(GetPVEData(projected).m_unLevel)
        Win_SetText(uiPveInfoDlg + '.pveCourage', str(projected))
    else:
        # Never present an encoded DWORD as if it were an account balance.
        level = min(40, 30 + (projected - qqtAdventureLegacyMaximum) // qqtAdventureLevelStep)
        Win_SetText(uiPveInfoDlg + '.pveCourage', '正在读取勇气…')
    Win_SetText(uiPveInfoDlg + '.pveLevelLabel', str(level))
    Win_SetDrawTexRect(uiPveInfoDlg + '.pveLevel', 0, 0, level * 118 // 40, 12)
    if level > 30:
        # The original bar assumes eight bubbles. The supplied level-40
        # attributes allow nine; keep its texture rectangle inside the frame.
        data = GetPVEData(projected)
        Win_SetDrawTexRect(uiPveInfoDlg + '.pveBomb', 0, 0,
                          min(118, int(data.m_unBombNum) * 118 // 9), 12)

def qqtReceiveAdventureProgress(name, source, message):
    if name != '系统' or source != 0 or not message.startswith(qqtAdventureProgressPrefix):
        return 0
    parts = message[len(qqtAdventureProgressPrefix):].split('|')
    if len(parts) != 6:
        return 1
    for index in range(len(parts)):
        part = parts[index]
        digits = part
        if index == 1 and part.startswith('-'):
            digits = part[1:]
        if not digits or digits.strip('0123456789') or len(digits) > qqtAdventureProgressFieldDigits[index]:
            return 1
    account, points, projected, level, minimum, maximum = map(long, parts)
    if (account < 1 or account > long('4294967295') or points < qqtAdventureMinimum or points > qqtAdventureMaximum or
            level > 40 or minimum > max(0, points) or max(0, points) > maximum or maximum > qqtAdventureMaximum or
            projected > qqtAdventureLegacyMaximum + 10 * qqtAdventureLevelStep):
        return 1
    if points < 0 and (level != 0 or minimum != 0 or maximum != 572):
        return 1
    if level < 30:
        if projected != max(0, points) or points >= qqtAdventureLegacyMaximum:
            return 1
    else:
        encodedLevel = min(40, 30 + (projected - qqtAdventureLegacyMaximum) // qqtAdventureLevelStep)
        if projected < qqtAdventureLegacyMaximum or encodedLevel != level:
            return 1
    if len(qqtAdventureProgressByUin) >= 1024 and account not in qqtAdventureProgressByUin:
        qqtAdventureProgressByUin.clear()
    qqtAdventureProgressByUin[account] = (points, projected, level, minimum, maximum)
    qqtEnsureAdventureProgress()
    qqtUpdateAdventureProfile()
    return 1

qqtEnsureAdventureProgress()

try:
    import __builtin__ as qqtAdventureNoticeBuiltins
except ImportError:
    import builtins as qqtAdventureNoticeBuiltins
qqtAdventureNoticeBuiltins.qqtDrainAdventureNotices = qqtDrainAdventureNotices

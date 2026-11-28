# QQT_NEWBIE_NAME_COLORS_V1
# Appended to the legacy Python 2.3 UI modules after the original functions are
# defined. Captain and weekly role colours use the same nickname widgets.

qqtNewbieStaffMask = 0x10000 | 0x20000 | 0x40000 | 0x80000 | 0x100000
qqtNewbieGreen = (50, 255, 107, 255)
qqtNewbieBlue = (59, 155, 255, 255)
qqtNewbiePurple = (180, 92, 255, 255)


def qqtNewbieNameColor(identity):
    if not identity:
        return None
    try:
        identity = long(identity)
    except:
        return None
    if identity < 0:
        return None
    if identity & 0x100000 and not identity & 0x40000:
        return qqtNewbiePurple
    if identity & qqtNewbieStaffMask:
        return None
    if identity & 0x800000:
        return qqtNewbiePurple
    if identity & 0x400000:
        return qqtNewbieBlue
    if identity & 0x200000:
        return qqtNewbieGreen
    return None


def qqtNewbieApplyNameColor(path, identity):
    color = qqtNewbieNameColor(identity)
    if color is None:
        return
    try:
        Win_SetDrawColor(path, color[0], color[1], color[2], color[3])
    except:
        pass


def qqtNewbiePlayerIdentity(index, mode, listPos):
    # The per-UIN lazy lookup can return the local player's identity for a
    # remote UIN on this client. Use the same player-info list record the
    # original player-list renderer already consumed.
    try:
        info = fetch_PlayerInfoInPlayerList(int(index) + int(listPos), int(mode))
        if not info:
            return 0
        return long(info.m_PlayerInfo.m_dwIdentity)
    except:
        return 0


def qqtNewbieWrapUpdatePlayer(original):
    def qqtUpdatePlayerWithNewbieColor():
        original()
        try:
            listPos = myGetPlayerPos()
            for i in range(min(int(defPlayerCnt), len(uins))):
                qqtNewbieApplyNameColor(uiPlayerListDlg + '.playerInfo' + str(i + 1) + '.name',
                                        qqtNewbiePlayerIdentity(i, playerMode, listPos))
        except:
            pass

    qqtUpdatePlayerWithNewbieColor.qqtNewbieColorWrapped = 1
    return qqtUpdatePlayerWithNewbieColor

try:
    if not getattr(updatePlayer, 'qqtNewbieColorWrapped', 0):
        updatePlayer = qqtNewbieWrapUpdatePlayer(updatePlayer)
except:
    pass

def qqtNewbieWrapUpdatePlayer2(original):
    def qqtUpdatePlayer2WithNewbieColor():
        original()
        try:
            listPos = myGetPlayerPos2()
            for i in range(min(int(defPlayerCnt2), len(uins2))):
                qqtNewbieApplyNameColor(uiSelroomPlayerList + '.playerInfo' + str(i + 1) + '.name',
                                        qqtNewbiePlayerIdentity(i, playerMode2, listPos))
        except:
            pass

    qqtUpdatePlayer2WithNewbieColor.qqtNewbieColorWrapped = 1
    return qqtUpdatePlayer2WithNewbieColor

try:
    if not getattr(updatePlayer2, 'qqtNewbieColorWrapped', 0):
        updatePlayer2 = qqtNewbieWrapUpdatePlayer2(updatePlayer2)
except:
    pass

def qqtNewbieWrapNotifyRoomSeatChange(original):
    def qqtNotifyRoomSeatChangeWithNewbieColor(seatIdx):
        original(seatIdx)
        try:
            info = GetSeatInfo(seatIdx)
            qqtNewbieApplyNameColor('UI.room.player' + str(int(seatIdx) + 1) + '.name',
                                    info.player.m_dwIdentity)
        except:
            pass

    qqtNotifyRoomSeatChangeWithNewbieColor.qqtNewbieColorWrapped = 1
    return qqtNotifyRoomSeatChangeWithNewbieColor

try:
    if not getattr(ui_NotifyRoomSeatChange, 'qqtNewbieColorWrapped', 0):
        ui_NotifyRoomSeatChange = qqtNewbieWrapNotifyRoomSeatChange(ui_NotifyRoomSeatChange)
except:
    pass

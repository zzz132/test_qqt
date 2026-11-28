# coding: utf-8
# PVEPLAYER_INFO.m_nPoints is the retail competitive score. Read the real
# courage projection from PLAYER_INFO_IN_ROOM, matched by native player ID;
# never use GAME_BEGIN's optional lowered combat tier as a visible rank.
class QQTAdventureHudBadge(TStatic):
    rect = (0, 60, 25, 25)
    bkimage = ''
    visible = 0

class QQTAdventureHudRibbon(QQTAdventureHudBadge):
    # Low ranks have two independent animated layers on a 20px canvas.
    rect = (0, 60, 20, 20)
    framescheme = [(0, 99, 0, 99, 0, 99, 0, 99)]
    framespeed = 0.15
    loopspeed = 4.0

qqtPveRows = UI_children_game.children.pvePlayerList.children
qqtPveRows.playerInfo0.children.qqtAdventureRank = QQTAdventureHudBadge
qqtPveRows.playerInfo0.children.qqtAdventureRibbon = QQTAdventureHudRibbon
QQTAdventureHudBadge.framescheme = QQTAdventureHudRibbon.framescheme
QQTAdventureHudBadge.framespeed = 0.15
QQTAdventureHudBadge.loopspeed = 4.0
qqtPveRows.playerInfo0.children.playerName.rect = (29, 66, 96, 14)
for qqtPveIndex in range(4):
    # The 25px rank ends at row y=85. Leave a gap before the next portrait.
    getattr(qqtPveRows, 'playerInfo%d' % qqtPveIndex).rect = (0, 80 + 90 * qqtPveIndex, 1, 1)

def qqtAdventureHudLevel(projected):
    projected = long(projected)
    level = 0
    for index in range(len(qqtAdventureTierStats)):
        if projected < qqtAdventureTierStats[index][5]: break
        level = index
    return level

def qqtUpdateAdventureHudBadges(players=None):
    levels = {}
    for seat in range(8):
        try:
            player = GetSeatInfo(seat).player
            if long(player.m_dwUin) > 0:
                levels[int(player.m_nPlayerID)] = qqtAdventureHudLevel(player.m_stGameInfo.m_dwExtPoint)
        except (AttributeError, IndexError, TypeError, ValueError):
            continue
    if players is None:
        players = GetPVEPlayerInfo()
    for index in range(g_DefPlayerCnt):
        ui = 'UI.game.pvePlayerList.playerInfo%d' % index
        Win_ShowWidget(ui + '.levelIcon', 0)
        # Native nested images have their own visibility; hide both explicitly.
        Win_ShowWidget(ui + '.levelIcon.mainLevel', 0)
        Win_ShowWidget(ui + '.levelIcon.minLevel', 0)
        path = ''
        ribbon = ''
        if index < len(players):
            level = levels.get(int(players[index].m_nPlayerID))
            if level is not None:
                path = qqtAdventureIconPath(level)
                ribbon = qqtAdventureChatRibbonPath(level)
        # Clear stale badges on re-entry, departure or missing room metadata.
        Win_SetImg(ui + '.qqtAdventureRank', path)
        Win_ShowWidget(ui + '.qqtAdventureRank', bool(path))
        Win_SetImg(ui + '.qqtAdventureRibbon', ribbon)
        Win_ShowWidget(ui + '.qqtAdventureRibbon', bool(ribbon))

# Retail writes the row portrait before the name/HP and indexes its 23-entry
# g_RoleNameList directly, so a new role such as 200 raises IndexError there
# and aborts the rest of the row loop: that row and later rows keep the last
# game's name/HP/bar and the new player never appears. Keep one core pass in
# the retail row order, resolve the portrait safely, and isolate only the
# optional portrait / rank decoration. Role 200 already owns a native portrait
# through the room UI mapping (uiRoom appends 'xxm_room' for role 200).
qqtAdventurePveRoleIcons = {200: 'xxm_room'}
qqtAdventurePveDecoErrors = (AttributeError, IndexError, KeyError, TypeError,
                             ValueError, OverflowError)

def qqtAdventurePveRoleName(roleID):
    try:
        role = long(roleID)
    except qqtAdventurePveDecoErrors:
        return ''
    names = globals().get('g_RoleNameList')
    if names is not None and 0 <= role < len(names):
        return names[role]
    return qqtAdventurePveRoleIcons.get(role, '')

def qqtAdventureSetPvePortrait(ui, player):
    # Optional decoration. An unknown or damaged role keeps a blank portrait
    # and never borrows another character's face; name/HP are unaffected.
    path = ''
    try:
        name = qqtAdventurePveRoleName(player.m_nRoleID)
        if name:
            path = 'object/ui/room/char/icon_%s.img' % name
        Win_SetImg(ui + '.playerIcon', path)
    except qqtAdventurePveDecoErrors:
        pass

def qqtAdventureSetPveRank(ui, player):
    # Optional decoration; a missing level mapping must not stop the row.
    try:
        Level().setUI(ui, Level().getInfo(player.m_nPoints))
    except qqtAdventurePveDecoErrors:
        pass

def qqtAdventureClearPveRow(ui):
    # A hidden row kept the last game's text; clear it so a later re-show
    # cannot inherit another player's name or end-of-game HP.
    try:
        Win_SetImg(ui + '.playerIcon', '')
    except qqtAdventurePveDecoErrors:
        pass
    Win_SetText(ui + '.playerName', '')
    Win_SetText(ui + '.playerLife', '')

def ui_InitPVEPlayer():
    # One snapshot for the whole batch, same field order as retail. The core
    # name/HP/bar writes are not swallowed: a broken binding must stay visible
    # instead of looking like stale HP from the previous game.
    global g_PVEPlayerCnt, g_PVEPlayerID
    playerInfo = GetPVEPlayerInfo()
    g_PVEPlayerCnt = len(playerInfo)
    g_PVEPlayerID = []
    for index in range(g_PVEPlayerCnt):
        g_PVEPlayerID.append(playerInfo[index].m_nPlayerID)
    print 'Init PvE Player: count=%d, ', g_PVEPlayerID
    for index in range(g_DefPlayerCnt):
        ui = 'UI.game.pvePlayerList.playerInfo%d' % index
        if index >= g_PVEPlayerCnt:
            Win_ShowWidget(ui, 0)
            qqtAdventureClearPveRow(ui)
            continue
        Win_ShowWidget(ui, 1)
        qqtAdventureSetPvePortrait(ui, playerInfo[index])
        Win_SetText(ui + '.playerName', str(playerInfo[index].m_szNickName))
        qqtAdventureSetPveRank(ui, playerInfo[index])
        Win_SetText(ui + '.playerLife', str(playerInfo[index].m_nHP))
        Win_SetStripTotalNum(ui + '.playerLifeLine', playerInfo[index].m_nHP)
        Win_SetStripNum(ui + '.playerLifeLine', playerInfo[index].m_nHP)
        Win_SetStripDestNum(ui + '.playerLifeLine', playerInfo[index].m_nHP)
    qqtUpdateAdventureHudBadges(playerInfo)
    # Reannounce on each real PVE initialization/stage. Navigation may have
    # replaced the transport after the lobby's capability announcement.
    qqtAdventureIconsHello(1)

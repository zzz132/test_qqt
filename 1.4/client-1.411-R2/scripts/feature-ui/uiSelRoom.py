# coding: utf-8
# QQT_FEATURE_UI_V1

# Late lobby player pushes can arrive after the shop replaced its controls.
# These functions only paint native cached data; entering the lobby redraws
# from that cache. Native Win_GetX dereferences missing widgets instead of
# raising a Python exception, interrupting subsequent protocol callbacks.
qqtOriginalLobbyPlayerRefresh = updatePlayer2
qqtOriginalLobbyPlayerMask = maskPlayer2

def qqtLobbyPlayerRefresh():
    if Win_GetCurScreen() != 'selRoom': return
    return qqtOriginalLobbyPlayerRefresh()

def qqtLobbyPlayerMask(begin, end):
    if Win_GetCurScreen() != 'selRoom': return
    return qqtOriginalLobbyPlayerMask(begin, end)

updatePlayer2 = qqtLobbyPlayerRefresh
maskPlayer2 = qqtLobbyPlayerMask

def qqtPlainLobbyChatPanel(original, path):
    # The native panel draws its striped bitmap after its own OnDraw. Draw
    # the plain inset from the text list instead: after the panel artwork,
    # before the original text and scrollbar. Keep the frame and controls.
    class ChatList(original.children.chatList):
        def OnDraw():
            x, y, width, height = Win_GetRect(path, value_channel_winrect)
            if height <= 17: return
            color = -16777216 + 36 * 65536 + 48 * 256 + 58
            # All three native images are 343 pixels wide, independently
            # of the panel's 320-pixel logical width; their frame is h + 1.
            sc_drawBar(x + 1, y + 17, 331, height - 17, color)
            sc_drawBar(x + 340, y + 17, 2, height - 17, color)
    # gameUI enumerates children.__dict__ with PyDict_Items; inherited child
    # declarations are not instantiated. Keep every native child explicitly,
    # including the resize buttons whose arrows also appear in the artwork.
    class Children: pass
    for name in dir(original.children):
        if not name.startswith('__'):
            setattr(Children, name, getattr(original.children, name))
    Children.chatList = ChatList
    class Panel(original):
        children = Children
    return Panel

# Family/private panels inherit the original panel's nested children. Give
# each its own subclass so callbacks cannot accidentally use another tab.
for qqtChatPanelName in ('chatPanel', 'kinchatPanel', 'wisperPanel'):
    qqtChatChildren = UI_children_selRoom.children.chatArea.children
    setattr(qqtChatChildren, qqtChatPanelName, qqtPlainLobbyChatPanel(
        getattr(qqtChatChildren, qqtChatPanelName),
        'UI.selRoom.chatArea.' + qqtChatPanelName))

# Preserve the original tutorial button artwork, caption and hover states.
# Only its action changes: go straight to the practice map picker.
class QQTPracticeEntry(TButton):
    rect = (505, 538, 51, 54)
    bkimage = 'object/ui/selSect/btn_practice.img'
    def OnClick(this):
        if not Win_IsVisible(this): return
        CloseC2CDealDlg(bC2CDealShow)
        qqtOpenPractice(this)
        PlaySound(soundMain, 1)

UI_children_selRoom.children.practiceBtn = QQTPracticeEntry

def qqtPetUseItem():
    global curUseItem
    index = petItemPos + getMyIdx2()
    if index < 0 or index >= len(petItemList):
        return
    PlaySound(soundUI, 1)
    curUseItem = petItemList[index].m_nItemID
    if not itemList.has_key(curUseItem):
        ui_msgBox(2)
        Win_ShowMsgBox('未识别宠物道具 ID:%d，请核对客户端版本。' % curUseItem,
                       '道具信息', 2, 'UI.SysMsgbox', 0)
        return
    # itemCFG's canonical pet skill books are the 80 items 27001..27080.
    # Keep the original confirmation handle and native RaisePet operation;
    # cancellation sends nothing and the server owns the atomic replacement.
    if 27001 <= curUseItem <= 27080:
        message = '学习会消耗1本技能书。\n若已有同等级技能，将覆盖旧技能。\n其他等级和天生技能保留，是否继续？'
    else:
        message = '   您确认要使用宠物道具吗？'
    ui_msgBox(1)
    Win_ShowMsgBox(message, '温馨提示', 0, 'UI.SysMsgbox', -8)

UI_children_selRoom.children.petPan.children.foodDlg.children.petItem0.OnRClick = qqtPetUseItem

qqtOriginalLobbyInit = UI_children_selRoom.__dict__['OnInit']
def qqtPracticeLobbyInit():
    qqtPetSaleSyncAccount()
    global practiceMode, isShowTaskSelDlg
    # Prevent the original first-visit/return flow from reopening the retired
    # tutorial/free-practice choice. The lobby button goes straight to maps.
    practiceMode = 0
    isShowTaskSelDlg = 1
    qqtOriginalLobbyInit()
    saleAccount = globals().get('qqtPetSaleSyncAccount')
    if saleAccount: saleAccount()
    qqtEnsureAdventureProgress()
    qqtAdventureStateEnter()
    Win_ShowWidget(uiTaskSelDlg, 0)
    qqtTryShowWelcomeNotice()
UI_children_selRoom.OnInit = qqtPracticeLobbyInit

qqtOriginalLobbyEnter = UI_children_selRoom.__dict__['OnEnter']
def qqtWelcomeLobbyEnter():
    qqtPetSaleSyncAccount()
    # Native OnEnter is the Return key (chat/password), not scene entry.
    # Use the cached tier here; initialization and explicit profile reads sync.
    qqtOriginalLobbyEnter()
    qqtEnsureAdventureProgress()
    qqtTryShowWelcomeNotice()
UI_children_selRoom.OnEnter = qqtWelcomeLobbyEnter

# Retail art has three slots at a 28-pixel pitch. Only a four-talent pet
# uses the compact layout, with matching four-slot chrome instead of that art.
qqtOriginalPetBaseSkills = UI_children_selRoom.children.petPan.children.baseSkillDlg
qqtPetBaseFourRows = 0

def qqtLayoutPetBaseSkills(hasPet):
    global qqtPetBaseFourRows
    qqtPetBaseFourRows = bool(hasPet) and len(baseSkillIdList) > 3
    path = uiPetPan + '.baseSkillDlg'
    image = qqtOriginalPetBaseSkills.bkimage
    if qqtPetBaseFourRows: image = ''
    Win_SetImg(path, image)
    px, py, pw, ph = Win_GetRect(path, value_channel_winrect)
    for index in range(4):
        x, y, w, h = (20, 18 + index * 28, 73, 22)
        if qqtPetBaseFourRows or index == 3:
            x, y, w, h = (10, 11 + index * 22, 88, 18)
        row = path + '.skill%d' % index
        # WinRect is absolute; caption/client rectangles are local to it.
        # Update all three so text clipping and native hover hitboxes agree.
        Win_SetRect(row, value_channel_winrect, px + x, py + y, w, h)
        Win_SetRect(row, value_channel_clientrect, 0, 0, w, h)
        Win_SetRect(row, value_channel_captionrect, 0, 0, w, h)

def qqtDrawPetBaseSkills():
    if not qqtPetBaseFourRows: return
    x, y, w, h = Win_GetRect(uiPetPan + '.baseSkillDlg', value_channel_winrect)
    # The native image is cleared only in four-row mode; its three old
    # grooves must not be painted over this matching four-row background.
    sc_drawBar(x, y, w, h, -16759432)
    sc_drawBar(x + 2, y + 2, w - 4, h - 4, -4262913)
    sc_drawBar(x + 4, y + 4, w - 8, h - 8, -14057285)
    for index in range(4):
        yy = y + 10 + index * 22
        sc_drawBar(x + 8, yy, 92, 20, -8862737)
        sc_drawBar(x + 9, yy + 1, 90, 18, -14528127)

class QQTPetBaseSkills(qqtOriginalPetBaseSkills):
    OnDraw = qqtDrawPetBaseSkills
    class children(qqtOriginalPetBaseSkills.children):
        class skill0(qqtOriginalPetBaseSkills.children.skill0):
            rect = (20, 18, 73, 22)
            textsize = 12
            textstyle = dt_center | dt_vcenter
        class skill1(skill0):
            rect = (20, 46, 73, 22)
        class skill2(skill0):
            rect = (20, 74, 73, 22)
        class skill3(skill0):
            rect = (10, 77, 88, 18)
            visible = 0
UI_children_selRoom.children.petPan.children.baseSkillDlg = QQTPetBaseSkills

qqtOriginalShowPetInfoDlg = ShowPetInfoDlg
def qqtShowPetInfoDlg(petInfo):
    Win_SetText(uiPetPan + '.baseSkillDlg.skill3', '')
    result = qqtOriginalShowPetInfoDlg(petInfo)
    qqtLayoutPetBaseSkills(1)
    Win_ShowWidget(uiPetPan + '.baseSkillDlg.skill3', len(baseSkillIdList) > 3)
    return result
ShowPetInfoDlg = qqtShowPetInfoDlg

qqtOriginalUpdatePetInfo = UpdatePetInfo
def qqtUpdatePetInfo():
    Win_SetText(uiPetPan + '.baseSkillDlg.skill3', '')
    result = qqtOriginalUpdatePetInfo()
    qqtLayoutPetBaseSkills(bool(result))
    Win_ShowWidget(uiPetPan + '.baseSkillDlg.skill3', bool(result) and len(baseSkillIdList) > 3)
    return result
UpdatePetInfo = qqtUpdatePetInfo

# Private /qqt petcodex replies arrive through the original across-section
# chat renderer. Keep that renderer intact after copying acquisition state
# into the separate codex panel.
qqtOriginalBroadcast = NotifyBroadcast
import __builtin__ as qqtCodexReceiverBuiltins
def qqtPetCodexBroadcast(name, uin, msg):
    if qqtReceiveFriendTrack(name, uin, msg):
        return
    if qqtReceiveSpectator(name, uin, msg):
        return
    if qqtReceiveAdventureTier(name, uin, msg):
        return
    if qqtReceiveAdventureProgress(name, uin, msg):
        return
    if name == '系统' and uin == 0 and qqtReceiveRoomPetResult(msg):
        return
    if name == '系统' and uin == 0 and qqtReceiveWelcomeNotice(msg):
        return
    if name == '系统' and uin == GetLocalUin():
        # uiMain.py owns codex state and may live in a different screen's
        # Python namespace. Do not call a possibly missing local global.
        receiver = getattr(qqtCodexReceiverBuiltins,'qqtUpdatePetCodexMessage',None)
        if receiver and receiver(msg): return
        if msg.startswith('宠物图鉴|'): return
    return qqtOriginalBroadcast(name, uin, msg)
NotifyBroadcast = qqtPetCodexBroadcast

# Sibling controls remain clickable when the native running-room card is
# disabled. Keep the original join/password handlers and all eight card slots.

def qqtScreenPrepareLobby():
    if not qqtScreenCanWatch() or Win_GetCurScreen() != 'selRoom': return
    # A capability reply is unrelated to the player's selected adventure
    # filter/page or whisper target. Refresh only watch controls; invoking the
    # native all-rooms action here discarded the current browsing selection.
    qqtScreenRefreshCards()

def qqtScreenCardClick(slot):
    if not qqtScreenCanWatch() or slot < 0 or slot >= myGetRoomCnt():
        return
    try:
        info = GetRoomInfo(slot, GameType)
        if info.iRoomFlag not in (2, 3):
            return
        qqtScreenWatch(int(info.shRoomLogicalID))
    except (AttributeError, ValueError):
        return

def qqtScreenCardButton(slot, card):
    x, y = card.rect[0] + 9, card.rect[1] + 80
    class Watch(TButton):
        rect = (x, y, 43, 22)
        visible = 0
        caption = '旁观'
        textstyle = dt_center
        drawcolor = (255, 255, 255, 255)
        initlayer = 9000
        def OnClick(this):
            if Win_IsVisible(this): qqtScreenCardClick(slot)
        def OnDraw():
            sc_drawBar(x, y, 43, 22, qqtBlueColor(8, 89, 132))
            sc_drawBar(x + 1, y + 1, 41, 1, qqtBlueColor(140, 231, 255))
    return Watch

for qqtSlot in range(8):
    qqtCard = getattr(UI_children_selRoom.children, 'room' + str(qqtSlot + 1))
    setattr(UI_children_selRoom.children, 'qqtWatch' + str(qqtSlot + 1), qqtScreenCardButton(qqtSlot, qqtCard))

def qqtScreenRefreshCards():
    for slot in range(8):
        show = 0
        if qqtScreenCanWatch() and slot < myGetRoomCnt():
            info = GetRoomInfo(slot, GameType)
            show = info.iRoomFlag in (2, 3)
        Win_ShowWidget('UI.selRoom.qqtWatch' + str(slot + 1), show)

qqtScreenOriginalUpdateRoom = updateRoom
def qqtScreenUpdateRoom():
    qqtScreenOriginalUpdateRoom()
    qqtScreenRefreshCards()
updateRoom = qqtScreenUpdateRoom
import __builtin__
__builtin__.qqtScreenRefreshCards = qqtScreenRefreshCards
__builtin__.qqtScreenPrepareLobby = qqtScreenPrepareLobby

# The original profile formatter already reads the server's 0/1/2/3 presence
# state. Keep its location lines, but display the same three-digit room number
# as the lobby card and use the requested short in-match label.
qqtOriginalPlayerDetail = ui_getPlayerDetail
def ui_getPlayerDetail():
    qqtFillPrivateProfile(qqtOriginalPlayerDetail)
    qqtUpdateAdventureProfile()
    qqtUpdateAdventureTierProfile()
    detail = GetPlayerDetail()
    status = detail.m_bStatus
    if status != 2 and status != 3:
        return
    statePath = uiPlayerInfoDlg + '.state'
    stateText = Win_GetText(statePath)
    if status == 3:
        lines = stateText.split('\n', 1)
        if len(lines) == 2:
            stateText = '游戏中\n' + lines[1]
        else:
            stateText = '游戏中'
    roomID = int(detail.m_sRoomUIID)
    if roomID > 0:
        stateText = stateText.replace('【房间%d】' % roomID,
                                      '【房间%03d】' % roomID, 1)
    Win_SetText(statePath, stateText)

# The original UpdatePetItemUi uses salou.img when itemList lacks the ID,
# then its hover callback hides the description entirely. Preserve the row
# and quantity, but expose the missing identity instead of an unlabeled icon.
qqtPetOriginalItemHover = UI_children_selRoom.children.petPan.children.foodDlg.children.petItem0.__dict__['OnMouseMoveIn']
def qqtPetItemIdentityHover():
    index = petItemPos + getMyIdx2()
    if index >= 0 and index < len(petItemList):
        itemID = petItemList[index].m_nItemID
        if not itemList.has_key(itemID):
            path = uiPetPan + '.description'
            Win_SetText(path, '未识别宠物道具 ID:%d\n客户端缺少名称和图标注册，请核对客户端版本。' % itemID)
            Win_ShowWidget(path, 1)
            winrect = Win_GetRect(Win_GetMyPath(), value_channel_winrect)
            caprect = Win_GetRect(path, value_channel_captionrect)
            Win_Move2Pos(path, winrect[0] + 50, winrect[1] + caprect[3])
            return
    return qqtPetOriginalItemHover()
UI_children_selRoom.children.petPan.children.foodDlg.children.petItem0.OnMouseMoveIn = qqtPetItemIdentityHover

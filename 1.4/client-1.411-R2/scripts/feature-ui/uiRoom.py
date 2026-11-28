# coding: utf-8
# QQT_FEATURE_UI_V1 -- executed in the native Python 2.3 UI namespace.
#
# The native client (Client.exe) never calls this module's functions for room
# chat: it *composes Python source* and runs it with PyRun_SimpleString/Str, e.g.
#     Win_SetColorText('UI.room.chatArea.chatList', '<nick>说: <text>', ...)
# resolved against __main__/__builtin__ (uiRoom.pyc itself imports nothing, so
# the Win_*/RoomChat* names it uses can only come from those namespaces).
# Replacing only this module's globals therefore never intercepted the state
# line, which is why players appeared to "say" QQT_ROOM_STATE.  Install the
# guard on every namespace that can win that lookup, and re-install while the
# room is on screen (the per-screen script namespace is built at run time).
try:
    import __builtin__ as qqtBuiltins
except ImportError:
    import builtins as qqtBuiltins
import sys as qqtSys

try:
    qqtUnicode = unicode
except NameError:
    qqtUnicode = str

try:
    qqtStringTypes = (str, unicode)
except NameError:
    qqtStringTypes = (str,)

qqtRoomStateMarker = 'QQT_ROOM_STATE:'
qqtRoomStateLog = 'qqtfeat.log'
qqtRandomTeams = 0
qqtRandomMap = '关闭'
qqtRoomCurrentID = 0
qqtRoomQueried = 0
qqtRoomLastCommand = ''
qqtRoomStatus = ''
qqtOriginalTeamColors = GetEnableTeamColors
qqtOriginalTeamUI = setTeamColorUI
qqtOriginalRoomMessage = ui_NotifyShowRoomChatMsg
qqtOriginalRoomID = ui_NotifyRoomID
qqtOriginalSetColorText = Win_SetColorText
qqtOriginalKickoutClick = UI_children_room.children.kickOutDlg.children.kickOutBtn.OnClick
qqtKickTargetUIN = 0

def qqtCanRoomKick(targetUIN):
    # GetMyIdentity is a native boolean (also true for referees), not a bitmask.
    # Use real identities and the server-supplied owner flag. Purple diamond
    # is not protection; anti-kick cards/readiness are checked by the server.
    if targetUIN <= 0 or targetUIN == uin:
        return False
    try:
        actor = fetch_PlayerIdentityByUin(uin)
        target = fetch_PlayerIdentityByUin(targetUIN)
        if actor < 0 or target < 0:
            return False
        if actor & 0x40000:
            return True
        if actor & 0x20000:
            return (target & 0x40000) == 0
        return isMaster and (target & 0xe0000) == 0
    except Exception:
        return False

def qqtKickSeatUIN(seatID):
    try:
        if seatID < 0 or seatID > 7:
            return 0
        return getUinbySeatID(seatID)
    except Exception:
        return 0

def qqtWrapKickoutDlg(original):
    def qqtShowKickoutDlg(seatID):
        global qqtKickTargetUIN
        qqtKickTargetUIN = 0
        original(seatID)
        if (not Win_IsVisible('UI.playerInfoDlg') and
              not Win_IsVisible('UI.SysMsgbox') and
              Win_IsVisible('UI.room.kickOutDlg')):
            qqtKickTargetUIN = qqtKickSeatUIN(seatID)
            Win_EnableWidget('UI.room.kickOutDlg.kickOutBtn', qqtCanRoomKick(qqtKickTargetUIN))
    qqtShowKickoutDlg.qqtRoomKickWrapped = 1
    return qqtShowKickoutDlg

if not getattr(ShowKickoutDlg, 'qqtRoomKickWrapped', 0):
    ShowKickoutDlg = qqtWrapKickoutDlg(ShowKickoutDlg)

# --- Adventure room authority -----------------------------------------
# The retail engine exposes the room operations directly:
#   UserClickSeatInRoom(seat, action)   zero-based seat, action 0 = left
#   GetSeatInfo(seat).seatStatus        chr(0) open, chr(1) locked, chr(2) held
#   UserSelMapInRoom(mapID, continueId) real map request, server ack follows
# Seats 5..8 (zero-based 4..7) are painted closed only when the server reports
# seatStatus == 1. The room owner sends the native lock request for open seats;
# the server remains the authority and no local label pretends success.
qqtAdventureRoomState = globals().get('qqtAdventureRoomState')
if qqtAdventureRoomState is None:
    qqtAdventureRoomState = {
        'sent': {},      # seat -> lock attempts already sent for this room
        'busy': 0,       # reentrancy guard around the native delegate
        'entry': 0,      # room screen entry serial, binds a new-room map intent
        'mapIntent': 0,  # ui_createRoomOK observed, default map still pending
        'mapEntry': -1,  # entry serial that owns the pending map intent
        'submitted': 0,  # automatic map requests, diagnostics/tests only
        'wasRoom': 0,
    }
qqtAdventureDefaultMap = 1601

def qqtAdventureMainGlobals():
    # The native room and main screens have separate Python namespaces. The
    # main namespace is reachable from the root UI callback, as the lobby pet
    # payload already relies on; never invent event state when it is missing.
    try:
        callback = getattr(UI, 'OnInit', None)
    except Exception:
        return None
    callback = getattr(callback, 'im_func', callback)
    return getattr(callback, 'func_globals', getattr(callback, '__globals__', None))

def qqtAdventureEventBusy():
    namespace = qqtAdventureMainGlobals()
    if namespace is None:
        return 1
    try:
        if namespace.get('qqtEventPreparing') is not None: return 1
        if namespace.get('qqtEventAutoStart'): return 1
        if namespace.get('qqtEventRun'): return 1
        if namespace.get('qqtEventExpectBegin'): return 1
    except Exception:
        return 1
    return 0

def qqtAdventureContinueID():
    try:
        return int(continueId)
    except (NameError, TypeError, ValueError):
        return 0

def qqtAdventureRoomScreen():
    # Leaving the room clears in-flight bookkeeping. No request can be sent
    # outside the room, so this reset cannot toggle a live seat.
    state = qqtAdventureRoomState
    if Win_GetCurScreen() == 'room':
        state['wasRoom'] = 1
        return 1
    if state.get('wasRoom'):
        state['sent'] = {}
        state['wasRoom'] = 0
    return 0

def qqtRoomSeatStatus(seatID):
    try:
        info = GetSeatInfo(seatID)
    except Exception:
        return -1
    value = getattr(info, 'seatStatus', None)
    try:
        return ord(value)
    except (TypeError, ValueError):
        pass
    try:
        return int(value)
    except (TypeError, ValueError):
        return -1

def qqtRoomPaintAdventureSeat(seatID):
    # Paint only the native room state; never invent a lock icon.
    if seatID < 4 or seatID > 7 or Win_GetCurScreen() != 'room':
        return
    status = qqtRoomSeatStatus(seatID)
    if status < 0:
        return
    image = ''
    if status == 1:
        image = 'object/ui/room/img_roomStop.img'
    Win_SetImg('UI.room.player%d.stop' % (seatID + 1), image)

def qqtAdventureLockSeat(seatID):
    state = qqtAdventureRoomState
    delegate = qqtOriginalSeatClick
    if state['busy'] or not callable(delegate):
        return 0
    state['sent'][seatID] = state['sent'].get(seatID, 0) + 1
    state['busy'] = 1
    try:
        try:
            delegate(seatID, 0)
        finally:
            state['busy'] = 0
    except Exception:
        # The request did not leave this client; keep the next event eligible.
        if state['sent'].get(seatID, 0) > 0:
            state['sent'][seatID] = state['sent'][seatID] - 1
        return 0
    return 1

def qqtAdventureSeatSync(triggerSeat=-1, notified=0):
    # One request per open seat. Only a server seat notification that still
    # reports the seat open may retry once; duplicate notifications therefore
    # cannot toggle a confirmed lock back open.
    state = qqtAdventureRoomState
    if state['busy'] or not qqtAdventureRoomScreen():
        return 0
    if GameType != 2 or not isMaster:
        return 0
    sent = 0
    for seatID in range(4, 8):
        status = qqtRoomSeatStatus(seatID)
        if status == 1 or status == 2:
            state['sent'][seatID] = 0
            continue
        if status != 0:
            continue
        attempts = state['sent'].get(seatID, 0)
        if attempts and not (notified and triggerSeat == seatID):
            continue
        if attempts >= 2:
            continue
        if qqtAdventureLockSeat(seatID):
            sent = sent + 1
    return sent

def qqtAdventureSubmitMap(mapID, continueID):
    # Use the unwrapped native selector: the appended adventure-route fragment
    # rewrites continue IDs, while a new room uses the retail (mapID, 0)
    # request. Display waits for the native/server map reply, never a label.
    submit = globals().get('qqtOriginalUserSelMapInRoom')
    if not callable(submit):
        submit = globals().get('UserSelMapInRoom')
    if not callable(submit):
        return 0
    try:
        submit(mapID, continueID)
        return 1
    except Exception:
        return 0

def qqtAdventureSyncMap():
    state = qqtAdventureRoomState
    if not state['mapIntent']:
        return 0
    if not qqtAdventureRoomScreen():
        return 0
    if state['mapEntry'] < 0:
        state['mapEntry'] = state['entry']
    elif state['mapEntry'] != state['entry']:
        # The pending creation belongs to an earlier room entry.
        state['mapIntent'] = 0
        state['mapEntry'] = -1
        return 0
    if GameType != 2:
        state['mapIntent'] = 0
        state['mapEntry'] = -1
        return 0
    if not isMaster:
        return 0
    if qqtAdventureContinueID() > 0 or qqtAdventureEventBusy():
        # A continued run or the event flow owns this map.
        state['mapIntent'] = 0
        state['mapEntry'] = -1
        return 0
    state['mapIntent'] = 0
    state['mapEntry'] = -1
    state['submitted'] = state['submitted'] + 1
    return qqtAdventureSubmitMap(qqtAdventureDefaultMap, 0)

def qqtAdventureAdoptRoomID():
    qqtAdventureRoomScreen()
    qqtAdventureSyncMap()
    qqtAdventureSeatSync()

def qqtAdventureRoomCreated():
    state = qqtAdventureRoomState
    if Win_GetCurScreen() != 'room':
        # Normal creation precedes the new room screen; nothing was sent yet.
        state['sent'] = {}
    state['mapIntent'] = 1
    state['mapEntry'] = -1
    qqtAdventureAdoptRoomID()

def qqtWrapRoomSeatClick(original):
    def qqtRoomSeatClick(seatID, action):
        # Retail click callbacks pass a zero-based seat and action 0 for left.
        if GameType == 2 and 4 <= seatID <= 7:
            if action == 0:
                # The owner writes the real server lock for open seats. An
                # occupied or already locked seat is never toggled or kicked.
                qqtAdventureSeatSync()
                return
            return original(seatID, action)
        if action == 0 and qqtCanRoomKick(qqtKickSeatUIN(seatID)):
            return ShowKickoutDlg(seatID)
        return original(seatID, action)
    qqtRoomSeatClick.qqtRoomSeatWrapped = 1
    qqtRoomSeatClick.qqtRoomSeatDelegate = original
    return qqtRoomSeatClick

qqtOriginalSeatClick = getattr(UserClickSeatInRoom, 'qqtRoomSeatDelegate', None)
if qqtOriginalSeatClick is None:
    qqtOriginalSeatClick = UserClickSeatInRoom
if not getattr(UserClickSeatInRoom, 'qqtRoomSeatWrapped', 0):
    UserClickSeatInRoom = qqtWrapRoomSeatClick(qqtOriginalSeatClick)

# Preserve the legacy top-level entry points for other room payload consumers.
# The native names remain bound to the factory wrappers, never these delegates.
def qqtRoomSeatClick(seatID, action):
    return UserClickSeatInRoom(seatID, action)

def qqtShowKickoutDlg(seatID):
    return ShowKickoutDlg(seatID)

def qqtWrapRoomSeatChange(original):
    def qqtSeatChange(seatID):
        result = original(seatID)
        qqtAdventureRoomScreen()
        if 4 <= seatID <= 7:
            qqtRoomPaintAdventureSeat(seatID)
        qqtAdventureSeatSync(seatID, 1)
        return result
    qqtSeatChange.qqtSeatChangeWrapped = 1
    return qqtSeatChange

if not getattr(ui_NotifyRoomSeatChange, 'qqtSeatChangeWrapped', 0):
    ui_NotifyRoomSeatChange = qqtWrapRoomSeatChange(ui_NotifyRoomSeatChange)

def qqtRoomRefreshRestrictedSeats():
    if Win_GetCurScreen() != 'room': return
    for seatID in range(4, 8):
        # Do not synthesize a seat notification: other callbacks consume real
        # player records and an empty slot has no player information.
        qqtRoomPaintAdventureSeat(seatID)
    if GameType == 2:
        qqtAdventureSeatSync()

def qqtWrapRoomMapChange(original):
    def qqtMapChange(mapID):
        result = original(mapID)
        qqtAdventureRoomScreen()
        qqtRoomRefreshRestrictedSeats()
        qqtAdventureSyncMap()
        return result
    qqtMapChange.qqtSeatMapWrapped = 1
    return qqtMapChange

if not getattr(ui_NotifyMapChange, 'qqtSeatMapWrapped', 0):
    ui_NotifyMapChange = qqtWrapRoomMapChange(ui_NotifyMapChange)

def qqtWrapRoomSeatInit(original):
    def qqtSeatInit():
        result = original()
        qqtAdventureRoomState['entry'] = qqtAdventureRoomState['entry'] + 1
        qqtAdventureRoomScreen()
        qqtRoomRefreshRestrictedSeats()
        qqtAdventureSyncMap()
        return result
    qqtSeatInit.qqtSeatInitWrapped = 1
    return qqtSeatInit

qqtSeatOriginalInit = UI_children_room.__dict__.get('OnInit')
if qqtSeatOriginalInit and not getattr(qqtSeatOriginalInit, 'qqtSeatInitWrapped', 0):
    UI_children_room.OnInit = qqtWrapRoomSeatInit(qqtSeatOriginalInit)

def qqtWrapRoomCreateOK(original):
    def qqtRoomCreateOK():
        result = original()
        qqtAdventureRoomCreated()
        return result
    qqtRoomCreateOK.qqtRoomCreateWrapped = 1
    qqtRoomCreateOK.qqtRoomCreateDelegate = original
    return qqtRoomCreateOK

qqtOriginalRoomCreateOK = getattr(ui_createRoomOK, 'qqtRoomCreateDelegate', None)
if qqtOriginalRoomCreateOK is None:
    qqtOriginalRoomCreateOK = ui_createRoomOK
if not getattr(ui_createRoomOK, 'qqtRoomCreateWrapped', 0):
    ui_createRoomOK = qqtWrapRoomCreateOK(qqtOriginalRoomCreateOK)

def qqtKickoutClick(this):
    targetUIN = qqtKickSeatUIN(kickOutPlayerID)
    if (Win_IsVisible('UI.playerInfoDlg') or Win_IsVisible('UI.SysMsgbox') or
          not Win_IsVisible('UI.room.kickOutDlg') or targetUIN != qqtKickTargetUIN or
          not qqtCanRoomKick(targetUIN)):
        return
    # All permitted kicks use the same server authority. Native VIP/owner
    # checks must not silently swallow an authorized request. A changed seat
    # requires opening its menu again, rather than kicking the new occupant.
    Win_ShowWidget('UI.room.kickOutDlg', 0)
    qqtSendFeatureCommand(1, '/qqt staff-kick %d' % targetUIN)

UI_children_room.children.kickOutDlg.children.kickOutBtn.OnClick = qqtKickoutClick

def qqtEnableTeamColors():
    if qqtRandomTeams:
        return [1, 2]
    if getMapTypeByID(mapID) in ('bun', 'machine', 'tank'):
        return range(1, 9)
    return qqtOriginalTeamColors()

def qqtTeamColorUI():
    qqtOriginalTeamUI()
    if qqtRandomTeams and not isMeReady and GameType != LootType:
        for i in range(1, 9):
            Win_EnableWidget('UI.room.teamColor%d' % i, i <= 2)

def qqtApplyRoomStatus(message):
    global qqtRandomTeams, qqtRandomMap, qqtRoomStatus
    if qqtUnicode is not str and isinstance(message, qqtUnicode):
        message = message.encode('gbk', 'replace')
    if message.find('房间设置：随机队友=') >= 0:
        qqtRandomTeams = message.find('随机队友=开启') >= 0
        setTeamColorUI()
        if message.find('随机地图=') >= 0:
            qqtRandomMap = message.split('随机地图=', 1)[1].split('。', 1)[0]
        teamState = '关闭'
        if qqtRandomTeams:
            teamState = '开启'
        qqtRoomStatus = '随机队友：' + teamState + '    随机地图：' + qqtRandomMap
        Win_SetText('UI.room.qqtOptions.status', qqtRoomStatus)

def qqtIsText(value):
    return isinstance(value, qqtStringTypes)

def qqtRoomStatePayload(message):
    """Return the state payload of a QQT_ROOM_STATE line, else None."""
    if not qqtIsText(message):
        return None
    if message.find(qqtRoomStateMarker) < 0:
        return None
    return message.split(qqtRoomStateMarker, 1)[1]

def qqtApplyRoomStateLine(message):
    global qqtLogSuppressed
    payload = qqtRoomStatePayload(message)
    if payload is None:
        return False
    qqtLogSuppressed = qqtLogSuppressed + 1
    if qqtLogSuppressed == 1:
        qqtWriteRoomStateLog('intercepted room state line')
    qqtApplyRoomStatus(payload)
    return True

def qqtRoomMessage(flag, color, message):
    if qqtApplyRoomStateLine(message):
        return
    # Room text has no authenticated sender here. Codex replies must use the
    # private across-section callback (system name AND our own UIN), not text
    # copied from another player's room chat.
    qqtApplyRoomStatus(message)
    if (message.find('只有房主可以在准备阶段更改设置') >= 0 or
          message.find('房间设置失败') >= 0 or
          message.find('请手动选择一张地图') >= 0 or
          message.find('随机队友用于竞技房间') >= 0 or
          message.find('探险房间请选择探险随机') >= 0):
        Win_SetText('UI.room.qqtOptions.status', message)
    qqtOriginalRoomMessage(flag, color, message)

def qqtSetColorText(*args):
    # Also reachable through __builtin__/__main__: the native client draws room
    # chat by running its own Win_SetColorText(...) statement, so the widget path
    # it passes is matched loosely ('chatList') and the arity is kept flexible.
    if len(args) >= 2 and qqtIsText(args[0]) and args[0].find('chatList') >= 0:
        if qqtApplyRoomStateLine(args[1]):
            return
    return qqtOriginalSetColorText(*args)

def qqtHookNamespace(namespace, installed):
    try:
        if getattr(namespace, 'Win_SetColorText', None) is qqtOriginalSetColorText:
            namespace.Win_SetColorText = qqtSetColorText
            installed = installed + 1
        if getattr(namespace, 'ui_NotifyShowRoomChatMsg', None) is qqtOriginalRoomMessage:
            namespace.ui_NotifyShowRoomChatMsg = qqtRoomMessage
            installed = installed + 1
    except Exception:
        pass
    return installed

def qqtPollRoomSettings():
    """Read the room state from what this client can actually see.

    The server writes the state into a readable room chat line
    ("房间设置：随机队友=开启；随机地图=关闭。").  The native client draws it
    without telling Python, but the text stays in the chat list widget, so the
    panel reads it back instead of waiting for a callback that never arrives.
    """
    global qqtRandomMap, qqtRoomStatus
    for path in ('UI.room.chatArea.chatPanel.chatList', 'UI.room.chatArea.chatList'):
        try:
            text = Win_GetText(path)
        except Exception:
            continue
        if qqtIsText(text) and text.find('房间设置：随机队友=') >= 0:
            # Older lines stay in the history, so the newest one wins.
            qqtApplyRoomStatus('房间设置：' + text.split('房间设置：')[-1])
            return 1
    # Fall back to the room map: the server sends map id 0 for a random map.
    try:
        if mapID == 0:
            qqtRandomMap = '开启'
            qqtRoomStatus = '随机地图：开启'
            Win_SetText('UI.room.qqtOptions.status', qqtRoomStatus)
            return 1
    except Exception:
        pass
    return 0

def qqtInstallRoomStateHooks():
    """Aim every reachable namespace's Win_SetColorText at the guard."""
    installed = qqtHookNamespace(qqtBuiltins, 0)
    for name in list(qqtSys.modules.keys()):
        module = qqtSys.modules.get(name)
        if module is not None:
            installed = qqtHookNamespace(module, installed)
    if installed and qqtLogInstalled != installed:
        qqtNoteRoomStateHook(installed)
    return installed

qqtLogInstalled = -1
qqtLogSuppressed = 0

def qqtNoteRoomStateHook(installed):
    global qqtLogInstalled
    qqtLogInstalled = installed
    qqtWriteRoomStateLog('patched namespaces: ' + str(installed))

def qqtWriteRoomStateLog(line):
    # Opt-in diagnostic: drop a 'qqtfeat.debug' file next to the client and the
    # guard records what it installed / intercepted in qqtfeat.log.  Silent
    # without that marker, and harmless if the directory is read-only.
    try:
        import os
        if not os.path.isfile(os.path.join(os.getcwd(), 'qqtfeat.debug')):
            return
        path = os.path.join(os.getcwd(), qqtRoomStateLog)
        if os.path.isfile(path) and os.path.getsize(path) > 16384:
            return
        handle = open(path, 'a')
        try:
            handle.write(line + '\n')
        finally:
            handle.close()
    except Exception:
        pass

def qqtRoomID(value):
    global qqtRandomTeams, qqtRandomMap, qqtRoomCurrentID, qqtRoomQueried, qqtRoomLastCommand, qqtRoomStatus
    if value != qqtRoomCurrentID:
        qqtRandomTeams = 0
        qqtRandomMap = '关闭'
        qqtRoomCurrentID = value
        qqtRoomQueried = 0
        qqtRoomLastCommand = ''
        qqtRoomStatus = ''
        Win_ShowWidget('UI.room.qqtOptions', 0)
    qqtInstallRoomStateHooks()
    qqtOriginalRoomID(value)
    qqtAdventureAdoptRoomID()

def qqtSendRoomOption(command):
    global qqtRoomLastCommand
    if command == qqtRoomLastCommand:
        return
    if qqtSendFeatureCommand(1, command):
        qqtRoomLastCommand = command

GetEnableTeamColors = qqtEnableTeamColors
setTeamColorUI = qqtTeamColorUI
ui_NotifyShowRoomChatMsg = qqtRoomMessage
ui_NotifyRoomID = qqtRoomID
Win_SetColorText = qqtSetColorText

def qqtRoomColor(r, g, b):
    return -16777216 + r * 65536 + g * 256 + b

def qqtRoomPanel(x, y, w, h):
    sc_drawBar(x, y, w, h, qqtRoomColor(5, 58, 94))
    sc_drawBar(x + 3, y + 3, w - 6, h - 6, qqtRoomColor(66, 177, 212))
    sc_drawBar(x + 7, y + 35, w - 14, h - 43, qqtRoomColor(19, 76, 111))

def qqtRoomButton(x, y, w, h):
    sc_drawBar(x, y, w, h, qqtRoomColor(3, 72, 116))
    sc_drawBar(x + 2, y + 2, w - 4, h - 4, qqtRoomColor(75, 174, 208))

class QQTRoomFeatureButton(TButton):
    rect = (690, 360, 94, 24)
    caption = '房间设置'
    drawcolor = (255, 255, 255, 255)
    textstyle = dt_center | dt_vcenter
    def OnDraw():
        pass
    def OnClick(this):
        # The extended room-function menu is exclusive to competitive rooms.
        if GameType == 2: return
        global qqtRoomQueried, qqtRoomLastCommand
        qqtRoomLastCommand = ''
        ui_setCapture('UI.room.qqtOptions')
        if qqtRoomStatus:
            Win_SetText('UI.room.qqtOptions.status', qqtRoomStatus)
        else:
            Win_SetText('UI.room.qqtOptions.status', '随机设置见房间消息。')
        if not qqtRoomQueried or not qqtRoomStatus:
            qqtRoomQueried = 1
            qqtSendFeatureCommand(1, '查询房间设置')

class QQTRoomAppearanceButton(QQTAppearanceButton):
    # The gap below the equipment slots and above Start/Ready is outside chat.
    rect = (533, 513, 145, 25)
    initlayer = 20001

UI_children_room.children.qqtAppearance = QQTRoomAppearanceButton

class QQTRoomOptions(TDlg):
    rect = (220, 130, 360, 340)
    visible = 0
    initlayer = 999999
    darkBG = 0
    def OnDraw():
        qqtRoomPanel(220, 130, 360, 340)
    def OnEscape():
        Win_ShowWidget('UI.room.qqtOptions', 0)
    class children:
        class title(TLabel):
            rect = (20, 10, 320, 24)
            caption = '房间设置（由房主修改）'
            drawcolor = (255, 255, 255, 255)
            textstyle = dt_center | dt_vcenter
        class status(title):
            rect = (15, 45, 330, 24)
            caption = '随机设置见房间消息。'
        class teamsOn(QQTRoomFeatureButton):
            rect = (15, 83, 150, 28)
            caption = '开启随机队友'
            def OnDraw(): qqtRoomButton(235, 213, 150, 28)
            def OnClick(this):
                qqtSendRoomOption('开启随机队友')
        class teamsOff(teamsOn):
            rect = (195, 83, 150, 28)
            caption = '关闭随机队友'
            def OnDraw(): qqtRoomButton(415, 213, 150, 28)
            def OnClick(this):
                qqtSendRoomOption('关闭随机队友')
        class hint(title):
            rect = (15, 120, 330, 38)
            caption = '随机队友开局平分红蓝两队。\n随机地图按人数筛选可用地图。'
        class ordinary(teamsOn):
            rect = (15, 168, 150, 28)
            caption = '混合随机地图'
            def OnDraw(): qqtRoomButton(235, 298, 150, 28)
            def OnClick(this):
                qqtSendRoomOption('开启随机地图')
        class kick(ordinary):
            rect = (195, 168, 150, 28)
            caption = '关闭随机地图'
            def OnDraw(): qqtRoomButton(415, 298, 150, 28)
            def OnClick(this):
                qqtSendRoomOption('关闭随机地图')
        class bun(ordinary):
            rect = (15, 208, 150, 28)
            caption = '抢包山随机'
            def OnDraw(): qqtRoomButton(235, 338, 150, 28)
            def OnClick(this):
                qqtSendRoomOption('抢包山随机地图')
        class wrestle(ordinary):
            visible = 0
            rect = (15, 165, 100, 26)
            caption = '比武随机'
            def OnClick(this):
                qqtSendFeatureCommand(1, '/qqt random-map 4')
        class treasure(ordinary):
            visible = 0
            rect = (125, 165, 100, 26)
            caption = '夺宝随机'
            def OnClick(this):
                qqtSendFeatureCommand(1, '/qqt random-map 5')
        class sculpture(ordinary):
            rect = (195, 208, 150, 28)
            caption = '英雄传说随机'
            def OnDraw(): qqtRoomButton(415, 338, 150, 28)
            def OnClick(this):
                qqtSendRoomOption('英雄传说随机地图')
        class machine(ordinary):
            rect = (15, 248, 150, 28)
            caption = '机械世界随机'
            def OnDraw(): qqtRoomButton(235, 378, 150, 28)
            def OnClick(this):
                qqtSendRoomOption('机械世界随机地图')
        class box(ordinary):
            rect = (195, 248, 150, 28)
            caption = '糖客战随机'
            def OnDraw(): qqtRoomButton(415, 378, 150, 28)
            def OnClick(this):
                qqtSendRoomOption('糖客战随机地图')
        class tank(ordinary):
            visible = 0
            rect = (235, 205, 100, 26)
            caption = '坦克随机'
            def OnClick(this):
                qqtSendFeatureCommand(1, '糖客战随机地图')
        class close(teamsOn):
            rect = (105, 293, 150, 28)
            caption = '关闭'
            def OnDraw(): qqtRoomButton(325, 423, 150, 28)
            def OnClick(this):
                global qqtRoomLastCommand
                qqtRoomLastCommand = ''
                Win_ShowWidget('UI.room.qqtOptions', 0)
        class adventure(teamsOn):
            visible = 0
            rect = (15, 260, 150, 26)
            caption = '探险随机'
            def OnClick(this):
                qqtSendFeatureCommand(1, '/qqt random-map adventure')

class QQTRoomFunctionEntry(QQTRoomFeatureButton):
    rect=(662,541,52,48)
    caption=''
    bkimage='object/ui/task/qqt_room_functions.img'
    framescheme=[(0,0,2,2,3,3,1,1)]

UI_children_room.children.qqtFeatureButton = QQTRoomFunctionEntry
UI_children_room.children.qqtOptions = QQTRoomOptions

class QQTRoomStateWatcher(TStatic):
    """Re-installs the guard while the room screen is drawn.  The per-screen
    script namespace is assembled by the native client at run time, so it can
    hold the original callback even when it was built after this module ran."""
    elapsed = 0
    rect = (0, 0, 1, 1)
    visible = 1
    def OnDraw():
        QQTRoomStateWatcher.elapsed += sc_getDeltaTick()
        if QQTRoomStateWatcher.elapsed >= 250:
            QQTRoomStateWatcher.elapsed = 0
            qqtInstallRoomStateHooks()
            qqtPollRoomSettings()
            drain = getattr(qqtBuiltins, 'qqtDrainAdventureNotices', None)
            if drain:
                drain()
            # A hidden feature button cannot repaint itself when returning
            # to competitive; the always-visible watcher owns this toggle.
            Win_ShowWidget('UI.room.qqtFeatureButton', GameType != 2)
            if GameType == 2:
                Win_ShowWidget('UI.room.qqtOptions', 0)
            qqtUpdateTodayAdventureRoom()
            qqtUpdateRoomSignup()
            qqtUpdateDifficulty()
            qqtPumpRoomPetAppearance()
            qqtPumpRoomBlastWave()
            if hasattr(qqtBuiltins, 'qqtShowRoomPetEntry'):
                qqtBuiltins.qqtShowRoomPetEntry()

UI_children_room.children.qqtRoomStateWatcher = QQTRoomStateWatcher
qqtInstallRoomStateHooks()

# Keep the original map preview/frame and normal/VIP tabs unmodified.
UI_children_room.children.startBtn.rect = (533,538,120,54)
UI_children_room.children.leave.rect = (727,541,52,48)

try:
    from qqtrender import room_map_wheel as qqtPollMapWheel
except ImportError:
    qqtPollMapWheel = None

if qqtPollMapWheel:
    qqtMapDialogPath = 'UI.room.selMapDlg'
    qqtMapScrollPath = qqtMapDialogPath + '.scroll'
    qqtMapDialog = UI_children_room.children.selMapDlg
    qqtMapScroll = qqtMapDialog.children.scroll
    qqtOriginalMapScrollChange = qqtMapScroll.__dict__['OnPosChange']
    qqtOriginalMapWheelRoomDenit = UI_children_room.__dict__['OnDenit']
    qqtMapWheelRight = qqtMapScroll.rect[0] + qqtMapScroll.rect[2]
    qqtMapWheelBottom = min(qqtMapDialog.children.sel.rect[1],
                            qqtMapDialog.children.cancelBtn.rect[1])
    qqtMapScrollMaximum = 0

    def qqtMapScrollChange():
        global qqtMapScrollMaximum
        # The retail scrollbar counts category headers and expanded maps.
        rows = len(mapTypeList)
        if mapExpand >= 0:
            rows += len(filterMap(mapTypeList[mapExpand]))
        qqtMapScrollMaximum = max(0, rows - 13)
        if Win_GetPos(qqtMapScrollPath) > qqtMapScrollMaximum:
            Win_SetScrollPos(qqtMapScrollPath, qqtMapScrollMaximum)
        qqtOriginalMapScrollChange()

    def qqtDrawMapWheel():
        x, y = Win_GetRect(qqtMapDialogPath, value_channel_winrect)[:2]
        position = Win_GetPos(qqtMapScrollPath)
        # The list starts at (19,16) in the dialog. Include its scrollbar
        # and stop above the confirmation and cancel buttons.
        target = qqtPollMapWheel(x + 19, y + 16, x + qqtMapWheelRight, y + qqtMapWheelBottom,
                                 position, qqtMapScrollMaximum)
        if target != position:
            Win_SetScrollPos(qqtMapScrollPath, target)
            doUI(qqtMapScrollPath, 'OnPosChange')

    def qqtClearMapWheel():
        qqtPollMapWheel(0, 0, 0, 0, 0, 0)

    def qqtMapWheelRoomDenit():
        qqtClearMapWheel()
        return qqtOriginalMapWheelRoomDenit()

    qqtMapScroll.OnPosChange = qqtMapScrollChange
    qqtMapDialog.OnDraw = qqtDrawMapWheel
    qqtMapDialog.OnSelfHide = qqtClearMapWheel
    UI_children_room.OnDenit = qqtMapWheelRoomDenit

# Use the remaining slot on the second page of ordinary characters.
if 'RoleIDList' in globals() and 200 not in RoleIDList[0]:
    RoleNameList[0].append('xxm_room')
    RoleIDList[0].append(200)
    RoleAbility = (RoleAbility[0] + (qqtLittleShrimpCombatProfile,), RoleAbility[1])

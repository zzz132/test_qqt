# coding: utf-8
# Uses the existing authenticated difficulty snapshot for room generation,
# revision, membership and owner. The server chooses the next occupied seat.
qqtOwnerContext = None
qqtOwnerObserved = 0
qqtOwnerObservedPhase = 0
qqtOwnerRegistered = 0
qqtOwnerRetry = 0
qqtOwnerRefreshPending = 0
qqtOwnerNativeSeen = None
# Compatibility references for diagnostics; wrappers bind their own originals.
if 'qqtOwnerOriginalRoomInit' not in globals(): qqtOwnerOriginalRoomInit = UI_children_room.__dict__.get('OnInit')
if 'qqtOwnerOriginalRoomID' not in globals(): qqtOwnerOriginalRoomID = ui_NotifyRoomID
if 'qqtOwnerOriginalSeatChange' not in globals(): qqtOwnerOriginalSeatChange = ui_NotifyRoomSeatChange
if 'qqtOwnerOriginalReadyButton' not in globals(): qqtOwnerOriginalReadyButton = Notify_ChangeReadyButtonStateInWaitingRoom
if 'qqtOwnerOriginalUserReady' not in globals(): qqtOwnerOriginalUserReady = UserReady

def qqtOwnerCurrentState():
    state = qqtDifficultyState
    if (state and Win_GetCurScreen() == 'room' and qqtRoomCurrentID
            and qqtDifficultyContext == (long(GetLocalUin()),qqtRoomCurrentID)
            and qqtOwnerContext == (long(GetLocalUin()),qqtRoomCurrentID,state['instance'])
            and state['phase'] == 1): return state
    return None

def qqtOwnerApplyStartButton():
    global isMeReady, isRoomReady
    state = qqtOwnerCurrentState()
    if (state and not qqtOwnerRefreshPending and state['owner'] == state['mine']
            and isMaster and qqtOwnerNativeSeen == (long(GetLocalUin()),qqtRoomCurrentID,1)):
        isMeReady, isRoomReady = 0, 0
        Win_SetImg('UI.room.startBtn','object/ui/room/btn_start.img')
        Win_EnableWidget('UI.room.startBtn',1)
        return 1
    return 0

def qqtOwnerReadyButton(original, value):
    # Automatic-ready notifications may be queued before the ownership change
    # but delivered after its native owner/seat refresh. Never let that stale
    # nState=2 overwrite the new owner's Start button with a disabled Ready.
    result = original(value)
    if qqtOwnerCurrentState():
        if qqtOwnerRefreshPending:
            Win_EnableWidget('UI.room.startBtn',0)
        else:
            qqtOwnerApplyStartButton()
    return result

def qqtOwnerSeatChange(original, seat):
    global qqtOwnerRefreshPending, qqtOwnerNativeSeen, isMaster
    result = original(seat)
    info = myGetSeatInfo(seat+1)
    if (Win_GetCurScreen() == 'room' and getattr(info, 'uin', 0) == long(GetLocalUin()) and qqtRoomCurrentID
            and globals().get('roomID',qqtRoomCurrentID) == qqtRoomCurrentID):
        qqtOwnerNativeSeen = (long(GetLocalUin()),qqtRoomCurrentID,bool(info.isMaster))
        isMaster = bool(info.isMaster)
    state = qqtOwnerCurrentState()
    if state:
        if getattr(info, 'uin', 0) == long(GetLocalUin()):
            expected = state['owner'] == state['mine']
            # A RoomID notification precedes the member records. Only the
            # matching local seat is proof that native owner identity caught up.
            if bool(info.isMaster) == bool(expected):
                isMaster = bool(expected)
                qqtOwnerRefreshPending = 0
                qqtOwnerApplyStartButton()
            else:
                qqtOwnerRefreshPending = 1
                Win_EnableWidget('UI.room.startBtn',0)
    return result

def qqtOwnerUserReady(original, value):
    if Win_GetCurScreen() != 'room': return
    # A cached phase from the preceding round is not an authority to suppress
    # Ready in the same numeric room. Only an active, preparing handover waits
    # for its matching local native seat; ordinary actions retain native flow.
    state = qqtOwnerCurrentState()
    if state and (qqtOwnerRefreshPending or qqtDifficultyTime.time() < qqtDifficultyBusy): return
    return original(value)

def qqtOwnerWrapCallback(original, handler, marker):
    def wrapped(*args):
        return handler(original, *args)
    setattr(wrapped, marker, 1)
    # Preserve markers on cooperating wrappers so re-exec does not rewrap the
    # same callback stack when another feature installed its own wrapper.
    for key in ('qqtSeatChangeWrapped', 'qqtNewbieColorWrapped', 'qqtSeatInitWrapped'):
        if getattr(original, key, 0): setattr(wrapped, key, 1)
    return wrapped

if not getattr(ui_NotifyRoomSeatChange, 'qqtOwnerSeatWrapped', 0):
    ui_NotifyRoomSeatChange = qqtOwnerWrapCallback(ui_NotifyRoomSeatChange, qqtOwnerSeatChange, 'qqtOwnerSeatWrapped')
if not getattr(Notify_ChangeReadyButtonStateInWaitingRoom, 'qqtOwnerReadyWrapped', 0):
    Notify_ChangeReadyButtonStateInWaitingRoom = qqtOwnerWrapCallback(Notify_ChangeReadyButtonStateInWaitingRoom, qqtOwnerReadyButton, 'qqtOwnerReadyWrapped')
if not getattr(UserReady, 'qqtOwnerUserReadyWrapped', 0):
    UserReady = qqtOwnerWrapCallback(UserReady, qqtOwnerUserReady, 'qqtOwnerUserReadyWrapped')

def qqtOwnerRoomInit(original, *args):
    global qqtDifficultyState, qqtDifficultyContext, qqtDifficultyRetry, qqtDifficultyBusy
    global qqtOwnerContext, qqtOwnerObserved, qqtOwnerObservedPhase, qqtOwnerRegistered, qqtOwnerRetry, qqtOwnerRefreshPending, qqtOwnerNativeSeen
    # Same room numbers survive many games. Native scene entry is a new
    # metadata lifecycle even when (account,room) did not change.
    qqtDifficultyState, qqtDifficultyContext = None, None
    qqtDifficultyRetry, qqtDifficultyBusy = 0, 0
    qqtOwnerContext, qqtOwnerNativeSeen = None, None
    qqtOwnerObserved, qqtOwnerObservedPhase, qqtOwnerRegistered, qqtOwnerRetry, qqtOwnerRefreshPending = 0, 0, 0, 0, 0
    if original is not None: return original(*args)

qqtOwnerInit = UI_children_room.__dict__.get('OnInit')
if qqtOwnerInit is not None and not getattr(qqtOwnerInit, 'qqtOwnerInitWrapped', 0):
    UI_children_room.OnInit = qqtOwnerWrapCallback(qqtOwnerInit, qqtOwnerRoomInit, 'qqtOwnerInitWrapped')

def qqtOwnerRoomID(original, value):
    return original(value)

if not getattr(ui_NotifyRoomID, 'qqtOwnerRoomIDWrapped', 0):
    ui_NotifyRoomID = qqtOwnerWrapCallback(ui_NotifyRoomID, qqtOwnerRoomID, 'qqtOwnerRoomIDWrapped')

def qqtOwnerTransferFailure():
    state = qqtDifficultyState
    if Win_GetCurScreen() != 'room' or not qqtRoomCurrentID:
        return '请在当前房间内转让房主。'
    if (not state or qqtDifficultyContext != (long(GetLocalUin()),qqtRoomCurrentID)
            or state['instance'] <= 0 or state['revision'] < 0):
        return '房间资料正在同步，请稍后重试。'
    if not qqtDifficultySupported():
        return '房主转让通道尚未就绪，请稍后重试。'
    if state['owner'] != state['mine']:
        return '只有当前房主可以转让房主。'
    if state['phase'] != 1 or state['contest']:
        return '请在普通房间的等待阶段转让房主。'
    if qqtOwnerRefreshPending or qqtDifficultyTime.time() < qqtDifficultyBusy:
        return '房主资料正在同步，请稍后重试。'
    # The retail getUinbySeatID converts an asynchronously refreshed hidden
    # label to int. Read the same native seat record used by myGetSeatInfo;
    # labels can legitimately be empty,0 or-1 during a room refresh.
    members = []
    try:
        for seat in range(8):
            info = GetSeatInfo(seat)
            status = ord(info.seatStatus)
            if status not in (0,1,2):
                return '房间玩家资料正在同步，请稍后重试。'
            if status == 2:
                value = long(info.player.m_dwUin)
                if value <= 0 or value >= long('4294967295') or value in members:
                    return '房间玩家资料正在同步，请稍后重试。'
                members.append(value)
    except (NameError,AttributeError,TypeError,ValueError,RuntimeError,OverflowError):
        return '房间玩家资料正在同步，请稍后重试。'
    if long(GetLocalUin()) not in members:
        return '当前玩家的房间资料正在同步，请稍后重试。'
    if len(members) < 2:
        return '房间内至少需要两名玩家才能转让房主。'
    return ''

def qqtCanTransferRoomOwner():
    return not qqtOwnerTransferFailure()

def qqtOwnerTransferHint(message):
    # Only a user click opens this informational box; OnDraw stays silent.
    Win_ShowMsgBox(message, '温馨提示', 0, 'UI.room.qqtTransferOwner', 0)

def qqtTransferRoomOwner():
    global qqtDifficultyBusy
    account = long(GetLocalUin())
    room, state = qqtRoomCurrentID, qqtDifficultyState
    failure = qqtOwnerTransferFailure()
    if failure:
        qqtOwnerTransferHint(failure)
        return 0
    # Native seat reads can deliver callbacks. Never attach their result to a
    # newer room/snapshot, even if the account and numeric room still match.
    if (long(GetLocalUin()) != account or qqtRoomCurrentID != room
            or Win_GetCurScreen() != 'room' or not qqtDifficultySupported()
            or qqtOwnerRefreshPending or qqtDifficultyTime.time() < qqtDifficultyBusy
            or qqtDifficultyContext != (account,room) or qqtDifficultyState is not state):
        qqtOwnerTransferHint('当前玩家的房间资料正在同步，请稍后重试。')
        return 0
    if not qqtSendFeatureCommand(1, '/qqt room-options transfer %d %d %d' %
            (room,state['instance'],state['revision']),account):
        qqtOwnerTransferHint('房主转让请求未发送，请稍后重试；如仍无效请重新进入房间。')
        return 0
    qqtDifficultyBusy = qqtDifficultyTime.time() + 3
    Win_EnableWidget('UI.room.startBtn',0)
    return 1

class QQTRoomTransferOwnerButton(QQTRoomFeatureButton):
    # Seat nameplate/frame children extend to y=479 in the 800x600 canvas.
    # Keep the compact control in the right side of the chat header strip.
    rect = (397,480,94,16)
    # Native effective layers include sibling prelayer, not initlayer alone.
    # Leave a full band above chatArea/chatRoomBg, below modal dialogs.
    initlayer = 21000
    caption = '转让房主'
    visible = 0
    def OnDraw(): qqtRoomButton(397,480,94,16)
    def OnClick(this): qqtTransferRoomOwner()

UI_children_room.children.qqtTransferOwner = QQTRoomTransferOwnerButton
qqtOwnerOriginalDifficultyUpdate = qqtUpdateDifficulty
def qqtOwnerUpdateDifficulty():
    global qqtOwnerContext, qqtOwnerObserved, qqtOwnerObservedPhase, qqtOwnerRegistered, qqtOwnerRetry, qqtOwnerRefreshPending
    qqtOwnerOriginalDifficultyUpdate()
    state = qqtDifficultyState
    current = (state and qqtDifficultyContext == (long(GetLocalUin()),qqtRoomCurrentID) and
        Win_GetCurScreen() == 'room' and qqtRoomCurrentID and qqtDifficultySupported())
    if current:
        context = (long(GetLocalUin()),qqtRoomCurrentID,state['instance'])
        initial = 0
        if context != qqtOwnerContext:
            initial = 1
            qqtOwnerContext, qqtOwnerObserved = context, state['owner']
            qqtOwnerRegistered, qqtOwnerRetry, qqtOwnerRefreshPending = 0, 0, 0
        if qqtOwnerObservedPhase != 1 and state['phase'] == 1:
            initial = 1
        qqtOwnerObservedPhase = state['phase']
        now = qqtDifficultyTime.time()
        if not qqtOwnerRegistered and now >= qqtOwnerRetry:
            qqtOwnerRetry = now + 5
            qqtOwnerRegistered = qqtSendFeatureCommand(1,'/qqt room-options owner-sync 1',context[0])
        if state['owner'] != qqtOwnerObserved:
            qqtOwnerObserved = state['owner']
            if state['phase'] == 1:
                # Use the original same-room refresh request. The server keeps
                # membership/seats, validates the account, and returns the full
                # native owner projection (including bIsMaster and Start/Ready).
                qqtOwnerRefreshPending = 1
                qqtOwnerRetry = 0
        if state['phase'] != 1:
            # A start that won the actor race must never trigger EnterRoom
            # from an obsolete transfer/refresh intent during the game.
            qqtOwnerRefreshPending = 0
        if qqtOwnerRefreshPending and now >= qqtOwnerRetry:
            qqtOwnerRetry = now + 5
            Win_EnableWidget('UI.room.startBtn',0)
            EnterRoom(qqtRoomCurrentID,'')
        if initial and not qqtOwnerRefreshPending and now >= qqtDifficultyBusy:
            qqtOwnerApplyStartButton()
    else:
        qqtOwnerContext, qqtOwnerObserved, qqtOwnerRegistered, qqtOwnerRefreshPending = None, 0, 0, 0
        qqtOwnerObservedPhase = 0
    Win_ShowWidget('UI.room.qqtTransferOwner', bool(qqtCanTransferRoomOwner()))
    Win_EnableWidget('UI.room.qqtTransferOwner', bool(qqtCanTransferRoomOwner()))
qqtUpdateDifficulty = qqtOwnerUpdateDifficulty

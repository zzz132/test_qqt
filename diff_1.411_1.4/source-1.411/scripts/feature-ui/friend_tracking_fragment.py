# coding: utf-8
# One shared operation survives the native per-screen Python namespaces.
import time as qqtTrackTime
try:
    import __builtin__ as qqtTrackBuiltins
except ImportError:
    import builtins as qqtTrackBuiltins

if not hasattr(qqtTrackBuiltins, 'qqtFriendTracking'):
    qqtTrackBuiltins.qqtFriendTracking = {'serial': 0, 'pending': None}
qqtTrackState = qqtTrackBuiltins.qqtFriendTracking
qqtTrackPrefix = 'QQT_FRIEND_TRACK|'

def qqtTrackCallbackGlobals(callback):
    callback = getattr(callback, 'im_func', callback)
    return getattr(callback, 'func_globals', getattr(callback, '__globals__', globals()))

def qqtTrackStop(message=''):
    qqtTrackState['pending'] = None
    Win_Timer('UI.qqtFriendTrackTimer', 0)
    Win_ShowWidget('UI.qqtFriendTrackConfirm', 0)
    if message:
        ui_msgBox(2)
        Win_ShowMsgBox(message, '好友追踪', 2, 'UI.SysMsgbox', -12)

def qqtTrackStage(stage):
    operation = qqtTrackState['pending']
    operation['stage'] = stage
    operation['deadline'] = qqtTrackTime.time() + 10
    Win_Timer('UI.qqtFriendTrackTimer', 250)

def qqtTrackQuery():
    # A distinct capability rejects older modules that install the same hook
    # but cannot capture tracking records. Install before sending the request.
    native = globals().get('qqtNativeFeatures')
    if native is None or not hasattr(native, 'friend_track_ready'):
        qqtTrackStop('请更新客户端的好友追踪组件后重试。')
        return
    if not native.friend_track_ready():
        qqtTrackStop('追踪接收入口尚未就绪，请重新进入小区后重试。')
        return
    operation = qqtTrackState['pending']
    qqtTrackState['serial'] = qqtTrackState['serial'] % 4294967295 + 1
    operation['request'] = qqtTrackState['serial']
    qqtTrackStage('query')
    command = '/qqt friend-track %d %d' % (operation['request'], operation['target'])
    try:
        # The dedicated sender owns temporary native route isolation. Changing
        # the visible whisper/family mode here would clear an unsent draft.
        if Win_GetCurScreen() == 'room':
            sent = qqtSendFeatureCommand(1, command)
        else:
            sent = qqtSendFeatureCommand(0, command)
        if not sent:
            qqtTrackStop('追踪请求未发送，请更新配套客户端后重试。')
    except Exception:
        qqtTrackStop('追踪请求发送失败，请重新进入小区后重试。')

def qqtTrackStart(target):
    if qqtTrackState['pending'] is not None:
        return
    if Win_GetCurScreen() not in ('selRoom', 'room'):
        qqtTrackStop('请结束游戏并回到大厅或房间后再追踪。')
        return
    if target <= 0 or target == GetLocalUin() or not GetAttribute(target, 0):
        qqtTrackStop('只能追踪自己的在线好友。')
        return
    CloseC2CDealDlg(bC2CDealShow)
    Win_ShowWidget(uiPlayerMenu, 0)
    Win_ShowWidget(uiPlayerInfoDlg, 0)
    qqtTrackState['pending'] = {'target': target, 'switched': 0}
    qqtTrackQuery()

def qqtTrackMenuClick(this):
    qqtTrackStart(int(friendUin))

def qqtTrackProfileClick(this):
    qqtTrackStart(int(GetPlayerDetail().m_dwFriendUin))

def qqtTrackSectionRoute(section):
    current = sc_getCurSectInfo()
    if int(current.m_nSectionID) == section:
        return None
    # Section IDs are protocol IDs, never directory row indexes. Match the
    # current server too, so a same-number section cannot change servers.
    channel = Channel()
    for ch in range(channel.getChannelCnt()):
        for area in range(channel.getAreaCnt(ch)):
            for index in range(channel.getSectCnt(ch, area)):
                info = GetSectionInfo(ch, area, index)
                if (int(info.m_nSectionID) == section and
                        int(info.m_iServerID) == int(current.m_iServerID)):
                    return (ch, area, index)
    raise ValueError('section absent from current server directory')

def qqtTrackNavigate():
    operation = qqtTrackState['pending']
    section, targetRoom, status, locked = operation['location']
    if Win_GetCurScreen() == 'room':
        roomNamespace = qqtTrackCallbackGlobals(UI.children.room.children.leave.OnClick)
        currentRoom = roomNamespace.get('roomID', globals().get('roomID', 0))
        if targetRoom != 0 and int(currentRoom) == targetRoom:
            qqtTrackStop('你已和好友在同一个房间。')
            return
        qqtTrackStage('confirm')
        operation['deadline'] = 0
        ui_setCapture('UI.qqtFriendTrackConfirm')
        return
    try:
        route = qqtTrackSectionRoute(section)
    except Exception:
        qqtTrackStop('好友所在小区不在当前服务器目录中。')
        return
    if route is not None:
        if operation['switched']:
            qqtTrackStop('好友已更换小区，请重新追踪。')
            return
        operation['switched'] = 1
        operation['section'] = section
        qqtTrackStage('switch')
        Channel().login(GetLocalUin(), route[0], route[1], route[2])
        return
    if status == 1 or targetRoom == 0:
        qqtTrackStop('已到达好友所在小区。')
        return
    if status == 3:
        qqtTrackStop('好友正在游戏中，房间号：%03d。' % targetRoom)
        return
    globals()['roomID'] = targetRoom
    # The original password confirm callback may belong to another screen's
    # globals. Set its actual routing variable, not only this module's copy.
    passwordNamespace = qqtTrackCallbackGlobals(UI.children.selRoom.children.pwRoom.children.confirm.OnClick)
    passwordNamespace['roomID'] = targetRoom
    if locked:
        qqtTrackStop()
        ui_setCapture('UI.selRoom.pwRoom')
        Win_SetText('UI.selRoom.pwRoom.pw', '')
        Win_SetFocus('UI.selRoom.pwRoom.pw')
    else:
        qqtTrackStage('enter')
        EnterRoom(targetRoom, '')

def qqtReceiveFriendTrack(name, source, message):
    if name != '系统' or source != 0 or not message.startswith(qqtTrackPrefix):
        return 0
    parts = message[len(qqtTrackPrefix):].split('|')
    operation = qqtTrackState['pending']
    if len(parts) != 7 or operation is None or operation['stage'] != 'query':
        return 1
    try:
        request, target = int(parts[0]), int(parts[1])
        if request != operation['request'] or target != operation['target']:
            return 1
        section, targetRoom, status, locked = map(int, parts[3:])
        if not (0 <= section <= 65535 and 0 <= targetRoom <= 65535 and
                0 <= status <= 3 and locked in (0, 1)):
            raise ValueError('invalid location')
    except (ValueError, OverflowError):
        return 1
    errors = {'invalid': '追踪请求无效。', 'not_friend': '该玩家已不在你的好友列表中。',
              'offline': '好友已离线。', 'in_game': '请结束游戏后再追踪。',
              'unavailable': '好友位置暂时无法查询，请稍后重试。'}
    if parts[2] != 'ok':
        qqtTrackStop(errors.get(parts[2], '追踪失败，请稍后重试。'))
        return 1
    if section == 0 or status == 0:
        qqtTrackStop('好友已离线。')
        return 1
    operation['location'] = (section, targetRoom, status, locked)
    try:
        qqtTrackNavigate()
    except Exception:
        qqtTrackStop('前往好友位置失败，请重新进入小区后重试。')
    return 1

def qqtTrackAdvance(this):
    operation = qqtTrackState['pending']
    if operation is None:
        Win_Timer(this, 0)
        return
    screen = Win_GetCurScreen()
    if screen not in ('selRoom', 'room', 'selSect'):
        qqtTrackStop()
        return
    if operation['deadline'] and qqtTrackTime.time() >= operation['deadline']:
        messages = {'query': '查询好友位置超时，请稍后重试。',
                    'leave': '退出房间超时，请重新进入小区后重试。',
                    'switch': '切换好友所在小区超时，请重新进入小区后重试。',
                    'enter': '进入好友房间超时，请稍后重试。'}
        qqtTrackStop(messages.get(operation['stage'], '追踪超时，请稍后重试。'))
        return
    stage = operation['stage']
    if stage == 'leave' and screen == 'selRoom':
        qqtTrackQuery()
    elif stage == 'switch' and screen == 'selRoom':
        if int(sc_getCurSectInfo().m_nSectionID) == operation['section']:
            qqtTrackQuery()
    elif stage == 'enter':
        if screen == 'room' or Win_IsVisible('UI.SysMsgbox'):
            qqtTrackStop()
            return
    Win_Timer(this, 250)

def qqtTrackTick(this):
    try:
        qqtDrainAdventureNotices()
        qqtTrackAdvance(this)
    except Exception:
        qqtTrackStop('追踪连接已失效，请重新进入小区后重试。')

class QQTFriendTrackTimer(TStatic):
    rect = (0, 0, 1, 1)
    visible = 0
    OnTimer = qqtTrackTick

class QQTFriendTrackConfirm(TDlg):
    rect = (235, 220, 330, 150)
    visible = 0
    initlayer = 999999
    bkcolor = (30, 45, 65, 255)
    def OnEscape():
        qqtTrackStop()
    class children:
        class title(TLabel):
            rect = (15, 20, 300, 45)
            caption = '退出当前房间，前往好友所在位置？'
            drawcolor = (255, 255, 255, 255)
        class confirm(TButton):
            rect = (15, 95, 140, 30)
            caption = '退出并追踪'
            def OnClick(this):
                operation = qqtTrackState['pending']
                if operation is None or operation['stage'] != 'confirm':
                    return
                Win_ShowWidget('UI.qqtFriendTrackConfirm', 0)
                qqtTrackStage('leave')
                # Use the original leave action, including chat-room cleanup.
                try:
                    doUI('UI.room.leave', 'OnClick')
                except Exception:
                    qqtTrackStop('退出房间失败，请手动退出后重试。')
        class cancel(confirm):
            rect = (175, 95, 140, 30)
            caption = '取消'
            def OnClick(this):
                qqtTrackStop()

UI.children.qqtFriendTrackTimer = QQTFriendTrackTimer
UI.children.qqtFriendTrackConfirm = QQTFriendTrackConfirm
UI.children.playerMenu.children.traceBtn.OnClick = qqtTrackMenuClick
UI.children.playerInfoDlg.children.traceBtn.OnClick = qqtTrackProfileClick

qqtTrackOriginalMenuShow = UI.children.playerMenu.OnSelfShow

def qqtTrackMenuShow():
    qqtTrackOriginalMenuShow()
    enabled = 0
    if GetAttribute(friendUin, 0):
        for index in range(friendCnt):
            info = fetch_PlayerInfoInPlayerList(index, 1)
            if int(info.m_PlayerInfo.m_dwPlayerUin) == int(friendUin):
                enabled = int(info.m_nPlayerStatus) != 0
                break
    Win_EnableWidget(uiPlayerMenu + '.traceBtn', enabled)

UI.children.playerMenu.OnSelfShow = qqtTrackMenuShow

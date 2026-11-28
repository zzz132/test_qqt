# coding: utf-8
# QQT_EVENTS_UI_V2: real retail widgets and native DIMG resources.
# All geometry stays on the existing 800x600 logical canvas. HD pixel planes
# are keyed separately; no second 1.5x transform is applied to text or input.
qqtEventAccount = 0
qqtEventReady = 0
qqtEventVisible = 0
qqtEventTab = 'speedrun'
qqtEventMaps = []
qqtEventMapsReady = 0
qqtEventMap = 0
qqtEventMapPage = 0
qqtEventRows = []
qqtEventSelected = -1
qqtEventList = 'best'
qqtEventHistoryUin = 0
qqtEventHistoryName = '我的挑战记录'
qqtEventPage = 0
qqtEventTotal = 0
qqtEventHasMore = 0
qqtEventUsed = 0
qqtEventLowUsed = 0
qqtEventHP = {}
qqtEventLatestHP = {}
qqtEventItemsLocked = 0
qqtEventBonus = 0
qqtEventPublished = {}
qqtEventPersonal = {}
qqtEventLatest = {}
qqtEventBest = None
qqtEventMyPending = None
qqtEventPending = None
qqtEventRecord = None
qqtEventViewedRecord = None
qqtEventRecordError = ''
qqtEventViewedRecordError = ''
qqtEventRecordStamp = None
qqtEventMapSlots = 6
qqtEventDetailWanted = 0
qqtEventLoading = 0
qqtEventLoadAge = 0
qqtEventLoadError = ''
qqtEventRequestSerial = 0
qqtEventRequestToken = ''
qqtEventRequestStamp = None
qqtEventStage = None
qqtEventRefreshPending = 0
qqtEventPendingEnd = None
qqtEventAutoStart = 0
qqtEventAutoWait = 0
qqtEventPreparing = None
qqtEventPrepareAge = 0
qqtEventExpectBegin = 0
qqtEventBeginWait = 0
qqtEventBeginReads = 0
qqtEventLastEnd = ''
qqtEventAttestState = None
qqtEventLiveState = None
qqtEventLiveAge = 0
qqtEventRun = ''
qqtEventRunKind = ''
qqtEventRunMap = 0
qqtEventLastScene = ''
qqtEventFlush = 0
qqtEventFinalSent = 0
qqtEventAttestAge = 1000
qqtEventAttestWait = 0
qqtEventFinish = None
qqtEventFinishLabel = ''
qqtEventReplay = 0
qqtEventReplayToken = ''
qqtEventReplayRun = ''
qqtEventReplayWait = 0
# replay2's server budgets 5s for the result row and 30s for a dual-source
# archive read before it answers. Cancel only after that budget plus a small
# transfer margin, or a legal late VIEW2 is dropped for the wrong token.
qqtEventReplayWaitMS = 40000
qqtEventReplayTick = 0
qqtEventReplayLength = 0
qqtEventReplayFormat = ''
qqtEventReplayCaption = ''
qqtEventReplayFailure = ''
qqtEventRetry = 0
qqtEventAssetNames = ('panel','finish','tab','tab_selected','subtab','subtab_selected',
    'button','button_wide','button_small','button_refresh','button_link','button_gold',
    'button_finish','map','map_selected','row','row_selected','close','entry',
    'medal_gold','medal_silver','medal_bronze','empty','error','loading',
    'mode_speedrun','mode_damage','mode_lowtier','mode_ranked')
qqtEventReason = {'ranked':'有效成绩', 'no_result':'尚未挑战', 'unpublished':'今日尚未发布',
    'running':'挑战进行中', 'incomplete':'记录信息不完整', 'not_cleared':'尚未通关',
    'no_damage':'没有有效伤害', 'pending_video':'正在核验回放证据', 'missing_recording':'缺少有效回放证据，无法核验',
    'corrupt_recording':'回放证据损坏，无法核验', 'unknown_combat':'旧记录缺少可信血档',
    'invalid_clock':'用时无法核验', 'unranked':'不符合入榜条件', 'unavailable':'读取失败，请刷新'}
qqtEventOutcomes = {'cleared':'通关', 'failed':'失败', 'quit':'退出', 'timeout':'到时',
    'interrupted':'中断', 'running':'进行中'}
qqtEventReplayLabels = {'verified':'已核验', 'recorded':'已记录', 'partial':'信息不全',
    'missing':'录像缺失', 'corrupt':'录像损坏', 'unavailable':'读取失败'}


def qqtEventSupported():
    return qqtNativeFeatures and hasattr(qqtNativeFeatures, 'contest_configure') and qqtScreenSupported()


def qqtEventUnhex(value):
    if len(value) % 2 or len(value) > 1024:
        return ''
    result = ''
    try:
        for index in range(0, len(value), 2):
            result += chr(int(value[index:index+2], 16))
    except ValueError:
        return ''
    return result


def qqtEventShort(value, columns):
    # Embedded UI strings are GBK bytes. Do not cut between the two bytes of
    # a Chinese glyph or require a codecs package in retail Python 2.3.
    result, at, used = '', 0, 0
    while at < len(value):
        code = ord(value[at])
        width, step = 1, 1
        if code >= 128:
            width = 2
            if code <= 255 and at + 1 < len(value): step = 2
        if used + width > columns - 2:
            if at < len(value): return result + '…'
        result += value[at:at+step]
        at, used = at + step, used + width
    return result


def qqtEventSend(value):
    if not qqtAdventureNoticeReady():
        return 0
    inRoom = 0
    if Win_GetCurScreen() == 'room': inRoom = 1
    # qqtScreenCommand accepts only screen controls. Events need the shared
    # native feature sender in the lobby/game as well as inside a room.
    return qqtSendFeatureCommand(inRoom, '/qqt events ' + value)


def qqtEventHint(value):
    Win_SetText('UI.qqtEvents.status', value)


# Contest exit protection: the native LeaveGame/UI.entry.cancel path destroys
# the local scene before any server reply could refuse it, so an in-progress
# contest must stop the player *before* that call. The guard is asked only when
# the user actually exits; no draw/timer path scans it.
qqtEventExitKinds = {'speedrun':'探险速通挑战', 'lowtier':'最低血量挑战',
    'damage':'累计伤害挑战'}


def qqtEventPracticeActive():
    # Verified native practice flag; the UI practiceMode global is not shared
    # with this namespace. Unknown/older native bindings fail open so ordinary
    # play is never treated as a contest.
    try:
        native = globals().get('qqtNativeFeatures')
        if native is not None and hasattr(native, 'practice_status'):
            return int(native.practice_status()[0]) != 0
    except (AttributeError, TypeError, ValueError, IndexError):
        pass
    return 0


def qqtEventExitBlocked():
    # '' allows the original exit. Otherwise this is the running contest label.
    # Only the same account, a real game screen and a server-armed run (or the
    # BEGIN handshake window) are protected. FLUSH is the server's terminal
    # contest state before END, so a finished run must never stay locked;
    # END/NONE/account change clear the run and practice/replay stay untouched.
    try:
        if Win_GetCurScreen() != 'game': return ''
        if qqtEventReplay and qqtScreenViewing == -1: return ''
        if qqtEventPracticeActive(): return ''
        if qqtEventFlush: return ''
        if not qqtEventRun and not qqtEventExpectBegin: return ''
        if long(GetLocalUin()) != qqtEventAccount: return ''
        if qqtEventRun: return qqtEventExitKinds.get(qqtEventRunKind, '挑战赛事')
        return qqtEventExitKinds.get(qqtEventTab, '挑战赛事')
    except (NameError, AttributeError, TypeError, ValueError):
        return ''


qqtEventExitWarning = ('强行退出可能导致：\n'
    '无法结算、探险等级无法调回、\n'
    '道具无法使用、宠物无法更换。\n'
    '该异常当前版本暂未修复，\n'
    '请完成赛事后再退出。')


def qqtEventExitWarn(label):
    # Reuse the retail one-button message box. The four serious consequences
    # stay in the leading lines so a narrow label cannot clip them.
    try:
        head = (label or '挑战赛事') + '进行中，禁止主动退出。\n'
        ui_msgBox(2)
        Win_ShowMsgBox(head + qqtEventExitWarning, '赛事进行中', 2, 'UI.SysMsgbox', -12)
    except (NameError, AttributeError, TypeError, ValueError):
        pass


def qqtEventExitRestoreCapture():
    # A hidden native message box must not keep the input capture; return it
    # to the UI root and the current scene, exactly like closing the panel.
    try:
        qqtEventReturnCapture()
    except (NameError, AttributeError, TypeError, ValueError):
        pass


def qqtEventExitConfirmLeaves():
    # The native generic confirm (handle -1) stores its snippet in execStr.
    # Only a snippet that would really leave the game/room is refused; empty
    # or unrelated snippets keep retail behaviour. It is never executed here.
    try:
        snippet = execStr
    except NameError:
        return 0
    if not snippet: return 0
    if 'LeaveGame' in snippet or 'LeaveRoom' in snippet: return 1
    return 'UI.entry.cancel' in snippet


def qqtInstallEventExitMsgBox():
    # Native confirmations that destroy the local scene (h=-1 execStr snippet,
    # h=-2 league-web departure, h=-6 room departure) are refused only while
    # the contest guard is active. Every other dialog id keeps retail routing;
    # window close/Quit is never blocked here.
    original = globals().get('ui_OnMsgBoxResult')
    if not original or getattr(original, 'qqtEventExitMsgBox', 0): return
    def qqtEventExitMsgBoxResult(handle, isOK):
        if handle == -12:
            Win_ShowWidget('UI.SysMsgbox', 0)
            qqtEventExitRestoreCapture()
            return None
        if isOK and handle in (-1, -2, -6):
            label = qqtEventExitBlocked()
            if label and (handle != -1 or qqtEventExitConfirmLeaves()):
                Win_ShowWidget('UI.SysMsgbox', 0)
                qqtEventExitWarn(label)
                return None
        return original(handle, isOK)
    qqtEventExitMsgBoxResult.qqtEventExitMsgBox = 1
    globals()['ui_OnMsgBoxResult'] = qqtEventExitMsgBoxResult


qqtInstallEventExitMsgBox()
import __builtin__ as qqtEventExitBuiltins
qqtEventExitBuiltins.qqtEventExitBlocked = qqtEventExitBlocked
qqtEventExitBuiltins.qqtEventExitWarn = qqtEventExitWarn
qqtEventExitBuiltins.qqtEventExitRestoreCapture = qqtEventExitRestoreCapture


def qqtEventCancelStart(notify=1):
    global qqtEventPreparing, qqtEventPrepareAge
    pending = qqtEventPreparing is not None
    qqtEventPreparing,qqtEventPrepareAge = None,0
    if pending and notify and long(GetLocalUin()) == qqtEventAccount: qqtEventSend('cancel')


def qqtEventPaintLive(state=None):
    global qqtEventLiveState
    visible = bool(qqtEventRun) and Win_GetCurScreen() == 'game'
    value,note = '', ''
    if visible:
        value = {'speedrun':'探险速通挑战','lowtier':'最低血量挑战'}.get(qqtEventRunKind,'累计伤害挑战')
        note = '服务器计时 · 主动道具已禁用'
        if qqtEventRunKind == 'damage' and state is not None:
            total = long(state[2])+long(state[3])*long('2147483648')
            value = '累计伤害 ' + str(total)
            note = '五分钟挑战 · 等待服务器核对'
            if state[4]: note = '正在同步 %d 条伤害' % state[4]
            if state[5]: note = '伤害记录不完整 · 本局仍会保存'
        if qqtEventFlush: note = '挑战结束 · 正在核对保存'
    current = (visible,value,note)
    if current == qqtEventLiveState: return
    qqtEventLiveState = current
    Win_ShowWidget('UI.qqtEventLive',visible)
    Win_SetText('UI.qqtEventLive.value',value)
    Win_SetText('UI.qqtEventLive.note',note)


qqtEventLineCounts = {'UI.qqtEvents.rules':4, 'UI.qqtEvents.today':3,
    'UI.qqtEvents.stateText':2, 'UI.qqtEvents.damageMap':7,
    'UI.qqtEventFinish.message':8, 'UI.qqtEventRecordDetail.message':5,
    'UI.qqtEventRules.message':10}


def qqtEventWriteLines(path, value, visible=1):
    # Retail TLabel's multiline leading overlaps at scaled resolutions. Keep
    # each line in its own native widget, with explicit baseline spacing.
    Win_SetText(path,value)
    Win_ShowWidget(path,0)
    lines = value.split('\n')
    if path in ('UI.qqtEventFinish.message','UI.qqtEventRecordDetail.message','UI.qqtEventRules.message'):
        lines = qqtEventWrap(value,44)
    if path == 'UI.qqtEvents.rules': visible = 0
    if path == 'UI.qqtEvents.today': lines = [qqtEventShort(line,28) for line in lines]
    for index in range(qqtEventLineCounts[path]):
        text = ''
        if index < len(lines): text = lines[index]
        if path == 'UI.qqtEvents.today' and index == 2:text=qqtEventShort(text,18)
        child = path+'Line'+str(index)
        Win_SetText(child,text)
        Win_ShowWidget(child,visible and bool(text))


def qqtEventWrap(value,columns):
    # Work with both retail GBK byte strings and Unicode preview fixtures.
    lines=[]
    wide=0
    for char in value:
        if ord(char)>255:wide=1;break
    for paragraph in value.split('\n'):
        line,used,at='',0,0
        while at<len(paragraph):
            code=ord(paragraph[at]);width,step=1,1
            if code>=128:
                width=2
                if not wide and code<=255 and at+1<len(paragraph):step=2
            if used+width>columns:
                lines.append(line);line,used='',0
            line+=paragraph[at:at+step];used+=width;at+=step
        lines.append(line)
    return lines


def qqtEventTime(value):
    value = max(0, long(value))
    return '%02d:%02d.%03d' % (value // 60000, (value // 1000) % 60, value % 1000)


def qqtEventName(mapID):
    if int(mapID) == 1650: return '永冬之巅 · 第二关'
    for entry in qqtEventMaps:
        if entry[0] == int(mapID): return entry[1]
    if not int(mapID): return '请选择地图'
    return '探险路线 %d' % int(mapID)


def qqtEventSkin(path, name):
    names={'tab':'qqt_ui_white_165_28','tab_selected':'qqt_ui_blue_165_28',
        'subtab':'qqt_ui_white_84_25','subtab_selected':'qqt_ui_blue_84_25',
        'map':'qqt_events_map','map_selected':'qqt_events_map_selected',
        'row':'qqt_events_row','row_selected':'qqt_events_row_selected'}
    if name in ('tab','tab_selected','subtab','subtab_selected'):
        color=(22,44,62,255)
        if name.endswith('selected'):color=(255,255,255,255)
        Win_SetDrawColor(path,*color)
    if name in names: Win_SetImg(path,'object/ui/task/'+names[name]+'.img')
    else: Win_SetImg(path,'object/ui/events/'+name+'.img')


def qqtEventEnable(path, enabled):
    Win_EnableWidget('UI.qqtEvents.' + path, enabled)


def qqtEventCheckAssets():
    # Loose resources are part of this patch's install manifest. Check once
    # per open, never in the frame pump. An absent skin gets a real error.
    try:
        root = open('Client.exe', 'rb')
        signature = root.read(2)
        root.close()
        if signature != 'MZ': return ''
    except IOError:
        # The native VFS can have a different working directory. Do not
        # mistake that for absent artwork; the installer verifies all files.
        return ''
    for name in qqtEventAssetNames:
        stream = None
        try:
            stream = open('object/ui/events/' + name + '.img', 'rb')
            header = stream.read(8)
            stream.close()
            stream = None
            if header != 'QQF\x1aDIMG': return name
        except IOError:
            if stream is not None: stream.close()
            return name
    return ''


def qqtEventFooter():
    used = qqtEventUsed
    if qqtEventTab == 'lowtier': used = qqtEventLowUsed
    today = '今日'
    if qqtEventTab in ('speedrun','lowtier'): today += ' %d/3' % used
    personal = qqtEventPersonal.get(qqtEventTab)
    if personal is not None:
        if personal[3] == 'ranked' and personal[2] > 0:
            place = '第 %d 名' % personal[2]
            if personal[1] != qqtEventMap: place = '其他地图' + place
            today += ' · ' + place
        else: today += ' · ' + qqtEventReason.get(personal[3],'尚未发布')
    else: today += ' · 正在读取'
    latest = qqtEventLatest.get(qqtEventTab)
    if latest is not None and latest[0]:
        score = qqtEventTime(latest[3])
        if qqtEventTab == 'damage': today += '\n最新：' + str(latest[4])
        else: today += '\n最新：' + qqtEventOutcomes.get(latest[2], '已保存') + ' ' + score
    else: today += '\n最新：暂无已结算记录'
    if qqtEventBonus > 0: today += '\n昨日奖励：已生效'
    else: today += '\n昨日奖励：尚未取得'
    if qqtEventTab == 'ranked': today = '竞技排位尚未开放'
    qqtEventWriteLines('UI.qqtEvents.today',today)
    qqtEventPaintActions()


def qqtEventScore(row, multiline=0):
    if qqtEventTab == 'damage': return str(row[7])
    value = qqtEventTime(row[5])
    if qqtEventTab == 'lowtier':
        hp = '血档未知'
        if row[13] > 0 and row[14] >= 0 and row[14] <= 40: hp = '%d 血' % row[13]
        if multiline: return hp + '\n' + value
        return hp + ' · ' + value
    return value


def qqtEventPaintPersonal():
    if qqtEventTab == 'ranked':
        Win_SetText('UI.qqtEvents.personal', '我的最佳 · 竞技排位尚未开放')
        Win_SetText('UI.qqtEvents.recordValue', '敬请期待')
        Win_SetText('UI.qqtEvents.recordMeta', '开放后自动保留个人纪录')
        return
    rank = '认证名次：待核验'
    if qqtEventBest is not None:
        state, row = qqtEventBest
        if state == 'ranked' and row is not None and row[0] > 0:
            rank = '历史认证：第 %d 名' % row[0]
        else: rank = qqtEventReason.get(state,'暂无有效成绩')
    if qqtEventLoadError: rank = '认证榜读取失败，请刷新'
    elif qqtEventMyPending is not None: rank += ' · 更优候选待核验'
    record = qqtEventRecord
    # Older V2 servers provide a qualified best and a better pending candidate.
    # Never reinterpret a failed/latest run as a lifetime personal record.
    if record is None and qqtEventBest is not None:
        record = qqtEventBest[1]
        if qqtEventMyPending is not None:
            candidate = qqtEventMyPending[1]
            if record is None or qqtEventRecordBetter(candidate,record): record = candidate
    value, meta = '尚无个人纪录', '完成正式挑战后自动保留，较差成绩不会覆盖'
    if qqtEventRecordValid(record):
        value = qqtEventScore(record)
        meta = '完成于 ' + (record[12] or '时间未知')
        meta += ' · ' + qqtEventReplayLabels.get(record[16],'录像状态未知')
    elif qqtEventLoading: value,meta = '正在同步…','读取个人纪录，不消耗挑战次数'
    if qqtEventBest is not None and qqtEventBest[0] == 'ranked' and record is not None and qqtEventBest[1] is not None and qqtEventBest[1][1] != record[1]:
        rank += '（另一份认证成绩）'
    if qqtEventRecordError:
        meta = qqtEventRecordError
        if not qqtEventRecordValid(record): value = '读取失败，请刷新'
    Win_SetText('UI.qqtEvents.personal', qqtEventShort('我的最佳 · ' + rank,74))
    Win_SetText('UI.qqtEvents.recordValue', value)
    Win_SetText('UI.qqtEvents.recordMeta', qqtEventShort(meta,76))
    qqtEventFooter()


def qqtEventRecordValid(row):
    if row is None or not row[1]: return 0
    if qqtEventTab == 'damage': return row[7] > 0 and row[5] <= 300000 and row[8] != 'running'
    if row[8] != 'cleared': return 0
    if qqtEventTab == 'lowtier': return row[13] > 0 and row[14] >= 0 and row[14] <= 40
    return qqtEventTab == 'speedrun'


def qqtEventRecordBetter(a,b):
    if not qqtEventRecordValid(a): return 0
    if not qqtEventRecordValid(b): return 1
    if qqtEventTab == 'damage': return a[7] > b[7]
    if qqtEventTab == 'lowtier': return (a[13],a[5]) < (b[13],b[5])
    return a[5] < b[5]


def qqtEventPaintActions():
    active = qqtEventTab != 'ranked'
    selected = qqtEventSelected >= 0 and qqtEventSelected < len(qqtEventRows)
    row = None
    if selected: row = qqtEventRows[qqtEventSelected]
    own = selected and long(row[2]) == long(GetLocalUin())
    replay = selected and row[16] in ('verified','recorded')
    qqtEventEnable('replay', active and replay and not qqtEventReplayToken)
    qqtEventEnable('publish', active and own and row[8] != 'running')
    qqtEventEnable('playerHistory', active and selected)
    mineRow = qqtEventRecord
    if mineRow is None and qqtEventBest is not None and qqtEventBest[0] == 'ranked': mineRow = qqtEventBest[1]
    mine = mineRow is not None and mineRow[16] in ('verified','recorded')
    qqtEventEnable('myBestReplay', active and mine and not qqtEventReplayToken)
    qqtEventEnable('rowsPrev', active and not qqtEventLoading and qqtEventPage > 0)
    qqtEventEnable('rowsNext', active and not qqtEventLoading and qqtEventHasMore)
    qqtEventEnable('refresh', active)
    used = qqtEventUsed
    if qqtEventTab == 'lowtier': used = qqtEventLowUsed
    canStart = active and qqtEventMap > 0 and Win_GetCurScreen() == 'selRoom' and qqtEventSupported()
    if qqtEventTab in ('speedrun','lowtier') and used >= 3: canStart = 0
    qqtEventEnable('start', canStart and not qqtEventAutoStart and qqtEventPreparing is None and not qqtEventExpectBegin and not qqtEventRun)
    for name in ('board','best','history'): qqtEventEnable(name, active)


def qqtEventPaintMaps():
    maps = qqtEventTab in ('speedrun','lowtier')
    for index in range(qqtEventMapSlots):
        path = 'UI.qqtEvents.map' + str(index)
        at = qqtEventMapPage * qqtEventMapSlots + index
        available = maps and at < len(qqtEventMaps)
        Win_ShowWidget(path, available)
        if available:
            ident, name = qqtEventMaps[at]
            Win_SetText(path, qqtEventShort(name, 24))
            skin = 'map'
            if ident == qqtEventMap: skin = 'map_selected'
            qqtEventSkin(path, skin)
    qqtEventWriteLines('UI.qqtEvents.damageMap',QQTEventPanel.children.damageMap.caption,qqtEventTab == 'damage')
    Win_ShowWidget('UI.qqtEvents.mapsPrev', maps)
    Win_ShowWidget('UI.qqtEvents.mapsNext', maps)
    qqtEventEnable('mapsPrev', qqtEventMapPage > 0)
    qqtEventEnable('mapsNext', (qqtEventMapPage+1)*qqtEventMapSlots < len(qqtEventMaps))
    Win_SetText('UI.qqtEvents.mapTitle', qqtEventShort(qqtEventName(qqtEventMap),28))
    Win_SetText('UI.qqtEvents.mapPage','%d / %d'%(qqtEventMapPage+1,max(1,(len(qqtEventMaps)+qqtEventMapSlots-1)//qqtEventMapSlots)))
    Win_ShowWidget('UI.qqtEvents.mapPage',maps)
    instructions = '完整路线比通关用时\n每天 3 次 · 开局计次\n主动道具禁止使用\n个人最佳永久保留'
    if qqtEventTab == 'damage':
        instructions = '5 分钟累计 BOSS 伤害\n角色仍会正常受伤\n主动道具禁止使用\n个人最佳永久保留'
    elif qqtEventTab == 'lowtier':
        instructions = '档位越低越优先\n同档比较通关用时\n每天 3 次 · 禁用道具\n整档属性全程锁定'
    elif qqtEventTab == 'ranked': instructions = '竞技排位尚未开放\n敬请期待后续赛事'
    qqtEventSkin('UI.qqtEvents.modeIcon','mode_'+qqtEventTab)
    qqtEventWriteLines('UI.qqtEvents.rules', instructions)
    qqtEventRulesText[0]=instructions
    Win_SetText('UI.qqtEvents.colScore', {'damage':'累计伤害','lowtier':'血量 / 用时'}.get(qqtEventTab,'通关用时'))
    for kind in ('speedrun','damage','lowtier','ranked'):
        skin = 'tab'
        if kind == qqtEventTab: skin = 'tab_selected'
        qqtEventSkin('UI.qqtEvents.' + kind, skin)
    for source in ('board','best','history'):
        skin = 'subtab'
        if source == qqtEventList: skin = 'subtab_selected'
        qqtEventSkin('UI.qqtEvents.' + source, skin)
    qqtEventPaintActions()


def qqtEventPaintRows():
    for index in range(10):
        path = 'UI.qqtEvents.row' + str(index)
        visible = index < len(qqtEventRows) and not qqtEventLoading
        Win_ShowWidget(path, visible)
        if not visible: continue
        row = qqtEventRows[index]
        rank = str(row[0])
        if qqtEventList == 'history': rank = '·'
        if row[11]: rank = '待'
        medal = 0 # Compact native rows show rank as text, without oversized medals.
        Win_ShowWidget(path + '.medal', medal)
        if medal:
            qqtEventSkin(path + '.medal', ('medal_gold','medal_silver','medal_bronze')[row[0]-1])
            Win_SetText(path + '.medal',rank)
        Win_ShowWidget(path + '.rank',not medal)
        Win_SetText(path + '.rank', rank)
        Win_SetText(path + '.player', qqtEventShort(row[3],14))
        qualification = '已保存'
        if row[0] > 0 and qqtEventList != 'history' and not row[11]: qualification = '已入榜'
        elif row[8] == 'running': qualification = '进行中'
        elif row[8] != 'cleared' and qqtEventTab != 'damage': qualification = '未通关'
        elif not row[9] or row[11]: qualification = '待核验'
        Win_SetText(path + '.map', qualification)
        Win_SetText(path + '.score', qqtEventScore(row))
        date = row[12]
        if len(date) >= 16: date = date[5:16]
        if not date: date = '时间未知'
        Win_SetText(path + '.date', date)
        state = qqtEventReplayLabels.get(row[16], '状态未知')
        if qqtEventList == 'history' and row[8] != 'cleared' and qqtEventTab != 'damage': state = qqtEventOutcomes.get(row[8], '未通关')
        if row[11]: state = '待核验'
        Win_SetText(path + '.video', state)
        skin = 'row'
        if index == qqtEventSelected: skin = 'row_selected'
        qqtEventSkin(path, skin)
    empty = not qqtEventRows or qqtEventLoading or bool(qqtEventLoadError) or qqtEventTab == 'ranked'
    Win_ShowWidget('UI.qqtEvents.stateIcon', empty)
    message, icon = '还没有有效成绩\n完成挑战后，在这里留下你的纪录', 'empty'
    if qqtEventList == 'history': message = '还没有挑战记录\n完成一次正式挑战后会自动保存'
    elif qqtEventPage > 0: message = '这一页没有成绩\n可以返回上一页'
    if qqtEventLoading: message, icon = '正在读取赛事记录…', 'loading'
    if qqtEventLoadError: message, icon = qqtEventLoadError + '\n点击刷新重试', 'error'
    if qqtEventTab == 'ranked': message, icon = '竞技排位尚未开放', 'empty'
    qqtEventSkin('UI.qqtEvents.stateIcon', icon)
    qqtEventWriteLines('UI.qqtEvents.stateText', message, empty)
    title = {'board':'今日榜','best':'历史最佳','history':qqtEventHistoryName}.get(qqtEventList,'赛事')
    if qqtEventLoading: title += ' · 读取中'
    else: title += ' · 第 %d 页' % (qqtEventPage+1)
    Win_SetText('UI.qqtEvents.listTitle', qqtEventShort(title,32))
    Win_SetText('UI.qqtEvents.page', '第 %d 页' % (qqtEventPage+1))
    pending = ''
    if qqtEventPending is not None and not qqtEventLoading:
        reason, row = qqtEventPending
        pending = '待核验：' + qqtEventShort(row[3],12) + ' · ' + qqtEventScore(row)
        pending += ' · ' + qqtEventReplayLabels.get(row[16],'录像待核验') + '（不占正式名次）'
    Win_SetText('UI.qqtEvents.pending', qqtEventShort(pending,76))
    selection = '选择一条成绩，可查看对应录像和玩家记录'
    if qqtEventSelected >= 0 and qqtEventSelected < len(qqtEventRows):
        row = qqtEventRows[qqtEventSelected]
        selection = qqtEventShort(row[3],20) + ' · ' + qqtEventScore(row) + ' · ' + qqtEventReplayLabels.get(row[16], '录像状态未知')
    Win_SetText('UI.qqtEvents.selection', qqtEventShort(selection,76))
    showPending = bool(pending) and qqtEventSelected < 0
    Win_ShowWidget('UI.qqtEvents.pending',showPending)
    Win_ShowWidget('UI.qqtEvents.selection',not showPending)
    qqtEventPaintActions()


def qqtEventCancelRequest():
    global qqtEventRequestToken, qqtEventRequestStamp, qqtEventStage, qqtEventLoading, qqtEventLoadAge
    qqtEventRequestToken, qqtEventRequestStamp, qqtEventStage = '', None, None
    qqtEventLoading, qqtEventLoadAge = 0, 0


def qqtEventReadFailure(message):
    global qqtEventLoadError, qqtEventBest, qqtEventMyPending
    message = qqtEventShort(message,64)
    qqtEventCancelRequest()
    qqtEventLoadError, qqtEventBest, qqtEventMyPending = message, None, None
    qqtEventPaintRows()
    qqtEventPaintPersonal()
    qqtEventPaintRecordDetail()
    qqtEventHint(message + '，可以点击刷新重试')


def qqtEventCancelReplayRequest():
    global qqtEventReplayToken, qqtEventReplayRun, qqtEventReplay
    if qqtEventReplayToken:
        qqtEventReplayToken,qqtEventReplayRun,qqtEventReplay = '','',0


def qqtEventRefresh(refreshStatus=1):
    global qqtEventRows, qqtEventSelected, qqtEventBest, qqtEventMyPending, qqtEventPending
    global qqtEventLoading, qqtEventLoadError, qqtEventLoadAge, qqtEventRequestSerial
    global qqtEventRequestToken, qqtEventRequestStamp, qqtEventTotal, qqtEventHasMore
    global qqtEventRecord, qqtEventViewedRecord, qqtEventRecordStamp, qqtEventRecordError, qqtEventViewedRecordError
    qqtEventCloseRecordDetail()
    stamp = (long(GetLocalUin()),qqtEventTab,qqtEventMap)
    if stamp != qqtEventRecordStamp: qqtEventRecord = None
    qqtEventRecordStamp = stamp
    qqtEventViewedRecord,qqtEventRecordError,qqtEventViewedRecordError = None,'',''
    qqtEventCancelRequest()
    qqtEventCancelReplayRequest()
    qqtEventRows, qqtEventSelected = [], -1
    qqtEventBest, qqtEventMyPending, qqtEventPending = None, None, None
    qqtEventLoadError, qqtEventTotal, qqtEventHasMore = '', 0, 0
    if refreshStatus: qqtEventSend('status')
    if qqtEventTab == 'ranked':
        qqtEventPaintMaps();qqtEventPaintRows();qqtEventPaintPersonal()
        return
    qqtEventLoading, qqtEventLoadAge = 1, 0
    if qqtEventMap > 0:
        qqtEventRequestSerial += 1
        qqtEventRequestToken = 'e%d' % qqtEventRequestSerial
        qqtEventRequestStamp = (qqtEventRequestToken,qqtEventList,qqtEventTab,str(qqtEventMap),str(qqtEventPage))
        value = 'list2 %s %s %d %d %s' % (qqtEventList,qqtEventTab,qqtEventMap,qqtEventPage,qqtEventRequestToken)
        if qqtEventList == 'history': value += ' ' + str(qqtEventHistoryUin or GetLocalUin())
        if not qqtEventSend(value):
            qqtEventReadFailure('当前连接尚未准备好')
            return
    qqtEventPaintMaps();qqtEventPaintRows();qqtEventPaintPersonal()


def qqtEventListSelect(source):
    global qqtEventList, qqtEventPage, qqtEventHistoryUin, qqtEventHistoryName
    if source not in ('board','best','history') or qqtEventTab == 'ranked': return
    qqtEventList, qqtEventPage = source, 0
    if source == 'history':
        qqtEventHistoryUin, qqtEventHistoryName = long(GetLocalUin()), '我的挑战记录'
    qqtEventRefresh(0)


def qqtEventTabSelect(kind):
    global qqtEventTab, qqtEventMap, qqtEventPage, qqtEventMapPage
    if kind not in ('speedrun','damage','lowtier','ranked'): return
    if qqtEventAutoStart or qqtEventPreparing is not None: return
    qqtEventTab, qqtEventPage, qqtEventMapPage = kind, 0, 0
    if kind == 'damage': qqtEventMap = 1650
    elif qqtEventMaps: qqtEventMap = qqtEventMaps[0][0]
    else: qqtEventMap = 0
    qqtEventRefresh(0)


def qqtEventChooseMap(index):
    global qqtEventMap, qqtEventPage
    if qqtEventPreparing is not None or qqtEventAutoStart: return
    at = qqtEventMapPage * qqtEventMapSlots + index
    if qqtEventTab not in ('speedrun','lowtier') or index < 0 or index >= qqtEventMapSlots or at >= len(qqtEventMaps): return
    qqtEventMap, qqtEventPage = qqtEventMaps[at][0], 0
    qqtEventRefresh(0)


def qqtEventPageMaps(delta):
    global qqtEventMapPage
    qqtEventMapPage = max(0,min((max(1,len(qqtEventMaps))-1)//qqtEventMapSlots,qqtEventMapPage+delta))
    qqtEventPaintMaps()


def qqtEventPageRows(delta):
    global qqtEventPage
    if qqtEventLoading or (delta > 0 and not qqtEventHasMore): return
    page = max(0,min(100000,qqtEventPage+delta))
    if page == qqtEventPage: return
    qqtEventPage = page
    qqtEventRefresh(0)


def qqtEventSelectRow(index):
    global qqtEventSelected
    if qqtEventLoading or index < 0 or index >= len(qqtEventRows): return
    qqtEventSelected = index
    qqtEventPaintRows()


def qqtEventHistory():
    global qqtEventList, qqtEventPage, qqtEventHistoryUin, qqtEventHistoryName, qqtEventDetailWanted
    qqtEventHistoryUin, qqtEventHistoryName = long(GetLocalUin()), '我的挑战记录'
    if qqtEventSelected >= 0 and qqtEventSelected < len(qqtEventRows):
        row = qqtEventRows[qqtEventSelected]
        qqtEventHistoryUin = row[2]
        if row[2] != long(GetLocalUin()): qqtEventHistoryName = qqtEventShort(row[3],16) + '的记录'
    qqtEventList, qqtEventPage = 'history', 0
    qqtEventRefresh(0)
    qqtEventDetailWanted = 1
    qqtEventPaintRecordDetail()


def qqtEventPaintRecordDetail():
    if not qqtEventDetailWanted or not qqtEventVisible: return
    row,error = qqtEventViewedRecord,qqtEventViewedRecordError
    if qqtEventHistoryUin == long(GetLocalUin()): row,error = qqtEventRecord,qqtEventRecordError
    title = qqtEventShort(qqtEventHistoryName,36)
    value,message = '尚无个人纪录','完成正式挑战后，个人最佳会自动保留。'
    if row is not None:
        title = qqtEventShort(row[3],20) + '的个人最佳'
        value = qqtEventScore(row)
        message = qqtEventName(row[4]) + ' · ' + (row[12] or '时间未知')
        message += '\n' + qqtEventReplayLabels.get(row[16],'录像状态未知')
        if not row[9]: message += ' · 信息待核验'
    elif error: value,message = '读取失败',qqtEventShort(error,56) + '\n请返回后刷新。'
    elif qqtEventLoading: value,message = '正在同步…','正在读取该玩家的跨日个人纪录。'
    elif qqtEventLoadError: value,message = '读取失败',qqtEventShort(qqtEventLoadError,56) + '\n请返回后刷新。'
    Win_SetText('UI.qqtEventRecordDetail.title',title)
    Win_SetText('UI.qqtEventRecordDetail.score',value)
    qqtEventWriteLines('UI.qqtEventRecordDetail.message',message)
    Win_EnableWidget('UI.qqtEventRecordDetail.replay',row is not None and row[16] in ('verified','recorded') and not qqtEventReplayToken)
    Win_ShowWidget('UI.qqtEventRecordDetail',1)
    ui_setCapture('UI.qqtEventRecordDetail')
    Win_SetFocus('UI.qqtEventRecordDetail.back')


def qqtEventCloseRecordDetail(returnCapture=1):
    global qqtEventDetailWanted
    wasOpen = qqtEventDetailWanted
    qqtEventDetailWanted = 0
    Win_ShowWidget('UI.qqtEventRecordDetail',0)
    if returnCapture and wasOpen:
        if qqtEventVisible:
            ui_setCapture('UI.qqtEvents');Win_SetFocus('UI.qqtEvents.close')
        else: qqtEventReturnCapture()


def qqtEventReplayViewedRecord():
    row = qqtEventViewedRecord
    if qqtEventHistoryUin == long(GetLocalUin()): row = qqtEventRecord
    if row is None: return
    qqtEventCloseRecordDetail()
    qqtEventReplayRow(row)


def qqtEventReplayRow(row):
    global qqtEventReplay, qqtEventReplayToken, qqtEventReplayRun, qqtEventReplayWait, qqtEventRequestSerial
    if row[16] not in ('verified','recorded'):
        qqtEventHint(qqtEventReplayLabels.get(row[16],'录像不可用') + '，此记录暂时不能播放')
        return
    qqtEventRequestSerial += 1
    qqtEventReplayToken = 'v%d' % qqtEventRequestSerial
    qqtEventReplayRun, qqtEventReplayWait, qqtEventReplay = row[1], 0, 1
    qqtEventHint('正在校验并连接这份录像…')
    if not qqtEventSend('replay2 ' + row[1] + ' ' + qqtEventReplayToken):
        qqtEventReplayToken, qqtEventReplayRun, qqtEventReplay = '', '', 0
        qqtEventHint('当前连接尚未准备好，请稍后重试')
    qqtEventPaintActions()


def qqtEventPaintReplay():
    global qqtEventReplayTick, qqtEventReplayCaption, qqtEventReplayFailure
    label = '赛事录像'
    if qqtEventReplayFormat == 'server-data-v1': label = '服务端数据重建（示意）'
    mode, connection, count, age = qqtNativeFeatures.screen_status()
    read = getattr(qqtNativeFeatures, 'screen_replay_status', None)
    state = None
    raw = ()
    if read:
        try:
            raw = read()
            if len(raw) == 5:
                status, format, current, total, sequence = map(long, raw)
                if (status in (0,1,2,3,4) and format in (0,1,2) and current >= 0
                        and current <= total and total == qqtEventReplayLength
                        and (qqtEventReplayFormat != 'server-data-v1' or format == 2)
                        and (format != 2 or qqtEventReplayFormat == 'server-data-v1')
                        and (status != 2 or (sequence > 0 and current == total))):
                    state = (status,current,total)
                elif status in (0,1,2) and not qqtEventReplayFailure:
                    qqtEventReplayFailure = '回放状态与请求不符，已停止；请退出后重试'
                    qqtNativeFeatures.screen_stop()
        except (AttributeError,ValueError,IndexError,TypeError):
            raw = ()
    if qqtEventReplayFailure:
        label += ' · ' + qqtEventReplayFailure
    elif state is not None:
        status,current,total = state
        qqtEventReplayTick = current
        phase = {0:'缓冲中',1:'播放中',2:'回放结束（服务端已确认）',
                 3:'记录不完整，播放已停止',4:'播放失败，请退出后重试'}[status]
        label += ' · %s / %s · %s' % (qqtEventTime(current),qqtEventTime(total),phase)
    elif connection == 3 or (raw and raw[0] in (3,4)):
        label += ' · 连接已结束，未确认完成；请退出后重试'
    elif count > 0:
        # A legacy replay sends frames without T progress packets. Its absent
        # timeline is not an ACK wait and must not be described as one.
        # Only decoded-frame freshness is known; never synthesize completion.
        if qqtEventReplayFormat == 'server-data-v1':
            label += ' · 已收 %d 帧 · 等待播放进度确认' % count
        elif age > 2000:
            label += ' · 已收 %d 帧 · 画面缓冲中（%.1f 秒未收到新帧）' % (count, age / 1000.0)
        else:
            label += ' · 已收 %d 帧 · 播放中（此录像不提供进度）' % count
    else:
        label += ' · 正在连接，等待画面…'
    if label != qqtEventReplayCaption:
        qqtEventReplayCaption = label
        Win_SetText('UI.qqtSpectator.status',label)


def qqtEventReplaySelected():
    if qqtEventSelected < 0 or qqtEventSelected >= len(qqtEventRows):
        qqtEventHint('请先选中一份挑战记录')
        return
    qqtEventReplayRow(qqtEventRows[qqtEventSelected])


def qqtEventReplayBest():
    row = qqtEventRecord
    if row is None and qqtEventBest is not None and qqtEventBest[0] == 'ranked': row = qqtEventBest[1]
    if row is None:
        qqtEventHint('这张地图还没有可观看的个人最佳录像')
        return
    qqtEventReplayRow(row)


def qqtEventPublishSelected():
    if qqtEventSelected < 0 or qqtEventSelected >= len(qqtEventRows):
        qqtEventHint('请先在挑战记录中选中一份结算')
        return
    row = qqtEventRows[qqtEventSelected]
    if long(row[2]) != long(GetLocalUin()):
        qqtEventHint('只能发布自己的挑战成绩')
        return
    if row[8] == 'running':
        qqtEventHint('本次挑战尚未结算')
        return
    qqtEventAskPublish(row[1], '发布此成绩会更新今天公开展示的同类成绩。\n历史最佳与全部挑战记录继续保留。')


def qqtEventStart():
    global qqtEventPreparing, qqtEventPrepareAge
    if qqtEventTab == 'ranked': return
    if qqtEventPreparing is not None or qqtEventAutoStart or qqtEventExpectBegin or qqtEventRun: return
    if Win_GetCurScreen() != 'selRoom' or not qqtEventSupported():
        qqtEventHint('请先回到大厅，并使用配套客户端')
        return
    if qqtEventMap <= 0:
        qqtEventHint('地图尚未读取完成，请稍后重试')
        return
    used = qqtEventUsed
    if qqtEventTab == 'lowtier': used = qqtEventLowUsed
    if qqtEventTab in ('speedrun','lowtier') and used >= 3:
        qqtEventHint('今天该赛事的三次机会已用完')
        return
    qqtEventHint('正在准备单人挑战…')
    qqtEventPreparing,qqtEventPrepareAge = (qqtEventTab,qqtEventMap),0
    qqtEventPaintActions()
    if not qqtEventSend('prepare %s %d' % (qqtEventTab,qqtEventMap)):
        qqtEventCancelStart(0);qqtEventPaintActions()
        qqtEventHint('赛事请求未发送，请检查配套客户端和当前连接')


def qqtEventOpen():
    global qqtEventVisible, qqtEventLastScene
    if Win_GetCurScreen() not in ('selRoom','room'): return
    account = long(GetLocalUin())
    if account != qqtEventAccount: qqtEventResetAccount(account)
    qqtEventLastScene = Win_GetCurScreen()
    if not qqtEventSupported():
        qqtEventHint('赛事需要配套客户端，请更新后重试')
        return
    missing = qqtEventCheckAssets()
    if missing:
        message = '赛事资源缺失或损坏：' + missing + '。请使用完整配套客户端。'
        qqtEventHint(message)
        if 'ui_msgBox' in globals() and 'Win_ShowMsgBox' in globals():
            ui_msgBox(2);Win_ShowMsgBox(message,'赛事资源检查',2,'UI.SysMsgbox',0)
        return
    qqtEventVisible = 1
    Win_ShowWidget('UI.qqtEvents',1)
    ui_setCapture('UI.qqtEvents')
    Win_SetFocus('UI.qqtEvents.close')
    qqtEventSend('sync')
    qqtEventSend('maps')
    qqtEventRefresh(0)


def qqtEventReturnCapture():
    # ui_setCapture(widget) in the retail uiFunc.pyc wraps this same native
    # API. Returning to the UI root includes the guide bar and current scene;
    # the hidden events/finish window never remains the captured target.
    Win_SetCapture('UI')
    Win_SetFocus('UI.' + Win_GetCurScreen())


def qqtEventClose(cancelReplay=1):
    global qqtEventVisible, qqtEventReplayToken, qqtEventReplayRun, qqtEventReplay
    qqtEventCancelStart()
    qqtEventVisible = 0
    qqtEventCancelRequest()
    if cancelReplay:
        qqtEventReplayToken, qqtEventReplayRun, qqtEventReplay = '', '', 0
    qqtEventCloseRecordDetail(0)
    qqtEventCloseRules(0)
    Win_ShowWidget('UI.qqtEvents',0)
    qqtEventReturnCapture()


def qqtEventAskPublish(run, message):
    global qqtEventFinish, qqtEventFinishLabel
    qqtEventFinish, qqtEventFinishLabel = run, message
    qqtEventWriteLines('UI.qqtEventFinish.message',message)
    Win_ShowWidget('UI.qqtEventFinish',1)
    ui_setCapture('UI.qqtEventFinish')
    Win_SetFocus('UI.qqtEventFinish.keep')


def qqtEventFinishChoice(publish):
    global qqtEventFinish
    if publish and qqtEventFinish: qqtEventSend('select ' + qqtEventFinish)
    qqtEventFinish = None
    Win_ShowWidget('UI.qqtEventFinish',0)
    if qqtEventVisible:
        ui_setCapture('UI.qqtEvents');Win_SetFocus('UI.qqtEvents.close')
    else: qqtEventReturnCapture()


def qqtEventProcessPending():
    global qqtEventRefreshPending, qqtEventPendingEnd
    if Win_GetCurScreen() not in ('room','selRoom') or not qqtAdventureNoticeReady(): return
    if qqtEventPendingEnd is not None:
        run,label = qqtEventPendingEnd
        qqtEventPendingEnd = None
        qqtEventAskPublish(run,label)
    if qqtEventRefreshPending:
        qqtEventRefreshPending = 0
        qqtEventRefresh()


def qqtEventRow2(parts, offset):
    r = parts[offset:offset+19]
    if len(r) != 19: raise ValueError('row length')
    if r[9] not in ('true','false') or r[10] not in ('true','false') or r[11] not in ('0','1'): raise ValueError('row flags')
    row = (int(r[0]),r[1],long(r[2]),qqtEventUnhex(r[3]),int(r[4]),long(r[5]),int(r[6]),long(r[7]),
        r[8],r[9]=='true',r[10]=='true',int(r[11]),r[12],int(r[13]),int(r[14]),int(r[15]),r[16],qqtEventUnhex(r[17]),r[18])
    if row[0] < 0 or row[5] < 0 or row[7] < 0 or row[7] > long('18446744073709551615'): raise ValueError('row numeric bounds')
    if row[1] and (len(row[1]) != 32 or row[4] != qqtEventMap): raise ValueError('row identity')
    return row


def qqtEventReceiveRecord2(kind, parts):
    global qqtEventRecord, qqtEventViewedRecord, qqtEventRecordError, qqtEventViewedRecordError
    if not qqtEventLoading or not qqtEventRequestToken or len(parts) < 8: return
    if tuple(parts[3:8]) != qqtEventRequestStamp: return
    owner = long(GetLocalUin())
    target = owner
    if kind == 'RECORDERR2':
        if len(parts) != 10: raise ValueError('record error length')
        target = long(parts[8])
        message = qqtEventUnhex(parts[9]) or '个人纪录读取失败，请刷新'
        if target == owner: qqtEventRecordError = message
        elif qqtEventList == 'history' and target == qqtEventHistoryUin: qqtEventViewedRecordError = message
        else: return
    else:
        offset = 9
        if kind == 'TARGETRECORD2':
            if len(parts) != 29 or qqtEventList != 'history': raise ValueError('target record shape')
            target,offset = long(parts[8]),10
            if target != qqtEventHistoryUin or target == owner: return
        elif len(parts) != 28: raise ValueError('record length')
        state = parts[offset-1]
        if state not in ('saved','no_result'): raise ValueError('record state')
        row = qqtEventRow2(parts,offset)
        if row[2] != target or row[0] != 0: raise ValueError('record owner/rank')
        if state == 'saved' and not qqtEventRecordValid(row): raise ValueError('record outcome')
        if state == 'no_result' and row[1]: raise ValueError('unexpected empty record')
        if not row[1]: row = None
        if target == owner: qqtEventRecord,qqtEventRecordError = row,''
        else: qqtEventViewedRecord,qqtEventViewedRecordError = row,''
    qqtEventPaintPersonal()
    qqtEventPaintRecordDetail()


def qqtEventReceiveList2(kind, parts):
    global qqtEventStage, qqtEventRows, qqtEventSelected, qqtEventTotal, qqtEventHasMore
    global qqtEventBest, qqtEventMyPending, qqtEventPending, qqtEventLoadError
    if not qqtEventLoading or not qqtEventRequestToken or len(parts) < 8: return
    if tuple(parts[3:8]) != qqtEventRequestStamp: return
    if kind == 'ERR2':
        if len(parts) == 10: qqtEventReadFailure(qqtEventUnhex(parts[9]) or '记录读取失败')
        return
    if kind == 'LIST2' and len(parts) == 13:
        total,count,pageSize,pending = int(parts[8]),int(parts[10]),int(parts[11]),int(parts[12])
        if total < 0 or count < 0 or count > 10 or pageSize != 10 or pending not in (0,1): raise ValueError('list bounds')
        qqtEventStage = {'rows':[],'total':total,'more':parts[9]=='true','count':count,'pendingCount':pending,'pending':None,'mine':None,'myPending':None}
        return
    if qqtEventStage is None: return
    if kind == 'ROW2' and len(parts) == 27:
        if len(qqtEventStage['rows']) >= qqtEventStage['count']: raise ValueError('too many rows')
        qqtEventStage['rows'].append(qqtEventRow2(parts,8))
    elif kind == 'PENDING2' and len(parts) == 28:
        if qqtEventStage['pending'] is not None or qqtEventStage['pendingCount'] != 1: raise ValueError('pending count')
        qqtEventStage['pending'] = (parts[27],qqtEventRow2(parts,8))
    elif kind in ('MYBEST2','MYPENDING2') and len(parts) == 28:
        row = qqtEventRow2(parts,9)
        if not row[1]: row = None
        if kind == 'MYPENDING2' and row is None: raise ValueError('empty candidate')
        key = 'mine'
        if kind == 'MYPENDING2': key = 'myPending'
        qqtEventStage[key] = (parts[8],row)
    elif kind == 'ENDLIST2' and len(parts) == 10:
        rows,pendingCount = int(parts[8]),int(parts[9])
        havePending = int(qqtEventStage['pending'] is not None)
        if rows != qqtEventStage['count'] or rows != len(qqtEventStage['rows']) or pendingCount != havePending or pendingCount != qqtEventStage['pendingCount'] or qqtEventStage['mine'] is None: raise ValueError('incomplete response')
        # Commit only a complete, current response. No partial page flashes or
        # old map/page response is allowed to replace the screen or my best.
        stage = qqtEventStage
        qqtEventCancelRequest()
        qqtEventRows,qqtEventSelected = stage['rows'],-1
        qqtEventTotal,qqtEventHasMore = stage['total'],stage['more']
        qqtEventBest,qqtEventMyPending,qqtEventPending = stage['mine'],stage['myPending'],stage['pending']
        qqtEventLoadError = ''
        qqtEventPaintRows();qqtEventPaintPersonal();qqtEventPaintRecordDetail()
        qqtEventHint('历史记录跨日保留 · 今日公开展示可单独选择')


def qqtEventResetAccount(account):
    global qqtEventAccount, qqtEventRun, qqtEventRunKind, qqtEventPendingEnd, qqtEventFinish
    global qqtEventRefreshPending, qqtEventUsed, qqtEventLowUsed, qqtEventBonus, qqtEventReady
    global qqtEventBest, qqtEventMyPending, qqtEventPending, qqtEventRows, qqtEventReplayToken, qqtEventReplayRun, qqtEventReplay
    global qqtEventSelected, qqtEventHistoryUin, qqtEventHistoryName, qqtEventAutoStart, qqtEventAutoWait, qqtEventLoadError
    global qqtEventRecord, qqtEventViewedRecord, qqtEventRecordError, qqtEventViewedRecordError, qqtEventRecordStamp
    global qqtEventExpectBegin, qqtEventBeginWait, qqtEventBeginReads, qqtEventLastEnd, qqtEventAttestState, qqtEventLiveState
    global qqtEventReplayFormat, qqtEventReplayCaption, qqtEventReplayFailure, qqtScreenViewing
    global qqtEventFinalSent, qqtEventFlush, qqtEventAttestAge, qqtEventAttestWait
    if qqtEventReplay and qqtScreenViewing == -1:
        qqtNativeFeatures.screen_stop()
        qqtScreenViewing = 0
        Win_ShowWidget('UI.qqtSpectator',0)
    qqtEventReplayFormat,qqtEventReplayCaption = '',''
    qqtEventReplayFailure = ''
    qqtEventCancelStart(0)
    qqtEventExpectBegin,qqtEventBeginWait,qqtEventBeginReads = 0,0,0
    qqtEventLastEnd,qqtEventAttestState,qqtEventLiveState = '',None,None
    qqtEventFinalSent,qqtEventFlush,qqtEventAttestAge,qqtEventAttestWait = 0,0,1000,0
    Win_ShowWidget('UI.qqtEventLive',0)
    qqtEventCloseRecordDetail(0)
    qqtEventRecord,qqtEventViewedRecord,qqtEventRecordStamp = None,None,None
    qqtEventRecordError,qqtEventViewedRecordError = '',''
    if qqtEventVisible: qqtEventClose()
    elif qqtEventFinish is not None: qqtEventReturnCapture()
    Win_ShowWidget('UI.qqtEventFinish',0)
    qqtEventSelected,qqtEventHistoryUin,qqtEventHistoryName = -1,account,'我的挑战记录'
    qqtEventAutoStart,qqtEventAutoWait,qqtEventLoadError = 0,0,''
    qqtEventAccount = account
    qqtEventCancelRequest()
    qqtEventRun,qqtEventRunKind = '',''
    qqtEventPublished.clear();qqtEventPersonal.clear();qqtEventLatest.clear();qqtEventHP.clear();qqtEventLatestHP.clear()
    qqtEventBest,qqtEventMyPending,qqtEventPending,qqtEventRows = None,None,None,[]
    qqtEventReplayToken,qqtEventReplayRun,qqtEventReplay = '','',0
    qqtEventSetItemLock(0)
    qqtEventPendingEnd,qqtEventFinish,qqtEventRefreshPending = None,None,0
    qqtEventReady,qqtEventUsed,qqtEventLowUsed,qqtEventBonus = 0,0,0,0
    if qqtEventSupported(): qqtNativeFeatures.contest_configure('',0)


def qqtReceiveEvent(name, source, message):
    global qqtEventReady, qqtEventUsed, qqtEventLowUsed, qqtEventBonus, qqtEventMaps, qqtEventMap, qqtEventMapsReady
    global qqtEventAutoStart, qqtEventAutoWait, qqtEventRun, qqtEventRunKind, qqtEventFlush, qqtEventFinalSent
    global qqtEventRunMap, qqtEventRefreshPending, qqtEventPendingEnd, qqtEventTab, qqtEventList, qqtEventHistoryUin, qqtEventHistoryName, qqtEventPage
    global qqtEventReplay, qqtEventReplayToken, qqtEventReplayRun, qqtEventReplayTick, qqtEventReplayLength, qqtScreenViewing, qqtScreenPending
    global qqtEventReplayFormat, qqtEventReplayCaption, qqtEventReplayFailure
    global qqtEventRecordError, qqtEventViewedRecordError
    global qqtEventPreparing, qqtEventExpectBegin, qqtEventBeginWait, qqtEventBeginReads, qqtEventLastEnd, qqtEventAttestState, qqtEventLiveState, qqtEventLiveAge
    global qqtEventAttestAge, qqtEventAttestWait
    if name != '系统' or source != 0 or not message.startswith('QQT_EVENT|'): return 0
    p = message.split('|')
    if len(p) < 3 or not p[1].isdigit() or long(p[1]) != long(GetLocalUin()): return 1
    if qqtEventAccount != long(p[1]): qqtEventResetAccount(long(p[1]))
    kind = p[2]
    try:
        if kind in ('MYRECORD2','TARGETRECORD2','RECORDERR2'):
            qqtEventReceiveRecord2(kind,p)
        elif kind in ('LIST2','ROW2','PENDING2','MYBEST2','MYPENDING2','ENDLIST2','ERR2'):
            qqtEventReceiveList2(kind,p)
        elif kind in ('LIST','ROW'):
            # Untagged responses remain understood by old clients, but this
            # UI never accepts them into a current tagged page.
            pass
        elif kind == 'STATUS' and len(p) == 7:
            qqtEventReady,qqtEventUsed,qqtEventBonus = 1,int(p[3]),int(p[4])
            qqtEventPublished['speedrun'],qqtEventPublished['damage'] = p[5],p[6]
            qqtEventFooter()
        elif kind == 'ALLOWANCE' and len(p) == 6 and p[3] == 'lowtier':
            qqtEventLowUsed = int(p[4]);qqtEventPublished['lowtier'] = p[5]
            qqtEventFooter()
        elif kind == 'MYRANK' and len(p) in (12,13) and p[3] in ('speedrun','damage','lowtier'):
            if len(p) == 13: qqtEventHP[p[3]] = int(p[12])
            qqtEventPersonal[p[3]] = (p[4],int(p[5]),int(p[6]),p[7],long(p[8]),long(p[9]),int(p[10]),p[11])
            qqtEventFooter()
        elif kind == 'LATEST' and len(p) in (10,11) and p[3] in ('speedrun','damage','lowtier'):
            if len(p) == 11: qqtEventLatestHP[p[3]] = int(p[10])
            qqtEventLatest[p[3]] = (p[4],int(p[5]),p[6],long(p[7]),long(p[8]),int(p[9]))
            qqtEventFooter()
        elif kind == 'MAPS': qqtEventMaps,qqtEventMapsReady = [],0
        elif kind == 'MAP' and len(p) == 5:
            ident = int(p[3])
            if ident > 0 and len(qqtEventMaps) < 256:
                qqtEventMaps.append((ident,qqtEventUnhex(p[4])))
                if not qqtEventMap and qqtEventTab != 'damage': qqtEventMap = ident
        elif kind == 'MAPEND':
            qqtEventMapsReady = 1
            qqtEventPaintMaps()
            if qqtEventVisible: qqtEventRefresh(0)
        elif kind == 'ARMED' and len(p) == 5:
            if qqtEventPreparing != (p[3],int(p[4])) or Win_GetCurScreen() != 'selRoom': return 1
            qqtEventPreparing = None
            qqtEventAutoStart,qqtEventAutoWait = 1,0
            qqtEventExpectBegin,qqtEventBeginWait,qqtEventBeginReads = 1,0,0
            qqtEventClose()
            CreateRoom('',2,2,'')
        elif kind == 'NONE':
            if qqtEventExpectBegin: qqtEventHint('本局未登记为赛事，请返回大厅重新发起挑战')
            qqtEventExpectBegin = 0
            qqtEventRun,qqtEventRunKind,qqtEventFlush = '','',0
            qqtNativeFeatures.contest_configure('',0);qqtEventSetItemLock(0)
            qqtEventPaintLive()
        elif kind == 'BEGIN' and len(p) == 6 and qqtEventSupported():
            if len(p[3]) != 32 or p[4] not in ('speedrun','damage','lowtier'): return 1
            if p[3] == qqtEventLastEnd: return 1
            if qqtEventRun == p[3] and (p[4] != qqtEventRunKind or int(p[5]) != qqtEventRunMap): return 1
            if qqtEventRun != p[3]:
                qqtEventFlush,qqtEventFinalSent,qqtEventAttestState = 0,0,None
                qqtEventAttestAge,qqtEventAttestWait = 1000,0
            qqtEventCancelStart(0)
            qqtEventExpectBegin,qqtEventAutoStart = 0,0
            qqtEventRun,qqtEventRunKind,qqtEventRunMap = p[3],p[4],int(p[5])
            mode = 1
            if p[4] == 'damage': mode = 2
            qqtNativeFeatures.contest_configure(p[3],mode);qqtEventSetItemLock(1)
            qqtEventLiveAge = 250
        elif kind == 'FLUSH' and len(p) == 4 and p[3] == qqtEventRun:
            qqtEventFlush = 1
            qqtEventLiveAge = 250
            qqtEventHint('挑战已结束，正在同步伤害并保存成绩…')
        elif kind == 'ACK' and len(p) == 4 and p[3] == qqtEventRun:
            qqtEventHint('核对请求已接收，正在保存成绩…')
        elif kind == 'ACK2' and len(p) == 8 and p[3] == qqtEventRun and p[7] == 'matched':
            sequence,total,lost = long(p[4]),long(p[5]),long(p[6])
            signature = (sequence,total % long('2147483648'),total // long('2147483648'),lost)
            if qqtEventFinalSent and signature == qqtEventAttestState:
                qqtEventFinalSent = 2
                qqtEventHint('伤害明细与结算核对一致，正在保存成绩…')
        elif kind == 'END' and len(p) in (9,10,12):
            if p[3] == qqtEventLastEnd or (qqtEventRun and p[3] != qqtEventRun): return 1
            if not qqtEventRun and (qqtEventPreparing is not None or qqtEventAutoStart or qqtEventExpectBegin): return 1
            qqtEventLastEnd = p[3]
            wasDamage = qqtEventRunKind == 'damage'
            if qqtEventRunKind in ('speedrun','damage','lowtier'): qqtEventTab,qqtEventMap = qqtEventRunKind,qqtEventRunMap
            qqtEventList,qqtEventHistoryUin,qqtEventHistoryName,qqtEventPage = 'history',long(GetLocalUin()),'我的挑战记录',0
            qqtNativeFeatures.contest_configure('',0);qqtEventSetItemLock(0)
            qqtEventRun,qqtEventRunKind,qqtEventFlush = '','',0
            qqtEventFinalSent,qqtEventAttestAge,qqtEventAttestWait = 0,1000,0
            qqtEventExpectBegin = 0
            qqtEventPaintLive()
            qqtNativeFeatures.screen_stop();qqtScreenCommand('/qqt screen off')
            label = '本次耗时：%s · 已过 %d 关' % (qqtEventTime(p[5]),int(p[6]))
            if p[4] != 'cleared' and not wasDamage: label += '\n未通关记录已保存，不会当作通关成绩。'
            if wasDamage: label = '本次累计伤害：' + p[7]
            if len(p) >= 10 and p[9] != 'true': label += '\n信息记录不完整，本次不能进入有效榜。'
            elif len(p) == 12 and p[10] == '1' and p[11] == 'complete':
                label += '\n服务器数据记录完整，可查看数据重建回放。'
                if p[8] != 'true': label += '未录制原生画面。'
            elif p[8] != 'true':
                if len(p) == 12: label += '\n回放证据不完整，本次无法核验；不会一直等待录像上传。'
                else: label += '\n录像不完整，优胜候选须等待核验。'
            qqtEventPendingEnd = (p[3],label+'\n是否更新今天公开展示的成绩？历史最佳独立保留。')
            qqtEventRefreshPending = 1
            qqtEventPaintMaps();qqtEventProcessPending()
        elif kind == 'VIEW2' and len(p) in (9,10) and qqtEventReplayToken and p[3] == qqtEventReplayToken and p[4] == qqtEventReplayRun:
            format = ''
            if len(p) == 10:
                if p[9] != 'server-data-v1' or not hasattr(qqtNativeFeatures,'screen_replay_status'):
                    qqtEventReplayToken,qqtEventReplayRun,qqtEventReplay = '','',0
                    qqtEventHint('请更新配套客户端后观看数据重建回放');qqtEventPaintActions()
                    return 1
                format = p[9]
            duration = long(p[7])
            if duration <= 0 or duration > long('2147483647'): raise ValueError('replay duration')
            if qqtNativeFeatures.screen_start(p[5],2,int(p[6])):
                qqtEventReplayToken = ''
                qqtScreenViewing,qqtScreenPending = -1,0
                qqtEventReplayTick,qqtEventReplayLength = 0,duration
                qqtEventReplayFormat,qqtEventReplayCaption = format,''
                qqtEventReplayFailure = ''
                qqtScreenClearRoster()
                title = '赛事录像'
                if format: title = '服务端数据重建（示意）'
                Win_SetText('UI.qqtSpectator.title',qqtEventUnhex(p[8])+' · '+title)
                qqtEventClose(0)
                Win_ShowWidget('UI.qqtSpectator',1)
                ui_setCapture('UI.qqtSpectator');Win_SetFocus('UI.qqtSpectator.close')
                qqtEventPaintReplay()
            else:
                qqtEventReplayToken,qqtEventReplayRun,qqtEventReplay = '','',0
                qqtEventHint('录像连接未建立，请稍后重试');qqtEventPaintActions()
        elif kind == 'REPLAYERR2' and len(p) == 6 and qqtEventReplayToken and p[3] == qqtEventReplayToken and p[4] == qqtEventReplayRun:
            qqtEventReplayToken,qqtEventReplayRun,qqtEventReplay = '','',0
            qqtEventHint(qqtEventUnhex(p[5]) or '录像校验失败');qqtEventPaintActions()
        elif kind == 'ERR' and len(p) >= 4:
            qqtEventCancelStart()
            qqtEventAutoStart = 0
            qqtEventExpectBegin = 0
            qqtEventHint(qqtEventUnhex(p[3]))
            qqtEventPaintActions()
        elif kind == 'SELECTED':
            qqtEventHint('今日成绩已发布；历史最佳和全部记录继续保留')
            qqtEventList,qqtEventPage,qqtEventRefreshPending = 'board',0,1
            qqtEventProcessPending()
    except (ValueError,IndexError,TypeError):
        if kind == 'VIEW2' and len(p) >= 5 and p[3] == qqtEventReplayToken and p[4] == qqtEventReplayRun:
            qqtEventReplayToken,qqtEventReplayRun,qqtEventReplay = '','',0
            qqtEventHint('回放连接信息不完整，请刷新后重试');qqtEventPaintActions()
        elif kind in ('LIST2','ROW2','PENDING2','MYBEST2','MYPENDING2','ENDLIST2','ERR2') and len(p) >= 8 and tuple(p[3:8]) == qqtEventRequestStamp:
            qqtEventReadFailure('收到不完整的赛事记录')
        elif kind in ('MYRECORD2','TARGETRECORD2','RECORDERR2') and qqtEventLoading and len(p) >= 8 and tuple(p[3:8]) == qqtEventRequestStamp:
            if kind == 'MYRECORD2' or (kind == 'RECORDERR2' and len(p) > 8 and p[8] == str(GetLocalUin())):
                qqtEventRecordError = '收到不完整的个人纪录，请刷新'
            else: qqtEventViewedRecordError = '收到不完整的玩家纪录，请刷新'
            qqtEventPaintPersonal();qqtEventPaintRecordDetail()
    return 1


def qqtEventPump(elapsed):
    global qqtEventAutoStart, qqtEventAutoWait, qqtEventLastScene, qqtEventFlush, qqtEventFinalSent, qqtEventRetry
    global qqtEventReplayTick, qqtEventRefreshPending, qqtEventLoadAge, qqtEventReplayWait, qqtEventReplayToken, qqtEventReplayRun, qqtEventReplay
    global qqtEventPrepareAge, qqtEventExpectBegin, qqtEventBeginWait, qqtEventBeginReads, qqtEventAttestState, qqtEventLiveAge
    global qqtEventAttestAge, qqtEventAttestWait
    if not qqtEventSupported(): return
    account,scene = long(GetLocalUin()),Win_GetCurScreen()
    if account != qqtEventAccount: qqtEventResetAccount(account)
    if qqtEventLoading:
        qqtEventLoadAge += elapsed
        if qqtEventLoadAge >= 10000: qqtEventReadFailure('读取超时')
    if qqtEventReplayToken:
        qqtEventReplayWait += elapsed
        if qqtEventReplayWait >= qqtEventReplayWaitMS:
            qqtEventReplayToken,qqtEventReplayRun,qqtEventReplay = '','',0
            qqtEventHint('录像连接超时，请重新选择观看');qqtEventPaintActions()
    if qqtEventPreparing is not None:
        qqtEventPrepareAge += max(0,elapsed)
        if qqtEventPrepareAge >= 10000:
            qqtEventCancelStart();qqtEventPaintActions()
            qqtEventHint('准备挑战超时，请刷新后重新开始')
    if qqtEventAutoStart:
        qqtEventAutoWait += elapsed
        if scene == 'room' and qqtEventAutoWait >= 250 and Win_IsEnabled('UI.room.startBtn'):
            qqtEventAutoStart = 0;UserReady(0)
        elif qqtEventAutoWait > 10000:
            qqtEventAutoStart,qqtEventExpectBegin = 0,0
            qqtEventHint('开局未完成，请检查房间后重试')
    if qqtEventExpectBegin:
        qqtEventBeginWait += max(0,elapsed)
        if scene == 'game' and qqtEventBeginReads < 3 and qqtEventBeginWait >= qqtEventBeginReads*2000:
            qqtEventSend('current');qqtEventBeginReads += 1
        if qqtEventBeginWait >= 10000:
            qqtEventExpectBegin = 0
            qqtEventHint('赛事启动信息未确认，请返回大厅刷新挑战记录')
    if scene != qqtEventLastScene:
        if qqtEventLastScene == 'game' and qqtEventRun: qqtEventFlush = 1
        qqtEventLastScene = scene
        qqtEventApplyItemLock()
        if scene in ('room','selRoom') and qqtEventFinish: qqtEventAskPublish(qqtEventFinish,qqtEventFinishLabel)
        if scene == 'selRoom' and qqtEventReady and qqtEventVisible: qqtEventRefreshPending = 1
        if not qqtEventRun: qqtEventPaintLive()
    if qqtEventRun:
        state = qqtNativeFeatures.contest_status()
        signature = (state[1],state[2],state[3],state[5])
        if signature != qqtEventAttestState:
            qqtEventFinalSent,qqtEventAttestAge = 0,1000
        if qqtEventFlush:
            qqtEventAttestWait += max(0,elapsed)
            qqtEventAttestAge += max(0,elapsed)
        # A local send and a legacy uncorrelated ACK do not certify this
        # summary. Retry within the server's eight-second drain window until
        # a matching ACK2, END, account change or a new native state arrives.
        if qqtEventFlush and not state[4] and qqtEventFinalSent != 2 and qqtEventAttestWait <= 8000 and qqtEventAttestAge >= 1000:
            total = long(state[2])+long(state[3])*long('2147483648')
            qqtEventSend('attest %s %d %s %d' % (qqtEventRun,state[1],str(total),state[5]))
            qqtEventFinalSent,qqtEventAttestState,qqtEventAttestAge = 1,signature,0
        qqtEventLiveAge += max(0,elapsed)
        if qqtEventLiveAge >= 250:
            qqtEventLiveAge = 0;qqtEventPaintLive(state)
        if scene == 'game' and qqtNativeFeatures.screen_status()[0] == 0:
            qqtEventRetry += elapsed
            if qqtEventRetry >= 2000:
                qqtEventRetry = 0;qqtScreenCommand('/qqt screen source')
    qqtEventProcessPending()
    if qqtEventReplay and qqtScreenViewing == -1:
        qqtEventPaintReplay()


# The original Static mixin keeps labels/art from intercepting the parent
# row button's native hover, press, selection and scaled mouse hit testing.
class QQTEventLabel(TLabel, Static):
    textfont = 1
    textsize = 12
    drawcolor = (255,255,255,255)
    textEdgeType = -1


class QQTEventLive(QQTEventLabel):
    # Right sidebar, below the native PVE clock. Static labels do not take
    # input capture or overlay the 600x520 battlefield/left health roster.
    rect = (612,62,180,46)
    visible = 0
    initlayer = 99998
    class children:
        class value(QQTEventLabel): rect = (0,0,180,18);textsize = 11
        class note(QQTEventLabel): rect = (0,23,180,17);textsize = 10


UI.children.qqtEventLive = QQTEventLive


class QQTEventPanel(TDlg):
    rect = (28,34,744,562)
    visible = 0
    initlayer = 999999
    bkimage = 'object/ui/events/panel.img'
    bkcolor = (23,143,207,255)
    def OnEscape(): qqtEventClose()
    class children:
        class title(QQTEventLabel):
            rect = (64,10,360,25);caption = 'QQ堂挑战赛事';textsize = 20;drawcolor = (255,255,255,255)
        class subtitle(QQTEventLabel):
            rect = (64,37,625,16);caption = '每一次挑战，都留下自己的纪录';textsize = 11;drawcolor = (255,255,255,255)
        class mapTitle(QQTEventLabel): rect = (30,192,166,18);caption = '挑战地图'
        class listTitle(QQTEventLabel):
            rect = (434,17,260,20);caption = '历史最佳';textsize = 12;drawcolor = (255,255,255,255)
        class modeIcon(QQTEventLabel): rect = (26,115,32,32);bkimage = 'object/ui/events/mode_speedrun.img'
        class rules(QQTEventLabel): rect = (63,114,137,64);textsize = 11
        class personal(QQTEventLabel): rect = (231,150,476,18);textsize = 12
        class recordValue(QQTEventLabel): rect = (231,171,475,27);textsize = 22;drawcolor = (100,60,13,255)
        class recordMeta(QQTEventLabel): rect = (231,199,475,16);textsize = 11
        class dailyHeading(QQTEventLabel): rect = (29,426,160,16);caption = '今日状态';textsize = 12
        class today(QQTEventLabel): rect = (29,447,162,43);textsize = 11
        class status(today): rect = (16,548,712,12);textsize = 10
        class selection(QQTEventLabel): rect = (214,535,512,12);textsize = 10;drawcolor = (22,91,130,255)
        class pending(selection): visible = 0
        class page(selection): rect = (291,480,64,16);textsize = 11
        class damageMap(QQTEventLabel):
            rect = (34,232,150,142);visible = 0;textsize = 12
            caption = '五分钟 BOSS 挑战\n\nBOSS 无限血量\n角色正常受伤\n开局后禁止中途退出\n按累计伤害排名'
        class stateIcon(QQTEventLabel): rect = (438,300,64,64);bkimage = 'object/ui/events/empty.img'
        class stateText(QQTEventLabel): rect = (238,375,468,45);textstyle = dt_center
        class colRank(QQTEventLabel):
            rect = (218,228,30,18);caption = '名次';textsize = 11;drawcolor = (255,255,255,255)
        class colPlayer(colRank): rect = (257,228,92,18);caption = '玩家'
        class colMap(colRank): rect = (353,228,64,18);caption = '资格'
        class colScore(colRank): rect = (421,228,132,18);caption = '通关用时'
        class colDate(colRank): rect = (559,228,91,18);caption = '完成日期'
        class colVideo(colRank): rect = (656,228,68,18);caption = '录像'


def qqtEventButton(rect, caption, callback, skin='button', gold=0):
    class Button(TButton):
        bkimage = 'object/ui/events/' + skin + '.img'
        framescheme = [(0,0,2,2,3,3,1,1)]
        drawcolor = (255,255,255,255)
        textEdgeType = -1
        textstyle = dt_center | dt_vcenter
        textfont = 1
        textsize = 12
        def OnClick(this): callback()
    Button.rect,Button.caption = rect,caption
    return Button


QQTEventPanel.children.close = qqtEventButton((706,12,26,26),'',qqtEventClose,'close')
for qqtEventTabIndex,qqtEventTabKind,qqtEventTabCaption in ((0,'speedrun','探险速通'),(1,'damage','累计伤害'),(2,'lowtier','最低血量'),(3,'ranked','竞技排位 · 未开放')):
    def qqtEventTabCallback(kind=qqtEventTabKind): qqtEventTabSelect(kind)
    setattr(QQTEventPanel.children,qqtEventTabKind,qqtEventButton((16+181*qqtEventTabIndex,64,169,34),qqtEventTabCaption,qqtEventTabCallback,'tab'))
for qqtEventListIndex,qqtEventListKind,qqtEventListCaption in ((0,'board','今日榜'),(1,'best','历史最佳'),(2,'history','挑战记录')):
    def qqtEventListCallback(source=qqtEventListKind): qqtEventListSelect(source)
    setattr(QQTEventPanel.children,qqtEventListKind,qqtEventButton((214+104*qqtEventListIndex,110,100,26),qqtEventListCaption,qqtEventListCallback,'subtab'))
QQTEventPanel.children.refresh = qqtEventButton((632,110,94,26),'刷新',qqtEventRefresh,'button_refresh')
QQTEventPanel.children.start = qqtEventButton((22,505,184,36),'开始单人挑战',qqtEventStart,'button_gold',1)
QQTEventPanel.children.mapsPrev = qqtEventButton((22,389,70,26),'上一页',lambda:qqtEventPageMaps(-1),'button_small')
QQTEventPanel.children.mapsNext = qqtEventButton((128,389,70,26),'下一页',lambda:qqtEventPageMaps(1),'button_small')
QQTEventPanel.children.rowsPrev = qqtEventButton((214,474,70,26),'上一页',lambda:qqtEventPageRows(-1),'button_small')
QQTEventPanel.children.rowsNext = qqtEventButton((360,474,70,26),'下一页',lambda:qqtEventPageRows(1),'button_small')
QQTEventPanel.children.playerHistory = qqtEventButton((481,474,245,26),'查看所选玩家最佳与记录',qqtEventHistory,'button_link')
QQTEventPanel.children.replay = qqtEventButton((214,506,154,28),'观看选中录像',qqtEventReplaySelected)
QQTEventPanel.children.publish = qqtEventButton((375,506,154,28),'发布今日成绩',qqtEventPublishSelected)
QQTEventPanel.children.myBestReplay = qqtEventButton((536,506,190,28),'观看我的最佳',qqtEventReplayBest,'button_wide')
for qqtEventIndex in range(qqtEventMapSlots):
    def qqtEventMapCallback(index=qqtEventIndex): qqtEventChooseMap(index)
    button = qqtEventButton((22,217+28*qqtEventIndex,176,26),'',qqtEventMapCallback,'map',1)
    button.drawcolor = (17,72,105,255)
    setattr(QQTEventPanel.children,'map'+str(qqtEventIndex),button)


def qqtEventRowButton(index):
    class Row(TButton):
        rect = (214,248+22*index,512,22)
        visible = 0
        bkimage = 'object/ui/events/row.img'
        framescheme = [(0,0,2,2,3,3,1,1)]
        def OnClick(this): qqtEventSelectRow(index)
        class children:
            class rank(QQTEventLabel): rect = (4,3,30,16);textsize = 11;textstyle = dt_center
            class medal(QQTEventLabel): rect = (8,0,22,22);visible = 0;bkimage = 'object/ui/events/medal_gold.img';textsize = 11;textstyle = dt_center | dt_vcenter
            class player(QQTEventLabel): rect = (43,3,92,16);textsize = 11
            class map(QQTEventLabel): rect = (139,3,64,16);textsize = 11
            class score(QQTEventLabel): rect = (207,3,132,16);textsize = 10
            class date(QQTEventLabel): rect = (345,3,91,16);textsize = 10
            class video(QQTEventLabel): rect = (442,3,68,16);textsize = 11
    return Row


for qqtEventIndex in range(10): setattr(QQTEventPanel.children,'row'+str(qqtEventIndex),qqtEventRowButton(qqtEventIndex))
UI.children.qqtEvents = QQTEventPanel


class QQTEventFinish(TDlg):
    rect = (160,181,480,238)
    visible = 0
    initlayer = 999999
    bkimage = 'object/ui/events/finish.img'
    bkcolor = (23,143,207,255)
    def OnEscape(): qqtEventFinishChoice(0)
    class children:
        class title(QQTEventLabel):
            rect = (64,14,375,24);caption = '挑战结算';textsize = 20;drawcolor = (255,255,255,255)
        class message(QQTEventLabel): rect = (24,67,432,87);textsize = 13
        class saveNote(QQTEventLabel):
            rect = (24,158,432,26);textsize = 11
            caption = '挑战流水已保存 · 个人最佳自动保留\n发布只影响今日榜，奖励取最高一档'
QQTEventFinish.children.close = qqtEventButton((442,12,26,26),'',lambda:qqtEventFinishChoice(0),'close')
QQTEventFinish.children.publish = qqtEventButton((24,194,210,32),'发布本次成绩',lambda:qqtEventFinishChoice(1),'button_finish')
QQTEventFinish.children.keep = qqtEventButton((246,194,210,32),'保留今日原成绩',lambda:qqtEventFinishChoice(0),'button_finish')
UI.children.qqtEventFinish = QQTEventFinish


class QQTEventRecordDetail(TDlg):
    rect = (160,181,480,238)
    visible = 0
    initlayer = 999999
    bkimage = 'object/ui/events/finish.img'
    def OnEscape(): qqtEventCloseRecordDetail()
    class children:
        class title(QQTEventLabel): rect = (64,14,375,24);textsize = 16;drawcolor = (255,255,255,255)
        class score(QQTEventLabel): rect = (24,67,432,28);textsize = 22;drawcolor = (100,60,13,255)
        class message(QQTEventLabel): rect = (24,103,432,50);textsize = 12
        class note(QQTEventLabel):
            rect = (24,162,432,25);textsize = 11
            caption = '个人纪录独立保存\n正式名次按认证榜核验，不以未认证纪录顶替'
QQTEventRecordDetail.children.close = qqtEventButton((442,12,26,26),'',qqtEventCloseRecordDetail,'close')
QQTEventRecordDetail.children.back = qqtEventButton((24,194,210,32),'返回挑战记录',qqtEventCloseRecordDetail,'button_finish')
QQTEventRecordDetail.children.replay = qqtEventButton((246,194,210,32),'回看这份纪录',qqtEventReplayViewedRecord,'button_finish')
UI.children.qqtEventRecordDetail = QQTEventRecordDetail


# Use the retail navigation's unused center slot between tasks and profile.
# Leave all existing button positions, images, states and handlers untouched.
UI.children.guideBar.children.eventsBtn = qqtEventButton(UI.children.guideBar.children.memberBtn.rect,'',qqtEventOpen,'entry')

qqtOriginalEventScreenClose = qqtScreenClose

def qqtScreenClose():
    global qqtEventReplay, qqtEventReplayToken, qqtEventReplayRun
    replay = qqtEventReplay
    qqtEventReplay,qqtEventReplayToken,qqtEventReplayRun = 0,'',''
    qqtOriginalEventScreenClose()
    if replay: qqtEventOpen()


def qqtEventSetItemLock(value):
    global qqtEventItemsLocked
    qqtEventItemsLocked = value
    qqtEventApplyItemLock()


def qqtEventApplyItemLock():
    if Win_GetCurScreen() != 'game':
        Win_ShowWidget('UI.qqtEventItemNotice',0)
        return
    Win_EnableWidget('UI.game.statusBar',not qqtEventItemsLocked)
    Win_ShowWidget('UI.qqtEventItemNotice',qqtEventItemsLocked)


class QQTEventItemNotice(QQTEventLabel):
    rect = (185,542,362,18)
    visible = 0
    initlayer = 999999
    textfont = 1
    drawcolor = (255,230,153,255)
    caption = '赛事禁用主动道具 · 放泡、拾取与被动正常'
UI.children.qqtEventItemNotice = QQTEventItemNotice


qqtEventRulesText=['']
qqtEventExitRulesText=('赛事进行中禁止主动退出。\n'
    '强退可能导致：无法结算、探险等级\n'
    '无法调回、道具无法使用、宠物无法更换。\n'
    '该异常当前版本暂未修复，\n'
    '请完成赛事后再退出。')


def qqtEventOpenRules():
    # The exit warning leads the dialog: the four consequences and the
    # "not fixed yet" note must never sit below a clipped bottom edge.
    text=qqtEventExitRulesText+'\n\n'+qqtEventRulesText[0]
    qqtEventWriteLines('UI.qqtEventRules.message',text)
    Win_ShowWidget('UI.qqtEventRules',1)
    ui_setCapture('UI.qqtEventRules')
    Win_SetFocus('UI.qqtEventRules.back')
def qqtEventCloseRules(returnCapture=1):
    Win_ShowWidget('UI.qqtEventRules',0)
    if returnCapture:
        if qqtEventVisible:ui_setCapture('UI.qqtEvents');Win_SetFocus('UI.qqtEvents.rulesButton')
        else:qqtEventReturnCapture()
class QQTEventRules(TDlg):
    visible=0
    initlayer=999999
    def OnEscape():qqtEventCloseRules()
    class children:
        class title(QQTEventLabel):caption='赛事规则'
        class message(QQTEventLabel):pass
QQTEventRules.children.close=qqtEventButton((321,30,22,22),'',qqtEventCloseRules,'close')
QQTEventRules.children.back=qqtEventButton((190,278,137,28),'确定',qqtEventCloseRules)
UI.children.qqtEventRules=QQTEventRules

def qqtEventApplyClassicSkin():
    # Native controls approved on 2026-10-26. No record, replay or gameplay changes.
    global qqtEventMapSlots
    qqtEventMapSlots=6
    QQTEventPanel.rect=(36,42,728,550)
    QQTEventPanel.bkimage='object/ui/task/qqt_events_panel.img'
    c=QQTEventPanel.children
    body=(45,61,72,255);muted=(90,104,113,255);value=(126,73,12,255)
    def label(rect,text,color=body):
        class Label(QQTEventLabel):pass
        Label.rect,Label.caption,Label.drawcolor=rect,text,color
        return Label
    def button(widget,rect,gold=0):
        widget.rect=rect
        kind='white'
        if gold:kind='gold'
        widget.bkimage='object/ui/task/qqt_ui_%s_%d_%d.img'%(kind,rect[2],rect[3])
        widget.framescheme=[(0,0,0,0,1,1,1,1)]
        widget.drawcolor=(22,44,62,255)
        widget.textsize=12
    def close(widget,rect):
        widget.rect=rect;widget.bkimage='object/ui/common/btn_cross.img'
        widget.framescheme=[(0,0,2,2,3,3,1,1)]
    for name in ('subtitle','modeIcon','listTitle'):
        getattr(c,name).visible=0
    rectangles={
        'title':(26,17,630,14),'mapTitle':(28,311,168,14),
        'personal':(229,102,468,14),'recordValue':(229,127,348,14),
        'recordMeta':(229,155,468,14),'dailyHeading':(28,396,166,14),
        'today':(28,416,166,60),'rules':(28,134,166,72),
        'status':(19,534,690,14),'selection':(229,469,468,14),'pending':(229,469,468,14),
        'page':(299,428,56,14),'damageMap':(28,134,166,200),
        'stateIcon':(432,270,64,64),'stateText':(230,350,468,40),
        'colRank':(230,233,28,14),'colPlayer':(268,233,98,14),'colMap':(374,233,48,14),
        'colScore':(432,233,120,14),'colDate':(558,233,72,14),'colVideo':(639,233,59,14)}
    for name,rect in rectangles.items():
        w=getattr(c,name);w.rect=rect;w.textsize=12;w.drawcolor=body
    c.title.caption='赛事 · 挑战全服纪录';c.title.drawcolor=(255,255,255,255)
    c.recordValue.drawcolor=value
    for name in ('recordMeta','mapTitle','status','page','selection','pending'):
        getattr(c,name).drawcolor=muted
    c.status.visible=1
    c.status.caption='个人最佳自动保留；发布成绩仅更新今日榜。'
    c.mapHeading=label((28,102,166,14),'挑战地图')
    c.mapPage=label((91,348,40,14),'',muted);c.mapPage.textstyle=dt_center
    c.rowHint=label((481,428,216,14),'点击一行选择玩家',muted)
    c.rulesButton=qqtEventButton((144,450,50,25),'规则',qqtEventOpenRules)
    close(c.close,(691,12,22,22))
    controls={'refresh':(642,199,56,25),'start':(18,492,186,32),
        'mapsPrev':(26,342,64,24),'mapsNext':(132,342,64,24),
        'rowsPrev':(228,422,65,23),'rowsNext':(363,422,65,23),
        'myBestReplay':(592,121,106,28),'replay':(228,491,142,28),
        'publish':(383,491,142,28),'playerHistory':(538,491,160,28),'rulesButton':(144,450,50,25)}
    c.playerHistory.caption='查看玩家记录'
    for name,rect in controls.items():button(getattr(c,name),rect,name=='start')
    for i,name in enumerate(('speedrun','damage','lowtier','ranked')):
        button(getattr(c,name),(18+175*i,50,165,28))
    for i,name in enumerate(('board','best','history')):
        button(getattr(c,name),(228+91*i,199,84,25))
    for i in range(qqtEventMapSlots):
        def choose(index=i):qqtEventChooseMap(index)
        w=qqtEventButton((26,127+29*i,170,26),'',choose)
        w.bkimage='object/ui/task/qqt_events_map.img';w.drawcolor=body
        setattr(c,'map'+str(i),w)
    columns={'rank':(5,2,28,14),'medal':(5,0,22,17),'player':(43,2,98,14),
        'map':(149,2,48,14),'score':(207,2,120,14),'date':(333,2,72,14),'video':(414,2,59,14)}
    for i in range(10):
        row=getattr(c,'row'+str(i));row.rect=(225,248+17*i,478,17)
        row.bkimage='object/ui/task/qqt_events_row.img'
        for name,rect in columns.items():
            w=getattr(row.children,name);w.rect=rect;w.textsize=12;w.drawcolor=body
        row.children.medal.bkimage='';row.children.medal.visible=0
        if i<3:row.children.rank.drawcolor=value
    for dialog in (QQTEventFinish,QQTEventRecordDetail,QQTEventRules):
        dialog.rect=(216,154,368,326);dialog.bkimage='object/ui/task/qqt_rules_dialog.img'
        dialog.darkBG=1
        dialog.children.title.rect=(40,37,270,14);dialog.children.title.textsize=12
        close(dialog.children.close,(321,30,22,22))
    f=QQTEventFinish.children
    button(f.keep,(34,278,137,28));button(f.publish,(190,278,137,28),1)
    f.keep.caption='保留今日成绩'
    f.saveNote.rect=(40,235,288,14);f.saveNote.visible=1;f.saveNote.textsize=12;f.saveNote.drawcolor=muted
    f.saveNote.caption='个人最佳自动保留，发布仅更新今日榜。'
    detail=QQTEventRecordDetail.children
    detail.score.rect=(40,79,280,14);detail.score.textsize=12;detail.score.drawcolor=value
    detail.note.rect=(40,235,288,14);detail.note.textsize=12;detail.note.drawcolor=muted
    detail.note.caption='个人纪录独立保存；正式名次另行核验。'
    button(detail.back,(34,278,137,28));button(detail.replay,(190,278,137,28),1)
    confirm=QQTEventRules.children.back
    confirm.rect=(286,277,44,32);confirm.caption=''
    confirm.bkimage='object/ui/common/btn_confirm.img'
    confirm.framescheme=[(0,0,2,2,3,3,1,1)]
    # A native label per baseline avoids retail multiline overlap at 1.5x.
    groups=((c,'rules',28,134,166,18,'UI.qqtEvents.'),
        (c,'today',28,416,166,17,'UI.qqtEvents.'),
        (c,'stateText',230,350,468,18,'UI.qqtEvents.'),
        (c,'damageMap',28,134,166,28,'UI.qqtEvents.'),
        (f,'message',40,79,280,18,'UI.qqtEventFinish.'),
        (detail,'message',40,108,280,18,'UI.qqtEventRecordDetail.'),
        (QQTEventRules.children,'message',40,79,280,16,'UI.qqtEventRules.'))
    for parent,name,x,y,width,stride,prefix in groups:
        original=getattr(parent,name);original.visible=0;original.drawcolor=body
        original.rect=(x,y,width,14)
        for i in range(qqtEventLineCounts[prefix+name]):
            w=label((x,y+i*stride,width,14),'');w.visible=0
            w.textstyle=getattr(original,'textstyle',0)
            # Today footer shares its final row with the rules button.
            if prefix=='UI.qqtEvents.' and name=='today' and i==2:w.rect=(28,456,110,14)
            setattr(parent,name+'Line'+str(i),w)

qqtEventApplyClassicSkin()

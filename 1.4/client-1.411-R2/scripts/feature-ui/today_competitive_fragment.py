# coding: utf-8
# Room/main have separate Python namespaces. Only the native server-notice
# queue calls this receiver; public chat must never set the featured mode.
import time as qqtCompetitiveTodayTime
try:
    import __builtin__ as qqtCompetitiveTodayBuiltins
except ImportError:
    import builtins as qqtCompetitiveTodayBuiltins

qqtCompetitiveTodayPath = 'UI.room.qqtTodayCompetitive'
qqtCompetitiveTodayNames = {0: '未开启', 1: '普通竞技', 2: '踢泡泡', 3: '抢包子',
                           4: '比武模式', 5: '夺宝', 6: '英雄传说', 7: '机械世界',
                           8: '推箱子', 13: '坦克'}
if not hasattr(qqtCompetitiveTodayBuiltins, 'qqtCompetitiveTodayState'):
    qqtCompetitiveTodayBuiltins.qqtCompetitiveTodayState = {
        'serial': 0, 'pending': 0, 'context': None, 'mode': None,
        'expires': 0, 'retry': 0, 'sent': 0, 'caption': '', 'unsupported': 0}
qqtCompetitiveTodayState = qqtCompetitiveTodayBuiltins.qqtCompetitiveTodayState

def qqtTodayCompetitiveContext():
    return (long(GetLocalUin()), long(qqtRoomCurrentID))

def qqtReceiveTodayCompetitive(message):
    prefix = 'QQT_COMPETITIVE_TODAY|'
    if not message.startswith(prefix):
        return 0
    fields = message[len(prefix):].split('|')
    if len(fields) != 5:
        return 1
    for field in fields:
        if not field or len(field) > 10 or field.strip('0123456789'):
            return 1
    request, account, room, mode, lifetime = map(long, fields)
    state = qqtCompetitiveTodayState
    context = qqtTodayCompetitiveContext()
    if (GameType not in (0, 1, 3) or state['context'] != context or
            (account, room) != context or account < 1 or account > long('4294967295') or
            room < 1 or room > 65535 or request < 1 or request > long('4294967295') or
            request != state['pending'] or mode not in qqtCompetitiveTodayNames or
            lifetime < 1 or lifetime > 30):
        return 1
    # Do not revive an expired request after a long disconnect.
    now = qqtCompetitiveTodayTime.time()
    if now < state['sent'] or now - state['sent'] > 15:
        return 1
    state['mode'], state['pending'] = mode, 0
    state['expires'], state['retry'] = now + lifetime, now + lifetime
    return 1

qqtCompetitiveTodayBuiltins.qqtReceiveTodayCompetitive = qqtReceiveTodayCompetitive

def qqtUpdateTodayCompetitiveRoom():
    state = qqtCompetitiveTodayState
    enabled = GameType in (0, 1, 3)
    Win_ShowWidget(qqtCompetitiveTodayPath, enabled)
    context = None
    if enabled:
        context = qqtTodayCompetitiveContext()
    if state['context'] != context:
        state['context'] = context
        state['mode'], state['pending'], state['retry'] = None, 0, 0
        state['caption'], state['unsupported'] = '', 0
    if not enabled:
        return
    if context[0] < 1 or context[1] < 1:
        return
    drain = getattr(qqtCompetitiveTodayBuiltins, 'qqtDrainAdventureNotices', None)
    if drain:
        drain()
    now = qqtCompetitiveTodayTime.time()
    if now < state['sent']:
        state['mode'], state['pending'], state['retry'] = None, 0, 0
    if state['mode'] is not None and now >= state['expires']:
        state['mode'] = None
    if now >= state['retry']:
        native = globals().get('qqtNativeFeatures')
        ready = native is not None and hasattr(native, 'today_competitive_ready')
        state['unsupported'] = 1
        state['retry'] = now + 15
        if ready and native.today_competitive_ready():
            state['unsupported'] = 0
            state['serial'] = state['serial'] % long('4294967295') + 1
            state['pending'], state['sent'] = state['serial'], now
            qqtSendFeatureCommand(1, '/qqt today-competitive sync %d' % state['pending'])
    if state['mode'] is not None:
        mode = state['mode']
        caption = '今日：%s' % qqtCompetitiveTodayNames[mode]
        if mode:
            caption += ' 经验×2'
    elif state['unsupported']:
        caption = '今日模式：请更新'
    elif state['pending'] and now - state['sent'] < 5:
        caption = '今日模式：读取中…'
    else:
        caption = '今日模式：连接重试中'
    if caption != state['caption']:
        state['caption'] = caption
        Win_SetText(qqtCompetitiveTodayPath, caption)

class QQTTodayCompetitiveLabel(TLabel):
    rect = (635, 52, 155, 20)
    caption = '今日模式：读取中…'
    textsize = 12
    textEdgeType = -1
    drawcolor = (255, 235, 145, 255)
    textstyle = dt_center | dt_vcenter
    visible = 0
    initlayer = 20001

UI_children_room.children.qqtTodayCompetitive = QQTTodayCompetitiveLabel

# Preserve the existing room watcher and adventure daily-map display. Guard
# against wrapping twice when a locally amended PYC is prepared again.
if 'qqtTodayCompetitivePreviousUpdate' not in globals():
    qqtTodayCompetitivePreviousUpdate = qqtUpdateTodayAdventureRoom
def qqtUpdateTodayAdventureRoom():
    qqtTodayCompetitivePreviousUpdate()
    qqtUpdateTodayCompetitiveRoom()

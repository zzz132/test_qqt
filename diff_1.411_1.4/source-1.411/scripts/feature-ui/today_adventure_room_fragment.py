# coding: utf-8
# Shared state lives in __builtin__ because native room/main namespaces differ.
import time as qqtTodayRoomTime
try:
    import __builtin__ as qqtTodayRoomBuiltins
except ImportError:
    import builtins as qqtTodayRoomBuiltins

qqtTodayRoomPath = 'UI.room.qqtTodayAdventure'

def qqtUpdateTodayAdventureRoom():
    enabled = GameType == 2
    Win_ShowWidget(qqtTodayRoomPath, enabled)
    if not enabled:
        return
    state = getattr(qqtTodayRoomBuiltins, 'qqtTodayAdventureState', None)
    if state is None:
        return
    context = (int(GetLocalUin()), qqtRoomCurrentID)
    if state['context'] != context:
        state['context'] = context
        state['record'], state['pending'], state['retry'], state['caption'] = None, 0, 0, ''
    drain = getattr(qqtTodayRoomBuiltins, 'qqtDrainAdventureNotices', None)
    if drain:
        drain()
    now = qqtTodayRoomTime.time()
    if state['record'] is not None and now >= state['expires']:
        state['record'] = None
    caption = '今日地图：正在读取…'
    if state['record'] is not None:
        names = {12: '永冬之巅', 6: '迷之沙漠', 3: '机械王国',
                 2: '魔法王国2', 4: '黑龙王国', 13: '迷失森林'}
        caption = '今日地图：%s' % names[state['record'][1]]
    elif now >= state['retry']:
        native = globals().get('qqtNativeFeatures')
        ready = native is not None and hasattr(native, 'today_adventure_ready')
        if ready and native.today_adventure_ready():
            state['serial'] = state['serial'] % long('4294967295') + 1
            state['pending'] = state['serial']
            state['retry'] = now + 15
            qqtSendFeatureCommand(1, '/qqt today-adventure sync %d' % state['pending'])
        else:
            caption = '今日地图：请更新客户端'
    if caption != state['caption']:
        state['caption'] = caption
        Win_SetText(qqtTodayRoomPath, caption)

class QQTTodayAdventureLabel(TLabel):
    rect = (635, 52, 155, 20)
    caption = '今日地图：正在读取…'
    textsize = 12
    textEdgeType = -1
    drawcolor = (255, 235, 145, 255)
    textstyle = dt_center | dt_vcenter
    visible = 0
    initlayer = 20001

UI_children_room.children.qqtTodayAdventure = QQTTodayAdventureLabel

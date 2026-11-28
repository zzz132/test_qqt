# coding: utf-8
# Lobby-only readout. Original map name, thumbnail, room controls and wire
# ROOM_INFO remain unchanged. Only the authenticated native queue calls receive.
import time as qqtRoomPreviewTime
import __builtin__ as qqtRoomPreviewBuiltins
try:
    import qqtfeatures as qqtRoomPreviewNative
except ImportError:
    qqtRoomPreviewNative = None

qqtRoomPreviewState = {'serial': 0, 'context': None, 'dirty': 0,
    'sent': 0, 'next': 0, 'values': {}, 'pending': 0, 'unsupported': 0,
    'captions': {}, 'shown': {}}

def qqtRoomPreviewContext():
    if Win_GetCurScreen() != 'selRoom' or GameType != 2:
        return None
    account = long(GetLocalUin())
    if account <= 0:
        return None
    cards = []
    for slot in range(min(8, myGetRoomCnt())):
        info = GetRoomInfo(slot, GameType)
        if info.iRoomFlag and info.shRoomLogicalID > 0:
            cards.append((slot, int(info.shRoomLogicalID), int(info.m_nMapID)))
    return (account, GameType, tuple(cards))

def qqtReceiveRoomPreview(message):
    if not message.startswith('QQT_ROOM_PREVIEW|'):
        return 0
    fields = message.split('|')
    if len(fields) != 9:
        return 1
    for field in fields[1:]:
        if not field.isdigit() or len(field) > 20:
            return 1
    request, account, section, room, mapID, level, revision, gameType = map(long, fields[1:])
    state = qqtRoomPreviewState
    context = qqtRoomPreviewContext()
    if not context or context != state['context'] or account != context[0] or request != state['serial']:
        return 1
    if not 0 < section <= 65535 or not 0 < room <= 65535 or not 0 <= level <= 9:
        return 1
    if not 0 <= mapID <= long('4294967295') or not 0 <= revision <= long('18446744073709551615'):
        return 1
    expected = [row[2] for row in context[2] if row[1] == room]
    if not expected:
        return 1
    if gameType == 255 and mapID == 0:
        state['values'].pop(room, None)
        return 1
    if gameType != 2 or mapID != expected[0] or revision == 0:
        return 1
    previous = state['values'].get(room)
    if previous and revision <= previous[0]:
        return 1
    state['values'][room] = (revision, level)
    state['pending'] = 0
    return 1

qqtRoomPreviewBuiltins.qqtReceiveRoomPreview = qqtReceiveRoomPreview

def qqtRoomPreviewPaint():
    # Difficulty is retired. Never show even a legacy server's cached level.
    state = qqtRoomPreviewState
    for slot in range(8):
        path = 'UI.selRoom.qqtDifficulty' + str(slot + 1)
        if state['shown'].get(slot) != 0:
            Win_ShowWidget(path, 0)
            state['shown'][slot] = 0
        if state['captions'].get(slot) != '':
            Win_SetText(path, '')
            state['captions'][slot] = ''

def qqtRoomPreviewTick():
    # Keep the existing callback binding; no retired difficulty query is sent.
    qqtRoomPreviewPaint()

def qqtRoomPreviewLabel(card):
    x, y = card.rect[0] + 9, card.rect[1] + 64
    class Difficulty(TLabel):
        rect = (x, y, 48, 12)
        caption = ''
        textsize = 10
        drawcolor = (255, 235, 145, 255)
        visible = 0
        initlayer = 9000
        style = 32768 | 2097152
    return Difficulty

for qqtPreviewSlot in range(8):
    qqtPreviewCard = getattr(UI_children_selRoom.children, 'room' + str(qqtPreviewSlot + 1))
    setattr(UI_children_selRoom.children, 'qqtDifficulty' + str(qqtPreviewSlot + 1), qqtRoomPreviewLabel(qqtPreviewCard))

class QQTRoomPreviewWatcher(TLabel):
    rect = (0, 0, 1, 1)
    caption = ''
    OnDraw = qqtRoomPreviewTick
UI_children_selRoom.children.qqtRoomPreviewWatcher = QQTRoomPreviewWatcher

if 'qqtRoomPreviewOriginalUpdate' not in globals():
    qqtRoomPreviewOriginalUpdate = updateRoom
    qqtRoomPreviewOriginalInit = UI_children_selRoom.__dict__['OnInit']
    qqtRoomPreviewOriginalDenit = UI_children_selRoom.__dict__.get('OnDenit')

def qqtRoomPreviewUpdateRoom():
    qqtRoomPreviewOriginalUpdate()
    qqtRoomPreviewState['dirty'] = 1
updateRoom = qqtRoomPreviewUpdateRoom

def qqtRoomPreviewInit():
    qqtRoomPreviewState['context'], qqtRoomPreviewState['values'] = None, {}
    qqtRoomPreviewState['captions'], qqtRoomPreviewState['shown'] = {}, {}
    qqtRoomPreviewState['next'] = 0
    qqtRoomPreviewOriginalInit()
    qqtRoomPreviewState['dirty'] = 1

def qqtRoomPreviewDenit():
    qqtRoomPreviewState['context'], qqtRoomPreviewState['values'] = None, {}
    if qqtRoomPreviewOriginalDenit:
        qqtRoomPreviewOriginalDenit()
UI_children_selRoom.OnInit = qqtRoomPreviewInit
UI_children_selRoom.OnDenit = qqtRoomPreviewDenit

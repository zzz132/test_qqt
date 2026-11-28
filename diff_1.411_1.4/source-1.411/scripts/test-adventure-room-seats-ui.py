"""Retail room-callback mock for adventure seats 5..8 and the new-room map.

Scope: exact feature payload fragment, local logic only. These checks prove the
native delegate is called with the retail ABI (zero-based seat, action 0) and
that painting follows GetSeatInfo. The old cloud AA7A reply is verified by Root
against the real Client.exe; this file is not server acceptance evidence.

The previous version of this test asserted that seats 5..8 were painted closed
after OnInit. That matched a pure local paint and no uplink at all; the checks
below require a real UserClickSeatInRoom call and a stop icon only when the
native seat state is chr(1).
"""
from pathlib import Path

source = Path(__file__).with_name('feature-ui').joinpath('uiRoom.py').read_text(encoding='utf-8')
part = source[source.index('def qqtCanRoomKick('):source.index('\ndef qqtKickoutClick(this):')]
room_id_source = source[source.index('def qqtRoomID(value):'):source.index('\ndef qqtSendRoomOption(command):')]


class Holder(object):
    pass


room = Holder()
screen = ['room']
seat_status = [0] * 8
seat_uins = [0] * 8
logs = []
images = {}
map_log = []
event_globals = {'qqtEventPreparing': None, 'qqtEventAutoStart': 0,
                 'qqtEventRun': '', 'qqtEventExpectBegin': 0}
exec("def main_oninit():\n    pass\n", event_globals)
ui = Holder()
ui.OnInit = event_globals['main_oninit']


def native_click(seat, action):
    logs.append(('click', seat, action))
    return 'native'


def native_kick(seat):
    logs.append(('kick', seat))


def native_seat(seat):
    logs.append(('seat', seat))


def native_notify_map(map_id):
    logs.append(('notify-map', map_id))


def native_room_id(value):
    logs.append(('room-id', value))


def native_create_ok():
    logs.append(('create',))


def native_init():
    logs.append(('init',))


def native_map_select(map_id, continue_id):
    map_log.append(('native', map_id, continue_id))


def wrapped_map_select(map_id, continue_id):
    map_log.append(('wrapped', map_id, continue_id))
    return native_map_select(map_id, continue_id)


def get_seat_info(seat):
    return type('Seat', (), {'seatStatus': chr(seat_status[seat])})()


room.OnInit = native_init
ns = {
    'UI': ui, 'UI_children_room': room,
    'ShowKickoutDlg': native_kick, 'UserClickSeatInRoom': native_click,
    'ui_NotifyRoomSeatChange': native_seat, 'ui_NotifyMapChange': native_notify_map,
    'ui_createRoomOK': native_create_ok,
    'Win_GetCurScreen': lambda: screen[0],
    'Win_SetImg': lambda path, image: images.__setitem__(path, image),
    'Win_IsVisible': lambda path: False, 'Win_EnableWidget': lambda *args: None,
    'Win_ShowWidget': lambda *args: None,
    'getUinbySeatID': lambda seat: seat_uins[seat], 'GetSeatInfo': get_seat_info,
    'fetch_PlayerIdentityByUin': lambda value: 0,
    'uin': 1, 'isMaster': False, 'GameType': 2, 'continueId': 0,
    'UserSelMapInRoom': wrapped_map_select,
    'qqtOriginalUserSelMapInRoom': native_map_select,
    'qqtOriginalRoomID': native_room_id, 'qqtInstallRoomStateHooks': lambda: 0,
    'qqtRandomTeams': 0, 'qqtRandomMap': '关闭', 'qqtRoomCurrentID': 0,
    'qqtRoomQueried': 0, 'qqtRoomLastCommand': '', 'qqtRoomStatus': '',
}
exec(compile(part, 'uiRoom-adventure-fragment', 'exec'), ns)
exec(compile(room_id_source, 'uiRoom-roomid-fragment', 'exec'), ns)

state = ns['qqtAdventureRoomState']
seat_cb = ns['ui_NotifyRoomSeatChange']
map_cb = ns['ui_NotifyMapChange']
create_ok = ns['ui_createRoomOK']
room_id = ns['qqtRoomID']
init = room.OnInit


def fresh(screen_name='room', game_type=2, master=True, continue_id=0):
    screen[0] = screen_name
    ns['GameType'] = game_type
    ns['isMaster'] = master
    ns['continueId'] = continue_id
    for index in range(8):
        seat_status[index] = 0
        seat_uins[index] = 0
    del logs[:]
    del map_log[:]
    images.clear()
    state.update({'sent': {}, 'busy': 0, 'entry': 0, 'mapIntent': 0,
                  'mapEntry': -1, 'submitted': 0, 'wasRoom': 0})
    event_globals['qqtEventPreparing'] = None
    event_globals['qqtEventAutoStart'] = 0
    event_globals['qqtEventRun'] = ''
    event_globals['qqtEventExpectBegin'] = 0


def clicks():
    return [entry for entry in logs if entry[0] == 'click']


def stop_icon(ui_seat):
    return images.get('UI.room.player%d.stop' % ui_seat, None)


# 1. Owner opening an adventure room writes a real lock for every open seat.
fresh()
init()
assert clicks() == [('click', 4, 0), ('click', 5, 0), ('click', 6, 0), ('click', 7, 0)]
# The old payload painted all four closed without sending. Now the open server
# state paints open until the server confirms the lock.
for ui_seat in range(5, 9):
    assert stop_icon(ui_seat) == ''

# 2. A duplicate server notification while the request is unanswered retries
# once, then stops; it can never toggle a confirmed lock.
seat_cb(5)
assert clicks() == [('click', 4, 0), ('click', 5, 0), ('click', 6, 0),
                    ('click', 7, 0), ('click', 5, 0)]
seat_cb(5)
assert len(clicks()) == 5

# 3. Server confirms locks: stop icons come from seat state, no further packets.
for seat in range(4, 8):
    seat_status[seat] = 1
    seat_cb(seat)
for ui_seat in range(5, 9):
    assert stop_icon(ui_seat).endswith('img_roomStop.img')
assert len(clicks()) == 5
ns['UserClickSeatInRoom'](5, 0)
assert len(clicks()) == 5

# 4. Occupied then freed seat is locked once again; confirmed lock is never
# toggled by a stale painting refresh.
seat_status[5] = 2
seat_cb(5)
assert stop_icon(6) == ''
seat_status[5] = 0
seat_cb(5)
assert clicks()[-1] == ('click', 5, 0)
before = len(clicks())
init()
map_cb(1601)
assert len(clicks()) == before

# 5. Only the master inside an adventure room sends locks.
fresh(master=False)
init()
ns['UserClickSeatInRoom'](4, 0)
assert not clicks()
fresh(game_type=0)
init()
assert not clicks()
assert ns['UserClickSeatInRoom'](4, 0) == 'native'
fresh(screen_name='selRoom')
init()
assert not clicks()

# 6. Right click and the retained kick path are unchanged outside 5..8.
fresh()
init()
assert ns['UserClickSeatInRoom'](6, 1) == 'native'
assert ('click', 6, 1) in logs
assert ns['qqtRoomSeatClick'](6, 1) == 'native'
ns['isMaster'] = True
seat_uins[1] = 8
ns['UserClickSeatInRoom'](1, 0)
assert ('kick', 1) in logs
ns['qqtShowKickoutDlg'](2)
assert logs[-1] == ('kick', 2)

# 7. New adventure room asks for the real default map exactly once, through the
# unwrapped native selector, and later events do not override it.
fresh()
create_ok()
assert map_log == [('native', 1601, 0)]
assert state['submitted'] == 1
init()
room_id(7001)
map_cb(1601)
ns['UserClickSeatInRoom'](5, 0)
assert map_log == [('native', 1601, 0)]
# A later manual selection is the player's own native request; the feature
# must not answer it with another 1601.
ns['UserSelMapInRoom'](1607, 0)
assert map_log[-2:] == [('wrapped', 1607, 0), ('native', 1607, 0)]
init()
assert map_log.count(('native', 1601, 0)) == 1

# 8. Callback order variants and creation from the lobby submit one map.
for order in ('create-first', 'init-first', 'roomid-first', 'lobby-first'):
    fresh()
    if order == 'lobby-first':
        screen[0] = 'selRoom'
        create_ok()
        assert map_log == []
        screen[0] = 'room'
        init()
        room_id(8001)
    elif order == 'create-first':
        create_ok()
        init()
        room_id(8001)
    elif order == 'init-first':
        init()
        create_ok()
        room_id(8001)
    else:
        room_id(8001)
        init()
        create_ok()
    assert map_log == [('native', 1601, 0)], (order, map_log)

# 9. Continuation and event preselection own the map and clear the intent so a
# later callback cannot force the default map.
fresh(continue_id=3)
create_ok()
init()
assert map_log == [] and state['mapIntent'] == 0
ns['continueId'] = 0
init()
map_cb(1601)
assert map_log == []
fresh()
event_globals['qqtEventPreparing'] = ('speedrun', 1607)
create_ok()
init()
assert map_log == [] and state['mapIntent'] == 0
event_globals['qqtEventPreparing'] = None
init()
assert map_log == []

# 10. Same room ID recreated after leaving is a new creation: map and locks are
# issued again, not suppressed by the previous ID.
fresh()
room_id(4242)
create_ok()
init()
first_map = list(map_log)
first_locks = len(clicks())
assert first_map == [('native', 1601, 0)] and first_locks == 4
screen[0] = 'selRoom'
create_ok()
assert clicks() == [] or len(clicks()) == first_locks
screen[0] = 'room'
room_id(4242)
init()
assert map_log == [('native', 1601, 0), ('native', 1601, 0)]
assert len(clicks()) == first_locks + 4

# 11. Repeat exec keeps the installed wrappers and the in-flight bookkeeping.
click_wrapper = ns['UserClickSeatInRoom']
seat_wrapper = ns['ui_NotifyRoomSeatChange']
create_wrapper = ns['ui_createRoomOK']
exec(compile(part, 'uiRoom-adventure-fragment', 'exec'), ns)
exec(compile(room_id_source, 'uiRoom-roomid-fragment', 'exec'), ns)
assert ns['UserClickSeatInRoom'] is click_wrapper
assert ns['ui_NotifyRoomSeatChange'] is seat_wrapper
assert ns['ui_createRoomOK'] is create_wrapper
assert room.OnInit is init
fresh()
init()
assert len(clicks()) == 4
assert ns['qqtRoomSeatClick'](6, 0) is None
assert len(clicks()) == 4

print('PASS: adventure owner locks seats 5..8 through the native delegate, paints only real seat state, asks for map 1601/0 once per creation, preserves manual/event/continue choices, and survives repeat exec')

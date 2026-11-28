# coding: utf-8
# The authenticated native queue is the only source of daily route state.
import time as qqtTodayTime
try:
    import __builtin__ as qqtTodayBuiltins
except ImportError:
    import builtins as qqtTodayBuiltins

if not hasattr(qqtTodayBuiltins, 'qqtTodayAdventureState'):
    qqtTodayBuiltins.qqtTodayAdventureState = {
        'serial': 0, 'pending': 0, 'record': None, 'expires': 0,
        'retry': 0, 'context': None, 'caption': ''}
qqtTodayState = qqtTodayBuiltins.qqtTodayAdventureState
qqtTodayPrefix = 'QQT_ADVENTURE_TODAY|'
qqtTodayRouteNames = {12: '永冬之巅', 6: '迷之沙漠', 3: '机械王国',
                      2: '魔法王国2', 4: '黑龙王国', 13: '迷失森林'}

def qqtReceiveTodayAdventure(name, source, message):
    if name != '系统' or source != 0 or not message.startswith(qqtTodayPrefix):
        return 0
    parts = message[len(qqtTodayPrefix):].split('|')
    if len(parts) != 5:
        return 1
    for part in parts:
        if not part or not part.isdigit() or len(part) > 10:
            return 1
    request, day, route, serverNow, reset = map(long, parts)
    if (request != qqtTodayState['pending'] or request == 0 or
            len(parts[1]) != 8 or day < 20200101 or day > 20991231 or
            route not in qqtTodayRouteNames or serverNow > long('4294967295') or
            reset > long('4294967295') or reset <= serverNow or reset - serverNow > 86400):
        return 1
    qqtTodayState['record'] = (day, route)
    # Relative server time works even when the player's timezone/clock differs.
    qqtTodayState['expires'] = qqtTodayTime.time() + reset - serverNow
    qqtTodayState['pending'] = 0
    qqtTodayState['retry'] = 0
    return 1

qqtTodayBuiltins.qqtReceiveTodayAdventure = qqtReceiveTodayAdventure

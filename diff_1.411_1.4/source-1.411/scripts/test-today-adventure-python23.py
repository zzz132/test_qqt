"""Execute the daily-map feature in the retail Python 2.3 interpreter."""
import argparse
import importlib.util
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

FIXTURE = r'''
class Node: pass
class TLabel: pass
UI_children_room = Node()
UI_children_room.children = Node()
dt_center, dt_vcenter = 1, 2
GameType, qqtRoomCurrentID = 2, 7
calls, captions, visibility, messages = [], {}, {}, []
def GetLocalUin(): return 1000001
def RoomChat(target, command): calls.append(command)
def Win_SetText(path, caption): captions[path] = caption
def Win_ShowWidget(path, shown): visibility[path] = shown
class Native:
    def today_adventure_ready(this): return 1
qqtNativeFeatures = Native()
'''

CHECKS = r'''
class Clock:
    now = 42
    def time(this): return this.now
clock = Clock()
qqtTodayTime = clock
qqtTodayRoomTime = clock
def drain():
    while messages: qqtReceiveTodayAdventure('%s', 0, messages.pop(0))
qqtTodayRoomBuiltins.qqtDrainAdventureNotices = drain
path = 'UI.room.qqtTodayAdventure'
qqtUpdateTodayAdventureRoom()
assert calls == ['/qqt today-adventure sync 1']
assert visibility[path]
assert qqtReceiveTodayAdventure('%s', 123, 'QQT_ADVENTURE_TODAY|1|20261004|3|1800000000|1800000001') == 0
assert qqtTodayState['record'] is None
messages.append('QQT_ADVENTURE_TODAY|1|20261004|3|1800000000|1800000001')
qqtUpdateTodayAdventureRoom()
assert captions[path] == '%s'
for unused in range(100): qqtUpdateTodayAdventureRoom()
assert len(calls) == 1
clock.now = 43
qqtUpdateTodayAdventureRoom()
assert len(calls) == 2 and qqtTodayState['record'] is None
messages.append('QQT_ADVENTURE_TODAY|2|20261005|12|1800000001|1800086400')
qqtUpdateTodayAdventureRoom()
assert captions[path] == '%s'
GameType = 1
qqtUpdateTodayAdventureRoom()
assert not visibility[path] and len(calls) == 2
assert UI_children_room.children.qqtTodayAdventure.rect == (525,478,265,20)
print 'PASS: original Python 2.3 daily map, source guard, server-day rollover, and competitive visibility.'
'''


def escaped(text):
    return ''.join(chr(byte) if byte < 128 else '\\x%02x' % byte for byte in text.encode('gbk'))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client', type=Path)
    parser.add_argument('--script-output', type=Path)
    args = parser.parse_args()
    spec = importlib.util.spec_from_file_location('forest', ROOT / 'scripts/install-lost-forest.py')
    installer = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(installer)
    source = FIXTURE
    for name in ('today_adventure_fragment.py', 'today_adventure_room_fragment.py'):
        source += '\n' + escaped((ROOT / 'scripts/feature-ui' / name).read_text(encoding='utf-8').replace('coding: utf-8', 'coding: ascii'))
    system = escaped('系统')
    source += '\n' + CHECKS % (system, system, escaped('今日地图：机械王国（勇气×2）'), escaped('今日地图：永冬之巅（勇气×2）'))
    if args.script_output:
        args.script_output.write_text(source, encoding='ascii', newline='\n')
    installer.run_python23(args.client.resolve(), source)


if __name__ == '__main__':
    main()

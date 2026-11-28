"""Exercise the actual lobby fragment, event refresh and private-queue routing."""
import argparse
import ast
import builtins
from pathlib import Path
import sys
import unittest

ROOT = Path(__file__).resolve().parents[1]
FRAGMENT = ROOT / 'scripts/feature-ui/room_preview_fragment.py'

# Kept compatible with the retail Python 2.3 interpreter as well as Python 3.
FIXTURE = '''
class Node: pass
class TLabel: pass
class Clock:
    now = 100
    def time(self): return self.now
class Native:
    capable = 1
    def room_preview_ready(self): return self.capable
clock, native = Clock(), Native()
qqtRoomPreviewNative = native
UI_children_selRoom = Node()
UI_children_selRoom.children = Node()
sent, texts, shown, original = [], {}, {}, []
GameType, account, screen = 2, 1000001, 'selRoom'
cards = []
for slot in range(8):
    card = Node()
    card.rect = (27 + (slot % 2) * 196, 101 + (slot // 2) * 112, 181, 111)
    setattr(UI_children_selRoom.children, 'room' + str(slot + 1), card)
    info = Node()
    info.iRoomFlag, info.shRoomLogicalID, info.m_nMapID = 1, slot + 1, 1623 + slot
    cards.append(info)
def Win_GetCurScreen(): return screen
def GetLocalUin(): return account
def myGetRoomCnt(): return len(cards)
def GetRoomInfo(slot, gameType): return cards[slot]
def Win_SetText(path, text): texts[path] = text
def Win_ShowWidget(path, visible): shown[path] = visible
def qqtSendFeatureCommand(target, text, expected): sent.append((target, text, expected))
def updateRoom(): original.append('update')
def init(): original.append('init')
def denit(): original.append('denit')
UI_children_selRoom.OnInit, UI_children_selRoom.OnDenit = init, denit
'''

CHECKS = '''
qqtRoomPreviewTime, qqtRoomPreviewNative = clock, native
def reply(room, level, revision, request=None, player=None, mapID=None, kind=2):
    if request is None: request = qqtRoomPreviewState['serial']
    if player is None: player = account
    if mapID is None: mapID = cards[room-1].m_nMapID
    return qqtReceiveRoomPreview('QQT_ROOM_PREVIEW|%d|%d|1|%d|%d|%d|%d|%d' % (request,player,room,mapID,level,revision,kind))

def test_eight_cards_all_levels_and_no_frame_network():
    qqtRoomPreviewTick()
    assert sent == [(0, '/qqt room-previews sync 1 1,2,3,4,5,6,7,8', 1000001)]
    for level in range(10):
        reply(1, level, level+1)
        qqtRoomPreviewTick()
        expected = ''
        if level: expected = '难度%d级' % level
        assert texts['UI.selRoom.qqtDifficulty1'] == expected
    for room in range(2,9): reply(room, room, 20)
    for unused in range(300): qqtRoomPreviewTick()
    clock.now += 60
    qqtRoomPreviewTick()
    assert len(sent) == 1

def test_push_revisions_and_invalid_records():
    qqtRoomPreviewState['context'] = qqtRoomPreviewContext()
    qqtRoomPreviewState['serial'] = 1
    reply(1, 9, 30)
    for params in ((1,1,29,None,None,None,2),(1,1,31,99,None,None,2),(1,1,31,None,999,None,2),(1,1,31,None,None,999,2),(1,10,31,None,None,None,2),(1,1,31,None,None,None,0)):
        reply(*params)
    assert qqtRoomPreviewState['values'][1] == (30,9)
    for text in ('QQT_ROOM_PREVIEW|', 'QQT_ROOM_PREVIEW|1|2', 'QQT_ROOM_PREVIEW|-1|1000001|1|1|1623|0|2|2', 'QQT_ROOM_PREVIEW|1|1000001|1|1|1623|0|18446744073709551616|2'):
        assert qqtReceiveRoomPreview(text) == 1
    assert qqtReceiveRoomPreview('ordinary chat') == 0
    reply(1, 8, 31)
    assert qqtRoomPreviewState['values'][1] == (31,8)

def test_card_relative_geometry_preserves_native_fields():
    for slot in range(8):
        card = getattr(UI_children_selRoom.children,'room'+str(slot+1))
        label = getattr(UI_children_selRoom.children,'qqtDifficulty'+str(slot+1))
        assert label.rect == (card.rect[0]+9, card.rect[1]+64, 48, 12)
        assert label.rect[1] > card.rect[1]+60 # below the entire map thumbnail
        assert label.rect[1]+label.rect[3] < card.rect[1]+80 # above spectator button
        assert label.rect[0]+label.rect[2] < card.rect[0]+60 # left of player count/VIP
        # Logical coordinates scale with the original card, also at 1.5x.
        assert label.rect[2]*1.5 == 72
    assert len(cards) == 8


def all_hidden():
    for slot in range(8):
        path = 'UI.selRoom.qqtDifficulty' + str(slot+1)
        assert not shown[path] and texts[path] == ''

def test_retired_cached_levels_and_frame_bursts():
    state = qqtRoomPreviewState
    state['context'] = qqtRoomPreviewContext()
    for level in range(10):
        state['values'][1] = (level+1,level)
        state['pending'], state['unsupported'], state['dirty'] = 1,1,1
        qqtRoomPreviewTick();all_hidden()
    for unused in range(300):qqtRoomPreviewTick()
    assert sent == []

def test_lifecycle_and_missing_native_do_not_revive_difficulty():
    global account,GameType,screen
    for event in range(12):
        cards[0].m_nMapID += 1;cards[0].shRoomLogicalID += 1;account += 1
        GameType,native.capable = event%3,event%2
        clock.now += 10;updateRoom();qqtRoomPreviewTick();all_hidden()
    screen = 'room';qqtRoomPreviewTick();all_hidden()
    screen = 'selRoom';UI_children_selRoom.OnDenit();UI_children_selRoom.OnInit()
    assert original[-2:] == ['denit','init']
    qqtRoomPreviewTick();all_hidden();assert sent == []

test_push_revisions_and_invalid_records()
test_card_relative_geometry_preserves_native_fields()
test_retired_cached_levels_and_frame_bursts()
test_lifecycle_and_missing_native_do_not_revive_difficulty()
print('PASS retired lobby difficulty: no queries/cached labels; metadata guards and geometry retained')

'''

class RoomPreviewTests(unittest.TestCase):
    def test_actual_fragment(self):
        sys.modules['__builtin__'] = builtins
        ns = {'long':int}
        exec(FIXTURE,ns)
        exec(FRAGMENT.read_text(encoding='utf-8'),ns)
        exec(CHECKS,ns)

    def test_authenticated_main_queue_routes_to_lobby(self):
        sys.modules['__builtin__'] = builtins
        ns = {'long':int}
        exec(FIXTURE,ns);exec(FRAGMENT.read_text(encoding='utf-8'),ns)
        ns['qqtRoomPreviewNative'],ns['qqtRoomPreviewTime']=ns['native'],ns['clock']
        ns['qqtRoomPreviewTick']()
        ns['qqtRoomPreviewState']['context']=ns['qqtRoomPreviewContext']()
        ns['qqtRoomPreviewState']['serial']=1
        source=(ROOT/'scripts/feature-ui/adventure_progress_fragment.py').read_text(encoding='utf-8')
        nodes=[n for n in ast.parse(source).body if isinstance(n,ast.FunctionDef) and n.name in ('qqtAdvertiseBlastWave','qqtDrainAdventureNotices')]
        queue=['QQT_ROOM_PREVIEW|1|1000001|1|1|1623|9|2|2']
        ns['native'].adventure_notice=lambda:queue.pop(0) if queue else ''
        ns.update(qqtNativeFeatures=ns['native'],qqtAdventureNoticeBuiltins=builtins)
        ns['qqtBlastAdvertised']=0
        exec(compile(ast.Module(body=nodes,type_ignores=[]),'<authenticated main queue>','exec'),ns)
        ns['qqtDrainAdventureNotices']()
        self.assertEqual(ns['qqtRoomPreviewState']['values'][1],(2,9))

def main():
    p=argparse.ArgumentParser();p.add_argument('--prepare-python23',type=Path);p.add_argument('--client',type=Path);p.add_argument('--candidates',type=Path);a=p.parse_args()
    if not a.prepare_python23:
        unittest.main(argv=[__file__]);return
    from importlib.util import spec_from_file_location,module_from_spec
    spec=spec_from_file_location('patch_ui',ROOT/'scripts/patch-python23-feature-ui.py');patch=module_from_spec(spec);spec.loader.exec_module(patch)
    text=FIXTURE+'\n'+FRAGMENT.read_text(encoding='utf-8').replace('coding: utf-8','coding: ascii')+'\n'+CHECKS
    if a.client and a.candidates:
        text+='\nimport marshal\n'
        for name in ('uiRoom','uiMain','uiShop','uiGame','uiSelRoom','uiLogin','uiLogo','uiSelSect'):
            target=a.candidates/(name+'.pyc')
            if not target.exists():target=a.client/'res/uiRes'/(name+'.pyc')
            text+='\ncode=marshal.loads(open(u%s,"rb").read()[8:])\n'%ascii(str(target))
            text+='payloads=[c for c in code.co_consts if isinstance(c,str) and "QQT_FEATURE_UI_V1" in c]\n'
            text+='assert len(payloads)==1\ncompile(payloads[0],"%s","exec")\n'%name
        text+='print("PASS retail Python2.3: eight actual local/candidate PYC feature payloads compile")\n'
    a.prepare_python23.write_text(patch.ascii_gbk_source(text),encoding='ascii',newline='\n')
    print('Prepared isolated retail validation: '+str(a.prepare_python23))

if __name__=='__main__':main()

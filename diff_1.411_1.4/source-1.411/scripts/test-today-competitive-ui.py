"""Exercise the real room fragment and authenticated main-queue dispatch."""
import argparse
import ast
import builtins
import pathlib
import subprocess
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]
FRAGMENT = ROOT / 'scripts/feature-ui/today_competitive_fragment.py'

# Python 2.3-compatible fixture, shared with the retail interpreter run below.
FIXTURE = '''
class Node: pass
class TLabel: pass
class Clock:
    now = 100
    def time(self): return self.now
class Native:
    def today_competitive_ready(self): return 1
clock = Clock()
UI_children_room = Node()
UI_children_room.children = Node()
dt_center, dt_vcenter = 1, 2
GameType, qqtRoomCurrentID, account = 1, 7, 1000001
sent, captions, visible, old_calls = [], {}, {}, []
def GetLocalUin(): return account
def qqtSendFeatureCommand(target, message): sent.append(message)
def Win_SetText(path, text): captions[path] = text
def Win_ShowWidget(path, shown): visible[path] = shown
def qqtUpdateTodayAdventureRoom(): old_calls.append(GameType)
qqtNativeFeatures = Native()
'''

RETAIL_CHECKS = '''
qqtCompetitiveTodayTime = clock
path = 'UI.room.qqtTodayCompetitive'
qqtUpdateTodayAdventureRoom()
assert sent == ['/qqt today-competitive sync 1'] and old_calls == [1]
assert visible[path]
assert qqtReceiveTodayCompetitive('QQT_COMPETITIVE_TODAY|1|999|7|8|30') == 1
assert qqtCompetitiveTodayState['mode'] is None
assert qqtReceiveTodayCompetitive('QQT_COMPETITIVE_TODAY|1|1000001|7|8|30') == 1
qqtUpdateTodayAdventureRoom()
assert qqtCompetitiveTodayState['mode'] == 8 and len(sent) == 1
assert captions[path] == CAPTION
clock.now += 30
qqtUpdateTodayAdventureRoom()
assert len(sent) == 2 and qqtCompetitiveTodayState['mode'] is None
GameType = 2
qqtUpdateTodayAdventureRoom()
assert not visible[path] and old_calls[-1] == 2
GameType, qqtRoomCurrentID = 3, 8
qqtUpdateTodayAdventureRoom()
assert len(sent) == 3
assert qqtReceiveTodayCompetitive('QQT_COMPETITIVE_TODAY|2|1000001|7|1|30') == 1
assert qqtCompetitiveTodayState['mode'] is None
assert qqtReceiveTodayCompetitive('QQT_COMPETITIVE_TODAY|3|1000001|8|13|30') == 1
assert qqtCompetitiveTodayState['mode'] == 13
assert UI_children_room.children.qqtTodayCompetitive.rect == (635,52,155,20)
print('PASS retail Python2.3: command, context, modes, expiry, preserved watcher, visibility')
'''

class TodayCompetitiveUITests(unittest.TestCase):
    def setUp(self):
        self.saved = {key: getattr(builtins,key,None) for key in
                      ('qqtCompetitiveTodayState','qqtReceiveTodayCompetitive','qqtDrainAdventureNotices')}
        for key in self.saved:
            if hasattr(builtins,key): delattr(builtins,key)
        self.ns = {'long':int}
        exec(FIXTURE, self.ns)
        self.fragment = FRAGMENT.read_text(encoding='utf-8')
        exec(compile(self.fragment,str(FRAGMENT),'exec'),self.ns)
        self.ns['qqtCompetitiveTodayTime'] = self.ns['clock']
        self.update = self.ns['qqtUpdateTodayAdventureRoom']
        self.state = self.ns['qqtCompetitiveTodayState']
        self.path = 'UI.room.qqtTodayCompetitive'

    def tearDown(self):
        for key,value in self.saved.items():
            if value is None:
                if hasattr(builtins,key): delattr(builtins,key)
            else: setattr(builtins,key,value)

    def reply(self, mode=8, request=None, account=1000001, room=7, ttl=30):
        if request is None: request = self.state['pending']
        return self.ns['qqtReceiveTodayCompetitive']('QQT_COMPETITIVE_TODAY|%d|%d|%d|%d|%d' % (request,account,room,mode,ttl))

    def test_all_modes_and_bounded_polling(self):
        self.update()
        for mode,name in self.ns['qqtCompetitiveTodayNames'].items():
            self.state['pending'] = 1
            self.reply(mode)
            self.update()
            self.assertIn(name,self.ns['captions'][self.path])
        for _ in range(100): self.update()
        self.assertEqual(self.ns['sent'],['/qqt today-competitive sync 1'])
        self.assertEqual(self.ns['old_calls'],[1]*111)

    def test_featured_caption_is_exact_twofold(self):
        self.update()
        self.reply(8)
        self.update()
        self.assertEqual(self.ns['captions'][self.path], '今日：推箱子 经验×2')
        self.assertNotIn('经验×4', self.ns['captions'][self.path])

    def test_only_competitive_room_types_and_preserve_adventure(self):
        for mode in (0,1,3,2,4):
            self.ns['GameType'] = mode
            self.update()
            self.assertEqual(bool(self.ns['visible'][self.path]),mode in (0,1,3))
        self.assertEqual(self.ns['old_calls'],[0,1,3,2,4])

    def test_malformed_spoofed_and_duplicate_records(self):
        self.update()
        for params in ({'account':999},{'room':8},{'request':99},{'ttl':31},{'ttl':0},{'mode':999}):
            self.reply(**params)
            self.assertIsNone(self.state['mode'])
        receive = self.ns['qqtReceiveTodayCompetitive']
        for suffix in ('','1|2','-1|1000001|7|8|30','1|1000001|7|8|x','1|1000001|7|8|30|1'):
            receive('QQT_COMPETITIVE_TODAY|'+suffix)
            self.assertIsNone(self.state['mode'])
        self.assertEqual(receive('ordinary chat'),0)
        self.reply(8); self.reply(1,request=1)
        self.assertEqual(self.state['mode'],8)

    def test_room_account_changes_discard_delayed_replies(self):
        self.update()
        self.ns['qqtRoomCurrentID'] = 8
        self.reply()
        self.assertIsNone(self.state['mode'])
        self.update(); self.reply(request=1,room=7)
        self.assertIsNone(self.state['mode'])
        self.ns['account'] = 2000001
        self.update(); self.reply(account=1000001,room=8)
        self.assertIsNone(self.state['mode'])
        self.reply(account=2000001,room=8)
        self.assertEqual(self.state['mode'],8)

    def test_native_text_style_and_width(self):
        label=self.ns['QQTTodayCompetitiveLabel']
        self.assertEqual(label.textEdgeType,-1)
        self.assertEqual(label.textsize,12)
        self.update()
        for mode in self.ns['qqtCompetitiveTodayNames']:
            self.ns['qqtCompetitiveTodayState']['mode']=mode
            self.ns['qqtCompetitiveTodayState']['expires']=999
            self.update()
            text=self.ns['captions'][self.path]
            self.assertLessEqual(len(text.encode('gbk'))*6,label.rect[2],text)

    def test_expiry_new_request_and_timeout_not_forever_loading(self):
        self.update()
        self.ns['clock'].now += 5; self.update()
        self.assertIn('连接重试中',self.ns['captions'][self.path])
        self.ns['clock'].now += 10; self.update()
        self.assertEqual(len(self.ns['sent']),2)
        self.reply();self.update()
        self.ns['clock'].now += 30; self.update()
        self.assertEqual(len(self.ns['sent']),3)
        self.assertIsNone(self.state['mode'])

    def test_old_native_no_unknown_command_and_stable_hint(self):
        self.ns['qqtNativeFeatures'] = object()
        for _ in range(100): self.update()
        self.assertEqual(self.ns['sent'],[])
        self.assertIn('请更新',self.ns['captions'][self.path])

    def test_wrapper_is_idempotent_and_layout_matches_adventure_slot(self):
        exec(compile(self.fragment,str(FRAGMENT),'exec'),self.ns)
        self.ns['qqtCompetitiveTodayTime'] = self.ns['clock']
        self.ns['qqtUpdateTodayAdventureRoom']()
        self.assertEqual(self.ns['old_calls'],[1])
        self.assertEqual(self.ns['QQTTodayCompetitiveLabel'].rect,(635,52,155,20))

    def test_real_main_queue_dispatches_authenticated_record(self):
        source = (ROOT/'scripts/feature-ui/adventure_progress_fragment.py').read_text(encoding='utf-8')
        drain = next(node for node in ast.parse(source).body if isinstance(node,ast.FunctionDef) and node.name=='qqtDrainAdventureNotices')
        code = compile(ast.Module(body=[drain],type_ignores=[]),'<real queue dispatcher>','exec')
        self.update()
        queue = ['QQT_COMPETITIVE_TODAY|1|1000001|7|8|30']
        self.ns['qqtNativeFeatures'].adventure_notice = lambda: queue.pop(0) if queue else ''
        self.ns['qqtAdventureNoticeBuiltins'] = builtins
        exec(code,self.ns)
        self.ns['qqtDrainAdventureNotices']()
        self.assertEqual(self.state['mode'],8)

    def test_real_adventure_map_and_competitive_labels_are_exclusive(self):
        keys=('qqtTodayAdventureState','qqtReceiveTodayAdventure')
        saved={key:getattr(builtins,key,None) for key in keys}
        try:
            for key in keys:
                if hasattr(builtins,key): delattr(builtins,key)
            for name in ('today_adventure_fragment.py','today_adventure_room_fragment.py'):
                path=FRAGMENT.with_name(name)
                exec(compile(path.read_text(encoding='utf-8'),str(path),'exec'),self.ns)
            del self.ns['qqtTodayCompetitivePreviousUpdate']
            exec(compile(self.fragment,str(FRAGMENT),'exec'),self.ns)
            for name in ('qqtTodayTime','qqtTodayRoomTime','qqtCompetitiveTodayTime'):
                self.ns[name]=self.ns['clock']
            self.ns['qqtNativeFeatures'].today_adventure_ready=lambda: True
            self.ns['GameType']=2
            update=self.ns['qqtUpdateTodayAdventureRoom']
            update()
            self.ns['qqtReceiveTodayAdventure']('系统',0,'QQT_ADVENTURE_TODAY|1|20261018|6|1800000000|1800000030')
            update()
            self.assertEqual(self.ns['captions']['UI.room.qqtTodayAdventure'],'今日地图：迷之沙漠')
            self.assertFalse(self.ns['visible'][self.path])
            self.ns['GameType']=1;update()
            self.assertFalse(self.ns['visible']['UI.room.qqtTodayAdventure'])
            self.assertTrue(self.ns['visible'][self.path])
        finally:
            for key,value in saved.items():
                if value is None:
                    if hasattr(builtins,key): delattr(builtins,key)
                else: setattr(builtins,key,value)

def main():
    p=argparse.ArgumentParser();p.add_argument('--python23-client',type=pathlib.Path);p.add_argument('--script-output',type=pathlib.Path)
    p.add_argument('--prepare-only',action='store_true');p.add_argument('--pyc-candidate-directory',type=pathlib.Path);a=p.parse_args()
    if not a.python23_client:
        unittest.main(argv=['test-today-competitive-ui.py']);return
    def ascii_gbk(text): return ''.join(chr(b) if b<128 else '\\x%02x'%b for b in text.encode('gbk'))
    source=FIXTURE+'\n'+ascii_gbk(FRAGMENT.read_text(encoding='utf-8').replace('coding: utf-8','coding: ascii'))
    source+='\nCAPTION = '+repr(ascii_gbk('今日：推箱子 经验×2')).replace('\\\\x','\\x')+'\n'+RETAIL_CHECKS
    if a.pyc_candidate_directory:
        source+='\nimport marshal\n'
        for name in ('uiRoom','uiMain','uiShop','uiGame','uiSelRoom','uiLogin','uiLogo','uiSelSect'):
            candidate=a.pyc_candidate_directory/(name+'.pyc')
            path=candidate if candidate.exists() else a.python23_client/'res/uiRes'/(name+'.pyc')
            source+="\ncode = marshal.loads(open(u%s, 'rb').read()[8:])\n" % ascii(str(path))
            source+="payloads = [c for c in code.co_consts if isinstance(c,str) and 'QQT_FEATURE_UI_V1' in c]\n"
            source+="assert len(payloads) == 1\ncompile(payloads[0], '%s', 'exec')\n" % name
        source+="print('PASS retail Python2.3: eight actual local/candidate PYC feature payloads compile')\n"
    assert a.script_output is not None
    a.script_output.write_text(source,encoding='ascii',newline='\n')
    if a.prepare_only:
        print('Prepared reviewed ASCII validation script: '+str(a.script_output));return
    powershell=pathlib.Path('C:/Windows/SysWOW64/WindowsPowerShell/v1.0/powershell.exe')
    subprocess.run([str(powershell),'-NoProfile','-NonInteractive','-File',str(ROOT/'scripts/run-python23.ps1'),
                    '-PythonDll',str(a.python23_client/'python23.dll'),'-ScriptFile',str(a.script_output)],check=True)

if __name__=='__main__': main()

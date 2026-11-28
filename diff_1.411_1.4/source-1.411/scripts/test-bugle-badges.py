"""Check horn rendering independently of chat history and nickname routing."""
from pathlib import Path
import unittest

SOURCE = Path(__file__).with_name('feature-ui') / 'bugle_badges_fragment.py'

class BugleBadgesTests(unittest.TestCase):
    def fixture(self, screen):
        calls = []
        ns = dict(long=int, msgcnt=3, bmsg=[0]*3, namebuf=['']*3,
                  msgbuf=['']*3, uinbuf=[0]*3, broadcastColor=(10,20,30,255),
                  value_channel_itemtext=207, value_channel_winrect=1,
                  value_channel_captionrect=2,
                  value_channel_clientrect=3,
                  qqtStaffBadgePath=lambda n: 'patrol.img' if n == 1700000102 else '',
                  qqtAdventureIconLevel=lambda n: n-1700000000 if 1700000000 <= n <= 1700000040 else -1,
                  Win_GetCurScreen=lambda:screen,
                  Win_GetRect=lambda *args:(0,0,350,17),
                  Win_SetRect=lambda *args:calls.append(('rect',args)),
                  Win_SetText=lambda *args:calls.append(('plain',args)),
                  Win_SetDrawColor=lambda *args:calls.append(('color',args)),
                  Win_SetColorText=lambda *args:calls.append(('rich',args)))
        def native(name, uin, msg):
            index=next((i for i in range(3) if not ns['bmsg'][i]),2)
            for key, value in (('namebuf',name),('uinbuf',uin),('msgbuf',msg)):
                for slot in range(index,0,-1): ns[key][slot]=ns[key][slot-1]
                ns[key][0]=value
            ns['bmsg'][index]=1
            calls.append(('native',(name,uin,msg)))
        ns['qqtOriginalBroadcast']=native
        ns['InitSpeaker']=lambda: None
        ns['NotifyRemoveMsg']=lambda: None
        exec(compile(SOURCE.read_text(encoding='utf-8'),str(SOURCE),'exec'),ns)
        return ns,calls

    def test_other_screens_only_queue_without_touching_widgets(self):
        ns,calls=self.fixture('shop')
        ns['qqtOriginalBroadcast']('player',123,'hello')
        ns['InitSpeaker']()
        ns['NotifyRemoveMsg']()
        self.assertEqual(calls,[('native',('player',123,'hello'))])

    def test_badge_renders_for_lobby_room_and_battle(self):
        for screen in ('selRoom','room','game'):
            with self.subTest(screen=screen):
                ns,calls=self.fixture(screen)
                ns['qqtOriginalBroadcast']('/<level=1700000102>player',123,'says: hello')
                self.assertEqual(ns['namebuf'][0],'player')
                self.assertEqual(ns['uinbuf'][0],123)
                rich=[args for kind,args in calls if kind=='plain' and args[0].endswith('.words') and args[1]]
                self.assertFalse(any(kind=='rich' for kind,args in calls))
                self.assertEqual(len(rich),1 if screen=='game' else 3)
                self.assertTrue(all(args[1]=='/<level=1700000102>playersays: hello' for args in rich))
                if screen=='room':
                    self.assertTrue(any(kind=='plain' and args[0].endswith('.nameBtn') and args[1]=='' for kind,args in calls))

    def test_new_message_preserves_previous_badge_slot(self):
        ns,calls=self.fixture('selRoom')
        ns['qqtOriginalBroadcast']('/<level=1700000102>staff',123,'first')
        calls.clear()
        ns['qqtOriginalBroadcast']('normal',456,'second')
        rich=[args for kind,args in calls if kind=='plain' and args[0].endswith('.words') and args[1]]
        self.assertEqual(len(rich),6)
        self.assertTrue(all(args[1]=='/<level=1700000102>stafffirst' for args in rich if '.speaker1.words' in args[0]))
        self.assertEqual(ns['uinbuf'][:2],[456,123])

    def test_plain_and_malformed_names_remain_literal(self):
        for name in ('player','/<level=oops>player','/<level=1700000102player'):
            ns,calls=self.fixture('selRoom')
            ns['qqtOriginalBroadcast'](name,123,'hello')
            self.assertEqual(ns['namebuf'][0],name)
            words=[args for kind,args in calls if kind=='plain' and args[0].endswith('.words') and args[1]]
            self.assertEqual(len(words),3)
            self.assertTrue(all(args[1]==name+'hello' for args in words))

    def test_member_faces_render_without_a_staff_badge(self):
        for screen in ('selRoom','room','game'):
            ns,calls=self.fixture(screen)
            ns['qqtOriginalBroadcast']('player',123,'says: /m11 /m22')
            rich=[args for kind,args in calls if kind=='plain' and args[0].endswith('.words') and args[1]]
            self.assertEqual(len(rich),1 if screen=='game' else 3)
            self.assertTrue(all(args[1]=='playersays: /m11 /m22' for args in rich))
            if screen=='game':
                self.assertIn(('plain',('UI.game.broadcastZone.speaker','')),calls)

    def test_expired_slot_reuses_the_native_queue_boundary(self):
        ns,calls=self.fixture('selRoom')
        ns['qqtOriginalBroadcast']('/<level=1700000102>first',1,'one')
        ns['qqtOriginalBroadcast']('second',2,'two')
        ns['bmsg'][0]=0
        ns['qqtOriginalBroadcast']('third',3,'three')
        self.assertEqual(ns['namebuf'][:2],['third','first'])
        self.assertEqual(ns['qqtBugleBadgeSlots'][:2],['','/<level=1700000102>'])

if __name__ == '__main__': unittest.main()

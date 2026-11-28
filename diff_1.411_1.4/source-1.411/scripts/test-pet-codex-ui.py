"""Actual codex callbacks: complete snapshots, filters, modals and native geometry."""
import ast
import pathlib
import unittest
import time
from types import SimpleNamespace
from ui_command_test_support import install_feature_command_sender

ROOT=pathlib.Path(__file__).resolve().parents[1]

def codex_source(source=None):
    if source is None:source=(ROOT/'scripts/feature-ui/uiMain.py').read_text('utf-8')
    tree=ast.parse(source)
    settings=[]
    for node in tree.body:
        if isinstance(node,ast.Assign) and any(isinstance(t,ast.Name) and t.id.startswith('qqtPetCodex') for t in node.targets):
            # Initial scalar/catalog declarations precede the callbacks.
            if node.lineno < next(n.lineno for n in tree.body if isinstance(n,ast.FunctionDef) and n.name=='qqtPetCodexPercent'):
                settings.append(ast.get_source_segment(source,node))
    return '\n'.join(settings)+'\n'+source[source.index('def qqtPetCodexPercent('):source.index('# An explicit, one-card sale')]

class Layout:
    def __init__(self,ns):
        self.ns=ns;self.widgets={};self.rects={};self.texts={};self.images={};self.colors={};self.visible={};self.enabled={};self.tex={};self.dest={}
    def mount(self,path,widget,origin=(0,0)):
        x,y,w,h=getattr(widget,'rect',(0,0,0,0));x+=origin[0];y+=origin[1]
        self.widgets[path]=widget;self.rects[path]=(x,y,w,h)
        for name in dir(getattr(widget,'children',object)):
            if name.startswith('__'):continue
            child=getattr(widget.children,name)
            if isinstance(child,type): self.mount(path+'.'+name,child,(x,y))
    def set(self,table,*args):
        path=args[0];assert path in self.widgets,path
        value=args[1:];getattr(self,table)[path]=value[0] if len(value)==1 else value
    def shown(self,path):
        if not self.visible.get(path,getattr(self.widgets[path],'visible',1)):return False
        parent=path.rsplit('.',1)[0]
        return parent not in self.widgets or self.shown(parent)

def load_callbacks(source=None,protocol=3):
    calls=[];screen=['selRoom'];ns={'long':int,'GetLocalUin':lambda:1000001,'qqtPetCodexTime':time,'dt_center':1,'dt_vcenter':2}
    for kind in ('TButton','TDlg','TStatic','TLabel','Static'):ns[kind]=type(kind,(),{})
    ns['UI']=SimpleNamespace(children=SimpleNamespace(playerInfoDlg=SimpleNamespace(children=SimpleNamespace())))
    model=Layout(ns)
    for api,table,kind in (('Win_SetText','texts','text'),('Win_SetImg','images','img'),('Win_SetDrawColor','colors','color'),('Win_ShowWidget','visible','show'),('Win_EnableWidget','enabled','enable'),('Win_SetDrawTexRect','tex','tex'),('Win_SetDrawWinRect','dest','dest')):
        def setter(*args,table=table,kind=kind):model.set(table,*args);calls.append((kind,args))
        ns[api]=setter
    ns.update(Win_Timer=lambda *a:calls.append(('timer',a)),Win_GetCurScreen=lambda:screen[0],
              SectionChat=lambda *a:calls.append(('section',a)),RoomChat=lambda *a:calls.append(('room',a)),SetWisperPlayer=lambda *a:calls.append(('whisper',a)))
    def capture(path):model.set('visible',path,1);calls.append(('capture',(path,)))
    ns['ui_setCapture']=capture
    # Execute the production image fitting routine as well as the dialog.
    icons=ROOT/'scripts/feature-ui/native_icon_fragment.py'
    exec(compile(icons.read_text('ascii'),str(icons),'exec'),ns)
    borders=ROOT/'scripts/feature-ui/pet_borders_fragment.py'
    exec(compile(borders.read_text('ascii'),str(borders),'exec'),ns)
    ns['command_native']=install_feature_command_sender(ns,lambda room,command:calls.append(('feature',(room,command))) or 1)
    exec(compile(codex_source(source),'actual-codex','exec'),ns)
    # Retain coverage for the supported legacy adapter; v4 cases opt in below.
    ns['qqtPetCodexProtocol']=protocol
    model.mount('UI.qqtPetCodex',ns['QQTPetCodexDialog']);model.mount('UI.qqtPetCodexHelp',ns['QQTPetCodexHelpDialog'])
    ns['_layout']=model
    return ns,calls,screen

def reply(ns,page,state=0,version=3,states=None,totals=None):
    rows=ns['qqtPetCodexCards'][page*12:page*12+12]
    if states is None:states={c[0]:state for c in ns['qqtPetCodexCards']}
    if totals is None:totals=[len([s for s in states.values() if s==2]),0,0,0,0,0]
    header=[version,page,65]+totals
    return '宠物图鉴|'+','.join(map(str,header))+'|'+';'.join('%d,%d'%(c[0],states[c[0]]) for c in rows)

def complete(ns,state=0,version=3,states=None,totals=None):
    for page in range(6):
        assert ns['qqtPetCodexPage']==page
        assert ns['qqtUpdatePetCodexMessage'](reply(ns,page,state,version,states,totals))==1
    assert ns['qqtPetCodexComplete'] and not ns['qqtPetCodexPending']

class PetCodexUITests(unittest.TestCase):
    def test_open_in_lobby_and_room_uses_one_authenticated_command_not_chat(self):
        ns,calls,screen=load_callbacks()
        for place,route in [('selRoom',0),('room',1)]:
            screen[0]=place;calls.clear();ns['qqtOpenPetCodex']()
            self.assertEqual([c for c in calls if c[0] in ('section','whisper','room','feature')],[('feature',(route,'/qqt petcodex 3 0'))])
            self.assertIn(('capture',('UI.qqtPetCodex',)),calls)

    def test_atomic_six_page_snapshot_and_no_ownership_activation(self):
        ns,calls,_=load_callbacks();ns['qqtOpenPetCodex']()
        states={c[0]:i%4 for i,c in enumerate(ns['qqtPetCodexCards'])}
        for page in range(5):
            self.assertEqual(ns['qqtUpdatePetCodexMessage'](reply(ns,page,states=states)),1)
            self.assertFalse(ns['qqtPetCodexComplete'])
            self.assertEqual(ns['_layout'].texts['UI.qqtPetCodex.card0.status'],'读取中')
        ns['qqtUpdatePetCodexMessage'](reply(ns,5,states=states))
        model=ns['_layout'];self.assertEqual(model.texts['UI.qqtPetCodex.pendingCount'],'16种待生效')
        for i,text in enumerate(('未激活','已获得·未激活','已生效','待生效')):
            self.assertEqual(model.texts['UI.qqtPetCodex.card%d.status'%i],text)
        self.assertEqual(len([c for c in calls if c[0]=='feature']),6)

    def test_filters_span_all_six_pages_and_ranks_reset_view_page(self):
        ns,calls,_=load_callbacks();ns['qqtOpenPetCodex']()
        states={c[0]:(3 if i in (2,63) else 2 if i in (0,60) else 1) for i,c in enumerate(ns['qqtPetCodexCards'])}
        complete(ns,states=states);calls.clear();ns['qqtPetCodexSetFilter'](2)
        self.assertEqual([c[0] for c in ns['qqtPetCodexVisibleCards']],[ns['qqtPetCodexCards'][i][0] for i in (2,63)])
        ns['qqtPetCodexNextGrade']();self.assertEqual(len(ns['qqtPetCodexVisibleCards']),1)
        ns['qqtPetCodexNextGrade']();self.assertEqual(ns['qqtPetCodexVisibleCards'],[])
        self.assertTrue(ns['_layout'].shown('UI.qqtPetCodex.empty'))
        self.assertFalse(ns['_layout'].shown('UI.qqtPetCodex.detail'))
        self.assertFalse(any(c[0]=='feature' for c in calls))

    def test_last_page_shows_little_loli_and_pagination_is_local(self):
        ns,calls,_=load_callbacks();ns['qqtOpenPetCodex']();complete(ns)
        calls.clear()
        for i in range(5):ns['qqtPetCodexTurnPage'](1)
        self.assertEqual(ns['qqtPetCodexViewPage'],5)
        for i in range(12):self.assertEqual(ns['_layout'].shown('UI.qqtPetCodex.card%d'%i),i<5)
        self.assertEqual(ns['qqtPetCodexVisibleCards'][-1][:3], (28085, '小萝莉', 'A'))
        ns['qqtPetCodexTurnPage'](1);self.assertEqual(ns['qqtPetCodexViewPage'],5)
        self.assertFalse(any(c[0]=='feature' for c in calls))

    def test_selection_two_to_one_attribute_clears_unused_bonus(self):
        ns,_,_=load_callbacks();ns['qqtOpenPetCodex']();complete(ns,state=2)
        ns['qqtPetCodexSelect'](1)
        self.assertEqual(ns['_layout'].texts['UI.qqtPetCodex.detail.bonusValue1'],'+1%')
        ns['qqtPetCodexTurnPage'](1);ns['qqtPetCodexSelect'](10)
        self.assertFalse(ns['_layout'].shown('UI.qqtPetCodex.detail.bonusValue1'))
        ns['qqtPetCodexSelect'](0);self.assertTrue(ns['_layout'].shown('UI.qqtPetCodex.detail.bonusValue1'))

    def test_pending_uses_next_day_not_false_tomorrow_when_open_across_midnight(self):
        ns,_,_=load_callbacks();ns['qqtOpenPetCodex']();complete(ns,state=3)
        self.assertEqual(ns['_layout'].texts['UI.qqtPetCodex.detail.note'],'北京时间 次日00:00生效')
        self.assertNotIn('已计入',ns['_layout'].texts['UI.qqtPetCodex.detail.note'])

    def test_summary_uses_server_daily_totals_intimacy_scaled_only_once(self):
        ns,_,_=load_callbacks();ns['qqtOpenPetCodex']();complete(ns,state=2,totals=[65,4800,5050,4300,910,4600])
        self.assertEqual([ns['_layout'].texts['UI.qqtPetCodex.value%d'%i] for i in range(5)],['+48%','+50.5%','+43%','+9.1%','+46%'])
        for row in ns['qqtPetCodexCards']:
            self.assertEqual(len(row[4]),2 if row[2] in 'AS' else 1)
            for target in row[4]:
                if target=='亲密':self.assertEqual(ns['qqtPetCodexPercent'](row[3],target),ns['qqtPetCodexPercent'](row[3]//5))

    def test_bad_missing_duplicate_wrong_page_invalid_states_are_atomic(self):
        for failure in ('missing','duplicate','wrong_page','state','total','sender'):
            ns,calls,_=load_callbacks();ns['qqtOpenPetCodex']();data=reply(ns,0)
            if failure=='missing':data=data.rsplit(';',1)[0]
            if failure=='duplicate':data=data.rsplit(';',1)[0]+';28047,0'
            if failure=='wrong_page':data=data.replace('|3,0,65','|3,1,65')
            if failure=='state':data=data.replace('28047,0','28047,4')
            if failure=='total':data=data.replace('|3,0,65','|3,0,64')
            if failure=='sender':data='其他玩家说:'+data
            calls.clear();self.assertEqual(ns['qqtUpdatePetCodexMessage'](data),0)
            self.assertEqual(calls,[]);self.assertEqual(ns['qqtPetCodexStates'],{})

    def test_v2_does_not_invent_pending_records(self):
        ns,calls,_=load_callbacks();ns['qqtOpenPetCodex']()
        self.assertEqual(ns['qqtUpdatePetCodexMessage'](reply(ns,0,state=3,version=2)),0)
        complete(ns,state=1,version=2)
        self.assertEqual(ns['_layout'].texts['UI.qqtPetCodex.pendingCount'],'旧版记录')
        ns['qqtPetCodexSetFilter'](2);self.assertEqual(ns['qqtPetCodexVisibleCards'],[])

    def test_snapshot_change_mid_read_fails_without_partial_or_mixed_totals(self):
        ns,_,_=load_callbacks();ns['qqtOpenPetCodex']();ns['qqtUpdatePetCodexMessage'](reply(ns,0))
        ns['qqtUpdatePetCodexMessage'](reply(ns,1,totals=[0,100,0,0,0,0]))
        self.assertFalse(ns['qqtPetCodexPending']);self.assertFalse(ns['qqtPetCodexComplete'])
        self.assertEqual(ns['_layout'].texts['UI.qqtPetCodex.value0'],'--')

    def test_timeout_stops_and_late_reply_ignored(self):
        ns,calls,_=load_callbacks();ns['qqtOpenPetCodex']();ns['qqtPetCodexDeadline']=0;ns['qqtPetCodexPump']()
        self.assertFalse(ns['qqtPetCodexPending']);self.assertEqual(ns['_layout'].texts['UI.qqtPetCodex.card0.status'],'读取失败')
        calls.clear();self.assertEqual(ns['qqtUpdatePetCodexMessage'](reply(ns,0)),0);self.assertEqual(calls,[])

    def test_native_retry_at_most_once_per_page_and_no_frame_resend(self):
        ns,calls,_=load_callbacks();ns['qqtNativeFeatures']=SimpleNamespace(pet_codex_notice_ready=lambda:1)
        ns['qqtOpenPetCodex']();ns['qqtPetCodexDeadline']=0;calls.clear();ns['qqtPetCodexPump']()
        self.assertEqual([c for c in calls if c[0]=='feature'],[('feature',(0,'/qqt petcodex 3 0'))])
        calls.clear()
        for i in range(100):ns['qqtPetCodexPump']()
        self.assertEqual(calls,[])
        ns['qqtPetCodexDeadline']=0;ns['qqtPetCodexPump']();self.assertFalse(ns['qqtPetCodexPending'])

    def test_refresh_during_read_is_not_unbounded_request_and_after_error_can_retry(self):
        ns,calls,_=load_callbacks();ns['qqtOpenPetCodex']();calls.clear()
        for i in range(30):ns['qqtPetCodexRefresh']()
        self.assertFalse(any(c[0]=='feature' for c in calls))
        ns['qqtPetCodexDeadline']=0;ns['qqtPetCodexPump']();ns['qqtPetCodexRefresh']()
        self.assertTrue(ns['qqtPetCodexPending']);self.assertEqual(ns['qqtPetCodexPage'],0)

    def test_send_rejected_missing_or_exception_never_falls_back_to_chat(self):
        for fail in ('zero','missing','exception'):
            ns,calls,_=load_callbacks()
            if fail=='zero':ns['command_native'].feature_command=lambda *a:0
            elif fail=='missing':del ns['command_native'].feature_command
            else:
                def broken(*a):raise RuntimeError('offline')
                ns['command_native'].feature_command=broken
            ns['qqtOpenPetCodex']();self.assertFalse(ns['qqtPetCodexPending'])
            self.assertEqual(ns['_layout'].texts['UI.qqtPetCodex.card0.status'],'读取失败')
            self.assertFalse(any(c[0] in ('whisper','room','section') for c in calls))

    def test_help_capture_close_escape_and_scene_cleanup(self):
        ns,calls,screen=load_callbacks();ns['qqtOpenPetCodex']();ns['qqtPetCodexHelpOpen']()
        self.assertTrue(ns['_layout'].shown('UI.qqtPetCodexHelp'))
        ns['QQTPetCodexHelpDialog'].__dict__['OnEscape']()
        self.assertFalse(ns['_layout'].shown('UI.qqtPetCodexHelp'));self.assertEqual(calls[-1],('capture',('UI.qqtPetCodex',)))
        ns['qqtPetCodexHelpOpen']();screen[0]='game';ns['QQTPetCodexHelpDialog'].__dict__['OnDraw']()
        self.assertFalse(ns['_layout'].shown('UI.qqtPetCodex'));self.assertFalse(ns['_layout'].shown('UI.qqtPetCodexHelp'))

    def test_account_switch_clears_complete_or_pending_data(self):
        for done in (False,True):
            ns,_,_=load_callbacks();ns['qqtOpenPetCodex']()
            if done:complete(ns,state=2)
            ns['GetLocalUin']=lambda:1000002;ns['qqtPetCodexPump']()
            self.assertFalse(ns['qqtPetCodexVisible']);self.assertFalse(ns['qqtPetCodexStates'])

    def test_native_queue_authentication_and_dialog_draw_delivery(self):
        ns,calls,_=load_callbacks();source=(ROOT/'scripts/feature-ui/adventure_progress_fragment.py').read_text('utf-8')
        drain=next(n for n in ast.parse(source).body if isinstance(n,ast.FunctionDef) and n.name=='qqtDrainAdventureNotices')
        exec(compile(ast.Module(body=[drain],type_ignores=[]),'actual-drain','exec'),ns)
        ns['qqtAdvertiseBlastWave'] = lambda: None
        ns['qqtAdventureNoticeBuiltins'] = SimpleNamespace(qqtUpdatePetCodexMessage=ns['qqtUpdatePetCodexMessage'])
        pending=[];ns['qqtNativeFeatures']=SimpleNamespace(pet_codex_notice_ready=lambda:1,adventure_notice=lambda:pending.pop(0) if pending else '')
        ns['qqtOpenPetCodex']();pending.append('QQT_PET_CODEX|1000002|'+reply(ns,0));ns['qqtPetCodexPump']()
        self.assertFalse(ns['qqtPetCodexStates'])
        for page in range(6):
            pending.append('QQT_PET_CODEX|1000001|'+reply(ns,page,state=3));ns['QQTPetCodexDialog'].__dict__['OnDraw']()
        self.assertTrue(ns['qqtPetCodexComplete']);self.assertEqual(len(ns['qqtPetCodexStates']),65)

    def test_all_widgets_inside_parents_and_screen_click_targets_disjoint(self):
        ns,_,_=load_callbacks();m=ns['_layout']
        for path,(x,y,w,h) in m.rects.items():
            self.assertTrue(0<=x and 0<=y and x+w<=800 and y+h<=600,path)
            parent=path.rsplit('.',1)[0]
            if parent in m.rects:
                px,py,pw,ph=m.rects[parent];self.assertTrue(px<=x and py<=y and x+w<=px+pw and y+h<=py+ph,path)
        for root in ('UI.qqtPetCodex','UI.qqtPetCodexHelp'):
            buttons=[(p,m.rects[p]) for p,w in m.widgets.items() if p.startswith(root+'.') and issubclass(w,ns['TButton'])]
            for i,(p,(x,y,w,h)) in enumerate(buttons):
                for q,(a,b,c,d) in buttons[i+1:]:self.assertFalse(x<a+c and x+w>a and y<b+d and y+h>b,(p,q))
        self.assertGreater(ns['QQTPetCodexHelpDialog'].initlayer,ns['QQTPetCodexDialog'].initlayer)

    def test_rules_and_actual_click_callbacks(self):
        ns,_,_=load_callbacks();ns['QQTPetCodexButton'].__dict__['OnClick'](None);complete(ns)
        ns['QQTPetCodexDialog'].children.next.__dict__['OnClick'](None)
        self.assertEqual(ns['qqtPetCodexViewPage'],1)
        ns['QQTPetCodexDialog'].children.filter2.__dict__['OnClick'](None)
        self.assertEqual(ns['qqtPetCodexFilter'],2)
        ns['QQTPetCodexDialog'].children.help.__dict__['OnClick'](None)
        self.assertTrue(ns['_layout'].shown('UI.qqtPetCodexHelp'))
        ns['QQTPetCodexHelpDialog'].children.confirm.__dict__['OnClick'](None)
        self.assertFalse(ns['_layout'].shown('UI.qqtPetCodexHelp'))
        texts=' '.join(getattr(w,'caption','') for w in ns['_layout'].widgets.values())
        for rule in ('宠物达到4级','次日00:00（北京时间）生效','出售宠物卡不会激活'):self.assertIn(rule,texts)

    def test_four_talent_row_is_cleared_when_switching_pet_or_no_pet(self):
        path = pathlib.Path(__file__).parent / "feature-ui" / "uiSelRoom.py"
        tree = ast.parse(path.read_text(encoding="utf-8"), filename=str(path))
        callbacks = [node for node in tree.body if isinstance(node, ast.FunctionDef)
                     and node.name in {"qqtShowPetInfoDlg", "qqtUpdatePetInfo"}]
        calls = []
        ns = {"uiPetPan": "UI.selRoom.petPan", "baseSkillIdList": [],
              "qqtLayoutPetBaseSkills": lambda active: calls.append(("layout", active)),
              "Win_SetText": lambda *args: calls.append(("text", args)),
              "Win_ShowWidget": lambda *args: calls.append(("show", args))}
        def show(skills):
            ns["baseSkillIdList"] = skills
            calls.append(("native", skills))
            if len(skills) > 3:
                ns["Win_SetText"](ns["uiPetPan"] + ".baseSkillDlg.skill3", "fourth talent")
            return "original return"
        update_state = [True, [15, 19, 22, 32]]
        def update():
            if update_state[0]:
                show(update_state[1])
            return update_state[0]
        ns.update(qqtOriginalShowPetInfoDlg=show, qqtOriginalUpdatePetInfo=update)
        exec(compile(ast.Module(body=callbacks, type_ignores=[]), str(path), "exec"), ns)
        row = "UI.selRoom.petPan.baseSkillDlg.skill3"
        self.assertEqual(ns["qqtShowPetInfoDlg"]([15, 19, 22, 32]), "original return")
        self.assertEqual(calls[0], ("text", (row, "")))
        self.assertEqual(calls[-1], ("show", (row, True)))
        calls.clear()
        ns["qqtShowPetInfoDlg"]([15, 19, 22])
        self.assertEqual(calls[0], ("text", (row, "")))
        self.assertEqual(calls[-1], ("show", (row, False)))
        self.assertTrue(ns["qqtUpdatePetInfo"]())
        self.assertEqual(calls[-1], ("show", (row, True)))
        update_state[0] = False  # The native API leaves the previous ID list intact.
        calls.clear()
        self.assertFalse(ns["qqtUpdatePetInfo"]())
        self.assertEqual(calls, [("text", (row, "")), ("layout", False), ("show", (row, False))])

    def test_lobby_broadcast_accepts_only_private_system_reply(self):
        path = pathlib.Path(__file__).parent / "feature-ui" / "uiSelRoom.py"
        tree = ast.parse(path.read_text(encoding="utf-8"), filename=str(path))
        callback = next(node for node in tree.body
                        if isinstance(node, ast.FunctionDef) and node.name == "qqtPetCodexBroadcast")
        calls = []
        ns = {
            "GetLocalUin": lambda: 1_000_001,
            "qqtReceiveAdventureTier": lambda *args: 0,
            "qqtReceiveFriendTrack": lambda *args: 0,
            "qqtReceiveSpectator": lambda *args: 0,
            "qqtReceiveAdventureProgress": lambda *args: 0,
            "qqtReceiveWelcomeNotice": lambda *args: 0,
            "qqtUpdatePetCodexMessage": lambda msg: calls.append(("codex", msg)),
            "qqtOriginalBroadcast": lambda *args: calls.append(("native", args)),
        }
        ns["qqtCodexReceiverBuiltins"] = SimpleNamespace(qqtUpdatePetCodexMessage=ns["qqtUpdatePetCodexMessage"])
        exec(compile(ast.Module(body=[callback], type_ignores=[]), str(path), "exec"), ns)
        ns["qqtPetCodexBroadcast"]("其他玩家", 1_000_001, "宠物图鉴|伪造")
        ns["qqtPetCodexBroadcast"]("系统", 1_000_002, "宠物图鉴|伪造")
        self.assertEqual([call for call in calls if call[0] == "codex"], [])
        ns["qqtPetCodexBroadcast"]("系统", 1_000_001, "宠物图鉴|真实")
        self.assertEqual([call for call in calls if call[0] == "codex"],
                         [("codex", "宠物图鉴|真实")])
        self.assertEqual(len([call for call in calls if call[0] == "native"]), 2)


def snapshot_reply(ns,page,state=0,request=None,token='abc123',day='2026-10-28',collection=None):
    regular, cards = ns['qqtPetCodexCards'], ns['qqtPetCodexSnapshotCards']
    header = '%d,%d,0,0,0,0,0'%(len(cards),len(regular) if state==2 else 0)
    collection = collection or {}
    records = ['%d,%d'%(card[0],state if card in regular else collection.get(card[0],0)) for card in cards[page*12:page*12+12]]
    return '|'.join(['宠物图鉴4',request or ns['qqtPetCodexRequest'],token,ns['qqtPetCodexCatalogVersion'](),day,
                     str(page),'6',header,';'.join(records)])


class PetCodexSnapshotUITests(unittest.TestCase):
    def open(self):
        ns,calls,screen=load_callbacks(protocol=4)
        ns['qqtNativeFeatures']=SimpleNamespace(pet_codex_notice_ready=lambda:1)
        ns['qqtOpenPetCodex']()
        return ns,calls,screen

    def test_both_scenes_send_one_request_and_six_pages_need_no_more_queries(self):
        for place,route in [('selRoom',0),('room',1)]:
            ns,calls,screen=load_callbacks(protocol=4);screen[0]=place
            ns['qqtOpenPetCodex']()
            self.assertEqual([c for c in calls if c[0]=='feature'],[('feature',(route,'/qqt petcodex 4 '+ns['qqtPetCodexRequest']+' '+ns['qqtPetCodexCatalogVersion']()))])
            for page in (5,2,0,4,1,3): ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,page,state=3))
            self.assertTrue(ns['qqtPetCodexComplete']);self.assertFalse(ns['qqtPetCodexPending'])
            self.assertEqual(len(ns['qqtPetCodexStates']),70)
            self.assertEqual(len([c for c in calls if c[0]=='feature']),1)

    def test_collection_uses_adoption_state_and_shared_frame_colors(self):
        ns,calls,_=self.open()
        for page in range(6):
            ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,page,state=2,collection={28081:2,28083:3,28086:2}))
        model=ns['_layout'];root='UI.qqtPetCodex'
        self.assertEqual(model.texts[root+'.count'],'已生效 65 / 65')
        ns['qqtPetCodexSwitchTab'](1)
        self.assertEqual(model.texts[root+'.count'],'已收藏 3 / 5')
        self.assertEqual(model.texts[root+'.pendingCount'],'1种待生效')
        self.assertEqual([model.texts[root+'.value%d'%i] for i in range(5)], ['+6%','+0%','+8.5%','+0%','+0%'])
        self.assertEqual([model.texts[root+'.card%d.status'%i] for i in range(5)],
                         ['已收藏 · 已生效','未收藏','已收藏 · 待生效','未收藏','已收藏 · 已生效'])
        ns['qqtPetCodexSelect'](2)
        self.assertEqual(model.texts[root+'.detail.bonusLabel0'],'竞技积分')
        self.assertEqual(model.texts[root+'.detail.bonusValue0'],'+6%')
        self.assertEqual(model.texts[root+'.detail.bonusLabel1'],'探险勇气')
        self.assertEqual(model.texts[root+'.detail.bonusValue1'],'+3%')
        for i,color in enumerate(('orange','red','black','red','black')):
            self.assertTrue(model.images[root+'.card%d.border'%i].endswith('_'+color+'.img'))
        ns['qqtPetCodexSwitchTab'](0)
        self.assertTrue(model.shown(root+'.value0'))
        self.assertEqual(model.texts[root+'.pendingCount'],'0种待生效')
        self.assertTrue(model.images[root+'.card0.border'].endswith('_blue.img'))
        self.assertEqual(len([c for c in calls if c[0]=='feature']),1)

    def test_missing_pages_only_bounded_retry_and_atomic_display(self):
        ns,calls,_=self.open()
        for page in (5,0,1,1): ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,page))
        self.assertEqual(ns['_layout'].texts['UI.qqtPetCodex.progress'],'正在读取图鉴 3 / 6页...')
        self.assertFalse(ns['qqtPetCodexComplete']);calls.clear()
        for unused in range(4):
            ns['qqtPetCodexRetryAt']=0;ns['qqtPetCodexPump']()
        commands=[c[1][1] for c in calls if c[0]=='feature']
        self.assertEqual(len(commands),2)
        self.assertTrue(all(c.endswith(' abc123 2,3,4 raw') for c in commands))
        for page in (4,3,2): ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,page))
        self.assertTrue(ns['qqtPetCodexComplete'])

    def test_no_reply_retries_same_initial_request_and_timeout(self):
        ns,calls,_=self.open();initial=[c for c in calls if c[0]=='feature'][0]
        calls.clear()
        for unused in range(2): ns['qqtPetCodexRetryAt']=0;ns['qqtPetCodexPump']()
        self.assertEqual([c for c in calls if c[0]=='feature'],[initial,initial])
        ns['qqtPetCodexDeadline']=0;ns['qqtPetCodexPump']()
        self.assertFalse(ns['qqtPetCodexPending']);self.assertFalse(ns['qqtPetCodexComplete'])
        self.assertIn('回复超时',ns['qqtPetCodexError'])
        self.assertEqual(ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,0)),1)
        self.assertFalse(ns['qqtPetCodexComplete'])

    def test_refresh_failure_retains_good_values_and_success_replaces_atomically(self):
        ns,calls,_=self.open()
        for page in range(6): ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,page,state=2))
        old=ns['qqtPetCodexStates'].copy();old_request=ns['qqtPetCodexRequest']
        ns['qqtPetCodexRefresh']()
        self.assertNotEqual(old_request,ns['qqtPetCodexRequest'])
        ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,0,state=0))
        self.assertEqual(ns['qqtPetCodexStates'],old)
        ns['qqtPetCodexDeadline']=0;ns['qqtPetCodexPump']()
        self.assertTrue(ns['qqtPetCodexComplete'])
        self.assertIn('上次读取结果',ns['_layout'].texts['UI.qqtPetCodex.progress'])
        self.assertEqual(ns['_layout'].texts['UI.qqtPetCodex.card0.status'],'已生效')
        ns['qqtPetCodexRefresh']()
        for page in range(6): ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,page,state=0))
        self.assertFalse(ns['qqtPetCodexError']);self.assertEqual(set(ns['qqtPetCodexStates'].values()),{0})

    def test_stale_replies_errors_duplicates_and_mixed_snapshots(self):
        ns,calls,_=self.open();old=ns['qqtPetCodexRequest']
        ns['qqtOpenPetCodex']()
        ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,0,request=old))
        ns['qqtUpdatePetCodexMessage']('宠物图鉴4错误|'+old+'|catalog')
        self.assertFalse(ns['qqtPetCodexIncoming']);self.assertTrue(ns['qqtPetCodexPending'])
        ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,0))
        ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,1,token='other'))
        self.assertFalse(ns['qqtPetCodexComplete']);self.assertIn('不兼容',ns['qqtPetCodexError'])

    def test_specific_failures_and_directory_mismatch(self):
        for code,word in [('catalog','目录不一致'),('query','查询图鉴失败'),('busy','服务器繁忙'),('expired','已过期'),('invalid','格式不兼容')]:
            ns,calls,_=self.open()
            ns['qqtUpdatePetCodexMessage']('宠物图鉴4错误|'+ns['qqtPetCodexRequest']+'|'+code)
            self.assertFalse(ns['qqtPetCodexPending']);self.assertIn(word,ns['qqtPetCodexError'])
        ns,calls,_=self.open()
        ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,0).replace('|'+ns['qqtPetCodexCatalogVersion']()+'|','|123|'))
        self.assertIn('目录不一致',ns['qqtPetCodexError'])

    def test_snapshot_cannot_mix_day_or_duplicate_page_states(self):
        for change in ('day','states'):
            ns,calls,_=self.open();ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,0))
            if change=='day': message=snapshot_reply(ns,1,day='2026-10-29')
            else: message=snapshot_reply(ns,0,state=1)
            ns['qqtUpdatePetCodexMessage'](message)
            self.assertFalse(ns['qqtPetCodexPending']);self.assertFalse(ns['qqtPetCodexComplete'])

    def test_account_switch_closes_and_clears_good_and_pending_data(self):
        ns,calls,_=self.open()
        for page in range(6): ns['qqtUpdatePetCodexMessage'](snapshot_reply(ns,page,state=2))
        ns['qqtPetCodexRefresh']();ns['GetLocalUin']=lambda:1000002;ns['qqtPetCodexPump']()
        self.assertFalse(ns['qqtPetCodexVisible']);self.assertFalse(ns['qqtPetCodexStates'])
        self.assertFalse(ns['qqtPetCodexIncoming']);self.assertFalse(ns['qqtPetCodexSnapshot'])

    def test_repeated_clicks_no_parallel_requests_and_old_server_explicit_error(self):
        ns,calls,_=self.open();calls.clear()
        for unused in range(50): ns['qqtPetCodexRefresh']()
        self.assertFalse([c for c in calls if c[0]=='feature'])
        ns['qqtUpdatePetCodexMessage']('宠物图鉴读取失败：查询格式无效。')
        self.assertIn('请更新服务端',ns['qqtPetCodexError'])


if __name__=='__main__':unittest.main()

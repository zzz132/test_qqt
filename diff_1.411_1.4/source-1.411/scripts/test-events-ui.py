"""Behavior tests for the real events payload (native API recording doubles).

This is not a real-client mouse/screenshot acceptance substitute. The separate
Python 2.3 gate executes the same transitions in the pinned retail interpreter.
"""
from pathlib import Path
from types import SimpleNamespace
import ast
import io
import hashlib
import json
import sys
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]

# Native class rectangles read from retail uiMain.pyc; memberBtn is hidden.
RETAIL_GUIDE_RECTS = dict(tradeBtn=(5,1,102,31),socialityBtn=(142,-2,84,39),
    taskBtn=(252,-2,84,39),memberBtn=(362,-2,84,39),infoBtn=(472,-2,84,39),
    PetBtn=(582,-2,84,39),menuBtn=(691,1,90,31))



def texthex(value):
    return value.encode('gbk').hex()


class EventsUI(unittest.TestCase):
    def setUp(self):
        self.scene='selRoom';self.account=1000001
        self.sent=[];self.text={};self.shown={};self.created=[];self.started=[];self.configured=[]
        self.colors={};self.captured=[];self.focused=[];self.enabled={};self.images={};self.messages=[]
        self.room_chat_calls=[];self.feature_calls=[];self.chat_resets=[]
        self.native_status=(2,4,35500,0,0,0)
        class Widget: rect=(0,0,84,31)
        class Static: pass
        guide=SimpleNamespace(children=SimpleNamespace(**{name:type(name,(Widget,),{}) for name in ('tradeBtn','socialityBtn','taskBtn','memberBtn','infoBtn','PetBtn','menuBtn')}))
        for name,rect in RETAIL_GUIDE_RECTS.items():getattr(guide.children,name).rect=rect
        guide.children.memberBtn.visible=0
        native=SimpleNamespace(contest_configure=lambda *a:self.configured.append(a) or 1,
            contest_status=lambda:self.native_status,screen_start=lambda *a:self.started.append(a) or 1,
            screen_stop=lambda:None,screen_status=lambda:(1,2,50,0),
            feature_command=lambda kind,value:self.feature_calls.append((kind,value)) or self.sent.append(value) or 1)
        self.native=native
        modules=patch.dict(sys.modules,{'qqtfeatures':native})
        modules.start();self.addCleanup(modules.stop)
        self.ns=dict(long=int,TButton=Widget,TDlg=Widget,TLabel=Widget,Static=Static,dt_center=1,dt_vcenter=2,
            UI=SimpleNamespace(children=SimpleNamespace(guideBar=guide)),qqtNativeFeatures=native,
            qqtScreenSupported=lambda:True,qqtAdventureNoticeReady=lambda:True,
            RoomChat=lambda *args:self.room_chat_calls.append(args),
            SectionChat=lambda *args:self.chat_resets.append(args),
            SetWisperPlayer=lambda *a:None,GetLocalUin=lambda:self.account,Win_GetCurScreen=lambda:self.scene,
            Win_SetDrawColor=lambda path,*color:self.colors.__setitem__(path,color),Win_SetText=lambda path,value:self.text.__setitem__(path,value),Win_ShowWidget=lambda path,value:self.shown.__setitem__(path,value),
            Win_SetImg=lambda path,value:self.images.__setitem__(path,value),Win_EnableWidget=lambda path,value:self.enabled.__setitem__(path,bool(value)),
            Win_SetFocus=lambda *a:self.focused.append(a),ui_setCapture=lambda value:self.captured.append(value),Win_SetCapture=lambda value:self.captured.append(value),
            Win_IsEnabled=lambda *a:True,CreateRoom=lambda *a:self.created.append(a),UserReady=lambda *a:self.started.append(a),
            qqtScreenClearRoster=lambda:None,qqtScreenViewing=0,qqtScreenPending=0,qqtScreenClose=lambda:None,
            ui_msgBox=lambda *a:None,Win_ShowMsgBox=lambda *a:self.messages.append(a))
        # Use the production spectator command router, not a sender double:
        # its screen-only allowlist must not silently swallow event controls.
        spectator=ROOT/'scripts/feature-ui/spectator_fragment.py'
        declaration=next(node for node in ast.parse(spectator.read_text(encoding='utf-8')).body
            if isinstance(node,ast.FunctionDef) and node.name=='qqtScreenCommand')
        exec(compile(ast.Module(body=[declaration],type_ignores=[]),str(spectator),'exec'),self.ns)
        for name in ('feature_commands_fragment.py','events_fragment.py'):
            source=ROOT/'scripts/feature-ui'/name
            exec(compile(source.read_text(encoding='utf-8'),str(source),'exec'),self.ns)
        self.check_assets=self.ns['qqtEventCheckAssets']
        self.unhex=self.ns['qqtEventUnhex']
        # Tests use Unicode captions; retail tests exercise the byte decoder.
        self.ns['qqtEventUnhex']=lambda value:bytes.fromhex(value).decode('gbk') if value else ''
        self.ns['qqtEventCheckAssets']=lambda:''
        self.ns['qqtEventMaps']=[(1649,'永冬之巅'),(17,'迷失森林')]
        self.ns['qqtEventMapsReady']=1
        self.ns['qqtEventMap']=1649
        self.ns['qqtEventPump'](0)

    def receipt(self,body,source=0,uin=None):
        if uin is None: uin=self.account
        return self.ns['qqtReceiveEvent']('系统',source,'QQT_EVENT|%d|%s'%(uin,body))

    def click(self,name):
        return getattr(self.ns['QQTEventPanel'].children,name)().OnClick()

    def request(self,source='best'):
        self.ns['qqtEventListSelect'](source)
        return self.ns['qqtEventRequestStamp']

    def frame(self,kind,*fields,stamp=None):
        if stamp is None: stamp=self.ns['qqtEventRequestStamp']
        return self.receipt('|'.join((kind,)+tuple(stamp)+tuple(str(f) for f in fields)))

    def row(self,rank=1,run=None,uin=None,name='玩家',map_id=None,elapsed=65000,damage=0,status='cleared',info='true',video='true',pending=0,date='2026-10-10 10:04',hp=1400,tier=7,role=2,replay='verified',rule='contest-v1'):
        if run is None: run='a'*32
        if uin is None: uin=self.account
        if map_id is None: map_id=self.ns['qqtEventMap']
        return [rank,run,uin,texthex(name),map_id,elapsed,2,damage,status,info,video,pending,date,hp,tier,role,replay,texthex(rule),'2026-10-10 10:03']

    def begin(self,count=1,total=None,more=False,pending=0,stamp=None):
        if total is None:total=count
        self.frame('LIST2',total,str(more).lower(),count,10,pending,stamp=stamp)

    def commit(self,rows=None,state='ranked',mine=None,pending=None,my_pending=None,total=None,more=False):
        if rows is None:rows=[self.row()]
        self.begin(len(rows),total,more,int(pending is not None))
        for row in rows:self.frame('ROW2',*row)
        if pending:self.frame('PENDING2',*pending,'missing_recording')
        if mine is None:
            mine=rows[0] if rows else self.row(rank=0,run='',map_id=0,hp=0,tier=-1,replay='missing')
        self.frame('MYBEST2',state,*mine)
        if my_pending:self.frame('MYPENDING2','missing_recording',*my_pending)
        self.frame('ENDLIST2',len(rows),int(pending is not None))

    def test_first_open_account_reset_keeps_query_token_and_maps_do_not_spend_attempts(self):
        self.ns['qqtEventAccount']=0
        self.ns['qqtEventOpen']()
        token=self.ns['qqtEventRequestToken']
        self.assertTrue(token)
        self.assertTrue(self.shown['UI.qqtEvents'])
        self.assertIn('/qqt events sync',self.sent)
        self.commit()
        self.assertEqual(len(self.ns['qqtEventRows']),1)
        self.assertEqual(self.ns['qqtEventUsed'],0)
        self.ns['qqtEventPump'](1)
        self.assertFalse(self.ns['qqtEventLoading'])

    def test_room_event_controls_use_shared_native_command_without_human_chat(self):
        self.scene='room'
        self.assertEqual(self.ns['qqtEventSend']('status'),1)
        self.assertEqual(self.feature_calls,[(1,'/qqt events status')])
        self.assertEqual(self.room_chat_calls,[])
        self.assertEqual(self.chat_resets,[])

    def test_lobby_and_game_event_controls_reach_native_sender_with_real_screen_router(self):
        self.assertEqual(self.ns['qqtScreenCommand']('/qqt events prepare damage 1650'),0)
        self.assertEqual(self.feature_calls,[])
        self.ns['qqtEventOpen']()
        self.assertIn((0,'/qqt events sync'),self.feature_calls)
        self.assertIn((0,'/qqt events maps'),self.feature_calls)
        self.click('damage');self.click('start')
        self.assertEqual(self.feature_calls[-1],(0,'/qqt events prepare damage 1650'))
        self.scene='game'
        self.assertEqual(self.ns['qqtEventSend']('attest %s 4 35500 0'%('a'*32)),1)
        self.assertEqual(self.feature_calls[-1],(0,'/qqt events attest %s 4 35500 0'%('a'*32)))
        self.assertEqual(self.room_chat_calls,[])
        self.assertEqual(self.chat_resets,[])

    def test_failed_lobby_sender_reports_failure_without_human_chat_fallback(self):
        del self.native.feature_command
        self.assertEqual(self.ns['qqtEventSend']('sync'),0)
        self.ns['qqtEventRefresh']()
        self.assertFalse(self.ns['qqtEventLoading'])
        self.assertIn('尚未准备好',self.ns['qqtEventLoadError'])
        self.assertEqual(self.sent,[])
        self.assertEqual(self.room_chat_calls,[])

    def test_settlement_attestation_retries_only_unsent_damage_summary(self):
        self.ns['qqtEventRun']='a'*32
        self.ns['qqtEventRunKind']='damage'
        self.ns['qqtEventFlush']=1
        send=self.native.feature_command
        self.native.feature_command=lambda *args:0
        self.ns['qqtEventPump'](50)
        self.assertFalse(self.ns['qqtEventFinalSent'])
        self.native.feature_command=send
        self.ns['qqtEventPump'](50)
        self.assertTrue(self.ns['qqtEventFinalSent'])
        self.ns['qqtEventPump'](50)
        self.assertEqual(sum('attest ' in value for value in self.sent),1)

    def test_old_native_module_has_no_room_event_chat_fallback(self):
        self.scene='room'
        del self.native.feature_command
        self.assertEqual(self.ns['qqtEventSend']('status'),0)
        self.ns['qqtEventRefresh']()
        self.assertFalse(self.ns['qqtEventLoading'])
        self.assertEqual(self.ns['qqtEventRequestToken'],'')
        self.assertIn('尚未准备好',self.ns['qqtEventLoadError'])
        self.assertEqual(self.feature_calls,[])
        self.assertEqual(self.room_chat_calls,[])
        self.assertEqual(self.sent,[])

    def test_private_receipts_reject_other_accounts_and_player_system_spoofing(self):
        self.assertEqual(self.receipt('STATUS|2|30|old|old',source=7),0)
        self.assertEqual(self.receipt('STATUS|2|30|old|old',uin=9),1)
        self.assertEqual(self.ns['qqtEventUsed'],0)
        self.receipt('STATUS|2|30|old|old')
        self.assertEqual((self.ns['qqtEventUsed'],self.ns['qqtEventBonus']),(2,30))
        self.assertIn('昨日奖励：已生效',self.text['UI.qqtEvents.today'])
        self.assertNotIn('%',''.join(self.text.values()))

    def test_tagged_list_commits_rows_and_my_best_together_only_at_end(self):
        self.request();self.begin();self.frame('ROW2',*self.row())
        self.assertEqual(self.ns['qqtEventRows'],[])
        self.assertIsNone(self.ns['qqtEventBest'])
        self.frame('MYBEST2','ranked',*self.row())
        self.assertTrue(self.ns['qqtEventLoading'])
        self.frame('ENDLIST2',1,0)
        self.assertFalse(self.ns['qqtEventLoading'])
        self.assertEqual(self.ns['qqtEventRows'][0][1],'a'*32)
        self.assertIn('第 1 名',self.text['UI.qqtEvents.personal'])
        self.assertEqual(self.text['UI.qqtEvents.row0.rank'],'1')

    def test_fast_map_switch_drops_all_old_frames_including_errors_and_my_best(self):
        old=self.request();self.begin(stamp=old)
        self.ns['qqtEventChooseMap'](1)
        new=self.ns['qqtEventRequestStamp']
        old_row=self.row(map_id=1649)
        for kind,fields in [('ROW2',old_row),('MYBEST2',['ranked']+old_row),('ENDLIST2',[1,0]),('ERR2',['unavailable',texthex('旧错误')])]:
            self.frame(kind,*fields,stamp=old)
        self.assertEqual(self.ns['qqtEventRequestStamp'],new)
        self.assertTrue(self.ns['qqtEventLoading']);self.assertEqual(self.ns['qqtEventLoadError'],'')
        self.commit(rows=[self.row(map_id=17,run='b'*32)])
        self.assertEqual(self.ns['qqtEventRows'][0][4],17)
        self.frame('LIST2',1,'false',1,10,0,stamp=old)
        self.assertEqual(self.ns['qqtEventRows'][0][1],'b'*32)

    def test_source_page_and_mode_are_part_of_stamp_even_with_matching_token(self):
        stamp=self.request()
        for index,value in [(1,'board'),(2,'lowtier'),(3,'17'),(4,'1')]:
            bad=list(stamp);bad[index]=value
            self.begin(stamp=bad)
            self.assertIsNone(self.ns['qqtEventStage'])
        self.commit();self.assertFalse(self.ns['qqtEventLoading'])

    def test_legacy_untagged_list_and_rows_do_not_overwrite_v2(self):
        self.request();self.commit()
        original=list(self.ns['qqtEventRows'])
        self.receipt('LIST|board|0|1')
        self.receipt('ROW|1|%s|1000001|61|1649|12|2|0|cleared|true|true|0'%('b'*32))
        self.assertEqual(self.ns['qqtEventRows'],original)

    def test_timeout_unlocks_and_expired_response_cannot_return(self):
        stamp=self.request();self.begin();self.frame('ROW2',*self.row())
        self.ns['qqtEventPump'](10001)
        self.assertFalse(self.ns['qqtEventLoading'])
        self.assertEqual(self.ns['qqtEventRequestToken'],'')
        self.assertIn('读取超时',self.text['UI.qqtEvents.stateText'])
        self.assertTrue(self.enabled['UI.qqtEvents.refresh'])
        self.frame('MYBEST2','ranked',*self.row(),stamp=stamp);self.frame('ENDLIST2',1,0,stamp=stamp)
        self.assertEqual(self.ns['qqtEventRows'],[])
        self.click('refresh');self.commit()
        self.assertEqual(self.ns['qqtEventLoadError'],'')

    def test_current_error_is_recoverable_without_automatic_polling(self):
        self.request();self.frame('ERR2','verifying',texthex('历史录像正在核验，请稍后刷新'))
        self.assertFalse(self.ns['qqtEventLoading'])
        self.assertIn('正在核验',self.text['UI.qqtEvents.stateText'])
        before=len(self.sent)
        for _ in range(50):self.ns['qqtEventPump'](100)
        self.assertEqual(len(self.sent),before)
        self.click('refresh');self.commit()
        self.assertFalse(self.shown['UI.qqtEvents.stateIcon'])

    def test_incomplete_or_excess_rows_are_not_committed(self):
        self.request();self.begin(2);self.frame('ROW2',*self.row())
        self.frame('MYBEST2','ranked',*self.row());self.frame('ENDLIST2',2,0)
        self.assertFalse(self.ns['qqtEventLoading']);self.assertEqual(self.ns['qqtEventRows'],[])
        self.request();self.begin(1);self.frame('ROW2',*self.row());self.frame('ROW2',*self.row(run='b'*32))
        self.assertIn('不完整',self.text['UI.qqtEvents.stateText'])

    def test_cross_map_row_and_invalid_flags_do_not_create_believable_results(self):
        for change in [('map_id',17),('info','maybe')]:
            self.request();self.begin();self.frame('ROW2',*self.row(**{change[0]:change[1]}))
            self.assertEqual(self.ns['qqtEventRows'],[])
            self.assertTrue(self.ns['qqtEventLoadError'])

    def test_uint64_damage_remains_exact_in_score_and_my_best(self):
        self.ns['qqtEventTabSelect']('damage');self.request()
        value=2**64-1
        self.commit(rows=[self.row(damage=value,elapsed=300000,status='timeout')])
        self.assertEqual(self.ns['qqtEventRows'][0][7],value)
        self.assertEqual(self.text['UI.qqtEvents.row0.score'],str(value))
        self.assertEqual(self.text['UI.qqtEvents.recordValue'],str(value))
        self.assertNotIn('e+',self.text['UI.qqtEvents.row0.score'])

    def test_low_hp_uses_server_locked_hp_and_time_and_labels_unknown_tier(self):
        self.ns['qqtEventTabSelect']('lowtier');self.request()
        self.commit(rows=[self.row(hp=1400,tier=7,elapsed=61234)])
        self.assertEqual(self.text['UI.qqtEvents.row0.score'],'1400 血 · 01:01.234')
        for tier in (-1,41):
            self.request('history');self.commit(rows=[self.row(hp=1400,tier=tier)],state='unknown_combat')
            self.assertIn('血档未知',self.text['UI.qqtEvents.row0.score'])
            self.assertNotIn('1400 血',self.text['UI.qqtEvents.row0.score'])
            self.assertIn('可信血档',self.text['UI.qqtEvents.personal'])

    def test_invalid_personal_states_cannot_appear_as_a_ranked_clear(self):
        for state,word in [('no_result','尚未挑战'),('not_cleared','尚未通关'),('running','进行中'),('incomplete','不完整'),('missing_recording','无法核验'),('corrupt_recording','损坏')]:
            self.request();row=self.row(rank=0,status='failed',replay='missing')
            self.commit(rows=[],state=state,mine=row)
            self.assertIn(word,self.text['UI.qqtEvents.personal'])
            self.assertNotIn('第 0 名',self.text['UI.qqtEvents.personal'])
            self.assertFalse(self.enabled['UI.qqtEvents.myBestReplay'])

    def test_failed_record_with_replay_is_not_offered_as_my_valid_best(self):
        self.request();failed=self.row(rank=0,status='failed',replay='verified')
        self.commit(rows=[],state='not_cleared',mine=failed)
        self.assertFalse(self.enabled['UI.qqtEvents.myBestReplay'])
        before=len(self.sent);self.click('myBestReplay');self.assertEqual(len(self.sent),before)
        self.assertIn('个人最佳录像',self.text['UI.qqtEvents.status'])

    def test_pending_champion_and_better_personal_candidate_never_replace_formal_row(self):
        self.request();good=self.row(rank=1,run='a'*32,elapsed=70000)
        candidate=self.row(rank=0,run='b'*32,elapsed=60000,replay='missing',pending=1)
        self.commit(rows=[good],mine=good,pending=candidate,my_pending=candidate)
        self.assertEqual([r[1] for r in self.ns['qqtEventRows']],['a'*32])
        self.assertEqual(self.ns['qqtEventBest'][1][1],'a'*32)
        self.assertIn('不占正式名次',self.text['UI.qqtEvents.pending'])
        self.assertIn('更优候选待核验',self.text['UI.qqtEvents.personal'])
        self.assertIn('录像缺失',self.text['UI.qqtEvents.pending'])
        self.assertIn('录像缺失',self.text['UI.qqtEvents.recordMeta'])
        self.click('myBestReplay')
        self.assertIn('replay2 '+'a'*32,self.sent[-1])

    def test_daily_status_and_latest_are_separate_from_all_time_best(self):
        self.request();self.commit(rows=[self.row(elapsed=60000)])
        best=self.ns['qqtEventBest']
        self.receipt('MYRANK|speedrun|%s|1649|12|ranked|65000|0|2|cleared'%('b'*32))
        self.receipt('LATEST|speedrun|%s|1649|failed|65000|0|1'%('b'*32))
        self.assertIn('第 12 名',self.text['UI.qqtEvents.today'])
        self.assertIn('失败',self.text['UI.qqtEvents.today'])
        self.assertIn('01:05.000',self.text['UI.qqtEvents.today'])
        self.assertEqual(self.ns['qqtEventBest'],best)
        self.assertEqual(self.text['UI.qqtEvents.recordValue'],'01:00.000')

    def test_pagination_is_bounded_and_refreshes_my_best_from_same_snapshot(self):
        self.request();self.commit(rows=[self.row(rank=1)],total=11,more=True)
        self.click('rowsNext')
        self.assertEqual(self.ns['qqtEventPage'],1)
        self.assertFalse(self.enabled['UI.qqtEvents.rowsNext'])
        self.commit(rows=[self.row(rank=11)],total=11,more=False,mine=self.row(rank=1))
        self.assertFalse(self.enabled['UI.qqtEvents.rowsNext'])
        before=len(self.sent);self.click('rowsNext');self.assertEqual(len(self.sent),before)
        self.assertIn('第 1 名',self.text['UI.qqtEvents.personal'])
        self.click('rowsPrev');self.assertEqual(self.ns['qqtEventPage'],0)

    def test_navigation_requests_one_list_not_status_flood(self):
        self.request();self.ns['qqtEventChooseMap'](1);self.ns['qqtEventTabSelect']('damage');self.ns['qqtEventListSelect']('board')
        self.assertEqual(sum(value.endswith(' status') for value in self.sent),0)
        self.assertEqual(sum(' list2 ' in value for value in self.sent),4)
        self.click('refresh');self.assertEqual(sum(value.endswith(' status') for value in self.sent),1)

    def test_map_paging_and_selection_preserve_filter_and_selected_skin(self):
        self.ns['qqtEventMaps']=[(100+i,'路线%d'%i) for i in range(10)]
        self.ns['qqtEventPageMaps'](1)
        self.assertTrue(self.shown['UI.qqtEvents.map0']);self.assertTrue(self.shown['UI.qqtEvents.map1'])
        self.assertFalse(self.shown['UI.qqtEvents.map4'])
        self.ns['qqtEventChooseMap'](1)
        self.assertEqual(self.ns['qqtEventMap'],107)
        self.assertEqual(self.images['UI.qqtEvents.map1'],'object/ui/task/qqt_events_map_selected.img')
        self.ns['qqtEventPageMaps'](100);self.assertEqual(self.ns['qqtEventMapPage'],1)

    def test_selected_player_history_uses_nickname_and_internal_id_only_in_request(self):
        self.request();self.commit(rows=[self.row(uin=2222222,name='海风')])
        self.click('row0');self.click('playerHistory')
        self.assertTrue(self.sent[-1].endswith(' 2222222'))
        self.assertIn('海风',self.ns['qqtEventHistoryName'])
        self.assertNotIn('2222222',''.join(self.text.values()))
        self.click('history');self.assertEqual(self.ns['qqtEventHistoryUin'],self.account)
        self.assertEqual(self.ns['qqtEventHistoryName'],'我的挑战记录')

    def test_replay_requires_same_run_and_token_and_returns_to_events(self):
        self.ns['qqtEventOpen']();self.commit();self.click('row0');self.click('replay')
        token=self.ns['qqtEventReplayToken'];run='a'*32
        for bad_token,bad_run in [('old',run),(token,'b'*32)]:
            self.receipt('VIEW2|%s|%s|%s|8000|65000|%s'%(bad_token,bad_run,'f'*64,texthex('玩家')))
        self.assertEqual(self.started,[])
        self.receipt('VIEW2|%s|%s|%s|8000|65000|%s'%(token,run,'f'*64,texthex('玩家')))
        self.assertEqual(self.started[-1],('f'*64,2,8000))
        self.assertEqual(self.ns['qqtScreenViewing'],-1)
        self.assertFalse(self.shown['UI.qqtEvents'])
        self.assertTrue(self.shown['UI.qqtSpectator'])
        self.ns['qqtScreenClose']();self.assertTrue(self.shown['UI.qqtEvents'])

    def start_data_replay(self):
        self.replay_state=(-1,-1,0,0,0)
        self.native.screen_replay_status=lambda:self.replay_state
        self.ns['qqtEventOpen']();self.commit();self.click('row0');self.click('replay')
        token=self.ns['qqtEventReplayToken']
        self.receipt('VIEW2|%s|%s|%s|8000|65000|%s|server-data-v1' %
                     (token,'a'*32,'f'*64,texthex('玩家')))
        self.assertEqual(self.ns['qqtEventReplayFormat'],'server-data-v1')
        self.assertTrue(self.shown['UI.qqtSpectator'])

    def test_data_replay_uses_native_progress_and_terminal_ack_not_clock(self):
        self.start_data_replay()
        self.assertIn('数据重建（示意）',self.text['UI.qqtSpectator.title'])
        for unused in range(10): self.ns['qqtEventPump'](65000)
        self.assertEqual(self.ns['qqtEventReplayTick'],0)
        self.assertNotIn('回放结束',self.text['UI.qqtSpectator.status'])
        self.replay_state=(1,2,15000,65000,3)
        self.ns['qqtEventPump'](65000)
        self.assertEqual(self.ns['qqtEventReplayTick'],15000)
        self.assertIn('播放中',self.text['UI.qqtSpectator.status'])
        self.replay_state=(2,2,65000,65000,8)
        self.ns['qqtEventPump'](0)
        self.assertIn('服务端已确认',self.text['UI.qqtSpectator.status'])

    def test_old_peer_frames_never_synthesize_replay_completion(self):
        self.ns['qqtEventOpen']();self.commit();self.click('row0');self.click('replay')
        token=self.ns['qqtEventReplayToken']
        self.receipt('VIEW2|%s|%s|%s|8000|65000|%s' % (token,'a'*32,'f'*64,texthex('玩家')))
        self.ns['qqtEventPump'](999999)
        self.assertIn('已收 50 帧',self.text['UI.qqtSpectator.status'])
        self.assertNotIn('回放结束',self.text['UI.qqtSpectator.status'])
        self.native.screen_status=lambda:(0,3,50,60000)
        self.ns['qqtEventPump'](999999)
        self.assertIn('未确认完成',self.text['UI.qqtSpectator.status'])

    def test_data_replay_rejects_unpaired_native_and_unknown_format(self):
        for suffix in ('server-data-v1','future-format'):
            self.ns['qqtEventOpen']();self.commit();self.click('row0');self.click('replay')
            token=self.ns['qqtEventReplayToken']
            self.receipt('VIEW2|%s|%s|%s|8000|65000|%s|%s' % (token,'a'*32,'f'*64,texthex('玩家'),suffix))
            self.assertFalse(self.started)
            self.assertIn('更新配套客户端',self.text['UI.qqtEvents.status'])
            self.assertFalse(self.ns['qqtEventReplay'])

    def test_data_replay_incomplete_and_failed_are_terminal_messages(self):
        self.start_data_replay()
        for status,word in ((3,'不完整'),(4,'播放失败')):
            self.replay_state=(status,2,15000,65000,3)
            self.ns['qqtEventPump'](0)
            self.assertIn(word,self.text['UI.qqtSpectator.status'])
            self.assertNotIn('回放结束',self.text['UI.qqtSpectator.status'])
        self.ns['qqtScreenClose']()
        self.assertTrue(self.shown['UI.qqtEvents'])

    def test_data_replay_wrong_format_duration_or_unacknowledged_terminal_stops(self):
        for raw in ((2,1,65000,65000,8),(2,2,64999,65000,8),(2,2,65000,65000,0),(1,2,15000,66000,3)):
            self.start_data_replay()
            self.replay_state=raw
            self.ns['qqtEventPump'](0)
            self.assertIn('与请求不符',self.text['UI.qqtSpectator.status'])
            self.assertNotIn('回放结束',self.text['UI.qqtSpectator.status'])

    def test_data_replay_account_switch_stops_native_and_hides_view(self):
        self.start_data_replay()
        stops=[];self.native.screen_stop=lambda:stops.append(1)
        self.account+=1
        self.ns['qqtEventPump'](1)
        self.assertEqual(stops,[1])
        self.assertFalse(self.shown['UI.qqtSpectator'])
        self.assertFalse(self.ns['qqtEventReplay'])

    def test_data_terminal_without_image_is_distinct_from_incomplete_evidence(self):
        for data,state,word in ((1,'complete','数据记录完整'),(0,'incomplete','不会一直等待录像上传'),(0,'failed','不会一直等待录像上传')):
            run=('%032x' % (data+len(self.messages)+len(self.sent)+1))
            self.ns['qqtEventRun']=run
            self.receipt('END|%s|cleared|65000|2|0|false|true|%d|%s' % (run,data,state))
            self.assertIn(word,self.ns['qqtEventFinishLabel'])
            self.assertNotIn('候选须等待核验',self.ns['qqtEventFinishLabel'])

    def test_data_replay_duration_malformed_clears_request_immediately(self):
        self.native.screen_replay_status=lambda:(-1,-1,0,0,0)
        self.request();self.commit();self.click('row0');self.click('replay')
        token=self.ns['qqtEventReplayToken']
        self.receipt('VIEW2|%s|%s|%s|8000|bad|%s|server-data-v1' % (token,'a'*32,'f'*64,texthex('玩家')))
        self.assertFalse(self.started)
        self.assertFalse(self.ns['qqtEventReplayToken'])
        self.assertIn('信息不完整',self.text['UI.qqtEvents.status'])

    def test_map_change_cancels_pending_replay_and_old_view_cannot_open(self):
        self.request();self.commit();self.click('row0');self.click('replay')
        token=self.ns['qqtEventReplayToken'];self.ns['qqtEventChooseMap'](1)
        self.receipt('VIEW2|%s|%s|%s|8000|65000|%s'%(token,'a'*32,'f'*64,texthex('玩家')))
        self.assertEqual(self.started,[]);self.assertEqual(self.ns['qqtEventReplayToken'],'')

    def test_replay_timeout_error_and_missing_corrupt_states_are_recoverable(self):
        self.request();self.commit();self.click('row0');self.click('replay')
        self.ns['qqtEventPump'](10001)
        self.assertEqual(self.ns['qqtEventReplayToken'],'');self.assertIn('超时',self.text['UI.qqtEvents.status'])
        self.click('replay');token=self.ns['qqtEventReplayToken']
        self.receipt('REPLAYERR2|%s|%s|%s'%(token,'a'*32,texthex('录像损坏')))
        self.assertIn('损坏',self.text['UI.qqtEvents.status']);self.assertTrue(self.enabled['UI.qqtEvents.replay'])
        for state in ('missing','partial','corrupt','unavailable'):
            self.request();self.commit(rows=[self.row(replay=state)]);self.click('row0')
            self.assertFalse(self.enabled['UI.qqtEvents.replay'])
            before=len(self.sent);self.click('replay');self.assertEqual(len(self.sent),before)

    def test_publication_is_explicit_and_does_not_invent_new_best(self):
        self.request('history');self.commit();best=self.ns['qqtEventBest']
        self.click('row0');self.click('publish')
        self.assertNotIn('/qqt events select '+'a'*32,self.sent)
        self.ns['qqtEventFinishChoice'](0)
        self.assertNotIn('/qqt events select '+'a'*32,self.sent)
        self.click('publish');self.ns['qqtEventFinishChoice'](1)
        self.assertEqual(self.sent[-1],'/qqt events select '+'a'*32)
        self.assertEqual(self.ns['qqtEventList'],'history');self.assertEqual(self.ns['qqtEventBest'],best)
        self.receipt('SELECTED|'+'a'*32)
        self.assertEqual(self.ns['qqtEventList'],'board')
        self.assertIn(' list2 board ',self.sent[-1])

    def test_foreign_or_running_records_cannot_be_published(self):
        for row in [self.row(uin=2),self.row(status='running')]:
            self.request('history');self.commit(rows=[row]);self.click('row0')
            self.assertFalse(self.enabled['UI.qqtEvents.publish'])
            before=len(self.sent);self.click('publish');self.assertEqual(len(self.sent),before)

    def test_start_end_flush_attempts_and_result_dialog_survive_scene_changes(self):
        self.ns['qqtEventOpen']();self.click('start')
        self.assertEqual(self.sent[-1],'/qqt events prepare speedrun 1649')
        self.receipt('ARMED|speedrun|1649');self.assertEqual(self.created,[('',2,2,'')])
        self.assertEqual(self.ns['qqtEventUsed'],0)
        self.scene='room';self.ns['qqtEventPump'](300);self.assertEqual(self.started,[(0,)])
        run='b'*32;self.receipt('BEGIN|%s|damage|1650'%run)
        self.assertEqual(self.configured[-1],(run,2))
        self.scene='game';self.ns['qqtEventPump'](50)
        self.scene='room';self.ns['qqtEventPump'](50)
        self.assertEqual(self.sent[-1],'/qqt events attest %s 4 35500 0'%run)
        self.ns['qqtEventPump'](50);self.assertEqual(sum('attest ' in value for value in self.sent),1)
        self.receipt('END|%s|timeout|300000|0|35500|true|true'%run)
        self.assertTrue(self.shown['UI.qqtEventFinish'])
        self.assertEqual(self.ns['qqtEventRun'],'');self.assertFalse(self.ns['qqtEventItemsLocked'])
        self.shown['UI.qqtEventFinish']=0;self.scene='selRoom';self.ns['qqtEventPump'](50)
        self.assertTrue(self.shown['UI.qqtEventFinish'])
        self.ns['qqtEventFinishChoice'](0);self.assertEqual(self.captured[-1],'UI')

    def test_challenge_prepare_is_single_flight_until_its_matching_reply(self):
        self.ns['qqtEventOpen']();self.click('start');self.click('start')
        self.assertEqual(sum(' prepare ' in value for value in self.sent),1)
        self.assertFalse(self.enabled['UI.qqtEvents.start'])
        self.receipt('ARMED|damage|1650')
        self.assertEqual(self.created,[])
        self.receipt('ARMED|speedrun|1649');self.receipt('ARMED|speedrun|1649')
        self.assertEqual(self.created,[('',2,2,'')])

    def test_unsolicited_or_cancelled_start_receipt_does_not_create_ordinary_room(self):
        self.ns['qqtEventOpen']();self.receipt('ARMED|speedrun|1649')
        self.assertEqual(self.created,[])
        self.click('start');self.ns['qqtEventClose']()
        self.assertIn('/qqt events cancel',self.sent)
        self.receipt('ARMED|speedrun|1649')
        self.assertEqual(self.created,[])

    def test_old_completion_cannot_stop_a_new_damage_run(self):
        old,new='a'*32,'b'*32
        self.receipt('BEGIN|%s|damage|1650'%new)
        self.scene='game'
        self.receipt('END|%s|timeout|300000|0|35500|true|true'%old)
        self.assertEqual(self.ns['qqtEventRun'],new)
        self.assertEqual(self.configured[-1],(new,2))
        self.assertIsNone(self.ns['qqtEventPendingEnd'])

    def test_pending_prepare_timeout_cancels_and_restores_start(self):
        self.ns['qqtEventOpen']();self.click('start')
        self.ns['qqtEventPump'](10000)
        self.assertIsNone(self.ns['qqtEventPreparing'])
        self.assertIn('/qqt events cancel',self.sent)
        self.assertTrue(self.enabled['UI.qqtEvents.start'])
        self.assertIn('准备挑战超时',self.text['UI.qqtEvents.status'])
        self.receipt('ARMED|speedrun|1649')
        self.assertEqual(self.created,[])

    def test_damage_hud_updates_only_changed_values_and_hides_on_room_return(self):
        self.scene='game';run='f'*32
        self.native_status=(2,4,123,2,7,0)
        self.receipt('BEGIN|%s|damage|1650'%run)
        self.ns['qqtEventPump'](250)
        self.assertTrue(self.shown['UI.qqtEventLive'])
        self.assertEqual(self.text['UI.qqtEventLive.value'],'累计伤害 4294967419')
        self.assertIn('7',self.text['UI.qqtEventLive.note'])
        self.assertEqual(self.captured,[])
        writes=[];set_text=self.ns['Win_SetText']
        self.ns['Win_SetText']=lambda path,value:writes.append((path,value)) or set_text(path,value)
        self.ns['qqtEventPump'](250)
        self.assertEqual([p for p,v in writes if p.startswith('UI.qqtEventLive')],[])
        self.native_status=(2,5,123,2,0,1)
        self.ns['qqtEventPump'](250)
        self.assertIn('不完整',self.text['UI.qqtEventLive.note'])
        self.scene='room';self.ns['qqtEventPump'](250)
        self.assertFalse(self.shown['UI.qqtEventLive'])

    def test_flush_receipt_waits_for_queue_and_resends_only_changed_summary(self):
        run='d'*32;self.scene='game'
        self.receipt('BEGIN|%s|damage|1650'%run)
        self.native_status=(2,4,35500,0,1,0)
        self.receipt('FLUSH|'+'e'*32)
        self.assertFalse(self.ns['qqtEventFlush'])
        self.receipt('FLUSH|'+run);self.ns['qqtEventPump'](50)
        self.assertFalse(any(' attest ' in value for value in self.sent))
        self.native_status=(2,4,35500,0,0,0);self.ns['qqtEventPump'](50)
        self.assertTrue(self.ns['qqtEventFinalSent'])
        # Read-only current recovery must preserve the queue's attestation state.
        self.receipt('BEGIN|%s|damage|1650'%run);self.ns['qqtEventPump'](50)
        self.assertEqual(sum(' attest ' in value for value in self.sent),1)
        self.native_status=(2,5,35600,0,0,0);self.ns['qqtEventPump'](50)
        self.assertEqual(self.sent[-1],'/qqt events attest %s 5 35600 0'%run)
        self.assertEqual(sum(' attest ' in value for value in self.sent),2)
        self.receipt('ACK|'+run)
        self.assertIn('正在保存',self.text['UI.qqtEvents.status'])
        end='END|%s|timeout|300000|0|35600|true|true'%run
        self.receipt(end);count=len(self.configured)
        self.receipt(end);self.receipt('BEGIN|%s|damage|1650'%run)
        self.assertEqual(len(self.configured),count)
        self.assertEqual(self.ns['qqtEventRun'],'')

    def test_missing_begin_recovery_is_bounded_read_only_and_stops_when_confirmed(self):
        self.ns['qqtEventOpen']();self.click('start')
        self.receipt('ARMED|speedrun|1649')
        self.scene='room';self.ns['qqtEventPump'](300)
        self.scene='game'
        for elapsed in (50,2000,2000,2000,2000,2000): self.ns['qqtEventPump'](elapsed)
        self.assertEqual(sum(value=='/qqt events current' for value in self.sent),3)
        self.assertEqual(sum(' prepare ' in value for value in self.sent),1)
        self.assertEqual(len(self.created),1)
        self.assertFalse(self.ns['qqtEventExpectBegin'])
        self.receipt('BEGIN|%s|speedrun|1649'%('a'*32))
        self.ns['qqtEventPump'](5000)
        self.assertEqual(sum(value=='/qqt events current' for value in self.sent),3)

    def test_end_in_game_waits_for_room_and_does_not_invent_a_result_row(self):
        run='c'*32;self.receipt('BEGIN|%s|lowtier|1649'%run)
        self.scene='game';self.receipt('END|%s|failed|65000|1|0|false|false'%run)
        self.assertIsNotNone(self.ns['qqtEventPendingEnd']);self.assertEqual(self.ns['qqtEventRows'],[])
        self.assertFalse(self.shown.get('UI.qqtEventFinish',False))
        self.scene='room';self.ns['qqtEventPump'](1)
        self.assertIsNone(self.ns['qqtEventPendingEnd']);self.assertTrue(self.shown['UI.qqtEventFinish'])
        self.assertIn('未通关',self.text['UI.qqtEventFinish.message'])
        self.assertIn('信息记录不完整',self.text['UI.qqtEventFinish.message'])
        self.assertIn(' list2 history lowtier 1649 ',self.sent[-1])

    def test_low_tier_has_independent_attempt_gate_and_ranked_remains_disabled(self):
        self.receipt('STATUS|3|30|speed|damage');self.receipt('ALLOWANCE|lowtier|0|')
        self.ns['qqtEventTabSelect']('lowtier');self.click('start')
        self.assertEqual(self.sent[-1],'/qqt events prepare lowtier 1649')
        self.receipt('ALLOWANCE|lowtier|3|');before=len(self.sent);self.click('start')
        self.assertEqual(before,len(self.sent));self.assertFalse(self.enabled['UI.qqtEvents.start'])
        self.ns['qqtEventCancelStart']()
        self.click('ranked');before=len(self.sent);self.click('start');self.click('best')
        self.assertEqual(before,len(self.sent));self.assertIn('尚未开放',self.text['UI.qqtEvents.stateText'])

    def test_item_lock_only_covers_events_and_restores_normal_play(self):
        for token,mode in zip(('d','e','f'),('speedrun','damage','lowtier')):
            self.scene='game';self.receipt('BEGIN|%s|%s|1649'%(token*32,mode))
            self.assertFalse(self.enabled['UI.game.statusBar'])
            self.assertTrue(self.shown['UI.qqtEventItemNotice'])
            self.receipt('END|%s|cleared|65000|2|0|true|true'%(token*32))
            self.assertTrue(self.enabled['UI.game.statusBar']);self.assertFalse(self.shown['UI.qqtEventItemNotice'])

    def test_close_escape_reopen_and_account_change_drop_hidden_capture_and_old_data(self):
        for _ in range(3):
            self.ns['qqtEventOpen']();stamp=self.ns['qqtEventRequestStamp']
            self.ns['QQTEventPanel'].OnEscape()
            self.assertFalse(self.ns['qqtEventVisible']);self.assertEqual(self.captured[-1],'UI')
            self.assertEqual(self.ns['qqtEventRequestToken'],'')
            self.frame('LIST2',0,'false',0,10,0,stamp=stamp)
            self.assertIsNone(self.ns['qqtEventStage'])
        self.ns['qqtEventOpen']();self.commit()
        self.account+=1;self.ns['qqtEventPump'](0)
        self.assertIsNone(self.ns['qqtEventBest']);self.assertEqual(self.ns['qqtEventRows'],[])
        self.assertEqual(self.ns['qqtEventHistoryUin'],self.account)
        self.assertFalse(self.ns['qqtEventVisible'])

    def test_account_change_with_only_finish_visible_returns_capture_to_root(self):
        self.ns['qqtEventOpen']();self.click('start')
        self.receipt('ARMED|speedrun|1649')
        self.scene='room';self.ns['qqtEventPump'](300)
        run='e'*32
        self.receipt('BEGIN|%s|speedrun|1649'%run)
        self.receipt('END|%s|cleared|65000|2|0|true|true'%run)
        self.assertFalse(self.ns['qqtEventVisible'])
        self.assertTrue(self.shown['UI.qqtEventFinish'])
        self.assertEqual(self.captured[-1],'UI.qqtEventFinish')
        self.account+=1;self.scene='login';self.ns['qqtEventPump'](0)
        self.assertFalse(self.shown['UI.qqtEventFinish'])
        self.assertIsNone(self.ns['qqtEventFinish'])
        self.assertIsNone(self.ns['qqtEventPendingEnd'])
        self.assertEqual(self.captured[-1],'UI')
        self.assertEqual(self.focused[-1],('UI.login',))
        self.scene='selRoom';self.ns['qqtEventPump'](1)
        self.assertFalse(self.shown['UI.qqtEventFinish'])
        self.assertNotIn('/qqt events select '+run,self.sent)

    def test_missing_resources_are_diagnosed_when_client_working_directory_is_known(self):
        self.ns['qqtEventCheckAssets']=self.check_assets
        def missing(path,mode):
            if path=='Client.exe':return io.StringIO('MZ')
            raise IOError('absent')
        self.ns['open']=missing
        self.ns['qqtEventOpen']()
        self.assertEqual(self.sent,[])
        self.assertIn('资源缺失',self.messages[-1][0])
        self.assertFalse(self.ns['qqtEventVisible'])
        def other_cwd(*args):raise IOError('unknown cwd')
        self.ns['open']=other_cwd
        self.assertEqual(self.check_assets(),'') # no guessed VFS root

    def test_empty_loading_and_selected_state_art_is_actually_bound_to_widgets(self):
        self.request();self.assertEqual(self.images['UI.qqtEvents.stateIcon'],'object/ui/events/loading.img')
        self.commit(rows=[],state='no_result');self.assertEqual(self.images['UI.qqtEvents.stateIcon'],'object/ui/events/empty.img')
        self.assertIn('还没有',self.text['UI.qqtEvents.stateText'])
        self.request();self.commit();self.click('row0')
        self.assertEqual(self.images['UI.qqtEvents.row0'],'object/ui/task/qqt_events_row_selected.img')
        self.assertTrue(self.enabled['UI.qqtEvents.replay'])
        self.assertEqual(self.images['UI.qqtEvents.best'],'object/ui/task/qqt_ui_blue_84_25.img')

    def test_all_rows_have_separate_columns_static_hit_passthrough_and_distinct_medals(self):
        self.request();self.commit(rows=[self.row(rank=i+1,run=str(i+1)*32) for i in range(3)])
        for index,name in enumerate(('gold','silver','bronze')):
            self.assertEqual(self.text['UI.qqtEvents.row%d.rank'%index],str(index+1))
            row=getattr(self.ns['QQTEventPanel'].children,'row'+str(index))
            for column in ('rank','player','map','score','date','video'):
                self.assertTrue(issubclass(getattr(row.children,column),self.ns['Static']))
                self.assertIn('UI.qqtEvents.row%d.%s'%(index,column),self.text)
            self.assertEqual(row.framescheme,[(0,0,2,2,3,3,1,1)])

    def test_logical_geometry_preserves_controls_and_existing_top_bar_at_both_scales(self):
        panel=self.ns['QQTEventPanel'];children=panel.children
        for scale in (1,1.5):
            x,y,w,h=panel.rect;self.assertLessEqual((x+w)*scale,800*scale);self.assertLessEqual((y+h)*scale,600*scale)
            for name,widget in vars(children).items():
                if not hasattr(widget,'rect'):continue
                a,b,c,d=widget.rect
                self.assertGreaterEqual(a,0,name);self.assertGreaterEqual(b,0,name)
                self.assertLessEqual((a+c)*scale,w*scale,name);self.assertLessEqual((b+d)*scale,h*scale,name)
            for index in range(10):
                row=getattr(children,'row'+str(index))
                for name,widget in vars(row.children).items():
                    if hasattr(widget,'rect'):
                        a,b,c,d=widget.rect
                        self.assertLessEqual(a+c,row.rect[2],name);self.assertLessEqual(b+d,row.rect[3],name)
        top=self.ns['UI'].children.guideBar.children
        for name,rect in RETAIL_GUIDE_RECTS.items():self.assertEqual(getattr(top,name).rect,rect,name)
        self.assertFalse(top.memberBtn.visible)
        self.assertEqual(top.eventsBtn.rect,RETAIL_GUIDE_RECTS['memberBtn'])
        rects=sorted(getattr(top,n).rect for n in ('tradeBtn','socialityBtn','taskBtn','infoBtn','PetBtn','eventsBtn','menuBtn'))
        for a,b in zip(rects,rects[1:]):self.assertLessEqual(a[0]+a[2],b[0])
        self.assertLessEqual(rects[-1][0]+rects[-1][2],800)
        tabs=[getattr(children,n).rect for n in ('speedrun','damage','lowtier','ranked')]
        for a,b in zip(tabs,tabs[1:]):self.assertLessEqual(a[0]+a[2],b[0])

    def test_every_bound_art_resource_matches_manifest_and_frame_canvas(self):
        manifest=json.loads((ROOT/'assets/events-ui/manifest.json').read_text(encoding='utf-8'))
        spec={v['resource']:v for v in manifest['components']}
        resources=set()
        import importlib.util,struct
        loader=importlib.util.spec_from_file_location('task_assets',ROOT/'scripts/install-task-ui-assets.py')
        assets=importlib.util.module_from_spec(loader);loader.loader.exec_module(assets)
        task=assets.resources()
        def walk(widget):
            if hasattr(widget,'bkimage') and widget.bkimage.startswith('object/ui/events/'):
                self.assertIn(widget.bkimage,spec)
                self.assertEqual(tuple(spec[widget.bkimage]['logical']),widget.rect[2:])
                resources.add(widget.bkimage)
            if getattr(widget,'bkimage','').startswith('object/ui/task/'):
                data=task[Path(widget.bkimage).name]
                self.assertEqual(struct.unpack_from('<2I',data,32),widget.rect[2:])
                resources.add(widget.bkimage)
            if hasattr(widget,'children'):
                for child in vars(widget.children).values():
                    if isinstance(child,type):walk(child)
        walk(self.ns['QQTEventPanel']);walk(self.ns['QQTEventFinish']);walk(self.ns['QQTEventRecordDetail'])
        walk(self.ns['UI'].children.guideBar.children.eventsBtn)
        self.assertGreaterEqual(len(resources),17)
        self.assertNotIn('sc_drawBar', (ROOT/'scripts/feature-ui/events_fragment.py').read_text(encoding='utf-8'))

    def test_personal_record_survives_official_error_and_same_map_refresh(self):
        self.ns['qqtEventOpen']()
        personal=self.row(rank=0,elapsed=30000,replay='missing')
        self.frame('MYRECORD2','saved',*personal)
        self.frame('ERR2','verifying',texthex('认证榜正在核验'))
        self.assertEqual(self.text['UI.qqtEvents.recordValue'],'00:30.000')
        self.assertIn('读取失败',self.text['UI.qqtEvents.personal'])
        self.assertNotIn('第 0 名',self.text['UI.qqtEvents.personal'])
        self.assertFalse(self.enabled['UI.qqtEvents.myBestReplay'])
        self.click('refresh')
        self.assertEqual(self.text['UI.qqtEvents.recordValue'],'00:30.000')
        self.commit(rows=[self.row(elapsed=60000)])
        self.assertEqual(self.text['UI.qqtEvents.recordValue'],'00:30.000')
        self.assertIn('第 1 名',self.text['UI.qqtEvents.personal'])
        self.assertIn('录像缺失',self.text['UI.qqtEvents.recordMeta'])

    def test_personal_record_stale_close_and_account_frames_never_reappear(self):
        self.ns['qqtEventOpen']();old=self.ns['qqtEventRequestStamp']
        personal=self.row(rank=0,elapsed=30000)
        self.ns['qqtEventChooseMap'](1)
        self.frame('MYRECORD2','saved',*personal,stamp=old)
        self.assertIsNone(self.ns['qqtEventRecord'])
        current=self.ns['qqtEventRequestStamp'];self.ns['qqtEventClose']()
        self.frame('MYRECORD2','saved',*self.row(rank=0),stamp=current)
        self.assertIsNone(self.ns['qqtEventRecord'])
        self.account=2222222;self.ns['qqtEventPump'](0)
        self.assertEqual(self.ns['qqtEventAccount'],self.account)
        self.assertIsNone(self.ns['qqtEventRecord'])

    def test_record_errors_and_empty_result_are_distinct_from_valid_performance(self):
        for bad in [self.row(rank=1),self.row(rank=0,uin=999),self.row(rank=0,status='failed')]:
            self.request();self.frame('MYRECORD2','saved',*bad)
            self.assertIsNone(self.ns['qqtEventRecord'])
            self.assertIn('不完整',self.ns['qqtEventRecordError'])
            self.assertIn('读取失败',self.text['UI.qqtEvents.recordValue'])
            self.assertTrue(self.ns['qqtEventLoading'])
        self.request();self.frame('RECORDERR2',self.account,texthex('个人纪录暂不可读'))
        self.assertIn('读取失败',self.text['UI.qqtEvents.recordValue'])
        self.commit(rows=[],state='no_result')
        self.assertIn('暂不可读',self.text['UI.qqtEvents.recordMeta'])
        self.request();self.frame('MYRECORD2','no_result',*self.row(rank=0,run='',replay='missing'))
        self.commit(rows=[],state='no_result')
        self.assertEqual(self.text['UI.qqtEvents.recordValue'],'尚无个人纪录')

    def test_other_player_record_and_replay_are_separate_and_modal_capture_returns(self):
        self.ns['qqtEventOpen']()
        own=self.row(rank=0,elapsed=45000,name='本人')
        self.frame('MYRECORD2','saved',*own)
        self.commit(rows=[self.row(uin=2222222,name='海风')],mine=self.row(elapsed=50000))
        self.click('row0');self.click('playerHistory')
        self.assertEqual(self.captured[-1],'UI.qqtEventRecordDetail')
        self.frame('MYRECORD2','saved',*own)
        peer=self.row(rank=0,run='b'*32,uin=2222222,name='海风',elapsed=25000)
        self.frame('TARGETRECORD2',2222222,'saved',*peer)
        self.assertEqual(self.text['UI.qqtEvents.recordValue'],'00:45.000')
        self.assertEqual(self.text['UI.qqtEventRecordDetail.score'],'00:25.000')
        self.assertIn('海风',self.text['UI.qqtEventRecordDetail.title'])
        self.assertNotIn('2222222',''.join(self.text.values()))
        self.ns['QQTEventRecordDetail'].children.replay().OnClick()
        self.assertIn('replay2 '+'b'*32,self.sent[-1])
        self.assertFalse(self.shown['UI.qqtEventRecordDetail'])
        self.assertEqual(self.captured[-1],'UI.qqtEvents')
        self.click('history');self.assertFalse(self.ns['qqtEventDetailWanted'])

    def test_foreign_target_record_never_changes_player_detail(self):
        self.ns['qqtEventOpen']();self.commit(rows=[self.row(uin=2222222)])
        self.click('row0');self.click('playerHistory')
        self.frame('TARGETRECORD2',3333333,'saved',*self.row(rank=0,uin=3333333))
        self.assertIsNone(self.ns['qqtEventViewedRecord'])
        self.frame('RECORDERR2',2222222,texthex('该玩家纪录暂不可读'))
        self.assertIn('读取失败',self.text['UI.qqtEventRecordDetail.score'])
        self.assertFalse(self.enabled['UI.qqtEventRecordDetail.replay'])
        self.ns['QQTEventRecordDetail'].OnEscape()
        self.assertFalse(self.shown['UI.qqtEventRecordDetail'])
        self.assertEqual(self.captured[-1],'UI.qqtEvents')

    def test_damage_record_keeps_uint64_even_without_certified_rank(self):
        self.ns['qqtEventTabSelect']('damage')
        maximum=2**64-1
        self.frame('MYRECORD2','saved',*self.row(rank=0,damage=maximum,elapsed=300000,status='timeout',replay='missing'))
        self.commit(rows=[],state='missing_recording',mine=self.row(rank=0,damage=maximum,elapsed=300000,status='timeout',replay='missing'))
        self.assertEqual(self.text['UI.qqtEvents.recordValue'],str(maximum))
        self.assertFalse(self.enabled['UI.qqtEvents.myBestReplay'])

    def test_all_dialogs_and_record_columns_fit_native_reference_bounds(self):
        for panel in (self.ns['QQTEventPanel'],self.ns['QQTEventFinish'],self.ns['QQTEventRecordDetail']):
            x,y,w,h=panel.rect
            self.assertLessEqual(x+w,800);self.assertLessEqual(y+h,600)
            for name,child in vars(panel.children).items():
                if isinstance(child,type):
                    a,b,c,d=child.rect
                    self.assertGreaterEqual(a,0);self.assertGreaterEqual(b,0)
                    self.assertLessEqual(a+c,w,name);self.assertLessEqual(b+d,h,name)
        self.request();self.commit(rows=[self.row(rank=i+1,run=('%032x'%(i+1))) for i in range(10)])
        for i in range(10):
            path='UI.qqtEvents.row%d'%i
            self.assertNotIn('\n',self.text[path+'.date'])
            self.assertNotIn('\n',self.text[path+'.score'])
            self.assertEqual(self.text[path+'.rank'],str(i+1))
        children=self.ns['QQTEventPanel'].children
        for i in range(3):
            self.assertFalse(self.shown['UI.qqtEvents.row%d.medal'%i])
            self.assertTrue(self.shown['UI.qqtEvents.row%d.rank'%i])
        self.assertTrue(self.shown['UI.qqtEvents.row3.rank'])
        self.assertEqual(self.ns['qqtEventMapSlots'],6)
        self.assertTrue(hasattr(children,'map5'))

    def test_rules_modal_returns_capture_and_preserves_selection(self):
        self.ns['qqtEventOpen']();self.click('lowtier')
        before=(self.ns['qqtEventMap'],self.ns['qqtEventList'])
        self.click('rulesButton')
        self.assertEqual(self.captured[-1],'UI.qqtEventRules')
        self.assertIn('档位越低',self.text['UI.qqtEventRules.message'])
        self.ns['QQTEventRules'].children.back.OnClick(None)
        self.assertFalse(self.shown['UI.qqtEventRules'])
        self.assertEqual(self.captured[-1],'UI.qqtEvents')
        self.assertEqual(before,(self.ns['qqtEventMap'],self.ns['qqtEventList']))
        self.click('rulesButton');self.ns['qqtEventClose']()
        self.assertFalse(self.shown['UI.qqtEventRules'])

    def test_result_and_detail_wrap_full_text_without_breaking_gbk(self):
        for value in ('最高伤害：18446744073709551615 · 已完成挑战', '永冬之巅 · 2026-10-26 12:34:56 · 信息待核验'):
            lines=self.ns['qqtEventWrap'](value,44)
            self.assertEqual(''.join(lines),value)
            self.assertTrue(all(len(v.encode('gbk'))<=44 for v in lines))
            raw=value.encode('gbk').decode('latin1')
            wrapped=self.ns['qqtEventWrap'](raw,44)
            self.assertEqual(''.join(wrapped),raw)
            for v in wrapped:v.encode('latin1').decode('gbk')

    def test_native_gbk_decoder_rejects_bad_hex_without_codecs(self):
        raw=self.unhex(texthex('玩家'))
        self.assertEqual(bytes(ord(c) for c in raw).decode('gbk'),'玩家')
        self.assertEqual(self.unhex('123'),'');self.assertEqual(self.unhex('zz'),'')

    def test_user_selected_classic_layout_and_art_remain_pinned_to_original(self):
        panel=self.ns['QQTEventPanel'];children=panel.children
        self.assertEqual(panel.rect,(36,42,728,550))
        self.assertEqual(children.row0.rect,(225,248,478,17))
        self.assertLess(children.personal.rect[1],children.row0.rect[1])
        self.assertEqual(self.ns['qqtEventMapSlots'],6)
        self.ns['qqtEventMaps']=[(1600+i,'地图%d'%i) for i in range(9)]
        self.ns['qqtEventPaintMaps']();self.click('map5')
        self.assertEqual(self.ns['qqtEventMap'],1605)
        self.ns['qqtEventPageMaps'](1);self.click('map0')
        self.assertEqual(self.ns['qqtEventMap'],1606)
        pins=json.loads((ROOT/'assets/art/events-ui/classic-pins.json').read_text(encoding='utf-8'))
        self.assertEqual(pins['revision'],'c8da280')
        self.assertEqual(len(pins['components']),25)
        for item in pins['components']:
            # The user explicitly replaced only the navigation title on
            # 20261016. Keep every original panel component pinned as before.
            item=pins.get('overrides',{}).get(item['name'],item)
            for field in ('source','export'):
                path=ROOT/'assets/art/events-ui'/item[field]
                self.assertEqual(hashlib.sha256(path.read_bytes()).hexdigest(),item[field+'_sha256'])
            native=ROOT/'assets/events-ui/resources'/item['resource']
            self.assertEqual(hashlib.sha256(native.read_bytes()).hexdigest(),item['native_sha256'])

    def test_visible_event_text_has_native_shadow_and_separate_baselines(self):
        self.ns['qqtEventOpen']();self.commit(rows=[])
        children=self.ns['QQTEventPanel'].children
        self.assertEqual(children.status.visible,1)
        for name in ('map0','start','row0'):
            widget=getattr(children,name)
            if name=='row0': widget=widget.children.player
            self.assertIn(widget.drawcolor,((45,61,72,255),(22,44,62,255)))
            self.assertEqual(widget.textEdgeType,-1)
        for name,count in (('rules',4),('today',3),('stateText',2)):
            self.assertFalse(self.shown['UI.qqtEvents.'+name])
            last_bottom=0
            for index in range(count):
                child=getattr(children,name+'Line'+str(index))
                self.assertGreaterEqual(child.rect[1],last_bottom)
                last_bottom=child.rect[1]+child.rect[3]
                self.assertNotIn('\n',self.text['UI.qqtEvents.'+name+'Line'+str(index)])
        self.request();self.commit(rows=[self.row()])
        self.assertFalse(self.shown['UI.qqtEvents.stateTextLine0'])
        self.assertFalse(self.shown['UI.qqtEvents.stateTextLine1'])

    def test_light_panel_text_contrast_and_safe_bounds_in_all_event_modes(self):
        def luminance(color):
            values=[value/255 for value in color[:3]]
            linear=[value/12.92 if value<=0.04045 else ((value+0.055)/1.055)**2.4 for value in values]
            return sum(value*weight for value,weight in zip(linear,(0.2126,0.7152,0.0722)))
        def check(widget,background,box):
            light,dark=sorted((luminance(background),luminance(widget.drawcolor)),reverse=True)
            self.assertGreaterEqual((light+0.05)/(dark+0.05),4.5)
            x,y,w,h=widget.rect;left,top,width,height=box
            # Verify the painted interiors at 800x600, 1200x900 and 1600x1200.
            for scale in (1,1.5,2):
                self.assertGreaterEqual(x*scale,(left+3)*scale)
                self.assertGreaterEqual(y*scale,(top+3)*scale)
                self.assertLessEqual((x+w)*scale,(left+width-3)*scale)
                self.assertLessEqual((y+h)*scale,(top+height-2)*scale)
        self.ns['qqtEventOpen']()
        children=self.ns['QQTEventPanel'].children
        for mode in ('speedrun','damage','lowtier','ranked'):
            self.ns['qqtEventTabSelect'](mode)
            for name in ('personal','recordValue','recordMeta'):
                check(getattr(children,name),(225,232,225),(216,90,496,90))
            for index in range(4):
                line=getattr(children,'rulesLine'+str(index))
                self.assertEqual(line.drawcolor,children.rules.drawcolor)
                check(line,(225,232,225),(16,90,190,286))
                self.assertGreaterEqual(line.rect[3],line.textsize+2)
            for name,count in (('stateText',2),('damageMap',7)):
                for index in range(count):
                    line=getattr(children,name+'Line'+str(index))
                    self.assertEqual(line.drawcolor,getattr(children,name).drawcolor)


if __name__=='__main__':unittest.main()

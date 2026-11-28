"""Scoped background control tests; widget/native APIs are explicit doubles."""
import pathlib
import types
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]

class TeamStepsUI(unittest.TestCase):
    def setUp(self):
        self.now=0.0;self.scene='game';self.account=1000001;self.sent=[];self.reset=0;self.command='';self.allow=1
        native=types.SimpleNamespace(team_steps_ready=lambda:1,team_steps_reset=self.reset_native,
            team_steps_report=lambda *args:self.command)
        self.ns=dict(long=int,qqtNativeFeatures=native,time=types.SimpleNamespace(clock=lambda:self.now),
            GetLocalUin=lambda:self.account,Win_GetCurScreen=lambda:self.scene,qqtSendFeatureCommand=self.send)
        exec((ROOT/'scripts/feature-ui/team_steps_fragment.py').read_text(encoding='utf-8'),self.ns)
    def reset_native(self):self.reset+=1
    def send(self,*args):self.sent.append(args);return self.allow
    def pump(self):self.ns['qqtTeamStepsPump']()
    def notice(self,text):return self.ns['qqtReceiveTeamSteps'](text)
    def freeze(self):self.notice('QQT_TEAM_STEPS|FREEZE|'+'a'*32+'|30104|123')
    def test_old_native_no_commands(self):
        self.ns['qqtNativeFeatures']=types.SimpleNamespace();self.pump();self.assertEqual(self.sent,[])
    def test_capability_account_and_bounded_retry(self):
        self.pump();self.assertEqual(self.reset,1);self.assertEqual(self.sent[-1][1],'/qqt team-steps ready')
        self.pump();self.assertEqual(len(self.sent),1)
        self.notice('QQT_TEAM_STEPS|READY|999');self.assertEqual(self.ns['qqtTeamStepReady'],0)
        self.notice('QQT_TEAM_STEPS|READY|1000001');self.assertEqual(self.ns['qqtTeamStepReady'],1)
        self.now=30;self.pump();self.assertEqual(len(self.sent),1) # no periodic traffic after readiness
        self.scene='room';self.pump();self.assertEqual(len(self.sent),2)
    def test_no_zero_for_missing_observation_and_cut_dedup(self):
        self.pump();self.sent=[];self.freeze();self.freeze();self.assertEqual(len(self.ns['qqtTeamStepPending']),1)
        self.pump();self.assertEqual(self.sent,[]);self.assertEqual(self.ns['qqtTeamStepPending'][0][2],0)
        self.now=7;self.pump();self.assertEqual(self.ns['qqtTeamStepPending'],[])
    def test_native_summary_only_after_send_success_and_three_attempts(self):
        self.pump();self.sent=[];self.freeze();self.command='/qqt team-steps report '+'a'*32+' 30104 123 1 1 0 12 0 123'
        self.allow=0;self.pump();self.assertEqual(self.ns['qqtTeamStepPending'][0][2],0)
        self.allow=1
        for now in (0.1,1.1,2.1,3.1):self.now=now;self.pump()
        self.assertEqual(sum(1 for x in self.sent if x[1]==self.command),4) # one failed + three accepted
        self.assertEqual(self.ns['qqtTeamStepPending'],[])
    def test_invalid_and_account_change_discard_pending(self):
        self.pump();self.freeze()
        for text in ('QQT_TEAM_STEPS|FREEZE|'+'z'*32+'|30104|1','QQT_TEAM_STEPS|FREEZE|'+'b'*32+'|70000|1','QQT_TEAM_STEPS|FREEZE|'+'b'*32+'|30104|4294967296'):
            self.notice(text)
        self.assertEqual(len(self.ns['qqtTeamStepPending']),1)
        self.account+=1;self.pump();self.assertEqual(self.ns['qqtTeamStepPending'],[]);self.assertEqual(self.reset,2)
    def test_native_arm_not_replayed_from_python_notice(self):
        self.pump();before=self.reset;self.notice('QQT_TEAM_STEPS|ARM|anything')
        self.assertEqual(self.reset,before);self.assertEqual(self.ns['qqtTeamStepPending'],[])

if __name__=='__main__':unittest.main()

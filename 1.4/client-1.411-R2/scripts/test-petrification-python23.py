"""Execute the warning callbacks and compile shipped UI in retail Python 2.3.
No Client.exe or installed game is run; only python23.dll is loaded.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT=Path(__file__).resolve().parents[1]
FIXTURE=r'''
class Holder:pass
class TStatic:pass
class TLabel:pass
UI=Holder();UI.children=Holder()
UI_children_game=Holder();UI_children_game.children=Holder()
dt_center=1;dt_vcenter=2;value_channel_winrect=1
account=1000001L;scene='room';sent=[];texts={};shown={};rects={}
def GetLocalUin():return account
def Win_GetCurScreen():return scene
def qqtSendFeatureCommand(where,text,expected):sent.append((where,text,expected));return 1
def Win_SetText(path,text):texts[path]=text
def Win_ShowWidget(path,on):shown[path]=on
def Win_SetRect(path,kind,x,y,w,h):rects[path]=(x,y,w,h)
def GetPlayerNickNamebyUin(uin,kind):return str(uin)
class Player:
    m_nPlayerID=2;m_dwUin=1000001L
class Seat:player=Player()
def GetSeatInfo(seat):return Seat()
class Native:
    resets=0;rows='';talk='';diagnostic=''
    freeze='';slide='';princeWarnings='';princeNotices=''
    def petrification_slide(self):return self.slide
    def petrification_freeze(self):return self.freeze
    def petrification_sync(self):return '/qqt petrify sync 100'
    def petrification_reset(self):self.resets+=1
    def petrification_view(self):return self.rows
    def petrification_talks(self):
        text=self.talk;self.talk="";return text
    def petrification_diagnostic(self):return self.diagnostic
    def jie_prince_view(self):return '',self.princeNotices,self.princeWarnings
qqtNativeFeatures=Native()
class Clock:
    now=0
    def clock(self):return self.now
clock=Clock()
'''
CHECKS=r'''
qqtPetrificationTime=clock
qqtPetrificationPump()
assert len(sent)==1 and sent[-1][1]=='/qqt petrify sync 100'
qqtPetrificationPump();assert len(sent)==1
scene='game';qqtNativeFeatures.rows='2,1,3,140,200';qqtPetrificationPump()
assert shown['UI.game.qqtPetrify1'] and shown['UI.game.qqtPetrifyWarning']
assert '3' in texts['UI.game.qqtPetrifyWarning']
assert rects['UI.game.qqtPetrify1']==(80,92,120,18)
assert isinstance(qqtPetrificationNotice, QQTBossSkillNotice)
assert isinstance(qqtJiePrinceNotice, QQTBossSkillNotice)
for skill in (1,2,3,4,5,7,8,9,10,11):
    qqtNativeFeatures.princeWarnings='%d,3' % skill
    qqtJiePrincePump()
    assert shown['UI.game.qqtJieWarning1'] and '3' in texts['UI.game.qqtJieWarning1']
    assert not shown['UI.game.qqtJieSpeech1']
qqtNativeFeatures.princeWarnings='1,2|3,1';qqtJiePrincePump()
assert shown['UI.game.qqtJieWarning1'] and shown['UI.game.qqtJieWarning2']
qqtNativeFeatures.princeWarnings=''
for skill in (0x4a12,0x4a13,0x4b50):
    qqtNativeFeatures.princeNotices='%d,30001,1,100' % skill
    qqtJiePrincePump()
    assert not shown['UI.game.qqtJieWarning1'] and not shown['UI.game.qqtJieWarning2']
    assert shown['UI.game.qqtJieSpeech1']
    assert texts['UI.game.qqtJieSpeech1']==qqtJiePrinceNotice.releaseTexts[skill]
for skill in (0x4a14,0x4a15,0x4a16,0x4a17,0x4b51,0x4b52,0x4b53,0x4b54,0x4b55):
    qqtNativeFeatures.princeNotices='%d,2,1,100' % skill
    qqtJiePrincePump()
    assert not shown['UI.game.qqtJieSpeech1']
assert UI_children_game.children.qqtJieWarning1.drawcolor==(255,235,80,255)
assert UI_children_game.children.qqtJieSpeech1.drawcolor==(80,170,255,255)
qqtNativeFeatures.rows='2,2,5,140,200';qqtPetrificationPump()
assert shown['UI.game.qqtPetrify1'] and not shown['UI.game.qqtPetrifyWarning']
for phase, seconds in ((2,20),(2,11),(3,10),(3,1)):
    qqtNativeFeatures.rows='2,%d,%d,140,200' % (phase, seconds)
    qqtPetrificationPump()
    assert shown['UI.game.qqtPetrify1'] and not shown['UI.game.qqtPetrifyWarning']
    assert texts['UI.game.qqtPetrify1'].split()[-1] == str(seconds)
qqtNativeFeatures.rows='2,1,2,140,60';qqtPetrificationPump()
assert rects['UI.game.qqtPetrify1'][1]==72
qqtNativeFeatures.rows='';qqtPetrificationPump()
assert not shown['UI.game.qqtPetrify1'] and not shown['UI.game.qqtPetrifyWarning']
qqtNativeFeatures.rows='20000,1,3,0,0|65535,1,3,0,0|0,1,3,0,0|2,9,5,0,0|2,2,21,0,0|bad';qqtPetrificationPump()
assert not shown['UI.game.qqtPetrify1']
# Identity 400 is the local player; it still uses one of eight fixed labels.
Player.m_nPlayerID=400
qqtNativeFeatures.rows='400,1,3,140,200|152,2,5,300,200';qqtPetrificationPump()
assert shown['UI.game.qqtPetrify1'] and shown['UI.game.qqtPetrify2']
assert texts['UI.game.qqtPetrifyWarning'].find('3')>=0
assert texts['UI.game.qqtPetrifyWarning'].find('400')<0
assert rects['UI.game.qqtPetrify2']==(240,92,120,18)
qqtNativeFeatures.rows='152,2,4,300,200|400,1,2,140,200';qqtPetrificationPump()
assert rects['UI.game.qqtPetrify1']==(240,92,120,18)
assert rects['UI.game.qqtPetrify2']==(80,92,120,18)
qqtNativeFeatures.rows='|'.join(['%d,2,5,140,200'%pid for pid in (1,8,9,152,399,400,19998,19999)])
qqtPetrificationPump()
for slot in range(1,9):assert shown['UI.game.qqtPetrify%d'%slot]
assert not hasattr(UI_children_game.children,'qqtPetrify400')
qqtNativeFeatures.rows='19999,2,4,140,200|19999,2,4,140,200';qqtPetrificationPump()
assert shown['UI.game.qqtPetrify1']
for slot in range(2,9):assert not shown['UI.game.qqtPetrify%d'%slot]
qqtNativeFeatures.rows='';qqtPetrificationPump()
for slot in range(1,9):assert not shown['UI.game.qqtPetrify%d'%slot]
clock.now=10;qqtNativeFeatures.talk='1';qqtPetrificationPump()
assert shown['UI.game.qqtPetrifySpeech'] and rects['UI.game.qqtPetrifySpeech'][1]==140
clock.now=11;qqtPetrificationPump();assert rects['UI.game.qqtPetrifySpeech'][1]<140
clock.now=12;qqtPetrificationPump();assert not shown['UI.game.qqtPetrifySpeech']
qqtNativeFeatures.diagnostic='/qqt petrify diag test'
clock.now=20;qqtPetrificationPump();count=len(sent)
clock.now=26;qqtPetrificationPump();assert len(sent)==count
qqtNativeFeatures.freeze='/qqt petrify freeze nonce 77 511 1 340 300'
clock.now=30;qqtPetrificationPump();assert sent[-1][1]==qqtNativeFeatures.freeze
count=len(sent);clock.now=30.05;qqtPetrificationPump();assert len(sent)==count
qqtNativeFeatures.freeze='';clock.now=30.2;qqtPetrificationPump();assert len(sent)==count
qqtNativeFeatures.slide='/qqt petrify slide nonce 77 511 1 1500 440 300'
clock.now=31;qqtPetrificationPump();assert sent[-1][1]==qqtNativeFeatures.slide
qqtNativeFeatures.slide=''
account=1000002L;scene='room';qqtPetrificationPump();assert qqtNativeFeatures.resets==1
for pid in range(1,9):assert hasattr(UI_children_game.children,'qqtPetrify%d'%pid)
print 'PASS retail Python 2.3 warning, statue countdown, clear, position, account reset and labels'
'''
def main():
    p=argparse.ArgumentParser();p.add_argument('--client',type=Path,required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
    spec=importlib.util.spec_from_file_location('patcher',ROOT/'scripts/patch-python23-feature-ui.py');patcher=importlib.util.module_from_spec(spec);spec.loader.exec_module(patcher)
    script=''
    for name in ('uiMain','uiGame'):
        payload=patcher.payload_for(ROOT/'scripts/feature-ui'/(name+'.py')).decode('ascii')
        script+='compile(%r,%r,"exec")\n'%(payload,name)
    script+=FIXTURE
    for name in ('boss_skill_notice_fragment.py','boss_skill_notice_game_fragment.py',
                 'petrification_fragment.py','petrification_game_fragment.py',
                 'jie_prince_fragment.py','jie_prince_game_fragment.py'):
        script+='\nexec %r\n'%patcher.ascii_gbk_source((ROOT/'scripts/feature-ui'/name).read_text('utf-8'))
    script+=CHECKS
    a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_bytes(script.encode('ascii'))
    runner=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(runner),'-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(a.client/'python23.dll'),'-ScriptFile',str(a.output)],check=True)
if __name__=='__main__':main()

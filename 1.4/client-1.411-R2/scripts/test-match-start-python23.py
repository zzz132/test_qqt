"""Exercise scene confirmation UI in Python 2.3 without launching a game."""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]

FIXTURE = r'''
class Holder: pass
class TStatic: pass
class TLabel: pass
UI=Holder();UI.children=Holder()
dt_center=1;account=1000001L;screen='room';sent=[];shown={};quits=[]
def GetLocalUin(): return account
def Win_GetCurScreen(): return screen
def Win_ShowWidget(path,on): shown[path]=on
def Quit(): quits.append(1)
def qqtSendFeatureCommand(where,command,expected):
    sent.append((where,command,expected));return 1
class Clock:
    now=0
    def clock(self):return self.now
clock=Clock()
class Native:
    ready=1;resets=0;command=''
    def match_start_ready(self):return self.ready
    def match_start_reset(self):self.resets+=1
    def match_start_poll(self,inGame):return self.command
qqtNativeFeatures=Native()
'''
CHECKS = r'''
qqtMatchStartTime=clock
qqtNativeFeatures.command='/qqt match-start waiting nonce 77 511'
qqtMatchStartPump()
assert len(sent)==2 and sent[0][1]=='/qqt match-start hello'
assert sent[1][1].find(' waiting ')>0 and sent[1][2]==account
qqtMatchStartPump();assert len(sent)==2
screen='game';clock.now=0.6;qqtNativeFeatures.command='/qqt match-start loaded nonce 77 511'
qqtMatchStartPump();assert sent[-1][1].find(' loaded ')>0 and shown['UI.qqtMatchStartStatus']
clock.now=1.2;qqtNativeFeatures.command='/qqt match-start commit nonce 77 511'
qqtMatchStartPump();assert sent[-1][1].find(' commit ')>0
clock.now=1.8;qqtNativeFeatures.command='';qqtMatchStartPump();assert not shown['UI.qqtMatchStartStatus']
clock.now=2.4;qqtNativeFeatures.command='cancel nonce1';qqtMatchStartPump();assert len(quits)==1
clock.now=3.0;qqtMatchStartPump();assert len(quits)==1
clock.now=3.6;qqtNativeFeatures.command='cancel nonce2';qqtMatchStartPump();assert len(quits)==2
screen='room';clock.now=4.2;qqtMatchStartPump();assert len(quits)==2 and not shown['UI.qqtMatchStartStatus']
account=1000002L;clock.now=4.8;qqtMatchStartPump();assert qqtNativeFeatures.resets==2
count=len(sent);qqtNativeFeatures.ready=0;clock.now=20;qqtMatchStartPump();assert len(sent)==count
Native.pet_eggs_ready=lambda self: 1
qqtMatchStartPump()
assert sent[-1]==(1,'/qqt activities pet-eggs-v1',account) and len(sent)==count+1
qqtMatchStartPump();assert len(sent)==count+1
screen='selRoom';account=1000003L;qqtMatchStartPump();assert sent[-1]==(0,'/qqt activities pet-eggs-v1',account)
print 'PASS Python 2.3 scene confirmation hello/ACK/commit pacing, waiting label, scoped cancellation and account reset'
'''

def main():
    p=argparse.ArgumentParser();p.add_argument('--python-dll',type=Path,required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
    spec=importlib.util.spec_from_file_location('patcher',ROOT/'scripts/patch-python23-feature-ui.py');patcher=importlib.util.module_from_spec(spec);spec.loader.exec_module(patcher)
    fragment=(ROOT/'scripts/feature-ui/match_start_fragment.py').read_text('utf-8')
    script=FIXTURE+'\nexec %r\n'%patcher.ascii_gbk_source(fragment)+CHECKS
    a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_bytes(script.encode('ascii'))
    runner=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(runner),'-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(a.python_dll),'-ScriptFile',str(a.output)],check=True)

if __name__=='__main__':main()

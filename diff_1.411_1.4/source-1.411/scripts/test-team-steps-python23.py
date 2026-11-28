"""Run movement-policy callbacks in retail Python 2.3 with explicit API doubles."""
import argparse
from pathlib import Path
import subprocess
import os
import tempfile

ROOT=Path(__file__).resolve().parents[1]
FIXTURE=r'''
class Clock:
    now=0.0
    def clock(self): return self.now
time=Clock()
class Native:
    command=''
    resets=0
    def team_steps_ready(self): return 1
    def team_steps_reset(self): self.resets+=1;return 1
    def team_steps_report(self,*args): return self.command
qqtNativeFeatures=Native()
account=1000001L
scene='room'
sent=[]
def GetLocalUin():return account
def Win_GetCurScreen():return scene
def qqtSendFeatureCommand(where,text,expected):sent.append((where,text,expected));return 1
'''
CHECKS=r'''
qqtTeamStepsClock=time
qqtTeamStepsPump()
assert sent[-1][1]=='/qqt team-steps ready'
qqtReceiveTeamSteps('QQT_TEAM_STEPS|READY|1000001')
time.now=30
qqtTeamStepsPump()
assert len(sent)==1
qqtReceiveTeamSteps('QQT_TEAM_STEPS|FREEZE|'+'a'*32+'|30104|123')
qqtReceiveTeamSteps('QQT_TEAM_STEPS|FREEZE|'+'a'*32+'|30104|123')
assert len(qqtTeamStepPending)==1
qqtTeamStepsPump()
assert len(sent)==1
qqtNativeFeatures.command='/qqt team-steps report '+'a'*32+' 30104 123 1 1 0 12 0 123'
time.now=30.2
qqtTeamStepsPump()
assert sent[-1][1]==qqtNativeFeatures.command
account=1000002L
qqtTeamStepsPump()
assert not qqtTeamStepPending
assert qqtNativeFeatures.resets==2
print 'PASS: retail Python 2.3 movement capability, no periodic upload, pending/duplicate cut, native summary and account reset'
'''

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client',type=Path,required=True)
    p.add_argument('--native',type=Path,required=True)
    args=p.parse_args()
    native=repr(str(args.native.resolve().parent).encode('gbk'))[1:]
    script='import sys\nsys.path.insert(0,'+native+')\nimport qqtfeatures\n'
    script+='assert qqtfeatures.team_steps_ready()==0\nassert qqtfeatures.team_steps_report("a"*32,30104,"123")==""\nassert qqtfeatures.team_steps_reset()==1\n'
    source=(ROOT/'scripts/feature-ui/team_steps_fragment.py').read_text(encoding='utf-8')
    script+='isolated={}\nexec '+repr(source)+' in isolated\n'
    script+='assert "time" not in isolated\nassert isolated["qqtTeamStepsClock"].clock()>=0\n'
    script+=FIXTURE+'\nexec '+repr(source)+'\n'+CHECKS
    output=ROOT/'build/team-steps-python23'
    output.mkdir(exist_ok=True,parents=True)
    with tempfile.TemporaryDirectory(prefix='callbacks-',dir=output) as temporary:
        path=Path(temporary)/'check.py';path.write_bytes(script.encode('ascii'))
        runner=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
        subprocess.run([str(runner),'-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),
            '-PythonDll',str(args.client.resolve()/'python23.dll'),'-ScriptFile',str(path)],check=True)

if __name__=='__main__':main()

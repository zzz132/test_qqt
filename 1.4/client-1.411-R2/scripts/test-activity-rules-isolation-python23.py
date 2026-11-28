"""Exercise independent rules owners through the retail Python 2.3 receiver."""
import argparse
import importlib.util
import os
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def load(name):
    spec = importlib.util.spec_from_file_location(name, ROOT / 'scripts' / name)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    patch = load('patch-python23-feature-ui.py')
    fixture = load('test-lucky-star-python23.py')
    script = fixture.SETUP + '\nqqtLuckyCharset={}\n'
    for name in ('native_icon_fragment.py', 'special_activities_fragment.py', 'lucky_text_fragment.py', 'lucky_star_fragment.py'):
        script += '\nexec %r\n' % patch.ascii_gbk_source((ROOT / 'scripts/feature-ui' / name).read_text('utf8'))
    script += CHECKS
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    subprocess.run([str(Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),
        '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File', str(ROOT / 'scripts/run-python23.ps1'),
        '-PythonDll', str(args.client_root / 'python23.dll'), '-ScriptFile', str(args.output.resolve())], check=True)


CHECKS = r'''
special=qqtSpecialRules;lucky=qqtLuckyRules
specialWidgets=QQTSpecialActivities.children.rulesDialog.children
luckyWidgets=QQTLuckyRulesDialog.children
assert special is not lucky and special.__class__ is not lucky.__class__
for name in ('title','cross','confirm','refresh','footer','hint','scroll')+tuple(['line%d'%i for i in range(9)]):
 assert getattr(specialWidgets,name) is not getattr(luckyWidgets,name)
assert specialWidgets.scroll.children is not luckyWidgets.scroll.children
assert specialWidgets.scroll.OnPosChange is not luckyWidgets.scroll.OnPosChange
old=specialWidgets.line0.caption;luckyWidgets.line0.caption='Lucky only'
assert specialWidgets.line0.caption==old
print 'PASS: distinct controllers, controls, nested scrollbar classes and callbacks'

state=qqtActivityAccountState()
pending={'account':account,'token':'c'*32,'activity':'halloween','deadline':qqtActivityTime.time()+12,
 'command':'/qqt activities '+'c'*32+' act halloween signin 1 1'}
state['pending']=pending
state['reads']={'main-read':'halloween'};state['frames']={'main-read':{1:'aa'}}
mainReads=state['reads'];mainFrames=state['frames'];mainViews=state['views']

def packets(request,body,who=None):
 if who is None:who=request['account']
 chunks=[body[i:i+60] for i in range(0,len(body),60)]
 result=[]
 for i,chunk in enumerate(chunks):
  result.append('QQTACT1|%d|%s|%d|%d|%s'%(who,request['token'],i+1,len(chunks),''.join(['%02x'%ord(c) for c in chunk])))
 return result
def deliver(request,body,who=None):
 parts=packets(request,body,who);parts.reverse()
 for part in parts:qqtReceiveActivities(part)
def interleave(a,bodyA,b,bodyB):
 first=packets(a,bodyA);second=packets(b,bodyB);first.reverse()
 for i in range(max(len(first),len(second))):
  if i<len(second):qqtReceiveActivities(second[i])
  if i<len(first):qqtReceiveActivities(first[i])
def view(activity,revision):
 return 'state\t%s\t%s\t1792886400\t%s title\tPeriod\tDescription\nwallet\t1234\t0\t0\n'%(activity,revision,activity)
def page(request,total):
 offset=request['offset']
 result='rule-page\t%s\t%s\t%d\t%d\nrule-title\t%s rules\n'%(request['activity'],request['revision'],offset,total,request['activity'])
 for i in range(offset,min(total,offset+9)):
  result+='rule\t%d\t%s line%d\n'%(i==0,request['activity'],i)
  if i==10:result+='rule-emphasis\t%d\n'%(i-offset)
 return result
def openOwner(owner,channel,activity):
 global qqtActivityChannel,qqtActivitySelected,qqtActivityOpenFlag
 qqtActivityChannel=channel;qqtActivitySelected=activity;qqtActivityOpenFlag=1
 owner.open()
def finish(owner,revision,total):
 count=0
 while owner.request:
  count+=1;assert count<120
  request=owner.request
  if request['kind']=='view':deliver(request,view(request['activity'],revision))
  else:deliver(request,page(request,total))

# Overlap lifetimes deliberately: real page switches close the old owner,
# but delayed packets and hidden-owner cancellation must remain independent.
openOwner(special,'special','halloween');specialView=special.request
openOwner(lucky,'lottery','lucky-star-2026');luckyView=lucky.request
assert specialView['token']!=luckyView['token'] and specialView['frames'] is not luckyView['frames']
interleave(specialView,view('halloween','1'),luckyView,view('lucky-star-2026','2'))
assert special.revision=='1' and lucky.revision=='2'
assert state['reads'] is mainReads and state['frames'] is mainFrames and state['pending'] is pending
specialFirst=special.request;luckyFirst=lucky.request
interleave(specialFirst,page(specialFirst,20),luckyFirst,page(luckyFirst,12))
assert special.request['offset']==9 and lucky.request['offset']==3
specialSecond=special.request;luckySecond=lucky.request
interleave(specialSecond,page(specialSecond,20),luckySecond,page(luckySecond,12))
assert special.request['offset']==11 and len(lucky.data['rules'])==12
print 'PASS: interleaved multipart replies bind to owner/account/activity/revision, independent of active page'

lastSpecial=special.request;luckyData=lucky.data
positions[lucky.root+'.scroll']=2;qqtLuckyRulesScroll()
special.close(False)
assert lucky.opened and lucky.data is luckyData and lucky.offset==2
deliver(lastSpecial,page(lastSpecial,20))
assert not special.opened and lucky.data is luckyData
openOwner(special,'special','halloween');reopened=special.request
assert reopened['token']!=lastSpecial['token'] and reopened['generation']!=lastSpecial['generation']
deliver(lastSpecial,page(lastSpecial,20));assert special.request is reopened
finish(special,'3',20)
assert len(special.data['rules'])==20 and lucky.data is luckyData
specialData=special.data
# Active channel/selection still point at Special Activities here.
qqtLuckyRulesRefresh();assert lucky.request['activity']=='lucky-star-2026'
finish(lucky,'4',12)
assert special.data is specialData and special.revision=='3' and lucky.revision=='4'
count=len(sent)
for i in range(100):
 positions[special.root+'.scroll']=i%12;qqtSpecialRulesScroll();qqtSpecialRulesRender()
 positions[lucky.root+'.scroll']=i%4;qqtLuckyRulesScroll();qqtLuckyRulesRender()
 assert special.offset==i%12 and lucky.offset==i%4
assert len(sent)==count
assert drawColors[special.root+'.line%d'%(10-special.offset)]==qqtActivityWarningColor
assert state['pending'] is pending and state['views'] is mainViews
print 'PASS: close/reopen generations, explicit refresh and 100 scroll/tick cycles never affect the other owner or trade state'

special.refresh();specialPending=special.request
lucky.refresh();bad=lucky.request
deliver(bad,'result\t0\tUnavailable\t0\t0\n')
assert lucky.request is None and special.request is specialPending
lucky.refresh();expired=lucky.request
specialParts=packets(specialPending,view('halloween','5'))
qqtReceiveActivities(specialParts[0]);partial=specialPending['frames'].copy()
# A real main-page read resets its own fragment table, not either rules owner.
qqtActivityRead('halloween');mainReadToken=state['lastRead']
mainReads=state['reads'];mainFrames=state['frames']
assert special.request is specialPending and specialPending['frames']==partial
expired['deadline']=0;count=len(sent);qqtLuckyRulesRender()
assert lucky.request is None and special.request is specialPending and specialPending['frames']==partial
assert len(sent)==count
deliver(expired,view('lucky-star-2026','99'));assert lucky.request is None
for part in specialParts[1:]:qqtReceiveActivities(part)
finish(special,'5',10)
assert special.revision=='5' and len(special.data['rules'])==10
specialData=special.data;count=len(sent)
deliver({'token':mainReadToken,'account':account},view('halloween','9'))
assert special.data is specialData and special.revision=='5' and len(sent)==count
print 'PASS: one owner failing or timing out preserves the other owner partial frames and request'

special.refresh();oldSpecial=special.request
lucky.refresh();oldLucky=lucky.request
oldAccount=account;account=22222;count=len(sent)
qqtSpecialRulesRender();qqtLuckyRulesRender()
assert not special.opened and not lucky.opened and not special.data and not lucky.data
assert oldSpecial['token'] not in qqtRulesRoutes and oldLucky['token'] not in qqtRulesRoutes and len(sent)==count
openOwner(lucky,'lottery','lucky-star-2026');newLucky=lucky.request
assert newLucky['account']==22222
deliver(oldLucky,view('lucky-star-2026','99'))
assert lucky.request is newLucky and lucky.account==22222
finish(lucky,'6',9)
assert lucky.revision=='6' and state['pending'] is pending
lucky.refresh();departing=lucky.request
scene='room';count=len(sent)
deliver(departing,view('lucky-star-2026','8'))
assert not lucky.opened and not lucky.request and not lucky.data
assert len(sent)==count
print 'PASS: account changes, stale previous-account packets and screen departure clear only the owning session'

scene='shop';account=oldAccount
openOwner(special,'special','halloween');other=special.request
originalSend=qqtSendFeatureCommand
def qqtSendFeatureCommand(room,command,expected):return 0
openOwner(lucky,'lottery','lucky-star-2026')
assert lucky.opened and not lucky.request and lucky.message and special.request is other
qqtSendFeatureCommand=originalSend
finish(special,'7',1)
specialData=special.data
luckyWidgets.confirm.__dict__['OnClick'](None)
assert not lucky.opened and special.opened and special.data is specialData
specialWidgets.cross.__dict__['OnClick'](None)
assert not special.opened
assert not qqtRulesRoutes
assert state['pending'] is pending and state['reads'] is mainReads and state['frames'] is mainFrames
assert not [command for command in sent if ' act ' in command]
assert not [key for key in state if key.startswith('rules')]
print 'PASS: send failure isolation, route cleanup and unchanged shared mutation/idempotency state'
'''


if __name__ == '__main__':
    main()

"""Run the new bootstrap and original website helpers in the retail interpreter."""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT=Path(__file__).resolve().parents[1]

def literal(value): return repr(str(value).encode('gbk'))[1:]

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client-root',required=True,type=Path)
    p.add_argument('--output',required=True,type=Path)
    a=p.parse_args()
    spec=importlib.util.spec_from_file_location('features',ROOT/'scripts/patch-python23-feature-ui.py')
    patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    script='''import marshal
CodeType=type(compile('pass','test','exec'));FunctionType=type(lambda:None)
def load(path):
    f=open(path,'rb');f.read(8);code=marshal.load(f);f.close();return code
def find(code,name):
    if code.co_name==name:return code
    for c in code.co_consts:
        if type(c)==CodeType:
            result=find(c,name)
            if result is not None:return result
    return None
class TStatic:pass
class UI:
    class children:pass
calls=[];timers={};screen='logo';texts={};urls=[]
uiGuideBar='guide';uiSocialityDlg='social';uiMenuDlg='menu'
def Win_ShowWidget(path,state):calls.append(('show',path,state))
def NotifyMainWndReady(delay):calls.append(('ready',delay))
def Win_Timer(path,ms):timers[path]=ms
def GotoUIScreen(name):
    global screen
    screen=name;calls.append(('screen',name))
def Win_GetCurScreen():return screen
def Win_SetText(path,text):texts[path]=text
def doUI(*args):calls.append(('ui',args))
def ui_jumpWeb(url):urls.append(url)
soundUI='ui';soundMain='main';screenEnterWeb='selRoom'
def JumpHelpWeb(url):urls.append(url)
def PlaySound(*args):pass
'''
    script+='exec load(%s)\n'%literal(a.client_root/'res/uiRes/uiLogo.pyc')
    script+='''assert UI.children.logo is UI_children_logo
assert UI_children_logo.bkimage=='object/ui/login/qqt_native_background.img'
childnames=UI_children_logo.children.__dict__.keys();childnames.sort()
assert childnames==['__doc__','__module__','enterLogin']
UI_children_logo.__dict__['OnInit']()
assert ('ready',500) in calls and timers=={'UI.logo.enterLogin':30}
UI_children_logo.children.enterLogin.__dict__['OnTimer']('UI.logo.enterLogin')
assert screen=='login' and timers['UI.logo.enterLogin']==0
UI_children_logo.__dict__['OnDenit']()
assert timers['UI.logo.enterLogin']==0
'''
    script+='login=load(%s)\n'%literal(a.client_root/'res/uiRes/uiLogin.pyc')
    script+='''def allstrings(code):
    result=[]
    for value in code.co_consts:
        if type(value)==CodeType:result.extend(allstrings(value))
        elif type(value)==str:result.append(value)
    return result
strings=allstrings(login)
assert 'object/ui/login/qqt_native_brand.img' in strings
for value in strings:
    assert value.lower().replace('\\\\','/') not in ('object/ui/bg/bg_logo.img','object/ui/login/img_logo.img','object/ui/login/img_lago.img')
'''
    script+='section=load(%s)\n'%literal(a.client_root/'res/uiRes/uiSelSect.pyc')
    teaser=repr('QQ堂， 即将推出!'.encode('gbk'))[1:]
    script+='assert not [value for value in allstrings(section) if %s in value]\n'%teaser
    maincode=patch.payload_for(ROOT/'scripts/feature-ui/uiMain.py').decode('ascii')
    script+='maincode=compile(%r,\'uiMain\',\'exec\')\n'%maincode
    script+='''qqtLauncherOpenLogin=FunctionType(find(maincode,'qqtLauncherOpenLogin'),globals())
qqtLauncherLogin=FunctionType(find(maincode,'qqtLauncherLogin'),globals())
screen='logo';qqtLauncherLogin(1000001,'123456')
assert screen=='login' and timers['UI.logo.enterLogin']==0
assert texts['UI.login.loginDlg.player1.id']=='1000001'
assert texts['UI.login.loginDlg.player1.pwd']==''
assert ('ui',('UI.login.loginDlg.confirmBtn','OnClick')) in calls
'''
    script+='web=load(%s)\n'%literal(a.client_root/'res/uiRes/uiFunc.pyc')
    script+='''for name in ('ui_jumpHelpWeb','ui_jumpOfficialWeb','ui_jumpLeagueWeb'):
    screen='selRoom'
    FunctionType(find(web,name),globals())()
assert urls==['https://hjqt.com']*3,urls
print 'PASS: minimal studio-free bootstrap; ready notification; one-shot login and cleanup; hidden launcher login callback; all three original website helpers point to hjqt.com'
'''
    a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_bytes(script.encode('ascii'))
    shell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),
                    '-PythonDll',str(a.client_root/'python23.dll'),'-ScriptFile',str(a.output.resolve())],check=True)

if __name__=='__main__':main()

"""Exercise the login-only bottom ticker in the actual retail Python 2.3."""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',required=True,type=Path)
    parser.add_argument('--output',required=True,type=Path)
    args=parser.parse_args()
    spec=importlib.util.spec_from_file_location('patch',ROOT/'scripts/patch-python23-feature-ui.py')
    patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    fragment=patch.ascii_gbk_source((ROOT/'scripts/feature-ui/project_notice_fragment.py').read_text(encoding='utf-8'))
    script='''class TStatic: pass
class TLabel: pass
dt_left=0;dt_vcenter=4;value_channel_winrect=34
calls=[];texts={};timers={};scene='login'
def Win_GetCurScreen(): return scene
def Win_SetText(path,text): texts[path]=text
def Win_Timer(path,interval): timers[path]=interval
def Win_SetRect(*args): raise AssertionError('ticker must keep a fixed rectangle')
def loginInit(): calls.append('login')
def loginDenit(): calls.append('denit')
class Login:
    OnInit=loginInit
    OnDenit=loginDenit
    class children: pass
qqtSunnyLogin=False
'''
    script+='exec %r\n'%fragment
    script+='''qqtInstallLoginProjectNotice(Login)
notice=Login.children.qqtProjectNotice
assert notice.rect==(20,574,760,22) and notice.visible
assert notice.rect[1]>=570 and notice.rect[1]+notice.rect[3]<=600
assert notice.children.words.drawcolor==(255,255,255,255)
assert notice.children.words.textsize==14 and notice.children.words.textEdgeType==-1
assert notice.children.words.rect==(34,0,714,22)
assert notice.children.horn.bkimage=='object/ui/chat/btn_speaker.img'
assert len([name for name in notice.children.__dict__ if 'horn' in name])==1
assert not hasattr(notice.children,'title')
assert ''.join(qqtProjectNoticeCells[:-12])==qqtProjectDisclaimer.replace('\\n',' ')
Login.__dict__['OnInit']()
assert calls==['login'] and timers[qqtProjectNoticePath]==50
wraps=0
for tick in range(10000):
    old=qqtProjectNoticeIndex
    notice.__dict__['OnTimer'](qqtProjectNoticePath)
    if qqtProjectNoticeIndex<old:wraps+=1
    text=texts[qqtProjectNoticePath+'.words']
    assert len(text)*7<=714
    offset=0
    while offset<len(text):
        lead=ord(text[offset]);offset+=1
        if lead>=128:
            assert 129<=lead<=254 and offset<len(text)
            trail=ord(text[offset]);offset+=1
            assert 64<=trail<=254 and trail!=127
assert wraps>3
Login.__dict__['OnDenit']()
assert calls[-1]=='denit' and timers[qqtProjectNoticePath]==0
scene='room';old=qqtProjectNoticeIndex
notice.__dict__['OnTimer'](qqtProjectNoticePath)
assert qqtProjectNoticeIndex==old and timers[qqtProjectNoticePath]==0
scene='login';Login.__dict__['OnInit']()
assert qqtProjectNoticeIndex==0 and qqtProjectNoticeElapsed==0
Login.__dict__['OnDenit']()
qqtSunnyLogin=True
class HDLogin:
    OnInit=loginInit
    class children: pass
qqtInstallLoginProjectNotice(HDLogin)
assert not HDLogin.children.qqtProjectNotice.visible
HDLogin.__dict__['OnInit']()
assert timers[qqtProjectNoticePath]==0
print 'PASS: bottom-only white ticker, one left horn, 10000 bounded whole-GBK ticks, login reentry/cleanup, HD avoids bitmap double draw, original login callbacks retained'
'''
    for name in ('uiMain','uiSelRoom','uiSelSect','uiRoom','uiGame','uiLogin','uiLogo','uiShop'):
        payload=patch.payload_for(ROOT/'scripts/feature-ui'/f'{name}.py').decode('ascii')
        assert 'qqtInstallLobbyProjectNotice' not in payload
        if name=='uiLogin':
            assert 'UI_children_login.children.logo.rect = (480, 45, 270, 202)' in payload
            assert patch.ascii_gbk_source('蓝天依旧，好友重逢。') not in payload
            assert patch.ascii_gbk_source('适度游戏，快乐相伴。') not in payload
        script+='compile(%r,%r,\'exec\')\n'%(payload,name)
    script+="print 'PASS: all eight integrated payloads compile; old slogans removed; logo fallback is 90 percent'\n"
    args.output.parent.mkdir(parents=True,exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    shell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),
                    '-PythonDll',str(args.client_root/'python23.dll'),'-ScriptFile',str(args.output.resolve())],check=True)


if __name__=='__main__':main()

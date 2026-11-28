"""Verify original Python 2.3 lobby buttons and the native children dictionary.
Optional --native-enumerator uses the real gameUI.dll enumerator in an isolated
process. No game session, account, foreground input or server is required.
"""
import argparse
import os
from pathlib import Path
import subprocess

FIXTURE = r'''
import marshal
class TStatic: pass
class TButton: pass
class TLabel: pass
class TVScroll: pass
class TScrollBtn: pass
broadcastColor=1
value_channel_winrect=906
value_channel_clientrect=907
flexMode=2
defPlayerCnt2=7
rects={}
images={}
updates=[]
def Win_SetImg(p,v):images[p]=v
def Win_Move2Pos(*a):pass
def Win_SetRect(p,c,x,y,w,h):rects[p,c]=(x,y,w,h)
def Win_GetRect(p,c):return rects.get((p,c),(0,0,320,98))
def Win_GetX(p):return Win_GetRect(p,906)[0]
def Win_GetY(p):return Win_GetRect(p,906)[1]
def Win_Update(p):updates.append(p)
def sc_drawBar(*a):pass

def path_code(code,path):
    for name in path.split('/'):
        matches=[c for c in code.co_consts if type(c)==type(code) and c.co_name==name]
        assert len(matches)==1,(name,len(matches))
        code=matches[0]
    return code

def load_function(path): return type(lambda:None)(path_code(retail,path),globals())
'''

CLASSES = r'''flexChatArea=load_function('flexChatArea')
original=type('chatPanel',(),load_function('UI_children_selRoom/children/chatArea/children/chatPanel')())

class UI_children_selRoom:
    class children:
        class chatArea:
            class children:
                chatPanel=original
                kinchatPanel=original
                wisperPanel=original
'''

CHECKS = r'''
class BrokenChildren(original.children):
    chatList=original.children.chatList
assert not BrokenChildren.__dict__.has_key('flexDownBtn')

for tab in ('chatPanel','kinchatPanel','wisperPanel'):
    panel=getattr(UI_children_selRoom.children.chatArea.children,tab)
    declared=panel.children.__dict__
    original_declared=original.children.__dict__
    print tab,declared.keys()
    assert declared.has_key('flexDownBtn') and declared.has_key('flexUpBtn')
    for name in original_declared.keys():
        if not name.startswith('__') and name!='chatList':assert declared[name] is original_declared[name],name
    for mode in (1,2,3):
        flexMode=mode
        flexChatArea(mode)
        assert defPlayerCnt2=={1:11,2:7,3:3}[mode]
        for child in ('chatPanel','kinchatPanel','wisperPanel'):
            path='UI.selRoom.chatArea.'+child
            assert rects[path,906]=={1:(442,354,320,116),2:(442,258,320,212),3:(442,163,320,307)}[mode]
        panel.children.flexDownBtn.OnClick.im_func('test')
        assert flexMode==max(1,mode-1)
        panel.children.flexUpBtn.OnClick.im_func('test')
        assert flexMode==min(3,max(1,mode-1)+1)
print 'PASS native children dict retains original buttons/speakers; retail Python 2.3 callbacks and three layouts'
'''

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client',type=Path,required=True)
    parser.add_argument('--native-enumerator',type=Path)
    args=parser.parse_args()
    root=Path(__file__).resolve().parents[1]
    client=args.client.resolve(strict=True)
    path_literal=repr(str(client/'res/uiRes/uiSelRoom.pyc').encode('gbk'))[1:]
    source=(root/'scripts/feature-ui/uiSelRoom.py').read_text(encoding='utf-8').split('# Preserve the original tutorial button artwork')[0]
    script=FIXTURE+"\nf=open(%s,'rb');f.read(8);retail=marshal.load(f);f.close()\n"%path_literal+CLASSES+'\nexec '+repr(source)+'\n'+CHECKS
    directory=root/'build/chat-flex'
    directory.mkdir(parents=True,exist_ok=True)
    fixture=directory/'retail-test.py'
    fixture.write_bytes(script.encode('ascii'))
    if args.native_enumerator:
        subprocess.run([str(args.native_enumerator.resolve()),str(client),str(fixture)],check=True)
    else:
        powershell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
        subprocess.run([str(powershell),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(root/'scripts/run-python23.ps1'),'-PythonDll',str(client/'Python23.dll'),'-ScriptFile',str(fixture)],check=True)

if __name__=='__main__':
    main()

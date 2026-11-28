"""Run the retail horn mode, picker, insertion and broadcast in Python 2.3.

Calls into widgets are recorded; this does not claim a rendered GPU screenshot.
"""
import argparse
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def literal(value):
    return repr(str(value).encode('gbk'))[1:]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    script = '''import marshal
CodeType=type(compile('pass','test','exec'))
FunctionType=type(lambda:None)
class Holder: pass
def child(code,path):
    for name in path.split('/'):
        code=[c for c in code.co_consts if type(c)==CodeType and c.co_name==name][0]
    return code
def load(path):
    f=open(path,'rb');f.read(8);code=marshal.load(f);f.close();return code
'''
    script += 'lobby=load(%s)\n' % literal(args.client_root/'res/uiRes/uiSelRoom.pyc')
    script += 'room=load(%s)\n' % literal(args.client_root/'res/uiRes/uiRoom.pyc')
    script += '''enabled={};images={};pages=[];inserts=[];texts={};rich=[];rects={};animations=[]
value_channel_winrect=906;value_channel_clientrect=907;value_channel_captionrect=908
value_channel_itemtext=207;broadcastColor=(1,2,3,255)
facePage=0;facePageNum=5;memberFacePage=0;memberFacePageNum=1
soundUI='sound';msgcnt=3;ChatMode=0;isMemberFace=0
def Win_GetCurScreen(): return screen
def GetBugleNumber(): return bugles
def Win_SetImg(p,v): images[p]=v
def Win_EnableWidget(p,v): enabled[p]=v
def Win_SetText(p,v): texts[p]=v
def Win_SetColorText(*args): rich.append(args)
def Win_GetRect(p,c): return rects.get((p,c),(40,430,484,17))
def Win_SetRect(p,c,*r): rects[p,c]=r
def Win_SetValue(*args): animations.append(('value',args))
def Win_ShowWidget(*args): animations.append(('show',args))
def Win_SetDrawColor(*args): pass
def Win_SetFocus(*args): pass
def PlaySound(*args): pass
def Win_FocusOnInsert(p,v): inserts.append((p,v))
def setFacePage(*args): pages.append(('lobby',args))
def setRoomFacePage(*args): pages.append(('room',args))
def getMyIdx(): return 0
def qqtStaffBadgePath(p): return ''
def qqtAdventureIconLevel(p): return -1
longtype=long
faceIconList=['/m11']+['']*23+['/1']+['']*150
'''
    source = (ROOT/'scripts/feature-ui/bugle_faces_fragment.py').read_text(encoding='utf-8')
    script += 'fragment=%s\n' % literal(source.replace('coding: utf-8', 'coding: ascii'))
    bugle = (ROOT/'scripts/feature-ui/bugle_badges_fragment.py').read_text(encoding='utf-8')
    script += 'broadcastFragment=%s\n' % literal(bugle.replace('coding: utf-8', 'coding: ascii'))
    script += '''for screen,retail,rootName in (('selRoom',lobby,'UI_children_selRoom'),('room',room,'UI_children_room')):
    for key in ('UI_children_selRoom','UI_children_room'):
        if globals().has_key(key): del globals()[key]
    host=Holder();host.children=Holder();area=Holder();area.children=Holder()
    host.children.chatArea=area
    area.children.faceBtn=Holder();area.children.faceBtn.children=Holder()
    dlg=Holder();dlg.children=Holder();dlg.children.choose=Holder()
    area.children.faceBtn.children.faceDlg=dlg
    if screen=='room':
        area.children.chatPanel=Holder();area.children.chatPanel.children=Holder()
        speaker=Holder();speaker.children=Holder();speaker.children.words=Holder()
        area.children.chatPanel.children.speaker0=speaker
    globals()[rootName]=host
    ChangeChatMode=FunctionType(child(lobby,'ChangeChatMode'),globals())
    nativeChoose=FunctionType(child(retail,rootName+'/children/chatArea/children/faceBtn/children/faceDlg/children/choose/OnClick'),globals())
    select=FunctionType(child(retail,rootName+'/children/chatArea/children/faceBtn/children/faceDlg/children/box/children/face0/OnClick'),globals())
    base='UI.'+screen+'.chatArea'
    bugles=10;ChatMode=0;isMemberFace=0
    ChangeChatMode(1)
    assert ChatMode==1 and enabled[base+'.faceBtn.faceDlg.choose']==0
    nativeChoose('test');assert isMemberFace==0
    exec fragment
    ChangeChatMode(1)
    assert ChatMode==1 and enabled[base+'.faceBtn.faceDlg.choose']==1
    dlg.children.choose.OnClick('test')
    assert isMemberFace==1 and ChatMode==1
    picker='lobby'
    if screen=='room': picker='room'
    assert pages[-1]==(picker,(0,1)),pages[-1]
    select('test');assert inserts[-1]==(base+'.chatEdit','/m11')
    ChangeChatMode(0);assert isMemberFace==1 and ChatMode==0
    ChangeChatMode(1);assert isMemberFace==1 and ChatMode==1
    dlg.children.choose.OnClick('test');assert isMemberFace==0
    select('test');assert inserts[-1]==(base+'.chatEdit','/1')
    bugles=0;ChangeChatMode(1);assert ChatMode==0
    if screen=='room':
        words=speaker.children.words
        assert words.type=='MULTIEDIT' and words.maxline==1 and words.rowspace==0
    # Run the actual retail queue and native name-length layout. The wrapper
    # must replace plain text in every screen without altering UIN routing.
    qqtOriginalBroadcast=FunctionType(child(lobby,'NotifyBroadcast'),globals())
    InitSpeaker=FunctionType(child(lobby,'InitSpeaker'),globals())
    NotifyRemoveMsg=FunctionType(child(lobby,'NotifyRemoveMsg'),globals())
    bmsg=[0]*3;namebuf=['']*3;msgbuf=['']*3;uinbuf=[0]*3
    exec broadcastFragment
    for n in range(4):
        qqtOriginalBroadcast('player',1000001+n,'says: /m11 /m22')
        assert uinbuf[0]==1000001+n and namebuf[0]=='player'
        assert texts[base+'.chatPanel.speaker0.words']=='playersays: /m11 /m22'
        assert not rich
    if screen=='room':
        p='UI.room.chatArea.chatPanel.speaker0'
        parent=Win_GetRect(p,value_channel_winrect)
        assert rects[p+'.words',value_channel_winrect][:2]==(parent[0]+12,parent[1]+3)
        assert rects[p+'.words',value_channel_captionrect][:2]==(0,0)
screen='game';rich=[]
qqtOriginalBroadcast('player',1000001,'says: /m11')
assert texts['UI.game.broadcastZone.speaker.words']=='playersays: /m11'
assert not rich
assert texts['UI.game.broadcastZone.speaker']==''
# Reproduce the reported flow with the actual retail queue, scene restore,
# and expiry bytecode, not synthetic equivalents. Run with single/multiple
# messages, badges and faces; scene reuse starts with deliberately stale text.
def qqtStaffBadgePath(p):
    if p==1700000102: return 'patrol.img'
    return ''
def assertSceneText(expected):
    if screen=='game':
        parent='UI.game.broadcastZone.speaker'
        assert texts.get(parent)==''
        assert texts.get(parent+'.words')==expected[0]
    else:
        for panel in ('chatPanel','kinchatPanel','wisperPanel'):
            for i in range(msgcnt):
                parent='UI.'+screen+'.chatArea.'+panel+'.speaker%d'%i
                assert texts.get(parent+'.words')==expected[i],(parent,texts.get(parent+'.words'),expected[i])
                if screen=='room': assert texts.get(parent+'.nameBtn')==''

def expectedQueueText():
    result=['']*msgcnt
    for i in range(msgcnt):
        if bmsg[i]: result[i]=qqtBugleBadgeSlots[i]+namebuf[i]+msgbuf[i]
    return result

IsPopo=0;CurXeffectSubID=0
for count in (1,3):
    screen='selRoom';bmsg=[0]*3;namebuf=['']*3;msgbuf=['']*3;uinbuf=[0]*3
    qqtBugleBadgeSlots=['']*3
    for n in range(count):
        qqtOriginalBroadcast('/<level=1700000102>player',1000001+n,'says: /m11 #%d'%n)
    savedQueue=(bmsg[:],namebuf[:],msgbuf[:],uinbuf[:])
    expected=expectedQueueText()
    # Includes return to room/lobby and re-entry to an already used game UI.
    for screen in ('room','game','room','selRoom','game'):
        if screen=='game':
            texts['UI.game.broadcastZone.speaker.words']='previous game stale text'
        animations=[]
        qqtNativeInitSpeaker()
        nativeAnimations=animations[:]
        animations=[]
        InitSpeaker()
        assert animations==nativeAnimations, 'scene animation changed'
        assert (bmsg,namebuf,msgbuf,uinbuf)==savedQueue,'scene change mutated queue'
        assertSceneText(expected)
    # Oldest expires first; removing another queued slot must not clear the
    # latest in-game message. Expiry also keeps the retail fade/hide calls.
    for remaining in range(count-1,-1,-1):
        before=bmsg[:];animations=[]
        qqtNativeRemoveBugle()
        nativeState=bmsg[:];nativeAnimations=animations[:]
        bmsg=before;animations=[]
        NotifyRemoveMsg()
        assert bmsg==nativeState and animations==nativeAnimations
        expected=expectedQueueText()
        assertSceneText(expected)
    for screen in ('selRoom','room','game'):
        InitSpeaker()
        assertSceneText(['']*3)
    # A new ordinary message after expiry cannot inherit the former badge.
    screen='room'
    qqtOriginalBroadcast('normal',2000001,'new')
    assertSceneText(['normalnew','',''])
print 'PASS: actual retail queue, lobby broadcast -> create room -> game -> return/reentry; single/multiple messages, badge/face preservation, expiry and stale cleanup; original animation calls unchanged'
print 'LIMIT: widget calls recorded; no game process or GPU rendering'

'''
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    shell = Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
                    str(ROOT/'scripts/run-python23.ps1'), '-PythonDll', str(args.client_root/'python23.dll'),
                    '-ScriptFile', str(args.output.resolve())], check=True)


if __name__ == '__main__':
    main()

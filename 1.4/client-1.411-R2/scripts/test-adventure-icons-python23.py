"""Exercise real retail level callbacks with the new icons in Python 2.3."""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

def literal(value): return repr(str(value).encode('gbk'))[1:]

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--output',type=Path,required=True)
    parser.add_argument('--fragment',type=Path,help='Override only the icon fragment for a retained-old-code regression.')
    args=parser.parse_args()
    root=Path(__file__).resolve().parents[1]
    spec=importlib.util.spec_from_file_location('patch',root/'scripts/patch-python23-feature-ui.py')
    patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    script='import marshal\nCodeType=type(compile("pass","test","exec"))\nFunctionType=type(lambda:None)\n'
    for module in ('uiMain','uiRoom','uiSelRoom','uiShop','uiGame','uiLogin','uiLogo','uiSelSect'):
        script+='compile(%r,%r,"exec")\n'%(patch.payload_for(root/('scripts/feature-ui/'+module+'.py')).decode('ascii'),module)
    for module in ('levelCFG','uiSelRoom'):
        script+='f=open(%s,"rb");f.read(8);code=marshal.load(f);f.close()\n'%literal(args.client_root/'res/uiRes'/ (module+'.pyc'))
        if module=='levelCFG': script+='exec code\n'
        else:
            script+='for c in code.co_consts:\n    if type(c)==CodeType and c.co_name in ("ui_GetLevelMainPath","ui_GetLevelSubPath"):\n        globals()[c.co_name]=FunctionType(c,globals())\n'
    script+='points=(0,1000,50000,1000000,428326799,1631150000)\n'
    script+='before=[(ui_GetLevelMainPath(p),ui_GetLevelSubPath(p)) for p in points]\n'
    script+='''# Use the retail Enter handler: it sends chat/confirms passwords,
# and must not be required to announce the capability on a fresh connection.
def child(parent,name):
    return [c for c in parent.co_consts if type(c)==CodeType and c.co_name==name][0]
retailEnter=FunctionType(child(child(code,'UI_children_selRoom'),'OnEnter'),globals())
initCalls=[];readyCalls=[];enterCalls=[]
def SectionChat(*args): readyCalls.append(('section',args))
def RoomChat(*args): readyCalls.append(('room',args))
def qqtSendFeatureCommand(inRoom,command):
    transport='section'
    if inRoom: transport='room'
    readyCalls.append((transport,(0,command)))
    return 1
drawCalls=[]
def Win_SetColorText(*args): drawCalls.append(args);return 91
class UI_children_selRoom:
    def OnInit(*args,**kwargs):
        initCalls.append(('lobby',args,kwargs));return 23
    OnEnter=retailEnter
class UI_children_room:
    def OnInit(*args,**kwargs):
        initCalls.append(('room',args,kwargs));return 42
Win_IsVisible=lambda path:0
doUI=lambda *args:enterCalls.append(args)
'''
    fragment=(args.fragment or root/'scripts/feature-ui/adventure_icons_fragment.py').read_text(encoding='utf-8')
    script+='nativeTextBeforeImport=Win_SetColorText\n'
    script+='exec %s\n'%literal(fragment.replace('coding: utf-8','coding: ascii'))
    script+='''assert readyCalls==[]
assert Win_SetColorText is nativeTextBeforeImport
# No keyboard event or outgoing player message occurs before these entries.
assert UI_children_selRoom.__dict__['OnInit']('login',reason='new')==23
assert readyCalls==[('section',(0,'/qqt adventure-icons ready'))],readyCalls
assert initCalls==[('lobby',('login',),{'reason':'new'})]
assert UI_children_room.__dict__['OnInit']('direct-room')==42
assert readyCalls[-1]==('room',(0,'/qqt adventure-icons ready'))
first=UI_children_selRoom.__dict__['OnInit']
qqtInstallAdventureIconInit(UI_children_selRoom,0)
assert first is UI_children_selRoom.__dict__['OnInit']
UI_children_selRoom.__dict__['OnInit']('reconnect')
assert len(readyCalls)==3
UI_children_selRoom.__dict__['OnEnter']()
assert enterCalls==[('UI.selRoom.chatArea.sendBtn','OnClick')]
assert len(readyCalls)==3
'''
    script+='assert before==[(ui_GetLevelMainPath(p),ui_GetLevelSubPath(p)) for p in points]\n'
    script+='''presentationFailures=[]
for n in range(41):
    token=1700000000+n
    assert ui_GetLevelMainPath(token)==qqtAdventureIconPath(n)
    ribbon=''
    if 1<=n<=30: ribbon=Level().getMinLevel(n,1)
    if ui_GetLevelSubPath(token)!=ribbon: presentationFailures.append(('missing-ribbon',n))
'''
    script+='clientRoot=%s\n' % literal(args.client_root)
    script+='''for n in range(1,31):
    f=open(clientRoot+'/'+Level().getMinLevel(n,1),'rb');f.close()
# The native name hyperlink and routing account stay intact. Only the one
# server-inserted Content token moves to the existing level slot.
header='/<kin=2>/<level=12345>/<name=17:uin=1000001>'
name='/<level=1700000103>player'
says='\\xcb\\xb5:'
for n in (0,1,9,10,20,21,23,26,29,30,31,40):
    token='/<level=%d>'%(1700000000+n)
    content='  hello /<level=1700000104> literal'
    old=header+name+says+token+' '+content
    expected=header.replace('/<level=12345>',token)+name+says+content
    result=Win_SetColorText('UI.room.chatArea.chatList',old,1,2,3,4)
    if drawCalls[-1]!=('UI.room.chatArea.chatList',expected,1,2,3,4):
        presentationFailures.append(('body-badge',n))
    assert result==91
    compact=header+name+token+' '+content
    compactExpected=header.replace('/<level=12345>',token)+name+content
    Win_SetColorText('UI.game.chatDlg.chatList',compact)
    if drawCalls[-1]!=('UI.game.chatDlg.chatList',compactExpected):
        presentationFailures.append(('compact-body-badge',n))
    Win_SetColorText('UI.game.chatDlg.chatList',expected,5,6,7)
    assert drawCalls[-1]==('UI.game.chatDlg.chatList',expected,5,6,7)
    Win_SetColorText('UI.playerInfo.status',old)
    assert drawCalls[-1]==('UI.playerInfo.status',old)
sample=header+'player'+says+'/<level=1700000040> hi'
unchanged=('system '+sample, '/<level=1700000040> body only',
           header+'player'+says+'/<level=1700000041> invalid',
           header+'player'+says+'/<level=1700000101> staff',
           header+'player'+says+'/<level='+'9'*100+'> invalid',
           header+u'player\\u8bf4:/<level=\\u00b2> invalid',
           header+'player'+says+'ordinary competitive text',
           header.replace('/<level=12345>','/<level=1700000031>')+'player'+says+'/<level=1700000009> player text')
for value in unchanged:
    Win_SetColorText('UI.room.chatArea.chatList',value)
    assert drawCalls[-1]==('UI.room.chatArea.chatList',value),value
unicodeOld=header+u'player\\u8bf4:/<level=1700000031> text'
unicodeExpected=header.replace('/<level=12345>','/<level=1700000031>')+u'player\\u8bf4:text'
Win_SetColorText('UI.game.chatList',unicodeOld)
if drawCalls[-1]!=('UI.game.chatList',unicodeExpected): presentationFailures.append(('unicode-body-badge',31))
# Actual native staff history line (audit/root/NATIVE-CHAT-FIXTURE.json against
# the installed QQTSection.dll): a staff sender gets a plain level-badged line
# with no kin/level/name header, and the server's one courage prefix in Content
# is the second gold icon. Keep the staff badge, drop only that server prefix,
# and leave the retail "<kin=-1>" no-family marker for the redraw route.
staffLine=lambda role,n,text:'/<level=%d>TestStaff'%(1700000100+role)+says+'/<level=%d> '%(1700000000+n)+text
for role in (1,2,3,4,5):
    for n in (0,1,9,10,20,21,23,26,29,30,31,40):
        raw=staffLine(role,n,'hello')
        want='/<kin=-1>/<level=%d>TestStaff'%(1700000100+role)+says+'hello'
        Win_SetColorText('UI.game.chatList',raw)
        if drawCalls[-1]!=('UI.game.chatList',want): presentationFailures.append(('staff-badge',role,n))
        if drawCalls[-1][1].count('/<level=')!=1: presentationFailures.append(('staff-single-badge',role,n))
        # A chat-list redraw hands our own output back: it must stay inert.
        Win_SetColorText('UI.game.chatList',want)
        assert drawCalls[-1]==('UI.game.chatList',want)
        Win_SetColorText('UI.room.chatArea.chatList',raw,1,2)
        assert drawCalls[-1]==('UI.room.chatArea.chatList',want,1,2)
literal='/<level=1700000009> player text'
raw=staffLine(1,31,literal)
want='/<kin=-1>/<level=1700000101>TestStaff'+says+literal
Win_SetColorText('UI.room.chatArea.chatList',raw)
assert drawCalls[-1]==('UI.room.chatArea.chatList',want)
# The player's own tag survives a redraw, including our marker plus text that
# tries to look like native routing.
Win_SetColorText('UI.room.chatArea.chatList',want)
assert drawCalls[-1]==('UI.room.chatArea.chatList',want)
nasty=staffLine(2,5,'hello /<name=1:uin=2> /<level=1700000009> x')
nastyWant='/<kin=-1>/<level=1700000102>TestStaff'+says+'hello /<name=1:uin=2> /<level=1700000009> x'
Win_SetColorText('UI.game.chatList',nasty)
assert drawCalls[-1]==('UI.game.chatList',nastyWant)
Win_SetColorText('UI.game.chatList',nastyWant)
assert drawCalls[-1]==('UI.game.chatList',nastyWant)
# Root's counterexample: the player's own text starts with a competitive level
# tag and a name tag, so the kin route would treat 12345 as the header and eat
# the courage tag after the player's "says:". The exact marker plus staff badge
# must be recognised before that route.
trap=staffLine(3,5,'/<level=12345>/<name=1:uin=2>'+says+'/<level=1700000009> hi')
trapWant='/<kin=-1>/<level=1700000103>TestStaff'+says+trap[len(staffLine(3,5,'')):]
Win_SetColorText('UI.room.chatArea.chatList',trap)
assert drawCalls[-1]==('UI.room.chatArea.chatList',trapWant)
Win_SetColorText('UI.room.chatArea.chatList',trapWant)
assert drawCalls[-1]==('UI.room.chatArea.chatList',trapWant)
assert qqtAdventureChatLine(trapWant)==trapWant
assert qqtAdventureChatLine(trap)==trapWant
staffPlainUnchanged=('/<level=1700000104>TestStaff'+says+'hello',
                     staffLine(3,31,'hello').replace('> ','>',1),
                     '/<level=1700000103>TestStaff'+says+'/<level=12345> hello',
                     '/<level=1700000103>TestStaff'+says+'/<level=1700000041> hello',
                     '/<level=1700000103>TestStaff'+says+'/<level=1700000102> hello',
                     '/<level=12345>TestStaff'+says+'/<level=1700000031> hello')
for value in staffPlainUnchanged:
    Win_SetColorText('UI.game.chatList',value)
    assert drawCalls[-1]==('UI.game.chatList',value),value
staffUnicode=u'/<level=1700000102>TestStaff\\u8bf4:/<level=1700000031> text'
staffUnicodeWant=u'/<kin=-1>/<level=1700000102>TestStaff\\u8bf4:text'
Win_SetColorText('UI.game.chatList',staffUnicode)
if drawCalls[-1]!=('UI.game.chatList',staffUnicodeWant): presentationFailures.append(('staff-unicode',2))
Win_SetColorText('UI.playerInfo.status',staffLine(1,31,'hello'))
assert drawCalls[-1]==('UI.playerInfo.status',staffLine(1,31,'hello'))
# Multiple UI modules must not wrap twice or consume a player's literal tag.
if 'qqtInstallAdventureChatText' in globals():
    installed=Win_SetColorText
    qqtInstallAdventureChatText(globals())
    assert installed is Win_SetColorText
    literalText='/<level=1700000009> player text'
    raw=header+'player'+says+'/<level=1700000040> '+literalText
    Win_SetColorText('UI.room.chatArea.chatList',raw)
    once=drawCalls[-1][1]
    Win_SetColorText('UI.room.chatArea.chatList',once)
    assert drawCalls[-1][1]==once and once.endswith(literalText)
if presentationFailures: raise AssertionError(presentationFailures)
'''
    script+='assert ui_GetLevelMainPath(1700000031)=="object/ui/level/adventure/031.img"\n'
    script+='assert ui_GetLevelMainPath(1700000040)=="object/ui/level/adventure/040.img"\n'
    script+='assert qqtAdventureIconLevel(1699999999)==-1 and qqtAdventureIconLevel(1700000041)==-1\n'
    script+='for i,role in enumerate(("admin","patrol","streamer","referee","captain")):\n    token=1700000101+i\n    assert ui_GetLevelMainPath(token)=="object/ui/level/staff/"+role+".img"\n    assert ui_GetLevelSubPath(token)==""\n'
    script+='Win_GetCurScreen=lambda:"game"\nWin_IsVisible=lambda path:1\n'
    script+='assert ui_GetLevelMainPath(1000000)==""\nassert ui_GetLevelMainPath(1700000103)=="object/ui/level/staff/streamer.img"\n'
    script+='Win_GetCurScreen=lambda:"room"\nassert before==[(ui_GetLevelMainPath(p),ui_GetLevelSubPath(p)) for p in points]\n'
    script+='original=ui_GetLevelMainPath\nqqtInstallAdventureIconCallbacks(globals())\nassert original is ui_GetLevelMainPath\n'
    script+='sent=[]\nqqtSendFeatureCommand=lambda *args:sent.append(args)\nSectionChat=lambda *args:sent.append(args)\nqqtAdventureIconsHello()\nqqtAdventureIconsHello()\nassert sent==[(0,"/qqt adventure-icons ready")]*2\n'
    # A minimal profile host tests the compiled Python 2.3 fragment, including
    # every projection boundary and independence from the selected lower tier.
    script+='class TStatic: pass\nclass Static: pass\nclass Holder: pass\n'
    script+='qqtAdventureTierChildren=Holder()\nQQTAdventureTierLabel=Holder()\nQQTAdventureLevelValue=Holder()\nQQTAdventureCourageLabel=Holder()\nqqtUpdateAdventureProfile=lambda:None\n'
    script+='exec %s\n'%literal((root/'scripts/feature-ui/adventure_tier_data.py').read_text(encoding='utf-8').replace('coding: utf-8','coding: ascii'))
    script+='exec %s\n'%literal((root/'scripts/feature-ui/adventure_profile_icon_fragment.py').read_text(encoding='utf-8').replace('coding: utf-8','coding: ascii'))
    script+='assert QQTAdventureProfileIcon.rect==(38,0,25,25)\nassert QQTAdventureLevelValue.rect[0]>=63\nassert QQTAdventureCourageLabel.rect[1]>=25\n'
    script+='for n in range(41):\n    p=qqtAdventureTierStats[n][5]\n    assert qqtAdventureLevelForProjection(p)==n\n    if n: assert qqtAdventureLevelForProjection(p-1)==n-1\n'
    script+='detail=Holder();detail.m_stGameInfo=Holder();detail.m_stGameInfo.m_dwExtPoint=1428326799\n'
    script+='GetPlayerDetail=lambda:detail\nWin_IsVisible=lambda path:1\nuiPlayerInfoDlg="profile"\nuiPveInfoDlg="profile.pve"\n'
    script+='drawn=[]\nWin_SetImg=lambda *args:drawn.append(args)\nqqtAdventureTierSelected=1\nqqtUpdateAdventureProfile()\n'
    script+='assert drawn==[("profile.pve.qqtRankIcon","object/ui/level/adventure/040.img")]\n'
    script+='print "PASS: retail Python 2.3 callbacks; 30 retained ribbons; body token moved to nickname; plain staff line keeps one staff badge, drops only the server courage prefix and stays inert on redraw; staff/name/account/text preserved; 41 boundaries; reconnect and actual profile rank"\n'
    args.output.parent.mkdir(parents=True,exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    shell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(root/'scripts/run-python23.ps1'),
                    '-PythonDll',str(args.client_root/'python23.dll'),'-ScriptFile',str(args.output.resolve())],check=True)

if __name__=='__main__': main()

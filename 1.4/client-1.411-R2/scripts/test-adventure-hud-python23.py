"""Run the retail PVE HUD initializer and the new badges in Python 2.3."""
import argparse
import importlib.util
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
    spec = importlib.util.spec_from_file_location('patch', ROOT/'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    assert (args.client_root/'object/ui/room/char/icon_xxm_room.img').exists(), 'role 200 portrait asset missing'
    script = '''import marshal
import sys
CodeType=type(compile('pass','test','exec'))
FunctionType=type(lambda:None)
class TStatic: pass
class TLabel: pass
class TButton: pass
class TDlg: pass
dt_left=0;dt_center=1;dt_vcenter=4
class TLevelIcon: pass
class Holder: pass
class Auto(Holder):
    def __getattr__(self,name):
        if name.startswith('__') and name.endswith('__'): raise AttributeError(name)
        value=Auto();setattr(self,name,value);return value
class Static: pass
def stub(name):
    def call(*args,**kwargs): return 0
    return call
maskColor=(0,0,0,255)
zoneChooseColor=(255,255,255,255)
def find(code,name):
    if code.co_name==name: return code
    for item in code.co_consts:
        if type(item)==CodeType:
            found=find(item,name)
            if found is not None: return found
    return None
def load(path):
    f=open(path,'rb');f.read(8);code=marshal.load(f);f.close();return code
'''
    script += 'exec load(%s)\n' % literal(args.client_root/'res/uiRes/levelCFG.pyc')
    script += 'mainRetail=load(%s)\n' % literal(args.client_root/'res/uiRes/uiMain.pyc')
    script += "TLevelIcon=type(TStatic)('TLevelIcon',(TStatic,),FunctionType(find(mainRetail,'TLevelIcon'),globals())())\n"
    script += 'retail=load(%s)\n' % literal(args.client_root/'res/uiRes/uiGame.pyc')
    # The retail HUD indexes its own 23-entry g_RoleNameList for the portrait
    # before it writes name/HP. Recover that real tuple from the deployed
    # bytecode by running the module top level until the native widget tree is
    # unavailable. A padded test list would hide the boundary under test.
    script += '''
roleEnv={'__name__':'uiGameRoleProbe'}
roleEnv.update(globals())
for roleAttempt in range(400):
    try:
        exec retail in roleEnv
        break
    except NameError:
        roleInfo=sys.exc_info();roleMissing=str(roleInfo[1]).split("'")[1]
        roleEnv[roleMissing]=stub(roleMissing)
    except:
        break
g_RoleNameList=roleEnv.get('g_RoleNameList')
assert type(g_RoleNameList)==tuple and len(g_RoleNameList)==23,g_RoleNameList
assert g_RoleNameList[0]=='' and g_RoleNameList[9]=='boy' and g_RoleNameList[22]=='girl',g_RoleNameList
print 'real retail g_RoleNameList entries=%d' % len(g_RoleNameList)
'''
    script += '''UI_children_game=Holder();UI_children_game.children=Auto()
pve=FunctionType(find(retail,'pvePlayerList'),globals())()
UI_children_game.children.pvePlayerList=type(TStatic)('pvePlayerList',(TStatic,),pve)
UI_children_game.children.broadcastZone=Auto()
UI_children_game.children.broadcastZone.children=Auto()
UI_children_game.children.broadcastZone.children.speaker=Auto()
UI_children_game.children.pveFuncDlg=Auto()
ui_InitPVEPlayer=FunctionType(find(retail,'ui_InitPVEPlayer'),globals())
g_DefPlayerCnt=4;g_PVEPlayerCnt=0;g_PVEPlayerID=[]
images={};shown={};texts={};life=[];textCalls=[];failLife=[];failImages={};pveReads=[]
def Win_SetImg(path,image):
    if path in failImages: raise ValueError('optional image unavailable')
    images[path]=image
def Win_ShowWidget(path,state): shown[path]=state
def Win_SetText(path,text):
    if failLife and path.endswith('.playerLife'): raise RuntimeError('hud binding lost')
    texts[path]=text;textCalls.append(path)
def Win_SetStripTotalNum(path,n): life.append(('total',path,n))
def Win_SetStripNum(path,n): life.append(('current',path,n))
def Win_SetStripDestNum(path,n): life.append(('dest',path,n))
players=[];seats={}
readyCalls=[]
def RoomChat(*args): pass
def SectionChat(*args): pass
def SetWisperPlayer(*args): pass
qqtfeatures=type(sys)('qqtfeatures')
def featureCommand(inRoom,command): readyCalls.append((inRoom,command));return 1
qqtfeatures.feature_command=featureCommand
sys.modules['qqtfeatures']=qqtfeatures
def GetPVEPlayerInfo():
    pveReads.append(1)
    return players
def GetSeatInfo(seat): return seats.get(seat)
'''
    script += 'exec %r\n' % patch.payload_for(ROOT/'scripts/feature-ui/uiGame.py').decode('ascii')
    script += '''def member(pid,uin,projected):
    seat=Holder();seat.player=Holder();p=seat.player
    p.m_nPlayerID=pid;p.m_dwUin=uin;p.m_stGameInfo=Holder()
    p.m_stGameInfo.m_dwExtPoint=projected
    return seat
def actor(pid,points):
    p=Holder();p.m_nPlayerID=pid;p.m_nPoints=points
    p.m_nRoleID=1;p.m_nHP=1400;p.m_szNickName='player'
    return p
base='UI.game.pvePlayerList.playerInfo0'
players=[actor(17,1000)]
for level in range(41):
    seats={6:member(17,1000001,qqtAdventureTierStats[level][5])}
    ui_InitPVEPlayer()
    assert readyCalls[-1:]==[(1,'/qqt adventure-icons ready')],readyCalls
    expected=qqtAdventureIconPath(level)
    assert images[base+'.qqtAdventureRank']==expected
    assert shown[base+'.qqtAdventureRank']==bool(expected)
    assert shown[base+'.levelIcon']==0
    assert shown[base+'.levelIcon.mainLevel']==0 and shown[base+'.levelIcon.minLevel']==0
    assert images[base+'.qqtAdventureRibbon']==qqtAdventureChatRibbonPath(level)
    assert shown[base+'.qqtAdventureRibbon']==bool(qqtAdventureChatRibbonPath(level))
    assert texts[base+'.playerLife']=='1400'
    assert g_PVEPlayerID==[17]
    assert life[-3:]==[('total',base+'.playerLifeLine',1400),('current',base+'.playerLifeLine',1400),('dest',base+'.playerLifeLine',1400)]
    if level: assert qqtAdventureHudLevel(qqtAdventureTierStats[level][5]-1)==level-1
# Seat order, player order, competitive score and lowered combat HP do not
# determine the real courage badge. Teammates each get their own rank.
players=[actor(9,0),actor(2,1000000),actor(5,50000),actor(17,1000)]
seats={0:member(17,4,qqtAdventureTierStats[40][5]),2:member(9,1,qqtAdventureTierStats[31][5]),5:member(5,3,qqtAdventureTierStats[34][5]),7:member(2,2,qqtAdventureTierStats[9][5])}
ui_InitPVEPlayer()
assert len(readyCalls)==42
for index,level in enumerate((31,9,34,40)):
    path='UI.game.pvePlayerList.playerInfo%d.qqtAdventureRank'%index
    assert images[path]==qqtAdventureIconPath(level)
for index in range(4):
    row=getattr(qqtPveRows,'playerInfo%d'%index)
    assert row.rect==(0,80+90*index,1,1)
    assert row.children.qqtAdventureRank.rect==(0,60,25,25)
    assert row.children.qqtAdventureRibbon.rect==(0,60,20,20)
    assert row.children.playerName.rect[0]>=row.children.qqtAdventureRank.rect[2]+4
    assert row.children.playerName.rect[2]>=96
    assert row.rect[1]+85<=80+90*(index+1)
# New route/missing metadata: no stale badge or guessed competitive rank.
players=[actor(19,1000)];seats={}
ui_InitPVEPlayer()
assert len(readyCalls)==43
for index in range(4):
    path='UI.game.pvePlayerList.playerInfo%d.qqtAdventureRank'%index
    assert images[path]=='' and shown[path]==0
    assert images[path.replace('qqtAdventureRank','qqtAdventureRibbon')]==''
for point in (0,1000,50000,1000000,428326799,1631150000):
    info=Level().getInfo(point)
    assert ui_GetLevelMainPath(point)==Level().getMainLevel(info[1])
    assert ui_GetLevelSubPath(point)==Level().getMinLevel(info[1],info[2])
for level in range(41):
    assert ui_GetLevelMainPath(1700000000+level)==qqtAdventureIconPath(level)
    expectedRibbon=''
    if 1<=level<=30: expectedRibbon=Level().getMinLevel(level,1)
    assert ui_GetLevelSubPath(1700000000+level)==expectedRibbon
screen='game';pveVisible=1
Win_GetCurScreen=lambda:screen
Win_IsVisible=lambda path:pveVisible
assert ui_GetLevelMainPath(1000000)=='' and ui_GetLevelSubPath(1000000)==''
assert ui_GetLevelMainPath(1700000040)=='object/ui/level/adventure/040.img'
for screen,pveVisible in (('game',0),('room',1),('selroom',1),('login',1)):
    info=Level().getInfo(1000000)
    assert ui_GetLevelMainPath(1000000)==Level().getMainLevel(info[1])
    assert ui_GetLevelSubPath(1000000)==Level().getMinLevel(info[1],info[2])

# ---- New full-model role (200) and damaged role data ---------------------
def pentry(pid,role,hp,name,points=1000):
    p=Holder();p.m_nPlayerID=pid;p.m_nRoleID=role;p.m_nHP=hp;p.m_szNickName=name;p.m_nPoints=points;return p
def prow(index,field):
    return 'UI.game.pvePlayerList.playerInfo%d.%s'%(index,field)
def assertRow(index,pid,roleIcon,hp,name):
    assert texts[prow(index,'playerName')]==name,(index,texts.get(prow(index,'playerName')),name)
    assert texts[prow(index,'playerLife')]==str(hp),(index,texts.get(prow(index,'playerLife')),hp)
    entries=[item for item in life if item[1]==prow(index,'playerLifeLine')][-3:]
    assert entries==[('total',prow(index,'playerLifeLine'),hp),
                     ('current',prow(index,'playerLifeLine'),hp),
                     ('dest',prow(index,'playerLifeLine'),hp)],entries
    assert images[prow(index,'playerIcon')]==roleIcon,(index,images.get(prow(index,'playerIcon')),roleIcon)
    assert g_PVEPlayerID[index]==pid,(g_PVEPlayerID,pid)
xxm='object/ui/room/char/icon_xxm_room.img'
# The new role raises the retail tuple IndexError before name/HP; every row
# must still be published from the same live list.
players=[pentry(31,200,7300,'newrole'),pentry(32,9,5100,'second'),pentry(33,21,4400,'third')]
seats={}
ui_InitPVEPlayer()
assertRow(0,31,xxm,7300,'newrole')
assertRow(1,32,'object/ui/room/char/icon_boy.img',5100,'second')
assertRow(2,33,'object/ui/room/char/icon_tb.img',4400,'third')
assert shown['UI.game.pvePlayerList.playerInfo3']==0
assert texts[prow(3,'playerName')]=='',texts.get(prow(3,'playerName'))
# Same role in the last row and as the fourth player.
players=[pentry(41,22,6100,'girlrow'),pentry(42,200,5900,'tail200')]
ui_InitPVEPlayer()
assertRow(0,41,'object/ui/room/char/icon_girl.img',6100,'girlrow')
assertRow(1,42,xxm,5900,'tail200')
players=[pentry(51,9,3300,'a'),pentry(52,21,2200,'b'),pentry(53,22,1100,'c'),pentry(54,200,900,'newfourth')]
ui_InitPVEPlayer()
assertRow(3,54,xxm,900,'newfourth')
# Unknown/monster/out-of-range roles never borrow another portrait and never
# abort the remaining rows.
players=[pentry(61,201,8000,'prince'),pentry(62,999,7000,'badrole'),pentry(63,9,6000,'ok')]
ui_InitPVEPlayer()
assert images[prow(0,'playerIcon')]=='' and images[prow(1,'playerIcon')]=='',images
assertRow(0,61,'',8000,'prince')
assertRow(1,62,'',7000,'badrole')
assertRow(2,63,'object/ui/room/char/icon_boy.img',6000,'ok')
# Leaving players leave no stale name/HP behind the hidden row.
players=[pentry(71,9,5000,'keep'),pentry(72,21,4000,'gone')]
ui_InitPVEPlayer()
players=[pentry(71,9,5000,'keep')]
ui_InitPVEPlayer()
assert shown['UI.game.pvePlayerList.playerInfo1']==0
assert texts[prow(1,'playerName')]=='' and texts[prow(1,'playerLife')]=='',texts.get(prow(1,'playerName'))
# A single initialization pass: each visible row is written once, no hidden
# second pass that could mask a failure or double the work.
players=[pentry(84,200,1234,'once'),pentry(85,9,4321,'twice')]
del textCalls[:]
del pveReads[:]
ui_InitPVEPlayer()
assert len(pveReads)==1,('core and badge must share one snapshot',len(pveReads))
assert textCalls.count(prow(0,'playerName'))==1,textCalls
assert textCalls.count(prow(0,'playerLife'))==1,textCalls
assert textCalls.count(prow(1,'playerName'))==1 and textCalls.count(prow(1,'playerLife'))==1,textCalls
# A failed optional portrait must not keep a departed player's text alive.
failImages[prow(1,'playerIcon')]=1
players=[pentry(84,200,1234,'once')]
ui_InitPVEPlayer()
assert shown['UI.game.pvePlayerList.playerInfo1']==0
assert texts[prow(1,'playerName')]=='' and texts[prow(1,'playerLife')]==''
failImages.clear()
# A broken core binding must surface instead of silently keeping old HP.
players=[pentry(86,9,999,'surfaced')]
failLife.append(1)
raised=0
try:
    ui_InitPVEPlayer()
except RuntimeError:
    raised=1
del failLife[:]
assert raised,'core HP write failure was swallowed'
players=[pentry(87,200,777,'after-fail')]
ui_InitPVEPlayer()
assertRow(0,87,xxm,777,'after-fail')
# Two games: different PIDs, order, names and end-of-game HP must rebind.
players=[pentry(81,9,777,'old-a'),pentry(82,21,888,'old-b')]
ui_InitPVEPlayer()
players=[pentry(91,21,11,'new-a'),pentry(92,200,22,'new-b'),pentry(93,9,33,'new-c')]
ui_InitPVEPlayer()
assertRow(0,91,'object/ui/room/char/icon_tb.img',11,'new-a')
assertRow(1,92,xxm,22,'new-b')
assertRow(2,93,'object/ui/room/char/icon_boy.img',33,'new-c')
# HP is copied verbatim: no clamp, no cap fill.
players=[pentry(94,200,0,'zero'),pentry(95,9,65535,'max')]
ui_InitPVEPlayer()
assertRow(0,94,xxm,0,'zero')
assertRow(1,95,'object/ui/room/char/icon_boy.img',65535,'max')
# Extreme competitive points must not abort the row either.
players=[pentry(97,200,1500,'hugepts',2147483647),pentry(98,9,1600,'negpts',-1)]
ui_InitPVEPlayer()
assertRow(0,97,xxm,1500,'hugepts')
assertRow(1,98,'object/ui/room/char/icon_boy.img',1600,'negpts')
# Damaged native data: a row without level/role still publishes name and HP.
class BrokenRow(Holder): pass
broken=BrokenRow();broken.m_nPlayerID=96;broken.m_nHP=1234;broken.m_szNickName='partial'
players=[broken]
ui_InitPVEPlayer()
assert texts[prow(0,'playerLife')]=='1234'
assert texts[prow(0,'playerName')]=='partial'
assert life[-1]==('dest',prow(0,'playerLifeLine'),1234)
print 'new role 200 portrait via existing room asset; unknown roles stay blank; all four rows and departures refreshed; HP copied verbatim'

print 'PASS: retail PVE initializer; real rank/player ID matching; all 41 thresholds; 4 HUD slots; HP unchanged; stale cleanup; battle chat tokens; competitive callbacks preserved'
'''
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    shell = Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
                    str(ROOT/'scripts/run-python23.ps1'), '-PythonDll', str(args.client_root/'python23.dll'),
                    '-ScriptFile', str(args.output.resolve())], check=True)

if __name__ == '__main__':
    main()

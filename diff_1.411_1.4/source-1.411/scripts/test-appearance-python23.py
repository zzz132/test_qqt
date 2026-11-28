"""Compile all shipped UI payloads and execute appearance callbacks in retail Python 2.3."""
import argparse,importlib.util,subprocess,os
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
def main():
 p=argparse.ArgumentParser();p.add_argument('--client-root',type=Path,required=True);p.add_argument('--output',type=Path,required=True);p.add_argument('--ui-directory',type=Path);a=p.parse_args()
 spec=importlib.util.spec_from_file_location('patcher',ROOT/'scripts/patch-python23-feature-ui.py');m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
 script="import sys,marshal\n"
 for name in ('uiMain','uiRoom','uiGame','uiSelRoom','uiShop','uiLogin','uiLogo','uiSelSect'):
  payload=m.payload_for(ROOT/'scripts/feature-ui'/(name+'.py')).decode('ascii')
  if a.ui_directory:
   script+="f=open(%r,'rb');f.read(8);code=marshal.load(f);f.close()\n"%str((a.ui_directory/(name+'.pyc')).resolve())
   script+="payloads=[v for v in code.co_consts if isinstance(v,str) and 'QQT_FEATURE_UI_V1' in v]\n"
   script+="assert len(payloads)==1 and payloads[0]==%r\n"%payload
   script+='compile(payloads[0],%r,"exec")\n'%name
  else:script+='compile(%r,%r,"exec")\n'%(payload,name)
 script+=SETUP
 script+='\nexec %r\n'%m.ascii_gbk_source((ROOT/'scripts/feature-ui/appearance_fragment.py').read_text('utf8'))
 script+=CHECKS
 script+='\nexec %r\n'%m.ascii_gbk_source((ROOT/'scripts/feature-ui/appearance_decorations_fragment.py').read_text('utf8'))
 script+=DECOR
 a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_bytes(script.encode('ascii'))
 subprocess.run([str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(a.client_root/'python23.dll'),'-ScriptFile',str(a.output.resolve())],check=True)
SETUP=r"""
class TButton:pass
class TDlg:pass
class TLabel:pass
class TStatic:pass
class Holder:pass
UI=Holder();UI.children=Holder()
dt_center=1;dt_vcenter=2;dt_left=4
values=[(1<<21)-1]*4;calls=[];texts={};images={};visible={};screen='room'
def Win_SetDrawColor(*args):pass
def Win_SetText(path,text):texts[path]=text
def Win_GetText(path):return texts.get(path,'0')
def Win_SetImg(path,image,*args):images[path]=image
def Win_ShowWidget(path,value):visible[path]=value
moves=[];positions={}
def Win_Move2Pos(path,x,y):
 moves.append((path,x,y))
 old=positions[path];dx=x-old[0];dy=y-old[1]
 for child,pos in positions.items():
  if child==path or child.startswith(path+'.'):positions[child]=(pos[0]+dx,pos[1]+dy)
def Win_GetX(path):return positions[path][0]
def Win_GetY(path):return positions[path][1]
def Win_Timer(*args):pass
def ui_setCapture(path):visible[path]=1
def Win_GetCurScreen():return screen
def GetLocalUin():return 1000001
native=type(sys)('qqtfeatures')
def read():return tuple(values)
def save(a,b,c,d):values[:]=[a,b,c,d];calls.append(tuple(values));return 1
native.appearance_matrix=read;native.appearance_matrix_set=save
sys.modules['qqtfeatures']=native
"""
CHECKS=r"""
for scene in ('room','game'):
 root='UI.'+scene+'.qqtAppearanceSettings'
 positions[root]=(150,25)
 for name,w in QQTAppearanceSettings.children.__dict__.items():
  if hasattr(w,'rect'):positions[root+'.'+name]=(150+w.rect[0],25+w.rect[1])
qqtAppearanceOpen()
assert len(qqtAppearanceRows)==18
assert positions['UI.room.qqtAppearanceSettings.group0']==(170,157)
assert positions['UI.room.qqtAppearanceSettings.cell1_0']==(395,177)
for row in range(len(qqtAppearanceRows)):
 kind,slot,label=qqtAppearanceRows[row]
 if kind=='slot':
  for column in (1,3):
   before=qqtAppearanceDraft[:]
   qqtAppearanceToggle(row,column)
   assert qqtAppearanceDraft[column]==before[column]^(1<<slot)
   qqtAppearanceToggle(row,column)
qqtAppearanceToggle(1,0)
assert qqtAppearanceDraft[0]&1==0 and qqtAppearanceDraft[1]&1==1 and len(calls)==0
qqtAppearanceSave();assert len(calls)==1 and values[0]&1==0
screen='game';qqtAppearanceOpen();assert qqtAppearanceDraft==values
assert ('UI.game.qqtAppearanceSettings',24,25) in moves
assert positions['UI.game.qqtAppearanceSettings.group0']==(44,157)
assert positions['UI.game.qqtAppearanceSettings.cell1_0']==(269,177)
qqtAppearanceSwitch(1);assert len(qqtAppearanceRows)==8
assert positions['UI.game.qqtAppearanceSettings.group2']==(44,260)
qqtAppearanceFold(0);assert positions['UI.game.qqtAppearanceSettings.group2']==(44,243)
qqtAppearanceFold(0)
qqtAppearanceToggle(0,3);assert qqtAppearanceDraft[3]&(1<<13)==0
qqtAppearanceClose();assert values[3]&(1<<13)!=0
qqtAppearanceOpen()
assert not visible['UI.game.qqtAppearanceSettings.hideEquipment']
assert visible['UI.game.qqtAppearanceSettings.save']
qqtAppearanceSwitch(0)
assert visible['UI.game.qqtAppearanceSettings.hideEquipment']
assert not visible['UI.game.qqtAppearanceSettings.save']
before=values[:]
qqtAppearanceFold(0)
QQTAppearanceSettings.children.hideEquipment().OnClick()
assert qqtAppearanceDraft==[mask&~((1<<13)-1) for mask in before]
assert values==before and len(calls)==1
QQTAppearanceSettings.children.equipSave().OnClick()
assert values==qqtAppearanceDraft and len(calls)==2
qqtAppearanceFold(0)
# Native UI builder enumerates direct class dictionaries, so every control
# must be declared directly, with geometry inside its parent.
for name,w in QQTAppearanceSettings.children.__dict__.items():
 if not hasattr(w,'rect'):continue
 x,y,width,height=w.rect
 assert x>=0 and y>=0 and x+width<=500 and y+height<=550
 for scene in ('room','game'):
  root='UI.'+scene+'.qqtAppearanceSettings';path=root+'.'+name
  if not visible.get(path,1):continue
  px,py=positions[path];ox,oy=positions[root]
  assert px>=ox and py>=oy and px+width<=ox+500 and py+height<=oy+550
for name in ('all','noForge','cancel','save','equipAll','equipNoForge','hideEquipment','equipCancel','equipSave','tab0','tab1'):
 scheme=getattr(QQTAppearanceSettings.children,name).framescheme[0]
 assert scheme[:6]==(0,0,0,0,0,0) and scheme[6:]==(1,1)
# Use actual Python 2.3 class enumeration, not Python 3 insertion order or
# initlayer alone. Retail adds each sibling's native prelayer before sorting.
backgroundLayers=[];contentLayers=[];sibling=0
for name,widget in QQTAppearanceSettings.children.__dict__.items():
 if not hasattr(widget,'rect'):continue
 if issubclass(widget,TLabel):
  assert widget.style&32768 and widget.pluslayer==0,name
 layer=sibling+getattr(widget,'initlayer',0);sibling+=1
 if name in ('group0','group1','group2','group3','group4','note'):backgroundLayers.append(layer)
 else:contentLayers.append(layer)
assert max(backgroundLayers)<min(contentLayers)
print 'PASS: original Python 2.3 decoration hit-through, zero focus boost and sibling ordering:',sibling
print 'PASS: eight payloads compiled; Python 2.3 absolute room/game positions, folds, columns, button frames, cancel/save'
"""
DECOR=r"""
texts['UI.room.player1.uin']='1000001';texts['UI.room.player2.uin']='1000002'
values[0]=values[0]&~(1<<19)
Win_SetImg('UI.room.player1.namecard','new-card.img')
Win_SetImg('UI.room.player2.namecard','other-card.img')
Win_SetImg('UI.shop.namecardPreview.namecard','preview.img')
assert images['UI.room.player1.namecard']=='' and images['UI.room.player2.namecard']=='other-card.img'
assert images['UI.shop.namecardPreview.namecard']=='preview.img'
values[0]=values[0]|(1<<19);qqtAppearanceRefreshDecorations()
assert images['UI.room.player1.namecard']=='new-card.img'
Win_SetImg('UI.room.player1.namecard','');qqtAppearanceRefreshDecorations()
assert images['UI.room.player1.namecard']==''
# Same-seat owner changes re-evaluate self versus others without stale art.
Win_SetImg('UI.room.player1.namecard','replacement.img');values[2]=values[2]&~(1<<19)
texts['UI.room.player1.uin']='1000003';qqtAppearanceRefreshDecorations()
assert images['UI.room.player1.namecard']==''
print 'PASS: self/others decorations, save refresh, slot reuse, native clear and shop preview exclusion'
"""
if __name__=='__main__':main()

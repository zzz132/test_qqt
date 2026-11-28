"""Mock same-version PVE parent geometry, mode changes and callback reentry."""
import builtins, sys
from pathlib import Path
sys.modules['__builtin__'] = builtins
base=Path(__file__).with_name('feature-ui')
appearance=(base/'appearance_fragment.py').read_text(encoding='utf-8')
game_source=(base/'uiGame.py').read_text(encoding='utf-8')
class Holder: pass
class TButton: pass
class TStatic: pass
class TDlg: pass
class TLabel: pass

game=Holder();game.children=Holder(); game.children.broadcastZone=Holder()
game.children.broadcastZone.children=Holder();game.children.broadcastZone.children.speaker=Holder()
pve=Holder();pve.children=Holder();pve.children.storageBtn=Holder();pve.children.leaveBtn=Holder()
game.children.pveFuncDlg=pve
game.children.playerListDlg=Holder()
game.children.playerListDlg.children=Holder()
game.children.playerListDlg.children.leave=Holder()
calls=[]
def native_storage(*args): calls.append(('storage_click',args))
def native_leave(*args): calls.append(('leave_click',args))
pve.children.storageBtn.OnClick=native_storage;pve.children.leaveBtn.OnClick=native_leave
def native_init():calls.append(('init',))
game.OnInit=native_init
def mode(value):calls.append(('mode',value))
def rect(path,ch,x,y,w,h):calls.append(('rect',path,ch,(x,y,w,h)))
def text(path,value):calls.append(('text',path,value))
def image(path,value):calls.append(('image',path,value))
def show(path,value):calls.append(('show',path,bool(value)))
ns={'__name__':'game-appearance-test','TButton':TButton,'TStatic':TStatic,'TDlg':TDlg,'TLabel':TLabel,
    'dt_center':1,'dt_vcenter':2,'UI_children_game':game,'ui_SetGameMode':mode,'GameType':0,
    'Win_SetRect':rect,'Win_SetText':text,'Win_SetImg':image,'Win_ShowWidget':show,
    'value_channel_winrect':1,'value_channel_clientrect':2,'value_channel_captionrect':3}
main=sys.modules['__main__']; old=main.__dict__.get('ui_SetGameMode')
try:
 exec(compile(appearance,'appearance','exec'),ns)
 exec(compile(game_source,'game','exec'),ns)
 leave_callback=pve.children.leaveBtn.OnClick
 assert getattr(leave_callback,'qqtGameContestLeaveWrapped',0)==1
 leave_callback(None)
 assert calls[-1]==('leave_click',(None,))
 assert pve.rect==(560,538,241,64) and pve.bkimage==''
 assert pve.children.storageBtn.rect==(75,10,95,45)
 assert pve.children.leaveBtn.rect==(172,8,52,48)
 assert pve.children.qqtBackdrop.rect==(60,0,181,64)
 assert pve.children.qqtBackdrop.style==32768 and pve.children.qqtBackdrop.pluslayer==0
 assert pve.children.qqtAppearance.rect==(0,36,63,26)
 assert pve.children.storageBtn.OnClick is native_storage and pve.children.leaveBtn.OnClick is leave_callback
 for child in (pve.children.qqtBackdrop,pve.children.qqtAppearance):
  assert {'rect','bkimage'} <= set(vars(child))
 assert 'OnClick' in vars(pve.children.qqtAppearance)
 opens=[];ns['qqtAppearanceOpen']=lambda:opens.append(1);pve.children.qqtAppearance.OnClick(None);assert opens==[1]
 assert not [c for c in calls if c[0]=='rect']
 def check(value,adventure):
  mark=len(calls);ns['ui_SetGameMode'](value);events=calls[mark:]
  parent='UI.game.pveFuncDlg'
  def win(path,r):assert ('rect',path,1,r) in events
  win(parent,(560,538,241,64) if adventure else (620,538,181,64))
  win(parent+'.storageBtn',(635,548,95,45))
  win(parent+'.leaveBtn',(732,546,52,48))
  win(parent+'.qqtBackdrop',(620,538,181,64))
  win(parent+'.qqtAppearance',(560,574,63,26))
  for path,w,h in [(parent+'.storageBtn',95,45),(parent+'.leaveBtn',52,48),(parent+'.qqtAppearance',63,26)]:
   assert ('rect',path,2,(0,0,w,h)) in events and ('rect',path,3,(0,0,w,h)) in events
  assert ('show',parent+'.qqtAppearance',adventure) in events
  assert ('show',parent+'.qqtBackdrop',adventure) in events
  assert ('show','UI.game.qqtAppearance',not adventure) in events
  assert not [x for x in events if x[0]=='show' and x[1] in (parent+'.storageBtn',parent+'.leaveBtn')]
  assert ('image',parent,'' if adventure else 'object/ui/game/dlg_pveFunc.img') in events
 check(2,True);check(0,False)
 fake_before=calls.count(('init',))
 for _ in range(3):exec(compile(game_source,'game','exec'),ns)
 assert getattr(game.OnInit,'qqtAppearanceInitWrapped',0)
 ns['GameType']=2;game.OnInit();game.OnInit()
 assert calls.count(('init',))==fake_before+2
 assert pve.children.storageBtn.OnClick is native_storage and pve.children.leaveBtn.OnClick is leave_callback
finally:
 if old is None:main.__dict__.pop('ui_SetGameMode',None)
 else:main.__dict__['ui_SetGameMode']=old
print('PASS mock: parent/backdrop/storage/leave/appearance screen rects; PVE/competitive, native callbacks, re-exec')

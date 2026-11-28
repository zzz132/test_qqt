"""Client-local matrix callbacks: independent columns, cancel/save and screen changes."""
from pathlib import Path
import sys,types,unittest
from unittest.mock import patch
SOURCE=Path(__file__).with_name('feature-ui')/'appearance_fragment.py'
class Native(types.ModuleType):
 def __init__(self):
  super().__init__('qqtfeatures');self.values=[(1<<21)-1]*4;self.available=True;self.saves=0
 def appearance_matrix(self):return tuple(self.values)
 def appearance_matrix_set(self,*values):
  if not self.available:return 0
  self.values=list(values);self.saves+=1;return 1

class RetailLayout:
 """Absolute widget positions, including recursive native parent movement.

 Contract checked against gameUI.dll's 0x100284c7/0x1002850f. This models
 layout and the native hit/focus-layer contract, not the game's renderer.
 """
 def __init__(self,ns,screen,calls):
  self.ns,self.calls=ns,calls
  self.root='UI.'+screen+'.qqtAppearanceSettings'
  panel=ns['QQTAppearanceSettings'];x,y,w,h=panel.rect
  self.widgets={self.root:panel};self.rects={self.root:(x,y,w,h)}
  self.visible={};self.texts={};self.images={};self.colors={};self.prelayers={};self.focus=None
  for name,widget in vars(panel.children).items():
   if not hasattr(widget,'rect'):continue
   path=self.root+'.'+name;cx,cy,cw,ch=widget.rect
   self.widgets[path]=widget;self.rects[path]=(x+cx,y+cy,cw,ch)
   self.prelayers[path]=len(self.prelayers)
 def effective_layer(self,path):
  # 0x1003027d changes focus; 0x1002a139 toggles its layer flag.
  # 0x1002f053 adds the default 10000 boost while that flag is set.
  return (self.prelayers.get(path,0)+getattr(self.widgets[path],'initlayer',0)+
          (getattr(self.widgets[path],'pluslayer',10000) if self.focus==path else 0))
 def paint_order(self):
  return sorted((path for path in self.widgets if path!=self.root and self.shown(path)),key=self.effective_layer)
 def move(self,path,x,y):
  self.calls.append(('Win_Move2Pos',(path,x,y)))
  old=self.rects[path];dx,dy=x-old[0],y-old[1]
  for child,(cx,cy,w,h) in list(self.rects.items()):
   if child==path or child.startswith(path+'.'):self.rects[child]=(cx+dx,cy+dy,w,h)
 def set(self,op,table,path,value):
  self.calls.append((op,(path,value)));table[path]=value
 def color(self,path,*value):
  self.calls.append(('Win_SetDrawColor',(path,)+value));self.colors[path]=value
 def capture(self,path):
  self.calls.append(('ui_setCapture',(path,)));self.visible[path]=True
 def shown(self,path):
  return self.visible.get(self.root,False) and self.visible.get(path,getattr(self.widgets[path],'visible',True))
 def hit_at(self,x,y):
  for path in reversed(self.paint_order()):
   widget=self.widgets[path]
   cx,cy,w,h=self.rects[path]
   if cx<x<cx+w and cy<y<cy+h:
    return self.root if getattr(widget,'style',0)&32768 else path
  return self.root
 def button_at(self,x,y):
  path=self.hit_at(x,y)
  if not issubclass(self.widgets[path],self.ns['TButton']):raise AssertionError(('not an action',x,y,path))
  return path
 def click(self,x,y):
  path=self.hit_at(x,y);self.focus=path
  if issubclass(self.widgets[path],self.ns['TButton']):self.widgets[path].OnClick(None)
  return path
 @staticmethod
 def frame(widget,state='normal'):
  # Native e4 bits: disabled=8, pressed=2, hover=1, normal=0.
  pair={'pressed':0,'hover':1,'normal':2,'disabled':3}[state]
  scheme=getattr(widget,'framescheme',[(0,)*8])[0]
  start,end=scheme[pair*2:pair*2+2]
  assert start==end,'Fixture expects static frame per button state'
  return start

class MatrixTests(unittest.TestCase):
 def fixture(self,native=None,screen='room'):
  native=native or Native();calls=[];ns={'__name__':'matrix','dt_center':1,'dt_vcenter':2,'dt_left':4}
  for name in ('TButton','TDlg','TLabel'):ns[name]=type(name,(),{})
  ns['Win_GetCurScreen']=lambda:screen
  with patch.dict(sys.modules,{'qqtfeatures':native}):exec(SOURCE.read_text('utf8'),ns)
  layout=RetailLayout(ns,screen,calls);ns['_layout']=layout
  for op,table in [('Win_SetText',layout.texts),('Win_SetImg',layout.images),('Win_ShowWidget',layout.visible)]:
   ns[op]=lambda path,value,op=op,table=table:layout.set(op,table,path,value)
  ns['Win_Move2Pos']=layout.move;ns['Win_GetX']=lambda path:layout.rects[path][0];ns['Win_GetY']=lambda path:layout.rects[path][1]
  ns['Win_SetDrawColor']=layout.color;ns['ui_setCapture']=layout.capture
  return ns,native,calls
 def test_independent_columns_cancel_and_save(self):
  n,native,calls=self.fixture();n['qqtAppearanceOpen']()
  self.assertEqual(len(n['qqtAppearanceRows']),18)
  n['qqtAppearanceToggle'](1,0)
  self.assertEqual(n['qqtAppearanceDraft'][0]&1,0)
  self.assertEqual(n['qqtAppearanceDraft'][1]&1,1)
  self.assertEqual(native.saves,0)
  n['qqtAppearanceClose']();n['qqtAppearanceOpen']()
  self.assertEqual(n['qqtAppearanceDraft'],native.values)
  n['qqtAppearanceToggle'](1,3);n['qqtAppearanceSave']()
  self.assertEqual(native.values[3]&1,0)
  other,_,_=self.fixture(native,'game');other['qqtAppearanceOpen']()
  self.assertEqual(other['qqtAppearanceDraft'],native.values)
  self.assertEqual(other['qqtAppearancePath'](),'UI.game.qqtAppearanceSettings')
 def test_groups_tab_unsupported_forge_and_errors(self):
  n,native,calls=self.fixture();n['qqtAppearanceOpen']();n['qqtAppearanceRow'](0)
  self.assertEqual(len(n['qqtAppearanceRows']),14)
  n['qqtAppearanceSwitch'](1);self.assertEqual(len(n['qqtAppearanceRows']),8)
  before=n['qqtAppearanceDraft'][:];n['qqtAppearanceToggle'](1,1)
  self.assertEqual(before,n['qqtAppearanceDraft'])
  n['qqtAppearanceToggle'](0,0);n['qqtAppearanceToggle'](0,3)
  self.assertFalse(n['qqtAppearanceDraft'][0]&(1<<13));self.assertFalse(n['qqtAppearanceDraft'][3]&(1<<13))
  native.available=False;n['qqtAppearanceSave']();self.assertEqual(native.saves,0)
  self.assertEqual(calls[-1][0],'Win_SetText')
 def test_every_native_part_has_independent_forge_control(self):
  n,native,calls=self.fixture();n['qqtAppearanceOpen']()
  for row,(kind,slot,label) in enumerate(n['qqtAppearanceRows']):
   if kind!='slot':continue
   for column in (1,3):
    before=n['qqtAppearanceDraft'][:];n['qqtAppearanceToggle'](row,column)
    expected=before[:];expected[column]^=1<<slot
    self.assertEqual(n['qqtAppearanceDraft'],expected,label)
    self.assertIn(('Win_ShowWidget',('UI.room.qqtAppearanceSettings.cell%d_%d'%(row,column),True)),calls)
  n['qqtAppearanceSave']();self.assertEqual(native.saves,1)
  n['qqtAppearanceOpen']();self.assertEqual(n['qqtAppearanceDraft'],native.values)
 def test_hide_all_equipment_preserves_non_equipment_and_saves_only_on_request(self):
  for screen in ('room','game'):
   with self.subTest(screen=screen):
    n,native,_=self.fixture(screen=screen)
    all_slots=n['qqtAppearanceAll']
    before=[all_slots^(1<<13),all_slots^(1<<16),all_slots^(1<<19),all_slots^(1<<13)]
    native.values=before[:]
    n['qqtAppearanceOpen']();m=n['_layout'];root=m.root
    equipment=('equipAll','equipNoForge','hideEquipment','equipCancel','equipSave')
    decor=('all','noForge','cancel','save')
    def click(name):
     x,y,w,h=m.rects[root+'.'+name]
     self.assertEqual(m.click(x+w//2,y+h//2),root+'.'+name)
    def check_footer(active,inactive,rects):
     ox,oy,_,_=m.rects[root]
     for name,(x,w) in zip(active,rects):
      path=root+'.'+name
      self.assertTrue(m.shown(path),path)
      self.assertEqual(m.rects[path],(ox+x,oy+512,w,26),path)
      self.assertEqual(m.button_at(ox+x+w//2,oy+525),path)
     for name in inactive:
      self.assertFalse(m.shown(root+'.'+name),name)
    check_footer(equipment,decor,((20,80),(107,104),(218,104),(329,63),(399,80)))
    click('equipNoForge')
    self.assertEqual(n['qqtAppearanceDraft'],[before[0],0,before[2],0])
    click('equipCancel');n['qqtAppearanceOpen']()
    click('arrow0');click('hideEquipment')
    expected=[mask & ~((1<<13)-1) for mask in before]
    self.assertEqual(n['qqtAppearanceDraft'],expected)
    self.assertEqual(native.values,before)
    click('arrow0')
    for row,(kind,_,_) in enumerate(n['qqtAppearanceRows']):
     if kind=='slot':
      for column in range(4):
       self.assertTrue(m.images[root+'.cell%d_%d'%(row,column)].endswith('check0.img'))
    click('tab1')
    check_footer(decor,equipment,((20,100),(130,104),(270,80),(360,120)))
    self.assertEqual(n['qqtAppearanceDraft'],expected)
    click('tab0');click('equipCancel');n['qqtAppearanceOpen']()
    self.assertEqual(n['qqtAppearanceDraft'],before)
    click('hideEquipment');click('equipSave')
    self.assertEqual(native.saves,1)
    n['qqtAppearanceOpen']()
    self.assertEqual(n['qqtAppearanceDraft'],expected)
 def test_game_modal_reserves_expression_toolbar_and_room_stays_centered(self):
  n,_,calls=self.fixture(screen='game');n['qqtAppearanceOpen']()
  move=('Win_Move2Pos',('UI.game.qqtAppearanceSettings',24,25))
  self.assertIn(move,calls)
  self.assertLess(calls.index(move),calls.index(('ui_setCapture',('UI.game.qqtAppearanceSettings',))))
  panel=n['QQTAppearanceSettings'];left,top=24,25
  self.assertLessEqual(left+panel.rect[2],550)
  self.assertLessEqual(top+panel.rect[3],600)
  for name in ('all','noForge','cancel','save','equipAll','equipNoForge','hideEquipment','equipCancel','equipSave','close'):
   x,y,w,h=getattr(panel.children,name).rect
   self.assertLessEqual(left+x+w,550,name)
  n,_,calls=self.fixture(screen='room');n['qqtAppearanceOpen']()
  self.assertFalse(any(name=='Win_Move2Pos' and args[0]=='UI.room.qqtAppearanceSettings' for name,args in calls))
  self.assertEqual(n['QQTAppearanceSettings'].rect,(150,25,500,550))
 def test_group_cards_reflow_without_changing_slot_identity(self):
  n,_,calls=self.fixture();n['qqtAppearanceOpen']()
  def position(path):return [a[1:] for op,a in calls if op=='Win_Move2Pos' and a[0].endswith(path)][-1]
  self.assertEqual(position('.group1'),(170,251))
  self.assertEqual(position('.group4'),(170,448))
  n['qqtAppearanceRow'](0)
  self.assertEqual(position('.group1'),(170,183))
  self.assertEqual(n['qqtAppearanceRows'][2][1],4)
  before=n['qqtAppearanceDraft'][0];n['qqtAppearanceToggle'](2,0)
  self.assertEqual(n['qqtAppearanceDraft'][0],before^(1<<4))
  n['qqtAppearanceSwitch'](1)
  self.assertEqual(position('.group2'),(170,260))
  self.assertEqual(position('.row7'),(195,349))
  self.assertIn(('Win_ShowWidget',('UI.room.qqtAppearanceSettings.note',1)),calls)
 def assert_screen_layout(self,n):
  model=n['_layout'];root=model.root;ox,oy,w,h=model.rects[root]
  for path,rect in model.rects.items():
   if path==root or not model.shown(path):continue
   x,y,cw,ch=rect
   self.assertGreaterEqual(x,ox,path);self.assertGreaterEqual(y,oy,path)
   self.assertLessEqual(x+cw,ox+w,path);self.assertLessEqual(y+ch,oy+h,path)
  for row,(kind,slot,label) in enumerate(n['qqtAppearanceRows']):
   if kind!='slot':continue
   for column in range(4):
    cell=root+'.cell%d_%d'%(row,column)
    if not model.shown(cell):continue
    x,y,cw,ch=model.rects[cell]
    hx,hy,hw,hh=model.rects[root+'.column%d'%column]
    self.assertLessEqual(abs(x+cw/2-hx-hw/2),1,(label,column))
    self.assertGreater(y,hy+hh,(label,column))
    self.assertEqual(model.button_at(x+cw/2,y+ch/2),cell)
 def test_absolute_geometry_all_folds_tabs_moved_roots_and_reopening(self):
  for screen in ('room','game'):
   n,_,_=self.fixture(screen=screen);n['qqtAppearanceOpen']();model=n['_layout']
   # Include a third origin so a hard-coded room/game offset cannot pass.
   origins=[model.rects[model.root][:2],(80,40)]
   for origin in origins:
    model.move(model.root,*origin)
    for tab,count in ((0,5),(1,3)):
     for mask in range(1<<count):
      with self.subTest(screen=screen,origin=origin,tab=tab,mask=mask):
       name='qqtAppearanceDecorGroups' if tab else 'qqtAppearanceGroups'
       n[name][:]=[bool(mask&(1<<i)) for i in range(count)]
       n['qqtAppearanceSwitch'](tab);self.assert_screen_layout(n)
    n['qqtAppearanceClose']();n['qqtAppearanceOpen']();self.assert_screen_layout(n)
 def test_actual_clicks_follow_fold_and_tab_and_save(self):
  for screen in ('room','game'):
   n,native,_=self.fixture(screen=screen);n['qqtAppearanceOpen']();m=n['_layout']
   def click(name):
    x,y,w,h=m.rects[m.root+'.'+name];return m.click(x+w/2,y+h/2)
   click('arrow0');self.assertEqual(n['qqtAppearanceRows'][2][1],4)
   before=n['qqtAppearanceDraft'][:];click('cell2_3')
   self.assertEqual(n['qqtAppearanceDraft'][3],before[3]^(1<<4))
   self.assertEqual(n['qqtAppearanceDraft'][:3],before[:3])
   click('tab1');click('cell0_1');click('save')
   self.assertFalse(native.values[1]&(1<<13));self.assertFalse(native.values[3]&(1<<4))
   self.assertEqual(native.saves,1);self.assertFalse(m.shown(m.root))
 def test_old_local_move_is_detected_by_screen_geometry(self):
  n,_,_=self.fixture()
  n['qqtAppearanceMove']=lambda root,path,x,y:n['Win_Move2Pos'](path,x,y)
  n['qqtAppearanceOpen']()
  with self.assertRaises(AssertionError):self.assert_screen_layout(n)
 def test_two_frame_controls_do_not_show_disabled_art_when_enabled(self):
  n,_,_=self.fixture();q=n['QQTAppearanceSettings'].children
  for button in [n['QQTAppearanceButton']]+[getattr(q,k) for k in ('tab0','tab1','all','noForge','cancel','save','equipAll','equipNoForge','hideEquipment','equipCancel','equipSave')]:
   for state in ('pressed','hover','normal'):self.assertEqual(RetailLayout.frame(button,state),0)
   self.assertEqual(RetailLayout.frame(button,'disabled'),1)
 def assert_backgrounds_below_content(self,n):
  model=n['_layout'];root=model.root
  backgrounds=[root+'.group%d'%i for i in range(5)]+[root+'.note']
  backgrounds=[p for p in backgrounds if model.shown(p)]
  content=[p for p in model.paint_order() if p not in backgrounds]
  self.assertLess(max(model.effective_layer(p) for p in backgrounds),min(model.effective_layer(p) for p in content))
 def test_sibling_prelayers_cannot_cover_labels_or_checkboxes(self):
  # Check the worst possible sibling order, independent of interpreter hashes:
  # all backgrounds receive the largest prelayers, all content the smallest.
  for screen in ('room','game'):
   n,_,_=self.fixture(screen=screen);n['qqtAppearanceOpen']();m=n['_layout']
   paths=list(m.prelayers)
   backgrounds=[p for p in paths if p.rsplit('.',1)[1] in ['group%d'%i for i in range(5)]+['note']]
   order=[p for p in paths if p not in backgrounds]+backgrounds
   m.prelayers={p:i for i,p in enumerate(order)}
   for tab,count in ((0,5),(1,3)):
    for mask in range(1<<count):
     with self.subTest(screen=screen,tab=tab,mask=mask):
      name='qqtAppearanceDecorGroups' if tab else 'qqtAppearanceGroups'
      n[name][:]=[bool(mask&(1<<i)) for i in range(count)]
      n['qqtAppearanceSwitch'](tab);self.assert_backgrounds_below_content(n)
 def test_previous_narrow_layer_bands_reproduce_content_occlusion(self):
  n,_,_=self.fixture();n['qqtAppearanceOpen']();m=n['_layout']
  for path,widget in m.widgets.items():
   if path==m.root:continue
   layer=getattr(widget,'initlayer',0)
   if layer in (1000,2000):widget.initlayer=layer//1000
  with self.assertRaises(AssertionError):self.assert_backgrounds_below_content(n)
 def test_previous_focus_boost_reproduces_one_faded_group(self):
  n,_,_=self.fixture();n['qqtAppearanceOpen']();m=n['_layout'];card=m.root+'.group1'
  widget=m.widgets[card];widget.style=0;widget.pluslayer=10000
  self.assert_backgrounds_below_content(n)
  x,y,w,h=m.rects[card]
  self.assertEqual(m.click(x+205,y+38),card) # Empty space between label and cells.
  self.assertGreater(m.effective_layer(card),m.effective_layer(m.root+'.cell6_0'))
  with self.assertRaises(AssertionError):self.assert_backgrounds_below_content(n)
  # Only this card rises; the adjacent head group keeps its original layer.
  self.assertLess(m.effective_layer(m.root+'.group0'),m.effective_layer(m.root+'.cell1_0'))
 def test_decoration_is_hit_transparent_and_cannot_rise_even_if_focused(self):
  for screen in ('room','game'):
   n,_,_=self.fixture(screen=screen);n['qqtAppearanceOpen']();m=n['_layout']
   for path,widget in m.widgets.items():
    if not issubclass(widget,n['TLabel']):continue
    self.assertTrue(widget.style&32768,path);self.assertEqual(widget.pluslayer,0,path)
    m.focus=path;self.assert_backgrounds_below_content(n)
   m.focus=None
   x,y,w,h=m.rects[m.root+'.group1'];before=n['qqtAppearanceDraft'][:]
   self.assertEqual(m.click(x+205,y+38),m.root)
   self.assertEqual(n['qqtAppearanceDraft'],before)
 def test_repeated_pointer_clicks_keep_backgrounds_below_content(self):
  for screen in ('room','game'):
   n,_,_=self.fixture(screen=screen);n['qqtAppearanceOpen']();m=n['_layout']
   for case in focus_click_cases(n):
    with self.subTest(screen=screen,case=case[0]):
     _,x,y,expected=case
     self.assertEqual(m.click(x,y),expected)
     self.assert_backgrounds_below_content(n)
   m.move(m.root,80,40);n['qqtAppearanceClose']();n['qqtAppearanceOpen']()
   self.assert_backgrounds_below_content(n)
 def test_retail_sailor_clothes_and_recipe_categories(self):
  import ast,configparser
  root=SOURCE.parents[2]/'deployment/9yue15/runtime/client-patched'
  tree=ast.parse((root/'object/itemCFG.py').read_text('latin1'))
  items=next(ast.literal_eval(node.value) for node in tree.body if isinstance(node,ast.Assign) and any(isinstance(t,ast.Name) and t.id=='itemList' for t in node.targets))
  self.assertEqual(items[452][0],'cladorn');self.assertEqual(items[2241][0],'cladorn')
  # Forge recipe categories are not renderer slots. Check the shipped catalog
  # so adding a real recipe cannot silently lose its UI control again.
  slots={'cap':0,'bhadorn':1,'thadorn':2,'hair':3,'face':4,'eye':4,'mouth':5,'ear':6,
         'cloth':7,'cladorn':8,'fpack':9,'npack':10,'leg':11,'foot':12,'bomb':13}
  config=configparser.ConfigParser(interpolation=None);config.read(root/'config/avatarforge.ini',encoding='latin1')
  n,_,_=self.fixture();checked=0
  for section in config.sections():
   if not section.startswith('forgetype.'):continue
   for key,value in config.items(section):
    if not key.startswith('item.'):continue
    for item_id in value.split():
     item=items.get(int(item_id))
     if item is None:continue  # Four legacy catalog IDs have no item entry.
     self.assertIn(item[0],slots,item)
     self.assertIn(slots[item[0]],n['qqtAppearanceForge'],item)
     checked+=1
  self.assertGreater(checked,1000)
 def test_plain_native_font_on_all_controls(self):
  n,_,_=self.fixture()
  for control in [n['QQTAppearanceButton']]+list(vars(n['QQTAppearanceSettings'].children).values()):
   if hasattr(control,'rect'):
    self.assertEqual(control.textsize,12)
    self.assertEqual(control.textEdgeType,-1)
 def test_layout_containment_and_no_gameplay_calls(self):
  n,_,_=self.fixture();panel=n['QQTAppearanceSettings']
  for name,control in vars(panel.children).items():
   if not hasattr(control,'rect'):continue
   x,y,w,h=control.rect;self.assertGreaterEqual(x,0);self.assertGreaterEqual(y,0)
   self.assertLessEqual(x+w,panel.rect[2],name);self.assertLessEqual(y+h,panel.rect[3],name)
  text=SOURCE.read_text('utf8')
  for forbidden in ('RoomChat(','SectionChat(','useItem(','TakeOff(','qqtSendFeatureCommand('):self.assertNotIn(forbidden,text)
def focus_click_cases(n):
 """Yield live pointer actions, allowing callers to run each callback in order."""
 m=n['_layout'];root=m.root
 def action(case,name):
  x,y,w,h=m.rects[root+'.'+name]
  return case,x+w//2,y+h//2,root+'.'+name
 for tab,count in ((0,5),(1,3)):
  yield action('tab%d'%tab,'tab%d'%tab)
  for mask in range(1<<count):
   name='qqtAppearanceDecorGroups' if tab else 'qqtAppearanceGroups'
   n[name][:]=[bool(mask&(1<<i)) for i in range(count)]
   n['qqtAppearanceRefresh']()
   for group in range(count):
    card=root+'.group%d'%group;x,y,w,h=m.rects[card]
    yield '%d-%d-blank%d'%(tab,mask,group),x+205,y+10,root
    yield action('%d-%d-fold%d'%(tab,mask,group),'arrow%d'%group)
    yield action('%d-%d-unfold%d'%(tab,mask,group),'arrow%d'%group)
   # Exercise a group heading through its real button, then restore the fold.
   if tab==0:
    yield action('heading-fold%d'%mask,'row0')
    yield action('heading-restore%d'%mask,'row0')
   for row,(kind,slot,label) in enumerate(n['qqtAppearanceRows']):
    if kind!='slot':continue
    for column in range(4):
     name='cell%d_%d'%(row,column)
     if m.shown(root+'.'+name):yield action('%d-%d-%s'%(tab,mask,name),name)
  yield action('all%d'%tab,'all' if tab else 'equipAll')
  yield action('noForge%d'%tab,'noForge' if tab else 'equipNoForge')
  if tab==0:yield action('hideEquipment','hideEquipment')

def export_native_focus_cases(output):
 """Use the actual dialog declarations/callbacks for the original DLL fixture."""
 count=0
 with Path(output).open('w',encoding='ascii',newline='\n') as stream:
  for screen in ('room','game'):
   n,_,_=MatrixTests().fixture(screen=screen);n['qqtAppearanceOpen']();m=n['_layout']
   # Adversarial sibling order also covers Python 2.3 hash enumeration.
   backgrounds=[m.root+'.group%d'%i for i in range(5)]+[m.root+'.note']
   order=[p for p in m.prelayers if p not in backgrounds]+backgrounds
   m.prelayers={p:i for i,p in enumerate(order)}
   for case,x,y,expected in focus_click_cases(n):
    # Keep the native input bounded while covering every fold/tab state,
    # blank area, heading, arrow, and each column of an actual slot.
    if '-cell' in case and not any(case.endswith('cell%d_%d'%(i,j)) for i in (0,1,2) for j in range(4)):
     m.click(x,y);continue
    paths=list(m.prelayers);rect=m.rects[m.root]
    fields=['case',screen+'-'+case,str(x),str(y),expected.rsplit('.',1)[1] if expected!=m.root else 'root']
    fields+=list(map(str,rect))+[str(len(paths))]
    stream.write(' '.join(fields)+'\n')
    for path in paths:
     widget=m.widgets[path]
     fields=[path.rsplit('.',1)[1]]+list(m.rects[path])+[int(m.shown(path)),int(issubclass(widget,n['TButton'])),
      getattr(widget,'style',0),getattr(widget,'initlayer',0),m.prelayers[path],getattr(widget,'pluslayer',10000),int(m.focus==path),int(path in backgrounds)]
     stream.write(' '.join(map(str,fields))+'\n')
    assert m.click(x,y)==expected
    count+=1
 print('Exported native pointer/focus cases:',count)

if __name__=='__main__':
 if len(sys.argv)==3 and sys.argv[1]=='--export-native-focus':export_native_focus_cases(sys.argv[2])
 else:unittest.main()

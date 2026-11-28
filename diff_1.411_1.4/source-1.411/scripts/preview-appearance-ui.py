"""Render actual appearance dialog declarations with shipped original UI assets (not a game screenshot)."""
import argparse,importlib.util,json
from pathlib import Path
from PIL import Image
ROOT=Path(__file__).resolve().parents[1]
def load(name):
 spec=importlib.util.spec_from_file_location(name,ROOT/'scripts'/name);m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m);return m

def main():
 p=argparse.ArgumentParser();p.add_argument('--client-root',type=Path,required=True);p.add_argument('--output',type=Path,required=True);p.add_argument('--sibling-order',type=Path);a=p.parse_args();a.output.mkdir(parents=True,exist_ok=True)
 test=load('test-equipment-appearance-ui.py');assets=load('install-task-ui-assets.py');decoder=load('preview-lucky-ui.py')
 resources=assets.resources()
 atlas=Image.open(a.client_root/'res/GBK12.bmp').convert('L')
 def native_text(text,color):
  width=len(text.encode('gbk'))*6
  result=Image.new('RGBA',(width,12));x=0
  for c in text:
   code=c.encode('gbk');advance=6
   if len(code)==1:gx,gy=code[0]*12,0
   else:gx,gy=(code[1]-64)*12,(code[0]-129+3)*12;advance=12
   result.paste(tuple(color),(x,0,x+advance,12),atlas.crop((gx,gy,gx+advance,gy+12)));x+=advance
  return result.resize((width*2,24),Image.Resampling.NEAREST)
 snapshots={}
 for scene in ('room','game'):
  ns,native,calls=test.MatrixTests().fixture(screen=scene);ns['qqtAppearanceOpen']();model=ns['_layout']
  if a.sibling_order:
   entries=[line.split('\t') for line in a.sibling_order.read_text('ascii').splitlines() if line]
   order={model.root+'.'+name:int(index) for name,index,layer in entries}
   assert set(order)==set(model.prelayers),'Sibling snapshot must match the current dialog declarations'
   model.prelayers=order
  for tab,name in [(0,'equipment'),(1,'decorations')]:
   ns['qqtAppearanceSwitch'](tab)
   test.MatrixTests().assert_screen_layout(ns)
   test.MatrixTests().assert_backgrounds_below_content(ns)
   root=model.root;ox,oy,pw,ph=model.rects[root]
   # Paint the entire screen first. A misplaced child must stay misplaced,
   # not be silently interpreted as parent-relative or clipped by a crop.
   canvas=Image.new('RGBA',(1600,1200),(43,57,69,255))
   panel=decoder.decode(resources['qqt_matrix_panel.img'])[0]
   canvas.alpha_composite(panel.resize((pw*2,ph*2),Image.Resampling.NEAREST),(ox*2,oy*2))
   widgets=[]
   for path in model.paint_order():
    w=model.widgets[path]
    x,y,width,height=model.rects[path]
    img=model.images.get(path,getattr(w,'bkimage',''))
    caption=model.texts.get(path,getattr(w,'caption',''))
    frame=test.RetailLayout.frame(w)
    widgets.append({'path':path,'screen_rect':[x,y,width,height],'image':img,'frame':frame,'text':caption,'effective_layer':model.effective_layer(path)})
    if img:
     data=resources.get(Path(img).name)
     if Path(img).name=='btn_cross.img':
      # Four-state original close control; use its real normal frame too.
      data=(a.client_root/img).read_bytes()
     if data:
      image=decoder.decode(data,frame)[0]
      assert ox<=x and oy<=y and x+image.width<=ox+pw and y+image.height<=oy+ph,(path,'image escapes panel')
      canvas.alpha_composite(image.resize((image.width*2,image.height*2),Image.Resampling.NEAREST),(x*2,y*2))
    if caption:
     assert w.textsize==12 and w.textEdgeType==-1,(name,path,'preview must match native text')
     art=native_text(caption,model.colors.get(path,getattr(w,'drawcolor',(18,78,112,255))))
     assert art.width<=width*2,(name,path,caption,art.width,width*2)
     tx=x*2
     if getattr(w,'textstyle',0)&ns['dt_center']:tx+=(width*2-art.width)//2
     canvas.alpha_composite(art,(tx,y*2+((height*2-art.height)//2 if getattr(w,'textstyle',0)&ns['dt_vcenter'] else 0)))
   key=scene+'-'+name;snapshots[key]={'root_screen_rect':[ox,oy,pw,ph],'widgets':widgets}
   canvas.convert('RGB').resize((800,600),Image.Resampling.NEAREST).save(a.output/(key+'-screen.png'))
   crop=canvas.crop((ox*2,oy*2,(ox+pw)*2,(oy+ph)*2)).convert('RGB')
   crop.save(a.output/(key+'.png'));crop.resize((pw,ph),Image.Resampling.NEAREST).save(a.output/(key+'-1x.png'))
   if scene=='room':
    crop.save(a.output/(name+'.png'));crop.resize((pw,ph),Image.Resampling.NEAREST).save(a.output/(name+'-1x.png'))
  button=ns['QQTAppearanceSettings'].children.save
  states=Image.new('RGBA',(480,26),(43,57,69,255))
  for i,state in enumerate(('normal','hover','pressed','disabled')):
   frame=test.RetailLayout.frame(button,state)
   art=decoder.decode(resources[Path(button.bkimage).name],frame)[0]
   states.alpha_composite(art,(120*i,0))
  states.save(a.output/'save-button-states.png')
 (a.output/'screen-layouts.json').write_text(json.dumps(snapshots,ensure_ascii=False,indent=2),'utf8')
 print('PASS: room/game x both tabs; absolute screen bounds, click regions, native button states and GBK12 glyphs; offline preview only')
if __name__=='__main__':main()

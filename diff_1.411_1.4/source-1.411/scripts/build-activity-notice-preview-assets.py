from pathlib import Path
import importlib.util,json,sys,argparse
from PIL import Image
ROOT=Path(__file__).resolve().parents[1]
parser=argparse.ArgumentParser(description='Build GM preview assets from the original game controls and GBK12 bitmap font.')
parser.add_argument('--client-root',type=Path,required=True)
parser.add_argument('--output',type=Path,default=ROOT/'internal/server/gm/web')
args=parser.parse_args();OUT=args.output;OUT.mkdir(parents=True,exist_ok=True)
sys.path.insert(0,str(ROOT/'scripts'))
def load(name):
 s=importlib.util.spec_from_file_location(name,ROOT/'scripts'/name);m=importlib.util.module_from_spec(s);s.loader.exec_module(m);return m
client=args.client_root
read=load('stage-hd-ui.py').archive_reader(client);decode=load('preview-lucky-ui.py').decode
data=load('install-task-ui-assets.py').resources()['qqt_rules_dialog.img']
im,size,origin,_=decode(data);bg=Image.new('RGBA',size);bg.alpha_composite(im,origin)
for name,xy in [('btn_cross',(321,30)),('btn_confirm',(286,277))]:
 im,size,origin,_=decode(read('object/ui/common/'+name+'.img'));bg.alpha_composite(im,(xy[0]+origin[0],xy[1]+origin[1]))
bg.save(OUT/'notice-preview.png')
atlas=Image.open(client/'res/GBK12.bmp').convert('L');rgba=Image.new('RGBA',atlas.size,'white');rgba.putalpha(atlas);rgba.save(OUT/'notice-font.png')
glyphs={chr(i):[i*12,0,6] for i in range(32,127)}
for a in range(129,255):
 for b in range(64,255):
  try:c=bytes([a,b]).decode('gbk')
  except UnicodeDecodeError:continue
  glyphs[c]=[(b-64)*12,(a-129+3)*12,12]
(OUT/'notice-glyphs.json').write_text(json.dumps(glyphs,ensure_ascii=False,separators=(',',':')),'utf-8')
print('Original UI atlas:',atlas.size,'characters:',len(glyphs))

"""Verify supplied pixels and render the resource payload, without starting game."""
import argparse,hashlib,importlib.util,json,struct,zipfile
from pathlib import Path
from PIL import Image,ImageDraw,ImageFont
ROOT=Path(__file__).resolve().parents[1]
def load(name,path):
 spec=importlib.util.spec_from_file_location(name,path);m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m);return m
def main():
 p=argparse.ArgumentParser();p.add_argument('--source',type=Path,required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args();a.output.mkdir(parents=True,exist_ok=True)
 codec=load('layout_test',ROOT/'scripts/test-cosmetic-layout.py')
 pins=json.loads((ROOT/'assets/cosmetic-layout/beta-square-sources.json').read_text('utf8'))
 for path,digest in pins['files'].items(): assert hashlib.sha256((a.source/path).read_bytes()).hexdigest()==digest,path
 assert hashlib.sha256(json.dumps(pins['files'],sort_keys=True,ensure_ascii=False).encode('utf8')).hexdigest()==pins['sha256']
 series={};previews={}
 specs=[('bg',1002,'stand','内测背景',(104,104)),('namecard',1001,'stand','内测名片/长条',(307,22)),('namecard',1001,'walk','内测名片/短条',(115,18)),('namecard',1001,'trigger','内测名片/展开',(133,43)),('bomb',1004,'stand',None,(46,57))]
 for cat,num,action,folder,size in specs:
  with zipfile.ZipFile(ROOT/f'build-assets/resource-cache/item-zips/{cat}/{cat}{num}.zip') as z:
   native=codec.frames(z.read(f'payload/object/{cat}/{cat}{num}_{action}.img'));idx=z.read('payload/HDIndex.bin');records={idx[o:o+32]:idx[o+32:o+80] for o in range(12,len(idx),80)}
   hd=[]
   for i,(im,key) in enumerate(native):
    if folder:
     expected=Image.open(a.source/folder/'游戏尺寸/PNG序列帧'/f'frame_{i:03d}.png').convert('RGBA')
     large=Image.open(a.source/folder/'高清/PNG序列帧'/f'frame_{i:03d}.png').convert('RGBA')
     if expected.size!=size:expected=large.resize(size,Image.Resampling.LANCZOS)
    else:
     source=next(x for x in (a.source/'泡泡').glob('*/manifest.json') if json.loads(x.read_text('utf8'))['canvas']==[46,57])
     expected=Image.open(source.parent/'frames'/f'frame_{i:03d}.png').convert('RGBA')
    assert im.size==expected.size and im.tobytes()==expected.tobytes(),(cat,action,i,'pixels changed')
    record=records[key];blob=z.read('payload/res/qqt-hd/pixels/'+record[16:].hex()+'.bin');w,h=struct.unpack_from('<II',blob,8);high=Image.frombytes('RGBA',(w,h),blob[16:],'raw','BGRA')
    if folder:assert high.tobytes()==large.resize((size[0]*2,size[1]*2),Image.Resampling.LANCZOS).tobytes()
    hd.append(high)
   series[cat+'_'+action]=hd
   previews[cat]=codec.frames(z.read(f'payload/res/uiRes/icon/{cat}/{cat}{num}.img'))[0][0]
 font='C:/Windows/Fonts/msyh.ttc';f=ImageFont.truetype(font,24);small=ImageFont.truetype(font,18)
 slides=[]
 for i in range(12):
  im=Image.new('RGBA',(1000,700),'#143449');d=ImageDraw.Draw(im)
  d.text((24,16),'内测新资源 · 已接入资源包预览',font=f,fill='white')
  d.text((24,58),'直接使用提供的原图；背景适配 104×104，未重绘文字。',font=small,fill='#b4d8ed')
  for key,xy in [('bg_stand',(40,135)),('namecard_stand',(340,145)),('namecard_walk',(340,275)),('namecard_trigger',(340,395)),('bomb_stand',(820,395))]:
   frames=series[key];im.alpha_composite(frames[i%len(frames)],xy)
  for xy,txt in [((40,100),'32007 背景（六帧）'),((340,108),'32009 名片长条（六帧）'),((340,238),'名片短条 · 原图 115×18'),((340,358),'名片展开 · 原图 133×43'),((775,358),'32008 泡泡（四帧）'),((40,510),'背包图标')]:d.text(xy,txt,font=small,fill='white')
  for j,cat in enumerate(['bg','namecard','bomb']):im.alpha_composite(previews[cat].resize((100,100),Image.Resampling.NEAREST),(40+j*180,550))
  d.text((590,585),'资源合成预览，未运行本机游戏。',font=small,fill='#b4d8ed')
  slides.append(im.convert('RGB'))
 slides[0].save(a.output/'beta-square-preview.png')
 slides[0].save(a.output/'beta-square-animation.gif',save_all=True,append_images=slides[1:],duration=200,loop=0)
 result={'passed':True,'source_images':len(pins['files']),'native_frames_verified':sum(len(x) for x in series.values()),'source_sha256':pins['sha256']}
 (a.output/'verification.json').write_text(json.dumps(result,indent=2),encoding='utf8');print(json.dumps(result))
if __name__=='__main__':main()

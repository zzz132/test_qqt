"""Render production event widget declarations using native assets and GBK12.

Synthetic server receipts only; does not launch the game or use player data.
"""
import argparse,importlib.util,json
from pathlib import Path
from PIL import Image
ROOT=Path(__file__).resolve().parents[1]

def load(name):
    spec=importlib.util.spec_from_file_location(name,ROOT/'scripts'/name)
    module=importlib.util.module_from_spec(spec);spec.loader.exec_module(module);return module

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args();args.output.mkdir(parents=True,exist_ok=True)
    layouts=load('preview-events-ui.py');decoder=load('preview-lucky-ui.py')
    resources=load('install-task-ui-assets.py').resources()
    atlas=Image.open(args.client_root/'res/GBK12.bmp').convert('L')
    close=Image.open(ROOT/'assets/appearance-ui/source/close@2x.png').convert('RGBA').resize((22,22),Image.Resampling.NEAREST)
    read_native=load('stage-hd-ui.py').archive_reader(args.client_root)
    evidence=[]
    for mode,state in [('speedrun','full'),('damage','full'),('lowtier','full'),('ranked','full')]+[('speedrun',s) for s in ('loading','empty','error','detail','finish','rules')]:
        scene=layouts.scene(mode,state);canvas=Image.new('RGBA',(800,600),(25,69,100,255))
        def walk(w,ox=0,oy=0):
            x,y,width,height=w['rect'];x+=ox;y+=oy
            if w['image']:
                path=w['image'];data=resources.get(Path(path).name)
                if path.endswith('btn_cross.img'):art=close
                elif path.endswith('btn_confirm.img'):
                    part,size,origin,_=decoder.decode(read_native(path),0 if w['enabled'] else 1)
                    art=Image.new('RGBA',size);art.alpha_composite(part,origin)
                else:
                    if data is None:data=(ROOT/'assets/events-ui/resources'/path).read_bytes()
                    frame=0
                    if not w['enabled']:
                        frame=1 if path.startswith('object/ui/task/') else 3
                    art=decoder.decode(data,frame)[0]
                canvas.alpha_composite(art,(x,y))
            for i,line in enumerate(w['text'].split('\n')):
                if not line:continue
                assert w['font']==12,(scene['name'],w['path'],'native font size',w['font'])
                tw=len(line.encode('gbk'))*6
                assert tw<=width,(scene['name'],w['path'],line,tw,width)
                assert (i+1)*14<=height,(scene['name'],w['path'],line,height)
                ink=Image.new('RGBA',(tw,12));xx=0
                for char in line:
                    code=char.encode('gbk');advance=6 if len(code)==1 else 12
                    gx,gy=(code[0]*12,0) if len(code)==1 else ((code[1]-64)*12,(code[0]-129+3)*12)
                    ink.paste(tuple(w['color']),(xx,0,xx+advance,12),atlas.crop((gx,gy,gx+advance,gy+12)));xx+=advance
                tx=x+(width-tw)//2 if w['style']&1 else x
                ty=y+(height-12)//2 if w['style']&2 else y+i*14
                canvas.alpha_composite(ink,(tx,ty))
            for child in sorted(w['children'],key=lambda child:child['layer']):walk(child,x,y)
        for w in scene['widgets']:walk(w)
        image=canvas.crop((36,42,764,592))
        image.convert('RGB').save(args.output/(scene['name']+'-1x.png'))
        image.resize((1456,1100),Image.Resampling.NEAREST).convert('RGB').save(args.output/(scene['name']+'.png'))
        evidence.append(scene)
    (args.output/'production-layouts.json').write_text(json.dumps(evidence,ensure_ascii=False,indent=2),encoding='utf-8')
    print('PASS: 10 event states rendered from production declarations, native controls and GBK12; text bounds verified')
if __name__=='__main__':main()

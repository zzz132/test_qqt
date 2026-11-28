"""Render the integrated codex declarations and native DIMG assets, not a game screenshot."""
import argparse,importlib.util,json,sys
from pathlib import Path
from PIL import Image
from functools import lru_cache
ROOT=Path(__file__).resolve().parents[1]

def module(name):
    spec=importlib.util.spec_from_file_location(name,ROOT/'scripts'/name)
    m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m);return m

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args();args.output.mkdir(parents=True,exist_ok=True)
    test=module('test-pet-codex-ui.py');assets=module('install-task-ui-assets.py');decoder=module('preview-lucky-ui.py')
    resources=assets.resources();assets.stage(args.output/'stage');assets.stage(args.output/'stage',True)
    ns,calls,screen=test.load_callbacks();model=ns['_layout']
    # Let the real source-rectangle helper inspect the same packaged icons.
    def local_open(path,*rest):return open(args.client_root/path,*rest)
    ns['open']=local_open
    atlas=Image.open(args.client_root/'res/GBK12.bmp').convert('L');checks=[];snapshots={}

    def glyphs(text,color,size):
        width=len(text.encode('gbk'))*6
        result=Image.new('RGBA',(max(1,width),12));x=0
        for c in text:
            code=c.encode('gbk');advance=6
            if len(code)==1:gx,gy=code[0]*12,0
            else:gx,gy=(code[1]-64)*12,(code[0]-129+3)*12;advance=12
            result.paste(tuple(color),(x,0,x+advance,12),atlas.crop((gx,gy,gx+advance,gy+12)));x+=advance
        return result.resize((max(1,round(width*size/6)),size*2),Image.Resampling.NEAREST)

    @lru_cache(None)
    def sprite(path):
        data=resources.get(Path(path).name)
        if data is None:data=(args.client_root/path).read_bytes()
        image,size,offset,_=decoder.decode(data,0)
        canvas=Image.new('RGBA',size);canvas.alpha_composite(image,offset)
        return canvas

    def paint(canvas,root,records):
        for path,widget in model.widgets.items():
            if not (path==root or path.startswith(root+'.')) or not model.shown(path):continue
            x,y,w,h=model.rects[path]
            art=model.images.get(path,getattr(widget,'bkimage',''))
            caption=model.texts.get(path,getattr(widget,'caption',''))
            records.append({'path':path,'rect':[x,y,w,h],'image':art,'text':caption,'enabled':model.enabled.get(path,True)})
            if art:
                image=sprite(art)
                ix,iy=x,y
                if path in model.tex:
                    tx,ty,tw,th=model.tex[path];dx,dy,dw,dh=model.dest[path]
                    image=image.crop((tx,ty,tx+tw,ty+th)).resize((dw,dh),Image.Resampling.NEAREST);ix+=dx;iy+=dy
                    assert dx>=0 and dy>=0 and dx+dw<=w and dy+dh<=h,(path,'draw rectangle outside widget')
                else:
                    assert image.width<=w and image.height<=h,(path,image.size,(w,h))
                canvas.alpha_composite(image.resize((image.width*2,image.height*2),Image.Resampling.NEAREST),(ix*2,iy*2))
            if caption:
                size=getattr(widget,'textsize',12);color=model.colors.get(path,getattr(widget,'drawcolor',(21,76,105,255)))
                image=glyphs(caption,color,size)
                assert getattr(widget,'textEdgeType',-1)==-1,(path,'text edge')
                assert image.width<=w*2 and image.height<=h*2,(path,caption,image.size,(w*2,h*2))
                style=getattr(widget,'textstyle',0);tx=x*2;ty=y*2
                if style&ns['dt_center']:tx+=(w*2-image.width)//2
                if style&ns['dt_vcenter']:ty+=(h*2-image.height)//2
                canvas.alpha_composite(image,(tx,ty))
                checks.append({'path':path,'text':caption,'bounds':[tx/2,ty/2,image.width/2,image.height/2]})

    def render(name,help=False):
        canvas=Image.new('RGBA',(1600,1200),(33,56,73,255));records=[]
        paint(canvas,'UI.qqtPetCodex',records)
        root='UI.qqtPetCodex'
        if help:
            paint(canvas,'UI.qqtPetCodexHelp',records);root='UI.qqtPetCodexHelp'
        x,y,w,h=model.rects[root]
        canvas.convert('RGB').resize((800,600),Image.Resampling.NEAREST).save(args.output/(name+'-screen.png'))
        crop=canvas.crop((x*2,y*2,(x+w)*2,(y+h)*2)).convert('RGB')
        crop.save(args.output/(name+'.png'));crop.resize((w,h),Image.Resampling.NEAREST).save(args.output/(name+'-1x.png'))
        snapshots[name]=records

    ns['qqtOpenPetCodex']();render('loading')
    active={0,4,6,7,11,14,16,18,20,22,24,26,28,32,35,38};pending={2,12};owned={1,5,13}
    states={c[0]:2 if i in active else 3 if i in pending else 1 if i in owned else 0 for i,c in enumerate(ns['qqtPetCodexCards'])}
    test.complete(ns,states=states,totals=[16,1700,1900,1000,230,2100]);render('codex-integrated')
    ns['qqtPetCodexSelect'](2);render('pending-detail')
    for page in range(1,6):ns['qqtPetCodexTurnPage'](1);render('page-%d'%(page+1))
    # Render every selected card once to validate all names, states, one/two
    # bonus lines and real trimmed icon source/destination rectangles.
    ns['qqtPetCodexViewPage']=0;ns['qqtShowPetCodexPage']()
    for page in range(6):
        for i in range(len(ns['qqtPetCodexVisibleCards'])):
            ns['qqtPetCodexSelect'](i);paint(Image.new('RGBA',(1600,1200)),'UI.qqtPetCodex',[])
        ns['qqtPetCodexTurnPage'](1)
    ns['qqtPetCodexSetFilter'](2);render('pending-filter')
    for i in range(3):ns['qqtPetCodexNextGrade']()
    render('empty-filter')
    ns['qqtPetCodexHelpOpen']();render('codex-help',True);ns['qqtPetCodexHelpClose']()
    ns['qqtPetCodexRefresh']();ns['qqtPetCodexDeadline']=0;ns['qqtPetCodexPump']();render('read-error')
    for path,widget in model.widgets.items():
        if not hasattr(widget,'framescheme'):continue
        image=model.images.get(path,getattr(widget,'bkimage',''))
        if not image:continue
        data=resources.get(Path(image).name)
        if data is None:data=(args.client_root/image).read_bytes()
        for frame in widget.framescheme[0]:decoder.decode(data,frame)
    (args.output/'layout-validation.json').write_text(json.dumps({'screen':[800,600],'logical_dialog':[720,548],'render':'actual source rectangles + native packed DIMG + GBK atlas; offline, not a live game capture','assets':len(resources),'text_checks':len(checks),'snapshots':snapshots},ensure_ascii=False,indent=2),'utf-8')
    print('PASS:',len(resources),'packed UI assets;',len(checks),'text/rectangle checks; 65 pet details, 6 pages, empty/pending/loading/error/help views; original sprite frames valid')

if __name__=='__main__':main()

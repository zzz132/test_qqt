"""Re-rasterize verified legacy tab labels using the native HD GBK atlas.

Only the text rectangle changes; alpha, canvas and all outer artwork remain
identical to the input candidate. The original labels must match GBK12 exactly.
Source images and the input candidate are never modified.
"""
import argparse
import csv
import hashlib
import json
from pathlib import Path
import numpy as np
from PIL import Image

LABELS = {'tab_player': '玩家', 'tab_friend': '好友', 'tab_allKinMember': '全家福'}


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def text_mask(atlas, label, cell):
    result = Image.new('L', (cell*len(label), cell))
    for n, character in enumerate(label):
        code = character.encode('gbk')
        if len(code) != 2:
            raise ValueError('This label mapping only supports GBK double-byte characters')
        x, y = (code[1]-0x40)*cell, (code[0]-0x81+3)*cell
        glyph = atlas.crop((x,y,x+cell,y+cell))
        if not glyph.getbbox():
            raise ValueError(f'Missing glyph: {character}')
        result.paste(glyph, (n*cell,0))
    return result.crop(result.getbbox())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source', type=Path, required=True)
    parser.add_argument('--candidate', type=Path, required=True)
    parser.add_argument('--font12', type=Path, required=True)
    parser.add_argument('--font24', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    if args.output.exists():
        raise ValueError('Use a new output tree and preserve existing candidates')
    with (args.candidate/'inventory.csv').open(encoding='utf-8-sig') as f:
        rows = [r for r in csv.DictReader(f) if Path(r['path']).stem.split('__')[0] in LABELS]
    if len(rows) != 6:
        raise ValueError('Expected both states of all three verified label groups')
    old = Image.open(args.font12).convert('L')
    hd = Image.open(args.font24).convert('L')
    if old.size != (2304,1548) or hd.size != (4608,3096):
        raise ValueError('GBK atlas geometry changed')
    boxes = {}
    records = []
    checks = []
    for row in rows:
        group = Path(row['path']).stem.split('__')[0]
        label = LABELS[group]
        rel = Path(row['category'])/row['path']
        source = args.source/rel
        if digest(source) != row['source_sha256']:
            raise ValueError('Original image changed')
        original = np.asarray(Image.open(source).convert('RGBA'))
        if row['path'].endswith('__frame00.png'):
            pixels = (original[:,:,:3].max(2)<150)&(original[:,:,3]>0)
            pixels[:,:8]=False;pixels[:,73:]=False;pixels[:4,:]=False;pixels[18:,:]=False
            ys,xs=np.where(pixels)
            box=(int(xs.min()),int(ys.min()),int(xs.max()+1),int(ys.max()+1))
            target = pixels[box[1]:box[3],box[0]:box[2]]
            glyph = np.asarray(text_mask(old,label,12))>127
            if target.shape != glyph.shape or not np.array_equal(target,glyph):
                raise ValueError(f'Legacy font is not an exact match: {group}')
            boxes[group]=box
        box=boxes[group]
        old_glyph=np.asarray(text_mask(old,label,12))>127
        foreground=np.median(original[box[1]:box[3],box[0]:box[2],:3][old_glyph],axis=0)
        new_glyph=text_mask(hd,label,24)
        for variant,key in [('HD_2x','output2_sha256'),('HD_1_5x','output15_sha256')]:
            path=args.candidate/variant/rel
            if digest(path)!=row[key]:
                raise ValueError('Input candidate changed')
            image=Image.open(path).convert('RGBA')
            pixels=np.asarray(image).copy();before=pixels.copy()
            sx,sy=image.width/original.shape[1],image.height/original.shape[0]
            left,top,right,bottom=round(box[0]*sx),round(box[1]*sy),round(box[2]*sx),round(box[3]*sy)
            region=(left-1,top-1,right+1,bottom+1)
            # Recover the local horizontal gradient, meeting the untouched
            # artwork at both sides instead of leaving a rectangular flat patch.
            x0,x1=region[0]-3,region[2]+3
            weights=(np.arange(region[0],region[2])-x0)/(x1-x0)
            for y in range(region[1],region[3]):
                c0=np.median(before[y,x0-1:x0+2,:3],axis=0)
                c1=np.median(before[y,x1-1:x1+2,:3],axis=0)
                background=c0[None,:]*(1-weights[:,None])+c1[None,:]*weights[:,None]
                pixels[y,region[0]:region[2],:3]=np.rint(background).astype('uint8')
            coverage=np.asarray(new_glyph.resize((right-left,bottom-top),Image.Resampling.LANCZOS),dtype=np.float32)/255
            background=pixels[top:bottom,left:right,:3].astype(np.float32)
            pixels[top:bottom,left:right,:3]=np.rint(background*(1-coverage[:,:,None])+foreground*coverage[:,:,None]).clip(0,255).astype('uint8')
            outside=np.ones(pixels.shape[:2],dtype=bool)
            outside[region[1]:region[3],region[0]:region[2]]=False
            if not np.array_equal(pixels[:,:,3],before[:,:,3]) or not np.array_equal(pixels[outside],before[outside]):
                raise ValueError('Tab alpha or outside artwork changed')
            output=args.output/variant/rel
            output.parent.mkdir(parents=True,exist_ok=True)
            Image.fromarray(pixels).save(output)
            row[key]=digest(output)
            checks.append({'path':row['path'],'variant':variant,'text':label,'legacy_glyph_match':'exact','original_text_box':box,'repair_region':region,'alpha_unchanged':True,'outside_region_unchanged':True})
        back=np.asarray(Image.open(args.output/'HD_2x'/rel).resize((original.shape[1],original.shape[0]),Image.Resampling.BOX)).astype(float)
        visible=original[:,:,3]>0
        row['visible_roundtrip_rgb_mae']=round(float(np.abs(back[:,:,:3]-original[:,:,:3])[visible].mean()),4)
        row['method']='native_GBK24_label_raster_on_faithful_TTA_background'
        records.append(row)
    with (args.output/'inventory.csv').open('w',encoding='utf-8-sig',newline='') as f:
        writer=csv.DictWriter(f,fieldnames=list(records[0]));writer.writeheader();writer.writerows(records)
    metadata={'font12_sha256':digest(args.font12),'font24_sha256':digest(args.font24),'labels':LABELS,'frames':len(records),'checks':checks,'runtime_visual_qa':False}
    (args.output/'text-provenance.json').write_text(json.dumps(metadata,ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps({'frames':len(records),'labels':LABELS,'checks':len(checks)},ensure_ascii=False))


if __name__=='__main__':
    main()

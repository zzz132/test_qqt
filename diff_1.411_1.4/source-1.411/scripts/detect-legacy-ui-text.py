"""Locate exact GBK12 bitmap labels without OCR guesses or image changes.

Only unambiguous Chinese glyphs and adjacent runs of at least two glyphs are
reported. Every match is verified against the complete 12x12 source bitmap.
The report is a reconstruction candidate inventory, not automatic approval.
"""
import argparse
import csv
import hashlib
import json
from pathlib import Path
import time
import numpy as np
from PIL import Image

CELL=12
WEIGHTS=np.array([pow(131,n,1<<64) for n in range(CELL)],dtype=np.uint64)

def sha(path): return hashlib.sha256(path.read_bytes()).hexdigest()

def glyph_hash(bits):
    columns=(bits.astype(np.uint64)*(np.uint64(1)<<np.arange(CELL,dtype=np.uint64))[:,None]).sum(axis=0,dtype=np.uint64)
    return int((columns*WEIGHTS).sum(dtype=np.uint64))

def dictionary(atlas_path):
    atlas=np.asarray(Image.open(atlas_path).convert('L'))>127
    if atlas.shape!=(1548,2304): raise ValueError('Unexpected GBK12 layout')
    groups={}
    for lead in range(0x81,0xff):
        for trail in range(0x40,0xff):
            try: char=bytes((lead,trail)).decode('gbk')
            except UnicodeDecodeError: continue
            if not 0x4e00<=ord(char)<=0x9fff: continue
            x,y=(trail-0x40)*CELL,(lead-0x81+3)*CELL
            bits=atlas[y:y+CELL,x:x+CELL]
            if bits.sum()<12: continue
            groups.setdefault(glyph_hash(bits),[]).append((char,bits.copy()))
    unique={key:items[0] for key,items in groups.items() if len(items)==1}
    return unique,np.array(sorted(unique),dtype=np.uint64)

def scan(path,lookup,keys,max_colors=64):
    image=np.asarray(Image.open(path).convert('RGBA'))
    height,width=image.shape[:2]
    if min(height,width)<CELL: return []
    codes=(image[:,:,0].astype(np.uint32)<<16)|(image[:,:,1].astype(np.uint32)<<8)|image[:,:,2]
    visible=image[:,:,3]>0
    colors,counts=np.unique(codes[visible],return_counts=True)
    eligible=np.where((counts>=32)&(counts<=min(10000,height*width*.45)))[0]
    eligible=eligible[np.argsort(counts[eligible])[::-1]][:max_colors]
    matches=[];processed=set()
    palette=np.stack([colors>>16,(colors>>8)&255,colors&255],axis=1).astype(np.int16)
    for index in eligible:
        color=int(colors[index])
        if color in processed: continue
        # Legacy RGB565 artwork dithers nominally flat text across adjacent
        # palette entries. Group those colors; the resulting binary mask must
        # still match the complete original glyph exactly, never approximately.
        nearby=np.max(np.abs(palette-palette[index]),axis=1)<=12
        processed.update(colors[nearby].tolist())
        mask=np.isin(codes,colors[nearby])&visible
        hh,ww=height-CELL+1,width-CELL+1
        columns=np.zeros((hh,width),dtype=np.uint64)
        for y in range(CELL): columns|=mask[y:y+hh].astype(np.uint64)<<y
        hashes=np.zeros((hh,ww),dtype=np.uint64)
        for x in range(CELL): hashes+=columns[:,x:x+ww]*WEIGHTS[x]
        positions=np.searchsorted(keys,hashes)
        selected=(positions<len(keys))
        selected&=keys[np.minimum(positions,len(keys)-1)]==hashes
        ys,xs=np.where(selected)
        found={}
        for y,x in zip(ys.tolist(),xs.tolist()):
            char,bits=lookup[int(hashes[y,x])]
            if np.array_equal(mask[y:y+CELL,x:x+CELL],bits): found[(x,y)]=char
        for (x,y),char in sorted(found.items(),key=lambda p:(p[0][1],p[0][0])):
            if (x-CELL,y) in found: continue
            text=char;last=x+CELL
            while (last,y) in found:
                text+=found[(last,y)];last+=CELL
            if len(text)<2: continue
            glyph_mask=mask[y:y+CELL,x:last]
            gy,gx=np.where(glyph_mask)
            bbox=[x+int(gx.min()),y+int(gy.min()),x+int(gx.max())+1,y+int(gy.max())+1]
            foreground=np.median(image[y:y+CELL,x:last,:3][glyph_mask],axis=0).astype(int).tolist()
            matches.append(dict(text=text,cell_box=[x,y,last,y+CELL],text_box=bbox,
                color=foreground,glyphs=len(text),exact_font_mask=True,
                reconstruction_approved=False))
    return matches

def main():
    p=argparse.ArgumentParser(description=__doc__)
    p.add_argument('--source',type=Path,required=True)
    p.add_argument('--inventory',type=Path,required=True)
    p.add_argument('--font',type=Path,required=True)
    p.add_argument('--out',type=Path,required=True)
    p.add_argument('--limit',type=int,default=0)
    p.add_argument('--first-state',action='store_true')
    args=p.parse_args()
    if args.out.exists(): raise ValueError('Preserve prior reports; choose a new output')
    args.out.mkdir(parents=True)
    lookup,keys=dictionary(args.font)
    with args.inventory.open(encoding='utf-8-sig') as f: rows=list(csv.DictReader(f))
    if args.first_state: rows=[r for r in rows if int(r['帧序'])==0]
    if args.limit: rows=rows[:args.limit]
    records=[];start=time.monotonic()
    with (args.out/'scan-progress.jsonl').open('w',encoding='utf-8') as log:
        for n,row in enumerate(rows):
            source=args.source/row['类别']/row['原路径']
            if args.source.resolve() not in source.resolve().parents: raise ValueError('Source path escaped')
            if sha(source)!=row['原图SHA256']: raise ValueError('Original changed')
            labels=scan(source,lookup,keys)
            result=dict(category=row['类别'],path=row['原路径'],resource=row['原资源'],frame=int(row['帧序']),
                source_sha256=sha(source),labels=labels)
            records.append(result)
            log.write(json.dumps(result,ensure_ascii=False)+'\n');log.flush()
            if n%25==0: print(json.dumps(dict(scanned=n+1,total=len(rows),labels=sum(len(r['labels']) for r in records),seconds=round(time.monotonic()-start,1))),flush=True)
    report=dict(font_sha256=sha(args.font),unique_glyphs=len(keys),frames=len(records),
        frames_with_text=sum(bool(r['labels']) for r in records),labels=sum(len(r['labels']) for r in records),
        original_images_modified=False,records=records)
    (args.out/'text-detection.json').write_text(json.dumps(report,ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps({key:value for key,value in report.items() if key!='records'},ensure_ascii=False),flush=True)

if __name__=='__main__': main()

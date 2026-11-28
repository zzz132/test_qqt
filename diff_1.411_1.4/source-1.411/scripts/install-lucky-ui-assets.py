"""Build Lucky Star native controls and 2x Pudding glyphs from pinned local art.

Only operates on a staging directory. Shares the existing HD index and leaves
other skins intact. No installed game, network, account or lottery data is read.
"""
import argparse
import hashlib
from functools import lru_cache
import importlib.util
import json
import struct
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont, ImageFilter

ROOT=Path(__file__).resolve().parents[1]
ASSETS=ROOT/'assets/lucky-ui'
FONT=ROOT/'build-assets/fonts/字心坊小呀小布丁.TTF'
RECEIPT='config/lucky-ui-assets.json'
NATIVE_TIP='object/ui/shop/luckyStar/tip.img'
ORIGINAL_TIP_SHA256='8091d402df7b14dcbcddc886e1493ec0709d40e3b5d15d962f62f048dfdd396e'
COLORS={'dark':'#164363'}

def module(name):
    spec=importlib.util.spec_from_file_location(name,ROOT/'scripts'/name)
    result=importlib.util.module_from_spec(spec);spec.loader.exec_module(result)
    return result

def native(frames):
    w,h=frames[0].size
    data=bytearray(b'QQF\x1aDIMG'+struct.pack('<8I',65537,24,len(frames),1,0,0,w,h))
    for frame in frames:
        assert frame.size==(w,h)
        data+=struct.pack('<7I',0,0,0,8,w,h,w*4)+frame.tobytes('raw','BGRA')
    return bytes(data)

@lru_cache(maxsize=1)
def pudding_font():
    return ImageFont.truetype(str(FONT),28)

def glyph(c,color):
    width=14 if ord(c)>127 else 7
    font=pudding_font()
    raw=Image.new('RGBA',(64,36));d=ImageDraw.Draw(raw)
    box=d.textbbox((0,29),c,font=font,anchor='ls')
    d.text((-min(0,box[0]),29),c,font=font,anchor='ls',fill=color)
    box=raw.getbbox()
    out=Image.new('RGBA',(width*2,36))
    if box:
        # Retain baseline; fit unusually wide Latin capitals to the native grid.
        ink=raw.crop((box[0],0,box[2],36))
        if ink.width>width*2:ink=ink.resize((width*2,36),Image.Resampling.LANCZOS)
        out.alpha_composite(ink,((width*2-ink.width)//2,0))
    return out

def plan():
    manifest=json.loads((ASSETS/'source/manifest.json').read_text(encoding='utf-8'))
    for name,digest in manifest['sha256'].items():
        if hashlib.sha256((ASSETS/'source'/name).read_bytes()).hexdigest()!=digest:
            raise ValueError('Lucky Star source changed: '+name)
    files={};records={}
    def add(name,planes,native_frames=None):
        lows=native_frames or [im.resize((im.width//2,im.height//2),Image.Resampling.LANCZOS) for im in planes]
        files['object/ui/lucky/'+name+'.img']=native(lows)
        for low,high in zip(lows,planes):
            key=hashlib.sha256(b'QQTHDS01'+struct.pack('<3I',8,*low.size)+low.tobytes('raw','BGRA')).digest()
            blob=b'QTHDPIX1'+struct.pack('<2I',*high.size)+high.tobytes('raw','BGRA')
            digest=hashlib.sha256(blob).digest()
            record=key+struct.pack('<4I',*low.size,*high.size)+digest
            if key in records and records[key]!=record:raise ValueError('Conflicting glyph mapping')
            records[key]=record
            files['res/qqt-hd/pixels/'+digest.hex()+'.bin']=blob
    for palette,color in COLORS.items():
        for c in json.loads((ASSETS/'charset.json').read_text(encoding='utf-8')):
            if c!=' ':add('font/'+palette+'_'+c.encode('gbk').hex(),[glyph(c,color)])
    # Existing native scroll arrows, rotated for prize pagination.
    task_source=ROOT/'assets/task-ui/source'
    task_manifest=json.loads((task_source/'manifest.json').read_text('utf-8'))
    if hashlib.sha256((task_source/'scroll-up.png').read_bytes()).hexdigest()!=task_manifest['sha256']['scroll-up.png']:
        raise ValueError('Original page arrow changed')
    for direction,angle in [('previous',90),('next',-90)]:
        arrow=Image.open(ROOT/'assets/task-ui/source/scroll-up.png').convert('RGBA').rotate(angle)
        arrow=arrow.resize((18,18),Image.Resampling.LANCZOS)
        disabled=arrow.copy();disabled.putalpha(disabled.getchannel('A').point(lambda a:a//2))
        pressed=Image.new('RGBA',(18,18));pressed.alpha_composite(arrow,(0,1))
        lows=[arrow,disabled,arrow,pressed]
        add('page_'+direction,[im.resize((36,36),Image.Resampling.NEAREST) for im in lows],lows)
    tabs=[];tab_native=[]
    # Use original GBK12 letter shapes, with the retail white face/dark outline.
    mask=Image.open(ASSETS/'source/tab-lettering.png').convert('L')
    ink=Image.new('L',(40,16));ink.paste(mask,(2,2))
    border=ink.filter(ImageFilter.MaxFilter(3))
    for i in range(2):
        canvas=Image.new('RGBA',(65,28))
        original=Image.open(ASSETS/'source'/('tab%d.png'%i)).convert('RGBA')
        canvas.alpha_composite(original,(0,3))
        canvas.paste((91,91,91,255),(13,7,53,23),border)
        canvas.paste((247,247,247,255),(13,7,53,23),ink)
        tab_native.append(canvas)
        tabs.append(canvas.resize((130,56),Image.Resampling.NEAREST))
    add('tab',tabs,tab_native)
    # The coloured mascot belongs to the original hover foreground, not the
    # faded machine background. Preserve its pixels/anchor in a separate layer.
    mascot=Image.open(ASSETS/'source/machine-tip.png').convert('RGBA')
    for box in manifest['mascot_source']['clear_rects']:mascot.paste((0,0,0,0),tuple(box))
    add('mascot',[mascot.resize((mascot.width*2,mascot.height*2),Image.Resampling.NEAREST)],[mascot])
    # Replace the native hover resource as well: native hit testing can show
    # this composite independently of the Python tip visibility flag.
    edit=json.loads((ASSETS/'edited/manifest.json').read_text('utf-8'))
    plaque_path=ASSETS/'edited/machine-plaque.png'
    if hashlib.sha256(plaque_path.read_bytes()).hexdigest()!=edit['sha256']:
        raise ValueError('Edited Lucky Star plaque changed')
    plaque=Image.open(plaque_path).convert('RGBA').crop(tuple(edit['crop']))
    hover=Image.open(ASSETS/'source/machine-tip.png').convert('RGBA')
    x,y,w,h=edit['target']
    high=hover.resize((hover.width*2,hover.height*2),Image.Resampling.NEAREST)
    high.paste((0,0,0,0),(x*2,y*2,(x+w)*2,(y+h)*2))
    high.alpha_composite(plaque.resize((w*2,h*2),Image.Resampling.LANCZOS),(x*2,y*2))
    hover.paste((0,0,0,0),(x,y,x+w,y+h))
    hover.alpha_composite(high.crop((x*2,y*2,(x+w)*2,(y+h)*2)).resize((w,h),Image.Resampling.LANCZOS),(x,y))
    add('machine_tip',[high],[hover])
    files[NATIVE_TIP]=files['object/ui/lucky/machine_tip.img']
    coin=Image.open(ASSETS/'source/coin.png').convert('RGBA')
    coin=coin.crop(coin.getbbox())
    well=Image.new('RGBA',(50,50));well.alpha_composite(coin,((50-coin.width)//2,(50-coin.height)//2))
    add('coin',[well.resize((100,100),Image.Resampling.NEAREST)],[well])
    prize=Image.open(ASSETS/'source/prize.png').convert('RGBA')
    # Original shop listing frame, resized only to its new compact row.
    row=Image.new('RGBA',(396,112))
    row.alpha_composite(prize.crop((0,0,70,prize.height)).resize((112,112),Image.Resampling.NEAREST),(0,0))
    row.alpha_composite(prize.crop((70,0,prize.width,prize.height)).resize((284,112),Image.Resampling.NEAREST),(112,0))
    add('prize',[row])
    # Approved compact selector, using the original shop/forge button faces.
    task=module('install-task-ui-assets.py')
    normal=Image.open(task_source/'white.png').convert('RGBA')
    normal=normal.crop(normal.getbbox()).resize((76,28),Image.Resampling.NEAREST)
    selected=task.plate('exchange.png',76,28,8,9)
    for name,face in [('mode_normal',normal),('mode_selected',selected)]:
        add(name,[face.resize((152,56),Image.Resampling.NEAREST)]*2,[face]*2)
    slot=row.crop((2,2,112,110)).resize((48,48),Image.Resampling.LANCZOS)
    add('result_slot',[slot.resize((96,96),Image.Resampling.NEAREST)],[slot])
    index=b'QQTHDIM1'+struct.pack('<I',len(records))+b''.join(records[k] for k in sorted(records))
    receipt={'schema_version':1,'font_sha256':hashlib.sha256(FONT.read_bytes()).hexdigest(),
             'charset_sha256':hashlib.sha256((ASSETS/'charset.json').read_bytes()).hexdigest(),
             'hd_frames':len(records),'files':{p:hashlib.sha256(b).hexdigest() for p,b in sorted(files.items())}}
    files[RECEIPT]=(json.dumps(receipt,ensure_ascii=False,sort_keys=True,indent=2)+'\n').encode('utf-8')
    return files,index

def plan_hd_evidence(client,files,check=False):
    # The base atlas is staged before this generated native override. Keep its
    # reviewed index/pixels pinned; only update this known native file receipt.
    report=client.parent/'patches/dot-hd-assets.json'
    if not report.is_file():return None
    evidence=json.loads(report.read_text('utf-8'))
    digest=hashlib.sha256(files[NATIVE_TIP]).hexdigest()
    recorded=evidence.get('files',{}).get(NATIVE_TIP)
    if recorded not in (ORIGINAL_TIP_SHA256,digest):
        raise ValueError('Unapproved Lucky Star native HD evidence')
    if check and recorded!=digest:
        raise ValueError('Stale Lucky Star native HD evidence')
    evidence['files'][NATIVE_TIP]=digest
    return report,(json.dumps(evidence,ensure_ascii=False,indent=2)+'\n').encode('utf-8')


def stage(client,check=False):
    files,index=plan();events=module('install-events-assets.py')
    evidence=plan_hd_evidence(client,files,check)
    target=client/'res/qqt-hd/index.bin'
    old=target.read_bytes() if target.exists() else b'QQTHDIM1'+struct.pack('<I',0)
    merged=events.merge_indices(old,index)
    if check:
        if merged!=old:raise ValueError('Missing Lucky Star HD font/control mappings')
        for path,data in files.items():
            if not (client/path).is_file() or (client/path).read_bytes()!=data:
                raise ValueError('Missing or stale Lucky Star resource: '+path)
    else:
        for path,data in files.items():
            output=client/path;output.parent.mkdir(parents=True,exist_ok=True);output.write_bytes(data)
        target.parent.mkdir(parents=True,exist_ok=True);target.write_bytes(merged)
        if evidence:evidence[0].write_bytes(evidence[1])
    return sorted(files)

if __name__=='__main__':
    p=argparse.ArgumentParser(description=__doc__);p.add_argument('--client-root',type=Path,required=True);p.add_argument('--check',action='store_true');a=p.parse_args()
    print('Lucky Star native controls / Pudding HD font verified:',len(stage(a.client_root,a.check)))

"""Stage task-center controls derived from the reviewed original game sprites.

Only edge caps and a blank interior column replace baked-in button captions.
No recolouring; the original blue selected state and grey disabled state remain.
"""
import argparse
import hashlib
import json
import struct
from pathlib import Path
from PIL import Image, ImageDraw, ImageFont

ROOT=Path(__file__).resolve().parents[1]
SOURCE=ROOT/'assets/task-ui/source'

def native(frames):
    w,h=frames[0].size
    out=bytearray(b'QQF\x1aDIMG'+struct.pack('<8I',65536,24,len(frames),1,0,0,w,h))
    for image in frames:
        assert image.size==(w,h)
        out+=struct.pack('<7I',0,0,0,3,w,h,w*2)
        rgb=bytearray();alpha=bytearray()
        for r,g,b,a in image.convert('RGBA').getdata():
            rgb+=struct.pack('<H',(r>>3)<<11|(g>>2)<<5|(b>>3))
            alpha.append((a*32+127)//255)
        out+=rgb+alpha
    return bytes(out)

def plate(name,w,h,cap,strip):
    a=Image.open(SOURCE/name).convert('RGBA')
    out=Image.new('RGBA',(w,a.height))
    out.alpha_composite(a.crop((0,0,cap,a.height)),(0,0))
    out.alpha_composite(a.crop((strip,0,strip+1,a.height)).resize((w-2*cap,a.height)),(cap,0))
    out.alpha_composite(a.crop((a.width-cap,0,a.width,a.height)),(w-cap,0))
    return out.resize((w,h),Image.Resampling.NEAREST)

def resources():
    manifest=json.loads((SOURCE/'manifest.json').read_text(encoding='utf-8'))
    for name,expected in manifest['sha256'].items():
        if hashlib.sha256((SOURCE/name).read_bytes()).hexdigest()!=expected:
            raise ValueError('Task control source hash mismatch: '+name)
    raw=Image.open(SOURCE/'task.png').convert('RGBA')
    def source(name):
        a=Image.open(SOURCE/(name+'.png')).convert('RGBA')
        return a.crop(a.getbbox())
    def stretch(a,w,h,cap=4):
        out=Image.new('RGBA',(w,h))
        for sx,sw,dx,dw in [(0,cap,0,cap),(cap,a.width-2*cap,cap,w-2*cap),(a.width-cap,cap,w-cap,cap)]:
            for sy,sh,dy,dh in [(0,cap,0,cap),(cap,a.height-2*cap,cap,h-2*cap),(a.height-cap,cap,h-cap,cap)]:
                out.alpha_composite(a.crop((sx,sy,sx+sw,sy+sh)).resize((dw,dh),Image.Resampling.NEAREST),(dx,dy))
        return out
    # Native panel dimensions are unchanged; replace only the interior art.
    blank=Image.new('RGBA',raw.size)
    blank.alpha_composite(raw.crop((0,0,raw.width,8)),(0,0))
    blank.alpha_composite(raw.crop((0,385,raw.width,386)).resize((raw.width,raw.height-63)),(0,8))
    blank.alpha_composite(raw.crop((0,raw.height-55,raw.width,raw.height)),(0,raw.height-55))
    normal=raw.copy()
    normal.alpha_composite(blank.crop((0,0,raw.width,53)),(0,0))
    normal.alpha_composite(blank.crop((0,53,80,64)),(0,53))
    files={}
    for name,a in [('qqt_task_background',blank),('qqt_normal_background',normal)]:
        canvas=Image.new('RGBA',(400,540));canvas.alpha_composite(a,(28,21));files[name+'.img']=native([canvas])
    # Approved compact profile entry: original competitive-history tab skin.
    # The caption is already baked into both pinned frames; no second text pass.
    codex_frames=[Image.open(SOURCE/('codex-entry-'+state+'.png')).convert('RGBA').resize((86,31),Image.Resampling.LANCZOS)
                  for state in ('normal','active')]
    files['qqt_pet_codex_entry.img']=native(codex_frames)
    files['qqt_tab.img']=native([plate('tab.png',138,28,9,10)]*2)
    files['qqt_tab_active.img']=native([plate('tab-active.png',138,28,9,10)]*2)
    for width in (74,76):
        frames=[plate('exchange.png',width,28,8,9),plate('exchange-disabled.png',width,28,8,9)]
        files['qqt_exchange'+('74' if width==74 else '')+'.img']=native(frames)
    for width,height in [(17,23),(43,25),(64,25),(68,25),(145,25)]:
        files['qqt_white%d.img'%width]=native([stretch(source('white'),width,height),stretch(source('white-disabled'),width,height)])
    for name,h,lineY in [('overview',89,0),('daily',130,81),('rewards',194,126),('selector',174,0)]:
        a=stretch(source('panel'),287,h,5)
        if lineY:a.alpha_composite(raw.crop((39,183,339,186)).resize((263,3)),(12,lineY))
        files['qqt_'+name+'.img']=native([a])
    files['qqt_selector_row.img']=native([stretch(source('white'),267,25)]*2)
    files['qqt_reward_row.img']=native([Image.new('RGBA',(257,30))])
    files['qqt_reward_selected.img']=native([stretch(source('selected'),257,30)])
    for name in ('up','down'):
        files['qqt_scroll_'+name+'.img']=native([stretch(source('scroll-'+name),16,17)]*4)
    for height in (55,115):
        track=Image.new('RGBA',(16,height))
        track.alpha_composite(stretch(source('scroll-track'),4,height,1),(6,0))
        files['qqt_scroll_track%d.img'%height]=native([track])
    thumb=Image.new('RGBA',(16,25))
    thumb.alpha_composite(stretch(source('scroll-thumb'),12,25),(2,0))
    files['qqt_scroll_thumb.img']=native([thumb])
    rules=Image.open(SOURCE/'rules.png').convert('RGBA')
    rules.alpha_composite(rules.crop((210,28,211,58)).resize((300,30)),(27,28))
    rules.alpha_composite(stretch(source('panel'),310,168,5),(27,66))
    files['qqt_rules_dialog.img']=native([rules])
    appearance=ROOT/'assets/appearance-ui/source'
    appearance_manifest=json.loads((appearance/'manifest.json').read_text('utf-8'))
    for name,digest in appearance_manifest['sha256'].items():
        if hashlib.sha256((appearance/name).read_bytes()).hexdigest()!=digest:raise ValueError('Appearance source hash: '+name)
    panel=Image.open(appearance/'panel-room.png').convert('RGBA')
    files['qqt_appearance_panel.img']=native([stretch(panel,500,550,8)])
    button=Image.open(appearance/'button-blank.png').convert('RGBA')
    files['qqt_appearance_button.img']=native([stretch(button,104,25,5)]*2)
    files['qqt_pet_feed_step.img']=native([stretch(button,32,27,5)]*2)
    files['qqt_pet_feed_all.img']=native([stretch(button,58,27,5)]*2)
    box=Image.open(appearance/'checkbox.png').convert('RGBA').resize((17,17),Image.Resampling.NEAREST)
    files['qqt_appearance_check0.img']=native([box])
    checked=box.copy();checked.alpha_composite(Image.open(appearance/'check.png').convert('RGBA').resize((15,13),Image.Resampling.NEAREST),(1,2))
    files['qqt_appearance_check1.img']=native([checked])
    functions=Image.open(appearance/'room-functions.png').convert('RGBA').resize((52,48),Image.Resampling.LANCZOS)
    # Retain native bevel/art. Pressed state shifts only the button by one pixel.
    pressed=Image.new('RGBA',functions.size);pressed.alpha_composite(functions,(0,1))
    files['qqt_room_functions.img']=native([functions,functions,functions,pressed])
    # Reviewed 2026-10-26 layout: original room shell, tip panels, family
    # tabs and forge confirmation buttons. Geometry is native logical pixels.
    header=rules.crop((27,28,327,58))
    def shell(w,h):
        a=stretch(panel,w,h,8)
        a.alpha_composite(stretch(header,w-20,32,8),(10,7))
        return a
    events=shell(728,550)
    for x,y,w,h in ((16,90,190,286),(16,384,190,96),(216,90,496,90),(216,188,496,262),(216,458,496,70)):
        events.alpha_composite(stretch(source('panel'),w,h,3),(x,y))
    files['qqt_events_panel.img']=native([events])
    matrix=shell(500,550)
    for x,y,w,h in ((20,96,190,30),(216,96,130,30),(350,96,130,30)):
        matrix.alpha_composite(stretch(source('panel'),w,h,3),(x,y))
    files['qqt_matrix_panel.img']=native([matrix])
    for count in range(6):
        files['qqt_matrix_group%d.img'%count]=native([stretch(source('panel'),460,22+17*count,3)])
    files['qqt_matrix_note.img']=native([stretch(source('panel'),460,112,3)])
    for name in ('up','down'):
        files['qqt_matrix_'+name+'.img']=native([stretch(source('scroll-'+name),12,12,3)])
    for n,a in enumerate((box,checked)):
        files['qqt_matrix_check%d.img'%n]=native([a.resize((15,15),Image.Resampling.NEAREST)])
    sizes=((165,28),(84,25),(50,25),(56,25),(64,24),(65,23),(186,32),
           (106,28),(142,28),(160,28),(137,28),(138,26),(100,26),(104,26),(80,26),(120,26),(63,26),(102,26),(106,25),(114,26),(74,26),(134,28))
    for w,h in sizes:
        for kind in ('white','blue','gold'):
            if kind=='white': frames=[stretch(source('white'),w,h),stretch(source('white-disabled'),w,h)]
            elif kind=='blue': frames=[plate('tab-active.png',w,h,9,10)]*2
            else: frames=[plate('exchange.png',w,h,8,9),plate('exchange-disabled.png',w,h,8,9)]
            files['qqt_ui_%s_%d_%d.img'%(kind,w,h)]=native(frames)
    # Pet codex: reviewed 720x548 logical-pixel layout. Original message box,
    # room panels, shop sub-tabs and forge selection; no custom painted plates.
    original_rules=Image.open(SOURCE/'rules.png').convert('RGBA')
    title_font=ImageFont.truetype(str(ROOT/'build-assets/fonts/字心坊小呀小布丁.TTF'),46)
    def codex_shell(w,h,title):
        a=stretch(original_rules,w,h,17)
        a.alpha_composite(stretch(panel,w-28,h-43,5),(14,26))
        bar=Image.new('RGBA',(w-36,32))
        bar.alpha_composite(original_rules.crop((18,28,27,60)),(0,0))
        bar.alpha_composite(original_rules.crop((210,28,211,60)).resize((w-54,32)),(9,0))
        bar.alpha_composite(original_rules.crop((337,28,346,60)),(w-45,0))
        a.alpha_composite(bar,(18,17))
        text=Image.new('RGBA',(360,64));draw=ImageDraw.Draw(text)
        box=draw.textbbox((0,0),title,font=title_font)
        draw.text((2,4-box[1]),title,font=title_font,fill='#ffffff',stroke_width=2,stroke_fill='#096599')
        a.alpha_composite(text.resize((180,32),Image.Resampling.LANCZOS),(30,20))
        return a
    codex=codex_shell(720,548,'宠物图鉴')
    for x,y,w,h in ((23,58,674,103),(468,209,229,264)):
        codex.alpha_composite(stretch(panel,w,h,5),(x,y))
    codex.alpha_composite(stretch(source('white'),203,56),(481,358))
    codex.alpha_composite(stretch(source('white'),100,12),(385,70))
    for j in range(4):
        codex.alpha_composite(panel.crop((5,20,6,60)),(155+j*132,108))
    files['qqt_codex_panel.img']=native([codex])
    help_panel=codex_shell(504,374,'图鉴说明')
    help_panel.alpha_composite(stretch(panel,456,246,5),(24,62))
    files['qqt_codex_help.img']=native([help_panel])
    files['qqt_codex_fill.img']=native([Image.open(SOURCE/'codex-fill.png').convert('RGBA')])
    for selected in (0,1):
        skin=source('white') if not selected else source('selected')
        files['qqt_codex_card%d.img'%selected]=native([stretch(skin,104,84,5)]*2)
    for kind in ('map','map_selected','row','row_selected'):
        w,h=(170,26) if kind.startswith('map') else (478,17)
        a=Image.new('RGBA',(w,h))
        if kind.endswith('selected'):a=stretch(source('selected'),w,h,4)
        elif kind=='map':a=stretch(source('section'),w,h,4)
        files['qqt_events_'+kind+'.img']=native([a]*4)
    return files


def stage(client,check=False):
    expected=resources()
    target=client/'object/ui/task'
    if not check: target.mkdir(parents=True,exist_ok=True)
    for name,data in expected.items():
        if check:
            if not (target/name).is_file() or (target/name).read_bytes()!=data:
                raise ValueError('Task UI resource missing or outdated: '+name)
        else: (target/name).write_bytes(data)
    return list(expected)

if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--check',action='store_true')
    args=parser.parse_args()
    print('Task-center native controls verified:',len(stage(args.client_root,args.check)))

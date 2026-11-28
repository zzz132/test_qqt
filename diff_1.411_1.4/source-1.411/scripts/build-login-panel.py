"""Build native-size login chrome from layout coordinates and local fonts.

Only labels use the decorative font. Editable credentials and all native
controls remain live; no font binary is bundled or changed in the game.
"""
import argparse
import ast
import hashlib
import json
import math
import os
from pathlib import Path
import struct
from PIL import Image, ImageDraw, ImageFont


def project_notice_definition():
    source = Path(__file__).with_name('feature-ui') / 'project_notice_fragment.py'
    wanted = {'qqtProjectDisclaimer', 'qqtProjectNoticeTitle', 'qqtProjectNoticeRect'}
    values = {}
    for node in ast.parse(source.read_text(encoding='utf-8')).body:
        if isinstance(node, ast.Assign) and len(node.targets) == 1 and isinstance(node.targets[0], ast.Name):
            name = node.targets[0].id
            if name in wanted:
                values[name] = ast.literal_eval(node.value)
    assert set(values) == wanted
    return values


def paint_project_notice(canvas, scale, reading_font):
    """Draw only a narrow bottom strip; the text is a separate scrolling atlas."""
    notice = project_notice_definition()
    x, y, width, height = notice['qqtProjectNoticeRect']
    draw = ImageDraw.Draw(canvas)
    draw.rounded_rectangle(tuple(round(v*scale) for v in (x,y,x+width-1,y+height-1)),
        radius=6*scale, fill=(17,61,89,230), outline=(151,211,232,255), width=scale)
    def polygon(points, fill):
        draw.polygon([(round((x+a)*scale),round((y+b)*scale)) for a,b in points],fill=fill)
    polygon([(7,8),(13,8),(22,4),(22,17),(13,13),(7,13)],'#ffffff')
    polygon([(11,14),(15,15),(14,20),(11,20)],'#ffd777')
    for top,bottom in [((25,6),(28,4)),((26,11),(30,11)),((25,16),(28,18))]:
        draw.line([(round((x+top[0])*scale),round((y+top[1])*scale)),
                   (round((x+bottom[0])*scale),round((y+bottom[1])*scale))],
                  fill='#a8e7ff',width=scale)
    return {'rect':[x,y,width,height], 'text_viewport':[54,574,714,22],
        'body_font_logical_pixels':14,'text_color':[255,255,255,255],
        'reading_font':reading_font.name,'reading_font_sha256':hashlib.sha256(reading_font.read_bytes()).hexdigest(),
        'horn_count':1,'horn_side':'left','scrolling':True,'only_login_painter':True}


def build_project_notice_atlas(output, reading_font):
    notice=project_notice_definition()
    text=notice['qqtProjectDisclaimer'].replace('\n',' ')
    font=ImageFont.truetype(str(reading_font),28)
    measure=ImageDraw.Draw(Image.new('RGBA',(1,1)))
    width=math.ceil(measure.textlength(text,font=font))+2
    line=Image.new('RGBA',(width,48))
    draw=ImageDraw.Draw(line)
    bounds=draw.textbbox((0,0),text,font=font)
    draw.text((-bounds[0],(48-(bounds[3]-bounds[1]))//2-bounds[1]),text,font=font,fill='#ffffff')
    tile_width=2048
    rows=math.ceil(width/tile_width)
    atlas=Image.new('RGBA',(tile_width,48*rows))
    assert atlas.height<=2048
    for row in range(rows):
        tile=line.crop((row*tile_width,0,min(width,(row+1)*tile_width),48))
        atlas.paste(tile,(0,row*48))
    output.write_bytes(b'QQTBGRA1'+struct.pack('<II',*atlas.size)+atlas.tobytes('raw','BGRA'))
    return {'file':output.name,'sha256':hashlib.sha256(output.read_bytes()).hexdigest(),
        'size':list(atlas.size),'line_pixels':width,'row_height':48,'font_pixels':28,
        'text':text,'speed_logical_pixels_per_second':28}


def overlay_project_notice(source, output, restore_panel=None):
    raw=source.read_bytes()
    assert raw[:8]==b'QQTBGRA1'
    size=struct.unpack_from('<II',raw,8)
    assert size==(1600,1200) and len(raw)==16+size[0]*size[1]*4
    canvas=Image.frombytes('RGBA',size,raw[16:],'raw','BGRA')
    if restore_panel:
        clean=restore_panel.read_bytes()
        assert clean[:16]==raw[:16]
        clean_image=Image.frombytes('RGBA',size,clean[16:],'raw','BGRA')
        # Revert exactly the old declaration card, not the rest of this local panel.
        box=(48,640,856,1168)
        canvas.paste(clean_image.crop(box),box)
    draw=ImageDraw.Draw(canvas)
    for x,y,w,h in [(460,536,310,20),(460,561,310,20)]:
        draw.rectangle((x*2,y*2,(x+w)*2-1,(y+h)*2-1),fill=(0,0,0,0))
    font=Path(os.environ.get('WINDIR',r'C:\Windows'))/'Fonts/msyhbd.ttc'
    metadata=paint_project_notice(canvas,2,font)
    result=b'QQTBGRA1'+struct.pack('<II',*canvas.size)+canvas.tobytes('raw','BGRA')
    output.parent.mkdir(parents=True,exist_ok=True)
    output.write_bytes(result)
    canvas.save(output.with_suffix('.png'))
    metadata['atlas']=build_project_notice_atlas(output.with_name('qqt_notice_hd.bgra'),font)
    metadata.update({'source_sha256':hashlib.sha256(raw).hexdigest(),
        'sha256':hashlib.sha256(result).hexdigest(),'size':list(size)})
    output.with_suffix('.json').write_text(json.dumps(metadata,ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps(metadata,ensure_ascii=True))


def build(output, font_path=None):
    fonts = Path(os.environ.get('WINDIR', r'C:\Windows')) / 'Fonts'
    if font_path is None:
        font_path = Path(__file__).resolve().parents[1] / 'build-assets/fonts/字心坊小呀小布丁.TTF'
        if not font_path.is_file():
            font_path = fonts / '字心坊小呀小布丁.TTF'
    if not font_path.is_file():
        font_path = fonts / 'msyhbd.ttc'
    reading_font = fonts / 'msyhbd.ttc'
    if not reading_font.is_file():
        reading_font = font_path
    # Supersample the original logical layout, retaining a 2x texture for
    # labels and arcs instead of first reducing them to a 1200x900 copy.
    scale = 3
    canvas = Image.new('RGBA', (800 * scale, 600 * scale))
    draw = ImageDraw.Draw(canvas)
    def plate(x, y, w, h, cut, fill, outline=None, width=1):
        points = [(x+cut,y),(x+w-cut,y),(x+w,y+cut),(x+w,y+h-cut),
                  (x+w-cut,y+h),(x+cut,y+h),(x,y+h-cut),(x,y+cut)]
        pixels = [(round(a*scale),round(b*scale)) for a,b in points]
        draw.polygon(pixels, fill=fill)
        if outline:
            draw.line(pixels+[pixels[0]],fill=outline,width=round(width*scale),joint='curve')
    def text(label, x, y, size, color, center=False):
        # Reading labels and controls stay sharp at the smallest window size.
        face = reading_font if size <= 16 else font_path
        font = ImageFont.truetype(str(face), round(size * scale))
        bounds = draw.textbbox((0, 0), label, font=font)
        px = x * scale - ((bounds[2] - bounds[0]) / 2 if center else 0)
        draw.text((round(px-bounds[0]), round(y*scale-bounds[1])), label, font=font, fill=color)
    ink, muted, gold = '#f1e7d3', '#b9adbf', '#bd9954'
    # Match the dragon's charcoal/violet armor and the castle's warm metal.
    # Keep the original bounds, controls and frame-rate row inside this frame.
    plate(459, 274, 314, 264, 14, (7, 5, 12, 130))
    plate(459, 268, 314, 267, 14, '#191722', '#71617d', 1.5)
    plate(463, 272, 306, 259, 11, '#30273d', '#494052', 1)
    plate(467, 276, 298, 251, 8, '#24202d')
    # Restrained brass corners echo the logo without adding another sun.
    for points in (((477,270),(493,270)), ((739,270),(755,270)),
                   ((461,286),(461,300)), ((771,286),(771,300)),
                   ((477,533),(493,533)), ((739,533),(755,533))):
        draw.line([(round(x*scale),round(y*scale)) for x,y in points],fill=gold,width=scale)
    plate(483, 283, 14, 17, 6, '#30273d', gold, 1)
    plate(488, 288, 4, 7, 2, '#bd9954')
    text('欢迎回来', 512, 283, 16, ink)
    draw.line(tuple(round(v*scale) for v in (609,292,749,292)),fill='#494052',width=scale)
    for label, y in (('账号', 310), ('密码', 359)):
        text(label, 479, y+12, 14, ink)
        plate(558, y, 191, 38, 5, '#15121d', '#71617d', 1)
        plate(560, y+2, 187, 34, 4, '#1c1924', '#3e354b', 1)
    text('显示密码', 501, 414, 12, muted)
    text('记住密码', 649, 414, 12, muted)
    for x in (479, 627):
        # The existing native blue check remains visible on neutral stone.
        plate(x, 412, 15, 15, 2, '#d8cdbb', '#8f7a60', 1)
    for x, width, label, primary in ((471, 76, '注册', False), (566, 98, '登录', True), (680, 78, '离开', False)):
        # Native hit rectangles are wider and contain these complete faces.
        edge, face, label_ink = ('#6f4b26', gold, '#191722') if primary else ('#15121d', '#30273d', ink)
        plate(x, 438, width, 33, 5, edge)
        plate(x, 436, width, 31, 5, face, '#dac293' if primary else '#71617d', 1)
        text(label, x+width/2, 443, 16, label_ink, center=True)
    draw.line(tuple(round(v * scale) for v in (479, 486, 754, 486)), fill='#494052', width=scale)
    text('帧率', 479, 505, 12, muted)
    # Four 59px caps at a 66px pitch. The native painter draws the selection
    # underline at 515 + index*66, so both states share one geometry.
    for index, rate in enumerate((64, 128, 256, 512)):
        x = 508 + index * 66
        plate(x, 496, 59, 29, 4, '#1c1924', '#61516d', 1)
        text(str(rate), x + 29.5, 503, 12, ink, center=True)
    # Independent switches on the next row; both start closed and the painter
    # draws their own underline at y=560.
    for x, label in ((598, '千帧'), (688, '高清')):
        plate(x, 535, 77, 29, 4, '#1c1924', '#61516d', 1)
        text(label, x + 38.5, 542, 12, ink, center=True)
    notice = paint_project_notice(canvas, scale, reading_font)
    result = canvas.resize((1600, 1200), Image.Resampling.LANCZOS)
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_bytes(b'QQTBGRA1'+struct.pack('<II',*result.size)+result.tobytes('raw','BGRA'))
    result.save(output.with_suffix('.png'))
    notice['atlas']=build_project_notice_atlas(output.with_name('qqt_notice_hd.bgra'),reading_font)
    metadata = dict(font=font_path.name, font_sha256=hashlib.sha256(font_path.read_bytes()).hexdigest(),
        reading_font=reading_font.name,
        reading_font_sha256=hashlib.sha256(reading_font.read_bytes()).hexdigest(),
        size=list(result.size), sha256=hashlib.sha256(output.read_bytes()).hexdigest(),
        display_rates=[64,128,256,512], optional_input_hz=1024, hd_default=True,
        independent_switches=[[598,535,77,29,'千帧'],[688,535,77,29,'高清']],
        project_notice=notice)
    output.with_suffix('.json').write_text(json.dumps(metadata,ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps(metadata,ensure_ascii=False))


def replace_fps_label(source, output, label):
    """Change only the 256 label in a legacy frozen three-cap HD panel.

    Panels generated by build() already carry the four fixed caps and both
    switches, so they must never be patched here. Verify the target rectangle
    still sits inside one legacy button face and abort otherwise.
    """
    if output.exists() or source.resolve() == output.resolve():
        raise ValueError('Never overwrite an existing panel')
    raw = source.read_bytes()
    if raw[:8] != b'QQTBGRA1' or struct.unpack_from('<II', raw, 8) != (1600, 1200) or len(raw) != 16 + 1600*1200*4:
        raise ValueError('Expected the original 1600x1200 BGRA login panel')
    panel = Image.frombytes('RGBA', (1600, 1200), raw[16:], 'raw', 'BGRA')
    # This rectangle lies wholly inside the existing button face. Preserve
    # its border, hit area, highlight, other text, notice and all game art.
    x, y, width, height = 692, 499, 69, 21
    # The old frame already has an opaque border at y=535. Sample inside
    # the new switch faces, where the old panel is transparent.
    if any(panel.getpixel((x * 2, 548 * 2))[3] > 60 for x in (604, 697)):
        raise ValueError('Panel already carries the switch row; regenerate instead of relabelling')
    patch = Image.new('RGBA', (width*3, height*3), '#1c1924')
    draw = ImageDraw.Draw(patch)
    font_path = Path(os.environ.get('WINDIR', r'C:\Windows')) / 'Fonts/msyhbd.ttc'
    font = ImageFont.truetype(str(font_path), 36)
    bounds = draw.textbbox((0, 0), label, font=font)
    left = round((726.5-x)*3 - (bounds[2]-bounds[0])/2 - bounds[0])
    top = round((503-y)*3 - bounds[1])
    draw.text((left, top), label, font=font, fill='#f1e7d3')
    patch = patch.resize((width*2, height*2), Image.Resampling.LANCZOS)
    panel.paste(patch, (x*2, y*2))
    updated = raw[:16] + panel.tobytes('raw', 'BGRA')
    # Byte-level scope check, independent of visual review.
    for row in range(1200):
        start = 16 + row*1600*4
        if y*2 <= row < (y+height)*2:
            assert updated[start:start+x*2*4] == raw[start:start+x*2*4]
            assert updated[start+(x+width)*2*4:start+1600*4] == raw[start+(x+width)*2*4:start+1600*4]
        else:
            assert updated[start:start+1600*4] == raw[start:start+1600*4]
    output.parent.mkdir(parents=True, exist_ok=True)
    output.write_bytes(updated)
    panel.save(output.with_suffix('.png'))
    metadata = dict(source_sha256=hashlib.sha256(raw).hexdigest(), sha256=hashlib.sha256(updated).hexdigest(),
        size=[1600,1200], changed_logical_rectangle=[x,y,width,height], outside_rectangle_identical=True,
        label=label, font_sha256=hashlib.sha256(font_path.read_bytes()).hexdigest())
    output.with_suffix('.json').write_text(json.dumps(metadata, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
    print(json.dumps(metadata, ensure_ascii=False))

def replace_fps_fixed_label(source, output):
    replace_fps_label(source, output, '256')


if __name__ == '__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('output',type=Path)
    parser.add_argument('--font',type=Path)
    parser.add_argument('--overlay-existing', type=Path, help='Preserve the local HD panel while updating only the notice and old footer areas')
    parser.add_argument('--restore-panel', type=Path, help='Verified pre-card panel used only to restore the old left card rectangle')
    parser.add_argument('--fps-fixed-existing', type=Path, help='Legacy three-cap panels only: relabel the single 256 button; new four-cap panels must be regenerated')
    args=parser.parse_args()
    if args.fps_fixed_existing:
        if args.overlay_existing or args.restore_panel:
            parser.error('--fps-fixed-existing cannot be combined with notice overlays')
        replace_fps_fixed_label(args.fps_fixed_existing, args.output)
    elif args.overlay_existing:
        overlay_project_notice(args.overlay_existing, args.output, args.restore_panel)
    else:
        build(args.output,args.font)

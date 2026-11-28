"""Read-only native-resource preview for Golden Armor inner city (map 218).

Writes only to a separate review directory. Never stages resources into a client.
"""
import argparse
import copy
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import sys

import numpy as np
from PIL import Image, ImageDraw, ImageFont, ImageFilter

ROOT = Path(__file__).resolve().parents[1]
NEAREST = Image.Resampling.NEAREST


def sha(raw):
    return hashlib.sha256(raw).hexdigest()


def decode(raw):
    assert raw[:8] == b'QQF\x1aDIMG'
    version, header, count, directions, ox, oy, cw, ch = struct.unpack_from('<4I4i', raw, 8)
    at, frames = 40, []
    for index in range(count):
        marker, x, y, mode = struct.unpack_from('<IiiI', raw, at)
        at += 16
        if not mode:
            frames.append(None)
            continue
        w, h, stride = struct.unpack_from('<3I', raw, at)
        at += 12
        bpp = {1: 2, 3: 3, 8: 4, 16: 3, 0x11000000: 3}[mode]
        pixels = raw[at:at+w*h*bpp]
        at += len(pixels)
        if mode == 8:
            im = Image.frombytes('RGBA', (w, h), pixels, 'raw', 'BGRA')
        elif mode == 16:
            im = Image.frombytes('RGB', (w, h), pixels, 'raw', 'BGR').convert('RGBA')
        else:
            colors = np.frombuffer(pixels[:w*h*2], '<u2').astype(np.uint32).reshape(h, w)
            rgba = np.zeros((h, w, 4), dtype=np.uint8)
            rgba[:, :, 0] = (colors >> 11)*255//31
            rgba[:, :, 1] = ((colors >> 5) & 63)*255//63
            rgba[:, :, 2] = (colors & 31)*255//31
            rgba[:, :, 3] = 255 if mode == 1 else np.minimum(255, (np.frombuffer(pixels[w*h*2:], np.uint8).astype(np.uint32).reshape(h,w)*255+16)//32)
            im = Image.fromarray(rgba)
        frames.append(dict(image=im, x=x, y=y, mode=mode, index=index))
    assert at == len(raw), (at, len(raw))
    return dict(canvas=(cw,ch), origin=(ox,oy), directions=directions, frames=frames)


def read_props(raw):
    version, count = struct.unpack_from('<2I', raw)
    result, at = {}, 8
    for _ in range(count):
        elem, w, h, x, y, life, level, special = struct.unpack_from('<I4h3i', raw, at)
        at += 24
        attrs = struct.unpack_from('<%di' % (w*h), raw, at)
        at += w*h*4
        result[elem] = dict(width=w, height=h, x=x, y=y, life=life, level=level, special=special, attrs=attrs)
    assert at == len(raw)
    return result


def font(size):
    return ImageFont.truetype('C:/Windows/Fonts/msyh.ttc', size)


EDIT_IDS = {3050, 3051, 3053, 3054, 3055, 3059}


def quiet_floor(im):
    """Reduce only texture contrast, retaining the original pixel grid and seams."""
    rgba = np.array(im)
    rgb = rgba[:,:,:3].astype(float)
    median = np.array(im.convert('RGB').filter(ImageFilter.MedianFilter(3))).astype(float)
    h,w = rgb.shape[:2]
    yy,xx = np.mgrid[:h,:w]
    seam = ((xx % 40 <= 1) | (xx % 40 >= 38) | (yy % 40 <= 1) | (yy % 40 >= 38))
    # The neutral warm stone is distinguished from the saturated carpet in elem59.
    stone = (rgb.max(axis=2)-rgb.min(axis=2)) < 56
    filtered = rgb*.25+median*.75
    for y in range(0,h,40):
        for x in range(0,w,40):
            block = filtered[y:y+40,x:x+40]
            mask = stone[y:y+40,x:x+40]
            if mask.any():
                mean = np.median(block[mask],axis=0)
                block[:] = block*.5+mean*.5
    rgb[stone & ~seam] = filtered[stone & ~seam]
    rgb[stone & seam] = rgb[stone & seam]*.9+median[stone & seam]*.1
    # Keep the authentic red carpet, border and dragon; compress its gold/red contrast.
    carpet = ~stone
    rgb[carpet] = rgb[carpet]*.46+np.array([133,40,28])*.54
    rgba[:,:,:3] = np.clip(np.rint(rgb),0,255).astype(np.uint8)
    return Image.fromarray(rgba)


def clear_box(im):
    rgba = np.array(im)
    rgb = rgba[:,:,:3].astype(float)
    h,w = rgb.shape[:2]
    yy,xx = np.mgrid[:h,:w]
    # Retain the carved emblem, but reduce highlights on its face and the three gold bosses.
    face = (xx>=7)&(xx<w-7)&(yy>=6)&(yy<29)
    rgb[face] = rgb[face]*.76+np.array([119,53,17])*.24
    front = (yy>=32)&(yy<h-4)
    rgb[front] *= .79
    solid = rgba[:,:,3] >= 240
    mask = Image.fromarray((solid*255).astype(np.uint8))
    eroded = np.array(mask.filter(ImageFilter.MinFilter(3))) > 0
    edge = solid & ~eroded
    rgb[edge] = rgb[edge]*.22+np.array([53,29,17])*.78
    # Use the original transparent footprint for the contact shadow: no enlarged canvas.
    shadow = (yy>=h-6)&(rgba[:,:,3]>0)&((rgb.mean(axis=2)<75)|(rgba[:,:,3]<160))
    rgb[shadow] *= .50
    rgba[:,:,:3] = np.clip(np.rint(rgb),0,255).astype(np.uint8)
    return Image.fromarray(rgba)


def contact_shadow(im):
    rgba = np.array(im)
    rgb = rgba[:,:,:3].astype(float)
    yy = np.arange(im.height)[:,None]
    bottom = yy >= im.height-10
    # Strengthen existing dark base/shadow pixels; keep every alpha value intact.
    mask = bottom & (rgba[:,:,3]>0) & ((rgb.mean(axis=2)<95) | (rgba[:,:,3]<200))
    rgb[mask] *= .58
    rgba[:,:,:3] = np.clip(np.rint(rgb),0,255).astype(np.uint8)
    return Image.fromarray(rgba)


def clarity(im, elem):
    if elem in (3053,3059):
        result = quiet_floor(im)
    elif elem in (3054,3055):
        result = clear_box(im)
    elif elem in (3050,3051):
        result = contact_shadow(im)
    else:
        return im.copy()
    assert result.size == im.size
    assert result.getchannel('A').tobytes() == im.getchannel('A').tobytes()
    return result


def comparison(left, right, title, subtitle, scale=1):
    assert left.size == right.size
    w,h = left.width*scale, left.height*scale
    result = Image.new('RGB',(w*2+72,h+132),'#151d27')
    draw = ImageDraw.Draw(result)
    draw.text((24,14),title,font=font(24),fill='#f6dfae')
    draw.text((24,49),subtitle,font=font(14),fill='#bdc7d3')
    draw.text((24,78),'原版',font=font(18),fill='#d6dce4')
    draw.text((w+48,78),'清晰版',font=font(18),fill='#f5cf79')
    for x,im in ((24,left),(w+48,right)):
        resized = im.resize((w,h),NEAREST)
        background = Image.new('RGBA',resized.size,'#393b39')
        background.alpha_composite(resized.convert('RGBA'))
        result.paste(background.convert('RGB'),(x,108))
    return result


def render(layers, props, sprites, replacements=None):
    replacements = replacements or {}
    calls = []
    for layer in (2, 1, 0):
        for y in range(13):
            for x in range(15):
                elem = int(layers[layer,y,x])
                if elem <= 0:
                    continue
                f = next(f for f in sprites[elem]['frames'] if f)
                im = replacements.get(elem, f['image'])
                p = props[elem]
                calls.append((im, x*40-p['x']+f['x'], y*40-p['y']+f['y']))
    minx = min(0, min(c[1] for c in calls))
    miny = min(0, min(c[2] for c in calls))
    maxx = max(600, max(x+im.width for im,x,y in calls))
    maxy = max(520, max(y+im.height for im,x,y in calls))
    result = Image.new('RGBA',(maxx-minx,maxy-miny))
    for im,x,y in calls:
        result.alpha_composite(im,(x-minx,y-miny))
    return result, (minx,miny)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    client, out = args.client.resolve(), args.output.resolve()
    if out.is_relative_to(client) or client.is_relative_to(out):
        raise ValueError('Preview output must be separate from the client')
    out.mkdir(parents=True, exist_ok=True)
    sys.path.insert(0, str(ROOT/'scripts'))
    spec = importlib.util.spec_from_file_location('native_assets', ROOT/'scripts/stage-hd-ui.py')
    native = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(native)
    read = native.archive_reader(client)
    rawmap = (client/'map/town17_8.map').read_bytes()
    version, rule, players, width, height = struct.unpack_from('<5I', rawmap)
    assert version == 4 and (width,height) == (15,13)
    layers = np.frombuffer(rawmap, '<i4', count=width*height*3, offset=20).reshape(3,height,width)
    props = read_props(read('object/mapelem/mapelem.prop'))
    ids = sorted(int(i) for i in np.unique(layers) if i > 0)
    records, sprites = [], {}
    cities = ['', 'desert','snow','town','mine','water','field','bomb','bun','pig','treasure','match','sculpture','machine','box','practice','exploration','common','pve','tank']
    for elem in ids:
        path = 'object/mapelem/%s/elem%d_stand.img' % (cities[elem//1000], elem%1000)
        raw = read(path)
        data = decode(raw)
        sprites[elem] = data
        records.append(dict(id=elem, path=path, source_sha256=sha(raw), canvas=data['canvas'], origin=data['origin'], frames=len(data['frames']), properties=props[elem], layers=[i for i in range(3) if elem in layers[i]], cells=[[int(x),int(y)] for l,y,x in np.argwhere(layers==elem)]))
    atlas = Image.new('RGB', (1000, ((len(ids)+5)//6)*170), '#242b34')
    d = ImageDraw.Draw(atlas)
    for n, elem in enumerate(ids):
        x, y = (n%6)*166, (n//6)*170
        frame = next(f for f in sprites[elem]['frames'] if f)
        im = frame['image']
        scale = min(2, 150/im.width, 115/im.height)
        im = im.resize((int(im.width*scale), int(im.height*scale)), NEAREST)
        atlas.paste(im,(x+(160-im.width)//2,y+30),im)
        p = props[elem]
        d.text((x+5,y+3), '%d / 层%s' % (elem, ','.join(str(i) for i in range(3) if elem in layers[i])),font=font(14),fill='white')
        d.text((x+5,y+145), 'life %s / offset %s,%s' % (p['life'],p['x'],p['y']),font=font(12),fill='#acbacb')
    atlas.save(out/'resource-atlas.png')
    (out/'original-png').mkdir(exist_ok=True)
    for elem in ids:
        next(f for f in sprites[elem]['frames'] if f)['image'].save(out/'original-png'/('%d.png'%elem))
    original, origin = render(layers,props,sprites)
    original.save(out/'original-native.png')
    modified = copy.deepcopy(sprites)
    changes = []
    for record in records:
        elem = record['id']
        for frame in modified[elem]['frames']:
            if frame is None:
                continue
            before = frame['image']
            frame['image'] = clarity(before,elem)
            baseline = sprites[elem]['frames'][frame['index']]
            assert all(frame[k] == baseline[k] for k in ('x','y','mode','index'))
            if elem in EDIT_IDS:
                directory = out/'clarity-png'/str(elem)
                directory.mkdir(parents=True,exist_ok=True)
                frame['image'].save(directory/('frame-%02d.png'%frame['index']))
                changes.append(dict(id=elem,frame=frame['index'],size=before.size,alpha_preserved=True,changed_rgb_pixels=int(np.any(np.array(before)[:,:,:3]!=np.array(frame['image'])[:,:,:3],axis=2).sum())))
            else:
                assert frame['image'].tobytes() == before.tobytes()
        assert sha(read(record['path'])) == record['source_sha256'], 'Source changed during preview'
    clear, clear_origin = render(layers,props,modified)
    assert origin == clear_origin and original.size == clear.size
    clear.save(out/'clarity-native.png')
    for name, im in (('original',original),('clarity',clear)):
        im.resize((im.width*2,im.height*2),NEAREST).save(out/(name+'-2x.png'))
    comparison(original,clear,'黄金甲内城 · 地图清晰模式预览','真实 town17_8.map / 原始开局布局 / 静态地图离线合成 / 1× 原始像素').save(out/'full-comparison.png')
    # The original static map contains many boxes over the carpet, so also show the complete floor alone.
    floor = next(f for f in sprites[3059]['frames'] if f)['image']
    clearfloor = next(f for f in modified[3059]['frames'] if f)['image']
    comparison(floor,clearfloor,'地面图层 · 无遮挡对照','保留砖缝、红毯布局、金边与龙纹；仅压低纹理和花纹对比').save(out/'floor-comparison.png')
    comparison(floor.crop((0,0,120,80)),clearfloor.crop((0,0,120,80)),'地砖 · 4× 局部','同一真实地面资源区域 / 最近邻放大，保留像素边界',4).save(out/'detail-stone.png')
    comparison(floor.crop((218,58,380,220)),clearfloor.crop((218,58,380,220)),'红毯 · 3× 局部','保留原版龙纹和边框；降低金色花纹与红底之间的对比',3).save(out/'detail-carpet.png')
    # Crop the same three adjacent boxes and floor from the actual full-map composition.
    box_crop = (40-origin[0],440-origin[1],160-origin[0],520-origin[1])
    comparison(original.crop(box_crop),clear.crop(box_crop),'箱子与落地阴影 · 4× 局部','相同地图坐标 / 原始尺寸与透明边界 / 深褐内描边、正面降噪、原有接地阴影加强',4).save(out/'detail-boxes.png')
    assert (client/'map/town17_8.map').read_bytes() == rawmap
    validation = dict(map_sha256=sha(rawmap),native_size=original.size,origin=origin,edited_ids=sorted(EDIT_IDS),preserved_ids=sorted(set(ids)-EDIT_IDS),all_frame_sizes_offsets_and_alpha_preserved=True,source_resources_read_only=True,dynamic_characters_and_boss_not_rendered=True,changed_frames=changes)
    (out/'validation.json').write_text(json.dumps(validation,ensure_ascii=False,indent=2),encoding='utf-8')
    html = '''<!doctype html><html lang="zh-CN"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>黄金甲内城 · 地图清晰模式</title>
<style>body{margin:0;background:#111923;color:#d7e0eb;font:16px/1.65 "Microsoft YaHei",sans-serif}main{max-width:1320px;margin:auto;padding:28px}h1{color:#f4d8a4;font-size:27px}p{max-width:1000px}nav{display:flex;flex-wrap:wrap;gap:10px;margin:20px 0}a{color:#ffe1a0}nav a,button{padding:8px 16px;border:1px solid #556273;border-radius:7px;background:#243142;color:#ffe1a0;text-decoration:none;cursor:pointer}img{display:block;max-width:100%;height:auto;margin:20px auto;border:1px solid #354253}#switch{image-rendering:pixelated;width:100%;max-width:1206px}.note{color:#a6b4c4}section{margin-top:36px}</style>
<main><h1>黄金甲内城 · 地图清晰模式 / 第一版</h1>
<p>以真实 <code>town17_8.map</code> 与原始 DIMG 素材离线合成。左侧原版，右侧清晰版。保留红金风格，调整地面、红毯、箱子和灯柱接地阴影。</p>
<p class="note">这是原始开局的静态地图，箱子数量多于已破坏部分箱子的实战截图。不包含动态玩家或 Boss。人物、Boss 资源未修改；地图中的持矛金人、背景人物也保留原样。未安装资源或接入游戏。</p>
<nav><a href="#full">整图对照</a><a href="#toggle">同位置切换</a><a href="#floor">地面图层</a><a href="#details">局部放大</a><a href="validation.json">验证记录</a></nav>
<section id="full"><img src="full-comparison.png" alt="左原版右清晰版完整地图"><p><a href="original-2x.png">查看原版 2× PNG</a>　<a href="clarity-2x.png">查看清晰版 2× PNG</a></p></section>
<section id="toggle"><h2>同位置切换</h2><button onclick="show(false)">原版</button> <button onclick="show(true)">清晰版</button> <span id="state">当前：清晰版</span><img id="switch" src="clarity-2x.png" alt="同位置切换的完整地图"></section>
<section id="floor"><img src="floor-comparison.png" alt="地面图层无遮挡对照"></section>
<section id="details"><img src="detail-stone.png" alt="地砖4倍局部对照"><img src="detail-carpet.png" alt="红毯3倍局部对照"><img src="detail-boxes.png" alt="箱子4倍局部对照"></section>
<p class="note">原资源只读。预览 PNG 保持原始尺寸、透明度、帧数和偏移；所有放大图使用最近邻。PNG 副本仅用于评审，未生成可安装补丁。</p></main>
<script>function show(clear){document.getElementById('switch').src=(clear?'clarity':'original')+'-2x.png';document.getElementById('state').textContent='当前：'+(clear?'清晰版':'原版')}</script></html>'''
    (out/'index.html').write_text(html,encoding='utf-8')
    (out/'source-inventory.json').write_text(json.dumps(dict(client=str(client), map='map/town17_8.map', map_sha256=sha(rawmap), header=[version,rule,players,width,height], resources=records, layers=layers.tolist()),ensure_ascii=False,indent=2),encoding='utf-8')
    print(json.dumps(dict(resources=len(ids), ids=ids, output=str(out)),ensure_ascii=False))


if __name__ == '__main__':
    main()

"""Second, review-only box boundary pass on cached native Golden Armor resources.

Uses the first preview's exact source PNGs and asserts its map reconstruction.
No game client reads/writes, geometry changes or integration.
"""
import argparse
import copy
import importlib.util
import json
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw, ImageFilter

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('golden_preview', ROOT/'scripts/preview-golden-map-clarity.py')
preview = importlib.util.module_from_spec(spec)
spec.loader.exec_module(preview)


def strong_edges(source):
    im = preview.clear_box(source)
    rgba = np.array(im)
    rgb = rgba[:,:,:3].astype(float)
    solid = rgba[:,:,3] >= 240
    # Padding is essential: the source box touches the right edge of its frame.
    # An unpadded min filter replicates that edge and misses the right-hand contour.
    padded = Image.fromarray(np.pad(solid.astype(np.uint8)*255, 2))
    inner = np.array(padded.filter(ImageFilter.MinFilter(5)))[2:-2,2:-2] > 0
    ring = solid & ~inner
    rgb[ring] = np.array([43,25,17])
    rgb[:2] = np.where(solid[:2,:,None],np.array([43,25,17]),rgb[:2])
    # A controlled brass bevel lets the eye read each lid as one separate volume.
    h,w = solid.shape
    highlights = Image.new('L',(w,h))
    d = ImageDraw.Draw(highlights)
    d.line((7,2,w-5,2),fill=255,width=1)
    d.line((6,3,6,27),fill=170,width=1)
    mix = np.array(highlights).astype(float)/255*.78
    mix[~inner] = 0
    rgb = rgb*(1-mix[:,:,None])+np.array([224,154,59])*mix[:,:,None]
    # Give the lid a distinct lower lip without moving any pixels or frame bounds.
    for y,color in ((29,(102,53,20)),(30,(44,25,17)),(31,(62,32,17))):
        inside = solid[y] & inner[y]
        rgb[y,inside] = rgb[y,inside]*.22+np.array(color)*.78
    # Quiet the front ornaments so the hard seam carries more contrast than the motif.
    rgb[33:48,7:w-5] *= .90
    rgba[:,:,:3] = np.clip(np.rint(rgb),0,255).astype(np.uint8)
    result = Image.fromarray(rgba)
    assert result.size == source.size
    assert result.getchannel('A').tobytes() == source.getchannel('A').tobytes()
    return result


def pair(left,right,title,subtitle,scale=1):
    result = preview.comparison(left,right,title,subtitle,scale)
    d = ImageDraw.Draw(result)
    # Replace the first preview's labels, without touching either compared image.
    d.rectangle((0,75,result.width,106),fill='#151d27')
    d.text((24,78),'上一版',font=preview.font(18),fill='#d6dce4')
    d.text((left.width*scale+48,78),'第二版 · 加强箱子边界',font=preview.font(18),fill='#f5cf79')
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--source',type=Path,default=ROOT/'docs/qa/golden-map-clarity-20261105')
    parser.add_argument('--output',type=Path,default=ROOT/'docs/qa/golden-map-clarity-20261105/box-edges-v2')
    args = parser.parse_args()
    source,out = args.source.resolve(),args.output.resolve()
    if source == out:
        raise ValueError('Keep the first preview and second preview separate')
    out.mkdir(parents=True,exist_ok=True)
    data = json.loads((source/'source-inventory.json').read_text(encoding='utf-8'))
    props = {r['id']:r['properties'] for r in data['resources']}
    layers = np.array(data['layers'])
    original,v1 = {},{}
    for record in data['resources']:
        elem = record['id']
        image = Image.open(source/'original-png'/('%d.png'%elem)).convert('RGBA')
        original[elem] = dict(frames=[dict(image=image,x=0,y=0)])
        alternate = source/'clarity-png'/str(elem)/'frame-00.png'
        v1[elem] = dict(frames=[dict(image=Image.open(alternate).convert('RGBA') if alternate.exists() else image.copy(),x=0,y=0)])
    # Native first-frame offsets are zero for these exact sources; prove the reconstruction.
    baseline,origin = preview.render(layers,props,original)
    old,old_origin = preview.render(layers,props,v1)
    assert baseline.tobytes() == Image.open(source/'original-native.png').tobytes()
    assert old.tobytes() == Image.open(source/'clarity-native.png').tobytes()
    v2 = copy.deepcopy(v1)
    for elem in (3054,3055):
        v2[elem]['frames'][0]['image'] = strong_edges(original[elem]['frames'][0]['image'])
        v2[elem]['frames'][0]['image'].save(out/('%d-v2.png'%elem))
    new,new_origin = preview.render(layers,props,v2)
    assert new_origin == old_origin == origin
    assert old.size == new.size and old.getchannel('A').tobytes() == new.getchannel('A').tobytes()
    for elem in v1:
        if elem not in (3054,3055):
            assert v1[elem]['frames'][0]['image'].tobytes() == v2[elem]['frames'][0]['image'].tobytes()
    new.save(out/'clarity-v2-native.png')
    new.resize((new.width*2,new.height*2),Image.Resampling.NEAREST).save(out/'clarity-v2-2x.png')
    pair(old,new,'黄金甲内城 · 箱子边界第二版','只调整两种箱子 / 地面、红毯、灯柱与金人沿用上一版 / 未接入游戏').save(out/'full-v1-v2.png')
    # A dense 3×3 patch includes both horizontal and vertical contact seams.
    x,y,w,h = 0,320,200,120
    rect = (x-origin[0],y-origin[1],x+w-origin[0],y+h-origin[1])
    pair(old.crop(rect),new.crop(rect),'相邻箱子 · 横向与纵向接缝','同一真实地图位置 / 3× 像素放大 / 加深左右侧边与下沿，顶部增加窄亮边',3).save(out/'box-seams-3x.png')
    # Complete two-box resource swatch on the unchanged first-pass floor.
    floor = Image.open(source/'clarity-png/3059/frame-00.png').convert('RGBA')
    swatches = []
    for group in (v1,v2):
        canvas = floor.crop((0,0,96,72))
        for elem,x in ((3054,4),(3055,47)):
            canvas.alpha_composite(group[elem]['frames'][0]['image'],(x,8))
        swatches.append(canvas)
    pair(*swatches,'箱子完整轮廓 · 5× 放大','两种原始箱子资源组合 / 尺寸与透明度保持原样 / 保留红金装饰',5).save(out/'box-sprites-5x.png')
    validation = dict(source_manifest_sha256=preview.sha((source/'source-inventory.json').read_bytes()),native_map_reconstruction='byte-exact',v1_map_reconstruction='byte-exact',changed_resource_ids=[3054,3055],other_map_resources_unchanged=True,geometry_and_alpha_unchanged=True,game_integration=False)
    (out/'validation.json').write_text(json.dumps(validation,ensure_ascii=False,indent=2),encoding='utf-8')
    (out/'README.md').write_text('''# 黄金甲内城箱子边界第二版

仅在第一版地图清晰预览基础上调整 3054、3055 两种箱子的 RGB；没有写入游戏或安装资源。

- `full-v1-v2.png`：上一版和第二版完整地图对照。
- `box-seams-3x.png`：真实地图密集箱子区域，查看横向和纵向接缝。
- `box-sprites-5x.png`：两种完整箱子资源在同一块地面上的组合。
- `clarity-v2-2x.png`：第二版完整地图，无说明文字，2 倍最近邻放大。

使用原版和第一版真实资源缓存。先逐字节重建原版和第一版地图，确认绘制位置一致；再仅修改两种箱子。新版本使用 2 像素深褐内轮廓、顶部窄铜金亮边和箱盖下沿暗线，减弱正面金饰的亮度。修正第一版内描边在贴到画布右沿时漏检边缘的问题。素材大小、透明度与定位保持原样。

人物、Boss、金人、地砖、红毯、灯柱及其他内容沿用第一版；静态地图不包含动态人物和 Boss。仅输出 PNG 供评审。

复现：`python scripts/preview-golden-box-edges.py`。验证见 `validation.json`。
''',encoding='utf-8')
    print(json.dumps(validation,ensure_ascii=False))


if __name__ == '__main__':
    main()

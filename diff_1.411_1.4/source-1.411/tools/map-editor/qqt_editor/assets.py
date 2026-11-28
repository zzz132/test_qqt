"""Local, read-only asset bundle. Importing a map never executes its Python."""
import ast
import io
import json
from pathlib import Path
import struct
import sys
import zipfile
from PIL import Image

THEMES = dict(enumerate(('desert','snow','town','mine','water','field','bomb','bun','pig','treasure',
                        'match','sculpture','machine','box','practice','exploration','common','pve','tank','paa'), 1))
NAMES = dict(zip(THEMES.values(), ('沙漠','雪地','城镇','矿洞','水面','田野','炸弹','包子','小猪','宝藏',
                                 '比赛','雕塑','机械','箱子','练习','探险','通用','PVE','坦克','PA')))


def metadata(source):
    """Read only literal class attributes and inheritance; never exec source."""
    classes = {}
    for node in ast.parse(source).body:
        if not isinstance(node, ast.ClassDef) or not node.name.startswith('QQTMapElem'):
            continue
        values = {}
        for base in node.bases:
            if isinstance(base, ast.Name):
                values.update(classes.get(base.id, {}))
        for line in node.body:
            if isinstance(line, ast.Assign):
                try:
                    value = ast.literal_eval(line.value)
                except (ValueError, TypeError):
                    continue
                for target in line.targets:
                    if isinstance(target, ast.Name):
                        values[target.id] = value
        classes[node.name] = values
    result = {}
    for name, values in classes.items():
        elem = values.get('imageID')
        if not isinstance(elem, int) or elem <= 0:
            continue
        result[elem] = dict(id=elem, theme=THEMES.get(elem // 1000, 'common'),
            offset=list(values.get('offset', (0, 0))), size=list(values.get('size', (1, 1))),
            life=values.get('LifeTime', -1), grid_attr=list(values.get('GridAttr', (0,))),
            can_hide=values.get('canHide', 0), special=values.get('canDoSpecial', 0),
            movable=values.get('canMove', 0))
    return result


def native_properties(raw, definitions):
    """Read the table consumed by the engine, including entries absent from Python."""
    if len(raw)<8 or len(raw)>8*1024*1024:
        raise ValueError('原生地图元素表长度不正确')
    version,count=struct.unpack_from('<II',raw)
    if version!=2 or count>65536:
        raise ValueError('不支持的原生元素表版本或数量')
    off,result=8,{}
    for _ in range(count):
        if off+24>len(raw):
            raise ValueError('原生元素表不完整')
        elem,w,h,x,y,life,level,special=struct.unpack_from('<IhhhhiiI',raw,off)
        off+=24
        if not 1<=w<=256 or not 1<=h<=256 or off+w*h*4>len(raw):
            raise ValueError('原生元素占地尺寸不正确')
        attrs=list(struct.unpack_from('<'+'I'*(w*h),raw,off))
        off+=w*h*4
        if elem in result:
            raise ValueError('原生元素编号重复')
        info=dict(definitions.get(elem,{}))
        info.update(id=elem,theme=THEMES.get(elem//1000,'common'),size=[w,h],offset=[x,y],
                    life=life,grid_attr=attrs,movable=special,level=level)
        info.setdefault('can_hide',0)
        info.setdefault('special',special)
        result[elem]=info
    if off!=len(raw):
        raise ValueError('原生元素表含多余数据')
    return result


def frames(data):
    """Decode native QQF DIMG incl. empty frames; preserve canvas offsets."""
    if len(data) < 40 or data[:8] != b'QQF\x1aDIMG':
        raise ValueError('不是 QQ堂图片')
    ver, header, count, dirs, _, _, cw, ch = struct.unpack_from('<8I', data, 8)
    if not 0 < count <= 4096 or dirs > 64 or not 0 < cw <= 4096 or not 0 < ch <= 4096:
        raise ValueError('图片尺寸或帧数异常')
    off = 40
    result = []
    for index in range(count):
        if off + 16 > len(data):
            raise ValueError('动画帧头不完整')
        _, x, y, mode = struct.unpack_from('<IiiI', data, off)
        off += 16
        if mode == 0:
            result.append(None)
            continue
        if off + 12 > len(data):
            raise ValueError('图片头不完整')
        w, h, stride = struct.unpack_from('<3I', data, off)
        off += 12
        if not 0 < w <= 4096 or not 0 < h <= 4096 or w * h > 4194304:
            raise ValueError('图片帧过大')
        n = w * h
        if mode in (3, 0x11000000):
            size = n * 3
            raw = data[off:off + size]
            if len(raw) != size:
                raise ValueError('图片像素不完整')
            image = Image.frombytes('RGB', (w, h), raw[:n * 2], 'raw', 'BGR;16').convert('RGBA')
            alpha = bytes((min(a, 32) * 255 + 16) // 32 for a in raw[n * 2:])
            image.putalpha(Image.frombytes('L', (w, h), alpha))
        elif mode in (8, 16):
            size = n * (4 if mode == 8 else 3)
            raw = data[off:off + size]
            if len(raw) != size:
                raise ValueError('图片像素不完整')
            image = Image.frombytes('RGBA' if mode == 8 else 'RGB', (w, h), raw,
                                    'raw', 'BGRA' if mode == 8 else 'BGR').convert('RGBA')
        else:
            raise ValueError('暂不支持图片模式 %d' % mode)
        off += size
        canvas = Image.new('RGBA', (cw, ch))
        canvas.alpha_composite(image, (x, y))
        result.append(canvas)
    return result


def base_dir():
    return Path(sys.executable).resolve().parent if getattr(sys, 'frozen', False) else Path(__file__).resolve().parents[1]


class Bundle:
    def __init__(self, path=None):
        if path:
            self.path=Path(path)
        elif getattr(sys,'frozen',False):
            self.path=Path(sys._MEIPASS)/'素材包.qqassets'
        else:
            self.path=base_dir()/'素材包.qqassets'
        self.archive = zipfile.ZipFile(self.path)
        meta = json.loads(self.archive.read('catalog.json'))
        self.elements = {int(k): v for k, v in meta['elements'].items()}
        self.templates = meta['monsters']
        self.maps = meta.get('maps', [])
        self.manifest = meta
        self.cache = {}

    def image(self, elem=None, npc=None):
        key = 'tiles/%d.png' % elem if elem is not None else 'monsters/%s.png' % npc
        if key not in self.cache:
            try:
                self.cache[key] = Image.open(io.BytesIO(self.archive.read(key))).convert('RGBA')
            except KeyError:
                self.cache[key] = None
        return self.cache[key]

    def level(self, name):
        from .core import decode_level
        return decode_level(self.archive.read('levels/' + name))

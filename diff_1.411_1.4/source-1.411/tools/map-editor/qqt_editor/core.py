"""Bounded native map codec, lossless monster model and editor operations."""
import copy
import io
import json
import math
import os
from pathlib import Path
import re
import struct
import tempfile
import xml.etree.ElementTree as ET
import zipfile
import zlib

LIMIT = 8 * 1024 * 1024
MAX_PLAYERS = 4
LAYERS = ('back', 'mid', 'fore')
POINTS = ('itpoints', 'sp1', 'sp2', 'bao')
MODE_NAMES = {1:'普通',2:'踢炸弹',3:'包子',4:'比武',5:'夺宝',6:'英雄',7:'机械',8:'推箱子',9:'教学',12:'探险',13:'坦克'}
# Required NPCInfo numbers and their native ranges. Labels are user-facing.
NPC_INFO_FIELDS = (
    ('NPCID', '怪物编号', 1, 65535),
    ('ImageID', '外观编号', 0, 65535),
    ('IsBoss', '首领标记', 0, 1),
    ('HP', '血量', 1, 65535),
    ('Defense', '防御', 0, 65535),
    ('Harm', '接触伤害', 0, 65535),
    ('Speed', '移动速度', 0, 100),
    ('MoveStrategy', '移动策略', 0, 255),
    ('BattleStrategy', '战斗策略', 0, 255),
    ('BornRow', '出生行', 0, 255),
    ('BornCol', '出生列', 0, 255),
    ('View', '视野', 0, 255),
)
NPC_BOUNDS_FIELDS = (('BeginRow', '范围起始行'), ('BeginCol', '范围起始列'),
                     ('EndRow', '范围结束行'), ('EndCol', '范围结束列'))
SKILL_ID = 'SkiLLID'
SKILL_LIMIT = 64
# Only these native skill attributes are known numbers. Other attributes may be
# text added by future clients and are preserved without conversion.
SKILL_NUMERIC_FIELDS = ('SkillTrigger', 'TimeTrigger', 'TimeLower', 'TimeUpper',
    'HPTrigger', 'HPLower', 'HPUpper', 'GEnmityTrigger', 'GEnmityLower',
    'GEnmityUpper', 'EnmityTrigger', 'EnmityLower', 'EnmityUpper')
SKILL_LABELS = {'SkillTrigger': '技能触发方式', 'TimeTrigger': '时间触发方式',
    'TimeLower': '时间下限', 'TimeUpper': '时间上限', 'HPTrigger': '血量触发方式',
    'HPLower': '血量下限', 'HPUpper': '血量上限', 'GEnmityTrigger': '群体仇恨触发方式',
    'GEnmityLower': '群体仇恨下限', 'GEnmityUpper': '群体仇恨上限',
    'EnmityTrigger': '仇恨触发方式', 'EnmityLower': '仇恨下限', 'EnmityUpper': '仇恨上限'}
INT32_MIN, INT32_MAX = -2147483648, 2147483647
# These native base sprites are constructed from the bun objective table,
# not by the general map-object factory (observed null objects in PVE).
BUN_BASES = {8009,8010,8014}


def atomic_write(path, data):
    path = Path(path)
    path.parent.mkdir(parents=True, exist_ok=True)
    fd, temp = tempfile.mkstemp(prefix='.' + path.name, dir=path.parent)
    try:
        with os.fdopen(fd, 'wb') as handle:
            handle.write(data)
            handle.flush()
            os.fsync(handle.fileno())
        os.replace(temp, path)  # Also breaks staging hardlinks instead of changing their source.
    finally:
        if os.path.exists(temp):
            os.unlink(temp)


def decode_map(data):
    if not 12 <= len(data) <= LIMIT:
        raise ValueError('地图文件长度不正确')
    stream = io.BytesIO(data)

    def read(fmt):
        fmt = '<' + fmt
        raw = stream.read(struct.calcsize(fmt))
        if len(raw) != struct.calcsize(fmt):
            raise ValueError('地图文件不完整，已停止读取')
        return struct.unpack(fmt, raw)

    ver, mode, maxp = read('III')
    if ver not in (1, 2, 3, 4):
        raise ValueError('暂不支持地图版本 %d' % ver)
    w, h = read('II') if ver == 4 else (15, 13)
    if not (1 <= w <= 256 and 1 <= h <= 256 and 1 <= maxp <= 8):
        raise ValueError('地图尺寸或人数超出范围')
    result = dict(ver=ver, mode=mode, maxp=maxp, W=w, H=h)
    for name in ('fore', 'mid', 'back'):
        result[name] = [list(read('i' * w)) for _ in range(h)]
    count, = read('I')
    if count > 65536:
        raise ValueError('道具数量过大')
    result['items'] = [list(read('IIIf')) for _ in range(count)]
    # The final bao list was appended by later maps; preserve its presence.
    for key in POINTS:
        if key == 'bao' and stream.tell() == len(data):
            result[key] = []
            result['has_bao'] = False
            continue
        count, = read('I')
        if count > 65536:
            raise ValueError('出生点数量过大')
        result[key] = [list(read('hh')) for _ in range(count)]
        if key == 'bao':
            result['has_bao'] = True
    result['tail'] = data[stream.tell():].hex()
    return result


def encode_map(m):
    w, h = int(m['W']), int(m['H'])
    if not 1 <= w <= 256 or not 1 <= h <= 256:
        raise ValueError('地图宽、高须在 1–256 格之间')
    if m['ver'] not in (1, 2, 3, 4) or (m['ver'] != 4 and (w, h) != (15, 13)):
        raise ValueError('旧版地图只支持 15×13；请另存为版本4')
    out = bytearray(struct.pack('<III', m['ver'], m['mode'], m['maxp']))
    if m['ver'] == 4:
        out.extend(struct.pack('<II', w, h))
    for key in ('fore', 'mid', 'back'):
        if len(m[key]) != h or any(len(row) != w for row in m[key]):
            raise ValueError('地图图层尺寸不一致')
        for row in m[key]:
            out.extend(struct.pack('<' + 'i' * w, *row))
    out.extend(struct.pack('<I', len(m['items'])))
    for item in m['items']:
        if not math.isfinite(float(item[3])):
            raise ValueError('道具权重必须是有效数字')
        out.extend(struct.pack('<IIIf', *item))
    for key in POINTS:
        if key == 'bao' and not m.get('has_bao', True) and not m.get(key):
            continue
        out.extend(struct.pack('<I', len(m.get(key, []))))
        for point in m.get(key, []):
            out.extend(struct.pack('<hh', *point))
    out.extend(bytes.fromhex(m.get('tail', '')))
    if len(out) > LIMIT:
        raise ValueError('地图过大')
    return bytes(out)


def new_map(w=15, h=13, ground=0):
    if not 3 <= w <= 256 or not 3 <= h <= 256:
        raise ValueError('新地图宽、高须在 3–256 格之间')
    return dict(ver=4, mode=1, maxp=4, W=w, H=h,
                fore=[[0] * w for _ in range(h)], mid=[[0] * w for _ in range(h)],
                back=[[ground] * w for _ in range(h)], items=[], itpoints=[],
                sp1=[[1, 1]], sp2=[], bao=[], has_bao=True, tail='')


def inflate(data):
    if not 2 <= len(data) <= LIMIT:
        raise ValueError('怪物 DAT 长度不正确')
    decoded = bytearray(data)
    decoded[-1] ^= decoded[0]
    for index in range(len(decoded) - 2, -1, -1):
        decoded[index] ^= decoded[index + 1]
    obj = zlib.decompressobj()
    raw = obj.decompress(decoded, LIMIT + 1)
    if len(raw) > LIMIT or not obj.eof or obj.unused_data or obj.unconsumed_tail:
        raise ValueError('怪物 DAT 损坏、过大或含多余数据')
    return raw


def deflate(xml):
    packed = zlib.compress(xml)
    out = bytearray(len(packed))
    for i in range(len(packed) - 1):
        out[i] = packed[i] ^ packed[i + 1]
    out[-1] = packed[-1] ^ out[0]
    if inflate(out) != xml:
        raise ValueError('怪物 DAT 编码校验失败')
    return bytes(out)


def decode_level(raw):
    if not raw.lstrip().startswith((b'<', b'\xef\xbb\xbf')):
        raw = inflate(raw)
    if len(raw) > LIMIT or b'<!DOCTYPE' in raw.upper() or b'<!ENTITY' in raw.upper():
        raise ValueError('怪物配置过大或含不支持的 XML 声明')
    match = re.search(br'encoding\s*=\s*[\'"]([^\'"]+)', raw[:160], re.I)
    encoding = match[1].decode('ascii').lower() if match else 'utf-8-sig'
    if encoding not in ('gb2312', 'gbk', 'utf-8', 'utf-8-sig'):
        raise ValueError('不支持的 XML 编码：' + encoding)
    text = raw.decode('gbk' if encoding == 'gb2312' else encoding)
    text = re.sub(r'^\ufeff?\s*<\?xml.*?\?>', '', text, count=1, flags=re.S)
    root = ET.fromstring(text)
    if root.tag != 'BattleMap' or len(root.findall('map')) != 1:
        raise ValueError('请选择 BattleMap 关卡配置')
    if root.find('map/NPCs') is None:
        raise ValueError('关卡配置缺少 NPCs')
    return root


def encode_level(root):
    root = copy.deepcopy(root)
    roster = root.find('map/NPCs')
    nodes = list(roster)
    if len(nodes) > 256:
        raise ValueError('每关最多支持 256 只怪物')
    roster.set('NPCNum', str(len(nodes)))
    for i, npc in enumerate(nodes, 1):
        npc.tag = 'NPC%d' % i
        skills = npc.find('NPCSkillInfo')
        if skills is not None:
            skills.set('SkillNums', str(len(skills)))
            for j, skill in enumerate(skills, 1):
                skill.tag = 'Skills%d' % j
    # Preserve all original attributes, skills, bounds, exit and unknown nodes.
    ET.indent(root, space='  ')
    text = '<?xml version="1.0" encoding="GB2312"?>\n' + ET.tostring(root, encoding='unicode') + '\n'
    try:
        return text.replace('\n', '\r\n').encode('gbk')
    except UnicodeEncodeError as e:
        raise ValueError('怪物名称或配置文字包含旧客户端不支持的字符，请改用 GBK 可表示的中文、字母或数字') from e


def new_level(w, h):
    root = ET.Element('BattleMap')
    node = ET.SubElement(root, 'map', ContinueID='1', NextMapIndex='0', LevelRow=str(h - 2), LevelCol=str(w - 2))
    fields = ET.SubElement(node, 'BattleFields', BattleNum='1')
    ET.SubElement(fields, 'Field1', ox='0', oy='0', w=str(w), h=str(h))
    ET.SubElement(node, 'NPCs', NPCNum='0')
    return root


def roster(root):
    return [] if root is None else list(root.find('map/NPCs'))


def anchor(m, catalog, layer, row, col):
    value = m[layer][row][col]
    if value >= 0:
        return row, col
    info = catalog.get(abs(value))
    if info:
        w, h = info['size']
        for r in range(max(0, row - h + 1), row + 1):
            for c in range(max(0, col - w + 1), col + 1):
                if m[layer][r][c] == -value and row < r + h and col < c + w:
                    return r, c
    raise ValueError('多格元素缺少左上角，请先运行地图检查')


def rebuild_item_points(m, catalog):
    m['itpoints'] = [[r,c] for r,row in enumerate(m['mid']) for c,value in enumerate(row)
                     if value>0 and catalog.get(value,{}).get('life',-1)>0 and not catalog.get(value,{}).get('can_hide',0)]


def erase(m, catalog, layer, row, col, sync=True):
    r, c = anchor(m, catalog, layer, row, col)
    value = abs(m[layer][r][c])
    w, h = catalog.get(value, {}).get('size', [1, 1])
    for y in range(r, min(m['H'], r + h)):
        for x in range(c, min(m['W'], c + w)):
            if (y, x) == (r, c) or m[layer][y][x] == -value:
                m[layer][y][x] = 0
    if sync and layer == 'mid':
        rebuild_item_points(m, catalog)


def place(m, catalog, layer, row, col, elem):
    info = catalog.get(elem)
    if not info or not info.get('available'):
        raise ValueError('此元素缺少当前客户端资源，不能放置')
    w, h = info['size']
    if row < 0 or col < 0 or row + h > m['H'] or col + w > m['W']:
        raise ValueError('元素占用 %d×%d 格，当前位置超出地图' % (w, h))
    for y in range(row, row + h):
        for x in range(col, col + w):
            erase(m, catalog, layer, y, x, sync=False)
    for y in range(row, row + h):
        for x in range(col, col + w):
            m[layer][y][x] = -elem
    m[layer][row][col] = elem
    if layer == 'mid':
        rebuild_item_points(m, catalog)


def blocked(m, catalog, row, col):
    for layer in LAYERS:
        value = m[layer][row][col]
        if value == 0:
            continue
        info = catalog.get(abs(value))
        if not info:
            return True
        r, c = anchor(m, catalog, layer, row, col)
        w = info['size'][0]
        attrs = info.get('grid_attr', [0])
        index = (row - r) * w + col - c
        attr = attrs[index] if index < len(attrs) else attrs[0]
        if (attr & 15) != 15:
            return True
    return False


def flood_fill(m,catalog,layer,row,col,elem):
    info=catalog.get(elem)
    if not info or not info.get('available') or info['size']!=[1,1]:
        raise ValueError('填充请选择可用的单格地面或墙体')
    old=m[layer][row][col]
    if old==elem:
        return
    if old<0 or (old and catalog.get(old,{}).get('size')!=[1,1]):
        raise ValueError('多格元素请用画笔整块替换，不能直接填充')
    pending=[(row,col)]
    m[layer][row][col]=elem
    while pending:
        r,c=pending.pop()
        for y,x in ((r-1,c),(r+1,c),(r,c-1),(r,c+1)):
            if 0<=y<m['H'] and 0<=x<m['W'] and m[layer][y][x]==old:
                m[layer][y][x]=elem
                pending.append((y,x))
    if layer=='mid':
        rebuild_item_points(m,catalog)


def _int_attr(node, key, label):
    raw = node.get(key)
    if raw is None or not raw.strip():
        raise ValueError('%s（%s）不能为空' % (label, key))
    try:
        return int(raw)
    except ValueError:
        raise ValueError('%s（%s）需要填写整数，当前值：%r' % (label, key, raw)) from None


def _ranged_int_attr(node, key, label, low, high):
    value = _int_attr(node, key, label)
    if not low <= value <= high:
        raise ValueError('%s（%s）应在 %d–%d 之间，当前值：%s'
                         % (label, key, low, high, node.get(key)))
    return value


def validate_skill_numbers(skills):
    """Check one NPCSkillInfo element without rewording blank optional values.

    ``SkiLLID`` is required; the known native numeric attributes may be blank
    and are kept verbatim. Unknown attributes are never converted, so future
    text fields survive editing and saving.
    """
    if skills is None:
        raise ValueError('缺少技能配置节点（NPCSkillInfo）')
    count = len(skills)
    if count > SKILL_LIMIT:
        raise ValueError('技能超过%d个，当前%d个' % (SKILL_LIMIT, count))
    for index, skill in enumerate(skills, 1):
        if not re.fullmatch(r'Skills\d+', skill.tag):
            raise ValueError('第%d个技能节点名称应为SkillsN，当前为：%s' % (index, skill.tag))
        raw = skill.get(SKILL_ID)
        if raw is None or not raw.strip():
            raise ValueError('技能%d的技能编号（%s）不能为空' % (index, SKILL_ID))
        try:
            skill_id = int(raw)
        except ValueError:
            raise ValueError('技能%d的技能编号（%s）需要填写1–65535的整数，当前值：%r'
                             % (index, SKILL_ID, raw)) from None
        if not 1 <= skill_id <= 65535:
            raise ValueError('技能%d的技能编号（%s）应在1–65535之间，当前值：%s'
                             % (index, SKILL_ID, raw))
        for key in SKILL_NUMERIC_FIELDS:
            raw = skill.get(key)
            if raw is None or not raw.strip():
                continue
            try:
                value = int(raw)
            except ValueError:
                raise ValueError('技能%d的%s（%s）需要填写32位整数，当前值：%r'
                                 % (index, SKILL_LABELS[key], key, raw)) from None
            if not INT32_MIN <= value <= INT32_MAX:
                raise ValueError('技能%d的%s（%s）须在32位整数范围内，当前值：%s'
                                 % (index, SKILL_LABELS[key], key, raw))


def validate(m, level, catalog):
    errors, warnings = [], []
    w, h = m['W'], m['H']
    try:
        maxp = int(m['maxp'])
    except (KeyError, TypeError, ValueError):
        return ['玩家上限人数不正确，当前值：%r' % (m.get('maxp'),)], []
    if not 1 <= maxp <= MAX_PLAYERS:
        errors.append('玩家人数上限须为1–%d名，当前值：%d' % (MAX_PLAYERS, maxp))
    if m['mode'] not in MODE_NAMES:
        errors.append('地图玩法编号不受支持')
    if m['mode'] in (3,6,13) and len(m.get('bao',[]))!=2:
        errors.append('此玩法需要恰好两个模式目标点')
    if level is not None and m['mode']!=12:
        errors.append('含怪物配置的地图需要选择探险玩法')
    try:
        encode_map(m)
    except (ValueError, TypeError, struct.error, KeyError) as e:
        return [str(e)], []
    for layer in LAYERS:
        expected = {}
        for r, row in enumerate(m[layer]):
            for c, value in enumerate(row):
                if value <= 0:
                    continue
                info = catalog.get(value)
                label = '%s层第%d行第%d列' % ({'back':'背景','mid':'障碍','fore':'遮挡'}[layer], r + 1, c + 1)
                if not info or not info.get('available'):
                    errors.append(label + '：元素 %d 不可用' % value)
                    continue
                if value in BUN_BASES:
                    if m['mode']!=3:
                        errors.append(label+'：包子基地素材只能用于包子玩法')
                    elif [r,c] not in m.get('bao',[]):
                        errors.append(label+'：基地左上角必须登记为模式目标点')
                ew, eh = info['size']
                if r + eh > h or c + ew > w:
                    errors.append(label + '：多格元素超出边界')
                    continue
                for y in range(r, r + eh):
                    for x in range(c, c + ew):
                        if (y, x) in expected:
                            errors.append(label + '：多格元素相互重叠')
                        expected[y, x] = value if (y, x) == (r, c) else -value
        for r, row in enumerate(m[layer]):
            for c, value in enumerate(row):
                if value != expected.get((r, c), 0):
                    errors.append('%s层第%d行第%d列：占位标记损坏' % (layer, r + 1, c + 1))
    if not m['sp1']:
        errors.append('请至少放置一个玩家1出生点')
    for key in POINTS:
        if len({tuple(p) for p in m.get(key,[])})!=len(m.get(key,[])):
            errors.append('%s 存在重复坐标'%key)
        if key in ('sp1','sp2') and len(m.get(key,[]))>MAX_PLAYERS:
            errors.append('每组玩家出生点最多%d个，当前%d个'
                          % (MAX_PLAYERS, len(m.get(key,[]))))
        for r, c in m.get(key, []):
            if not (0 <= r < h and 0 <= c < w):
                errors.append('%s 出生点超出地图' % key)
            else:
                try:
                    if key in ('sp1', 'sp2') and blocked(m, catalog, r, c):
                        errors.append('玩家出生点第%d行第%d列被障碍挡住' % (r + 1, c + 1))
                except ValueError:
                    pass
    if len(m['items'])>100:
        errors.append('掉落规则最多100项')
    if len({item[0] for item in m['items']})!=len(m['items']):
        errors.append('掉落规则的道具编号不能重复')
    for item_id, minimum, maximum, probability in m['items']:
        if item_id <= 0 or not (0 <= minimum <= maximum <= 32767) or not math.isfinite(probability) or not 0 <= probability <= 1:
            errors.append('掉落规则需要有效道具ID、0≤最少≤最多≤32767，以及0–1之间的概率')
    if level is not None:
        nodes = roster(level)
        if not nodes:
            warnings.append('关卡没有怪物：探险测试无法验证击杀通关')
        if len(nodes) > 256:
            errors.append('怪物超过256只')
        for i, npc in enumerate(nodes, 1):
            info = npc.find('NPCInfo')
            try:
                if info is None:
                    raise ValueError('缺少 NPCInfo 属性节点')
                values = {}
                for key, label, low, high in NPC_INFO_FIELDS:
                    if key == 'BornRow':
                        high = h - 1
                    elif key == 'BornCol':
                        high = w - 1
                    values[key] = _ranged_int_attr(info, key, label, low, high)
                r, c = values['BornRow'], values['BornCol']
                if blocked(m, catalog, r, c):
                    errors.append('怪物%d出生点被障碍挡住' % i)
                b = npc.find('NPCBounds')
                if b is None:
                    raise ValueError('缺少活动范围节点（NPCBounds）')
                r0, c0, r1, c1 = [_int_attr(b, key, label) for key, label in NPC_BOUNDS_FIELDS]
                if not (0 <= r0 <= r <= r1 < h and 0 <= c0 <= c <= c1 < w):
                    errors.append('怪物%d活动范围须位于地图内并包含出生点，当前：行%d–%d、列%d–%d'
                                  % (i, r0, r1, c0, c1))
                validate_skill_numbers(npc.find('NPCSkillInfo'))
            except (ValueError, AttributeError) as e:
                errors.append('怪物%d属性不正确：%s' % (i, e))
        node = level.find('map')
        try:
            r, c = int(node.get('LevelRow')), int(node.get('LevelCol'))
            if not (0 <= r < h and 0 <= c < w):
                errors.append('通关出口超出地图')
            elif blocked(m, catalog, r, c):
                errors.append('通关出口被障碍挡住')
        except (ValueError, TypeError):
            errors.append('通关出口行列不正确')
        if node.get('NextMapIndex', '0') != '0':
            warnings.append('此关仍有下一关；单关作品请将“下一关”设为0')
        fields = node.find('BattleFields')
        if fields is None or not len(fields):
            errors.append('请设置至少一个战场区域')
        else:
            for field in fields:
                try:
                    x, y, fw, fh = [int(field.get(k, '')) for k in ('ox', 'oy', 'w', 'h')]
                    if not (0 <= x < w and 0 <= y < h and 1 <= fw <= w - x and 1 <= fh <= h - y):
                        errors.append('战场区域超出地图')
                except ValueError:
                    errors.append('战场区域属性不正确')
    return list(dict.fromkeys(errors)), list(dict.fromkeys(warnings))


class Document:
    def __init__(self, m=None, level=None, title='我的地图'):
        self.map = m if m is not None else new_map()
        self.level = level
        self.title = title
        self.path = None
        self.undo_stack, self.redo_stack = [], []
        self.saved = self.snapshot()

    def snapshot(self):
        return (copy.deepcopy(self.map), ET.tostring(self.level) if self.level is not None else None, self.title)

    def restore(self, value):
        self.map, raw, self.title = copy.deepcopy(value)
        self.level = ET.fromstring(raw) if raw is not None else None

    @property
    def dirty(self):
        return self.snapshot() != self.saved

    def checkpoint(self):
        snap = self.snapshot()
        if not self.undo_stack or self.undo_stack[-1] != snap:
            self.undo_stack.append(snap)
            self.undo_stack = self.undo_stack[-60:]
        self.redo_stack.clear()

    def undo(self):
        if self.undo_stack:
            self.redo_stack.append(self.snapshot())
            self.restore(self.undo_stack.pop())

    def redo(self):
        if self.redo_stack:
            self.undo_stack.append(self.snapshot())
            self.restore(self.redo_stack.pop())

    def project_bytes(self):
        out = io.BytesIO()
        with zipfile.ZipFile(out, 'w', zipfile.ZIP_DEFLATED) as archive:
            archive.writestr('project.json', json.dumps({'format':'qqt-map-project', 'version':1, 'title':self.title}, ensure_ascii=False))
            archive.writestr('map.map', encode_map(self.map))
            if self.level is not None:
                archive.writestr('monsters.xml', encode_level(self.level))
        return out.getvalue()

    def save(self, path):
        atomic_write(path, self.project_bytes())
        self.path = Path(path)
        self.saved = self.snapshot()

    @classmethod
    def open(cls, path):
        path = Path(path)
        if path.stat().st_size > LIMIT:
            raise ValueError('工程文件过大')
        if path.suffix.lower() == '.map':
            return cls(decode_map(path.read_bytes()), title=path.stem)
        with zipfile.ZipFile(path) as archive:
            names = archive.namelist()
            if len(names) != len(set(names)) or set(names) - {'project.json', 'map.map', 'monsters.xml'}:
                raise ValueError('工程文件包含重复或未知条目')
            if sum(i.file_size for i in archive.infolist()) > LIMIT:
                raise ValueError('工程解压后过大')
            meta = json.loads(archive.read('project.json'))
            if meta.get('format') != 'qqt-map-project' or meta.get('version') != 1:
                raise ValueError('不支持的工程版本')
            m = decode_map(archive.read('map.map'))
            level = decode_level(archive.read('monsters.xml')) if 'monsters.xml' in names else None
            doc = cls(m, level, str(meta.get('title', path.stem)))
        doc.path = path
        return doc

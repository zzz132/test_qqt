"""Narrow local test-slot installation; never changes executable modules or player data."""
import ast
import datetime
import hashlib
import json
from pathlib import Path
import re
from . import core


def client_root(path):
    root = Path(path).resolve()
    if (root/'runtime/client-patched/Client.exe').exists():
        return root/'runtime/client-patched'
    if (root/'Client.exe').exists() and (root/'map/mapDesc.py').exists():
        return root
    raise ValueError('请选择包含 QQTang-Client.exe 或 Client.exe 的客户端目录')


def test_slots(path):
    root = client_root(path)
    rows = []
    text = (root/'map/mapDesc.py').read_bytes().decode('gbk')
    for line in text.splitlines():
        if not re.match(r'^\s*\(\s*\d+\s*,', line):
            continue
        row = ast.literal_eval(line.strip().rstrip(','))
        if len(row) >= 13 and 0 < row[0] <= 65535:
            if not isinstance(row[6], str) or Path(row[6]).name != row[6]:
                raise ValueError('地图登记的文件名不合法')
            source = root/'map'/row[6]
            if not source.resolve().is_relative_to(root):
                raise ValueError('地图文件指向客户端以外')
            if not source.is_file():
                continue
            geometry = core.decode_map(source.read_bytes())
            if geometry['mode'] not in (1,2,3,4,5,6,7,8,12,13):
                continue
            if geometry['mode']==12 and not (root/'config'/('battlefield_map%d.dat' % row[0])).is_file():
                continue
            row = list(row)
            # Retail mapDesc often says 15x13 even for 40x17 adventure maps.
            row[3], row[4] = geometry['W'], geometry['H']
            rows.append(tuple(row))
    return root, rows


def size_registration(raw, map_id, size):
    newline = b'\r\n' if b'\r\n' in raw else b'\n'
    name = ('battlefield_map%d' % map_id).encode()
    sections = list(re.finditer(rb'(?mi)^\[' + name + rb'\][^\r\n]*(?:\r?\n|$)', raw))
    if len(sections) != 1:
        raise ValueError('测试关卡在 GameCFG.ini 中缺少或重复登记')
    start = sections[0].end()
    following = re.search(rb'(?m)^\[', raw[start:])
    end = start + following.start() if following else len(raw)
    body = raw[start:end]
    keys = list(re.finditer(rb'(?mi)^([ \t]*mapCfgSize[ \t]*=[ \t]*)[^\r\n]*', body))
    if len(keys) > 1:
        raise ValueError('测试关卡 mapCfgSize 重复')
    if keys:
        k = keys[0]
        body = body[:k.start()] + k[1] + str(size).encode() + body[k.end():]
    else:
        body = body.rstrip(b'\r\n') + newline + b'mapCfgSize=' + str(size).encode() + newline
    return raw[:start] + body + raw[end:]


def running_client(root):
    """Query exact executable path; no global process names or forced termination."""
    import ctypes
    from ctypes import wintypes as wt
    if not hasattr(ctypes, 'WinDLL'):
        return False
    k = ctypes.WinDLL('kernel32', use_last_error=True)
    p = ctypes.WinDLL('psapi', use_last_error=True)
    k.OpenProcess.argtypes = [wt.DWORD, wt.BOOL, wt.DWORD]
    k.OpenProcess.restype = wt.HANDLE
    k.CloseHandle.argtypes = [wt.HANDLE]
    k.QueryFullProcessImageNameW.argtypes = [wt.HANDLE, wt.DWORD, wt.LPWSTR, ctypes.POINTER(wt.DWORD)]
    ids = (wt.DWORD * 16384)()
    count = wt.DWORD()
    if not p.EnumProcesses(ids, ctypes.sizeof(ids), ctypes.byref(count)):
        raise ValueError('无法确认客户端是否已退出，请稍后重试')
    expected = str(root/'Client.exe').casefold()
    for pid in ids[:count.value // ctypes.sizeof(wt.DWORD)]:
        handle = k.OpenProcess(0x1000, False, pid)
        if not handle:
            continue
        try:
            buf, n = ctypes.create_unicode_buffer(32768), wt.DWORD(32768)
            if k.QueryFullProcessImageNameW(handle, 0, buf, ctypes.byref(n)) and buf.value.casefold() == expected:
                return True
        finally:
            k.CloseHandle(handle)
    return False


def install(doc, catalog, path, map_id):
    root, rows = test_slots(path)
    # Local content mutations are only supported in an explicitly separate lab.
    if not (root/'.local-test-build').exists():
        raise ValueError('请选择独立本地测试客户端；正式联网目录只允许导出，不在这里直接替换关卡')
    if running_client(root):
        raise ValueError('此测试客户端正在运行，请退出后再导入地图')
    row = next((r for r in rows if r[0] == map_id), None)
    if row is None:
        raise ValueError('没有找到测试关卡')
    if (doc.map['W'], doc.map['H']) != (row[3], row[4]):
        raise ValueError('此测试关卡需要 %d×%d 格；请按该尺寸新建，或使用同尺寸的示例地图' % (row[3], row[4]))
    target_mode=core.decode_map((root/'map'/row[6]).read_bytes())['mode']
    if target_mode!=doc.map['mode']:
        raise ValueError('请选择相同玩法的测试关卡；当前作品为'+core.MODE_NAMES.get(doc.map['mode'],'未知玩法'))
    errors, _ = core.validate(doc.map, doc.level, catalog)
    if errors:
        raise ValueError('\n'.join(errors[:12]))
    if doc.map['mode']==12 and (doc.level is None or not core.roster(doc.level)):
        raise ValueError('探险试跑至少需要一只怪物，请从怪物库导入')
    cfg = root/'config/GameCFG.ini'
    updates = {root/'map'/row[6]:core.encode_map(doc.map)}
    if doc.level is not None:
        xml = core.encode_level(doc.level)
        updates[root/'config'/('battlefield_map%d.dat' % map_id)]=core.deflate(xml)
        updates[cfg]=size_registration(cfg.read_bytes(), map_id, len(xml))
    for target in updates:
        if not target.parent.resolve().is_relative_to(root):
            raise ValueError('测试目标目录指向客户端以外，已停止导入')
    backup = root/'map-editor-backups'/datetime.datetime.now().strftime('%Y%m%d-%H%M%S-%f')
    backup.mkdir(parents=True)
    manifest = dict(version=1, map_id=map_id, title=doc.title, files=[])
    for index, (target, content) in enumerate(updates.items()):
        old = target.read_bytes()
        core.atomic_write(backup/('%d.bin' % index), old)
        manifest['files'].append(dict(path=target.relative_to(root).as_posix(), backup='%d.bin' % index,
              before=hashlib.sha256(old).hexdigest(), after=hashlib.sha256(content).hexdigest()))
    core.atomic_write(backup/'restore.json', json.dumps(manifest, ensure_ascii=False, indent=2).encode('utf-8'))
    written = []
    try:
        for target, content in updates.items():
            core.atomic_write(target, content)
            written.append(target)
    except Exception:
        for target in written:
            index = list(updates).index(target)
            core.atomic_write(target, (backup/('%d.bin' % index)).read_bytes())
        raise
    return backup


def restore(path):
    root = client_root(path)
    if running_client(root):
        raise ValueError('请先退出此测试客户端')
    backups = sorted((root/'map-editor-backups').glob('*/restore.json'), reverse=True)
    if not backups:
        raise ValueError('这个客户端没有地图测试备份')
    file = backups[0]
    meta = json.loads(file.read_text('utf-8'))
    changes = []
    allowed = re.compile(r'^(map/[^/\\]+\.map|config/battlefield_map\d+\.dat|config/GameCFG\.ini)$')
    for item in meta['files']:
        if not allowed.fullmatch(item['path']) or not re.fullmatch(r'\d+\.bin', item['backup']):
            raise ValueError('备份路径不正确')
        target = root/item['path']
        if not target.resolve().is_relative_to(root):
            raise ValueError('备份目标超出客户端目录')
        if hashlib.sha256(target.read_bytes()).hexdigest() != item['after']:
            raise ValueError('测试后文件又被修改，已保留现场，不能覆盖：' + item['path'])
        raw = (file.parent/item['backup']).read_bytes()
        if hashlib.sha256(raw).hexdigest() != item['before']:
            raise ValueError('备份校验失败')
        changes.append((target, raw))
    for target, raw in changes:
        core.atomic_write(target, raw)
    file.rename(file.with_name('restored.json'))
    return meta['map_id']

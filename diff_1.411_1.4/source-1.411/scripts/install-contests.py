"""Install the isolated 1650 BOSS-only event variant on a staged client."""
import argparse
import ast
import importlib.util
from pathlib import Path
import re
import shutil
import tempfile
import zlib

ROOT = Path(__file__).resolve().parents[1]
EVENT_MAP = 1900


def decode(data):
    if len(data) < 2:
        raise ValueError('Truncated battlefield')
    out = bytearray(data)
    out[-1] = data[-1] ^ data[0]
    for index in range(len(data)-2, -1, -1):
        out[index] = data[index] ^ out[index+1]
    result = zlib.decompress(out)
    if not result or len(result) > 1024*1024:
        raise ValueError('Invalid battlefield size')
    return result


def encode(xml):
    compressed = zlib.compress(xml)
    out = bytearray(len(compressed))
    for index in range(len(out)-1):
        out[index] = compressed[index] ^ compressed[index+1]
    out[-1] = compressed[-1] ^ out[0]
    if decode(out) != xml:
        raise ValueError('Battlefield encoding did not round trip')
    return bytes(out)


def boss_only(xml):
    matches = list(re.finditer(rb'<NPC(\d+)>(.*?)</NPC\1>', xml, re.S))
    bosses = [m for m in matches if re.search(rb'<NPCInfo\b[^>]*\bNPCID="30104"[^>]*\bIsBoss="1"', m[2])]
    if len(matches) != 3 or len(bosses) != 1:
        raise ValueError('1650 must contain one verified 30104 boss and two minions')
    body = bosses[0][2]
    result, count = re.subn(rb'<NPCs\s+NPCNum="3">.*?</NPCs>', b'<NPCs NPCNum="1"><NPC1>'+body+b'</NPC1></NPCs>', xml, flags=re.S)
    if count != 1:
        raise ValueError('Ambiguous NPC composition')
    result = result.replace(b'NextMapIndex="1650"', b'NextMapIndex="1900"')
    return result


def descriptor(data):
    text = data.decode('gbk')
    rows = [line for line in text.splitlines() if re.match(r'^\(\s*1650\s*,', line)]
    if len(rows) != 1:
        raise ValueError('Missing or ambiguous original 1650 map descriptor')
    row = list(ast.literal_eval(rows[0].strip().rstrip(',')))
    row[0], row[2], row[11] = EVENT_MAP, '永冬之巅（伤害挑战）', 0
    value = repr(tuple(row)) + ','
    existing = list(re.finditer(r'^\(\s*1900\s*,[^\r\n]*', text, re.M))
    if len(existing) > 1:
        raise ValueError('Duplicate challenge descriptor')
    if existing:
        old = ast.literal_eval(existing[0][0].strip().rstrip(','))
        if old[6] != row[6] or old[11] != 0:
            raise ValueError('Map 1900 already belongs to another route')
        text = text[:existing[0].start()] + value + text[existing[0].end():]
    else:
        end = text.rfind(']')
        if end < 0:
            raise ValueError('Map descriptor list is incomplete')
        text = text[:end] + value + '\r\n' + text[end:]
    return text.encode('gbk')


def helper():
    spec = importlib.util.spec_from_file_location('forest_install', ROOT/'scripts/install-lost-forest.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def install(client, compile_bytecode=True, source_client=None):
    client = client.resolve(strict=True)
    original = client if source_client is None else source_client.resolve(strict=True)
    source_path = original/'config/battlefield_map1650.dat'
    xml = boss_only(decode(source_path.read_bytes()))
    changed = {client/'config/battlefield_map1900.dat': encode(xml),
               client/'map/mapDesc.py': descriptor((original/'map/mapDesc.py').read_bytes())}
    module = helper()
    cfg = client/'config/GameCFG.ini'
    changed[cfg] = module.register_battlefield_sizes((original/'config/GameCFG.ini').read_bytes(), {EVENT_MAP: len(xml)})
    if compile_bytecode:
        # The embedded interpreter has marshal but no stdlib py_compile.
        # Prepare its genuine 2.3 bytecode before changing any staged file.
        pyc = client/'map/mapDesc.pyc'
        magic = (original/'map/mapDesc.pyc').read_bytes()[:4]
        source = changed[client/'map/mapDesc.py'].replace(b'\r\n', b'\n').replace(b'\r', b'\n')
        source = ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in source)
        source = re.sub(r'coding[:=]\s*[-\w]+', 'coding: ascii', source)
        with tempfile.TemporaryDirectory(prefix='qqt-events-', dir=client) as directory:
            compiled = Path(directory)/'mapDesc.pyc'
            script = 'import marshal\ncode=compile(%r,"map/mapDesc.py","exec")\nns={}\nexec code in ns\n' % source
            script += 'rows=[r for r in ns["mapDesc"] if r[0]==1900]\nassert len(rows)==1 and rows[0][11]==0\n'
            script += 'open(u%s,"wb").write(%s+"\\x00"*4+marshal.dumps(code))\n' % (ascii(str(compiled)),repr(magic)[1:])
            module.run_python23(original, script)
            changed[pyc] = compiled.read_bytes()
    backup = client/'qqt-events-backup'
    for path, data in changed.items():
        path.parent.mkdir(parents=True, exist_ok=True)
        if path.exists() and path.read_bytes() == data:
            continue
        if path.exists():
            saved = backup/path.relative_to(client)
            saved.parent.mkdir(parents=True, exist_ok=True)
            if not saved.exists():
                shutil.copy2(path, saved)
        temporary = path.with_suffix(path.suffix+'.event-tmp')
        temporary.write_bytes(data)
        temporary.replace(path)
    verify(client)


def verify(client):
    import configparser
    xml = decode((client/'config/battlefield_map1900.dat').read_bytes())
    if b'NPCNum="1"' not in xml or b'NPCID="30111"' in xml or b'NPCID="30104"' not in xml:
        raise ValueError('Challenge NPC composition changed')
    cfg = configparser.ConfigParser(interpolation=None)
    cfg.read_string((client/'config/GameCFG.ini').read_bytes().decode('gbk'))
    if cfg.getint('battlefield_map1900','mapCfgSize',fallback=0) != len(xml):
        raise ValueError('Native battlefield registration is missing')
    if descriptor((client/'map/mapDesc.py').read_bytes()) != (client/'map/mapDesc.py').read_bytes():
        raise ValueError('Challenge descriptor does not match the source geometry')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--source-client',type=Path,help='Read-only resource/interpreter source for a separate incremental payload')
    parser.add_argument('--check',action='store_true')
    args = parser.parse_args()
    if args.check:
        verify(args.client_root)
    else:
        install(args.client_root,source_client=args.source_client)
    print('Verified: isolated map 1900, original 1650 unchanged, one BOSS, no minions')

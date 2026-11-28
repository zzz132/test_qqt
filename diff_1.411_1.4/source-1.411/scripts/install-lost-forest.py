"""Merge the isolated Lost Forest route into a staged client; preserve all other routes."""
import argparse
import ast
import configparser
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import zlib

ROOT = Path(__file__).resolve().parents[1]
ASSETS = ROOT / 'assets/adventure/lost-forest'
MAP_IDS = (1800, 1801, 1802, 1803, 1804)
PREVIOUS_MAP_IDS = MAP_IDS[1:]


def battlefield_size(data):
    """Return the native DAT's expanded byte count, not its disk/XML text size."""
    if len(data) < 2:
        raise ValueError('Truncated battlefield DAT')
    decoded = bytearray(data)
    decoded[-1] = data[-1] ^ data[0]
    for index in range(len(data) - 2, -1, -1):
        decoded[index] = data[index] ^ decoded[index + 1]
    expanded = zlib.decompress(decoded)
    if not expanded or len(expanded) > 1024 * 1024:
        raise ValueError('Invalid expanded battlefield size')
    return len(expanded)


def register_battlefield_sizes(config, sizes):
    """Merge native loader registrations without rewriting unrelated settings.

    CBattleFieldMgr first reads GameCFG.ini/[battlefield_mapN]/mapCfgSize.
    A missing/zero entry prevents XML loading even when the DAT can be decoded.
    """
    newline = b'\r\n' if b'\r\n' in config else b'\n'
    for map_id, size in sizes.items():
        section = ('battlefield_map%d' % map_id).encode('ascii')
        pattern = rb'(?mi)^\[' + re.escape(section) + rb'\][^\r\n]*(?:\r?\n|$)'
        matches = list(re.finditer(pattern, config))
        if len(matches) > 1:
            raise ValueError('Duplicate battlefield section: %d' % map_id)
        value = str(size).encode('ascii')
        if not matches:
            if config and not config.endswith(b'\n'):
                config += newline
            config += newline + b'[' + section + b']' + newline + b'mapCfgSize=' + value + newline
            continue
        start = matches[0].end()
        if not config[matches[0].start():start].endswith(b'\n'):
            config = config[:start] + newline + config[start:]
            start += len(newline)
        following = re.search(rb'(?m)^\[', config[start:])
        end = start + following.start() if following else len(config)
        body = config[start:end]
        keys = list(re.finditer(rb'(?mi)^([ \t]*mapCfgSize[ \t]*=[ \t]*)[^\r\n]*', body))
        if len(keys) > 1:
            raise ValueError('Duplicate battlefield size: %d' % map_id)
        if keys:
            key = keys[0]
            body = body[:key.start()] + key[1] + value + body[key.end():]
        else:
            if body and not body.endswith(b'\n'):
                body += newline
            body += b'mapCfgSize=' + value + newline
        config = config[:start] + body + config[end:]
    return config


def verify_battlefield_sizes(client):
    config = configparser.ConfigParser(interpolation=None)
    config.read_string((client/'config/GameCFG.ini').read_bytes().decode('gbk'))
    sections = {name.lower(): name for name in config.sections()}
    sizes = {}
    for map_id in MAP_IDS:
        section = sections.get('battlefield_map%d' % map_id)
        size = battlefield_size((client/'config'/('battlefield_map%d.dat' % map_id)).read_bytes())
        if section is None or config.getint(section, 'mapCfgSize', fallback=0) != size:
            raise ValueError('Missing or incorrect GameCFG battlefield size: %d (expected %d)' % (map_id, size))
        sizes[map_id] = size
    return sizes


def run_python23(client, script):
    with tempfile.TemporaryDirectory(prefix='qqt-py23-') as temporary:
        path = Path(temporary) / 'script.py'
        path.write_text(script, encoding='ascii', newline='\n')
        powershell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
        subprocess.run([str(powershell), '-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass',
                        '-File', str(ROOT/'scripts/run-python23.ps1'), '-PythonDll', str(client/'python23.dll'),
                        '-ScriptFile', str(path)], check=True)


def rows_from_text(text):
    return [ast.literal_eval(line.strip().rstrip(',')) for line in text.splitlines()
            if re.match(r'^\(\s*\d+\s*,', line)]


def install(client):
    client = client.resolve()
    battlefield_data = {map_id: (ASSETS/'config'/('battlefield_map%d.dat' % map_id)).read_bytes()
                        for map_id in MAP_IDS}
    sizes = {map_id: battlefield_size(data) for map_id, data in battlefield_data.items()}
    game_cfg_path = client/'config/GameCFG.ini'
    game_cfg = register_battlefield_sizes(game_cfg_path.read_bytes(), sizes)
    desc_path = client/'map/mapDesc.py'
    desc = desc_path.read_bytes().decode('gbk')
    additions = (ASSETS/'mapDesc.rows.gbk.txt').read_bytes().decode('gbk')
    old_rows, new_rows = rows_from_text(desc), rows_from_text(additions)
    by_id = {row[0]: row for row in old_rows}
    for row in new_rows:
        if row[0] in by_id and by_id[row[0]] != row:
            previous = list(row)
            previous[12] = 3
            if row[0] != 1801 or by_id[row[0]] != tuple(previous):
                raise ValueError('Lost Forest map ID already belongs to different data: %d' % row[0])
            # The verified four-stage release started at 1801. Prepending
            # 1800 changes only its entry flag; all unrelated rows stay intact.
            replacement = repr(tuple(row)) + ','
            desc, count = re.subn(r'^\(\s*1801\s*,[^\r\n]*', lambda _: replacement, desc, flags=re.M)
            if count != 1:
                raise ValueError('Ambiguous previous forest entry')
    missing = [line for line in additions.splitlines() if line.strip() and ast.literal_eval(line.rstrip(','))[0] not in by_id]
    if missing:
        # The original module is a single mapDesc tuple/list, no code appended.
        close = max(desc.rfind(']'), desc.rfind(')'))
        if close < 0 or desc[close+1:].strip():
            raise ValueError('Unknown mapDesc module ending')
        desc = desc[:close] + '\r\n' + '\r\n'.join(missing) + '\r\n' + desc[close:]
    ini_path = client/'config/Continue.ini'
    ini_text = ini_path.read_bytes().decode('gbk')
    ini = configparser.ConfigParser()
    ini.read_string(ini_text)
    for section in ini.sections():
        ids = [int(v) for v in ini.get(section, 'maps', fallback='').split(',') if v.strip()]
        if set(ids).intersection(MAP_IDS) and section != 'continue13':
            raise ValueError('Lost Forest map ID is already in '+section)
    if ini.has_section('continue13'):
        previous_ids = tuple(int(v) for v in ini['continue13']['maps'].split(','))
        if previous_ids == PREVIOUS_MAP_IDS:
            ini_text, count = re.subn(r'(?m)^(maps\s*=\s*)1801,\s*1802,\s*1803,\s*1804\s*$',
                                     r'\g<1>1800,1801,1802,1803,1804', ini_text)
            if count != 1:
                raise ValueError('Ambiguous previous forest route')
        elif previous_ids != MAP_IDS:
            raise ValueError('Route 13 already belongs to a different route')
    else:
        if ini.getint('public', 'continuenum') != 12:
            raise ValueError('Unknown route count; merge the new route explicitly')
        ini_text = re.sub(r'(?m)^(continuenum\s*=\s*)12\b', r'\g<1>13', ini_text, count=1)
        ini_text = ini_text.rstrip() + '\r\n\r\n' + (ASSETS/'Continue.section.ini').read_text(encoding='ascii')
    # Produce genuine Python 2.3 bytecode using the client's own interpreter.
    # ASCII escaping retains original GBK strings without a codec/site dependency.
    raw = desc.encode('gbk')
    escaped = ''.join(chr(b) if b < 128 else '\\x%02x' % b for b in raw.replace(b'\r\n', b'\n').replace(b'\r', b'\n'))
    escaped = re.sub(r'coding[:=]\s*[-\w]+', 'coding: ascii', escaped)
    pyc = client/'map/mapDesc.pyc'
    magic = pyc.read_bytes()[:4]
    with tempfile.TemporaryDirectory(prefix='qqt-lost-forest-') as temporary:
        compiled = Path(temporary)/'mapDesc.pyc'
        script = 'import marshal\nsource = %r\ncode = compile(source, "map/mapDesc.py", "exec")\n' % escaped
        script += 'ns = {}\nexec code in ns\nassert len([r for r in ns["mapDesc"] if r[0] in (1800,1801,1802,1803,1804)]) == 5\n'
        script += 'open(u%s,"wb").write(%s + "\\x00"*4 + marshal.dumps(code))\n' % (ascii(str(compiled)), repr(magic)[1:])
        run_python23(client, script)
        bytecode = compiled.read_bytes()
    updates = {desc_path: raw, pyc: bytecode, ini_path: ini_text.encode('gbk'), game_cfg_path: game_cfg}
    for folder in ('map', 'config'):
        for source in (ASSETS/folder).iterdir():
            updates[client/folder/source.name] = source.read_bytes()
    for path, data in updates.items():
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_bytes(data)
    verify_battlefield_sizes(client)
    print(json.dumps({'maps': list(MAP_IDS), 'route_id': 13, 'changed_files': len(updates),
                      'battlefield_sizes': sizes}))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', required=True, type=Path)
    install(parser.parse_args().client_root)

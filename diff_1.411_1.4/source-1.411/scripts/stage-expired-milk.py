"""Keep expired milk non-stacking using the retail timed prop prohibition.

The native CPropFactory loads config/errorPPP.ini, not propdescrip.xml.
Only ID20032 gains ForbidUseProps=20032. Its original strength, HP cost,
preparation, 60-second lifetime and mutually exclusive props remain intact.
"""
import argparse
import configparser
import hashlib
import json
import os
from pathlib import Path
import re
import tempfile
import xml.etree.ElementTree as ET
import zlib

LIMIT = 1024 * 1024
RESOURCE = 'config/errorPPP.ini'
SIZES = 'config/GameCFG.ini'
MILK = re.compile(rb'<ID20032\b[^>]*>.*?</ID20032>', re.S)


def require(ok, message):
    if not ok:
        raise ValueError(message)


def decode(data):
    require(2 <= len(data) <= LIMIT, 'Invalid native prop container size')
    compressed = bytearray(data)
    compressed[-1] = data[-1] ^ data[0]
    for i in range(len(data) - 2, -1, -1):
        compressed[i] = data[i] ^ compressed[i + 1]
    stream = zlib.decompressobj()
    xml = stream.decompress(compressed, LIMIT + 1)
    require(len(xml) <= LIMIT and stream.eof and not stream.unused_data,
            'Truncated, oversized or concatenated native prop data')
    return xml


def encode(xml):
    require(0 < len(xml) <= LIMIT, 'Invalid native prop XML size')
    compressed = zlib.compress(xml)
    data = bytearray(len(compressed))
    for i in range(len(data) - 1):
        data[i] = compressed[i] ^ compressed[i + 1]
    data[-1] = compressed[-1] ^ data[0]
    require(decode(data) == xml, 'Native prop encoding did not round trip')
    return bytes(data)


def definition(xml):
    # Decode explicitly: the stock declaration uses gb2312, which ElementTree
    # cannot decode itself on all Python builds. Do not reserialize the tree.
    root = ET.fromstring(xml.decode('gb18030'))
    require(root.tag == 'PropSet', 'Expected the retail PropSet configuration')
    matches = root.findall('ID20032')
    require(len(matches) == 1, 'Expected exactly one expired milk definition')
    prop = matches[0]
    require(prop.attrib.get('Tier') == '1', 'Unsupported expired milk tier')
    prepared = prop.findall('PrepareState')
    picked = prop.findall('PickedUpState')
    triggers = prop.findall('TriggerState')
    require(len(prepared) == len(picked) == len(triggers) == 1,
            'Unsupported expired milk state layout')
    trigger = triggers[0]
    require(prepared[0].attrib.get('PrepareTime') == '1000' and
            picked[0].attrib.get('GameMode') == '2' and
            trigger.attrib.get('AffectTime') == '60000' and
            trigger.attrib.get('RestorePlayerAttr') == '1' and
            trigger.findtext('PVEBombPower') == '1000' and
            trigger.findtext('SetCurPercentHP') == '0.3' and
            trigger.findtext('UnchainProps') == '20048,20038,20027',
            'Expired milk behavior differs from the reviewed retail contract')
    forbidden = trigger.findall('ForbidUseProps')
    require(len(forbidden) <= 1, 'Duplicate expired milk prohibition fields')
    if forbidden:
        require((forbidden[0].text or '').strip() in ('', '20032'),
                'Preserve an unknown expired milk prohibition policy')
    require(len(MILK.findall(xml)) == 1, 'Ambiguous expired milk XML boundary')
    return bool(forbidden and (forbidden[0].text or '').strip() == '20032')


def patch(xml):
    if definition(xml):
        return xml
    match = MILK.search(xml)
    block = match[0]
    forbidden = re.findall(rb'<ForbidUseProps\b[^>]*(?:/>|>.*?</ForbidUseProps>)', block, re.S)
    if forbidden:
        require(len(forbidden) == 1, 'Ambiguous expired milk prohibition')
        replacement = block.replace(forbidden[0], b'<ForbidUseProps>20032</ForbidUseProps>', 1)
    else:
        anchor = re.search(rb'([ \t]*)<UnchainProps>20048,20038,20027</UnchainProps>(\r*\n)', block)
        require(anchor is not None, 'Cannot preserve expired milk XML formatting')
        addition = anchor[1] + b'<ForbidUseProps>20032</ForbidUseProps>' + anchor[2]
        replacement = block[:anchor.end()] + addition + block[anchor.end():]
    result = xml[:match.start()] + replacement + xml[match.end():]
    require(definition(result), 'Expired milk prohibition did not validate')
    return result


def size_field(data, expected, replacement=None):
    config = configparser.ConfigParser(strict=True)
    config.read_string(data.decode('gb18030'))
    require(config.getint('prop', 'propCfgSize') == expected,
            'GameCFG.ini propCfgSize does not match decoded prop data')
    sections = list(re.finditer(rb'(?m)^\[([^\]\r\n]+)\][ \t]*\r*$', data))
    section = [i for i, row in enumerate(sections) if row[1] == b'prop']
    require(len(section) == 1, 'Ambiguous native prop size section')
    row = section[0]
    start = sections[row].end()
    end = sections[row + 1].start() if row + 1 < len(sections) else len(data)
    fields = list(re.finditer(rb'(?m)^(propCfgSize[ \t]*=[ \t]*)([0-9]+)([ \t]*\r*)$', data[start:end]))
    require(len(fields) == 1, 'Ambiguous native prop size field')
    if replacement is None:
        return data
    field = fields[0]
    at, until = start + field.start(2), start + field.end(2)
    return data[:at] + str(replacement).encode('ascii') + data[until:]


def plan(client):
    client = Path(client).resolve(strict=True)
    source = (client / RESOURCE).read_bytes()
    sizes = (client / SIZES).read_bytes()
    xml = decode(source)
    size_field(sizes, len(xml))
    modified = patch(xml)
    values = {RESOURCE: source if modified == xml else encode(modified),
              SIZES: size_field(sizes, len(xml), len(modified))}
    return client, {RESOURCE: source, SIZES: sizes}, values


def verify(client):
    client = Path(client).resolve(strict=True)
    data = (client / RESOURCE).read_bytes()
    xml = decode(data)
    require(definition(xml), 'Expired milk can still be used during its own effect')
    size_field((client / SIZES).read_bytes(), len(xml))
    return {'item_id': 20032, 'non_stacking': True, 'effect_ms': 60000,
            'prepare_ms': 1000, 'prop_xml_bytes': len(xml),
            'resource_sha256': hashlib.sha256(data).hexdigest()}


def stage(client):
    client, before, after = plan(client)
    changed = [name for name in after if before[name] != after[name]]
    pending = {}
    # Prepare both outputs before replacing either. Unknown inputs fail before
    # any write. A staging failure restores just these two owned resources.
    try:
        for name in changed:
            path = client / name
            fd, temporary = tempfile.mkstemp(prefix=path.name + '.', suffix='.tmp', dir=path.parent)
            pending[name] = Path(temporary)
            with os.fdopen(fd, 'wb') as stream:
                stream.write(after[name])
        require(all((client / name).read_bytes() == data for name, data in before.items()),
                'Native prop inputs changed during staging')
        replaced = []
        try:
            for name in changed:
                os.replace(pending[name], client / name)
                del pending[name]
                replaced.append(name)
            receipt = verify(client)
        except BaseException:
            for name in replaced:
                (client / name).write_bytes(before[name])
            raise
    finally:
        for path in pending.values():
            path.unlink(missing_ok=True)
    return dict(receipt, changed=changed)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', required=True, type=Path)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    print(json.dumps(verify(args.client_root) if args.check else stage(args.client_root),
                     ensure_ascii=False, indent=2))

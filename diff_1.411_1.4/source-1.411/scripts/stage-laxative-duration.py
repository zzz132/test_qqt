"""Set retail adventure prop 20027's active effect to three seconds.

Use the existing native prop codec. Preserve the original preparation, speed,
HP cost, exclusions and every other prop. Run on a build payload or a stopped
client; the configuration is loaded when the client starts.
"""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import re
import tempfile
import xml.etree.ElementTree as ET

spec = importlib.util.spec_from_file_location(
    'native_prop_codec', Path(__file__).with_name('stage-expired-milk.py'))
codec = importlib.util.module_from_spec(spec)
spec.loader.exec_module(codec)
RESOURCE, SIZES = codec.RESOURCE, codec.SIZES
EFFECT_MS = 3000
PROP = re.compile(rb'<ID20027\b[^>]*>.*?</ID20027>', re.S)


def definition(xml):
    root = ET.fromstring(xml.decode('gb18030'))
    codec.require(root.tag == 'PropSet', 'Expected retail native prop configuration')
    props = root.findall('ID20027')
    codec.require(len(props) == 1 and len(PROP.findall(xml)) == 1,
                  'Expected exactly one laxative prop definition')
    prop = props[0]
    codec.require(prop.attrib.get('Name') == '超强的泻药' and prop.attrib.get('Tier') == '1',
                  'Unknown laxative prop identity')
    prepared, picked, triggers = (prop.findall(n) for n in
                                  ('PrepareState', 'PickedUpState', 'TriggerState'))
    codec.require(len(prepared) == len(picked) == len(triggers) == 1,
                  'Unknown laxative state layout')
    trigger = triggers[0]
    codec.require(prepared[0].attrib.get('PrepareTime') == '1000' and
                  picked[0].attrib.get('GameMode') == '2' and
                  trigger.attrib.get('RestorePlayerAttr') == '1' and
                  trigger.findtext('SpeedDel') == '6' and
                  trigger.findtext('SetCurPercentHP') == '0.3' and
                  trigger.findtext('UnchainProps') == '20048,20038,20032',
                  'Laxative behavior differs from the reviewed retail contract')
    duration = trigger.attrib.get('AffectTime')
    codec.require(duration in ('60000', str(EFFECT_MS)), 'Unknown laxative effect duration')
    return int(duration)


def patch(xml):
    if definition(xml) == EFFECT_MS:
        return xml
    match = PROP.search(xml)
    fields = list(re.finditer(rb'(<TriggerState\b[^>]*\bAffectTime=")60000(")', match[0]))
    codec.require(len(fields) == 1, 'Ambiguous laxative effect duration field')
    field = fields[0]
    at = match.start() + field.end(1)
    result = xml[:at] + b'3000' + xml[at + len(b'60000'):]
    codec.require(definition(result) == EFFECT_MS, 'Laxative duration did not validate')
    return result


def plan(client):
    client = Path(client).resolve(strict=True)
    source, sizes = ((client / name).read_bytes() for name in (RESOURCE, SIZES))
    xml = codec.decode(source)
    codec.size_field(sizes, len(xml))
    modified = patch(xml)
    return (client, {RESOURCE: source, SIZES: sizes},
            {RESOURCE: source if modified == xml else codec.encode(modified),
             SIZES: codec.size_field(sizes, len(xml), len(modified))})


def verify(client):
    client = Path(client).resolve(strict=True)
    source = (client / RESOURCE).read_bytes()
    xml = codec.decode(source)
    codec.require(definition(xml) == EFFECT_MS, 'Laxative active effect is not three seconds')
    codec.size_field((client / SIZES).read_bytes(), len(xml))
    return dict(item_id=20027, effect_ms=EFFECT_MS, prepare_ms=1000,
                prop_xml_bytes=len(xml), resource_sha256=hashlib.sha256(source).hexdigest())


def stage(client):
    client, before, after = plan(client)
    changed = [name for name in after if before[name] != after[name]]
    pending, replaced = {}, []
    try:
        for name in changed:
            target = client / name
            fd, temporary = tempfile.mkstemp(prefix=target.name + '.', suffix='.tmp', dir=target.parent)
            pending[name] = Path(temporary)
            with os.fdopen(fd, 'wb') as stream:
                stream.write(after[name])
                stream.flush()
                os.fsync(stream.fileno())
        codec.require(all((client / name).read_bytes() == data for name, data in before.items()),
                      'Native prop configuration changed during staging')
        for name in changed:
            os.replace(pending[name], client / name)
            del pending[name]
            replaced.append(name)
        receipt = verify(client)
    except BaseException:
        for name in reversed(replaced):
            codec.require((client / name).read_bytes() == after[name],
                          'Concurrent prop edit detected; automatic restore refused')
            (client / name).write_bytes(before[name])
        raise
    finally:
        for target in pending.values():
            target.unlink(missing_ok=True)
    return dict(receipt, changed=changed)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', required=True, type=Path)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    print(json.dumps(verify(args.client_root) if args.check else stage(args.client_root),
                     ensure_ascii=False, indent=2))

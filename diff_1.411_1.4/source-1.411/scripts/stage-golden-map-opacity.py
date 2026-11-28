"""Stage map-local translucent Golden Armor decorations in a client tree."""

import argparse
import importlib.util
from pathlib import Path
import re
import struct
import zlib

from golden_map_resources import ROOT, planes


# Source ID, map-local ID, and the previous mixed version's native opacity.
DECORATIONS = ((3050, 3123, 9), (3051, 3124, 16), (3060, 3125, 9), (3061, 3126, 9))
OPACITY_PERCENT = 80
MAPS = {'town16_8.map': {217, 219}, 'town17_8.map': {218, 220}}
PROP_PATH = 'object/mapElem/mapElem.prop'
CATALOG_PATH = 'object/mapElem/mapElem.py'

spec = importlib.util.spec_from_file_location('map_opacity_archive', ROOT/'scripts/build-dot-hd-patch.py')
archive = importlib.util.module_from_spec(spec)
spec.loader.exec_module(archive)


def image_path(element):
    return f'object/mapelem/town/elem{element % 1000}_stand.img'


def property_records(data):
    version, count = struct.unpack_from('<2I', data)
    if version != 2:
        raise ValueError('Unexpected map element property version')
    records = {}
    cursor = 8
    for _ in range(count):
        element, width, height = struct.unpack_from('<I2h', data, cursor)
        end = cursor + 24 + 4 * width * height
        if element in records or width <= 0 or height <= 0 or end > len(data):
            raise ValueError('Invalid map element property record')
        records[element] = data[cursor:end]
        cursor = end
    if cursor != len(data):
        raise ValueError('Trailing map element property data')
    return records


def transparent_image(raw, prop, opacity, scale):
    offset_x, offset_y = struct.unpack_from('<2h', prop, 8)
    output = bytearray(raw)
    for frame in planes(raw):
        start = frame['offset'] + 2 * frame['pixels']
        left = frame['x'] - offset_x
        top = frame['y'] - offset_y
        for y in range(frame['height']):
            # Ease from the selected opacity above the grid cell into the
            # original bottom and shadow. Also fade tips outside the sides.
            lower = max(0, min(25, top + y - 2))
            for x in range(frame['width']):
                cell_x = left + x
                inside = max(0, min(5, cell_x + 1, 40 - cell_x))
                weight = opacity * 125 + (scale - opacity) * lower * inside
                pixel = start + y * frame['width'] + x
                output[pixel] = (raw[pixel] * weight + scale * 125 // 2) // (scale * 125)
    return bytes(output)


def element_catalog(data):
    pattern = rb'(?m)^class QQTMapElem(\d+)\(QQTMapElem\):[^\r\n]*(?:\r?\n[ \t]+[^\r\n]+)*'
    blocks = {int(match[1]): match[0] for match in re.finditer(pattern, data)}
    for old, new, _ in DECORATIONS:
        old_block = blocks[old]
        clone, count = re.subn(rb'(?m)^(\s*imageID\s*=\s*)' + str(old).encode() + rb'\b',
                               lambda match: match[1] + str(new).encode(), old_block)
        if count != 1:
            raise ValueError(f'Unexpected image reference for map element {old}')
        clone = clone.replace(f'QQTMapElem{old}('.encode(), f'QQTMapElem{new}('.encode(), 1)
        if new not in blocks:
            data += b'\n\n' + clone + b'\n'
        elif blocks[new] != clone:
            raise ValueError(f'Map element ID is already in use: {new}')
    return data


def map_replacements(client):
    catalog = (client/'map/mapDesc.py').read_bytes()
    replacements = {old: new for old, new, _ in DECORATIONS}
    aliases = set(replacements.values())
    paths = {}
    for filename, expected in MAPS.items():
        row = rb"(?m)^\s*\((\d+),[^\r\n]*'" + re.escape(filename.encode()) + rb"'"
        if {int(value) for value in re.findall(row, catalog)} != expected:
            raise ValueError(f'Unexpected map IDs for {filename}')
        path = client/'map'/filename
        raw = path.read_bytes()
        version, _, _, width, height = struct.unpack_from('<5I', raw)
        if (version, width, height) != (4, 15, 13) or len(raw) < 20 + 3*width*height*4:
            raise ValueError(f'Unexpected map grid for {filename}')
        out = bytearray(raw)
        start = 20 + width*height*4
        seen = set()
        for offset in range(start, start+width*height*4, 4):
            element, = struct.unpack_from('<i', raw, offset)
            if element in replacements:
                element = replacements[element]
                struct.pack_into('<i', out, offset, element)
            if element in aliases:
                seen.add(element)
        expected_aliases = aliases - ({3123} if filename == 'town16_8.map' else set())
        if seen != expected_aliases:
            raise ValueError(f'Unexpected Golden Armor scenery in {filename}')
        paths[path] = bytes(out)
    return paths


def atomic_write(path, data):
    temporary = path.with_suffix(path.suffix+'.golden-opacity.tmp')
    temporary.write_bytes(data)
    temporary.replace(path)


def stage(client, check=False):
    maps = map_replacements(client)
    props_path = client/PROP_PATH
    props = props_path.read_bytes()
    records = property_records(props)
    prop_additions = []
    python_path = client/CATALOG_PATH
    files_to_stage = {python_path: element_catalog(python_path.read_bytes())}

    package, entries = archive.archive(client)
    index_path = client/'data/object.idx'
    index = bytearray(index_path.read_bytes())
    offsets = {}
    cursor = 16
    for name in entries:
        length, = struct.unpack_from('<H', index, cursor)
        offsets[name] = cursor + 2 + length
        cursor = offsets[name] + 16
    added = 0
    package_tail = bytearray()

    def packed(name):
        start, expanded, compressed = entries[name]
        raw = zlib.decompress(package[start:start+compressed])
        if len(raw) != expanded:
            raise ValueError(f'Map image archive length differs: {name}')
        return raw

    for old, new, previous_opacity in DECORATIONS:
        prop = records[old]
        clone = struct.pack('<I', new) + prop[4:]
        if new not in records:
            prop_additions.append(clone)
        elif records[new] != clone:
            raise ValueError(f'Map element property ID is already in use: {new}')

        name = image_path(new)
        source = packed(image_path(old))
        image = transparent_image(source, prop, OPACITY_PERCENT, 100)
        previous = transparent_image(source, prop, previous_opacity, 32)
        loose = client/name
        if loose.is_file():
            if loose.read_bytes() not in (image, previous):
                raise ValueError(f'Unexpected loose Golden Armor image: {name}')
            files_to_stage[loose] = image
        if name in entries:
            current = packed(name)
            if current == image:
                continue
            if current != previous:
                raise ValueError(f'Unexpected indexed Golden Armor image: {name}')
        else:
            encoded_name = name.replace('/', '\\').encode('ascii')
            index += struct.pack('<H', len(encoded_name)) + encoded_name
            offsets[name] = len(index)
            index += bytes(16)
            added += 1
        compressed = zlib.compress(image)
        struct.pack_into('<4I', index, offsets[name], 0, len(package)+len(package_tail), len(image), len(compressed))
        package_tail += compressed

    files_to_stage[props_path] = props[:4] + struct.pack('<I', len(records)+len(prop_additions)) + props[8:] + b''.join(prop_additions)
    files_to_stage.update(maps)
    changes = {path: data for path, data in files_to_stage.items() if path.read_bytes() != data}
    if check and (changes or package_tail):
        raise ValueError('Map-local Golden Armor opacity is not fully staged')
    if package_tail:
        struct.pack_into('<4I', index, 0, 100, len(entries)+added, 16, len(index)-16)
        # The old index remains usable until the extended package is installed.
        atomic_write(client/'data/object.pkg', package+package_tail)
        atomic_write(index_path, index)
    # Install both catalogs before the maps can reference the new elements.
    for path, data in changes.items():
        atomic_write(path, data)
    print('Verified map-local Golden Armor opacity for maps 217–220' if check else 'Staged map-local Golden Armor opacity')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--check', action='store_true')
    args = parser.parse_args()
    stage(args.client_root.resolve(), args.check)

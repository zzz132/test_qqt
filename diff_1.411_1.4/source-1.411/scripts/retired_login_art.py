"""Retired login art, shared by staging, HD generation and release checks."""
import struct


# These keys and pixel hashes belong exclusively to the three retired images.
RETIRED = {
    'object/ui/bg/bg_logo.img': (
        '7a16dcd1a9c55af61937ff52910851ece812bafa1ed3c92819a075d037ea9500',
        'a50df2cfe41553e0abfecaf7df5a4b19ad4f8057cae967644d20ff1f86e9b608'),
    'object/ui/login/img_logo.img': (
        '2a69ca5deea5f6a04621587ba5a7595a2aa762482ebf0ffec17a023d03168445',
        'd286a7615ac3c8a3ea737a77741d244c48ff05fcf1392cb140dd06c8df1cce9f'),
    'object/ui/login/img_lago.img': (
        'e72332986073d5c48f55db0ef56d342ecbb6883c4c2eaa88961aa2d0182dbdd4',
        '52112bd9791607988b5d570e48d3013fa75bef5f1d9dc53cb3dbfb4f7b794db7'),
}
SOURCE_KEYS = {bytes.fromhex(value[0]) for value in RETIRED.values()}
PIXEL_HASHES = {bytes.fromhex(value[1]) for value in RETIRED.values()}


def is_retired(path):
    return path.replace('\\', '/').lower() in RETIRED


def replace_resource(value):
    """Retarget legacy Python constants without changing their bytecode."""
    try:
        path = value.decode('ascii')
    except UnicodeDecodeError:
        return value
    if not is_retired(path):
        return value
    name = 'background' if path.replace('\\', '/').lower().endswith('/bg_logo.img') else 'brand'
    result = 'object/ui/login/qqt_native_' + name + '.img'
    return (result.replace('/', '\\') if '\\' in path else result).encode('ascii')


def check_absent(root):
    """Reject loose, archived and HD copies, including orphan HD pixels."""
    for relative in RETIRED:
        if (root / relative).exists():
            raise ValueError('Retired login art remains: ' + relative)
    for digest in PIXEL_HASHES:
        if (root / 'res/qqt-hd/pixels' / (digest.hex() + '.bin')).exists():
            raise ValueError('Retired login HD pixels remain: ' + digest.hex())
    hd = root / 'res/qqt-hd/index.bin'
    if hd.is_file():
        data = hd.read_bytes()
        if (len(data) < 12 or data[:8] != b'QQTHDIM1' or
                len(data) != 12 + struct.unpack_from('<I', data, 8)[0] * 80):
            raise ValueError('Unknown HD index')
        if any(data[i:i+32] in SOURCE_KEYS for i in range(12, len(data), 80)):
            raise ValueError('Retired login art remains in HD index')
    archive = root / 'data/object.idx'
    if archive.is_file():
        data = archive.read_bytes()
        version, count, offset, size = struct.unpack_from('<4I', data)
        if version != 100 or offset != 16 or len(data) != offset + size:
            raise ValueError('Unknown object index')
        for _ in range(count):
            length = struct.unpack_from('<H', data, offset)[0]
            offset += 2
            name = data[offset:offset+length].decode('ascii')
            if is_retired(name):
                raise ValueError('Retired login art remains archived: ' + name)
            offset += length + 16
        if offset != len(data):
            raise ValueError('Trailing object index data')

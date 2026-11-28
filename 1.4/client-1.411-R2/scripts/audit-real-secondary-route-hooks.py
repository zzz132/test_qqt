"""Read-only preflight of the shipped client's real-secondary route hook sites."""
import argparse
import json
import struct
from pathlib import Path


def audit(path: Path) -> dict:
    data = path.read_bytes()
    pe = struct.unpack_from('<I', data, 0x3C)[0]
    if data[:2] != b'MZ' or data[pe:pe + 4] != b'PE\0\0':
        raise ValueError('Expected a PE client image')
    if struct.unpack_from('<H', data, pe + 4)[0] != 0x14C:
        raise ValueError('Expected a 32-bit x86 client')
    optional = pe + 24
    base = struct.unpack_from('<I', data, optional + 28)[0]
    if base != 0x400000:
        raise ValueError('Unexpected native client image base')
    sections = optional + struct.unpack_from('<H', data, pe + 20)[0]

    def code_at(address, size):
        rva = address - base
        for index in range(struct.unpack_from('<H', data, pe + 6)[0]):
            entry = sections + index * 40
            _, start, raw_size, raw = struct.unpack_from('<IIII', data, entry + 8)
            flags = struct.unpack_from('<I', data, entry + 36)[0]
            if start <= rva and rva + size <= start + raw_size:
                if not flags & 0x20000000:
                    raise ValueError(f'Native hook is not executable: {address:#x}')
                offset = raw + rva - start
                return data[offset:offset + size]
        raise ValueError(f'Native hook is outside a raw executable section: {address:#x}')

    hooks = []
    for call, target in ((0x5D0A54, 0x5D0B55), (0x5ABFB7, 0x5D09D6),
                         (0x5D0A5B, 0x5D13C2), (0x5D09ED, 0x5D0F2B)):
        code = code_at(call, 5)
        actual = call + 5 + struct.unpack_from('<i', code, 1)[0]
        if code[0] != 0xE8 or actual != target:
            raise ValueError(f'Unexpected route hook at {call:#x}: {code.hex()}')
        hooks.append({'call': hex(call), 'target': hex(target), 'bytes': code.hex()})
    for address in (0x5D1179, 0x5D13C2, 0x61FE7F):
        if code_at(address, 1) == b'\xCC':
            raise ValueError(f'Unexpected native helper padding: {address:#x}')
    return {'client': str(path.resolve()), 'status': 'passed', 'hooks': hooks}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client', type=Path)
    args = parser.parse_args()
    print(json.dumps(audit(args.client), ensure_ascii=False))

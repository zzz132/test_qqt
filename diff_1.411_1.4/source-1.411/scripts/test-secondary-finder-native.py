"""Execute the pinned Client finder, region preparation and output-node code.

Native C++ allocation/locking and two map-query interfaces use explicit owned
sinks. Finder search, polygon membership, direction, vector and pure CRT
routines execute actual instructions. No game process is opened or modified.
This proves ABI/node/region contracts on an owned open map, not live collision.
"""
import argparse
from collections import Counter, deque
import hashlib
import json
from pathlib import Path
import struct
import sys

PIN = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'


def run(client, crt, deps):
    sys.path.insert(0, str(deps))
    import pefile
    from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
    from unicorn.x86_const import (UC_X86_REG_EAX, UC_X86_REG_EBX, UC_X86_REG_ECX,
                                  UC_X86_REG_EDX, UC_X86_REG_ESI, UC_X86_REG_EDI,
                                  UC_X86_REG_EBP, UC_X86_REG_ESP, UC_X86_REG_EIP,
                                  UC_X86_REG_FPCW, UC_X86_REG_FPSW)
    raw = client.read_bytes()
    if hashlib.sha256(raw).hexdigest() != PIN:
        raise ValueError('Unreviewed Client.exe input')
    pe = pefile.PE(data=raw)
    crt_raw = crt.read_bytes()
    crt_pe = pefile.PE(data=crt_raw)
    assert crt_pe.FILE_HEADER.Machine == 0x14c
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    data = pe.get_memory_mapped_image()
    u.mem_map(0x400000, (len(data) + 4095) & ~4095)
    u.mem_write(0x400000, data)
    u.mem_map(0, 0x1000)  # Owned SEH head, never host process data.
    u.mem_map(0x20000000, 0x20000)
    u.mem_map(0x30000000, 0x1000000)
    u.mem_map(0x40000000, 0x10000)
    crt_data = crt_pe.get_memory_mapped_image(ImageBase=0x50000000)
    u.mem_map(0x50000000, (len(crt_data) + 4095) & ~4095)
    u.mem_write(0x50000000, crt_data)
    stack, stop = 0x20018000, 0x4000fff0
    finder, owner, vector, points = 0x30010000, 0x30020000, 0x30030000, 0x30031000
    start, target, out, empty = 0x30032000, 0x30032100, 0x30032200, 0x30032300
    allocations, freed, calls, trace = {}, set(), Counter(), deque(maxlen=16)
    heap = 0x30100000

    def put(at, fmt, *values):
        u.mem_write(at, struct.pack(fmt, *values))

    def get(at, fmt='<I'):
        return struct.unpack(fmt, u.mem_read(at, struct.calcsize(fmt)))[0]

    def ret(clean=0, result=None):
        sp = u.reg_read(UC_X86_REG_ESP)
        if result is not None:
            u.reg_write(UC_X86_REG_EAX, result & 0xffffffff)
        u.reg_write(UC_X86_REG_EIP, get(sp))
        u.reg_write(UC_X86_REG_ESP, sp + 4 + clean)

    imports = {}
    crt_exports = {export.name.decode(): export.address
                   for export in crt_pe.DIRECTORY_ENTRY_EXPORT.symbols if export.name}
    for dll in pe.DIRECTORY_ENTRY_IMPORT:
        for imp in dll.imports:
            name = imp.name.decode() if imp.name else str(imp.ordinal)
            if name in ('_EH_prolog', '_ftol', '_except_handler3', 'abs'):
                put(imp.address, '<I', 0x50000000 + crt_exports[name])
                continue
            at = 0x40000000 + len(imports) * 16
            imports[at] = name
            put(imp.address, '<I', at)

    def hook(uc, at, size, _):
        nonlocal heap
        trace.append(hex(at))
        sp = uc.reg_read(UC_X86_REG_ESP)
        if at in imports:
            name = imports[at]
            calls[name] += 1
            if name in ('??0_Lockit@std@@QAE@XZ', '??1_Lockit@std@@QAE@XZ'):
                ret(result=uc.reg_read(UC_X86_REG_ECX))
            elif name in ('??2@YAPAXI@Z', 'malloc'):
                length = get(sp + 4)
                assert 0 < length <= 65536 and heap + length < 0x31000000
                address = heap
                heap += (length + 15) & ~15
                allocations[address] = length
                ret(result=address)
            elif name in ('free', '??3@YAXPAX@Z'):
                address = get(sp + 4)
                if address:
                    assert address in allocations and address not in freed
                    freed.add(address)
                ret()
            elif name in ('memcpy', 'memmove'):
                dest, source, length = struct.unpack('<III', uc.mem_read(sp + 4, 12))
                assert length <= 65536
                uc.mem_write(dest, bytes(uc.mem_read(source, length)))
                ret(result=dest)
            elif name == 'memset':
                dest, value, length = struct.unpack('<III', uc.mem_read(sp + 4, 12))
                assert length <= 65536
                uc.mem_write(dest, bytes([value & 255]) * length)
                ret(result=dest)
            elif name == 'abs':
                ret(result=abs(get(sp + 4, '<i')))
            else:
                raise AssertionError('Unmodeled import: ' + name)
        elif at == 0x5d865c:
            # Verified thiscall matrix(row,col), RET8. Empty owned cells.
            calls['owned_static_grid_query'] += 1
            ret(8, 0)
        elif at == 0x5d3bd3:
            # Verified thiscall dynamic map(row,col), RET8 -> vector pointer.
            calls['owned_dynamic_grid_query'] += 1
            ret(8, empty)

    u.hook_add(UC_HOOK_CODE, hook)
    saved = {UC_X86_REG_EBX: 0x13579bdf, UC_X86_REG_ESI: 0x31415926,
             UC_X86_REG_EDI: 0x27182818, UC_X86_REG_EBP: 0x20002000}

    def execute(entry, args, this=finder, callee_pop=True):
        put(stack, '<' + 'I' * (len(args) + 1), stop, *args)
        for reg, value in saved.items():
            u.reg_write(reg, value)
        u.reg_write(UC_X86_REG_ECX, this)
        u.reg_write(UC_X86_REG_ESP, stack)
        u.reg_write(UC_X86_REG_FPCW, 0x37f)
        before_top = u.reg_read(UC_X86_REG_FPSW) & 0x3800
        try:
            u.emu_start(entry, stop, count=2000000)
        except Exception as error:
            raise RuntimeError((str(error), hex(u.reg_read(UC_X86_REG_EIP)), list(trace))) from error
        assert u.reg_read(UC_X86_REG_EIP) == stop, 'Instruction budget exhausted'
        expected_stack = stack + 4 + (len(args) * 4 if callee_pop else 0)
        assert u.reg_read(UC_X86_REG_ESP) == expected_stack, 'Native stack cleanup mismatch'
        assert all(u.reg_read(reg) == value for reg, value in saved.items()), 'Nonvolatile register clobber'
        assert u.reg_read(UC_X86_REG_FPCW) == 0x37f, 'x87 control word changed'
        assert u.reg_read(UC_X86_REG_FPSW) & 0x3800 == before_top, 'x87 stack depth changed'
        return u.reg_read(UC_X86_REG_EAX)

    execute(0x5f0a76, [owner])
    assert get(finder) == 0x7a374c and get(finder + 0x24) == owner
    assert get(finder + 0x18) == 0 and get(finder + 0x1c) == 0
    polygon = bytes([12, 1, 0, 23, 1, 0, 23, 11, 0, 12, 11, 0])
    u.mem_write(points, polygon)
    put(vector, '<4I', 0, points, points + len(polygon), points + len(polygon))
    cases = []

    def query(label, a, b, expected):
        u.mem_write(start, bytes([*a, 0]))
        u.mem_write(target, bytes([*b, 0]))
        u.mem_write(out, bytes(16))
        result = execute(0x5f10d3, [start, target, out])
        assert bytes(u.mem_read(start, 3)) == bytes([*a, 0])
        assert bytes(u.mem_read(target, 3)) == bytes([*b, 0])
        begin, end, capacity = struct.unpack('<III', u.mem_read(out + 4, 12))
        assert begin <= end <= capacity and end - begin <= 1600 * 3
        nodes = [list(u.mem_read(at, 3)) for at in range(begin, end, 3)] if begin else []
        cases.append(dict(label=label, source=a, target=b, result=result, nodes=nodes))
        assert bool(result) == expected, cases[-1]
        if expected:
            assert nodes[0][:2] == list(a) and nodes[-1] == [*b, 9], cases[-1]
            assert nodes[0][2] < 4 or a == b, cases[-1]
            if abs(a[0]-b[0])+abs(a[1]-b[1]) == 1:
                assert len(nodes) == 2, cases[-1]
        if begin:
            execute(0x61fe7f, [begin], callee_pop=False)

    query('empty_region_neighbor', (13, 5), (14, 5), False)
    execute(0x5f0c8a, [vector])
    prepared_begin = get(finder + 0x18)
    assert bytes(u.mem_read(prepared_begin, len(polygon))) == polygon
    for label, a, b in (
            ('neighbor_right', (13, 5), (14, 5)),
            ('neighbor_left', (14, 5), (13, 5)),
            ('neighbor_up', (13, 5), (13, 4)),
            ('neighbor_down', (13, 5), (13, 6)),
            ('long_inside_actual_region', (22, 3), (12, 11))):
        query(label, a, b, True)
    query('outside_actual_region', (23, 5), (24, 5), False)
    # Preparation copies source content, rather than retaining its pointer.
    modified = bytes([12, 1, 0, 22, 1, 0, 22, 11, 0, 12, 11, 0])
    u.mem_write(points, modified)
    query('source_edit_without_preparing_still_uses_old_copy', (22, 5), (23, 5), True)
    execute(0x5f0c8a, [vector])
    query('prepare_same_pointer_source_edit_changes_region', (22, 5), (23, 5), False)
    execute(0x5f0c4e, [])
    assert get(0x85dcf4) == 0 and len(freed) == len(allocations), 'Native finder/vector allocation ownership mismatch'
    return dict(scope=__doc__, client_sha256=PIN, cases=cases,
                crt_sha256=hashlib.sha256(crt_raw).hexdigest(),
                import_calls=dict(calls), allocated_blocks=len(allocations),
                native_freed_blocks=len(freed), raw_start_node_included=True,
                last_node_direction=9, live_game_tested=False)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--crt', type=Path, required=True)
    parser.add_argument('--deps', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    result = run(args.client, args.crt, args.deps)
    args.output.parent.mkdir(parents=True, exist_ok=True)
    with args.output.open('x', encoding='utf-8') as file:
        json.dump(result, file, ensure_ascii=False, indent=2)
    print(json.dumps(result, ensure_ascii=True))


if __name__ == '__main__':
    main()

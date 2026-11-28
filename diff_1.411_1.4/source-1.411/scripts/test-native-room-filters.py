"""Run retail room selection/request construction and local cache filtering.

COM transport, clock, index helpers and final UI bookkeeping are fixture
boundaries. This does not log in, send network packets or render a game window.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--section', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    raw = args.section.read_bytes()
    sha = hashlib.sha256(raw).hexdigest()
    assert sha == '93a4c8cd1d0725c2b702078478480fc7916cad7d1ddf776f6ea0e2c319033867'
    pe = pefile.PE(data=raw)
    base, data, stack = 0x10000000, 0x3000000, 0x2000000
    cache, output, module, api, table = data+0x10000, data+0x70000, data+0x80000, data+0x81000, data+0x82000
    stop, query, send = data+0xff000, data+0xff100, data+0xff200
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage+4095)&~4095)
    u.mem_write(base, pe.get_memory_mapped_image())
    u.mem_map(data, 0x100000)
    u.mem_map(stack, 0x100000)
    requests = []

    def put(at, value): u.mem_write(at, struct.pack('<I', value & 0xffffffff))
    def get(at): return struct.unpack('<I', u.mem_read(at, 4))[0]
    def ret(pop, value=0):
        sp = u.reg_read(UC_X86_REG_ESP)
        u.reg_write(UC_X86_REG_EIP, get(sp))
        u.reg_write(UC_X86_REG_ESP, sp+4+pop)
        u.reg_write(UC_X86_REG_EAX, value)

    def boundary(uc, address, size, _):
        sp = uc.reg_read(UC_X86_REG_ESP)
        if address == base+0x1208: ret(16)  # suppress rebuilds during selector test
        elif address == base+0x1104:
            put(get(sp+8), 0)
            put(get(sp+12), 0)
            ret(12)
        elif address == base+0x1f28:
            u.mem_write(get(sp+4), b'\xff'*32)
            ret(4)
        elif address == base+0x21fd: ret(4)
        elif address == base+0x1af0: ret(0)
        elif address == base+0x4aeb9: ret(0, 123456)  # cdecl clock
        elif address == query:
            put(get(sp+12), api)
            ret(12)
        elif address == send:
            request = bytes(u.mem_read(get(sp+8), 15))
            uin, time, operation, start, count, mode, field = struct.unpack('<IIBHHBB', request)
            requests.append(dict(operation=operation, mode=mode, field=field, start=start, count=count))
            ret(12)

    u.hook_add(UC_HOOK_CODE, boundary)

    def run(entry, arguments):
        sp = stack+0x8000
        u.mem_write(sp, struct.pack('<'+'I'*(len(arguments)+1), stop, *[x & 0xffffffff for x in arguments]))
        u.reg_write(UC_X86_REG_ESP, sp)
        u.reg_write(UC_X86_REG_ECX, cache)
        u.emu_start(base+entry, stop, count=20000)
        assert u.reg_read(UC_X86_REG_EIP) == stop
        assert u.reg_read(UC_X86_REG_ESP) == sp+4+4*len(arguments)

    put(module, table)
    put(api, table)
    put(table+0x14, query)
    put(table+0x44, send)
    put(cache+0x521c, module)
    put(cache+0x5164, 1000001)
    u.mem_write(cache+0x5144, struct.pack('<HH', 1, 400))
    modes = [1, 2, 3, 4, 5, 6, 7, 8, 13]
    for field in (0, 1, 3):
        u.mem_write(cache+0x5220, bytes([field]))
        for selected in [-1, 0]+modes:
            put(cache+0x5148, 0)
            put(cache+0x514c, 255)
            before = len(requests)
            run(0x3c880, [selected])
            assert len(requests) == before+1
            request = requests[-1]
            assert request['mode'] == max(selected, 0), (selected, request)
            assert request['operation'] == (1 if selected == -1 else 2), (selected, request)
            assert request['field'] == field and request['count'] == 8

    # Execute the real cache scanner over a mixed room list. Keep the same
    # native rule IDs and a running bun room to exercise the all-state switch.
    u.mem_write(cache+0x5146, struct.pack('<H', len(modes)))
    for index, mode in enumerate(modes):
        record = cache+4+index*0x34
        put(record, 2 if mode == 3 else 1)
        put(record+0x2c, mode)
        u.mem_write(record+0x30, b'\x00')
    cases = []
    for selected, all_states in [(0, 1), (0, 0)]+[(m, 0) for m in modes]:
        put(cache+0x514c, selected)
        put(cache+0x5148, all_states)
        run(0x3c5be, [output, 3, 0, 0])
        slots = struct.unpack('<8i', u.mem_read(output, 32))
        visible = [modes[index] for index in slots if index >= 0]
        expected = [m for m in modes if (selected == 0 or selected == m) and (all_states or m != 3)][:8]
        assert visible == expected, (selected, all_states, visible, expected)
        cases.append(dict(selected=selected, all_states=all_states, visible=visible))

    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(json.dumps(dict(status='passed', section_sha256=sha, requests=requests,
        native_cache_cases=cases, boundaries=__doc__), indent=2), encoding='utf-8')
    print('PASS: 33 retail requests, direct rule IDs 1..8/13, operation 1/2, three fields; 11 native mixed-cache cases')


if __name__ == '__main__': main()

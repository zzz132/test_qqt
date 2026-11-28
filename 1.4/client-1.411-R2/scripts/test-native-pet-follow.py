"""Run the actual pet target and distance decisions in isolated x86 memory.

The second argument is a detached mapped image written by pet_follow_test.exe,
which applies the compiled production header. Client.exe is only read; no live
game, player data or network is touched. Requires pefile and unicorn.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import (
    UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EDX,
    UC_X86_REG_EIP, UC_X86_REG_ESP, UC_X86_REG_EBP,
)

BASE, DATA, STACK, EXTERNAL = 0x400000, 0x3000000, 0x3100000, 0x3200000
PET, OWNER, OUTPUT, STOP = DATA, DATA+0x1000, DATA+0x2000, EXTERNAL+0xff0


def verify(client, patched):
    raw = client.read_bytes()
    pe = pefile.PE(data=raw)
    assert pe.OPTIONAL_HEADER.ImageBase == BASE and pe.FILE_HEADER.Machine == 0x14c
    original = pe.get_memory_mapped_image().ljust(pe.OPTIONAL_HEADER.SizeOfImage, b'\0')
    updated = patched.read_bytes()
    assert len(updated) == len(original)
    changed = [i for i, (a, b) in enumerate(zip(original, updated)) if a != b]
    assert changed and all(0x50bc4 <= i < 0x51be1 for i in changed)
    assert original[0x51120:0x51332] == updated[0x51120:0x51332], 'pet tick/teleport was changed'
    assert original[0x51d70:0x51e50] == updated[0x51d70:0x51e50], 'native speed rule was changed'
    rows = []
    for label, image in [('original', original), ('updated', updated)]:
        u = Uc(UC_ARCH_X86, UC_MODE_32)
        u.mem_map(0, 0x1000)
        u.mem_map(BASE, (len(image)+0xfff) & ~0xfff)
        u.mem_write(BASE, image)
        for addr in (DATA, STACK, EXTERNAL):
            u.mem_map(addr, 0x10000)

        def put(addr, value):
            u.mem_write(addr, struct.pack('<I', value & 0xffffffff))

        def get(addr):
            return struct.unpack('<I', u.mem_read(addr, 4))[0]

        state = {'direction': 0, 'edge': 0, 'owner_state': 4, 'events': []}

        def finish(args=0, result=0):
            sp = u.reg_read(UC_X86_REG_ESP)
            u.reg_write(UC_X86_REG_EAX, result)
            u.reg_write(UC_X86_REG_EIP, get(sp))
            u.reg_write(UC_X86_REG_ESP, sp+4+args)

        def hook(uc, addr, size, unused):
            sp = uc.reg_read(UC_X86_REG_ESP)
            if addr == STOP:
                uc.emu_stop()
            elif addr == 0x412e9a:  # Native owner's screen-relative position boundary.
                target = get(sp+4)
                put(target, 1000); put(target+4, 1000)
                finish(4, target)
            elif addr == 0x40f907:  # Owner's facing angle.
                finish(result=0)
            elif addr == 0x406a37:  # Facing -> four-direction helper (cdecl).
                finish(result=state['direction'])
            elif addr in (0x405c2c, 0x403a6c):  # Native random-generator lifetime.
                finish()
            elif addr == 0x4111da:  # Native random seed.
                finish(4)
            elif addr == 0x4078ab:  # Deterministic endpoints in native target rectangle.
                low, high = get(sp+4), get(sp+8)
                state.setdefault('ranges', []).append([low-1000, high-1000])
                finish(8, low if state['edge'] == 0 else high)
            elif addr == EXTERNAL:  # GetTickCount, isolated clock.
                finish(result=1234)
            elif addr == 0x40e967:  # Owner motion state.
                finish(result=state['owner_state'])
            elif addr in (0x40f95c, 0x412940, 0x403981, 0x410a19):
                state['events'].append(addr)
                finish()
            elif addr in (0x405da8, 0x40e03e):  # Pet history queue boundary.
                finish(4 if addr == 0x405da8 else 0)

        u.hook_add(UC_HOOK_CODE, hook)
        put(0x861f04, EXTERNAL)
        put(PET+0x1c, OWNER)
        # Execute the original constructor's distance assignment, rather than
        # substituting a Python copy of the intended 50 -> 75 constant.
        u.reg_write(UC_X86_REG_EDX, PET)
        u.emu_start(0x450bc4, 0x450bcb, count=10)
        radius = get(PET+0x28)
        assert radius == (50 if label == 'original' else 75)

        def execute(entry, args, ecx=PET):
            sp = STACK+0x8000
            put(sp, STOP)
            for i, arg in enumerate(args):
                put(sp+4+i*4, arg)
            u.reg_write(UC_X86_REG_ESP, sp)
            u.reg_write(UC_X86_REG_ECX, ecx)
            u.reg_write(UC_X86_REG_EBP, 0)
            state['events'] = []
            state['ranges'] = []
            u.emu_start(entry, STOP, timeout=1_000_000, count=5000)
            assert u.reg_read(UC_X86_REG_EIP) == STOP
            # CPet::UpdateState has two args; GetIdleTarget has one out arg.
            assert u.reg_read(UC_X86_REG_ESP) == sp+4+4*len(args)

        for direction in range(4):
            for edge in (0, 1):
                state.update(direction=direction, edge=edge)
                execute(0x451520, [OUTPUT])
                xy = [get(OUTPUT)-1000, get(OUTPUT+4)-1000]
                rows.append({'revision': label, 'direction': direction, 'edge': edge,
                             'offset': xy, 'ranges': state['ranges'][:]})

        # Stop immediately after the original square-distance comparisons,
        # before movement, sprite or random-wander implementation is called.
        decisions = [
            (0x451b11, (0x451b23, 0x451b4f), [59, 60, 61, 89, 90, 91, 99, 100, 101, 149, 150, 151]),
            (0x451b4f, (0x451b58, 0x451b8f), [99, 100, 101, 149, 150, 151]),
            (0x451b9f, (0x451ba8, 0x451bb9), [39, 40, 41, 59, 60, 61]),
            (0x451bda, (0x451bf0, 0x451be3), [19, 20, 21, 29, 30, 31]),
        ]
        for entry, ends, distances in decisions:
            for distance in distances:
                frame = STACK+0x9000
                put(frame+8, distance*distance)
                u.reg_write(UC_X86_REG_EBP, frame)
                stops = set(ends)

                def boundary(uc, addr, size, data):
                    if addr in stops:
                        uc.emu_stop()

                handle = u.hook_add(UC_HOOK_CODE, boundary)
                u.emu_start(entry, 0, timeout=1_000_000, count=30)
                u.hook_del(handle)
                reached = u.reg_read(UC_X86_REG_EIP)
                assert reached in stops
                first = reached == ends[0]
                scale = 1 if label == 'original' else 1.5
                expected = (60*scale < distance < 100*scale if entry == 0x451b11 else
                            distance > 100*scale if entry == 0x451b4f else
                            distance < 40*scale if entry == 0x451b9f else
                            distance <= 20*scale)
                assert first == expected, (label, hex(entry), distance, first, expected)
                rows.append({'revision': label, 'decision': hex(entry), 'distance': distance,
                             'first_branch': first})

    original_targets = [r for r in rows if r['revision'] == 'original' and 'offset' in r]
    updated_targets = [r for r in rows if r['revision'] == 'updated' and 'offset' in r]
    for old, new in zip(original_targets, updated_targets):
        assert new['offset'] == [int(v*1.5) for v in old['offset']], (old, new)
        assert new['ranges'] == [[int(v*1.5) for v in interval] for interval in old['ranges']]
    assert client.read_bytes() == raw
    return {'client_sha256': hashlib.sha256(raw).hexdigest(), 'checked_cases': len(rows),
            'tests': rows, 'scope': 'compiled patch plus original x86 pet target/branch code; no live process'}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client', type=Path)
    parser.add_argument('patched_image', type=Path)
    parser.add_argument('--output', type=Path)
    opts = parser.parse_args()
    result = json.dumps(verify(opts.client, opts.patched_image), ensure_ascii=False, indent=2)
    if opts.output:
        opts.output.parent.mkdir(parents=True, exist_ok=True)
        opts.output.write_text(result+'\n', encoding='utf-8')
    print(result)

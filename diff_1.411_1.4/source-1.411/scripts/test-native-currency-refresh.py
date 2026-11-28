"""Execute retail currency dispatch/callbacks in isolated x86 emulators.

No DLL initialization, live client, network or player database is used. The
TDR decode and COM/locking/logging boundaries are explicit fixtures. Native
dispatch, the empty 0x0094 callback and the 0x009B profile writes are original.
Requires pefile and unicorn. All account IDs and balances are synthetic.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import (UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_EBX,
    UC_X86_REG_ECX, UC_X86_REG_EDI, UC_X86_REG_EIP, UC_X86_REG_ESI, UC_X86_REG_ESP)

BASE, DATA, STACK, STOP = 0x10000000, 0x03000000, 0x02000000, 0x030ff000


def machine(path):
    raw = path.read_bytes()
    expected = {
        'NetCenter.dll': 'bb52a9dcc5957d9f243b279777f34cd8793b5e304bd14f48745619c20eca9d32',
        'QQTSection.dll': '69360e75a948f006e180114c390e60f846c0f52bb68949bdd71d4facccde7dc6',
    }
    assert hashlib.sha256(raw).hexdigest() == expected[path.name], 'native fixture changed: ' + str(path)
    pe = pefile.PE(data=raw)
    assert pe.OPTIONAL_HEADER.ImageBase == BASE
    image = pe.get_memory_mapped_image()
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(BASE, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
    u.mem_write(BASE, image)
    u.mem_map(DATA, 0x100000)
    u.mem_map(STACK, 0x100000)
    return u, image, hashlib.sha256(raw).hexdigest()


def put(u, address, value):
    u.mem_write(address, struct.pack('<I', value))


def get(u, address):
    return struct.unpack('<I', u.mem_read(address, 4))[0]


def ret(u, pop=0, value=0):
    sp = u.reg_read(UC_X86_REG_ESP)
    u.reg_write(UC_X86_REG_EAX, value)
    u.reg_write(UC_X86_REG_EIP, get(u, sp))
    u.reg_write(UC_X86_REG_ESP, sp + 4 + pop)


def dispatch(client):
    u, image, digest = machine(client / 'NetCenter.dll')
    # Original command switch entry for 0x94, schema NOTIFY_GAME_MONEY=0x41F.
    index = image[0x178a3b1 + 0x94 - 0x64]
    entry = struct.unpack_from('<I', image, 0x17876ae + index * 4)[0]
    assert entry == 0x1000a19a
    frame, iface, table = STACK + 0x8000, DATA, DATA + 0x1000
    put(u, iface, table)
    put(u, frame - 4, iface)
    put(u, frame - 8, iface)
    for slot in range(256):
        put(u, table + slot * 4, DATA + 0x4000 + slot * 4)
    u.reg_write(UC_X86_REG_EBP, frame)
    u.reg_write(UC_X86_REG_ESP, frame - 0x100)
    u.reg_write(UC_X86_REG_EBX, 11)
    u.reg_write(UC_X86_REG_EDI, DATA + 0x5000)
    events = []

    def hook(uc, address, size, _):
        if not DATA + 0x4000 <= address < DATA + 0x4400:
            return
        sp = uc.reg_read(UC_X86_REG_ESP)
        slot = address - DATA - 0x4000
        events.append(slot)
        if slot == 0x14:  # TDR decoder: original dispatcher chooses the schema.
            assert get(uc, sp + 8) == 0x41f
            uc.mem_write(get(uc, sp + 12), struct.pack('<HBII', 0, 0, 725, 1000001))
            ret(uc, 24)
        else:
            assert slot == 0x194
            assert bytes(uc.mem_read(get(uc, sp + 8), 11)) == struct.pack('<HBII', 0, 0, 725, 1000001)
            uc.emu_stop()

    u.hook_add(UC_HOOK_CODE, hook)
    u.emu_start(entry, 0x1001bb94, count=10000)
    assert events == [0x14, 0x194], events
    return {'netcenter_sha256': digest, 'command': '0x0094', 'schema': '0x041f', 'callback_slot': '0x194'}


def callbacks(client):
    u, image, digest = machine(client / 'QQTSection.dll')
    assert struct.unpack_from('<I', image, 0x54928 + 0x194)[0] == 0x10001d66
    assert image[0x1d66:0x1d6b] == bytes.fromhex('e9c05e0200')
    section, message, public, role, mutex = (DATA + x for x in (0, 0x20000, 0x30000, 0x40000, 0x50000))
    refreshes = []

    def hook(uc, address, size, _):
        if address == 0x10049dec:  # lock guard only, not a game-state boundary.
            guard = uc.reg_read(UC_X86_REG_ECX)
            put(uc, guard, 0)
            put(uc, guard + 4, mutex)
            ret(uc, 4, guard)
        elif address == 0x10002888:
            ret(uc, 8)  # pattern-list container
        elif address == 0x10001a37:
            ret(uc, 4, public)
        elif address == 0x1000164a:
            ret(uc, 4, role)
        elif address == 0x10001ec4:
            ret(uc)  # logger
        elif address == 0x10001816:
            refreshes.append(get(uc, section + 0x1e0))
            ret(uc)  # COM UI dispatch boundary

    u.hook_add(UC_HOOK_CODE, hook)
    put(u, section + 0x1a8, 1000001)
    balances = []
    for target in (725, 1175, 1025, 1025, 0):
        put(u, section + 0x1e0, 625)
        put(u, public + 0x34, 625)
        put(u, role + 0x38, 625)
        # Enter the real vtable thunk, including native mutex bookkeeping.
        for kind in (0, 1, 2, 3):
            u.mem_write(message, struct.pack('<HBII', 0, kind, target, 1000001))
            sp = STACK + 0xf0000
            u.mem_write(sp, struct.pack('<III', STOP, section + 0xbf30, message))
            u.reg_write(UC_X86_REG_ESP, sp)
            before_callbacks = len(refreshes)
            u.emu_start(0x10001d66, STOP, count=500)
            assert u.reg_read(UC_X86_REG_EIP) == STOP
            assert u.reg_read(UC_X86_REG_ESP) == sp + 12
            assert get(u, section + 0x1e0) == get(u, public + 0x34) == get(u, role + 0x38) == 625
            assert len(refreshes) == before_callbacks
        # Same target through the original absolute profile refresh body.
        values = [1000001, 1234, 1, 2, 3, 4, 8900, 5, target, 6, 7, 8, 9, 18000, 10]
        u.mem_write(message, struct.pack('<15I', *values) + b'\x00')
        u.reg_write(UC_X86_REG_EBP, STACK + 0x8000)
        u.reg_write(UC_X86_REG_ESP, STACK + 0x7f00)
        u.reg_write(UC_X86_REG_EDI, section)
        u.reg_write(UC_X86_REG_ESI, message)
        u.emu_start(0x10020591, 0x1002072a, count=3000)
        assert u.reg_read(UC_X86_REG_EIP) == 0x1002072a
        assert get(u, section + 0x1e0) == get(u, public + 0x34) == get(u, role + 0x38) == target
        assert get(u, section + 0x1dc) == 8900 and get(u, section + 0x1f7) == 18000
        assert refreshes[-1] == target
        balances.append(target)
    return {'section_sha256': digest, 'legacy_callback': '0x10027c2b',
            'legacy_cases_no_balance_update': 20, 'absolute_refresh_cases': balances,
            'points_and_courage_preserved': True, 'ui_callback_balances': refreshes}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    result = {'status': 'passed', 'dispatch': dispatch(args.client), 'callbacks': callbacks(args.client),
              'limitations': ['TDR decode, COM UI, profile lookup, pattern list, mutex and logger are mocked boundaries',
                              'No live player match or GPU validation; not proof of a particular reported session']}
    args.output.write_text(json.dumps(result, indent=2) + '\n', encoding='utf-8')
    print(json.dumps(result))


if __name__ == '__main__':
    main()

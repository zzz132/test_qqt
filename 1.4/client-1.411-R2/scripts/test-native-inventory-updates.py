"""Run the compiled inventory wrapper with the original retail x86 updater/getter.

Reads only the supplied client and fixture EXE. No DLL initialization, live
process, account file or network is used. Lock/equipment UI and memcpy are
boundary stubs; the production wrapper and retail inventory instructions execute.
Requires pefile/unicorn on PYTHONPATH.
"""
import argparse
import json
from pathlib import Path
import re
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

BASE, DATA, STACK, EXT = 0x10000000, 0x03000000, 0x02000000, 0x04000000
ROOT, ITEMS, OUT, GUARD, STOP = DATA+0x1000, DATA+0x20000, DATA+0x21000, DATA+0x22000, EXT+0xfff0
NOW = 1_800_000_000


def verify(client, fixture, page_vectors=None):
    section = pefile.PE(str(client/'QQTSection.dll'))
    code = section.get_memory_mapped_image()
    header = (Path(__file__).resolve().parents[1]/'native/qqt-features/inventory_updates.h').read_text('utf-8')
    def array(name):
        value = re.search(r'\b'+name+r'\[\]=\{([^}]+)\}', header).group(1)
        return bytes(int(x.strip(), 16) for x in value.split(','))
    for rva, name in ((0x2377a, 'callOriginal'), (0x2a6dc, 'limitOriginal'), (0x2a543, 'updateOriginal')):
        expected = array(name)
        assert code[rva:rva+len(expected)] == expected, name
    native = pefile.PE(str(fixture))
    fixture_base = native.OPTIONAL_HEADER.ImageBase
    entry = next(x.address+fixture_base for x in native.DIRECTORY_ENTRY_EXPORT.symbols
                 if x.name == b'InventoryFixture')
    target_entry = next(x.address+fixture_base for x in native.DIRECTORY_ENTRY_EXPORT.symbols
                        if x.name == b'InventoryHookTarget')
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    for pe, base in ((section, BASE), (native, fixture_base)):
        u.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage+4095)&~4095)
        u.mem_write(base, pe.get_memory_mapped_image())
    for address, size in ((DATA, 0x30000), (STACK, 0x10000), (EXT, 0x10000)):
        u.mem_map(address, size)
    imports = {}
    for descriptor in native.DIRECTORY_ENTRY_IMPORT:
        for symbol in descriptor.imports:
            address = EXT+0x100+len(imports)*16
            imports[address] = symbol.name.decode() if symbol.name else 'ordinal'
            u.mem_write(symbol.address, struct.pack('<I', address))
    def word(p): return struct.unpack('<I', u.mem_read(p, 4))[0]
    def put(p, value): u.mem_write(p, struct.pack('<I', value & 0xffffffff))
    def ret(value=0, pop=0):
        sp = u.reg_read(UC_X86_REG_ESP)
        u.reg_write(UC_X86_REG_EAX, value)
        u.reg_write(UC_X86_REG_EIP, word(sp))
        u.reg_write(UC_X86_REG_ESP, sp+4+pop)
    def copy():
        sp = u.reg_read(UC_X86_REG_ESP)
        dst, src, size = struct.unpack('<3I', u.mem_read(sp+4, 12))
        u.mem_write(dst, bytes(u.mem_read(src, size))); ret(dst)
    def hook(uc, address, size, context):
        if address == BASE+0x2377f: uc.emu_stop()  # Return from the real handler CALL.
        elif address == BASE+0x499ce: copy()
        elif address == BASE+0x49dec:
            guard = uc.reg_read(UC_X86_REG_ECX)
            put(guard, 0); put(guard+4, GUARD); ret(pop=4)
        elif address == BASE+0x1c9e: ret(1, 4)  # Equipment effect-cache boundary.
        elif address == STOP: uc.emu_stop()
        elif address in imports:
            name = imports[address]
            if name in ('memcpy', 'memmove'): copy()
            elif name == 'memset':
                sp = uc.reg_read(UC_X86_REG_ESP)
                dst, value, length = struct.unpack('<3I', uc.mem_read(sp+4, 12))
                uc.mem_write(dst, bytes([value & 255])*length); ret(dst)
            else: raise AssertionError('Unexpected external call: '+name)
    u.hook_add(UC_HOOK_CODE, hook)
    def item(item_id, qty=1, bought=0, period=0xffffffff):
        return struct.pack('<HIBBBBII', item_id, qty, 0, 0, 0, 0, bought, period)
    def seed(rows):
        u.mem_write(ROOT, bytes(0x10000))
        u.mem_write(ROOT+0x1fc, struct.pack('<H', len(rows)))
        if rows: u.mem_write(ROOT+0x1fe, b''.join(rows))
        put(ROOT+0x184, NOW)
        u.mem_write(ROOT+0x1fe+500*18, b'GUARD')
    def invoke(address, args, this=None, callee_pop=False):
        sp = STACK+0x8000
        u.mem_write(sp, struct.pack('<'+'I'*(1+len(args)), STOP, *args))
        u.reg_write(UC_X86_REG_ESP, sp)
        if this is not None: u.reg_write(UC_X86_REG_ECX, this)
        u.emu_start(address, STOP, count=500000)
        assert u.reg_read(UC_X86_REG_EIP) == STOP, 'did not return'
        assert u.reg_read(UC_X86_REG_ESP) == sp+4+(len(args)*4 if callee_pop else 0), 'stack imbalance'
        assert bytes(u.mem_read(ROOT+0x1fe+500*18, 5)) == b'GUARD', 'capacity overwrite'
        return u.reg_read(UC_X86_REG_EAX)
    def update(rows, fixed=True):
        if rows: u.mem_write(ITEMS, b''.join(rows))
        if fixed: return invoke(entry, [ROOT, len(rows), ITEMS, BASE+0x2a543])
        return invoke(BASE+0x2a543, [len(rows), ITEMS], ROOT, True)
    def getter(item_id):
        put(OUT, 0); put(OUT+4, 0)
        invoke(BASE+0x2a09a, [ROOT+0xbf30, item_id, OUT, OUT+4], callee_pop=True)
        return struct.unpack('<i', u.mem_read(OUT, 4))[0], word(OUT+4)
    def count(): return struct.unpack('<H', u.mem_read(ROOT+0x1fc, 2))[0]
    def stock(n): return [item(1000+i) for i in range(n)]
    results = []
    def passed(name): results.append(name)

    seed(stock(499))
    assert update([item(32010)], False) == 0 and getter(32010) == (0, 0)
    passed('retail-499-regression-reproduced')
    u.mem_write(BASE+0x2a6dc, array('limitPatched'))
    u.ctl_remove_cache(BASE+0x2a543, BASE+0x2a742)
    for n in (0, 18, 490, 498, 499):
        for reward in (32010, 32011, 32012):
            seed(stock(n))
            result = update([item(reward)])
            assert result == 1, (n, reward, result, count(), getter(reward))
            assert getter(reward) == (-1, 1) and count() == n+1
    passed('three-satan-rewards-at-five-capacity-levels')
    zeros = [item(i, 0) for i in (32011, 32012, 28084, 4055, 30123, 20043, 26010, 294, 20036)]
    for n in (18, 490, 499):
        for rows in ([item(32010)]+zeros, zeros+[item(32010)]):
            seed(stock(n)); assert update(rows) == 1
            assert getter(32010) == (-1, 1) and count() == n+1
    passed('whole-pool-empty-records-do-not-consume-slots-in-either-order')
    for size in (10, 20):
        seed(stock(500-size))
        rows = [item(32010+i) for i in range(size)]
        assert update(rows) == 1 and count() == 500
        assert update(rows) == 1 and count() == 500
        assert all(getter(32010+i) == (-1, 1) for i in range(size))
    passed('ten-draw-and-maximum-notification-batches-fill-500-with-idempotent-replay')
    seed(stock(499))
    assert update(zeros) == 1 and count() == 499
    passed('absent-zero-records-are-no-ops')
    seed(stock(499)+[item(32010)])
    assert update([item(32010, 0), item(32011)]) == 1
    assert getter(32010) == (0, 0) and getter(32011) == (-1, 1) and count() == 500
    passed('full-inventory-deletion-and-replacement-in-one-batch')
    seed(stock(500))
    before = bytes(u.mem_read(ROOT+0x1fc, 2+500*18))
    assert update([item(1000, 2), item(32010)]) == 0
    assert bytes(u.mem_read(ROOT+0x1fc, 2+500*18)) == before
    passed('true-overflow-rejects-entire-batch-without-changing-existing-stock')
    seed([item(32010, 1, NOW-86400, 2)])
    assert update([item(32010, 1, NOW, 30)]) == 1
    assert getter(32010) == (30, 1)
    assert update([item(32010, 1, NOW, 30)]) == 1 and count() == 1
    put(ROOT+0x184, NOW+30*86400-1); assert getter(32010) == (1, 1)
    put(ROOT+0x184, NOW+30*86400); assert getter(32010) == (0, 1)
    assert update([item(32010, 0)]) == 1 and getter(32010) == (0, 0)
    passed('existing-rental-start-renewal-replay-exact-expiry-and-removal')
    seed([item(32010, 1, NOW+86400, 2)])
    assert update([item(32010)]) == 1 and getter(32010) == (-1, 1)
    passed('permanent-replaces-existing-future-start-without-zero-day-result')
    seed([item(294, 20)])
    assert update([item(294, 19)]) == 1 and getter(294) == (-1, 19)
    assert update([item(294, 19)]) == 1 and getter(294) == (-1, 19)
    assert update([item(294, 0)]) == 1 and getter(294) == (0, 0)
    passed('consumable-absolute-quantity-replay-and-exhaustion')
    seed([struct.pack('<HIBBBBII', 32010, 1, 3, 4, 5, 6, NOW-86400, 2)])
    assert update([struct.pack('<HIBBBBII', 32010, 1, 0, 0, 7, 8, NOW, 30)]) == 1
    row = struct.unpack('<HIBBBBII', u.mem_read(ROOT+0x1fe, 18))
    assert row[2:6] == (3, 4, 7, 8) and getter(32010) == (30, 1)
    passed('retail-worn-status-role-and-new-effect-color-preserved')
    seed([])
    assert update([item(32010, 5), item(32010, 1)]) == 1
    assert count() == 1 and getter(32010) == (-1, 1)
    assert update([item(32010, 1, NOW, 0)]) == 1 and getter(32010) == (0, 0)
    passed('duplicate-final-record-wins-and-zero-period-removes')
    for rows in ([item(0)], [item(32010)]*21):
        seed(stock(18)); before = bytes(u.mem_read(ROOT, 0x10000))
        assert update(rows) == 0 and bytes(u.mem_read(ROOT, 0x10000)) == before
    passed('invalid-id-and-oversized-batch-rejected-without-mutation')
    # A login reload copies complete records. Check identical getter results.
    seed(stock(499)+[item(32010)])
    assert getter(32010) == (-1, 1)
    passed('full-login-image-at-500-agrees-with-incremental-permanent-term')
    seed(stock(499)); assert update([]) == 1  # Set the retail original pointer.
    target = invoke(target_entry, [])
    call = BASE+0x2377a
    u.mem_write(call, b'\xe8'+struct.pack('<i', target-call-5))
    u.mem_write(ITEMS, item(32010))
    sp = STACK+0x8000
    u.mem_write(sp, struct.pack('<2I', 1, ITEMS))
    u.reg_write(UC_X86_REG_ECX, ROOT); u.reg_write(UC_X86_REG_ESP, sp)
    u.emu_start(call, BASE+0x2377f, count=500000)
    assert u.reg_read(UC_X86_REG_EIP) == BASE+0x2377f
    assert u.reg_read(UC_X86_REG_ESP) == sp+8 and u.reg_read(UC_X86_REG_EAX) == 1
    assert getter(32010) == (-1, 1) and count() == 500
    passed('real-notification-call-site-fastcall-stack-and-500th-item')
    if page_vectors:
        vectors = json.loads(page_vectors.read_text('utf-8'))
        def packed(row):
            return struct.pack('<HIBBBBII', row['id'], row['quantity'],
                row.get('status', 0), row.get('role_id', 0), row.get('effect', 0),
                row.get('color', 0), row.get('buy_time', 0), row.get('available_period', 0))
        for vector in vectors:
            seed([packed(row) for row in vector['initial']])
            for batch in vector['batches']:
                assert update([packed(row) for row in batch]) == 1, vector['name']
                assert count() <= 500, vector['name']
            active = {}
            for i in range(count()):
                row = struct.unpack('<HIBBBBII', u.mem_read(ROOT+0x1fe+i*18, 18))
                if row[1] and row[-1]:
                    assert row[0] not in active, vector['name']
                    active[row[0]] = row
            expected = {row['id']: struct.unpack('<HIBBBBII', packed(row)) for row in vector['expected']}
            assert active == expected, vector['name']
            for item_id, row in expected.items():
                assert getter(item_id) == (-1, row[1]), vector['name']
        passed('production-page-frames-original-x86-updater-%d-flips' % len(vectors))
    return {'status': 'passed', 'cases': results}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', required=True, type=Path)
    parser.add_argument('--fixture', required=True, type=Path)
    parser.add_argument('--page-vectors', type=Path)
    args = parser.parse_args()
    print(json.dumps(verify(args.client_root, args.fixture, args.page_vectors), indent=2))

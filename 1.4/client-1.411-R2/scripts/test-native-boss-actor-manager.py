"""Execute original x86 Boss actor/ownership lookups without mocked helpers.

The wrong game-object receiver must fault against poisoned unrelated fields;
the actual manager receiver must return the fixture actor and ownership.
No game process, network or player data is opened.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UcError, UC_ARCH_X86, UC_MODE_32
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

SUPPORTED_CLIENTS = {
    '96288c8a45d4f8e95251b72e5d18e6e0eb3c1745cbb6c0a6b321b5b374467e38',
    'c2ae12930ce1c3b636c83be21aee42dee9a96ee1c42cef5efdb448cc60f9551f',
}
BASE, STACK, DATA, STOP = 0x400000, 0x2000000, 0x3000000, 0x30ff000
GAME, MANAGER, ACTOR, VECTOR = DATA, DATA + 0x1310, DATA + 0x7000, DATA + 0x8000


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    raw = args.client.read_bytes()
    digest = hashlib.sha256(raw).hexdigest()
    assert digest in SUPPORTED_CLIENTS, 'unsupported native client'
    pe = pefile.PE(data=raw)
    native_image = pe.get_memory_mapped_image()
    # The original death reward path obtains ownership through the manager.
    assert native_image[0x5f4bee-BASE:0x5f4bee-BASE+3] == bytes.fromhex('668b86')
    assert native_image[0x5f4bf5-BASE:0x5f4bf5-BASE+6] == bytes.fromhex('81c110130000')
    assert native_image[0x40a66e-BASE] == 0xe9
    assert 0x40a66e + 5 + struct.unpack_from('<i', native_image, 0x40a66f-BASE)[0] == 0x534ad0
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(BASE, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
    u.mem_write(BASE, native_image)
    u.mem_map(STACK, 0x100000)
    u.mem_map(DATA, 0x100000)

    def put(address, value):
        u.mem_write(address, struct.pack('<I', value))

    # Non-manager fields are unrelated to these vectors. Poison them so the
    # former receiver bug cannot silently pass a test with all-zero memory.
    for offset in (0x133c, 0x134c):
        put(GAME + offset, 0xf000000)
        put(GAME + offset + 4, 0xf000004)
    put(MANAGER + 0x133c, VECTOR)
    put(MANAGER + 0x1340, VECTOR + 4)
    put(MANAGER + 0x134c, VECTOR)
    put(MANAGER + 0x1350, VECTOR + 4)
    put(VECTOR, ACTOR)
    u.mem_write(ACTOR + 0x328, struct.pack('<H', 30001))
    initial = u.context_save()

    def run(entry, receiver, actor_id):
        u.context_restore(initial)
        sp = STACK + 0xff000
        u.mem_write(sp, struct.pack('<II', STOP, actor_id))
        u.reg_write(UC_X86_REG_ESP, sp)
        u.reg_write(UC_X86_REG_ECX, receiver)
        u.emu_start(entry, STOP, timeout=2_000_000, count=100_000)
        assert u.reg_read(UC_X86_REG_EIP) == STOP
        assert u.reg_read(UC_X86_REG_ESP) == sp + 8, 'callee stack imbalance'
        return u.reg_read(UC_X86_REG_EAX)

    cases = []
    for name, entry, present in [('find_actor', 0x5a287f, ACTOR), ('owns_actor', 0x534ad0, 1)]:
        mask = 0xff if name == 'owns_actor' else 0xffffffff
        actual = run(entry, MANAGER, 30001) & mask
        assert actual == present, (name, hex(actual), hex(present))
        assert run(entry, MANAGER, 30002) & mask == 0
        try:
            run(entry, GAME, 30001)
        except UcError as error:
            assert 'READ_UNMAPPED' in str(error), str(error)
            cases.append(dict(routine=name, correct_receiver='passed', wrong_receiver=str(error)))
        else:
            raise AssertionError('wrong receiver did not fault')
    report = dict(status='passed', client_sha256=digest, native_instructions_unmodified=True,
                  native_helpers_mocked=False, cases=cases,
                  limitations=['Synthetic actor vectors; no live match or crash dump reproduced'])
    args.output.write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
    print(json.dumps(report))


if __name__ == '__main__':
    main()

"""Execute the pinned native item authority to verify coin transport evidence.

Only actor/cell lookup and transport/dispatch boundaries are mocked. The
original item validation, receipt construction, permanent-loot whitelist,
and coin callback instructions execute in an isolated x86 emulator.
No client process, account, or network is opened.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

CLIENT_SHA = '96288c8a45d4f8e95251b72e5d18e6e0eb3c1745cbb6c0a6b321b5b374467e38'
BASE, STACK, DATA, STOP = 0x400000, 0x2000000, 0x3000000, 0x30ff000
GAME, LISTENER, ACTOR = DATA, DATA + 0x6000, DATA + 0x7000
CELL, VECTOR, ITEM, BODY, LAYER = (DATA + x for x in (0x8000, 0x8100, 0x8200, 0x8300, 0x9000))


class Probe:
    def __init__(self, client):
        raw = client.read_bytes()
        assert hashlib.sha256(raw).hexdigest() == CLIENT_SHA, 'unsupported client'
        pe = pefile.PE(data=raw)
        self.image = pe.get_memory_mapped_image()
        self.u = Uc(UC_ARCH_X86, UC_MODE_32)
        self.u.mem_map(BASE, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
        self.u.mem_write(BASE, self.image)
        self.u.mem_map(STACK, 0x100000)
        self.u.mem_map(DATA, 0x100000)
        self.initial = self.u.context_save()
        self.sends = []
        self.u.hook_add(UC_HOOK_CODE, self.boundary)

    def put(self, address, value):
        self.u.mem_write(address, struct.pack('<I', value))

    def get(self, address):
        return struct.unpack('<I', self.u.mem_read(address, 4))[0]

    def ret(self, args=0, value=0):
        sp = self.u.reg_read(UC_X86_REG_ESP)
        self.u.reg_write(UC_X86_REG_EAX, value)
        self.u.reg_write(UC_X86_REG_EIP, self.get(sp))
        self.u.reg_write(UC_X86_REG_ESP, sp + 4 + args)

    def boundary(self, uc, address, size, data):
        if address == 0x5a287f:  # actor lookup
            self.ret(4, ACTOR)
        elif address == 0x5d9b59:  # scene cell lookup
            self.ret(8, CELL)
        elif address == 0x5a1de1:  # singleton getter; no stack args consumed
            self.ret(value=LAYER)
        elif address == 0x5c8794:  # native listener getter
            self.ret(value=LISTENER)
        elif address in (0x5a2f4c, 0x886494):
            sp = uc.reg_read(UC_X86_REG_ESP)
            assert uc.reg_read(UC_X86_REG_ECX) == LAYER
            schema, body = self.get(sp + 4), self.get(sp + 8)
            self.sends.append(dict(transport='peer' if address == 0x5a2f4c else 'TCP',
                                   schema=schema, body_hex=bytes(uc.mem_read(body, 14)).hex()))
            self.ret(8)
        elif address == 0x5a444b:  # local permanent inventory update
            self.ret(4)
        elif address == 0x87960b:  # scene event dispatcher
            self.ret(8)

    def run(self, entry, this, args):
        self.u.context_restore(self.initial)
        sp = STACK + 0xff000
        self.u.mem_write(sp, struct.pack('<' + 'I' * (len(args) + 1), STOP, *args))
        self.u.reg_write(UC_X86_REG_ESP, sp)
        self.u.reg_write(UC_X86_REG_ECX, this)
        self.u.emu_start(entry, STOP, timeout=2_000_000, count=100_000)
        assert self.u.reg_read(UC_X86_REG_EIP) == STOP, 'native routine did not return'
        assert self.u.reg_read(UC_X86_REG_ESP) == sp + 4 + len(args) * 4, 'x86 callee stack imbalance'

    def authority(self, item_id):
        self.sends = []
        self.u.mem_write(DATA, bytes(0x10000))
        self.put(LISTENER + 4, GAME)
        self.put(GAME + 0x4b34, ACTOR)
        self.put(GAME + 0x4b40, ACTOR)
        self.put(CELL + 4, VECTOR)
        self.put(CELL + 8, VECTOR + 4)
        self.put(VECTOR, ITEM)
        self.put(ITEM + 0xc, item_id)
        self.u.mem_write(ITEM + 0x18, b'\x01')
        body = struct.pack('<HIIHH', 1, 101, item_id, 40, 80)
        self.u.mem_write(BODY, body)
        self.run(0x60546b, LISTENER, [0x0fac, BODY])
        peer = [s for s in self.sends if s['transport'] == 'peer']
        reliable = [s for s in self.sends if s['transport'] == 'TCP']
        assert len(peer) == 1 and peer[0]['schema'] == 0x0fad and peer[0]['body_hex'] == body.hex()
        assert len(reliable) == 1 and reliable[0]['body_hex'] == body.hex(), (item_id, self.sends)
        return dict(item_id=item_id, sends=self.sends)

    def coin_callback(self):
        self.u.mem_write(DATA, bytes(0x10000))
        vtable = DATA + 0xa000
        self.put(ITEM, vtable)
        self.put(vtable + 0x2c, 0x5cd0e2)
        self.put(ACTOR + 0x39c, 625)
        self.u.mem_write(ITEM + 0x18, b'\x01')
        self.run(0x5ce0eb, ITEM, [ACTOR])
        assert self.get(ACTOR + 0x39c) == 725
        assert bytes(self.u.mem_read(ITEM + 0x18, 1)) == b'\x04'
        return dict(entry='0x5ce0eb', local_match_money=725, item_state=4,
                    note='Local match counter only; no account settlement or transport in this callback')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    probe = Probe(args.client)
    hooks = []
    for site in (0x60568a, 0x6057cf):
        code = probe.image[site - BASE:site - BASE + 5]
        assert code[0] == 0xe8 and site + 5 + struct.unpack_from('<i', code, 1)[0] == 0x5a2f4c
        hooks.append(dict(call_site=hex(site), native_send='0x5a2f4c', bytes=code.hex()))
    cases = [probe.authority(item) for item in (81, 82, 83, 84, 85, 93, 94, 451)]
    report = dict(status='passed', client_sha256=CLIENT_SHA, authority='0x60546b',
                  peer_send_sites=hooks, native_cases=cases, callback=probe.coin_callback(),
                  conclusion='All seven coin IDs already queue both peer and reliable receipts; no client resend patch is required',
                  limitations=['Actor/cell lookup, transport queues and scene dispatcher mocked',
                               'Unmodified native instructions; transport functions replaced at their call boundaries',
                               'No live match, GPU, public server or account database accessed'])
    args.output.write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print(json.dumps(dict(status='passed', cases=len(cases), output=str(args.output))))


if __name__ == '__main__':
    main()

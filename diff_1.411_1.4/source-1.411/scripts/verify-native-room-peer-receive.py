"""Run the pinned QQTPPP.dll mode-1 receive path offline in bounded Unicorn.

No DLL initializer, PE entry point, OS socket, or game process is executed.
Native instructions parse/checksum/strip routes, filter the server address,
find the registered room peer, decrypt QQ-TEA, parse its ACK window and call
the gameplay sink. The sink records compact bytes instead of drawing a scene.
Requires pefile, unicorn==2.1.4. This is not public-server or UI QA.
"""
import argparse
from collections import deque
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

PPP_SHA = '62daf8340b35d30946714960cddfde3e12c51c2e5ab873667539c62e13c3005a'
CRT_SHA = 'c1be919e7de267ed2fcfbb4da52aad912cb468069b58b6a00198ff3c525373a0'
EXT, OBJ, BUF, STACK, STOP = 0x03000000, 0x03100010, 0x03200000, 0x02000000, 0x0300fff0
MAIN = 0x04000000
LOOPBACK = 0x0100007f


def checksum(data):
    total = sum(struct.unpack('<'+'H'*(len(data)//2), data[:len(data)//2*2]))
    if len(data) % 2:
        total += data[-1]
    total = (total & 65535)+(total >> 16)
    total = (total & 65535)+(total >> 16)
    return (~total) & 65535


def wrap_batch(data):
    raw = struct.pack('>HB I H I H H B H I', 24+len(data), 0, 1, 2, 1000002, 2, 0, 6, 1, 1000001)+data
    return raw[:15]+struct.pack('>H', checksum(raw))+raw[17:]


class NativeReceiver:
    def __init__(self, dll, crt, datagram, game_id, recipient=1, registered=True, server_ip=LOOPBACK):
        if hashlib.sha256(dll.read_bytes()).hexdigest() != PPP_SHA:
            raise ValueError('Unsupported QQTPPP.dll; native addresses are hash-pinned')
        if hashlib.sha256(crt.read_bytes()).hexdigest() != CRT_SHA:
            raise ValueError('Unsupported CRT; the native _EH_prolog is hash-pinned')
        self.u = Uc(UC_ARCH_X86, UC_MODE_32)
        self.u.mem_map(0, 0x1000)
        self.u.mem_write(0, struct.pack('<I', 0xffffffff))
        pe = pefile.PE(str(dll))
        crt_pe = pefile.PE(str(crt))
        for module in (pe, crt_pe):
            base = module.OPTIONAL_HEADER.ImageBase
            self.u.mem_map(base, (module.OPTIONAL_HEADER.SizeOfImage+4095) & ~4095)
            self.u.mem_write(base, module.get_memory_mapped_image())
        eh = crt_pe.OPTIONAL_HEADER.ImageBase+next(e.address for e in crt_pe.DIRECTORY_ENTRY_EXPORT.symbols if e.name == b'_EH_prolog')
        for addr, size in ((EXT, 0x10000), (OBJ-16, 0x10000), (BUF, 0x10000), (STACK, 0x100000), (MAIN, 0x100000)):
            self.u.mem_map(addr, size)
        self.imports = {}
        for entry in pe.DIRECTORY_ENTRY_IMPORT:
            for imp in entry.imports:
                name = imp.name.decode() if imp.name else f'ordinal:{imp.ordinal}'
                address = EXT+0x1000+16*len(self.imports)
                if name == '_EH_prolog':
                    address = eh
                else:
                    self.imports[address] = (entry.dll.decode().lower(), name)
                self.u.mem_write(imp.address, struct.pack('<I', address))
        self.recent = deque(maxlen=32)
        self.deliveries = []
        self.instructions = 0
        self.u.hook_add(UC_HOOK_CODE, self.hook)
        sender_uin = struct.unpack_from('>I', datagram, 9)[0]
        # Materialize the original constructors' relevant in-memory state:
        # mode-1 wrapper -> module callback -> one authenticated remote peer.
        self.put(OBJ-16, struct.pack('<4I', 0x1000d558, 2, 5, 20))
        self.put(OBJ+0x42c, struct.pack('<I', 1))
        self.put(OBJ+0x418, struct.pack('<I', server_ip))
        self.put(OBJ+0x428, struct.pack('<I', OBJ-16))
        self.put(OBJ+0x430, struct.pack('<I', 1000000+recipient))
        self.put(OBJ+0x434, struct.pack('<H', recipient))
        self.put(OBJ+0x438, struct.pack('<I', MAIN+0x20))
        self.put(MAIN+0x20, struct.pack('<I', 0x1000d214))
        self.put(MAIN+0x24, struct.pack('<I', 0x1000d1ec))
        self.put(MAIN+0xa8, struct.pack('<I', 0x1000d4f0))
        self.put(MAIN+0x50c, struct.pack('<I', sender_uin if registered else 0))
        self.put(MAIN+0xa8+0x43c, struct.pack('<I', MAIN+0x24))
        self.put(MAIN+0x25e48, bytes([game_id & 255]))
        self.put(MAIN+0xa4, struct.pack('<I', OBJ+0x1000))
        self.put(OBJ+0x1000, struct.pack('<I', OBJ+0x1100))
        self.put(OBJ+0x1100, struct.pack('<32I', *[EXT+i*16 for i in range(32)]))

    def put(self, address, data):
        self.u.mem_write(address, data)

    def words(self, address, count=1):
        return struct.unpack('<'+'I'*count, self.u.mem_read(address, count*4))

    def ret(self, result=0, pop=0):
        sp = self.u.reg_read(UC_X86_REG_ESP)
        self.u.reg_write(UC_X86_REG_EIP, self.words(sp)[0])
        self.u.reg_write(UC_X86_REG_ESP, sp+4+pop)
        self.u.reg_write(UC_X86_REG_EAX, result)

    def hook(self, uc, address, size, _):
        self.instructions += 1
        self.recent.append(f'{address:08x}')
        if address == STOP:
            uc.emu_stop()
        elif address in self.imports:
            dll, name = self.imports[address]
            sp = uc.reg_read(UC_X86_REG_ESP)
            if dll == 'msvcrt.dll' and name in ('memcpy', 'memset'):
                dest, source, count = self.words(sp+4, 3)
                if count > 0x10000:
                    raise ValueError('Native memory operation exceeds probe bounds')
                data = bytes(uc.mem_read(source, count)) if name == 'memcpy' else bytes([source & 255])*count
                uc.mem_write(dest, data)
                self.ret(dest)
            elif dll == 'wsock32.dll' and name in ('ntohs', 'htons', 'ntohl', 'htonl'):
                count = 2 if name in ('ntohs', 'htons') else 4
                value = self.words(sp+4)[0] & ((1 << (count*8))-1)
                self.ret(int.from_bytes(value.to_bytes(count, 'little'), 'big'), 4)
            elif dll == 'kernel32.dll' and name == 'GetTickCount':
                self.ret(123456)
            else:
                raise ValueError(f'Unsupported external call {dll}!{name}')
        elif EXT <= address < EXT+0x1000:
            if address != EXT+0x70:
                raise ValueError(f'Unsupported callback {address:08x}')
            args = self.words(uc.reg_read(UC_X86_REG_ESP)+4, 6)
            if args[4] > 640:
                raise ValueError('Native compact package exceeds 640-byte boundary')
            self.deliveries.append(dict(player_id=args[1], uin=args[2], compact=bytes(uc.mem_read(args[5], args[4])).hex()))
            self.ret(0, 24)

    def receive(self, datagram, source_ip=LOOPBACK):
        if not 18 <= len(datagram) <= 1024:
            raise ValueError('Datagram outside bounded native receiver input')
        self.put(BUF, datagram)
        sp = STACK+0xf0000
        self.put(sp, struct.pack('<5I', STOP, source_ip, 18000, BUF, len(datagram)))
        self.u.reg_write(UC_X86_REG_ESP, sp)
        self.u.reg_write(UC_X86_REG_ECX, OBJ)
        self.u.emu_start(0x10006c03, STOP, timeout=5000000, count=100000)
        if self.u.reg_read(UC_X86_REG_EIP) != STOP:
            raise ValueError('Native receiver exceeded instruction/time limit')


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-dir', type=Path, required=True)
    parser.add_argument('--crt', type=Path, default=Path('C:/Windows/SysWOW64/msvcrt.dll'))
    parser.add_argument('--fixtures-dir', type=Path, required=True)
    parser.add_argument('--report', type=Path, required=True)
    args = parser.parse_args()
    dll = args.client_dir/'QQTPPP.dll'
    cases = []
    for name in ('batch-fixtures.json', 'relay-fixtures.json'):
        cases.extend(json.loads((args.fixtures_dir/name).read_text(encoding='utf8')))
    competitive_fixtures = args.fixtures_dir/'competitive-relay-fixtures.json'
    if competitive_fixtures.exists():
        cases.extend(json.loads(competitive_fixtures.read_text(encoding='utf8')))
    recovery_fixtures = args.fixtures_dir/'recovery-fixtures.json'
    if recovery_fixtures.exists():
        cases.extend(json.loads(recovery_fixtures.read_text(encoding='utf8')))
    bandwidth_fixtures = args.fixtures_dir/'bandwidth-fixtures.json'
    if bandwidth_fixtures.exists():
        cases.extend(json.loads(bandwidth_fixtures.read_text(encoding='utf8')))
    results = []
    for case in cases:
        data = bytes.fromhex(case['datagram']) if 'datagram' in case else wrap_batch(bytes.fromhex(case['batch']))
        native = NativeReceiver(dll, args.crt, data, case['game_id'], case.get('recipient', 1))
        native.receive(data)
        if len(native.deliveries) != 1 or native.deliveries[0]['compact'] != case['compact']:
            raise AssertionError(f"{case['name']}: native delivery mismatch {native.deliveries}")
        results.append(dict(name=case['name'], passed=True, instructions=native.instructions))
    control = cases[0]
    data = wrap_batch(bytes.fromhex(control['batch']))
    for name, kwargs, token in (
        ('wrong_server_address', dict(server_ip=0x0200007f), control['game_id']),
        ('unregistered_room_peer', dict(registered=False), control['game_id']),
        ('wrong_match_token', {}, control['game_id']+1),
        ('bad_checksum', {}, control['game_id']),
    ):
        native = NativeReceiver(dll, args.crt, data, token, **kwargs)
        modified = bytearray(data)
        if name == 'bad_checksum':
            modified[-1] ^= 1
        native.receive(bytes(modified))
        if native.deliveries:
            raise AssertionError(f'{name}: rejected input delivered gameplay')
        results.append(dict(name=name, passed=True, instructions=native.instructions))
    report = dict(passed=True, mode='offline_native_receiver', qqtppp_sha256=PPP_SHA, crt_sha256=CRT_SHA,
                  cases=results, limitations='No TCP scene bootstrap, NAT, GPU/UI, live server, or public multiplayer verification.')
    args.report.parent.mkdir(parents=True, exist_ok=True)
    args.report.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf8')
    print(json.dumps(dict(passed=True, cases=len(results), report=str(args.report)), ensure_ascii=False))


if __name__ == '__main__':
    main()

"""Execute native key-profile save, exit and reload on an isolated x86 emulator.

QQTModules setters, serializer, record parser and getter run their real code.
The system MFC CFile constructor and CRT EH prolog also execute; file I/O,
allocation, CString paths and list containers are explicit boundary mocks.
No DLL initializer, client, account file or network is started.
Requires pefile and unicorn; inputs are read only.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP


STACK, EXTERNAL, DATA = 0x02000000, 0x03000000, 0x03100000
STOP, FILE_WRITE = EXTERNAL + 0xff0, EXTERNAL + 0x100
FILE_CTOR, EH_PROLOG = EXTERNAL + 0x3000, EXTERNAL + 0x3100
FILE_VTABLE, EMPTY_GLOBAL = EXTERNAL + 0x2000, 0x100fa250
OBJECT, NODE, RECORD = DATA, DATA + 0x200, DATA + 0x1000
KEY, VALUE, OUTPUT, LENGTH = DATA + 0x100, DATA + 0x3000, DATA + 0x4000, DATA + 0x4800
PATH, RELOAD_RECORD = DATA + 0x5000, DATA + 0x6000
FLUSH = 0x51504631


def exported_code(path, ordinal=None, name=None, size=0):
    pe = pefile.PE(str(path))
    match = [e for e in pe.DIRECTORY_ENTRY_EXPORT.symbols
             if (ordinal is not None and e.ordinal == ordinal) or (name is not None and e.name == name)]
    assert len(match) == 1
    return pe.get_memory_mapped_image()[match[0].address:match[0].address + size]


class Probe:
    def __init__(self, modules, mfc42, crt, path_low_byte):
        self.u = Uc(UC_ARCH_X86, UC_MODE_32)
        pe = pefile.PE(str(modules))
        assert pe.OPTIONAL_HEADER.ImageBase == 0x10000000
        self.u.mem_map(0, 0x1000)  # isolated FS exception chain
        self.u.mem_map(0x10000000, (pe.OPTIONAL_HEADER.SizeOfImage + 0xfff) & ~0xfff)
        self.u.mem_write(0x10000000, pe.get_memory_mapped_image())
        self.u.mem_map(EMPTY_GLOBAL & ~0xfff, 0x1000)
        self.u.mem_map(STACK, 0x100000)
        self.u.mem_map(EXTERNAL, 0x10000)
        self.u.mem_map(DATA, 0x10000)
        for entry in pe.DIRECTORY_ENTRY_IMPORT:
            for imp in entry.imports:
                self.word(imp.address, EXTERNAL + 0x900)

        # These actual constructor instructions write CString at CFile+0Ch,
        # aliasing the old serializer mode [ebp-28h]. Only its vtable pointer
        # is redirected to the file-write boundary; all field writes run.
        ctor = bytearray(exported_code(mfc42, ordinal=354, size=25))
        assert ctor[:2] == b'\xc7\x01' and ctor[-1:] == b'\xc3'
        assert b'\x89\x41\x0c' in ctor
        struct.pack_into('<I', ctor, 2, FILE_VTABLE)
        self.u.mem_write(FILE_CTOR, bytes(ctor))
        self.u.mem_write(EH_PROLOG, exported_code(crt, name=b'_EH_prolog', size=31))
        self.word(FILE_VTABLE + 0x40, FILE_WRITE)
        self.path_pointer = PATH + path_low_byte
        self.word(EMPTY_GLOBAL, self.path_pointer)
        self.u.mem_write(self.path_pointer, b'profile\\123456.tpf\0')
        self.u.mem_write(KEY, b'keyboard_layout2\0')
        self.open_ok, self.saved, self.deleted = True, b'', 0
        self.u.hook_add(UC_HOOK_CODE, self.hook)

    def words(self, address, count=1):
        return struct.unpack('<' + 'I' * count, self.u.mem_read(address, count * 4))

    def word(self, address, value):
        self.u.mem_write(address, struct.pack('<I', value))

    def string(self, address):
        return bytes(self.u.mem_read(address, 0x100)).split(b'\0', 1)[0]

    def ret(self, pop=0, value=0):
        sp = self.u.reg_read(UC_X86_REG_ESP)
        target = self.words(sp)[0]
        self.u.reg_write(UC_X86_REG_ESP, sp + 4 + pop)
        self.u.reg_write(UC_X86_REG_EAX, value)
        self.u.reg_write(UC_X86_REG_EIP, target)

    def hook(self, uc, address, size, _):
        sp, this = uc.reg_read(UC_X86_REG_ESP), uc.reg_read(UC_X86_REG_ECX)
        if address == 0x100539d0:
            uc.reg_write(UC_X86_REG_EIP, EH_PROLOG)
        elif address == 0x100536d2:
            uc.reg_write(UC_X86_REG_EIP, FILE_CTOR)
        elif address == 0x100105d4:  # CString path result
            result, uin = self.words(sp + 4, 2)
            assert uin == 123456
            self.word(result, self.path_pointer)
            self.ret(8, result)
        elif address == 0x100536cc:  # CFile::Open
            assert self.words(sp + 4)[0] == self.path_pointer
            self.word(this + 0xc, self.path_pointer)
            if self.open_ok:
                self.saved = b''
            self.ret(12, int(self.open_ok))
        elif address == FILE_WRITE:
            source, length = self.words(sp + 4, 2)
            self.saved += bytes(uc.mem_read(source, length))
            self.ret(8)
        elif address in (0x100536ba, 0x10053480):  # file/path destructors
            self.ret()
        elif address == 0x10053a90:  # CRT stack probe; no guarded OS stack
            target = self.words(sp)[0]
            uc.reg_write(UC_X86_REG_ESP, sp + 4 - uc.reg_read(UC_X86_REG_EAX))
            uc.reg_write(UC_X86_REG_EIP, target)
        elif address == 0x100539dc:  # memcpy
            dst, src, length = self.words(sp + 4, 3)
            uc.mem_write(dst, bytes(uc.mem_read(src, length)))
            self.ret(value=dst)
        elif address == 0x10053a80:  # memset
            dst, value, length = self.words(sp + 4, 3)
            uc.mem_write(dst, bytes([value & 0xff]) * length)
            self.ret(value=dst)
        elif address == 0x10053a7a:  # strlen
            self.ret(value=len(self.string(self.words(sp + 4)[0])))
        elif address == 0x10053c28:  # strcmp
            left, right = self.words(sp + 4, 2)
            self.ret(value=int(self.string(left) != self.string(right)))
        elif address == 0x10053510:  # allocation for the first saved layout
            assert self.words(sp + 4)[0] == 0x842
            self.ret(value=RECORD)
        elif address == 0x10053a62:  # strcpy
            dst, src = self.words(sp + 4, 2)
            uc.mem_write(dst, self.string(src) + b'\0')
            self.ret(value=dst)
        elif address == 0x100534e6:  # operator delete
            assert self.words(sp + 4)[0] in (RECORD, RELOAD_RECORD)
            self.deleted += 1
            self.ret()
        elif address in (0x100110c6, 0x100111ec, 0x10011312, 0x10011438):
            # List cleanup is an MFC container boundary, not record deletion.
            self.word(this + 4, 0)
            self.ret()
        elif address == 0x10010fe2:  # scoped allocation for native parser
            self.word(this, RELOAD_RECORD)
            self.ret()
        elif address == 0x10010ffb:
            assert self.words(this)[0] == 0  # parser transferred ownership
            self.ret()
        elif address == 0x100112df:  # insert parsed record into container
            assert this == OBJECT + 0x38
            self.word(OBJECT + 0x3c, NODE)
            self.word(NODE + 8, self.words(sp + 4)[0])
            self.ret(4)
        elif EXTERNAL <= address < EXTERNAL + 0x1000:
            raise AssertionError('Unexpected external call: 0x%x' % address)

    def run(self, address, arguments, popped, this=OBJECT):
        sp = STACK + 0xf0000
        self.u.mem_write(sp, struct.pack('<I', STOP) + struct.pack('<' + 'I' * len(arguments), *arguments))
        self.u.reg_write(UC_X86_REG_ESP, sp)
        self.u.reg_write(UC_X86_REG_ECX, this)
        self.u.emu_start(address, STOP, timeout=2000000, count=100000)
        assert self.u.reg_read(UC_X86_REG_EIP) == STOP
        assert self.u.reg_read(UC_X86_REG_ESP) == sp + 4 + popped
        return self.u.reg_read(UC_X86_REG_EAX)

    def initialize(self):
        self.u.mem_write(OBJECT, bytes(0x80))
        self.u.mem_write(NODE, bytes(0x10))
        self.word(OBJECT + 0x70, 123456)

    def seed(self):
        self.initialize()
        self.word(OBJECT + 0x3c, NODE)
        self.word(NODE + 8, RECORD)
        self.u.mem_write(RECORD, b'keyboard_layout2\0' + bytes(0x842 - 17))
        self.u.mem_write(RECORD + 0x40, struct.pack('<H', 26))

    def save_keys(self, keys):
        self.u.mem_write(VALUE, keys)
        self.run(0x1000f74d, [KEY, len(keys), VALUE], 12)

    def reload(self, saved):
        self.initialize()
        assert len(saved) >= 18 and saved[:2] == b'\x01\x00'
        if len(saved) > 18:
            assert saved[18] == 3
            body = saved[19:]
            self.u.mem_write(VALUE, body)
            assert self.run(0x1000fd03, [VALUE, len(body)], 8) == len(body)
        found = self.run(0x1000f9c3, [KEY, OUTPUT, LENGTH], 12)
        return bytes(self.u.mem_read(OUTPUT, self.words(LENGTH)[0])) if found else None


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--modules', type=Path, required=True)
    parser.add_argument('--mfc42', type=Path, default=Path('C:/Windows/SysWOW64/mfc42.dll'))
    parser.add_argument('--crt', type=Path, default=Path('C:/Windows/SysWOW64/msvcrt.dll'))
    parser.add_argument('--expect', choices=('legacy', 'fixed'), required=True)
    parser.add_argument('--output', type=Path)
    args = parser.parse_args()
    pe = pefile.PE(str(args.modules))
    magic = pe.get_memory_mapped_image()[0x6b600:0x6b608]
    assert magic == (b'QQTPRF01' if args.expect == 'legacy' else b'QQTPRF02')
    keys = bytes([65, 68, 87, 83, 32, 16, 17, 13, 9] + list(range(49, 65)) + [0])
    assert len(keys) == 26
    cases = []
    for low in (0, 0x40):
        probe = Probe(args.modules, args.mfc42, args.crt, low)
        probe.seed()
        probe.save_keys(keys)
        first_save = probe.saved
        cache_retained = bool(probe.words(OBJECT + 0x3c)[0])
        if args.expect == 'fixed':
            assert cache_retained and probe.deleted == 0
            assert probe.reload(first_save) == keys  # immediate persistence
            # Repeat editing and serializing after an in-process reload.
            changed = bytes([37, 39, 38, 40]) + keys[4:]
            probe.save_keys(changed)
            assert probe.deleted == 0
            probe.run(0x1000f37d, [0], 0)  # normal exit writes then releases
            assert probe.deleted == 1 and probe.words(OBJECT + 0x3c)[0] == 0
            assert probe.reload(probe.saved) == changed  # next process login
        else:
            # Low byte 00 clears records on save, so normal exit overwrites
            # the valid first write with an empty profile. Nonzero makes a
            # real destructor skip cleanup, showing both mode directions.
            probe.run(0x1000f37d, [0], 0)
            restored = probe.reload(probe.saved)
            if low == 0:
                assert not cache_retained and restored is None
            else:
                assert cache_retained and probe.deleted == 0 and restored == keys
        cases.append(dict(filename_pointer_low_byte=low, cache_retained_on_save=cache_retained,
                          saved_on_first_click=len(first_save), expected_behavior=args.expect))

    if args.expect == 'fixed':
        probe = Probe(args.modules, args.mfc42, args.crt, 0)
        probe.initialize()  # no keyboard_layout2 record in a new account
        probe.save_keys(keys)
        assert probe.deleted == 0 and probe.reload(probe.saved) == keys
        cases.append(dict(case='first_layout_record_created_and_read_after_restart'))

        probe = Probe(args.modules, args.mfc42, args.crt, 0)
        probe.seed()
        probe.open_ok = False
        probe.save_keys(keys)
        assert probe.saved == b'' and probe.deleted == 0 and probe.words(OBJECT + 0x3c)[0] == NODE
        probe.open_ok = True
        probe.save_keys(keys)
        assert probe.reload(probe.saved) == keys
        cases.append(dict(case='failed_file_open_retains_cache_then_retry_succeeds'))

    report = dict(modules_sha256=hashlib.sha256(args.modules.read_bytes()).hexdigest(),
                  mfc42_sha256=hashlib.sha256(args.mfc42.read_bytes()).hexdigest(),
                  crt_sha256=hashlib.sha256(args.crt.read_bytes()).hexdigest(),
                  patch=magic.decode('ascii'), cases=cases,
                  boundary_mocks='file I/O, allocation, paths and MFC containers; no client started')
    if args.output:
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
    print(json.dumps(dict(patch=report['patch'], passed=len(cases))))


if __name__ == '__main__':
    main()

"""Execute retail prohibition/apply/restore and prepared-use gate instructions.

Requires pefile and unicorn. No process is attached. The scene-to-player and
cooldown lookups are fixtures; the player prohibition vector, its add/remove
methods, native effect branch, and the prepared-use gate execute real x86.
This is not a gameplay acceptance test.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import struct
import sys

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument('--client-root', required=True, type=Path)
parser.add_argument('--unicorn-path', type=Path)
args = parser.parse_args()
if args.unicorn_path:
    sys.path.insert(0, str(args.unicorn_path))
import pefile
import unicorn as u
from unicorn.x86_const import *

spec = importlib.util.spec_from_file_location('milk', Path(__file__).with_name('stage-expired-milk.py'))
milk = importlib.util.module_from_spec(spec)
spec.loader.exec_module(milk)
raw = (args.client_root / 'Client.exe').read_bytes()
digest = hashlib.sha256(raw).hexdigest()
assert digest == 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68', digest
pe = pefile.PE(data=raw)
assert pe.OPTIONAL_HEADER.ImageBase == 0x400000
uc = u.Uc(u.UC_ARCH_X86, u.UC_MODE_32)
uc.mem_map(0x400000, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
uc.mem_write(0x400000, pe.get_memory_mapped_image())
uc.mem_map(0x10000000, 0x200000)
PLAYER, SCENE, GAME, RULE, PROP, PICKED, REQUEST, IDS, FRAME, LIST = [0x10010000 + i * 0x10000 for i in range(10)]
STOP, STACK = 0x10100000, 0x101ff000


def write(at, *values):
    uc.mem_write(at, struct.pack('<' + 'I' * len(values), *values))


def read(at):
    return struct.unpack('<I', uc.mem_read(at, 4))[0]


def ret(value, argument_bytes):
    sp = uc.reg_read(UC_X86_REG_ESP)
    uc.reg_write(UC_X86_REG_EAX, value)
    uc.reg_write(UC_X86_REG_EIP, read(sp))
    uc.reg_write(UC_X86_REG_ESP, sp + 4 + argument_bytes)


def fixtures(_uc, address, size, context):
    if address == 0x5dbc3e:  # CProp -> current scene player lookup only.
        ret(PLAYER, 0)
    elif address in (0x5f7e49, 0x5f7e20):  # Native cooldown table is not initialized here.
        ret(0, 0)


uc.hook_add(u.UC_HOOK_CODE, fixtures)
write(PLAYER, 0x7a1e60)
write(PLAYER + 0x744, LIST, LIST, LIST + 256)
write(PROP + 4, 20032)
write(PROP + 0x28, 123)
write(PROP + 0x54, 2)
write(PROP + 0x60, SCENE)
write(SCENE + 0x37f8, GAME)
write(GAME + 0x4ea4, RULE)
write(RULE + 8, 0xc)
write(PICKED + 4, PROP)
write(PICKED + 0xc, 0)
uc.mem_write(REQUEST, struct.pack('<HI', 17, 1000))
assert [read(0x7a1e60 + offset) for offset in (0xa4, 0xa8, 0xac)] == [0x5ab161, 0x5af3be, 0x5af41b]


def execute(start, until=STOP):
    uc.emu_start(start, until, timeout=2_000_000, count=100000)
    assert uc.reg_read(UC_X86_REG_EIP) == until, 'native execution did not reach its boundary'


def gate(item):
    write(PROP + 4, item)
    write(STACK, STOP, REQUEST)
    uc.reg_write(UC_X86_REG_ESP, STACK)
    uc.reg_write(UC_X86_REG_ECX, PICKED)
    execute(0x5f7cc5)
    assert uc.reg_read(UC_X86_REG_ESP) == STACK + 8
    return uc.reg_read(UC_X86_REG_EAX) & 255


def affect(ids, restoring=False):
    # Enter the verified native ForbidUseProps dispatch after its property
    # string has been decoded. Both iteration branches and player methods are
    # original instructions; only the XML property vector is provided here.
    for i, value in enumerate(ids):
        write(IDS + i * 4, value)
    write(FRAME - 0x20, IDS, IDS + len(ids) * 4)
    write(FRAME - 0x10, PROP)
    write(PROP + 0xb8, int(restoring))
    uc.reg_write(UC_X86_REG_EBP, FRAME)
    uc.reg_write(UC_X86_REG_ESP, STACK)
    uc.reg_write(UC_X86_REG_EDI, PLAYER)
    uc.reg_write(UC_X86_REG_ESI, 0)
    uc.reg_write(UC_X86_REG_EAX, PROP)
    execute(0x5fa7eb, 0x5fa822)
    assert uc.reg_read(UC_X86_REG_ESP) == STACK


old = milk.decode((args.client_root / milk.RESOURCE).read_bytes())
patched = milk.patch(old)
import xml.etree.ElementTree as ET
prop = ET.fromstring(patched.decode('gb18030')).find('ID20032/TriggerState')
ids = [int(value) for value in prop.findtext('ForbidUseProps').split(',')]
assert ids == [20032]
checks = []

assert gate(20032) == 1
affect([])
assert gate(20032) == 1
checks.append('empty/stock prohibition does not stop repeated milk')
affect(ids)
assert gate(20032) == 0
assert gate(20039) == 1
assert read(PLAYER + 0x748) - read(PLAYER + 0x744) == 4
checks.append('active milk rejects another milk, permits unrelated item')
affect(ids, restoring=True)
assert gate(20032) == 1
assert read(PLAYER + 0x748) == read(PLAYER + 0x744)
checks.append('native restoration re-enables milk and removes its prohibition')
affect([20039])
for _ in range(100):
    affect(ids)
    assert gate(20032) == 0 and gate(20039) == 0
    affect(ids, restoring=True)
    assert gate(20032) == 1 and gate(20039) == 0
    assert read(PLAYER + 0x748) - read(PLAYER + 0x744) == 4
affect([20039], restoring=True)
assert gate(20039) == 1
checks.append('100 apply/restore cycles preserve other prohibitions without stale milk state')
print(json.dumps({'client_sha256': digest, 'checks': checks,
                  'native_executed': True, 'scene_and_cooldown_lookups': 'fixtures',
                  'gameplay_tested': False}, ensure_ascii=False, indent=2))

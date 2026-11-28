"""Execute the knockback cave: uv run --no-project --with unicorn python scripts/test-adventure-knockback.py."""
import contextlib
import importlib.util
import io
from pathlib import Path
import struct
import tempfile
import unittest

from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import (
    UC_X86_REG_EAX, UC_X86_REG_EBX, UC_X86_REG_ESI,
    UC_X86_REG_ECX, UC_X86_REG_ESP, UC_X86_REG_EIP,
)

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location(
    'selfharm', ROOT / 'deployment/9yue15/runtime/patches/client-adventure-selfharm.py')
patch = importlib.util.module_from_spec(spec)
spec.loader.exec_module(patch)


class KnockbackTests(unittest.TestCase):
    def run_cave(self, mode=8, local=True, host=False, alive=True, rule=True):
        uc = Uc(UC_ARCH_X86, UC_MODE_32)
        uc.mem_map(0x400000, 0x230000)
        uc.mem_map(0x2000000, 0x10000)
        game, rule_address = 0x2000000, 0x2006000
        actor, other = 0x2007000, 0x2008000
        manager = game + 0x1310

        def put(address, value):
            uc.mem_write(address, struct.pack('<I', value))

        # An object header is not a game pointer. The old MOV follows this
        # unmapped value and crashes before checking the mode.
        put(game, 0xA82906C9)
        put(game + 0x4EA4, rule_address if rule else 0)
        put(rule_address + 8, mode)
        put(manager + 0x3824, actor if local else other)
        put(manager + 0x3830, actor if host else other)
        uc.mem_write(patch.CAVE_B_VA, patch.cave_b())
        uc.mem_write(patch.B_GATE_CALL, b'\xC3')
        uc.reg_write(UC_X86_REG_EBX, manager)
        uc.reg_write(UC_X86_REG_ESI, actor)
        uc.reg_write(UC_X86_REG_ESP, 0x200F000)

        def intercept(machine, address, size, data):
            if address == patch.B_GATE_CALL:
                self.assertEqual(machine.reg_read(UC_X86_REG_ECX), actor)
                machine.reg_write(UC_X86_REG_EAX, int(alive))
            elif address in (patch.B_CONT, patch.B_EXIT):
                machine.emu_stop()

        uc.hook_add(UC_HOOK_CODE, intercept)
        uc.emu_start(patch.CAVE_B_VA, 0, count=100)
        self.assertEqual(uc.reg_read(UC_X86_REG_EBX), manager)
        self.assertEqual(uc.reg_read(UC_X86_REG_ESI), actor)
        self.assertEqual(uc.reg_read(UC_X86_REG_ESP), 0x200F000)
        return uc.reg_read(UC_X86_REG_EIP)

    def test_competitive_modes_continue_native_processing(self):
        for mode in (1, 2, 3, 6, 7, 8, 13):
            with self.subTest(mode=mode):
                self.assertEqual(self.run_cave(mode=mode), patch.B_CONT)

    def test_only_adventure_local_auxiliary_skips_knockback(self):
        self.assertEqual(self.run_cave(mode=12), patch.B_EXIT)
        self.assertEqual(self.run_cave(mode=12, host=True), patch.B_CONT)
        self.assertEqual(self.run_cave(mode=12, local=False), patch.B_CONT)

    def test_missing_rule_continues_native_processing(self):
        self.assertEqual(self.run_cave(rule=False), patch.B_CONT)

    def test_dead_actor_retains_original_exit(self):
        self.assertEqual(self.run_cave(alive=False), patch.B_EXIT)

    def test_legacy_upgrade_and_idempotence(self):
        data = bytearray((ROOT / 'build-assets/client-no-tp/Client.exe').read_bytes())
        for site, length, cave, body in (
            (patch.A_PATCH_VA, patch.A_LEN, patch.CAVE_VA, patch.cave_a()),
            (patch.B_PATCH_VA, patch.B_LEN, patch.CAVE_B_VA, patch.cave_b()),
            (patch.C_PATCH_VA, patch.C_LEN, patch.CAVE_C_VA, patch.cave_c()),
        ):
            offset = site - patch.IMAGE_BASE
            data[offset:offset + length] = patch.jmp32(site, cave) + b'\x90' * (length - 5)
            offset = cave - patch.IMAGE_BASE
            data[offset:offset + len(body)] = body
        old_b = bytes.fromhex(
            '8bcee848aaf8ff84c00f8471c8fdff8b83f0ecffff8b80a44e00008b4008'
            '83f80c75153bb324380000750d3bb3303800007405e948c8fdffe90dc6fdff')
        offset = patch.CAVE_B_VA - patch.IMAGE_BASE
        data[offset:offset + len(patch.cave_b())] = old_b + b'\xCC' * (len(patch.cave_b()) - len(old_b))
        self.assertFalse(patch.has_current_caves(data))
        with tempfile.TemporaryDirectory() as folder, contextlib.redirect_stdout(io.StringIO()):
            client = Path(folder) / 'Client.exe'
            client.write_bytes(data)
            patch.cmd_apply(str(client), create_backup=False)
            fixed = client.read_bytes()
            self.assertTrue(patch.has_current_caves(fixed))
            self.assertEqual(fixed[:offset], data[:offset])
            self.assertEqual(fixed[offset + len(patch.cave_b()):], data[offset + len(patch.cave_b()):])
            patch.cmd_apply(str(client), create_backup=False)
            self.assertEqual(client.read_bytes(), fixed)
        self.assertLessEqual(len(patch.cave_b()), patch.CAVE_C_VA - patch.CAVE_B_VA)


if __name__ == '__main__':
    unittest.main()

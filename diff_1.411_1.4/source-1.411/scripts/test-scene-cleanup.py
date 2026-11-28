"""Run with: uv run --no-project --with unicorn python scripts/test-scene-cleanup.py"""
import importlib.util
from pathlib import Path
import struct
import unittest

from unicorn import Uc, UcError, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EBP, UC_X86_REG_ESP, UC_X86_REG_ESI, UC_X86_REG_EDI, UC_X86_REG_EIP

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('cleanup', ROOT / 'deployment/9yue15/runtime/patches/client-scene-cleanup.py')
patch = importlib.util.module_from_spec(spec)
spec.loader.exec_module(patch)


class SceneCleanupTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.original = (ROOT / 'build-assets/client-no-tp/Client.exe').read_bytes()
        cls.fixed = patch.patched_image(cls.original)

    def execute_cleanup(self, data, initialized):
        uc = Uc(UC_ARCH_X86, UC_MODE_32)
        uc.mem_map(0x400000, 0x1000000)
        uc.mem_map(0x2000000, 0x10000)
        uc.mem_map(0x3000000, 0x10000)
        _, _, _, sections = patch.layout(data)
        for _, rva, _, raw, size, _ in sections:
            uc.mem_write(patch.IMAGE_BASE + rva, data[raw:raw + size])
        obj, ebp, esp = 0x2000000, 0x300F000, 0x300EF00
        def put(address, value):
            uc.mem_write(address, struct.pack('<I', value))
        put(obj + 4, 2 if initialized else 15)
        put(obj + 0x18, 2 if initialized else 13)
        expected_frees = []
        if initialized:
            for member, table in ((0x2C, obj + 0x1000), (0x30, obj + 0x1100)):
                put(obj + member, table)
                for index in range(2):
                    row = obj + 0x2000 + member * 0x100 + index * 0x100
                    put(table + 4 * index, row)
                    expected_frees.append(row)
                expected_frees.append(table)
        else:
            expected_frees = [0, 0]
        # The dimension helper retains the stored values and removes two args.
        uc.mem_write(0x5BDBC4, bytes.fromhex('c20800'))
        uc.mem_write(0x61FE7F, b'\xc3')
        uc.reg_write(UC_X86_REG_ESI, obj)
        uc.reg_write(UC_X86_REG_EDI, 0xDEADBEEF)
        uc.reg_write(UC_X86_REG_EBP, ebp)
        uc.reg_write(UC_X86_REG_ESP, esp)
        frees = []
        def intercept(machine, address, size, user_data):
            if address == 0x61FE7F:
                stack = machine.reg_read(UC_X86_REG_ESP)
                frees.append(struct.unpack('<I', machine.mem_read(stack + 4, 4))[0])
            elif address == 0x5D80B0:
                machine.emu_stop()
        uc.hook_add(UC_HOOK_CODE, intercept)
        try:
            uc.emu_start(0x5D7FA0, 0, count=10000)
        except UcError:
            self.assertEqual(uc.reg_read(UC_X86_REG_EIP), 0x5D85BE)
            raise
        self.assertEqual(uc.reg_read(UC_X86_REG_ESP), esp)
        self.assertEqual(uc.reg_read(UC_X86_REG_EDI), obj + 0x18)
        self.assertEqual(bytes(uc.mem_read(obj + 0x2C, 8)), b'\0' * 8)
        self.assertCountEqual(frees, expected_frees)
        return frees

    def test_original_reproduces_reported_null_read(self):
        with self.assertRaises(UcError):
            self.execute_cleanup(self.original, False)

    def test_uninitialized_grid_is_safe(self):
        self.execute_cleanup(self.fixed, False)

    def test_initialized_grid_still_frees_every_row_and_table(self):
        self.assertEqual(self.execute_cleanup(self.original, True), self.execute_cleanup(self.fixed, True))

    def test_idempotence_and_tamper_detection(self):
        self.assertEqual(patch.patched_image(self.fixed), self.fixed)
        damaged = bytearray(self.fixed)
        _, _, _, sections = patch.layout(damaged)
        owned = next(section for section in sections if section[0] == patch.SECTION_NAME)
        damaged[owned[3]] ^= 1
        with self.assertRaises(ValueError):
            patch.patched_image(damaged)
        damaged = bytearray(self.original)
        damaged[patch.offset(sections, patch.HOOK_VA, 5)] ^= 1
        with self.assertRaises(ValueError):
            patch.patched_image(damaged)


if __name__ == '__main__':
    unittest.main()

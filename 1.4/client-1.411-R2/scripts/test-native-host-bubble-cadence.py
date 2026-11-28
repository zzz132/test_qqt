"""Offline x86 test of the pinned retail host bubble action.

Real instruction bodies: input Poll 0x5A4C52, task constructor 0x610B63,
and bubble action 0x610BA0 through the calls to factory and FA3 send.
The scheduler wrapper 0x5F43B1 is NOT executed: the action is invoked directly
after each simulated Poll. The factory, placement, send, UI, actor properties,
CRT helpers and exception setup/teardown have explicit substitutes below.

This tests call timing under an artificial clock and available/empty-cell
conditions, not real bubble objects, physical input or total visible latency.
It only reads the supplied Client.exe; it never starts or attaches a process.
Requires pefile and unicorn (validated with unicorn 2.1.4).
"""
from pathlib import Path
import argparse
import hashlib
import json
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import (
    UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EDX, UC_X86_REG_ESP,
    UC_X86_REG_EIP, UC_X86_REG_EFLAGS, UC_X86_REG_EDI)

PIN = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'

BASE = 0x400000
LAYER = 0x20000000          # 0x200000 bytes: layer singleton + game + scene
GAME = LAYER + 0x100000
MANAGER = LAYER + 0x5C8     # layer+0x5C8, the in-game input manager
TASK = 0x20308000
ACTOR = 0x20405000
STATS = 0x20406000
RULE = 0x20404000
UI = 0x20407000
CELL = 0x20402000
BUBBLE = 0x20403000
MGR = 0x2040A000
STUBS = 0x20400000
VT_STATS = 0x20401000
VT_ACTOR = 0x20401800
VT_RULE = 0x20402800
VT_UI = 0x20403800
FTOL = 0x20404800
EH_PROLOG = 0x20404900
STACK = 0x21000000
STACK_TOP = STACK + 0x8000
STOP = 0x2100F000

KEYS = {'left': 0xCB, 'right': 0xCD, 'up': 0xC8, 'down': 0xD0, 'space': 0x39, 'q': 0x10}
ORDER = ('left', 'right', 'up', 'down')
DEVICE = 0x2040B000
DIVTABLE = 0x2040C000
GETSTATE = 0x2040D000
ACQUIRE = 0x2040E000
ASYNC = 0x2040F000


def stub_bytes(value=0, pop=0):
    out = bytearray(b'\xb8' + struct.pack('<I', value))
    out += bytes([0xC2, pop & 0xFF, pop >> 8]) if pop else b'\xC3'
    return bytes(out)


class Fixture:
    def __init__(self, client):
        raw = client.read_bytes()
        assert hashlib.sha256(raw).hexdigest() == PIN, 'Client.exe does not match the audited retail hash'
        pe = pefile.PE(data=raw)
        self.uc = Uc(UC_ARCH_X86, UC_MODE_32)
        size = (pe.OPTIONAL_HEADER.SizeOfImage + 0xFFF) & ~0xFFF
        self.uc.mem_map(BASE, size)
        self.uc.mem_write(BASE, pe.get_memory_mapped_image())
        self.uc.mem_map(LAYER, 0x200000)
        self.uc.mem_map(0x20300000, 0x20000)
        self.uc.mem_map(0x20400000, 0x20000)
        self.uc.mem_map(STACK, 0x10000)
        self.snapshot = bytes(256)
        self.clock = 0
        self.frame = -1
        self.edge_frame = None
        self.factory_frame = None
        self.send_frame = None
        self.factory_times = []
        self.send_times = []
        self._build_objects()
        self.uc.hook_add(UC_HOOK_CODE, self.hook)

    # ---------- low level ----------
    def w32(self, address, value):
        self.uc.mem_write(address, struct.pack('<I', value))

    def w16(self, address, value):
        self.uc.mem_write(address, struct.pack('<H', value))

    def wf(self, address, value):
        self.uc.mem_write(address, struct.pack('<f', value))

    def r32(self, address):
        return struct.unpack('<I', self.uc.mem_read(address, 4))[0]

    def ret(self, pop=0, value=None):
        if value is not None:
            self.uc.reg_write(UC_X86_REG_EAX, value & 0xFFFFFFFF)
        esp = self.uc.reg_read(UC_X86_REG_ESP)
        target = self.r32(esp)
        self.uc.reg_write(UC_X86_REG_ESP, esp + 4 + pop)
        self.uc.reg_write(UC_X86_REG_EIP, target)

    # ---------- objects ----------
    def _build_objects(self):
        uc = self.uc
        # stub page: [value, pop] functions
        self.stubs = {}
        address = STUBS
        for name, value, pop in (
                ('stats20', 8, 0), ('stats24', 0, 0),
                ('actor2c', 8, 0), ('actor1c', 1, 4), ('actor6c', 0, 0),
                ('ruleC', 1, 0), ('ui44', 0, 4), ('sprintf', 0, 0)):
            code = stub_bytes(value, pop)
            uc.mem_write(address, code)
            self.stubs[name] = address
            address += 0x40
        # vtables
        self.w32(VT_STATS + 0x20, self.stubs['stats20'])
        self.w32(VT_STATS + 0x24, self.stubs['stats24'])
        self.w32(VT_ACTOR + 0x1C, self.stubs['actor1c'])
        self.w32(VT_ACTOR + 0x2C, self.stubs['actor2c'])
        self.w32(VT_ACTOR + 0x6C, self.stubs['actor6c'])
        self.w32(VT_RULE + 0xC, self.stubs['ruleC'])
        self.w32(VT_UI + 0x44, self.stubs['ui44'])
        # _ftol replacement: sub esp,4; fistp dword [esp]; pop eax; ret
        uc.mem_write(FTOL, bytes.fromhex('83ec04 db1c24 58 c3'))
        self.w32(0x862198, FTOL)          # _ftol IAT slot -> local ftol stub
        self.w32(0x86219C, self.stubs['sprintf'])  # sprintf IAT slot -> stub
        uc.mem_write(EH_PROLOG, bytes.fromhex('58 55 8b ec 50 c3'))
        self.w32(0x862274, EH_PROLOG)     # _EH_prolog -> push ebp/mov ebp,esp/ret
        # layer: mode 1, game pointer, input manager at +0x5C8
        self.w32(LAYER + 0x56EE0, 1)
        self.w32(LAYER + 0x7D4, GAME)
        self.w32(LAYER + 0x56F04, 0)      # not practice
        # game: elapsed, clock, local actor, rule, scene embedded at +0x1310
        self.w32(GAME + 8, 1)
        self.w32(GAME + 4, 0)
        self.w32(GAME + 0x4B48, 0)
        self.w32(GAME + 0x4B38, ACTOR)
        self.w32(GAME + 0x4B34, ACTOR)
        self.w32(GAME + 0x4EA4, RULE)
        self.w32(GAME + 0x10, 1)
        # rule: mode 1, vtable
        self.w32(RULE, VT_RULE)
        self.w32(RULE + 8, 1)
        self.w32(RULE + 4, GAME)
        # actor
        self.w32(ACTOR, VT_ACTOR)
        self.w16(ACTOR + 0x328, 1)
        self.wf(ACTOR + 0x338, 220.0)
        self.wf(ACTOR + 0x33C, 180.0)
        self.wf(ACTOR + 0x3A8, 220.0)
        self.wf(ACTOR + 0x3AC, 180.0)
        self.w32(ACTOR + 0x400, STATS)
        self.w32(ACTOR + 0x3EC, 0)
        self.w32(STATS, VT_STATS)
        self.w32(STATS + 0x270, 0xF20C7FFF)
        self.w32(STATS + 0x274, 0)
        self.w32(STATS + 0x278, 0)
        # fake bubble cell: empty list
        self.w32(CELL + 4, 0)
        self.w32(CELL + 8, 0)
        # fake resource manager / bubble object
        self.w32(MGR + 0, 0)
        # controller at GAME+0x4EC0, type-1 vector at +8 -> task at +0xC
        controller = GAME + 0x4EC0
        self.w32(controller + 4, GAME)
        # construct the real task object (0x610B63 __thiscall)
        self.w32(TASK, 0)
        self.uc.reg_write(UC_X86_REG_ECX, TASK)
        self.uc.reg_write(UC_X86_REG_ESP, STACK_TOP)
        self.w32(STACK_TOP, STOP)
        self.uc.emu_start(0x610B63, STOP, count=200)
        assert self.uc.reg_read(UC_X86_REG_ESP) == STACK_TOP + 4
        assert self.r32(TASK) == 0x7A4658, hex(self.r32(TASK))
        self.w32(TASK + 4, GAME)
        self.w32(0x20300000, TASK)          # vector storage: one task pointer
        self.w32(controller + 0xC, 0x20300000)   # begin
        self.w32(controller + 0x10, 0x20300004)  # end
        self.w32(controller + 0x1C, 0); self.w32(controller + 0x20, 0)
        self.w32(controller + 0x2C, 0); self.w32(controller + 0x30, 0)
        # fake UI singleton at 0x7FA410 with vtable+0x44 -> 0
        self.w32(UI, VT_UI)
        self.w32(0x7FA410, UI)
        # DirectInput fixture (same layout as Root's poll emulator)
        self.w32(MANAGER + 8, DEVICE)
        self.w32(DEVICE, DIVTABLE)
        self.w32(DIVTABLE + 0x24, GETSTATE)
        self.w32(DIVTABLE + 0x1C, ACQUIRE)
        self.w32(0x8624F0, ASYNC)
        self.uc.mem_write(MANAGER + 0x4F, bytes([KEYS[n] for n in ORDER] + [KEYS['space']]))
        self.uc.mem_write(MANAGER + 0x2E, b'\x01' * 32)
        self.uc.mem_write(MANAGER + 0x1FC, b'\x01\x01')

    # ---------- hooks ----------
    def hook(self, uc, address, size, user_data):
        if address == STOP:
            uc.emu_stop()
            return
        if address == 0x610F0B:      # fs:[0] write: skip, unicorn has no FS write
            uc.reg_write(UC_X86_REG_EIP, 0x610F12)
            return
        esp = uc.reg_read(UC_X86_REG_ESP)
        if address == 0x62006C:                      # memset stub
            dest, val, length = [self.r32(esp + i) for i in (4, 8, 12)]
            uc.mem_write(dest, bytes([val & 0xFF]) * length)
            self.ret(0, dest)
        elif address == 0x6200B0:                    # memcpy stub
            dest, src, length = [self.r32(esp + i) for i in (4, 8, 12)]
            uc.mem_write(dest, bytes(uc.mem_read(src, length)))
            self.ret(0, dest)
        elif address == 0x62004E:                    # operator new stub
            n = self.r32(esp + 4)
            self.ret(0, 0x20500000)
        elif address == 0x86219C or address == 0x6200FE:  # sprintf / strcpy-ish
            self.ret(0, 0)
        elif address == 0x5A1DE1:                    # layer singleton stub
            self.ret(0, LAYER)
        elif address == 0x5A287F:                    # find actor by id stub
            self.ret(4, ACTOR)
        elif address == 0x40A66E:                    # scene actor filter stub
            self.ret(4, 0)
        elif address == GETSTATE:
            assert self.r32(esp + 4) == DEVICE and self.r32(esp + 8) == 256
            uc.mem_write(self.r32(esp + 12), self.snapshot)
            self.ret(12, 0)
        elif address == ACQUIRE:
            self.ret(4, 0)
        elif address == ASYNC:                       # GetAsyncKeyState stub
            vk = self.r32(esp + 4)
            held = bool(self.snapshot[KEYS['space']] & 0x80) and vk in (0x20, 0x51)
            self.ret(4, 0x8000 if held else 0)
        elif address in (0x5CAF0B, 0x5CAFC2):        # action collection add/remove
            key = self.r32(esp + 4)
            self.ret(4, 0)
        elif address == 0x5C3795 or address == 0x5C378F:
            self.ret(0, 100)
        elif address == 0x5D865C:
            self.ret(8, 0)
        elif address == 0x5D3BD3:
            self.ret(8, CELL)
        elif address == 0x5CB087:                    # resource manager stub
            self.ret(0, MGR)
        elif address == 0x5CC58F:                    # bubble factory stub
            self.factory_frame = self.frame
            self.factory_times.append(self.clock)
            self.ret(12, BUBBLE)
        elif address == 0x5DF590:
            self.ret(8, 0)
        elif address == 0x5D388A:
            self.ret(12, 0)
        elif address == 0x5DF637:
            self.ret(0, 0)
        elif address == 0x5CC8F3:
            self.ret(0, 1)
        elif address == 0x5A2F4C:                    # 0x0FA3 send stub
            schema = self.r32(esp + 4)
            packet = self.r32(esp + 8)
            self.send_frame = self.frame
            self.send_times.append((self.clock, schema, bytes(uc.mem_read(packet, 15)).hex()))
            self.ret(8, 0)
        elif address == 0x622E00:                    # installed recorder cave stub
            actor_id = struct.unpack('<H', uc.mem_read(self.uc.reg_read(UC_X86_REG_EDI) + 0x328, 2))[0]
            flags = (1 if actor_id < 20000 else 0) | (0x40 if actor_id == 20000 else 0)
            if actor_id < 20000:
                flags |= 0x80 | 0x800
            uc.reg_write(UC_X86_REG_EFLAGS, flags)
            self.ret(0, 0)

    # ---------- frame ----------
    def run_frame(self, held):
        snapshot = bytearray(256)
        for name in held:
            snapshot[KEYS[name]] = 0x80
        self.snapshot = bytes(snapshot)
        # real Poll on the in-game input manager
        self.uc.reg_write(UC_X86_REG_ESP, STACK_TOP)
        self.w32(STACK_TOP, STOP)
        self.uc.reg_write(UC_X86_REG_ECX, MANAGER)
        try:
            self.uc.emu_start(0x5A4C52, 0, count=20000)
        except Exception:
            print('Poll fault', hex(self.uc.reg_read(UC_X86_REG_EIP)))
            raise
        assert self.uc.reg_read(UC_X86_REG_ESP) == STACK_TOP + 4, 'Poll stack mismatch'
        # Stage B: real bubble action 0x610BA0 with the local actor argument.
        # The shared registry wrapper 0x5F43B1 is NOT emulated here: its actor
        # re-resolution (0x5A287F) and cell compare need more scene state. The
        # real per-frame dispatch at 0x5C8AE6 is backed by Root's live order
        # (0x5A3DF6 Poll -> 0x5C8703 SceneTick) and the 254.7 Hz host sample.
        self.uc.reg_write(UC_X86_REG_ESP, STACK_TOP)
        self.w32(STACK_TOP, STOP)
        self.w32(STACK_TOP + 4, ACTOR)
        self.uc.reg_write(UC_X86_REG_ECX, TASK)
        try:
            self.uc.emu_start(0x610BA0, 0, count=200000)
        except Exception:
            print('bubble-action fault', hex(self.uc.reg_read(UC_X86_REG_EIP)))
            raise
        assert self.uc.reg_read(UC_X86_REG_ESP) == STACK_TOP + 8, 'action stack mismatch'
        return self.r32(MANAGER + 0x11)

    def run(self, cap):
        period = 1000.0 / cap
        self.edge_frame = None
        self.factory_frame = None
        self.send_frame = None
        frames = 40
        # press at 5, release at 10, press at 15, release at 20, press at 25.
        # A held key must not fabricate a new placement; a fresh edge must.
        schedule = {5: True, 10: False, 15: True, 20: False, 25: True}
        held = False
        results = []
        for f in range(frames):
            self.frame = f
            self.clock = int(round(f * period))
            self.w32(GAME + 0x4B48, self.clock)
            self.w32(GAME + 4, int(round(period)))
            if f in schedule:
                held = schedule[f]
            edge = self.run_frame({'space'} if held else set())
            if edge and self.edge_frame is None:
                self.edge_frame = f
            results.append({'frame': f, 'clock_ms': self.clock, 'edge': edge,
                            'factory': self.factory_frame == f,
                            'send': self.send_frame == f})
        return {
            'cap': cap,
            'frame_period_ms': round(period, 4),
            'press_schedule': schedule,
            'edge_frame': self.edge_frame,
            'factory_frame': self.factory_frame,
            'send_frame': self.send_frame,
            'factory_frames': [r['frame'] for r in results if r['factory']],
            'send_frames': [r['frame'] for r in results if r['send']],
            'theoretical_sampling_wait_bound_ms': round(period, 4),
            'theoretical_sampling_wait_average_ms': round(period / 2.0, 4),
            'factory_calls': len(self.factory_times),
            'send_calls': len(self.send_times),
            'frames': results,
        }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    out = {'schema': 'QQT-NATIVE-BUBBLE-CADENCE/1', 'client_sha256': PIN,
           'stubs': ['0x5CB087 resource manager', '0x5CC58F bubble factory',
                     '0x5DF590 placement', '0x5D388A grid insert', '0x5DF637',
                     '0x5CC8F3 has-effect', '0x5C3795/0x5C378F scene size',
                     '0x5D865C canopy', '0x5D3BD3 bubble cell', '0x5A1DE1 layer',
                     '0x5A287F find actor', '0x40A66E actor filter',
                     '0x7FA410 UI probe', 'rule/actor/stats vtables',
                     'CRT memset/memcpy/new/chkstk/sprintf/_ftol and _EH_prolog; FS teardown skipped',
                     '0x622E00 keyboard recorder cave (flags emulated)'],
           'real': ['0x5A4C52 Poll',
                    '0x610BA0 gate + cell rule + factory call (direct call; the 0x5F43B1 wrapper is not emulated)',
                    'native call to 0x5A2F4C (send handler substituted)'],
           'scheduler_wrapper_executed': False,
           'physical_input_latency_measured': False,
           'runs': []}
    for cap in (64, 128, 256):
        fx = Fixture(args.client)
        out['runs'].append(fx.run(cap))
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_text(
        json.dumps(out, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    for r in out['runs']:
        assert r['factory_frames'] == [5, 15, 25], r
        assert r['send_frames'] == [5, 15, 25], r
        assert r['factory_calls'] == r['send_calls'] == 3, r
        print('cap %d period %.4fms edge_frame %s factory_frames %s send_frames %s calls %d/%d theoretical_sample_bound %.4fms'
              % (r['cap'], r['frame_period_ms'], r['edge_frame'], r['factory_frames'],
                 r['send_frames'], r['factory_calls'], r['send_calls'],
                 r['theoretical_sampling_wait_bound_ms']))


if __name__ == "__main__":
    main()

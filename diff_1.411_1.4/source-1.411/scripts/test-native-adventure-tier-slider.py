"""Read-only x86 proof of the adventure slider's native direction and dragging.

Usage: python -B scripts/test-native-adventure-tier-slider.py CLIENT_ROOT
Requires pefile and unicorn (tested with unicorn 2.1.4). The supplied
CLIENT_ROOT/gameUI.dll is read, never loaded into this process. No DLL entry
point, game, account, network, or filesystem operation is emulated.

The real SetRange, SetScrollPos, thumb layout, thumb movement and drag-to-tier
instructions execute. Child lookup and Python event delivery are explicit
fixture boundaries. This checks native coordinate math and repeated drag
updates; it does not simulate Windows hit testing, capture or input scaling.
"""
import argparse
import hashlib
import json
import pathlib
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import (
    UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP,
)


DATA, STACK = 0x03000000, 0x02000000
SLIDER, THUMB, STOP = DATA, DATA + 0x1000, DATA + 0xF000
LOOKUP, NOTIFY = 0x10026D8B, 0x1002EA07
SET_RANGE, SET_POSITION, DRAG_FROM_THUMB = 0x10008F14, 0x10008FD3, 0x100091BC
BAR_X, BAR_Y, BAR_WIDTH, THUMB_WIDTH = 296, 366, 118, 12
SPAN = BAR_WIDTH - THUMB_WIDTH

# Exact function boundaries and SHA256 from the supplied client gameUI.dll.
# Reject another binary before executing any fixture: these are verified
# native functions, not inferred offsets in an arbitrary DLL.
ROUTINES = {
    'set_range': (0x10008F14, 0x10008FB1,
        '20de457c18710bcf6a528d222856f024cbe3918111277a01c320f2b40e968f2a'),
    'set_position': (0x10008FD3, 0x1000900D,
        'ea14e6cbe2ada1ac75c56454425e2fbfd4227cd658cc926ab3f5550cbac4f5f6'),
    'layout_thumb': (0x10009020, 0x100091BC,
        '92361fb624079b930906308ccbea173b60d9c54b8b014de0765b05643761180f'),
    'drag_from_thumb': (0x100091BC, 0x100092F5,
        '4a87564f79615c4214e0b2f53941f58bfc6936b1b4abafc8bb94893ddba3d3d2'),
    'move_x': (0x100284E5, 0x100284FA,
        'f051f6a2fcc257836ac55988e78d7dac5bd5569a4aeb6f3b52edb93ef33fb2b6'),
    'move_xy': (0x1002850F, 0x10028547,
        '5fd0cea0d684556d73f263032cf253e190060fc4b39a5be87b72ccbde0a707bd'),
}


class NativeSlider:
    def __init__(self, source):
        raw = source.read_bytes()
        pe = pefile.PE(data=raw)
        self.sha256 = hashlib.sha256(raw).hexdigest()
        base = pe.OPTIONAL_HEADER.ImageBase
        assert pe.FILE_HEADER.Machine == 0x14C, 'expected x86 gameUI.dll'
        assert base == 0x10000000, 'unsupported image base'
        image = pe.get_memory_mapped_image()
        for name, (start, end, digest) in ROUTINES.items():
            actual = hashlib.sha256(image[start-base:end-base]).hexdigest()
            assert actual == digest, 'unsupported native routine: ' + name
        assert image[0x46324:0x46330] == b'OnPosChange\0'
        self.u = Uc(UC_ARCH_X86, UC_MODE_32)
        self.u.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
        self.u.mem_write(base, image)
        self.u.mem_map(DATA, 0x10000)
        self.u.mem_map(STACK, 0x10000)
        self.events = []
        self.executed = set()
        self.u.hook_add(UC_HOOK_CODE, self.boundary)

    def put(self, address, value):
        self.u.mem_write(address, struct.pack('<I', value & 0xFFFFFFFF))

    def get(self, address):
        return struct.unpack('<I', self.u.mem_read(address, 4))[0]

    def return_from_boundary(self, popped, value=0):
        sp = self.u.reg_read(UC_X86_REG_ESP)
        self.u.reg_write(UC_X86_REG_EAX, value)
        self.u.reg_write(UC_X86_REG_EIP, self.get(sp))
        self.u.reg_write(UC_X86_REG_ESP, sp + 4 + popped)

    def boundary(self, uc, address, size, data):
        sp = self.u.reg_read(UC_X86_REG_ESP)
        if address == LOOKUP:
            assert self.u.reg_read(UC_X86_REG_ECX) == SLIDER
            role = self.get(sp + 4)
            # Native layout/drag requests role 9 (thumb). Drag subsequently
            # requests role 6 (an optional notification recipient).
            assert role in (9, 6), 'unexpected child role'
            self.return_from_boundary(4, THUMB if role == 9 else 0)
        elif address == NOTIFY:
            assert self.u.reg_read(UC_X86_REG_ECX) == SLIDER
            assert self.get(sp + 4) == 0x10046324
            assert self.get(sp + 8) == 0x10048580
            self.events.append((self.position, self.thumb_offset))
            self.return_from_boundary(8)
        else:
            for name, (start, end, _) in ROUTINES.items():
                if start <= address < end:
                    self.executed.add(name)
                    return
            raise AssertionError('execution escaped verified routines: ' + hex(address))

    def call(self, entry, *args):
        sp = STACK + 0x8000
        self.u.mem_write(sp, struct.pack('<' + 'I' * (1 + len(args)),
                                        STOP, *(arg & 0xFFFFFFFF for arg in args)))
        self.u.reg_write(UC_X86_REG_ECX, SLIDER)
        self.u.reg_write(UC_X86_REG_ESP, sp)
        self.u.emu_start(entry, STOP, count=3000)
        assert self.u.reg_read(UC_X86_REG_EIP) == STOP, 'instruction limit reached'
        assert self.u.reg_read(UC_X86_REG_ESP) == sp + 4 + len(args) * 4

    def reset(self, extendstyle, limit):
        self.u.mem_write(SLIDER, bytes(0x2000))
        # These fields are read directly by the verified instructions:
        # +184 style; +200/204 absolute x/y; +208/20c width/height;
        # +220/224 client offsets; +228/22c client width/height;
        # +268 position; +26c/270 min/max; +290 extendstyle.
        for offset, value in ((0x184, 0), (0x200, BAR_X), (0x204, BAR_Y),
                              (0x208, BAR_WIDTH), (0x20C, 20),
                              (0x228, BAR_WIDTH), (0x22C, 20),
                              (0x290, extendstyle)):
            self.put(SLIDER + offset, value)
        for offset, value in ((0x200, BAR_X), (0x204, BAR_Y),
                              (0x208, THUMB_WIDTH), (0x20C, 20)):
            self.put(THUMB + offset, value)
        self.events.clear()
        self.call(SET_RANGE, 0, limit)
        assert self.get(SLIDER + 0x26C) == 0
        assert self.get(SLIDER + 0x270) == limit
        assert self.get(THUMB + 0x208) == THUMB_WIDTH
        assert not self.events

    @property
    def position(self):
        return self.get(SLIDER + 0x268)

    @property
    def thumb_offset(self):
        return self.get(THUMB + 0x200) - BAR_X

    def set_position(self, position):
        count = len(self.events)
        self.call(SET_POSITION, position)
        assert len(self.events) == count + 1
        assert self.events[-1] == (self.position, self.thumb_offset)
        assert self.get(THUMB + 0x204) == BAR_Y

    def drag(self, offset):
        # This is the boundary after the widget's mouse-drag machinery has
        # moved its thumb. The real parent routine reads that new coordinate,
        # computes the tier, snaps the thumb and emits OnPosChange.
        self.put(THUMB + 0x200, BAR_X + offset)
        count = len(self.events)
        self.call(DRAG_FROM_THUMB)
        assert len(self.events) == count + 1
        assert self.events[-1] == (self.position, self.thumb_offset)
        assert self.get(THUMB + 0x204) == BAR_Y


def verify(client_root):
    native = NativeSlider(client_root / 'gameUI.dll')
    examples, sweeps = [], []
    for unlocked in (0, 1, 9, 34, 40):
        limit = max(1, unlocked)  # Same native range used for a level-0 account.
        for extendstyle in (2, 0):
            native.reset(extendstyle, limit)
            positions = {0, unlocked // 2, unlocked}
            if unlocked >= 34:
                positions.add(34)
            for position in sorted(positions):
                native.set_position(position)
                drawn = position * SPAN // limit
                expected = SPAN - drawn if extendstyle == 2 else drawn
                assert native.position == position
                assert native.thumb_offset == expected
                examples.append({'unlocked': unlocked, 'extendstyle': extendstyle,
                                 'tier': position, 'gold_offset': drawn,
                                 'native_thumb_offset': native.thumb_offset,
                                 'hit_target_matches_gold': native.thumb_offset == drawn})
            # Verify native bounds, including a negative request.
            native.set_position(-1)
            assert native.position == 0
            native.set_position(limit + 1)
            assert native.position == limit

            # Reuse one fixture throughout a full out-and-back sequence.
            # No resets or reinitialization between drag updates.
            outward = list(range(SPAN + 1))
            backward = list(range(SPAN, -1, -1))
            selected = []
            for offset in outward + backward:
                native.drag(offset)
                progress = SPAN - offset if extendstyle == 2 else offset
                expected_tier = progress * limit // SPAN
                assert native.position == expected_tier
                snapped = expected_tier * SPAN // limit
                expected_thumb = SPAN - snapped if extendstyle == 2 else snapped
                assert native.thumb_offset == expected_thumb
                selected.append(native.position)
            forward = selected[:len(outward)]
            reverse = selected[len(outward):]
            assert reverse == forward[::-1]
            assert set(forward) == set(range(limit + 1)), 'a tier was skipped'
            if extendstyle == 0:
                assert forward == sorted(forward)
                assert (forward[0], forward[-1]) == (0, limit)
            else:
                assert forward == sorted(forward, reverse=True)
                assert (forward[0], forward[-1]) == (limit, 0)
            sweeps.append({'unlocked': unlocked, 'native_range': limit,
                           'extendstyle': extendstyle, 'drag_updates': len(selected),
                           'all_native_tiers_reached': True,
                           'return_path_reproduces_tiers': True})
    assert native.executed == set(ROUTINES), 'a claimed routine did not execute'
    return {
        'gameui_sha256': native.sha256,
        'verified_native_routines': {name: hex(item[0]) for name, item in ROUTINES.items()},
        'geometry': {'bar_width': BAR_WIDTH, 'thumb_width': THUMB_WIDTH, 'travel': SPAN},
        'position_examples': examples,
        'continuous_drag_sweeps': sweeps,
        'limitation': 'Native coordinate math only; OS capture, hit testing and scaling need live UI QA.',
    }


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client_root', type=pathlib.Path)
    parser.add_argument('--json', action='store_true', help='print full evidence as JSON')
    args = parser.parse_args()
    report = verify(args.client_root)
    if args.json:
        print(json.dumps(report, indent=2))
    else:
        print('PASS: real gameUI.dll x86 thumb layout and drag conversion agree.')
        print('gameUI.dll SHA256: ' + report['gameui_sha256'])
        print('40-tier bar: extendstyle | tier | gold offset | native thumb offset')
        for row in report['position_examples']:
            if row['unlocked'] == 40:
                print('             %d | %2d | %3d | %3d' % (
                    row['extendstyle'], row['tier'], row['gold_offset'],
                    row['native_thumb_offset']))
        count = sum(row['drag_updates'] for row in report['continuous_drag_sweeps'])
        print('PASS: %d native drag updates; both directions; ranges for levels 0, 1, 9, 34, 40.' % count)
        print('extendstyle=2 reverses the hidden hit target; extendstyle=0 aligns it with the gold thumb.')
        print(report['limitation'])

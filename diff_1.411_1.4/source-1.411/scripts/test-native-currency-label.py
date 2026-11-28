"""Run the actual fixed-cell number label against the original and HD atlases.

No DLL initialization, client process, account, or network is started. GFX
callbacks capture source rectangles; the real drawing instructions execute.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import struct

from unicorn import UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP


def load(path, name):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument('--repo', type=Path, default=Path(__file__).resolve().parent.parent)
    parser.add_argument('--gameui', type=Path, required=True)
    parser.add_argument('--original', type=Path, required=True)
    parser.add_argument('--hd', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    layout = load(args.repo / 'scripts/test-gameui-image-layout.py', 'layout')
    probe = layout.Probe(args.gameui)
    label, text = layout.OBJECT + 0x5000, layout.OBJECT + 0x6000

    def bookkeeping(uc, address, size, data):
        # Drawing profiler and read-only COW string access are boundary mocks.
        probe.ret(8 if address == 0x1002e949 else 0)

    probe.u.hook_add(UC_HOOK_CODE, bookkeeping, begin=0x1002e949, end=0x1002e949)
    # A string detach callback has no arguments and leaves its buffer intact.
    probe.u.mem_write(0x1003c058, struct.pack('<I', 0x1002e940))
    probe.u.hook_add(UC_HOOK_CODE, bookkeeping, begin=0x1002e940, end=0x1002e940)

    cases = []
    for atlas_name, atlas in [('original', args.original), ('hd', args.hd)]:
        raw = atlas.read_bytes()
        canvas = struct.unpack_from('<2I', raw, 32)
        marker, x, y, mode, width, height, stride = struct.unpack_from('<7I', raw, 40)
        assert marker == 0 and mode == 8 and (x, y) == (0, 0)
        for balance in [0, 625, 2500, 3710, 49109, 10101, 88888888, 99999999]:
            probe.draw([(x, y, width, height, 0, 123)], canvas=canvas)
            probe.calls = []
            probe.u.mem_write(label, bytes(0x300))
            caption = f'{balance:11d}'.encode('ascii')
            probe.u.mem_write(text, caption + b'\0')
            for offset, value in {0x44: text, 0x48: len(caption), 0x98: layout.OBJECT,
                                  0x17c: 9, 0x238: 110, 0x26c: 1,
                                  0x280: 9, 0x284: 13}.items():
                probe.u.mem_write(label + offset, struct.pack('<I', value))
            probe.u.context_restore(probe.initial_context)
            sp = layout.STACK + 0xf0000
            probe.u.mem_write(sp, struct.pack('<I', layout.STOP))
            probe.u.reg_write(UC_X86_REG_ESP, sp)
            probe.u.reg_write(UC_X86_REG_ECX, label)
            probe.u.emu_start(0x10018cfc, layout.STOP, timeout=2000000, count=100000)
            assert probe.u.reg_read(UC_X86_REG_EIP) == layout.STOP
            assert len(probe.calls) == len(str(balance))
            ranges = []
            for digit, call in zip(str(balance), probe.calls):
                vertices = call['vertices']
                x1, y1 = min(v[3] for v in vertices), min(v[4] for v in vertices)
                x2, y2 = max(v[3] for v in vertices), max(v[4] for v in vertices)
                assert abs(x1 - (int(digit) * 9 + 0.5)) < 0.001
                ranges.append([x1, y1, x2, y2])
            cases.append(dict(atlas=atlas_name, balance=balance,
                              glyphs=len(probe.calls), source_rectangles=ranges))
    report = dict(gameui_sha256=probe.sha, number_label_entry='0x10018cfc',
                  original_sha256=hashlib.sha256(args.original.read_bytes()).hexdigest(),
                  hd_sha256=hashlib.sha256(args.hd.read_bytes()).hexdigest(), cases=cases,
                  passed=len(cases), limitations=['GFX callbacks captured; no GPU or actual shop window',
                                                'profiler and string COW access mocked'])
    args.output.write_text(json.dumps(report, indent=2) + '\n', encoding='utf-8')
    print(json.dumps(dict(passed=len(cases), output=str(args.output))))


if __name__ == '__main__':
    main()

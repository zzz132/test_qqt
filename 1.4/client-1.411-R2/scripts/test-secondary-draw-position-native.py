"""Replay pinned retail sprite Draw and the compiled production position guard.

Build scripts/fixtures/secondary-draw-position-native.cpp as an x86 DLL with
Clang -shared -nostdlib -fno-exceptions -fno-rtti -fno-stack-protector and pass
that DLL via --facade. It directly includes the repository's production guard.

The 12 draw cases, 3 normal actor-wrapper epoch refreshes, and 6 guard cases
execute the real pinned Client setters/Draw instructions under Unicorn.
Rendering/resources are owned sinks; no running game or UI is accessed.
Nonempty sprite+0x320 attachments and nonempty forge objects are not covered.
This is native instruction/ABI evidence, not gameplay acceptance.
"""
from pathlib import Path
import argparse
import collections
import hashlib
import json
import struct
import sys

PIN = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ('client', 'crt', 'deps', 'facade', 'output'):
        parser.add_argument('--' + name, type=Path, required=True)
    root = Path(__file__).resolve().parents[1]
    parser.add_argument('--guard-header', type=Path,
                        default=root / 'native/qqt-features-adapted/turn_draw_position.h')
    parser.add_argument('--facade-source', type=Path,
                        default=root / 'scripts/fixtures/secondary-draw-position-native.cpp')
    parser.add_argument('--expected-header-sha256', help='Optional reviewed header pin')
    a = parser.parse_args()
    sys.path.insert(0, str(a.deps))
    import pefile
    from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
    from unicorn.x86_const import (
        UC_X86_REG_EAX, UC_X86_REG_EBP, UC_X86_REG_EBX, UC_X86_REG_ECX,
        UC_X86_REG_EDI, UC_X86_REG_EIP, UC_X86_REG_ESI, UC_X86_REG_ESP,
        UC_X86_REG_FPCW, UC_X86_REG_FPSW)

    CLIENT, EXPECTED = a.client, PIN
    client_bytes = CLIENT.read_bytes()
    assert hashlib.sha256(client_bytes).hexdigest() == PIN, 'Unexpected Client SHA256'
    client = pefile.PE(data=client_bytes)
    assert client.FILE_HEADER.Machine == 0x14c and client.OPTIONAL_HEADER.Magic == 0x10b
    base = client.OPTIONAL_HEADER.ImageBase
    assert base == 0x400000
    crt_path = a.crt
    crt = pefile.PE(str(crt_path))
    assert crt.FILE_HEADER.Machine == 0x14c
    facade_path = a.facade
    facade = pefile.PE(str(facade_path))
    assert facade.FILE_HEADER.Machine == 0x14c
    assert not getattr(facade, 'DIRECTORY_ENTRY_IMPORT', []), 'Facade unexpectedly imports a runtime'
    facade_exports = {symbol.name.decode(): facade.OPTIONAL_HEADER.ImageBase + symbol.address
                      for symbol in facade.DIRECTORY_ENTRY_EXPORT.symbols if symbol.name}
    assert 'scoped_position_draw' in facade_exports and 'header_only_draw' in facade_exports
    guard_header = a.guard_header
    guard_hash = hashlib.sha256(guard_header.read_bytes()).hexdigest()
    if a.expected_header_sha256:
        assert guard_hash == a.expected_header_sha256.lower(), 'Unexpected production guard SHA256'
    a.output.parent.mkdir(parents=True, exist_ok=True)
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    for address, pe in ((base, client), (0x50000000, crt), (facade.OPTIONAL_HEADER.ImageBase, facade)):
        mapped = pe.get_memory_mapped_image()
        u.mem_map(address, (max(len(mapped), pe.OPTIONAL_HEADER.SizeOfImage) + 4095) & ~4095)
        u.mem_write(address, mapped)
    u.mem_map(0x20000000, 0x20000)
    u.mem_map(0x30000000, 0x20000)
    u.mem_map(0x40000000, 0x10000)

    sprite, part, animation, clip, fake_parent_vt = (0x30001000, 0x30002000, 0x30003000, 0x30004000, 0x30005000)
    actor, stack, stop = 0x30010000, 0x20018000, 0x400000f0
    qsort_sink, parent_orientation_sink = 0x40001000, 0x40002000

    def put(address, fmt, *values):
        u.mem_write(address, struct.pack(fmt, *values))

    def get(address, fmt='<I'):
        return struct.unpack(fmt, u.mem_read(address, struct.calcsize(fmt)))[0]

    exports = {s.name: s.address for s in crt.DIRECTORY_ENTRY_EXPORT.symbols if s.name}
    put(0x862198, '<I', 0x50000000 + exports[b'_ftol'])
    put(0x8621b4, '<I', qsort_sink)
    put(sprite, '<I', fake_parent_vt)
    put(fake_parent_vt + 8, '<I', parent_orientation_sink)
    put(sprite + 0x278 + 13 * 4, '<I', part)
    put(sprite + 0x268, '<II', 1, 270)
    put(part, '<I', 0x797058)
    put(part + 4, '<I', sprite)
    put(part + 0x0c, '<I', 13)
    put(part + 0x14, '<II', 1, 0)
    put(part + 0x1c, '<I', 270)
    put(part + 0x28, '<I', 5)
    put(part + 0x2c, '<I', 77)
    put(part + 0x38, '<B', 1)
    put(part + 0x3c + 4, '<I', animation)
    put(clip, '<4i', 0, 0, 2000, 2000)
    put(actor + 0x31c, '<I', sprite)
    put(actor + 0x338, '<ff', 100.75, 100.25)
    put(0x85da74, '<B', 1)  # Existing Client singleton initialized; do not run UI construction.
    put(0x806a78 + 0x56fec, '<4i', 17, 23, 1600, 1600)

    trace = collections.deque(maxlen=32)
    rendered = []
    hook_inputs = []
    counter = collections.Counter()
    setter_entries = []

    def ret(clean=0, result=None):
        sp = u.reg_read(UC_X86_REG_ESP)
        ip = get(sp)
        if result is not None:
            u.reg_write(UC_X86_REG_EAX, result)
        u.reg_write(UC_X86_REG_ESP, sp + 4 + clean)
        u.reg_write(UC_X86_REG_EIP, ip)

    def snapshot():
        return dict(header=[get(sprite + 0x260, '<i'), get(sprite + 0x264, '<i')],
            part_origin=[get(part + 0x7c, '<i'), get(part + 0x80, '<i')],
            header_angle=get(sprite + 0x26c), part_angle=get(part + 0x1c),
            action=get(part + 0x14), frame=get(part + 0x28),
            frame_accumulator=get(part + 0x2c), animation_flag=get(part + 0x38, '<B'),
            world=[get(actor + 0x338, '<f'), get(actor + 0x33c, '<f')])

    def hook(uc, at, size, unused):
        trace.append(hex(at))
        sp = uc.reg_read(UC_X86_REG_ESP)
        if at in (0x424990, 0x424eb0, 0x425ca0, 0x4261d0, 0x425220, 0x4264e0, 0x5b514e):
            counter[hex(at)] += 1
        if at == 0x424990:
            setter_entries.append(dict(args=list(struct.unpack('<ii', uc.mem_read(sp + 4, 8))), before=snapshot()))
        if at == 0x62006c:
            dest, value, length = struct.unpack('<III', uc.mem_read(sp + 4, 12))
            uc.mem_write(dest, bytes([value & 255]) * length)
            ret(result=dest)
        elif at == qsort_sink:
            address, count, width, comparator = struct.unpack('<4I', uc.mem_read(sp + 4, 16))
            assert count == 1 and width == 4
            ret()
        elif at == parent_orientation_sink:
            ret(12, 0)
        elif at == 0x40d36e:
            ret(result=0x30006000)
        elif at == 0x40b415:
            ret(result=clip)
        elif at == 0x40704f:
            out, origin, image_direction, flag = struct.unpack('<4I', uc.mem_read(sp + 4, 16))
            x, y = struct.unpack('<ii', uc.mem_read(origin, 8))
            put(out, '<4i', x, y, 100, 100)
            ret(16, out)
        elif at == 0x40b7f3:
            x, y = struct.unpack('<ii', uc.mem_read(sp + 4, 8))
            angle = get(sp + 12, '<f')
            frame, field20, field24 = struct.unpack('<3I', uc.mem_read(sp + 16, 12))
            rendered.append(dict(origin=[x, y], angle=angle, frame=frame, field20=field20, field24=field24,
                header=[get(sprite + 0x260, '<i'), get(sprite + 0x264, '<i')]))
            ret(24)
        elif at == 0x4063a2:
            # Stop at the exact product hook entry after the native wrapper's
            # screen-coordinate refresh. This case tests entry epoch only.
            hook_inputs.append(snapshot())
            ret()

    u.hook_add(UC_HOOK_CODE, hook)

    def execute(entry, this, args=(), cdecl=False):
        saved = {UC_X86_REG_EBX: 0x13579bdf, UC_X86_REG_ESI: 0x31415926,
                 UC_X86_REG_EDI: 0x27182818, UC_X86_REG_EBP: 0x20002000}
        for register, value in saved.items():
            u.reg_write(register, value)
        u.reg_write(UC_X86_REG_FPCW, 0x37f)
        put(stack, '<' + 'I' * (len(args) + 1), stop, *args)
        u.reg_write(UC_X86_REG_ESP, stack)
        u.reg_write(UC_X86_REG_ECX, this)
        try:
            u.emu_start(entry, stop, count=100000)
        except Exception as exc:
            raise RuntimeError((str(exc), hex(u.reg_read(UC_X86_REG_EIP)), list(trace))) from exc
        assert u.reg_read(UC_X86_REG_EIP) == stop
        assert u.reg_read(UC_X86_REG_ESP) == stack + 4 * (1 if cdecl else len(args) + 1)
        assert all(u.reg_read(register) == value for register, value in saved.items())
        assert u.reg_read(UC_X86_REG_FPCW) == 0x37f
        assert not u.reg_read(UC_X86_REG_FPSW) & 0x3800
        return u.reg_read(UC_X86_REG_EAX)

    cases = []
    def draw_case(name):
        before = len(rendered)
        execute(0x425220, sprite)
        assert len(rendered) == before + 1
        row = dict(name=name, state=snapshot(), submitted=rendered[-1])
        cases.append(row)
        return row

    execute(0x424990, sprite, (93, 107))
    baseline = draw_case('native-baseline')
    assert baseline['submitted']['origin'] == [43, 23]

    # Exact scalar effect of the current ordinary drawCharacter delayed branch.
    put(sprite + 0x260, '<ii', 123, 107)
    header_only = draw_case('current-hook-header-XY-only-private-plus30')
    assert header_only['state']['header'] == [123, 107]
    assert header_only['submitted']['origin'] == baseline['submitted']['origin']

    execute(0x424990, sprite, (123, 107))
    native_set = draw_case('native-setPosition-propagates-private-plus30')
    assert native_set['submitted']['origin'] == [73, 23]
    assert native_set['submitted']['frame'] == baseline['submitted']['frame']
    execute(0x424990, sprite, (93, 107))
    restored = draw_case('native-setPosition-restores-header-and-parts')
    assert restored['submitted']['origin'] == [43, 23]

    # A private Track heading does not enter the native Draw contract.
    put(sprite + 0x26c, '<I', 180)
    header_angle_only = draw_case('header-angle-only-retains-native-part-heading')
    assert header_angle_only['submitted']['angle'] == 270.0
    execute(0x424eb0, sprite, (90,))
    native_angle = draw_case('native-setDirection-propagates-heading')
    assert native_angle['state']['header_angle'] == native_angle['state']['part_angle'] == 90
    assert native_angle['submitted']['angle'] == 90.0
    assert native_angle['submitted']['frame'] == 0
    assert native_angle['state']['action'] == 1
    assert native_angle['state']['frame_accumulator'] == native_angle['state']['animation_flag'] == 0
    execute(0x424eb0, sprite, (270,))
    angle_restored = draw_case('restoring-native-angle-alone-does-not-restore-frame')
    assert angle_restored['submitted']['angle'] == 270.0
    assert angle_restored['submitted']['frame'] == 0
    put(part + 0x28, '<II', 5, 77)
    put(part + 0x38, '<B', 1)
    full_restored = draw_case('owned-fixture-restores-angle-frame-accumulator-flag')
    assert full_restored['submitted']['angle'] == 270.0
    assert full_restored['submitted']['frame'] == 5
    assert full_restored['state']['frame_accumulator'] == 77 and full_restored['state']['animation_flag'] == 1

    # Execute the actual byte-heading-to-integer-degrees fragment, including
    # its real call through the 4032D3 thunk into SetDirection. Its preceding
    # native action change is deliberately outside this narrowly tested fragment.
    put(sprite + 0x268, '<I', 4)
    put(part + 0x14, '<I', 4)
    put(part + 0x3c + 4 * 4, '<I', animation)
    heading_mapping = []
    for direction in range(4):
        saved = {UC_X86_REG_EBX: 0x13579bdf, UC_X86_REG_ESI: 0x31415926,
                 UC_X86_REG_EDI: 0x27182818, UC_X86_REG_EBP: 0x20002000}
        for register, value in saved.items():
            u.reg_write(register, value)
        put(stack, '<III', saved[UC_X86_REG_ESI], stop, direction)
        u.reg_write(UC_X86_REG_ESP, stack)
        u.reg_write(UC_X86_REG_ESI, actor + 0x318)
        u.reg_write(UC_X86_REG_FPCW, 0x37f)
        u.emu_start(0x5b4e26, stop, count=100000)
        assert u.reg_read(UC_X86_REG_ESP) == stack + 12
        assert all(u.reg_read(register) == value for register, value in saved.items())
        row = draw_case('native-heading-fragment-' + str(direction) + '-action4-preserved')
        assert row['submitted']['angle'] == direction * 90
        assert row['state']['action'] == 4 and get(sprite + 0x268) == 4
        heading_mapping.append(dict(direction=direction, integer_degrees=row['state']['header_angle'],
            rendered_float_degrees=row['submitted']['angle'], action=row['state']['action']))

    # Normal wrapper Draw refreshes the sprite immediately before 4063A2.
    execute(0x5b528f, actor + 0x318)
    assert hook_inputs[-1]['header'] == [93, 107]
    assert hook_inputs[-1]['part_origin'] == [43, 23]
    put(actor + 0x338, '<ff', 140.75, 160.25)
    execute(0x5b528f, actor + 0x318)
    assert hook_inputs[-1]['header'] == [133, 167]
    assert hook_inputs[-1]['part_origin'] == [83, 83]
    put(0x806a78 + 0x56fec, '<4i', 51, -7, 1600, 1600)
    execute(0x5b528f, actor + 0x318)
    assert hook_inputs[-1]['header'] == [99, 197]
    assert hook_inputs[-1]['part_origin'] == [49, 113]

    # Compile the actual production header, not a Python approximation of it.
    # Match features.cpp's current order exactly: ctor(native setter drawXY),
    # native Draw, raw parent-header restore, destructor(native setter original).
    put(part + 0x28, '<II', 5, 77)
    put(part + 0x38, '<B', 1)
    guard_cases = []

    def facade_case(name, enabled, draw, mode, expected_setters):
        before = snapshot()
        start_render = len(rendered)
        start_setters = len(setter_entries)
        original = before['header']
        result = execute(facade_exports['scoped_position_draw'], 0,
            (sprite, enabled, *original, *draw, mode), cdecl=True)
        assert result == 0xabcdef00 + mode
        after = snapshot()
        assert after == before, (name, before, after)
        calls = setter_entries[start_setters:]
        assert len(calls) == expected_setters
        draws = rendered[start_render:]
        if mode == 2:
            assert not draws
        else:
            assert len(draws) == 1
            wanted = [draw[0] - 50, draw[1] - 84] if expected_setters else before['part_origin']
            assert draws[0]['origin'] == wanted
            assert draws[0]['angle'] == before['part_angle']
            assert draws[0]['frame'] == before['frame']
        if expected_setters:
            assert calls[0]['args'] == list(draw)
            assert calls[1]['args'] == original
            # Parent header already looks restored, but native SetPosition still
            # reaches the parts and repairs their private cached origin.
            assert calls[1]['before']['header'] == original
            assert calls[1]['before']['part_origin'] == [draw[0] - 50, draw[1] - 84]
        row = dict(name=name, mode=mode, enabled=enabled, draw=list(draw),
            before=before, submitted=draws, setter_entries=calls, after=after)
        guard_cases.append(row)

    facade_case('production-header-normal-raw-restore-before-dtor', 1, (129, 197), 0, 2)
    facade_case('production-header-early-return-raw-restore-before-dtor', 1, (129, 197), 1, 2)
    facade_case('production-header-early-return-before-draw', 1, (129, 197), 2, 2)
    facade_case('production-header-disabled-no-native-setter', 0, (129, 197), 0, 0)
    facade_case('production-header-no-offset-no-native-setter', 1, (99, 197), 0, 0)
    before = snapshot()
    start_render, start_setters = len(rendered), len(setter_entries)
    execute(facade_exports['header_only_draw'], 0, (sprite, 129, 197), cdecl=True)
    assert snapshot() == before
    assert len(setter_entries) == start_setters
    assert len(rendered) == start_render + 1
    assert rendered[-1]['header'] == [129, 197]
    assert rendered[-1]['origin'] == before['part_origin']
    guard_cases.append(dict(name='compiled-header-only-negative', before=before, submitted=rendered[-1], after=snapshot(), setter_entries=[]))

    sources = {'guard_header': guard_hash, 'facade_source': hashlib.sha256(a.facade_source.read_bytes()).hexdigest()}
    output = dict(client=str(CLIENT), client_sha256=EXPECTED, crt=str(crt_path),
        crt_sha256=hashlib.sha256(crt_path.read_bytes()).hexdigest(), sources=sources,
        scope='actual native instructions with one generic part and owned rendering/resource sinks; no product DLL or live game',
        cases=cases, heading_mapping=heading_mapping, normal_wrapper_hook_inputs=hook_inputs,
        compiled_guard=dict(header=str(guard_header), header_sha256=guard_hash,
            facade=str(facade_path), facade_sha256=hashlib.sha256(facade_path.read_bytes()).hexdigest(),
            cpp_sha256=hashlib.sha256(a.facade_source.read_bytes()).hexdigest(), cases=guard_cases),
        executed_native_entries=dict(counter), status='PASS')
    a.output.write_text(json.dumps(output, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    for row in cases:
        print(row['name'], 'header=', row['state']['header'], 'partOrigin=', row['state']['part_origin'],
              'draw=', row['submitted']['origin'], 'angle=', row['submitted']['angle'])
    print('normal wrapper entry refreshes:', [row['header'] for row in hook_inputs])
    for row in guard_cases:
        print(row['name'], 'native-setter-calls=', len(row['setter_entries']), 'restored=', row['before'] == row['after'])
    print('PASS:', len(cases), 'render cases,', len(hook_inputs), 'native pre-draw epoch refreshes,', len(guard_cases), 'compiled production-header cases')


if __name__ == "__main__":
    main()

"""Execute the shipped MULTIEDIT text-channel dispatcher, not a rich-text spy.

The actual x86 widget virtual method runs in Unicorn. Its final caption setter
is a fixture boundary; this verifies API dispatch, not GPU rendering or fonts.
"""
import argparse
import hashlib
import importlib.util
from pathlib import Path
import struct

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_ESP


class NativeMultiEdit:
    def __init__(self, dll):
        self.dll_sha256 = hashlib.sha256(dll.read_bytes()).hexdigest()
        pe = pefile.PE(str(dll))
        image = pe.get_memory_mapped_image()
        base = pe.OPTIONAL_HEADER.ImageBase
        # Native factory maps MULTIEDIT -> constructor 0x15679. That constructor
        # installs this exact vtable; +0x6c is shared text-channel dispatch.
        assert pe.get_data(0x2179, 6) == bytes.fromhex('ff3554730410')
        assert pe.get_data(0x21aa, 5) == bytes.fromhex('e8ca340100')
        ctor = pe.get_data(0x15679, 100)
        assert bytes.fromhex('c70694e30310') in ctor
        self.dispatch = struct.unpack_from('<I', image, 0x3e394 + 0x6c)[0]
        assert self.dispatch == base + 0x274f0
        self.u = Uc(UC_ARCH_X86, UC_MODE_32)
        self.u.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage + 4095) & ~4095)
        self.u.mem_write(base, image)
        self.object = 0x02000000
        self.stack = self.object + 0x8000
        self.text = self.object + 0x4000
        self.stub = self.object + 0x1000
        self.stop = self.stub + 0x100
        self.u.mem_map(self.object, 0x10000)
        self.u.mem_write(self.object, struct.pack('<I', self.object + 0x2000))
        self.u.mem_write(self.object + 0x2000 + 0x94, struct.pack('<I', self.stub))
        self.current = ''
        self.u.hook_add(UC_HOOK_CODE, self.on_caption, begin=self.stub, end=self.stub)

    def on_caption(self, uc, address, size, data):
        esp = uc.reg_read(UC_X86_REG_ESP)
        ptr = struct.unpack('<I', uc.mem_read(esp + 4, 4))[0]
        self.current = bytes(uc.mem_read(ptr, 4096)).split(b'\0', 1)[0].decode('gbk')
        # The terminal caption implementation is the only substituted method.
        uc.mem_write(self.stub, b'\xc2\x04\x00')

    def write(self, value, channel):
        raw = value.encode('gbk') + b'\0'
        assert len(raw) < 4096
        self.u.mem_write(self.text, raw)
        self.u.mem_write(self.stack, struct.pack('<4I', self.stop, self.text, channel, 0xffffffff))
        self.u.reg_write(UC_X86_REG_ECX, self.object)
        self.u.reg_write(UC_X86_REG_ESP, self.stack)
        self.u.emu_start(self.dispatch, self.stop, count=100)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    args = parser.parse_args()
    control = NativeMultiEdit(args.client_root / 'gameUI.dll')
    control.write('native caption', 200)
    assert control.current == 'native caption'
    control.write('silently ignored itemtext', 207)
    assert control.current == 'native caption', 'pinned widget unexpectedly accepts itemtext'
    source = Path(__file__).with_name('test-bugle-badges.py')
    spec = importlib.util.spec_from_file_location('badge_fixture', source)
    fixture = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(fixture)
    for screen in ('selRoom', 'room', 'game'):
        ns, _ = fixture.BugleBadgesTests().fixture(screen)
        rendered = {}
        def plain(path, value):
            control.write(value, 200)
            rendered[path] = control.current
        def color(path, value, channel, *rgb):
            control.current = rendered.get(path, '')
            control.write(value, channel)
            rendered[path] = control.current
        ns['Win_SetText'] = plain
        ns['Win_SetColorText'] = color
        ns['qqtOriginalBroadcast']('/<level=1700000102>player', 123, '说: hello /m11')
        expected = '/<level=1700000102>player说: hello /m11'
        path = ('UI.game.broadcastZone.speaker.words' if screen == 'game'
                else 'UI.' + screen + '.chatArea.chatPanel.speaker0.words')
        assert rendered.get(path) == expected, (screen, rendered.get(path), expected)
    print('PASS: actual MULTIEDIT factory/vtable and x86 channel dispatch; lobby/room/game horn text retained')
    print('gameUI.dll SHA256=' + control.dll_sha256)
    print('LIMIT: final caption setter substituted; GPU, badge art and emoticon pixels not rendered')


if __name__ == '__main__':
    main()

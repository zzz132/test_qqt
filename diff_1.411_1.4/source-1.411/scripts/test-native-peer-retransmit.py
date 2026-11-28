"""Execute the pinned QQTPPP pending-send loop and emitted retry stub in x86.

No DLL initializer, game, socket, or production server is started. Pending
record virtual methods, clock and final plaintext send callback are fixture
boundaries. The real DLL selects/removes pending records and serializes the
original batch. The existing receive oracle separately checks the same compact
NPC data. Compile retransmit_test.cpp and supply its emitted stub file first.
"""
import argparse
import importlib.util
import json
from pathlib import Path
import struct

from unicorn.x86_const import UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

spec = importlib.util.spec_from_file_location('native_receiver', Path(__file__).with_name('verify-native-room-peer-receive.py'))
native = importlib.util.module_from_spec(spec)
spec.loader.exec_module(native)


class PendingSender(native.NativeReceiver):
    def __init__(self, client, crt, fixture, elapsed, stub=None, mode='adventure', status=3, queued=True):
        self.now, self.sent, self.gate_calls = elapsed - 1, [], []
        self.mode, self.status, self.fixture = mode, status, fixture
        self.compact = bytes.fromhex(fixture['compact'])
        self.raw = native.wrap_batch(bytes.fromhex(fixture['batch']))
        super().__init__(client/'QQTPPP.dll', crt, self.raw, fixture['game_id'])
        self.peer, self.pending, self.parent = native.MAIN+0xa8, native.EXT+0x5000, native.EXT+0x5800
        self.put(self.peer+0x488, struct.pack('<I', self.pending))
        self.put(self.peer+0x448c, struct.pack('<I', int(queued)))
        self.put(self.pending, struct.pack('<I', native.EXT+0x5100))
        self.put(native.EXT+0x5100, struct.pack('<12I', *[native.EXT+0x800+i*16 for i in range(12)]))
        self.put(self.peer+0x43c, struct.pack('<I', self.parent))
        self.put(self.parent, struct.pack('<I', native.EXT+0x5900))
        self.put(native.EXT+0x5900, struct.pack('<8I', *[native.EXT+0xa00+i*16 for i in range(8)]))
        self.put(native.EXT+0x5200, self.compact)
        if stub is not None:
            self.put(native.EXT+0x6000, stub)
            self.put(0x1000547d, b'\xe9'+struct.pack('<I', (native.EXT+0x6000-0x10005482)&0xffffffff)+b'\x90'*7)

    def hook(self, uc, address, size, data):
        if address in self.imports and self.imports[address][1] == 'GetTickCount':
            self.ret(self.now)
        elif native.EXT+0x800 <= address <= native.EXT+0x8b0:
            index = (address-native.EXT-0x800)//16
            if index == 0:
                self.ret(self.status)
            elif index == 1:
                pointer, length = self.words(uc.reg_read(UC_X86_REG_ESP)+4, 2)
                self.put(pointer, struct.pack('<I', native.EXT+0x5200))
                self.put(length, struct.pack('<I', len(self.compact)))
                self.ret(0, 8)
            elif index == 2:
                self.ret(1, 4)
            elif index == 5:
                self.ret(0, 4)
            elif index == 11:
                self.ret(0)
            else:
                raise AssertionError(f'unexpected pending method {index}')
        elif native.EXT+0xa00 <= address <= native.EXT+0xa70:
            index = (address-native.EXT-0xa00)//16
            if index == 4:
                self.ret(self.fixture['game_id'] & 255)
            elif index == 7:
                args = self.words(uc.reg_read(UC_X86_REG_ESP)+4, 4)
                assert args[2] <= 900
                self.sent.append(bytes(uc.mem_read(args[3], args[2])))
                self.ret(0, 16)
            else:
                raise AssertionError(f'unexpected parent method {index}')
        elif address == native.EXT+0x7000:
            args = self.words(uc.reg_read(UC_X86_REG_ESP)+4, 3)
            assert args == (self.pending, self.now+1, self.now+1), f'corrupted native ABI: {args}'
            self.gate_calls.append(args)
            # C++ policy/lease/concurrency tests execute the real decision.
            # This callback boundary isolates its true/false x86 branches.
            delay = 250 if self.mode == 'adventure' else 3000
            self.ret(int(args[1] >= delay))
        else:
            super().hook(uc, address, size, data)

    def send(self):
        stack = native.STACK+0xf0000
        self.put(stack, struct.pack('<I', native.STOP))
        self.u.reg_write(UC_X86_REG_ESP, stack)
        self.u.reg_write(UC_X86_REG_ECX, self.peer)
        self.u.emu_start(0x10005407, native.STOP, timeout=5000000, count=100000)
        assert self.u.reg_read(UC_X86_REG_EIP) == native.STOP
        assert self.u.reg_read(UC_X86_REG_ESP) == stack+4
        if self.sent:
            expected = struct.pack('>BBHHBHH', 1, self.fixture['game_id'] & 255, 0, 0, 0, 1, len(self.compact))+self.compact
            assert self.sent == [expected], 'retry altered NPC bytes, message order, indices or ACK header'


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-dir', type=Path, required=True)
    parser.add_argument('--crt', type=Path, default=Path('C:/Windows/SysWOW64/msvcrt.dll'))
    parser.add_argument('--fixtures', type=Path, required=True)
    parser.add_argument('--stub', type=Path, required=True)
    parser.add_argument('--report', type=Path, required=True)
    args = parser.parse_args()
    stub = args.stub.read_bytes()
    fixtures = json.loads(args.fixtures.read_text(encoding='utf8'))
    results = []
    for fixture in fixtures:
        for elapsed in (249, 250, 2999, 3000):
            for patched in (False, True):
                sender = PendingSender(args.client_dir, args.crt, fixture, elapsed, stub if patched else None)
                sender.send()
                assert bool(sender.sent) == (elapsed >= (250 if patched else 3000))
                results.append(dict(name=fixture['name'], elapsed=elapsed, patched=patched, sends=len(sender.sent), passed=True))
        for mode in ('competitive', 'practice', 'expired', 'cooldown'):
            sender = PendingSender(args.client_dir, args.crt, fixture, 250, stub, mode=mode)
            sender.send()
            assert not sender.sent
            results.append(dict(name=fixture['name'], mode=mode, sends=0, passed=True))
        for status in (0, 1, 2):
            sender = PendingSender(args.client_dir, args.crt, fixture, 3000, stub, status=status)
            sender.send()
            assert not sender.sent and not sender.gate_calls
            results.append(dict(name=fixture['name'], pending_status=status, sends=0, passed=True))
        sender = PendingSender(args.client_dir, args.crt, fixture, 3000, stub, queued=False)
        sender.send()
        assert not sender.sent and not sender.gate_calls
        results.append(dict(name=fixture['name'], empty_pending_queue=True, passed=True))
        receiver = native.NativeReceiver(args.client_dir/'QQTPPP.dll', args.crt, sender.raw, fixture['game_id'])
        receiver.receive(sender.raw)
        assert len(receiver.deliveries) == 1 and receiver.deliveries[0]['compact'] == fixture['compact']
        results.append(dict(name=fixture['name'], native_receive=True, passed=True))
    report = dict(passed=True, cases=results, qqtppp_sha256=native.PPP_SHA,
                  limits='Offline sender selection/serialization and separate receiver boundary; no native ACK lifecycle, actual scene, public packet loss, or load acceptance.')
    args.report.parent.mkdir(parents=True, exist_ok=True)
    args.report.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf8')
    print(json.dumps(dict(passed=True, cases=len(results), report=str(args.report)), ensure_ascii=False))


if __name__ == '__main__':
    main()

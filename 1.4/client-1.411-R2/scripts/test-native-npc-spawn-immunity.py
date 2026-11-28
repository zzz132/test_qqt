"""Owned fixture for NPC spawn immunity + read-only retail pin verification.

Compiles and runs native/qqt-features/npc_spawn_immunity_test.cpp with the project
x86 compiler, then checks the reviewed instruction/vtable pins and the
single-creation-site claim directly in a supplied Client.exe. No game, server,
desktop control or installation is used. The image supplies Layout/Plan data;
the fixture also executes the original Protect existing-effect branch in its
own two small fixed allocations, without loading the game as a module.
"""
import argparse
import hashlib
import json
import struct
import subprocess
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
NATIVE = ROOT / 'native/qqt-features'


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


class Image:
    def __init__(self, path):
        self.data = path.read_bytes()
        self.path = path
        pe = struct.unpack_from('<I', self.data, 0x3c)[0]
        self.base = struct.unpack_from('<I', self.data, pe + 24 + 28)[0]
        sections = struct.unpack_from('<H', self.data, pe + 6)[0]
        table = pe + 24 + struct.unpack_from('<H', self.data, pe + 20)[0]
        self.sections = []
        for index in range(sections):
            at = table + index * 40
            vsize, virtual, rsize, raw = struct.unpack_from('<IIII', self.data, at + 8)
            self.sections.append((self.data[at:at + 8].rstrip(b'\0').decode('latin1'),
                                  virtual, vsize, raw, rsize))

    def offset(self, va):
        rel = va - self.base
        for _, virtual, vsize, raw, rsize in self.sections:
            if virtual <= rel < virtual + max(vsize, rsize):
                return raw + rel - virtual
        return None

    def bytes(self, va, size):
        at = self.offset(va)
        return None if at is None else self.data[at:at + size]

    def dword(self, va):
        raw = self.bytes(va, 4)
        return None if raw is None else struct.unpack('<I', raw)[0]

    def callers(self, target):
        hits = []
        for _, virtual, vsize, raw, rsize in self.sections:
            for at in range(raw, raw + rsize - 4):
                if self.data[at] != 0xe8:
                    continue
                rel = struct.unpack_from('<i', self.data, at + 1)[0]
                if self.base + virtual + (at - raw) + 5 + rel == target:
                    hits.append(self.base + virtual + (at - raw))
        return sorted(hits)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--compiler', type=Path, required=True)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    output = args.output.resolve()
    output.mkdir(parents=True, exist_ok=True)

    exe = output / 'npc-spawn-immunity-test.exe'
    build = [str(args.compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror',
             '-static', '-municode', '-Wl,--image-base,0x20000000,--disable-dynamicbase',
             str(NATIVE / 'npc_spawn_immunity_test.cpp'), '-o', str(exe),
             '-luser32', '-ladvapi32', '-lbcrypt']
    compiled = subprocess.run(build, capture_output=True, timeout=300)
    (output / 'fixture.build.log').write_bytes(compiled.stdout + compiled.stderr)
    if compiled.returncode:
        raise SystemExit((compiled.stdout + compiled.stderr).decode('utf-8', 'replace'))
    setup_failures = []
    for _ in range(20):
        fixture = subprocess.run([str(exe), str(args.client)], capture_output=True, timeout=120)
        log = fixture.stdout + fixture.stderr
        # Windows can reserve the required retail addresses before wmain.
        # Retry allocation failures only, before any feature assertions ran.
        if not fixture.returncode or log.strip() not in (
                b'FAIL own fixed Protect region (no skip)',
                b'FAIL own fixed CurrentGame region (no skip)'):
            break
        setup_failures.append(log.decode('utf-8', 'replace').strip())
    (output / 'fixture.run.log').write_bytes(log)
    if fixture.returncode:
        raise SystemExit(log.decode('utf-8', 'replace'))

    image = Image(args.client)
    checks = []

    def expect(va, expected, name):
        got = image.bytes(va, len(expected))
        checks.append({'name': name, 'va': hex(va), 'expected': expected.hex(),
                       'got': None if got is None else got.hex(),
                       'passed': got == expected})

    rel = image.bytes(0x5fd051, 5)
    call_target = None
    if rel and rel[0] == 0xe8:
        call_target = 0x5fd051 + 5 + struct.unpack('<i', rel[1:])[0]
    checks.append({'name': 'spawn site calls the CNPCActor factory', 'va': '0x5fd051',
                   'expected': '0x5cb43c', 'got': None if call_target is None else hex(call_target),
                   'passed': call_target == 0x5cb43c})
    expect(0x5fd048, bytes.fromhex('5053e8'), 'push record; push world; call buildRecord')
    expect(0x5fd056, bytes.fromhex('8bf8'), 'caller keeps the created actor in EDI')
    expect(0x5cb4b3, bytes.fromhex('c9c20800'), 'factory is __stdcall ret 8')
    expect(0x5c8253, bytes.fromhex('68ae0500008d4614ff750850e84c7e0500'),
           'scene constructor copies GAME_BEGIN to game+0x14')
    expect(0x5c852c, bytes.fromhex('e878c20200598986a44e0000'),
           'scene initialization stores the native rule at game+0x4ea4')

    slot = image.dword(0x7a1fac)
    checks.append({'name': 'NPC vtable+0x58 is the absolute-HP writer', 'va': '0x7a1fac',
                   'expected': '0x87c8fd', 'got': None if slot is None else hex(slot),
                   'passed': slot == 0x87c8fd})
    expect(0x602113, bytes.fromhex('0fb74e0b8b0383c40c518bcbff5058'),
           '10F4 handler pushes packet HP then calls vtable+0x58')
    expect(0x5aa8e8, bytes.fromhex('558bec518b81e0000000'), 'pinned HP getter layout')
    npc_vtable = image.dword(0x7a1f54)
    checks.append({'name': 'CNPCActor vtable identity', 'va': '0x7a1f54',
                   'expected': '0x5ba6a6', 'got': None if npc_vtable is None else hex(npc_vtable),
                   'passed': npc_vtable == 0x5ba6a6})

    ctor_callers = image.callers(0x5ba4f2)
    factory_callers = image.callers(0x5cb43c)
    checks.append({'name': 'single CNPCActor constructor callsite', 'va': '0x5ba4f2',
                   'expected': '0x5cb477', 'got': ','.join(hex(x) for x in ctor_callers),
                   'passed': ctor_callers == [0x5cb477]})
    checks.append({'name': 'single map/NPC creation callsite', 'va': '0x5cb43c',
                   'expected': '0x5fd051', 'got': ','.join(hex(x) for x in factory_callers),
                   'passed': factory_callers == [0x5fd051]})

    failed = [c['name'] for c in checks if not c['passed']]
    receipt = {
        'passed': not failed,
        'scope': 'owned x86 fixture + read-only instruction/vtable pins; no game, server or install',
        'client': str(args.client), 'client_sha256': sha(args.client),
        'fixture_source_sha256': {
            'native/qqt-features/npc_spawn_immunity.h': sha(NATIVE / 'npc_spawn_immunity.h'),
            'native/qqt-features/npc_spawn_immunity_test.cpp':
                sha(NATIVE / 'npc_spawn_immunity_test.cpp'),
            'native/qqt-features-adapted/features.cpp':
                sha(ROOT / 'native/qqt-features-adapted/features.cpp'),
        },
        'fixture_output': log.decode('utf-8', 'replace'),
        'fixture_setup_failures': setup_failures,
        'checks': checks,
        'failed': failed,
    }
    (output / 'receipt.json').write_text(json.dumps(receipt, indent=2) + '\n', 'utf-8')
    print(log.decode('utf-8', 'replace'), end='')
    for check in checks:
        print(('PASS ' if check['passed'] else 'FAIL ') + check['name'] +
              ' expected=' + check['expected'] + ' got=' + str(check['got']))
    raise SystemExit(0 if not failed else 2)


if __name__ == '__main__':
    main()

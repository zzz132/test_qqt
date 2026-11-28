"""Execute the retained Client's PVE spawn consumer in an isolated x86 emulator.

Never starts or attaches to the game. Real free-pool selection, PVE roster
iteration, grid-cell setters and pixel-position stores execute unchanged.
Only allocation, containers, sprite notification and item registration are
replaced by bounded in-memory fixture callbacks; no gameplay/render claim.
"""
import argparse
import hashlib
import json
from pathlib import Path
import struct
import sys

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / 'build-assets/pytools'))
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_EBX, UC_X86_REG_ECX, UC_X86_REG_EDX
from unicorn.x86_const import UC_X86_REG_EIP, UC_X86_REG_ESI, UC_X86_REG_EDI, UC_X86_REG_ESP, UC_X86_REG_EBP
import pefile

EXPECTED_CLIENT = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
ARENA, STACK, STOP = 0x2000000, 0x3000000, 0x20f0000
MAP, MANAGER, BEGIN, CELLS = ARENA, ARENA+0x10000, ARENA+0x20000, ARENA+0x25000


class NativeSpawn:
    def __init__(self, path):
        raw = path.read_bytes()
        assert hashlib.sha256(raw).hexdigest() == EXPECTED_CLIENT
        pe = pefile.PE(data=raw)
        assert pe.OPTIONAL_HEADER.ImageBase == 0x400000
        image = pe.get_memory_mapped_image()
        # The native PVE start/time initializer calls the exact player loop.
        call = pe.get_data(0x608fac-0x400000, 5)
        assert call[0] == 0xe8 and 0x608fb1+struct.unpack('<i', call[1:])[0] == 0x5b6e07
        self.uc = Uc(UC_ARCH_X86, UC_MODE_32)
        self.uc.mem_map(0x400000, (len(image)+4095)//4096*4096)
        self.uc.mem_write(0x400000, image)
        self.uc.mem_map(ARENA, 0x100000)
        self.uc.mem_map(STACK, 0x20000)
        self.uc.hook_add(UC_HOOK_CODE, self.hook)

    def u32(self, address):
        return struct.unpack('<I', self.uc.mem_read(address, 4))[0]

    def put(self, address, value):
        self.uc.mem_write(address, struct.pack('<I', value))

    def ret(self, arguments=0, value=0):
        sp = self.uc.reg_read(UC_X86_REG_ESP)
        self.uc.reg_write(UC_X86_REG_EAX, value)
        self.uc.reg_write(UC_X86_REG_ESP, sp+4+arguments)
        self.uc.reg_write(UC_X86_REG_EIP, self.u32(sp))

    def hook(self, uc, address, size, _):
        sp = uc.reg_read(UC_X86_REG_ESP)
        if address == 0x5bd690:  # vector push_back: store the real selected cell
            self.pool.append(tuple(struct.unpack('<hh', uc.mem_read(self.u32(sp+4), 4))))
            self.ret(4)
        elif address == 0x5cb087:  # actor allocation; preserve received identity/role
            _, manager, player, role, team, points = struct.unpack('<6I', uc.mem_read(sp, 24))
            assert manager == MANAGER
            pointer = ARENA+0x30000+len(self.actors)*0x1000
            actor = {'PlayerID': player & 0xffff, 'RoleID': role & 0xff,
                     'TeamID': team & 0xff, 'ExtPoint': points, 'pointer': pointer}
            self.actors.append(actor)
            self.put(pointer+0x3fc, MANAGER)
            uc.mem_write(pointer+0x328, struct.pack('<H', actor['PlayerID']))
            self.ret(20, pointer)
        elif address == 0x5cb310:  # resolve the just-created actor
            self.ret(value=uc.reg_read(UC_X86_REG_ECX))
        elif address in (0x5b6810, 0x5bd44e, 0x40a66e):
            # Actor registration, pointer-vector append and move notification.
            self.ret(4)
        elif address == 0x5b9642:  # active-item registration
            self.ret(12)
        elif address == 0x5b514e:  # sprite-only position notification
            self.ret(8)

    def execute(self, start, stop):
        self.uc.emu_start(start, stop, count=1_000_000)
        assert self.uc.reg_read(UC_X86_REG_EIP) == stop, 'native instruction bound reached'

    def place(self, players, cells):
        self.uc.mem_write(ARENA, bytes(0x80000))
        self.uc.mem_write(STACK, bytes(0x20000))
        self.pool, self.actors = [], []
        group_a, group_b = cells[::2], cells[1::2]
        self.put(MAP+0x363c, len(group_a))
        self.put(MAP+0x3660, len(group_b))
        for offset, group in ((0x3640, group_a), (0x3664, group_b)):
            for index, cell in enumerate(group):
                self.uc.mem_write(MAP+offset+4*index, struct.pack('<hh', *cell))
        sp = STACK+0xf000
        self.uc.mem_write(sp, struct.pack('<II', STOP, ARENA+0x28000))
        self.uc.reg_write(UC_X86_REG_ECX, MAP)
        self.uc.reg_write(UC_X86_REG_ESP, sp)
        self.execute(0x5c18e2, STOP)
        assert self.pool == cells, 'actual native free pool changed its cell order'
        for index, cell in enumerate(self.pool):
            self.uc.mem_write(CELLS+index*4, struct.pack('<hh', *cell))
        self.put(MANAGER+0x3b7c, 32)
        self.put(MANAGER+0x3b78, 32)
        self.uc.mem_write(BEGIN+0x12, bytes([len(players)]))
        for index, player in enumerate(players):
            record = struct.pack('<HBBIIB', player['PlayerID'], player['RoleID'], player['TeamID'],
                                 player.get('DelayTime', 0), player.get('ExtPoint', 0), 0)
            self.uc.mem_write(BEGIN+0x13+index*0x49, record+bytes(60))
        frame = STACK+0x10000
        self.put(frame+8, BEGIN)
        self.put(frame-0x1c, CELLS)
        self.uc.reg_write(UC_X86_REG_EBP, frame)
        self.uc.reg_write(UC_X86_REG_ESP, frame-0x100)
        self.uc.reg_write(UC_X86_REG_ESI, MANAGER)
        self.uc.reg_write(UC_X86_REG_EDI, BEGIN)
        self.uc.reg_write(UC_X86_REG_EBX, 0)
        self.uc.reg_write(UC_X86_REG_EDX, len(players))
        self.execute(0x5b6eab, 0x5b6f79)
        assert len(self.actors) == len(players)
        result = {}
        for index, actor in enumerate(self.actors):
            pointer = actor.pop('pointer')
            cell = tuple(struct.unpack('<hh', self.uc.mem_read(pointer+0x470, 4)))
            pixels = tuple(struct.unpack('<ff', self.uc.mem_read(pointer+0x338, 8)))
            assert cell == cells[index]
            assert pixels == (float(cell[1]*40+20), float(cell[0]*40+20))
            expected = players[index]
            for key in ('PlayerID', 'RoleID', 'TeamID', 'ExtPoint'):
                assert actor[key] == expected.get(key, 0), (key, actor, expected)
            result[actor['PlayerID']] = dict(actor, cell=cell, pixels=pixels)
        return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--wire-fixtures', type=Path, required=True)
    parser.add_argument('--out', type=Path, required=True)
    args = parser.parse_args()
    native = NativeSpawn(args.client / 'Client.exe')
    cells = [(1,1),(13,13),(1,13),(13,1),(7,1),(7,13),(1,7),(13,7)]
    cases = json.loads(args.wire_fixtures.read_text(encoding='utf-8-sig'))
    result = []
    for case in cases:
        before = native.place(case['Before'], cells)
        after = native.place(case['After'], cells)
        assert set(before) == set(after)
        for player_id in before:
            assert before[player_id]['RoleID'] == after[player_id]['RoleID']
        assert before[1]['cell'] != after[1]['cell'], 'staff remains at native first spawn'
        result.append({'label': case['Label'], 'identity': case['Identity'],
                       'staff_before': before[1], 'staff_after': after[1]})
    for count in range(2, 9):
        players = [dict(PlayerID=i+1, RoleID=i+1, TeamID=1, ExtPoint=i*100) for i in range(count)]
        before = native.place(players, cells)
        after = native.place(players[1:]+players[:1], cells)
        assert all(before[i]['cell'] != after[i]['cell'] for i in before)
    report = {'status': 'ACTUAL_NATIVE_PVE_SPAWN_COORDINATE_STORES_PASS',
              'client_sha256': EXPECTED_CLIENT, 'server_wire_fixture_cases': result,
              'additional_roster_sizes': list(range(2,9)),
              'validated_pve_call_site': '0x608FAC -> 0x5B6E07',
              'executed_native_functions': ['0x5C18E2',
                                         '0x5B6EAB..0x5B6F79', '0x5AD5E1', '0x5AD322'],
              'allocation_container_registration_and_sprite_stubs': True,
              'native_grid_and_pixel_position_stores_executed': True,
              'game_started_or_attached': False, 'live_render_or_multiplayer_verified': False}
    args.out.write_text(json.dumps(report, ensure_ascii=False, indent=2)+'\n', encoding='utf-8')
    print('PASS: actual retained x86 PVE consumer changes grid/pixel spawns; role/player identity remains unchanged')


if __name__ == '__main__':
    main()

"""Read-only original-client ABI proof and embedded Python 2.3 test source.

Only the original getter callers run in an isolated x86 emulator. COM lookup,
the getter and memset are explicit fixture boundaries. No DLL initializer,
game process, installed client, account or network is run.
"""
import argparse
import hashlib
import importlib.util
import json
import pathlib
import struct
import xml.etree.ElementTree as ET

import pefile
from unicorn import Uc, UC_ARCH_X86, UC_MODE_32, UC_HOOK_CODE
from unicorn.x86_const import UC_X86_REG_EAX, UC_X86_REG_ECX, UC_X86_REG_EIP, UC_X86_REG_ESP

ROOT = pathlib.Path(__file__).resolve().parent.parent
DATA, STACK = 0x03000000, 0x02000000
ROOT_OBJECT, ROOT_TABLE, ROOM_OBJECT, ROOM_TABLE = DATA, DATA+0x1000, DATA+0x2000, DATA+0x3000
ACTOR, OUTPUT, RESOLVE, GETTER, STOP = DATA+0x4000, DATA+0x5000, DATA+0xa000, DATA+0xb000, DATA+0xc000


def original_abi(client_root):
    source = client_root / 'Client.exe'
    raw = source.read_bytes()
    pe = pefile.PE(data=raw)
    image = pe.get_memory_mapped_image()
    base = pe.OPTIONAL_HEADER.ImageBase
    assert base == 0x400000
    signatures = {0x54cd50: '558bec83ec5c', 0x54cdb4: 'ff9210030000',
        0x54cdce: 'b9060000008d75e8', 0x5a85af: '558bec51',
        0x5a85e2: 'ff9110030000', 0x602f9b: 'b898cd6500',
        0x79a908: '17f77360b7859b428f5a91a5a546018e'}
    for address, expected in signatures.items():
        pattern = bytes.fromhex(expected)
        assert image[address-base:address-base+len(pattern)] == pattern, hex(address)
    assert struct.unpack_from('<f', image, 0x7a1f30-base)[0] == 100.0
    u = Uc(UC_ARCH_X86, UC_MODE_32)
    u.mem_map(base, (pe.OPTIONAL_HEADER.SizeOfImage+4095) & ~4095)
    u.mem_write(base, image)
    u.mem_map(DATA, 0x10000)
    u.mem_map(STACK, 0x10000)
    def put(address, value):
        u.mem_write(address, struct.pack('<I', value))
    def get(address):
        return struct.unpack('<I', u.mem_read(address, 4))[0]
    def ret(pop, value):
        sp = u.reg_read(UC_X86_REG_ESP)
        u.reg_write(UC_X86_REG_EAX, value)
        u.reg_write(UC_X86_REG_EIP, get(sp))
        u.reg_write(UC_X86_REG_ESP, sp+4+pop)
    put(0x7faf04, ROOT_OBJECT)
    put(ROOT_OBJECT, ROOT_TABLE)
    put(ROOT_TABLE+0x14, RESOLVE)
    put(ROOM_OBJECT, ROOM_TABLE)
    put(ROOM_TABLE+0x310, GETTER)
    state = {}
    def hook(uc, address, size, data):
        sp = u.reg_read(UC_X86_REG_ESP)
        if address == RESOLVE:
            assert get(sp+4) == ROOT_OBJECT and get(sp+8) == 0x79a908
            put(get(sp+12), ROOM_OBJECT)
            ret(12, 0)
        elif address == GETTER:
            assert get(sp+4) == ROOM_OBJECT and get(sp+8) == state['projection']
            state['output'] = get(sp+12)
            u.mem_write(state['output'], state['data'])
            ret(12, 0)
        elif address == 0x62006c:
            target, value, length = get(sp+4), get(sp+8), get(sp+12)
            u.mem_write(target, bytes([value])*length)
            ret(0, target)  # cdecl memset: caller pops arguments
        elif address == STOP:
            uc.emu_stop()
    u.hook_add(UC_HOOK_CODE, hook)
    rows = list(ET.parse(ROOT/'configs/adventure-progression.xml').getroot())
    tested_levels = (0, 9, 10, 31, 35, 40)
    for current in tested_levels:
        row = rows[current].attrib
        data = struct.pack('<3If2I', current, int(row['bombpow']), int(row['bombnum']),
            float(row['resspeed']), int(row['hp']), int(row['speed']))
        projection = int(row['point']) if current <= 30 else 428326799+(current-30)*100000000
        state.update(projection=projection, data=data)
        initial_sp = STACK+0x8000
        for entry, args, destination, popped in (
                (0x54cd50, [OUTPUT, state['projection']], OUTPUT, 4),
                (0x5a85af, [state['projection']], ACTOR+0x2ec, 8)):
            u.mem_write(initial_sp, struct.pack('<'+'I'*(1+len(args)), STOP, *args))
            u.mem_write(destination, b'\xcc'*24)
            u.reg_write(UC_X86_REG_ECX, ACTOR)
            u.reg_write(UC_X86_REG_ESP, initial_sp)
            u.emu_start(entry, STOP, count=1000)
            assert u.reg_read(UC_X86_REG_EIP) == STOP
            assert u.reg_read(UC_X86_REG_ESP) == initial_sp+popped
            assert bytes(u.mem_read(destination, 24)) == data
            if entry == 0x54cd50:
                assert u.reg_read(UC_X86_REG_EAX) == OUTPUT
            else:
                assert state['output'] == ACTOR+0x2ec
    return {'client_sha256': hashlib.sha256(raw).hexdigest(),
        'original_getter_callers': ['Python 24-byte struct return at 0x54cd50',
            'gameplay actor stats +0x2ec at 0x5a85af'],
        'same_resolved_interface_guid': '6073f717-85b7-429b-8f5a-91a5a546018e',
        'virtual_reader_slot': '0x310', 'native_percentage_scale': 100,
        'emulated_levels': list(tested_levels)}


def python23_script(path):
    spec = importlib.util.spec_from_file_location('patch', ROOT/'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    script = 'assert qqtfeatures.adventure_progress_ready() == 0\nassert qqtfeatures.adventure_notice_ready() == 0\n'
    for module in ('uiMain', 'uiSelRoom', 'uiSelSect', 'uiRoom', 'uiGame', 'uiShop', 'uiLogin', 'uiLogo'):
        payload = patch.payload_for(ROOT/'scripts/feature-ui'/('%s.py' % module)).decode('ascii')
        script += 'compile(%r, %r, "exec")\n' % (payload, module)
    fragment = (ROOT/'scripts/feature-ui/adventure_progress_fragment.py').read_text(encoding='utf-8')
    fragment = fragment.replace('coding: utf-8', 'coding: ascii').encode('gbk')
    fragment = ''.join(chr(byte) if byte < 128 else '\\x%02x' % byte for byte in fragment)
    script += '''
class Info: pass
detail = Info()
detail.m_dwFriendUin = 1000001
detail.m_stGameInfo = Info()
detail.m_stGameInfo.m_dwExtPoint = 1428326799
texts = {}
rects = {}
qqtNativeFeatures = qqtfeatures
uiPlayerInfoDlg = 'UI.profile'
uiPveInfoDlg = 'UI.pve'
def Win_IsVisible(path): return 1
def GetPlayerDetail(): return detail
def GetPVEData(value):
    data = Info()
    data.m_unLevel = 40
    data.m_unBombNum = 9
    return data
def Win_SetText(path, text): texts[path] = text
def Win_SetDrawTexRect(path, *rect): rects[path] = rect
'''
    script += 'exec %r\n' % fragment
    server_name = ''.join('\\x%02x' % byte for byte in '系统'.encode('gbk'))
    script += "assert qqtReceiveAdventureProgress('%s', 0, 'QQT_ADVENTURE_PROGRESS|1000001|10000000000000|1428326799|40|47195712785|10000000000000') == 1\n" % server_name
    script += '''assert texts['UI.pve.pveCourage'] == '10000000000000'
assert texts['UI.pve.pveLevelLabel'] == '40'
assert rects['UI.pve.pveLevel'] == (0, 0, 118, 12)
assert rects['UI.pve.pveBomb'] == (0, 0, 118, 12)
'''
    # Migration sample: records from before the cap change keep their exact
    # 47195712785 balance and still pass the same enforced floor.
    script += "assert qqtReceiveAdventureProgress('%s', 0, 'QQT_ADVENTURE_PROGRESS|1000001|47195712785|1428326799|40|47195712785|47195712785') == 1\n" % server_name
    script += '''assert texts['UI.pve.pveCourage'] == '47195712785'
'''
    script += "assert qqtReceiveAdventureProgress('%s', 0, 'QQT_ADVENTURE_PROGRESS|1000001|-47195712785|0|0|0|572') == 1\n" % server_name
    script += '''assert texts['UI.pve.pveCourage'] == '-47195712785'
print 'PASS: embedded Python 2.3 compiles all 8 UI payloads and displays exact 40-level courage '
print '      (10000000000000), the old-cap migration record and the -47195712785 debt floor.'
'''
    script += '''
class Widget: pass
class Static: pass
TVScroll = TScrollBtn = TButton = TLabel = Widget
dt_center = dt_vcenter = 0
UI = Info()
UI.children = Info()
UI.children.playerInfoDlg = Info()
UI.children.playerInfoDlg.children = Info()
UI.children.playerInfoDlg.children.pveInfoDlg = Info()
UI.children.playerInfoDlg.children.pveInfoDlg.children = Info()
sent = []
position = 0
def GetLocalUin(): return 1000001
def Win_GetCurScreen(): return 'selRoom'
def Win_ShowWidget(*args): pass
def Win_EnableWidget(*args): pass
def Win_SetRange(*args): pass
def Win_SetScrollPos(path, value):
    global position
    position = value
    qqtAdventureTierMoved()
def Win_GetPos(path): return position
def SectionChat(destination, message): sent.append(message)
def RoomChat(destination, message): sent.append(message)
def qqtAdventureNoticeReady(): return 1
def GetPVEData(value):
    data = Info()
    data.m_unLevel = 9
    return data
detail.m_stGameInfo.m_dwExtPoint = 96000
'''
    for name in ('adventure_tier_data.py', 'adventure_tier_fragment.py'):
        raw = (ROOT/'scripts/feature-ui'/name).read_text(encoding='utf-8').replace('coding: utf-8', 'coding: ascii').encode('gbk')
        payload = ''.join(chr(byte) if byte < 128 else '\\x%02x' % byte for byte in raw)
        script += 'exec %r\n' % payload
    script += 'qqtUpdateAdventureTierProfile()\n'
    script += "assert qqtReceiveAdventureTier('%s', 0, 'QQT_ADVENTURE_TIER|1000001|-1|9|9|0') == 1\n" % server_name
    script += '''position = 10
qqtAdventureTierMoved()
assert position == 9
assert texts['UI.pve.pveLife'] == '1400'
qqtAdventureTierApply(0)
assert sent[-1] == '/qqt pve-tier 9'
'''
    script += "assert qqtReceiveAdventureTier('%s', 0, 'QQT_ADVENTURE_TIER|1000001|-1|10|10|0') == 1\n" % server_name
    script += '''position = 9
qqtAdventureTierMoved()
qqtAdventureTierApply(0)
assert sent[-1] == '/qqt pve-tier 9'
assert texts['UI.pve.pveLife'] == '1400'
assert rects['UI.pve.pveBomb'] == (0, 0, 65, 12)
assert rects['UI.pve.pvePower'] == (0, 0, 37, 12)
assert rects['UI.pve.pveSpeed'] == (0, 0, 59, 12)
print 'PASS: embedded Python 2.3 clamps 1400-to-1700 and permits the whole 1700-to-1400 tier.'
'''
    path.write_text(script, encoding='ascii', newline='\n')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client_root', type=pathlib.Path)
    parser.add_argument('--output', type=pathlib.Path)
    parser.add_argument('--python23-script', type=pathlib.Path)
    args = parser.parse_args()
    report = original_abi(args.client_root)
    if args.output:
        args.output.write_text(json.dumps(report, indent=2)+'\n', encoding='utf-8')
    if args.python23_script:
        python23_script(args.python23_script)
    print('PASS: original x86 profile and gameplay callers use the same stdcall PVE reader / 24-byte data; percentage is 0..100')

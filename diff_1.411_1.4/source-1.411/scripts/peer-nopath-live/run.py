"""Bounded dual-client NoPath observation harness for formal 1.31.
This is a new test driver, not a product change.  It reuses the reviewed
room/login/server helpers from scripts/peer-autonomy-live/run.py but changes
the two important boundaries for this round:
  * the "baseline" variant is the installed formal 1.31 pair
    qqtfeatures.pyd af40319b... + qqt-launcher-core.exe dc2cf95... (not D42);
  * a candidate pyd/core pair is admitted only through an explicit Root
    manifest that pins both full SHA-256 values, sizes, PE/symbol/RVA checks
    and the diagnostic record layout.
The own native-lab initially contains D42/3d8ce8e1.  That pair is the
"restored" state, not this round's baseline.  Every case installs the selected
pair into the owned host/guest copies and restores the exact original pair
after the case.  No released package, formal client, formal server or player
database is written.
Raw pointers never leave the collector.  Records are grouped in memory by the
full tuple (game, entity, controller, id) and exported with an anonymous
identity token plus a scene generation.  The collector also samples the
existing read_context/read_target_context allowlist about every 100 ms and
labels those events as asynchronous.
The optional movement path uses only a standard Win32 directed message to the
owned process's own window class:
  Client.exe (fixed base 0x400000) registers window class "QQTangWinClass"
  with WNDCLASS.lpfnWndProc = 0x623800 (registration at 0x42B4A7).  Its window
  proc dispatches WM_KEYDOWN/WM_KEYUP to 0x435C40, which calls 0x435AF0
  (CInput::SetKeyDown) with the virtual-key code and down flag.  This checked
  message -> SetKeyDown chain supports the tool's directed-message approach;
  other input paths are not exhaustively excluded.  The import table has no
  GetKeyboardState/GetKeyState and no DirectInputCreateA callsite was found,
  but that is supporting static evidence, not proof of exclusivity.
  The harness reads the registered ANSI class procedure with GetClassLongPtrA
  and requires exactly 0x623800. This is class identity, not a claim about
  the active instance procedure (the pinned scaling module subclasses it).
  Cross-process GWLP_WNDPROC reads may be denied. It then
  PostMessageW()s WM_KEYDOWN/WM_KEYUP to that own window and verifies the
  local actor position (game+0x4B34, floats at +0x338/+0x33C) changed.  It
  never calls SetForegroundWindow, never uses SendInput/keybd_event and never
  sends global input.  The end-to-end movement effect is still reported as
  verified only when the position probe passes.
"""
import argparse
import ctypes
from ctypes import wintypes
from datetime import datetime, timezone
import importlib.util
import json
import math
import os
from pathlib import Path
import re
import shutil
import struct
import subprocess
import sys
import threading
import time
import traceback
TREE = Path(__file__).resolve().parents[2]
WORKSPACE = TREE.parent
LAB = WORKSPACE / 'native-lab'
LEGACY_PATH = TREE / 'scripts' / 'peer-autonomy-live' / 'run.py'
ANALYZE_PATH = Path(__file__).with_name('analyze.py')
DEFAULT_SERVER_PACKAGE = Path(
    r'E:\QQ堂\工作区\版本1.31与旧版禁登-20261112\server-release\打包批次'
    r'\QQTang-Server-1.31-20261112-Formal-PetMood\stage-server'
    r'\QQTang-Server-1.31-20261112-Formal-PetMood')
DEFAULT_NM = Path(r'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\llvm-nm.exe')
DEFAULT_UI_HELPER = LAB / 'tools' / 'qqt-isolated-ui-script.exe'
DEFAULT_BASELINE_MODULE_DIR = Path(
    r'E:\QQ堂\工作区\辅机显示冻结修复-20261113\candidate\paired-final')
ROOT_ADMISSION = Path(
    r'E:\QQ堂\工作区\辅机持续优化-20261114\candidate'
    r'\nopath-pair-v1\ROOT-ADMISSION.json')
CLIENT_SHA = 'dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68'
LOGIN_SHA = '02fe219011471f86d0fe810b4e4db47a67d9104f96e5780e7317552f766917e0'
UI_HELPER_SHA = '03f135f9994b3b075753b85e2942a5391c26a34702436d5a92219e66a52328ab'
# Formal 1.31 installed pair for this round.
BASELINE_PYD_SHA = 'af40319beb94dfb4054fdfdbb47600612d32803da0a99f1238d2e8a1b6c0bb75'
BASELINE_CORE_SHA = 'dc2cf95adf964b033972de01d7aa16711a92ac01a03f60c9b4005838d5084292'
BASELINE_PYD_SIZE = 3045888
BASELINE_CORE_SIZE = 18301952
# The owned lab was restored to this older pair by the previous review.
RESTORED_PYD_SHA = 'd42ae34ccff7ee3e57c29ad44b48e671fd2786c0886a90eaba8c1d707140700c'
RESTORED_CORE_SHA = '3d8ce8e1f4d7feea3456a28a78efd39e8fcd15e623b783cf32b5d2270558c99d'
RESTORED_PYD_SIZE = 3040256
RESTORED_CORE_SIZE = 18301952
KNOWN_OWN_PAIRS = {
    (RESTORED_PYD_SHA, RESTORED_CORE_SHA): 'restored-d42-3d8ce8e1',
    (BASELINE_PYD_SHA, BASELINE_CORE_SHA): 'formal-af40319b-dc2cf95',
}
SCENARIO = 'lost-forest-first-1800'
GAME_TYPE_ADVENTURE = 2
MAP_ID = 1800
CONTINUE_ID = 13
HOST_UIN = 4200001
GUEST_UIN = 4200002
QA_PASSWORD = '123456'
FEATHER_ITEM = 473
FEATHER_INVENTORY = 5
FEATHER_WELCOME_GIFT = 3
CLIENT_BASE = 0x400000
GAME_SLOT = 0x80724c
FRAME_STATE_SYMBOL = 'qqt_practice_frame_timing::state'
FRAME_STATE_BYTES = 64
FRAME_ENABLED = 0
FRAME_THREAD = 4
FRAME_FPS = 40
FRAME_FREQUENCY = 24
QQ_TANG_WINDOW_CLASS = 'QQTangWinClass'
QQ_TANG_WINDOW_PROC = 0x623800
# Private-desktop activation probe.  Static dispatch in the pinned dd27a8
# Client.exe: the 0x623800 cave only handles WM_SIZING/WM_NCCALCSIZE/
# WM_NCHITTEST and tail-jumps every other message to the 0x40F3E9 thunk ->
# 0x42F140.  That procedure routes WM_ACTIVATE (0x0006) to 0x42F605, whose
# WA_ACTIVE branch logs "active" and calls the engine activation path.
# WM_SETFOCUS (0x0007) and WM_ACTIVATEAPP (0x001C) fall through the
# TaskbarCreated check to DefWindowProc (0x42F793 -> 0x42F7B8).  The probe
# therefore posts only WM_ACTIVATE(WA_ACTIVE, 0): the minimal message that
# static source actually needs.  It claims private window-message activation
# only, never OS focus, engine progress or gameplay success.
PRIVATE_ACTIVATION_MESSAGES = ({'name': 'WM_ACTIVATE',
                                'message': 0x0006,
                                'wParam': 0x0001, 'lParam': 0x0000},)
PRIVATE_ACTIVATION_STATIC_BASIS = {
    'client_sha256': CLIENT_SHA,
    'class_proc': '0x623800', 'original_thunk': '0x40F3E9',
    'real_proc': '0x42F140', 'wm_activate_handler': '0x42F605',
    'wm_activate_wa_active_branch': ('0x42F774 logs "active"; SetActive path '
                                     '0x405C7C -> 0x403F6C'),
    'wm_setfocus': 'not handled; 0x42F793 TaskbarCreated check -> DefWindowProc',
    'wm_activateapp': 'not handled; 0x42F793 TaskbarCreated check -> DefWindowProc',
}
WM_KEYDOWN = 0x0100
WM_KEYUP = 0x0101
VK_LEFT, VK_UP, VK_RIGHT, VK_DOWN = 0x25, 0x26, 0x27, 0x28
DEFAULT_MOVE_VKS = (VK_LEFT, VK_UP, VK_RIGHT, VK_DOWN)
HOOK_SITES = (
    (0x5d0a54, 'receive'),
    (0x5abfb7, 'tick'),
    (0x5d0a5b, 'advance'),
    (0x5d09ed, 'align'),
)
DRAW_HOOK_SITE = 0x4063a2
DRAW_SYMBOL = '@_ZL13drawCharacterPvS_@8'
DEFAULT_BRIDGE_SYMBOLS = {
    'receive': 'realSecondaryReceiveTurn',
    'tick': 'realSecondaryTick',
    'advance': 'realSecondaryPlainAdvance',
    'align': 'realSecondaryAlignment',
}
V1_FIELDS = (
    ('sequence', 0, 'u32'), ('kind', 4, 'u32'), ('id', 8, 'u32'),
    ('serial', 12, 'u32'), ('game', 16, 'u32'), ('entity', 20, 'u32'),
    ('sprite', 24, 'u32'), ('controller', 28, 'u32'), ('tick', 32, 'u32'),
    ('native_x', 36, 'i32'), ('native_y', 40, 'i32'), ('x', 44, 'i32'),
    ('y', 48, 'i32'), ('next_x', 52, 'i32'), ('next_y', 56, 'i32'),
    ('mode', 60, 'u32'), ('reason', 64, 'u32'), ('direction', 68, 'u32'),
    ('moving', 72, 'u32'), ('extra_speed', 76, 'u32'),
    ('native_tick', 80, 'u32'), ('revision', 84, 'u32'),
    ('finder_calls', 88, 'u32'), ('mode_changes', 92, 'u32'),
)
REQUIRED_FIELDS = ('sequence', 'kind', 'id', 'serial', 'tick', 'native_x',
                   'native_y', 'x', 'y', 'reason', 'moving')
REASONS = ('moving', 'stopped', 'at_target', 'no_path', 'no_target',
           'bad_speed', 'stale', 'clock_gap', 'explicit', 'stop_grace',
           'spatial_stop', 'stop_boundary')
def load_module(name, path):
    spec = importlib.util.spec_from_file_location(name, path)
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module
legacy = load_module('peer_nopath_legacy_harness', LEGACY_PATH)
analyze = load_module('peer_nopath_analyzer', ANALYZE_PATH)
# Small fail-closed target/desktop decision layer for the movement probe.  It
# performs no Win32 call itself; run.py injects the already-verified probes.
private_input = load_module('peer_nopath_private_input_guard',
                             Path(__file__).with_name('private_input_guard.py'))
smoke = legacy.smoke
autonomy = legacy.autonomy
diagnostics = legacy.diagnostics
require = legacy.require
read_json = legacy.read_json
write_json = legacy.write_json
sha256 = legacy.sha256
utc_now = legacy.utc_now
utc_stamp = legacy.utc_stamp
wait_until = legacy.wait_until
# --- layout/manifest admission ---------------------------------------------
def resolve_symbol(nm, pyd, name):
    """Resolve one symbol by exact demo name or unique nm substring.
    The frozen module is built by llvm-mingw; local bridge symbols appear as
    '@_ZL24realSecondaryReceiveTurnjjji@16', while export-like names appear
    plainly.  A friendly name is accepted only when it occurs in exactly one
    defined symbol line.  We never accept a guessed RVA from a manifest.
    """
    text = subprocess.run([str(nm), '--defined-only', '--demangle', str(pyd)],
                          check=True, capture_output=True, text=True,
                          timeout=30).stdout
    found = []
    for line in text.splitlines():
        parts = line.split()
        if len(parts) < 3:
            continue
        address, kind, symbol = parts[0], parts[1], ' '.join(parts[2:])
        if not re.fullmatch(r'[0-9a-fA-F]+', address) or kind not in 'tTdDbBrR':
            continue
        if symbol == name or name in symbol:
            found.append((int(address, 16), symbol))
    require(len(found) == 1,
            'symbol %s must resolve exactly once (got %d)' % (name, len(found)))
    return found[0]
def _manifest_hash(value, label):
    require(isinstance(value, str) and re.fullmatch(r'[0-9a-f]{64}', value),
            '%s must be a lowercase SHA-256' % label)
    return value
def _manifest_file(value, label):
    require(isinstance(value, str) and value and Path(value).name == value
            and '..' not in value and '/' not in value and '\\' not in value,
            '%s must be a bare filename' % label)
    return value
def load_candidate_manifest(path, module_dir, role_root):
    """Explicit Root admission; no arbitrary unknown pyd/core is accepted."""
    path = Path(path).resolve()
    require(path.is_file(), 'candidate manifest is missing: %s' % path)
    value = read_json(path)
    require(isinstance(value, dict), 'candidate manifest must be an object')
    require(value.get('schema') == 'qqt-peer-nopath-candidate-v1',
            'candidate manifest schema must be qqt-peer-nopath-candidate-v1')
    require(str(value.get('client_compatibility')) == '10',
            'candidate manifest must pin formal 1.31 compatibility 10')
    require(value.get('client_sha256') == CLIENT_SHA,
            'candidate manifest Client.exe SHA is not the frozen dd27a8')
    require(value.get('login_helper_sha256') == LOGIN_SHA,
            'candidate manifest login helper SHA is not 02fe2190')
    require(value.get('ui_helper_sha256') == UI_HELPER_SHA,
            'candidate manifest UI helper SHA is not 03f135f9')
    pyd = value.get('pyd')
    core = value.get('core')
    require(isinstance(pyd, dict) and isinstance(core, dict),
            'candidate manifest must contain pyd and core objects')
    pyd_file = _manifest_file(pyd.get('file'), 'pyd.file')
    core_file = _manifest_file(core.get('file'), 'core.file')
    pyd_sha = _manifest_hash(pyd.get('sha256'), 'pyd.sha256')
    core_sha = _manifest_hash(core.get('sha256'), 'core.sha256')
    pyd_size = int(pyd.get('size') or 0)
    core_size = int(core.get('size') or 0)
    require(pyd_size > 0 and core_size > 0, 'candidate manifest sizes must be positive')
    source_pyd = (Path(module_dir) / pyd_file).resolve()
    source_core = (Path(module_dir) / core_file).resolve()
    require(source_pyd.parent == Path(module_dir).resolve()
            and source_core.parent == Path(module_dir).resolve(),
            'candidate files must stay in --module-dir')
    require(source_pyd.is_file() and source_core.is_file(),
            'candidate module files are missing')
    require(source_pyd.stat().st_size == pyd_size,
            'candidate pyd size does not match manifest')
    require(source_core.stat().st_size == core_size,
            'candidate core size does not match manifest')
    require(sha256(source_pyd) == pyd_sha, 'candidate pyd SHA does not match manifest')
    require(sha256(source_core) == core_sha, 'candidate core SHA does not match manifest')
    diagnostics = value.get('diagnostics') or {'layout': 'autonomy-v1'}
    require(isinstance(diagnostics, dict), 'candidate diagnostics must be an object')
    symbols = value.get('bridge_symbols') or DEFAULT_BRIDGE_SYMBOLS
    if isinstance(symbols, list):
        require(len(symbols) == 4, 'bridge_symbols list must contain four names')
        symbols = dict(zip(('receive', 'tick', 'advance', 'align'), symbols))
    require(isinstance(symbols, dict)
            and set(symbols) == {'receive', 'tick', 'advance', 'align'},
            'bridge_symbols must name receive/tick/advance/align')
    frame_symbol = value.get('frame_symbol') or FRAME_STATE_SYMBOL
    draw_symbol = value.get('draw_symbol') or DRAW_SYMBOL
    frame_state_bytes = int(value.get('frame_state_bytes') or FRAME_STATE_BYTES)
    require(64 <= frame_state_bytes <= 4096,
            'frame_state_bytes must stay in 64..4096')
    result = dict(
        manifest_path=str(path), manifest_sha256=sha256(path),
        client_compatibility=10, pyd_sha256=pyd_sha, core_sha256=core_sha,
        pyd_size=pyd_size, core_size=core_size, source_pyd=str(source_pyd),
        source_core=str(source_core), diagnostics=diagnostics,
        bridge_symbols=symbols, frame_symbol=frame_symbol,
        frame_state_bytes=frame_state_bytes, draw_symbol=draw_symbol,
        source_commit=value.get('source_commit'),
        created_utc=value.get('created_utc'), notes=value.get('notes'))
    return result
def v1_diagnostics():
    return {'layout': 'autonomy-v1', 'symbol': 'real_turn::autonomyDiagnostics',
            'header_bytes': 32, 'capacity': 512, 'record_bytes': 96,
            'fields': [dict(name=name, offset=offset, type=kind)
                       for name, offset, kind in V1_FIELDS],
            'id_min': 20000, 'id_max': 65535,
            'coord_min_q': 0, 'coord_max_q': 1600 * 1024}
def normalize_diagnostics(value):
    if value.get('layout') == 'autonomy-v1':
        base = v1_diagnostics()
        base.update({key: value[key] for key in
                     ('symbol', 'header_bytes', 'capacity', 'record_bytes',
                      'id_min', 'id_max', 'coord_min_q', 'coord_max_q')
                     if key in value})
        if 'fields' in value:
            base['fields'] = value['fields']
        return base
    for key in ('symbol', 'header_bytes', 'capacity', 'record_bytes', 'fields'):
        require(key in value, 'custom diagnostics layout misses %s' % key)
    fields = value['fields']
    require(isinstance(fields, list) and fields, 'diagnostics.fields must be non-empty')
    normalized = []
    names = set()
    for field in fields:
        require(isinstance(field, dict), 'each diagnostic field must be an object')
        name = field.get('name')
        require(isinstance(name, str) and re.fullmatch(r'[A-Za-z_][A-Za-z0-9_]*', name),
                'invalid diagnostic field name: %r' % (name,))
        require(name not in names, 'duplicate diagnostic field: ' + name)
        names.add(name)
        offset = int(field.get('offset', -1))
        type_name = field.get('type', 'u32')
        require(type_name in ('u32', 'i32', 'f32'),
                'field %s has unsupported type %r' % (name, type_name))
        size = {'u32': 4, 'i32': 4, 'f32': 4}[type_name]
        require(offset >= 0 and offset + size <= int(value['record_bytes']),
                'field %s lies outside record_bytes' % name)
        normalized.append(dict(name=name, offset=offset, type=type_name))
    require(all(name in names for name in REQUIRED_FIELDS),
            'diagnostics fields miss required names: %s'
            % ', '.join(name for name in REQUIRED_FIELDS if name not in names))
    result = dict(value)
    result['fields'] = normalized
    for key in ('header_bytes', 'capacity', 'record_bytes', 'id_min', 'id_max',
                'coord_min_q', 'coord_max_q'):
        if key in result:
            result[key] = int(result[key])
    result.setdefault('id_min', 20000)
    result.setdefault('id_max', 65535)
    result.setdefault('coord_min_q', 0)
    result.setdefault('coord_max_q', 1600 * 1024)
    return result
def build_layout(nm, module, digest, diagnostics, bridge_symbols, frame_symbol,
                 frame_state_bytes, draw_symbol=DRAW_SYMBOL):
    import pefile
    module = Path(module).resolve(strict=True)
    require(module.is_file(), 'module is missing: %s' % module)
    require(sha256(module) == digest, 'module SHA changed before layout build')
    data = module.read_bytes()
    with pefile.PE(data=data, fast_load=True) as pe:
        require(pe.FILE_HEADER.Machine == 0x14c, 'module must be x86 PE32')
        require(pe.OPTIONAL_HEADER.Magic == 0x10b, 'module must be PE32')
        image_base = pe.OPTIONAL_HEADER.ImageBase
        image_size = pe.OPTIONAL_HEADER.SizeOfImage
        header_size = min(pe.OPTIONAL_HEADER.SizeOfHeaders, 4096)
        require(header_size >= 256, 'PE headers are unexpectedly short')
        image_base_field = pe.OPTIONAL_HEADER.get_field_absolute_offset('ImageBase')
        record_bytes = int(diagnostics['record_bytes'])
        capacity = int(diagnostics['capacity'])
        header_bytes = int(diagnostics['header_bytes'])
        require(header_bytes >= 8 and header_bytes % 4 == 0,
                'diagnostic header_bytes must be a multiple of 4')
        require(4 <= header_bytes <= 4096, 'diagnostic header_bytes out of bound')
        require(1 <= capacity <= 65536, 'diagnostic capacity out of bound')
        require(4 <= record_bytes <= 4096, 'diagnostic record_bytes out of bound')
        total_bytes = header_bytes + capacity * record_bytes
        require(total_bytes <= 1024 * 1024, 'diagnostic ring exceeds 1 MiB bound')
        symbol, symbol_text = resolve_symbol(nm, module, diagnostics['symbol'])
        rva = symbol - image_base
        sections = [section for section in pe.sections
                    if section.VirtualAddress <= rva
                    and rva + total_bytes <= section.VirtualAddress
                    + max(section.Misc_VirtualSize, section.SizeOfRawData)]
        require(len(sections) == 1 and sections[0].Characteristics & 0x40000000
                and sections[0].Characteristics & 0x80000000,
                'diagnostics must fit one readable/writable PE section')
        bridges = {}
        for role in ('receive', 'tick', 'advance', 'align'):
            address, text = resolve_symbol(nm, module, bridge_symbols[role])
            bridges[role] = {'symbol': bridge_symbols[role],
                             'address': address, 'rva': address - image_base,
                             'nm_text': text}
            require(0 <= bridges[role]['rva'] < image_size,
                    'bridge %s lies outside the pinned image' % role)
        frame_address, frame_text = resolve_symbol(nm, module, frame_symbol)
        frame_rva = frame_address - image_base
        require(0 <= frame_rva <= image_size - frame_state_bytes,
                'frame state symbol lies outside the pinned image')
        draw_address, draw_text = resolve_symbol(nm, module, draw_symbol)
        draw_rva = draw_address - image_base
        require(0 <= draw_rva < image_size, 'draw symbol lies outside the image')
        header_sha = __import__('hashlib').sha256(data[:header_size]).hexdigest()
    return dict(
        module=str(module), sha256=digest, image_base=image_base,
        image_size=image_size, header_probe_bytes=header_size,
        header_probe_sha256=header_sha, image_base_field_offset=image_base_field,
        symbol=diagnostics['symbol'], symbol_text=symbol_text,
        symbol_rva=rva, header_bytes=header_bytes, capacity=capacity,
        record_bytes=record_bytes, total_bytes=total_bytes,
        fields=diagnostics['fields'], id_min=diagnostics['id_min'],
        id_max=diagnostics['id_max'], coord_min_q=diagnostics['coord_min_q'],
        coord_max_q=diagnostics['coord_max_q'],
        bridge_rvas={role: item['rva'] for role, item in bridges.items()},
        bridge_symbols={role: item['symbol'] for role, item in bridges.items()},
        bridge_addresses={role: item['address'] for role, item in bridges.items()},
        frame_symbol=frame_symbol, frame_rva=frame_rva,
        frame_state_bytes=frame_state_bytes,
        draw_symbol=draw_symbol, draw_rva=draw_rva)
# --- bounded ring reader ---------------------------------------------------
class LayoutRingReader(autonomy.RingReader):
    """Two-copy stable reader for a manifest-declared scalar layout.

    Reuses the reviewed final-drain state machine (freeze/drain/summary) but
    keeps this harness's dynamic header/record/capacity/field layout and its
    pointer/coordinate/actor-range validation in _decode.
    """
    def __init__(self, layout):
        super().__init__()
        self.layout = layout
        self.header_bytes = layout['header_bytes']
        self.header_words = self.header_bytes // 4
        self.header = struct.Struct('<%dI' % self.header_words)
        self.record_bytes = layout['record_bytes']
        self.capacity = layout['capacity']
        self.fields = layout['fields']
        if layout.get('header_names'):
            self.header_names = layout['header_names']
        elif layout['symbol'] == 'real_turn::autonomyDiagnostics' and self.header_bytes == 32:
            self.header_names = ('published', 'ticks', 'draws', 'entered',
                                 'released', 'blocked', 'unsupported', 'resets')
        else:
            self.header_names = tuple('counter_%d' % index
                                      for index in range(self.header_words))
    def _decode(self, raw):
        row = {}
        for field in self.fields:
            name, offset, kind = field['name'], field['offset'], field['type']
            if kind == 'u32':
                value = struct.unpack_from('<I', raw, offset)[0]
            elif kind == 'i32':
                value = struct.unpack_from('<i', raw, offset)[0]
            else:
                value = struct.unpack_from('<f', raw, offset)[0]
            row[name] = value
        if 'sequence' not in row or row['sequence'] == 0:
            raise ValueError('record sequence is zero')
        if row.get('kind') not in (0, 1):
            raise ValueError('record kind is not 0/1')
        if not self.layout['id_min'] <= row.get('id', 0) <= self.layout['id_max']:
            raise ValueError('record actor id outside manifest range')
        if row.get('mode') not in (0, 1) or row.get('moving') not in (0, 1):
            raise ValueError('record mode/moving is not 0/1')
        if not 0 <= row.get('reason', -1) < len(REASONS):
            raise ValueError('record reason outside known enum')
        if not 0 <= row.get('direction', -1) < 4:
            raise ValueError('record direction outside 0..3')
        if not 0 <= row.get('extra_speed', 0) <= 100 * 1024:
            raise ValueError('record extra_speed outside bound')
        for name in ('native_x', 'native_y', 'x', 'y'):
            if not (self.layout['coord_min_q'] <= row.get(name, 0)
                    <= self.layout['coord_max_q']):
                raise ValueError('record %s outside coordinate bound' % name)
        for name in ('game', 'entity', 'controller'):
            if name in row and not 0x10000 <= row[name] < 0x100000000:
                raise ValueError('record %s is not an x86 pointer' % name)
        if 'sprite' in row and not 0 <= row['sprite'] < 0x100000000:
            raise ValueError('record sprite is outside the x86 range')
        row['event'] = 'record'
        row['kind_name'] = ('tick', 'draw')[row['kind']]
        row['reason_name'] = (REASONS[row['reason']]
                              if 0 <= row['reason'] < len(REASONS)
                              else 'unknown')
        return row
    def poll(self, read, address, cutoff=None):
        def exact(at, length):
            data = read(at, length)
            if data is None or len(data) != length:
                raise RuntimeError('bounded ring read failed at 0x%X' % at)
            return data
        h1 = self.header.unpack(exact(address, self.header_bytes))
        block_size = self.capacity * self.record_bytes
        b1 = exact(address + self.header_bytes, block_size)
        h2 = self.header.unpack(exact(address, self.header_bytes))
        b2 = exact(address + self.header_bytes, block_size)
        h3 = self.header.unpack(exact(address, self.header_bytes))
        if not self.previous_published <= h1[0] <= h2[0] <= h3[0]:
            raise RuntimeError('published sequence reset/wrap/race; stop capture')
        self.previous_published = h3[0]
        self.last_header = dict(zip(self.header_names, h3))
        self.stats['polls'] += 1
        if self.next_sequence is None:
            self.initial_published = h1[0]
            self.next_sequence = max(1, h1[0] - self.capacity + 1)
            self.stats['baseline_omitted'] = self.next_sequence - 1
        limit = h1[0] if cutoff is None else min(h1[0], cutoff)
        lower = max(1, h3[0] - self.capacity + 1)
        events = []
        if self.next_sequence < lower:
            lost_end = lower if cutoff is None else min(lower, cutoff + 1)
            lost = max(0, lost_end - self.next_sequence)
            if lost:
                self.stats['overwritten'] += lost
                expired = {seq for seq in self.pending if seq < lost_end}
                self.stats['incomplete_overwritten'] += len(expired)
                self.pending -= expired
                events.append(dict(event='gap', reason='overwritten',
                                   first_sequence=self.next_sequence,
                                   last_sequence=lost_end - 1, count=lost))
            self.next_sequence = max(self.next_sequence, lower)
        if cutoff is not None:
            self.pending -= {seq for seq in self.pending if seq > cutoff}
        while self.next_sequence <= limit:
            seq = self.next_sequence
            at = (seq - 1) % self.capacity * self.record_bytes
            first = b1[at:at + self.record_bytes]
            second = b2[at:at + self.record_bytes]
            if (first != second
                    or struct.unpack_from('<I', first)[0] != seq
                    or struct.unpack_from('<I', second)[0] != seq):
                self.stats['incomplete_attempts'] += 1
                if seq not in self.pending:
                    self.stats['incomplete_records'] += 1
                self.pending.add(seq)
                break
            try:
                row = self._decode(second)
            except (ValueError, struct.error) as error:
                self.stats['invalid_records'] += 1
                events.append(dict(event='gap', reason='invalid_scalar_record',
                                   first_sequence=seq, last_sequence=seq,
                                   count=1, detail=str(error)))
            else:
                events.append(row)
                self.stats['stable_records'] += 1
            self.pending.discard(seq)
            self.next_sequence += 1
        return events

    def freeze(self, read, address):
        def exact(at, length):
            data = read(at, length)
            if data is None or len(data) != length:
                raise RuntimeError('bounded ring read failed at 0x%X' % at)
            return data
        h1 = self.header.unpack(exact(address, self.header_bytes))
        h2 = self.header.unpack(exact(address, self.header_bytes))
        h3 = self.header.unpack(exact(address, self.header_bytes))
        if not self.previous_published <= h1[0] <= h2[0] <= h3[0]:
            raise RuntimeError('published sequence reset/wrap/race; stop capture')
        self.previous_published = h3[0]
        self.last_header = dict(zip(self.header_names, h3))
        if self.next_sequence is None:
            self.initial_published = h1[0]
            self.next_sequence = max(1, h1[0] - self.capacity + 1)
            self.stats['baseline_omitted'] = self.next_sequence - 1
        self.final_cutoff = h3[0]
        return h3[0]
class IdentityMap:
    """Anonymous full-tuple identity tokens; raw pointers never exported.

    The counter is an OBSERVATION identity epoch, not a real scene lifecycle
    generation.  It advances when the observed game pointer or the diagnostic
    header's arbitrary owner `resets` counter changes; a same-address scene
    rebuild can be invisible.  The legacy field name `scene_generation` is
    kept only as an alias for older readers.
    """
    def __init__(self):
        self.generation = 0
        self.game = None
        self.reset_counter = None
        self.tokens = {}
        self.next_token = 0
    def assign(self, row, header):
        game = row.get('game')
        resets = (header or {}).get('resets')
        if (self.game is None or game != self.game
                or (self.reset_counter is not None and resets is not None
                    and resets != self.reset_counter)):
            self.generation += 1
            self.game = game
            self.reset_counter = resets
            self.tokens = {}
            self.next_token = 0
        key = (row.get('game'), row.get('entity'), row.get('controller'),
               row.get('sprite'), row.get('id'))
        if key not in self.tokens:
            self.next_token += 1
            self.tokens[key] = 'g%d-a%d' % (self.generation, self.next_token)
        return self.generation, self.tokens[key]
# --- pair installation/restoration -----------------------------------------
def pair_identity(pyd, core):
    return (sha256(pyd), sha256(core))


# Which lab targets a per-file atomic copy may write.  This is a fixed
# allowlist keyed by label, never an arbitrary destination path.
PAIR_ATOMIC_TARGETS = {
    'pyd': ('runtime/client-patched', 'qqtfeatures.pyd'),
    'core': ('runtime/bin', 'qqt-launcher-core.exe'),
}


def atomic_copy_pinned(source, target, expected_sha, expected_size, *,
                       replace_fn=None, fsync=True):
    """Stage beside the target, verify, then replace it atomically.

    The staging file lives in the target's own parent directory so the final
    os.replace stays on one volume.  Nothing else is written: the caller has
    already pinned both the source digest/size and the exact target.
    """
    replace = replace_fn or os.replace
    source = Path(source)
    target = Path(target)
    require(source.is_file(), 'atomic copy source is missing: %s' % source)
    require(target.parent.is_dir(),
            'atomic copy target directory is missing: %s' % target.parent)
    require(not os.path.islink(target),
            'atomic copy target is a link; refusing: %s' % target)
    actual_size = source.stat().st_size
    require(actual_size == int(expected_size),
            'atomic copy source size %d != pinned %d for %s'
            % (actual_size, int(expected_size), source.name))
    require(sha256(source) == expected_sha,
            'atomic copy source SHA does not match the pin for %s'
            % source.name)
    staged = target.parent / (target.name + '.qa-pair-tmp')
    require(not os.path.lexists(staged),
            'stale staging file already exists: %s' % staged)
    try:
        with open(source, 'rb') as reader, open(staged, 'xb') as writer:
            for chunk in iter(lambda: reader.read(1024 * 1024), b''):
                writer.write(chunk)
            writer.flush()
            if fsync:
                os.fsync(writer.fileno())
        require(sha256(staged) == expected_sha,
                'staged bytes for %s do not reproduce the pin' % target.name)
        require(staged.stat().st_size == int(expected_size),
                'staged size for %s differs from the pin' % target.name)
        replace(str(staged), str(target))
    finally:
        if staged.exists() and staged.is_file() and not os.path.islink(staged):
            staged.unlink()
    require(sha256(target) == expected_sha,
            'installed %s did not reproduce the pinned digest' % target.name)
    return {'file': target.name, 'path': str(target),
            'sha256': expected_sha, 'size': int(expected_size)}


def install_pair(role, role_root, module_dir, expected_pyd, expected_core,
                 output, *, atomic=False, expected_sizes=None,
                 replace_fn=None):
    client_root = role_root / 'runtime/client-patched'
    pyd = client_root / 'qqtfeatures.pyd'
    core = role_root / 'runtime/bin/qqt-launcher-core.exe'
    require(pyd.is_file() and core.is_file(), '%s pair is missing' % role)
    original_pyd, original_core = pair_identity(pyd, core)
    require((original_pyd, original_core) in KNOWN_OWN_PAIRS,
            '%s starts from an unknown pair %s/%s; restore the owned lab first'
            % (role, original_pyd[:12], original_core[:12]))
    backup = output / 'originals'
    for source, target in ((pyd, backup / 'client-patched/qqtfeatures.pyd'),
                           (core, backup / 'bin/qqt-launcher-core.exe')):
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source, target)
    # The original backup must reproduce the pre-install pair before any
    # target is replaced; a partial copy must never become the restore base.
    require(sha256(backup / 'client-patched/qqtfeatures.pyd') == original_pyd
            and sha256(backup / 'bin/qqt-launcher-core.exe') == original_core,
            '%s original backup did not reproduce the pre-install pair' % role)
    source_pyd = Path(module_dir) / 'qqtfeatures.pyd'
    source_core = Path(module_dir) / 'qqt-launcher-core.exe'
    sizes = dict(expected_sizes or {})
    for source, target, expected, label in (
            (source_pyd, pyd, expected_pyd, 'pyd'),
            (source_core, core, expected_core, 'core')):
        require(source.is_file(), 'module is missing: %s' % source)
        require(sha256(source) == expected,
                'module %s SHA does not match the selected pin' % label)
        if atomic:
            # QA mode only: per-file stage -> hash -> atomic replace.  The
            # target is one of the two fixed role paths, never a caller path.
            require(target == role_root.joinpath(*PAIR_ATOMIC_TARGETS[label]),
                    'atomic install target for %s escaped its fixed role path'
                    % label)
            require(label in sizes,
                    'atomic install requires the pinned %s size' % label)
            atomic_copy_pinned(source, target, expected, sizes[label],
                               replace_fn=replace_fn)
        else:
            shutil.copy2(source, target)
            require(sha256(target) == expected,
                    '%s copy into %s did not reproduce its digest'
                    % (label, role))
    return dict(original_pyd_sha256=original_pyd,
                original_core_sha256=original_core,
                original_pair_name=KNOWN_OWN_PAIRS[(original_pyd, original_core)],
                pyd_sha256=expected_pyd, core_sha256=expected_core,
                atomic_install=bool(atomic))


def restore_role_files(role_root, backup, original_pyd, original_core,
                       created_package_configs):
    client_root = role_root / 'runtime/client-patched'
    targets = {
        'client-patched': lambda name: client_root / name,
        'bin': lambda name: role_root / 'runtime/bin' / name,
        'config': lambda name: client_root / 'config' / name,
        'package-configs': lambda name: role_root / 'configs' / name,
        '.': lambda name: client_root / name,
    }
    restored = []
    if backup.is_dir():
        for source in sorted(backup.rglob('*')):
            if not source.is_file():
                continue
            relative = source.relative_to(backup)
            area = relative.parts[0] if len(relative.parts) > 1 else '.'
            require(area in targets, 'unexpected original backup area: %s' % area)
            target = targets[area](relative.name)
            target.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(source, target)
            restored.append(dict(file=str(target), sha256=sha256(target)))
    for target in created_package_configs:
        require(target.parent == role_root / 'configs',
                'created package config escaped the owned fixture')
        if target.exists():
            target.unlink()
    require(sha256(client_root / 'qqtfeatures.pyd') == original_pyd,
            'original pyd was not restored')
    require(sha256(role_root / 'runtime/bin/qqt-launcher-core.exe') == original_core,
            'original launcher core was not restored')
    require(sha256(client_root / 'Client.exe') == CLIENT_SHA,
            'Client.exe changed in the owned copy')
    require(sha256(role_root / 'runtime/bin/qqt-login-immediate.exe') == LOGIN_SHA,
            'formal login helper changed in the owned copy')
    return restored
# --- scene/local position and window input ---------------------------------
def read_u16(read, address):
    data = read(address, 2)
    require(data is not None and len(data) == 2, 'u16 read failed at 0x%X' % address)
    return struct.unpack('<H', data)[0]
def read_float_pair(read, address):
    data = read(address, 8)
    require(data is not None and len(data) == 8, 'float pair read failed at 0x%X' % address)
    return struct.unpack('<ff', data)
def local_player_position(read):
    game = legacy.read_u32(read, GAME_SLOT)
    require(0x10000 <= game < 0x100000000, 'scene game pointer is not x86')
    local = legacy.read_u32(read, game + 0x4b34)
    require(0x10000 <= local < 0x100000000, 'local actor pointer is not x86')
    actor_id = read_u16(read, local + 0x328)
    x, y = read_float_pair(read, local + 0x338)
    require(math.isfinite(x) and math.isfinite(y)
            and 0 <= x < 1600 and 0 <= y < 1600,
            'local player position is outside the map')
    require(legacy.read_u32(read, GAME_SLOT) == game
            and legacy.read_u32(read, game + 0x4b34) == local
            and read_u16(read, local + 0x328) == actor_id,
            'local player identity changed during the position read')
    return {'actor_id': actor_id, 'x': round(x, 3), 'y': round(y, 3)}
def scene_sample_ext(read, frame_address, layout):
    value = legacy.scene_sample(read, None)
    if value.get('status') != 'sampled_async':
        return value
    try:
        value['local_player'] = local_player_position(read)
    except Exception as error:
        value['local_player_error'] = str(error)
    if frame_address:
        raw = read(frame_address, layout['frame_state_bytes'])
        if raw is not None and len(raw) == layout['frame_state_bytes']:
            enabled = raw[FRAME_ENABLED]
            thread = struct.unpack_from('<I', raw, FRAME_THREAD)[0]
            frequency = struct.unpack_from('<q', raw, FRAME_FREQUENCY)[0]
            declared = struct.unpack_from('<I', raw, FRAME_FPS)[0]
            value['fps'] = {'enabled': enabled, 'ui_thread': thread,
                            'qpc_frequency': frequency, 'declared': declared}
    return value
def enumerate_process_windows(pid):
    user = ctypes.WinDLL('user32', use_last_error=True)
    user.FindWindowExW.argtypes = [wintypes.HWND, wintypes.HWND,
                                   wintypes.LPCWSTR, wintypes.LPCWSTR]
    user.FindWindowExW.restype = wintypes.HWND
    user.GetWindowThreadProcessId.argtypes = [wintypes.HWND,
                                              ctypes.POINTER(wintypes.DWORD)]
    user.GetClassNameW.argtypes = [wintypes.HWND, wintypes.LPWSTR, ctypes.c_int]
    user.GetWindowRect.argtypes = [wintypes.HWND, ctypes.POINTER(wintypes.RECT)]
    user.GetParent.argtypes = [wintypes.HWND]
    user.GetParent.restype = wintypes.HWND
    rows = []
    handle = 0
    while True:
        handle = user.FindWindowExW(None, handle, None, None)
        if not handle:
            break
        owner = wintypes.DWORD()
        user.GetWindowThreadProcessId(handle, ctypes.byref(owner))
        if owner.value != pid:
            continue
        name = ctypes.create_unicode_buffer(256)
        user.GetClassNameW(handle, name, len(name))
        rect = wintypes.RECT()
        if not user.GetWindowRect(handle, ctypes.byref(rect)):
            continue
        rows.append({'hwnd': handle, 'class': name.value,
                     'parent': int(user.GetParent(handle) or 0),
                     'rectangle': [rect.left, rect.top, rect.right, rect.bottom],
                     'area': max(0, rect.right - rect.left) * max(0, rect.bottom - rect.top)})
    return rows, user
def find_qq_tang_window(pid):
    rows, user = enumerate_process_windows(pid)
    candidates = [row for row in rows if row['class'] == QQ_TANG_WINDOW_CLASS]
    require(candidates, 'owned process has no QQTangWinClass window')
    candidates.sort(key=lambda row: row['area'], reverse=True)
    window = candidates[0]
    require(window['area'] >= 640 * 480,
            'QQTangWinClass window is unexpectedly small')
    # Pointer-sized class lookup works from this x64 collector to the x86
    # fixture. GWL_WNDPROC is not a reliable cross-process instance lookup:
    # the legacy API failed with 1413 in an owned hidden x86-window probe;
    # GetWindowLongPtrW returned access denied. The scaling module also
    # legitimately subclasses individual windows, so 0x623800 is the
    # registered CLASS procedure, not the active instance procedure.
    user.IsWindowUnicode.argtypes = [wintypes.HWND]
    user.IsWindowUnicode.restype = wintypes.BOOL
    instance_unicode = bool(user.IsWindowUnicode(window['hwnd']))
    # The W variant returns an opaque Unicode/ANSI call-procedure handle
    # for this ANSI class, not a code address. Compare the matching A API.
    user.GetClassLongPtrA.argtypes = [wintypes.HWND, ctypes.c_int]
    user.GetClassLongPtrA.restype = ctypes.c_size_t
    ctypes.set_last_error(0)
    proc = int(user.GetClassLongPtrA(window['hwnd'], -24))
    error = ctypes.get_last_error()
    require(proc == QQ_TANG_WINDOW_PROC,
            'QQTangWinClass registered class procedure is 0x%X (error %d), '
            'expected the frozen 0x623800' % (proc, error))
    window['procedure_validation'] = {
        'api': 'GetClassLongPtrA', 'index': -24, 'registered_class_encoding': 'ANSI',
        'active_instance_unicode': instance_unicode,
        'registered_class_proc': hex(proc), 'error': error,
        'active_instance_proc': 'not queried; may be subclassed',
    }
    return window, proc, user
class PrivateActivationRefusal(RuntimeError):
    """Refused private activation; .report carries the partial guard trail."""

    def __init__(self, message, report):
        super().__init__(message)
        self.report = report
def activate_owned_private_window(ctx, *, desktop_guard=None,
                                 process_factory=None, window_finder=None,
                                 thread_desktop=None, post_message=None):
    """Post the minimal activation message to each own hidden Client window.

    Refuses unless the driver, and each target Client main thread, are on the
    same currently verified own non-input desktop, and the target PID,
    creation time, image path, window class and registered class procedure
    all still match.  The desktop is re-read before every post.  No
    SetForegroundWindow/SetActiveWindow/SwitchDesktop/SetThreadDesktop/
    SendInput or global input is used.  IsWindowUnicode is recorded but never
    used to reject: the scaling module may subclass the instance as Unicode
    while the registered class procedure stays 0x623800.
    """
    if desktop_guard is None:
        import desktop as desktop_guard
    process_factory = process_factory or diagnostics.WindowsProcess
    window_finder = window_finder or find_qq_tang_window
    expected_name = os.environ.get('QQT_PEERLAB_DESKTOP_NAME')
    report = {
        'schema': 'qqt-peer-nopath-private-activation-v1',
        'status': 'refused', 'messages': [], 'error': None,
        'guards': {'desktop_before': None, 'deny_if': None, 'roles': {}},
        'static_basis': PRIVATE_ACTIVATION_STATIC_BASIS,
        'claims': ('only private WM_ACTIVATE(WA_ACTIVE) was posted to each own '
                   'hidden window; no OS focus, engine progress, pending '
                   'callback completion or gameplay success is claimed'),
    }
    report['guards']['deny_if'] = (
        'desktop not verified/current==input, thread desktop mismatch, wrong '
        'PID or creation time or image path, wrong class/proc, unreadable '
        'process, or PostMessageW false')

    def refuse(reason, detail=None):
        report['status'] = 'refused'
        report['error'] = reason
        if detail is not None:
            report['detail'] = detail
        raise PrivateActivationRefusal(
            'private desktop activation refused: %s' % reason, report)

    if thread_desktop is None:
        def thread_desktop(thread_id):
            if int(thread_id) <= 0:
                return None, 'missing main thread id'
            handle = desktop_guard.user32.GetThreadDesktop(int(thread_id))
            return desktop_guard._query_name(handle)
    if post_message is None:
        def post_message(user, hwnd, message):
            user.PostMessageW.argtypes = [wintypes.HWND, wintypes.UINT,
                                          wintypes.WPARAM, wintypes.LPARAM]
            user.PostMessageW.restype = wintypes.BOOL
            return bool(user.PostMessageW(wintypes.HWND(hwnd),
                                          message['message'],
                                          message['wParam'],
                                          message['lParam']))

    def live_identity(step):
        try:
            value = desktop_guard.require_owned_desktop(
                expected_name=expected_name)
        except Exception as error:
            refuse('desktop_identity_unverified_at_' + step, str(error))
        current_name = value.get('current_desktop')
        if (not value.get('verified') or not current_name
                or not value.get('input_distinct')
                or current_name.casefold() == (value.get('input_desktop')
                                               or '').casefold()):
            refuse('desktop_changed_at_' + step,
                   '%r / %r' % (current_name, value.get('input_desktop')))
        return value

    try:
        identity = desktop_guard.require_owned_desktop(
            expected_name=expected_name)
    except Exception as error:
        refuse('desktop_identity_unverified', str(error))
    report['guards']['desktop_before'] = identity
    current = identity.get('current_desktop')
    if (not identity.get('verified') or not current
            or not identity.get('input_distinct')
            or current.casefold() == (identity.get('input_desktop')
                                      or '').casefold()):
        refuse('desktop_is_input_or_unknown',
               '%r / %r' % (current, identity.get('input_desktop')))

    posted_roles = ctx.setdefault('private_activation_posted', set())
    for role in ('host', 'guest'):
        role_ctx = ctx['clients'][role]
        pin = {'pid': int(role_ctx.get('pid') or 0),
               'client_root': str(role_ctx['client_root'])}
        report['guards']['roles'][role] = pin
        if role in posted_roles:
            refuse('already_posted', role)
        try:
            launch = read_json(role_ctx['out'] / 'launch.json')
        except Exception as error:
            refuse('launch_receipt_unreadable', '%s: %s' % (role, error))
        thread_id = int(launch.get('main_thread_id') or 0)
        pin['main_thread_id'] = thread_id
        name, error = thread_desktop(thread_id)
        pin['main_thread_desktop'] = name
        if error or not name:
            refuse('client_main_thread_desktop_unknown',
                   '%s: %s' % (role, error))
        if name.casefold() != current.casefold():
            refuse('client_main_thread_desktop_mismatch',
                   '%s: %r != %r' % (role, name, current))
        pin['desktop_before_post'] = live_identity('before_post_' + role)
        pid = int(role_ctx.get('pid') or 0)
        if pid <= 0:
            refuse('client_pid_missing', role)
        try:
            process = process_factory(pid)
        except Exception as error:
            refuse('client_process_unreadable', '%s: %s' % (role, error))
        try:
            expected_path = (role_ctx['client_root'] / 'Client.exe').resolve()
            pin['path'] = str(process.path)
            pin['created_filetime'] = int(process.created_filetime)
            if process.path != expected_path:
                refuse('client_path_mismatch',
                       '%s: %r != %r' % (role, process.path, expected_path))
            if int(process.created_filetime) != int(role_ctx['created_filetime']):
                refuse('client_creation_time_mismatch', role)
        finally:
            process.close()
        try:
            window, proc, user = window_finder(pid)
        except Exception as error:
            refuse('owned_window_not_found', '%s: %s' % (role, error))
        pin['window'] = {
            'hwnd': int(window['hwnd']), 'class': window.get('class'),
            'area': window.get('area'), 'registered_class_proc': hex(int(proc)),
            'active_instance_unicode': bool(window.get(
                'procedure_validation', {}).get('active_instance_unicode')),
        }
        if window.get('class') != QQ_TANG_WINDOW_CLASS:
            refuse('class_name_mismatch', '%s: %r' % (role, window.get('class')))
        if int(proc) != QQ_TANG_WINDOW_PROC:
            refuse('class_proc_mismatch',
                   '%s: 0x%X' % (role, int(proc)))
        if int(window.get('area') or 0) < 640 * 480:
            refuse('window_too_small', role)
        pin['desktop_after_window_lookup'] = live_identity(
            'after_window_lookup_' + role)
        for message in PRIVATE_ACTIVATION_MESSAGES:
            entry = {'role': role, 'name': message['name'],
                     'message': hex(message['message']),
                     'wParam': message['wParam'], 'lParam': message['lParam'],
                     'hwnd': hex(int(window['hwnd'])), 'posted': False}
            report['messages'].append(entry)
            if not bool(post_message(user, window['hwnd'], message)):
                refuse('post_message_failed', '%s %s' % (role, message['name']))
            entry['posted'] = True
            entry['posted_utc'] = utc_now()
        posted_roles.add(role)
        pin['posted'] = True
    report['status'] = 'posted'
    report['message_count'] = len(report['messages'])
    report['posted_roles'] = sorted(posted_roles)
    return report
def post_key(user, hwnd, vk, down):
    user.PostMessageW.argtypes = [wintypes.HWND, wintypes.UINT,
                                  wintypes.WPARAM, wintypes.LPARAM]
    user.PostMessageW.restype = wintypes.BOOL
    user.MapVirtualKeyW.argtypes = [wintypes.UINT, wintypes.UINT]
    user.MapVirtualKeyW.restype = wintypes.UINT
    scancode = int(user.MapVirtualKeyW(vk, 0)) & 0xff
    extended = (1 << 24) if vk in (VK_LEFT, VK_UP, VK_RIGHT, VK_DOWN) else 0
    repeat = 1
    if down:
        lparam = repeat | (scancode << 16) | extended
        message = WM_KEYDOWN
    else:
        lparam = repeat | (scancode << 16) | extended | (1 << 30) | (1 << 31)
        message = WM_KEYUP
    return bool(user.PostMessageW(hwnd, message, vk, lparam)), {
        'message': hex(message), 'vk': vk, 'scancode': scancode,
        'lparam': hex(lparam & 0xffffffff), 'extended': bool(extended)}
def foreground_state(user):
    user.GetForegroundWindow.restype = wintypes.HWND
    handle = int(user.GetForegroundWindow() or 0)
    owner = wintypes.DWORD()
    if handle:
        user.GetWindowThreadProcessId(handle, ctypes.byref(owner))
    return {'hwnd': handle, 'owner_pid': owner.value}
def input_probe(ctx, role, process, window, user, guard):
    """Probe each configured VK through the guarded, re-verified channel.

    PostMessageW success alone is never movement: the local actor position is
    re-read and the probe passes only at >= 0.5 px displacement.  Every
    WM_KEYDOWN/WM_KEYUP is preceded by the guard's owned-desktop + pinned
    process/window identity verification.  Pressed keys are released in a
    finally path while the same target remains provable.
    """
    before_fg = foreground_state(user)
    attempts = []
    chosen = None
    try:
        for vk in ctx['args'].move_vks:
            require(not guard.pressed, 'previous probe key was not released')
            before = local_player_position(process.read)
            down_detail = guard.press(vk)
            release_rows = []
            try:
                guard.hold(ctx['args'].probe_ms, step='probe_hold_%d' % vk)
            finally:
                release_rows = guard.release_all('probe_keyup_%d' % vk)
            up_posted = (bool(release_rows)
                         and all(row.get('released') is True
                                 for row in release_rows)
                         and not guard.pressed)
            require(up_posted,
                    'probe key %d keyup was refused; the case must fail '
                    'rather than pass on displacement' % vk)
            guard.hold(200, step='probe_settle_%d' % vk)
            after = local_player_position(process.read)
            verdict = private_input.movement_verdict(before, after)
            attempts.append({'vk': vk, 'down_posted': True,
                             'up_posted': up_posted,
                             'release': release_rows,
                             'down': down_detail,
                             'before': before, 'after': after,
                             'delta_px': verdict['delta_px'],
                             'moved': verdict['moved']})
            if verdict['moved']:
                chosen = vk
                break
    finally:
        guard.release_all('input_probe_finally')
    after_fg = foreground_state(user)
    own_pids = {value['pid'] for value in ctx['clients'].values()}
    own_foreground = after_fg['owner_pid'] in own_pids
    result = {
        'status': 'passed' if chosen is not None else 'failed',
        'method': 'PostMessageW to the pinned owned QQTangWinClass window; no activation',
        'window_class': window['class'],
        'registered_class_proc': hex(QQ_TANG_WINDOW_PROC),
        'procedure_validation': window['procedure_validation'],
        'window_rectangle': window['rectangle'],
        'foreground_before': before_fg,
        'foreground_after': after_fg,
        'own_foreground_after': own_foreground,
        'attempts': attempts,
        'chosen_vk': chosen,
        'position_threshold_px': private_input.MIN_DISPLACEMENT_PX,
        'guard': guard.summary(),
        'abi_basis': ('Client.exe fixed base 0x400000; QQTangWinClass '
                      'registered ANSI class procedure 0x623800 '
                      '(GetClassLongPtrA GCLP_WNDPROC); WM_KEYDOWN/WM_KEYUP -> '
                      '0x435C40 -> CInput::SetKeyDown 0x435AF0; local actor '
                      'position is game+0x4B34 with floats at +0x338/+0x33C.'),
        'limitation': ('The key-layout default is arrow keys; a non-default '
                       'layout or a blocked spawn makes the probe fail rather '
                       'than being reported as movement. Passing here is a '
                       'synthetic/driver observation, not gameplay acceptance.'),
    }
    require(not own_foreground,
            '%s own window unexpectedly became foreground during input probe' % role)
    return result
def scenario_plan(scenario, chosen_vk, move_vks):
    others = [vk for vk in move_vks if vk != chosen_vk]
    other = others[0] if others else chosen_vk
    if scenario == 'move-probe':
        return []
    if scenario == 'move-loop':
        return [(chosen_vk, 1200), (None, 400), (other, 800), (None, 300),
                (chosen_vk, 600), (None, 300)]
    if scenario == 'stop-turn':
        return [(chosen_vk, 500), (None, 300), (other, 500), (None, 300),
                (chosen_vk, 400), (None, 300), (other, 400), (None, 300)]
    return []
def run_scenario(ctx, role, process, window, user, probe, guard):
    """Execute the bounded plan through the guarded channel only.

    Every key event re-verifies the owned non-input desktop and the pinned
    process/window identity; sleeps are bounded and stop-aware.  A key counts
    as movement only with a real >= 0.5 px local-actor delta.
    """
    plan = scenario_plan(ctx['args'].scenario, probe.get('chosen_vk'),
                         ctx['args'].move_vks)
    out = ctx['clients'][role]['out'] / 'scenario.json'
    started = time.monotonic()
    events = []
    segment_verdicts = []
    try:
        for vk, hold_ms in plan:
            if vk is not None:
                require(not guard.pressed, 'previous scenario key was not released')
                before = local_player_position(process.read)
                down_detail = guard.press(vk)
                events.append({'event': 'keydown',
                               'offset_ms': int((time.monotonic() - started) * 1000),
                               'vk': vk, 'position': before, 'detail': down_detail})
                try:
                    guard.hold(hold_ms, step='scenario_hold_%d' % vk)
                finally:
                    up_detail = guard.release(vk, reason='scenario_keyup')
                require(not guard.pressed,
                        'scenario key %d was not released while the target '
                        'stayed provable' % vk)
                after = local_player_position(process.read)
                verdict = private_input.movement_verdict(before, after)
                segment_verdicts.append({'vk': vk, **verdict})
                events.append({'event': 'keyup',
                               'offset_ms': int((time.monotonic() - started) * 1000),
                               'vk': vk, 'position': after, 'detail': up_detail,
                               'displacement_px': verdict['delta_px'],
                               'moved': verdict['moved']})
            else:
                guard.hold(hold_ms, step='scenario_pause')
                events.append({'event': 'pause',
                               'offset_ms': int((time.monotonic() - started) * 1000),
                               'position': local_player_position(process.read)})
    finally:
        guard.release_all('run_scenario_finally')
    moved = [row for row in segment_verdicts if row['moved']]
    probe_moved = [row for row in (probe.get('attempts') or [])
                   if row.get('moved') is True and row.get('up_posted') is True]
    if ctx['args'].scenario == 'move-probe':
        # move-probe adds no extra keys: its movement evidence is the already
        # verified probe readback itself, not an empty plan reported as a pass.
        evidence = {'source': 'input_probe',
                    'chosen_vk': probe.get('chosen_vk'),
                    'probe_moved_attempts': len(probe_moved),
                    'max_probe_delta_px': (max(row['delta_px'] for row in probe_moved)
                                           if probe_moved else 0.0),
                    'position_threshold_px': private_input.MIN_DISPLACEMENT_PX}
        executed = bool(probe.get('status') == 'passed' and probe_moved)
    else:
        evidence = {'source': 'scenario_segments',
                    'moved_segments': len(moved),
                    'max_displacement_px': (max(row['delta_px'] for row in segment_verdicts)
                                            if segment_verdicts else 0.0),
                    'position_threshold_px': private_input.MIN_DISPLACEMENT_PX}
        executed = bool(moved)
    result = {'status': 'executed' if executed else 'input_unavailable',
              'scenario': ctx['args'].scenario,
              'role': role, 'plan': plan, 'events': events,
              'segment_verdicts': segment_verdicts,
              'movement_evidence': evidence,
              'guard': guard.summary(),
              'started_utc': utc_now(),
              'duration_ms': int((time.monotonic() - started) * 1000)}
    write_json(out, result)
    return result
def live_window_identity(user, hwnd, desktop_guard):
    """Read the cached HWND's live identity; never re-resolve a new window.

    The registered class procedure is read with the ANSI GetClassLongPtrA
    GCLP_WNDPROC accessor.  IsWindowUnicode may be true while the W getter
    returns an opaque call-procedure handle, so it is recorded only and never
    compared against 0x623800.
    """
    user.IsWindow.argtypes = [wintypes.HWND]
    user.IsWindow.restype = wintypes.BOOL
    handle = wintypes.HWND(hwnd)
    if not bool(user.IsWindow(handle)):
        return {'exists': False, 'hwnd': int(hwnd)}
    owner = wintypes.DWORD()
    thread_id = int(user.GetWindowThreadProcessId(
        handle, ctypes.byref(owner)) or 0)
    name = ctypes.create_unicode_buffer(128)
    user.GetClassNameW(handle, name, len(name))
    ctypes.set_last_error(0)
    proc = int(user.GetClassLongPtrA(handle, -24))
    error = ctypes.get_last_error()
    thread_desktop = None
    thread_desktop_error = None
    if thread_id > 0:
        thread_desktop, thread_desktop_error = desktop_guard._query_name(
            desktop_guard.user32.GetThreadDesktop(thread_id))
    return {'exists': True, 'hwnd': int(hwnd), 'pid': int(owner.value),
            'thread_id': thread_id, 'class': name.value,
            'registered_class_proc': proc, 'class_proc_error': error,
            'thread_desktop': thread_desktop,
            'thread_desktop_error': thread_desktop_error}


def live_process_identity(process):
    """Identity of the already-opened case process; no new PID/name lookup."""
    return {'alive': bool(process.alive()), 'path': str(process.path),
            'created_filetime': int(process.created_filetime)}


def scenario_stop_predicate(ctx):
    """Map an optional case stop event/callable to a plain predicate."""
    value = ctx.get('stop_event') or ctx.get('stop')
    if value is None:
        return None
    if callable(value):
        return value
    is_set = getattr(value, 'is_set', None)
    return is_set if callable(is_set) else None


def qa_virtual_call(ctx, role, kind, mask=None, ttl_ms=None, actor_id=None):
    """One bounded Py2.3 arm_direction/status call through the own helper.

    Reuses the already verified isolated-interpreter script path; it does not
    post a window message, press a real key or switch desktop/foreground.
    """
    role_ctx = ctx['clients'][role]
    if kind == 'status':
        label = 'qa-input-status'
        call = 'qalt_qa_input.status()'
    else:
        require(kind == 'arm_direction', 'unknown QA virtual input call %r' % kind)
        label = 'qa-input-arm-%d' % int(mask)
        call = ('qalt_qa_input.arm_direction(%d, %d, %d)'
                % (int(mask), int(ttl_ms), int(actor_id)))
    target = role_ctx['qa'] / (label + '.txt')
    if target.exists():
        target.unlink()
    body = ("import qqtfeatures as qalt_qa_input\n"
            "qalt_result=%s\n" % call +
            "qalt_out=open(%s,'w')\n" % ('u' + ascii(str(target))) +
            "qalt_out.write(str(qalt_result))\nqalt_out.close()\n")
    legacy.run_ui(ctx, role, label, body)
    require(target.is_file(), '%s QA virtual input %s result missing' % (role, label))
    return target.read_text(encoding='ascii')


def qa_virtual_scenario(ctx, role, process, pin, user):
    """Bounded device-buffer direction scenario with native read-back.

    Only the QA-only private-input pyd exposes arm_direction/status.  The
    expected actor id comes from the current native local actor, never from a
    user argument.  Movement needs a real >= 1 px native position delta; a
    zero-device-sample status or a non-stopped actor after release fails.
    """
    import private_virtual_input as qvi
    from private_virtual_input import VirtualInputRefusal
    role_ctx = ctx['clients'][role]
    identity = ctx['report'].get('input_windows', {}).get(role, {})
    import desktop as desktop_guard
    expected_name = os.environ.get('QQT_PEERLAB_DESKTOP_NAME')

    def verify_target():
        return private_input.target_verdict(pin, {
            'desktop': desktop_guard.require_owned_desktop(
                expected_name=expected_name),
            'process': live_process_identity(process),
            'window': live_window_identity(user, pin.hwnd, desktop_guard)})

    def runner(kind, mask=None, ttl_ms=None, actor_id=None):
        verdict = verify_target()
        require(verdict.get('ok') is True,
                'QA virtual input target changed before helper call')
        import qa_renderer as qa_input_renderer
        require(sha256(Path(pin.client_path).parent / 'qqtfeatures.pyd')
                == qa_input_renderer.QA_INPUT_PYD_SHA,
                'QA virtual input module changed before helper call')
        return qa_virtual_call(ctx, role, kind, mask, ttl_ms, actor_id)

    start = local_player_position(process.read)
    require(start.get('actor_id'), 'native local actor id is missing')
    status0 = qvi.parse_status_result(runner('status'))
    # The real adapter starts unarmed/unbound: installed may still be 0 and
    # same_binding is 0 until the first arm.  Only the real context contract is
    # required here; the bound state is checked after each arm.
    verdict0 = qvi.initial_verdict(status0,
                                  expected_actor_id=start['actor_id'])
    require(verdict0['ok'],
            'QA virtual input initial context refused: %s'
            % ', '.join(verdict0['reasons']))
    session = qvi.VirtualInputSession(
        runner=runner, verify_target=verify_target,
        read_position=lambda: local_player_position(process.read),
        expected_actor_id=start['actor_id'],
        scene_generation=int(status0['scene_generation']),
        deadline=ctx.get('deadline_monotonic'),
        stop=scenario_stop_predicate(ctx),
        ttl_ms=max(1, min(int(ctx['args'].probe_ms), qvi.TTL_MAX_MS)))
    result = None
    try:
        result = session.run_scenario(ctx['args'].scenario)
    finally:
        if session.armed or session.delivery_maybe:
            try:
                session.release()
            except VirtualInputRefusal as error:
                session.unreleased = session.unreleased or [session.armed_mask]
                session.events.append({'event': 'release_failed',
                                       'error': str(error)})
    require(result is not None, 'QA virtual input produced no scenario result')
    result['role'] = role
    result['window'] = identity
    result['pid'] = pin.pid
    result['created_filetime'] = pin.created_filetime
    result['start_position'] = start
    result['end_position'] = local_player_position(process.read)
    if result['end_position'].get('actor_id') != start['actor_id']:
        result['status'] = 'failed'
        result['error'] = 'local actor id changed during the QA input scenario'
    if session.unreleased:
        result['status'] = 'failed'
        result['error'] = 'direction was not released on a proven target: %r' \
            % session.unreleased
    write_json(role_ctx['out'] / 'scenario-result.json', result)
    return result


def scenario_worker(ctx, role):
    role_ctx = ctx['clients'][role]
    result = {'status': 'failed', 'role': role, 'scenario': ctx['args'].scenario}
    process = None
    guard = None
    try:
        admission = ctx['report'].get('scenario_admission') or {}
        require(admission.get('allowed') is True
                and admission.get('mode') == 'movement',
                'movement scenario was not admitted; refusing to post keys')
        time.sleep(1.5)
        process = diagnostics.WindowsProcess(role_ctx['pid'])
        require(process.path == (role_ctx['client_root'] / 'Client.exe').resolve(),
                'scenario PID path mismatch')
        require(process.created_filetime == role_ctx['created_filetime'],
                'scenario PID creation identity changed')
        import desktop as desktop_guard
        expected_name = os.environ.get('QQT_PEERLAB_DESKTOP_NAME')
        identity = desktop_guard.require_owned_desktop(
            expected_name=expected_name)
        require(identity.get('verified') is True
                and identity.get('input_distinct') is True,
                'scenario desktop is not a verified owned non-input desktop')
        desktop_name = identity['current_desktop']
        launch = read_json(role_ctx['out'] / 'launch.json')
        main_thread = int(launch.get('main_thread_id') or 0)
        require(main_thread > 0, 'scenario main thread ID is missing')
        main_name, main_error = desktop_guard._query_name(
            desktop_guard.user32.GetThreadDesktop(main_thread))
        require(not main_error and main_name
                and main_name.casefold() == desktop_name.casefold(),
                'scenario main-thread desktop mismatch: %r / %r'
                % (main_name, main_error))
        window, proc, user = find_qq_tang_window(role_ctx['pid'])
        live = live_window_identity(user, window['hwnd'], desktop_guard)
        require(live.get('exists') is True
                and live.get('pid') == role_ctx['pid']
                and live.get('class') == QQ_TANG_WINDOW_CLASS
                and live.get('registered_class_proc') == QQ_TANG_WINDOW_PROC,
                'scenario window identity is not the pinned own window')
        pin = private_input.TargetPin(
            role=role, pid=role_ctx['pid'],
            created_filetime=role_ctx['created_filetime'],
            client_path=(role_ctx['client_root'] / 'Client.exe').resolve(),
            hwnd=window['hwnd'], window_thread_id=live['thread_id'],
            main_thread_id=main_thread, desktop_name=desktop_name)
        guard = private_input.GuardedTarget(
            pin,
            verify=lambda: {
                'desktop': desktop_guard.require_owned_desktop(
                    expected_name=expected_name),
                'process': live_process_identity(process),
                'window': live_window_identity(user, pin.hwnd, desktop_guard)},
            post=lambda vk, down: post_key(user, pin.hwnd, vk, down),
            deadline=ctx.get('deadline_monotonic'),
            stop=scenario_stop_predicate(ctx))
        ctx['report'].setdefault('input_windows', {})[role] = {
            'class': window['class'], 'registered_class_proc': hex(proc),
            'procedure_validation': window['procedure_validation'],
            'rectangle': window['rectangle'],
            'pin': pin.as_dict(), 'live': live}
        if getattr(ctx['args'], 'qa_virtual_input', False):
            # QA-only virtual direction source: no PostMessage probe and no
            # key-state guard; the session drives the frozen device buffer via
            # the pyd's arm_direction/status and reads the real actor back.
            scenario = qa_virtual_scenario(ctx, role, process, pin, user)
            result['virtual_input'] = scenario
            result['input_method'] = 'qa_private_input_device_buffer'
            result['scenario'] = {'status': scenario['status'],
                                  'scenario': scenario['scenario'],
                                  'movement_evidence': {
                                      'max_displacement_px': max(
                                          [row['detail'].get('delta_px', 0.0)
                                           for row in scenario['steps']
                                           if row.get('event') == 'hold'] or [0.0]),
                                      'threshold_px': scenario['limits']['threshold_px'],
                                      'source': 'native_local_actor_position'},
                                  'stop_observation': scenario['stop_observation']}
            if scenario.get('status') != 'executed':
                result['status'] = 'input_unavailable'
                result['error'] = (scenario.get('error')
                                   or 'no >= %.1f px native local-actor '
                                   'displacement' % scenario['limits']['threshold_px'])
                ctx['report']['scenario_failures'] = True
                return
            result['status'] = 'passed'
            return
        probe = input_probe(ctx, role, process, window, user, guard)
        result['input_probe'] = probe
        if probe['status'] != 'passed':
            result['status'] = 'input_unavailable'
            result['error'] = 'no arrow-key direction moved the local player'
            ctx['report']['scenario_failures'] = True
            return
        plan_result = run_scenario(ctx, role, process, window, user, probe, guard)
        result['scenario'] = plan_result
        if plan_result.get('status') != 'executed':
            result['status'] = 'input_unavailable'
            result['error'] = ('scenario plan produced no >= %s px local-actor '
                               'displacement' % private_input.MIN_DISPLACEMENT_PX)
            ctx['report']['scenario_failures'] = True
            return
        result['status'] = 'passed'
    except BaseException as error:
        result['status'] = ('refused' if isinstance(
            error, private_input.InputGuardRefusal) else 'failed')
        result['error'] = str(error)
        if isinstance(error, private_input.InputGuardRefusal):
            result['guard_refusal'] = error.report
        result['traceback'] = traceback.format_exc()
        ctx['report']['scenario_failures'] = True
    finally:
        if guard is not None:
            guard.release_all('scenario_worker_finally')
            if guard.unreleased:
                # A key that could not be released while the same target was
                # proven must fail the case even if every earlier step passed.
                ctx['report']['scenario_failures'] = True
                result['status'] = 'failed'
                result['unreleased_keys'] = list(guard.unreleased)
                result['error'] = ('keys remained pressed after the scenario: '
                                   '%r' % guard.unreleased)
            result['guard_final'] = guard.summary()
        if process is not None:
            process.close()
        ctx['report'].setdefault('scenarios', {})[role] = result
        write_json(role_ctx['out'] / 'scenario-result.json', result)
# --- capture -----------------------------------------------------------------
def verify_hooks(process, client_root, pyd_base, layout):
    """Bind Client.exe native callsites to pyd-base-relative bridge RVAs.

    Client.exe is a fixed-base image at 0x400000; native callsite addresses
    are absolute Client VAs (0x5D0A54 etc.).  pyd_base is the ASLR load base
    of qqtfeatures.pyd and is used only for pyd RVA targets.  Mixing these
    two bases is a bug: a fixed Client callsite must never be formed as
    pyd_base + RVA - 0x400000.
    """
    client = (client_root / 'Client.exe').resolve()
    data = client.read_bytes()
    require(__import__('hashlib').sha256(data).hexdigest() == CLIENT_SHA,
            'runtime hook binding requires the pinned Client.exe')
    matches = [(base, size) for path, base, size in process.modules()
               if path == client]
    require(len(matches) == 1 and matches[0][0] == CLIENT_BASE,
            'Client.exe must be loaded once at the fixed 0x400000 base')
    client_base = matches[0][0]
    hooks = []
    for native_rva, role in HOOK_SITES:
        call = client_base + native_rva - CLIENT_BASE
        code = process.read(call, 5)
        require(code is not None and len(code) == 5 and code[0] == 0xe8,
                'native callsite 0x%X is not a call' % native_rva)
        target = (call + 5 + struct.unpack_from('<i', code, 1)[0]) & 0xffffffff
        require(target == pyd_base + layout['bridge_rvas'][role],
                'callsite %s does not target the pinned bridge' % role)
        hooks.append({'native_rva': native_rva, 'bridge': role,
                      'bridge_symbol': layout['bridge_symbols'][role],
                      'module_target_rva': layout['bridge_rvas'][role]})
    call = client_base + DRAW_HOOK_SITE - CLIENT_BASE
    code = process.read(call, 5)
    require(code is not None and len(code) == 5 and code[0] == 0xe9,
            'native draw hook is missing')
    target = (call + 5 + struct.unpack_from('<i', code, 1)[0]) & 0xffffffff
    require(target == pyd_base + layout['draw_rva'],
            'native draw hook is not the pinned draw bridge')
    hooks.append({'native_rva': DRAW_HOOK_SITE, 'bridge': 'draw',
                  'bridge_symbol': layout.get('draw_symbol', DRAW_SYMBOL),
                  'module_target_rva': layout['draw_rva']})
    require(len(hooks) == 5, 'exactly five native hooks are required')
    return hooks
def capture_role(ctx, role, sample):
    role_ctx = ctx['clients'][role]
    layout = ctx['layouts'][role]
    client_root = role_ctx['client_root']
    out = role_ctx['out']
    process = diagnostics.WindowsProcess(role_ctx['pid'])
    try:
        require(process.path == (client_root / 'Client.exe').resolve(),
                '%s capture PID path mismatch' % role)
        require(process.created_filetime == role_ctx['created_filetime'],
                '%s capture PID creation identity changed' % role)
        modules = process.modules()
        client_path = (client_root / 'Client.exe').resolve()
        client_matches = [(base, size) for path, base, size in modules
                          if path == client_path]
        require(len(client_matches) == 1 and client_matches[0][0] == CLIENT_BASE,
                '%s Client.exe must be loaded once at 0x400000' % role)
        matched = [(base, size) for path, base, size in modules
                   if path == Path(layout['module'])]
        require(len(matched) == 1, '%s pinned pyd must be loaded exactly once' % role)
        base, size = matched[0]
        require(size == layout['image_size'], '%s loaded pyd size mismatch' % role)
        require(autonomy.normalized_header_matches(
            process.read(base, layout['header_probe_bytes']), base, layout),
            '%s loaded pyd header differs from disk' % role)
        code = autonomy.verify_runtime_code(process.read, base, layout)
        hooks = verify_hooks(process, client_root, base, layout)
        # The game slot is an absolute Client.exe VA, not pyd base + RVA.
        game_address = GAME_SLOT
        require(game_address == 0x80724c, 'game slot binding moved')
        frame_address = base + layout['frame_rva']
        require(0x10000 <= frame_address + layout['frame_state_bytes'] < 0x100000000,
                '%s frame state address is outside the x86 space' % role)
        address = base + layout['symbol_rva']
        require(0x10000 <= address + layout['total_bytes'] < 0x100000000,
                '%s diagnostic address is outside the x86 space' % role)
        reader = LayoutRingReader(layout)
        identity = IdentityMap()
        records_path = out / 'autonomy-records.jsonl'
        scenes_path = out / 'scene-samples.jsonl'
        resources_path = out / 'resources.jsonl'
        begin = time.monotonic()
        deadline = ctx.get('deadline_monotonic')
        emitted_records = 0
        emitted_contexts = 0
        stopped = 'duration_reached'
        next_scene, next_resource, next_header, next_context = 0.0, 0.0, 0.0, 0.0
        context_by_identity = {}
        context_budget = ctx['args'].context_max_events
        scene_samples = []
        resource_samples = []
        bounded = None
        with records_path.open('xb') as raw_records, \
                scenes_path.open('xb') as raw_scenes, \
                resources_path.open('xb') as raw_resources:
            bounded = autonomy.BoundedOutput(raw_records, ctx['args'].max_role_bytes)
            bounded.emit(dict(
                event='start', schema='qqt-peer-nopath-capture-v1',
                utc=autonomy.utc(), role=role,
                variant=ctx['args'].variant,
                experiment_role=ctx['report'].get('experiment_role'),
                pid=role_ctx['pid'],
                created_filetime=role_ctx['created_filetime'],
                client_sha256=CLIENT_SHA,
                module_sha256=layout['sha256'],
                module_size=size, symbol=layout['symbol'],
                symbol_rva=layout['symbol_rva'],
                header_bytes=layout['header_bytes'],
                capacity=layout['capacity'],
                record_bytes=layout['record_bytes'],
                fields=layout['fields'],
                id_min=layout['id_min'], id_max=layout['id_max'],
                header_names=list(reader.header_names),
                frame_symbol=layout['frame_symbol'],
                frame_rva=layout['frame_rva'],
                frame_state_bytes=layout['frame_state_bytes'],
                bridge_symbols=layout['bridge_symbols'],
                installed_hooks=hooks,
                runtime_code_sections=code,
                context_period_ms=ctx['args'].context_period_ms,
                context_max_identities=ctx['args'].context_max_identities,
                context_relation='asynchronous_after_diagnostic_record',
                context_fields=['read_context', 'read_target_context'],
                request_seconds=ctx['args'].seconds,
                seconds=ctx['args'].seconds,
                max_bytes=ctx['args'].max_role_bytes,
                stability='two_equal_record_copies_and_publication_window',
                identity_policy=('full_tuple_in_memory; anonymous token + '
                                 'observation identity_epoch only; legacy '
                                 'scene_generation alias is not a real scene '
                                 'lifecycle; no raw pointers'),
                limitation=('NoPath and target-region observations are '
                            'asynchronous scalar samples, not synchronized '
                            'callbacks or visual acceptance.')))
            raw_records.flush()
            while True:
                elapsed = time.monotonic() - begin
                if elapsed >= ctx['args'].seconds:
                    stopped = 'duration_reached'
                    break
                if deadline is not None and time.monotonic() >= deadline:
                    stopped = 'deadline_reached'
                    break
                if not process.alive():
                    stopped = 'process_exited'
                    break
                events = reader.poll(process.read, address)
                now = time.monotonic()
                context_due = now - begin >= next_context
                context_candidates = []
                for event in events:
                    if event.get('event') == 'gap':
                        event['capture_s'] = round(time.monotonic() - begin, 6)
                        if not bounded.emit(event):
                            stopped = 'output_byte_limit'
                            break
                        continue
                    if event.get('event') != 'record':
                        continue
                    generation, token = identity.assign(event, reader.last_header)
                    event['identity'] = token
                    event['identity_epoch'] = generation
                    # Legacy alias; do not describe this as scene lifecycle.
                    event['scene_generation'] = generation
                    if event.get('kind') == 1 and context_due:
                        context_candidates.append(event)
                    public = {key: value for key, value in event.items()
                              if key not in ('game', 'entity', 'sprite', 'controller')}
                    public['capture_s'] = round(time.monotonic() - begin, 6)
                    if not bounded.emit(public):
                        stopped = 'output_byte_limit'
                        break
                    emitted_records += 1
                    if emitted_contexts >= context_budget:
                        context_due = False
                if stopped != 'duration_reached':
                    break
                if context_due and context_candidates:
                    # Newest records first; at most a few identities per window.
                    seen = set()
                    selected = []
                    for event in reversed(context_candidates):
                        key = (event['scene_generation'], event['identity'])
                        if key in seen:
                            continue
                        last = context_by_identity.get(event['identity'])
                        if last is not None and now - last < ctx['args'].context_period_ms / 1000.0:
                            continue
                        seen.add(key)
                        selected.append(event)
                        if len(selected) >= ctx['args'].context_max_identities:
                            break
                    for event in selected:
                        key = (event['scene_generation'], event['identity'])
                        context_by_identity[event['identity']] = now
                        for name, function in (
                                ('context', autonomy.read_context),
                                ('target_context', autonomy.read_target_context)):
                            value = function(process.read, game_address, event)
                            value['identity'] = event['identity']
                            value['identity_epoch'] = event['identity_epoch']
                            value['scene_generation'] = event['scene_generation']
                            value['capture_s'] = round(time.monotonic() - begin, 6)
                            value['relation'] = 'asynchronous_after_diagnostic_record'
                            if not bounded.emit(value):
                                stopped = 'output_byte_limit'
                                break
                            emitted_contexts += 1
                        if stopped != 'duration_reached':
                            break
                    next_context = (time.monotonic() - begin) + \
                        ctx['args'].context_period_ms / 1000.0
                if stopped != 'duration_reached':
                    break
                elapsed = time.monotonic() - begin
                if elapsed >= next_scene:
                    value = scene_sample_ext(process.read, frame_address, layout)
                    value['capture_s'] = round(elapsed, 6)
                    value['identity_epoch'] = identity.generation
                    value['scene_generation'] = identity.generation
                    raw_scenes.write((json.dumps(value, separators=(',', ':'))
                                      + '\n').encode('utf-8'))
                    raw_scenes.flush()
                    scene_samples.append(value)
                    next_scene = elapsed + 1.0
                if elapsed >= next_resource:
                    metrics = process.metrics()
                    metrics['capture_s'] = round(elapsed, 6)
                    raw_resources.write((json.dumps(metrics, separators=(',', ':'))
                                         + '\n').encode('utf-8'))
                    raw_resources.flush()
                    resource_samples.append(metrics)
                    next_resource = elapsed + 1.0
                if elapsed >= next_header:
                    if not bounded.emit(dict(event='header',
                                             capture_s=round(elapsed, 6),
                                             non_atomic_counters=reader.last_header,
                                             reader=reader.summary())):
                        stopped = 'output_byte_limit'
                        break
                    raw_records.flush()
                    next_header = elapsed + 1.0
                remaining = min(ctx['args'].seconds - elapsed,
                                (deadline - time.monotonic()) if deadline else 1.0)
                if remaining > 0:
                    time.sleep(min(0.01, remaining))
            stop_predicate = scenario_stop_predicate(ctx)
            drain = dict(budget_s=round(autonomy.FINAL_DRAIN_SECONDS, 6),
                         cutoff=None, status=None, attempts=0, seconds=0.0,
                         freeze_seconds=0.0, emitted_records=0,
                         published_after_cutoff=0)
            if stopped == 'duration_reached':
                # Same reviewed final-drain contract as canonical capture():
                # fixed cutoff, one shared short deadline including freeze,
                # and stop/alive/hard-deadline checks before every read.
                drain_start = time.monotonic()
                drain_deadline = drain_start + autonomy.FINAL_DRAIN_SECONDS
                if deadline is not None:
                    drain_deadline = min(drain_deadline, deadline)

                def stop_reason():
                    if stop_predicate is not None and stop_predicate():
                        return 'stop_requested'
                    if not process.alive():
                        return 'process_exited'
                    if deadline is not None and time.monotonic() >= deadline:
                        return 'deadline'
                    return None

                def mapping(reason):
                    return ('stop_requested' if reason == 'stop_requested'
                            else 'process_exited' if reason == 'process_exited'
                            else 'final_drain_deadline')

                try:
                    reason = stop_reason()
                    if reason:
                        stopped = mapping(reason)
                        drain['status'] = reason
                    elif time.monotonic() >= drain_deadline:
                        stopped = 'final_drain_deadline'
                        drain['status'] = 'deadline'
                    else:
                        freeze_start = time.monotonic()
                        cutoff = reader.freeze(process.read, address)
                        drain['freeze_seconds'] = round(
                            time.monotonic() - freeze_start, 6)
                        drain['cutoff'] = cutoff
                        reason = stop_reason()
                        if reason:
                            stopped = mapping(reason)
                            drain['status'] = reason
                        elif time.monotonic() >= drain_deadline:
                            stopped = 'final_drain_deadline'
                            drain['status'] = 'deadline'
                        else:
                            events = reader.drain(process.read, address, cutoff,
                                                  drain_deadline,
                                                  stop=stop_reason)
                            drain.update(status=reader.drain_status,
                                         attempts=reader.drain_attempts,
                                         published_after_cutoff=max(
                                             0, reader.previous_published - cutoff))
                            for event in events:
                                event['capture_s'] = round(
                                    time.monotonic() - begin, 6)
                                event['final_drain'] = True
                                if event.get('event') == 'gap':
                                    if not bounded.emit(event):
                                        stopped = 'output_byte_limit'
                                        break
                                    continue
                                if event.get('event') != 'record':
                                    continue
                                generation, token = identity.assign(
                                    event, reader.last_header)
                                event['identity'] = token
                                event['identity_epoch'] = generation
                                event['scene_generation'] = generation
                                public = {key: value for key, value in event.items()
                                          if key not in ('game', 'entity', 'sprite',
                                                         'controller')}
                                public['capture_s'] = round(
                                    time.monotonic() - begin, 6)
                                public['final_drain'] = True
                                if not bounded.emit(public):
                                    stopped = 'output_byte_limit'
                                    break
                                emitted_records += 1
                                drain['emitted_records'] += 1
                            if stopped == 'duration_reached':
                                status = reader.drain_status
                                if status != 'complete':
                                    if status in ('stop_requested', 'process_exited'):
                                        stopped = status
                                    elif status == 'deadline':
                                        stopped = 'final_drain_deadline'
                                    elif status == 'attempt_limit':
                                        stopped = 'final_drain_attempt_limit'
                                    else:
                                        stopped = 'final_drain_incomplete'
                except Exception as error:
                    stopped = 'final_drain_error'
                    drain.update(status='error',
                                 attempts=reader.drain_attempts,
                                 error_type=type(error).__name__,
                                 detail=str(error))
                    if not drain.get('freeze_seconds'):
                        drain['freeze_seconds'] = round(
                            time.monotonic() - drain_start, 6)
                    if drain['cutoff'] is not None:
                        drain['published_after_cutoff'] = max(
                            0, reader.previous_published - drain['cutoff'])
                drain['seconds'] = round(time.monotonic() - drain_start, 6)
            end = dict(event='end', schema='qqt-peer-nopath-capture-v1',
                       utc=autonomy.utc(), reason=stopped,
                       seconds=round(time.monotonic() - begin, 6),
                       emitted_records=emitted_records,
                       emitted_context_events=emitted_contexts,
                       final_drain=drain, reader=reader.summary())
            bounded.emit(end, final=True)
        sample['autonomy'] = {
            'capture_file': str(records_path),
            'scene_file': str(scenes_path),
            'resource_file': str(resources_path),
            'module_sha256': layout['sha256'],
            'symbol': layout['symbol'],
            'symbol_rva': layout['symbol_rva'],
            'header_bytes': layout['header_bytes'],
            'record_bytes': layout['record_bytes'],
            'capacity': layout['capacity'],
            'fields': layout['fields'],
            'runtime_code_sections': code,
            'installed_hooks': hooks,
            'end': end,
            'records': emitted_records,
            'context_events': emitted_contexts,
        }
        sample['frame_state_rva'] = layout['frame_rva']
        scene = scene_samples
        require(len(scene) >= 2, '%s scene sampling produced too few samples' % role)
        require(all(row.get('status') == 'sampled_async' for row in scene),
                '%s scene sampling was incomplete' % role)
        hostflags = {row.get('hostflag') for row in scene}
        require(len(hostflags) == 1, '%s host flag changed during the sample' % role)
        sample['hostflag'] = hostflags.pop()
        require(sample['hostflag'] == (1 if role == 'host' else 0),
                '%s is not the expected real host/guest role' % role)
        maps = {(row.get('game_id'), row.get('map_id')) for row in scene
                if row.get('status') == 'sampled_async'}
        require(maps == {tuple(ctx['report']['scene_identity'])},
                '%s scene identity differs from the started match: %r' % (role, maps))
        clocks = [row['scene_clock_ms'] for row in scene if 'scene_clock_ms' in row]
        require(len(clocks) >= 2, '%s scene clock is unavailable' % role)
        advanced = (clocks[-1] - clocks[0]) & 0xffffffff
        require(0 < advanced < 0x80000000,
                '%s scene clock did not advance during the sample: %r' % (role, advanced))
        sample['scene'] = {
            'game_id': ctx['report']['scene_identity'][0],
            'map_id': ctx['report']['scene_identity'][1],
            'scene_clock_start_ms': clocks[0],
            'scene_clock_end_ms': clocks[-1],
            'scene_clock_advanced_ms': advanced,
            'scene_state': scene[-1].get('scene_state'),
            'host_actor_id': scene[0].get('host_actor_id'),
            'local_actor_id': scene[0].get('local_actor_id'),
            'scene_samples': len(scene),
        }
        declared = [row['fps']['declared'] for row in scene
                    if row.get('fps') and row['fps'].get('enabled')]
        sample['fps'] = {'configured': ctx['args'].fps,
                         'observed': sorted(set(declared))}
        if not declared:
            raise RuntimeError('frame timing state unavailable; frame cap not verified')
        require(set(declared) == {ctx['args'].fps},
                '%s observed frame cap %r differs from --fps %d'
                % (role, sorted(set(declared)), ctx['args'].fps))
        sample['resources'] = resource_summary(resource_samples)
        analysis_path = out / 'nopath-summary.json'
        segments_path = out / 'freeze-segments.jsonl'
        analyze_args = analyze.make_args(
            capture=records_path, output=analysis_path,
            segments_output=segments_path,
            max_tick_gap_ms=100, max_native_step_px=16,
            min_native_move_px=0.5, large_display_step_px=16,
            min_duration_ms=100)
        analysis = analyze.summarize_file(records_path, analysis_path,
                                          analyze_args, segments_path)
        sample['analysis'] = {
            'summary_file': str(analysis_path),
            'segments_file': str(segments_path),
            'kind1_records': analysis['kind1_records'],
            'kind0_records': analysis['kind0_records'],
            'freeze': analysis['freeze_summary'],
            'no_path': analysis['no_path_summary'],
            'offset': analysis['offset_summary'],
            'coverage': analysis['coverage'],
            'context': analysis['context_summary'],
            'split_counts': analysis['split_counts'],
        }
        sample['status'] = 'sampled'
    finally:
        process.close()
def resource_summary(samples):
    if not samples:
        return {'samples': 0}
    deltas = []
    for before, after in zip(samples, samples[1:]):
        wall = after['capture_s'] - before['capture_s']
        if wall <= 0:
            continue
        deltas.append((after['cpu_seconds'] - before['cpu_seconds']) / wall)
    cpu_count = os.cpu_count() or 1
    working = [row['working_set_bytes'] for row in samples]
    private = [row['private_bytes'] for row in samples]
    return {
        'samples': len(samples),
        'cpu_one_core_average': round(sum(deltas) / len(deltas), 4) if deltas else None,
        'cpu_one_core_max': round(max(deltas), 4) if deltas else None,
        'cpu_percent_of_machine_average': (round(100.0 * (sum(deltas) / len(deltas))
                                                 / cpu_count, 3)
                                           if deltas else None),
        'working_set_start_bytes': working[0],
        'working_set_end_bytes': working[-1],
        'working_set_max_bytes': max(working),
        'private_start_bytes': private[0],
        'private_end_bytes': private[-1],
        'private_max_bytes': max(private),
        'note': ('Cumulative process CPU/memory samples once per second; '
                 'CPU is one-core fraction, not an in-game frame metric.'),
    }
def validate_role_record_requirements(host_kind0, host_kind1,
                                          guest_kind0, guest_kind1):
    """Host may be N/A; guest must prove both native tick and draw paths.

    This is a scenario-capture requirement, not a performance threshold and
    not proof that NoPath or display freeze is fixed.
    """
    require(host_kind0 >= 0 and host_kind1 >= 0,
            'host record counts cannot be negative')
    require(guest_kind0 > 0 and guest_kind1 > 0,
            'guest must emit both kind0 native ticks and kind1 draws '
            '(got kind0=%d kind1=%d); do not claim the secondary native '
            'path was tested' % (guest_kind0, guest_kind1))
    return {'host': 'NA' if host_kind0 == 0 and host_kind1 == 0
            else 'observed', 'guest': 'native-tick-and-draw'}


def capture_both(ctx):
    samples = {}
    failures = {}
    threads = []
    scenario_thread = None
    def worker(role):
        sample = {'schema': 'qqt-peer-nopath-live-sample-v1',
                  'scenario': SCENARIO, 'variant': ctx['args'].variant,
                  'role': role, 'client_sha256': CLIENT_SHA,
                  'pyd_sha256': ctx['clients'][role]['pyd_sha'],
                  'launcher_core_sha256': ctx['clients'][role]['core_sha'],
                  'pid': ctx['clients'][role]['pid'],
                  'created_filetime': ctx['clients'][role]['created_filetime'],
                  'practice_status': ctx['report'].get('practice_status', {}).get(role),
                  'requested_seconds': ctx['args'].seconds,
                  'started_utc': utc_now()}
        samples[role] = sample
        try:
            capture_role(ctx, role, sample)
        except BaseException as error:
            failures[role] = error
            sample['status'] = 'failed'
            sample['error'] = str(error)
            sample['traceback'] = traceback.format_exc()
    for role in ('host', 'guest'):
        thread = threading.Thread(target=worker, args=(role,), name='sample-' + role)
        threads.append(thread)
        thread.start()
    if ctx['args'].scenario != 'passive':
        scenario_thread = threading.Thread(
            target=scenario_worker, args=(ctx, ctx['args'].move_role),
            name='scenario-' + ctx['args'].move_role)
        scenario_thread.start()
    for thread in threads:
        thread.join(240)
    if scenario_thread is not None:
        scenario_thread.join(60)
    require(all(not thread.is_alive() for thread in threads),
            'autonomy capture thread did not finish')
    require(scenario_thread is None or not scenario_thread.is_alive(),
            'scenario thread did not finish')
    require(not failures, 'autonomy capture failed: %r' % failures)
    require(all(sample.get('status') == 'sampled' for sample in samples.values()),
            'autonomy sample is incomplete: %r'
            % {role: sample.get('status') for role, sample in samples.items()})
    require({sample.get('hostflag') for sample in samples.values()} == {0, 1},
            'the two clients did not report one real host and one peer: %r'
            % {role: sample.get('hostflag') for role, sample in samples.items()})
    guest_analysis = samples['guest'].get('analysis') or {}
    host_analysis = samples['host'].get('analysis') or {}
    ctx['report']['record_path_requirement'] = validate_role_record_requirements(
        int(host_analysis.get('kind0_records') or 0),
        int(host_analysis.get('kind1_records') or 0),
        int(guest_analysis.get('kind0_records') or 0),
        int(guest_analysis.get('kind1_records') or 0))
    host_scene = samples['host']['scene']
    guest_scene = samples['guest']['scene']
    require(host_scene.get('game_id') == guest_scene.get('game_id')
            and host_scene.get('map_id') == guest_scene.get('map_id'),
            'host/guest do not share the same scene identity')
    require(host_scene.get('host_actor_id') == guest_scene.get('host_actor_id'),
            'host/guest disagree on the peer host actor short ID')
    require(host_scene.get('local_actor_id') == host_scene.get('host_actor_id'),
            'host local actor is not the peer host actor')
    require(guest_scene.get('local_actor_id') != guest_scene.get('host_actor_id'),
            'guest local actor equals the host short ID')
    require(ctx['report'].get('scene_first') is not None,
            'missing pre-capture scene identity')
    if ctx['args'].scenario != 'passive':
        result = ctx['report'].get('scenarios', {}).get(ctx['args'].move_role, {})
        require(result.get('status') == 'passed',
                'scenario/%s did not pass: %s'
                % (ctx['args'].move_role, result.get('error') or result.get('status')))
    for role, sample in samples.items():
        write_json(ctx['clients'][role]['out'] / 'sample.json', sample)
    ctx['report']['samples'] = samples
# --- cleanup -----------------------------------------------------------------
def stop_client(ctx, role):
    role_ctx = ctx['clients'].get(role, {})
    pid = role_ctx.get('pid')
    if not pid:
        return None
    record = {'pid': pid, 'stopped': False}
    kernel = ctypes.WinDLL('kernel32', use_last_error=True)
    kernel.OpenProcess.argtypes = [wintypes.DWORD, wintypes.BOOL, wintypes.DWORD]
    kernel.OpenProcess.restype = wintypes.HANDLE
    kernel.QueryFullProcessImageNameW.argtypes = [wintypes.HANDLE, wintypes.DWORD,
                                                  wintypes.LPWSTR, ctypes.POINTER(wintypes.DWORD)]
    kernel.GetProcessTimes.argtypes = [wintypes.HANDLE] + [ctypes.POINTER(wintypes.FILETIME)] * 4
    kernel.TerminateProcess.argtypes = [wintypes.HANDLE, wintypes.UINT]
    kernel.WaitForSingleObject.argtypes = [wintypes.HANDLE, wintypes.DWORD]
    kernel.CloseHandle.argtypes = [wintypes.HANDLE]
    handle = kernel.OpenProcess(0x100000 | 0x1000 | 0x0400 | 0x0001, False, pid)
    if not handle:
        record['reason'] = 'own process is already gone'
        return record
    try:
        path = ctypes.create_unicode_buffer(32768)
        size = wintypes.DWORD(len(path))
        times = [wintypes.FILETIME() for _ in range(4)]
        ok_path = kernel.QueryFullProcessImageNameW(handle, 0, path, ctypes.byref(size))
        ok_times = kernel.GetProcessTimes(handle, *[ctypes.byref(t) for t in times])
        created = (times[0].dwHighDateTime << 32) | times[0].dwLowDateTime
        if (ok_path and Path(path.value).resolve()
                == (role_ctx['client_root'] / 'Client.exe').resolve()
                and ok_times and created == role_ctx['created_filetime']):
            require(kernel.TerminateProcess(handle, 0) != 0,
                    '%s own client terminate failed' % role)
            require(kernel.WaitForSingleObject(handle, 5000) == 0,
                    '%s own client did not exit before file restoration' % role)
            record['stopped'] = True
        else:
            record['reason'] = 'exact path/creation identity check refused'
    finally:
        kernel.CloseHandle(handle)
    return record
def cleanup(ctx):
    summary = ctx['report']
    for role in ('guest', 'host'):
        try:
            summary.setdefault('cleanup', {})[role] = stop_client(ctx, role)
        except Exception as error:
            summary.setdefault('cleanup', {})[role] = {'error': str(error)}
    for role in ('host', 'guest'):
        helper = ctx['clients'].get(role, {}).get('login')
        if helper is None:
            continue
        try:
            helper.wait(timeout=30)
        except subprocess.TimeoutExpired:
            helper.terminate()
            helper.wait(timeout=10)
            summary['cleanup'].setdefault('login_terminated', []).append(role)
        finally:
            for stream in ctx['clients'][role].get('streams', ()):
                stream.close()
    server = ctx.get('server')
    if server is not None and server.poll() is None:
        summary['stop_event'] = smoke.signal_own_stop(server.pid)
        try:
            server.wait(timeout=40)
        except subprocess.TimeoutExpired:
            server.terminate()
            server.wait(timeout=10)
            summary['cleanup']['server_terminated'] = True
    if server is not None:
        summary['server_exit_code'] = server.returncode
    if ctx.get('clients'):
        time.sleep(2)
        restored = {}
        for role in ('host', 'guest'):
            role_ctx = ctx['clients'].get(role) or {}
            if not role_ctx.get('original_pyd_sha256'):
                continue
            try:
                restored[role] = restore_role_files(
                    role_ctx['role_root'], role_ctx['out'] / 'originals',
                    role_ctx['original_pyd_sha256'],
                    role_ctx['original_core_sha256'],
                    role_ctx.get('created_package_configs', []))
                write_json(role_ctx['role_root'] / '.qqt-isolated-ui-fixture.json', {
                    'pid': 0,
                    'executable': str(role_ctx['client_root'] / 'Client.exe'),
                    'sha256': CLIENT_SHA,
                })
            except Exception as error:
                restored[role] = {'error': str(error)}
                summary['status'] = 'failed'
            qa_record = (ctx.get('qa_renderer') or {}).get(role)
            if qa_record:
                try:
                    import qa_renderer
                    summary.setdefault('qa_renderer_restore', {})[role] = (
                        qa_renderer.restore_graphics(
                            role_ctx['role_root'], qa_record))
                except Exception as error:
                    summary.setdefault('qa_renderer_restore', {})[role] = {
                        'error': str(error)}
                    summary['status'] = 'failed'
        summary['clients_restored'] = restored
    user = ctypes.WinDLL('user32')
    user.GetForegroundWindow.restype = wintypes.HWND
    summary['foreground_after'] = int(user.GetForegroundWindow() or 0)
def prepare_package_configs(role_ctx):
    package_configs = role_ctx['role_root'] / 'configs'
    backup = role_ctx['out'] / 'originals/package-configs'
    backup.mkdir(parents=True, exist_ok=True)
    created = []
    for name in ('network.json', 'server-directory-local-ui.json'):
        target = package_configs / name
        if target.exists():
            shutil.copy2(target, backup / name)
        else:
            created.append(target)
    role_ctx['created_package_configs'] = created
def parse_move_vks(value):
    result = []
    for token in str(value).split(','):
        token = token.strip()
        if not token:
            continue
        number = int(token, 0)
        require(1 <= number <= 0xff, 'move VK outside 1..255: %s' % token)
        if number not in result:
            result.append(number)
    require(result, 'at least one move VK is required')
    return tuple(result)
def qa_admission_inputs(path, module_dir):
    """Load one optional Root QA renderer admission and verify source pins.

    Only reached when the operator passes --qa-renderer-manifest.  The normal
    baseline/candidate paths never import qa_renderer, so their behaviour is
    unchanged.  A DS pair review is not Root authority.
    """
    import qa_renderer
    admission = qa_renderer.load_admission(path)
    sources = qa_renderer.verify_source_pins(admission, module_dir)
    overrides = qa_renderer.native_layout_overrides(admission)
    return admission, sources, overrides


def parse_deadline(value):
    if not value:
        return None
    text = str(value).strip()
    if text.endswith('Z'):
        text = text[:-1] + '+00:00'
    deadline = datetime.fromisoformat(text)
    if deadline.tzinfo is None:
        deadline = deadline.replace(tzinfo=timezone.utc)
    return deadline.astimezone(timezone.utc)
class _MockHookProcess:
    """Tiny mock for hook address regression; no process is opened."""

    def __init__(self, client_path, memory):
        self.client_path = client_path
        self.memory = dict(memory)

    def modules(self):
        return [(self.client_path, CLIENT_BASE, 0x200000)]

    def read(self, address, length):
        return self.memory.get(address, b'')[:length] or None


def _jump_bytes(opcode, call, target):
    relative = (target - (call + 5)) & 0xffffffff
    return bytes([opcode]) + struct.pack('<I', relative)


def hook_mock_regression(host_root, layout):
    """Prove Client absolute callsites bind to pyd-base-relative targets.

    This is a mock-address test: it never starts a client, opens a process or
    reads live memory.  It catches the pyd-base/Client-base confusion and a
    zero-delta call target.
    """
    client = (host_root / 'runtime/client-patched/Client.exe').resolve()
    pyd_base = 0x10000000
    memory = {}
    for native_rva, role in HOOK_SITES:
        call = CLIENT_BASE + native_rva - CLIENT_BASE
        memory[call] = _jump_bytes(0xe8, call,
                                   pyd_base + layout['bridge_rvas'][role])
    draw_call = CLIENT_BASE + DRAW_HOOK_SITE - CLIENT_BASE
    memory[draw_call] = _jump_bytes(0xe9, draw_call,
                                    pyd_base + layout['draw_rva'])
    client_root = host_root / 'runtime/client-patched'
    process = _MockHookProcess(client, memory)
    hooks = verify_hooks(process, client_root, pyd_base, layout)
    require(len(hooks) == 5, 'mock positive path must bind five hooks')
    # Zero-delta: a relative call with displacement 0 targets its own next
    # instruction, not the pinned bridge; this must be refused.
    tick_call = CLIENT_BASE + HOOK_SITES[1][0] - CLIENT_BASE
    zero = dict(memory)
    zero[tick_call] = bytes([0xE8, 0x00, 0x00, 0x00, 0x00])
    refused_zero = False
    try:
        verify_hooks(_MockHookProcess(client, zero), client_root, pyd_base, layout)
    except RuntimeError:
        refused_zero = True
    require(refused_zero, 'zero-delta hook target was not refused')
    # Mixed-base bug: target = Client base + pyd RVA must also be refused.
    mixed = dict(memory)
    mixed[tick_call] = _jump_bytes(
        0xe8, tick_call, CLIENT_BASE + layout['bridge_rvas']['tick'])
    refused_mixed = False
    try:
        verify_hooks(_MockHookProcess(client, mixed), client_root, pyd_base, layout)
    except RuntimeError:
        refused_mixed = True
    require(refused_mixed, 'Client-base + pyd-RVA hook target was not refused')
    return {'client_base': hex(CLIENT_BASE), 'pyd_base': hex(pyd_base),
            'positive_hooks': len(hooks), 'zero_delta_refused': refused_zero,
            'mixed_base_refused': refused_mixed,
            'game_slot_absolute': GAME_SLOT == 0x80724c}


RESTORED_BACKUP_DIR = (WORKSPACE / 'audit' / 'nopath-live'
                       / 'af-256-passive-r1' / 'originals')


def restored_pair_source():
    """Locate the proven D42/3d8 pair without trusting the live lab.

    Root may currently have the candidate pair installed in native-lab; using
    it as the restore source would be wrong.  Prefer the preserved case
    originals, then a lab only if its exact hashes are still D42.
    """
    candidates = [
        (RESTORED_BACKUP_DIR / 'client-patched/qqtfeatures.pyd',
         RESTORED_BACKUP_DIR / 'bin/qqt-launcher-core.exe'),
        (LAB / 'host/runtime/client-patched/qqtfeatures.pyd',
         LAB / 'host/runtime/bin/qqt-launcher-core.exe'),
    ]
    for pyd, core in candidates:
        if (pyd.is_file() and core.is_file()
                and sha256(pyd) == RESTORED_PYD_SHA
                and sha256(core) == RESTORED_CORE_SHA):
            return pyd, core
    raise RuntimeError('no preserved D42/3d8 original pair is available')


def roundtrip_regression():
    """Install/restore two roles with different pairs in a temp tree.

    No client is started and the real native-lab is not written.  This catches
    the case-root backup bug: host and guest must keep separate
    out/originals directories, and an interrupted setup's pre-recorded
    original hashes must still restore both roles.
    """
    base = WORKSPACE / 'audit' / 'nopath-live-tests' / ('roundtrip-' + utc_stamp())
    require(not base.exists(), 'use a fresh roundtrip directory')
    base.mkdir(parents=True)
    source_af = base / 'source-af'
    source_d42 = base / 'source-d42'
    for directory in (source_af, source_d42):
        directory.mkdir()
    shutil.copy2(DEFAULT_BASELINE_MODULE_DIR / 'qqtfeatures.pyd',
                 source_af / 'qqtfeatures.pyd')
    shutil.copy2(DEFAULT_BASELINE_MODULE_DIR / 'qqt-launcher-core.exe',
                 source_af / 'qqt-launcher-core.exe')
    d42_pyd, d42_core = restored_pair_source()
    shutil.copy2(d42_pyd, source_d42 / 'qqtfeatures.pyd')
    shutil.copy2(d42_core, source_d42 / 'qqt-launcher-core.exe')
    roles = {
        # role: (install source, target pyd/core, original pyd/core,
        #        original source)
        'host': (source_af, BASELINE_PYD_SHA, BASELINE_CORE_SHA,
                 RESTORED_PYD_SHA, RESTORED_CORE_SHA, source_d42),
        'guest': (source_d42, RESTORED_PYD_SHA, RESTORED_CORE_SHA,
                  BASELINE_PYD_SHA, BASELINE_CORE_SHA, source_af),
    }
    roots, outs, originals = {}, {}, {}
    for role, (source, target_pyd, target_core, original_pyd,
               original_core, original_source) in roles.items():
        root = base / role
        client_root = root / 'runtime/client-patched'
        client_root.mkdir(parents=True)
        (root / 'runtime/bin').mkdir(parents=True)
        (root / 'configs').mkdir(parents=True)
        shutil.copy2(LAB / 'host/runtime/client-patched/Client.exe',
                     client_root / 'Client.exe')
        shutil.copy2(LAB / 'host/runtime/bin/qqt-login-immediate.exe',
                     root / 'runtime/bin/qqt-login-immediate.exe')
        shutil.copy2(original_source / 'qqtfeatures.pyd',
                     client_root / 'qqtfeatures.pyd')
        shutil.copy2(original_source / 'qqt-launcher-core.exe',
                     root / 'runtime/bin/qqt-launcher-core.exe')
        # A failed setup may have already recorded the original pair before
        # install_pair; this simulates the ctx record main writes.
        originals[role] = {'original_pyd_sha256': original_pyd,
                           'original_core_sha256': original_core}
        roots[role] = root
        outs[role] = base / 'out' / role
        outs[role].mkdir(parents=True)
    host_install = install_pair('host', roots['host'], source_af,
                                BASELINE_PYD_SHA, BASELINE_CORE_SHA,
                                outs['host'])
    guest_install = install_pair('guest', roots['guest'], source_d42,
                                 RESTORED_PYD_SHA, RESTORED_CORE_SHA,
                                 outs['guest'])
    require(host_install['original_pyd_sha256'] == RESTORED_PYD_SHA,
            'host pre-install pair was not recorded')
    require(guest_install['original_pyd_sha256'] == BASELINE_PYD_SHA,
            'guest pre-install pair was not recorded')
    host_backup = outs['host'] / 'originals/client-patched/qqtfeatures.pyd'
    guest_backup = outs['guest'] / 'originals/client-patched/qqtfeatures.pyd'
    require(sha256(host_backup) == RESTORED_PYD_SHA,
            'host backup was overwritten by guest')
    require(sha256(guest_backup) == BASELINE_PYD_SHA,
            'guest backup was overwritten by host')
    require(sha256(roots['host'] / 'runtime/client-patched/qqtfeatures.pyd')
            == BASELINE_PYD_SHA, 'host target pair not installed')
    require(sha256(roots['guest'] / 'runtime/client-patched/qqtfeatures.pyd')
            == RESTORED_PYD_SHA, 'guest target pair not installed')
    # Simulate an interrupted setup: restore from the ctx record and each
    # role's own backup without running a client.
    for role in ('host', 'guest'):
        restore_role_files(roots[role], outs[role] / 'originals',
                           originals[role]['original_pyd_sha256'],
                           originals[role]['original_core_sha256'], [])
    require(sha256(roots['host'] / 'runtime/client-patched/qqtfeatures.pyd')
            == RESTORED_PYD_SHA, 'host did not restore its original pair')
    require(sha256(roots['guest'] / 'runtime/client-patched/qqtfeatures.pyd')
            == BASELINE_PYD_SHA, 'guest did not restore its original pair')
    require(sha256(roots['host'] / 'runtime/bin/qqt-launcher-core.exe')
            == RESTORED_CORE_SHA, 'host core did not restore')
    require(sha256(roots['guest'] / 'runtime/bin/qqt-launcher-core.exe')
            == BASELINE_CORE_SHA, 'guest core did not restore')
    result = {'status': 'roundtrip passed',
              'root': str(base),
              'host_original': RESTORED_PYD_SHA[:12],
              'guest_original': BASELINE_PYD_SHA[:12],
              'separate_role_backups': True,
              'interrupted_setup_restore': True,
              'clients_started': False}
    print(json.dumps(result, ensure_ascii=False))
    return 0


def root_admission_regression():
    """Load Root's actual manifest and build the actual candidate layout.

    No client/process is started.  This is deliberately not a baseline mock:
    it checks all returned manifest fields (including draw_symbol), the actual
    new pyd/core hashes and sizes, and the dynamic PE/symbol-RVA resolution.
    """
    manifest = load_candidate_manifest(ROOT_ADMISSION,
                                       ROOT_ADMISSION.parent, LAB / 'host')
    required = ('pyd_sha256', 'core_sha256', 'pyd_size', 'core_size',
                'source_pyd', 'source_core', 'draw_symbol', 'frame_symbol',
                'frame_state_bytes', 'bridge_symbols')
    missing = [name for name in required if name not in manifest]
    require(not missing, 'manifest result misses fields: %s' % missing)
    layout = build_layout(
        DEFAULT_NM, manifest['source_pyd'], manifest['pyd_sha256'],
        normalize_diagnostics(manifest['diagnostics']),
        manifest['bridge_symbols'], manifest['frame_symbol'],
        manifest['frame_state_bytes'], manifest['draw_symbol'])
    require(layout['sha256'] == manifest['pyd_sha256'],
            'built layout SHA differs from the admitted pyd')
    require(layout['symbol_rva'] > 0 and layout['draw_rva'] > 0
            and layout['frame_rva'] > 0,
            'candidate layout has a zero RVA')
    result = {
        'status': 'root admission passed',
        'manifest': str(ROOT_ADMISSION),
        'manifest_sha256': manifest['manifest_sha256'],
        'pyd_sha256': manifest['pyd_sha256'],
        'core_sha256': manifest['core_sha256'],
        'pyd_size': manifest['pyd_size'],
        'core_size': manifest['core_size'],
        'draw_symbol': manifest['draw_symbol'],
        'layout_symbol': layout['symbol'],
        'symbol_rva': layout['symbol_rva'],
        'record_bytes': layout['record_bytes'],
        'capacity': layout['capacity'],
        'bridge_rvas': layout['bridge_rvas'],
        'frame_rva': layout['frame_rva'],
        'draw_rva': layout['draw_rva'],
        'clients_started': False,
    }
    print(json.dumps(result, ensure_ascii=False))
    return 0


def fault_injection_regression():
    """Inject a second install copy failure after ctx registration.

    The temp role starts as D42, target is AF; the core copy is failed after
    the pyd copy.  ctx['clients']['host'] is registered before install, as in
    main; cleanup() is then used to restore from that ctx and the role's own
    backup.  No client is started.
    """
    base = WORKSPACE / 'audit' / 'nopath-live-tests' / ('fault-inject-' + utc_stamp())
    require(not base.exists(), 'use a fresh fault-injection directory')
    base.mkdir(parents=True)
    role_root = base / 'host'
    client_root = role_root / 'runtime/client-patched'
    client_root.mkdir(parents=True)
    (role_root / 'runtime/bin').mkdir(parents=True)
    (role_root / 'configs').mkdir(parents=True)
    shutil.copy2(LAB / 'host/runtime/client-patched/Client.exe',
                 client_root / 'Client.exe')
    shutil.copy2(LAB / 'host/runtime/bin/qqt-login-immediate.exe',
                 role_root / 'runtime/bin/qqt-login-immediate.exe')
    d42_pyd, d42_core = restored_pair_source()
    shutil.copy2(d42_pyd, client_root / 'qqtfeatures.pyd')
    shutil.copy2(d42_core, role_root / 'runtime/bin/qqt-launcher-core.exe')
    source_af = base / 'source-af'
    source_af.mkdir()
    shutil.copy2(DEFAULT_BASELINE_MODULE_DIR / 'qqtfeatures.pyd',
                 source_af / 'qqtfeatures.pyd')
    shutil.copy2(DEFAULT_BASELINE_MODULE_DIR / 'qqt-launcher-core.exe',
                 source_af / 'qqt-launcher-core.exe')
    out = base / 'out/host'
    out.mkdir(parents=True)
    pin = {'role_root': role_root, 'client_root': client_root, 'out': out,
           'qa': role_root / 'qa', 'pid': 0, 'login': None,
           'original_pyd_sha256': RESTORED_PYD_SHA,
           'original_core_sha256': RESTORED_CORE_SHA,
           'original_pair_name': 'restored-d42-3d8ce8e1'}
    ctx = {'clients': {'host': pin}, 'report': {'status': 'failed'},
           'output': base, 'args': None}
    registered_before = 'host' in ctx['clients']
    real_copy = shutil.copy2
    failed = {'value': None, 'partial_pyd': None}
    target_core = role_root / 'runtime/bin/qqt-launcher-core.exe'
    def injected(source, target, *args, **kwargs):
        if Path(target).resolve() == target_core.resolve():
            raise OSError('injected second install copy failure')
        return real_copy(source, target, *args, **kwargs)
    shutil.copy2 = injected
    try:
        install_pair('host', role_root, source_af, BASELINE_PYD_SHA,
                     BASELINE_CORE_SHA, out)
    except OSError as error:
        failed['value'] = str(error)
        failed['partial_pyd'] = sha256(client_root / 'qqtfeatures.pyd')
    finally:
        shutil.copy2 = real_copy
        # This is the same finally path main uses after any setup failure.
        cleanup(ctx)
    partial_pyd = failed['partial_pyd']
    final_pyd = sha256(client_root / 'qqtfeatures.pyd')
    final_core = sha256(role_root / 'runtime/bin/qqt-launcher-core.exe')
    require(failed['value'] is not None, 'injected copy failure did not fire')
    require(partial_pyd == BASELINE_PYD_SHA,
            'partial install did not leave the new pyd for the test')
    require(final_pyd == RESTORED_PYD_SHA and final_core == RESTORED_CORE_SHA,
            'cleanup from registered ctx did not restore the original pair')
    result = {'status': 'fault injection passed',
              'root': str(base), 'injected': failed['value'],
              'ctx_registered_before_install': registered_before,
              'partial_target_pyd': partial_pyd[:12],
              'restored_pyd': final_pyd[:12],
              'restored_core': final_core[:12],
              'clients_started': False}
    print(json.dumps(result, ensure_ascii=False))
    return 0


def qa_renderer_regression():
    """Delegate to qa_renderer_test.py (synthetic, temp-lab only)."""
    spec = importlib.util.spec_from_file_location(
        'qa_renderer_test', Path(__file__).with_name('qa_renderer_test.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module.main(["--self-test"])


def qa_atomic_install_regression():
    """QA-mode install_pair is per-file atomic and recovers on failure.

    Temp tree only: starts as D42, target AF, with an injected failure on the
    second atomic replace (the core row).  The first (pyd) replace must be
    rolled back by the caller's registered ctx backup, so the role returns to
    its exact original pair and no staging temp is left behind.  No client is
    started and the real native-lab is never touched.
    """
    base = (WORKSPACE / 'audit' / 'nopath-live-tests'
            / ('qa-atomic-' + utc_stamp()))
    require(not base.exists(), 'use a fresh QA atomic install directory')
    base.mkdir(parents=True)
    role_root = base / 'host'
    client_root = role_root / 'runtime/client-patched'
    client_root.mkdir(parents=True)
    (role_root / 'runtime/bin').mkdir(parents=True)
    shutil.copy2(LAB / 'host/runtime/client-patched/Client.exe',
                 client_root / 'Client.exe')
    shutil.copy2(LAB / 'host/runtime/bin/qqt-login-immediate.exe',
                 role_root / 'runtime/bin/qqt-login-immediate.exe')
    d42_pyd, d42_core = restored_pair_source()
    shutil.copy2(d42_pyd, client_root / 'qqtfeatures.pyd')
    shutil.copy2(d42_core, role_root / 'runtime/bin/qqt-launcher-core.exe')
    source = base / 'source-af'
    source.mkdir()
    shutil.copy2(DEFAULT_BASELINE_MODULE_DIR / 'qqtfeatures.pyd',
                 source / 'qqtfeatures.pyd')
    shutil.copy2(DEFAULT_BASELINE_MODULE_DIR / 'qqt-launcher-core.exe',
                 source / 'qqt-launcher-core.exe')
    out = base / 'out/host'
    out.mkdir(parents=True)
    pyd = client_root / 'qqtfeatures.pyd'
    core = role_root / 'runtime/bin/qqt-launcher-core.exe'
    sizes = {'pyd': (source / 'qqtfeatures.pyd').stat().st_size,
             'core': (source / 'qqt-launcher-core.exe').stat().st_size}
    # 1. Happy path: both rows installed atomically with the exact pins.
    installed = install_pair('host', role_root, source, BASELINE_PYD_SHA,
                             BASELINE_CORE_SHA, out, atomic=True,
                             expected_sizes=sizes)
    require(installed['atomic_install'] is True,
            'QA install_pair did not take the atomic path')
    require(sha256(pyd) == BASELINE_PYD_SHA
            and sha256(core) == BASELINE_CORE_SHA,
            'atomic QA install did not install both pinned rows')
    require(not (client_root / 'qqtfeatures.pyd.qa-pair-tmp').exists()
            and not (role_root / 'runtime/bin/'
                     'qqt-launcher-core.exe.qa-pair-tmp').exists(),
            'atomic QA install left a staging temp file behind')
    # Restore the role to D42 for the failure case.
    restore_role_files(role_root, out / 'originals', RESTORED_PYD_SHA,
                       RESTORED_CORE_SHA, [])
    require(sha256(pyd) == RESTORED_PYD_SHA and sha256(core) == RESTORED_CORE_SHA,
            'test pre-state is not restored to D42')
    # 2. Second replace fails after the pyd was already replaced.
    pin = {'role_root': role_root, 'client_root': client_root, 'out': out,
           'qa': role_root / 'qa', 'pid': 0, 'login': None,
           'original_pyd_sha256': RESTORED_PYD_SHA,
           'original_core_sha256': RESTORED_CORE_SHA,
           'original_pair_name': 'restored-d42-3d8ce8e1'}
    ctx = {'clients': {'host': pin}, 'report': {'status': 'failed'},
           'output': base, 'args': None}
    calls = {'n': 0}
    real_replace = os.replace

    def flaky_replace(source_path, target_path):
        calls['n'] += 1
        if calls['n'] == 2:
            raise OSError('injected second atomic replace failure')
        return real_replace(source_path, target_path)

    failed = None
    try:
        install_pair('host', role_root, source, BASELINE_PYD_SHA,
                     BASELINE_CORE_SHA, out, atomic=True,
                     expected_sizes=sizes, replace_fn=flaky_replace)
    except OSError as error:
        failed = str(error)
    finally:
        cleanup(ctx)
    require(failed is not None
            and 'injected second atomic replace failure' in failed,
            'injected atomic replace failure did not surface')
    require(calls['n'] == 2,
            'atomic install did not reach the injected second replace')
    require(sha256(pyd) == RESTORED_PYD_SHA,
            'ctx cleanup did not restore the original pyd after a partial '
            'atomic install')
    require(sha256(core) == RESTORED_CORE_SHA,
            'the core row is still the original after the failed replace')
    require(not (client_root / 'qqtfeatures.pyd.qa-pair-tmp').exists()
            and not (role_root / 'runtime/bin/'
                     'qqt-launcher-core.exe.qa-pair-tmp').exists(),
            'failed atomic install left a staging temp file behind')
    # 3. A stale staging temp or an unpinned source must refuse before any
    # replace, leaving the target and the temp layout untouched.
    before_pyd = sha256(pyd)
    stale = client_root / 'qqtfeatures.pyd.qa-pair-tmp'
    stale.write_bytes(b'stale-partial-copy')
    refused = None
    try:
        install_pair('host', role_root, source, BASELINE_PYD_SHA,
                     BASELINE_CORE_SHA, out, atomic=True,
                     expected_sizes=sizes)
    except RuntimeError as error:
        refused = str(error)
    require(refused is not None and 'stale staging file' in refused,
            'install_pair accepted a stale staging temp file')
    require(sha256(pyd) == before_pyd,
            'refused install did not leave the target untouched')
    require(stale.read_bytes() == b'stale-partial-copy',
            'refused install deleted a staging file it did not create')
    stale.unlink()
    wrong_size = dict(sizes)
    wrong_size['pyd'] = sizes['pyd'] + 1
    refused = None
    try:
        install_pair('host', role_root, source, BASELINE_PYD_SHA,
                     BASELINE_CORE_SHA, out, atomic=True,
                     expected_sizes=wrong_size)
    except RuntimeError as error:
        refused = str(error)
    require(refused is not None and 'source size' in refused,
            'install_pair accepted an unpinned source size')
    require(sha256(pyd) == before_pyd,
            'size refusal did not leave the target untouched')
    result = {'status': 'qa atomic install passed',
              'root': str(base), 'atomic_pair': installed['atomic_install'],
              'injected': failed, 'replace_calls': calls['n'],
              'restored_pyd': sha256(pyd)[:12],
              'restored_core': sha256(core)[:12],
              'stale_staging_refused': True,
              'unpinned_size_refused': True,
              'clients_started': False,
              'real_lab_written': False}
    print(json.dumps(result, ensure_ascii=False))
    return 0


def _va_to_file_offset(pe, image_base, raw, address):
    for section in pe.sections:
        start = image_base + section.VirtualAddress
        if start <= address < start + max(section.Misc_VirtualSize,
                                          section.SizeOfRawData):
            return section.PointerToRawData + (address - start)
    raise RuntimeError('address 0x%X is outside the PE sections' % address)
def self_test():
    """Static ABI/pin checks; never starts a process or reads live memory."""
    import pefile
    host_root = LAB / 'host'
    client = (host_root / 'runtime/client-patched/Client.exe').resolve()
    require(client.is_file(), 'self-test Client.exe is missing')
    data = client.read_bytes()
    require(__import__('hashlib').sha256(data).hexdigest() == CLIENT_SHA,
            'self-test Client.exe is not the frozen dd27a8')
    require(b'QQTangWinClass' in data, 'QQTangWinClass string is missing')
    with pefile.PE(data=data, fast_load=True) as pe:
        base = pe.OPTIONAL_HEADER.ImageBase
        class_string = _va_to_file_offset(pe, base, data, 0x7D9D24)
        require(data[class_string:class_string + 15] == b'QQTangWinClass\x00',
                'QQTangWinClass name is not at the pinned VA')
        wndclass = _va_to_file_offset(pe, base, data, 0x42B4A7)
        require(data[wndclass:wndclass + 10] ==
                bytes.fromhex('c785b0fdffff00386200'),
                'QQTangWinClass WNDCLASS 0x623800 registration bytes changed')
        keydown = _va_to_file_offset(pe, base, data, 0x435C97)
        require(data[keydown:keydown + 7] ==
                bytes.fromhex('817dec00010000'),
                'WM_KEYDOWN dispatch bytes changed')
        set_key = _va_to_file_offset(pe, base, data, 0x435AF0)
        require(b'\x80\xca\x01' in data[set_key:set_key + 0x180],
                'CInput::SetKeyDown down-bit write is missing')
        require(b'\x89\x84\x8a\x00\x01\x00\x00' in data[set_key:set_key + 0x180],
                'CInput::SetKeyDown timestamp write is missing')
        require(b'GetKeyboardState' not in data and b'GetKeyState' not in data,
                'unexpected keyboard-state API changed the input inference')
    manifest_dir = DEFAULT_BASELINE_MODULE_DIR.resolve()
    layout = build_layout(
        Path(r'E:\Tools\llvm-mingw-20260922-ucrt-x86_64\bin\llvm-nm.exe'),
        manifest_dir / 'qqtfeatures.pyd', BASELINE_PYD_SHA,
        normalize_diagnostics(v1_diagnostics()), DEFAULT_BRIDGE_SYMBOLS,
        FRAME_STATE_SYMBOL, FRAME_STATE_BYTES)
    require(layout['symbol_rva'] == 1762140 and layout['record_bytes'] == 96
            and layout['capacity'] == 512, 'AF baseline diagnostic layout changed')
    require(layout['bridge_rvas'] == {'receive': 122000, 'tick': 122032,
                                      'advance': 122048, 'align': 122064},
            'AF baseline bridge RVAs changed')
    require(layout['draw_rva'] == 60448, 'AF baseline draw RVA changed')
    identity = IdentityMap()
    header = {'resets': 0}
    first = identity.assign({'game': 0x10000, 'entity': 0x11000,
                             'controller': 0x12000, 'sprite': 0x13000,
                             'id': 30300}, header)
    other_sprite = identity.assign({'game': 0x10000, 'entity': 0x11000,
                                    'controller': 0x12000, 'sprite': 0x14000,
                                    'id': 30300}, header)
    same = identity.assign({'game': 0x10000, 'entity': 0x11000,
                            'controller': 0x12000, 'sprite': 0x13000,
                            'id': 30300}, header)
    require(first[1] != other_sprite[1], 'IdentityMap merged different sprites')
    require(first == same, 'IdentityMap did not keep a stable full tuple')
    validate_role_record_requirements(0, 0, 1, 1)
    for pair in ((0, 0, 0, 0), (0, 0, 1, 0), (0, 0, 0, 1)):
        refused = False
        try:
            validate_role_record_requirements(*pair)
        except RuntimeError:
            refused = True
        require(refused, 'guest record-path negative case was accepted: %r' % (pair,))
    mock = hook_mock_regression(host_root, layout)
    analyze_result = analyze.self_test()
    print(json.dumps({'status': 'self-test passed',
                      'client_sha256': CLIENT_SHA,
                      'window_class': QQ_TANG_WINDOW_CLASS,
                      'registered_class_proc': hex(QQ_TANG_WINDOW_PROC),
                      'keydown_handler_rva': 0x35C40,
                      'set_key_down_rva': 0x35AF0,
                      'baseline_layout': {key: layout[key] for key in
                                          ('symbol_rva', 'record_bytes',
                                           'capacity', 'bridge_rvas',
                                           'frame_rva', 'draw_rva')},
                      'identity_sprite_test': True,
                      'guest_record_requirement_test': True,
                      'hook_mock_regression': mock,
                      'analyzer_self_test': analyze_result == 0},
                     ensure_ascii=False))
    return 0
def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--variant', choices=('baseline', 'candidate'))
    parser.add_argument('--module-dir', type=Path,
                        help='baseline defaults to the old paired-final AF pair; '
                             'candidate requires an explicit manifest')
    parser.add_argument('--candidate-manifest', type=Path)
    parser.add_argument('--server-package', type=Path, default=DEFAULT_SERVER_PACKAGE)
    parser.add_argument('--host-client', type=Path, default=LAB / 'host')
    parser.add_argument('--guest-client', type=Path, default=LAB / 'guest')
    parser.add_argument('--ui-helper', type=Path, default=DEFAULT_UI_HELPER)
    parser.add_argument('--nm', type=Path, default=DEFAULT_NM)
    parser.add_argument('--output', type=Path)
    parser.add_argument('--fps', type=int, choices=(64, 128, 256))
    parser.add_argument('--seconds', type=float, default=60,
                        help='bounded capture window (30..120 seconds)')
    parser.add_argument('--deadline-utc', help='absolute UTC deadline; stop before it')
    parser.add_argument('--scenario', choices=('passive', 'move-probe',
                                               'move-loop', 'stop-turn'),
                        default='passive')
    parser.add_argument('--move-role', choices=('guest', 'host'), default='guest')
    parser.add_argument('--move-vks', default=','.join(str(vk) for vk in DEFAULT_MOVE_VKS))
    parser.add_argument('--probe-ms', type=int, default=300)
    parser.add_argument('--max-role-bytes', type=int, default=32 * 1024 * 1024)
    parser.add_argument('--context-period-ms', type=int, default=100)
    parser.add_argument('--context-max-identities', type=int, default=8)
    parser.add_argument('--context-max-events', type=int, default=5000)
    parser.add_argument('--allow-same-as-formal-baseline', action='store_true')
    parser.add_argument('--qa-renderer-manifest', type=Path,
                        help='optional Root QA-only renderer admission '
                             '(private desktop exploration; never formal)')
    parser.add_argument('--qa-virtual-input', action='store_true',
                        help='explicit QA-only private direction input through '
                             'the v2-private-input-qa-root-build pyd; never '
                             'PostMessage, real keyboard or product input')
    parser.add_argument('--self-test', action='store_true')
    parser.add_argument('--qa-renderer-self-test', action='store_true')
    parser.add_argument('--qa-atomic-install-self-test',
                        action='store_true')
    parser.add_argument('--roundtrip-self-test', action='store_true')
    parser.add_argument('--root-admission-self-test', action='store_true')
    parser.add_argument('--fault-injection-self-test', action='store_true')
    args = parser.parse_args()
    if args.self_test:
        return self_test()
    if args.qa_renderer_self_test:
        return qa_renderer_regression()
    if args.qa_atomic_install_self_test:
        return qa_atomic_install_regression()
    if args.roundtrip_self_test:
        return roundtrip_regression()
    if args.root_admission_self_test:
        return root_admission_regression()
    if args.fault_injection_self_test:
        return fault_injection_regression()
    # Desktop admission below is mandatory. Windows stay on that separate
    # non-input desktop; moving them across the user's virtual-screen bounds
    # is unnecessary and can fail on a non-input desktop.
    args.offscreen = False
    require(args.variant in ('baseline', 'candidate'), '--variant is required')
    require(args.fps in (64, 128, 256), '--fps is required')
    require(os.name == 'nt', 'Windows native clients are required')
    require(30 <= args.seconds <= 120, '--seconds must stay in 30..120')
    require(50 <= args.probe_ms <= 1000, '--probe-ms must stay in 50..1000')
    require(50 <= args.context_period_ms <= 1000,
            '--context-period-ms must stay in 50..1000')
    require(1 <= args.context_max_identities <= 32,
            '--context-max-identities must stay in 1..32')
    require(0 <= args.context_max_events <= 20000,
            '--context-max-events must stay in 0..20000')
    require(1024 * 1024 <= args.max_role_bytes <= 256 * 1024 * 1024,
            '--max-role-bytes must stay in 1..256 MiB')
    args.move_vks = parse_move_vks(args.move_vks)
    # Root independently verified the hidden desktop wrapper with real
    # synthetic windows. Every native driver must still prove its own
    # actual thread desktop before any lab writes or process launch.
    import desktop as desktop_guard
    try:
        desktop_isolation = desktop_guard.require_owned_desktop(
            expected_name=os.environ.get('QQT_PEERLAB_DESKTOP_NAME'))
    except desktop_guard.DesktopRefusal as error:
        raise RuntimeError('native cases require a verified owned hidden '
                           'desktop: %s' % error)
    # Movement scenarios stay refused here.  They are admitted only after the
    # Root QA admission parses and the same desktop is verified again below;
    # Default/unknown desktops and movement without a QA admission never pass.
    deadline = parse_deadline(args.deadline_utc)
    now = datetime.now(timezone.utc)
    if deadline is not None:
        require((deadline - now).total_seconds() > 90,
                'deadline is too close to finish a bounded case')
    server_pkg = args.server_package.resolve()
    require(server_pkg.is_dir()
            and (server_pkg / 'configs/server-directory-local-ui.json').is_file(),
            'server package is incomplete')
    host_root = args.host_client.resolve()
    guest_root = args.guest_client.resolve()
    require(host_root == (LAB / 'host').resolve()
            and guest_root == (LAB / 'guest').resolve(),
            'only this task owned native-lab/host and guest may be modified')
    for role_root in (host_root, guest_root):
        require(role_root.is_dir(), 'missing owned client: %s' % role_root)
        marker = read_json(role_root / '.qqt-isolated-ui-fixture.json')
        require(marker.get('pid') == 0 and marker.get('sha256') == CLIENT_SHA,
                'owned fixture is not marked idle with the pinned Client')
        require(not role_root.is_relative_to(server_pkg),
                'owned fixture overlaps the server package')
    require(args.nm.is_file(), 'llvm-nm is required')
    require(args.ui_helper.is_file(), 'isolated UI helper is required')
    require(sha256(args.ui_helper) == UI_HELPER_SHA,
            'isolated UI helper SHA mismatch')
    proc = subprocess.run(
        ['powershell.exe', '-NoProfile', '-Command',
         "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8; "
         "Get-CimInstance Win32_Process -Filter \"Name='Client.exe'\" | "
         "Select-Object ExecutablePath | ConvertTo-Json -Compress"],
        capture_output=True, timeout=20, check=True,
        creationflags=subprocess.CREATE_NO_WINDOW)
    rows = json.loads(proc.stdout.decode('utf-8-sig').strip() or '[]')
    if isinstance(rows, dict):
        rows = [rows]
    own_images = {(host_root / 'runtime/client-patched/Client.exe').resolve(),
                  (guest_root / 'runtime/client-patched/Client.exe').resolve()}
    require(not any(row.get('ExecutablePath')
                    and Path(row['ExecutablePath']).resolve() in own_images
                    for row in rows),
            'an owned fixture Client is already running')
    module_dir = args.module_dir.resolve() if args.module_dir else None
    qa_manifest = args.qa_renderer_manifest
    qa_admission = None
    qa_sources = None
    if qa_manifest is not None:
        # Optional explicit QA renderer pairing.  A DS pair review is not Root
        # authority, so this refuses unless a Root QA admission parses.
        qa_admission, qa_sources, qa_overrides = qa_admission_inputs(
            qa_manifest, module_dir)
    else:
        qa_overrides = {}
    # The explicit --qa-virtual-input flag exists only for the Root-reviewed
    # private-input pyd; old AF/V2 pairs may not carry it, and the new pyd may
    # not run without it.  Unknown/old pairs and Default desktops stay refused.
    import private_virtual_input as qa_virtual_input_gate
    qa_virtual_errors = qa_virtual_input_gate.flag_admission_errors(
        args, qa_admission)
    require(not qa_virtual_errors, 'QA virtual input gate refused: %s'
            % ', '.join(qa_virtual_errors))
    manifest = None
    if args.variant == 'baseline':
        if qa_admission is None:
            require(args.candidate_manifest is None,
                    'baseline does not accept a candidate manifest')
            module_dir = module_dir or DEFAULT_BASELINE_MODULE_DIR.resolve()
            require((module_dir / 'qqtfeatures.pyd').is_file()
                    and (module_dir / 'qqt-launcher-core.exe').is_file(),
                    'baseline module directory is incomplete')
            require(sha256(module_dir / 'qqtfeatures.pyd') == BASELINE_PYD_SHA,
                    'baseline pyd is not af40319b')
            require(sha256(module_dir / 'qqt-launcher-core.exe') == BASELINE_CORE_SHA,
                    'baseline core is not dc2cf95')
        else:
            # QA baseline: the admitted pyd must still be the AF native row,
            # and the QA core/graphics rows come from the same QA source dir.
            require(args.candidate_manifest is None,
                    'a QA baseline case does not accept --candidate-manifest')
            require(qa_admission['pyd_kind'] == 'af-formal-baseline',
                    'a QA baseline case requires the AF native pyd row')
            require(sha256(module_dir / 'qqtfeatures.pyd')
                    == qa_admission['pyd_sha256'],
                    'QA baseline pyd does not match the admission')
            require(sha256(module_dir / 'qqt-launcher-core.exe')
                    == qa_admission['core_sha256'],
                    'QA baseline core does not match the admission')
        diagnostics = normalize_diagnostics(v1_diagnostics())
        primary_pyd = BASELINE_PYD_SHA
        primary_core = (qa_admission['core_sha256'] if qa_admission
                        else BASELINE_CORE_SHA)
        bridge_symbols = DEFAULT_BRIDGE_SYMBOLS
        frame_symbol, frame_bytes = FRAME_STATE_SYMBOL, FRAME_STATE_BYTES
        draw_symbol = DRAW_SYMBOL
        experiment_role = ('current formal 1.31 AF40319b/DC2CF95 baseline; '
                           'not the new NoPath candidate')
        if qa_admission is not None:
            require(primary_core != BASELINE_CORE_SHA,
                    'a QA baseline case must use the QA core, not the formal core')
            experiment_role = ('QA-only private renderer exploration: AF pyd '
                               '%s + QA core %s + QA scaler/translator; never '
                               'formal 1.31'
                               % (primary_pyd[:12], primary_core[:12]))
    else:
        require(module_dir is not None, 'candidate requires --module-dir')
        require(args.candidate_manifest is not None,
                'candidate requires an explicit Root --candidate-manifest')
        manifest = load_candidate_manifest(args.candidate_manifest, module_dir,
                                           host_root)
        diagnostics = normalize_diagnostics(manifest['diagnostics'])
        primary_pyd, primary_core = manifest['pyd_sha256'], manifest['core_sha256']
        require(primary_pyd != RESTORED_PYD_SHA,
                'candidate pyd is the old restored D42; refuse')
        if not args.allow_same_as_formal_baseline:
            require((primary_pyd, primary_core) != (BASELINE_PYD_SHA, BASELINE_CORE_SHA),
                    'candidate pair equals the formal AF baseline; use --variant baseline')
        bridge_symbols = manifest['bridge_symbols']
        frame_symbol = manifest['frame_symbol']
        frame_bytes = manifest['frame_state_bytes']
        draw_symbol = manifest['draw_symbol']
        experiment_role = ('manifest-admitted NoPath candidate %s'
                           % primary_pyd[:12])
        if qa_admission is not None:
            # QA + candidate: the QA admission must name this exact native pyd
            # and its QA core; only the core and graphics rows are separately
            # approved.  Any other pyd/core pairing is refused.
            require(qa_admission['pyd_sha256'] == primary_pyd,
                    'QA admission pyd does not match the candidate manifest pyd')
            require(qa_admission['core_sha256'] == primary_core,
                    'QA admission core does not match the candidate manifest core')
            expected_kind = ('v2-private-input-qa-root-build'
                             if getattr(args, 'qa_virtual_input', False)
                             else 'v2-root-admission')
            require(qa_admission['pyd_kind'] == expected_kind,
                    'QA candidate pyd kind does not match the explicit input mode')
            experiment_role = ('QA-only private renderer exploration: '
                               + ('virtual-input V2' if getattr(
                                   args, 'qa_virtual_input', False) else 'V2')
                               + ' pyd '
                               '%s + QA core %s + QA scaler/translator; never '
                               'formal 1.31'
                               % (primary_pyd[:12], primary_core[:12]))
    if qa_admission is not None and qa_overrides:
        # The V2 native reference names its own bridge/frame/draw symbols; the
        # RVAs are still resolved from the actual admitted pyd below.
        if qa_overrides.get('bridge_symbols'):
            bridge_symbols = qa_overrides['bridge_symbols']
        if qa_overrides.get('frame_symbol'):
            frame_symbol = qa_overrides['frame_symbol']
        if qa_overrides.get('frame_state_bytes'):
            frame_bytes = qa_overrides['frame_state_bytes']
        if qa_overrides.get('draw_symbol'):
            draw_symbol = qa_overrides['draw_symbol']
        if qa_overrides.get('diagnostics'):
            diagnostics = normalize_diagnostics(qa_overrides['diagnostics'])
    # Movement admission: only a Root-QA-issued QA case on the verified owned
    # non-input desktop with an explicit deadline may post keys.  This runs
    # before any output/case directory exists, so a refusal leaves no case.
    scenario_admission = private_input.movement_admission(
        args.scenario, qa_admission=qa_admission,
        desktop=desktop_isolation, deadline_text=args.deadline_utc)
    if args.scenario != 'passive':
        require(scenario_admission['allowed'],
                'movement scenario refused: %s'
                % ', '.join(scenario_admission['reasons']))
        require(deadline is not None,
                'movement scenarios require an explicit --deadline-utc')
    output = args.output or (WORKSPACE / 'audit' / 'nopath-live'
                             / ('%s-%s-%d-%s' % (utc_stamp(), args.variant,
                                                 args.fps, args.scenario)))
    output = output.resolve()
    require(not output.exists(), 'use a fresh output directory')
    require(output.is_relative_to((WORKSPACE / 'audit').resolve()),
            'output must be a new child of this task audit directory')
    require(not output.is_relative_to(TREE), 'output must stay outside the Git tree')
    require(not output.is_relative_to(server_pkg),
            'output must stay outside the released package')
    for role_root in (host_root, guest_root):
        require(not output.is_relative_to(role_root),
                'output must stay outside the owned client')
    output.mkdir(parents=True)
    report = {
        'status': 'failed', 'started_utc': utc_now(), 'scenario': SCENARIO,
        'variant': args.variant, 'experiment_role': experiment_role,
        'desktop_isolation': desktop_isolation,
        'output': str(output), 'fps': args.fps, 'seconds': args.seconds,
        'behaviour': ('owned host/guest copies only; fresh private loopback '
                      'server; original room UI on verified hidden desktop; '
                      'no global input or focus change'),
        'baseline_pin': {'pyd': BASELINE_PYD_SHA, 'core': BASELINE_CORE_SHA,
                         'role': 'formal 1.31 installed baseline for this round'},
        'restored_pin': {'pyd': RESTORED_PYD_SHA, 'core': RESTORED_CORE_SHA,
                         'role': 'owned lab restored state, not the baseline'},
        'manifest': manifest,
        'scenario_admission': scenario_admission,
        'qa_renderer': ({
            'status': 'admitted',
            'purpose': qa_admission['purpose'],
            'admission_path': qa_admission['admission_path'],
            'admission_sha256': qa_admission['admission_sha256'],
            'pair_review_sha256': qa_admission['pair_review_sha256'],
            'native_reference_path': qa_admission['native_reference_path'],
            'native_reference_sha256': qa_admission['native_reference_sha256'],
            'pyd_kind': qa_admission['pyd_kind'],
            'scaler_sha256': qa_admission['scaler_sha256'],
            'translator_sha256': qa_admission['translator_sha256'],
            'core_differs_from_reference':
                qa_admission['core_differs_from_reference'],
            'limitations': qa_admission['limitations'],
            'claims': qa_admission['claims'],
            'never_formal': True,
        } if qa_admission else None),
        'input_method': {
            'window_class': QQ_TANG_WINDOW_CLASS,
            'registered_class_proc': hex(QQ_TANG_WINDOW_PROC),
            'abi_basis': ('WM_KEYDOWN/WM_KEYUP -> 0x435C40 -> '
                          'CInput::SetKeyDown 0x435AF0; local actor '
                          'game+0x4B34, floats +0x338/+0x33C; registered ANSI '
                          'class proc read with GetClassLongPtrA GCLP_WNDPROC'),
            'global_input': False, 'focus_change': False,
            'qa_virtual_input': bool(getattr(args, 'qa_virtual_input', False)),
            'qa_virtual_input_boundary': (
                'QA-only device-buffer direction source; never PostMessage, '
                'real keyboard, SendInput, focus/desktop switch or product input'),
            'movement_gate': ('move-probe/move-loop/stop-turn require an '
                              'issued Root QA admission and a verified owned '
                              'non-input desktop with an explicit deadline'),
            'per_message_guard': ('owned desktop re-read, cached PID/path/'
                                  'creation FILETIME, cached HWND owner PID, '
                                  'window thread desktop, QQTangWinClass and '
                                  '0x623800 re-verified before every '
                                  'WM_KEYDOWN/WM_KEYUP'),
        },
        'limitations': [
            'Samples are scalar ring/context observations, not visual acceptance.',
            'A passive case does not manufacture wall/corner/outside-region movement.',
            'The optional movement probe is verified only when the local actor position changes.',
            'Movement is admitted only for an issued Root QA admission on a verified owned non-input desktop; it is not gameplay acceptance and does not prove 256 FPS sustained rendering.',
            'NoPath target-region observations are asynchronous and do not prove causality for every wait.',
            'Header counters are non-atomic; coverage is an indicator, not frame-accurate loss.',
            'Only lost-forest 1800 first stage is started through the room UI.',
        ]}
    ctx = {'args': args, 'output': output, 'report': report, 'nm': args.nm,
           'ui_helper': args.ui_helper, 'clients': {},
           'layouts': {}, 'deadline_monotonic': (
               time.monotonic() + (deadline - now).total_seconds()
               if deadline is not None else None)}
    open_files = []
    reservations = []
    package_baseline = None
    user = ctypes.WinDLL('user32')
    user.GetForegroundWindow.restype = wintypes.HWND
    report['foreground_before'] = int(user.GetForegroundWindow() or 0)
    try:
        for role, key in (('host', 'host_client'), ('guest', 'guest_client')):
            role_root = getattr(args, key).resolve()
            client_root = (role_root / 'runtime/client-patched').resolve()
            out = output / 'clients' / role
            out.mkdir(parents=True)
            pin = {'role_root': role_root, 'client_root': client_root,
                   'out': out, 'qa': role_root / 'qa', 'pid': 0, 'login': None}
            require(sha256(client_root / 'Client.exe') == CLIENT_SHA,
                    '%s Client.exe is not dd27a8' % role)
            require(sha256(role_root / 'runtime/bin/qqt-login-immediate.exe') == LOGIN_SHA,
                    '%s formal login helper is not 02fe2190' % role)
            pin['original_pyd_sha256'] = sha256(client_root / 'qqtfeatures.pyd')
            pin['original_core_sha256'] = sha256(
                role_root / 'runtime/bin/qqt-launcher-core.exe')
            pin['original_pair_name'] = KNOWN_OWN_PAIRS.get(
                (pin['original_pyd_sha256'], pin['original_core_sha256']), 'unknown')
            # Register the role context before any copy.  If the second
            # install copy fails, the main finally/cleanup can still see the
            # pre-recorded original pair and the role's own backup directory.
            ctx['clients'][role] = pin
            # Backup must live under this role's own out directory; cleanup
            # restores from role_ctx['out']/originals.  Passing the case root
            # here would collide between host and guest and leave both
            # unrecoverable.
            pin.update(install_pair(
                role, role_root, module_dir, primary_pyd, primary_core,
                pin['out'], atomic=qa_admission is not None,
                expected_sizes=({'pyd': int(qa_admission['pyd_size']),
                                 'core': int(qa_admission['core_size'])}
                                if qa_admission else None)))
            pin['pyd_sha'], pin['core_sha'] = primary_pyd, primary_core
            if qa_admission is not None:
                # QA mode installs all four modules per-file atomically: pyd and
                # core above, then the two QA graphics rows here.  The graphics
                # record is published before its first replace so cleanup can
                # restore from it even on interrupt.
                import qa_renderer
                qa_record = qa_renderer.install_graphics(
                    role_root, qa_sources, pin['out'], role=role)
                ctx.setdefault('qa_renderer', {})[role] = qa_record
                pin['qa_graphics'] = {
                    'scaler_sha256': qa_record['installed'][0]['sha256'],
                    'translator_sha256': qa_record['installed'][1]['sha256'],
                }
            ctx['layouts'][role] = build_layout(
                args.nm, client_root / 'qqtfeatures.pyd', primary_pyd,
                diagnostics, bridge_symbols, frame_symbol, frame_bytes,
                manifest.get('draw_symbol') if manifest else DRAW_SYMBOL)
        report['initial_pairs'] = {
            role: {'pyd': ctx['clients'][role]['original_pyd_sha256'],
                   'core': ctx['clients'][role]['original_core_sha256'],
                   'name': ctx['clients'][role]['original_pair_name']}
            for role in ('host', 'guest')}
        report['pins'] = {
            'client_sha256': CLIENT_SHA, 'login_helper_sha256': LOGIN_SHA,
            'ui_helper_sha256': sha256(args.ui_helper),
            'pyd_sha256': primary_pyd, 'core_sha256': primary_core,
            'manifest_sha256': manifest['manifest_sha256'] if manifest else None,
            'layout': {role: {
                'symbol': ctx['layouts'][role]['symbol'],
                'symbol_rva': ctx['layouts'][role]['symbol_rva'],
                'header_bytes': ctx['layouts'][role]['header_bytes'],
                'record_bytes': ctx['layouts'][role]['record_bytes'],
                'capacity': ctx['layouts'][role]['capacity'],
                'bridge_rvas': ctx['layouts'][role]['bridge_rvas'],
                'frame_rva': ctx['layouts'][role]['frame_rva']}
                for role in ('host', 'guest')}}
        write_json(output / 'run.json', report)
        package_config = read_json(server_pkg / 'configs/server-directory-local-ui.json')
        config_path, config, reservations = legacy.prepare_server(server_pkg, output)
        ctx['config'] = config
        require(config['client_compatibility']['minimum_launcher_version'] == 10,
                'fixture must require launcher compatibility 10')
        report['config_path'] = str(config_path)
        ports = legacy.port_map(package_config, config)
        report['listeners'] = [dict(name=row['name'], address=row['address'])
                               for row in config['listeners']]
        for role in ('host', 'guest'):
            pin = ctx['clients'][role]
            legacy.rewrite_client_endpoints(pin['client_root'], ports, args.fps,
                                            pin['out'] / 'originals')
            prepare_package_configs(pin)
            package_configs = pin['role_root'] / 'configs'
            shutil.copy2(output / 'network.json', package_configs / 'network.json')
            role_config = json.loads(json.dumps(config))
            role_config['client_root'] = str(pin['client_root'])
            write_json(package_configs / 'server-directory-local-ui.json', role_config)
        game_address = next(row['address'] for row in config['listeners']
                            if row['name'] == 'directory-game-capture')
        report['game_address'] = game_address
        gm_base = 'http://' + config['gm_http_address']
        for name in ('server-out.jsonl', 'server-err.txt'):
            open_files.append((output / name).open('wb'))
        for reservation in reservations:
            reservation.close()
        reservations.clear()
        server_exe = server_pkg / 'runtime/bin/qqt-server-local.exe'
        require(server_exe.is_file(), 'server executable is missing')
        report['server_sha256'] = sha256(server_exe)
        package_baseline = smoke.snapshot(server_pkg)
        server = subprocess.Popen(
            [str(server_exe), '-config', str(config_path)], cwd=str(output),
            stdin=subprocess.DEVNULL, stdout=open_files[0], stderr=open_files[1],
            creationflags=subprocess.CREATE_NO_WINDOW)
        ctx['server'] = server
        report['server_pid'] = server.pid
        def server_ready():
            require(server.poll() is None, 'private server exited before ready')
            return next((row for row in smoke.json_events(output / 'server-out.jsonl')
                         if row.get('event') == 'server_ready'), None)
        ready = wait_until(server_ready, 120, 'private server readiness timeout')
        for entry in ready.get('addresses', []):
            require(entry['address'].startswith('127.0.0.1:'),
                    'non-loopback listener: %s' % entry)
        report['server_ready'] = ready
        legacy.create_clients(ctx)
        # The launcher uses an inherited desktop. Read back each actual
        # Client main thread's desktop before driving any in-game UI.
        for role in ('host', 'guest'):
            launch = read_json(ctx['clients'][role]['out'] / 'launch.json')
            main_thread = int(launch.get('main_thread_id') or 0)
            require(main_thread > 0, '%s main thread ID is missing' % role)
            handle = desktop_guard.user32.GetThreadDesktop(main_thread)
            name, error = desktop_guard._query_name(handle)
            require(not error and name == desktop_isolation['current_desktop'],
                    '%s Client main thread escaped the owned desktop: %s / %s'
                    % (role, name, error))
            report.setdefault('client_desktops', {})[role] = {
                'main_thread_id': main_thread, 'desktop': name,
                'matches_driver': True,
            }
        # Static dispatch in dd27a8 shows WM_ACTIVATE(WA_ACTIVE) is the only
        # one of the three public activation messages the client handles;
        # post it once per own hidden window, after re-verifying the actual
        # desktop and process/window identity.  This is a private
        # window-message probe, not OS focus and not strict module admission.
        try:
            report['private_activation'] = activate_owned_private_window(
                ctx, desktop_guard=desktop_guard)
        except PrivateActivationRefusal as error:
            report['private_activation'] = error.report
            raise
        legacy.login_clients(ctx, game_address)
        legacy.enter_lost_forest(ctx, gm_base)
        legacy.sample_scene(ctx)
        capture_both(ctx)
        report['status'] = 'passed'
    except Exception as error:
        report['error'] = str(error)
        report['traceback'] = traceback.format_exc()
    finally:
        for reservation in reservations:
            reservation.close()
        try:
            cleanup(ctx)
        except Exception as error:
            report['cleanup_error'] = str(error)
            report['status'] = 'failed'
        for stream in open_files:
            stream.close()
        if not ctx.get('config'):
            write_json(output / 'run.json', report)
        report['finished_utc'] = utc_now()
        report['packages_unchanged'] = None
        if package_baseline is not None:
            report['packages_unchanged'] = package_baseline == smoke.snapshot(server_pkg)
            if not report['packages_unchanged']:
                report['status'] = 'failed'
                report['error'] = 'released server package changed during the run'
        write_json(output / 'summary.json', report)
    print(json.dumps({'status': report['status'],
                      'summary': str(output / 'summary.json'),
                      'error': report.get('error')}, ensure_ascii=False))
    return 0 if report['status'] == 'passed' else 1
if __name__ == '__main__':
    try:
        sys.exit(main())
    except RuntimeError as error:
        print('peer-nopath-live %s: %s' % (Path(__file__).name, error),
              file=sys.stderr)
        sys.exit(2)

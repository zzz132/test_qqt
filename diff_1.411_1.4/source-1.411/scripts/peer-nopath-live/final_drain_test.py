"""Direct capture_role final-drain tests; no Client/server/process is opened.

The real LayoutRingReader, dynamic layout checks, IdentityMap and JSONL writer
are exercised through capture_role. Only the pinned process/admission,
scene/metrics and downstream analysis are mocks.
"""
import importlib.util
import hashlib
import io
import json
from pathlib import Path
import struct
import sys
import tempfile
import time
import types
import unittest
from unittest import mock

HERE = Path(__file__).resolve()
TREE = HERE.parents[2]
SPEC = importlib.util.spec_from_file_location(
    'nopath_live_run', HERE.with_name('run.py'))
run = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(run)

ROLE = 'guest'
BASE = 0x20000000
ADDRESS = BASE + 0x100
SYMBOL = 'real_turn::autonomyDiagnostics'
HEADER = struct.Struct('<8I')
RECORD = struct.Struct('<9I6i9I')
CAPACITY = 512
RECORD_BYTES = 96
HEADER_BYTES = 32
FIELDS = [
    {'name': 'sequence', 'offset': 0, 'type': 'u32'},
    {'name': 'kind', 'offset': 4, 'type': 'u32'},
    {'name': 'id', 'offset': 8, 'type': 'u32'},
    {'name': 'serial', 'offset': 12, 'type': 'u32'},
    {'name': 'game', 'offset': 16, 'type': 'u32'},
    {'name': 'entity', 'offset': 20, 'type': 'u32'},
    {'name': 'sprite', 'offset': 24, 'type': 'u32'},
    {'name': 'controller', 'offset': 28, 'type': 'u32'},
    {'name': 'tick', 'offset': 32, 'type': 'u32'},
    {'name': 'native_x', 'offset': 36, 'type': 'i32'},
    {'name': 'native_y', 'offset': 40, 'type': 'i32'},
    {'name': 'x', 'offset': 44, 'type': 'i32'},
    {'name': 'y', 'offset': 48, 'type': 'i32'},
    {'name': 'next_x', 'offset': 52, 'type': 'i32'},
    {'name': 'next_y', 'offset': 56, 'type': 'i32'},
    {'name': 'mode', 'offset': 60, 'type': 'u32'},
    {'name': 'reason', 'offset': 64, 'type': 'u32'},
    {'name': 'direction', 'offset': 68, 'type': 'u32'},
    {'name': 'moving', 'offset': 72, 'type': 'u32'},
    {'name': 'extra_speed', 'offset': 76, 'type': 'u32'},
    {'name': 'native_tick', 'offset': 80, 'type': 'u32'},
    {'name': 'revision', 'offset': 84, 'type': 'u32'},
    {'name': 'finder_calls', 'offset': 88, 'type': 'u32'},
    {'name': 'mode_changes', 'offset': 92, 'type': 'u32'},
]
HOOKS = [
    {'native_rva': 1, 'bridge': name, 'bridge_symbol': name,
     'module_target_rva': index}
    for index, name in enumerate(('receive', 'tick', 'advance', 'align', 'draw'))
]


def record(sequence, **changes):
    row = dict(zip((field['name'] for field in FIELDS), [0] * len(FIELDS)))
    row.update(sequence=sequence, kind=0, id=20001, serial=1,
               game=0x100000, entity=0x200000, sprite=0x300000,
               controller=0x400000, tick=1000,
               native_x=100 * 1024, native_y=100 * 1024,
               x=100 * 1024, y=100 * 1024,
               next_x=140 * 1024, next_y=100 * 1024,
               native_tick=1000, moving=1)
    row.update(changes)
    return RECORD.pack(*(row[field['name']] for field in FIELDS))


def buffer(rows):
    data = bytearray(CAPACITY * RECORD_BYTES)
    for sequence, raw in rows.items():
        at = (sequence - 1) % CAPACITY * RECORD_BYTES
        data[at:at + RECORD_BYTES] = raw
    return bytes(data)


def rows(*sequences):
    return buffer({sequence: record(sequence) for sequence in sequences})


class Wire:
    def __init__(self, layout, main_rows, final_rows, final_headers=(3, 3, 3),
                 grow=False, unstable=None, freeze_delay=0.0,
                 drain_delay=0.0, drain_headers=None):
        self.layout = layout
        self.main_rows = main_rows
        self.final_rows = final_rows
        self.final_headers = list(final_headers)
        self.drain_headers = (None if drain_headers is None
                              else list(drain_headers))
        self.grow = grow
        self.unstable = unstable
        self.freeze_delay = freeze_delay
        self.drain_delay = drain_delay
        self.phase = 'main'
        self.main_header = 0
        self.final_header = 0
        self.body = 0
        self.on_freeze = None

    def __call__(self, at, length):
        if at == BASE:
            return bytes(self.layout['header_probe_bytes'])
        if at == ADDRESS:
            if self.phase == 'main':
                value = (1, 2, 3)[self.main_header % 3]
                self.main_header += 1
            else:
                index = self.final_header
                if index < 3 and self.freeze_delay:
                    time.sleep(self.freeze_delay)
                self.final_header += 1
                if index < len(self.final_headers):
                    value = self.final_headers[index]
                elif self.drain_headers is not None:
                    position = index - len(self.final_headers)
                    value = self.drain_headers[min(position,
                                                   len(self.drain_headers) - 1)]
                elif self.grow:
                    value = self.final_headers[-1] + (
                        index - len(self.final_headers) + 1)
                else:
                    value = self.final_headers[-1]
            return HEADER.pack(value, *([0] * 7))
        if at == ADDRESS + HEADER_BYTES:
            if self.phase == 'main':
                return self.main_rows
            index = self.body
            if index == 0 and self.drain_delay:
                time.sleep(self.drain_delay)
            self.body += 1
            if self.unstable is not None:
                return self.unstable[index % 2]
            return self.final_rows
        raise AssertionError('unexpected read at 0x%X' % at)


class TestLayoutReader(run.LayoutRingReader):
    def freeze(self, read, address):
        read.phase = 'final'
        value = super().freeze(read, address)
        if callable(getattr(read, 'on_freeze', None)):
            read.on_freeze()
        return value


class FakeTime:
    def __init__(self):
        self.now = 1000.0

    def monotonic(self):
        return self.now

    def sleep(self, seconds):
        self.now += 1.0


class FakeProcess:
    def __init__(self, client_root, layout, wire):
        self.path = (client_root / 'Client.exe').resolve()
        self.created_filetime = 100
        self.layout = layout
        self.wire = wire
        self.read = wire
        self.alive_flag = True
        self.close = mock.Mock()
        self.cpu = 1.0

    def modules(self):
        return [(self.path, run.CLIENT_BASE, 0x1000),
                (Path(self.layout['module']), BASE,
                 self.layout['image_size'])]

    def alive(self):
        return self.alive_flag

    def metrics(self):
        self.cpu += .01
        return {'cpu_seconds': self.cpu, 'working_set_bytes': 1000,
                'private_bytes': 2000}


class FinalDrainTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.root = Path(self.temp.name)
        self.client_root = self.root / 'runtime/client-patched'
        self.client_root.mkdir(parents=True)
        (self.client_root / 'Client.exe').write_bytes(b'owned fixture')
        self.module = self.root / 'qqtfeatures.pyd'
        self.module.write_bytes(b'pinned module fixture')
        self.sha = run.hashlib.sha256(self.module.read_bytes()).hexdigest() \
            if hasattr(run, 'hashlib') else __import__('hashlib').sha256(
                self.module.read_bytes()).hexdigest()
        self.layout = dict(
            module=str(self.module), sha256=self.sha, image_size=0x4000,
            header_probe_bytes=256, header_probe_sha256='a' * 64,
            image_base_field_offset=28, image_base=0x10000000,
            symbol=SYMBOL, symbol_rva=0x100, header_bytes=HEADER_BYTES,
            record_bytes=RECORD_BYTES, capacity=CAPACITY,
            total_bytes=HEADER_BYTES + CAPACITY * RECORD_BYTES,
            fields=FIELDS, id_min=20000, id_max=65535,
            coord_min_q=-100000, coord_max_q=2000000,
            header_names=('published', 'ticks', 'draws', 'entered',
                          'released', 'blocked', 'unsupported', 'resets'),
            frame_symbol='frame', frame_rva=0x200, frame_state_bytes=64,
            bridge_symbols={'receive': 'r', 'tick': 't', 'advance': 'a',
                            'align': 'g', 'draw': 'd'},
            bridge_rvas={'receive': 1, 'tick': 2, 'advance': 3, 'align': 4,
                         'draw': 5})
        self.scene_clock = [1000]

    def tearDown(self):
        self.temp.cleanup()

    def fake_scene(self, read, frame_address, layout):
        self.scene_clock[0] += 16
        return {'status': 'sampled_async', 'game_id': 1, 'map_id': 1800,
                'scene_clock_ms': self.scene_clock[0], 'scene_state': 1,
                'host_actor_id': 1, 'local_actor_id': 1,
                'hostflag': 0,
                'fps': {'enabled': True, 'declared': 128}}

    def fake_analysis(self, *args, **kwargs):
        return {'kind1_records': 0, 'kind0_records': 1,
                'freeze_summary': {}, 'no_path_summary': {},
                'offset_summary': {}, 'coverage': {},
                'context_summary': {}, 'split_counts': {}}

    def capture(self, wire, max_role_bytes=65536, deadline=None,
                stop_event=None):
        out = self.root / 'out'
        out.mkdir(exist_ok=True)
        process = FakeProcess(self.client_root, self.layout, wire)
        role_ctx = {'pid': 1234, 'client_root': self.client_root,
                    'created_filetime': 100, 'out': out,
                    'pyd_sha': self.sha, 'core_sha': 'c' * 64}
        args = types.SimpleNamespace(
            variant='test', seconds=.05, context_period_ms=100,
            context_max_identities=2, context_max_events=0,
            max_role_bytes=max_role_bytes, fps=128, scenario='passive',
            move_role=ROLE)
        ctx = {'args': args, 'output': self.root,
               'report': {'experiment_role': 'test',
                          'scene_identity': [1, 1800]},
               'nm': None, 'ui_helper': None,
               'clients': {ROLE: role_ctx},
               'layouts': {ROLE: self.layout},
               'deadline_monotonic': deadline, 'stop_event': stop_event}
        sample = {}
        fake_time = FakeTime()
        real_require = run.require

        def lax(condition, message):
            text = str(message)
            if any(token in text for token in (
                    'scene', 'host flag', 'expected real host/guest',
                    'frame timing', 'observed frame cap')):
                return
            real_require(condition, message)

        with mock.patch.object(run, 'time', fake_time), \
                mock.patch.object(run.autonomy, 'time', fake_time), \
                mock.patch.object(run.diagnostics, 'WindowsProcess',
                                  return_value=process), \
                mock.patch.object(run.autonomy, 'normalized_header_matches',
                                  return_value=True), \
                mock.patch.object(run.autonomy, 'verify_runtime_code',
                                  return_value=[]), \
                mock.patch.object(run, 'verify_hooks', return_value=HOOKS), \
                mock.patch.object(run, 'scene_sample_ext',
                                  side_effect=self.fake_scene), \
                mock.patch.object(run.analyze, 'summarize_file',
                                  side_effect=self.fake_analysis), \
                mock.patch.object(run, 'LayoutRingReader', TestLayoutReader), \
                mock.patch.object(run, 'require', lax), \
                mock.patch.object(sys, 'stdout', io.StringIO()):
            run.capture_role(ctx, ROLE, sample)
        path = out / 'autonomy-records.jsonl'
        lines = [json.loads(line) for line in
                 path.read_text(encoding='utf-8').splitlines()]
        return lines, sample, wire

    def test_last_poll_h1_1_h3_3_old_leak_then_capture_role_collects(self):
        old_wire = Wire(self.layout, rows(1, 2, 3), rows(1, 2, 3))
        old_reader = run.LayoutRingReader(self.layout)
        emitted = old_reader.poll(old_wire, ADDRESS)
        self.assertEqual([row['sequence'] for row in emitted], [1])
        summary = old_reader.summary()
        self.assertEqual((summary['final_published'],
                          summary['next_sequence'],
                          summary['uncollected_at_end']), (3, 2, 2))

        wire = Wire(self.layout, rows(1, 2, 3), rows(1, 2, 3))
        lines, sample, wire = self.capture(wire)
        end = lines[-1]
        records = [row for row in lines if row.get('event') == 'record']
        main_records = [row for row in records if not row.get('final_drain')]
        tail_records = [row for row in records if row.get('final_drain')]
        self.assertEqual(end['reason'], 'duration_reached')
        self.assertEqual([row['sequence'] for row in main_records], [1])
        self.assertEqual([row['sequence'] for row in tail_records], [2, 3])
        self.assertEqual([row['sequence'] for row in records], [1, 2, 3])
        self.assertEqual(end['emitted_records'], 3)
        self.assertEqual(end['final_drain']['emitted_records'], 2)
        self.assertEqual(wire.main_header, 3)
        self.assertEqual(wire.final_header, 6)
        self.assertEqual(end['reader']['final_published'], 3)
        self.assertEqual(end['reader']['capture_cutoff'], 3)
        self.assertEqual(end['reader']['end_sequence'], 3)
        self.assertEqual(end['reader']['uncollected_at_end'], 0)
        self.assertEqual(end['final_drain']['status'], 'complete')
        for row in records:
            self.assertFalse({'game', 'entity', 'sprite', 'controller'}
                             & set(row))
            self.assertIn('identity', row)
            self.assertIn('identity_epoch', row)
            self.assertIn('scene_generation', row)

    def test_continuous_producer_keeps_the_frozen_cutoff(self):
        wire = Wire(self.layout, rows(1, 2, 3), rows(1, 2, 3, 4, 5, 6),
                    grow=True)
        lines, sample, wire = self.capture(wire)
        end = lines[-1]
        records = [row for row in lines if row.get('event') == 'record']
        self.assertEqual(end['reason'], 'duration_reached')
        self.assertEqual([row['sequence'] for row in records], [1, 2, 3])
        self.assertEqual(end['reader']['final_published'], 6)
        self.assertEqual(end['reader']['published_after_cutoff'], 3)
        self.assertEqual(end['final_drain']['attempts'], 1)
        self.assertEqual(wire.final_header, 6)
        self.assertEqual(wire.body, 2)

    def test_hard_deadline_before_freeze_reads_no_tail(self):
        wire = Wire(self.layout, rows(1, 2, 3), rows(1, 2, 3))
        lines, sample, wire = self.capture(wire, deadline=1000.5)
        end = lines[-1]
        self.assertEqual(end['reason'], 'final_drain_deadline')
        self.assertEqual(end['final_drain']['status'], 'deadline')
        self.assertEqual(end['final_drain']['attempts'], 0)
        self.assertIsNone(end['final_drain']['cutoff'])
        self.assertEqual(wire.final_header, 0)
        self.assertEqual(wire.body, 0)

    def test_stop_after_freeze_prevents_tail_read(self):
        flag = [False]
        wire = Wire(self.layout, rows(1, 2, 3), rows(1, 2, 3))
        wire.on_freeze = lambda: flag.__setitem__(0, True)
        lines, sample, wire = self.capture(
            wire, stop_event=lambda: flag[0])
        end = lines[-1]
        self.assertEqual(end['reason'], 'stop_requested')
        self.assertEqual(end['final_drain']['status'], 'stop_requested')
        self.assertEqual(end['final_drain']['attempts'], 0)
        self.assertEqual(end['final_drain']['cutoff'], 3)
        self.assertEqual(wire.body, 0)

    def test_output_cap_during_drain_is_not_green(self):
        many = rows(*range(1, 201))
        wire = Wire(self.layout, rows(1, 2, 3), many,
                    final_headers=(200, 200, 200))
        lines, sample, wire = self.capture(wire, max_role_bytes=65536)
        end = lines[-1]
        self.assertEqual(end['reason'], 'output_byte_limit')
        self.assertLess(end['emitted_records'],
                        end['reader']['stable_records'])
        self.assertNotEqual(end['reason'], 'duration_reached')

    def test_invalid_tail_is_rejected(self):
        invalid = rows(1, 2, 3)
        data = bytearray(invalid)
        at = (2 - 1) % CAPACITY * RECORD_BYTES
        data[at:at + RECORD_BYTES] = record(2, kind=4)
        wire = Wire(self.layout, rows(1, 2, 3), bytes(data))
        lines, sample, wire = self.capture(wire)
        end = lines[-1]
        gaps = [row for row in lines if row.get('event') == 'gap']
        self.assertTrue(any(row.get('reason') == 'invalid_scalar_record'
                            for row in gaps))
        self.assertEqual(end['reader']['invalid_records'], 1)
        self.assertNotEqual(end['reader']['invalid_records'], 0)

    def test_overwrite_tail_is_rejected(self):
        later = buffer({sequence: record(sequence)
                        for sequence in range(90, 601)})
        wire = Wire(self.layout, rows(1, 2, 3), later,
                    final_headers=(3, 3, 3),
                    drain_headers=(600, 600, 600))
        lines, sample, wire = self.capture(wire)
        end = lines[-1]
        gaps = [row for row in lines if row.get('event') == 'gap']
        self.assertTrue(any(row.get('reason') == 'overwritten'
                            for row in gaps))
        self.assertEqual(end['reader']['overwritten'], 2)


if __name__ == '__main__':
    unittest.main(verbosity=2)

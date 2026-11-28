"""Owned publication/race fixtures for the read-only writer-ring consumer."""
import importlib.util
from pathlib import Path
import unittest

spec = importlib.util.spec_from_file_location('position_capture', Path(__file__).with_name('capture-adventure-position-writers.py'))
c = importlib.util.module_from_spec(spec)
spec.loader.exec_module(c)


class Memory:
    def __init__(self, sequence=0):
        self.sequence = sequence
        self.version = sequence * 2
        self.lock = 0
        self.reads = 0
        self.on_read = None
        self.bad_slot = False
        self.bad_magic = False

    def read(self, address, size):
        self.reads += 1
        if self.on_read:
            self.on_read(self.reads)
        if address == 0 and size == c.HEADER.size:
            return c.HEADER.pack(b'BADMAGIC' if self.bad_magic else c.MAGIC, 1,
                                 c.RECORD.size, c.CAPACITY, self.version,
                                 self.sequence, max(0, self.sequence - c.CAPACITY), self.lock)
        if address == c.HEADER.size and size == c.CAPACITY * c.RECORD.size:
            slots = [bytes(c.RECORD.size) for _ in range(c.CAPACITY)]
            for sequence in range(max(1, self.sequence - c.CAPACITY + 1), self.sequence + 1):
                slots[(sequence - 1) % c.CAPACITY] = c.RECORD.pack(
                    sequence + int(self.bad_slot), 1000 + sequence, 0x6029d2, 300,
                    220., 100., 217., 100., 219., 100., 3900, 1, 1, 0, 0, 1)
            return b''.join(slots)
        return None


class PublicationTests(unittest.TestCase):
    def test_record_contract_and_real_caller(self):
        memory, reader = Memory(10), c.RingReader()
        self.assertEqual([], reader.poll(memory.read, 0))
        memory.sequence = 12
        memory.version = 24
        rows = reader.poll(memory.read, 0)
        self.assertEqual([11, 12], [r['sequence'] for r in rows])
        self.assertEqual(3, rows[0]['distance_px'])
        self.assertEqual('0x006029D2', rows[0]['caller_hex'])
        self.assertEqual(300, rows[0]['actor_id'])
        self.assertEqual(3900, rows[0]['hp'])
        self.assertEqual(56, c.RECORD.size)
        self.assertEqual(36, c.HEADER.size)

    def test_odd_version_or_locked_writer_is_retried(self):
        memory, reader = Memory(), c.RingReader()
        memory.version = 1
        self.assertEqual([], reader.poll(memory.read, 0))
        self.assertIsNone(reader.next_sequence)
        memory.version, memory.lock = 2, 1
        self.assertEqual([], reader.poll(memory.read, 0))
        self.assertEqual(2, reader.stats['racing_polls'])

    def test_publication_between_reads_does_not_consume(self):
        memory, reader = Memory(), c.RingReader()
        reader.poll(memory.read, 0)
        memory.reads = 0
        memory.sequence, memory.version = 1, 2
        def change(reads):
            if reads == 3:
                memory.sequence, memory.version = 2, 4
        memory.on_read = change
        self.assertEqual([], reader.poll(memory.read, 0))
        self.assertEqual(1, reader.next_sequence)
        memory.on_read = None
        self.assertEqual([1, 2], [r['sequence'] for r in reader.poll(memory.read, 0)])

    def test_different_payload_copies_do_not_consume(self):
        memory, reader = Memory(), c.RingReader()
        reader.poll(memory.read, 0)
        memory.sequence, memory.version, memory.reads = 1, 2, 0
        memory.on_read = lambda n: setattr(memory, 'bad_slot', True) if n == 4 else None
        self.assertEqual([], reader.poll(memory.read, 0))
        self.assertEqual(1, reader.next_sequence)

    def test_overwrite_is_counted_without_silent_skip(self):
        memory, reader = Memory(), c.RingReader()
        reader.poll(memory.read, 0)
        memory.sequence, memory.version = 515, 1030
        rows = reader.poll(memory.read, 0)
        self.assertEqual(512, len(rows))
        self.assertEqual(4, rows[0]['sequence'])
        self.assertEqual(3, reader.stats['overwritten'])
        self.assertEqual([], reader.poll(memory.read, 0))

    def test_fixed_cutoff_does_not_chase_later_publications(self):
        memory, reader = Memory(), c.RingReader()
        reader.poll(memory.read, 0)
        memory.sequence, memory.version = 10, 20
        self.assertEqual([1, 2, 3, 4], [r['sequence'] for r in reader.poll(memory.read, 0, cutoff=4)])
        self.assertEqual(5, reader.next_sequence)
        self.assertEqual([], reader.poll(memory.read, 0, cutoff=4))

    def test_bad_stable_slot_fails_closed(self):
        memory, reader = Memory(), c.RingReader()
        reader.poll(memory.read, 0)
        memory.sequence, memory.version, memory.bad_slot = 1, 2, True
        with self.assertRaisesRegex(RuntimeError, 'wrong sequence'):
            reader.poll(memory.read, 0)
        self.assertEqual(1, reader.next_sequence)

    def test_reset_is_not_misreported_as_empty_ring(self):
        memory, reader = Memory(20), c.RingReader()
        reader.poll(memory.read, 0)
        memory.sequence, memory.version = 1, 2
        with self.assertRaisesRegex(RuntimeError, 'reset/wrapped'):
            reader.poll(memory.read, 0)

    def test_unsupported_header_and_partial_reads_fail_closed(self):
        memory, reader = Memory(), c.RingReader()
        memory.bad_magic = True
        with self.assertRaisesRegex(ValueError, 'Unsupported'):
            reader.poll(memory.read, 0)
        with self.assertRaisesRegex(RuntimeError, 'read failed'):
            reader.poll(lambda a, s: b'\0' * (s - 1), 0)

    def test_hp_is_unsigned_and_unread_is_not_a_damage_value(self):
        fields = [1, 1000, 0x6029d2, 300, 220., 100., 217., 100.,
                  219., 100., 0xf0000000, 0, 0, 0, 0, 1]
        self.assertEqual(0xf0000000, c.decode(c.RECORD.pack(*fields))['hp'])
        fields[10], fields[-1] = 0xffffffff, 0
        self.assertIsNone(c.decode(c.RECORD.pack(*fields))['hp'])
        fields[10] = 0
        with self.assertRaisesRegex(ValueError, 'Unread HP'):
            c.decode(c.RECORD.pack(*fields))


if __name__ == '__main__':
    unittest.main()

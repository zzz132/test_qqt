"""Real temporary-file tests, including Windows rename with the reader open."""
import json
from pathlib import Path
import tempfile
import unittest
from tail import Tail


class TailTest(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix='qqt-tail-synthetic-')
        self.addCleanup(self.temp.cleanup)
        self.path = Path(self.temp.name) / 'server.jsonl'

    def append(self, data):
        with self.path.open('ab') as stream:
            stream.write(data)

    def tail(self):
        result = Tail(self.path)
        self.addCleanup(result.close)
        return result

    def test_eof_half_line_repeat_and_delayed_creation(self):
        tail = self.tail()
        self.assertEqual(tail.poll(), [])
        self.append(b'{"n":1}\n{"n":')
        self.assertEqual(tail.poll(), [{'n': 1}])
        self.assertEqual(tail.poll(), [])
        self.append(b'2}\ninvalid\n')
        self.assertEqual(tail.poll(), [{'n': 2}])
        self.assertEqual(tail.health()['json_errors'], 1)
        self.assertEqual(tail.health()['gaps'], 0)
        tail.close()
        tail = self.tail()
        self.assertEqual(tail.poll(), [])  # current EOF, historical rows excluded
        tail.close()
        self.assertEqual(tail.poll(), [])

    def test_windows_rotation_drains_old_and_two_intermediate_segments(self):
        self.append(b'{"old":0}\n')
        tail = self.tail()
        self.append(b'{"n":1}\n')
        self.path.rename(str(self.path) + '.1')  # shared delete must permit this
        self.append(b'{"n":2}\n')
        Path(str(self.path) + '.1').rename(str(self.path) + '.2')
        self.path.rename(str(self.path) + '.1')
        self.append(b'{"n":3}\n')
        self.assertEqual(tail.poll(), [{'n': 1}, {'n': 2}, {'n': 3}])
        self.assertEqual(tail.poll(), [])
        self.assertEqual(tail.health()['gaps'], 0)

    def test_missing_truncate_and_unrecoverable_rotation(self):
        self.append(b'{"initial":123456789}\n')
        tail = self.tail()
        self.path.rename(str(self.path) + '.1')
        self.assertEqual(tail.poll(), [])
        self.append(b'{"n":1}\n')
        self.assertEqual(tail.poll(), [{'n': 1}])
        self.path.write_bytes(b'{}\n')
        self.assertEqual(tail.poll(), [{}])
        self.assertEqual(tail.health()['truncations'], 1)
        self.path.unlink()  # open handle permits delete, but its name is lost
        self.append(b'{"n":2}\n')
        self.assertEqual(tail.poll(), [{'n': 2}])
        self.assertGreater(tail.health()['gaps'], 0)

    def test_bounded_batches_without_loss(self):
        tail = self.tail()
        tail.MAX_BYTES = 90
        tail.MAX_LINES = 3
        self.append(b''.join(json.dumps({'n': n}).encode()+b'\n' for n in range(100)))
        found = []
        for _ in range(200):
            batch = tail.poll()
            self.assertLessEqual(len(batch), 3)
            found.extend(batch)
            if len(found) == 100:
                break
        self.assertEqual(found, [{'n': n} for n in range(100)])
        self.assertEqual(tail.poll(), [])
        self.assertEqual(tail.health()['gaps'], 0)

    def test_oversize_and_incomplete_rotated_line_report_gap(self):
        tail = self.tail()
        tail.MAX_LINE = 32
        self.append(b'x'*100+b'\n{"n":1}\n{"unfinished":')
        self.assertEqual(tail.poll(), [{'n': 1}])
        self.assertEqual(tail.health()['oversized_lines'], 1)
        self.path.rename(str(self.path) + '.1')
        self.append(b'{"n":2}\n')
        self.assertEqual(tail.poll(), [{'n': 2}])
        self.assertEqual(tail.health()['incomplete_lines'], 1)
        self.assertEqual(tail.health()['gaps'], 2)
        self.assertNotIn(str(self.path), json.dumps(tail.health()))


if __name__ == '__main__':
    unittest.main(verbosity=2)

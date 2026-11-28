"""Synthetic files only. Never connects to or reads a game installation."""
import importlib.util
import io
import json
import os
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("accounttail", Path(__file__).with_name("collect-account-disconnect-readonly.py"))
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)


def record(event="session", account="42", cid="tcp-test"):
    row = {"event": event, "time": "2020-01-01T00:00:00Z", "connection_id": cid}
    if account is not None:
        row["account_id"] = account
    return json.dumps(row).encode()+b"\n"


@unittest.skipUnless(os.name == "nt", "Uses share-delete Windows log handles")
class TailTests(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.root = Path(self.tmp.name)
        self.log = self.root/"log.jsonl"
        self.log.write_bytes(record("old"))
        self.stream = io.BytesIO()
        self.tail = mod.Tail(self.stream, "42", self.log, self.root)
        self.tail.poll()

    def tearDown(self):
        self.tail.close("test")
        self.tmp.cleanup()

    def append(self, raw):
        with self.log.open("ab") as f:
            f.write(raw)

    def rows(self):
        return [json.loads(line) for line in self.stream.getvalue().splitlines()]

    def test_partial_and_rotation_do_not_block_or_lose_old_tail(self):
        self.append(record("new")[:-1])
        self.tail.poll()
        self.assertEqual(self.tail.events, 0)
        self.append(b"\n")
        self.tail.poll()
        self.append(record("last_before_rotation"))
        self.log.rename(self.root/"log.jsonl.1")  # Must succeed with observer open.
        self.log.write_bytes(record("after_rotation"))
        self.tail.poll()
        self.assertEqual([r["event"] for r in self.rows() if r["kind"] == "event"],
                         ["new", "last_before_rotation", "after_rotation"])
        self.assertEqual(self.tail.gaps, 0)

    def test_copytruncate_same_inode_and_refilled_file_is_explicit(self):
        self.append(record("first"))
        self.tail.poll()
        self.log.write_bytes(record("different")+record("refilled")*3)
        self.tail.poll()
        self.assertTrue(any(r.get("reason") == "copytruncate_or_prefix_replaced" for r in self.rows()))
        self.assertIn("refilled", [r.get("event") for r in self.rows()])

    def test_identity_correlation_and_whitelist(self):
        self.append(record("tcp_read_failed", None))
        self.append(record("other_account", "99", "tcp-other"))
        self.append(record("login"))
        self.tail.poll()
        events = [r["event"] for r in self.rows() if r["kind"] == "event"]
        self.assertEqual(events, ["tcp_read_failed", "login"])
        secret = {"event": "test", "account_id": "42", "password": "excluded",
                  "payload_hex": "deadbeef", "error_context": "read: connection reset token=excluded"}
        self.tail.handle(secret)
        self.assertNotIn("excluded", self.stream.getvalue().decode())
        self.assertNotIn("deadbeef", self.stream.getvalue().decode())
        self.assertEqual(self.rows()[-1]["error_classes"], ["reset"])

    def test_capacity_reserves_final_receipt(self):
        self.tail.cap = mod.RESERVE+500
        with self.assertRaises(mod.Full):
            for _ in range(100):
                self.tail.emit({"event": "synthetic", "account_id": "42"})
        self.tail.close("capacity_limit")
        self.assertEqual(self.rows()[-1]["reason"], "capacity_limit")
        self.assertLessEqual(len(self.stream.getvalue()), self.tail.cap)

    def test_output_must_be_new_and_inside_redirected_share(self):
        share = self.root/"share"
        server = self.root/"server"
        share.mkdir()
        server.mkdir()
        self.assertEqual(mod.output_path(share/"new.jsonl", server, share), share/"new.jsonl")
        with self.assertRaises(ValueError):
            mod.output_path(server/"bad.jsonl", server, share)
        (share/"new.jsonl").write_bytes(b"")
        with self.assertRaises(ValueError):
            mod.output_path(share/"new.jsonl", server, share)


if __name__ == "__main__":
    unittest.main()

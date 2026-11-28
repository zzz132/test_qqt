import datetime as dt
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest

spec = importlib.util.spec_from_file_location("refresh", Path(__file__).with_name("update-registration-ip-rules.py"))
module = importlib.util.module_from_spec(spec)
spec.loader.exec_module(module)


class UpdateTests(unittest.TestCase):
    def test_all_download_failures_keep_original_expiry(self):
        old = json.loads((module.REPO / "internal/server/registrationip/default-rules.json").read_text(encoding="utf-8"))
        def fail(url):
            raise TimeoutError("synthetic outage")
        value, errors = module.refresh(old, fail)
        self.assertEqual(value["sources"], old["sources"])
        self.assertTrue(errors)

    def test_good_source_and_bad_source_publish_independently(self):
        old = json.loads((module.REPO / "internal/server/registrationip/default-rules.json").read_text(encoding="utf-8"))
        def get(url):
            if "commits/main" in url:
                return json.dumps({"sha":"a"*40}).encode()
            if "raw.githubusercontent" in url:
                return b"198.18.0.0/24\n" if "ipv4" in url else b"2001:db8::/32\n"
            if "torbulk" in url:
                return b"198.19.0.1\n"
            raise TimeoutError("DROP unavailable")
        result, errors = module.refresh(old, get, dt.datetime(2026,10,18,tzinfo=dt.timezone.utc))
        self.assertEqual(len(errors),2)
        for before, after in zip(old["sources"],result["sources"]):
            if before["name"].startswith("spamhaus"):
                self.assertEqual(before,after)
            else:
                self.assertEqual(len(after["cidrs"]),1)

    def test_atomic_replace_requires_flag_and_keeps_old_bytes(self):
        with tempfile.TemporaryDirectory() as directory:
            path=Path(directory)/"risk.json"
            module.publish(path,{"first":1},False)
            old=path.read_bytes()
            with self.assertRaises(ValueError):
                module.publish(path,{"second":2},False)
            self.assertEqual(path.read_bytes(),old)
            module.publish(path,{"second":2},True)
            backups=list(path.parent.glob("*.backup-*"))
            self.assertEqual(len(backups),1)
            self.assertEqual(backups[0].read_bytes(),old)
            self.assertEqual(json.loads(path.read_bytes()),{"second":2})
            self.assertFalse(list(path.parent.glob("*.updating")))


if __name__ == "__main__":
    unittest.main()

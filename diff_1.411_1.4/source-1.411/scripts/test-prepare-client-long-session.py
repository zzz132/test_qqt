"""Independent builder contracts; fixtures are never executable clients.

Real ce19 PYC/native inputs are read only. Candidate scratch files remain in the
explicit output directory; this script never installs, starts or removes them.
"""
import argparse
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import struct
import subprocess
import sys
import unittest
from unittest.mock import patch

sys.dont_write_bytecode = True
REPO = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location(
    "reviewed_monitor_builder", REPO / "scripts/prepare-client-long-session.py")
BUILDER = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(BUILDER)
EXPECTED_BASE_MANIFEST = "be4299eaddd35b8024c34376e731b6a3027030120783808aa72f4ddb3ae80e36"
OUTPUT = None
BASE = None


def digest(raw):
    return hashlib.sha256(raw).hexdigest()


def inventory(directory):
    return {str(p.relative_to(directory)).replace("\\", "/"): digest(p.read_bytes())
            for p in directory.rglob("*") if p.is_file()}


def synthetic_payload(path):
    raw = path.read_bytes()
    assert raw.startswith(b"SYNTHETIC_NOT_A_PYC")
    offset = len(b"SYNTHETIC_NOT_A_PYC")
    assert raw[offset:offset+1] == b"s"
    size = struct.unpack("<i", raw[offset+1:offset+5])[0]
    assert raw[offset+5+size:] == b"SYNTHETIC_TAIL"
    return raw[offset+5:offset+5+size]


class BuilderContracts(unittest.TestCase):
    def setUp(self):
        self.directory = OUTPUT / self._testMethodName
        self.directory.mkdir()
        self.base = self.directory / "synthetic-stage-client"
        self.base.mkdir()
        self.output = self.directory / "candidate"
        self.observer = self.directory / "fake-observer-never-executed.bin"
        self.observer.write_bytes(b"NOT A PE; unit fixture only")
        old = subprocess.check_output([
            "git", "-C", str(REPO), "show",
            BUILDER.BASE_SOURCE+":scripts/feature-ui/team_steps_fragment.py"])
        contents = b"# QQT_FEATURE_UI_V1\n" + BUILDER.ascii_source(old) + b"\n# KEEP_OTHER_BINDINGS"
        before = (b"SYNTHETIC_NOT_A_PYC" + b"s" + struct.pack("<i", len(contents))
                  + contents + b"SYNTHETIC_TAIL")
        ui = self.base / BUILDER.UI_PATH
        ui.parent.mkdir(parents=True)
        ui.write_bytes(before)
        network_path = self.base / "configs/network.json"
        network_path.parent.mkdir()
        network_path.write_text(json.dumps({"mode": "remote-host",
            "server_ip": "152.136.174.65", "client_server_ip": "152.136.174.65"}),
            encoding="utf-8")
        files = [{"path": BUILDER.UI_PATH, "size": len(before), "sha256": digest(before)},
                 {"path": "configs/network.json", "size": network_path.stat().st_size,
                  "sha256": digest(network_path.read_bytes())}]
        for index in range(40):
            rel = "fixture-components/fake-%02d.dll" % index
            path = self.base / rel
            path.parent.mkdir(exist_ok=True)
            raw = ("SYNTHETIC NEVER LOADED %d" % index).encode("ascii")
            path.write_bytes(raw)
            files.append({"path": rel, "size": len(raw), "sha256": digest(raw)})
        self.manifest_path = self.base / "release-manifest.json"
        self.manifest_path.write_text(json.dumps({"files": files, "keep": {"marker": 27}}),
                                      encoding="utf-8")
        self.base_pin = digest(before)
        self.manifest_pin = digest(self.manifest_path.read_bytes())
        self.patches = [patch.object(BUILDER, "BASE_UI", self.base_pin),
                        patch.object(BUILDER, "BASE_MANIFEST", self.manifest_pin, create=True),
                        patch.object(BUILDER, "payload", synthetic_payload)]
        for change in self.patches:
            change.start()
        self.initial = inventory(self.base)

    def tearDown(self):
        for change in reversed(self.patches):
            change.stop()

    def run_prepare(self, output=None, observer=None):
        return BUILDER.prepare(self.base, output or self.output,
                               observer or self.observer, "UNPUBLISHED")

    def reject_unchanged(self, output=None, observer=None):
        before = inventory(self.base)
        target = output or self.output
        prior = inventory(target) if target.exists() else {}
        with self.assertRaises((AssertionError, ValueError, FileNotFoundError,
                                FileExistsError, OSError)):
            self.run_prepare(target, observer)
        self.assertEqual(inventory(self.base), before, "Rejected input was modified")
        self.assertEqual(inventory(target) if target.exists() else {}, prior,
                         "Rejected preparation wrote a partial candidate")

    def test_correct_synthetic_contract_keeps_baseline(self):
        result = self.run_prepare()
        self.assertEqual(inventory(self.base), self.initial)
        manifest = json.loads((self.output / "release-manifest.monitor.json").read_text())
        old = json.loads(self.manifest_path.read_text())
        manifest.pop("long_session_diagnostic_layer")
        for entry in manifest["files"]:
            if entry["path"] == BUILDER.UI_PATH:
                entry.update(size=len((self.base / BUILDER.UI_PATH).read_bytes()),
                             sha256=self.base_pin)
        self.assertEqual(manifest, old)
        self.assertTrue(result["other_serialized_content_unchanged"])

    def test_wrong_ui_rejected_before_writes(self):
        (self.base / BUILDER.UI_PATH).write_bytes(b"wrong source composition")
        self.reject_unchanged()

    def test_non152_rejected_before_writes(self):
        (self.base / "configs/network.json").write_text(json.dumps({"mode": "remote-host",
            "server_ip": "180.188.24.87", "client_server_ip": "180.188.24.87"}))
        self.reject_unchanged()

    def test_changed_manifest_is_not_reendorsed(self):
        value = json.loads(self.manifest_path.read_text())
        value["keep"]["marker"] = 28
        self.manifest_path.write_text(json.dumps(value))
        self.reject_unchanged()

    def test_output_inside_source_is_refused(self):
        self.reject_unchanged(self.base / "runtime/client-patched/monitor-tools")

    def test_output_equal_source_is_refused(self):
        self.reject_unchanged(self.base)

    def test_missing_observer_leaves_no_partial_candidate(self):
        self.reject_unchanged(observer=self.directory / "missing-observer.exe")

    def test_existing_conflicting_bundle_not_overwritten(self):
        self.run_prepare()
        (self.output / "qqt-client-monitor.exe").write_bytes(b"PREEXISTING DIFFERENT INPUT")
        self.reject_unchanged()

    def test_output_junction_into_source_is_refused(self):
        link = self.directory / "candidate-junction"
        command = [r"C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe",
                   "-NoProfile", "-NonInteractive", "-Command",
                   "New-Item -ItemType Junction -Path '%s' -Target '%s' | Out-Null" %
                   (str(link).replace("'", "''"), str(self.base).replace("'", "''"))]
        completed = subprocess.run(command, capture_output=True)
        self.assertEqual(completed.returncode, 0, completed.stderr.decode(errors="replace"))
        self.reject_unchanged(link)


def canonical(value):
    if hasattr(value, "co_consts") and hasattr(value, "co_code"):
        fields = ("co_argcount", "co_nlocals", "co_stacksize", "co_flags", "co_code",
                  "co_names", "co_varnames", "co_filename", "co_name", "co_firstlineno",
                  "co_lnotab", "co_freevars", "co_cellvars")
        return {"fields": tuple((field, getattr(value, field)) for field in fields),
                "consts": tuple(canonical(item) for item in value.co_consts)}
    if isinstance(value, (tuple, list)):
        return tuple(canonical(item) for item in value)
    return value


class RealBaselineReadOnly(unittest.TestCase):
    def test_real_ce19_root_constant_only_and_native_inputs(self):
        path = BASE / BUILDER.UI_PATH
        before = path.read_bytes()
        self.assertEqual(digest(before), BUILDER.BASE_UI)
        manifest_raw = (BASE / "release-manifest.json").read_bytes()
        self.assertEqual(digest(manifest_raw), EXPECTED_BASE_MANIFEST)
        original = BUILDER.payload(path)
        old = subprocess.check_output(["git", "-C", str(REPO), "show",
            BUILDER.BASE_SOURCE+":scripts/feature-ui/team_steps_fragment.py"])
        new = subprocess.check_output(["git", "-C", str(REPO), "show",
            BUILDER.CLOCK_SOURCE+":scripts/feature-ui/team_steps_fragment.py"])
        old_ascii, new_ascii = BUILDER.ascii_source(old), BUILDER.ascii_source(new)
        self.assertEqual(original.count(old_ascii), 1)
        fragment = BUILDER.ascii_source(
            (REPO / "scripts/feature-ui/long_session_monitor_fragment.py").read_bytes())
        changed = original.replace(old_ascii, new_ascii, 1) + b"\n\n" + fragment + b"\n"
        old_field = b"s" + struct.pack("<i", len(original)) + original
        new_field = b"s" + struct.pack("<i", len(changed)) + changed
        self.assertEqual(before.count(old_field), 1)
        after = before.replace(old_field, new_field, 1)
        self.assertEqual(after.replace(new_field, old_field, 1), before)
        candidate = OUTPUT / "actual-readonly-uiMain.monitor.pyc"
        candidate.write_bytes(after)
        previous = BUILDER.load_module(str(path))[3]
        current = BUILDER.load_module(str(candidate))[3]
        a, b = canonical(previous), canonical(current)
        self.assertEqual(a["fields"], b["fields"])
        self.assertEqual(len(a["consts"]), len(b["consts"]))
        differences = [index for index, (x, y) in enumerate(zip(a["consts"], b["consts"])) if x != y]
        self.assertEqual(differences, [180], "A code binding outside root payload changed")
        self.assertEqual(BUILDER.payload(candidate), changed)
        self.assertEqual(digest(path.read_bytes()), BUILDER.BASE_UI)
        protected = 0
        for entry in json.loads(manifest_raw.decode("utf-8-sig"))["files"]:
            if Path(entry["path"]).suffix.lower() in (".exe", ".dll", ".pyd"):
                self.assertEqual(digest((BASE / entry["path"]).read_bytes()), entry["sha256"])
                protected += 1
        self.assertGreaterEqual(protected, 40)
        print("REAL_BASELINE protected_native=%d root_const=180 before=%s after=%s; no install/launch" %
              (protected, digest(before), digest(after)))


def main():
    global OUTPUT, BASE
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--base-client", type=Path, required=True)
    options = parser.parse_args()
    OUTPUT = options.output.resolve()
    BASE = options.base_client.resolve(strict=True)
    if OUTPUT == BASE or BASE in OUTPUT.parents:
        parser.error("Test scratch must be outside the real client")
    OUTPUT.mkdir(parents=True, exist_ok=False)
    suite = unittest.TestSuite([unittest.defaultTestLoader.loadTestsFromTestCase(BuilderContracts),
                              unittest.defaultTestLoader.loadTestsFromTestCase(RealBaselineReadOnly)])
    result = unittest.TextTestRunner(verbosity=2).run(suite)
    raise SystemExit(0 if result.wasSuccessful() else 1)


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Owned temporary text only; never generate/read/execute a PE or real key."""
import copy
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(ROOT / "tools"))
import catalog_v2_common as C


def fixtures():
    contract = C.load_contract()
    inventory = {"schema": "QQT-MW2-INVENTORY/2", "source_commit": C.SOURCE,
        "patch_matrix_sha256": C.MATRIX, "components": [
            {"id": module["id"], "path": module["name"], "timestamp": module["timestamp"],
             "image_size": module["image_size"]} for module in contract["modules"]] + [
            {"id": 3, "path": "qqtfeatures.pyd", "timestamp": 17, "image_size": 65536}]}
    roles = {"schema": "QQT-MW2-PATCH-ROLES-INPUT/1", "components": [
        {"id": 1, "role": "passive", "observer_abi": 0, "review_sha256": "1" * 64},
        {"id": 2, "role": "passive", "observer_abi": 0, "review_sha256": "2" * 64},
        {"id": 3, "role": "observer", "observer_abi": 2, "review_sha256": "3" * 64}], "writers": [
        {"component": 3, "writer": 7, "kind": "image_range", "module": 1, "rva": 256, "width": 16},
        {"component": 3, "writer": 7, "kind": "non_executable_image", "module": 1, "rva": 0, "width": 0},
        {"component": 3, "writer": 7, "kind": "owned_private_allocation", "module": 0, "rva": 0, "width": 0},
        {"component": 3, "writer": 8, "kind": "owned_private_allocation", "module": 0, "rva": 0, "width": 0}]}
    return contract, inventory, roles


def synthetic_catalog(inventory, roles, contract):
    raw = C.canonical_patch_roles(inventory, roles, contract)
    # These are deliberate static test labels, NOT measure_artifact results.
    measured = [{"id": component["id"], "timestamp": component["timestamp"], "image_size": component["image_size"],
        "sha256": contract["modules"][index]["sha256"] if index < 2 else "3" * 64}
        for index, component in enumerate(inventory["components"])]
    return raw, C.canonical_catalog(inventory, measured, raw, contract), measured


class Contract(unittest.TestCase):
    def setUp(self):
        self.contract, self.inventory, self.roles = fixtures()

    def bad_role(self, roles):
        with self.assertRaises(ValueError):
            C.canonical_patch_roles(self.inventory, roles, self.contract)

    def test_canonical_bind_has_no_catalog_or_binary_hash_cycle(self):
        roles, catalog, _ = synthetic_catalog(self.inventory, self.roles, self.contract)
        self.assertEqual(catalog.decode().splitlines()[6], C.sha256_bytes(roles))
        self.assertTrue(roles.startswith(b"QQT-MW2-PATCH-ROLES\n1\n"))
        self.assertNotIn(C.sha256_bytes(catalog).encode(), roles)
        self.assertNotIn(self.contract["modules"][0]["sha256"].encode(), roles)

    def test_inventory_rejects_opaque_legacy_patch_path(self):
        bad = copy.deepcopy(self.inventory)
        bad["patch_catalog_path"] = "arbitrary.json"
        with self.assertRaises(ValueError):
            C.canonical_patch_roles(bad, self.roles, self.contract)

    def test_every_component_explicit(self):
        self.roles["components"].pop(0)
        self.bad_role(self.roles)

    def test_passive_requires_nonzero_review(self):
        self.roles["components"][0]["review_sha256"] = "0" * 64
        self.bad_role(self.roles)

    def test_wrong_observer_abi(self):
        self.roles["components"][2]["observer_abi"] = 1
        self.bad_role(self.roles)

    def test_passive_writer_rejected(self):
        self.roles["writers"][0]["component"] = 1
        self.bad_role(self.roles)

    def test_duplicate_and_unsorted_clauses(self):
        for change in (lambda x: x["writers"].append(copy.deepcopy(x["writers"][-1])),
                       lambda x: x["writers"].reverse()):
            bad = copy.deepcopy(self.roles)
            change(bad)
            self.bad_role(bad)

    def test_all_protected_first_and_last_bytes_rejected(self):
        for window in self.contract["windows"]:
            for rva in (window["rva"], window["rva"] + window["width"] - 1):
                with self.subTest(module=window["module_id"], rva=rva):
                    bad = copy.deepcopy(self.roles)
                    bad["writers"] = [{"component": 3, "writer": 7, "kind": "image_range",
                        "module": window["module_id"], "rva": rva, "width": 1}]
                    self.bad_role(bad)

    def test_unknown_dynamic_module_rejected(self):
        self.roles["writers"][1]["module"] = 99
        self.bad_role(self.roles)

    def test_private_policy_canonical_zero_fields(self):
        self.roles["writers"][2]["module"] = 1
        self.bad_role(self.roles)

    def test_fixed_writer_capacity(self):
        private = self.roles["writers"][-1]
        self.roles["writers"] = [{**private, "writer": writer} for writer in range(1, 66)]
        self.bad_role(self.roles)

    def test_boolean_and_overflow_integers_rejected(self):
        for value in (True, -1, 1 << 32, "7", None):
            bad = copy.deepcopy(self.roles)
            bad["writers"][0]["writer"] = value
            self.bad_role(bad)

    def test_duplicate_unknown_and_null_json_fields_rejected(self):
        for raw in (b'{"schema":1,"schema":2}', b'{"schema":NaN}'):
            with self.assertRaises(ValueError):
                C.parse_json_bytes(raw)
        self.roles["writers"][0]["unknown"] = 1
        self.bad_role(self.roles)

    def test_exact_baseline_facts_and_hash_are_checked(self):
        raw, _, measured = synthetic_catalog(self.inventory, self.roles, self.contract)
        measured[0]["sha256"] = "e" * 64
        with self.assertRaises(ValueError):
            C.canonical_catalog(self.inventory, measured, raw, self.contract)
        self.inventory["components"][0]["timestamp"] += 1
        with self.assertRaises(ValueError):
            C.canonical_patch_roles(self.inventory, self.roles, self.contract)

    def test_create_only_text_cli_and_no_opaque_output_name(self):
        with tempfile.TemporaryDirectory(prefix="a07-role-text-") as directory:
            root = Path(directory)
            inventory, spec = root / "inventory.json", root / "roles.json"
            inventory.write_text(json.dumps(self.inventory), encoding="utf-8")
            spec.write_text(json.dumps(self.roles), encoding="utf-8")
            out = root / C.ROLE_FILENAME
            command = [sys.executable, str(ROOT / "tools/build_patch_roles_v2.py"),
                "--inventory", str(inventory), "--role-spec", str(spec), "--out", str(out)]
            first = subprocess.run(command, capture_output=True, text=True)
            self.assertEqual(first.returncode, 0, first.stderr)
            before = out.read_bytes()
            self.assertEqual(before, C.canonical_patch_roles(self.inventory, self.roles, self.contract))
            repeated = subprocess.run(command, capture_output=True, text=True)
            self.assertNotEqual(repeated.returncode, 0)
            self.assertEqual(out.read_bytes(), before)
            command[-1] = str(root / "opaque.json")
            wrong_name = subprocess.run(command, capture_output=True, text=True)
            self.assertNotEqual(wrong_name.returncode, 0)
            self.assertFalse((root / "opaque.json").exists())

    def test_read_bound_and_artifact_scope_without_any_pe(self):
        with tempfile.TemporaryDirectory(prefix="a07-role-scope-") as directory:
            root = Path(directory)
            path = root / "plain.txt"
            path.write_text("Only owned text. No executable bytes.", encoding="ascii")
            with self.assertRaises(ValueError):
                C.exact_artifact(root, path.name)
            with self.assertRaises(ValueError):
                C.exact_artifact(root, "../outside.exe")
            link = root / "link.txt"
            link.symlink_to(path)
            with self.assertRaises(ValueError):
                C.read_text_input(link)


if __name__ == "__main__":
    unittest.main(verbosity=2)

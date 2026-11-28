#!/usr/bin/env python3
"""Meaningful route/state boundary checks against a supplied source snapshot.

No real game, Python 2.3 runtime, network, player inventory or database is used.
"""
import argparse
import importlib.util
import json
import pathlib
import tempfile
import unittest
import zipfile

HERE = pathlib.Path(__file__).resolve().parent
SPEC = importlib.util.spec_from_file_location("web_audit", HERE / "audit-web-requirements-package-20261012.py")
AUDIT = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(AUDIT)
SOURCE_ROOT = None
COMPILER = None
BUILD_DIR = None


class ProductionRoutingTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.build_dir = tempfile.TemporaryDirectory(prefix="qqt-web-audit-tests-") if BUILD_DIR is None else None
        build = pathlib.Path(cls.build_dir.name) if cls.build_dir else BUILD_DIR
        build.mkdir(parents=True, exist_ok=True)
        cls.native = AUDIT.NativeFunctions(SOURCE_ROOT, build, compiler=COMPILER)

    @classmethod
    def tearDownClass(cls):
        if cls.build_dir: cls.build_dir.cleanup()

    def fixture(self):
        return AUDIT.RoutingFixture(SOURCE_ROOT, self.native)

    def test_combine_is_in_exact_native_feature_allowlist(self):
        self.assertTrue(self.native.allowed("/qqt combine 31001 2 " + "a" * 32))
        self.assertFalse(self.native.allowed("/qqt combine-typo 31001 2 " + "a" * 32))
        self.assertFalse(self.native.allowed("/qqt combine\nsecret"))

    def test_production_combine_callback_uses_control_classification(self):
        fixture = self.fixture()
        fixture.start()
        legacy = [e for e in fixture.trace if e["api"] == "ordinary_SectionChat"]
        dedicated = [e for e in fixture.trace if e["api"] == "feature_command"]
        self.assertEqual([], legacy, "Production callback still sends feature text via ordinary chat")
        self.assertEqual(1, len(dedicated))
        self.assertEqual(1, dedicated[0]["production_classification"])

    def test_account_switch_before_control_send_sends_nothing(self):
        fixture = self.fixture()
        fixture.switch_before_control_send = True
        fixture.start()
        writes = [e for e in fixture.trace if e["api"] in ("ordinary_SectionChat", "feature_command")]
        self.assertEqual([], writes, "A pending operation belonging to A was sent under B")

    def test_missing_native_feature_api_has_no_ordinary_chat_fallback(self):
        fixture = self.fixture()
        del fixture.module.feature_command
        del fixture.module.feature_command_preserve_chat
        fixture.start()
        writes = [e for e in fixture.trace if e["api"] in ("ordinary_SectionChat", "feature_command")]
        self.assertEqual([], writes)
        self.assertIsNotNone(fixture.ns["qqtCombineState"]["pending"])

    def test_rapid_repeat_does_not_submit_twice(self):
        fixture = self.fixture()
        fixture.start()
        first = len([e for e in fixture.trace if e["api"] in ("ordinary_SectionChat", "feature_command")])
        fixture.start()
        self.assertEqual(first, len([e for e in fixture.trace if e["api"] in ("ordinary_SectionChat", "feature_command")]))

    def test_timeout_retry_keeps_original_operation_identity(self):
        fixture = self.fixture()
        fixture.start()
        original = fixture.ns["qqtCombineState"]["pending"].copy()
        fixture.now += 16
        fixture.start()
        pending = fixture.ns["qqtCombineState"]["pending"]
        self.assertEqual(original["token"], pending["token"])
        self.assertEqual(original["product"], pending["product"])
        self.assertEqual(original["count"], pending["count"])
        self.assertEqual(1, fixture.ns["qqtCombineState"]["serial"])

    def test_refused_control_send_keeps_retryable_pending_identity(self):
        fixture = self.fixture()
        fixture.fail_send = True
        fixture.start()
        pending = fixture.ns["qqtCombineState"]["pending"]
        self.assertIsNotNone(pending)
        self.assertEqual(0, pending["deadline"])
        self.assertEqual(1, pending["timeout_shown"])
        token = pending["token"]
        fixture.fail_send = False
        fixture.start()
        self.assertEqual(token, fixture.ns["qqtCombineState"]["pending"]["token"])

    def test_reply_for_different_account_or_token_does_not_clear_pending(self):
        fixture = self.fixture()
        fixture.start()
        pending = fixture.ns["qqtCombineState"]["pending"]
        receiver = fixture.ns["qqtReceiveCombineBatch"]
        for uin, token in ((20002, pending["token"]), (10001, "b" * 32)):
            receiver("QQT_COMBINE|%d|%s|ok|31001|2" % (uin, token))
            self.assertIs(pending, fixture.ns["qqtCombineState"]["pending"])

    def test_matching_ack_clears_pending_and_repeat_is_inert(self):
        fixture = self.fixture()
        fixture.start()
        pending = fixture.ns["qqtCombineState"]["pending"]
        message = "QQT_COMBINE|10001|%s|ok|31001|2" % pending["token"]
        fixture.ns["qqtReceiveCombineBatch"](message)
        self.assertIsNone(fixture.ns["qqtCombineState"]["pending"])
        fixture.ns["qqtReceiveCombineBatch"](message)
        self.assertIsNone(fixture.ns["qqtCombineState"]["pending"])

    def test_human_chat_and_typed_reserved_commands_keep_normal_classifier(self):
        for message in ("hello", "/qqt combine 31001 2 " + "a" * 32, "/qqt petsell quote 31001"):
            self.assertEqual(0, self.native.classify(message))

    def test_control_scope_requires_exact_text_and_public_route(self):
        text = "/qqt petsell quote 31001"
        self.assertEqual(1, self.native.classify(text, scope=text))
        self.assertEqual(-1, self.native.classify(text, scope="/qqt petsell quote 31002"))
        self.assertEqual(-1, self.native.classify(text, scope=text, whisper=1))
        self.assertEqual(-1, self.native.classify(text, scope=text, kin=1))

    def test_native_notice_provenance_and_new_receipt_prefixes(self):
        for message in (
                "QQT_PET_SALE|10001|quote|31001|" + "a" * 32 + "|100|1|2000",
                "QQT_ROOM_SIGNUP|10001|STATE|1|1|1|1|2|1|1|701|1|0|0|8||1,1,1,0,0,1",
                "QQT_COMBINE|10001|" + "a" * 32 + "|ok|31001|2"):
            self.assertTrue(self.native.record(message))
            self.assertFalse(self.native.record(message, source=10001))
            self.assertFalse(self.native.record(message, identity=0))
            self.assertFalse(self.native.record(message, declared_size=501))
        self.assertFalse(self.native.record("hello ordinary player message"))

    def test_native_to_python_combine_receipt_drain(self):
        fixture = self.fixture()
        fixture.start()
        pending = fixture.ns["qqtCombineState"]["pending"]
        message = "QQT_COMBINE|10001|%s|ok|31001|2" % pending["token"]
        self.assertTrue(self.native.record(message))
        fixture.drain([message])
        self.assertIsNone(fixture.ns["qqtCombineState"]["pending"])

    def test_sale_drain_delivers_only_current_account_payload(self):
        fixture = self.fixture()
        received = []
        fixture.ns["qqtUpdatePetSaleMessage"] = received.append
        payload = "quote|31001|" + "a" * 32 + "|100|1|2000"
        fixture.drain(["QQT_PET_SALE|20002|" + payload, "QQT_PET_SALE|10001|" + payload])
        self.assertEqual([payload], received)

    def test_new_module_spectator_commands_use_dedicated_route(self):
        fixture = self.fixture()
        with fixture.activate():
            self.assertEqual(1, fixture.ns["qqtScreenCommand"]("/qqt screen status"))
        self.assertFalse([e for e in fixture.trace if e["api"] == "ordinary_SectionChat"])

    def test_missing_spectator_sender_preserves_draft_without_legacy_fallback(self):
        fixture = self.fixture()
        del fixture.module.feature_command
        del fixture.module.feature_command_preserve_chat
        with fixture.activate():
            self.assertEqual(0, fixture.ns["qqtScreenCommand"]("/qqt screen source"))
            self.assertEqual(0, fixture.ns["qqtScreenCommand"]("/qqt combine 31001 2 token"))
            self.assertEqual(0, fixture.ns["qqtScreenCommand"]("ordinary chat"))
        legacy = [e for e in fixture.trace if e["api"] == "ordinary_SectionChat"]
        self.assertEqual([], legacy)
        self.assertEqual((99, 1), (fixture.whisper, fixture.kin))

    def test_paired_dispatch_temporarily_isolates_routes_and_restores_all_context_bytes(self):
        for whisper, kin in ((0, 0), (99, 0), (0, 1), (99, 1)):
            self.assertEqual(1, self.native.dispatch('/qqt screen status', whisper, kin))
            self.assertEqual(0, self.native.dispatch('ordinary player chat', whisper, kin))


class AuditToolBoundaryTests(unittest.TestCase):
    def test_missing_member_is_not_proven_by_a_manifest_label(self):
        with tempfile.TemporaryDirectory() as directory:
            path = pathlib.Path(directory) / "test.zip"
            with zipfile.ZipFile(path, "w") as archive:
                archive.writestr("release-manifest.json", '{"revision":"latest"}')
            report = AUDIT.inspect_archive(path, {"Client.exe": "0" * 64})
            self.assertEqual("KeyError", report["errors"][0]["reason"])
            self.assertFalse(report["gameplay_pass"])

    def test_changed_member_and_path_escape_are_rejected(self):
        with tempfile.TemporaryDirectory() as directory:
            path = pathlib.Path(directory) / "test.zip"
            with zipfile.ZipFile(path, "w") as archive:
                archive.writestr("Client.exe", b"old bytes")
                archive.writestr("../escape", b"not extracted")
            report = AUDIT.inspect_archive(path, {"Client.exe": AUDIT.sha256(b"new bytes")})
            self.assertEqual({"unsafe_or_duplicate_member", "hash_mismatch"}, {e["reason"] for e in report["errors"]})


class RecordingResult(unittest.TextTestResult):
    def __init__(self, *args, **kwargs):
        super().__init__(*args, **kwargs)
        self.records = []

    def addSuccess(self, test):
        super().addSuccess(test)
        self.records.append({"test": test.id(), "status": "PASS"})

    def addFailure(self, test, error):
        super().addFailure(test, error)
        self.records.append({"test": test.id(), "status": "FAIL", "error": str(error[1])})

    def addError(self, test, error):
        super().addError(test, error)
        self.records.append({"test": test.id(), "status": "ERROR", "error": str(error[1])})


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("--source-root", required=True)
    parser.add_argument("--output", required=True)
    parser.add_argument("--compiler")
    parser.add_argument("--build-dir", type=pathlib.Path)
    args = parser.parse_args()
    SOURCE_ROOT = pathlib.Path(args.source_root).resolve()
    COMPILER = args.compiler
    BUILD_DIR = args.build_dir
    before = AUDIT.source_manifest(SOURCE_ROOT)
    suite = unittest.TestSuite((unittest.defaultTestLoader.loadTestsFromTestCase(ProductionRoutingTests),
                                unittest.defaultTestLoader.loadTestsFromTestCase(AuditToolBoundaryTests)))
    result = unittest.TextTestRunner(verbosity=2, resultclass=RecordingResult).run(suite)
    after = AUDIT.source_manifest(SOURCE_ROOT)
    report = {"runtime": "Linux Python 3 + g++ C++17; extracted production functions with game API doubles",
              "source_root": str(SOURCE_ROOT), "source_files": before,
              "source_unchanged": before == after,
              "test_count": result.testsRun, "failures": len(result.failures), "errors": len(result.errors),
              "tests": result.records, "windows_game_tested": False, "python23_tested": False,
              "network_tested": False, "real_player_data_used": False,
              "full_functional_acceptance": "NOT_RUN"}
    pathlib.Path(args.output).write_text(json.dumps(report, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    raise SystemExit(0 if result.wasSuccessful() and before == after else 1)

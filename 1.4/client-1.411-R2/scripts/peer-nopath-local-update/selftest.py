#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""apply.py 的纯 fixture 自测：临时目录注入 policy，不触碰正式 root/source，不启动游戏。

覆盖工单要求：
  * 错 baseline / 源 SHA / ROOT-ADMISSION / checker SHA / 只读 pin
  * 正式进程 busy、进程路径不可读、launcher/core 在 root
  * stage2 中途写失败 → 成对回滚
  * 同期他人写入不覆盖
  * rollback receipt 路径逃逸 / 备份 SHA 不符 / token 非法
  * 正常 apply 后严格 pair + 原始备份；重复 apply 拒绝
  * 正常 rollback、busy 阻塞、plan 不写不跑 checker、symlink/reparse 拒绝
"""

from __future__ import annotations

import hashlib
import json
import os
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest import mock

HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))
import apply  # noqa: E402

LIMIT = 1 << 20

FAKE_CHECKER = r'''import json, os, sys, time
here = os.path.dirname(os.path.abspath(__file__))
with open(os.path.join(here, "invocations.jsonl"), "a", encoding="utf-8") as fh:
    fh.write(json.dumps({"argv": sys.argv[1:]}) + "\n")
try:
    with open(os.path.join(here, "mode.json"), encoding="utf-8") as fh:
        cfg = json.load(fh)
except OSError:
    cfg = {}
mode = cfg.get("mode", "allowed")
if mode == "sleep":
    time.sleep(float(cfg.get("sleep_s", 5)))
report = {"allowed": mode == "allowed", "scope": "local_game_directory_only",
          "sample_execution": mode == "sample_true", "elapsed_ms": 1, "modules": 46, "files": 45}
if mode == "recovery":
    report["recovery"] = {"unexpected": True}
if mode == "error":
    report["error"] = "synthetic"
print(json.dumps(report))
sys.exit(0 if mode in ("allowed", "sample_true", "recovery") else 1)
'''


def sha_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha_path(path: Path) -> str:
    digest = hashlib.sha256()
    with open(str(path), "rb") as handle:
        while True:
            chunk = handle.read(LIMIT)
            if not chunk:
                break
            digest.update(chunk)
    return digest.hexdigest()


def tree_snapshot(root: Path) -> dict:
    snapshot = {}
    if not root.exists():
        return snapshot
    for current, _dirs, files in os.walk(str(root)):
        for name in files:
            path = Path(current) / name
            try:
                snapshot[str(path.relative_to(root))] = sha_path(path)
            except OSError:
                snapshot[str(path.relative_to(root))] = "unreadable"
    return snapshot


class Fixture:
    def __init__(self, root: Path) -> None:
        self.root = root
        self.workspace = root / "ws"
        self.formal = root / "formal"
        self.source = self.workspace / "source"
        self.audit = self.workspace / "audit"
        self.tools = root / "tools"
        self.pyd_baseline = b"fixture-baseline-pyd-" + b"a" * 64
        self.core_baseline = b"fixture-baseline-core-" + b"b" * 96
        self.pyd_new = b"fixture-v2-pyd-" + b"c" * 80
        self.core_new = b"fixture-v2-core-" + b"d" * 112
        self.client_pin = b"fixture-client-exe-pin"
        self.d3d8_pin = b"fixture-d3d8-pin"
        self.sentinel = b"do-not-touch"
        for directory in (self.formal / "runtime" / "client-patched", self.formal / "runtime" / "bin",
                          self.source, self.tools):
            directory.mkdir(parents=True, exist_ok=True)
        (self.formal / "runtime" / "client-patched" / "qqtfeatures.pyd").write_bytes(self.pyd_baseline)
        (self.formal / "runtime" / "bin" / "qqt-launcher-core.exe").write_bytes(self.core_baseline)
        (self.formal / "runtime" / "client-patched" / "Client.exe").write_bytes(self.client_pin)
        (self.formal / "runtime" / "client-patched" / "d3d8.dll").write_bytes(self.d3d8_pin)
        (self.formal / "runtime" / "client-patched" / "qqt-features.ini").write_bytes(self.sentinel)
        (self.source / "qqtfeatures.pyd").write_bytes(self.pyd_new)
        (self.source / "qqt-launcher-core.exe").write_bytes(self.core_new)
        self.admission = self.source / "ROOT-ADMISSION.json"
        self.write_admission()
        self.checker = self.source / "fake-checker.py"
        self.checker.write_text(FAKE_CHECKER, encoding="utf-8")
        self.checker.chmod(0o755)
        self.mode_file = self.source / "mode.json"
        self.invocations = self.source / "invocations.jsonl"
        self.set_checker_mode("allowed")
        self.procs = []

    def write_admission(self, *, pyd_sha=None, core_sha=None, schema="qqt-peer-nopath-candidate-v1",
                        client_compatibility=10) -> None:
        doc = {
            "schema": schema,
            "client_compatibility": client_compatibility,
            "client_sha256": sha_bytes(self.client_pin),
            "pyd": {"file": "qqtfeatures.pyd", "sha256": pyd_sha or sha_bytes(self.pyd_new), "size": len(self.pyd_new)},
            "core": {"file": "qqt-launcher-core.exe", "sha256": core_sha or sha_bytes(self.core_new), "size": len(self.core_new)},
            "notes": "fixture only",
        }
        self.admission.write_text(json.dumps(doc, indent=2), encoding="utf-8")

    def set_checker_mode(self, mode: str, **extra) -> None:
        payload = {"mode": mode}
        payload.update(extra)
        self.mode_file.write_text(json.dumps(payload), encoding="utf-8")

    def policy(self, **overrides):
        pairs = (
            apply.PairSpec("pyd", "qqtfeatures.pyd", "runtime/client-patched/qqtfeatures.pyd",
                           sha_bytes(self.pyd_baseline), sha_bytes(self.pyd_new), len(self.pyd_new), "pyd"),
            apply.PairSpec("core", "qqt-launcher-core.exe", "runtime/bin/qqt-launcher-core.exe",
                           sha_bytes(self.core_baseline), sha_bytes(self.core_new), len(self.core_new), "core"),
        )
        kwargs = dict(
            workspace=self.workspace,
            formal_root=self.formal,
            source_dir=self.source,
            audit_root=self.audit,
            checker=self.checker,
            admission=self.admission,
            checker_sha256=sha_path(self.checker),
            admission_sha256=sha_path(self.admission),
            admission_schema="qqt-peer-nopath-candidate-v1",
            client_compatibility=10,
            readonly_pins=(
                ("runtime/client-patched/Client.exe", sha_bytes(self.client_pin)),
                ("runtime/client-patched/d3d8.dll", sha_bytes(self.d3d8_pin)),
            ),
            pairs=pairs,
            checker_timeout_s=20.0,
            checker_command_prefix=(sys.executable,),
            process_probe=lambda: list(self.procs),
        )
        kwargs.update(overrides)
        return apply.Policy(**kwargs)

    def target(self, name: str) -> Path:
        if name == "pyd":
            return self.formal / "runtime" / "client-patched" / "qqtfeatures.pyd"
        return self.formal / "runtime" / "bin" / "qqt-launcher-core.exe"

    def token_of(self, result: dict) -> str:
        return Path(result["receipt_dir"]).name.replace("local-update-", "", 1)

    def update_dirs(self) -> list:
        if not self.audit.exists():
            return []
        return sorted(path.name for path in self.audit.iterdir() if path.name.startswith("local-update-"))


class FakeShellRunner:
    """替代真实 powershell/pwsh 调用的纯 fixture runner；不执行 CIM。"""

    def __init__(self, mapping):
        self.mapping = mapping
        self.calls = []

    def __call__(self, executable):
        self.calls.append(executable)
        value = self.mapping[executable]
        if isinstance(value, BaseException):
            raise value
        returncode, stdout = value[0], value[1]
        stderr = value[2] if len(value) > 2 else b""
        return subprocess.CompletedProcess(args=[executable], returncode=returncode, stdout=stdout, stderr=stderr)


VALID_SNAPSHOT = b'[{"ProcessId": 42, "Name": "other.exe", "ExecutablePath": null}]'

BAD_SNAPSHOTS = [
    b"",
    b"   ",
    b"[]",
    b"null",
    b"{}",
    b'"text"',
    b"[1]",
    b"[[]]",
    b"{",
    b'[{"ProcessId": 0, "Name": "System Idle Process", "ExecutablePath": null}]',
    b'[{"ProcessId": -3, "Name": "x.exe", "ExecutablePath": null}]',
    b'[{"ProcessId": 1.0, "Name": "x.exe", "ExecutablePath": null}]',
    b'[{"ProcessId": true, "Name": "x.exe", "ExecutablePath": null}]',
    b'[{"ProcessId": 1, "Name": "", "ExecutablePath": null}]',
    b'[{"ProcessId": 1, "Name": "   ", "ExecutablePath": null}]',
    b'[{"ProcessId": 1, "Name": null, "ExecutablePath": null}]',
    b'[{"ProcessId": 1, "Name": 5, "ExecutablePath": null}]',
    b'[{"ProcessId": 1, "Name": "x.exe", "ExecutablePath": 5}]',
    b'[{"ProcessId": 1, "Name": "x.exe"}]',
    b'[{"ProcessId": 1, "ExecutablePath": null}]',
    b'[{"Name": "x.exe", "ExecutablePath": null}]',
    b'[{"ProcessId": 1, "Name": "ok.exe", "ExecutablePath": null}, {"ProcessId": 2}]',
]


class ProcessSnapshotTests(unittest.TestCase):
    def test_bad_snapshots_from_both_shells_are_unavailable(self):
        for payload in BAD_SNAPSHOTS:
            with self.subTest(payload=payload[:48]):
                runner = FakeShellRunner({"powershell.exe": (0, payload), "pwsh.exe": (0, payload)})
                with self.assertRaises(apply.ProbeUnavailable):
                    apply.windows_process_probe(platform_name="nt", shell_runner=runner)
                self.assertEqual(runner.calls, ["powershell.exe", "pwsh.exe"])

    def test_none_stdout_is_unavailable(self):
        runner = FakeShellRunner({"powershell.exe": (0, None), "pwsh.exe": (0, None)})
        with self.assertRaises(apply.ProbeUnavailable):
            apply.windows_process_probe(platform_name="nt", shell_runner=runner)

    def test_bad_first_shell_falls_back_to_second(self):
        cases = {
            "rc": {"powershell.exe": (1, b"failed"), "pwsh.exe": (0, VALID_SNAPSHOT)},
            "oserror": {"powershell.exe": OSError("synthetic"), "pwsh.exe": (0, VALID_SNAPSHOT)},
            "empty": {"powershell.exe": (0, b""), "pwsh.exe": (0, VALID_SNAPSHOT)},
            "empty_list": {"powershell.exe": (0, b"[]"), "pwsh.exe": (0, VALID_SNAPSHOT)},
            "malformed": {"powershell.exe": (0, b"{"), "pwsh.exe": (0, VALID_SNAPSHOT)},
            "bad_row": {"powershell.exe": (0, b'[{"ProcessId": 0}]'), "pwsh.exe": (0, VALID_SNAPSHOT)},
        }
        for name, mapping in cases.items():
            with self.subTest(case=name):
                runner = FakeShellRunner(mapping)
                items = apply.windows_process_probe(platform_name="nt", shell_runner=runner)
                self.assertEqual([(item.pid, item.name, item.path) for item in items], [(42, "other.exe", None)])
                self.assertEqual(runner.calls, ["powershell.exe", "pwsh.exe"])

    def test_single_dict_snapshot_accepted(self):
        payload = b'{"ProcessId": 7, "Name": "single.exe", "ExecutablePath": "C:/tmp/single.exe"}'
        runner = FakeShellRunner({"powershell.exe": (0, payload), "pwsh.exe": (0, payload)})
        items = apply.windows_process_probe(platform_name="nt", shell_runner=runner)
        self.assertEqual([(item.pid, item.name, item.path) for item in items], [(7, "single.exe", "C:/tmp/single.exe")])

    def test_non_windows_platform_is_unavailable(self):
        runner = FakeShellRunner({"powershell.exe": (0, VALID_SNAPSHOT), "pwsh.exe": (0, VALID_SNAPSHOT)})
        with self.assertRaises(apply.ProbeUnavailable):
            apply.windows_process_probe(platform_name="posix", shell_runner=runner)
        self.assertEqual(runner.calls, [])


class FixtureTests(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp = tempfile.TemporaryDirectory(prefix="qqt-local-update-selftest-")
        self.fx = Fixture(Path(self.tmp.name))

    def tearDown(self) -> None:
        self.tmp.cleanup()

    # ------------------------------------------------------------------
    # 固定 policy / CLI
    # ------------------------------------------------------------------
    def test_production_policy_is_fixed(self) -> None:
        policy = apply.PRODUCTION_POLICY
        self.assertEqual(policy.formal_root, Path("E:/ds工作区/codex/2026-09-18/new-chat/work/installer-check-20260920"))
        self.assertEqual(policy.source_dir, Path("E:/QQ堂/工作区/辅机持续优化-20261114/candidate/nopath-pair-v2"))
        self.assertEqual([p.key for p in policy.pairs], ["pyd", "core"])
        self.assertEqual(policy.pairs[0].baseline_sha256, apply.PYD_BASELINE_SHA256)
        self.assertEqual(policy.pairs[1].new_sha256, apply.CORE_V2_SHA256)
        self.assertEqual(policy.checker_sha256, apply.CHECKER_SHA256)
        self.assertEqual(policy.source_dir.name, "nopath-pair-v2")

    def test_cli_rejects_root_and_source_arguments(self) -> None:
        for argv in (["--root", "x"], ["--source", "y"], ["--execute", "--root", "z"]):
            with self.assertRaises(SystemExit) as ctx:
                apply.main(argv)
            self.assertEqual(ctx.exception.code, 2)

    def test_both_bad_shell_snapshots_make_collect_busy(self):
        runner = FakeShellRunner({"powershell.exe": (0, b""), "pwsh.exe": (0, b"[]")})
        policy = self.fx.policy(
            process_probe=lambda: apply.windows_process_probe(platform_name="nt", shell_runner=runner))
        probe = apply.collect_processes(policy)
        self.assertFalse(probe["available"])
        self.assertTrue(probe["busy"])
        self.assertEqual(runner.calls, ["powershell.exe", "pwsh.exe"])

    def test_fixture_empty_probe_stays_synthetic_idle(self):
        probe = apply.collect_processes(self.fx.policy())
        self.assertTrue(probe["available"])
        self.assertFalse(probe["busy"])
        self.assertEqual(probe["count"], 0)

    def test_valid_snapshot_busy_rules_for_client_and_launcher(self):
        formal_client = self.fx.formal / "runtime" / "client-patched" / "Client.exe"
        formal_core = self.fx.formal / "runtime" / "bin" / "qqt-launcher-core.exe"
        outside_client = self.fx.root / "other" / "Client.exe"

        def probe_for(rows):
            payload = json.dumps(rows).encode("utf-8")
            runner = FakeShellRunner({"powershell.exe": (0, payload), "pwsh.exe": (0, payload)})
            return lambda: apply.windows_process_probe(platform_name="nt", shell_runner=runner)

        cases = [
            ([{"ProcessId": 10, "Name": "Client.exe", "ExecutablePath": None}], "client_path_unreadable"),
            ([{"ProcessId": 11, "Name": "QQTang-Client.exe", "ExecutablePath": str(formal_client)}], "client_in_formal_root"),
            ([{"ProcessId": 12, "Name": "qqt-launcher-core.exe", "ExecutablePath": str(formal_core)}], "launcher_in_formal_root"),
        ]
        for rows, reason in cases:
            with self.subTest(reason=reason):
                probe = apply.collect_processes(self.fx.policy(process_probe=probe_for(rows)))
                self.assertTrue(probe["available"])
                self.assertTrue(probe["busy"])
                self.assertEqual(probe["matches"][0]["reason"], reason)

        probe = apply.collect_processes(self.fx.policy(process_probe=probe_for(
            [{"ProcessId": 13, "Name": "Client.exe", "ExecutablePath": str(outside_client)}])))
        self.assertTrue(probe["available"])
        self.assertFalse(probe["busy"])

    # ------------------------------------------------------------------
    # plan
    # ------------------------------------------------------------------
    def test_plan_is_read_only_and_does_not_run_checker(self) -> None:
        before = tree_snapshot(self.fx.root)
        result = apply.plan(self.fx.policy())
        self.assertEqual(result["status"], "plan_ready")
        self.assertTrue(result["ok"])
        self.assertTrue(result["would_update"])
        self.assertEqual(result["pair_stage"], "baseline_pair")
        self.assertFalse(self.fx.invocations.exists())
        self.assertFalse(self.fx.audit.exists())
        self.assertEqual(tree_snapshot(self.fx.root), before)

    def test_plan_busy_client_path_unknown_and_launcher_in_root(self) -> None:
        client = self.fx.formal / "runtime" / "client-patched" / "Client.exe"
        self.fx.procs = [apply.ProcessInfo(11, "Client.exe", None)]
        result = apply.plan(self.fx.policy())
        self.assertEqual(result["status"], "plan_busy")
        self.assertTrue(result["processes"]["busy"])
        self.assertFalse(self.fx.audit.exists())
        self.fx.procs = [apply.ProcessInfo(12, "QQTang-Client.exe", str(client))]
        self.assertEqual(apply.plan(self.fx.policy())["status"], "plan_busy")
        self.fx.procs = [apply.ProcessInfo(13, "qqt-launcher-core.exe", str(self.fx.formal / "runtime" / "bin" / "qqt-launcher-core.exe"))]
        self.assertEqual(apply.plan(self.fx.policy())["status"], "plan_busy")
        self.assertFalse(self.fx.audit.exists())

    def test_plan_unavailable_process_probe_is_busy(self) -> None:
        def boom():
            raise apply.ProbeUnavailable("synthetic")

        result = apply.plan(self.fx.policy(process_probe=boom))
        self.assertEqual(result["status"], "plan_busy")
        self.assertFalse(result["processes"]["available"])

    def test_plan_reports_wrong_baseline_and_source_without_writes(self) -> None:
        self.fx.target("pyd").write_bytes(b"foreign")
        policy = self.fx.policy()
        result = apply.plan(policy)
        self.assertEqual(result["status"], "plan_blocked")
        codes = {item["code"] for item in result["problems"]}
        self.assertIn("target_state", codes)
        self.assertFalse(self.fx.audit.exists())

        self.fx.target("pyd").write_bytes(self.fx.pyd_baseline)
        (self.fx.source / "qqt-launcher-core.exe").write_bytes(b"tampered-source")
        result = apply.plan(self.fx.policy())
        codes = {item["code"] for item in result["problems"]}
        self.assertIn("source_sha_mismatch", codes)
        self.assertFalse(self.fx.audit.exists())

    def test_plan_reparse_parent_rejected(self) -> None:
        outside = self.fx.root / "outside-runtime"
        outside.mkdir()
        target = self.fx.formal / "runtime"
        try:
            backup = self.fx.root / "runtime-real"
            target.rename(backup)
            os.symlink(str(backup), str(target), target_is_directory=True)
        except (OSError, NotImplementedError) as exc:
            self.skipTest(f"symlink unavailable: {exc}")
        result = apply.plan(self.fx.policy())
        self.assertEqual(result["status"], "plan_blocked")
        self.assertIn("path_reparse", {item["code"] for item in result["problems"]})
        self.assertFalse(self.fx.audit.exists())

    # ------------------------------------------------------------------
    # 前置拒绝
    # ------------------------------------------------------------------
    def test_execute_refuses_wrong_states_without_backup(self) -> None:
        cases = {
            "unexpected": (b"foreign-pyd", self.fx.core_baseline),
            "mixed": (self.fx.pyd_new, self.fx.core_baseline),
        }
        for expected_stage, (pyd, core) in cases.items():
            with self.subTest(stage=expected_stage):
                self.fx.target("pyd").write_bytes(pyd)
                self.fx.target("core").write_bytes(core)
                result = apply.execute(self.fx.policy())
                self.assertEqual(result["status"], "refused")
                self.assertEqual(result["reason"], "target_state")
                self.assertIn(expected_stage, result["detail"])
                self.assertEqual(self.fx.update_dirs(), [])
                self.fx.target("pyd").write_bytes(self.fx.pyd_baseline)

    def test_execute_refuses_bad_source_admission_checker_and_pins(self) -> None:
        original_core = (self.fx.source / "qqt-launcher-core.exe").read_bytes()
        (self.fx.source / "qqt-launcher-core.exe").write_bytes(original_core + b"x")
        result = apply.execute(self.fx.policy())
        self.assertEqual((result["status"], result["reason"]), ("refused", "source_sha_mismatch"))
        (self.fx.source / "qqt-launcher-core.exe").write_bytes(original_core)

        policy = self.fx.policy()
        self.fx.admission.write_text("{}\n", encoding="utf-8")
        result = apply.execute(policy)
        self.assertEqual(result["reason"], "admission_sha_mismatch")
        self.fx.write_admission()

        self.fx.write_admission(pyd_sha="0" * 64)
        result = apply.execute(self.fx.policy())
        self.assertEqual(result["reason"], "admission_invalid")
        self.fx.write_admission()

        result = apply.execute(self.fx.policy(checker_sha256="0" * 64))
        self.assertEqual(result["reason"], "checker_sha_mismatch")

        (self.fx.formal / "runtime" / "client-patched" / "d3d8.dll").write_bytes(b"changed")
        result = apply.execute(self.fx.policy())
        self.assertEqual(result["reason"], "readonly_pin_mismatch")
        self.assertEqual(self.fx.update_dirs(), [])

    def test_execute_refuses_qa_pyd_admission(self) -> None:
        qa_sha = "e16eadd64097b1ea9858f06150488b9b15233ecf683fa5447445e41da8ecadd9"
        self.fx.write_admission(pyd_sha=qa_sha)
        result = apply.execute(self.fx.policy())
        self.assertEqual(result["status"], "refused")
        self.assertEqual(result["reason"], "admission_invalid")
        self.assertEqual(self.fx.update_dirs(), [])

    def test_execute_busy_refuses_without_writes(self) -> None:
        self.fx.procs = [apply.ProcessInfo(21, "Client.exe", None)]
        result = apply.execute(self.fx.policy())
        self.assertEqual((result["status"], result["reason"]), ("busy", "process_busy"))
        self.assertEqual(self.fx.update_dirs(), [])
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_baseline)

    def test_client_outside_formal_root_does_not_block(self) -> None:
        outside = self.fx.root / "other-client" / "Client.exe"
        outside.parent.mkdir(parents=True)
        outside.write_bytes(b"outside")
        self.fx.procs = [apply.ProcessInfo(22, "Client.exe", str(outside))]
        result = apply.execute(self.fx.policy())
        self.assertEqual(result["status"], "complete")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_new)

    def test_execute_refuses_foreign_temp_without_overwrite(self) -> None:
        temp = self.fx.target("core").with_name("qqt-launcher-core.exe.tmp")
        temp.write_bytes(b"other-window-temp")
        result = apply.execute(self.fx.policy())
        self.assertEqual((result["status"], result["reason"]), ("refused", "temp_exists"))
        self.assertEqual(temp.read_bytes(), b"other-window-temp")
        self.assertEqual(self.fx.update_dirs(), [])

    # ------------------------------------------------------------------
    # 正常 apply / 重复 apply / 回滚
    # ------------------------------------------------------------------
    def test_apply_complete_pair_backup_and_checker(self) -> None:
        before = tree_snapshot(self.fx.root)
        policy = self.fx.policy()
        result = apply.execute(policy)
        self.assertEqual(result["status"], "complete")
        self.assertTrue(result["ok"])
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_new)
        self.assertEqual(self.fx.target("core").read_bytes(), self.fx.core_new)
        receipt_dir = Path(result["receipt_dir"])
        self.assertEqual((receipt_dir / "originals" / "qqtfeatures.pyd").read_bytes(), self.fx.pyd_baseline)
        self.assertEqual((receipt_dir / "originals" / "qqt-launcher-core.exe").read_bytes(), self.fx.core_baseline)
        self.assertEqual((self.fx.formal / "runtime" / "client-patched" / "qqt-features.ini").read_bytes(), self.fx.sentinel)
        self.assertEqual((self.fx.formal / "runtime" / "client-patched" / "Client.exe").read_bytes(), self.fx.client_pin)
        invocation = json.loads(self.fx.invocations.read_text(encoding="utf-8").splitlines()[-1])
        self.assertEqual(invocation["argv"], ["--client-root", str(self.fx.formal / "runtime" / "client-patched")])
        doc = json.loads((receipt_dir / "receipt.json").read_text(encoding="utf-8"))
        self.assertEqual(doc["schema"], apply.RECEIPT_SCHEMA)
        self.assertEqual(doc["status"], "complete")
        self.assertTrue(all(row["target_after_sha256"] == row["new_sha256"] for row in doc["pairs"]))
        stages = sorted(path.name for path in receipt_dir.glob("stage-*.json"))
        self.assertGreaterEqual(len(stages), 5)
        text = (receipt_dir / "receipt.json").read_text(encoding="utf-8").lower()
        for forbidden in ("player", "account", "password"):
            self.assertNotIn(forbidden, text)
        after = tree_snapshot(self.fx.root)
        for rel, sha in before.items():
            if rel.endswith(("qqtfeatures.pyd", "qqt-launcher-core.exe")) and not rel.startswith("ws"):
                continue
            self.assertEqual(after.get(rel), sha, rel)

    def test_repeat_apply_refused_without_second_backup(self) -> None:
        first = apply.execute(self.fx.policy())
        self.assertEqual(first["status"], "complete")
        second = apply.execute(self.fx.policy())
        self.assertEqual(second["status"], "already_updated")
        self.assertFalse(second["ok"])
        self.assertEqual(len(self.fx.update_dirs()), 1)
        self.assertFalse((self.fx.target("pyd").with_name("qqtfeatures.pyd.tmp")).exists())

    def test_checker_failures_rollback_pair(self) -> None:
        for mode in ("denied", "sample_true", "recovery", "error"):
            with self.subTest(mode=mode):
                self.fx.set_checker_mode(mode)
                result = apply.execute(self.fx.policy())
                self.assertEqual(result["status"], "failed_rolled_back", result.get("detail"))
                self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_baseline)
                self.assertEqual(self.fx.target("core").read_bytes(), self.fx.core_baseline)
                self.assertFalse((self.fx.target("pyd").with_name("qqtfeatures.pyd.tmp")).exists())
                receipt = Path(result["receipt_dir"])
                self.assertEqual((receipt / "originals" / "qqtfeatures.pyd").read_bytes(), self.fx.pyd_baseline)
        self.fx.set_checker_mode("allowed")

    def test_checker_timeout_rolls_back_pair(self) -> None:
        self.fx.set_checker_mode("sleep", sleep_s=5)
        result = apply.execute(self.fx.policy(checker_timeout_s=0.3))
        self.assertEqual(result["status"], "failed_rolled_back")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_baseline)
        self.assertEqual(self.fx.target("core").read_bytes(), self.fx.core_baseline)

    def test_stage2_write_failure_rolls_back_pair(self) -> None:
        original = apply.prepare_target_tmp
        calls = {"count": 0}

        def failing(policy, pair):
            calls["count"] += 1
            if calls["count"] == 2:
                raise apply.UpdateRefused("stage2_write_failed", "synthetic failure before core temp")
            return original(policy, pair)

        with mock.patch.object(apply, "prepare_target_tmp", failing):
            result = apply.execute(self.fx.policy())
        self.assertEqual(result["status"], "failed_rolled_back")
        self.assertEqual(result["reason"], "stage2_write_failed")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_baseline)
        self.assertEqual(self.fx.target("core").read_bytes(), self.fx.core_baseline)
        receipt = Path(result["receipt_dir"])
        doc = json.loads((receipt / "receipt.json").read_text(encoding="utf-8"))
        self.assertEqual(doc["status"], "failed_rolled_back")
        self.assertIn("failure", [row["stage"] for row in doc["stages"]])

    def test_stage2_replace_failure_rolls_back_pair_and_keeps_temp_evidence(self) -> None:
        original = apply.replace_target_file

        def failing(temp, target):
            if target.name == "qqt-launcher-core.exe":
                raise apply.UpdateRefused("replace_failed", "synthetic failure at core replace")
            original(temp, target)

        with mock.patch.object(apply, "replace_target_file", failing):
            result = apply.execute(self.fx.policy())
        self.assertEqual(result["status"], "failed_rolled_back")
        self.assertEqual(result["reason"], "replace_failed")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_baseline)
        self.assertEqual(self.fx.target("core").read_bytes(), self.fx.core_baseline)
        core_temp = self.fx.target("core").with_name("qqt-launcher-core.exe.tmp")
        self.assertEqual(core_temp.read_bytes(), self.fx.core_new)
        follow_up = apply.execute(self.fx.policy())
        self.assertEqual((follow_up["status"], follow_up["reason"]), ("refused", "temp_exists"))
        self.assertEqual(core_temp.read_bytes(), self.fx.core_new)

    def test_concurrent_foreign_write_is_not_clobbered(self) -> None:
        original = apply.replace_target_file

        def foreign_after_first(temp, target):
            original(temp, target)
            if target.name == "qqtfeatures.pyd":
                self.fx.target("core").write_bytes(b"other-window-core-write")

        with mock.patch.object(apply, "replace_target_file", foreign_after_first):
            result = apply.execute(self.fx.policy())
        self.assertEqual(result["status"], "failed_partial")
        self.assertEqual(result["reason"], "foreign_target_write")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_new)
        self.assertEqual(self.fx.target("core").read_bytes(), b"other-window-core-write")

    def test_checker_failure_with_process_started_does_not_write(self) -> None:
        original = apply.run_checker

        def fail_and_busy(policy):
            self.fx.procs = [apply.ProcessInfo(41, "QQTang-Client.exe", None)]
            raise apply.CheckerError("checker_rejected", "synthetic checker failure")

        with mock.patch.object(apply, "run_checker", fail_and_busy):
            result = apply.execute(self.fx.policy())
        self.assertEqual(result["status"], "failed_needs_exit")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_new)
        self.assertEqual(self.fx.target("core").read_bytes(), self.fx.core_new)
        doc = json.loads((Path(result["receipt_dir"]) / "receipt.json").read_text(encoding="utf-8"))
        self.assertEqual(doc["status"], "failed_needs_exit")

    def test_rollback_complete(self) -> None:
        applied = apply.execute(self.fx.policy())
        self.assertEqual(applied["status"], "complete")
        token = self.fx.token_of(applied)
        receipt = Path(applied["receipt_dir"]) / "receipt.json"
        receipt_sha = sha_path(receipt)
        result = apply.rollback(self.fx.policy(), token)
        self.assertEqual(result["status"], "rollback_complete")
        self.assertTrue(result["ok"])
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_baseline)
        self.assertEqual(self.fx.target("core").read_bytes(), self.fx.core_baseline)
        self.assertEqual(sha_path(receipt), receipt_sha)
        self.assertTrue(Path(result["rollback_receipt"]).is_file())

    def test_rollback_busy_does_not_write(self) -> None:
        applied = apply.execute(self.fx.policy())
        self.fx.procs = [apply.ProcessInfo(31, "QQTang-Client.exe", None)]
        result = apply.rollback(self.fx.policy(), self.fx.token_of(applied))
        self.assertEqual(result["status"], "rollback_busy")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_new)
        self.assertEqual(self.fx.target("core").read_bytes(), self.fx.core_new)

    def test_rollback_refuses_foreign_current_file(self) -> None:
        applied = apply.execute(self.fx.policy())
        self.fx.target("core").write_bytes(b"another-tool-write")
        result = apply.rollback(self.fx.policy(), self.fx.token_of(applied))
        self.assertEqual(result["status"], "rollback_refused")
        self.assertEqual(result["reason"], "target_state")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_new)
        self.assertEqual(self.fx.target("core").read_bytes(), b"another-tool-write")

    def test_rollback_receipt_path_escape_rejected(self) -> None:
        applied = apply.execute(self.fx.policy())
        receipt_dir = Path(applied["receipt_dir"])
        doc = json.loads((receipt_dir / "receipt.json").read_text(encoding="utf-8"))
        escape = receipt_dir / ".." / ".." / "escape"
        escape.mkdir(parents=True, exist_ok=True)
        (escape / "qqtfeatures.pyd").write_bytes(self.fx.pyd_baseline)
        doc["pairs"][0]["backup"] = "../../escape/qqtfeatures.pyd"
        (receipt_dir / "receipt.json").write_text(json.dumps(doc), encoding="utf-8")
        result = apply.rollback(self.fx.policy(), self.fx.token_of(applied))
        self.assertEqual(result["status"], "rollback_refused")
        self.assertEqual(result["reason"], "rollback_receipt_invalid")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_new)
        self.assertEqual(self.fx.target("core").read_bytes(), self.fx.core_new)

    def test_rollback_rejects_token_and_backup_sha(self) -> None:
        applied = apply.execute(self.fx.policy())
        bad = apply.rollback(self.fx.policy(), "../../etc")
        self.assertEqual((bad["status"], bad["reason"]), ("rollback_refused", "token_invalid"))

        receipt_dir = Path(applied["receipt_dir"])
        doc = json.loads((receipt_dir / "receipt.json").read_text(encoding="utf-8"))
        doc["pairs"][0]["new_sha256"] = "0" * 64
        (receipt_dir / "receipt.json").write_text(json.dumps(doc), encoding="utf-8")
        result = apply.rollback(self.fx.policy(), self.fx.token_of(applied))
        self.assertEqual(result["reason"], "rollback_receipt_invalid")

        doc["pairs"][0]["new_sha256"] = sha_bytes(self.fx.pyd_new)
        (receipt_dir / "receipt.json").write_text(json.dumps(doc), encoding="utf-8")
        (receipt_dir / "originals" / "qqt-launcher-core.exe").write_bytes(b"tampered-backup")
        result = apply.rollback(self.fx.policy(), self.fx.token_of(applied))
        self.assertEqual(result["reason"], "rollback_backup_mismatch")
        self.assertEqual(self.fx.target("pyd").read_bytes(), self.fx.pyd_new)

    def test_reapply_after_rollback_uses_new_token_and_keeps_old_backup(self) -> None:
        first = apply.execute(self.fx.policy())
        token_one = self.fx.token_of(first)
        self.assertEqual(apply.rollback(self.fx.policy(), token_one)["status"], "rollback_complete")
        old_backup = Path(first["receipt_dir"]) / "originals" / "qqtfeatures.pyd"
        old_bytes = old_backup.read_bytes()
        second = apply.execute(self.fx.policy())
        self.assertEqual(second["status"], "complete")
        self.assertNotEqual(self.fx.token_of(first), self.fx.token_of(second))
        self.assertEqual(len(self.fx.update_dirs()), 2)
        self.assertEqual(old_backup.read_bytes(), old_bytes)

    # ------------------------------------------------------------------
    # 源 symlink 拒绝
    # ------------------------------------------------------------------
    def test_source_symlink_rejected(self) -> None:
        outside = self.fx.root / "outside-pyd"
        outside.write_bytes(self.fx.pyd_new)
        source = self.fx.source / "qqtfeatures.pyd"
        try:
            source.unlink()
            os.symlink(str(outside), str(source))
        except (OSError, NotImplementedError) as exc:
            self.skipTest(f"symlink unavailable: {exc}")
        result = apply.execute(self.fx.policy())
        self.assertEqual(result["status"], "refused")
        self.assertIn(result["reason"], ("path_reparse", "not_regular_file"))
        self.assertEqual(self.fx.update_dirs(), [])


if __name__ == "__main__":
    unittest.main(verbosity=2)

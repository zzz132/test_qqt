#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""QQ堂本地普通 V2 二文件配对更新工具（默认 plan，只读）。

固定边界（CLI 不可覆盖）：
  * T         = E:/QQ堂/工作区/辅机持续优化-20261114
  * 正式 root = E:/ds工作区/codex/2026-09-18/new-chat/work/installer-check-20260920
  * source    = T/candidate/nopath-pair-v2（唯一）
  * 只写 runtime/client-patched/qqtfeatures.pyd 与 runtime/bin/qqt-launcher-core.exe

模式：
  --plan（默认） 只读检查；不建目录、不写正式目录、不运行 checker。
  --execute      显式授权后备份 originals、原子替换二文件、运行只读 checker。
  --rollback T   只回滚本工具 receipt 且当前文件仍为本工具新 pair 的情况。

本文件只交付代码；真实执行由 Root 决定。selftest.py 只在临时 fixture 目录运行。
"""

from __future__ import annotations

import argparse
import datetime as _dt
import hashlib
import json
import os
import re
import secrets
import stat
import subprocess
import sys
import traceback
from pathlib import Path
from typing import Any, Callable, Dict, List, Optional, Sequence, Tuple

TOOL_NAME = "qqt-peer-nopath-local-update"
TOOL_VERSION = "1.0.0"
RECEIPT_SCHEMA = "qqt-peer-nopath-local-update-receipt-v1"
ROLLBACK_SCHEMA = "qqt-peer-nopath-local-update-rollback-v1"
STAGE_SCHEMA = "qqt-peer-nopath-local-update-stage-v1"

WORKSPACE = Path("E:/QQ堂/工作区/辅机持续优化-20261114")
FORMAL_ROOT = Path("E:/ds工作区/codex/2026-09-18/new-chat/work/installer-check-20260920")
SOURCE_DIR = WORKSPACE / "candidate" / "nopath-pair-v2"
AUDIT_ROOT = WORKSPACE / "audit"

PYD_FILE = "qqtfeatures.pyd"
CORE_FILE = "qqt-launcher-core.exe"
CHECKER_FILE = "qqt-module-check.exe"
ADMISSION_FILE = "ROOT-ADMISSION.json"

PYD_BASELINE_SHA256 = "af40319beb94dfb4054fdfdbb47600612d32803da0a99f1238d2e8a1b6c0bb75"
CORE_BASELINE_SHA256 = "dc2cf95adf964b033972de01d7aa16711a92ac01a03f60c9b4005838d5084292"
PYD_V2_SHA256 = "61da24d0f8919a1ef425a56b354648c6f477dc13b620ee851cc201a8d73e4819"
CORE_V2_SHA256 = "277012d302314511e6291e24a84d24a5784eb1d3b8f99f4b6bb82ae3672a05a1"
PYD_V2_SIZE = 3051008
CORE_V2_SIZE = 18301952
CHECKER_SHA256 = "bee8c63325adb5bbd8e06e938e7854e7611dccac3f4f60bdca5b18abf7f14b6b"
ADMISSION_SHA256 = "40ea29424064db34563c1fabb0e8d43b9e62cdf67c2dd38ee1f76616c535a6ec"
ADMISSION_SCHEMA = "qqt-peer-nopath-candidate-v1"
CLIENT_COMPATIBILITY = 10

CLIENT_PIN_SHA256 = "dd27a8b2cb866a167dfa26342e5a019881268593843368156fe35eed088d2d68"
D3D8_PIN_SHA256 = "270043b3b843a785f8721f3f797e152541cbd7a320c9168439e1d89b1f3abcfa"

TARGET_PYD_REL = "runtime/client-patched/qqtfeatures.pyd"
TARGET_CORE_REL = "runtime/bin/qqt-launcher-core.exe"
CLIENT_ROOT_REL = "runtime/client-patched"
CLIENT_PIN_REL = "runtime/client-patched/Client.exe"
D3D8_PIN_REL = "runtime/client-patched/d3d8.dll"

CLIENT_PROCESS_NAMES = ("client.exe", "qqtang-client.exe")
LAUNCHER_PROCESS_NAMES = ("qqt-launcher-core.exe", "qqt-launch-local.exe", "qqt-login-immediate.exe", "qqt-launcher-ctl.exe")

# 只按完整 SHA 拒绝已知 QA/私有 source 工件，不按文件名信任。
REJECTED_SOURCE_SHA256 = {
    "e16eadd64097b1ea9858f06150488b9b15233ecf683fa5447445e41da8ecadd9": "qa-private-input-pyd",
    "7e1fee253652511235643b85784096a28bcdf7916857581859658991764393e0": "qa-exact-scaler",
    "197274b03e7f9a59408e88f9c4823d1000859551460468efd6be0f4b641e116b": "private-d3d8to9-translator",
}

TOKEN_RE = re.compile(r"^\d{8}T\d{6}Z-[0-9a-f]{8}$")
FILE_ATTRIBUTE_REPARSE_POINT = 0x00000400
CREATE_NO_WINDOW = 0x08000000


class UpdateRefused(Exception):
    """可预期拒绝/失败；busy=True 表示正式进程导致阻塞。"""

    def __init__(self, code: str, detail: str, *, busy: bool = False) -> None:
        super().__init__(f"{code}: {detail}")
        self.code = code
        self.detail = detail
        self.busy = busy


class CheckerError(UpdateRefused):
    pass


class ProbeUnavailable(Exception):
    pass


class ProcessInfo:
    __slots__ = ("pid", "name", "path")

    def __init__(self, pid: int, name: str, path: Optional[str]) -> None:
        self.pid = int(pid)
        self.name = str(name or "")
        self.path = str(path) if path else None


class PairSpec:
    __slots__ = ("key", "filename", "relpath", "baseline_sha256", "new_sha256", "new_size", "admission_key")

    def __init__(self, key, filename, relpath, baseline_sha256, new_sha256, new_size, admission_key):
        self.key = key
        self.filename = filename
        self.relpath = relpath
        self.baseline_sha256 = baseline_sha256
        self.new_sha256 = new_sha256
        self.new_size = int(new_size)
        self.admission_key = admission_key


class Policy:
    """生产策略固定；selftest 注入临时目录 fixture（可换 checker/process_probe）。"""

    __slots__ = (
        "workspace", "formal_root", "source_dir", "audit_root", "checker", "admission",
        "checker_sha256", "admission_sha256", "admission_schema", "client_compatibility",
        "readonly_pins", "pairs", "checker_timeout_s", "checker_command_prefix", "process_probe",
    )

    def __init__(self, *, workspace, formal_root, source_dir, audit_root, checker, admission,
                 checker_sha256, admission_sha256, admission_schema, client_compatibility,
                 readonly_pins, pairs, checker_timeout_s=300.0, checker_command_prefix=(),
                 process_probe=None):
        self.workspace = Path(workspace)
        self.formal_root = Path(formal_root)
        self.source_dir = Path(source_dir)
        self.audit_root = Path(audit_root)
        self.checker = Path(checker)
        self.admission = Path(admission)
        self.checker_sha256 = str(checker_sha256)
        self.admission_sha256 = str(admission_sha256)
        self.admission_schema = str(admission_schema)
        self.client_compatibility = int(client_compatibility)
        self.readonly_pins = tuple((str(a), str(b)) for a, b in readonly_pins)
        self.pairs = tuple(pairs)
        self.checker_timeout_s = float(checker_timeout_s)
        self.checker_command_prefix = tuple(str(x) for x in checker_command_prefix)
        self.process_probe = process_probe


def make_production_policy() -> Policy:
    return Policy(
        workspace=WORKSPACE,
        formal_root=FORMAL_ROOT,
        source_dir=SOURCE_DIR,
        audit_root=AUDIT_ROOT,
        checker=SOURCE_DIR / CHECKER_FILE,
        admission=SOURCE_DIR / ADMISSION_FILE,
        checker_sha256=CHECKER_SHA256,
        admission_sha256=ADMISSION_SHA256,
        admission_schema=ADMISSION_SCHEMA,
        client_compatibility=CLIENT_COMPATIBILITY,
        readonly_pins=((CLIENT_PIN_REL, CLIENT_PIN_SHA256), (D3D8_PIN_REL, D3D8_PIN_SHA256)),
        pairs=(
            PairSpec("pyd", PYD_FILE, TARGET_PYD_REL, PYD_BASELINE_SHA256, PYD_V2_SHA256, PYD_V2_SIZE, "pyd"),
            PairSpec("core", CORE_FILE, TARGET_CORE_REL, CORE_BASELINE_SHA256, CORE_V2_SHA256, CORE_V2_SIZE, "core"),
        ),
    )


PRODUCTION_POLICY = make_production_policy()


def utc_now() -> str:
    return _dt.datetime.now(_dt.timezone.utc).strftime("%Y-%m-%dT%H:%M:%S.%fZ")


def _norm(path: Any) -> str:
    text = os.path.abspath(str(path))
    if text.startswith("\\\\?\\"):
        text = text[4:]
    return os.path.normcase(text)


def _same_path(left: Any, right: Any) -> bool:
    return left is not None and right is not None and _norm(left) == _norm(right)


def _is_within(path: Any, root: Any) -> bool:
    try:
        candidate = _norm(path)
        anchor = _norm(root)
        return candidate == anchor or os.path.commonpath([candidate, anchor]) == anchor
    except (ValueError, OSError):
        return False


def _stat_is_reparse(info: os.stat_result) -> bool:
    if stat.S_ISLNK(info.st_mode):
        return True
    return bool((getattr(info, "st_file_attributes", 0) or 0) & FILE_ATTRIBUTE_REPARSE_POINT)


def _assert_chain(anchor: Path, target: Path, kind: str, *, allow_missing_leaf: bool = False) -> None:
    """逐级验证 anchor→target 无 symlink/junction/reparse，且 realpath 不逃逸。"""
    anchor_abs = Path(os.path.abspath(str(anchor)))
    target_abs = Path(os.path.abspath(str(target)))
    if not _is_within(target_abs, anchor_abs):
        raise UpdateRefused("path_outside_anchor", f"{kind}: {target_abs} 不在 {anchor_abs} 内")
    if not os.path.lexists(str(anchor_abs)):
        raise UpdateRefused("path_missing", f"{kind}: anchor 不存在 {anchor_abs}")
    anchor_info = os.lstat(str(anchor_abs))
    if _stat_is_reparse(anchor_info):
        raise UpdateRefused("path_reparse", f"{kind}: anchor 是 reparse {anchor_abs}")
    if not stat.S_ISDIR(anchor_info.st_mode):
        raise UpdateRefused("path_not_directory", f"{kind}: anchor 不是目录 {anchor_abs}")
    rel = os.path.relpath(str(target_abs), str(anchor_abs))
    parts = [] if rel in (".", "") else rel.split(os.sep)
    current = anchor_abs
    for index, part in enumerate(parts):
        current = current / part
        leaf = index == len(parts) - 1
        if not os.path.lexists(str(current)):
            if leaf and allow_missing_leaf:
                return
            raise UpdateRefused("path_missing", f"{kind}: 缺少 {current}")
        info = os.lstat(str(current))
        if _stat_is_reparse(info):
            raise UpdateRefused("path_reparse", f"{kind}: 路径含 reparse {current}")
        if not leaf and not stat.S_ISDIR(info.st_mode):
            raise UpdateRefused("path_not_directory", f"{kind}: 中间路径不是目录 {current}")
    real = os.path.realpath(str(target_abs))
    if _norm(real) != _norm(target_abs):
        raise UpdateRefused("path_realpath_escape", f"{kind}: realpath 逃逸 {target_abs} -> {real}")


def _require_regular_file(path: Path, kind: str) -> os.stat_result:
    if not os.path.lexists(str(path)):
        raise UpdateRefused("file_missing", f"{kind}: 不存在 {path}")
    info = os.lstat(str(path))
    if _stat_is_reparse(info):
        raise UpdateRefused("path_reparse", f"{kind}: 是 reparse {path}")
    if not stat.S_ISREG(info.st_mode):
        raise UpdateRefused("not_regular_file", f"{kind}: 不是普通文件 {path}")
    return info


def _stat_identity(info: os.stat_result) -> Tuple[int, int, int, int]:
    return (int(info.st_size), int(info.st_mtime_ns), int(getattr(info, "st_ino", 0)), int(getattr(info, "st_dev", 0)))


def sha256_file(path: Path) -> Dict[str, Any]:
    target = Path(path)
    for _ in range(3):
        before = _require_regular_file(target, "sha256")
        digest = hashlib.sha256()
        size = 0
        with open(str(target), "rb") as handle:
            while True:
                chunk = handle.read(1 << 20)
                if not chunk:
                    break
                digest.update(chunk)
                size += len(chunk)
        after = os.stat(str(target))
        if _stat_identity(before) == _stat_identity(after) and size == int(after.st_size):
            return {"sha256": digest.hexdigest(), "size": int(after.st_size), "mtime_ns": int(after.st_mtime_ns)}
    raise UpdateRefused("unstable_file", f"读取期间文件持续变化: {target}")


def _load_json(path: Path) -> Any:
    try:
        raw = Path(path).read_bytes()
    except OSError as exc:
        raise UpdateRefused("read_failed", f"{path}: {exc}")
    try:
        return json.loads(raw.decode("utf-8-sig"))
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise UpdateRefused("invalid_json", f"{path}: {exc}")


def _json_bytes(obj: Any) -> bytes:
    return (json.dumps(obj, ensure_ascii=False, indent=2) + "\n").encode("utf-8")


def _write_json_exclusive(path: Path, obj: Any) -> None:
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0)
    fd = os.open(str(path), flags, 0o644)
    try:
        with open(fd, "wb", closefd=False) as handle:
            handle.write(_json_bytes(obj))
            handle.flush()
            os.fsync(handle.fileno())
    finally:
        os.close(fd)


def _write_json_atomic(path: Path, obj: Any) -> None:
    temp = path.with_name(path.name + ".tmp")
    flags = os.O_WRONLY | os.O_CREAT | os.O_TRUNC | getattr(os, "O_BINARY", 0)
    fd = os.open(str(temp), flags, 0o644)
    try:
        with open(fd, "wb", closefd=False) as handle:
            handle.write(_json_bytes(obj))
            handle.flush()
            os.fsync(handle.fileno())
    finally:
        os.close(fd)
    os.replace(str(temp), str(path))
    fsync_dir(path.parent)


def fsync_dir(path: Path) -> bool:
    """Windows 不能 os.open 目录；失败返回 False，不视为致命。"""
    try:
        fd = os.open(str(path), os.O_RDONLY | getattr(os, "O_BINARY", 0))
    except OSError:
        return False
    try:
        os.fsync(fd)
        return True
    except OSError:
        return False
    finally:
        os.close(fd)


def _copy_file_exclusive(source: Path, destination: Path, expected_sha256: str) -> Dict[str, Any]:
    if os.path.lexists(str(destination)):
        raise UpdateRefused("destination_exists", f"拒绝覆盖已存在文件 {destination}")
    _require_regular_file(source, "copy_source")
    flags = os.O_WRONLY | os.O_CREAT | os.O_EXCL | getattr(os, "O_BINARY", 0)
    fd = os.open(str(destination), flags, 0o644)
    digest = hashlib.sha256()
    size = 0
    try:
        with open(fd, "wb", closefd=False) as out, open(str(source), "rb") as inp:
            while True:
                chunk = inp.read(1 << 20)
                if not chunk:
                    break
                out.write(chunk)
                digest.update(chunk)
                size += len(chunk)
            out.flush()
            os.fsync(out.fileno())
    finally:
        os.close(fd)
    actual = digest.hexdigest()
    if expected_sha256 and actual != expected_sha256:
        raise UpdateRefused("copy_sha_mismatch", f"{source} -> {destination} SHA 不符: 期望 {expected_sha256} 实际 {actual}")
    return {"sha256": actual, "size": size}


# ---------------------------------------------------------------------------
# source / 只读 pin / checker / 目标状态
# ---------------------------------------------------------------------------
def verify_source(policy: Policy) -> Dict[str, Any]:
    """验证唯一 source 目录、ROOT-ADMISSION SHA 与内容、二文件 SHA/尺寸。"""
    _assert_chain(policy.workspace, policy.source_dir, "source_dir")
    _assert_chain(policy.workspace, policy.admission, "admission")
    if _is_within(policy.source_dir, policy.formal_root) or _is_within(policy.formal_root, policy.source_dir):
        raise UpdateRefused("path_overlap", "source_dir 与 formal_root 不得重叠")
    _require_regular_file(policy.admission, "admission")
    admission_sha = sha256_file(policy.admission)["sha256"]
    if admission_sha != policy.admission_sha256:
        raise UpdateRefused(
            "admission_sha_mismatch",
            f"ROOT-ADMISSION.json SHA 不符: 期望 {policy.admission_sha256} 实际 {admission_sha}",
        )
    admission = _load_json(policy.admission)
    if not isinstance(admission, dict):
        raise UpdateRefused("admission_invalid", "ROOT-ADMISSION.json 不是 JSON 对象")
    if admission.get("schema") != policy.admission_schema:
        raise UpdateRefused("admission_invalid", f"schema={admission.get('schema')!r}")
    if int(admission.get("client_compatibility", -1)) != policy.client_compatibility:
        raise UpdateRefused("admission_invalid", f"client_compatibility={admission.get('client_compatibility')!r}")
    pinned_client = dict(policy.readonly_pins).get(CLIENT_PIN_REL)
    if pinned_client and admission.get("client_sha256") != pinned_client:
        raise UpdateRefused("admission_invalid", "admission.client_sha256 与只读 Client.exe pin 不一致")
    summary = {
        "path": str(policy.admission),
        "sha256": admission_sha,
        "schema": admission.get("schema"),
        "client_compatibility": admission.get("client_compatibility"),
        "client_sha256": admission.get("client_sha256"),
        "source_commit": admission.get("source_commit"),
        "pairs": {},
    }
    for pair in policy.pairs:
        section = admission.get(pair.admission_key)
        if not isinstance(section, dict):
            raise UpdateRefused("admission_invalid", f"缺少 {pair.admission_key} 段")
        if section.get("file") != pair.filename:
            raise UpdateRefused("admission_invalid", f"{pair.admission_key}.file={section.get('file')!r}")
        if section.get("sha256") != pair.new_sha256:
            raise UpdateRefused(
                "admission_invalid",
                f"{pair.admission_key}.sha256={section.get('sha256')!r}，不是固定 V2 {pair.new_sha256}",
            )
        if int(section.get("size", -1)) != pair.new_size:
            raise UpdateRefused("admission_invalid", f"{pair.admission_key}.size 不符")
        source_file = policy.source_dir / pair.filename
        _assert_chain(policy.source_dir, source_file, f"source[{pair.key}]")
        _require_regular_file(source_file, f"source[{pair.key}]")
        info = sha256_file(source_file)
        if info["size"] != pair.new_size or info["sha256"] != pair.new_sha256:
            raise UpdateRefused(
                "source_sha_mismatch",
                f"{pair.filename} SHA/尺寸不符: 期望 {pair.new_sha256}/{pair.new_size} 实际 {info['sha256']}/{info['size']}",
            )
        rejected = REJECTED_SOURCE_SHA256.get(info["sha256"])
        if rejected:
            raise UpdateRefused("source_rejected", f"{pair.filename} 是已知 {rejected}，拒绝使用")
        summary["pairs"][pair.key] = {"file": pair.filename, "sha256": info["sha256"], "size": info["size"]}
    if admission_sha in REJECTED_SOURCE_SHA256:
        raise UpdateRefused("source_rejected", "ROOT-ADMISSION SHA 属于已知 QA/私有工件")
    return summary


def verify_readonly_pins(policy: Policy) -> List[Dict[str, Any]]:
    rows = []
    for rel, expected in policy.readonly_pins:
        path = policy.formal_root / rel
        _assert_chain(policy.formal_root, path, f"pin[{rel}]")
        info = sha256_file(path)
        if info["sha256"] != expected:
            raise UpdateRefused("readonly_pin_mismatch", f"{rel} SHA 不符: 期望 {expected} 实际 {info['sha256']}")
        rows.append({"relpath": rel, "sha256": info["sha256"], "ok": True})
    return rows


def verify_checker(policy: Policy) -> Dict[str, Any]:
    _assert_chain(policy.source_dir, policy.checker, "checker")
    info = sha256_file(policy.checker)
    if info["sha256"] != policy.checker_sha256:
        raise UpdateRefused("checker_sha_mismatch", f"checker SHA 不符: 期望 {policy.checker_sha256} 实际 {info['sha256']}")
    return {"path": str(policy.checker), "sha256": info["sha256"], "size": info["size"], "timeout_s": policy.checker_timeout_s}


def target_path(policy: Policy, pair: PairSpec) -> Path:
    return policy.formal_root / pair.relpath


def verify_targets(policy: Policy) -> Dict[str, Dict[str, Any]]:
    states = {}
    for pair in policy.pairs:
        path = target_path(policy, pair)
        _assert_chain(policy.formal_root, path, f"target[{pair.key}]")
        info = sha256_file(path)
        states[pair.key] = {"path": str(path), "sha256": info["sha256"], "size": info["size"], "mtime_ns": info["mtime_ns"]}
    return states


def classify_pair(policy: Policy, states: Dict[str, Dict[str, Any]]) -> str:
    current = [states[p.key]["sha256"] for p in policy.pairs]
    baseline = [p.baseline_sha256 for p in policy.pairs]
    new = [p.new_sha256 for p in policy.pairs]
    if current == baseline:
        return "baseline_pair"
    if current == new:
        return "new_pair"
    if all(value in (base, fresh) for value, base, fresh in zip(current, baseline, new)):
        return "mixed_pair"
    return "unexpected"


def pairs_view(policy: Policy, states: Dict[str, Dict[str, Any]]) -> List[Dict[str, Any]]:
    rows = []
    for pair in policy.pairs:
        sha = states[pair.key]["sha256"]
        state = "baseline" if sha == pair.baseline_sha256 else "new" if sha == pair.new_sha256 else "unexpected"
        rows.append({
            "key": pair.key,
            "relpath": pair.relpath,
            "baseline_sha256": pair.baseline_sha256,
            "new_sha256": pair.new_sha256,
            "new_size": pair.new_size,
            "current_sha256": sha,
            "current_size": states[pair.key]["size"],
            "state": state,
        })
    return rows


# ---------------------------------------------------------------------------
# 只读进程枚举（Windows PowerShell CIM；不抢焦点、不终止）
# ---------------------------------------------------------------------------
_PS_PROCESS_SCRIPT = (
    "$ErrorActionPreference='Stop';"
    "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8;"
    "$rows=@();"
    # PID 0 是 Windows 保留的 System Idle，不可能承载 Client/launcher；显式排除而不是静默跳过畸形行。
    "foreach($x in @(Get-CimInstance -ClassName Win32_Process -Filter \"ProcessId > 0\")){"
    "$p=$null;try{$p=[string]$x.ExecutablePath}catch{$p=$null};"
    "if([string]::IsNullOrWhiteSpace($p)){$p=$null};"
    "$rows+=[pscustomobject]@{ProcessId=[int]$x.ProcessId;Name=[string]$x.Name;ExecutablePath=$p}"
    "};"
    "ConvertTo-Json -InputObject @($rows) -Compress"
)


def _run_cim_shell(executable: str):
    return subprocess.run(
        [executable, "-NoProfile", "-NonInteractive", "-Command", _PS_PROCESS_SCRIPT],
        capture_output=True,
        timeout=120,
        check=False,
        stdin=subprocess.DEVNULL,
        creationflags=CREATE_NO_WINDOW if os.name == "nt" else 0,
    )


def _decode_shell_text(value: Any) -> str:
    if value is None:
        return ""
    if isinstance(value, bytes):
        return value.decode("utf-8-sig", "replace")
    return str(value)


def parse_process_snapshot(text: str) -> List[ProcessInfo]:
    """严格解析 CIM 快照；空/畸形/任何非法 row 均视为不可得，绝不降级为 idle。"""
    if not isinstance(text, str) or not text.strip():
        raise ProbeUnavailable("empty_process_snapshot")
    try:
        payload = json.loads(text)
    except json.JSONDecodeError as exc:
        raise ProbeUnavailable(f"invalid_process_snapshot_json: {exc}")
    if isinstance(payload, dict):
        payload = [payload]
    if not isinstance(payload, list):
        raise ProbeUnavailable(f"invalid_process_snapshot_type: {type(payload).__name__}")
    if not payload:
        raise ProbeUnavailable("empty_process_snapshot")
    items: List[ProcessInfo] = []
    for index, row in enumerate(payload):
        if not isinstance(row, dict):
            raise ProbeUnavailable(f"row[{index}] 不是对象")
        for key in ("ProcessId", "Name", "ExecutablePath"):
            if key not in row:
                raise ProbeUnavailable(f"row[{index}] 缺少 {key}")
        pid = row["ProcessId"]
        if type(pid) is not int or pid <= 0:
            raise ProbeUnavailable(f"row[{index}].ProcessId 非法: {pid!r}")
        name = row["Name"]
        if not isinstance(name, str) or not name.strip():
            raise ProbeUnavailable(f"row[{index}].Name 非法: {name!r}")
        path = row["ExecutablePath"]
        if path is not None and not isinstance(path, str):
            raise ProbeUnavailable(f"row[{index}].ExecutablePath 非法: {path!r}")
        items.append(ProcessInfo(pid, name, path))
    return items


def windows_process_probe(*, platform_name: Optional[str] = None,
                          shell_runner: Optional[Callable[[str], Any]] = None) -> List[ProcessInfo]:
    platform = os.name if platform_name is None else platform_name
    if platform != "nt":
        raise ProbeUnavailable("process_probe_unsupported_platform")
    runner = shell_runner or _run_cim_shell
    errors: List[str] = []
    for executable in ("powershell.exe", "pwsh.exe"):
        try:
            completed = runner(executable)
        except (OSError, subprocess.SubprocessError) as exc:
            errors.append(f"{executable}: {type(exc).__name__}: {exc}")
            continue
        returncode = int(getattr(completed, "returncode", -1))
        if returncode != 0:
            stderr = _decode_shell_text(getattr(completed, "stderr", b""))
            errors.append(f"{executable}: rc={returncode} stderr={stderr[:200]!r}")
            continue
        text = _decode_shell_text(getattr(completed, "stdout", b""))
        try:
            return parse_process_snapshot(text)
        except ProbeUnavailable as exc:
            errors.append(f"{executable}: {exc}")
            continue
    raise ProbeUnavailable("; ".join(errors) if errors else "process_probe_failed")


def collect_processes(policy: Policy) -> Dict[str, Any]:
    try:
        items = policy.process_probe() if policy.process_probe else windows_process_probe()
    except ProbeUnavailable as exc:
        return {"available": False, "busy": True, "error": str(exc), "count": 0, "matches": []}
    except Exception as exc:  # 注入/fixture 意外失败也按不可判定处理
        return {"available": False, "busy": True, "error": f"{type(exc).__name__}: {exc}", "count": 0, "matches": []}
    matches = []
    for item in items:
        name = (item.name or "").strip().lower()
        if name in CLIENT_PROCESS_NAMES:
            if not item.path:
                matches.append({"pid": item.pid, "name": item.name, "path": None, "reason": "client_path_unreadable"})
            elif _is_within(item.path, policy.formal_root):
                matches.append({"pid": item.pid, "name": item.name, "path": item.path, "reason": "client_in_formal_root"})
        elif name in LAUNCHER_PROCESS_NAMES:
            if not item.path:
                matches.append({"pid": item.pid, "name": item.name, "path": None, "reason": "launcher_path_unreadable"})
            elif _is_within(item.path, policy.formal_root):
                matches.append({"pid": item.pid, "name": item.name, "path": item.path, "reason": "launcher_in_formal_root"})
    return {"available": True, "busy": bool(matches), "error": None, "count": len(items), "matches": matches}


def require_idle(policy: Policy) -> Dict[str, Any]:
    probe = collect_processes(policy)
    if not probe["available"]:
        raise UpdateRefused("process_probe_unavailable", probe.get("error") or "无法枚举进程", busy=True)
    if probe["busy"]:
        raise UpdateRefused("process_busy", json.dumps(probe["matches"], ensure_ascii=False), busy=True)
    return probe


def require_no_stale_temps(policy: Policy) -> None:
    for pair in policy.pairs:
        temp = target_path(policy, pair).with_name(pair.filename + ".tmp")
        _assert_chain(policy.formal_root, temp, f"temp[{pair.key}]", allow_missing_leaf=True)
        if os.path.lexists(str(temp)):
            raise UpdateRefused("temp_exists", f"已存在 {temp}（可能是其他窗口的临时文件），拒绝覆盖")


def guard(policy: Policy, expected: Optional[Dict[str, str]], phase: str, *, check_source: bool = True) -> Dict[str, Any]:
    """执行前/替换前后/checker 前/回滚前后统一守卫。"""
    if check_source:
        verify_source(policy)
    verify_readonly_pins(policy)
    states = verify_targets(policy)
    if expected is not None:
        for pair in policy.pairs:
            if states[pair.key]["sha256"] != expected[pair.key]:
                raise UpdateRefused(
                    "target_changed",
                    f"{phase}: {pair.relpath} 当前 {states[pair.key]['sha256']}，期望 {expected[pair.key]}",
                )
    probe = require_idle(policy)
    return {"phase": phase, "targets": states, "processes": probe, "utc": utc_now()}


# ---------------------------------------------------------------------------
# checker / receipt / plan / execute
# ---------------------------------------------------------------------------
def run_checker(policy: Policy) -> Dict[str, Any]:
    verify_checker(policy)
    client_root = policy.formal_root / CLIENT_ROOT_REL
    _assert_chain(policy.formal_root, client_root, "client_root")
    argv = list(policy.checker_command_prefix) + [str(policy.checker), "--client-root", str(client_root)]
    if any("recover-extra-modules" in part for part in argv):
        raise CheckerError("checker_argv_invalid", "禁止 recover-extra-modules")
    try:
        completed = subprocess.run(
            argv,
            capture_output=True,
            timeout=policy.checker_timeout_s,
            cwd=str(policy.workspace),
            check=False,
            stdin=subprocess.DEVNULL,
            creationflags=CREATE_NO_WINDOW if os.name == "nt" else 0,
        )
    except subprocess.TimeoutExpired:
        raise CheckerError("checker_timeout", f"checker 超过 {policy.checker_timeout_s}s，已终止本工具子进程")
    except OSError as exc:
        raise CheckerError("checker_spawn_failed", f"{type(exc).__name__}: {exc}")
    text = completed.stdout.decode("utf-8", "replace").strip()
    lines = [line for line in text.splitlines() if line.strip()]
    report = None
    if lines:
        try:
            report = json.loads(lines[-1])
        except json.JSONDecodeError:
            report = None
    summary = {
        "argv": argv,
        "returncode": completed.returncode,
        "allowed": report.get("allowed") if isinstance(report, dict) else None,
        "sample_execution": report.get("sample_execution") if isinstance(report, dict) else None,
        "scope": report.get("scope") if isinstance(report, dict) else None,
        "modules": report.get("modules") if isinstance(report, dict) else None,
        "files": report.get("files") if isinstance(report, dict) else None,
        "elapsed_ms": report.get("elapsed_ms") if isinstance(report, dict) else None,
        "stdout_tail": text[-2000:],
        "stderr_tail": completed.stderr.decode("utf-8", "replace")[-2000:],
    }
    if completed.returncode != 0:
        raise CheckerError("checker_rejected", f"rc={completed.returncode}; {summary['stdout_tail']}")
    if not isinstance(report, dict):
        raise CheckerError("checker_output_invalid", f"无法解析 JSON: {summary['stdout_tail']}")
    if report.get("allowed") is not True:
        raise CheckerError("checker_rejected", f"allowed={report.get('allowed')!r}; error={report.get('error')!r}")
    if report.get("sample_execution") is not False:
        raise CheckerError("checker_rejected", f"sample_execution={report.get('sample_execution')!r}")
    if report.get("scope") != "local_game_directory_only":
        raise CheckerError("checker_rejected", f"scope={report.get('scope')!r}")
    if "recovery" in report:
        raise CheckerError("checker_rejected", "checker 返回了 recovery 字段（本工具禁止 recover-extra-modules）")
    if "error" in report:
        raise CheckerError("checker_rejected", f"error={report.get('error')!r}")
    return summary


class ReceiptWriter:
    def __init__(self, directory: Path, doc: Dict[str, Any]) -> None:
        self.dir = Path(directory)
        self.path = self.dir / "receipt.json"
        self.doc = doc
        self.seq = 0

    def stage(self, label: str, *, status: str = "ok", detail: Optional[str] = None,
              extra: Optional[Dict[str, Any]] = None) -> None:
        if not re.match(r"^[a-z0-9][a-z0-9-]{0,63}$", label):
            raise UpdateRefused("stage_label_invalid", label)
        sequence = self.seq
        self.seq += 1
        name = f"stage-{sequence:02d}-{label}.json"
        payload = {
            "schema": STAGE_SCHEMA,
            "tool": TOOL_NAME,
            "version": TOOL_VERSION,
            "token": self.doc["token"],
            "sequence": sequence,
            "stage": label,
            "utc": utc_now(),
            "status": status,
            "detail": detail,
        }
        if extra:
            payload["extra"] = extra
        _write_json_exclusive(self.dir / name, payload)
        self.doc["stages"].append({"sequence": sequence, "stage": label, "utc": payload["utc"],
                                   "status": status, "detail": detail, "file": name})
        self.doc["updated_utc"] = payload["utc"]
        _write_json_atomic(self.path, self.doc)


def new_token(policy: Policy) -> str:
    for _ in range(50):
        token = _dt.datetime.now(_dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ") + "-" + secrets.token_hex(4)
        if not os.path.lexists(str(policy.audit_root / f"local-update-{token}")):
            return token
    raise UpdateRefused("token_collision", "无法生成不重复的 audit token")


def create_receipt(policy: Policy, token: str, states: Dict[str, Dict[str, Any]], probe: Dict[str, Any]) -> ReceiptWriter:
    _assert_chain(policy.workspace, policy.audit_root, "audit_root", allow_missing_leaf=True)
    if not os.path.lexists(str(policy.audit_root)):
        policy.audit_root.mkdir(parents=True)
    _assert_chain(policy.workspace, policy.audit_root, "audit_root")
    receipt_dir = policy.audit_root / f"local-update-{token}"
    try:
        receipt_dir.mkdir()
    except FileExistsError:
        raise UpdateRefused("token_collision", str(receipt_dir))
    _assert_chain(policy.audit_root, receipt_dir, "receipt_dir")
    originals = receipt_dir / "originals"
    originals.mkdir()
    _assert_chain(receipt_dir, originals, "originals")
    doc = {
        "schema": RECEIPT_SCHEMA,
        "tool": TOOL_NAME,
        "version": TOOL_VERSION,
        "token": token,
        "created_utc": utc_now(),
        "updated_utc": utc_now(),
        "mode": "execute",
        "workspace": str(policy.workspace),
        "formal_root": str(policy.formal_root),
        "source_dir": str(policy.source_dir),
        "admission": {"path": str(policy.admission), "sha256": policy.admission_sha256},
        "readonly_pins": [{"relpath": rel, "sha256": sha} for rel, sha in policy.readonly_pins],
        "pairs": [
            {
                "key": pair.key,
                "filename": pair.filename,
                "relpath": pair.relpath,
                "baseline_sha256": pair.baseline_sha256,
                "new_sha256": pair.new_sha256,
                "new_size": pair.new_size,
                "target_before_sha256": states[pair.key]["sha256"],
                "target_after_sha256": None,
                "target_final_sha256": None,
                "backup": f"originals/{pair.filename}",
                "backup_sha256": None,
            }
            for pair in policy.pairs
        ],
        "processes": probe,
        "checker": None,
        "stages": [],
        "status": "in_progress",
        "reason": None,
        "failure": None,
    }
    writer = ReceiptWriter(receipt_dir, doc)
    writer.stage("plan", extra={"initial_pairs": pairs_view(policy, states), "processes": probe})
    return writer


def prepare_target_tmp(policy: Policy, pair: PairSpec) -> Path:
    target = target_path(policy, pair)
    temp = target.with_name(pair.filename + ".tmp")
    _assert_chain(policy.formal_root, temp, f"temp[{pair.key}]", allow_missing_leaf=True)
    if os.path.lexists(str(temp)):
        raise UpdateRefused("temp_exists", f"已存在 {temp}，拒绝覆盖")
    info = _copy_file_exclusive(policy.source_dir / pair.filename, temp, pair.new_sha256)
    if info["size"] != pair.new_size:
        raise UpdateRefused("source_size_mismatch", f"{temp} size={info['size']} 期望 {pair.new_size}")
    fsync_dir(target.parent)
    return temp


def require_file_sha(path: Path, expected: str, kind: str) -> None:
    info = sha256_file(path)
    if info["sha256"] != expected:
        raise UpdateRefused("temp_sha_mismatch", f"{kind} {path} SHA={info['sha256']} 期望 {expected}")


def replace_target_file(temp: Path, target: Path) -> None:
    if not os.path.lexists(str(temp)):
        raise UpdateRefused("temp_missing", str(temp))
    os.replace(str(temp), str(target))


def _pair_row(writer: ReceiptWriter, key: str) -> Dict[str, Any]:
    for row in writer.doc["pairs"]:
        if row["key"] == key:
            return row
    raise UpdateRefused("receipt_invalid", f"receipt 缺少 pair {key}")


def backup_originals(policy: Policy, writer: ReceiptWriter) -> None:
    expected = {pair.key: pair.baseline_sha256 for pair in policy.pairs}
    guard(policy, expected, "pre-backup")
    originals = writer.dir / "originals"
    rows = []
    for pair in policy.pairs:
        target = target_path(policy, pair)
        backup = originals / pair.filename
        temp = backup.with_name(pair.filename + ".tmp")
        if os.path.lexists(str(backup)) or os.path.lexists(str(temp)):
            raise UpdateRefused("backup_exists", f"拒绝覆盖已存在备份 {backup}")
        info = _copy_file_exclusive(target, temp, pair.baseline_sha256)
        if os.path.lexists(str(backup)):
            raise UpdateRefused("backup_exists", f"拒绝覆盖已存在备份 {backup}")
        os.replace(str(temp), str(backup))
        fsync_dir(originals)
        row = _pair_row(writer, pair.key)
        row["backup_sha256"] = info["sha256"]
        rows.append({"key": pair.key, "backup": row["backup"], "sha256": info["sha256"], "size": info["size"]})
    guard(policy, expected, "post-backup")
    writer.stage("backup", extra={"backups": rows})


def base_result(mode: str, policy: Policy) -> Dict[str, Any]:
    return {
        "tool": TOOL_NAME,
        "version": TOOL_VERSION,
        "mode": mode,
        "utc": utc_now(),
        "workspace": str(policy.workspace),
        "formal_root": str(policy.formal_root),
        "source_dir": str(policy.source_dir),
    }


def plan(policy: Policy) -> Dict[str, Any]:
    """只读 plan：不建目录、不写正式目录、不运行 checker。"""
    out = base_result("plan", policy)
    problems: List[Dict[str, Any]] = []
    admission = None
    try:
        admission = verify_source(policy)
    except UpdateRefused as exc:
        problems.append({"code": exc.code, "detail": exc.detail})
    pins = []
    try:
        pins = verify_readonly_pins(policy)
    except UpdateRefused as exc:
        problems.append({"code": exc.code, "detail": exc.detail})
    try:
        states = verify_targets(policy)
        out["pairs"] = pairs_view(policy, states)
        out["pair_stage"] = classify_pair(policy, states)
        if out["pair_stage"] not in ("baseline_pair", "new_pair"):
            problems.append({"code": "target_state", "detail": f"pair_stage={out['pair_stage']}"})
    except UpdateRefused as exc:
        problems.append({"code": exc.code, "detail": exc.detail})
    checker = None
    try:
        checker = verify_checker(policy)
    except UpdateRefused as exc:
        problems.append({"code": exc.code, "detail": exc.detail})
    probe = collect_processes(policy)
    warnings = []
    for pair in policy.pairs:
        temp = target_path(policy, pair).with_name(pair.filename + ".tmp")
        if os.path.lexists(str(temp)):
            warnings.append({"code": "temp_exists", "detail": f"已存在 {temp}；execute 会拒绝直到人工核对"})
    out.update({"admission": admission, "pins": pins, "checker": checker, "processes": probe,
                "problems": problems, "warnings": warnings})
    if problems:
        status, ok = "plan_blocked", False
    elif not probe["available"] or probe["busy"]:
        status, ok = "plan_busy", False
    elif out.get("pair_stage") == "new_pair":
        status, ok = "plan_already_updated", True
    elif out.get("pair_stage") == "baseline_pair":
        status, ok = "plan_ready", True
    else:
        status, ok = "plan_blocked", False
    out.update({"status": status, "ok": ok, "would_update": status == "plan_ready"})
    return out


def execute(policy: Policy) -> Dict[str, Any]:
    """显式 --execute：备份 originals → 二文件原子替换 → 只读 checker。"""
    out = base_result("execute", policy)
    writer: Optional[ReceiptWriter] = None
    try:
        verify_source(policy)
        verify_readonly_pins(policy)
        verify_checker(policy)
        states = verify_targets(policy)
        stage = classify_pair(policy, states)
        if stage == "new_pair":
            out.update({"status": "already_updated", "ok": False, "reason": "already_updated",
                        "detail": "两个目标已是本工具新 pair，拒绝重复 apply",
                        "pairs": pairs_view(policy, states), "processes": collect_processes(policy)})
            return out
        if stage != "baseline_pair":
            raise UpdateRefused("target_state", f"pair_stage={stage}，拒绝在混合/未知状态下写入")
        probe = require_idle(policy)
        require_no_stale_temps(policy)
        token = new_token(policy)
        writer = create_receipt(policy, token, states, probe)
        try:
            backup_originals(policy, writer)
            expected = {pair.key: pair.baseline_sha256 for pair in policy.pairs}
            for index, pair in enumerate(policy.pairs, 1):
                guard(policy, expected, f"pre-write-{index}")
                temp = prepare_target_tmp(policy, pair)
                guard(policy, expected, f"pre-replace-{index}")
                require_file_sha(temp, pair.new_sha256, "target-temp")
                require_file_sha(target_path(policy, pair), expected[pair.key], "target-pre-replace")
                replace_target_file(temp, target_path(policy, pair))
                fsync_dir(target_path(policy, pair).parent)
                expected[pair.key] = pair.new_sha256
                _pair_row(writer, pair.key)["target_after_sha256"] = pair.new_sha256
                guard(policy, expected, f"post-replace-{index}")
                writer.stage(f"replace-{index:02d}", extra={"pair": pair.key, "sha256": pair.new_sha256})
            guard(policy, expected, "pre-checker")
            checker = run_checker(policy)
            writer.doc["checker"] = checker
            writer.stage("checker", extra={"checker": checker})
            final_guard = guard(policy, expected, "post-checker")
            for pair in policy.pairs:
                _pair_row(writer, pair.key)["target_final_sha256"] = pair.new_sha256
            writer.doc["status"] = "complete"
            writer.stage("result", extra={"status": "complete"})
            out.update({"status": "complete", "ok": True, "reason": None, "detail": "pair 更新并 checker 通过",
                        "pairs": pairs_view(policy, final_guard["targets"]), "checker": checker,
                        "processes": final_guard["processes"]})
        except UpdateRefused as exc:
            out.update(recover_after_failure(policy, writer, exc))
        except Exception as exc:
            wrapped = UpdateRefused("unexpected_error", f"{type(exc).__name__}: {exc}\n{traceback.format_exc()}")
            out.update(recover_after_failure(policy, writer, wrapped))
    except UpdateRefused as exc:
        out.update({"status": "busy" if exc.busy else "refused", "ok": False, "reason": exc.code, "detail": exc.detail})
    except Exception as exc:
        out.update({"status": "error", "ok": False, "reason": "unexpected_exception",
                    "detail": f"{type(exc).__name__}: {exc}", "traceback": traceback.format_exc()})
    finally:
        if writer is not None:
            out["receipt_dir"] = str(writer.dir)
            try:
                out["receipt_sha256"] = sha256_file(writer.path)["sha256"]
            except Exception:
                out["receipt_sha256"] = None
    return out


# ---------------------------------------------------------------------------
# 失败恢复与 rollback
# ---------------------------------------------------------------------------
def _restore_pairs(policy: Policy, backup_paths: Dict[str, Path], to_restore: Sequence[PairSpec],
                   states: Dict[str, Dict[str, Any]], writer: Optional[ReceiptWriter] = None) -> Dict[str, Any]:
    """只把当前仍为本工具新 SHA 的文件用已验证 backup 恢复为 baseline。"""
    expected = {pair.key: states[pair.key]["sha256"] for pair in policy.pairs}
    restored: List[str] = []
    info: Optional[Dict[str, Any]] = None
    try:
        for pair in to_restore:
            guard(policy, expected, f"pre-restore-{pair.key}", check_source=False)
            target = target_path(policy, pair)
            temp = target.with_name(pair.filename + ".tmp")
            _assert_chain(policy.formal_root, temp, f"restore-temp[{pair.key}]", allow_missing_leaf=True)
            if os.path.lexists(str(temp)):
                return {"ok": False, "manual": True, "restored": restored,
                        "code": "temp_exists", "detail": f"恢复前存在 {temp}"}
            backup = backup_paths[pair.key]
            _assert_chain(policy.audit_root, backup, f"backup[{pair.key}]")
            info = _copy_file_exclusive(backup, temp, pair.baseline_sha256)
            fsync_dir(target.parent)
            guard(policy, expected, f"pre-restore-replace-{pair.key}", check_source=False)
            require_file_sha(temp, pair.baseline_sha256, "restore-temp")
            require_file_sha(target, expected[pair.key], "target-pre-restore")
            replace_target_file(temp, target)
            fsync_dir(target.parent)
            expected[pair.key] = pair.baseline_sha256
            guard(policy, expected, f"post-restore-{pair.key}", check_source=False)
            restored.append(pair.key)
            if writer is not None:
                _pair_row(writer, pair.key)["target_final_sha256"] = pair.baseline_sha256
        return {"ok": True, "restored": restored, "details": info}
    except UpdateRefused as exc:
        return {"ok": False, "busy": exc.busy, "restored": restored, "code": exc.code, "detail": exc.detail}


def recover_after_failure(policy: Policy, writer: ReceiptWriter, failure: UpdateRefused) -> Dict[str, Any]:
    """失败后尽量成对回滚；一旦有他人写入/进程启动/异常，立刻停写并如实记录。"""
    restored: List[str] = []
    detail = failure.detail
    try:
        probe = collect_processes(policy)
        if not probe["available"] or probe["busy"]:
            status, reason = "failed_needs_exit", failure.code
            detail = "正式进程存在或进程路径不可判定；未写入回滚。" + detail
        else:
            states = verify_targets(policy)
            foreign = [p.key for p in policy.pairs
                       if states[p.key]["sha256"] not in (p.baseline_sha256, p.new_sha256)]
            if foreign:
                status, reason = "failed_partial", "foreign_target_write"
                detail = f"检测到他人写入 {foreign}；拒绝写任何回滚。" + detail
            else:
                to_restore = [p for p in policy.pairs if states[p.key]["sha256"] == p.new_sha256]
                if not to_restore:
                    status = "busy" if failure.busy else "failed_no_changes"
                    reason = failure.code
                else:
                    backup_paths = {p.key: writer.dir / "originals" / p.filename for p in policy.pairs}
                    result = _restore_pairs(policy, backup_paths, to_restore, states, writer)
                    restored = result["restored"]
                    if result["ok"]:
                        status, reason, detail = "failed_rolled_back", failure.code, "已回滚本工具改动。" + detail
                    elif result.get("busy"):
                        status, reason = "failed_needs_exit", "process_busy_during_rollback"
                        detail = result.get("detail", detail)
                    elif restored:
                        status, reason = "failed_partial", result.get("code", "restore_failed")
                        detail = result.get("detail", detail)
                    else:
                        status, reason = "failed_manual", result.get("code", "restore_failed")
                        detail = result.get("detail", detail)
    except Exception as exc:
        status, reason = "failed_manual", "recovery_exception"
        detail = f"{type(exc).__name__}: {exc}; 原始失败: {failure.code}: {failure.detail}"

    writer.doc["status"] = status
    writer.doc["reason"] = reason
    writer.doc["failure"] = {"code": failure.code, "detail": failure.detail}
    for label, stage_status, stage_detail, extra in (
        ("failure", "failed", failure.detail, {"code": failure.code}),
        ("recovery", "ok" if status == "failed_rolled_back" else "failed", detail, {"restored": restored, "processes": probe if "probe" in locals() else None}),
        ("result", "ok" if status == "failed_rolled_back" else "failed", detail, {"status": status, "reason": reason}),
    ):
        try:
            writer.stage(label, status=stage_status, detail=stage_detail, extra=extra)
        except Exception:
            pass
    return {"status": status, "ok": False, "reason": reason, "detail": detail,
            "restored": restored, "receipt_dir": str(writer.dir)}


def _expect(condition: bool, code: str, detail: str) -> None:
    if not condition:
        raise UpdateRefused(code, detail)


def validate_rollback_receipt(policy: Policy, token: str, receipt_dir: Path, doc: Any) -> Dict[str, Path]:
    """只接受本工具生成、二文件都记录为已写入、备份 SHA 仍匹配的 receipt。"""
    _expect(isinstance(doc, dict), "rollback_receipt_invalid", "receipt 不是 JSON 对象")
    _expect(doc.get("schema") == RECEIPT_SCHEMA, "rollback_receipt_invalid", f"schema={doc.get('schema')!r}")
    _expect(doc.get("tool") == TOOL_NAME, "rollback_receipt_invalid", "tool 不匹配")
    _expect(doc.get("token") == token, "rollback_receipt_invalid", "token 不匹配")
    _expect(_same_path(doc.get("formal_root"), policy.formal_root), "rollback_receipt_invalid", "formal_root 不匹配")
    _expect(_same_path(doc.get("source_dir"), policy.source_dir), "rollback_receipt_invalid", "source_dir 不匹配")
    admission = doc.get("admission")
    _expect(isinstance(admission, dict) and admission.get("sha256") == policy.admission_sha256,
            "rollback_receipt_invalid", "admission SHA 不匹配")
    rows = doc.get("pairs")
    _expect(isinstance(rows, list) and len(rows) == len(policy.pairs), "rollback_receipt_invalid", "pairs 数量不符")
    by_key = {row.get("key"): row for row in rows if isinstance(row, dict)}
    _expect(set(by_key) == {pair.key for pair in policy.pairs}, "rollback_receipt_invalid", "pairs key 不符")
    backup_paths: Dict[str, Path] = {}
    for pair in policy.pairs:
        row = by_key[pair.key]
        _expect(row.get("relpath") == pair.relpath, "rollback_receipt_invalid", f"{pair.key} relpath 不符")
        _expect(row.get("baseline_sha256") == pair.baseline_sha256, "rollback_receipt_invalid", f"{pair.key} baseline 不符")
        _expect(row.get("new_sha256") == pair.new_sha256, "rollback_receipt_invalid", f"{pair.key} new SHA 不符")
        _expect(row.get("target_before_sha256") == pair.baseline_sha256, "rollback_receipt_invalid", f"{pair.key} before 不符")
        _expect(row.get("target_after_sha256") == pair.new_sha256, "rollback_receipt_invalid", f"{pair.key} 未记录完整写入")
        _expect(row.get("backup") == f"originals/{pair.filename}", "rollback_receipt_invalid", f"{pair.key} backup 路径不符")
        backup = receipt_dir / "originals" / pair.filename
        _assert_chain(receipt_dir, backup, f"rollback-backup[{pair.key}]")
        info = sha256_file(backup)
        _expect(info["sha256"] == pair.baseline_sha256, "rollback_backup_mismatch", f"{pair.key} backup SHA 不符")
        _expect(row.get("backup_sha256") == pair.baseline_sha256, "rollback_receipt_invalid", f"{pair.key} backup_sha256 不符")
        backup_paths[pair.key] = backup
    return backup_paths


def rollback(policy: Policy, token: str) -> Dict[str, Any]:
    """--rollback：相同 guard；只恢复 receipt 验证过的二文件 baseline。"""
    out = base_result("rollback", policy)
    receipt_dir: Optional[Path] = None
    validated = False
    try:
        _expect(bool(TOKEN_RE.match(str(token or ""))), "token_invalid", f"token={token!r}")
        receipt_dir = policy.audit_root / f"local-update-{token}"
        _assert_chain(policy.workspace, policy.audit_root, "audit_root")
        _assert_chain(policy.audit_root, receipt_dir, "receipt_dir")
        receipt_path = receipt_dir / "receipt.json"
        _assert_chain(receipt_dir, receipt_path, "receipt")
        doc = _load_json(receipt_path)
        backup_paths = validate_rollback_receipt(policy, token, receipt_dir, doc)
        validated = True
        verify_readonly_pins(policy)
        states = verify_targets(policy)
        stage = classify_pair(policy, states)
        out.update({"pairs": pairs_view(policy, states), "pair_stage": stage})
        if stage == "baseline_pair":
            out.update({"status": "rollback_already_baseline", "ok": True, "reason": None,
                        "detail": "两个文件已是 baseline"})
            return out
        if stage != "new_pair":
            raise UpdateRefused("target_state", f"pair_stage={stage}；当前文件不是本工具新 pair，拒绝回滚")
        require_no_stale_temps(policy)
        require_idle(policy)
        result = _restore_pairs(policy, backup_paths, policy.pairs, states)
        final_states = verify_targets(policy)
        out["pairs"] = pairs_view(policy, final_states)
        out["restored"] = result["restored"]
        if result["ok"]:
            out.update({"status": "rollback_complete", "ok": True, "reason": None, "detail": "已恢复 receipt 对应 baseline"})
        elif result.get("busy"):
            out.update({"status": "rollback_busy", "ok": False, "reason": "process_busy_during_rollback", "detail": result.get("detail")})
        elif result["restored"]:
            out.update({"status": "rollback_partial", "ok": False, "reason": result.get("code"), "detail": result.get("detail")})
        else:
            out.update({"status": "rollback_needs_manual", "ok": False, "reason": result.get("code"), "detail": result.get("detail")})
    except UpdateRefused as exc:
        out.update({"status": "rollback_busy" if exc.busy else "rollback_refused", "ok": False,
                    "reason": exc.code, "detail": exc.detail})
    except Exception as exc:
        out.update({"status": "error", "ok": False, "reason": "unexpected_exception",
                    "detail": f"{type(exc).__name__}: {exc}", "traceback": traceback.format_exc()})
    finally:
        if validated and receipt_dir is not None and receipt_dir.exists():
            try:
                stamp = _dt.datetime.now(_dt.timezone.utc).strftime("%Y%m%dT%H%M%SZ")
                record = receipt_dir / f"rollback-{stamp}.json"
                counter = 1
                while os.path.lexists(str(record)):
                    counter += 1
                    record = receipt_dir / f"rollback-{stamp}-{counter}.json"
                _assert_chain(receipt_dir, record, "rollback_record", allow_missing_leaf=True)
                _write_json_exclusive(record, {
                    "schema": ROLLBACK_SCHEMA,
                    "tool": TOOL_NAME,
                    "version": TOOL_VERSION,
                    "token": token,
                    "created_utc": utc_now(),
                    "status": out.get("status"),
                    "reason": out.get("reason"),
                    "detail": out.get("detail"),
                    "restored": out.get("restored"),
                    "pairs": out.get("pairs"),
                    "processes": collect_processes(policy),
                })
                fsync_dir(receipt_dir)
                out["rollback_receipt"] = str(record)
            except Exception as exc:
                out["rollback_receipt_error"] = f"{type(exc).__name__}: {exc}"
    return out


# ---------------------------------------------------------------------------
# CLI（不接受 root/source 参数）
# ---------------------------------------------------------------------------
def _setup_stdio() -> None:
    for stream in (sys.stdout, sys.stderr):
        try:
            stream.reconfigure(encoding="utf-8", errors="replace")
        except (AttributeError, ValueError):
            pass


def _emit(obj: Any) -> None:
    sys.stdout.write(json.dumps(obj, ensure_ascii=False, indent=2) + "\n")
    sys.stdout.flush()


def main(argv: Optional[Sequence[str]] = None) -> int:
    _setup_stdio()
    parser = argparse.ArgumentParser(
        prog="apply.py",
        description="QQ堂本地普通 V2 二文件配对更新（默认 plan；root/source 固定不可传）",
    )
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--plan", action="store_true", help="只读检查（默认）")
    group.add_argument("--execute", action="store_true", help="备份 originals 后执行二文件配对更新")
    group.add_argument("--rollback", metavar="TOKEN", help="只回滚本工具 receipt 对应且当前仍为新 pair 的文件")
    parser.add_argument("--version", action="version", version=f"{TOOL_NAME} {TOOL_VERSION}")
    args = parser.parse_args(argv)
    policy = PRODUCTION_POLICY
    if args.rollback:
        result = rollback(policy, args.rollback)
    elif args.execute:
        result = execute(policy)
    else:
        result = plan(policy)
    _emit(result)
    return 0 if result.get("ok") else 1


if __name__ == "__main__":
    raise SystemExit(main())




#!/usr/bin/env python3
"""Verify the weekly-background Python 2.3 table patch end to end.

The staging tree never writes to the installed client: only the four registry
files and three config files are copied, the large read-only resource trees are
linked. Steps:

1. reviewed module --check detects missing items or still-listed weekly offers;
2. the real build entry patches the staged client, then --check passes;
3. a second patch run is byte-idempotent;
4. the server's real item/commodity loader plus DIMG validation accepts it;
5. the original embedded Python 2.3 interpreter executes the patched bytecode.
"""

from __future__ import annotations

import argparse
import datetime
import hashlib
import importlib.util
import json
import os
from pathlib import Path
import shutil
import struct
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
COPY_FILES = (
    "object/itemCFG.py", "object/itemCFG.pyc",
    "object/commodityCFG.py", "object/commodityCFG.pyc",
    "config/PetCfg.ini", "config/propdescrip.xml", "config/DealProp2.xml",
)
LINK_DIRS = ("res", "object/bg")


def digest(path: Path) -> str:
    return hashlib.sha256(path.read_bytes()).hexdigest()


def literal23(value):
    if isinstance(value, bytes):
        return repr(value)[1:]
    if isinstance(value, str):
        return literal23(value.encode("gbk"))
    if isinstance(value, tuple):
        return "(" + ",".join(literal23(field) for field in value) + (",)" if value else ")")
    if isinstance(value, dict):
        return "{" + ",".join(literal23(key) + ":" + literal23(row) for key, row in value.items()) + "}"
    return repr(value)


def load_registry_helper():
    spec = importlib.util.spec_from_file_location("registry", ROOT / "scripts/patch-python23-item-registry.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    module.configure_xdis(ROOT / "build-assets/pytools")
    return module


def load_plan_module():
    spec = importlib.util.spec_from_file_location("weekly_background_registry", ROOT / "scripts/weekly_background_registry.py")
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    return module


def stage_client(source: Path, stage: Path) -> None:
    if stage.exists():
        raise RuntimeError(f"staging directory already exists: {stage}")
    for name in COPY_FILES:
        target = stage / name
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(source / name, target)
    for name in LINK_DIRS:
        target = stage / name
        target.parent.mkdir(parents=True, exist_ok=True)
        completed = subprocess.run(["cmd", "/c", "mklink", "/J", str(target), str(source / name)],
                                   capture_output=True)
        if completed.returncode != 0:
            output = (completed.stdout + completed.stderr).decode(errors="replace")
            raise RuntimeError(f"junction {name}: {output}")


def run(command, log_dir: Path, name: str, expected: int = 0, env=None):
    started = datetime.datetime.now(datetime.timezone.utc).isoformat()
    completed = subprocess.run([str(part) for part in command], cwd=ROOT, capture_output=True, env=env)
    finished = datetime.datetime.now(datetime.timezone.utc).isoformat()
    (log_dir / (name + ".log")).write_bytes(completed.stdout + completed.stderr)
    record = {"arguments": [str(part) for part in command], "cwd": str(ROOT),
              "started_utc": started, "finished_utc": finished,
              "exit_code": completed.returncode, "expected_exit_code": expected,
              "log": name + ".log"}
    if completed.returncode != expected:
        raise RuntimeError(f"{name}: exit {completed.returncode}, expected {expected}; see {log_dir / (name + '.log')}")
    return record


def native_execution(plan, stage: Path, python_dll: Path, output: Path):
    """Execute both patched Python 2.3 modules in the original interpreter."""
    item_pyc = stage / "object/itemCFG.pyc"
    commodity_pyc = stage / "object/commodityCFG.pyc"
    script = ["import marshal", ""]
    for target, variable in ((item_pyc, "n_item"), (commodity_pyc, "n_commodity")):
        script.append("f=open(%s,'rb');f.read(8);c=marshal.load(f);f.close();%s={};exec c in %s" %
                      (literal23(str(target)), variable, variable))
    script.append("assert n_item['version']==n_commodity['version']")
    for item in plan["items"]:
        item_id = int(item["item_id"])
        item_row = ("bg", int(item["resource_id"]), item["name"], item["description"], "", 0)
        script.append("assert n_item['itemList'][%d]==%s" % (item_id, literal23(item_row)))
        script.append("assert n_item['itemList'][%d][:2]==%s" %
                      (int(item["source_item_id"]), literal23(("bg", int(item["resource_id"])))))
    script.append("_weekly=[k for k, v in n_item['itemList'].items() if k in (32810, 32811)]")
    script.append("_weekly.sort()")
    script.append("assert _weekly==[32810, 32811]")
    # 1.4: the itemCFG definitions stay but the shop rows must be gone, while
    # the original bg7/bg9 backgrounds keep their own commodity entries.
    script.append("_offers=[k for k in (990, 991, 32810, 32811) if k in n_commodity['commodityList']]")
    script.append("assert _offers==[]")
    for item in plan["items"]:
        source_item, resource = int(item["source_item_id"]), int(item["resource_id"])
        script.append("assert n_item['itemList'][%d][:2]==%s" % (source_item, literal23(("bg", resource))))
        script.append("assert n_commodity['commodityList'][%d][:2]==%s" % (source_item, literal23(("bg", resource))))
    script.append("print 'PASS: weekly backgrounds executed in native Python 2.3 with their shop rows retired'")
    path = output / "execute-weekly-backgrounds-python23.py"
    path.write_bytes(("\n".join(script) + "\n").encode("ascii"))
    powershell = Path(os.environ["WINDIR"]) / "SysWOW64/WindowsPowerShell/v1.0/powershell.exe"
    return run([powershell, "-NoProfile", "-ExecutionPolicy", "Bypass", "-File", ROOT / "scripts/run-python23.ps1",
                "-PythonDll", python_dll, "-ScriptFile", path], output, "native-python23")


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--source-client", type=Path, required=True, help="read-only installed client with real background art")
    parser.add_argument("--output", type=Path, required=True, help="new evidence directory (contains the staged client)")
    parser.add_argument("--python-dll", type=Path)
    args = parser.parse_args()
    source, output = args.source_client.resolve(), args.output.resolve()
    python_dll = (args.python_dll or source / "python23.dll").resolve()
    if output.exists():
        raise RuntimeError(f"output already exists: {output}")
    output.mkdir(parents=True)
    stage = output / "client"
    stage_client(source, stage)
    registry = load_registry_helper()
    weekly = load_plan_module()
    plan = weekly.load_plan()

    commands = []
    hashes = {name: digest(stage / name) for name in COPY_FILES}
    art = weekly.verify_artwork(stage, plan)

    migration_detected = False
    try:
        weekly.sync(registry, stage, check=True)
    except RuntimeError as error:
        if "missing reviewed" not in str(error) and "reviewed commodityList is stale" not in str(error):
            raise
        migration_detected = True
        (output / "precheck-stale.log").write_text(str(error) + "\n", encoding="utf-8")
    if not migration_detected:
        raise RuntimeError("the source fixture must contain missing weekly items or still-listed rental offers")

    entry = [sys.executable, ROOT / "scripts/patch-python23-item-registry.py",
             "--client-root", stage, "--xdis-root", ROOT / "build-assets/pytools"]
    commands.append(run(entry, output, "full-entry-patch"))
    patched_hashes = {name: digest(stage / name) for name in COPY_FILES}
    commands.append(run(entry + ["--check"], output, "full-entry-check"))
    commands.append(run(entry, output, "full-entry-patch-second"))
    if {name: digest(stage / name) for name in COPY_FILES} != patched_hashes:
        raise RuntimeError("second build-entry run was not byte-idempotent")
    if weekly.sync(registry, stage, check=False):
        raise RuntimeError("reviewed module still reports work after the full build entry")
    if weekly.sync(registry, stage, check=True):
        raise RuntimeError("reviewed module --check reports stale rows")

    go = Path(r"C:\Program Files\Go\bin\go.exe")
    environment = dict(os.environ, QQT_WEEKLY_BG_CLIENT_ROOT=str(stage))
    commands.append(run([go, "test", "./internal/game/shopcatalog", "-run", "PatchedInstalledClient", "-count=1", "-v"],
                        output, "go-installed-registry", env=environment))
    commands.append(native_execution(plan, stage, python_dll, output))

    verification = {
        "passed": True,
        "source_client": str(source),
        "output_sha256": patched_hashes,
        "pre_patch_migration_detected": migration_detected,
        "build_entry_idempotent": True,
        "reviewed_module_check": True,
        "server_registry_and_dimg": True,
        "native_python23": True,
        "artwork": art,
        "commands": commands,
    }
    (output / "verification.json").write_text(json.dumps(verification, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print(json.dumps({"passed": True, "output": str(output), "native_python23": True,
                      "artwork": art, "output_sha256": patched_hashes}, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())

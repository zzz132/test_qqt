"""Prepare a small monitoring layer for the verified 152 client.

This reads the frozen public client; it never installs, starts or copies a
complete client. Keep the original executable/modules and all code objects.
"""
import argparse
import hashlib
import json
from pathlib import Path
import re
import struct
import subprocess
import sys

sys.dont_write_bytecode = True
REPO = Path(__file__).resolve().parents[1]
sys.path.insert(0, str(REPO / "build-assets/pytools"))
from xdis.load import load_module

BASE_UI = "ce192d064b2ab3a2d13405ae55104062025ece80eb79be389e3c2670cfe2e86f"
BASE_MANIFEST = "be4299eaddd35b8024c34376e731b6a3027030120783808aa72f4ddb3ae80e36"
BASE_SOURCE = "8cb08c8c7c4b903f6879b92ff3d9a28a523ef7d8"
CLOCK_SOURCE = "3a9b93c934c97a84c0339383b3e125ec0a24e1f6"
UI_PATH = "runtime/client-patched/res/uiRes/uiMain.pyc"


def sha(raw):
    return hashlib.sha256(raw).hexdigest()


def ascii_source(raw):
    text = raw.decode("utf-8-sig").replace("\r\n", "\n").replace("coding: utf-8", "coding: ascii")
    return "".join(chr(value) if value < 128 else "\\x%02x" % value
                   for value in text.encode("gbk")).encode("ascii").rstrip()


def payload(path):
    code = load_module(str(path))[3]
    values = []
    for item in code.co_consts:
        if isinstance(item, str):
            item = item.encode("latin1")
        if isinstance(item, bytes) and b"QQT_FEATURE_UI_V1" in item:
            values.append(item)
    if len(values) != 1:
        raise ValueError("Expected one feature payload, not a whole-module rebuild")
    return values[0]


def prepare(base, output, observer, revision):
    base = base.resolve(strict=True)
    output = output.resolve()
    if output == base or output.is_relative_to(base) or base.is_relative_to(output):
        raise ValueError("Monitoring output must be separate from the input client")
    if output.exists():
        raise FileExistsError("Use a fresh candidate directory: "+str(output))
    if not observer.is_file() or not (0 < observer.stat().st_size <= 16*1024*1024):
        raise FileNotFoundError("Provide the reviewed bounded observer executable")
    script_bytes = (REPO / "scripts/client-long-session.ps1").read_bytes()
    assert script_bytes.startswith(b"\xef\xbb\xbf"), "Windows PowerShell 5 requires UTF-8 BOM"
    manifest_raw = (base / "release-manifest.json").read_bytes()
    assert sha(manifest_raw) == BASE_MANIFEST, "Wrong/mixed base manifest; do not endorse unknown modules"
    network = json.loads((base / "configs/network.json").read_text(encoding="utf-8-sig"))
    assert network.get("mode") == "remote-host"
    assert network.get("server_ip") == network.get("client_server_ip") == "152.136.174.65"
    original_path = base / UI_PATH
    before = original_path.read_bytes()
    assert sha(before) == BASE_UI, "Wrong/mixed client; do not overwrite a different composition"
    original = payload(original_path)
    old_team = subprocess.check_output(["git", "-C", str(REPO), "show",
                                       BASE_SOURCE+":scripts/feature-ui/team_steps_fragment.py"])
    new_team = subprocess.check_output(["git", "-C", str(REPO), "show",
                                       CLOCK_SOURCE+":scripts/feature-ui/team_steps_fragment.py"])
    old_ascii, new_ascii = ascii_source(old_team), ascii_source(new_team)
    assert original.count(old_ascii) == 1 and b"qqtTeamStepsClock" not in old_ascii
    assert b"import time as qqtTeamStepsClock" in new_ascii
    fragment_path = REPO / "scripts/feature-ui/long_session_monitor_fragment.py"
    fragment = ascii_source(fragment_path.read_bytes())
    assert b"QQT_LONG_SESSION_MONITOR" in fragment
    changed = original.replace(old_ascii, new_ascii, 1) + b"\n\n" + fragment + b"\n"
    old_field = b"s" + struct.pack("<i", len(original)) + original
    new_field = b"s" + struct.pack("<i", len(changed)) + changed
    assert before.count(old_field) == 1
    after = before.replace(old_field, new_field, 1)
    assert after.replace(new_field, old_field, 1) == before
    offset = before.index(old_field)
    assert before[:offset] == after[:offset]
    assert before[offset+len(old_field):] == after[offset+len(new_field):]
    manifest = json.loads(manifest_raw.decode("utf-8-sig"))
    entries = [entry for entry in manifest["files"] if entry["path"] == UI_PATH]
    assert len(entries) == 1 and entries[0]["sha256"] == BASE_UI and entries[0]["size"] == len(before)
    entries[0].update(size=len(after), sha256=sha(after))
    manifest["long_session_diagnostic_layer"] = {
        "schema": 1, "monitor_source_revision": revision,
        "base_ui_sha256": BASE_UI, "clock_fix_source_revision": CLOCK_SOURCE,
        "monitor_fragment_sha256": sha(fragment_path.read_bytes()),
        "default_enabled": False, "changed_runtime_files": [UI_PATH],
        "original_native_modules_unchanged": True,
        "frame_metric": "UI callback cadence, not GPU Present or network latency",
    }
    patched_manifest = (json.dumps(manifest, ensure_ascii=False, indent=2)+"\n").encode("utf-8")
    protected = []
    for entry in json.loads(manifest_raw.decode("utf-8-sig"))["files"]:
        relative = entry["path"]
        if Path(relative).suffix.lower() in (".exe", ".dll", ".pyd") or relative == "configs/network.json":
            path = base / relative
            actual = sha(path.read_bytes())
            assert actual == entry["sha256"], relative
            protected.append({"path": relative, "sha256": actual})
    assert 40 <= len(protected) <= 128
    # Only start producing files after all external inputs and scope gates pass.
    # The package manifest is written last; a partial directory is never ready.
    output.mkdir(parents=True, exist_ok=False)
    for name, data in (("uiMain.monitor.pyc", after), ("release-manifest.monitor.json", patched_manifest)):
        path = output / name
        path.write_bytes(data)
    assert payload(output / "uiMain.monitor.pyc") == changed
    files = {"uiMain.monitor.pyc": after, "release-manifest.monitor.json": patched_manifest,
             "client-long-session.ps1": script_bytes, "qqt-client-monitor.exe": observer.read_bytes()}
    for name, data in files.items():
        (output / name).write_bytes(data)
    package = {"schema_version": 1, "server_ip": "152.136.174.65", "compatibility": 6,
               "monitor_source_revision": revision, "base_source": BASE_SOURCE,
               "base_ui_sha256": BASE_UI, "base_manifest_sha256": sha(manifest_raw),
               "patched_ui_sha256": sha(after), "patched_manifest_sha256": sha(patched_manifest),
               "protected_files": protected,
               "bundle_files": [{"path": name, "sha256": sha(data), "bytes": len(data)} for name,data in files.items()]}
    (output / "monitor-package.json").write_text(json.dumps(package, ensure_ascii=False, indent=2)+"\n", encoding="utf-8")
    result = {"status": "MONITORING_LAYER_CANDIDATE_PREPARED_NOT_INSTALLED", "base_client": str(base),
              "output": str(output), "before_sha256": BASE_UI, "after_sha256": sha(after),
              "changed_runtime_files": [UI_PATH], "root_payload_only_replaced": True,
              "reverse_exactly_restores_original": True, "other_serialized_content_unchanged": True,
              "all_native_components_unchanged": True, "protected_files": len(protected),
              "monitor_fragment_sha256": sha(fragment_path.read_bytes()),
              "monitor_source_revision": revision,
              "files": package["bundle_files"], "base_client_modified": False,
              "game_started_or_server_deployed": False}
    (output / "preparation-receipt.json").write_text(json.dumps(result, ensure_ascii=False, indent=2)+"\n", encoding="utf-8")
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base-client", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    parser.add_argument("--observer", type=Path, required=True)
    parser.add_argument("--monitor-source-revision", default="UNPUBLISHED")
    args = parser.parse_args()
    if args.monitor_source_revision != "UNPUBLISHED" and not re.fullmatch("[0-9a-f]{40}", args.monitor_source_revision):
        parser.error("Source revision must be a full published SHA or UNPUBLISHED for candidate verification")
    result = prepare(args.base_client, args.output, args.observer, args.monitor_source_revision)
    print(json.dumps({key: result[key] for key in ("status","before_sha256","after_sha256","protected_files",
                                                   "monitor_source_revision","base_client_modified")}, ensure_ascii=True))


if __name__ == "__main__":
    main()

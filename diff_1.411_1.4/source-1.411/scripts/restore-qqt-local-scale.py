"""Precisely undo the mistaken QQTang-Local clear-scale installation.

Known file hashes and resolved path boundaries are mandatory. Removed additions
are MOVED to a recovery directory, not deleted. Other package changes survive.
"""
from pathlib import Path
import hashlib
import json
import shutil
from datetime import datetime, timezone

root = Path(r"E:\用户数据\森\Downloads\QQTang-Local").resolve()
original = Path(r"E:\qqt-tmp\before-clear-scale-20260917-v1").resolve()
recovery = Path(r"E:\qqt-tmp\undo-mistaken-local-scale-20260917").resolve()
exe = root / "runtime/client-patched/Client.exe"
meta = exe.with_name("Client.tp-free.json")
manifest = root / "release-manifest.json"
digest = lambda p: hashlib.sha256(p.read_bytes()).hexdigest()
assert digest(exe) == "86ca1264bd1d0cbc446162e9c3c8648d8be12b82bbde7de627df66958f898b3c", "Client has changed; stop"
assert digest(original / "0-Client.exe") == "524ca4287586cbdc910668f5aec9de91d36d239131edbf45e58b475000fe1b3d", "Original hash mismatch"
assert digest(exe.with_name("d3d8.dll")) == "8c96eb0cfa8fc5b87a95c69f00d97ee37779f0fde2c0dc39f7044e495950f11a", "Unexpected scale DLL"
additions = [
    "runtime/client-patched/d3d8.dll", "runtime/patches/client-clear-scale.json",
    "runtime/licenses/qqt-scale/COPYING.LIB", "runtime/licenses/qqt-scale/COPYING.MinGW-w64-runtime.txt",
    "runtime/licenses/qqt-scale/LLVM-LICENSE.TXT", "窗口清晰缩放与鼠标修复说明.md",
    "runtime/client-patched/qqt-scale.log",
]
paths = [(root / relative).resolve() for relative in additions]
for path in [exe, meta, manifest] + paths:
    assert path.is_relative_to(root) and path != root, f"Unsafe target: {path}"
assert not recovery.exists(), "Recovery directory exists; inspect before retry"
recovery.mkdir(parents=True)
for path in [exe, meta, manifest]:
    saved = recovery / "before" / path.relative_to(root)
    saved.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(path, saved)
shutil.copy2(original / "0-Client.exe", exe)
shutil.copy2(original / "1-Client.tp-free.json", meta)
for path in paths:
    if path.exists():
        saved = recovery / "removed" / path.relative_to(root)
        saved.parent.mkdir(parents=True, exist_ok=True)
        shutil.move(str(path), str(saved))
package = json.loads(manifest.read_text(encoding="utf-8-sig"))
entries = {e["path"]: e for e in package["files"] if e["path"] not in additions}
for path in [exe, meta]:
    name = path.relative_to(root).as_posix()
    entries[name] = {"path": name, "size": path.stat().st_size, "sha256": digest(path)}
package["files"] = [entries[k] for k in sorted(entries)]
package["generated_utc"] = datetime.now(timezone.utc).isoformat()
manifest.write_text(json.dumps(package, ensure_ascii=False, indent=2)+"\n", encoding="utf-8")
assert json.loads(meta.read_text())["sha256"].lower() == digest(exe)
print(json.dumps({"restored_client_sha256": digest(exe), "recovery": str(recovery), "moved_additions": additions}, ensure_ascii=False, indent=2))

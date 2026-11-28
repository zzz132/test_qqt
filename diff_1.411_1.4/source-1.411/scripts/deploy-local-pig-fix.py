"""Deploy a verified Windows build without touching configuration or player data."""
from pathlib import Path
import hashlib
import json
import shutil
from datetime import datetime, timezone

root = Path(r"E:\用户数据\森\Downloads\QQTang-Local").resolve()
repo = Path(__file__).resolve().parents[1]
backup = Path(r"E:\qqt-tmp\before-local-pig-deploy-20260917")
source = repo / "build/pig-fix/qqt-server-local.exe"
target = root / "runtime/bin/qqt-server-local.exe"
manifest = root / "release-manifest.json"
note_name = "QQTang-Local恢复与小猪修复-20260917.md"
digest = lambda p: hashlib.sha256(p.read_bytes()).hexdigest()
assert digest(source) == "e154daf63cceb573e255b1d7f861dfd95252b78a7846d257b71c80b79d961ecf"
assert digest(target) == "ea6c14801a7df83949b901875ca7295cfaa2fea6047cb77ec699ab9f5e98c2a4"
assert digest(root / "runtime/client-patched/Client.exe") == "524ca4287586cbdc910668f5aec9de91d36d239131edbf45e58b475000fe1b3d"
assert not backup.exists()
assert not (root / note_name).exists()
backup.mkdir(parents=True)
for path in [target, manifest]:
    saved = backup / path.relative_to(root)
    saved.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(path, saved)
shutil.copy2(source, target)
shutil.copy2(repo / "docs" / note_name, root / note_name)
package = json.loads(manifest.read_text(encoding="utf-8-sig"))
entries = {e["path"]: e for e in package["files"]}
for path in [target, root / note_name]:
    name = path.relative_to(root).as_posix()
    entries[name] = {"path": name, "size": path.stat().st_size, "sha256": digest(path)}
package["files"] = [entries[k] for k in sorted(entries)]
package["generated_utc"] = datetime.now(timezone.utc).isoformat()
manifest.write_text(json.dumps(package, ensure_ascii=False, indent=2)+"\n", encoding="utf-8")
assert digest(source) == digest(target)
print("Verified deployed Windows server:", digest(target))
print("Backup:", backup)

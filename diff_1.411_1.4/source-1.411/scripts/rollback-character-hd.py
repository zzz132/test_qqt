#!/usr/bin/env python3
"""Withdraw the full character/monster xBRZ 4x HD set from one client stage.

The withdrawn release replaced nothing in the original art.  It only added
one merged QQTHDIM1 index and its pixel blobs, so the rollback is:

  1. put the retained baseline index back as res/qqt-hd/index.bin, and
  2. unlink exactly the pixel blobs that the withdrawn index references and
     the baseline index does not.

plan (default)  read-only.  Parse both indexes, validate every referenced blob
                (magic, geometry, size, SHA256), derive the added file set from
                both index references and the baseline directory listing, then
                print one structured receipt.  Nothing in the client changes.
apply           repeat every check, re-stat the added files, back up the
                current index into the receipt directory, atomically replace
                the index, then unlink exactly the derived files one by one.

Safety properties:
  * the baseline directory listing is authoritative for retained files; files
    that are not referenced by the baseline index (2 historical blobs in the
    current baseline) are preserved as well;
  * every path is checked against reparse points/symlinks and must stay inside
    the client root; pixels/ itself is never removed recursively;
  * a client already carrying the baseline index is a clean no-op;
  * no C++/Go module, game process, installer or server is touched.

Exit codes: 0 plan/apply/no-op success, 1 check failure, 4 partial apply.
"""

import argparse
import hashlib
import json
import os
import re
import stat
import struct
import sys
import time
import uuid
from pathlib import Path

INDEX_MAGIC = b"QQTHDIM1"
BLOB_MAGIC = b"QTHDPIX1"
INDEX_HEADER_BYTES = 12
INDEX_RECORD_BYTES = 80
BLOB_HEADER_BYTES = 16
MAX_INDEX_RECORDS = 65536          # native adapter capacity, informational
MAX_GEOMETRY = 8192
MAX_BLOB_BYTES = 64 * 1024 * 1024  # adapter budget includes the 16-byte header
PIXEL_NAME = re.compile(r"^[0-9a-f]{64}\.bin$")
REPARSE_POINT = getattr(stat, "FILE_ATTRIBUTE_REPARSE_POINT", 0x400)
MODEL_RECEIPT = "command-code / deepseek/deepseek-v4.1-flash / thinking=max"
CHUNK = 4 * 1024 * 1024


class CheckError(Exception):
    pass


def fail(message):
    raise CheckError(message)


def eprint(message):
    data = (message + "\n").encode(sys.stderr.encoding or "utf-8", "backslashreplace")
    sys.stderr.buffer.write(data)
    sys.stderr.buffer.flush()


def sha256_file(path):
    digest = hashlib.sha256()
    total = 0
    with open(path, "rb") as stream:
        while True:
            chunk = stream.read(CHUNK)
            if not chunk:
                break
            digest.update(chunk)
            total += len(chunk)
    return digest.hexdigest(), total


def is_reparse(st):
    return bool(getattr(st, "st_file_attributes", 0) & REPARSE_POINT) or stat.S_ISLNK(st.st_mode)


def resolve_root(path, label):
    root = Path(path).expanduser()
    try:
        st = os.lstat(root)
    except OSError as error:
        fail("%s is not accessible: %s (%s)" % (label, root, error))
    if is_reparse(st):
        fail("%s is a reparse point or symlink, refusing to use it: %s" % (label, root))
    if not stat.S_ISDIR(st.st_mode):
        fail("%s is not a directory: %s" % (label, root))
    return root, Path(os.path.realpath(root))


def safe_subdir(root_real, root, rel, label):
    current = root
    for part in rel.split("/"):
        current = current / part
        try:
            st = os.lstat(current)
        except OSError as error:
            fail("%s is missing: %s (%s)" % (label, current, error))
        if is_reparse(st):
            fail("%s is a reparse point or symlink, refusing to use it: %s"
                 % (label, current))
        if not stat.S_ISDIR(st.st_mode):
            fail("%s is not a directory: %s" % (label, current))
    resolved = Path(os.path.realpath(current))
    try:
        inside = os.path.normcase(os.path.commonpath([str(root_real), str(resolved)])) == \
                 os.path.normcase(str(root_real))
    except ValueError:
        inside = False
    if not inside:
        fail("%s resolves outside the client root: %s" % (label, current))
    return current


def load_index(path, label):
    try:
        st = os.lstat(path)
    except OSError as error:
        fail("%s index is missing: %s (%s)" % (label, path, error))
    if is_reparse(st) or not stat.S_ISREG(st.st_mode):
        fail("%s index is not a regular file: %s" % (label, path))
    data = path.read_bytes()
    if len(data) < INDEX_HEADER_BYTES or data[:8] != INDEX_MAGIC:
        fail("%s index is not QQTHDIM1: %s" % (label, path))
    count = struct.unpack_from("<I", data, 8)[0]
    if not 1 <= count <= MAX_INDEX_RECORDS:
        fail("%s index record count %d is outside 1..%d: %s"
             % (label, count, MAX_INDEX_RECORDS, path))
    expected = INDEX_HEADER_BYTES + count * INDEX_RECORD_BYTES
    if len(data) != expected:
        fail("%s index length %d != %d (header + %d records): %s"
             % (label, len(data), expected, count, path))
    records = {}
    blob_dims = {}
    for order in range(count):
        entry = data[INDEX_HEADER_BYTES + order * INDEX_RECORD_BYTES:
                     INDEX_HEADER_BYTES + (order + 1) * INDEX_RECORD_BYTES]
        source = entry[:32].hex()
        logical_w, logical_h, width, height = struct.unpack_from("<4I", entry, 32)
        if not logical_w or not logical_h or not width or not height:
            fail("%s index has zero geometry at record %d (%s)" % (label, order, source))
        if max(logical_w, logical_h, width, height) > MAX_GEOMETRY:
            fail("%s index geometry exceeds %d at record %d (%s)"
                 % (label, MAX_GEOMETRY, order, source))
        if source in records:
            fail("%s index has duplicate source key at record %d (%s)"
                 % (label, order, source))
        blob = entry[48:80].hex()
        previous = blob_dims.get(blob)
        if previous is not None and previous != (width, height):
            fail("%s index reuses blob %s with inconsistent geometry" % (label, blob))
        blob_dims[blob] = (width, height)
        records[source] = blob
    return {
        "path": path,
        "bytes": len(data),
        "data": data,
        "sha256": hashlib.sha256(data).hexdigest(),
        "records": count,
        "source_keys": records,
        "blob_dims": blob_dims,
    }


def inspect_blob(path, st, name, expected_dims, label):
    """Validate one pixel blob and return (dev, ino, size, mtime_ns, width, height)."""
    size = st.st_size
    if size < BLOB_HEADER_BYTES:
        fail("%s blob is truncated: %s" % (label, path))
    if size > MAX_BLOB_BYTES:
        fail("%s blob exceeds the %d-byte adapter budget: %s"
             % (label, MAX_BLOB_BYTES, path))
    digest = hashlib.sha256()
    total = 0
    with open(path, "rb") as stream:
        header = stream.read(BLOB_HEADER_BYTES)
        total += len(header)
        if len(header) != BLOB_HEADER_BYTES or header[:8] != BLOB_MAGIC:
            fail("%s blob header is not QTHDPIX1: %s" % (label, path))
        width, height = struct.unpack_from("<2I", header, 8)
        if not width or not height or max(width, height) > MAX_GEOMETRY:
            fail("%s blob geometry %dx%d is outside bounds: %s"
                 % (label, width, height, path))
        expected_size = BLOB_HEADER_BYTES + width * height * 4
        if size != expected_size:
            fail("%s blob size %d != %d for %dx%d: %s"
                 % (label, size, expected_size, width, height, path))
        digest.update(header)
        while True:
            chunk = stream.read(CHUNK)
            if not chunk:
                break
            digest.update(chunk)
            total += len(chunk)
    if total != size:
        fail("%s blob changed while hashing: %s" % (label, path))
    actual = digest.hexdigest()
    if actual != name[:-4]:
        fail("%s blob content hash %s != file name %s" % (label, actual, name))
    if expected_dims is not None and expected_dims != (width, height):
        fail("%s blob is %dx%d but the index declares %dx%d: %s"
             % (label, width, height, expected_dims[0], expected_dims[1], path))
    return (st.st_dev, st.st_ino, size, st.st_mtime_ns, width, height)


def scan_pixel_dir(pixels_dir, blob_dims, label):
    entries = []
    with os.scandir(pixels_dir) as iterator:
        for entry in iterator:
            name = entry.name
            if not PIXEL_NAME.fullmatch(name):
                fail("%s contains an unexpected entry: %s" % (label, entry.path))
            # Windows DirEntry.stat may report st_dev=st_ino=0. The apply
            # preflight uses lstat, so collect the same real file identity
            # here to avoid falsely treating every file as concurrently changed.
            st = os.lstat(entry.path)
            if is_reparse(st):
                fail("%s contains a reparse point or symlink: %s" % (label, entry.path))
            if not stat.S_ISREG(st.st_mode):
                fail("%s contains a non-regular file: %s" % (label, entry.path))
            entries.append((name, st))
    info = {}
    for name, st in entries:
        info[name] = inspect_blob(pixels_dir / name, st, name,
                                  blob_dims.get(name[:-4]), label)
    return info


def module_hashes(client_root):
    core_candidates = [client_root.parent / "bin/qqt-launcher-core.exe",
                       client_root / "bin/qqt-launcher-core.exe"]
    candidates = [("d3d8.dll", client_root / "d3d8.dll")]
    candidates.extend(("bin/qqt-launcher-core.exe", path) for path in core_candidates)
    result = {}
    for label, path in candidates:
        if label in result and result[label] is not None:
            continue
        try:
            st = os.lstat(path)
        except OSError:
            result[label] = None
            continue
        if is_reparse(st) or not stat.S_ISREG(st.st_mode):
            result[label] = None
            continue
        try:
            result[label] = sha256_file(path)[0]
        except OSError:
            result[label] = None
    return result


def build_report(arguments, paths, current, baseline, current_files, baseline_files,
                 new_files, new_infos, extras, mode, status):
    new_bytes = sum(new_infos[name][2] for name in new_files)
    return {
        "tool": "rollback-character-hd",
        "schema": 1,
        "mode": mode,
        "status": status,
        "model_receipt": MODEL_RECEIPT,
        "at_utc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "python": sys.version.split()[0],
        "paths": {
            "client_root": str(paths["client_root"]),
            "hd_dir": str(paths["hd_dir"]),
            "index": str(paths["index"]),
            "pixels": str(paths["pixels"]),
            "baseline_hd": str(paths["baseline_root"]),
            "receipt_dir": str(paths["receipt_dir"]),
        },
        "index": {
            "current": {
                "sha256": current["sha256"],
                "bytes": current["bytes"],
                "records": current["records"],
                "unique_pixel_refs": len(current["blob_dims"]),
            },
            "baseline": {
                "path": str(baseline["path"]),
                "sha256": baseline["sha256"],
                "bytes": baseline["bytes"],
                "records": baseline["records"],
                "unique_pixel_refs": len(baseline["blob_dims"]),
            },
            "after_rollback": {
                "sha256": baseline["sha256"],
                "records": baseline["records"],
            },
            "adapter_record_capacity": MAX_INDEX_RECORDS,
        },
        "pixels": {
            "current_files": len(current_files),
            "baseline_index_refs": len(baseline["blob_dims"]),
            "baseline_files": len(baseline_files),
            "baseline_files_present_in_client": sum(
                1 for name in baseline_files if name in current_files),
            "new_files": len(new_files),
            "new_bytes": new_bytes,
            "new_files_referenced_by_current_index": sum(
                1 for name in new_files if name[:-4] in current["blob_dims"]),
            "new_files_absent_from_baseline_dir": sum(
                1 for name in new_files if name not in baseline_files),
            "unexpected_extra_files": len(extras),
            "expected_files_after_rollback": len(baseline_files),
        },
        "checks": {
            "baseline_index_format": "pass",
            "current_index_format": "pass",
            "baseline_blobs_verified": len(baseline_files),
            "current_blobs_verified": len(current_files),
            "new_blob_hashes_sizes_verified": len(new_files),
            "new_intersect_baseline_pixels": sum(
                1 for name in new_files if name in baseline_files),
            "reparse_points_found": 0,
            "paths_outside_client_root_found": 0,
            "modules_untouched": True,
        },
        "modules": {
            "modified": False,
            "note": "Renderer/core binaries are never replaced by this tool.",
            "sha256": paths["module_hashes"],
        },
        "actions": {
            "index_replaced": False,
            "index_backup": None,
            "deleted_files": 0,
            "deleted_bytes": 0,
            "unlink_errors": 0,
        },
        "arguments": {
            "apply": bool(arguments.apply),
            "baseline_hd": str(arguments.baseline_hd),
            "receipt_dir": str(arguments.receipt_dir),
        },
    }


def write_receipt(receipt_dir, report, manifest_name, manifest_lines):
    receipt_dir.mkdir(parents=True, exist_ok=True)
    stamp = time.strftime("%Y%m%dT%H%M%SZ", time.gmtime())
    path = receipt_dir / ("%s-%s.json" % (report["mode"], stamp))
    with path.open("w", encoding="utf-8", newline="\n") as stream:
        json.dump(report, stream, ensure_ascii=False, indent=2)
        stream.write("\n")
    manifest = None
    if manifest_lines is not None:
        manifest = receipt_dir / ("%s-%s.txt" % (manifest_name, stamp))
        with manifest.open("w", encoding="ascii", newline="\n") as stream:
            stream.write("".join(line + "\n" for line in manifest_lines))
    return path, manifest


def main(argv=None):
    parser = argparse.ArgumentParser(
        description="Withdraw the full character/monster xBRZ 4x HD set. Plan is the default; "
                    "--apply is required to modify the client.")
    parser.add_argument("--client-root", required=True,
                        help="client-patched root that contains res/qqt-hd")
    parser.add_argument("--baseline-hd", required=True,
                        help="retained original-art qqt-hd directory (index.bin + pixels)")
    parser.add_argument("--receipt-dir", required=True,
                        help="output directory for JSON receipts, the index backup and the file list")
    parser.add_argument("--apply", action="store_true",
                        help="actually replace the index and unlink the derived pixel files")
    arguments = parser.parse_args(argv)

    client_root, client_real = resolve_root(arguments.client_root, "client root")
    baseline_root, baseline_real = resolve_root(arguments.baseline_hd, "baseline hd")
    hd_dir = safe_subdir(client_real, client_root, "res/qqt-hd", "res/qqt-hd")
    pixels_dir = safe_subdir(client_real, hd_dir, "pixels", "res/qqt-hd/pixels")
    index_path = hd_dir / "index.bin"
    baseline_index = baseline_root / "index.bin"
    baseline_pixels = safe_subdir(baseline_real, baseline_root, "pixels", "baseline pixels")
    receipt_dir = Path(arguments.receipt_dir).expanduser()

    current = load_index(index_path, "current")
    baseline = load_index(baseline_index, "baseline")
    baseline_files = scan_pixel_dir(baseline_pixels, baseline["blob_dims"], "baseline pixels")
    current_files = scan_pixel_dir(pixels_dir, current["blob_dims"], "current pixels")

    current_refs = set(current["blob_dims"])
    baseline_refs = set(baseline["blob_dims"])
    current_names = set(current_files)
    baseline_names = set(baseline_files)

    for blob in current["blob_dims"]:
        if blob + ".bin" not in current_names:
            fail("current index references a missing pixel blob: %s.bin" % blob)
    for blob in baseline["blob_dims"]:
        if blob + ".bin" not in baseline_names:
            fail("baseline index references a missing baseline pixel: %s.bin" % blob)
        if blob + ".bin" not in current_names:
            fail("client is missing baseline pixel needed after rollback: %s.bin" % blob)

    current_ref_files = {blob + ".bin" for blob in current_refs}
    baseline_ref_files = {blob + ".bin" for blob in baseline_refs}
    new_by_index = current_ref_files - baseline_ref_files
    new_by_dir = current_ref_files - baseline_names
    if new_by_index != new_by_dir:
        only_index = new_by_index - new_by_dir
        only_dir = new_by_dir - new_by_index
        fail("added-file derivation disagrees: %d only by index, %d only by baseline directory"
             % (len(only_index), len(only_dir)))
    new_files = sorted(new_by_index)
    extras = sorted(current_names - current_ref_files - baseline_names)
    if extras:
        fail("client pixels contains %d entries outside both the current index and the baseline "
             "directory; refusing to guess: %s%s"
             % (len(extras), ", ".join(extras[:5]),
                " ..." if len(extras) > 5 else ""))

    missing_baseline = baseline_names - current_names
    if missing_baseline:
        fail("client pixels is missing %d baseline files: %s%s"
             % (len(missing_baseline), ", ".join(sorted(missing_baseline)[:5]),
                " ..." if len(missing_baseline) > 5 else ""))

    expected_after = current_names - set(new_files)
    if expected_after != baseline_names:
        fail("derived rollback would leave %d files, baseline has %d; refusing"
             % (len(expected_after), len(baseline_names)))

    new_infos = {name: current_files[name] for name in new_files}
    noop = current["sha256"] == baseline["sha256"]
    if noop:
        status = "noop"
        mode = "plan" if not arguments.apply else "apply"
    else:
        status = "planned" if not arguments.apply else "applying"
        mode = "plan" if not arguments.apply else "apply"

    paths = {
        "client_root": client_root,
        "hd_dir": hd_dir,
        "index": index_path,
        "pixels": pixels_dir,
        "baseline_root": baseline_root,
        "receipt_dir": receipt_dir,
        "module_hashes": module_hashes(client_root),
    }
    report = build_report(arguments, paths, current, baseline, current_files, baseline_files,
                          new_files, new_infos, extras, mode, status)

    manifest_lines = ["%s %d" % (name, new_infos[name][2]) for name in new_files]
    manifest_name = "withdraw-files"

    if arguments.apply and not noop:
        # Re-read the index right before writing; a concurrent game/tool update aborts.
        again, _ = sha256_file(index_path)
        if again != current["sha256"]:
            fail("current index changed after validation (now %s); nothing was modified" % again)

        # Re-stat every derived file before touching the index.
        for name in new_files:
            path = pixels_dir / name
            try:
                st = os.lstat(path)
            except OSError as error:
                fail("added file disappeared before apply: %s (%s)" % (path, error))
            if is_reparse(st):
                fail("added file became a reparse point before apply: %s" % path)
            observed = (st.st_dev, st.st_ino, st.st_size, st.st_mtime_ns)
            planned = new_infos[name][:4]
            if observed != planned:
                fail("added file changed after validation: %s" % path)
            if name in baseline_names:
                fail("refusing to delete a baseline file: %s" % path)

        receipt_dir.mkdir(parents=True, exist_ok=True)
        backup = receipt_dir / ("index-before-rollback-%s.bin" % current["sha256"][:16])
        if backup.exists():
            if sha256_file(backup)[0] != current["sha256"]:
                fail("existing index backup does not match the current index: %s" % backup)
        else:
            temp = backup.with_name(backup.name + ".part")
            with temp.open("wb") as stream:
                stream.write(current["data"])
                stream.flush()
                os.fsync(stream.fileno())
            if sha256_file(temp)[0] != current["sha256"]:
                temp.unlink()
                fail("index backup copy failed verification: %s" % backup)
            os.replace(temp, backup)
        if sha256_file(backup)[0] != current["sha256"]:
            fail("index backup verification failed: %s" % backup)
        report["actions"]["index_backup"] = str(backup)

        temp_index = hd_dir / (".index-rollback-%s.tmp" % uuid.uuid4().hex)
        try:
            with temp_index.open("wb") as stream:
                stream.write(baseline["data"])
                stream.flush()
                os.fsync(stream.fileno())
            if sha256_file(temp_index)[0] != baseline["sha256"]:
                fail("staged baseline index failed verification")
            os.replace(temp_index, index_path)
        finally:
            if temp_index.exists():
                try:
                    temp_index.unlink()
                except OSError:
                    pass
        if sha256_file(index_path)[0] != baseline["sha256"]:
            fail("index replacement verification failed; backup is %s" % backup)
        report["actions"]["index_replaced"] = True

        deleted = 0
        deleted_bytes = 0
        errors = []
        for name in new_files:
            path = pixels_dir / name
            try:
                st = os.lstat(path)
            except OSError as error:
                errors.append("%s: %s" % (name, error))
                continue
            if is_reparse(st) or (st.st_dev, st.st_ino, st.st_size, st.st_mtime_ns) != new_infos[name][:4]:
                errors.append("%s: file changed before unlink" % name)
                continue
            try:
                os.unlink(path)
            except OSError as error:
                errors.append("%s: %s" % (name, error))
                continue
            deleted += 1
            deleted_bytes += new_infos[name][2]
        report["actions"]["deleted_files"] = deleted
        report["actions"]["deleted_bytes"] = deleted_bytes
        report["actions"]["unlink_errors"] = len(errors)
        remaining = sum(1 for _ in os.scandir(pixels_dir))
        report["pixels"]["remaining_files"] = remaining
        if not errors and remaining != len(baseline_names):
            errors.append("remaining file count %d != baseline %d"
                          % (remaining, len(baseline_names)))
        report["status"] = "applied" if not errors else "partial"
        if errors:
            report["errors"] = errors[:20]
    elif noop:
        report["actions"]["deleted_files"] = 0
        report["actions"]["deleted_bytes"] = 0

    receipt_path, manifest_path = write_receipt(receipt_dir, report, manifest_name,
                                                None if noop else manifest_lines)
    report["receipt"] = str(receipt_path)
    report["manifest"] = str(manifest_path) if manifest_path else None
    # The receipt file is authoritative; stdout is the same document.
    with receipt_path.open("w", encoding="utf-8", newline="\n") as stream:
        json.dump(report, stream, ensure_ascii=False, indent=2)
        stream.write("\n")
    sys.stdout.write(json.dumps(report, ensure_ascii=True) + "\n")
    sys.stdout.flush()
    if report["status"] == "partial":
        eprint("rollback partially applied; index is the baseline, %d files remain: %s"
               % (report["actions"]["unlink_errors"], receipt_path))
        return 4
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except CheckError as error:
        eprint("rollback-character-hd: " + str(error))
        raise SystemExit(1)

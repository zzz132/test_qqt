#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Build xBRZ 4x HD sidecars for the complete character/monster DIMG set.

This is an offline art batch, not an installer and not game acceptance:

* reads the pinned client read-only (loose object resources override object.pkg),
* keeps every original DIMG byte untouched (frame count/directions/offset/stride/
  canvas stay in the original files),
* uploads one HD sidecar per unique native source plane, keyed by
  SHA-256("QQTHDS01" + <mode,w,h> + tightly stored native planes),
* runs pinned upstream xBRZ at factor 4 once per unique plane through a batch
  bridge (one process per shard, ASCII job lists, cwd inside the build tree),
* writes QTHDPIX1 <4w,4h> BGRA blobs under payload/res/qqt-hd/pixels/<sha>.bin,
* writes a QQTHDIM1 index for this batch only plus a separately audited merge
  candidate against the installed index.

Null frames (mode 0, 16-byte table entry without descriptor) and all-zero
mode 8 frames are preserved as frame positions with no upload. Trailing bytes
after the declared frame table are never parsed as frames; the original file is
kept intact and the byte count is recorded. One-dimension-zero descriptors are
rejected for Root review instead of guessed.

Model receipt: command-code / deepseek/deepseek-v4.1-flash / thinking=max
"""
from __future__ import annotations

import argparse
import concurrent.futures
import gzip
import hashlib
import io
import json
import os
import shutil
import struct
import subprocess
import sys
import threading
import time
import zlib
from collections import Counter
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw

GROUPS = ("body", "head", "face", "hair", "cloth", "leg", "foot", "cap",
          "cladorn", "fhadorn", "thadorn", "npack", "fpack", "pet",
          "mouth", "ear", "eye")
FACTOR = 4
INDEX_MAGIC = b"QQTHDIM1"
BLOB_MAGIC = b"QTHDPIX1"
SOURCE_KEY_MAGIC = b"QQTHDS01"
INDEX_RECORD_BYTES = 80
MAX_INDEX_ENTRIES = 65536
MODEL_RECEIPT = "command-code / deepseek/deepseek-v4.1-flash / thinking=max"
DEFAULT_CLIENT = Path(r"E:/ds工作区/codex/2026-09-18/new-chat/work/installer-check-20260920/runtime/client-patched")
DEFAULT_UPSTREAM = Path(r"E:/QQ堂/工作区/人物怪物重绘-20261107/xbrz-lab/upstream/xbrz")
DEFAULT_REFERENCE_BRIDGE = Path(r"E:/QQ堂/工作区/人物怪物重绘-20261107/xbrz-lab/xbrz-raw.exe")
COMPILER = Path(r"E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/i686-w64-mingw32-clang++.exe")
PYTHON = Path(r"E:/Tools/pi-game-tools-python/Scripts/python.exe")


# ---------------------------------------------------------------------------
# small helpers
# ---------------------------------------------------------------------------

def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as stream:
        for chunk in iter(lambda: stream.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def write_json(path: Path, payload) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(path.suffix + ".tmp")
    tmp.write_text(json.dumps(payload, ensure_ascii=False, indent=2, sort_keys=True) + "\n",
                   encoding="utf-8")
    os.replace(tmp, path)


def write_jsonl_line(path: Path, payload) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    line = json.dumps(payload, ensure_ascii=False, sort_keys=True) + "\n"
    with path.open("a", encoding="utf-8", newline="\n") as stream:
        stream.write(line)


def write_stable_gzip(path: Path, payload) -> dict:
    raw = json.dumps(payload, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode("utf-8")
    path.parent.mkdir(parents=True, exist_ok=True)
    with path.open("wb") as stream:
        with gzip.GzipFile(filename="", mode="wb", fileobj=stream, mtime=0, compresslevel=9) as gz:
            gz.write(raw)
    return {"file": str(path), "uncompressed_bytes": len(raw), "sha256": sha256_file(path)}


def signed32(value: int) -> int:
    return value if value < 0x80000000 else value - 0x100000000


# ---------------------------------------------------------------------------
# pinned client archive (read-only)
# ---------------------------------------------------------------------------

class ObjectArchive:
    def __init__(self, client: Path):
        self.client = client
        self.index_path = client / "data/object.idx"
        self.package_path = client / "data/object.pkg"
        index = self.index_path.read_bytes()
        package = self.package_path.read_bytes()
        if len(index) < 16:
            raise ValueError("object.idx is truncated")
        version, count, offset, size = struct.unpack_from("<4I", index, 0)
        if version != 100 or offset != 16 or offset + size != len(index):
            raise ValueError("unsupported object.idx header")
        entries = {}
        cursor = offset
        for _ in range(count):
            if cursor + 2 > len(index):
                raise ValueError("object.idx path length is truncated")
            path_size = struct.unpack_from("<H", index, cursor)[0]
            cursor += 2
            if cursor + path_size + 16 > len(index):
                raise ValueError("object.idx entry is truncated")
            path = index[cursor:cursor + path_size].decode("ascii")
            cursor += path_size
            package_index, package_offset, expanded_size, compressed_size = struct.unpack_from("<4I", index, cursor)
            cursor += 16
            if package_index != 0:
                raise ValueError("object.idx uses unsupported package index %d for %s" % (package_index, path))
            if package_offset + compressed_size > len(package):
                raise ValueError("object.pkg range exceeds file for %s" % path)
            entries[normalize_resource(path)] = (package_offset, expanded_size, compressed_size, path)
        if cursor != len(index):
            raise ValueError("object.idx contains trailing data")
        self.index_sha256 = sha256_bytes(index)
        self.package_sha256 = sha256_bytes(package)
        self.index_bytes = index
        self.package = package
        self.entries = entries

    def read(self, resource: str):
        """Loose object resource wins over the archive, per project convention."""
        normalized = normalize_resource(resource)
        loose = self.client / normalized
        if loose.is_file():
            return loose.read_bytes(), "loose", str(loose)
        entry = self.entries.get(normalized)
        if not entry:
            raise KeyError("resource is absent from object.idx: %s" % resource)
        package_offset, expanded_size, compressed_size, stored = entry
        compressed = self.package[package_offset:package_offset + compressed_size]
        data = zlib.decompress(compressed)
        if len(data) != expanded_size:
            raise ValueError("resource expanded to %d bytes, expected %d: %s" %
                             (len(data), expanded_size, resource))
        return data, "archive", stored


def normalize_resource(path: str) -> str:
    return path.replace("\\", "/").strip("/").lower()


def enumerate_effective(fs: ObjectArchive) -> dict:
    """Every *.img under the 17 groups; loose copy wins over archive copy."""
    effective = {}
    for group in GROUPS:
        folder = fs.client / "object" / group
        if folder.is_dir():
            for path in folder.rglob("*.img"):
                relative = path.relative_to(fs.client).as_posix().lower()
                parts = relative.split("/")
                if len(parts) < 3 or parts[0] != "object" or parts[1] != group:
                    raise ValueError("unexpected loose path shape: %s" % relative)
                effective[relative] = "loose"
    for normalized, entry in fs.entries.items():
        parts = normalized.split("/")
        if len(parts) >= 3 and parts[0] == "object" and parts[1] in GROUPS and normalized.endswith(".img"):
            effective.setdefault(normalized, "archive")
    return effective


# ---------------------------------------------------------------------------
# DIMG parser (independent of Unicorn; mirrors the bounded direct parser plus
# legal null/zero-size frames and explicitly recorded trailing bytes)
# ---------------------------------------------------------------------------

class DimgError(ValueError):
    pass


def parse_dimg(data: bytes) -> dict:
    if len(data) < 40 or data[:8] != b"QQF\x1aDIMG":
        raise DimgError("Not DIMG")
    version, header_size, count, directions = struct.unpack_from("<4I", data, 8)
    if version not in (0x10000, 0x10001) or header_size != 24 or not 1 <= count <= 1024 \
            or not 1 <= directions <= count or count % directions:
        raise DimgError("Unsupported DIMG header")
    canvas = list(struct.unpack_from("<4I", data, 24))
    cursor = 40
    frames = []
    for index in range(count):
        if cursor + 16 > len(data):
            raise DimgError("Truncated frame header at frame %d" % index)
        marker, x, y, mode = struct.unpack_from("<4I", data, cursor)
        cursor += 16
        if mode == 0:
            frames.append(dict(index=index, marker=marker, x=x, y=y, mode=0, width=0, height=0,
                               file_stride=0, native_stride=0, planes={}, kind="null"))
            continue
        if cursor + 12 > len(data):
            raise DimgError("Truncated image descriptor at frame %d" % index)
        width, height, file_stride = struct.unpack_from("<3I", data, cursor)
        cursor += 12
        if width == 0 or height == 0 or file_stride == 0:
            if width == 0 and height == 0 and file_stride == 0:
                frames.append(dict(index=index, marker=marker, x=x, y=y, mode=mode, width=0, height=0,
                                   file_stride=0, native_stride=0, planes={}, kind="zero_size"))
                continue
            raise DimgError("Partial zero dimensions at frame %d (%d,%d,stride=%d)" %
                            (index, width, height, file_stride))
        if width > 16384 or height > 16384 or width * height > 16000000:
            raise DimgError("Dimensions outside bounded range at frame %d (%d,%d)" %
                            (index, width, height))
        sizes = []
        if version == 0x10000:
            if mode not in (1, 3):
                raise DimgError("Unsupported version-1 mode %d at frame %d" % (mode, index))
            native_stride = (width * 2 + 7) & ~7
            # The native loader reads file_stride but recomputes its own padded
            # stride; the plane bytes remain tightly stored. Keep the metadata
            # difference instead of rejecting a legal resource.
            if file_stride < width * 2:
                raise DimgError("Version-1 stride below row width at frame %d (%d < %d)" %
                                (index, file_stride, width * 2))
            if mode & 1:
                sizes.append(("rgb565", width * height * 2))
            if mode & 2:
                sizes.append(("alpha32", width * height))
        else:
            if mode not in (8, 16):
                raise DimgError("Unsupported version-1.1 mode %d at frame %d" % (mode, index))
            bytes_per_pixel = 4 if mode == 8 else 3
            native_stride = (width * bytes_per_pixel + 7) & ~7
            # Same contract as the existing direct parser: this field is read by
            # the native loader but its recomputed stride is not used to seek
            # between tightly stored rows. A different value is metadata, not a
            # parse failure, and never causes synthetic row padding.
            sizes.append(("packed", width * height * bytes_per_pixel))
        total = sum(size for _, size in sizes)
        if cursor + total > len(data):
            raise DimgError("Truncated pixel plane at frame %d" % index)
        planes = {}
        for name, size in sizes:
            planes[name] = data[cursor:cursor + size]
            cursor += size
        frames.append(dict(index=index, marker=marker, x=x, y=y, mode=mode, width=width, height=height,
                           file_stride=file_stride, native_stride=native_stride, planes=planes,
                           kind="image"))
    trailing = data[cursor:]
    return dict(version=version, header_size=header_size, count=count, directions=directions,
                per_direction=count // directions, canvas=canvas, frames=frames,
                consumed=cursor, trailing_bytes=len(trailing),
                trailing_sha256=sha256_bytes(trailing) if trailing else None)


# ---------------------------------------------------------------------------
# native plane -> BGRA (xBRZ input) and source key
# ---------------------------------------------------------------------------

def frame_plane_bytes(frame: dict) -> bytes:
    if frame["mode"] == 0 or frame["kind"] != "image":
        raise ValueError("frame has no planes")
    if frame["mode"] == 3:
        return frame["planes"]["rgb565"] + frame["planes"]["alpha32"]
    if frame["mode"] in (1, 8, 16):
        return frame["planes"]["packed"] if frame["mode"] != 1 else frame["planes"]["rgb565"]
    raise ValueError("unsupported mode %d" % frame["mode"])


def source_key(frame: dict) -> str:
    plane = frame_plane_bytes(frame)
    return sha256_bytes(SOURCE_KEY_MAGIC + struct.pack("<3I", frame["mode"], frame["width"], frame["height"]) + plane)


def decode_bgra(frame: dict) -> tuple[bytes, dict]:
    """Return xBRZ input BGRA plus decode statistics.

    mode 3: RGB565 expanded by bit replication, alpha32 * 255 // 32 (max 32).
    mode 8: native BGRA. mode 16: BGR with opaque alpha. mode 1: RGB565 opaque.
    """
    width, height, mode = frame["width"], frame["height"], frame["mode"]
    stats = dict(mode=mode, width=width, height=height)
    if mode == 3:
        word = np.frombuffer(frame["planes"]["rgb565"], "<u2").reshape(height, width)
        r5, g6, b5 = (word >> 11) & 31, (word >> 5) & 63, word & 31
        r = ((r5 << 3) | (r5 >> 2)).astype(np.uint8)
        g = ((g6 << 2) | (g6 >> 4)).astype(np.uint8)
        b = ((b5 << 3) | (b5 >> 2)).astype(np.uint8)
        raw_alpha = np.frombuffer(frame["planes"]["alpha32"], np.uint8)
        stats["alpha32_max"] = int(raw_alpha.max())
        stats["alpha32_over_32"] = int(np.count_nonzero(raw_alpha > 32))
        alpha = (raw_alpha.astype(np.uint16) * 255 // 32)
        alpha = np.minimum(alpha, 255).astype(np.uint8).reshape(height, width)
        bgra = np.dstack([b, g, r, alpha]).tobytes()
        stats["alpha_values"] = sorted({int(v) for v in np.unique(alpha)})
        return bgra, stats
    if mode == 8:
        return frame["planes"]["packed"], stats
    if mode == 16:
        bgr = np.frombuffer(frame["planes"]["packed"], np.uint8).reshape(height, width, 3)
        alpha = np.full((height, width, 1), 255, np.uint8)
        return np.concatenate([bgr, alpha], axis=2).tobytes(), stats
    if mode == 1:
        word = np.frombuffer(frame["planes"]["rgb565"], "<u2").reshape(height, width)
        r5, g6, b5 = (word >> 11) & 31, (word >> 5) & 63, word & 31
        r = ((r5 << 3) | (r5 >> 2)).astype(np.uint8)
        g = ((g6 << 2) | (g6 >> 4)).astype(np.uint8)
        b = ((b5 << 3) | (b5 >> 2)).astype(np.uint8)
        alpha = np.full((height, width), 255, np.uint8)
        return np.dstack([b, g, r, alpha]).tobytes(), stats
    raise ValueError("unsupported source mode %d" % mode)


# ---------------------------------------------------------------------------
# bridge build / run
# ---------------------------------------------------------------------------

def tool_fingerprint(script_dir: Path, upstream: Path) -> dict:
    files = {
        "bridge": script_dir / "xbrz_raw_batch.cpp",
        "xbrz_cpp": upstream / "xbrz.cpp",
        "xbrz_h": upstream / "xbrz.h",
        "xbrz_config_h": upstream / "xbrz_config.h",
        "config_h": upstream / "config.h",
        "license": script_dir / "LICENSE-xbrz.txt",
    }
    missing = [name for name, path in files.items() if not path.is_file()]
    if missing:
        raise FileNotFoundError("missing pinned xBRZ inputs: %s" % ", ".join(missing))
    return {name: {"path": str(path), "sha256": sha256_file(path)} for name, path in files.items()}


def build_bridge(script_dir: Path, upstream: Path, tool_dir: Path, rebuild: bool) -> dict:
    tool_dir.mkdir(parents=True, exist_ok=True)
    exe = tool_dir / "xbrz-raw-batch.exe"
    fingerprint = tool_fingerprint(script_dir, upstream)
    build_info = dict(
        compiler=str(COMPILER),
        compiler_sha256=sha256_file(COMPILER) if COMPILER.is_file() else None,
        command=None,
        source=fingerprint,
        exe=str(exe),
        exe_sha256=None,
    )
    info_path = tool_dir / "build.json"
    if exe.is_file() and info_path.is_file() and not rebuild:
        previous = json.loads(info_path.read_text(encoding="utf-8"))
        if previous.get("source") == fingerprint and previous.get("exe_sha256") == sha256_file(exe):
            return previous
    if not COMPILER.is_file():
        raise FileNotFoundError("missing compiler: %s" % COMPILER)
    command = [str(COMPILER), "-O2", "-std=c++17", "-static",
               "-I" + str(upstream), str(script_dir / "xbrz_raw_batch.cpp"),
               str(upstream / "xbrz.cpp"), "-o", str(exe)]
    proc = subprocess.run(command, capture_output=True, text=True)
    if proc.returncode != 0:
        raise RuntimeError("bridge compile failed (%d):\n%s\n%s" %
                           (proc.returncode, proc.stdout, proc.stderr))
    build_info["command"] = command
    build_info["exe_sha256"] = sha256_file(exe)
    build_info["build_stdout"] = proc.stdout.strip()
    write_json(info_path, build_info)
    return build_info


def read_blob_header(path: Path, expected_w: int, expected_h: int) -> dict:
    size = path.stat().st_size
    expected = 16 + expected_w * expected_h * 4
    if size != expected:
        raise ValueError("blob size %d != %d (%s)" % (size, expected, path.name))
    with path.open("rb") as stream:
        header = stream.read(16)
    if len(header) != 16 or header[:8] != BLOB_MAGIC:
        raise ValueError("bad blob header (%s)" % path.name)
    width, height = struct.unpack_from("<2I", header, 8)
    if (width, height) != (expected_w, expected_h):
        raise ValueError("blob dimensions %dx%d != %dx%d (%s)" %
                         (width, height, expected_w, expected_h, path.name))
    return dict(width=width, height=height, bytes=size)


# ---------------------------------------------------------------------------
# main build
# ---------------------------------------------------------------------------

class Builder:
    def __init__(self, args):
        self.args = args
        self.repo = args.repo_root.resolve()
        self.script_dir = Path(__file__).resolve().parent / "art-upscale-xbrz"
        self.client = args.client_root.resolve()
        self.out_root = args.out_root.resolve()
        self.build_root = args.build_root.resolve()
        self.audit_root = args.audit_root.resolve()
        self.pixel_dir = self.out_root / "payload/res/qqt-hd/pixels"
        self.index_path = self.out_root / "payload/res/qqt-hd/index.bin"
        self.work = self.build_root / "work"
        self.state_dir = self.build_root / "state"
        self.state_path = self.state_dir / "completed.jsonl"
        self.progress_path = self.audit_root / "progress.json"
        self.lock = threading.RLock()
        self.started = time.time()
        self.aliases = []
        self.resources = []
        self.keys = {}
        self.parse_errors = []
        self.job_errors = []
        self.parse_cache = {}
        self.anomalies = []
        self.state = {}
        self.completed = set()
        self.completed_bytes = 0
        self.state_header = None
        self.tool = None
        self.frames_total = 0

    # -- discovery ---------------------------------------------------------
    def discover(self):
        fs = ObjectArchive(self.client)
        self.fs = fs
        effective = enumerate_effective(fs)
        inventory = json.loads(self.args.inventory.read_text(encoding="utf-8"))
        expected = {normalize_resource(r["resource"]) for r in inventory["resources"]}
        actual = set(effective)
        missing = sorted(expected - actual)
        extra = sorted(actual - expected)
        if missing or extra:
            raise RuntimeError("effective resource set differs from ROOT-INVENTORY: "
                               "missing=%d extra=%d\nmissing=%s\nextra=%s" %
                               (len(missing), len(extra), missing[:10], extra[:10]))
        if len(actual) != inventory["effective_resources"]:
            raise RuntimeError("effective resource count %d != inventory %d" %
                               (len(actual), inventory["effective_resources"]))
        self.inventory = {normalize_resource(r["resource"]): r for r in inventory["resources"]}
        self.resources_expected = sorted(actual)
        self.effective = effective
        if self.args.limit_resources:
            self.resources_expected = self.resources_expected[:self.args.limit_resources]
        self.log("discovered %d effective resources (limit %s), inventory frames=%s" %
                 (len(actual), self.args.limit_resources, inventory.get("frames")))
        return fs.index_sha256, fs.package_sha256

    # -- logging / progress ------------------------------------------------
    def log(self, message: str):
        line = "[%7.1fs] %s" % (time.time() - self.started, message)
        print(line, flush=True)
        self.audit_root.mkdir(parents=True, exist_ok=True)
        with (self.audit_root / "build.log").open("a", encoding="utf-8", newline="\n") as stream:
            stream.write(line + "\n")

    def progress(self, phase: str, force: bool = False):
        with self.lock:
            payload = dict(
                phase=phase,
                elapsed_seconds=round(time.time() - self.started, 1),
                resources_done=len(self.resources),
                resources_total=len(self.resources_expected),
                frames=len(self.aliases),
                unique_source_planes=len(self.keys),
                completed_keys=len(self.completed),
                completed_blob_bytes=self.completed_bytes,
                job_errors=len(self.job_errors),
                parse_errors=len(self.parse_errors),
                updated_utc=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            )
        write_json(self.progress_path, payload)

    # -- parsing -----------------------------------------------------------
    def parse_resources(self):
        self.out_root.mkdir(parents=True, exist_ok=True)
        self.pixel_dir.mkdir(parents=True, exist_ok=True)
        self.work.mkdir(parents=True, exist_ok=True)
        (self.work / "in").mkdir(exist_ok=True)
        (self.work / "out").mkdir(exist_ok=True)
        raw_written = 0
        for order_index, resource in enumerate(self.resources_expected):
            try:
                data, kind, stored_name = self.fs.read(resource)
            except Exception as exc:  # noqa: BLE001 - recorded, not skipped
                self.parse_errors.append(dict(resource=resource, error="read: %s" % exc))
                self.log("READ ERROR %s: %s" % (resource, exc))
                continue
            resource_sha = sha256_bytes(data)
            inventory_row = self.inventory.get(resource, {})
            if inventory_row.get("sha256") and inventory_row["sha256"] != resource_sha:
                raise RuntimeError("source SHA differs from ROOT-INVENTORY: %s" % resource)
            summary = dict(resource=resource, source_kind=kind, stored_name=stored_name,
                           source_sha256=resource_sha, bytes=len(data))
            if resource_sha in self.parse_cache:
                document = self.parse_cache[resource_sha]
            else:
                try:
                    document = parse_dimg(data)
                except DimgError as exc:
                    self.parse_errors.append(dict(resource=resource, error=str(exc),
                                                  bytes=len(data), sha256=resource_sha,
                                                  header=data[:40].hex()))
                    self.log("PARSE ERROR %s: %s" % (resource, exc))
                    continue
                self.parse_cache[resource_sha] = document
            document = self.parse_cache[resource_sha]
            summary.update(version=document["version"], count=document["count"],
                           directions=document["directions"],
                           per_direction=document["per_direction"],
                           canvas=document["canvas"],
                           consumed=document["consumed"],
                           trailing_bytes=document["trailing_bytes"],
                           trailing_sha256=document["trailing_sha256"])
            null_frames = [f["index"] for f in document["frames"] if f["kind"] == "null"]
            zero_frames = [f["index"] for f in document["frames"] if f["kind"] == "zero_size"]
            summary["null_frames"] = null_frames
            summary["zero_size_frames"] = zero_frames
            has_anomaly = bool(document["trailing_bytes"] or null_frames or zero_frames)
            evidence = self.native_anomaly_evidence.get(resource)
            if has_anomaly:
                if not evidence:
                    raise RuntimeError("anomaly without pinned native probe evidence: %s" % resource)
                observed = dict(count=document["count"], null_frames=len(null_frames),
                                zero_size_frames=len(zero_frames),
                                bytes=len(data), consumed=document["consumed"],
                                trailing_bytes=document["trailing_bytes"],
                                sha256=resource_sha)
                expected = {key: evidence.get(key) for key in observed}
                if expected != observed:
                    raise RuntimeError("native probe evidence disagrees with parse for %s: "
                                       "observed=%s evidence=%s" % (resource, observed, expected))
                summary["native_probe"] = evidence
                self.anomalies.append(dict(
                    kind=("null_frames" if null_frames else
                          "zero_size_frames" if zero_frames else "trailing_bytes"),
                    resource=resource, native_accepted=True,
                    null_frames=len(null_frames), zero_size_frames=len(zero_frames),
                    trailing_bytes=document["trailing_bytes"],
                    note="pinned native DIMG loader accepted this resource; empty frames stay "
                         "frame positions without invented pixels and trailing bytes stay in the "
                         "unmodified original file"))
            key_set = set()
            for frame in document["frames"]:
                alias = dict(resource=resource, resource_sha256=resource_sha, source_kind=kind,
                             resource_count=document["count"],
                             resource_directions=document["directions"],
                             resource_per_direction=document["per_direction"],
                             canvas=document["canvas"],
                             frame=frame["index"], direction=frame["index"] // document["per_direction"],
                             frame_in_direction=frame["index"] % document["per_direction"],
                             marker=frame["marker"], x=frame["x"], y=frame["y"],
                             x_signed=signed32(frame["x"]), y_signed=signed32(frame["y"]),
                             mode=frame["mode"], width=frame["width"], height=frame["height"],
                             file_stride=frame["file_stride"],
                             native_stride=frame["native_stride"])
                if frame["kind"] != "image":
                    alias["status"] = frame["kind"] + "_frame"
                    alias["source_key"] = None
                    alias["hd_blob_sha256"] = None
                else:
                    key = source_key(frame)
                    key_set.add(key)
                    meta = self.keys.get(key)
                    if meta is None:
                        bgra, stats = decode_bgra(frame)
                        raw_path = self.work / "in" / (key + ".raw")
                        if not raw_path.is_file() or raw_path.stat().st_size != 8 + len(bgra):
                            header = struct.pack("<II", frame["width"], frame["height"])
                            tmp = raw_path.with_suffix(".raw.tmp")
                            tmp.write_bytes(header + bgra)
                            os.replace(tmp, raw_path)
                            raw_written += 1
                        meta = dict(source_key=key, mode=frame["mode"], width=frame["width"],
                                    height=frame["height"], physical_width=frame["width"] * FACTOR,
                                    physical_height=frame["height"] * FACTOR,
                                    input_bytes=8 + len(bgra), decode=stats)
                        self.keys[key] = meta
                    elif (meta["mode"], meta["width"], meta["height"]) != (frame["mode"], frame["width"], frame["height"]):
                        raise RuntimeError("source key collision across different geometry: %s" % key)
                    alias["status"] = "upload"
                    alias["source_key"] = key
                    alias["hd_blob_sha256"] = None
                    alias["physical_width"] = meta["physical_width"]
                    alias["physical_height"] = meta["physical_height"]
                self.aliases.append(alias)
                self.frames_total += 1
            summary["upload_keys"] = len(key_set)
            summary["parsed"] = True
            self.resources.append(summary)
            if (order_index + 1) % 250 == 0:
                self.log("parsed %d/%d resources, %d frames, %d unique planes, %.2f GB raw input" %
                         (order_index + 1, len(self.resources_expected), len(self.aliases),
                          len(self.keys), sum(m["input_bytes"] for m in self.keys.values()) / 1e9))
                self.progress("parse")
        self.log("parse done: %d resources, %d frames, %d unique planes, raw inputs written=%d, "
                 "parse_errors=%d" % (len(self.resources), len(self.aliases), len(self.keys),
                                      raw_written, len(self.parse_errors)))
        self.progress("parse", force=True)

    # -- resume state ------------------------------------------------------
    def load_state(self):
        self.state_dir.mkdir(parents=True, exist_ok=True)
        expected_header = dict(algorithm="xbrz", factor=FACTOR,
                               bridge_sha256=self.tool["source"]["bridge"]["sha256"],
                               xbrz_cpp_sha256=self.tool["source"]["xbrz_cpp"]["sha256"])
        if not self.state_path.is_file():
            self.state_header = expected_header
            write_jsonl_line(self.state_path, dict(kind="header", **expected_header))
            return
        entries = {}
        header = None
        with self.state_path.open("r", encoding="utf-8") as stream:
            for line in stream:
                line = line.strip()
                if not line:
                    continue
                row = json.loads(line)
                if row.get("kind") == "header":
                    header = {k: row.get(k) for k in expected_header}
                    continue
                if row.get("kind") == "done" and row.get("source_key"):
                    entries[row["source_key"]] = row
        if header != expected_header:
            self.log("resume state header differs; rebuilding all xBRZ outputs")
            backup = self.state_path.with_suffix(".jsonl.stale-%d" % int(time.time()))
            os.replace(self.state_path, backup)
            self.state_header = expected_header
            write_jsonl_line(self.state_path, dict(kind="header", **expected_header))
            return
        self.state_header = header
        self.log("resume state has %d completed keys; validating blobs" % len(entries))
        valid = 0
        for key, row in entries.items():
            meta = self.keys.get(key)
            if not meta or row.get("blob_sha256") is None:
                continue
            blob = self.pixel_dir / (row["blob_sha256"] + ".bin")
            try:
                read_blob_header(blob, meta["physical_width"], meta["physical_height"])
                if sha256_file(blob) != row["blob_sha256"]:
                    continue
            except (OSError, ValueError):
                continue
            self.state[key] = row
            self.completed.add(key)
            self.completed_bytes += blob.stat().st_size
            valid += 1
        self.log("resume validated %d/%d recorded keys" % (valid, len(entries)))

    # -- xBRZ execution ----------------------------------------------------
    def _process_ok(self, key: str, width: int, height: int, zeroed: int, out_path: Path):
        meta = self.keys[key]
        if (width, height) != (meta["width"], meta["height"]):
            raise RuntimeError("bridge reported %dx%d for %s, expected %dx%d" %
                               (width, height, key, meta["width"], meta["height"]))
        physical_w, physical_h = meta["physical_width"], meta["physical_height"]
        blob_header = read_blob_header(out_path, physical_w, physical_h)
        if blob_header["bytes"] > 64 * 1024 * 1024:
            raise RuntimeError("blob too large for adapter: %s" % key)
        blob_sha = sha256_file(out_path)
        target = self.pixel_dir / (blob_sha + ".bin")
        if target.exists():
            if sha256_file(target) != blob_sha:
                raise RuntimeError("content hash collision: %s" % blob_sha)
            out_path.unlink()
        else:
            os.replace(out_path, target)
        row = dict(kind="done", source_key=key, blob_sha256=blob_sha,
                   width=meta["width"], height=meta["height"],
                   physical_width=physical_w, physical_height=physical_h,
                   zeroed_hidden_rgb_pixels=zeroed, blob_bytes=target.stat().st_size)
        with self.lock:
            self.state[key] = row
            self.completed.add(key)
            self.completed_bytes += row["blob_bytes"]
            write_jsonl_line(self.state_path, row)
            if len(self.completed) % 500 == 0:
                self.progress("xbrz")
                self.log("xbrz %d/%d planes, %.2f GB staged, errors=%d" %
                         (len(self.completed), len(self.keys), self.completed_bytes / 1e9,
                          len(self.job_errors)))

    def _run_shard(self, shard_id: int, job_keys: list, log_dir: Path):
        if not job_keys:
            return
        job_path = self.work / ("jobs-%02d.txt" % shard_id)
        with job_path.open("w", encoding="ascii", newline="\n") as stream:
            for key in job_keys:
                stream.write("in/%s.raw out/%s.bin\n" % (key, key))
        stderr_path = log_dir / ("shard-%02d.stderr.log" % shard_id)
        with stderr_path.open("wb") as stderr:
            proc = subprocess.Popen([self.tool["exe"], job_path.name], cwd=str(self.work),
                                    stdout=subprocess.PIPE, stderr=stderr,
                                    creationflags=self.creationflags)
            assert proc.stdout is not None
            for raw_line in proc.stdout:
                line = raw_line.decode("ascii", "replace").rstrip("\r\n")
                fields = line.split("\t")
                if fields[0] == "OK" and len(fields) == 5:
                    try:
                        index = int(fields[1])
                        key = job_keys[index]
                        width, height, zeroed = int(fields[2]), int(fields[3]), int(fields[4])
                        self._process_ok(key, width, height, zeroed,
                                         self.work / "out" / (key + ".bin"))
                    except Exception as exc:  # noqa: BLE001
                        with self.lock:
                            self.job_errors.append(dict(shard=shard_id, line=line,
                                                        error="processing: %s" % exc))
                elif fields[0] == "ERR" and len(fields) >= 3:
                    index = int(fields[1])
                    key = job_keys[index] if 0 <= index < len(job_keys) else None
                    with self.lock:
                        self.job_errors.append(dict(shard=shard_id, source_key=key,
                                                    error=fields[2]))
                elif fields[0] != "DONE":
                    with self.lock:
                        self.job_errors.append(dict(shard=shard_id, line=line,
                                                    error="unexpected bridge output"))
            code = proc.wait()
            if code != 0:
                with self.lock:
                    self.job_errors.append(dict(shard=shard_id, error="bridge exit %d" % code))

    def run_xbrz(self):
        pending = [key for key in self.keys if key not in self.completed]
        pending.sort()
        missing_raw = [key for key in pending if not (self.work / "in" / (key + ".raw")).is_file()]
        if missing_raw:
            raise RuntimeError("missing raw inputs for %d pending keys" % len(missing_raw))
        self.log("xBRZ pending planes: %d (already valid: %d)" %
                 (len(pending), len(self.completed)))
        if not pending:
            return
        shards = max(1, min(4, self.args.shards, len(pending)))
        shard_keys = [pending[i::shards] for i in range(shards)]
        log_dir = self.work / "logs"
        log_dir.mkdir(exist_ok=True)
        self.progress("xbrz")
        # Keep the batch off the interactive foreground: below-normal CPU
        # priority and no console window for each independent bridge process.
        self.creationflags = 0
        if os.name == "nt":
            self.creationflags = (subprocess.BELOW_NORMAL_PRIORITY_CLASS |
                                  subprocess.CREATE_NO_WINDOW)
        with concurrent.futures.ThreadPoolExecutor(max_workers=shards) as pool:
            futures = [pool.submit(self._run_shard, i, keys, log_dir)
                       for i, keys in enumerate(shard_keys)]
            for future in concurrent.futures.as_completed(futures):
                future.result()
        self.log("xBRZ shards done: completed=%d errors=%d" %
                 (len(self.completed), len(self.job_errors)))
        self.progress("xbrz", force=True)

    # -- index / payload ---------------------------------------------------
    def build_index(self):
        missing = sorted(set(self.keys) - self.completed)
        records = []
        for key in sorted(self.completed):
            meta = self.keys.get(key)
            if not meta:
                continue
            row = self.state[key]
            records.append(bytes.fromhex(key) +
                           struct.pack("<4I", meta["width"], meta["height"],
                                       meta["physical_width"], meta["physical_height"]) +
                           bytes.fromhex(row["blob_sha256"]))
        if len(records) > MAX_INDEX_ENTRIES:
            raise RuntimeError("index count %d exceeds adapter cap %d" %
                               (len(records), MAX_INDEX_ENTRIES))
        self.index_path.parent.mkdir(parents=True, exist_ok=True)
        self.index_path.write_bytes(INDEX_MAGIC + struct.pack("<I", len(records)) + b"".join(records))
        self.index_sha = sha256_file(self.index_path)
        self.index_count = len(records)
        self.missing_keys = missing
        self.log("batch index: %d records, sha=%s, missing=%d" %
                 (len(records), self.index_sha, len(missing)))
        if missing and not self.args.allow_pending:
            raise RuntimeError("%d source planes have no HD blob; re-run or use --allow-pending "
                               "for a staged partial candidate" % len(missing))

    def merge_index(self):
        existing_path = self.args.existing_index
        if not existing_path:
            self.log("no --existing-index given; merge candidate skipped")
            return None
        existing_path = existing_path.resolve()
        data = existing_path.read_bytes()
        existing_sha = sha256_bytes(data)
        if self.args.existing_index_sha and existing_sha != self.args.existing_index_sha:
            raise RuntimeError("installed index SHA %s != expected %s" %
                               (existing_sha, self.args.existing_index_sha))
        if len(data) < 12 or data[:8] != INDEX_MAGIC:
            raise RuntimeError("installed index is not QQTHDIM1")
        count = struct.unpack_from("<I", data, 8)[0]
        if not 1 <= count <= MAX_INDEX_ENTRIES or len(data) != 12 + count * INDEX_RECORD_BYTES:
            raise RuntimeError("installed index length/count outside adapter bounds")
        existing = {}
        for index in range(count):
            entry = data[12 + index * INDEX_RECORD_BYTES:12 + (index + 1) * INDEX_RECORD_BYTES]
            key = entry[:32].hex()
            logical_w, logical_h, width, height = struct.unpack_from("<4I", entry, 32)
            if not logical_w or not logical_h or not width or not height:
                raise RuntimeError("installed index has zero geometry at %s" % key)
            if max(logical_w, logical_h, width, height) > 8192:
                raise RuntimeError("installed index geometry exceeds bounds at %s" % key)
            if key in existing:
                raise RuntimeError("installed index has duplicate key %s" % key)
            existing[key] = entry
        ours = {}
        for key in sorted(self.completed):
            meta = self.keys[key]
            row = self.state[key]
            ours[key] = (bytes.fromhex(key) +
                         struct.pack("<4I", meta["width"], meta["height"],
                                     meta["physical_width"], meta["physical_height"]) +
                         bytes.fromhex(row["blob_sha256"]))
        conflicts = []
        merged = dict(existing)          # installed-priority candidate
        merged_batch = dict(existing)    # full-4x candidate for Root review
        added = 0
        for key in sorted(ours):
            if key in merged:
                if merged[key] != ours[key]:
                    logical_w, logical_h, installed_w, installed_h = struct.unpack_from("<4I", merged[key], 32)
                    batch_w, batch_h = struct.unpack_from("<4I", ours[key], 32)[2:4]
                    conflicts.append(dict(
                        source_key=key,
                        logical=[logical_w, logical_h],
                        installed_blob_sha256=merged[key][48:80].hex(),
                        batch_blob_sha256=ours[key][48:80].hex(),
                        installed_physical=[installed_w, installed_h],
                        batch_physical=[batch_w, batch_h],
                        resolution="both candidates provided: installed-priority keeps the installed "
                                   "entry; merged-4x-priority uses the batch 4x entry"))
                merged_batch[key] = ours[key]
                continue
            merged[key] = ours[key]
            merged_batch[key] = ours[key]
            added += 1
        total = len(merged)
        if total > MAX_INDEX_ENTRIES or len(merged_batch) != total:
            raise RuntimeError("merged index count %d/%d exceeds adapter cap %d" %
                               (total, len(merged_batch), MAX_INDEX_ENTRIES))
        merged_dir = self.out_root / "merged/res/qqt-hd"
        merged_dir.mkdir(parents=True, exist_ok=True)
        merged_path = merged_dir / "index.bin"
        merged_bytes = INDEX_MAGIC + struct.pack("<I", total) + b"".join(
            merged[key] for key in sorted(merged))
        merged_path.write_bytes(merged_bytes)
        priority_dir = self.out_root / "merged-4x-priority/res/qqt-hd"
        priority_dir.mkdir(parents=True, exist_ok=True)
        priority_path = priority_dir / "index.bin"
        priority_bytes = INDEX_MAGIC + struct.pack("<I", total) + b"".join(
            merged_batch[key] for key in sorted(merged_batch))
        priority_path.write_bytes(priority_bytes)
        installed_factors = Counter()
        for conflict in conflicts:
            logical_w, logical_h = conflict["logical"]
            installed_w, installed_h = conflict["installed_physical"]
            installed_factors[(installed_w // logical_w if logical_w else 0,
                               installed_h // logical_h if logical_h else 0)] += 1
        report = dict(
            installed_index=str(existing_path), installed_sha256=existing_sha,
            installed_count=count, batch_count=len(ours), added=added,
            total=total, adapter_cap=MAX_INDEX_ENTRIES,
            merged_index=str(merged_path), merged_sha256=sha256_bytes(merged_bytes),
            conflict_count=len(conflicts),
            conflicts=conflicts,
            installed_physical_scale_of_conflicts={
                "%dx%d" % scale: number for scale, number in sorted(installed_factors.items())},
            merged_4x_priority_index=str(priority_path),
            merged_4x_priority_sha256=sha256_bytes(priority_bytes),
            preferred_for_full_4x=str(priority_path),
            note="Both candidates keep every installed key and every batch key. The installed-"
                 "priority candidate retains installed entries for conflicting source keys; the "
                 "merged-4x-priority candidate uses the batch 4x entries there. Conflicts are "
                 "listed for Root review; installing either candidate requires the matching "
                 "installed pixel files plus this batch's payload.")
        write_json(self.out_root / "merged/merge-report.json", report)
        self.log("merged index candidates: %d total (%d added), conflicts=%d; "
                 "installed-priority=%s 4x-priority=%s" %
                 (total, added, len(conflicts), report["merged_sha256"],
                  report["merged_4x_priority_sha256"]))
        return report

    # -- verification ------------------------------------------------------
    def verify(self):
        result = dict(index_sha256=self.index_sha, index_count=self.index_count,
                      index_records_verified=0, blobs_verified=0, blob_bytes=0,
                      aliases_verified=0, null_frames=0, zero_size_frames=0,
                      upload_frames=0, source_files_rechecked=0, source_sha_mismatch=0,
                      pilot_png_matches=None, synthetic_color_check=None,
                      reference_bridge_check=None, errors=[])
        data = self.index_path.read_bytes()
        if data[:8] != INDEX_MAGIC:
            result["errors"].append("batch index magic")
        count = struct.unpack_from("<I", data, 8)[0]
        if len(data) != 12 + count * INDEX_RECORD_BYTES:
            result["errors"].append("batch index length")
        seen = set()
        index_entries = {}
        for index in range(count):
            entry = data[12 + index * INDEX_RECORD_BYTES:12 + (index + 1) * INDEX_RECORD_BYTES]
            key = entry[:32].hex()
            if key in seen:
                result["errors"].append("duplicate index key %s" % key)
            seen.add(key)
            logical_w, logical_h, width, height = struct.unpack_from("<4I", entry, 32)
            blob_sha = entry[48:80].hex()
            if (width, height) != (logical_w * FACTOR, logical_h * FACTOR):
                result["errors"].append("index is not 4x for %s" % key)
            index_entries[key] = entry
        for key, meta in sorted(self.keys.items()):
            if key not in self.completed:
                continue
            entry = index_entries.get(key)
            if not entry:
                result["errors"].append("completed key absent from index: %s" % key)
                continue
            blob_sha = entry[48:80].hex()
            blob = self.pixel_dir / (blob_sha + ".bin")
            try:
                header = read_blob_header(blob, meta["physical_width"], meta["physical_height"])
                if sha256_file(blob) != blob_sha:
                    result["errors"].append("blob digest mismatch: %s" % key)
            except (OSError, ValueError) as exc:
                result["errors"].append("%s: %s" % (key, exc))
                continue
            result["blobs_verified"] += 1
            result["blob_bytes"] += header["bytes"]
            result["index_records_verified"] += 1
        for alias in self.aliases:
            if alias["status"] == "upload":
                result["upload_frames"] += 1
                if alias["source_key"] not in self.completed:
                    result["errors"].append("frame mapped to missing blob: %s/%d" %
                                            (alias["resource"], alias["frame"]))
                else:
                    alias["hd_blob_sha256"] = self.state[alias["source_key"]]["blob_sha256"]
                    result["aliases_verified"] += 1
            elif alias["status"] == "null_frame":
                result["null_frames"] += 1
            elif alias["status"] == "zero_size_frame":
                result["zero_size_frames"] += 1
        for resource in self.resources_expected:
            try:
                data, kind, _ = self.fs.read(resource)
            except Exception as exc:  # noqa: BLE001
                result["errors"].append("re-read failed %s: %s" % (resource, exc))
                continue
            if sha256_bytes(data) != self.inventory[resource]["sha256"]:
                result["source_sha_mismatch"] += 1
                result["errors"].append("source SHA changed: %s" % resource)
            result["source_files_rechecked"] += 1
        result.update(self.self_checks())
        self.verification = result
        self.log("verification: blobs=%d aliases=%d upload=%d null=%d zero=%d errors=%d" %
                 (result["blobs_verified"], result["aliases_verified"],
                  result["upload_frames"], result["null_frames"], result["zero_size_frames"],
                  len(result["errors"])))
        return result

    def self_checks(self):
        checks = {}
        # 1. mode-3 decode equals the reviewed pilot native PNGs pixel for pixel.
        pilot = self.repo / "assets/art/character-monster-redraw/pilot-20261107/source"
        matches = {}
        for name in ("cloth18502", "cloth18503"):
            png_path = pilot / ("%s-stand-f00-native.png" % name)
            resource = "object/cloth/%s_stand.img" % name
            if not png_path.is_file() or resource not in self.effective:
                matches[name] = "unavailable"
                continue
            data, _, _ = self.fs.read(resource)
            frame = parse_dimg(data)["frames"][0]
            bgra, _ = decode_bgra(frame)
            decoded = Image.frombytes("RGBA", (frame["width"], frame["height"]), bgra, "raw", "BGRA")
            reference = Image.open(png_path).convert("RGBA")
            same = (decoded.size == reference.size and
                    np.array_equal(np.asarray(decoded), np.asarray(reference)))
            matches[name] = dict(equal=bool(same), size=list(decoded.size),
                                 png_sha256=sha256_file(png_path))
        checks["pilot_png_matches"] = matches
        # 2. synthetic color/alpha order through the fresh bridge.
        sw = sh = 16
        quadrants = {  # solid BGRA quadrants: interior blocks must survive xBRZ unchanged
            (0, 0): (12, 34, 56, 255), (1, 0): (200, 100, 50, 255),
            (0, 1): (3, 250, 7, 255), (1, 1): (250, 5, 200, 128),
        }
        pixels_source = np.empty((sh, sw, 4), np.uint8)
        for (qx, qy), color in quadrants.items():
            pixels_source[qy * 8:(qy + 1) * 8, qx * 8:(qx + 1) * 8] = color
        # A hidden-RGB probe: alpha 0 must leave the payload with RGB 0.
        pixels_source[7:9, 7:9] = (99, 88, 77, 0)
        synthetic = pixels_source.tobytes()
        raw = self.work / "selftest-color.raw"
        out = self.work / "out/selftest-color.bin"
        raw.write_bytes(struct.pack("<II", sw, sh) + synthetic)
        job = self.work / "selftest.job"
        job.write_text("selftest-color.raw out/selftest-color.bin\n", encoding="ascii")
        proc = subprocess.run([self.tool["exe"], job.name], cwd=str(self.work),
                              capture_output=True, text=True)
        if proc.returncode == 0:
            blob = out.read_bytes()
            header = read_blob_header(out, sw * FACTOR, sh * FACTOR)
            # Solid runs must preserve BGRA order; sample the first pixel of each
            # source cell where xBRZ has no gradient.
            pixels = np.frombuffer(blob[16:], np.uint8).reshape(sh * FACTOR, sw * FACTOR, 4)
            source = pixels_source
            samples = [(2, 2), (13, 2), (2, 13), (13, 13)]
            sample_ok = all(tuple(pixels[y * FACTOR + 1, x * FACTOR + 1]) == tuple(source[y, x])
                            for x, y in samples)
            hidden = pixels[:, :, 3] == 0
            hidden_ok = bool(hidden.any() and not np.any(pixels[hidden][:, :3]))
            passed = bool(sample_ok and hidden_ok and header["width"] == sw * FACTOR and
                          header["height"] == sh * FACTOR)
            checks["synthetic_color_check"] = dict(passed=passed, header=header,
                                                   samples_ok=bool(sample_ok),
                                                   hidden_rgb_zeroed=hidden_ok,
                                                   bridge_stdout=proc.stdout.strip())
        else:
            checks["synthetic_color_check"] = dict(passed=False, exit=proc.returncode,
                                                   stderr=proc.stderr.strip())
        # 3. Byte-identical pixels against the reviewed pilot bridge on one real plane.
        reference_exe = self.args.reference_bridge
        reference = Path(reference_exe) if reference_exe else DEFAULT_REFERENCE_BRIDGE
        pilot_key = next((key for key, meta in self.keys.items()
                          if meta["width"] == 82 and meta["height"] == 68 and meta["mode"] == 3), None)
        if reference.is_file() and pilot_key:
            ref_in = self.work / "ref-in.raw"
            ref_out = self.work / "ref-out.raw"
            shutil.copyfile(self.work / "in" / (pilot_key + ".raw"), ref_in)
            subprocess.run([str(reference), str(FACTOR), ref_in.name, ref_out.name],
                           cwd=str(self.work), capture_output=True, text=True)
            new_blob = self.pixel_dir / (self.state[pilot_key]["blob_sha256"] + ".bin")
            if ref_out.is_file():
                ref_bytes = ref_out.read_bytes()
                new_bytes = new_blob.read_bytes()[16:]
                # The reference bridge keeps RGB under alpha 0; only those hidden
                # bytes may differ after canonicalization.
                ref_pixels = np.frombuffer(ref_bytes[8:], np.uint8).reshape(-1, 4).copy()
                new_pixels = np.frombuffer(new_bytes, np.uint8).reshape(-1, 4)
                visible_ref = ref_pixels.copy()
                visible_ref[visible_ref[:, 3] == 0, :3] = 0
                checks["reference_bridge_check"] = dict(
                    reference_exe=str(reference),
                    reference_sha256=sha256_file(reference),
                    source_key=pilot_key,
                    visible_equal=bool(np.array_equal(visible_ref, new_pixels)),
                    hidden_rgb_normalized_only=bool(np.array_equal(ref_pixels[:, 3],
                                                                  new_pixels[:, 3])))
        checks["note"] = ("Pixel/byte checks are structural and tool-equivalence checks; they are "
                          "not in-game acceptance and not full per-frame human review.")
        return checks

    # -- reports -----------------------------------------------------------
    def write_reports(self, archive_sha, package_sha, merge_report):
        status_counts = Counter()
        for resource in self.resources:
            status_counts["parsed"] += 1
        for _ in self.parse_errors:
            status_counts["parse_error"] += 1
        self.aliases.sort(key=lambda a: (a["resource"], a["frame"]))
        self.resources.sort(key=lambda r: r["resource"])
        frame_doc = dict(
            header=dict(format="qqt-character-xbrz4-frames-v1", factor=FACTOR,
                        source_key_magic=SOURCE_KEY_MAGIC.decode("ascii"),
                        model_receipt=MODEL_RECEIPT,
                        algorithm="upstream xBRZ factor 4, ColorFormat::ARGB, defaults",
                        upstream="atheros/xbrzscale @ a2d8dce723e8fab548bf8460b46eeebfc64abca6",
                        bridge_sha256=self.tool["source"]["bridge"]["sha256"],
                        xbrz_cpp_sha256=self.tool["source"]["xbrz_cpp"]["sha256"],
                        tool_exe_sha256=self.tool["exe_sha256"],
                        client_index_sha256=archive_sha,
                        client_package_sha256=package_sha,
                        alpha_canonicalization="payload BGRA RGB zeroed only where A==0; "
                                               "visible RGBA unchanged",
                        installed=False, art_accepted=False),
            frames=self.aliases,
            resources=self.resources,
            keys=[dict(source_key=key, mode=meta["mode"], width=meta["width"],
                       height=meta["height"], physical_width=meta["physical_width"],
                       physical_height=meta["physical_height"],
                       blob_sha256=self.state[key]["blob_sha256"] if key in self.state else None,
                       zeroed_hidden_rgb_pixels=self.state[key].get("zeroed_hidden_rgb_pixels")
                       if key in self.state else None)
                  for key, meta in sorted(self.keys.items())],
        )
        frames_file = write_stable_gzip(self.out_root.parent / "character-xbrz4-frames.json.gz", frame_doc)
        manifest = dict(
            task="character/monster full-set xBRZ 4x HD sidecars",
            model_receipt=MODEL_RECEIPT,
            generated_utc=time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
            stage="staged_not_installed", art_accepted=False, installed=False,
            game_verified=False,
            native_anomaly_acceptance="all 91 previously anomalous resources accepted by the pinned "
                                       "native DIMG loader probe; see residual_review",
            client=dict(root=str(self.client), read_only=True,
                        object_idx_sha256=archive_sha, object_pkg_sha256=package_sha,
                        loose_precedence=True, case_normalized=True),
            algorithm=dict(name="xBRZ", factor=FACTOR,
                           color_format="ARGB (BGRA bytes on little endian)",
                           upstream="atheros/xbrzscale @ a2d8dce723e8fab548bf8460b46eeebfc64abca6",
                           upstream_unchanged=True,
                           alpha="native xBRZ alpha, no bicubic re-alpha, no sharpen/redraw/denoise",
                           input="<u32 w><u32 h><w*h BGRA>", output="QTHDPIX1 <4w,4h> BGRA"),
            tool=dict(compiler=str(COMPILER), compiler_sha256=self.tool.get("compiler_sha256"),
                      exe=str(self.tool["exe"]), exe_sha256=self.tool["exe_sha256"],
                      source=self.tool["source"], command=self.tool.get("command"),
                      job_protocol="ASCII relative in/out lines; one process per shard; cwd=build work"),
            source=dict(effective_resources=len(self.resources_expected),
                        parsed_resources=len(self.resources),
                        parse_errors=len(self.parse_errors),
                        total_frames=len(self.aliases),
                        upload_frames=sum(1 for a in self.aliases if a["status"] == "upload"),
                        null_frames=sum(1 for a in self.aliases if a["status"] == "null_frame"),
                        zero_size_frames=sum(1 for a in self.aliases if a["status"] == "zero_size_frame"),
                        unique_source_planes=len(self.keys)),
            payload=dict(index_bin=str(self.index_path), index_sha256=self.index_sha,
                         index_records=self.index_count, adapter_cap=MAX_INDEX_ENTRIES,
                         pixel_dir=str(self.pixel_dir),
                         blob_count=len({row["blob_sha256"] for key, row in self.state.items()
                                         if key in self.completed}),
                         blob_bytes=sum((self.pixel_dir / (sha + ".bin")).stat().st_size
                                        for sha in {row["blob_sha256"] for key, row in self.state.items()
                                                    if key in self.completed}
                                        if (self.pixel_dir / (sha + ".bin")).is_file()),
                         frames_file=frames_file),
            merge=merge_report,
            pending=dict(
                missing_source_keys=self.missing_keys,
                parse_errors=self.parse_errors,
                job_errors=self.job_errors,
                unexplained_missing=len(self.missing_keys) + len(self.parse_errors) + len(self.job_errors),
            ),
            residual_review=self.anomalies,
            native_probe=self.native_probe,
            verification=self.verification,
            limitations=[
                "Staged payload only; nothing was installed or deployed.",
                "No Client.exe page, hit-area, animation or reset verification was run.",
                "Contact sheets/GIFs are structural previews, not full visual or in-game acceptance.",
                "Trailing bytes after the declared DIMG frame table are native-ignored and preserved "
                "in the original files; they are recorded, not parsed as frames.",
                "All-zero descriptor frames are preserved with no upload; the pinned native loader "
                "probe accepted their zero-byte packed plane. Trailing bytes stay in the original "
                "files and are never parsed as frames.",
            ],
        )
        manifest["complete"] = (manifest["pending"]["unexplained_missing"] == 0)
        manifest_path = self.out_root / "manifest.json"
        write_json(manifest_path, manifest)
        write_json(self.audit_root / "manifest-copy.json", manifest)
        self.log("manifest: %s complete=%s" % (manifest_path, manifest["complete"]))
        return manifest

    # -- previews ----------------------------------------------------------
    def render_previews(self):
        preview = self.out_root / "preview"
        preview.mkdir(parents=True, exist_ok=True)
        specs = []
        if all(("object/%s/%s_stand.img" % (group, name)) in self.effective
               for group, name in (("npack", "npack10101"), ("foot", "foot1"), ("leg", "leg10101"),
                                   ("body", "body1"), ("cloth", "cloth10101"),
                                   ("head", "head1"), ("face", "face10101"), ("hair", "hair10101"))):
            specs.append(dict(name="player1-layered-stand", layers=[
                "object/npack/npack10101_stand.img", "object/foot/foot1_stand.img",
                "object/leg/leg10101_stand.img", "object/body/body1_stand.img",
                "object/cloth/cloth10101_stand.img", "object/head/head1_stand.img",
                "object/face/face10101_stand.img", "object/hair/hair10101_stand.img"],
                canvas=100, label="player1 layered stand (native layer order)"))
            walk_layers = [layer.replace("_stand.img", "_walk.img") for layer in specs[-1]["layers"]]
            if all(layer in self.effective for layer in walk_layers):
                specs.append(dict(name="player1-layered-walk", layers=walk_layers,
                                  canvas=100, label="player1 layered walk (native layer order)"))
        for resource in ("object/cloth/cloth18502_stand.img", "object/cloth/cloth18503_stand.img",
                         "object/pet/pet107_stand.img", "object/pet/pet108_stand.img",
                         "object/cloth/cloth18605_walk.img", "object/cloth/cloth18606_walk.img"):
            if resource in self.effective:
                specs.append(dict(name=resource.split("/")[-1].replace(".img", ""),
                                  layers=[resource], canvas=None,
                                  label=resource + " (all frames)"))
        written = []
        for spec in specs:
            try:
                written.extend(self._render_spec(spec, preview))
            except Exception as exc:  # noqa: BLE001 - preview failure is reported, not hidden
                self.log("PREVIEW ERROR %s: %s" % (spec["name"], exc))
                self.anomalies.append(dict(kind="preview_failed", resource=spec["name"],
                                           error=str(exc)))
        self.log("previews written: %d" % len(written))
        return written

    def _load_hd_frame(self, resource: str, direction: int, frame_in_direction: int):
        data, _, _ = self.fs.read(resource)
        document = parse_dimg(data)
        if document["per_direction"] == 1:
            # A one-frame-per-direction part is reused for every body frame of
            # that direction (e.g. cap/head layers over a walk cycle).
            index = min(direction, document["directions"] - 1)
        else:
            index = (min(direction, document["directions"] - 1) * document["per_direction"] +
                     min(frame_in_direction, document["per_direction"] - 1))
        if index >= document["count"]:
            index = document["count"] - 1
        frame = document["frames"][index]
        if frame["kind"] != "image":
            return None
        key = source_key(frame)
        row = self.state.get(key)
        if not row:
            return None
        blob = self.pixel_dir / (row["blob_sha256"] + ".bin")
        width, height = row["physical_width"], row["physical_height"]
        img = Image.frombytes("RGBA", (width, height), blob.read_bytes()[16:], "raw", "BGRA")
        return img, frame, document

    def _checker(self, size, cell=8):
        img = Image.new("RGBA", size, (238, 240, 242, 255))
        draw = ImageDraw.Draw(img)
        for y in range(0, size[1], cell):
            for x in range(0, size[0], cell):
                if ((x // cell) + (y // cell)) % 2:
                    draw.rectangle([x, y, x + cell - 1, y + cell - 1], fill=(218, 222, 228, 255))
        return img

    def _render_spec(self, spec, preview: Path):
        written = []
        layers = spec["layers"]
        data0, _, _ = self.fs.read(layers[0])
        doc0 = parse_dimg(data0)
        directions, per_direction = doc0["directions"], doc0["per_direction"]
        canvas = spec["canvas"] or max(doc0["canvas"][2], doc0["canvas"][3]) or max(
            f["width"] for f in doc0["frames"] if f["kind"] == "image")
        cell_w, cell_h = canvas * FACTOR, canvas * FACTOR
        label_h = 18
        sheet = Image.new("RGBA", (cell_w * per_direction + 8, (cell_h + label_h) * directions + 8),
                          (255, 255, 255, 255))
        draw = ImageDraw.Draw(sheet)
        for direction in range(directions):
            for frame_index in range(per_direction):
                composed = Image.new("RGBA", (cell_w, cell_h), (0, 0, 0, 0))
                used = 0
                for layer in layers:
                    loaded = self._load_hd_frame(layer, direction, frame_index)
                    if loaded is None:
                        continue
                    image, frame, document = loaded
                    # Large monsters store a signed canvas origin; normalize the
                    # preview placement by that origin so the sheet is not clipped.
                    origin_x = min(0, signed32(document["canvas"][0]))
                    origin_y = min(0, signed32(document["canvas"][1]))
                    x = (signed32(frame["x"]) - origin_x) * FACTOR
                    y = (signed32(frame["y"]) - origin_y) * FACTOR
                    if x < 0 or y < 0 or x + image.width > cell_w or y + image.height > cell_h:
                        raise ValueError("frame outside canvas for %s d%d f%d" %
                                         (layer, direction, frame_index))
                    composed.alpha_composite(image, (x, y))
                    used += 1
                if not used:
                    raise ValueError("no HD layer rendered for %s d%d f%d" %
                                     (spec["name"], direction, frame_index))
                cell = self._checker((cell_w, cell_h))
                cell.alpha_composite(composed)
                ox = 4 + frame_index * cell_w
                oy = 4 + direction * (cell_h + label_h)
                sheet.alpha_composite(cell, (ox, oy))
                draw.text((ox + 2, oy + cell_h + 2), "%s d%d f%d" %
                          (spec["name"], direction, frame_index), fill=(20, 20, 20, 255))
        sheet_path = preview / (spec["name"] + "-contact4x.png")
        sheet.convert("RGB").save(sheet_path, format="PNG", compress_level=9)
        written.append(sheet_path)
        frames = []
        for frame_index in range(per_direction):
            composed = Image.new("RGBA", (cell_w, cell_h), (0, 0, 0, 0))
            for layer in layers:
                loaded = self._load_hd_frame(layer, 0, frame_index)
                if loaded is None:
                    continue
                image, frame, document = loaded
                origin_x = min(0, signed32(document["canvas"][0]))
                origin_y = min(0, signed32(document["canvas"][1]))
                composed.alpha_composite(
                    image, ((signed32(frame["x"]) - origin_x) * FACTOR,
                            (signed32(frame["y"]) - origin_y) * FACTOR))
            backdrop = self._checker((cell_w, cell_h))
            backdrop.alpha_composite(composed)
            frames.append(backdrop.convert("RGB"))
        if len(frames) > 1:
            gif_path = preview / (spec["name"] + "-dir0-4x.gif")
            frames[0].save(gif_path, save_all=True, append_images=frames[1:], duration=120, loop=0)
            written.append(gif_path)
        return written


# ---------------------------------------------------------------------------
# CLI
# ---------------------------------------------------------------------------

def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__,
                                     formatter_class=argparse.RawDescriptionHelpFormatter)
    root = Path(__file__).resolve().parents[1]
    parser.add_argument("--client-root", type=Path, default=DEFAULT_CLIENT)
    parser.add_argument("--repo-root", type=Path, default=root)
    parser.add_argument("--out-root", type=Path, default=root.parent / "staging/character-xbrz4")
    parser.add_argument("--build-root", type=Path, default=root.parent / "build-xbrz")
    parser.add_argument("--audit-root", type=Path, default=root.parent / "audit/deepseek/character-xbrz")
    parser.add_argument("--inventory", type=Path, default=root.parent / "audit/ROOT-INVENTORY.json")
    parser.add_argument("--native-anomaly", type=Path,
                        default=root.parent / "audit/NATIVE-ANOMALY-ALL.json")
    parser.add_argument("--upstream", type=Path, default=DEFAULT_UPSTREAM)
    parser.add_argument("--reference-bridge", type=Path, default=DEFAULT_REFERENCE_BRIDGE)
    parser.add_argument("--existing-index", type=Path,
                        default=DEFAULT_CLIENT / "res/qqt-hd/index.bin")
    parser.add_argument("--existing-index-sha", default=None)
    parser.add_argument("--shards", type=int, default=4)
    parser.add_argument("--limit-resources", type=int, default=None)
    parser.add_argument("--allow-pending", action="store_true")
    parser.add_argument("--rebuild-tool", action="store_true")
    parser.add_argument("--skip-previews", action="store_true")
    parser.add_argument("--plan-only", action="store_true")
    args = parser.parse_args(argv)
    args.repo_root = args.repo_root.resolve()
    args.client_root = args.client_root.resolve()
    args.out_root = args.out_root.resolve()
    args.build_root = args.build_root.resolve()
    args.audit_root = args.audit_root.resolve()
    builder = Builder(args)
    builder.audit_root.mkdir(parents=True, exist_ok=True)
    (builder.audit_root / "build.log").write_text("", encoding="utf-8")
    builder.tool = build_bridge(builder.script_dir, args.upstream.resolve(),
                                args.build_root / "tool", args.rebuild_tool)
    builder.log("bridge: %s sha=%s" % (builder.tool["exe"], builder.tool["exe_sha256"]))
    try:
        builder.native_anomaly_evidence = {}
        builder.native_probe = None
        if args.native_anomaly.is_file():
            probe = json.loads(args.native_anomaly.read_text(encoding="utf-8"))
            builder.native_probe = dict(file=str(args.native_anomaly),
                                        scope=probe.get("scope"),
                                        pinned_client_sha256=probe.get("pinned_client_sha256"),
                                        passed=probe.get("passed"), failed=probe.get("failed"),
                                        installed_client_decoder_code_comparison=probe.get(
                                            "installed_client_decoder_code_comparison"))
            for row in probe.get("resources", []):
                if row.get("native_accepted") and row.get("resource"):
                    builder.native_anomaly_evidence[normalize_resource(row["resource"])] = dict(
                        accepted=True, all_native_planes_equal=row.get("all_native_planes_equal"),
                        count=row.get("count"), null_frames=row.get("null_frames"),
                        zero_size_frames=row.get("zero_size_frames"),
                        bytes=row.get("bytes"), consumed=row.get("consumed"),
                        trailing_bytes=row.get("trailing_bytes"), sha256=row.get("sha256"),
                        probe=str(args.native_anomaly))
        archive_sha, package_sha = builder.discover()
        if args.plan_only:
            builder.log("plan only: %d resources" % len(builder.resources_expected))
            return 0
        builder.parse_resources()
        if not builder.keys:
            raise RuntimeError("no unique source planes decoded")
        builder.load_state()
        builder.run_xbrz()
        builder.build_index()
        merge_report = builder.merge_index()
        builder.verification = {}
        builder.verification = builder.verify()
        if not args.skip_previews:
            builder.render_previews()
        manifest = builder.write_reports(archive_sha, package_sha, merge_report)
        if manifest["verification"]["errors"]:
            builder.log("verification errors: %s" %
                        json.dumps(manifest["verification"]["errors"][:10]))
            return 2
        return 0
    except Exception as exc:  # noqa: BLE001
        builder.log("FATAL: %s" % exc)
        import traceback
        traceback.print_exc()
        return 1


if __name__ == "__main__":
    sys.exit(main())

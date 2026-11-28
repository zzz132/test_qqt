"""Rebuild the reviewed character/monster masters from the retail DIMG inputs."""
import gzip
import hashlib
import importlib.util
import json
from pathlib import Path
import shutil
import struct
import subprocess
import zlib


def rebuild(client, work, compiler, reference_rows, make_plane):
    scripts = Path(__file__).resolve().parent
    spec = importlib.util.spec_from_file_location("qqt_art", scripts / "build-character-xbrz-hd.py")
    art = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(art)
    sources = scripts.parent / "assets/art/character-monster-hd/xbrz4-20261108"
    manifest = json.loads(gzip.decompress((sources / "frames.json.gz").read_bytes()))
    expected = {row["source_key"]: row for row in manifest["keys"]}
    archive = art.ObjectArchive(client)
    pixels = work / "pixels"
    pixels.mkdir()
    output = work / "masters"
    output.mkdir()
    tools = scripts / "art-upscale-xbrz"
    binary = work / "xbrz-batch.exe"
    compiler = compiler or shutil.which("i686-w64-mingw32-clang++") or shutil.which("clang++") or shutil.which("g++")
    if not compiler:
        raise ValueError("Set QQT_SCALE_CXX or pass --compiler for the offline xBRZ build")
    subprocess.run([compiler, "-std=c++17", "-O2", "-static", "-I", tools / "upstream",
                    tools / "xbrz_raw_batch.cpp", tools / "upstream/xbrz.cpp", "-o", binary], check=True)
    jobs = []
    seen = set()
    for resource in manifest["resources"]:
        name = resource["resource"]
        pinned = sources.parent / "formal-masters/originals" / (resource["source_sha256"] + ".img")
        data = pinned.read_bytes() if pinned.is_file() else archive.read(name)[0]
        if hashlib.sha256(data).hexdigest() != resource["source_sha256"]:
            # Later loose overrides can legitimately replace this sprite.
            # Use its frozen archive version only to reconstruct the approved source key.
            offset, length, compressed, _ = archive.entries[name]
            data = zlib.decompress(archive.package[offset:offset + compressed])
            if len(data) != length or hashlib.sha256(data).hexdigest() != resource["source_sha256"]:
                raise ValueError(f"Missing reviewed retail artwork: {name}")
        for frame in art.parse_dimg(data)["frames"]:
            if frame["kind"] != "image":
                continue
            key = art.source_key(frame)
            if key in seen:
                continue
            seen.add(key)
            row = expected[key]
            digest = row["blob_sha256"]
            raw = work / (digest + ".raw")
            if raw.exists():
                continue
            raw.write_bytes(struct.pack("<II", frame["width"], frame["height"]) + art.decode_bgra(frame)[0])
            jobs.append(f"{raw.name} pixels/{digest}.bin\n")
    if seen != set(expected):
        raise ValueError("The retail inputs do not cover the approved character and monster frames")
    (work / "jobs.txt").write_text("".join(jobs), encoding="ascii")
    subprocess.run([binary, "jobs.txt"], check=True, cwd=work)
    for key, row in expected.items():
        w, h, W, H, target = reference_rows[bytes.fromhex(key)]
        dst = output / (target.hex() + ".bin")
        if dst.exists():
            continue
        token = (bytes.fromhex(row["blob_sha256"]), w, h, row["physical_width"], row["physical_height"], False)
        data, size, digest = make_plane(work, token)
        if size != (W, H) or digest != target:
            raise ValueError(f"Rebuilt master differs from the reviewed pixels: {key}")
        dst.write_bytes(data)
    return output

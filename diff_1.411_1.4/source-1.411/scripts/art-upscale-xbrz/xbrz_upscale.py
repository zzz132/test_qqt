#!/usr/bin/env python3
"""Local xBRZ 4x lab driver (not installed, not a neural model).

Calls xbrz-raw.exe (upstream xBRZ + raw byte bridge) once per input at 4x,
derives 2x with Pillow RGBA Lanczos, and writes an alpha-control variant whose
colors come from xBRZ while alpha is the original channel upscaled once with
BICUBIC 4x. Defaults stay inside this lab; no client/install paths are touched.
"""
import argparse
import hashlib
import json
import struct
import subprocess
import sys
import time
from pathlib import Path
from PIL import Image

REPO = Path(__file__).resolve().parents[2]
LAB = (REPO.parent / "xbrz-lab").resolve()
EXE = LAB / "xbrz-raw.exe"
WORK = LAB / "work"
DEFAULT_SRC = (REPO / "assets/art/character-monster-redraw/pilot-20261107/source").resolve()
DEFAULT_OUT = (LAB / "output").resolve()
INPUTS = [
    "player1-composite-crop.png",
    "cloth18502-stand-f00-native.png",
    "cloth18503-stand-f00-native.png",
]
# Character canvas shots: sprite pasted at fixed offsets, never recentered/rescaled.
CANVAS = {
    "player1-composite-crop": {"factor": 4, "canvas": (400, 400), "offset": (108, 84)},
    "player1-composite-crop_2x": {"factor": 2, "canvas": (200, 200), "offset": (54, 42)},
}
ALGORITHM = "xBRZ; not a neural model; no redraw"
COMPILE_CMD = (
    "E:/Tools/llvm-mingw-20260922-ucrt-x86_64/bin/i686-w64-mingw32-clang++.exe "
    "-O2 -std=c++17 -static -Iupstream/xbrz xbrz_raw_bridge.cpp upstream/xbrz/xbrz.cpp "
    "-o xbrz-raw.exe"
)


def sha256(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for chunk in iter(lambda: f.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def write_raw(img, path):
    """<u32 LE w><u32 LE h><w*h u32 LE ARGB>; Pillow BGRA bytes match ARGB on LE."""
    data = img.convert("RGBA").tobytes("raw", "BGRA")
    w, h = img.size
    path.write_bytes(struct.pack("<II", w, h) + data)
    return 8 + len(data)


def read_raw(path):
    blob = path.read_bytes()
    w, h = struct.unpack("<II", blob[:8])
    count = w * h * 4
    if len(blob) != 8 + count:
        raise RuntimeError(f"{path.name}: expected {8 + count} bytes, got {len(blob)}")
    return Image.frombytes("RGBA", (w, h), blob[8:], "raw", "BGRA")


def alpha_report(img, thresholds=(0, 8)):
    alpha = img.getchannel("A")
    hist = alpha.histogram()
    report = {
        "min": min(i for i, n in enumerate(hist) if n),
        "max": max(i for i, n in enumerate(hist) if n),
        "zero_px": hist[0],
        "opaque_px": hist[255],
        "partial_px": sum(hist[1:255]),
        "bbox_alpha_gt": {},
    }
    for t in thresholds:
        mask = alpha.point(lambda v, t=t: 255 if v > t else 0)
        box = mask.getbbox()
        report["bbox_alpha_gt"][str(t)] = list(box) if box else None
    return report


def save_png(img, path):
    img.convert("RGBA").save(path, format="PNG", compress_level=9)
    with Image.open(path) as check:
        check.verify()
    with Image.open(path) as check:
        if check.size != img.size or check.mode != "RGBA":
            raise RuntimeError(f"{path.name}: round-trip {check.mode} {check.size} != RGBA {img.size}")
    return {
        "file": path.name,
        "sha256": sha256(path),
        "size": list(img.size),
        "mode": "RGBA",
        "alpha": alpha_report(img),
    }


def run_xbrz(factor, img, tag, log):
    WORK.mkdir(exist_ok=True)
    rel_in = f"work/{tag}-{factor}x-in.raw"
    rel_out = f"work/{tag}-{factor}x-out.raw"
    in_bytes = write_raw(img, LAB / rel_in)
    cmd = [str(EXE), str(factor), rel_in, rel_out]
    started = time.time()
    proc = subprocess.run(cmd, cwd=str(LAB), capture_output=True, text=True)
    elapsed = time.time() - started
    log.append({
        "cmd": ["xbrz-raw.exe", str(factor), rel_in, rel_out],
        "exit": proc.returncode,
        "stdout": proc.stdout.strip(),
        "stderr": proc.stderr.strip(),
        "seconds": round(elapsed, 3),
        "input_raw_bytes": in_bytes,
    })
    if proc.returncode != 0:
        raise RuntimeError(f"xbrz-raw failed ({proc.returncode}): {proc.stderr.strip()}")
    out = read_raw(LAB / rel_out)
    if out.size != (img.width * factor, img.height * factor):
        raise RuntimeError(f"unexpected xbrz size {out.size} for {img.size} x{factor}")
    return out


def canvas_shot(img, size, offset):
    if img.size[0] + offset[0] > size[0] or img.size[1] + offset[1] > size[1]:
        raise RuntimeError(f"sprite {img.size} at {offset} does not fit canvas {size}")
    canvas = Image.new("RGBA", size, (0, 0, 0, 0))
    canvas.paste(img, offset)  # no resampling, no centering
    return canvas


def process(src_dir, out_dir):
    out_dir.mkdir(parents=True, exist_ok=True)
    log = []
    items = []
    for name in INPUTS:
        src = (src_dir / name).resolve()
        if not src.is_file():
            raise FileNotFoundError(f"missing source: {src}")
        tag = src.stem
        src_img = Image.open(src).convert("RGBA")
        t0 = time.time()
        x4 = run_xbrz(4, src_img, tag, log)
        x2 = x4.resize((src_img.width * 2, src_img.height * 2), Image.Resampling.LANCZOS)
        alpha4 = src_img.getchannel("A").resize(x4.size, Image.Resampling.BICUBIC)
        control = x4.copy()
        control.putalpha(alpha4)

        entry = {}
        entry["source"] = {"path": str(src), "sha256": sha256(src), "size": list(src_img.size)}
        entry["seconds_total"] = None
        entry["outputs"] = {
            "xbrz4x": {"method": "single upstream xBRZ 4x, ColorFormat::ARGB, defaults"},
            "xbrz2x_lanczos": {"method": "Pillow RGBA Lanczos from the xBRZ 4x result"},
            "xbrz4x_color_alpha_bicubic_control": {
                "method": "xBRZ 4x RGB, alpha = source alpha resized once BICUBIC 4x"},
        }
        entry["outputs"]["xbrz4x"].update(save_png(x4, out_dir / f"{tag}_xbrz4x.png"))
        entry["outputs"]["xbrz2x_lanczos"].update(
            save_png(x2, out_dir / f"{tag}_xbrz2x-lanczos.png"))
        entry["outputs"]["xbrz4x_color_alpha_bicubic_control"].update(
            save_png(control, out_dir / f"{tag}_xbrz4x-color-alpha-control-bicubic.png"))
        control2 = control.resize((src_img.width * 2, src_img.height * 2), Image.Resampling.LANCZOS)
        entry["outputs"]["xbrz2x_color_alpha_bicubic_control"] = {
            "method": "Pillow RGBA Lanczos from the 4x common-alpha control"}
        entry["outputs"]["xbrz2x_color_alpha_bicubic_control"].update(save_png(
            control2, out_dir / f"{tag}_xbrz2x-color-alpha-control-bicubic.png"))

        key4 = tag
        if key4 in CANVAS:
            cfg = CANVAS[key4]
            shot = canvas_shot(x4, cfg["canvas"], cfg["offset"])
            entry["outputs"]["canvas4x"] = {
                "method": f"xBRZ 4x pasted at {cfg['offset']} on 400x400, no recenter/resample"}
            entry["outputs"]["canvas4x"].update(save_png(
                shot, out_dir / f"{tag}_xbrz4x-canvas400x400@108,84.png"))
            entry["outputs"]["control_canvas4x"] = {
                "method": "Common-alpha 4x control pasted at the same fixed offset"}
            entry["outputs"]["control_canvas4x"].update(save_png(
                canvas_shot(control, cfg["canvas"], cfg["offset"]),
                out_dir / f"{tag}_xbrz4x-control-canvas400x400@108,84.png"))
        key2 = f"{tag}_2x"
        if key2 in CANVAS:
            cfg = CANVAS[key2]
            shot = canvas_shot(x2, cfg["canvas"], cfg["offset"])
            entry["outputs"]["canvas2x"] = {
                "method": f"2x Lanczos result pasted at {cfg['offset']} on 200x200, no recenter/resample"}
            entry["outputs"]["canvas2x"].update(save_png(
                shot, out_dir / f"{tag}_xbrz2x-canvas200x200@54,42.png"))
            entry["outputs"]["control_canvas2x"] = {
                "method": "Common-alpha 2x control pasted at the same fixed offset"}
            entry["outputs"]["control_canvas2x"].update(save_png(
                canvas_shot(control2, cfg["canvas"], cfg["offset"]),
                out_dir / f"{tag}_xbrz2x-control-canvas200x200@54,42.png"))

        entry["seconds_total"] = round(time.time() - t0, 3)
        items.append(entry)
        print(f"[ok] {name}: {src_img.size} -> x4 {x4.size}, x2 {x2.size}")

    manifest = {
        "generated_utc": time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime()),
        "algorithm": ALGORITHM,
        "art_accepted": False,
        "installed": False,
        "lab": str(LAB),
        "source_dir": str(src_dir),
        "out_dir": str(out_dir),
        "tool": {
            "exe": EXE.name,
            "exe_sha256": sha256(EXE),
            "bridge_source": "xbrz_raw_bridge.cpp",
            "bridge_sha256": sha256(LAB / "xbrz_raw_bridge.cpp"),
            "compile_command": COMPILE_CMD,
            "compiler": "i686-w64-mingw32-clang++ (llvm-mingw-20260922-ucrt-x86_64)",
            "static_runtime": True,
            "python": sys.version.split()[0],
            "pillow": Image.__version__,
            "driver": "xbrz_upscale.py",
            "reproduce": "python xbrz_upscale.py [--source-dir ABS] [--out-dir ABS]",
            "raw_format": "<u32 LE width><u32 LE height><w*h u32 LE ARGB (BGRA byte order)>",
            "upstream": {
                "repo": "https://github.com/atheros/xbrzscale",
                "commit": "a2d8dce723e8fab548bf8460b46eeebfc64abca6",
                "xbrz_cpp_sha256": sha256(LAB / "upstream/xbrz/xbrz.cpp"),
                "xbrz_h_sha256": sha256(LAB / "upstream/xbrz/xbrz.h"),
                "license": "LICENSE-xbrz.txt",
                "license_sha256": sha256(LAB / "LICENSE-xbrz.txt"),
            },
        },
        "settings": {
            "xbrz_factor": 4,
            "xbrz_color_format": "ARGB",
            "xbrz_config": "upstream defaults (ScalerCfg{})",
            "two_x_method": "Pillow RGBA Lanczos from xBRZ 4x",
            "control_method": "xBRZ 4x RGB + original alpha resized once BICUBIC 4x",
            "bbox_thresholds_note": "bbox covers pixels with alpha > t (t=0 or 8)",
            "canvas_shots": CANVAS,
        },
        "run_log": log,
        "items": items,
    }
    manifest_path = out_dir / "manifest.json"
    manifest_path.write_text(json.dumps(manifest, indent=2, ensure_ascii=False) + "\n", encoding="utf-8")
    (LAB / "run.log").write_text(
        "\n".join(f"$ xbrz-raw.exe {e['cmd'][1]} {e['cmd'][2]} {e['cmd'][3]} -> exit {e['exit']} "
                  f"({e['seconds']}s) {e['stdout']}" for e in log) + "\n", encoding="utf-8")
    return manifest, manifest_path


def main():
    global LAB, EXE, WORK
    ap = argparse.ArgumentParser(description="Local xBRZ 4x lab driver")
    ap.add_argument("--lab-dir", default=str(LAB), help="Local directory containing the compiled xBRZ tool and upstream source")
    ap.add_argument("--source-dir", default=str(DEFAULT_SRC))
    ap.add_argument("--out-dir", default=None)
    args = ap.parse_args()
    LAB = Path(args.lab_dir).resolve()
    EXE = LAB / "xbrz-raw.exe"
    WORK = LAB / "work"
    src_dir = Path(args.source_dir).resolve()
    out_dir = Path(args.out_dir).resolve() if args.out_dir else LAB / "output"
    if not EXE.is_file():
        sys.exit(f"missing {EXE}; build it first")
    manifest, manifest_path = process(src_dir, out_dir)
    print(f"manifest: {manifest_path}")
    print(f"algorithm: {manifest['algorithm']} | art_accepted=false installed=false")
    return 0


if __name__ == "__main__":
    sys.exit(main())

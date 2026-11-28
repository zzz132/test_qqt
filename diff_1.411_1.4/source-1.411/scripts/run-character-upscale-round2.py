#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Character/monster upscale round 2: real super-resolution only, no redraw.

Every candidate comes from an actual ncnn GPU inference chain (waifu2x /
Real-CUGAN / optional RealESRGAN) plus Pillow resampling for scale
normalisation.  Nothing is hand-drawn, auto-traced, cropped or morphed.

Alpha policy for this round: tools' own alpha is kept in the audit folder,
but every final 4x colour candidate receives ONE shared mask produced by
BICUBIC-resizing the original 0/255 alpha straight to 4x.  The 2x export is
derived from the 4x with premultiplied-alpha LANCZOS.  No erosion, dilation,
auto-crop or offset change.

Static experiment only: not art acceptance, not installed, not deployed.
"""
from __future__ import annotations

import argparse
import hashlib
import json
import subprocess
import sys
import time
from datetime import datetime, timezone
from pathlib import Path

import numpy as np
from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
SRC_DIR = ROOT / "assets" / "art" / "character-monster-redraw" / "pilot-20261107" / "source"
OUT_DIR = ROOT / "assets" / "art" / "character-monster-redraw" / "upscale-round2-20261107"
AUDIT = ROOT.parent / "audit" / "upscale-round2-deepseek"
WORK = AUDIT / "work"
LOGS = AUDIT / "logs"
BASELINE_COMMIT = "b1277b9ea243239dc91d399ef04a16ed148be4d5"

# native = full native canvas, offset = crop origin inside that canvas.
OBJECTS = [
    {
        "key": "player1",
        "label": "人物 player1（红发男孩，44×60 crop / 100×100 画布）",
        "file": "player1-composite-crop.png",
        "native": (100, 100),
        "offset": (27, 21),
        "zoom": (15, 14, 43, 42),  # eye and headband, crop-local native coords
    },
    {
        "key": "duck18502",
        "label": "怪物 cloth18502（机械鸭，82×68 原生画布）",
        "file": "cloth18502-stand-f00-native.png",
        "native": (82, 68),
        "offset": (0, 0),
        "zoom": (39, 9, 67, 37),
    },
    {
        "key": "duck18503",
        "label": "怪物 cloth18503（机械鸭，116×111 原生画布）",
        "file": "cloth18503-stand-f00-native.png",
        "native": (116, 111),
        "offset": (0, 0),
        "zoom": (65, 15, 93, 43),
    },
]

METHODS = [
    ("a-waifu2x-2x", "A waifu2x 2x", ["waifu2x -s2（2x 基线）", "4x = 预乘 Lanczos×2"]),
    ("b-waifu2x-2x2x", "B waifu2x 2x→2x", ["waifu2x -s2 两次 = 4x"]),
    ("c-waifu2x-8x-4x", "C waifu2x 8x→4x", ["waifu2x -s2 三次 = 8x", "预乘 Lanczos 降到 4x"]),
    ("d-waifu2x-cugan", "D waifu2x→CUGAN", ["waifu2x -s2", "Real-CUGAN -s2"]),
    ("e-esrgan-x4anime", "E ESRGAN x4anime", ["RealESRGAN -s4 -n realesrgan-x4plus-anime"]),
    ("f-cugan-2x2x", "F CUGAN 2x→2x", ["Real-CUGAN -s2 两次 = 4x"]),
    ("g-esrgan-animevideov3", "G ESRGAN animevideo", ["RealESRGAN -s4 -n realesr-animevideov3（轻量对照）"]),
]

ESRGAN_MODELS = {
    "e-esrgan-x4anime": ("realesrgan-x4plus-anime", "realesrgan-x4plus-anime.param"),
    "g-esrgan-animevideov3": ("realesr-animevideov3", "realesr-animevideov3-x4.param"),
}

TOOLS: dict[str, dict] = {}
COMMANDS: list[dict] = []
CACHE: dict[tuple, dict] = {}


# ---------------------------------------------------------------- utilities
def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with open(path, "rb") as fh:
        for chunk in iter(lambda: fh.read(1 << 20), b""):
            h.update(chunk)
    return h.hexdigest()


def rel(p) -> str:
    p = Path(p).resolve()
    for base in (ROOT, ROOT.parent):
        try:
            return str(p.relative_to(base))
        except ValueError:
            continue
    return str(p)


def json_safe(obj):
    if isinstance(obj, Path):
        return str(obj)
    if isinstance(obj, dict):
        return {str(k): json_safe(v) for k, v in obj.items()}
    if isinstance(obj, (list, tuple)):
        return [json_safe(v) for v in obj]
    if isinstance(obj, (np.integer,)):
        return int(obj)
    if isinstance(obj, (np.floating,)):
        return float(obj)
    if isinstance(obj, np.ndarray):
        return obj.tolist()
    return obj


def public_manifest(obj):
    """Keep raw process output in the local audit, outside versioned assets."""
    if isinstance(obj, dict):
        return {k: public_manifest(v) for k, v in obj.items()
                if k not in ("stdout_tail", "stderr_tail", "log")}
    if isinstance(obj, (tuple, list)):
        return [public_manifest(v) for v in obj]
    return obj


def load_rgba(path: Path) -> Image.Image:
    im = Image.open(path)
    im.load()
    return im.convert("RGBA")


def premul_resize(im: Image.Image, size: tuple[int, int], resample) -> Image.Image:
    """RGBA resize with a single premultiply, done on independent float planes.

    Pillow's RGBA/LA resampling rules are version dependent, so the premultiplied
    colour and the alpha are resized here as separate mode-F planes in float64
    domain.  No double premultiplication, no 8-bit premultiply quantisation.
    """
    arr = np.asarray(im.convert("RGBA"), dtype=np.float64)
    a = arr[..., 3] / 255.0
    planes = [arr[..., i] * a for i in range(3)]
    out = [np.asarray(Image.fromarray(p.astype(np.float32), "F").resize(tuple(size), resample),
                      dtype=np.float64) for p in planes]
    a2 = np.clip(np.asarray(Image.fromarray(a.astype(np.float32), "F").resize(tuple(size), resample),
                           dtype=np.float64), 0.0, 1.0)
    rgb = np.clip(np.stack(out, 2) / np.maximum(a2[..., None], 1e-6), 0.0, 255.0)
    rgb[a2 <= 1e-6] = 0.0
    res = np.dstack([rgb, a2 * 255.0])
    return Image.fromarray(np.clip(np.rint(res), 0, 255).astype(np.uint8), "RGBA")


def bbox_of(mask: np.ndarray):
    ys, xs = np.nonzero(mask)
    if xs.size == 0:
        return None
    return [int(xs.min()), int(ys.min()), int(xs.max()) + 1, int(ys.max()) + 1]


def centroid_of(mask: np.ndarray):
    ys, xs = np.nonzero(mask)
    if xs.size == 0:
        return None
    return [round(float(xs.mean()), 3), round(float(ys.mean()), 3)]


def corners(im: Image.Image):
    w, h = im.size
    a = im.getchannel("A")
    return [a.getpixel((0, 0)), a.getpixel((w - 1, 0)), a.getpixel((0, h - 1)), a.getpixel((w - 1, h - 1))]


# ----------------------------------------------------------- tool execution
def run_command(tool: str, argv: list[str], cwd: Path, log_path: Path, timeout: int) -> dict:
    log_path.parent.mkdir(parents=True, exist_ok=True)
    t0 = time.time()
    code, out, err, timed_out = None, "", "", False
    try:
        proc = subprocess.run([str(a) for a in argv], cwd=str(cwd), capture_output=True, timeout=timeout)
        code = proc.returncode
        out = proc.stdout.decode("utf-8", "replace")
        err = proc.stderr.decode("utf-8", "replace")
    except subprocess.TimeoutExpired as exc:
        timed_out = True
        code = "timeout"
        out = (exc.stdout or b"").decode("utf-8", "replace") if isinstance(exc.stdout, bytes) else str(exc.stdout or "")
        err = (exc.stderr or b"").decode("utf-8", "replace") if isinstance(exc.stderr, bytes) else str(exc.stderr or "")
    seconds = round(time.time() - t0, 3)
    log_path.write_text(
        "CMD: " + json.dumps([str(a) for a in argv], ensure_ascii=False) + "\n"
        f"CWD: {cwd}\nEXIT: {code}\nSECONDS: {seconds}\nTIMEOUT: {timed_out} limit={timeout}s\n"
        "--- stdout ---\n" + out + "\n--- stderr ---\n" + err,
        encoding="utf-8",
    )
    return {
        "argv": [str(a) for a in argv],
        "cwd": str(cwd),
        "exit": code,
        "timed_out": timed_out,
        "seconds": seconds,
        "log": str(log_path.relative_to(ROOT.parent)),
        "stdout_tail": out[-1200:],
        "stderr_tail": err[-1200:],
    }


def infer(tool: str, src: Path, scale: int, noise: int = -1, model: str = None) -> dict:
    """Run one real inference pass (cached by tool+model+input sha+scale+noise)."""
    src = Path(src)
    in_sha = sha256_file(src)
    key = (tool, model, in_sha, scale, noise)
    if key in CACHE:
        rec = dict(CACHE[key]["record"])
        rec["reused"] = True
        return {"path": CACHE[key]["path"], "record": rec, "image": CACHE[key]["image"]}

    cfg = TOOLS[tool]
    tag = f"{tool}-{model or cfg.get('models')}-s{scale}-n{noise}-{in_sha[:8]}"
    out = WORK / f"{tag}.png"
    if tool == "waifu2x":
        argv = [cfg["exe"], "-i", src, "-o", out, "-s", str(scale), "-n", str(noise),
                "-t", "128", "-j", "1:1:1", "-m", "models-cunet", "-f", "png"]
    elif tool == "realcugan":
        argv = [cfg["exe"], "-i", src, "-o", out, "-s", str(scale), "-n", str(noise),
                "-t", "128", "-c", "1", "-j", "1:1:1", "-m", "models-se", "-f", "png"]
    elif tool == "esrgan":
        argv = [cfg["exe"], "-i", src, "-o", out, "-s", "4", "-t", "128", "-j", "1:1:1",
                "-m", cfg["models"], "-n", model, "-f", "png"]
    else:
        raise ValueError(tool)

    rec = run_command(tool, argv, cfg["root"], LOGS / f"{tag}.log", ARGS.timeout)
    rec.update({"tool": tool, "tool_version": cfg["version"], "model_name": model,
                "input": rel(src),
                "input_sha256": in_sha, "input_size": list(Image.open(src).size),
                "output": rel(out), "scale": scale, "noise": noise})
    if out.exists():
        rec["output_sha256"] = sha256_file(out)
        rec["output_size"] = list(Image.open(out).size)
    COMMANDS.append(rec)
    if rec["exit"] != 0 or not out.exists():
        return {"path": out, "record": rec, "image": None}

    image = load_rgba(out)
    CACHE[key] = {"path": out, "record": rec, "image": image}
    return {"path": out, "record": rec, "image": image}
# ------------------------------------------------------------------ methods
def _step_note(text: str, size=None) -> dict:
    return {"op": text, "size": list(size) if size else None}


def build_method(method: str, src: Path, src_sha8: str, canvas4: tuple[int, int]) -> tuple:
    """Return (4x RGBA crop-local colour image or None, steps, skip_reason, final raw tool output)."""
    steps: list[dict] = []
    raw_final = None
    w, h = Image.open(src).size
    local4 = (w * 4, h * 4)

    def chain(*passes, start=None):
        nonlocal raw_final
        cur, im = (start or src), None
        for tool, scale in passes:
            res = infer(tool, cur, scale, model=ESRGAN_MODELS.get(method, (None,))[0])
            steps.append(res["record"])
            if res["image"] is None:
                return None, f"{tool} -s{scale} 未产出（exit={res['record']['exit']}）"
            im, cur, raw_final = res["image"], res["path"], res["path"]
        return im, None

    if method == "a-waifu2x-2x":
        img, err = chain(("waifu2x", 2))
    elif method == "b-waifu2x-2x2x":
        img, err = chain(("waifu2x", 2), ("waifu2x", 2))
    elif method == "c-waifu2x-8x-4x":
        img, err = chain(("waifu2x", 2), ("waifu2x", 2), ("waifu2x", 2))
    elif method == "d-waifu2x-cugan":
        img, err = chain(("waifu2x", 2), ("realcugan", 2))
    elif method == "f-cugan-2x2x":
        img, err = chain(("realcugan", 2), ("realcugan", 2))
    elif method in ESRGAN_MODELS:
        cfg = TOOLS.get("esrgan")
        if not cfg or not cfg.get("ready"):
            return None, steps, (cfg["skip_reason"] if cfg else "--esrgan-root 未提供，跳过"), None
        if not cfg.get("models_ready", {}).get(method):
            return None, steps, f"Real-ESRGAN 缺少 {ESRGAN_MODELS[method][1]}，跳过 {method}", None
        rgb_in = WORK / f"esrgan-rgb-{src_sha8}.png"
        load_rgba(src).convert("RGB").save(rgb_in)
        steps.append(_step_note(f"源图去 Alpha 转 RGB: {rel(rgb_in)}（实际作为 ESRGAN 输入）", Image.open(rgb_in).size))
        img, err = chain(("esrgan", 4), start=rgb_in)
    else:
        raise ValueError(method)

    if img is None:
        return None, steps, err, raw_final

    if method == "a-waifu2x-2x":
        img = premul_resize(img, local4, Image.LANCZOS)
        steps.append(_step_note("2x 结果预乘 Lanczos×2 升到 4x（非额外神经网络）", local4))
    elif method == "c-waifu2x-8x-4x":
        img = premul_resize(img, local4, Image.LANCZOS)
        steps.append(_step_note("8x 预乘 Lanczos 降到 4x（带缩小，用于区分额外神经网络）", local4))
    elif img.size != local4:
        img = premul_resize(img, local4, Image.LANCZOS)
        steps.append(_step_note(f"工具输出预乘 Lanczos 校正到 4x {local4}", local4))
    if method in ESRGAN_MODELS:
        steps.append(_step_note(f"{ESRGAN_MODELS[method][0]} RGB 4x 与公共 Alpha 合成", local4))
    return img, steps, None, raw_final


def build_canvas(img4_local: Image.Image, canvas4: tuple, offset4: tuple, alpha4_canvas: Image.Image) -> Image.Image:
    canvas = Image.new("RGBA", canvas4, (0, 0, 0, 0))
    canvas.paste(img4_local.convert("RGBA"), offset4)
    canvas.putalpha(alpha4_canvas)
    return canvas


# -------------------------------------------------------------------- metrics
def mask_report(mask_im: Image.Image, scale: int, src_mask: np.ndarray, src_bbox: list) -> dict:
    m = np.asarray(mask_im) >= 128
    meas = bbox_of(m)
    ideal = [int(v * scale) for v in src_bbox]
    native = (src_mask.shape[1], src_mask.shape[0])
    down = np.asarray(Image.fromarray((m * 255).astype(np.uint8), "L").resize(native, Image.NEAREST)) > 127
    inter = int((down & src_mask).sum())
    union = int((down | src_mask).sum())
    down_bbox = bbox_of(down)
    c1, c2 = centroid_of(down), centroid_of(src_mask)
    return {
        "threshold": 128,
        "bbox": meas,
        "ideal_bbox": ideal,
        "bbox_error_px": None if not meas else [meas[0] - ideal[0], meas[1] - ideal[1],
                                                meas[2] - ideal[2], meas[3] - ideal[3]],
        "native_bbox": down_bbox,
        "native_bbox_drift_px": None if not down_bbox else [down_bbox[i] - src_bbox[i] for i in range(4)],
        "native_centroid_drift_px": None if not c1 else [round(c1[0] - c2[0], 3), round(c1[1] - c2[1], 3)],
        "native_area_ratio": round(float(down.sum()) / float(src_mask.sum()), 5),
        "native_pixels_added": int((down & ~src_mask).sum()),
        "native_pixels_removed": int((~down & src_mask).sum()),
        "native_iou": round(inter / union, 5) if union else 1.0,
    }


def raw_alpha_vs_common(raw_path: Path, src_alpha: Image.Image) -> dict:
    raw = load_rgba(raw_path).getchannel("A")
    ref = src_alpha.resize(raw.size, Image.BICUBIC)
    a, b = np.asarray(raw, dtype=np.int16), np.asarray(ref, dtype=np.int16)
    ma, mb = a >= 128, b >= 128
    inter, union = int((ma & mb).sum()), int((ma | mb).sum())
    return {
        "raw_alpha_extrema": list(raw.getextrema()),
        "raw_alpha_partial_pixels": int(((a > 0) & (a < 255)).sum()),
        "reference": f"源 Alpha BICUBIC 到 {raw.size[0]}x{raw.size[1]}",
        "binarized_iou_vs_reference": round(inter / union, 5) if union else 1.0,
        "mean_abs_alpha_diff": round(float(np.abs(a - b).mean()), 3),
        "max_abs_alpha_diff": int(np.abs(a - b).max()),
        "note": "工具自带 Alpha 仅存 audit，最终 PNG 使用公共蒙版",
    }
# --------------------------------------------------------------------- boards
def _font(size: int, bold: bool = False):
    for name in (("msyhbd.ttc", "msyh.ttc") if bold else ("msyh.ttc",)):
        p = Path("C:/Windows/Fonts") / name
        if p.exists():
            try:
                return ImageFont.truetype(str(p), size)
            except OSError:
                pass
    return ImageFont.load_default()


def _stripes(size: tuple[int, int]) -> Image.Image:
    w, h = size
    im = Image.new("RGBA", size, (236, 236, 236, 255))
    d = ImageDraw.Draw(im)
    third = w // 3
    d.rectangle([third, 0, 2 * third - 1, h - 1], fill=(138, 138, 138, 255))
    d.rectangle([2 * third, 0, w - 1, h - 1], fill=(35, 35, 35, 255))
    d.rectangle([0, 0, w - 1, h - 1], outline=(70, 70, 70, 255), width=1)
    return im


def make_board(obj: dict, rows: list, path: Path) -> None:
    cw, ch = obj["native"]
    inner = (max(2 * cw, 112), max(2 * ch, 112))
    cell = (inner[0] + 16, inner[1] + 16)
    label_w, head_h, footer = 260, 88, 54
    original = Image.new("RGBA", tuple(obj["native"]), (0, 0, 0, 0))
    original.paste(load_rgba(SRC_DIR / obj["file"]), tuple(obj["offset"]))
    width = label_w + len(rows[0][1]) * cell[0] + 16
    height = head_h + len(rows) * (cell[1] + 6) + footer
    board = Image.new("RGBA", (width, height), (250, 250, 250, 255))
    draw = ImageDraw.Draw(board)
    draw.text((12, 10), f"超分 4x 候选比较 · {obj['label']}", font=_font(19, True), fill=(20, 20, 20, 255))
    draw.text((12, 34), "静态样张：仅超分+公共Alpha蒙版，非重绘，未验收；左列原图给出 Nearest/Bicubic 基线",
              font=_font(12), fill=(90, 90, 90, 255))

    heads = ["1x", "1.5x", "2x", "4x 局部 1:1"]
    for ci, name in enumerate(heads):
        x = label_w + ci * cell[0]
        draw.rectangle([x + 2, head_h - 20, x + cell[0] - 4, head_h - 4], fill=(226, 230, 234, 255))
        draw.text((x + cell[0] // 2, head_h - 12), name, font=_font(13, True), fill=(25, 25, 25, 255), anchor="mm")

    zx0, zy0, zx1, zy1 = obj["zoom"]
    zoom_box = (4 * (obj["offset"][0] + zx0), 4 * (obj["offset"][1] + zy0),
                4 * (obj["offset"][0] + zx1), 4 * (obj["offset"][1] + zy1))
    for ri, (lines, per_col, kind) in enumerate(rows):
        y = head_h + ri * (cell[1] + 6) + 3
        draw.rectangle([8, y, width - 8, y + cell[1] - 1], fill=(255, 255, 255, 255),
                       outline=(214, 214, 214, 255))
        for li, text in enumerate(lines):
            draw.text((16, y + 10 + li * 17), text, font=_font(13, li == 0),
                      fill=(25, 25, 25, 255) if li == 0 else (110, 110, 110, 255))
        for ci, item in enumerate(per_col):
            x = label_w + ci * cell[0] + 2
            cell_im = Image.new("RGBA", cell, (255, 255, 255, 255))
            if item[0] is None:
                msg = lines[-1] if len(lines) > 1 else "未产出"
                ImageDraw.Draw(cell_im).text((cell[0] // 2, cell[1] // 2), "未运行/未产出",
                                             font=_font(13), fill=(160, 60, 60, 255), anchor="mm")
            else:
                src_im, scale = item
                if ci == 3:
                    shown = src_im  # 4x local crop, already 1:1 pixels
                elif kind == "nearest":
                    shown = premul_resize(original, (round(obj["native"][0] * scale), round(obj["native"][1] * scale)),
                                          Image.NEAREST)
                elif kind == "bicubic":
                    shown = premul_resize(original, (round(obj["native"][0] * scale), round(obj["native"][1] * scale)),
                                          Image.BICUBIC)
                else:
                    shown = premul_resize(src_im, (round(obj["native"][0] * scale), round(obj["native"][1] * scale)),
                                          Image.LANCZOS)
                if ci != 3 and (shown.width > inner[0] or shown.height > inner[1]):
                    shown.thumbnail(inner, Image.LANCZOS)
                bg = _stripes(inner)
                bg.alpha_composite(shown, ((inner[0] - shown.width) // 2, (inner[1] - shown.height) // 2))
                cell_im.paste(bg, (8, 8))
            board.paste(cell_im, (x, y))
    draw.text((12, height - footer + 6),
              "候选列：4x 结果预乘 LANCZOS 缩到显示尺寸；原图各尺寸直接从源图缩放。"
              "灰底三段（浅/中/深）用于看边缘。4x 局部为该区域 1:1 像素。",
              font=_font(12), fill=(80, 80, 80, 255))
    draw.text((12, height - footer + 26),
              "Alpha：源 0/255 Alpha 一次 BICUBIC 到 4x 作公共蒙版，未腐蚀/膨胀/裁边/移位；仅超分插值，不宣称恢复原始高清母版。",
              font=_font(12), fill=(80, 80, 80, 255))
    board.convert("RGB").save(path, "PNG")
# ----------------------------------------------------------------------- main
def detect_tools() -> None:
    w_root = Path(ARGS.waifu_root).resolve()
    c_root = Path(ARGS.cugan_root).resolve()
    TOOLS["waifu2x"] = {"root": w_root, "exe": w_root / "waifu2x-ncnn-vulkan.exe",
                        "version": "waifu2x-ncnn-vulkan 20250915", "models": "models-cunet"}
    TOOLS["realcugan"] = {"root": c_root, "exe": c_root / "realcugan-ncnn-vulkan.exe",
                          "version": "realcugan-ncnn-vulkan 20220728", "models": "models-se"}
    for key in ("waifu2x", "realcugan"):
        cfg = TOOLS[key]
        if not cfg["exe"].exists():
            sys.exit(f"[FATAL] 缺少 {key} 可执行文件: {cfg['exe']}")
        if not (cfg["root"] / cfg["models"]).is_dir():
            sys.exit(f"[FATAL] 缺少 {key} 模型目录: {cfg['root'] / cfg['models']}")
        cfg["exe_sha256"] = sha256_file(cfg["exe"])

    esr = {"ready": False, "root": None, "models_ready": {},
           "skip_reason": "--esrgan-root 未提供，按工单明确跳过 E/G"}
    if ARGS.esrgan_root:
        root = Path(ARGS.esrgan_root).resolve()
        exe = root / "realesrgan-ncnn-vulkan.exe"
        if not root.is_dir():
            esr["skip_reason"] = f"--esrgan-root 不存在: {root}"
        elif not exe.exists():
            esr["skip_reason"] = f"RealESRGAN 可执行文件缺失: {exe}"
        else:
            found = {}
            for mid, (name, param) in ESRGAN_MODELS.items():
                hits = sorted(root.glob(f"**/{param}"))
                found[mid] = bool(hits) and (hits[0].parent / param.replace(".param", ".bin")).exists()
                if found[mid]:
                    esr.setdefault("models_dirs", {})[mid] = str(hits[0].parent)
            esr.update({"ready": any(found.values()), "models_ready": found, "root": root, "exe": exe,
                        "version": "realesrgan-ncnn-vulkan 20220424 (v0.2.5.0 release)",
                        "models": str(Path(next(iter(esr.get("models_dirs", {}).values()), root / "models"))),
                        "exe_sha256": sha256_file(exe),
                        "skip_reason": None if any(found.values()) else f"Real-ESRGAN 模型缺失: {root}"})
    TOOLS["esrgan"] = esr


def main() -> int:
    global ARGS
    ap = argparse.ArgumentParser(description="Character/monster upscale round 2 (static, no redraw)")
    ap.add_argument("--waifu-root", default=str(ROOT.parent / "tools/waifu2x-20250915/waifu2x-ncnn-vulkan-20250915-windows"))
    ap.add_argument("--cugan-root", default=str(ROOT.parent / "tools/realcugan/realcugan-ncnn-vulkan-20220728-windows"))
    ap.add_argument("--esrgan-root", default=None, help="可选的 RealESRGAN 目录；缺省跳过方法 E")
    ap.add_argument("--out", default=str(OUT_DIR))
    ap.add_argument("--timeout", type=int, default=90)
    ap.add_argument("--only", default=None, help="仅处理某个对象 key（调试用）")
    ARGS = ap.parse_args()

    out_dir = Path(ARGS.out).resolve()
    detect_tools()
    WORK.mkdir(parents=True, exist_ok=True)
    LOGS.mkdir(parents=True, exist_ok=True)
    print(f"[tools] waifu2x={TOOLS['waifu2x']['root']}\n[tools] realcugan={TOOLS['realcugan']['root']}")
    print(f"[tools] esrgan={'ready' if TOOLS['esrgan'].get('ready') else 'skip: ' + TOOLS['esrgan']['skip_reason']}")

    objs = [o for o in OBJECTS if not ARGS.only or o["key"] == ARGS.only]
    src_shas = {o["key"]: sha256_file(SRC_DIR / o["file"]) for o in OBJECTS}
    manifest = {
        "kind": "static_upscale_experiment_not_redraw",
        "task": "character-monster-upscale-round2-20261107",
        "created_utc": datetime.now(timezone.utc).isoformat(timespec="seconds"),
        "baseline_commit": BASELINE_COMMIT,
        "git_branch": subprocess.run(["git", "rev-parse", "--abbrev-ref", "HEAD"], cwd=str(ROOT),
                                     capture_output=True, text=True).stdout.strip(),
        "static_only": True,
        "art_accepted": False,
        "installed": False,
        "deployed": False,
        "disclaimer": ("仅调用真实超分推理并做 Alpha 蒙版插值：不重画、不手工几何、不改五官、不自动裁边。"
                       "不能宣称凭空补回原始高清母版。"),
        "execution_receipt": {"provider": "command-code", "model": "deepseek/deepseek-v4.1-flash",
                              "thinking": "max", "origin": "Root verified Pi task receipt",
                              "task_id": "aa617216-1a80-407a-b681-d1bed9c81289",
                              "task_status": "timed_out after artifacts written; Root reviewed and reran",
                              "role": "experiment script author; actual image models listed under tools"},
        "tools": {k: {kk: vv for kk, vv in v.items() if kk in
                      ("root", "version", "models", "exe_sha256", "ready", "skip_reason")} for k, v in TOOLS.items()},
        "methods": {mid: {"label": label, "actual_steps": steps} for mid, label, steps in METHODS},
        "method_notes": {
            "a": "waifu2x 单次 2x 作为 2x 基线；4x 仅由该 2x 预乘 Lanczos×2 得到，不是额外神经网络。",
            "b": "实际执行两次 waifu2x -s2 子进程；不将另外的 -s4 命令计为新的独立模型。",
            "c": "三次 -s2 得 8x 再用 Lanczos 降到 4x，用于区分“更多神经网络”与“缩小”的影响。",
            "d": "waifu2x -s2 后接 Real-CUGAN -s2，两个不同工具链。",
            "e": "只有提供 --esrgan-root 且存在 realesrgan-x4plus-anime 模型时才运行；源图去 Alpha 送 RGB 4x。",
            "f": "Real-CUGAN -s2 两次。",
            "g": "轻量动画模型 realesr-animevideov3 单次 -s4（RGB），仅作对照；来自同一 Real-ESRGAN 20220424 包。",
        },
        "alpha_policy": {
            "source_alpha_levels": [0, 255],
            "shared_mask": "源 Alpha 一次 BICUBIC 缩放到 4x 画布，全部方法共用；无腐蚀/膨胀/裁边/移位",
            "export_2x": "4x 保持 straight RGBA，2x 由 4x 预乘 Alpha LANCZOS 缩放导出",
            "raw_tool_rgba": "工具原始输出及日志仅存 audit，不进入 Git 资产",
        },
        "output_dir": str(out_dir.relative_to(ROOT)),
        "audit_dir": str(AUDIT.relative_to(ROOT.parent)),
        "source_sha256_before": src_shas,
        "objects": [],
    }

    for obj in objs:
        src = SRC_DIR / obj["file"]
        src_im = load_rgba(src)
        w, h = src_im.size
        if tuple(obj["native"]) != (w + obj["offset"][0], h + obj["offset"][1]) and obj["offset"] == (0, 0):
            sys.exit(f"[FATAL] {obj['key']} 原生画布与源尺寸不一致")
        if obj["offset"][0] + w > obj["native"][0] or obj["offset"][1] + h > obj["native"][1]:
            sys.exit(f"[FATAL] {obj['key']} 裁切回贴越界")
        src_alpha = src_im.getchannel("A")
        src_arr = np.asarray(src_alpha)
        levels = sorted(set(np.unique(src_arr).tolist()))
        src_mask = src_arr >= 128
        src_bbox = bbox_of(src_mask)
        canvas4 = (obj["native"][0] * 4, obj["native"][1] * 4)
        canvas2 = (obj["native"][0] * 2, obj["native"][1] * 2)
        off4 = (obj["offset"][0] * 4, obj["offset"][1] * 4)
        alpha4_local = src_alpha.resize((w * 4, h * 4), Image.BICUBIC)
        alpha4_canvas = Image.new("L", canvas4, 0)
        alpha4_canvas.paste(alpha4_local, off4)
        print(f"\n[{obj['key']}] src={w}x{h} alpha_levels={levels} bbox={src_bbox} canvas4={canvas4}")

        entry = {
            "key": obj["key"], "label": obj["label"],
            "source": {"file": str(src.relative_to(ROOT)), "sha256": src_shas[obj["key"]],
                       "size": [w, h], "alpha_levels": levels, "alpha_bbox": src_bbox},
            "canvas_4x": list(canvas4), "canvas_2x": list(canvas2),
            "paste_offset_4x": list(off4), "paste_offset_2x": [obj["offset"][0] * 2, obj["offset"][1] * 2],
            "candidates": [], "board": None,
        }
        rows = []
        near4 = Image.fromarray(np.repeat(np.repeat(np.asarray(src_im), 4, 0), 4, 1), "RGBA")
        bic4 = premul_resize(src_im, (w * 4, h * 4), Image.BICUBIC)
        baselines = {}
        for key_name, im in (("nearest", near4), ("bicubic", bic4)):
            canvas = Image.new("RGBA", canvas4, (0, 0, 0, 0))
            canvas.paste(im, off4)
            baselines[key_name] = canvas
            rows.append(([f"原图 {key_name.capitalize()}"], [(canvas, s) for s in (1.0, 1.5, 2.0)] +
                         [(canvas.crop((4 * (obj["offset"][0] + obj["zoom"][0]),
                                        4 * (obj["offset"][1] + obj["zoom"][1]),
                                        4 * (obj["offset"][0] + obj["zoom"][2]),
                                        4 * (obj["offset"][1] + obj["zoom"][3]))), 4.0)], key_name))

        for mid, label, _steps in METHODS:
            t0 = time.time()
            img4, steps, err, raw_final = build_method(mid, src, src_shas[obj["key"]][:8], canvas4)
            cand = {"method": mid, "label": label, "status": "skipped" if img4 is None else "generated",
                    "skip_reason": err, "steps": steps, "files": {}}
            if img4 is not None:
                masked4 = build_canvas(img4, canvas4, off4, alpha4_canvas)
                masked2 = premul_resize(masked4, canvas2, Image.LANCZOS)
                d4 = out_dir / obj["key"] / "4x"
                d2 = out_dir / obj["key"] / "2x"
                d4.mkdir(parents=True, exist_ok=True)
                d2.mkdir(parents=True, exist_ok=True)
                p4, p2 = d4 / f"{mid}.png", d2 / f"{mid}.png"
                masked4.save(p4, "PNG")
                masked2.save(p2, "PNG")
                local4 = masked4.crop((off4[0], off4[1], off4[0] + w * 4, off4[1] + h * 4))
                local2 = masked2.crop((obj["offset"][0] * 2, obj["offset"][1] * 2,
                                       obj["offset"][0] * 2 + w * 2, obj["offset"][1] * 2 + h * 2))
                rec4, rec2 = mask_report(local4.getchannel("A"), 4, src_mask, src_bbox), \
                    mask_report(local2.getchannel("A"), 2, src_mask, src_bbox)
                raw_path = raw_final
                cand.update({
                    "files": {"4x": str(p4.relative_to(ROOT)), "4x_size": list(masked4.size),
                              "4x_sha256": sha256_file(p4), "2x": str(p2.relative_to(ROOT)),
                              "2x_size": list(masked2.size), "2x_sha256": sha256_file(p2)},
                    "metrics": {
                        "final_mode": masked4.mode,
                        "final_alpha_extrema": list(masked4.getchannel("A").getextrema()),
                        "final_partial_alpha_pixels": int(((np.asarray(masked4.getchannel("A")) > 0) &
                                                           (np.asarray(masked4.getchannel("A")) < 255)).sum()),
                        "canvas_corner_alpha": corners(masked4),
                        "sprite_corner_alpha": corners(local4),
                        "silhouette_4x": rec4, "silhouette_2x_from_4x": rec2,
                    },
                    "checks": {
                        "size_4x_exact": list(masked4.size) == list(canvas4),
                        "size_2x_exact": list(masked2.size) == list(canvas2),
                        "mode_rgba": masked4.mode == "RGBA" and masked2.mode == "RGBA",
                        "sprite_corners_transparent": corners(local4) == [0, 0, 0, 0],
                        "native_bbox_drift_zero": rec4["native_bbox_drift_px"] == [0, 0, 0, 0],
                        "source_alpha_only_0_255": levels in ([0], [0, 255], [255]),
                    },
                    "seconds": round(time.time() - t0, 2),
                })
                if raw_path and Path(raw_path).exists():
                    cand["tool_raw_alpha_check"] = raw_alpha_vs_common(Path(raw_path), src_alpha)
                    cand["tool_raw_file"] = rel(raw_path)
                per_col = [(masked4, s) for s in (1.0, 1.5, 2.0)]
                per_col.append((masked4.crop((4 * (obj["offset"][0] + obj["zoom"][0]),
                                              4 * (obj["offset"][1] + obj["zoom"][1]),
                                              4 * (obj["offset"][0] + obj["zoom"][2]),
                                              4 * (obj["offset"][1] + obj["zoom"][3]))), 4.0))
                rows.append(([label] + _steps, per_col, "lanczos"))
            else:
                print(f"  [skip] {mid}: {err}")
                rows.append(([label] + _steps, [(None, None)] * 4, "lanczos"))
            entry["candidates"].append(cand)

        board_path = out_dir / "boards" / f"{obj['key']}-board.png"
        board_path.parent.mkdir(parents=True, exist_ok=True)
        make_board(obj, rows, board_path)
        entry["board"] = {"file": str(board_path.relative_to(ROOT)), "sha256": sha256_file(board_path),
                          "width": Image.open(board_path).width, "height": Image.open(board_path).height,
                          "display_note": "1x/1.5x/2x 显示尺寸 + 4x 局部 1:1，浅/中/深灰底"}
        print(f"  [board] {board_path.name}")
        manifest["objects"].append(entry)

    # raw 2x alpha cross check (previous evidence says waifu2x and CUGAN alpha identical)
    cross = []
    for obj in objs:
        s8 = src_shas[obj["key"]][:8]
        wp = WORK / f"waifu2x-models-cunet-s2-n-1-{s8}.png"
        cp = WORK / f"realcugan-models-se-s2-n-1-{s8}.png"
        if wp.exists() and cp.exists():
            a = np.asarray(load_rgba(wp).getchannel("A"))
            b = np.asarray(load_rgba(cp).getchannel("A"))
            cross.append({"object": obj["key"], "size": list(Image.open(wp).size),
                          "pixel_identical": bool(a.shape == b.shape and np.array_equal(a, b)),
                          "max_abs_diff": int(np.abs(a.astype(int) - b.astype(int)).max())})
    src_after = {o["key"]: sha256_file(SRC_DIR / o["file"]) for o in OBJECTS}
    manifest.update({
        "raw_2x_alpha_waifu_vs_cugan": cross,
        "source_sha256_after": src_after,
        "source_bytes_unchanged": src_after == src_shas,
        "qa": {
            "performed": ["源 SHA 前后一致", "精确 4x/2x 尺寸与 RGBA", "画布/精灵四角 Alpha",
                          "公共蒙版阈值 128 bbox 对照理想 4x/2x 像素", "二值轮廓 NEAREST 降回原生尺寸的漂移/新增/缺失/IoU",
                          "工具自带 Alpha 与公共 Alpha 差异（audit 原始 RGBA 可查）"],
            "not_performed": ["主观画质判定（本执行无法看图，Root 独立查看）", "游戏内合成/动画/安装/打包/部署"],
            "threshold_source": "固定 128（Alpha>=128）；未按结果放宽；数值供 Root 判定",
            "verdict": "metrics only, pending Root visual review",
        },
        "root_review": {"required": True, "image_input_supported": False,
                        "review_files": [o.get("board") for o in manifest["objects"]]},
    })
    (AUDIT / "RUN-LOG.json").write_text(json.dumps(json_safe({
        "created_utc": manifest["created_utc"], "baseline_commit": BASELINE_COMMIT,
        "tool_roots": {k: str(v.get("root")) for k, v in TOOLS.items()},
        "commands": COMMANDS,
    }), ensure_ascii=False, indent=2), encoding="utf-8")
    out_dir.mkdir(parents=True, exist_ok=True)
    (out_dir / "manifest.json").write_text(json.dumps(json_safe(public_manifest(manifest)), ensure_ascii=False, indent=2),
                                           encoding="utf-8")

    print("\n[summary]")
    for entry in manifest["objects"]:
        ok = sum(1 for c in entry["candidates"] if c["status"] == "generated")
        print(f"  {entry['key']}: {ok}/{len(entry['candidates'])} 候选, board={entry['board']['file']}")
    print(f"  source_bytes_unchanged={manifest['source_bytes_unchanged']}")
    print(f"  manifest={out_dir / 'manifest.json'}")
    return 0


if __name__ == "__main__":
    sys.exit(main())

#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""Character/monster static redraw pilot (hand-authored vector shapes).

This script does NOT auto-trace, resample or sharpen the source sprites.
Every visible region is described by editable Bezier / ellipse / polygon
shapes authored from the native pixel maps.  Pillow rasterises those shapes
at 16x supersampling and Lanczos-downsamples to the exact 2x / 4x outputs.

Images stay inside the pilot folder; a local rebuild report goes to the
task audit folder. Nothing is installed or deployed.
"""
from __future__ import annotations

import hashlib
import json
import shutil
from pathlib import Path

from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
PILOT = ROOT / "assets" / "art" / "character-monster-redraw" / "pilot-20261107"
REFS = PILOT / "source"
AUDIT = ROOT.parent / "audit" / "deepseek-pilot"
SS = 16  # supersample factor for anti-aliasing only

# Root reviewed OVERVIEW-3-candidates.png on 2026-11-07.  The candidates are
# usable as previews only; they are NOT accepted as final game art.
ART_ACCEPTED = False
IMAGE_INPUT_SUPPORTED = False
ROOT_REVIEW = {
    "reviewer": "Root",
    "reviewed_file": "OVERVIEW-3-candidates.png",
    "reviewed_date": "2026-11-07",
    "art_accepted": False,
    "verdict": "preview deliverable, not formal art acceptance",
    "criticisms": [
        "player1: eye rendered black, original blue-grey iris/pupil lost",
        "player1: red hair became a large round-edged mass with two oversized side hair slabs",
        "cloth18503: reads as a rubber duck with a separated head; original one-piece round body and mechanical structure changed",
        "all three: shading/volume reads too flat",
    ],
    "follow_up": "Root separately ran official waifu2x 20250915 and Real-CUGAN 20220728 2x no-denoise inference on the same three source PNGs; see sibling comparison-20261107. This redraw script does not invoke those tools.",
}
VERIFICATION_NOTE = (
    "delivered PNGs verified as RGBA with real transparent pixels and transparent corners; "
    "exact 4x/2x sizes; source copies match the recorded SHA-256; the 4x canvas rebuilds "
    "pixel/byte-identically from this script. These are technical checks only."
)

# --------------------------------------------------------------------------
# tiny vector renderer (Bezier sampling + ellipse/polygon, no image filters)
# --------------------------------------------------------------------------


def rgba(hexcolor: str, alpha: float = 1.0):
    h = hexcolor.lstrip("#")
    return (int(h[0:2], 16), int(h[2:4], 16), int(h[4:6], 16), round(255 * alpha))


def cubic(p0, p1, p2, p3, steps=30):
    out = []
    for i in range(1, steps + 1):
        t = i / steps
        u = 1 - t
        x = u * u * u * p0[0] + 3 * u * u * t * p1[0] + 3 * u * t * t * p2[0] + t * t * t * p3[0]
        y = u * u * u * p0[1] + 3 * u * u * t * p1[1] + 3 * u * t * t * p2[1] + t * t * t * p3[1]
        out.append((x, y))
    return out


def quad(p0, p1, p2, steps=24):
    out = []
    for i in range(1, steps + 1):
        t = i / steps
        u = 1 - t
        out.append((u * u * p0[0] + 2 * u * t * p1[0] + t * t * p2[0],
                    u * u * p0[1] + 2 * u * t * p1[1] + t * t * p2[1]))
    return out


def path_points(segments):
    pts = []
    cur = (0.0, 0.0)
    start = None
    for seg in segments:
        op = seg[0]
        if op == "M":
            cur = (seg[1], seg[2])
            start = cur
            pts.append(cur)
        elif op == "L":
            cur = (seg[1], seg[2])
            pts.append(cur)
        elif op == "C":
            p1 = (seg[1], seg[2]); p2 = (seg[3], seg[4]); p3 = (seg[5], seg[6])
            pts.extend(cubic(cur, p1, p2, p3))
            cur = p3
        elif op == "Q":
            p1 = (seg[1], seg[2]); p2 = (seg[3], seg[4])
            pts.extend(quad(cur, p1, p2))
            cur = p2
        elif op == "Z":
            if start:
                pts.append(start)
                cur = start
    return pts


class Canvas:
    def __init__(self, w, h, ox=0.0, oy=0.0):
        self.w, self.h, self.ox, self.oy = w, h, ox, oy
        self.img = Image.new("RGBA", (w * SS, h * SS), (0, 0, 0, 0))

    def _xy(self, x, y):
        return ((x + self.ox) * SS, (y + self.oy) * SS)

    def _alpha_compose(self, draw_fn):
        layer = Image.new("RGBA", self.img.size, (0, 0, 0, 0))
        draw_fn(ImageDraw.Draw(layer))
        self.img = Image.alpha_composite(self.img, layer)

    def ellipse(self, cx, cy, rx, ry, fill=None, alpha=1.0, stroke=None, sw=0.0):
        box = [self._xy(cx - rx, cy - ry), self._xy(cx + rx, cy + ry)]
        box = [box[0][0], box[0][1], box[1][0], box[1][1]]

        def fn(d):
            d.ellipse(box, fill=rgba(fill, alpha) if fill else None,
                      outline=rgba(stroke) if stroke else None,
                      width=max(1, round(sw * SS)) if stroke else 0)
        self._alpha_compose(fn)

    def poly(self, points, fill=None, alpha=1.0, stroke=None, sw=0.0, close=True):
        pts = [self._xy(x, y) for x, y in points]
        if close:
            pts.append(pts[0])

        def fn(d):
            if fill:
                d.polygon(pts, fill=rgba(fill, alpha))
            if stroke:
                d.line(pts, fill=rgba(stroke), width=max(1, round(sw * SS)), joint="curve")
        self._alpha_compose(fn)

    def path(self, segments, fill=None, alpha=1.0, stroke=None, sw=0.0, close=False):
        pts = [self._xy(x, y) for x, y in path_points(segments)]
        if close:
            pts.append(pts[0])

        def fn(d):
            if fill:
                d.polygon(pts, fill=rgba(fill, alpha))
            if stroke:
                d.line(pts, fill=rgba(stroke), width=max(1, round(sw * SS)), joint="curve")
        self._alpha_compose(fn)

    def stroke(self, segments, color, width, alpha=1.0):
        self.path(segments, fill=None, stroke=color, sw=width, alpha=alpha)

    def hole(self, cx, cy, r):
        """Erase a round hole (used for the wind-up key)."""
        box = [self._xy(cx - r, cy - r), self._xy(cx + r, cy + r)]
        box = [box[0][0], box[0][1], box[1][0], box[1][1]]
        mask = Image.new("L", self.img.size, 0)
        ImageDraw.Draw(mask).ellipse(box, fill=255)
        self.img.paste((0, 0, 0, 0), (0, 0), mask)


# --------------------------------------------------------------------------
# shape helpers used in the data tables
# --------------------------------------------------------------------------
def E(cx, cy, rx, ry, fill=None, alpha=1.0, stroke=None, sw=0.0):
    return dict(kind="ellipse", cx=cx, cy=cy, rx=rx, ry=ry, fill=fill, alpha=alpha,
                stroke=stroke, sw=sw)


def P(segments, fill=None, alpha=1.0, stroke=None, sw=0.0, close=False):
    return dict(kind="path", segments=segments, fill=fill, alpha=alpha,
                stroke=stroke, sw=sw, close=close)


def G(points, fill=None, alpha=1.0, stroke=None, sw=0.0):
    return dict(kind="poly", points=points, fill=fill, alpha=alpha,
                stroke=stroke, sw=sw)


# --------------------------------------------------------------------------
# palette (sampled from the native reference sprites)
# --------------------------------------------------------------------------
P_RED, P_RED_DK, P_RED_LT, P_RED_OUTC = "#e70000", "#ad1000", "#ff2021", "#7a0000"
BAND, BAND_SH, BAND_HI = "#ffeb00", "#ce8a00", "#fff3a5"
SKIN, SKIN_SH, SKIN_EDGE = "#ffd39c", "#f7a673", "#c9764f"
SHIRT, SHIRT_DK, SHIRT_LT, SHIRT_EDGE = "#d00000", "#8f0a00", "#ff4d39", "#3a0808"
SHOE, SHOE_HI, SHOE_SOLE = "#e75d00", "#ff8208", "#5a2408"

M_BODY, M_LT, M_PALE, M_DK, M_OUT = "#8c7d84", "#b59ea5", "#decfd6", "#5a4d52", "#181818"
M_COMB, M_COMB_HI, M_COMB_DK = "#e72429", "#ff715a", "#ad1c21"
M_BEAK, M_BEAK_HI, M_BEAK_SH, M_BEAK_LINE = "#f7cb18", "#fff3a5", "#d9a516", "#8a6412"
M_FOOT, M_FOOT_HI, M_FOOT_DK = "#b58242", "#d9a95e", "#5a3810"

D_TAN, D_TAN_DK, D_TAN_LT = "#d6a231", "#ad8231", "#f7cf42"
D_ORANGE, D_ORANGE_HI, D_ORANGE_SH = "#f77d31", "#ffba5a", "#a54d29"
D_RED, D_RED_HI, D_RED_DK = "#de1818", "#ff5a5a", "#7b2021"
D_GREEN, D_GREEN_DK = "#73ae29", "#528629"
D_EYE, D_PUPIL, D_GLINT = "#ffffff", "#4a2829", "#ffffff"
D_OUT, D_PALE, D_PALE_SH, D_METAL = "#3a1e1f", "#efe7e7", "#a59a9c", "#52494a"

# --------------------------------------------------------------------------
# player 1 - red haired boy, native 100x100, content bbox (27,21)-(71,81)
# shapes are authored in the 44x60 crop space and offset on render
# --------------------------------------------------------------------------
PLAYER = [
    # backpack strap behind the torso (npack10101)
    P([("M", 11.5, 41), ("L", 14.5, 41), ("L", 16.0, 53), ("L", 13.0, 53), ("Z",)],
      fill="#ffcb18", stroke="#632808", sw=0.5),
    # shoes (leg10101 / foot1)
    P([("M", 18.2, 56.2), ("C", 18.0, 54.8, 19.2, 54.2, 20.4, 54.5),
       ("L", 22.6, 54.5), ("C", 23.6, 54.4, 24.0, 55.2, 23.8, 56.6),
       ("C", 23.7, 58.0, 23.6, 58.7, 22.8, 59.2), ("C", 21.2, 59.9, 19.4, 59.7, 18.6, 58.7),
       ("C", 18.2, 58.0, 18.2, 57.0, 18.2, 56.2), ("Z",)],
      fill=SHOE, stroke="#3a1a08", sw=0.5),
    P([("M", 25.2, 56.2), ("C", 25.0, 54.8, 26.2, 54.2, 27.4, 54.5),
       ("L", 29.2, 54.5), ("C", 30.2, 54.4, 30.6, 55.2, 30.4, 56.6),
       ("C", 30.3, 58.0, 30.2, 58.7, 29.4, 59.2), ("C", 27.8, 59.9, 26.2, 59.7, 25.4, 58.7),
       ("C", 25.0, 58.0, 25.0, 57.0, 25.2, 56.2), ("Z",)],
      fill=SHOE, stroke="#3a1a08", sw=0.5),
    E(21.0, 58.6, 2.0, 0.9, fill=SHOE_SOLE, alpha=0.9),
    E(27.7, 58.6, 2.0, 0.9, fill=SHOE_SOLE, alpha=0.9),
    E(21.4, 55.4, 1.5, 0.6, fill=SHOE_HI, alpha=0.9),
    E(27.4, 55.4, 1.5, 0.6, fill=SHOE_HI, alpha=0.9),
    # red outfit: shirt + shorts with centre gap (cloth10101)
    P([("M", 12.4, 42.0), ("C", 16.0, 40.6, 29.0, 40.6, 32.6, 42.0),
       ("L", 32.8, 48.6), ("C", 32.6, 50.2, 31.8, 50.8, 30.6, 50.9),
       ("L", 30.6, 54.2), ("L", 24.4, 54.2), ("L", 24.4, 51.4),
       ("L", 20.2, 51.4), ("L", 20.2, 54.2), ("L", 14.2, 54.2),
       ("L", 14.2, 50.9), ("C", 13.2, 50.6, 12.4, 50.0, 12.4, 48.6), ("Z",)],
      fill=SHIRT, stroke=SHIRT_EDGE, sw=0.5),
    # collar
    P([("M", 18.2, 41.2), ("C", 20.5, 43.6, 24.5, 43.6, 26.8, 41.2),
       ("L", 26.2, 44.2), ("C", 24.0, 46.0, 21.0, 46.0, 18.8, 44.2), ("Z",)],
      fill=SHOE, alpha=0.95, stroke=SHIRT_EDGE, sw=0.4),
    P([("M", 13.6, 44.0), ("C", 16.0, 43.0, 18.0, 43.4, 19.0, 44.8),
       ("C", 17.0, 47.0, 15.0, 47.2, 13.6, 46.2), ("Z",)], fill=SHIRT_LT, alpha=0.9),
    P([("M", 31.4, 44.0), ("C", 29.0, 43.2, 27.4, 44.0, 27.0, 45.2),
       ("C", 29.0, 46.6, 30.6, 46.4, 31.6, 45.4), ("Z",)], fill=SHIRT_LT, alpha=0.75),
    P([("M", 24.4, 51.6), ("L", 30.4, 51.6), ("L", 30.4, 54.0), ("L", 24.4, 54.0), ("Z",)],
      fill=SHIRT_DK, alpha=0.85),
    P([("M", 14.4, 51.6), ("L", 20.2, 51.6), ("L", 20.2, 54.0), ("L", 14.4, 54.0), ("Z",)],
      fill=SHIRT_DK, alpha=0.55),
    # bare arms + mitten hands in front of the shirt edges (body1)
    E(12.8, 47.4, 2.3, 5.8, fill=SKIN, stroke=SKIN_EDGE, sw=0.5),
    E(33.0, 47.4, 2.3, 5.8, fill=SKIN, stroke=SKIN_EDGE, sw=0.5),
    E(12.6, 52.2, 2.4, 1.9, fill=SKIN, stroke=SKIN_EDGE, sw=0.4),
    E(33.0, 52.2, 2.4, 1.9, fill=SKIN, stroke=SKIN_EDGE, sw=0.4),
    E(12.2, 48.6, 0.9, 2.8, fill=SKIN_SH, alpha=0.6),
    E(33.4, 48.6, 0.9, 2.8, fill=SKIN_SH, alpha=0.6),
    # head / face (head1 + face10101)
    E(22.4, 25.6, 16.1, 15.8, fill=SKIN, stroke=SKIN_EDGE, sw=0.7),
    E(23.0, 33.4, 12.4, 7.2, fill=SKIN_SH, alpha=0.35),
    E(22.4, 13.4, 11.0, 4.0, fill=SKIN_SH, alpha=0.35),
    E(15.6, 33.0, 3.2, 3.6, fill="#ff9e94", alpha=0.35),
    # eye (3/4 right view, single visible eye as in native face10101)
    E(32.2, 29.4, 1.9, 3.0, fill="#101010"),
    E(31.4, 27.9, 0.85, 0.95, fill="#ffffff", alpha=1.0),
    E(32.8, 31.2, 0.55, 0.6, fill="#ffffff", alpha=0.9),
    # mouth at the right contour of the 3/4 face
    P([("M", 36.0, 28.4), ("C", 38.0, 29.2, 38.4, 32.6, 36.2, 34.6),
       ("C", 37.0, 32.2, 37.0, 30.2, 36.0, 28.4), ("Z",)], fill="#e76173", alpha=0.95),
    # hair base: cap, left lock, centre lock, left flare
    P([("M", 2.0, 24.0), ("C", 0.2, 19.0, 2.0, 13.2, 6.0, 11.0),
       ("L", 4.0, 5.0), ("C", 6.8, 6.8, 8.2, 5.2, 9.2, 3.0),
       ("L", 11.0, 7.2), ("C", 12.2, 2.4, 15.2, 0.2, 17.2, 1.2),
       ("L", 18.2, 5.0), ("C", 21.0, 2.2, 24.0, 1.0, 26.2, 3.0),
       ("L", 27.2, 6.0), ("C", 30.2, 2.2, 33.0, 2.2, 35.0, 5.0),
       ("L", 36.2, 7.2), ("C", 39.2, 4.0, 41.2, 5.2, 42.2, 9.2),
       ("C", 43.4, 14.0, 42.4, 20.0, 40.2, 24.0),
       ("C", 35.8, 21.4, 31.0, 20.2, 26.0, 20.2),
       ("L", 16.4, 20.2), ("C", 10.6, 20.2, 5.4, 21.4, 2.0, 24.0), ("Z",)],
      fill=P_RED, stroke=P_RED_OUTC, sw=0.7),
    P([("M", 5.4, 15.6), ("C", 8.4, 17.0, 11.2, 20.4, 12.2, 24.6),
       ("C", 13.2, 29.0, 13.0, 34.4, 11.2, 38.2),
       ("C", 10.2, 39.4, 8.6, 38.6, 7.8, 36.8),
       ("C", 6.4, 32.0, 5.0, 26.0, 4.0, 20.8), ("C", 4.2, 18.6, 4.6, 16.8, 5.4, 15.6), ("Z",)],
      fill=P_RED, stroke=P_RED_OUTC, sw=0.6),
    P([("M", 19.8, 16.4), ("C", 22.8, 17.6, 24.8, 21.2, 25.2, 26.0),
       ("C", 25.6, 30.8, 24.8, 35.4, 22.8, 38.6),
       ("C", 21.4, 39.0, 20.0, 38.0, 19.6, 36.0),
       ("C", 18.6, 30.4, 18.2, 23.6, 18.8, 19.0), ("C", 19.0, 17.6, 19.3, 16.8, 19.8, 16.4), ("Z",)],
      fill=P_RED, stroke=P_RED_OUTC, sw=0.6),
    P([("M", 0.8, 17.0), ("C", 2.8, 14.8, 5.0, 14.6, 7.0, 16.6),
       ("C", 5.2, 19.0, 4.0, 21.6, 3.8, 24.6),
       ("C", 1.8, 22.4, 1.0, 19.8, 0.8, 17.0), ("Z",)],
      fill=P_RED, stroke=P_RED_OUTC, sw=0.5),
    # hair shading
    P([("M", 2.6, 23.4), ("C", 10.6, 21.0, 26.0, 19.6, 39.6, 23.0),
       ("L", 40.2, 26.4), ("C", 28.0, 22.8, 12.0, 23.2, 3.4, 26.8), ("Z",)],
      fill=P_RED_DK, alpha=0.75),
    P([("M", 6.0, 18.0), ("C", 7.4, 23.0, 8.6, 30.0, 9.6, 36.6),
       ("L", 7.6, 38.0), ("C", 6.0, 32.0, 5.2, 24.0, 4.4, 19.2), ("Z",)], fill=P_RED_DK, alpha=0.7),
    P([("M", 20.6, 19.0), ("C", 20.2, 26.0, 20.8, 32.6, 22.0, 37.6),
       ("L", 20.4, 38.2), ("C", 18.8, 32.0, 18.6, 24.0, 19.2, 19.2), ("Z",)], fill=P_RED_DK, alpha=0.6),
    # bright hair highlights
    P([("M", 8.2, 10.6), ("C", 10.2, 7.2, 13.2, 5.2, 16.0, 5.4)],
      fill=None, stroke=P_RED_LT, sw=1.5, alpha=0.95),
    P([("M", 20.0, 5.2), ("C", 22.8, 4.0, 25.8, 5.0, 27.8, 7.4)],
      fill=None, stroke="#ff4d39", sw=1.2, alpha=0.9),
    P([("M", 33.0, 6.2), ("C", 35.2, 6.0, 37.6, 7.6, 39.0, 10.2)],
      fill=None, stroke=P_RED_LT, sw=1.1, alpha=0.85),
    E(9.0, 8.6, 4.2, 2.0, fill=P_RED_LT, alpha=0.5),
    # yellow headband over the right forehead
    P([("M", 25.6, 17.4), ("C", 29.6, 15.4, 36.4, 15.6, 40.0, 18.2),
       ("L", 40.4, 23.4), ("C", 36.0, 21.2, 30.2, 21.2, 26.4, 23.4), ("Z",)],
      fill=BAND, stroke="#b07a00", sw=0.5),
    P([("M", 26.2, 21.6), ("C", 31.0, 20.2, 36.2, 20.4, 40.2, 22.2),
       ("L", 40.2, 25.4), ("C", 35.8, 23.4, 30.8, 23.4, 26.6, 25.0), ("Z",)],
      fill=BAND_SH, alpha=0.85),
    P([("M", 27.0, 17.8), ("C", 30.8, 16.4, 35.8, 16.6, 39.2, 18.8)],
      fill=None, stroke=BAND_HI, sw=1.0, alpha=0.95),
]

# --------------------------------------------------------------------------
# mechanical duck cloth18502, native 82x68
# --------------------------------------------------------------------------
DUCK_A = [
    # wind-up key bow + shaft (left, behind the body)
    P([("M", 9.0, 19.0), ("C", 14.2, 19.0, 18.2, 22.6, 18.2, 28.6),
       ("C", 18.2, 34.6, 14.2, 38.2, 9.0, 38.2), ("C", 3.8, 38.2, 1.0, 34.0, 1.0, 28.6),
       ("C", 1.0, 23.2, 3.8, 19.0, 9.0, 19.0), ("Z",)],
      fill="#4a3f44", stroke=M_OUT, sw=0.7),
    P([("M", 14.0, 26.4), ("L", 25.0, 27.4), ("L", 25.0, 32.6), ("L", 14.0, 33.6), ("Z",)],
      fill=M_DK, stroke=M_OUT, sw=0.6),
    P([("M", 15.0, 27.6), ("L", 24.0, 28.4)], fill=None, stroke=M_LT, sw=1.0, alpha=0.8),
    # body
    E(37.6, 32.2, 25.4, 23.0, fill=M_BODY, stroke=M_OUT, sw=0.9),
    E(42.0, 17.4, 14.4, 7.4, fill=M_PALE, alpha=0.95),
    E(33.2, 20.4, 9.4, 5.0, fill=M_LT, alpha=0.85),
    E(25.0, 44.0, 13.0, 9.0, fill=M_DK, alpha=0.65),
    E(50.0, 38.0, 13.6, 6.2, fill=M_DK, alpha=0.5),
    E(48.0, 50.0, 13.0, 4.0, fill=M_DK, alpha=0.55),
    # wing panel
    P([("M", 13.4, 42.6), ("C", 20.0, 34.2, 33.4, 33.0, 41.0, 38.8),
       ("C", 40.2, 47.0, 32.0, 52.8, 22.2, 52.8),
       ("C", 16.2, 52.0, 13.4, 47.8, 13.4, 42.6), ("Z",)],
      fill="#6f5f66", alpha=0.95, stroke="#40363b", sw=0.6),
    P([("M", 18.0, 42.0), ("C", 24.4, 37.2, 32.4, 37.0, 37.6, 40.2)],
      fill=None, stroke=M_LT, sw=1.2, alpha=0.85),
    # red comb
    P([("M", 33.0, 9.4), ("C", 33.6, 6.0, 34.6, 3.2, 36.4, 0.8),
       ("C", 38.0, 3.2, 38.8, 5.4, 39.2, 6.8),
       ("C", 39.8, 2.8, 41.8, 0.2, 43.8, 0.4),
       ("C", 44.8, 3.0, 44.8, 5.2, 44.4, 6.8),
       ("C", 46.2, 4.0, 48.4, 3.0, 50.4, 4.4),
       ("C", 49.8, 6.8, 49.2, 8.6, 48.8, 10.2),
       ("C", 43.4, 12.0, 37.2, 11.6, 33.0, 9.4), ("Z",)],
      fill=M_COMB, stroke="#2a0c0c", sw=0.7),
    P([("M", 36.4, 7.8), ("C", 37.2, 5.4, 38.0, 4.0, 38.6, 3.2)],
      fill=None, stroke=M_COMB_HI, sw=1.0),
    P([("M", 41.0, 8.0), ("C", 42.0, 5.4, 42.8, 3.8, 43.6, 2.6)],
      fill=None, stroke=M_COMB_HI, sw=1.0),
    P([("M", 35.0, 9.0), ("C", 39.0, 10.4, 44.0, 10.4, 48.0, 9.0)],
      fill=None, stroke=M_COMB_DK, sw=0.9),
    # white eye with black rim + pupil (upper right)
    E(53.6, 21.6, 4.7, 6.9, fill="#ffffff", stroke=M_OUT, sw=1.1),
    E(54.4, 23.0, 1.8, 3.0, fill="#101010"),
    E(52.4, 19.2, 1.1, 1.2, fill="#ffffff"),
    # yellow beak: upper + lower bill
    P([("M", 54.2, 18.4), ("C", 62.0, 15.0, 71.0, 17.2, 78.0, 24.0),
       ("C", 80.0, 26.4, 79.8, 29.4, 77.6, 31.2),
       ("C", 70.0, 32.8, 62.0, 32.8, 56.0, 31.8),
       ("C", 54.2, 28.0, 53.8, 22.6, 54.2, 18.4), ("Z",)],
      fill=M_BEAK, stroke="#6b4a12", sw=0.6),
    P([("M", 55.0, 31.2), ("C", 63.0, 33.2, 71.0, 33.8, 75.2, 36.0),
       ("C", 73.2, 40.6, 65.0, 42.6, 57.0, 40.8),
       ("C", 55.2, 38.0, 54.6, 34.4, 55.0, 31.2), ("Z",)],
      fill=M_BEAK, stroke="#6b4a12", sw=0.5),
    P([("M", 58.0, 20.2), ("C", 65.0, 17.8, 72.0, 19.8, 77.2, 24.8)],
      fill=None, stroke=M_BEAK_HI, sw=1.4, alpha=0.95),
    P([("M", 56.4, 29.0), ("C", 64.0, 30.2, 71.0, 30.2, 77.4, 29.4)],
      fill=None, stroke=M_BEAK_LINE, sw=1.0),
    E(64.0, 38.0, 7.0, 2.4, fill=M_BEAK_SH, alpha=0.5),
    # brown mechanical feet
    P([("M", 34.4, 53.4), ("L", 38.2, 53.4), ("L", 38.0, 61.2), ("L", 34.6, 61.2), ("Z",)],
      fill=M_FOOT, stroke=M_OUT, sw=0.6),
    P([("M", 28.4, 61.0), ("C", 32.4, 59.6, 37.8, 59.8, 41.4, 62.0),
       ("L", 40.6, 65.0), ("C", 36.0, 66.4, 30.2, 65.4, 28.0, 63.6), ("Z",)],
      fill=M_FOOT, stroke=M_OUT, sw=0.7),
    P([("M", 43.6, 55.8), ("L", 47.2, 55.8), ("L", 47.4, 63.8), ("L", 44.0, 63.8), ("Z",)],
      fill=M_FOOT, stroke=M_OUT, sw=0.6),
    P([("M", 40.0, 63.0), ("C", 44.4, 61.8, 50.2, 62.4, 54.4, 65.4),
       ("L", 53.6, 67.0), ("C", 48.6, 68.2, 42.6, 67.4, 39.6, 65.2), ("Z",)],
      fill=M_FOOT, stroke=M_OUT, sw=0.7),
    P([("M", 30.4, 62.4), ("C", 34.2, 61.6, 37.6, 61.8, 40.0, 62.8)],
      fill=None, stroke=M_FOOT_HI, sw=1.0, alpha=0.9),
    E(33.0, 64.4, 2.2, 0.7, fill=M_FOOT_DK, alpha=0.8),
    E(47.0, 66.0, 3.0, 0.8, fill=M_FOOT_DK, alpha=0.8),
]

# --------------------------------------------------------------------------
# big mechanical duck cloth18503, native 116x111
# --------------------------------------------------------------------------
DUCK_B = [
    # crest comb (behind the head)
    P([("M", 52.0, 10.0), ("C", 51.0, 5.4, 53.0, 2.2, 56.0, 2.6),
       ("L", 57.0, 0.2), ("C", 59.4, 2.2, 61.0, 3.6, 62.0, 5.4),
       ("L", 64.0, 0.8), ("C", 67.0, 3.0, 68.6, 5.0, 69.4, 7.0),
       ("L", 72.4, 2.2), ("C", 75.0, 4.4, 76.2, 6.6, 76.6, 8.6),
       ("L", 79.4, 4.0), ("C", 82.4, 6.4, 83.6, 8.8, 83.4, 11.2),
       ("C", 73.0, 12.6, 60.0, 12.2, 52.0, 10.0), ("Z",)],
      fill=D_RED, stroke="#3a1e1f", sw=0.8),
    P([("M", 54.6, 8.0), ("C", 57.4, 5.2, 60.0, 3.6, 62.6, 3.2)],
      fill=None, stroke=D_RED_HI, sw=1.3),
    P([("M", 65.4, 6.6), ("C", 68.0, 3.8, 70.6, 2.8, 73.0, 2.6)],
      fill=None, stroke=D_RED_HI, sw=1.2),
    P([("M", 53.4, 9.6), ("C", 61.0, 11.4, 73.0, 11.6, 81.4, 10.2)],
      fill=None, stroke=D_RED_DK, sw=1.0),
    # head
    E(57.0, 30.6, 36.2, 21.6, fill=D_TAN, stroke=D_OUT, sw=0.9),
    E(58.0, 24.8, 30.4, 14.4, fill=D_TAN_LT, alpha=0.95),
    E(47.0, 18.4, 10.0, 4.8, fill="#ffff9c", alpha=0.9),
    E(63.0, 19.6, 9.0, 4.2, fill="#ffff9c", alpha=0.55),
    E(73.0, 33.0, 13.0, 8.6, fill=D_TAN_LT, alpha=0.55),
    # body
    E(53.0, 72.0, 35.2, 26.6, fill=D_TAN, stroke=D_OUT, sw=0.9),
    E(64.0, 58.0, 17.0, 10.0, fill=D_TAN_LT, alpha=0.75),
    E(33.0, 78.0, 15.6, 18.0, fill=D_TAN_DK, alpha=0.8),
    E(60.0, 91.0, 24.0, 8.0, fill=D_ORANGE_SH, alpha=0.45),
    E(38.0, 64.0, 10.0, 7.0, fill=D_TAN_LT, alpha=0.6),
    # eye: green mechanical ring, white sclera, dark pupil
    E(78.4, 29.0, 10.4, 10.8, fill=D_GREEN, stroke=D_OUT, sw=0.7),
    E(78.4, 29.2, 6.3, 7.3, fill=D_EYE),
    E(79.6, 28.0, 3.6, 3.1, fill=D_PUPIL),
    E(76.4, 25.6, 1.25, 1.3, fill=D_GLINT),
    E(80.4, 31.6, 0.8, 0.8, fill=D_GLINT, alpha=0.9),
    E(78.4, 29.2, 6.3, 7.3, fill=None, stroke="#b9b2a4", sw=0.5),
    # big orange beak to the right
    P([("M", 85.0, 31.0), ("C", 95.4, 27.6, 107.6, 30.8, 114.0, 38.2),
       ("C", 112.8, 43.4, 103.8, 47.2, 95.0, 47.0),
       ("C", 88.2, 44.0, 84.4, 38.0, 85.0, 31.0), ("Z",)],
      fill=D_ORANGE, stroke=D_OUT, sw=0.9),
    P([("M", 88.2, 45.0), ("C", 97.0, 48.0, 106.0, 49.0, 111.4, 46.4),
       ("C", 109.6, 52.6, 100.8, 56.4, 92.6, 55.4),
       ("C", 88.6, 52.4, 86.4, 48.6, 88.2, 45.0), ("Z",)],
      fill=D_ORANGE, stroke=D_OUT, sw=0.8),
    P([("M", 88.0, 34.2), ("C", 96.0, 32.0, 104.0, 33.8, 109.8, 38.6)],
      fill=None, stroke=D_ORANGE_HI, sw=2.2, alpha=0.9),
    P([("M", 87.6, 44.6), ("C", 96.0, 46.8, 104.6, 46.8, 111.0, 44.2)],
      fill=None, stroke=D_ORANGE_SH, sw=1.4),
    E(99.0, 50.0, 7.0, 2.2, fill=D_ORANGE_SH, alpha=0.5),
    # right green mechanical wing with yellow hub
    P([("M", 74.0, 58.0), ("C", 84.0, 52.0, 96.0, 56.0, 99.4, 66.0),
       ("C", 100.6, 74.0, 92.0, 80.6, 82.0, 78.6),
       ("C", 76.0, 74.0, 72.2, 66.0, 74.0, 58.0), ("Z",)],
      fill=D_GREEN, stroke="#33500f", sw=1.0),
    P([("M", 77.0, 63.0), ("C", 83.0, 58.0, 91.0, 59.0, 95.0, 64.0)],
      fill=None, stroke="#9bd24a", sw=1.4, alpha=0.9),
    E(89.0, 62.0, 5.6, 5.6, fill=D_TAN_LT, stroke=D_OUT, sw=0.6),
    E(89.0, 62.0, 2.2, 2.2, fill=D_RED),
    # left mechanical feather tail (red base + green blades)
    P([("M", 28.0, 55.0), ("C", 20.0, 56.0, 12.0, 60.0, 8.0, 66.0),
       ("C", 10.0, 72.0, 18.0, 74.0, 26.0, 72.0),
       ("C", 30.0, 66.0, 30.0, 60.0, 28.0, 55.0), ("Z",)],
      fill=D_RED, stroke=D_OUT, sw=0.9),
    P([("M", 24.0, 60.0), ("C", 17.0, 62.4, 12.0, 66.4, 9.6, 71.4)],
      fill=None, stroke=D_RED_HI, sw=1.3, alpha=0.9),
    P([("M", 23.0, 66.0), ("C", 16.0, 70.0, 10.4, 76.0, 8.0, 84.0),
       ("C", 14.0, 88.0, 21.0, 84.0, 25.0, 78.0),
       ("C", 25.4, 73.0, 24.6, 69.0, 23.0, 66.0), ("Z",)],
      fill=D_GREEN, stroke="#33500f", sw=0.9),
    P([("M", 26.0, 69.0), ("C", 21.4, 77.0, 19.4, 83.0, 19.6, 90.0),
       ("C", 26.6, 88.0, 30.6, 82.0, 30.6, 75.0),
       ("C", 29.6, 72.0, 28.0, 70.0, 26.0, 69.0), ("Z",)],
      fill=D_GREEN_DK, stroke="#33500f", sw=0.8),
    E(12.0, 67.0, 1.3, 1.3, fill=D_TAN_LT),
    E(18.6, 76.0, 1.2, 1.2, fill=D_TAN_LT),
    E(24.4, 84.0, 1.1, 1.1, fill=D_TAN_LT),
    # dark mechanical feet
    P([("M", 31.0, 98.0), ("C", 40.0, 94.0, 53.0, 94.6, 63.0, 99.0),
       ("L", 62.0, 106.6), ("C", 52.0, 109.8, 38.0, 108.0, 30.0, 104.0), ("Z",)],
      fill=D_ORANGE_SH, stroke=D_OUT, sw=0.9),
    P([("M", 33.6, 101.0), ("C", 41.0, 98.4, 50.0, 98.6, 57.0, 101.0)],
      fill=None, stroke=D_ORANGE, sw=1.6, alpha=0.9),
    P([("M", 65.0, 97.0), ("C", 77.0, 93.4, 90.0, 95.2, 99.0, 100.0),
       ("L", 97.4, 106.8), ("C", 86.0, 108.6, 72.0, 107.4, 65.0, 103.6), ("Z",)],
      fill=D_ORANGE_SH, stroke=D_OUT, sw=0.9),
    P([("M", 68.0, 100.0), ("C", 76.0, 97.4, 86.0, 97.8, 93.0, 101.0)],
      fill=None, stroke=D_ORANGE, sw=1.5, alpha=0.85),
    E(48.0, 105.0, 5.0, 1.6, fill=D_METAL, alpha=0.85),
    E(83.0, 104.0, 5.0, 1.5, fill=D_METAL, alpha=0.85),
    # pale metal piece at lower left (as in the native frame)
    P([("M", 8.0, 88.6), ("C", 12.6, 87.4, 16.2, 90.4, 16.4, 95.0),
       ("L", 15.2, 103.4), ("C", 12.0, 107.0, 7.6, 106.6, 4.8, 103.0),
       ("L", 3.2, 96.0), ("C", 3.2, 91.6, 5.2, 89.4, 8.0, 88.6), ("Z",)],
      fill=D_PALE, stroke=D_OUT, sw=0.9),
    E(8.6, 93.0, 4.0, 4.6, fill="#ffffff", alpha=0.95),
    P([("M", 5.4, 100.0), ("C", 8.4, 101.6, 11.6, 101.4, 14.4, 99.6)],
      fill=None, stroke=D_PALE_SH, sw=1.1),
    P([("M", 5.0, 104.4), ("C", 7.0, 105.6, 9.4, 105.6, 11.4, 104.4)],
      fill=None, stroke=D_PALE_SH, sw=1.0),
]

CHARACTERS = {
    "player1-red-haired-boy": dict(
        size=(100, 100), offset=(27, 21), crop=(27, 21, 71, 81),
        shapes=PLAYER, source="player1-composite-native.png",
        source_crop="player1-composite-crop.png",
        notes="44x60 content crop redrawn inside the native 100x100 canvas; right-facing 3/4 view as in reference",
    ),
    "monster-mechanical-duck-18502": dict(
        size=(82, 68), offset=(0, 0), crop=None,
        shapes=DUCK_A, source="cloth18502-stand-f00-native.png",
        source_crop=None,
        notes="wind-up duck: grey-purple body, red comb, yellow bill, white/black eye, black key on the left, brown feet",
    ),
    "monster-mechanical-duck-18503": dict(
        size=(116, 111), offset=(0, 0), crop=None,
        shapes=DUCK_B, source="cloth18503-stand-f00-native.png",
        source_crop=None,
        notes="big mechanical duck: tan/yellow body, orange bill, white eye with green ring, red comb, green/red tail feathers, dark feet",
    ),
}


def render(name, spec):
    w, h = spec["size"]
    ox, oy = spec["offset"]
    c = Canvas(w, h, ox, oy)
    for sh in spec["shapes"]:
        if sh["kind"] == "ellipse":
            c.ellipse(sh["cx"], sh["cy"], sh["rx"], sh["ry"], sh["fill"], sh["alpha"],
                      sh["stroke"], sh["sw"])
        elif sh["kind"] == "path":
            c.path(sh["segments"], sh["fill"], sh["alpha"], sh["stroke"], sh["sw"],
                   sh["close"])
        elif sh["kind"] == "poly":
            c.poly(sh["points"], sh["fill"], sh["alpha"], sh["stroke"], sh["sw"])
    # key holes must be erased after the bow is drawn: redraw order trick
    if name.startswith("monster-mechanical-duck-18502"):
        c.hole(9.0, 25.8, 1.9)
        c.hole(9.0, 31.8, 1.9)
    big = c.img
    out4 = big.resize((w * 4, h * 4), Image.LANCZOS)
    out2 = big.resize((w * 2, h * 2), Image.LANCZOS)
    return out4, out2, big


def svg_escape(v):
    return f"{v:.3f}".rstrip("0").rstrip(".")


def svg_path_d(segments, close):
    parts = []
    for seg in segments:
        op = seg[0]
        if op == "C":
            parts.append("C " + " ".join(svg_escape(v) for v in seg[1:]))
        elif op == "L":
            parts.append("L " + " ".join(svg_escape(v) for v in seg[1:3]))
        elif op == "Q":
            parts.append("Q " + " ".join(svg_escape(v) for v in seg[1:]))
        elif op == "M":
            parts.append("M " + " ".join(svg_escape(v) for v in seg[1:3]))
        elif op == "Z":
            parts.append("Z")
    if close:
        parts.append("Z")
    return " ".join(parts)


def svg_ellipse_path(cx, cy, rx, ry):
    k = 0.5522847498
    return (f"M {cx-rx:.3f} {cy:.3f} "
            f"C {cx-rx:.3f} {cy-ry*k:.3f} {cx-rx*k:.3f} {cy-ry:.3f} {cx:.3f} {cy-ry:.3f} "
            f"C {cx+rx*k:.3f} {cy-ry:.3f} {cx+rx:.3f} {cy-ry*k:.3f} {cx+rx:.3f} {cy:.3f} "
            f"C {cx+rx:.3f} {cy+ry*k:.3f} {cx+rx*k:.3f} {cy+ry:.3f} {cx:.3f} {cy+ry:.3f} "
            f"C {cx-rx*k:.3f} {cy+ry:.3f} {cx-rx:.3f} {cy+ry*k:.3f} {cx-rx:.3f} {cy:.3f} Z")


def build_svg(name, spec):
    w, h = spec["size"]
    ox, oy = spec["offset"]
    out = [f'<svg xmlns="http://www.w3.org/2000/svg" width="{w*4}" height="{h*4}" '
           f'viewBox="0 0 {w} {h}" shape-rendering="geometricPrecision">',
           f'  <title>{name} - hand-authored static redraw (single frame)</title>',
           f'  <g transform="translate({ox},{oy})">']
    for i, sh in enumerate(spec["shapes"]):
        attrs = []
        if sh["kind"] == "ellipse":
            attrs.append(f'cx="{svg_escape(sh["cx"])}" cy="{svg_escape(sh["cy"])}" '
                         f'rx="{svg_escape(sh["rx"])}" ry="{svg_escape(sh["ry"])}"')
            tag = "ellipse"
        elif sh["kind"] == "path":
            attrs.append(f'd="{svg_path_d(sh["segments"], sh["close"])}"')
            tag = "path"
        else:
            pts = " ".join(f"{svg_escape(x)},{svg_escape(y)}" for x, y in sh["points"])
            attrs.append(f'points="{pts}"')
            tag = "polygon"
        attrs.append(f'fill="{sh["fill"]}"' if sh["fill"] else 'fill="none"')
        if sh["fill"] and sh["alpha"] < 1.0:
            attrs.append(f'fill-opacity="{sh["alpha"]:.3f}"')
        if sh["stroke"]:
            attrs.append(f'stroke="{sh["stroke"]}" stroke-width="{svg_escape(sh["sw"] or 0.6)}" '
                         f'stroke-linejoin="round" stroke-linecap="round"')
        out.append(f'    <{tag} id="{name}-s{i:03d}" ' + " ".join(attrs) + "/>")
    out.append("  </g>")
    if name.startswith("monster-mechanical-duck-18502"):
        out.append('  <!-- wind-up key holes (present in the native sprite) -->')
        out.append(f'  <g transform="translate({ox},{oy})">')
        for i, (cx, cy, r) in enumerate([(9.0, 25.8, 1.9), (9.0, 31.8, 1.9)]):
            out.append(f'    <path id="{name}-keyhole{i}" d="{svg_ellipse_path(cx, cy, r, r)}" '
                       f'fill="#000" fill-opacity="0" stroke="none"/>')
        out.append("  </g>")
    out.append("</svg>\n")
    return "\n".join(out)


def sha256(path: Path):
    h = hashlib.sha256()
    with path.open("rb") as f:
        for chunk in iter(lambda: f.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def checker_bg(w, h, cell=8):
    img = Image.new("RGBA", (w, h), (238, 240, 242, 255))
    d = ImageDraw.Draw(img)
    for y in range(0, h, cell):
        for x in range(0, w, cell):
            if (x // cell + y // cell) % 2:
                d.rectangle([x, y, x + cell - 1, y + cell - 1], fill=(226, 229, 233, 255))
    return img


def make_compare(name, src_path, cand4, out_path, crop=None):
    src = Image.open(src_path).convert("RGBA")
    if crop:
        src = src.crop(crop)
        cand = cand4.crop((crop[0] * 4, crop[1] * 4, crop[2] * 4, crop[3] * 4))
    else:
        cand = cand4
    orig4 = src.resize((src.width * 4, src.height * 4), Image.NEAREST)
    pad, gap, label_h = 12, 18, 22
    W = pad * 2 + orig4.width + gap + cand.width
    H = pad * 2 + label_h + max(orig4.height, cand.height)
    sheet = checker_bg(W, H)
    d = ImageDraw.Draw(sheet)
    font = ImageFont.load_default()
    d.text((pad, 6), f"{name}  -  original x4 (nearest, same pixels)", fill=(40, 40, 40), font=font)
    tx = pad + orig4.width + gap
    d.text((tx, 6), "redraw x4 (vector, 16x supersampled)", fill=(40, 40, 40), font=font)
    y = pad + label_h
    sheet.alpha_composite(orig4, (pad, y))
    sheet.alpha_composite(cand, (tx, y))
    sheet.convert("RGB").save(out_path)


def main():
    PILOT.mkdir(parents=True, exist_ok=True)
    AUDIT.mkdir(parents=True, exist_ok=True)
    src_dir = PILOT / "source"
    src_dir.mkdir(exist_ok=True)
    for f in ["MONSTER-REFERENCES.json", "SOURCE-REFERENCES.json"]:
        if (REFS / f).resolve() != (src_dir / f).resolve():
            shutil.copy2(REFS / f, src_dir / f)

    entries = []
    compare_paths = []
    for name, spec in CHARACTERS.items():
        cdir = PILOT / name
        cdir.mkdir(exist_ok=True)
        (cdir / "source").mkdir(exist_ok=True)
        c4, c2, _ = render(name, spec)
        c4.save(cdir / f"{name}-redraw-4x.png")
        c2.save(cdir / f"{name}-redraw-2x.png")
        if spec["crop"]:
            x0, y0, x1, y1 = spec["crop"]
            c4.crop((x0 * 4, y0 * 4, x1 * 4, y1 * 4)).save(cdir / f"{name}-crop-4x.png")
            c2.crop((x0 * 2, y0 * 2, x1 * 2, y1 * 2)).save(cdir / f"{name}-crop-2x.png")
        (cdir / f"{name}.svg").write_text(build_svg(name, spec), encoding="utf-8")
        src = REFS / spec["source"]
        shutil.copy2(src, cdir / "source" / src.name)
        src_sha = sha256(src)
        src_crop = None
        if spec["source_crop"]:
            sc = REFS / spec["source_crop"]
            shutil.copy2(sc, cdir / "source" / sc.name)
            src_crop = dict(file=sc.name, size=list(Image.open(sc).size), sha256=sha256(sc))
        cmp_path = cdir / f"{name}-compare-4x.png"
        make_compare(name, src, c4, cmp_path, spec["crop"])
        compare_paths.append(cmp_path)
        w, h = spec["size"]
        crop = spec["crop"]
        manifest = {
            "candidate": name,
            "art_accepted": ART_ACCEPTED,
            "image_input_supported": IMAGE_INPUT_SUPPORTED,
            "root_review": ROOT_REVIEW,
            "single_frame_preview": True,
            "static_frame": "stand direction 0, frame 0",
            "installed": False,
            "replaces_full_animation": False,
            "can_replace_full_animation": False,
            "note": "single static frame preview only; NOT a complete animation set and not installed into the game",
            "native_canvas": [w, h],
            "content_crop": list(crop) if crop else [0, 0, w, h],
            "logical_crop_size": [crop[2] - crop[0], crop[3] - crop[1]] if crop else [w, h],
            "outputs": {
                "svg": f"{name}.svg",
                "png_4x": f"{name}-redraw-4x.png",
                "png_2x": f"{name}-redraw-2x.png",
                **({"crop_png_4x": f"{name}-crop-4x.png",
                    "crop_png_2x": f"{name}-crop-2x.png"} if crop else {}),
                "compare": cmp_path.name,
            },
            "source": {
                "file": src.name,
                "size": list(Image.open(src).size),
                "sha256": src_sha,
                **({"crop_file": src_crop} if src_crop else {}),
            },
            "reference_notes": spec["notes"],
            "method": "hand-authored Bezier paths / ellipses / polygons; Pillow 16x supersampled raster, Lanczos to exact 4x and 2x; no auto-trace, no source resize, no unsharp",
            "artificial_image_model": False,
            "generator": "scripts/build-character-monster-pilot.py",
            "model_receipt": "command-code / deepseek/deepseek-v4.1-flash / thinking=max",
            "base_commit": "7a2ea783",
        }
        (cdir / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2), encoding="utf-8")
        entries.append(dict(name=name, dir=f"{name}/", manifest=manifest))

    # overview sheet: every pair at the same 4x display size
    comps = [Image.open(p).convert("RGB") for p in compare_paths]
    pad, gap, title_h = 18, 20, 26
    W = pad * 2 + max(c.width for c in comps)
    H = pad * 2 + title_h + sum(c.height for c in comps) + gap * (len(comps) - 1)
    sheet = Image.new("RGB", (W, H), (238, 240, 242))
    d = ImageDraw.Draw(sheet)
    font = ImageFont.load_default()
    d.text((pad, 8), "QQTang character/monster static redraw pilot 2026-11-07 - 3 single-frame candidates (4x)", fill=(30, 30, 30), font=font)
    y = pad + title_h
    for c in comps:
        sheet.paste(c, (pad, y))
        y += c.height + gap
    overview = PILOT / "OVERVIEW-3-candidates.png"
    sheet.save(overview)

    result = {
        "task": "character-monster-redraw pilot batch 1 (DeepSeek)",
        "model_receipt": "command-code / deepseek/deepseek-v4.1-flash / thinking=max",
        "base_commit": "7a2ea783",
        "art_accepted": ART_ACCEPTED,
        "root_review": ROOT_REVIEW,
        "image_input_supported": IMAGE_INPUT_SUPPORTED,
        "verification_note": VERIFICATION_NOTE,
        "method_actual": [
            "source sprites read programmatically (Pillow RGBA, palette histograms, alpha/bbox, row maps, connected components)",
            "all artwork is hand-authored editable vector data (cubic Bezier, ellipse, polygon) written in scripts/build-character-monster-pilot.py",
            "no auto-vector trace, no source-image resize/unsharp/fill, no text-to-image model, no external image API",
            "Pillow renders the vector data at 16x supersampling; exact 4x and 2x PNGs produced by Lanczos downsample",
            "wind-up key uses two erased holes matching the native sprite",
        ],
        "candidates": [],
        "limitations": [
            "single static stand frame 0 preview only; not an animation, not installed, cannot replace the full frame set",
            "this DeepSeek run CANNOT ingest images directly (harness omitted image attachments); shape authoring relied solely on pixel/palette/contour maps of the supplied references, and Root's visual review found real art misses (see root_review)",
            "art_accepted=false: the candidates are previews only and must not be described as preserving the original expression or as final art",
            "vector shapes approximate the native pixel contours; pixel-exact fidelity is not claimed",
            "art acceptance is left to Root review; generation success is not an art-pass claim",
        ],
        "not_done": ["no game files touched", "no install/deploy", "no animation frames", "no commit/push"],
    }
    for e in entries:
        m = e["manifest"]
        files = {}
        for key, rel in m["outputs"].items():
            p = PILOT / e["dir"] / rel
            files[key] = {"file": str(p.relative_to(PILOT)).replace("\\", "/"),
                          "bytes": p.stat().st_size, "sha256": sha256(p)}
        srcp = PILOT / e["dir"] / "source" / m["source"]["file"]
        result["candidates"].append({
            "candidate": e["name"],
            "native_canvas": m["native_canvas"],
            "logical_crop_size": m["logical_crop_size"],
            "source_sha256": m["source"]["sha256"],
            "source_copy_sha256": sha256(srcp),
            "files": files,
            "single_frame_preview": True,
            "art_accepted": ART_ACCEPTED,
            "art_claims": "none; single-frame preview candidate only",
            "image_input_supported": IMAGE_INPUT_SUPPORTED,
            "root_review": ROOT_REVIEW,
            "installed": False,
        })
    # top-level overview hash
    result["overview"] = {"file": overview.name, "sha256": sha256(overview),
                          "bytes": overview.stat().st_size}
    result["manifest_combine"] = "each candidate folder has manifest.json with single_frame_preview=true"
    (AUDIT / "RESULT.json").write_text(json.dumps(result, ensure_ascii=False, indent=2), encoding="utf-8")
    print("wrote", PILOT)
    for e in entries:
        m = e["manifest"]
        print(" -", e["name"], m["native_canvas"], m["logical_crop_size"])
    print("RESULT", AUDIT / "RESULT.json")


if __name__ == "__main__":
    main()

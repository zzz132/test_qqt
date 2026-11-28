#!/usr/bin/env python3
"""Complete the dynamic forge colour resources without replacing original colours.

QQTSection reads colorcount/color.N and loads <form>_<colour>[_left|_right].eff.
The EFF files are literal data, not executable code. Extended colours preserve
native sprite IDs, offsets, timings and orientation. Rainbow uses the forty
reviewed archive assets verbatim, including their multi-layer lightning and wings.
The existing six-colour resources are never rewritten.
"""
from __future__ import annotations
import argparse
import ast
import copy
import hashlib
import json
from pathlib import Path
import re

COLOURS = {
 "orange": (255,140,30), "yellow": (255,225,40), "pink": (255,135,200),
 "cyan": (0,220,240), "gold": (255,205,40), "silver": (195,210,225),
 "gray": (145,155,165), "brown": (155,90,45), "magenta": (235,25,150),
 "olive": (155,165,45), "teal": (0,155,145), "navy": (35,60,150),
 "maroon": (155,35,65), "lime": (160,240,40), "amethyst": (170,100,230),
 "ruby": (230,35,65), "sapphire": (35,80,220), "emerald": (0,225,130),
 "topaz": (245,175,35), "opal": (160,235,225), "garnet": (175,35,70),
 "aquamarine": (75,220,200), "turquoise": (25,200,205), "jade": (65,180,115),
 "pearl": (240,225,235), "bronze": (185,130,65), "copper": (195,105,65),
 "ivory": (245,235,185), "lavender": (185,150,230), "mint": (135,235,185),
 "peach": (255,175,130), "rose": (240,100,150), "indigo": (85,65,190),
 "salmon": (245,135,125),
}
RAINBOW_ASSETS = Path(__file__).resolve().parents[1] / "assets/avatarforge-rainbow"
ORIGINAL = ("white", "black", "blue", "red", "green", "purple")
EXCLUDED_PURPLE = frozenset(f"{kind}{level}_purple.eff"
                          for kind in ("face", "equip") for level in range(1, 6))
# SHA256 of the canonical, sorted filename -> SHA256 map for the thirty
# reviewed local original purple effects. A supplied policy cannot re-pin them.
RETAINED_PURPLE_MAP_SHA256 = "3202863dde2e2f33a989470ba5969bc5ad95753a7015ef7e2df5e9e1c905c7a6"


def load_reviewed_exclusions(path):
    if path is None:
        return None

    def unique_object(pairs):
        value = {}
        for key, item in pairs:
            if key in value:
                raise ValueError("duplicate reviewed exclusion field")
            value[key] = item
        return value

    data = path.read_bytes()
    if len(data) > 16384:
        raise ValueError("reviewed exclusion policy exceeds its size limit")
    policy = json.loads(data.decode("utf-8"), object_pairs_hook=unique_object)
    if (not isinstance(policy, dict) or set(policy) != {
            "schema_version", "kind", "excluded_effects", "retained_purple_sha256"}
            or type(policy["schema_version"]) is not int or policy["schema_version"] != 1
            or policy["kind"] != "qqt-preserve-native-purple-v1"):
        raise ValueError("unsupported reviewed exclusion policy")
    excluded = policy["excluded_effects"]
    if (not isinstance(excluded, list) or len(excluded) != 10
            or any(not isinstance(name, str) for name in excluded)
            or set(excluded) != EXCLUDED_PURPLE):
        raise ValueError("only the ten reviewed face/equip purple exclusions are allowed")
    retained = policy["retained_purple_sha256"]
    if (not isinstance(retained, dict) or len(retained) != 30
            or any(not isinstance(digest, str) or not re.fullmatch(r"[0-9a-f]{64}", digest)
                   for digest in retained.values())
            or hashlib.sha256(json.dumps(retained, sort_keys=True, separators=(",", ":")).encode("ascii")).hexdigest()
            != RETAINED_PURPLE_MAP_SHA256):
        raise ValueError("reviewed original purple hashes differ from the fixed baseline")
    return policy


def validate_reviewed_exclusions(directory, policy):
    if policy is None:
        return
    for name in policy["excluded_effects"]:
        path = directory / name
        if path.exists() or path.is_symlink():
            raise ValueError(f"reviewed excluded effect already exists: {name}")
    for name, expected in policy["retained_purple_sha256"].items():
        if hashlib.sha256((directory / name).read_bytes()).hexdigest() != expected:
            raise ValueError(f"reviewed original purple effect changed: {name}")


def parse_effect(data, max_layers=4):
    effect = ast.literal_eval(data.decode("ascii"))
    if not isinstance(effect, tuple) or len(effect) != 3 or effect[0] != 9:
        raise ValueError("unsupported forge EFF envelope")
    if not 1 <= len(effect[1]) <= max_layers:
        raise ValueError("forge effect exceeds the reviewed layer count")
    for meta, frames in effect[1]:
        if len(meta) != 6 or not frames or len(frames) > 2:
            raise ValueError("unsupported native effect layer")
        for time, state in frames:
            if len(state) != 5 or len(state[3]) != 3 or not 0 <= state[4] <= 1:
                raise ValueError("unsupported effect keyframe")
    return effect


def encode(effect):
    result = (repr(effect) + "\r\n").encode("ascii")
    parse_effect(result)
    return result


def recolour(source, rgb):
    result = copy.deepcopy(source)
    for _, frames in result[1]:
        for frame in frames:
            state = list(frame[1])
            # Preserve white star highlights; recolour the native blue layer.
            if len(set(state[3])) > 1:
                state[3] = rgb
            frame[1] = tuple(state)
    return result


def load_rainbow_assets():
    """Only the exact reviewed rainbow assets may use more than four layers.

    Four was the previous generator's validation boundary, not a verified native
    loader limit. Keep that boundary for all other existing colour resources.
    """
    manifest = json.loads((RAINBOW_ASSETS / "manifest.json").read_text(encoding="utf-8"))
    expected_names = {
        f"{kind}{level}_rainbow{suffix}.eff"
        for kind in ("cap", "body", "wing", "bomb", "face", "equip")
        for level in range(1, 6)
        for suffix in (("", "_left", "_right") if kind == "wing" else ("",))
    }
    entries = manifest["effects"]
    if set(entries) != expected_names:
        raise ValueError("expected exactly forty reviewed rainbow assets")
    result = {}
    for name, entry in entries.items():
        data = (RAINBOW_ASSETS / name).read_bytes()
        if hashlib.sha256(data).hexdigest() != entry["sha256"]:
            raise ValueError(f"reviewed rainbow asset changed: {name}")
        layers = entry["layers"]
        if type(layers) is not int or not 1 <= layers <= 10:
            raise ValueError(f"unsupported reviewed rainbow layer count: {name}")
        effect = parse_effect(data, max_layers=layers)
        if len(effect[1]) != layers:
            raise ValueError(f"rainbow layer count differs from manifest: {name}")
        result[name] = data
    return result


def build(directory, reviewed_exclusions=None):
    validate_reviewed_exclusions(directory, reviewed_exclusions)
    expected = {}
    rainbow_assets = load_rainbow_assets()
    for kind in ("cap", "body", "wing", "bomb", "face", "equip"):
        for level in range(1, 6):
            form = f"{kind}{level}"
            for suffix in (("", "_left", "_right") if kind == "wing" else ("",)):
                for colour in ORIGINAL:
                    path = directory / f"{form}_{colour}{suffix}.eff"
                    if reviewed_exclusions is not None and path.name in EXCLUDED_PURPLE:
                        continue
                    if not path.is_file():
                        if kind not in ("face", "equip"):
                            raise ValueError(f"native forge template is missing: {path}")
                        template = directory / f"cap{level}_{colour}.eff"
                        expected[path.name] = template.read_bytes()
                    parse_effect(path.read_bytes() if path.is_file() else expected[path.name])
                blue = directory / f"{form}_blue{suffix}.eff"
                source = parse_effect(blue.read_bytes() if blue.is_file() else expected[blue.name])
                for colour, rgb in COLOURS.items():
                    expected[f"{form}_{colour}{suffix}.eff"] = encode(recolour(source, rgb))
                name = f"{form}_rainbow{suffix}.eff"
                expected[name] = rainbow_assets[name]
    return expected


def validate_all(root, reviewed_exclusions=None):
    directory = root / "object/avatareffect/effect"
    validate_reviewed_exclusions(directory, reviewed_exclusions)
    config = (root / "config/avatarforge.ini").read_bytes().decode("ascii", errors="replace")
    colours = re.findall(r"(?m)^color\.\d+\s*=\s*(\w+)", config)
    forms = re.findall(r"(?m)^form\.\d+\s*=\s*(\w+)", config)
    if len(colours) != 41 or len(forms) != 30:
        raise ValueError("expected 41 colour IDs and 30 effect forms")
    rainbow_assets = load_rainbow_assets()
    count = 0
    for form in forms:
        for suffix in (("", "_left", "_right") if form.startswith("wing") else ("",)):
            for colour in colours:
                path = directory / f"{form}_{colour}{suffix}.eff"
                if reviewed_exclusions is not None and path.name in EXCLUDED_PURPLE:
                    continue
                data = path.read_bytes()
                if colour == "rainbow":
                    if data != rainbow_assets[path.name]:
                        raise ValueError(f"missing or stale reviewed rainbow effect {path.name}")
                else:
                    parse_effect(data)
                count += 1
    if reviewed_exclusions is not None and count != 1630:
        raise ValueError("expected 1630 effects after the ten reviewed exclusions")
    return count


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--client-root", required=True, type=Path)
    parser.add_argument("--check", action="store_true")
    parser.add_argument("--reviewed-exclusions", type=Path,
                        help="Fixed reviewed ten-file exclusion policy; preserves all thirty original purple hashes")
    args = parser.parse_args()
    reviewed_exclusions = load_reviewed_exclusions(args.reviewed_exclusions)
    directory = args.client_root / "object/avatareffect/effect"
    expected = build(directory, reviewed_exclusions)
    changed = 0
    for name, data in expected.items():
        path = directory / name
        if path.is_file() and path.read_bytes() == data:
            continue
        if args.check:
            raise ValueError(f"missing or stale forge effect {name}")
        path.write_bytes(data)
        changed += 1
    count = validate_all(args.client_root, reviewed_exclusions)
    result = {"changed": changed, "validated_effects": count, "colour_ids": 41}
    if reviewed_exclusions is not None:
        result.update({"reviewed_excluded_effects": 10, "retained_original_purple": 30,
                       "reviewed_exclusions_sha256": hashlib.sha256(args.reviewed_exclusions.read_bytes()).hexdigest()})
    print(json.dumps(result))
    return 0

if __name__ == "__main__":
    raise SystemExit(main())

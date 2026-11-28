"""Build a supplemental high-resolution index for an already-published QQTang master atlas."""
import argparse
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
import hashlib
import json
import os
from pathlib import Path
import shutil
import tempfile

from build_hd_masters import INDEX_HEADER, RECORD, TAB_HEADER, make_plane, room_tabs, rows_by_key


def build(active, donor, output, event_aliases, jobs):
    active, donor, output = active.resolve(strict=True), donor.resolve(strict=True), output.resolve()
    if output.exists() or any(output.is_relative_to(source) or source.is_relative_to(output) for source in (active, donor)):
        raise ValueError("Choose a new staging directory outside both source atlases")
    if not 1 <= jobs <= 32:
        raise ValueError("Expected 1–32 workers")
    master_dir = active / "masters"
    base_index = active / "index.bin"
    master_index = master_dir / "index.bin"
    if (master_dir / "base.sha256").read_bytes() != hashlib.sha256(base_index.read_bytes()).digest():
        raise ValueError("The active master and retail catalogs do not match")
    master = rows_by_key(master_index)
    protected = room_tabs(TAB_HEADER)
    sources = [(active, rows_by_key(base_index)), (donor, rows_by_key(donor / "index.bin"))]

    def match(item):
        key, (w, h, W, H, expected) = item
        if key in protected:
            if (W, H) != (2*w, 2*h):
                raise ValueError("Invalid protected room tab")
            return key, None
        alternatives = []
        for priority, (root, rows) in enumerate(sources):
            candidate = rows.get(key)
            if candidate is None or candidate[:2] != (w, h):
                continue
            sw, sh, digest = candidate[2:]
            if (sw, sh) in ((2*w, 2*h), (4*w, 4*h)):
                alternatives.append((-sw, priority, root, candidate))
        tried = set()
        for _, _, root, candidate in sorted(alternatives):
            sw, sh, digest = candidate[2:]
            if digest in tried:
                continue
            tried.add(digest)
            _, size, reduced = make_plane(root, (digest, w, h, sw, sh, False))
            if size == (W, H) and reduced == expected:
                return key, (root, candidate)
        return key, None

    with ThreadPoolExecutor(max_workers=jobs) as workers:
        selected = {key: found for key, found in workers.map(match, master.items()) if found}
    if event_aliases:
        # The shipping 1.4 event catalog explicitly relabelled these four legacy frames.
        for row in json.loads(event_aliases.read_bytes())["frames"]:
            alias, current = (bytes.fromhex(row[name]) for name in ("legacy", "current"))
            if master[alias] != master[current] or master[current][4].hex() != row["master"] or current not in selected:
                raise ValueError("Event alias differs from the current event master")
            selected[alias] = selected[current]

    if not selected:
        raise ValueError("No high-resolution artwork matched the active master")
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(dir=output.parent) as work:
        stage = Path(work) / "qqt-hd"
        store = stage / "pixels"
        stretch = stage / "stretch"
        store.mkdir(parents=True)
        stretch.mkdir()
        installed = set(os.listdir(active / "pixels"))
        dimensions = Counter()
        for source, row in selected.values():
            w, h, sw, sh, digest = row
            dimensions[sw//w] += 1
            name = digest.hex() + ".bin"
            if name in installed:
                continue
            original = source / "pixels" / name
            try:
                os.link(original, store / name)
            except OSError:
                shutil.copyfile(original, store / name)
            installed.add(name)
        index = INDEX_HEADER.pack(b"QQTHDIM1", len(selected)) + b"".join(
            RECORD.pack(key, *selected[key][1]) for key in sorted(selected))
        (stretch / "base.sha256").write_bytes(hashlib.sha256(master_index.read_bytes()).digest())
        (stretch / "index.bin").write_bytes(index)
        stage.rename(output)
    print(f"{len(selected)} stretch records, {len(protected & master.keys())} protected tabs, "
          f"{dimensions[2]} double and {dimensions[4]} quadruple resolution")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ("active", "donor", "out"):
        parser.add_argument("--" + name, type=Path, required=True)
    parser.add_argument("--event-aliases", type=Path)
    parser.add_argument("--jobs", type=int, default=6)
    args = parser.parse_args()
    build(args.active, args.donor, args.out, args.event_aliases, args.jobs)

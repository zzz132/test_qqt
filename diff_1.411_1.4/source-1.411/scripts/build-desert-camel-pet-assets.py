"""Slice approved imagegen atlases into QQTang DIMG resources.
Artwork stays in the source PNGs. This is deterministic format, palette,
alpha, scale and anchor normalization for the original client's renderer.
"""
import hashlib
import importlib.util
import json
from pathlib import Path
import struct

import numpy as np
from PIL import Image, ImageDraw, ImageFont

ROOT = Path(__file__).resolve().parents[1]
ART = ROOT / "assets/desert-camel-pet-20261004"
PAYLOAD = ROOT / ".cache/original-pet-generation/camel"
# Original No.1 beast (alpaca), Pet25028: models 43/44 have maximum
# stand/walk silhouette heights 69/86, with their feet at canvas y=86.
# Match height, retaining the approved camel silhouette aspect ratio.
STAGES = [("growth", 129, (100, 69)), ("adult", 130, (100, 86))]
GROUND_ANCHOR = (50, 86)
# Keep both rounds: the user asked for 75% of the shipped enlarged size,
# not 131% of stable or a further scale of an already generated image.
PREVIOUS_SCALE_PERCENT = 175
VISIBLE_SCALE_PERCENT = 75
DIRECTIONS = ["right", "back", "left", "front"]
# Generated cutouts have faint background halos. The opaque sprite core is
# consistently >=224; remove halos before independent antialiased sampling.
ALPHA_CUTOFF = 224
spec = importlib.util.spec_from_file_location("pet_encoder", Path(__file__).with_name("build-hellfire-pet-assets.py"))
encoder = importlib.util.module_from_spec(spec)
spec.loader.exec_module(encoder)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def slice_frames(path):
    image = Image.open(path).convert("RGBA")
    if image.size != (1536, 1024):
        raise ValueError("Unexpected atlas dimensions: " + str(path))
    alpha = np.asarray(image)[:, :, 3]
    energy = np.count_nonzero(alpha >= ALPHA_CUTOFF, axis=1)
    rows = [0]
    for low, high in [(230, 300), (475, 550), (720, 790)]:
        gap = low + int(np.argmin(energy[low:high]))
        if energy[gap]:
            raise ValueError("Overlapping atlas rows")
        rows.append(gap)
    rows.append(image.height)
    output = []
    for row in range(4):
        e = np.count_nonzero(alpha[rows[row]:rows[row + 1]] >= ALPHA_CUTOFF, axis=0)
        columns = [0]
        for boundary in range(1, 6):
            low, high = boundary * 256 - 32, boundary * 256 + 32
            gap = low + int(np.argmin(e[low:high]))
            if e[gap]:
                raise ValueError("Overlapping atlas columns: %s row %d boundary %d (minimum %d)" % (path.name, row, boundary, e[gap]))
            columns.append(gap)
        columns.append(image.width)
        for col in range(6):
            cell = image.crop((columns[col], rows[row], columns[col + 1], rows[row + 1]))
            a = np.asarray(cell)[:, :, 3]
            ys, xs = np.where(a >= ALPHA_CUTOFF)
            if not len(xs):
                raise ValueError("Empty atlas cell")
            if (col == 0 and min(xs) < 1) or (col == 5 and max(xs) >= cell.width - 1):
                raise ValueError("Clipped atlas edge")
            box = (max(0, int(xs.min()) - 1), max(0, int(ys.min()) - 1),
                   min(cell.width, int(xs.max()) + 2), min(cell.height, int(ys.max()) + 2))
            output.append((cell.crop(box), [columns[col] + box[0], rows[row] + box[1],
                                           columns[col] + box[2], rows[row] + box[3]]))
    return output


def normalize(image, size):
    # Remove the generated atlas halo BEFORE filtering. Resample the approved
    # high resolution source independently for native and HD; never enlarge a
    # quantized/native sprite. DIMG mode8 supports antialiased RGBA edges.
    rgba = np.asarray(image).copy()
    rgba[rgba[:, :, 3] < ALPHA_CUTOFF] = 0
    rgba[rgba[:, :, 3] >= ALPHA_CUTOFF, 3] = 255
    resized = Image.fromarray(rgba).resize(size, Image.Resampling.LANCZOS)
    output = np.asarray(resized).copy()
    output[output[:, :, 3] < 4] = 0
    return Image.fromarray(output)


def main():
    PAYLOAD.mkdir(parents=True, exist_ok=True)
    manifest_path = PAYLOAD / "manifest.json"
    previous_files = json.loads(manifest_path.read_text(encoding="utf-8"))["files"] if manifest_path.exists() else {}
    groups = {(stage, action): slice_frames(ART / "source" / (stage + "_" + action + ".png"))
              for stage, _, _ in STAGES for action in ("stand", "walk")}
    records, files, index, rendered = [], {}, {}, {}

    def write(relative, data):
        p = PAYLOAD / relative
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_bytes(data)
        files[relative] = sha(data)

    def hd_plane(key, image, logical):
        blob = b"QTHDPIX1" + struct.pack("<2I", *image.size) + np.asarray(image)[:, :, [2, 1, 0, 3]].tobytes()
        digest = sha(blob)
        record = bytes.fromhex(key) + struct.pack("<4I", *logical, *image.size) + bytes.fromhex(digest)
        if key in index and index[key] != record:
            raise ValueError("Conflicting HD plane")
        index[key] = record
        write("res/qqt-hd/pixels/" + digest + ".bin", blob)

    for stage, model, limit in STAGES:
        stage_groups = [groups[(stage, action)] for action in ("stand", "walk")]
        scale = min(limit[0] / max(f.width for g in stage_groups for f, _ in g),
                    limit[1] / max(f.height for g in stage_groups for f, _ in g))
        for action in ("stand", "walk"):
            native, hd, offsets = [], [], []
            for number, (frame, rect) in enumerate(groups[(stage, action)]):
                size = (max(1, round(frame.width * scale)), max(1, round(frame.height * scale)))
                previous_size = tuple(max(1, (v * PREVIOUS_SCALE_PERCENT + 50) // 100) for v in size)
                size = tuple(max(1, (v * VISIBLE_SCALE_PERCENT + 50) // 100) for v in previous_size)
                small = normalize(frame, size)
                physical = normalize(frame, (size[0] * 2, size[1] * 2))
                x, y = GROUND_ANCHOR[0] - size[0] // 2, GROUND_ANCHOR[1] - size[1]
                native.append(small); hd.append(physical); offsets.append((x, y))
                records.append(dict(stage=stage, model=model, action=action, frame=number,
                                    direction=DIRECTIONS[number // 6], source_rect=rect,
                                    previous_logical_size=list(previous_size), logical_size=list(size),
                                    native_offset=[x, y], ground_anchor=list(GROUND_ANCHOR)))
                frame_dir = ART / "native" / (stage + "_" + action)
                frame_dir.mkdir(parents=True, exist_ok=True)
                small.save(frame_dir / ("%02d.png" % number))
            raw, keys = encoder.encode(native, offsets=offsets)
            write("object/pet/pet%d_%s.img" % (model, action), raw)
            for key, physical, small in zip(keys, hd, native):
                hd_plane(key, physical, small.size)
            rendered[(stage, action)] = native

        # Preserve aspect ratio inside the established 50x50 pet icon frame.
        source = groups[(stage, "stand")][0][0]
        factor = min(84 / source.width, 84 / source.height)
        portrait = normalize(source, (round(source.width * factor), round(source.height * factor)))
        icon_hd = Image.new("RGBA", (100, 100))
        draw = ImageDraw.Draw(icon_hd)
        draw.rectangle((2, 2, 97, 97), fill=(22, 110, 165, 255))
        draw.rectangle((6, 6, 93, 93), fill=(207, 243, 255, 255))
        icon_hd.alpha_composite(portrait, ((100 - portrait.width) // 2, (100 - portrait.height) // 2))
        icon = icon_hd.resize((50, 50), Image.Resampling.LANCZOS)
        raw, keys = encoder.encode([icon], mode=3, canvas=(50, 50), directions=1)
        write("res/uiRes/icon/pet/pet%d.img" % model, raw)
        if stage == "growth":
            write("res/uiRes/icon/petcard/petcard28080.img", raw)
        hd_plane(keys[0], icon_hd, (50, 50))

    write("res/qqt-hd/index.bin", b"QQTHDIM1" + struct.pack("<I", len(index)) +
          b"".join(index[k] for k in sorted(index)))
    manifest = dict(schema_version=1, pet_type_id=25915, card_item_id=28080,
                    model_ids=[100, 129, 130], starter_model_id=100, hd_upload_keys=len(index),
                    visible_scale_from_previous_revision=0.75, previous_scale_from_stable_revision=1.75,
                    scale_rounding="stable rounded frame -> 175% rounded -> 75% rounded",
                    previous_revision_commit="9e77e1e", scale_baseline_commit="4b689493c520c859db9397c1a82413ad70a1b3e4",
                    scaled_models=[129, 130], icons_rescaled=False,
                    resampling="LANCZOS from approved atlas independently at 1x/2x",
                    source_alpha_cutoff=ALPHA_CUTOFF, directions=DIRECTIONS,
                    scale_reference=dict(pet_type_id=25028, growth_model=43, adult_model=44,
                                         baseline_height_caps=[69, 86], previous_height_caps=[121, 151],
                                         output_height_caps=[91, 113], ground_anchor=list(GROUND_ANCHOR)),
                    approved_source_sha256=sha((ART / "approved-design.png").read_bytes()),
                    frames=records, files=files)
    (PAYLOAD / "manifest.json").write_text(json.dumps(manifest, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")

    # Preserve obsolete planes outside the embedded production payload. The
    # shipped PNGs, DIMG, manifest and source art remain available for reuse.
    for relative, expected in previous_files.items():
        if relative in files or not relative.startswith("res/qqt-hd/pixels/"):
            continue
        path = PAYLOAD / relative
        if (path.suffix != ".bin" or len(path.stem) != 64 or path.is_symlink()
                or not path.resolve().is_relative_to(PAYLOAD.resolve())):
            raise ValueError("Unsafe obsolete generated plane: " + str(path))
        if path.exists():
            if sha(path.read_bytes()) != expected:
                raise ValueError("Modified obsolete generated plane: " + str(path))
            archived = ART / "source" / "previous-enlarged" / "resources" / relative
            archived.parent.mkdir(parents=True, exist_ok=True)
            if archived.exists():
                if sha(archived.read_bytes()) != expected:
                    raise ValueError("Conflicting archived plane: " + str(archived))
                path.unlink()  # Only discard the verified duplicate; archive stays.
            else:
                path.replace(archived)

    sheet = Image.new("RGB", (1100, 1520), (223, 239, 242))
    draw = ImageDraw.Draw(sheet)
    for row, direction in enumerate(DIRECTIONS):
        for col, (stage, _, _) in enumerate(STAGES):
            im = rendered[(stage, "stand")][row * 6]
            x, y = col * 550, row * 380
            sheet.paste(im, (x + 45, y + 330 - im.height), im)
            enlarged = im.resize((im.width * 2, im.height * 2), Image.Resampling.NEAREST)
            sheet.paste(enlarged, (x + 210, y + 330 - enlarged.height), enlarged)
            draw.text((x + 20, y + 345), stage + " / " + direction + " / native + 2x", fill=(24, 52, 72))
    sheet.save(ART / "native-scale-preview.png")
    for action in ("stand", "walk"):
        contact = Image.new("RGB", (2160, 3040), (223, 239, 242))
        draw = ImageDraw.Draw(contact)
        for stage_index, (stage, _, _) in enumerate(STAGES):
            for row, direction in enumerate(DIRECTIONS):
                y = (stage_index * 4 + row) * 380
                draw.text((15, y + 8), stage + " / " + action + " / " + direction + " / 2x", fill=(24, 52, 72))
                for frame in range(6):
                    im = rendered[(stage, action)][row * 6 + frame]
                    enlarged = im.resize((im.width * 2, im.height * 2), Image.Resampling.NEAREST)
                    contact.paste(enlarged, (frame * 360 + (360 - enlarged.width) // 2, y + 355 - enlarged.height), enlarged)
        contact.save(ART / (action + "-frame-contact.png"))
    walk = []
    for frame in range(6):
        canvas = Image.new("RGB", (1600, 240), (223, 239, 242))
        for row in range(4):
            for col, (stage, _, _) in enumerate(STAGES):
                im = rendered[(stage, "walk")][row * 6 + frame]
                canvas.paste(im, (row * 400 + col * 200 + (200 - im.width) // 2, 210 - im.height), im)
        walk.append(canvas)
    walk[0].save(ART / "walk-native.gif", save_all=True, append_images=walk[1:], duration=120, loop=0)
    print(json.dumps(dict(frames=len(records), hd_upload_keys=len(index), files=len(files), models=[100, 129, 130])))


if __name__ == "__main__":
    main()
    from original_pet_archives import write_directory
    write_directory("camel", PAYLOAD)

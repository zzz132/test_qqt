"""Read-only PE evidence for the September 15 client coverage review.

This reports bytes at known sites, not gameplay acceptance or server deployment.
Usage: python audit-sept15-client.py OLD_CLIENT_ROOT CURRENT_CLIENT_ROOT OUTPUT_JSON
"""
from pathlib import Path
import argparse
import hashlib
import importlib.util
import json
import struct

SITES = {
    "region21": (0x5F39B0, 6),
    "local_bubble_tick": (0x43E461, 5),
    "local_bubble_action": (0x5CDD87, 5),
    "bubble_four_seconds": (0x606F28, 10),
    "buffer96": (0x610C3E, 5),
    "buffer96_consume": (0x610D80, 6),
    "hurt48": (0x602043, 6),
    "knockback": (0x5FED61, 5),
    "hurt_reaction": (0x606E6A, 5),
    "trap_target": (0x5F974D, 6),
    "trap_merge": (0x601CF7, 5),
    "freeze_more4": (0x5A41F4, 2),
    "framewait1": (0x432211, 1),
    "framewait2": (0x432221, 1),
    "relive_transition": (0x615DEA, 9),
    "machine_bomb_30": (0x6001A8, 10),
    "time6000": (0x616D6D, 7),
    "resize_style": (0x42B57A, 10),
    "resize_proc": (0x42B4A7, 10),
}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("old_root", type=Path)
    parser.add_argument("current_root", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    helper = Path(__file__).resolve().parents[1] / "deployment/9yue15/runtime/patches/client-frame-16ms.py"
    spec = importlib.util.spec_from_file_location("frame_evidence", helper)
    frame = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(frame)
    clients = [root / "runtime/client-patched/Client.exe" for root in (args.old_root, args.current_root)]
    # Never allow an evidence output to overwrite either input package.
    for root in (args.old_root.resolve(), args.current_root.resolve()):
        if args.output.resolve().is_relative_to(root):
            parser.error("output must be outside both input packages")
    result = {"site_addresses": {key: hex(address) for key, (address, _) in SITES.items()}}
    for label, path in zip(("0915", "current"), clients):
        data = path.read_bytes()
        sites = {}
        for key, (address, size) in SITES.items():
            offset = frame.pe_offset(data, address, size)
            sites[key] = data[offset:offset + size].hex()
        clock = bytes.fromhex(sites["time6000"])
        result[label] = {
            "sha256": hashlib.sha256(data).hexdigest(), "sites": sites,
            "clock_threshold_ms": struct.unpack_from("<I", clock, 3)[0] if clock[:3] == b"\x81\x7d\x08" else None,
        }
    result["source_documents"] = [
        {"name": path.name, "sha256": hashlib.sha256(path.read_bytes()).hexdigest()}
        for path in sorted(args.old_root.glob("*.md"))
    ]
    args.output.write_text(json.dumps(result, ensure_ascii=False, indent=2) + "\n", encoding="utf-8")
    print("Recorded %d sites per client and %d source documents." % (len(SITES), len(result["source_documents"])))


if __name__ == "__main__":
    main()

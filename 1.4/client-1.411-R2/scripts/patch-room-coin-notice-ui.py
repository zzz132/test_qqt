"""Stage the room coin notice on the paired, already-installed 1.4 UI."""

import argparse
import hashlib
import runpy
import struct
from pathlib import Path

SCRIPTS = Path(__file__).resolve().parent
MARKER = b"# QQT_ROOM_COIN_NOTICE_V1"
read_payload = runpy.run_path(str(SCRIPTS / "patch-adventure-chat-ui.py"))["read_payload"]
ascii_gbk_source = runpy.run_path(str(SCRIPTS / "patch-python23-feature-ui.py"))["ascii_gbk_source"]


def stage(source: Path, output: Path):
    source, output = source.resolve(), output.resolve()
    if source == output or output.exists():
        raise ValueError("Choose a new output file outside the installed UI")
    payload = read_payload(source)
    raw = source.read_bytes()
    fragment = (SCRIPTS / "feature-ui" / "room_coin_notice_fragment.py").read_text(encoding="utf-8")
    fragment = ascii_gbk_source(fragment.replace("coding: utf-8", "coding: ascii")).encode("ascii")
    if fragment.count(MARKER) != 1:
        raise ValueError("Incomplete room coin notice source")
    if payload.count(b"def qqtReceiveEvent(") != 1 or payload.count(b"def qqtDrainAdventureNotices(") != 1:
        raise ValueError("This UI does not contain the supported private event receiver")
    if MARKER in payload and (payload.count(MARKER) != 1 or fragment not in payload):
        raise ValueError("Unknown pre-existing room coin UI")
    updated = payload if fragment in payload else payload + b"\n" + fragment

    def marshalled(value):
        return b"s" + struct.pack("<I", len(value)) + value

    old = marshalled(payload)
    if raw.count(old) != 1:
        raise ValueError("Ambiguous embedded Python 2.3 UI source")
    output.parent.mkdir(parents=True, exist_ok=True)
    with output.open("xb") as handle:
        handle.write(raw.replace(old, marshalled(updated), 1))
    if read_payload(output) != updated:
        raise ValueError("Staged Python 2.3 source did not round-trip")
    return hashlib.sha256(raw).hexdigest(), hashlib.sha256(output.read_bytes()).hexdigest()


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path)
    parser.add_argument("output", type=Path)
    args = parser.parse_args()
    print("source_sha256=%s\noutput_sha256=%s" % stage(args.source, args.output))

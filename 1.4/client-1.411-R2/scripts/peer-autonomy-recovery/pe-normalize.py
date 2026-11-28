#!/usr/bin/env python3
"""Compare a rebuilt QQ堂 native module with a reference module.

The frozen 1.31 build is reproducible with the pinned toolchain except for
two link-time fields that the linker stamps into the image:

  * the PE COFF TimeDateStamp at e_lfanew + 8 (4 bytes), and
  * the copy of that stamp inside the `.buildid` section at raw_ptr + 4.

This tool reports the exact byte offsets that differ, normalizes only those
two 4-byte fields (it never clears the whole `.buildid` section or any other
metadata), and says whether the normalized images are byte-identical.

Usage:
  python pe-normalize.py <module.pyd>
  python pe-normalize.py <module.pyd> --compare <reference.pyd>

Exit code 0 means the normalized images are identical (or, without
--compare, that the module could be parsed).
"""
import argparse
import hashlib
import json
import struct
import sys

PE32_MACHINE_I386 = 0x014C


def describe(path):
    with open(path, "rb") as handle:
        data = handle.read()
    if data[:2] != b"MZ":
        raise ValueError("%s: not an MZ image" % path)
    lfanew = struct.unpack_from("<I", data, 0x3C)[0]
    if data[lfanew:lfanew + 4] != b"PE\0\0":
        raise ValueError("%s: missing PE signature" % path)
    machine = struct.unpack_from("<H", data, lfanew + 4)[0]
    sections = struct.unpack_from("<H", data, lfanew + 6)[0]
    opt_size = struct.unpack_from("<H", data, lfanew + 20)[0]
    timestamp_offset = lfanew + 8
    timestamp = struct.unpack_from("<I", data, timestamp_offset)[0]
    buildid_offset = None
    buildid_section = None
    section_table = lfanew + 24 + opt_size
    for index in range(sections):
        entry = section_table + index * 40
        name = data[entry:entry + 8].rstrip(b"\0")
        raw_size, raw_ptr = struct.unpack_from("<II", data, entry + 16)
        if name == b".buildid":
            buildid_section = {"raw_ptr": raw_ptr, "raw_size": raw_size}
            if raw_size >= 8:
                buildid_offset = raw_ptr + 4
    fields = [{"offset": timestamp_offset, "size": 4, "name": "PE.TimeDateStamp",
               "value": timestamp}]
    buildid_stamp = None
    if buildid_offset is not None:
        buildid_stamp = struct.unpack_from("<I", data, buildid_offset)[0]
        fields.append({"offset": buildid_offset, "size": 4,
                       "name": ".buildid.link_stamp",
                       "value": buildid_stamp})
    normalized = bytearray(data)
    for field in fields:
        struct.pack_into("<I", normalized, field["offset"], 0)
    normalized = bytes(normalized)
    return {
        "path": path,
        "size": len(data),
        "sha256": hashlib.sha256(data).hexdigest(),
        "machine": machine,
        "machine_name": "i386" if machine == PE32_MACHINE_I386 else hex(machine),
        "sections": sections,
        "buildid_section": buildid_section,
        # The assumption behind touching .buildid+4 at all: it is the same
        # 32-bit COFF link stamp, not payload. Report it instead of assuming.
        "buildid_stamp": buildid_stamp,
        "buildid_matches_timestamp": (buildid_stamp == timestamp),
        "normalized_fields": fields,
        "normalized_sha256": hashlib.sha256(normalized).hexdigest(),
    }, data, normalized


def byte_ranges(offsets):
    """Collapse a sorted offset list into [start, end] inclusive ranges."""
    ranges = []
    for offset in offsets:
        if ranges and offset == ranges[-1][1] + 1:
            ranges[-1][1] = offset
        else:
            ranges.append([offset, offset])
    return ranges


def main(argv=None):
    parser = argparse.ArgumentParser(description="normalize reproducible-build fields")
    parser.add_argument("module")
    parser.add_argument("--compare")
    args = parser.parse_args(argv)
    info, data, normalized = describe(args.module)
    report = {"module": info}
    status = 0
    mismatched = [] if info["buildid_matches_timestamp"] else [info["path"]]
    if args.compare:
        reference_info, reference_data, reference_normalized = describe(args.compare)
        report["reference"] = reference_info
        same_size = len(data) == len(reference_data)
        raw_offsets = [i for i in range(min(len(data), len(reference_data)))
                       if data[i] != reference_data[i]]
        normalized_offsets = [i for i in range(min(len(normalized), len(reference_normalized)))
                              if normalized[i] != reference_normalized[i]]
        report["raw"] = {
            "same_size": same_size,
            "differing_byte_count": len(raw_offsets),
            "differing_offsets": raw_offsets,
            "differing_ranges": byte_ranges(raw_offsets),
        }
        report["normalized"] = {
            "identical": normalized == reference_normalized,
            "differing_byte_count": len(normalized_offsets),
            "first_differing_offset": normalized_offsets[0] if normalized_offsets else None,
        }
        if not reference_info["buildid_matches_timestamp"]:
            mismatched.append(reference_info["path"])
        status = 0 if report["normalized"]["identical"] else 1
    report["normalized_fields_verified"] = not mismatched
    if mismatched:
        # .buildid+4 is only a timestamp copy in the images seen so far. When
        # it is not, this tool has no proven normalization and says so.
        report["normalized_fields_unverified_for"] = mismatched
        json.dump(report, sys.stdout, ensure_ascii=False, indent=1, sort_keys=True)
        sys.stdout.write("\n")
        return 2
    json.dump(report, sys.stdout, ensure_ascii=False, indent=1, sort_keys=True)
    sys.stdout.write("\n")
    return status


if __name__ == "__main__":
    sys.exit(main())

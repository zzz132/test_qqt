"""Read-only verification of the recovered September adventure patch set.

This checks complete payloads, not just JMP opcodes. It never installs patches.
Server-side pig settlement must be tested separately with Go.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
PATCHES = ROOT / 'deployment/9yue15/runtime/patches'


def module(name):
    spec = importlib.util.spec_from_file_location(name.replace('-', '_'), PATCHES / (name + '.py'))
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


def audit(client):
    data = client.read_bytes()
    frame = module('client-frame-16ms')
    # The historical scripts use VA - image base as a file offset. Reject a
    # different PE layout instead of interpreting unrelated bytes as hooks.
    for va, length in [(0x602043, 20), (0x622626, 256), (0x623100, 256),
                       (0x623200, 512), (0x623500, 256), (0x601D33, 13), (0x622900, 2048)]:
        if frame.pe_offset(data, va, length) != va - 0x400000:
            raise ValueError('Unsupported PE file layout')
    bubble = module('client-bubble-selfexplode')
    bubble_memory = bubble.inspect(data)
    bubble_ok = bubble_memory['ready']
    wall = module('client-region-wall21')
    trap = module('client-trap-selfauthority')
    hit = module('client-adventure-selfharm')
    hit_ok = True
    for site, sig, cave, payload in [
        (hit.A_PATCH_VA, hit.A_SIG, hit.CAVE_VA, hit.cave_a()),
        (hit.B_PATCH_VA, hit.B_SIG, hit.CAVE_B_VA, hit.cave_b()),
        (hit.C_PATCH_VA, hit.C_SIG, hit.CAVE_C_VA, hit.cave_c()),
    ]:
        expected = hit.jmp32(site, cave) + b'\x90' * (len(sig) - 5)
        hit_ok &= data[site - hit.IMAGE_BASE:site - hit.IMAGE_BASE + len(sig)] == expected
        hit_ok &= data[cave - hit.IMAGE_BASE:cave - hit.IMAGE_BASE + len(payload)] == payload
    hit_ok &= data[hit.OLD_C_VA - hit.IMAGE_BASE:hit.OLD_C_VA - hit.IMAGE_BASE + len(hit.OLD_C_SIG)] == hit.OLD_C_SIG
    smooth = module('client-monster-smooth')
    smoothed, smooth_state = smooth.transform(data, True)
    results = {
        '1_local_bubble_and_four_second_fallback': bool(bubble_ok),
        '2_wall_21px': wall.classify(data) == 'wall21-candidate',
        '3_trap_element_local_targets_v3': trap.classify(bytearray(data)) == 'patched',
        '4_auxiliary_hit_no_reset_v7': bool(hit_ok),
        '6_legacy_monster_30px': smooth_state == 'applied' and smoothed == data,
    }
    return {
        'client_sha256': hashlib.sha256(data).hexdigest(),
        'client_patch_checks': results,
        'bubble_memory': bubble_memory,
        'all_client_payloads_present': all(results.values()),
        '5_pig_courage': 'server rule; run TestOrdinaryPigAlwaysSuppressesCourage',
        'gameplay_acceptance': 'not performed by this read-only static audit',
        'patch_script_sha256': {p.name: hashlib.sha256(p.read_bytes()).hexdigest()
                                for p in sorted(PATCHES.glob('*.py'))},
    }


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output', type=Path)
    args = parser.parse_args()
    report = audit(args.client)
    text = json.dumps(report, ensure_ascii=False, indent=2) + '\n'
    if args.output:
        if args.output.exists():
            raise SystemExit('Refusing to overwrite an existing report')
        args.output.parent.mkdir(parents=True, exist_ok=True)
        args.output.write_text(text, encoding='utf-8')
    print(text)
    raise SystemExit(0 if report['all_client_payloads_present'] else 1)

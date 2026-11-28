"""Build a baseline-pinned incremental recovery package; never alter the source client."""
import argparse
import contextlib
import hashlib
import importlib.util
import io
import json
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('adventure_audit', ROOT / 'scripts/audit-adventure-six.py')
audit = importlib.util.module_from_spec(spec)
spec.loader.exec_module(audit)


def sha(data):
    return hashlib.sha256(data).hexdigest()


def recover(original, path):
    hit = audit.module('client-adventure-selfharm')
    # The historical helper has weaker cave checks. Enforce ownership here
    # before it may touch the isolated copy; partial/unknown versions fail.
    installed = True
    native = True
    for site, sig, cave, payload in [
        (hit.A_PATCH_VA, hit.A_SIG, hit.CAVE_VA, hit.cave_a()),
        (hit.B_PATCH_VA, hit.B_SIG, hit.CAVE_B_VA, hit.cave_b()),
        (hit.C_PATCH_VA, hit.C_SIG, hit.CAVE_C_VA, hit.cave_c()),
    ]:
        at = site - hit.IMAGE_BASE
        body = original[cave - hit.IMAGE_BASE:cave - hit.IMAGE_BASE + len(payload)]
        installed &= original[at:at + len(sig)] == hit.jmp32(site, cave) + b'\x90' * (len(sig) - 5) and body == payload
        native &= original[at:at + len(sig)] == sig and body == b'\xcc' * len(payload)
    old_at = hit.OLD_C_VA - hit.IMAGE_BASE
    if not (installed or native) or original[old_at:old_at + len(hit.OLD_C_SIG)] != hit.OLD_C_SIG:
        raise ValueError('Unknown/partially installed selfharm hooks or occupied caves')
    # Validate PE mapping and all imports before mutation, including smoothing
    # scratch ownership and the original/deployed compatibility variants.
    audit.audit(path)
    for name in ['client-bubble-selfexplode', 'client-region-wall21',
                 'client-trap-selfauthority', 'client-monster-smooth']:
        subprocess.run([sys.executable, str(audit.PATCHES / (name + '.py')), 'apply', str(path)], check=True)
    if not installed:
        hit.cmd_apply(str(path), create_backup=True)
    return audit.audit(path)


def verify_recovery_delta(original, recovered):
    if len(original) != len(recovered):
        raise ValueError('Recovery changed the executable size')
    # Restrict changes to the five recovered patch families and the writable
    # section's VirtualSize field. Preserve rendering, launcher and TAS code.
    bubble = audit.module('client-bubble-selfexplode')
    ranges = [(0x43E461, 5), (0x5CDD87, 5), (0x5B0A7E, 5), (0x606F28, 10), (0x622900, 0x800),
              (bubble.KEYBOARD_SITE, len(bubble.KEYBOARD_SIG)),
              (bubble.STATE_VA, bubble.STATE_SIZE),
              (0x5F39B0, 5), (0x6166FA, 9), (0x623100, 256),
              (0x5F974D, 6), (0x601CF7, 5), (0x601D33, 13), (0x623500, 256),
              (0x602043, 20), (0x5FED61, 15), (0x606E6A, 15),
              (0x622626, len(audit.module('client-adventure-selfharm').cave_a())),
              (0x622726, len(audit.module('client-adventure-selfharm').cave_b())),
              (0x622770, len(audit.module('client-adventure-selfharm').cave_c())),
              (0x6001A8, 10), (0x623200, 512)]
    import struct
    pe = struct.unpack_from('<I', original, 0x3c)[0]
    sections = pe + 24 + struct.unpack_from('<H', original, pe + 20)[0]
    data_section = next(sections + i * 40 for i in range(struct.unpack_from('<H', original, pe + 6)[0])
                        if struct.unpack_from('<I', original, sections + i * 40 + 12)[0] == 0x3d9000)
    allowed = [(va - 0x400000, length) for va, length in ranges] + [(data_section + 8, 4)]
    restored = bytearray(recovered)
    for at, length in allowed:
        restored[at:at + length] = original[at:at + length]
    if bytes(restored) != original:
        raise ValueError('Recovery changed bytes outside the approved patch ranges')
    return sum(a != b for a, b in zip(original, recovered))


def build(client, section, output):
    if output.exists():
        raise ValueError('Choose a fresh output directory')
    original = client.read_bytes()
    section_hash = sha(section.read_bytes())
    output.mkdir(parents=True)
    payload = output / 'payload/Client.exe'
    payload.parent.mkdir()
    payload.write_bytes(original)
    report = recover(original, payload)
    if not report['all_client_payloads_present']:
        raise ValueError('Recovery verification failed')
    recovered = payload.read_bytes()
    modified_bytes = verify_recovery_delta(original, recovered)
    with contextlib.redirect_stdout(io.StringIO()):
        recover(recovered, payload)
    if payload.read_bytes() != recovered:
        raise ValueError('Recovery is not idempotent')
    report.update(source_client_sha256=sha(original), source_section_sha256=section_hash,
                  modified_bytes=modified_bytes,
                  unrelated_bytes_preserved=True, repeat_apply_identical=True,
                  source_client_unchanged=client.read_bytes() == original,
                  server_pig_test='Run Go regression independently; not included in client payload')
    (output / 'verification.json').write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    manifest = {'schema_version': 1, 'anchor': {'client_exe_sha256': sha(original),
                'client_exe_sha256_alternates': [sha(recovered)], 'qqtsection_sha256': section_hash},
                'files': [{'path': 'Client.exe', 'sha256': sha(recovered), 'previous_sha256': sha(original)}]}
    (output / 'manifest.json').write_text(json.dumps(manifest, indent=2) + '\n', encoding='utf-8')
    shutil.copyfile(ROOT / 'scripts/install-incremental-client-patch.ps1', output / 'install.ps1')
    for relative in ['scripts/audit-adventure-six.py', 'scripts/build-adventure-six.py',
                     'scripts/install-incremental-client-patch.ps1', 'docs/main-探险六项恢复-20260929.md']:
        destination = output / relative
        destination.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(ROOT / relative, destination)
    for source in audit.PATCHES.glob('*.py'):
        destination = output / source.relative_to(ROOT)
        destination.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(source, destination)
    # Keep working-copy backups locally, but exclude them from the deliverable.
    files = [p for p in sorted(output.rglob('*')) if p.is_file()
             and (p.parent != payload.parent or p == payload)]
    checksums = '\n'.join(f'{sha(p.read_bytes())}  {p.relative_to(output).as_posix()}' for p in files) + '\n'
    (output / 'checksums.sha256').write_text(checksums, encoding='utf-8')
    import zipfile
    with zipfile.ZipFile(output.with_suffix('.zip'), 'x', compression=zipfile.ZIP_DEFLATED) as archive:
        for source in files + [output / 'checksums.sha256']:
            archive.write(source, source.relative_to(output).as_posix())
    return report


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', required=True, type=Path)
    parser.add_argument('--section', required=True, type=Path)
    parser.add_argument('--output', required=True, type=Path)
    args = parser.parse_args()
    print(json.dumps(build(args.client, args.section, args.output), ensure_ascii=False, indent=2))

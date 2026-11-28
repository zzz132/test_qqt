"""Verify repository release inputs without executing binaries or changing them."""
import argparse
from collections import Counter
import hashlib
import importlib.util
import json
from pathlib import Path, PurePosixPath
import sys
import zipfile

ROOT = Path(__file__).resolve().parents[1]
GROUPS = {'resource-cache', 'onnxruntime', 'hd-inputs', 'fonts', 'inno-setup'}


def digest(path):
    hasher = hashlib.sha256()
    with path.open('rb') as stream:
        while chunk := stream.read(1 << 20):
            hasher.update(chunk)
    return hasher.hexdigest()


def verify_manifest(root, manifest, hd_root=None, check_archives=False):
    if manifest.get('schema_version') != 1 or not manifest.get('files'):
        raise ValueError('Unsupported or empty build input manifest')
    counts, errors, seen, size, archives = Counter(), [], set(), 0, 0
    for row in manifest['files']:
        relative = row['path']
        path = PurePosixPath(relative)
        if (path.is_absolute() or '..' in path.parts or '\\' in relative or ':' in relative
                or len(path.parts) < 3 or path.parts[0] != 'build-assets' or path.parts[1] not in GROUPS):
            raise ValueError('Unsafe build input path: ' + relative)
        if relative.casefold() in seen:
            raise ValueError('Duplicate build input path: ' + relative)
        seen.add(relative.casefold())
        base = root
        target = root / relative
        if path.parts[1] == 'hd-inputs' and hd_root is not None:
            base = hd_root
            target = hd_root.joinpath(*path.parts[2:])
        if not target.resolve().is_relative_to(base.resolve()):
            errors.append(relative + ': directory link points outside the input root')
            continue
        if not target.is_file():
            errors.append(relative + ': missing')
            continue
        if target.stat().st_size != row['bytes'] or digest(target) != row['sha256']:
            errors.append(relative + ': size/SHA256 mismatch')
            continue
        if check_archives and target.suffix == '.zip':
            try:
                with zipfile.ZipFile(target) as archive:
                    damaged = archive.testzip()
                    if damaged:
                        raise ValueError('CRC mismatch: ' + damaged)
                archives += 1
            except (OSError, ValueError, zipfile.BadZipFile, RuntimeError) as exc:
                errors.append(relative + ': ' + str(exc))
                continue
        counts[path.parts[1]] += 1
        size += row['bytes']
    return dict(files_verified=sum(counts.values()), bytes_verified=size,
                groups=dict(counts), archives_verified=archives, errors=errors)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--hd-asset-root', type=Path, help='Use an explicit reviewed HD input tree')
    parser.add_argument('--check-archives', action='store_true', help='Read every resource ZIP member and verify CRC')
    parser.add_argument('--report', type=Path)
    args = parser.parse_args()
    manifest = json.loads((ROOT / 'configs/build-inputs-manifest.json').read_text(encoding='utf-8'))
    report = verify_manifest(ROOT, manifest, args.hd_asset_root, args.check_archives)
    if not report['errors']:
        try:
            spec = importlib.util.spec_from_file_location('stage_hd_ui', ROOT / 'scripts/stage-hd-ui.py')
            module = importlib.util.module_from_spec(spec)
            spec.loader.exec_module(module)
            hd, files = module.validate(args.hd_asset_root or ROOT / 'build-assets/hd-inputs',
                                        ROOT / 'assets/dot-hd-20261001/manifest.json')
            report['hd_reviewed_frames'] = hd['reviewed_frames']
            report['hd_enabled_frames'] = hd['hd_frames']
            report['hd_files_verified'] = len(files) + 1  # validate() separately checks GFX.dll
            baseline = ROOT / 'build-assets/original-client'
            original = json.loads((baseline / 'manifest.json').read_text(encoding='utf-8-sig'))
            archive = (baseline / original['archive_file']).resolve()
            if not archive.is_relative_to(baseline.resolve()):
                raise ValueError('Original client path escapes its directory')
            if archive.stat().st_size != original['size_bytes'] or digest(archive) != original['sha256'].lower():
                raise ValueError('Original client baseline size/SHA256 mismatch')
            report['original_client_verified'] = True
        except (OSError, ValueError, KeyError) as exc:
            report['errors'].append(str(exc))
    report['status'] = 'passed' if not report['errors'] else 'failed'
    if args.report:
        args.report.parent.mkdir(parents=True, exist_ok=True)
        args.report.write_text(json.dumps(report, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print(json.dumps(report, ensure_ascii=False))
    return 0 if report['status'] == 'passed' else 1


if __name__ == '__main__':
    sys.exit(main())

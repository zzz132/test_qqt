"""Reuse qqt-release with an explicit, fixed formal adventure DAT component.

The installed release skill is never edited. Its review function and all its
checks are reused with a private globals copy containing only the extra 54
reviewed resource names. This extension never admits client files or modules.
"""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import re
import subprocess
import sys
import types

CATALOG = Path(__file__).with_name('server-adventure-damage-data-catalog.json')
MAP_IDS = frozenset(range(1601, 1651)) - {1647} | frozenset(range(1800, 1805))


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def required_catalog():
    data = json.loads(CATALOG.read_text(encoding='utf-8'))
    rows = data['files']
    expected = {'runtime/client-patched/config/battlefield_map%d.dat' % n for n in MAP_IDS}
    if (len(rows) != 54 or {row['path'] for row in rows} != expected or
            any(type(row['size']) is not int or not 0 < row['size'] <= 65536 or
                re.fullmatch('[0-9a-f]{64}', row['sha256']) is None for row in rows)):
        raise ValueError('Fixed formal adventure DAT catalog is invalid')
    return {row['path']: row for row in rows}


def approve_damage_names(kind, spec, additions):
    """Require all 54 exact formal identities, then retain original file gates."""
    additions = additions or []
    relevant = [item for item in additions if isinstance(item, dict) and
                isinstance(item.get('path'), str) and
                item['path'].startswith('runtime/client-patched/config/battlefield_map')]
    enabled = spec.get('required_damage_mapdata', False)
    if type(enabled) is not bool:
        raise ValueError('required_damage_mapdata must be a boolean')
    if not enabled:
        if relevant:
            raise ValueError('Adventure DAT additions require explicit activation')
        return frozenset()
    if kind != 'Server':
        raise ValueError('Adventure DAT component is server-only')
    pins = required_catalog()
    if len(relevant) != len(pins) or {item['path'] for item in relevant} != set(pins):
        raise ValueError('Include exactly the 54 reviewed adventure DAT paths')
    for item in relevant:
        pin = pins[item['path']]
        if (item.get('expected_absent') is not True or type(item.get('size')) is not int or
                item['size'] != pin['size'] or item.get('sha256') != pin['sha256']):
            raise ValueError('Formal adventure DAT identity changed: ' + item['path'])
    return frozenset(pins)


def install_scoped_review(module, snapshot):
    original = module.review_public_additions
    original_names = module.PUBLIC_RESOURCE_ADDITION

    def review(repo, root, frozen_review, source, kind, additions=None, proof=None):
        approved = approve_damage_names(kind, snapshot, additions)
        if not approved:
            return original(repo, root, frozen_review, source, kind, additions, proof)
        names = re.compile('(?:' + original_names.pattern + ')|(?:' +
                           '|'.join(re.escape(name) for name in sorted(approved)) + ')',
                           original_names.flags)
        scope = dict(original.__globals__)
        scope['PUBLIC_RESOURCE_ADDITION'] = names
        # Same original code, defaults and closure. Path, private-file, PE,
        # absent-baseline, immutable recipe, source ancestry and hashes remain.
        scoped = types.FunctionType(original.__code__, scope, original.__name__,
                                    original.__defaults__, original.__closure__)
        scoped.__kwdefaults__ = original.__kwdefaults__
        return scoped(repo, root, frozen_review, source, kind, additions, proof)

    module.review_public_additions = review
    return {'catalog_sha256': digest(CATALOG), 'fixed_map_count': len(required_catalog()),
            'installed_skill_modified': False, 'original_review_code_unchanged': True}


def validate_activity14_build_info(info, expected_source):
    """Read PE metadata, never execute an inspected server or trust its filename."""
    tags = re.search(r'^\s*build\s+-tags=(\S+)\s*$', info, re.MULTILINE)
    revision = re.search(r'^\s*build\s+vcs\.revision=([0-9a-f]{40})\s*$', info, re.MULTILINE)
    clean = re.search(r'^\s*build\s+vcs\.modified=false\s*$', info, re.MULTILINE)
    expected = {'onnxruntime', 'qqt_release_no_halloween', 'qqt_release_activity14'}
    selected = tags.group(1).split(',') if tags else []
    if (set(selected) != expected or len(selected) != len(expected) or
            not revision or revision.group(1) != expected_source or not clean):
        raise ValueError('Approved 1.4 activity profile requires exact release tags and clean selected source')
    return {'profile': 'approved14', 'tags': selected, 'source_revision': expected_source,
            'vcs_modified': False, 'server_executed': False}


def review_activity_release_profile(config, snapshot):
    profile = snapshot.get('required_activity_release_profile')
    if profile is None:
        return {'required': False}
    if profile != 'approved14':
        raise ValueError('Unknown required activity release profile')
    servers = [row for row in snapshot.get('overlays', [])
               if row.get('path') == 'runtime/bin/qqt-server-local.exe']
    if len(servers) != 1 or servers[0].get('source_revision') != snapshot['source_revision']:
        raise ValueError('Activity release profile requires exactly one server from the selected source')
    server = Path(servers[0]['input'])
    if digest(server) != servers[0]['sha256']:
        raise ValueError('Activity-profile server input hash changed')
    result = subprocess.run([config['go'], 'version', '-m', str(server)],
                            check=True, capture_output=True, text=True, encoding='utf-8')
    return validate_activity14_build_info(result.stdout, snapshot['source_revision'])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--release-scripts', required=True, type=Path)
    parser.add_argument('--config', required=True, type=Path)
    args = parser.parse_args()
    scripts = args.release_scripts.resolve()
    sys.path.insert(0, str(scripts))
    spec = importlib.util.spec_from_file_location('qqt_server_snapshot_release', scripts/'local_client.py')
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    if Path(module.r.__file__).resolve() != scripts/'release.py':
        raise ValueError('Unexpected release helper dependency')
    config = json.loads(args.config.read_text(encoding='utf-8-sig'))
    snapshot = config['local_server_snapshot']
    if snapshot.get('required_damage_mapdata') is not True:
        raise ValueError('This server package requires the complete adventure DAT component')
    extension = install_scoped_review(module, snapshot)
    extension.update(adapter_sha256=digest(Path(__file__)),
                     original_local_client_sha256=digest(scripts/'local_client.py'),
                     original_release_sha256=digest(scripts/'release.py'))
    extension['activity_release_profile'] = review_activity_release_profile(config, snapshot)
    # The installed legacy helper references this global in its final receipt
    # even when no formal gate was selected. Supply only the absent non-formal
    # metadata value; retain its source, manifest, smoke and installer checks.
    if ('formal_pair_gate' not in snapshot and
            'frozen_reviewed_composition' not in snapshot and
            not hasattr(module, 'formal_gate_result')):
        module.formal_gate_result = None
        extension['non_formal_receipt_metadata_compatibility'] = True
    result = module.pack(config, kind='Server')
    receipt = Path(result['receipt']).parent/'adventure-damage-data-extension.json'
    with receipt.open('x', encoding='utf-8') as stream:
        json.dump(dict(extension, selected_code_source=snapshot['source_revision'],
                       original_snapshot_receipt=result['receipt']), stream, ensure_ascii=False, indent=2)
        stream.write('\n')
    print(json.dumps(result, ensure_ascii=False))


if __name__ == '__main__':
    main()

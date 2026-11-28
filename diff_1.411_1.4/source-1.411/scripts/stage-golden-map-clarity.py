"""Stage reviewed shared Golden Armor map art into the native object index.

Includes conflict detection, idempotent checks and restoration of exact originals.
The target must be an explicitly selected client/build directory.
"""
import argparse
import importlib.util
from pathlib import Path

from golden_map_resources import ROOT, load_assets, sha

spec=importlib.util.spec_from_file_location('map_archive',ROOT/'scripts/build-client-balance-assets.py')
archive=importlib.util.module_from_spec(spec);spec.loader.exec_module(archive)


def stage(client,check=False,restore=False):
    client=Path(client).resolve()
    manifest,assets=load_assets()
    prepared=[]
    for row,original,modified in assets:
        relative=row['resource']
        current=archive.read_archive_resource(client,relative)
        loose=client/relative
        loose_bytes=loose.read_bytes() if loose.is_file() else None
        accepted = {row['original_sha256'], row['sha256']}
        if 'previous_sha256' in row:
            accepted.add(row['previous_sha256'])
        if sha(current) not in accepted or (loose_bytes is not None and sha(loose_bytes) not in accepted):
            raise ValueError('Unexpected existing map resource: '+relative)
        wanted=original if restore else modified
        if check and (current!=wanted or (loose_bytes is not None and loose_bytes!=wanted)):
            raise ValueError('Map clarity resource not staged: '+relative)
        prepared.append((relative,current,loose,loose_bytes,wanted))
    # Validate every entry before making any change, including loose overrides.
    for relative,current,loose,loose_bytes,wanted in prepared:
        if not check:
            if current!=wanted:archive.replace_archive_resource(client,relative,wanted)
            if loose_bytes is not None and loose_bytes!=wanted:loose.write_bytes(wanted)
        if archive.read_archive_resource(client,relative)!=wanted or (loose_bytes is not None and loose.read_bytes()!=wanted):
            raise ValueError('Indexed map resource verification failed: '+relative)
    print(f'PASS: {len(assets)} indexed Golden Armor map resources; restore={restore}')


if __name__=='__main__':
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',type=Path,required=True)
    parser.add_argument('--check',action='store_true')
    parser.add_argument('--restore',action='store_true')
    args=parser.parse_args();stage(args.client_root,args.check,args.restore)

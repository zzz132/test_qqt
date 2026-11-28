"""Pin both archived and loose currency assets in an isolated release stage."""
import argparse
import importlib.util
from pathlib import Path

from currency_atlas import MONEY_ATLAS, MONEY_ORIGINAL_SHA256
import hashlib


def archive_atlas(client):
    spec = importlib.util.spec_from_file_location(
        'balance_assets', Path(__file__).with_name('build-client-balance-assets.py'))
    module = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(module)
    raw = module.read_archive_resource(client, MONEY_ATLAS)
    if hashlib.sha256(raw).hexdigest() != MONEY_ORIGINAL_SHA256:
        raise ValueError('Archived currency atlas differs from the verified original')
    return raw


def stage(client):
    # Release staging only. Writing a live installation is handled separately.
    raw = archive_atlas(client)
    target = client / MONEY_ATLAS
    target.parent.mkdir(parents=True, exist_ok=True)
    target.write_bytes(raw)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('client', type=Path)
    args = parser.parse_args()
    stage(args.client)
    print('Verified archived currency atlas and staged explicit original override')

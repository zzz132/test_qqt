"""Verify full event installation on disposable copies, never a running client."""
import argparse
import hashlib
import importlib.util
from pathlib import Path
import shutil
import sys
import tempfile

ROOT=Path(__file__).resolve().parents[1]


def module(name,path):
    spec=importlib.util.spec_from_file_location(name,path)
    loaded=importlib.util.module_from_spec(spec);spec.loader.exec_module(loaded)
    return loaded


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client',type=Path,required=True)
    parser.add_argument('--pytools',type=Path,required=True)
    parser.add_argument('--output-root',type=Path,help='Per-run isolated output directory supplied by the fixed test step')
    args=parser.parse_args()
    source=args.client.resolve(strict=True)
    sys.path.insert(0,str(args.pytools.resolve(strict=True)))
    patch=module('ui_patch',ROOT/'scripts/patch-python23-feature-ui.py')
    install=module('event_install',ROOT/'scripts/install-contests.py')
    skin=module('event_skin_install',ROOT/'scripts/install-events-assets.py')
    names=('uiRoom','uiMain','uiShop','uiGame','uiSelRoom','uiLogin','uiLogo','uiSelSect')
    files=[Path('res/uiRes')/(name+'.pyc') for name in names]
    files += [Path(p) for p in ('python23.dll','config/battlefield_map1650.dat','config/GameCFG.ini','config/Continue.ini','map/mapDesc.py','map/mapDesc.pyc')]
    files += [Path(p) for p in ('res/qqt-hd/index.bin','config/HDUI.ini') if (source/p).is_file()]
    before={p:hashlib.sha256((source/p).read_bytes()).hexdigest() for p in files}
    builds=(args.output_root or ROOT/'build/events-history/install').resolve()
    if not builds.is_relative_to((ROOT/'build').resolve()):
        raise ValueError('Events install outputs must remain inside this worktree build')
    builds.mkdir(parents=True,exist_ok=True)
    with tempfile.TemporaryDirectory(prefix='isolated-',dir=builds) as directory:
        client=Path(directory).resolve()
        if not client.is_relative_to(builds.resolve()):
            raise ValueError('Disposable client must stay inside this worktree build')
        for path in files:
            target=client/path;target.parent.mkdir(parents=True,exist_ok=True)
            shutil.copy2(source/path,target)
        install.install(client)
        install.verify(client)
        targets=[client/'config/battlefield_map1900.dat',client/'config/GameCFG.ini',client/'map/mapDesc.py',client/'map/mapDesc.pyc']
        installed={p:hashlib.sha256(p.read_bytes()).hexdigest() for p in targets}
        install.install(client)
        assert installed=={p:hashlib.sha256(p.read_bytes()).hexdigest() for p in targets}
        for name in names:
            target=client/'res/uiRes'/(name+'.pyc')
            reviewed=ROOT/'scripts/feature-ui'/(name+'.py')
            patch.patch(target,reviewed);patch.verify(target,reviewed)
            first=target.read_bytes()
            patch.patch(target,reviewed);patch.verify(target,reviewed)
            assert first==target.read_bytes(),name
        skin_report=skin.install(client)
        skin.verify(client)
        skin_paths=set(skin_report['files']) | {skin.INDEX,skin.RECEIPT,'config/HDUI.ini'}
        skin_before={p:hashlib.sha256((client/p).read_bytes()).hexdigest() for p in skin_paths}
        assert skin.install(client)['changed_files']==0
        assert skin_before=={p:hashlib.sha256((client/p).read_bytes()).hexdigest() for p in skin_paths}
        if Path(skin.INDEX) in before:
            original_index=skin.parse_index((source/skin.INDEX).read_bytes())
            merged_index=skin.parse_index((client/skin.INDEX).read_bytes())
            assert all(merged_index[key]==row for key,row in original_index.items())
        assert hashlib.sha256((client/'config/battlefield_map1650.dat').read_bytes()).hexdigest()==before[Path('config/battlefield_map1650.dat')]
        assert hashlib.sha256((client/'config/Continue.ini').read_bytes()).hexdigest()==before[Path('config/Continue.ini')]
        from xdis.load import load_module
        version,_,_,code,*_=load_module(str(client/'map/mapDesc.pyc'))
        assert version==(2,3) and 'mapDesc' in code.co_names
        payload=client/'incremental-payload';payload.mkdir()
        install.install(payload,source_client=source)
        install.verify(payload)
        allowed={'config/battlefield_map1900.dat','config/GameCFG.ini','map/mapDesc.py','map/mapDesc.pyc'}
        assert {p.relative_to(payload).as_posix() for p in payload.rglob('*') if p.is_file()}==allowed
        first={p:hashlib.sha256(p.read_bytes()).hexdigest() for p in payload.rglob('*') if p.is_file()}
        install.install(payload,source_client=source)
        assert first=={p:hashlib.sha256(p.read_bytes()).hexdigest() for p in first}
        incremental_skin=skin.install(payload,source_client=source)
        skin.verify(payload)
        allowed |= set(incremental_skin['files']) | {skin.INDEX,skin.RECEIPT,'config/HDUI.ini'}
        assert {p.relative_to(payload).as_posix() for p in payload.rglob('*') if p.is_file()}==allowed
        after_skin={p:hashlib.sha256(p.read_bytes()).hexdigest() for p in payload.rglob('*') if p.is_file()}
        assert skin.install(payload,source_client=source)['changed_files']==0
        assert after_skin=={p:hashlib.sha256(p.read_bytes()).hexdigest() for p in after_skin}
    assert before=={p:hashlib.sha256((source/p).read_bytes()).hexdigest() for p in files}
    print('PASS: full and incremental disposable installations, real Python 2.3 map, eight verified UI payloads, native events DIMG/HD skins, preserved existing HD keys, idempotence, backups, unchanged original route/client')


if __name__=='__main__':main()

"""Build the Windows desktop player distribution with the existing toolchain."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess
import sys
import zipfile
from build_assets import build
from qqt_editor import __version__

ROOT=Path(__file__).resolve().parent


def main():
    p=argparse.ArgumentParser()
    p.add_argument('--client',required=True,type=Path)
    p.add_argument('--output',required=True,type=Path)
    args=p.parse_args()
    output=args.output.resolve()
    output.mkdir(parents=True,exist_ok=True)
    portable=output/'QQ堂地图工坊'
    portable.mkdir(exist_ok=True)
    report=build(args.client,portable/'素材包.qqassets')
    work=output/'build'
    work.mkdir(exist_ok=True)
    command=[sys.executable,'-m','PyInstaller','--noconfirm','--onefile','--windowed',
             '--name','QQ堂地图工坊','--paths',str(ROOT),'--distpath',str(portable),
             '--add-data',str(portable/'素材包.qqassets')+';.',
             '--workpath',str(work/'pyinstaller'),'--specpath',str(work),str(ROOT/'地图工坊.pyw')]
    with (output/'BUILD.log').open('wb') as log:
        subprocess.run(command,cwd=ROOT,stdout=log,stderr=subprocess.STDOUT,check=True)
    # All fixed assets are now inside the one-file player EXE.
    (portable/'素材包.qqassets').unlink()
    shutil.copy2(ROOT/'玩家使用说明.txt',portable/'玩家使用说明.txt')
    manifest={'product':'QQ堂地图工坊','version':__version__,'ui':'Windows desktop / Tk',
              'browser_required':False,'python_install_required':False,'console_window':False,
              'assets':report,'files':[]}
    for path in sorted(portable.rglob('*')):
        if path.is_file():
            manifest['files'].append({'path':path.relative_to(portable).as_posix(),'bytes':path.stat().st_size,
                                      'sha256':hashlib.sha256(path.read_bytes()).hexdigest()})
    (output/'BUILD-MANIFEST.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2),encoding='utf-8')
    package=output/('QQ堂地图工坊-'+__version__+'-玩家桌面版.zip')
    with zipfile.ZipFile(package,'w',zipfile.ZIP_DEFLATED) as archive:
        for path in sorted(portable.rglob('*')):
            if path.is_file():
                archive.write(path,str(Path('QQ堂地图工坊')/path.relative_to(portable)))
    print(json.dumps({'package':str(package),'bytes':package.stat().st_size,
                      'sha256':hashlib.sha256(package.read_bytes()).hexdigest()},ensure_ascii=False))


if __name__=='__main__':
    main()

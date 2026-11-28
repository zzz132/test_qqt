"""Build inert x86/x64 modules and check their real Windows enumeration.

No original sample, game, foreign process or protected native chain is run.
"""
import argparse
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--compiler-bin', type=Path, required=True)
    parser.add_argument('--out', type=Path, required=True)
    parser.add_argument('--race', action='store_true')
    args = parser.parse_args()
    args.out.mkdir(parents=True, exist_ok=False)
    for arch, compiler in [('32','i686-w64-mingw32-clang++.exe'), ('64','x86_64-w64-mingw32-clang++.exe')]:
        common = [str(args.compiler_bin/compiler), '-std=c++17', '-O2', '-Wall', '-Wextra', '-Werror', '-static', str(ROOT/'native/qqt-features/runtime_admission_fixture.cpp')]
        subprocess.run(common+['-shared','-DQQT_RUNTIME_FIXTURE_DLL=1','-o',str(args.out/('ordinary'+arch+'.dll'))], check=True)
        subprocess.run(common+['-municode','-o',str(args.out/('ordinary'+arch+'.exe'))], check=True)
    env = os.environ.copy()
    env['QQT_ADMISSION_NATIVE_FIXTURES'] = str(args.out.resolve())
    command = [r'C:\Program Files\Go\bin\go.exe', 'test','-json','-count=1','-run','^TestRuntimeAdmissionNativeModuleEnumeration$','./internal/clientadmission']
    if args.race: command.insert(2,'-race')
    subprocess.run(command, cwd=ROOT, env=env, check=True)


if __name__ == '__main__': main()

"""Root integration: restore the approved art payload, keep reviewed binaries.

Uses the pre-character-HD release manifest; never mutates its hard-linked files.
The installer also removes only the exact withdrawn character/monster pixel names.
"""
from pathlib import Path
from datetime import datetime, timezone
import argparse
import ctypes
import hashlib
import json
import os
import shutil
import struct
import subprocess
import time

TASK = Path(r'E:\QQ堂\工作区\高清撤回恢复原画-20261108')
ROOT = TASK / 'release-original-art-20261108'
PREVIOUS = Path(r'E:\QQ堂\工作区\对局检测降载-20261108\release-admission-20261108')
FORMAL = Path(r'E:\ds工作区\codex\2026-09-18\new-chat\work\installer-check-20260920')
HD = Path(r'E:\QQ堂\工作区\人物怪物全量高清化-20261108')
FULL_INDEX = HD / 'staging/character-xbrz4/merged-4x-priority/res/qqt-hd/index.bin'
CHECK = Path(r'E:\QQ堂\工作区\高清资源检测降载-20261108\candidate-r1\qqt-module-check.exe')
ISCC = Path(r'E:\QQ堂\工作区\综合返修-20261102\src\build-assets\inno-setup\6.7.3\ISCC.exe')
CHANGES = {
    'runtime/client-patched/d3d8.dll': '270043b3b843a785f8721f3f797e152541cbd7a320c9168439e1d89b1f3abcfa',
    'runtime/bin/qqt-launcher-core.exe': '60d945e65a9e2e9e5f3195bfcd1bf2b10cfce6ed81cec9778a2c511b34418f64',
}
OLD_INDEX = 'a9538c021f9a3460ab4e5b47533b54c79a1d9002c96c126d4273463b7b73a878'
NEW_INDEX = '20bdaf71c8c7da46d8e746fe38af4412d1701591d503987aa46d6038c4e7fb90'
PUBLIC = 'QQ堂1108内测版-原画恢复版.exe'
OUTPUT = 'QQTang-Client-Setup-20261108-original-art'
FLAGS = subprocess.CREATE_NO_WINDOW | subprocess.BELOW_NORMAL_PRIORITY_CLASS


def sha(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def read(path):
    return json.loads(path.read_text('utf-8-sig'))


def write(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def records(path):
    data = path.read_bytes()
    count = struct.unpack_from('<I', data, 8)[0]
    assert data[:8] == b'QQTHDIM1' and len(data) == 12 + count * 80
    return count, {data[12+i*80+48:12+i*80+80].hex()+'.bin' for i in range(count)}


def prepare():
    assert not ROOT.exists(), 'Never overwrite a stage.'
    baseline = read(PREVIOUS / 'receipts/stage-leaves.json')
    assert len(baseline) == len({row['path'] for row in baseline}) == 20190
    old_hd = PREVIOUS / 'stage/runtime/client-patched/res/qqt-hd'
    assert sha(old_hd / 'index.bin') == OLD_INDEX and sha(FULL_INDEX) == NEW_INDEX
    old_count, old_refs = records(old_hd / 'index.bin')
    new_count, new_refs = records(FULL_INDEX)
    old_files = {p.name for p in (old_hd / 'pixels').iterdir()}
    # Index digests are sufficient; withdrawal deletes the generated pixels.
    # Do not require obsolete multi-GB images just to build a rollback package.
    new_files = new_refs - old_files
    assert (old_count, new_count, len(old_files), len(new_files)) == (5090, 43819, 5089, 39315)
    assert old_refs <= old_files and new_files <= new_refs and not new_files & old_files
    (ROOT / 'receipts').mkdir(parents=True)
    write(ROOT / 'receipts/withdrawn-pixels.json', sorted(new_files))
    shutil.copy2(FULL_INDEX, ROOT / 'receipts/withdrawn-index.bin')
    copied = linked = 0
    for row in baseline:
        relative = row['path']
        source = PREVIOUS / 'stage' / relative
        assert source.resolve().is_relative_to((PREVIOUS / 'stage').resolve())
        assert source.is_file() and sha(source) == row['sha256'], relative
        target = ROOT / 'stage' / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        mutable = source.suffix.lower() in ('.ini', '.cfg', '.xml', '.json', '.tpf', '.txt', '.log', '.dat')
        if mutable or relative.startswith('configs/') or relative in CHANGES:
            shutil.copy2(source, target)
            copied += 1
        else:
            os.link(source, target)
            linked += 1
    for name in ('scripts', 'build-assets'):
        shutil.copytree(PREVIOUS / name, ROOT / name)
    for name in ('build', 'artifacts'):
        (ROOT / name).mkdir()
    for relative, digest in CHANGES.items():
        source = FORMAL / relative
        assert sha(source) == digest, relative
        target = ROOT / 'stage' / relative
        temporary = target.with_name(target.name + '.original-art-new')
        assert not temporary.exists()
        shutil.copy2(source, temporary)
        temporary.replace(target)
    script = ROOT / 'scripts/QQTang-Client-Setup-20261104.iss'
    script_text = script.read_text('utf-8-sig')
    assert script_text.count('[InstallDelete]') == script_text.count('[Files]') == 1
    lines = ['; Exact withdrawn 20261108 character/monster textures; preserve all earlier UI/badge pixels.']
    for name in sorted(new_files):
        assert len(name) == 68 and name.endswith('.bin') and all(c in '0123456789abcdef' for c in name[:-4])
        lines.append('Type: files; Name: "{app}\\runtime\\client-patched\\res\\qqt-hd\\pixels\\' + name + '"')
    script_text = script_text.replace('[Files]', '\n'.join(lines) + '\n\n[Files]')
    script.write_text(script_text, encoding='utf-8-sig')
    leaves = []
    for row in baseline:
        relative = row['path']
        target = ROOT / 'stage' / relative
        expected = CHANGES.get(relative, row['sha256'])
        assert sha(target) == expected, relative
        leaves.append(dict(path=relative, bytes=target.stat().st_size, sha256=expected))
    client = ROOT / 'stage/runtime/client-patched'
    config = (client / 'config/GameCFG.ini').read_bytes()
    assert config.count(b'limitfps=256') == 1 and b'highResolutionClock=1' in config
    assert sha(client / 'res/qqt-hd/index.bin') == OLD_INDEX
    assert {p.name for p in (client / 'res/qqt-hd/pixels').iterdir()} == old_files
    check = subprocess.run([str(CHECK), '-client-root', str(client)], capture_output=True, timeout=60, creationflags=FLAGS)
    (ROOT / 'receipts/stage-module-check.log').write_bytes(check.stdout+check.stderr)
    strict = json.loads(check.stdout.decode('utf-8-sig'))
    assert check.returncode == 0 and strict['allowed'] and strict['modules'] == 47 and not strict['sample_execution']
    write(ROOT / 'receipts/stage-leaves.json', leaves)
    result = dict(status='PASS', files=len(leaves), bytes=sum(x['bytes'] for x in leaves),
        baseline=str(PREVIOUS), only_changes_vs_pre_hd=list(CHANGES), copied=copied, hardlinked=linked,
        index_records=old_count, physical_pixel_files=len(old_files), withdrawn_install_delete_files=len(new_files),
        preserved_latest_inspection_scope=True, default_fps=256, options=[64,128,256], monster_movement_hz=64,
        strict_policy=strict, install_script_sha256=sha(script), installer_executed=False)
    write(ROOT / 'receipts/stage.json', result)
    print(json.dumps(result, ensure_ascii=False), flush=True)


def compile_installer():
    assert read(ROOT / 'receipts/stage.json')['status'] == 'PASS'
    output = ROOT / 'artifacts' / (OUTPUT + '.exe')
    assert not output.exists()
    arguments = [str(ISCC), '/DStageDir='+str(ROOT/'stage'), '/DArtifactDir='+str(ROOT/'artifacts'),
        '/DChineseMessages='+str(ROOT/'scripts/ChineseSimplified.isl'),
        '/DAppVersion=1.3.0.0', '/DAppDisplayVersion=1.3', '/DOutputBaseFilename='+OUTPUT,
        '/DInstallerCompression=lzma2/max', '/DInstallerDictionarySize=32768', '/DInstallerBlockThreads=1',
        str(ROOT/'scripts/QQTang-Client-Setup-20261104.iss')]
    write(ROOT / 'build/compiler-args.json', arguments)
    started = time.monotonic()
    with (ROOT/'build/iscc.log').open('wb') as log, (ROOT/'build/iscc.err').open('wb') as err:
        process = subprocess.Popen(arguments, cwd=ROOT, stdout=log, stderr=err, creationflags=FLAGS)
        (ROOT/'build/iscc.pid').write_text(str(process.pid), encoding='ascii')
        code = process.wait()
    result = dict(exit_code=code, elapsed_s=round(time.monotonic()-started,3), output=str(output),
        bytes=output.stat().st_size if output.exists() else 0, sha256=sha(output) if output.exists() else None,
        installer_executed=False)
    write(ROOT/'receipts/compiler.json', result)
    assert code == 0 and 200_000_000 < output.stat().st_size < 300_000_000, result
    print(json.dumps(result,ensure_ascii=False), flush=True)


def publish():
    compiler = read(ROOT/'receipts/compiler.json')
    source = Path(compiler['output'])
    assert compiler['exit_code'] == 0 and sha(source) == compiler['sha256']
    public = Path(r'E:\QQ堂\工作区\综合返修-20261102\交付') / PUBLIC
    assert not public.exists(), 'Never overwrite a delivered installer.'
    shutil.copy2(source, public)
    assert sha(public) == compiler['sha256']
    public.with_suffix('.sha256.txt').write_text(compiler['sha256']+'  '+public.name+'\n', encoding='utf-8')
    public.with_name(public.stem+'-说明.txt').write_text(
        'QQ堂完整客户端，恢复全量高清化之前的人物和怪物画面。\n'
        '覆盖安装会删除本次新增的39315个高清贴图文件，保留原有界面、地图和闪耀徽章。\n'
        '默认256帧，保留64/128/256选择；怪物移动与决策64次/秒，保留检测降载和练习功能。\n'
        '请先退出旧游戏及启动器，再覆盖到原安装目录。未修改云端服务端。\n'
        'SHA256：'+compiler['sha256']+'\n', encoding='utf-8-sig')
    write(ROOT/'DELIVERY-REVIEW.json', dict(status='full_installer_delivered', at_utc=datetime.now(timezone.utc).isoformat(),
        installer=str(public), bytes=public.stat().st_size, sha256=compiler['sha256'],
        source_branch='dev/dev_1.4', payload=read(ROOT/'receipts/stage.json'), cloud_changed=False,
        installer_executed=False))
    print(str(public), flush=True)


if __name__ == '__main__':
    kernel = ctypes.WinDLL('kernel32')
    kernel.SetPriorityClass(kernel.GetCurrentProcess(), 0x4000)
    parser = argparse.ArgumentParser()
    parser.add_argument('action', choices=('prepare','compile','publish'))
    action = parser.parse_args().action
    dict(prepare=prepare, compile=compile_installer, publish=publish)[action]()

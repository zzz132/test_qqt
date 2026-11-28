"""Assemble a tested snapshot from a hash-verified distribution and new builds.

This preserves the distribution's resources; it does not claim a full rebuild
of original proprietary assets or replace a live installation.
"""
import argparse
import hashlib
import json
import shutil
import subprocess
from datetime import datetime, timezone
from pathlib import Path
import zipfile

ROOT = Path(__file__).resolve().parents[1]


def digest(path):
    with path.open('rb') as stream:
        return hashlib.file_digest(stream, 'sha256').hexdigest()


def write_json(path, value):
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(json.dumps(value, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')


def git(*args):
    return subprocess.check_output(['git', '-C', str(ROOT), *args], text=True).strip()


def assemble(baseline, output, recovery, native, binaries, ui, validation_report):
    baseline, output, recovery, native, binaries, ui = [p.resolve() for p in (baseline, output, recovery, native, binaries, ui)]
    if output.exists() or output.with_suffix('.zip').exists():
        raise ValueError('Choose a fresh snapshot output; existing artifacts are preserved')
    if any(output.is_relative_to(p) or p.is_relative_to(output) for p in (baseline, recovery, native, binaries, ui)):
        raise ValueError('Snapshot output must be independent of all inputs')
    if git('status', '--porcelain', '--untracked-files=no'):
        raise ValueError('Commit source changes before assembling a release')
    revision = git('rev-parse', 'HEAD')
    validation = json.loads(validation_report.read_text(encoding='utf-8'))
    if validation.get('source_revision') != revision or not validation.get('tests') or any(
            row.get('status') != 'passed' for row in validation['tests'].values()):
        raise ValueError('Supply successful validation evidence for this source revision')
    old_manifest = json.loads((baseline / 'manifest.json').read_text(encoding='utf-8'))
    for row in old_manifest['files']:
        file = (baseline / row['path']).resolve()
        if not file.is_relative_to(baseline) or file.stat().st_size != row['size'] or digest(file) != row['sha256']:
            raise ValueError('Distribution baseline mismatch: ' + row['path'])
    for file in baseline.rglob('*'):
        if file.is_file() and (file.suffix.lower() in {'.sqlite', '.db', '.dmp'} or file.name.lower() == 'gm-auth.json'):
            raise ValueError('Private runtime state is not an input distribution: ' + str(file))
    replacements = {
        'runtime/client-patched/Client.exe': recovery / 'payload/Client.exe',
        'runtime/client-patched/config/Commodity.ini': ui / 'config/Commodity.ini',
        **{'runtime/client-patched/' + name: native / name for name in ('d3d8.dll', 'qqtrender.pyd', 'qqtfeatures.pyd')},
        **{'runtime/bin/' + name: binaries / name for name in ('qqt-server-local.exe', 'qqt-launcher-core.exe', 'qqt-launch-local.exe', 'qqt-login-immediate.exe')},
        **{'runtime/client-patched/res/uiRes/' + name + '.pyc': ui / 'res/uiRes' / (name + '.pyc')
           for name in ('uiRoom', 'uiMain', 'uiShop', 'uiGame', 'uiSelRoom', 'uiLogin', 'uiLogo', 'uiSelSect')},
    }
    for relative, file in replacements.items():
        if not file.is_file() or not file.stat().st_size:
            raise ValueError('Missing built payload: ' + relative)
    build_info = subprocess.check_output(['go', 'version', '-m', str(replacements['runtime/bin/qqt-server-local.exe'])], text=True)
    if 'vcs.revision=' + revision not in build_info or 'vcs.modified=false' not in build_info or 'CGO_ENABLED=1' not in build_info or 'github.com/microsoft/onnxruntime/go' not in build_info:
        raise ValueError('Server is not a clean ONNX build of the selected source revision')
    subprocess.run(['python', str(ROOT / 'scripts/patch-python23-feature-ui.py'), str(ui / 'res/uiRes'),
                    '--pytools', str(ROOT / 'build-assets/pytools'), '--check'], check=True)
    shutil.copytree(baseline, output)
    docs = output / 'docs'
    docs.mkdir(exist_ok=True)
    # These are metadata from the fresh output copy, not user resources.
    shutil.move(str(output / 'manifest.json'), str(docs / 'baseline-20260930-manifest.json'))
    shutil.move(str(output / 'README-测试说明.md'), str(docs / 'baseline-20260930-README.md'))
    for relative, file in replacements.items():
        shutil.copy2(file, output / relative)
    for file in (ROOT / 'configs').rglob('*'):
        if file.is_file() and file.suffix.lower() in {'.json', '.onnx'}:
            destination = output / 'configs' / file.relative_to(ROOT / 'configs')
            destination.parent.mkdir(parents=True, exist_ok=True)
            shutil.copy2(file, destination)
    config_path = output / 'configs/server-directory-local-ui.json'
    config = json.loads(config_path.read_text(encoding='utf-8'))
    config.update(capture_packets=False, capture_max_mb=64, log_file_max_mb=16, log_file_backups=3, log_level='info')
    write_json(config_path, config)
    shutil.copy2(ROOT / 'assets/client-config/GFX.ini', output / 'runtime/client-patched/config/GFX.ini')
    for name in ('首次进小区UDP身份移交修复-20261001.md', '探险主机直连接管设计-20261001.md',
                 '探险多人收包协议修复-20261001.md', 'server-log-retention-20260930.md', 'main-探险六项恢复-20260929.md',
                 '源码与实装遗漏核对-20261001.md'):
        shutil.copy2(ROOT / 'docs' / name, docs / name)
    shutil.copy2(ROOT / 'docs/小区重进与BOSS召唤掉落修复-20261001.md', docs)
    shutil.copy2(recovery / 'verification.json', output / 'runtime/patches/adventure-six-verification.json')
    (docs / 'server-build-info.txt').write_text(build_info, encoding='utf-8')
    # Every bitmap/model/map stays intact. Reviewed UI bytecode is the only
    # resource-tree replacement; record it separately from original artwork.
    preserved = 0
    changed_ui = []
    for group in ('object', 'res', 'map'):
        for file in (baseline / 'runtime/client-patched' / group).rglob('*'):
            if file.is_file():
                destination = output / file.relative_to(baseline)
                relative = file.relative_to(baseline).as_posix()
                if digest(destination) != digest(file):
                    if relative not in replacements or file.suffix != '.pyc':
                        raise ValueError('Original client resource changed: ' + str(file))
                    changed_ui.append(relative)
                else:
                    preserved += 1
    report = {
        'source_revision': revision, 'baseline_revision': old_manifest['source_revision'],
        'original_resource_files_preserved': preserved, 'source_inputs_modified': False,
        'recompiled_files': [p for p in replacements if not p.endswith(('/Client.exe', '/Commodity.ini'))],
        'generated_catalog': 'runtime/client-patched/config/Commodity.ini',
        'updated_ui_bytecode': changed_ui,
        'client_patch_recovery': json.loads((recovery / 'verification.json').read_text(encoding='utf-8')),
        'validation': validation,
        'network_mode': 'local', 'public_deployment': 'not performed', 'live_gameplay_acceptance': 'pending',
        'dynamic_host_takeover': 'design only, not enabled', 'all_art_hd': False,
    }
    write_json(docs / 'source-and-package-audit.json', report)
    (output / 'README-测试说明.md').write_text(
        '# QQ 堂客户端和服务端完整候选测试包（2026-10-01）\n\n'
        f'服务端及新编译组件源码：qqtang-dev-team/qqtang-dev，{revision}。\n'
        f'原游戏资源和 WPF 启动器来自校验通过的 {old_manifest["source_revision"]} 分发包；Python 功能模块已按当前源码更新，本次未修改图片。\n\n'
        '默认连接本机 127.0.0.1。先运行 start-server-windows.cmd，再打开 QQTang-Client.exe。\n'
        '多人跨电脑测试须另设网络地址和监听；此默认配置不能直接部署公网。\n\n'
        '包括普通小猪零勇气、六项探险补丁、原生 ACK/GameID 包头修复、TCP 身份移交时 UDP 接收身份保留、\n'
        '限量日志与默认关闭逐包抓取。客户端糖泡状态已移入可写内存，并重建当前 main 的原生功能与渲染 DLL。\n'
        '本次另含小区进入前清理、退出时 UDP 身份清理、多人同队 BOSS 开局修复、原生掉落数组布局修复。\n'
        '商城单人BOSS卡（30098）为 1 糖币，客户端商品表与服务端结算同步更新。\n'
        '单人仍需该卡及对应召唤材料；年兽还需皮和角。公网剩 1 血闪退尚无对局异常栈，不能宣称全部解决。\n'
        '日志每份 16 MiB，保留 3 个备份。原图片、模型与地图均保留，未声称全部高清化。\n\n'
        '自动测试通过；公网部署和真实多人游戏验收尚未完成。主机动态接管只附设计，未启用。\n'
        '旧公网服务端不会因下载客户端自动更新。请勿直接覆盖运营数据库、管理员凭据或现有网络配置。\n'
        'docs 内含源码核对、构建版本及边界说明。release-manifest.json 记录所有有效包文件的 SHA-256。\n', encoding='utf-8')
    files = [{'path': p.relative_to(output).as_posix(), 'size': p.stat().st_size, 'sha256': digest(p)}
             for p in sorted(output.rglob('*')) if p.is_file()]
    manifest = {'schema_version': 1, 'package_name': output.name, 'generated_utc': datetime.now(timezone.utc).isoformat(),
                'source_revision': revision, 'source_dirty': False, 'baseline_revision': old_manifest['source_revision'],
                'network_mode': 'local', 'files': files}
    write_json(output / 'release-manifest.json', manifest)
    subprocess.run(['python', str(ROOT / 'scripts/verify-player-client.py'), str(output)], check=True)
    with zipfile.ZipFile(output.with_suffix('.zip'), 'x', compression=zipfile.ZIP_DEFLATED, compresslevel=5) as archive:
        for file in sorted(output.rglob('*')):
            if file.is_file(): archive.write(file, output.name + '/' + file.relative_to(output).as_posix())
    with zipfile.ZipFile(output.with_suffix('.zip')) as archive:
        if failure := archive.testzip(): raise ValueError('ZIP integrity failure: ' + failure)
    zip_hash = digest(output.with_suffix('.zip'))
    output.with_suffix('.zip.sha256').write_text(zip_hash + '  ' + output.name + '.zip\n', encoding='utf-8')
    return {'output': str(output), 'archive_sha256': zip_hash, 'files': len(files), 'resources_preserved': preserved}


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    for name in ('baseline', 'output', 'recovery', 'native', 'binaries', 'ui', 'validation-report'):
        parser.add_argument('--' + name, required=True, type=Path)
    args = parser.parse_args()
    print(json.dumps(assemble(args.baseline, args.output, args.recovery, args.native, args.binaries, args.ui, args.validation_report), ensure_ascii=False))

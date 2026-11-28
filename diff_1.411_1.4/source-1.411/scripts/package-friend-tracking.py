"""Package the reviewed tracking UI against an explicit installed baseline."""
import argparse
import hashlib
import importlib.util
import json
from pathlib import Path
import shutil
import zipfile


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    root = Path(__file__).resolve().parent.parent
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--baseline', type=Path, required=True, help='Patched client root, containing Client.exe')
    parser.add_argument('--server', type=Path, required=True, help='Built Windows qqt-server executable')
    parser.add_argument('--native', type=Path, required=True, help='Built qqtfeatures.pyd with friend tracking receiver')
    parser.add_argument('--output', type=Path, required=True, help='Fresh package directory; a sibling ZIP is also written')
    args = parser.parse_args()
    baseline, output = args.baseline.resolve(), args.output.resolve()
    archive = output.with_suffix('.zip')
    if output.exists() or archive.exists():
        raise ValueError('Choose a fresh package path')
    for path in (baseline / 'Client.exe', baseline / 'QQTSection.dll', baseline / 'qqtfeatures.pyd', args.server, args.native):
        if not path.is_file():
            raise ValueError('Missing package input: ' + str(path))
    import sys
    sys.path.insert(0, str(root / 'build-assets/pytools'))
    source = root / 'scripts/patch-python23-feature-ui.py'
    spec = importlib.util.spec_from_file_location('feature_patcher', source)
    patcher = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patcher)
    client = output / 'client'
    files = []
    for module in ('uiMain', 'uiSelRoom', 'uiSelSect'):
        relative = 'res/uiRes/' + module + '.pyc'
        before, target = baseline / relative, client / 'payload' / relative
        target.parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(before, target)
        reviewed = root / 'scripts/feature-ui' / (module + '.py')
        patcher.patch(target, reviewed)
        patcher.verify(target, reviewed)
        files.append({'path': relative, 'previous_sha256': sha(before), 'sha256': sha(target)})
    target = client / 'payload/qqtfeatures.pyd'
    shutil.copy2(args.native, target)
    files.append({'path': 'qqtfeatures.pyd', 'previous_sha256': sha(baseline / 'qqtfeatures.pyd'), 'sha256': sha(target)})
    manifest = {'schema_version': 1, 'feature': 'friend-tracking', 'anchor': {
        'client_exe_sha256': sha(baseline / 'Client.exe'),
        'qqtsection_sha256': sha(baseline / 'QQTSection.dll')}, 'files': files}
    (client / 'manifest.json').write_text(json.dumps(manifest, indent=2) + '\n', encoding='utf-8')
    shutil.copy2(root / 'scripts/install-incremental-client-patch.ps1', client)
    server = output / 'server/qqt-server-local.exe'
    server.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(args.server, server)
    (output / 'server/sha256.txt').write_text(sha(server) + '  qqt-server-local.exe\n', encoding='ascii')
    (output / 'README.txt').write_text(
        '好友追踪更新\n\n'
        '先更新服务器：停止服务器，备份现有 runtime/bin/qqt-server-local.exe，'
        '替换为 server/qqt-server-local.exe，再按原配置启动。不修改数据库和配置。\n'
        '再更新客户端：退出游戏，在 PowerShell 中执行：\n'
        '& .\\client\\install-incremental-client-patch.ps1 '
        '-ClientRoot "你的客户端目录\\runtime\\client-patched"\n'
        '本次包含原生接收组件 qqtfeatures.pyd，必须与 UI 一起更新。'
        '客户端安装器校验版本并自动备份。版本不符会拒绝安装。'
        '回退时关闭游戏，将安装器生成的 backup-* 中的文件复制回客户端目录。\n\n'
        '仅自己的在线好友可追踪。同服务器跨小区；等待房间确认离房，游戏中不能追踪。'
        '密码房需输入密码，满房和游戏中不强行进入。\n'
        '自动测试已验证协议和流程，发布前仍需双客户端实机验收。\n', encoding='utf-8')
    with zipfile.ZipFile(archive, 'w', zipfile.ZIP_DEFLATED) as bundle:
        for path in sorted(output.rglob('*')):
            if path.is_file(): bundle.write(path, path.relative_to(output))
    print(archive)


if __name__ == '__main__': main()

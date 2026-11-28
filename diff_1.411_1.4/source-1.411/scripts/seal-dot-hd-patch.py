"""Seal a verified dot staging directory as a reversible client-only update."""
import argparse
import hashlib
import json
from pathlib import Path
import shutil
import subprocess

import pefile


def sha(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--staging', type=Path, required=True)
    p.add_argument('--client', type=Path, required=True)
    p.add_argument('--renderer', type=Path, required=True)
    a = p.parse_args()
    repo = Path(__file__).resolve().parents[1]
    stage = a.staging.resolve(strict=True)
    client = a.client.resolve(strict=True)
    if stage.is_relative_to(client) or client.is_relative_to(stage) or (stage/'manifest.json').exists():
        raise ValueError('Use an unsealed stage outside the client directory')
    report = json.loads((stage/'verification.json').read_text('utf8'))
    if report['unresolved_conflict_keys'] or report['active_frames'] != report['native_planes_verified']:
        raise ValueError('Staging is not fully checked')
    pe = pefile.PE(str(a.renderer))
    exports = {s.name.decode('ascii') for s in pe.DIRECTORY_ENTRY_EXPORT.symbols if s.name}
    if pe.FILE_HEADER.Machine != 0x14c or 'Direct3DCreate8' not in exports or any(
        'Capture' in name or 'GeometryTrace' in name or name=='GetHDImageGeometry' for name in exports):
        raise ValueError('Choose the production x86 renderer, not the capture test DLL')
    payload = stage/'payload'
    shutil.copy2(a.renderer,payload/'d3d8.dll')
    (payload/'config').mkdir(exist_ok=True)
    (payload/'config/HDUI.ini').write_text('[HDUI]\nenabled=1\n',encoding='ascii')
    files = []
    for path in sorted(payload.rglob('*')):
        if not path.is_file():
            continue
        relative = path.relative_to(payload).as_posix()
        previous = client/relative
        files.append(dict(path=relative,sha256=sha(path),size_bytes=path.stat().st_size,
                          previous_sha256=sha(previous) if previous.is_file() else None,
                          allow_missing=relative.startswith('object/')))
    anchors = [dict(path=relative,sha256=sha(client/relative)) for relative in
        ['Client.exe','GFX.dll','gameUI.dll','QQTSection.dll','data/object.idx','data/object.pkg']]
    revision = subprocess.check_output(['git','-C',str(repo),'rev-parse','HEAD'],text=True).strip()
    mapped = sum(r['mapping_status'].startswith('mapped_') for r in report['frames'])
    manifest = dict(schema_version=1,patch_type='qqt-dot-hd',source_revision=revision,
                    reviewed_frames=report['active_frames'],hd_frames=mapped,index_records=report['index_records'],
                    returned_manifest_sha256=report['returned_manifest_sha256'],anchors=anchors,files=files,
                    retained=report['kept_original'],player_client_modified=False,
                    renderer_sha256=sha(a.renderer),full_gameplay_acceptance=False)
    (stage/'manifest.json').write_text(json.dumps(manifest,ensure_ascii=False,indent=2)+'\n',encoding='utf8')
    shutil.copy2(repo/'scripts/install-hd-client-patch.ps1',stage/'install.ps1')
    (stage/'README.txt').write_text(
        'QQ堂高清美术资源更新 2026-10-01\n\n'
        f'逐帧核对 {report["active_frames"]} 帧，接入 {mapped} 帧 / {report["index_records"]} 份去重高清纹理。\n'
        '保持原逻辑尺寸、数字切片、帧偏移和 4:3 窗口。3 项旧登录资源、糖币字体以及2项细节变差的小图保留当前原图。\n'
        '退出选定客户端后，在此文件夹运行：\n'
        'powershell -NoProfile -ExecutionPolicy Bypass -File .\\install.ps1 -ClientRoot "客户端的 runtime\\client-patched 目录"\n'
        '检查而不安装：追加 -CheckOnly。安装收据与原渲染文件会保存在此文件夹的 backup-* 中。\n'
        '回退：使用同一命令并追加 -RollbackDirectory "对应 backup-* 目录"。\n'
        '关闭高清纹理：退出客户端后，把 config\\HDUI.ini 的 enabled 改成0。\n'
        '验证范围：原生解码指令、原 GFX 绘制、透明通道、裁切、鼠标映射、缩放和回退路径。完整游戏操作仍须实际客户端验收。\n',encoding='utf8')
    print(json.dumps(dict(files=len(files),hd_frames=mapped,index_records=report['index_records'],
                          bytes=sum(r['size_bytes'] for r in files),renderer_sha256=manifest['renderer_sha256'])))


if __name__ == '__main__':
    main()

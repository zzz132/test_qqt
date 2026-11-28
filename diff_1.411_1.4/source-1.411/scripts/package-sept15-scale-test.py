"""Build a clean Windows test archive from the September 15 package only."""
from pathlib import Path
import hashlib
import json
import zipfile

root=Path(r'E:\用户数据\森\Downloads\9月15日最新客户端')
out=Path(r'E:\qqt-tmp\releases\qqtang-sept15-window-scale-test-20260917.zip')
out.parent.mkdir(parents=True,exist_ok=True)
assert not out.exists(), 'Do not overwrite an existing artifact'
prefix='QQTang-0915-WindowScale-Test/'
readme='''# 9月15日客户端 · 窗口拉伸测试版

这是测试版，不是正式稳定版。请解压到新文件夹，不覆盖日常使用版本。
仅 Windows 10/11 64 位；完整保留此版本客户端、启动器、Windows 服务端及运行资源。
运行 QQTang-Launcher.exe。自己开服选择“仅本机”，启动服务端后连接 127.0.0.1。
连接其他管理员的服务器时填写对方 IP，不需要启动自己的服务端。
本地初始测试账号：1000001 / 1000002，初始密码 123456。不要输入真实 QQ 密码。
本包不含发布者存档、GM 后台设置、抓包和日志；初次开服生成新的本地存档。

## 测试范围
- 拉大、缩小窗口后的画面清晰度；非整数倍缩放可能出现像素边缘。
- 按钮、背包、房间和对局中的鼠标是否偏移。
- 窗口四周 8 像素拖拽热区是否正常，边缘是否消失。
- 最小化恢复，以及远程桌面/远程协助中的游戏画面。

## 已知限制
此前用户反馈远程查看游戏区域黑屏/空白，本版尚未确认解决，正需要复测。
自动模块测试不等同于所有电脑实测通过，不承诺任意拉伸都不会模糊。
请反馈 Windows 版本、显示缩放比例、显卡、窗口尺寸、是否远程及截图。
发生黑屏请退出测试版，使用你自己保留的原版本。

## 版本范围
仅从“9月15日最新客户端”打包；没有混入另一个 QQTang-Local 分发包。
没有改写此版本的游戏玩法或服务端逻辑。原始本机文件不变。
GitHub 私有仓库下载需要仓库访问权限。
'''
config_names={'adventure-rules.json','break-egg-rewards.json','item-image-aliases.json','network.json','role-rules.json','server-directory-local-ui.json','sso-message-trace-stable.json','starter-loadouts.json'}
bin_names={'qqt-launch-local.exe','qqt-launcher-core.exe','qqt-login-immediate.exe','qqt-server-local.exe'}
excluded_dirs={'downtemp','helplog','qqtdownloadtemp','qqtliveupdatetemp','screen','teniolog'}
def include(rel):
    parts=rel.parts
    name=rel.name.lower()
    if rel.as_posix()=='runtime/client-patched/QQTLiveUpdateLogFile.log': return True
    if '.bak' in name or name.endswith(('.orig','.log','.dmp','.tmp','.sqlite','.sqlite-wal','.sqlite-shm','.db')): return False
    if len(parts)==1: return rel.name=='QQTang-Launcher.exe'
    if parts[0]=='configs': return (len(parts)==2 and rel.name in config_names) or parts[1]=='models'
    if parts[0]=='data': return rel.name == 'qqt_combine_recipes.json'
    if parts[0]!='runtime': return False
    if parts[1]=='bin': return len(parts)==3 and rel.name in bin_names
    if parts[1]=='onnxruntime': return parts[2]=='windows-amd64'
    if parts[1] in {'licenses','patches'}: return True
    if parts[1]!='client-patched': return False
    if any(p.lower() in excluded_dirs for p in parts): return False
    if 'profile' in parts: return rel.name=='10000.tpf'
    if rel.name in {'log.txt','LoginInfo.ini'}: return False
    return True

files=[p for p in sorted(root.rglob('*')) if p.is_file() and include(p.relative_to(root))]
meta=json.loads((root/'runtime/client-patched/Client.tp-free.json').read_text())
assert hashlib.sha256((root/'runtime/client-patched/Client.exe').read_bytes()).hexdigest()==meta['sha256']
assert meta['sha256']=='ca7c236381b7c1406a66bdcc6c7b3e4cb95d70e32183cc5f74c275b332ef7980'
entries=[]
with zipfile.ZipFile(out,'x',zipfile.ZIP_DEFLATED,compresslevel=6) as archive:
    for p in files:
        rel=p.relative_to(root).as_posix()
        content=p.read_bytes()
        archive.writestr(prefix+rel,content)
        entries.append({'path':rel,'size':len(content),'sha256':hashlib.sha256(content).hexdigest()})
    archive.writestr(prefix+'测试版说明.md',readme.encode())
    archive.writestr(prefix+'release-manifest.json',json.dumps({'source':'9月15日最新客户端','prerelease':True,'files':entries},ensure_ascii=False,indent=2).encode())
with zipfile.ZipFile(out) as archive:
    assert archive.testzip() is None
    for entry in entries:
        content=archive.read(prefix+entry['path'])
        assert hashlib.sha256(content).hexdigest()==entry['sha256']
info={'path':str(out),'size':out.stat().st_size,'sha256':hashlib.sha256(out.read_bytes()).hexdigest(),'files':len(entries)}
out.with_suffix('.json').write_text(json.dumps(info,indent=2),encoding='utf-8')
print(json.dumps(info,ensure_ascii=False),flush=True)

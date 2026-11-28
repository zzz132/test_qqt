"""Append verified mouse hotfix to the existing authorized test release."""
import hashlib
import importlib.util
import json
from pathlib import Path
import urllib.parse
import urllib.request

spec=importlib.util.spec_from_file_location('gh',Path(__file__).with_name('github-test-release.py'))
gh=importlib.util.module_from_spec(spec); spec.loader.exec_module(gh)
repo='qqtang-dev-team/qqtang-dev'
tag='sept15-window-scale-test-20260917'
artifact=Path(r'E:\qqt-tmp\releases\qqtang-sept15-mouse-v2-test.zip')
content=artifact.read_bytes()
digest=hashlib.sha256(content).hexdigest()
assert digest=='4994037ee53e2f89837f2094100d20a3fceef226f133c21e954bcce43733021c'
release=gh.api(f'repos/{repo}/releases/tags/{tag}')
assert release['prerelease'] and not release['draft']
assets=[a for a in release['assets'] if a['name']==artifact.name]
if assets:
    asset=assets[0]
else:
    upload=release['upload_url'].split('{')[0]+'?name='+urllib.parse.quote(artifact.name)
    req=urllib.request.Request(upload,data=content,method='POST',headers={'Authorization':'Bearer '+gh.token(),'User-Agent':'QQTang-test-release','Content-Type':'application/zip'})
    with urllib.request.urlopen(req,timeout=90) as response: asset=json.load(response)
assert asset['state']=='uploaded' and asset['size']==len(content)
assert asset.get('digest')=='sha256:'+digest
section='''## 鼠标范围补丁 v2（新增，待玩家复测）

已下载原整包的玩家，只需下载 **qqtang-sept15-mouse-v2-test.zip**（约 211 KB）。
关闭游戏，将补丁中的 `runtime` 文件夹合并到 **9月15日拉伸测试包**，覆盖同名文件。
首次下载的玩家：先解压原整包，再覆盖此补丁。原整包没有被替换。

本次补齐鼠标窗口消息的坐标转换，针对“放大后只有左上角 800×600 范围显示游戏鼠标”的反馈。请重点检查右下区域的游戏鼠标与按钮点击、缩小、滚轮及四边拖拽。

350 项输入回归用例通过；真实游戏效果尚待确认。当前环境 GPU 回归无法创建设备，未算作通过；远程黑屏尚未确认解决。不改服务端、玩法或帧率。
仅用于本页的9月15日测试包，不用于其他客户端。若异常，退出游戏后使用自行保留的原版 DLL。

补丁 SHA256：`4994037ee53e2f89837f2094100d20a3fceef226f133c21e954bcce43733021c`

---

'''
# Fetch again before editing to preserve any intervening notes.
fresh=gh.api(f'repos/{repo}/releases/{release["id"]}')
if '## 鼠标范围补丁 v2（新增，待玩家复测）' not in (fresh.get('body') or ''):
    gh.api(f'repos/{repo}/releases/{release["id"]}','PATCH',{'body':section+(fresh.get('body') or '')})
verified=gh.api(f'repos/{repo}/releases/{release["id"]}')
assert any(a['name']==artifact.name and a.get('digest')=='sha256:'+digest for a in verified['assets'])
assert '## 鼠标范围补丁 v2（新增，待玩家复测）' in verified['body']
print(json.dumps({'url':verified['html_url'],'assets':[a['name'] for a in verified['assets']],'sha256':digest},ensure_ascii=False))

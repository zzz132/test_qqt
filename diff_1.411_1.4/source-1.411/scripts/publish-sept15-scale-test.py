"""Create a draft, upload and verify asset, then publish as a prerelease."""
import hashlib
import importlib.util
import json
from pathlib import Path
import urllib.parse
import urllib.request

spec=importlib.util.spec_from_file_location('gh',Path(__file__).with_name('github-test-release.py'))
gh=importlib.util.module_from_spec(spec)
spec.loader.exec_module(gh)
repo='qqtang-dev-team/qqtang-dev'
tag='sept15-window-scale-test-20260917'
artifact=Path(r'E:\qqt-tmp\releases\qqtang-sept15-window-scale-test-20260917.zip')
info=json.loads(artifact.with_suffix('.json').read_text())
assert artifact.stat().st_size==info['size']
digest=hashlib.sha256(artifact.read_bytes()).hexdigest()
assert digest==info['sha256']
existing=gh.api(f'repos/{repo}/releases?per_page=100')
assert not any(r['tag_name']==tag for r in existing), 'Release exists: inspect rather than duplicate'
commit=gh.api(f'repos/{repo}/commits/main')['sha']
body=f'''## 客户端拉伸测试版（9月15日客户端）

**预发布测试版，不是正式稳定版。** 解压到新目录，不覆盖日常版本。

请重点测试：窗口放大/缩小后的清晰度、鼠标偏移、四周 8 像素拖拽区域、最小化恢复和远程画面。

**已知问题：此前反馈远程查看游戏区域黑屏/空白，尚未确认解决。** 请反馈 Windows 版本、显示缩放、显卡、窗口尺寸、远程软件及截图。

附件只取自“9月15日最新客户端”，包含原启动器、客户端与该版本 Windows 服务端、模型和运行资源；没有混入 QQTang-Local。已排除个人存档、后台设置、日志、抓包与旧备份。仅面向 Windows 10/11 64 位。

运行 QQTang-Launcher.exe；本地开服选择“仅本机”，远程联机填写服务器 IP。不要输入真实 QQ 密码。详细说明在压缩包内。

打包校验：逐文件 SHA256 与 ZIP 完整性检查通过。不同电脑的完整登录及对局仍待玩家测试。

此 Release 附件来自本地测试构建，**不代表标签指向的源码已包含全部客户端二进制修改**。

SHA256：`{digest}`
'''
release=gh.api(f'repos/{repo}/releases','POST',{'tag_name':tag,'target_commitish':commit,'name':'9月15日客户端 · 窗口拉伸测试版','body':body,'draft':True,'prerelease':True})
print('Draft created:',release['id'],flush=True)
artifact.with_suffix('.release.json').write_text(json.dumps({'id':release['id'],'repo':repo,'tag':tag}),encoding='utf-8')
upload=release['upload_url'].split('{')[0]+'?name='+urllib.parse.quote(artifact.name)
request=urllib.request.Request(upload,data=artifact.read_bytes(),method='POST',headers={'Authorization':'Bearer '+gh.token(),'User-Agent':'QQTang-test-release','Content-Type':'application/zip'})
with urllib.request.urlopen(request,timeout=600) as response: asset=json.load(response)
assert asset['state']=='uploaded' and asset['size']==info['size']
assert asset.get('digest')=='sha256:'+digest, 'Remote asset digest did not match; draft retained'
print('Remote asset size and SHA256 verified',flush=True)
result=gh.api(f'repos/{repo}/releases/{release["id"]}','PATCH',{'draft':False,'prerelease':True,'make_latest':'false'})
verified=gh.api(f'repos/{repo}/releases/{release["id"]}')
assert verified['draft'] is False and verified['prerelease'] is True
assert any(a['id']==asset['id'] and a['size']==info['size'] for a in verified['assets'])
print(json.dumps({'url':verified['html_url'],'asset':asset['name'],'bytes':asset['size'],'sha256':digest},ensure_ascii=False),flush=True)

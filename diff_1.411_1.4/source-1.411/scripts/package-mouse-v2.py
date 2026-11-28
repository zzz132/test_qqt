from pathlib import Path
import hashlib
import zipfile
root=Path(r'E:\用户数据\森\Downloads\9月15日最新客户端')
repo=Path(__file__).resolve().parents[1]
out=Path(r'E:\qqt-tmp\releases\qqtang-sept15-mouse-v2-test.zip')
files={
 'runtime/client-patched/d3d8.dll':root/'runtime/client-patched/d3d8.dll',
 'runtime/patches/client-clear-scale.json':root/'runtime/patches/client-clear-scale.json',
 '鼠标范围补丁v2-使用说明.md':repo/'docs/9月15日鼠标范围补丁v2-20260917.md',
}
with zipfile.ZipFile(out,'x',zipfile.ZIP_DEFLATED) as archive:
    for name,path in files.items(): archive.write(path,name)
with zipfile.ZipFile(out) as archive:
    assert archive.testzip() is None
    for name,path in files.items(): assert archive.read(name)==path.read_bytes()
print(out)
print('bytes:',out.stat().st_size,'sha256:',hashlib.sha256(out.read_bytes()).hexdigest())

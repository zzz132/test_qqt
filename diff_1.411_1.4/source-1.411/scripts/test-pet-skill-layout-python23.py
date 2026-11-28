"""Validate real retail pet skill classes, geometry switches and hover in Python 2.3."""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess


CHECKS = r'''
import marshal
class TButton: pass
dt_center, dt_vcenter = 1, 4
lightColor = (255,255,255,255)
uiPetPan = 'UI.selRoom.petPan'
value_channel_winrect, value_channel_clientrect, value_channel_captionrect = 1, 2, 3
def code_path(code, path):
    for name in path.split('/'):
        found = [c for c in code.co_consts if type(c)==type(code) and c.co_name==name]
        assert len(found)==1, name
        code = found[0]
    return code
f=open(pyc_path,'rb');f.read(8);code=marshal.load(f);f.close()
original_code=code_path(code,'UI_children_selRoom/children/petPan/children/baseSkillDlg')
qqtOriginalPetBaseSkills=type('OriginalPanel',(),type(lambda:None)(original_code,globals())())
original_hover=qqtOriginalPetBaseSkills.children.skill0.OnMouseMoveIn.im_func
images,rects,texts,shown,bars={},{},{},{},[]
def Win_SetImg(path,value): images[path]=value
def Win_SetRect(path,channel,x,y,w,h): rects[(path,channel)]=(x,y,w,h)
def Win_GetRect(path,channel):
    if path==uiPetPan+'.baseSkillDlg':return (324,98,108,100)
    if path==uiPetPan+'.description':return (0,0,100,20)
    return rects[(path,channel)]
def Win_SetText(path,value):texts[path]=value
def Win_ShowWidget(path,value):shown[path]=value
def sc_drawBar(*args):bars.append(args)
def Win_GetMyPath():return uiPetPan+'.baseSkillDlg.skill3'
def getMyIdx2():return 3
def GetSkillDescription(id):return 'skill-description-%d'%id
moved=[]
def Win_Move2Pos(*args):moved.append(args)
def qqtOriginalShowPetInfoDlg(info):
    global baseSkillIdList
    baseSkillIdList=info
    if len(info)>3:Win_SetText(uiPetPan+'.baseSkillDlg.skill3','fourth')
    return 'original-show-result'
validPet=1
def qqtOriginalUpdatePetInfo():return validPet
exec layout_source
base=uiPetPan+'.baseSkillDlg'
exports=[]
for talents in ([15,17,8],[15,17,8,10],[15,17,8]):
    assert qqtShowPetInfoDlg(talents)=='original-show-result'
    assert QQTPetBaseSkills.children.skill3.OnMouseMoveIn.im_func is original_hover
    count=len(talents)
    bars[:]=[]
    qqtDrawPetBaseSkills()
    if count==3:
        assert images[base]=='object/ui/pet/dlg_baseskill.img'
        assert not bars
        assert not shown[base+'.skill3'] and texts[base+'.skill3']==''
    else:
        assert images[base]=='' and shown[base+'.skill3']
        assert len(bars)==11
    rows=[]
    for index in range(count):
        row=base+'.skill%d'%index
        actual=rects[(row,value_channel_winrect)]
        if count==3:expected=(344,116+28*index,73,22)
        else:expected=(334,109+22*index,88,18)
        assert actual==expected,(index,actual,expected)
        assert rects[(row,value_channel_clientrect)]==(0,0,expected[2],expected[3])
        assert rects[(row,value_channel_captionrect)]==(0,0,expected[2],expected[3])
        rows.append(actual)
    if count==4:
        original_hover()
        assert texts[uiPetPan+'.description']=='skill-description-10'
        assert shown[uiPetPan+'.description'] and moved
    exports.append((count,rows,bars[:]))
# Native empty-pet update can leave old ID globals: restore three-slot mode.
baseSkillIdList=[15,17,8,10]
validPet=0
assert qqtUpdatePetInfo()==0
assert not qqtPetBaseFourRows and not shown[base+'.skill3']
assert images[base]=='object/ui/pet/dlg_baseskill.img'
f=open(export_path,'w');f.write(repr(exports));f.close()
print 'PASS: retail class/hover, 3->4->3/empty pet geometry, caption clipping, matching four frames and no skill API changes'
'''


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    spec = importlib.util.spec_from_file_location('helpers', root/'scripts/test-pet-codex-python23.py')
    helpers = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(helpers)
    source = (root/'scripts/feature-ui/uiSelRoom.py').read_text(encoding='utf-8')
    block = source[source.index('qqtPetBaseFourRows = 0'):source.index('# Private /qqt petcodex')]
    block = block.replace('UI_children_selRoom.children.petPan.children.baseSkillDlg = QQTPetBaseSkills', '')
    block = block.replace('qqtOriginalShowPetInfoDlg = ShowPetInfoDlg', '').replace('qqtOriginalUpdatePetInfo = UpdatePetInfo', '')
    args.output.mkdir(parents=True, exist_ok=True)
    script = 'pyc_path=%s\nexport_path=%s\nlayout_source=%r\n' % (
        helpers.literal(str(args.client.resolve()/'res/uiRes/uiSelRoom.pyc')),
        helpers.literal(str(args.output.resolve()/'geometry.txt')), helpers.escaped(block))
    script += CHECKS
    path = args.output/'skill-layout.py'
    path.write_bytes(script.encode('ascii'))
    powershell = Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(powershell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
        str(root/'scripts/run-python23.ps1'), '-PythonDll', str(args.client.resolve()/'Python23.dll'),
        '-ScriptFile', str(path.resolve())], check=True)


if __name__ == '__main__':
    main()

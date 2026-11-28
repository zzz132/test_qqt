"""Exercise the actual carrier widget fragment in the retail Python 2.3 runtime.
Only the explicit fixture DLL is loaded; no installed game/client is launched.
"""
import argparse,importlib.util,os,subprocess
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
FIXTURE=r"""
class TStatic:pass
class Holder:pass
UI_children_game=Holder();UI_children_game.children=Holder()
value_channel_winrect=1
shown={};rects={};images={};sources={};imageCalls=[]
scene='game'
def Win_GetCurScreen():return scene
def Win_SetImg(path,image):images[path]=image;imageCalls.append((path,image))
def Win_SetRect(path,kind,x,y,w,h):rects[path]=(x,y,w,h)
def Win_ShowWidget(path,on):shown[path]=on
def Win_SetDrawTexRect(path,x,y,w,h):sources[path]=(x,y,w,h)
def Win_SetDrawWinRect(path,x,y,w,h):pass
class Native:
    rows=''
    def activity_carrier_view(self):return self.rows
qqtNativeFeatures=Native()
"""
CHECKS=r"""
assert len([n for n in dir(UI_children_game.children) if n.startswith('qqtActivityCarrier')])==65
qqtNativeFeatures.rows='0,5,100,200|1,2,-20,-10|2,3,580,500|bad|65,0,1,1'
qqtActivityCarrierDraw()
assert images['UI.game.qqtActivityCarrier0'].endswith('caque_5.img')
assert rects['UI.game.qqtActivityCarrier0']==(100,200,163,106)
assert rects['UI.game.qqtActivityCarrier1']==(0,0,143,96)
assert sources['UI.game.qqtActivityCarrier1']==(20,10,143,96)
assert rects['UI.game.qqtActivityCarrier2']==(580,500,20,20)
qqtActivityCarrierDraw();assert len(imageCalls)==3
qqtNativeFeatures.rows='0,0,110,200';qqtActivityCarrierDraw();assert len(imageCalls)==4
assert shown['UI.game.qqtActivityCarrier0'] and not shown['UI.game.qqtActivityCarrier1']
scene='room';qqtActivityCarrierDraw();assert not shown['UI.game.qqtActivityCarrier0']
QQTActivityCarrierPump.__dict__['OnInit']()
assert not qqtCarrierVisible and not qqtCarrierFrames
print 'PASS: retail Python 2.3 six-frame display, viewport clipping, independent slots, cleanup, malformed rows'
"""
def main():
    p=argparse.ArgumentParser();p.add_argument('--python-dll',type=Path,required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
    spec=importlib.util.spec_from_file_location('patcher',ROOT/'scripts/patch-python23-feature-ui.py');m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
    payload=m.payload_for(ROOT/'scripts/feature-ui/uiGame.py').decode('ascii')
    source=m.ascii_gbk_source((ROOT/'scripts/feature-ui/activity_carrier_fragment.py').read_text('utf-8'))
    a.output.parent.mkdir(parents=True,exist_ok=True)
    payload_path=a.output.with_suffix(".ui-game.py")
    payload_path.write_bytes(payload.encode("ascii"))
    script='compile(open(%r).read(),"uiGame","exec")\n'%str(payload_path)+FIXTURE+'\nexec %r\n'%source+CHECKS
    a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_bytes(script.encode('ascii'))
    runner=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(runner),'-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(a.python_dll),'-ScriptFile',str(a.output)],check=True)
if __name__=='__main__':main()

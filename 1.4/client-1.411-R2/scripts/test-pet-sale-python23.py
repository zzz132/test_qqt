#!/usr/bin/env python3
"""Compile full UI and run sale callbacks in retail Python 2.3, with synthetic engine APIs."""
import argparse
import ast
import importlib.util
import os
from pathlib import Path
import subprocess


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--python-dll', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    root = Path(__file__).resolve().parents[1]
    spec = importlib.util.spec_from_file_location('feature_patch', root/'scripts/patch-python23-feature-ui.py')
    patch = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(patch)
    ui = root/'scripts/feature-ui'
    payloads = [patch.payload_for(ui/(name+'.py')).decode('ascii') for name in
                ('uiMain','uiSelRoom','uiRoom','uiShop','uiGame','uiLogin','uiLogo','uiSelSect')]
    source = (ui/'uiMain.py').read_text('utf-8')
    selected = []
    for node in ast.parse(source).body:
        if isinstance(node, (ast.FunctionDef, ast.ClassDef)) and (
            node.name.startswith(('qqtPetSale', 'QQTPetSale')) or
            node.name in ('qqtOpenPetSale','qqtClosePetSale','qqtMakePetSaleCard','qqtUpdatePetSaleMessage','QQTPetCodexDialog')):
            selected.append(ast.get_source_segment(source,node))
        elif isinstance(node, ast.Assign) and any(isinstance(t,ast.Name) and
            (t.id.startswith('qqtPetSale') or t.id=='qqtPetCodexCards') for t in node.targets):
            selected.append(ast.get_source_segment(source,node))
    progress = (ui/'adventure_progress_fragment.py').read_text('utf-8')
    selected.append(next(ast.get_source_segment(progress,n) for n in ast.parse(progress).body
                         if isinstance(n,ast.FunctionDef) and n.name=='qqtDrainAdventureNotices'))
    encoded = '\n\n'.join(selected).encode('gbk')
    escaped = ''.join(chr(b) if b < 128 else '\\x%02x'%b for b in encoded)
    script = 'payloads='+repr(payloads)+'\nfor p in payloads: compile(p,"complete-feature-ui","exec")\n'
    script += """class TButton: pass
class TDlg: pass
class TLabel: pass
class Static: pass
qqtPetCodexTick=lambda *a:None
class Clock:
    now=1000
    def time(self): return self.now
qqtPetCodexTime=Clock()
dt_center=1
dt_vcenter=4
calls=[]
texts={}
state={'account':1000001,'screen':'selRoom','ready':1}
queue=[]
def text(path,value): texts[path]=value
def call(*a): calls.append(a)
GetLocalUin=lambda:state['account']
Win_GetCurScreen=lambda:state['screen']
Win_Timer=call
Win_SetText=text
Win_EnableWidget=call
Win_ShowWidget=call
ui_setCapture=call
SetWisperPlayer=call
SectionChat=call
qqtClosePetCodex=call
qqtGlossBox=call
qqtRoundBox=call
qqtBlueColor=lambda *a:a
qqtReceiveFriendTrack=lambda *a:0
qqtReceiveSpectator=lambda *a:0
qqtReceiveAdventureProgress=lambda *a:0
qqtReceiveAdventureTier=lambda *a:0
class Native:
    def pet_sale_notice_ready(self): return state['ready']
    def feature_command(self,flag,command):
        calls.append(('control',flag,command))
        return 1
    def adventure_notice(self):
        if queue: return queue.pop(0)
        return ''
qqtNativeFeatures=Native()
import sys
sys.modules['qqtfeatures']=qqtNativeFeatures
"""
    sender = (ui/'feature_commands_fragment.py').read_text('utf-8').encode('gbk')
    sender = ''.join(chr(b) if b < 128 else '\\x%02x'%b for b in sender)
    script += 'exec '+repr(sender)+'\n'
    script += 'exec '+repr(escaped)+'\n'
    script += """token='0123456789abcdef0123456789abcdef'
def controls(): return [c[2] for c in calls if len(c)==3 and c[0]=='control']
def notice(body,uin=1000001):
    queue.append('QQT_PET_SALE|%d|%s'%(uin,body))
    qqtDrainAdventureNotices()
QQTPetCodexDialog.children.sell.__dict__['OnClick'](None)
assert controls()==[]
qqtPetSaleSelect(0)
assert controls()==['/qqt petsell quote 28047']
assert qqtPetSaleState['phase']=='quoting'
quote='quote|28047|%s|40000|2|1120'%token
notice(quote,1000002)
assert qqtPetSaleState['phase']=='quoting'
notice(quote)
assert qqtPetSaleState['phase']=='quoted'
qqtPetSaleConfirm()
qqtPetSaleConfirm()
assert controls()==['/qqt petsell quote 28047','/qqt petsell sell 28047 '+token]
qqtClosePetSale()
qqtPetCodexTime.now=1012
qqtOpenPetSale()
qqtPetSaleConfirm()
assert controls()[-2:]==['/qqt petsell sell 28047 '+token]*2
notice('sold|28047|%s|40000|1|40007'%('f'*32))
assert qqtPetSaleState['phase']=='selling'
notice('sold|28047|%s|40000|1|40007'%token)
assert qqtPetSaleState['phase']=='idle'
assert str(40007) in texts['UI.qqtPetSale.status']
qqtPetSaleSelect(0)
state['account']=1000002
qqtPetSaleConfirm()
assert qqtPetSaleState['account']==1000002 and qqtPetSaleState['phase']=='idle'
assert not qqtPetSaleState['open']
state['screen']='room'
qqtOpenPetSale()
before=controls()[:]
qqtPetSaleSelect(0)
qqtPetSaleConfirm()
assert controls()==before
state['screen']='selRoom'
state['ready']=0
qqtPetSaleSelect(0)
assert controls()==before
for i in range(6):
    widget=qqtMakePetSaleCard(i)
    x,y,w,h=widget.rect
    assert 0<=x and x+w<=640 and 0<=y and y+h<=472
assert QQTPetSaleDialog.rect==(80,64,640,472)
print 'PASS: retail Python 2.3 eight complete UI payloads; quote/explicit-sale/raw-notice/account/room/capability/retry callbacks; synthetic APIs only'
"""
    args.output.parent.mkdir(parents=True, exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    powershell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(powershell),'-NoProfile','-ExecutionPolicy','Bypass','-File',
        str(root/'scripts/run-python23.ps1'),'-PythonDll',str(args.python_dll.resolve()),
        '-ScriptFile',str(args.output.resolve())],check=True)


if __name__=='__main__': main()

"""Run the inventory action and count-bound sale in retail Python2.3; APIs are synthetic."""
import argparse
import ast
import importlib.util
import os
from pathlib import Path
import subprocess
import sys

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--python-dll',type=Path,required=True)
    parser.add_argument('--output',type=Path,required=True)
    args=parser.parse_args()
    root=Path(__file__).resolve().parents[1]
    previous=args.output.with_suffix('.legacy.py')
    subprocess.run([sys.executable,str(root/'scripts/test-pet-sale-python23.py'),'--python-dll',str(args.python_dll),'--output',str(previous)],check=True)
    spec=importlib.util.spec_from_file_location('feature_patch',root/'scripts/patch-python23-feature-ui.py')
    patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    script=previous.read_text(encoding='ascii')
    script+='''
class TEdit: pass
class InventoryRoot: pass
UI=InventoryRoot()
UI.children=InventoryRoot()
def inventoryMainInit(): pass
UI.OnInit=inventoryMainInit
def Win_GetText(path): return texts.get(path,'')
state.update({'account':1000001,'screen':'shop','ready':1})
calls[:]=[]
queue[:]=[]
'''
    fragment=(root/'scripts/feature-ui/pet_inventory_sale_fragment.py').read_text(encoding='utf-8')
    script+='exec '+repr(patch.ascii_gbk_source(fragment.replace('coding: utf-8','coding: ascii')))+'\n'
    shop=(root/'scripts/feature-ui/uiShop.py').read_text(encoding='utf-8')
    names=('qqtInventoryTermText','qqtInventoryPetCard','qqtInventoryOpenPetSale','qqtOpenDiscard','qqtUseOrDiscard','qqtInventoryActionReady')
    functions='\n\n'.join(ast.get_source_segment(shop,n) for n in ast.parse(shop).body if isinstance(n,ast.FunctionDef) and n.name in names)
    script+='exec '+repr(patch.ascii_gbk_source(functions))+'\n'
    script+='''
itemList={28047:('petcard',)}
texts['UI.shop.repairDlg.ID']='28047'
texts['UI.shop.repairDlg.title']='pet-card'
qqtInventoryActionReady()
assert texts['UI.shop.repairDlg.removeBtn']=='\xb3\xf6\xca\xdb'
qqtUseOrDiscard(None)
assert controls()==['/qqt petsell quote-count 28047 1']
notice('quote_count|28047|'+token+'|40000|5|1120|1')
assert qqtPetInventoryState['phase']=='quoted'
texts['UI.qqtPetSaleQuantity.quantity']='3'
qqtPetInventoryConfirm()
assert controls()[-1]=='/qqt petsell quote-count 28047 3'
assert len(controls())==2
notice('quote_count|28047|'+token+'|40000|5|1120|1')
assert qqtPetInventoryState['phase']=='quoting'
batchToken='eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee'
notice('quote_count|28047|'+batchToken+'|40000|5|1120|3')
assert qqtPetInventoryState['phase']=='quoted'
assert '120000' in texts['UI.qqtPetSaleQuantity.quote']
qqtPetInventoryConfirm()
qqtPetInventoryConfirm()
command='/qqt petsell sell-count 28047 3 '+batchToken
assert controls()==['/qqt petsell quote-count 28047 1','/qqt petsell quote-count 28047 3',command]
qqtPetInventoryClose()
qqtPetCodexTime.now+=11
qqtOpenPetSaleForItem(qqtPetCodexCards[-1][0])
assert qqtPetInventoryState['card']==28047 and qqtPetInventoryState['count']==3
qqtPetInventoryConfirm()
assert controls()[-2:]==[command,command]
notice('sold_count|28047|'+batchToken+'|40000|2|120000|3',1000002)
assert qqtPetInventoryState['phase']=='selling'
notice('sold_count|28047|'+batchToken+'|40000|2|120000|3')
assert qqtPetInventoryState['phase']=='idle'
assert '120000' in texts['UI.qqtPetSaleQuantity.status']
state['account']=1000002
qqtPetInventoryConfirm()
assert qqtPetInventoryState['account']==1000002 and not qqtPetInventoryState['open']
print 'PASS inventory right-click sale, 3-card quote/confirmation, duplicate click, same-token close/retry, account isolation in retail Python2.3; synthetic engine APIs'
'''
    # Preserve the fixture's intentional GBK byte escapes as ASCII source.
    script=''.join(c if ord(c)<128 else '\\x%02x'%ord(c) for c in script)
    args.output.write_bytes(script.encode('ascii'))
    powershell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(powershell),'-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-File',str(root/'scripts/run-python23.ps1'),'-PythonDll',str(args.python_dll),'-ScriptFile',str(args.output)],check=True)

if __name__=='__main__':main()

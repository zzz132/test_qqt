"""Resolve installed front icons through retail Python 2.3 inventory/shop callbacks.

Rendering/network APIs are doubles; original marshal code and registry values
are real. No game or server is launched.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parents[1]


def module(name):
    spec = importlib.util.spec_from_file_location(name, ROOT/'scripts'/name)
    result = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(result)
    return result


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--client', type=Path, required=True)
    p.add_argument('--icons-root', type=Path, required=True)
    p.add_argument('--output', type=Path, required=True)
    args = p.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    registry = module('patch-python23-item-registry.py')
    registry.configure_xdis(ROOT/'build-assets/pytools')
    literal = module('test-python23-item-registry.py').literal23
    data = {}
    for stem, name in [('itemCFG','itemList'),('commodityCFG','commodityList')]:
        entries = registry.read_python23_data(args.client/'object'/(stem+'.pyc'))[name]
        data[name] = {i:row for i,row in entries.items() if 28001<=i<=28085 and row[0] in ('petcard',b'petcard')}
        for card, row in data[name].items():
            allowed = (card, card-28000) if card <= 28046 else (card,)
            if row[1] not in allowed:
                raise ValueError('Pet card points at another species: %s %d -> %s' % (name, card, row[1]))
    assert data['itemList'][28085][1] == 28085
    script = module('test-shop-pet-python23.py').FIXTURE
    script += '\nitemList='+literal(data['itemList'])+'\ncommodityList='+literal(data['commodityList'])+'\n'
    script += '\nshopPath='+literal(str((args.client/'res/uiRes/uiShop.pyc').resolve()))+'\n'
    script += '\npetPath='+literal(str((args.client/'res/uiRes/uiSelRoom.pyc').resolve()))+'\n'
    script += '\niconsRoot='+literal(str(args.icons_root.resolve()))+'\n'
    script += r'''
shop=marshal.loads(file(shopPath,'rb').read()[8:])
pet=marshal.loads(file(petPath,'rb').read()[8:])
def find(code, path):
    for name in path:
        matches=[c for c in code.co_consts if hasattr(c,'co_code') and c.co_name==name]
        assert len(matches)==1,(name,len(matches))
        code=matches[0]
    return type(lambda:None)(code,globals())
itemGet=find(shop,('ItemList','__get'))
wareGet=find(shop,('WareList','__get'))
current=0
def record():
    n=Node()
    for name in ('m_bItemRoleID','m_bItemStatus','m_dwBuyTime','m_bItemEffect','m_dwAttribute'):
        setattr(n,name,0)
    n.m_nItemID=current;n.m_iCommodityID=current;n.m_szCommodityName='pet'
    n.m_iPriceQQ=0;n.m_iPriceQQGame=0;n.m_iPriceQQTang=100
    n.m_bMemberRebate=100;n.m_bRebate=100
    n.m_nAvailPeriod=-1;n.m_iItemNum=1
    return n
GetEnableItemInfo=lambda *a:record()
fetchCommodity=lambda *a:record()
fetchCommItem=lambda *a:record()
def verify(path):
    data=file(iconsRoot+'/'+path,'rb').read()
    assert data[:8]=='QQF\x1aDIMG',path
    assert data[32:40]=='\x38\x00\x00\x00'*2,path
    alpha=data[68+56*56*2:]
    assert len(alpha)==56*56,path
    for y in range(56):
        for x in range(56):
            if not (6<=x<50 and 8<=y<50):assert alpha[y*56+x]=='\x00',(path,x,y)
for current in itemList:
    result=itemGet(Node(),5,0)
    assert result.picName.endswith('petcard%d.img'%itemList[current][1])
    verify(result.picName)
for current in commodityList:
    result=wareGet(Node(),5,2,0)
    assert result.picName.endswith('petcard%d.img'%commodityList[current][1])
    verify(result.picName)
UpdatePetItemUi=find(pet,('UpdatePetItemUi',))
petRows=[]
cardIds=itemList.keys();cardIds.sort()
for current in cardIds:
    n=Node();n.m_nItemID=current;n.m_iNumOfItem=1;petRows.append(n)
GetAllMyPetItems=lambda:petRows[:]
uiPetPan='UI.petPan';defPetItemCnt=12
pictures=[]
def set_image(path,image):
    if image:pictures.append(image);verify(image)
Win_SetImg=set_image
for petItemPos in range(0,len(petRows),12):UpdatePetItemUi()
assert len(pictures)==len(itemList),(len(pictures),len(itemList))
print 'PASS: retail ItemList=%d, WareList=%d, pet backpack=%d; all images resolve to bounded front resources'%(len(itemList),len(commodityList),len(pictures))
'''
    # Keep the generated Python 2.3 program ASCII, including control literals.
    test = (args.output/'retail-icons.py').resolve()
    test.write_bytes(script.encode('ascii'))
    subprocess.run([str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),
                    '-NoProfile','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),
                    '-PythonDll',str((args.client/'python23.dll').resolve()),'-ScriptFile',str(test)],check=True)


if __name__ == '__main__':
    main()

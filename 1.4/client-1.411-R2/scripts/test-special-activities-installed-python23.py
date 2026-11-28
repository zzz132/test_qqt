"""Patch copied retail PYC files, then exercise their complete shop payload.

The real task widget hierarchy, task callbacks and shop catalog bytecode run
inside retail Python 2.3. Rendering and network APIs are recording doubles.
The supplied client directory is read only; all output stays in --output.
"""
import argparse
import importlib.util
import os
from pathlib import Path
import shutil
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root', type=Path, required=True)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    target = args.output.resolve()
    if not target.is_relative_to(ROOT / 'outputs'):
        raise ValueError('fixture output must stay within this worktree outputs')
    ui = target / 'ui'
    ui.mkdir(parents=True, exist_ok=True)
    modules = ('uiRoom', 'uiMain', 'uiShop', 'uiGame', 'uiSelRoom', 'uiLogin', 'uiLogo', 'uiSelSect')
    for module in modules:
        shutil.copy2(args.client_root / 'res/uiRes' / (module + '.pyc'), ui / (module + '.pyc'))
    subprocess.run([sys.executable, '-B', str(ROOT / 'scripts/patch-python23-shop-default.py'),
                    '--pyc', str(ui / 'uiShop.pyc'), '--xdis-root', str(ROOT / 'build-assets/pytools'), '--no-backup'], check=True)
    command = [sys.executable, '-B', str(ROOT / 'scripts/patch-python23-feature-ui.py'), str(ui),
               '--pytools', str(ROOT / 'build-assets/pytools')]
    subprocess.run(command, check=True)
    subprocess.run(command + ['--check'], check=True)
    spec = importlib.util.spec_from_file_location('fixture', ROOT / 'scripts/test-shop-pet-python23.py')
    fixture = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(fixture)
    spec = importlib.util.spec_from_file_location('categories', ROOT / 'scripts/test-shop-categories-python23.py')
    categories = importlib.util.module_from_spec(spec)
    spec.loader.exec_module(categories)
    pending = target / 'pending'
    pending.mkdir(exist_ok=True)
    script = 'qqtActivityPendingDirectory=%s\n' % fixture.literal(str(pending))
    script += fixture.FIXTURE + categories.SETUP
    script += "\nf=open(%s,'rb');f.read(8);shop_code=marshal.load(f);f.close()\n" % fixture.literal(str(ui / 'uiShop.pyc'))
    script += "locals_=function_from(shop_code,'WareList')()\nWareList=type('WareList',(),locals_)\n"
    for name in ('ui_updateWares', 'ui_updateWarePages', 'ui_updateAll', 'setLRPosition',
                 'setItemType', 'setItemSubType', 'hideWareForFruitMachine', 'makeStr', 'num2chinese'):
        script += '%s=function_from(shop_code,%r)\n' % (name, name)
    script += r'''
makeStr.func_defaults=(0,)
class TCheck: pass
class TTip: pass
class TVScroll: pass
class TScrollBtn: pass
class TSpinDec: pass
class TSpinInc: pass
dt_left=8;dt_top=16
functionTab=type(TTabWin)('functionTab',(TTabWin,),retail_function('UI_children_shop/children/functionTab')())
originalPurpleTab=type(TTabWin)('purplediamondTab',(functionTab,),retail_function('UI_children_shop/children/purplediamondTab')())
UI_children_shop.children.purplediamondTab=originalPurpleTab
realMachineBody=code_path(shop_code,'UI_children_shop/children/fruitMachine')
realMachine=type(TStatic)('fruitMachine',(TStatic,),type(lambda:None)(realMachineBody,globals())())
UI_children_shop.children.fruitMachine=realMachine
realTaskBody=code_path(shop_code,'UI_children_shop/children/taskDlg')
realTask=type('taskDlg',(),type(lambda:None)(realTaskBody,globals())())
UI_children_shop.children.taskDlg=realTask
originalTask=realTask.children.taskBtn0.children.taskCtrBtn.__dict__['OnClick']
originalRect=realTask.children.taskBtn0.rect
GetEnableItemInfo=GetItemInfoFromSec=lambda *args:Node()
GetEnableItemCnt=lambda *args:0
GetAvatarForgeItem=lambda *args:[[],[]]
getCharIconName=lambda *args:''
payloads=[c for c in shop_code.co_consts if isinstance(c,str) and 'QQT_FEATURE_UI_V1' in c]
assert len(payloads)==1
exec payloads[0]
assert issubclass(QQTLuckyTab,originalPurpleTab) and issubclass(QQTLuckyTab,TTabWin)
assert QQTLuckyTab.groupstop==originalPurpleTab.groupstop==5
assert QQTLuckyTab.rect==functionTab.rect==(0,0,1,1)
assert QQTLuckyTab.hotcover=='object/ui/lucky/tab.img'
assert QQTLuckyTab.hotrect==originalPurpleTab.hotrect[:2]+(65,28)
assert QQTLuckyTab.hotrect[0]==284
assert UI_children_shop.children.taskDlg is realTask
assert realTask.children.taskBtn0.children.taskCtrBtn.__dict__['OnClick'] is originalTask
assert realTask.children.taskBtn0.rect[1]==originalRect[1]
assert realTask.children.qqtSpecial.bkimage=='object/ui/task/qqt_tab.img'
assert realTask.children.qqtActivities is QQTSpecialActivities
assert realTask.rect==(401,12,400,500)
machine=UI_children_shop.children.fruitMachine
assert machine is realMachine and machine.rect==(15,406,398,170)
assert machine.bkimagepos==(-15,-52)
assert machine.children.frame.initlayer==-1000
assert machine.children.light.initlayer==10000
assert machine.children.light.framescheme==[(0,6,0,6,0,6,0,6)]
assert machine.children.startBtn.initlayer==machine.children.stopBtn.initlayer==300000
assert machine.children.mascot.rect==(-15,-52,460,235)
assert 0<machine.children.mascot.initlayer<machine.children.light.initlayer
assert machine.children.stopBtn.__dict__['OnClick'] is qqtLuckyStop
taskCalls=[]
def getMyMidIdx(): return 0
def UpdateCurTaskPanel(): taskCalls.append('update')
def RequestDoTask(task): taskCalls.append(task)
tasksIdList=[1234]
currentTaskIdx=1
originalTask(None)
assert taskCalls==['update',1234]
print 'PASS: packed PYC complete shop payload, original native task hierarchy/callback and peer activity tabs'
'''
    script += "\nf=open(%s,'rb');f.read(8);func_code=marshal.load(f);f.close()\n" % fixture.literal(str(args.client_root / 'res/uiRes/uiFunc.pyc'))
    script += r'''
scene='shop';account=12345;visible={};timers={};positions={};ranges={}
def Win_GetCurScreen(): return scene
def GetLocalUin(): return account
def Win_IsVisible(path): return visible.get(path,0)
def Win_ShowWidget(path,value):
    previous=visible.get(path,0)
    visible[path]=value
    if path==qqtTaskRoot and value: realTask.__dict__['OnSelfShow'](path)
    if path==qqtTaskRoot and not value and previous:
        hide=realTask.__dict__.get('OnSelfHide')
        if hide:hide(path)
def Win_Timer(path,value): timers[path]=value
def Win_SetRange(path,value): ranges[path]=value
def Win_SetPos(path,value): positions[path]=value
def Win_GetPos(path): return positions.get(path,0)
Win_SetDrawTexRect=Win_SetDrawColor=Win_SetCapture=Win_SetDrawWinRect=noop
def RequestTasksInfo(): Win_ShowWidget(uiTaskDlg,1)
uiTaskDlg=qqtTaskRoot
taskTestOldCapture=ui_setCapture
ui_setCapture=type(lambda:None)(code_path(func_code,'ui_setCapture'),globals())
def qqtSendFeatureCommand(room,command,expected):
    assert expected==account
    sent.append(command)
    return 1
retail_function('UI_children_shop/children/taskBtn/OnClick')(None)
assert visible[qqtTaskRoot]
before=len(sent)
realTask.children.qqtSpecial.__dict__['OnClick'](None)
assert qqtActivityOpenFlag and visible[qqtActivityRoot], 'special tab did not open in the retail shop scene'
assert len(sent)==before+1 and sent[-1].endswith(' list')
def receipt(body,token=None):
    if token is None:token=qqtActivityAccountState()['lastRead']
    chunks=[body[pos:pos+160] for pos in range(0,len(body),160)]
    for i,chunk in enumerate(chunks):
        encoded=''.join(['%02x'%ord(c) for c in chunk])
        qqtReceiveActivities('QQTACT1|%d|%s|%d|%d|%s'%(account,token,i+1,len(chunks),encoded))
receipt('activity\thalloween-2026\t2\tHalloween\tGM updated dates\n')
assert sent[-1].endswith(' view halloween-2026 ui2')
receipt('state\thalloween-2026\t2\t1792700000\tHalloween\tGM dates\tRules\nwallet\t10000\t30\t0\naction\texchange-bg\tBackground\t32005\t20\t32007\t1\t0\t1\t1\tOnce\n')
assert qqtActivityCanAct()
activitySelectedSnapshot=qqtActivitySelected;readToken=qqtActivityAccountState()['lastRead'];before=len(sent)
currentTaskIdx=0;tasksIdList=[1234];itemList={}
GetTaskMark=GetNpcImgPath=GetTaskDescription=GetTaskDeadLineStr=GetProgressDes=GetAwardDescription=GetTaskName=lambda task:''
GetAwardId=lambda task:0
nativeTaskPanelRefresh=qqtWrapTaskRefresh(retail_function('UpdateCurTaskPanel'))
for unused in range(3):
    # Native task updates can re-show the existing dialog after a late task
    # response. Keep the selected special page and its request/view intact.
    nativeTaskPanelRefresh()
    assert qqtActivityOpenFlag and visible[qqtActivityRoot], 'task refresh flashed back to normal'
    assert qqtActivitySelected==activitySelectedSnapshot and qqtActivityAccountState()['lastRead']==readToken
assert len(sent)==before
qqtActivityTick(qqtActivityRoot+'.timer')
assert qqtActivityOpenFlag
realTask.children.qqtActivities.children.exchange.children.go.__dict__['OnClick'](None)
assert sent[-1].endswith(' act halloween-2026 exchange-bg 1 2 ui2')
realTask.children.qqtNormal.__dict__['OnClick'](None)
assert not qqtActivityOpenFlag and visible[qqtTaskRoot] and not visible[qqtActivityRoot]
realTask.children.qqtSpecial.__dict__['OnClick'](None)
receipt('result\t1\tNo active activities\t0\t0\n')
assert visible[qqtActivityRoot] and qqtActivityOpenFlag
Win_ShowWidget(qqtTaskRoot,0)
assert not qqtActivityOpenFlag and not visible[qqtActivityRoot], 'close must clear the special view immediately'
Win_ShowWidget(qqtTaskRoot,1)
assert not qqtActivityOpenFlag and not visible[qqtActivityRoot], 'a newly opened task dialog starts with normal tasks'
Win_ShowWidget(qqtTaskRoot,0)
qqtActivityTick(qqtActivityRoot+'.timer')
assert not qqtActivityOpenFlag
scene='selRoom';before=len(sent)
realTask.children.qqtSpecial.__dict__['OnClick'](None)
assert not qqtActivityOpenFlag and len(sent)==before
print 'PASS: real task entry -> special tab -> server receipt -> exchange; normal/empty/close/scene transitions'
qqtActivityClearPending(qqtActivityAccountState()['pending'])
scene='shop'
account=12346
enabled={}
def Win_EnableWidget(path,value):enabled[path]=value
itemList={4237:('platform',22,'bubble card'),1621:('bomb',87,'dragon'),1694:('bomb',97,'lion')}
texts['UI.shop.repairDlg.ID']='4237'
assert qqtInventoryActionCaption('4237')=='\xca\xb9\xd3\xc3'
UI_children_shop.children.repairDlg.children.removeBtn.__dict__['OnClick'](None)
assert qqtActivityChannel=='bubble' and visible[qqtBubbleRoot] and sent[-1].endswith(' bubble-lotteries')
receipt('activity\tbubble-test\t1\tBubble card\t\n')
assert sent[-1].endswith(' view bubble-test')
def bubbleView(cards,pity,got):
    return ('state\tbubble-test\t1\t1792700000\tBubble card\tDates\tRules\nwallet\t10000\t0\t0\n'
        'bubble\t%d\t20\t%d\t%d\t0\t1\t1\nbubble-prize\t1621\tDragon\tS\t180\t1\t200\t10000\t0\n'
        'bubble-prize\t1694\tLion\tD\t60\t0\t9800\t10000\t0\n')%(cards,pity,got)
receipt(bubbleView(13,18,0))
assert enabled[qqtBubbleRoot+'.one'] and enabled[qqtBubbleRoot+'.ten']
QQTBubbleLottery.children.ten.__dict__['OnClick'](None)
assert sent[-1].endswith(' act bubble-test draw 10 1')
pending=qqtActivityAccountState()['pending']
before=len(sent)
QQTBubbleLottery.children.one.__dict__['OnClick'](None)
assert len(sent)==before
body='result\t1\tOK\t0\t0\ndraw-result\tlion\t0\ndraw-batch\t10\t0\n'
for i in range(10):
    if i==1:
        body+='draw-item\t%d\tdragon\tDragon\t1621\t1\t1\nbubble-award\t%d\t1621\tDragon\tS\t180\t1\n'%(i,i)
    else:
        body+='draw-item\t%d\tlion\tLion\t1694\t1\t0\nbubble-award\t%d\t1694\tLion\tD\t60\t0\n'%(i,i)
receipt(body+bubbleView(3,20,1),pending['token'])
assert qqtActivityAccountState()['pending'] is None and visible[qqtBubbleBatchRoot]
assert texts[qqtBubbleBatchRoot+'.row1.grade']=='S' and texts[qqtBubbleBatchRoot+'.row9.days']=='+60\xcc\xec'
QQTBubbleBatch.children.confirm.__dict__['OnClick'](None)
assert not visible[qqtBubbleBatchRoot] and enabled[qqtBubbleRoot+'.one'] and not enabled[qqtBubbleRoot+'.ten']
qqtActivityClose()
assert not visible[qqtBubbleRoot]
print 'PASS: installed shop card action -> live bubble read -> ten-draw command -> ordered pity result -> insufficient card state'
itemList[4238]=('platform',23,'wing card')
itemList[1863]=('fpack',59,'angel wing')
texts['UI.shop.repairDlg.ID']='4238'
assert qqtInventoryActionCaption('4238')=='\xca\xb9\xd3\xc3'
UI_children_shop.children.repairDlg.children.removeBtn.__dict__['OnClick'](None)
assert qqtActivityChannel=='wing' and sent[-1].endswith(' wing-lotteries')
receipt('activity\twing-test\t2\tWing card\t\n')
assert sent[-1].endswith(' view wing-test')
receipt('state\twing-test\t2\t1792700000\tWing card\tDates\tRules\nwallet\t10000\t0\t0\n'
    'bubble\t12\t20\t19\t0\t1\t1\t1\nbubble-prize\t1863\tAngel wing\tS\t30\t1\t10000\t10000\t0\n')
assert enabled[qqtBubbleRoot+'.one'] and enabled[qqtBubbleRoot+'.ten']
QQTBubbleLottery.children.one.__dict__['OnClick'](None)
assert sent[-1].endswith(' act wing-test draw 1 2')
pending=qqtActivityAccountState()['pending']
texts['UI.shop.repairDlg.ID']='4237'
UI_children_shop.children.repairDlg.children.removeBtn.__dict__['OnClick'](None)
assert qqtActivityChannel=='bubble'
receipt('result\t1\tOK\t1863\t1\ndraw-result\twing-1863\t1\ncard-kind\twing\n'
    'bubble-award\t0\t1863\tAngel wing\tS\t30\t1\n',pending['token'])
assert qqtActivityAccountState()['pending'] is None and not visible[qqtBubbleSingleRoot]
assert 'wing' in qqtActivityAccountState()['cardResults']
texts['UI.shop.repairDlg.ID']='4238'
UI_children_shop.children.repairDlg.children.removeBtn.__dict__['OnClick'](None)
assert visible[qqtBubbleSingleRoot] and texts[qqtBubbleSingleRoot+'.name']=='S  Angel wing'
receipt('result\t0\tWing lottery is closed\t0\t0\n')
QQTBubbleSingle.children.confirm.__dict__['OnClick'](None)
assert not visible[qqtBubbleSingleRoot] and not visible[qqtBubbleRoot+'.one']
assert texts[qqtBubbleRoot+'.status']=='Wing lottery is closed'
qqtActivityClose()
print 'PASS: wing card opens its own pool, sends a single draw and restores its own receipt after closing'
ui_setCapture=taskTestOldCapture
'''
    script += categories.CHECKS
    script += r'''
itemList={}
for n,category in enumerate(('platform','bg','bomb','cap','fhadorn','bhadorn','thadorn','hair','mask','eye','mouth','ear','cloth','cladorn','fpack','npack','leg','foot','huanying','footprint','frame','enter','namecard','namecardbound','petcard')):
    id=33000+n
    itemList[id]=(category,id,'downloaded name','downloaded description','',0)
    expected='res/uires/icon/%s/%s%d.img'%(category,category,id)
    assert qqtActivityIcon(id).lower()==expected
    assert qqtLuckyIcon(id).lower()==expected
    assert qqtActivityMaterialName(id)=='downloaded name'
print 'PASS: downloaded equipment/pet cards resolve icons and labels in packed activity/lottery UI'
'''
    for module in modules:
        script += "\nf=open(%s,'rb');f.read(8);packed=marshal.load(f);f.close()\n" % fixture.literal(str(ui / (module + '.pyc')))
        script += "payloads=[c for c in packed.co_consts if isinstance(c,str) and 'QQT_FEATURE_UI_V1' in c]\nassert len(payloads)==1\ncompile(payloads[0],%r,'exec')\n" % module
    script += "print 'PASS: all eight copied retail PYC payloads load and compile in original Python 2.3'\n"
    output = target / 'installed-ui-test.py'
    output.write_bytes(script.encode('ascii'))
    shell = Path(os.environ['WINDIR']) / 'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell), '-NoProfile', '-ExecutionPolicy', 'Bypass', '-File',
                    str(ROOT / 'scripts/run-python23.ps1'), '-PythonDll', str(args.client_root / 'python23.dll'),
                    '-ScriptFile', str(output)], check=True)


if __name__ == '__main__':
    main()

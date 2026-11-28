"""Exercise special activities in the actual retail Python 2.3 runtime."""
import argparse, ast, importlib.util, os, subprocess, tempfile
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]

def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--client-root',required=True,type=Path)
    parser.add_argument('--output',required=True,type=Path)
    args=parser.parse_args()
    args.output.parent.mkdir(parents=True,exist_ok=True)
    journal=tempfile.mkdtemp(prefix='activity-pending-',dir=args.output.parent)
    spec=importlib.util.spec_from_file_location('patch',ROOT/'scripts/patch-python23-feature-ui.py')
    patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
    fragments=('native_icon_fragment.py','special_activities_fragment.py')
    fragment=patch.ascii_gbk_source('\n'.join((ROOT/'scripts/feature-ui'/name).read_text(encoding='utf-8') for name in fragments))
    script='''class TStatic: pass
class TLabel: pass
class TButton: pass
class TDlg: pass
class TEdit: pass
class TVScroll: pass
class TScrollBtn: pass
class TSpinDec: pass
class TSpinInc: pass
positions={};ranges={};images={};imageRects={}
def Win_SetDrawTexRect(*args):pass
def Win_SetDrawWinRect(path,x,y,w,h):imageRects[path]=(x,y,w,h)
def Win_IsVisible(path): return visible.get(path,1)
def Win_SetDrawColor(path,r,g,b,a):pass
def Win_SetImg(path,image): images[path]=image
def Win_SetRange(path,value): ranges[path]=value
def Win_SetPos(path,value): positions[path]=value
def Win_GetPos(path): return positions.get(path,0)

dt_center=1;dt_vcenter=2
texts={};visible={};enabled={};timers={};sent=[];account=12345;scene='shop'
def Win_GetCurScreen(): return scene
def GetLocalUin(): return account
def Win_SetText(path,text): texts[path]=text
def Win_GetText(path): return texts.get(path,'1')
def Win_ShowWidget(path,value): visible[path]=value
def Win_EnableWidget(path,value): enabled[path]=value
def Win_Timer(path,value): timers[path]=value
def ui_setCapture(path): visible[path]=1
def qqtSendFeatureCommand(room,command,expected):
    assert expected==account
    sent.append(command)
    return 1
def originalTask(this): pass
class UI_children_shop:
    class children:
        class taskDlg:
            rect=(401,12,400,500)
            bkimage='object/ui/task/dlg_task.img'
            class children:
                class taskBtn0:
                    rect=(68,387,138,33)
                    OnClick=originalTask
'''
    script+='qqtActivityPendingDirectory=%r\n'%journal
    script+='journalMissingPath=%r\n'%(journal+'/missing/pending.txt')
    script+='exec %r\n'%fragment
    script+=r'''
assert UI_children_shop.children.taskDlg.children.qqtActivities is QQTSpecialActivities
assert not hasattr(UI_children_shop.children,'qqtActivities')
assert UI_children_shop.children.taskDlg.rect==(401,12,400,500)
assert UI_children_shop.children.taskDlg.children.taskBtn0.__dict__['OnClick'] is originalTask
assert UI_children_shop.children.taskDlg.children.taskBtn0.rect==(68,387,138,33)
assert UI_children_shop.children.taskDlg.children.qqtSpecial.bkimage=='object/ui/task/qqt_tab.img'
qqtActivityOpen()
assert qqtActivityOpenFlag and sent, 'shop task center click must issue the activity read'
assert qqtActivityKey('event-'+'x'*122)
assert qqtActivityKey('exchange-'+'x'*128)
assert not qqtActivityKey('x'*161)
assert sent[-1].endswith(' list')
state=qqtActivityAccountState()
def deliver(token,body,who=None,reverse=0):
    if who is None: who=account
    chunks=[body[pos:pos+100] for pos in range(0,len(body),100)]
    indices=range(len(chunks))
    if reverse: indices.reverse()
    for index in indices:
        encoded=''.join(['%02x'%ord(char) for char in chunks[index]])
        qqtReceiveActivities('QQTACT1|%d|%s|%d|%d|%s'%(who,token,index+1,len(chunks),encoded))
firstListToken=state['lastRead']
deliver(firstListToken,'activity\thalloween\t1\tHalloween\tExchange\nmore\t16\n',reverse=1)
assert not state['list'] and len(state['listDraft'])==1
assert sent[-1].endswith(' list 16') and state['lastRead']!=firstListToken
deliver(firstListToken,'activity\tstale\t1\tStale\tIgnore\n')
deliver(state['lastRead'],'activity\tlucky-star\t1\tLucky Star\tDraw\n',reverse=1)
assert len(state['list'])==2 and qqtActivitySelected=='halloween'
view='state\thalloween\t1\t1792310400\tHalloween\tOct24-Nov16\tRules\nwallet\t100000\t30\t8\nquota\tnormal\tNormal\t2\t8\nquota\tboss5\tBoss\t0\t6\naction\tbuy-candy\tBuy candy\t0\t5000\t32005\t1\t0\t2\t1\tDaily limit\naction\texchange-bg\tBackground\t32005\t30\t32001\t1\t0\t1\t1\tPermanent\naction\tcashout\tCashout\t32005\t1\t0\t2000\t0\t0\t1\tNov16 only\n'
token=state['lastRead']
deliver(token,view,who=999,reverse=1)
assert not state['views']
deliver('0'*32,view)
assert not state['views']
deliver(token,view,reverse=1)
assert state['views']['halloween']['wallet']==[100000,30,8]
assert len(state['views']['halloween']['actions'])==3
balanced=qqtActivityParse(view+'balance\t32005\t30\nbalance\t32006\t8\nbalance\t33001\t7\n')
state['views']['halloween']=balanced
qqtActivityRender()
assert visible[qqtActivityPath('balanceNext')]
qqtActivityNextBalance()
assert texts[qqtActivityPath('material0')]==qqtActivityShort(qqtActivityMaterialName(33001),5) and texts[qqtActivityPath('balance0')]=='7'
qqtActivityNextBalance()
state['views']['halloween']=qqtActivityParse(view)
texts[qqtActivityPath('quantity')]='2'
qqtActivityClickAction(0)
pending=state['pending'];command=sent[-1]
assert command.endswith(' act halloween buy-candy 2 1 ui2')
qqtActivityClickAction(0)
assert sent[-1]==command and state['pending'] is pending
pending['deadline']=0
qqtActivityRetry()
assert sent[-1]==command
qqtActivityChoose(1)
assert qqtActivitySelected=='lucky-star' and state['pending'] is pending
result=view.replace('100000\t30\t8','90000\t32\t8')+'result\t1\tPurchased\t32005\t2\n'
deliver(pending['token'],result,reverse=1)
assert state['pending'] is None and qqtActivitySelected=='lucky-star'
assert state['views']['halloween']['wallet']==[90000,32,8]
assert not visible[qqtActivityPath('material0')]
deliver(pending['token'],view)
assert state['views']['halloween']['wallet']==[90000,32,8]
# Scroll all exchange entries continuously; select a reward without sending.
qqtActivitySelected='halloween'
many=qqtActivityParse(view)
many['actions']=[('offer%d'%i,'Offer%d'%i,32005,20,32001,1,0,1,1,'Rule') for i in range(12)]
state['views']['halloween']=many
qqtActivityRender()
assert ranges[qqtActivityPath('scroll')]==9
positions[qqtActivityPath('scroll')]=9
qqtActivityScrolled()
assert texts[qqtActivityPath('row0')+'.name']=='Offer9'
count=len(sent)
qqtActivitySelectRow(2)
assert len(sent)==count and qqtActivitySelection==11
assert 'Offer11' in texts[qqtActivityPath('heading')]
qqtActivityExchange()
pending=state['pending']
assert sent[-1].endswith(' act halloween offer11 1 1 ui2')
account=22222
qqtActivityAccountState()
count=len(sent)
qqtActivityRetry()
assert len(sent)==count
deliver(pending['token'],view+'result\t1\tDone\t32001\t1\n',who=12345)
assert state['pending'] is pending
account=12345
qqtActivityAccountState()
qqtActivitySelected='halloween'
deliver(pending['token'],view+'result\t1\tDone\t32001\t1\n')
assert state['pending'] is None
qqtActivityRead('halloween')
token=state['lastRead']
for bad in ('QQTACT1|12345|%s|0|1|61','QQTACT1|12345|%s|1|65|61','QQTACT1|12345|%s|1|1|gg'):
    assert qqtReceiveActivities(bad%token)==1
assert token in state['reads']
try:
    qqtActivityParse('action\tx\tName\t0\t1\t2\t1\t0\t1\t2\tbad\n')
    raise AssertionError('accepted invalid action flag')
except ValueError: pass
qqtActivitySelected='halloween';scene='room';oldCount=len(sent)
qqtActivityAct('buy-candy',1)
assert len(sent)==oldCount
scene='shop'
qqtActivityAct('buy-candy',1)
pending=state['pending']
assert pending is not None
deliver(pending['token'],'result\t0\tActivity closed\t0\t0\n')
assert state['pending'] is None and 'halloween' not in state['views']
assert sent[-1].endswith(' list') and state['message']=='Activity closed'
qqtActivityNormal()
assert not qqtActivityOpenFlag and visible['UI.shop.taskDlg']
assert timers[qqtActivityRoot+'.timer']==0
assert visible['UI.shop.taskDlg.taskBtn0']
qqtActivityOpen()
assert not visible['UI.shop.taskDlg.taskBtn0']
visible['UI.shop.taskDlg']=0
qqtActivityTick(qqtActivityRoot+'.timer')
assert not qqtActivityOpenFlag
scene='selRoom';count=len(sent)
qqtActivityOpen()
assert not qqtActivityOpenFlag and len(sent)==count
scene='shop';qqtActivityOpen()
scene='selRoom';qqtActivityTick(qqtActivityRoot+'.timer')
assert not qqtActivityOpenFlag and not visible[qqtActivityRoot]


scene='shop';qqtActivityOpen()
state=qqtActivityAccountState()
state['list']=[('halloween','1','Halloween','')]+[('event%d'%i,'1','Event%d'%i,'') for i in range(12)]
qqtActivitySelected='halloween'
state['views']['halloween']=qqtActivityParse(view+'dates\t1792771200\t1794585600\t1794844800\nquota-item\tnormal\t32005\tMatch\n')
qqtActivityRender()
assert UI_children_shop.children.taskDlg.rect==(401,12,400,500)
assert texts[qqtActivityPath('dropEnd')].endswith('11/14 00:00')
assert QQTSpecialActivities.children.exchange.children.row0.children.icon.bkImgDrawRect==(0,0,26,26)
# Independent daily buttons; the reward list excludes login/purchase actions.
assert texts[qqtActivityPath('row0')+'.name']=='Background'
count=len(sent);qqtActivitySelectRow(1);qqtSpecialRulesOpen()
assert qqtActivitySelection==1 and visible[qqtSpecialRules.root]
assert qqtSpecialRules.request['command'].endswith(' view halloween')
deliver(qqtSpecialRules.request['token'],view)
request=qqtSpecialRules.request
assert request['command'].endswith(' rules halloween 0 1 notice-v1')
page='rule-page\thalloween\t1\t0\t18\nrule\t1\tCurrent GM rules\n'+''.join(['rule\t0\tRule%d\n'%i for i in range(1,9)])
deliver(request['token'],page,reverse=1)
newRequest=qqtSpecialRules.request
assert newRequest['offset']==9
deliver(request['token'],page)
assert qqtSpecialRules.request is newRequest
page2='rule-page\thalloween\t1\t9\t18\nrule\t0\tFinal rule\n'+''.join(['rule\t0\tRule%d\n'%i for i in range(10,18)])
deliver(newRequest['token'],page2)
assert texts[qqtSpecialRules.root+'.line0']=='Current GM rules' and not qqtSpecialRules.request
count=len(sent)
for i in range(100):
 positions[qqtSpecialRules.root+'.scroll']=i%10;qqtSpecialRulesScroll()
 qqtActivityTick(qqtActivityRoot+'.timer')
 assert qqtSpecialRules.offset==i%10
assert len(sent)==count
assert texts[qqtSpecialRules.root+'.line0']=='Final rule'
qqtSpecialRulesRefresh()
deliver(qqtSpecialRules.request['token'],view.replace('state\thalloween\t1\t','state\thalloween\t2\t'))
newRequest=qqtSpecialRules.request;assert newRequest['revision']=='2'
deliver(newRequest['token'],'rule-page\thalloween\t2\t0\t1\nrule\t0\tRefreshed rule\n')
assert texts[qqtSpecialRules.root+'.line0']=='Refreshed rule'
qqtSpecialRulesClose()
assert qqtActivitySelection==1 and not visible[qqtSpecialRules.root]
# A rule reply must match this window's own configuration revision.
qqtSpecialRulesOpen()
deliver(qqtSpecialRules.request['token'],view.replace('state\thalloween\t1\t','state\thalloween\t2\t'))
request=qqtSpecialRules.request
state['views']['halloween']['state'][1]='3'
deliver(request['token'],page.replace('halloween\t1\t','halloween\t3\t'))
qqtSpecialRulesRender()
assert texts[qqtSpecialRules.root+'.line0']!='Current GM rules'
qqtSpecialRulesClose()
qqtActivitySelectorOpen();assert visible[qqtActivitySelectorRoot]
qqtActivitySelectorTurn(2)
qqtActivitySelectorChoose(2)
assert qqtActivitySelected=='event11' and not visible[qqtActivitySelectorRoot]
qqtActivityClose()
assert not visible[qqtSpecialRules.root] and not visible[qqtActivitySelectorRoot]
print 'PASS: compact native geometry, daily/reward split, full rules snapshot, 100 local scrolls/ticks without requests, explicit refresh, stale response/revision and dropdown isolation'

print 'PASS: peer tabs, original tasks, multipart framing, account/page/request isolation, same-id retry, authoritative wallet/pity, shop task-center actions'

# Actual transaction recovery: no ordinary read may clear pending accounting.
scene='shop';account=12345;qqtActivitySelected='halloween';qqtActivityOpenFlag=1
state=qqtActivityAccountState();state['views']['halloween']=qqtActivityParse(view)
state['list']=[['halloween','1','Halloween','Exchange']]
qqtActivitySelection=0;qqtActivityScroll=0;qqtActivityExchange()
request=state['pending'];command=request['command'];token=request['token']
assert command.endswith(' act halloween exchange-bg 1 1 ui2'),command
assert qqtActivityLoadPending(account)['token']==token
# A lost final fragment keeps the gate; a background read preserves all parts.
body=view+'result\t1\tExchanged\t32001\t1\n'
chunks=[body[i:i+100] for i in range(0,len(body),100)]
encoded=''.join(['%02x'%ord(c) for c in chunks[0]])
qqtReceiveActivities('QQTACT1|%d|%s|1|%d|%s'%(account,token,len(chunks),encoded))
partial=state['frames'][token]
qqtActivityRead('halloween');assert state['frames'][token] is partial
deliver(state['lastRead'],view)
assert state['pending'] is request and state['frames'][token] is partial
request['deadline']=0;before=len(sent);qqtActivityTick(qqtActivityRoot+'.timer')
assert len(sent)==before+1 and sent[-1]==command and state['pending'] is request
assert not enabled[qqtActivityPath('go')]
# Backoff/limit cannot flood the network, change the transaction or unlock it.
for retry in range(2):
 request['deadline']=0;qqtActivityTick(qqtActivityRoot+'.timer')
assert request['autoRetries']==3
request['deadline']=0;before=len(sent)
for unused in range(100):qqtActivityTick(qqtActivityRoot+'.timer')
assert len(sent)==before and state['pending'] is request
qqtActivitySelectRow(1);assert qqtActivitySelection==1
# Login boundary and a new interpreter's account state restore the same token.
account=0;assert qqtActivityAccountState() is None
account=22222;other=qqtActivityAccountState();assert other['pending'] is None
account=12345;del qqtActivityBuiltins.qqtActivityAccounts[account]
state=qqtActivityAccountState();assert state['pending']['token']==token
qqtActivityOpen();assert sent[-1]==command
assert state['pending']['command']==command
# Matching receipt confirms once, clears the disk record and enables next offer.
qqtActivitySelected='halloween'
deliver(token,body,reverse=1)
assert state['pending'] is None and qqtActivityLoadPending(account) is None
qqtActivitySelection=0;qqtActivityRender();assert enabled[qqtActivityPath('go')]
before=len(sent);deliver(token,body);assert len(sent)==before and state['pending'] is None
# A save failure must happen before any debit request can leave the client.
savedPendingPath=qqtActivityPendingPath
qqtActivityPendingPath=lambda unused:journalMissingPath
before=len(sent);qqtActivityExchange();assert state['pending'] is None and len(sent)==before
qqtActivityPendingPath=savedPendingPath
# Pure reads also recover without manual refresh, using the same read token.
qqtActivityRead('halloween');read=state['readRequest'];read['deadline']=0
before=len(sent);qqtActivityTick(qqtActivityRoot+'.timer')
assert len(sent)==before+1 and sent[-1]==read['command']
deliver(read['token'],view);assert not state.get('readRequest')
# A damaged or foreign record cannot silently allow an unrelated new debit.
handle=open(qqtActivityPendingPath(account),'wb');handle.write('damaged\n');handle.close()
del qqtActivityBuiltins.qqtActivityAccounts[account]
state=qqtActivityAccountState();assert state.get('recoveryError')
state['views']['halloween']=qqtActivityParse(view);qqtActivitySelected='halloween'
before=len(sent);qqtActivityExchange();assert len(sent)==before and state['pending'] is None
handle=open(qqtActivityPendingPath(account),'wb');handle.close()
qqtActivityRecover(True);assert not state.get('recoveryError')
# Failed native send is retried after a delay, never once per timer tick.
originalSend=qqtSendFeatureCommand
def failedSend(room,command,expected):return 0
qqtSendFeatureCommand=failedSend
qqtActivitySelected='halloween';qqtActivitySelection=0;qqtActivityExchange()
request=state['pending'];assert request and request['deadline']==0
before=len(sent);qqtActivityTick(qqtActivityRoot+'.timer');assert len(sent)==before
qqtSendFeatureCommand=originalSend;request['retryAfter']=0
qqtActivityTick(qqtActivityRoot+'.timer');assert sent[-1]==request['command']
deliver(request['token'],view+'result\t0\tRejected\t0\t0\n');assert state['pending'] is None
# Default per-user path requires only the embedded nt module, not os/site.
import nt
savedDirectory=qqtActivityPendingDirectory;savedLocalAppData=nt.environ.get('LOCALAPPDATA')
try:
 nt.environ['LOCALAPPDATA']=savedDirectory;qqtActivityPendingDirectory=None
 path=qqtActivityPendingPath(account)
 assert path.startswith(savedDirectory+'/QQTang/activity-pending-')
 qqtActivitySavePending(request);assert qqtActivityLoadPending(account)['token']==request['token']
 qqtActivityClearPending(request);assert qqtActivityLoadPending(account) is None
finally:
 qqtActivityPendingDirectory=savedDirectory
 if savedLocalAppData is None:del nt.environ['LOCALAPPDATA']
 else:nt.environ['LOCALAPPDATA']=savedLocalAppData
row=QQTSpecialActivities.children.exchange.children.row0
assert row.children.name.style==row.children.cost.style==32768
for button in (QQTSpecialActivities.children.exchange.children.go,QQTSpecialActivities.children.daily.children.claim):
 assert button.framescheme[0][:6]==(0,0,0,0,0,0)
print 'PASS: exact exchange mapping, preserved fragments, bounded automatic same-token retries, account/process recovery, journal failure before send, terminal unlock, row hit forwarding and normal art'
'''
    for name in ('uiMain','uiSelRoom','uiSelSect','uiRoom','uiGame','uiLogin','uiLogo','uiShop'):
        payload=patch.payload_for(ROOT/'scripts/feature-ui'/f'{name}.py').decode('ascii')
        script+='compile(%r,%r,\'exec\')\n'%(payload,name)
    source=(ROOT/'scripts/feature-ui/uiMain.py').read_text(encoding='utf-8')
    data={}
    for node in ast.parse(source).body:
        if isinstance(node,ast.Assign) and isinstance(node.targets[0],ast.Name) and node.targets[0].id in ('qqtPetCodexCards','qqtPetSaleCards'):
            data[node.targets[0].id]=ast.literal_eval(node.value)
    assert len(data['qqtPetCodexCards'])==65
    sale={row[0]:row for row in data['qqtPetSaleCards']}
    assert all(card not in {row[0] for row in data['qqtPetCodexCards']} for card in range(28081,28085))
    assert {card:sale[card][2] for card in range(28081,28085)}=={28081:'B',28082:'A',28083:'S',28084:'A'}
    sale_source=source[source.index('def qqtPetSaleCard('):source.index('qqtPracticePage = 0')]
    assert 'qqtPetCodexCards' not in sale_source
    script+="print 'PASS: all 8 integrated payloads compile; codex and saleable cat-card catalog independent'\n"
    args.output.parent.mkdir(parents=True,exist_ok=True)
    args.output.write_bytes(script.encode('ascii'))
    shell=Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'
    subprocess.run([str(shell),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),
                    '-PythonDll',str(args.client_root/'python23.dll'),'-ScriptFile',str(args.output.resolve())],check=True)
if __name__=='__main__': main()

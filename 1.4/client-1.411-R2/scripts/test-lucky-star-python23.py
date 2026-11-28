"""Original Python 2.3: native shop tab, private response routing and safe draw retry."""
import argparse, importlib.util, json, os, subprocess, tempfile
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
SETUP=r'''
class TStatic: pass
class TLabel: pass
class TButton: pass
class TDlg: pass
class TEdit: pass
class TVScroll: pass
class TScrollBtn: pass
class TSpinDec: pass
class TSpinInc: pass
dt_center=1;dt_vcenter=2
texts={};visible={};enabled={};timers={};images={};sent=[];account=12345;scene='shop';categories=[]
def Win_GetCurScreen():return scene
def GetLocalUin():return account
selected=[]
def Win_SelectSelf(path):selected.append(path)
def Win_SetText(path,text):texts[path]=text
def Win_GetText(path):return texts.get(path,'1')
def Win_ShowWidget(path,value):visible[path]=value
def Win_IsVisible(path):return visible.get(path,1)
def Win_EnableWidget(path,value):enabled[path]=value
def Win_Timer(path,value):timers[path]=value
values=[]
def Win_SetValue(*args):values.append(args)
ranges={};positions={}
def Win_SetRange(path,value):ranges[path]=value
def Win_SetPos(path,value):positions[path]=value
def Win_GetPos(path):return positions.get(path,0)
sourceRects={};drawRects={}
def Win_SetDrawTexRect(path,x,y,w,h):sourceRects[path]=(x,y,w,h)
def Win_SetDrawWinRect(path,x,y,w,h):drawRects[path]=(x,y,w,h)
drawColors={}
def Win_SetDrawColor(path,r,g,b,a):drawColors[path]=(r,g,b,a)
fontWrites=[]
def Win_SetImg(path,value):
 images[path]=value
 if '/font/' in value:fontWrites.append((path,value))
def ui_setCapture(path):visible[path]=1
def qqtSendFeatureCommand(room,command,expected):
 assert expected==account
 sent.append(command)
 return 1
def setItemType(value):categories.append(('type',value))
def setItemSubType(value):categories.append(('sub',value))
def ui_updateWares():pass
class UI_children_shop:
 class children:
  class purplediamondTab:pass
  class fruitMachine:
   class children:
    class startBtn:pass
    class stopBtn:pass
    class tip:pass
  class taskDlg:
   rect=(401,12,400,500);bkimage='object/ui/task/dlg_task.img'
   class children:pass
import sys
itemCFG=type(sys)('itemCFG');itemCFG.itemList={20055:('forge',5,'Cyan'),20056:('forge',6,'Blue'),20057:('forge',7,'Purple'),28083:('petcard',28083,'Cat')};sys.modules['itemCFG']=itemCFG
'''
CHECKS=r'''
# Resolve all current prize icons without an importable itemCFG module.
itemList=itemCFG.itemList
del sys.modules['itemCFG']
for item,kind,number in [(20055,'forge',5),(20056,'forge',6),(20057,'forge',7),(28083,'petcard',28083)]:
 assert qqtLuckyIcon(item).endswith('/%s/%s%d.img'%(kind,kind,number))
clockValue=[100.0]
qqtActivityTime.clock=lambda:clockValue[0]
def entryReceipt(live=1,milliseconds=30000,token=None,who=None):
 if token is None:token=qqtLuckyEntryRequest['token']
 if who is None:who=account
 body='lottery-entry\t%d\t%d'%(live,milliseconds)
 encoded=''.join(['%02x'%ord(c) for c in body])
 qqtReceiveActivities('QQTACT1|%d|%s|1|1|%s'%(who,token,encoded))
assert UI_children_shop.children.qqtLuckyTab.hotrect==(284,7,65,28)
assert UI_children_shop.children.qqtLuckyTab.rect==(0,0,1,1)
assert UI_children_shop.children.qqtLuckyTab.groupstop==5
assert UI_children_shop.children.qqtLuckyTab.visible==0
qqtLuckyShopInit()
assert not visible['UI.shop.qqtLuckyTab'] and sent[-1].endswith(' lottery-entry')
qqtLuckyOpen();assert not qqtActivityOpenFlag
entryReceipt(who=999);assert not visible['UI.shop.qqtLuckyTab']
entryReceipt(0,0);assert not visible['UI.shop.qqtLuckyTab']
clockValue[0]+=15;qqtLuckyEntryTick()
# Arrival through the native private notice queue also works before any page opens.
drainQueue=[1]
def drainEntryQueue():
 if drainQueue:
  drainQueue.pop();entryReceipt()
qqtActivityBuiltins.qqtDrainAdventureNotices=drainEntryQueue
timers['UI.shop.qqtLuckyEntryTimer']=0
qqtLuckyEntryTick()
assert timers['UI.shop.qqtLuckyEntryTimer']==250 and not drainQueue
assert visible['UI.shop.qqtLuckyTab']
assert UI_children_shop.children.purplediamondTab.visible==0
assert UI_children_shop.children.fruitMachine.children.startBtn.__dict__['OnClick'] is qqtLuckyDraw
assert UI_children_shop.children.fruitMachine.tipwidget==''
visible['UI.shop.ware1']=1;visible['UI.shop.attr1']=0
qqtLuckyOpen()
state=qqtActivityAccountState()
assert sent[-1].endswith(' lotteries') and qqtActivityChannel=='lottery'
assert not visible['UI.shop.ware1'] and not visible['UI.shop.qqtSearch']
assert not enabled['UI.shop.fruitMachine.startBtn']
def deliver(token,body,who=None):
 if who is None:who=account
 chunks=[body[i:i+100] for i in range(0,len(body),100)]
 indices=range(len(chunks));indices.reverse()
 for i in indices:
  data=''.join(['%02x'%ord(c) for c in chunks[i]])
  qqtReceiveActivities('QQTACT1|%d|%s|%d|%d|%s'%(who,token,i+1,len(chunks),data))
deliver(state['lastRead'],'activity\tlucky-star-2026\t1\tLucky\tDraw\nactivity\tnext-period\t1\tNext\tDraw\n')
assert qqtActivitySelected=='lucky-star-2026' and sent[-1].endswith(' view lucky-star-2026 ui2')
view='state\tlucky-star-2026\t1\t1792886400\tLucky\tOct24-Nov24\tRules\nwallet\t100000\t0\t0\nlottery\t5000\t50\t200\t199\t0\t1\nprize\tmoney\t5000 coins\t0\t5000\t500\tD\nprize\tcyan-crystal\tCyan x5\t20055\t5\t4000\tC\nprize\tblue-crystal\tBlue x5\t20056\t5\t3500\tB\nprize\tpurple-crystal\tPurple x5\t20057\t5\t1950\tA\nprize\tfrost-moon-cat\tCat x1\t28083\t1\t50\tS\n'
deliver(state['lastRead'],view)
roundView=qqtActivityParse(view+'lottery-round\t3\nprize-state\tpurple-crystal\t1\t1\t0\t8050\nprize-state\tfrost-moon-cat\t0\t0\t50\t8050\n')
assert roundView['lotteryRound']==3
assert roundView['prizeStates']['purple-crystal']==(1,1,0,8050)
assert roundView['prizeStates']['frost-moon-cat']==(0,0,50,8050)
state['views'][qqtActivitySelected]=roundView
qqtLuckyRender()
for i,prize in enumerate(qqtLuckyPrizes(roundView)):
 assert qqtLuckyTextValues[qqtLuckyRoot+'.prize%d.name'%i]==prize[1]
 assert '%' not in qqtLuckyTextValues[qqtLuckyRoot+'.prize%d.name'%i]
assert '\xd2\xd1\xbb\xf1\xb5\xc3' in qqtLuckyTextValues[qqtLuckyRoot+'.prize1.grade']
assert enabled['UI.shop.fruitMachine.startBtn']
assert '199 / 200' in qqtLuckyTextValues[qqtLuckyRoot+'.pity']
assert texts[qqtLuckyRoot+'.price']==''
assert selected[-1]=='UI.shop.qqtLuckyTab'
fontCount=len(fontWrites);qqtLuckyRender();assert len(fontWrites)==fontCount
oldText=qqtLuckyTextValues[qqtLuckyRoot+'.price']
qqtLuckyText(qqtLuckyRoot+'.price','\xff')
assert texts[qqtLuckyRoot+'.price']=='\xff'
qqtLuckyText(qqtLuckyRoot+'.price',oldText)
assert texts[qqtLuckyRoot+'.price']==''
assert qqtLuckyLabels[qqtLuckyRoot+'.price'][:2]==(56,1)
assert not hasattr(QQTLuckyPanel.children.prize0.children,'chance')
assert not hasattr(QQTLuckyPanel.children,'progress')
assert QQTLuckyPanel.children.heading.textsize==12
assert not hasattr(QQTLuckyPanel.children.prize0.children.name,'qqtLayout')
assert hasattr(QQTLuckyPanel.children.period,'qqtLayout')
assert texts['UI.shop.sugarMoney']=='100000'
assert images[qqtLuckyRoot+'.prize0.icon'].endswith('petcard28083.img')
assert images[qqtLuckyRoot+'.prize4.icon']=='object/ui/lucky/coin.img'
# The visible prize list changes only when this server declares the ten-draw rule.
termTitle='Timed\xa3\xa830\xcc\xec\xa3\xa9'
term180='Timed\xa3\xa8180\xcc\xec\xa3\xa9'
termNote='30\xcc\xec\xcd\xe2\xb9\xdb\xca\xae\xc1\xac\xce\xaa180\xcc\xec'
termView=dict(roundView)
termView['prizes']=[('timed',termTitle,32014,1,10000,'A')]
termView['actions']=[('draw','Draw',0,5000,0,0,0,0,1,termNote)]
state['views'][qqtActivitySelected]=termView
qqtLuckyMode(1)
assert qqtLuckyTextValues[qqtLuckyRoot+'.prize0.name']==termTitle
qqtLuckyMode(10)
assert qqtLuckyTextValues[qqtLuckyRoot+'.prize0.name']==term180
assert qqtLuckyPrizeName(('pet','Pet permanent',28086,1,1,'S'),termView)=='Pet permanent'
assert qqtLuckyPrizeName(('custom','Custom\xa3\xa860\xcc\xec\xa3\xa9',32014,1,1,'A'),termView)=='Custom\xa3\xa860\xcc\xec\xa3\xa9'
termView['actions']=[]
qqtLuckyRender()
assert qqtLuckyTextValues[qqtLuckyRoot+'.prize0.name']==termTitle
state['views'][qqtActivitySelected]=roundView
qqtLuckyMode(1)
print 'PASS: visible paid single/ten terms 30/180, permanent/custom terms, old server compatibility'
# Read all protocol pages on open; scroll/render stay entirely local after that.
assert QQTLuckyPanel.children.heading.drawcolor==qqtActivityTitleColor
assert QQTLuckyPanel.children.refresh.bkimage==QQTLuckyPanel.children.retry.bkimage=='object/ui/task/qqt_white43.img'
assert hasattr(QQTLuckyRulesDialog.children,'refresh')
assert QQTLuckyPanel.children.prize0.children.icon.rect==(7,6,44,44)
assert drawRects[qqtLuckyRoot+'.prize0.icon']==(2,2,40,40)
QQTLuckyPanel.children.activityRules.__dict__['OnClick'](None)
root=qqtLuckyRoot+'.ruleDialog'
assert qqtLuckyRules.root==root and visible[root]
assert sent[-1].endswith(' view lucky-star-2026')
deliver(qqtLuckyRules.request['token'],view)
assert sent[-1].endswith(' rules lucky-star-2026 0 1 notice-v1')
request=qqtLuckyRules.request
def rulePage(offset,total=20,revision='1'):
 offset=max(0,min(offset,max(0,total-9)))
 result='rule-page\tlucky-star-2026\t%s\t%d\t%d\nrule-title\tChristmas notice\n'%(revision,offset,total)
 for i in range(offset,min(offset+9,total)):
  title='Rule%d'%i
  if i==0:title='Current GM rules'
  result+='rule\t%d\t%s\n'%(i==0,title)
  if i in (1,19):result+='rule-emphasis\t%d\n'%(i-offset)
 return result
page=rulePage(0)
deliver(request['token'],page,who=999)
assert qqtLuckyRules.request is request
deliver(request['token'],page)
nextRequest=qqtLuckyRules.request;assert nextRequest['offset']==9
assert not visible[root+'.scroll'] and not qqtLuckyRules.data
count=len(sent)
qqtLuckyRulesOpen()
for i in range(30):
 positions[root+'.scroll']=i;qqtLuckyRulesScroll();qqtLuckyRender()
assert len(sent)==count and qqtLuckyRules.request is nextRequest
deliver(request['token'],page);assert qqtLuckyRules.request is nextRequest
deliver(nextRequest['token'],rulePage(9))
finalRequest=qqtLuckyRules.request;assert finalRequest['offset']==11
deliver(finalRequest['token'],rulePage(11))
assert not qqtLuckyRules.request and len(qqtLuckyRules.data['rules'])==20
assert texts[root+'.line0']=='Current GM rules' and visible[root+'.scroll']
assert texts[root+'.title']=='Christmas notice'
assert drawColors[root+'.line1']==qqtActivityWarningColor
assert ranges[root+'.scroll']==11
# Retail may synchronously fire OnPosChange from its range/position setters.
originalRuleSetRange=Win_SetRange;originalRuleSetPos=Win_SetPos
ruleScrollWrites=[]
def Win_SetRange(path,value):
 originalRuleSetRange(path,value)
 if path==root+'.scroll':
  ruleScrollWrites.append(('range',value));qqtLuckyRulesScroll()
def Win_SetPos(path,value):
 originalRuleSetPos(path,value)
 if path==root+'.scroll':
  ruleScrollWrites.append(('pos',value));qqtLuckyRulesScroll()
count=len(sent)
for i in range(100):
 offset=i%12;positions[root+'.scroll']=offset
 QQTLuckyRulesDialog.children.scroll.__dict__['OnPosChange']()
 qqtLuckyTick(qqtLuckyRoot+'.timer')
 assert qqtLuckyRules.offset==offset and positions[root+'.scroll']==offset
assert len(sent)==count and texts[root+'.line0']=='Rule3'
assert not ruleScrollWrites
positions[root+'.scroll']=11;qqtLuckyRulesScroll()
assert drawColors[root+'.line8']==qqtActivityWarningColor
# An unrelated activity view response must not trigger a rule reload.
qqtActivityRead(qqtActivitySelected);count=len(sent)
deliver(state['lastRead'],view)
assert len(sent)==count and not qqtLuckyRules.request
qqtActivityRead(qqtActivitySelected);count=len(sent)
deliver(state['lastRead'],view.replace('state\tlucky-star-2026\t1\t','state\tlucky-star-2026\t2\t'))
assert len(sent)==count and not qqtLuckyRules.request and qqtLuckyRules.data and qqtLuckyRules.revision=='1'
# A refreshed GM revision causes a new rule read; old rule data is not reused.
QQTLuckyRulesDialog.children.refresh.__dict__['OnClick'](None)
updated=view.replace('state\tlucky-star-2026\t1\t','state\tlucky-star-2026\t2\t')
deliver(qqtLuckyRules.request['token'],updated)
assert qqtLuckyRules.request['revision']=='2'
request=qqtLuckyRules.request;deliver(request['token'],rulePage(0,3,'2'))
assert len(qqtLuckyRules.data['rules'])==3 and not visible[root+'.scroll']
QQTLuckyRulesDialog.children.refresh.__dict__['OnClick'](None)
deliver(qqtLuckyRules.request['token'],updated)
request=qqtLuckyRules.request;request['deadline']=0;count=len(sent)
qqtLuckyRender();assert texts[root+'.line0'] and not visible[root+'.scroll']
for i in range(20):qqtLuckyTick(qqtLuckyRoot+'.timer')
assert len(sent)==count
QQTLuckyRulesDialog.children.confirm.__dict__['OnClick'](None)
assert not visible[root] and not qqtLuckyRules.opened and not qqtLuckyRules.request
deliver(request['token'],page);assert not visible[root]
# An incomplete page ends this read; scroll/timer never retries it automatically.
qqtLuckyRulesOpen();deliver(qqtLuckyRules.request['token'],updated);request=qqtLuckyRules.request
deliver(request['token'],'rule-page\tlucky-star-2026\t2\t0\t20\nrule\t0\tIncomplete\n')
assert not qqtLuckyRules.request and not qqtLuckyRules.draft and not qqtLuckyRules.data
count=len(sent)
for i in range(20):qqtLuckyRulesScroll();qqtLuckyTick(qqtLuckyRoot+'.timer')
assert len(sent)==count
qqtLuckyRulesClose()
# Short documents and a one-line final overlap must complete without gaps.
for total in (0,1,9,10,19):
 qqtLuckyRulesOpen();reads=0
 while qqtLuckyRules.request:
  reads+=1;assert reads<5
  request=qqtLuckyRules.request
  if request['kind']=='view':deliver(request['token'],updated)
  else:deliver(request['token'],rulePage(request['offset'],total,'2'))
 assert len(qqtLuckyRules.data['rules'])==total
 count=len(sent)
 positions[root+'.scroll']=100;qqtLuckyRulesScroll();qqtLuckyRender()
 assert len(sent)==count and qqtLuckyRules.offset==max(0,total-9)
 qqtLuckyRulesClose()
Win_SetRange=originalRuleSetRange;Win_SetPos=originalRuleSetPos
# Restore this fixture's original revision before the independent draw tests.
state['views'][qqtActivitySelected]=qqtActivityParse(view);state['message']=''
qqtLuckyRender()
assert not enabled[qqtLuckyRoot+'.retry']
print 'PASS: no prize odds, complete rule snapshot, overlap paging, 100 local scrolls/ticks without requests, explicit refresh, revision/account/timeout/close isolation'
qqtLuckyDraw();pending=state['pending'];oldcount=len(sent)
assert sent[-1].endswith(' act lucky-star-2026 draw 1 1 ui2')
qqtLuckyDraw();buyFruitMachine();assert len(sent)==oldcount and state['pending'] is pending
assert not enabled['UI.shop.fruitMachine.startBtn']
qqtLuckyTick(qqtLuckyRoot+'.timer')
assert visible['UI.shop.fruitMachine.light']
pending['deadline']=0;qqtActivityRetry();assert sent[-1]==pending['command']
win=view.replace('100000','95000').replace('200\t199\t0','200\t200\t1')
deliver(pending['token'],win+'result\t1\tWon\t28083\t1\ndraw-result\tfrost-moon-cat\t1\n')
assert state['pending'] is None and state['views']['lucky-star-2026']['lottery'][4]==1
assert state['drawResults']['lucky-star-2026']==('frost-moon-cat',1)
# A fast authoritative receipt must not skip the original visual sequence.
assert qqtLuckyBusy() and visible['UI.shop.fruitMachine.light']
assert not enabled['UI.shop.fruitMachine.startBtn']
before=len(sent);qqtLuckyDraw();buyFruitMachine();assert len(sent)==before
def finishAnimation():
 phases=[]
 for i in range(180):
  if not qqtLuckyBusy():break
  phases.append(qqtLuckyAnimation['phase'])
  clockValue[0]+=0.05
  qqtLuckyTick(qqtLuckyRoot+'.timer')
 assert not qqtLuckyBusy() and qqtLuckyAnimation['phase']=='done',qqtLuckyAnimation
 assert 'brake' in phases
 return phases
finishAnimation()
assert images['UI.shop.fruitMachine.item2'].endswith('petcard28083.img')
assert visible['UI.shop.fruitMachine.frame'] and not visible['UI.shop.fruitMachine.light']
assert not visible['UI.shop.fruitMachine.mascot'] and not visible['UI.shop.fruitMachine.tip']
assert qqtLuckyBatchOpenFlag and visible[qqtLuckyRoot+'.tenResult.singleIcon']
assert texts[qqtLuckyRoot+'.tenResult.singleName']=='Cat'
assert texts[qqtLuckyRoot+'.tenResult.singleCount']==chr(0xa1)+chr(0xc1)+'1'
assert visible['UI.shop.fruitMachine.stopBtn'] and not enabled['UI.shop.fruitMachine.stopBtn']
assert not visible['UI.shop.fruitMachine.startBtn']
assert QQTLuckyTenResult.bkimage=='object/ui/shop/dlg_luckResult.img'
assert QQTLuckyTenResult.rect==(218,56,363,338)
assert QQTLuckyTenResult.children.confirm.bkimage=='object/ui/common/btn_close.img'
assert ('UI.shop.fruitMachine.light',0.15,49) in values
assert texts['UI.shop.sugarMoney']=='95000'
# Old responses cannot roll back money/pity or change the displayed win.
deliver(pending['token'],view)
assert texts['UI.shop.sugarMoney']=='95000'
qqtLuckyBatchClose()
assert visible['UI.shop.fruitMachine.mascot'] and enabled['UI.shop.fruitMachine.startBtn']
assert not visible['UI.shop.fruitMachine.stopBtn']
# The real widget callback submits one free draw even in ten-draw mode, at zero balance.
freeButton=qqtLuckyRoot+'.dailyFree';freeStatus=qqtLuckyRoot+'.dailyFreeStatus'
assert QQTLuckyPanel.children.dailyFree.rect==(265,274,145,25)
assert QQTLuckyPanel.children.dailyFree.bkimage=='object/ui/task/qqt_white145.img'
assert not enabled[freeButton]
freeView=win.replace('95000','0')
qqtActivityRead(qqtActivitySelected)
deliver(state['lastRead'],freeView+'lottery-free\t0\t60000\n')
qqtLuckyMode(10)
assert enabled[freeButton] and not enabled['UI.shop.fruitMachine.startBtn']
oldMessage=state['message']
state['message']='\xb2\xd9\xd7\xf7\xb3\xc9\xb9\xa6'
beforeLowBalance=len(sent)
qqtLuckyRender()
assert texts[qqtLuckyRoot+'.status'].startswith('\xcc\xc7\xb1\xd2\xb2\xbb\xd7\xe3')
qqtLuckyDraw();assert len(sent)==beforeLowBalance
# A finished ten-draw status must not hide the newly confirmed zero balance.
state['message']='\xca\xae\xc1\xac\xb3\xe9\xcd\xea\xb3\xc9'
qqtLuckyRender()
assert texts[qqtLuckyRoot+'.status'].startswith('\xcc\xc7\xb1\xd2\xb2\xbb\xd7\xe3')
qqtLuckyDraw();assert len(sent)==beforeLowBalance
# A recovery error remains visible rather than being hidden by low balance.
state['recoveryError']='recovery unavailable'
state['message']='Pending recovery must remain visible'
qqtLuckyRender();assert texts[qqtLuckyRoot+'.status']=='Pending recovery must remain visible'
state.pop('recoveryError',None);state['message']=oldMessage
qqtLuckyRender()
assert texts[freeStatus].endswith(' 1 \xb4\xce')
clickFree=QQTLuckyPanel.children.dailyFree.__dict__['OnClick']
clickFree(None);freePending=state['pending'];count=len(sent)
assert sent[-1].endswith(' act lucky-star-2026 free-draw 1 1 ui2')
assert qqtActivityLoadPending(account)['command']==freePending['command']
clickFree(None);assert len(sent)==count and not enabled[freeButton] and qqtLuckyBusy()
deliver(freePending['token'],freeView+'lottery-free\t1\t60000\nresult\t1\tWon\t20055\t5\ndraw-result\tcyan-crystal\t0\n')
assert state['pending'] is None and not enabled[freeButton] and texts['UI.shop.sugarMoney']=='0'
assert state['drawBatches'][qqtActivitySelected]['cost']==0
assert texts[freeButton].startswith('\xbd\xf1\xc8\xd5')
finishAnimation();qqtLuckyBatchClose()
clickFree(None);assert len(sent)==count and not enabled[freeButton]
previousClock=clockValue[0]
clockValue[0]=state['views'][qqtActivitySelected]['dailyFree'][1]+0.001
qqtLuckyTick(qqtLuckyRoot+'.timer');qqtLuckyTick(qqtLuckyRoot+'.timer')
assert len(sent)==count+1 and sent[-1].endswith(' view lucky-star-2026 ui2') and not enabled[freeButton]
clockValue[0]=previousClock
deliver(state['lastRead'],freeView+'lottery-free\t0\t86400000\n')
assert enabled[freeButton] and not enabled['UI.shop.fruitMachine.startBtn']
qqtActivityRead(qqtActivitySelected);deliver(state['lastRead'],win)
qqtLuckyMode(1)
print 'PASS: free draw at zero balance, native button disabled after award, journal recovery, midnight refresh, paid mode independent'
qqtLuckyDraw();pending=state['pending']
money=win.replace('200\t200\t1','200\t201\t1')
deliver(pending['token'],money+'result\t1\tWon\t0\t5000\ndraw-result\tmoney\t0\n')
assert qqtLuckyBusy()
before=len(sent);qqtLuckyStop();qqtLuckyStop();assert len(sent)==before
assert not visible['UI.shop.fruitMachine.mascot'] and not enabled['UI.shop.fruitMachine.stopBtn']
assert not qqtLuckyBatchOpenFlag
finishAnimation()
assert images['UI.shop.fruitMachine.item2']=='object/ui/lucky/coin.img'
assert texts[qqtLuckyRoot+'.tenResult.singleName']==qqtActivityMaterialName(0)
assert texts[qqtLuckyRoot+'.tenResult.singleCount'].endswith('5000')
qqtLuckyBatchClose()
# Delayed results and the stop button never guess a prize or send another draw.
qqtLuckyDraw();pending=state['pending'];drawToken=pending['token'];before=len(sent)
clockValue[0]+=5;qqtLuckyTick(qqtLuckyRoot+'.timer')
assert qqtLuckyBusy() and qqtLuckyAnimation['outcome'] is None
assert not qqtLuckyBatchOpenFlag and not enabled['UI.shop.fruitMachine.stopBtn']
assert not visible['UI.shop.fruitMachine.mascot']
qqtLuckyStop();qqtLuckyStop();assert len(sent)==before and state['pending']['token']==drawToken
deliver(drawToken,money+'result\t1\tWon\t20055\t5\ndraw-result\tcyan-crystal\t0\n')
finishAnimation()
assert images['UI.shop.fruitMachine.item2'].endswith('/forge/forge5.img')
qqtLuckyBatchClose()
# Every configured grade must stop at its own server-confirmed centre slot.
for prize,item,stem in [('blue-crystal',20056,'forge6.img'),('purple-crystal',20057,'forge7.img')]:
 qqtLuckyDraw();pending=state['pending'];before=len(sent)
 deliver(pending['token'],money+'result\t1\tWon\t%d\t5\ndraw-result\t%s\t0\n'%(item,prize))
 finishAnimation();assert images['UI.shop.fruitMachine.item2'].endswith(stem)
 assert len(sent)==before
 qqtLuckyBatchClose()
# Ten draw is one immutable request; selection, price and modal follow receipts.
qqtLuckyEntryUntil=clockValue[0]+90
state['views'][qqtActivitySelected]=qqtActivityParse(view)
qqtLuckyMode(10)
assert images[qqtLuckyRoot+'.ten'].endswith('mode_selected.img')
assert images[qqtLuckyRoot+'.single'].endswith('mode_normal.img')
assert '50000' in qqtLuckyTextValues[qqtLuckyRoot+'.price']
state['views'][qqtActivitySelected]['wallet'][0]=49999
qqtLuckyRender();assert not enabled['UI.shop.fruitMachine.startBtn']
before=len(sent);qqtLuckyDraw();assert len(sent)==before
state['views'][qqtActivitySelected]['wallet'][0]=100000
qqtLuckyDraw();pending=state['pending'];before=len(sent)
assert pending['command'].endswith(' draw 10 1 ui2')
qqtLuckyMode(1);qqtLuckyDraw();assert qqtLuckyDrawCount==10 and len(sent)==before
pending['deadline']=0;qqtActivityRetry();assert sent[-1]==pending['command']
batch=win.replace('95000','50000').replace('200\t200\t1','200\t209\t1')
batch+='result\t1\tTen rewards\t0\t0\ndraw-result\tfrost-moon-cat\t0\ndraw-batch\t10\t50000\n'
for i in range(10):
 if i==2:batch+='draw-item\t2\tmoney\t5000 coins\t0\t3000\t0\n'
 else:batch+='draw-item\t%d\tfrost-moon-cat\tCat x1\t28083\t1\t0\n'%i
# Partial/duplicate/mismatched receipts never release the mutation lock.
try:qqtActivityParse(batch[:batch.rfind('draw-item')]);assert False
except ValueError:pass
try:qqtActivityParse(batch+'draw-item\t9\tfrost-moon-cat\tCat\t28083\t1\t0\n');assert False
except ValueError:pass
deliver(pending['token'],batch)
assert state['pending'] is None and not qqtLuckyBatchOpenFlag
finishAnimation()
assert qqtLuckyBatchOpenFlag and visible[qqtLuckyRoot+'.tenResult']
assert '50000' in texts[qqtLuckyRoot+'.tenResult.footer']
assert len(state['drawBatches'][qqtActivitySelected]['items'])==10
for i in range(10):
 assert visible[qqtLuckyRoot+'.tenResult.icon%d'%i]
 if i==2:
  assert images[qqtLuckyRoot+'.tenResult.icon2']=='object/ui/lucky/coin.img'
  assert texts[qqtLuckyRoot+'.tenResult.name2']==qqtActivityMaterialName(0)
  assert texts[qqtLuckyRoot+'.tenResult.count2'].endswith('3000')
 else:assert images[qqtLuckyRoot+'.tenResult.icon%d'%i].endswith('petcard28083.img')
assert not visible[qqtLuckyRoot+'.tenResult.singleIcon']
assert not visible['UI.shop.fruitMachine.mascot']
before=len(sent);qqtLuckyDraw();assert len(sent)==before
QQTLuckyTenResult.children.confirm.__dict__['OnClick'](None)
qqtLuckyRender();assert not qqtLuckyBatchOpenFlag
qqtLuckyMode(1);assert images[qqtLuckyRoot+'.single'].endswith('mode_selected.img')
assert images[qqtLuckyRoot+'.ten'].endswith('mode_normal.img')
assert not state['pending']
# Closing the page while waiting preserves the ten-draw request and its result.
qqtLuckyMode(10);qqtLuckyDraw();pending=state['pending'];qqtActivityClose()
qqtLuckyOpen();assert qqtLuckyDrawCount==10 and state['pending'] is pending
qqtActivitySelected='lucky-star-2026'
deliver(pending['token'],batch)
if qqtLuckyBusy():finishAnimation()
assert qqtLuckyBatchOpenFlag
qqtLuckyBatchClose();qqtLuckyMode(1)
print 'PASS: ten-draw price/selection, upfront funds, immutable retry, receipt completeness, one animation and ten-result modal'

# Closing/cancelling visuals retains pending receipt accounting and resets UI.
qqtLuckyDraw();pending=state['pending'];qqtActivityClose()
assert not qqtLuckyBusy() and qqtLuckyAnimation is None
deliver(pending['token'],money+'result\t1\tWon\t0\t5000\ndraw-result\tmoney\t0\n')
assert state['pending'] is None
qqtLuckyEntryUntil=clockValue[0]+30
qqtLuckyOpen()
deliver(state['lastRead'],'activity\tlucky-star-2026\t1\tLucky\tDraw\nactivity\tnext-period\t1\tNext\tDraw\n')
deliver(state['lastRead'],money)
assert qqtLuckyBatchOpenFlag
qqtLuckyBatchClose()
# A failed new draw cannot replay a previous successful prize animation.
qqtLuckyDraw();pending=state['pending']
deliver(pending['token'],money+'result\t0\tRejected\t0\t0\n')
assert not qqtLuckyBusy() and qqtLuckyAnimation['phase']=='failed'
assert not visible['UI.shop.fruitMachine.frame']
qqtLuckyResetAnimation()
# Current configured grades are used, not a client-side fixed tier for pets.
state['views']['lucky-star-2026']=qqtActivityParse(money.replace('50\tS','50\tD').replace('500\tD','500\tS'))
qqtLuckyRender();assert images[qqtLuckyRoot+'.prize0.icon']=='object/ui/lucky/coin.img'
# Paging must remain local and survive periodic rendering; boundary buttons disable.
oldView=state['views'][qqtActivitySelected]
oldPrizes=oldView['prizes'][:]
for count in (6,11,13):
 oldView['prizes']=[['p%d'%i,'Prize%d'%i,0,5000,100,'D'] for i in range(count)]
 qqtLuckyPrizePage=0;qqtLuckyRender()
 assert not enabled[qqtLuckyRoot+'.previous'] and enabled[qqtLuckyRoot+'.next']
 for pageIndex in range(1,(count+4)//5):
  QQTLuckyPanel.children.next.__dict__['OnClick'](None)
  qqtLuckyRender()
  assert qqtLuckyPrizePage==pageIndex
  assert texts[qqtLuckyRoot+'.prize0.name']=='Prize%d'%(pageIndex*5)
 assert not enabled[qqtLuckyRoot+'.next']
 QQTLuckyPanel.children.previous.__dict__['OnClick'](None)
 assert qqtLuckyPrizePage==(count+4)//5-2
oldView['prizes']=oldPrizes;qqtLuckyRender()
assert qqtLuckyPrizePage==0 and not visible[qqtLuckyRoot+'.next']
assert not hasattr(QQTLuckyPanel.children,'odds')
assert QQTLuckyPanel.children.next.hotrect==(0,0,18,18)
assert not hasattr(QQTLuckyPanel.children.next,'children')
# Every swap resets both native rectangles, with non-square/trimmed art centred.
qqtActivityIconRects['wide']=(6,16,46,23)
qqtActivityDrawIcon('probe','wide',26,26)
assert sourceRects['probe']==(6,16,46,23) and drawRects['probe']==(0,6,26,13)
qqtActivityIconRects['tall']=(2,-3,20,40)
qqtActivityDrawIcon('probe','tall',50,50)
assert sourceRects['probe']==(2,-3,20,40) and drawRects['probe']==(12,0,25,50)
assert sourceRects['UI.shop.fruitMachine.item1'] and drawRects['UI.shop.fruitMachine.item1']
print 'PASS: 6/11/13 prize callback paging, refresh persistence, boundary states, removed odds, wide/tall source-destination fitting'
# New periods read their own state; stale read tokens and other accounts are ignored.
qqtLuckyPeriodTurn();assert qqtActivitySelected=='next-period'
token=state['lastRead'];account=22222;qqtLuckyTick(qqtLuckyRoot+'.timer')
assert sent[-1].endswith(' lotteries') and qqtActivitySelected==''
deliver(token,view,who=12345);assert not qqtActivityAccountState()['views']
account=12345;qqtLuckyTick(qqtLuckyRoot+'.timer')
# Ordinary category clicks restore prior visibility and stop the lottery timer.
setItemType(2)
assert not qqtActivityOpenFlag and not visible[qqtLuckyRoot]
assert visible['UI.shop.ware1'] and not visible['UI.shop.attr1']
assert selected[-1]=='UI.shop.functionTab'
assert timers[qqtLuckyRoot+'.timer']==0 and categories[-1]==('type',2)
scene='shop';qqtActivityOpen()
assert qqtActivityChannel=='special' and sent[-1].endswith(' list')
scene='shop';qqtLuckyOpen();state=qqtActivityAccountState()
deliver(state['lastRead'],'result\t1\tClosed\t0\t0\n')
assert not enabled['UI.shop.fruitMachine.startBtn']
scene='room';qqtLuckyTick(qqtLuckyRoot+'.timer');assert not qqtActivityOpenFlag and timers[qqtLuckyRoot+'.timer']==0
qqtLuckyEntryTick();assert not visible['UI.shop.qqtLuckyTab'] and timers['UI.shop.qqtLuckyEntryTimer']==0
# Server-time visibility expires even while the page is open or the network fails.
scene='shop';qqtLuckyShopInit();oldEntry=qqtLuckyEntryRequest['token'];entryReceipt(1,1000)
qqtLuckyOpen();assert qqtActivityOpenFlag
clockValue[0]+=1;qqtLuckyEntryTick()
assert not visible['UI.shop.qqtLuckyTab'] and not qqtActivityOpenFlag
entryReceipt(1,30000,token=oldEntry);assert not visible['UI.shop.qqtLuckyTab']
clockValue[0]+=15;qqtLuckyEntryTick();oldEntry=qqtLuckyEntryRequest['token']
account=22222;qqtLuckyEntryTick();entryReceipt(token=oldEntry,who=12345)
assert not visible['UI.shop.qqtLuckyTab']
entryReceipt();assert visible['UI.shop.qqtLuckyTab']
qqtLuckyShopDenit();assert not visible['UI.shop.qqtLuckyTab'] and timers['UI.shop.qqtLuckyEntryTimer']==0
print 'PASS: hidden before server reply, scheduled opening/expiry, no offline stale entry, account-bound receipt, shop lifecycle'
print 'PASS: immediate/delayed receipt, independent spin/brake/reveal, five prize landings, stop without redraw, failed receipt and close isolation'
print 'PASS: original shop tab, SABCD grade edits, currency art, server balance/pity, duplicate click/same-token retry, account and period isolation, normal shop restoration, closed activity, screen teardown'
'''
def main():
 p=argparse.ArgumentParser();p.add_argument('--client-root',type=Path,required=True);p.add_argument('--output',type=Path,required=True);a=p.parse_args()
 a.output.parent.mkdir(parents=True,exist_ok=True)
 journal=tempfile.mkdtemp(prefix='lucky-pending-',dir=a.output.parent)
 spec=importlib.util.spec_from_file_location('patch',ROOT/'scripts/patch-python23-feature-ui.py');patch=importlib.util.module_from_spec(spec);spec.loader.exec_module(patch)
 charset=json.loads((ROOT/'assets/lucky-ui/charset.json').read_text(encoding='utf-8'))
 script='qqtActivityPendingDirectory=u%s\n'%ascii(journal)+SETUP+'\nqqtLuckyCharset={'+','.join(repr(c.encode('gbk'))[1:]+':1' for c in charset)+'}\n'
 for name in ('native_icon_fragment.py', 'special_activities_fragment.py','lucky_text_fragment.py','lucky_star_fragment.py'):
  script+='\nexec %r\n'%patch.ascii_gbk_source((ROOT/'scripts/feature-ui'/name).read_text(encoding='utf-8'))
 script+=CHECKS;a.output.parent.mkdir(parents=True,exist_ok=True);a.output.write_bytes(script.encode('ascii'))
 subprocess.run([str(Path(os.environ['WINDIR'])/'SysWOW64/WindowsPowerShell/v1.0/powershell.exe'),'-NoProfile','-ExecutionPolicy','Bypass','-File',str(ROOT/'scripts/run-python23.ps1'),'-PythonDll',str(a.client_root/'python23.dll'),'-ScriptFile',str(a.output)],check=True)
if __name__=='__main__':main()

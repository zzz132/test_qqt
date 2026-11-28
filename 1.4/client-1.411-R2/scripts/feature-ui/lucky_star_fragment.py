# coding: utf-8
# QQT_LUCKY_STAR_V1. Original shop machine; server-authoritative activity receipts.
qqtLuckyRoot = 'UI.shop.qqtLucky'
qqtLuckyPrizePage = 0
qqtLuckyDrawCount = 1
qqtLuckyBatchOpenFlag = 0
qqtLuckyBatchShown = None
qqtLuckySavedVisibility = {}
qqtLuckySavedCategory = 'functionTab'
qqtLuckyEntryAccount = 0
qqtLuckyEntryRequest = None
qqtLuckyEntryUntil = 0
qqtLuckyEntryNext = 0
qqtLuckyProductPaths = ['subTab%d' % i for i in range(1,6)] + ['ware%d' % i for i in range(1,13)] + ['attr%d' % i for i in range(1,13)] + ['left','right','warePage','qqtSearch','AD','fruitTip']

# Independent 欢乐星 rules controller. No business state is stored in
# qqtActivityAccounts or selected through the other page's active channel.
class QQTLuckyRulesController:
    def __init__(self):
        self.root='UI.shop.qqtLucky.ruleDialog';self.opened=False;self.generation=0
        self.account=0;self.activity='';self.revision='';self.title='欢乐星'
        self.request=None;self.draft=None;self.data=None;self.message=''
        self.offset=0;self.scrollRange=None;self.updating=False

    def open(self):
        if not qqtActivityOpenFlag or qqtActivityChannel!='lottery' or not qqtActivitySelected:return
        account=long(GetLocalUin())
        if account<1 or account>long('4294967295'):return
        if self.opened and self.account==account and self.activity==qqtActivitySelected:
            ui_setCapture(self.root);return
        self.close(False)
        self.account=account;self.activity=qqtActivitySelected;self.opened=True
        Win_ShowWidget(self.root,1);ui_setCapture(self.root)
        self.refresh()

    def close(self,capture=True):
        wasOpen=self.opened
        qqtRulesCancel(self);self.generation+=1;self.opened=False
        self.account=0;self.activity='';self.revision='';self.title='欢乐星'
        self.draft=None;self.data=None;self.message='';self.offset=0;self.scrollRange=None
        Win_ShowWidget(self.root,0)
        if capture and wasOpen and qqtActivityOpenFlag and qqtActivityChannel=='lottery' and Win_GetCurScreen()=='shop':
            ui_setCapture('UI.shop')

    def refresh(self):
        if not self.opened:return
        if long(GetLocalUin())!=self.account or Win_GetCurScreen()!='shop':
            self.close(False);return
        qqtRulesCancel(self);self.generation+=1
        self.draft=None;self.data=None;self.revision='';self.offset=0;self.scrollRange=None
        self.message='正在刷新活动配置…'
        qqtRulesSend(self,'view');self.render()

    def read(self,offset):
        self.message='正在读取当前活动规则…'
        qqtRulesSend(self,'rules',offset);self.render()

    def receive(self,parsed,request):
        if not self.opened or self.account!=request['account'] or self.generation!=request['generation'] or self.activity!=request['activity']:return
        if parsed['result']:
            self.fail(parsed['result'][1]);return
        if request['kind']=='view':
            record=parsed.get('state')
            if not record or record[0]!=self.activity:raise ValueError('rule configuration')
            self.revision=record[1];self.title=record[3]
            self.draft={'rules':[],'rule-emphasis':[]}
            self.read(0);return
        if request['revision']!=self.revision:raise ValueError('rule revision')
        self.draft,nextOffset=qqtRulesAppendPage(self.draft,parsed,request)
        if nextOffset is not None:
            self.read(nextOffset);return
        self.data=self.draft;self.draft=None;self.message=''
        self.render()

    def fail(self,message):
        qqtRulesCancel(self);self.draft=None;self.data=None;self.message=message
        self.render()

    def scroll(self):
        if not self.opened or self.updating or self.request or self.data is None:return
        self.offset=max(0,int(Win_GetPos(self.root+'.scroll')))
        self.render()

    def tick(self):
        if not self.opened:return
        if long(GetLocalUin())!=self.account or Win_GetCurScreen()!='shop':
            self.close(False);return
        if self.request and qqtActivityTime.time()>=self.request['deadline']:
            self.fail('读取未完成，请点击刷新重试。');return
        self.render()

    def render(self):
        if not self.opened:return
        if long(GetLocalUin())!=self.account:
            self.close(False);return
        data=self.data or {};lines=data.get('rules',[])
        self.offset=max(0,min(self.offset,max(0,len(lines)-9)))
        title=data.get('rule-title',qqtActivityShort(self.title,30)+' · 规则')
        Win_SetText(self.root+'.title',title)
        for i in range(9):
            index=self.offset+i;caption='';color=qqtActivityMutedColor
            if index<len(lines):
                heading,caption=lines[index]
                if heading:color=qqtActivityTitleColor
                if index in data.get('rule-emphasis',[]):color=qqtActivityWarningColor
            if self.message:
                caption=''
                if i==0:caption=qqtActivityShort(self.message,42)
            Win_SetText(self.root+'.line'+str(i),caption)
            Win_SetDrawColor(self.root+'.line'+str(i),*color)
        self.updating=True
        try:
            limit=max(1,len(lines)-9)
            if self.scrollRange!=limit:
                Win_SetRange(self.root+'.scroll',limit);self.scrollRange=limit
            if Win_GetPos(self.root+'.scroll')!=self.offset:Win_SetPos(self.root+'.scroll',self.offset)
        finally:self.updating=False
        scroll=bool(len(lines)>9 and not self.message)
        Win_EnableWidget(self.root+'.scroll',scroll)
        Win_ShowWidget(self.root+'.scroll',scroll);Win_ShowWidget(self.root+'.hint',scroll)

qqtLuckyRules=QQTLuckyRulesController()
def qqtLuckyRulesOpen():qqtLuckyRules.open()
def qqtLuckyRulesClose(this=None):qqtLuckyRules.close()
def qqtLuckyRulesScroll():qqtLuckyRules.scroll()
def qqtLuckyRulesRefresh():qqtLuckyRules.refresh()
def qqtLuckyRulesRender():qqtLuckyRules.tick()

def qqtLuckyEntryVisible():
    # Windows Python 2.3 clock is monotonic; the PC date cannot open an activity.
    return qqtLuckyEntryAccount == long(GetLocalUin()) and qqtActivityTime.clock() < qqtLuckyEntryUntil

def qqtLuckyEntryTick(this=None):
    global qqtLuckyEntryAccount, qqtLuckyEntryRequest, qqtLuckyEntryUntil, qqtLuckyEntryNext
    if Win_GetCurScreen() != 'shop':
        qqtLuckyEntryStop()
        return
    Win_Timer('UI.shop.qqtLuckyEntryTimer',250)
    account=long(GetLocalUin())
    if account != qqtLuckyEntryAccount:
        qqtLuckyEntryAccount=account
        qqtLuckyEntryUntil,qqtLuckyEntryNext=0,0
        qqtLuckyEntryRequest=None
    drain=getattr(qqtActivityBuiltins,'qqtDrainAdventureNotices',None)
    if drain:drain()
    now=qqtActivityTime.clock()
    live=qqtLuckyEntryVisible()
    Win_ShowWidget('UI.shop.qqtLuckyTab',live)
    if not live and qqtActivityOpenFlag and qqtActivityChannel=='lottery':qqtActivityClose()
    if account<1 or account>long('4294967295') or now<qqtLuckyEntryNext:return
    if qqtLuckyEntryRequest and now<qqtLuckyEntryRequest['sent']+12:return
    if qqtActivityAccountState() is None:return
    token=qqtActivityToken()
    qqtLuckyEntryRequest={'account':account,'token':token,'sent':now}
    qqtLuckyEntryNext=now+15
    qqtSendFeatureCommand(0,'/qqt activities '+token+' lottery-entry',account)

def qqtLuckyEntryStart():
    global qqtLuckyEntryAccount, qqtLuckyEntryRequest, qqtLuckyEntryUntil, qqtLuckyEntryNext
    qqtLuckyEntryAccount=0
    qqtLuckyEntryRequest=None
    qqtLuckyEntryUntil,qqtLuckyEntryNext=0,0
    Win_ShowWidget('UI.shop.qqtLuckyTab',0)
    Win_Timer('UI.shop.qqtLuckyEntryTimer',250)
    if Win_GetCurScreen()=='shop':qqtLuckyEntryTick()

def qqtLuckyEntryStop():
    global qqtLuckyEntryAccount, qqtLuckyEntryRequest, qqtLuckyEntryUntil
    qqtLuckyEntryAccount=0
    qqtLuckyEntryRequest=None
    qqtLuckyEntryUntil=0
    Win_ShowWidget('UI.shop.qqtLuckyTab',0)
    Win_Timer('UI.shop.qqtLuckyEntryTimer',0)

qqtLuckyOldReceive=qqtReceiveActivities
def qqtLuckyReceive(message):
    global qqtLuckyEntryRequest, qqtLuckyEntryUntil
    fields=message.split('|')
    request=qqtLuckyEntryRequest
    if len(fields)!=6 or fields[0]!='QQTACT1' or not request or fields[2]!=request['token']:
        return qqtLuckyOldReceive(message)
    if fields[1]!=str(request['account']) or request['account']!=long(GetLocalUin()) or Win_GetCurScreen()!='shop':return 1
    try:
        encoded=fields[5]
        if fields[3:5]!=['1','1'] or not encoded or len(encoded)>320 or len(encoded)%2 or encoded.strip('0123456789abcdefABCDEF'):return 1
        body=''.join([chr(int(encoded[i:i+2],16)) for i in range(0,len(encoded),2)]).split('\t')
        if len(body)!=3 or body[0]!='lottery-entry':return 1
        live=qqtActivityNumber(body[1],1)
        milliseconds=qqtActivityNumber(body[2],30000)
        qqtLuckyEntryUntil=0
        if live:qqtLuckyEntryUntil=request['sent']+milliseconds/1000.0
        qqtLuckyEntryRequest=None
        live=qqtLuckyEntryVisible()
        Win_ShowWidget('UI.shop.qqtLuckyTab',live)
        if not live and qqtActivityOpenFlag and qqtActivityChannel=='lottery':qqtActivityClose()
    except (ValueError,OverflowError):pass
    return 1
qqtReceiveActivities=qqtLuckyReceive
qqtActivityBuiltins.qqtReceiveActivities=qqtLuckyReceive

def qqtLuckyHideProducts():
    for name in qqtLuckyProductPaths: Win_ShowWidget('UI.shop.' + name,0)

def qqtLuckyHide():
    global qqtLuckySavedVisibility
    qqtLuckyRulesClose()
    qqtLuckyBatchClose(refresh=False)
    qqtLuckyTextValues.clear()
    qqtLuckyResetAnimation()
    if qqtLuckySavedVisibility:
        Win_SelectSelf('UI.shop.'+qqtLuckySavedCategory)
    Win_ShowWidget(qqtLuckyRoot,0)
    Win_Timer(qqtLuckyRoot + '.timer',0)
    Win_ShowWidget('UI.shop.fruitMachine',0)
    for path,value in qqtLuckySavedVisibility.items(): Win_ShowWidget(path,value)
    Win_ShowWidget('UI.shop.fruitTip',0)
    qqtLuckySavedVisibility = {}

def qqtLuckyOpen(this=None):
    global qqtActivityChannel, qqtActivityOpenFlag, qqtActivitySelected, qqtLuckyPrizePage, qqtLuckySavedVisibility, qqtLuckySavedCategory, qqtLuckyDrawCount
    if Win_GetCurScreen() != 'shop' or qqtActivityAccountState() is None: return
    if not qqtLuckyEntryVisible():
        qqtLuckyEntryTick()
        return
    if qqtActivityChannel != 'lottery' or not qqtActivityOpenFlag:
        qqtActivityClose()
        qqtLuckySavedVisibility = {}
        qqtLuckySavedCategory={2:'functionTab',3:'costumeTab',4:'equipTab',5:'petTab'}.get(globals().get('itemType',2),'functionTab')
        for name in qqtLuckyProductPaths:
            path = 'UI.shop.' + name
            qqtLuckySavedVisibility[path] = Win_IsVisible(path)
    qqtLuckyBatchClose(refresh=False)
    qqtLuckyRulesClose()
    Win_SelectSelf('UI.shop.qqtLuckyTab')
    qqtActivityChannel = 'lottery'
    qqtActivityOpenFlag = 1
    qqtActivitySelected = ''
    qqtLuckyPrizePage = 0
    qqtLuckyDrawCount = 1
    state = qqtActivityAccountState()
    if state['pending'] and ' draw 10 ' in state['pending']['command']:qqtLuckyDrawCount=10
    state['list'] = []
    state['message'] = '正在读取欢乐星活动…'
    Win_ShowWidget('UI.shop.taskDlg',0)
    Win_ShowWidget(qqtLuckyRoot,1)
    Win_ShowWidget('UI.shop.fruitMachine',1)
    qqtLuckyHideProducts()
    qqtActivityRead()
    qqtActivityRecover(True)
    qqtLuckyRender()
    Win_Timer(qqtLuckyRoot + '.timer',250)

def qqtLuckyGrade(prize):
    if len(prize)>5: return prize[5]
    return {'frost-moon-cat':'S','purple-crystal':'A','blue-crystal':'B','cyan-crystal':'C','money':'D'}.get(prize[0],'D')

def qqtLuckyPrizes(view):
    values = [('SABCD'.index(qqtLuckyGrade(p)),i,p) for i,p in enumerate(view.get('prizes',[]))]
    values.sort()
    return [value[2] for value in values]

def qqtLuckyPrizeName(prize,view):
    # The existing action note declares the server rule without adding a row
    # that older strict ui2 parsers cannot read. Old servers keep their title.
    name=prize[1]
    if qqtActivitySelected=='lucky-star-2026' and qqtLuckyDrawCount==10:
        for action in view.get('actions',[]):
            if action[0]=='draw' and action[-1].find('30天外观十连为180天')>=0:
                return name.replace('（30天）','（180天）')
    return name

def qqtLuckyIcon(item):
    if not item: return 'object/ui/lucky/coin.img'
    # Use the same live registry as the native backpack, including hotloaded items.
    info=globals().get('itemList',{}).get(item)
    if info is None:
        try:
            import itemCFG
            info=itemCFG.itemList.get(item)
        except ImportError: pass
    if info is None: return 'res/uires/shop/salou.img'
    return 'res/uiRes/icon/%s/%s%d.img'%(info[0],info[0],info[1])


def qqtLuckyPrizeTurn(direction):
    global qqtLuckyPrizePage
    state = qqtActivityAccountState()
    if state is None: return
    view = state['views'].get(qqtActivitySelected,{})
    count = len(view.get('prizes',[]))
    qqtLuckyPrizePage = max(0,min((max(1,count)-1)//5,qqtLuckyPrizePage+direction))
    qqtLuckyRender()

def qqtLuckyPeriodTurn():
    global qqtLuckyPrizePage
    state = qqtActivityAccountState()
    if state is None or not state['list'] or state['pending'] or qqtLuckyBusy(): return
    index = 0
    for pos,row in enumerate(state['list']):
        if row[0] == qqtActivitySelected: index=(pos+1)%len(state['list'])
    qqtLuckyPrizePage = 0
    # Choose uses the shared list page, which always remains zero in this UI.
    qqtActivityChoose(index)

# Presentation only: the server receipt owns the prize, money and pity.
# A local monotonic clock drives the original three windows independently of
# network latency. No animation/stop callback sends a second draw command.
qqtLuckyAnimation = None
qqtLuckyMachineVisibility = {}

def qqtLuckyBusy():
    return qqtLuckyAnimation is not None and qqtLuckyAnimation['phase'] in ('spin','brake')

def qqtLuckyResetAnimation():
    global qqtLuckyAnimation
    qqtLuckyAnimation = None

def qqtLuckyShowMachine(name,show):
    show=bool(show)
    if qqtLuckyMachineVisibility.get(name) != show:
        Win_ShowWidget('UI.shop.fruitMachine.'+name,show)
        qqtLuckyMachineVisibility[name]=show

def qqtLuckyStop(this=None):
    if qqtLuckyBusy() and qqtLuckyAnimation['phase']=='spin':
        qqtLuckyAnimation['stopRequested']=True
        qqtLuckyRender()

def qqtLuckyAdvanceAnimation(state,prizes):
    global qqtLuckyAnimation
    now=qqtActivityTime.clock()
    animation=qqtLuckyAnimation
    if animation and (animation['account']!=qqtActivityAccount or animation['activity']!=qqtActivitySelected):
        qqtLuckyResetAnimation()
        animation=None
    pending=state['pending']
    drawing=qqtActivityDrawPending(pending) and pending['activity']==qqtActivitySelected
    if drawing and prizes and (not animation or animation['token']!=pending['token']):
        animation={'account':qqtActivityAccount,'activity':qqtActivitySelected,'token':pending['token'],
                   'phase':'spin','started':now,'next':now+0.16,'center':0,'steps':0,
                   'stopRequested':False,'outcome':None,'prizes':prizes[:]}
        qqtLuckyAnimation=animation
        # Original seven-frame lamp animation and its native playback setting.
        Win_SetValue('UI.shop.fruitMachine.light',0.15,49)
    if not animation: return None
    if animation['phase'] not in ('spin','brake'): return animation
    if not drawing:
        if state.get('drawResultTokens',{}).get(animation['activity'])!=animation['token']:
            animation['phase']='failed'
            return animation
        animation['outcome']=state['drawResults'][animation['activity']]
        target=None
        for i,prize in enumerate(animation['prizes']):
            if prize[0]==animation['outcome'][0]:target=i
        if target is None:
            animation['phase']='failed'
            return animation
        minimum=2.0
        if animation['stopRequested']:minimum=0.6
        if animation['phase']=='spin' and now-animation['started']>=minimum:
            animation['phase']='brake'
            animation['steps']=0
            animation['total']=12+(target-animation['center']-12)%len(animation['prizes'])
            animation['next']=now+0.075
    # Bound catch-up after a suspended window; never build a queue of frames.
    for ignored in range(16):
        if now<animation['next']:break
        animation['center']=(animation['center']+1)%len(animation['prizes'])
        if animation['phase']=='brake':
            animation['steps']+=1
            if animation['steps']>=animation['total']:
                animation['phase']='done'
                break
            fraction=float(animation['steps'])/animation['total']
            interval=0.075+0.32*fraction*fraction
        else:
            # Brief acceleration, followed by the normal fast rotation.
            interval=max(0.075,0.16-(now-animation['started'])*0.12)
        animation['next']+=interval
    return animation

def qqtLuckyMode(count):
    global qqtLuckyDrawCount
    state=qqtActivityAccountState()
    if count not in (1,10) or state is None or state['pending'] or qqtLuckyBusy() or qqtLuckyBatchOpenFlag:return
    qqtLuckyDrawCount=count
    qqtLuckyRender()

def qqtLuckyBatchClose(this=None,refresh=True):
    global qqtLuckyBatchOpenFlag
    wasOpen=qqtLuckyBatchOpenFlag
    qqtLuckyBatchOpenFlag=0
    Win_ShowWidget(qqtLuckyRoot+'.tenResult',0)
    if wasOpen and Win_GetCurScreen()=='shop':
        ui_setCapture('UI.shop')
        if refresh and qqtActivityOpenFlag and qqtActivityChannel=='lottery':qqtLuckyRender()

def qqtLuckyBatchReveal(state,animation,lottery):
    global qqtLuckyBatchOpenFlag,qqtLuckyBatchShown
    if state['pending'] or (animation and animation['phase']!='done'):return
    batch=state.get('drawBatches',{}).get(qqtActivitySelected)
    if not batch or batch['token']!=state.get('drawResultTokens',{}).get(qqtActivitySelected):return
    if animation and batch['token']!=animation['token']:return
    key=(qqtActivityAccount,qqtActivitySelected,batch['token'])
    if key==qqtLuckyBatchShown:return
    qqtLuckyBatchShown=key
    root=qqtLuckyRoot+'.tenResult'
    count=len(batch['items'])
    single=count==1
    for name in ('singleIcon','singleName','singleCount','singleNote'):
        Win_ShowWidget(root+'.'+name,single)
    for i in range(10):
        for name in ('icon','name','count'):Win_ShowWidget(root+'.'+name+str(i),not single and i<count)
    for i,row in enumerate(batch['items']):
        prize,title,item,quantity,guaranteed=row
        # GM prize titles may contain stale amounts (e.g. "5000糖币").
        # Resolve the actual item name; the confirmed quantity is separate.
        name=qqtActivityMaterialName(item)
        if single:
            qqtActivityDrawIcon(root+'.singleIcon',qqtLuckyIcon(item),72,72)
            Win_SetText(root+'.singleName',qqtActivityShort(name,40))
            Win_SetText(root+'.singleCount','×%d'%quantity)
        else:
            qqtActivityDrawIcon(root+'.icon%d'%i,qqtLuckyIcon(item),36,36)
            Win_SetText(root+'.name%d'%i,qqtActivityShort(name,10))
            Win_SetText(root+'.count%d'%i,'×%d'%quantity)
    Win_SetText(root+'.footer','消耗%d糖币'%batch['cost'])
    Win_SetText(root+'.summary',qqtActivityEither(single,'单抽 · 1项','十连 · 10项'))
    qqtLuckyRulesClose()
    qqtLuckyBatchOpenFlag=1
    Win_ShowWidget(root,1);ui_setCapture(root)

def qqtLuckyDraw(this=None):
    qqtLuckyStartDraw(False)

def qqtLuckyFreeDraw():
    qqtLuckyStartDraw(True)

def qqtLuckyFreeAvailable(view):
    lottery=view.get('lottery')
    daily=view.get('dailyFree')
    return lottery and lottery[5] and daily and not daily[0] and qqtActivityTime.clock()<daily[1]

def qqtLuckyStartDraw(free):
    if qqtActivityChannel != 'lottery' or not qqtActivityOpenFlag: return
    if not qqtLuckyEntryVisible():
        qqtLuckyEntryTick()
        return
    state = qqtActivityAccountState()
    if state is None or state.get('readRequest') or state['pending'] or qqtLuckyBusy() or qqtLuckyBatchOpenFlag: return
    view=state['views'].get(qqtActivitySelected,{})
    if free:
        if qqtLuckyFreeAvailable(view):qqtActivityAct('free-draw',1)
    elif view.get('lottery') and view['wallet'][0]>=view['lottery'][0]*qqtLuckyDrawCount:
        qqtActivityAct('draw',qqtLuckyDrawCount)

def qqtLuckyRender():
    global qqtLuckyPrizePage
    state = qqtActivityAccountState()
    if state is None: return
    root = qqtLuckyRoot
    qqtLuckyHideProducts()
    pending = state['pending']
    view = state['views'].get(qqtActivitySelected,{})
    lottery = view.get('lottery')
    prizes = qqtLuckyPrizes(view)
    animation=qqtLuckyAdvanceAnimation(state,prizes)
    animating=qqtLuckyBusy()
    qqtLuckyText(root+'.period',view.get('state',['','','','欢乐星','暂无开放活动'])[4])
    qqtLuckyText(root+'.heading','本期奖池')
    Win_EnableWidget(root+'.activityRules',bool(view.get('state')))
    Win_ShowWidget(root+'.periodNext',len(state['list'])>1)
    Win_EnableWidget(root+'.periodNext',not pending and not animating)
    qqtLuckyPrizePage = min(qqtLuckyPrizePage,(max(1,len(prizes))-1)//5)
    for i in range(5):
        pos = qqtLuckyPrizePage*5+i
        path=root+'.prize%d'%i
        Win_ShowWidget(path,pos<len(prizes))
        if pos<len(prizes):
            prize=prizes[pos]
            qqtActivityDrawIcon(path+'.icon',qqtLuckyIcon(prize[2]),44,44,2)
            prizeState=view.get('prizeStates',{}).get(prize[0])
            grade=qqtLuckyGrade(prize)+'奖'
            name=qqtLuckyPrizeName(prize,view)
            if prizeState:
                unique,won=prizeState[:2]
                if won:grade+=' · 已获得'
                elif unique:grade+=' · 本轮唯一'
            qqtLuckyText(path+'.grade',grade)
            qqtLuckyText(path+'.name',name)
    Win_ShowWidget(root+'.previous',len(prizes)>5)
    Win_ShowWidget(root+'.next',len(prizes)>5)
    Win_EnableWidget(root+'.previous',qqtLuckyPrizePage>0)
    Win_EnableWidget(root+'.next',(qqtLuckyPrizePage+1)*5<len(prizes))
    page=''
    if len(prizes)>5: page='%d/%d'%(qqtLuckyPrizePage+1,(max(1,len(prizes))+4)//5)
    qqtLuckyText(root+'.page',page)
    price,progress,note='','',''
    if lottery:
        price='%d 糖币 / 抽'%lottery[0]
        if lottery[4]:
            progress='本期首次保底已完成'
            note='之后仍可自然重复抽中'
        else:
            progress='首次保底：%d / %d'%(lottery[3],lottery[2])
            note='最多再 %d 抽首次必得'%max(1,lottery[2]-lottery[3])
        Win_SetText('UI.shop.sugarMoney',str(view['wallet'][0]))
    if lottery:
        price+='   '+qqtActivityEither(qqtLuckyDrawCount==10,'十连','单抽')+'共%d糖币'%(lottery[0]*qqtLuckyDrawCount)
        if view.get('lotteryRound'):price+=' · 第%d轮'%view['lotteryRound']
    qqtLuckyText(root+'.price',price)
    qqtLuckyText(root+'.pity',progress+'，单抽与十连共用进度')
    for name,count in (('single',1),('ten',10)):
        selected=count==qqtLuckyDrawCount
        Win_SetImg(root+'.'+name,qqtActivityEither(selected,'object/ui/lucky/mode_selected.img','object/ui/lucky/mode_normal.img'))
        Win_SetDrawColor(root+'.'+name,*qqtActivityEither(selected,(255,255,255,255),(23,74,108,255)))
        Win_EnableWidget(root+'.'+name,not pending and not animating and not qqtLuckyBatchOpenFlag)
    qqtLuckyBatchReveal(state,animation,lottery)
    ready=bool(lottery and lottery[5] and not pending and not state.get('recoveryError') and not animating and not state.get('readRequest') and not qqtLuckyBatchOpenFlag and Win_GetCurScreen()=='shop')
    Win_EnableWidget('UI.shop.fruitMachine.startBtn',bool(ready and view['wallet'][0]>=lottery[0]*qqtLuckyDrawCount))
    freeAvailable=qqtLuckyFreeAvailable(view)
    used=bool(view.get('dailyFree') and view['dailyFree'][0])
    Win_EnableWidget(root+'.dailyFree',bool(ready and freeAvailable))
    Win_SetText(root+'.dailyFree',qqtActivityEither(used,'今日已免费抽取','每日免费抽取'))
    Win_SetText(root+'.dailyFreeStatus',qqtActivityEither(freeAvailable,'今日剩余 1 次','每日免费 1 次'))
    stopping=bool(animating and (animation['phase']=='brake' or animation['stopRequested'] or qqtActivityTime.clock()-animation['started']>=2.0))
    qqtLuckyShowMachine('stopBtn',animating or qqtLuckyBatchOpenFlag)
    qqtLuckyShowMachine('startBtn',not animating and not qqtLuckyBatchOpenFlag)
    Win_EnableWidget('UI.shop.fruitMachine.stopBtn',bool(animating and not stopping))
    qqtLuckyShowMachine('tip',False)
    # Hiding the coloured foreground reveals the original faded/disabled mascot.
    qqtLuckyShowMachine('mascot',not stopping and not qqtLuckyBatchOpenFlag)
    qqtLuckyShowMachine('light',animating)
    result=state.get('drawResults',{}).get(qqtActivitySelected)
    center=0
    machinePrizes=prizes
    if animation:
        machinePrizes=animation['prizes']
        center=animation['center']
        if animation['phase']=='failed':result=None
    elif result:
        for i,prize in enumerate(prizes):
            if prize[0]==result[0]:center=i
    for i in range(3):
        path='UI.shop.fruitMachine.item%d'%(i+1)
        image=''
        if machinePrizes:image=qqtLuckyIcon(machinePrizes[(center+i-1)%len(machinePrizes)][2])
        qqtActivityDrawIcon(path,image,64,64,7)
    # The native red/yellow selection frame remains behind the centre icon
    # throughout rotation and on the confirmed final prize.
    qqtLuckyShowMachine('frame',bool(machinePrizes and (animating or result)))
    message=state['message']
    request=pending or state.get('readRequest')
    retry=request and qqtActivityTime.time()>=request['deadline']
    if retry: message='连接未确认，请查询原请求；不会重复扣费。'
    elif lottery and view['wallet'][0]<lottery[0]*qqtLuckyDrawCount and not request and not animating and not state.get('recoveryError') and (not message or message.startswith('操作成功') or message.startswith('十连抽完成')): message='糖币不足，余额已由服务器确认。'
    elif not lottery and not request: message='当前没有开放的欢乐星活动。'
    if animating and animation['outcome'] and not retry: message='抽取结果已确认，正在揭晓…'
    Win_EnableWidget(root+'.retry',bool(retry))
    Win_EnableWidget(root+'.refresh',not pending and not animating)
    if not message:message='点击下方开始，一次展示%d项奖励。'%qqtLuckyDrawCount
    qqtLuckyText(root+'.status',qqtActivityShort(message,38))
    qqtLuckyRulesRender()

def qqtLuckyTick(this):
    qqtActivityTick(this)
    if not qqtActivityOpenFlag or qqtActivityChannel!='lottery':return
    state=qqtActivityAccountState()
    if state and not state['pending'] and not state.get('readRequest'):
        daily=state['views'].get(qqtActivitySelected,{}).get('dailyFree')
        if daily and qqtActivityTime.clock()>=daily[1]:qqtActivityRead(qqtActivitySelected)
    Win_Timer(this,50)

def qqtLuckyInitLegacy():
    # The old Q-coin machine is replaced, never allowed to purchase commodity 999.
    Win_ShowWidget('UI.shop.fruitMachine',bool(qqtActivityOpenFlag and qqtActivityChannel=='lottery'))
    Win_ShowWidget('UI.shop.fruitTip',0)

initFruitMachine = qqtLuckyInitLegacy
buyFruitMachine = qqtLuckyDraw

qqtLuckyOldType=setItemType
qqtLuckyOldSubType=setItemSubType
qqtLuckyOldWares=ui_updateWares
def qqtLuckySelectType(value):
    if qqtActivityChannel=='lottery': qqtActivityClose()
    return qqtLuckyOldType(value)
def qqtLuckySelectSubType(value):
    if qqtActivityChannel=='lottery' and qqtActivityOpenFlag: qqtActivityClose()
    return qqtLuckyOldSubType(value)
def qqtLuckyUpdateWares():
    result=qqtLuckyOldWares()
    if qqtActivityChannel=='lottery' and qqtActivityOpenFlag: qqtLuckyHideProducts()
    return result
setItemType=qqtLuckySelectType
setItemSubType=qqtLuckySelectSubType
ui_updateWares=qqtLuckyUpdateWares

def qqtLuckyNativeLabel(rect,palette='dark',center=False):
    # Retail GBK12 at its native size; avoid scaling it down to 10/11 pixels.
    class Label(TLabel):
        text='';textsize=12;textEdgeType=-1
    Label.rect=(rect[0],rect[1]+3,rect[2],rect[3]-3)
    Label.drawcolor={'dark':(20,70,105,255),'white':(255,255,255,255),'gold':(255,223,143,255)}[palette]
    Label.textstyle=0
    if center:Label.textstyle=dt_center|dt_vcenter
    return Label

def qqtLuckyPageButton(rect,direction):
    class Button(TButton):
        initlayer=3
        framescheme=[(0,0,2,2,3,3,1,1)]
        def OnClick(this):qqtLuckyPrizeTurn(direction)
    Button.rect=rect
    Button.hotrect=(0,0,rect[2],rect[3])
    Button.bkimage='object/ui/lucky/page_%s.img'%({-1:'previous',1:'next'}[direction])
    return Button

class QQTLuckyPanel(TStatic):
    rect=(0,35,430,319);visible=0;initlayer=210000
    class children:
        heading=qqtActivityLabel((20,7,96,14),'本期奖池',qqtActivityTitleColor)
        period=qqtLuckyLabel((20,213,392,18))
        price=qqtLuckyLabel((20,231,392,18))
        pity=qqtLuckyLabel((20,249,392,18))
        status=qqtActivityLabel((20,304,232,14),'',qqtActivityMutedColor)
        modeTitle=qqtActivityLabel((20,279,68,14),'抽取方式',qqtActivityTitleColor)
        single=qqtActivityButton((90,272,76,28),'单抽',lambda:qqtLuckyMode(1))
        ten=qqtActivityButton((176,272,76,28),'十连抽',lambda:qqtLuckyMode(10))
        dailyFree=qqtActivityButton((265,274,145,25),'每日免费抽取',qqtLuckyFreeDraw)
        dailyFree.bkimage='object/ui/task/qqt_white145.img'
        dailyFreeStatus=qqtActivityLabel((265,303,145,14),'每日免费 1 次',qqtActivityMutedColor)
        dailyFreeStatus.textstyle=dt_center|dt_vcenter
        page=qqtLuckyNativeLabel((114,4,35,18))
        class timer(TStatic):rect=(0,0,1,1);visible=0;OnTimer=qqtLuckyTick

def qqtLuckyPrizeRow(index):
    class Row(TStatic):
        rect=(16+(index%2)*201,34+(index//2)*58,198,56)
        bkimage='object/ui/lucky/prize.img'
        class children:
            class icon(TStatic):rect=(7,6,44,44);bkImgFlag=0
            grade=qqtLuckyNativeLabel((64,1,126,18),'gold')
            name=qqtLuckyNativeLabel((64,19,126,36),'white')
    return Row
for qqtLuckyIndex in range(5):setattr(QQTLuckyPanel.children,'prize%d'%qqtLuckyIndex,qqtLuckyPrizeRow(qqtLuckyIndex))
QQTLuckyPanel.children.refresh=qqtActivityButton((306,1,43,25),'刷新',qqtActivityRefresh)
QQTLuckyPanel.children.refresh.bkimage='object/ui/task/qqt_white43.img'
QQTLuckyPanel.children.retry=qqtActivityButton((355,1,43,25),'重试',qqtActivityRetry)
QQTLuckyPanel.children.retry.bkimage='object/ui/task/qqt_white43.img'
QQTLuckyPanel.children.activityRules=qqtActivityButton((232,1,68,25),'活动规则',qqtLuckyRulesOpen)
QQTLuckyPanel.children.activityRules.bkimage='object/ui/task/qqt_white68.img'
QQTLuckyPanel.children.previous=qqtLuckyPageButton((152,5,18,18),-1)
QQTLuckyPanel.children.next=qqtLuckyPageButton((176,5,18,18),1)
QQTLuckyPanel.children.periodNext=qqtActivityButton((232,176,68,25),'切换活动',qqtLuckyPeriodTurn)
QQTLuckyPanel.children.periodNext.bkimage='object/ui/task/qqt_white68.img'

# This window owns fresh widget classes and callbacks; no child definitions
# or mutable rules state are imported from the Special Activities dialog.
class QQTLuckyRulesDialog(TStatic):
    rect=(24,96,368,326);initlayer=400000;visible=0
    bkimage='object/ui/task/qqt_rules_dialog.img'
    class children:pass
q=QQTLuckyRulesDialog.children
q.title=qqtActivityLabel((38,37,277,14),'欢乐星 · 规则',(255,255,255,255))
q.cross=qqtActivityButton((321,30,22,22),'',qqtLuckyRulesClose);q.cross.bkimage='object/ui/common/btn_cross.img';q.cross.framescheme=[(0,0,2,2,3,3,1,1)]
q.confirm=qqtActivityButton((286,277,44,32),'',qqtLuckyRulesClose);q.confirm.bkimage='object/ui/common/btn_confirm.img';q.confirm.framescheme=[(0,0,2,2,3,3,1,1)]
q.refresh=qqtActivityButton((236,277,43,25),'刷新',qqtLuckyRulesRefresh);q.refresh.bkimage='object/ui/task/qqt_white43.img'
q.footer=qqtActivityLabel((38,284,190,14),'以本期服务器配置为准。',qqtActivityMutedColor)
q.hint=qqtActivityLabel((38,237,270,14),'滚动查看完整规则',(255,255,255,255))
q.scroll=qqtActivityScrollWidget((315,92,16,115),qqtLuckyRulesScroll)
for i in range(9):setattr(q,'line'+str(i),qqtActivityLabel((38,75+i*17,267,14)))
QQTLuckyPanel.children.ruleDialog=QQTLuckyRulesDialog
# Original "congratulations" art and close button, shared by single/ten draws.
# Parent panel starts at y=35; this gives the original shop modal (218,91).
class QQTLuckyTenResult(TStatic):
    rect=(218,56,363,338);initlayer=999999;visible=0
    bkimage='object/ui/shop/dlg_luckResult.img'
    class children:
        footer=qqtActivityLabel((25,302,132,14),'',qqtActivityMutedColor)
        summary=qqtActivityLabel((244,302,108,14),'',qqtActivityMutedColor)
        singleIcon=qqtActivityImage((145,99,72,72))
        singleName=qqtActivityLabel((44,180,275,14),'',(255,255,255,255))
        singleCount=qqtActivityLabel((44,200,275,14),'',(255,223,143,255))
        singleNote=qqtActivityLabel((44,222,275,14),'奖励已放入背包',(224,224,224,255))
        class confirm(TButton):
            rect=(160,295,43,31);bkimage='object/ui/common/btn_close.img'
            framescheme=[(0,0,2,2,3,3,1,1)];OnClick=qqtLuckyBatchClose
for qqtLuckyName in ('singleName','singleCount','singleNote'):
    getattr(QQTLuckyTenResult.children,qqtLuckyName).textstyle=dt_center|dt_vcenter
for qqtLuckyIndex in range(10):
    x,y=31+(qqtLuckyIndex%5)*60,87+(qqtLuckyIndex//5)*72
    r=QQTLuckyTenResult.children
    setattr(r,'icon%d'%qqtLuckyIndex,qqtActivityImage((x+12,y,36,36)))
    label=qqtActivityLabel((x,y+37,60,14),'',(255,255,255,255));label.textstyle=dt_center|dt_vcenter
    setattr(r,'name%d'%qqtLuckyIndex,label)
    label=qqtActivityLabel((x,y+51,60,14),'',(255,223,143,255));label.textstyle=dt_center|dt_vcenter
    setattr(r,'count%d'%qqtLuckyIndex,label)
QQTLuckyPanel.children.tenResult=QQTLuckyTenResult
UI_children_shop.children.qqtLucky=QQTLuckyPanel
qqtLuckyRegisterLabels(QQTLuckyPanel,qqtLuckyRoot)

# Reuse the retail TTabWin radio group and selected-state behavior.
class QQTLuckyTab(UI_children_shop.children.purplediamondTab):
    rect=(0,0,1,1);hotrect=(284,7,65,28)
    hotcover='object/ui/lucky/tab.img';groupstop=5;visible=0
    OnClick=qqtLuckyOpen
UI_children_shop.children.purplediamondTab.visible=0
UI_children_shop.children.qqtLuckyTab=QQTLuckyTab
class QQTLuckyEntryTimer(TStatic):
    rect=(0,0,1,1);visible=0;OnTimer=qqtLuckyEntryTick
UI_children_shop.children.qqtLuckyEntryTimer=QQTLuckyEntryTimer
# Restore the retail composition: background -> selection frame -> prize
# icons -> coloured mascot/lamp accents -> the native button states.
class QQTLuckyMascot(TStatic):
    rect=(-15,-52,460,235);initlayer=5000
    bkimage='object/ui/lucky/mascot.img'
UI_children_shop.children.fruitMachine.children.mascot=QQTLuckyMascot
UI_children_shop.children.fruitMachine.children.startBtn.OnClick=qqtLuckyDraw
UI_children_shop.children.fruitMachine.children.stopBtn.OnClick=qqtLuckyStop
UI_children_shop.children.fruitMachine.tipwidget=''
UI_children_shop.children.fruitMachine.children.startBtn.tipwidget=''
UI_children_shop.children.fruitMachine.children.stopBtn.visible=0
UI_children_shop.children.fruitMachine.children.tip.bkimage='object/ui/lucky/machine_tip.img'
UI_children_shop.children.fruitMachine.children.tip.visible=0
for qqtLuckySlot in ('item1','item2','item3'):
    qqtLuckyIconWidget=getattr(UI_children_shop.children.fruitMachine.children,qqtLuckySlot,None)
    if qqtLuckyIconWidget:
        # Retail reel wells are 64px; the 50px icon is centred with 7px padding.
        qqtLuckyIconWidget.bkImgFlag=0

qqtLuckyOldDenit=UI_children_shop.__dict__.get('OnDenit')
qqtLuckyOldInit=UI_children_shop.__dict__.get('OnInit')
def qqtLuckyShopInit(*args):
    if qqtLuckyOldInit:qqtLuckyOldInit(*args)
    qqtLuckyEntryStart()
UI_children_shop.OnInit=qqtLuckyShopInit
def qqtLuckyShopDenit(*args):
    qqtLuckyEntryStop()
    if qqtActivityChannel=='lottery':qqtActivityClose()
    if qqtLuckyOldDenit:return qqtLuckyOldDenit(*args)
UI_children_shop.OnDenit=qqtLuckyShopDenit

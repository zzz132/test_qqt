# coding: utf-8
# Card lottery dialog. Reuses the authenticated activity transport and
# original QQT window, Lucky Star button, frame and inventory icon resources.
qqtBubbleRoot = 'UI.shop.qqtBubble'
qqtBubbleBatchRoot = 'UI.shop.qqtBubbleBatch'
qqtBubbleSingleRoot = 'UI.shop.qqtBubbleSingle'
qqtBubblePage = 0
qqtInventoryCaptionUseIDs[4237] = 1
qqtInventoryCaptionUseIDs[4238] = 1
qqtCardLotteryTitles={'bubble':'糖泡卡','wing':'翅膀卡'}

def qqtBubbleOpen(itemID=4237):
    global qqtActivityChannel, qqtActivityOpenFlag, qqtActivitySelected, qqtActivityPage, qqtBubblePage
    if Win_GetCurScreen() != 'shop':return
    state=qqtActivityAccountState()
    if state is None:return
    if qqtActivityOpenFlag:qqtActivityClose()
    qqtActivityChannel=qqtActivityEither(itemID==4238,'wing','bubble')
    qqtActivityOpenFlag=1
    qqtActivitySelected=''
    qqtActivityPage=qqtBubblePage=0
    state['list']=[]
    state['message']='正在读取%s奖池…'%qqtCardLotteryTitles[qqtActivityChannel]
    Win_ShowWidget(qqtBubbleRoot,1)
    ui_setCapture(qqtBubbleRoot)
    qqtBubbleSkin()
    qqtActivityRead()
    qqtActivityRecover(True)
    qqtBubbleRender()

def qqtBubbleHide():
    for path in (qqtBubbleRoot,qqtBubbleBatchRoot,qqtBubbleSingleRoot):Win_ShowWidget(path,0)
    Win_Timer(qqtBubbleRoot+'.timer',0)

def qqtBubbleDone(this=None):
    state=qqtActivityAccountState()
    if state is not None:
        state.get('cardResults',{}).pop(qqtActivityChannel,None)
        if state['views'].get(qqtActivitySelected,{}).get('bubble'):
            state['message']=''
    for path in (qqtBubbleBatchRoot,qqtBubbleSingleRoot):Win_ShowWidget(path,0)
    ui_setCapture(qqtBubbleRoot)
    qqtBubbleRender()

def qqtBubbleTurn(step):
    global qqtBubblePage
    qqtBubblePage=max(0,qqtBubblePage+step)
    qqtBubbleRender()

def qqtBubbleRetry():
    state=qqtActivityAccountState()
    if state is not None and (state['pending'] or state.get('recoveryError')):qqtActivityRetry()
    else:qqtActivityRefresh()

def qqtBubbleChance(row):
    if row[7]==2:return '永久已拥有'
    if row[7]==1:return '本轮已中'
    if not row[6]:return '0%'
    return '%.2f%%'%(row[5]*100.0/row[6])

def qqtBubbleShowResult(state):
    result=state.get('cardResults',{}).get(qqtActivityChannel)
    if not result:return
    awards,snapshot=result
    if len(awards)==1:
        path=qqtBubbleSingleRoot
        item,title,grade,days,guaranteed=awards[0]
        qqtActivityDrawIcon(path+'.icon',qqtActivityIcon(item),56,53)
        Win_SetText(path+'.name',grade+'  '+qqtActivityShort(title,24))
        Win_SetText(path+'.days','获得 %d 天'%days)
        Win_SetText(path+'.pity',qqtActivityEither(guaranteed,'S 保底',''))
    else:
        path=qqtBubbleBatchRoot
        for i,award in enumerate(awards):
            item,title,grade,days,guaranteed=award
            row=path+'.row%d'%i
            qqtActivityDrawIcon(row+'.icon',qqtActivityIcon(item),27,26)
            Win_SetText(row+'.name',qqtActivityShort(title,12))
            Win_SetText(row+'.grade',grade)
            Win_SetText(row+'.days','+%d天'%days)
            Win_SetText(row+'.pity',qqtActivityEither(guaranteed,'保底',''))
        balance='消耗 10 张'
        if snapshot:balance+='   剩余 %d 张'%snapshot[0]
        Win_SetText(path+'.balance',balance)
        Win_SetText(path+'.pity',qqtActivityEither(snapshot and snapshot[3],'本轮 S 已获得',''))
    if not Win_IsVisible(path):
        Win_ShowWidget(path,1)
        ui_setCapture(path)

def qqtBubbleRender():
    global qqtBubblePage
    if not qqtActivityOpenFlag:return
    state=qqtActivityAccountState()
    if state is None:return
    view=state['views'].get(qqtActivitySelected,{})
    data=view.get('bubble')
    prizes=view.get('bubble-prizes',[])
    rare=[row for row in prizes if row[2]=='S']
    others=[row for row in prizes if row[2]!='S']
    pages=max(1,(len(others)+5)//6)
    qqtBubblePage=min(qqtBubblePage,pages-1)
    path=qqtBubbleRoot
    title=qqtCardLotteryTitles[qqtActivityChannel]
    result=state.get('cardResults',{}).get(qqtActivityChannel)
    Win_SetText(path+'.title',title)
    Win_ShowWidget(path+'.rare',bool(rare))
    if rare:
        row=rare[0]
        r=path+'.rare'
        Win_SetText(r+'.name','S '+qqtActivityShort(row[1],16))
        qqtActivityDrawIcon(r+'.icon',qqtActivityIcon(row[0]),56,53)
        chance=qqtActivityEither(data and data[4],'下一抽必得',qqtBubbleChance(row))
        Win_SetText(r+'.details','%s   %d天'%(chance,row[3]))
    for i in range(6):
        r=path+'.row%d'%i
        index=qqtBubblePage*6+i
        Win_ShowWidget(r,index<len(others))
        if index<len(others):
            row=others[index]
            qqtActivityDrawIcon(r+'.icon',qqtActivityIcon(row[0]),35,34)
            Win_SetText(r+'.grade',row[2])
            Win_SetText(r+'.name',qqtActivityShort(row[1],14))
            Win_SetText(r+'.chance',qqtBubbleChance(row))
            Win_SetText(r+'.days','%d天'%row[3])
            Win_SetText(r+'.unique',qqtActivityEither(row[4],'*',''))
    Win_EnableWidget(path+'.prev',qqtBubblePage>0)
    Win_EnableWidget(path+'.next',qqtBubblePage+1<pages)
    Win_SetText(path+'.page','%d/%d'%(qqtBubblePage+1,pages))
    cards=0
    pity=''
    if data:
        cards=data[0]
        pity=qqtActivityEither(data[3],'本轮 S 已获得','S 保底 %d/%d'%(data[2],data[1]))
    Win_SetText(path+'.cards',qqtActivityEither(data,'剩余%s %d 张'%(title,cards),''))
    Win_SetText(path+'.pity',pity)
    pending=state['pending'] or state.get('readRequest') or state.get('recoveryError')
    for button,count in (('one',1),('ten',10)):
        active=bool(data and data[5] and cards>=count and not pending and not result)
        name=path+'.'+button
        Win_EnableWidget(name,active)
        selected=count==10 and active
        Win_SetImg(name,qqtActivityEither(selected,'object/ui/lucky/mode_selected.img','object/ui/lucky/mode_normal.img'))
        Win_SetDrawTexRect(name,0,0,76,28)
        Win_SetDrawWinRect(name,0,0,103,28)
        Win_SetDrawColor(name,*qqtActivityEither(selected,qqtBubbleWhite,qqtActivityMutedColor))
        cost='消耗 %d 张'%count
        if data and cards<count:cost='还差 %d 张'%(count-cards)
        Win_SetText(name+'Cost',cost)
        Win_ShowWidget(name,bool(data))
        Win_ShowWidget(name+'Cost',bool(data))
    message=state.get('message','')
    if result:message=''
    if data and not data[5] and not message:message='当前奖池不可抽取'
    Win_SetText(path+'.status',qqtActivityShort(message,68))
    Win_ShowWidget(path+'.retry',bool(pending or not data or message))
    for name in ('hint','prev','page','next'):
        Win_ShowWidget(path+'.'+name,bool(data))
    qqtBubbleShowResult(state)

qqtBubbleWhite=(255,255,255,255)
qqtBubbleGold=(255,223,143,255)

def qqtBubbleLabel(rect,caption='',color=qqtActivityBodyColor,center=False):
    label=qqtActivityLabel(rect,caption,color)
    label.textstyle=qqtActivityEither(center,dt_center|dt_vcenter,0)
    return label

def qqtBubbleButton(rect,caption,callback,asset,frames=None):
    button=qqtActivityButton(rect,caption,callback)
    button.bkimage='object/ui/'+asset+'.img'
    button.framescheme=frames or [(0,0,0,0,0,0,0,0)]
    return button

def qqtBubbleRow(rect,batchIndex=-1):
    class Row(TStatic):
        bkimage='object/ui/lucky/prize.img'
        class children:pass
    Row.rect=rect
    c=Row.children
    if batchIndex<0:
        c.icon=qqtActivityImage((4,3,35,34))
        c.grade=qqtBubbleLabel((40,5,9,14),'',qqtBubbleGold)
        c.name=qqtBubbleLabel((51,5,85,14),'',qqtBubbleWhite)
        c.chance=qqtBubbleLabel((40,22,68,14),'',qqtBubbleWhite)
        c.days=qqtBubbleLabel((101,22,45,14),'',qqtBubbleWhite,True)
        c.unique=qqtBubbleLabel((137,5,9,14),'',qqtBubbleGold)
    else:
        c.icon=qqtActivityImage((21,1,27,26))
        c.index=qqtBubbleLabel((1,6,20,16),str(batchIndex+1),qqtBubbleWhite,True)
        c.grade=qqtBubbleLabel((54,8,9,14),'',qqtBubbleGold)
        c.name=qqtBubbleLabel((67,8,65,14),'',qqtBubbleWhite)
        c.days=qqtBubbleLabel((132,8,45,14),'',qqtBubbleWhite,True)
        c.pity=qqtBubbleLabel((176,8,26,14),'',qqtBubbleGold)
    return Row

class QQTBubbleLottery(TStatic):
    rect=(146,126,508,326);visible=0;initlayer=500000
    bkimage='object/ui/task/qqt_rules_dialog.img'
    OnEscape=qqtActivityClose
    class children:
        title=qqtBubbleLabel((66,31,376,28),'糖泡卡',qqtBubbleWhite,True)
        cross=qqtBubbleButton((460,31,22,22),'',qqtActivityClose,'common/btn_cross')
        status=qqtBubbleLabel((41,63,386,14),'',qqtActivityMutedColor)
        retry=qqtBubbleButton((406,40,43,25),'重试',qqtBubbleRetry,'task/qqt_white43')
        class rare(TStatic):
            rect=(52,75,108,146)
            class children:
                name=qqtBubbleLabel((0,0,108,16),'',qqtActivityBodyColor,True)
                frame=qqtActivityImage((15,22,79,78),'object/ui/shop/luckyStar/frame.img')
                icon=qqtActivityImage((26,34,56,53))
                details=qqtBubbleLabel((0,109,108,16),'',qqtActivityBodyColor,True)
                unique=qqtBubbleLabel((0,127,108,16),'本轮限中一次',qqtActivityMutedColor,True)
        hint=qqtBubbleLabel((162,237,169,14),'* 本轮限中一次',qqtBubbleWhite)
        prev=qqtBubbleButton((382,235,18,18),'',lambda:qqtBubbleTurn(-1),'lucky/page_previous')
        next=qqtBubbleButton((441,235,18,18),'',lambda:qqtBubbleTurn(1),'lucky/page_next')
        page=qqtBubbleLabel((401,235,40,18),'',qqtBubbleWhite,True)
        cards=qqtBubbleLabel((37,276,190,14))
        pity=qqtBubbleLabel((37,297,190,14))
        one=qqtBubbleButton((237,274,103,28),'抽一次',lambda:qqtActivityAct('draw',1),'lucky/mode_normal')
        ten=qqtBubbleButton((354,274,103,28),'十连抽',lambda:qqtActivityAct('draw',10),'lucky/mode_selected')
        oneCost=qqtBubbleLabel((237,304,103,16),'消耗 1 张',qqtActivityMutedColor,True)
        tenCost=qqtBubbleLabel((354,304,103,16),'消耗 10 张',qqtActivityMutedColor,True)
        class timer(TStatic):rect=(0,0,1,1);visible=0;OnTimer=qqtActivityTick

class QQTBubbleBatch(TStatic):
    rect=(146,126,508,326);visible=0;initlayer=500002
    bkimage='object/ui/task/qqt_rules_dialog.img'
    OnEscape=qqtBubbleDone
    class children:
        title=qqtBubbleLabel((66,31,376,28),'十连抽结果',qqtBubbleWhite,True)
        cross=qqtBubbleButton((460,31,22,22),'',qqtBubbleDone,'common/btn_cross')
        pity=qqtBubbleLabel((45,238,190,14),'',qqtBubbleGold)
        balance=qqtBubbleLabel((42,285,260,14))
        confirm=qqtBubbleButton((404,274,44,32),'',qqtBubbleDone,'common/btn_confirm')

class QQTBubbleSingle(TStatic):
    rect=(218,126,363,338);visible=0;initlayer=500001
    bkimage='object/ui/shop/dlg_luckResult.img'
    OnEscape=qqtBubbleDone
    class children:
        frame=qqtActivityImage((142,105,79,78),'object/ui/shop/luckyStar/frame.img')
        icon=qqtActivityImage((153,116,56,53))
        name=qqtBubbleLabel((61,186,240,16),'',qqtBubbleGold,True)
        days=qqtBubbleLabel((61,205,240,16),'',qqtBubbleWhite,True)
        pity=qqtBubbleLabel((61,223,240,16),'',qqtBubbleGold,True)
        confirm=qqtBubbleButton((159,284,44,32),'',qqtBubbleDone,'common/btn_confirm')

for i in range(6):setattr(QQTBubbleLottery.children,'row%d'%i,qqtBubbleRow((159+i%2*153,80+i//2*47,148,40)))
for i in range(10):setattr(QQTBubbleBatch.children,'row%d'%i,qqtBubbleRow((45+i//5*211,73+i%5*31,202,28),i))
UI_children_shop.children.qqtBubble=QQTBubbleLottery
UI_children_shop.children.qqtBubbleBatch=QQTBubbleBatch
UI_children_shop.children.qqtBubbleSingle=QQTBubbleSingle

def qqtBubbleSkin():
    for path,count,w,h in ((qqtBubbleRoot,6,148,40),(qqtBubbleBatchRoot,10,202,28)):
        Win_SetDrawTexRect(path,0,0,368,326)
        Win_SetDrawWinRect(path,0,0,508,326)
        for i in range(count):
            row=path+'.row%d'%i
            Win_SetDrawTexRect(row,0,0,198,56)
            Win_SetDrawWinRect(row,0,0,w,h)

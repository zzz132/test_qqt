# coding: utf-8
# QQT_FEATURE_UI_V1 -- settings belong to this client, never to equipment data.
try:
    import qqtfeatures as qqtNativeFeatures
except ImportError:
    qqtNativeFeatures = None
qqtAppearanceAll = (1 << 21) - 1
qqtAppearanceDraft = [qqtAppearanceAll] * 4
qqtAppearanceTab = 0
qqtAppearanceGroups = [1, 1, 1, 1, 1]
qqtAppearanceDecorGroups = [1,1,1]
qqtAppearanceRows = []
qqtAppearanceLabels = ('帽子／前头饰','后头饰','顶部头饰','头发','面具／眼饰','嘴饰','耳饰',
    '衣服','衣服饰品','前背饰','后背饰','腿部','脚部','泡泡','幻影','脚印','背景','边框','入场效果','名片','名片边框')
# Native character parts and bubbles have independent forge channels.
# Recipe groups (cap/body/wing) are NOT render slots: body includes cladorn,
# mouth and ear. Expose every supported part, including future GM equipment.
qqtAppearanceForge = tuple(range(14))
qqtAppearanceGroupRows = (('头部',(0,1,2,3)),('面部',(4,5,6)),('衣服',(7,8)),('背饰',(9,10)),('腿脚',(11,12)))

def qqtAppearancePath():
    if Win_GetCurScreen() == 'game': return 'UI.game.qqtAppearanceSettings'
    return 'UI.room.qqtAppearanceSettings'

def qqtAppearanceMove(root,path,x,y):
    # Class rects are parent-relative, but retail Win_Move2Pos takes screen
    # coordinates. Read the live origin: the game dialog is moved on opening.
    Win_Move2Pos(path,Win_GetX(root)+x,Win_GetY(root)+y)

def qqtAppearanceRead():
    try:
        values = qqtNativeFeatures.appearance_matrix()
        if len(values) == 4: return [int(v) & qqtAppearanceAll for v in values]
    except (AttributeError, TypeError): pass
    return [qqtAppearanceAll] * 4

def qqtAppearanceClose():
    Win_ShowWidget(qqtAppearancePath(), 0)

def qqtAppearanceOpen():
    global qqtAppearanceDraft
    qqtAppearanceDraft = qqtAppearanceRead()
    root = qqtAppearancePath()
    # Keep the complete panel left of the toolbar; room placement is unchanged.
    if Win_GetCurScreen() == 'game': Win_Move2Pos(root, 24, 25)
    ui_setCapture(root)
    qqtAppearanceRefresh()

def qqtAppearanceRefresh():
    global qqtAppearanceRows
    root = qqtAppearancePath()
    rows, positions = [], []
    groups = qqtAppearanceGroupRows
    if qqtAppearanceTab:
        groups = (('泡泡',(13,)),('角色轨迹',(14,15)),('展示装饰',(16,17,18,19,20)))
    y = 132
    for group in range(5):
        card = root + '.group%d' % group
        present = group < len(groups)
        Win_ShowWidget(card,present)
        Win_ShowWidget(root+'.groupTitle%d'%group,present and qqtAppearanceTab)
        Win_ShowWidget(root+'.arrow%d'%group,present)
        if not present: continue
        label,slots = groups[group]
        expanded = qqtAppearanceGroups[group]
        if qqtAppearanceTab:expanded=qqtAppearanceDecorGroups[group]
        count = 0
        if expanded: count = len(slots)
        qqtAppearanceMove(root,card,20,y)
        Win_SetImg(card,'object/ui/task/qqt_matrix_group%d.img'%count)
        qqtAppearanceMove(root,root+'.arrow%d'%group,29,y+3)
        arrow = 'up'
        if expanded: arrow = 'down'
        Win_SetImg(root+'.arrow%d'%group,'object/ui/task/qqt_matrix_'+arrow+'.img')
        if qqtAppearanceTab:
            qqtAppearanceMove(root,root+'.groupTitle%d'%group,47,y+4)
            Win_SetText(root+'.groupTitle%d'%group,label)
        else:
            rows.append(('group',group,label));positions.append((47,y+4))
        if expanded:
            for offset,slot in enumerate(slots):
                rows.append(('slot',slot,qqtAppearanceLabels[slot]))
                positions.append((45,y+21+offset*17))
        y += 26 + 17*count
    bottom = y
    qqtAppearanceRows = rows
    for index in range(18):
        present = index < len(rows)
        path = root + '.row%d' % index
        Win_ShowWidget(path,present)
        if present:
            kind,slot,label = rows[index]
            x,y = positions[index]
            qqtAppearanceMove(root,path,x,y)
            Win_SetText(path,label)
            # Group labels and slot labels use different original text colors.
            Win_ShowWidget(root+'.heading%d'%index,kind=='group')
            qqtAppearanceMove(root,root+'.heading%d'%index,x,y)
            Win_SetText(root+'.heading%d'%index,label)
            if kind=='group': Win_SetText(path,'')
        else: Win_ShowWidget(root+'.heading%d'%index,0)
        for column in range(4):
            cell = root + '.cell%d_%d' % (index,column)
            dash = root + '.dash%d_%d' % (index,column)
            enabled = present and kind=='slot' and (column%2==0 or slot in qqtAppearanceForge)
            Win_ShowWidget(cell,enabled)
            Win_ShowWidget(dash,present and kind=='slot' and not enabled)
            if present:
                cx = (245,301,379,435)[column]
                qqtAppearanceMove(root,cell,cx,y-1)
                qqtAppearanceMove(root,dash,cx-3,y)
            if enabled:
                checked = (qqtAppearanceDraft[column] & (1 << slot)) != 0
                Win_SetImg(cell,'object/ui/task/qqt_matrix_check%d.img'%checked)
    for tab in (0,1):
        kind = 'white'
        if tab == qqtAppearanceTab: kind = 'blue'
        color=(22,44,62,255)
        if tab==qqtAppearanceTab:color=(255,255,255,255)
        Win_SetDrawColor(root+'.tab%d'%tab,*color)
        Win_SetImg(root+'.tab%d'%tab,'object/ui/task/qqt_ui_%s_138_26.img'%kind)
    for name,dy in (('note',8),('noteTitle',20),('note0',43),('note1',64),('note2',85)):
        Win_ShowWidget(root+'.'+name,qqtAppearanceTab)
        if qqtAppearanceTab:
            x=32
            if name=='note':x=20
            qqtAppearanceMove(root,root+'.'+name,x,bottom+dy)
    for name in ('all','noForge','cancel','save'):
        Win_ShowWidget(root+'.'+name,qqtAppearanceTab)
    for name in ('equipAll','equipNoForge','hideEquipment','equipCancel','equipSave'):
        Win_ShowWidget(root+'.'+name,not qqtAppearanceTab)
    Win_SetText(root+'.status','外观与锻造独立；自己与他人分别保存。')


def qqtAppearanceSwitch(tab):
    global qqtAppearanceTab
    qqtAppearanceTab = tab
    qqtAppearanceRefresh()

def qqtAppearanceRow(index):
    if index < len(qqtAppearanceRows):
        kind, group, label = qqtAppearanceRows[index]
        if kind == 'group':
            qqtAppearanceGroups[group] = not qqtAppearanceGroups[group]
            qqtAppearanceRefresh()

def qqtAppearanceToggle(index,column):
    if index >= len(qqtAppearanceRows): return
    kind, slot, label = qqtAppearanceRows[index]
    if kind != 'slot' or (column % 2 and slot not in qqtAppearanceForge): return
    qqtAppearanceDraft[column] = qqtAppearanceDraft[column] ^ (1 << slot)
    qqtAppearanceRefresh()

def qqtAppearancePreset(mode):
    global qqtAppearanceDraft
    if mode == 0: qqtAppearanceDraft = [qqtAppearanceAll] * 4
    elif mode == 2:
        equipment = 0
        for _,slots in qqtAppearanceGroupRows:
            for slot in slots:
                equipment |= 1 << slot
        qqtAppearanceDraft = [mask & ~equipment for mask in qqtAppearanceDraft]
    else:
        qqtAppearanceDraft[1] = 0
        qqtAppearanceDraft[3] = 0
    qqtAppearanceRefresh()

def qqtAppearanceSave():
    try: saved = qqtNativeFeatures.appearance_matrix_set(*qqtAppearanceDraft)
    except (AttributeError, TypeError): saved = 0
    if not saved:
        Win_SetText(qqtAppearancePath()+'.status','设置未保存，请检查客户端模块及设置文件权限。')
        return
    qqtAppearanceClose()

class QQTAppearanceButton(TButton):
    rect = (635,515,145,25)
    caption = '外观显示设置'
    textsize = 12
    textEdgeType = -1
    bkimage = 'object/ui/task/qqt_white145.img'
    # Retail state pairs: pressed, hover, normal, disabled. These two-frame
    # assets contain normal art at 0 and disabled art at 1.
    framescheme = [(0,0,0,0,0,0,1,1)]
    drawcolor = (18,78,112,255)
    textstyle = dt_center | dt_vcenter
    def OnClick(this): qqtAppearanceOpen()

# The room and competitive game keep this exact retail control. Only the
# adventure/PVE game instance is compacted by uiGame.py, using the real
# uiGame PYC mode source (ui_SetGameMode: 0=competitive, non-zero=PVE).
qqtAppearanceButtonDefault = ((635,515,145,25), '外观显示设置',
                              'object/ui/task/qqt_white145.img')
# Verified from the gameplay reference: the small native battle-item area
# occupies the bottom-right of the status bar, distinct from storageBtn.
# It has no Python widget path in the live tree; use a root overlay.
qqtAppearanceButtonAdventure = ((560,574,63,26), '装扮显示',
                               'object/ui/task/qqt_ui_white_63_26.img')

def qqtAppearanceApplyButton(button, adventure, path=None):
    if adventure:
        layout = qqtAppearanceButtonAdventure
    else:
        layout = qqtAppearanceButtonDefault
    button.rect, button.caption, button.bkimage = layout
    if path:
        # ui_SetGameMode/OnInit run after the native UI tree is built. Keep
        # class attrs for construction, but also update the live widget so a
        # mode event cannot leave the old 145x25 hit/background in place.
        x, y, width, height = layout[0]
        try:
            Win_SetRect(path, value_channel_winrect, x, y, width, height)
            Win_SetRect(path, value_channel_clientrect, 0, 0, width, height)
            Win_SetRect(path, value_channel_captionrect, 0, 0, width, height)
            Win_SetText(path, layout[1])
            Win_SetImg(path, layout[2])
        except (NameError, AttributeError, RuntimeError):
            # Early/mode-less callers still have the class initializer; the
            # next OnInit retries against the live tree.
            pass

class QQTAppearanceSettings(TDlg):
    rect = (150,25,500,550)
    visible = 0
    initlayer = 999999
    darkBG = 1
    bkimage = 'object/ui/task/qqt_matrix_panel.img'
    def OnEscape(): qqtAppearanceClose()
    class children: pass

def qqtAppearanceLabel(rect,text,color=(18,78,112,255)):
    class Label(TLabel):
        # Retail labels otherwise take blank-area hits and receive a 10000
        # focus-layer boost, painting group cards over their own controls.
        style=32768
        pluslayer=0
        textsize=12
        textEdgeType=-1
        textstyle=dt_center | dt_vcenter
    Label.rect,Label.caption,Label.drawcolor=rect,text,color
    return Label

def qqtAppearanceAction(rect,text,callback):
    class Button(TButton):
        # Retail adds sibling prelayer to initlayer. Keep entire bands apart:
        # this dialog has over 200 children, so differences of 1/2 are unsafe.
        initlayer=2000
        textsize=12
        textEdgeType=-1
        textstyle=dt_center | dt_vcenter
        drawcolor=(18,78,112,255)
        bkimage='object/ui/task/qqt_appearance_button.img'
        framescheme=[(0,0,0,0,0,0,1,1)]
        def OnClick(this): callback()
    Button.rect,Button.caption=rect,text
    return Button

# Decoration passes hits to the dialog; actions remain separate buttons.
q=QQTAppearanceSettings.children
def qqtAppearanceText(rect,text,color=(45,61,72,255),center=0):
    label=qqtAppearanceLabel(rect,text,color)
    label.textfont=1
    label.textstyle=0
    if center: label.textstyle=dt_center
    label.initlayer=1000
    return label
def qqtAppearanceControl(rect,text,callback,gold=0):
    button=qqtAppearanceAction(rect,text,callback)
    kind='white'
    if gold: kind='gold'
    button.bkimage='object/ui/task/qqt_ui_%s_%d_%d.img'%(kind,rect[2],rect[3])
    button.drawcolor=(22,44,62,255)
    button.initlayer=2000
    return button
q.title=qqtAppearanceText((26,17,430,14),'外观显示设置',(255,255,255,255))
q.subtitle=qqtAppearanceText((20,45,460,14),'只改变你看到的画面，不会卸下装备或改变属性。',(90,104,113,255))
q.tab0=qqtAppearanceControl((20,65,138,26),'人物装备',lambda:qqtAppearanceSwitch(0))
q.tab1=qqtAppearanceControl((166,65,138,26),'泡泡与装饰',lambda:qqtAppearanceSwitch(1))
q.hint=qqtAppearanceText((354,73,124,14),'勾选即显示',(90,104,113,255),1)
q.part=qqtAppearanceText((32,105,166,14),'分类 / 具体部位')
q.selfLabel=qqtAppearanceText((216,99,130,14),'自己',center=1)
q.otherLabel=qqtAppearanceText((350,99,130,14),'他人',center=1)
for column in range(4):
    title='外观'
    if column%2: title='锻造'
    setattr(q,'column%d'%column,qqtAppearanceText(((230,286,364,420)[column],113,46,13),title,(90,104,113,255),1))
for group in range(5):
    card=qqtAppearanceText((20,132,460,107),'');card.initlayer=0
    card.bkimage='object/ui/task/qqt_matrix_group0.img'
    setattr(q,'group%d'%group,card)
    setattr(q,'groupTitle%d'%group,qqtAppearanceText((47,136,150,14),'',(126,73,12,255)))
    arrow=qqtAppearanceAction((29,135,12,12),'',lambda group=group:qqtAppearanceFold(group))
    arrow.bkimage='object/ui/task/qqt_matrix_down.img';arrow.framescheme=[(0,0,0,0,0,0,0,0)];arrow.initlayer=2000
    setattr(q,'arrow%d'%group,arrow)
def qqtAppearanceFold(group):
    if qqtAppearanceTab:qqtAppearanceDecorGroups[group]=not qqtAppearanceDecorGroups[group]
    else:qqtAppearanceGroups[group]=not qqtAppearanceGroups[group]
    qqtAppearanceRefresh()
def qqtAppearanceMakeRow(index):
    row=qqtAppearanceAction((45,153,165,14),'',lambda:qqtAppearanceRow(index))
    row.bkimage='';row.textstyle=0;row.drawcolor=(45,61,72,255);row.initlayer=2000
    return row
def qqtAppearanceMakeCell(index,column):
    cell=qqtAppearanceAction(((245,301,379,435)[column],152,15,15),'',lambda:qqtAppearanceToggle(index,column))
    cell.bkimage='object/ui/task/qqt_matrix_check1.img'
    cell.framescheme=[(0,0,0,0,0,0,0,0)];cell.initlayer=2000
    return cell
for index in range(18):
    setattr(q,'row%d'%index,qqtAppearanceMakeRow(index))
    setattr(q,'heading%d'%index,qqtAppearanceText((47,136,165,14),'',(126,73,12,255)))
    for column in range(4):
        setattr(q,'cell%d_%d'%(index,column),qqtAppearanceMakeCell(index,column))
        setattr(q,'dash%d_%d'%(index,column),qqtAppearanceText(((242,298,376,432)[column],153,24,14),'—',(90,104,113,255),1))
q.note=qqtAppearanceText((20,354,460,112),'');q.note.bkimage='object/ui/task/qqt_matrix_note.img';q.note.initlayer=0
q.noteTitle=qqtAppearanceText((32,366,435,14),'显示说明')
q.note0=qqtAppearanceText((32,389,435,14),'泡泡：外观与锻造可以分别开关。')
q.note1=qqtAppearanceText((32,410,435,14),'其他装饰没有锻造选项，用“—”标明。')
q.note2=qqtAppearanceText((32,431,435,14),'隐藏名片仍保留昵称与比赛信息。',(90,104,113,255))
q.status=qqtAppearanceText((20,487,460,14),'',(90,104,113,255))
q.all=qqtAppearanceControl((20,512,100,26),'全部显示',lambda:qqtAppearancePreset(0))
q.noForge=qqtAppearanceControl((130,512,104,26),'隐藏全部锻造',lambda:qqtAppearancePreset(1))
q.cancel=qqtAppearanceControl((270,512,80,26),'取消',qqtAppearanceClose)
q.save=qqtAppearanceControl((360,512,120,26),'保存设置',qqtAppearanceSave,1)
for control in (q.all,q.noForge,q.cancel,q.save):
    control.visible=0
q.equipAll=qqtAppearanceControl((20,512,80,26),'全部显示',lambda:qqtAppearancePreset(0))
q.equipNoForge=qqtAppearanceControl((107,512,104,26),'隐藏全部锻造',lambda:qqtAppearancePreset(1))
q.hideEquipment=qqtAppearanceControl((218,512,104,26),'隐藏全部装备',lambda:qqtAppearancePreset(2))
q.equipCancel=qqtAppearanceControl((329,512,63,26),'取消',qqtAppearanceClose)
q.equipSave=qqtAppearanceControl((399,512,80,26),'保存设置',qqtAppearanceSave,1)
q.close=qqtAppearanceAction((463,12,22,22),'',qqtAppearanceClose)
q.close.bkimage='object/ui/common/btn_cross.img'
q.close.framescheme=[(0,0,2,2,3,3,1,1)]
